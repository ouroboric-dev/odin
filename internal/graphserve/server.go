package graphserve

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/runview"
)

// Options are what the graph editor's server reads from.
type Options struct {
	Config     *schema.Factory // parsed factory.yaml
	ConfigPath string
	Open       string      // the folder of a pack named by path, or empty
	Project    string      // the project whose runs the run routes read, absolute; empty: no project
	Work       string      // the operator's work folder, whose runs/ holds the project's runs in copies; empty: none
	Start      Starter     // starts the process of an answer; empty: this executable (write.go)
	Output     OutputSink  // opens the file that process prints to; empty: the null device
	Probe      EngineProbe // reports whether the engine answers; empty: no check (write.go)
	// Credentials holds the environment a started process gets (write.go); nil: this process's. The caller closes it.
	Credentials *credentials.Holder
}

// Server serves the graph editor: its page, the page's files and the routes that read, all under a key that is new
// for every server and that only the operator is told. Two routes write, and only by starting a process: api/approve
// and api/reject (write.go). Every other route is a GET that reads.
//
// A request names a pack or a realm by a name the store lists, or the open folder as @open. The server finds the
// folder from the store's own entry, never from the name of the request, and reads it again for every request. A
// request names a run of the project by its id (runs.go).
type Server struct {
	cfg     *schema.Factory
	path    string
	open    string
	project string
	work    string
	runs    *runview.Reader // what the run routes read of each run, kept for the next request
	key     string

	start       Starter
	credentials *credentials.Holder
	output      OutputSink
	engine      string // the engine from Config.Sandbox, or empty when there is none
	probe       EngineProbe
	answers     *answers // the runs being answered, shared with every server of a dashboard (dashboard.go)
}

// answers are the runs with an answer's process started and not ended, by run folder: two projects can hold a run of
// one id, and an answer to one never holds up the other.
type answers struct {
	mu      sync.Mutex
	running map[string]bool
}

// NewServer makes a server with a key of its own: 16 random bytes in hex.
func NewServer(o Options) (*Server, error) {
	if o.Config == nil {
		return nil, errors.New("the graph editor needs the parsed factory.yaml")
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	srv := &Server{cfg: o.Config, path: o.ConfigPath, open: o.Open, project: o.Project, work: o.Work, runs: runview.NewReader(16),
		key: hex.EncodeToString(b), start: o.Start, output: o.Output, probe: o.Probe, credentials: o.Credentials, answers: &answers{running: map[string]bool{}}}
	if o.Config.Sandbox != nil {
		srv.engine = o.Config.Sandbox.Engine
	}
	if srv.start == nil {
		srv.start = startYgg
	}
	return srv, nil
}

// openName is the name of the pack the command named by folder.
const openName = "@open"

// kinds are the content types of the page's files, by extension.
var kinds = map[string]string{
	".css": "text/css; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".woff2": "font/woff2", ".svg": "image/svg+xml",
	".png": "image/png", ".ico": "image/x-icon", ".md": "text/plain; charset=utf-8",
}

// kindOf is the content type a file of the page is served as.
func kindOf(name string) string {
	if k, ok := kinds[strings.ToLower(path.Ext(name))]; ok {
		return k
	}
	return "application/octet-stream"
}

// Handler answers requests for the graph editor, on the port the server listens on.
func (s *Server) Handler(port int) http.Handler {
	assets := Assets()
	return guard(port, s.key, func(w http.ResponseWriter, r *http.Request, rest string) {
		switch {
		case rest == "":
			if allow(w, r, http.MethodGet) {
				servePage(w, "runpage/page.html", r.Host, keyPath(s.key))
			}
		case strings.HasPrefix(rest, "a/"):
			if allow(w, r, http.MethodGet) {
				serveAsset(w, r, assets, strings.TrimPrefix(rest, "a/"))
			}
		case rest == "api/store":
			if allow(w, r, http.MethodGet) {
				s.serveStore(w)
			}
		case rest == "api/view":
			if allow(w, r, http.MethodGet) {
				s.serveView(w, r)
			}
		case rest == "api/prompt":
			if allow(w, r, http.MethodGet) {
				s.servePrompt(w, r)
			}
		case rest == "api/runs":
			if allow(w, r, http.MethodGet) {
				s.serveRuns(w)
			}
		case rest == "api/run":
			if allow(w, r, http.MethodGet) {
				s.serveRun(w, r)
			}
		case rest == "api/approve":
			if allow(w, r, http.MethodPost) {
				s.serveAnswer(w, r, "approve")
			}
		case rest == "api/reject":
			if allow(w, r, http.MethodPost) {
				s.serveAnswer(w, r, "reject")
			}
		default:
			http.NotFound(w, r)
		}
	})
}

// keyPath is the path every route of a server of key starts with.
func keyPath(key string) string { return "/g/" + key + "/" }

// guard sets the headers of every answer, refuses a Host that is not a name of this server on port (403) and a path
// that does not start with /g/<key>/ (404, as any unknown path), and gives route the rest of the path.
func guard(port int, key string, route func(w http.ResponseWriter, r *http.Request, rest string)) http.Handler {
	hosts := []string{fmt.Sprintf("127.0.0.1:%d", port), fmt.Sprintf("localhost:%d", port)}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		// A web page elsewhere can point a name of its own at this address: only this server's names are answered.
		if r.Host != hosts[0] && r.Host != hosts[1] {
			http.Error(w, "not a name of this server", http.StatusForbidden)
			return
		}
		parts := strings.SplitN(r.URL.Path, "/", 4) // "", g, a key, the rest
		if len(parts) != 4 || parts[1] != "g" || !same(parts[2], key) {
			http.NotFound(w, r)
			return
		}
		route(w, r, parts[3])
	})
}

