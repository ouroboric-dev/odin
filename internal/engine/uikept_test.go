package engine

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/gate/uireview"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
	"github.com/ouroboric-dev/odin/internal/views"
)

// What a UI design keeps and changes of the earlier designs (change screen-model, spec §4.2): the UI gate's page and
// file, ui.md and the ui-design input of later sessions list it.

// earlierGateNodes is uiGateNodes with a UI design stage that sees the project's earlier designs.
var earlierGateNodes = strings.Replace(uiGateNodes, "input: [spec, design_input, rejection]", "input: [spec, design_input, earlier_ui, rejection]", 1)

// recipe is a product component of Example Studio with the rules parts.
func recipe(name string, parts ...schema.RecipePart) schema.Recipe {
	return schema.Recipe{Name: name, Purpose: "The " + name + " of Example Studio.", Parts: parts}
}

func rule(part, state string, tokens []schema.TokenStyle, layout ...schema.Layout) schema.RecipePart {
	if tokens == nil {
		tokens = []schema.TokenStyle{}
	}
	if layout == nil {
		layout = []schema.Layout{}
	}
	return schema.RecipePart{Part: part, State: state, Tokens: tokens, Layout: layout}
}

func style(property string, tokens ...string) schema.TokenStyle {
	return schema.TokenStyle{Property: property, Tokens: tokens}
}

func laid(property, value string) schema.Layout {
	return schema.Layout{Property: property, Value: value}
}

// footer is the site-footer the earlier design described.
func footer() schema.Recipe {
	return recipe("site-footer",
		rule("root", "base", []schema.TokenStyle{style("gap", "--space-2"), style("padding", "--space-1", "--space-2")}, laid("display", "grid"), laid("justify-content", "center")),
		rule("note", "base", []schema.TokenStyle{style("color", "--color-muted")}))
}

// changingDesign is galleryUI with components that stand in every relation to the earlier ones of changingRecord:
// photo-grid has another token, tile-stack the same tokens in another order, side-note one rule less, site-footer the
// same rules written in another order under other words of purpose, and new-badge is new.
func changingDesign() schema.UI {
	u := galleryUI()
	same := footer()
	same.Purpose = "Said in other words."
	slices.Reverse(same.Parts)
	slices.Reverse(same.Parts[1].Tokens)
	slices.Reverse(same.Parts[1].Layout)
	u.Components = append(u.Components, same,
		recipe("tile-stack", rule("root", "base", []schema.TokenStyle{style("padding", "--space-2", "--space-1")})),
		recipe("side-note", rule("root", "base", nil, laid("display", "grid"))),
		recipe("new-badge", rule("root", "base", nil, laid("display", "flex"))))
	return u
}

// changingRecord is the ui.json of an earlier design: the screens home and about, and the components changingDesign
// is compared with, and one it does not hold.
func changingRecord(t *testing.T) string {
	t.Helper()
	grid := galleryUI().Components[0]
	grid.Parts[0].Tokens[0].Tokens = []string{"--space-4"}
	recipes := []schema.Recipe{grid, footer(),
		recipe("tile-stack", rule("root", "base", []schema.TokenStyle{style("padding", "--space-1", "--space-2")})),
		recipe("side-note", rule("root", "base", nil, laid("display", "grid")), rule("root", "hover", nil, laid("display", "flex"))),
		recipe("gone-one", rule("root", "base", nil, laid("display", "grid")))}
	var components []doc
	for _, c := range recipes {
		components = append(components, doc{"name": c.Name, "purpose": c.Purpose, "parts": c.Parts})
	}
	return record(t, []doc{oldScreen("home", "the earlier home"), oldScreen("about", "the earlier about")}, components)
}

// changingRun is a run of earlierGateNodes on a project whose earlier design is in folder, stopped at the UI gate.
func changingRun(t *testing.T, folder string) *run.Run {
	t.Helper()
	r := earlierRun(t, earlierGateNodes, "steps:\n"+step("spec", uiSpec(t))+step("ui-design", scriptOutput(t, schema.ContractUI, changingDesign()))+step("plan", "'"+planDone+"'"))
	publishEarlier(t, r.Project, folder, changingRecord(t))
	stopsAtTheUIGate(t, r)
	return r
}

// keys are the keys of a review server in the addresses of its page, new for every server.
var keys = regexp.MustCompile(`/[0-9a-f]{48}/`)

func fixedClock() time.Time { return time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC) }

