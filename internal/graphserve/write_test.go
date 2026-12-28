package graphserve

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runview"
)

// fakeStarter records each command it is given and never starts a process. A process "ends" when its release is
// closed, with the error waitErr holds then.
type fakeStarter struct {
	mu      sync.Mutex
	started []Command
	release []chan struct{}
	err     error
	waitErr error
}

func (f *fakeStarter) start(c Command) (func() error, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	f.started = append(f.started, c)
	ch := make(chan struct{})
	f.release = append(f.release, ch)
	return func() error {
		<-ch
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.waitErr
	}, nil
}

func (f *fakeStarter) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.started)
}

// writeServer is a server of a project with the Gate fixture's run, waiting at design-gate.
func writeServer(t *testing.T) (*Server, *fakeStarter, string, string) {
	t.Helper()
	project := t.TempDir()
	id := runID(900)
	copyRun(t, fixture(t, "Gate"), project, id, nil)
	f := &fakeStarter{}
	s := newServer(t, Options{Config: &schema.Factory{}, ConfigPath: "factory.yaml", Project: project, Start: f.start})
	return s, f, project, id
}

// gateSince is the time of the stop at which each run that is copied from the Gate fixture waits, as the page has it.
func gateSince() string {
	fixturesMu.Lock()
	f := fixtures["Gate"]
	fixturesMu.Unlock()
	if f == nil || !f.ok {
		return ""
	}
	v, err := runview.Build(f.f.Dir)
	if err != nil || v.Waiting == nil {
		return ""
	}
	return v.Waiting.Since.Format(time.RFC3339Nano)
}

// gateSeen is the code of the stop of the fixture Gate, as the view gives it (waiting.seen).
func gateSeen() string {
	fixturesMu.Lock()
	f := fixtures["Gate"]
	fixturesMu.Unlock()
	if f == nil || !f.ok {
		return ""
	}
	v, err := runview.Build(f.f.Dir)
	if err != nil || v.Waiting == nil {
		return ""
	}
	return v.Waiting.Seen
}

// asked is body as the page sends it: an answer that names a stop has the time and the code of it too.
func asked(body string) *strings.Reader {
	if seen := gateSeen(); seen != "" && !strings.Contains(body, `"seen"`) {
		body = strings.Replace(body, `"stop":`, `"seen":"`+seen+`","stop":`, 1)
	}
	if since := gateSince(); since != "" && !strings.Contains(body, `"since"`) {
		body = strings.Replace(body, `"stop":`, `"since":"`+since+`","stop":`, 1)
	}
	return strings.NewReader(body)
}

func post(s *Server, route, runID, body string, header map[string]string) *httptest.ResponseRecorder {
	target := base(s) + "api/" + route
	if runID != "" {
		target += "?run=" + url.QueryEscape(runID)
	}
	req := httptest.NewRequest(http.MethodPost, "http://"+host+target, asked(body))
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
	s.Handler(port).ServeHTTP(w, req)
	return w
}

func TestApproveStartsOneProcess(t *testing.T) {
	s, f, project, id := writeServer(t)
	w := post(s, "approve", id, `{"gate":"design-gate","stop":"design","note":"Looks right."}`, nil)
	if w.Code != http.StatusAccepted {
		t.Fatalf("= %d: %s", w.Code, w.Body)
	}
	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got["run"] != id || got["gate"] != "design-gate" || got["started"] != true {
		t.Fatalf("answer %s", w.Body)
	}
	if f.count() != 1 {
		t.Fatalf("started %d processes, want 1", f.count())
	}
	want := []string{"run", "approve", id, "design-gate", "--project", project, "--seen", gateSeen(), "--note", "Looks right."}
	if g := f.started[0].Args; strings.Join(g, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("args %q, want %q", g, want)
	}
	// A second answer while the first runs.
	if w := post(s, "approve", id, `{"gate":"design-gate","stop":"design"}`, nil); w.Code != http.StatusConflict {
		t.Errorf("second answer = %d, want 409", w.Code)
	}
	if w := post(s, "reject", id, `{"gate":"design-gate","stop":"design","reason":"No."}`, nil); w.Code != http.StatusConflict {
		t.Errorf("reject while approve runs = %d, want 409", w.Code)
	}
	if f.count() != 1 {
		t.Errorf("started %d processes, want still 1", f.count())
	}
	// The process ends: the run is free again.
	close(f.release[0])
	for i := 0; i < 200 && post(s, "approve", id, `{"gate":"design-gate","stop":"design"}`, nil).Code != http.StatusAccepted; i++ {
	}
	if f.count() != 2 {
		t.Errorf("after the first ended, started %d, want 2", f.count())
	}
}

