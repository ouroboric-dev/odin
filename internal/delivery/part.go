package delivery

import (
	"context"
	"fmt"
	"slices"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
)

// This file delivers one part of a run that goes on (change changes-across-repositories, R6). Deliver adds the rest at the end.

// SpecFile stands beside delivery.json in a run of several parts: what the person approved, for the pull request of each part.
const SpecFile = "spec.md"

// WriteSpec makes spec the SpecFile in runDir.
func WriteSpec(runDir string, spec []byte) error { return replace(runDir, SpecFile, spec) }

// DeliverPart puts what landed in the leaf at path into the operator's repository, whatever the status of the run, and changes no
// other entry of delivery.json. The caller holds the run's lock. It does nothing for a run in place, for a leaf in which nothing
// landed, and for one that is delivered at the commit it has now. A leaf that cannot be delivered is pending, with its reason, and
// is no error: another call tries it again.
//
// delivered is told of the entry once its branch stands there, and before delivery.json says so. So after a kill it is told again,
// and never not at all.
func DeliverPart(ctx context.Context, p runcopy.Place, s *run.State, runDir, path string, delivered func(schema.DeliveredRepo) error) error {
	if !p.InCopy() {
		return nil
	}
	if _, ok := p.Copy.Leaves[path]; !ok {
		return fmt.Errorf("the run's copy has no leaf at %q", path)
	}
	d, before, err := open(ctx, p, s, runDir)
	if err != nil {
		return err
	}
	was := byPath(before)[path]
	e, err := d.leaf(ctx, path, was)
	if err != nil {
		return fmt.Errorf("the leaf %s: %w", path, err)
	}
	if e == nil {
		return nil
	}
	if e.keep(was); e.State == stateDelivered {
		return nil
	}
	d.beside(before, e)
	if err := d.write(runDir); err != nil || e.State != statePending {
		return err
	}
	if err := d.put(ctx, e); err != nil {
		return err
	}
	if e.State == stateDelivered {
		if err := delivered(e.DeliveredRepo); err != nil {
			return err // delivery.json says pending
		}
		step("told of " + path)
	}
	return d.write(runDir)
}

// beside makes the entries those of before with e, a leaf's, in its place among them: the order of collect.
func (d *delivery) beside(before *schema.Delivery, e *entry) {
	d.entries = nil
	if before != nil {
		for _, r := range before.Repositories {
			if r.Path != e.Path {
				d.entries = append(d.entries, &entry{DeliveredRepo: r})
			}
		}
	}
	at := slices.IndexFunc(d.entries, func(o *entry) bool { return !o.Created && (o.Kind == umbrella || o.Path > e.Path) })
	if at < 0 {
		at = len(d.entries)
	}
	d.entries = slices.Insert(d.entries, at, e)
}