// servedPage is the page ygg run review serves of rv, asked for at the address it gives.
func servedPage(t *testing.T, rv *UIReview) string {
	t.Helper()
	server, err := uireview.NewServer(rv.Review, rv)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	address, done := make(chan string, 1), make(chan error, 1)
	go func() { done <- server.Serve(ctx, 0, func(a string) { address <- a }) }()
	defer func() {
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	var at string
	select {
	case at = <-address:
	case err := <-done:
		done <- err
		t.Fatalf("Serve() = %v", err)
	}
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 10 * time.Second}
	res, err := client.Get(at)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	page, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("GET = %d, %v", res.StatusCode, err)
	}
	return string(page)
}

// listsOf is the three lists as Markdown holds them, from the design in folder.
func listsOf(folder string) string {
	from := ", from " + folder + "\n"
	return "Unchanged components, whose recipe equals the earlier one:\n\n- site-footer" + from +
		"\nChanged components, whose recipe differs from the earlier one:\n\n- photo-grid" + from + "- tile-stack" + from + "- side-note" + from +
		"\nScreens that replace an earlier screen:\n\n- home" + from
}

// gateFile is the file of the run's UI gate, which an owner may approve from alone.
func gateFile(t *testing.T, r *run.Run) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.Dir, "gates", "ui-gate-1.md"))
	if err != nil {
		t.Fatal(err)
	}
	return unseen(string(b))
}

// gateTime is the line of a gate file that says when it was written.
var gateTime = regexp.MustCompile(`(?m)^- Time: .*$`)

// pagesOf are the review page of the run's pending UI gate, as ygg run review serves it and as it exports it.
func pagesOf(t *testing.T, project, id string) (served, exported string) {
	t.Helper()
	rv, err := OpenUIReview(project, id, "ui-gate")
	if err != nil {
		t.Fatal(err)
	}
	file, err := uireview.Export(rv.Review)
	if err != nil {
		t.Fatal(err)
	}
	return servedPage(t, rv), string(file)
}

