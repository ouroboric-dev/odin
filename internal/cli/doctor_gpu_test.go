package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// gpuFixture is a host fixture with a model list at its default place, a fake nvidia-ctk, a CDI spec and a fake podman that
// logs each call.
type gpuFixture struct {
	*hostFixture
	log, spec, hostFile, ctk, podman string
	t                                *testing.T
}

func newGPUFixture(t *testing.T) *gpuFixture {
	t.Helper()
	h := newHostFixture(t, "true")
	tmp := filepath.Dir(h.config)
	g := &gpuFixture{t: t, hostFixture: h, log: filepath.Join(tmp, "calls"), hostFile: filepath.Join(tmp, "libcuda.so"),
		ctk: filepath.Join(tmp, "bin", "nvidia-ctk"), podman: filepath.Join(tmp, "bin", "podman")}
	write := func(path, text string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(os.Getenv("YGG_HOME"), "models.yaml"), "models: {}\n", 0o644) // that it is there is what counts
	write(g.hostFile, "x", 0o644)
	cdi := h.cmd.host.cdi[0]
	if err := os.MkdirAll(cdi, 0o755); err != nil {
		t.Fatal(err)
	}
	g.spec = filepath.Join(cdi, "nvidia.yaml")
	write(g.spec, "cdiVersion: 0.5.0\nkind: nvidia.com/gpu\ncontainerEdits:\n  mounts:\n    - hostPath: \""+g.hostFile+"\"\n      containerPath: /x\n", 0o644)
	h.cmd.host.nvidiaCtk = g.ctk
	write(g.ctk, "#!/bin/sh\necho 'NVIDIA Container Toolkit CLI version 1.20.1'\n", 0o755)
	g.setPodman(t, "echo 'NVIDIA RTX 4090, 24564 MiB'")
	return g
}

