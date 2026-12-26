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

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runindex"
	"github.com/ouroboric-dev/odin/internal/workspace"
)

// The dashboard (run-dashboard-workspaces spec §3.5 and §4): the workspaces of the operator's list, each with the run
// page over the runs the index holds for it.

// fakeSource is a workspace list and an index in memory, read again for every request.
type fakeSource struct {
	mu         sync.Mutex
	workspaces []workspace.Entry
	runs       map[string][]runindex.Ref // by workspace, "" for the runs of no workspace
	err        error
}

func (f *fakeSource) Workspaces() ([]workspace.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	return slices.Clone(f.workspaces), nil
}

func (f *fakeSource) Runs(name string) ([]runindex.Ref, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	return slices.Clone(f.runs[name]), nil
}

func (f *fakeSource) All() ([]runindex.Ref, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	var all []runindex.Ref
	for _, refs := range f.runs {
		all = append(all, refs...)
	}
	return all, nil
}

func (f *fakeSource) add(name, dir string, product string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runs[name] = append(f.runs[name], runindex.Ref{Run: filepath.Base(dir), Workspace: name, Dir: dir, Product: product})
}

// dashboard is a dashboard over projects of made-up runs, in two workspaces and none:
//
//	example-studio: gate (project a, waiting at design-gate), done (project b), live (project a, running, its lock held)
//	other:          otherGate (project b, waiting at design-gate)
//	unassigned:     loose (project c)
type dashboard struct {
	d                       *Dashboard
	src                     *fakeSource
	start                   *fakeStarter
	sinks                   *[]string // the project each answer's output was opened for
	studio, otherDir        string    // the workspaces' folders
	a, b, c                 string    // the projects
	gate, done, live, loose string    // run ids
	otherGate               string
	cfg                     string // the operator's config folder of a clean test (clean_test.go), else ""
	mu                      sync.Mutex
}

func newDashboard(t *testing.T) *dashboard {
	t.Helper()
	x := &dashboard{studio: t.TempDir(), otherDir: t.TempDir(), a: t.TempDir(), b: t.TempDir(), c: t.TempDir(),
		gate: runID(1001), done: runID(1002), live: runID(1003), loose: runID(1004), otherGate: runID(1005)}
	x.src = &fakeSource{
		workspaces: []workspace.Entry{{Name: "example-studio", Dir: x.studio}, {Name: "other", Dir: x.otherDir}},
		runs:       map[string][]runindex.Ref{},
	}
	x.src.add("example-studio", copyRun(t, fixture(t, "Gate"), x.a, x.gate, nil), "alpha")
	x.src.add("example-studio", copyRun(t, fixture(t, "Done"), x.b, x.done, nil), "beta")
	liveDir := copyRun(t, fixture(t, "Done"), x.a, x.live, func(st *run.State) { st.Status = run.StatusRunning })
	x.src.add("example-studio", liveDir, "alpha")
	x.src.add("other", copyRun(t, fixture(t, "Gate"), x.b, x.otherGate, nil), "beta")
	x.src.add("", copyRun(t, fixture(t, "Done"), x.c, x.loose, nil), "")
	unlock, err := run.Lock(liveDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(unlock)
	x.start = &fakeStarter{}
	sinks := []string{}
	x.sinks = &sinks
	sink := func(project, id, gate, verb string) (*os.File, error) {
		x.mu.Lock()
		*x.sinks = append(*x.sinks, project)
		x.mu.Unlock()
		return os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	}
	d, err := NewDashboard(DashboardOptions{Source: x.src, Start: x.start.start, Output: sink})
	if err != nil {
		t.Fatal(err)
	}
	x.d = d
	return x
}

// root is the start of every route of the dashboard.
func (x *dashboard) root() string { return "/g/" + x.d.Key() + "/" }

// runs is the start of the run page's routes of workspace ws.
func (x *dashboard) runs(ws string) string { return x.root() + ws + "/runs/" }

// dask makes one request of the dashboard's handler in memory. target is the path and the query as a client writes
// them, escapes included: %2F in target reaches the handler as a client's would.
func dask(d *Dashboard, method, target string, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://"+host+"/", asked(`{"gate":"design-gate","stop":"design"}`))
	u, err := url.Parse(target)
	if err != nil {
		panic(err)
	}
	req.URL = u
	req.RequestURI = target
	req.Host = host
	for k, v := range header {
		switch {
		case k == "Host":
			req.Host = v
		case v == "":
			req.Header.Del(k)
		default:
			req.Header.Set(k, v)
		}
	}
	w := httptest.NewRecorder()
	d.Handler(port).ServeHTTP(w, req)
	return w
}

func dget(t *testing.T, d *Dashboard, target string) *httptest.ResponseRecorder {
	t.Helper()
	w := dask(d, http.MethodGet, target, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s = %d: %s", target, w.Code, w.Body)
	}
	return w
}

// dpost asks for an answer of the run id through workspace ws.
func dpost(x *dashboard, ws, verb, id, body string, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "http://"+host+x.runs(ws)+"api/"+verb+"?run="+url.QueryEscape(id), asked(body))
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

func runListAnswer(t *testing.T, w *httptest.ResponseRecorder) schema.RunList {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("runs = %d: %s", w.Code, w.Body)
	}
	l, err := schema.Decode[schema.RunList](schema.ContractRunList, w.Body.Bytes())
	if err != nil {
		t.Fatalf("the run list does not hold to its contract: %v\n%s", err, w.Body)
	}
	return l
}

