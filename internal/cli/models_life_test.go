package cli

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// lifeFixture is a gpuFixture with a fake engine that keeps its state in files, a model list whose host port is an
// httptest server's, and a factory.yaml in the work folder.
type lifeFixture struct {
	*gpuFixture
	st, weights, state, list string
	srv                      *httptest.Server
	answer                   *string // the body of GET /models; "" is a 503
}

func newLifeFixture(t *testing.T) *lifeFixture {
	t.Helper()
	g := newGPUFixture(t)
	tmp, err := os.MkdirTemp("", "life") // a name of plain characters: the engine paths are printed to a shell
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(tmp) })
	l := &lifeFixture{gpuFixture: g, st: filepath.Join(tmp, "engine"), weights: filepath.Join(tmp, "weights"),
		state: filepath.Join(tmp, "state"), list: filepath.Join(tmp, "models.yaml")}
	for _, d := range []string{l.st, l.weights} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	body := ""
	l.answer = &body
	l.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" || *l.answer == "" {
			http.Error(w, "loading", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, *l.answer)
	}))
	t.Cleanup(l.srv.Close)
	_, port, _ := net.SplitHostPort(l.srv.Listener.Addr().String())
	list := "server:\n  name: ygg-models\n  network: ygg-models\n  port: 8089\n  host_port: " + port + "\n  weights: " + l.weights +
		"\n  state: " + l.state + "\nmodels:\n  qwen:\n    file: model.gguf\n    context: 4096\n    output: 1024\n    price: { input: 0.1, output: 0.4 }\n"
	if err := os.WriteFile(l.list, []byte(list), 0o644); err != nil {
		t.Fatal(err)
	}
	_, cfg := project(t, "script.yaml", "sandbox:\n  engine: unix://"+g.sock+"\n")
	data, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(g.work, "factory.yaml"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	l.setEngine(t)
	return l
}

