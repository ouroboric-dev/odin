package pointer

import (
	"context"
	"errors"
	"testing"
)

// The change checks-run-once (CO-T03): a move without leaf checks, because land checked and landed its commit, still
// runs the acceptance tests and moves the pointer; a failing acceptance test still refuses it.
func TestAMoveWithoutLeafChecksRunsTheAcceptanceTests(t *testing.T) {
	_, parent, spec := landed(t)
	accepted := 0
	spec.Check = nil
	spec.Acceptance = func(context.Context) error { accepted++; return nil }
	res, err := Move(ctx, spec)
	if err != nil {
		t.Fatalf("Move() = %v", err)
	}
	if got := gitlink(t, parent.Dir, "repos/api"); got != spec.To || res.Commit == "" || accepted != 1 {
		t.Errorf("the gallery points at %.12s (result %+v), acceptance ran %d time(s); want %.12s, once", got, res, accepted, spec.To)
	}
}

func TestAMoveWithoutLeafChecksIsRefusedByAFailingAcceptanceTest(t *testing.T) {
	_, parent, spec := landed(t)
	before := gitlink(t, parent.Dir, "repos/api")
	spec.Check = nil
	spec.Acceptance = func(context.Context) error { return errors.New("the e2e suite fails") }
	_, err := Move(ctx, spec)
	var r *Refused
	if !errors.As(err, &r) || r.Why != "acceptance" {
		t.Fatalf("Move() = %v, want refused on acceptance", err)
	}
	if got := gitlink(t, parent.Dir, "repos/api"); got != before {
		t.Errorf("the pointer moved to %.12s", got)
	}
}
