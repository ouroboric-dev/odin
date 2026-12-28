package runview

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
)

// The rules of spec §3.4 on hand-made runs: a graph, a run.json and the lines of a ledger, each written here.

var t0 = time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

// at is s seconds after t0.
func at(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }

// line is a line of the ledger at second s.
func line(s int, name gungnir.EventName, node string, attempt int) gungnir.Event {
	return gungnir.Event{Time: at(s), Name: name, Node: node, Attempt: attempt}
}

// with is the line e with the result r and the note n.
func with(e gungnir.Event, r, n string) gungnir.Event {
	e.Result, e.Note = r, n
	return e
}

// task is a line of task about the task slug.
func task(s int, name gungnir.EventName, slug string) gungnir.Event {
	return gungnir.Event{Time: at(s), Name: name, Task: slug}
}

func node(id string, kind schema.NodeKind) schema.Node { return schema.Node{ID: id, Kind: kind} }

func loopOf(id string, reviewers ...string) schema.Node {
	n := schema.Node{ID: id, Kind: schema.KindLoop, Attempts: 3}
	for _, r := range reviewers {
		n.Reviewers = append(n.Reviewers, schema.Reviewer{ID: r})
	}
	return n
}

func fanoutOf(id, over string, body string) schema.Node {
	return schema.Node{ID: id, Kind: schema.KindFanout, Over: over, Body: []schema.Node{node(body, schema.KindAgent)}}
}

func foreachOf(id string, body ...schema.Node) schema.Node {
	return schema.Node{ID: id, Kind: schema.KindForeach, Over: "tasks", Body: body}
}

func graphOf(nodes ...schema.Node) *schema.Graph {
	return &schema.Graph{Name: "g", Version: "1.0.0", Schema: 2, Nodes: nodes}
}

// stateOf is a run.json with the status and the position.
func stateOf(status run.Status, position int) *run.State {
	return &run.State{ID: "20261209-100000-abc123", Status: status, Mode: gungnir.ModeStepByStep, Graph: "g", GraphVersion: "1.0.0",
		GraphDir: "/packs/g", Position: position, Attempts: map[string]int{}, Created: t0, Updated: t0}
}

func featureOf(id string, status schema.TaskStatus) schema.FeatureRecord {
	return schema.FeatureRecord{Feature: schema.Feature{ID: id, Title: "Task " + id, Layer: "repos/app"}, Status: status}
}

// made is the view of a hand-made run, held to its contract: the schema and RunView.Check.
func made(t *testing.T, g *schema.Graph, st *run.State, lock string, lines ...gungnir.Event) *schema.RunView {
	t.Helper()
	for i := range lines {
		lines[i].Seq = int64(i + 1)
	}
	v := view(input{state: st, events: lines, ledger: schema.RunViewLedger{Lines: len(lines)}, lock: lock, graph: g,
		pack: schema.RunViewPack{Name: "g", Version: "1.0.0", Dir: "/packs/g", State: "same"}})
	valid(t, v)
	return v
}

// valid fails the test unless the marshalled view passes the schema of ygg.run-view/v1 and RunView.Check.
func valid(t *testing.T, v *schema.RunView) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := schema.Decode[schema.RunView](schema.ContractRunView, b); err != nil {
		t.Fatalf("the view does not hold to %s: %v\n%s", schema.ContractRunView, err, b)
	}
}

