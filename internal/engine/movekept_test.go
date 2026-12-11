package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/run"
)

// The change checks-run-once (CO-T03): a move whose node says recheck: changed runs the leaf's checks only when it
// moves to a commit that is not the leaf's Landed. It always runs the acceptance tests.

// movePack is lintAndUnit with the acceptance test e2e, which runs in the project.
const movePack = lintAndUnit + "  e2e: [test, -f, umbrella.yaml]\n"

// moveNodes is twoChecksTwoReviewers, the merge node land with recheck: changed, with gate a pointer approval point
// pointer-gate, then the pointer node move with the loop's checks, the acceptance test e2e and the recheck given
// ("" for none).
func moveNodes(recheck string, gate bool) string {
	nodes := keptNodes("changed", false)
	if gate {
		nodes += "  - { id: pointer-gate, kind: gate, gate: pointer }\n"
	}
	move := "  - { id: move, kind: pointer, repo: repos/app, checks: [lint, unit], acceptance: [e2e]"
	if recheck != "" {
		move += ", recheck: " + recheck
	}
	return nodes + move + " }\n"
}

// moveChecks are the results of the check_result lines of the node move.
func moveChecks(t *testing.T, r *run.Run) []string {
	t.Helper()
	var got []string
	for _, e := range eventsNamed(t, r, gungnir.EventCheckResult) {
		if e.Node == "move" {
			got = append(got, e.Result)
		}
	}
	return got
}

// moveFinished is the node_finished line of the node move.
func moveFinished(t *testing.T, r *run.Run) gungnir.Event {
	t.Helper()
	for _, e := range eventsNamed(t, r, gungnir.EventNodeFinished) {
		if e.Node == "move" {
			return e
		}
	}
	t.Fatalf("the ledger has no node_finished line of move:\n%s", ledgerText(t, r))
	return gungnir.Event{}
}

// wantMoved checks that the project points at the leaf's main, and that move ran the checks want.
func wantMoved(t *testing.T, r *run.Run, want []string) {
	t.Helper()
	main := leafMain(t, r)
	if got, err := git.Run(bg, r.Project, "rev-parse", "HEAD:repos/app"); err != nil || got != main {
		t.Errorf("the project points at %.12s (%v); want the leaf's main %.12s", got, err, main)
	}
	if got := moveChecks(t, r); !slices.Equal(got, want) {
		t.Errorf("move ran the checks %q; want %q", got, want)
	}
}

var leafAndAccept = []string{"lint: exit 0", "unit: exit 0", "e2e: exit 0"}

// wantKeptMove checks that move ran e2e alone, and that its node_finished note says the leaf's checks were not run
// again on the landed commit.
func wantKeptMove(t *testing.T, r *run.Run) {
	t.Helper()
	wantMoved(t, r, []string{"e2e: exit 0"})
	landed := r.State.Leaves["repos/app"].Landed
	if landed == "" || landed != leafMain(t, r) {
		t.Errorf("Landed = %.12s; want the leaf's main", landed)
	}
	e := moveFinished(t, r)
	for _, want := range []string{"not run again", landed, "loop build", "attempt 1"} {
		if !strings.Contains(e.Note, want) {
			t.Errorf("move's node_finished note %q lacks %q", e.Note, want)
		}
	}
}

// The named test: a move to the landed commit runs accept and no leaf check.
func TestAMoveToTheLandedCommitRunsAcceptAndNoLeafCheck(t *testing.T) {
	t.Parallel()
	r := startWith(t, setup{mode: "key-points", pack: movePack, nodes: moveNodes("changed", false), script: passedOnce})
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
	}
	wantKeptMove(t, r)
}

// stoppedAtMove runs the run of moveNodes with the recheck given to the approval point before move.
func stoppedAtMove(t *testing.T, recheck string) *run.Run {
	t.Helper()
	r := startWith(t, setup{mode: "key-points", gates: "gates:\n  pointer: stop\n", pack: movePack, nodes: moveNodes(recheck, true), script: passedOnce})
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusStopped || out.Gate != "pointer-gate" {
		t.Fatalf("Advance() = %+v, %v; want a stop at pointer-gate", out, err)
	}
	return r
}

