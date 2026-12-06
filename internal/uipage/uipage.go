// Package uipage checks a UI design (ygg.ui/v1) against the run's design input and writes its static prototype pages
// (spec §4.2): each page is built only from the reference's components.css and the design's recipes. The session
// writes the body of a page, as XHTML; Odin reads it as a tree, refuses whatever is not on its lists, and writes the
// tree again inside a page of its own. So a page holds no style and no script of the session's, and loads nothing but
// the files beside it.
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

// pageStyles is what every page sets before its recipes, from the tokens only: the page's colours and type.
const pageStyles = `/* Written by Odin from the UI design: do not edit. */
*, *::before, *::after { box-sizing: border-box; }
body { margin: 0; background: var(--color-bg); color: var(--color-text); font-family: var(--font-body); font-size: var(--text-body); font-weight: var(--weight-body); line-height: var(--leading-body); }
h1, h2, h3 { font-family: var(--font-heading); font-weight: var(--weight-heading); line-height: var(--leading-heading); }
h1 { font-size: var(--text-h1); }
h2 { font-size: var(--text-h2); }
h3 { font-size: var(--text-h3); }
`

var (
	cssComment  = regexp.MustCompile(`(?s)/\*.*?\*/`)
	cssClass    = regexp.MustCompile(`\.([A-Za-z_][A-Za-z0-9_-]*)`)
	cssProperty = regexp.MustCompile(`(--[a-z0-9-]+)\s*:`)
)

// Check refuses a UI design that leaves the design system of in: a recipe that names a token in's tokens.css does not
// set, and a prototype that is not well-formed XHTML or holds an element, an attribute, a class, a component, a part,
// a link or a picture that is not on the lists. Every problem is listed, as a *schema.ValidationError, which goes back
// to the session that wrote the design.
func Check(u schema.UI, in *design.Input) error {
	_, _, problems := read(u, in)
	if len(problems) == 0 {
		return nil
	}
	// A repair session is told the first 50, as for any other answer.
	return &schema.ValidationError{Contract: schema.ContractUI, Errors: problems[:min(len(problems), 50)]}
}

// StatePage is the name of the page of a failure state of a screen, in the folder of the prototypes.
func StatePage(screen, state string) string { return screen + "." + state + ".html" }

// Files is the folder of the prototypes of u: one page for each screen, <id>.html, one for each failure state of a
// screen, <id>.<state>.html, and beside them what the pages
// load: tokens.css, fonts.css with the fonts it names and their licences, the reference's components.css, recipes.css,
// the logo and the placeholder picture. It refuses what Check refuses.
func Files(u schema.UI, in *design.Input) ([]File, error) {
	if err := Check(u, in); err != nil {
		return nil, err
	}
	bodies, states, _ := read(u, in)
	var out []File
	for i, s := range u.Screens {
		out = append(out, File{s.ID + ".html", page(s.Name, bodies[i])})
		for j, st := range s.States {
			out = append(out, File{StatePage(s.ID, st.ID), page(s.Name, states[i][j])})
		}
	}
	out = append(out, File{"recipes.css", recipes(u)}, File{"placeholder.svg", []byte(placeholder)})
	names := []string{"tokens.css", "fonts.css", "logo/logo.svg", "logo/logo-dark.svg"}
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
	return append(out, File{"components.css", ref}), nil
}

// read checks u and returns the body of each screen's page and of each of its states' pages, as Odin writes them, and
// the problems found.
func read(u schema.UI, in *design.Input) ([]string, [][]string, []string) {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	tokens := map[string]bool{}
	for _, t := range Tokens(in) {
		tokens[t] = true
	}
	for i, c := range u.Components {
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
	bodies, states := make([]string, len(u.Screens)), make([][]string, len(u.Screens))
	classes := Classes(in)
	var ids []string
	for _, s := range u.Screens {
		ids = append(ids, s.ID)
	}
	partNames := map[string][]string{} // a product component's parts
	for _, c := range u.Components {
		partNames[c.Name] = []string{}
		for _, p := range c.Parts {
			partNames[c.Name] = append(partNames[c.Name], p.Part)
		}
	}
	for i, s := range u.Screens {
		ctx := schema.PrototypeContext{Classes: classes, Parts: partNames, Screens: ids, ProductComponents: s.ProductComponents}
		r := schema.CheckPrototype(s.Prototype, ctx)
		bodies[i] = r.Body
		for _, p := range r.Problems {
			add("/screens/%d/prototype: %s", i, p)
		}
		for _, name := range s.ProductComponents {
			if !slices.Contains(r.Shown, name) {
				add("/screens/%d/prototype: the page does not show %s, which the screen lists in product_components", i, name)
			}
		}
		for j, st := range s.States {
			sr := schema.CheckPrototype(st.Prototype, ctx)
			for _, p := range sr.Problems {
				add("/screens/%d/states/%d/prototype: %s", i, j, p)
			}
			states[i] = append(states[i], sr.Body)
		}
	}
	return bodies, states, problems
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

// Classes lists the classes the reference's components.css styles, in order, each once.
func Classes(in *design.Input) []string {
	css, _ := in.File("reference/components.css")
	var out []string
	for _, m := range cssClass.FindAllStringSubmatch(cssComment.ReplaceAllString(string(css), ""), -1) {
		out = append(out, m[1])
	}
	slices.Sort(out)
	return slices.Compact(out)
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

// Pictures are the pictures a prototype may show.
func Pictures() []string { return schema.PrototypeImages() }

// page is the static page of a screen: Odin's head, and the body as read wrote it.
func page(title, body string) []byte {
	return []byte(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>` + html.EscapeString(title) + `</title>
<link rel="stylesheet" href="fonts.css">
<link rel="stylesheet" href="tokens.css">
<link rel="stylesheet" href="components.css">
<link rel="stylesheet" href="recipes.css">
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
func recipes(u schema.UI) []byte {
	var b strings.Builder
	b.WriteString(pageStyles)
	for _, c := range u.Components {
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
