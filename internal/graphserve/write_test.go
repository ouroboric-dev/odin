package graphserve

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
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

func post(s *Server, route, runID, body string, header map[string]string) *httptest.ResponseRecorder {
	target := base(s) + "api/" + route
	if runID != "" {
		target += "?run=" + url.QueryEscape(runID)
	}
	req := httptest.NewRequest(http.MethodPost, "http://"+host+target, strings.NewReader(body))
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
	w := post(s, "approve", id, `{"gate":"design-gate","note":"Looks right."}`, nil)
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
	want := []string{"approve", id, "design-gate", "--project", project, "--note", "Looks right."}
	if g := f.started[0].Args; strings.Join(g, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("args %q, want %q", g, want)
	}
	// A second answer while the first runs.
	if w := post(s, "approve", id, `{"gate":"design-gate"}`, nil); w.Code != http.StatusConflict {
		t.Errorf("second answer = %d, want 409", w.Code)
	}
	if w := post(s, "reject", id, `{"gate":"design-gate","reason":"No."}`, nil); w.Code != http.StatusConflict {
		t.Errorf("reject while approve runs = %d, want 409", w.Code)
	}
	if f.count() != 1 {
		t.Errorf("started %d processes, want still 1", f.count())
	}
	// The process ends: the run is free again.
	close(f.release[0])
	for i := 0; i < 200 && post(s, "approve", id, `{"gate":"design-gate"}`, nil).Code != http.StatusAccepted; i++ {
	}
	if f.count() != 2 {
		t.Errorf("after the first ended, started %d, want 2", f.count())
	}
}

func TestRejectArgs(t *testing.T) {
	s, f, project, id := writeServer(t)
	if w := post(s, "reject", id, `{"gate":"design-gate","reason":"Name the users."}`, nil); w.Code != http.StatusAccepted {
		t.Fatalf("= %d: %s", w.Code, w.Body)
	}
	want := []string{"reject", id, "design-gate", "--project", project, "--reason", "Name the users."}
	if g := f.started[0].Args; strings.Join(g, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("args %q, want %q", g, want)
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
		{"reject without a reason", "reject", id, `{"gate":"design-gate"}`, nil, 422},
		{"reject with a blank reason", "reject", id, `{"gate":"design-gate","reason":"  "}`, nil, 422},
		{"reject with a reason of two lines", "reject", id, `{"gate":"design-gate","reason":"a\nb"}`, nil, 422},
		{"a gate that is not pending", "approve", id, `{"gate":"spec-gate"}`, nil, 409},
		{"a run with no gate waiting", "approve", idle, `{"gate":"design-gate"}`, nil, 409},
		{"another origin", "approve", id, `{"gate":"design-gate"}`, map[string]string{"Origin": "http://evil.example"}, 403},
		{"a form", "approve", id, `gate=design-gate`, map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, 403},
		{"no content type", "approve", id, `{"gate":"design-gate"}`, map[string]string{"Content-Type": ""}, 403},
		{"an unknown run", "approve", runID(999), `{"gate":"design-gate"}`, nil, 404},
		{"not a run id", "approve", "../x", `{"gate":"design-gate"}`, nil, 404},
		{"no run", "approve", "", `{"gate":"design-gate"}`, nil, 404},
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
	if w := post(s, "approve", id, `{"gate":"design-gate"}`, nil); w.Code != http.StatusConflict {
		t.Errorf("= %d, want 409", w.Code)
	}
	if f.count() != 0 {
		t.Errorf("started %d", f.count())
	}
}

func TestStarterFailureFreesTheRun(t *testing.T) {
	s, f, _, id := writeServer(t)
	f.err = os.ErrPermission
	if w := post(s, "approve", id, `{"gate":"design-gate"}`, nil); w.Code != http.StatusInternalServerError {
		t.Fatalf("= %d, want 500", w.Code)
	}
	f.err = nil
	if w := post(s, "approve", id, `{"gate":"design-gate"}`, nil); w.Code != http.StatusAccepted {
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

func TestOutputSinkIsGiven(t *testing.T) {
	project := t.TempDir()
	id := runID(902)
	copyRun(t, fixture(t, "Gate"), project, id, nil)
	f := &fakeStarter{}
	var gotVerb string
	sink := func(p, r, g, verb string) (*os.File, error) { gotVerb = verb; return os.Open(os.DevNull) }
	s := newServer(t, Options{Config: &schema.Factory{}, ConfigPath: "factory.yaml", Project: project, Start: f.start, Output: sink})
	if w := post(s, "approve", id, `{"gate":"design-gate"}`, nil); w.Code != http.StatusAccepted {
		t.Fatalf("= %d: %s", w.Code, w.Body)
	}
	if gotVerb != "approve" || f.started[0].Out == nil {
		t.Errorf("sink verb %q, out %v", gotVerb, f.started[0].Out)
	}
}
