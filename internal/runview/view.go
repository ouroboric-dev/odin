// Package runview is the run's model of the graph editor (spec §3.4 and §3.5 of its watch slice): it reads one run's
// folder and gives the typed document ygg.run-view/v1 that the page draws on the map of the pack the run pinned. It
// writes nothing, and takes no lock.
//
// A Reader reads (reader.go, read.go, list.go); view makes the document from what it read, and reads nothing, so each
// rule is tested on hand-made lines.
package runview

import (
	"maps"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runmap"
)

// The limits of what the view holds.
const (
	maxNote  = 2000 // a note, in bytes, once cleaned
	maxLines = 50   // the lines of a name with no place that the view lists
)

// The states of a node (spec §3.5).
const (
	stTodo        = "todo"
	stRunning     = "running"
	stDone        = "done"
	stFailed      = "failed"
	stPaused      = "paused"
	stWaiting     = "waiting"
	stSkipped     = "skipped"
	stInterrupted = "interrupted"
)

// frameOrder is the order in which a frame takes a state of what it holds (spec §3.4).
var frameOrder = []string{stWaiting, stPaused, stFailed, stInterrupted, stRunning}

// Build reads the run in dir, a folder <project>/.factory/runs/<id>, and gives its view (spec §3.4, §3.5): it is
// NewReader(1).View(dir), which reads only the files of spec §3.7, each through the guarded reads of read.go.
func Build(dir string) (*schema.RunView, error) { return NewReader(1).View(dir) }

// input is what the view is made of: what the Reader read.
type input struct {
	state  *run.State
	events []gungnir.Event
	ledger schema.RunViewLedger
	lock   string             // held, free or unknown
	pack   schema.RunViewPack // its state and error
	graph  *schema.Graph      // the pinned pack's graph; nil when the pack is missing or refused
	parts  []schema.RunViewPart
}

// view makes the run's view from what the Reader read. It reads nothing.
func view(in input) *schema.RunView {
	v, _ := makeView(in)
	return v
}

// makeView is view, with the builder that made it: the usage of the sessions the view places nowhere is its
// unplacedUse.
func makeView(in input) (*schema.RunView, *builder) {
	st := in.state
	g := in.graph
	if g == nil {
		g = &schema.Graph{}
	}
	b := &builder{st: st, m: runmap.New(g, st), events: in.events, states: map[runmap.Place]string{}}
	b.walk = b.m.Walk()
	b.state = runState(st.Status, in.lock)
	b.on = countsOn(b.state)
	if len(in.events) > 0 {
		b.last = in.events[len(in.events)-1].Time
	}
	// The graph's nodes are indexed once: the rules look a node up for each line of the ledger.
	b.byID = map[string]schema.Node{}
	for _, n := range all(g.Nodes) {
		if _, ok := b.byID[n.ID]; !ok { // the first in the graph's order, as a scan of the graph finds it
			b.byID[n.ID] = n
		}
		if n.Kind == schema.KindForeach {
			b.foreachs = append(b.foreachs, n)
		}
	}
	b.runs = count(in.events, b.fanoutOf, b.loopOfName)
	b.runs.close(b.live(), b.on, b.last)

	v := &schema.RunView{Pack: in.pack, Ledger: in.ledger, Nodes: []schema.RunViewNode{}, Tasks: []schema.RunViewTask{}, Sessions: []schema.RunViewSession{},
		Unplaced: []schema.RunViewUnplaced{}}
	v.Run = b.head(in.lock)
	if st.Steps != nil { // the ledger says who did a step, and run.json who does it from now on
		said := map[string]schema.StepChoice{}
		for name, s := range st.Steps {
			said[name] = s.StepChoice
		}
		v.Steps = metrics.Last(metrics.Choices(in.events, st.Features, said))
	}
	// The tasks first: a foreach takes its state from its tasks' copies.
	for _, f := range st.Features {
		v.Tasks = append(v.Tasks, b.task(f))
		v.TaskCounts.Total++
		switch f.Status {
		case schema.TaskTodo:
			v.TaskCounts.Todo++
		case schema.TaskDoing:
			v.TaskCounts.Doing++
		case schema.TaskDone:
			v.TaskCounts.Done++
		case schema.TaskBlocked:
			v.TaskCounts.Blocked++
		}
	}
	if in.graph != nil {
		for _, n := range g.Nodes {
			v.Nodes = append(v.Nodes, b.nodes(n, "", v.Tasks)...)
		}
	}
	v.Sessions = b.sessions()
	v.Waiting = b.waiting()
	v.Parts = in.parts
	v.Unplaced = b.unplaced()
	b.unplacedUse = b.unplacedUsage()
	return v, b
}