func TestRejectArgs(t *testing.T) {
	s, f, project, id := writeServer(t)
	if w := post(s, "reject", id, `{"gate":"design-gate","stop":"design","reason":"Name the users."}`, nil); w.Code != http.StatusAccepted {
		t.Fatalf("= %d: %s", w.Code, w.Body)
	}
	want := []string{"run", "reject", id, "design-gate", "--project", project, "--seen", gateSeen(), "--reason", "Name the users."}
	if g := f.started[0].Args; strings.Join(g, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("args %q, want %q", g, want)
	}
}

// A stop and a loop of one node have the same name, so an answer also says which approval point its page showed.
func TestAnAnswerToAnotherStopOfTheNode(t *testing.T) {
	s, f, project, _ := writeServer(t)
	id := runID(903)
	copyRun(t, fixture(t, "Gate"), project, id, func(st *run.State) { st.PendingGate = gungnir.GateShrinkGuard })
	for body, want := range map[string]string{
		`{"gate":"design-gate","stop":"escalation"}`: "is waiting at design-gate for shrink-guard, and the answer is to escalation",
		`{"gate":"design-gate"}`:                     "does not say which approval point it is for",
	} {
		for _, verb := range []string{"approve", "reject"} {
			body := strings.TrimSuffix(body, "}") + map[string]string{"approve": "}", "reject": `,"reason":"No."}`}[verb]
			if w := post(s, verb, id, body, nil); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), want) || !strings.Contains(w.Body.String(), "Load the page again") {
				t.Errorf("%s %s = %d: %s; want 409 with %q", verb, body, w.Code, w.Body, want)
			}
		}
	}
	if f.count() != 0 {
		t.Errorf("%d processes were started", f.count())
	}
	if w := post(s, "approve", id, `{"gate":"design-gate","stop":"shrink-guard"}`, nil); w.Code != http.StatusAccepted {
		t.Errorf("the answer to this stop = %d: %s", w.Code, w.Body)
	}
}