// find is the node id of the view, or of the task slug's nodes when slug is not "".
func find(t *testing.T, v *schema.RunView, slug, id string) schema.RunViewNode {
	t.Helper()
	nodes := v.Nodes
	if slug != "" {
		i := slices.IndexFunc(v.Tasks, func(k schema.RunViewTask) bool { return k.Slug == slug })
		if i < 0 {
			t.Fatalf("the view has no task %s", slug)
		}
		nodes = v.Tasks[i].Nodes
	}
	for _, n := range nodes {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("the view has no node %s (task %q)", id, slug)
	return schema.RunViewNode{}
}

func results(runs []schema.RunViewRun) []string {
	out := []string{}
	for _, r := range runs {
		out = append(out, r.Result)
	}
	return out
}

func attempts(runs []schema.RunViewRun) []int {
	out := []int{}
	for _, r := range runs {
		out = append(out, r.Attempt)
	}
	return out
}

func ms(s int) int64 { return int64(s) * 1000 }

func TestTheRunsOfAName(t *testing.T) {
	agents := graphOf(node("a", schema.KindAgent), node("g", schema.KindGate), node("b", schema.KindAgent))
	loops := graphOf(loopOf("l", "r"), node("g", schema.KindGate))
	fanout := graphOf(node("outline", schema.KindAgent), fanoutOf("fan", "outline", "screen"), node("g", schema.KindGate))
	foreach := graphOf(foreachOf("each", node("impl", schema.KindAgent)))
	running, failed := stateOf(run.StatusRunning, 0), stateOf(run.StatusFailed, 0)
	waiting := stateOf(run.StatusStopped, 1)
	waiting.Pending, waiting.PendingGate = "g", gungnir.GateDesign
	gaveUp := stateOf(run.StatusStopped, 0)
	gaveUp.Pending, gaveUp.PendingGate = "l", gungnir.GateEscalation
	items := func(status run.Status, position int) *run.State {
		st := stateOf(status, position)
		st.Attempts = map[string]int{"screen-home": 1, "screen-login": 2}
		return st
	}
	tasks := func(status run.Status, features ...schema.FeatureRecord) *run.State {
		st := stateOf(status, 0)
		st.Features, st.Expanded = features, map[string]bool{"each": true}
		return st
	}
	for _, c := range []struct {
		name     string
		g        *schema.Graph
		st       *run.State
		lock     string
		lines    []gungnir.Event
		node     string
		want     []string
		attempts []int
		notes    []string
	}{
		// A session, or a node Odin runs.
		{name: "a session ends at its node_finished", g: agents, st: running, lock: "held", node: "a",
			lines: []gungnir.Event{line(1, gungnir.EventNodeStarted, "a", 1), with(line(5, gungnir.EventNodeFinished, "a", 1), "wrote it", "")},
			want:  []string{"finished"}, attempts: []int{1}, notes: []string{"wrote it"}},
		{name: "a session ends at its node_failed", g: agents, st: running, lock: "held", node: "a",
			lines: []gungnir.Event{line(1, gungnir.EventNodeStarted, "a", 1), with(line(5, gungnir.EventNodeFailed, "a", 1), "exit 1", "")},
			want:  []string{"failed"}, notes: []string{"exit 1"}},
		{name: "a session's next node_started retries it", g: agents, st: running, lock: "held", node: "a",
			lines: []gungnir.Event{line(1, gungnir.EventNodeStarted, "a", 1), line(3, gungnir.EventNodeStarted, "a", 2), line(5, gungnir.EventNodeFinished, "a", 2)},
			want:  []string{"retried", "finished"}, attempts: []int{1, 2}},
		{name: "a line of another attempt does not end it", g: agents, st: running, lock: "held", node: "a",
			lines: []gungnir.Event{line(1, gungnir.EventNodeStarted, "a", 2), line(5, gungnir.EventNodeFinished, "a", 1)},
			want:  []string{"running"}},
		{name: "run_failed stops a session", g: agents, st: failed, lock: "free", node: "a",
			lines: []gungnir.Event{line(1, gungnir.EventNodeStarted, "a", 1), line(5, gungnir.EventRunFailed, "a", 0)},
			want:  []string{"stopped"}},
		{name: "run_paused stops a session", g: agents, st: stateOf(run.StatusPaused, 0), lock: "free", node: "a",
			lines: []gungnir.Event{line(1, gungnir.EventNodeStarted, "a", 1), line(5, gungnir.EventRunPaused, "a", 1)},
			want:  []string{"stopped"}},
		{name: "run_resumed stops a session", g: agents, st: running, lock: "held", node: "a",
			lines: []gungnir.Event{line(1, gungnir.EventNodeStarted, "a", 1), line(5, gungnir.EventRunResumed, "", 0), line(6, gungnir.EventNodeStarted, "a", 2)},
			want:  []string{"stopped", "running"}},
		{name: "run_started stops a session", g: agents, st: running, lock: "held", node: "a",
			lines: []gungnir.Event{line(1, gungnir.EventNodeStarted, "a", 1), line(5, gungnir.EventRunStarted, "", 0)},
			want:  []string{"stopped"}},
		{name: "a session with no end runs while the run counts on", g: agents, st: running, lock: "held", node: "a",
			lines: []gungnir.Event{line(1, gungnir.EventNodeStarted, "a", 1)},
			want:  []string{"running"}},
		{name: "a session with no end is interrupted when the run does not count on", g: agents, st: running, lock: "free", node: "a",
			lines: []gungnir.Event{line(1, gungnir.EventNodeStarted, "a", 1)},
			want:  []string{"interrupted"}},
		{name: "docs_published ends a publish node's run", g: agents, st: running, lock: "held", node: "a",
			lines: []gungnir.Event{line(1, gungnir.EventNodeStarted, "a", 1), with(line(5, gungnir.EventDocsPublished, "a", 1), "", "2 file(s) under docs")},
			want:  []string{"finished"}, notes: []string{""}},
		{name: "tasks_ready ends a tasks node's run", g: agents, st: running, lock: "held", node: "a",
			lines: []gungnir.Event{line(1, gungnir.EventNodeStarted, "a", 1), with(line(5, gungnir.EventTasksReady, "a", 1), "4 task(s) are ready", "")},
			want:  []string{"finished"}, notes: []string{"4 task(s) are ready"}},
		// A node skipped for its when.
		{name: "a node skipped for its when", g: agents, st: running, lock: "held", node: "a",
			lines: []gungnir.Event{with(line(1, gungnir.EventNodeFinished, "a", 0), "skipped: no UI realm", "")},
			want:  []string{"skipped"}, attempts: []int{0}, notes: []string{"skipped: no UI realm"}},
		// A gate, or a loop that gave up and waits.
		{name: "a gate approved", g: agents, st: running, lock: "held", node: "g",
			lines: []gungnir.Event{line(1, gungnir.EventGatePending, "g", 1), with(line(5, gungnir.EventGateApproved, "g", 0), "", "fine")},
			want:  []string{"approved"}, attempts: []int{1}, notes: []string{"fine"}},
		{name: "a gate rejected", g: agents, st: running, lock: "held", node: "g",
			lines: []gungnir.Event{line(1, gungnir.EventGatePending, "g", 1), with(line(5, gungnir.EventGateRejected, "g", 0), "", "name the users")},
			want:  []string{"rejected"}, notes: []string{"name the users"}},
		{name: "a gate waits", g: agents, st: waiting, lock: "free", node: "g",
			lines: []gungnir.Event{line(1, gungnir.EventGatePending, "g", 1)},
			want:  []string{"waiting"}},
		{name: "a gate auto-passed", g: agents, st: running, lock: "held", node: "g",
			lines: []gungnir.Event{line(1, gungnir.EventGateAutoPassed, "g", 1)},
			want:  []string{"passed"}},
		{name: "a loop that gave up waits", g: loops, st: gaveUp, lock: "free", node: "l",
			lines: []gungnir.Event{line(1, gungnir.EventLoopAttempt, "l", 1), with(line(4, gungnir.EventEscalation, "l", 1), "stopped", "limit: no attempt left"),
				line(5, gungnir.EventGatePending, "l", 1)},
			want: []string{"gave-up", "waiting"}},
		{name: "a retry ends a wait between two parts", g: loops, st: running, lock: "held", node: "l",
			lines: []gungnir.Event{partWait(1, "l"), line(5, gungnir.EventRunResumed, "", 0), partWait(9, "l"), line(12, gungnir.EventGateApproved, "l", 0)},
			want:  []string{"stopped", "approved"}, attempts: []int{0, 0}},
		// A loop.
		{name: "a loop passes, and its first attempt was sent back", g: loops, st: running, lock: "held", node: "l",
			lines: []gungnir.Event{with(line(1, gungnir.EventLoopAttempt, "l", 1), "attempt 1 of 3 starts with 0 finding(s) open", ""),
				line(2, gungnir.EventNodeStarted, "l", 1), line(3, gungnir.EventNodeFinished, "l", 1),
				with(line(4, gungnir.EventLoopAttempt, "l", 2), "attempt 2 of 3 starts with 1 finding(s) open", ""),
				line(5, gungnir.EventNodeStarted, "l", 2), line(6, gungnir.EventNodeFinished, "l", 2),
				with(line(7, gungnir.EventLoopAttempt, "l", 2), "passed", "")},
			want: []string{"sent-back", "passed"}, attempts: []int{1, 2}},
		{name: "a loop gives up", g: loops, st: running, lock: "held", node: "l",
			lines: []gungnir.Event{line(1, gungnir.EventLoopAttempt, "l", 1), with(line(4, gungnir.EventEscalation, "l", 1), "blocked", "limit")},
			want:  []string{"gave-up"}},
		{name: "a stop line stops a loop", g: loops, st: stateOf(run.StatusPaused, 0), lock: "free", node: "l",
			lines: []gungnir.Event{line(1, gungnir.EventLoopAttempt, "l", 1), line(2, gungnir.EventNodeStarted, "l", 1), line(4, gungnir.EventRunPaused, "l", 1)},
			want:  []string{"stopped"}},
		{name: "a loop with no end runs", g: loops, st: running, lock: "held", node: "l",
			lines: []gungnir.Event{line(1, gungnir.EventLoopAttempt, "l", 1)},
			want:  []string{"running"}},
		// A fanout.
		{name: "a fanout starts at the first line of it or its items, and finishes", g: fanout, st: items(run.StatusRunning, 2), lock: "held", node: "fan",
			lines: []gungnir.Event{line(1, gungnir.EventNodeStarted, "outline", 1), line(2, gungnir.EventNodeFinished, "outline", 1),
				line(3, gungnir.EventCheckResult, "fan", 0), line(4, gungnir.EventNodeStarted, "screen-home", 1), line(6, gungnir.EventNodeFinished, "screen-home", 1),
				with(line(8, gungnir.EventNodeFinished, "fan", 1), "joined 1 screen(s)", "")},
			want: []string{"finished"}, attempts: []int{1}, notes: []string{"joined 1 screen(s)"}},
		{name: "a fanout runs again after its end", g: fanout, st: items(run.StatusRunning, 1), lock: "held", node: "fan",
			lines: []gungnir.Event{line(4, gungnir.EventNodeStarted, "screen-home", 1), line(6, gungnir.EventNodeFinished, "screen-home", 1),
				line(8, gungnir.EventNodeFinished, "fan", 1), line(9, gungnir.EventNodeStarted, "screen-login", 2)},
			want: []string{"finished", "running"}},
		{name: "a run_failed that names a fanout fails it", g: fanout, st: items(run.StatusFailed, 1), lock: "free", node: "fan",
			lines: []gungnir.Event{line(4, gungnir.EventNodeStarted, "screen-home", 1), line(6, gungnir.EventNodeFinished, "screen-home", 1),
				with(line(7, gungnir.EventRunFailed, "fan", 0), "node fan: no screen", "")},
			want: []string{"failed"}, notes: []string{"node fan: no screen"}},
		{name: "a stop line stops a fanout", g: fanout, st: items(run.StatusPaused, 1), lock: "free", node: "fan",
			lines: []gungnir.Event{line(4, gungnir.EventNodeStarted, "screen-home", 1), line(6, gungnir.EventRunPaused, "screen-home", 1)},
			want:  []string{"stopped"}},
		{name: "a fanout with no end runs", g: fanout, st: items(run.StatusRunning, 1), lock: "held", node: "fan",
			lines: []gungnir.Event{line(4, gungnir.EventNodeStarted, "screen-home", 1)},
			want:  []string{"running"}},
		// A foreach.
		{name: "a foreach finishes when no task is to do or doing", g: foreach,
			st: tasks(run.StatusRunning, featureOf("T1", schema.TaskDone), featureOf("T2", schema.TaskBlocked)), lock: "held", node: "each",
			lines: []gungnir.Event{task(1, gungnir.EventTaskStarted, "t1"), task(3, gungnir.EventTaskDone, "t1"), task(4, gungnir.EventTaskStarted, "t2"),
				task(6, gungnir.EventTaskBlocked, "t2"), line(7, gungnir.EventSandboxDown, "", 0)},
			want: []string{"finished"}},
		{name: "a foreach with a task doing runs", g: foreach,
			st: tasks(run.StatusRunning, featureOf("T1", schema.TaskDone), featureOf("T2", schema.TaskDoing)), lock: "held", node: "each",
			lines: []gungnir.Event{task(1, gungnir.EventTaskStarted, "t1"), task(3, gungnir.EventTaskDone, "t1"), task(4, gungnir.EventTaskStarted, "t2")},
			want:  []string{"running"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := made(t, c.g, c.st, c.lock, c.lines...)
			n := find(t, v, "", c.node)
			if got := results(n.Runs); !slices.Equal(got, c.want) {
				t.Errorf("the runs of %s end %v; want %v", c.node, got, c.want)
			}
			if c.attempts != nil && !slices.Equal(attempts(n.Runs), c.attempts) {
				t.Errorf("the runs of %s have the attempts %v; want %v", c.node, attempts(n.Runs), c.attempts)
			}
			for i, want := range c.notes {
				if i < len(n.Runs) && n.Runs[i].Note != want {
					t.Errorf("run %d of %s has the note %q; want %q", i, c.node, n.Runs[i].Note, want)
				}
			}
		})
	}

	t.Run("a fanout's run starts at its first line", func(t *testing.T) {
		v := made(t, fanout, items(run.StatusRunning, 2), "held", line(3, gungnir.EventCheckResult, "fan", 0), line(4, gungnir.EventNodeStarted, "screen-home", 1),
			line(8, gungnir.EventNodeFinished, "screen-home", 1), line(9, gungnir.EventNodeFinished, "fan", 1))
		if r := find(t, v, "", "fan").Runs[0]; !r.Start.Equal(at(3)) || r.Time.MS != ms(6) {
			t.Errorf("the fanout's run = %+v; want a start at %s and 6 s", r, at(3))
		}
	})
	t.Run("a foreach's run is from its first task_started to its last end", func(t *testing.T) {
		v := made(t, foreach, tasks(run.StatusRunning, featureOf("T1", schema.TaskDone), featureOf("T2", schema.TaskBlocked)), "held",
			task(1, gungnir.EventTaskStarted, "t1"), task(3, gungnir.EventTaskDone, "t1"), task(4, gungnir.EventTaskStarted, "t2"),
			task(6, gungnir.EventTaskBlocked, "t2"), line(9, gungnir.EventSandboxDown, "", 0))
		if r := find(t, v, "", "each").Runs[0]; !r.Start.Equal(at(1)) || r.Time.MS != ms(5) || r.Time.Since != nil {
			t.Errorf("the foreach's run = %+v; want a start at %s and 5 s", r, at(1))
		}
	})
	t.Run("an interrupted run ends at the run's last line", func(t *testing.T) {
		v := made(t, agents, running, "free", line(1, gungnir.EventNodeStarted, "a", 1), line(9, gungnir.EventSandboxDown, "", 0))
		if r := find(t, v, "", "a").Runs[0]; r.Time.MS != ms(8) || r.Time.Since != nil {
			t.Errorf("the interrupted run = %+v; want 8 s and no since", r)
		}
	})
	t.Run("a note is cleaned and cut at 2,000 bytes", func(t *testing.T) {
		long := ""
		for len(long) < 3000 {
			long += "é\x1b[1m"
		}
		v := made(t, agents, running, "held", line(1, gungnir.EventNodeStarted, "a", 1), with(line(5, gungnir.EventNodeFinished, "a", 1), long, ""))
		got := find(t, v, "", "a").Runs[0].Note
		want := metrics.Clean(long)
		if len(got) > 2000 || len(got) < 1990 || got != want[:len(got)] {
			t.Errorf("the note has %d bytes and is not the start of the cleaned note", len(got))
		}
	})
}

func TestTheStateOfANode(t *testing.T) {
	// The walk is a, g, l, b: the position indexes it.
	g := graphOf(node("a", schema.KindAgent), node("g", schema.KindGate), loopOf("l", "r"), node("b", schema.KindAgent))
	loopAt := func(attempt int) map[string]*run.LoopRecord {
		return map[string]*run.LoopRecord{"l": {State: jormungandr.State{Attempt: attempt, Limit: 3, Phase: jormungandr.PhaseLadder}}}
	}
	for _, c := range []struct {
		name  string
		st    func() *run.State
		lock  string
		lines []gungnir.Event
		node  string
		want  string
	}{
		{name: "rule 1: the run waits at the node", node: "g", want: "waiting", lock: "free",
			st: func() *run.State {
				st := stateOf(run.StatusStopped, 1)
				st.Pending, st.PendingGate = "g", gungnir.GateDesign
				return st
			},
			lines: []gungnir.Event{line(1, gungnir.EventGatePending, "g", 1)}},
		{name: "rule 2: the run is paused at the node", node: "a", want: "paused", lock: "free",
			st: func() *run.State {
				st := stateOf(run.StatusPaused, 0)
				st.Paused = &run.Pause{Node: "a", Reason: "quota", Since: at(2)}
				return st
			},
			lines: []gungnir.Event{line(1, gungnir.EventNodeStarted, "a", 1), line(2, gungnir.EventRunPaused, "a", 1)}},
		{name: "rule 3: the node's last run runs", node: "a", want: "running", lock: "held",
			st: func() *run.State { return stateOf(run.StatusRunning, 0) }, lines: []gungnir.Event{line(1, gungnir.EventNodeStarted, "a", 1)}},
		{name: "rule 3: the node's last run was interrupted", node: "a", want: "interrupted", lock: "free",
			st: func() *run.State { return stateOf(run.StatusRunning, 0) }, lines: []gungnir.Event{line(1, gungnir.EventNodeStarted, "a", 1)}},
		{name: "rule 4: the range holds the position of a failed run", node: "a", want: "failed", lock: "free",
			st:    func() *run.State { return stateOf(run.StatusFailed, 0) },
			lines: []gungnir.Event{line(1, gungnir.EventNodeStarted, "a", 1), line(2, gungnir.EventNodeFailed, "a", 1), line(3, gungnir.EventRunFailed, "a", 0)}},
		{name: "rule 4: a reviewer that ran in the loop's attempt under way", node: "l-r", want: "done", lock: "held",
			st: func() *run.State {
				st := stateOf(run.StatusRunning, 2)
				st.Loops = loopAt(1)
				return st
			},
			lines: []gungnir.Event{line(1, gungnir.EventLoopAttempt, "l", 1), line(2, gungnir.EventNodeStarted, "l", 1), line(3, gungnir.EventNodeFinished, "l", 1),
				line(4, gungnir.EventNodeStarted, "l-r", 1), line(5, gungnir.EventNodeFinished, "l-r", 1)}},
		{name: "rule 4: a reviewer that ran in an earlier attempt", node: "l-r", want: "todo", lock: "held",
			st: func() *run.State {
				st := stateOf(run.StatusRunning, 2)
				st.Loops = loopAt(2)
				return st
			},
			lines: []gungnir.Event{line(1, gungnir.EventLoopAttempt, "l", 1), line(4, gungnir.EventNodeStarted, "l-r", 1), line(5, gungnir.EventNodeFinished, "l-r", 1),
				line(6, gungnir.EventLoopAttempt, "l", 2), line(7, gungnir.EventNodeStarted, "l", 2), line(8, gungnir.EventNodeFinished, "l", 2)}},
		{name: "rule 4: else todo", node: "a", want: "todo", lock: "held",
			st: func() *run.State { return stateOf(run.StatusRunning, 0) }, lines: []gungnir.Event{line(1, gungnir.EventRunStarted, "", 0)}},
		{name: "rule 5: a node before the position that finished", node: "a", want: "done", lock: "held",
			st:    func() *run.State { return stateOf(run.StatusRunning, 3) },
			lines: []gungnir.Event{line(1, gungnir.EventNodeStarted, "a", 1), line(2, gungnir.EventNodeFinished, "a", 1)}},
		{name: "rule 5: a node skipped for its when", node: "a", want: "skipped", lock: "held",
			st:    func() *run.State { return stateOf(run.StatusRunning, 3) },
			lines: []gungnir.Event{with(line(1, gungnir.EventNodeFinished, "a", 0), "skipped: no UI realm", "")}},
		{name: "rule 5: a node whose last run failed", node: "a", want: "failed", lock: "held",
			st:    func() *run.State { return stateOf(run.StatusRunning, 3) },
			lines: []gungnir.Event{line(1, gungnir.EventNodeStarted, "a", 1), line(2, gungnir.EventNodeFailed, "a", 1)}},
		{name: "rule 5: a loop that gave up", node: "l", want: "failed", lock: "held",
			st:    func() *run.State { return stateOf(run.StatusRunning, 3) },
			lines: []gungnir.Event{line(1, gungnir.EventLoopAttempt, "l", 1), line(2, gungnir.EventEscalation, "l", 1)}},
		{name: "rule 5: a node with no run", node: "a", want: "skipped", lock: "held",
			st: func() *run.State { return stateOf(run.StatusRunning, 3) }, lines: []gungnir.Event{line(1, gungnir.EventRunStarted, "", 0)}},
		{name: "rule 5: the run is done", node: "b", want: "done", lock: "free",
			st:    func() *run.State { return stateOf(run.StatusDone, 4) },
			lines: []gungnir.Event{line(1, gungnir.EventNodeStarted, "b", 1), line(2, gungnir.EventNodeFinished, "b", 1), line(3, gungnir.EventRunFinished, "", 0)}},
		{name: "rule 6: a node after the position is to do, and keeps its runs", node: "b", want: "todo", lock: "held",
			st:    func() *run.State { return stateOf(run.StatusRunning, 0) },
			lines: []gungnir.Event{line(1, gungnir.EventNodeStarted, "b", 1), line(2, gungnir.EventNodeFinished, "b", 1), line(3, gungnir.EventNodeStarted, "a", 2)}},
		{name: "a frame: a loop whose reviewer runs", node: "l", want: "running", lock: "held",
			st: func() *run.State {
				st := stateOf(run.StatusRunning, 2)
				st.Loops = loopAt(1)
				return st
			},
			lines: []gungnir.Event{line(1, gungnir.EventLoopAttempt, "l", 1), line(2, gungnir.EventNodeStarted, "l", 1), line(3, gungnir.EventNodeFinished, "l", 1),
				line(4, gungnir.EventNodeStarted, "l-r", 1)}},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := made(t, g, c.st(), c.lock, c.lines...)
			n := find(t, v, "", c.node)
			if n.State != c.want {
				t.Errorf("%s is %s; want %s", c.node, n.State, c.want)
			}
			if c.want == "todo" && c.node == "b" && len(n.Runs) != 1 {
				t.Errorf("b has %d runs; want its earlier run kept", len(n.Runs))
			}
		})
	}

	t.Run("a frame: a fanout with an item waiting and one running", func(t *testing.T) {
		fg := graphOf(node("outline", schema.KindAgent), fanoutOf("fan", "outline", "screen"))
		st := stateOf(run.StatusRunning, 1)
		st.Attempts = map[string]int{"screen-home": 1, "screen-login": 1, "screen-viewer": 2}
		st.Fanouts = map[string]*run.FanoutRecord{"fan": {Blocked: "home", Done: map[string]bool{"viewer": true}}}
		v := made(t, fg, st, "held", line(1, gungnir.EventNodeStarted, "screen-login", 1),
			line(2, gungnir.EventNodeStarted, "screen-viewer", 2), line(3, gungnir.EventNodeFinished, "screen-viewer", 2))
		fan := find(t, v, "", "fan")
		if fan.State != "waiting" || find(t, v, "", "screen").State != "waiting" {
			t.Errorf("the fanout is %s and its body node %s; want both waiting, as the item home", fan.State, find(t, v, "", "screen").State)
		}
		got := map[string]string{}
		for _, it := range fan.Items {
			got[it.ID] = fmt.Sprintf("%s/%d", it.State, it.Attempt)
		}
		want := map[string]string{"home": "waiting/1", "login": "running/1", "viewer": "done/2"}
		if len(got) != len(want) || got["home"] != want["home"] || got["login"] != want["login"] || got["viewer"] != want["viewer"] {
			t.Errorf("the items are %v; want %v", got, want)
		}
	})
	t.Run("a frame: a foreach with a copy that failed", func(t *testing.T) {
		fg := graphOf(foreachOf("each", node("impl", schema.KindAgent), node("gate", schema.KindGate)))
		st := stateOf(run.StatusFailed, 0)
		st.Features, st.Expanded = []schema.FeatureRecord{featureOf("T1", schema.TaskDoing), featureOf("T2", schema.TaskTodo)}, map[string]bool{"each": true}
		v := made(t, fg, st, "free", task(1, gungnir.EventTaskStarted, "t1"), line(2, gungnir.EventNodeStarted, "t1-impl", 1),
			line(3, gungnir.EventNodeFailed, "t1-impl", 1), line(4, gungnir.EventRunFailed, "t1-impl", 0))
		if s := find(t, v, "t1", "impl").State; s != "failed" {
			t.Errorf("t1's impl is %s; want failed", s)
		}
		if s := find(t, v, "t2", "impl").State; s != "todo" {
			t.Errorf("t2's impl is %s; want todo", s)
		}
		if s := find(t, v, "", "each").State; s != "failed" {
			t.Errorf("the foreach is %s; want failed, as the copy inside it", s)
		}
		if v.Tasks[0].Step != "impl" || v.Tasks[1].Step != "" {
			t.Errorf("the tasks' steps are %q and %q; want impl and none", v.Tasks[0].Step, v.Tasks[1].Step)
		}
	})
	t.Run("a stopped run with no gate_pending line still says where it waits", func(t *testing.T) {
		st := stateOf(run.StatusStopped, 1)
		st.Pending, st.PendingGate = "g", gungnir.GateDesign
		v := made(t, g, st, "free", line(1, gungnir.EventNodeStarted, "a", 1), line(2, gungnir.EventNodeFinished, "a", 1))
		if v.Waiting == nil || v.Waiting.Node != "g" || !v.Waiting.Since.IsZero() || v.Waiting.File != "" || v.Waiting.Error == "" {
			t.Errorf("waiting = %+v; want g, with the zero time, no file and an error", v.Waiting)
		}
	})
}

