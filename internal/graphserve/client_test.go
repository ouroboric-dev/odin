package graphserve

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
)

// serving serves s on a free port of 127.0.0.1 until the test ends, and gives the address Serve tells.
func serving(t *testing.T, s *Server) string {
	t.Helper()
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
	t.Cleanup(func() {
		stop()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Serve = %v after its context ended", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("Serve did not stop")
		}
	})
	u, err := url.Parse(page)
	if err != nil || u.Scheme != "http" || !strings.HasPrefix(u.Host, "127.0.0.1:") || !strings.HasPrefix(u.Path, "/g/") || !strings.HasSuffix(u.Path, "/") {
		t.Fatalf("the address is %q", page)
	}
	return page
}

// request makes one request over the network, as a client does, and gives the status and the body. host, when not
// "", is the request's Host.
func request(t *testing.T, method, address, host string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, address, nil)
	if err != nil {
		t.Fatal(err)
	}
	if host != "" {
		req.Host = host
	}
	resp, err := http.DefaultClient.Do(req)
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

// The second client uses only the routes of the spec: the address Serve tells, api/store, api/view and api/prompt. Every answer
// validates against its contract.
func TestSecondClient(t *testing.T) {
	cfg := storeConfig(t)
	page := serving(t, newServer(t, Options{Config: cfg, ConfigPath: "factory.yaml"}))
	call := func(route string) (int, []byte) {
		t.Helper()
		return request(t, http.MethodGet, page+route, "")
	}
	if code, b := call(""); code != http.StatusOK || !strings.Contains(string(b), "<title>Ouroboric</title>") {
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

// Spec criterion 14: a second client that uses only api/runs, api/run and api/view?run= lists the runs of each fixture's
// project, opens each run and its map, and holds every answer to its contract. Another host, another key and another
// method are refused, as for the routes of slice 1. Spec criterion 8, through the server: serving the routes changes
// no byte, no name, no mode and no time in the fixture's project, the run's folder included (spec §5: the server
// writes no file in the project).
func TestSecondClientReadsTheRuns(t *testing.T) {
	for _, name := range fixtureNames {
		t.Run(name, func(t *testing.T) {
			f := fixture(t, name)
			before := projectSnapshot(t, f.Project)
			page := serving(t, newServer(t, Options{Config: &schema.Factory{}, ConfigPath: "factory.yaml", Project: f.Project}))
			call := func(route string) (int, []byte) {
				t.Helper()
				return request(t, http.MethodGet, page+route, "")
			}

			code, b := call("api/runs")
			if code != http.StatusOK {
				t.Fatalf("runs = %d: %s", code, b)
			}
			list, err := schema.Decode[schema.RunList](schema.ContractRunList, b)
			if err != nil {
				t.Fatalf("the list does not hold to its contract: %v\n%s", err, b)
			}
			if list.Project != f.Project || len(list.Runs) != 1 || list.Runs[0].ID != f.ID || list.Runs[0].Error != "" {
				t.Fatalf("the list of %s is %s, want the run %s", f.Project, b, f.ID)
			}
			for _, entry := range list.Runs {
				code, b := call("api/run?" + url.Values{"id": {entry.ID}}.Encode())
				if code != http.StatusOK {
					t.Fatalf("run %s = %d: %s", entry.ID, code, b)
				}
				v, err := schema.Decode[schema.RunView](schema.ContractRunView, b)
				if err != nil {
					t.Fatalf("the view of %s does not hold to its contract: %v\n%s", entry.ID, err, b)
				}
				if v.Run.ID != entry.ID || v.Run.Status != *entry.Status || v.Pack.State != "same" || len(v.Nodes) == 0 {
					t.Errorf("the view of %s is of %+v, its pack %+v, with %d nodes", entry.ID, v.Run, v.Pack, len(v.Nodes))
				}
				code, b = call("api/view?" + url.Values{"run": {entry.ID}}.Encode())
				if code != http.StatusOK {
					t.Fatalf("the map of %s = %d: %s", entry.ID, code, b)
				}
				m, err := schema.Decode[schema.GraphView](schema.ContractGraphView, b)
				if err != nil {
					t.Fatalf("the map of %s does not hold to its contract: %v\n%s", entry.ID, err, b)
				}
				if m.Pack.Dir != v.Pack.Dir || m.Pack.Name != v.Pack.Name || !m.Verdict.Contract.OK || m.Verdict.Machine != nil || len(m.Nodes) == 0 {
					t.Errorf("the map of %s is of %+v, with the verdict %+v and %d nodes", entry.ID, m.Pack, m.Verdict, len(m.Nodes))
				}
			}

			u, err := url.Parse(page)
			if err != nil {
				t.Fatal(err)
			}
			wrong := strings.Replace(page, u.Path, "/g/"+strings.Repeat("0", 32)+"/", 1)
			for _, route := range []string{"api/runs", "api/run?id=" + f.ID, "api/view?run=" + f.ID} {
				if code, b := request(t, http.MethodGet, page+route, "evil.example:"+u.Port()); code != http.StatusForbidden {
					t.Errorf("%s from another host = %d: %s; want 403", route, code, b)
				}
				if code, b := request(t, http.MethodGet, wrong+route, ""); code != http.StatusNotFound {
					t.Errorf("%s with another key = %d: %s; want 404", route, code, b)
				}
				for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
					if code, b := request(t, m, page+route, ""); code != http.StatusMethodNotAllowed {
						t.Errorf("%s %s = %d: %s; want 405", m, route, code, b)
					}
				}
			}
			if after := projectSnapshot(t, f.Project); after != before {
				t.Errorf("serving the run changed its project %s", f.Project)
			}
		})
	}
}

// projectSnapshot is a hash of every path under dir, with its mode and its modification time, and of every regular
// file's bytes: a new file, a removed one, a write, a chmod or a touch changes it.
func projectSnapshot(t *testing.T, dir string) string {
	t.Helper()
	h := sha256.New()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s\x00%s\x00%d\x00", p, info.Mode(), info.ModTime().UnixNano())
		if info.Mode().IsRegular() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			h.Write(b)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(h.Sum(nil))
}
