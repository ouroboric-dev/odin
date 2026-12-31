package engine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ouroboric-dev/gleipnir/checks"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/leaf"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/run"
)

// runLoop runs loop node n (spec §4.2): an implementer, then a ladder of checks and reviewers, with the
// findings that stay open going back to the next attempt, until the work passes or the attempts run
// out. Jormungandr decides what comes next; this file is what its steps do. The loop's state is in
// run.json, saved at every boundary, so a stop for a cap or a quota, or a crash, repeats no attempt and
// loses no finding.
func runLoop(ctx context.Context, r *run.Run, n schema.Node) (err error) {
	defer func() { // the scenarios rung's sandbox goes when the loop ends, however it ends: one loop's runs at a time
		if derr := downScenarios(ctx, r, n); derr != nil {
			err = errors.Join(err, derr)
		}
	}()
	s := r.State
	cfg := loopConfig(n)
	rec := s.Loops[n.ID]
	if rec == nil {
		rec = &run.LoopRecord{State: *jormungandr.NewState(cfg)}
		s.Loops[n.ID] = rec
	}
	if rec.State.Passed {
		return nil // an earlier run of this node passed; a rejection that sends the work back clears the record
	}
	if err := recordBase(ctx, r, n, rec); err != nil {
		return err
	}
	steps := &loopSteps{r: r, n: n, rec: rec}
	out, err := jormungandr.Run(ctx, cfg, &rec.State, steps)
	if err != nil {
		return nodeError(err)
	}
	switch out.Kind {
	case jormungandr.Passed:
		dropLoopReasons(s, n)
		delete(s.Refusals, n.ID)
		s.Summaries[n.ID] = fmt.Sprintf("passed in attempt %d of %d with %d minor finding(s) open", out.Attempts, rec.State.Limit, len(rec.State.Book.Open()))
		if over := Overruled(&rec.State); len(over) > 0 {
			s.Summaries[n.ID] += fmt.Sprintf(" and %d overruled (ygg view status lists them with both sides)", len(over))
		}
		if over := ByPerson(&rec.State); len(over) > 0 {
			s.Summaries[n.ID] += fmt.Sprintf(" and %d a person overruled (ygg view status lists them with the reason)", len(over))
		}
		return r.Log(gungnir.Event{Name: gungnir.EventLoopAttempt, Node: n.ID, Attempt: out.Attempts, Result: "passed"})
	case jormungandr.Capped:
		return &hardStop{gate: gungnir.GateBudgetCap, err: out.Cap}
	case jormungandr.Paused:
		return &pause{out.Quota}
	}
	if out.Reason == jormungandr.ReasonBlocked && steps.disputes && binds(r) {
		out.Reason = ReasonContractDisputed // the implementer finds the binding contract wrong (spec §7.3)
	}
	// Escalated: a person decides (spec §7.3). In unattended mode the task would be marked blocked and
	// the rest would go on; a linear graph has no rest, so the run stops here in every mode, and the
	// ledger says "blocked" for unattended runs (Phase 4, decision 7). With the override escalation: stop an
	// unattended run waits for a person as the other modes do, and the ledger says "stopped" (spec §7.2).
	rec.Escalation = &run.Escalation{Reason: out.Reason, Detail: out.Detail, Check: out.Check, Service: out.Service}
	if out.Reason == jormungandr.ReasonReviewerBlocked || out.Reason == jormungandr.ReasonUnreadable {
		rec.Escalation.Reviewer = out.Reviewer // the reviewer whose answers ended the round
	}
	result := "stopped"
	if s.Mode == gungnir.ModeUnattended && !escalationStops(r) {
		result = "blocked"
	}
	if err := r.Log(gungnir.Event{Name: gungnir.EventEscalation, Node: n.ID, Attempt: out.Attempts, Result: result,
		Mode: s.Mode, Note: out.Reason + ": " + out.Detail}); err != nil {
		return err
	}
	return &escalation{out: out}
}

// loopConfig is loop n's configuration: its attempts, its ladder and its reviewers. A loop with scenarios: true has the
// scenarios rung last on its ladder, after the leaf's checks (ScenariosRung).
func loopConfig(n schema.Node) jormungandr.Config {
	cfg := jormungandr.Config{Attempts: n.Attempts, Checks: n.Checks}
	if n.Scenarios {
		cfg.Checks = append(slices.Clone(n.Checks), ScenariosRung)
	}
	for _, rv := range n.Reviewers {
		cfg.Reviewers = append(cfg.Reviewers, rv.ID)
	}
	return cfg
}

