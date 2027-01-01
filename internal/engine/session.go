package engine

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
)

// sessionSpec says what one agent session is. key names its ledger lines, its transcripts and its
// script: a node's id, or the session key of a loop's reviewer.
type sessionSpec struct {
	key    string
	step   string // the step of the graph that the session belongs to (stepOf), which says who runs it and where
	role   string
	repo   string
	text   string          // the whole prompt
	output schema.Contract // the contract of the document the session hands back; empty for none
	// verify, when set, holds an output that is valid for its contract to what only this run knows; what it refuses
	// is asked for once more, as an output that breaks its contract is. again says the output is the one of the
	// session that was asked once more: what verify refuses then fails the node. An error that is a *verifyStop is no
	// refusal of the output: no session is asked again for it, and the node ends with the error it holds.
	verify    func(raw []byte, again bool) error
	readOnly  bool
	before    string // a read-only session's snapshot of the leaf before it ran
	maxTurns  int
	maxTokens int
	timeout   time.Duration
	// images are the PNG files, relative to the leaf, that the session's first message carries, in order.
	images []string
	// reviewer, when set, is the loop's reviewer the session is: it runs in that reviewer's own sandbox on the leaf,
	// read-only (run.ReviewRunner), not in the leaf's.
	reviewer string
	// others, when set, says whether a path of the leaf is a file Odin wrote for another session that runs beside this
	// one (another reviewer's input): a read-only session's check leaves it out, and nothing else.
	others func(path string) bool
	// scratch, when set, is the workspace a scratch agent works in, in place of a leaf: the session runs
	// there, in the scratch sandbox of key, and a try that failed starts again from reseed's fresh copy.
	scratch string
	reseed  func() error
	// repair says the session asks again for the answer of the session before it, which did the work: a try that
	// fails for a reason that is not the agent's is retried on that work, which is not set aside.
	repair bool
	// note, when set, is the note of the node_started line of each try: what the session is given that the ledger names.
	note string
	// started, when set, runs once, when the first try starts: after the meter let it, so a stop for
	// a cap or a quota before the session logs nothing that says it started (review I5).
	started func() error
}

// stepOf is the name of the step of the graph that a session belongs to (run.Step): the session of node n, or of its
// reviewer rv, with the extra values extra. A task's copy of a node has the task before the node's id (plan.Expand), and
// the session of a screen has the screen after it (sessionKey).
func stepOf(n schema.Node, rv *schema.Reviewer, extra map[string]string) string {
	if n.Task != "" {
		n.ID = strings.TrimPrefix(n.ID, n.Task+"-")
	}
	if screen := extra[extraScreen]; screen != "" {
		n.ID = strings.TrimSuffix(n.ID, "-"+screen)
	}
	if rv != nil {
		return n.SessionKey(*rv)
	}
	return n.ID
}

// startSession counts a new session under key and saves it before the session runs, so a session
// that is interrupted still counts. A retry after a transient failure is a session of its own.
func startSession(r *run.Run, key string) (int, error) {
	r.State.Attempts[key]++
	return r.State.Attempts[key], r.Save()
}

