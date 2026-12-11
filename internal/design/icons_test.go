package design

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
)

// iconSVG is an icon of a made-up set, as a company's identity holds it: a viewBox, no colour of its own.
const iconSVG = `<svg xmlns="http://www.w3.org/2000/svg" class="example" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><title>An icon</title><path d="M4 12l5 5L20 6" stroke-linecap="round" onclick="x()"/><circle cx="12" cy="12" r="3" fill="url(#g)"/></svg>`

// withIcons gives the fixture an icon set (change product-icons): tokens.json names it, and icons/ holds the list.
func withIcons(t *testing.T, dir string) {
	t.Helper()
	edit(t, dir, "tokens.json", `"components": {`, `"icons": {"set": "example", "path": "own", "version": "1", "style": "outline", "files": "icons", "licence": "LicenseRef-own", "source": "drawn for Example Studio"},
  "components": {`)
	if err := os.MkdirAll(filepath.Join(dir, "icons"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range schema.IconNames() {
		if err := os.WriteFile(filepath.Join(dir, "icons", name+".svg"), []byte(iconSVG), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestADesignInputWithAnIconSetGivesItsIcons(t *testing.T) {
	dir := fixture(t)
	withIcons(t, dir)
	in, err := Load(dir)
	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if !slices.Equal(in.Icons(), schema.IconNames()) {
		t.Errorf("Icons() = %v; want the list", in.Icons())
	}
	icon, ok := in.Icon("check")
	if !ok || icon.ViewBox != "0 0 24 24" {
		t.Fatalf("Icon(check) = %+v, %v", icon, ok)
	}
	for _, want := range []string{`fill="none"`, `stroke="currentColor"`, `stroke-width="2"`} {
		if !strings.Contains(icon.Attrs, want) {
			t.Errorf("the icon's attributes %q lack %s", icon.Attrs, want)
		}
	}
	if icon.Shapes != `<path d="M4 12l5 5L20 6" stroke-linecap="round"></path><circle cx="12" cy="12" r="3"></circle>` {
		t.Errorf("the icon's shapes = %s; want its shapes only, with no handler, title or reference", icon.Shapes)
	}
	if strings.Contains(icon.Attrs, "class") {
		t.Errorf("the icon keeps its own class: %s", icon.Attrs)
	}
}

func TestADesignInputWithNoIconSetHasNoIcons(t *testing.T) {
	in, err := Load(fixture(t))
	if err != nil || in.Icons() != nil {
		t.Errorf("Load() = %v; Icons() = %v, want none", err, in.Icons())
	}
}

func TestAnIconSetThatLacksAnIconOrItsShapeIsRefused(t *testing.T) {
	for name, c := range map[string]struct {
		file, body string // icons/<file>: body, or gone when body is empty
		want       string
	}{
		"a missing icon":  {"star.svg", "", "icons/star.svg is missing: tokens.json names an icon set (example), which has every icon of the list"},
		"no viewBox":      {"star.svg", `<svg xmlns="http://www.w3.org/2000/svg"><path d="M1 1"/></svg>`, "icons/star.svg has no viewBox"},
		"not an svg":      {"star.svg", `<html></html>`, "icons/star.svg is not an SVG"},
		"a script":        {"star.svg", `<svg viewBox="0 0 24 24"><script>alert(1)</script></svg>`, "icons/star.svg holds <script>, which is not a shape"},
		"an image":        {"star.svg", `<svg viewBox="0 0 24 24"><image href="x.png"/></svg>`, "icons/star.svg holds <image>"},
		"not well formed": {"star.svg", `<svg viewBox="0 0 24 24"><path></svg>`, "icons/star.svg is not well-formed"},
	} {
		dir := fixture(t)
		withIcons(t, dir)
		if c.body == "" {
			gone(t, dir, "icons/"+c.file)
		} else if err := os.WriteFile(filepath.Join(dir, "icons", c.file), []byte(c.body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: Load() = %v; want an error holding %q", name, err, c.want)
		}
	}
}
