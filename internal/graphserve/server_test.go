package graphserve

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/graphmap"
	"github.com/ouroboric-dev/odin/internal/realm"
)

const port = 4321

const host = "127.0.0.1:4321"

func newServer(t *testing.T, o Options) *Server {
	t.Helper()
	s, err := NewServer(o)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// ask makes one request of the handler in memory. target is the path and the query, as a client writes them.
func ask(s *Server, method, target string, header map[string]string) *httptest.ResponseRecorder {
	path, query, _ := strings.Cut(target, "?")
	req := httptest.NewRequest(method, "http://"+host+"/", strings.NewReader(`{"x": 1}`))
	req.URL = &url.URL{Path: path, RawQuery: query}
	req.Host = host
	for k, v := range header {
		if k == "Host" {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	s.Handler(port).ServeHTTP(w, req)
	return w
}

func get(t *testing.T, s *Server, target string) *httptest.ResponseRecorder {
	t.Helper()
	w := ask(s, http.MethodGet, target, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s = %d: %s", target, w.Code, w.Body)
	}
	return w
}

// base is the start of every route of s.
func base(s *Server) string { return "/g/" + s.key + "/" }

// storeServer is a server over a copy of the fixture store, with the folder of the copy.
func storeServer(t *testing.T) (*Server, string) {
	t.Helper()
	cfg := storeConfig(t)
	return newServer(t, Options{Config: cfg, ConfigPath: "factory.yaml"}), filepath.Dir(cfg.Graphs.Dir)
}

// errorOf is the text of an answer {"error": text}, failing the test for any other answer.
func errorOf(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var e struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil || e.Error == "" {
		t.Fatalf("the answer (%d) is not {\"error\": text}: %q (%v)", w.Code, w.Body, err)
	}
	if got := w.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("an error is served as %q", got)
	}
	return e.Error
}

func viewAnswer(t *testing.T, w *httptest.ResponseRecorder) *schema.GraphView {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("view = %d: %s", w.Code, w.Body)
	}
	valid(t, schema.ContractGraphView, json.RawMessage(w.Body.Bytes()))
	var v schema.GraphView
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return &v
}

// snapshot is a hash of every file name and byte under dir, to show that a request changed nothing.
func snapshot(t *testing.T, dir string) string {
	t.Helper()
	h := sha256.New()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		h.Write([]byte(p + "\x00" + d.Type().String() + "\x00"))
		if d.Type().IsRegular() {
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

func TestTheKeyIsNewForEveryServer(t *testing.T) {
	cfg := storeConfig(t)
	a, b := newServer(t, Options{Config: cfg}), newServer(t, Options{Config: cfg})
	if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(a.key) {
		t.Errorf("the key is %q, want 16 bytes in hex", a.key)
	}
	if a.key == b.key {
		t.Error("two servers have the same key")
	}
	if _, err := NewServer(Options{}); err == nil {
		t.Error("NewServer takes no factory.yaml")
	}
}

func TestRefusals(t *testing.T) {
	s, root := storeServer(t)
	routes := []string{base(s), base(s) + "a/tokens.css", base(s) + "api/store", base(s) + "api/view?pack=alpha"}

	t.Run("another Host", func(t *testing.T) {
		for _, h := range []string{"evil.example", "evil.example:4321", "127.0.0.1:9999", "127.0.0.1", "localhost", "[::1]:4321"} {
			for _, route := range routes {
				w := ask(s, http.MethodGet, route, map[string]string{"Host": h})
				if w.Code != http.StatusForbidden {
					t.Errorf("GET %s as %q = %d, want 403", route, h, w.Code)
				}
				if strings.Contains(w.Body.String(), s.key) {
					t.Errorf("the refusal for %q holds the key", h)
				}
			}
		}
		if w := ask(s, http.MethodGet, base(s), map[string]string{"Host": "localhost:4321"}); w.Code != http.StatusOK {
			t.Errorf("localhost with the port = %d, want 200", w.Code)
		}
	})
	t.Run("the host is checked before the key", func(t *testing.T) {
		if w := ask(s, http.MethodGet, "/g/wrong/", map[string]string{"Host": "evil.example"}); w.Code != http.StatusForbidden {
			t.Errorf("= %d, want 403", w.Code)
		}
	})
	t.Run("another key, or none, is an unknown path", func(t *testing.T) {
		unknown := ask(s, http.MethodGet, "/g/"+s.key+"/nowhere", nil)
		if unknown.Code != http.StatusNotFound {
			t.Fatalf("an unknown path = %d, want 404", unknown.Code)
		}
		wrong := strings.Repeat("0", len(s.key))
		for _, target := range []string{
			"/g/" + wrong + "/", "/g/" + wrong + "/api/store", "/g/" + wrong + "/a/tokens.css", "/g/" + wrong + "/api/view?pack=alpha",
			"/g//", "/g//api/store", "/g/", "/g", "/", "/api/store", "/a/tokens.css", "/g/" + s.key[:31] + "/", "/g/" + s.key + "0/",
			"/g/" + strings.ToUpper(s.key) + "/", "/x/" + s.key + "/",
		} {
			w := ask(s, http.MethodGet, target, nil)
			if w.Code != http.StatusNotFound || w.Body.String() != unknown.Body.String() {
				t.Errorf("GET %s = %d %q, want the answer of an unknown path (404 %q)", target, w.Code, w.Body, unknown.Body)
			}
		}
		for _, target := range []string{"/g/" + wrong + "/", "/g/" + s.key + "/api/nothing", "/g/" + s.key + "/api/store/", "/g/" + s.key + "/index.html"} {
			if w := ask(s, http.MethodPost, target, nil); w.Code != http.StatusNotFound {
				t.Errorf("POST %s = %d, want 404", target, w.Code)
			}
		}
	})
	t.Run("no route writes, and any method but GET is refused", func(t *testing.T) {
		before := snapshot(t, root)
		for _, route := range routes {
			for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead, http.MethodOptions} {
				w := ask(s, m, route, map[string]string{"Content-Type": "application/json", "Origin": "http://" + host})
				if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != http.MethodGet {
					t.Errorf("%s %s = %d, Allow %q; want 405 and GET", m, route, w.Code, w.Header().Get("Allow"))
				}
			}
		}
		if after := snapshot(t, root); after != before {
			t.Error("a request changed the store")
		}
		if w := ask(s, http.MethodGet, base(s)+"api/store", nil); w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Error("another origin may read an answer")
		}
	})
	t.Run("a pack that does not exist is 404 with an error", func(t *testing.T) {
		w := ask(s, http.MethodGet, base(s)+"api/view?pack=nowhere", nil)
		if w.Code != http.StatusNotFound {
			t.Fatalf("= %d: %s", w.Code, w.Body)
		}
		errorOf(t, w)
	})
	t.Run("a folder that holds no graph is no pack: 404", func(t *testing.T) {
		for _, name := range []string{"helheim-toy"} { // a realm: it holds no graph
			w := ask(s, http.MethodGet, base(s)+"api/view?pack="+name, nil)
			if w.Code != http.StatusNotFound {
				t.Errorf("pack %s = %d: %s", name, w.Code, w.Body)
				continue
			}
			errorOf(t, w)
		}
	})
	t.Run("a pack removed after the store was read is 404, and one changed shows its new text", func(t *testing.T) {
		list := viewAnswer(t, ask(s, http.MethodGet, base(s)+"api/view?pack=beta", nil))
		var st schema.GraphStore
		if err := json.Unmarshal(get(t, s, base(s)+"api/store").Body.Bytes(), &st); err != nil || len(st.Packs) == 0 {
			t.Fatalf("store: %v %+v", err, st)
		}
		editFile(t, list.Pack.Dir, "graph.yaml", "nodes:", "nodes:\n  # a note the next request shows")
		again := viewAnswer(t, ask(s, http.MethodGet, base(s)+"api/view?pack=beta", nil))
		if !strings.Contains(again.Text, "a note the next request shows") || again.Text == list.Text {
			t.Errorf("a change on disk is not in the next view:\n%s", again.Text)
		}
		if err := os.RemoveAll(list.Pack.Dir); err != nil {
			t.Fatal(err)
		}
		w := ask(s, http.MethodGet, base(s)+"api/view?pack=beta", nil)
		if w.Code != http.StatusNotFound {
			t.Fatalf("a removed pack = %d: %s", w.Code, w.Body)
		}
		errorOf(t, w)
		var after schema.GraphStore
		if err := json.Unmarshal(get(t, s, base(s)+"api/store").Body.Bytes(), &after); err != nil {
			t.Fatal(err)
		}
		for _, p := range after.Packs {
			if p.Name == "beta" {
				t.Error("the store still lists the removed pack")
			}
		}
	})
	t.Run("a pack with a graph file that is missing is 200, refused by the contract", func(t *testing.T) {
		dir := filepath.Join(root, "graphs", "alpha")
		if err := os.Remove(filepath.Join(dir, "graph.yaml")); err != nil {
			t.Fatal(err)
		}
		o := newServer(t, Options{Config: s.cfg, ConfigPath: "factory.yaml", Open: dir})
		for name, w := range map[string]*httptest.ResponseRecorder{
			"by name": ask(s, http.MethodGet, base(s)+"api/view?pack=alpha", nil),
			"open":    ask(o, http.MethodGet, base(o)+"api/view?pack=@open", nil),
		} {
			v := viewAnswer(t, w)
			if v.Verdict.Contract.OK || v.Verdict.Contract.Refusal == "" || v.Verdict.Machine != nil {
				t.Errorf("%s: verdict = %+v, want a contract refusal and no machine part", name, v.Verdict)
			}
		}
	})
	t.Run("a pack that is there and gives no view is 422, with the model's text", func(t *testing.T) {
		dir := filepath.Join(root, "graphs", "beta2")
		if err := os.CopyFS(dir, os.DirFS(filepath.Join(root, "graphs", "alpha"))); err != nil {
			t.Fatal(err)
		}
		editFile(t, dir, "pack.yaml", "name: alpha", "name: beta2")
		elsewhere := filepath.Join(t.TempDir(), "graph.yaml")
		if err := os.WriteFile(elsewhere, []byte("schema: 2\nnodes: []\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(elsewhere, filepath.Join(dir, "graph.yaml")); err != nil {
			t.Fatal(err)
		}
		o := newServer(t, Options{Config: s.cfg, ConfigPath: "factory.yaml", Open: dir})
		w := ask(o, http.MethodGet, base(o)+"api/view?pack=@open", nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("a graph file that is a link = %d: %s", w.Code, w.Body)
		}
		errorOf(t, w)
		// By name the store lists it with its error, and the view decides, as for @open.
		if w := ask(o, http.MethodGet, base(o)+"api/view?pack=beta2", nil); w.Code != http.StatusUnprocessableEntity {
			t.Errorf("a pack behind a link, by name = %d, want 422", w.Code)
		}
		// A pack.yaml that names no graph is a pack with no view.
		bare := t.TempDir()
		if err := os.WriteFile(filepath.Join(bare, "pack.yaml"), []byte("name: bare\nversion: 0.1.0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		o = newServer(t, Options{Config: s.cfg, ConfigPath: "factory.yaml", Open: bare})
		if w := ask(o, http.MethodGet, base(o)+"api/view?pack=@open", nil); w.Code != http.StatusUnprocessableEntity {
			t.Errorf("a pack with no graph = %d: %s", w.Code, w.Body)
		}
	})
	t.Run("an open folder that does not exist, or holds no pack, is 404", func(t *testing.T) {
		for _, dir := range []string{filepath.Join(t.TempDir(), "nowhere"), t.TempDir()} {
			o := newServer(t, Options{Config: s.cfg, ConfigPath: "factory.yaml", Open: dir})
			w := ask(o, http.MethodGet, base(o)+"api/view?pack=@open", nil)
			if w.Code != http.StatusNotFound {
				t.Errorf("open %s = %d: %s", dir, w.Code, w.Body)
				continue
			}
			errorOf(t, w)
		}
	})
	t.Run("a graphs.dir that cannot be listed is 500", func(t *testing.T) {
		cfg := storeConfig(t)
		cfg.Graphs.Dir = filepath.Join(t.TempDir(), "nowhere")
		o := newServer(t, Options{Config: cfg, ConfigPath: "factory.yaml"})
		w := ask(o, http.MethodGet, base(o)+"api/store", nil)
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("= %d: %s", w.Code, w.Body)
		}
		errorOf(t, w)
		// The view lists the packs as well.
		if w := ask(o, http.MethodGet, base(o)+"api/view?pack=alpha", nil); w.Code != http.StatusInternalServerError {
			t.Errorf("view with no store = %d: %s", w.Code, w.Body)
		}
	})
}

// A name of the query is a name of the store, never a path: the server finds a folder from the store's entry.
func TestNamesAreNeverPaths(t *testing.T) {
	cfg := storeConfig(t)
	root := filepath.Dir(cfg.Graphs.Dir)
	// A pack and a realm beside the store's folders, which a path could reach.
	if err := os.CopyFS(filepath.Join(root, "outside"), os.DirFS(filepath.Join(root, "graphs", "alpha"))); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(filepath.Join(root, "outsiderealm"), os.DirFS(filepath.Join(root, "realms", "bare"))); err != nil {
		t.Fatal(err)
	}
	s := newServer(t, Options{Config: cfg, ConfigPath: "factory.yaml"})
	before := snapshot(t, root)
	query := func(pack, realm string) string {
		q := url.Values{"pack": {pack}}
		if realm != "" {
			q.Set("realm", realm)
		}
		return base(s) + "api/view?" + q.Encode()
	}
	for _, c := range []struct{ pack, realm string }{
		{"../outside", ""}, {"/etc", ""}, {"", ""}, {".", ""}, {"..", ""}, {"alpha/", ""}, {"alpha/../alpha", ""}, {"graphs/alpha", ""},
		{filepath.Join(root, "graphs", "alpha"), ""}, {"%2e%2e/outside", ""}, {"@open", ""}, {"@OPEN", ""}, {"alpha\x00", ""},
		{"alpha", "../outsiderealm"}, {"alpha", "/etc"}, {"alpha", "bare/../bare"}, {"alpha", "nowhere"}, {"alpha", filepath.Join(root, "realms", "bare")},
	} {
		w := ask(s, http.MethodGet, query(c.pack, c.realm), nil)
		if w.Code != http.StatusNotFound {
			t.Errorf("pack %q realm %q = %d, want 404: %s", c.pack, c.realm, w.Code, w.Body)
			continue
		}
		errorOf(t, w)
		if strings.Contains(w.Body.String(), "pack.yaml") && strings.Contains(w.Body.String(), "outside") {
			t.Errorf("the answer shows what is outside: %s", w.Body)
		}
	}
	for _, raw := range []string{"pack=alpha&pack=beta", "pack=alpha&realm=bare&realm=bare", "realm=bare", ""} {
		if w := ask(s, http.MethodGet, base(s)+"api/view?"+raw, nil); w.Code != http.StatusNotFound {
			t.Errorf("query %q = %d, want 404", raw, w.Code)
		}
	}
	if snapshot(t, root) != before {
		t.Error("a request changed a folder")
	}
	// The names of the store are the way in.
	viewAnswer(t, ask(s, http.MethodGet, query("alpha", ""), nil))
	if v := viewAnswer(t, ask(s, http.MethodGet, query("alpha", "bare"), nil)); v.Verdict.Machine != nil && v.Verdict.Realm != "bare" {
		t.Errorf("the preview realm is %q, want bare", v.Verdict.Realm)
	}
}

func TestOpenByFolder(t *testing.T) {
	cfg, cfgPath := factory(t, "planner", "implementer") // no graphs section
	dir := copyPack(t)
	s := newServer(t, Options{Config: cfg, ConfigPath: cfgPath, Open: dir})

	var st schema.GraphStore
	if err := json.Unmarshal(get(t, s, base(s)+"api/store").Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.GraphsDir != "" || len(st.Packs) != 0 || st.Packs == nil || st.Realms == nil {
		t.Errorf("store = %+v, want no graphs section and empty lists", st)
	}
	v := viewAnswer(t, ask(s, http.MethodGet, base(s)+"api/view?pack=@open", nil))
	if v.Pack.Name != "midgard-toy" || v.Pack.Dir != dir || !v.Verdict.Contract.OK || v.Verdict.Machine == nil || !v.Verdict.Machine.OK {
		t.Errorf("view = %+v, want the open pack, accepted", v)
	}
	if w := ask(s, http.MethodGet, base(s)+"api/view?pack=midgard-toy", nil); w.Code != http.StatusNotFound {
		t.Errorf("the open pack by its name = %d, want 404: it is not in the store", w.Code)
	}
	// With no folder, @open is no pack.
	n := newServer(t, Options{Config: cfg, ConfigPath: cfgPath})
	w := ask(n, http.MethodGet, base(n)+"api/view?pack=@open", nil)
	if w.Code != http.StatusNotFound {
		t.Errorf("@open with no folder = %d, want 404", w.Code)
	}
	errorOf(t, w)
}

const cspWant = "default-src 'none'; script-src %[1]s; style-src %[1]s; font-src %[1]s; img-src %[1]s; connect-src %[2]s; " +
	"base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

func TestPolicy(t *testing.T) {
	s, _ := storeServer(t)
	assets := "http://" + host + base(s) + "a/"
	api := "http://" + host + base(s) + "api/"

	w := get(t, s, base(s))
	if got, want := w.Header().Get("Content-Security-Policy"), strings.NewReplacer("%[1]s", assets, "%[2]s", api).Replace(cspWant); got != want {
		t.Errorf("the policy is\n%s\nwant\n%s", got, want)
	}
	if got := w.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Errorf("the page is served as %q", got)
	}
	// The policy names this server's address, whatever name the page was opened by.
	l := ask(s, http.MethodGet, base(s), map[string]string{"Host": "localhost:4321"})
	if csp := l.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "connect-src http://localhost:4321"+base(s)+"api/") {
		t.Errorf("the policy for localhost: %s", csp)
	}
	if strings.Contains(w.Header().Get("Content-Security-Policy"), "unsafe") {
		t.Error("the policy allows something unsafe")
	}
	page := w.Body.String()
	// The XML namespace of an inline icon names no address that is loaded.
	bare := strings.ReplaceAll(page, `xmlns="http://www.w3.org/2000/svg"`, "")
	for _, bad := range []string{"<style", "style=", "<iframe", "http://", "https://", s.key} {
		if strings.Contains(strings.ToLower(bare), bad) {
			t.Errorf("the page holds %q", bad)
		}
	}
	// The page as it is served loads only its own files, and holds no script, style or handler of its own.
	for _, f := range loadFaults(page, Assets()) {
		t.Error("the page: " + f)
	}
	for _, f := range inlineFaults(page) {
		t.Error("the page: " + f)
	}
	for _, want := range []string{"<!doctype html>", "<title>Ouroboric</title>"} {
		if !strings.Contains(strings.ToLower(page), strings.ToLower(want)) {
			t.Errorf("the page lacks %q", want)
		}
	}

	t.Run("every answer carries the four headers", func(t *testing.T) {
		for _, c := range []struct {
			method, target string
			header         map[string]string
		}{
			{"GET", base(s), nil}, {"GET", base(s) + "a/tokens.css", nil}, {"GET", base(s) + "api/store", nil},
			{"GET", base(s) + "api/view?pack=alpha", nil}, {"GET", base(s) + "api/view?pack=nowhere", nil}, {"GET", base(s) + "a/nothing", nil},
			{"GET", "/g/wrong/", nil}, {"GET", "/", nil}, {"POST", base(s), nil}, {"GET", base(s), map[string]string{"Host": "evil.example"}},
		} {
			w := ask(s, c.method, c.target, c.header)
			for k, v := range map[string]string{"X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer", "Cache-Control": "no-store", "Cross-Origin-Resource-Policy": "same-origin"} {
				if got := w.Header().Get(k); got != v {
					t.Errorf("%s %s (%d): %s = %q, want %q", c.method, c.target, w.Code, k, got, v)
				}
			}
		}
	})
	t.Run("the page cannot be framed or shared", func(t *testing.T) {
		for k, v := range map[string]string{"X-Frame-Options": "DENY", "Cross-Origin-Opener-Policy": "same-origin"} {
			if got := w.Header().Get(k); got != v {
				t.Errorf("%s = %q, want %q", k, got, v)
			}
		}
	})
	t.Run("an asset is served with its content type", func(t *testing.T) {
		for name, kind := range map[string]string{
			"tokens.css": "text/css", "fonts/Inter-Regular.woff2": "font/woff2", "logo/favicon.svg": "image/svg+xml", "logo/favicon.ico": "image/x-icon",
		} {
			w := get(t, s, base(s)+"a/"+name)
			if got := w.Header().Get("Content-Type"); !strings.HasPrefix(got, kind) {
				t.Errorf("%s is served as %q, want %s", name, got, kind)
			}
			want := read(t, name)
			if w.Body.String() != string(want) {
				t.Errorf("%s is not the embedded file", name)
			}
		}
		for ext, kind := range map[string]string{".css": "text/css", ".js": "text/javascript", ".woff2": "font/woff2", ".svg": "image/svg+xml", ".png": "image/png"} {
			if got := kindOf("x" + ext); !strings.HasPrefix(got, kind) {
				t.Errorf("kindOf(%s) = %q, want %s", ext, got, kind)
			}
		}
	})
	t.Run("page.html is not an asset, and nothing outside the files is", func(t *testing.T) {
		for _, name := range []string{"page.html", "./page.html", "fonts/../page.html", "fonts", "fonts/", "logo", "", "../page.html", "..", "nothing",
			"%2e%2e/page.html", "fonts/%2e%2e/page.html", "tokens.css/", "/tokens.css", "fonts//Inter-Regular.woff2", "..%2fpage.html", `fonts\..\page.html`, "fonts/Inter-Regular.woff2/.."} {
			target := base(s) + "a/" + name
			w := ask(s, http.MethodGet, target, nil)
			if w.Code != http.StatusNotFound {
				t.Errorf("GET %s = %d, want 404", target, w.Code)
			}
		}
		// The same with the path as a client could send it, with dots in it.
		raw := httptest.NewRequest(http.MethodGet, "http://"+host+base(s)+"a/%2e%2e/page.html", nil)
		w := httptest.NewRecorder()
		s.Handler(port).ServeHTTP(w, raw)
		if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "<main>") {
			t.Errorf("an escaped path = %d: %s", w.Code, w.Body)
		}
	})
}

// The store lists a pack with an error when realm.Load refuses it; the view still decides what a person sees.
func TestViewOfAPackTheStoreListsWithAnError(t *testing.T) {
	cfg := storeConfig(t)
	graphs := cfg.Graphs.Dir
	s := newServer(t, Options{Config: cfg, ConfigPath: "factory.yaml"})
	listed := func(name string) schema.GraphStorePack {
		t.Helper()
		var st schema.GraphStore
		if err := json.Unmarshal(get(t, s, base(s)+"api/store").Body.Bytes(), &st); err != nil {
			t.Fatal(err)
		}
		for _, p := range st.Packs {
			if p.Name == name {
				return p
			}
		}
		t.Fatalf("the store does not list %s", name)
		return schema.GraphStorePack{}
	}
	copyAlpha := func(name string) string {
		dir := filepath.Join(graphs, name)
		if err := os.CopyFS(dir, os.DirFS(filepath.Join(graphs, "alpha"))); err != nil {
			t.Fatal(err)
		}
		return dir
	}

	t.Run("a changed tracked file: the map, and a machine refusal", func(t *testing.T) {
		dir := copyAlpha("edited")
		editFile(t, dir, "pack.yaml", "name: alpha", "name: edited")
		gitIn(t, dir, "init", "-q")
		gitIn(t, dir, "add", "--", "pack.yaml", "graph.yaml")
		gitIn(t, dir, "commit", "-q", "-m", "pack")
		prependFile(t, dir, "graph.yaml", "# nobody committed this\n")
		_, loadErr := realm.Load(dir)
		if loadErr == nil {
			t.Fatal("realm.Load accepts a changed tracked file; the fixture is wrong")
		}
		if p := listed("edited"); p.Error == "" {
			t.Fatalf("the store lists the pack without an error: %+v", p)
		}
		v := viewAnswer(t, ask(s, http.MethodGet, base(s)+"api/view?pack=edited", nil))
		if !v.Verdict.Contract.OK || v.Verdict.Machine == nil || v.Verdict.Machine.OK || v.Verdict.Machine.Refusal != loadErr.Error() {
			t.Errorf("verdict = %+v, machine %+v; want contract ok, machine refused with %q", v.Verdict, v.Verdict.Machine, loadErr)
		}
		if len(v.Nodes) == 0 {
			t.Error("the view has no map")
		}
	})
	t.Run("a broken pack.yaml: 200, refused by the contract", func(t *testing.T) {
		if p := listed("broken"); p.Error == "" {
			t.Fatalf("the store lists broken without an error: %+v", p)
		}
		v := viewAnswer(t, ask(s, http.MethodGet, base(s)+"api/view?pack=broken", nil))
		if v.Verdict.Contract.OK || v.Verdict.Contract.Refusal == "" {
			t.Errorf("verdict = %+v, want a contract refusal", v.Verdict)
		}
	})
	t.Run("a graph file that is a link: 422 by name", func(t *testing.T) {
		dir := copyAlpha("linked")
		editFile(t, dir, "pack.yaml", "name: alpha", "name: linked")
		target := filepath.Join(t.TempDir(), "graph.yaml")
		if err := os.Rename(filepath.Join(dir, "graph.yaml"), target); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(dir, "graph.yaml")); err != nil {
			t.Fatal(err)
		}
		if p := listed("linked"); p.Error == "" {
			t.Fatalf("the store lists the pack without an error: %+v", p)
		}
		errorOf(t, ask(s, http.MethodGet, base(s)+"api/view?pack=linked", nil))
		if w := ask(s, http.MethodGet, base(s)+"api/view?pack=linked", nil); w.Code != http.StatusUnprocessableEntity {
			t.Errorf("= %d: %s", w.Code, w.Body)
		}
	})
	t.Run("a pack named otherwise than its folder: the folder's pack opens, under the pack's own name", func(t *testing.T) {
		dir := copyAlpha("folder")
		editFile(t, dir, "pack.yaml", "name: alpha", "name: inside")
		if p := listed("folder"); p.Error == "" || p.Dir != "" {
			t.Fatalf("the store lists %+v, want the folder's name and an error", p)
		}
		v := viewAnswer(t, ask(s, http.MethodGet, base(s)+"api/view?pack=folder", nil))
		if v.Pack.Name != "inside" || v.Pack.Dir != dir {
			t.Errorf("the view is of %+v, want the pack %q in %s", v.Pack, "inside", dir)
		}
		if w := ask(s, http.MethodGet, base(s)+"api/view?pack=inside", nil); w.Code != http.StatusNotFound {
			t.Errorf("by the pack's own name = %d, want 404: the store names it by its folder", w.Code)
		}
	})
}

