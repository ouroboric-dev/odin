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
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/realm"
)

// Options are what the graph editor's server reads from.
type Options struct {
	Config     *schema.Factory // parsed factory.yaml
	ConfigPath string
	Open       string // the folder of a pack named by path, or empty
}

// Server serves the graph editor: its page, the page's files and two routes that read, all under a key that is new
// for every server and that only the operator is told. Slice 1 has no route that writes.
//
// A request names a pack or a realm by a name the store lists, or the open folder as @open. The server finds the
// folder from the store's own entry, never from the name of the request, and reads it again for every request.
type Server struct {
	cfg  *schema.Factory
	path string
	open string
	key  string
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
	return &Server{cfg: o.Config, path: o.ConfigPath, open: o.Open, key: hex.EncodeToString(b)}, nil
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
	hosts := []string{fmt.Sprintf("127.0.0.1:%d", port), fmt.Sprintf("localhost:%d", port)}
	assets := Assets()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		// A web page elsewhere can point a name of its own at this address: only this server's names are answered.
		if r.Host != hosts[0] && r.Host != hosts[1] {
			http.Error(w, "not a name of this server", http.StatusForbidden)
			return
		}
		parts := strings.SplitN(r.URL.Path, "/", 4) // "", g, a key, the rest
		if len(parts) != 4 || parts[1] != "g" || !same(parts[2], s.key) {
			http.NotFound(w, r)
			return
		}
		rest := parts[3]
		switch {
		case rest == "":
			if allow(w, r, http.MethodGet) {
				s.servePage(w, r.Host)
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
		default:
			http.NotFound(w, r)
		}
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

// The page is served with a policy that lets it run its own script and read its own files and routes, and nothing else.
func (s *Server) servePage(w http.ResponseWriter, host string) {
	page, err := fs.ReadFile(pageFS, "page/page.html")
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	at := "http://" + host + "/g/" + s.key + "/a/"
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; script-src "+at+"; style-src "+at+"; font-src "+at+"; img-src "+at+
		"; connect-src http://"+host+"/g/"+s.key+"/api/; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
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
// this request, or is the open folder.
func (s *Server) serveView(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	names, previews := q["pack"], q["realm"]
	if len(names) != 1 || len(previews) > 1 {
		fail(w, http.StatusNotFound, errors.New("name one pack, and at most one realm"))
		return
	}
	st, err := Store(s.cfg)
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	dir, err := s.packDir(st, names[0])
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	var preview *realm.Realm
	if len(previews) == 1 && previews[0] != "" {
		if preview, err = s.previewRealm(st, previews[0]); err != nil {
			fail(w, http.StatusNotFound, err)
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

// packDir is the folder of the pack called name: the open folder for @open, else that of the store's entry of that
// name, listed again for this request, with an error or without. The request's value is only compared with the names
// of the entries, never joined to a path: an entry's name is its folder's own name, as Store sets it. A pack the store
// lists with an error (a changed tracked file, a pack.yaml that does not load) is still one a person opens: View decides.
func (s *Server) packDir(st *schema.GraphStore, name string) (string, error) {
	if name == openName {
		if s.open == "" {
			return "", errors.New("no pack was opened by folder")
		}
		return s.open, nil
	}
	for _, p := range st.Packs {
		if p.Name != name {
			continue
		}
		if p.Dir != "" {
			return p.Dir, nil
		}
		return filepath.Join(st.GraphsDir, p.Name), nil
	}
	return "", fmt.Errorf("the store has no pack called %q", name)
}

// previewRealm loads the realm the store lists under name, as Store lists it: the folder of realms.dir that holds it.
func (s *Server) previewRealm(st *schema.GraphStore, name string) (*realm.Realm, error) {
	listed := false
	for _, r := range st.Realms {
		listed = listed || r.Name == name
	}
	if !listed || s.cfg.Realms == nil {
		return nil, fmt.Errorf("the store has no realm called %q", name)
	}
	entries, err := os.ReadDir(s.cfg.Realms.Dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.Name() == name { // the folder's own name, from the listing
			return realm.Load(filepath.Join(s.cfg.Realms.Dir, e.Name()))
		}
	}
	return nil, fmt.Errorf("the store has no realm called %q", name)
}

// Serve listens on 127.0.0.1, on port or on a free one for 0, tells ready the address of the page, which holds its key,
// and serves until ctx ends.
func (s *Server) Serve(ctx context.Context, port int, ready func(address string)) error {
	l, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return err
	}
	port = l.Addr().(*net.TCPAddr).Port
	srv := &http.Server{Handler: s.Handler(port), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: time.Minute, IdleTimeout: time.Minute, MaxHeaderBytes: 16 << 10, ErrorLog: log.New(io.Discard, "", 0)}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(l) }()
	ready(fmt.Sprintf("http://127.0.0.1:%d/g/%s/", port, s.key))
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
