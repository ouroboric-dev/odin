package graphserve

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runindex"
)

// The plan and clean routes of the dashboard (run-cleaning spec §3.5 and §4): GET api/clean-plan asks the engine for
// the plan of one run and changes nothing; POST api/clean starts ygg runs rm in a process of its own, under the checks
// of the answer routes.

// sandboxFactory is a factory.yaml that loads and has a sandbox section: what the clean's process needs to stop a
// run's containers.
const sandboxFactory = "roles:\n  planner: { agent: scripted, model: none, script: script.yaml }\n" +
	"budget:\n  per_run: { tokens: 100000, turns: 100 }\n  per_day: { tokens: 200000, turns: 200 }\n" +
	"sandbox:\n  engine: unix:///run/ygg-test.sock\n"

// sinkCall is one call of a recording OutputSink.
type sinkCall struct{ project, id, gate, verb string }

// cleanDashboard is newDashboard's, with a sink that records each call in full.
func cleanDashboard(t *testing.T) (*dashboard, func() []sinkCall) {
	t.Helper()
	x := newDashboard(t)
	var mu sync.Mutex
	var calls []sinkCall
	sink := func(project, id, gate, verb string) (*os.File, error) {
		mu.Lock()
		calls = append(calls, sinkCall{project, id, gate, verb})
		mu.Unlock()
		return os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	}
	d, err := NewDashboard(DashboardOptions{Source: x.src, Start: x.start.start, Output: sink})
	if err != nil {
		t.Fatal(err)
	}
	x.d = d
	return x, func() []sinkCall {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(calls)
	}
}

// withFactory writes a factory.yaml with a sandbox section into the folder of workspace example-studio.
func (x *dashboard) withFactory(t *testing.T) string {
	t.Helper()
	p := filepath.Join(x.studio, "factory.yaml")
	writeTo(t, p, sandboxFactory)
	return p
}

// cleanPost asks for a clean through workspace ws, with body as it is and the headers of header ("" drops one).
func cleanPost(x *dashboard, ws, target, body string, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "http://"+host+x.runs(ws)+target, strings.NewReader(body))
	req.Host = host
	req.Header.Set("Content-Type", "application/json")
	for k, v := range header {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	w := httptest.NewRecorder()
	x.d.Handler(port).ServeHTTP(w, req)
	return w
}

func cleanBodyOf(id, level string, discard bool) string {
	b, _ := json.Marshal(map[string]any{"id": id, "level": level, "discard_unpushed": discard})
	return string(b)
}

// planAnswer is the plan route's answer 200.
type planAnswer struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
	Bytes    int64  `json:"bytes"`
	Level    string `json:"level"`
}

// getPlan asks for the plan of id at level through workspace ws; more is added to the query as it is.
func getPlan(t *testing.T, x *dashboard, ws, id, level string, more ...string) planAnswer {
	t.Helper()
	w := dask(x.d, http.MethodGet, x.runs(ws)+"api/clean-plan?id="+url.QueryEscape(id)+"&level="+url.QueryEscape(level)+strings.Join(more, ""), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("plan of %s at %s = %d: %s", id, level, w.Code, w.Body)
	}
	var p planAnswer
	dec := json.NewDecoder(w.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		t.Fatalf("plan answer %v", err)
	}
	return p
}

