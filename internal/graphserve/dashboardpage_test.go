package graphserve

import (
	"bytes"
	"fmt"
	"io/fs"
	"math"
	"net/http"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/nodetest"
)

// The dashboard's landing page lives in dashboardpage/ (run-dashboard-workspaces spec §3.5): the operator's workspaces,
// each a row with its running and total runs, linked to its run page. These tests hold it to the run page's rules
// (runpage_test.go, runpage_safety_test.go) and to DESIGN.md's Named Ground Rule, which the run page does not yet keep.

func landingHTML(t *testing.T) string {
	t.Helper()
	b, err := fs.ReadFile(pageFS, "dashboardpage/page.html")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func landingFile(t *testing.T, name string) string {
	t.Helper()
	b, err := fs.ReadFile(DashboardAssets(), name)
	if err != nil {
		t.Fatalf("DashboardAssets() has no %s: %v", name, err)
	}
	return string(b)
}

// landingScripts are the landing page's scripts, by name.
func landingScripts(t *testing.T) map[string]string {
	t.Helper()
	names, err := fs.Glob(DashboardAssets(), "*.js")
	if err != nil || len(names) == 0 {
		t.Fatalf("no scripts: %v", err)
	}
	out := map[string]string{}
	for _, n := range names {
		out[n] = landingFile(t, n)
	}
	return out
}

// The page served is the file, and loads only its own files, with no script, style or handler of its own.
func TestLandingPageLoadsOwnFilesOnly(t *testing.T) {
	x := newDashboard(t)
	page := landingHTML(t)
	if got := dget(t, x.d, x.root()).Body.String(); got != page {
		t.Error("the landing route does not serve dashboardpage/page.html")
	}
	for _, f := range loadFaults(page, DashboardAssets()) {
		t.Error("page.html: " + f)
	}
	for _, f := range inlineFaults(page) {
		t.Error("page.html: " + f)
	}
	if _, err := fs.Stat(DashboardAssets(), "page.html"); err == nil {
		t.Error("page.html is one of the assets")
	}
}

// No file of the page names an address of its own: the page's own files and its route are relative paths.
func TestLandingPageNamesNoAddress(t *testing.T) {
	files := map[string]string{"page.html": landingHTML(t), "page.css": landingFile(t, "page.css")}
	for n, s := range landingScripts(t) {
		files[n] = s
	}
	for name, text := range files {
		if m := regexp.MustCompile(`(?i)https?:|(?:src|href|url)\s*[=(]\s*["']?//`).FindString(text); m != "" {
			t.Errorf("%s names an address: %s", name, m)
		}
	}
}

// The page holds the bar, the list, the note and the way to make a workspace when there is none.
func TestLandingPageHasTheListAndTheWayToMakeOne(t *testing.T) {
	html := landingHTML(t)
	for _, want := range []string{
		`<title>Workspaces · Ouroboric</title>`,
		`logo/logo.svg`, `logo/logo-dark.svg`,
		`id="counts" role="status"`,
		`id="workspaces"`,
		`id="note" role="status"`,
		`id="empty" hidden`,
		`<code>ygg dashboard workspace add NAME DIR</code>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("the page lacks %s", want)
		}
	}
	for _, later := range []string{"approve", "reject", "delete", "<form", "<input"} {
		if strings.Contains(strings.ToLower(html), later) {
			t.Errorf("the page holds %q: it only lists the workspaces", later)
		}
	}
}

// mode.js runs at once, in the head, so the page is never drawn in the other mode first; the others wait for the body.
func TestLandingPageScriptsWaitForTheBody(t *testing.T) {
	tags := regexp.MustCompile(`<script[^>]*>`).FindAllString(landingHTML(t), -1)
	want := map[string]bool{"a/mode.js": false, "a/workspaces.js": true, "a/page.js": true}
	if len(tags) != len(want) {
		t.Fatalf("the page has %d script tags, want %d: %v", len(tags), len(want), tags)
	}
	for _, tag := range tags {
		m := regexp.MustCompile(`src="([^"]+)"`).FindStringSubmatch(tag)
		if m == nil {
			t.Fatalf("a script with no src: %s", tag)
		}
		if deferred, ok := want[m[1]]; !ok {
			t.Errorf("the page loads %s", m[1])
		} else if got := strings.Contains(tag, " defer"); got != deferred {
			t.Errorf("%s: defer is %v, want %v", m[1], got, deferred)
		}
	}
}

