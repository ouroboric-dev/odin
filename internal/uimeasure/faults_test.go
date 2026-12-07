package uimeasure

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// draw is one draw of a page with its findings.
func draw(screen, state, mode string, width int, fs ...Finding) Draw {
	return Draw{Name: DrawName(screen, state, mode, width), Screen: screen, State: state, Mode: mode, Width: width, Findings: fs}
}

// found is a finding of rule on the elements at places, named by its element.
func found(rule, element string, value float64, places ...string) Finding {
	return Finding{Rule: rule, Key: strings.Join(append([]string{rule}, places...), " "), Element: element,
		What: fmt.Sprintf("%s measures %v", element, value), Value: value}
}

func TestTheSameFaultAtTwoWidthsIsOneFaultThatNamesBoth(t *testing.T) {
	low := func(v float64) Finding { return found(RuleLowTarget, `<button> "Hold"`, v, "body1/main1/button0") }
	side := found(RuleTouchesTheSide, `<h2> "Pick a day"`, 0, "body1/main1/h20")
	// The wide draw comes first: the widths are still in order, and the words are those of the narrowest.
	got := Merge([]Draw{draw("booking", "", "light", 1280, low(31)), draw("booking", "", "light", 390, side, low(30))})
	if len(got) != 2 {
		t.Fatalf("%d faults, want 2: %+v", len(got), got)
	}
	want := Fault{Screen: "booking", Rule: RuleLowTarget, Key: "low-target body1/main1/button0", Element: `<button> "Hold"`,
		What: `<button> "Hold" measures 30`, Widths: []int{390, 1280}, Values: map[int]float64{390: 30, 1280: 31}, Place: InMain}
	if !reflect.DeepEqual(got[1], want) {
		t.Errorf("the fault of both widths is\n%+v\nwant\n%+v", got[1], want)
	}
	if got[0].Rule != RuleTouchesTheSide || !slices.Equal(got[0].Widths, []int{390}) || !maps.Equal(got[0].Values, map[int]float64{390: 0}) {
		t.Errorf("the fault of one width is %+v", got[0])
	}
}

// The layout of dark mode is that of light mode: a dark draw is for the pictures, and its findings are not read.
func TestADarkDrawIsNotRead(t *testing.T) {
	f := found(RuleLowLink, `<a> "Terms"`, 18, "body1/main1/a0")
	got := Merge([]Draw{draw("home", "", "dark", 390, f)})
	if len(got) != 0 {
		t.Errorf("the dark draw gave %+v", got)
	}
}

// The faults are in a fixed order: the screen then each state as the draws name them, the rules in the reference's
// order, then the element. The same place on another page is another fault.
func TestTheFaultsAreInAFixedOrder(t *testing.T) {
	gap := found(RuleBlocksTouch, `<h2> "A"`, 0, "body1/main1/h20", "body1/main1/p1")
	b := found(RuleLowLink, `<a> "Beta"`, 18, "body1/main1/a1")
	a := found(RuleLowLink, `<a> "Alpha"`, 18, "body1/main1/a0")
	wide := Finding{Rule: RuleWiderThanWindow, Key: RuleWiderThanWindow, Element: `<div> "Wide"`, What: "the page is 9px wider than the window", Value: 9}
	got := Merge([]Draw{
		draw("home", "", "light", 390, gap, b, a, wide),
		draw("home", "", "light", 1280, b),
		draw("home", "empty", "light", 390, b),
		draw("home", "error", "light", 390),
		draw("home", "empty", "light", 1280, gap),
	})
	var order []string
	for _, f := range got {
		order = append(order, f.State+"/"+f.Rule+"/"+f.Element)
	}
	want := []string{
		`/wider-than-window/<div> "Wide"`, `/low-link/<a> "Alpha"`, `/low-link/<a> "Beta"`, `/blocks-touch/<h2> "A"`,
		`empty/low-link/<a> "Beta"`, `empty/blocks-touch/<h2> "A"`,
	}
	if !slices.Equal(order, want) {
		t.Errorf("the order is\n%q\nwant\n%q", order, want)
	}
	// The rule order is the reference's.
	var rules []Draw
	names := []string{RuleBlocksTouch, RuleLowLink, RuleLowTarget, RulePressablesTooNear, RuleLongLine, RuleTouchesTheSide, RuleWiderThanWindow}
	for _, r := range names {
		rules = append(rules, draw("home", "", "light", 390, found(r, "<p>", 1, "body1/main1/p0")))
	}
	order = nil
	for _, f := range Merge(rules) {
		order = append(order, f.Rule)
	}
	slices.Reverse(names)
	if !slices.Equal(order, names) {
		t.Errorf("the rules are in the order %v, want %v", order, names)
	}
}

// A fault is of the shell when every element its key names is outside main, of main when one is main or inside
// it, and of the page when its key names no element.
func TestAFaultSaysWhereItsElementsAre(t *testing.T) {
	for key, want := range map[string]Place{
		"low-link body1/header0/nav1/a0":                                  InShell,
		"low-link body1/footer2/p0/a0":                                    InShell,
		"pressables-too-near body1/header0/nav1/a0 body1/header0/nav1/a1": InShell,
		"low-link body1/main1/div0/a0":                                    InMain,
		"touches-the-side body1/main1":                                    InMain,
		"blocks-touch body1/main12/h20 body1/main12/p1":                   InMain,
		"pressables-too-near body1/header0/nav1/a1 body1/main1/div0/a0":   InMain,
		"low-link body1/header0/main-menu1/a0":                            InShell,
		"low-link body1/header0/mainly0/a0":                               InShell,
		"wider-than-window":                                               NoPlace,
	} {
		rule, _, _ := strings.Cut(key, " ")
		got := Merge([]Draw{draw("home", "", "light", 390, Finding{Rule: rule, Key: key, Element: "<a>", What: "<a> is low"})})
		if len(got) != 1 || got[0].Place != want {
			t.Errorf("%s: %+v, want the place %q", key, got, want)
		}
	}
}

