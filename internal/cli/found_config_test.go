package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/starter/startertest"
)

// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestDoctorProjectSectionReadsTheConfigOfTheWorkFolder(t *testing.T) {
	work := workFolder(t)
	dir, config := project(t, "script.yaml", "")
	good, err := os.ReadFile(config) //nolint:gosec // the test's own file
	if err != nil {
		t.Fatal(err)
	}
	inWork := filepath.Join(work, "factory.yaml")
	put(t, inWork, string(good))
	t.Chdir(t.TempDir()) // no factory.yaml here
	code, out, _ := ygg(t, "doctor", "--project", dir)
	if code != ExitDone || !strings.Contains(out, "OK    config: "+inWork) {
		t.Errorf("exit %d, want %d and the work folder's config:\n%s", code, ExitDone, out)
	}
	// A factory.yaml in the current folder that does not parse is refused, and never a reason to read the other.
	put(t, "factory.yaml", "roles: [\n")
	here, _ := filepath.Abs("factory.yaml")
	if _, out, _ := ygg(t, "doctor", "--project", dir); !strings.Contains(out, "ERROR config: "+here) || strings.Contains(out, "OK    config: "+inWork) {
		t.Errorf("a broken current folder's config fell through to the work folder's:\n%s", out)
	}
}

// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestProjectInitReadsTheConfigOfTheWorkFolder(t *testing.T) {
	work := workFolder(t)
	f := startertest.Build(t, startertest.Umbrella)
	good, err := os.ReadFile(f.Config) //nolint:gosec // the test's own file
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(work, "factory.yaml"), string(good))
	t.Chdir(t.TempDir()) // no factory.yaml here
	if code, out, errOut := ygg(t, "project", "init", "--dry-run", f.Umbrella); code != starterDone || !strings.Contains(out, "would write .devcontainer/devcontainer.json") {
		t.Errorf("exit %d, want %d and the render from the work folder's config:\n%s%s", code, starterDone, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(f.Umbrella, "compose.yaml")); err == nil {
		t.Error("a dry run wrote compose.yaml")
	}
}
