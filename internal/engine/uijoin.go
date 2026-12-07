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
// flows, the recipes, and for each screen the outline's id, name, address, purpose, brief (first_read, primary_action,
// density), shell and states (each with its kind) with the session's other fields. It refuses parts that do not fit
// the outline, then runs the checks of a one-session design on the whole.
//
// A flow of the outline that starts or ends at #existing-<id> is a screen the project already has; ygg.ui/v1 holds
// flows between its own screens only, so the join leaves such a flow out and says so in notes.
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
	for _, s := range o.Screens {
		p, ok := byID[s.ID]
		switch {
		case !ok:
			at(s.ID, "the screen has no answer")
		case p.Blocked != nil:
			at(s.ID, "the session is blocked: %s", p.Blocked.Reason)
		default:
			if err := p.Check(); err != nil {
				at(s.ID, "%v", err)
			}
			for _, name := range p.ProductComponents {
				if !slices.Contains(s.Components, name) {
					at(s.ID, "the screen uses %s, which the outline does not give it", name)
				}
			}
			given := map[string]bool{}
			for _, st := range p.States {
				given[st.ID] = true
				if !slices.ContainsFunc(s.States, func(os schema.OutlineState) bool { return os.ID == st.ID }) {
					at(s.ID, "the state %s is not a state of the outline", st.ID)
				}
			}
			for _, os := range s.States {
				if !given[os.ID] {
					at(s.ID, "the state %s of the outline has no prototype", os.ID)
				}
			}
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
	for _, s := range o.Screens {
		p := byID[s.ID]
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
			i := slices.IndexFunc(p.States, func(st schema.ScreenState) bool { return st.ID == os.ID })
			screen.States = append(screen.States, schema.State{ID: os.ID, Name: os.Name, Kind: os.Kind, Requirement: os.Requirement, Prototype: p.States[i].Prototype})
		}
		u.Screens = append(u.Screens, screen)
		u.Notes = append(u.Notes, p.Notes...)
	}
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