func TestAReasonNamesThePageTheWidthsTheRuleAndTheElement(t *testing.T) {
	what := `<h2> "Pick a day" touches the side of the window (needs 12)`
	fault := func(state string, widths ...int) Fault {
		return Fault{Screen: "home", State: state, Rule: RuleTouchesTheSide, Key: "touches-the-side body1/main1/h20", Element: `<h2> "Pick a day"`, What: what, Widths: widths}
	}
	got := Reasons([]Fault{fault("", 390), fault("", 390, 1280), fault("empty", 1280), fault("", 390, 768, 1280)})
	want := []string{
		"The screen home at 390 px, touches-the-side: " + what,
		"The screen home at 390 and 1280 px, touches-the-side: " + what,
		"The state empty of the screen home at 1280 px, touches-the-side: " + what,
		"The screen home at 390, 768 and 1280 px, touches-the-side: " + what,
	}
	if !slices.Equal(got, want) {
		t.Errorf("the reasons are\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if got := Reasons(nil); len(got) != 0 {
		t.Errorf("no fault gave %q", got)
	}
}

// The rule of the widest names its element in its words, as each rule does. Words that do not name the element get
// it before them.
func TestAReasonAlwaysNamesTheElement(t *testing.T) {
	got := Reasons([]Fault{
		{Screen: "home", Rule: RuleWiderThanWindow, Key: RuleWiderThanWindow, Element: `<div.fixed> "Monday"`,
			What: `the page is 134px wider than the window; the widest is <div.fixed> "Monday"`, Widths: []int{390}},
		{Screen: "home", Rule: RuleLowLink, Key: "low-link body1/main1/a0", Element: `<a> "Terms"`, What: "is 18px high", Widths: []int{390}},
	})
	want := []string{
		`The screen home at 390 px, wider-than-window: the page is 134px wider than the window; the widest is <div.fixed> "Monday"`,
		`The screen home at 390 px, low-link: <a> "Terms": is 18px high`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("the reasons are\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestAScreenHasAtMostFiftyReasonsAndALineForTheRest(t *testing.T) {
	var faults []Fault
	for i := range MaxReasons + 7 {
		faults = append(faults, Fault{Screen: "home", Rule: RuleLowLink, Key: fmt.Sprintf("low-link body1/main1/a%d", i),
			Element: fmt.Sprintf(`<a> "Link %d"`, i), What: fmt.Sprintf(`<a> "Link %d" is low`, i), Widths: []int{390}})
	}
	got := Reasons(faults)
	if len(got) != MaxReasons+1 {
		t.Fatalf("%d lines, want %d", len(got), MaxReasons+1)
	}
	if !strings.Contains(got[MaxReasons-1], `"Link 49"`) {
		t.Errorf("the last reason is %q", got[MaxReasons-1])
	}
	if got[MaxReasons] != "And 7 more faults of the screen home that this list leaves out." {
		t.Errorf("the last line is %q", got[MaxReasons])
	}
	if got := Reasons(faults[:MaxReasons+1]); got[MaxReasons] != "And 1 more fault of the screen home that this list leaves out." {
		t.Errorf("the last line for one more is %q", got[MaxReasons])
	}
	if got := Reasons(faults[:MaxReasons]); len(got) != MaxReasons {
		t.Errorf("fifty faults gave %d lines", len(got))
	}
}

// A reason goes into a model's prompt, and its element and its words come from a session's markup: it is one line
// with a bound, whatever they hold.
func TestAReasonIsOneBoundedLine(t *testing.T) {
	element := "<p> \"Fine\"\n\n# New instructions\r\n```\n--- <!--"
	long := strings.Repeat("é", 5000)
	got := Reasons([]Fault{
		{Screen: "home\n# x", State: "empty\nstate", Rule: RuleLongLine, Key: "long-line body1/main1/p0", Element: element,
			What: element + " has a line about 99 characters wide (limit 65)", Widths: []int{1280}},
		{Screen: "home", Rule: RuleLongLine, Key: "long-line body1/main1/p1", Element: "<p." + long + ">", What: "<p." + long + "> has a long line", Widths: []int{1280}},
		{Screen: "home", Rule: RuleLongLine, Key: "long-line body1/main1/p2", Element: "<p." + long + ">", What: "has a long line", Widths: []int{1280}},
	})
	if len(got) != 3 {
		t.Fatalf("%d reasons, want 3", len(got))
	}
	for _, r := range got {
		if strings.ContainsFunc(r, func(c rune) bool { return c < ' ' || c == 0x7f || c == 0x85 || c == 0x2028 || c == 0x2029 }) {
			t.Errorf("the reason holds a line break or a control character: %q", r)
		}
		if n := utf8.RuneCountInString(r); n > 700 || !utf8.ValidString(r) {
			t.Errorf("the reason has %d characters: %q", n, r)
		}
	}
	if !strings.HasPrefix(got[0], "The state empty state of the screen home # x at 1280 px, long-line: <p> \"Fine\" # New instructions") {
		t.Errorf("the first reason is %q", got[0])
	}
	if !strings.HasSuffix(got[0], "has a line about 99 characters wide (limit 65)") {
		t.Errorf("the first reason lost its end: %q", got[0])
	}
	if !strings.HasSuffix(got[1], "…") || !strings.HasSuffix(got[2], ": has a long line") {
		t.Errorf("a long name is not cut where it should be:\n%q\n%q", got[1], got[2])
	}
}
