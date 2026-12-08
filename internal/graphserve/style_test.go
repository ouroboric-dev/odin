package graphserve

import (
	"fmt"
	"io/fs"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The rules of the page's own files (spec §3.5 to §3.7), read from the embedded files, so from what is served:
// page.css names no colour and no font but through a token, every colour it uses is readable on the background it
// sits on in both modes, page.html loads only its own files, and nothing writes a pack's text as markup.
//
// Each test checks the page's files and then, in subtests named "refuses …", shows its check a file that breaks one
// rule: a check that accepts everything would pass the first part and fail the second.

// pageHTML is page.html, which Assets() leaves out.
func pageHTML(t *testing.T) string {
	t.Helper()
	b, err := fs.ReadFile(pageFS, "page/page.html")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A cssRule is one rule of a stylesheet: its selector (or "@font-face"), the at-rules it is inside, outermost first,
// and its declarations in order.
type cssRule struct {
	at    []string
	sel   string
	decls []cssDecl
}

type cssDecl struct{ prop, value string }

func (r cssRule) String() string {
	if len(r.at) == 0 {
		return r.sel
	}
	return strings.Join(r.at, " ") + " " + r.sel
}

var (
	cssComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
	cssString  = regexp.MustCompile(`"[^"]*"|'[^']*'`)
	cssURL     = regexp.MustCompile(`url\(\s*(?:"([^"]*)"|'([^']*)'|([^)]*))\)`)
	cssVar     = regexp.MustCompile(`var\(\s*--([a-zA-Z0-9_-]+)`)
	oneVar     = regexp.MustCompile(`^var\(--([a-zA-Z0-9_-]+)\)$`)
)

// parseCSS reads the rules of a stylesheet, comments stripped. It reads the CSS these pages use and refuses the rest:
// a brace or a semicolon inside a string or a url(), and a rule nested in a rule.
func parseCSS(text string) ([]cssRule, error) {
	text = cssComment.ReplaceAllString(text, " ")
	for _, s := range append(cssString.FindAllString(text, -1), cssURL.FindAllString(text, -1)...) {
		if strings.ContainsAny(s, "{};") {
			return nil, fmt.Errorf("%s holds a brace or a semicolon, which this parser does not read", s)
		}
	}
	return parseCSSBlock(text, nil)
}

func parseCSSBlock(s string, at []string) ([]cssRule, error) {
	var rules []cssRule
	for {
		s = strings.TrimSpace(s)
		if s == "" {
			return rules, nil
		}
		open, semi := strings.IndexByte(s, '{'), strings.IndexByte(s, ';')
		if strings.HasPrefix(s, "@") && semi >= 0 && (open < 0 || semi < open) { // @import, @charset: a statement
			rules = append(rules, cssRule{at: at, sel: strings.TrimSpace(s[:semi])})
			s = s[semi+1:]
			continue
		}
		if open < 0 {
			return nil, fmt.Errorf("text outside a rule: %.60q", s)
		}
		end, depth := -1, 0
		for i := open; i < len(s) && end < 0; i++ {
			switch s[i] {
			case '{':
				depth++
			case '}':
				if depth--; depth == 0 {
					end = i
				}
			}
		}
		if end < 0 {
			return nil, fmt.Errorf("the rule %.60q never closes", s)
		}
		head, body := strings.Join(strings.Fields(s[:open]), " "), s[open+1:end]
		s = s[end+1:]
		if head == "" {
			return nil, fmt.Errorf("a block with no selector: %.60q", body)
		}
		if strings.HasPrefix(head, "@") && head != "@font-face" { // @media, @supports: a group of rules
			inner, err := parseCSSBlock(body, append(slices.Clone(at), head))
			if err != nil {
				return nil, err
			}
			rules = append(rules, inner...)
			continue
		}
		if strings.Contains(body, "{") {
			return nil, fmt.Errorf("%s holds a nested rule, which this parser does not read", head)
		}
		r := cssRule{at: at, sel: head}
		for _, d := range strings.Split(body, ";") {
			if d = strings.TrimSpace(d); d == "" {
				continue
			}
			prop, value, ok := strings.Cut(d, ":")
			if !ok {
				return nil, fmt.Errorf("%s: %q is no declaration", head, d)
			}
			r.decls = append(r.decls, cssDecl{strings.ToLower(strings.TrimSpace(prop)), strings.Join(strings.Fields(value), " ")})
		}
		rules = append(rules, r)
	}
}

func mustCSS(t *testing.T, name, text string) []cssRule {
	t.Helper()
	rules, err := parseCSS(text)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return rules
}

// tokens are what tokens.css defines: every custom property, the colour tokens of each mode from the two generated
// rules, and the first family of each font token.
type tokens struct {
	defined  map[string]bool
	colour   map[string]map[string]string // mode, token, hex
	families map[string]bool
}

var (
	hexColour = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	modes     = []string{"dark", "light"}
)

func readTokens(t *testing.T) tokens {
	t.Helper()
	tk := tokens{defined: map[string]bool{}, colour: map[string]map[string]string{}, families: map[string]bool{}}
	for _, r := range mustCSS(t, "tokens.css", string(read(t, "tokens.css"))) {
		var mode string
		if m := regexp.MustCompile(`^:root\[data-theme="(light|dark)"\]$`).FindStringSubmatch(r.sel); m != nil && len(r.at) == 0 {
			mode = m[1]
			tk.colour[mode] = map[string]string{}
		}
		for _, d := range r.decls {
			name, ok := strings.CutPrefix(d.prop, "--")
			if !ok {
				continue
			}
			tk.defined[name] = true
			if mode != "" && hexColour.MatchString(d.value) {
				tk.colour[mode][name] = d.value
			}
			if strings.HasPrefix(name, "font-") {
				first, _, _ := strings.Cut(d.value, ",")
				tk.families[strings.Trim(strings.TrimSpace(first), `'"`)] = true
			}
		}
	}
	if len(tk.colour["light"]) == 0 || len(tk.colour["dark"]) == 0 {
		t.Fatalf("tokens.css gives no colour for a mode: light %d, dark %d", len(tk.colour["light"]), len(tk.colour["dark"]))
	}
	for name := range tk.colour["dark"] {
		if _, ok := tk.colour["light"][name]; !ok || len(tk.colour["light"]) != len(tk.colour["dark"]) {
			t.Fatalf("tokens.css gives --%s, or another colour, in one mode only", name)
		}
	}
	return tk
}

// luminance is the relative luminance of a colour, as WCAG 2 defines it.
func luminance(hex string) float64 {
	var c [3]float64
	for i := range c {
		n, err := strconv.ParseUint(hex[1+2*i:3+2*i], 16, 8)
		if err != nil {
			panic(err) // readTokens keeps only #RRGGBB
		}
		v := float64(n) / 255
		if v <= 0.04045 {
			c[i] = v / 12.92
		} else {
			c[i] = math.Pow((v+0.055)/1.055, 2.4)
		}
	}
	return 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2]
}

// contrast is the WCAG contrast ratio of two colours, from 1 to 21.
func contrast(a, b string) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// The named colours of CSS (CSS Color Module Level 4, 148 names) and its system colours. transparent, currentColor and
// inherit are in neither list: a stylesheet may use them.
var namedColours = strings.Fields(`aliceblue antiquewhite aqua aquamarine azure beige bisque black blanchedalmond blue
	blueviolet brown burlywood cadetblue chartreuse chocolate coral cornflowerblue cornsilk crimson cyan darkblue darkcyan
	darkgoldenrod darkgray darkgreen darkgrey darkkhaki darkmagenta darkolivegreen darkorange darkorchid darkred
	darksalmon darkseagreen darkslateblue darkslategray darkslategrey darkturquoise darkviolet deeppink deepskyblue dimgray
	dimgrey dodgerblue firebrick floralwhite forestgreen fuchsia gainsboro ghostwhite gold goldenrod gray green
	greenyellow grey honeydew hotpink indianred indigo ivory khaki lavender lavenderblush lawngreen lemonchiffon lightblue
	lightcoral lightcyan lightgoldenrodyellow lightgray lightgreen lightgrey lightpink lightsalmon lightseagreen
	lightskyblue lightslategray lightslategrey lightsteelblue lightyellow lime limegreen linen magenta maroon
	mediumaquamarine mediumblue mediumorchid mediumpurple mediumseagreen mediumslateblue mediumspringgreen mediumturquoise
	mediumvioletred midnightblue mintcream mistyrose moccasin navajowhite navy oldlace olive olivedrab orange orangered
	orchid palegoldenrod palegreen paleturquoise palevioletred papayawhip peachpuff peru pink plum powderblue purple
	rebeccapurple red rosybrown royalblue saddlebrown salmon sandybrown seagreen seashell sienna silver skyblue slateblue
	slategray slategrey snow springgreen steelblue tan teal thistle tomato turquoise violet wheat white whitesmoke yellow
	yellowgreen`)

var systemColours = strings.Fields(`accentcolor accentcolortext activetext buttonborder buttonface buttontext canvas
	canvastext field fieldtext graytext highlight highlighttext linktext mark marktext selecteditem selecteditemtext
	visitedtext`)

var (
	hexInValue   = regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`)
	colourFunc   = regexp.MustCompile(`(?i)(?:^|[^a-z0-9_-])(rgba?|hsla?|hwb|lab|lch|oklab|oklch|color|color-mix|light-dark|device-cmyk)\(`)
	cssIdent     = regexp.MustCompile(`-{0,2}[a-zA-Z_][a-zA-Z0-9_-]*`)
	fontVar      = regexp.MustCompile(`^var\(--font-[a-z-]+\)$`)
	fontShortVar = regexp.MustCompile(`(^| )var\(--font-[a-z-]+\)$`)
)

// colourFaults says where a stylesheet names a colour or a font family itself: a hex colour, a colour function, a named
// or system colour, a font-family or a font that is not a var(--font-…) of tokens.css. A @font-face rule defines a
// family and so must name one: the first family of a font token.
func colourFaults(rules []cssRule, tk tokens) []string {
	var faults []string
	names := map[string]bool{}
	for _, n := range slices.Concat(namedColours, systemColours) {
		names[n] = true
	}
	for _, r := range rules {
		for _, d := range r.decls {
			where := fmt.Sprintf("%s { %s: %s }", r, d.prop, d.value)
			switch {
			case d.prop == "font-family" && r.sel == "@font-face":
				if family := strings.Trim(d.value, `'"`); !tk.families[family] {
					faults = append(faults, where+": no font token of tokens.css starts with the family "+family)
				}
				continue
			case d.prop == "font-family" && d.value != "inherit" && !fontVar.MatchString(d.value):
				faults = append(faults, where+": a font-family is a var(--font-…)")
			case d.prop == "font" && d.value != "inherit" && !fontShortVar.MatchString(d.value):
				faults = append(faults, where+": a font ends with a var(--font-…)")
			}
			bare := cssURL.ReplaceAllString(cssString.ReplaceAllString(d.value, " "), " ")
			if m := hexInValue.FindString(bare); m != "" {
				faults = append(faults, where+": the hex colour "+m)
			}
			if m := colourFunc.FindStringSubmatch(bare); m != nil {
				faults = append(faults, where+": the colour function "+m[1]+"(")
			}
			for _, id := range cssIdent.FindAllString(bare, -1) {
				if !strings.HasPrefix(id, "--") && names[strings.ToLower(strings.TrimPrefix(id, "-"))] {
					faults = append(faults, where+": the named colour "+id)
				}
			}
		}
	}
	return faults
}