// A folder of graphs.dir that is a link is never followed: the store lists it with an error, and a view of it is 422
// with that error, and holds nothing of what it points at.
func TestALinkedFolderOfGraphsDirIsNotFollowed(t *testing.T) {
	cfg := storeConfig(t)
	root := filepath.Dir(cfg.Graphs.Dir)
	const secretGraph, secretPack = "SECRET-GRAPH-TEXT-9f3a", "secret-pack-key-7c1d"
	outside := filepath.Join(root, "outside")
	if err := os.CopyFS(outside, os.DirFS(filepath.Join(cfg.Graphs.Dir, "alpha"))); err != nil {
		t.Fatal(err)
	}
	editFile(t, outside, "graph.yaml", "nodes:", "# "+secretGraph+"\nnodes:")
	notPack := filepath.Join(root, "notapack")
	if err := os.MkdirAll(notPack, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(notPack, "pack.yaml"), []byte(secretPack+": yes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"linkdir": outside, "linkbad": notPack} {
		if err := os.Symlink(target, filepath.Join(cfg.Graphs.Dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	s := newServer(t, Options{Config: cfg, ConfigPath: "factory.yaml"})
	var st schema.GraphStore
	storeAnswer := get(t, s, base(s)+"api/store")
	if err := json.Unmarshal(storeAnswer.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"linkdir", "linkbad"} {
		var listed *schema.GraphStorePack
		for i := range st.Packs {
			if st.Packs[i].Name == name {
				listed = &st.Packs[i]
			}
		}
		if listed == nil || listed.Error == "" {
			t.Fatalf("the store lists %s as %+v, want an error", name, listed)
		}
		w := ask(s, http.MethodGet, base(s)+"api/view?pack="+name, nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Errorf("view of the link %s = %d, want 422: %s", name, w.Code, w.Body)
			continue
		}
		if got := errorOf(t, w); got != listed.Error {
			t.Errorf("view of %s says %q, want the store's words %q", name, got, listed.Error)
		}
	}
	for name, w := range map[string]*httptest.ResponseRecorder{"store": storeAnswer, "linkdir": ask(s, http.MethodGet, base(s)+"api/view?pack=linkdir", nil),
		"linkbad": ask(s, http.MethodGet, base(s)+"api/view?pack=linkbad", nil)} {
		if strings.Contains(w.Body.String(), secretGraph) || strings.Contains(w.Body.String(), secretPack) {
			t.Errorf("the %s answer holds what a link points at: %s", name, w.Body)
		}
	}
}

// A view lists only what it needs.
func TestAViewListsOnlyWhatItNeeds(t *testing.T) {
	t.Run("@open lists no packs and no realms", func(t *testing.T) {
		cfg := storeConfig(t)
		cfg.Graphs.Dir = filepath.Join(t.TempDir(), "nowhere")
		cfg.Realms.Dir = filepath.Join(t.TempDir(), "nowhere")
		o := newServer(t, Options{Config: cfg, ConfigPath: "factory.yaml", Open: copyPack(t)})
		viewAnswer(t, ask(o, http.MethodGet, base(o)+"api/view?pack=@open", nil))
	})
	t.Run("a named pack with no realm lists no realms", func(t *testing.T) {
		cfg := storeConfig(t)
		cfg.Realms.Dir = filepath.Join(t.TempDir(), "nowhere")
		s := newServer(t, Options{Config: cfg, ConfigPath: "factory.yaml"})
		viewAnswer(t, ask(s, http.MethodGet, base(s)+"api/view?pack=alpha", nil))
		w := ask(s, http.MethodGet, base(s)+"api/view?pack=alpha&realm=bare", nil)
		if w.Code != http.StatusInternalServerError {
			t.Errorf("with a realm and no realms.dir = %d, want 500: %s", w.Code, w.Body)
		}
		errorOf(t, w)
	})
	t.Run("a realm is asked of an @open view too", func(t *testing.T) {
		cfg := storeConfig(t)
		o := newServer(t, Options{Config: cfg, ConfigPath: "factory.yaml", Open: copyPack(t)})
		if v := viewAnswer(t, ask(o, http.MethodGet, base(o)+"api/view?pack=@open&realm=bare", nil)); v.Verdict.Machine != nil && v.Verdict.Realm != "bare" {
			t.Errorf("the preview is %q", v.Verdict.Realm)
		}
	})
}

// A document that does not validate is a 500 with the validation error, not a wrong document.
func TestAnInvalidDocumentIsA500(t *testing.T) {
	for _, c := range []schema.Contract{schema.ContractGraphView, schema.ContractGraphStore} {
		w := httptest.NewRecorder()
		answerValid(w, c, map[string]string{"nope": "x"})
		if w.Code != http.StatusInternalServerError {
			t.Errorf("%s: = %d, want 500", c, w.Code)
		}
		errorOf(t, w)
	}
}

// The server changes no file, and git's own index is one: a plain git status refreshes the index and writes it back,
// taking index.lock. realm.Load asks git for the pack's state with --no-optional-locks, so a request leaves the index
// as it was, even when a tracked file's time is new.
func TestARequestLeavesTheGitIndexAlone(t *testing.T) {
	cfg, cfgPath := factory(t, "planner", "implementer")
	dir := copyPack(t)
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "add", "--", "pack.yaml", "graph.yaml", "prompts", "templates")
	gitIn(t, dir, "commit", "-q", "-m", "pack")
	cfg.Graphs = &schema.Graphs{Dir: filepath.Dir(dir)} // the store lists the pack, so it loads it
	s := newServer(t, Options{Config: cfg, ConfigPath: cfgPath, Open: dir})
	indexHash := func() string {
		b, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(b)
		return hex.EncodeToString(sum[:])
	}
	for _, route := range []string{"api/store", "api/view?pack=@open"} {
		// A newer time on a tracked file gives git an entry to refresh.
		later := time.Now().Add(time.Hour)
		if err := os.Chtimes(filepath.Join(dir, "graph.yaml"), later, later); err != nil {
			t.Fatal(err)
		}
		before := indexHash()
		get(t, s, base(s)+route)
		if after := indexHash(); after != before {
			t.Errorf("GET %s changed .git/index", route)
		}
	}
}

// promptServer is the pack of the graph editor's model tests, with every kind of node, copied into the graphs.dir of a
// store copy, and the server over it. dir is the pack's folder, realms the realms.dir of the store.
func promptServer(t *testing.T) (s *Server, dir, realms string) {
	t.Helper()
	cfg := storeConfig(t)
	dir = filepath.Join(cfg.Graphs.Dir, "all-kinds")
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("..", "graphmap", "testdata", "all-kinds"))); err != nil {
		t.Fatal(err)
	}
	return newServer(t, Options{Config: cfg, ConfigPath: "factory.yaml"}), dir, cfg.Realms.Dir
}

func fileText(t *testing.T, parts ...string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(parts...))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func promptRoute(s *Server, q url.Values) string { return base(s) + "api/prompt?" + q.Encode() }

func TestPromptOfANode(t *testing.T) {
	s, dir, _ := promptServer(t)
	for node, file := range map[string]string{
		"design":      "prompts/design.md",
		"conformance": "prompts/conformance.md",
		"screen":      "prompts/screen.md", // in the body of a fanout
		"plan":        "prompts/plan.md",
	} {
		w := get(t, s, promptRoute(s, url.Values{"pack": {"all-kinds"}, "node": {node}}))
		if got, want := w.Body.String(), fileText(t, dir, file); got != want {
			t.Errorf("%s: body = %q, want the bytes of %s", node, got, file)
		}
		if ct := w.Header().Get("Content-Type"); ct != "text/plain; charset=utf-8" {
			t.Errorf("%s: Content-Type = %q", node, ct)
		}
		for k, v := range map[string]string{"X-Content-Type-Options": "nosniff", "Cache-Control": "no-store",
			"Referrer-Policy": "no-referrer", "Cross-Origin-Resource-Policy": "same-origin"} {
			if got := w.Header().Get(k); got != v {
				t.Errorf("%s: %s = %q, want %q", node, k, got, v)
			}
		}
	}
	// A node with a prompt of its own ignores the realm, and a realm the store lacks is still 404.
	w := get(t, s, promptRoute(s, url.Values{"pack": {"all-kinds"}, "node": {"design"}, "realm": {"lint-unit"}}))
	if w.Body.String() != fileText(t, dir, "prompts/design.md") {
		t.Errorf("a node with a prompt of its own took the realm's: %q", w.Body)
	}
	if w := ask(s, http.MethodGet, promptRoute(s, url.Values{"pack": {"all-kinds"}, "node": {"design"}, "realm": {"nowhere"}}), nil); w.Code != http.StatusNotFound {
		t.Errorf("a realm the store lacks = %d, want 404", w.Code)
	}
	// @open is a pack too.
	cfg := storeConfig(t)
	o := newServer(t, Options{Config: cfg, ConfigPath: "factory.yaml", Open: dir})
	if got := get(t, o, promptRoute(o, url.Values{"pack": {"@open"}, "node": {"plan"}})).Body.String(); got != fileText(t, dir, "prompts/plan.md") {
		t.Errorf("@open: body = %q", got)
	}
}

func TestPromptOfAReviewer(t *testing.T) {
	s, dir, _ := promptServer(t)
	for node, file := range map[string]string{
		"implement-spec-compliance": "prompts/reviewer-spec.md",
		"implement-quality":         "prompts/reviewer-quality.md",
	} {
		w := get(t, s, promptRoute(s, url.Values{"pack": {"all-kinds"}, "node": {node}}))
		if got, want := w.Body.String(), fileText(t, dir, file); got != want {
			t.Errorf("%s: body = %q, want the bytes of %s", node, got, file)
		}
	}
	for _, node := range []string{"implement-", "implement-nobody", "spec-compliance", "implement-spec", "design-quality"} {
		if w := ask(s, http.MethodGet, promptRoute(s, url.Values{"pack": {"all-kinds"}, "node": {node}}), nil); w.Code != http.StatusNotFound {
			t.Errorf("node %q = %d, want 404", node, w.Code)
		}
	}
}

func TestPromptOfALeafLoopNeedsARealm(t *testing.T) {
	s, _, realms := promptServer(t)
	w := get(t, s, promptRoute(s, url.Values{"pack": {"all-kinds"}, "node": {"implement"}, "realm": {"lint-unit"}}))
	if got, want := w.Body.String(), fileText(t, realms, "lint-unit", "prompts", "implementer.md"); got != want {
		t.Errorf("body = %q, want the realm's implementer prompt %q", got, want)
	}
	if ct := w.Header().Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	for name, q := range map[string]url.Values{
		"no realm":                {"pack": {"all-kinds"}, "node": {"implement"}},
		"an empty realm":          {"pack": {"all-kinds"}, "node": {"implement"}, "realm": {""}},
		"a realm the store lacks": {"pack": {"all-kinds"}, "node": {"implement"}, "realm": {"nowhere"}},
		"a realm with no leaf":    {"pack": {"all-kinds"}, "node": {"implement"}, "realm": {"bare"}},
		"two realms":              {"pack": {"all-kinds"}, "node": {"implement"}, "realm": {"lint-unit", "lint-unit"}},
	} {
		w := ask(s, http.MethodGet, promptRoute(s, q), nil)
		if w.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404: %s", name, w.Code, w.Body)
			continue
		}
		errorOf(t, w)
	}
}