// An answer counts for the very stop that the page showed: a node can stop again for the same thing.
func TestAnAnswerToAnEarlierStopOfTheNode(t *testing.T) {
	s, f, project, _ := writeServer(t)
	first, second := time.Date(2026, 12, 20, 10, 0, 0, 123456789, time.UTC), time.Date(2026, 12, 20, 11, 0, 0, 5, time.UTC)
	for i, kind := range []gungnir.Gate{gungnir.GateGuardrailChange, gungnir.GateEscalation} {
		id := runID(910 + i)
		dir := copyRun(t, fixture(t, "Gate"), project, id, func(st *run.State) { st.PendingGate = kind })
		pending := func(at time.Time) {
			t.Helper()
			line, err := json.Marshal(gungnir.Event{Name: gungnir.EventGatePending, Time: at, Run: id, Node: "design-gate", Gate: "design-gate"})
			if err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(filepath.Join(dir, "ledger.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			writeTo(t, filepath.Join(dir, "ledger.jsonl"), string(b)+string(line)+"\n")
		}
		body := func(verb string, at time.Time) string {
			reason := map[string]string{"reject": `,"reason":"No."`}[verb]
			return `{"gate":"design-gate","stop":"` + string(kind) + `","since":"` + at.Format(time.RFC3339Nano) + `"` + reason + `}`
		}
		pending(first)
		pending(second)
		for _, verb := range []string{"approve", "reject"} {
			for _, at := range []time.Time{first, {}} {
				if w := post(s, verb, id, body(verb, at), nil); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "Load the page again") || !strings.Contains(w.Body.String(), `"earlier_stop":true`) {
					t.Errorf("%s of %s at %s = %d: %s; want 409", verb, kind, at, w.Code, w.Body)
				}
			}
		}
		if f.count() != i {
			t.Fatalf("%d processes were started", f.count())
		}
		if w := post(s, "approve", id, body("approve", second), nil); w.Code != http.StatusAccepted {
			t.Fatalf("the answer to this stop = %d: %s", w.Code, w.Body)
		}
		if got, want := f.started[i].Args, gateSeen(); !slices.Contains(got, want) {
			t.Errorf("args %q, want %q among them", got, want)
		}
	}
}

// With no line of the stop in the ledger, the time that the page has is the zero time.
func TestAnAnswerToAStopWithNoLine(t *testing.T) {
	s, _, project, _ := writeServer(t)
	id := runID(920)
	dir := copyRun(t, fixture(t, "Gate"), project, id, nil)
	writeTo(t, filepath.Join(dir, "ledger.jsonl"), "")
	if w := post(s, "approve", id, `{"gate":"design-gate","stop":"design","since":"2026-12-20T10:00:00Z"}`, nil); w.Code != http.StatusConflict {
		t.Errorf("a time that no line has = %d: %s; want 409", w.Code, w.Body)
	}
	if w := post(s, "approve", id, `{"gate":"design-gate","stop":"design","since":"0001-01-01T00:00:00Z"}`, nil); w.Code != http.StatusAccepted {
		t.Errorf("the zero time = %d: %s; want 202", w.Code, w.Body)
	}
}

// The page names the node at which the run stands. The command takes the name of the gate, when that is no node's.
func TestAnAnswerBetweenTwoParts(t *testing.T) {
	s, f, project, _ := writeServer(t)
	id := runID(902)
	copyRun(t, fixture(t, "Gate"), project, id, func(st *run.State) { st.PendingGate = gungnir.GatePartDone })
	if w := post(s, "approve", id, `{"gate":"design-gate","stop":"part-done"}`, nil); w.Code != http.StatusAccepted {
		t.Fatalf("= %d: %s", w.Code, w.Body)
	}
	if got, want := f.started[0].Args, []string{"run", "approve", id, "part-done", "--project", project, "--seen", gateSeen()}; !slices.Equal(got, want) {
		t.Errorf("args %q, want %q", got, want)
	}
}

func TestWriteRefusals(t *testing.T) {
	s, f, project, id := writeServer(t)
	idle := runID(901)
	copyRun(t, fixture(t, "Done"), project, idle, nil)
	cases := []struct {
		name, route, run, body string
		header                 map[string]string
		want                   int
	}{
		{"reject without a reason", "reject", id, `{"gate":"design-gate","stop":"design"}`, nil, 422},
		{"reject with a blank reason", "reject", id, `{"gate":"design-gate","stop":"design","reason":"  "}`, nil, 422},
		{"reject with a reason of two lines", "reject", id, `{"gate":"design-gate","stop":"design","reason":"a\nb"}`, nil, 422},
		{"a gate that is not pending", "approve", id, `{"gate":"spec-gate"}`, nil, 409},
		{"a run with no gate waiting", "approve", idle, `{"gate":"design-gate","stop":"design"}`, nil, 409},
		{"another origin", "approve", id, `{"gate":"design-gate","stop":"design"}`, map[string]string{"Origin": "http://evil.example"}, 403},
		{"a form", "approve", id, `gate=design-gate`, map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, 403},
		{"no content type", "approve", id, `{"gate":"design-gate","stop":"design"}`, map[string]string{"Content-Type": ""}, 403},
		{"an unknown run", "approve", runID(999), `{"gate":"design-gate","stop":"design"}`, nil, 404},
		{"not a run id", "approve", "../x", `{"gate":"design-gate","stop":"design"}`, nil, 404},
		{"no run", "approve", "", `{"gate":"design-gate","stop":"design"}`, nil, 404},
		{"not json", "approve", id, `nope`, nil, 400},
	}
	for _, c := range cases {
		if w := post(s, c.route, c.run, c.body, c.header); w.Code != c.want {
			t.Errorf("%s = %d: %s; want %d", c.name, w.Code, w.Body, c.want)
		}
	}
	if f.count() != 0 {
		t.Errorf("a refusal started %d processes", f.count())
	}
}

func TestWriteRefusedWhileLocked(t *testing.T) {
	s, f, project, id := writeServer(t)
	unlock, err := run.Lock(run.Dir(project, id))
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if w := post(s, "approve", id, `{"gate":"design-gate","stop":"design"}`, nil); w.Code != http.StatusConflict {
		t.Errorf("= %d, want 409", w.Code)
	}
	if f.count() != 0 {
		t.Errorf("started %d", f.count())
	}
}

// When the server cannot tell whether a ygg works on the run, it starts no answer, says so, and names the command that
// takes the lock itself. The run is free for another answer after it.
func TestNoAnswerWhenItCannotTell(t *testing.T) {
	s, f, project, id := writeServer(t)
	path := filepath.Join(run.Dir(project, id), "lock")
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, path); err != nil { // a link to itself cannot be looked at
		t.Fatal(err)
	}
	s.project = filepath.Join(filepath.Dir(project), "slot book") // a folder with a space
	if err := os.Rename(project, s.project); err != nil {
		t.Fatal(err)
	}
	project = s.project
	path = filepath.Join(run.Dir(project, id), "lock")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, path); err != nil {
		t.Fatal(err)
	}
	for body, c := range map[string]struct{ verb, tail, unsent string }{
		`{"gate":"design-gate","stop":"design"}`:                {"approve", "", ""},
		`{"gate":"design-gate","stop":"design","note":"Yes."}`:  {"approve", ` --note "..."`, "Your note was not sent"},
		`{"gate":"design-gate","stop":"design","reason":"No."}`: {"reject", ` --reason "..."`, "Your reason was not sent"},
	} {
		verb := c.verb
		w := post(s, verb, id, body, nil)
		var got struct{ Error string }
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusConflict {
			t.Fatalf("%s = %d: %s", verb, w.Code, w.Body)
		}
		for _, want := range []string{"cannot tell whether a ygg works on this run", "Look at the stop first: ygg view status " + id + " --project '" + project + "'", "ygg run " + verb + " " + id + " design-gate --seen " + gateSeen() + " --project '" + project + "'" + c.tail, c.unsent} {
			if !strings.Contains(got.Error, want) {
				t.Errorf("%s: %q lacks %q", verb, got.Error, want)
			}
		}
		for _, not := range []string{"is running", "wait for", "ygg run resume"} {
			if strings.Contains(got.Error, not) {
				t.Errorf("%s: %q holds %q", verb, got.Error, not)
			}
		}
	}
	if f.count() != 0 {
		t.Errorf("started %d", f.count())
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if w := post(s, "approve", id, `{"gate":"design-gate","stop":"design"}`, nil); w.Code != http.StatusAccepted {
		t.Errorf("once it can tell = %d: %s", w.Code, w.Body)
	}
}