// session runs one agent session the way spec §12 says. A budget cap that is reached stops it before
// it starts. What the session used is counted whether it succeeded or not (backlog B-019, B-020), in
// the day's journal and the run's usage. A failure that is not the agent's, a 429 or a crash at start,
// is retried with a backoff, not as a loop attempt. It returns the result of the session that
// succeeded and the ledger event for it, which the caller completes and logs. Any error is one of
// jormungandr's: a cap, a used-up quota, retries that ran out, an agent failure, or an infrastructure
// failure; or an error of Odin's own. A session with a contract that reached its turn cap without handing
// back its output is a *turnLimit, an agent failure that is not logged here: it returns the session's result,
// whose output holds its notes, and its event, and sessionWithOutput logs it.
func session(ctx context.Context, r *run.Run, sp sessionSpec) (gungnir.Result, gungnir.Event, error) {
	st, ok := r.Setup.Step(sp.step)
	if !ok { // an error of Odin's own
		return gungnir.Result{}, gungnir.Event{}, fmt.Errorf("the session %s is of the step %q, which the graph lacks", sp.key, sp.step)
	}
	var fatal error // an error of Odin's own, or a cap found at the try, which must never read as a failure of the agent
	var done gungnir.Event
	capped := 0         // the turn cap of a try that reached it without handing back its output
	var cappedErr error // and the error that try ended with, when it reported its turn limit as one
	meter := r.Meter()
	retrier := jormungandr.Retrier{Backoff: r.Setup.Backoff, Meter: meter, Sleep: backoffSleep(ctx, r),
		OnRetry: func(try int, wait time.Duration, why string) error {
			// The failed try may have left half its work in the leaf: the retry starts from the checkpoint. A repair
			// session's leaf holds the work of the session it repairs, which is not yet checkpointed: it stays.
			if !sp.repair {
				if err := setAside(ctx, r, sp); err != nil {
					return err
				}
			}
			if r.Say != nil {
				r.Say(fmt.Sprintf("the session %s failed for a reason that is not the agent's: %s. ygg tries it again in %s (try %d of %d)",
					sp.key, strings.TrimSuffix(metrics.Clean(why), "."), wait, try+1, r.Setup.Backoff.Retries+1))
			}
			return r.Log(gungnir.Event{Name: gungnir.EventRetry, Node: sp.key, Attempt: r.State.Attempts[sp.key],
				Note: fmt.Sprintf("try %d failed for a reason that is not the agent's; it runs again in %s: %s", try, wait, why)})
		}}
	res, err := retrier.Do(ctx, func(ctx context.Context, try int) (gungnir.Result, error) {
		capped, cappedErr = 0, nil
		stop := func(err error) (gungnir.Result, error) {
			fatal = err
			return gungnir.Result{}, &gungnir.SessionError{Kind: gungnir.FailureInfra, Err: err}
		}
		if sp.started != nil {
			if err := sp.started(); err != nil {
				return stop(err)
			}
			sp.started = nil
		}
		// The caps may have no turn left though the meter let this try start: another run can spend the
		// day's last turns in between. The session then does not start, rather than run with no bound
		// (review M3); the cap reaches the caller as it is, as a cap the meter found would.
		left, hit := meter.RemainingTurns()
		share := sharedTurns(ctx)
		for hit == nil && share != nil && left-share.held < 1 {
			// The sessions beside it hold every turn the caps allow: it waits, with the lock let go, until one ends.
			share.freed.Wait()
			left, hit = meter.RemainingTurns()
		}
		if hit != nil {
			return stop(hit)
		}
		// The prompt names the turns this try is given, which only the try knows (withTurnBudget). Beside other
		// sessions, it is its part of what they do not hold, and it holds it from here, before the lock is let go.
		turns := turnsFor(sp.maxTurns, left)
		if share != nil {
			turns = turnsFor(sp.maxTurns, share.part(left))
			share.hold(turns)
			defer share.free(turns) // the lock is held again on every way out of the try
		}
		attempt, err := startSession(r, sp.key)
		if err != nil {
			return stop(err)
		}
		ev := gungnir.Event{Node: sp.key, Attempt: attempt, Role: sp.role, Adapter: st.Choice.Agent, Model: st.Choice.Model}
		if st.Endpoint != "" { // the place is whole or absent, and never an address
			paid := r.Setup.Paid(st)
			ev.Endpoint, ev.EndpointModel, ev.Paid = st.Endpoint, st.SentModel(), &paid
		}
		begin := ev
		begin.Name, begin.Note = gungnir.EventNodeStarted, sp.note
		if err := r.Log(begin); err != nil {
			return stop(err)
		}
		var runner gungnir.Runner
		workdir := r.RepoDir(sp.repo)
		switch {
		case sp.scratch != "":
			runner, err = r.ScratchRunner(ctx, sp.key, sp.step)
			workdir = sp.scratch
		case sp.reviewer != "":
			runner, err = r.ReviewRunner(ctx, sp.repo, sp.reviewer, func(up func()) { startAlone(ctx, up) })
		default:
			runner, err = r.Runner(ctx, sp.repo)
		}
		if err != nil {
			// A sandbox that won't start is not a failure of the agent, and is not retried here (spec §12).
			return stop(sandboxStart(err))
		}
		task := gungnir.Task{Role: sp.role, Node: sp.key, Attempt: attempt, Prompt: withTurnBudget(sp.text, sp.maxTurns, turns), Workdir: workdir,
			Model: st.SentModel(), ReadOnly: sp.readOnly, MaxTurns: turns, MaxTokens: sp.maxTokens, Timeout: sp.timeout,
			TranscriptDir: filepath.Join(r.Dir, "transcripts"), Output: string(sp.output), Images: sp.images, Sandbox: runner}
		gs, gerr := beginCounted(ctx, r, sp)
		if gerr != nil {
			return stop(gerr)
		}
		actx, cancel := ctx, context.CancelFunc(func() {})
		if task.Timeout > 0 {
			actx, cancel = context.WithTimeout(ctx, task.Timeout)
		}
		tctx, live := actx, context.CancelFunc(func() {})
		if gs != nil {
			task.Gateway = gs.Gateway()
		}
		if r.Gateway != nil { // a rejected token ends every live session, also one of a role that needs no gateway
			actx, live = untilLost(actx, r.Gateway, sp.step, gs)
		}
		began := time.Now()
		var res gungnir.Result
		var runErr error
		var report gateway.Report
		var atCap bool
		ended := sayAtInterrupt(ctx, r)
		released(ctx, func() { // a parallel fanout's other sessions go on
			res, runErr = r.Setup.Agents[sp.step].Run(actx, task)
			atCap = atItsCap(tctx, res, runErr)
			if gs != nil {
				report = gs.Finish(context.WithoutCancel(ctx))
				select {
				case <-r.Gateway.Rejected(): // the token is rejected for every session, whichever it was reported for
					report.Rejected = true
				default:
				}
			}
		})
		ended()
		live()
		cancel()
		if gs != nil {
			res, runErr, report = withoutPlaceholder(gs.Gateway().Placeholder, res, runErr, report)
		}
		var spent gungnir.Usage
		var se *gungnir.SessionError
		switch {
		case runErr == nil:
			if verr := res.Validate(); verr != nil {
				// Only a well-formed result's usage counts; a malformed one is never trusted.
				res, runErr = gungnir.Result{}, fmt.Errorf("the agent's result is malformed: %w", verr)
			} else {
				spent = res.Usage
			}
		case errors.As(runErr, &se):
			spent = se.Usage
		}
		spent = withCost(r.Setup, st, spent, report)
		if err := sayUnseen(r, st, sp.key, report); err != nil {
			return stop(err)
		}
		if err := r.Spend(sp.key, spent); err != nil {
			// The journal can't record the spend, so the run stops at budget-cap (review I4). The leaf goes
			// back to its checkpoint first, as for a retry, so a resume or an approval doesn't refuse it as
			// changed while the run waited.
			if _, ok := jormungandr.IsCap(err); ok {
				from := len(r.Saved)
				if serr := setAside(ctx, r, sp); serr != nil {
					return stop(serr)
				}
				r.SetAside = slices.Clone(r.Saved[from:]) // this set-aside's notes only, for the gate
			}
			return stop(err)
		}
		if err := warnBudget(r, sp.key); err != nil {
			return stop(err)
		}
		// A session that the operator interrupted is not judged.
		if gs != nil && ctx.Err() == nil {
			res, runErr = judgeAt(st, r, res, runErr, report, atCap, try > r.Setup.Backoff.Retries)
			gatewayWarnings(r, st, report, runErr == nil && res.Status != gungnir.StatusFailed)
		} else if r.Gateway != nil && ctx.Err() == nil {
			select {
			case <-r.Gateway.Rejected():
				res, runErr = judge(r, res, runErr, gateway.Report{Rejected: true}, false, false)
			default:
			}
		}
		res, runErr = withoutAddress(r.Setup, st, res, runErr)
		ev = ev.WithUsage(spent)
		ev.DurationMS = time.Since(began).Milliseconds()
		if runErr == nil {
			ev.CLIVersion = res.CLIVersion
		}
		kind, _ := jormungandr.Classify(res, runErr)
		if kind == gungnir.FailureTurnLimit && sp.output != "" {
			// An output not handed back: sessionWithOutput logs it, as output_refused or as the node failed.
			done, capped, cappedErr = ev, turns, runErr
			return res, runErr
		}
		if kind != "" {
			if err := r.Log(failedEvent(ev, res, runErr)); err != nil {
				return stop(err)
			}
			return res, runErr
		}
		done = ev
		return res, nil
	})
	if fatal != nil {
		return gungnir.Result{}, gungnir.Event{}, fatal
	}
	if capped > 0 {
		var af *jormungandr.AgentFailure
		if errors.As(err, &af) {
			return res, done, &turnLimit{AgentFailure: af, turns: capped}
		}
		// The run was interrupted as the session came back capped: no repair follows, so the session is logged here,
		// as any failed one is, and its usage stays in the ledger as in run.json.
		if lerr := r.Log(failedEvent(done, res, cappedErr)); lerr != nil {
			return gungnir.Result{}, gungnir.Event{}, errors.Join(err, lerr)
		}
		return res, gungnir.Event{}, err
	}
	return res, done, err
}