// expectFaults fails when the faults a check found do not each hold one of want, in order and with no other.
func expectFaults(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("want %d faults %q, got %d:\n%s", len(want), want, len(got), strings.Join(got, "\n"))
	}
	for i := range want {
		if !strings.Contains(got[i], want[i]) {
			t.Errorf("fault %d is %q, want one that holds %q", i, got[i], want[i])
		}
	}
}

// page.css holds no hex colour, rgb(, hsl(, named colour or font-family but through a var(--…) (spec §3.7).
func TestStyleNamesNoColour(t *testing.T) {
	if len(namedColours) != 148 {
		t.Fatalf("the list of named colours has %d names, CSS has 148", len(namedColours))
	}
	tk := readTokens(t)
	rules := mustCSS(t, "page.css", string(read(t, "page.css")))
	for _, f := range colourFaults(rules, tk) {
		t.Error("page.css: " + f)
	}
	var faces, families int
	for _, r := range rules {
		for _, d := range r.decls {
			if d.prop == "font-family" || d.prop == "font" {
				families++
			}
		}
		if r.sel == "@font-face" {
			faces++
		}
	}
	if faces != 4 || families <= faces {
		t.Errorf("page.css has %d @font-face rules and %d other uses of a font: want the 4 font files, and a use of them", faces, families-faces)
	}
	if stripped := cssComment.ReplaceAllString(string(read(t, "page.css")), " "); strings.Contains(stripped, "rgb(") || strings.Contains(stripped, "hsl(") {
		t.Error("page.css holds rgb( or hsl( outside a comment")
	}

	for name, c := range map[string]struct{ css, want string }{
		"refuses a hex colour":                 {`p { color: #0B0D12; }`, "the hex colour #0B0D12"},
		"refuses a short hex colour":           {`p { border: 1px solid #fff; }`, "the hex colour #fff"},
		"refuses rgb(":                         {`p { background: rgb(0 0 0 / 50%); }`, "the colour function rgb("},
		"refuses rgba(":                        {`p { box-shadow: 0 0 2px rgba(0,0,0,.5); }`, "the colour function rgba("},
		"refuses hsl(":                         {`p { color: hsl(20 100% 50%); }`, "the colour function hsl("},
		"refuses oklch(":                       {`p { color: oklch(60% 0.2 40); }`, "the colour function oklch("},
		"refuses color-mix(":                   {`p { color: color-mix(in srgb, var(--text), var(--bg)); }`, "the colour function color-mix("},
		"refuses a named colour":               {`p { color: red; }`, "the named colour red"},
		"refuses a named colour in any case":   {`p { outline: 2px solid RebeccaPurple; }`, "the named colour RebeccaPurple"},
		"refuses a named colour as a fallback": {`p { color: var(--text, white); }`, "the named colour white"},
		"refuses a system colour":              {`p { color: CanvasText; }`, "the named colour CanvasText"},
		"refuses a colour inside a group":      {`@media (min-width: 1px) { p { color: tomato; } }`, "the named colour tomato"},
		"refuses a font family by name":        {`p { font-family: Arial, sans-serif; }`, "a font-family is a var(--font-…)"},
		"refuses a family after the token":     {`p { font-family: var(--font-ui), Arial; }`, "a font-family is a var(--font-…)"},
		"refuses a font with a family by name": {`p { font: 14px/1.4 Georgia; }`, "a font ends with a var(--font-…)"},
		"refuses a face tokens.css has not":    {`@font-face { font-family: 'Comic'; src: url(fonts/x.woff2); }`, "starts with the family Comic"},
	} {
		t.Run(name, func(t *testing.T) { expectFaults(t, colourFaults(mustCSS(t, name, c.css), tk), c.want) })
	}
	t.Run("accepts the tokens and the words that are no colour", func(t *testing.T) {
		expectFaults(t, colourFaults(mustCSS(t, "", `@font-face { font-family: 'Inter'; src: url(fonts/Inter-Regular.woff2) format('woff2'); }
			#face, #add { color: var(--text); background: transparent; border-color: currentColor; fill: inherit; }
			p { font: var(--weight-ui) var(--size-ui)/var(--leading-ui) var(--font-ui); font-family: var(--font-mono); white-space: pre; }`), tk))
	})
}

