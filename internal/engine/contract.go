package engine

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/gate"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/mdsafe"
	"github.com/ouroboric-dev/odin/internal/routing"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/tree"
)

// contractDiffer compares two versions of a contract: the oasdiff on the host's PATH, or nil when there is
// none (the realm images bake oasdiff in; a host without it judges by the index alone). Tests replace it.
var contractDiffer = routing.HostOasdiff()

// maxContractChanges bounds the contract files one move is judged on; a move that changes more goes to a
// person without a verdict by file.
const maxContractChanges = 64

// maxIndexBytes is the largest impact index the gate reads from git (the same cap as routing.ReadImpact).
const maxIndexBytes = 8 << 20

// contractJudgement is the pointer-contract gate's check (spec §3.4, §8.2). The gate node judges the move
// of the next pointer node: the changes between the commit the project points at and the leaf's main, in
// the leaf's own git, against the impact index of the last shipped version (HEAD of the project). The
// index is Odin's: a leaf can't write it before the move is committed. The changes are the files Judge judged:
// those named like a contract, each with its two versions, and those the folder rule selects. A leaf of a project below
// is refused: the index of that project does not have the readers outside it.
func contractJudgement(ctx context.Context, r *run.Run, gateNode schema.Node) (routing.Judgement, string, []routing.Change, error) {
	var p schema.Node
	nodes := r.Nodes()
	for _, m := range nodes[r.State.Position+1:] {
		if m.Kind == schema.KindPointer && m.Task == gateNode.Task {
			p = m
			break
		}
	}
	if p.ID == "" {
		return routing.Judgement{}, "", nil, &nodeFailure{fmt.Errorf("gate %s judges a pointer move, and no pointer node follows it", gateNode.ID)}
	}
	tn, err := tree.Resolve(ctx, r.Setup.Root, filepath.Join(r.Setup.ProjectPath, p.Repo))
	if err != nil {
		return routing.Judgement{}, "", nil, err
	}
	parent, leafNode := tn[len(tn)-2], tn[len(tn)-1]
	if parent.Dir != r.Project {
		return routing.Judgement{}, "", nil, &nodeFailure{fmt.Errorf("gate %s (%s) reads who uses a contract in the index of %s alone, and would pass a change that breaks a repository outside it: use a graph without the gate for %s", gateNode.ID, gateNode.Gate, parent.Path, p.Repo)}
	}
	child, err := filepath.Rel(parent.Dir, leafNode.Dir)
	if err != nil {
		return routing.Judgement{}, "", nil, err
	}
	l, err := r.Leaf(p.Repo)
	if err != nil {
		return routing.Judgement{}, "", nil, err
	}
	to, err := l.Rev(ctx, "main")
	if err != nil {
		return routing.Judgement{}, "", nil, err
	}
	from, err := git.Run(ctx, parent.Dir, "rev-parse", "HEAD:"+child)
	if err != nil {
		return routing.Judgement{}, "", nil, err
	}
	// The move is judged to this commit; runPointer refuses any other (main may move after the gate).
	r.State.Judged[p.ID] = to
	move := fmt.Sprintf("%s: %.12s -> %.12s", child, from, to)
	if from == to {
		return routing.Judgement{Verdict: routing.Pass, Evidence: routing.Extracted, Reason: "the pointer is already there"}, move, nil, nil
	}
	imp := &routing.Impact{}
	if size, err := git.Run(ctx, parent.Dir, "cat-file", "-s", "HEAD:"+routing.ImpactFile); err == nil {
		// The index is data. One that is too big, or that does not parse, can't be judged by: a person decides.
		n, perr := strconv.Atoi(strings.TrimSpace(size))
		if perr != nil || n > maxIndexBytes {
			return routing.Judgement{Verdict: routing.Escalate, Evidence: routing.Inferred,
				Reason: fmt.Sprintf("the shipped %s is over %d bytes and can't be judged by", routing.ImpactFile, maxIndexBytes)}, move, nil, nil
		}
		b, err := git.Output(ctx, parent.Dir, "show", "HEAD:"+routing.ImpactFile)
		if err != nil {
			return routing.Judgement{}, "", nil, err
		}
		if imp, err = routing.ParseImpact(b); err != nil {
			return routing.Judgement{Verdict: routing.Escalate, Evidence: routing.Inferred,
				Reason: fmt.Sprintf("the shipped %s can't be read (%v), so the move can't be judged", routing.ImpactFile, err)}, move, nil, nil
		}
	}
	if imp.Schema != "" {
		// The index lacks a leaf that a public umbrella left out (routing.Wiring), or that was listed after the index was made. What the entry says
		// now does not tell, so the leaf itself does: each file with the name of a contract that the index does not list has its folder watched, but
		// for one in a folder that the index does not read.
		files, err := l.Output(ctx, "ls-tree", "-r", "-z", "--name-only", from)
		if err != nil {
			return routing.Judgement{}, "", nil, err
		}
		for _, f := range strings.Split(string(files), "\x00") {
			at := path.Join(child, f)
			if _, listed := imp.Contract(at); !listed && routing.IsContractName(f) && !routing.Skipped(f) {
				imp.Contracts = append(imp.Contracts, routing.ContractEntry{Path: at, Owner: child, ByName: true})
			}
		}
	}
	raw, err := l.Output(ctx, "diff", "-z", "--raw", "--no-renames", from, to)
	if err != nil {
		return routing.Judgement{}, "", nil, err
	}
	entries, err := parseRawDiff(raw)
	if err != nil {
		return routing.Judgement{}, "", nil, err
	}
	var changes []routing.Change
	for _, e := range entries {
		c := routing.Change{Path: path.Join(child, e.file), OldMode: e.oldMode, NewMode: e.newMode}
		// A file the index's folder rule selects goes to Judge by name and mode; only a contract's content is read.
		if !routing.IsContractName(e.file) && imp.FolderRule(c) == "" {
			continue
		}
		if len(changes) == maxContractChanges {
			return routing.Judgement{Verdict: routing.Escalate, Evidence: routing.Inferred,
				Reason: fmt.Sprintf("the move changes more than %d contract files", maxContractChanges)}, move, nil, nil
		}
		if routing.IsContractName(e.file) {
			if old, err := l.Output(ctx, "show", from+":"+e.file); err == nil {
				c.Old = old
			}
			if nw, err := l.Output(ctx, "show", to+":"+e.file); err == nil {
				c.New = nw
			}
		}
		changes = append(changes, c)
	}
	return routing.Judge(ctx, imp, changes, contractDiffer), move, changes, nil
}