func listIDs(l schema.RunList) []string {
	var ids []string
	for _, e := range l.Runs {
		ids = append(ids, e.ID)
	}
	slices.Sort(ids)
	return ids
}

func TestNewDashboardKey(t *testing.T) {
	src := &fakeSource{runs: map[string][]runindex.Ref{}}
	a, err := NewDashboard(DashboardOptions{Source: src})
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewDashboard(DashboardOptions{Source: src})
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(a.Key()) || a.Key() == b.Key() {
		t.Errorf("the new keys are %q and %q, want two of 16 random bytes in hex", a.Key(), b.Key())
	}
	given := "0123456789abcdef0123456789abcdef"
	c, err := NewDashboard(DashboardOptions{Source: src, Key: given})
	if err != nil || c.Key() != given {
		t.Errorf("the given key: %v, %q", err, c.Key())
	}
	for _, bad := range []string{"0123456789abcdef0123456789abcde", "0123456789abcdef0123456789abcdef0", "0123456789ABCDEF0123456789ABCDEF",
		"0123456789abcdef0123456789abcdeg", "../../etc/passwd/0123456789abcdef"} {
		if _, err := NewDashboard(DashboardOptions{Source: src, Key: bad}); err == nil {
			t.Errorf("the key %q is taken", bad)
		}
	}
	if _, err := NewDashboard(DashboardOptions{}); err == nil {
		t.Error("a dashboard with no source is made")
	}
}

