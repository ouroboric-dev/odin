package graphserve

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func read(t *testing.T, name string) []byte {
	t.Helper()
	b, err := fs.ReadFile(Assets(), name)
	if err != nil {
		t.Fatalf("Assets() has no %s: %v", name, err)
	}
	return b
}

// The first line of tokens.css names the source's SHA-256; the text between that line and the first generated rule
// is the source, and must hash to it.
func TestTokensCopyWhole(t *testing.T) {
	text := string(read(t, "tokens.css"))
	first, rest, ok := strings.Cut(text, "\n")
	if !ok {
		t.Fatal("tokens.css has one line")
	}
	m := regexp.MustCompile(`sha256 ([0-9a-f]{64})\.`).FindStringSubmatch(first)
	if m == nil {
		t.Fatalf("the first line names no sha256: %q", first)
	}
	end := strings.Index(rest, `:root[data-theme="light"]`)
	if end < 0 {
		t.Fatal("tokens.css has no generated light rule")
	}
	if got := sum([]byte(rest[:end])); got != m[1] {
		t.Errorf("the source text hashes to %s, the first line names %s", got, m[1])
	}
	if !strings.Contains(rest[end:], `:root[data-theme="dark"]`) {
		t.Error("tokens.css has no generated dark rule")
	}
}

// Each font file in fonts/ has a row in fonts/SOURCES.md, and hashes to the value on that row.
func TestFontsMatchSources(t *testing.T) {
	sources := string(read(t, "fonts/SOURCES.md"))
	fonts, err := fs.Glob(Assets(), "fonts/*.woff2")
	if err != nil || len(fonts) != 4 {
		t.Fatalf("want the 4 font files, got %v (%v)", fonts, err)
	}
	for _, f := range fonts {
		name := path.Base(f)
		var want string
		for _, line := range strings.Split(sources, "\n") {
			if strings.Contains(line, "`"+name+"`") {
				if m := regexp.MustCompile(`\b[0-9a-f]{64}\b`).FindString(line); m != "" {
					want = m
				}
			}
		}
		if want == "" {
			t.Errorf("SOURCES.md gives no sha256 for %s", name)
			continue
		}
		if got := sum(read(t, f)); got != want {
			t.Errorf("%s hashes to %s, SOURCES.md says %s", name, got, want)
		}
	}
}

// page.html is left out of every way an fs.FS can be asked, and everything else stays.
func TestHidePageHTML(t *testing.T) {
	fsys := hide(fstest.MapFS{
		"page.html":       {Data: []byte("x")},
		"tokens.css":      {Data: []byte("c")},
		"fonts/a.woff2":   {Data: []byte("f")},
		"fonts/page.html": {Data: []byte("kept: only the root one is hidden")},
	}, "page.html")
	if _, err := fsys.Open("page.html"); err == nil {
		t.Error("Open(page.html) succeeds")
	}
	if _, err := fs.ReadFile(fsys, "page.html"); err == nil {
		t.Error("ReadFile(page.html) succeeds")
	}
	if _, err := fs.Stat(fsys, "page.html"); err == nil {
		t.Error("Stat(page.html) succeeds")
	}
	var names []string
	es, err := fs.ReadDir(fsys, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range es {
		names = append(names, e.Name())
	}
	if !slices.Equal(names, []string{"fonts", "tokens.css"}) {
		t.Errorf("root listing is %v", names)
	}
	if m, _ := fs.Glob(fsys, "*"); !slices.Equal(m, []string{"fonts", "tokens.css"}) {
		t.Errorf("Glob(*) is %v", m)
	}
	var walked []string
	_ = fs.WalkDir(fsys, ".", func(p string, _ fs.DirEntry, err error) error {
		walked = append(walked, p)
		return err
	})
	if !slices.Equal(walked, []string{".", "fonts", "fonts/a.woff2", "fonts/page.html", "tokens.css"}) {
		t.Errorf("WalkDir saw %v", walked)
	}
	if err := fstest.TestFS(fsys, "tokens.css", "fonts/a.woff2"); err != nil {
		t.Error(err)
	}
}

func TestAssetsFS(t *testing.T) {
	if err := fstest.TestFS(Assets(), "tokens.css", "fonts/SOURCES.md", "logo/favicon.svg"); err != nil {
		t.Error(err)
	}
}

// The logo files are the ouroboric repo's, at commit 1712f7525fd0227caa995aff3f8348c9e3c15ce2, unchanged.
func TestLogoUnchanged(t *testing.T) {
	want := map[string]string{
		"logo/ouroboric-icon.svg":      "3698baec3832e33fcca4c4e71c502c806ecd5edd262c50459b2abac142e20c69",
		"logo/ouroboric-icon-dark.svg": "c6d26f27d836ece1dc85af39cfcd0166f377d7e79e5e7ef28bf8338477d6b2bb",
		"logo/favicon.svg":             "3d4ff67d588a98c3abbf98b59580234ec41ca2eada30be2eb9025af55d3f599e",
		"logo/favicon.ico":             "bad1ebf661e711797e8f1ea5e16890afe2a34f24c6a067d047148b0e16ae1c52",
	}
	for name, h := range want {
		if got := sum(read(t, name)); got != h {
			t.Errorf("%s hashes to %s, want %s", name, got, h)
		}
	}
}