// loopSteps is what a loop's steps do in a run: sessions, checks, ledger lines and run.json. rec is the loop's
// record in run.json: its state, the leaf's commit when it started (the task's diff, which the reviewers read,
// starts there), and how its checks last ended (the sessions' check_results).
type loopSteps struct {
	r   *run.Run
	n   schema.Node
	rec *run.LoopRecord
	// pool is the lock of the reviewers, which may run side by side (SideBySide): it guards what their sessions share,
	// run.json, the ledger, the usage, the attempts and the input files, and is let go only while an agent works, a
	// retry waits or a sandbox starts. It shares the turns among them and keeps the input files of each.
	pool *fanPool
	// disputes says that the implementer's last answer was blocked with contract: true: it finds the binding contract
	// wrong, and the loop's escalation is contract-disputed (spec §7.3).
	disputes bool
}

var (
	_ jormungandr.Steps      = (*loopSteps)(nil)
	_ jormungandr.SideBySide = (*loopSteps)(nil)
)

// SideBySide says whether the reviewers of a round may run at the same time (change reviewers-side-by-side): only
// while every cap that is set is under nearCap used, the line of the budget warning. Past it they run one after
// another, and a cap is passed by one session at most, as before; below it the round's sessions together may pass a
// dollar or token cap by what they spend beyond what was left. A round starts with the repo's input folder emptied,
// and so does a reviewer asked on its own (Review).
func (l *loopSteps) SideBySide(_ int, reviewers []string) bool {
	p := l.reviewers()
	p.mu.Lock()
	defer p.mu.Unlock()
	clear(p.inputs)
	m := l.r.Meter()
	if m.Check() != nil || len(m.Near(nearCap)) > 0 {
		return false
	}
	// Nothing left in the repo's input folder reaches a reviewer: it is emptied before any of them starts. A folder
	// that can't be is left to each reviewer asked on its own, whose Review fails on it.
	if dropInputs(l.r, l.n) != nil {
		return false
	}
	p.turns.round = len(reviewers)
	return true
}

// reviewers is the reviewers' lock, made the first time it is needed. Jormungandr asks SideBySide before it starts
// any reviewer beside another, so it is never made by two at once.
func (l *loopSteps) reviewers() *fanPool {
	if l.pool == nil {
		l.pool = reviewPool()
	}
	return l.pool
}

// Implement runs one implementer session with the findings that are open, and commits what it did. It
// returns the implementer's answer, a ygg.implement/v1 document that came through the output channel
// (sessionWithOutput: asked for once more when it does not validate, and kept); one that is not valid after that
// is an agent failure. A session that failed as an agent does leaves the leaf as the last attempt left it: what
// it wrote is discarded, so the next attempt does not build on half a thought.
func (l *loopSteps) Implement(ctx context.Context, attempt int, in jormungandr.Input) (schema.Implement, error) {
	r, n := l.r, l.n
	findings, err := implementerFindings(in)
	if err != nil {
		return schema.Implement{}, err
	}
	checks, err := checkResults(l.rec.Checks, l.rec.ChecksAttempt)
	if err != nil {
		return schema.Implement{}, err
	}
	extra := map[string]string{schema.SourceOpenFindings: findings, schema.SourceCheckResults: checks}
	if err := withAPIContract(ctx, r, n, nil, extra); err != nil {
		return schema.Implement{}, err
	}
	if err := withMergedFiles(ctx, r, n, nil, extra); err != nil {
		return schema.Implement{}, err
	}
	text, err := promptFor(r, n, nil, extra)
	if err != nil {
		return schema.Implement{}, err
	}
	defer dropInputs(r, n) // on every way out; the session's own path drops them before the checkpoint
	// The rungs a dispute may name: the leaf's checks, and the scenarios rung of a loop that has it.
	text = jormungandr.WithDisputeFormat(text, in.Open, loopConfig(n).Checks)
	started := func() error {
		return r.Log(gungnir.Event{Name: gungnir.EventLoopAttempt, Node: n.ID, Attempt: attempt,
			Result: fmt.Sprintf("attempt %d of %d starts with %d finding(s) open", attempt, l.rec.State.Limit, len(in.Open)) + extraNote(l.rec.State, attempt)})
	}
	ans, res, ev, err := sessionWithOutput[schema.Implement](ctx, r, sessionSpec{key: n.ID, step: stepOf(n, nil, nil), role: n.Role, repo: n.Repo, text: text,
		output: schema.ContractImplement, maxTurns: n.MaxTurns, maxTokens: n.MaxTokens, timeout: time.Duration(n.Timeout), started: started})
	if derr := dropInputs(r, n); derr != nil && err == nil {
		err = derr
	}
	if err != nil {
		var af *jormungandr.AgentFailure
		if errors.As(err, &af) {
			if derr := r.DiscardWork(ctx, n.Repo); derr != nil {
				return schema.Implement{}, derr
			}
		}
		return schema.Implement{}, err
	}
	if ev.Commit, err = checkpoint(ctx, r, n, attempt); err != nil {
		return schema.Implement{}, failCheckpoint(r, ev, err)
	}
	if ev.Commit != "" {
		// Kept with the attempt, and saved with the loop's state at its next boundary: a reviewer's later look
		// starts at the commit of the attempt it last looked at.
		if l.rec.Commits == nil {
			l.rec.Commits = map[int]string{}
		}
		l.rec.Commits[attempt] = ev.Commit
	}
	ev.Name, ev.Result = gungnir.EventNodeFinished, res.Summary
	if err := r.Log(ev); err != nil {
		return schema.Implement{}, err
	}
	l.disputes = ans.Blocked != nil && ans.Blocked.Contract
	return ans, nil
}

