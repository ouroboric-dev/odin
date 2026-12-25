package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/run"
)

// A land merges main into the run's branch before it asks the guard, so when main moved the stop stands at a commit of
// the land's own. These tests answer such a stop as a person does: in another process, after the run was opened again.

// longList is a file of twenty lines, so that two changes of it, at its ends, merge.
var longList = strings.Repeat("a line\n", 20)

// movedRun stops at the merge's guard, after a commit of a person's on main. The agent writes out.txt, which the leaf
// guards, and the first line of long.txt.
func movedRun(t *testing.T, list string) *run.Run {
	t.Helper()
	script := strings.Replace(okScript, "actions: [ ", "actions: [ { write: { path: long.txt, content: \""+strings.ReplaceAll("agent\n"+longList, "\n", "\\n")+"\" } }, ", 1)
	r := startWith(t, setup{mode: "unattended", pack: packChecks, nodes: guardMerge, script: script,
		leafFiles: map[string]string{"guardrails.yaml": list, "long.txt": longList}})
	onMain(t, r, "person.txt", "a person's\n")
	stopsAtMerge(t, r)
	return r
}

func stopsAtMerge(t *testing.T, r *run.Run) {
	t.Helper()
	stopsAt(t, r, "merge")
}

func stopsAt(t *testing.T, r *run.Run, node string) {
	t.Helper()
	out, err := Advance(bg, r)
	if err != nil || out.Status != run.StatusStopped || out.Gate != node || r.State.PendingGate != gungnir.GateGuardrailChange {
		t.Fatalf("Advance() = %+v, %v (pending %s); want %s stopped at guardrail-change", out, err, r.State.PendingGate, node)
	}
}

// onMain commits path on the leaf's main, and leaves the leaf on the branch it was on.
func onMain(t *testing.T, r *run.Run, path, text string) {
	t.Helper()
	l, err := r.Leaf("repos/app")
	if err != nil {
		t.Fatal(err)
	}
	branch := git1(t, l.Dir(), "branch", "--show-current")
	git1(t, l.Dir(), "switch", "-q", "main")
	commitInLeaf(t, l.Dir(), path, text)
	git1(t, l.Dir(), "switch", "-q", branch)
}

func commitInLeaf(t *testing.T, dir, path, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, path), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	git1(t, dir, "add", path)
	git1(t, dir, "commit", "-q", "-m", "a person's "+path)
}

func openMoved(t *testing.T, r *run.Run) (*run.Run, error) {
	t.Helper()
	id, project := r.State.ID, r.Project
	r.Close()
	again, err := run.Open(bg, project, id, "")
	if err == nil {
		t.Cleanup(func() { again.Close() })
	}
	return again, err
}

func approvedAgain(t *testing.T, r *run.Run) *run.Run {
	t.Helper()
	return approvedAt(t, r, "merge")
}

func approvedAt(t *testing.T, r *run.Run, node string) *run.Run {
	t.Helper()
	r, err := openMoved(t, r)
	if err != nil {
		t.Fatalf("the stop cannot be answered: %v", err)
	}
	if err := Approve(bg, r, node, Note(r, node, "it is meant")); err != nil {
		t.Fatal(err)
	}
	return r
}

func landed(t *testing.T, r *run.Run, paths ...string) {
	t.Helper()
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() after the approval = %+v, %v; want done", out, err)
	}
	for _, p := range paths {
		if _, err := git.Run(bg, r.RepoDir("repos/app"), "cat-file", "-e", "main:"+p); err != nil {
			t.Errorf("main lacks %s", p)
		}
	}
	if len(r.State.GuardWaived) != 0 || len(r.State.GuardShown) != 0 {
		t.Errorf("the approval outlives its land: %v, %v", r.State.GuardWaived, r.State.GuardShown)
	}
}

func TestAGuardStopIsApprovedWhenMainMovedBeforeTheLand(t *testing.T) {
	t.Parallel()
	r := approvedAgain(t, movedRun(t, guardOutTxt))
	landed(t, r, "out.txt", "person.txt")
	if !strings.Contains(ledgerText(t, r), "unit: exit 0") {
		t.Error("the merged commit landed with no check on it")
	}
}

func TestALeafThatChangedDuringAGuardStopIsStillRefused(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(t *testing.T, dir string){
		"a commit": func(t *testing.T, dir string) { commitInLeaf(t, dir, "more.txt", "more\n") },
		"a file": func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, "more.txt"), []byte("more\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"the merge taken back": func(t *testing.T, dir string) { git1(t, dir, "reset", "-q", "--hard", "HEAD^1") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := movedRun(t, guardOutTxt)
			change(t, r.RepoDir("repos/app"))
			if _, err := openMoved(t, r); err == nil || !strings.Contains(err.Error(), "changed while the run waited") {
				t.Errorf("Open() = %v; want the leaf refused as changed", err)
			}
		})
	}
}

// Main moves again while the person reads. The guarded change is the one they saw, so it lands, on the new main.
func TestMainMayMoveAgainDuringAGuardStop(t *testing.T) {
	t.Parallel()
	r := movedRun(t, guardOutTxt)
	if b, err := os.ReadFile(filepath.Join(r.Dir, "gates", "merge-1.md")); err != nil || !strings.Contains(string(b), "Main may move while you read") {
		t.Errorf("gate file = %s, %v; want what a move of main does", b, err)
	}
	onMain(t, r, "later.txt", "later\n")
	landed(t, approvedAgain(t, r), "out.txt", "person.txt", "later.txt")
}

// What main brings in may change what the approval would let through: then the person is asked again.
func TestAnApprovalCoversOnlyTheGuardedChangeThatWasShown(t *testing.T) {
	t.Parallel()
	const guardLong = "version: 1\nguarded:\n  - path: long.txt\n    why: the long one\n"
	for name, c := range map[string]struct{ list, path, text, names string }{
		"main guards another path that the branch changed": {guardOutTxt, "guardrails.yaml", guardOutTxt + "  - path: long.txt\n    why: the long one\n", "long.txt"},
		"main changed the guarded file too":                {guardLong, "long.txt", longList + "a person\n", "long.txt"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := movedRun(t, c.list)
			onMain(t, r, c.path, c.text)
			r = approvedAgain(t, r)
			before := git1(t, r.RepoDir("repos/app"), "rev-parse", "main")
			stopsAtMerge(t, r)
			if b, err := os.ReadFile(filepath.Join(r.Dir, "gates", "merge-2.md")); err != nil || !strings.Contains(string(b), c.names) {
				t.Errorf("the second stop = %s, %v; want it to name %s", b, err, c.names)
			}
			if git1(t, r.RepoDir("repos/app"), "rev-parse", "main") != before {
				t.Error("main moved although the change was not shown")
			}
			landed(t, approvedAgain(t, r), "out.txt")
		})
	}
}

// A run that an older ygg stopped has no record of what it showed: the person is shown it once more.
func TestAnApprovalWithNoRecordOfWhatWasShownStopsOnceMore(t *testing.T) {
	t.Parallel()
	r := startWith(t, setup{mode: "unattended", pack: packChecks, nodes: guardMerge, script: okScript, leafFiles: map[string]string{"guardrails.yaml": guardOutTxt}})
	stopsAtMerge(t, r)
	r.State.GuardShown = nil
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	r = approvedAgain(t, r)
	stopsAtMerge(t, r)
	if got := gateText(t, r, "merge-2.md"); !strings.Contains(got, "an older ygg") {
		t.Errorf("the second stop = %s; want it to say why it is there", got)
	}
	landed(t, approvedAgain(t, r), "out.txt")
}
