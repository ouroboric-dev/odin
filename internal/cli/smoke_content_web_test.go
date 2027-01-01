package cli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/ouroboric-dev/gleipnir/scripted"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/programtest"
)

// hostRunner stands in for the sandbox of a scripted session: it runs the script's commands, which are this repo's
// own, in dir on this machine with the PATH path, and installs packages without their install scripts.
type hostRunner struct{ dir, path string }

func (h hostRunner) Run(ctx context.Context, c gungnir.Cmd) (gungnir.ExecResult, error) {
	cmd := exec.CommandContext(ctx, "env", append([]string{"PATH=" + h.path}, c.Argv...)...) // env looks the program up on that PATH
	cmd.Dir, cmd.Stdout, cmd.Stderr = h.dir, c.Stdout, c.Stderr
	cmd.Env = append(os.Environ(), "npm_config_ignore_scripts=true")
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return gungnir.ExecResult{ExitCode: exit.ExitCode()}, nil
	}
	return gungnir.ExecResult{}, err
}

// runIn runs a command in dir with the PATH path and fails the test with its output when it fails.
func runIn(t *testing.T, dir, path string, argv ...string) {
	t.Helper()
	cmd := exec.Command("env", append([]string{"PATH=" + path}, argv...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("%v: %v\n%s", argv, err, out)
	}
}

// The content smoke's web task writes real code into a leaf made from the web template of midgard-react. This test
// applies those writes and commands to a copy of the template beside odin, and holds the result to the template's
// type check, lint and unit tests, and to the screen model when the template has it (screen-model.md, the mark by
// which the realm's boundaries rung applies). The script's own unit test renders the home page, so a write that
// never reaches the page fails here. The first web attempt of the variant no-api-prefix (CS-T19) is held to the same
// checks: its mistake must pass every leaf check, so that only the scenarios see it. It needs midgard-react beside
// odin, Node, and the npm registry or its cache.
func TestTheContentSmokeWebWritesHoldOnTheWebTemplate(t *testing.T) {
	t.Parallel()
	for _, script := range []string{filepath.Join(smokeContentDir, "script.yaml"), smokeContentNoAPIPrefix} {
		t.Run(filepath.Base(script), func(t *testing.T) {
			t.Parallel()
			webWritesHold(t, script)
		})
	}
}

// webWritesHold applies the first web attempt of script to a copy of the web template and runs the template's checks.
func webWritesHold(t *testing.T, script string) {
	t.Helper()
	realm := copyBesideOdin(t, t.TempDir(), "midgard-react")
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed: the web template cannot be checked")
	}
	path, ok := programtest.With(t, "npm") // the real one: it installs the template's packages and runs its checks
	if !ok {
		t.Skip("npm is not installed: the web template cannot be checked")
	}
	leaf := filepath.Join(realm, "templates", "web")
	agent, err := scripted.Load(script)
	if err != nil {
		t.Fatal(err)
	}
	logs := t.TempDir()
	if _, err := agent.Run(context.Background(), gungnir.Task{Node: "version-t002-implement", Attempt: 1, Workdir: leaf,
		Sandbox: hostRunner{leaf, path}, TranscriptDir: logs}); err != nil {
		names, _ := filepath.Glob(filepath.Join(logs, "*.log"))
		for _, name := range names {
			b, _ := os.ReadFile(name)
			t.Logf("%s:\n%s", filepath.Base(name), b)
		}
		t.Fatalf("the script's writes: %v", err)
	}
	for _, name := range []string{"typecheck", "lint", "test"} {
		t.Run(name, func(t *testing.T) { runIn(t, leaf, path, "npm", "run", name) })
	}
	t.Run("boundaries", func(t *testing.T) {
		if _, err := os.Stat(filepath.Join(leaf, "screen-model.md")); errors.Is(err, os.ErrNotExist) {
			t.Skip("the web template beside odin has no screen-model.md: the screen model does not apply to it")
		} else if err != nil {
			t.Fatal(err)
		}
		// The checker finds TypeScript beside itself, as in the work image.
		checker := t.TempDir()
		for _, name := range []string{"check.mjs", "package.json", "package-lock.json"} {
			b, err := os.ReadFile(filepath.Join(realm, "devcontainer", "screen-model", name))
			if err != nil {
				t.Fatalf("the template has the screen model, and its checker cannot be read: %v", err)
			}
			if err := os.WriteFile(filepath.Join(checker, name), b, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		runIn(t, checker, path, "npm", "ci", "--ignore-scripts", "--no-audit", "--no-fund")
		if !t.Failed() {
			runIn(t, leaf, path, "node", filepath.Join(checker, "check.mjs"))
		}
	})
}
