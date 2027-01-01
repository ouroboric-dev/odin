package cli

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// modelsSectionFixture is a host fixture with a model list at its default place, a fake podman that lists the container
// names it is given, and a model list whose server answers on port.
func modelsSectionFixture(t *testing.T, names, running, port string) *hostFixture {
	t.Helper()
	h := newHostFixture(t, "true")
	tmp := filepath.Dir(h.config)
	script := "#!/bin/sh\ncase \"$1\" in\n  ps) printf '" + names + "' ;;\n  inspect) echo " + running + " ;;\n  *) echo ok ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(tmp, "bin", "podman"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	list, err := os.ReadFile("testdata/models/models.yaml")
	if err != nil {
		t.Fatal(err)
	}
	listFile := filepath.Join(os.Getenv("YGG_HOME"), "models.yaml")
	if err := os.WriteFile(listFile, []byte(strings.Replace(string(list), "host_port: 8088", "host_port: "+port, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *hostFixture) modelsSection(args ...string) (int, string) {
	h.out.Reset()
	code := h.cmd.doctor(append([]string{"--models", "--config", h.config}, args...))
	return code, h.out.String()
}

func modelsServer(t *testing.T, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return serverPort(t, srv)
}

func serverPort(t *testing.T, s *httptest.Server) string {
	t.Helper()
	u, err := url.Parse(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	return u.Port()
}

// serial: sets the environment.
func TestDoctorModelsSection(t *testing.T) {
	t.Run("loaded", func(t *testing.T) {
		port := modelsServer(t, `{"data":[{"id":"mtp-27b","status":{"value":"unloaded"}},{"id":"qwen3.8-27b","status":{"value":"loaded"}}]}`)
		h := modelsSectionFixture(t, "other\\nygg-models\\n", "true", port)
		code, out := h.modelsSection()
		if want := "OK    models: running on http://127.0.0.1:" + port + ", loaded: qwen3.8-27b\n"; code != ExitDone || out != want {
			t.Errorf("exit %d:\n%s", code, out)
		}
	})
	t.Run("no container", func(t *testing.T) {
		h := modelsSectionFixture(t, "other\\n", "true", "1")
		code, out := h.modelsSection()
		if code != ExitFailed || out != "ERROR models: not running\nfix: ygg models start\n" {
			t.Errorf("exit %d:\n%s", code, out)
		}
	})
	t.Run("name is not a prefix match", func(t *testing.T) {
		h := modelsSectionFixture(t, "ygg-models-2\\n", "true", "1")
		_, out := h.modelsSection()
		if !strings.Contains(out, "ERROR models: not running\n") {
			t.Errorf("%s", out)
		}
	})
	t.Run("stopped", func(t *testing.T) {
		h := modelsSectionFixture(t, "ygg-models\\n", "false", "1")
		code, out := h.modelsSection()
		if code != ExitFailed || out != "ERROR models: not running\nfix: ygg models start\n" {
			t.Errorf("exit %d:\n%s", code, out)
		}
	})
	t.Run("nothing loaded names the first model", func(t *testing.T) {
		port := modelsServer(t, `{"data":[{"id":"mtp-27b","status":{"value":"unloaded"}}]}`)
		h := modelsSectionFixture(t, "ygg-models\\n", "true", port)
		code, out := h.modelsSection()
		want := "ERROR models: running on http://127.0.0.1:" + port + ", loaded: none\nfix: ygg models load mtp-27b\n"
		if code != ExitFailed || out != want {
			t.Errorf("exit %d:\n%s", code, out)
		}
	})
	t.Run("server does not answer", func(t *testing.T) {
		h := modelsSectionFixture(t, "ygg-models\\n", "true", "1")
		code, out := h.modelsSection()
		want := "ERROR models: running on http://127.0.0.1:1, but the server does not answer yet\nfix: wait for it to load, then run ygg doctor --models (its log: podman logs ygg-models)\n"
		if code != ExitFailed || out != want {
			t.Errorf("exit %d:\n%s", code, out)
		}
	})
	t.Run("engine does not answer", func(t *testing.T) {
		h := modelsSectionFixture(t, "", "true", "1")
		if err := os.WriteFile(filepath.Join(filepath.Dir(h.config), "bin", "podman"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		code, out := h.modelsSection()
		if code != ExitFailed || !strings.Contains(out, "ERROR models: the engine unix://"+h.sock+" does not answer") {
			t.Errorf("exit %d:\n%s", code, out)
		}
	})
	t.Run("no model list", func(t *testing.T) {
		h := modelsSectionFixture(t, "ygg-models\\n", "true", "1")
		if err := os.Remove(filepath.Join(os.Getenv("YGG_HOME"), "models.yaml")); err != nil {
			t.Fatal(err)
		}
		code, out := h.modelsSection()
		if code != ExitRefused || out != "ERROR models: cannot run: no models are configured\n" {
			t.Errorf("exit %d:\n%s", code, out)
		}
		t.Chdir(t.TempDir())
		h.out.Reset()
		h.cmd.doctor([]string{"--config", h.config})
		if !strings.Contains(h.out.String(), "SKIP  models: skipped: no models are configured\n") {
			t.Errorf("no skip line:\n%s", h.out.String())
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
