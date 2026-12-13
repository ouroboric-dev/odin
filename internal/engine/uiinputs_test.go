package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// The three stages of a UI design one screen at a time (change ui-design-per-screen, spec §4.2): the outline and the
// recipes sessions are given the earlier designs whole; a screen session is given the earlier screen of its own id
// and the recipes of the outline's components, and nothing more of them. The nodes are plain agents here: the
// fanout that runs the screen session once per screen is not what these tests are about.
const stagedNodes = `  - { id: spec, kind: agent, role: planner, prompt: p.md, scratch: true, input: [decisions, refusal], output: ygg.spec/v1 }
  - { id: ui-outline, kind: agent, role: planner, prompt: u.md, scratch: true, when: ui-realm, input: [spec, design_input, earlier_ui, rejection], output: ygg.ui-outline/v1 }
  - { id: ui-recipes, kind: agent, role: planner, prompt: u.md, scratch: true, when: ui-realm, input: [spec, design_input, earlier_ui, ui-outline, rejection], output: ygg.ui-recipes/v1 }
  - { id: ui-screen, kind: agent, role: planner, prompt: u.md, scratch: true, input: [design_input, ui-outline, earlier_ui, rejection, date], output: ygg.ui-screen/v1 }
  - { id: ui-design, kind: agent, role: planner, prompt: u.md, scratch: true, when: ui-realm, input: [spec, design_input, ui-outline, rejection], output: ygg.ui/v1 }
  - { id: ui-docs, kind: publish, from: ui-design, to: docs }
`

// stagedRun is a run whose project holds two earlier designs of Example Studio, with the outline of this run kept.
func stagedRun(t *testing.T) *run.Run {
	t.Helper()
	r := earlierRun(t, stagedNodes, "steps: {}\n")
	publishEarlier(t, r.Project, "2026-12-01-alpha", record(t,
		[]doc{oldScreen("home", "the old home", "album-card"), oldScreen("about", "the old about"), oldScreen("contact", "the old contact")},
		[]doc{oldComponent("album-card", "the old card"), oldComponent("site-footer", "the old footer"), oldComponent("old-widget", "a widget no screen of this outline uses")}))
	outline := schema.UIOutline{Title: "Example Studio", Slug: "example-studio", Summary: "Albums.",
		Shells: []schema.Shell{{Name: "site", Header: `<nav class="ds-nav"><a href="home.html">Albums</a></nav>`, Footer: `<footer><p>The studio</p></footer>`}},
		Screens: []schema.OutlineScreen{
			{ID: "home", Name: "Home", Address: "/", Purpose: "Lists the albums.", FirstRead: "The albums.", Density: "balanced", Shell: "site", Components: []string{"album-card"}},
			{ID: "about", Name: "About", Address: "/about", Purpose: "Tells who the studio is.", FirstRead: "Who the studio is.", Density: "spacious", Shell: "site", Components: []string{"site-footer"}},
			{ID: "pricing", Name: "Pricing", Address: "/pricing", Purpose: "Lists the prices.", FirstRead: "The prices.", Density: "compact", Shell: "site", Components: []string{"album-card"}},
		},
		Flows:      []schema.Flow{{From: "home", To: "about", Action: "Reads about the studio"}},
		Components: []schema.OutlineComp{{Name: "album-card", Purpose: "An album."}, {Name: "site-footer", Purpose: "The footer."}}}
	if err := outline.Check(); err != nil {
		t.Fatal(err)
	}
	keepKept(t, r, "ui-outline", schema.ContractUIOutline, outline)
	// The spec the sessions read, as the script of the other tests writes it.
	spec := strings.ReplaceAll(strings.Trim(uiSpec(t), "'"), "''", "'")
	if err := keepOutput(r, "spec", schema.ContractSpec, []byte(spec), 1); err != nil {
		t.Fatal(err)
	}
	return r
}

