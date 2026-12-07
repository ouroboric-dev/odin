package engine

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/design"
)

// The join of the UI design stage (change ui-design-per-screen, UI-D03): an outline, its recipes and one answer for
// each screen become the ygg.ui/v1 that one session would have given.

func joinInput(t *testing.T) *design.Input {
	t.Helper()
	in, err := design.Load("../../testdata/design-input")
	if err != nil {
		t.Fatal(err)
	}
	return in
}

// The shell of the screens a signed-in person sees: the logo and the navigation, then the footer.
const (
	joinHeader = `<nav class="ds-nav" data-variant="left"><img class="ds-image" src="logo/logo.svg" alt="Example Studio"/><a href="home.html">Albums</a><a href="viewer.html">A photo</a></nav>`
	joinFooter = `<footer><p>Example Studio</p></footer>`
)

// The prototypes of the join: each is one main, the page frame, and holds no navigation, which is the shell's.
const (
	joinEmpty = `<main class="ds-page"><p>No albums yet.</p></main>`
	joinBack  = `<main class="ds-page"><a class="ds-link" data-variant="colour" href="home.html">Back</a></main>`
)

const joinHomeBody = `<main class="ds-page" data-component="photo-grid"><figure data-part="tile"><img class="ds-image" data-variant="rounded" src="placeholder.svg" alt="A sample photo"/></figure></main>`

// joinParts is an outline of Example Studio with three screens, its recipes, and the answer of each screen.
func joinParts() (schema.UIOutline, schema.UIRecipes, []schema.UIScreen) {
	outline := schema.UIOutline{Title: "Example Studio", Slug: "example-studio", Summary: "Albums.",
		Shells: []schema.Shell{{Name: "signed-in", Header: joinHeader, Footer: joinFooter}},
		Screens: []schema.OutlineScreen{
			{ID: "home", Name: "Home", Address: "/", Purpose: "Lists the albums.", FirstRead: "The albums of the family.", PrimaryAction: "Open an album",
				Density: "balanced", Shell: "signed-in", Components: []string{"photo-grid"},
				States: []schema.OutlineState{{ID: "empty", Name: "No albums", Kind: schema.StateFailure, Requirement: "An empty list says so."}}},
			{ID: "viewer", Name: "Viewer", Address: "/photo/1", Purpose: "Shows one photo.", FirstRead: "The photo.", Density: "spacious", Shell: "signed-in",
				Components: []string{}},
			{ID: "login", Name: "Sign in", Address: "/login", Purpose: "Signs a visitor in.", FirstRead: "The two fields.", PrimaryAction: "Sign in",
				Density: "compact", Components: []string{}},
		},
		Flows: []schema.Flow{
			{From: "home", To: "viewer", Action: "Press a photo."},
			{From: "login", To: "home", Action: "Sign in."},
		},
		Components: []schema.OutlineComp{{Name: "photo-grid", Purpose: "The photos."}},
	}
	recipes := schema.UIRecipes{Components: []schema.Recipe{{Name: "photo-grid", Purpose: "The photos.", Parts: []schema.RecipePart{
		{Part: "root", State: "base", Tokens: []schema.TokenStyle{{Property: "gap", Tokens: []string{"--space-2"}}}, Layout: []schema.Layout{{Property: "display", Value: "grid"}}},
		{Part: "tile", State: "hover", Tokens: []schema.TokenStyle{{Property: "box-shadow", Tokens: []string{"--shadow-card"}}}, Layout: []schema.Layout{}},
	}}}}
	link := joinBack
	parts := []schema.UIScreen{
		{ID: "home", Layout: "A grid.", Sections: []schema.Section{{Name: "Grid", Content: "Tiles."}}, BaseComponents: []string{"navigation", "image"},
			ProductComponents: []string{"photo-grid"}, Prototype: joinHomeBody, States: []schema.ScreenState{{ID: "empty", Prototype: joinEmpty}}},
		{ID: "viewer", Layout: "Centred.", Sections: []schema.Section{{Name: "Photo", Content: "The photo."}}, BaseComponents: []string{"link"},
			ProductComponents: []string{}, Prototype: link},
		{ID: "login", Layout: "A form.", Sections: []schema.Section{{Name: "Form", Content: "Fields."}}, BaseComponents: []string{"link"},
			ProductComponents: []string{}, Prototype: link, Notes: []string{"the login note"}},
	}
	return outline, recipes, parts
}

