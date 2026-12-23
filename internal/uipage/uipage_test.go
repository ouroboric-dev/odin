package uipage

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/design"
)

func fixture(t *testing.T) *design.Input {
	t.Helper()
	in, err := design.Load("../../testdata/design-input")
	if err != nil {
		t.Fatal(err)
	}
	return in
}

// home is the prototype of the home screen: one main, which is the page frame, and no navigation, which is the shell's.
const home = `<main class="ds-page"><div data-component="photo-grid"><figure data-part="tile"><img class="ds-image" data-variant="rounded" src="placeholder.svg" alt="A sample photo"/></figure></div>
<svg class="ds-icon" data-variant="outline" viewBox="0 0 22 22" xmlns="http://www.w3.org/2000/svg"><path d="M2 2h18v18H2z"/></svg><br/>
<p>Fish &amp; chips &lt;b&gt;</p><button class="ds-btn" data-variant="filled" type="button" disabled="disabled">Download</button></main>`

// framed is body as the content of a prototype: in the one main, which is the page frame.
func framed(body string) string { return `<main class="ds-page">` + body + `</main>` }

func gallery() schema.UI {
	return schema.UI{Title: "Gallery", Slug: "gallery", Summary: "A family sees its galleries.",
		Screens: []schema.Screen{
			{ID: "home", Name: `Home <"photos">`, Purpose: "Lists the galleries.", Layout: "A grid.", Sections: []schema.Section{{Name: "Grid", Content: "Tiles."}},
				BaseComponents: []string{"navigation", "image", "icon", "button"}, ProductComponents: []string{"photo-grid"}, Prototype: home},
			{ID: "viewer", Name: "Viewer", Purpose: "Shows one photo.", Layout: "Centred.", Sections: []schema.Section{{Name: "Photo", Content: "The photo."}},
				BaseComponents: []string{"link"}, ProductComponents: []string{}, Prototype: framed(`<a class="ds-link" data-variant="colour" href="home.html#top">Back</a>`)},
		},
		Flows: []schema.Flow{{From: "home", To: "viewer", Action: "Press a photo."}},
		Components: []schema.Recipe{{Name: "photo-grid", Purpose: "The photos.", Parts: []schema.RecipePart{
			{Part: "root", State: "base", Tokens: []schema.TokenStyle{{Property: "gap", Tokens: []string{"--space-2"}}, {Property: "padding", Tokens: []string{"--space-3", "--space-4"}}},
				Layout: []schema.Layout{{Property: "display", Value: "grid"}, {Property: "grid-template-columns", Value: "repeat(auto-fill, minmax(160px, 1fr))"}}},
			{Part: "tile", State: "base", Tokens: []schema.TokenStyle{{Property: "border-radius", Tokens: []string{"--radius-md"}}}, Layout: []schema.Layout{}},
			{Part: "tile", State: "hover", Tokens: []schema.TokenStyle{{Property: "box-shadow", Tokens: []string{"--shadow-card"}}}, Layout: []schema.Layout{}},
			{Part: "tile", State: "disabled", Tokens: []schema.TokenStyle{}, Layout: []schema.Layout{{Property: "opacity", Value: "0.45"}}},
		}}},
	}
}

func TestAGoodUIDesignPasses(t *testing.T) {
	if err := Check(gallery(), fixture(t)); err != nil {
		t.Errorf("Check() = %v", err)
	}
	if err := Check(schema.UI{}, fixture(t)); err != nil {
		t.Errorf("Check() of a design with nothing = %v", err)
	}
}

// A prototype is built only from the reference's components.css and the new recipes (spec §4.2), it holds no style or
// script of its own and loads nothing but the design's own files, and its recipes name tokens the run's tokens.css
// sets.
func TestAUIDesignThatLeavesTheDesignSystemIsRefused(t *testing.T) {
	in := fixture(t)
	// proto puts body in the page frame of a prototype, so that the only thing wrong with the prototype is body. raw
	// is markup that is the whole prototype: it is wrong before any element of it is read.
	raw := func(body string) func(*schema.UI) {
		return func(u *schema.UI) { u.Screens[1].Prototype = body }
	}
	proto := func(body string) func(*schema.UI) { return raw(framed(body)) }
	for name, c := range map[string]struct {
		change func(*schema.UI)
		want   string
	}{
		"a token the design does not set":      {func(u *schema.UI) { u.Components[0].Parts[0].Tokens[0].Tokens = []string{"--space-42"} }, "--space-42"},
		"a script":                             {proto(`<script>alert(1)</script>`), "<script>"},
		"a style element":                      {proto(`<style>a{color:red}</style>`), "<style>"},
		"a stylesheet":                         {proto(`<link rel="stylesheet" href="x.css"/>`), "<link>"},
		"a style attribute":                    {proto(`<p style="color:red">x</p>`), "style"},
		"a handler":                            {proto(`<p onclick="alert(1)">x</p>`), "onclick"},
		"a link outside":                       {proto(`<a href="https://example.com/">x</a>`), "href"},
		"a script link":                        {proto(`<a href="javascript:alert(1)">x</a>`), "href"},
		"a link to no screen":                  {proto(`<a href="checkout.html">x</a>`), "href"},
		"an image from outside":                {proto(`<img src="//example.com/a.png" alt="x"/>`), "src"},
		"a class of its own":                   {proto(`<p class="hero">x</p>`), "hero"},
		"a component no recipe makes":          {proto(`<div data-component="lightbox"></div>`), "lightbox"},
		"a component the screen does not list": {proto(`<div data-component="photo-grid"></div>`), "product_components"},
		"a listed component not shown":         {func(u *schema.UI) { u.Screens[1].ProductComponents = []string{"photo-grid"} }, "does not show"},
		"a part no recipe has": {func(u *schema.UI) {
			u.Screens[0].Prototype = strings.Replace(u.Screens[0].Prototype, `data-part="tile"`, `data-part="caption"`, 1)
		}, "caption"},
		"markup that is not well formed": {proto(`<p>one<br></p>`), "well-formed"},
		"a body closed early":            {raw(`</body><body><p>x</p>`), "well-formed"},
		"a comment that hides markup":    {proto(`<!DOCTYPE html><p>x</p>`), "<!"},
		"a processing instruction":       {proto(`<?x y?><p>x</p>`), "<?"},
		"an attribute given twice":       {proto(`<p id="a" id="b">x</p>`), "twice"},
		"a void element with content":    {proto(`<br><p>x</p></br>`), "<br>"},
		"another namespace":              {proto(`<x:div xmlns:x="urn:x">y</x:div>`), "x"},
	} {
		u := gallery()
		c.change(&u)
		err := Check(u, in)
		var ve *schema.ValidationError
		if !errors.As(err, &ve) || ve.Contract != schema.ContractUI || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: Check() = %v, want a validation error naming %q", name, err, c.want)
		}
	}
}

