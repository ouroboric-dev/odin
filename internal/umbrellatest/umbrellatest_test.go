package umbrellatest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// modules writes a .gitmodules listing name -> path pairs, in the given order.
func modules(pairs ...string) string {
	var b strings.Builder
	for i := 0; i+1 < len(pairs); i += 2 {
		b.WriteString("[submodule \"" + pairs[i] + "\"]\n\tpath = " + pairs[i+1] + "\n\turl = https://example.invalid/" + pairs[i] + ".git\n")
	}
	return b.String()
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// tree builds <root>/umb with the given .gitmodules (none when empty) and odin at odinPath, whose go.mod names the
// odin module, and makes the working directory <odin>/internal/x. It returns the umbrella's folder.
func tree(t *testing.T, gitmodules, odinPath string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	u := filepath.Join(root, "umb")
	if gitmodules != "" {
		write(t, filepath.Join(u, ".gitmodules"), gitmodules)
	}
	odin := filepath.Join(u, odinPath)
	write(t, filepath.Join(odin, "go.mod"), "module github.com/ouroboric-dev/odin\n\ngo 1.26.0\n")
	inside := filepath.Join(odin, "internal", "x")
	if err := os.MkdirAll(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(inside)
	return u
}

func TestLeafFlat(t *testing.T) {
	u := tree(t, modules("odin", "odin", "voluspa", "voluspa"), "odin")
	if err := os.Mkdir(filepath.Join(u, "voluspa"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, ok := Leaf("voluspa")
	if want := filepath.Join(u, "voluspa"); !ok || got != want {
		t.Errorf("Leaf(voluspa) = %q, %v, want %q, true", got, ok, want)
	}
}

func TestLeafGrouped(t *testing.T) {
	u := tree(t, modules("odin", "engine/odin", "voluspa", "libraries/voluspa"), "engine/odin")
	if err := os.MkdirAll(filepath.Join(u, "libraries", "voluspa"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, ok := Leaf("voluspa")
	if want := filepath.Join(u, "libraries", "voluspa"); !ok || got != want {
		t.Errorf("Leaf(voluspa) = %q, %v, want %q, true", got, ok, want)
	}
}

func TestLeafMissingFolder(t *testing.T) {
	tree(t, modules("odin", "odin", "voluspa", "voluspa"), "odin")
	if got, ok := Leaf("voluspa"); ok {
		t.Errorf("Leaf(voluspa) = %q, true, want false: the folder is not on disk", got)
	}
	if got, ok := Leaf("nothing"); ok {
		t.Errorf("Leaf(nothing) = %q, true, want false: not listed", got)
	}
}

func TestLeafNoUmbrella(t *testing.T) {
	tree(t, "", "odin")
	if got, ok := Leaf("odin"); ok {
		t.Errorf("Leaf(odin) = %q, true, want false: no .gitmodules above odin", got)
	}
}

func TestLeafNamePrefix(t *testing.T) {
	u := tree(t, modules("odin-x", "odin-x", "odin", "odin"), "odin")
	if err := os.Mkdir(filepath.Join(u, "odin-x"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, ok := Leaf("odin")
	if want := filepath.Join(u, "odin"); !ok || got != want {
		t.Errorf("Leaf(odin) = %q, %v, want %q, true", got, ok, want)
	}
}

func TestBeside(t *testing.T) {
	u := tree(t, modules("odin", "odin"), "odin")
	if got, ok := Beside("mimir"); ok {
		t.Errorf("Beside(mimir) = %q, true, want false: missing", got)
	}
	want := filepath.Join(filepath.Dir(u), "mimir")
	if err := os.Mkdir(want, 0o755); err != nil {
		t.Fatal(err)
	}
	if got, ok := Beside("mimir"); !ok || got != want {
		t.Errorf("Beside(mimir) = %q, %v, want %q, true", got, ok, want)
	}
}

// An odin that sits in a folder the .gitmodules does not list is not in that umbrella.
func TestLeafOdinNotListed(t *testing.T) {
	tree(t, modules("voluspa", "voluspa"), "odin")
	if got, ok := Leaf("voluspa"); ok {
		t.Errorf("Leaf(voluspa) = %q, true, want false: odin is not a submodule of that folder", got)
	}
}

// The parser skips comment lines and accepts spaces around the equals sign.
func TestParseGitmodulesCommentsAndSpaces(t *testing.T) {
	file := filepath.Join(t.TempDir(), ".gitmodules")
	write(t, file, "# a comment\n; another comment\n[submodule \"a\"]\n\t# path = wrong\n\t; path = wrong\n\tpath   =   x/a  \n[submodule \"b\"]\n\tpath=y\n")
	got, err := parseGitmodules(file)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["a"] != "x/a" || got["b"] != "y" {
		t.Errorf("parseGitmodules = %v, want a=x/a b=y", got)
	}
}
