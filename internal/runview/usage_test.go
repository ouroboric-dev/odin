package runview

import (
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
)

// What each run, node, item and task used (DD-T03): the usage lines of the ledger, placed by runmap.

// spent is the line e with a session's usage: tokens in and out, turns, and a cost.
func spent(e gungnir.Event, in, out, turns int64, cost float64) gungnir.Event {
	e.InputTokens, e.OutputTokens, e.Turns, e.CostUSD = in, out, turns, cost
	e.Adapter, e.Model = "claude-code", "claude-sonnet-5-5"
	return e
}

// seqd gives each line its number, as the ledger does.
func seqd(lines []gungnir.Event) []gungnir.Event {
	for i := range lines {
		lines[i].Seq = int64(i + 1)
	}
	return lines
}

// viewOfLines is the view of a hand-made run and what the view leaves unplaced, held to the schema.
func viewOfLines(t *testing.T, g *schema.Graph, st *run.State, lines []gungnir.Event) (*schema.RunView, *schema.RunViewUsage) {
	t.Helper()
	v, b := makeView(input{state: st, events: lines, ledger: schema.RunViewLedger{Lines: len(lines)}, lock: "held", graph: g,
		pack: schema.RunViewPack{Name: "g", Version: "1.0.0", Dir: "/packs/g", State: "same"}})
	valid(t, v)
	if err := v.Check(); err != nil {
		t.Fatalf("RunView.Check() = %v", err)
	}
	return v, b.unplacedUse
}

func TestTwoStagesEachHaveTheirOwnUsage(t *testing.T) {
	g := graphOf(node("a", schema.KindAgent), node("b", schema.KindAgent), node("c", schema.KindAgent))
	lines := seqd([]gungnir.Event{
		line(1, gungnir.EventNodeStarted, "a", 1), spent(line(2, gungnir.EventNodeFinished, "a", 1), 100, 10, 3, 0.5),
		line(3, gungnir.EventNodeStarted, "b", 1), spent(line(4, gungnir.EventNodeFinished, "b", 1), 200, 20, 5, 1.5),
		spent(line(5, gungnir.EventNodeFinished, "ghost", 1), 7, 1, 1, 0.25), // a name the graph does not have
		line(6, gungnir.EventNodeStarted, "c", 1),
	})
	v, unplaced := viewOfLines(t, g, stateOf(run.StatusRunning, 2), lines)
	a, b, c := find(t, v, "", "a"), find(t, v, "", "b"), find(t, v, "", "c")
	if a.Usage == nil || a.Usage.InTok != 100 || a.Usage.Turns != 3 || a.Usage.CostUSD != 0.5 || a.Usage.Sessions != 1 {
		t.Errorf("a usage = %+v; want 100 in, 3 turns, 0.5, 1 session", a.Usage)
	}
	if b.Usage == nil || b.Usage.InTok != 200 || b.Usage.Turns != 5 || b.Usage.CostUSD != 1.5 {
		t.Errorf("b usage = %+v; want 200 in, 5 turns, 1.5", b.Usage)
	}
	if a.Runs[0].Usage == nil || a.Runs[0].Usage.Turns != 3 {
		t.Errorf("a's run usage = %+v; want its session's", a.Runs[0].Usage)
	}
	if c.Usage != nil || c.Runs[0].Usage != nil {
		t.Errorf("c has a running session with no usage line yet: usage = %+v, run = %+v; want none", c.Usage, c.Runs[0].Usage)
	}
	if unplaced == nil || unplaced.InTok != 7 || unplaced.Sessions != 1 {
		t.Errorf("unplaced usage = %+v; want the ghost's 7 in, 1 session", unplaced)
	}
	if got, want := total(v, unplaced), fromLedger(lines); got != want {
		t.Errorf("placed + unplaced = %+v; the ledger's = %+v", got, want)
	}
}

// total is every placed usage plus the unplaced: a task holds its nodes', so its nodes are not added again.
func total(v *schema.RunView, unplaced *schema.RunViewUsage) schema.RunViewUsage {
	var sum schema.RunViewUsage
	add := func(u *schema.RunViewUsage) {
		if u != nil {
			sum = *addUse(&sum, u)
		}
	}
	for _, n := range v.Nodes {
		add(n.Usage)
		for _, it := range n.Items {
			add(it.Usage)
		}
	}
	for _, k := range v.Tasks {
		add(k.Usage)
	}
	add(unplaced)
	return sum
}

