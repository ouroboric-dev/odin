package engine

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/design"
	"github.com/ouroboric-dev/odin/internal/uipage"
)

// The join of the UI design stage (change ui-design-per-screen, UI-D03): the outline, the recipes and one answer for
// each screen become the ygg.ui/v1 that one session would have given. The join is a pure function of its inputs,
// so the same parts give the same design whatever order the sessions finished in.

// joinProblem is one thing wrong with the parts: the screen it belongs to, or "" for the design as a whole, and the
// rule it breaks.
type joinProblem struct{ screen, rule string }

// joinError lists what keeps the parts from joining. A problem of a screen names the screen, so that the screen is
// asked again alone.
type joinError struct{ problems []joinProblem }

func (e *joinError) Error() string {
	parts := make([]string, len(e.problems))
	for i, p := range e.problems {
		parts[i] = p.rule
		if p.screen != "" {
			parts[i] = "screen " + p.screen + ": " + p.rule
		}
	}
	return "the parts of the UI design do not join: " + strings.Join(parts, "; ")
}

// screens lists the screens the problems name, each once, in the order they were found.
func (e *joinError) screens() []string {
	var out []string
	for _, p := range e.problems {
		if p.screen != "" && !slices.Contains(out, p.screen) {
			out = append(out, p.screen)
		}
	}
	return out
}

// joinUI joins the parts into ygg.ui/v1, in the order of the outline: the outline's title, slug, summary, shells and
// flows, the recipes, and each screen as joinScreen makes it from its answer. It refuses parts that do not fit the
// outline, then runs the checks of a one-session design on the whole.
//
// A flow of the outline that starts or ends at #existing-<id> is a screen the project already has; ygg.ui/v1 holds
// flows between its own screens only, so the join leaves such a flow out and says so in notes. The design always
// holds its flows, an empty list when none is left.
func joinUI(o schema.UIOutline, rc schema.UIRecipes, parts []schema.UIScreen, in *design.Input) (schema.UI, error) {
	var problems []joinProblem
	whole := func(format string, args ...any) {
		problems = append(problems, joinProblem{rule: fmt.Sprintf(format, args...)})
	}
	at := func(screen, format string, args ...any) {
		problems = append(problems, joinProblem{screen: screen, rule: fmt.Sprintf(format, args...)})
	}
	if o.Blocked != nil {
		whole("the outline is blocked: %s", o.Blocked.Reason)
	} else if err := o.Check(); err != nil {
		whole("%v", err)
	}
	if rc.Blocked != nil {
		whole("the recipes are blocked: %s", rc.Blocked.Reason)
	} else if err := rc.Check(); err != nil {
		whole("%v", err)
	}
	if o.Blocked == nil && rc.Blocked == nil {
		// Each component of the outline gets exactly one recipe, and no recipe belongs to another.
		recipes := map[string]bool{}
		for _, r := range rc.Components {
			recipes[r.Name] = true
		}
		listed := map[string]bool{}
		for _, c := range o.Components {
			listed[c.Name] = true
			if !recipes[c.Name] {
				whole("the component %s of the outline has no recipe", c.Name)
			}
		}
		for _, r := range rc.Components {
			if !listed[r.Name] {
				whole("the recipe %s is of no component of the outline", r.Name)
			}
		}
	}
	byID := map[string]schema.UIScreen{}
	for _, p := range parts {
		if _, twice := byID[p.ID]; twice {
			at(p.ID, "the answer for the screen came twice")
		}
		byID[p.ID] = p
	}
	screens := make([]schema.Screen, len(o.Screens))
	for i, s := range o.Screens {
		p, ok := byID[s.ID]
		if !ok {
			at(s.ID, "the screen has no answer")
			continue
		}
		var rules []string
		screens[i], rules = joinScreen(o, s.ID, p)
		for _, rule := range rules {
			at(s.ID, "%s", rule)
		}
	}
	for _, p := range parts {
		if !slices.ContainsFunc(o.Screens, func(s schema.OutlineScreen) bool { return s.ID == p.ID }) {
			at(p.ID, "the answer is for a screen that is not in the outline")
		}
	}
	if len(problems) > 0 {
		return schema.UI{}, &joinError{problems}
	}

	u := schema.UI{Title: o.Title, Slug: o.Slug, Summary: o.Summary, Components: rc.Components}
	if len(o.Shells) > 0 { // a design with no shell holds none, as one written before the shells does
		u.Shells = slices.Clone(o.Shells)
	}
	u.Notes = slices.Concat(o.Notes, rc.Notes)
	for i, s := range o.Screens {
		u.Screens = append(u.Screens, screens[i])
		u.Notes = append(u.Notes, byID[s.ID].Notes...)
	}
	u.Flows = []schema.Flow{} // ygg.ui/v1 requires the field: a design with no flow of its own holds an empty list
	for _, f := range o.Flows {
		if strings.HasPrefix(f.From, schema.ExistingPrefix) || strings.HasPrefix(f.To, schema.ExistingPrefix) {
			u.Notes = append(u.Notes, fmt.Sprintf("The flow from %s to %s (%s) is left out: it reaches a screen the project already has.", f.From, f.To, f.Action))
			continue
		}
		u.Flows = append(u.Flows, f)
	}

	// The checks of a one-session design, on the whole. A problem points into /screens/<n>, and n is the outline's
	// order: it names the screen.
	for _, check := range []func() error{u.Check, func() error { return uipage.Check(u, in) }} {
		if err := check(); err != nil {
			problems = append(problems, joinProblems(err, o)...)
		}
	}
	if len(problems) > 0 {
		return schema.UI{}, &joinError{problems}
	}
	return u, nil
}

