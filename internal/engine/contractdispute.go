package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/mdsafe"
	"github.com/ouroboric-dev/odin/internal/run"
)

// A disputed contract (change binding-contract-and-scenarios, spec §7.1, §7.3). An implementer that finds the binding
// contract wrong may not change it: it answers blocked with contract: true, and its loop escalates as
// contract-disputed. An unattended run gives the task up with that reason, as it gives up any task whose loop gave up
// (engine.go). Every other stop for it waits for a person's ruling: ygg run reject at the loop, whose reason is the
// ruling. The ruling runs the contract step and the scenarios step again, each with the ruling and the implementer's
// words as its rejection input, with their publish nodes, and the walk stops at the scenarios gate, whose page shows
// what changed; in a graph with no scenarios gate it stops at the loop again, with a page of its own (stopForRuling),
// so a ruling is never applied unseen. Once a person approves, Odin writes the new contract into both leaves (the API
// leaf's contract and the web leaf's copy) and starts the task again from its start. The nodes are found by their
// outputs and kinds, never by their ids. No other node runs again: the plan and the tasks that are done stay as they
// are, and readiness reads the plan against what the ruling wrote before any approval.

// ReasonContractDisputed is the escalation of a loop whose implementer answered blocked with contract: true, in a run
// with a binding contract (spec §7.3).
const ReasonContractDisputed = "contract-disputed"

// disputesDir is the folder of the run that keeps, for each ruling, what the contract and scenarios steps had written
// before it: disputes/1 for the first ruling, disputes/2 for the next.
const disputesDir = "disputes"

// disputed reports whether loop record rec stopped because its implementer disputed the binding contract.
func disputed(rec *run.LoopRecord) bool {
	return rec != nil && rec.Escalation != nil && rec.Escalation.Reason == ReasonContractDisputed
}

// ruledNodes are the ids of the nodes a ruling runs again: the node that writes the binding contract, the node that
// writes the scenarios, each publish node of either, and the scenarios gate.
// They are found by output and kind only: what the contract step wrote is not read here, since a ruling may leave it
// blocked or not yet valid, and it then flows on as outside a dispute (its publish node stops for a person).
func ruledNodes(r *run.Run) (map[string]bool, error) {
	c := contractNode(r)
	if c == "" {
		return nil, &nodeFailure{errors.New("a ruling on a disputed contract runs the contract step again, and the graph has no node that writes a binding contract")}
	}
	writers := map[string]bool{c: true}
	if sc := scenariosNode(r); sc != "" {
		writers[sc] = true
	}
	ruled := map[string]bool{}
	for _, n := range r.Nodes() {
		if writers[n.ID] || n.Kind == schema.KindPublish && writers[n.From] || n.Kind == schema.KindGate && n.Gate == gungnir.GateScenarios {
			ruled[n.ID] = true
		}
	}
	return ruled, nil
}

// contractNode is the id of the node that writes the binding contract (ygg.contract/v1), found by its output; "" when
// the graph has none. Unlike bindingOf, it reads no output.
func contractNode(r *run.Run) string {
	for _, n := range r.Nodes() {
		if schema.Contract(n.Output) == schema.ContractAPI {
			return n.ID
		}
	}
	return ""
}

// rulingGate reports whether a ruling stops at a scenarios gate: whether the graph has one. A graph with none stops at
// the disputed loop again (stopForRuling).
func rulingGate(r *run.Run) bool {
	return slices.ContainsFunc(r.Nodes(), func(n schema.Node) bool { return n.Kind == schema.KindGate && n.Gate == gungnir.GateScenarios })
}

// rulingStop reports whether the run stands at the stop a ruling makes at its loop, in a graph with no scenarios gate.
func rulingStop(r *run.Run) bool {
	d := r.State.Dispute
	return d != nil && d.Page != "" && r.State.Pending == d.Loop
}

// startRuling sends a person's ruling on the contract loop n's implementer disputed (rec's escalation) back to the
// contract and scenarios steps, and moves the walk to the first of the nodes it runs again. ruling is the person's
// reason, rendered as a rejection. What the two steps had written is copied first, for the scenarios gate to show
// the change.
func startRuling(r *run.Run, n schema.Node, rec *run.LoopRecord, ruling string) error {
	s, nodes := r.State, r.Nodes()
	ruled, err := ruledNodes(r)
	if err != nil {
		return err
	}
	before, err := keepBefore(r)
	if err != nil {
		return err
	}
	s.Dispute = &run.Dispute{Loop: n.ID, Task: n.Task, Detail: rec.Escalation.Detail, Ruling: ruling, Before: before}
	sendRuling(r, nodes, ruled, rulingRejection(s))
	return nil
}