// approvedMove approves pointer-gate and runs the run to its end.
func approvedMove(t *testing.T, r *run.Run) {
	t.Helper()
	if err := Approve(bg, r, "pointer-gate", Note(r, "pointer-gate", "")); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want done\n%s", out, err, ledgerText(t, r))
	}
}

// A move to any other commit runs both: here a person commits in the leaf after land and moves main to it.
func TestAMoveToAnotherCommitThanTheLandedOneRunsBoth(t *testing.T) {
	t.Parallel()
	r := stoppedAtMove(t, "changed")
	l, err := r.Leaf("repos/app")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(l.Dir(), "late.txt"), []byte("a person's commit after land\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	person, _, err := l.Checkpoint(bg, "a person's commit after land")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Git(bg, "update-ref", "refs/heads/main", person); err != nil {
		t.Fatal(err)
	}
	approvedMove(t, r)
	wantMoved(t, r, leafAndAccept)
	if main := leafMain(t, r); main != person || r.State.Leaves["repos/app"].Landed == person {
		t.Errorf("main = %.12s, Landed = %.12s; want main at the person's commit %.12s, which land did not land", main, r.State.Leaves["repos/app"].Landed, person)
	}
	if e := moveFinished(t, r); e.Note != "" {
		t.Errorf("move's node_finished note %q; want none", e.Note)
	}
}

// A move with recheck: always, or without the field, runs both, even to the landed commit.
func TestAMoveThatRechecksAlwaysRunsBoth(t *testing.T) {
	t.Parallel()
	for _, recheck := range []string{"always", ""} {
		t.Run("recheck "+recheck, func(t *testing.T) {
			t.Parallel()
			r := startWith(t, setup{mode: "key-points", pack: movePack, nodes: moveNodes(recheck, false), script: passedOnce})
			if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
				t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
			}
			wantMoved(t, r, leafAndAccept)
			if landed := r.State.Leaves["repos/app"].Landed; landed != leafMain(t, r) {
				t.Errorf("Landed = %.12s; want the leaf's main: the move went to the landed commit", landed)
			}
		})
	}
}

// A move resumed after a stop, in a run opened again from run.json, behaves the same.
func TestAMoveResumedAfterAStopRunsAcceptAndNoLeafCheck(t *testing.T) {
	t.Parallel()
	r := stoppedAtMove(t, "changed")
	id, project := r.State.ID, r.Project
	r.Close()
	reopened, err := run.Open(bg, project, id, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reopened.Close() })
	approvedMove(t, reopened)
	wantKeptMove(t, reopened)
}

// A move to a commit that land landed after running its checks, here a merge with a person's commit on main, runs
// accept and no leaf check too: its note says land checked it.
func TestAMoveToACommitLandCheckedRunsAcceptAndNoLeafCheck(t *testing.T) {
	t.Parallel()
	nodes := keptNodes("changed", true) + "  - { id: move, kind: pointer, repo: repos/app, checks: [lint, unit], acceptance: [e2e], recheck: changed }\n"
	r := startWith(t, setup{mode: "key-points", gates: "gates:\n  merge: stop\n", pack: movePack, nodes: nodes, script: passedOnce})
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusStopped || out.Gate != "land-gate" {
		t.Fatalf("Advance() = %+v, %v; want a stop at land-gate", out, err)
	}
	l, err := r.Leaf("repos/app")
	if err != nil {
		t.Fatal(err)
	}
	base := leafMain(t, r)
	person, err := l.Git(bg, "commit-tree", base+"^{tree}", "-p", base, "-m", "a person's commit on main")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Git(bg, "update-ref", "refs/heads/main", person); err != nil {
		t.Fatal(err)
	}
	approvedLand(t, r)
	if got := landChecks(t, r); !slices.Equal(got, allRan) {
		t.Errorf("land ran the checks %q; want %q", got, allRan)
	}
	wantMoved(t, r, []string{"e2e: exit 0"})
	landed := r.State.Leaves["repos/app"].Landed
	if e := moveFinished(t, r); !strings.Contains(e.Note, "land checked and landed "+landed) || landed != leafMain(t, r) {
		t.Errorf("move's node_finished note %q, Landed %.12s; want the note to name the landed main", e.Note, landed)
	}
}
