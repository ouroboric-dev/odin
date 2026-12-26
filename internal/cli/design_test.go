package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunTakesTheDesignInput(t *testing.T) {
	t.Parallel()
	graph := t.TempDir()
	if err := os.CopyFS(graph, os.DirFS(toyRealm(t))); err != nil {
		t.Fatal(err)
	}
	pack := filepath.Join(graph, "pack.yaml")
	b, err := os.ReadFile(pack)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pack, append(b, "design_input: true\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	input, err := filepath.Abs("../../testdata/design-input")
	if err != nil {
		t.Fatal(err)
	}
	dir, config := project(t, "script.yaml", "")
	if code, _, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", graph); code != ExitRefused || !strings.Contains(errOut, "--design") {
		t.Errorf("run without a design input: exit %d: %s", code, errOut)
	}
	// A design input whose reference was written before the layout classes is refused as the run starts, with what to do.
	unlaid := t.TempDir()
	if err := os.CopyFS(unlaid, os.DirFS(input)); err != nil {
		t.Fatal(err)
	}
	sheet := filepath.Join(unlaid, "reference", "components.css")
	css, err := os.ReadFile(sheet)
	if err != nil {
		t.Fatal(err)
	}
	before, rest, found := strings.Cut(string(css), "/* Layout:")
	_, after, _ := strings.Cut(rest, "\n\n")
	if !found || strings.Contains(before+after, "ds-page") {
		t.Fatal("the fixture's stylesheet does not hold its layout classes in one part, so the test proves nothing")
	}
	if err := os.WriteFile(sheet, []byte(before+after), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", graph, "--design", unlaid); code != ExitRefused ||
		!strings.Contains(errOut, "has no ds-page, ds-stack, ds-row, ds-grid") || !strings.Contains(errOut, "so regenerate its reference") {
		t.Errorf("run with a design input that has no layout classes: exit %d: %s", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(dir, ".factory")); !os.IsNotExist(err) {
		t.Errorf("the refused run created .factory/: %v", err)
	}
	if code, _, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", graph, "--design", input); code != ExitStopped {
		t.Errorf("run with a design input: exit %d: %s", code, errOut)
	}
}
