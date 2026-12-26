package engine

import (
	"context"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// approvePart is Approve at part-done: it tries a failed delivery again and looks once more at what the part waits for. The run
// goes on when nothing is left. Else it stays there, the gate file says what is left, and the ledger gets no gate_approved.
func approvePart(ctx context.Context, r *run.Run, d schema.Decisions) error {
	s, nodes := r.State, r.Nodes()
	if err := deliverParts(ctx, r); err != nil {
		return err
	}
	waits, err := waitsFor(ctx, r, nodes)
	if err != nil {
		return err
	}
	if len(waits) > 0 {
		_, err := writePartFile(r, nodes, waits)
		return err
	}
	if err := r.Log(gungnir.Event{Name: gungnir.EventGateApproved, Node: s.Pending, Gate: string(gungnir.GatePartDone), Note: noteOf(d)}); err != nil {
		return err
	}
	leavePart(s)
	return r.Save()
}
