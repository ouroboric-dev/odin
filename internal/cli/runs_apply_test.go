package cli

import (
	"strings"
	"testing"
	"time"
)

// serial: sets YGG_HOME.
func TestRunsRmApply(t *testing.T) {
	w := newRmWorld(t)
	project := rmProject(t, "slotbook")
	old := time.Now().Add(-48 * time.Hour)
	a := w.add(t, project, rmRun{id: rmA, ws: "es", updated: old})
	b := w.add(t, project, rmRun{id: rmB, ws: "es", updated: old})
	before := rmTree(t, project, w.cfg)

	t.Run("without --apply or --yes it exits 3, changes nothing and the hint names --apply", func(t *testing.T) {
		code, out, errOut := ygg(t, "run", "rm", rmA, "--no-containers", "--project", project)
		if code != ExitStopped {
			t.Fatalf("exit %d, want 3:\n%s%s", code, out, errOut)
		}
		wants(t, "the hint", out+errOut, "--apply")
		if strings.Contains(out+errOut, "--yes") {
			t.Errorf("the hint still names --yes:\n%s%s", out, errOut)
		}
		rmSame(t, "a clean with no flag", before, rmTree(t, project, w.cfg))
	})

	t.Run("--dry-run with --apply changes nothing", func(t *testing.T) {
		code, out, errOut := ygg(t, "run", "rm", rmA, "--dry-run", "--apply", "--no-containers", "--project", project)
		if code != ExitDone {
			t.Fatalf("exit %d:\n%s%s", code, out, errOut)
		}
		wants(t, "the plan", out, "dry run")
		rmSame(t, "--dry-run --apply", before, rmTree(t, project, w.cfg))
	})

	applyCode, applyOut, applyErr := ygg(t, "run", "rm", rmA, "--apply", "--no-containers", "--project", project)
	if applyCode != ExitDone {
		t.Fatalf("--apply exit %d:\n%s%s", applyCode, applyOut, applyErr)
	}
	yesCode, yesOut, yesErr := ygg(t, "run", "rm", rmB, "--yes", "--no-containers", "--project", project)
	if yesCode != ExitRefused {
		t.Fatalf("--yes exit %d, want 2:\n%s%s", yesCode, yesOut, yesErr)
	}
	wants(t, "the refusal", yesErr, "yes")
	helpCode, helpOut, helpErr := ygg(t, "run", "rm", "--help")
	if strings.Contains(helpOut+helpErr, "--yes") {
		t.Errorf("run rm --help lists --yes (exit %d):\n%s%s", helpCode, helpOut, helpErr)
	}
	if !gone(t, a) || w.held(t, a) {
		t.Errorf("run %s: folder gone %v, still in the index %v", rmA, gone(t, a), w.held(t, a))
	}
	if gone(t, b) || !w.held(t, b) {
		t.Errorf("--yes touched run %s: folder gone %v, in the index %v", rmB, gone(t, b), w.held(t, b))
	}
}
