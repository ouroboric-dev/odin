package design

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
)

// fixture is a copy of the made-up company's identity folder (midgard-react's testdata/design-input): its text
// files as they are, and a placeholder for each font and for the reference.
func fixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../testdata/design-input")); err != nil {
		t.Fatal(err)
	}
	return dir
}

func edit(t *testing.T, dir, name, old, new string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), old) {
		t.Fatalf("%s does not hold %q", name, old)
	}
	if err := os.WriteFile(p, []byte(strings.Replace(string(b), old, new, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func gone(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.Rename(filepath.Join(dir, filepath.FromSlash(name)), filepath.Join(t.TempDir(), "gone")); err != nil {
		t.Fatal(err)
	}
}

func TestLoadTakesAWholeInputAndHashesItsFiles(t *testing.T) {
	a, err := Load(fixture(t))
	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	again, err := Load(fixture(t))
	if err != nil || len(a.SHA256) != 64 || a.SHA256 != again.SHA256 {
		t.Errorf("the same files hash to %q and %q (%v)", a.SHA256, again.SHA256, err)
	}
	changed := fixture(t)
	edit(t, changed, "reference/components.css", "placeholder", "other")
	if b, err := Load(changed); err != nil || b.SHA256 == a.SHA256 {
		t.Errorf("a changed file keeps the hash (%v)", err)
	}
}

// The hash is a contract with the realms' design-copy checks (spec §9.5), which compute it over a leaf's design/:
// sha256 over every file, in the byte order of the paths, as path, NUL, length, NUL, bytes.
func TestTheHashOfADesignInputIsTheOneTheRealmsCompute(t *testing.T) {
	const want = "a517201e4c13f9fe67035f3d5f375e0b7a1e64c9e4ab27629b977c42f875c3ee"
	if in, err := Load(fixture(t)); err != nil || in.SHA256 != want {
		t.Errorf("Load() = %v (%v), want the hash %s", in, err, want)
	}
}

func TestLoadRefusesWhatBreaksTheTokenContractAndNamesIt(t *testing.T) {
	cases := map[string]struct {
		damage func(t *testing.T, dir string)
		want   string
	}{
		"no tokens.json":    {func(t *testing.T, d string) { gone(t, d, "tokens.json") }, "tokens.json is missing"},
		"no tokens.css":     {func(t *testing.T, d string) { gone(t, d, "tokens.css") }, "tokens.css is missing"},
		"no fonts.css":      {func(t *testing.T, d string) { gone(t, d, "fonts.css") }, "fonts.css is missing"},
		"no logo":           {func(t *testing.T, d string) { gone(t, d, "logo/logo-dark.svg") }, "logo/logo-dark.svg is missing"},
		"no reference":      {func(t *testing.T, d string) { gone(t, d, "reference/components.css") }, "reference/components.css is missing"},
		"tokens not JSON":   {func(t *testing.T, d string) { edit(t, d, "tokens.json", "{", "(") }, "tokens.json"},
		"a missing colour":  {func(t *testing.T, d string) { edit(t, d, "tokens.json", `"muted"`, `"mutted"`) }, "light.muted"},
		"a colour not hex":  {func(t *testing.T, d string) { edit(t, d, "tokens.json", `"#FBF9F6"`, `"cream"`) }, "light.bg"},
		"a missing role":    {func(t *testing.T, d string) { edit(t, d, "tokens.json", `"heading": {`, `"headline": {`) }, "type.fonts.heading"},
		"a missing section": {func(t *testing.T, d string) { edit(t, d, "tokens.json", `"radius"`, `"radii"`) }, "radius"},
		"a missing font file": {func(t *testing.T, d string) {
			gone(t, d, "fonts/youngserif/YoungSerif-Regular.ttf")
		}, "fonts/youngserif holds no font file"},
		"a missing licence file": {func(t *testing.T, d string) { gone(t, d, "fonts/figtree/OFL.txt") }, "fonts/figtree holds no licence file"},
		"a font folder outside":  {func(t *testing.T, d string) { edit(t, d, "tokens.json", `"fonts/youngserif"`, `"../youngserif"`) }, "type.fonts.wordmark.files"},
		"a web font not there": {func(t *testing.T, d string) {
			gone(t, d, "fonts/youngserif/web/YoungSerif-Regular.woff2")
		}, "fonts.css names fonts/youngserif/web/YoungSerif-Regular.woff2"},
		"a font from the network": {func(t *testing.T, d string) {
			edit(t, d, "fonts.css", `url("fonts/youngserif/web/YoungSerif-Regular.woff2")`, `url("https://example.com/a.woff2")`)
		}, "fonts.css names https://example.com/a.woff2"},
		"a property tokens.css lacks": {func(t *testing.T, d string) {
			p := filepath.Join(d, "tokens.css") // every block of it: the light one and the two dark ones
			b, _ := os.ReadFile(p)
			if err := os.WriteFile(p, []byte(strings.ReplaceAll(string(b), "--color-accent:", "--colour-accent:")), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "tokens.css does not set --color-accent"},
		"a symlink": {func(t *testing.T, d string) {
			if err := os.Symlink("/etc/hostname", filepath.Join(d, "logo", "other.svg")); err != nil {
				t.Fatal(err)
			}
		}, "logo/other.svg is not a regular file"},
		"a git file": {func(t *testing.T, d string) {
			if err := os.WriteFile(filepath.Join(d, "logo", ".gitignore"), []byte("*\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "logo/.gitignore"},
	}
	for name, c := range cases {
		dir := fixture(t)
		c.damage(t, dir)
		if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: Load() = %v, want an error naming %q", name, err, c.want)
		}
	}
}

// The reference stylesheet is the list of the layout classes (brand tools spec §5.5): a design input whose stylesheet
// lacks one was generated before they were, and no prototype can be laid out with it. The operator is told before any
// session starts, with Gungnir's reason, which says what to do.
func TestADesignInputWithoutLayoutIsRefused(t *testing.T) {
	const all = "ds-page, ds-stack, ds-row, ds-grid"
	for name, c := range map[string]struct {
		damage func(css string) string
		lacks  string
	}{
		"a reference from before the layout classes": {func(css string) string {
			before, rest, _ := strings.Cut(css, "/* Layout:")
			_, after, _ := strings.Cut(rest, "\n\n")
			return before + after
		}, all},
		"a stylesheet with no grid": {func(css string) string { return strings.ReplaceAll(css, "ds-grid", "ds-columns") }, "ds-grid"},
		"a class named in a comment only": {func(css string) string {
			return strings.ReplaceAll(css, "ds-page", "ds-frame") + "/* .ds-page is the page frame. */\n"
		}, "ds-page"},
	} {
		dir := fixture(t)
		p := filepath.Join(dir, "reference", "components.css")
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		css := c.damage(string(b))
		for _, class := range strings.Split(c.lacks, ", ") {
			if strings.Contains(strings.ReplaceAll(css, "/* ."+class, ""), "."+class) {
				t.Fatalf("%s: the stylesheet still holds .%s, so the test proves nothing", name, class)
			}
		}
		if err := os.WriteFile(p, []byte(css), 0o644); err != nil {
			t.Fatal(err)
		}
		want := "the reference's components.css has no " + c.lacks + ": a design input holds the layout classes " + all + ", so regenerate its reference"
		if got := schema.LayoutRefusal(Classes([]byte(css))); got != want {
			t.Errorf("%s: Gungnir's reason is %q, want %q", name, got, want)
		}
		if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: Load() = %v, want a refusal that says %q", name, err, want)
		}
	}
	// The fixture, which holds them all, loads, and lists them with the steps of its gap.
	in, err := Load(fixture(t))
	if err != nil {
		t.Fatalf("Load() of a design input with the layout classes = %v", err)
	}
	if missing := schema.MissingLayoutClasses(in.Classes()); len(missing) != 0 {
		t.Errorf("Classes() lacks %q", missing)
	}
	if got := strings.Join(in.GapSteps(), ", "); got != "1, 2, 3, 4, 5, 6, 7" {
		t.Errorf("GapSteps() = %q, want the seven steps of the fixture's spacing scale", got)
	}
}

func TestLoadNamesEveryProblemAtOnce(t *testing.T) {
	dir := fixture(t)
	gone(t, dir, "tokens.css")
	gone(t, dir, "fonts/figtree/OFL.txt")
	_, err := Load(dir)
	if err == nil || !strings.Contains(err.Error(), "tokens.css is missing") || !strings.Contains(err.Error(), "no licence file") {
		t.Errorf("Load() = %v, want both problems", err)
	}
}

func TestWriteReplacesWhatWasThereWithExactlyTheInput(t *testing.T) {
	in, err := Load(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	root, outside := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "keep"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A planted link where the copy goes: the link goes, and nothing is written through it.
	if err := os.Symlink(outside, filepath.Join(root, "design")); err != nil {
		t.Fatal(err)
	}
	if err := in.Write(root, "design"); err != nil {
		t.Fatalf("Write() = %v", err)
	}
	if names, _ := os.ReadDir(outside); len(names) != 1 {
		t.Errorf("Write() wrote through the link: %v", names)
	}
	got, err := Load(filepath.Join(root, "design"))
	if err != nil || got.SHA256 != in.SHA256 {
		t.Fatalf("the copy loads as %v (%v), want the input's hash", got, err)
	}
	if err := os.WriteFile(filepath.Join(root, "design", "stale"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := in.Write(root, "design"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "design", "stale")); !os.IsNotExist(err) {
		t.Errorf("a file the input does not hold stays in the copy: %v", err)
	}
}

// The target height of a button and a field is the design system's (tokens.json, target), which Load requires: the
// rendered check measures against it, and no other number stands in for it.
func TestTheTargetHeightIsTheOneTheTokensSet(t *testing.T) {
	in, err := Load(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	if got := in.Target(); got != 44 {
		t.Errorf("Target() = %v, want the fixture's 44", got)
	}
	dir := fixture(t)
	edit(t, dir, "tokens.json", `"target": 44`, `"target": 48.5`)
	if in, err = Load(dir); err != nil || in.Target() != 48.5 {
		t.Errorf("Target() = %v (%v), want 48.5", in.Target(), err)
	}
	gone := fixture(t)
	edit(t, gone, "tokens.json", `"target": 44`, `"target": 0`)
	if _, err := Load(gone); err == nil || !strings.Contains(err.Error(), "target is missing") {
		t.Errorf("Load() = %v, want an input with no target refused", err)
	}
}

func putFile(t *testing.T, dir, name, text string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadRefusesABadManifestAndNamesIt(t *testing.T) {
	for name, c := range map[string]struct{ manifest, want string }{
		"another key":        {"colours: [a]\n", "manifest.yaml has the key colours; its one key is stylesheets"},
		"not a mapping":      {"- reference/extra.css\n", "manifest.yaml is not a YAML mapping; its one key is stylesheets"},
		"empty":              {"", "manifest.yaml is not a YAML mapping; its one key is stylesheets"},
		"not a list":         {"stylesheets: reference/extra.css\n", "manifest.yaml: stylesheets is not a list of texts"},
		"not texts":          {"stylesheets: [1]\n", "manifest.yaml: stylesheets is not a list of texts"},
		"a missing file":     {"stylesheets: [reference/none.css]\n", "manifest.yaml lists reference/none.css, which is not a file of the input"},
		"a path with dots":   {"stylesheets: [reference/../reference/extra.css]\n", "manifest.yaml lists reference/../reference/extra.css, which is not a file of the input"},
		"an absolute path":   {"stylesheets: [/reference/extra.css]\n", "manifest.yaml lists /reference/extra.css, which is not a file of the input"},
		"a folder":           {"stylesheets: [reference]\n", "manifest.yaml lists reference, which is not a file of the input"},
		"a file not a sheet": {"stylesheets: [tokens.json]\n", "manifest.yaml lists tokens.json, which is not a .css file"},
	} {
		dir := fixture(t)
		putFile(t, dir, "reference/extra.css", ".ds-tabs { display: flex; }\n")
		putFile(t, dir, "manifest.yaml", c.manifest)
		_, err := Load(dir)
		if err == nil || !strings.Contains(err.Error(), "fails the token contract:") || !strings.Contains(err.Error(), "\n  "+c.want+"\n") && !strings.HasSuffix(err.Error(), "\n  "+c.want) {
			t.Errorf("%s: Load() = %v, want the line %q", name, err, c.want)
		}
	}
}

func TestStylesheetsAreTheListedOnesOnce(t *testing.T) {
	for name, c := range map[string]struct {
		manifest string // "" for no manifest
		want     []string
	}{
		"no manifest":   {"", nil},
		"an empty list": {"stylesheets: []\n", nil},
		"no key":        {"{}\n", nil},
		"the base":      {"stylesheets: [reference/components.css]\n", nil},
		"in order":      {"stylesheets: [reference/b.css, reference/extra.css]\n", []string{"reference/b.css", "reference/extra.css"}},
		"listed twice":  {"stylesheets: [reference/extra.css, reference/b.css, reference/extra.css, reference/components.css]\n", []string{"reference/extra.css", "reference/b.css"}},
	} {
		dir := fixture(t)
		putFile(t, dir, "reference/extra.css", ".ds-tabs { display: flex; }\n[data-gap=\"99\"] { gap: 1px; }\n")
		putFile(t, dir, "reference/b.css", ".ds-b { color: red; }\n")
		if c.manifest != "" {
			putFile(t, dir, "manifest.yaml", c.manifest)
		}
		in, err := Load(dir)
		if err != nil {
			t.Fatalf("%s: Load() = %v", name, err)
		}
		if got := in.Stylesheets(); len(got) != len(c.want) || (len(got) > 0 && strings.Join(got, ",") != strings.Join(c.want, ",")) {
			t.Errorf("%s: Stylesheets() = %v, want %v", name, got, c.want)
		}
	}
}

func TestAFurtherStylesheetAddsClassesButNotGapSteps(t *testing.T) {
	plain, err := Load(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	dir := fixture(t)
	putFile(t, dir, "reference/extra.css", ".ds-tabs { display: flex; }\n[data-gap=\"99\"] { gap: 1px; }\n")
	putFile(t, dir, "manifest.yaml", "stylesheets: [reference/extra.css]\n")
	in, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(in.Classes(), "ds-tabs") || slices.Contains(plain.Classes(), "ds-tabs") {
		t.Errorf("Classes() = %v, want ds-tabs only with the manifest", in.Classes())
	}
	if !slices.IsSorted(in.Classes()) || len(slices.Compact(slices.Clone(in.Classes()))) != len(in.Classes()) {
		t.Errorf("Classes() = %v, want it sorted and each once", in.Classes())
	}
	if slices.Contains(in.GapSteps(), "99") || !slices.Equal(in.GapSteps(), plain.GapSteps()) {
		t.Errorf("GapSteps() = %v, want %v", in.GapSteps(), plain.GapSteps())
	}
	in.Stylesheets()[0] = "x"
	if in.Stylesheets()[0] != "reference/extra.css" {
		t.Error("Stylesheets() returns the input's own list")
	}
}

func TestTheHashCoversTheManifest(t *testing.T) {
	plain, err := Load(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	dir := fixture(t)
	putFile(t, dir, "manifest.yaml", "stylesheets: []\n")
	if in, err := Load(dir); err != nil || in.SHA256 == plain.SHA256 {
		t.Errorf("a manifest keeps the hash (%v)", err)
	}
}

func TestAFurtherStylesheetThatLoadsFromOutsideIsRefused(t *testing.T) {
	const tail = ": a further stylesheet loads nothing from outside the pages' folder"
	for name, c := range map[string]struct{ css, text string }{
		"import":    {"@import \"x.css\";\n", "@import"},
		"url":       {".a { background: url(x.png); }\n", "url("},
		"image-set": {".a { background: image-set(\"x.png\" 1x); }\n", "image-set("},
		"src":       {".a { mask: src(x.svg); }\n", "src("},
		"backslash": {".a::before { content: \"\\2014\"; }\n", "\\"},
		"case":      {".a { background: URL(x.png); }\n", "url("},
		"comment":   {"/* url( */\n", "url("},
	} {
		dir := fixture(t)
		putFile(t, dir, "reference/extra.css", c.css)
		putFile(t, dir, "manifest.yaml", "stylesheets: [reference/extra.css]\n")
		want := "reference/extra.css, listed in manifest.yaml, holds " + c.text + tail
		_, err := Load(dir)
		if err == nil || !strings.Contains(err.Error(), "\n  "+want) {
			t.Errorf("%s: Load() = %v, want the line %q", name, err, want)
		}
	}

	dir := fixture(t)
	putFile(t, dir, "manifest.yaml", "stylesheets: [reference/components.css]\n")
	if _, err := Load(dir); err != nil {
		t.Errorf("a listed components.css is not checked: Load() = %v", err)
	}
}
