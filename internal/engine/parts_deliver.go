package engine

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/delivery"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
)

// deliverParts delivers each part of the plan whose last task is over, but the last part, which the end of the run delivers with the
// project's own branch (change changes-across-repositories, R6). advance calls it between two tasks. A part that is delivered at the
// commit it has now is left alone, and one that could not be delivered is tried again. delivery.json says why it could not, and the
// run goes on. A plan of one repository, a run in place and a graph that asks for no parts deliver nothing here.
func deliverParts(ctx context.Context, r *run.Run) error {
	if r.Operator == "" || len(r.State.Features) == 0 ||
		slices.ContainsFunc(r.State.Features, func(f schema.FeatureRecord) bool { return f.Status == schema.TaskDoing }) {
		return nil
	}
	p, err := planOfParts(r)
	if err != nil {
		return &nodeFailure{err}
	}
	if p == nil {
		return nil
	}
	parts := orderParts(r.Setup.Project.Umbrella, p.Parts)
	ready := slices.DeleteFunc(slices.Clone(parts[:len(parts)-1]), func(part schema.Part) bool {
		over, givenUp := partOver(r.State.Features, part.Repository)
		return !over || givenUp && neededBy(parts, part.Repository)
	})
	if len(ready) == 0 {
		return nil
	}
	// The place that the command found for the run: <work>/runs/<run-id> holds the copy.
	place, err := runcopy.At(filepath.Dir(filepath.Dir(runcopy.Beside(r.Project))), r.Dir)
	if err != nil {
		return &nodeFailure{fmt.Errorf("the run's copy: %w", err)}
	}
	spec, err := approvedSpec(r)
	if err == nil && spec != nil {
		err = delivery.WriteSpec(r.Dir, spec)
	}
	if err != nil {
		return &nodeFailure{fmt.Errorf("the %s of the parts: %w", delivery.SpecFile, err)}
	}
	for _, part := range ready {
		err := delivery.DeliverPart(ctx, place, r.State, r.Dir, part.Repository, func(e schema.DeliveredRepo) error {
			return r.Log(gungnir.Event{Name: gungnir.EventPartDelivered, Repository: e.Path, Commit: e.Landed})
		})
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return &nodeFailure{fmt.Errorf("the delivery of the part %q: %w", part.Repository, err)}
		}
		reached("the delivery of " + part.Repository)
	}
	return nil
}

// partOver reports whether each task of the part of repository is done or given up, and whether one was given up.
func partOver(tasks []schema.FeatureRecord, repository string) (over, givenUp bool) {
	over = true
	for _, f := range tasks {
		if f.Layer == repository {
			over = over && (f.Status == schema.TaskDone || f.Status == schema.TaskBlocked)
			givenUp = givenUp || f.Status == schema.TaskBlocked
		}
	}
	return over, givenUp
}

// neededBy reports whether one of the parts needs repository.
func neededBy(parts []schema.Part, repository string) bool {
	return slices.ContainsFunc(parts, func(p schema.Part) bool {
		return slices.ContainsFunc(p.Needs, func(n schema.Need) bool { return n.Repository == repository })
	})
}

// approvedSpec is what the run published of its delta, or of its proposal when its graph has no delta: the document that a person
// approved. It is nil when neither was published.
func approvedSpec(r *run.Run) ([]byte, error) {
	view := map[schema.Contract]string{}
	for _, node := range slices.Sorted(maps.Keys(r.State.Outputs)) {
		ref := r.State.Outputs[node]
		view[schema.Contract(ref.Contract)] = cmp.Or(ref.View, view[schema.Contract(ref.Contract)])
	}
	name := cmp.Or(view[schema.ContractDelta], view[schema.ContractProposal])
	if name == "" {
		return nil, nil
	}
	name = filepath.FromSlash(name)
	st, err := os.Lstat(filepath.Join(r.Project, name))
	if err != nil {
		return nil, err
	}
	return readRegular(r.Project, name, st, maxOutput)
}
