package engine

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
)

// The gate and ui.md do not change (change ui-design-per-screen, UI-D08): a design joined from an outline, recipes
// and screen parts is published, shown at the UI gate and compared with the earlier designs byte for byte as the
// same design written in one piece is.

// inOnePiece is the design that joinParts joins, as one session would have written it.
func inOnePiece() schema.UI {
	_, recipes, _ := joinParts()
	link := joinBack
	return schema.UI{Title: "Example Studio", Slug: "example-studio", Summary: "Albums.",
		Shells: []schema.Shell{{Name: "signed-in", Header: joinHeader, Footer: joinFooter}},
		Screens: []schema.Screen{
			{ID: "home", Name: "Home", Address: "/", Purpose: "Lists the albums.", FirstRead: "The albums of the family.", PrimaryAction: "Open an album",
				Density: "balanced", Shell: "signed-in", Layout: "A grid.", Sections: []schema.Section{{Name: "Grid", Content: "Tiles."}},
				BaseComponents: []string{"navigation", "image"}, ProductComponents: []string{"photo-grid"}, Prototype: joinHomeBody,
				States: []schema.State{{ID: "empty", Name: "No albums", Kind: schema.StateFailure, Requirement: "An empty list says so.", Prototype: joinEmpty}}},
			{ID: "viewer", Name: "Viewer", Address: "/photo/1", Purpose: "Shows one photo.", FirstRead: "The photo.", Density: "spacious", Shell: "signed-in",
				Layout: "Centred.", Sections: []schema.Section{{Name: "Photo", Content: "The photo."}},
				BaseComponents: []string{"link"}, ProductComponents: []string{}, Prototype: link},
			{ID: "login", Name: "Sign in", Address: "/login", Purpose: "Signs a visitor in.", FirstRead: "The two fields.", PrimaryAction: "Sign in",
				Density: "compact", Layout: "A form.", Sections: []schema.Section{{Name: "Form", Content: "Fields."}},
				BaseComponents: []string{"link"}, ProductComponents: []string{}, Prototype: link},
		},
		Flows:      []schema.Flow{{From: "home", To: "viewer", Action: "Press a photo."}, {From: "login", To: "home", Action: "Sign in."}},
		Components: recipes.Components,
		Notes:      []string{"the login note"},
	}
}

// publishedOf is what a run of design writes, with an earlier design in the project: the served and the exported
// UI gate page, the gate file, every file of the published folder (ui.json, ui.md, the prototype pages), and the
// plan's ui-design input. The run's own name is made the same in all.
func publishedOf(t *testing.T, design schema.UI) map[string]string {
	t.Helper()
	r := earlierRun(t, earlierGateNodes, "steps:\n"+step("spec", uiSpec(t))+step("ui-design", scriptOutput(t, schema.ContractUI, design))+step("plan", "'"+planDone+"'"))
	r.Setup.Clock = fixedClock
	_, recipes, _ := joinParts()
	earlier := []doc{oldScreen("home", "the earlier home")}
	var components []doc
	for _, c := range recipes.Components {
		components = append(components, doc{"name": c.Name, "purpose": c.Purpose, "parts": c.Parts})
	}
	publishEarlier(t, r.Project, "2026-10-01-albums", record(t, earlier, components))
	stopsAtTheUIGate(t, r)
	project, id := r.Project, r.State.ID
	out := map[string]string{"gate file": gateTime.ReplaceAllString(gateFile(t, r), "- Time: TIME")}
	r.Close()
	served, exported := pagesOf(t, project, id)
	out["served page"], out["exported page"] = unseen(served), unseen(exported)
	r = openAgain(t, project, id)
	r.Setup.Clock = fixedClock
	if err := Approve(context.Background(), r, "ui-gate", schema.Decisions{}); err != nil {
		t.Fatal(err)
	}
	advanceDone(t, r)
	out["plan input"] = sectionOf(t, promptOf(t, r, "plan-1"), "ui-design")
	root := filepath.Join(r.Project, "docs", "2-engineering", "ui", "2026-10-24-example-studio")
	files := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(root, p)
		out["published "+filepath.ToSlash(rel)] = string(b)
		files++
		return err
	})
	if err != nil || files < 4 {
		t.Fatalf("the published folder holds %d files (%v)", files, err)
	}
	for k := range out {
		out[k] = keys.ReplaceAllString(strings.ReplaceAll(out[k], id, "RUN"), "/KEY/")
	}
	return out
}