// setEngine writes the fake podman: files in st are the engine's state (image, net, internal, name, running).
func (l *lifeFixture) setEngine(t *testing.T) {
	t.Helper()
	st := l.st
	script := `#!/bin/sh
S='` + st + `'
echo "$*" >> '` + l.log + `'
[ -f "$S/down" ] && { echo "cannot connect" >&2; exit 125; }
case "$1 $2" in
  "image exists") [ -f "$S/image" ]; exit $? ;;
  "network exists") [ -f "$S/net" ]; exit $? ;;
  "network create") touch "$S/net"; echo true > "$S/internal"; exit 0 ;;
  "network inspect") cat "$S/internal"; exit 0 ;;
  "ps -a") cat "$S/name" 2>/dev/null; exit 0 ;;
  "inspect --format") cat "$S/running"; exit 0 ;;
  "rm -f") rm -f "$S/name" "$S/running"; exit 0 ;;
  "stop -t") echo false > "$S/running"; exit 0 ;;
  "logs --tail") printf 'boom in the log\n\033[31mred\033[0m\tline\a\n'; exit 0 ;;
esac
case "$1" in
  info) echo ok ;;
  pull) ;;
  build) touch "$S/image" ;;
  run)
    case "$2" in
      --rm) echo 'NVIDIA RTX 4090, 24564 MiB' ;;
      -d) if [ -f "$S/cdi" ]; then echo "Error: unresolvable CDI devices nvidia.com/gpu=all" >&2; exit 125; fi
          echo "$*" > "$S/runargs"; echo ygg-models > "$S/name"; echo true > "$S/running"; echo abc123 ;;
    esac ;;
  *) echo ok ;;
esac
`
	if err := os.WriteFile(l.podman, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func (l *lifeFixture) touch(t *testing.T, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(l.st, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (l *lifeFixture) has(name string) bool {
	_, err := os.Stat(filepath.Join(l.st, name))
	return err == nil
}

func (l *lifeFixture) run(args ...string) (int, string) {
	l.out.Reset()
	code := l.cmd.models(append([]string{"--models", l.list, "--folder", l.work}, args...))
	return code, l.out.String()
}

func (l *lifeFixture) runContainer(t *testing.T) {
	t.Helper()
	l.touch(t, "name", "ygg-models\n")
	l.touch(t, "running", "true\n")
}

// serial: sets the environment.
func TestModelsStartStopStatus(t *testing.T) {
	startPoll = 10 * time.Millisecond
	t.Run("start builds, creates the network, writes the preset and runs the container", func(t *testing.T) {
		l := newLifeFixture(t)
		t.Setenv("YGG_MODELS_START_TIMEOUT", "5")
		body := `{"data":[{"id":"qwen","status":{"value":"unloaded"}}]}`
		l.answer = &body
		code, out := l.run("start")
		if code != ExitDone || !strings.Contains(out, "ready on "+l.srv.URL+" (container ygg-models; log: podman logs ygg-models)") {
			t.Fatalf("exit %d:\n%s", code, out)
		}
		calls := l.calls()
		for _, want := range []string{"build ", "network create --internal ygg-models", "image exists "} {
			if !strings.Contains(calls, want) {
				t.Errorf("no %q call:\n%s", want, calls)
			}
		}
		_, port, _ := net.SplitHostPort(l.srv.Listener.Addr().String())
		got, _ := os.ReadFile(filepath.Join(l.st, "runargs"))
		want := "run -d --name ygg-models --network ygg-models --device nvidia.com/gpu=all --cap-drop=ALL --security-opt=no-new-privileges" +
			" -v " + l.weights + ":/models:ro,Z -v " + l.state + ":/etc/ygg-models:ro,Z -p 127.0.0.1:" + port + ":8080 -e YGG_MODELGATE_PORT=8089 "
		if !strings.HasPrefix(string(got), want) {
			t.Errorf("run arguments:\n%s\nwant prefix:\n%s", got, want)
		}
		preset, err := os.ReadFile(filepath.Join(l.state, "preset.ini"))
		if err != nil || !strings.Contains(string(preset), "[qwen]\nmodel = /models/model.gguf") {
			t.Errorf("preset.ini: %v\n%s", err, preset)
		}
		if _, err := os.Stat(filepath.Join(l.state, "preset.ini.tmp")); err == nil {
			t.Error("preset.ini.tmp is left")
		}
	})
	t.Run("flags after the subcommand", func(t *testing.T) {
		l := newLifeFixture(t)
		l.out.Reset()
		code := l.cmd.models([]string{"status", "--models", l.list, "--folder", l.work})
		if code != ExitNotRunning || l.out.String() != "not running\n" {
			t.Errorf("exit %d: %s", code, l.out.String())
		}
	})
	t.Run("an image that exists is not built, a network that exists is kept", func(t *testing.T) {
		l := newLifeFixture(t)
		t.Setenv("YGG_MODELS_START_TIMEOUT", "5")
		l.touch(t, "image", "")
		l.touch(t, "net", "")
		l.touch(t, "internal", "true\n")
		body := `{"data":[]}`
		l.answer = &body
		if code, out := l.run("start"); code != ExitDone {
			t.Fatalf("exit %d:\n%s", code, out)
		}
		if c := l.calls(); strings.Contains(c, "build ") || strings.Contains(c, "network create") {
			t.Errorf("built or created:\n%s", c)
		}
	})
	t.Run("an image check that fails otherwise is an engine error, not a build", func(t *testing.T) {
		l := newLifeFixture(t)
		script, _ := os.ReadFile(l.podman)
		s := strings.Replace(string(script), `"image exists") [ -f "$S/image" ]; exit $? ;;`, `"image exists") exit 125 ;;`, 1)
		os.WriteFile(l.podman, []byte(s), 0o755)
		code, _ := l.run("start")
		if code != ExitRefused || strings.Contains(l.calls(), "build ") || l.has("runargs") {
			t.Errorf("exit %d:\n%s", code, l.calls())
		}
	})
	t.Run("a missing toolkit, spec or stale spec exits 1, names setup, and runs nothing", func(t *testing.T) {
		for name, break_ := range map[string]func(*lifeFixture){
			"toolkit":    func(l *lifeFixture) { l.cmd.host.nvidiaCtk = filepath.Join(t.TempDir(), "none") },
			"spec":       func(l *lifeFixture) { os.WriteFile(l.spec, nil, 0o644) },
			"stale spec": func(l *lifeFixture) { os.Remove(l.hostFile) },
		} {
			l := newLifeFixture(t)
			break_(l)
			var errOut strings.Builder
			l.cmd.err = &errOut
			code, _ := l.run("start")
			if code != ExitFailed || !strings.Contains(errOut.String(), "missing: "+name) || !strings.Contains(errOut.String(), "ygg models setup") {
				t.Errorf("%s: exit %d: %s", name, code, errOut.String())
			}
			if c := l.calls(); strings.Contains(c, "run -d") || strings.Contains(c, "sudo") || l.has("runargs") {
				t.Errorf("%s: ran:\n%s", name, c)
			}
		}
	})
	t.Run("a missing weights folder fails before any engine call", func(t *testing.T) {
		l := newLifeFixture(t)
		os.Remove(l.weights)
		var errOut strings.Builder
		l.cmd.err = &errOut
		code, _ := l.run("start")
		if code != ExitFailed || !strings.Contains(errOut.String(), "the weights folder "+l.weights+" does not exist (weights in "+l.list+"); put the model files there") || l.calls() != "" {
			t.Errorf("exit %d: %s\ncalls:\n%s", code, errOut.String(), l.calls())
		}
	})
	t.Run("an unresolvable CDI device names setup", func(t *testing.T) {
		l := newLifeFixture(t)
		t.Setenv("YGG_MODELS_START_TIMEOUT", "5")
		l.touch(t, "cdi", "")
		var errOut strings.Builder
		l.cmd.err = &errOut
		code, _ := l.run("start")
		if code != ExitFailed || !strings.Contains(errOut.String(), "ygg models setup") {
			t.Errorf("exit %d: %s", code, errOut.String())
		}
	})
	t.Run("a network that is not internal is refused", func(t *testing.T) {
		l := newLifeFixture(t)
		l.touch(t, "net", "")
		l.touch(t, "internal", "false\n")
		var errOut strings.Builder
		l.cmd.err = &errOut
		code, _ := l.run("start")
		if code != ExitFailed || !strings.Contains(errOut.String(), "the network ygg-models exists but is not internal; remove it (podman network rm ygg-models) or name another in "+l.list) {
			t.Errorf("exit %d: %s", code, errOut.String())
		}
		if c := l.calls(); strings.Contains(c, "build ") || l.has("runargs") || strings.Contains(c, "network rm") {
			t.Errorf("ran:\n%s", c)
		}
		if _, err := os.Stat(filepath.Join(l.state, "preset.ini")); err == nil {
			t.Error("the preset was written")
		}
	})
	t.Run("a server that runs is left alone", func(t *testing.T) {
		l := newLifeFixture(t)
		l.runContainer(t)
		code, out := l.run("start")
		if code != ExitDone || !strings.Contains(out, "already running on "+l.srv.URL+" (stop first to apply list changes: ygg models stop)") {
			t.Errorf("exit %d: %s", code, out)
		}
		if c := l.calls(); strings.Contains(c, "run -d") || strings.Contains(c, "rm -f") {
			t.Errorf("touched it:\n%s", c)
		}
	})
	t.Run("a stopped container is removed first", func(t *testing.T) {
		l := newLifeFixture(t)
		t.Setenv("YGG_MODELS_START_TIMEOUT", "5")
		l.touch(t, "name", "ygg-models\n")
		l.touch(t, "running", "false\n")
		body := `{"data":[]}`
		l.answer = &body
		if code, out := l.run("start"); code != ExitDone || !strings.Contains(l.calls(), "rm -f ygg-models") {
			t.Errorf("exit %d: %s\n%s", code, out, l.calls())
		}
	})
	t.Run("a server that does not answer in time prints the end of the log", func(t *testing.T) {
		l := newLifeFixture(t)
		t.Setenv("YGG_MODELS_START_TIMEOUT", "1")
		var errOut strings.Builder
		l.cmd.err = &errOut
		code, _ := l.run("start")
		if code != ExitFailed || !strings.Contains(errOut.String(), "did not answer on "+l.srv.URL+" within 1s") || !strings.Contains(errOut.String(), "boom in the log") ||
			!strings.Contains(l.calls(), "logs --tail 40 ygg-models") {
			t.Errorf("exit %d: %s", code, errOut.String())
		}
	})
	t.Run("a container that exits while starting prints the end of the log", func(t *testing.T) {
		l := newLifeFixture(t)
		t.Setenv("YGG_MODELS_START_TIMEOUT", "5")
		script, _ := os.ReadFile(l.podman)
		s := strings.Replace(string(script), `echo true > "$S/running"; echo abc123`, `echo false > "$S/running"; echo abc123`, 1)
		os.WriteFile(l.podman, []byte(s), 0o755)
		var errOut strings.Builder
		l.cmd.err = &errOut
		code, _ := l.run("start")
		if code != ExitFailed || !strings.Contains(errOut.String(), "ygg models: the container exited while starting; the end of its log:\nboom in the log\nred\tline\n") {
			t.Errorf("exit %d: %s", code, errOut.String())
		}
	})
	t.Run("bad names are refused before any engine call", func(t *testing.T) {
		for _, net := range []string{"host", "bridge", "none", "pasta", "private", "slirp4netns"} {
			l := newLifeFixture(t)
			data, _ := os.ReadFile(l.list)
			os.WriteFile(l.list, []byte(strings.Replace(string(data), "network: ygg-models", "network: "+net, 1)), 0o644)
			if code, _ := l.run("start"); code != ExitRefused || l.calls() != "" {
				t.Errorf("network %s: exit %d, calls %q", net, code, l.calls())
			}
		}
		l := newLifeFixture(t)
		l.out.Reset()
		if code := l.cmd.models([]string{"--models", l.list, "--folder", "relative", "start"}); code != ExitRefused || l.calls() != "" {
			t.Errorf("relative folder: exit %d", code)
		}
	})
	t.Run("status", func(t *testing.T) {
		l := newLifeFixture(t)
		if code, out := l.run("status"); code != ExitNotRunning || out != "not running\n" {
			t.Errorf("absent: exit %d: %s", code, out)
		}
		l.touch(t, "name", "ygg-models\n")
		l.touch(t, "running", "false\n")
		if code, out := l.run("status"); code != ExitNotRunning || out != "not running\n" {
			t.Errorf("stopped: exit %d: %s", code, out)
		}
		l.touch(t, "name", "ygg-models-2\n")
		l.touch(t, "running", "true\n")
		if code, out := l.run("status"); code != ExitNotRunning || out != "not running\n" {
			t.Errorf("another container, whose name begins so: exit %d: %s", code, out)
		}
		l.runContainer(t)
		if code, out := l.run("status"); code != ExitDone || out != "running on "+l.srv.URL+", loaded: unknown (the server does not answer yet)\n" {
			t.Errorf("not answering: exit %d: %s", code, out)
		}
		body := `{"data":[{"id":"qwen","status":{"value":"loaded"}}]}`
		l.answer = &body
		if code, out := l.run("status"); code != ExitDone || out != "running on "+l.srv.URL+", loaded: qwen\n" {
			t.Errorf("loaded: exit %d: %s", code, out)
		}
		body = `{"data":[{"id":"qwen","status":{"value":"unloaded"}}]}`
		if code, out := l.run("status"); code != ExitDone || out != "running on "+l.srv.URL+", loaded: none\n" {
			t.Errorf("none: exit %d: %s", code, out)
		}
		l.touch(t, "down", "")
		var errOut strings.Builder
		l.cmd.err = &errOut
		if code, _ := l.run("status"); code != ExitRefused || !strings.Contains(errOut.String(), "ygg models: the engine does not answer") {
			t.Errorf("engine down: exit %d: %s", code, errOut.String())
		}
	})
	t.Run("stop stops and removes the container and keeps the network and image", func(t *testing.T) {
		l := newLifeFixture(t)
		l.touch(t, "image", "")
		l.touch(t, "net", "")
		l.runContainer(t)
		code, out := l.run("stop")
		if code != ExitDone || out != "stopped ygg-models\n" {
			t.Fatalf("exit %d: %s", code, out)
		}
		c := l.calls()
		if !strings.Contains(c, "stop -t 30 ygg-models") || !strings.Contains(c, "rm -f ygg-models") || strings.Contains(c, "network rm") || strings.Contains(c, "rmi") {
			t.Errorf("calls:\n%s", c)
		}
		if l.has("name") || !l.has("image") || !l.has("net") {
			t.Error("the container is left, or the image or network is gone")
		}
		if code, out := l.run("stop"); code != ExitDone || out != "not running\n" {
			t.Errorf("no container: exit %d: %s", code, out)
		}
	})
}

func TestLoadedModel(t *testing.T) {
	t.Parallel()
	if got := loadedModel([]modelEntry{{ID: "a", Value: "loading"}, {ID: "b", Value: "loaded"}, {ID: "c", Value: "loaded"}}); got != "b" {
		t.Errorf("got %q", got)
	}
	if got := loadedModel(nil); got != "none" {
		t.Errorf("got %q", got)
	}
}
