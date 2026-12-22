package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// gpuSetupFixture is the gpu command fixture with a fake nvidia-ctk that writes a fresh spec, and a fake sudo that
// logs its arguments and runs them.
type gpuSetupFixture struct {
	*gpuCmdFixture
	sudo, sudoLog string
}

func newGPUSetupFixture(t *testing.T) *gpuSetupFixture {
	t.Helper()
	g := &gpuSetupFixture{gpuCmdFixture: newGPUCmdFixture(t)}
	dir := filepath.Dir(g.ctk)
	ctk := "#!/bin/sh\ncase \"$1\" in\n  --version) echo 'NVIDIA Container Toolkit CLI version 1.20.1' ;;\n" +
		"  cdi) f=\"${3#--output=}\"; mkdir -p \"$(dirname \"$f\")\"\n" +
		"    printf 'cdiVersion: 0.5.0\\nkind: nvidia.com/gpu\\ncontainerEdits:\\n  mounts:\\n    - hostPath: \"" + g.hostFile + "\"\\n      containerPath: /x\\n' > \"$f\" ;;\nesac\n"
	g.sudoLog = filepath.Join(dir, "sudo.log")
	g.sudo = filepath.Join(dir, "sudo")
	g.write(t, g.ctk, ctk)
	g.write(t, g.sudo, "#!/bin/sh\necho \"$*\" >> '"+g.sudoLog+"'\nexec \"$@\"\n")
	t.Setenv("YGG_SUDO", g.sudo)
	return g
}

func (g *gpuSetupFixture) write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
}

// afterSetup runs ygg doctor --gpu on the same host files, which doctor takes from the fixture and not from the
// environment.
func (g *gpuSetupFixture) afterSetup(t *testing.T) {
	t.Helper()
	g.cmd.host.cdi = strings.Split(os.Getenv("YGG_CDI_DIRS"), ":")
	if err := os.WriteFile(g.config, []byte("sandbox:\n  engine: unix://"+g.sock+"\nmodels:\n  presets: x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out := g.gpu(); code != 0 {
		t.Errorf("doctor --gpu exit %d:\n%s", code, out)
	}
}

func (g *gpuSetupFixture) sudoCalls() string {
	b, _ := os.ReadFile(g.sudoLog)
	return string(b)
}

// serial: sets the environment.
func TestGPUSetupWritesTheSpec(t *testing.T) {
	g := newGPUSetupFixture(t)
	if err := os.Remove(g.spec); err != nil {
		t.Fatal(err)
	}
	last := filepath.Join(t.TempDir(), "last")
	t.Setenv("YGG_CDI_DIRS", g.cdi+":"+last)
	file := filepath.Join(last, "nvidia.yaml")
	gen := g.ctk + " cdi generate --output=" + file
	code, out, errs := g.run("setup")
	want := "ygg gpu: the CDI spec is missing (spec); running as root:\n  " + g.sudo + " " + gen + "\ngpu: NVIDIA RTX 4090 24564 MiB\n"
	if code != 0 || out != want || errs != "" {
		t.Errorf("exit %d out %q err %q, want %q", code, out, errs, want)
	}
	if got := g.sudoCalls(); got != gen+"\n" {
		t.Errorf("sudo calls %q, want %q", got, gen+"\n")
	}
	g.afterSetup(t)
}

// serial: sets the environment.
func TestGPUSetupWritesTheStaleSpec(t *testing.T) {
	g := newGPUSetupFixture(t)
	stale := "cdiVersion: 0.5.0\nkind: nvidia.com/gpu\ncontainerEdits:\n  mounts:\n    - hostPath: /nonexistent/libcuda.so\n      containerPath: /x\n"
	if err := os.WriteFile(g.spec, []byte(stale), 0o644); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "last")
	t.Setenv("YGG_CDI_DIRS", g.cdi+":"+other)
	gen := g.ctk + " cdi generate --output=" + g.spec
	code, out, errs := g.run("setup")
	want := "ygg gpu: the CDI spec is missing (stale spec); running as root:\n  " + g.sudo + " " + gen + "\ngpu: NVIDIA RTX 4090 24564 MiB\n"
	if code != 0 || out != want || errs != "" {
		t.Errorf("exit %d out %q err %q, want %q", code, out, errs, want)
	}
	if got := g.sudoCalls(); got != gen+"\n" {
		t.Errorf("sudo calls %q, want %q", got, gen+"\n")
	}
	if _, err := os.Stat(filepath.Join(other, "nvidia.yaml")); err == nil {
		t.Error("a spec was written to the last folder")
	}
	g.afterSetup(t)
}

