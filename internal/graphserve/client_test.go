package graphserve

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
)

// The second client uses only the routes of the spec: the address Serve tells, api/store, api/view and api/prompt. Every answer
// validates against its contract.
func TestSecondClient(t *testing.T) {
	cfg := storeConfig(t)
	s := newServer(t, Options{Config: cfg, ConfigPath: "factory.yaml"})
	ctx, stop := context.WithCancel(context.Background())
	addr := make(chan string, 1)
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, 0, func(a string) { addr <- a }) }()
	var page string
	select {
	case page = <-addr:
	case err := <-done:
		t.Fatalf("Serve = %v before it told its address", err)
	case <-time.After(10 * time.Second):
		t.Fatal("Serve told no address")
	}
	defer func() {
		stop()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Serve = %v after its context ended", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("Serve did not stop")
		}
	}()
	u, err := url.Parse(page)
	if err != nil || u.Scheme != "http" || !strings.HasPrefix(u.Host, "127.0.0.1:") || !strings.HasPrefix(u.Path, "/g/") || !strings.HasSuffix(u.Path, "/") {
		t.Fatalf("the address is %q", page)
	}
	call := func(route string) (int, []byte) {
		t.Helper()
		resp, err := http.Get(page + route)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, b
	}
	if code, b := call(""); code != http.StatusOK || !strings.Contains(string(b), "Graph editor") {
		t.Fatalf("the page = %d: %s", code, b)
	}

	code, b := call("api/store")
	if code != http.StatusOK {
		t.Fatalf("store = %d: %s", code, b)
	}
	if err := schema.Validate(schema.ContractGraphStore, b); err != nil {
		t.Fatalf("the store answer: %v\n%s", err, b)
	}
	var st schema.GraphStore
	if err := json.Unmarshal(b, &st); err != nil {
		t.Fatal(err)
	}
	loadable := 0
	for _, p := range st.Packs {
		if p.Error == "" {
			loadable++
		}
		q := url.Values{"pack": {p.Name}}
		for _, r := range append([]schema.GraphStoreRealm{{}}, st.Realms...) { // no realm, then each
			if r.Name != "" {
				q.Set("realm", r.Name)
			}
			code, b := call("api/view?" + q.Encode())
			if code == http.StatusUnprocessableEntity {
				var e struct{ Error string }
				if json.Unmarshal(b, &e) != nil || e.Error == "" {
					t.Errorf("view %s/%s = 422 with no error: %s", p.Name, r.Name, b)
				}
				continue
			}
			if code != http.StatusOK {
				t.Errorf("view %s/%s = %d: %s", p.Name, r.Name, code, b)
				continue
			}
			if err := schema.Validate(schema.ContractGraphView, b); err != nil {
				t.Errorf("the view of %s/%s: %v", p.Name, r.Name, err)
			}
			var v schema.GraphView
			if err := json.Unmarshal(b, &v); err != nil {
				t.Fatal(err)
			}
			if p.Error == "" && (v.Pack.Name != p.Name || v.Pack.Dir != p.Dir || v.Text == "") {
				t.Errorf("the view of %s is of %+v", p.Name, v.Pack)
			}
			if r.Name != "" && v.Verdict.Machine != nil && v.Verdict.Realm != r.Name {
				t.Errorf("the view of %s previews %q, want %s", p.Name, v.Verdict.Realm, r.Name)
			}
		}
	}
	if loadable != 2 || len(st.Realms) == 0 {
		t.Errorf("the client found %d loadable packs and %d realms, want 2 and some", loadable, len(st.Realms))
	}
	// A pack the store lists with its error opens too, and says why it is refused; a name the store lacks is no pack.
	if code, b := call("api/view?pack=broken"); code != http.StatusOK || schema.Validate(schema.ContractGraphView, b) != nil {
		t.Errorf("view of a pack that does not load = %d: %s", code, b)
	}
	if code, _ := call("api/view?pack=nowhere"); code != http.StatusNotFound {
		t.Errorf("view of a name the store lacks = %d, want 404", code)
	}
	// The prompt route answers a node with no prompt, and a pack the store lacks, in {"error": text}.
	for _, route := range []string{"api/prompt?pack=alpha&node=say", "api/prompt?pack=nowhere&node=say"} {
		code, b := call(route)
		var e struct{ Error string }
		if code != http.StatusNotFound || json.Unmarshal(b, &e) != nil || e.Error == "" {
			t.Errorf("%s = %d: %s, want 404 with an error", route, code, b)
		}
	}
}