// rawChange is a file of `git diff --raw -z`: its path in the leaf and its git mode on each side ("000000"
// for a side the file does not have).
type rawChange struct{ file, oldMode, newMode string }

// parseRawDiff reads the output of `git diff --raw -z --no-renames`: for each file a header
// ":<old mode> <new mode> <old sha> <new sha> <status>" and then the path, each ended by NUL. -z keeps the
// path raw, so a name with a space or a non-ASCII byte reaches the rule as it is.
func parseRawDiff(raw []byte) ([]rawChange, error) {
	var out []rawChange
	fields := strings.Split(string(raw), "\x00")
	for i := 0; i < len(fields); i += 2 {
		if fields[i] == "" && i == len(fields)-1 {
			break // the NUL after the last path
		}
		h := strings.Fields(strings.TrimPrefix(fields[i], ":"))
		if !strings.HasPrefix(fields[i], ":") || len(h) < 5 || i+1 >= len(fields) || fields[i+1] == "" {
			return nil, fmt.Errorf("git diff --raw gave a line that can't be read: %q", fields[i])
		}
		out = append(out, rawChange{file: fields[i+1], oldMode: h[0], newMode: h[1]})
	}
	return out, nil
}

// maxOperationsInEvent bounds the operations a pointer_contract_checked line names; the gate file lists them all.
// maxOperationRunes bounds one of them, and maxNotInSpecRunes the reason a change is not in the approved spec: a
// path is a key of a file an agent wrote, of any length.
const (
	maxOperationsInEvent = 20
	maxOperationRunes    = 300
	maxNotInSpecRunes    = 600
)

