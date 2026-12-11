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

// One screen's answer becomes its screen of the design without the other screens (change ui-design-quality, spec
// §4.2): the fanout reads an answer when it comes. The screen is the one the join of every answer holds.
func TestOneScreenJoinsWithoutTheOthers(t *testing.T) {
	t.Parallel()
	outline, recipes, parts := briefParts()
	whole, err := joinUI(outline, recipes, parts, joinInput(t))
	if err != nil {
		t.Fatalf("joinUI() = %v", err)
	}
	for i, p := range parts {
		got, rules := joinScreen(outline, p.ID, p)
		if len(rules) != 0 || !reflect.DeepEqual(got, whole.Screens[i]) {
			t.Errorf("joinScreen(%s) = %+v, %q; want the screen of the joined design, %+v", p.ID, got, rules, whole.Screens[i])
		}
	}
	// The brief, the name of the shell and the kind of each state are the outline's.
	if home, _ := joinScreen(outline, "home", parts[0]); home.FirstRead != "The albums of the family." || home.Shell != "signed-in" || len(home.States) != 1 ||
		home.States[0].Kind != schema.StateFailure || home.States[0].Prototype != joinEmpty {
		t.Errorf("home = %+v, want the outline's brief, shell and kind of state with the session's prototypes", home)
	}
	// An answer that does not fit its screen of the outline is no screen, and the rules say why.
	for name, tc := range map[string]struct {
		id     string
		change func(*schema.UIScreen)
		rule   string
	}{
		"a state the outline lacks":   {"home", func(p *schema.UIScreen) { p.States = []schema.ScreenState{{ID: "offline", Prototype: joinEmpty}} }, "the state offline is not a state of the outline"},
		"a state with no prototype":   {"home", func(p *schema.UIScreen) { p.States = nil }, "the state empty of the outline has no prototype"},
		"a component not given":       {"viewer", func(p *schema.UIScreen) { p.ProductComponents = []string{"photo-grid"} }, "the screen uses photo-grid, which the outline does not give it"},
		"a state used twice":          {"home", func(p *schema.UIScreen) { p.States = append(p.States, p.States[0]) }, "the state empty is used twice"},
		"a blocked session":           {"viewer", func(p *schema.UIScreen) { *p = schema.UIScreen{ID: "viewer", Blocked: &schemaBlocked} }, "the session is blocked: no way to tell"},
		"a screen the outline lacks":  {"settings", func(*schema.UIScreen) {}, "the screen settings is not in the outline"},
		"an answer for another one":   {"viewer", func(p *schema.UIScreen) { p.ID = "login" }, `the answer is for the screen "login"`},
		"an answer with no id at all": {"viewer", func(p *schema.UIScreen) { p.ID = "" }, `the answer is for the screen ""`},
	} {
		outline, _, parts := joinParts()
		p := parts[max(0, slices.IndexFunc(parts, func(p schema.UIScreen) bool { return p.ID == tc.id }))]
		p.States = slices.Clone(p.States)
		tc.change(&p)
		got, rules := joinScreen(outline, tc.id, p)
		if !strings.Contains(strings.Join(rules, "\n"), tc.rule) || !reflect.DeepEqual(got, schema.Screen{}) {
			t.Errorf("%s: joinScreen() = %+v, %q; want no screen and the rule %q", name, got, rules, tc.rule)
		}
	}
}