// TestDashboardRoutes: the table of spec §3.5, route by route.
func TestDashboardRoutes(t *testing.T) {
	x := newDashboard(t)
	d := x.d
	headers := func(t *testing.T, w *httptest.ResponseRecorder, kind string) {
		t.Helper()
		if got := w.Header().Get("Content-Type"); got != kind {
			t.Errorf("served as %q, want %q", got, kind)
		}
		for k, v := range map[string]string{"Cache-Control": "no-store", "X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer"} {
			if got := w.Header().Get(k); got != v {
				t.Errorf("%s is %q, want %q", k, got, v)
			}
		}
	}

	t.Run("the landing page and its files", func(t *testing.T) {
		w := dget(t, d, x.root())
		headers(t, w, "text/html; charset=utf-8")
		if !strings.Contains(w.Body.String(), `id="workspaces"`) {
			t.Errorf("the landing page is served: %.200s", w.Body)
		}
		for _, name := range []string{"page.css", "tokens.css", "page.js", "workspaces.js", "mode.js", "logo/logo.svg", "fonts/Inter-Regular.woff2"} {
			headers(t, dget(t, d, x.root()+"a/"+name), kindOf(name))
		}
		if kindOf("page.css") != "text/css; charset=utf-8" || kindOf("page.js") != "text/javascript; charset=utf-8" {
			t.Error("the files are not served as stylesheet and script")
		}
		// The page file is never an asset, and the run page's own scripts are not the landing page's.
		for _, name := range []string{"page.html", "runs.js", "detail.js", "", "logo", "../page.html", "a/page.css"} {
			if w := dask(d, http.MethodGet, x.root()+"a/"+name, nil); w.Code != http.StatusNotFound {
				t.Errorf("GET a/%s = %d, want 404", name, w.Code)
			}
		}
		// The run page's files are the run page's, under each workspace's path.
		dget(t, d, x.runs("example-studio")+"a/runs.js")
	})
	t.Run("api/workspaces", func(t *testing.T) {
		w := dget(t, d, x.root()+"api/workspaces")
		headers(t, w, "application/json")
		l, err := schema.Decode[schema.WorkspaceList](schema.ContractWorkspaceList, w.Body.Bytes())
		if err != nil {
			t.Fatalf("the list does not hold to its contract: %v\n%s", err, w.Body)
		}
		want := []schema.WorkspaceListEntry{{Name: "example-studio", Running: 1, Total: 3}, {Name: "other", Running: 0, Total: 1},
			{Name: "unassigned", Running: 0, Total: 1}}
		if !slices.Equal(l.Workspaces, want) {
			t.Errorf("the workspaces are %+v, want %+v", l.Workspaces, want)
		}
	})
	t.Run("unassigned is listed only when it has runs", func(t *testing.T) {
		src := &fakeSource{workspaces: []workspace.Entry{{Name: "example-studio", Dir: x.studio}}, runs: map[string][]runindex.Ref{}}
		e, err := NewDashboard(DashboardOptions{Source: src})
		if err != nil {
			t.Fatal(err)
		}
		w := dget(t, e, "/g/"+e.Key()+"/api/workspaces")
		if got, want := strings.TrimSpace(w.Body.String()), `{"workspaces":[{"name":"example-studio","running":0,"total":0}]}`; got != want {
			t.Errorf("the list is %s, want %s", got, want)
		}
		empty := &fakeSource{runs: map[string][]runindex.Ref{}}
		if e, err = NewDashboard(DashboardOptions{Source: empty}); err != nil {
			t.Fatal(err)
		}
		w = dget(t, e, "/g/"+e.Key()+"/api/workspaces")
		if got, want := strings.TrimSpace(w.Body.String()), `{"workspaces":[]}`; got != want {
			t.Errorf("no workspace is %s, want %s", got, want)
		}
	})
	t.Run("<ws>/runs/", func(t *testing.T) {
		w := dget(t, d, x.runs("example-studio"))
		headers(t, w, "text/html; charset=utf-8")
		if !strings.Contains(w.Body.String(), "<title>Ouroboric</title>") {
			t.Errorf("the run page is served: %.200s", w.Body)
		}
		dget(t, d, x.runs("unassigned"))
	})
	t.Run("<ws>/runs/a/...", func(t *testing.T) {
		for name, kind := range map[string]string{"page.css": "text/css; charset=utf-8", "page.js": "text/javascript; charset=utf-8",
			"logo/logo.svg": "image/svg+xml", "fonts/Inter-Regular.woff2": "font/woff2"} {
			w := dget(t, d, x.runs("example-studio")+"a/"+name)
			headers(t, w, kind)
			if w.Body.Len() == 0 {
				t.Errorf("a/%s is empty", name)
			}
		}
		if w := dask(d, http.MethodGet, x.runs("example-studio")+"a/page.html", nil); w.Code != http.StatusNotFound {
			t.Errorf("a/page.html = %d, want 404", w.Code)
		}
	})
	t.Run("<ws>/runs/api/runs", func(t *testing.T) {
		w := dget(t, d, x.runs("example-studio")+"api/runs")
		headers(t, w, "application/json")
		l := runListAnswer(t, w)
		if l.Project != x.studio {
			t.Errorf("the list's project is %q, want the workspace's folder %q", l.Project, x.studio)
		}
		if got, want := listIDs(l), []string{x.gate, x.done, x.live}; !slices.Equal(got, want) {
			t.Errorf("the runs are %v, want %v", got, want)
		}
		for _, e := range l.Runs {
			if e.ID == x.live && (e.State == nil || *e.State != "running") {
				t.Errorf("the live run's entry is %+v", e)
			}
			if e.ID == x.done && (e.Product == nil || *e.Product != "beta") {
				t.Errorf("the done run's product is %v, want the index's", e.Product)
			}
		}
		u := runListAnswer(t, dget(t, d, x.runs("unassigned")+"api/runs"))
		if got, want := listIDs(u), []string{x.loose}; !slices.Equal(got, want) || u.Project != "" {
			t.Errorf("unassigned holds %v in %q, want %v in no folder", got, u.Project, want)
		}
	})
	t.Run("<ws>/runs/api/run?id=", func(t *testing.T) {
		w := dget(t, d, x.runs("example-studio")+"api/run?id="+x.gate)
		headers(t, w, "application/json")
		if v := runViewAnswer(t, w); v.Run.ID != x.gate || v.Waiting == nil {
			t.Errorf("the view is of %s, waiting %v", v.Run.ID, v.Waiting)
		}
	})
	t.Run("<ws>/runs/api/view?run=", func(t *testing.T) {
		w := dget(t, d, x.runs("example-studio")+"api/view?run="+x.gate)
		headers(t, w, "application/json")
		if v := viewAnswer(t, w); len(v.Nodes) == 0 {
			t.Error("the map of the pinned pack has no node")
		}
	})
	t.Run("<ws>/runs/api/approve and reject", func(t *testing.T) {
		if w := dpost(x, "example-studio", "reject", x.gate, `{"gate":"design-gate","stop":"design","reason":"No."}`, nil); w.Code != http.StatusAccepted {
			t.Fatalf("reject = %d: %s", w.Code, w.Body)
		}
		close(x.start.release[0])
		var w *httptest.ResponseRecorder
		for i := 0; i < 200; i++ {
			if w = dpost(x, "example-studio", "approve", x.gate, `{"gate":"design-gate","stop":"design"}`, nil); w.Code == http.StatusAccepted {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if w.Code != http.StatusAccepted {
			t.Fatalf("approve = %d: %s", w.Code, w.Body)
		}
		headers(t, w, "application/json")
	})
}

// TestDashboardRefusals: spec §3.5's refusals and review focus 7.
func TestDashboardRefusals(t *testing.T) {
	x := newDashboard(t)
	d := x.d
	key := d.Key()
	gets := []string{x.root(), x.root() + "a/page.css", x.root() + "api/workspaces", x.runs("example-studio"), x.runs("example-studio") + "a/page.css",
		x.runs("example-studio") + "api/runs", x.runs("example-studio") + "api/run?id=" + x.gate,
		x.runs("example-studio") + "api/view?run=" + x.gate}

	t.Run("another Host", func(t *testing.T) {
		for _, h := range []string{"evil.example", "evil.example:4321", "127.0.0.1:9999", "127.0.0.1", "localhost", "[::1]:4321"} {
			for _, target := range append(gets, "/g/wrong/") {
				w := dask(d, http.MethodGet, target, map[string]string{"Host": h})
				if w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), key) {
					t.Errorf("GET %s as %q = %d %q, want 403 without the key", target, h, w.Code, w.Body)
				}
			}
		}
		if w := dask(d, http.MethodGet, x.root()+"api/workspaces", map[string]string{"Host": "localhost:4321"}); w.Code != http.StatusOK {
			t.Errorf("localhost with the port = %d, want 200", w.Code)
		}
	})
	t.Run("a key that differs is an unknown path", func(t *testing.T) {
		last := "0"
		if key[31] == '0' {
			last = "1"
		}
		near := key[:31] + last
		for _, target := range []string{"/g/" + near + "/api/workspaces", "/g/" + near + "/example-studio/runs/",
			"/g/" + near + "/example-studio/runs/api/runs", "/g/" + key[:31] + "/api/workspaces", "/g/" + key + "0/api/workspaces",
			"/g/" + strings.ToUpper(key) + "/api/workspaces", "/g//api/workspaces", "/g/", "/", "/api/workspaces"} {
			if w := dask(d, http.MethodGet, target, nil); w.Code != http.StatusNotFound {
				t.Errorf("GET %s = %d, want 404", target, w.Code)
			}
		}
	})
	t.Run("a method the route does not take", func(t *testing.T) {
		for _, target := range gets {
			for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodHead} {
				w := dask(d, m, target, map[string]string{"Content-Type": "application/json", "Origin": "http://" + host})
				if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != http.MethodGet {
					t.Errorf("%s %s = %d, Allow %q; want 405 and GET", m, target, w.Code, w.Header().Get("Allow"))
				}
			}
		}
		for _, verb := range []string{"approve", "reject"} {
			for _, m := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
				w := dask(d, m, x.runs("example-studio")+"api/"+verb+"?run="+x.gate, nil)
				if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != http.MethodPost {
					t.Errorf("%s %s = %d, Allow %q; want 405 and POST", m, verb, w.Code, w.Header().Get("Allow"))
				}
			}
		}
	})
	t.Run("a workspace that is not one", func(t *testing.T) {
		for _, ws := range []string{"nope", "..", ".", "a%2Fb", "example-studio%2F..", "Example-Studio", "EXAMPLE-STUDIO", "a", "api",
			"", "%2E%2E", "example-studio%00", "example studio", "-x"} {
			for _, sub := range []string{"", "a/page.css", "api/runs", "api/run?id=" + x.gate, "api/view?run=" + x.gate} {
				target := x.root() + ws + "/runs/" + sub
				if w := dask(d, http.MethodGet, target, nil); w.Code != http.StatusNotFound {
					t.Errorf("GET %s = %d, want 404", target, w.Code)
				}
			}
		}
	})
	t.Run("a path outside the table", func(t *testing.T) {
		for _, target := range []string{x.root() + "example-studio", x.root() + "example-studio/", x.root() + "example-studio/runs",
			x.root() + "example-studio/runs/api/store", x.root() + "example-studio/runs/api/prompt?node=x",
			x.root() + "example-studio/runs/api/view?pack=alpha", x.root() + "example-studio/runs/api/view",
			x.root() + "example-studio/runs/api/runs/", x.root() + "example-studio/runs/runs/", x.root() + "example-studio/other/",
			x.root() + "api/store", x.root() + "api/runs", x.root() + "api/workspaces/", x.root() + "unassigned/runs/x"} {
			if w := dask(d, http.MethodGet, target, nil); w.Code != http.StatusNotFound {
				t.Errorf("GET %s = %d, want 404", target, w.Code)
			}
		}
	})
	t.Run("a run the index does not hold for the workspace", func(t *testing.T) {
		for _, c := range []struct{ ws, query string }{
			{"example-studio", "id=" + runID(9999)},
			{"example-studio", "id=" + x.otherGate}, // a run of another workspace
			{"other", "id=" + x.gate},
			{"unassigned", "id=" + x.gate},
			{"example-studio", "id=..%2F" + x.gate},
			{"example-studio", "id=" + x.gate + "%2F.."},
			{"example-studio", "id="},
			{"example-studio", ""},
			{"example-studio", "id=" + x.gate + "&id=" + x.gate},
		} {
			for _, route := range []string{"api/run?" + c.query, "api/view?" + strings.ReplaceAll(c.query, "id=", "run=")} {
				target := x.runs(c.ws) + route
				w := dask(d, http.MethodGet, target, nil)
				if w.Code != http.StatusNotFound {
					t.Errorf("GET %s = %d, want 404", target, w.Code)
				}
			}
		}
	})
	t.Run("an index line whose folder is not the run's", func(t *testing.T) {
		// The project of each line holds a run folder of the id too: only the line's own folder may be opened.
		bad, relative, unclean := runID(1101), runID(1102), runID(1103)
		for _, id := range []string{bad, relative, unclean} {
			copyRun(t, fixture(t, "Gate"), x.b, id, nil)
		}
		x.src.mu.Lock()
		x.src.runs["example-studio"] = append(x.src.runs["example-studio"],
			runindex.Ref{Run: bad, Workspace: "example-studio", Dir: run.Dir(x.b, x.done)}, // the folder of another id
			runindex.Ref{Run: relative, Workspace: "example-studio", Dir: filepath.Join(".factory", "runs", relative)},
			runindex.Ref{Run: unclean, Workspace: "example-studio", Dir: x.b + "/.factory/runs/../runs/" + unclean},
		)
		x.src.mu.Unlock()
		for _, id := range []string{bad, relative, unclean} {
			for _, route := range []string{"api/run?id=" + id, "api/view?run=" + id} {
				if w := dask(d, http.MethodGet, x.runs("example-studio")+route, nil); w.Code != http.StatusNotFound {
					t.Errorf("GET %s = %d, want 404", route, w.Code)
				}
			}
			if w := dpost(x, "example-studio", "approve", id, `{"gate":"design-gate","stop":"design"}`, nil); w.Code != http.StatusNotFound {
				t.Errorf("approve %s = %d, want 404", id, w.Code)
			}
		}
	})
	t.Run("a run folder deleted by hand", func(t *testing.T) {
		gone := runID(1104)
		dir := copyRun(t, fixture(t, "Gate"), x.c, gone, nil)
		x.src.add("example-studio", dir, "")
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		l := runListAnswer(t, dget(t, d, x.runs("example-studio")+"api/runs"))
		found := false
		for _, e := range l.Runs {
			if e.ID == gone {
				found = e.Error != ""
			}
		}
		if !found {
			t.Errorf("the gone run is not listed with its error: %+v", l.Runs)
		}
		if w := dask(d, http.MethodGet, x.runs("example-studio")+"api/run?id="+gone, nil); w.Code != http.StatusNotFound {
			t.Errorf("its view = %d, want 404", w.Code)
		}
		if w := dpost(x, "example-studio", "approve", gone, `{"gate":"design-gate","stop":"design"}`, nil); w.Code != http.StatusNotFound {
			t.Errorf("approve on it = %d, want 404", w.Code)
		}
	})
	t.Run("an answer from another origin", func(t *testing.T) {
		for name, h := range map[string]map[string]string{
			"another origin": {"Origin": "http://evil.example"},
			"another site":   {"Sec-Fetch-Site": "cross-site"},
			"a form":         {"Content-Type": "application/x-www-form-urlencoded"},
			"no type":        {"Content-Type": ""},
		} {
			if w := dpost(x, "example-studio", "approve", x.gate, `{"gate":"design-gate","stop":"design"}`, h); w.Code != http.StatusForbidden {
				t.Errorf("%s = %d: %s; want 403", name, w.Code, w.Body)
			}
		}
		if w := dpost(x, "other", "approve", x.gate, `{"gate":"design-gate","stop":"design"}`, nil); w.Code != http.StatusNotFound {
			t.Errorf("approve through another workspace = %d, want 404", w.Code)
		}
		if w := dpost(x, "nope", "approve", x.gate, `{"gate":"design-gate","stop":"design"}`, nil); w.Code != http.StatusNotFound {
			t.Errorf("approve through no workspace = %d, want 404", w.Code)
		}
	})
	if x.start.count() != 0 {
		t.Errorf("a refusal started %d processes", x.start.count())
	}
	t.Run("a source that fails", func(t *testing.T) {
		x.src.mu.Lock()
		x.src.err = errors.New("the list cannot be read")
		x.src.mu.Unlock()
		for _, target := range []string{x.root() + "api/workspaces", x.runs("example-studio") + "api/runs",
			x.runs("example-studio") + "api/run?id=" + x.gate} {
			if w := dask(d, http.MethodGet, target, nil); w.Code != http.StatusInternalServerError {
				t.Errorf("GET %s = %d, want 500", target, w.Code)
			}
		}
	})
}