// The scripts read one route, api/workspaces, and write text only: no markup is ever parsed from what the server says.
func TestLandingPageScriptReadsOnlyTheWorkspaces(t *testing.T) {
	fetches := 0
	for name, js := range landingScripts(t) {
		for _, m := range regexp.MustCompile(`fetch\(\s*([^,)]*)`).FindAllStringSubmatch(js, -1) {
			fetches++
			if m[1] != `'api/workspaces'` {
				t.Errorf("%s fetches %s; the page reads only 'api/workspaces'", name, m[1])
			}
		}
		for _, banned := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval(", "Function(",
			"XMLHttpRequest", "WebSocket", "EventSource", "sendBeacon", "import(", "DOMParser", "createContextualFragment",
			"method:", "POST"} {
			if strings.Contains(js, banned) {
				t.Errorf("%s uses %s", name, banned)
			}
		}
	}
	if fetches != 1 {
		t.Errorf("the scripts fetch %d times, want the one read of api/workspaces", fetches)
	}
	if page := landingFile(t, "page.js"); !strings.Contains(page, "var PACE = 15000;") || !strings.Contains(page, "textContent") {
		t.Error("page.js does not read the list every 15 seconds, or writes no text")
	}
}

// workspaces.js holds the rules of the list: the link of a row, its words and the bar's. Its cases are in
// testdata/dashboardpage/workspaces.test.js, run by node.
func TestLandingPageRulesOfTheList(t *testing.T) {
	node := nodetest.Node(t)
	out, err := exec.Command(node, "testdata/dashboardpage/workspaces.test.js", "dashboardpage/workspaces.js").CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
}

// The page's copies of the run page's files are the same bytes: the tokens (themselves the brand's copy, checked by
// TestRunPageTokensAreTheBrandsCopy), the mode script, the fonts with their sources, and the logo files.
func TestLandingPageSharesTheRunPagesFiles(t *testing.T) {
	names := []string{"tokens.css", "mode.js", "fonts/SOURCES.md", "logo/logo.svg", "logo/logo-dark.svg", "logo/favicon.svg", "logo/favicon.ico"}
	fonts, err := fs.Glob(DashboardAssets(), "fonts/*.woff2")
	if err != nil || len(fonts) != 4 {
		t.Fatalf("want the 4 font files, got %v (%v)", fonts, err)
	}
	for _, name := range append(names, fonts...) {
		run, err := fs.ReadFile(Assets(), name)
		if err != nil {
			t.Fatal(err)
		}
		if landing := []byte(landingFile(t, name)); !bytes.Equal(landing, run) {
			t.Errorf("dashboardpage/%s is not runpage/%s", name, name)
		}
	}
}

func TestLandingPageStyleKeepsTheBrand(t *testing.T) {
	css := landingFile(t, "page.css")
	for _, banned := range []string{"opacity", "filter", "gradient", "rgba(", "rgb(", "hsl(", "backdrop-filter", "mix-blend-mode", "Cinzel", "Literata", "Noto Sans Runic"} {
		if strings.Contains(css, banned) {
			t.Errorf("page.css uses %q", banned)
		}
	}
	if m := regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`).FindString(css); m != "" {
		t.Errorf("page.css names the colour %s; a colour comes from a token", m)
	}
	if strings.Contains(css, "@media (max-width") || strings.Contains(css, "@media (min-width") {
		t.Error("the page is fluid and has no breakpoint")
	}
	for _, f := range styleFaults(css, DashboardAssets()) {
		t.Error("page.css: " + f)
	}
}

// The Named Ground Rule (DESIGN.md): every rule that sets a colour names its ground with --on, and each pair passes
// WCAG AA in both modes, 4.5:1 for words and 3:1 for a shape (--as: shape) or an edge.
func TestLandingPagePairsPassInBothModes(t *testing.T) {
	light, dark := tokenColours(t, landingFile(t, "tokens.css"))
	for _, f := range pairFaults(landingFile(t, "page.css"), light, dark) {
		t.Error("page.css: " + f)
	}
}

// The checks above find what they look for: a stylesheet with each fault gives each finding.
func TestTheStyleChecksFindFaults(t *testing.T) {
	light, dark := tokenColours(t, landingFile(t, "tokens.css"))
	bad := `.a { color: var(--color-muted); }
.b { color: var(--color-border); --on: var(--color-bg); }
.c { background: var(--color-surface); --on: var(--color-surface); }
.d { color: var(--color-text); --on: var(--color-bg); background: var(--color-surface); }
.e { color: red; }
.f { font: 400 14px "Inter", sans-serif; }
.g { font-family: Georgia; }
.h { border: 1px solid var(--color-border); --on: var(--color-bg); fill: var(--color-surface); --as: shape; }
.i { color: var(--color-nope); --on: var(--color-bg); }
.j { background: url(https://example.com/x.png); }
@font-face { font-family: 'Comic'; src: url(fonts/nope.woff2) format('woff2'); }`
	got := append(pairFaults(bad, light, dark), styleFaults(bad, DashboardAssets())...)
	for _, want := range []string{
		".a sets a colour and names no ground",
		".b: --color-border on --color-bg is",
		".c sets a background and no colour of its words",
		".d sets a background --color-surface and names the ground --color-bg",
		".e: color: red",
		".f: font",
		".g: font-family",
		".h: --color-surface on --color-bg is",
		".i: --color-nope is no colour of tokens.css",
		".j: background: url(https://example.com/x.png)",
		"@font-face: font-family 'Comic'",
		"@font-face: url(fonts/nope.woff2)",
	} {
		if !slices.ContainsFunc(got, func(f string) bool { return strings.Contains(f, want) }) {
			t.Errorf("no finding %q in %q", want, got)
		}
	}
	if len(pairFaults(".x { border-top: 1px solid var(--color-border); --on: var(--color-surface); }", light, dark)) != 0 {
		t.Error("a rule of the border token is decoration, and has no contrast to keep")
	}
}

// ---- the stylesheet, read as rules

type cssRule struct {
	selector string
	decls    [][2]string // property, value, in order
}

func (r cssRule) get(prop string) (string, bool) {
	for i := len(r.decls) - 1; i >= 0; i-- {
		if r.decls[i][0] == prop {
			return r.decls[i][1], true
		}
	}
	return "", false
}

var (
	cssComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
	cssBlock   = regexp.MustCompile(`([^{}]*)\{([^{}]*)\}`) // an innermost block: a rule, or a rule inside @media
)

// cssRules reads the rules of a stylesheet, those inside an @media block too, with their declarations.
func cssRules(css string) []cssRule {
	css = cssComment.ReplaceAllString(css, "")
	var out []cssRule
	for _, m := range cssBlock.FindAllStringSubmatch(css, -1) {
		r := cssRule{selector: strings.Join(strings.Fields(m[1]), " ")}
		for _, d := range strings.Split(m[2], ";") {
			prop, value, ok := strings.Cut(d, ":")
			if ok {
				r.decls = append(r.decls, [2]string{strings.TrimSpace(prop), strings.TrimSpace(value)})
			}
		}
		out = append(out, r)
	}
	return out
}

// colourProps are the properties that paint a colour; a value of one names a colour only through a token.
var colourProps = regexp.MustCompile(`^(color|background(-color)?|border(-(top|right|bottom|left))?(-color)?|outline(-color)?|fill|stroke|caret-color|accent-color|text-decoration(-color)?|column-rule(-color)?|box-shadow)$`)

// colourWord is a word a colour value may hold: a token, a width or a line style, and nothing that names a colour.
var colourWord = regexp.MustCompile(`^(var\(--[a-z0-9-]+\)|currentColor|transparent|inherit|none|solid|dashed|dotted|0|[0-9.]+(px|em|rem)?)$`)

var (
	fontToken  = regexp.MustCompile(`^var\(--font-(body|ui|mono)\)$`)
	fontURL    = regexp.MustCompile(`url\(([^)]*)\)`)
	tokenRef   = regexp.MustCompile(`var\(--color-([a-z-]+)\)`)
	ownFaces   = []string{"'Inter'", "'JetBrains Mono'"}
	rulesOfBox = regexp.MustCompile(`^border(-(top|right|bottom|left))?(-color)?$`)
)

// styleFaults says where a stylesheet names a colour or a font but through a token, or loads a file not its own.
func styleFaults(css string, assets fs.FS) []string {
	var faults []string
	for _, r := range cssRules(css) {
		if r.selector == "@font-face" {
			fam, _ := r.get("font-family")
			if !slices.Contains(ownFaces, fam) {
				faults = append(faults, "@font-face: font-family "+fam+" is not a face of the brand's interface")
			}
			src, _ := r.get("src")
			for _, u := range fontURL.FindAllStringSubmatch(src, -1) {
				ref := strings.Trim(u[1], `"'`)
				why := ownFile(ref, "", assets) // a path beside the stylesheet, under fonts/
				if why == "" && !strings.HasPrefix(ref, "fonts/") {
					why = "is not a font of fonts/"
				}
				if why != "" {
					faults = append(faults, fmt.Sprintf("@font-face: %s %s", u[0], why))
				}
			}
			continue
		}
		for _, d := range r.decls {
			prop, value := d[0], d[1]
			switch {
			case prop == "font-family" && !fontToken.MatchString(value):
				faults = append(faults, fmt.Sprintf("%s: font-family: %s; a face comes from a token", r.selector, value))
			case prop == "font":
				words := strings.Fields(value)
				if len(words) == 0 || !fontToken.MatchString(words[len(words)-1]) || strings.ContainsAny(value, `"'`) {
					faults = append(faults, fmt.Sprintf("%s: font: %s; a face comes from a token, last", r.selector, value))
				}
			case colourProps.MatchString(prop):
				for _, w := range strings.Fields(value) {
					if !colourWord.MatchString(w) {
						faults = append(faults, fmt.Sprintf("%s: %s: %s; a colour comes from a token", r.selector, prop, value))
						break
					}
				}
			}
		}
	}
	return faults
}

