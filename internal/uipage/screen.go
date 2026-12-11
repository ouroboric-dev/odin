package uipage

import (
	"slices"
	"strconv"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/design"
)

// One screen of a design, read alone (change ui-design-quality, spec §4.2). The fanout of the UI design checks a
// screen's answer when it comes, and draws its pages, before the other screens have answered. So a screen is read with
// what the screens of its design share, and with no other screen. The whole design is read the same way, one screen
// after the other (read), so a page is the same whichever way it was written.

// Shared is what the screens of one design share: what one screen is checked against, and written with, besides the
// design input.
type Shared struct {
	Shells     []schema.Shell  // the shells of the design: a screen names one of them, or none
	Components []schema.Recipe // the recipes of the product's own components
	Screens    []string        // the id of every screen of the design: a link may go to each, whether its screen is read yet or not
}

// CheckScreen lists what is wrong with the screen s of a design for the design input in: what Check refuses in a
// screen. Each problem starts with its place in the screen: /prototype, /states/<n>/prototype or /shell. A shell and
// a recipe are not the screen's, so their problems are not listed: ScreenFiles refuses them.
func CheckScreen(in *design.Input, sh Shared, s schema.Screen) []string {
	_, problems := newReader(in, sh).screen(s)
	return problems
}

// ScreenFiles is the folder of the prototypes of the screen s alone: its page, <id>.html, one for each of its states,
// <id>.<state>.html, and beside them what the pages load. Each file is the one Files writes for the whole design. It
// refuses what CheckScreen refuses, with the same problems, and a shell or a recipe that Files refuses, as a
// *schema.ValidationError.
func ScreenFiles(in *design.Input, sh Shared, s schema.Screen) ([]File, error) {
	rd := newReader(in, sh)
	pages, problems := rd.screen(s)
	if err := refusal(slices.Concat(recipeProblems(sh.Components, in), rd.shellProblems, problems)); err != nil {
		return nil, err
	}
	beside, err := loaded(sh.Components, in)
	if err != nil {
		return nil, err
	}
	return append(pages, beside...), nil
}

// reader reads the screens of one design, one at a time: it holds what the design input and the design give the check
// of every page.
type reader struct {
	in            *design.Input
	ctx           schema.PrototypeContext // what the design input lists, the parts of each recipe and the ids of the screens
	frames        map[string]frame        // each shell as Odin writes it, by its name
	shellProblems []string                // what is wrong with the shells, each with its place, /shells/<n>
}

func newReader(in *design.Input, sh Shared) reader {
	rd := reader{in: in, ctx: contextOf(in, sh.Screens)}
	rd.ctx.Parts = map[string][]string{} // a product component's parts
	for _, c := range sh.Components {
		rd.ctx.Parts[c.Name] = []string{}
		for _, p := range c.Parts {
			rd.ctx.Parts[c.Name] = append(rd.ctx.Parts[c.Name], p.Part)
		}
	}
	rd.frames, rd.shellProblems = readShells(sh.Shells, sh.Screens, in)
	return rd
}

// screen checks s and returns its pages, the screen's and then each state's, with the shell of the screen around each
// prototype as the check wrote it, and the problems found, each from its place in the screen. A screen with a problem
// has no page.
func (rd reader) screen(s schema.Screen) ([]File, []string) {
	var problems []string
	f, ok := rd.frames[s.Shell] // the zero frame for a screen that names no shell: nothing around the prototype
	if s.Shell != "" && !ok {
		problems = append(problems, "/shell: the screen "+s.ID+" names the shell "+s.Shell+", which the design's shells do not list")
	}
	ctx := rd.ctx
	ctx.ProductComponents = s.ProductComponents
	r := schema.CheckPrototype(s.Prototype, ctx)
	for _, p := range append(r.Problems, logoProblems(r.Body, rd.in)...) {
		problems = append(problems, "/prototype: "+p)
	}
	for _, name := range s.ProductComponents {
		if !slices.Contains(r.Shown, name) {
			problems = append(problems, "/prototype: the page does not show "+name+", which the screen lists in product_components")
		}
	}
	states := make([]string, len(s.States))
	for j, st := range s.States {
		sr := schema.CheckPrototype(st.Prototype, ctx)
		for _, p := range append(sr.Problems, logoProblems(sr.Body, rd.in)...) {
			problems = append(problems, "/states/"+strconv.Itoa(j)+"/prototype: "+p)
		}
		states[j] = sr.Body
	}
	if len(problems) > 0 {
		return nil, problems
	}
	pages := []File{{s.ID + ".html", page(s.Name, f.around(s.ID, r.Body), rd.in)}}
	for j, st := range s.States {
		pages = append(pages, File{StatePage(s.ID, st.ID), page(s.Name, f.around(s.ID, states[j]), rd.in)})
	}
	return pages, nil
}