// The structure check of one screen's answer is what the join does to that screen alone: the fit with the outline,
// then the prototypes against the design input. It says of the screen what the join said of it, in the same words,
// so the session reads the same reasons whichever refused its answer.
func TestTheStructureCheckOfAScreenSaysWhatTheJoinSays(t *testing.T) {
	t.Parallel()
	in := joinInput(t)
	outline, recipes, parts := briefParts()
	whole, err := joinUI(outline, recipes, parts, in)
	if err != nil {
		t.Fatalf("joinUI() = %v", err)
	}
	for i, p := range parts {
		got, refused := checkStructure(outline, recipes, in, p.ID, p)
		if refused != nil || !reflect.DeepEqual(got, whole.Screens[i]) {
			t.Errorf("checkStructure(%s) = %+v, %v; want the screen of the joined design", p.ID, got, refused)
		}
	}
	for name, tc := range map[string]struct {
		screen int
		change func(*schema.UIScreen)
		rule   string
	}{
		"a script in a prototype": {1, func(p *schema.UIScreen) { p.Prototype = `<main class="ds-page"><script>alert(1)</script></main>` }, "/screens/1/prototype: "},
		"a style in a state's prototype": {0, func(p *schema.UIScreen) {
			p.States[0].Prototype = `<main class="ds-page"><p style="color:red">x</p></main>`
		}, "/screens/0/states/0/prototype: "},
		"a link to no screen": {2, func(p *schema.UIScreen) {
			p.Prototype = `<main class="ds-page"><a class="ds-link" href="cart.html">Cart</a></main>`
		}, "/screens/2/prototype: "},
		"a listed component not shown":    {0, func(p *schema.UIScreen) { p.Prototype = joinEmpty }, "/screens/0/prototype: the page does not show photo-grid"},
		"a state the outline lacks":       {0, func(p *schema.UIScreen) { p.States[0].ID = "offline" }, "the state offline is not a state of the outline"},
		"a state with no prototype":       {0, func(p *schema.UIScreen) { p.States = nil }, "the state empty of the outline has no prototype"},
		"a component the outline did not": {1, func(p *schema.UIScreen) { p.ProductComponents = []string{"photo-grid"} }, "which the outline does not give it"},
		"a prototype and its fit at once": {0, func(p *schema.UIScreen) { p.States, p.Prototype = nil, `<main><script>x</script></main>` }, "the state empty of the outline has no prototype"},
	} {
		outline, recipes, parts := joinParts()
		parts[0].States = slices.Clone(parts[0].States)
		tc.change(&parts[tc.screen])
		id := outline.Screens[tc.screen].ID
		_, err := joinUI(outline, recipes, parts, in)
		var je *joinError
		if !errors.As(err, &je) || !slices.Equal(je.screens(), []string{id}) {
			t.Fatalf("%s: joinUI() = %v, want it to refuse the screen %s alone", name, err, id)
		}
		got, refused := checkStructure(outline, recipes, in, id, parts[tc.screen])
		if refused == nil || !reflect.DeepEqual(got, schema.Screen{}) {
			t.Errorf("%s: checkStructure() = %+v, %v; want the answer refused", name, got, refused)
			continue
		}
		if got, want := joinReason(refused, id), joinReason(je, id); got != want || !strings.Contains(got, tc.rule) {
			t.Errorf("%s: the structure check says\n%s\nwant the words of the join, with %q:\n%s", name, got, tc.rule, want)
		}
		if refused.Error() != je.Error() {
			t.Errorf("%s: the refusal reads %q, want the join's %q", name, refused, je)
		}
	}
	// A link may go to a screen of the outline whose answer has not come: the check of one screen needs no other.
	if _, refused := checkStructure(outline, recipes, in, "login", parts[2]); refused != nil {
		t.Errorf("the sign-in screen, which links to the home, is refused with no other answer: %v", refused)
	}
	// A problem of the recipes is not the screen's: the join says it of the whole design.
	broken := recipes
	broken.Components = nil
	if _, refused := checkStructure(outline, broken, in, "viewer", parts[1]); refused != nil {
		t.Errorf("the viewer is refused for the recipes: %v", refused)
	}
}

// A joined design always holds its flows, which ygg.ui/v1 requires: an empty list when the outline has none, or only
// flows to screens the project already has, as a one-screen product's outline does.
func TestADesignWithNoFlowOfItsOwnJoinsToAValidDocument(t *testing.T) {
	t.Parallel()
	for name, flows := range map[string][]schema.Flow{
		"no flow":                     {},
		"only flows to existing ones": {{From: "home", To: "#existing-account", Action: "Open the account."}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			outline, recipes, parts := joinParts()
			outline.Flows = flows
			u, err := joinUI(outline, recipes, parts, joinInput(t))
			if err != nil {
				t.Fatalf("joinUI() = %v", err)
			}
			raw, err := json.Marshal(u)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := schema.Decode[schema.UI](schema.ContractUI, raw); err != nil {
				t.Errorf("the joined design is not a valid ygg.ui/v1: %v", err)
			}
			if !strings.Contains(string(raw), `"flows":[]`) {
				t.Errorf("the joined design holds no empty list of flows: %s", raw)
			}
		})
	}
}
