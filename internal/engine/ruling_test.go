package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/run"
)

// rulingLoop is a loop with the check unit and two reviewers, spec and quality, and the task's gate after it.
const rulingLoop = `  - id: build
    kind: loop
    input: [rejection, refusal, open_findings, check_results]
    output: ygg.implement/v1
    repo: repos/app
    role: planner
    prompt: p.md
    attempts: 3
    checks: [unit]
    reviewers:
      - { id: spec, role: planner, prompt: p.md, input: [change, open_findings, check_results, rejection], output: ygg.review/v1 }
      - { id: quality, role: planner, prompt: p.md, input: [change, open_findings, check_results, rejection], output: ygg.review/v1 }
  - { id: feature-gate, kind: gate, gate: feature }
`

// The words of the rejection input, as a loop's sessions read them, written out: a change to them is a change to
// what every session is told.
const (
	operatorsRuling = "### The operator's ruling\n\n"
	rulingSentBack  = "A person sent the work back to the implementer at an approval point, and this is why:\n\n"
	ownRejection    = "## Input: rejection\n\nA person sent the last attempt back at an approval point, and this is why:\n\n"
)

// The same words in the first attempt after the decision, which is attempt n of the loop: each names the attempt
// (change review-loop, §7.2 Decide). The constants above are the words of a state saved with no attempt.
func ownRejectionAt(n int) string {
	return fmt.Sprintf("## Input: rejection\n\nA person sent the last attempt back at an approval point, before this attempt (attempt %d), and this is why:\n\n", n)
}

func rulingSentBackAt(n int) string {
	return fmt.Sprintf("A person sent the work back to the implementer at an approval point, before this attempt (attempt %d), and this is why:\n\n", n)
}

func rulingAcceptedAt(n int) string {
	return fmt.Sprintf("A person accepted the work as it was when this loop gave up, before this attempt (attempt %d), and said this of it:\n\n", n)
}

// works is n implementer sessions whose work passes the unit check.
func works(n int) string {
	var b strings.Builder
	b.WriteString("steps:\n  build:\n")
	for i := 1; i <= n; i++ {
		b.WriteString("    - actions: [ " + write("build.txt", "done v"+string(rune('0'+i))) + " ]\n      result: { status: ok, output: '{\"summary\": \"done\"}' }\n")
	}
	return b.String()
}

// reviews is the script of one reviewer's sessions: each report is the list of its findings, as YAML.
func reviews(key string, reports ...string) string {
	var b strings.Builder
	b.WriteString("  " + key + ":\n")
	for _, rep := range reports {
		b.WriteString("    - result: { status: ok, report: [ " + rep + " ] }\n")
	}
	return b.String()
}

// Change given-up-tasks, §7.2 Decide: a person's reason at a task's gate reaches the loop's reviewers as well as its
// implementer. Each reviewer reads it in its rejection input, under the heading "The operator's ruling".
func TestARejectionAtTheTasksGateReachesEachReviewerAsTheOperatorsRuling(t *testing.T) {
	t.Parallel()
	script := works(2) + reviews("build-spec", "", "") + reviews("build-quality", "", "")
	r := startWith(t, setup{mode: "step-by-step", pack: unitCheck, nodes: rulingLoop, script: script})
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusStopped || out.Gate != "feature-gate" {
		t.Fatalf("Advance() = %+v, %v; want a stop at the task's gate", out, err)
	}
	for _, stem := range []string{"build-spec-1", "build-quality-1"} {
		if p := promptOf(t, r, stem); !strings.Contains(p, "## Input: rejection\n\nNone.") {
			t.Errorf("%s: before any ruling the rejection input is not empty:\n%s", stem, p)
		}
	}
	const reason = "Where the task and the leaf's rules disagree, the leaf's rules win: the service makes the folder."
	if err := Reject(context.Background(), r, "feature-gate", Reason(reason)); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusStopped || out.Gate != "feature-gate" {
		t.Fatalf("Advance() = %+v, %v; want the task's gate again", out, err)
	}
	if p := promptOf(t, r, "build-2"); !strings.Contains(p, ownRejectionAt(1)+reason) {
		t.Errorf("the implementer's next attempt lacks the reason:\n%s", p)
	}
	for _, stem := range []string{"build-spec-2", "build-quality-2"} {
		if p := promptOf(t, r, stem); !strings.Contains(p, "## Input: rejection\n\n"+operatorsRuling+rulingSentBackAt(1)+reason+"\n") {
			t.Errorf("%s lacks the operator's ruling:\n%s", stem, p)
		}
	}
	if len(r.State.Reasons) != 0 || len(r.State.Rulings) != 0 {
		t.Errorf("after the loop passed: reasons %v, rulings %v; want none", r.State.Reasons, r.State.Rulings)
	}
}

