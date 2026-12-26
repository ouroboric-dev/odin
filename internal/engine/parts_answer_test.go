package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// approvals are the lines of the ledger that say that part-done was approved.
func approvals(t *testing.T, r *run.Run) (out []gungnir.Event) {
	t.Helper()
	for _, e := range eventsNamed(t, r, gungnir.EventGateApproved) {
		if e.Gate == "part-done" {
			out = append(out, e)
		}
	}
	return out
}

// An approval at part-done looks again at what the part waits for. The run stays while something is missing, and goes on after that.
func TestAnApprovalLooksAgain(t *testing.T) {
	t.Parallel()
	p := fourInOrder()
	r := runInParts(t, "unattended", p, buildSteps(p))
	standsAt(t, r, report, api)
	if err := Approve(bg, r, "p-t001-implement", schema.Decisions{}); err == nil || !strings.Contains(err.Error(), "is waiting at part-done, not p-t001-implement") {
		t.Errorf("Approve() of the node = %v", err)
	}
	if err := Reject(bg, r, "part-done", Reason("No.")); err == nil || Rejectable(r) || !Approvable(r) {
		t.Errorf("Reject() = %v, and the stop takes an approval: %v, a rejection: %v", err, Approvable(r), Rejectable(r))
	}
	approve := func() {
		t.Helper()
		if err := Approve(bg, r, "part-done", schema.Decisions{}); err != nil {
			t.Fatal(err)
		}
	}
	approve()
	standsAt(t, r, report, api)
	if got := approvals(t, r); len(got) != 0 || len(eventsNamed(t, r, gungnir.EventGatePending)) != 1 {
		t.Errorf("nothing was merged, and the ledger has the approvals %+v", got)
	}
	isMerged(r, api)
	approve()
	if got := approvals(t, r); len(got) != 1 || got[0].Node != "p-t001-implement" {
		t.Errorf("the ledger has the approvals %+v", got)
	}
	ends(t, r)
}

// Only a note can be given with an approval at part-done, since no stage reads what is decided there.
func TestPartDoneTakesNoDecisions(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(report, needs(api, "a.txt")))
	r := runInParts(t, "unattended", p, buildSteps(p))
	standsAt(t, r, report, api)
	isMerged(r, api)
	before := ledgerText(t, r)
	for _, d := range []schema.Decisions{
		{Decisions: []schema.Decision{{ID: "scope", Text: "Leave the page out."}}},
		{Decisions: []schema.Decision{{ID: "note-part-done", Text: "Merged."}, {ID: "scope", Text: "Leave the page out."}}},
	} {
		if err := Approve(bg, r, "part-done", d); err == nil || !strings.Contains(err.Error(), "no stage reads a decision or an answer that is given at part-done") {
			t.Errorf("Approve(%+v) = %v", d, err)
		}
	}
	if err := onlyANote(schema.Decisions{Answers: []schema.Answer{{Question: "q1", Text: "Yes."}}}); err == nil {
		t.Error("an answer to a question of the design is taken")
	}
	if after := ledgerText(t, r); after != before || r.State.PendingGate != gungnir.GatePartDone {
		t.Errorf("a refused answer changed the run:\n%s", after)
	}
	if err := Approve(bg, r, "part-done", Note(r, "part-done", "Merged.")); err != nil {
		t.Errorf("a note is refused: %v", err)
	}
}

// The same approval tries a delivery again that failed, and the gate file then says what is left.
func TestAnApprovalTriesAFailedDeliveryAgain(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(report, needs(api, "a.txt")))
	r := runInParts(t, "unattended", p, buildSteps(p))
	theirs := filepath.Join(r.Operator, api)
	gitOut(t, theirs, "update-ref", "refs/heads/"+run.Branch(r.State.ID), "HEAD")
	if out := standsAt(t, r, report, api); !strings.Contains(out.Waits[0].Line(), "its work is not on the branch") {
		t.Errorf("the line is %q", out.Waits[0].Line())
	}
	gitOut(t, theirs, "update-ref", "-d", "refs/heads/"+run.Branch(r.State.ID))
	if err := Approve(bg, r, "part-done", schema.Decisions{}); err != nil {
		t.Fatal(err)
	}
	out := standsAt(t, r, report, api)
	text, err := os.ReadFile(filepath.Join(r.Dir, "gates", "part-done-2.md"))
	if err != nil || !strings.Contains(out.Waits[0].Line(), "open a pull request there") || !strings.Contains(string(text), out.Waits[0].Line()) {
		t.Errorf("the line is %q, and the gate file (%v)\n%s", out.Waits[0].Line(), err, text)
	}
	if at := branchIn(t, r, api); at != r.State.Leaves[api].Landed {
		t.Errorf("the branch is at %q", at)
	}
}
