package graphserve

import (
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The rules of the page's stylesheet (spec §3.7), read from the embedded files, so from what is served: page.css
// names no colour and no font but through a token, and every colour it uses is readable on the background it sits on
// in both modes. The rules of the page and its script are in page_test.go.
//
// Each test checks the page's files and then, in subtests named "refuses …", shows its check a file that breaks one
// rule: a check that accepts everything would pass the first part and fail the second.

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
	cssString = regexp.MustCompile(`"[^"]*"|'[^']*'`)
	cssURL    = regexp.MustCompile(`url\(\s*(?:"([^"]*)"|'([^']*)'|([^)]*))\)`)
	cssVar    = regexp.MustCompile(`var\(\s*--([a-zA-Z0-9_-]+)`)
	oneVar    = regexp.MustCompile(`^var\(--([a-zA-Z0-9_-]+)\)$`)
)

// stripCSSComments takes the comments out of a stylesheet with its strings in mind: a quote inside a comment opens no
// string, and a /* inside a string would open no comment. It refuses what could hide a declaration from the checks: a
// string that holds /*, an escape or the end of its line, a string or a comment that does not close.
func stripCSSComments(text string) (string, error) {
	var out strings.Builder
	for i := 0; i < len(text); {
		switch c := text[i]; {
		case strings.HasPrefix(text[i:], "/*"):
			end := strings.Index(text[i+2:], "*/")
			if end < 0 {
				return "", fmt.Errorf("the comment %.30q does not close", text[i:])
			}
			out.WriteByte(' ')
			i += end + 4
		case c == '"' || c == '\'':
			end := strings.IndexByte(text[i+1:], c)
			if end < 0 {
				return "", fmt.Errorf("the string %.30q does not close", text[i:])
			}
			s := text[i : i+end+2]
			if strings.Contains(s, "/*") || strings.ContainsAny(s, "\\\n") {
				return "", fmt.Errorf("the string %.30q holds /*, an escape or the end of a line, which this parser does not read", s)
			}
			out.WriteString(s)
			i += len(s)
		default:
			out.WriteByte(c)
			i++
		}
	}
	return out.String(), nil
}

// cssText is a stylesheet of the page with its comments stripped.
func cssText(t *testing.T, name string) string {
	t.Helper()
	text, err := stripCSSComments(string(read(t, name)))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return text
}

