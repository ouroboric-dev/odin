package metrics

import (
	"bytes"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
)

// Spec §10.2 (change given-up-tasks): a retry counts as an intervention, as a rejection does. The record's schema
// has no counter of its own for it, so it is counted with the rejections, and its item says that it was a retry.
func TestARetryCountsAsAnInterventionAsARejectionDoesAndItsItemSaysRetry(t *testing.T) {
	f := newFake(t)
	f.log(0, gungnir.Event{Name: gungnir.EventRunStarted})
	f.log(1, gungnir.Event{Name: gungnir.EventGateRejected, Node: "plan-gate", Gate: "plan-gate", Note: "split task 3"})
	f.log(2, gungnir.Event{Name: gungnir.EventRunFinished, Result: "done, with 2 task(s) blocked: p-T002, p-T004"})
	f.log(30, gungnir.Event{Name: gungnir.EventRunResumed, Note: "ygg run retry p-T002"})
	f.log(30, gungnir.Event{Name: gungnir.EventTaskRetried, Task: "p-t002", Note: "The realm's rule wins.", Result: "p-T002 p-T004"})
	f.log(31, gungnir.Event{Name: gungnir.EventRunFinished, Result: "done"})
	r := mustCollect(t, f.done())
	got := r.Interventions
	if got.Rejections != 2 || got.Retries() != 1 || got.Total() != 2 {
		t.Errorf("Interventions = %+v, %d retries, %d in all; want 2 rejections, 1 of them a retry, 2 in all", got, got.Retries(), got.Total())
	}
	if want := (Item{"retry", "p-T002", "The realm's rule wins."}); len(got.Items) != 2 || got.Items[1] != want {
		t.Errorf("Items = %+v; want the retry listed last as %+v", got.Items, want)
	}
	if _, err := Encode(r); err != nil {
		t.Errorf("the record with a retry does not validate: %v", err)
	}
	var b bytes.Buffer
	r.WriteText(&b)
	if !strings.Contains(b.String(), "interventions: 2 (2 rejections, 1 of them retries of a given-up task, 0 approvals with notes, 0 escalations)") {
		t.Errorf("the text does not tell the retry from the rejection:\n%s", b.String())
	}
	// The wait between the end of the run and the retry is not work.
	if r.Time.Active > Duration(3*60*1e9) {
		t.Errorf("active time = %v; the 28 minutes before the retry are not work", r.Time.Active)
	}
}