// sendRuling gives text to the steps a ruling runs again as their rejection, and moves the walk to the first of the
// nodes it runs again.
func sendRuling(r *run.Run, nodes []schema.Node, ruled map[string]bool, text string) {
	s := r.State
	for _, m := range nodes {
		if !ruled[m.ID] {
			continue
		}
		delete(s.Returns, m.ID) // a rejection is a fresh start, as runAgainFrom makes it
		if schema.Contract(m.Output) == schema.ContractAPI || schema.Contract(m.Output) == schema.ContractScenarios {
			s.Reasons[m.ID] = text
		}
	}
	s.Position = slices.IndexFunc(nodes, func(m schema.Node) bool { return ruled[m.ID] })
}

// rejectRuling sends a ruling's stop back (the scenarios gate, or the loop's stop where the graph has no such gate,
// named by where): the ruling is about the contract, so both steps run again, with the ruling and then the stop's
// reason as their rejection, whether the person rejects what they wrote or a plan they no longer fit
// (Dispute.Unready). What they wrote before the ruling stays the change's base.
func rejectRuling(r *run.Run, where, reason string) error {
	s := r.State
	ruled, err := ruledNodes(r)
	if err != nil {
		return err
	}
	text := rulingRejection(s) + "\n\n" + mdsafe.Text("Then a person sent what you wrote back, at "+where+":") + "\n\n" + reason
	if s.Dispute.Unready != "" {
		text += "\n\n" + mdsafe.Text("The plan is not written again, and it did not fit what you wrote. Readiness found:") + "\n\n" + mdsafe.Text(s.Dispute.Unready)
	}
	s.Dispute.Unready = ""
	sendRuling(r, r.Nodes(), ruled, text)
	return nil
}

// rulingReadiness is what readiness finds wrong with the kept plan against the contract and scenarios a ruling wrote
// again: the tasks node's own reading of the plan (readPlan), with the same options; "" when the plan fits, or the
// graph has no tasks node.
// What it cannot read fails the node it stands at.
func rulingReadiness(ctx context.Context, r *run.Run) (string, error) {
	i := slices.IndexFunc(r.Nodes(), func(m schema.Node) bool { return m.Kind == schema.KindTasks })
	if i < 0 {
		return "", nil
	}
	_, _, _, _, refusal, err := readPlan(ctx, r, r.Nodes()[i])
	var nf *nodeFailure
	var hs *hardStop
	if err != nil && !errors.As(err, &nf) && !errors.As(err, &hs) {
		err = &nodeFailure{fmt.Errorf("readiness could not read the plan against the ruling: %w", err)}
	}
	return refusal, err
}

// rulingSteps names the steps a ruling runs again, for a person: the contract step, and the scenarios step.
func rulingSteps(r *run.Run) string {
	steps := "the contract step"
	if c := contractNode(r); c != "" {
		steps = c
	}
	if sc := scenariosNode(r); sc != "" {
		steps += " and " + sc
	}
	return steps
}

// rerunsOf is what a rejection of gate n runs again, for its page: the node it names, or while a ruling is in hand at
// the scenarios gate, both steps the ruling runs again.
func rerunsOf(r *run.Run, n schema.Node) string {
	if n.Gate == gungnir.GateScenarios && r.State.Dispute != nil {
		return rulingSteps(r)
	}
	return n.Reruns
}

// rulingWrites names, for a person, what a ruling writes again: "the contract and the scenarios", or "the contract" in
// a graph with no scenarios node.
func rulingWrites(r *run.Run) string {
	if scenariosNode(r) != "" {
		return "the contract and the scenarios"
	}
	return "the contract"
}