// parseCSS reads the rules of a stylesheet, comments stripped. It reads the CSS these pages use and refuses the rest:
// a brace or a semicolon inside a string or a url(), and a rule nested in a rule.
func parseCSS(text string) ([]cssRule, error) {
	text, err := stripCSSComments(text)
	if err != nil {
		return nil, err
	}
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
// rules, and the first family of each of the two font tokens the page may use, --font-ui and --font-mono (spec §3.7).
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
			if name == "font-ui" || name == "font-mono" {
				first, _, _ := strings.Cut(d.value, ",")
				tk.families[strings.Trim(strings.TrimSpace(first), `'"`)] = true
			}
		}
	}
	if len(tk.families) != 2 {
		t.Fatalf("tokens.css gives --font-ui and --font-mono %d first families, want 2: %v", len(tk.families), tk.families)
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
	hexInValue = regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`)
	colourFunc = regexp.MustCompile(`(?i)(?:^|[^a-z0-9_-])(rgba?|hsla?|hwb|lab|lch|oklab|oklch|color|color-mix|light-dark|device-cmyk)\(`)
	cssIdent   = regexp.MustCompile(`-{0,2}[a-zA-Z_][a-zA-Z0-9_-]*`)
	fontVar    = regexp.MustCompile(`^var\(--font-(?:ui|mono)\)$`)
	fontPart   = regexp.MustCompile(`^(?:var\(--[a-z0-9-]+\)|[0-9]*\.?[0-9]+(?:[a-z]+|%)?)$`)
)

// The keywords a font shorthand may hold before its family: a style, a variant, a weight, a stretch, a size.
var fontWords = strings.Fields(`normal italic oblique small-caps bold bolder lighter ultra-condensed extra-condensed
	condensed semi-condensed semi-expanded expanded extra-expanded ultra-expanded xx-small x-small small medium large
	x-large xx-large xxx-large smaller larger`)

// fontShortOK says whether the family of a font shorthand is one of the page's two font tokens and nothing else. The
// last word is the family; every word before it is a style, a weight, a stretch, a size or a line height: one of the
// keywords of those, a number, or a token that is no font. So a family by name has no place, before the token or after.
func fontShortOK(value string) bool {
	words := strings.Fields(value)
	if len(words) == 0 || !fontVar.MatchString(words[len(words)-1]) {
		return false
	}
	for _, word := range words[:len(words)-1] {
		for _, part := range strings.Split(word, "/") {
			known := slices.Contains(fontWords, strings.ToLower(part))
			if !known && (!fontPart.MatchString(part) || strings.HasPrefix(part, "var(--font-")) {
				return false
			}
		}
	}
	return true
}

// colourFaults says where a stylesheet names a colour or a font family itself: a hex colour, a colour function, a named
// or system colour, a font-family that is not var(--font-ui) or var(--font-mono), the two the page may use (spec §3.7),
// a font whose family is not one of them. A @font-face rule defines a family and so must name one: the first family of
// one of those two tokens.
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
					faults = append(faults, where+": neither --font-ui nor --font-mono starts with the family "+family)
				}
				continue
			case d.prop == "font-family" && d.value != "inherit" && !fontVar.MatchString(d.value):
				faults = append(faults, where+": a font-family is var(--font-ui) or var(--font-mono)")
			case d.prop == "font" && d.value != "inherit" && !fontShortOK(d.value):
				faults = append(faults, where+": the family of a font is var(--font-ui) or var(--font-mono), and no word before it names another")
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
	if stripped := cssText(t, "page.css"); strings.Contains(stripped, "rgb(") || strings.Contains(stripped, "hsl(") {
		t.Error("page.css holds rgb( or hsl( outside a comment")
	}

	for name, c := range map[string]struct{ css, want string }{
		"refuses a hex colour":                     {`p { color: #0B0D12; }`, "the hex colour #0B0D12"},
		"refuses a short hex colour":               {`p { border: 1px solid #fff; }`, "the hex colour #fff"},
		"refuses rgb(":                             {`p { background: rgb(0 0 0 / 50%); }`, "the colour function rgb("},
		"refuses rgba(":                            {`p { box-shadow: 0 0 2px rgba(0,0,0,.5); }`, "the colour function rgba("},
		"refuses hsl(":                             {`p { color: hsl(20 100% 50%); }`, "the colour function hsl("},
		"refuses oklch(":                           {`p { color: oklch(60% 0.2 40); }`, "the colour function oklch("},
		"refuses color-mix(":                       {`p { color: color-mix(in srgb, var(--text), var(--bg)); }`, "the colour function color-mix("},
		"refuses a named colour":                   {`p { color: red; }`, "the named colour red"},
		"refuses a named colour in any case":       {`p { outline: 2px solid RebeccaPurple; }`, "the named colour RebeccaPurple"},
		"refuses a named colour as a fallback":     {`p { color: var(--text, white); }`, "the named colour white"},
		"refuses a system colour":                  {`p { color: CanvasText; }`, "the named colour CanvasText"},
		"refuses a colour inside a group":          {`@media (min-width: 1px) { p { color: tomato; } }`, "the named colour tomato"},
		"refuses a font family by name":            {`p { font-family: Arial, sans-serif; }`, "a font-family is var(--font-ui) or var(--font-mono)"},
		"refuses a family after the token":         {`p { font-family: var(--font-ui), Arial; }`, "a font-family is var(--font-ui) or var(--font-mono)"},
		"refuses a font with a family by name":     {`p { font: 14px/1.4 Georgia; }`, "the family of a font is var(--font-ui) or var(--font-mono)"},
		"refuses a font with a family after it":    {`p { font: 14px/1.4 var(--font-ui), Georgia; }`, "the family of a font is var(--font-ui) or var(--font-mono)"},
		"refuses a font of the system":             {`p { font: caption; }`, "the family of a font is var(--font-ui) or var(--font-mono)"},
		"refuses a face tokens.css has not":        {`@font-face { font-family: 'Comic'; src: url(fonts/x.woff2); }`, "starts with the family Comic"},
		"refuses a face of another token":          {`@font-face { font-family: 'Cinzel'; src: url(fonts/x.woff2); }`, "starts with the family Cinzel"},
		"refuses a font token the page has not":    {`p { font-family: var(--font-display); }`, "a font-family is var(--font-ui) or var(--font-mono)"},
		"refuses a font of another token":          {`p { font: 2rem var(--font-heading); }`, "the family of a font is var(--font-ui) or var(--font-mono)"},
		"refuses a family before the token":        {`p { font: 12px Arial, var(--font-ui); }`, "the family of a font is var(--font-ui) or var(--font-mono)"},
		"refuses a family word before the token":   {`p { font: 12px Arial var(--font-ui); }`, "the family of a font is var(--font-ui) or var(--font-mono)"},
		"refuses a quoted family before the token": {`p { font: bold 12px/1.4 'Arial' var(--font-mono); }`, "the family of a font is var(--font-ui) or var(--font-mono)"},
	} {
		t.Run(name, func(t *testing.T) { expectFaults(t, colourFaults(mustCSS(t, name, c.css), tk), c.want) })
	}
	t.Run("refuses a string that holds the start of a comment", func(t *testing.T) {
		// Read as a comment, the two strings would hide the colour between them.
		if rules, err := parseCSS(`p { content: "/*"; color: red; } q { content: "*/"; }`); err == nil {
			t.Errorf("the stylesheet was read, as %v", rules)
		}
	})
	t.Run("reads a comment that holds a quote, and a string after it", func(t *testing.T) {
		rules := mustCSS(t, "", "/* the page's own */ p { color: red; } /* it's \"so\" */ q::before { content: 'a/b*c'; color: blue; }")
		expectFaults(t, colourFaults(rules, tk), "the named colour red", "the named colour blue")
	})
	t.Run("accepts the tokens and the words that are no colour", func(t *testing.T) {
		expectFaults(t, colourFaults(mustCSS(t, "", `@font-face { font-family: 'Inter'; src: url(fonts/Inter-Regular.woff2) format('woff2'); }
			#face, #add { color: var(--text); background: transparent; border-color: currentColor; fill: inherit; }
			p { font: var(--weight-ui) var(--size-ui)/var(--leading-ui) var(--font-ui); font-family: var(--font-mono); white-space: pre; }
			b { font: bold 12px/1.4 var(--font-mono); } i { font: inherit; font-family: inherit; }`), tk))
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

// The properties that change a colour after the check has computed it, in the rule's element and in all it holds.
var changesColour = []string{"filter", "backdrop-filter", "mix-blend-mode"}

// contrastFaults holds the convention page.css states at its top. A rule that sets color, fill, stroke, outline or
// outline-color, or a border in a colour other than --border (which is decoration), names what the element sits on in
// a custom property of that same rule, --on: var(--token); the two tokens then have, in both modes, a WCAG contrast
// ratio of 4.5 or more for text and 3 or more for a shape. A color is text. A fill is text too, whatever the selector
// spells, unless the rule says it is a shape with --as: shape, which a selector of text or tspan may not say. A stroke,
// an outline and a border are shapes. A rule that sets a background sets color too, and its --on is that background,
// so every pair of a text and a background the stylesheet uses together is one the check computes.
//
// The check computes every colour at full strength, so no rule may dim or change one: an opacity (or fill-opacity and
// its like) other than 0 or 1, a filter, a backdrop-filter and a mix-blend-mode are faults in any rule, since a dimmed
// parent dims a checked child. A colour token anywhere else is a fault, and so is a var(--…) that tokens.css does not
// define.
func contrastFaults(rules []cssRule, tk tokens) []string {
	var faults []string
	isColour := func(name string) bool { _, ok := tk.colour["dark"][name]; return ok }
	for _, r := range rules {
		fault := func(format string, args ...any) {
			faults = append(faults, r.String()+": "+fmt.Sprintf(format, args...))
		}
		var on, background string
		var setsColor, asShape, saysShape, setsFill bool
		for _, d := range r.decls {
			for _, m := range cssVar.FindAllStringSubmatch(d.value, -1) {
				if !tk.defined[m[1]] {
					fault("%s names --%s, which tokens.css does not define", d.prop, m[1])
				}
			}
			switch d.prop {
			case "--on":
				if m := oneVar.FindStringSubmatch(d.value); m != nil && isColour(m[1]) {
					on = m[1]
				} else {
					fault("--on is %q, want one colour token as var(--token)", d.value)
				}
			case "--as":
				switch {
				case d.value != "shape":
					fault("--as is %q, want shape: a fill is text unless the rule says --as: shape", d.value)
				case svgText.MatchString(r.sel):
					fault("--as: shape on a selector of text: the fill of text or tspan is held to %.1f:1", useText)
				default:
					asShape = true
				}
				saysShape = true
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
			if d.prop == "--on" || d.prop == "--as" {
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
			case d.prop == "opacity" || strings.HasSuffix(d.prop, "-opacity"):
				if d.value != "0" && d.value != "1" {
					fault("%s: %s dims the colours this check computes at full strength: want 0 or 1", d.prop, d.value)
				}
			case slices.Contains(changesColour, d.prop):
				fault("%s changes the colours this check computes: the stylesheet does not use it", d.prop)
			case d.prop == "fill":
				setsFill = true
				if asShape {
					needsOne(useShape)
				} else {
					needsOne(useText)
				}
			case d.prop == "stroke", d.prop == "outline-color":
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
		if saysShape && !setsFill {
			fault("it says --as: shape, and the rule sets no fill for that to be about")
		}
	}
	return faults
}

// The colours of the marks of a run's eight states (watch spec §7): accent with on-accent marks waiting, an approval
// point, as a badge with the glyph on it, and its words are accent-text; crit marks failed and interrupted, which a
// person acts on; muted marks todo and skipped; text marks running and done, and paused, which §7 does not name and
// which is no fault. The glyph is a stroke, its words a fill.
var markColours = map[string]struct{ glyph, words string }{
	"todo": {"muted", "muted"}, "skipped": {"muted", "muted"},
	"running": {"text", "text"}, "done": {"text", "text"}, "paused": {"text", "text"},
	"failed": {"crit", "crit"}, "interrupted": {"crit", "crit"},
	"waiting": {"on-accent", "accent-text"},
}

// markColourFaults says where page.css gives a mark of a state another colour than markColours, or none: for each
// state, the selector .state-<state> .glyph sets a stroke and .state-<state> .mark-words a fill, each one token, and
// .state-waiting .badge fills the badge with --accent.
func markColourFaults(rules []cssRule) []string {
	value := func(sel, prop string) string {
		for _, r := range rules {
			for _, one := range strings.Split(r.sel, ",") {
				if strings.Join(strings.Fields(one), " ") != sel {
					continue
				}
				for _, d := range r.decls {
					if d.prop == prop {
						if m := oneVar.FindStringSubmatch(d.value); m != nil {
							return m[1]
						}
						return d.value
					}
				}
			}
		}
		return ""
	}
	var faults []string
	states := slices.Sorted(maps.Keys(markColours))
	for _, s := range states {
		c := markColours[s]
		switch got := value(".state-"+s+" .glyph", "stroke"); got {
		case c.glyph:
		case "":
			faults = append(faults, fmt.Sprintf("the glyph of %s has no stroke: .state-%s .glyph sets none", s, s))
		default:
			faults = append(faults, fmt.Sprintf("the glyph of %s is --%s, want --%s", s, got, c.glyph))
		}
		switch got := value(".state-"+s+" .mark-words", "fill"); got {
		case c.words:
		case "":
			faults = append(faults, fmt.Sprintf("the words of %s have no fill: .state-%s .mark-words sets none", s, s))
		default:
			faults = append(faults, fmt.Sprintf("the words of %s are --%s, want --%s", s, got, c.words))
		}
	}
	if got := value(".state-waiting .badge", "fill"); got != "accent" {
		faults = append(faults, fmt.Sprintf("the badge of waiting is --%s, want --accent: a wait for a person is an approval point", got))
	}
	return faults
}

// For both modes, every pair of text and background page.css uses together is 4.5:1 or more, and every stroke and
// outline on its background 3:1 or more, computed from tokens.css (spec §3.7); and nothing in page.css dims or changes
// a colour after that.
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
		"refuses a shape's fill under 3":                     {`rect { fill: var(--surface); --as: shape; --on: var(--bg); }`, []string{"1.08:1 in dark mode, want 3.0:1", "1.09:1 in light mode, want 3.0:1"}},
		"refuses the fill of text under 4.5":                 {`svg text { fill: var(--accent); --on: var(--bg); }`, []string{"fill --accent on --bg is 3.30:1 in light mode, want 4.5:1"}},
		"refuses a fill by class under 4.5":                  {`.label { fill: var(--accent); --on: var(--bg); }`, []string{"fill --accent on --bg is 3.30:1 in light mode, want 4.5:1"}},
		"refuses --as that is not shape":                     {`.label { fill: var(--accent); --as: text; --on: var(--bg); }`, []string{`--as is "text"`, "3.30:1 in light mode, want 4.5:1"}},
		"refuses --as on a rule with no fill":                {`p { color: var(--accent); --as: shape; --on: var(--bg); }`, []string{"color --accent on --bg is 3.30:1 in light mode, want 4.5:1", "--as: shape, and the rule sets no fill"}},
		"refuses --as: shape on a selector of text":          {`svg text { fill: var(--accent); --as: shape; --on: var(--bg); }`, []string{"--as: shape on a selector of text", "3.30:1 in light mode, want 4.5:1"}},
		"refuses a fill dimmed by its own opacity":           {`.label { fill: var(--text); --on: var(--bg); fill-opacity: 0.4; }`, []string{"fill-opacity: 0.4 dims"}},
		"refuses text dimmed by opacity":                     {`p { color: var(--muted); --on: var(--bg); opacity: 0.3; }`, []string{"opacity: 0.3 dims"}},
		"refuses a dimmed rule with no colour of its own":    {`main { opacity: .5; }`, []string{"opacity: .5 dims"}},
		"refuses a filter":                                   {`p { color: var(--text); --on: var(--bg); filter: contrast(0.2); }`, []string{"filter changes the colours"}},
		"refuses a backdrop filter":                          {`nav { backdrop-filter: blur(4px); }`, []string{"backdrop-filter changes the colours"}},
		"refuses a blend mode":                               {`p { color: var(--text); --on: var(--bg); mix-blend-mode: soft-light; }`, []string{"mix-blend-mode changes the colours"}},
		"refuses a dimmed rule inside a group":               {`@media (hover: hover) { a:hover { opacity: 0.6; } }`, []string{"@media (hover: hover) a:hover: opacity: 0.6 dims"}},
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
	// The marks of a run's states (watch spec §7, §3.10): each is a glyph and a word in the colours the spec gives, and
	// the contrast check above computes their pairs in both modes, as it does every rule's.
	for _, f := range markColourFaults(rules) {
		t.Error("page.css: " + f)
	}
	const marks = `.run-mark .glyph { fill: none; }
		.state-todo .glyph, .state-skipped .glyph { stroke: var(--muted); --on: var(--bg); }
		.state-todo .mark-words, .state-skipped .mark-words { fill: var(--muted); --on: var(--bg); }
		.state-running .glyph, .state-done .glyph, .state-paused .glyph { stroke: var(--text); --on: var(--bg); }
		.state-running .mark-words, .state-done .mark-words, .state-paused .mark-words { fill: var(--text); --on: var(--bg); }
		.state-failed .glyph, .state-interrupted .glyph { stroke: var(--crit); --on: var(--bg); }
		.state-failed .mark-words, .state-interrupted .mark-words { fill: var(--crit); --on: var(--bg); }
		.state-waiting .badge { fill: var(--accent); --as: shape; --on: var(--bg); }
		.state-waiting .glyph { stroke: var(--on-accent); --on: var(--accent); }
		.state-waiting .mark-words { fill: var(--accent-text); --on: var(--bg); }`
	t.Run("accepts the marks in the colours of the spec", func(t *testing.T) {
		expectFaults(t, markColourFaults(mustCSS(t, "", marks)))
		expectFaults(t, contrastFaults(mustCSS(t, "", marks), tk))
	})
	for name, c := range map[string]struct{ from, to, want string }{
		"refuses a state with no mark":        {".state-failed .glyph, .state-interrupted .glyph", ".state-failed .glyph", "the glyph of interrupted has no stroke"},
		"refuses a failure in a quiet colour": {"stroke: var(--crit)", "stroke: var(--muted)", "the glyph of failed is --muted, want --crit"},
		"refuses a wait that is no approval point": {".state-waiting .badge { fill: var(--accent);", ".state-waiting .badge { fill: var(--crit);",
			"the badge of waiting is --crit, want --accent"},
		"refuses words of a state in another colour": {".state-todo .mark-words, .state-skipped .mark-words { fill: var(--muted);",
			".state-todo .mark-words, .state-skipped .mark-words { fill: var(--text);", "the words of todo are --text, want --muted"},
	} {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(marks, c.from) {
				t.Fatalf("the stylesheet of the test does not hold %q", c.from)
			}
			got := markColourFaults(mustCSS(t, name, strings.Replace(marks, c.from, c.to, 1)))
			if !slices.ContainsFunc(got, func(f string) bool { return strings.Contains(f, c.want) }) {
				t.Errorf("want a fault that holds %q, got %q", c.want, got)
			}
		})
	}
	t.Run("accepts the pairs that reach their ratio", func(t *testing.T) {
		expectFaults(t, contrastFaults(mustCSS(t, "", `body { background: var(--bg); color: var(--text); --on: var(--bg); }
			.go { background: var(--accent); color: var(--on-accent); --on: var(--accent); }
			.gate { fill: var(--accent); --as: shape; stroke: var(--text); --on: var(--bg); }
			svg text { fill: var(--muted); --on: var(--surface); }
			.label { fill: var(--accent-text); --on: var(--bg); }
			.unseen { opacity: 0; } .seen { opacity: 1; }
			a:focus-visible { outline: 2px solid var(--text); outline-offset: 2px; --on: var(--surface); }
			hr { border: 0; border-top: 1px solid var(--border); }
			button { color: inherit; background: transparent; padding: var(--size-caption); }`), tk))
	})
}

// bandRingFaults says where the focus outline on the waiting band could again be checked on a ground it does not
// land on (audit 2026-12-12, P1). The page's outline (:focus-visible, in --text) names --bg; on the band's --accent
// it is 2.86:1 in dark mode. So a rule of its own outlines what has the focus inside .run-waits in --on-accent, as
// the band's words are, and names --accent as its ground, and TestContrast checks that true pair (5.9:1 in both
// modes).
func bandRingFaults(rules []cssRule) []string {
	for _, r := range rules {
		if strings.Join(strings.Fields(r.sel), " ") != ".run-waits :focus-visible" || len(r.at) > 0 {
			continue
		}
		var colour, on string
		for _, d := range r.decls {
			switch d.prop {
			case "outline-color":
				colour = d.value
			case "outline":
				colour = d.value[strings.LastIndex(d.value, " ")+1:]
			case "--on":
				on = d.value
			}
		}
		var faults []string
		if colour != "var(--on-accent)" {
			faults = append(faults, fmt.Sprintf(".run-waits :focus-visible outlines in %q, want var(--on-accent)", colour))
		}
		if on != "var(--accent)" {
			faults = append(faults, fmt.Sprintf(".run-waits :focus-visible names its ground %q, want var(--accent), the band's", on))
		}
		return faults
	}
	return []string{"page.css has no rule .run-waits :focus-visible: the page's outline, --text on --bg, lands on the band's --accent unchecked"}
}

func TestStyleRingsTheBandOnItsGround(t *testing.T) {
	css := string(read(t, "page.css"))
	for _, f := range bandRingFaults(mustCSS(t, "page.css", cssText(t, "page.css"))) {
		t.Error(f)
	}
	const rule = ".run-waits :focus-visible { outline-color: var(--on-accent); --on: var(--accent); }"
	for name, c := range map[string]struct{ to, want string }{
		"refuses a band with the page's outline":  {"", "has no rule .run-waits :focus-visible"},
		"refuses the outline in --text":           {".run-waits :focus-visible { outline-color: var(--text); --on: var(--accent); }", "outlines in \"var(--text)\""},
		"refuses a ground that is not the band's": {".run-waits :focus-visible { outline-color: var(--on-accent); --on: var(--bg); }", "names its ground \"var(--bg)\""},
	} {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(css, rule) {
				t.Fatalf("page.css does not hold %q", rule)
			}
			stripped, err := stripCSSComments(strings.Replace(css, rule, c.to, 1))
			if err != nil {
				t.Fatal(err)
			}
			got := bandRingFaults(mustCSS(t, name, stripped))
			if !slices.ContainsFunc(got, func(f string) bool { return strings.Contains(f, c.want) }) {
				t.Errorf("want a fault that holds %q, got %q", c.want, got)
			}
		})
	}
}
