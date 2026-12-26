package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/run"
)

// The change checks-run-once (CO-T02): a land whose node says recheck: changed runs no check on the commit its loop
// checked, when the records of the loop's passed checks cover every check of its list, with the same main, realm pin,
// design input and consumed contract, less than 24 hours ago. Any doubt runs every check.

// keptNodes is twoChecksTwoReviewers, then, with gate, a merge approval point land-gate, then the merge node land with
// the loop's checks and the recheck given ("" for none).
func keptNodes(recheck string, gate bool) string {
	nodes := twoChecksTwoReviewers
	if gate {
		nodes += "  - { id: land-gate, kind: gate, gate: merge }\n"
	}
	land := "  - { id: land, kind: merge, repo: repos/app, checks: [lint, unit]"
	if recheck != "" {
		land += ", recheck: " + recheck
	}
	return nodes + land + " }\n"
}

// passedOnce is a loop whose first attempt passes lint and unit, and whose reviewers find nothing.
var passedOnce = "steps:\n  build:\n" +
	"    - actions: [ " + write("build.txt", "tidy done") + " ]\n      result: { status: ok, output: '{\"summary\": \"done\"}' }\n" +
	"  build-spec:\n    - result: { status: ok, report: [] }\n  build-quality:\n    - result: { status: ok, report: [] }\n"

// passedTwice is a loop whose first attempt fails unit, and whose second passes both checks.
var passedTwice = "steps:\n  build:\n" +
	"    - actions: [ " + write("build.txt", "tidy todo") + " ]\n      result: { status: ok, output: '{\"summary\": \"done\"}' }\n" +
	"    - actions: [ " + write("build.txt", "tidy done") + " ]\n      result: { status: ok, output: '{\"summary\": \"done\"}' }\n" +
	"  build-spec:\n    - result: { status: ok, report: [] }\n  build-quality:\n    - result: { status: ok, report: [] }\n"

// landChecks are the results of the check_result lines of the node land.
func landChecks(t *testing.T, r *run.Run) []string {
	t.Helper()
	var got []string
	for _, e := range eventsNamed(t, r, gungnir.EventCheckResult) {
		if e.Node == "land" {
			got = append(got, e.Result)
		}
	}
	return got
}

// landFinished is the node_finished line of the node land.
func landFinished(t *testing.T, r *run.Run) gungnir.Event {
	t.Helper()
	for _, e := range eventsNamed(t, r, gungnir.EventNodeFinished) {
		if e.Node == "land" {
			return e
		}
	}
	t.Fatalf("the ledger has no node_finished line of land:\n%s", ledgerText(t, r))
	return gungnir.Event{}
}

var allRan = []string{"lint: exit 0", "unit: exit 0"}

// wantAllRan checks that land ran both checks, landed main at the commit it checked, and says nothing of kept checks.
func wantAllRan(t *testing.T, r *run.Run) {
	t.Helper()
	if got := landChecks(t, r); !slices.Equal(got, allRan) {
		t.Errorf("land ran the checks %q; want %q", got, allRan)
	}
	main := leafMain(t, r)
	if landed := r.State.Leaves["repos/app"].Landed; landed != main {
		t.Errorf("Landed = %.12s; want main %.12s", landed, main)
	}
	if e := landFinished(t, r); e.Note != "" || e.Commit != main || strings.Contains(r.State.Summaries["land"], "checks passed in the loop") {
		t.Errorf("land's node_finished line %+v, summary %q; want the commit %.12s, and no word of kept checks", e, r.State.Summaries["land"], main)
	}
}

func leafMain(t *testing.T, r *run.Run) string {
	t.Helper()
	l, err := r.Leaf("repos/app")
	if err != nil {
		t.Fatal(err)
	}
	main, err := l.Rev(bg, "main")
	if err != nil {
		t.Fatal(err)
	}
	return main
}

// stoppedAtLand runs the loop of script to the approval point before land.
func stoppedAtLand(t *testing.T, script string) *run.Run {
	t.Helper()
	r := startWith(t, setup{mode: "key-points", gates: "gates:\n  merge: stop\n", pack: lintAndUnit, nodes: keptNodes("changed", true), script: script})
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusStopped || out.Gate != "land-gate" {
		t.Fatalf("Advance() = %+v, %v; want a stop at land-gate", out, err)
	}
	if got := checkedNames(r, "repos/app"); !slices.Equal(got, []string{"lint", "unit"}) {
		t.Fatalf("the leaf has records of %q; want lint and unit", got)
	}
	return r
}