func (g *gpuFixture) setPodman(t *testing.T, runBody string) {
	t.Helper()
	script := "#!/bin/sh\necho \"$*\" >> '" + g.log + "'\ncase \"$1\" in\n  run) " + runBody + " ;;\n  *) echo ok ;;\nesac\n"
	if err := os.WriteFile(g.podman, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func (g *gpuFixture) calls() string {
	b, _ := os.ReadFile(g.log)
	return string(b)
}

func (g *gpuFixture) gpu(args ...string) (int, string) {
	g.out.Reset()
	code := g.cmd.doctor(append([]string{"--gpu", "--config", g.config}, args...))
	if strings.Contains(g.out.String(), "ygg gpu") || strings.Contains(g.out.String(), "--fix") {
		g.t.Errorf("the output names ygg gpu or --fix:\n%s", g.out.String())
	}
	return code, g.out.String()
}

// serial: sets the environment.
func TestDoctorGPUStopsAtTheFirstProblem(t *testing.T) {
	t.Run("old toolkit", func(t *testing.T) {
		g := newGPUFixture(t)
		if err := os.WriteFile(g.ctk, []byte("#!/bin/sh\necho 'version 1.19.0'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		code, out := g.gpu()
		want := "ERROR gpu toolkit: missing: toolkit\nfix: install the NVIDIA container toolkit 1.20.1 or later with your package manager (https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/latest/install-guide.html), then run: ygg models setup\n"
		if code != ExitFailed || out != want {
			t.Errorf("exit %d:\n%s\nfull:\n%s", code, out, g.out.String())
		}
		if strings.Contains(g.calls(), "run ") {
			t.Errorf("the engine got a run call:\n%s", g.calls())
		}
	})
	t.Run("missing toolkit binary", func(t *testing.T) {
		g := newGPUFixture(t)
		g.cmd.host.nvidiaCtk = filepath.Join(t.TempDir(), "none")
		_, out := g.gpu()
		if !strings.Contains(out, "ERROR gpu toolkit: missing: toolkit\n") {
			t.Errorf("%s", out)
		}
	})
	t.Run("no spec", func(t *testing.T) {
		g := newGPUFixture(t)
		if err := os.WriteFile(g.spec, nil, 0o644); err != nil { // empty is none
			t.Fatal(err)
		}
		sudoLog := filepath.Join(t.TempDir(), "sudo.log")
		g.cmd.host.sudo = filepath.Join(t.TempDir(), "sudo")
		if err := os.WriteFile(g.cmd.host.sudo, []byte("#!/bin/sh\necho \"$*\" >> '"+sudoLog+"'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		code, out := g.gpu()
		if b, _ := os.ReadFile(sudoLog); len(b) != 0 {
			t.Errorf("sudo was called:\n%s", b)
		}
		if code != ExitFailed || out != "ERROR gpu spec: missing: spec\nfix: ygg models setup\n" {
			t.Errorf("exit %d:\n%s\nfull:\n%s", code, out, g.out.String())
		}
		if strings.Contains(g.calls(), "run ") {
			t.Errorf("the engine got a run call:\n%s", g.calls())
		}
	})
	t.Run("stale spec", func(t *testing.T) {
		g := newGPUFixture(t)
		if err := os.Remove(g.hostFile); err != nil {
			t.Fatal(err)
		}
		code, out := g.gpu()
		if code != ExitFailed || out != "ERROR gpu spec: missing: stale spec\nfix: ygg models setup\n" {
			t.Errorf("exit %d:\n%s\nfull:\n%s", code, out, g.out.String())
		}
		if strings.Contains(g.calls(), "run ") {
			t.Errorf("the engine got a run call:\n%s", g.calls())
		}
	})
	t.Run("engine does not answer", func(t *testing.T) {
		g := newGPUFixture(t)
		if err := os.WriteFile(g.podman, []byte("#!/bin/sh\necho boom >&2\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		code, out := g.gpu()
		if code != ExitFailed || !strings.Contains(out, "ERROR gpu: the engine unix://"+g.sock+" does not answer: ") {
			t.Errorf("exit %d:\n%s\nfull:\n%s", code, out, g.out.String())
		}
	})
	t.Run("container fails", func(t *testing.T) {
		g := newGPUFixture(t)
		g.setPodman(t, "echo first; echo 'Failed to initialize NVML' >&2; exit 125")
		code, out := g.gpu()
		if code != ExitFailed || !strings.Contains(out, "ERROR gpu: the CUDA container failed: Failed to initialize NVML\n  first\nfix: after a driver update, run: ygg models setup\n") {
			t.Errorf("exit %d:\n%s\nfull:\n%s", code, out, g.out.String())
		}
	})
	t.Run("with --host a missing spec exits 1", func(t *testing.T) {
		g := newGPUFixture(t)
		if err := os.WriteFile(g.spec, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		g.out.Reset()
		code := g.cmd.doctor([]string{"--gpu", "--host", "--config", g.config})
		if code != ExitFailed || !strings.Contains(g.out.String(), "ERROR gpu spec: missing: spec\nfix: ygg models setup\n") {
			t.Errorf("exit %d:\n%s", code, g.out.String())
		}
	})
	t.Run("with --host an engine that does not answer exits 1", func(t *testing.T) {
		g := newGPUFixture(t)
		if err := os.WriteFile(g.podman, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		g.out.Reset()
		code := g.cmd.doctor([]string{"--gpu", "--host", "--config", g.config})
		if code != ExitFailed || !strings.Contains(g.out.String(), "ERROR gpu: the engine ") {
			t.Errorf("exit %d:\n%s", code, g.out.String())
		}
	})
	t.Run("ready", func(t *testing.T) {
		g := newGPUFixture(t)
		code, out := g.gpu()
		if code != ExitDone || out != "OK    gpu: NVIDIA RTX 4090 24564 MiB\n" {
			t.Errorf("exit %d:\n%s\nfull:\n%s", code, out, g.out.String())
		}
		want := "run --rm --device nvidia.com/gpu=all docker.io/nvidia/cuda@sha256:59436e8ac61921052d8f420be8b8cb8b117f1d7cc643397a289e37aaa0b83ea1 nvidia-smi --query-gpu=name,memory.total --format=csv,noheader"
		if !strings.Contains(g.calls(), want+"\n") {
			t.Errorf("run call missing:\n%s", g.calls())
		}
	})
}

// A model of this machine is an endpoint, which no block of the config calls the GPU for: who asks for the check gets it,
// and is sent to no command that needs the list of ygg models.
//
// serial: sets the environment.
func TestDoctorGPUWithoutModels(t *testing.T) {
	without := func(t *testing.T) *gpuFixture {
		t.Helper()
		g := newGPUFixture(t)
		if err := os.Remove(filepath.Join(os.Getenv("YGG_HOME"), "models.yaml")); err != nil {
			t.Fatal(err)
		}
		return g
	}
	t.Run("ready", func(t *testing.T) {
		g := without(t)
		if code, out := g.gpu(); code != ExitDone || out != "OK    gpu: NVIDIA RTX 4090 24564 MiB\n" {
			t.Errorf("exit %d:\n%s", code, out)
		}
	})
	for name, c := range map[string]struct {
		change func(*testing.T, *gpuFixture)
		want   string
	}{
		"no spec": {func(t *testing.T, g *gpuFixture) { put(t, g.spec, "") },
			"ERROR gpu spec: missing: spec\nfix: sudo CTK cdi generate --output=/etc/cdi/nvidia.yaml\n"},
		"stale spec": {func(t *testing.T, g *gpuFixture) { put(t, g.spec, "a: [ { hostPath: /nonexistent/x } ]\n") },
			"ERROR gpu spec: missing: stale spec\nfix: sudo CTK cdi generate --output=SPEC\n"},
		"no toolkit": {func(t *testing.T, g *gpuFixture) { g.cmd.host.nvidiaCtk = filepath.Join(t.TempDir(), "none") }, "then run: ygg doctor --gpu\n"},
		"the container": {func(t *testing.T, g *gpuFixture) { g.setPodman(t, "echo no; exit 125") },
			"fix: after a driver update, run: sudo CTK cdi generate --output=SPEC\n"},
	} {
		t.Run(name, func(t *testing.T) {
			g := without(t)
			c.change(t, g)
			code, out := g.gpu()
			want := strings.NewReplacer("CTK", g.ctk, "SPEC", g.spec).Replace(c.want)
			if code != ExitFailed || !strings.Contains(out, want) || strings.Contains(out, "ygg models") {
				t.Errorf("exit %d:\n%s\nwant in it:\n%s", code, out, want)
			}
		})
	}
	t.Run("no engine", func(t *testing.T) {
		g := without(t)
		g.out.Reset()
		code := g.cmd.doctor([]string{"--gpu", "--config", filepath.Join(t.TempDir(), "none.yaml")})
		if code != ExitRefused || g.out.String() != "ERROR gpu: cannot run: no config names an engine\n" {
			t.Errorf("no config: exit %d:\n%s", code, g.out.String())
		}
		put(t, g.config, "sandbox: {}\n")
		if code, out := g.gpu(); code != ExitRefused || out != "ERROR gpu: cannot run: no sandbox engine is configured\n" {
			t.Errorf("no engine: exit %d:\n%s", code, out)
		}
		if g.calls() != "" {
			t.Errorf("the engine was called:\n%s", g.calls())
		}
	})
}

// serial: sets the environment.
func TestDoctorPlainGPUWithoutModelsSkips(t *testing.T) {
	g := newGPUFixture(t)
	ctkLog := filepath.Join(t.TempDir(), "ctk.log")
	if err := os.WriteFile(g.ctk, []byte("#!/bin/sh\necho \"$*\" >> '"+ctkLog+"'\necho 'NVIDIA Container Toolkit CLI version 1.20.1'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(os.Getenv("YGG_HOME"), "models.yaml")); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\necho \"$*\" >> '" + g.log + "'\ncase \"$1\" in\n  run) echo 'NVIDIA RTX 4090, 24564 MiB' ;;\n  *) echo true ;;\nesac\n"
	if err := os.WriteFile(g.podman, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	g.out.Reset()
	code := g.cmd.doctor([]string{"--config", g.config})
	var gpuLines []string
	for _, l := range strings.Split(g.out.String(), "\n") {
		if strings.Contains(l, " gpu") {
			gpuLines = append(gpuLines, l)
		}
	}
	if got := strings.Join(gpuLines, "\n"); got != "SKIP  gpu: skipped: ygg models has no list here; ygg doctor --gpu checks the GPU all the same" {
		t.Errorf("gpu lines %q in:\n%s", got, g.out.String())
	}
	if code != ExitDone {
		t.Errorf("exit %d:\n%s", code, g.out.String())
	}
	if strings.Contains(g.calls(), "run ") {
		t.Errorf("the engine got a run call:\n%s", g.calls())
	}
	if b, _ := os.ReadFile(ctkLog); len(b) != 0 {
		t.Errorf("nvidia-ctk was called:\n%s", b)
	}
}
