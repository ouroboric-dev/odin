package engine

import (
	"context"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/run"
)

// threeReviewers is a loop with the check unit and three reviewers, in the order of the software graph: the
// one that checks the task, the one that checks simplicity and the one that checks quality.
const threeReviewers = `  - id: build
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
      - { id: simple, role: planner, prompt: p.md, input: [change, open_findings, check_results, rejection], output: ygg.review/v1 }
      - { id: quality, role: planner, prompt: p.md, input: [change, open_findings, check_results, rejection], output: ygg.review/v1 }
`

func reviewerFinding(id, source, status, proof string) string {
	f := `{ id: ` + id + `, source: ` + source + `, severity: major, location: "build.txt:1", claim: "` + source + ` holds build.txt", status: ` + status
	if proof != "" {
		f += `, proof: "` + proof + `"`
	}
	return f + " }"
}

// Every reviewer looks at an attempt that passes its checks, whatever a reviewer before it found (spec §9.5): the
// next attempt gets every finding at once, and the task that three reviewers each hold once is two attempts.
func TestEveryReviewerLooksAtAnAttemptThatTheFirstReviewerBlocks(t *testing.T) {
	t.Parallel()
	const proof = "build.txt:1 holds it now; check unit passed"
	script := works(2) +
		"  build-spec:\n    - result: { status: ok, report: [ " + reviewerFinding("spec-1", "spec", "open", "") + " ] }\n" +
		"    - result: { status: ok, report: [ " + reviewerFinding("spec-1", "spec", "fixed", proof) + " ] }\n" +
		"  build-simple:\n    - result: { status: ok, report: [ " + reviewerFinding("simple-1", "simple", "open", "") + " ] }\n" +
		"    - result: { status: ok, report: [ " + reviewerFinding("simple-1", "simple", "fixed", proof) + " ] }\n" +
		"  build-quality:\n    - result: { status: ok, report: [ " + reviewerFinding("quality-1", "quality", "open", "") + " ] }\n" +
		"    - result: { status: ok, report: [ " + reviewerFinding("quality-1", "quality", "fixed", proof) + " ] }\n"
	r := startWith(t, setup{mode: "key-points", pack: unitCheck, nodes: threeReviewers, script: script})
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want a run that is done", out, err)
	}
	st := r.State.Loops["build"].State
	if st.Attempt != 2 || r.State.Attempts["build"] != 2 {
		t.Errorf("the loop ended in attempt %d with %d implementer sessions; want 2 and 2", st.Attempt, r.State.Attempts["build"])
	}
	for _, rv := range []string{"spec", "simple", "quality"} {
		if got := r.State.Attempts["build-"+rv]; got != 2 {
			t.Errorf("reviewer %s had %d sessions, want 2: one in each attempt", rv, got)
		}
		if got := st.Looked[rv]; got != 2 {
			t.Errorf("the state says %s last looked at attempt %d, want 2", rv, got)
		}
	}
	// The second attempt is told of all three findings, although the first reviewer alone would have held the work.
	second := promptOf(t, r, "build-2")
	for _, id := range []string{"spec-1", "simple-1", "quality-1"} {
		if !strings.Contains(second, `"id": "`+id+`"`) {
			t.Errorf("the second attempt was not given %s:\n%s", id, second)
		}
	}
}

// A round that stops in its middle goes on where it stopped: after a resume only the reviewers that have not
// answered in this attempt are asked. The ones that answered are not paid for twice.
func TestAResumeInTheMiddleOfARoundAsksOnlyTheReviewersThatHaveNotAnswered(t *testing.T) {
	t.Parallel()
	script := works(1) +
		"  build-spec:\n    - result: { status: ok, report: [ " + reviewerFinding("spec-1", "spec", "open", "") + " ] }\n" +
		"  build-simple:\n    - result: { status: ok, report: [] }\n" +
		"  build-quality:\n    - { error: \"usage limit reached\", kind: quota, usage: { in: 30, out: 3, turns: 1 } }\n" +
		"    - result: { status: ok, report: [] }\n"
	// One attempt only. The reviewers' first look is then on the last attempt, so spec's finding gives the loop its
	// one extra attempt (change first-look-attempt); the script has no second piece of work, so that attempt fails the
	// check and the loop gives up with no second review round.
	nodes := strings.Replace(threeReviewers, "attempts: 3", "attempts: 1", 1)
	r := startWith(t, setup{mode: "key-points", pack: unitCheck, nodes: nodes, script: script})
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusPaused {
		t.Fatalf("Advance() = %+v, %v; want a run paused at the third reviewer", out, err)
	}
	st := r.State.Loops["build"].State
	if st.Phase != "ladder" || st.Looked["spec"] != 1 || st.Looked["simple"] != 1 || st.Looked["quality"] != 0 {
		t.Fatalf("the paused loop: phase %s, looked %v; want the ladder with spec and simple at attempt 1", st.Phase, st.Looked)
	}
	r = reopen(t, r)
	// The loop gives up in the end: its one attempt is used with spec's finding open. What counts here is who
	// was asked on the way.
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusStopped || out.Gate != "build" {
		t.Fatalf("the resume: %+v, %v; want a stop at the loop that gave up", out, err)
	}
	got := r.State.Attempts
	if got["build"] != 2 || got["build-spec"] != 1 || got["build-simple"] != 1 || got["build-quality"] != 2 {
		t.Errorf("sessions after the resume: implementer %d, spec %d, simple %d, quality %d; want 2 (the extra attempt), 1, 1 and 2 (the quota, then the review)",
			got["build"], got["build-spec"], got["build-simple"], got["build-quality"])
	}
	if l := r.State.Loops["build"].State.Looked; l["quality"] != 1 {
		t.Errorf("after the resume the state says quality last looked at attempt %d, want 1", l["quality"])
	}
}

// The answers of a loop's reviewers are outputs that the next stop shows.
func TestAStopRecordsTheReviewersAnswers(t *testing.T) {
	t.Parallel()
	script := works(1) + "  build-spec:\n    - result: { status: ok, report: [] }\n  build-simple:\n    - result: { status: ok, report: [] }\n" +
		"  build-quality:\n    - result: { status: ok, report: [] }\n"
	r := startWith(t, setup{mode: "step-by-step", pack: unitCheck, nodes: threeReviewers + "  - { id: after, kind: gate, gate: feature }\n", script: script})
	advanceTo(t, r, "after")
	stop := wantStopRecord(t, r)
	for _, key := range []string{"build", "build-spec", "build-simple", "build-quality"} {
		out, kept := r.State.Outputs[key]
		if !kept {
			t.Fatalf("the run keeps no output of %s: %v", key, r.State.Outputs)
		}
		wantRecorded(t, stop, gungnir.SeenOutput, out.Path)
	}
}