// What a declaration that holds a colour token is, to the contrast check.
const (
	useText  = 4.5 // text on its background
	useShape = 3.0 // a shape that carries meaning on its background
)

var (
	svgText     = regexp.MustCompile(`(^|[\s>+~,(])(text|tspan)\b`)
	noColourVal = []string{"inherit", "currentcolor", "transparent", "none", "initial", "unset"}
)

// contrastFaults holds the convention page.css states at its top. A rule that sets color, fill, stroke, outline or
// outline-color, or a border in a colour other than --border (which is decoration), names what the element sits on in
// a custom property of that same rule, --on: var(--token); the two tokens then have, in both modes, a WCAG contrast
// ratio of 4.5 or more for text (color, and the fill of SVG text) and 3 or more for a shape. A rule that sets a
// background sets color too, and its --on is that background, so every pair of a text and a background the stylesheet
// uses together is one the check computes. A colour token anywhere else is a fault, and so is a var(--…) that
// tokens.css does not define.
func contrastFaults(rules []cssRule, tk tokens) []string {
	var faults []string
	isColour := func(name string) bool { _, ok := tk.colour["dark"][name]; return ok }
	for _, r := range rules {
		fault := func(format string, args ...any) {
			faults = append(faults, r.String()+": "+fmt.Sprintf(format, args...))
		}
		var on, background string
		var setsColor bool
		for _, d := range r.decls {
			for _, m := range cssVar.FindAllStringSubmatch(d.value, -1) {
				if !tk.defined[m[1]] {
					fault("%s names --%s, which tokens.css does not define", d.prop, m[1])
				}
			}
			if d.prop == "--on" {
				if m := oneVar.FindStringSubmatch(d.value); m != nil && isColour(m[1]) {
					on = m[1]
				} else {
					fault("--on is %q, want one colour token as var(--token)", d.value)
				}
			}
		}
		check := func(prop, token string, min float64) {
			if on == "" {
				fault("it sets %s to --%s and names no background: add --on: var(--token)", prop, token)
				return
			}
			for _, mode := range modes {
				if got := contrast(tk.colour[mode][token], tk.colour[mode][on]); got < min {
					fault("%s --%s on --%s is %.2f:1 in %s mode, want %.1f:1 or more", prop, token, on, got, mode, min)
				}
			}
		}
		for _, d := range r.decls {
			if d.prop == "--on" {
				continue
			}
			var used []string
			for _, m := range cssVar.FindAllStringSubmatch(d.value, -1) {
				if isColour(m[1]) {
					used = append(used, m[1])
				}
			}
			needsOne := func(min float64) {
				switch {
				case len(used) == 1 && oneVar.MatchString(d.value):
					check(d.prop, used[0], min)
				case len(used) == 0 && slices.Contains(noColourVal, strings.ToLower(d.value)):
				default:
					fault("%s is %q, want one colour token as var(--token)", d.prop, d.value)
				}
			}
			switch {
			case strings.HasPrefix(d.prop, "--"):
				if len(used) > 0 {
					fault("%s holds a colour, which hides it from this check: only --on may", d.prop)
				}
			case d.prop == "color":
				setsColor = setsColor || len(used) == 1 // color: inherit is no colour of the rule's own
				needsOne(useText)
			case d.prop == "fill" && svgText.MatchString(r.sel):
				needsOne(useText)
			case d.prop == "fill", d.prop == "stroke", d.prop == "outline-color":
				needsOne(useShape)
			case d.prop == "outline":
				for _, token := range used {
					check(d.prop, token, useShape)
				}
			case d.prop == "border" || strings.HasPrefix(d.prop, "border-"):
				for _, token := range used {
					if token != "border" {
						check(d.prop, token, useShape)
					}
				}
			case d.prop == "background" || d.prop == "background-color":
				switch {
				case len(used) == 1 && oneVar.MatchString(d.value):
					background = used[0]
				case len(used) == 0 && slices.Contains(noColourVal, strings.ToLower(d.value)):
				default:
					fault("%s is %q, want one colour token as var(--token)", d.prop, d.value)
				}
			case len(used) > 0:
				fault("%s uses the colour --%s, and this check does not know what %s is on", d.prop, used[0], d.prop)
			}
		}
		switch {
		case background != "" && !setsColor:
			fault("it sets the background --%s and no color: set the colour of the text that sits on it", background)
		case background != "" && on != "" && on != background:
			fault("--on names --%s, and the rule's own background is --%s", on, background)
		}
	}
	return faults
}

