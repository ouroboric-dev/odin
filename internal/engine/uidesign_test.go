package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/design"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/run"
)

// uiNodes is the part of the software graph around the UI design stage (spec §4.2): the spec names the leaves, the
// UI design runs for a UI realm only, is published, and the planner reads it.
const uiNodes = `  - { id: spec, kind: agent, role: planner, prompt: p.md, scratch: true, input: [decisions, refusal], output: ygg.spec/v1 }
  - { id: ui-design, kind: agent, role: planner, prompt: u.md, scratch: true, when: ui-realm, input: [spec, design_input, rejection], output: ygg.ui/v1 }
  - { id: ui-docs, kind: publish, from: ui-design, to: docs }
  - { id: plan, kind: agent, role: planner, prompt: p.md, scratch: true, input: [spec, ui-design, rejection], output: ygg.plan/v1 }
`

// uiSpec is the spec of the gallery, with the leaves of galleryRealms.
func uiSpec(t *testing.T) string {
	t.Helper()
	return scriptOutput(t, schema.ContractSpec, schema.Spec{Title: "Gallery", Slug: "gallery", Summary: "Galleries.", Architecture: "Two leaves.",
		Interfaces: "GET /api/galleries.", DataModel: "A gallery.", AcceptanceCriteria: "Galleries are listed.", Security: "The family only.", Testing: "Unit tests.",
		Decisions: []schema.Decided{}, Deviations: []schema.Deviation{}, Leaves: schema.Leaves{Leaves: map[string]schema.LeafSpec{
			"repos/api": {Realm: "helheim-go", RealmVersion: "0.2.0", Description: "The API."},
			"repos/web": {Realm: "midgard-react", RealmVersion: "0.1.0", Description: "The web app.", Consumes: []string{"repos/api"}},
		}}})
}

// galleryUI is a UI design of the gallery: two screens and one component of the product's own.
func galleryUI() schema.UI {
	return schema.UI{Title: "Gallery", Slug: "gallery", Summary: "A family sees its galleries.",
		Screens: []schema.Screen{
			{ID: "home", Name: "Home", Address: "/", Purpose: "Lists the galleries.", Layout: "A grid under the navigation.", Sections: []schema.Section{{Name: "Grid", Content: "One tile per gallery."}},
				BaseComponents: []string{"navigation", "image"}, ProductComponents: []string{"photo-grid"},
				Prototype: `<main data-component="photo-grid"><figure data-part="tile"><img class="ds-image" data-variant="rounded" src="placeholder.svg" alt="Sample photo one"/></figure></main>`},
			{ID: "viewer", Name: "Viewer", Address: "/photo/1", Purpose: "Shows one photo.", Layout: "Centred.", Sections: []schema.Section{{Name: "Photo", Content: "The photo."}},
				BaseComponents: []string{"link"}, ProductComponents: []string{}, Prototype: `<main><a class="ds-link" data-variant="underlined" href="home.html">Back</a></main>`},
		},
		Flows: []schema.Flow{{From: "home", To: "viewer", Action: "Press a photo."}},
		Components: []schema.Recipe{{Name: "photo-grid", Purpose: "The photos of a gallery.", Parts: []schema.RecipePart{
			{Part: "root", State: "base", Tokens: []schema.TokenStyle{{Property: "gap", Tokens: []string{"--space-2"}}}, Layout: []schema.Layout{{Property: "display", Value: "grid"}}},
			{Part: "tile", State: "hover", Tokens: []schema.TokenStyle{{Property: "box-shadow", Tokens: []string{"--shadow-card"}}}, Layout: []schema.Layout{}},
		}}},
	}
}

// scriptOutput is v, a document of contract c, as a script's single-quoted output.
func scriptOutput(t *testing.T, c schema.Contract, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(c, raw); err != nil {
		t.Fatalf("the test's %s is not valid: %v", c, err)
	}
	return "'" + strings.ReplaceAll(string(raw), "'", "''") + "'"
}

func step(node string, outputs ...string) string {
	s := "  " + node + ":\n"
	for _, o := range outputs {
		s += "    - result: { status: ok, summary: did " + node + ", output: " + o + " }\n"
	}
	return s
}