// treeBytes is the bytes of the regular files under dir.
func treeBytes(t *testing.T, dir string) int64 {
	t.Helper()
	var n int64
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		info, err := d.Info()
		n += info.Size()
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// TestCleanPlan: the plan route answers the engine's decision for one run of the workspace, and changes nothing.
func TestCleanPlan(t *testing.T) {
	x, _ := cleanDashboard(t)
	folders := []string{x.studio, x.otherDir, x.a, x.b, x.c}
	before := make([]string, len(folders))
	for i, f := range folders {
		before[i] = snapshot(t, f)
	}
	const discard = "&discard_unpushed=true"

	if p := getPlan(t, x, "example-studio", x.done, "forget"); p.Decision != "ok" || p.Reason != "" || p.Level != "forget" || p.Bytes != 0 {
		t.Errorf("forget a done run: %+v", p)
	}
	// No factory.yaml in the workspace's folder: the dashboard cannot stop the run's containers, so it does not
	// remove its folder, and says how to. (At level clone the engine refuses this run first: it is no disposable clone.)
	for _, level := range []string{"run"} {
		p := getPlan(t, x, "example-studio", x.done, level, discard)
		if p.Decision != "refused" || p.Level != level || p.Bytes != 0 {
			t.Errorf("%s with no factory.yaml: %+v", level, p)
		}
		for _, w := range []string{"factory.yaml", "ygg runs rm", "--config", "--level forget"} {
			if !strings.Contains(p.Reason, w) {
				t.Errorf("%s with no factory.yaml: the reason lacks %q: %s", level, w, p.Reason)
			}
		}
	}
	// The runs of no workspace have no workspace folder, so no config either.
	if p := getPlan(t, x, "unassigned", x.loose, "run", discard); p.Decision != "refused" || !strings.Contains(p.Reason, "ygg runs rm") {
		t.Errorf("run level of an unassigned run: %+v", p)
	}
	if p := getPlan(t, x, "unassigned", x.loose, "forget"); p.Decision != "ok" {
		t.Errorf("forget an unassigned run: %+v", p)
	}
	// A running run is refused at every level, with the command that shows it.
	for _, level := range []string{"forget", "run", "clone"} {
		if p := getPlan(t, x, "example-studio", x.live, level); p.Decision != "refused" || !strings.Contains(p.Reason, "ygg status") {
			t.Errorf("a running run at %s: %+v", level, p)
		}
	}
	for i, f := range folders {
		if after := snapshot(t, f); after != before[i] {
			t.Errorf("the plan route changed %s", f)
		}
	}

	x.withFactory(t)
	// The run landed a commit that no pull request holds as far as the engine can tell: refused, unless the request
	// lets that work go.
	if p := getPlan(t, x, "example-studio", x.done, "run"); p.Decision != "refused" || !strings.Contains(p.Reason, "--discard-unpushed") {
		t.Errorf("run level of a run with unpushed work: %+v", p)
	}
	if p := getPlan(t, x, "example-studio", x.done, "run", "&discard_unpushed=false"); p.Decision != "refused" {
		t.Errorf("run level of a run with unpushed work, discard_unpushed=false: %+v", p)
	}
	p := getPlan(t, x, "example-studio", x.done, "run", discard)
	if p.Decision != "ok" || p.Reason != "" || p.Bytes != treeBytes(t, run.Dir(x.b, x.done)) {
		t.Errorf("run level with a factory.yaml: %+v, want ok and %d bytes", p, treeBytes(t, run.Dir(x.b, x.done)))
	}
	// Not a disposable clone: the engine's refusal, in its words.
	if p := getPlan(t, x, "example-studio", x.done, "clone", discard); p.Decision != "refused" || !strings.Contains(p.Reason, "not a disposable clone") {
		t.Errorf("clone of a project the operator made: %+v", p)
	}
	if x.start.count() != 0 {
		t.Errorf("the plan route started %d processes", x.start.count())
	}
}

// TestCleanPlanRefusals: the plan route's own refusals, before the engine is asked.
func TestCleanPlanRefusals(t *testing.T) {
	x, _ := cleanDashboard(t)
	plan := func(ws, query string) int {
		return dask(x.d, http.MethodGet, x.runs(ws)+"api/clean-plan"+query, nil).Code
	}
	cases := []struct {
		name, ws, query string
		want            int
	}{
		{"an id the index does not hold", "example-studio", "?id=" + runID(1999) + "&level=forget", 404},
		{"an id of another workspace", "example-studio", "?id=" + x.otherGate + "&level=forget", 404},
		{"not a run id", "example-studio", "?id=../../x&level=forget", 404},
		{"no id", "example-studio", "?level=forget", 404},
		{"two ids", "example-studio", "?id=" + x.done + "&id=" + x.gate + "&level=forget", 404},
		{"no workspace", "nope", "?id=" + x.done + "&level=forget", 404},
		{"no level", "example-studio", "?id=" + x.done, 422},
		{"a level that is none", "example-studio", "?id=" + x.done + "&level=everything", 422},
		{"two levels", "example-studio", "?id=" + x.done + "&level=forget&level=clone", 422},
		{"discard_unpushed that is not true or false", "example-studio", "?id=" + x.done + "&level=forget&discard_unpushed=yes", 422},
		{"discard_unpushed twice", "example-studio", "?id=" + x.done + "&level=forget&discard_unpushed=true&discard_unpushed=true", 422},
	}
	for _, c := range cases {
		if got := plan(c.ws, c.query); got != c.want {
			t.Errorf("%s = %d, want %d", c.name, got, c.want)
		}
	}
	if w := dask(x.d, http.MethodGet, x.runs("example-studio")+"api/clean-plan?id="+x.done+"&level=forget",
		map[string]string{"Origin": "http://evil.example"}); w.Code != http.StatusForbidden {
		t.Errorf("a plan for another origin = %d, want 403", w.Code)
	}
	if w := dask(x.d, http.MethodGet, x.runs("example-studio")+"api/clean-plan?id="+x.done+"&level=forget",
		map[string]string{"Sec-Fetch-Site": "cross-site"}); w.Code != http.StatusForbidden {
		t.Errorf("a cross-site plan = %d, want 403", w.Code)
	}
}

// TestCleanStartsYggRunsRm: a clean starts ygg runs rm of the run, in the run's project from the index, and answers 202.
func TestCleanStartsYggRunsRm(t *testing.T) {
	x, sinks := cleanDashboard(t)
	w := cleanPost(x, "example-studio", "api/clean", cleanBodyOf(x.done, "forget", false), nil)
	if w.Code != http.StatusAccepted {
		t.Fatalf("clean = %d: %s", w.Code, w.Body)
	}
	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got["run"] != x.done || got["level"] != "forget" || got["started"] != true {
		t.Fatalf("answer %s", w.Body)
	}
	want := []string{"runs", "rm", x.done, "--level", "forget", "--yes", "--project", x.b}
	if g := x.start.started[0].Args; !slices.Equal(g, want) {
		t.Errorf("args %q, want %q", g, want)
	}
	if x.start.started[0].Out == nil {
		t.Error("the process has no output")
	}
	if g := sinks(); !slices.Equal(g, []sinkCall{{x.b, x.done, "", "clean"}}) {
		t.Errorf("the output was opened as %+v", g)
	}

	// One process at a time for a run: a second clean, or an answer, waits for the first to end.
	if w := cleanPost(x, "example-studio", "api/clean", cleanBodyOf(x.done, "forget", false), nil); w.Code != http.StatusConflict {
		t.Errorf("a second clean while the first runs = %d, want 409", w.Code)
	}
	if p := getPlan(t, x, "example-studio", x.done, "forget"); p.Decision != "refused" {
		t.Errorf("the plan while a clean runs: %+v", p)
	}
	if x.start.count() != 1 {
		t.Fatalf("started %d processes, want still 1", x.start.count())
	}
	close(x.start.release[0])
	waitFor(t, "the run to be free", func() bool { return getPlan(t, x, "example-studio", x.done, "forget").Decision == "ok" })

	// At level run the workspace's factory.yaml is the config, and --discard-unpushed goes only when asked.
	config := x.withFactory(t)
	if w := cleanPost(x, "example-studio", "api/clean", cleanBodyOf(x.done, "run", true), nil); w.Code != http.StatusAccepted {
		t.Fatalf("clean at level run = %d: %s", w.Code, w.Body)
	}
	want = []string{"runs", "rm", x.done, "--level", "run", "--yes", "--discard-unpushed", "--project", x.b, "--config", config}
	if g := x.start.started[1].Args; !slices.Equal(g, want) {
		t.Errorf("args %q, want %q", g, want)
	}
	// An approve of a run being cleaned waits too: the runs being answered and cleaned are one set.
	if w := cleanPost(x, "example-studio", "api/clean", cleanBodyOf(x.gate, "forget", false), nil); w.Code != http.StatusAccepted {
		t.Fatalf("clean of the gate run = %d: %s", w.Code, w.Body)
	}
	if w := dpost(x, "example-studio", "approve", x.gate, `{"gate":"design-gate"}`, nil); w.Code != http.StatusConflict {
		t.Errorf("an approve while a clean runs = %d, want 409", w.Code)
	}
	if x.start.count() != 3 {
		t.Errorf("started %d processes, want 3", x.start.count())
	}
}

// TestCleanRefusals: each refusal starts nothing and changes no file.
func TestCleanRefusals(t *testing.T) {
	x, _ := cleanDashboard(t)
	folders := []string{x.studio, x.otherDir, x.a, x.b, x.c}
	before := make([]string, len(folders))
	for i, f := range folders {
		before[i] = snapshot(t, f)
	}
	done := cleanBodyOf(x.done, "forget", false)
	cases := []struct {
		name, ws, body string
		header         map[string]string
		want           int
	}{
		{"another origin", "example-studio", done, map[string]string{"Origin": "http://evil.example"}, 403},
		{"a cross-site fetch", "example-studio", done, map[string]string{"Sec-Fetch-Site": "cross-site"}, 403},
		{"a form", "example-studio", "id=" + x.done + "&level=forget", map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, 403},
		{"no content type", "example-studio", done, map[string]string{"Content-Type": ""}, 403},
		{"another field", "example-studio", `{"id":"` + x.done + `","level":"forget","discard_unpushed":false,"project":"/tmp"}`, nil, 422},
		{"a field missing", "example-studio", `{"id":"` + x.done + `","level":"forget"}`, nil, 422},
		{"a field twice", "example-studio", `{"id":"` + x.done + `","level":"forget","discard_unpushed":false,"id":"` + x.gate + `"}`, nil, 422},
		{"a level that is none", "example-studio", cleanBodyOf(x.done, "all", false), nil, 422},
		{"a level in capitals", "example-studio", cleanBodyOf(x.done, "Forget", false), nil, 422},
		{"a level of no text", "example-studio", `{"id":"` + x.done + `","level":2,"discard_unpushed":false}`, nil, 422},
		{"discard_unpushed as text", "example-studio", `{"id":"` + x.done + `","level":"forget","discard_unpushed":"true"}`, nil, 422},
		{"a null id", "example-studio", `{"id":null,"level":"forget","discard_unpushed":false}`, nil, 422},
		{"not an object", "example-studio", `["` + x.done + `"]`, nil, 400},
		{"not json", "example-studio", `nope`, nil, 400},
		{"two documents", "example-studio", done + done, nil, 400},
		{"an id the index does not hold", "example-studio", cleanBodyOf(runID(1999), "forget", false), nil, 404},
		{"an id of another workspace", "example-studio", cleanBodyOf(x.otherGate, "forget", false), nil, 404},
		{"a path for an id", "example-studio", cleanBodyOf("../../"+filepath.Base(x.b), "forget", false), nil, 404},
		{"an absolute path for an id", "example-studio", cleanBodyOf(run.Dir(x.b, x.done), "forget", false), nil, 404},
		{"no workspace", "nope", done, nil, 404},
		{"a running run", "example-studio", cleanBodyOf(x.live, "forget", false), nil, 409},
		{"level run with no factory.yaml", "example-studio", cleanBodyOf(x.done, "run", false), nil, 409},
		{"level clone with no factory.yaml", "example-studio", cleanBodyOf(x.done, "clone", false), nil, 409},
		{"level run of a run of no workspace", "unassigned", cleanBodyOf(x.loose, "run", false), nil, 409},
	}
	for _, c := range cases {
		if w := cleanPost(x, c.ws, "api/clean", c.body, c.header); w.Code != c.want {
			t.Errorf("%s = %d: %s; want %d", c.name, w.Code, w.Body, c.want)
		}
	}
	x.withFactory(t)
	before[0] = snapshot(t, x.studio)
	for name, body := range map[string]string{
		"a running run at level run": cleanBodyOf(x.live, "run", true),
		"a clone the operator made":  cleanBodyOf(x.done, "clone", true),
		"a run with unpushed work":   cleanBodyOf(x.done, "run", false),
	} {
		w := cleanPost(x, "example-studio", "api/clean", body, nil)
		if w.Code != http.StatusConflict {
			t.Errorf("%s = %d: %s; want 409", name, w.Code, w.Body)
		}
	}
	for i, f := range folders {
		if after := snapshot(t, f); after != before[i] {
			t.Errorf("a refused clean changed %s", f)
		}
	}
	if x.start.count() != 0 {
		t.Errorf("a refusal started %d processes", x.start.count())
	}
	// A refusal frees the run: a clean that may go goes.
	if w := cleanPost(x, "example-studio", "api/clean", done, nil); w.Code != http.StatusAccepted {
		t.Errorf("a clean after the refusals = %d: %s", w.Code, w.Body)
	}
}

// TestCleanMethods: the plan route takes GET alone and the clean route POST alone.
func TestCleanMethods(t *testing.T) {
	x, _ := cleanDashboard(t)
	q := "?id=" + x.done + "&level=forget"
	if w := dask(x.d, http.MethodGet, x.runs("example-studio")+"api/clean"+q, nil); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET api/clean = %d, want 405", w.Code)
	}
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		if w := dask(x.d, m, x.runs("example-studio")+"api/clean-plan"+q, nil); w.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s api/clean-plan = %d, want 405", m, w.Code)
		}
	}
	for _, m := range []string{http.MethodPut, http.MethodDelete, http.MethodPatch} {
		if w := dask(x.d, m, x.runs("example-studio")+"api/clean"+q, nil); w.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s api/clean = %d, want 405", m, w.Code)
		}
	}
	if x.start.count() != 0 {
		t.Errorf("started %d processes", x.start.count())
	}
}

