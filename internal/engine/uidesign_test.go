package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/design"
	"github.com/ouroboric-dev/odin/internal/gateway"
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
				Prototype: `<main class="ds-page" data-component="photo-grid"><figure data-part="tile"><img class="ds-image" data-variant="rounded" src="placeholder.svg" alt="Sample photo one"/></figure></main>`},
			{ID: "viewer", Name: "Viewer", Address: "/photo/1", Purpose: "Shows one photo.", Layout: "Centred.", Sections: []schema.Section{{Name: "Photo", Content: "The photo."}},
				BaseComponents: []string{"link"}, ProductComponents: []string{}, Prototype: `<main class="ds-page"><a class="ds-link" data-variant="underlined" href="home.html">Back</a></main>`},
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
		"design/reference/screenshots/", "--color-accent", "--space-1", "ds-btn", "ds-image", `"button"`,
		"### Layout", "`ds-page`", "`data-gap` takes a step of the spacing scale: 1, 2, 3, 4, 5, 6, 7.", "The company's button is `filled`: every other button is `outlined`."} {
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

// designWith is the design fixture with a change: another company's design input.
func designWith(t *testing.T, change func(dir string)) *design.Input {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../testdata/design-input")); err != nil {
		t.Fatal(err)
	}
	change(dir)
	in, err := design.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return in
}

