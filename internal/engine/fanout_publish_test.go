package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/run"
)

// A fanout's attempts are the node's own, not the default (change ui-design-per-screen, UI-D04 follow-up).
func TestAFanoutAsksAScreenAsManyTimesAsItsAttempts(t *testing.T) {
	t.Parallel()
	nodes := strings.Replace(fanoutNodes(), "    parallel: 1\n", "    parallel: 1\n    attempts: 1\n", 1)
	bad := scriptedBad(t, "viewer")
	r, _, _ := fanoutRun(t, nodes, withScript("viewer", bad, goodPart(t, "viewer")))
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), "after 1 tries") {
		t.Fatalf("Advance() = %+v, %v; want the run failed after 1 try", out, err)
	}
	if got := r.State.Attempts["ui-screen-viewer"]; got != 1 {
		t.Errorf("sessions of viewer = %d, want 1", got)
	}
}

// A graph whose UI design is an outline, the recipes and a fanout may read earlier_ui and publish the fanout's
// joined output: the sessions get the earlier designs, and ui.json is published.
func TestEarlierUIIsReadAndTheDesignPublishedFromAFanout(t *testing.T) {
	t.Parallel()
	nodes := strings.NewReplacer(
		"input: [spec, design_input, rejection], output: ygg.ui-outline/v1", "input: [spec, design_input, earlier_ui, rejection], output: ygg.ui-outline/v1",
		"input: [design_input, ui-outline, ui-recipes, rejection, date]", "input: [design_input, ui-outline, ui-recipes, earlier_ui, rejection, date]",
	).Replace(fanoutNodes()) + "  - { id: ui-docs, kind: publish, from: ui-design, to: docs }\n"
	r, _, _ := fanoutRun(t, nodes, goodScreens())
	publishEarlier(t, r.Project, "2026-12-01-alpha", record(t,
		[]doc{oldScreen("home", "the old home", "photo-grid")}, []doc{oldComponent("photo-grid", "the old grid")}))
	advanceDone(t, r)
	if s := sectionOf(t, promptOf(t, r, "ui-outline-1"), "earlier_ui"); !strings.Contains(s, "the old home") {
		t.Errorf("the outline session did not read the earlier design:\n%s", s)
	}
	if s := sectionOf(t, promptOf(t, r, "ui-screen-home-1"), "earlier_ui"); !strings.Contains(s, "the old home") {
		t.Errorf("the home session did not read its earlier screen:\n%s", s)
	}
	var found []string
	_ = filepath.WalkDir(filepath.Join(r.Project, "docs"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && (d.Name() == "ui.json" || d.Name() == "ui.md") && strings.Contains(p, "example-studio") {
			found = append(found, d.Name())
		}
		return nil
	})
	if len(found) != 2 {
		t.Errorf("published files = %v, want ui.json and ui.md of the joined design", found)
	}
}

// The UI gate of a graph with a per-screen design reruns the outline but reviews the design the fanout joined:
// it stops with the joined design to review, and the design is what ui.md is published from after it.
func TestTheUIGateReviewsTheJoinedDesignWhileRejectionRerunsTheOutline(t *testing.T) {
	t.Parallel()
	nodes := fanoutNodes() + "  - { id: ui-gate, kind: gate, gate: ui, reruns: ui-outline }\n  - { id: ui-docs, kind: publish, from: ui-design, to: docs }\n"
	r, _, _ := fanoutRun(t, nodes, goodScreens())
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusStopped || out.Gate != "ui-gate" {
		t.Fatalf("Advance() = %+v, %v; want the run stopped at ui-gate", out, err)
	}
	if r.State.Reviewing != "ui-design" {
		t.Errorf("the gate reviews %q, want the joined design ui-design", r.State.Reviewing)
	}
	if _, err := OpenUIReview(r.Project, r.State.ID, "ui-gate"); err != nil {
		t.Errorf("the review of the joined design does not load: %v", err)
	}
}
