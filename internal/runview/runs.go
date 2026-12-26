package runview

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
)

// The results of a run of a name (spec §3.4, "The runs of a name").
const (
	resFinished    = "finished"
	resFailed      = "failed"
	resRetried     = "retried"
	resStopped     = "stopped"
	resInterrupted = "interrupted"
	resRunning     = "running"
	resSkipped     = "skipped"
	resApproved    = "approved"
	resRejected    = "rejected"
	resPassed      = "passed"
	resWaiting     = "waiting"
	resGaveUp      = "gave-up"
	resSentBack    = "sent-back"
)

// span is one run of a name: from its start line to its end line. A run no line ended is open: it ends at the run's
// last line, and it still runs (it has a since) when the run counts on.
type span struct {
	attempt int
	at      int // the index of its start line, which orders the runs of a node
	start   time.Time
	end     time.Time
	open    bool
	result  string
	note    string
	parted  bool                 // of a wait: it is one between two parts of a plan
	role    string               // the role of a session's node_started
	usage   *schema.RunViewUsage // what the run's session used; nil when its lines carry none
}

// time is the span's time up to the run's last line: on says whether the run counts on, and last is its last line.
func (s *span) time(on bool, last time.Time) schema.RunViewTime {
	t := schema.RunViewTime{MS: max(s.end.Sub(s.start), 0).Milliseconds()}
	if s.open && on {
		since := last
		t.Since = &since
	}
	return t
}

// runs is the runs of every name of the ledger, by the row of the table that makes them.
type runs struct {
	session    map[string][]*span // a session, or a node Odin runs, and a node skipped for its when
	wait       map[string][]*span // a gate, or a loop that gave up and waits
	loop       map[string][]*span // a loop, by its attempts
	fanout     map[string][]*span // a fanout, by its node id
	rejections map[string]int     // gate_rejected lines, by name
	returns    map[string]int     // node_returned lines, by name
	checks     map[string]string  // the result of the last check_result, by name
	check      map[string][]*span // a loop's check_result lines, each a run that ends at its line, by the loop's name
	spent      []spentLine        // the ledger's session lines that carry usage, each once
}

// spentLine is a session line that carries usage, and whether it was added to the usage of a run of its name.
type spentLine struct {
	name   string
	usage  *schema.RunViewUsage
	placed bool
}

// stopLines end every session, loop and fanout run open when they come.
var stopLines = []gungnir.EventName{gungnir.EventRunFailed, gungnir.EventRunPaused, gungnir.EventRunResumed, gungnir.EventRunStarted}

// notLoopLines are the lines of a loop's name that start no run of the loop: its waits and its returns.
var notLoopLines = []gungnir.EventName{gungnir.EventGatePending, gungnir.EventGateApproved, gungnir.EventGateRejected,
	gungnir.EventGateAutoPassed, gungnir.EventNodeReturned}

