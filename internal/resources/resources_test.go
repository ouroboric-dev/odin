package resources

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadNamesEveryProblemOfTheFolder(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, dir, "resources.yaml", `files:
  - path: a.md
    about: one
  - path: gone.md
    about: two
  - path: b.md
  - path: ../x
    about: three
  - path: c.md
    about: four
    extra: x
`)
	write(t, dir, "a.md", "a")
	write(t, dir, "briefs/old.md", "old")
	write(t, dir, ".gitignore", "x")
	if err := os.Symlink("a.md", filepath.Join(dir, "link.md")); err != nil {
		t.Fatal(err)
	}
	_, err := Load(dir)
	if err == nil {
		t.Fatal("no error")
	}
	for _, want := range []string{
		"resources: briefs/old.md is not listed in resources.yaml",
		"resources: gone.md is listed but missing",
		"resources: link.md is not a regular file",
		"resources: .gitignore is a git file",
		"resources: b.md has no about",
		"resources: ../x is not a path inside the folder",
		"resources: entry 5 has the key extra; an entry has only path and about",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q:\n%v", want, err)
		}
	}
}

func TestLoadRefusesTheManifestItself(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ yaml, want string }{
		"missing":   {"", "resources: resources.yaml is missing"},
		"bad yaml":  {"files: [", "resources: resources.yaml is not valid YAML: "},
		"key":       {"files: [{path: a, about: b}]\nx: 1\n", "resources: resources.yaml has the key x; it has only files"},
		"empty":     {"files: []\n", "resources: resources.yaml lists no files"},
		"self":      {"files: [{path: resources.yaml, about: b}]\n", "resources: resources.yaml cannot list itself"},
		"twice":     {"files: [{path: a, about: b}, {path: a, about: c}]\n", "resources: a is listed twice"},
		"no path":   {"files: [{about: b}]\n", "resources: entry 1 has no path"},
		"backslash": {"files: [{path: 'a\\b.md', about: b}]\n", "resources: a\\b.md is not a path inside the folder"},
		"line":      {"files: [{path: a, about: \"b\\nc\"}]\n", "resources: a: about is one line"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			write(t, dir, "a", "a")
			if tc.yaml != "" {
				write(t, dir, "resources.yaml", tc.yaml)
			}
			if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q", err, tc.want)
			}
		})
	}
	if _, err := Load(filepath.Join(t.TempDir(), "none")); err == nil {
		t.Error("a missing folder was accepted")
	}
	f := filepath.Join(t.TempDir(), "f")
	write(t, filepath.Dir(f), "f", "x")
	if _, err := Load(f); err == nil || !strings.Contains(err.Error(), "is not a folder") {
		t.Errorf("a file: %v", err)
	}
}

func TestLoadTooMany(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	var sb strings.Builder
	sb.WriteString("files:\n")
	for i := range 501 {
		n := filepath.Join("d", string(rune('a'+i%26))+strings.Repeat("x", i/26))
		write(t, dir, n, "")
		sb.WriteString("  - {path: " + filepath.ToSlash(n) + ", about: x}\n")
	}
	write(t, dir, "resources.yaml", sb.String())
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "resources: 501 files, at most 500") {
		t.Errorf("got %v", err)
	}
}

func TestLoadValidFolderKeepsOrderAndHashes(t *testing.T) {
	t.Parallel()
	build := func(about, content, p string) *Input {
		dir := t.TempDir()
		write(t, dir, "resources.yaml", "files:\n  - path: z.md\n    about: "+about+"\n  - path: "+p+"\n    about: second\n")
		write(t, dir, "z.md", content)
		write(t, dir, p, "other")
		in, err := Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		return in
	}
	base := build("first", "zz", "a/b.md")
	e := base.Entries()
	if len(e) != 2 || e[0].Path != "z.md" || e[0].About != "first" || e[1].Path != "a/b.md" {
		t.Fatalf("entries %v", e)
	}
	if string(base.File("z.md")) != "zz" || len(base.SHA256) != 64 {
		t.Errorf("file %q hash %q", base.File("z.md"), base.SHA256)
	}
	if build("first", "zz", "a/b.md").SHA256 != base.SHA256 {
		t.Error("hash is not stable")
	}
	for name, in := range map[string]*Input{"about": build("changed", "zz", "a/b.md"), "byte": build("first", "zy", "a/b.md"), "path": build("first", "zz", "a/c.md")} {
		if in.SHA256 == base.SHA256 {
			t.Errorf("hash does not change with the %s", name)
		}
	}
	out := t.TempDir()
	write(t, out, "res/stale", "x")
	if err := base.Write(out, "res"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, "res", "stale")); err == nil {
		t.Error("stale file kept")
	}
	if b, _ := os.ReadFile(filepath.Join(out, "res", "a", "b.md")); string(b) != "other" {
		t.Errorf("written %q", b)
	}
	if _, err := Load(filepath.Join(out, "res")); err != nil {
		t.Errorf("the written copy does not load: %v", err)
	}
}