// Check runs one check of the ladder in the leaf, on the work the attempt committed, and puts the leaf
// back to that commit afterwards (backlog B-004). The check is typed (gleipnir's checks.Spec.Typed, ruling
// R28): its result (ygg.check/v1) gives one finding per failure, the tests that failed and the tests that
// passed, which settle disputes (ruling R23). A commit that does not hold the same design fails before the check runs
// (commitDesign). A failing check always reports at least one finding. A check
// that could not run, because the sandbox failed under it, is an error. How it ended is kept in the loop's
// record, for the sessions after it.
//
// A check that failed only because a service of the sandbox did not answer (unanswered, spec §9.5) judged nothing:
// its ledger line says so, and the outcome is the loop's Unavailable, with no finding and nothing kept for the
// sessions. The loop asks for the check once more in the same attempt, and escalates as check-unavailable when the
// service does not answer then either: it is the loop that counts, not this step.
func (l *loopSteps) Check(ctx context.Context, attempt int, name string) (jormungandr.CheckOutcome, error) {
	r, n := l.r, l.n
	rel := filepath.Join("logs", fmt.Sprintf("%s-%d-%s.log", n.ID, attempt, name))
	if n.Scenarios && name == ScenariosRung {
		return l.scenarios(ctx, attempt, rel)
	}
	rl, err := r.Setup.NodeRealm(n)
	if err != nil {
		return jormungandr.CheckOutcome{}, &nodeFailure{err}
	}
	argv := rl.Pack.Checks[name]
	if len(argv) == 0 {
		return jormungandr.CheckOutcome{}, &nodeFailure{fmt.Errorf("the realm %s defines no check %s", rl.Name, name)}
	}
	commit, err := leafHead(ctx, r, n.Repo)
	if err != nil {
		return jormungandr.CheckOutcome{}, err
	}
	if why, err := commitDesign(ctx, r, rl, n, commit); err != nil {
		return jormungandr.CheckOutcome{}, err
	} else if why != "" {
		if lf, err := r.Leaf(n.Repo); err != nil {
			return jormungandr.CheckOutcome{}, err
		} else if main, err := lf.Rev(ctx, "main"); err != nil {
			return jormungandr.CheckOutcome{}, err
		} else if err := personsDesign(ctx, r, n, main, "the task stops here"); err != nil {
			var dm *designMoved
			if errors.As(err, &dm) {
				return jormungandr.CheckOutcome{}, &nodeFailure{err}
			}
			return jormungandr.CheckOutcome{}, err
		}
		res, err := designResult(name, filepath.Join(r.Dir, rel), why)
		if err != nil {
			return jormungandr.CheckOutcome{}, err
		}
		return l.judge(ctx, rl, attempt, name, rel, res, "the commit does not hold the same design, so the check did not run", run.FormFull)
	}
	spec, env, plan, err := l.captureSpec(rl, name, argv)
	if err != nil {
		return jormungandr.CheckOutcome{}, err
	}
	form := run.FormFull
	if r.Sandbox != nil && (n.Full == schema.FullLast || n.Full == schema.FullTask) {
		form = run.FormScoped
		if env == nil {
			env = map[string]string{}
		}
		env["YGG_CHECK_SCOPE"] = "changed"
	}
	res, err := l.runCheckOnce(ctx, rl, n, attempt, name, spec, env, plan, rel)
	if err != nil {
		return jormungandr.CheckOutcome{}, err
	}
	out, err := l.judge(ctx, rl, attempt, name, rel, res, "", form)
	if err != nil {
		return jormungandr.CheckOutcome{}, err
	}
	if form != run.FormScoped || n.Full != schema.FullTask || !res.Passed || slices.Contains(l.rec.FullRan, name) {
		return out, nil
	}
	// full: task: the first passing attempt gets one more run in full, without YGG_CHECK_SCOPE, under a log
	// name that keeps the scoped log. Its outcome is the check's outcome.
	fullRel := strings.TrimSuffix(rel, ".log") + "-full.log"
	fullEnv := maps.Clone(env)
	delete(fullEnv, "YGG_CHECK_SCOPE")
	fullRes, err := l.runCheckOnce(ctx, rl, n, attempt, name, spec, fullEnv, plan, fullRel)
	if err != nil {
		return jormungandr.CheckOutcome{}, err
	}
	if unanswered(fullRes) == "" && !slices.Contains(l.rec.FullRan, name) {
		l.rec.FullRan = append(l.rec.FullRan, name)
	}
	return l.judge(ctx, rl, attempt, name, fullRel, fullRes, "", run.FormFull)
}