// builder holds what the rules read while the view is made.
type builder struct {
	st       *run.State
	m        *runmap.Map
	walk     []runmap.Step
	events   []gungnir.Event
	runs     *runs
	byID     map[string]schema.Node // the nodes of the graph, at any depth, by id
	foreachs []schema.Node          // the foreach nodes of the graph, at any depth, in the graph's order
	state    string                 // the run's state
	on       bool                   // the run counts on
	last     time.Time              // the time of the ledger's last line
	states   map[runmap.Place]string

	// unplacedUse is the usage of the sessions the view shows on no row: the lines of a name runmap places nowhere,
	// and of a name with a usage line but no session run. Placed usage plus this is the ledger's.
	unplacedUse *schema.RunViewUsage
}

// runState is the run's state: its status, and for a running run whether a process holds its lock.
func runState(status run.Status, lockAnswer string) string {
	if status != run.StatusRunning {
		return string(status)
	}
	switch lockAnswer {
	case "held":
		return string(run.StatusRunning)
	case "free":
		return stInterrupted
	}
	return "unknown"
}

// live says whether a process may run a session of the run now: its state is running or unknown (ruling 7).
func (b *builder) live() bool { return b.state == string(run.StatusRunning) || b.state == "unknown" }

// loopOfName is the loop a name is placed on, the loop or a session under it, with the loop's attempt in run.json;
// else "".
func (b *builder) loopOfName(name string) (string, int) {
	p := b.m.Place(name)
	l := b.loopOf(p)
	if l == "" {
		return "", 0
	}
	if rec := b.st.Loops[l]; rec != nil {
		return l, rec.State.Attempt
	}
	return l, 0
}

// fanoutOf is the fanout a name is placed on: the fanout itself, an item or a shell of it; else "". begins says that a
// line of the name may begin a run of the fanout: a line of the fanout or of an item does, a shell's does not.
func (b *builder) fanoutOf(name string) (fanout string, begins bool) {
	p := b.m.Place(name)
	switch p.Kind {
	case runmap.KindItem:
		return p.Node, true
	case runmap.KindShell:
		return p.Node, false
	case runmap.KindNode:
		if n, ok := b.byID[p.Node]; ok && n.Kind == schema.KindFanout {
			return p.Node, true
		}
	}
	return "", false
}

// head is the run's top line.
func (b *builder) head(lockAnswer string) schema.RunViewHead {
	st := b.st
	h := schema.RunViewHead{ID: st.ID, Graph: st.Graph, GraphVersion: st.GraphVersion, Mode: string(st.Mode), Status: string(st.Status),
		State: b.state, Lock: lockAnswer, Created: st.Created, Updated: st.Updated, Usage: st.Usage, Error: note(st.Error), Position: st.Position}
	h.Usage.CostFromGateway, h.Usage.BilledEstimated = false, false // the view's contract has neither
	if st.Paused != nil {
		h.Paused = &schema.RunViewPause{Node: metrics.Clean(st.Paused.Node), Reason: note(st.Paused.Reason), Since: st.Paused.Since}
	}
	if st.Position >= 0 && st.Position < len(b.walk) {
		s := b.walk[st.Position]
		h.Current = &schema.RunViewStep{ID: s.ID, Top: s.Top, Body: s.Body, Task: s.Task}
	}
	if len(b.events) == 0 {
		return h // each time is {ms: 0}
	}
	first, last := b.events[0].Time, b.last
	h.Started, h.LastEvent = &first, &last
	clock := metrics.Clock(b.events)
	h.Time = b.still(clock.Elapsed, time.Time{}, b.on)
	// The open wait at a gate, and the open stop of a pause, count up to the last line, and still run from there. A
	// wait the ledger already decided, or a stop it already resumed, is not open: run.json is saved after its line,
	// and Clock counts it.
	var pending, paused time.Time
	for _, e := range b.events {
		switch e.Name {
		case gungnir.EventGatePending:
			if e.Node == st.Pending {
				pending = e.Time
			}
		case gungnir.EventGateApproved, gungnir.EventGateRejected:
			if e.Node == st.Pending {
				pending = time.Time{}
			}
		case gungnir.EventRunPaused:
			paused = e.Time
		case gungnir.EventRunResumed:
			paused = time.Time{}
		}
	}
	waits := st.Status == run.StatusStopped && !pending.IsZero()
	if !waits {
		pending = time.Time{}
	}
	h.WaitingForPerson = b.still(clock.ApprovalWait, pending, waits && b.on)
	stops := st.Status == run.StatusPaused && !paused.IsZero()
	if !stops {
		paused = time.Time{}
	}
	h.StoppedTime = b.still(clock.Stopped, paused, stops && b.on)
	return h
}