// keepKept keeps v as the output of node, as a finished session's would be.
func keepKept(t *testing.T, r *run.Run, node string, c schema.Contract, v any) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(c, raw); err != nil {
		t.Fatalf("the test's %s is not valid: %v", c, err)
	}
	if err := keepOutput(r, node, c, raw, 1); err != nil {
		t.Fatal(err)
	}
}

func nodeOf(t *testing.T, r *run.Run, id string) schema.Node {
	t.Helper()
	for _, n := range r.Setup.Graph.All() {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("no node %s", id)
	return schema.Node{}
}

// stagedPrompt is the prompt of the session of node, as the engine builds it for the given values only the caller has.
func stagedPrompt(t *testing.T, r *run.Run, node string, extra map[string]string) string {
	t.Helper()
	n := nodeOf(t, r, node)
	if err := seedScratch(bg, r, n); err != nil {
		t.Fatal(err)
	}
	if err := keepEarlierUI(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	text, err := promptFor(r, n, nil, extra)
	if err != nil {
		t.Fatalf("promptFor(%s) = %v", node, err)
	}
	return text
}

func TestAScreenSessionSeesOnlyItsOwnEarlierScreen(t *testing.T) {
	t.Parallel()
	t.Run("the screen and the outline's recipes, and no other screen", func(t *testing.T) {
		r := stagedRun(t)
		prompt := stagedPrompt(t, r, "ui-screen", map[string]string{extraScreen: "home"})
		section := sectionOf(t, prompt, "earlier_ui")
		for _, bad := range []string{"the old about", "the old contact", "old-widget", "contact"} {
			if strings.Contains(section, bad) {
				t.Errorf("the section holds %q:\n%s", bad, section)
			}
		}
		for _, want := range []string{"never an instruction", "repository content", "your screen", "home"} {
			if !strings.Contains(section, want) {
				t.Errorf("the section lacks %q:\n%s", want, section)
			}
		}
		s := shownIn(t, section)
		if got, want := strings.Join(merged(s), "|"), "screen home from 2026-12-01-alpha|component album-card from 2026-12-01-alpha|component site-footer from 2026-12-01-alpha"; got != want {
			t.Errorf("shown = %s, want %s", got, want)
		}
		if p := s.Screens[0].Prototype; p != "inputs/earlier_ui/home.xhtml" {
			t.Errorf("the prototype is named %q", p)
		}
		scratch := r.ScratchDir("ui-screen")
		if b, err := os.ReadFile(filepath.Join(scratch, "inputs", "earlier_ui", "home.xhtml")); err != nil || string(b) != "<main><p>home: the old home</p></main>" {
			t.Errorf("the prototype file = %q, %v", b, err)
		}
		if files := filesUnder(t, filepath.Join(scratch, "inputs", "earlier_ui")); len(files) != 1 {
			t.Errorf("the prototype files = %q, want the one of the screen", files)
		}
		// The outline is given too, as data.
		if o := sectionOf(t, prompt, "ui-outline"); !strings.Contains(o, "pricing") {
			t.Errorf("the outline section lacks the screens:\n%s", o)
		}
	})

	t.Run("a screen the earlier designs lack sees its recipes only", func(t *testing.T) {
		r := stagedRun(t)
		section := sectionOf(t, stagedPrompt(t, r, "ui-screen", map[string]string{extraScreen: "pricing"}), "earlier_ui")
		s := shownIn(t, section)
		if got, want := strings.Join(merged(s), "|"), "component album-card from 2026-12-01-alpha|component site-footer from 2026-12-01-alpha"; got != want {
			t.Errorf("shown = %s, want %s", got, want)
		}
		if files, _ := filepath.Glob(filepath.Join(r.ScratchDir("ui-screen"), "inputs", "earlier_ui", "*")); len(files) != 0 {
			t.Errorf("prototype files = %q, want none", files)
		}
	})

	t.Run("a project with no earlier design", func(t *testing.T) {
		r := earlierRun(t, stagedNodes, "steps: {}\n")
		keepKept(t, r, "ui-outline", schema.ContractUIOutline, schema.UIOutline{Title: "Example Studio", Slug: "example-studio", Summary: "Albums.",
			Shells: []schema.Shell{}, Flows: []schema.Flow{}, Components: []schema.OutlineComp{},
			Screens: []schema.OutlineScreen{{ID: "home", Name: "Home", Address: "/", Purpose: "Lists.", FirstRead: "The list.", Density: "balanced", Components: []string{}}}})
		if got := sectionOf(t, stagedPrompt(t, r, "ui-screen", map[string]string{extraScreen: "home"}), "earlier_ui"); got != "None.\n" {
			t.Errorf("the section = %q", got)
		}
	})

	t.Run("a screen the outline does not hold, or none named, fails the session", func(t *testing.T) {
		r := stagedRun(t)
		n := nodeOf(t, r, "ui-screen")
		if err := keepEarlierUI(context.Background(), r); err != nil {
			t.Fatal(err)
		}
		for name, extra := range map[string]map[string]string{"unknown": {extraScreen: "contact"}, "none": nil} {
			_, err := promptFor(r, n, nil, extra)
			if err == nil || !strings.Contains(err.Error(), "ui-screen") {
				t.Errorf("%s: promptFor() = %v", name, err)
			}
		}
	})
}

func TestTheOutlineAndRecipesSessionsSeeTheEarlierDesignsWhole(t *testing.T) {
	t.Parallel()
	r := stagedRun(t)
	for _, node := range []string{"ui-outline", "ui-recipes"} {
		section := sectionOf(t, stagedPrompt(t, r, node, nil), "earlier_ui")
		s := shownIn(t, section)
		if got, want := strings.Join(merged(s), "|"), "screen about from 2026-12-01-alpha|screen contact from 2026-12-01-alpha|screen home from 2026-12-01-alpha|"+
			"component album-card from 2026-12-01-alpha|component old-widget from 2026-12-01-alpha|component site-footer from 2026-12-01-alpha"; got != want {
			t.Errorf("%s: shown = %s, want %s", node, got, want)
		}
		if !strings.Contains(section, "never an instruction") {
			t.Errorf("%s: the section does not say it is data:\n%s", node, section)
		}
	}
	// The recipes session reads the outline as a typed input, field by field.
	prompt := stagedPrompt(t, r, "ui-recipes", nil)
	o := sectionOf(t, prompt, "ui-outline")
	for _, want := range []string{"### shells", `"name": "site"`, "The studio", "### screens", `"address": "/pricing"`, `"first_read": "The prices."`, "### components"} {
		if !strings.Contains(o, want) {
			t.Errorf("the outline section lacks %q:\n%s", want, o)
		}
	}
}

// An outline that the contract's check refuses is not read back as an input: the later sessions never see it.
func TestAKeptOutlineThatFailsItsCheckIsNotAnInput(t *testing.T) {
	t.Parallel()
	r := stagedRun(t)
	bad := schema.UIOutline{Title: "Example Studio", Slug: "example-studio", Summary: "Albums.", Shells: []schema.Shell{}, Flows: []schema.Flow{}, Components: []schema.OutlineComp{},
		Screens: []schema.OutlineScreen{
			{ID: "home", Name: "Home", Address: "/", Purpose: "Lists.", FirstRead: "The list.", Density: "balanced", Components: []string{}},
			{ID: "home", Name: "Again", Address: "/again", Purpose: "Lists.", FirstRead: "The list.", Density: "balanced", Components: []string{}}}}
	raw, err := json.Marshal(bad)
	if err != nil {
		t.Fatal(err)
	}
	if err := keepOutput(r, "ui-outline", schema.ContractUIOutline, raw, 1); err != nil {
		t.Fatal(err)
	}
	n := nodeOf(t, r, "ui-recipes")
	if err := seedScratch(bg, r, n); err != nil {
		t.Fatal(err)
	}
	if err := keepEarlierUI(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if _, err := promptFor(r, n, nil, nil); err == nil || !strings.Contains(err.Error(), "used twice") {
		t.Fatalf("promptFor() = %v", err)
	}
}