// TestDashboardTwoProjects: one workspace's runs from two projects, each opened by its own folder.
func TestDashboardTwoProjects(t *testing.T) {
	x := newDashboard(t)
	l := runListAnswer(t, dget(t, x.d, x.runs("example-studio")+"api/runs"))
	if got, want := listIDs(l), []string{x.gate, x.done, x.live}; !slices.Equal(got, want) {
		t.Fatalf("the runs are %v, want %v", got, want)
	}
	gate := runViewAnswer(t, dget(t, x.d, x.runs("example-studio")+"api/run?id="+x.gate))
	done := runViewAnswer(t, dget(t, x.d, x.runs("example-studio")+"api/run?id="+x.done))
	if gate.Run.ID != x.gate || gate.Run.Status != string(run.StatusStopped) || done.Run.ID != x.done || done.Run.Status != string(run.StatusDone) {
		t.Errorf("the views are %s %s and %s %s", gate.Run.ID, gate.Run.Status, done.Run.ID, done.Run.Status)
	}
	// The index is read for every request: a run it gains shows at the next.
	late := runID(1201)
	x.src.add("example-studio", copyRun(t, fixture(t, "Done"), x.c, late, nil), "")
	if got := listIDs(runListAnswer(t, dget(t, x.d, x.runs("example-studio")+"api/runs"))); !slices.Contains(got, late) {
		t.Errorf("the run the index gained is not listed: %v", got)
	}
	runViewAnswer(t, dget(t, x.d, x.runs("example-studio")+"api/run?id="+late))
}