// TestCleanTakesNoPathFromTheRequest: the command line holds the id the body names and the index's project and the
// workspace list's folder, never a path of the request's query or body.
func TestCleanTakesNoPathFromTheRequest(t *testing.T) {
	x, _ := cleanDashboard(t)
	config := x.withFactory(t)
	evil := t.TempDir()
	q := "api/clean?project=" + url.QueryEscape(evil) + "&config=" + url.QueryEscape(filepath.Join(evil, "factory.yaml")) + "&run=" + x.gate
	if w := cleanPost(x, "example-studio", q, cleanBodyOf(x.done, "run", true), nil); w.Code != http.StatusAccepted {
		t.Fatalf("clean = %d: %s", w.Code, w.Body)
	}
	allowed := []string{"runs", "rm", x.done, "--level", "run", "--yes", "--discard-unpushed", "--project", x.b, "--config", config}
	for _, a := range x.start.started[0].Args {
		if !slices.Contains(allowed, a) {
			t.Errorf("the command line holds %q", a)
		}
	}
	for _, body := range []string{
		`{"id":"` + x.gate + `","level":"forget","discard_unpushed":false,"project":"` + evil + `"}`,
		`{"id":"` + x.gate + `","level":"forget","discard_unpushed":false,"config":"` + evil + `"}`,
		`{"id":"` + x.gate + `","level":"forget","discard_unpushed":false,"dir":"` + evil + `"}`,
	} {
		if w := cleanPost(x, "example-studio", "api/clean", body, nil); w.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s = %d, want 422", body, w.Code)
		}
	}
	if x.start.count() != 1 {
		t.Errorf("started %d processes, want 1", x.start.count())
	}
}