// fromLedger is the usage of the ledger's session lines, summed by metrics' rule.
func fromLedger(lines []gungnir.Event) schema.RunViewUsage {
	var sum schema.RunViewUsage
	seen := map[int64]bool{}
	for _, e := range lines {
		if u := usageOf(e); u != nil && !seen[e.Seq] {
			seen[e.Seq] = true
			sum = *addUse(&sum, u)
		}
	}
	return sum
}

func TestASessionTheLedgerRepeatsCountsOnce(t *testing.T) {
	g := graphOf(node("a", schema.KindAgent))
	done := spent(line(2, gungnir.EventNodeFinished, "a", 1), 100, 10, 3, 0.5)
	lines := seqd([]gungnir.Event{line(1, gungnir.EventNodeStarted, "a", 1), done})
	lines = append(lines, lines[1]) // the same line, with the same seq, read again
	v, unplaced := viewOfLines(t, g, stateOf(run.StatusDone, 1), lines)
	if u := find(t, v, "", "a").Usage; u == nil || u.Sessions != 1 || u.InTok != 100 || u.CostUSD != 0.5 {
		t.Errorf("a usage = %+v; want the session once", u)
	}
	if unplaced != nil {
		t.Errorf("unplaced usage = %+v; want none", unplaced)
	}
}

func TestARetriedSessionCountsEachRunOnce(t *testing.T) {
	g := graphOf(node("a", schema.KindAgent))
	// A session cut by a kill has no usage line; the resume runs it again, and that session has one.
	lines := seqd([]gungnir.Event{
		line(1, gungnir.EventNodeStarted, "a", 1), line(2, gungnir.EventRunResumed, "", 0),
		line(3, gungnir.EventNodeStarted, "a", 1), spent(line(4, gungnir.EventNodeFinished, "a", 1), 100, 10, 3, 0.5),
	})
	v, _ := viewOfLines(t, g, stateOf(run.StatusDone, 1), lines)
	a := find(t, v, "", "a")
	if len(a.Runs) != 2 || a.Runs[0].Usage != nil || a.Runs[1].Usage == nil || a.Usage == nil || a.Usage.Sessions != 1 {
		t.Errorf("runs = %+v, usage = %+v; want two runs, only the second with usage, and one session", a.Runs, a.Usage)
	}
}

func TestALocalSessionReadsCostZero(t *testing.T) {
	g := graphOf(node("a", schema.KindAgent))
	e := spent(line(2, gungnir.EventNodeFinished, "a", 1), 1000, 100, 4, 0)
	e.Adapter, e.Model, e.Provider = "opencode", "local/qwen3-coder", "local"
	v, _ := viewOfLines(t, g, stateOf(run.StatusDone, 1), seqd([]gungnir.Event{line(1, gungnir.EventNodeStarted, "a", 1), e}))
	u := find(t, v, "", "a").Usage
	if u == nil || u.CostUSD != 0 || u.Sessions != 1 || u.LocalSessions != 1 || u.Turns != 4 {
		t.Errorf("usage = %+v; want cost 0, 1 session, 1 local session, 4 turns", u)
	}
}

func TestEstimatedAndBilledCostCarryOver(t *testing.T) {
	g := graphOf(node("a", schema.KindAgent))
	e1 := spent(line(2, gungnir.EventNodeFinished, "a", 1), 1, 1, 1, 0.5)
	e1.Adapter, e1.Model = "openrouter", "some/model"
	e2 := spent(line(4, gungnir.EventNodeFinished, "a", 2), 1, 1, 1, 0.25)
	e2.CostEstimated = true
	lines := seqd([]gungnir.Event{line(1, gungnir.EventNodeStarted, "a", 1), e1, line(3, gungnir.EventNodeStarted, "a", 2), e2})
	v, _ := viewOfLines(t, g, stateOf(run.StatusDone, 1), lines)
	u := find(t, v, "", "a").Usage
	if u == nil || !u.CostEstimated || u.CostUSD != 0.75 || u.Sessions != 2 || u.BilledUSD != 0.5 {
		t.Errorf("usage = %+v; want 0.75 estimated, 0.5 billed, 2 sessions", u)
	}
	if r := find(t, v, "", "a").Runs; r[0].Usage.CostEstimated || !r[1].Usage.CostEstimated {
		t.Errorf("only the second run's cost is estimated: %+v, %+v", r[0].Usage, r[1].Usage)
	}
}

