package engine

import (
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// A merge node outside a task, stopped after main moved and before run.json recorded the land, does not blame a
// person for the run's own design/ change on resume: the land is recorded before main moves, as for a task.
func TestAMergeOutsideATaskThatStoppedAfterMainMovedLandsAgain(t *testing.T) {
	t.Parallel()
	leaves := map[string]map[string]string{"repos/web": {"design/notes.txt": "old\n"}}
	r, _ := websites(t, websiteNodes("one", "repos/web"), builds("one", "design/notes.txt", "new\n"), "", leaves)
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
	}
	rec := r.State.Leaves["repos/web"]
	landed := rec.Landed
	if landed == "" || landed == rec.Base {
		t.Fatalf("the land did not move main: %+v", rec)
	}
	// As a kill between main moving and run.json being saved: main holds the land, the record does not.
	rec.Landed = rec.Base
	r.State.Leaves["repos/web"] = rec
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	n := schema.Node{ID: "one-merge", Kind: schema.KindMerge, Repo: "repos/web", Checks: []string{"gate"}}
	if err := runMerge(bg, r, n); err != nil {
		t.Fatalf("runMerge() = %v, want the land to go on: the design/ change on main is the run's own", err)
	}
	if got := r.State.Leaves["repos/web"].Landed; got != landed {
		t.Errorf("Landed = %s, want %s", got, landed)
	}
}
