package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/run"
)

// refusedConfig is body, a factory.yaml, with a credential whose command would leave a marker, written into a folder
// that holds .git. It returns the config, the line that refuses it and the marker.
func refusedConfig(t *testing.T, body string) (config, line, marker string) {
	t.Helper()
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	marker = filepath.Join(t.TempDir(), "ran")
	command := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(command, []byte("#!/bin/sh\necho ran > "+marker+"\necho made-up\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	config = filepath.Join(repo, "factory.yaml")
	body = "credentials:\n  claude:\n    command: [" + command + "]\n" + body
	if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return config, config + ": a credential's command may only be named in a config outside every repository", marker
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// wantRefusal asserts the refusal's code and line, and that the credential's command has not run.
func wantRefusal(t *testing.T, code int, output, line, marker string) {
	t.Helper()
	if code != ExitRefused || !strings.Contains(output, line) {
		t.Errorf("exit %d, %q; want %d and %q", code, output, ExitRefused, line)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the credential's command ran")
	}
}

func TestACredentialCommandInsideARepositoryIsRefused(t *testing.T) {
	t.Parallel()

	t.Run("run", func(t *testing.T) {
		t.Parallel()
		dir, plain := project(t, "script.yaml", "")
		config, line, marker := refusedConfig(t, read(t, plain))
		// --set reads the config before the run does: that reading refuses it too.
		for _, extra := range [][]string{nil, {"--set", "a=b"}} {
			code, out, errOut := ygg(t, append([]string{"run", "--project", dir, "--config", config, "--graph", toyRealm(t)}, extra...)...)
			wantRefusal(t, code, out+errOut, line, marker)
		}
		if _, err := os.Stat(filepath.Join(dir, ".factory", "runs")); err == nil {
			t.Error("a refused run made a run folder")
		}
	})

	t.Run("doctor", func(t *testing.T) {
		t.Parallel()
		dir, plain := project(t, "script.yaml", "")
		config, line, marker := refusedConfig(t, read(t, plain))
		code, out, errOut := ygg(t, "doctor", "--project", dir, "--config", config)
		wantRefusal(t, code, out+errOut, line, marker)
	})

	t.Run("backlog list", func(t *testing.T) {
		t.Parallel()
		project, plain, adir := backlogSetup(t, map[string]string{"describe": describeGithub})
		config, line, marker := refusedConfig(t, read(t, plain))
		code, out, errOut := ygg(t, "backlog", "list", "--project", project, "--config", config)
		wantRefusal(t, code, out+errOut, line, marker)
		if got := requests(t, adir); len(got) != 0 {
			t.Errorf("the tracker was asked: %v", got)
		}
	})

	t.Run("graph", func(t *testing.T) {
		t.Parallel()
		_, plain := project(t, "script.yaml", "")
		config, line, marker := refusedConfig(t, read(t, plain))
		// The project has no runs and the config no graphs, so a graph that took the config would refuse, not serve.
		code, out, errOut := ygg(t, "graph", "--project", t.TempDir(), "--config", config)
		wantRefusal(t, code, out+errOut, line, marker)
	})

	// The config lies outside every repository, and the path to it goes through a link inside one.
	t.Run("through a link in a repository", func(t *testing.T) {
		t.Parallel()
		_, plain := project(t, "script.yaml", "")
		inRepo, _, marker := refusedConfig(t, read(t, plain))
		out := filepath.Join(t.TempDir(), "factory.yaml")
		if err := os.Rename(inRepo, out); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(out, inRepo); err != nil {
			t.Fatal(err)
		}
		code, stdout, errOut := ygg(t, "graph", "--project", t.TempDir(), "--config", inRepo)
		wantRefusal(t, code, stdout+errOut, inRepo+": a credential's command may only be named in a config outside every repository", marker)
	})

	t.Run("a run's own config", func(t *testing.T) {
		t.Parallel()
		_, plain := project(t, "script.yaml", "")
		config, line, marker := refusedConfig(t, read(t, plain))
		c := &command{ctx: context.Background()}
		if got := capsLine(&run.State{ConfigPath: config}); got != "" {
			t.Errorf("capsLine of a refused config = %q", got)
		}
		_, err := c.enginePaths(config, nil)
		if err == nil || err.Error() != line {
			t.Errorf("enginePaths = %v, want %q", err, line)
		}
		if _, err := os.Stat(marker); err == nil {
			t.Error("the credential's command ran")
		}
	})
}

// A doctor of the host alone reads the config without loading it, and refuses it all the same: the config it is
// given, and the work folder's.
// serial: it sets the process environment
func TestDoctorOfTheHostRefusesACredentialCommandInsideARepository(t *testing.T) {
	config, line, marker := refusedConfig(t, "roles:\n  planner: { agent: scripted, model: none, options: { script: s.yaml } }\n"+
		"budget:\n  per_run: { tokens: 1, turns: 1 }\n  per_day: { tokens: 1, turns: 1 }\n")
	t.Setenv("HOME", t.TempDir())
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("folder: "+filepath.Dir(config)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YGG_HOME", home)
	for _, args := range [][]string{{"doctor", "--host"}, {"doctor", "--gpu", "--config", config}, {"doctor", "--models"}} {
		code, out, errOut := ygg(t, args...)
		wantRefusal(t, code, out+errOut, line, marker)
	}
}