// For both modes, every pair of text and background page.css uses together is 4.5:1 or more, and every stroke and
// outline on its background 3:1 or more, computed from tokens.css (spec §3.7).
func TestContrast(t *testing.T) {
	tk := readTokens(t)
	// The identity guide's own table, as a check of the arithmetic: text, muted and accent-text on bg, on-accent on accent.
	for _, c := range []struct {
		a, b        string
		dark, light float64
	}{{"text", "bg", 16.9, 19.4}, {"muted", "bg", 7.6, 7.2}, {"accent-text", "bg", 5.9, 5.8}, {"on-accent", "accent", 5.9, 5.9}, {"accent", "bg", 5.9, 3.3}} {
		for mode, want := range map[string]float64{"dark": c.dark, "light": c.light} {
			if got := math.Round(contrast(tk.colour[mode][c.a], tk.colour[mode][c.b])*10) / 10; got != want {
				t.Errorf("%s on %s in %s mode is %.1f:1, the identity guide says %.1f:1", c.a, c.b, mode, got, want)
			}
		}
	}

	rules := mustCSS(t, "page.css", string(read(t, "page.css")))
	for _, f := range contrastFaults(rules, tk) {
		t.Error("page.css: " + f)
	}
	var texts, shapes int
	for _, r := range rules {
		for _, d := range r.decls {
			switch d.prop {
			case "color":
				texts++
			case "outline", "outline-color":
				shapes++
			}
		}
	}
	if texts == 0 || shapes == 0 {
		t.Errorf("page.css sets a color in %d declarations and an outline in %d: the check had nothing to compute", texts, shapes)
	}

	for name, c := range map[string]struct {
		css  string
		want []string
	}{
		"refuses a color with no background named":   {`p { color: var(--muted); }`, []string{"sets color to --muted and names no background"}},
		"refuses a text pair under 4.5 in one mode":  {`p { color: var(--warn); --on: var(--surface); }`, []string{"color --warn on --surface is 4.46:1 in light mode"}},
		"refuses a text pair under 4.5 in the other": {`p { color: var(--text); --on: var(--accent); }`, []string{"color --text on --accent is 2.86:1 in dark mode"}},
		"refuses a text pair under 4.5 in both": {`p { color: var(--border); --on: var(--bg); }`,
			[]string{"color --border on --bg is 1.47:1 in dark mode", "color --border on --bg is 1.38:1 in light mode"}},
		"refuses a stroke under 3":                           {`path { stroke: var(--border); --on: var(--surface); }`, []string{"1.35:1 in dark mode", "1.26:1 in light mode"}},
		"refuses a fill under 3":                             {`rect { fill: var(--surface); --on: var(--bg); }`, []string{"1.08:1 in dark mode", "1.09:1 in light mode"}},
		"refuses the fill of text under 4.5":                 {`svg text { fill: var(--accent); --on: var(--bg); }`, []string{"fill --accent on --bg is 3.30:1 in light mode, want 4.5:1"}},
		"refuses an outline under 3":                         {`a:focus { outline: 2px solid var(--border); --on: var(--bg); }`, []string{"outline --border on --bg is 1.47:1", "1.38:1"}},
		"refuses an outline-color under 3":                   {`a:focus { outline-color: var(--accent); --on: var(--border); }`, []string{"outline-color --accent on --border is 2.40:1 in light mode"}},
		"refuses a meaning border under 3":                   {`li { border-left: 3px solid var(--surface); --on: var(--bg); }`, []string{"border-left --surface on --bg is 1.08:1", "1.09:1"}},
		"refuses a meaning border with no --on":              {`li { border-color: var(--text); }`, []string{"sets border-color to --text and names no background"}},
		"refuses a token tokens.css has not":                 {`p { color: var(--ink); --on: var(--bg); }`, []string{"color names --ink, which tokens.css does not define", `color is "var(--ink)"`}},
		"refuses a size tokens.css has not":                  {`p { padding: var(--space-2); }`, []string{"padding names --space-2, which tokens.css does not define"}},
		"refuses a background with no color":                 {`aside { background: var(--surface); }`, []string{"sets the background --surface and no color"}},
		"refuses a background with a color it does not name": {`aside { background: var(--surface); color: inherit; }`, []string{"sets the background --surface and no color"}},
		"refuses --on that is not the rule's background": {`aside { background: var(--surface); color: var(--text); --on: var(--bg); }`,
			[]string{"--on names --bg, and the rule's own background is --surface"}},
		"refuses --on that is no colour token": {`p { color: var(--text); --on: var(--size-ui); }`, []string{"--on is", "names no background"}},
		"refuses a colour in another property": {`p { box-shadow: 0 0 0 2px var(--accent); }`, []string{"box-shadow uses the colour --accent"}},
		"refuses a colour behind a new name":   {`p { --ink: var(--border); }`, []string{"--ink holds a colour"}},
		"refuses a color that is no one token": {`p { color: var(--text, var(--muted)); --on: var(--bg); }`, []string{"want one colour token"}},
		"refuses a pair inside a group":        {`@media (min-width: 1px) { p { color: var(--warn); --on: var(--surface); } }`, []string{"@media (min-width: 1px) p: color --warn on --surface is 4.46:1"}},
	} {
		t.Run(name, func(t *testing.T) { expectFaults(t, contrastFaults(mustCSS(t, name, c.css), tk), c.want...) })
	}
	t.Run("accepts the pairs that reach their ratio", func(t *testing.T) {
		expectFaults(t, contrastFaults(mustCSS(t, "", `body { background: var(--bg); color: var(--text); --on: var(--bg); }
			.go { background: var(--accent); color: var(--on-accent); --on: var(--accent); }
			.gate { fill: var(--accent); stroke: var(--text); --on: var(--bg); }
			svg text { fill: var(--muted); --on: var(--surface); }
			a:focus-visible { outline: 2px solid var(--text); outline-offset: 2px; --on: var(--surface); }
			hr { border: 0; border-top: 1px solid var(--border); }
			button { color: inherit; background: transparent; padding: var(--size-caption); }`), tk))
	})
}