// TestCleanOfAnIDTwoFoldersShare: an id two projects of the workspace hold is refused, as the answer routes refuse it.
func TestCleanOfAnIDTwoFoldersShare(t *testing.T) {
	x, _ := cleanDashboard(t)
	twin := runID(1401)
	x.src.add("example-studio", copyRun(t, fixture(t, "Done"), filepath.Join(t.TempDir(), "cell-a"), twin, nil), "")
	x.src.add("example-studio", copyRun(t, fixture(t, "Done"), filepath.Join(t.TempDir(), "cell-b"), twin, nil), "")
	if w := cleanPost(x, "example-studio", "api/clean", cleanBodyOf(twin, "forget", false), nil); w.Code != http.StatusConflict {
		t.Errorf("clean = %d, want 409", w.Code)
	}
	if w := dask(x.d, http.MethodGet, x.runs("example-studio")+"api/clean-plan?id="+twin+"&level=forget", nil); w.Code != http.StatusConflict {
		t.Errorf("plan = %d, want 409", w.Code)
	}
	if x.start.count() != 0 {
		t.Errorf("started %d processes", x.start.count())
	}
}

// TestCleanStarterFailureFreesTheRun: a process that cannot start is a 500, and the run is free again.
func TestCleanStarterFailureFreesTheRun(t *testing.T) {
	x, _ := cleanDashboard(t)
	x.start.err = os.ErrPermission
	if w := cleanPost(x, "example-studio", "api/clean", cleanBodyOf(x.done, "forget", false), nil); w.Code != http.StatusInternalServerError {
		t.Fatalf("= %d, want 500", w.Code)
	}
	x.start.err = nil
	if w := cleanPost(x, "example-studio", "api/clean", cleanBodyOf(x.done, "forget", false), nil); w.Code != http.StatusAccepted {
		t.Errorf("after a failed start = %d, want 202", w.Code)
	}
}

