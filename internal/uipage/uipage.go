// Package uipage checks a UI design (ygg.ui/v1) against the run's design input and writes its static prototype pages
// (spec §4.2): each page is built only from the reference's components.css and the design's recipes. The session
// writes the main of a page, one main element, as XHTML; Odin reads it as a tree, refuses whatever is not on its
// lists, and writes the tree again inside a page of its own. So a page holds no style and no script of the session's,
// and loads nothing but the files beside it.
//
// The rules of the markup are Gungnir's (schema.CheckPrototype, schema.CheckShell). The design input is what only
// Odin holds, so Odin gives each check what the input lists (contextOf): the classes of its stylesheet, the steps
// data-gap takes, and the company's button variant.
//
// Odin writes two more things into a page (change ui-design-quality): the shell of its screen, the header before the
// main and the footer after it (shell.go), and the logo of each mode where the markup names the logo (logo.go).
package uipage

import (
	"errors"
	"fmt"
	"html"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/design"
)

// File is one file of the prototypes' folder, at a slash path inside it.
type File struct {
	Path string
	Data []byte
}

// placeholder is the picture a prototype shows where the product will show a user's: a neutral shade that reads on
// both backgrounds. It is sample content, so it is no token.
const placeholder = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 4 3" width="400" height="300"><rect width="4" height="3" fill="#808080" fill-opacity="0.25"/></svg>` + "\n"

// pageStyles is what every page sets before its recipes, from the tokens only: the page's colours and type, and the
// rules that show the logo of the mode (logoStyles).
const pageStyles = `/* Written by Odin from the UI design: do not edit. */
*, *::before, *::after { box-sizing: border-box; }
body { margin: 0; background: var(--color-bg); color: var(--color-text); font-family: var(--font-body); font-size: var(--text-body); font-weight: var(--weight-body); line-height: var(--leading-body); }
h1, h2, h3 { font-family: var(--font-heading); font-weight: var(--weight-heading); line-height: var(--leading-heading); }
h1 { font-size: var(--text-h1); }
h2 { font-size: var(--text-h2); }
h3 { font-size: var(--text-h3); }
` + logoStyles

var cssProperty = regexp.MustCompile(`(--[a-z0-9-]+)\s*:`)

// contextOf is what the design input in gives every check of a prototype and of a shell (schema.CheckPrototype,
// schema.CheckShell): the classes its stylesheet styles, the steps data-gap takes, which are the stylesheet's too, and
// the button variant the company chose. screens are the ids a link may go to.
func contextOf(in *design.Input, screens []string) schema.PrototypeContext {
	return schema.PrototypeContext{Classes: in.Classes(), Screens: screens, GapSteps: in.GapSteps(), PrimaryButton: in.PrimaryButton(), Icons: in.Icons()}
}

// Check refuses a UI design that leaves the design system of in: a recipe that names a token in's tokens.css does not
// set, and a prototype that is not well-formed XHTML or holds an element, an attribute, a class, a component, a part,
// a link or a picture that is not on the lists. A prototype is one main with its content in one page frame, and the
// measured check's static rules hold in it: its words, a data-gap that is a step of in's stylesheet, and one button of
// in's variant in a section (schema.CheckPrototype). It refuses a shell the same way (ShellProblems), a screen that
// names a shell the design does not list, and a page that shows a mark the company does not have. Every problem is
// listed, as a *schema.ValidationError, which goes back to the session that wrote the design.
func Check(u schema.UI, in *design.Input) error {
	_, err := read(u, in)
	return err
}

// refusal is problems as the error of a design that is refused, or nil when there is none.
func refusal(problems []string) error {
	if len(problems) == 0 {
		return nil
	}
	// A repair session is told the first 50, as for any other answer.
	return &schema.ValidationError{Contract: schema.ContractUI, Errors: problems[:min(len(problems), 50)]}
}

// StatePage is the name of the page of a state of a screen, in the folder of the prototypes.
func StatePage(screen, state string) string { return screen + "." + state + ".html" }