func TestTheSamePartsInAnyOrderGiveTheSameDesign(t *testing.T) {
	t.Parallel()
	in := joinInput(t)
	outline, recipes, parts := joinParts()
	want, err := joinUI(outline, recipes, parts, in)
	if err != nil {
		t.Fatalf("joinUI() = %v", err)
	}
	if err := want.Check(); err != nil {
		t.Errorf("the joined design fails its own contract: %v", err)
	}
	var ids []string
	for _, s := range want.Screens {
		ids = append(ids, s.ID)
	}
	if !slices.Equal(ids, []string{"home", "viewer", "login"}) {
		t.Errorf("screens = %v, want the outline's order", ids)
	}
	home := want.Screens[0]
	if home.Name != "Home" || home.Address != "/" || home.Purpose != "Lists the albums." || home.Layout != "A grid." || len(home.States) != 1 ||
		home.States[0].Requirement != "An empty list says so." || home.States[0].Prototype != joinEmpty {
		t.Errorf("home = %+v, want the outline's fields and the session's", home)
	}
	if want.Title != "Example Studio" || want.Slug != "example-studio" || len(want.Components) != 1 || len(want.Flows) != 2 {
		t.Errorf("design = %+v, want the outline's title, slug and flows and the recipes", want)
	}
	// The brief, the name of the shell and the kind of each state are the outline's, and the shells are held once.
	if home.FirstRead != "The albums of the family." || home.PrimaryAction != "Open an album" || home.Density != "balanced" || home.Shell != "signed-in" ||
		home.States[0].Kind != schema.StateFailure {
		t.Errorf("home = %+v, want the outline's brief, shell and kind of state", home)
	}
	if login := want.Screens[2]; login.FirstRead != "The two fields." || login.Density != "compact" || login.Shell != "" {
		t.Errorf("login = %+v, want the outline's brief and no shell", login)
	}
	if !reflect.DeepEqual(want.Shells, outline.Shells) || len(want.Shells) != 1 {
		t.Errorf("shells = %+v, want the outline's", want.Shells)
	}
	wantJSON, _ := json.Marshal(want)
	for _, order := range [][]int{{2, 1, 0}, {1, 2, 0}, {0, 2, 1}} {
		shuffled := make([]schema.UIScreen, len(parts))
		for i, j := range order {
			shuffled[i] = parts[j]
		}
		got, err := joinUI(outline, recipes, shuffled, in)
		if err != nil {
			t.Fatalf("joinUI(order %v) = %v", order, err)
		}
		if gotJSON, _ := json.Marshal(got); string(gotJSON) != string(wantJSON) || !reflect.DeepEqual(got, want) {
			t.Errorf("order %v gave another design:\n%s\nwant\n%s", order, gotJSON, wantJSON)
		}
	}
}

