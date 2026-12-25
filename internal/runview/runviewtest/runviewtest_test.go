package runviewtest

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/ledger"
	"github.com/ouroboric-dev/odin/internal/run"
)

// lines reads the ledger of f, one event for each line, in order.
func lines(t *testing.T, f Fixture) []gungnir.Event {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(f.Dir, "ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var out []gungnir.Event
	for _, line := range bytes.Split(bytes.TrimSpace(b), []byte("\n")) {
		var e gungnir.Event
		if err := json.Unmarshal(line, &e); err != nil {
			t.Fatalf("a line of the ledger does not parse: %v\n%s", err, line)
		}
		out = append(out, e)
	}
	return out
}

// verified loads the state of f and checks its ledger against it.
func verified(t *testing.T, f Fixture) *run.State {
	t.Helper()
	s, err := run.LoadState(f.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.Verify(filepath.Join(f.Dir, "ledger.jsonl"), s.Ledger); err != nil {
		t.Fatalf("the ledger does not verify against run.json: %v", err)
	}
	if s.ID != f.ID || f.Dir != run.Dir(f.Project, f.ID) {
		t.Errorf("the fixture names run %s in %s; run.json says %s", f.ID, f.Dir, s.ID)
	}
	if held, known := run.Locked(f.Dir); held || !known {
		t.Error("a process still holds the run's lock")
	}
	return s
}

func count(events []gungnir.Event, name gungnir.EventName, node string) int {
	n := 0
	for _, e := range events {
		if e.Name == name && (node == "" || e.Node == node) {
			n++
		}
	}
	return n
}

// toyWalk is the toy graph's node ids, in order.
var toyWalk = []string{"design", "design-gate", "spec", "spec-gate", "plan", "dor", "plan-gate", "build", "check", "feature-gate",
	"merge-gate", "merge", "pointer-gate", "pointer"}

// timed runs a fixture helper and logs how long it took.
func timed(t *testing.T, make func(testing.TB) Fixture) Fixture {
	t.Helper()
	start := time.Now()
	f := make(t)
	t.Logf("the fixture run took %s", time.Since(start).Round(time.Millisecond))
	return f
}

func TestEachFixtureEndsWhereItSays(t *testing.T) {
	t.Parallel()
	t.Run("Gate", func(t *testing.T) {
		t.Parallel()
		f := timed(t, Gate)
		s := verified(t, f)
		if s.Status != run.StatusStopped || s.Pending != "design-gate" {
			t.Errorf("status %s, pending %q; want stopped at design-gate", s.Status, s.Pending)
		}
		if !slices.Equal(f.Walk, toyWalk) {
			t.Errorf("walk = %v, want %v", f.Walk, toyWalk)
		}
		if _, err := os.Stat(filepath.Join(f.Dir, "gates", "design-gate-1.md")); err != nil {
			t.Errorf("the waiting gate has no file: %v", err)
		}
	})
	t.Run("Done", func(t *testing.T) {
		t.Parallel()
		f := timed(t, Done)
		s := verified(t, f)
		if s.Status != run.StatusDone || s.Pending != "" {
			t.Errorf("status %s, pending %q; want done", s.Status, s.Pending)
		}
		ev := lines(t, f)
		if n := count(ev, gungnir.EventGateRejected, "spec-gate"); n != 1 {
			t.Errorf("spec-gate rejected %d times, want 1", n)
		}
		for _, g := range []string{"design-gate", "spec-gate", "plan-gate", "feature-gate", "merge-gate", "pointer-gate"} {
			if count(ev, gungnir.EventGateApproved, g) != 1 {
				t.Errorf("%s was not approved once", g)
			}
		}
		if s.Attempts["spec"] != 2 || ev[len(ev)-1].Name != gungnir.EventRunFinished {
			t.Errorf("spec ran %d times, the last line is %s; want 2 and run_finished", s.Attempts["spec"], ev[len(ev)-1].Name)
		}
		if !slices.Equal(f.Walk, toyWalk) {
			t.Errorf("walk = %v, want %v", f.Walk, toyWalk)
		}
	})
	t.Run("Loop", func(t *testing.T) {
		t.Parallel()
		f := timed(t, Loop)
		s := verified(t, f)
		if s.Status != run.StatusStopped || s.Pending != "feature-gate" {
			t.Errorf("status %s, pending %q; want stopped at feature-gate", s.Status, s.Pending)
		}
		if l := s.Loops["build"]; l == nil || l.State.Attempt != 2 || !l.State.Passed {
			t.Errorf("the loop's record = %+v; want attempt 2, passed", l)
		}
		ev := lines(t, f)
		raised := slices.IndexFunc(ev, func(e gungnir.Event) bool {
			return e.Name == gungnir.EventFindingRaised && e.FindingSeverity == "blocker" && e.Attempt == 1
		})
		if raised < 0 || count(ev, gungnir.EventFindingClosed, "") != 1 {
			t.Errorf("want a blocker raised in attempt 1 and closed once; raised at line %d, closed %d", raised, count(ev, gungnir.EventFindingClosed, ""))
		}
		if want := []string{"build", "feature-gate", "merge"}; !slices.Equal(f.Walk, want) {
			t.Errorf("walk = %v, want %v", f.Walk, want)
		}
	})
	t.Run("Tasks", func(t *testing.T) {
		t.Parallel()
		f := timed(t, Tasks)
		s := verified(t, f)
		if s.Status != run.StatusStopped || s.Pending != "gallery-t002-feature-gate" {
			t.Errorf("status %s, pending %q; want stopped at the second task's feature gate", s.Status, s.Pending)
		}
		got := map[string]schema.TaskStatus{}
		for _, ft := range s.Features {
			got[ft.ID] = ft.Status
		}
		want := map[string]schema.TaskStatus{"gallery-T001": schema.TaskDone, "gallery-T002": schema.TaskDoing,
			"gallery-T003": schema.TaskTodo, "gallery-T004": schema.TaskTodo}
		if len(got) != len(want) {
			t.Errorf("tasks = %v, want %v", got, want)
		}
		for id, st := range want {
			if got[id] != st {
				t.Errorf("task %s is %q, want %q", id, got[id], st)
			}
		}
		for _, id := range []string{"plan-gate", "gallery-t001-implement", "gallery-t002-feature-gate", "gallery-t004-move"} {
			if !slices.Contains(f.Walk, id) {
				t.Errorf("the walk lacks %s: %v", id, f.Walk)
			}
		}
		if slices.Contains(f.Walk, "tasks") {
			t.Errorf("the walk holds the foreach node, which is expanded: %v", f.Walk)
		}
	})
	t.Run("Fanout", func(t *testing.T) {
		t.Parallel()
		f := timed(t, Fanout)
		s := verified(t, f)
		if s.Status != run.StatusStopped || s.Pending != "ui-gate" {
			t.Errorf("status %s, pending %q; want stopped at ui-gate", s.Status, s.Pending)
		}
		for _, id := range []string{"home", "viewer", "login"} {
			key := "ui-screen-" + id
			if ref, ok := s.Outputs[key]; !ok || schema.Contract(ref.Contract) != schema.ContractUIScreen {
				t.Errorf("the answer of %s is not kept in run.json: %+v", id, ref)
			}
			if _, err := os.Stat(filepath.Join(f.Dir, "outputs", key+".json")); err != nil {
				t.Errorf("the answer of %s is not kept in the run folder: %v", id, err)
			}
		}
		// The record of a parallel fanout: two items start before either ends, and the fanout ends after all three.
		ev := lines(t, f)
		var started, ended []int
		for i, e := range ev {
			if !strings.HasPrefix(e.Node, "ui-screen-") {
				continue
			}
			switch e.Name {
			case gungnir.EventNodeStarted:
				started = append(started, i)
			case gungnir.EventNodeFinished:
				ended = append(ended, i)
			}
		}
		if len(started) != 3 || len(ended) != 3 || started[1] > ended[0] {
			t.Fatalf("items started at lines %v and ended at %v; want three of each, and two started before the first ended", started, ended)
		}
		end := slices.IndexFunc(ev, func(e gungnir.Event) bool { return e.Name == gungnir.EventNodeFinished && e.Node == "ui-design" })
		if end < 0 || end < ended[len(ended)-1] || !strings.Contains(ev[end].Result, "joined 3 screen(s)") {
			t.Errorf("the fanout's end is at line %d; want it after the items, joining the three screens", end)
		}
		if want := []string{"spec", "ui-outline", "ui-recipes", "ui-design", "ui-gate"}; !slices.Equal(f.Walk, want) {
			t.Errorf("walk = %v, want %v", f.Walk, want)
		}
	})
	t.Run("Resumed", func(t *testing.T) {
		t.Parallel()
		f := timed(t, Resumed)
		s := verified(t, f)
		if s.Status != run.StatusDone || s.Pending != "" || s.Attempts["build"] != 2 {
			t.Errorf("status %s, pending %q, build ran %d times; want done, and build twice", s.Status, s.Pending, s.Attempts["build"])
		}
		ev := lines(t, f)
		start := slices.IndexFunc(ev, func(e gungnir.Event) bool {
			return e.Name == gungnir.EventNodeStarted && e.Node == "build" && e.Attempt == 1
		})
		resumed := slices.IndexFunc(ev, func(e gungnir.Event) bool { return e.Name == gungnir.EventRunResumed })
		if start < 0 || resumed != start+1 {
			t.Fatalf("build's first session starts at line %d and the run resumes at line %d; want the resume right after it, with no end between", start, resumed)
		}
		if count(ev, gungnir.EventRunResumed, "") != 1 || count(ev, gungnir.EventRunFailed, "") != 0 {
			t.Errorf("want one run_resumed and no run_failed: the process was killed")
		}
		if !slices.Equal(f.Walk, toyWalk) {
			t.Errorf("walk = %v, want %v", f.Walk, toyWalk)
		}
	})
	t.Run("Cut", func(t *testing.T) {
		t.Parallel()
		f := Gate(t)
		c := Cut(t, f, 5)
		if c.Project == f.Project || c.ID != f.ID || c.Dir != run.Dir(c.Project, c.ID) || !slices.Equal(c.Walk, f.Walk) {
			t.Errorf("the cut = %+v, from %+v; want the same run in a new project", c, f)
		}
		whole, _ := os.ReadFile(filepath.Join(f.Dir, "ledger.jsonl"))
		cut, _ := os.ReadFile(filepath.Join(c.Dir, "ledger.jsonl"))
		want := strings.Join(strings.SplitAfter(string(whole), "\n")[:5], "")
		if string(cut) != want {
			t.Errorf("the cut ledger:\n%s\nwant the first 5 lines:\n%s", cut, want)
		}
		s, err := run.LoadState(c.Dir)
		if err != nil {
			t.Fatal(err)
		}
		if s.Status != run.StatusRunning || s.ID != f.ID {
			t.Errorf("the cut's run.json: status %s, id %s; want running, %s", s.Status, s.ID, f.ID)
		}
		if b, err := os.ReadFile(filepath.Join(c.Dir, "gates", "design-gate-1.md")); err != nil || len(b) == 0 {
			t.Errorf("the gate file was not copied: %v", err)
		}
		if held, known := run.Locked(c.Dir); held || !known {
			t.Error("a process holds the cut's lock")
		}
		entries, _ := os.ReadDir(c.Dir)
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		if want := []string{"gates", "ledger.jsonl", "run.json"}; !slices.Equal(names, want) {
			t.Errorf("the cut's folder holds %v, want %v", names, want)
		}
	})
}

// A document of testdata/fanout that is not valid is named before the run starts.
func TestABrokenFanoutDocumentIsNamedBeforeTheRun(t *testing.T) {
	t.Parallel()
	if _, err := fanoutScript(fanoutDir()); err != nil {
		t.Fatalf("the documents of testdata/fanout: %v", err)
	}
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(fanoutDir())); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "screens", "viewer.json")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, bytes.Replace(b, []byte(`"layout"`), []byte(`"layuot"`), 1), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = fanoutScript(dir)
	if err == nil || !strings.Contains(err.Error(), "screens/viewer.json") || !strings.Contains(err.Error(), string(schema.ContractUIScreen)) {
		t.Errorf("fanoutScript() = %v; want the broken file named, with its contract", err)
	}
}
