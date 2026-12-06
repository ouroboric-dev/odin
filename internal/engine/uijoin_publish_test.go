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
	link := `<a class="ds-link" data-variant="colour" href="home.html">Back</a>`
	return schema.UI{Title: "Example Studio", Slug: "example-studio", Summary: "Albums.",
		Screens: []schema.Screen{
			{ID: "home", Name: "Home", Address: "/", Purpose: "Lists the albums.", Layout: "A grid.", Sections: []schema.Section{{Name: "Grid", Content: "Tiles."}},
				BaseComponents: []string{"navigation", "image"}, ProductComponents: []string{"photo-grid"}, Prototype: joinHomeBody,
				States: []schema.State{{ID: "empty", Name: "No albums", Requirement: "An empty list says so.", Prototype: "<p>No albums yet.</p>"}}},
			{ID: "viewer", Name: "Viewer", Address: "/photo/1", Purpose: "Shows one photo.", Layout: "Centred.", Sections: []schema.Section{{Name: "Photo", Content: "The photo."}},
				BaseComponents: []string{"link"}, ProductComponents: []string{}, Prototype: link},
			{ID: "login", Name: "Sign in", Address: "/login", Purpose: "Signs a visitor in.", Layout: "A form.", Sections: []schema.Section{{Name: "Form", Content: "Fields."}},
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
	out["served page"], out["exported page"] = pagesOf(t, project, id)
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