// still is a time of metrics.Clock, with the open part from open (when it is not zero) to the last line added; it
// still runs from the last line when runs is true.
func (b *builder) still(d metrics.Duration, open time.Time, runs bool) schema.RunViewTime {
	t := schema.RunViewTime{MS: time.Duration(d).Milliseconds()}
	if !open.IsZero() {
		t.MS += max(b.last.Sub(open), 0).Milliseconds()
	}
	if runs {
		since := b.last
		t.Since = &since
	}
	return t
}

// nodes gives the view's nodes of graph node n: n, then its reviewers, then the nodes of its body when it is a fanout.
// slug names the task when n is a body node of a foreach, copied for that task. tasks are the view's tasks, of which
// a foreach takes its state.
func (b *builder) nodes(n schema.Node, slug string, tasks []schema.RunViewTask) []schema.RunViewNode {
	name, p := n.ID, runmap.Place{Kind: runmap.KindNode, Node: n.ID}
	if slug != "" {
		name, p = slug+"-"+n.ID, runmap.Place{Kind: runmap.KindCopy, Node: n.ID, Task: slug}
	}
	steps := b.rangeOf(n.ID, slug)
	v := schema.RunViewNode{ID: n.ID, Rejections: b.runs.rejections[name], Returns: b.runs.returns[name]}
	var spans []*span
	var members []string
	var after []schema.RunViewNode
	timeOf := func() schema.RunViewTime { return sum(spans, b.on, b.last) }
	switch n.Kind {
	case schema.KindLoop:
		attempts := b.runs.loop[name]
		spans = merged(attempts, b.runs.wait[name])
		timeOf = func() schema.RunViewTime { return sum(attempts, b.on, b.last) } // a loop's time is its attempts'
		if rec := b.st.Loops[name]; rec != nil {
			l := rec.State
			v.Loop = &schema.RunViewLoop{Attempt: min(l.Attempt, l.Limit), Limit: l.Limit, Phase: string(l.Phase), Open: len(l.Book.Open()), Passed: l.Passed}
			if rec.Escalation != nil {
				v.Loop.GaveUp = metrics.Clean(rec.Escalation.Reason)
			}
		}
		// A reviewer ran in the attempt under way when it finished a session that started in that attempt: from the
		// first of the loop's runs with the attempt of its last run, so a reviewer that finished before a pause, in the
		// attempt a resume reopened (ruling 6), is still done. Its sessions' attempts count its own sessions, not the
		// loop's attempts.
		under := -1
		if l := lastOf(attempts); l != nil {
			under = attempts[slices.IndexFunc(attempts, func(s *span) bool { return s.attempt == l.attempt })].at
		}
		// The implementer's session, which has the loop's name, is inside the loop.
		if l := lastOf(b.runs.session[name]); l != nil && (l.result == resRunning || l.result == resInterrupted) {
			members = append(members, l.result)
		}
		// The implementer and the checks: the loop's own session lines and check_result lines. Place says that both names
		// are the loop's (KindNode), so no prefix is read.
		impl, chk := b.loopParts(name, n, under)
		after = append(after, impl, chk)
		for _, rv := range n.Reviewers {
			rname := name + "-" + rv.ID
			rp := runmap.Place{Kind: runmap.KindReviewer, Node: n.ID, Reviewer: rv.ID, Task: slug}
			rspans := b.runs.session[rname]
			ran := slices.ContainsFunc(rspans, func(s *span) bool { return s.at >= under && s.result == resFinished })
			r := b.leaf(n.SessionKey(rv), rp, rspans, steps, ran, nil)
			b.states[rp] = r.State
			members = append(members, r.State)
			after = append(after, r)
		}
	case schema.KindFanout:
		spans = merged(b.runs.fanout[n.ID], b.runs.wait[name])
		if slug == "" {
			v.Items = b.items(n)
			for _, it := range v.Items {
				members = append(members, it.State)
			}
			v.Shells = b.shells(n)
		}
	case schema.KindForeach:
		if s := foreachRun(b.events, b.st.Features, b.last); s != nil {
			if s.open {
				s.result = resInterrupted
				if b.on { // a foreach whose task waits at a gate is still under way
					s.result = resRunning
				}
			}
			spans = []*span{s}
		}
		for _, t := range tasks {
			for _, c := range t.Nodes {
				members = append(members, c.State)
			}
		}
	default:
		spans = merged(b.runs.session[name], b.runs.wait[name])
	}
	v.Runs = viewRuns(spans, b.on, b.last)
	v.Usage = usageOfRuns(spans) // a loop's, a fanout's and a foreach's runs hold no session: theirs are on the rows below
	v.Time = timeOf()
	v.First, v.Last = firstLast(spans, b.on)
	v.State = frame(members, func() string { return b.own(p, lastOf(spans), steps, false) })
	b.states[p] = v.State
	out := append([]schema.RunViewNode{v}, after...)
	if n.Kind == schema.KindFanout {
		// A body node of a fanout takes its fanout's state.
		for _, bn := range n.Body {
			bnode := b.leaf(bn.ID, runmap.Place{Kind: runmap.KindNode, Node: bn.ID}, b.runs.session[bn.ID], nil, false, &v.State)
			out = append(out, bnode)
		}
	}
	return out
}

