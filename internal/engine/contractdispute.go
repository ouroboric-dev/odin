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

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/mdsafe"
	"github.com/ouroboric-dev/odin/internal/run"
)

// A disputed contract (change binding-contract-and-scenarios, spec §7.1, §7.3). An implementer that finds the binding
// contract wrong may not change it: it answers blocked with contract: true, and its loop escalates as
// contract-disputed. An unattended run gives the task up with that reason, as it gives up any task whose loop gave up
// (engine.go). Every other stop for it waits for a person's ruling: ygg reject at the loop, whose reason is the
// ruling. The ruling runs the contract step and the scenarios step again, each with the ruling and the implementer's
// words as its rejection input, with their publish nodes, and the walk stops at the scenarios gate, whose page shows
// what changed. Once the gate passes, Odin writes the new contract into both leaves (the API leaf's contract and the
// web leaf's copy) and starts the task again from its start. The nodes are found by their outputs and kinds, never by
// their ids. No other node runs again: the plan, its readiness and the tasks that are done stay as they are.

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
func ruledNodes(r *run.Run) (map[string]bool, error) {
	b, err := bindingOf(r)
	if err != nil {
		return nil, err
	}
	if b == nil {
		return nil, &nodeFailure{errors.New("a ruling on a disputed contract runs the contract step again, and the graph has no node that writes a binding contract")}
	}
	writers := map[string]bool{b.node: true}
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

// rejectRuling sends the scenarios gate back while a ruling is in hand: the ruling is about the contract, so both steps
// run again, with the ruling and then the gate's reason as their rejection, whether the person rejects the scenarios
// or a plan the two no longer fit (Dispute.Unready). What they wrote before the ruling stays the change's base.
func rejectRuling(r *run.Run, reason string) error {
	s := r.State
	ruled, err := ruledNodes(r)
	if err != nil {
		return err
	}
	text := rulingRejection(s) + "\n\n" + mdsafe.Text("Then a person sent the contract and the scenarios back at the scenarios gate:") + "\n\n" + reason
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
func rulingReadiness(r *run.Run) (string, error) {
	i := slices.IndexFunc(r.Nodes(), func(m schema.Node) bool { return m.Kind == schema.KindTasks })
	if i < 0 {
		return "", nil
	}
	_, _, _, _, refusal, err := readPlan(r, r.Nodes()[i])
	return refusal, err
}

// rulingSteps names the steps a ruling runs again, for a person: the contract step, and the scenarios step.
func rulingSteps(r *run.Run) string {
	steps := "the contract step"
	if b, err := bindingOf(r); err == nil && b != nil {
		steps = b.node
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
	b, err := bindingOf(r)
	if err != nil {
		return nil, err
	}
	nodes := []string{b.node}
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
// (finishRuling). It returns whether it moved. A run with no ruling in hand does nothing here.
func ruleStep(ctx context.Context, r *run.Run, nodes []schema.Node) (bool, error) {
	s := r.State
	if s.Dispute == nil {
		return false, nil
	}
	ruled, err := ruledNodes(r)
	if err != nil {
		return false, err
	}
	last := -1
	for i, n := range nodes {
		if ruled[n.ID] {
			last = i
		}
	}
	if s.Position > last {
		return true, finishRuling(ctx, r, nodes)
	}
	if ruled[nodes[s.Position].ID] {
		return false, nil
	}
	s.Position++
	return true, r.Save()
}

// finishRuling ends a ruling once its scenarios gate has passed: the disputed task's leaf goes back to where the task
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
	if _, err := putTaskBack(ctx, r, n, "disputed"); err != nil {
		return err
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
		mdsafe.Text("A person ruled on it. The contract and the scenarios were written again by the ruling, both leaves hold the contract as it is now, "+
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
	steps := rulingSteps(r)
	return "The implementer answered that the binding contract is wrong, for the reason above. It may not change the contract, and no check or reviewer judged the attempt.\n\n" +
		fmt.Sprintf("    ygg reject %s %s --reason \"...\" | --decisions <file>\n\n", r.State.ID, n.ID) +
		mdsafe.Text("The reason is your ruling. It runs "+steps+" again, each with your ruling and the implementer's words above as its rejection, "+
			"and the run stops at the scenarios gate with the contract and the scenarios before and after. Approving that gate writes the contract into "+
			"both leaves (the API leaf's contract and the web leaf's copy) and starts this task again from its start, with your ruling. "+
			"If the contract is right as it is, say so in the ruling.") + "\n\n" +
		"Approving here is not offered: only a ruling settles a disputed contract. --overrule is not either: the task starts again with no finding open.\n"
}

// rulingSection is what the scenarios gate shows while a ruling is in hand: the dispute, the ruling, and the contract and
// the scenarios as they were before the ruling, beside the section above that shows them as they are now.
func rulingSection(r *run.Run) (string, error) {
	s, d := r.State, r.State.Dispute
	var b strings.Builder
	b.WriteString("\n## What the ruling changed\n\n")
	b.WriteString(mdsafe.Text(fmt.Sprintf("The implementer of task %s (loop %s) answered that the binding contract is wrong, and said:", taskID(s, d.Task), d.Loop)) +
		"\n\n" + mdsafe.Text(d.Detail) + "\n\n" + mdsafe.Text("A person ruled:") + "\n\n" + d.Ruling + "\n\n" +
		mdsafe.Text("The contract and the scenarios above are as the steps wrote them again by the ruling; here they are as they were before it. "+
			"Approving writes the contract above into both leaves and starts the task again from its start. While the ruling is in hand, a rejection runs "+
			rulingSteps(r)+" again, with the ruling and your reason.") + "\n")
	if d.Unready != "" {
		b.WriteString("\n## The plan does not fit the contract and the scenarios\n\n" + mdsafe.Text("The ruling wrote the contract and the scenarios again, "+
			"and not the plan, whose tasks name their operations and scenarios. Readiness reads the plan against them and finds:") + "\n\n" +
			mdsafe.Text(d.Unready) + "\n\n" + mdsafe.Text("Approving is refused while the plan does not fit, in every mode. Reject the gate with a reason, "+
			"which runs "+rulingSteps(r)+" again to fit the plan:") + "\n\n" +
			fmt.Sprintf("    ygg reject %s %s --reason \"...\" | --decisions <file>\n", s.ID, r.Nodes()[s.Position].ID))
	}
	bnd, err := bindingOf(r)
	if err != nil {
		return "", err
	}
	b.WriteString("\n### The contract before the ruling\n\n")
	if ref, ok := d.Before[bnd.node]; !ok {
		b.WriteString("None: " + mdsafe.Line(bnd.node) + " had written no contract.\n")
	} else if c, err := readBefore[schema.APIContract](r, ref); err != nil {
		return "", err
	} else if c.OpenAPI == string(bnd.text) {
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
	now, err := loadOutput[schema.Scenarios](r, sc)
	if err != nil {
		return "", err
	}
	after := map[string]string{}
	for _, f := range now.Files {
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
	for _, f := range now.Files {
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
