package uimeasure

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/ouroboric-dev/odin/internal/mdsafe"
)

// Place is where the elements a fault names are in the page, read from its key.
type Place string

const (
	// InMain: at least one element the fault names is main or inside it. The screen's prototype holds it.
	InMain Place = "main"
	// InShell: every element the fault names is outside main: in the header or the footer Odin wrote around the
	// prototype, from the outline's shell.
	InShell Place = "shell"
	// NoPlace: the key names no element, so it cannot tell. It is so for wider-than-window, a fault of the page as a
	// whole: its element, the widest, is named in words only.
	NoPlace Place = "page"
)

// Fault is one fault of one page, named once for all the widths it shows at. The page is a screen's, its own or a
// state's, or the page of a shell drawn alone: then Shell names the shell, and Screen and State are empty.
type Fault struct {
	Screen  string
	State   string          // "" is the screen's own page
	Shell   string          // the shell whose own page shows the fault; "" for a page of a screen
	Rule    string          // one of the rendered rules
	Key     string          // the rule and the place of its elements: what makes it the same fault at another width
	Element string          // the elements' names, as the function wrote them at the narrowest width
	What    string          // the fault in words, as the function wrote them at the narrowest width
	Widths  []int           // the widths that show it, the narrowest first
	Values  map[int]float64 // what was measured, at each width
	Place   Place           // whether its elements are of main, of the shell, or not named by the key
}

// MaxReasons is the most reasons of one screen. A line after them says how many more there are.
const MaxReasons = 50

// mainStep is a step of a place that is a main element: the function writes a step as the tag and the element's
// index among its siblings.
var mainStep = regexp.MustCompile(`^main[0-9]+$`)

// placeOf reads where the elements of a key are. A key is the rule and then, for each element, its path from body:
// steps of a tag and an index, joined by "/". An element is of main when a step of its path is main. A page with no
// main has none, so each of its faults reads as of the shell: Odin writes a page with one main.
func placeOf(key string) Place {
	places := strings.Fields(key)
	if len(places) < 2 {
		return NoPlace
	}
	for _, place := range places[1:] {
		if slices.ContainsFunc(strings.Split(place, "/"), mainStep.MatchString) {
			return InMain
		}
	}
	return InShell
}

// Merge is the faults of the draws of one screen, its own page and each state's, or of one shell drawn alone: a fault is the same at another
// width of its page when its key is the same, and is then one fault that names both widths. The same key on
// another page is another fault. Only the draws of light mode are read: the layout of dark mode is that of light
// mode, and its draw is for the pictures. The order is fixed: the pages as the draws first name them, then the
// rules in the reference's order, then the element. No finding is left out, wherever its elements are.
func Merge(draws []Draw) []Fault {
	type page struct{ screen, state, shell string }
	var pages []page
	found := map[page]map[string]*Fault{}
	for _, d := range draws {
		p := page{d.Screen, d.State, d.Shell}
		if found[p] == nil {
			pages = append(pages, p)
			found[p] = map[string]*Fault{}
		}
		if d.Mode != "light" {
			continue
		}
		for _, f := range d.Findings {
			one := found[p][f.Key]
			if one == nil {
				one = &Fault{Screen: d.Screen, State: d.State, Shell: d.Shell, Rule: f.Rule, Key: f.Key, Values: map[int]float64{}, Place: placeOf(f.Key)}
				found[p][f.Key] = one
			}
			if _, twice := one.Values[d.Width]; twice {
				continue
			}
			if len(one.Widths) == 0 || d.Width < slices.Min(one.Widths) {
				one.Element, one.What = f.Element, f.What
			}
			one.Widths = append(one.Widths, d.Width)
			one.Values[d.Width] = f.Value
		}
	}
	var faults []Fault
	for _, p := range pages {
		var of []Fault
		for _, f := range found[p] {
			slices.Sort(f.Widths)
			of = append(of, *f)
		}
		slices.SortFunc(of, func(a, b Fault) int {
			return cmp.Or(cmp.Compare(ruleIndex(a.Rule), ruleIndex(b.Rule)), cmp.Compare(a.Element, b.Element), cmp.Compare(a.Key, b.Key))
		})
		faults = append(faults, of...)
	}
	return faults
}

// ruleIndex is a rule's place in the reference's order; a rule it does not know comes last.
func ruleIndex(rule string) int {
	if i := slices.Index(ruleOrder, rule); i >= 0 {
		return i
	}
	return len(ruleOrder)
}

// Reasons are the reasons a session reads, one line for each fault, in the order given (Merge's). Each names the
// screen, and the state when the page is a state's, or the shell when the page is a shell's own; then the width or
// widths, the rule and the element:
//
//	The screen home at 390 px, touches-the-side: <h2> "Pick a day" touches the side of the window (needs 12)
//	The state full of the screen booking at 390 and 1280 px, low-link: <a> "Terms" stands alone and is 18px high (needs 24)
//	The shell site at 390 px, touches-the-side: <a> "Albums" touches the side of the window (needs 12)
//
// At most MaxReasons faults are written; one more line then says how many are left out. The words and the element
// come from a session's markup and go into a prompt: each reason is one line with a bound.
func Reasons(faults []Fault) []string {
	var reasons []string
	for i, f := range faults {
		if i == MaxReasons {
			more, s := len(faults)-MaxReasons, "s"
			if more == 1 {
				s = ""
			}
			of := "the screen " + safe(faults[0].Screen, 60)
			if faults[0].Shell != "" {
				of = "the shell " + safe(faults[0].Shell, 60)
			}
			reasons = append(reasons, fmt.Sprintf("And %d more fault%s of %s that this list leaves out.", more, s, of))
			break
		}
		page := "The screen " + safe(f.Screen, 60)
		switch {
		case f.Shell != "":
			page = "The shell " + safe(f.Shell, 60)
		case f.State != "":
			page = "The state " + safe(f.State, 60) + " of the screen " + safe(f.Screen, 60)
		}
		what := safe(f.What, 400)
		// Each rule's words name its element. Words that do not get it before them.
		if f.Element != "" && !strings.Contains(f.What, f.Element) {
			what = safe(f.Element, 200) + ": " + what
		}
		reasons = append(reasons, page+at(f.Widths)+", "+safe(f.Rule, 60)+": "+what)
	}
	return reasons
}

// at names the widths: " at 390 px", " at 390 and 1280 px", or nothing for none.
func at(widths []int) string {
	if len(widths) == 0 {
		return ""
	}
	names := make([]string, len(widths))
	for i, w := range widths {
		names[i] = strconv.Itoa(w)
	}
	last := len(names) - 1
	if last == 0 {
		return " at " + names[0] + " px"
	}
	return " at " + strings.Join(names[:last], ", ") + " and " + names[last] + " px"
}

// safe is a text of a measure as part of one line of a prompt: mdsafe's one line, with every control character and
// every run of spaces made one space, cut at n characters.
func safe(s string, n int) string {
	s = strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || unicode.IsSpace(c) {
			return ' '
		}
		return c
	}, mdsafe.Line(strings.ToValidUTF8(s, "�")))
	return cut(strings.Join(strings.Fields(s), " "), n)
}

// cut is s cut at n characters, the last an ellipsis when something was left out.
func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