// approvedLand approves land-gate and runs the run to its end.
func approvedLand(t *testing.T, r *run.Run) {
	t.Helper()
	if err := Approve(bg, r, "land-gate", Note(r, "land-gate", "")); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want done\n%s", out, err, ledgerText(t, r))
	}
}

// The named test: a task whose land is a fast-forward runs no leaf check. main is at the loop's commit, Landed names
// it, and the node_finished line says on what the checks stood.
func TestATaskWhoseLandIsAFastForwardRunsNoLeafCheck(t *testing.T) {
	t.Parallel()
	r := startWith(t, setup{mode: "key-points", pack: lintAndUnit, nodes: keptNodes("changed", false), script: passedOnce})
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
	}
	if got := landChecks(t, r); len(got) != 0 {
		t.Errorf("land ran the checks %q; want none", got)
	}
	checked := r.State.Loops["build"].Commits[1]
	if main := leafMain(t, r); main != checked || checked == "" {
		t.Errorf("main = %.12s; want the loop's commit %.12s", main, checked)
	}
	if landed := r.State.Leaves["repos/app"].Landed; landed != checked {
		t.Errorf("Landed = %.12s; want %.12s", landed, checked)
	}
	e := landFinished(t, r)
	for _, want := range []string{"not run again", checked, "loop build", "attempt 1"} {
		if !strings.Contains(e.Note, want) {
			t.Errorf("land's node_finished note %q lacks %q", e.Note, want)
		}
	}
	if e.Commit != checked {
		t.Errorf("land's node_finished line names the commit %.12s; want %.12s", e.Commit, checked)
	}
	if got := r.State.Summaries["land"]; !strings.Contains(got, "checks passed in the loop") {
		t.Errorf("land's summary %q does not say the checks passed in the loop", got)
	}
}

// The named test: a task whose main moved runs them all. A person's commit on main makes the gate's merge a new
// commit, which no check has judged.
func TestATaskWhoseMainMovedRunsThemAll(t *testing.T) {
	t.Parallel()
	r := stoppedAtLand(t, passedOnce)
	l, err := r.Leaf("repos/app")
	if err != nil {
		t.Fatal(err)
	}
	base := leafMain(t, r)
	person, err := l.Git(bg, "commit-tree", base+"^{tree}", "-p", base, "-m", "a person's commit on main")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Git(bg, "update-ref", "refs/heads/main", person); err != nil {
		t.Fatal(err)
	}
	approvedLand(t, r)
	wantAllRan(t, r)
}

// Each condition broken alone runs every check.
func TestLandRunsEveryCheckWhenOneConditionIsBroken(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		script string
		break_ func(t *testing.T, r *run.Run)
	}{
		{"a commit added to the branch during a gate", passedOnce, func(t *testing.T, r *run.Run) {
			l, err := r.Leaf("repos/app")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(l.Dir(), "late.txt"), []byte("a person's commit on the branch\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, _, err := l.Checkpoint(bg, "a person's commit on the branch"); err != nil {
				t.Fatal(err)
			}
		}},
		// main moves to the commit of the loop's first attempt, which the branch holds: the merge makes no commit, and
		// main is not the one the checks compared with.
		{"a different main", passedTwice, func(t *testing.T, r *run.Run) {
			first := r.State.Loops["build"].Commits[1]
			l, err := r.Leaf("repos/app")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := l.Git(bg, "update-ref", "refs/heads/main", first); err != nil {
				t.Fatal(err)
			}
		}},
		{"a different realm pin", passedOnce, func(t *testing.T, r *run.Run) {
			editRecord(r, func(c *run.CheckRecord) { c.RealmSHA256 = strings.Repeat("0", 64) })
		}},
		{"a different design hash", passedOnce, func(t *testing.T, r *run.Run) {
			editRecord(r, func(c *run.CheckRecord) { c.DesignSHA256 = strings.Repeat("0", 64) })
		}},
		{"a different hash of the leaf's own design", passedOnce, func(t *testing.T, r *run.Run) {
			rec := r.State.Leaves["repos/app"]
			rec.DesignSHA256 = strings.Repeat("0", 64)
			r.State.Leaves["repos/app"] = rec
		}},
		{"a different consumed contract", passedOnce, func(t *testing.T, r *run.Run) {
			editRecord(r, func(c *run.CheckRecord) { c.Contract = strings.Repeat("a", 40) })
		}},
		// A record of a binding contract, or of other operations than the land would give the check (CS-T04).
		{"a different binding", passedOnce, func(t *testing.T, r *run.Run) {
			editRecord(r, func(c *run.CheckRecord) { c.Bound = strings.Repeat("0", 64) + " healthCheck" })
		}},
		{"a record past the bound", passedOnce, func(t *testing.T, r *run.Run) {
			editRecord(r, func(c *run.CheckRecord) { c.Ended = time.Now().Add(-25 * time.Hour) })
		}},
		{"no record, as in a run saved before the change", passedOnce, func(t *testing.T, r *run.Run) {
			rec := r.State.Leaves["repos/app"]
			rec.Checked = nil
			r.State.Leaves["repos/app"] = rec
		}},
		{"a check without a record", passedOnce, func(t *testing.T, r *run.Run) {
			rec := r.State.Leaves["repos/app"]
			rec.DropPassed("unit")
			r.State.Leaves["repos/app"] = rec
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := stoppedAtLand(t, tc.script)
			tc.break_(t, r)
			approvedLand(t, r)
			wantAllRan(t, r)
		})
	}
}