func TestPromptRefusals(t *testing.T) {
	s, dir, _ := promptServer(t)
	q := func(kv ...string) string {
		v := url.Values{}
		for i := 0; i < len(kv); i += 2 {
			v.Add(kv[i], kv[i+1])
		}
		return promptRoute(s, v)
	}
	t.Run("404 with the error", func(t *testing.T) {
		for name, target := range map[string]string{
			"no pack":                q("node", "design"),
			"no node":                q("pack", "all-kinds"),
			"nothing":                q(),
			"two packs":              q("pack", "all-kinds", "pack", "alpha", "node", "design"),
			"two nodes":              q("pack", "all-kinds", "node", "design", "node", "plan"),
			"a pack the store lacks": q("pack", "nowhere", "node", "design"),
			"@open, none open":       q("pack", "@open", "node", "design"),
			"a node the graph lacks": q("pack", "all-kinds", "node", "nowhere"),
			"a node with no prompt":  q("pack", "all-kinds", "node", "prepare"),
			"a gate":                 q("pack", "all-kinds", "node", "design-gate"),
			"a path as node":         q("pack", "all-kinds", "node", "../all-kinds/prompts/design.md"),
			"a prompt file as node":  q("pack", "all-kinds", "node", "prompts/design.md"),
			"a path as pack":         q("pack", "../graphs/all-kinds", "node", "design"),
			"a pack that is refused": q("pack", "broken", "node", "design"),
		} {
			w := ask(s, http.MethodGet, target, nil)
			if w.Code != http.StatusNotFound {
				t.Errorf("%s = %d, want 404: %s", name, w.Code, w.Body)
				continue
			}
			errorOf(t, w)
		}
	})
	t.Run("a graph the contract refuses has no nodes", func(t *testing.T) {
		editFile(t, dir, "graph.yaml", "kind: grade", "kind: nonsense")
		w := ask(s, http.MethodGet, q("pack", "all-kinds", "node", "design"), nil)
		if w.Code != http.StatusNotFound {
			t.Fatalf("= %d, want 404: %s", w.Code, w.Body)
		}
		if !strings.Contains(errorOf(t, w), "graph.yaml") || !strings.Contains(w.Body.String(), "kind") {
			t.Errorf("the error is not the contract's: %s", w.Body)
		}
	})
	t.Run("only GET", func(t *testing.T) {
		for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodHead, http.MethodOptions} {
			w := ask(s, m, q("pack", "all-kinds", "node", "design"), nil)
			if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != http.MethodGet {
				t.Errorf("%s = %d (Allow %q), want 405 and GET", m, w.Code, w.Header().Get("Allow"))
			}
		}
	})
	t.Run("host and key", func(t *testing.T) {
		target := q("pack", "all-kinds", "node", "design")
		if w := ask(s, http.MethodGet, target, map[string]string{"Host": "evil.example"}); w.Code != http.StatusForbidden || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("another host = %d, want 403 with the headers", w.Code)
		}
		wrong := strings.Replace(target, s.key, strings.Repeat("0", len(s.key)), 1)
		if w := ask(s, http.MethodGet, wrong, nil); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "all-kinds") {
			t.Errorf("another key = %d: %s", w.Code, w.Body)
		}
	})
	t.Run("a linked entry of graphs.dir is 422", func(t *testing.T) {
		cfg := s.cfg
		if err := os.Symlink(dir, filepath.Join(cfg.Graphs.Dir, "linkdir")); err != nil {
			t.Fatal(err)
		}
		w := ask(s, http.MethodGet, q("pack", "linkdir", "node", "design"), nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("= %d, want 422: %s", w.Code, w.Body)
		}
		errorOf(t, w)
	})
}

