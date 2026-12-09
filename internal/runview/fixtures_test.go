package runview

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runview/runviewtest"
)

// The fixture runs, built once for the tests of both packages of this folder (runview and runview_test): they take
// seconds each, ten and more under -race.

// keep is the folder the shared fixture runs live in until the package's tests end.
var keep string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "runview-fixtures-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	keep = dir
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// kept is the test that asks for a fixture first, with folders that last until the package's tests end, so the
// fixture is built once and shared.
type kept struct{ testing.TB }

func (k kept) TempDir() string {
	d, err := os.MkdirTemp(keep, "f-")
	if err != nil {
		k.Fatal(err)
	}
	return d
}

type shared struct {
	once sync.Once
	ok   bool
	f    runviewtest.Fixture
}

var (
	fixturesMu sync.Mutex
	fixtures   = map[string]*shared{}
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
		s = &shared{}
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

// SharedFixture is fixture, for the tests of the package runview_test.
func SharedFixture(t *testing.T, name string) runviewtest.Fixture {
	t.Helper()
	return fixture(t, name)
}

// place copies run.json, ledger.jsonl and gates/ of the run of f, the files the view reads, into project as the run
// id, with run.json's id set to id and its state changed by edit. It returns the copy's folder.
func place(t *testing.T, f runviewtest.Fixture, project, id string, edit func(*run.State)) string {
	t.Helper()
	dir := run.Dir(project, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(f.Dir, "ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ledger.jsonl"), b, 0o644); err != nil {
		t.Fatal(err)
	}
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

// viewOf is r's view of the run in dir, held to its contract: the schema of ygg.run-view/v1 and RunView.Check.
func viewOf(t *testing.T, r *Reader, dir string) *schema.RunView {
	t.Helper()
	v, err := r.View(dir)
	if err != nil {
		t.Fatalf("View(%s) = %v", dir, err)
	}
	valid(t, v)
	return v
}

// listOf is r's list of project, held to the schema of ygg.run-list/v1.
func listOf(t *testing.T, r *Reader, project string) *schema.RunList {
	t.Helper()
	l, err := r.List(project)
	if err != nil {
		t.Fatalf("List(%s) = %v", project, err)
	}
	b, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(schema.ContractRunList, b); err != nil {
		t.Fatalf("the list of %s does not hold to %s: %v\n%s", project, schema.ContractRunList, err, b)
	}
	return l
}

// same fails the test unless a and b marshal to the same JSON.
func same(t *testing.T, what string, a, b any) {
	t.Helper()
	x, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	y, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if string(x) != string(y) {
		t.Errorf("%s differ:\n%s\n%s", what, x, y)
	}
}
