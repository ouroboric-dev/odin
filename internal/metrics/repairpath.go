package metrics

import (
	"fmt"
	"io"

	"github.com/ouroboric-dev/gungnir"
)

// The steps of a finding on the repair path, in order.
const (
	stepNone = iota
	stepRaised
	stepFixed
	stepClosed
)

// RepairVerdict is the repair path of a ledger (B-109): R findings raised, X of them fixed, C of them closed, and
// the finding the first line names, with its node and the step it reached.
type RepairVerdict struct {
	R, X, C int
	Finding string
	Node    string
	Step    int
}

// Complete says whether one finding went through raised, fixed and closed.
func (v RepairVerdict) Complete() bool { return v.C > 0 }

// RepairPath reads the events in ledger order. A finding is raised by its first finding_raised line, which sets
// its node. It is fixed by a node_finished line on exactly that node after it, and closed by a finding_closed
// line after that. A finding_overruled line does not close it, and later raises and reopens of the id are ignored.
func RepairPath(events []gungnir.Event) RepairVerdict {
	type finding struct {
		id, node string
		step     int
	}
	var order []*finding
	byID := map[string]*finding{}
	for _, e := range events {
		switch e.Name {
		case gungnir.EventFindingRaised:
			if _, ok := byID[e.FindingID]; !ok {
				f := &finding{id: e.FindingID, node: e.Node, step: stepRaised}
				byID[e.FindingID] = f
				order = append(order, f)
			}
		case gungnir.EventNodeFinished:
			for _, f := range order {
				if f.step == stepRaised && f.node == e.Node {
					f.step = stepFixed
				}
			}
		case gungnir.EventFindingClosed:
			if f, ok := byID[e.FindingID]; ok && f.step == stepFixed {
				f.step = stepClosed
			}
		}
	}
	var v RepairVerdict
	var best *finding
	for _, f := range order {
		v.R++
		if f.step >= stepFixed {
			v.X++
		}
		if f.step >= stepClosed {
			v.C++
		}
		if best == nil || f.step > best.step {
			best = f
		}
	}
	if best != nil {
		v.Finding, v.Node, v.Step = best.id, best.node, best.step
	}
	return v
}

// WriteRepairPath writes the two repair path lines of a verdict.
func WriteRepairPath(w io.Writer, v RepairVerdict) {
	switch v.Step {
	case stepNone:
		fmt.Fprintln(w, "repair path: missing step raised: no finding_raised line")
	case stepRaised:
		fmt.Fprintf(w, "repair path: missing step fixed: no node_finished on node %s after finding %s was raised\n", v.Node, v.Finding)
	case stepFixed:
		fmt.Fprintf(w, "repair path: missing step closed: no finding_closed for finding %s after node %s finished\n", v.Finding, v.Node)
	default:
		fmt.Fprintf(w, "repair path: finding raised, fixed, closed (finding %s on node %s)\n", v.Finding, v.Node)
	}
	fmt.Fprintf(w, "repair path: %d finding(s) raised, %d fixed, %d closed\n", v.R, v.X, v.C)
}
