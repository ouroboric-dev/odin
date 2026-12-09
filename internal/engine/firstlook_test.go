package engine

import (
	"context"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/run"
)

// A loop whose checks used its first attempts gets one attempt more when the reviewers' first look, on its last
// attempt, holds the work (change first-look-attempt, FL-T02): the run goes on to a fourth attempt, the ledger line
// that starts it says why, and the task passes instead of stopping for a person.
func TestAFirstLookOnTheLastAttemptGoesOnToOneMoreAttemptWithTheLedgersNote(t *testing.T) {
	t.Parallel()
	const proof = "build.txt:1 holds it now; check unit passed"
	var b strings.Builder
	b.WriteString("steps:\n  build:\n")
	for _, content := range []string{"broken v1", "broken v2", "done v3", "done v4"} {
		b.WriteString("    - actions: [ " + write("build.txt", content) + " ]\n      result: { status: ok, output: '{\"summary\": \"done\"}' }\n")
	}
	script := b.String() +
		reviews("build-spec", reviewerFinding("spec-1", "spec", "open", ""), reviewerFinding("spec-1", "spec", "fixed", proof)) +
		reviews("build-simple", "", "") +
		reviews("build-quality", "", "")
	r := startWith(t, setup{mode: "key-points", pack: unitCheck, nodes: threeReviewers, script: script})
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want a run that is done after the extra attempt", out, err)
	}
	st := r.State.Loops["build"].State
	if st.Attempt != 4 || st.Extra != 4 || st.FirstLook != 3 || r.State.Attempts["build"] != 4 {
		t.Errorf("attempt %d, extra %d, first look %d, implementer sessions %d; want 4, 4, 3 and 4",
			st.Attempt, st.Extra, st.FirstLook, r.State.Attempts["build"])
	}
	text := ledgerText(t, r)
	want := "attempt 4 of 4 starts with 1 finding(s) open; one more than the bound of 3 attempts, given once because the reviewers first looked at attempt 3, the last within the bound"
	if !strings.Contains(text, want) {
		t.Errorf("the ledger lacks the extra attempt's note %q:\n%s", want, text)
	}
	if strings.Count(text, "one more than the bound") != 1 {
		t.Errorf("the note is in the ledger %d times, want once:\n%s", strings.Count(text, "one more than the bound"), text)
	}
}
