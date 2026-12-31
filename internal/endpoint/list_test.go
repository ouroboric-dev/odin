package endpoint

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir/schema"
)

// The answer of llama-server for a model that it runs, and of its router for two of a preset, one loaded and one not.
const (
	oneServer = `{"models": [{"name": "x"}], "object": "list", "data": [{"id": "Qwen3.8-27B-Q4_K_M.gguf", "object": "model", "context_length": 1048576,
		"meta": {"n_ctx": 262144, "n_ctx_train": 1048576, "n_params": 27}}]}`
	router = `{"data": [
		{"id": "qwen-a", "status": {"value": "unloaded", "args": ["llama-server", "--ctx-size", "8192", "--n-gpu-layers", "999"]}},
		{"id": "qwen-b", "context_length": 1048576, "meta": null, "status": {"value": "loaded", "args": ["llama-server", "--ctx-size", "0"]}}]}`
	public = `{"data": [
		{"id": "maker/Coder-3.2", "context_length": 1048576, "architecture": {"input_modalities": ["text", "image"]},
		 "pricing": {"prompt": "0.0000003", "completion": "0.0000012", "input_cache_read": "0.000000006"},
		 "top_provider": {"context_length": 500000, "max_completion_tokens": 65536},
		 "reasoning": {"supported_efforts": ["max", "xhigh", "high", "low", "none"]}},
		{"id": "maker/coder-3.2:free", "context_length": 32768, "pricing": {"prompt": "0", "completion": "0"}, "top_provider": {"max_completion_tokens": null}},
		{"id": "other/coder-3.2", "context_length": 4096, "pricing": {"prompt": "0.000001", "completion": "0.000002", "overrides": [{"min_prompt_tokens": 1000}]},
		 "top_provider": {"max_completion_tokens": 1024}, "reasoning": {"mandatory": true}}]}`
)

func models(t *testing.T, name, answer string) []Model {
	t.Helper()
	got, err := parse(name, []byte(answer))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestTheContextOfAServer(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		at, model        string
		context, weights int
	}{
		"what it runs with":                    {"home", `"context_length": 9000, "meta": {"n_ctx": 4096, "n_ctx_train": 9000}`, 4096, 9000},
		"before the argument":                  {"home", `"meta": {"n_ctx": 4096}, "status": {"args": ["--ctx-size", "8192"]}`, 4096, 0},
		"the argument":                         {"home", `"context_length": 9000, "status": {"args": ["x", "--ctx-size", "8192", "y"]}`, 8192, 9000},
		"the argument, with no value":          {"home", `"status": {"args": ["--ctx-size"]}`, 0, 0},
		"the argument 0, which is the weights": {"home", `"context_length": 9000, "status": {"args": ["--ctx-size", "0"]}`, 0, 9000},
		"only context_length":                  {"home", `"context_length": 9000`, 0, 9000},
		"only n_ctx_train":                     {"home", `"meta": {"n_ctx_train": 9000}`, 0, 9000},
		"nothing":                              {"home", `"meta": null`, 0, 0},
		"no numbers":                           {"home", `"context_length": "9000", "meta": {"n_ctx": -1, "n_ctx_train": []}, "status": {"args": 5}`, 0, 0},
		"openrouter":                           {"openrouter", `"context_length": 9000`, 9000, 0},
	} {
		got := models(t, c.at, `{"data": [{"id": "a", `+c.model+`}]}`)
		if len(got) != 1 || got[0].Context != c.context || got[0].Weights != c.weights {
			t.Errorf("%s: %+v, want the context %d and the weights' %d", name, got, c.context, c.weights)
		}
	}
}

