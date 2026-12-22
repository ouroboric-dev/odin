package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// gpuFixture is a host fixture with a config that has models:, a fake nvidia-ctk, a CDI spec and a fake podman that
// logs each call.
type gpuFixture struct {
	*hostFixture
	log, spec, hostFile, ctk, podman string
}

func newGPUFixture(t *testing.T) *gpuFixture {
	t.Helper()
	h := newHostFixture(t, "true")
	tmp := filepath.Dir(h.config)
	g := &gpuFixture{hostFixture: h, log: filepath.Join(tmp, "calls"), hostFile: filepath.Join(tmp, "libcuda.so"),
		ctk: filepath.Join(tmp, "bin", "nvidia-ctk"), podman: filepath.Join(tmp, "bin", "podman")}
	write := func(path, text string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(h.config, "sandbox:\n  engine: unix://"+h.sock+"\nmodels:\n  presets: x\n", 0o644)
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
		want := "ERROR gpu toolkit: missing: toolkit\nfix: install the NVIDIA container toolkit 1.20.1 or later with your package manager (https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/latest/install-guide.html), then run: ygg gpu setup\n"
		if code != ExitStopped || out != want {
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
		code, out := g.gpu()
		if code != ExitStopped || out != "ERROR gpu spec: missing: spec\nfix: ygg gpu setup\n" {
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
		if code != ExitStopped || out != "ERROR gpu spec: missing: stale spec\nfix: ygg gpu setup\n" {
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
		if code != ExitRefused || !strings.Contains(out, "ERROR gpu: the engine unix://"+g.sock+" does not answer: ") {
			t.Errorf("exit %d:\n%s\nfull:\n%s", code, out, g.out.String())
		}
	})
	t.Run("container fails", func(t *testing.T) {
		g := newGPUFixture(t)
		g.setPodman(t, "echo first; echo 'Failed to initialize NVML' >&2; exit 125")
		code, out := g.gpu()
		if code != ExitFailed || !strings.Contains(out, "ERROR gpu: the CUDA container failed: Failed to initialize NVML\nfirst\nfix: after a driver update, run: ygg gpu setup\n") {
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
		if code != ExitFailed || !strings.Contains(g.out.String(), "ERROR gpu spec: missing: spec\nfix: ygg gpu setup\n") {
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

// serial: sets the environment.
func TestDoctorGPUWithoutModelsRuns(t *testing.T) {
	g := newGPUFixture(t)
	if err := os.WriteFile(g.config, []byte("sandbox:\n  engine: unix://"+g.sock+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out := g.gpu()
	if code != ExitDone || out != "OK    gpu: NVIDIA RTX 4090 24564 MiB\n" {
		t.Errorf("exit %d:\n%s\nfull:\n%s", code, out, g.out.String())
	}

	if err := os.WriteFile(g.config, []byte("sandbox: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out = g.gpu()
	if code != ExitRefused || out != "ERROR gpu: cannot run: no sandbox engine is configured\n" {
		t.Errorf("no engine: exit %d:\n%s", code, out)
	}

	missing := filepath.Join(t.TempDir(), "none.yaml")
	g.out.Reset()
	code = g.cmd.doctor([]string{"--gpu", "--config", missing})
	if code != ExitRefused || g.out.String() != "ERROR gpu: cannot run: cannot read "+missing+"\n" {
		t.Errorf("unreadable: exit %d:\n%s", code, g.out.String())
	}

	if err := os.WriteFile(g.config, []byte("sandbox:\n  engine: unix://"+g.sock+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(g.log, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	g.out.Reset()
	g.cmd.doctor([]string{"--config", g.config})
	if !strings.Contains(g.out.String(), "SKIP  gpu: skipped: no models are configured\n") {
		t.Errorf("no skip line:\n%s", g.out.String())
	}
	if strings.Contains(g.calls(), "run ") {
		t.Errorf("the engine got a run call")
	}

	g.out.Reset()
	code = g.cmd.doctor([]string{"--models", "--config", g.config})
	if code != ExitRefused || !strings.Contains(g.out.String(), "ERROR models: cannot run: no models are configured\n") {
		t.Errorf("models: exit %d:\n%s", code, g.out.String())
	}
}

// serial: sets the environment.
func TestDoctorPlainGPUWithoutModels(t *testing.T) {
	setup := func(t *testing.T, device string) *gpuFixture {
		g := newGPUFixture(t)
		if err := os.WriteFile(g.config, []byte("sandbox:\n  engine: unix://"+g.sock+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		script := "#!/bin/sh\necho \"$*\" >> '" + g.log + "'\ncase \"$1\" in\n  run) echo 'NVIDIA RTX 4090, 24564 MiB' ;;\n  *) echo true ;;\nesac\n" // info answers rootless
		if err := os.WriteFile(g.podman, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Chdir(t.TempDir())
		g.cmd.host.gpuDevices = []string{device}
		return g
	}
	gpuLines := func(out string) string {
		var keep []string
		for _, l := range strings.Split(out, "\n") {
			if strings.Contains(l, " gpu") || strings.HasPrefix(l, "fix: ygg gpu") {
				keep = append(keep, l)
			}
		}
		return strings.Join(keep, "\n")
	}
	run := func(g *gpuFixture) (int, string) {
		g.out.Reset()
		code := g.cmd.doctor([]string{"--config", g.config})
		return code, gpuLines(g.out.String())
	}
	const skip = "SKIP  gpu: skipped: no models are configured"
	t.Run("no device", func(t *testing.T) {
		g := setup(t, filepath.Join(t.TempDir(), "none"))
		code, out := run(g)
		if code != ExitDone || out != skip {
			t.Errorf("exit %d:\n%s\nfull:\n%s", code, out, g.out.String())
		}
		if strings.Contains(g.calls(), "run ") {
			t.Errorf("the engine got a run call:\n%s", g.calls())
		}
	})
	t.Run("no toolkit", func(t *testing.T) {
		g := setup(t, "/dev/null")
		g.cmd.host.nvidiaCtk = filepath.Join(t.TempDir(), "none")
		code, out := run(g)
		if code != ExitDone || out != skip {
			t.Errorf("exit %d:\n%s\nfull:\n%s", code, out, g.out.String())
		}
		if strings.Contains(g.calls(), "run ") {
			t.Errorf("the engine got a run call:\n%s", g.calls())
		}
	})
	t.Run("ready", func(t *testing.T) {
		g := setup(t, "/dev/null")
		code, out := run(g)
		if code != ExitDone || out != "OK    gpu: NVIDIA RTX 4090 24564 MiB" {
			t.Errorf("exit %d:\n%s\nfull:\n%s", code, out, g.out.String())
		}
	})
	t.Run("missing spec exits 1", func(t *testing.T) {
		g := setup(t, "/dev/null")
		if err := os.Remove(g.spec); err != nil {
			t.Fatal(err)
		}
		code, out := run(g)
		if code != ExitFailed || out != "ERROR gpu spec: missing: spec\nfix: ygg gpu setup" {
			t.Errorf("exit %d:\n%s\nfull:\n%s", code, out, g.out.String())
		}
	})
}