// count splits the lines of each name into runs. fanoutOf gives the fanout a name is placed on (the fanout, an item or
// a shell of it), or "", and whether a line of the name begins a run of the fanout: a shell's does not. loopOf gives
// the loop a name is placed on (the loop, its implementer's session or a reviewer's), or "", with the loop's attempt in
// run.json. The runs still open at the end are closed by close.
func count(events []gungnir.Event, fanoutOf func(string) (string, bool), loopOf func(string) (string, int)) *runs {
	r := &runs{session: map[string][]*span{}, wait: map[string][]*span{}, loop: map[string][]*span{}, fanout: map[string][]*span{},
		rejections: map[string]int{}, returns: map[string]int{}, checks: map[string]string{}, check: map[string][]*span{}}
	session, wait, loop, fanout := map[string]*span{}, map[string]*span{}, map[string]*span{}, map[string]*span{}
	lastAttempt := map[string]int{} // the attempt of each loop's last loop_attempt line so far
	end := func(open map[string]*span, name string, e gungnir.Event, result, note string) {
		if s := open[name]; s != nil {
			s.end, s.open, s.result, s.note = e.Time, false, result, note
			delete(open, name)
		}
	}
	begin := func(all map[string][]*span, open map[string]*span, name string, i int, e gungnir.Event) *span {
		s := &span{attempt: e.Attempt, at: i, start: e.Time, open: true}
		all[name] = append(all[name], s)
		if open != nil {
			open[name] = s
		}
		return s
	}
	closed := func(all map[string][]*span, name string, i int, e gungnir.Event, result, note string) {
		all[name] = append(all[name], &span{attempt: e.Attempt, at: i, start: e.Time, end: e.Time, result: result, note: note})
	}

	seen := map[int64]bool{} // the seq of each line that carried usage: a line the reader gets again counts once
	for i, e := range events {
		name := e.Node
		if u := usageOf(e); u != nil && !(e.Seq > 0 && seen[e.Seq]) {
			seen[e.Seq] = true
			// The session's run is the one open at its end line, or the last of the name when a stop line ended it.
			s := session[name]
			if s == nil {
				s = lastOf(r.session[name])
			}
			if s != nil {
				s.usage = addUse(s.usage, u)
			}
			r.spent = append(r.spent, spentLine{name: name, usage: u, placed: s != nil})
		}
		if slices.Contains(stopLines, e.Name) {
			if e.Name == gungnir.EventRunFailed && name != "" {
				end(fanout, name, e, resFailed, e.Result) // a run_failed that names a fanout
			}
			if e.Name == gungnir.EventRunResumed { // ygg run retry ends a wait between two parts
				for _, n := range sortedKeys(wait) {
					if wait[n].parted {
						end(wait, n, e, resStopped, "")
					}
				}
			}
			for _, open := range []map[string]*span{session, loop, fanout} {
				for _, n := range sortedKeys(open) {
					end(open, n, e, resStopped, "")
				}
			}
			continue
		}
		if name == "" {
			continue
		}
		// Ruling 6: a loop with no open run starts one at a line of the loop or of its sessions. A resume in the
		// ladder writes no loop_attempt line, so the rest of the attempt is a run with the attempt of the loop's last
		// loop_attempt line before it; with none, the attempt of run.json. A known limit: a line of the loop's name
		// that the engine wrote after its passed line would open a run with no end.
		if l, attempt := loopOf(name); l != "" && loop[l] == nil && !slices.Contains(notLoopLines, e.Name) &&
			!(e.Name == gungnir.EventLoopAttempt && e.Result != "passed") {
			if a, ok := lastAttempt[l]; ok {
				attempt = a
			} else if attempt == 0 {
				attempt = e.Attempt
			}
			begin(r.loop, loop, l, i, e).attempt = attempt
		}
		if e.Name == gungnir.EventLoopAttempt {
			lastAttempt[name] = e.Attempt
		}
		switch e.Name {
		case gungnir.EventNodeStarted:
			end(session, name, e, resRetried, "")
			begin(r.session, session, name, i, e).role = e.Role
		case gungnir.EventNodeFinished, gungnir.EventDocsPublished, gungnir.EventTasksReady:
			// A publish node ends with docs_published and a tasks node with tasks_ready: the two node kinds Odin runs
			// whose end line is not node_finished. A node skipped for its when has a node_finished with no attempt,
			// whose result the engine's skip starts with "skipped:".
			if e.Name == gungnir.EventNodeFinished && e.Attempt == 0 && strings.HasPrefix(e.Result, "skipped:") {
				closed(r.session, name, i, e, resSkipped, e.Result)
			} else if s := session[name]; s != nil && s.attempt == e.Attempt {
				end(session, name, e, resFinished, e.Result)
			}
		case gungnir.EventNodeFailed:
			if s := session[name]; s != nil && s.attempt == e.Attempt {
				end(session, name, e, resFailed, e.Result)
			}
		case gungnir.EventGatePending:
			end(wait, name, e, resStopped, "") // a wait no decision ended: a gate_pending does not come twice
			w := begin(r.wait, wait, name, i, e)
			w.note, w.parted = e.Note, e.Gate == string(gungnir.GatePartDone)
		case gungnir.EventGateApproved:
			end(wait, name, e, resApproved, decisionWords(e.Note))
		case gungnir.EventGateRejected:
			end(wait, name, e, resRejected, decisionWords(e.Note))
			r.rejections[name]++
		case gungnir.EventGateAutoPassed:
			closed(r.wait, name, i, e, resPassed, e.Note)
		case gungnir.EventLoopAttempt:
			s := loop[name]
			switch {
			case e.Result == "passed":
				end(loop, name, e, resPassed, e.Result)
			case s == nil:
				begin(r.loop, loop, name, i, e)
			case e.Attempt > s.attempt:
				end(loop, name, e, resSentBack, e.Result)
				begin(r.loop, loop, name, i, e)
			}
		case gungnir.EventEscalation:
			end(loop, name, e, resGaveUp, e.Result)
		case gungnir.EventNodeReturned:
			r.returns[name]++
		case gungnir.EventCheckResult:
			r.checks[name] = e.Result
			// A check of the loop itself (not of a fanout, an item or a reviewer) is a run of the loop's checks.
			if l, _ := loopOf(name); l == name {
				result := resFailed
				if strings.HasSuffix(e.Result, ": exit 0") {
					result = resFinished
				}
				d := time.Duration(e.DurationMS) * time.Millisecond
				r.check[name] = append(r.check[name], &span{attempt: e.Attempt, at: i, start: e.Time.Add(-d), end: e.Time, result: result, note: e.Result})
			}
		}
		// A shell's line joins the fanout's run that is open, and begins none: the node of the outline draws the shells
		// inside its own session, before ui-recipes and before the fanout runs (engine verifyOutline).
		if f, begins := fanoutOf(name); f != "" && (begins || fanout[f] != nil) {
			s := fanout[f]
			if s == nil {
				s = begin(r.fanout, fanout, f, i, e)
			}
			if e.Name == gungnir.EventNodeFinished && name == f {
				if s.attempt == 0 {
					s.attempt = e.Attempt
				}
				end(fanout, f, e, resFinished, e.Result)
			}
		}
	}
	return r
}