// runCheckOnce runs check name once with spec and env into rel's log, puts the leaf back, and returns how
// it ended; a failure of the sandbox or the log is an error, as is a refused capture or a policy violation.
func (l *loopSteps) runCheckOnce(ctx context.Context, rl *realm.Realm, n schema.Node, attempt int, name string, spec checks.Spec, env map[string]string, plan *capturePlan, rel string) (checks.Result, error) {
	r := l.r
	wrote, err := l.writeContractForCheck(ctx, rl, name)
	if err != nil {
		return checks.Result{}, errors.Join(err, dropInputs(r, n))
	}
	res, err := runCheckEnv(ctx, r, n.ID, n.Repo, r.RepoDir(n.Repo), spec, filepath.Join(r.Dir, rel), env)
	if plan != nil || wrote { // the prototype pages, or the consumed leaf's contract, were Odin's, for this command only
		if derr := dropInputs(r, n); derr != nil && err == nil {
			err = derr
		}
	}
	var keepErr error // a refused capture stops the node, after the leaf is put back
	if err == nil && plan != nil && res.Passed {
		keepErr = l.keepCapture(ctx, plan, name, attempt, res.Files)
	}
	if err == nil {
		var lf *leaf.Leaf
		if lf, err = r.Leaf(n.Repo); err == nil {
			err = tidied(ctx, lf, nil)
		}
	}
	if err == nil {
		err = keepErr
	}
	if err != nil {
		if leaf.IsPolicy(err) { // a check rewrote the leaf's .git or planted a repository
			return checks.Result{}, &hardStop{gate: gungnir.GatePolicyViolation, err: err}
		}
		return checks.Result{}, err
	}
	return res, nil
}