// A tag of a page and its attributes, as the scanner below reads them.
type htmlTag struct {
	name  string
	attrs map[string]string
}

var (
	htmlOpenTag  = regexp.MustCompile(`(?s)<([a-zA-Z][a-zA-Z0-9]*)((?:\s+[^\s=<>/"']+(?:\s*=\s*(?:"[^"<>]*"|'[^'<>]*'|[^\s"'=<>` + "`" + `]+))?)*)\s*/?>`)
	htmlAttr     = regexp.MustCompile(`(?s)([^\s=<>/"']+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>` + "`" + `]+)))?`)
	htmlCloseTag = regexp.MustCompile(`</[a-zA-Z][a-zA-Z0-9]*\s*>`)
	htmlComment  = regexp.MustCompile(`(?s)<!--.*?-->`)
	htmlDoctype  = regexp.MustCompile(`(?i)^\s*<!doctype html>`)
)

// scanHTML reads the tags of a page. It reads the plain markup page.html is written in, and gives an error for
// anything else that opens with "<": a tag it cannot read is a tag it cannot check.
func scanHTML(page string) ([]htmlTag, error) {
	var tags []htmlTag
	for _, m := range htmlOpenTag.FindAllStringSubmatch(page, -1) {
		tag := htmlTag{name: strings.ToLower(m[1]), attrs: map[string]string{}}
		for _, a := range htmlAttr.FindAllStringSubmatch(m[2], -1) {
			name := strings.ToLower(a[1])
			if _, twice := tag.attrs[name]; twice {
				return nil, fmt.Errorf("<%s> has the attribute %s twice", tag.name, name)
			}
			tag.attrs[name] = a[2] + a[3] + a[4]
		}
		tags = append(tags, tag)
	}
	rest := htmlDoctype.ReplaceAllString(page, "")
	for _, re := range []*regexp.Regexp{htmlComment, htmlOpenTag, htmlCloseTag} {
		rest = re.ReplaceAllString(rest, "")
	}
	if i := strings.IndexByte(rest, '<'); i >= 0 {
		return nil, fmt.Errorf("the scanner cannot read the markup at %.60q", rest[i:])
	}
	return tags, nil
}

// The attributes of a page that name something to load or to go to.
var loadAttrs = []string{"src", "href", "srcset", "action", "formaction", "data", "poster", "ping", "manifest", "background", "xlink:href"}

// ownFile says why ref is not a file of the page under base ("a/" for the page, "" for a stylesheet beside its files).
func ownFile(ref, base string, assets fs.FS) string {
	name, ok := strings.CutPrefix(ref, base)
	switch {
	case !ok:
		return "is not a relative path under " + base
	case !fs.ValidPath(name) || name == ".":
		return "is not a plain path under " + base
	}
	if info, err := fs.Stat(assets, name); err != nil || !info.Mode().IsRegular() {
		return "names no file of the page"
	}
	return ""
}

// loadFaults says where a page loads, or links to, anything but its own files: every src and href is a relative path
// under a/ that names a file the a/ route serves.
func loadFaults(page string, assets fs.FS) []string {
	tags, err := scanHTML(page)
	if err != nil {
		return []string{err.Error()}
	}
	var faults []string
	for _, tag := range tags {
		if tag.name == "base" {
			faults = append(faults, "<base> changes where every path leads")
		}
		if _, ok := tag.attrs["http-equiv"]; ok {
			faults = append(faults, "<meta http-equiv> can send the page elsewhere")
		}
		for _, a := range loadAttrs {
			if ref, ok := tag.attrs[a]; ok {
				if why := ownFile(ref, "a/", assets); why != "" {
					faults = append(faults, fmt.Sprintf("<%s %s=%q> %s", tag.name, a, ref, why))
				}
			}
		}
	}
	return faults
}

var (
	jsScheme   = regexp.MustCompile(`(?i)['"` + "`" + `]\s*(?:[a-z][a-z0-9+.-]*:(?://)?[a-z0-9/]|//)`)
	jsRooted   = regexp.MustCompile(`['"` + "`" + `]/[a-zA-Z0-9_.-]`)
	jsFetch    = regexp.MustCompile(`\bfetch\s*\(\s*(.{0,6})`)
	jsOther    = regexp.MustCompile(`\b(XMLHttpRequest|WebSocket|EventSource|sendBeacon|importScripts|Worker|import)\b`)
	jsFetchAPI = regexp.MustCompile(`^['"]api/`)
)

// reachFaults says where a script reaches for anything but the api/ route, by a relative path: an address with a
// scheme or a host, a path from the root, a fetch whose address does not start with the text 'api/, or another way
// to ask a server.
func reachFaults(js string) []string {
	var faults []string
	if m := jsScheme.FindString(js); m != "" {
		faults = append(faults, "an address with a scheme or a host: "+m)
	}
	if m := jsRooted.FindString(js); m != "" {
		faults = append(faults, "a path from the root: "+m)
	}
	for _, m := range jsFetch.FindAllStringSubmatch(js, -1) {
		if !jsFetchAPI.MatchString(m[1]) {
			faults = append(faults, "a fetch that does not start with the text 'api/: fetch("+m[1])
		}
	}
	if m := jsOther.FindString(js); m != "" {
		faults = append(faults, "another way to ask a server: "+m)
	}
	return faults
}