func TestTheTimes(t *testing.T) {
	g := graphOf(node("a", schema.KindAgent), node("g", schema.KindGate), node("b", schema.KindAgent))
	noSince := func(t *testing.T, what string, tm schema.RunViewTime, want int64) {
		t.Helper()
		if tm.MS != want || tm.Since != nil {
			t.Errorf("%s = %d ms, since %v; want %d ms and no since", what, tm.MS, tm.Since, want)
		}
	}
	since := func(t *testing.T, what string, tm schema.RunViewTime, want int64, from time.Time) {
		t.Helper()
		if tm.MS != want || tm.Since == nil || !tm.Since.Equal(from) {
			t.Errorf("%s = %d ms, since %v; want %d ms since %s", what, tm.MS, tm.Since, want, from)
		}
	}

	t.Run("a node, a gate and the run, while the run runs", func(t *testing.T) {
		lines := []gungnir.Event{line(0, gungnir.EventRunStarted, "", 0), line(10, gungnir.EventNodeStarted, "a", 1), line(20, gungnir.EventNodeFinished, "a", 1),
			line(25, gungnir.EventGatePending, "g", 1), line(40, gungnir.EventGateApproved, "g", 0), line(45, gungnir.EventNodeStarted, "b", 1),
			line(50, gungnir.EventCheckResult, "b", 1)}
		v := made(t, g, stateOf(run.StatusRunning, 2), "held", lines...)
		a, gate, b := find(t, v, "", "a"), find(t, v, "", "g"), find(t, v, "", "b")
		noSince(t, "a's time", a.Time, ms(10))
		if a.First == nil || !a.First.Equal(at(10)) || a.Last == nil || !a.Last.Equal(at(20)) {
			t.Errorf("a's first and last = %v, %v; want %s and %s", a.First, a.Last, at(10), at(20))
		}
		noSince(t, "the gate's time, its wait", gate.Time, ms(15))
		since(t, "b's time", b.Time, ms(5), at(50))
		if b.First == nil || !b.First.Equal(at(45)) || b.Last != nil {
			t.Errorf("b's first and last = %v, %v; want %s and none", b.First, b.Last, at(45))
		}
		since(t, "the run's time", v.Run.Time, ms(50), at(50))
		noSince(t, "the time waiting for a person", v.Run.WaitingForPerson, ms(15))
		noSince(t, "the time stopped", v.Run.StoppedTime, 0)
		clock := metrics.Clock(lines)
		if v.Run.Time.MS != time.Duration(clock.Elapsed).Milliseconds() || v.Run.WaitingForPerson.MS != time.Duration(clock.ApprovalWait).Milliseconds() {
			t.Errorf("the run's times %+v differ from metrics.Clock's %+v", v.Run, clock)
		}
		if v.Run.Started == nil || !v.Run.Started.Equal(at(0)) || v.Run.LastEvent == nil || !v.Run.LastEvent.Equal(at(50)) {
			t.Errorf("started and last_event = %v, %v; want %s and %s", v.Run.Started, v.Run.LastEvent, at(0), at(50))
		}
	})
	t.Run("a loop is the sum of its attempts", func(t *testing.T) {
		lg := graphOf(loopOf("l"))
		v := made(t, lg, stateOf(run.StatusRunning, 1), "held", line(0, gungnir.EventLoopAttempt, "l", 1), line(10, gungnir.EventLoopAttempt, "l", 2),
			with(line(25, gungnir.EventLoopAttempt, "l", 2), "passed", ""), line(30, gungnir.EventSandboxDown, "", 0))
		l := find(t, v, "", "l")
		noSince(t, "the loop's time", l.Time, ms(25))
		noSince(t, "attempt 1", l.Runs[0].Time, ms(10))
		noSince(t, "attempt 2", l.Runs[1].Time, ms(15))
	})
	t.Run("a task, done and doing", func(t *testing.T) {
		fg := graphOf(foreachOf("each", node("impl", schema.KindAgent)))
		st := stateOf(run.StatusRunning, 1)
		st.Features, st.Expanded = []schema.FeatureRecord{featureOf("T1", schema.TaskDone), featureOf("T2", schema.TaskDoing), featureOf("T3", schema.TaskTodo)},
			map[string]bool{"each": true}
		v := made(t, fg, st, "held", task(0, gungnir.EventTaskStarted, "t1"), task(30, gungnir.EventTaskDone, "t1"), task(31, gungnir.EventTaskStarted, "t2"),
			line(40, gungnir.EventNodeStarted, "t2-impl", 1))
		noSince(t, "the done task's time", v.Tasks[0].Time, ms(30))
		since(t, "the doing task's time", v.Tasks[1].Time, ms(9), at(40))
		noSince(t, "the task to do", v.Tasks[2].Time, 0)
	})
	t.Run("a run stopped at a gate waits on", func(t *testing.T) {
		st := stateOf(run.StatusStopped, 1)
		st.Pending, st.PendingGate = "g", gungnir.GateDesign
		v := made(t, g, st, "free", line(0, gungnir.EventRunStarted, "", 0), line(1, gungnir.EventNodeStarted, "a", 1), line(5, gungnir.EventNodeFinished, "a", 1),
			line(6, gungnir.EventGatePending, "g", 1), line(9, gungnir.EventSandboxDown, "", 0))
		since(t, "the time waiting for a person", v.Run.WaitingForPerson, ms(3), at(9))
		since(t, "the gate's time", find(t, v, "", "g").Time, ms(3), at(9))
		since(t, "the run's time", v.Run.Time, ms(9), at(9))
		if v.Waiting == nil || !v.Waiting.Since.Equal(at(6)) {
			t.Errorf("waiting = %+v; want a wait since %s", v.Waiting, at(6))
		}
		if v.Waiting != nil && v.Waiting.Seen != "" {
			t.Errorf("a stop with no record has the code %q", v.Waiting.Seen)
		}
		st.Stop = &run.StopRecord{Code: "0123abcd", At: at(6)}
		v = made(t, g, st, "free", line(0, gungnir.EventRunStarted, "", 0), line(6, gungnir.EventGatePending, "g", 1))
		if v.Waiting == nil || v.Waiting.Seen != "0123abcd" {
			t.Errorf("waiting = %+v; want the code of the stop", v.Waiting)
		}
	})
	t.Run("a paused run stops on", func(t *testing.T) {
		st := stateOf(run.StatusPaused, 0)
		st.Paused = &run.Pause{Node: "a", Reason: "quota", Since: at(4)}
		v := made(t, g, st, "free", line(0, gungnir.EventRunStarted, "", 0), line(1, gungnir.EventNodeStarted, "a", 1), line(4, gungnir.EventRunPaused, "a", 1),
			line(6, gungnir.EventSandboxDown, "", 0))
		since(t, "the time stopped", v.Run.StoppedTime, ms(2), at(6))
		noSince(t, "a's stopped run", find(t, v, "", "a").Runs[0].Time, ms(3))
	})
	t.Run("a failed run's times have no since", func(t *testing.T) {
		fg := graphOf(foreachOf("each", node("impl", schema.KindAgent)))
		st := stateOf(run.StatusFailed, 0)
		st.Features, st.Expanded = []schema.FeatureRecord{featureOf("T1", schema.TaskDoing)}, map[string]bool{"each": true}
		v := made(t, fg, st, "free", line(0, gungnir.EventRunStarted, "", 0), task(1, gungnir.EventTaskStarted, "t1"), line(2, gungnir.EventNodeStarted, "t1-impl", 1),
			line(4, gungnir.EventRunFailed, "t1-impl", 0), line(7, gungnir.EventSandboxDown, "", 0))
		noSince(t, "the run's time", v.Run.Time, ms(7))
		noSince(t, "the doing task's time", v.Tasks[0].Time, ms(6))
		noSince(t, "the foreach's time", find(t, v, "", "each").Time, ms(6))
		noSince(t, "the copy's time", find(t, v, "t1", "impl").Time, ms(2))
	})
	t.Run("a run with no line", func(t *testing.T) {
		v := made(t, g, stateOf(run.StatusRunning, 0), "held")
		for what, tm := range map[string]schema.RunViewTime{"time": v.Run.Time, "waiting": v.Run.WaitingForPerson, "stopped": v.Run.StoppedTime} {
			noSince(t, what, tm, 0)
		}
		if v.Run.Started != nil || v.Run.LastEvent != nil {
			t.Errorf("started and last_event = %v, %v; want neither", v.Run.Started, v.Run.LastEvent)
		}
		for _, n := range v.Nodes {
			noSince(t, n.ID, n.Time, 0)
		}
	})
}