func TestStarterFailureFreesTheRun(t *testing.T) {
	s, f, _, id := writeServer(t)
	f.err = os.ErrPermission
	w := post(s, "approve", id, `{"gate":"design-gate","stop":"design"}`, nil)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("= %d, want 500", w.Code)
	}
	if !strings.Contains(w.Body.String(), "could not start ygg run approve") {
		t.Errorf("body = %s, want it to say could not start ygg run approve", w.Body.String())
	}
	f.err = nil
	if w := post(s, "approve", id, `{"gate":"design-gate","stop":"design"}`, nil); w.Code != http.StatusAccepted {
		t.Errorf("after a failed start = %d, want 202", w.Code)
	}
}

// TestOnlyTwoRoutesWrite: every route but approve and reject refuses POST.
func TestOnlyTwoRoutesWrite(t *testing.T) {
	s, _, _, id := writeServer(t)
	for _, route := range []string{"", "a/page.js", "api/store", "api/view", "api/prompt", "api/runs", "api/run"} {
		for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
			if w := ask(s, m, base(s)+route+"?run="+id, nil); w.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s %q = %d, want 405", m, route, w.Code)
			}
		}
	}
	for _, route := range []string{"api/approve", "api/reject"} {
		if w := ask(s, http.MethodGet, base(s)+route+"?run="+id, nil); w.Code != http.StatusMethodNotAllowed {
			t.Errorf("GET %s = %d, want 405", route, w.Code)
		}
	}
}

