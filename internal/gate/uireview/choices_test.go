package uireview

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/design"
)

// gallery is a UI design of two screens, built from the design fixture.
func gallery() schema.UI {
	return schema.UI{Title: "Gallery", Slug: "gallery", Summary: "A family sees its galleries.",
		Screens: []schema.Screen{
			{ID: "home", Address: "/", Name: "Home </script><script>alert(1)</script>", Purpose: "Lists the galleries.", Layout: "A grid.", Sections: []schema.Section{{Name: "Grid", Content: "Tiles."}},
				BaseComponents: []string{"image", "link"}, ProductComponents: []string{},
				Prototype: `<main class="ds-page"><img class="ds-image" data-variant="rounded" src="logo/logo.svg" alt="Logo"/><a class="ds-link" href="viewer.html">Open</a></main>`},
			{ID: "viewer", Address: "/photo/1", Name: "Viewer", States: []schema.State{{ID: "expired", Name: "Expired <b>link</b>", Requirement: "An expired link says so.", Prototype: `<main class="ds-page"><p>This link has expired.</p></main>`}}, Purpose: "Shows one photo.", Layout: "Centred.", Sections: []schema.Section{{Name: "Photo", Content: "The photo."}},
				BaseComponents: []string{"image"}, ProductComponents: []string{}, Prototype: `<main class="ds-page"><img class="ds-image" src="placeholder.svg" alt="Photo"/></main>`},
		},
		Flows: []schema.Flow{{From: "home", To: "viewer", Action: "Press a photo."}}, Components: []schema.Recipe{}}
}

func review(t *testing.T) Review {
	t.Helper()
	dir, err := filepath.Abs("../../../testdata/design-input")
	if err != nil {
		t.Fatal(err)
	}
	in, err := design.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return Review{Run: "20261205-100000-a1b2c3", Gate: "ui-gate", Round: 2, UI: gallery(), Input: in}
}

func choices(verdict, reason string, screens ...ScreenChoice) Choices {
	return Choices{Verdict: verdict, Reason: reason, Screens: screens}
}

var (
	okHome   = ScreenChoice{ID: "home", Verdict: Approve}
	okViewer = ScreenChoice{ID: "viewer", Verdict: Approve}
	noViewer = ScreenChoice{ID: "viewer", Verdict: Change, Reason: "Bigger arrows."}
)

// An approval becomes owner decisions, under ids that name the round; a change becomes a rejection's reason and no
// decision, so nothing asked of a superseded design binds the next one.
func TestChoicesBecomeADecisionsFile(t *testing.T) {
	d, err := Decisions(gallery(), 2, choices(Approve, "Good.", ScreenChoice{ID: "viewer", Verdict: Approve, Reason: "Keep it plain."}, okHome))
	if err != nil {
		t.Fatal(err)
	}
	want := []schema.Decision{
		{ID: "ui-r2-screens", Text: "Approved the UI design's screens as prototyped: home, viewer.\nGood."},
		{ID: "ui-r2-screen-viewer", Text: "Screen viewer, approved: Keep it plain."},
	}
	if d.Reason != "" || !slices.Equal(d.Decisions, want) {
		t.Errorf("approval = %+v", d)
	}
	d, err = Decisions(gallery(), 2, choices(Change, "", okHome, noViewer))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Decisions) != 0 || len(d.Answers) != 0 {
		t.Errorf("a rejection keeps decisions: %+v", d)
	}
	for _, w := range []string{"Screen viewer, change it: Bigger arrows.", "Approved as they are: home."} {
		if !strings.Contains(d.Reason, w) {
			t.Errorf("the reason lacks %q:\n%s", w, d.Reason)
		}
	}
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(schema.ContractDecisions, raw); err != nil {
		t.Error(err)
	}
}

func TestIncompleteOrContradictoryChoicesAreRefused(t *testing.T) {
	long := strings.Repeat("x", 4000)
	for name, c := range map[string]Choices{
		"no verdict":                      choices("", "", okHome, okViewer),
		"an unknown verdict":              choices("yes", "", okHome, okViewer),
		"a screen left undecided":         choices(Approve, "", okHome),
		"a screen twice":                  choices(Approve, "", okHome, okHome),
		"an unknown screen":               choices(Approve, "", okHome, okViewer, ScreenChoice{ID: "admin", Verdict: Approve}),
		"a screen with no verdict":        choices(Approve, "", okHome, ScreenChoice{ID: "viewer"}),
		"a change with no reason":         choices(Change, "", okHome, ScreenChoice{ID: "viewer", Verdict: Change, Reason: "  "}),
		"an approval over a change":       choices(Approve, "", okHome, noViewer),
		"sending back and saying nothing": choices(Change, "", okHome, okViewer),
		"reasons too long for the file":   choices(Change, long, okHome, noViewer, ScreenChoice{}),
		"a rejection too long":            choices(Change, long, okHome, ScreenChoice{ID: "viewer", Verdict: Change, Reason: long}),
		"an approval too long":            choices(Approve, long+long, okHome, okViewer),
	} {
		if d, err := Decisions(gallery(), 1, c); err == nil {
			t.Errorf("%s: Decisions() = %+v, want a refusal", name, d)
		}
	}
}