func TestAnEntryToPaste(t *testing.T) {
	t.Parallel()
	none := func(string) error { return nil }
	for _, c := range []struct {
		name, at string
		paid     bool
		answer   string
		want     string
	}{
		{"a server", "home", false, oneServer, `    models:
      qwen3.8-27b-q4_k_m:
        as: Qwen3.8-27B-Q4_K_M.gguf
        context: 262144
        output:  # missing: write the longest answer that you allow, in tokens, such as 8192
        # images: missing: add "images: true" if the model reads pictures there
        # efforts: missing: without them no effort is sent; add those that it takes, of [low, medium, high, off]
`},
		{"a router", "home", false, router, `    models:
      qwen-a:
        as: qwen-a
        context: 8192
        output:  # missing: write the longest answer that you allow, in tokens, such as 8192
        # images: missing: add "images: true" if the model reads pictures there
        # efforts: missing: without them no effort is sent; add those that it takes, of [low, medium, high, off]
      qwen-b:
        as: qwen-b
        context:  # missing: write the tokens that the server runs with, such as its --ctx-size; the list has only 1048576, the most that the weights allow
        output:  # missing: write the longest answer that you allow, in tokens, such as 8192
        # images: missing: add "images: true" if the model reads pictures there
        # efforts: missing: without them no effort is sent; add those that it takes, of [low, medium, high, off]
`},
		{"a paid server", "far", true, `{"data": [{"id": "1.5"}]}`, `    models:
      "1.5":
        as: "1.5"
        context:  # missing: write the tokens that the server runs with, such as its --ctx-size
        output:  # missing: write the longest answer that you allow, in tokens, such as 8192
        # images: missing: add "images: true" if the model reads pictures there
        # efforts: missing: without them no effort is sent; add those that it takes, of [low, medium, high, off]
        price:  # missing: write {input: <dollars>, output: <dollars>} for a million tokens
`},
		{"openrouter", "openrouter", true, public, `    models:
      coder-3.2:
        as: maker/Coder-3.2
        context: 1048576
        output: 65536
        images: true
        efforts: [low, high, off]
        price: {input: 0.3, output: 1.2, cache_read: 0.006}
      coder-3.2-free:
        as: maker/coder-3.2:free
        context: 32768
        output:  # missing: write the longest answer that you allow, in tokens, such as 8192
        # images: missing: add "images: true" if the model reads pictures there
        # efforts: missing: without them no effort is sent; add those that it takes, of [low, medium, high, off]
        price:  # missing: write {input: <dollars>, output: <dollars>} for a million tokens
      coder-3.2-2:
        as: other/coder-3.2
        context: 4096
        output: 1024
        # images: missing: add "images: true" if the model reads pictures there
        # efforts: missing: without them no effort is sent; add those that it takes, of [low, medium, high, off]
        price: {input: 1, output: 2}  # the list has other prices too, such as for a long prompt or for some hours
`},
	} {
		got, left := Entries(c.paid, models(t, c.at, c.answer), none)
		if got != c.want || left != nil {
			t.Errorf("%s: left out %q, and\n%s\nwant\n%s", c.name, left, got, c.want)
		}
		// As it is, a missing fact stops the config, by its key. Filled in, the entries load.
		head := "budget: {per_run: {tokens: 1, turns: 1, usd: 1}, per_day: {tokens: 1, turns: 1, usd: 1}}\nendpoints:\n  " + c.at + ":\n"
		if c.at != "openrouter" {
			head += fmt.Sprintf("    url: https://models.example/v1\n    paid: %v\n", c.paid)
		}
		if _, err := schema.ParseFactory("factory.yaml", []byte(head+got), adapters.All); err == nil || !strings.Contains(err.Error(), ".output") && !strings.Contains(err.Error(), ".context") {
			t.Errorf("%s: with what is missing: %v", c.name, err)
		}
		full := strings.NewReplacer("context:  #", "context: 4096 #", "output:  #", "output: 1024 #", "price:  #", "price: {input: 1, output: 2} #").Replace(got)
		f, err := schema.ParseFactory("factory.yaml", []byte(head+full), adapters.All)
		if err != nil {
			t.Errorf("%s: filled in: %v", c.name, err)
			continue
		}
		if n := len(models(t, c.at, c.answer)); len(f.Endpoints[c.at].Models) != n {
			t.Errorf("%s: %d models in the config, want %d", c.name, len(f.Endpoints[c.at].Models), n)
		}
	}
}

// A name of a server is a stranger's text: it is one plain line in what is pasted, or it is left out.
func TestANameThatIsNoEntry(t *testing.T) {
	t.Parallel()
	list := []Model{{Name: "a\nendpoints: {}"}, {Name: " b"}, {Name: "http://c.example/x"}, {Name: "no"}, {Name: "# d: {e}"}, {Name: "picks/itself"}, {Name: "---"}}
	got, left := Entries(false, list, func(name string) error {
		if name == "picks/itself" {
			return errors.New("made up")
		}
		return nil
	})
	if want := []string{"a\nendpoints: {}", " b", "http://c.example/x", "picks/itself"}; !reflect.DeepEqual(left, want) {
		t.Errorf("left out %q, want %q", left, want)
	}
	for _, want := range []string{"\n      \"no\":\n        as: \"no\"\n", "\n      d-e:\n        as: '# d: {e}'\n", "\n      model:\n        as: '---'\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	if got, left := Entries(false, nil, nil); got != "" || left != nil {
		t.Errorf("no models: %q, %q", got, left)
	}
}