// pairFaults holds the Named Ground Rule: a rule that names a colour token says its ground with --on; a background
// that is not a shape is the ground, and comes with the colour of its words; each colour then passes on the ground in
// both modes, 4.5:1 for words (color) and 3:1 for a shape (--as: shape) or an edge. The border token is decoration
// (DESIGN.md, Colors) and keeps no contrast.
func pairFaults(css string, light, dark map[string]string) []string {
	var faults []string
	for _, r := range cssRules(css) {
		if r.selector == "@font-face" || strings.HasPrefix(r.selector, ":root") && !strings.Contains(r.selector, " ") {
			continue
		}
		var painted [][2]string // property, token
		for _, d := range r.decls {
			if strings.HasPrefix(d[0], "--") || !colourProps.MatchString(d[0]) {
				continue
			}
			for _, m := range tokenRef.FindAllStringSubmatch(d[1], -1) {
				painted = append(painted, [2]string{d[0], m[1]})
			}
		}
		if len(painted) == 0 {
			continue
		}
		onValue, ok := r.get("--on")
		on := tokenRef.FindStringSubmatch(onValue)
		if !ok || on == nil {
			faults = append(faults, r.selector+" sets a colour and names no ground with --on")
			continue
		}
		as, _ := r.get("--as")
		shape := as == "shape"
		ground := on[1]
		if bg, ok := r.get("background"); ok && !shape {
			if m := tokenRef.FindStringSubmatch(bg); m != nil {
				if m[1] != ground {
					faults = append(faults, fmt.Sprintf("%s sets a background --color-%s and names the ground --color-%s", r.selector, m[1], ground))
				}
				if _, ok := r.get("color"); !ok {
					faults = append(faults, r.selector+" sets a background and no colour of its words")
				}
			}
		}
		for _, p := range painted {
			prop, token := p[0], p[1]
			need := 3.0
			switch {
			case prop == "color" && !shape:
				need = 4.5
			case (prop == "background" || prop == "background-color") && !shape:
				continue // the ground itself
			case rulesOfBox.MatchString(prop) && token == "border":
				continue // decoration
			}
			for mode, colours := range map[string]map[string]string{"light": light, "dark": dark} {
				fg, ok1 := colours[token]
				bg, ok2 := colours[ground]
				if !ok1 || !ok2 {
					faults = append(faults, fmt.Sprintf("%s: --color-%s is no colour of tokens.css", r.selector, map[bool]string{true: ground, false: token}[ok1]))
					continue
				}
				if c := contrast(fg, bg); c < need {
					faults = append(faults, fmt.Sprintf("%s: --color-%s on --color-%s is %.2f:1 in the %s mode, want %.1f:1 (%s)", r.selector, token, ground, c, mode, need, prop))
				}
			}
		}
	}
	slices.Sort(faults)
	return slices.Compact(faults)
}

