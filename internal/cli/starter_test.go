package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/starter/startertest"
)

const starterFiles = `.devcontainer/devcontainer.json
.env.example
.gitignore
Makefile
compose.yaml
repos/api/.dockerignore
repos/api/Containerfile
repos/web/.dockerignore
repos/web/Containerfile
`

// lines prefixes each path of starterFiles with what was done to it.
func lines(what string) string {
	var b strings.Builder
	for _, p := range strings.Split(strings.TrimSpace(starterFiles), "\n") {
		b.WriteString(what + " " + p + "\n")
	}
	return b.String()
}

// ygg project init renders Example Studio's files into its umbrella and leaves, one line per file; a second run keeps
// them all and says there is nothing to write.
func TestStarterWritesTheFilesOnceAndThenNothing(t *testing.T) {
	t.Parallel()
	f := startertest.Build(t, startertest.Umbrella)
	code, out, errOut := ygg(t, "project", "init", "--config", f.Config, f.Umbrella)
	if code != 0 || out != lines("wrote") {
		t.Fatalf("exit %d:\n%s%s\nwant:\n%s", code, out, errOut, lines("wrote"))
	}
	golden := filepath.Join(startertest.Testdata(), "golden")
	b, err := os.ReadFile(filepath.Join(golden, "compose.yaml.golden"))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(f.Umbrella, "compose.yaml")); string(got) != string(b) {
		t.Errorf("compose.yaml is not the golden one:\n%s", got)
	}
	code, out, errOut = ygg(t, "project", "init", "--config", f.Config, f.Umbrella)
	if code != 0 || out != lines("kept")+"nothing to write\n" {
		t.Fatalf("second run: exit %d:\n%s%s", code, out, errOut)
	}
}

// The umbrella defaults to the current folder; --dry-run prints what it would write and writes nothing.
// serial: t.Chdir changes the process's folder.
func TestStarterDryRun(t *testing.T) {
	f := startertest.Build(t, startertest.Umbrella)
	t.Chdir(f.Umbrella)
	code, out, errOut := ygg(t, "project", "init", "--dry-run", "--config", f.Config)
	if code != 0 || out != lines("would write") {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(f.Umbrella, "compose.yaml")); err == nil {
		t.Error("a dry run wrote compose.yaml")
	}
}

// --replace overwrites a file the product has; without it the file is kept.
func TestStarterReplace(t *testing.T) {
	t.Parallel()
	f := startertest.Build(t, startertest.Umbrella)
	startertest.Write(t, filepath.Join(f.Umbrella, "Makefile"), "all:\n")
	// An untracked file: git could not bring it back, so --replace refuses it and writes nothing.
	code, out, errOut := ygg(t, "project", "init", "--replace", "--config", f.Config, f.Umbrella)
	if code != 1 || out != "" || !strings.Contains(errOut, "Makefile") || !strings.Contains(errOut, "does not track") {
		t.Fatalf("--replace over an untracked file: exit %d:\n%s%s", code, out, errOut)
	}
	if b, _ := os.ReadFile(filepath.Join(f.Umbrella, "Makefile")); string(b) != "all:\n" {
		t.Fatalf("a refused --replace changed the Makefile: %q", b)
	}
	startertest.Git(t, f.Umbrella, "add", "Makefile")
	startertest.Git(t, f.Umbrella, "commit", "-q", "-m", "hand-made Makefile")
	code, out, _ = ygg(t, "project", "init", "--config", f.Config, f.Umbrella)
	if code != 0 || !strings.Contains(out, "kept Makefile\n") || !strings.Contains(out, "wrote compose.yaml\n") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	code, out, _ = ygg(t, "project", "init", f.Umbrella, "--replace", "--config", f.Config)
	if code != 0 || out != strings.Replace(lines("kept"), "kept Makefile", "replaced Makefile", 1) {
		t.Fatalf("--replace: exit %d:\n%s", code, out)
	}
}