// failedEvent is ev, the event of a session that failed, as its node_failed line: what the agent reported, or the
// error the session ended with.
func failedEvent(ev gungnir.Event, res gungnir.Result, runErr error) gungnir.Event {
	ev.Name, ev.Result = gungnir.EventNodeFailed, fmt.Sprintf("the agent reported %s: %s", res.Status, res.Summary)
	if runErr != nil {
		ev.Result = runErr.Error()
	}
	return ev
}

// turnLimit is a session with a contract that reached its turn cap, turns, without handing back its output: an
// agent failure, which sessionWithOutput asks once more for the output of, with the session's notes (B-207).
type turnLimit struct {
	*jormungandr.AgentFailure
	turns int
}

func (e *turnLimit) Unwrap() error { return e.AgentFailure }

// setAside puts the session's leaf back to its checkpoint, what the session left saved or discarded
// as DiscardWork says. A read-only session's leaf is compared first: the reset would hide what it
// changed (review I1).
func setAside(ctx context.Context, r *run.Run, sp sessionSpec) error {
	if sp.scratch != "" {
		return sp.reseed() // a workspace holds nothing worth keeping: a try starts from a fresh one
	}
	if sp.readOnly {
		if err := readOnly(context.WithoutCancel(ctx), r, sp.repo, sp.role, sp.before, sp.others); err != nil {
			return err
		}
	}
	if _, ok := r.State.Leaves[sp.repo]; ok {
		return r.DiscardWork(ctx, sp.repo)
	}
	return nil
}

