package uimeasure

import (
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
)

// fixturePages are the pages of testdata, the reference's fixtures (scripts/testdata/ui-measure of
// ouroboric-dev/ouroboric): two screens of a made-up Example Studio. home is clean. booking and its state full hold
// one fault for each rule, named in a comment beside it.
var fixturePages = []struct{ screen, state, file string }{
	{"home", "", "home.html"},
	{"booking", "", "booking.html"},
	{"booking", "full", "booking.full.html"},
}

// fixtureFaults is the reference's expectation table (scripts/tests/ygg-ui-measure.test.sh), for the rendered rules:
// each rule finds its fault once, home has none, and no page has another. Widths, an element and values are given
// where the reference's table gives them.
var fixtureFaults = []struct {
	screen, state, rule string
	widths              []int
	element             string
	values              map[int]float64
}{
	{screen: "booking", rule: RuleTouchesTheSide, widths: []int{390}, element: `<h2.bleed> "Pick a day"`},
	{screen: "booking", rule: RuleLowTarget, widths: []int{390, 1280}, element: `<button.ds-btn.small> "Hold"`, values: map[int]float64{390: 30, 1280: 30}},
	{screen: "booking", state: "full", rule: RuleWiderThanWindow, widths: []int{390}, element: `<div.fixed> "Monday to Friday, nine to five"`},
	{screen: "booking", state: "full", rule: RuleLongLine, widths: []int{1280}},
	{screen: "booking", state: "full", rule: RulePressablesTooNear, values: map[int]float64{390: 5}},
	{screen: "booking", state: "full", rule: RuleLowLink, values: map[int]float64{1280: 18}},
	{screen: "booking", state: "full", rule: RuleBlocksTouch, element: `<h2> "Waiting list" and <p> "We write to you when a"`},
}

// fixtureDraws are the names of the draws of the fixtures: each page at 390 and 1280 pixels in light mode, and at
// 390 in dark mode.
func fixtureDraws() []string {
	var names []string
	for _, p := range fixturePages {
		names = append(names, DrawName(p.screen, p.state, "light", 390), DrawName(p.screen, p.state, "light", 1280), DrawName(p.screen, p.state, "dark", 390))
	}
	return names
}

// checkFixtures holds the faults of the fixtures to the table, but for the rules in off, which the config switched off.
func checkFixtures(t *testing.T, faults []Fault, off ...string) {
	t.Helper()
	want := 0
	for _, row := range fixtureFaults {
		var got []Fault
		for _, f := range faults {
			if f.Screen == row.screen && f.State == row.state && f.Rule == row.rule {
				got = append(got, f)
			}
		}
		page := strings.TrimSuffix(row.screen+"."+row.state, ".")
		if slices.Contains(off, row.rule) {
			if len(got) != 0 {
				t.Errorf("%s: %s is off and found %+v", page, row.rule, got)
			}
			continue
		}
		want++
		if len(got) != 1 {
			t.Errorf("%s: %s is found %d times, want once: %+v", page, row.rule, len(got), got)
			continue
		}
		f := got[0]
		if row.widths != nil && !slices.Equal(f.Widths, row.widths) {
			t.Errorf("%s: %s is found at %v, want %v", page, row.rule, f.Widths, row.widths)
		}
		if row.element != "" && f.Element != row.element {
			t.Errorf("%s: %s names %s, want %s", page, row.rule, f.Element, row.element)
		}
		for width, value := range row.values {
			if got, ok := f.Values[width]; !ok || got != value {
				t.Errorf("%s: %s measures %v at %d (%v), want %v", page, row.rule, got, width, ok, value)
			}
		}
		if !slices.Equal(slices.Sorted(maps.Keys(f.Values)), f.Widths) {
			t.Errorf("%s: %s has the widths %v and values for %v", page, row.rule, f.Widths, slices.Sorted(maps.Keys(f.Values)))
		}
		if place := map[bool]Place{true: NoPlace, false: InMain}[row.rule == RuleWiderThanWindow]; f.Place != place {
			t.Errorf("%s: %s is of %q, want %q", page, row.rule, f.Place, place)
		}
	}
	// No page has a fault the table does not hold: the clean page has none.
	if len(faults) != want {
		t.Errorf("%d faults, want %d: %+v", len(faults), want, faults)
	}
}

// testdata/measure.json is what a real browser found in the fixtures with the embedded rules (the opt-in test of
// browser_test.go wrote one like it): the decoder, the merge and the reasons are held to the table without a browser.
func TestARecordedMeasureOfTheFixtures(t *testing.T) {
	in, err := os.Open("testdata/measure.json")
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	m, err := Decode(in, fixtureDraws())
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	faults := Merge(m.Draws)
	checkFixtures(t, faults)

	var booking []Fault
	for _, f := range faults {
		if f.Screen == "booking" {
			booking = append(booking, f)
		}
	}
	got := Reasons(booking)
	want := []string{
		`The screen booking at 390 px, touches-the-side: <h2.bleed> "Pick a day" touches the side of the window (needs 12)`,
		`The screen booking at 390 and 1280 px, low-target: <button.ds-btn.small> "Hold" is 30px high (target 44)`,
		`The state full of the screen booking at 390 px, wider-than-window: the page is 134px wider than the window; the widest is <div.fixed> "Monday to Friday, nine to five"`,
		`The state full of the screen booking at 1280 px, long-line: <p.wide> "Every session of this week is" has a line about 99 characters wide (limit 65)`,
		`The state full of the screen booking at 390 and 1280 px, pressables-too-near: <a.ds-link> "Directions" and <a.ds-link> "Parking" are 5px apart (needs 8)`,
		`The state full of the screen booking at 390 and 1280 px, low-link: <a.tiny> "Terms of booking" stands alone and is 18px high (needs 24)`,
		`The state full of the screen booking at 390 and 1280 px, blocks-touch: <h2> "Waiting list" and <p> "We write to you when a" are 0px apart (needs 4)`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("the reasons are\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// The fixtures name one made-up company and no other.
func TestTheFixturesAreOfExampleStudio(t *testing.T) {
	for _, p := range fixturePages {
		page, err := os.ReadFile("testdata/" + p.file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(page), "Example Studio") {
			t.Errorf("%s does not name Example Studio", p.file)
		}
	}
}