// A refusal is exit 1 with the reason; bad usage is exit 2.
func TestStarterRefusalsAndUsage(t *testing.T) {
	t.Parallel()
	noRuntime := startertest.Build(t, strings.Replace(startertest.Umbrella, "runtime: niflheim-local\nruntime_version: 0.2.0\n", "", 1))
	code, out, errOut := ygg(t, "project", "init", "--config", noRuntime.Config, noRuntime.Umbrella)
	if code != 1 || out != "" || !strings.Contains(errOut, "no runtime realm") {
		t.Errorf("no runtime realm: exit %d:\n%s%s", code, out, errOut)
	}

	noDev := startertest.Build(t, startertest.Umbrella)
	if err := os.RemoveAll(filepath.Join(noDev.Umbrella, "repos", "api", ".devcontainer")); err != nil {
		t.Fatal(err)
	}
	code, _, errOut = ygg(t, "project", "init", "--config", noDev.Config, noDev.Umbrella)
	if code != 1 || !strings.Contains(errOut, "repos/api") {
		t.Errorf("no dev container: exit %d: %s", code, errOut)
	}

	check := startertest.Build(t, startertest.Umbrella)
	pack := filepath.Join(check.Store, "niflheim-local", "pack.yaml")
	b, err := os.ReadFile(pack)
	if err != nil {
		t.Fatal(err)
	}
	startertest.Write(t, pack, strings.Replace(string(b), "compose_version: \"2.40.3\"\n", "", 1))
	code, _, errOut = ygg(t, "project", "init", "--config", check.Config, check.Umbrella)
	if code != 1 || !strings.Contains(errOut, "compose version") {
		t.Errorf("Check's refusal: exit %d: %s", code, errOut)
	}

	f := startertest.Build(t, startertest.Umbrella)
	noRealms := filepath.Join(t.TempDir(), "factory.yaml")
	startertest.Write(t, noRealms, "roles:\n  planner: { agent: scripted, model: none, options: { script: none } }\n"+
		"budget:\n  per_run: { tokens: 1, turns: 1 }\n  per_day: { tokens: 1, turns: 1 }\n")
	if code, _, errOut = ygg(t, "project", "init", "--config", noRealms, f.Umbrella); code != 1 || !strings.Contains(errOut, "realms") {
		t.Errorf("no realms section: exit %d: %s", code, errOut)
	}

	for _, args := range [][]string{{f.Umbrella, f.Umbrella}, {"--force", f.Umbrella}, {"--project", f.Umbrella}, {"--mode", "unattended"}} {
		code, _, errOut := ygg(t, append([]string{"project", "init", "--config", f.Config}, args...)...)
		if code != 2 {
			t.Errorf("%q: exit %d, want 2 (usage): %s", args, code, errOut)
		}
	}
	if _, err := os.Stat(filepath.Join(f.Umbrella, "compose.yaml")); err == nil {
		t.Error("a refused run wrote compose.yaml")
	}
}

// A product that has a .gitignore of its own (init writes .factory/) gets the template's lines appended, keeps its
// own, and a second run has nothing to write.
func TestStarterMergesTheGitignore(t *testing.T) {
	t.Parallel()
	f := startertest.Build(t, startertest.Umbrella)
	path := filepath.Join(f.Umbrella, ".gitignore")
	startertest.Write(t, path, ".factory/\n")
	code, out, errOut := ygg(t, "project", "init", "--config", f.Config, f.Umbrella)
	want := strings.Replace(lines("wrote"), "wrote .gitignore\n", "merged .gitignore (+2 lines)\n", 1)
	if code != 0 || out != want {
		t.Fatalf("exit %d:\n%s%s\nwant:\n%s", code, out, errOut, want)
	}
	if got, _ := os.ReadFile(path); string(got) != ".factory/\n.env\n.data/\n" {
		t.Errorf(".gitignore = %q", got)
	}
	code, out, errOut = ygg(t, "project", "init", "--replace", "--config", f.Config, f.Umbrella)
	if code != 0 || out != lines("kept")+"nothing to write\n" {
		t.Fatalf("second run: exit %d:\n%s%s", code, out, errOut)
	}
}
