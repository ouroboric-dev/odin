package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// oldGit puts a git on PATH that says version and does everything else as the real one.
func oldGit(t *testing.T, version string) {
	t.Helper()
	bin := t.TempDir()
	script := "#!/bin/sh\nfor a; do [ \"$a\" = version ] && { echo 'git version " + version + "'; exit 0; }; done\nPATH=${PATH#*:}\nexec git \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// serial: sets the environment.
func TestAnOldGitIsRefused(t *testing.T) {
	h := newHostFixture(t, "true")
	t.Chdir(t.TempDir())
	if code, out := h.host(t, "--config", h.config); code != ExitDone || !strings.Contains(out, "OK    host git: ") {
		t.Errorf("doctor --host with the git of this machine: exit %d:\n%s", code, out)
	}
	oldGit(t, "2.37.7")
	code, out := h.host(t, "--config", h.config)
	if code != ExitFailed {
		t.Errorf("doctor --host with git 2.37.7: exit %d, want %d", code, ExitFailed)
	}
	for _, want := range []string{"ERROR host git: ", "2.37.7", "2.38"} {
		if !strings.Contains(out, want) {
			t.Errorf("doctor --host with git 2.37.7 does not say %q:\n%s", want, out)
		}
	}
}

// A graph that asks for the parts of a plan needs the git that finds their merges, so an older one is refused before the
// run exists. Any other graph runs with it as before.
//
// serial: sets the environment.
func TestARunWithPartsNeedsAGitThatFindsTheirMerges(t *testing.T) {
	graphWith := func(more string) string {
		dir := t.TempDir()
		if err := os.CopyFS(dir, os.DirFS(toyRealm(t))); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, "graph.yaml")
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, append(b, "  - { id: ready, kind: tasks, from: plan"+more+" }\n"...), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	parts, none := graphWith(", parts: true"), graphWith("")
	run := func(graph string) (string, int, string) {
		dir, config := project(t, "script.yaml", "")
		code, _, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", graph)
		return dir, code, errOut
	}
	if _, code, errOut := run(parts); code != ExitStopped {
		t.Errorf("a graph with parts, with the git of this machine: exit %d: %s", code, errOut)
	}
	oldGit(t, "2.37.7")
	dir, code, errOut := run(parts)
	if code != ExitRefused {
		t.Errorf("a graph with parts, with git 2.37.7: exit %d, want %d", code, ExitRefused)
	}
	for _, want := range []string{"node ready", "2.37.7", "2.38"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("the refusal does not say %q: %s", want, errOut)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".factory")); !os.IsNotExist(err) {
		t.Errorf("the refused run created .factory/: %v", err)
	}
	if _, code, errOut := run(none); code != ExitStopped {
		t.Errorf("a graph with no parts, with git 2.37.7: exit %d: %s", code, errOut)
	}
}
