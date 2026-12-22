package cli

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

var dateRE = regexp.MustCompile(`\d{4}-\d{2}-\d{2}`)

const yesNote = "ygg: --yes is now --apply; --yes goes in the next release"

// serial: sets YGG_HOME.
func TestRunsRmApplyMatchesYes(t *testing.T) {
	w := newRmWorld(t)
	project := rmProject(t, "slotbook")
	old := time.Now().Add(-48 * time.Hour)
	a := w.add(t, project, rmRun{id: rmA, ws: "es", updated: old})
	b := w.add(t, project, rmRun{id: rmB, ws: "es", updated: old})
	before := rmTree(t, project, w.cfg)

	t.Run("without --apply or --yes it exits 3, changes nothing and the hint names --apply", func(t *testing.T) {
		code, out, errOut := ygg(t, "runs", "rm", rmA, "--no-containers", "--project", project)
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
		code, out, errOut := ygg(t, "runs", "rm", rmA, "--dry-run", "--apply", "--no-containers", "--project", project)
		if code != ExitDone {
			t.Fatalf("exit %d:\n%s%s", code, out, errOut)
		}
		wants(t, "the plan", out, "dry run")
		rmSame(t, "--dry-run --apply", before, rmTree(t, project, w.cfg))
	})

	yesCode, yesOut, yesErr := ygg(t, "runs", "rm", rmB, "--yes", "--no-containers", "--project", project)
	applyCode, applyOut, applyErr := ygg(t, "runs", "rm", rmA, "--apply", "--no-containers", "--project", project)

	if applyCode != ExitDone || yesCode != ExitDone {
		t.Fatalf("exits: --apply %d, --yes %d:\n%s%s\n%s%s", applyCode, yesCode, applyOut, applyErr, yesOut, yesErr)
	}
	norm := func(s, id string) string { return dateRE.ReplaceAllString(strings.ReplaceAll(s, id, "ID"), "DATE") }
	if got, want := norm(applyOut, rmA), norm(yesOut, rmB); got != want {
		t.Errorf("standard output differs:\n--apply: %q\n--yes:   %q", got, want)
	}
	if strings.Contains(applyErr, "--yes") {
		t.Errorf("--apply prints a --yes note: %q", applyErr)
	}
	if strings.Count(yesErr, yesNote) != 1 {
		t.Errorf("--yes standard error %q, want the note once", yesErr)
	}
	for _, r := range []struct {
		dir string
		id  string
	}{{a, rmA}, {b, rmB}} {
		if !gone(t, r.dir) || w.held(t, r.dir) {
			t.Errorf("run %s: folder gone %v, still in the index %v", r.id, gone(t, r.dir), w.held(t, r.dir))
		}
	}
}
