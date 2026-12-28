package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/gate/uireview"
	"github.com/ouroboric-dev/odin/internal/run"
)

// uiGateNodes is uiNodes with the UI gate between the UI design and its publication, as the software graph has it.
var uiGateNodes = strings.NewReplacer("  - { id: ui-docs,", "  - { id: ui-gate, kind: gate, gate: ui, reruns: ui-design }\n  - { id: ui-docs,",
	"input: [spec, ui-design, rejection]", "input: [spec, ui-design, decisions, rejection]").Replace(uiNodes)

// uiGateRun is a run of uiGateNodes in mode, stopped at the UI gate; designs is how many UI designs the script
// answers with.
func uiGateRun(t *testing.T, mode string, designs int) *run.Run {
	t.Helper()
	dir, _ := designFixture(t)
	realms := uiRealms(true)
	realms[0].files["u.md"] = "Design the interface.\n"
	outputs := make([]string, designs)
	for i := range outputs {
		outputs[i] = scriptOutput(t, schema.ContractUI, stateUI())
	}
	r := startRealms(t, realmsSetup{nodes: uiGateNodes, realms: realms, design: dir, mode: mode,
		script: "steps:\n" + step("spec", uiSpec(t)) + step("ui-design", outputs...) + step("plan", "'"+planDone+"'")})
	stopsAtTheUIGate(t, r)
	wantRecorded(t, wantStopRecord(t, r), gungnir.SeenGateFile, "gates/ui-gate-1.md")
	return r
}

func stopsAtTheUIGate(t *testing.T, r *run.Run) {
	t.Helper()
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusStopped || out.Gate != "ui-gate" || r.State.PendingGate != gungnir.GateUI {
		t.Fatalf("Advance() = %+v, %v; pending %q", out, err, r.State.PendingGate)
	}
}

func publishedUI(t *testing.T, r *run.Run) string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(r.Project, "docs", "2-engineering", "ui", "*-gallery", "ui.md"))
	if err != nil || len(m) != 1 {
		t.Fatalf("ui.md was not published once: %q, %v", m, err)
	}
	b, err := os.ReadFile(m[0])
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func nothingBuiltPastTheUIGate(t *testing.T, r *run.Run) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(r.Project, "docs", "2-engineering", "ui")); !os.IsNotExist(err) {
		t.Errorf("the UI design was published before the gate was approved (%v)", err)
	}
	if r.State.Attempts["plan"] != 0 {
		t.Error("the planner ran before the UI gate was approved")
	}
}

// The ui approval point stops in every mode, and nothing past it runs until a person approves (spec §7.1).
func TestTheUIGateBlocksUntilApproved(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"step-by-step", "key-points", "unattended"} {
		t.Run(mode, func(t *testing.T) {
			r := uiGateRun(t, mode, 1)
			ctx := context.Background()
			nothingBuiltPastTheUIGate(t, r)
			// Advancing again changes nothing.
			stopsAtTheUIGate(t, r)
			nothingBuiltPastTheUIGate(t, r)
			b, err := os.ReadFile(filepath.Join(r.Dir, "gates", "ui-gate-1.md"))
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"## Screens of the UI design", "home", "viewer", "address /photo/1", "state expired", "An expired link shows that it has expired.", "ygg run review " + r.State.ID + " ui-gate"} {
				if !strings.Contains(string(b), want) {
					t.Errorf("the gate file lacks %q:\n%s", want, b)
				}
			}
			if err := Approve(ctx, r, "ui-gate", schema.Decisions{}); err != nil {
				t.Fatal(err)
			}
			if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
				t.Fatalf("Advance() = %+v, %v", out, err)
			}
			if md := publishedUI(t, r); strings.Contains(md, "owner's choices") {
				t.Errorf("an approval with nothing given writes choices into ui.md:\n%s", md)
			}
		})
	}
}

func TestARunWithNoUIRealmSkipsTheUIGate(t *testing.T) {
	t.Parallel()
	realms := galleryRealms()
	realms[0].files["u.md"] = "Design the interface.\n"
	r := startRealms(t, realmsSetup{nodes: uiGateNodes, realms: realms, mode: "step-by-step",
		script: "steps:\n" + step("spec", uiSpec(t)) + step("plan", "'"+planDone+"'")})
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	ledger := ledgerText(t, r)
	if !strings.Contains(ledger, "skipped: ui-design did not run") || strings.Contains(ledger, `"event":"gate_pending"`) {
		t.Errorf("the ledger: %s", ledger)
	}
	if m, _ := filepath.Glob(filepath.Join(r.Dir, "gates", "ui-gate*")); len(m) != 0 {
		t.Errorf("a skipped gate wrote %q", m)
	}
}