// Files is the folder of the prototypes of u: one page for each screen, <id>.html, one for each state of a screen,
// <id>.<state>.html, and beside them what the pages
// load: tokens.css, fonts.css with the fonts it names and their licences, the reference's components.css, recipes.css,
// the logo of each mode, the mark of each mode when the company has one, and the placeholder picture. A page holds the
// shell of its screen around the prototype, and a state's page holds its screen's. It refuses what Check refuses.
func Files(u schema.UI, in *design.Input) ([]File, error) {
	out, err := read(u, in)
	if err != nil {
		return nil, err
	}
	beside, err := loaded(u.Components, in)
	if err != nil {
		return nil, err
	}
	return append(out, beside...), nil
}

// loaded is what the pages of a design with the recipes components load, beside them in their folder: recipes.css and
// the placeholder picture, which Odin writes, and the files of in.
func loaded(components []schema.Recipe, in *design.Input) ([]File, error) {
	out := []File{{"recipes.css", recipes(components)}, {"placeholder.svg", []byte(placeholder)}}
	names := []string{"tokens.css", "fonts.css", logo, schema.DarkImage(logo)}
	for _, name := range []string{mark, schema.DarkImage(mark)} { // a company may have no mark
		if _, ok := in.File(name); ok {
			names = append(names, name)
		}
	}
	fonts := in.FontFiles()
	names = append(names, fonts...)
	// A font travels with its licence: the licence sits in the font's folder, or in the one above its web files.
	for _, name := range in.Files() {
		base := strings.ToLower(path.Base(name))
		if (base == "ofl.txt" || base == "ufl.txt" || strings.HasPrefix(base, "licen")) &&
			slices.ContainsFunc(fonts, func(f string) bool { return strings.HasPrefix(f, path.Dir(name)+"/") }) {
			names = append(names, name)
		}
	}
	for _, name := range names {
		b, ok := in.File(name)
		if !ok {
			return nil, fmt.Errorf("the design input holds no %s", name)
		}
		out = append(out, File{name, b})
	}
	ref, ok := in.File("reference/components.css")
	if !ok {
		return nil, errors.New("the design input holds no reference/components.css")
	}
	out = append(out, File{"components.css", ref})
	for _, p := range in.Stylesheets() {
		b, ok := in.File(p)
		if !ok {
			return nil, fmt.Errorf("the design input holds no %s", p)
		}
		out = append(out, File{"stylesheets/" + p, b})
	}
	return out, nil
}

// read checks u and returns the pages of its screens, in their order, each screen's before its states': what is
// common to the screens once (recipeProblems, newReader), then each screen as it is read alone (reader.screen). The
// error is the one of Check.
func read(u schema.UI, in *design.Input) ([]File, error) {
	problems := recipeProblems(u.Components, in)
	sh := Shared{Shells: u.Shells, Components: u.Components}
	for _, s := range u.Screens {
		sh.Screens = append(sh.Screens, s.ID)
	}
	rd := newReader(in, sh) // what the design input lists is read once, for every screen
	problems = append(problems, rd.shellProblems...)
	var pages []File
	for i, s := range u.Screens {
		mine, found := rd.screen(s)
		pages = append(pages, mine...)
		for _, p := range found {
			problems = append(problems, fmt.Sprintf("/screens/%d%s", i, p))
		}
	}
	if err := refusal(problems); err != nil {
		return nil, err
	}
	return pages, nil
}

// recipeProblems lists what is wrong with the recipes components for the design input in: a token in's tokens.css does
// not set, and a layout value that would take the rules after it with it. Each starts with its place, /components/<n>.
func recipeProblems(components []schema.Recipe, in *design.Input) []string {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	tokens := map[string]bool{}
	for _, t := range Tokens(in) {
		tokens[t] = true
	}
	for i, c := range components {
		for j, p := range c.Parts {
			for k, s := range p.Tokens {
				for _, t := range s.Tokens {
					if !tokens[t] {
						add("/components/%d/parts/%d/tokens/%d: the design input's tokens.css does not set %s", i, j, k, t)
					}
				}
			}
			// A layout value goes into recipes.css as it is. The contract refuses these too.
			for k, l := range p.Layout {
				if strings.Contains(l.Value, "/*") || strings.Contains(l.Value, "*/") || !paired(l.Value) {
					add("/components/%d/parts/%d/layout/%d/value: %q holds a comment or a bracket that does not pair, "+
						"which would take the rules after it with it", i, j, k, l.Value)
				}
			}
		}
	}
	return problems
}

