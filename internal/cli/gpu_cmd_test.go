package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// gpuCmdFixture is a fake podman on PATH that logs its calls, a config folder, a factory.yaml with only a sandbox
// engine, a fake nvidia-ctk and a temporary CDI folder.
type gpuCmdFixture struct {
	*gpuFixture
	cdi string
}

func newGPUCmdFixture(t *testing.T) *gpuCmdFixture {
	t.Helper()
	g := newGPUFixture(t)
	if err := os.WriteFile(g.config, []byte("sandbox:\n  engine: unix://"+g.sock+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cdi := g.cmd.host.cdi[0]
	t.Setenv("YGG_NVIDIA_CTK", g.ctk)
	t.Setenv("YGG_CDI_DIRS", cdi)
	t.Setenv("YGG_FOLDER", "")
	return &gpuCmdFixture{gpuFixture: g, cdi: cdi}
}

func (g *gpuCmdFixture) run(args ...string) (int, string, string) {
	return runYgg(append([]string{"gpu", "--config", g.config}, args...)...)
}

func (g *gpuCmdFixture) check(t *testing.T, name string, code int, out, errs string) {
	t.Helper()
	gotCode, gotOut, gotErr := g.run("check")
	if gotCode != code || gotOut != out || gotErr != errs {
		t.Errorf("%s: exit %d out %q err %q, want %d %q %q", name, gotCode, gotOut, gotErr, code, out, errs)
	}
}

const gpuToolkitFix = "fix: install the NVIDIA container toolkit 1.20.1 or later with your package manager (https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/latest/install-guide.html), then run: ygg gpu setup\n"

// serial: sets the environment.
func TestGPUCheckLinesAndExitCodes(t *testing.T) {
	t.Run("ready", func(t *testing.T) {
		g := newGPUCmdFixture(t)
		before, _ := os.ReadDir(g.cdi)
		g.check(t, "ready", 0, "gpu: NVIDIA RTX 4090 24564 MiB\n", "")
		after, _ := os.ReadDir(g.cdi)
		if len(before) != len(after) {
			t.Errorf("the CDI folder changed: %d -> %d files", len(before), len(after))
		}
	})
	t.Run("old toolkit", func(t *testing.T) {
		g := newGPUCmdFixture(t)
		if err := os.WriteFile(g.ctk, []byte("#!/bin/sh\necho 'version 1.20.0'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		g.check(t, "old toolkit", 3, "missing: toolkit\n"+gpuToolkitFix, "")
		if strings.Contains(g.calls(), "run ") {
			t.Errorf("the engine got a run call:\n%s", g.calls())
		}
	})
	t.Run("no spec", func(t *testing.T) {
		g := newGPUCmdFixture(t)
		if err := os.Remove(g.spec); err != nil {
			t.Fatal(err)
		}
		g.check(t, "no spec", 3, "missing: spec\nfix: ygg gpu setup\n", "")
		if _, err := os.Stat(g.spec); err == nil {
			t.Error("check wrote the spec")
		}
	})
	t.Run("stale spec", func(t *testing.T) {
		g := newGPUCmdFixture(t)
		if err := os.Remove(g.hostFile); err != nil {
			t.Fatal(err)
		}
		g.check(t, "stale spec", 3, "missing: stale spec\nfix: ygg gpu setup\n", "")
	})
	t.Run("engine down", func(t *testing.T) {
		g := newGPUCmdFixture(t)
		script := "#!/bin/sh\necho \"$*\" >> '" + g.log + "'\necho down >&2\nexit 1\n"
		if err := os.WriteFile(g.podman, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		ctkLog := filepath.Join(filepath.Dir(g.log), "ctk-calls")
		if err := os.WriteFile(g.ctk, []byte("#!/bin/sh\necho x >> '"+ctkLog+"'\necho 1.20.1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		code, out, errs := g.run("check")
		want := "ygg gpu: the engine unix://" + g.sock + " does not answer: exit status 1\n"
		if code != 2 || out != "" || errs != want {
			t.Errorf("exit %d out %q err %q, want err %q", code, out, errs, want)
		}
		if strings.Contains(g.calls(), "run ") {
			t.Errorf("a run call:\n%s", g.calls())
		}
		if _, err := os.Stat(ctkLog); err == nil {
			t.Error("nvidia-ctk was called")
		}
	})
	t.Run("container failed", func(t *testing.T) {
		g := newGPUCmdFixture(t)
		g.setPodman(t, "echo first; echo 'Failed to initialize NVML'; exit 1")
		g.check(t, "container", 1, "", "first\nFailed to initialize NVML\nygg gpu: the CUDA container failed: Failed to initialize NVML\nfix: after a driver update, run: ygg gpu setup\n")
	})
	t.Run("flags after the subcommand", func(t *testing.T) {
		g := newGPUCmdFixture(t)
		code, out, _ := runYgg("gpu", "check", "--config", g.config)
		if code != 0 || out != "gpu: NVIDIA RTX 4090 24564 MiB\n" {
			t.Errorf("exit %d out %q", code, out)
		}
	})
	t.Run("toolkit at 1.20.1 passes", func(t *testing.T) {
		g := newGPUCmdFixture(t)
		if code, _, _ := g.run("check"); code != 0 {
			t.Errorf("exit %d", code)
		}
	})
}

// serial: sets the environment.
func TestGPUCheckUsageErrors(t *testing.T) {
	cases := []struct {
		name string
		args func(g *gpuCmdFixture) []string
		env  map[string]string
		want string
	}{
		{"no subcommand", func(g *gpuCmdFixture) []string { return []string{"gpu", "--config", g.config} }, nil, "ygg gpu: no subcommand\n"},
		{"unknown subcommand", func(g *gpuCmdFixture) []string { return []string{"gpu", "nope"} }, nil, "ygg gpu: unknown subcommand \"nope\"\n"},
		{"setup not built", func(g *gpuCmdFixture) []string { return []string{"gpu", "setup"} }, nil, "ygg gpu: unknown subcommand \"setup\"\n"},
		{"unknown flag", func(g *gpuCmdFixture) []string { return []string{"gpu", "check", "--nope"} }, nil, "ygg gpu: flag provided but not defined: -nope\n"},
		{"extra argument", func(g *gpuCmdFixture) []string { return []string{"gpu", "check", "extra", "--config", g.config} }, nil, "ygg gpu: unexpected argument \"extra\"\n"},
		{"unreadable config", func(g *gpuCmdFixture) []string { return []string{"gpu", "check", "--config", g.config + ".none"} }, nil, "ygg gpu: cannot read "},
		{"no engine", func(g *gpuCmdFixture) []string {
			if err := os.WriteFile(g.config, []byte("sandbox: {}\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			return []string{"gpu", "check", "--config", g.config}
		}, nil, "ygg gpu: no sandbox engine is configured in "},
		{"relative cdi", func(g *gpuCmdFixture) []string { return []string{"gpu", "check", "--config", g.config} },
			map[string]string{"YGG_CDI_DIRS": "/abs:rel"}, "ygg gpu: YGG_CDI_DIRS: rel is not an absolute path\n"},
		{"empty cdi entry", func(g *gpuCmdFixture) []string { return []string{"gpu", "check", "--config", g.config} },
			map[string]string{"YGG_CDI_DIRS": "/abs:"}, "ygg gpu: YGG_CDI_DIRS:  is not an absolute path\n"},
		{"no work folder", func(g *gpuCmdFixture) []string { return []string{"gpu", "check"} },
			map[string]string{"YGG_HOME": "/nonexistent-ygg-home"}, "ygg gpu: no work folder: "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := newGPUCmdFixture(t)
			args := tc.args(g)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			code, out, errs := runYgg(args...)
			if code != 2 || out != "" || !strings.HasPrefix(errs, tc.want) {
				t.Errorf("exit %d out %q err %q, want prefix %q", code, out, errs, tc.want)
			}
			if first, _, _ := strings.Cut(errs, "\n"); !strings.HasPrefix(first, "ygg gpu: ") {
				t.Errorf("first line %q", first)
			}
			if g.calls() != "" {
				t.Errorf("the engine was called:\n%s", g.calls())
			}
		})
	}
}

// serial: sets the environment.
func TestGPUHelp(t *testing.T) {
	g := newGPUCmdFixture(t)
	want := "  ygg gpu        [--folder <dir>] [--config <factory.yaml>] check | setup"
	for _, a := range []string{"--help", "-h", "help"} {
		code, out, _ := runYgg("gpu", a)
		if code != 0 || !strings.Contains(out, want+"\n") {
			t.Errorf("ygg gpu %s: exit %d out %q", a, code, out)
		}
	}
	if g.calls() != "" {
		t.Error("the engine was called")
	}
}