// tokenColours reads the colours of tokens.css: the light ones of :root, and the dark ones of :root[data-theme="dark"],
// which the block under prefers-color-scheme must repeat.
func tokenColours(t *testing.T, css string) (light, dark map[string]string) {
	t.Helper()
	colours := func(body string) map[string]string {
		out := map[string]string{}
		for _, m := range regexp.MustCompile(`--color-([a-z-]+):\s*(#[0-9A-Fa-f]{6});`).FindAllStringSubmatch(body, -1) {
			out[m[1]] = m[2]
		}
		return out
	}
	for _, r := range cssRules(css) {
		body := ""
		for _, d := range r.decls {
			body += d[0] + ": " + d[1] + ";"
		}
		switch r.selector {
		case ":root":
			if c := colours(body); len(c) > 0 {
				light = c
			}
		case `:root[data-theme="dark"]`:
			dark = colours(body)
		case `:root:not([data-theme="light"])`:
			defer func(c map[string]string) {
				if fmt.Sprint(c) != fmt.Sprint(dark) {
					t.Errorf("the dark colours of the system's mode %v are not those of data-theme=dark %v", c, dark)
				}
			}(colours(body))
		}
	}
	if len(light) < 8 || len(dark) < 8 {
		t.Fatalf("tokens.css: %d light and %d dark colours", len(light), len(dark))
	}
	return light, dark
}