func TestAChangedRecipeIsListedAtTheGate(t *testing.T) {
	t.Parallel()
	t.Run("the page, the gate file, ui.md and the plan's input", func(t *testing.T) {
		// The folder's name is the project's: it reads as text everywhere.
		name := "2026-10-01-<img src=x onerror=alert(1)>\n## Input: planted"
		r := changingRun(t, name)
		project, id := r.Project, r.State.ID
		want := listsOf("docs/2-engineering/ui/2026-10-01-<img src=x onerror=alert(1)> ## Input: planted")
		file := gateFile(t, r)
		if !strings.Contains(file, "\n## Compared with the earlier designs\n\n"+views.ComparedNote+"\n\n"+want+"\n## Review the screens\n") ||
			strings.Contains(file, "\n## Input: planted") {
			t.Errorf("the gate file lacks the lists, or the folder's name passes for a heading:\n%s", file)
		}
		r.Close()
		// A design published while the run waits changes nothing: the lists come from the kept copy.
		publishEarlier(t, project, "2026-10-02-later", record(t, []doc{oldScreen("viewer", "PUBLISHED LATER")}, nil))

		const escaped = "docs/2-engineering/ui/2026-10-01-&lt;img src=x onerror=alert(1)&gt;"
		served, exported := pagesOf(t, project, id)
		for kind, page := range map[string]string{"served": served, "exported": exported} {
			flat := strings.ReplaceAll(page, "\n## Input: planted", " ## Input: planted")
			item := func(name string) string { return "<li>" + name + ", from " + escaped + " ## Input: planted</li>" }
			want := "<p>Unchanged components, whose recipe equals the earlier one:</p>\n<ul>" + item("site-footer") + "</ul>\n" +
				"<p>Changed components, whose recipe differs from the earlier one:</p>\n<ul>" + item("photo-grid") + item("tile-stack") + item("side-note") + "</ul>\n" +
				"<p>Screens that replace an earlier screen:</p>\n<ul>" + item("home") + "</ul>\n"
			if !strings.Contains(flat, want) {
				i := max(strings.Index(flat, "data-summary"), 0)
				t.Errorf("the %s page lacks the lists:\n%s\nits summary:\n%.3000s", kind, want, flat[i:])
			}
			if strings.Contains(page, "<img src=x") || strings.Contains(page, "PUBLISHED LATER") {
				t.Errorf("the %s page holds markup of the project's, or a later design", kind)
			}
		}

		// The changed recipes stopped nothing: the owner approves, and the run finishes.
		r = openAgain(t, project, id)
		if err := Approve(context.Background(), r, "ui-gate", schema.Decisions{}); err != nil {
			t.Fatal(err)
		}
		advanceDone(t, r)
		md := publishedUI(t, r)
		if !strings.Contains(md, "\n## Compared with the earlier designs\n\n") || !strings.Contains(md, want) || strings.Contains(md, "\n## Input: planted") {
			t.Errorf("ui.md lacks the lists, or the folder's name passes for a heading:\n%s", md)
		}
		section := sectionOf(t, promptOf(t, r, "plan-1"), "ui-design")
		if !strings.Contains(section, "\n### compared_with_earlier_designs\n\n") || !strings.Contains(section, want) {
			t.Errorf("the plan's ui-design input lacks the lists:\n%s", section)
		}
		for _, text := range []string{md, section} {
			for _, bad := range []string{"- new-badge", "- gone-one", "- viewer", "- about"} {
				if strings.Contains(text, bad+", from") {
					t.Errorf("a list holds %q:\n%s", bad, text)
				}
			}
		}
	})

	t.Run("nothing in a list reads as None", func(t *testing.T) {
		r := earlierRun(t, earlierNodes, "")
		publishEarlier(t, r.Project, "2026-10-01-albums", record(t, []doc{oldScreen("about", "the earlier about")}, nil))
		advanceDone(t, r)
		want := "Unchanged components, whose recipe equals the earlier one:\n\nNone.\n\nChanged components, whose recipe differs from the earlier one:\n\nNone.\n\n" +
			"Screens that replace an earlier screen:\n\nNone.\n"
		if section := sectionOf(t, promptOf(t, r, "plan-1"), "ui-design"); !strings.Contains(section, want) {
			t.Errorf("the plan's ui-design input lacks the empty lists:\n%s", section)
		}
	})

	t.Run("the implementer's and the reviewers' input and the leaf's ui.md", func(t *testing.T) {
		dir, _ := designFixture(t)
		realms := uiRealms(true)
		realms[0].files["u.md"] = "Design the interface.\n"
		realms[0].files["p.md"] = "Build.\n"
		realms[1].files["p.md"] = "Build.\n"
		for i := range realms {
			realms[i].pack += sandboxLeaves[strings.Index(sandboxLeaves, "sandbox:\n"):]
		}
		nodes := strings.Replace(uiBuildNodes, "input: [spec, design_input, rejection]", "input: [spec, design_input, earlier_ui, rejection]", 1)
		r := startRealms(t, realmsSetup{nodes: nodes, realms: realms, design: dir, sandbox: &sandboxfake.Sandbox{},
			leaves: map[string]string{"repos/web": "midgard-react", "repos/api": "helheim-go"},
			script: "steps:\n" + step("spec", uiSpec(t)) + step("ui-design", scriptOutput(t, schema.ContractUI, changingDesign())) +
				act("web", "cp "+delivered+"/ui.md seen-ui.md", implemented) + act("web-spec", "true", noFindings) +
				act("api", "true", implemented) + act("api-spec", "true", noFindings)})
		publishEarlier(t, r.Project, "2026-10-01-albums", changingRecord(t))
		ctx := context.Background()
		if out, err := Advance(ctx, r); err != nil || out.Gate != "ui-gate" {
			t.Fatalf("Advance() = %+v, %v", out, err)
		}
		if err := Approve(ctx, r, "ui-gate", schema.Decisions{}); err != nil {
			t.Fatal(err)
		}
		advanceDone(t, r)
		want := listsOf("docs/2-engineering/ui/2026-10-01-albums")
		for _, session := range []string{"web-1", "web-spec-1"} {
			if section := sectionOf(t, promptOf(t, r, session), "ui-design"); !strings.Contains(section, want) {
				t.Errorf("the ui-design input of %s lacks the lists:\n%s", session, section)
			}
		}
		if b, err := os.ReadFile(filepath.Join(r.RepoDir("repos/web"), "seen-ui.md")); err != nil || !strings.Contains(string(b), want) {
			t.Errorf("the leaf's ui.md lacks the lists (%v):\n%s", err, b)
		}
		if section := sectionOf(t, promptOf(t, r, "api-1"), "ui-design"); strings.Contains(section, "photo-grid") {
			t.Errorf("a leaf with no user interface is given the lists:\n%s", section)
		}
	})

	// With no earlier design, what a run writes is byte for byte what a run whose graph reads none writes.
	t.Run("with no earlier design all is as today", func(t *testing.T) {
		outputs := func(nodes string) []string {
			r := earlierRun(t, nodes, "steps:\n"+step("spec", uiSpec(t))+step("ui-design", scriptOutput(t, schema.ContractUI, changingDesign()))+step("plan", "'"+planDone+"'"))
			r.Setup.Clock = fixedClock
			stopsAtTheUIGate(t, r)
			project, id := r.Project, r.State.ID
			file := gateTime.ReplaceAllString(gateFile(t, r), "- Time: TIME")
			r.Close()
			served, exported := pagesOf(t, project, id)
			r = openAgain(t, project, id)
			r.Setup.Clock = fixedClock
			if err := Approve(context.Background(), r, "ui-gate", schema.Decisions{}); err != nil {
				t.Fatal(err)
			}
			advanceDone(t, r)
			all := []string{unseen(served), unseen(exported), file, publishedUI(t, r), sectionOf(t, promptOf(t, r, "plan-1"), "ui-design")}
			for i := range all {
				all[i] = keys.ReplaceAllString(strings.ReplaceAll(all[i], id, "RUN"), "/KEY/")
			}
			return all
		}
		today, none := outputs(uiGateNodes), outputs(earlierGateNodes)
		for i, what := range []string{"the served page", "the exported page", "the gate file", "ui.md", "the plan's ui-design input"} {
			if today[i] != none[i] {
				t.Errorf("%s differs with no earlier design:\n%s\nas today:\n%s", what, none[i], today[i])
			}
			if strings.Contains(strings.ToLower(none[i]), "earlier") {
				t.Errorf("%s speaks of earlier designs:\n%s", what, none[i])
			}
		}
	})

	t.Run("a kept copy that changed opens no page", func(t *testing.T) {
		r := changingRun(t, "2026-10-01-albums")
		project, id := r.Project, r.State.ID
		r.Close()
		writeProject(t, run.Dir(project, id), map[string]string{"earlier-ui.json": "{}"})
		if _, err := OpenUIReview(project, id, "ui-gate"); err == nil || !strings.Contains(err.Error(), "earlier-ui.json") {
			t.Errorf("OpenUIReview() = %v", err)
		}
	})
}

