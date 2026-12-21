package metrics

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
)

func checkEvent(node string, attempt int, result, form string) gungnir.Event {
	return gungnir.Event{Name: gungnir.EventCheckResult, Node: node, Attempt: attempt, Result: result, Note: "form: " + form}
}

func TestScopedRefusedCount(t *testing.T) {
	const okRes, badRes = "unit: exit 0", "unit: exit status 1"
	const a, b = "a-t1-implement", "a-t2-implement"
	tests := []struct {
		name   string
		events []gungnir.Event
		want   int
	}{
		{"no scoped line", []gungnir.Event{checkEvent(a, 1, okRes, "full"), checkEvent(a, 2, badRes, "full")}, 0},
		{"a scoped pass then a full failure", []gungnir.Event{checkEvent(a, 1, okRes, "scoped"), checkEvent(a, 1, badRes, "full")}, 1},
		{"a scoped pass then a full timeout", []gungnir.Event{checkEvent(a, 1, okRes, "scoped"), checkEvent(a, 1, "unit: timed out", "full")}, 1},
		{"a scoped pass confirmed by a full pass", []gungnir.Event{checkEvent(a, 1, okRes, "scoped"), checkEvent(a, 1, okRes, "full")}, 0},
		{"a full failure before the scoped pass", []gungnir.Event{checkEvent(a, 1, badRes, "full"), checkEvent(a, 1, okRes, "scoped")}, 0},
		{"a skipped full rung is no refusal", []gungnir.Event{checkEvent(a, 1, okRes, "scoped"), checkEvent(a, 1, "unit: skipped", "full")}, 0},
		{"a scoped failure is no pass", []gungnir.Event{checkEvent(a, 1, badRes, "scoped"), checkEvent(a, 1, badRes, "full")}, 0},
		{"a full failure of another leaf", []gungnir.Event{checkEvent(a, 1, okRes, "scoped"), checkEvent(b, 1, badRes, "full")}, 0},
		{"two refusals count the pass once", []gungnir.Event{checkEvent(a, 1, okRes, "scoped"), checkEvent(a, 1, badRes, "full"), checkEvent(a, 1, badRes, "full")}, 1},
		{"two attempts refused in one leaf", []gungnir.Event{
			checkEvent(a, 1, okRes, "scoped"), checkEvent(a, 1, badRes, "full"),
			checkEvent(a, 2, okRes, "scoped"), checkEvent("a-t3-implement", 1, badRes, "full")}, 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t).features(feature("a-T1", "repos/api", schema.TaskDone, ""), feature("a-T2", "repos/web", schema.TaskDone, ""),
				feature("a-T3", "repos/api", schema.TaskDone, ""))
			f.log(0, gungnir.Event{Name: gungnir.EventRunStarted})
			for i, e := range tc.events {
				f.log(float64(i+1), e)
			}
			r := mustCollect(t, f.done())
			if r.ScopedRefused != tc.want {
				t.Errorf("ScopedRefused = %d, want %d", r.ScopedRefused, tc.want)
			}
			var out bytes.Buffer
			r.WriteText(&out)
			if want := "scoped:"; !strings.Contains(out.String(), want) ||
				!strings.Contains(out.String(), " scoped passes were refused by a later full run of the same leaf") {
				t.Errorf("text has no scoped line:\n%s", out.String())
			}
		})
	}
}

func TestScopedRefusedIsPrintedAndNeverEncoded(t *testing.T) {
	r := &Run{ScopedRefused: 3, Roles: map[string]Setting{}}
	var out bytes.Buffer
	r.WriteText(&out)
	if !strings.Contains(out.String(), "3 scoped passes were refused by a later full run of the same leaf") {
		t.Errorf("text = %s", out.String())
	}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "scoped") {
		t.Errorf("the record holds the count: %s", data)
	}
}