// turnsFor bounds a session's turns by what the caps still allow, so one session can't run far past
// a cap that is checked only between sessions. left is above zero, since a session the caps leave no
// turn for does not start, so the bound is never 0, which a gungnir.Task reads as the adapter's own
// limit.
func turnsFor(node int, left int64) int {
	if node > 0 && int64(node) <= left {
		return node
	}
	return int(min(left, 1<<30))
}

// nodeError turns the error of a session into what the engine does with it, for a node that is not
// in a loop: a budget cap that is reached is a hard stop at budget-cap, a provider that takes no more requests pauses the run,
// and everything else that is the session's own, an agent failure, retries that ran out or an
// infrastructure failure, fails the node. A session stopped for its token limit is an agent failure.
// An error of Odin's own stays as it is.
func nodeError(err error) error {
	var af *jormungandr.AgentFailure
	var ex *jormungandr.ExhaustedError
	var q *jormungandr.QuotaError
	if c, ok := jormungandr.IsCap(err); ok {
		return &hardStop{gate: gungnir.GateBudgetCap, err: c}
	}
	if errors.As(err, &q) {
		return &pause{q}
	}
	switch {
	case errors.As(err, &af), errors.As(err, &ex):
		return &nodeFailure{err}
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return &nodeFailure{err} // the run was interrupted: it stops failed, and a resume starts the node again
	case gungnir.FailureOf(err) == gungnir.FailureInfra:
		return &nodeFailure{err}
	}
	return err
}

// pause is a node that ended because the provider takes no more requests for now: the run waits, resumable, and
// says why (spec §12).
type pause struct{ q *jormungandr.QuotaError }

func (p *pause) Error() string { return p.q.Error() }

// pauseRun saves the run as paused at node n. Nothing is lost: the node starts again from the last
// checkpoint when the operator resumes the run.
func pauseRun(r *run.Run, n schema.Node, p *pause) (Outcome, error) {
	s := r.State
	s.Status, s.Paused = run.StatusPaused, &run.Pause{Node: n.ID, Reason: p.q.Reason, Since: time.Now().UTC()}
	if err := r.Log(gungnir.Event{Name: gungnir.EventRunPaused, Node: n.ID, Attempt: s.Attempts[n.ID], Result: p.q.Reason}.WithUsage(s.Usage)); err != nil {
		return Outcome{}, err
	}
	return Outcome{Status: run.StatusPaused, Err: p.q}, r.Save()
}

// nearCap is the share of a cap at which the ledger gets a warning (spec §10.1).
const nearCap = 0.8

// warnBudget logs a budget_warning for each cap that is at least 80% used and not yet reached, once
// per run for a run's cap, and once per day for the day's.
func warnBudget(r *run.Run, node string) error {
	m := r.Meter()
	for _, n := range m.Near(nearCap) {
		key := string(n.Scope) + "/" + string(n.Dimension)
		if n.Scope == gungnir.CapDay {
			key += "/" + r.Setup.Journal.Date()
		}
		if r.State.Warned[key] {
			continue
		}
		r.State.Warned[key] = true
		note := fmt.Sprintf("the per-%s %s cap is %.0f%% used: %.4g of %.4g", n.Scope, n.Dimension, 100*n.Used/n.Limit, n.Used, n.Limit)
		if err := r.Log(gungnir.Event{Name: gungnir.EventBudgetWarning, Node: node, Note: note}); err != nil {
			return err
		}
	}
	return nil
}

// endingLine is what a person reads at an interrupt while a session runs: ending its processes can take minutes.
const endingLine = "ygg is ending the session's processes. This can take some minutes."

// sayAtInterrupt says endingLine as soon as ctx ends, until the returned function is called, which the caller does
// when the session and its processes have ended. A run says it once, however many sessions run side by side.
func sayAtInterrupt(ctx context.Context, r *run.Run) (ended func()) {
	said := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(said)
		r.SayOnce(endingLine)
	})
	return func() {
		if !stop() {
			<-said
		}
	}
}
