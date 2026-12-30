package engine

import (
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/run"
)

// A run that lands and nothing more: the pointer node is called by hand, after a person has committed to main.
const mainAheadNodes = build + "  - { id: merge, kind: merge, repo: repos/app, checks: [unit] }\n"

// A person commits to main after the landing: main is ahead of the leaf and holds the landed commit. The pointer
// takes main as it is, and the leaf's checks run on main's tip (the person check only passes there).
func TestAPointerTakesAMainThatMovedAheadOfTheLeaf(t *testing.T) {
	t.Parallel()
	r := startPack(t, "unattended", "", packChecks+"  person: [test, -f, person.txt]\n", mainAheadNodes, scriptWriting())
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	landed := mainOf(t, r)
	onMain(t, r, "person.txt", "a person's\n")
	tip := mainOf(t, r)
	if tip == landed {
		t.Fatal("main did not move")
	}
	n := schema.Node{ID: "move", Kind: schema.KindPointer, Repo: "repos/app", Checks: []string{"person"}}
	if err := runPointer(bg, r, n); err != nil {
		t.Fatalf("runPointer() = %v", err)
	}
	if got, _ := git.Run(bg, r.Project, "rev-parse", "HEAD:repos/app"); got != tip {
		t.Errorf("the pointer is at %s, want main's tip %s", got, tip)
	}
	l, err := r.Leaf("repos/app")
	if err != nil {
		t.Fatal(err)
	}
	if head, err := l.Head(bg); err != nil || head != tip {
		t.Errorf("the leaf stands at %s, %v; want main's tip %s", head, err, tip)
	}
}

// Main was put back to before the landing: it does not hold the landed commit, so the pointer refuses.
func TestAPointerRefusesAMainThatDroppedTheLandedCommit(t *testing.T) {
	t.Parallel()
	r := startPack(t, "unattended", "", packChecks, mainAheadNodes, scriptWriting())
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	rec := r.State.Leaves["repos/app"]
	if rec.Landed == "" || rec.Base == "" {
		t.Fatalf("the landed record is %+v", rec)
	}
	l, err := r.Leaf("repos/app")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Git(bg, "update-ref", "refs/heads/main", rec.Base); err != nil {
		t.Fatal(err)
	}
	before, _ := git.Run(bg, r.Project, "rev-parse", "HEAD:repos/app")
	n := schema.Node{ID: "move", Kind: schema.KindPointer, Repo: "repos/app", Checks: []string{"unit"}}
	err = runPointer(bg, r, n)
	if err == nil || !strings.Contains(err.Error(), "does not hold the landed commit") {
		t.Errorf("runPointer() = %v, want a refusal that main does not hold the landed commit", err)
	}
	if got, _ := git.Run(bg, r.Project, "rev-parse", "HEAD:repos/app"); got != before {
		t.Error("the pointer moved although main does not hold the landed commit")
	}
}
