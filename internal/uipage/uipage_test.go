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

const home = `<nav class="ds-nav" data-variant="left"><img class="ds-image" src="logo/logo.svg" alt="Example Studio"/><a href="viewer.html" aria-current="page">Galleries</a></nav>
<main data-component="photo-grid"><figure data-part="tile"><img class="ds-image" data-variant="rounded" src="placeholder.svg" alt="A sample photo"/></figure>
<svg class="ds-icon" data-variant="outline" viewBox="0 0 22 22" xmlns="http://www.w3.org/2000/svg"><path d="M2 2h18v18H2z"/></svg><br/>
<p>Fish &amp; chips &lt;b&gt;</p><button class="ds-btn" data-variant="filled" type="button" disabled="disabled">Download</button></main>`

func gallery() schema.UI {
	return schema.UI{Title: "Gallery", Slug: "gallery", Summary: "A family sees its galleries.",
		Screens: []schema.Screen{
			{ID: "home", Name: `Home <"photos">`, Purpose: "Lists the galleries.", Layout: "A grid.", Sections: []schema.Section{{Name: "Grid", Content: "Tiles."}},
				BaseComponents: []string{"navigation", "image", "icon", "button"}, ProductComponents: []string{"photo-grid"}, Prototype: home},
			{ID: "viewer", Name: "Viewer", Purpose: "Shows one photo.", Layout: "Centred.", Sections: []schema.Section{{Name: "Photo", Content: "The photo."}},
				BaseComponents: []string{"link"}, ProductComponents: []string{}, Prototype: `<a class="ds-link" data-variant="colour" href="home.html#top">Back</a>`},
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
	proto := func(body string) func(*schema.UI) {
		return func(u *schema.UI) { u.Screens[1].Prototype = body }
	}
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
		"a body closed early":            {proto(`</body><body><p>x</p>`), "well-formed"},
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
		Prototype: `<main><a class="ds-link" data-variant="colour" href="home.html">Back</a><p>This link has expired.</p></main>`}}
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
	ui.Screens[1].States[0].Prototype = `<main class="made-up"><script>alert(1)</script></main>`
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
	homeMain   = `<main data-component="photo-grid"><figure data-part="tile"><img class="ds-image" data-variant="rounded" src="placeholder.svg" alt="A sample photo"/></figure></main>`
)

// shelled is the gallery with one shell around the home and the viewer, a failure state of the viewer, and a
// sign-in screen that names no shell.
func shelled() schema.UI {
	u := gallery()
	u.Shells = []schema.Shell{{Name: "site", Header: siteHeader, Footer: siteFooter}}
	u.Screens[0].Shell, u.Screens[0].Prototype = "site", homeMain
	u.Screens[1].Shell, u.Screens[1].Prototype = "site", `<main><p>One photo.</p></main>`
	u.Screens[1].States = []schema.State{{ID: "expired", Name: "Expired link", Kind: schema.StateFailure, Requirement: "An expired link says so.",
		Prototype: `<main><p>This link has expired.</p></main>`}}
	u.Screens = append(u.Screens, schema.Screen{ID: "login", Name: "Sign in", Purpose: "Signs a visitor in.", Layout: "A form.", Sections: []schema.Section{},
		BaseComponents: []string{"button"}, ProductComponents: []string{}, Prototype: `<main><button class="ds-btn" data-variant="filled" type="button">Sign in</button></main>`})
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
	u.Screens[2].Prototype = `<main data-logo="dark"><img class="ds-image" src="logo/logo.svg" alt="Example Studio" data-logo="mine"/><img class="ds-image" src="placeholder.svg" alt="A sample photo"/></main>`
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
	const inMain = `<main><img class="ds-image" src="logo/logo.svg" alt="Example Studio" data-logo="light"><img class="ds-image" src="logo/logo-dark.svg" alt="Example Studio" data-logo="dark">` +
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
	u.Screens[2].Prototype = `<main><img class="ds-image" src="logo/mark.svg" alt="Example Studio"/></main>`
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