func TestWhatRunsNowAndWhatHasNoPlace(t *testing.T) {
	g := graphOf(node("a", schema.KindAgent), loopOf("l", "r"), node("b", schema.KindAgent))
	st := stateOf(run.StatusRunning, 1)
	st.Loops = map[string]*run.LoopRecord{"l": {State: jormungandr.State{Attempt: 2, Limit: 3, Phase: jormungandr.PhaseLadder}}}
	started := line(6, gungnir.EventNodeStarted, "l-r", 2)
	started.Role = "reviewer"
	v := made(t, g, st, "held", line(0, gungnir.EventRunStarted, "", 0), line(1, gungnir.EventNodeStarted, "ghost", 1), line(2, gungnir.EventNodeFinished, "ghost", 1),
		line(3, gungnir.EventLoopAttempt, "l", 1), line(4, gungnir.EventLoopAttempt, "l", 2), line(5, gungnir.EventNodeFinished, "l", 2), started)
	want := schema.RunViewSession{Name: "l-r", Box: "l-r", Role: "reviewer", Attempt: 2, Since: at(6),
		Loop: &schema.RunViewSessionLoop{Attempt: 2, Limit: 3, Since: at(4)}}
	if len(v.Sessions) != 1 || v.Sessions[0].Name != want.Name || v.Sessions[0].Box != want.Box || v.Sessions[0].Role != want.Role ||
		v.Sessions[0].Attempt != want.Attempt || !v.Sessions[0].Since.Equal(want.Since) || v.Sessions[0].Loop == nil || *v.Sessions[0].Loop != *want.Loop {
		t.Errorf("sessions = %+v; want %+v", v.Sessions, want)
	}
	if len(v.Unplaced) != 1 || v.Unplaced[0].Name != "ghost" || v.Unplaced[0].Count != 2 || len(v.Unplaced[0].Lines) != 2 ||
		v.Unplaced[0].Lines[0] != (schema.RunViewLine{Seq: 2, Event: "node_started", Time: at(1)}) {
		t.Errorf("unplaced = %+v; want ghost with its two lines", v.Unplaced)
	}
	if l := find(t, v, "", "l"); l.Loop == nil || *l.Loop != (schema.RunViewLoop{Attempt: 2, Limit: 3, Phase: "ladder", Open: 0}) {
		t.Errorf("the loop's figures = %+v; want attempt 2 of 3, ladder", l.Loop)
	}
}

