package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// A stage after an approval can only be changed by what is given to it: a note or decisions reach the stages whose
// input lists decisions, and nobody else. At a gate that a rejection sends back, with no later stage reading decisions,
// an approval can only freeze the stage as it is: a note there changes nothing, and the way to change the stage is a
// rejection. These tests pin that (the gate file says it before the person decides, and Approve refuses the note).

const noReaderNodes = "  - { id: plan, kind: agent, role: planner, prompt: p.md, repo: repos/app, input: [decisions, rejection], output: ygg.implement/v1 }\n" +
	"  - { id: plan-gate, kind: gate, gate: plan, reruns: plan }\n" +
	"  - { id: build, kind: agent, role: planner, prompt: p.md, repo: repos/app, input: [rejection], output: ygg.implement/v1 }\n"

const aReaderNodes = "  - { id: plan, kind: agent, role: planner, prompt: p.md, repo: repos/app, input: [decisions, rejection], output: ygg.implement/v1 }\n" +
	"  - { id: plan-gate, kind: gate, gate: plan, reruns: plan }\n" +
	"  - { id: build, kind: agent, role: planner, prompt: p.md, repo: repos/app, input: [decisions, rejection], output: ygg.implement/v1 }\n"

const recordOnlyNodes = "  - { id: plan, kind: agent, role: planner, prompt: p.md, repo: repos/app, input: [decisions, rejection], output: ygg.implement/v1 }\n" +
	"  - { id: plan-gate, kind: gate, gate: feature, reruns: plan }\n" +
	"  - { id: build, kind: agent, role: planner, prompt: p.md, repo: repos/app, input: [rejection], output: ygg.implement/v1 }\n"

const decideScript = `steps:
  plan:
    - actions: [ { write: { path: plan.md, content: "p1\n" } } ]
      result: { status: ok, summary: planned, output: '{"summary": "done"}' }
  build:
    - actions: [ { write: { path: build.md, content: "b1\n" } } ]
      result: { status: ok, summary: built, output: '{"summary": "done"}' }
`

func TestAnApprovalNoteWhereNoLaterStageReadsDecisionsIsRefused(t *testing.T) {
	t.Parallel()
	r := start(t, "step-by-step", "", noReaderNodes, decideScript)
	advanceTo(t, r, "plan-gate")
	err := Approve(bg, r, "plan-gate", Note(r, "plan-gate", "Use the small route."))
	if err == nil {
		t.Fatal("Approve() with a note at a gate nothing after it reads decisions from = nil, want a refusal")
	}
	for _, want := range []string{"plan-gate", "nothing after it reads decisions", "ygg run reject", "--reason"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal lacks %q: %v", want, err)
		}
	}
	s, loadErr := run.LoadState(r.Dir)
	if loadErr != nil {
		t.Fatal(loadErr)
	}
	if s.Pending != "plan-gate" || len(s.Decisions) != 0 {
		t.Errorf("the refused approval changed the run: pending %q, decisions %v", s.Pending, s.Decisions)
	}
	// The same approval with no note goes on.
	if err := Approve(bg, r, "plan-gate", Note(r, "plan-gate", "")); err != nil {
		t.Fatalf("Approve() with no note = %v, want it to go on", err)
	}
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want done", out, err)
	}
}

func TestAnApprovalNoteWhereALaterStageReadsDecisionsIsKept(t *testing.T) {
	t.Parallel()
	r := start(t, "step-by-step", "", aReaderNodes, decideScript)
	advanceTo(t, r, "plan-gate")
	if err := Approve(bg, r, "plan-gate", Note(r, "plan-gate", "Use the small route.")); err != nil {
		t.Fatalf("Approve() = %v, want the note taken: build reads decisions", err)
	}
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want done", out, err)
	}
	if p := sessionPrompt(t, r, "build-1"); !strings.Contains(p, decided("plan-gate", "Use the small route.")) {
		t.Errorf("build's prompt lacks the note:\n%s", p)
	}
}

func TestAnApprovalNoteAtAGateAfterTheWorkIsKeptAsARecord(t *testing.T) {
	t.Parallel()
	r := start(t, "step-by-step", "", recordOnlyNodes, decideScript)
	advanceTo(t, r, "plan-gate")
	if err := Approve(bg, r, "plan-gate", Note(r, "plan-gate", "Checked by hand.")); err != nil {
		t.Fatalf("Approve() = %v, want the note kept as a record: nothing reads it, and it is not a planning gate", err)
	}
}

func gateFileOf(t *testing.T, r *run.Run, gate string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.Dir, "gates", gate+"-1.md"))
	if err != nil {
		t.Fatal(err)
	}
	return unseen(string(b))
}

func TestTheGateFileSaysWhatApprovingDoesBeforeThePersonDecides(t *testing.T) {
	t.Parallel()
	r := start(t, "step-by-step", "", noReaderNodes, decideScript)
	advanceTo(t, r, "plan-gate")
	gf := gateFileOf(t, r, "plan-gate")
	if !strings.Contains(gf, "ygg run approve "+r.State.ID+" plan-gate\n") || strings.Contains(gf, "[--note") {
		t.Errorf("a gate nothing after it reads decisions from offers approve with no note:\n%s", gf)
	}
	for _, want := range []string{"Approving takes no note here", "stands as it is", "ygg run reject " + r.State.ID + ` plan-gate --reason "..."`, "A rejection re-runs plan with the reason"} {
		if !strings.Contains(gf, want) {
			t.Errorf("the gate file lacks %q:\n%s", want, gf)
		}
	}
	if strings.Contains(gf, "hold for every later stage") {
		t.Errorf("the gate file promises decisions to later stages that read none:\n%s", gf)
	}

	r2 := start(t, "step-by-step", "", aReaderNodes, decideScript)
	advanceTo(t, r2, "plan-gate")
	gf2 := gateFileOf(t, r2, "plan-gate")
	for _, want := range []string{`[--note "..." | --decisions <file>]`, "The decisions hold for every later stage"} {
		if !strings.Contains(gf2, want) {
			t.Errorf("a gate a later stage reads decisions from keeps its text; it lacks %q:\n%s", want, gf2)
		}
	}
}

func TestTheGateFileOfAGateAfterTheWorkSaysAnApprovalNoteIsOnlyRecorded(t *testing.T) {
	t.Parallel()
	r := start(t, "step-by-step", "", recordOnlyNodes, decideScript)
	advanceTo(t, r, "plan-gate")
	gf := gateFileOf(t, r, "plan-gate")
	for _, want := range []string{`[--note "..." | --decisions <file>]`, "recorded in the ledger and read by no stage", "A rejection re-runs plan with the reason"} {
		if !strings.Contains(gf, want) {
			t.Errorf("the gate file lacks %q:\n%s", want, gf)
		}
	}
	if strings.Contains(gf, "hold for every later stage") {
		t.Errorf("the gate file promises decisions to later stages that read none:\n%s", gf)
	}
}

func TestADecisionsReaderAfterAGateIsFoundInLoopsReviewersAndForeachBodies(t *testing.T) {
	t.Parallel()
	plain := schema.Node{ID: "a", Kind: schema.KindAgent, Input: []string{"rejection"}}
	reads := schema.Node{ID: "b", Kind: schema.KindAgent, Input: []string{"brief", "decisions"}}
	loopReviewer := schema.Node{ID: "l", Kind: schema.KindLoop, Input: []string{"rejection"},
		Reviewers: []schema.Reviewer{{ID: "r", Input: []string{"change", "decisions"}}}}
	foreach := func(body ...schema.Node) schema.Node {
		return schema.Node{ID: "t", Kind: schema.KindForeach, Body: body}
	}
	cases := []struct {
		name  string
		nodes []schema.Node
		from  int
		want  bool
	}{
		{"no later node", []schema.Node{plain}, 0, false},
		{"a node before the gate reads decisions, none after", []schema.Node{reads, plain}, 0, false},
		{"a later agent reads them", []schema.Node{plain, reads}, 0, true},
		{"a later loop's reviewer reads them", []schema.Node{plain, loopReviewer}, 0, true},
		{"a foreach body's node reads them", []schema.Node{plain, foreach(plain, reads)}, 0, true},
		{"a foreach body's loop reviewer reads them", []schema.Node{plain, foreach(loopReviewer)}, 0, true},
		{"a foreach body that reads none", []schema.Node{plain, foreach(plain, plain)}, 0, false},
	}
	for _, c := range cases {
		if got := decisionsReadAfter(c.nodes, c.from); got != c.want {
			t.Errorf("%s: decisionsReadAfter() = %v, want %v", c.name, got, c.want)
		}
	}
}