// loopParts gives the view's nodes of a loop's implementer and checks. under is the index of the first line of the
// attempt under way's run (-1 with none). The implementer is done when its session finished in the attempt under way. The
// checks are failed when a check of that attempt failed, done once a reviewer has begun in it or the loop passed, and running
// while the run counts on and the implementer is done; with no line that says more, a run that does not count on leaves
// them interrupted, never failed by guess.
func (b *builder) loopParts(name string, n schema.Node, under int) (schema.RunViewNode, schema.RunViewNode) {
	impl, chk := name+"-implementer", name+"-checks"
	if n.ID != name { // a task's copy keeps the ids of the graph: the reviewers do
		impl, chk = n.ID+"-implementer", n.ID+"-checks"
	}
	rec := b.st.Loops[name]
	passed := rec != nil && rec.State.Passed
	ispans, cspans := b.runs.session[name], b.runs.check[name]
	// the reader's own: a loop that is only skipped has neither
	skipped := len(b.runs.loop[name]) == 0 && len(ispans) == 0 && b.st.Status == run.StatusDone

	is := stTodo
	last := lastOf(ispans)
	switch {
	case skipped:
		is = stSkipped
	case last == nil:
	case last.result == resRunning || last.result == resInterrupted:
		is = last.result
	case last.result == resFailed:
		is = stFailed
	case last.result == resFinished && last.at >= under || passed:
		is = stDone
	}
	if passed && last != nil && is == stTodo {
		is = stDone
	}

	cs := stTodo
	failed, begun := false, false
	for _, s := range cspans {
		failed = failed || s.at >= under && s.result == resFailed
	}
	for _, rv := range n.Reviewers {
		for _, s := range b.runs.session[name+"-"+rv.ID] {
			begun = begun || s.at >= under
		}
	}
	switch {
	case skipped:
		cs = stSkipped
	case passed:
		cs = stDone
	case failed:
		cs = stFailed
	case is != stDone:
	case begun:
		cs = stDone
	case b.live():
		cs = stRunning
	default:
		cs = resInterrupted
	}
	node := func(id string, spans []*span, state string) schema.RunViewNode {
		v := schema.RunViewNode{ID: id, Runs: viewRuns(spans, b.on, b.last), Time: sum(spans, b.on, b.last), State: state, Usage: usageOfRuns(spans)}
		v.First, v.Last = firstLast(spans, b.on)
		return v
	}
	return node(impl, ispans, is), node(chk, cspans, cs)
}