// serve is a stand-in for a server of models on this machine.
func serve(t *testing.T, h http.HandlerFunc) schema.Endpoint {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return schema.Endpoint{URL: s.URL + "/v1", API: schema.APIOpenAI}
}

func TestAListIsAskedForWithNoCredential(t *testing.T) {
	t.Parallel()
	var got *http.Request
	e := serve(t, func(w http.ResponseWriter, r *http.Request) {
		got = r
		_, _ = io.WriteString(w, oneServer)
	})
	e.Credential = &schema.CredentialSource{Command: []string{"/bin/false"}}
	list, err := List(context.Background(), "home", e)
	if err != nil || len(list) != 1 || list[0].Context != 262144 {
		t.Fatalf("List() = %+v, %v", list, err)
	}
	if got.Method != http.MethodGet || got.URL.Path != "/v1/models" || got.URL.RawQuery != "" || got.ContentLength != 0 {
		t.Errorf("asked %s %s", got.Method, got.URL)
	}
	for name := range got.Header {
		if name != "Accept" && name != "Accept-Encoding" && name != "User-Agent" && name != "Connection" {
			t.Errorf("sent the header %s", name)
		}
	}
	if _, err := List(context.Background(), schema.EndpointClaude, schema.Endpoint{}); !errors.Is(err, ErrNoList) {
		t.Errorf("claude: %v", err)
	}
}

func TestAListIsBounded(t *testing.T) {
	t.Parallel()
	// planted stands in what a server and an address hold, and in no message.
	const planted = "pl4nted"
	other := serve(t, func(http.ResponseWriter, *http.Request) { t.Error("a redirect was followed") })
	closed := serve(t, nil)
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed.URL = "http://" + l.Addr().String() + "/" + planted
	_ = l.Close()
	say := func(status int, text string) schema.Endpoint {
		return serve(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, text)
		})
	}
	for name, c := range map[string]struct {
		e    schema.Endpoint
		want string
	}{
		"a page":          {say(200, "<html>"+planted+"</html>"), "no list of models"},
		"another object":  {say(200, `{"error": "`+planted+`"}`), "no list of models"},
		"a list of names": {say(200, `{"data": ["`+planted+`"]}`), "no list of models"},
		"a model unnamed": {say(200, `{"data": [{"object": "`+planted+`"}]}`), "no list of models"},
		"two answers":     {say(200, `{"data": []} {"data": []}`), "no list of models"},
		"a login":         {say(401, planted), "only with a credential"},
		"forbidden":       {say(403, planted), "only with a credential"},
		"not there":       {say(404, planted), "status 404"},
		"a fault":         {say(500, planted), "status 500"},
		"nobody":          {closed, "nothing answers"},
		"the cloud's own": {schema.Endpoint{URL: "http://169.254.169.254/" + planted}, "link-local"},
		"every address":   {schema.Endpoint{URL: "http://0.0.0.0:1/" + planted}, "link-local"},
		"a redirect": {serve(t, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, other.URL+"/"+planted, http.StatusFound)
		}), "redirect"},
		"too long": {serve(t, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"data": [{"id": "`+strings.Repeat("a", 5000)+`"}]}`)
		}), "longer than"},
		"too long, packed small": {serve(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Encoding", "gzip")
			_, _ = w.Write(packed(t, strings.Repeat(" ", 1<<20)+`{"data": []}`))
		}), "longer than"},
		"without end": {serve(t, func(w http.ResponseWriter, r *http.Request) {
			for r.Context().Err() == nil {
				_, _ = io.WriteString(w, " ")
				w.(http.Flusher).Flush()
				time.Sleep(5 * time.Millisecond)
			}
		}), "did not end its answer"},
		"silent": {serve(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }), "did not end its answer"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := limits{wait: 500 * time.Millisecond, bytes: 4096}.list(context.Background(), "home", c.e)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("list() = %+v, %v; want a refusal with %q", got, err, c.want)
			}
			if strings.Contains(err.Error(), planted) || strings.Contains(err.Error(), "127.0.0.1") {
				t.Errorf("the message holds a text of the server or the address: %v", err)
			}
		})
	}
	t.Run("an empty list", func(t *testing.T) {
		t.Parallel()
		if got, err := List(context.Background(), "home", say(200, `{"data": []}`)); err != nil || len(got) != 0 {
			t.Errorf("List() = %+v, %v", got, err)
		}
	})
}

func packed(t *testing.T, text string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	if _, err := io.WriteString(z, text); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