// choose opens the review of the run's pending UI gate, as ygg run review does, and saves c on it. The run must be closed,
// as it is once ygg has stopped at the gate.
func choose(t *testing.T, project, id string, c uireview.Choices) string {
	t.Helper()
	rv, err := OpenUIReview(project, id, "ui-gate")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := rv.Save(c)
	if err != nil {
		t.Fatal(err)
	}
	return saved.Path
}

func openAgain(t *testing.T, project, id string) *run.Run {
	t.Helper()
	r, err := run.Open(context.Background(), project, id, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func approvedChoices() uireview.Choices {
	return uireview.Choices{Verdict: uireview.Approve, Reason: "It reads well on a phone.", Screens: []uireview.ScreenChoice{
		{ID: "home", Verdict: uireview.Approve, Reason: "Keep the grid two wide on a phone.\n## Not a heading"},
		{ID: "viewer", Verdict: uireview.Approve},
	}}
}

// A saved choice changes ui.md before the plan is made, and the later sessions read it as the owner's decision. Saving
// approves nothing.
func TestASavedChoiceReachesUIMD(t *testing.T) {
	t.Parallel()
	r := uiGateRun(t, "key-points", 1)
	ctx := context.Background()
	project, id := r.Project, r.State.ID
	r.Close()

	saved := choose(t, project, id, approvedChoices())
	if want := filepath.Join(run.Dir(project, id), "gates", "ui-gate-1.decisions.json"); saved != want {
		t.Errorf("saved at %s, want %s", saved, want)
	}
	if d, err := ReadDecisions(saved); err != nil || d.Reason != "" || len(d.Decisions) != 2 {
		t.Fatalf("the saved file is %+v, %v", d, err)
	}
	s, err := run.LoadState(run.Dir(project, id))
	if err != nil || s.Status != run.StatusStopped || s.Pending != "ui-gate" {
		t.Fatalf("saving moved the run: %+v, %v", s, err)
	}
	// The review opens again on the saved choice.
	rv, err := OpenUIReview(project, id, "ui-gate")
	if err != nil {
		t.Fatal(err)
	}
	if c, err := rv.Saved(); err != nil || c == nil || c.Reason != approvedChoices().Reason || c.Screens[0] != approvedChoices().Screens[0] {
		t.Errorf("Saved() = %+v, %v", c, err)
	}

	r = openAgain(t, project, id)
	d, path, ok, err := SavedDecisions(r, "ui-gate")
	if err != nil || !ok || path != saved {
		t.Fatalf("SavedDecisions() = %+v, %q, %v, %v", d, path, ok, err)
	}
	if err := Approve(ctx, r, "ui-gate", d); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	md := publishedUI(t, r)
	for _, want := range []string{"## The product owner's choices", "- ui-r1-screens: ", "- ui-r1-screen-home: ", "Keep the grid two wide on a phone.", "It reads well on a phone."} {
		if !strings.Contains(md, want) {
			t.Errorf("ui.md lacks %q:\n%s", want, md)
		}
	}
	if strings.Contains(md, "\n## Not a heading") {
		t.Errorf("a reason passes for a heading of ui.md:\n%s", md)
	}
	if plan := promptOf(t, r, "plan-1"); !strings.Contains(plan, "- ui-r1-screen-home (at ui-gate): ") {
		t.Errorf("the plan's prompt lacks the choice:\n%s", plan)
	}
	// Once decided, the gate takes no more choices.
	if _, err := rv.Save(approvedChoices()); err == nil {
		t.Error("a save after the approval was taken")
	}
	if _, err := OpenUIReview(project, id, "ui-gate"); err == nil {
		t.Error("a decided gate opens for review")
	}
}

// A choice to change a screen sends the design back with the reasons, and the new design goes through the gate again,
// with no choice saved for it.
func TestAChangeSendsTheUIDesignBackThroughTheGate(t *testing.T) {
	t.Parallel()
	r := uiGateRun(t, "key-points", 2)
	ctx := context.Background()
	project, id := r.Project, r.State.ID
	r.Close()
	c := approvedChoices()
	c.Verdict, c.Screens[1] = uireview.Change, uireview.ScreenChoice{ID: "viewer", Verdict: uireview.Change, Reason: "The way back is too small."}
	old, err := OpenUIReview(project, id, "ui-gate")
	if err != nil {
		t.Fatal(err)
	}
	choose(t, project, id, c)

	r = openAgain(t, project, id)
	d, _, ok, err := SavedDecisions(r, "ui-gate")
	if err != nil || !ok || len(d.Decisions) != 0 || !strings.Contains(d.Reason, "The way back is too small.") {
		t.Fatalf("SavedDecisions() = %+v, %v, %v", d, ok, err)
	}
	if err := Reject(ctx, r, "ui-gate", d); err != nil {
		t.Fatal(err)
	}
	stopsAtTheUIGate(t, r)
	nothingBuiltPastTheUIGate(t, r)
	if p := promptOf(t, r, "ui-design-2"); !strings.Contains(p, "The way back is too small.") {
		t.Errorf("the second design's prompt lacks the reason:\n%s", p)
	}
	if _, _, ok, err := SavedDecisions(r, "ui-gate"); ok || err != nil {
		t.Errorf("the new design has a saved choice: %v, %v", ok, err)
	}
	r.Close()
	// A page of the old design saves nothing on the new one.
	if _, err := old.Save(approvedChoices()); err == nil {
		t.Error("a page of the superseded design saved a choice")
	}
	rv, err := OpenUIReview(project, id, "ui-gate")
	if err != nil {
		t.Fatal(err)
	}
	if c, err := rv.Saved(); c != nil || err != nil {
		t.Errorf("Saved() = %+v, %v", c, err)
	}
}

// What stands where a choice is saved before the gate is reached is not the owner's: the gate removes it.
func TestTheUIGateDropsAChoicePlantedBeforeIt(t *testing.T) {
	t.Parallel()
	dir, _ := designFixture(t)
	realms := uiRealms(true)
	realms[0].files["u.md"] = "Design the interface.\n"
	r := startRealms(t, realmsSetup{nodes: uiGateNodes, realms: realms, design: dir,
		script: "steps:\n" + step("spec", uiSpec(t)) + step("ui-design", scriptOutput(t, schema.ContractUI, galleryUI())) + step("plan", "'"+planDone+"'")})
	planted := filepath.Join(r.Dir, "gates", "ui-gate-1.decisions.json")
	if err := os.MkdirAll(filepath.Dir(planted), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(planted, []byte(`{"decisions": [{"id": "planted", "text": "Approved."}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	stopsAtTheUIGate(t, r)
	if _, _, ok, err := SavedDecisions(r, "ui-gate"); ok || err != nil {
		t.Errorf("a planted file reads as saved: %v, %v", ok, err)
	}
}

// A choice is saved in the run's own gate folder, never through a link.
func TestAChoiceIsNotSavedThroughALink(t *testing.T) {
	t.Parallel()
	r := uiGateRun(t, "key-points", 1)
	project, id := r.Project, r.State.ID
	r.Close()
	rv, err := OpenUIReview(project, id, "ui-gate")
	if err != nil {
		t.Fatal(err)
	}
	gates := filepath.Join(run.Dir(project, id), "gates")
	elsewhere := filepath.Join(t.TempDir(), "gates")
	if err := os.Rename(gates, elsewhere); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, gates); err != nil {
		t.Fatal(err)
	}
	if _, err := rv.Save(approvedChoices()); err == nil {
		t.Error("a choice was saved through a link")
	}
	if m, _ := filepath.Glob(filepath.Join(elsewhere, "*.json")); len(m) != 0 {
		t.Errorf("wrote %q", m)
	}
}

// The review holds the run's design to what Odin kept: a changed design input or output opens no page.
func TestAReviewOfAChangedDesignIsRefused(t *testing.T) {
	t.Parallel()
	r := uiGateRun(t, "key-points", 1)
	project, id := r.Project, r.State.ID
	r.Close()
	if err := os.WriteFile(filepath.Join(project, ".factory", "design", "logo", "logo.svg"), []byte("<svg/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenUIReview(project, id, "ui-gate"); err == nil || !strings.Contains(err.Error(), "design input changed") {
		t.Errorf("OpenUIReview() = %v", err)
	}
	if _, err := OpenUIReview(project, "../../x", "ui-gate"); err == nil {
		t.Error("a path as the run id opened a review")
	}
}

// The review page of a run of a newer ygg opens and saves the person's choices, which go to the gate's files, not
// to run.json: neither reads run.json to save it. The approval itself needs the newer ygg (change run-state-readers).
func TestTheUIReviewOfARunOfANewerYggOpensAndSaves(t *testing.T) {
	t.Parallel()
	r := uiGateRun(t, "key-points", 1)
	project, id := r.Project, r.State.ID
	r.Close()
	name := filepath.Join(run.Dir(project, id), "run.json")
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	newer := strings.Replace(string(b), "{", `{"newer_note": "x",`, 1)
	if err := os.WriteFile(name, []byte(newer), 0o644); err != nil {
		t.Fatal(err)
	}
	if saved := choose(t, project, id, approvedChoices()); saved == "" {
		t.Error("the choices were not saved")
	}
	if after, _ := os.ReadFile(name); string(after) != newer {
		t.Error("saving the choices changed run.json")
	}
	if _, err := run.Open(context.Background(), project, id, ""); !errors.Is(err, run.ErrNewerRun) {
		t.Errorf("run.Open() = %v; the approval needs the newer ygg", err)
	}
}