// judge reads how check name ended in attempt, logs it with note (a typed result that could not be read, or a service
// that did not answer, says so instead), and keeps it for the sessions. rel is its log, from the run folder. rl is the
// realm of a leaf check, whose record the leaf keeps for its land (recordCheck); nil for the scenarios rung, which no
// land runs.
func (l *loopSteps) judge(ctx context.Context, rl *realm.Realm, attempt int, name, rel string, res checks.Result, note string, form string) (jormungandr.CheckOutcome, error) {
	r, n := l.r, l.n
	result := name + ": exit 0"
	if !res.Passed {
		result = fmt.Sprintf("%s: exit status %d", name, res.ExitCode)
		if res.TimedOut {
			result = name + ": timed out"
		}
	}
	ev := gungnir.Event{Name: gungnir.EventCheckResult, Node: n.ID, Attempt: attempt, Result: result, DurationMS: res.Duration.Milliseconds(), Note: note}
	if res.TypedRun && res.TypedErr != nil {
		ev.Note = firstLine("its typed result: " + res.TypedErr.Error())
	}
	service := unanswered(res)
	if service != "" {
		ev.Note = "a service did not answer: " + service + "; the check judged nothing: no finding, no attempt"
	}
	if ev.Note == "" {
		ev.Note = "form: " + form
	} else {
		ev.Note += "; form: " + form
	}
	if err := r.Log(ev); err != nil {
		return jormungandr.CheckOutcome{}, err
	}
	if service != "" {
		l.forgetCheck(attempt, name) // an earlier run of the ladder in this attempt may have kept how it ended
		if rl != nil {
			l.recordCheck(ctx, rl, attempt, name, false, form)
		}
		return jormungandr.CheckOutcome{Check: name, Unavailable: service}, nil
	}
	out := jormungandr.CheckOutcome{Passed: res.Passed, Check: name, Failed: res.Failed(), PassedTests: res.PassedTests(),
		Proof: fmt.Sprintf("check %s ran in attempt %d and passed (%s)", name, attempt, filepath.ToSlash(rel))}
	for _, f := range res.Findings() {
		if f.Location == res.Log+":1" { // the log, named from the run folder, as every location is relative
			f.Location = filepath.ToSlash(rel) + ":1"
		}
		out.Findings = append(out.Findings, f)
	}
	l.keepCheck(attempt, run.CheckView{Check: name, Passed: res.Passed, TimedOut: res.TimedOut, FailedTests: out.Failed, PassedTests: out.PassedTests})
	if rl != nil {
		l.recordCheck(ctx, rl, attempt, name, res.Passed, form)
	}
	return out, nil
}

// recordCheck keeps, in the leaf's run record, a record of check name when it passed, and drops the check's record
// when it did not or its service did not answer (change checks-run-once). The record holds what the check read
// besides the commit: the leaf's main, the realm's hash, the leaf's design hash (run.State.DesignHash) and the commit the
// project records for the consumed contract. A passed check whose main or contract can't be read gets no record, and the record it had
// goes: a missing record only means its checks run again. A leaf the run does not track has no records. The ladder
// saves run.json with each rung.
func (l *loopSteps) recordCheck(ctx context.Context, rl *realm.Realm, attempt int, name string, passed bool, form string) {
	r, n := l.r, l.n
	rec, ok := r.State.Leaves[n.Repo]
	if !ok {
		return
	}
	defer func() { r.State.Leaves[n.Repo] = rec }()
	if passed {
		if c, ok := l.passedRecord(ctx, rl, attempt, name, form); ok {
			rec.KeepPassed(c)
			return
		}
	}
	if lf, err := r.Leaf(n.Repo); err == nil {
		if head, err := lf.Head(ctx); err == nil {
			rec.DropPassedOn(name, head) // a full record of an earlier commit stays
			return
		}
	}
	rec.DropPassed(name)
}

// passedRecord is the record of check name, which passed in attempt on the leaf's commit, with its inputs as they are
// now; false when one of them can't be read.
func (l *loopSteps) passedRecord(ctx context.Context, rl *realm.Realm, attempt int, name string, form string) (run.CheckRecord, bool) {
	r, n := l.r, l.n
	lf, err := r.Leaf(n.Repo)
	if err != nil {
		return run.CheckRecord{}, false
	}
	c := run.CheckRecord{Check: name, RealmSHA256: rl.Hash, DesignSHA256: r.State.DesignHash(n.Repo), Loop: n.ID, Attempt: attempt, Form: form}
	if c.Commit, err = lf.Head(ctx); err != nil {
		return run.CheckRecord{}, false
	}
	if c.Main, err = lf.Rev(ctx, "refs/heads/main"); err != nil {
		return run.CheckRecord{}, false
	}
	contract, err := apiContractOf(ctx, r, n)
	if err != nil {
		return run.CheckRecord{}, false
	}
	c.Contract = contract.Commit
	bound, err := boundEnv(r, n.ID)
	if err != nil {
		return run.CheckRecord{}, false
	}
	c.Bound = boundKey(bound)
	c.Ended = time.Now().UTC()
	return c, true
}