// The shells of a fanout's outline, in the engine's order: the node of the outline draws each shell inside its own
// session, before the fanout runs (engine verifyOutline, measureOutlineShells), and logs a check_result named
// <outline>--shell-<name>. Those lines feed the fanout's shells, and begin no run of the fanout: its run begins at the
// first line of the fanout itself or of its items.
func TestTheShellsOfAFanout(t *testing.T) {
	g := graphOf(node("outline", schema.KindAgent), fanoutOf("fan", "outline", "screen"))
	st := stateOf(run.StatusRunning, 1)
	st.Attempts = map[string]int{"outline": 1, "screen-home": 1}
	v := made(t, g, st, "held", line(1, gungnir.EventNodeStarted, "outline", 1),
		with(line(2, gungnir.EventCheckResult, "outline--shell-signed-in", 1), "draw: the drawing failed, and is drawn once more", ""),
		with(line(3, gungnir.EventCheckResult, "outline--shell-signed-in", 1), "draw: kept 3 pictures, \x1b[1m0 faults", ""),
		with(line(4, gungnir.EventCheckResult, "outline--shell-guest", 1), "draw: kept 2 pictures, 1 faults", ""),
		line(5, gungnir.EventNodeFinished, "outline", 1),
		line(7, gungnir.EventNodeStarted, "screen-home", 1), line(8, gungnir.EventNodeFinished, "screen-home", 1))
	fan := find(t, v, "", "fan")
	want := []schema.RunViewShell{{Name: "guest", Note: "draw: kept 2 pictures, 1 faults"}, {Name: "signed-in", Note: "draw: kept 3 pictures, [1m0 faults"}}
	if !slices.Equal(fan.Shells, want) {
		t.Errorf("the shells = %+v; want %+v, each with the cleaned result of its last check", fan.Shells, want)
	}
	if len(v.Unplaced) != 0 {
		t.Errorf("unplaced = %+v; want the shells placed", v.Unplaced)
	}
	if len(fan.Runs) != 1 || !fan.Runs[0].Start.Equal(at(7)) || fan.First == nil || !fan.First.Equal(at(7)) {
		t.Errorf("the fanout's runs = %+v; want one, from its first item's line at %s, not from the outline's shells", fan.Runs, at(7))
	}
}