// A prompt that is a link, a folder, behind a link, or too large is 422, and nothing behind a link is read.
func TestPromptNeverReadsBehindALink(t *testing.T) {
	const secret = "SECRET-PROMPT-TEXT-4be1"
	s, dir, realms := promptServer(t)
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.MkdirAll(filepath.Join(outside, "prompts"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"secret.md", "prompts/design.md"} {
		if err := os.WriteFile(filepath.Join(outside, f), []byte(secret), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	replace := func(root, file string, make func(path string)) {
		t.Helper()
		p := filepath.Join(root, file)
		if err := os.RemoveAll(p); err != nil {
			t.Fatal(err)
		}
		make(p)
	}
	link := func(target string) func(string) {
		return func(p string) {
			if err := os.Symlink(target, p); err != nil {
				t.Fatal(err)
			}
		}
	}
	refused := func(t *testing.T, node, realmName string) string {
		t.Helper()
		v := url.Values{"pack": {"all-kinds"}, "node": {node}}
		if realmName != "" {
			v.Set("realm", realmName)
		}
		w := ask(s, http.MethodGet, promptRoute(s, v), nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s = %d, want 422: %s", node, w.Code, w.Body)
		}
		if strings.Contains(w.Body.String(), secret) {
			t.Fatalf("the answer holds what the link points at: %s", w.Body)
		}
		return errorOf(t, w)
	}
	t.Run("the file is a link", func(t *testing.T) {
		replace(dir, "prompts/design.md", link(filepath.Join(outside, "secret.md")))
		refused(t, "design", "")
	})
	t.Run("the file is a link to a file of the pack", func(t *testing.T) {
		replace(dir, "prompts/plan.md", link(filepath.Join(dir, "prompts", "design.md")))
		refused(t, "plan", "")
	})
	t.Run("a folder of the path is a link", func(t *testing.T) {
		replace(dir, "prompts", link(filepath.Join(outside, "prompts")))
		for _, node := range []string{"design", "implement-quality"} {
			if got := refused(t, node, ""); got != filepath.Join(dir, "prompts")+" is a symbolic link: the graph editor reads only a regular file of the pack" {
				t.Errorf("%s: the error is %q", node, got)
			}
		}
	})
	t.Run("a folder of the path is a link to a folder of the pack", func(t *testing.T) {
		replace(dir, "prompts", func(string) {})
		if err := os.CopyFS(filepath.Join(dir, "real"), os.DirFS(filepath.Join("..", "graphmap", "testdata", "all-kinds", "prompts"))); err != nil {
			t.Fatal(err)
		}
		link("real")(filepath.Join(dir, "prompts"))
		if got := refused(t, "design", ""); got != filepath.Join(dir, "prompts")+" is a symbolic link: the graph editor reads only a regular file of the pack" {
			t.Errorf("the error is %q", got)
		}
	})
	t.Run("a part of the path is a file", func(t *testing.T) {
		replace(dir, "prompts", func(p string) {
			if err := os.WriteFile(p, []byte("not a folder"), 0o644); err != nil {
				t.Fatal(err)
			}
		})
		if got := refused(t, "design", ""); got != filepath.Join(dir, "prompts")+" is not a folder" {
			t.Errorf("the error is %q", got)
		}
	})
	t.Run("the file is a folder", func(t *testing.T) {
		replace(dir, "prompts", func(p string) {})
		if err := os.MkdirAll(filepath.Join(dir, "prompts", "design.md"), 0o755); err != nil {
			t.Fatal(err)
		}
		refused(t, "design", "")
	})
	t.Run("the file is over 1 MiB", func(t *testing.T) {
		replace(dir, "prompts/screen.md", func(p string) {
			if err := os.WriteFile(p, make([]byte, graphmap.MaxGraph+1), 0o644); err != nil {
				t.Fatal(err)
			}
		})
		refused(t, "screen", "")
		replace(dir, "prompts/outline.md", func(p string) {
			if err := os.WriteFile(p, make([]byte, graphmap.MaxGraph), 0o644); err != nil {
				t.Fatal(err)
			}
		})
		if w := get(t, s, promptRoute(s, url.Values{"pack": {"all-kinds"}, "node": {"outline"}})); w.Body.Len() != graphmap.MaxGraph {
			t.Errorf("a file of exactly 1 MiB: %d bytes served", w.Body.Len())
		}
	})
	t.Run("the realm's implementer is over 1 MiB", func(t *testing.T) {
		replace(filepath.Join(realms, "lint-unit"), "prompts/implementer.md", func(p string) {
			if err := os.WriteFile(p, make([]byte, graphmap.MaxGraph+1), 0o644); err != nil {
				t.Fatal(err)
			}
		})
		refused(t, "implement", "lint-unit")
	})
	// Gungnir refuses a realm whose implementer is not a regular file, so the store does not hold it: 404, nothing read.
	t.Run("the realm's implementer is a folder", func(t *testing.T) {
		replace(filepath.Join(realms, "lint-unit"), "prompts/implementer.md", func(p string) {
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(p, "x.md"), []byte(secret), 0o644); err != nil {
				t.Fatal(err)
			}
		})
		w := ask(s, http.MethodGet, promptRoute(s, url.Values{"pack": {"all-kinds"}, "node": {"implement"}, "realm": {"lint-unit"}}), nil)
		if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), secret) {
			t.Errorf("= %d: %s, want 404 that holds nothing of the folder", w.Code, w.Body)
		}
	})
	t.Run("the realm's implementer is a link", func(t *testing.T) {
		replace(filepath.Join(realms, "lint-unit"), "prompts/implementer.md", link(filepath.Join(outside, "secret.md")))
		w := ask(s, http.MethodGet, promptRoute(s, url.Values{"pack": {"all-kinds"}, "node": {"implement"}, "realm": {"lint-unit"}}), nil)
		if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), secret) {
			t.Errorf("= %d: %s, want 404 that holds nothing behind the link", w.Code, w.Body)
		}
	})
}

