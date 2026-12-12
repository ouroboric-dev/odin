package merge

import (
	"context"
	"errors"
	"testing"
)

// The change checks-run-once (CO-T02): after the merge and before the checks, the gate asks Kept whether the checks
// may be skipped on the head. It asks only when the merge made no new commit. Skipped or not, the gate still lands
// only the checked commit on the base it merged.

// counted is a check that counts its runs.
func counted(runs *int) func(context.Context) error {
	return func(context.Context) error { *runs++; return nil }
}

func TestMergeGateRunsNoCheckWhenKeptSaysTheyPassedOnTheHead(t *testing.T) {
	var runs int
	l, spec := setup(t, nil)
	spec.Check = counted(&runs)
	head, _ := l.Head(ctx)
	base, _ := l.Rev(ctx, "main")
	var askedHead, askedBase string
	spec.Kept = func(_ context.Context, h, b string) bool { askedHead, askedBase = h, b; return true }
	res, err := Land(ctx, spec)
	if err != nil {
		t.Fatalf("Land() = %v", err)
	}
	if runs != 0 || !res.Kept {
		t.Errorf("the checks ran %d time(s), result %+v; want none, and the result to say so", runs, res)
	}
	if askedHead != head || askedBase != base {
		t.Errorf("Kept was asked about head %.12s on base %.12s; want %.12s on %.12s", askedHead, askedBase, head, base)
	}
	if main, _ := l.Rev(ctx, "main"); main != head || res.Merged != head || res.Checked != head || res.Base != base {
		t.Errorf("main = %.12s, result %+v; want main at the branch's head %.12s", main, res, head)
	}
}

func TestMergeGateRunsTheChecksWhenKeptSaysNo(t *testing.T) {
	var runs int
	l, spec := setup(t, nil)
	spec.Check = counted(&runs)
	spec.Kept = func(context.Context, string, string) bool { return false }
	res, err := Land(ctx, spec)
	if err != nil {
		t.Fatalf("Land() = %v", err)
	}
	if runs != 1 || res.Kept {
		t.Errorf("the checks ran %d time(s), result %+v; want once, and not kept", runs, res)
	}
	if main, _ := l.Rev(ctx, "main"); main != res.Merged {
		t.Errorf("main = %.12s, want the checked %.12s", main, res.Merged)
	}
}

// A merge that made a new commit lands a commit nothing checked yet: Kept is not asked, and the checks run.
func TestMergeGateDoesNotAskKeptWhenTheMergeMadeACommit(t *testing.T) {
	var runs int
	l, spec := setup(t, nil)
	before, _ := l.Head(ctx)
	moveMain(t, l, "docs.txt")
	spec.Check = counted(&runs)
	asked := false
	spec.Kept = func(context.Context, string, string) bool { asked = true; return true }
	res, err := Land(ctx, spec)
	if err != nil {
		t.Fatalf("Land() = %v", err)
	}
	if asked || runs != 1 || res.Kept || res.Checked == before {
		t.Errorf("Kept asked %v, the checks ran %d time(s), result %+v; want a merge commit, checked, without asking", asked, runs, res)
	}
}

// A head that moves after the gate skipped the checks still refuses.
func TestMergeGateKeptStillRefusesWhenTheHeadMoves(t *testing.T) {
	l, spec := setup(t, func(context.Context) error { return errors.New("the checks ran") })
	base, _ := l.Rev(ctx, "main")
	spec.Kept = func(context.Context, string, string) bool {
		commit(t, l, "late.txt", "a commit after the question\n")
		return true
	}
	_, err := Land(ctx, spec)
	var r *Refused
	if !errors.As(err, &r) || r.Why != WhyMoved {
		t.Fatalf("Land() = %v, want refused because the head moved", err)
	}
	if main, _ := l.Rev(ctx, "main"); main != base {
		t.Errorf("main moved to %.12s", main)
	}
}

// A main that moves after the gate skipped the checks still refuses, and the person's commit stays.
func TestMergeGateKeptStillRefusesWhenMainMoves(t *testing.T) {
	l, spec := setup(t, func(context.Context) error { return errors.New("the checks ran") })
	var person string
	spec.Kept = func(ctx context.Context, _, base string) bool {
		var err error
		if person, err = l.Git(ctx, "commit-tree", base+"^{tree}", "-p", base, "-m", "a person's commit on main"); err != nil {
			t.Fatal(err)
		}
		if _, err := l.Git(ctx, "update-ref", "refs/heads/main", person); err != nil {
			t.Fatal(err)
		}
		return true
	}
	_, err := Land(ctx, spec)
	var r *Refused
	if !errors.As(err, &r) || r.Why != WhyMoved {
		t.Fatalf("Land() = %v, want refused because main moved", err)
	}
	if main, _ := l.Rev(ctx, "main"); main != person {
		t.Errorf("main = %.12s, want the person's commit %.12s", main, person)
	}
}