// probeRecorder records each engine probed and answers with err.
type probeRecorder struct {
	mu      sync.Mutex
	engines []string
	err     error
}

func (p *probeRecorder) probe(ctx context.Context, engine string) error {
	if _, ok := ctx.Deadline(); !ok {
		return errors.New("probe context has no deadline")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.engines = append(p.engines, engine)
	return p.err
}

func (p *probeRecorder) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.engines)
}

// probedServer is a writeServer whose engine is "unix:///x.sock" and whose probe is pr, with a sink recording opens.
func probedServer(t *testing.T, pr *probeRecorder) (*Server, *fakeStarter, string, string, *int) {
	t.Helper()
	project := t.TempDir()
	id := runID(900)
	copyRun(t, fixture(t, "Gate"), project, id, nil)
	f := &fakeStarter{}
	opened := new(int)
	sink := func(p, r, g, verb string) (*os.File, error) { *opened++; return os.Open(os.DevNull) }
	cfg := &schema.Factory{Sandbox: &schema.Sandbox{Engine: "unix:///x.sock"}}
	s := newServer(t, Options{Config: cfg, ConfigPath: "factory.yaml", Project: project, Start: f.start, Output: sink, Probe: pr.probe})
	return s, f, project, id, opened
}

func TestAnswerRefusedWhenEngineDoesNotAnswer(t *testing.T) {
	for _, tc := range []struct{ route, body string }{
		{"approve", `{"gate":"design-gate","stop":"design","note":"ok"}`},
		{"reject", `{"gate":"design-gate","stop":"design","reason":"No."}`},
	} {
		t.Run(tc.route, func(t *testing.T) {
			pr := &probeRecorder{err: errors.New("connection refused")}
			s, f, project, id, opened := probedServer(t, pr)
			w := post(s, tc.route, id, tc.body, nil)
			if w.Code != http.StatusServiceUnavailable {
				t.Fatalf("= %d: %s", w.Code, w.Body)
			}
			if !strings.Contains(w.Body.String(), "unix:///x.sock") || !strings.Contains(w.Body.String(), "doesn't answer") {
				t.Errorf("body %s, want engine name and %q", w.Body, "doesn't answer")
			}
			if pr.count() != 1 || pr.engines[0] != "unix:///x.sock" {
				t.Errorf("probe engines %v, want one unix:///x.sock", pr.engines)
			}
			if f.count() != 0 {
				t.Errorf("started %d processes, want 0", f.count())
			}
			if *opened != 0 {
				t.Errorf("opened %d answer logs, want 0", *opened)
			}
			st, err := run.LoadState(run.Dir(project, id))
			if err != nil || st.Pending != "design-gate" {
				t.Errorf("state pending %q err %v, want design-gate", st.Pending, err)
			}
			// Not refused as being answered: a second POST probes again and is refused again with 503.
			if w := post(s, tc.route, id, tc.body, nil); w.Code != http.StatusServiceUnavailable {
				t.Errorf("second POST = %d: %s, want 503", w.Code, w.Body)
			}
			if f.count() != 0 {
				t.Errorf("after second POST started %d processes, want 0", f.count())
			}
		})
	}
}

func TestAnswerAcceptedWhenEngineAnswers(t *testing.T) {
	for _, tc := range []struct{ route, body string }{
		{"approve", `{"gate":"design-gate","stop":"design","note":"ok"}`},
		{"reject", `{"gate":"design-gate","stop":"design","reason":"No."}`},
	} {
		t.Run(tc.route, func(t *testing.T) {
			pr := &probeRecorder{}
			s, f, _, id, _ := probedServer(t, pr)
			w := post(s, tc.route, id, tc.body, nil)
			if w.Code != http.StatusAccepted {
				t.Fatalf("= %d: %s", w.Code, w.Body)
			}
			var got map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got["run"] != id || got["gate"] != "design-gate" || got["started"] != true {
				t.Fatalf("answer %s", w.Body)
			}
			if f.count() != 1 {
				t.Errorf("started %d processes, want 1", f.count())
			}
			if pr.count() != 1 {
				t.Errorf("probe called %d times, want 1", pr.count())
			}
		})
	}
}

