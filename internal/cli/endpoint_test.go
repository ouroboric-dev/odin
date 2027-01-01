package cli

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// listAt is a stand-in for a server of the operator's, which answers with a list. It returns its address.
func listAt(t *testing.T, answer string) string {
	t.Helper()
	return listOn(t, "127.0.0.1", answer)
}

// listOn is listAt at another address of this machine: 127.0.0.2 stands for a name that leads here.
func listOn(t *testing.T, address, answer string) string {
	t.Helper()
	l, err := net.Listen("tcp4", address+":0")
	if err != nil {
		t.Skipf("this system has no %s: %v", address, err)
	}
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "" {
			t.Errorf("asked %s, with a credential: %v", r.URL.Path, r.Header.Get("Authorization") != "")
		}
		_, _ = io.WriteString(w, answer)
	}))
	_ = s.Listener.Close()
	s.Listener = l
	s.Start()
	t.Cleanup(s.Close)
	return s.URL + "/v1"
}

const caps = "budget:\n  per_run: { tokens: 1, turns: 1, usd: 1 }\n  per_day: { tokens: 1, turns: 1, usd: 1 }\n"

func TestEndpointModels(t *testing.T) {
	t.Parallel()
	url := listAt(t, `{"data": [{"id": "Glimmer-Q4.gguf", "meta": {"n_ctx": 32768}}, {"id": "auto"}]}`)
	marker := filepath.Join(t.TempDir(), "ran")
	config := filepath.Join(t.TempDir(), "factory.yaml")
	put(t, config, caps+"endpoints:\n  home:\n    url: "+url+"\n    paid: false\n    credential: { command: [touch, "+marker+"] }\n")

	// From the first list to a config that loads: what is printed goes in as it is, less what a person fills in.
	code, out, errOut := ygg(t, "endpoint", "models", "home", "--config", config)
	if code != ExitDone || errOut != "" {
		t.Fatalf("exit %d, %s", code, errOut)
	}
	want := `# 1 model of the endpoint home, by its own list, which ygg asked for with no credential.
# Paste the lines below, or some of the models, at the end of the entry home, under endpoints, in ` + config + `
# When the entry has "models:" already, paste the models alone, below that line.
# An entry in braces, as {url: ...}, has to be written as lines first.
    models:
      glimmer-q4:
        as: Glimmer-Q4.gguf
        context: 32768
        output:  # missing: write the longest answer that you allow, in tokens, such as 8192
        # images: missing: add "images: true" if the model reads pictures there
        # efforts: missing: without them no effort is sent; add those that it takes, of [low, medium, high, off]
# Left out "auto": lets the endpoint pick the model, so the run would not know which one answers: name the model itself
# Next: write what is missing, since a key with no value is refused. The first line of a model is the name that
# your roles and graphs give it: you may choose another. Leave out a model that writes no text, such as one for embeddings.
# Then name the model in a role, such as implementer: {agent: opencode, model: glimmer-q4} under roles,
# and check it all, in the folder of a project:
#   ygg doctor --config ` + config + `
`
	if out != want {
		t.Errorf("printed\n%s\nwant\n%s", out, want)
	}
	put(t, config, read(t, config)+out)
	if _, err := loadFactory(config); err == nil || !strings.Contains(err.Error(), "endpoints.home.models.glimmer-q4.output") {
		t.Errorf("with the output missing: %v", err)
	}
	put(t, config, strings.Replace(read(t, config), "output:  #", "output: 8192  #", 1))
	f, err := loadFactory(config)
	if err != nil {
		t.Fatal(err)
	}
	if m := f.Endpoints["home"].Models["glimmer-q4"]; m.As != "Glimmer-Q4.gguf" || m.Context != 32768 || m.Output != 8192 {
		t.Errorf("the config has %+v", m)
	}
	if !missing(marker) {
		t.Error("the credential's command ran")
	}
}