func TestAJoinedDesignPublishesByteForByteTheSameFiles(t *testing.T) {
	t.Parallel()
	outline, recipes, parts := joinParts()
	joined, err := joinUI(outline, recipes, parts, joinInput(t))
	if err != nil {
		t.Fatalf("joinUI() = %v", err)
	}
	whole, together := publishedOf(t, inOnePiece()), publishedOf(t, joined)
	for name, want := range whole {
		got, ok := together[name]
		if !ok {
			t.Errorf("the joined design has no %s", name)
		} else if got != want {
			t.Errorf("%s of the joined design differs from the one written in one piece:\n%s\nwant:\n%s", name, got, want)
		}
	}
	for name := range together {
		if _, ok := whole[name]; !ok {
			t.Errorf("only the joined design has %s", name)
		}
	}
	if !strings.Contains(whole["served page"], "photo-grid") || !strings.Contains(whole["published ui.md"], "Compared with the earlier designs") {
		t.Error("the proof does not reach the page's lists or ui.md's earlier designs")
	}
	// The join gave what the session would have: even as a record.
	if wb, jb := scriptOutput(t, schema.ContractUI, inOnePiece()), scriptOutput(t, schema.ContractUI, joined); wb != jb {
		t.Errorf("ui.json of the joined design:\n%s\nwant:\n%s", jb, wb)
	}
}

// briefParts is joinParts with a state of the design only on the sign-in screen: the form after a wrong password.
func briefParts() (schema.UIOutline, schema.UIRecipes, []schema.UIScreen) {
	outline, recipes, parts := joinParts()
	outline.Screens[2].States = []schema.OutlineState{{ID: "wrong", Name: "Wrong password", Kind: schema.StateError}}
	parts[2].States = []schema.ScreenState{{ID: "wrong", Prototype: `<main class="ds-page" data-width="narrow"><p>The password is wrong.</p></main>`}}
	return outline, recipes, parts
}

