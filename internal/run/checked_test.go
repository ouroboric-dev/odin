package run

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The change checks-run-once (CO-T01): a leaf's record keeps the passed checks of the last commit they ran on. A check
// run again keeps only its last result, a check that did not pass has none, and the first record of another commit
// drops the records of the commit before.
func TestALeafKeepsThePassedChecksOfItsLastCheckedCommit(t *testing.T) {
	t.Parallel()
	at := func(check, commit string, attempt int) CheckRecord {
		return CheckRecord{Check: check, Commit: commit, Main: "m1", Loop: "build", Attempt: attempt}
	}
	var l LeafRecord
	l.KeepPassed(at("unit", "c1", 1))
	l.KeepPassed(at("lint", "c1", 1))
	again := at("unit", "c1", 1)
	again.Main = "m2"
	l.KeepPassed(again)
	if want := []CheckRecord{at("lint", "c1", 1), again}; !reflect.DeepEqual(l.Checked, want) {
		t.Errorf("after unit ran again on c1: %+v; want only its last result, %+v", l.Checked, want)
	}
	l.DropPassed("lint")
	if want := []CheckRecord{again}; !reflect.DeepEqual(l.Checked, want) {
		t.Errorf("after lint did not pass: %+v; want %+v", l.Checked, want)
	}
	l.DropPassed("e2e")
	if want := []CheckRecord{again}; !reflect.DeepEqual(l.Checked, want) {
		t.Errorf("dropping a check with no record changed the records: %+v", l.Checked)
	}
	l.KeepPassed(at("lint", "c2", 2))
	if want := []CheckRecord{again, at("lint", "c2", 2)}; !reflect.DeepEqual(l.Checked, want) {
		t.Errorf("after the first record of c2: %+v; want the full record of c1 beside it, %+v", l.Checked, want)
	}
	l.DropPassed("lint")
	l.DropPassed("unit")
	if len(l.Checked) != 0 {
		t.Errorf("after the last record went: %+v; want none", l.Checked)
	}
}

// The change check-record-form (T001): a full record stays with its commit when the leaf moves on, a scoped one goes.
func TestCheckedFullRecordSurvivesNextCommit(t *testing.T) {
	t.Parallel()
	rec := func(check, commit, form string) CheckRecord {
		return CheckRecord{Check: check, Commit: commit, Form: form, Loop: "build", Attempt: 1}
	}
	var old CheckRecord
	if err := json.Unmarshal([]byte(`{"check":"unit","commit":"a","main":"m","realm_sha256":"","loop":"build","attempt":1,"ended":"0001-01-01T00:00:00Z"}`), &old); err != nil {
		t.Fatal(err)
	}
	if !old.Full() || !rec("x", "a", FormFull).Full() || rec("x", "a", FormScoped).Full() {
		t.Errorf("Full: old %v, full, scoped must read true, true, false", old.Full())
	}

	var l LeafRecord
	l.KeepPassed(rec("unit", "A", FormFull))
	l.KeepPassed(rec("lint", "A", FormScoped))
	l.KeepPassed(rec("unit", "B", FormFull))
	if want := []CheckRecord{rec("unit", "A", FormFull), rec("unit", "B", FormFull)}; !reflect.DeepEqual(l.Checked, want) {
		t.Errorf("after B: %+v; want A's full record beside B's, %+v", l.Checked, want)
	}

	second := rec("unit", "B", FormScoped)
	l.KeepPassed(second)
	if want := []CheckRecord{rec("unit", "A", FormFull), second}; !reflect.DeepEqual(l.Checked, want) {
		t.Errorf("after a second record on B: %+v; want it to replace the first, %+v", l.Checked, want)
	}

	l.KeepPassed(rec("unit", "B", FormFull))
	l.KeepPassed(rec("lint", "A", FormScoped))
	l.DropPassedOn("unit", "B")
	if want := []CheckRecord{rec("unit", "A", FormFull), rec("lint", "A", FormScoped)}; !reflect.DeepEqual(l.Checked, want) {
		t.Errorf("after DropPassedOn(unit, B): %+v; want A's full unit record and the lint record, %+v", l.Checked, want)
	}
	l.DropPassedOn("lint", "B")
	l.DropPassedOn("unit", "B")
	if want := []CheckRecord{rec("unit", "A", FormFull)}; !reflect.DeepEqual(l.Checked, want) {
		t.Errorf("after dropping lint's scoped record: %+v; want %+v", l.Checked, want)
	}
	l.DropPassedOn("unit", "A")
	if l.Checked != nil {
		t.Errorf("after the last record went: %+v; want nil", l.Checked)
	}
}

// A run saved before the change has no record of a passed check, and no landed commit: its leaf records load as they
// were, with none. A leaf record with both round-trips.
func TestARunSavedBeforeCheckRecordsLoadsWithNone(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := &State{ID: "20261210-010203-a1b2c3", Status: StatusStopped, Outputs: map[string]OutputRef{},
		Leaves: map[string]LeafRecord{"repos/app": {Branch: "ygg/20261210-010203-a1b2c3", Base: "b0", Checkpoint: "c1", Realm: "helheim-go", RealmVersion: "1.0.0"}}}
	if err := s.Save(dir); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"checkpoint": "c1"`) || strings.Contains(string(b), `"checked"`) || strings.Contains(string(b), `"landed"`) {
		t.Fatalf("a leaf record with no record of a check is not written as before the change:\n%s", b)
	}
	got, err := LoadState(dir)
	if err != nil {
		t.Fatalf("LoadState() = %v", err)
	}
	if l := got.Leaves["repos/app"]; l.Checked != nil || l.Landed != "" || l.Checkpoint != "c1" {
		t.Errorf("the leaf record = %+v; want no record and no landed commit", l)
	}

	rec := got.Leaves["repos/app"]
	rec.Checked = []CheckRecord{{Check: "unit", Commit: "c1", Main: "b0", RealmSHA256: "r1", DesignSHA256: "d1", Contract: "a1",
		Loop: "build", Attempt: 2, Ended: time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)}}
	rec.Landed = "c1"
	got.Leaves["repos/app"] = rec
	if err := got.Save(dir); err != nil {
		t.Fatal(err)
	}
	again, err := LoadState(dir)
	if err != nil {
		t.Fatalf("LoadState() = %v", err)
	}
	if !reflect.DeepEqual(again.Leaves["repos/app"], rec) {
		t.Errorf("the round trip changed the leaf record:\n%+v\n%+v", rec, again.Leaves["repos/app"])
	}
}
