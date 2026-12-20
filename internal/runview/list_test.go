package runview

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runview/runviewtest"
)

// ids are the ids of the list's entries, in order.
func ids(l *schema.RunList) []string {
	var out []string
	for _, e := range l.Runs {
		out = append(out, e.ID)
	}
	return out
}

// entryOf is the entry of the list with the id.
func entryOf(t *testing.T, l *schema.RunList, id string) schema.RunListEntry {
	t.Helper()
	for _, e := range l.Runs {
		if e.ID == id {
			return e
		}
	}
	t.Fatalf("the list has no run %s: %v", id, ids(l))
	return schema.RunListEntry{}
}

// Spec §3.6, the order.
func TestTheListOrder(t *testing.T) {
	project := t.TempDir()
	base := time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)
	// put copies the run of f into project as id, with its status and its updated time, minutes after base.
	put := func(f runviewtest.Fixture, id string, status run.Status, minutes int) string {
		return place(t, f, project, id, func(s *run.State) {
			s.Status = status
			s.Updated = base.Add(time.Duration(minutes) * time.Minute)
		})
	}
	gate := fixture(t, "Gate")
	cut := runviewtest.Cut(t, gate, 3)
	// The ids do not sort in the list's order, nor do the fixtures' names.
	put(fixture(t, "Fanout"), "20261209-090000-000001", run.StatusStopped, 1)
	put(fixture(t, "Tasks"), "20261209-090000-000002", run.StatusStopped, 2)
	put(fixture(t, "Loop"), "20261209-090000-000003", run.StatusStopped, 3)
	put(gate, "20261209-090000-000004", run.StatusStopped, 8)
	put(gate, "20261209-090000-000005", run.StatusPaused, 9)
	put(fixture(t, "Resumed"), "20261209-090000-000006", run.StatusDone, 0)
	put(gate, "20261209-090000-000007", run.StatusFailed, 5)
	put(fixture(t, "Done"), "20261209-090000-000008", run.StatusDone, 10)
	held := put(cut, "20261209-090000-000009", run.StatusRunning, 4)
	put(cut, "20261209-090000-00000a", run.StatusRunning, 7) // its lock is free: interrupted
	unknown := put(cut, "20261209-090000-00000b", run.StatusRunning, 6)
	newest := put(cut, "20261209-090000-00000c", run.StatusRunning, 11) // a second running run, its lock held too

	for _, dir := range []string{held, newest} {
		release, err := lock.Take(filepath.Join(dir, "lock"))
		if err != nil {
			t.Fatal(err)
		}
		defer release()
	}
	// The system cannot tell whether a process holds the lock of the run "unknown".
	was := lockHeld
	lockHeld = func(path string) (bool, bool) {
		if path == filepath.Join(unknown, "lock") {
			return false, false
		}
		return was(path)
	}
	t.Cleanup(func() { lockHeld = was })

	l := listOf(t, NewReader(16), project)
	want := []string{
		"20261209-090000-00000c", "20261209-090000-000009", // running, the newest first
		"20261209-090000-000005", "20261209-090000-000004", "20261209-090000-000003", "20261209-090000-000002", "20261209-090000-000001", // stopped and paused
		"20261209-090000-00000a", "20261209-090000-00000b", // interrupted and unknown
		"20261209-090000-000008", "20261209-090000-000007", "20261209-090000-000006", // done and failed
	}
	if got := ids(l); !slices.Equal(got, want) {
		t.Errorf("the order is\n%v; want\n%v", got, want)
	}
	for id, state := range map[string]string{
		"20261209-090000-000009": "running", "20261209-090000-00000c": "running", "20261209-090000-00000a": "interrupted",
		"20261209-090000-00000b": "unknown", "20261209-090000-000005": "paused", "20261209-090000-000007": "failed",
	} {
		e := entryOf(t, l, id)
		if *e.State != state || *e.Live != (state == "running") {
			t.Errorf("%s is %s, live %t; want %s", id, *e.State, *e.Live, state)
		}
	}
	e := entryOf(t, l, "20261209-090000-000004")
	if *e.Graph != "toy" || *e.GraphVersion == "" || *e.Status != "stopped" || !e.Updated.Equal(base.Add(8*time.Minute)) || e.Created.IsZero() || e.Error != "" {
		t.Errorf("the Gate run's entry = %+v", e)
	}
	if l.Project != project {
		t.Errorf("project = %q; want %q", l.Project, project)
	}
}