// Every src and href of page.html is a relative path under a/, and what the page's files name in turn is theirs too
// (spec §3.5: the policy lets the page read the a/ and api/ routes and nothing else).
func TestPageLoadsOwnFilesOnly(t *testing.T) {
	assets := Assets()
	page := pageHTML(t)
	for _, f := range loadFaults(page, assets) {
		t.Error("page.html: " + f)
	}
	tags, err := scanHTML(page)
	if err != nil {
		t.Fatal(err)
	}
	loaded := map[string]bool{}
	for _, tag := range tags {
		for _, a := range []string{"src", "href"} {
			if ref, ok := tag.attrs[a]; ok {
				loaded[tag.name+" "+ref] = true
			}
		}
	}
	for _, want := range []string{"link a/tokens.css", "link a/page.css", "script a/layout.js", "script a/page.js", "link a/logo/favicon.svg",
		"link a/logo/favicon.ico", "img a/logo/ouroboric-icon.svg", "img a/logo/ouroboric-icon-dark.svg"} {
		if !loaded[want] {
			t.Errorf("page.html does not load %s", want)
		}
	}

	// The stylesheets: every url() is a file beside them, and none imports another sheet.
	var fonts []string
	for _, name := range []string{"page.css", "tokens.css"} {
		text := cssComment.ReplaceAllString(string(read(t, name)), " ")
		if strings.Contains(text, "@import") {
			t.Errorf("%s imports a stylesheet", name)
		}
		for _, m := range cssURL.FindAllStringSubmatch(text, -1) {
			ref := strings.TrimSpace(m[1] + m[2] + m[3])
			if why := ownFile(ref, "", assets); why != "" {
				t.Errorf("%s: url(%s) %s", name, ref, why)
			}
			fonts = append(fonts, ref)
		}
	}
	slices.Sort(fonts)
	if want := []string{"fonts/Inter-Regular.woff2", "fonts/Inter-SemiBold.woff2", "fonts/JetBrainsMono-Regular.woff2", "fonts/JetBrainsMono-SemiBold.woff2"}; !slices.Equal(fonts, want) {
		t.Errorf("the stylesheets load %v, want the four font files %v", fonts, want)
	}

	// The scripts: they ask the api/ route only, by a relative path.
	for _, name := range []string{"page.js", "layout.js"} {
		for _, f := range reachFaults(string(read(t, name))) {
			t.Errorf("%s: %s", name, f)
		}
	}
	if js := string(read(t, "page.js")); !strings.Contains(js, "fetch('api/store'") || !strings.Contains(js, "fetch('api/view?'") {
		t.Error("page.js does not fetch 'api/store' and 'api/view?'")
	}

	for name, c := range map[string]struct{ html, want string }{
		"refuses a script of another host":   {`<script src="https://cdn.example/x.js"></script>`, "is not a relative path under a/"},
		"refuses a host with no scheme":      {`<img src="//cdn.example/x.png" alt="">`, "is not a relative path under a/"},
		"refuses a path from the root":       {`<link rel="stylesheet" href="/g/key/a/page.css">`, "is not a relative path under a/"},
		"refuses a relative path not in a/":  {`<link rel="stylesheet" href="page.css">`, "is not a relative path under a/"},
		"refuses a way out of a/":            {`<img src="a/../page.html" alt="">`, "is not a plain path under a/"},
		"refuses a file the page has not":    {`<script src="a/other.js"></script>`, "names no file of the page"},
		"refuses a folder":                   {`<a href="a/fonts">fonts</a>`, "names no file of the page"},
		"refuses a data: picture":            {`<img src="data:image/png;base64,AAAA" alt="">`, "is not a relative path under a/"},
		"refuses a link to elsewhere":        {`<a href="https://example.com/">docs</a>`, "is not a relative path under a/"},
		"refuses a srcset":                   {`<img srcset="https://cdn.example/x.png 2x" alt="">`, "is not a relative path under a/"},
		"refuses an unquoted address":        {`<img src=https://cdn.example/x.png alt="">`, "is not a relative path under a/"},
		"refuses a base":                     {`<base href="a/tokens.css">`, "<base> changes where every path leads"},
		"refuses a refresh":                  {`<meta http-equiv="refresh" content="0; url=https://example.com/">`, "<meta http-equiv> can send the page elsewhere"},
		"refuses markup it cannot read":      {`<img src="a/tokens.css" alt="a > b" <script>`, "the scanner cannot read the markup"},
		"refuses an attribute written twice": {`<img src="a/tokens.css" src="https://cdn.example/x.png">`, "has the attribute src twice"},
	} {
		t.Run(name, func(t *testing.T) { expectFaults(t, loadFaults(c.html, assets), c.want) })
	}
	t.Run("accepts the page's own files", func(t *testing.T) {
		expectFaults(t, loadFaults(`<!doctype html><html lang="en"><!-- a note --><link rel="stylesheet" href="a/tokens.css">
			<img src='a/logo/favicon.svg' alt="" width=48><script src="a/layout.js" defer></script></html>`, assets))
	})
	for name, c := range map[string]struct {
		js   string
		want []string
	}{
		"refuses a fetch of another host": {`fetch('https://example.com/api/store')`, []string{"an address with a scheme or a host: 'https://e", "a fetch that does not start"}},
		"refuses a fetch with no scheme":  {`fetch("//example.com/api/store")`, []string{`an address with a scheme or a host: "//`, "a fetch that does not start"}},
		"refuses a fetch from the root":   {`fetch('/g/' + key + '/api/store')`, []string{"a path from the root: '/g", "a fetch that does not start"}},
		"refuses a fetch of a built path": {`fetch(path, { cache: 'no-store' })`, []string{"a fetch that does not start with the text 'api/: fetch(path"}},
		"refuses a fetch of a page file":  {`fetch('a/tokens.css')`, []string{"a fetch that does not start with the text 'api/"}},
		"refuses a socket":                {`new WebSocket(address)`, []string{"another way to ask a server: WebSocket"}},
		"refuses a beacon":                {`navigator.sendBeacon('api/store')`, []string{"another way to ask a server: sendBeacon"}},
		"refuses an import":               {`import('a/other.js')`, []string{"another way to ask a server: import"}},
	} {
		t.Run(name, func(t *testing.T) { expectFaults(t, reachFaults(c.js), c.want...) })
	}
	t.Run("accepts the two routes by a relative path", func(t *testing.T) {
		expectFaults(t, reachFaults(`fetch('api/store', { cache: 'no-store' }); fetch("api/view?" + query); var half = a / b; // a note`))
	})
}

