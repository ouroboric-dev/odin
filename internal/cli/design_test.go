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
	if code, _, errOut := ygg(t, "run", "--project", dir, "--config", config, "--graph", graph); code != ExitRefused || !strings.Contains(errOut, "--design") {
		t.Errorf("run without a design input: exit %d: %s", code, errOut)
	}
	if code, _, errOut := ygg(t, "run", "--project", dir, "--config", config, "--graph", graph, "--design", input); code != ExitStopped {
		t.Errorf("run with a design input: exit %d: %s", code, errOut)
	}
}