// A shell's line, which the outline's node writes before the fanout runs, opens no run of the fanout: while ui-recipes
// runs after the outline, the fanout is to do, and a hard stop at ui-recipes gives a view that holds to its contract.
func TestAShellLineOpensNoRunOfTheFanout(t *testing.T) {
	g := graphOf(node("outline", schema.KindAgent), node("ui-recipes", schema.KindAgent), fanoutOf("fan", "outline", "screen"), node("g", schema.KindGate))
	lines := func() []gungnir.Event {
		return []gungnir.Event{line(0, gungnir.EventRunStarted, "", 0), line(1, gungnir.EventNodeStarted, "outline", 1),
			with(line(2, gungnir.EventCheckResult, "outline--shell-nav", 1), "draw: kept 2 pictures, 0 faults", ""),
			line(3, gungnir.EventNodeFinished, "outline", 1), line(4, gungnir.EventNodeStarted, "ui-recipes", 1)}
	}
	t.Run("while ui-recipes runs", func(t *testing.T) {
		st := stateOf(run.StatusRunning, 1)
		st.Attempts = map[string]int{"outline": 1, "ui-recipes": 1}
		v := made(t, g, st, "held", lines()...)
		fan := find(t, v, "", "fan")
		if fan.State != "todo" || len(fan.Runs) != 0 || fan.First != nil || fan.Time.MS != 0 || fan.Time.Since != nil {
			t.Errorf("the fanout is %s with the runs %+v, first %v, time %+v; want todo with no run and no time", fan.State, fan.Runs, fan.First, fan.Time)
		}
		if len(fan.Shells) != 1 || fan.Shells[0].Name != "nav" {
			t.Errorf("the shells = %+v; want nav", fan.Shells)
		}
	})
	t.Run("a hard stop at ui-recipes", func(t *testing.T) {
		st := stateOf(run.StatusStopped, 1)
		st.Attempts = map[string]int{"outline": 1, "ui-recipes": 1}
		st.Pending, st.PendingGate = "ui-recipes", gungnir.GateBudgetCap
		v := made(t, g, st, "free", append(lines(), line(9, gungnir.EventGatePending, "ui-recipes", 1))...)
		if fan := find(t, v, "", "fan"); fan.State != "todo" || len(fan.Runs) != 0 {
			t.Errorf("the fanout is %s with the runs %+v; want todo with no run", fan.State, fan.Runs)
		}
		if r := find(t, v, "", "ui-recipes"); r.State != "waiting" {
			t.Errorf("ui-recipes is %s; want waiting", r.State)
		}
	})
}

// A reviewer ran in its loop's attempt under way when it finished a session that started after that attempt's start:
// its session attempts count its own sessions, retries and repairs included, not the loop's attempts, and the ladder
// stops at the first rung that fails.
func TestAReviewerRanInTheLoopsAttemptUnderWay(t *testing.T) {
	g := graphOf(node("a", schema.KindAgent), loopOf("l", "r1", "r2"), node("b", schema.KindAgent))
	st := func(attempt int) *run.State {
		s := stateOf(run.StatusRunning, 1)
		s.Loops = map[string]*run.LoopRecord{"l": {State: jormungandr.State{Attempt: attempt, Limit: 3, Phase: jormungandr.PhaseLadder}}}
		return s
	}
	t.Run("r1 fails attempt 1, so r2 is first asked in attempt 2", func(t *testing.T) {
		v := made(t, g, st(2), "held",
			line(1, gungnir.EventLoopAttempt, "l", 1), line(2, gungnir.EventNodeStarted, "l", 1), line(3, gungnir.EventNodeFinished, "l", 1),
			line(4, gungnir.EventNodeStarted, "l-r1", 1), line(5, gungnir.EventNodeFinished, "l-r1", 1),
			line(6, gungnir.EventLoopAttempt, "l", 2), line(7, gungnir.EventNodeStarted, "l", 2), line(8, gungnir.EventNodeFinished, "l", 2),
			line(9, gungnir.EventNodeStarted, "l-r1", 2), line(10, gungnir.EventNodeFinished, "l-r1", 2),
			line(11, gungnir.EventNodeStarted, "l-r2", 1), line(12, gungnir.EventNodeFinished, "l-r2", 1))
		if r1, r2 := find(t, v, "", "l-r1").State, find(t, v, "", "l-r2").State; r1 != "done" || r2 != "done" {
			t.Errorf("r1 is %s and r2 %s; want both done, as both finished in attempt 2", r1, r2)
		}
	})
	t.Run("a reviewer whose session was retried inside one attempt", func(t *testing.T) {
		v := made(t, g, st(1), "held",
			line(1, gungnir.EventLoopAttempt, "l", 1), line(2, gungnir.EventNodeStarted, "l", 1), line(3, gungnir.EventNodeFinished, "l", 1),
			line(4, gungnir.EventNodeStarted, "l-r1", 1), line(5, gungnir.EventNodeStarted, "l-r1", 2), line(6, gungnir.EventNodeFinished, "l-r1", 2))
		if r1 := find(t, v, "", "l-r1").State; r1 != "done" {
			t.Errorf("r1 is %s; want done, as its retried session finished in attempt 1", r1)
		}
	})
	t.Run("a reviewer whose session number is the attempt under way but ran before it", func(t *testing.T) {
		v := made(t, g, st(2), "held",
			line(1, gungnir.EventLoopAttempt, "l", 1), line(2, gungnir.EventNodeStarted, "l", 1), line(3, gungnir.EventNodeFinished, "l", 1),
			line(4, gungnir.EventNodeStarted, "l-r1", 1), line(5, gungnir.EventNodeStarted, "l-r1", 2), line(6, gungnir.EventNodeFinished, "l-r1", 2),
			line(7, gungnir.EventLoopAttempt, "l", 2), line(8, gungnir.EventNodeStarted, "l", 2), line(9, gungnir.EventNodeFinished, "l", 2))
		if r1 := find(t, v, "", "l-r1").State; r1 != "todo" {
			t.Errorf("r1 is %s; want todo, as it has not run in attempt 2", r1)
		}
	})
}

// Ruling 6: a resume in the ladder writes no loop_attempt line, so a line of the loop's sessions starts its run again.
func TestALoopResumedInItsLadderKeepsItsRun(t *testing.T) {
	g := graphOf(loopOf("l", "r"), node("b", schema.KindAgent))
	st := stateOf(run.StatusRunning, 1)
	st.Loops = map[string]*run.LoopRecord{"l": {State: jormungandr.State{Attempt: 1, Limit: 3, Phase: jormungandr.PhaseLadder, Passed: true}}}
	v := made(t, g, st, "held",
		line(0, gungnir.EventLoopAttempt, "l", 1), line(1, gungnir.EventNodeStarted, "l", 1), line(10, gungnir.EventNodeFinished, "l", 1),
		line(11, gungnir.EventNodeStarted, "l-r", 1), line(12, gungnir.EventRunPaused, "l-r", 1),
		line(100, gungnir.EventRunResumed, "", 0), line(101, gungnir.EventNodeStarted, "l-r", 2), line(120, gungnir.EventNodeFinished, "l-r", 2),
		with(line(121, gungnir.EventLoopAttempt, "l", 1), "passed", ""), line(122, gungnir.EventNodeStarted, "b", 1))
	l := find(t, v, "", "l")
	if got := results(l.Runs); !slices.Equal(got, []string{"stopped", "passed"}) || !slices.Equal(attempts(l.Runs), []int{1, 1}) {
		t.Errorf("the loop's runs = %v, attempts %v; want stopped then passed, both of attempt 1", got, attempts(l.Runs))
	}
	if l.Time.MS != ms(32) || l.Time.Since != nil || l.State != "done" {
		t.Errorf("the loop is %s, time %+v; want done, 32 s (12 s before the pause, 20 s after the resume)", l.State, l.Time)
	}
	if r := find(t, v, "", "l-r").State; r != "done" {
		t.Errorf("the reviewer is %s; want done", r)
	}
}