// capital is text with its first letter in upper case.
func capital(text string) string {
	if text == "" {
		return text
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

// rulingRejection is the rejection input the ruling in hand gives the contract and scenarios steps: what the
// implementer said, and the person's ruling.
func rulingRejection(s *run.State) string {
	d := s.Dispute
	return mdsafe.Text(fmt.Sprintf("The implementer of task %s answered that the binding contract is wrong. It may not change the contract, so it stopped, and said:", taskID(s, d.Task))) +
		"\n\n" + mdsafe.Text(d.Detail) + "\n\n" +
		mdsafe.Text("A person ruled on the dispute. Write your document again by the ruling; keep what the ruling does not touch as it is, its ids above all, since the plan's tasks name them:") +
		"\n\n" + d.Ruling
}

// keepBefore copies the outputs the contract and scenarios steps kept into the next free folder under disputesDir, and
// returns where each is, by node id, with the hash Odin kept it with.
func keepBefore(r *run.Run) (map[string]run.OutputRef, error) {
	nodes := []string{contractNode(r)}
	if sc := scenariosNode(r); sc != "" {
		nodes = append(nodes, sc)
	}
	k := 1
	for ; ; k++ {
		if _, err := os.Lstat(filepath.Join(r.Dir, disputesDir, strconv.Itoa(k))); errors.Is(err, fs.ErrNotExist) {
			break
		} else if err != nil {
			return nil, err
		}
	}
	dir := filepath.Join(disputesDir, strconv.Itoa(k))
	if err := os.MkdirAll(filepath.Join(r.Dir, dir), 0o755); err != nil {
		return nil, err
	}
	before := map[string]run.OutputRef{}
	for _, node := range nodes {
		ref, ok := r.State.Outputs[node]
		if !ok {
			continue
		}
		data, err := os.ReadFile(filepath.Join(r.Dir, filepath.FromSlash(ref.Path)))
		if err != nil {
			return nil, err
		}
		ref.Path = filepath.ToSlash(filepath.Join(dir, node+".json"))
		if err := os.WriteFile(filepath.Join(r.Dir, filepath.FromSlash(ref.Path)), data, 0o644); err != nil {
			return nil, err
		}
		before[node] = ref
	}
	return before, nil
}

// ruleStep moves the walk through a ruling on a disputed contract, before the node it stands at runs: past a node the
// ruling does not run again; or, once the walk is past the last node it does, to the end of the ruling
// (finishRuling) after its scenarios gate passed, or, in a graph with no such gate, to a stop at the loop for a
// person (stopForRuling), and to the end once a person approved it there. It returns the stop's outcome, or whether
// it moved. A run with no ruling in hand does nothing here.
func ruleStep(ctx context.Context, r *run.Run, nodes []schema.Node) (*Outcome, bool, error) {
	s := r.State
	if s.Dispute == nil {
		return nil, false, nil
	}
	if s.Dispute.Approved {
		return nil, true, finishRuling(ctx, r, nodes)
	}
	ruled, err := ruledNodes(r)
	if err != nil {
		return nil, false, err
	}
	last := -1
	for i, n := range nodes {
		if ruled[n.ID] {
			last = i
		}
	}
	switch {
	case s.Position > last && rulingGate(r):
		return nil, true, finishRuling(ctx, r, nodes)
	case s.Position > last:
		out, err := stopForRuling(ctx, r, nodes)
		return &out, false, err
	case ruled[nodes[s.Position].ID]:
		return nil, false, nil
	}
	s.Position++
	return nil, true, r.Save()
}

// disputeNode is the node a failure of a ruling fails: the disputed loop, or the node the walk stands at when the graph
// has no such loop.
func disputeNode(r *run.Run, nodes []schema.Node) schema.Node {
	if d := r.State.Dispute; d != nil {
		if i := indexOf(nodes, d.Loop); i >= 0 {
			return nodes[i]
		}
	}
	return nodes[min(r.State.Position, len(nodes)-1)]
}

// stopForRuling stops the run at the disputed loop again once a ruling wrote the contract again, in a graph with no
// scenarios gate: a ruling is never applied without a person seeing it and readiness passing (run-session ruling, in
// the review of odin#183). The page shows the dispute, the ruling, the contract before and after it, and what
// readiness finds wrong with the kept plan against it. It stops in every mode, unattended with escalation: stop
// included, as a person's stop: an approval applies the ruling, refused while readiness finds problems; a rejection
// is another ruling.
func stopForRuling(ctx context.Context, r *run.Run, nodes []schema.Node) (Outcome, error) {
	s, d := r.State, r.State.Dispute
	i := indexOf(nodes, d.Loop)
	if i < 0 {
		return Outcome{}, &nodeFailure{fmt.Errorf("the ruling on a disputed contract stops at the loop %s again, and the graph has no such node", d.Loop)}
	}
	n := nodes[i]
	s.Position = i
	newStop(r, n, gungnir.GateEscalation)
	unready, err := rulingReadiness(ctx, r)
	if err != nil {
		return Outcome{}, err
	}
	d.Unready = unready
	c, err := loadOutput[schema.APIContract](r, contractNode(r))
	if err != nil {
		return Outcome{}, &nodeFailure{err}
	}
	section, err := rulingSection(r)
	if err != nil {
		return Outcome{}, &nodeFailure{err}
	}
	k := 1
	for ; ; k++ {
		if _, err := os.Lstat(filepath.Join(r.Dir, "gates", fmt.Sprintf("%s-ruling-%d.md", n.ID, k))); errors.Is(err, fs.ErrNotExist) {
			break
		} else if err != nil {
			return Outcome{}, err
		}
	}
	rel := filepath.ToSlash(filepath.Join("gates", fmt.Sprintf("%s-ruling-%d.md", n.ID, k)))
	var b strings.Builder
	fmt.Fprintf(&b, "# A ruling at loop %s (%s)\n\n", n.ID, gungnir.GateEscalation)
	fmt.Fprintf(&b, "- Run: %s\n- Mode: %s\n- Time: %s\n- Reason: %s\n\n", s.ID, s.Mode, time.Now().UTC().Format(time.RFC3339), ReasonContractDisputed)
	b.WriteString("## The contract after the ruling\n\n" + mdsafe.Text(contractNode(r)+" wrote the contract again by the ruling:") + "\n\n" + mdsafe.Fenced("yaml", c.OpenAPI))
	b.WriteString(section)
	b.WriteString("\n## Decide\n\n")
	if d.Unready == "" {
		fmt.Fprintf(&b, "    %s [--note \"...\" | --decisions <file>]\n", s.Answer("run approve", n.ID))
	}
	fmt.Fprintf(&b, "    %s --reason \"...\" | --decisions <file>\n\n", s.Answer("run reject", n.ID))
	if d.Unready == "" {
		b.WriteString(mdsafe.Text(fmt.Sprintf("Approving writes the contract above into both leaves (the API leaf's contract and the web leaf's copy) "+
			"and starts task %s again from its start, with the ruling. ", taskID(s, d.Task))))
	} else {
		b.WriteString(mdsafe.Text("Approving is not offered while the plan does not fit. "))
	}
	b.WriteString(mdsafe.Text("A rejection is a further ruling: it runs "+rulingSteps(r)+" again, with the ruling and your reason, and the run stops here again.") + "\n")
	if err := os.MkdirAll(filepath.Join(r.Dir, "gates"), 0o755); err != nil {
		return Outcome{}, err
	}
	if err := os.WriteFile(filepath.Join(r.Dir, filepath.FromSlash(rel)), []byte(b.String()), 0o644); err != nil {
		return Outcome{}, err
	}
	d.Page = rel
	attempt := 0
	if rec := s.Loops[n.ID]; rec != nil {
		attempt = rec.State.Attempt
	}
	if err := r.Log(gungnir.Event{Name: gungnir.EventGatePending, Node: n.ID, Attempt: attempt, Gate: n.ID, GateFile: rel,
		Note: fmt.Sprintf("%s: %s", gungnir.GateEscalation, ReasonContractDisputed)}); err != nil {
		return Outcome{}, err
	}
	s.Status, s.Pending, s.PendingGate = run.StatusStopped, n.ID, gungnir.GateEscalation
	if err := recordShown(ctx, r, rel); err != nil {
		return Outcome{}, err
	}
	return Outcome{Status: run.StatusStopped, Gate: n.ID}, r.Save()
}

// approveRuling is a person's approval at a ruling's stop at its loop (stopForRuling): refused while readiness finds
// the kept plan does not fit; otherwise the walk applies the ruling next (finishRuling).
func approveRuling(r *run.Run, gateID string, dec schema.Decisions) error {
	s, d := r.State, r.State.Dispute
	if d.Unready != "" {
		return fmt.Errorf("the plan does not fit the contract written again by the ruling (the stop's page lists why), "+
			"and the plan is not written again: reject the stop with a reason (--reason), which runs %s again to fit the plan", rulingSteps(r))
	}
	seen, err := seenOf(r, dec)
	if err != nil {
		return err
	}
	if err := r.Log(gungnir.Event{Name: gungnir.EventGateApproved, Node: gateID, Gate: gateID, Note: noteOf(dec), Seen: seen}); err != nil {
		return err
	}
	d.Approved = true
	s.Pending, s.PendingGate, s.Reviewing, s.Status = "", "", "", run.StatusRunning
	return r.Save()
}

// rulingAnswer is the rejection of a step a ruling runs again, whose blocked answer a person answered at its publish
// node's stop: the ruling, then the person's answer. Outside a ruling, or for another step, it is the answer alone.
func rulingAnswer(r *run.Run, node, answer string) string {
	if r.State.Dispute == nil {
		return answer
	}
	if ruled, err := ruledNodes(r); err != nil || !ruled[node] {
		return answer
	}
	return rulingRejection(r.State) + "\n\n" + mdsafe.Text("Then you answered blocked, and a person answered:") + "\n\n" + answer
}

// finishRuling ends a ruling once a person approved it, at its scenarios gate or its stop at the loop: the disputed task's leaf goes back to where the task
// started, its work kept on a ref; the new contract is written into both leaves, on their mains, which the project
// records (copyContract, as init writes it); and the task starts again from its start, its loops with their attempts
// again and the ruling as their rejection input. Its task_started line in the ledger is the walk's, as for any task;
// what the task did before is kept on refs/ygg/<run>/disputed/<task> (taskRef).
func finishRuling(ctx context.Context, r *run.Run, nodes []schema.Node) error {
	s, d := r.State, r.State.Dispute
	i := indexOf(nodes, d.Loop)
	if i < 0 {
		return &nodeFailure{fmt.Errorf("the ruling on a disputed contract starts the loop %s again, and the graph has no such node", d.Loop)}
	}
	n := nodes[i]
	// Each step is safe to run again after a failure: the task's leaf is put back once (Back records it), and
	// copyContract finishes a leaf it wrote before (commitCopy).
	if d.Back == "" {
		ref, err := putTaskBack(ctx, r, n, "disputed")
		if err != nil {
			return err
		}
		d.Back = ref
		if err := r.Save(); err != nil {
			return err
		}
	}
	if err := copyContract(ctx, r, n); err != nil {
		return err
	}
	f := slices.IndexFunc(s.Features, func(f schema.FeatureRecord) bool { return f.Slug() == d.Task })
	if f >= 0 {
		s.Features[f].Status, s.Features[f].Why = schema.TaskTodo, ""
		if err := writeFeatures(r); err != nil {
			return err
		}
	}
	again := mdsafe.Text("An earlier attempt of this task answered that the binding contract is wrong, and said:") + "\n\n" + mdsafe.Text(d.Detail) + "\n\n" +
		mdsafe.Text("A person ruled on it. "+capital(rulingWrites(r))+" were written again by the ruling, both leaves hold the contract as it is now, "+
			"and the task starts again from its start. Build it by the contract as it is now. The ruling:") + "\n\n" + d.Ruling
	startOver(s, nodes, d.Task, again)
	s.Position = slices.IndexFunc(nodes, func(m schema.Node) bool { return m.Task == d.Task })
	s.Dispute = nil
	return r.Save()
}

// taskID is the id of the task whose node id is slug, as the plan gives it; slug itself when the run has no such task.
func taskID(s *run.State, slug string) string {
	if i := slices.IndexFunc(s.Features, func(f schema.FeatureRecord) bool { return f.Slug() == slug }); i >= 0 {
		return s.Features[i].ID
	}
	return slug
}

// disputeDecideText is the Decide section of the stop of loop n, whose implementer disputed the binding contract.
func disputeDecideText(r *run.Run, n schema.Node) string {
	steps, where := rulingSteps(r), "here again"
	if rulingGate(r) {
		where = "at the scenarios gate"
	}
	return "The implementer answered that the binding contract is wrong, for the reason above. It may not change the contract, and no check or reviewer judged the attempt.\n\n" +
		"    " + r.State.Command("run reject", n.ID) + " --reason \"...\" | --decisions <file>\n\n" +
		mdsafe.Text("The reason is your ruling. It runs "+steps+" again, each with your ruling and the implementer's words above as its rejection, "+
			"and the run stops "+where+" with the contract before and after. Approving there writes the contract into "+
			"both leaves (the API leaf's contract and the web leaf's copy) and starts this task again from its start, with your ruling. "+
			"If the contract is right as it is, say so in the ruling.") + "\n\n" +
		"Approving here is not offered: only a ruling settles a disputed contract. --overrule is not either: the task starts again with no finding open.\n"
}

// rulingSection is what the scenarios gate, or a ruling's stop at its loop, shows while a ruling is in hand: the dispute,
// the ruling, what readiness finds wrong with the kept plan, and the contract and the scenarios as they were before
// the ruling, beside the section above that shows them as they are now.
func rulingSection(r *run.Run) (string, error) {
	s, d := r.State, r.State.Dispute
	wrote, names, them, were := rulingWrites(r), "operations", "it", "was"
	if scenariosNode(r) != "" {
		names, them, were = "operations and scenarios", "them", "were"
	}
	var b strings.Builder
	b.WriteString("\n## What the ruling changed\n\n")
	b.WriteString(mdsafe.Text(fmt.Sprintf("The implementer of task %s (loop %s) answered that the binding contract is wrong, and said:", taskID(s, d.Task), d.Loop)) +
		"\n\n" + mdsafe.Text(d.Detail) + "\n\n" + mdsafe.Text("A person ruled:") + "\n\n" + d.Ruling + "\n\n" +
		mdsafe.Text("This page shows "+wrote+" above as the ruling wrote "+them+" again, and below as "+them+" "+were+" before it. "+
			"Approving writes the contract above into both leaves and starts the task again from its start. While the ruling is in hand, a rejection runs "+
			rulingSteps(r)+" again, with the ruling and your reason.") + "\n")
	if d.Unready != "" {
		b.WriteString("\n## The plan does not fit " + wrote + "\n\n" + mdsafe.Text("The ruling wrote "+wrote+" again, "+
			"and not the plan, whose tasks name their "+names+". Readiness reads the plan against what the ruling wrote and finds:") + "\n\n" +
			mdsafe.Text(d.Unready) + "\n\n" + mdsafe.Text("Approving is refused while the plan does not fit, in every mode. Reject this stop with a reason, "+
			"which runs "+rulingSteps(r)+" again to fit the plan:") + "\n\n" +
			"    " + s.Answer("run reject", r.Nodes()[s.Position].ID) + " --reason \"...\" | --decisions <file>\n")
	}
	cn := contractNode(r)
	now, err := loadOutput[schema.APIContract](r, cn)
	if err != nil {
		return "", err
	}
	b.WriteString("\n### The contract before the ruling\n\n")
	if ref, ok := d.Before[cn]; !ok {
		b.WriteString("None: " + mdsafe.Line(cn) + " had written no contract.\n")
	} else if c, err := readBefore[schema.APIContract](r, ref); err != nil {
		return "", err
	} else if c.OpenAPI == now.OpenAPI {
		b.WriteString("The same as after the ruling.\n")
	} else {
		b.WriteString(mdsafe.Fenced("yaml", c.OpenAPI))
	}
	sc := scenariosNode(r)
	ref, ok := d.Before[sc]
	if sc == "" || !ok {
		return b.String(), nil
	}
	old, err := readBefore[schema.Scenarios](r, ref)
	if err != nil {
		return "", err
	}
	scNow, err := loadOutput[schema.Scenarios](r, sc)
	if err != nil {
		return "", err
	}
	after := map[string]string{}
	for _, f := range scNow.Files {
		after[f.Name] = f.Text
	}
	b.WriteString("\n### The scenarios before the ruling\n\n")
	var changed []schema.FeatureFile
	for _, f := range old.Files {
		text, kept := after[f.Name]
		switch {
		case kept && text == f.Text:
			b.WriteString("- " + mdsafe.Line(f.Name) + ": the same as before the ruling\n")
		case kept:
			b.WriteString("- " + mdsafe.Line(f.Name) + ": changed; it was as below\n")
			changed = append(changed, f)
		default:
			b.WriteString("- " + mdsafe.Line(f.Name) + ": gone since the ruling; it was as below\n")
			changed = append(changed, f)
		}
	}
	for _, f := range scNow.Files {
		if !slices.ContainsFunc(old.Files, func(o schema.FeatureFile) bool { return o.Name == f.Name }) {
			b.WriteString("- " + mdsafe.Line(f.Name) + ": new since the ruling\n")
		}
	}
	for _, f := range changed {
		b.WriteString("\n### " + mdsafe.Line(f.Name) + " before the ruling\n\n" + mdsafe.Fenced("gherkin", f.Text))
	}
	return b.String(), nil
}

// readBefore reads an output a ruling kept from before it (keepBefore), and decodes it as its contract. A file whose
// hash is not the one Odin kept it with is refused, as loadOutput refuses one.
func readBefore[T any](r *run.Run, ref run.OutputRef) (T, error) {
	var v T
	data, err := os.ReadFile(filepath.Join(r.Dir, filepath.FromSlash(ref.Path)))
	if err != nil {
		return v, err
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != ref.SHA256 {
		return v, fmt.Errorf("%s is not the output Odin kept before the ruling: its hash differs", ref.Path)
	}
	return v, json.Unmarshal(data, &v)
}