func TestARowWithNoSessionHasNoUsage(t *testing.T) {
	g := graphOf(node("a", schema.KindAgent), node("g", schema.KindGate), node("b", schema.KindAgent))
	lines := seqd([]gungnir.Event{
		line(1, gungnir.EventNodeStarted, "a", 1), spent(line(2, gungnir.EventNodeFinished, "a", 1), 1, 1, 1, 0.1),
		line(3, gungnir.EventGatePending, "g", 0),
	})
	v, unplaced := viewOfLines(t, g, stateOf(run.StatusStopped, 1), lines)
	for _, id := range []string{"g", "b"} {
		if n := find(t, v, "", id); n.Usage != nil || len(n.Runs) > 0 && n.Runs[0].Usage != nil {
			t.Errorf("%s has usage %+v; want none", id, n.Usage)
		}
	}
	if unplaced != nil {
		t.Errorf("unplaced = %+v; want none", unplaced)
	}
	// a session that spent nothing writes no usage fields: it is no usage
	e := line(2, gungnir.EventNodeFinished, "a", 1)
	v, _ = viewOfLines(t, g, stateOf(run.StatusStopped, 1), seqd([]gungnir.Event{line(1, gungnir.EventNodeStarted, "a", 1), e}))
	if u := find(t, v, "", "a").Usage; u != nil {
		t.Errorf("a session with no usage fields gave %+v; want none", u)
	}
}

func TestALoopsUsageIsItsImplementersAndReviewersNotTheLoops(t *testing.T) {
	g := graphOf(loopOf("l", "r"))
	st := stateOf(run.StatusRunning, 0)
	lines := seqd([]gungnir.Event{
		line(1, gungnir.EventLoopAttempt, "l", 1),
		line(2, gungnir.EventNodeStarted, "l", 1), spent(line(3, gungnir.EventNodeFinished, "l", 1), 10, 1, 2, 0.1),
		line(4, gungnir.EventNodeStarted, "l-r", 1), spent(line(5, gungnir.EventNodeFinished, "l-r", 1), 20, 2, 3, 0.2),
		line(6, gungnir.EventLoopAttempt, "l", 2),
		line(7, gungnir.EventNodeStarted, "l", 2), spent(line(8, gungnir.EventNodeFinished, "l", 2), 30, 3, 4, 0.3),
	})
	v, unplaced := viewOfLines(t, g, st, lines)
	impl, rev, loop, checks := find(t, v, "", "l-implementer"), find(t, v, "", "l-r"), find(t, v, "", "l"), find(t, v, "", "l-checks")
	if impl.Usage == nil || impl.Usage.InTok != 40 || impl.Usage.Sessions != 2 || len(impl.Runs) != 2 || impl.Runs[1].Usage.InTok != 30 {
		t.Errorf("implementer usage = %+v, runs = %+v; want 40 in over 2 sessions", impl.Usage, impl.Runs)
	}
	if rev.Usage == nil || rev.Usage.InTok != 20 {
		t.Errorf("reviewer usage = %+v; want 20 in", rev.Usage)
	}
	if loop.Usage != nil || checks.Usage != nil {
		t.Errorf("the loop has %+v and its checks %+v; want none, as its sessions are on the implementer and the reviewers", loop.Usage, checks.Usage)
	}
	if got, want := total(v, unplaced), fromLedger(lines); got != want {
		t.Errorf("placed + unplaced = %+v; the ledger's = %+v", got, want)
	}
}