// What a person sees of a joined design holds what the outline decided (change ui-design-quality, spec §4.2, §7.1):
// each screen's brief and the name of its shell, each state's kind, and the shells once. A requirement is printed for
// a failure state only. Every published page holds the shell of its screen and the logo of each mode.
func TestTheBriefIsPublishedWithItsScreen(t *testing.T) {
	t.Parallel()
	outline, recipes, parts := briefParts()
	joined, err := joinUI(outline, recipes, parts, joinInput(t))
	if err != nil {
		t.Fatalf("joinUI() = %v", err)
	}
	out := publishedOf(t, joined)
	const linked = "[ui/login.wrong.html](ui/login.wrong.html)"
	for name, wants := range map[string][]string{
		"published ui.json": {`"first_read":"The albums of the family.","primary_action":"Open an album","density":"balanced","shell":"signed-in"`,
			`"kind":"failure"`, `"kind":"error"`, `"shells":[{"name":"signed-in","header":"`},
		"published ui.md": {"- First read: The albums of the family.\n- Primary action: Open an album\n- Density: balanced\n- Shell: signed-in\n",
			"- First read: The photo.\n- Primary action: none\n- Density: spacious\n- Shell: signed-in\n",
			"- First read: The two fields.\n- Primary action: Sign in\n- Density: compact\n- Shell: none\n",
			"- State: No albums (empty), failure, prototype [ui/home.empty.html](ui/home.empty.html)\n  - Requirement: An empty list says so.\n",
			"- State: Wrong password (wrong), error, prototype " + linked + "\n- Base components",
			"## Shells\n\n", "- signed-in: a header and a footer\n"},
		"gate file": {"  - first read: The albums of the family.\n  - primary action: Open an album\n  - density balanced, shell signed-in\n",
			"  - primary action: none\n  - density spacious, shell signed-in\n", "  - density compact, no shell\n",
			"  - state empty (No albums), failure, prototype ui/home.empty.html: An empty list says so.\n",
			"  - state wrong (Wrong password), error, prototype ui/login.wrong.html\n"},
		"served page": {"<li>First read: The albums of the family.</li><li>Primary action: Open an album</li><li>Density: balanced</li><li>Shell: signed-in</li>",
			"<li>Primary action: none</li><li>Density: spacious</li>", "<li>Density: compact</li><li>Shell: none</li>",
			"<h3>Failure state: No albums</h3>\n<p>The specification calls for it: An empty list says so.</p>",
			"<h3>Error state: Wrong password</h3>\n<p>A moment of the design only: no requirement of the specification names it.</p>"},
		"published ui/home.html": {"<body>\n<nav class=\"ds-nav\" data-variant=\"left\">", `<a href="home.html" aria-current="page">Albums</a><a href="viewer.html">A photo</a></nav>` + "\n<main class=\"ds-page\" data-component=\"photo-grid\">",
			"</main>\n<footer><p>Example Studio</p></footer>\n</body>",
			`src="logo/logo.svg" alt="Example Studio" data-logo="light"><img class="ds-image" src="logo/logo-dark.svg" alt="Example Studio" data-logo="dark">`},
		"published ui/home.empty.html":  {`<a href="home.html" aria-current="page">Albums</a>`, "\n<main class=\"ds-page\"><p>No albums yet.</p></main>\n<footer>"},
		"published ui/viewer.html":      {`<a href="home.html">Albums</a><a href="viewer.html" aria-current="page">A photo</a>`},
		"published ui/login.wrong.html": {"<body>\n<main class=\"ds-page\" data-width=\"narrow\"><p>The password is wrong.</p></main>\n</body>"},
		"published ui/recipes.css":      {`[data-logo="dark"] { display: none !important; }`},
		// The exported page holds every picture inside it: the logo of each mode too.
		"exported page": {"data-logo=&#34;light&#34;", "data-logo=&#34;dark&#34;", "Shell: signed-in", "<h3>Error state: Wrong password</h3>"},
	} {
		for _, want := range wants {
			if !strings.Contains(out[name], want) {
				t.Errorf("%s lacks %q:\n%s", name, want, out[name])
			}
		}
	}
	served := out["served page"]
	for name, count := range map[string]int{
		"published ui.json": strings.Count(out["published ui.json"], `"shells"`),
		"published ui.md":   strings.Count(out["published ui.md"], "Requirement:"),
		"gate file":         strings.Count(out["gate file"], "An empty list says so."),
		"served page":       strings.Count(served, "The specification calls for it"),
	} {
		if count != 1 {
			t.Errorf("%s holds the shells, or the requirement of the one failure state, %d times, want once", name, count)
		}
	}
	if login := out["published ui/login.html"]; strings.Contains(login, "ds-nav") || strings.Contains(login, "<footer") {
		t.Errorf("the page of a screen that names no shell holds one:\n%s", login)
	}
	if exported := out["exported page"]; strings.Contains(exported, "src=&#34;logo/") {
		t.Errorf("the exported page names a logo by its file, which it cannot load:\n%s", exported)
	}
	// The same on every screen: the brief comes before the prototype, so a wrong brief is rejected in words.
	if brief, stage := strings.Index(served, "First read: The albums"), strings.Index(served, `<div class="stage">`); brief < 0 || brief > stage {
		t.Error("the review page shows the brief after the prototype")
	}
	if got := out["plan input"]; !strings.Contains(got, "No albums") || strings.Contains(got, "Wrong password") {
		t.Errorf("the plan's input holds a state of the design only, or lacks the failure state:\n%s", got)
	}
}
