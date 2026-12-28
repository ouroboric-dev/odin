package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/run"
)

// minorFinding is spec's finding that does not hold a task: the loop passes with it open.
const minorFinding = `{ id: spec-1, source: spec, severity: minor, location: "build.txt:1", claim: "build.txt doesn't say what the brief asks", status: open }`

// personOverruled is how the ledger's finding_overruled line begins when a person overruled the finding.
const personOverruled = "overruled by a person: "

// overruledBy reads the finding id of loop from the book: its status, whether a person overruled it and its proof.
func overruledBy(t *testing.T, r *run.Run, loop, id string) (gungnir.FindingStatus, bool, string) {
	t.Helper()
	rec := r.State.Loops[loop]
	if rec == nil || rec.State.Book.Records[id] == nil {
		t.Fatalf("loop %s has no finding %s in its book", loop, id)
	}
	f := rec.State.Book.Records[id]
	return f.Status, f.OverruledByPerson, f.Proof
}

// Change review-loop, §4.6: a rejection of a loop that gave up names the finding its reason overrules. The finding
// closes as overruled, with the reason as its proof; the implementer is not given it; the reviewer's repeat of the
// claim at the same place does not open it again, and the loop passes.
func TestARejectionOverrulesAReviewersFindingAndItsRepeatDoesNotReopenIt(t *testing.T) {
	t.Parallel()
	script := works(4) + reviews("build-spec", majorFinding, majorFinding, majorFinding, majorFinding) + reviews("build-quality", "", "", "", "")
	r := startWith(t, setup{mode: "key-points", pack: unitCheck, nodes: rulingLoop, script: script})
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusStopped || r.State.PendingGate != gungnir.GateEscalation {
		t.Fatalf("Advance() = %+v, %v, at %s; want a stop at the loop that gave up", out, err, r.State.PendingGate)
	}
	gate, _ := os.ReadFile(filepath.Join(r.Dir, "gates", "build-3.md"))
	if want := "--overrule <finding id>[,<finding id>]"; !strings.Contains(string(gate), want) {
		t.Errorf("the gate file does not name %q:\n%s", want, gate)
	}
	const reason = "The leaf's rules ask for this sentence, and they win over the task's words."
	if err := RejectOverruling(context.Background(), r, "build", Reason(reason), []string{"spec-1"}); err != nil {
		t.Fatalf("RejectOverruling() = %v", err)
	}
	wantGiven(t, r, gungnir.EventGateRejected, Reason(reason), []string{"spec-1"})
	if status, person, proof := overruledBy(t, r, "build", "spec-1"); status != gungnir.FindingOverruled || !person || !strings.Contains(proof, reason) {
		t.Errorf("spec-1 after the rejection: %s, by a person %v, proof %q; want overruled by a person with the reason", status, person, proof)
	}
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone { // key-points passes the task's gate by itself
		t.Fatalf("Advance() = %+v, %v; want done: the reviewer's repeat must not reopen the finding", out, err)
	}
	if p := promptOf(t, r, "build-4"); strings.Contains(p, "spec-1") || !strings.Contains(p, "## Input: open_findings\n\nNone.") {
		t.Errorf("the implementer's next attempt is given the overruled finding:\n%s", p)
	}
	if status, person, _ := overruledBy(t, r, "build", "spec-1"); status != gungnir.FindingOverruled || !person {
		t.Errorf("spec-1 after the reviewer repeated it: %s, by a person %v; want it still overruled", status, person)
	}
	ledger := ledgerText(t, r)
	if n := strings.Count(ledger, `"event":"finding_overruled"`); n != 1 {
		t.Errorf("the ledger holds %d finding_overruled lines, want 1", n)
	}
	for _, want := range []string{`"ygg.finding.id":"spec-1"`, personOverruled + "build.txt:1: build.txt doesn't say what the brief asks"} {
		if !strings.Contains(ledger, want) {
			t.Errorf("the ledger lacks %q", want)
		}
	}
	if strings.Contains(ledger, `"event":"finding_reopened"`) {
		t.Error("the ledger holds a finding_reopened line: the repeat reopened an overruled finding")
	}
}

// The same at a gate inside a task: the rejection sends the work back to the task's loop, which starts over, and
// the overruling stays with it. Here the reviewer's finding is a minor one, the only kind a loop that passed leaves
// open.
func TestAnOverrulingAtTheTasksGateStaysWhenTheLoopStartsOver(t *testing.T) {
	t.Parallel()
	script := works(3) + reviews("build-spec", minorFinding, minorFinding, minorFinding) + reviews("build-quality", "", "", "")
	r := startWith(t, setup{mode: "step-by-step", pack: unitCheck, nodes: rulingLoop, script: script})
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusStopped || out.Gate != "feature-gate" {
		t.Fatalf("Advance() = %+v, %v; want a stop at the task's gate", out, err)
	}
	if gate, _ := os.ReadFile(filepath.Join(r.Dir, "gates", "feature-gate-1.md")); !strings.Contains(string(gate), "--overrule <finding id>[,<finding id>]") {
		t.Errorf("the gate file of a gate that runs a loop again does not name --overrule:\n%s", gate)
	}
	const reason = "The sentence is right as it is: the brief asks for no more."
	if err := RejectOverruling(context.Background(), r, "feature-gate", Reason(reason), []string{"spec-1"}); err != nil {
		t.Fatalf("RejectOverruling() = %v", err)
	}
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusStopped || out.Gate != "feature-gate" {
		t.Fatalf("Advance() = %+v, %v; want the task's gate again", out, err)
	}
	if status, person, proof := overruledBy(t, r, "build", "spec-1"); status != gungnir.FindingOverruled || !person || !strings.Contains(proof, reason) {
		t.Errorf("spec-1 after the loop started over: %s, by a person %v, proof %q; want it still overruled by a person", status, person, proof)
	}
	if open := r.State.Loops["build"].State.Book.Open(); len(open) != 0 {
		t.Errorf("the loop that started over has open findings: %+v", open)
	}
	if p := promptOf(t, r, "build-2"); strings.Contains(p, "spec-1") {
		t.Errorf("the implementer's next attempt is given the overruled finding:\n%s", p)
	}
	if got := r.State.Summaries["build"]; !strings.Contains(got, "1 a person overruled") {
		t.Errorf("the loop's summary = %q; want it to count the finding a person overruled", got)
	}
	// A later rejection at the gate, with no finding named, keeps what the person overruled before.
	if err := Reject(context.Background(), r, "feature-gate", Reason("Add a footer.")); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusStopped || out.Gate != "feature-gate" {
		t.Fatalf("Advance() = %+v, %v; want the task's gate a third time", out, err)
	}
	if status, person, _ := overruledBy(t, r, "build", "spec-1"); status != gungnir.FindingOverruled || !person {
		t.Errorf("spec-1 after a later rejection: %s, by a person %v; want it still overruled by a person", status, person)
	}
	if ledger := ledgerText(t, r); strings.Count(ledger, `"event":"finding_overruled"`) != 1 || !strings.Contains(ledger, personOverruled) ||
		strings.Contains(ledger, `"event":"finding_reopened"`) || strings.Count(ledger, `"event":"finding_raised"`) != 1 {
		t.Errorf("the ledger must hold the finding raised once, overruled once by a person and never reopened:\n%s", ledger)
	}
}

// A rejection that answers a reviewer that could not review runs the reviewers again and not the implementer. It
// takes the flag too: here the other reviewer's finding is overruled, and the loop passes with no new attempt.
func TestARejectionOfABlockedReviewerOverrulesAFindingToo(t *testing.T) {
	t.Parallel()
	blocked := "    - result: { status: ok, output: " + blockedReview + " }\n"
	script := works(1) + reviews("build-spec", majorFinding) + "  build-quality:\n" + blocked + blocked + "    - result: { status: ok, report: [ ] }\n"
	r := startWith(t, setup{mode: "key-points", pack: unitCheck, nodes: rulingLoop, script: script})
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusStopped || r.State.PendingGate != gungnir.GateEscalation || r.State.Loops["build"].Escalation.Reviewer != "quality" {
		t.Fatalf("Advance() = %+v, %v, at %s; want a stop for the reviewer quality", out, err, r.State.PendingGate)
	}
	if err := RejectOverruling(context.Background(), r, "build", Reason("The change is build.txt; and spec-1 asks for more than the brief."), []string{"spec-1"}); err != nil {
		t.Fatalf("RejectOverruling() = %v", err)
	}
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want done", out, err)
	}
	if r.State.Attempts["build"] != 1 {
		t.Errorf("the implementer ran %d times, want 1", r.State.Attempts["build"])
	}
	if status, person, _ := overruledBy(t, r, "build", "spec-1"); status != gungnir.FindingOverruled || !person {
		t.Errorf("spec-1: %s, by a person %v; want overruled by a person", status, person)
	}
}

// Every id is checked before anything is written: an id that is not an open finding of the loop, a finding of a
// check, an id given twice, an overruling with no reason, and a gate that sends the work back to no loop each refuse
// the rejection, and the run and its ledger stay as they were.
func TestAnOverrulingThatCannotBeTakenRefusesTheRejectionAndChangesNothing(t *testing.T) {
	t.Parallel()
	todo := "steps:\n  build:\n"
	for range 3 {
		todo += "    - actions: [ " + write("build.txt", "todo") + " ]\n      result: { status: ok, output: '{\"summary\": \"done\"}' }\n"
	}
	cases := map[string]struct {
		script, mode, gate string
		d                  func() any
		ids                []string
		want               string
	}{
		"an id the loop does not hold":    {works(3) + reviews("build-spec", majorFinding, majorFinding, majorFinding) + reviews("build-quality", "", "", ""), "key-points", "build", nil, []string{"spec-9"}, "spec-9 is not an open finding of the loop build"},
		"one good id and one unknown":     {works(3) + reviews("build-spec", majorFinding, majorFinding, majorFinding) + reviews("build-quality", "", "", ""), "key-points", "build", nil, []string{"spec-1", "quality-1"}, "quality-1 is not an open finding of the loop build"},
		"an id given twice":               {works(3) + reviews("build-spec", majorFinding, majorFinding, majorFinding) + reviews("build-quality", "", "", ""), "key-points", "build", nil, []string{"spec-1", "spec-1"}, "spec-1 is named twice"},
		"a finding of a check":            {todo, "key-points", "build", nil, []string{"check-unit-result"}, "check-unit-result is a finding of the check unit"},
		"a gate with no loop behind it":   {"", "step-by-step", "design-gate", nil, []string{"spec-1"}, "no loop"},
		"a finding that is closed":        {works(2) + reviews("build-spec", majorFinding, fixedFinding("build.txt:1 says it; check unit passed")) + reviews("build-quality", "", ""), "step-by-step", "feature-gate", nil, []string{"spec-1"}, "spec-1 is not an open finding of the loop build"},
		"an overruling without a reason":  {works(3) + reviews("build-spec", majorFinding, majorFinding, majorFinding) + reviews("build-quality", "", "", ""), "key-points", "build", func() any { return true }, []string{"spec-1"}, "reason"},
		"an empty id":                     {works(3) + reviews("build-spec", majorFinding, majorFinding, majorFinding) + reviews("build-quality", "", "", ""), "key-points", "build", nil, []string{""}, "empty"},
		"an id that is the loop's node":   {works(3) + reviews("build-spec", majorFinding, majorFinding, majorFinding) + reviews("build-quality", "", "", ""), "key-points", "build", nil, []string{"build"}, "build is not an open finding of the loop build"},
		"a finding of a check by its src": {todo, "key-points", "build", nil, []string{"unit"}, "unit is not an open finding of the loop build"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			nodes, script := rulingLoop, c.script
			if c.gate == "design-gate" {
				nodes = "  - { id: design, kind: agent, role: planner, prompt: p.md, repo: repos/app, input: [decisions, rejection], output: ygg.implement/v1 }\n" +
					"  - { id: design-gate, kind: gate, gate: spec, reruns: design }\n"
				script = "steps:\n  design:\n    - actions: [ " + write("design.md", "the design") + " ]\n      result: { status: ok, output: '{\"summary\": \"done\"}' }\n"
			}
			r := startWith(t, setup{mode: c.mode, pack: unitCheck, nodes: nodes, script: script})
			if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusStopped || out.Gate != c.gate {
				t.Fatalf("Advance() = %+v, %v; want a stop at %s", out, err, c.gate)
			}
			if gate, err := os.ReadFile(filepath.Join(r.Dir, "gates", "design-gate-1.md")); c.gate == "design-gate" && (err != nil || strings.Contains(string(gate), "--overrule")) {
				t.Errorf("the gate file of a gate that runs no loop again names --overrule:\n%s", gate)
			}
			state, _ := os.ReadFile(filepath.Join(r.Dir, "run.json"))
			ledger := ledgerText(t, r)
			d := Reason("The reviewer asks for more than the brief.")
			if c.d != nil {
				d = Reason("")
			}
			err := RejectOverruling(context.Background(), r, c.gate, d, c.ids)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("RejectOverruling() = %v; want a refusal that says %q", err, c.want)
			}
			if after, _ := os.ReadFile(filepath.Join(r.Dir, "run.json")); string(after) != string(state) {
				t.Error("the refused rejection changed run.json")
			}
			if after := ledgerText(t, r); after != ledger {
				t.Errorf("the refused rejection wrote to the ledger:\n%s", strings.TrimPrefix(after, ledger))
			}
			if r.State.Pending != c.gate || r.State.Status != run.StatusStopped {
				t.Errorf("the run after the refusal: pending %q, %s; want it still stopped at %s", r.State.Pending, r.State.Status, c.gate)
			}
			if rec := r.State.Loops["build"]; rec != nil {
				for id, f := range rec.State.Book.Records {
					if f.Status == gungnir.FindingOverruled {
						t.Errorf("the refused rejection overruled %s in memory", id)
					}
				}
			}
		})
	}
}