// TestDashboardApproveUsesTheRunsProject: the process of an answer is started in the project of the run's folder.
func TestDashboardApproveUsesTheRunsProject(t *testing.T) {
	x := newDashboard(t)
	if w := dpost(x, "example-studio", "approve", x.gate, `{"gate":"design-gate","stop":"design","note":"Looks right."}`, nil); w.Code != http.StatusAccepted {
		t.Fatalf("approve = %d: %s", w.Code, w.Body)
	}
	if w := dpost(x, "other", "reject", x.otherGate, `{"gate":"design-gate","stop":"design","reason":"Not yet."}`, nil); w.Code != http.StatusAccepted {
		t.Fatalf("reject = %d: %s", w.Code, w.Body)
	}
	if x.start.count() != 2 {
		t.Fatalf("started %d processes, want 2", x.start.count())
	}
	want := [][]string{
		{"run", "approve", x.gate, "design-gate", "--project", x.a, "--expect-stop", "design@" + gateSince(), "--note", "Looks right."},
		{"run", "reject", x.otherGate, "design-gate", "--project", x.b, "--expect-stop", "design@" + gateSince(), "--reason", "Not yet."},
	}
	for i, w := range want {
		if g := x.start.started[i].Args; !slices.Equal(g, w) {
			t.Errorf("args %q, want %q", g, w)
		}
	}
	x.mu.Lock()
	if !slices.Equal(*x.sinks, []string{x.a, x.b}) {
		t.Errorf("the output was opened for %q, want %q", *x.sinks, []string{x.a, x.b})
	}
	x.mu.Unlock()
	// One answer at a time for a run, across requests and workspaces' servers.
	if w := dpost(x, "example-studio", "approve", x.gate, `{"gate":"design-gate","stop":"design"}`, nil); w.Code != http.StatusConflict {
		t.Errorf("a second answer while the first runs = %d, want 409", w.Code)
	}
	if x.start.count() != 2 {
		t.Errorf("started %d processes, want still 2", x.start.count())
	}
}

