package run

import (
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
	if want := []CheckRecord{at("lint", "c2", 2)}; !reflect.DeepEqual(l.Checked, want) {
		t.Errorf("after the first record of c2: %+v; want only it, %+v", l.Checked, want)
	}
	l.DropPassed("lint")
	if len(l.Checked) != 0 {
		t.Errorf("after the last record went: %+v; want none", l.Checked)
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