// serial: sets the environment.
func TestGPUSetupWhenSudoFails(t *testing.T) {
	for _, name := range []string{"exit 1", "no program"} {
		t.Run(name, func(t *testing.T) {
			g := newGPUSetupFixture(t)
			if err := os.Remove(g.spec); err != nil {
				t.Fatal(err)
			}
			if name == "exit 1" {
				g.write(t, g.sudo, "#!/bin/sh\nexit 1\n")
			} else {
				t.Setenv("YGG_SUDO", filepath.Join(filepath.Dir(g.sudo), "no-such-sudo"))
			}
			gen := g.ctk + " cdi generate --output=" + g.spec
			code, out, errs := g.run("setup")
			want := "ygg gpu: could not generate the spec; run this as root, then run ygg gpu check:\n  " + gen + "\n"
			if code != 1 || errs != want || strings.Contains(out, "gpu: NVIDIA") {
				t.Errorf("exit %d out %q err %q, want err %q", code, out, errs, want)
			}
			if _, err := os.Stat(g.spec); err == nil {
				t.Error("the spec was written")
			}
		})
	}
}

// serial: sets the environment.
func TestGPUSetupRunsNoSudo(t *testing.T) {
	t.Run("spec in place", func(t *testing.T) {
		g := newGPUSetupFixture(t)
		code, out, errs := g.run("setup")
		if code != 0 || out != "gpu: NVIDIA RTX 4090 24564 MiB\n" || errs != "" {
			t.Errorf("exit %d out %q err %q", code, out, errs)
		}
		if got := g.sudoCalls(); got != "" {
			t.Errorf("sudo calls %q", got)
		}
	})
	t.Run("engine down", func(t *testing.T) {
		g := newGPUSetupFixture(t)
		if err := os.Remove(g.spec); err != nil {
			t.Fatal(err)
		}
		g.write(t, g.podman, "#!/bin/sh\necho down >&2\nexit 1\n")
		code, out, errs := g.run("setup")
		want := "ygg gpu: the engine unix://" + g.sock + " does not answer: exit status 1\n"
		if code != 2 || out != "" || errs != want {
			t.Errorf("exit %d out %q err %q, want err %q", code, out, errs, want)
		}
		if got := g.sudoCalls(); got != "" {
			t.Errorf("sudo calls %q", got)
		}
	})
	t.Run("old toolkit", func(t *testing.T) {
		g := newGPUSetupFixture(t)
		if err := os.Remove(g.spec); err != nil {
			t.Fatal(err)
		}
		g.write(t, g.ctk, "#!/bin/sh\necho 'version 1.20.0'\n")
		code, out, errs := g.run("setup")
		if code != 3 || out != "missing: toolkit\n"+gpuToolkitFix || errs != "" {
			t.Errorf("exit %d out %q err %q", code, out, errs)
		}
		if got := g.sudoCalls(); got != "" {
			t.Errorf("sudo calls %q", got)
		}
	})
}

func TestSpecTarget(t *testing.T) {
	t.Parallel()
	cdi := []string{"/var/run/cdi", "/etc/cdi"}
	if got := specTarget(gpuResult{}, cdi); got != "/etc/cdi/nvidia.yaml" {
		t.Errorf("got %q", got)
	}
	if got := specTarget(gpuResult{Spec: "/var/run/cdi/nvidia.yaml"}, cdi); got != "/var/run/cdi/nvidia.yaml" {
		t.Errorf("got %q", got)
	}
}
