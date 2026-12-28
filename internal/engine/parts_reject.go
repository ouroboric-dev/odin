package engine

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/delivery"
	"github.com/ouroboric-dev/odin/internal/run"
)

// rejectPart is why part-done takes no rejection: no work is in hand there that could go back. It says what the run waits for, and how
// a person ends the run for good and keeps what it delivered.
func rejectPart(ctx context.Context, r *run.Run) error {
	s := r.State
	waits, err := waitsFor(ctx, r, r.Nodes())
	if err != nil {
		return err
	}
	entries, err := delivery.Recorded(r.Dir, s.ID)
	if err != nil {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "nothing can be rejected at %s: no work is in hand there, and nothing was changed. The run waits before the part %q. To go on:\n",
		gungnir.GatePartDone, partAt(s, r.Nodes()))
	for _, w := range waits {
		b.WriteString("- " + s.WithCode(w.Line()) + "\n")
	}
	var there, here []string
	for _, part := range s.Parts {
		leaf, e := s.Leaves[part.Repository], entries[part.Repository]
		switch {
		case e.State == partDelivered && e.Landed == leaf.Landed:
			there = append(there, part.Repository)
		case leaf.Landed != "" && leaf.Landed != leaf.Base:
			here = append(here, filepath.Join(r.Project, part.Repository))
		}
	}
	b.WriteString("To end the run for good instead:\n")
	if len(there) > 0 {
		fmt.Fprintf(&b, "- What it delivered stays in your repositories, on the branch %s of %s: merge it, or close its pull request.\n", run.Branch(s.ID), quoted(there))
	}
	if len(here) > 0 {
		fmt.Fprintf(&b, "- Work that was not delivered is only here: %s. Take out what you want to keep.\n", quoted(here))
	}
	fmt.Fprintf(&b, "- Then run: %s\n  It says what is only in the run's copy, and removes nothing until you add --apply.\n", s.Command("run rm"))
	b.WriteString("- For the rest of the change, start a new run with a new request.")
	return errors.New(b.String())
}