// leaf is the view's node of a reviewer, or of a body node of a fanout (whose state is fixed): its runs are spans.
func (b *builder) leaf(id string, p runmap.Place, spans []*span, steps []int, ran bool, fixed *string) schema.RunViewNode {
	v := schema.RunViewNode{ID: id, Runs: viewRuns(spans, b.on, b.last), Time: sum(spans, b.on, b.last), Usage: usageOfRuns(spans)}
	v.First, v.Last = firstLast(spans, b.on)
	if fixed != nil {
		v.State = *fixed
	} else {
		v.State = b.own(p, lastOf(spans), steps, ran)
	}
	return v
}

// rangeOf is the node's walk range: the steps whose ID, Top or Body is the node; for a task's copy, the steps of the
// copy.
func (b *builder) rangeOf(id, slug string) []int {
	var out []int
	for i, s := range b.walk {
		if slug != "" && s.ID == slug+"-"+id || slug == "" && (s.ID == id || s.Top == id || s.Body == id) {
			out = append(out, i)
		}
	}
	return out
}

// own is the node's state by the six rules of spec §3.4: p is its place, last its last run, steps its walk range, and
// ran says that it is a reviewer that ran in its loop's attempt under way.
func (b *builder) own(p runmap.Place, last *span, steps []int, ran bool) string {
	st := b.st
	if st.Status == run.StatusStopped && st.Pending != "" && b.m.Place(st.Pending) == p {
		return stWaiting
	}
	if st.Paused != nil && b.m.Place(st.Paused.Node) == p {
		return stPaused
	}
	if last != nil && (last.result == resRunning || last.result == resInterrupted) {
		return last.result
	}
	holds, before := false, len(steps) > 0
	for _, i := range steps {
		holds = holds || i == st.Position
		before = before && i < st.Position
	}
	switch {
	case holds:
		switch {
		case st.Status == run.StatusFailed:
			return stFailed
		case ran:
			return stDone
		}
		return stTodo
	case before || st.Status == run.StatusDone:
		switch {
		case last == nil || last.result == resSkipped:
			return stSkipped
		case last.result == resFailed || last.result == resGaveUp:
			return stFailed
		}
		return stDone
	}
	return stTodo
}

// frame is the state of a frame: the first of frameOrder that a node inside it has, else its own.
//
// The frame's own state is one of the states it chooses from: a loop the run waits at (a stop of the loop itself) is
// waiting, whatever a session inside it left.
func frame(members []string, own func() string) string {
	self := own()
	for _, s := range frameOrder {
		if s == self || slices.Contains(members, s) {
			return s
		}
	}
	return self
}

