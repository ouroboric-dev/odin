package uipage

import (
	"errors"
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
