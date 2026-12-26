package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The guard of a move judges the paths that git commits, whatever way the graph writes the names of the generated files.
func TestAMoveIsJudgedByThePathsItCommits(t *testing.T) {
	t.Parallel()
	const file, why = "ops/notes.txt", "the operator's notes"
	list := "version: 1\nguarded:\n  - path: " + file + "\n    why: " + why + "\n"
	move := func(name string) string {
		return guardMerge + "  - { id: move, kind: pointer, repo: repos/app, checks: [unit], generated: [\"" + name + "\"] }\n"
	}
	for _, name := range []string{file, "./ops//notes.txt"} {
		r := startWith(t, setup{mode: "unattended", pack: packChecks, nodes: move(name), script: okScript})
		guardProject(t, r, list)
		if err := os.MkdirAll(filepath.Join(r.Project, "ops"), 0o750); err != nil {
			t.Fatal(err)
		}
		inProject(t, r, file, "a note\n")
		wantGuardStop(t, r, "move", file, why)
		wantShown(t, r, "move", "+a note")
		approveFactory(t, r, "move")
		wantDone(t, r)
		if got := git1(t, r.Project, "show", "HEAD:"+file); got != "a note" {
			t.Errorf("%s: the approved move commits %q", name, got)
		}
	}
	// A file that takes the place of a folder takes the files of the folder away.
	r := startWith(t, setup{mode: "unattended", pack: packChecks, nodes: move("ops"), script: okScript})
	guardProject(t, r, list)
	if err := os.MkdirAll(filepath.Join(r.Project, "ops"), 0o750); err != nil {
		t.Fatal(err)
	}
	commitInLeaf(t, r.Project, file, "a note\n")
	if err := os.RemoveAll(filepath.Join(r.Project, "ops")); err != nil {
		t.Fatal(err)
	}
	inProject(t, r, "ops", "one\ntwo\nthree\nfour\n")
	wantGuardStop(t, r, "move", file, why)
	wantShown(t, r, "move", "-a note")
	approveFactory(t, r, "move")
	wantDone(t, r)
	if inTree(t, r.Project, "HEAD", file) {
		t.Error("the approved move left the file")
	}
}

// The folder of a publication is a literal path too: the commit holds what Odin wrote, and nothing else.
func TestAPublicationCommitsItsOwnPathsAlone(t *testing.T) {
	t.Parallel()
	r := start(t, "unattended", "gates:\n  design: auto\n", strings.Replace(publishNodes, "to: docs }", "to: \"doc[s]\" }", 1), publishScript)
	onDay(r)
	if err := os.MkdirAll(filepath.Join(r.Project, filepath.Dir(designJSON)), 0o750); err != nil {
		t.Fatal(err)
	}
	inProject(t, r, designJSON, "a person's\n")
	wantDone(t, r)
	own := strings.NewReplacer("docs/", "doc[s]/")
	if got, want := publishCommits(t, r)["design-docs"], own.Replace(designJSON)+"\n"+own.Replace(designMD); got != want {
		t.Errorf("the publication commits %q, want %q", got, want)
	}
	git1(t, r.Project, "add", "docs")
	git1(t, r.Project, "commit", "-q", "-m", "a person's")
	if stale, err := staleScenarios(bg, r.Project, "doc[s]", nil); err != nil || strings.Join(stale, "\n") != own.Replace(designJSON)+"\n"+own.Replace(designMD) {
		t.Errorf("staleScenarios() = %q, %v", stale, err)
	}
}