func TestAnswerAcceptedWhenNoEngine(t *testing.T) {
	project := t.TempDir()
	id := runID(900)
	copyRun(t, fixture(t, "Gate"), project, id, nil)
	f := &fakeStarter{}
	pr := &probeRecorder{err: errors.New("must not be called")}
	s := newServer(t, Options{Config: &schema.Factory{Sandbox: &schema.Sandbox{}}, ConfigPath: "factory.yaml", Project: project, Start: f.start, Probe: pr.probe})
	if w := post(s, "approve", id, `{"gate":"design-gate","stop":"design"}`, nil); w.Code != http.StatusAccepted {
		t.Fatalf("= %d: %s", w.Code, w.Body)
	}
	if pr.count() != 0 {
		t.Errorf("probe called %d times, want 0 with no engine", pr.count())
	}
	if f.count() != 1 {
		t.Errorf("started %d processes, want 1", f.count())
	}
}

func TestAnswerProbeNotCalledForEarlierRefusals(t *testing.T) {
	pr := &probeRecorder{err: errors.New("connection refused")}
	s, f, project, id, _ := probedServer(t, pr)
	idle := runID(901)
	copyRun(t, fixture(t, "Done"), project, idle, nil)
	cases := []struct {
		name, route, run, body string
		header                 map[string]string
		want                   int
	}{
		{"another origin", "approve", id, `{"gate":"design-gate","stop":"design"}`, map[string]string{"Origin": "http://evil.example"}, 403},
		{"unknown run", "approve", runID(999), `{"gate":"design-gate","stop":"design"}`, nil, 404},
		{"not json", "approve", id, `nope`, nil, 400},
		{"no gate", "approve", id, `{}`, nil, 422},
		{"reject without reason", "reject", id, `{"gate":"design-gate","stop":"design"}`, nil, 422},
		{"wrong gate", "approve", id, `{"gate":"spec-gate"}`, nil, 409},
		{"no gate waiting", "approve", idle, `{"gate":"design-gate","stop":"design"}`, nil, 409},
	}
	for _, c := range cases {
		if w := post(s, c.route, c.run, c.body, c.header); w.Code != c.want {
			t.Errorf("%s = %d: %s; want %d", c.name, w.Code, w.Body, c.want)
		}
	}
	unlock, err := run.Lock(run.Dir(project, id))
	if err != nil {
		t.Fatal(err)
	}
	if w := post(s, "approve", id, `{"gate":"design-gate","stop":"design"}`, nil); w.Code != http.StatusConflict {
		t.Errorf("locked = %d: %s, want 409", w.Code, w.Body)
	}
	unlock()
	if pr.count() != 0 {
		t.Errorf("probe called %d times for earlier refusals, want 0", pr.count())
	}
	if f.count() != 0 {
		t.Errorf("started %d processes, want 0", f.count())
	}
}

func TestOutputSinkIsGiven(t *testing.T) {
	project := t.TempDir()
	id := runID(902)
	copyRun(t, fixture(t, "Gate"), project, id, nil)
	f := &fakeStarter{}
	var gotVerb string
	sink := func(p, r, g, verb string) (*os.File, error) { gotVerb = verb; return os.Open(os.DevNull) }
	s := newServer(t, Options{Config: &schema.Factory{}, ConfigPath: "factory.yaml", Project: project, Start: f.start, Output: sink})
	if w := post(s, "approve", id, `{"gate":"design-gate","stop":"design"}`, nil); w.Code != http.StatusAccepted {
		t.Fatalf("= %d: %s", w.Code, w.Body)
	}
	if gotVerb != "approve" || f.started[0].Out == nil {
		t.Errorf("sink verb %q, out %v", gotVerb, f.started[0].Out)
	}
}