func TestAFailingPartIsNamedByItsScreen(t *testing.T) {
	t.Parallel()
	in := joinInput(t)
	for _, tc := range []struct {
		name    string
		change  func(*schema.UIOutline, *schema.UIRecipes, *[]schema.UIScreen)
		screens []string // the screens the join names, none for the whole design
		rule    string
	}{
		{"a script in a prototype", func(_ *schema.UIOutline, _ *schema.UIRecipes, p *[]schema.UIScreen) {
			(*p)[1].Prototype = `<main class="ds-page"><script>alert(1)</script></main>`
		}, []string{"viewer"}, "script"},
		{"a script in a state's prototype", func(_ *schema.UIOutline, _ *schema.UIRecipes, p *[]schema.UIScreen) {
			(*p)[0].States[0].Prototype = `<main class="ds-page"><p style="color:red">x</p></main>`
		}, []string{"home"}, "style"},
		{"a screen with no answer", func(_ *schema.UIOutline, _ *schema.UIRecipes, p *[]schema.UIScreen) {
			*p = (*p)[:2]
		}, []string{"login"}, "no answer"},
		{"an answer for a screen the outline lacks", func(_ *schema.UIOutline, _ *schema.UIRecipes, p *[]schema.UIScreen) {
			(*p)[2].ID = "settings"
		}, []string{"login", "settings"}, "outline"},
		{"two answers for one screen", func(_ *schema.UIOutline, _ *schema.UIRecipes, p *[]schema.UIScreen) {
			*p = append(*p, (*p)[1])
		}, []string{"viewer"}, "twice"},
		{"a state the outline lacks", func(_ *schema.UIOutline, _ *schema.UIRecipes, p *[]schema.UIScreen) {
			(*p)[0].States[0].ID = "offline"
		}, []string{"home"}, "empty"},
		{"a state with no prototype", func(_ *schema.UIOutline, _ *schema.UIRecipes, p *[]schema.UIScreen) {
			(*p)[0].States = nil
		}, []string{"home"}, "empty"},
		{"a product component the outline does not give the screen", func(_ *schema.UIOutline, _ *schema.UIRecipes, p *[]schema.UIScreen) {
			(*p)[1].ProductComponents = []string{"photo-grid"}
		}, []string{"viewer"}, "photo-grid"},
		{"a blocked screen", func(_ *schema.UIOutline, _ *schema.UIRecipes, p *[]schema.UIScreen) {
			(*p)[1] = schema.UIScreen{ID: "viewer", Blocked: &schemaBlocked}
		}, []string{"viewer"}, "blocked"},
		{"a component with no recipe", func(_ *schema.UIOutline, r *schema.UIRecipes, _ *[]schema.UIScreen) {
			r.Components = nil
		}, nil, "photo-grid"},
		{"a recipe of no component", func(_ *schema.UIOutline, r *schema.UIRecipes, _ *[]schema.UIScreen) {
			r.Components = append(r.Components, schema.Recipe{Name: "extra", Purpose: "More.", Parts: r.Components[0].Parts})
		}, nil, "extra"},
		{"a recipe that leaves the tokens", func(_ *schema.UIOutline, r *schema.UIRecipes, _ *[]schema.UIScreen) {
			r.Components[0].Parts[0].Tokens[0].Tokens = []string{"--space-99"}
		}, nil, "--space-99"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			outline, recipes, parts := joinParts()
			recipes.Components = slices.Clone(recipes.Components)
			recipes.Components[0].Parts = slices.Clone(recipes.Components[0].Parts)
			recipes.Components[0].Parts[0].Tokens = slices.Clone(recipes.Components[0].Parts[0].Tokens)
			parts[0].States = slices.Clone(parts[0].States)
			tc.change(&outline, &recipes, &parts)
			_, err := joinUI(outline, recipes, parts, in)
			var je *joinError
			if !errors.As(err, &je) {
				t.Fatalf("joinUI() = %v, want a *joinError", err)
			}
			if got := je.screens(); !slices.Equal(got, tc.screens) {
				t.Errorf("screens named = %v, want %v (%v)", got, tc.screens, err)
			}
			if !strings.Contains(err.Error(), tc.rule) {
				t.Errorf("error = %q, want the rule %q", err, tc.rule)
			}
			for _, s := range tc.screens {
				if !strings.Contains(err.Error(), "screen "+s) {
					t.Errorf("error = %q, want it to name screen %s", err, s)
				}
			}
		})
	}
}

// A flow to a screen the project already has (#existing-<id>) is the outline's; ygg.ui/v1 holds flows between its own
// screens only, so the join leaves the flow out and says so in the notes, in the outline's order.
func TestAFlowToAnExistingScreenIsLeftOutAndNoted(t *testing.T) {
	t.Parallel()
	outline, recipes, parts := joinParts()
	outline.Flows = append(outline.Flows, schema.Flow{From: "home", To: "#existing-account", Action: "Open the account."})
	outline.Notes = []string{"the outline note"}
	recipes.Notes = []string{"the recipes note"}
	u, err := joinUI(outline, recipes, parts, joinInput(t))
	if err != nil {
		t.Fatalf("joinUI() = %v", err)
	}
	if len(u.Flows) != 2 {
		t.Errorf("flows = %v, want the two between the outline's screens", u.Flows)
	}
	if len(u.Notes) != 4 || u.Notes[0] != "the outline note" || u.Notes[1] != "the recipes note" || u.Notes[2] != "the login note" ||
		!strings.Contains(u.Notes[3], "#existing-account") {
		t.Errorf("notes = %q, want the outline's, the recipes', the screens' in order and one for the flow left out", u.Notes)
	}
}

var schemaBlocked = gungnir.Blocked{Reason: "no way to tell"}