// TestDashboardPolicy: the run page of a workspace may load only its own files and read only its own routes.
func TestDashboardPolicy(t *testing.T) {
	x := newDashboard(t)
	for _, ws := range []string{"example-studio", "unassigned"} {
		page := x.runs(ws)
		w := dget(t, x.d, page)
		want := strings.NewReplacer("%[1]s", "http://"+host+page+"a/", "%[2]s", "http://"+host+page+"api/").Replace(cspWant)
		if got := w.Header().Get("Content-Security-Policy"); got != want {
			t.Errorf("the policy of %s is\n%s\nwant\n%s", ws, got, want)
		}
		for k, v := range map[string]string{"X-Frame-Options": "DENY", "Cross-Origin-Opener-Policy": "same-origin"} {
			if got := w.Header().Get(k); got != v {
				t.Errorf("%s is %q, want %q", k, got, v)
			}
		}
		if strings.Contains(w.Body.String(), x.d.Key()) {
			t.Error("the page holds the key")
		}
	}
	// The landing page's policy is built for the key's root, which its files (a/) and its one route (api/) are under.
	w := dget(t, x.d, x.root())
	want := strings.NewReplacer("%[1]s", "http://"+host+x.root()+"a/", "%[2]s", "http://"+host+x.root()+"api/").Replace(cspWant)
	if got := w.Header().Get("Content-Security-Policy"); got != want {
		t.Errorf("the policy of the landing page is\n%s\nwant\n%s", got, want)
	}
	for k, v := range map[string]string{"X-Frame-Options": "DENY", "Cross-Origin-Opener-Policy": "same-origin"} {
		if got := w.Header().Get(k); got != v {
			t.Errorf("the landing page's %s is %q, want %q", k, got, v)
		}
	}
	if strings.Contains(w.Body.String(), x.d.Key()) {
		t.Error("the landing page holds the key")
	}
	if csp := dask(x.d, http.MethodGet, x.root(), map[string]string{"Host": "localhost:4321"}).Header().Get("Content-Security-Policy"); !strings.Contains(csp, "connect-src http://localhost:4321"+x.root()+"api/;") {
		t.Errorf("the landing page's policy for localhost: %s", csp)
	}
	l := dask(x.d, http.MethodGet, x.runs("example-studio"), map[string]string{"Host": "localhost:4321"})
	if csp := l.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "connect-src http://localhost:4321"+x.runs("example-studio")+"api/;") {
		t.Errorf("the policy for localhost: %s", csp)
	}
}

// TestDashboardWritesNothingButAnswers: no GET, and no refused request, changes a file of a project or a workspace.
func TestDashboardWritesNothingButAnswers(t *testing.T) {
	x := newDashboard(t)
	folders := []string{x.studio, x.otherDir, x.a, x.b, x.c}
	before := make([]string, len(folders))
	for i, f := range folders {
		before[i] = snapshot(t, f)
	}
	for _, ws := range []string{"example-studio", "other", "unassigned", "nope"} {
		for _, route := range []string{"", "a/page.css", "api/runs", "api/run?id=" + x.gate, "api/view?run=" + x.gate,
			"api/run?id=" + x.otherGate, "api/view?run=" + x.otherGate, "api/run?id=" + x.loose, "api/run?id=" + x.done,
			"api/approve?run=" + x.gate, "api/reject?run=" + x.otherGate,
			"api/clean-plan?id=" + x.done + "&level=run&discard_unpushed=true", "api/clean-plan?id=" + x.loose + "&level=forget",
			"api/clean-plan?id=" + x.live + "&level=clone", "api/clean"} {
			dask(x.d, http.MethodGet, x.runs(ws)+route, nil)
			dask(x.d, http.MethodPost, x.runs(ws)+route, map[string]string{"Origin": "http://evil.example"})
		}
	}
	dask(x.d, http.MethodGet, x.root()+"api/workspaces", nil)
	dask(x.d, http.MethodGet, x.root(), nil)
	for i, f := range folders {
		if after := snapshot(t, f); after != before[i] {
			t.Errorf("a request changed %s", f)
		}
	}
	if x.start.count() != 0 {
		t.Errorf("a request started %d processes", x.start.count())
	}
}