// items are the items of fanout n: every name placed on it as an item, by id.
func (b *builder) items(n schema.Node) []schema.RunViewItem {
	if len(n.Body) == 0 {
		return nil
	}
	names := slices.Concat(slices.Collect(maps.Keys(b.st.Attempts)), slices.Collect(maps.Keys(b.st.Outputs)), slices.Collect(maps.Keys(b.st.Summaries)))
	if rec := b.st.Fanouts[n.ID]; rec != nil {
		for _, x := range slices.Concat([]string{rec.Blocked}, slices.Collect(maps.Keys(rec.Done)), slices.Collect(maps.Keys(rec.Why)),
			slices.Collect(maps.Keys(rec.Answered)), slices.Collect(maps.Keys(rec.Measured))) {
			if x != "" {
				names = append(names, n.Body[0].ID+"-"+x)
			}
		}
	}
	for _, e := range b.events {
		names = append(names, e.Node)
	}
	byID := map[string]string{} // item id: its name
	for _, name := range names {
		if p := b.m.Place(name); p.Kind == runmap.KindItem && p.Node == n.ID {
			byID[p.Item] = name
		}
	}
	var out []schema.RunViewItem
	for _, x := range sortedKeys(byID) {
		name := byID[x]
		p := runmap.Place{Kind: runmap.KindItem, Node: n.ID, Item: x}
		spans := b.runs.session[name]
		it := schema.RunViewItem{ID: metrics.Clean(x), State: b.itemState(n.ID, x, p, lastOf(spans)), Attempt: b.st.Attempts[name],
			Time: sum(spans, b.on, b.last), Runs: viewRuns(spans, b.on, b.last), Usage: usageOfRuns(spans)}
		if l := lastOf(spans); l != nil {
			it.Note = note(l.note)
		}
		b.states[p] = it.State
		out = append(out, it)
	}
	return out
}

// itemState is an item's state (spec §3.4): waiting when the fanout's record says it is blocked, paused when the run
// is paused at it; else by its last run, and todo with no run. A run a stop line ended counts as interrupted.
func (b *builder) itemState(fanout, x string, p runmap.Place, last *span) string {
	if rec := b.st.Fanouts[fanout]; rec != nil && rec.Blocked == x {
		return stWaiting
	}
	if b.st.Paused != nil && b.m.Place(b.st.Paused.Node) == p {
		return stPaused
	}
	if last == nil {
		return stTodo
	}
	switch last.result {
	case resRunning, resInterrupted, resFailed:
		return last.result
	case resStopped, resRetried:
		return stInterrupted
	}
	return stDone
}

// shells are the shells of fanout n that the ledger names, each with the note of its last check_result.
func (b *builder) shells(n schema.Node) []schema.RunViewShell {
	byName := map[string]string{}
	for _, e := range b.events {
		if p := b.m.Place(e.Node); p.Kind == runmap.KindShell && p.Node == n.ID {
			byName[p.Shell] = e.Node
		}
	}
	var out []schema.RunViewShell
	for _, x := range sortedKeys(byName) {
		out = append(out, schema.RunViewShell{Name: metrics.Clean(x), Note: note(b.runs.checks[byName[x]])})
	}
	return out
}

// task is a task of the run, with its copies of the body nodes of each foreach of the graph.
func (b *builder) task(f schema.FeatureRecord) schema.RunViewTask {
	slug := f.Slug()
	t := schema.RunViewTask{ID: metrics.Clean(f.ID), Slug: slug, Title: note(f.Title), Leaf: metrics.Clean(f.Layer), Status: string(f.Status),
		Why: note(f.Why), Time: taskTime(b.events, f, b.on, b.last), Nodes: []schema.RunViewNode{}}
	if p := b.st.Position; p >= 0 && p < len(b.walk) && b.walk[p].Task == slug {
		t.Step = b.walk[p].Body
	}
	for _, fe := range b.foreachs {
		for _, bn := range fe.Body {
			t.Nodes = append(t.Nodes, b.nodes(bn, slug, nil)...)
		}
	}
	// A task's usage is its nodes' (a task's copies hold no items): the names are placed by runmap, never by a prefix.
	for _, n := range t.Nodes {
		t.Usage = addUse(t.Usage, n.Usage)
	}
	return t
}

// sessions are the sessions that run now (spec §3.4): of a run that counts on, each whose last run runs and whose
// place's state is running.
func (b *builder) sessions() []schema.RunViewSession {
	out := []schema.RunViewSession{}
	if !b.on {
		return out
	}
	for _, name := range sortedKeys(b.runs.session) {
		l := lastOf(b.runs.session[name])
		p := b.m.Place(name)
		if l.result != resRunning || p.Kind == runmap.KindNone || b.states[p] != stRunning {
			continue
		}
		s := schema.RunViewSession{Name: metrics.Clean(name), Box: p.Box(), Task: p.Task, Item: metrics.Clean(p.Item), Role: metrics.Clean(l.role),
			Attempt: l.attempt, Since: l.start}
		if loop := b.loopOf(p); loop != "" {
			if a := lastOf(b.runs.loop[loop]); a != nil {
				s.Loop = &schema.RunViewSessionLoop{Attempt: a.attempt, Since: a.start}
				if rec := b.st.Loops[loop]; rec != nil {
					s.Loop.Limit = rec.State.Limit
				}
			}
		}
		out = append(out, s)
	}
	slices.SortStableFunc(out, func(x, y schema.RunViewSession) int { return x.Since.Compare(y.Since) })
	return out
}

