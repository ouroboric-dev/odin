package graphserve

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runindex"
	"github.com/ouroboric-dev/odin/internal/shell"
	"github.com/ouroboric-dev/odin/internal/workspace"
)

// The plan and clean routes of the dashboard (run-cleaning spec §3.5 and §4): GET api/clean-plan asks the engine for
// the plan of one run and changes nothing; POST api/clean starts ygg run rm in a process of its own, under the checks
// of the answer routes.

// sandboxFactory is a factory.yaml that loads and has a sandbox section: what the clean's process needs to stop a
// run's containers.
const sandboxFactory = "roles:\n  planner: { agent: scripted, model: none, options: { script: script.yaml } }\n" +
	"budget:\n  per_run: { tokens: 100000, turns: 100 }\n  per_day: { tokens: 200000, turns: 200 }\n" +
	"sandbox:\n  engine: unix:///run/ygg-test.sock\n"

// sinkCall is one call of a recording OutputSink.
type sinkCall struct{ project, id, gate, verb string }

// cleanDashboard is newDashboard's, with a sink that records each call in full, and an operator's config folder
// (x.cfg) that holds the clean logs. Each run of example-studio says in its run.json that it ran with the factory.yaml
// of the workspace's folder, which is not there until withFactory writes it.
func cleanDashboard(t *testing.T) (*dashboard, func() []sinkCall) {
	t.Helper()
	x := newDashboard(t)
	x.cfg = t.TempDir()
	for _, ref := range x.src.runs["example-studio"] {
		recordConfig(t, ref.Dir, filepath.Join(x.studio, "factory.yaml"))
	}
	var mu sync.Mutex
	var calls []sinkCall
	sink := func(project, id, gate, verb string) (*os.File, error) {
		mu.Lock()
		calls = append(calls, sinkCall{project, id, gate, verb})
		mu.Unlock()
		return os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	}
	d, err := NewDashboard(DashboardOptions{Source: x.src, Start: x.start.start, Output: sink, ConfigDir: x.cfg})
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

// recordConfig sets the config_path of the run.json of the run of dir, as ygg run records the config it ran with.
func recordConfig(t *testing.T, dir, config string) {
	t.Helper()
	st, err := run.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	st.ConfigPath = config
	if err := st.Save(dir); err != nil {
		t.Fatal(err)
	}
}

// cleanLog is the clean log of run id in x's config folder, "" when there is none.
func (x *dashboard) cleanLog(id string) string {
	b, _ := os.ReadFile(filepath.Join(x.cfg, "clean-logs", id+".log"))
	return string(b)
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
	Copy     string `json:"copy"`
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
		for _, w := range []string{"factory.yaml", "ygg run rm", "--config", "--level forget"} {
			if !strings.Contains(p.Reason, w) {
				t.Errorf("%s with no factory.yaml: the reason lacks %q: %s", level, w, p.Reason)
			}
		}
	}
	// The runs of no workspace have no workspace folder, so no config either.
	if p := getPlan(t, x, "unassigned", x.loose, "run", discard); p.Decision != "refused" || !strings.Contains(p.Reason, "ygg run rm") {
		t.Errorf("run level of an unassigned run: %+v", p)
	}
	if p := getPlan(t, x, "unassigned", x.loose, "forget"); p.Decision != "ok" {
		t.Errorf("forget an unassigned run: %+v", p)
	}
	// A running run is refused at every level, with the command that shows it.
	for _, level := range []string{"forget", "run", "clone"} {
		if p := getPlan(t, x, "example-studio", x.live, level); p.Decision != "refused" || !strings.Contains(p.Reason, "ygg view status") {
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

// TestCleanStartsYggRunRm: a clean starts ygg run rm of the run, in the run's project from the index, and answers 202.
func TestCleanStartsYggRunRm(t *testing.T) {
	x, sinks := cleanDashboard(t)
	w := cleanPost(x, "example-studio", "api/clean", cleanBodyOf(x.done, "forget", false), nil)
	if w.Code != http.StatusAccepted {
		t.Fatalf("clean = %d: %s", w.Code, w.Body)
	}
	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got["run"] != x.done || got["level"] != "forget" || got["started"] != true {
		t.Fatalf("answer %s", w.Body)
	}
	want := []string{"run", "rm", x.done, "--level", "forget", "--apply", "--project", x.b}
	if g := x.start.started[0].Args; !slices.Equal(g, want) {
		t.Errorf("args %q, want %q", g, want)
	}
	if x.start.started[0].Out == nil {
		t.Error("the process has no output")
	}
	if out := x.start.started[0].Out; out == nil || out.Name() != filepath.Join(x.cfg, "clean-logs", x.done+".log") {
		t.Errorf("the process prints to %v, want its clean log", out)
	}
	if g := sinks(); len(g) != 0 {
		t.Errorf("a clean opened the answers' sink: %+v", g)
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
	want = []string{"run", "rm", x.done, "--level", "run", "--apply", "--discard-unpushed", "--project", x.b, "--config", config}
	if g := x.start.started[1].Args; !slices.Equal(g, want) {
		t.Errorf("args %q, want %q", g, want)
	}
	// An approve of a run being cleaned waits too: the runs being answered and cleaned are one set.
	if w := cleanPost(x, "example-studio", "api/clean", cleanBodyOf(x.gate, "forget", false), nil); w.Code != http.StatusAccepted {
		t.Fatalf("clean of the gate run = %d: %s", w.Code, w.Body)
	}
	if w := dpost(x, "example-studio", "approve", x.gate, `{"gate":"design-gate","stop":"design"}`, nil); w.Code != http.StatusConflict {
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
	allowed := []string{"run", "rm", x.done, "--level", "run", "--apply", "--discard-unpushed", "--project", x.b, "--config", config}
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

// TestCleanOfARunWhoseIDAnotherWorkspaceHolds: the doctor's sweep finds a run's containers by its id alone, so at levels
// run and clone a run whose id a run folder of another workspace holds too (an experiment's cell) is refused: the
// dashboard asks the engine with every run of the index, not only its workspace's. Level forget is not refused.
func TestCleanOfARunWhoseIDAnotherWorkspaceHolds(t *testing.T) {
	x, _ := cleanDashboard(t)
	x.withFactory(t)
	cell := copyRun(t, fixture(t, "Done"), filepath.Join(t.TempDir(), "cell"), x.done, nil)
	x.src.add("other", cell, "")
	p := getPlan(t, x, "example-studio", x.done, "run", "&discard_unpushed=true")
	if p.Decision != "refused" || !strings.Contains(p.Reason, "same run id") || !strings.Contains(p.Reason, cell) {
		t.Errorf("run level of a run with a twin in another workspace: %+v", p)
	}
	if p := getPlan(t, x, "example-studio", x.done, "forget"); p.Decision != "ok" {
		t.Errorf("forget a run with a twin: %+v", p)
	}
	if w := cleanPost(x, "example-studio", "api/clean", cleanBodyOf(x.done, "run", true), nil); w.Code != http.StatusConflict ||
		!strings.Contains(w.Body.String(), "same run id") {
		t.Errorf("clean = %d, want 409 naming the twin: %s", w.Code, w.Body)
	}
	if x.start.count() != 0 {
		t.Errorf("started %d processes", x.start.count())
	}
}

// TestCleanStarterFailureFreesTheRun: a process that cannot start is a 500, and the run is free again.
func TestCleanStarterFailureFreesTheRun(t *testing.T) {
	x, _ := cleanDashboard(t)
	x.start.err = os.ErrPermission
	w := cleanPost(x, "example-studio", "api/clean", cleanBodyOf(x.done, "forget", false), nil)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("= %d, want 500", w.Code)
	}
	if !strings.Contains(w.Body.String(), "could not start ygg run rm") {
		t.Errorf("body = %s, want it to say could not start ygg run rm", w.Body.String())
	}
	x.start.err = nil
	if w := cleanPost(x, "example-studio", "api/clean", cleanBodyOf(x.done, "forget", false), nil); w.Code != http.StatusAccepted {
		t.Errorf("after a failed start = %d, want 202", w.Code)
	}
}

// TestCleanLog: what the clean's process prints, and how it ended, is kept in clean-logs/<id>.log of the operator's
// config folder, outside anything a clean removes: the log survives the run's folder, a new clean of the run begins it
// again, and api/clean-log gives its end to the run page of the workspace the clean was started from.
func TestCleanLog(t *testing.T) {
	x, _ := cleanDashboard(t)
	cleanLogOf := func(ws, id string) *httptest.ResponseRecorder {
		return dask(x.d, http.MethodGet, x.runs(ws)+"api/clean-log?id="+url.QueryEscape(id), nil)
	}
	if w := cleanLogOf("example-studio", x.done); w.Code != http.StatusNotFound {
		t.Errorf("the log of a run never cleaned = %d, want 404", w.Code)
	}
	if w := cleanPost(x, "example-studio", "api/clean", cleanBodyOf(x.done, "forget", false), nil); w.Code != http.StatusAccepted {
		t.Fatalf("clean = %d: %s", w.Code, w.Body)
	}
	if _, err := x.start.started[0].Out.WriteString("ygg: the lock of run " + x.done + " is held\n"); err != nil {
		t.Fatal(err)
	}
	// The run's folder goes (a delete that failed half way): the log is not in it.
	if err := os.RemoveAll(run.Dir(x.b, x.done)); err != nil {
		t.Fatal(err)
	}
	x.start.mu.Lock()
	x.start.waitErr = exec.Command("sh", "-c", "exit 3").Run()
	x.start.mu.Unlock()
	close(x.start.release[0])
	waitFor(t, "the exit line", func() bool { return strings.HasSuffix(x.cleanLog(x.done), "exit 3\n") })
	got := x.cleanLog(x.done)
	if !strings.HasPrefix(got, "--- clean "+x.done+" level forget workspace example-studio 20") || !strings.Contains(got, "is held") {
		t.Errorf("the log is %q", got)
	}
	info, err := os.Stat(filepath.Join(x.cfg, "clean-logs"))
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the logs' folder: %v %v", info, err)
	}
	if info, err := os.Stat(filepath.Join(x.cfg, "clean-logs", x.done+".log")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the log file: %v %v", info, err)
	}
	w := cleanLogOf("example-studio", x.done)
	var l struct{ Log string }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &l) != nil || l.Log != got {
		t.Errorf("api/clean-log = %d %s", w.Code, w.Body)
	}
	// Only through the workspace the clean was started from, and under the plan route's checks.
	for name, w := range map[string]*httptest.ResponseRecorder{
		"another workspace": cleanLogOf("other", x.done),
		"not a run id":      cleanLogOf("example-studio", "../clean-logs/"+x.done),
		"another origin": dask(x.d, http.MethodGet, x.runs("example-studio")+"api/clean-log?id="+x.done,
			map[string]string{"Origin": "http://evil.example"}),
		"a POST": dask(x.d, http.MethodPost, x.runs("example-studio")+"api/clean-log?id="+x.done, nil),
	} {
		if w.Code == http.StatusOK {
			t.Errorf("%s = 200", name)
		}
	}

	// A new clean of a run begins its log again; a process that ends well says exit 0.
	if w := cleanPost(x, "example-studio", "api/clean", cleanBodyOf(x.gate, "forget", false), nil); w.Code != http.StatusAccepted {
		t.Fatalf("clean = %d: %s", w.Code, w.Body)
	}
	x.start.mu.Lock()
	x.start.waitErr = nil
	x.start.mu.Unlock()
	close(x.start.release[1])
	waitFor(t, "the exit line", func() bool { return strings.HasSuffix(x.cleanLog(x.gate), "exit 0\n") })
	if w := cleanPost(x, "example-studio", "api/clean", cleanBodyOf(x.gate, "forget", false), nil); w.Code != http.StatusAccepted {
		t.Fatalf("a second clean = %d: %s", w.Code, w.Body)
	}
	if got := x.cleanLog(x.gate); strings.Count(got, "--- clean") != 1 || strings.Contains(got, "exit 0") {
		t.Errorf("the second clean's log is %q, want its own lines alone", got)
	}

	// A process that cannot start says so.
	x.start.mu.Lock()
	x.start.err = os.ErrPermission
	x.start.mu.Unlock()
	if w := cleanPost(x, "unassigned", "api/clean", cleanBodyOf(x.loose, "forget", false), nil); w.Code != http.StatusInternalServerError {
		t.Fatalf("= %d, want 500", w.Code)
	}
	if got := x.cleanLog(x.loose); !strings.Contains(got, "start failed: ") {
		t.Errorf("the log of a clean that did not start is %q", got)
	}
}

// TestCleanLogNeverFollowsALink: a link planted as a clean log, or as the logs' folder, is not followed: the clean is
// refused, starts nothing and writes nothing behind the link.
func TestCleanLogNeverFollowsALink(t *testing.T) {
	x, _ := cleanDashboard(t)
	outside := filepath.Join(t.TempDir(), "victim.txt")
	writeTo(t, outside, "keep")
	if err := os.Mkdir(filepath.Join(x.cfg, "clean-logs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(x.cfg, "clean-logs", x.done+".log")); err != nil {
		t.Fatal(err)
	}
	if w := cleanPost(x, "example-studio", "api/clean", cleanBodyOf(x.done, "forget", false), nil); w.Code != http.StatusInternalServerError {
		t.Errorf("a clean whose log is a link = %d: %s; want 500", w.Code, w.Body)
	}
	if w := dask(x.d, http.MethodGet, x.runs("example-studio")+"api/clean-log?id="+x.done, nil); w.Code == http.StatusOK {
		t.Errorf("api/clean-log read through a link: %s", w.Body)
	}

	// The logs' folder itself a link.
	elsewhere := t.TempDir()
	if err := os.RemoveAll(filepath.Join(x.cfg, "clean-logs")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(x.cfg, "clean-logs")); err != nil {
		t.Fatal(err)
	}
	if w := cleanPost(x, "example-studio", "api/clean", cleanBodyOf(x.done, "forget", false), nil); w.Code != http.StatusInternalServerError {
		t.Errorf("a clean whose logs' folder is a link = %d: %s; want 500", w.Code, w.Body)
	}
	if b, _ := os.ReadFile(outside); string(b) != "keep" {
		t.Errorf("the file behind the link is %q", b)
	}
	if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
		t.Errorf("a file was made behind the link: %v", entries)
	}
	if x.start.count() != 0 {
		t.Errorf("started %d processes", x.start.count())
	}
}

// TestCleanUsesTheConfigTheRunRan: at levels run and clone the clean's process stops the run's containers with the
// workspace's factory.yaml only when run.json says the run ran with that file; another config, or none recorded, is
// refused with the command that cleans it in a shell. Level forget needs no config.
func TestCleanUsesTheConfigTheRunRan(t *testing.T) {
	x, _ := cleanDashboard(t)
	x.withFactory(t)
	const discard = "&discard_unpushed=true"
	if p := getPlan(t, x, "example-studio", x.done, "run", discard); p.Decision != "ok" {
		t.Errorf("the run ran with the workspace's factory.yaml: %+v", p)
	}
	// The same file, named another way.
	recordConfig(t, run.Dir(x.b, x.done), x.studio+"/./sub/../factory.yaml")
	if p := getPlan(t, x, "example-studio", x.done, "run", discard); p.Decision != "ok" {
		t.Errorf("the same path, not clean: %+v", p)
	}
	other := filepath.Join(t.TempDir(), "with\nnewline", "factory.yaml") // no command can hold it
	recordConfig(t, run.Dir(x.b, x.done), other)
	p := getPlan(t, x, "example-studio", x.done, "run", discard)
	if p.Decision != "refused" || strings.Contains(p.Reason, "ygg run rm") || !strings.Contains(p.Reason, "by hand") ||
		!strings.Contains(p.Reason, "the config "+shell.Shown(other)+",") || strings.Contains(p.Reason, "\n") {
		t.Errorf("another config: %+v", p)
	}
	other = filepath.Join(t.TempDir(), `it's a \ file`, "factory.yaml")
	recordConfig(t, run.Dir(x.b, x.done), other)
	p = getPlan(t, x, "example-studio", x.done, "run", discard)
	if want := shell.Line("ygg", "run", "rm", x.done, "--level", "run", "--config", other, "--project", x.b); p.Decision != "refused" || !strings.Contains(p.Reason, want) {
		t.Errorf("another config: %+v, want %s", p, want)
	}
	if w := cleanPost(x, "example-studio", "api/clean", cleanBodyOf(x.done, "run", true), nil); w.Code != http.StatusConflict {
		t.Errorf("clean with another config = %d: %s; want 409", w.Code, w.Body)
	}
	recordConfig(t, run.Dir(x.b, x.done), "")
	if p := getPlan(t, x, "example-studio", x.done, "clone", discard); p.Decision != "refused" {
		t.Errorf("no config recorded, clone: %+v", p)
	}
	p = getPlan(t, x, "example-studio", x.done, "run", discard)
	if p.Decision != "refused" || !strings.Contains(p.Reason, "records no config") || !strings.Contains(p.Reason, "--config") {
		t.Errorf("no config recorded: %+v", p)
	}
	if w := cleanPost(x, "example-studio", "api/clean", cleanBodyOf(x.done, "run", true), nil); w.Code != http.StatusConflict {
		t.Errorf("clean with no config recorded = %d: %s; want 409", w.Code, w.Body)
	}
	if x.start.count() != 0 {
		t.Errorf("started %d processes", x.start.count())
	}
	if p := getPlan(t, x, "example-studio", x.done, "forget"); p.Decision != "ok" {
		t.Errorf("forget needs no config: %+v", p)
	}
}

// TestCleanBodyLimitAndAnAnswerFirst: a body over the limit is a 400; a clean of a run that an answer's process holds
// is a 409.
func TestCleanBodyLimitAndAnAnswerFirst(t *testing.T) {
	x, _ := cleanDashboard(t)
	big := `{"id":"` + x.gate + `","level":"forget","discard_unpushed":false` + strings.Repeat(" ", maxAnswerBody) + `}`
	if w := cleanPost(x, "example-studio", "api/clean", big, nil); w.Code != http.StatusBadRequest {
		t.Errorf("a body over 64 KiB = %d: %s; want 400", w.Code, w.Body)
	}
	if w := dpost(x, "example-studio", "approve", x.gate, `{"gate":"design-gate","stop":"design"}`, nil); w.Code != http.StatusAccepted {
		t.Fatalf("approve = %d: %s", w.Code, w.Body)
	}
	if w := cleanPost(x, "example-studio", "api/clean", cleanBodyOf(x.gate, "forget", false), nil); w.Code != http.StatusConflict {
		t.Errorf("a clean while an approve runs = %d: %s; want 409", w.Code, w.Body)
	}
	if x.start.count() != 1 {
		t.Errorf("started %d processes, want the approve's alone", x.start.count())
	}
}

// TestCleanOfADisposableClone: level clone of a run the index marks as the one run of a disposable clone needs the
// workspace's factory.yaml as level run does, and then starts the clean with it.
func TestCleanOfADisposableClone(t *testing.T) {
	x, _ := cleanDashboard(t)
	work := t.TempDir()
	project := filepath.Join(work, "project")
	id := runID(1601)
	dir := copyRun(t, fixture(t, "Done"), project, id, func(st *run.State) { st.ConfigPath = filepath.Join(x.studio, "factory.yaml") })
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
	want := []string{"run", "rm", id, "--level", "clone", "--apply", "--discard-unpushed", "--project", project, "--config", config}
	if g := x.start.started[0].Args; !slices.Equal(g, want) {
		t.Errorf("args %q, want %q", g, want)
	}
}

// A config that names a credential's command inside a repository is not one the dashboard's clean may run with.
func TestCleanConfigRefusesACredentialCommandInsideARepository(t *testing.T) {
	t.Parallel()
	studio := t.TempDir()
	config := filepath.Join(studio, "factory.yaml")
	writeTo(t, filepath.Join(studio, ".git"), "gitdir: elsewhere\n")
	writeTo(t, config, "endpoints:\n  claude:\n    credential:\n      command: [op]\n"+sandboxFactory)
	runDir := t.TempDir()
	writeTo(t, filepath.Join(runDir, "run.json"), `{"schema":"ygg.run/v3","id":"20261224-000000-a1b2c3","status":"done","config_path":"`+config+`"}`)
	got, engine, why, _ := cleanConfig(workspace.Entry{Name: "studio", Dir: studio}, runDir)
	if got != "" || engine != "" || !strings.Contains(why, "a credential's command may only be named in a config outside every repository") {
		t.Errorf("cleanConfig = %q, %q, %q; want the refusal", got, engine, why)
	}
}

// The dashboard cleans up a run from before endpoints with the config of that time.
func TestCleanConfigTakesAnOldConfig(t *testing.T) {
	t.Parallel()
	studio := t.TempDir()
	config := filepath.Join(studio, "factory.yaml")
	writeTo(t, config, "credentials:\n  claude: { command: [op] }\nmodels:\n  file: /srv/models.yaml\n"+sandboxFactory)
	runDir := t.TempDir()
	writeTo(t, filepath.Join(runDir, "run.json"), `{"schema":"ygg.run/v3","id":"20261224-000000-a1b2c3","status":"done","config_path":"`+config+`"}`)
	if got, engine, why, _ := cleanConfig(workspace.Entry{Name: "studio", Dir: studio}, runDir); got != config || engine == "" || why != "" {
		t.Errorf("cleanConfig = %q, %q, %q; want %s and its engine", got, engine, why, config)
	}
}