// TestDashboardServes: Serve listens on 127.0.0.1, tells the address with the key, and serves the dashboard's handler.
func TestDashboardServes(t *testing.T) {
	x := newDashboard(t)
	ctx, stop := context.WithCancel(context.Background())
	addr := make(chan string, 1)
	done := make(chan error, 1)
	go func() { done <- x.d.Serve(ctx, 0, func(a string) { addr <- a }) }()
	var page string
	select {
	case page = <-addr:
	case err := <-done:
		t.Fatalf("Serve = %v before it told its address", err)
	case <-time.After(10 * time.Second):
		t.Fatal("Serve told no address")
	}
	u, err := url.Parse(page)
	if err != nil || !strings.HasPrefix(u.Host, "127.0.0.1:") || u.Path != "/g/"+x.d.Key()+"/" {
		t.Fatalf("the address is %q", page)
	}
	code, body := request(t, http.MethodGet, page+"api/workspaces", "")
	if code != http.StatusOK {
		t.Fatalf("api/workspaces = %d: %s", code, body)
	}
	if err := schema.Validate(schema.ContractWorkspaceList, json.RawMessage(body)); err != nil {
		t.Errorf("the list: %v", err)
	}
	if code, _ := request(t, http.MethodGet, page+"api/workspaces", "evil.example"); code != http.StatusForbidden {
		t.Errorf("another Host over the network = %d, want 403", code)
	}
	stop()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Serve = %v after its context ended", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("Serve did not stop")
	}
}

// TestDashboardTheSameIDInTwoWorkspaces: two projects hold a run of one id (the loop experiments resume one frozen run
// in a copy of the project per cell), each in its own workspace. Each opens its own folder, and an answer to one does
// not hold up an answer to the other: the runs being answered are folders, not ids.
func TestDashboardTheSameIDInTwoWorkspaces(t *testing.T) {
	x := newDashboard(t)
	twin := runID(1301)
	cellA, cellB := filepath.Join(x.studio, "cell-a", "project"), filepath.Join(x.studio, "cell-b", "project")
	x.src.add("example-studio", copyRun(t, fixture(t, "Gate"), cellA, twin, nil), "alpha")
	x.src.add("other", copyRun(t, fixture(t, "Gate"), cellB, twin, nil), "beta")
	for _, ws := range []string{"example-studio", "other"} {
		if v := runViewAnswer(t, dget(t, x.d, x.runs(ws)+"api/run?id="+twin)); v.Run.ID != twin {
			t.Errorf("%s: the view is of %s", ws, v.Run.ID)
		}
	}
	if w := dpost(x, "example-studio", "approve", twin, `{"gate":"design-gate","stop":"design"}`, nil); w.Code != http.StatusAccepted {
		t.Fatalf("approve in cell-a = %d: %s", w.Code, w.Body)
	}
	if w := dpost(x, "other", "approve", twin, `{"gate":"design-gate","stop":"design"}`, nil); w.Code != http.StatusAccepted {
		t.Fatalf("approve in cell-b while cell-a's answer runs = %d: %s", w.Code, w.Body)
	}
	if x.start.count() != 2 {
		t.Fatalf("started %d processes, want 2", x.start.count())
	}
	for i, project := range []string{cellA, cellB} {
		if g := x.start.started[i].Args; !slices.Equal(g, []string{"run", "approve", twin, "design-gate", "--project", project, "--expect-stop", "design@" + gateSince()}) {
			t.Errorf("args %q, want the project %s", g, project)
		}
	}
	// One answer at a time for each folder still.
	if w := dpost(x, "other", "approve", twin, `{"gate":"design-gate","stop":"design"}`, nil); w.Code != http.StatusConflict {
		t.Errorf("a second answer in cell-b = %d, want 409", w.Code)
	}
}

// engineDashboard is a dashboard over one workspace and one waiting run, with the given probe and a
// factory.yaml (factoryText) in the workspace's folder. recorded is "workspace" when the run's run.json records
// that file as its config, "other" when it records another file, and "" when it records none.
func engineDashboard(t *testing.T, probe EngineProbe, factoryText, recorded string) (*dashboard, *fakeStarter) {
	t.Helper()
	x := &dashboard{studio: t.TempDir(), a: t.TempDir(), gate: runID(1401)}
	x.src = &fakeSource{workspaces: []workspace.Entry{{Name: "example-studio", Dir: x.studio}}, runs: map[string][]runindex.Ref{}}
	dir := copyRun(t, fixture(t, "Gate"), x.a, x.gate, nil)
	x.src.add("example-studio", dir, "alpha")
	switch recorded {
	case "workspace":
		recordConfig(t, dir, filepath.Join(x.studio, "factory.yaml"))
	case "other":
		recordConfig(t, dir, filepath.Join(t.TempDir(), "factory.yaml"))
	}
	if factoryText != "" {
		writeTo(t, filepath.Join(x.studio, "factory.yaml"), factoryText)
	}
	x.start = &fakeStarter{}
	sink := func(project, id, gate, verb string) (*os.File, error) { return os.OpenFile(os.DevNull, os.O_WRONLY, 0) }
	d, err := NewDashboard(DashboardOptions{Source: x.src, Start: x.start.start, Output: sink, Probe: probe})
	if err != nil {
		t.Fatal(err)
	}
	x.d = d
	return x, x.start
}