// uiDesignRun is a run of uiNodes: with the web realm declaring a user interface when ui is true, and with the
// design fixture when designDir is not "".
func uiDesignRun(t *testing.T, ui bool, designDir, script string) *run.Run {
	t.Helper()
	realms := galleryRealms()
	if ui {
		realms = uiRealms(designDir != "")
	}
	realms[0].files["u.md"] = "Design the interface.\n"
	return startRealms(t, realmsSetup{nodes: uiNodes, script: script, realms: realms, design: designDir})
}

func TestTheUIDesignStageWritesUIMDAndOnePrototypeForEachScreen(t *testing.T) {
	t.Parallel()
	dir, in := designFixture(t)
	r := uiDesignRun(t, true, dir, "steps:\n"+step("spec", uiSpec(t))+step("ui-design", scriptOutput(t, schema.ContractUI, stateUI()))+step("plan", "'"+planDone+"'"))
	ctx := context.Background()
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}

	// The session has the design input, whole, in its workspace, and its prompt says what it holds.
	if got, err := design.Load(filepath.Join(r.ScratchDir("ui-design"), "design")); err != nil || got.SHA256 != in.SHA256 {
		t.Errorf("the workspace's design/ is %v (%v), want a copy of the input", got, err)
	}
	prompt := promptOf(t, r, "ui-design-1")
	for _, want := range []string{"Design the interface.", "## Input: spec", "## Input: design_input", "design/reference/components.css", "design/tokens.css",
		"design/reference/screenshots/", "--color-accent", "--space-1", "ds-btn", "ds-image", `"button"`} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt of ui-design lacks %q:\n%s", want, prompt)
		}
	}

	// ui.md, the typed output beside it, and one page for each screen with what the pages load.
	m, err := filepath.Glob(filepath.Join(r.Project, "docs", "2-engineering", "ui", "*-gallery"))
	if err != nil || len(m) != 1 {
		t.Fatalf("the UI design was not published once: %q, %v", m, err)
	}
	base := m[0]
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(base, filepath.FromSlash(name)))
		if err != nil {
			t.Errorf("%v", err)
		}
		return string(b)
	}
	md := read("ui.md")
	for _, want := range []string{`title: "Gallery UI design"`, "## Screens", "### Screen: Home (home)", "[ui/home.html](ui/home.html)", "[ui/viewer.html](ui/viewer.html)",
		"- Address: /photo/1", "- State: Expired link (expired), failure, prototype [ui/viewer.expired.html](ui/viewer.expired.html)", "- Requirement: An expired link shows that it has expired.",
		"A grid under the navigation.", "navigation, image", "## Flows", "home to viewer", "## Product components", "### Component: photo-grid", "| tile | hover | box-shadow: --shadow-card |"} {
		if !strings.Contains(md, want) {
			t.Errorf("ui.md lacks %q:\n%s", want, md)
		}
	}
	if !strings.Contains(read("ui/home.html"), `<link rel="stylesheet" href="components.css">`) || !strings.Contains(read("ui/viewer.html"), `href="home.html"`) {
		t.Error("the prototype pages are not written")
	}
	if !strings.Contains(read("ui/recipes.css"), "box-shadow: var(--shadow-card)") {
		t.Error("recipes.css does not build the recipe")
	}
	read("ui.json")
	read("ui/fonts/figtree/web/Figtree[wght].woff2")
	if pages, _ := filepath.Glob(filepath.Join(base, "ui", "*.html")); len(pages) != 3 || !strings.Contains(read("ui/viewer.expired.html"), "This link has expired.") {
		t.Errorf("pages = %q, want one for each screen and one for the state", pages)
	}
	if st, err := git.Run(ctx, r.Project, "status", "--porcelain", "--", "docs"); err != nil || st != "" {
		t.Errorf("the publication is not committed whole: %q, %v", st, err)
	}

	// The planner reads the design, with each screen's page named in place of its markup.
	plan := promptOf(t, r, "plan-1")
	for _, want := range []string{"## Input: ui-design", "docs/2-engineering/ui/", "/ui/home.html", "photo-grid"} {
		if !strings.Contains(plan, want) {
			t.Errorf("the plan's prompt lacks %q:\n%s", want, plan)
		}
	}
	if strings.Contains(plan, "data-part=") {
		t.Errorf("the plan's prompt holds a prototype's markup:\n%s", plan)
	}
}