func TestThePagesAreWrittenAroundThePrototypes(t *testing.T) {
	in := fixture(t)
	files, err := Files(gallery(), in)
	if err != nil {
		t.Fatalf("Files() = %v", err)
	}
	by := map[string]string{}
	for _, f := range files {
		by[f.Path] = string(f.Data)
	}
	page := by["home.html"]
	for _, want := range []string{"<!doctype html>", `<meta name="viewport"`, `href="fonts.css"`, `href="tokens.css"`, `href="components.css"`, `href="recipes.css"`,
		"<title>Home &lt;&#34;photos&#34;&gt;</title>", "Fish &amp; chips &lt;b&gt;", `viewBox="0 0 22 22"`, `<path d="M2 2h18v18H2z"></path>`, "<br>", `data-component="photo-grid"`} {
		if !strings.Contains(page, want) {
			t.Errorf("home.html lacks %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, "xmlns") || strings.Contains(page, "</br>") {
		t.Errorf("home.html holds XML that HTML does not read:\n%s", page)
	}
	css := by["recipes.css"]
	for _, want := range []string{
		`[data-component="photo-grid"] { gap: var(--space-2); padding: var(--space-3) var(--space-4); display: grid; grid-template-columns: repeat(auto-fill, minmax(160px, 1fr)); }`,
		`[data-component="photo-grid"] [data-part="tile"] { border-radius: var(--radius-md); }`,
		`[data-component="photo-grid"] [data-part="tile"]:hover, [data-component="photo-grid"] [data-part="tile"][data-state="hover"] { box-shadow: var(--shadow-card); }`,
		`[data-component="photo-grid"] [data-part="tile"]:disabled, [data-component="photo-grid"] [data-part="tile"][aria-disabled="true"], [data-component="photo-grid"] [data-part="tile"][data-state="disabled"] { opacity: 0.45; }`,
		"background: var(--color-bg)",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("recipes.css lacks %q:\n%s", want, css)
		}
	}
	if strings.Contains(css, "#") {
		t.Errorf("recipes.css holds a literal colour:\n%s", css)
	}
	// The folder holds what the pages load, as the design input has it.
	for _, f := range []string{"viewer.html", "tokens.css", "fonts.css", "components.css", "logo/logo.svg", "logo/logo-dark.svg",
		"fonts/figtree/web/Figtree[wght].woff2", "fonts/youngserif/web/YoungSerif-Regular.woff2", "fonts/figtree/OFL.txt", "fonts/youngserif/OFL.txt", "placeholder.svg"} {
		if by[f] == "" {
			t.Errorf("the folder lacks %s", f)
		}
	}
	if raw, _ := in.File("reference/components.css"); by["components.css"] != string(raw) {
		t.Error("components.css is not the reference's own")
	}
	if _, ok := by["fonts/figtree/Figtree[wght].ttf"]; ok {
		t.Error("the folder holds a font file no page loads")
	}
}

// A layout value goes into recipes.css as it is: one that opens a comment, or leaves a bracket unpaired, would take
// the rules after it with it.
func TestALayoutValueThatSwallowsTheRulesAfterItIsRefused(t *testing.T) {
	for _, value := range []string{"grid /*", "grid */", "calc(1px", "1px) calc(2px", "repeat(2, minmax(0, 1fr)"} {
		u := gallery()
		u.Components[0].Parts[0].Layout[0].Value = value
		if err := Check(u, fixture(t)); err == nil || !strings.Contains(err.Error(), "/components/0/parts/0/layout/0/value") {
			t.Errorf("%q: Check() = %v", value, err)
		}
	}
}

// A failure state has a page of its own, <screen>.<state>.html, checked as a screen's prototype is, and it need not
// show every component its screen lists.
func TestAFailureStateHasAPageOfItsOwn(t *testing.T) {
	in := fixture(t)
	ui := gallery()
	ui.Screens[1].States = []schema.State{{ID: "expired", Name: "Expired link", Requirement: "An expired link says so.",
		Prototype: framed(`<a class="ds-link" data-variant="colour" href="home.html">Back</a><p>This link has expired.</p>`)}}
	files, err := Files(ui, in)
	if err != nil {
		t.Fatalf("Files() = %v", err)
	}
	var page string
	for _, f := range files {
		if f.Path == "viewer.expired.html" {
			page = string(f.Data)
		}
	}
	for _, want := range []string{"<!doctype html>", "<title>Viewer</title>", "This link has expired.", `href="recipes.css"`} {
		if !strings.Contains(page, want) {
			t.Errorf("viewer.expired.html lacks %q:\n%s", want, page)
		}
	}

	// The same rules refuse a state's prototype: a class that the reference lacks, and a script.
	ui.Screens[1].States[0].Prototype = `<main class="ds-page made-up"><script>alert(1)</script></main>`
	err = Check(ui, in)
	var bad *schema.ValidationError
	if !errors.As(err, &bad) {
		t.Fatalf("Check() = %v, want a validation error", err)
	}
	for _, want := range []string{"/screens/1/states/0/prototype", "made-up", "script"} {
		if !strings.Contains(strings.Join(bad.Errors, "\n"), want) {
			t.Errorf("the problems lack %q:\n%s", want, strings.Join(bad.Errors, "\n"))
		}
	}
}

// The shell of the gallery: the logo and the navigation, then a footer. The outline marked a link as the current page,
// which is true on one page at most.
const (
	siteHeader = `<header><img class="ds-image" id="brand" src="logo/logo.svg" alt="Example Studio" width="120"/>` +
		`<nav class="ds-nav" data-variant="left"><a href="home.html">Galleries</a><a href="viewer.html#top" aria-current="page">A photo</a><a href="#help">Help</a></nav></header>`
	siteFooter = `<footer><p>Example Studio</p><a class="ds-link" href="home.html">Start</a></footer>`
	homeMain   = `<main class="ds-page"><div data-component="photo-grid"><figure data-part="tile"><img class="ds-image" data-variant="rounded" src="placeholder.svg" alt="A sample photo"/></figure></div></main>`
)

// shelled is the gallery with one shell around the home and the viewer, a failure state of the viewer, and a
// sign-in screen that names no shell.
func shelled() schema.UI {
	u := gallery()
	u.Shells = []schema.Shell{{Name: "site", Header: siteHeader, Footer: siteFooter}}
	u.Screens[0].Shell, u.Screens[0].Prototype = "site", homeMain
	u.Screens[1].Shell, u.Screens[1].Prototype = "site", framed(`<p>One photo.</p>`)
	u.Screens[1].States = []schema.State{{ID: "expired", Name: "Expired link", Kind: schema.StateFailure, Requirement: "An expired link says so.",
		Prototype: framed(`<p>This link has expired.</p>`)}}
	u.Screens = append(u.Screens, schema.Screen{ID: "login", Name: "Sign in", Purpose: "Signs a visitor in.", Layout: "A form.", Sections: []schema.Section{},
		BaseComponents: []string{"button"}, ProductComponents: []string{}, Prototype: `<main class="ds-page" data-width="narrow"><button class="ds-btn" data-variant="filled" type="button">Sign in</button></main>`})
	return u
}

// pagesOf is every file Files writes for u, by its path.
func pagesOf(t *testing.T, u schema.UI, in *design.Input) map[string]string {
	t.Helper()
	files, err := Files(u, in)
	if err != nil {
		t.Fatalf("Files() = %v", err)
	}
	by := map[string]string{}
	for _, f := range files {
		by[f.Path] = string(f.Data)
	}
	return by
}

// around cuts the body of a page into what is before its main, its main, and what is after it.
func around(t *testing.T, name, page string) (before, main, after string) {
	t.Helper()
	_, body, ok := strings.Cut(page, "<body>\n")
	body, _, closed := strings.Cut(body, "\n</body>")
	i, j := strings.Index(body, "<main"), strings.Index(body, "</main>")
	if !ok || !closed || i < 0 || j < i {
		t.Fatalf("%s has no body with a main:\n%s", name, page)
	}
	return body[:i], body[i : j+len("</main>")], body[j+len("</main>"):]
}

// Odin writes the shell of a screen around its prototype (spec §4.2): the header before it and the footer after it, the
// same on every page of the shell, with the link to the screen itself marked as the current page.
func TestEveryPageOfAShellHasTheSameNavigation(t *testing.T) {
	in := fixture(t)
	by := pagesOf(t, shelled(), in)
	const mark = ` aria-current="page"`
	headers, footers := map[string]string{}, map[string]string{}
	for name, current := range map[string][]string{
		"home.html":           {`<a href="home.html" aria-current="page">Galleries</a>`, `<a class="ds-link" href="home.html" aria-current="page">Start</a>`},
		"viewer.html":         {`<a href="viewer.html#top" aria-current="page">A photo</a>`},
		"viewer.expired.html": {`<a href="viewer.html#top" aria-current="page">A photo</a>`}, // a state's page is its screen's
	} {
		before, main, after := around(t, name, by[name])
		if !strings.HasPrefix(before, "<header>") || !strings.Contains(before, `<nav class="ds-nav" data-variant="left">`) || !strings.Contains(after, "<footer><p>Example Studio</p>") {
			t.Errorf("%s does not hold the header before its main and the footer after it:\n%s", name, by[name])
		}
		if strings.Contains(main, "<nav") || strings.Contains(main, "<footer") {
			t.Errorf("the main of %s holds the shell:\n%s", name, main)
		}
		if got := strings.Count(by[name], mark); got != len(current) {
			t.Errorf("%s marks %d links as the current page, want %d:\n%s", name, got, len(current), by[name])
		}
		for _, want := range current {
			if !strings.Contains(by[name], want) {
				t.Errorf("%s lacks %s:\n%s", name, want, by[name])
			}
		}
		headers[strings.ReplaceAll(before, mark, "")], footers[strings.ReplaceAll(after, mark, "")] = name, name
	}
	if len(headers) != 1 || len(footers) != 1 {
		t.Errorf("the pages of one shell hold %d headers and %d footers, want the same on each", len(headers), len(footers))
	}
	// A screen that names no shell gets none.
	before, _, after := around(t, "login.html", by["login.html"])
	if before != "" || strings.TrimSpace(after) != "" || strings.Contains(by["login.html"], "ds-nav") {
		t.Errorf("login.html names no shell and holds one:\n%s", by["login.html"])
	}
	// A shell with no footer puts nothing after the main.
	u := shelled()
	u.Shells[0].Footer = ""
	if _, _, after := around(t, "home.html", pagesOf(t, u, in)["home.html"]); strings.TrimSpace(after) != "" {
		t.Errorf("a shell with no footer wrote %q after the main", after)
	}
}

// A shell is prototype markup that shows base components only, with the classes of the design input (CheckShell): a
// shell that leaves them is refused by its place in the design.
func TestAShellThatLeavesTheDesignSystemIsRefused(t *testing.T) {
	in := fixture(t)
	for name, c := range map[string]struct {
		change func(*schema.UI)
		want   []string
	}{
		"a class of its own": {func(u *schema.UI) {
			u.Shells[0].Header = `<nav class="top-bar"><a href="home.html">Galleries</a></nav>`
		}, []string{"/shells/0/header", "top-bar"}},
		"a product component":    {func(u *schema.UI) { u.Shells[0].Footer = `<footer data-component="photo-grid"></footer>` }, []string{"/shells/0/footer", "base components only"}},
		"a script":               {func(u *schema.UI) { u.Shells[0].Header = `<script>alert(1)</script>` }, []string{"/shells/0/header", "<script>"}},
		"a link to no screen":    {func(u *schema.UI) { u.Shells[0].Header = `<nav class="ds-nav"><a href="cart.html">Cart</a></nav>` }, []string{"/shells/0/header", "href"}},
		"a shell the list lacks": {func(u *schema.UI) { u.Screens[2].Shell = "signed-out" }, []string{"/screens/2/shell", "signed-out"}},
		"a mark the company lacks": {func(u *schema.UI) {
			u.Shells[0].Header = `<header><img src="logo/mark.svg" alt="Example Studio"/></header>`
		}, []string{"/shells/0/header", "holds no mark"}},
	} {
		u := shelled()
		c.change(&u)
		err := Check(u, in)
		var ve *schema.ValidationError
		if !errors.As(err, &ve) {
			t.Errorf("%s: Check() = %v, want a validation error", name, err)
			continue
		}
		for _, want := range c.want {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: Check() = %v, want it to name %q", name, err, want)
			}
		}
		if got := ShellProblems(u.Shells, []string{"home", "viewer", "login"}, in); name != "a shell the list lacks" && (len(got) == 0 || !strings.Contains(strings.Join(got, "\n"), c.want[1])) {
			t.Errorf("%s: ShellProblems() = %q, want it to name %q", name, got, c.want[1])
		}
	}
	if got := ShellProblems(shelled().Shells, []string{"home", "viewer", "login"}, in); len(got) != 0 {
		t.Errorf("ShellProblems() of a good shell = %q", got)
	}
}