// What a script may not hold: a way to write markup or code from text, and a way to set style or a handler that the
// page's policy refuses without a word.
var jsRefused = []struct {
	what string
	re   *regexp.Regexp
}{
	{"innerHTML", regexp.MustCompile(`innerHTML`)},
	{"outerHTML", regexp.MustCompile(`outerHTML`)},
	{"insertAdjacentHTML", regexp.MustCompile(`insertAdjacentHTML`)},
	{"document.write", regexp.MustCompile(`document\s*\.\s*write`)},
	{"another way to parse markup", regexp.MustCompile(`createContextualFragment|DOMParser|parseFromString|setHTMLUnsafe|parseHTMLUnsafe|srcdoc|\bsetHTML\b`)},
	{"eval(", regexp.MustCompile(`\beval\s*\(`)},
	{"new Function", regexp.MustCompile(`\bnew\s+Function\b|\bFunction\s*\(`)},
	{"a timer that runs text", regexp.MustCompile(`\bset(?:Timeout|Interval)\s*\(\s*['"` + "`" + `]`)},
	{"setAttribute('style'", regexp.MustCompile(`(?i)setAttribute(?:NS)?\s*\(\s*(?:null\s*,\s*)?['"` + "`" + `]style`)},
	{"an on… attribute set from the script", regexp.MustCompile(`(?i)setAttribute(?:NS)?\s*\(\s*(?:null\s*,\s*)?['"` + "`" + `]on|\.on[a-z]+\s*=[^=]|\[\s*['"` + "`" + `]on[a-z]+['"` + "`" + `]\s*\]\s*=`)},
	{"a javascript: address", regexp.MustCompile(`(?i)javascript:`)},
}

// markupFaults says where a script could write text as markup or as code.
func markupFaults(js string) []string {
	var faults []string
	for _, r := range jsRefused {
		if m := r.re.FindString(js); m != "" {
			faults = append(faults, fmt.Sprintf("%s: %q", r.what, m))
		}
	}
	return faults
}

var (
	htmlScript    = regexp.MustCompile(`(?is)<script\b([^>]*)>(.*?)</script\s*>`)
	htmlScriptTag = regexp.MustCompile(`(?i)<script\b`)
)

// inlineFaults says where a page holds script or style of its own, which the policy refuses: a script with no src or
// with a body, a <style>, a style attribute, an on… attribute, a javascript: address.
func inlineFaults(page string) []string {
	tags, err := scanHTML(page)
	if err != nil {
		return []string{err.Error()}
	}
	var faults []string
	scripts := htmlScript.FindAllStringSubmatch(page, -1)
	if n := len(htmlScriptTag.FindAllString(page, -1)); n != len(scripts) {
		faults = append(faults, fmt.Sprintf("%d <script> tags and %d that close", n, len(scripts)))
	}
	for _, m := range scripts {
		if strings.TrimSpace(m[2]) != "" {
			faults = append(faults, fmt.Sprintf("an inline script: %.40q", strings.TrimSpace(m[2])))
		}
	}
	for _, tag := range tags {
		if tag.name == "script" && tag.attrs["src"] == "" {
			faults = append(faults, "a <script> with no src")
		}
		if tag.name == "style" {
			faults = append(faults, "a <style>")
		}
		for name, value := range tag.attrs {
			switch {
			case name == "style":
				faults = append(faults, fmt.Sprintf("<%s style=%q>", tag.name, value))
			case strings.HasPrefix(name, "on"):
				faults = append(faults, fmt.Sprintf("<%s %s=%q>", tag.name, name, value))
			case strings.Contains(strings.ToLower(value), "javascript:"):
				faults = append(faults, fmt.Sprintf("<%s %s=%q>", tag.name, name, value))
			}
		}
	}
	slices.Sort(faults)
	return faults
}

// The scripts hold no innerHTML, outerHTML, insertAdjacentHTML or document.write, so a pack's text is written as text
// (spec §3.6, review focus 2); nor any way the policy of §3.5 refuses, which would fail in the browser without a word:
// a style attribute, eval, new Function, an on… attribute. page.html holds no script and no style of its own.
func TestPageWritesTextOnly(t *testing.T) {
	js := string(read(t, "page.js"))
	for _, name := range []string{"page.js", "layout.js"} {
		for _, f := range markupFaults(string(read(t, name))) {
			t.Errorf("%s: %s", name, f)
		}
	}
	if !strings.Contains(js, "textContent") {
		t.Error("page.js never writes textContent: the check had nothing to hold")
	}
	for _, f := range inlineFaults(pageHTML(t)) {
		t.Error("page.html: " + f)
	}

	for name, c := range map[string]struct{ js, want string }{
		"refuses innerHTML":                    {`el.innerHTML = view.text;`, "innerHTML"},
		"refuses outerHTML":                    {`el.outerHTML = text;`, "outerHTML"},
		"refuses insertAdjacentHTML":           {`el.insertAdjacentHTML('beforeend', text);`, "insertAdjacentHTML"},
		"refuses document.write":               {`document.write(text);`, "document.write"},
		"refuses document.writeln":             {`document . writeln(text);`, "document.write"},
		"refuses a parser of markup":           {`new DOMParser().parseFromString(text, 'text/html');`, "another way to parse markup"},
		"refuses a range that parses":          {`range.createContextualFragment(text);`, "another way to parse markup"},
		"refuses eval":                         {`eval(text);`, "eval("},
		"refuses new Function":                 {`var f = new Function('a', text);`, "new Function"},
		"refuses a timer that runs text":       {`setTimeout('go()', 10);`, "a timer that runs text"},
		"refuses a style attribute":            {`el.setAttribute('style', 'width:' + w);`, "setAttribute('style'"},
		"refuses a style attribute, any quote": {`el.setAttribute( "STYLE", css);`, "setAttribute('style'"},
		"refuses a handler attribute":          {`el.setAttribute('onclick', 'go()');`, "an on… attribute set from the script"},
		"refuses a handler property":           {`el.onclick = go;`, "an on… attribute set from the script"},
		"refuses a handler by its name":        {`el['onload'] = go;`, "an on… attribute set from the script"},
		"refuses a javascript: address":        {`a.href = 'javascript:go()';`, "a javascript: address"},
	} {
		t.Run(name, func(t *testing.T) { expectFaults(t, markupFaults(c.js), c.want) })
	}
	t.Run("accepts text, the style object and a listener", func(t *testing.T) {
		expectFaults(t, markupFaults(`el.textContent = view.text; el.style.setProperty('width', w + 'px'); el.classList.add('open');
			el.addEventListener('click', go); el.setAttribute('aria-pressed', 'true'); if (state.only === 1) { el.dataset.line = n; }`))
	})
	for name, c := range map[string]struct{ html, want string }{
		"refuses an inline script":           {`<script>start()</script>`, "a <script> with no src"},
		"refuses a script with src and body": {`<script src="a/page.js">start()</script>`, "an inline script"},
		"refuses a style element":            {`<style>p { margin: 0 }</style>`, "a <style>"},
		"refuses a style attribute":          {`<p style="margin: 0">x</p>`, `<p style="margin: 0">`},
		"refuses a handler attribute":        {`<button onclick="go()">x</button>`, `<button onclick="go()">`},
		"refuses a handler, any case":        {`<img src="a/tokens.css" ONERROR=go()>`, `<img onerror="go()">`},
		"refuses a javascript: address":      {`<a href="JavaScript:go()">x</a>`, `<a href="JavaScript:go()">`},
		"refuses a script that never closes": {`<script src="a/page.js">`, "1 <script> tags and 0 that close"},
	} {
		t.Run(name, func(t *testing.T) {
			got := inlineFaults(c.html)
			if !slices.ContainsFunc(got, func(f string) bool { return strings.Contains(f, c.want) }) {
				t.Errorf("want a fault that holds %q, got %q", c.want, got)
			}
		})
	}
	t.Run("accepts a page that loads its script and style", func(t *testing.T) {
		expectFaults(t, inlineFaults(`<!doctype html><link rel="stylesheet" href="a/page.css"><script src="a/page.js"></script>
			<button type="button" aria-pressed="false" class="one">File</button>`))
	})
}