// Ruling 6, a run of a loop reopened after a pause: it takes the attempt of the last loop_attempt line before it, not
// the loop's attempt in run.json at the end, so a later send-back is a run of its own.
func TestAReopenedLoopRunTakesTheAttemptOfItsLastLine(t *testing.T) {
	g := graphOf(loopOf("l", "r"), node("b", schema.KindAgent))
	st := stateOf(run.StatusRunning, 0)
	st.Loops = map[string]*run.LoopRecord{"l": {State: jormungandr.State{Attempt: 2, Limit: 3, Phase: jormungandr.PhaseLadder}}}
	v := made(t, g, st, "held",
		line(0, gungnir.EventLoopAttempt, "l", 1), line(1, gungnir.EventNodeStarted, "l", 1), line(10, gungnir.EventNodeFinished, "l", 1),
		line(11, gungnir.EventNodeStarted, "l-r", 1), line(12, gungnir.EventRunPaused, "l-r", 1),
		line(100, gungnir.EventRunResumed, "", 0), line(101, gungnir.EventNodeStarted, "l-r", 2), line(110, gungnir.EventNodeFinished, "l-r", 2),
		line(111, gungnir.EventLoopAttempt, "l", 2), line(112, gungnir.EventNodeStarted, "l", 2))
	l := find(t, v, "", "l")
	if got := results(l.Runs); !slices.Equal(got, []string{"stopped", "sent-back", "running"}) || !slices.Equal(attempts(l.Runs), []int{1, 1, 2}) {
		t.Errorf("the loop's runs = %v, attempts %v; want stopped, sent-back and running, of the attempts 1, 1 and 2", got, attempts(l.Runs))
	}
}

// Ruling 6, a reviewer that finished in the attempt under way before a pause: it stays done after the resume, as the
// attempt under way starts at its first run, not at the run the resume reopened.
func TestAReviewerDoneBeforeAPauseStaysDone(t *testing.T) {
	g := graphOf(loopOf("l", "r1", "r2"), node("b", schema.KindAgent))
	st := stateOf(run.StatusRunning, 0)
	st.Loops = map[string]*run.LoopRecord{"l": {State: jormungandr.State{Attempt: 1, Limit: 3, Phase: jormungandr.PhaseLadder}}}
	v := made(t, g, st, "held",
		line(0, gungnir.EventLoopAttempt, "l", 1), line(1, gungnir.EventNodeStarted, "l", 1), line(10, gungnir.EventNodeFinished, "l", 1),
		line(11, gungnir.EventNodeStarted, "l-r1", 1), line(20, gungnir.EventNodeFinished, "l-r1", 1),
		line(21, gungnir.EventNodeStarted, "l-r2", 1), line(22, gungnir.EventRunPaused, "l-r2", 1),
		line(100, gungnir.EventRunResumed, "", 0), line(101, gungnir.EventNodeStarted, "l-r2", 2))
	if r1 := find(t, v, "", "l-r1").State; r1 != "done" {
		t.Errorf("r1 is %s; want done, as it finished in attempt 1 before the pause", r1)
	}
	if r2 := find(t, v, "", "l-r2").State; r2 != "running" {
		t.Errorf("r2 is %s; want running", r2)
	}
}

// Ruling 7: a session with no end line is interrupted unless the run's state is running or unknown, so a run that
// stops for a person while a session's end was never written still has a view.
func TestASessionCutWhileTheRunWaitsIsInterrupted(t *testing.T) {
	g := graphOf(loopOf("l", "r"), node("b", schema.KindAgent))
	st := stateOf(run.StatusStopped, 0)
	st.Pending, st.PendingGate = "l", gungnir.GateBudgetCap
	st.Loops = map[string]*run.LoopRecord{"l": {State: jormungandr.State{Attempt: 1, Limit: 3, Phase: jormungandr.PhaseLadder}}}
	// The spend journal could not be written as the reviewer's session came back: no end line, and a budget-cap stop.
	v := made(t, g, st, "free", line(0, gungnir.EventLoopAttempt, "l", 1), line(1, gungnir.EventNodeStarted, "l", 1),
		line(10, gungnir.EventNodeFinished, "l", 1), line(11, gungnir.EventNodeStarted, "l-r", 1), line(20, gungnir.EventGatePending, "l", 1))
	r := find(t, v, "", "l-r")
	if r.State != "interrupted" || results(r.Runs)[0] != "interrupted" {
		t.Errorf("the reviewer is %s with the runs %v; want interrupted", r.State, results(r.Runs))
	}
	if l := find(t, v, "", "l"); l.State != "waiting" {
		t.Errorf("the loop is %s; want waiting, as the run waits at it", l.State)
	}
	if v.Waiting == nil || v.Waiting.Node != "l" || len(v.Sessions) != 0 {
		t.Errorf("waiting = %+v, sessions = %+v; want the wait at l and no session", v.Waiting, v.Sessions)
	}
}

// A decision or a resume that the ledger has and run.json does not show yet closes the open wait or stop: the time is
// not counted twice.
func TestAWaitDecidedBeforeRunJSONIsCountedOnce(t *testing.T) {
	g := graphOf(node("a", schema.KindAgent), node("g", schema.KindGate), node("b", schema.KindAgent))
	st := stateOf(run.StatusStopped, 1)
	st.Pending, st.PendingGate = "g", gungnir.GateDesign
	v := made(t, g, st, "free", line(0, gungnir.EventRunStarted, "", 0), line(1, gungnir.EventNodeStarted, "a", 1),
		line(5, gungnir.EventNodeFinished, "a", 1), line(6, gungnir.EventGatePending, "g", 1), line(9, gungnir.EventGateApproved, "g", 0))
	if w := v.Run.WaitingForPerson; w.MS != ms(3) || w.Since != nil {
		t.Errorf("the time waiting for a person = %+v; want the 3 s of the decided wait, once, and no since", w)
	}
	ps := stateOf(run.StatusPaused, 0)
	ps.Paused = &run.Pause{Node: "a", Reason: "quota", Since: at(4)}
	v = made(t, g, ps, "free", line(0, gungnir.EventRunStarted, "", 0), line(1, gungnir.EventNodeStarted, "a", 1), line(4, gungnir.EventRunPaused, "a", 1),
		line(7, gungnir.EventRunResumed, "", 0))
	if s := v.Run.StoppedTime; s.MS != ms(3) || s.Since != nil {
		t.Errorf("the time stopped = %+v; want the 3 s of the ended stop, once, and no since", s)
	}
}

// The states and the time of a fanout's items, and a loop's time that still runs.
func TestTheStatesAndTimesOfAnItem(t *testing.T) {
	g := graphOf(node("outline", schema.KindAgent), fanoutOf("fan", "outline", "screen"), loopOf("l"))
	withItems := func(st *run.State) *run.State {
		st.Attempts = map[string]int{"screen-home": 1, "screen-login": 1}
		return st
	}
	items := func(t *testing.T, v *schema.RunView) map[string]schema.RunViewItem {
		out := map[string]schema.RunViewItem{}
		for _, it := range find(t, v, "", "fan").Items {
			out[it.ID] = it
		}
		return out
	}
	t.Run("paused", func(t *testing.T) {
		st := withItems(stateOf(run.StatusPaused, 1))
		st.Paused = &run.Pause{Node: "screen-home", Reason: "quota", Since: at(3)}
		v := made(t, g, st, "free", line(1, gungnir.EventNodeStarted, "screen-home", 1), line(3, gungnir.EventRunPaused, "screen-home", 1))
		if it := items(t, v)["home"]; it.State != "paused" || find(t, v, "", "fan").State != "paused" {
			t.Errorf("the item is %s and the fanout %s; want both paused", it.State, find(t, v, "", "fan").State)
		}
	})
	t.Run("interrupted, with its time", func(t *testing.T) {
		v := made(t, g, withItems(stateOf(run.StatusRunning, 1)), "free", line(1, gungnir.EventNodeStarted, "screen-home", 1),
			line(4, gungnir.EventNodeStarted, "screen-login", 1), line(6, gungnir.EventNodeFinished, "screen-login", 1))
		it := items(t, v)
		if it["home"].State != "interrupted" || it["home"].Time.MS != ms(5) || it["home"].Time.Since != nil {
			t.Errorf("home = %+v; want interrupted, 5 s up to the last line, no since", it["home"])
		}
		if it["login"].State != "done" || it["login"].Time.MS != ms(2) {
			t.Errorf("login = %+v; want done in 2 s", it["login"])
		}
	})
	t.Run("running, with its time", func(t *testing.T) {
		v := made(t, g, withItems(stateOf(run.StatusRunning, 1)), "held", line(1, gungnir.EventNodeStarted, "screen-home", 1),
			line(4, gungnir.EventCheckResult, "fan", 0))
		if h := items(t, v)["home"]; h.State != "running" || h.Time.MS != ms(3) || h.Time.Since == nil || !h.Time.Since.Equal(at(4)) {
			t.Errorf("home = %+v; want running, 3 s since %s", h, at(4))
		}
	})
	t.Run("failed, and the item another item's failure cut is interrupted", func(t *testing.T) {
		v := made(t, g, withItems(stateOf(run.StatusFailed, 1)), "free", line(1, gungnir.EventNodeStarted, "screen-home", 1),
			line(2, gungnir.EventNodeStarted, "screen-login", 1), line(3, gungnir.EventNodeFailed, "screen-login", 1),
			line(4, gungnir.EventRunFailed, "fan", 0))
		it := items(t, v)
		if it["login"].State != "failed" || it["home"].State != "interrupted" {
			t.Errorf("login is %s and home %s; want failed, and interrupted: home did not fail, the run stopped it", it["login"].State, it["home"].State)
		}
		if s := find(t, v, "", "fan").State; s != "failed" {
			t.Errorf("the fanout is %s; want failed", s)
		}
	})
	t.Run("a loop's time that still runs", func(t *testing.T) {
		v := made(t, g, stateOf(run.StatusRunning, 2), "held", line(1, gungnir.EventLoopAttempt, "l", 1), line(2, gungnir.EventNodeStarted, "l", 1),
			line(7, gungnir.EventCheckResult, "outline", 1))
		if l := find(t, v, "", "l"); l.Time.MS != ms(6) || l.Time.Since == nil || !l.Time.Since.Equal(at(7)) || l.State != "running" {
			t.Errorf("the loop = %s, %+v; want running, 6 s since %s", l.State, l.Time, at(7))
		}
	})
}

