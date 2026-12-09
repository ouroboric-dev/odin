// Package runview is the run's model of the graph editor (spec §3.4 and §3.5 of its watch slice): it reads one run's
// folder and gives the typed document ygg.run-view/v1 that the page draws on the map of the pack the run pinned. It
// writes nothing, and takes no lock.
//
// Build reads; view makes the document from what Build read, and reads nothing, so each rule is tested on hand-made
// lines.
package runview

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/graphmap"
	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runmap"
)

// The limits of a read (spec §3.7).
const (
	maxLedger = 64 << 20 // the ledger, in all
	maxLine   = 1 << 20  // one line of it; a longer line is unreadable
	maxNote   = 2000     // a note, in bytes, once cleaned
	maxLines  = 50       // the lines of a name with no place that the view lists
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

// Build reads the run in dir, a folder of .factory/runs, and gives its view (spec §3.4, §3.5).
func Build(dir string) (*schema.RunView, error) {
	st, err := run.LoadState(dir)
	if err != nil {
		return nil, err
	}
	events, led, err := readLedger(filepath.Join(dir, "ledger.jsonl"))
	if err != nil {
		return nil, err
	}
	pack, g := readPack(st)
	in := input{state: st, events: events, ledger: led, pack: pack, graph: g, lock: "unknown"}
	if held, known := lock.HeldOrUnknown(filepath.Join(dir, "lock")); known && held {
		in.lock = "held"
	} else if known {
		in.lock = "free"
	}
	v := view(in)
	if w := v.Waiting; w != nil && w.File != "" {
		w.Text, w.Error = gateText(dir, w.File)
	}
	return v, nil
}

// input is what the view is made of: what Build read.
type input struct {
	state  *run.State
	events []gungnir.Event
	ledger schema.RunViewLedger
	lock   string             // held, free or unknown
	pack   schema.RunViewPack // its state and error
	graph  *schema.Graph      // the pinned pack's graph; nil when the pack is missing or refused
}

// view makes the run's view from what Build read. It reads nothing.
func view(in input) *schema.RunView {
	st := in.state
	g := in.graph
	if g == nil {
		g = &schema.Graph{}
	}
	b := &builder{st: st, g: g, m: runmap.New(g, st), events: in.events, states: map[runmap.Place]string{}}
	b.walk = b.m.Walk()
	b.state = runState(st.Status, in.lock)
	b.on = countsOn(b.state)
	if len(in.events) > 0 {
		b.last = in.events[len(in.events)-1].Time
	}
	b.fanouts = map[string]schema.Node{}
	for _, n := range all(g.Nodes) {
		if n.Kind == schema.KindFanout {
			b.fanouts[n.ID] = n
		}
	}
	b.runs = count(in.events, b.fanoutOf, b.loopOfName)
	b.runs.close(b.live(), b.on, b.last)

	v := &schema.RunView{Pack: in.pack, Ledger: in.ledger, Nodes: []schema.RunViewNode{}, Tasks: []schema.RunViewTask{}, Sessions: []schema.RunViewSession{},
		Unplaced: []schema.RunViewUnplaced{}}
	v.Run = b.head(in.lock)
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
	v.Unplaced = b.unplaced()
	return v
}

// builder holds what the rules read while the view is made.
type builder struct {
	st      *run.State
	g       *schema.Graph
	m       *runmap.Map
	walk    []runmap.Step
	events  []gungnir.Event
	runs    *runs
	fanouts map[string]schema.Node // the fanout nodes of the graph, by id
	state   string                 // the run's state
	on      bool                   // the run counts on
	last    time.Time              // the time of the ledger's last line
	states  map[runmap.Place]string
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

// fanoutOf is the fanout a name is placed on: the fanout itself, an item or a shell of it; else "".
func (b *builder) fanoutOf(name string) string {
	p := b.m.Place(name)
	switch p.Kind {
	case runmap.KindItem, runmap.KindShell:
		return p.Node
	case runmap.KindNode:
		if _, ok := b.fanouts[p.Node]; ok {
			return p.Node
		}
	}
	return ""
}

// head is the run's top line.
func (b *builder) head(lockAnswer string) schema.RunViewHead {
	st := b.st
	h := schema.RunViewHead{ID: st.ID, Graph: st.Graph, GraphVersion: st.GraphVersion, Mode: string(st.Mode), Status: string(st.Status),
		State: b.state, Lock: lockAnswer, Created: st.Created, Updated: st.Updated, Usage: st.Usage, Error: note(st.Error), Position: st.Position}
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
		// A reviewer ran in the attempt under way when it finished a session that started in the loop's last run: its
		// sessions' attempts count its own sessions, not the loop's attempts.
		under := -1
		if l := lastOf(attempts); l != nil {
			under = l.at
		}
		// The implementer's session, which has the loop's name, is inside the loop.
		if l := lastOf(b.runs.session[name]); l != nil && (l.result == resRunning || l.result == resInterrupted) {
			members = append(members, l.result)
		}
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

// leaf is the view's node of a reviewer, or of a body node of a fanout (whose state is fixed): its runs are spans.
func (b *builder) leaf(id string, p runmap.Place, spans []*span, steps []int, ran bool, fixed *string) schema.RunViewNode {
	v := schema.RunViewNode{ID: id, Runs: viewRuns(spans, b.on, b.last), Time: sum(spans, b.on, b.last)}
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
			Time: sum(spans, b.on, b.last), Runs: viewRuns(spans, b.on, b.last)}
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
	for _, fe := range all(b.g.Nodes) {
		if fe.Kind != schema.KindForeach {
			continue
		}
		for _, bn := range fe.Body {
			t.Nodes = append(t.Nodes, b.nodes(bn, slug, nil)...)
		}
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
		if n, ok := nodeByID(b.g.Nodes, p.Node); ok && n.Kind == schema.KindLoop {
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
	found := false
	for _, e := range b.events {
		if e.Name == gungnir.EventGatePending && e.Node == st.Pending && st.Pending != "" {
			w.Since, w.File, found = e.Time, e.GateFile, true
		}
	}
	switch {
	case !found:
		w.Error = "no line of the ledger names the gate the run waits at"
	case w.File == "":
		w.Error = "the gate's line names no gate file"
	}
	return w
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

// readLedger reads the ledger at path: each whole line that parses as an event, and the count of those that do not. A
// last line with no line break is still being written, and is not read. No ledger is a ledger with no line.
func readLedger(path string) ([]gungnir.Event, schema.RunViewLedger, error) {
	var led schema.RunViewLedger
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, led, nil
	}
	if err != nil {
		return nil, led, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxLedger+1))
	if err != nil {
		return nil, led, err
	}
	if len(data) > maxLedger {
		return nil, led, fmt.Errorf("the ledger %s is over %d MiB", path, maxLedger>>20)
	}
	if i := bytes.LastIndexByte(data, '\n'); i >= 0 {
		data = data[:i]
	} else {
		data = nil
	}
	var events []gungnir.Event
	if len(data) == 0 {
		return events, led, nil
	}
	for _, l := range bytes.Split(data, []byte("\n")) {
		led.Lines++
		var e gungnir.Event
		if len(l) > maxLine || json.Unmarshal(l, &e) != nil {
			led.Unreadable++
			if led.FirstUnreadable == 0 {
				led.FirstUnreadable = led.Lines
			}
			continue
		}
		events = append(events, e)
	}
	return events, led, nil
}

// readPack reads the pack the run pinned through the graph editor's reader, and says whether it is still the same
// (spec §3.5, §3.7). The graph is nil when the pack is missing or refused.
func readPack(st *run.State) (schema.RunViewPack, *schema.Graph) {
	p := schema.RunViewPack{Name: st.Graph, Version: st.GraphVersion, Dir: st.GraphDir}
	refused := func(err error) (schema.RunViewPack, *schema.Graph) {
		p.State, p.Error = "refused", metrics.Clean(err.Error())
		return p, nil
	}
	missing := func(err error) (schema.RunViewPack, *schema.Graph) {
		p.State, p.Error = "missing", metrics.Clean(err.Error())
		return p, nil
	}
	dir := st.GraphDir
	if !filepath.IsAbs(dir) {
		return refused(fmt.Errorf("graph_dir %q is not an absolute path", dir))
	}
	info, err := os.Lstat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return missing(err)
	case err != nil:
		return refused(err)
	case info.Mode()&fs.ModeSymlink != 0:
		return refused(fmt.Errorf("%s is a symbolic link: the graph editor reads only a folder of the pack", dir))
	case !info.IsDir():
		return refused(fmt.Errorf("%s is not a folder", dir))
	}
	if _, err := os.Lstat(filepath.Join(dir, "pack.yaml")); errors.Is(err, fs.ErrNotExist) {
		return missing(err)
	}
	pack, text, err := graphmap.GraphText(dir)
	if err != nil {
		return refused(err)
	}
	g, err := schema.ParseGraph(filepath.Join(dir, pack.Graph), text)
	if err != nil {
		return refused(err)
	}
	gv, err := graphmap.Build(dir)
	if err != nil {
		return refused(err)
	}
	if !gv.Verdict.Contract.OK {
		return refused(errors.New(gv.Verdict.Contract.Refusal))
	}
	var changed []string
	if pack.Version != st.GraphVersion {
		changed = append(changed, fmt.Sprintf("the pack's version is %s; the run pinned %s", pack.Version, st.GraphVersion))
	}
	if sum := sha256.Sum256(text); hex.EncodeToString(sum[:]) != st.GraphSHA256 {
		changed = append(changed, fmt.Sprintf("its graph file %s is not the one the run pinned", pack.Graph))
	}
	p.State = "same"
	if len(changed) > 0 {
		p.State, p.Error = "changed", metrics.Clean(strings.Join(changed, "; "))
	}
	return p, g
}

// gateText reads the gate file the run waits at: a file of the run's gates folder, at most 1 MiB, with no link on its
// path, as UTF-8 text. It gives the text, or why there is none.
func gateText(dir, file string) (text, why string) {
	rel := filepath.Clean(filepath.FromSlash(file))
	if !filepath.IsLocal(rel) || !strings.HasPrefix(rel, "gates"+string(filepath.Separator)) {
		return "", metrics.Clean(fmt.Sprintf("the gate file %s is not a file of the run's gates folder", file))
	}
	b, err := graphmap.ReadFile(dir, rel, "run")
	if err != nil {
		return "", metrics.Clean(err.Error())
	}
	if !utf8.Valid(b) {
		return "", metrics.Clean(fmt.Sprintf("the gate file %s is not UTF-8 text", file))
	}
	return string(b), ""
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

// nodeByID is the node of the graph with the id, at any depth.
func nodeByID(nodes []schema.Node, id string) (schema.Node, bool) {
	for _, n := range all(nodes) {
		if n.ID == id {
			return n, true
		}
	}
	return schema.Node{}, false
}

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }
