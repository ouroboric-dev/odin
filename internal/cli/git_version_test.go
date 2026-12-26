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
