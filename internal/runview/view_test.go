package runview_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runview"
	"github.com/ouroboric-dev/odin/internal/runview/runviewtest"
)

// fixture is the fixture run of the name, built once for the tests of both packages of this folder (fixtures_test.go).
func fixture(t *testing.T, name string) runviewtest.Fixture {
	t.Helper()
	return runview.SharedFixture(t, name)
}

// build is the view of the run in dir, held to its contract: the schema of ygg.run-view/v1 and RunView.Check.
func build(t *testing.T, dir string) *schema.RunView {
	t.Helper()
	v, err := runview.Build(dir)
	if err != nil {
		t.Fatalf("Build(%s) = %v", dir, err)
	}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := schema.Decode[schema.RunView](schema.ContractRunView, b); err != nil {
		t.Fatalf("the view of %s does not hold to %s: %v\n%s", dir, schema.ContractRunView, err, b)
	}
	return v
}

func nodeOf(t *testing.T, nodes []schema.RunViewNode, id string) schema.RunViewNode {
	t.Helper()
	for _, n := range nodes {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("no node %s among %d", id, len(nodes))
	return schema.RunViewNode{}
}

// ledgerOf is the lines of the run's ledger.
func ledgerOf(t *testing.T, dir string) []gungnir.Event {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var out []gungnir.Event
	for _, l := range bytes.Split(bytes.TrimSpace(b), []byte("\n")) {
		var e gungnir.Event
		if err := json.Unmarshal(l, &e); err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	return out
}

// lineOf is the line number of the nth line (from 1) that matches.
func lineOf(t *testing.T, events []gungnir.Event, nth int, match func(gungnir.Event) bool) int {
	t.Helper()
	for i, e := range events {
		if match(e) {
			if nth--; nth == 0 {
				return i + 1
			}
		}
	}
	t.Fatal("the ledger has no such line")
	return 0
}

// copyRun copies the run folder of f into a new project, with its state changed by edit, and returns the copy's
// folder.
func copyRun(t *testing.T, f runviewtest.Fixture, edit func(*run.State)) string {
	t.Helper()
	dir := run.Dir(t.TempDir(), f.ID)
	if err := os.CopyFS(dir, os.DirFS(f.Dir)); err != nil {
		t.Fatal(err)
	}
	st, err := run.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if edit != nil {
		edit(st)
	}
	if err := st.Save(dir); err != nil {
		t.Fatal(err)
	}
	return dir
}

// The view has who does each step and where, by the step's name; that of a run of an older ygg has none.
func TestTheViewHasWhoDoesEachStep(t *testing.T) {
	t.Parallel()
	f := fixture(t, "Gate")
	paid := true
	want := map[string]schema.StepChoice{"plan": {Agent: "opencode", Model: "glimmer", Effort: "high", Endpoint: "home", EndpointModel: "glimmer-q8", Paid: &paid}, "build": {Agent: "scripted", Model: "none"}}
	v := build(t, copyRun(t, f, func(st *run.State) {
		st.Steps = map[string]run.StepRecord{}
		for name, c := range want {
			st.Steps[name] = run.StepRecord{Role: "planner", StepChoice: c, Remarks: []string{"a remark."}}
		}
	}))
	if !reflect.DeepEqual(v.Steps, want) {
		t.Errorf("the steps are %+v, want %+v", v.Steps, want)
	}
	if v = build(t, copyRun(t, f, func(st *run.State) { st.Steps = nil })); v.Steps != nil {
		t.Errorf("a run with roles alone has the steps %+v", v.Steps)
	}
}

// run.json can say what a step uses from now on: the view tells what the ledger has of it.
func TestTheViewReadsTheLedgerForAStep(t *testing.T) {
	t.Parallel()
	paid := false
	now := schema.StepChoice{Agent: "opencode", Model: "glimmer", Endpoint: "home", EndpointModel: "glimmer-q8", Paid: &paid}
	v := build(t, copyRun(t, fixture(t, "Gate"), func(st *run.State) {
		st.Steps = map[string]run.StepRecord{"design": {Role: "planner", StepChoice: now}, "later": {Role: "planner", StepChoice: now}}
	}))
	want := map[string]schema.StepChoice{"design": {Agent: "scripted", Model: "none"}, "later": now}
	if !reflect.DeepEqual(v.Steps, want) {
		t.Errorf("the steps are %+v, want %+v", v.Steps, want)
	}
}

func TestTheViewOfEachFixtureRun(t *testing.T) {
	t.Run("Gate", func(t *testing.T) {
		f := fixture(t, "Gate")
		v := build(t, f.Dir)
		if v.Run.State != "stopped" || v.Run.Lock != "free" || v.Pack.State != "same" {
			t.Errorf("run %s, lock %s, pack %s; want stopped, free and the same pack", v.Run.State, v.Run.Lock, v.Pack.State)
		}
		if s := nodeOf(t, v.Nodes, "design-gate").State; s != "waiting" {
			t.Errorf("design-gate is %s; want waiting", s)
		}
		want, err := os.ReadFile(filepath.Join(f.Dir, "gates", "design-gate-1.md"))
		if err != nil {
			t.Fatal(err)
		}
		if w := v.Waiting; w == nil || w.Node != "design-gate" || w.Box != "design-gate" || w.Gate != "design" || w.File != "gates/design-gate-1.md" ||
			w.Text != string(want) || w.Error != "" {
			t.Errorf("waiting = %+v; want design-gate's file with its bytes", w)
		}
	})
	t.Run("Done", func(t *testing.T) {
		v := build(t, fixture(t, "Done").Dir)
		if v.Run.State != "done" || v.Run.Current != nil || len(v.Sessions) != 0 {
			t.Errorf("run %s, current %+v, %d sessions; want done, past the last step, and none", v.Run.State, v.Run.Current, len(v.Sessions))
		}
		for _, n := range v.Nodes {
			if n.State != "done" && n.State != "skipped" {
				t.Errorf("%s is %s; want done or skipped", n.ID, n.State)
			}
			if n.Time.Since != nil {
				t.Errorf("%s's time still runs in a run that is done", n.ID)
			}
		}
		spec := nodeOf(t, v.Nodes, "spec-gate")
		if spec.Rejections != 1 || len(spec.Runs) != 2 || spec.Runs[0].Result != "rejected" || spec.Runs[0].Note != "Name the users." {
			t.Errorf("spec-gate = %+v; want one rejection, then an approval", spec)
		}
		if r := nodeOf(t, v.Nodes, "spec").Runs; len(r) != 2 || r[1].Attempt != 2 {
			t.Errorf("spec's runs = %+v; want two attempts", r)
		}
	})
	t.Run("Loop", func(t *testing.T) {
		v := build(t, fixture(t, "Loop").Dir)
		l := nodeOf(t, v.Nodes, "build")
		if l.Loop == nil || l.Loop.Attempt != 2 || l.Loop.Limit != 3 || !l.Loop.Passed || l.State != "done" {
			t.Errorf("the loop = %s, %+v; want done, passed at attempt 2 of 3", l.State, l.Loop)
		}
		if len(l.Runs) != 2 || l.Runs[0].Attempt != 1 || l.Runs[0].Result != "sent-back" || l.Runs[1].Result != "passed" {
			t.Errorf("the loop's runs = %+v; want attempt 1 sent back, attempt 2 passed", l.Runs)
		}
		for _, id := range []string{"build-spec", "build-quality"} {
			if r := nodeOf(t, v.Nodes, id); r.State != "done" || len(r.Runs) != 2 {
				t.Errorf("the reviewer %s = %s with %d runs; want done with two", id, r.State, len(r.Runs))
			}
		}
	})
	t.Run("Tasks", func(t *testing.T) {
		v := build(t, fixture(t, "Tasks").Dir)
		c := v.TaskCounts
		if c.Done != 1 || c.Doing != 1 || c.Todo != c.Total-2 || c.Blocked != 0 || c.Total < 3 {
			t.Errorf("the counts = %+v; want 1 done, 1 doing and the rest to do", c)
		}
		for _, k := range v.Tasks {
			if k.Status == "doing" && k.Step != "feature-gate" {
				t.Errorf("the doing task %s is at %q; want feature-gate", k.ID, k.Step)
			}
			if k.Status == "doing" && nodeOf(t, k.Nodes, "feature-gate").State != "waiting" {
				t.Errorf("the doing task's feature-gate is not waiting")
			}
			if k.Status != "doing" && k.Step != "" {
				t.Errorf("the task %s (%s) has the step %q", k.ID, k.Status, k.Step)
			}
		}
		if s := nodeOf(t, v.Nodes, "tasks").State; s != "waiting" {
			t.Errorf("the foreach is %s; want waiting, as its copy of the gate", s)
		}
		// A foreach whose task waits at a gate is still under way: its last run runs while the run counts on.
		if r := nodeOf(t, v.Nodes, "tasks").Runs; len(r) != 1 || r[0].Result != "running" || r[0].Time.Since == nil {
			t.Errorf("the foreach's runs = %+v; want one, running, its time still running", r)
		}
		for _, id := range []string{"design-docs", "spec-docs", "plan-docs", "ready", "leaves"} {
			if s := nodeOf(t, v.Nodes, id).State; s != "done" {
				t.Errorf("%s is %s; want done", id, s)
			}
		}
	})
	t.Run("Fanout", func(t *testing.T) {
		f := fixture(t, "Fanout")
		v := build(t, f.Dir)
		fan := nodeOf(t, v.Nodes, "ui-design")
		if fan.State != "done" || len(fan.Items) != 3 {
			t.Fatalf("the fanout = %s with %d items; want done with three", fan.State, len(fan.Items))
		}
		for _, it := range fan.Items {
			if it.State != "done" || it.Attempt != 1 || len(it.Runs) != 1 || it.Note == "" {
				t.Errorf("item %+v; want done in attempt 1, with its note", it)
			}
		}
		// The fanout has render: skip, so its ledger names no shell: the view has the shells the ledger has.
		var shells []string
		for _, e := range ledgerOf(t, f.Dir) {
			if strings.Contains(e.Node, "--shell-") {
				shells = append(shells, e.Node)
			}
		}
		if len(fan.Shells) != len(shells) {
			t.Errorf("the fanout has the shells %+v; the ledger names %v", fan.Shells, shells)
		}
		if s := nodeOf(t, v.Nodes, "ui-screen").State; s != "done" {
			t.Errorf("the fanout's body node is %s; want its fanout's state", s)
		}
	})
}

// Spec criterion 13.
func TestTwoItemsOfAParallelFanoutAreBothSessions(t *testing.T) {
	f := fixture(t, "Fanout")
	n := lineOf(t, ledgerOf(t, f.Dir), 2, func(e gungnir.Event) bool {
		return e.Name == gungnir.EventNodeStarted && strings.HasPrefix(e.Node, "ui-screen-")
	})
	cut := runviewtest.Cut(t, f, n)
	release, err := lock.Take(filepath.Join(cut.Dir, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	v := build(t, cut.Dir)
	if v.Run.State != "running" || len(v.Sessions) != 2 {
		t.Fatalf("run %s with the sessions %+v; want running with two", v.Run.State, v.Sessions)
	}
	for _, s := range v.Sessions {
		if s.Box != "ui-design" || s.Item == "" || s.Name != "ui-screen-"+s.Item || s.Attempt != 1 || s.Role != "planner" {
			t.Errorf("session %+v; want an item of ui-design", s)
		}
	}
	if fan := nodeOf(t, v.Nodes, "ui-design"); fan.State != "running" || fan.Time.Since == nil {
		t.Errorf("the fanout is %s, time %+v; want running, its time still running", fan.State, fan.Time)
	}
}

// Review focus 1.
func TestAChangedPackIsSaidAndItsLostNamesAreListed(t *testing.T) {
	f := fixture(t, "Done")
	st, err := run.LoadState(f.Dir)
	if err != nil {
		t.Fatal(err)
	}
	pack := filepath.Join(t.TempDir(), "toy")
	if err := os.CopyFS(pack, os.DirFS(st.GraphDir)); err != nil {
		t.Fatal(err)
	}
	graphFile := filepath.Join(pack, "graph.yaml")
	text, err := os.ReadFile(graphFile)
	if err != nil {
		t.Fatal(err)
	}
	renamed := strings.Replace(string(text), "{ id: design,", "{ id: sketch,", 1)
	if renamed == string(text) {
		t.Fatal("the toy graph has no node design to rename")
	}
	if err := os.WriteFile(graphFile, []byte(renamed), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Run("changed", func(t *testing.T) {
		v := build(t, copyRun(t, f, func(s *run.State) { s.GraphDir = pack }))
		if v.Pack.State != "changed" || v.Pack.Error == "" {
			t.Errorf("pack = %+v; want changed, with what changed", v.Pack)
		}
		var design int
		for _, e := range ledgerOf(t, f.Dir) {
			if e.Node == "design" {
				design++
			}
		}
		if len(v.Unplaced) != 1 || v.Unplaced[0].Name != "design" || v.Unplaced[0].Count != design || len(v.Unplaced[0].Lines) != design {
			t.Errorf("unplaced = %+v; want the %d lines of design", v.Unplaced, design)
		}
		if s := nodeOf(t, v.Nodes, "sketch").State; s != "skipped" {
			t.Errorf("the renamed node is %s; want skipped, as it has no run", s)
		}
	})
	t.Run("the same pack", func(t *testing.T) {
		if v := build(t, f.Dir); v.Pack.State != "same" || len(v.Unplaced) != 0 {
			t.Errorf("pack = %+v with %d names unplaced; want the same pack and every name placed", v.Pack, len(v.Unplaced))
		}
	})
	t.Run("missing", func(t *testing.T) {
		v := build(t, copyRun(t, f, func(s *run.State) { s.GraphDir = filepath.Join(t.TempDir(), "gone") }))
		if v.Pack.State != "missing" || v.Pack.Error == "" || len(v.Nodes) != 0 || len(v.Unplaced) == 0 {
			t.Errorf("pack = %+v, %d nodes, %d names unplaced; want missing, no node, every name unplaced", v.Pack, len(v.Nodes), len(v.Unplaced))
		}
	})
	t.Run("refused", func(t *testing.T) {
		bad := filepath.Join(t.TempDir(), "toy")
		if err := os.CopyFS(bad, os.DirFS(pack)); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(bad, "graph.yaml"), []byte(renamed+"  - { id: odd, kind: nothing-known }\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		v := build(t, copyRun(t, f, func(s *run.State) { s.GraphDir = bad }))
		if v.Pack.State != "refused" || v.Pack.Error == "" || len(v.Nodes) != 0 {
			t.Errorf("pack = %+v, %d nodes; want refused, with the reader's words, and no node", v.Pack, len(v.Nodes))
		}
	})
	t.Run("a link", func(t *testing.T) {
		link := filepath.Join(t.TempDir(), "toy")
		if err := os.Symlink(pack, link); err != nil {
			t.Fatal(err)
		}
		if v := build(t, copyRun(t, f, func(s *run.State) { s.GraphDir = link })); v.Pack.State != "refused" || len(v.Nodes) != 0 {
			t.Errorf("pack = %+v; want refused", v.Pack)
		}
	})
}

// Review focus 2.
func TestAResumedRunHasNoGhostSession(t *testing.T) {
	f := fixture(t, "Resumed")
	events := ledgerOf(t, f.Dir)
	killed := lineOf(t, events, 1, func(e gungnir.Event) bool { return e.Name == gungnir.EventNodeStarted && e.Node == "build" })
	resumed := lineOf(t, events, 1, func(e gungnir.Event) bool { return e.Name == gungnir.EventRunResumed })
	gap := events[resumed-1].Time.Sub(events[resumed-2].Time).Milliseconds()

	v := build(t, f.Dir)
	b := nodeOf(t, v.Nodes, "build")
	if len(b.Runs) != 2 || b.Runs[0].Result != "stopped" || b.Runs[0].Attempt != 1 || b.Runs[1].Result != "finished" || b.State != "done" {
		t.Errorf("build = %s, %+v; want the killed session stopped, then attempt 2 finished", b.State, b.Runs)
	}
	if v.Run.StoppedTime.MS != gap || gap <= 0 || v.Run.StoppedTime.Since != nil {
		t.Errorf("stopped_time = %+v; want the gap of %d ms before the resume", v.Run.StoppedTime, gap)
	}
	if len(v.Sessions) != 0 {
		t.Errorf("sessions = %+v; want none", v.Sessions)
	}

	// The run as the killed process left it: running, and no process holds its lock.
	cut := runviewtest.Cut(t, f, killed)
	v = build(t, cut.Dir)
	if v.Run.State != "interrupted" || v.Run.Lock != "free" || len(v.Sessions) != 0 {
		t.Errorf("run %s, lock %s, sessions %+v; want interrupted, free and no session", v.Run.State, v.Run.Lock, v.Sessions)
	}
	if b := nodeOf(t, v.Nodes, "build"); b.State != "interrupted" || b.Runs[0].Result != "interrupted" {
		t.Errorf("build = %s, %+v; want interrupted", b.State, b.Runs)
	}
}

// Review focus 3.
func TestTextFromTheRunIsCleanedOrKept(t *testing.T) {
	const hostile = "<script>alert(1)</script> ‏right to left \x1b[31mred\x1b[0m"
	f := fixture(t, "Gate")
	dir := copyRun(t, f, func(s *run.State) {
		s.Features = []schema.FeatureRecord{{Feature: schema.Feature{ID: "T1", Title: "One", Layer: "repos/app"}, Status: schema.TaskBlocked, Why: hostile}}
		s.Paused = &run.Pause{Node: "spec", Reason: hostile}
		s.Error = hostile
	})
	// The design session's summary, and the gate's line, carry the text too.
	events := ledgerOf(t, dir)
	var lines bytes.Buffer
	for _, e := range events {
		switch {
		case e.Name == gungnir.EventNodeFinished && e.Node == "design":
			e.Result = hostile
		case e.Name == gungnir.EventGatePending:
			e.Note = hostile
		}
		b, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		lines.Write(append(b, '\n'))
	}
	if err := os.WriteFile(filepath.Join(dir, "ledger.jsonl"), lines.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "gates", "design-gate-1.md"), []byte(hostile), 0o644); err != nil {
		t.Fatal(err)
	}

	v := build(t, dir)
	clean := metrics.Clean(hostile)
	if strings.ContainsAny(clean, "‏\x1b") {
		t.Fatalf("metrics.Clean left a mark: %q", clean)
	}
	for what, got := range map[string]string{
		"the summary":        nodeOf(t, v.Nodes, "design").Runs[0].Note,
		"the gate's note":    nodeOf(t, v.Nodes, "design-gate").Runs[0].Note,
		"the pause's reason": v.Run.Paused.Reason,
		"the run's error":    v.Run.Error,
		"the task's why":     v.Tasks[0].Why,
	} {
		if got != clean {
			t.Errorf("%s = %q; want %q", what, got, clean)
		}
	}
	if v.Waiting == nil || v.Waiting.Text != hostile {
		t.Errorf("waiting = %+v; want the gate file's bytes as they are", v.Waiting)
	}
}

// The view says until when a process waits for the answer, only while one does.
func TestTheViewSaysUntilWhenAProcessWaits(t *testing.T) {
	f := fixture(t, "Gate")
	if w := build(t, f.Dir).Waiting; w == nil || w.Until != nil {
		t.Fatalf("waiting = %+v; want no time while no process waits", w)
	}
	until := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	release, err := lock.Take(filepath.Join(f.Dir, "waiter.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := os.WriteFile(filepath.Join(f.Dir, "waiter.json"), []byte(`{"until":"`+until.Format(time.RFC3339)+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if w := build(t, f.Dir).Waiting; w == nil || w.Until == nil || !w.Until.Equal(until) {
		t.Errorf("waiting = %+v; want until %s", w, until)
	}
}

// The marks of a usage that run.json has and the view does not say keep no view from being written.
func TestTheViewTakesEachMarkOfTheUsage(t *testing.T) {
	t.Parallel()
	dir := copyRun(t, fixture(t, "Done"), func(s *run.State) {
		s.Usage.CostEstimated, s.Usage.BilledEstimated, s.Usage.CostFromGateway = true, true, true
	})
	data, err := json.Marshal(build(t, dir))
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(schema.ContractRunView, data); err != nil {
		t.Error(err)
	}
}