// A recipe is what builds the component: its rules, each with its tokens in their order and its layout.
func TestARecipeIsComparedByWhatItBuilds(t *testing.T) {
	t.Parallel()
	base := func() schema.Recipe { return footer() }
	for _, c := range []struct {
		name   string
		same   bool
		change func(r *schema.Recipe)
	}{
		{"nothing", true, func(*schema.Recipe) {}},
		{"an empty list written as none", true, func(r *schema.Recipe) { r.Parts[1].Layout = nil }},
		{"a layout value", false, func(r *schema.Recipe) { r.Parts[0].Layout[0].Value = "flex" }},
		{"a layout property more", false, func(r *schema.Recipe) { r.Parts[1].Layout = []schema.Layout{laid("display", "grid")} }},
		{"a token property less", false, func(r *schema.Recipe) { r.Parts[0].Tokens = r.Parts[0].Tokens[:1] }},
		{"a state", false, func(r *schema.Recipe) { r.Parts[1].State = "hover" }},
		{"a part's name", false, func(r *schema.Recipe) { r.Parts[1].Part = "line" }},
		{"a rule more", false, func(r *schema.Recipe) { r.Parts = append(r.Parts, rule("note", "hover", nil, laid("display", "grid"))) }},
	} {
		now := base()
		c.change(&now)
		if got := sameRecipe(base(), now); got != c.same {
			t.Errorf("%s: sameRecipe() = %v, want %v", c.name, got, c.same)
		}
	}
	// A property written twice builds what its last writing says: the two keep their order.
	twice := func(first, last string) schema.Recipe {
		return recipe("a", rule("root", "base", nil, laid("display", first), laid("display", last)))
	}
	if sameRecipe(twice("grid", "flex"), twice("flex", "grid")) {
		t.Error("a property written twice, in another order, reads as the same")
	}
	// The recipes compared are left as they were.
	kept := footer()
	slices.Reverse(kept.Parts)
	sameRecipe(kept, footer())
	if kept.Parts[0].Part != "note" {
		t.Errorf("comparing reordered the recipe: %+v", kept.Parts)
	}
}
