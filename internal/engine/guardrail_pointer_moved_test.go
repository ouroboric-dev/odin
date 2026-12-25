package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/run"
)

const (
	guardIndex   = "version: 1\nguarded:\n  - path: INDEX.md\n    why: the index\n"
	guardedMove  = guardMerge + "  - { id: move, kind: pointer, repo: repos/app, checks: [unit], generated: [INDEX.md, NOTES.md] }\n"
	projectNotes = "NOTES.md"
)

// inProject writes path in the run's project, where a generated file waits for the move, and commits nothing.
func inProject(t *testing.T, r *run.Run, path, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(r.Project, path), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// stoppedMove stops at the move, whose guard shows INDEX.md. The generated files are written and not yet committed.
func stoppedMove(t *testing.T) *run.Run {
	t.Helper()
	r := startWith(t, setup{mode: "unattended", pack: packChecks, nodes: guardedMove, script: okScript})
	guardProject(t, r, guardIndex)
	inProject(t, r, "INDEX.md", "| shown |\n")
	inProject(t, r, projectNotes, "a note\n")
	stopsAt(t, r, "move")
	return r
}

func movedProject(t *testing.T, r *run.Run, index string) {
	t.Helper()
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() after the approval = %+v, %v; want done", out, err)
	}
	if got := git1(t, r.Project, "show", "HEAD:INDEX.md"); got != index {
		t.Errorf("the project holds INDEX.md %q; want %q", got, index)
	}
	if st := git1(t, r.Project, "status", "--porcelain", "--untracked-files=no"); st != "" {
		t.Errorf("the project's index or files differ from the commit after the move: %q", st)
	}
	if len(r.State.GuardWaived) != 0 || len(r.State.GuardShown) != 0 {
		t.Errorf("the approval outlives its move: %v, %v", r.State.GuardWaived, r.State.GuardShown)
	}
}

func TestAnApprovedMoveCoversOnlyTheGuardedChangeThatWasShown(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change       func(t *testing.T, r *run.Run)
		names, index string
	}{
		"the guarded file changed": {func(t *testing.T, r *run.Run) { inProject(t, r, "INDEX.md", "| other |\n") }, "INDEX.md", "| other |"},
		"the guarded file's mode changed": {func(t *testing.T, r *run.Run) {
			if err := os.Chmod(filepath.Join(r.Project, "INDEX.md"), 0o700); err != nil {
				t.Fatal(err)
			}
		}, "INDEX.md", "| shown |"},
		"the project guards another generated file": {func(t *testing.T, r *run.Run) {
			guardProject(t, r, guardIndex+"  - path: NOTES.md\n    why: the notes\n")
		}, "NOTES.md", "| shown |"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := stoppedMove(t)
			c.change(t, r)
			r = approvedAt(t, r, "move")
			before := git1(t, r.Project, "rev-parse", "HEAD")
			stopsAt(t, r, "move")
			if git1(t, r.Project, "rev-parse", "HEAD") != before {
				t.Error("the project moved although the change was not shown")
			}
			if b, err := os.ReadFile(filepath.Join(r.Dir, "gates", "move-2.md")); err != nil || !strings.Contains(string(b), c.names) {
				t.Errorf("the second stop = %s, %v; want it to name %s", b, err, c.names)
			}
			movedProject(t, approvedAt(t, r, "move"), c.index)
		})
	}
}

// What the guard does not name may change during the wait, and so may the project's head.
func TestAnApprovedMoveGoesOnWhenOnlyUnguardedThingsChanged(t *testing.T) {
	t.Parallel()
	r := stoppedMove(t)
	inProject(t, r, projectNotes, "another note\n")
	commitInLeaf(t, r.Project, "person.txt", "a person's\n")
	movedProject(t, approvedAt(t, r, "move"), "| shown |")
	if got := git1(t, r.Project, "show", "HEAD:"+projectNotes); got != "another note" {
		t.Errorf("NOTES.md = %q", got)
	}
}

// The checks of an approved move take minutes, and the generated files are read after them: the guard is asked again.
func TestAGuardedFileThatChangesDuringTheChecksOfAnApprovedMoveStops(t *testing.T) {
	t.Parallel()
	pack := strings.Replace(packChecks, "e2e: [test, -f, umbrella.yaml]", "e2e: [sh, -c, \"echo late > INDEX.md\"]", 1)
	nodes := strings.Replace(guardedMove, "checks: [unit], generated", "checks: [unit], acceptance: [e2e], generated", 1)
	r := startWith(t, setup{mode: "unattended", pack: pack, nodes: nodes, script: okScript})
	guardProject(t, r, guardIndex)
	inProject(t, r, "INDEX.md", "| shown |\n")
	inProject(t, r, projectNotes, "a note\n")
	stopsAt(t, r, "move")
	before := git1(t, r.Project, "rev-parse", "HEAD")
	r = approvedAt(t, r, "move")
	stopsAt(t, r, "move")
	if git1(t, r.Project, "rev-parse", "HEAD") != before {
		t.Error("the project moved with a file that was not shown")
	}
	movedProject(t, approvedAt(t, r, "move"), "late")
}