// The stage runs only when the spec names a leaf of a UI realm (spec §4.2).
func TestARunWithNoUIRealmSkipsTheUIDesignAndItsPublication(t *testing.T) {
	t.Parallel()
	r := uiDesignRun(t, false, "", "steps:\n"+step("spec", uiSpec(t))+step("plan", "'"+planDone+"'"))
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	if r.State.Attempts["ui-design"] != 0 {
		t.Errorf("ui-design ran %d session(s)", r.State.Attempts["ui-design"])
	}
	if _, ok := r.State.Outputs["ui-design"]; ok {
		t.Error("the skipped node kept an output")
	}
	if _, err := os.Stat(filepath.Join(r.Project, "docs", "2-engineering", "ui")); !os.IsNotExist(err) {
		t.Errorf("a UI design was published (%v)", err)
	}
	ledger := ledgerText(t, r)
	for _, want := range []string{"skipped: the spec names no leaf of a UI realm", "skipped: ui-design did not run"} {
		if !strings.Contains(ledger, want) {
			t.Errorf("the ledger lacks %q", want)
		}
	}
	if plan := promptOf(t, r, "plan-1"); !strings.Contains(plan, "## Input: ui-design\n\nNone: the spec names no leaf of a UI realm") {
		t.Errorf("the plan's prompt does not say there is no UI design:\n%s", plan)
	}
}

// A graph that does not ask for a design input can still name a leaf of a UI realm: the stage then stops before its
// session, as init would after it.
func TestAUIDesignWithNoDesignInputStopsBeforeItsSession(t *testing.T) {
	t.Parallel()
	realms := uiRealms(false)
	realms[0].files["u.md"] = "Design the interface.\n"
	r := startRealms(t, realmsSetup{nodes: uiNodes, script: "steps:\n" + step("spec", uiSpec(t)), realms: realms})
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), "ui-design") || !strings.Contains(out.Err.Error(), "--design") {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	if r.State.Attempts["ui-design"] != 0 {
		t.Error("a session ran")
	}
}

// An answer that leaves the design system goes back to the session once, with every problem, before anything is
// kept; a second one fails the node.
func TestAUIDesignThatLeavesTheDesignSystemIsAskedForAgain(t *testing.T) {
	t.Parallel()
	dir, _ := designFixture(t)
	bad := galleryUI()
	bad.Components[0].Parts[0].Tokens[0].Tokens = []string{"--space-42"}
	bad.Screens[1].Prototype = `<script>alert(1)</script>`
	badOut := scriptOutput(t, schema.ContractUI, bad)

	r := uiDesignRun(t, true, dir, "steps:\n"+step("spec", uiSpec(t))+step("ui-design", badOut, scriptOutput(t, schema.ContractUI, galleryUI()))+step("plan", "'"+planDone+"'"))
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	again := promptOf(t, r, "ui-design-2")
	for _, want := range []string{"## Your answer could not be used", "--space-42", "<script>"} {
		if !strings.Contains(again, want) {
			t.Errorf("the second prompt lacks %q", want)
		}
	}

	r = uiDesignRun(t, true, dir, "steps:\n"+step("spec", uiSpec(t))+step("ui-design", badOut, badOut))
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), "after being asked twice") {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	if _, ok := r.State.Outputs["ui-design"]; ok {
		t.Error("a refused design was kept")
	}
}

// Only a scratch session is given the design input: a leaf's session has the leaf's own copy at design/.
func TestTheDesignInputIsAScratchSessionsInput(t *testing.T) {
	t.Parallel()
	_, err := tryRealms(t, realmsSetup{nodes: "  - { id: a, kind: agent, role: planner, prompt: p.md, repo: repos/web, input: [design_input], output: ygg.implement/v1 }\n",
		script: "steps: {}\n", realms: galleryRealms(), leaves: map[string]string{"repos/web": "midgard-react"}})
	if err == nil || !strings.Contains(err.Error(), "design_input") || !strings.Contains(err.Error(), "scratch") {
		t.Fatalf("Start() = %v", err)
	}
}

// Odin holds a UI design to the run's design input, so a node whose answer is one must be given it.
func TestANodeThatAnswersWithAUIDesignDeclaresTheDesignInput(t *testing.T) {
	t.Parallel()
	_, err := tryRealms(t, realmsSetup{nodes: "  - { id: a, kind: agent, role: planner, prompt: p.md, scratch: true, input: [rejection], output: ygg.ui/v1 }\n",
		script: "steps: {}\n", realms: galleryRealms()})
	if err == nil || !strings.Contains(err.Error(), "design_input") {
		t.Fatalf("Start() = %v", err)
	}
}