// captureSpec is the spec of check name of the ladder: the typed check, and for the leaf's capture rung with a task that lists
// screens, the views and folder it is given, the bounded read of the pictures it must leave, and the prototype pages
// written for it into the leaf. plan is nil for any other check, which runs as it always did.
func (l *loopSteps) captureSpec(rl *realm.Realm, name string, argv []string) (spec checks.Spec, env map[string]string, plan *capturePlan, err error) {
	spec = checks.Spec{Name: name, Argv: argv, Timeout: ExecTimeout, Typed: true}
	if rl.Pack.Leaf == nil || rl.Pack.Leaf.Captures != name {
		return spec, nil, nil, nil
	}
	if plan, err = planCapture(l.r, l.n); plan == nil || err != nil {
		return spec, nil, nil, err
	}
	if env, err = plan.env(); err != nil {
		return spec, nil, nil, err
	}
	if err = plan.writePrototypes(l.r, l.n); err != nil {
		dropInputs(l.r, l.n)
		return spec, nil, nil, err
	}
	return plan.captureSpec(name, argv), env, plan, nil
}

// keepCapture keeps the pictures that the passed capture rung left, from the commit the attempt made, and logs it.
func (l *loopSteps) keepCapture(ctx context.Context, plan *capturePlan, check string, attempt int, got map[string][]byte) error {
	commit, err := leafHead(ctx, l.r, l.n.Repo)
	if err != nil {
		return err
	}
	m, err := plan.keepCaptures(l.r, l.n, attempt, commit, got)
	if err != nil {
		return err
	}
	return logCapture(l.r, l.n, check, attempt, m)
}

// keepCheck records how check v ended in attempt, in the loop's record: a check of a new attempt starts the list
// again, and a check run again in the same attempt (a ladder resumed after a stop, or run again after a person
// rejected a reviewer's block) cuts the list at its rung, so no line of a later check from before survives a ladder
// that may stop sooner. It also keeps the attempt as the last one the check ran in (CheckRan), which a later attempt
// that does not reach the check leaves as it is; so does a check whose service did not answer, which judged nothing.
// The ladder saves the record with each rung.
func (l *loopSteps) keepCheck(attempt int, v run.CheckView) {
	l.forgetCheck(attempt, v.Check)
	l.rec.Checks = append(l.rec.Checks, v)
	if l.rec.CheckRan == nil {
		l.rec.CheckRan = map[string]int{}
	}
	l.rec.CheckRan[v.Check] = attempt
}

// forgetCheck drops what the record keeps of check name in attempt, and of the checks after it: the ladder stands
// at that rung again. What an earlier attempt kept goes too.
func (l *loopSteps) forgetCheck(attempt int, name string) {
	if l.rec.ChecksAttempt != attempt {
		l.rec.Checks, l.rec.ChecksAttempt = nil, attempt
	}
	if i := slices.IndexFunc(l.rec.Checks, func(c run.CheckView) bool { return c.Check == name }); i >= 0 {
		l.rec.Checks = l.rec.Checks[:i]
	}
}

// unanswered says which service did not answer, in the check's words, when res is a check that failed only for that
// (spec §9.5): its typed result can be trusted, as it decoded and agrees with the exit code, and every failure it
// lists is of the kind service (gungnir's ServiceUnavailable). It is "" for every other result. A check that passed,
// one with a failure of another kind beside it, and one whose result is missing or contradicts its exit code are
// judged as they always were: nothing passes, and nothing is left unjudged, on a result nobody can trust.
func unanswered(res checks.Result) string {
	if res.Passed || res.TypedErr != nil || res.Typed == nil || !res.Typed.ServiceUnavailable() {
		return ""
	}
	var said []string
	for _, f := range res.Typed.Failures {
		if m := firstLine(f.Message); m != "" && !slices.Contains(said, m) {
			said = append(said, m)
		}
	}
	if len(said) == 0 {
		return "a service of the sandbox (the check does not name it)"
	}
	return strings.Join(said, "; ")
}

// Review runs one read-only reviewer on the committed work and returns its report, a ygg.review/v1 document
// that came through the output channel (sessionWithOutput: asked for once more when it does not validate, and
// kept); one that is not valid after that is an agent failure, which the loop counts as an answer it can't use.
// The reviewer is told what it reported before and how the checks of this attempt ended, all of which passed:
// reviewers run only then, and then every one of them does, whatever a reviewer before it found (spec §9.5).
// Whatever it changed in the leaf, an ignored file too, is a hard stop at policy-violation.
//
// Reviewers of one attempt may run side by side: each holds the loop's lock (pool) for all it does but the wait for
// its agent, its inputs are in a folder of its own, and its read-only check leaves out the files Odin wrote for the
// others.
func (l *loopSteps) Review(ctx context.Context, attempt int, reviewer string, open []gungnir.Finding, _ []string) (schema.Review, error) {
	r, n, p := l.r, l.n, l.reviewers()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.turns.round == 0 { // asked on its own: no other reviewer's files are in the leaf, and nothing left reaches it
		clear(p.inputs)
		if err := dropInputs(r, n); err != nil {
			return schema.Review{}, err
		}
	}
	defer p.turns.ended()
	ctx = context.WithValue(ctx, fanPoolKey{}, p)
	var rv schema.Reviewer
	for _, c := range n.Reviewers {
		if c.ID == reviewer {
			rv = c
		}
	}
	findings, err := reviewerFindings(open)
	if err != nil {
		return schema.Review{}, err
	}
	checks, err := checkResults(l.rec.Checks, l.rec.ChecksAttempt)
	if err != nil {
		return schema.Review{}, err
	}
	extra := map[string]string{schema.SourceOpenFindings: findings, schema.SourceCheckResults: checks}
	if slices.Contains(sessionInputs(n, &rv), schema.SourceChange) {
		change, err := reviewChange(ctx, r, n, l.rec, lookOf(l.rec, reviewer, attempt), attempt)
		if err != nil {
			return schema.Review{}, err
		}
		extra[schema.SourceChange] = change
	}
	var images []string
	if slices.Contains(sessionInputs(n, &rv), schema.SourceScreens) {
		// The pictures of this attempt's commit, whole, or no review: the section writes them and the session attaches them.
		if extra[schema.SourceScreens], images, err = screensFor(ctx, r, n, &rv, path.Join(repoInputs, rv.ID), attempt); err != nil {
			return schema.Review{}, err
		}
	}
	if err := withAPIContract(ctx, r, n, &rv, extra); err != nil {
		return schema.Review{}, err
	}
	if err := withMergedFiles(ctx, r, n, &rv, extra); err != nil {
		return schema.Review{}, err
	}
	// The prompt is built, and its input files written, before the snapshot: they are Odin's, not the reviewer's.
	text, err := promptFor(r, n, &rv, extra)
	if err != nil {
		return schema.Review{}, err
	}
	defer dropReviewerInputs(r, n, &rv) // on every way out, a snapshot that fails too
	if err := keepInputs(r, n, rv.ID, p.inputs); err != nil {
		return schema.Review{}, err
	}
	before, err := snapshot(ctx, r, n.Repo)
	if err != nil {
		return schema.Review{}, err
	}
	others := func(file string) bool { who, ok := p.inputs[file]; return ok && who != rv.ID }
	sp := sessionSpec{key: n.SessionKey(rv), step: stepOf(n, &rv, nil), role: rv.Role, repo: n.Repo, reviewer: rv.ID, others: others, text: text, output: schema.ContractReview,
		readOnly: true, before: before, maxTurns: rv.MaxTurns, maxTokens: rv.MaxTokens, timeout: time.Duration(rv.Timeout), images: images}
	report, res, ev, err := sessionWithOutput[schema.Review](ctx, r, sp)
	err = checkReadOnly(ctx, r, sp, ev, err)
	if derr := dropReviewerInputs(r, n, &rv); derr != nil && err == nil {
		err = derr
	}
	if err != nil {
		return schema.Review{}, err
	}
	ev.Name, ev.Result = gungnir.EventNodeFinished, res.Summary
	if err := r.Log(ev); err != nil {
		return schema.Review{}, err
	}
	return report, nil
}

// keepInputs records in inputs, as written for reviewer id, each file in its input folder, by its path relative to the
// leaf: what promptFor just wrote, before its session starts. Links are listed, never followed.
func keepInputs(r *run.Run, n schema.Node, id string, inputs map[string]string) error {
	root := r.RepoDir(n.Repo)
	dir := filepath.Join(root, repoInputs, id)
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, p)
		inputs[filepath.ToSlash(rel)] = id
		return err
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil // a reviewer given nothing in files
	}
	return err
}

// dropLoopReasons drops what a person gave loop n: its implementer's rejection and each reviewer's, and the ruling
// its sessions read (the note of an approval at its escalation).
func dropLoopReasons(s *run.State, n schema.Node) {
	delete(s.Reasons, n.ID)
	delete(s.ReasonsGiven, n.ID)
	delete(s.Rulings, n.ID)
	delete(s.RulingsGiven, n.ID)
	for _, rv := range n.Reviewers {
		delete(s.Reasons, n.SessionKey(rv))
		delete(s.ReasonsGiven, n.SessionKey(rv))
	}
}

// Record writes the changes to the findings to the ledger (spec §10.1): when each was raised, how
// many attempts each took to close, how often it came back, and which were overruled by a check. A finding that a
// later look's rule keeps as minor says in its note what the reviewer gave (spec §4.6).
func (l *loopSteps) Record(attempt int, changes []jormungandr.Change) error {
	for _, c := range changes {
		if c.Kind == jormungandr.DisputeIgnored {
			if err := l.r.Log(gungnir.Event{Name: gungnir.EventDisputeIgnored, Node: l.n.ID, Attempt: attempt, Note: firstLine(c.Reason)}); err != nil {
				return err
			}
			continue
		}
		ev := gungnir.Event{Node: l.n.ID, Attempt: attempt, FindingID: c.Finding.ID, FindingSource: c.Finding.Source,
			FindingSeverity: string(c.Finding.Severity), FindingOrigin: l.origin(c.Finding.Source), Note: firstLine(c.Finding.Location + ": " + c.Finding.Claim)}
		switch c.Kind {
		case jormungandr.Raised:
			ev.Name = gungnir.EventFindingRaised
		case jormungandr.Closed:
			ev.Name, ev.FindingAttempts, ev.FindingReopens = gungnir.EventFindingClosed, c.Attempts, c.Reopens
		case jormungandr.Reopened:
			ev.Name, ev.FindingReopens = gungnir.EventFindingReopened, c.Reopens
		case jormungandr.Overruled:
			ev.Name, ev.FindingAttempts, ev.FindingReopens = gungnir.EventFindingOverruled, c.Attempts, c.Reopens
			if c.ByPerson {
				ev.Note = firstLine("overruled by a person: " + ev.Note)
			} else {
				ev.Note = firstLine("overruled by check " + c.Check + ": " + ev.Note)
			}
		}
		if c.Given != "" {
			// The rule of a later look kept it as minor (spec §4.6): the line says what the reviewer gave.
			ev.Note = firstLine(givenNote(c.Given) + ev.Note)
		}
		if err := l.r.Log(ev); err != nil {
			return err
		}
	}
	return nil
}

// givenNote starts the note of a finding's ledger line when the book keeps the finding as minor and the reviewer
// gave another severity: one first raised on a later look, outside what changed since that reviewer's last look.
func givenNote(given gungnir.Severity) string {
	return "given " + string(given) + ", kept as minor (a later look, outside what changed since the last): "
}

// Overruled lists the findings of a loop that a dispute overruled, for a person to audit: the implementer's word,
// backed by one check. Those a person overruled are apart (ByPerson).
func Overruled(st *jormungandr.State) []jormungandr.Record {
	return overruled(st, false)
}

// ByPerson lists the findings of a loop that a person overruled with a reason, at a rejection (spec §4.6).
func ByPerson(st *jormungandr.State) []jormungandr.Record {
	return overruled(st, true)
}

func overruled(st *jormungandr.State, byPerson bool) []jormungandr.Record {
	var out []jormungandr.Record
	for _, rec := range st.Book.All() {
		if rec.Status == gungnir.FindingOverruled && rec.OverruledByPerson == byPerson {
			out = append(out, rec)
		}
	}
	return out
}

// Save keeps the loop's state in run.json.
func (l *loopSteps) Save(*jormungandr.State) error { return l.r.Save() }

// firstLine is the first line of s, cut to 200 characters.
func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	if len([]rune(line)) > 200 {
		return string([]rune(line)[:200]) + "…"
	}
	return line
}

// origin says whether a finding came from one of the loop's reviewers or from a check of its ladder.
func (l *loopSteps) origin(source string) gungnir.FindingOrigin {
	if slices.ContainsFunc(l.n.Reviewers, func(r schema.Reviewer) bool { return r.ID == source }) {
		return gungnir.OriginReview
	}
	return gungnir.OriginCheck
}

// extraNote is what the ledger line that starts the loop's extra attempt adds (change first-look-attempt): the attempt
// is one more than the bound, given once because the reviewers' first look came on the last attempt within it.
func extraNote(st jormungandr.State, attempt int) string {
	if st.Extra == 0 || attempt != st.Extra {
		return ""
	}
	return fmt.Sprintf("; one more than the bound of %d attempts, given once because the reviewers first looked at attempt %d, the last within the bound",
		st.Extra-1, st.FirstLook)
}