// loopOf is the name of the loop a session's place is under: a loop's implementer or a reviewer; else "".
func (b *builder) loopOf(p runmap.Place) string {
	name := p.Node
	if p.Task != "" {
		name = p.Task + "-" + p.Node
	}
	switch p.Kind {
	case runmap.KindReviewer:
		return name
	case runmap.KindNode, runmap.KindCopy:
		if n, ok := b.byID[p.Node]; ok && n.Kind == schema.KindLoop {
			return name
		}
	}
	return ""
}

// waiting is the gate a stopped run waits at, from run.json and the last gate_pending that names it. A run with no
// such line still says where it waits, with the zero time and an error.
func (b *builder) waiting() *schema.RunViewWaiting {
	st := b.st
	if st.Status != run.StatusStopped {
		return nil
	}
	p := b.m.Place(st.Pending)
	w := &schema.RunViewWaiting{Node: metrics.Clean(st.Pending), Box: p.Box(), Task: p.Task, Gate: string(st.PendingGate)}
	if st.Stop != nil {
		w.Seen = st.Stop.Code
	}
	e, found := lastPending(b.events, st.Pending)
	w.Since, w.File = e.Time, e.GateFile
	switch {
	case !found:
		w.Error = "no line of the ledger names the gate the run waits at"
	case w.File == "":
		w.Error = "the gate's line names no gate file"
	}
	return w
}

// lastPending is the last gate_pending of the node in events: the time of it tells one stop of a node from another. With no
// such line it is the zero event, and false.
func lastPending(events []gungnir.Event, node string) (last gungnir.Event, found bool) {
	for _, e := range events {
		if e.Name == gungnir.EventGatePending && e.Node == node && node != "" {
			last, found = e, true
		}
	}
	return last, found
}

// unplaced lists each name that runmap places nowhere, with its first lines.
func (b *builder) unplaced() []schema.RunViewUnplaced {
	out := []schema.RunViewUnplaced{}
	at := map[string]int{}
	for _, e := range b.events {
		if e.Node == "" || b.m.Place(e.Node).Kind != runmap.KindNone {
			continue
		}
		i, ok := at[e.Node]
		if !ok {
			i = len(out)
			at[e.Node] = i
			out = append(out, schema.RunViewUnplaced{Name: metrics.Clean(e.Node), Lines: []schema.RunViewLine{}})
		}
		out[i].Count++
		if len(out[i].Lines) < maxLines {
			out[i].Lines = append(out[i].Lines, schema.RunViewLine{Seq: int(e.Seq), Event: metrics.Clean(string(e.Name)), Time: e.Time})
		}
	}
	return out
}

// unplacedUsage is the usage of the session lines the view shows on no row: of a name runmap places nowhere, and of a
// line that has no run of its name to join. The placed usage plus this is the ledger's.
func (b *builder) unplacedUsage() *schema.RunViewUsage {
	var u *schema.RunViewUsage
	for _, l := range b.runs.spent {
		if !l.placed || b.m.Place(l.name).Kind == runmap.KindNone {
			u = addUse(u, l.usage)
		}
	}
	return u
}

// note is text from the run on one line, cleaned with metrics.Clean and cut at 2,000 bytes.
func note(s string) string {
	s = metrics.Clean(s)
	if len(s) <= maxNote {
		return s
	}
	cut := maxNote
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// all is the nodes and every node of their bodies, at any depth, in the graph's order.
func all(nodes []schema.Node) []schema.Node {
	var out []schema.Node
	for _, n := range nodes {
		out = append(out, n)
		out = append(out, all(n.Body)...)
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }
