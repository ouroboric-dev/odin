package engine

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/run"
)

// part-done takes no rejection. The refusal says what the run waits for, and how to end the run and keep what it delivered.
func TestRejectPartDone(t *testing.T) {
	t.Parallel()
	p := fourInOrder()
	r := runInParts(t, "unattended", p, buildSteps(p))
	gitOut(t, filepath.Join(r.Operator, lib), "update-ref", "refs/heads/"+run.Branch(r.State.ID), "HEAD") // so lib is not delivered
	out := standsAt(t, r, report, api)
	before, ledger := partsOf(t, r), ledgerText(t, r)
	err := Reject(bg, r, "part-done", Reason("No."))
	if err == nil {
		t.Fatal("the rejection was taken")
	}
	for _, want := range []string{"nothing can be rejected at part-done", `before the part "tools/report"`, "- " + out.Waits[0].Line() + "\n",
		"stays in your repositories, on the branch " + run.Branch(r.State.ID) + ` of "repos/api", "repos/web"`,
		"only here: \"" + filepath.Join(r.Project, lib) + "\"", "Then run: " + r.State.Command("run rm") + "\n", "a new run"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not say %q:\n%v", want, err)
		}
	}
	if partsOf(t, r) != before || ledgerText(t, r) != ledger {
		t.Error("the refusal changed the run")
	}
}