// A gate's decision note: the engine writes what a person gave as the decisions file, ygg.decisions/v1 as one line of
// JSON (engine noteOf). The note of a run is the decision's own words: the reason, then each decision and each answer.
// A note that is not such a file stays as it is.
func TestAGatesNoteIsTheDecisionsWords(t *testing.T) {
	g := graphOf(node("a", schema.KindAgent), node("g", schema.KindGate), node("b", schema.KindAgent))
	for _, c := range []struct{ name, note, want string }{
		{"a rejection's reason", `{"reason":"Name the users."}`, "Name the users."},
		{"a reason with decisions and answers",
			`{"decisions":[{"id":"two-users","text":"The owner and a guest."}],"answers":[{"question":"q1","text":"Yes, <b>both</b>."}],"reason":"Name the users."}`,
			"Name the users. · decision two-users: The owner and a guest. · answer to q1: Yes, <b>both</b>."},
		{"a note that is no decisions file", "fine", "fine"},
		{"JSON that is no decisions file", `{"verdict":"approve"}`, `{"verdict":"approve"}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := made(t, g, stateOf(run.StatusRunning, 2), "held", line(1, gungnir.EventGatePending, "g", 1),
				with(line(5, gungnir.EventGateRejected, "g", 0), "", c.note), line(6, gungnir.EventGatePending, "g", 2),
				with(line(9, gungnir.EventGateApproved, "g", 0), "", c.note))
			for i, r := range find(t, v, "", "g").Runs {
				if r.Note != c.want {
					t.Errorf("run %d (%s) has the note %q; want %q", i, r.Result, r.Note, c.want)
				}
			}
		})
	}
}

// The view looks the graph's nodes up from an index made once for each build, not from a copy of the graph made for
// each line of the ledger: a line that only says a check's result allocates nothing more, however large the graph.
func TestALineOfTheLedgerCopiesNoGraph(t *testing.T) {
	var nodes []schema.Node
	for i := range 120 {
		nodes = append(nodes, node(fmt.Sprintf("n%03d", i), schema.KindAgent))
	}
	g := graphOf(nodes...)
	allocs := func(checks int) float64 {
		lines := []gungnir.Event{line(0, gungnir.EventNodeStarted, "n000", 1)}
		for i := range checks {
			lines = append(lines, with(line(1+i, gungnir.EventCheckResult, "n000", 1), "ok", ""))
		}
		in := input{state: stateOf(run.StatusRunning, 0), events: lines, lock: "held", graph: g,
			pack: schema.RunViewPack{Name: "g", Version: "1.0.0", Dir: "/packs/g", State: "same"}}
		return testing.AllocsPerRun(3, func() { view(in) })
	}
	small, large := allocs(100), allocs(1100)
	if per := (large - small) / 1000; per >= 1 {
		t.Errorf("a line of the ledger allocates %.1f times (%v allocations for 100 lines, %v for 1,100); want none: the graph is indexed once", per, small, large)
	}
}

// A loop's implementer and its checks have nodes of their own, as each reviewer has: the implementer's runs are the loop's
// own session lines, the checks' runs are its check_result lines (each ends at its line and lasts its duration_ms).
func TestALoopsImplementerAndChecksHaveTheirOwnNodes(t *testing.T) {
	g := graphOf(loopOf("l", "r"), node("b", schema.KindAgent))
	check := func(s int, result string, ms int64) gungnir.Event {
		e := with(line(s, gungnir.EventCheckResult, "l", 1), result, "")
		e.DurationMS = ms
		return e
	}
	st := func(status run.Status, phase jormungandr.Phase) *run.State {
		s := stateOf(status, 0)
		s.Loops = map[string]*run.LoopRecord{"l": {State: jormungandr.State{Attempt: 1, Limit: 3, Phase: phase}}}
		return s
	}
	t.Run("the implementer runs", func(t *testing.T) {
		v := made(t, g, st(run.StatusRunning, jormungandr.PhaseImplement), "held",
			line(0, gungnir.EventLoopAttempt, "l", 1), line(1, gungnir.EventNodeStarted, "l", 1))
		i, c := find(t, v, "", "l-implementer"), find(t, v, "", "l-checks")
		if i.State != "running" || i.Time.Since == nil || c.State != "todo" || len(c.Runs) != 0 {
			t.Errorf("implementer %s since %v, checks %s with %d runs; want running and todo", i.State, i.Time.Since, c.State, len(c.Runs))
		}
	})
	t.Run("the checks run in the ladder, their own time", func(t *testing.T) {
		v := made(t, g, st(run.StatusRunning, jormungandr.PhaseLadder), "held",
			line(0, gungnir.EventLoopAttempt, "l", 1), line(1, gungnir.EventNodeStarted, "l", 1), line(11, gungnir.EventNodeFinished, "l", 1),
			check(15, "build: exit 0", 4000))
		i, c := find(t, v, "", "l-implementer"), find(t, v, "", "l-checks")
		if i.State != "done" || i.Time.MS != ms(10) {
			t.Errorf("implementer %s, %d ms; want done, 10 s", i.State, i.Time.MS)
		}
		if c.State != "running" || c.Time.MS != ms(4) || !slices.Equal(results(c.Runs), []string{"finished"}) || c.Last == nil {
			t.Errorf("checks %s, %d ms, runs %v, last %v; want running, 4 s, one finished run", c.State, c.Time.MS, results(c.Runs), c.Last)
		}
	})
	t.Run("a failed check is the checks' own failure", func(t *testing.T) {
		v := made(t, g, st(run.StatusRunning, jormungandr.PhaseLadder), "held",
			line(0, gungnir.EventLoopAttempt, "l", 1), line(1, gungnir.EventNodeStarted, "l", 1), line(11, gungnir.EventNodeFinished, "l", 1),
			check(15, "build: exit status 2", 4000))
		if c := find(t, v, "", "l-checks"); c.State != "failed" {
			t.Errorf("checks %s; want failed", c.State)
		}
	})
	t.Run("a reviewer that begins says the checks are past", func(t *testing.T) {
		v := made(t, g, st(run.StatusRunning, jormungandr.PhaseLadder), "held",
			line(0, gungnir.EventLoopAttempt, "l", 1), line(1, gungnir.EventNodeStarted, "l", 1), line(11, gungnir.EventNodeFinished, "l", 1),
			check(15, "build: exit 0", 4000), line(16, gungnir.EventNodeStarted, "l-r", 1))
		if c := find(t, v, "", "l-checks"); c.State != "done" {
			t.Errorf("checks %s; want done", c.State)
		}
	})
	t.Run("a loop that fails in the ladder before any reviewer is not read as failed checks", func(t *testing.T) {
		v := made(t, g, st(run.StatusFailed, jormungandr.PhaseLadder), "held",
			line(0, gungnir.EventLoopAttempt, "l", 1), line(1, gungnir.EventNodeStarted, "l", 1), line(11, gungnir.EventNodeFinished, "l", 1),
			line(12, gungnir.EventRunFailed, "", 0))
		i, c := find(t, v, "", "l-implementer"), find(t, v, "", "l-checks")
		if i.State != "done" || c.State == "failed" || c.State == "running" {
			t.Errorf("implementer %s, checks %s; want done, and checks neither failed nor running, as no check said so", i.State, c.State)
		}
	})
}

// partWait is the line of a wait before a part of the plan, whose first node is name.
func partWait(at int, name string) gungnir.Event {
	e := line(at, gungnir.EventGatePending, name, 0)
	e.Gate = string(gungnir.GatePartDone)
	return e
}