// contrast is the WCAG 2 contrast ratio of two #RRGGBB colours.
func contrast(a, b string) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func luminance(hex string) float64 {
	channel := func(s string) float64 {
		v, err := strconv.ParseUint(s, 16, 8)
		if err != nil {
			panic(err)
		}
		c := float64(v) / 255
		if c <= 0.04045 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*channel(hex[1:3]) + 0.7152*channel(hex[3:5]) + 0.0722*channel(hex[5:7])
}

// The landing page's files are served with the dashboard's headers; a/ is no listing.
func TestLandingPageFilesAreServed(t *testing.T) {
	x := newDashboard(t)
	for _, name := range []string{"page.js", "workspaces.js", "page.css", "tokens.css", "mode.js", "logo/logo.svg", "logo/logo-dark.svg",
		"logo/favicon.svg", "logo/favicon.ico", "fonts/Inter-Regular.woff2", "fonts/JetBrainsMono-SemiBold.woff2"} {
		if w := dget(t, x.d, x.root()+"a/"+name); w.Body.Len() == 0 {
			t.Errorf("a/%s is empty", name)
		}
	}
	if w := dask(x.d, http.MethodGet, x.root()+"a/", nil); w.Code != http.StatusNotFound {
		t.Errorf("a/ = %d, want 404", w.Code)
	}
}