// editRecord changes the last record of the leaf repos/app.
func editRecord(r *run.Run, edit func(*run.CheckRecord)) {
	rec := r.State.Leaves["repos/app"]
	rec.Checked = slices.Clone(rec.Checked)
	edit(&rec.Checked[len(rec.Checked)-1])
	r.State.Leaves["repos/app"] = rec
}

// A check that failed, and that a person approved at the escalation, has no record: land runs every check, and here
// unit fails again.
func TestLandRunsEveryCheckAfterAFailedCheckWasApprovedAtTheEscalation(t *testing.T) {
	t.Parallel()
	script := "steps:\n  build:\n"
	for range 3 {
		script += "    - actions: [ " + write("build.txt", "tidy todo") + " ]\n      result: { status: ok, output: '{\"summary\": \"done\"}' }\n"
	}
	r := startWith(t, setup{mode: "key-points", pack: lintAndUnit, nodes: keptNodes("changed", false), script: script})
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusStopped || out.Gate != "build" {
		t.Fatalf("Advance() = %+v, %v; want a stop at the loop's escalation", out, err)
	}
	if got := checkedNames(r, "repos/app"); !slices.Equal(got, []string{"lint"}) {
		t.Fatalf("the leaf has records of %q; want lint alone", got)
	}
	if err := Approve(bg, r, "build", Note(r, "build", "unit can wait")); err != nil {
		t.Fatal(err)
	}
	out, err := Advance(bg, r)
	if err != nil || out.Status != run.StatusFailed {
		t.Fatalf("Advance() = %+v, %v; want land to fail on unit", out, err)
	}
	if got, want := landChecks(t, r), []string{"lint: exit 0", "unit: exit status 1"}; !slices.Equal(got, want) {
		t.Errorf("land ran the checks %q; want %q", got, want)
	}
}

// A node with recheck: always, or without the field, runs every check, even when every record matches.
func TestALandThatRechecksAlwaysRunsEveryCheck(t *testing.T) {
	t.Parallel()
	for _, recheck := range []string{"always", ""} {
		t.Run("recheck "+recheck, func(t *testing.T) {
			t.Parallel()
			r := startWith(t, setup{mode: "key-points", pack: lintAndUnit, nodes: keptNodes(recheck, false), script: passedOnce})
			if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
				t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
			}
			wantAllRan(t, r)
			if main := leafMain(t, r); main != r.State.Loops["build"].Commits[1] {
				t.Errorf("main = %.12s; want the loop's commit, a fast-forward", main)
			}
		})
	}
}

// A land keeps only full records: a check whose only record is scoped, or whose full record is of an older commit,
// runs with the others.
func TestLandRunsChecksWhenOnlyRecordIsScoped(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		edit func(*run.CheckRecord)
	}{
		{"a scoped record", func(c *run.CheckRecord) { c.Form = run.FormScoped }},
		{"a full record of an older commit", func(c *run.CheckRecord) { c.Form = run.FormFull; c.Commit = strings.Repeat("b", 40) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := stoppedAtLand(t, passedOnce)
			editRecord(r, tc.edit)
			approvedLand(t, r)
			wantAllRan(t, r)
		})
	}
}

// A record with no form is full, and is kept.
func TestLandKeepsARecordWithNoForm(t *testing.T) {
	t.Parallel()
	r := stoppedAtLand(t, passedOnce)
	editRecord(r, func(c *run.CheckRecord) { c.Form = "" })
	approvedLand(t, r)
	if got := landChecks(t, r); len(got) != 0 {
		t.Errorf("land ran the checks %q; want none", got)
	}
}
