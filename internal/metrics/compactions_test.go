package metrics

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
)

// withCompactions is a session that the harness compacted n times.
func withCompactions(e gungnir.Event, n int64) gungnir.Event {
	e.Compactions = n
	return e
}

func TestCompactionsAreSummedForARunItsRolesItsTasksAndItsLeaves(t *testing.T) {
	f := newFake(t).features(feature("gallery-T1", "repos/api", schema.TaskDone, ""))
	f.log(0, gungnir.Event{Name: gungnir.EventRunStarted})
	f.log(1, withCompactions(session("gallery-t1-implement", "implementer", "opencode", "local/qwen", 100, 10, 30, 0, false), 3))
	f.log(2, withCompactions(session("gallery-t1-implement", "implementer", "opencode", "local/qwen", 100, 10, 20, 0, false), 2))
	f.log(3, session("gallery-t1-implement-spec", "reviewer", "opencode", "local/qwen", 5, 5, 4, 0, false))
	// The run's own total repeats the sessions and is not counted again.
	f.log(4, gungnir.Event{Name: gungnir.EventRunFinished, Result: "done"}.WithUsage(gungnir.Usage{InTok: 205, OutTok: 25, Turns: 54, Compactions: 5}))
	r := mustCollect(t, f.done())
	if r.Usage.Compactions != 5 || r.Usage.Turns != 54 {
		t.Errorf("usage = %+v, want 5 compactions and 54 turns", r.Usage)
	}
	if got := r.ByRole["implementer opencode local/qwen"].Compactions; got != 5 {
		t.Errorf("by role implementer = %d compactions, want 5", got)
	}
	if got := r.ByRole["reviewer opencode local/qwen"].Compactions; got != 0 {
		t.Errorf("by role reviewer = %d compactions, want 0", got)
	}
	if got := r.Tasks[0].Usage.Compactions; got != 5 {
		t.Errorf("task = %d compactions, want 5", got)
	}
	if got := r.Leaves["repos/api"].Usage.Compactions; got != 5 {
		t.Errorf("leaf = %d compactions, want 5", got)
	}
}

func TestACompactionsKeyIsInTheJSONOnlyWhenThereWasOne(t *testing.T) {
	with, _ := json.Marshal(Usage{Turns: 3, Compactions: 2})
	if !strings.Contains(string(with), `"compactions":2`) {
		t.Errorf("JSON = %s, want compactions 2", with)
	}
	without, _ := json.Marshal(Usage{Turns: 3})
	if strings.Contains(string(without), "compactions") {
		t.Errorf("JSON = %s, want no compactions key: an old record is the same document", without)
	}
	f := newFake(t)
	f.log(0, gungnir.Event{Name: gungnir.EventRunStarted})
	f.log(1, session("implement", "implementer", "claude-code", "sonnet", 10, 1, 1, 0.01, true))
	r := mustCollect(t, f.done()) // a ledger from before the field
	if r.Usage.Compactions != 0 {
		t.Errorf("an old ledger has %d compactions, want 0", r.Usage.Compactions)
	}
	doc, _ := json.Marshal(r)
	if strings.Contains(string(doc), "compactions") {
		t.Errorf("an old ledger's record names compactions: %s", doc)
	}
}

func TestTheRecordKeepsTheCompactionsAndStillValidates(t *testing.T) {
	f := newFake(t)
	f.log(0, gungnir.Event{Name: gungnir.EventRunStarted})
	f.log(1, withCompactions(session("implement", "implementer", "opencode", "local/qwen", 10, 1, 4, 0, false), 3))
	r := mustCollect(t, f.done())
	doc, err := Encode(r)
	if err != nil {
		t.Fatalf("Encode() = %v", err)
	}
	if !strings.Contains(string(doc), `"compactions": 3`) {
		t.Errorf("the record lacks compactions 3:\n%s", doc)
	}
}

func TestTheTextReportShowsCompactionsBesideTurnsOnlyWhenThereWereSome(t *testing.T) {
	r := sample()
	var b bytes.Buffer
	r.WriteText(&b)
	if strings.Contains(b.String(), "compaction") {
		t.Errorf("a run with none mentions compactions:\n%s", b.String())
	}
	r.Usage.Compactions = 7
	r.Tasks[0].Usage.Compactions = 2
	b.Reset()
	r.WriteText(&b)
	for _, want := range []string{"410 turns; 7 compactions; 90 sessions", "12 turns, 2 compactions, 0 sessions"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("the report lacks %q:\n%s", want, b.String())
		}
	}
}

func TestCompareHasACompactionsRowThatLowerIsBetterAndOmitsItWhenBothAreZero(t *testing.T) {
	names := func(c *Comparison) map[string]Row {
		rows := map[string]Row{}
		for _, r := range c.Rows {
			rows[r.Name] = r
		}
		return rows
	}
	if _, ok := names(Compare(sample(), variant()))["compactions"]; ok {
		t.Error("both runs have none, yet the compare has a compactions row")
	}
	a, b := sample(), variant()
	a.Usage.Compactions, b.Usage.Compactions = 4, 1
	c := Compare(a, b)
	row, ok := names(c)["compactions"]
	if !ok || !row.Valid || row.A != 4 || row.B != 1 || row.D != -3 || row.Better != Lower || row.Dec != 0 {
		t.Errorf("compactions row = %+v (present %v)", row, ok)
	}
	if !contains(c.Verdict().Improved, "compactions") {
		t.Errorf("Improved = %v, want compactions in it", c.Verdict().Improved)
	}
	a.Usage.Compactions, b.Usage.Compactions = 0, 2
	if row, ok := names(Compare(a, b))["compactions"]; !ok || row.D != 2 {
		t.Errorf("one side zero: row = %+v (present %v)", row, ok)
	}
}