// The same for a rejection at a loop that gave up: the reason is the implementer's rejection, as before, and the
// ruling of each reviewer. The gate file says so. Every reviewer looked at each of the three attempts (spec §9.5),
// so the one with no finding reads the ruling in its fourth session.
func TestARejectionOfALoopThatGaveUpReachesEachReviewerAsTheOperatorsRuling(t *testing.T) {
	t.Parallel()
	script := works(4) + reviews("build-spec", majorFinding, majorFinding, majorFinding, fixedFinding("build.txt:1 says it; check unit passed")) +
		reviews("build-quality", "", "", "", "")
	r := startWith(t, setup{mode: "key-points", pack: unitCheck, nodes: rulingLoop, script: script})
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusStopped || r.State.PendingGate != gungnir.GateEscalation {
		t.Fatalf("Advance() = %+v, %v, at %s; want a stop at the loop that gave up", out, err, r.State.PendingGate)
	}
	gate, _ := os.ReadFile(filepath.Join(r.Dir, "gates", "build-3.md"))
	for _, want := range []string{"The reason goes to the implementer's next attempt, as its rejection input, and to each reviewer of the loop, as the operator's ruling",
		"A note goes to each reviewer of the loop, and to the implementer, as the operator's ruling"} {
		if !strings.Contains(unseen(string(gate)), want) {
			t.Errorf("the gate file lacks %q:\n%s", want, gate)
		}
	}
	const reason = "The finding spec-1 is right: write the whole sentence."
	if err := Reject(context.Background(), r, "build", Reason(reason)); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone { // key-points passes the task's gate by itself
		t.Fatalf("Advance() = %+v, %v; want done", out, err)
	}
	if p := promptOf(t, r, "build-4"); !strings.Contains(p, ownRejectionAt(4)+reason) || strings.Contains(p, operatorsRuling) {
		t.Errorf("the implementer's next attempt holds the reason other than as its rejection:\n%s", p)
	}
	if got := r.State.Attempts["build-quality"]; got != 4 {
		t.Errorf("the second reviewer had %d sessions, want 4: it looks at every attempt that passes its checks", got)
	}
	for _, stem := range []string{"build-spec-4", "build-quality-4"} {
		if p := promptOf(t, r, stem); !strings.Contains(p, "## Input: rejection\n\n"+operatorsRuling+rulingSentBackAt(4)+reason+"\n") {
			t.Errorf("%s lacks the operator's ruling:\n%s", stem, p)
		}
	}
	if len(r.State.Reasons) != 0 || len(r.State.Rulings) != 0 {
		t.Errorf("after the loop passed: reasons %v, rulings %v; want none", r.State.Reasons, r.State.Rulings)
	}
}

// An approval's note at a loop that gave up is a ruling too: when the loop runs again, here after a rejection at the
// task's gate, each reviewer reads the note and the gate's reason under the one heading, and the implementer reads
// the note under it beside its rejection. The note is kept until the loop next passes, as a rejection's reason is.
func TestAnApprovalsNoteAtALoopThatGaveUpReachesTheReviewersWhenTheLoopRunsAgain(t *testing.T) {
	t.Parallel()
	script := works(4) + reviews("build-spec", majorFinding, majorFinding, majorFinding, "") + reviews("build-quality", "", "", "", "")
	r := startWith(t, setup{mode: "step-by-step", pack: unitCheck, nodes: rulingLoop, script: script})
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusStopped || r.State.PendingGate != gungnir.GateEscalation {
		t.Fatalf("Advance() = %+v, %v, at %s; want a stop at the loop that gave up", out, err, r.State.PendingGate)
	}
	const note = "The finding spec-1 is overruled: the leaf's rules ask for this sentence."
	if err := Approve(context.Background(), r, "build", Note(r, "build", note)); err != nil {
		t.Fatal(err)
	}
	said := "What the person said:\n\n- note-build: " + note + "\n"
	if got := r.State.Rulings["build"]; got != strings.TrimSuffix(said, "\n") {
		t.Errorf("the ruling kept at the approval = %q", got)
	}
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusStopped || out.Gate != "feature-gate" {
		t.Fatalf("Advance() = %+v, %v; want the task's gate", out, err)
	}
	const reason = "Add a footer."
	if err := Reject(context.Background(), r, "feature-gate", Reason(reason)); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusStopped || out.Gate != "feature-gate" {
		t.Fatalf("Advance() = %+v, %v; want the task's gate again", out, err)
	}
	if p := promptOf(t, r, "build-4"); !strings.Contains(p, ownRejectionAt(1)+reason+"\n\n"+operatorsRuling+rulingAcceptedAt(1)+said) {
		t.Errorf("the implementer's new first attempt lacks the note as a ruling:\n%s", p)
	}
	for _, stem := range []string{"build-spec-4", "build-quality-4"} {
		if p := promptOf(t, r, stem); !strings.Contains(p, "## Input: rejection\n\n"+operatorsRuling+rulingSentBackAt(1)+reason+"\n\n"+rulingAcceptedAt(1)+said) {
			t.Errorf("%s lacks the two rulings:\n%s", stem, p)
		}
	}
	if len(r.State.Reasons) != 0 || len(r.State.Rulings) != 0 {
		t.Errorf("after the loop passed: reasons %v, rulings %v; want none", r.State.Reasons, r.State.Rulings)
	}
}