// The test process is also the program a Starter starts: with this variable set it writes the names of its
// environment to the file named and ends.
const namesTo = "YGG_TEST_WRITE_NAMES_TO"

func TestHelperWritesItsVariableNames(t *testing.T) {
	t.Parallel()
	path := os.Getenv(namesTo)
	if path == "" {
		return
	}
	var names []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		names = append(names, name)
	}
	if err := os.WriteFile(path, []byte(strings.Join(names, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAStartedYggGetsTheCredentialVariables(t *testing.T) {
	t.Parallel()
	environ := []string{"PATH=/usr/bin:/bin", "CLAUDE_CODE_OAUTH_TOKEN=made-up-claude",
		"OPENROUTER_API_KEY=made-up-openrouter", "SHOP_PAT=made-up-shop"}
	holder := credentials.New(&schema.Factory{}, environ, nil, true)
	t.Cleanup(holder.Close)

	t.Run("the server gives its starter the environment", func(t *testing.T) {
		t.Parallel()
		project := t.TempDir()
		id := runID(900)
		copyRun(t, fixture(t, "Gate"), project, id, nil)
		f := &fakeStarter{}
		s := newServer(t, Options{Config: &schema.Factory{}, ConfigPath: "factory.yaml", Project: project, Start: f.start, Credentials: holder})
		if w := post(s, "approve", id, `{"gate":"design-gate","stop":"design"}`, nil); w.Code != http.StatusAccepted {
			t.Fatalf("approve: %d %s", w.Code, w.Body)
		}
		if got := f.started[0].Env; !slices.Equal(got, environ) {
			t.Errorf("Command.Env = %q, want %q", got, environ)
		}
		close(f.release[0])
	})

	t.Run("the default starter runs the process with it", func(t *testing.T) {
		t.Parallel()
		out := filepath.Join(t.TempDir(), "names")
		null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer null.Close()
		wait, err := startYgg(Command{Args: []string{"-test.run=^TestHelperWritesItsVariableNames$"}, Out: null,
			Env: append(slices.Clone(environ), namesTo+"="+out)})
		if err != nil {
			t.Fatal(err)
		}
		if err := wait(); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		names := strings.Fields(string(b))
		for _, want := range []string{"CLAUDE_CODE_OAUTH_TOKEN", "OPENROUTER_API_KEY", "SHOP_PAT"} {
			if !slices.Contains(names, want) {
				t.Errorf("the started process has no %s: %q", want, names)
			}
		}
	})
}

// The page's answer counts only with the code of the stop that waits (change a-run-that-waits, T003): a page that was
// loaded at an earlier stop is refused, also when the node, the approval point and the time are the same, and a stop of
// an older ygg takes no answer.
func TestAnAnswerNeedsTheCodeOfTheStop(t *testing.T) {
	s, f, project, _ := writeServer(t)
	id := runID(930)
	dir := copyRun(t, fixture(t, "Gate"), project, id, nil)
	if !regexp.MustCompile(`^[0-9a-f]{8}$`).MatchString(gateSeen()) {
		t.Fatalf("the view gives the code %q", gateSeen())
	}
	for _, seen := range []string{"00000000", ""} {
		w := post(s, "approve", id, `{"gate":"design-gate","stop":"design","seen":"`+seen+`"}`, nil)
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "Load the page again") || !strings.Contains(w.Body.String(), `"earlier_stop":true`) {
			t.Errorf("the code %q = %d: %s; want 409 for an earlier stop", seen, w.Code, w.Body)
		}
		if strings.Contains(w.Body.String(), gateSeen()) {
			t.Errorf("the refusal gives the code: %s", w.Body)
		}
	}
	st, err := run.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	st.Stop = nil
	b, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	writeTo(t, filepath.Join(dir, "run.json"), string(b))
	w := post(s, "approve", id, `{"gate":"design-gate","stop":"design"}`, nil)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "ygg run resume "+id) || strings.Contains(w.Body.String(), "earlier_stop") {
		t.Errorf("a stop with no record = %d: %s; want 409 that names ygg run resume", w.Code, w.Body)
	}
	if f.count() != 0 {
		t.Errorf("%d processes were started", f.count())
	}
}