// askWithin makes a request and fails the test when the handler does not answer within a few seconds, as it does
// when it waits on a file that no one writes to.
func askWithin(t *testing.T, s *Server, target string) *httptest.ResponseRecorder {
	t.Helper()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- ask(s, http.MethodGet, target, nil) }()
	select {
	case w := <-done:
		return w
	case <-time.After(5 * time.Second):
		t.Fatalf("%s: no answer in 5s: the server waits on a file", target)
		return nil
	}
}

// A request for the prompt of one node opens no other file of the pack but the graph: a prompt of another node that is
// a link to a named pipe, which blocks whoever opens it to read, does not stop the answer.
func TestPromptOpensNoOtherPrompt(t *testing.T) {
	s, dir, _ := promptServer(t)
	fifo := filepath.Join(t.TempDir(), "pipe")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("no named pipe here: %v", err)
	}
	// A reader that was left waiting on the pipe is let go when the test ends.
	t.Cleanup(func() {
		if f, err := os.OpenFile(fifo, os.O_RDWR, 0); err == nil {
			f.Close()
		}
	})
	if err := os.Remove(filepath.Join(dir, "prompts", "design.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(fifo, filepath.Join(dir, "prompts", "design.md")); err != nil {
		t.Fatal(err)
	}
	w := askWithin(t, s, promptRoute(s, url.Values{"pack": {"all-kinds"}, "node": {"plan"}}))
	if w.Code != http.StatusOK || w.Body.String() != fileText(t, dir, "prompts/plan.md") {
		t.Errorf("plan = %d: %q, want its own prompt", w.Code, w.Body)
	}
	if w := askWithin(t, s, promptRoute(s, url.Values{"pack": {"all-kinds"}, "node": {"design"}})); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("design, a link to a pipe = %d, want 422: %s", w.Code, w.Body)
	}
}

