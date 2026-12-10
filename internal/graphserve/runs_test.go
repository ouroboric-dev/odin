package graphserve

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/graphmap"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runview/runviewtest"
)

// The fixture runs, built once for the package's tests: they take seconds each, ten and more under -race.

// keep is the folder the shared fixture runs live in until the package's tests end.
var keep string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "graphserve-fixtures-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	keep = dir
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// kept is the test that asks for a fixture first, with folders that last until the package's tests end.
type kept struct{ testing.TB }

func (k kept) TempDir() string {
	d, err := os.MkdirTemp(keep, "f-")
	if err != nil {
		k.Fatal(err)
	}
	return d
}

type sharedFixture struct {
	once sync.Once
	ok   bool
	f    runviewtest.Fixture
}

var (
	fixturesMu sync.Mutex
	fixtures   = map[string]*sharedFixture{}
	builders   = map[string]func(testing.TB) runviewtest.Fixture{
		"Gate": runviewtest.Gate, "Done": runviewtest.Done, "Loop": runviewtest.Loop, "Tasks": runviewtest.Tasks,
		"Fanout": runviewtest.Fanout, "Resumed": runviewtest.Resumed,
	}
	// fixtureNames are the fixture runs, in a fixed order.
	fixtureNames = []string{"Gate", "Done", "Loop", "Tasks", "Fanout", "Resumed"}
)

// fixture is the fixture run of the name, built once for the package's tests.
func fixture(t *testing.T, name string) runviewtest.Fixture {
	t.Helper()
	fixturesMu.Lock()
	s := fixtures[name]
	if s == nil {
		s = &sharedFixture{}
		fixtures[name] = s
	}
	fixturesMu.Unlock()
	s.once.Do(func() {
		s.f = builders[name](kept{t})
		s.ok = true
	})
	if !s.ok {
		t.Fatalf("the fixture %s could not be built", name)
	}
	return s.f
}

