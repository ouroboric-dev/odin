package cli

import (
	"bytes"
	"context"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gleipnir/sandbox"
)

// hostFixture is a test host: a work folder with a fake devcontainer CLI, a fake podman on PATH that records its
// environment, a YGG_HOME naming the work folder, and host files that satisfy every check.
type hostFixture struct {
	work, config, envFile, sock string
	cmd                         *command
	out                         *bytes.Buffer
}

// newHostFixture sets the process environment, so its callers are serial.
func newHostFixture(t *testing.T, rootless string) *hostFixture {
	t.Helper()
	tmp := t.TempDir()
	work := filepath.Join(tmp, "work")
	bin := filepath.Join(tmp, "bin")
	dcBin := filepath.Join(work, "dc", "node_modules", ".bin")
	for _, d := range []string{work, bin, dcBin, filepath.Join(tmp, "home")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, text string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	envFile := filepath.Join(tmp, "podman-env")
	write(filepath.Join(bin, "podman"), "#!/bin/sh\nenv > '"+envFile+"'\necho '"+rootless+"'\n", 0o755)
	write(filepath.Join(dcBin, "devcontainer"), "#!/bin/sh\necho "+sandbox.DevcontainerVersion+"\n", 0o755)
	home := filepath.Join(tmp, "home")
	write(filepath.Join(home, "config.yaml"), "folder: "+work+"\n", 0o644)
	sock := filepath.Join(tmp, "podman.sock")
	write(sock, "", 0o644)
	config := filepath.Join(tmp, "factory.yaml")
	write(config, "sandbox:\n  engine: unix://"+sock+"\n", 0o644)
	t.Setenv("YGG_HOME", home)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	paths := hostPaths{subuid: filepath.Join(tmp, "subuid"), subgid: filepath.Join(tmp, "subgid"), cgroupRoot: filepath.Join(tmp, "cgroup"), cdi: []string{filepath.Join(tmp, "cdi")}}
	u := currentUserName(t)
	write(paths.subuid, u+":100000:65536\n", 0o644)
	write(paths.subgid, u+":100000:65536\n", 0o644)
	setControllers(t, paths, "cpu memory pids")
	out := &bytes.Buffer{}
	return &hostFixture{work: work, config: config, envFile: envFile, sock: sock, out: out,
		cmd: &command{ctx: context.Background(), out: out, err: out, host: paths}}
}

func setControllers(t *testing.T, p hostPaths, controllers string) {
	t.Helper()
	dir := filepath.Join(p.cgroupRoot, "user.slice", "user-"+itoa(os.Getuid())+".slice", "user@"+itoa(os.Getuid())+".service")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cgroup.controllers"), []byte(controllers+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// host runs the host section as doctor does and returns what it printed.
func (h *hostFixture) host(t *testing.T, args ...string) (int, string) {
	t.Helper()
	h.out.Reset()
	code := h.cmd.doctor(append([]string{"--host"}, args...))
	return code, h.out.String()
}

// serial: sets the environment.
func TestDoctorHostRunsOutsideAProject(t *testing.T) {
	h := newHostFixture(t, "true")
	t.Chdir(t.TempDir())
	code, out := h.host(t, "--config", h.config)
	if code != ExitDone {
		t.Errorf("exit %d:\n%s", code, out)
	}
	for _, want := range []string{"OK    host engine: unix://" + h.sock + ", rootless\n", "OK    host devcontainer: ", "OK    host subuid: ", "OK    host cgroups: "} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "project") || strings.Contains(out, "fix:") || strings.Contains(out, "gpu") {
		t.Errorf("unexpected line in:\n%s", out)
	}
}

// serial: sets the environment.
func TestDoctorHostWithoutConfigYamlSaysYggInit(t *testing.T) {
	h := newHostFixture(t, "true")
	if err := os.Remove(filepath.Join(os.Getenv("YGG_HOME"), "config.yaml")); err != nil {
		t.Fatal(err)
	}
	code, out := h.host(t)
	if code != ExitFailed || !strings.Contains(out, "ERROR host engine: ") || !strings.Contains(out, "\nfix: ygg init\n") {
		t.Errorf("exit %d:\n%s", code, out)
	}
	if !strings.Contains(out, "OK    host subuid: ") {
		t.Errorf("the checks that need no work folder did not run:\n%s", out)
	}
}

// serial: sets the environment.
func TestDoctorHostWithoutASocketFileSaysStartIt(t *testing.T) {
	h := newHostFixture(t, "true")
	if err := os.Remove(h.sock); err != nil {
		t.Fatal(err)
	}
	code, out := h.host(t, "--config", h.config)
	want := "fix: systemctl --user start podman.socket\n"
	if code != ExitFailed || !strings.Contains(out, "ERROR host engine: ") || !strings.Contains(out, want) {
		t.Errorf("exit %d:\n%s", code, out)
	}
	if _, err := os.Stat(h.envFile); err == nil {
		t.Error("podman ran with no socket file")
	}
}

// serial: sets the environment.
func TestDoctorHostRefusesARootfulEngine(t *testing.T) {
	h := newHostFixture(t, "false")
	code, out := h.host(t, "--config", h.config)
	if code != ExitFailed || !strings.Contains(out, "ERROR host engine: ") || !strings.Contains(out, "fix: name a rootless socket in sandbox.engine (ygg init)\n") {
		t.Errorf("exit %d:\n%s", code, out)
	}
}

// serial: sets the environment.
func TestDoctorHostFindsAWrongDevcontainer(t *testing.T) {
	h := newHostFixture(t, "true")
	cli := filepath.Join(h.work, "dc", "node_modules", ".bin", "devcontainer")
	if err := os.WriteFile(cli, []byte("#!/bin/sh\necho 0.1.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	code, out := h.host(t, "--config", h.config)
	if code != ExitFailed || !strings.Contains(out, "ERROR host devcontainer: ") || !strings.Contains(out, "fix: ygg init\n") {
		t.Errorf("exit %d:\n%s", code, out)
	}
	if err := os.Remove(cli); err != nil {
		t.Fatal(err)
	}
	code, out = h.host(t, "--config", h.config)
	if code != ExitFailed || !strings.Contains(out, "ERROR host devcontainer: ") || !strings.Contains(out, "fix: ygg init\n") {
		t.Errorf("missing CLI: exit %d:\n%s", code, out)
	}
}

// serial: sets the environment.
func TestDoctorHostFindsMissingSubuidAndCgroups(t *testing.T) {
	h := newHostFixture(t, "true")
	if err := os.WriteFile(h.cmd.host.subgid, []byte("nobody-else:1:1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	setControllers(t, h.cmd.host, "cpu pids")
	code, out := h.host(t, "--config", h.config)
	for _, want := range []string{"ERROR host subuid: ", "fix: sudo usermod --add-subuids 100000-165535 --add-subgids 100000-165535 ", "ERROR host cgroups: ",
		"fix: add a systemd drop-in /etc/systemd/system/user@.service.d/delegate.conf with [Service] Delegate=memory pids, then log in again\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if code != ExitFailed {
		t.Errorf("exit %d", code)
	}
}

// serial: sets the environment.
func TestDoctorHostChecksTheGPUSpecOnlyWithAModelList(t *testing.T) {
	h := newHostFixture(t, "true")
	if _, out := h.host(t, "--config", h.config); strings.Contains(out, "gpu spec") {
		t.Fatalf("with no model list the GPU's spec is looked at:\n%s", out)
	}
	put(t, filepath.Join(os.Getenv("YGG_HOME"), "models.yaml"), "models: {}\n")
	code, out := h.host(t, "--config", h.config)
	if code != ExitFailed || !strings.Contains(out, "ERROR host gpu spec: ") || !strings.Contains(out, "fix: ygg models setup\n") {
		t.Fatalf("no spec: exit %d:\n%s", code, out)
	}
	if err := os.MkdirAll(h.cmd.host.cdi[0], 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.cmd.host.cdi[0], "nvidia.yaml"), []byte("cdiVersion: 0.5.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out = h.host(t, "--config", h.config)
	if code != ExitDone || !strings.Contains(out, "OK    host gpu spec: ") {
		t.Errorf("with a spec: exit %d:\n%s", code, out)
	}
}

// A server of models is the operator's, and doctor asks it for its list as an endpoint: it has no section for one.
//
// serial: sets the environment.
func TestDoctorHasNoSectionForAModelServer(t *testing.T) {
	h := newGPUFixture(t)
	list, err := os.ReadFile("testdata/models/models.yaml")
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(os.Getenv("YGG_HOME"), "models.yaml"), strings.Replace(string(list), "host_port: 8088", "host_port: 1", 1))
	t.Chdir(t.TempDir())
	h.cmd.doctor([]string{"--config", h.config})
	if out := h.out.String(); strings.Contains(out, " models: ") || !strings.Contains(out, " gpu") {
		t.Errorf("a plain doctor says:\n%s", out)
	}
	h.out.Reset()
	if code := h.cmd.doctor([]string{"--models", "--config", h.config}); code != ExitRefused || !strings.Contains(h.out.String(), "flag provided but not defined: -models") {
		t.Errorf("exit %d:\n%s", code, h.out.String())
	}
}

// serial: sets the environment.
func TestDoctorSkipsAndRefusesAProjectOutsideAny(t *testing.T) {
	h := newHostFixture(t, "true")
	dir := t.TempDir()
	t.Chdir(dir)
	h.out.Reset()
	code := h.cmd.doctor(nil)
	out := h.out.String()
	want := "SKIP  project: skipped: " + dir + " is in no project (no umbrella.yaml above it)\n"
	if !strings.Contains(out, want) || !strings.Contains(out, "host engine") || strings.Contains(out, "ERROR project") {
		t.Errorf("exit %d:\n%s", code, out)
	}
	h.out.Reset()
	code = h.cmd.doctor([]string{"--project", dir})
	if code != ExitRefused || !strings.Contains(h.out.String(), "ERROR project: cannot run: ") {
		t.Errorf("--project: exit %d:\n%s", code, h.out.String())
	}
}

// serial: sets the environment.
func TestDoctorEngineEnvironment(t *testing.T) {
	h := newHostFixture(t, "true")
	t.Setenv("CONTAINER_HOST", "unix:///run/podman/podman.sock")
	t.Setenv("DOCKER_HOST", "unix:///run/docker.sock")
	docker := t.TempDir()
	if err := os.WriteFile(filepath.Join(docker, "config.json"), []byte(`{"credHelpers":{"example.invalid":"desktop"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCKER_CONFIG", docker)
	code, out := h.host(t, "--config", h.config)
	if code != ExitDone {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	data, err := os.ReadFile(h.envFile)
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	for _, l := range strings.Split(string(data), "\n") {
		k, v, _ := strings.Cut(l, "=")
		env[k] = v
	}
	if env["CONTAINER_HOST"] != "unix://"+h.sock {
		t.Errorf("CONTAINER_HOST = %q", env["CONTAINER_HOST"])
	}
	if _, ok := env["DOCKER_HOST"]; ok {
		t.Error("the engine saw DOCKER_HOST")
	}
	for _, k := range []string{"DOCKER_CONFIG", "REGISTRY_AUTH_FILE"} {
		p := env[k]
		if k == "DOCKER_CONFIG" {
			p = filepath.Join(p, "config.json")
		}
		if !strings.HasPrefix(p, h.work) {
			t.Errorf("%s = %q, not under the work folder", k, env[k])
		} else if b, err := os.ReadFile(p); err != nil || strings.Contains(string(b), "credHelpers") {
			t.Errorf("%s: %q, %v is not an empty file", k, b, err)
		}
	}
	if !strings.HasPrefix(env["PATH"], filepath.Join(h.work, "dc", "node_modules", ".bin")+string(os.PathListSeparator)) {
		t.Errorf("PATH = %q", env["PATH"])
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

func currentUserName(t *testing.T) string {
	t.Helper()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	return u.Username
}