// replaceIn replaces old by new, once, in the file name of the design input in dir.
func replaceIn(t *testing.T, dir, name, old, new string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(b), old) != 1 {
		t.Fatalf("%s holds %q %d times, want once", name, old, strings.Count(string(b), old))
	}
	if err := os.WriteFile(p, []byte(strings.Replace(string(b), old, new, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The design_input section tells a session what the check will hold its prototype to (spec §4.2), from the design
// input itself: the layout classes and the gap steps of the stylesheet, the company's button variant, and the pictures,
// without a mark the company does not have. It stays short: a screen's prompt has a limit.
func TestTheDesignInputSectionNamesTheLayoutTheButtonAndThePictures(t *testing.T) {
	t.Parallel()
	section := func(in *design.Input) string {
		body, err := designInputBody(&run.Run{Setup: &run.Setup{Design: in}})
		if err != nil {
			t.Fatalf("designInputBody() = %v", err)
		}
		return body
	}
	const (
		layout   = "\n### Layout\n\nThe layout classes: `ds-page`, `ds-stack`, `ds-row`, `ds-grid`. `data-gap` takes a step of the spacing scale: "
		button   = "The company's button is `filled`: every other button is `outlined`.\n"
		pictures = "\n### Pictures\n\nThe only pictures a prototype may show: "
		modes    = ". Odin's page shows the logo of the mode: do not name a -dark file. placeholder.svg stands for a picture a user will bring.\n"
	)
	_, in := designFixture(t)
	body := section(in)
	for _, want := range []string{layout + "1, 2, 3, 4, 5, 6, 7.\n", button, pictures + "logo/logo.svg, placeholder.svg" + modes} {
		if !strings.Contains(body, want) {
			t.Errorf("the section lacks %q:\n%s", want, body)
		}
	}
	// The fixture has no mark, and a file of dark mode is never a picture of a prototype.
	if _, after, _ := strings.Cut(body, "### Pictures"); strings.Contains(after, "mark") || strings.Contains(after, "-dark.svg") {
		t.Errorf("the pictures name a mark the company lacks, or a file of dark mode:\n%s", after)
	}

	// A company with a mark may show it.
	marked := section(designWith(t, func(dir string) {
		for _, name := range []string{"mark.svg", "mark-dark.svg"} {
			if err := os.WriteFile(filepath.Join(dir, "logo", name), []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"/>`), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}))
	if want := pictures + "logo/logo.svg, logo/mark.svg, placeholder.svg" + modes; !strings.Contains(marked, want) {
		t.Errorf("the section of a company with a mark lacks %q:\n%s", want, marked)
	}
	// A mark with no file of dark mode is not one Odin's page can show.
	half := section(designWith(t, func(dir string) {
		if err := os.WriteFile(filepath.Join(dir, "logo", "mark.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"/>`), 0o644); err != nil {
			t.Fatal(err)
		}
	}))
	if !strings.Contains(half, pictures+"logo/logo.svg, placeholder.svg"+modes) {
		t.Errorf("the section of a company whose mark has no file of dark mode names it:\n%s", half)
	}

	// The steps and the variant are the design input's own.
	const seventh = `:is(.ds-stack, .ds-row, .ds-grid)[data-gap="7"] { gap: var(--space-7); }` + "\n"
	other := section(designWith(t, func(dir string) {
		replaceIn(t, dir, "reference/components.css", seventh, seventh+`:is(.ds-stack, .ds-row, .ds-grid)[data-gap="8"] { gap: var(--space-8); }`+"\n")
		replaceIn(t, dir, "tokens.json", `"button": "filled"`, `"button": "soft"`)
	}))
	for _, want := range []string{layout + "1, 2, 3, 4, 5, 6, 7, 8.\n", "The company's button is `soft`: every other button is `outlined`.\n"} {
		if !strings.Contains(other, want) {
			t.Errorf("the section of another company lacks %q:\n%s", want, other)
		}
	}
	// A company that names no variant is told nothing of one, and one whose button is outlined has one kind of button.
	none := section(designWith(t, func(dir string) { replaceIn(t, dir, "tokens.json", `"button": "filled"`, `"button": ""`) }))
	if strings.Contains(none, "The company's button") || strings.Contains(none, "every other button") {
		t.Errorf("the section of a company that names no button variant names one:\n%s", none)
	}
	outlined := section(designWith(t, func(dir string) { replaceIn(t, dir, "tokens.json", `"button": "filled"`, `"button": "outlined"`) }))
	if !strings.Contains(outlined, "The company's button is `outlined`, and so is every other button.\n") || strings.Contains(outlined, "every other button is") {
		t.Errorf("the section of a company whose button is outlined does not say that every button is:\n%s", outlined)
	}

	// The section stays short: what this change adds to it is a few lines.
	if added := len(layout+"1, 2, 3, 4, 5, 6, 7.\n") + len(button) + len(modes); added > 400 {
		t.Errorf("the layout, the button and the logo's sentence add %d bytes to the section, want at most 400", added)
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

func TestTheDesignInputSectionNamesTheFurtherStylesheets(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../testdata/design-input")); err != nil {
		t.Fatal(err)
	}
	extra := `.ds-tabs { display: flex; } .ds-grid { display: grid; } [data-gap="99"] { gap: 0; }`
	if err := os.WriteFile(filepath.Join(dir, "reference", "extra.css"), []byte(extra), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.yaml"), []byte("stylesheets: [reference/extra.css]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := design.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := designInputBody(&run.Run{Setup: &run.Setup{Design: in}})
	if err != nil {
		t.Fatal(err)
	}
	_, base := designFixture(t)
	want, err := designInputBody(&run.Run{Setup: &run.Setup{Design: base}})
	if err != nil {
		t.Fatal(err)
	}
	line := "- " + designFolder + "/reference/components.css: the base components, in every variant and state. Read it whole.\n" +
		"- " + designFolder + "/reference/extra.css: further base components of the company, which a prototype may use beside components.css. Read it whole.\n"
	if !strings.Contains(got, line) {
		t.Errorf("the extra.css line is missing or misplaced:\n%s", got)
	}
	if !strings.Contains(got, "### Classes\n\nThe classes of components.css and of the further stylesheets, the only ones a prototype may use:\n\n") {
		t.Errorf("the Classes opening is wrong:\n%s", got)
	}
	classes := got[strings.Index(got, "### Classes"):strings.Index(got, "### Layout")]
	if !strings.Contains(classes, "`ds-tabs`") {
		t.Errorf("ds-tabs is missing from the classes: %s", classes)
	}
	layout := func(s string) string { return s[strings.Index(s, "### Layout"):strings.Index(s, "### Pictures")] }
	if layout(got) != layout(want) {
		t.Errorf("the Layout part changed:\n%s\nwant:\n%s", layout(got), layout(want))
	}
	if strings.Contains(want, "extra.css") || strings.Contains(want, "further stylesheets") {
		t.Errorf("the plain input names further stylesheets:\n%s", want)
	}
}

// A step that the run is known not to use is not asked for by a small request: its server may be out of reach.
func TestNoSmallRequestForANodeThatIsSkipped(t *testing.T) {
	t.Parallel()
	dir, _ := designFixture(t)
	for _, ui := range []bool{true, false} {
		design := ""
		if ui {
			design = dir
		}
		realms := galleryRealms()
		if ui {
			realms = uiRealms(true)
		}
		realms[0].files["u.md"] = "Design the interface.\n"
		r := startRealms(t, realmsSetup{nodes: fanoutNodes(), script: "steps:\n" + step("spec", uiSpec(t)), realms: realms, design: design})
		for i := range r.Setup.Steps { // a request for each
			r.Setup.Steps[i].Endpoint, r.Setup.Steps[i].Choice.Model = "rack", r.Setup.Steps[i].Name
		}
		f := newFake()
		r.Gateway = f
		asked := func(position int) string {
			r.State.Position = position
			var names []string
			f.small = func(_ context.Context, step string) (*gateway.Small, error) {
				names = append(names, step)
				return &gateway.Small{Status: 200, Passed: true}, nil
			}
			if err := askSmall(t.Context(), r, new(gungnir.Usage)); err != nil {
				t.Fatal(err)
			}
			return strings.Join(names, " ")
		}
		const all = "ui-outline ui-recipes ui-screen"
		if got := asked(0); got != "spec "+all {
			t.Errorf("before the spec: %q", got)
		}
		spec := strings.ReplaceAll(strings.Trim(uiSpec(t), "'"), "''", "'")
		if err := keepOutput(r, "spec", schema.ContractSpec, []byte(spec), 1); err != nil {
			t.Fatal(err)
		}
		if got := asked(0); got != "spec "+all {
			t.Errorf("while the spec is written again: %q", got)
		}
		want := all
		if !ui {
			want = ""
		}
		for position, left := range map[int]string{1: want, 3: strings.TrimPrefix(want, "ui-outline ui-recipes ")} {
			if ui {
				r.State.Outputs["ui-outline"] = run.OutputRef{} // it ran
			}
			if got := asked(position); got != left {
				t.Errorf("with a UI realm %v, at the node %d: asked for %q, want %q", ui, position, got, left)
			}
		}
	}
}