// The frame gives the next task what it fills, drawMap(view) and pick(id) in page.js and the four areas, and gives a
// person who does not see the page, or does not use a mouse, the same page: the landmarks, a name for every control,
// the state of the file toggle, and the verdict said when it changes.
func TestPageHasItsAreas(t *testing.T) {
	tags, err := scanHTML(pageHTML(t))
	if err != nil {
		t.Fatal(err)
	}
	byID, byName := map[string]htmlTag{}, map[string][]htmlTag{}
	for _, tag := range tags {
		if id, ok := tag.attrs["id"]; ok {
			if _, twice := byID[id]; twice {
				t.Errorf("the id %s is on two elements", id)
			}
			byID[id] = tag
		}
		byName[tag.name] = append(byName[tag.name], tag)
	}
	for _, id := range []string{"map", "fields", "file", "verdict"} {
		if _, ok := byID[id]; !ok {
			t.Errorf("page.html has no #%s", id)
		}
	}
	js := string(read(t, "page.js"))
	for _, fn := range []string{"function drawMap(view)", "function pick(id)"} {
		if !strings.Contains(js, fn) {
			t.Errorf("page.js has no %s", fn)
		}
	}
	if strings.Contains(js, "import ") || strings.Contains(js, "export ") || strings.Contains(js, "require(") {
		t.Error("page.js is a plain script: no import, export or require")
	}

	if len(byName["html"]) != 1 || byName["html"][0].attrs["lang"] != "en" {
		t.Error(`page.html is not <html lang="en">`)
	}
	for _, landmark := range []string{"header", "nav", "main"} {
		if len(byName[landmark]) != 1 {
			t.Errorf("page.html has %d <%s>, want 1", len(byName[landmark]), landmark)
		}
	}
	if byID["verdict"].attrs["aria-live"] != "polite" {
		t.Error(`#verdict is not aria-live="polite"`)
	}
	if got := byID["file-toggle"]; got.name != "button" || got.attrs["aria-pressed"] == "" || got.attrs["aria-controls"] != "file" {
		t.Errorf(`the file toggle is %v, want a <button id="file-toggle"> with aria-pressed and aria-controls="file"`, got)
	}
	for _, img := range byName["img"] {
		if alt, ok := img.attrs["alt"]; !ok || alt != "" || img.attrs["width"] != "48" || img.attrs["height"] != "48" {
			t.Errorf(`the mark %v is not 48 by 48 with an empty alt`, img.attrs)
		}
	}
	var modeChoices []string
	for _, in := range byName["input"] {
		if in.attrs["type"] == "radio" && in.attrs["name"] == "mode" {
			modeChoices = append(modeChoices, in.attrs["value"])
		}
	}
	if !slices.Equal(modeChoices, []string{"light", "dark", "system"}) {
		t.Errorf("the mode control's choices are %v, want light, dark and system", modeChoices)
	}
	if got := byID["mode"]; got.attrs["role"] != "radiogroup" || got.attrs["aria-label"] == "" {
		t.Errorf("the mode control is %v, want a named group of its three choices", got)
	}
	for _, b := range byName["button"] {
		if b.attrs["type"] != "button" {
			t.Errorf("the button %v is not type=button", b.attrs)
		}
	}
	if got := byID["realm"]; got.name != "select" {
		t.Errorf("the realm picker is %v, want a <select id=\"realm\">", got)
	}
	var labelled bool
	for _, l := range byName["label"] {
		labelled = labelled || l.attrs["for"] == "realm"
	}
	if !labelled {
		t.Error("the realm picker has no <label for=\"realm\">")
	}
	if page := pageHTML(t); !strings.Contains(page, "<title>Graph editor</title>") || !regexp.MustCompile(`<h1[^>]*>Graph editor</h1>`).MatchString(page) {
		t.Error("the page's title and its visible title are not both Graph editor")
	}

	css := cssComment.ReplaceAllString(string(read(t, "page.css")), " ")
	for _, want := range []string{"prefers-reduced-motion", ":focus-visible", `[data-logo="light"]`, `[data-logo="dark"]`} {
		if !strings.Contains(css, want) {
			t.Errorf("page.css has no %s", want)
		}
	}
}
