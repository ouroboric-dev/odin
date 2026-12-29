package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/gate"
	"github.com/ouroboric-dev/odin/internal/mdsafe"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// reachGate decides gate node n (spec §7.2). Both a stop and an auto-pass write a gate file, so
// unattended decisions can be audited. A stop saves the run as stopped and reports true. An unattended
// block of a task's pointer-contract gate returns a *contractBlock, and the loop gives the task up.
func reachGate(ctx context.Context, r *run.Run, n schema.Node) (bool, error) {
	s := r.State
	// The UI gate reviews what the UI design stage designed: a run that skipped the stage has nothing to review.
	if n.Gate == gungnir.GateUI && skipped(r, n.Reruns) {
		return false, skip(r, n, n.Reruns+" did not run")
	}
	attempt, err := startAttempt(r, n)
	if err != nil {
		return false, err
	}
	if n.Gate == gungnir.GateUI {
		if err := clearSaved(r, n.ID, attempt); err != nil {
			return false, err
		}
	}
	// The spec gate reads the verdict of the design-conformance review (spec §7.1); no gate knows a
	// contract yet, so ContractInSpec is false. Block only arises for pointer-contract.
	var facts gate.Facts
	var verdict *gungnir.Conformance
	if n.DeviationFrom != "" {
		v, err := loadOutput[gungnir.Conformance](r, n.DeviationFrom)
		if err != nil {
			return false, &nodeFailure{err}
		}
		// A blocked verdict checked nothing, so it stops the gate as a deviation does (ruling R14).
		verdict, facts.Deviation = &v, v.Deviation || v.Blocked != nil
		result := "no deviation"
		switch {
		case v.Blocked != nil:
			result = "blocked: " + firstLine(v.Blocked.Reason)
		case v.Deviation:
			result = "deviation: " + firstLine(v.Amendment)
		}
		if err := r.Log(gungnir.Event{Name: gungnir.EventConformanceChecked, Node: n.DeviationFrom, Attempt: attempt, Result: result}); err != nil {
			return false, err
		}
	}
	var evidence string
	if n.Gate == gungnir.GatePointerContract {
		// The gate judges the move that the next pointer node makes (spec §3.4): a pass opens it, a fail
		// is the approval point, and a guess alone is an escalation.
		var err error
		if facts, evidence, err = contractFacts(ctx, r, n, attempt); err != nil {
			return false, err
		}
	}
	// A spec since the last gate that still misses an owner decision after it went back once stops the gate for a
	// person (ownercheck.go), whatever the facts above say.
	missing, err := uncitedSince(r, sinceLastGate(r))
	if err != nil {
		return false, &nodeFailure{err}
	}
	facts.Uncited = len(missing) > 0
	// A plan of several parts waits for a person. One that cannot be read may be such a plan, so the gate fails.
	var plan *schema.Plan
	if n.Gate == gungnir.GatePlan {
		if plan, err = planOfParts(r); err != nil {
			return false, &nodeFailure{err}
		}
		facts.Parts = plan != nil
	}
	action := gate.Decide(s.Mode, n.Gate, r.Setup.Config.Gates, facts)
	if n.Gate == gungnir.GateScenarios && s.Dispute != nil {
		// A ruling wrote the contract and the scenarios again, not the plan: a plan they no longer fit stops the gate
		// for a person in every mode (contractdispute.go).
		if s.Dispute.Unready, err = rulingReadiness(ctx, r); err != nil {
			return false, err // a *nodeFailure, or a blocked plan's *hardStop
		}
		if s.Dispute.Unready != "" {
			action = gate.Stop
		}
	}
	if plan != nil {
		if evidence, err = partsSection(ctx, r, *plan); err != nil {
			return false, &nodeFailure{err}
		}
	}
	private := privateAtGate(ctx, r, n)
	if action != gate.Auto && !(action == gate.Block && blocksTasks(r, n)) {
		newStop(r, n, n.Gate)
	}
	file, err := writeGateFile(r, n, attempt, action, verdict, private.section(evidence))
	if err != nil {
		return false, err
	}
	ev := gungnir.Event{Node: n.ID, Attempt: attempt, Gate: n.ID, GateFile: file}
	if action == gate.Auto {
		ev.Name, ev.Note = gungnir.EventGateAutoPassed, private.note(file)
		keepSaid(r, n.ID, private.kept())
		return false, r.Log(ev)
	}
	if action == gate.Block && blocksTasks(r, n) {
		// Unattended: nobody is to approve this. The task is blocked and the run goes on (spec §7.1, §7.3);
		// pointer_contract_checked and task_blocked are the ledger's record of it.
		return false, &contractBlock{why: "its pointer move changes a contract that is not in the approved spec" + contractNames(evidence) +
			". The decision is in " + file + "."}
	}
	ev.Name = gungnir.EventGatePending
	if err := r.Log(ev); err != nil {
		return false, err
	}
	s.Status, s.Pending, s.PendingGate = run.StatusStopped, n.ID, n.Gate
	if n.Gate == gungnir.GateUI {
		s.Reviewing = designOf(r, n)
	}
	if err := recordShown(ctx, r, file); err != nil {
		return false, err
	}
	return true, r.Save()
}

// designOf is the node whose UI design the UI gate g waits to have reviewed: the last node before the gate that kept a
// ygg.ui/v1 output. That is the node a rejection reruns when the design is one session, and the fanout that joined the
// screens when it is not: there a rejection reruns the outline, which holds no design. Without a design, it is g's
// reruns node.
func designOf(r *run.Run, g schema.Node) string {
	nodes := r.Nodes()
	end := slices.IndexFunc(nodes, func(m schema.Node) bool { return m.ID == g.ID })
	if end < 0 {
		end = len(nodes)
	}
	for i := end - 1; i >= 0; i-- {
		if ref, ok := r.State.Outputs[nodes[i].ID]; ok && schema.Contract(ref.Contract) == schema.ContractUI {
			return nodes[i].ID
		}
	}
	return g.Reruns
}

// contractBlock is a pointer-contract gate that an unattended run answered by blocking the task: the
// engine loop gives the task up with why and goes on.
type contractBlock struct{ why string }

func (c *contractBlock) Error() string { return c.why }