// An approval with no note keeps no ruling, and a reviewer that is answered at its own block still reads the answer
// as its own rejection: the ruling is the word on the work, not the answer to a reviewer that could not look.
func TestAnApprovalWithNoNoteKeepsNoRuling(t *testing.T) {
	t.Parallel()
	script := works(3) + reviews("build-spec", majorFinding, majorFinding, majorFinding) + reviews("build-quality", "", "", "")
	r := startWith(t, setup{mode: "key-points", pack: unitCheck, nodes: rulingLoop, script: script})
	if out, _ := Advance(context.Background(), r); out.Status != run.StatusStopped {
		t.Fatalf("Advance() = %+v; want a stop", out)
	}
	if err := Approve(context.Background(), r, "build", Note(r, "build", "")); err != nil {
		t.Fatal(err)
	}
	if len(r.State.Rulings) != 0 {
		t.Errorf("rulings after an approval with no note = %v", r.State.Rulings)
	}
}

// A ruling is about the work of its loop. When the run goes back past the loop, to a node before it, the task the
// loop builds may be another one: the note kept at an approval goes with the loop's record.
func TestAKeptNoteGoesWhenTheRunGoesBackPastItsLoop(t *testing.T) {
	t.Parallel()
	nodes := "  - { id: first, kind: agent, role: planner, prompt: p.md, repo: repos/app, input: [rejection], output: ygg.implement/v1 }\n" +
		reviewLoop + "  - { id: feature-gate, kind: gate, gate: feature, reruns: first }\n"
	script := works(4) + "  first:\n    - result: { status: ok, output: '{\"summary\": \"done\"}' }\n    - result: { status: ok, output: '{\"summary\": \"done\"}' }\n" +
		reviews("build-spec", majorFinding, majorFinding, majorFinding, "")
	r := startWith(t, setup{mode: "step-by-step", pack: unitCheck, nodes: nodes, script: script})
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusStopped || r.State.PendingGate != gungnir.GateEscalation {
		t.Fatalf("Advance() = %+v, %v, at %s; want a stop at the loop that gave up", out, err, r.State.PendingGate)
	}
	if err := Approve(context.Background(), r, "build", Note(r, "build", "The finding spec-1 is overruled.")); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusStopped || out.Gate != "feature-gate" {
		t.Fatalf("Advance() = %+v, %v; want the gate", out, err)
	}
	if err := Reject(context.Background(), r, "feature-gate", Reason("Start from another first step.")); err != nil {
		t.Fatal(err)
	}
	if len(r.State.Rulings) != 0 {
		t.Errorf("rulings after the run went back past the loop = %v; want none", r.State.Rulings)
	}
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusStopped || out.Gate != "feature-gate" {
		t.Fatalf("Advance() = %+v, %v; want the gate again", out, err)
	}
	for _, stem := range []string{"build-4", "build-spec-4"} {
		if p := promptOf(t, r, stem); !strings.Contains(p, "## Input: rejection\n\nNone.") {
			t.Errorf("%s holds a rejection or a ruling of the work that was dropped:\n%s", stem, p)
		}
	}
}