// decisionWords is the note of a gate's decision in the decision's own words. The engine writes what a person gave as
// the decisions file, ygg.decisions/v1 as one line of JSON (engine noteOf): the words are its reason, then each
// decision, "decision <id>: <text>", then each answer, "answer to <question>: <text>", joined with " · ". A note that
// is not such a file is its own words.
func decisionWords(raw string) string {
	if !strings.HasPrefix(raw, "{") {
		return raw
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	var d schema.Decisions
	if err := dec.Decode(&d); err != nil || dec.More() {
		return raw
	}
	var words []string
	if d.Reason != "" {
		words = append(words, d.Reason)
	}
	for _, x := range d.Decisions {
		words = append(words, "decision "+x.ID+": "+x.Text)
	}
	for _, a := range d.Answers {
		words = append(words, "answer to "+a.Question+": "+a.Text)
	}
	if len(words) == 0 {
		return raw
	}
	return strings.Join(words, " · ")
}

// close ends the runs no line ended at the run's last line: a wait is waiting. A session's run, or a run of a node Odin
// runs, is running when the run's state is running or unknown (live), and interrupted when it is not (ruling 7): no
// process runs a session while the run waits for a person or is paused. A loop's or a fanout's run is running while
// the run counts on (on), and interrupted when it does not: a loop or a fanout is still under way while the run waits.
// Whether a time still runs is the rule of "counts on", in span.time.
func (r *runs) close(live, on bool, last time.Time) {
	result := func(running bool) string {
		if running {
			return resRunning
		}
		return resInterrupted
	}
	shut := func(all map[string][]*span, result string) {
		for _, spans := range all {
			for _, s := range spans {
				if s.open {
					s.end, s.result = last, result
				}
			}
		}
	}
	shut(r.session, result(live))
	shut(r.loop, result(on))
	shut(r.fanout, result(on))
	shut(r.wait, resWaiting)
}

// foreachRun is the run of a foreach (spec §3.4): from the first task_started of a task of the run to the last
// task_done or task_blocked of them, when no task is to do or doing; else it has no end. It is nil before any task
// started.
func foreachRun(events []gungnir.Event, features []schema.FeatureRecord, last time.Time) *span {
	slugs := map[string]bool{}
	finished := true
	for _, f := range features {
		slugs[f.Slug()] = true
		if f.Status == schema.TaskTodo || f.Status == schema.TaskDoing {
			finished = false
		}
	}
	var s *span
	var ended *gungnir.Event
	for i, e := range events {
		if e.Task == "" || !slugs[e.Task] {
			continue
		}
		switch e.Name {
		case gungnir.EventTaskStarted:
			if s == nil {
				s = &span{attempt: e.Attempt, at: i, start: e.Time, open: true}
			}
		case gungnir.EventTaskDone, gungnir.EventTaskBlocked:
			ended = &events[i]
		}
	}
	if s == nil {
		return nil
	}
	if finished && ended != nil {
		s.end, s.open, s.result, s.note = ended.Time, false, resFinished, ended.Result
		return s
	}
	s.end = last
	return s
}

// taskTime is a task's time: from its first task_started to its last task_done or task_blocked. It still runs while
// the task is doing and the run counts on; a task doing in a run that does not count on ends at the run's last line.
func taskTime(events []gungnir.Event, f schema.FeatureRecord, on bool, last time.Time) schema.RunViewTime {
	slug := f.Slug()
	var start, end time.Time
	for _, e := range events {
		if e.Task != slug {
			continue
		}
		switch e.Name {
		case gungnir.EventTaskStarted:
			if start.IsZero() {
				start = e.Time
			}
		case gungnir.EventTaskDone, gungnir.EventTaskBlocked:
			end = e.Time
		}
	}
	if start.IsZero() {
		return schema.RunViewTime{}
	}
	if f.Status == schema.TaskDoing {
		s := &span{start: start, end: last, open: true}
		return s.time(on, last)
	}
	if end.Before(start) {
		return schema.RunViewTime{}
	}
	return schema.RunViewTime{MS: end.Sub(start).Milliseconds()}
}

// sum is the time of several runs: the sum of their times, still running when one of them still runs.
func sum(spans []*span, on bool, last time.Time) schema.RunViewTime {
	var t schema.RunViewTime
	for _, s := range spans {
		st := s.time(on, last)
		t.MS += st.MS
		if st.Since != nil {
			t.Since = st.Since
		}
	}
	return t
}

// viewRuns gives the runs as the view writes them, each note cleaned and cut, each with the usage of its session.
func viewRuns(spans []*span, on bool, last time.Time) []schema.RunViewRun {
	out := []schema.RunViewRun{}
	for _, s := range spans {
		out = append(out, schema.RunViewRun{Attempt: s.attempt, Start: s.start, Time: s.time(on, last), Result: s.result, Note: note(s.note),
			Usage: copyUse(s.usage)})
	}
	return out
}

// usageOf is the usage of a ledger line that records one session, or nil. It is metrics' rule (SessionUsage), so a
// run's lines add up to what ygg view metrics says; the run's own totals (run_finished, run_paused, run_failed) repeat the
// sessions and carry none. A session of a local model bills nothing, and says so in local_sessions. A session
// that spent nothing writes no usage fields: it is no usage. Metrics' unpriced sessions have no field in the view.
func usageOf(e gungnir.Event) *schema.RunViewUsage {
	m, ok := metrics.SessionUsage(e)
	if !ok {
		return nil
	}
	return &schema.RunViewUsage{
		Usage: gungnir.Usage{InTok: m.InTok, OutTok: m.OutTok, CacheTok: m.CacheTok, Turns: m.Turns, Compactions: m.Compactions,
			CostUSD: m.CostUSD, CostEstimated: e.CostEstimated, BilledUSD: m.BilledUSD},
		Sessions: m.Sessions, LocalSessions: m.LocalSessions,
	}
}

// addUse is the sum of two usages, nil when both are nil. The sum is estimated when either part is.
func addUse(a, b *schema.RunViewUsage) *schema.RunViewUsage {
	switch {
	case a == nil:
		return copyUse(b)
	case b == nil:
		return copyUse(a)
	}
	return &schema.RunViewUsage{Usage: a.Add(b.Usage), Sessions: a.Sessions + b.Sessions, LocalSessions: a.LocalSessions + b.LocalSessions}
}

// copyUse is a copy of u, so that no two rows of the view share one.
func copyUse(u *schema.RunViewUsage) *schema.RunViewUsage {
	if u == nil {
		return nil
	}
	c := *u
	return &c
}

// usageOfRuns is the usage of several runs: the sum of their sessions', nil when none has one.
func usageOfRuns(spans []*span) *schema.RunViewUsage {
	var u *schema.RunViewUsage
	for _, s := range spans {
		u = addUse(u, s.usage)
	}
	return u
}

// firstLast is the start of the first run, and the end of the last run when it has ended.
func firstLast(spans []*span, on bool) (first, last *time.Time) {
	if len(spans) == 0 {
		return nil, nil
	}
	f := spans[0].start
	first = &f
	if l := spans[len(spans)-1]; !(l.open && on) {
		e := l.end
		last = &e
	}
	return first, last
}

// merged is the runs of several rows of one node, in the order of their start lines.
func merged(lists ...[]*span) []*span {
	var out []*span
	for _, l := range lists {
		out = append(out, l...)
	}
	slices.SortStableFunc(out, func(a, b *span) int { return a.at - b.at })
	return out
}

// lastOf is the last of the runs, or nil.
func lastOf(spans []*span) *span {
	if len(spans) == 0 {
		return nil
	}
	return spans[len(spans)-1]
}

// countsOn says whether a run in the state counts on (spec §3.4): its times still run.
func countsOn(state string) bool {
	return state == string(run.StatusRunning) || state == string(run.StatusStopped) || state == string(run.StatusPaused) || state == "unknown"
}