// contractNames lists the contracts the gate's evidence section names, as " (a, b)", or "" for none.
func contractNames(evidence string) string {
	var names []string
	for _, line := range strings.Split(evidence, "\n") {
		if name, ok := strings.CutPrefix(line, "- Contract: "); ok {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return " (" + strings.Join(names, ", ") + ")"
}

// sinceLastGate lists the nodes from the gate before the run's position up to it: what the gate at the position
// decides on.
func sinceLastGate(r *run.Run) []schema.Node {
	nodes, at := r.Nodes(), r.State.Position
	start := 0
	for i := at - 1; i >= 0; i-- {
		// A UI gate that was skipped decided on nothing.
		if nodes[i].Kind == schema.KindGate && !(nodes[i].Gate == gungnir.GateUI && skipped(r, nodes[i].Reruns)) {
			start = i + 1
			break
		}
	}
	return nodes[start:at]
}

// writeGateFile writes gates/<node>-<attempt>.md and returns its path relative to the run.
func writeGateFile(r *run.Run, n schema.Node, attempt int, action gate.Action, verdict *gungnir.Conformance, evidence string) (string, error) {
	s := r.State
	rel := filepath.Join("gates", fmt.Sprintf("%s-%d.md", n.ID, attempt))
	var b strings.Builder
	decision := "stopped for a decision"
	blocked := action == gate.Block && blocksTasks(r, n)
	switch {
	case action == gate.Auto:
		decision = "passed automatically"
	case blocked:
		decision = "blocked the task, which an unattended run gives up while the rest goes on"
	}
	fmt.Fprintf(&b, "# Approval point %s (%s)\n\n", n.ID, n.Gate)
	fmt.Fprintf(&b, "- Run: %s\n- Mode: %s\n- Decision: %s\n- Time: %s\n\n", s.ID, s.Mode, decision,
		time.Now().UTC().Format(time.RFC3339))
	b.WriteString("## What happened\n\n")
	since := sinceLastGate(r)
	for _, m := range since {
		// A summary may be an agent's final answer, its words: it reads as its text (mdsafe).
		b.WriteString("- " + mdsafe.Item(mdsafe.After(fmt.Sprintf("%s (%s, attempt %d): ", m.ID, m.Kind, s.Attempts[m.ID]), s.Summaries[m.ID]), 2) + "\n")
	}
	for _, m := range since {
		section, err := gateSection(r, m.ID)
		if err != nil {
			return "", &nodeFailure{err}
		}
		b.WriteString(section)
	}
	if n.Gate == gungnir.GateUI {
		section, err := uiScreensSection(r, designOf(r, n))
		if err != nil {
			return "", &nodeFailure{err}
		}
		b.WriteString(section)
		if action != gate.Auto {
			fmt.Fprintf(&b, "\n## Review the screens\n\n    %s\n\nIt serves the prototypes, in both modes at phone, tablet and desktop widths, to a browser on this machine, "+
				"and saves your choices beside this file, where ygg run approve and ygg run reject read them when they are given neither a file nor a text. "+
				"For an owner on another device, %s --export <file> writes the page as one file; the decisions file it downloads is given with --decisions.\n",
				s.Command("run review", n.ID), s.Command("run review", n.ID))
		}
	}
	if n.Gate == gungnir.GateScenarios {
		section, err := scenariosGateSection(r)
		if err == nil && s.Dispute != nil {
			var ruled string
			ruled, err = rulingSection(r)
			section += ruled
		}
		if err != nil {
			return "", &nodeFailure{err}
		}
		b.WriteString(section)
	}
	if verdict != nil {
		b.WriteString("\n" + conformanceSection(*verdict))
	}
	if evidence != "" {
		b.WriteString("\n" + evidence)
	}
	u := s.Usage
	fmt.Fprintf(&b, "\n## Cost so far\n\n- Tokens: %d in, %d out, %d from cache\n- Turns: %d\n- Cost: $%.4f",
		u.InTok, u.OutTok, u.CacheTok, u.Turns, u.CostUSD)
	if u.CostEstimated {
		b.WriteString(" (estimated)")
	}
	b.WriteString("\n")
	if blocked {
		fmt.Fprintf(&b, "\n## Blocked\n\nThe task %s is blocked, and the tasks that depend on it. Nothing is waiting for an approval. "+
			"What the task did is kept on a ref for the operator (see the task's reason in the report).\n", n.Task)
	} else if action != gate.Auto {
		cite := "."
		if specAfter(r) {
			cite = ", and the spec must cite each."
		}
		approve := "    " + s.Answer("run approve", n.ID) + " [--note \"...\" | --decisions <file>]\n"
		noNote := takesNoNote(r, n) && s.Dispute == nil
		if noNote {
			approve = "    " + s.Answer("run approve", n.ID) + "\n"
		}
		if s.Dispute != nil && s.Dispute.Unready != "" {
			approve = "" // a ruling the kept plan does not fit takes no approval (contractdispute.go)
		}
		if recordsOnly(r, n) && s.Dispute == nil {
			fmt.Fprintf(&b, "\n## Decide\n\n%s    %s --reason \"...\" | --decisions <file>\n\n"+
				"A note given with an approval is recorded in the ledger and read by no stage: nothing after this gate reads decisions. "+
				"A rejection re-runs %s with the reason, which is how to change the work. It takes a decisions file instead (--decisions FILE, "+
				"ygg.decisions/v1): the reason, and answers to the design's open questions by their ids.\n", approve, s.Answer("run reject", n.ID), rerunsOf(r, n))
		} else if noNote {
			fmt.Fprintf(&b, "\n## Decide\n\n%s    %s --reason \"...\" | --decisions <file>\n\n"+
				"Approving takes no note here: nothing after this gate reads decisions, so the work stands as it is. "+
				"A rejection re-runs %s with the reason, which is how to change it. It takes a decisions file instead (--decisions FILE, "+
				"ygg.decisions/v1): the reason, and answers to the design's open questions by their ids.\n", approve, s.Answer("run reject", n.ID), rerunsOf(r, n))
		} else {
			fmt.Fprintf(&b, "\n## Decide\n\n%s    %s --reason \"...\" | --decisions <file>\n\n"+
				"A rejection re-runs %s with the reason. Either takes a decisions file instead (--decisions FILE, ygg.decisions/v1): "+
				"decisions under ids of your own, answers to the design's open questions by their ids, and for a rejection the reason. "+
				"The decisions hold for every later stage%s\n", approve, s.Answer("run reject", n.ID), rerunsOf(r, n), cite)
		}
		if i := indexOf(r.Nodes(), n.Reruns); i >= 0 && r.Nodes()[i].Kind == schema.KindLoop {
			b.WriteString("\n" + overruleText)
		}
	}
	if err := os.MkdirAll(filepath.Join(r.Dir, "gates"), 0o755); err != nil {
		return "", err
	}
	return rel, os.WriteFile(filepath.Join(r.Dir, rel), []byte(b.String()), 0o644)
}

// specAfter reports whether a node after the run's position writes a spec (ygg.spec/v1): the owner check then holds
// that spec to the decisions given at the gate there.
func specAfter(r *run.Run) bool {
	return slices.ContainsFunc(r.Nodes()[r.State.Position+1:], func(m schema.Node) bool { return schema.Contract(m.Output) == schema.ContractSpec })
}

// gateSection is what a gate shows of the output node kept, for the person who decides there to read: a design's
// open questions, the owner decisions a spec still does not cite after it went back once (ownercheck.go), and a reuse
// review's verdict and its items. It is "" for any other output. The fields are made
// safe as in a view (mdsafe), so none can pass for a section of the gate file.
func gateSection(r *run.Run, node string) (string, error) {
	var b strings.Builder
	switch schema.Contract(r.State.Outputs[node].Contract) {
	case schema.ContractDesign:
		d, err := loadOutput[schema.Design](r, node)
		if err != nil {
			return "", err
		}
		b.WriteString("\n## Open questions of the design\n\n")
		if d.Blocked != nil {
			b.WriteString(mdsafe.Text("The design is blocked: "+d.Blocked.Reason) + "\n\n")
		}
		if len(d.OpenQuestions) == 0 {
			b.WriteString("None.\n")
		}
		for _, q := range d.OpenQuestions {
			b.WriteString("- " + mdsafe.Item(mdsafe.After(mdsafe.Line(q.ID)+": ", q.Question)+"\n(Who can answer: "+mdsafe.Line(q.WhoCanAnswer)+")", 2) + "\n")
		}
	case schema.ContractSpec:
		missing, err := uncited(r, node)
		if err != nil || len(missing) == 0 {
			return "", err
		}
		fmt.Fprintf(&b, "\n## Owner decisions the spec does not cite\n\nThe spec %s does not cite these decisions of the product owner, "+
			"although Odin sent it back once to cite them:\n\n", node)
		for _, id := range missing {
			b.WriteString("- " + mdsafe.Line(id) + "\n")
		}
		b.WriteString("\nApproving accepts the spec as it is. A rejection runs it again with your reason, and Odin checks it again.\n")
	case schema.ContractReuseReview:
		rv, err := loadOutput[schema.ReuseReview](r, node)
		if err != nil {
			return "", err
		}
		b.WriteString("\n## Reuse review\n\n")
		if rv.Blocked != nil {
			b.WriteString(mdsafe.Text("The reuse review is blocked: "+rv.Blocked.Reason) + "\n\n")
		}
		if rv.Verdict != "" {
			b.WriteString(mdsafe.Text("The verdict: "+rv.Verdict) + "\n\n")
		}
		if len(rv.Items) == 0 {
			b.WriteString("It lists no findings.\n")
		}
		for _, it := range rv.Items {
			b.WriteString("- " + mdsafe.Item("Task "+it.Task, 2) + "\n  - " + mdsafe.Item("Adds: "+it.Adds, 4) + "\n  - " +
				mdsafe.Item("Already done by: "+it.AlreadyDoneBy, 4) + "\n  - " + mdsafe.Item("Smallest change: "+it.SmallestChange, 4) + "\n")
		}
	}
	return b.String(), nil
}

func pending(r *run.Run, gateID string) error {
	if r.State.Pending == "" {
		return fmt.Errorf("run %s isn't waiting at an approval point", r.State.ID)
	}
	if at := r.State.WaitsAt(); at != gateID {
		return fmt.Errorf("run %s is waiting at %s, not %s", r.State.ID, at, gateID)
	}
	return nil
}

// Approve records the decision on the pending approval point, with what the person gave (d: decisions and answers,
// no reason; empty for nothing), and Advance continues: past a gate node, whose decisions every later stage reads; or,
// at a hard stop a node raised, with that node again. At policy-violation the leaf goes back to its checkpoint first;
// at shrink-guard the move lands once without the guard. At a stop that runs a stage again, what the person gave is
// the stage's rejection. The ledger's gate_approved event carries d.
func Approve(ctx context.Context, r *run.Run, gateID string, d schema.Decisions) error {
	if err := pending(r, gateID); err != nil {
		return err
	}
	if err := checkGiven(r, d, false); err != nil {
		return err
	}
	s := r.State
	if s.PendingGate == gungnir.GatePartDone {
		return approvePart(ctx, r, d)
	}
	n := r.Nodes()[s.Position]
	if takesNoNote(r, n) && (len(d.Decisions) > 0 || len(d.Answers) > 0) {
		return fmt.Errorf("gate %s: nothing after it reads decisions, so a note or decisions given with an approval change nothing, "+
			"and %s stands as it is. To change it, reject with a reason: %s --reason \"...\"", n.ID, n.Reruns, s.Answer("run reject", n.ID))
	}
	if rulingStop(r) {
		return approveRuling(r, gateID, d) // a ruling's stop at its loop, in a graph with no scenarios gate
	}
	if n.Kind == schema.KindLoop && s.PendingGate == gungnir.GateEscalation {
		rec := s.Loops[n.ID]
		if disputed(rec) {
			return fmt.Errorf("loop %s stopped because its implementer disputed the binding contract, and only a ruling settles that: "+
				"reject the stop with your ruling (--reason), which writes the contract and the scenarios again and stops at the scenarios gate with the change", n.ID)
		}
		if rec != nil && rec.Escalation != nil && rec.Escalation.Reason == jormungandr.ReasonCheckUnavailable {
			return fmt.Errorf("loop %s stopped because its check %s could not run, and a check that did not run has passed nothing; "+
				"when the service answers again, reject the stop to run the checks again", n.ID, rec.Escalation.Check)
		}
		if rec == nil || rec.Escalation == nil || !approvableReason(rec.Escalation.Reason) {
			return fmt.Errorf("loop %s stopped because a reviewer's answer can't be read, and an answer nobody can read is not an approval; "+
				"fix the reviewer or its prompt, and then reject the stop to ask it again", n.ID)
		}
	}
	// The rejection of a stage this approval runs again, rendered before anything is recorded: at the secret stop the
	// findings set at the stop and then what the person gave; at a blocked output's, what they gave.
	var rejection string
	var err error
	switch {
	case n.Kind == schema.KindPublish && s.PendingGate == gungnir.GateRealSecrets:
		rejection, err = rejectionText(r, d, "", false)
		if rejection != "" {
			rejection = "\n\n" + rejection
		}
		rejection = s.Reasons[n.From] + rejection
	case blockedStop(n, s.PendingGate):
		rejection, err = rejectionText(r, d, blockedRetry, false)
		rejection = rulingAnswer(r, n.From, rejection) // a step a ruling runs again keeps the ruling
	case n.Kind == schema.KindLoop && s.PendingGate == gungnir.GateEscalation:
		rejection, err = rejectionText(r, d, "", false) // the note, which is the ruling the loop's sessions read if it runs again
	case n.Kind == schema.KindGate && s.Dispute != nil && s.Dispute.Unready != "":
		return fmt.Errorf("the plan does not fit the contract and the scenarios written again by the ruling (the gate's page lists why), "+
			"and the plan is not written again: reject the gate with a reason (--reason), which runs %s again to fit the plan", rerunsOf(r, n))
	}
	if err != nil {
		return err
	}
	seen, err := seenOf(r, d)
	if err != nil {
		return err
	}
	if err := r.Log(gungnir.Event{Name: gungnir.EventGateApproved, Node: gateID, Gate: gateID, Note: noteOf(d), Seen: seen}); err != nil {
		return err
	}
	reached("gate_approved")
	switch {
	case n.Kind == schema.KindGate:
		// What a person gives at a gate is the product owner's word (spec §7.2); what they give at any other stop is
		// about that stop: on the event, and the rejection of a stage the stop runs again.
		if err := keepDecisions(r, n.ID, d); err != nil {
			return err
		}
		s.Position++
	case n.Kind == schema.KindLoop && s.PendingGate == gungnir.GateEscalation:
		// The operator accepts the work with its findings open. They stay open in the ledger: only their
		// source can close a finding.
		rec := s.Loops[n.ID]
		attempts := rec.State.Attempt // a loop stopped in its ladder (a blocked reviewer) is still in the attempt it judged
		if rec.State.Phase == jormungandr.PhaseImplement {
			attempts--
		}
		rec.State.Passed, rec.Escalation = true, nil
		s.Summaries[n.ID] = fmt.Sprintf("accepted by the operator after %d attempt(s), with %d finding(s) open", attempts, len(rec.State.Book.Open()))
		dropLoopReasons(s, n)
		if rejection != "" {
			// Change given-up-tasks, §7.2: the note is the operator's ruling on this work. It is kept for the loop's
			// sessions, in case the loop runs again (a rejection at the task's gate, a refusal that returns to it),
			// until the loop passes.
			s.Rulings[n.ID] = rejection
			// A loop that passed runs again in the attempt after the one its state stands at (Reopen).
			givenBefore(&s.RulingsGiven, n.ID, rec.State.Attempt+1)
		}
		s.Position++
	case n.Kind == schema.KindPublish && s.PendingGate == gungnir.GateRealSecrets:
		// The founder's rule (2026-10-24): the output a scan stopped is kept as Odin validated it, so its source runs
		// again, with the finding as its rejection (set at the stop, and what the person gave after it), and writes it
		// again without what was found. Its new output is kept, published and scanned again; nothing is published while
		// a finding stands.
		s.Reasons[n.From] = rejection
		if err := runAgainFrom(r, n.From, false); err != nil {
			return err
		}
	case n.Kind == schema.KindFanout && blockedStop(n, s.PendingGate):
		// A blocked screen (change ui-design-per-screen): the node runs again, and the screen that was blocked is
		// asked again alone, with what the person gave as its rejection. The screens that stand are kept.
		if rec := s.Fanouts[n.ID]; rec != nil && rec.Blocked != "" && len(n.Body) == 1 {
			s.Reasons[sessionKey(n, rec.Blocked)] = rejection
		}
	case blockedStop(n, s.PendingGate):
		// A blocked output (ruling R43; a plan at the tasks node, R44): its stage said what only a person can give,
		// and what the person gave is the answer. The stage runs again with it as its rejection.
		s.Reasons[n.From] = rejection
		if err := runAgainFrom(r, n.From, false); err != nil {
			return err
		}
	case run.Quarantines(s.PendingGate) && n.Repo == "":
		// A node that works in the project: nothing in a leaf to put back, and the node runs again.
	case run.Quarantines(s.PendingGate):
		rec := s.Leaves[n.Repo]
		l, err := r.Leaf(n.Repo)
		if err != nil {
			return err
		}
		if err := l.Reset(ctx, rec.Branch, rec.Checkpoint); err != nil {
			return err
		}
	case s.PendingGate == gungnir.GateShrinkGuard:
		s.Waived[n.ID] = true
	case s.PendingGate == gungnir.GateGuardrailChange:
		s.GuardWaived[n.ID] = true // for the next guarded change of this node, and nothing after it
	}
	s.Pending, s.PendingGate, s.Reviewing, s.Status = "", "", "", run.StatusRunning
	return r.Save()
}

// Rejectable reports whether the run's pending stop takes a rejection: a gate node does, and so does a
// loop that gave up. A hard stop that a node raised takes approve only, or a new run (spec §7.2).
func Rejectable(r *run.Run) bool {
	s := r.State
	if s.Pending == "" || s.Position >= len(r.Nodes()) || s.PendingGate == gungnir.GatePartDone {
		return false
	}
	n := r.Nodes()[s.Position]
	return n.Kind == schema.KindGate || (n.Kind == schema.KindLoop && s.PendingGate == gungnir.GateEscalation)
}

// approvableReason is true for the reasons a person can rule on: attempts that ran out, a dispute no check
// settled, and an implementer or a reviewer that answered it could not do its work. A reviewer whose answer
// can't be read is not one: nobody can approve on its behalf. A check that could not reach its service is not one
// either: it did not run, so it passed nothing (spec §7.3).
func approvableReason(reason string) bool {
	switch reason {
	case jormungandr.ReasonExhausted, jormungandr.ReasonDisputed, jormungandr.ReasonBlocked, jormungandr.ReasonReviewerBlocked:
		return true
	}
	return false
}

// Approvable reports whether the pending stop takes an approval. A loop that gave up because a
// reviewer's answer can't be read does not: that is not a decision a person can take for the reviewer. A loop
// that stopped because a check could not run does not either.
func Approvable(r *run.Run) bool {
	s := r.State
	if s.Pending == "" || s.Position >= len(r.Nodes()) {
		return false
	}
	n := r.Nodes()[s.Position]
	if d := s.Dispute; d != nil && (rulingStop(r) || n.Kind == schema.KindGate && n.Gate == gungnir.GateScenarios) {
		return d.Unready == "" // a ruling's stop takes no approval while the kept plan does not fit it
	}
	if n.Kind == schema.KindLoop && s.PendingGate == gungnir.GateEscalation {
		rec := s.Loops[n.ID]
		return rec != nil && rec.Escalation != nil && approvableReason(rec.Escalation.Reason)
	}
	return true
}

// Reject sends back what the person gave (spec §7.2): d, whose reason is required, with any decisions and answers,
// rendered as the rejection (rejectionText). At a gate it goes into the node the gate re-runs: Advance re-runs it with
// the rejection in its prompt, then reaches the gate again; every loop from that node up to the gate starts over; and
// the decisions and answers are the gate's, which every later stage reads. At a loop that gave up (spec §7.3) the
// rejection goes to the loop's implementer, and the loop gets a full set of attempts again, with its findings. At a
// loop that stopped because a check could not reach its service (check-unavailable) nothing was judged: the ladder
// runs again on the same work, in the attempt it stands in, the loop gets no attempt it did not have, and the reason
// goes to no session. A hard stop a node raised takes no rejection: approve it, or start a new run to drop the work.
// The ledger's gate_rejected event carries d.
func Reject(ctx context.Context, r *run.Run, gateID string, d schema.Decisions) error {
	return RejectOverruling(ctx, r, gateID, d, nil)
}

// RejectOverruling is Reject, with the findings the person's reason overrules (spec §4.6): overrule holds their ids.
// Each is an open finding of a reviewer in the loop the rejection sends the work back to: the loop that gave up, or
// the loop a gate runs again. It closes as overruled, with the reason as its proof, before the loop goes on, and the
// ledger gets a finding_overruled event that says a person did it. Every id is checked before anything is written:
// an id that is not an open finding of that loop, a finding of a check, an id given twice, or a stop that sends the
// work back to no loop refuses the whole rejection, and the run and its ledger stay as they were. Words never
// overrule a check.
//
// A gate's rejection starts its loop over, with a new record. What a person overruled in the old one goes into the
// new one, so the ruling holds there: the reviewer's repeat of the claim at the same location does not reopen it.
func RejectOverruling(ctx context.Context, r *run.Run, gateID string, d schema.Decisions, overrule []string) error {
	if err := pending(r, gateID); err != nil {
		return err
	}
	s := r.State
	nodes := r.Nodes()
	if !Rejectable(r) {
		if s.PendingGate == gungnir.GatePartDone {
			return rejectPart(ctx, r)
		}
		return fmt.Errorf("%s stopped at the hard approval point %s, which takes approve; to drop the work, start a new run", gateID, s.PendingGate)
	}
	if err := checkGiven(r, d, true); err != nil {
		return err
	}
	n := nodes[s.Position]
	if n.Kind == schema.KindLoop && (disputed(s.Loops[n.ID]) || rulingStop(r)) && len(overrule) > 0 {
		return fmt.Errorf("loop %s stopped because its implementer disputed the binding contract: a ruling starts the task again with no finding open, so it overrules none", n.ID)
	}
	reason, err := rejectionText(r, d, "", n.Kind == schema.KindGate) // a loop's stop is not a gate: its decisions are not kept
	if err != nil {
		return err
	}
	loop, err := overruledLoop(r, n, overrule)
	if err != nil {
		return err
	}
	seen, err := seenOf(r, d, overrule)
	if err != nil {
		return err
	}
	if err := r.Log(gungnir.Event{Name: gungnir.EventGateRejected, Node: gateID, Gate: gateID, Note: noteOf(d), Seen: seen}); err != nil {
		return err
	}
	if loop != nil {
		if err := overruleByPerson(r, *loop, d.Reason, overrule); err != nil {
			return err
		}
	}
	if n.Kind == schema.KindLoop {
		rec := s.Loops[n.ID]
		if rulingStop(r) {
			// A ruling's stop at its loop: the reason is a further ruling, and both steps run again.
			if err := rejectRuling(r, "the stop of loop "+n.ID, reason); err != nil {
				return err
			}
		} else if disputed(rec) {
			// The reason is the person's ruling on the contract (spec §7.1): the contract and scenarios steps run again.
			if err := startRuling(r, n, rec, reason); err != nil {
				return err
			}
		} else if rec.Escalation == nil || rec.Escalation.Reason != jormungandr.ReasonCheckUnavailable {
			key := loopRejectionKey(n, rec.Escalation)
			s.Reasons[key] = reason
			// The first session that reads the reason is of the attempt the loop stands at: the implementer's next
			// attempt, or the reviewer asked again in the attempt it could not judge. An implementer whose loop stopped
			// in its ladder (a dispute no check settles) reads it one attempt later, after the ladder ran again.
			first := rec.State.Attempt
			if key == n.ID && rec.State.Phase == jormungandr.PhaseLadder {
				first++
			}
			givenBefore(&s.ReasonsGiven, key, first)
			rec.State.Extend(loopConfig(n))
		}
		rec.Escalation = nil
	} else {
		if s.Dispute != nil {
			// The scenarios gate of a ruling on a disputed contract: both steps run again, and keep the ruling.
			if err := rejectRuling(r, "the scenarios gate", reason); err != nil {
				return err
			}
		} else {
			target, kept := personRulings(r, n.Reruns)
			s.Reasons[n.Reruns] = reason
			if err := runAgainFrom(r, n.Reruns, true); err != nil {
				return err
			}
			if len(kept) > 0 {
				rec := &run.LoopRecord{State: *jormungandr.NewState(loopConfig(target))}
				rec.State.Book.Records = kept
				s.Loops[target.ID] = rec
			}
		}
		if err := keepDecisions(r, n.ID, d); err != nil {
			return err
		}
	}
	s.Pending, s.PendingGate, s.Reviewing, s.Status = "", "", "", run.StatusRunning
	return r.Save()
}

// givenBefore records, in m, that the text kept under key was given before attempt of its loop (run.State.ReasonsGiven,
// RulingsGiven). A state read from before the fields may have no map yet.
func givenBefore(m *map[string]int, key string, attempt int) {
	if *m == nil {
		*m = map[string]int{}
	}
	(*m)[key] = attempt
}

// loopRejectionKey is the session a person's rejection of loop n's escalation e goes to: the reviewer's, for
// reviewer-blocked and reviewer-unreadable, as the person answered the reviewer that could not answer (ruling R52,
// amended); the implementer's, under the loop's id, otherwise.
func loopRejectionKey(n schema.Node, e *run.Escalation) string {
	if e != nil && (e.Reason == jormungandr.ReasonReviewerBlocked || e.Reason == jormungandr.ReasonUnreadable) && e.Reviewer != "" {
		return n.SessionKey(schema.Reviewer{ID: e.Reviewer})
	}
	return n.ID
}

// runAgainFrom moves the run back from the node it stands at to target, which runs again with its reason in
// s.Reasons. Every loop from the target up to where the run stood starts over: the work under a loop that passed
// changes when a node before it runs again (review I2). The nodes before target are kept. A person's rejection at a
// gate (rejected) drops what the gates in between were given, as the run meets them again; a re-run from a hard stop
// (a secret, a blocked output) keeps it, since nobody went back on those decisions (ruling R50). What was given at a
// UI gate is the exception: it is about the prototypes it showed, so it goes whenever their design runs again.
func runAgainFrom(r *run.Run, target string, rejected bool) error {
	s, nodes := r.State, r.Nodes()
	at := s.Position
	s.Position = indexOf(nodes, target)
	past := map[string]bool{}
	for _, m := range nodes[s.Position:at] {
		if m.Kind == schema.KindGate {
			past[m.ID] = true
		}
		if m.Kind == schema.KindLoop {
			delete(s.Loops, m.ID)
			if m.ID != target {
				delete(s.Rulings, m.ID) // the run goes back past the loop: a note kept of its work goes with the record
				delete(s.RulingsGiven, m.ID)
				continue
			}
			// The target loop starts over: what a person gave it, the reason that sends it back and a note kept of
			// its work, was given before its new first attempt (change review-loop, §7.2).
			if strings.TrimSpace(s.Reasons[m.ID]) != "" {
				givenBefore(&s.ReasonsGiven, m.ID, 1)
			}
			if strings.TrimSpace(s.Rulings[m.ID]) != "" {
				givenBefore(&s.RulingsGiven, m.ID, 1)
			}
		}
		delete(s.Returns, m.ID) // a rejection is a fresh start: a refusal may go back again
	}
	if !rejected {
		past = uiGatesOf(nodes, nodes[s.Position:at])
	}
	dropDecisions(s, past)
	return replan(r, nodes[s.Position:at])
}

// uiGatesOf are the ids of the UI gates of nodes that are among again and review a node that is too: that design is
// made again, and the gate is met again.
func uiGatesOf(nodes, again []schema.Node) map[string]bool {
	gates := map[string]bool{}
	for _, m := range again {
		if m.Kind == schema.KindGate && m.Gate == gungnir.GateUI && indexOf(again, m.Reruns) >= 0 {
			gates[m.ID] = true
		}
	}
	return gates
}

// blockedRetry is the rejection of a stage whose blocked output a person sent back with no note.
const blockedRetry = "A person read the blocked reason and sent it back to try again."

// blockedStop reports whether node n stopped at gate g for a blocked output of its source: a publish (ruling R43),
// or the tasks node for a blocked plan (R44), or a fanout for the blocked session of one item. All stop at external-input: a person gives what the stage lacks.
func blockedStop(n schema.Node, g gungnir.Gate) bool {
	return (n.Kind == schema.KindPublish || n.Kind == schema.KindTasks || n.Kind == schema.KindFanout) && g == gungnir.GateExternalInput
}

// hardStop is a node that stops the run at a hard approval point itself: work it left breaks a
// sandbox rule (policy-violation), or a generated file shrank (shrink-guard). Hard approval points
// stop in every mode.
type hardStop struct {
	gate  gungnir.Gate
	err   error
	guard *shownGuard // guardrail-change: what the approval covers
}

func (h *hardStop) Error() string { return h.err.Error() }

// journalCap reports whether err is the per-day cap that can't be kept because the day's spend
// journal can't be read or written: raising a cap or waiting for the next day doesn't lift it.
func journalCap(err error) bool {
	c, ok := jormungandr.IsCap(err)
	return ok && c.Dimension == gungnir.CapJournal
}

// stopHard stops the run at node n for the hard approval point h, as a gate node stops: a gate file,
// gate_pending, and the run saved as stopped.
func stopHard(ctx context.Context, r *run.Run, n schema.Node, h *hardStop) (Outcome, error) {
	newStop(r, n, h.gate)
	s := r.State
	attempt := s.Attempts[n.ID]
	rel := filepath.Join("gates", fmt.Sprintf("%s-%d.md", n.ID, attempt))
	var b strings.Builder
	fmt.Fprintf(&b, "# Hard stop at node %s (%s)\n\n", n.ID, h.gate)
	why := h.err.Error()
	if blockedStop(n, h.gate) {
		why = mdsafe.Text(why) // an agent's words
	}
	if h.gate == gungnir.GateGuardrailChange {
		why = strings.TrimSuffix(mdsafe.Fenced("", why), "\n") // an agent names the paths
	}
	fmt.Fprintf(&b, "- Run: %s\n- Mode: %s\n- Time: %s\n\n## Why\n\n%s\n\n", s.ID, s.Mode,
		time.Now().UTC().Format(time.RFC3339), why)
	fmt.Fprintf(&b, "## Decide\n\n    %s [--note \"...\" | --decisions <file>]\n\n", s.Answer("run approve", n.ID))
	switch {
	case n.Kind == schema.KindPublish && h.gate == gungnir.GateRealSecrets:
		fmt.Fprintf(&b, "Nothing was published, and nothing is while a finding stands. What the scan found is in the output of %s. "+
			"Approving runs %s again, the node whose output this is, with the findings above (the rule and the place, never the text) as its rejection: "+
			"its agent writes the output again without the flagged text, and Odin keeps it, publishes it and scans it again. "+
			"The stages before %s are kept. To drop the work, start a new run.\n", n.From, n.From, n.From)
		for _, m := range r.Nodes()[:s.Position] {
			if m.Kind == schema.KindGate && m.Gate == gungnir.GateUI && m.Reruns == n.From {
				fmt.Fprintf(&b, "\nWhat was given at %s was about the design being replaced and no longer holds, so flagged text of yours goes with it: "+
					"the new design is reviewed there again.\n", m.ID)
			}
		}
	case blockedStop(n, h.gate) && n.Kind == schema.KindFanout:
		b.WriteString("No design was joined. The session of the screen named above says what it needs that only a person can give. " +
			"Give it in the note: approving runs the node again, and only the screens with no kept answer run: the blocked screen is asked again with the note " +
			"as its rejection (with no note, it is told that a person read the blocked reason and sent it back to try again). The screens already done are kept.\n")
	case blockedStop(n, h.gate):
		if n.Kind == schema.KindTasks {
			b.WriteString("No task was made. ")
		} else {
			b.WriteString("Nothing was published. ")
		}
		fmt.Fprintf(&b, "%s says above what it needs that only a person can give. Give it in the note: approving runs %s again, "+
			"with the note as its rejection (with no note, it is told that a person read the blocked reason and sent it back to try again), "+
			"and the stages before %s are kept.\n", n.From, n.From, n.From)
	case run.Quarantines(h.gate) && n.Repo == "":
		fmt.Fprintf(&b, "Approving runs %s again.\n", n.ID)
	case run.Quarantines(h.gate):
		fmt.Fprintf(&b, "Until then the leaf %s stays as the node left it, for investigation. Approving puts it back to its last checkpoint and runs %s again; what the node wrote is not saved.\n", n.Repo, n.ID)
	case h.gate == gungnir.GateBudgetCap && journalCap(h.err) && len(s.PendingSpend) > 0:
		// A session's spend the journal couldn't take (review I4): the session ran, and its leaf was put back.
		c, _ := jormungandr.IsCap(h.err)
		fmt.Fprintf(&b, "The spend journal can't be written (%s), so the per-day cap can't be kept. "+
			"ygg doctor checks only today's journal file, and a pending spend goes to the file of the day it was spent: the reason above names the path that failed. "+
			"The session's usage is kept in run.json, and is written to the journal first when the run goes on. ", c.Note)
		if len(r.SetAside) == 0 {
			b.WriteString("The session left no uncommitted changes to set aside. ")
		} else {
			fmt.Fprintf(&b, "The session's uncommitted changes were set aside:\n\n- %s\n\n", strings.Join(r.SetAside, "\n- "))
		}
		fmt.Fprintf(&b, "Once the journal can be written, approve: the run runs %s again.\n", n.ID)
	case h.gate == gungnir.GateBudgetCap && journalCap(h.err):
		// The day's journal can't be read: no session started.
		fmt.Fprintf(&b, "Nothing is lost: the work so far is committed and the run can go on. The day's spend journal can't be read, so the per-day cap can't be kept. "+
			"Fix what the reason above names (ygg doctor checks the journal), and then approve: the run goes on with %s.\n", n.ID)
	case h.gate == gungnir.GateBudgetCap:
		fmt.Fprintf(&b, "Nothing is lost: the work so far is committed and the run can go on. Approving does not lift a cap that is still reached. "+
			"Raise the cap in factory.yaml (budget: per_run or per_day), or wait until the day's spend starts over, and then approve: the run goes on with %s.\n", n.ID)
		if run.ConfigInProject(r.State.ConfigPath) {
			fmt.Fprintf(&b, "The config lies in a project, so name it when you approve after a change: %s\n", shell.Line("--config", r.State.ConfigPath))
		}
	case h.gate == gungnir.GateGuardrailChange:
		what, yet := "land", "Nothing has landed yet."
		switch n.Kind {
		case schema.KindPointer:
			what, yet = "move", "Nothing has moved yet."
		case schema.KindPublish:
			what, yet = "publication", "Nothing has been published yet."
		case schema.KindInit:
			what, yet = "change", "They are not on main yet."
		}
		fmt.Fprintf(&b, "The paths above are guarded, by a guardrails.yaml or, where it says so, by ygg itself, and this %s would change them. %s "+
			"Approving lets this %s go through, as the work stands, for this one only: a later %s of this node is checked again. "+
			"Read the paths and what each guards before you approve.\n", what, yet, what, what)
		switch g := h.guard; {
		case g.approved && g.shown == "":
			b.WriteString("\nThe approval given before was for a stop of an older ygg, which kept no record of what it showed: read this one and approve again.\n")
		case g.approved:
			b.WriteString("\nThe guarded change that was approved here before is now another one, so this stop shows the new one.\n")
		}
		b.WriteString("\n" + h.guard.shows() + "\n")
		switch n.Kind {
		case schema.KindMerge:
			b.WriteString("Main may move while you read: when that changes what would land in a guarded path, the run stops here again and shows it.\n")
		case schema.KindPointer:
			b.WriteString("A generated file that the checks are still to make is not in it: the run stops here again once it is. " +
				"When what the move would commit in a guarded path changes while you read, the run stops here again and shows it.\n")
		default:
			b.WriteString("When what the run would write in a guarded path is another change by then, the run stops here again and shows it.\n")
		}
	default:
		b.WriteString("Approving lands this move with the generated files as they are.\n")
	}
	b.WriteString("A hard stop takes no rejection: to drop the work, start a new run.\n")
	if err := os.MkdirAll(filepath.Join(r.Dir, "gates"), 0o755); err != nil {
		return Outcome{}, err
	}
	if err := os.WriteFile(filepath.Join(r.Dir, rel), []byte(b.String()), 0o644); err != nil {
		return Outcome{}, err
	}
	ev := gungnir.Event{Name: gungnir.EventGatePending, Node: n.ID, Attempt: attempt, Gate: n.ID, GateFile: rel,
		Note: fmt.Sprintf("%s: %v", h.gate, h.err)}
	if err := r.Log(ev); err != nil {
		return Outcome{}, err
	}
	s.Status, s.Pending, s.PendingGate = run.StatusStopped, n.ID, h.gate
	if err := recordShown(ctx, r, rel); err != nil {
		return Outcome{}, err
	}
	return Outcome{Status: run.StatusStopped, Gate: n.ID}, r.Save()
}

// indexOf returns the position of the node with the given id, or -1.
func indexOf(nodes []schema.Node, id string) int {
	for i, n := range nodes {
		if n.ID == id {
			return i
		}
	}
	return -1
}

// overruledLoop is the loop whose findings a rejection at node n overrules: n, for a loop that gave up, and the
// loop a gate runs again. It is nil when ids is empty. It refuses, before anything is written, a stop that sends the
// work back to no loop and every id that can't be overruled: an empty one, one given twice, one that is not an open
// finding of the loop, and a finding of a check (by its id, check-..., or by its source).
func overruledLoop(r *run.Run, n schema.Node, ids []string) (*schema.Node, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	loop := n
	if n.Kind == schema.KindGate {
		nodes := r.Nodes()
		i := indexOf(nodes, n.Reruns)
		if i < 0 || nodes[i].Kind != schema.KindLoop {
			return nil, fmt.Errorf("%s sends the work back to %s, which is no loop: a rejection overrules findings of a loop only", n.ID, n.Reruns)
		}
		loop = nodes[i]
	}
	rec := r.State.Loops[loop.ID]
	seen := map[string]bool{}
	for _, id := range ids {
		var f *jormungandr.Record
		if rec != nil {
			f = rec.State.Book.Records[id]
		}
		switch {
		case id == "":
			return nil, fmt.Errorf("an empty finding id can't be overruled: name each finding by its id")
		case seen[id]:
			return nil, fmt.Errorf("%s is named twice", id)
		case f == nil:
			return nil, fmt.Errorf("%s is not an open finding of the loop %s", id, loop.ID)
		case strings.HasPrefix(id, jormungandr.CheckPrefix) || slices.Contains(loop.Checks, f.Source):
			return nil, fmt.Errorf("%s is a finding of the check %s: a person's reason can't overrule a check", id, f.Source)
		case f.Status == gungnir.FindingFixed || f.Status == gungnir.FindingOverruled:
			return nil, fmt.Errorf("%s is not an open finding of the loop %s", id, loop.ID)
		}
		seen[id] = true
	}
	return &loop, nil
}

// overruleByPerson closes the findings ids of loop as overruled by a person, with reason as the proof of each, and
// writes a finding_overruled event for each. overruledLoop checked them. The attempt of each is the last one that
// ran. A dispute of such a finding that did not hold is dropped with it: the next attempt is not told of it.
func overruleByPerson(r *run.Run, loop schema.Node, reason string, ids []string) error {
	rec := r.State.Loops[loop.ID]
	attempt := min(rec.State.Attempt, rec.State.Limit)
	var changes []jormungandr.Change
	for _, id := range ids {
		cs, err := rec.State.Book.OverruleByPerson(attempt, id, reason, loop.Checks)
		if err != nil {
			return err
		}
		changes = append(changes, cs...)
	}
	rec.State.Rejected = slices.DeleteFunc(rec.State.Rejected, func(x jormungandr.Rejection) bool { return slices.Contains(ids, x.ID) })
	return (&loopSteps{r: r, n: loop, rec: rec}).Record(attempt, changes)
}

// personRulings are the findings a person overruled in the loop target, as the records of that loop when it starts
// over at its first attempt, and the loop's node. There are none when target is no loop or has no such finding.
func personRulings(r *run.Run, target string) (schema.Node, map[string]*jormungandr.Record) {
	nodes := r.Nodes()
	i := indexOf(nodes, target)
	if i < 0 || nodes[i].Kind != schema.KindLoop || r.State.Loops[target] == nil {
		return schema.Node{}, nil
	}
	kept := map[string]*jormungandr.Record{}
	for _, f := range ByPerson(&r.State.Loops[target].State) {
		f.Raised, f.Closed, f.Reopens = 1, 1, 0
		kept[f.ID] = &f
	}
	return nodes[i], kept
}

// readsDecisions reports whether a node's own input, one of its loop reviewers' or one in the body of a foreach lists
// decisions.
func readsDecisions(n schema.Node) bool {
	if slices.Contains(n.Input, schema.SourceDecisions) {
		return true
	}
	for _, rv := range n.Reviewers {
		if slices.Contains(rv.Input, schema.SourceDecisions) {
			return true
		}
	}
	return slices.ContainsFunc(n.Body, readsDecisions)
}

// decisionsReadAfter reports whether a node after position from reads decisions.
func decisionsReadAfter(nodes []schema.Node, from int) bool {
	return from+1 < len(nodes) && slices.ContainsFunc(nodes[from+1:], readsDecisions)
}

// takesNoNote reports whether approving the gate n can carry nothing: n is the plan gate, which a rejection sends back,
// and no node after it reads decisions, so a note or decisions given with the approval reach no stage and the plan
// stands as it is. Only a rejection changes it. The design and spec gates, whose later stages read decisions, take
// notes; any other gate keeps one as a record: see recordsOnly.
func takesNoNote(r *run.Run, n schema.Node) bool {
	return n.Kind == schema.KindGate && n.Gate == gungnir.GatePlan && n.Reruns != "" && !decisionsReadAfter(r.Nodes(), r.State.Position)
}

// recordsOnly reports whether a note given with the approval of the gate n is only kept in the ledger: n is not the
// plan, ui or scenarios gate, and no node after it reads decisions.
func recordsOnly(r *run.Run, n schema.Node) bool {
	return n.Kind == schema.KindGate && n.Gate != gungnir.GateUI && n.Gate != gungnir.GateScenarios && !takesNoNote(r, n) &&
		!decisionsReadAfter(r.Nodes(), r.State.Position)
}