// TestCleanLog: with the editor's AnswerLog, what the clean's process prints is kept in clean.log of the run's folder;
// a run whose folder is gone (its lines are all that is left to forget) prints to the null device.
func TestCleanLog(t *testing.T) {
	x := newDashboard(t)
	d, err := NewDashboard(DashboardOptions{Source: x.src, Start: x.start.start, Output: AnswerLog})
	if err != nil {
		t.Fatal(err)
	}
	x.d = d
	if w := cleanPost(x, "example-studio", "api/clean", cleanBodyOf(x.done, "forget", false), nil); w.Code != http.StatusAccepted {
		t.Fatalf("clean = %d: %s", w.Code, w.Body)
	}
	printAndClose(t, x.start.started[0].Out, "forgot run "+x.done+"\n")
	waitFor(t, "the log", func() bool {
		b, _ := os.ReadFile(filepath.Join(run.Dir(x.b, x.done), "clean.log"))
		return strings.Contains(string(b), "forgot run")
	})
	if got := logOf(t, x.b, x.done, "clean.log"); !strings.HasPrefix(got, "--- clean 20") {
		t.Errorf("clean.log = %q", got)
	}

	gone := runID(1501)
	dir := run.Dir(x.c, gone)
	x.src.mu.Lock()
	x.src.runs["example-studio"] = append(x.src.runs["example-studio"], runindex.Ref{Run: gone, Workspace: "example-studio", Dir: dir})
	x.src.mu.Unlock()
	if w := cleanPost(x, "example-studio", "api/clean", cleanBodyOf(gone, "forget", false), nil); w.Code != http.StatusAccepted {
		t.Fatalf("forget a run whose folder is gone = %d: %s", w.Code, w.Body)
	}
	if out := x.start.started[1].Out; out == nil || out.Name() != os.DevNull {
		t.Errorf("the output of a gone run's clean is %v, want the null device", out)
	}
	if _, err := os.Lstat(dir); err == nil {
		t.Error("the clean made the gone run's folder")
	}
}

// TestCleanOfADisposableClone: level clone of a run the index marks as the one run of a disposable clone needs the
// workspace's factory.yaml as level run does, and then starts the clean with it.
func TestCleanOfADisposableClone(t *testing.T) {
	x, _ := cleanDashboard(t)
	work := t.TempDir()
	project := filepath.Join(work, "project")
	id := runID(1601)
	dir := copyRun(t, fixture(t, "Done"), project, id, nil)
	x.src.mu.Lock()
	x.src.runs["example-studio"] = append(x.src.runs["example-studio"], runindex.Ref{Run: id, Workspace: "example-studio", Dir: dir, Disposable: true})
	x.src.mu.Unlock()
	const discard = "&discard_unpushed=true"
	p := getPlan(t, x, "example-studio", id, "clone", discard)
	if p.Decision != "refused" || !strings.Contains(p.Reason, "factory.yaml") || !strings.Contains(p.Reason, "--level forget") {
		t.Errorf("clone with no factory.yaml: %+v", p)
	}
	if w := cleanPost(x, "example-studio", "api/clean", cleanBodyOf(id, "clone", true), nil); w.Code != http.StatusConflict {
		t.Errorf("clean with no factory.yaml = %d: %s; want 409", w.Code, w.Body)
	}
	config := x.withFactory(t)
	if p := getPlan(t, x, "example-studio", id, "clone", discard); p.Decision != "ok" || p.Bytes != treeBytes(t, work) {
		t.Errorf("clone with a factory.yaml: %+v, want ok and %d bytes", p, treeBytes(t, work))
	}
	if w := cleanPost(x, "example-studio", "api/clean", cleanBodyOf(id, "clone", true), nil); w.Code != http.StatusAccepted {
		t.Fatalf("clean = %d: %s", w.Code, w.Body)
	}
	want := []string{"runs", "rm", id, "--level", "clone", "--yes", "--discard-unpushed", "--project", project, "--config", config}
	if g := x.start.started[0].Args; !slices.Equal(g, want) {
		t.Errorf("args %q, want %q", g, want)
	}
}