func TestATasksUsageIsItsNodesAndTasksDoNotMixByPrefix(t *testing.T) {
	g := graphOf(foreachOf("build", loopOf("impl", "rev")))
	st := stateOf(run.StatusRunning, 0)
	st.Features = []schema.FeatureRecord{featureOf("T1", schema.TaskDoing), featureOf("T1-implement", schema.TaskDoing)}
	lines := seqd([]gungnir.Event{
		line(1, gungnir.EventNodeStarted, "t1-impl", 1), spent(line(2, gungnir.EventNodeFinished, "t1-impl", 1), 10, 1, 2, 0.1),
		line(3, gungnir.EventNodeStarted, "t1-impl-rev", 1), spent(line(4, gungnir.EventNodeFinished, "t1-impl-rev", 1), 20, 2, 3, 0.2),
		line(5, gungnir.EventNodeStarted, "t1-implement-impl", 1), spent(line(6, gungnir.EventNodeFinished, "t1-implement-impl", 1), 400, 4, 9, 0.4),
	})
	v, unplaced := viewOfLines(t, g, st, lines)
	var t1, t1i *schema.RunViewTask
	for i := range v.Tasks {
		switch v.Tasks[i].Slug {
		case "t1":
			t1 = &v.Tasks[i]
		case "t1-implement":
			t1i = &v.Tasks[i]
		}
	}
	if t1 == nil || t1i == nil {
		t.Fatalf("tasks = %+v", v.Tasks)
	}
	if t1.Usage == nil || t1.Usage.InTok != 30 || t1.Usage.Sessions != 2 || t1.Usage.Turns != 5 {
		t.Errorf("T1 usage = %+v; want 30 in, 2 sessions, 5 turns (its own two sessions, not T1-implement's)", t1.Usage)
	}
	if t1i.Usage == nil || t1i.Usage.InTok != 400 || t1i.Usage.Sessions != 1 {
		t.Errorf("T1-implement usage = %+v; want its own 400 in", t1i.Usage)
	}
	if got, want := total(v, unplaced), fromLedger(lines); got != want {
		t.Errorf("placed + unplaced = %+v; the ledger's = %+v", got, want)
	}
}

func TestAnItemsUsageIsItsSessions(t *testing.T) {
	g := graphOf(node("outline", schema.KindAgent), fanoutOf("f", "outline", "w"))
	st := stateOf(run.StatusRunning, 1)
	st.Attempts = map[string]int{"w-x": 1, "w-y": 1}
	lines := seqd([]gungnir.Event{
		line(1, gungnir.EventNodeStarted, "w-x", 1), spent(line(2, gungnir.EventNodeFinished, "w-x", 1), 10, 1, 2, 0.1),
		line(3, gungnir.EventNodeStarted, "w-y", 1),
	})
	v, unplaced := viewOfLines(t, g, st, lines)
	f := find(t, v, "", "f")
	if len(f.Items) != 2 || f.Items[0].Usage == nil || f.Items[0].Usage.InTok != 10 || f.Items[1].Usage != nil {
		t.Errorf("items = %+v; want x with 10 in and y with none", f.Items)
	}
	if f.Usage != nil {
		t.Errorf("the fanout has %+v; want none, as its items hold the sessions", f.Usage)
	}
	if got, want := total(v, unplaced), fromLedger(lines); got != want {
		t.Errorf("placed + unplaced = %+v; the ledger's = %+v", got, want)
	}
}

func TestTheRunsTotalLinesAreNotSessions(t *testing.T) {
	g := graphOf(node("a", schema.KindAgent))
	fin := spent(line(3, gungnir.EventRunFinished, "", 0), 100, 10, 3, 0.5)
	lines := seqd([]gungnir.Event{line(1, gungnir.EventNodeStarted, "a", 1), spent(line(2, gungnir.EventNodeFinished, "a", 1), 100, 10, 3, 0.5), fin})
	v, unplaced := viewOfLines(t, g, stateOf(run.StatusDone, 1), lines)
	if u := find(t, v, "", "a").Usage; u == nil || u.Sessions != 1 || u.InTok != 100 {
		t.Errorf("usage = %+v; want the session once, not again in run_finished", u)
	}
	if unplaced != nil {
		t.Errorf("unplaced = %+v; want none: run_finished repeats the sessions", unplaced)
	}
}

// Every fixture run: what the view places on its rows adds up to what ygg view metrics reads from the same ledger.
func TestTheFixturesPlaceTheUsageYggMetricsCounts(t *testing.T) {
	for _, name := range fixtureNames {
		t.Run(name, func(t *testing.T) {
			f := fixture(t, name)
			v := viewOf(t, NewReader(1), f.Dir)
			m, err := metrics.Collect(f.Dir)
			if err != nil {
				t.Fatal(err)
			}
			got := total(v, nil)
			if len(v.Unplaced) > 0 {
				t.Skipf("%d names are unplaced: their usage is not on a row", len(v.Unplaced))
			}
			if got.Sessions != m.Usage.Sessions || got.InTok != m.Usage.InTok || got.OutTok != m.Usage.OutTok || got.Turns != m.Usage.Turns ||
				got.CostUSD != m.Usage.CostUSD || got.LocalSessions != m.Usage.LocalSessions {
				t.Errorf("the rows add up to %+v; ygg view metrics reads %+v", got, m.Usage)
			}
			t.Logf("%s: %d sessions, %d in tokens", name, got.Sessions, got.InTok)
		})
	}
}
