// Package uipage checks a UI design (ygg.ui/v1) against the run's design input and writes its static prototype pages
// (spec §4.2): each page is built only from the reference's components.css and the design's recipes. The session
// writes the body of a page, as XHTML; Odin reads it as a tree, refuses whatever is not on its lists, and writes the
// tree again inside a page of its own. So a page holds no style and no script of the session's, and loads nothing but
// the files beside it.
package uipage

import (
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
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

// The elements a prototype may use, each with the attributes it takes beside the ones every element takes.
var elements = map[string][]string{
	"div": nil, "span": nil, "p": nil, "h1": nil, "h2": nil, "h3": nil, "h4": nil, "h5": nil, "h6": nil,
	"ul": nil, "ol": {"start"}, "li": nil, "dl": nil, "dt": nil, "dd": nil,
	"nav": nil, "header": nil, "main": nil, "footer": nil, "section": nil, "article": nil, "aside": nil,
	"figure": nil, "figcaption": nil, "strong": nil, "em": nil, "small": nil, "br": nil, "hr": nil, "time": {"datetime"},
	"a":        {"href"},
	"img":      {"src", "alt", "width", "height"},
	"button":   {"type", "disabled"},
	"label":    {"for"},
	"input":    {"type", "name", "value", "placeholder", "checked", "disabled", "readonly", "required"},
	"textarea": {"name", "placeholder", "rows", "disabled", "readonly", "required"},
	"select":   {"name", "disabled", "required"},
	"option":   {"value", "selected", "disabled"},
	"table":    nil, "caption": nil, "thead": nil, "tbody": nil, "tr": nil, "th": {"colspan", "rowspan", "scope"}, "td": {"colspan", "rowspan"},
	"svg":  {"viewBox", "width", "height", "focusable"},
	"path": {"d"},
}

// every names the attributes every element takes, beside data-* and aria-*.
var every = []string{"class", "id", "role", "title", "tabindex", "lang", "hidden"}

var (
	voids        = []string{"br", "hr", "img", "input"}
	prefixed     = regexp.MustCompile(`^(data|aria)-[a-z0-9-]+$`)
	fragmentName = regexp.MustCompile(`^[A-Za-z0-9_-]*$`)
	cssComment   = regexp.MustCompile(`(?s)/\*.*?\*/`)
	cssClass     = regexp.MustCompile(`\.([A-Za-z_][A-Za-z0-9_-]*)`)
	cssProperty  = regexp.MustCompile(`(--[a-z0-9-]+)\s*:`)
	imageSources = []string{"logo/logo.svg", "logo/logo-dark.svg", "placeholder.svg"}
)

const svgSpace = "http://www.w3.org/2000/svg"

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
	tokens, ref := map[string]bool{}, map[string]bool{}
	for _, t := range Tokens(in) {
		tokens[t] = true
	}
	for _, c := range Classes(in) {
		ref[c] = true
	}
	parts := map[string]map[string]bool{} // a product component's parts
	for i, c := range u.Components {
		parts[c.Name] = map[string]bool{}
		for j, p := range c.Parts {
			parts[c.Name][p.Part] = true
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
	screens := map[string]bool{}
	for _, s := range u.Screens {
		screens[s.ID] = true
	}
	bodies, states := make([]string, len(u.Screens)), make([][]string, len(u.Screens))
	for i, s := range u.Screens {
		c := &checker{screen: s, classes: ref, parts: parts, screens: screens, shown: map[string]bool{},
			add: func(format string, args ...any) {
				add("/screens/%d/prototype: %s", i, fmt.Sprintf(format, args...))
			}}
		bodies[i] = c.body(s.Prototype)
		for _, name := range s.ProductComponents {
			if !c.shown[name] {
				add("/screens/%d/prototype: the page does not show %s, which the screen lists in product_components", i, name)
			}
		}
		for j, st := range s.States {
			sc := &checker{screen: s, classes: ref, parts: parts, screens: screens, shown: map[string]bool{},
				add: func(format string, args ...any) {
					add("/screens/%d/states/%d/prototype: %s", i, j, fmt.Sprintf(format, args...))
				}}
			states[i] = append(states[i], sc.body(st.Prototype))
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
func Pictures() []string { return slices.Clone(imageSources) }

// checker reads the prototype of one screen.
type checker struct {
	screen  schema.Screen
	classes map[string]bool
	parts   map[string]map[string]bool
	screens map[string]bool
	shown   map[string]bool // the product components the page holds
	add     func(string, ...any)
}

// body reads src, a page's body, and returns it as Odin writes it. It stops at markup that is not well formed.
func (c *checker) body(src string) string {
	d := xml.NewDecoder(strings.NewReader("<body>" + src + "</body>"))
	d.Entity = xml.HTMLEntity
	var out strings.Builder
	var open []string   // the names of the open elements, the wrapping body first
	var within []string // for each open element, the data-component it is, or ""
	closed := false
	for {
		t, err := d.Token()
		if errors.Is(err, io.EOF) {
			return out.String()
		}
		if err != nil {
			c.add("the markup is not well-formed XHTML (%v): close every element, as <br/> and <img ... />, and quote every attribute", err)
			return ""
		}
		switch x := t.(type) {
		case xml.StartElement:
			if closed {
				c.add("the markup is not well-formed XHTML: it closes the body the page puts it in")
				return ""
			}
			if len(open) == 0 {
				open, within = append(open, "body"), append(within, "")
				continue
			}
			name := x.Name.Local
			svg := name == "svg" || name == "path"
			allowed, ok := elements[name]
			if !ok || (x.Name.Space != "" && !(svg && x.Name.Space == svgSpace)) {
				if x.Name.Space != "" {
					name = x.Name.Space + ":" + name
				}
				c.add("<%s> is not an element a prototype may use", name)
				ok = false
			}
			if parent := open[len(open)-1]; slices.Contains(voids, parent) {
				c.add("<%s> holds nothing", parent)
			}
			out.WriteString("<" + name)
			component := c.attributes(&out, name, allowed, x.Attr, within)
			out.WriteString(">")
			open, within = append(open, x.Name.Local), append(within, component)
		case xml.EndElement:
			name := open[len(open)-1]
			open, within = open[:len(open)-1], within[:len(within)-1]
			if len(open) == 0 {
				closed = true
				continue
			}
			if !slices.Contains(voids, name) {
				out.WriteString("</" + name + ">")
			}
		case xml.CharData:
			if closed && strings.TrimSpace(string(x)) != "" {
				c.add("the markup is not well-formed XHTML: it closes the body the page puts it in")
				return ""
			}
			if len(open) > 0 && slices.Contains(voids, open[len(open)-1]) && len(x) > 0 {
				c.add("<%s> holds nothing", open[len(open)-1])
			}
			out.WriteString(html.EscapeString(string(x)))
		case xml.Comment: // dropped: it shows nothing
		case xml.ProcInst:
			c.add("a prototype holds no processing instruction (<?%s)", x.Target)
		case xml.Directive:
			c.add("a prototype holds no declaration (<!...>)")
		}
	}
}

// attributes checks the attributes of element name and writes the ones it may keep. It returns the data-component the
// element is, or "". within holds the components of the elements around it.
func (c *checker) attributes(out *strings.Builder, name string, allowed []string, attrs []xml.Attr, within []string) string {
	component, part := "", ""
	seen := map[string]bool{}
	for _, a := range attrs {
		key := a.Name.Local
		if key == "xmlns" && a.Name.Space == "" && name == "svg" && a.Value == svgSpace {
			continue // HTML knows an inline svg without it
		}
		if a.Name.Space != "" {
			key = a.Name.Space + ":" + key
		}
		if seen[key] {
			c.add("<%s> gives the attribute %s twice", name, key)
			continue
		}
		seen[key] = true
		if !slices.Contains(allowed, key) && !slices.Contains(every, key) && !prefixed.MatchString(key) {
			c.add("<%s> may not have the attribute %s", name, key)
			continue
		}
		switch key {
		case "class":
			for _, class := range strings.Fields(a.Value) {
				if !c.classes[class] {
					c.add("the class %s is not one of the reference's components.css; style a part of your own with a recipe", class)
				}
			}
		case "href":
			if !c.link(a.Value) {
				c.add("href %q: a link goes to a place on the page (#id) or to the page of a screen (<id>.html)", a.Value)
			}
		case "src":
			if !slices.Contains(imageSources, a.Value) {
				c.add("src %q: a picture is one of %s", a.Value, strings.Join(imageSources, ", "))
			}
		case "data-component":
			component = a.Value
		case "data-part":
			part = a.Value
		}
		out.WriteString(" " + key + `="` + html.EscapeString(a.Value) + `"`)
	}
	if part != "" && !slices.ContainsFunc(within, func(n string) bool { return c.parts[n][part] }) {
		c.add("data-part %s is no part of the recipe of a component around it", part)
	}
	if component != "" && !slices.Contains(schema.BaseComponents(), component) {
		switch {
		case c.parts[component] == nil:
			c.add("data-component %s is neither a base component nor a recipe of the design", component)
		case !slices.Contains(c.screen.ProductComponents, component):
			c.add("the page shows %s, which the screen does not list in product_components", component)
		default:
			c.shown[component] = true
		}
	}
	return component
}

// link reports whether href goes to a place on the page, or to the page of a screen, or a place on it.
func (c *checker) link(href string) bool {
	file, fragment, found := strings.Cut(href, "#")
	if found && !fragmentName.MatchString(fragment) {
		return false
	}
	if file == "" {
		return found
	}
	id, ok := strings.CutSuffix(file, ".html")
	return ok && c.screens[id]
}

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
