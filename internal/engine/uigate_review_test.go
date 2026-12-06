package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/gate/uireview"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
)

// scannedUIRun is a run of uiGateNodes whose publications are scanned for fakeKey, stopped at the UI gate.
func scannedUIRun(t *testing.T, designs int) *run.Run {
	t.Helper()
	dir, _ := designFixture(t)
	realms := uiRealms(true)
	realms[0].files["u.md"] = "Design the interface.\n"
	outputs := make([]string, designs)
	for i := range outputs {
		outputs[i] = scriptOutput(t, schema.ContractUI, galleryUI())
	}
	fake := &sandboxfake.Sandbox{}
	r := startRealms(t, realmsSetup{nodes: uiGateNodes, realms: realms, design: dir, sandbox: fake,
		script: "steps:\n" + step("spec", uiSpec(t)) + step("ui-design", outputs...) + step("plan", "'"+planDone+"'")})
	keyScanner(t, fake)
	stopsAtTheUIGate(t, r)
	return r
}

// pageDecisions is what the review page saves for c on the design waiting at the gate.
func pageDecisions(t *testing.T, r *run.Run, c uireview.Choices) schema.Decisions {
	t.Helper()
	d, err := uireview.Decisions(galleryUI(), r.State.Attempts["ui-gate"], c)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// An approval of a design that is designed again binds nothing: it was about prototypes that no longer stand. What was
// given at other gates holds (ruling R50). So text of the owner's that the secret scan flags is gone with the design
// it was said of, and the run can finish.
func TestADesignRunAgainDropsWhatWasSaidAtItsGate(t *testing.T) {
	t.Parallel()
	r := scannedUIRun(t, 3)
	ctx := context.Background()
	other := run.GateDecisions{Gate: "earlier", Decisions: schema.Decisions{Decisions: []schema.Decision{{ID: "storage-cap", Text: "Each family has 10 GB."}}}}
	r.State.Decisions = []run.GateDecisions{other}
	c := approvedChoices()
	c.Reason = "Try it with " + fakeKey
	if err := Approve(ctx, r, "ui-gate", pageDecisions(t, r, c)); err != nil {
		t.Fatal(err)
	}
	out, err := Advance(ctx, r)
	if err != nil || r.State.PendingGate != gungnir.GateRealSecrets {
		t.Fatalf("Advance() = %+v, %v; pending %q", out, err, r.State.PendingGate)
	}
	file, err := os.ReadFile(filepath.Join(r.Dir, "gates", "ui-docs-1.md"))
	if err != nil || !strings.Contains(string(file), "given at ui-gate") {
		t.Errorf("the stop does not say that the choices no longer hold: %v\n%s", err, file)
	}
	if err := Approve(ctx, r, out.Gate, schema.Decisions{}); err != nil {
		t.Fatal(err)
	}
	if len(r.State.Decisions) != 1 || r.State.Decisions[0].Gate != "earlier" {
		t.Errorf("kept after the design runs again: %+v", r.State.Decisions)
	}
	stopsAtTheUIGate(t, r)
	back := approvedChoices()
	back.Verdict, back.Reason = uireview.Change, "I reject this whole design."
	if err := Reject(ctx, r, "ui-gate", pageDecisions(t, r, back)); err != nil {
		t.Fatal(err)
	}
	stopsAtTheUIGate(t, r)
	if p := promptOf(t, r, "ui-design-3"); strings.Contains(p, "ui-r1-") {
		t.Errorf("the third design's prompt holds the superseded approval:\n%s", p)
	}
	if err := Approve(ctx, r, "ui-gate", pageDecisions(t, r, approvedChoices())); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	md := publishedUI(t, r)
	if strings.Contains(md, "ui-r1-") || !strings.Contains(md, "- ui-r3-screens: ") {
		t.Errorf("ui.md holds the choices of another design:\n%s", md)
	}
}

// The page's decision ids name the design they were made on: a file of another design approves nothing. A file the
// operator wrote under ids of her own stays good.
func TestADecisionsFileOfAnotherDesignIsRefused(t *testing.T) {
	t.Parallel()
	r := uiGateRun(t, "key-points", 2)
	ctx := context.Background()
	old := pageDecisions(t, r, approvedChoices())
	if err := Reject(ctx, r, "ui-gate", schema.Decisions{Reason: "Again."}); err != nil {
		t.Fatal(err)
	}
	stopsAtTheUIGate(t, r)
	for name, d := range map[string]schema.Decisions{
		"the whole file": old,
		"one screen":     {Decisions: old.Decisions[1:]},
	} {
		if err := Approve(ctx, r, "ui-gate", d); err == nil || !strings.Contains(err.Error(), "design 1") {
			t.Errorf("%s: Approve() = %v", name, err)
		}
	}
	if err := Reject(ctx, r, "ui-gate", schema.Decisions{Reason: "No.", Decisions: old.Decisions}); err == nil {
		t.Error("a rejection took the decisions of another design")
	}
	if r.State.Pending != "ui-gate" {
		t.Fatalf("pending %q", r.State.Pending)
	}
	if err := Approve(ctx, r, "ui-gate", schema.Decisions{Decisions: []schema.Decision{{ID: "ui-colours", Text: "Keep the colours."}}}); err != nil {
		t.Errorf("a hand-written file: %v", err)
	}
}

// A UI gate that will be skipped decides on nothing: a spec that misses an owner decision goes to the next approval
// point a person meets, and fails when there is none.
func TestASkippedUIGateDoesNotTakeUncitedDecisions(t *testing.T) {
	t.Parallel()
	kept := []run.GateDecisions{{Gate: "earlier", Decisions: schema.Decisions{Decisions: []schema.Decision{{ID: "must-cite", Text: "Cite me."}}}}}
	start := func(nodes string, specs ...string) *run.Run {
		realms := galleryRealms()
		realms[0].files["u.md"] = "Design the interface.\n"
		r := startRealms(t, realmsSetup{nodes: nodes, realms: realms,
			script: "steps:\n" + step("spec", specs...) + step("plan", "'"+planDone+"'")})
		r.State.Decisions = kept
		return r
	}
	t.Run("no other gate", func(t *testing.T) {
		r := start(uiGateNodes, uiSpec(t), uiSpec(t))
		out, err := Advance(context.Background(), r)
		if err != nil || out.Status != run.StatusFailed || r.State.Attempts["plan"] != 0 {
			t.Fatalf("Advance() = %+v, %v; plan attempts %d", out, err, r.State.Attempts["plan"])
		}
	})
	t.Run("a later gate", func(t *testing.T) {
		r := start(uiGateNodes+"  - { id: plan-gate, kind: gate, gate: plan, reruns: plan }\n", uiSpec(t), uiSpec(t))
		out, err := Advance(context.Background(), r)
		if err != nil || out.Status != run.StatusStopped || out.Gate != "plan-gate" {
			t.Fatalf("Advance() = %+v, %v", out, err)
		}
		b, err := os.ReadFile(filepath.Join(r.Dir, "gates", "plan-gate-1.md"))
		if err != nil || !strings.Contains(string(b), "must-cite") {
			t.Errorf("the gate file lacks the uncited decision: %v\n%s", err, b)
		}
	})
}