// same compares a key of a request with the server's, in constant time.
func same(got, want string) bool { return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1 }

// allow refuses any method but method. No answer allows another origin anything.
func allow(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method == method {
		return true
	}
	w.Header().Set("Allow", method)
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	return false
}

func answer(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, err error) {
	answer(w, code, map[string]string{"error": err.Error()})
}

// answerValid answers 200 with a document of a contract, after checking it against the contract: a document that does
// not validate is a 500 with the validation error, not a wrong document.
func answerValid(w http.ResponseWriter, c schema.Contract, v any) {
	raw, err := json.Marshal(v)
	if err == nil {
		err = schema.Validate(c, raw)
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, fmt.Errorf("the answer does not validate against %s: %w", c, err))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(append(raw, '\n'))
}

// servePage serves file, a page of pageFS, with a policy that lets it run its own script and read its own files and
// routes, and nothing else. base is the path the page is served at, which its files (a/) and routes (api/) are under:
// /g/<key>/ for the graph editor and the dashboard's landing page, /g/<key>/<workspace>/runs/ for a workspace of the
// dashboard.
func servePage(w http.ResponseWriter, file, host, base string) {
	page, err := fs.ReadFile(pageFS, file)
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	at := "http://" + host + base + "a/"
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; script-src "+at+"; style-src "+at+"; font-src "+at+"; img-src "+at+
		"; connect-src http://"+host+base+"api/; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	w.Write(page)
}

// serveAsset gives one file of the page's files: a name of the embedded files, as fs.ValidPath takes it, that is a
// regular file. Nothing else, page.html included, is a file.
func serveAsset(w http.ResponseWriter, r *http.Request, assets fs.FS, name string) {
	if !fs.ValidPath(name) || name == "." {
		http.NotFound(w, r)
		return
	}
	if info, err := fs.Stat(assets, name); err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(assets, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", kindOf(name))
	w.Write(data)
}

func (s *Server) serveStore(w http.ResponseWriter) {
	st, err := Store(s.cfg)
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	answerValid(w, schema.ContractGraphStore, st)
}

// serveView gives the view of one pack. Its folder comes from the store's own entry for the name, listed again for
// this request, or is the open folder. With run, it is the pack the run pinned (serveRunPack).
func (s *Server) serveView(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if _, ok := q["run"]; ok {
		s.serveRunPack(w, q)
		return
	}
	names, previews := q["pack"], q["realm"]
	if len(names) != 1 || len(previews) > 1 {
		fail(w, http.StatusNotFound, errors.New("name one pack, and at most one realm"))
		return
	}
	dir, code, err := s.packDir(names[0])
	if err != nil {
		fail(w, code, err)
		return
	}
	var preview *realm.Realm
	if len(previews) == 1 && previews[0] != "" {
		if preview, code, err = s.previewRealm(previews[0]); err != nil {
			fail(w, code, err)
			return
		}
	}
	v, err := View(s.cfg, s.path, dir, preview)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		fail(w, http.StatusNotFound, err)
	case err != nil:
		fail(w, http.StatusUnprocessableEntity, err)
	default:
		answerValid(w, schema.ContractGraphView, v)
	}
}