// A person may ask at an address that a run refuses, and is told so with the list and with a failure.
func TestEndpointModelsAtAnAddressThatARunRefuses(t *testing.T) {
	t.Parallel()
	for answer, want := range map[string]int{`{"data": [{"id": "a"}]}`: ExitDone, "<html>": ExitFailed} {
		config := filepath.Join(t.TempDir(), "factory.yaml")
		put(t, config, caps+"endpoints: { home: { url: '"+listOn(t, "127.0.0.2", answer)+"', paid: false } }\n")
		code, out, errOut := ygg(t, "endpoint", "models", "home", "--config", config)
		const line = "# A run refuses the url of home, which leads to this machine by another name: write localhost or 127.0.0.1 as its host.\n"
		if code != want || strings.Count(out+errOut, line) != 1 || strings.Contains(out+errOut, "127.0.0.2") {
			t.Errorf("exit %d, no line, or an address, in\n%s%s", code, out, errOut)
		}
	}
}

// openrouter needs no entry to be asked, since ygg knows its address.
func TestEndpointModelsOfOpenRouter(t *testing.T) {
	t.Parallel()
	config := filepath.Join(t.TempDir(), "factory.yaml")
	put(t, config, caps)
	code, out, errOut := ygg(t, "endpoint", "models", "openrouter", "--config", config)
	for _, want := range []string{"There is no entry openrouter yet", "\nendpoints:\n  openrouter:\n    models:\n      model:\n", "price: {input: 1, output: 2}\n", `# Left out "openrouter/auto": lets the endpoint pick the model`} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	if code != ExitDone || errOut != "" {
		t.Errorf("exit %d, %s", code, errOut)
	}
	put(t, config, caps+out)
	if f, err := loadFactory(config); err != nil || f.Endpoints["openrouter"].Models["model"].Price == nil {
		t.Errorf("pasted: %v", err)
	}
}

func TestEndpointModelsRefuses(t *testing.T) {
	t.Parallel()
	locked := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	t.Cleanup(locked.Close)
	config := filepath.Join(t.TempDir(), "factory.yaml")
	put(t, config, caps+"endpoints:\n  claude: {}\n  home: { url: '"+listAt(t, "<html>")+"', paid: false }\n  auto: { url: '"+listAt(t, `{"data": [{"id": "auto"}]}`)+"', paid: false }\n  locked: { url: '"+locked.URL+"', paid: false }\n  empty: { url: '"+listAt(t, `{"data": []}`)+"', paid: false }\n")
	const pasted = "http://me:pl4nted@models.example"
	for _, c := range []struct {
		name string
		code int
		want string
	}{
		{"claude", ExitRefused, "claude needs no models in the config: "},
		{"home", ExitFailed, "endpoints.home: its answer is no list of models"},
		{"empty", ExitFailed, "endpoints.empty: its list has no model that a run could use"},
		{"rack", ExitRefused, "\nendpoints:\n  home:\n    url: http://127.0.0.1:8080/v1\n    paid: false\n"},
		{"auto", ExitFailed, "\nLeft out \"auto\": lets the endpoint pick the model"},
		{"locked", ExitFailed, "endpoints.locked: it gives its list only with a credential, and ygg sends none for a list. Write its models by hand: "},
		{"rack", ExitRefused, "has no such endpoint; it has auto, claude, empty, home and locked"},
		{pasted, ExitRefused, "has no such endpoint; "},
	} {
		code, out, errOut := ygg(t, "endpoint", "models", c.name, "--config", config)
		if code != c.code || out != "" || !strings.Contains(errOut, c.want) || strings.Contains(errOut, "pl4nted") {
			t.Errorf("%s: exit %d, out %q, %s; want exit %d and %q", c.name, code, out, errOut, c.code, c.want)
		}
	}
}

func TestEndpointModelsOfALongList(t *testing.T) {
	t.Parallel()
	var ids []string
	for i := range 2001 {
		ids = append(ids, fmt.Sprintf(`{"id": "%d/a"}`, i))
	}
	config := filepath.Join(t.TempDir(), "factory.yaml")
	put(t, config, caps+"endpoints:\n  home: { url: '"+listAt(t, `{"data": [`+strings.Join(ids, ",")+`]}`)+"', paid: false }\n")
	code, out, errOut := ygg(t, "endpoint", "models", "home", "--config", config)
	if code != ExitDone || !strings.HasPrefix(out, "# 2000 models of the endpoint home") || !strings.Contains(out, "# The list has 2001 models. The first 2000 were looked at; write the entry of another by hand.\n") {
		t.Errorf("exit %d, %d bytes, %s", code, len(out), errOut)
	}
}