// paired reports whether every bracket of s closes one opened before it, and every one opened is closed.
func paired(s string) bool {
	open := 0
	for _, c := range s {
		switch c {
		case '(':
			open++
		case ')':
			if open--; open < 0 {
				return false
			}
		}
	}
	return open == 0
}

// Tokens lists the custom properties of in's tokens.css that a recipe may name, in order, each once: not the logo's
// colours, which are for the logo, nor the breakpoints and the distance of an entrance, which no recipe's style takes.
func Tokens(in *design.Input) []string {
	css, _ := in.File("tokens.css")
	var out []string
	for _, m := range cssProperty.FindAllStringSubmatch(string(css), -1) {
		if t := m[1]; !strings.HasPrefix(t, "--color-brand-") && !strings.HasPrefix(t, "--bp-") && t != "--motion-distance" {
			out = append(out, t)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Pictures are the pictures a prototype may show with the design input in: Gungnir's list (schema.PrototypeImages),
// without the mark of a company that has none. A logo and a mark are named by their file of light mode.
func Pictures(in *design.Input) []string {
	return slices.DeleteFunc(schema.PrototypeImages(), func(name string) bool { return name == mark && missingMark(in) != "" })
}

// page is the static page of a screen: Odin's head, and body, the main as read wrote it with its shell around it
// (frame.around), with the logo of each mode and the company's icons (drawIcons). Odin puts no element of its own
// around the main.
func page(title, body string, in *design.Input) []byte {
	body = drawIcons(modeLogos(body), in)
	var sheets strings.Builder
	for _, p := range in.Stylesheets() {
		sheets.WriteString(`<link rel="stylesheet" href="stylesheets/` + html.EscapeString(p) + `">` + "\n")
	}
	return []byte(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>` + html.EscapeString(title) + `</title>
<link rel="stylesheet" href="fonts.css">
<link rel="stylesheet" href="tokens.css">
<link rel="stylesheet" href="components.css">
` + sheets.String() + `<link rel="stylesheet" href="recipes.css">
</head>
<body>
` + body + `
</body>
</html>
`)
}

// pseudo are the selectors of each state besides data-state, which lets a static page show a state.
var pseudo = map[string][]string{
	"hover":         {":hover"},
	"active":        {":active"},
	"focus-visible": {":focus-visible"},
	"disabled":      {":disabled", `[aria-disabled="true"]`},
	"selected":      {`[aria-selected="true"]`, "[aria-current]"},
}

// recipes is the stylesheet of the design's own components: one rule for each part and state, from its tokens and its
// layout. Every value is a token or a value the contract's schema and Check allow.
func recipes(components []schema.Recipe) []byte {
	var b strings.Builder
	b.WriteString(pageStyles)
	for _, c := range components {
		for _, p := range c.Parts {
			at := `[data-component="` + c.Name + `"]`
			if p.Part != "root" {
				at += ` [data-part="` + p.Part + `"]`
			}
			selectors := []string{at}
			if p.State != "base" {
				selectors = nil
				for _, s := range pseudo[p.State] {
					selectors = append(selectors, at+s)
				}
				selectors = append(selectors, at+`[data-state="`+p.State+`"]`)
			}
			b.WriteString(strings.Join(selectors, ", ") + " {")
			for _, s := range p.Tokens {
				values := make([]string, len(s.Tokens))
				for i, t := range s.Tokens {
					values[i] = "var(" + t + ")"
				}
				b.WriteString(" " + s.Property + ": " + strings.Join(values, " ") + ";")
			}
			for _, l := range p.Layout {
				b.WriteString(" " + l.Property + ": " + l.Value + ";")
			}
			b.WriteString(" }\n")
		}
	}
	return []byte(b.String())
}