func TestDashboardAnswerRefusedWhenEngineDoesNotAnswer(t *testing.T) {
	const engine = "unix:///run/ygg-made-up.sock"
	factory := strings.Replace(sandboxFactory, "unix:///run/ygg-test.sock", engine, 1)
	noSandbox := strings.Replace(factory, "sandbox:\n  engine: "+engine+"\n", "", 1)

	t.Run("probe fails", func(t *testing.T) {
		pr := &probeRecorder{err: errors.New("connection refused")}
		x, start := engineDashboard(t, pr.probe, factory, "workspace")
		w := dpost(x, "example-studio", "approve", x.gate, `{"gate":"design-gate","stop":"design"}`, nil)
		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("approve = %d: %s; want 503", w.Code, w.Body)
		}
		if !strings.Contains(w.Body.String(), engine) || !strings.Contains(w.Body.String(), "doesn't answer") {
			t.Errorf("body %s, want engine %q and %q", w.Body, engine, "doesn't answer")
		}
		if pr.count() != 1 || len(pr.engines) != 1 || pr.engines[0] != engine {
			t.Errorf("probe engines %v, want one %q", pr.engines, engine)
		}
		if start.count() != 0 {
			t.Errorf("started %d processes, want 0", start.count())
		}
	})
	t.Run("probe succeeds", func(t *testing.T) {
		pr := &probeRecorder{}
		x, start := engineDashboard(t, pr.probe, factory, "workspace")
		if w := dpost(x, "example-studio", "approve", x.gate, `{"gate":"design-gate","stop":"design"}`, nil); w.Code != http.StatusAccepted {
			t.Fatalf("approve = %d: %s; want 202", w.Code, w.Body)
		}
		if pr.count() != 1 || pr.engines[0] != engine {
			t.Errorf("probe engines %v, want one %q", pr.engines, engine)
		}
		if start.count() != 1 {
			t.Errorf("started %d processes, want 1", start.count())
		}
	})
	t.Run("recorded config is not the workspace's", func(t *testing.T) {
		pr := &probeRecorder{err: errors.New("connection refused")}
		x, start := engineDashboard(t, pr.probe, factory, "other")
		if w := dpost(x, "example-studio", "approve", x.gate, `{"gate":"design-gate","stop":"design"}`, nil); w.Code != http.StatusAccepted {
			t.Fatalf("approve = %d: %s; want 202", w.Code, w.Body)
		}
		if pr.count() != 0 {
			t.Errorf("probed %d times, want 0", pr.count())
		}
		if start.count() != 1 {
			t.Errorf("started %d processes, want 1", start.count())
		}
	})
	t.Run("config has no sandbox section", func(t *testing.T) {
		pr := &probeRecorder{err: errors.New("connection refused")}
		x, start := engineDashboard(t, pr.probe, noSandbox, "workspace")
		if w := dpost(x, "example-studio", "approve", x.gate, `{"gate":"design-gate","stop":"design"}`, nil); w.Code != http.StatusAccepted {
			t.Fatalf("approve = %d: %s; want 202", w.Code, w.Body)
		}
		if pr.count() != 0 {
			t.Errorf("probed %d times, want 0", pr.count())
		}
		if start.count() != 1 {
			t.Errorf("started %d processes, want 1", start.count())
		}
	})
}

// TestDashboardRefusesAnIDTwoFoldersOfAWorkspaceShare: the routes name a run by its id alone, so when two folders of
// one workspace hold the same id the dashboard cannot tell which is meant. It lists both, and refuses (409) to open or
// answer either, naming both projects: it never guesses.
func TestDashboardRefusesAnIDTwoFoldersOfAWorkspaceShare(t *testing.T) {
	x := newDashboard(t)
	twin := runID(1302)
	cellA, cellB := filepath.Join(x.studio, "cell-a", "project"), filepath.Join(x.studio, "cell-b", "project")
	x.src.add("example-studio", copyRun(t, fixture(t, "Gate"), cellA, twin, nil), "alpha")
	x.src.add("example-studio", copyRun(t, fixture(t, "Gate"), cellB, twin, nil), "alpha")
	ids := listIDs(runListAnswer(t, dget(t, x.d, x.runs("example-studio")+"api/runs")))
	if n := strings.Count(strings.Join(ids, " "), twin); n != 2 {
		t.Errorf("the list holds %s %d times, want 2: %v", twin, n, ids)
	}
	for _, w := range []*httptest.ResponseRecorder{
		dask(x.d, http.MethodGet, x.runs("example-studio")+"api/run?id="+twin, nil),
		dask(x.d, http.MethodGet, x.runs("example-studio")+"api/view?run="+twin, nil),
		dpost(x, "example-studio", "approve", twin, `{"gate":"design-gate","stop":"design"}`, nil),
	} {
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "cell-a/project") || !strings.Contains(w.Body.String(), "cell-b/project") {
			t.Errorf("= %d: %.300s; want 409 naming cell-a/project and cell-b/project", w.Code, w.Body)
		}
	}
	if x.start.count() != 0 {
		t.Errorf("started %d processes, want none", x.start.count())
	}
}