func TestTheListNamesWhatItCannotRead(t *testing.T) {
	g := fixture(t, "Gate")
	project := t.TempDir()
	good := "20261209-140000-000001"
	place(t, g, project, good, nil)
	newer := "20261209-140000-000002"
	newerDir := place(t, g, project, newer, nil)
	b, err := os.ReadFile(filepath.Join(newerDir, "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	// A run of a newer build: another schema of ygg.run, and a field this build does not know.
	b = []byte(`{"schema": "ygg.run/v9", "a_field_of_later": true,` + string(b[1:]))
	if s := strings.Replace(string(b), `"schema": "ygg.run/v3",`, "", 1); s != string(b) {
		b = []byte(s)
	} else {
		t.Fatalf("run.json has no schema ygg.run/v3 to take out:\n%s", b)
	}
	if err := os.WriteFile(filepath.Join(newerDir, "run.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	runs := filepath.Join(project, ".factory", "runs")
	noRunJSON := "20261209-140000-00000c"
	garbled := "20261209-140000-00000b"
	v2 := "20261209-140000-00000a"
	for name, body := range map[string]string{
		garbled: "{",
		v2:      `{"schema": "ygg.run/v2", "id": "` + v2 + `"}`,
	} {
		if err := os.MkdirAll(filepath.Join(runs, name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(runs, name, "run.json"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{noRunJSON, "not-a-run"} {
		if err := os.MkdirAll(filepath.Join(runs, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	l := listOf(t, NewReader(16), project)
	want := []string{good, newer, v2, garbled, noRunJSON, "not-a-run"}
	if got := ids(l); !slices.Equal(got, want) {
		t.Errorf("the list is %v; want %v", got, want)
	}
	for _, id := range want[2:] {
		if e := entryOf(t, l, id); e.Error == "" {
			t.Errorf("%s has no error: %+v", id, e)
		}
	}
	for _, id := range want[:2] {
		if e := entryOf(t, l, id); e.Error != "" || *e.Status != "stopped" {
			t.Errorf("%s = %+v; want a stopped run", id, e)
		}
	}

	t.Run("a project with no runs", func(t *testing.T) {
		empty := t.TempDir()
		for _, made := range []string{"", ".factory"} {
			if made != "" {
				if err := os.MkdirAll(filepath.Join(empty, made), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if l := listOf(t, NewReader(1), empty); l.Project != empty || len(l.Runs) != 0 || l.Runs == nil {
				t.Errorf("the list = %+v; want an empty list of %s", l, empty)
			}
		}
	})
}

func TestTheListReadsARunJSONAgainOnlyWhenItChanged(t *testing.T) {
	g := fixture(t, "Gate")
	project := t.TempDir()
	one := place(t, g, project, "20261209-150000-000001", nil)
	place(t, g, project, "20261209-150000-000002", nil)
	r := NewReader(16)
	rec := record(t)
	runJSONs := func() []string {
		var out []string
		for _, p := range rec.paths() {
			if filepath.Base(p) == "run.json" {
				out = append(out, p)
			}
		}
		return out
	}
	listOf(t, r, project)
	if got := runJSONs(); len(got) != 2 {
		t.Errorf("the first list opens %v; want both run.json", got)
	}
	rec.reset()
	release, err := lock.Take(filepath.Join(one, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	l := listOf(t, r, project)
	if got := runJSONs(); len(got) != 0 {
		t.Errorf("a second list opens %v; want none", got)
	}
	if e := entryOf(t, l, "20261209-150000-000001"); !*e.Live || *e.State != "stopped" {
		t.Errorf("the run whose lock is held = %+v; want live", e)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(one, "run.json"), later, later); err != nil {
		t.Fatal(err)
	}
	rec.reset()
	listOf(t, r, project)
	if got := runJSONs(); !slices.Equal(got, []string{runRel("20261209-150000-000001", "run.json")}) {
		t.Errorf("a list after run.json's time changed opens %v; want that run.json", got)
	}
}

// validList holds l to the schema of ygg.run-list/v1.
func validList(t *testing.T, l *schema.RunList) {
	t.Helper()
	b, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(schema.ContractRunList, b); err != nil {
		t.Fatalf("the list does not hold to %s: %v\n%s", schema.ContractRunList, err, b)
	}
}

// Spec §3.4: ListRuns ranks like List, copies the index's fields and reads the cost.
func TestListRunsRanksLikeList(t *testing.T) {
	project := t.TempDir()
	workspace := t.TempDir()
	base := time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)
	put := func(f runviewtest.Fixture, id string, status run.Status, minutes int, edit func(*run.State)) string {
		return place(t, f, project, id, func(s *run.State) {
			s.Status = status
			s.Updated = base.Add(time.Duration(minutes) * time.Minute)
			if edit != nil {
				edit(s)
			}
		})
	}
	gate := fixture(t, "Gate")
	cut := runviewtest.Cut(t, gate, 3)
	done := put(fixture(t, "Done"), "20261209-090000-000001", run.StatusDone, 10, func(s *run.State) { s.Usage.CostUSD = 0.25 })
	stopped := put(gate, "20261209-090000-000002", run.StatusStopped, 8, nil)
	running := put(cut, "20261209-090000-000003", run.StatusRunning, 4, nil)
	release, err := lock.Take(filepath.Join(running, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	refs := []RunRef{
		{Dir: done, Product: "example-studio", Leaf: "tools/hello", Brief: "say hello"},
		{Dir: stopped},
		{Dir: running, Product: "example-studio"},
	}
	r := NewReader(16)
	got := r.ListRuns(workspace, refs)
	validList(t, got)
	want := listOf(t, NewReader(16), project)
	if g, w := ids(got), ids(want); !slices.Equal(g, w) {
		t.Errorf("the order is %v; want %v", g, w)
	}
	if got.Project != workspace {
		t.Errorf("project = %q; want %q", got.Project, workspace)
	}
	for i, e := range want.Runs {
		g := got.Runs[i]
		g.Product, g.Leaf, g.Brief = nil, nil, nil
		same(t, e.ID, e, g)
	}
	d := entryOf(t, got, "20261209-090000-000001")
	if d.Product == nil || *d.Product != "example-studio" || *d.Leaf != "tools/hello" || *d.Brief != "say hello" {
		t.Errorf("the done run's index fields = %+v", d)
	}
	if d.CostUSD == nil || *d.CostUSD != 0.25 {
		t.Errorf("the done run's cost = %v; want 0.25", d.CostUSD)
	}
	s := entryOf(t, got, "20261209-090000-000002")
	if s.Product != nil || s.Leaf != nil || s.Brief != nil {
		t.Errorf("empty ref fields must be absent: %+v", s)
	}
	r2 := entryOf(t, got, "20261209-090000-000003")
	if r2.Product == nil || r2.Leaf != nil || *r2.State != "running" {
		t.Errorf("the running run's entry = %+v", r2)
	}

	// A run.json with no usage has no cost.
	b, err := os.ReadFile(filepath.Join(stopped, "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	delete(m, "usage")
	b, _ = json.Marshal(m)
	if err := os.WriteFile(filepath.Join(stopped, "run.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	if e := entryOf(t, r.ListRuns(workspace, refs), "20261209-090000-000002"); e.CostUSD != nil || e.Error != "" {
		t.Errorf("a run with no usage: %+v", e)
	}
}

func TestListRunsNamesAFolderThatIsGone(t *testing.T) {
	project := t.TempDir()
	workspace := t.TempDir()
	gone := filepath.Join(project, ".factory", "runs", "20261209-090000-000001")
	bad := filepath.Join(project, "somewhere", "else")
	got := NewReader(16).ListRuns(workspace, []RunRef{{Dir: gone, Product: "p"}, {Dir: bad}, {Dir: ""}})
	validList(t, got)
	e := entryOf(t, got, "20261209-090000-000001")
	if e.Error != "the run's folder is gone" || e.State != nil || e.Product != nil {
		t.Errorf("the gone run's entry = %+v", e)
	}
	if b := entryOf(t, got, "else"); b.Error == "" {
		t.Errorf("a bad shape has no error: %+v", b)
	}
}

func TestListRunsKeepsOneCacheEntryPerRunFolder(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	da := place(t, fixture(t, "Done"), a, "20261209-090000-000001", nil)
	db := place(t, fixture(t, "Done"), b, "20261209-090000-000001", nil)
	r := NewReader(16)
	r.ListRuns(t.TempDir(), []RunRef{{Dir: da}, {Dir: db}})
	for _, p := range []string{a, b} {
		if len(r.listed[p]) != 1 {
			t.Errorf("cache of %s = %v; want one entry", p, r.listed[p])
		}
	}
}