// logoRules are the rules of the page's own stylesheet that show the logo of the mode: they hide the other one, for a
// mode the person set (data-theme on the root, as tokens.css reads it) and for the system's mode when none is set.
const logoRules = `:root[data-theme="dark"] [data-logo="light"], :root[data-theme="light"] [data-logo="dark"] { display: none !important; }
@media (prefers-color-scheme: dark) { :root:not([data-theme="light"]) [data-logo="light"] { display: none !important; } }
@media not all and (prefers-color-scheme: dark) { :root:not([data-theme="dark"]) [data-logo="dark"] { display: none !important; } }
`

// A page names a logo by its file of light mode, and Odin's page shows the file of the mode (spec §4.2): the picture of
// dark mode is written after it, and the page's stylesheet hides the one that is not of the mode. No script does it.
func TestTheLogoIsTheOneOfTheMode(t *testing.T) {
	in := fixture(t)
	u := shelled()
	u.Screens[2].Prototype = `<main class="ds-page" data-logo="dark"><img class="ds-image" src="logo/logo.svg" alt="Example Studio" data-logo="mine"/><img class="ds-image" src="placeholder.svg" alt="A sample photo"/></main>`
	by := pagesOf(t, u, in)
	// In a shell: both pictures, each marked with its mode. The second has no id, which a page holds once.
	const inShell = `<img class="ds-image" id="brand" src="logo/logo.svg" alt="Example Studio" width="120" data-logo="light">` +
		`<img class="ds-image" src="logo/logo-dark.svg" alt="Example Studio" width="120" data-logo="dark">`
	for _, name := range []string{"home.html", "viewer.html", "viewer.expired.html"} {
		if !strings.Contains(by[name], inShell) || strings.Count(by[name], "data-logo=") != 2 {
			t.Errorf("%s does not show the logo of each mode once:\n%s", name, by[name])
		}
	}
	// In a prototype: the same, and a mark of the session's own is not kept. Another picture is left as it is.
	login := by["login.html"]
	const inMain = `<main class="ds-page"><img class="ds-image" src="logo/logo.svg" alt="Example Studio" data-logo="light"><img class="ds-image" src="logo/logo-dark.svg" alt="Example Studio" data-logo="dark">` +
		`<img class="ds-image" src="placeholder.svg" alt="A sample photo"></main>`
	if !strings.Contains(login, inMain) {
		t.Errorf("login.html does not show the logo of each mode:\n%s", login)
	}
	for name, page := range by {
		if strings.HasSuffix(name, ".html") && (strings.Contains(page, "<script") || strings.Contains(page, "<style") || strings.Contains(page, " style=")) {
			t.Errorf("%s holds a script or a style of its own:\n%s", name, page)
		}
	}
	if !strings.Contains(by["recipes.css"], logoRules) {
		t.Errorf("recipes.css lacks the rules of the logo of the mode:\n%s", by["recipes.css"])
	}
	if by["logo/logo.svg"] == "" || by["logo/logo-dark.svg"] == "" || by["logo/logo.svg"] == by["logo/logo-dark.svg"] {
		t.Error("the folder does not hold the logo of each mode")
	}
	if _, ok := by["logo/mark.svg"]; ok {
		t.Error("the folder holds a mark the company does not have")
	}

	// A company with no mark: the page's check refuses a page that names it, and says why.
	u.Screens[2].Prototype = framed(`<img class="ds-image" src="logo/mark.svg" alt="Example Studio"/>`)
	if err := Check(u, in); err == nil || !strings.Contains(err.Error(), "/screens/2/prototype: the page shows logo/mark.svg, and the company's design input holds no mark") {
		t.Errorf("Check() of a page with a mark the company lacks = %v", err)
	}
	// A company with a mark: its two files are in the folder, the reason is not given, and the mark is written as the
	// logo is.
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../testdata/design-input")); err != nil {
		t.Fatal(err)
	}
	for name, colour := range map[string]string{"mark.svg": "#111111", "mark-dark.svg": "#eeeeee"} {
		svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"><rect width="1" height="1" fill="` + colour + `"/></svg>`
		if err := os.WriteFile(filepath.Join(dir, "logo", name), []byte(svg), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	marked, err := design.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := Check(u, marked); err != nil && strings.Contains(err.Error(), "holds no mark") {
		t.Errorf("Check() with a company that has a mark = %v", err)
	}
	by = pagesOf(t, shelled(), marked)
	if by["logo/mark.svg"] == "" || by["logo/mark-dark.svg"] == "" {
		t.Error("the folder lacks the mark of each mode")
	}
	if got, want := modeLogos(`<img src="logo/mark.svg" alt="Example Studio">`),
		`<img src="logo/mark.svg" alt="Example Studio" data-logo="light"><img src="logo/mark-dark.svg" alt="Example Studio" data-logo="dark">`; got != want {
		t.Errorf("modeLogos() of a mark = %s, want %s", got, want)
	}
}

// changed is the fixture with old replaced by new, once, in its file name: another company's design input.
func changed(t *testing.T, name, old, new string) *design.Input {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../testdata/design-input")); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, filepath.FromSlash(name))
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(b), old) != 1 {
		t.Fatalf("%s holds %q %d times, want once", name, old, strings.Count(string(b), old))
	}
	if err := os.WriteFile(p, []byte(strings.Replace(string(b), old, new, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := design.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return in
}

// problemsOf is what Check refuses in u, one problem on each line, or "" for a design it takes.
func problemsOf(t *testing.T, u schema.UI, in *design.Input) string {
	t.Helper()
	err := Check(u, in)
	if err == nil {
		return ""
	}
	var ve *schema.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("Check() = %v, want a validation error", err)
	}
	return strings.Join(ve.Errors, "\n")
}

// The stylesheet of the design input is the list of the steps data-gap takes (brand tools spec §5.5): it holds one
// rule for each step of the company's spacing scale. Odin reads the steps from it and gives them to every check of a
// prototype and of a shell, so a gap that is no step is refused where it is, with the steps named.
func TestAGapThatIsNoStepOfTheDesignInputIsRefused(t *testing.T) {
	in := fixture(t)
	stack := func(gap string) string {
		return framed(`<div class="ds-stack" data-gap="` + gap + `"><p>One photo.</p></div>`)
	}
	row := func(gap string) string {
		return `<footer class="ds-row" data-gap="` + gap + `"><p>Example Studio</p></footer>`
	}
	screens := []string{"home", "viewer", "login"}
	good := shelled()
	good.Screens[1].Prototype, good.Screens[1].States[0].Prototype, good.Shells[0].Footer = stack("1"), stack("7"), row("4")
	if got := problemsOf(t, good, in); got != "" {
		t.Fatalf("Check() of gaps that are steps of the design input:\n%s", got)
	}
	const want = `data-gap "9" is not a step of the spacing scale: use one of 1, 2, 3, 4, 5, 6, 7`
	for name, c := range map[string]struct {
		change func(*schema.UI)
		at     string
	}{
		"in a screen": {func(u *schema.UI) { u.Screens[1].Prototype = stack("9") }, "/screens/1/prototype: "},
		"in a state":  {func(u *schema.UI) { u.Screens[1].States[0].Prototype = stack("9") }, "/screens/1/states/0/prototype: "},
		"in a shell":  {func(u *schema.UI) { u.Shells[0].Footer = row("9") }, "/shells/0/footer: "},
	} {
		u := shelled()
		c.change(&u)
		if got := problemsOf(t, u, in); got != c.at+want {
			t.Errorf("%s: Check() refuses\n%s\nwant only\n%s", name, got, c.at+want)
		}
		if got := strings.Join(ShellProblems(u.Shells, screens, in), "\n"); name == "in a shell" && got != c.at+want {
			t.Errorf("%s: ShellProblems() = %q, want %q", name, got, c.at+want)
		}
	}

	// The steps are the stylesheet's own, not a list of Odin's: a company with an eighth step may use it.
	const seventh = `:is(.ds-stack, .ds-row, .ds-grid)[data-gap="7"] { gap: var(--space-7); }` + "\n"
	eight := changed(t, "reference/components.css", seventh, seventh+`:is(.ds-stack, .ds-row, .ds-grid)[data-gap="8"] { gap: var(--space-8); }`+"\n")
	u := shelled()
	u.Screens[1].Prototype, u.Shells[0].Footer = stack("8"), row("8")
	if got := problemsOf(t, u, eight); got != "" {
		t.Errorf("Check() with a design input of eight steps refuses the eighth:\n%s", got)
	}
	if got := problemsOf(t, u, in); !strings.Contains(got, `/screens/1/prototype: data-gap "8" is not a step`) || !strings.Contains(got, `/shells/0/footer: data-gap "8" is not a step`) {
		t.Errorf("Check() with a design input of seven steps does not refuse the eighth:\n%s", got)
	}
	u.Screens[1].Prototype = stack("9")
	if got := problemsOf(t, u, eight); got != `/screens/1/prototype: data-gap "9" is not a step of the spacing scale: use one of 1, 2, 3, 4, 5, 6, 7, 8` {
		t.Errorf("Check() with a design input of eight steps = %q, want the eight steps named", got)
	}
}

// The company chose one button variant (tokens.json, components.button), and every other button is outlined (brand
// tools spec §5.5). Odin gives the variant to every check, so a section with two buttons of it is refused, as is a
// shell. A design input that names no variant, or whose variant is outlined, does not say which button is the
// primary one, so its buttons are not counted.
func TestASectionHoldsOneButtonOfTheCompanysVariant(t *testing.T) {
	in := fixture(t) // its tokens.json: components.button is filled
	button := func(variant, words string) string {
		return `<button class="ds-btn" data-variant="` + variant + `" type="button">` + words + `</button>`
	}
	section := func(first, second string) string {
		return framed(`<section><h2>Your plan</h2><div class="ds-row">` + button(first, "Save") + button(second, "Send") + `</div></section>`)
	}
	header := func(first, second string) string {
		return `<header class="ds-row">` + button(first, "Sign in") + button(second, "Join") + `</header>`
	}
	const outlined = `the secondary button is outlined, so give the others data-variant="outlined"`
	inSection := `/screens/1/prototype: the section "Your plan" holds 2 filled buttons ("Save", "Send"), and it holds at most one, the button of its main action: ` + outlined
	inShell := `/shells/0/header: the markup outside any section holds 2 filled buttons ("Sign in", "Join"), and it holds at most one, the button of its main action: ` + outlined

	u := shelled()
	u.Screens[1].Prototype, u.Shells[0].Header = section("filled", "outlined"), header("filled", "outlined")
	if got := problemsOf(t, u, in); got != "" {
		t.Fatalf("Check() of one filled button beside an outlined one:\n%s", got)
	}
	u.Screens[1].Prototype = section("filled", "filled")
	if got := problemsOf(t, u, in); got != inSection {
		t.Errorf("Check() of two filled buttons in a section refuses\n%s\nwant only\n%s", got, inSection)
	}
	u.Screens[1].Prototype, u.Shells[0].Header = section("filled", "outlined"), header("filled", "filled")
	if got := problemsOf(t, u, in); got != inShell {
		t.Errorf("Check() of two filled buttons in a shell refuses\n%s\nwant only\n%s", got, inShell)
	}
	if got := strings.Join(ShellProblems(u.Shells, []string{"home", "viewer", "login"}, in), "\n"); got != inShell {
		t.Errorf("ShellProblems() = %q, want %q", got, inShell)
	}
	// The variant is the company's: where it is soft, two soft buttons are refused and two filled ones are not counted.
	u.Screens[1].Prototype = section("filled", "filled")
	soft := changed(t, "tokens.json", `"button": "filled"`, `"button": "soft"`)
	if got := problemsOf(t, u, soft); got != "" {
		t.Errorf("Check() with a company whose button is soft counts the filled ones:\n%s", got)
	}
	u.Screens[1].Prototype, u.Shells[0].Header = section("soft", "soft"), header("filled", "outlined")
	if got := problemsOf(t, u, soft); !strings.Contains(got, `the section "Your plan" holds 2 soft buttons ("Save", "Send")`) {
		t.Errorf("Check() with a company whose button is soft = %q, want its two soft buttons refused", got)
	}

	// No variant, a variant that is no text, and outlined: the buttons are not counted.
	u.Screens[1].Prototype, u.Shells[0].Header = section("filled", "filled"), header("filled", "filled")
	for name, value := range map[string]string{"no variant": `""`, "a variant that is no text": `{"variant": "filled"}`, "outlined": `"outlined"`} {
		none := changed(t, "tokens.json", `"button": "filled"`, `"button": `+value)
		if got := none.PrimaryButton(); name != "outlined" && got != "" {
			t.Errorf("%s: PrimaryButton() = %q, want none", name, got)
		}
		if got := problemsOf(t, u, none); got != "" {
			t.Errorf("%s: Check() counts the buttons:\n%s", name, got)
		}
		u.Screens[1].Prototype, u.Shells[0].Header = section("outlined", "outlined"), header("outlined", "outlined")
		if got := problemsOf(t, u, none); got != "" {
			t.Errorf("%s: Check() counts the outlined buttons:\n%s", name, got)
		}
		u.Screens[1].Prototype, u.Shells[0].Header = section("filled", "filled"), header("filled", "filled")
	}
	if got := in.PrimaryButton(); got != "filled" {
		t.Errorf("PrimaryButton() = %q, want the fixture's filled", got)
	}
}

// A prototype is one main element (spec §4.2), and Odin writes it as the check returns it: the body of a page holds
// the header of the shell, then the main, then the footer, each on a line of its own. Nothing of Odin's is around the
// main, and no page holds two.
func TestAPageHoldsOneMainBetweenItsShell(t *testing.T) {
	in := fixture(t)
	u := shelled()
	for _, s := range u.Screens {
		if r := schema.CheckPrototype(s.Prototype, schema.PrototypeContext{Classes: in.Classes(), Parts: map[string][]string{"photo-grid": {"root", "tile"}},
			Screens: []string{"home", "viewer", "login"}, ProductComponents: s.ProductComponents}); !strings.HasPrefix(r.Body, "<main") || !strings.HasSuffix(r.Body, "</main>") || len(r.Problems) > 0 {
			t.Fatalf("the check of %s returns %q (%q), want its one main", s.ID, r.Body, r.Problems)
		}
	}
	by := pagesOf(t, u, in)
	shells := map[string]bool{"home.html": true, "viewer.html": true, "viewer.expired.html": true, "login.html": false}
	for name, shell := range shells {
		_, body, opened := strings.Cut(by[name], "<body>\n")
		body, rest, closed := strings.Cut(body, "\n</body>")
		if !opened || !closed || rest != "\n</html>\n" {
			t.Errorf("%s has no body that ends the page:\n%s", name, by[name])
			continue
		}
		if strings.Count(body, "<main") != 1 || strings.Count(body, "</main>") != 1 {
			t.Errorf("%s does not hold one main:\n%s", name, body)
		}
		lines := strings.Split(body, "\n")
		want := []string{"<main"}
		if shell {
			want = []string{"<header", "<main", "<footer"}
		}
		if len(lines) != len(want) {
			t.Errorf("the body of %s holds %d elements, want %d:\n%s", name, len(lines), len(want), body)
			continue
		}
		for i, line := range lines {
			tag := strings.TrimPrefix(want[i], "<")
			if !strings.HasPrefix(line, want[i]) || !strings.HasSuffix(line, "</"+tag+">") || strings.Count(line, want[i]) != 1 {
				t.Errorf("line %d of the body of %s is not one %s element:\n%s", i+1, name, tag, line)
			}
		}
		if main := lines[len(want)/2]; !strings.HasPrefix(main, `<main class="ds-page"`) {
			t.Errorf("the main of %s is not the page frame the session wrote:\n%s", name, main)
		}
	}
	pages := 0
	for name := range by {
		if strings.HasSuffix(name, ".html") {
			pages++
		}
	}
	if pages != len(shells) {
		t.Errorf("the folder holds %d pages, want %d", pages, len(shells))
	}

	// What the check refuses of a prototype's shape is refused here, with its place: a second main, the navigation,
	// content outside the page frame, and a logo named by its file of dark mode.
	for name, c := range map[string]struct{ prototype, want string }{
		"two mains":         {framed(`<p>One photo.</p>`) + framed(`<p>Another.</p>`), "/screens/1/prototype: a prototype is one <main> element, and this one holds <main>, <main> at its root"},
		"a wrapper":         {`<div>` + framed(`<p>One photo.</p>`) + `</div>`, "/screens/1/prototype: a prototype is one <main> element, and this one holds <div> at its root"},
		"the navigation":    {framed(`<nav class="ds-nav"><a href="home.html">Galleries</a></nav>`), "/screens/1/prototype: <nav> is the navigation (the class ds-nav): the navigation belongs to a shell"},
		"no page frame":     {`<main><p>One photo.</p></main>`, "/screens/1/prototype: no element has the class ds-page"},
		"a wide page frame": {`<main class="ds-page" data-width="wide"><p>One photo.</p></main>`, `/screens/1/prototype: data-width "wide": the page frame takes data-width="narrow"`},
		"the dark logo":     {framed(`<img class="ds-image" src="logo/logo-dark.svg" alt="Example Studio"/>`), `/screens/1/prototype: src "logo/logo-dark.svg": name the file of light mode, logo/logo.svg`},
	} {
		bad := shelled()
		bad.Screens[1].Prototype = c.prototype
		if got := problemsOf(t, bad, in); !strings.Contains(got, c.want) {
			t.Errorf("%s: Check() refuses\n%s\nwant\n%s", name, got, c.want)
		}
		if _, err := Files(bad, in); err == nil {
			t.Errorf("%s: Files() wrote the pages", name)
		}
	}
	// A shell is around the main, so it holds none.
	bad := shelled()
	bad.Shells[0].Header = `<main class="ds-page"><p>Example Studio</p></main>`
	if got := problemsOf(t, bad, in); !strings.Contains(got, "/shells/0/header: <main> is not an element of a shell") {
		t.Errorf("Check() of a shell that holds a main refuses\n%s", got)
	}
}

// A prototype names an icon of the company's set, and Odin draws it on the page (change product-icons): the icon's
// viewBox and shapes in currentColor, with the size and colour of the reference's icon, the label kept.
func TestThePageDrawsTheCompanysIconWhereThePrototypeNamesIt(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../testdata/design-input")); err != nil {
		t.Fatal(err)
	}
	tokens := filepath.Join(dir, "tokens.json")
	b, _ := os.ReadFile(tokens)
	os.WriteFile(tokens, []byte(strings.Replace(string(b), `"components": {`, `"icons": {"set": "example", "files": "icons"}, "components": {`, 1)), 0o644)
	os.MkdirAll(filepath.Join(dir, "icons"), 0o755)
	for _, name := range schema.IconNames() {
		os.WriteFile(filepath.Join(dir, "icons", name+".svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 -960 960 960"><path d="M382-240 154-468"/></svg>`), 0o644)
	}
	// The reference page shows the set's icons by name, as Asgard writes it once the set is chosen (B-399).
	os.WriteFile(filepath.Join(dir, "reference", "playground.html"), []byte(`<span class="ds-icon" data-icon="check" aria-hidden="true"></span>`+"\n"), 0o644)
	in, err := design.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	u := gallery()
	u.Screens[1].Prototype = framed(`<p>Uploaded <svg data-icon="check" aria-label="Done"/></p>`)
	files, err := Files(u, in)
	if err != nil {
		t.Fatalf("Files() = %v", err)
	}
	var viewer string
	for _, f := range files {
		if f.Path == "viewer.html" {
			viewer = string(f.Data)
		}
	}
	want := `<svg data-icon="check" aria-label="Done" class="ds-icon" viewBox="0 -960 960 960" fill="currentColor" role="img"><path d="M382-240 154-468"></path></svg>`
	if !strings.Contains(viewer, want) {
		t.Errorf("the page does not draw the icon as %s:\n%s", want, viewer)
	}
	if _, err := Files(u, fixture(t)); err == nil || !strings.Contains(err.Error(), "step 6f") {
		t.Errorf("a design input with no icon set: Files() = %v; want the icon refused, naming step 6f", err)
	}
}

// A class of a further stylesheet, which the design input's manifest lists, is one a prototype may use; a class no
// stylesheet styles is still refused.
func TestAClassOfAFurtherStylesheetPasses(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../testdata/design-input")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "reference", "extra.css"), []byte(".ds-tabs { display: flex; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.yaml"), []byte("stylesheets: [reference/extra.css]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := design.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	with := func(class string) schema.UI {
		u := gallery()
		u.Screens[1].Prototype = framed(`<div class="` + class + `"><a class="ds-link" data-variant="colour" href="home.html#top">Back</a></div>`)
		return u
	}
	if err := Check(with("ds-tabs"), in); err != nil {
		t.Errorf("Check() of a class of a further stylesheet = %v", err)
	}
	err = Check(with("ds-nowhere"), in)
	var ve *schema.ValidationError
	if !errors.As(err, &ve) || !strings.Contains(err.Error(), "ds-nowhere") {
		t.Errorf("Check() of a class no stylesheet styles = %v, want a validation error naming it", err)
	}
	if plain := Check(with("ds-nowhere"), fixture(t)); plain == nil || plain.Error() != err.Error() {
		t.Errorf("the refusal differs from the one without the manifest: %v and %v", plain, err)
	}
}

func TestThePagesLoadTheFurtherStylesheets(t *testing.T) {
	const extra = ".ds-tabs { display: flex; }\n"
	withManifest := func(manifest string) *design.Input {
		dir := t.TempDir()
		if err := os.CopyFS(dir, os.DirFS("../../testdata/design-input")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "reference", "extra.css"), []byte(extra), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "manifest.yaml"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		in, err := design.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		return in
	}
	link := func(p string) string { return `<link rel="stylesheet" href="` + p + `">` + "\n" }
	plain := fixture(t)
	u := shelled()
	collect := func(in *design.Input) [][]File {
		a, err := Files(u, in)
		if err != nil {
			t.Fatal(err)
		}
		b, err := ScreenFiles(in, Shared{Shells: u.Shells, Screens: []string{"home", "viewer", "login"}}, u.Screens[2])
		if err != nil {
			t.Fatal(err)
		}
		c, err := ShellFiles(in, u.Shells[0], []string{"home", "viewer"})
		if err != nil {
			t.Fatal(err)
		}
		return [][]File{a, b, c}
	}
	check := func(in *design.Input, sheets []string) {
		t.Helper()
		want := link("components.css")
		for _, s := range sheets {
			want += link("stylesheets/" + s)
		}
		want += link("recipes.css")
		for i, files := range collect(in) {
			by := map[string][]byte{}
			pages := 0
			for _, f := range files {
				by[f.Path] = f.Data
				if strings.HasSuffix(f.Path, ".html") {
					pages++
					if !strings.Contains(string(f.Data), want) {
						t.Errorf("set %d: %s lacks the links %q", i, f.Path, want)
					}
				}
			}
			if pages == 0 {
				t.Errorf("set %d holds no page", i)
			}
			for _, s := range sheets {
				raw, _ := in.File(s)
				if got, ok := by["stylesheets/"+s]; !ok || string(got) != string(raw) {
					t.Errorf("set %d: stylesheets/%s is missing or differs", i, s)
				}
			}
		}
	}
	in := withManifest("stylesheets: [reference/extra.css]\n")
	check(in, []string{"reference/extra.css"})
	for _, n := range []string{"components.css", "tokens.css", "fonts.css"} {
		got := map[string][]byte{}
		files, _ := Files(u, in)
		for _, f := range files {
			got[f.Path] = f.Data
		}
		base, _ := Files(u, plain)
		for _, f := range base {
			if f.Path == n && string(got[n]) != string(f.Data) {
				t.Errorf("%s changed its bytes", n)
			}
		}
	}

	three := withManifest("stylesheets: [reference/extra.css, reference/components.css, tokens.css]\n")
	check(three, []string{"reference/extra.css", "tokens.css"})
	files, err := Files(u, three)
	if err != nil {
		t.Fatal(err)
	}
	odin, _ := plain.File("tokens.css")
	for _, f := range files {
		if f.Path == "tokens.css" && string(f.Data) != string(odin) {
			t.Error("Odin's tokens.css changed its bytes")
		}
	}

	if got := string(pagesOf(t, gallery(), plain)["index.html"]); strings.Contains(got, "stylesheets/") {
		t.Error("a design input without a manifest links a further stylesheet")
	}
}
