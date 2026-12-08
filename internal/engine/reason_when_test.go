package engine

import (
	"context"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/run"
)

// The words of a loop's rejection input in an attempt after the first one that read it (change review-loop, §7.2
// Decide; backlog B-262), written out: a change to them is a change to what every session is told.
const (
	earlierRuling         = "### An earlier ruling\n\n"
	earlierForImplementer = "Before attempt 4 a person sent the work back at an approval point. This is attempt 5: earlier attempts may have answered the person already. Repair every finding that is open now, and do what the person asked only where the work does not do it yet. The person's reason:\n\n"
	earlierForReviewer    = "This is an earlier ruling. Before attempt 4 a person sent the work back to the implementer at an approval point. This is attempt 5: judge the work as it is now, by the ruling where it speaks of what you review. The person's reason:\n\n"
)

// rejectedAtEscalation runs the ruling loop until it gave up after three attempts on the spec reviewer's finding, and
// sends the work back with reason. The spec reviewer then holds its finding once more, in attempt 4, and closes it in
// attempt 5. The quality reviewer looks at every attempt and finds nothing (change review-loop, RL-T02).
func rejectedAtEscalation(t *testing.T, reason string) *run.Run {
	t.Helper()
	script := works(5) + reviews("build-spec", majorFinding, majorFinding, majorFinding, majorFinding, fixedFinding("build.txt:1 says it; check unit passed")) +
		reviews("build-quality", "", "", "", "", "")
	r := startWith(t, setup{mode: "key-points", pack: unitCheck, nodes: rulingLoop, script: script})
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusStopped || r.State.PendingGate != gungnir.GateEscalation {
		t.Fatalf("Advance() = %+v, %v, at %s; want a stop at the loop that gave up", out, err, r.State.PendingGate)
	}
	if err := Reject(context.Background(), r, "build", Reason(reason)); err != nil {
		t.Fatal(err)
	}
	return r
}

// A person's reason says when it was given. The first attempt after the decision reads it as a rejection of the last
// attempt, and names the attempt. A later attempt reads it as an earlier ruling: the implementer is told that the
// open findings are its work, each reviewer that it judges the work as it is now. The reason stays until the loop
// passes.
func TestAReasonSaysWhenItWasGivenInEachAttemptAfterIt(t *testing.T) {
	t.Parallel()
	const reason = "Line 3 does not compile: close the bracket."
	r := rejectedAtEscalation(t, reason)
	if got := r.State.ReasonsGiven["build"]; got != 4 {
		t.Errorf("the attempt before which the reason was given = %d; want 4", got)
	}
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want done", out, err)
	}
	if p := promptOf(t, r, "build-4"); !strings.Contains(p, ownRejectionAt(4)+reason+"\n") || strings.Contains(p, earlierRuling) {
		t.Errorf("the first attempt after the rejection does not read it as a rejection of the last attempt:\n%s", p)
	}
	for _, stem := range []string{"build-spec-4", "build-quality-4"} {
		if p := promptOf(t, r, stem); !strings.Contains(p, "## Input: rejection\n\n"+operatorsRuling+rulingSentBackAt(4)+reason+"\n") {
			t.Errorf("%s, in the first attempt after the rejection, lacks the ruling with its attempt:\n%s", stem, p)
		}
	}
	if p := promptOf(t, r, "build-5"); !strings.Contains(p, "## Input: rejection\n\n"+earlierRuling+earlierForImplementer+reason+"\n") ||
		strings.Contains(p, "A person sent the last attempt back") {
		t.Errorf("a later attempt does not read the reason as an earlier ruling:\n%s", p)
	}
	for _, stem := range []string{"build-spec-5", "build-quality-5"} {
		if p := promptOf(t, r, stem); !strings.Contains(p, "## Input: rejection\n\n"+operatorsRuling+earlierForReviewer+reason+"\n") {
			t.Errorf("%s, in a later attempt, does not read the reason as an earlier ruling:\n%s", stem, p)
		}
	}
	if s := r.State; len(s.Reasons) != 0 || len(s.ReasonsGiven) != 0 || len(s.RulingsGiven) != 0 {
		t.Errorf("after the loop passed: reasons %v, given %v and %v; want none", s.Reasons, s.ReasonsGiven, s.RulingsGiven)
	}
}