// joinProblems turns the problems of a ValidationError into joinProblems, each with the screen its pointer names.
func joinProblems(err error, o schema.UIOutline) []joinProblem {
	var ve *schema.ValidationError
	if !errors.As(err, &ve) {
		return []joinProblem{{rule: err.Error()}}
	}
	var out []joinProblem
	for _, msg := range ve.Errors {
		p := joinProblem{rule: msg}
		if rest, ok := strings.CutPrefix(msg, "/screens/"); ok {
			if n, _, _ := strings.Cut(rest, "/"); n != "" {
				if i, err := strconv.Atoi(strings.TrimRight(n, ":")); err == nil && i >= 0 && i < len(o.Screens) {
					p.screen = o.Screens[i].ID
				}
			}
		}
		out = append(out, p)
	}
	return out
}

// joinScreen turns p, the answer of the session of the screen id of the outline, into that screen of ygg.ui/v1, with
// no other answer: the outline's id, name, address, purpose, brief (first_read, primary_action, density), shell and
// states (each with its kind, in the outline's order) with the session's other fields. An answer that does not fit its
// screen of the outline gives no screen and the rules it breaks. joinUI makes every screen with it, and the fanout
// reads one answer with it when the answer comes (checkStructure).
func joinScreen(o schema.UIOutline, id string, p schema.UIScreen) (schema.Screen, []string) {
	var rules []string
	add := func(format string, args ...any) { rules = append(rules, fmt.Sprintf(format, args...)) }
	i := slices.IndexFunc(o.Screens, func(s schema.OutlineScreen) bool { return s.ID == id })
	switch {
	case i < 0:
		add("the screen %s is not in the outline", id)
	case p.Blocked != nil:
		add("the session is blocked: %s", p.Blocked.Reason)
	case p.ID != id:
		add("the answer is for the screen %q", p.ID)
	}
	if len(rules) > 0 {
		return schema.Screen{}, rules
	}
	s := o.Screens[i]
	if err := p.Check(); err != nil {
		add("%v", err)
	}
	for _, name := range p.ProductComponents {
		if !slices.Contains(s.Components, name) {
			add("the screen uses %s, which the outline does not give it", name)
		}
	}
	given := map[string]bool{}
	for _, st := range p.States {
		given[st.ID] = true
		if !slices.ContainsFunc(s.States, func(os schema.OutlineState) bool { return os.ID == st.ID }) {
			add("the state %s is not a state of the outline", st.ID)
		}
	}
	for _, os := range s.States {
		if !given[os.ID] {
			add("the state %s of the outline has no prototype", os.ID)
		}
	}
	if len(rules) > 0 {
		return schema.Screen{}, rules
	}
	screen := schema.Screen{ID: s.ID, Name: s.Name, Address: s.Address, Purpose: s.Purpose,
		FirstRead: s.FirstRead, PrimaryAction: s.PrimaryAction, Density: s.Density, Shell: s.Shell, Layout: p.Layout, Sections: p.Sections,
		BaseComponents: p.BaseComponents, ProductComponents: p.ProductComponents, Prototype: p.Prototype}
	if screen.Sections == nil {
		screen.Sections = []schema.Section{}
	}
	if screen.BaseComponents == nil {
		screen.BaseComponents = []string{}
	}
	if screen.ProductComponents == nil {
		screen.ProductComponents = []string{}
	}
	for _, os := range s.States { // the outline's order
		j := slices.IndexFunc(p.States, func(st schema.ScreenState) bool { return st.ID == os.ID })
		screen.States = append(screen.States, schema.State{ID: os.ID, Name: os.Name, Kind: os.Kind, Requirement: os.Requirement, Prototype: p.States[j].Prototype})
	}
	return screen, nil
}

// sharedBy is what the screens of the outline o share, with the recipes rc: what one screen is checked against, and
// its pages written with (uipage.Shared). A link may go to every screen of the outline, whether its answer has come
// or not.
func sharedBy(o schema.UIOutline, rc schema.UIRecipes) uipage.Shared {
	sh := uipage.Shared{Shells: o.Shells, Components: rc.Components}
	for _, s := range o.Screens {
		sh.Screens = append(sh.Screens, s.ID)
	}
	return sh
}

// checkStructure is the structure check of p, the answer of the session of the screen id (spec §4.2, the first step of
// a screen): what the join does to that screen alone. The answer fits its screen of the outline (joinScreen), and its
// prototypes, the screen's and each state's, pass the check of the design input in (uipage.CheckScreen). It returns
// the screen as the joined design will hold it, or what the join would have said of the screen, in the same words: a
// rule of a prototype starts at /screens/<n>, where n is the screen's place in the outline. It needs no other answer.
// A problem of the recipes or of a shell is not the screen's, and is not said here: the join says it.
func checkStructure(o schema.UIOutline, rc schema.UIRecipes, in *design.Input, id string, p schema.UIScreen) (schema.Screen, *joinError) {
	screen, rules := joinScreen(o, id, p)
	if len(rules) == 0 {
		at := "/screens/" + strconv.Itoa(slices.IndexFunc(o.Screens, func(s schema.OutlineScreen) bool { return s.ID == id }))
		for _, problem := range uipage.CheckScreen(in, sharedBy(o, rc), screen) {
			rules = append(rules, at+problem)
		}
	}
	if len(rules) == 0 {
		return screen, nil
	}
	refused := &joinError{}
	for _, rule := range rules[:min(len(rules), 50)] { // a session is told the first 50, as for any other answer
		refused.problems = append(refused.problems, joinProblem{screen: id, rule: rule})
	}
	return schema.Screen{}, refused
}