// contractFacts runs the check for gate node n, writes pointer_contract_checked, and turns the verdict
// into the facts the gate table reads. The section is for the gate file.
//
// A move that changes a contract a leaf reads (the verdict fail) is then asked one more thing: is the change in
// the approved spec (spec §3.4, §7.1)? It is when the gate is in a task and that task's contract text holds
// every operation the move adds, the move removes none and oasdiff reports no breaking change
// (routing.InApprovedSpec). Only then does the gate table open the gate by itself; the section and the ledger
// line say which operations, and of which task. An escalation is asked for one reason alone, that the index left repositories out
// and so names no reader (Unnamed): the approved spec holds the addition, whoever reads it. A change that adds nothing stays an escalation. No contract text opens another.
func contractFacts(ctx context.Context, r *run.Run, n schema.Node, attempt int) (gate.Facts, string, error) {
	j, move, changes, err := contractJudgement(ctx, r, n)
	if err != nil {
		return gate.Facts{}, "", err
	}
	facts := gate.Facts{NoContractChange: j.Verdict == routing.Pass, Escalate: j.Verdict == routing.Escalate}
	result, inSpec := j.Reason, ""
	if j.Verdict == routing.Fail || j.Unnamed {
		task, held := inApprovedSpec(ctx, r, n, changes)
		if j.Unnamed && held.OK && len(held.Added) == 0 {
			held = routing.SpecHolds{Why: "the move adds no operation, so no person approved one, and nobody is known to read the contract"}
		}
		facts.ContractInSpec, facts.Escalate = held.OK, facts.Escalate && !held.OK
		if held.OK {
			// An operation's path is a key of an agent's file: it reads as one line of bounded length.
			ops := make([]string, len(held.Added))
			for i, op := range held.Added {
				ops[i] = clip(mdsafe.Line(op), maxOperationRunes)
			}
			named := ops
			more := ""
			if len(named) > maxOperationsInEvent {
				named, more = named[:maxOperationsInEvent], fmt.Sprintf(" and %d more", len(held.Added)-maxOperationsInEvent)
			}
			result += fmt.Sprintf("; in the approved spec: the contract text of task %s holds the %d operation(s) the move adds (%s%s), the move removes none and oasdiff reports no breaking change",
				task, len(held.Added), strings.Join(named, ", "), more)
			inSpec = "- In the approved spec: yes: the contract text of task " + mdsafe.Line(task) +
				" holds every operation the move adds, the move removes none and oasdiff reports no breaking change\n"
			for _, op := range ops {
				inSpec += "- Operation added: " + op + "\n"
			}
		} else {
			why := clip(mdsafe.Line(held.Why), maxNotInSpecRunes)
			result += "; not in the approved spec: " + why
			inSpec = "- In the approved spec: no: " + why + "\n"
		}
	}
	ev := gungnir.Event{Name: gungnir.EventPointerContractChecked, Node: n.ID, Attempt: attempt, Task: n.Task,
		Move: move, Evidence: string(j.Evidence), Verdict: string(j.Verdict), Result: result}
	if err := r.Log(ev); err != nil {
		return gate.Facts{}, "", err
	}
	section := fmt.Sprintf("## Contract evidence\n\n- Move: %s\n- Verdict: %s\n- Evidence: %s\n- Why: %s\n", move, j.Verdict, j.Evidence, j.Reason)
	for _, c := range j.Contracts {
		section += "- Contract: " + c + "\n"
	}
	return facts, section + inSpec, nil
}

// inApprovedSpec asks whether the contract change of the move that gate node n judges is in the approved spec,
// and returns the id of the task whose contract text it was compared with. A gate in no task lands no task's
// work, so nothing can hold its change.
func inApprovedSpec(ctx context.Context, r *run.Run, n schema.Node, changes []routing.Change) (string, routing.SpecHolds) {
	if n.Task == "" {
		return "", routing.SpecHolds{Why: "the gate is in no task, so its move lands no task's contract text"}
	}
	i := slices.IndexFunc(r.State.Features, func(f schema.FeatureRecord) bool { return f.Slug() == n.Task })
	if i < 0 {
		return "", routing.SpecHolds{Why: "the task " + n.Task + " is not among the run's tasks"}
	}
	f := r.State.Features[i]
	return f.ID, routing.InApprovedSpec(ctx, changes, f.Contract, contractDiffer)
}