// packDir is the folder of the pack called name, and the status of the error when there is none. @open is the open
// folder, which the operator named, and lists nothing. Any other name is compared with the names of the store's
// packs, listed again for this request, with an error or without: a pack the store lists with an error (a changed
// tracked file, a pack.yaml that does not load) is still one a person opens, and View decides. The folder is the
// entry's dir, else graphs.dir joined with the entry's own name, which Store takes from the folder's entry: the
// request's value is never joined to a path. That folder must be a real folder of graphs.dir: a link is not followed
// (it could lead out), and is refused in the words the store lists for it.
func (s *Server) packDir(name string) (string, int, error) {
	if name == openName {
		if s.open == "" {
			return "", http.StatusNotFound, errors.New("no pack was opened by folder")
		}
		return s.open, 0, nil
	}
	if s.cfg.Graphs == nil {
		return "", http.StatusNotFound, fmt.Errorf("the store has no pack called %q", name)
	}
	packs, err := listPacks(s.cfg.Graphs.Dir)
	if err != nil {
		return "", http.StatusInternalServerError, err
	}
	for _, p := range packs {
		if p.Name != name {
			continue
		}
		dir := p.Dir
		if dir == "" {
			dir = filepath.Join(s.cfg.Graphs.Dir, p.Name)
		}
		info, err := os.Lstat(dir)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return "", http.StatusNotFound, err
		case err != nil:
			return "", http.StatusUnprocessableEntity, err
		case info.Mode()&fs.ModeSymlink != 0:
			if p.Error != "" {
				return "", http.StatusUnprocessableEntity, errors.New(p.Error)
			}
			return "", http.StatusUnprocessableEntity, fmt.Errorf("%s is a symlink; a link could lead out of graphs.dir", dir)
		case !info.IsDir():
			return "", http.StatusUnprocessableEntity, fmt.Errorf("%s is not a folder", dir)
		}
		return dir, 0, nil
	}
	return "", http.StatusNotFound, fmt.Errorf("the store has no pack called %q", name)
}

// previewRealm loads the realm the store lists under name: realms.dir joined with the entry's own name, which is its
// folder's name (listRealms keeps only a realm of its folder's name). A realm that loads under another name by now is 404.
func (s *Server) previewRealm(name string) (*realm.Realm, int, error) {
	if s.cfg.Realms == nil {
		return nil, http.StatusNotFound, fmt.Errorf("the store has no realm called %q", name)
	}
	realms, err := listRealms(s.cfg.Realms.Dir)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	for _, r := range realms {
		if r.Name != name {
			continue
		}
		loaded, err := realm.Load(filepath.Join(s.cfg.Realms.Dir, r.Name))
		if err != nil {
			return nil, http.StatusNotFound, err
		}
		if loaded.Name != r.Name {
			return nil, http.StatusNotFound, fmt.Errorf("the store has no realm called %q", name)
		}
		return loaded, 0, nil
	}
	return nil, http.StatusNotFound, fmt.Errorf("the store has no realm called %q", name)
}

// Serve listens on 127.0.0.1, on port or on a free one for 0, tells ready the address of the page, which holds its key,
// and serves until ctx ends.
func (s *Server) Serve(ctx context.Context, port int, ready func(address string)) error {
	return serve(ctx, port, s.key, s.Handler, ready)
}

// serve listens on 127.0.0.1, on port or on a free one for 0, serves the handler made for the port it took, tells ready
// the address /g/<key>/ and serves until ctx ends.
func serve(ctx context.Context, port int, key string, handler func(port int) http.Handler, ready func(address string)) error {
	l, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return err
	}
	port = l.Addr().(*net.TCPAddr).Port
	srv := &http.Server{Handler: handler(port), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: time.Minute, IdleTimeout: time.Minute, MaxHeaderBytes: 16 << 10, ErrorLog: log.New(io.Discard, "", 0)}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(l) }()
	ready(fmt.Sprintf("http://127.0.0.1:%d%s", port, keyPath(key)))
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	stop, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := srv.Shutdown(stop); err != nil {
		return srv.Close()
	}
	return nil
}