// A graph the contract accepts and the model does not map (a merge key) still gives its prompts: a run would.
func TestPromptOfAGraphTheModelDoesNotMap(t *testing.T) {
	cfg := storeConfig(t)
	dir := filepath.Join(cfg.Graphs.Dir, "merged")
	files := map[string]string{
		"pack.yaml":         "name: merged\nversion: 0.1.0\ngraph: graph.yaml\n",
		"prompts/design.md": "Design it.\n",
		"graph.yaml": `name: merged
version: 0.1.0
schema: 2
nodes:
  - &base
    id: a
    kind: agent
    role: planner
    prompt: prompts/design.md
    scratch: true
    input: [brief, rejection]
    output: ygg.design/v1
  - <<: *base
    id: b
`,
	}
	for name, text := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := newServer(t, Options{Config: cfg, ConfigPath: "factory.yaml"})
	if w := ask(s, http.MethodGet, base(s)+"api/view?pack=merged", nil); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("the view of the pack = %d, want 422 (the model does not map it): %s", w.Code, w.Body)
	}
	for _, node := range []string{"a", "b"} {
		w := get(t, s, promptRoute(s, url.Values{"pack": {"merged"}, "node": {node}}))
		if w.Body.String() != "Design it.\n" {
			t.Errorf("%s: body = %q", node, w.Body)
		}
	}
}

// A prompt that is not there is 422 in words a person reads: the node, and the path as the graph writes it.
func TestPromptThatIsMissing(t *testing.T) {
	s, dir, _ := promptServer(t)
	for _, f := range []string{"prompts/plan.md", "prompts/reviewer-quality.md"} {
		if err := os.Remove(filepath.Join(dir, f)); err != nil {
			t.Fatal(err)
		}
	}
	for node, want := range map[string][]string{
		"plan":              {"plan", "prompts/plan.md"},
		"implement-quality": {"implement-quality", "prompts/reviewer-quality.md"},
	} {
		w := ask(s, http.MethodGet, promptRoute(s, url.Values{"pack": {"all-kinds"}, "node": {node}}), nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s = %d, want 422: %s", node, w.Code, w.Body)
			continue
		}
		got := errorOf(t, w)
		for _, part := range want {
			if !strings.Contains(got, part) {
				t.Errorf("%s: the error %q lacks %q", node, got, part)
			}
		}
		if strings.Contains(got, "statat") || strings.Contains(got, "no such file") || strings.Contains(got, dir) {
			t.Errorf("%s: the error is in the words of a system call or holds the folder: %q", node, got)
		}
	}
}
