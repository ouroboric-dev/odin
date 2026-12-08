package graphserve

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"regexp"
	"strings"
	"testing"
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

// Each font file hashes to the value fonts/SOURCES.md gives on the line that names it.
func TestFontsMatchSources(t *testing.T) {
	sources := string(read(t, "fonts/SOURCES.md"))
	for _, name := range []string{"Inter-Regular.woff2", "Inter-SemiBold.woff2", "JetBrainsMono-Regular.woff2", "JetBrainsMono-SemiBold.woff2"} {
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
		if got := sum(read(t, "fonts/"+name)); got != want {
			t.Errorf("%s hashes to %s, SOURCES.md says %s", name, got, want)
		}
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