// A run saved before this change holds a reason with no attempt. Its sessions read it as the first attempt after the
// decision does, in the words they had, in every attempt: no state is migrated.
func TestAReasonSavedWithNoAttemptReadsAsTheFirstAttemptAfterIt(t *testing.T) {
	t.Parallel()
	const reason = "Line 3 does not compile: close the bracket."
	r := rejectedAtEscalation(t, reason)
	r.State.ReasonsGiven = nil // as a state file written before the field
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want done", out, err)
	}
	for _, stem := range []string{"build-4", "build-5"} {
		if p := promptOf(t, r, stem); !strings.Contains(p, ownRejection+reason+"\n") {
			t.Errorf("%s does not read a reason with no attempt as before:\n%s", stem, p)
		}
	}
	for _, stem := range []string{"build-spec-4", "build-spec-5", "build-quality-4", "build-quality-5"} {
		if p := promptOf(t, r, stem); !strings.Contains(p, "## Input: rejection\n\n"+operatorsRuling+rulingSentBack+reason+"\n") {
			t.Errorf("%s does not read a reason with no attempt as before:\n%s", stem, p)
		}
	}
}

// A rejection at the task's gate starts the loop over, so its reason was given before attempt 1 of the loop: the
// attempt after a failed check reads it as an earlier ruling. An approval's note kept from before reads the same way.
func TestAReasonGivenAtTheTasksGateIsBeforeTheLoopsFirstAttempt(t *testing.T) {
	t.Parallel()
	// Three attempts that give up, an approval with a note, the task's gate, a rejection there; then the loop again:
	// its first attempt is held by the spec reviewer, its second passes.
	script := works(5) + reviews("build-spec", majorFinding, majorFinding, majorFinding, majorFinding, fixedFinding("build.txt:1 says it; check unit passed")) +
		reviews("build-quality", "", "", "", "", "")
	r := startWith(t, setup{mode: "step-by-step", pack: unitCheck, nodes: rulingLoop, script: script})
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusStopped || r.State.PendingGate != gungnir.GateEscalation {
		t.Fatalf("Advance() = %+v, %v, at %s; want a stop at the loop that gave up", out, err, r.State.PendingGate)
	}
	const note = "The finding spec-1 is overruled."
	if err := Approve(context.Background(), r, "build", Note(r, "build", note)); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusStopped || out.Gate != "feature-gate" {
		t.Fatalf("Advance() = %+v, %v; want the task's gate", out, err)
	}
	const reason = "Add a footer."
	if err := Reject(context.Background(), r, "feature-gate", Reason(reason)); err != nil {
		t.Fatal(err)
	}
	if s := r.State; s.ReasonsGiven["build"] != 1 || s.RulingsGiven["build"] != 1 {
		t.Errorf("given before attempts %v and %v; want attempt 1 for both: the loop starts over", s.ReasonsGiven, s.RulingsGiven)
	}
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusStopped || out.Gate != "feature-gate" {
		t.Fatalf("Advance() = %+v, %v; want the task's gate again", out, err)
	}
	said := "What the person said:\n\n- note-build: " + note + "\n"
	first := ownRejectionAt(1) + reason + "\n\n" + operatorsRuling + rulingAcceptedAt(1) + said
	if p := promptOf(t, r, "build-4"); !strings.Contains(p, first) {
		t.Errorf("the loop's new first attempt:\n%s", p)
	}
	later := "## Input: rejection\n\n" + earlierRuling + strings.NewReplacer("attempt 4", "attempt 1", "attempt 5", "attempt 2").Replace(earlierForImplementer) + reason + "\n\n" +
		operatorsRuling + "This is an earlier ruling. Before attempt 1 a person accepted the work as it was when this loop gave up. This is attempt 2: the work has changed since. What the person said of it:\n\n" + said
	if p := promptOf(t, r, "build-5"); !strings.Contains(p, later) {
		t.Errorf("the loop's new second attempt:\n%s", p)
	}
}
