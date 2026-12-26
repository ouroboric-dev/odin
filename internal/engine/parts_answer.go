package engine

import (
	"context"
	"errors"
	"strings"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// approvePart is Approve at part-done: it tries a failed delivery again and looks once more at what the part waits for. The run
// goes on when nothing is left. Else it stays there, the gate file says what is left, and the ledger gets no gate_approved.
func approvePart(ctx context.Context, r *run.Run, d schema.Decisions) error {
	s, nodes := r.State, r.Nodes()
	if err := onlyANote(d); err != nil {
		return err
	}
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

// onlyANote refuses what a person gave at part-done besides a note, which has the id that Note gives it.
func onlyANote(d schema.Decisions) error {
	note := len(d.Decisions) == 1 && strings.HasPrefix(d.Decisions[0].ID, "note-"+string(gungnir.GatePartDone))
	if len(d.Answers) > 0 || len(d.Decisions) > 0 && !note {
		return errors.New("no stage reads a decision or an answer that is given at part-done, so nothing was recorded. The plan is approved already, " +
			"and the run goes on with it. For a word on this approval, give a note (--note)")
	}
	return nil
}