// copyRun copies run.json, ledger.jsonl and gates/ of the run of f, the files the run view reads, into project as the
// run id, with run.json's id set to id and its state changed by edit. It returns the copy's folder.
func copyRun(t *testing.T, f runviewtest.Fixture, project, id string, edit func(*run.State)) string {
	t.Helper()
	dir := run.Dir(project, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(f.Dir, "ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	writeTo(t, filepath.Join(dir, "ledger.jsonl"), string(b))
	if _, err := os.Stat(filepath.Join(f.Dir, "gates")); err == nil {
		if err := os.CopyFS(filepath.Join(dir, "gates"), os.DirFS(filepath.Join(f.Dir, "gates"))); err != nil {
			t.Fatal(err)
		}
	}
	st, err := run.LoadState(f.Dir)
	if err != nil {
		t.Fatal(err)
	}
	st.ID = id
	if edit != nil {
		edit(st)
	}
	if err := st.Save(dir); err != nil {
		t.Fatal(err)
	}
	return dir
}

func writeTo(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

// runID is a run id of its own for each n.
func runID(n int) string { return fmt.Sprintf("20261209-000000-%06x", n) }

// runsServer is a server of project, with a factory.yaml that has no section.
func runsServer(t *testing.T, project string) *Server {
	t.Helper()
	return newServer(t, Options{Config: &schema.Factory{}, ConfigPath: "factory.yaml", Project: project})
}

// runViewAnswer is the run view of an answer 200, held to its contract: the schema and RunView.Check.
func runViewAnswer(t *testing.T, w *httptest.ResponseRecorder) schema.RunView {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("run = %d: %s", w.Code, w.Body)
	}
	v, err := schema.Decode[schema.RunView](schema.ContractRunView, w.Body.Bytes())
	if err != nil {
		t.Fatalf("the run view does not hold to its contract: %v\n%s", err, w.Body)
	}
	return v
}

// TestRunRefusals: each row of spec §3.7's table, through the routes of spec §3.8.
func TestRunRefusals(t *testing.T) {
	gate := fixture(t, "Gate")
	project := t.TempDir()
	s := runsServer(t, project)
	openRun := func(id string) *httptest.ResponseRecorder {
		return ask(s, http.MethodGet, base(s)+"api/run?id="+url.QueryEscape(id), nil)
	}
	refused := func(t *testing.T, w *httptest.ResponseRecorder, code int, words string) {
		t.Helper()
		if w.Code != code {
			t.Errorf("= %d: %s; want %d", w.Code, w.Body, code)
			return
		}
		if e := errorOf(t, w); !strings.Contains(e, words) {
			t.Errorf("the error is %q; want it to hold %q", e, words)
		}
	}
	n := 0
	next := func() string { n++; return runID(n) }

	t.Run("an id that is not a run id is 404, and no path is made from it", func(t *testing.T) {
		// A run folder whose name is not a run id holds a run that reads: the request never reaches it.
		copyRun(t, gate, project, "not-a-run", nil)
		good := copyRun(t, gate, project, next(), nil)
		id := filepath.Base(good)
		for _, bad := range []string{"not-a-run", "", "..", "../" + id, id + "/..", id + "/", "20261209-000000-ABCDEF", id + "0", " " + id,
			"../../.factory/runs/" + id, "%2e%2e"} {
			w := openRun(bad)
			if w.Code != http.StatusNotFound {
				t.Errorf("id %q = %d: %s; want 404", bad, w.Code, w.Body)
				continue
			}
			if e := errorOf(t, w); strings.Contains(e, project) || !strings.Contains(e, "not a run id") {
				t.Errorf("id %q: the error %q names a path, or not the id", bad, e)
			}
		}
		if w := openRun(id); w.Code != http.StatusOK {
			t.Errorf("the run beside them = %d: %s", w.Code, w.Body)
		}
	})
	t.Run("a missing or repeated id is 404", func(t *testing.T) {
		id := filepath.Base(copyRun(t, gate, project, next(), nil))
		for _, target := range []string{"api/run", "api/run?", "api/run?id=" + id + "&id=" + id, "api/run?ID=" + id} {
			refused(t, ask(s, http.MethodGet, base(s)+target, nil), http.StatusNotFound, "")
		}
	})
	t.Run("no such run folder is 404", func(t *testing.T) {
		refused(t, openRun(next()), http.StatusNotFound, "")
	})
	t.Run("no run.json is 404", func(t *testing.T) {
		dir := copyRun(t, gate, project, next(), nil)
		if err := os.Remove(filepath.Join(dir, "run.json")); err != nil {
			t.Fatal(err)
		}
		refused(t, openRun(filepath.Base(dir)), http.StatusNotFound, "run.json")
	})
	t.Run("a run.json that run.LoadStateToRead refuses is 422, with its words", func(t *testing.T) {
		for name, text := range map[string]string{
			"does not parse":    "{not json",
			"another schema":    `{"schema": "ygg.run/v9", "id": "x"}`,
			"of ygg.run/v2":     `{"schema": "ygg.run/v2", "id": "x"}`,
			"not a ygg run":     `{"schema": "ygg.other/v1"}`,
			"a list, no object": `[]`,
		} {
			dir := copyRun(t, gate, project, next(), nil)
			writeTo(t, filepath.Join(dir, "run.json"), text)
			_, want := run.LoadStateToRead(dir)
			if want == nil {
				t.Fatalf("%s: run.LoadStateToRead takes %s", name, text)
			}
			w := ask(s, http.MethodGet, base(s)+"api/run?id="+filepath.Base(dir), nil)
			if w.Code != http.StatusUnprocessableEntity {
				t.Errorf("%s = %d: %s; want 422", name, w.Code, w.Body)
				continue
			}
			if e := errorOf(t, w); e != want.Error() {
				t.Errorf("%s: the error is %q; want the words of run.LoadStateToRead, %q", name, e, want)
			}
		}
	})
	t.Run("a run of a newer ygg, with a key this build does not know, is read", func(t *testing.T) {
		dir := copyRun(t, gate, project, next(), nil)
		b, err := os.ReadFile(filepath.Join(dir, "run.json"))
		if err != nil {
			t.Fatal(err)
		}
		writeTo(t, filepath.Join(dir, "run.json"), strings.Replace(string(b), "{", `{"nope": 1,`, 1))
		if _, err := run.LoadState(dir); !errors.Is(err, run.ErrNewerRun) {
			t.Fatalf("run.LoadState = %v; want the run.json of a newer ygg", err)
		}
		if w := ask(s, http.MethodGet, base(s)+"api/run?id="+filepath.Base(dir), nil); w.Code != http.StatusOK {
			t.Errorf("the run = %d: %s; want 200", w.Code, w.Body)
		}
	})
	t.Run("a run.json over 16 MiB is 422", func(t *testing.T) {
		dir := copyRun(t, gate, project, next(), nil)
		if err := os.Truncate(filepath.Join(dir, "run.json"), 16<<20+1); err != nil {
			t.Fatal(err)
		}
		refused(t, openRun(filepath.Base(dir)), http.StatusUnprocessableEntity, "16 MiB")
	})
	t.Run("a link at any part of the run's path, or at run.json or ledger.jsonl, is 422", func(t *testing.T) {
		elsewhere := t.TempDir()
		real := copyRun(t, gate, elsewhere, gate.ID, nil)
		id := next()
		symlink(t, real, run.Dir(project, id))
		refused(t, openRun(id), http.StatusUnprocessableEntity, "symbolic link")
		for _, file := range []string{"run.json", "ledger.jsonl"} {
			dir := copyRun(t, gate, project, next(), nil)
			moved := filepath.Join(t.TempDir(), file)
			if err := os.Rename(filepath.Join(dir, file), moved); err != nil {
				t.Fatal(err)
			}
			symlink(t, moved, filepath.Join(dir, file))
			refused(t, openRun(filepath.Base(dir)), http.StatusUnprocessableEntity, "symbolic link")
		}
		for _, part := range []string{".factory", filepath.Join(".factory", "runs")} {
			other := t.TempDir()
			target := filepath.Join(elsewhere, part)
			if err := os.MkdirAll(filepath.Dir(filepath.Join(other, part)), 0o755); err != nil {
				t.Fatal(err)
			}
			symlink(t, target, filepath.Join(other, part))
			o := runsServer(t, other)
			refused(t, ask(o, http.MethodGet, base(o)+"api/run?id="+gate.ID, nil), http.StatusUnprocessableEntity, "symbolic link")
			refused(t, ask(o, http.MethodGet, base(o)+"api/runs", nil), http.StatusUnprocessableEntity, "symbolic link")
			refused(t, ask(o, http.MethodGet, base(o)+"api/view?run="+gate.ID, nil), http.StatusUnprocessableEntity, "symbolic link")
		}
	})
	t.Run("no ledger.jsonl is 200, a view with no lines", func(t *testing.T) {
		dir := copyRun(t, gate, project, next(), nil)
		if err := os.Remove(filepath.Join(dir, "ledger.jsonl")); err != nil {
			t.Fatal(err)
		}
		if v := runViewAnswer(t, openRun(filepath.Base(dir))); v.Ledger.Lines != 0 {
			t.Errorf("the view has %d lines", v.Ledger.Lines)
		}
	})
	t.Run("a ledger over 64 MiB is 422", func(t *testing.T) {
		dir := copyRun(t, gate, project, next(), nil)
		if err := os.Truncate(filepath.Join(dir, "ledger.jsonl"), 64<<20+1); err != nil {
			t.Fatal(err)
		}
		refused(t, openRun(filepath.Base(dir)), http.StatusUnprocessableEntity, "64 MiB")
	})
	t.Run("a last line still being written is 200, and is read on a later request", func(t *testing.T) {
		dir := copyRun(t, gate, project, next(), nil)
		id := filepath.Base(dir)
		before := runViewAnswer(t, openRun(id)).Ledger
		ledger := filepath.Join(dir, "ledger.jsonl")
		b, err := os.ReadFile(ledger)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.SplitAfter(strings.TrimSuffix(string(b), "\n"), "\n")
		last := lines[len(lines)-1] + "\n"
		half := len(last) / 2
		appendTo(t, ledger, last[:half])
		if got := runViewAnswer(t, openRun(id)).Ledger; got != before {
			t.Errorf("with half a line: %+v, want %+v", got, before)
		}
		appendTo(t, ledger, last[half:])
		if got := runViewAnswer(t, openRun(id)).Ledger; got.Lines != before.Lines+1 || got.Unreadable != 0 {
			t.Errorf("with the line whole: %+v, want one line more than %+v and none unreadable", got, before)
		}
	})
	t.Run("a line that does not parse is 200, and counted", func(t *testing.T) {
		dir := copyRun(t, gate, project, next(), nil)
		appendTo(t, filepath.Join(dir, "ledger.jsonl"), "not an event\n")
		if l := runViewAnswer(t, openRun(filepath.Base(dir))).Ledger; l.Unreadable != 1 {
			t.Errorf("the ledger: %+v, want one unreadable line", l)
		}
	})
	t.Run("a pinned pack that changed, is gone or gives no map is 200, with its state", func(t *testing.T) {
		link := filepath.Join(t.TempDir(), "link")
		symlink(t, odinTestdata("toy"), link)
		for state, edit := range map[string]func(*run.State){
			"same":    nil,
			"changed": func(st *run.State) { st.GraphSHA256 = strings.Repeat("0", 64) },
			"missing": func(st *run.State) { st.GraphDir = filepath.Join(t.TempDir(), "gone") },
			"refused": func(st *run.State) { st.GraphDir = link },
		} {
			dir := copyRun(t, gate, project, next(), edit)
			v := runViewAnswer(t, openRun(filepath.Base(dir)))
			if v.Pack.State != state || (state == "missing" || state == "refused") && len(v.Nodes) != 0 {
				t.Errorf("%s: the pack is %+v with %d nodes", state, v.Pack, len(v.Nodes))
			}
		}
	})
	t.Run("a view that does not hold to its contract is 500", func(t *testing.T) {
		v := runViewAnswer(t, openRun(filepath.Base(copyRun(t, gate, project, next(), nil))))
		if v.Run.State != "stopped" || v.Waiting == nil {
			t.Fatalf("the gate fixture is %s, waiting %v", v.Run.State, v.Waiting)
		}
		v.Waiting = nil // valid by the schema, refused by RunView.Check
		w := httptest.NewRecorder()
		answerRunView(w, &v)
		refused(t, w, http.StatusInternalServerError, "stopped")
		for _, c := range []schema.Contract{schema.ContractRunView, schema.ContractRunList} {
			w := httptest.NewRecorder()
			answerValid(w, c, map[string]string{"nope": "x"})
			refused(t, w, http.StatusInternalServerError, string(c))
		}
	})
}

func appendTo(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
}

// odinTestdata is a path in Odin's testdata.
func odinTestdata(parts ...string) string {
	abs, err := filepath.Abs(filepath.Join(append([]string{"..", "..", "testdata"}, parts...)...))
	if err != nil {
		panic(err)
	}
	return abs
}

// The map of a run's pack (spec §3.8): graphmap.Build of the pinned pack, with no machine part.
func TestViewOfARun(t *testing.T) {
	gate := fixture(t, "Gate")
	project := t.TempDir()
	s := runsServer(t, project)
	view := func(query string) *httptest.ResponseRecorder {
		return ask(s, http.MethodGet, base(s)+"api/view?"+query, nil)
	}
	n := 0
	next := func(edit func(*run.State)) string {
		n++
		return filepath.Base(copyRun(t, gate, project, runID(n), edit))
	}

	t.Run("the pinned pack's map, with no machine part", func(t *testing.T) {
		v := viewAnswer(t, view("run="+next(nil)))
		st, err := run.LoadState(gate.Dir)
		if err != nil {
			t.Fatal(err)
		}
		want, err := graphmap.Build(st.GraphDir)
		if err != nil {
			t.Fatal(err)
		}
		if v.Verdict.Machine != nil || v.Verdict.Realm != "" {
			t.Errorf("the view has a machine part: %+v", v.Verdict)
		}
		got, _ := json.Marshal(v)
		w, _ := json.Marshal(want)
		if string(got) != string(w) {
			t.Errorf("the view is not graphmap.Build's:\n%s\nwant\n%s", got, w)
		}
	})
	t.Run("a pack the contract refuses gives its verdict, as for a pack of the store", func(t *testing.T) {
		pack := filepath.Join(t.TempDir(), "toy")
		if err := os.CopyFS(pack, os.DirFS(odinTestdata("toy"))); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(pack, "graph.yaml")); err != nil {
			t.Fatal(err)
		}
		v := viewAnswer(t, view("run="+next(func(st *run.State) { st.GraphDir = pack })))
		if v.Verdict.Contract.OK || v.Verdict.Contract.Refusal == "" || len(v.Nodes) != 0 || v.Verdict.Machine != nil {
			t.Errorf("the verdict is %+v with %d nodes", v.Verdict, len(v.Nodes))
		}
	})
	noGraph := filepath.Join(t.TempDir(), "no-graph")
	writeTo(t, filepath.Join(noGraph, "pack.yaml"), "name: no-graph\nversion: 0.1.0\n")
	link := filepath.Join(t.TempDir(), "link")
	symlink(t, odinTestdata("toy"), link)
	for name, c := range map[string]struct {
		query string
		code  int
	}{
		"a pack that is gone":          {"run=" + next(func(st *run.State) { st.GraphDir = filepath.Join(t.TempDir(), "gone") }), http.StatusNotFound},
		"a pack with no pack.yaml":     {"run=" + next(func(st *run.State) { st.GraphDir = t.TempDir() }), http.StatusNotFound},
		"a pack that gives no map":     {"run=" + next(func(st *run.State) { st.GraphDir = noGraph }), http.StatusUnprocessableEntity},
		"a graph_dir that is a link":   {"run=" + next(func(st *run.State) { st.GraphDir = link }), http.StatusUnprocessableEntity},
		"a graph_dir that is relative": {"run=" + next(func(st *run.State) { st.GraphDir = "testdata/toy" }), http.StatusUnprocessableEntity},
		"no such run":                  {"run=" + runID(9999), http.StatusNotFound},
		"an id that is not a run id":   {"run=..%2F" + next(nil), http.StatusNotFound},
		"an empty run":                 {"run=", http.StatusNotFound},
		"a run repeated":               {"run=" + runID(1) + "&run=" + runID(1), http.StatusNotFound},
		"a pack and a run together":    {"pack=@open&run=" + runID(1), http.StatusNotFound},
		"a run and a realm":            {"run=" + runID(1) + "&realm=x", http.StatusNotFound},
		"neither a pack nor a run":     {"", http.StatusNotFound},
	} {
		w := view(c.query)
		if w.Code != c.code {
			t.Errorf("%s (%s) = %d: %s; want %d", name, c.query, w.Code, w.Body, c.code)
			continue
		}
		errorOf(t, w)
	}
}

// With no project, the run routes have nothing to read.
func TestRunsWithNoProject(t *testing.T) {
	s := newServer(t, Options{Config: &schema.Factory{}})
	for _, route := range []string{"api/runs", "api/run?id=" + runID(1), "api/view?run=" + runID(1)} {
		w := ask(s, http.MethodGet, base(s)+route, nil)
		if w.Code != http.StatusNotFound {
			t.Errorf("%s = %d: %s; want 404", route, w.Code, w.Body)
			continue
		}
		errorOf(t, w)
	}
}

// The list of the runs (spec §3.6), with a folder that is not a run, through api/runs.
func TestRunsList(t *testing.T) {
	gate := fixture(t, "Gate")
	project := t.TempDir()
	s := runsServer(t, project)
	empty := ask(s, http.MethodGet, base(s)+"api/runs", nil)
	l, err := schema.Decode[schema.RunList](schema.ContractRunList, empty.Body.Bytes())
	if empty.Code != http.StatusOK || err != nil || l.Project != project || len(l.Runs) != 0 {
		t.Fatalf("a project with no runs = %d, %v: %s", empty.Code, err, empty.Body)
	}
	copyRun(t, gate, project, gate.ID, nil)
	if err := os.MkdirAll(run.Dir(project, "not-a-run"), 0o755); err != nil {
		t.Fatal(err)
	}
	w := get(t, s, base(s)+"api/runs")
	if l, err = schema.Decode[schema.RunList](schema.ContractRunList, w.Body.Bytes()); err != nil {
		t.Fatalf("the list: %v\n%s", err, w.Body)
	}
	if len(l.Runs) != 2 || l.Runs[0].ID != gate.ID || l.Runs[0].Error != "" || l.Runs[1].ID != "not-a-run" || l.Runs[1].Error == "" {
		t.Errorf("the list is %s", w.Body)
	}
}
