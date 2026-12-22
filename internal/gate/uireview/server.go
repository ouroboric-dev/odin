package uireview

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/uipage"
)

// maxSave bounds the body of a save, as the choice pages of the company step do (brand tools spec §5.7).
const maxSave = 64 << 10

// Store keeps the person's choices where the run reads them.
type Store interface {
	// Saved is the choices kept for this review, or nil before any.
	Saved() (*Choices, error)
	// Save keeps c and its decisions file. It returns a *ChoiceError for choices that make none, and ErrStale when
	// the design no longer waits at the gate.
	Save(c Choices) (Saved, error)
}

// Saved is what a save kept: the decisions file and where it is.
type Saved struct {
	Path      string
	Decisions schema.Decisions
}

// file is one file the server gives, by the kind it is served as.
type file struct {
	kind string
	data []byte
}

// Server serves one review. It reads nothing from disk for a request: the page, the prototypes and what they load are
// built when it is made, and a request names one of them or nothing.
//
// It holds two keys, new for every server. The first is in the address of the review page, which only the operator is
// told: it reads the page and saves. The second is in the address of the prototypes, which their frames hold: it reads
// them and nothing else.
type Server struct {
	review Review
	store  Store
	token  string
	frames string
	files  map[string]file // by <mode>/<name>
	mu     sync.Mutex      // one save at a time
}

// modes are the colour modes a prototype is shown in.
var modes = []string{"light", "dark"}

var kinds = map[string]string{
	".html": "text/html; charset=utf-8", ".css": "text/css; charset=utf-8", ".svg": "image/svg+xml",
	".woff2": "font/woff2", ".woff": "font/woff", ".ttf": "font/ttf", ".otf": "font/otf",
}

// NewServer builds the review's prototypes, as publishing them would, and fresh keys.
func NewServer(rv Review, store Store) (*Server, error) {
	files, err := prototypes(rv)
	if err != nil {
		return nil, err
	}
	s := &Server{review: rv, store: store, files: files}
	if s.token, err = key(); err != nil {
		return nil, err
	}
	if s.frames, err = key(); err != nil {
		return nil, err
	}
	return s, nil
}

func key() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// The opening tag of a page as uipage writes it, which a mode is set on.
const pageOpen = `<html lang="en">`

func inMode(page []byte, mode string) []byte {
	return []byte(strings.Replace(string(page), pageOpen, `<html lang="en" data-theme="`+mode+`">`, 1))
}

// prototypes are the files of the review by <mode>/<name>: every screen's page in each mode, and what the pages load.
func prototypes(rv Review) (map[string]file, error) {
	built, err := uipage.Files(rv.UI, rv.Input)
	if err != nil {
		return nil, err
	}
	out := map[string]file{}
	for _, f := range built {
		kind, ok := kinds[strings.ToLower(path.Ext(f.Path))]
		if !ok {
			kind = "text/plain; charset=utf-8" // a font's licence
		}
		for _, mode := range modes {
			data := f.Data
			if strings.HasPrefix(kind, "text/html") {
				data = inMode(data, mode)
			}
			out[mode+"/"+f.Path] = file{kind, data}
		}
	}
	return out, nil
}

// Handler answers requests for the review, on the port the server listens on.
func (s *Server) Handler(port int) http.Handler {
	hosts := []string{fmt.Sprintf("127.0.0.1:%d", port), fmt.Sprintf("localhost:%d", port)}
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
		parts := strings.SplitN(r.URL.Path, "/", 4) // "", r or f, a key, the rest
		switch {
		case len(parts) == 4 && parts[1] == "r" && same(parts[2], s.token) && parts[3] == "":
			if allow(w, r, http.MethodGet) {
				s.servePage(w, r.Host)
			}
		case len(parts) == 4 && parts[1] == "r" && same(parts[2], s.token) && parts[3] == "save":
			if allow(w, r, http.MethodPost) {
				s.save(w, r)
			}
		case len(parts) == 4 && parts[1] == "f" && same(parts[2], s.frames):
			f, ok := s.files[parts[3]]
			if !ok {
				http.NotFound(w, r)
				return
			}
			if allow(w, r, http.MethodGet) {
				s.serveFile(w, r.Host, f)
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

// serveFile gives a prototype, or a file a prototype loads. Whatever it is, a browser opens it as a document with no
// origin that runs no script, and that loads nothing but the design's own files.
func (s *Server) serveFile(w http.ResponseWriter, host string, f file) {
	at := "http://" + host + "/f/" + s.frames + "/"
	h := w.Header()
	h.Set("Content-Type", f.kind)
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src "+at+"; font-src "+at+"; img-src "+at+
		"; base-uri 'none'; form-action 'none'; frame-ancestors http://"+host)
	if strings.HasPrefix(f.kind, "font/") {
		// A frame with no origin asks for a face as another origin would. Only who holds the frames' key can ask.
		h.Set("Access-Control-Allow-Origin", "*")
	}
	w.Write(f.data)
}

func (s *Server) servePage(w http.ResponseWriter, host string) {
	saved, err := s.store.Saved()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	page, err := render(s.review, saved, func(screen string) frame {
		at := "/f/" + s.frames + "/"
		return frame{Light: at + "light/" + screen + ".html", Dark: at + "dark/" + screen + ".html"}
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", kinds[".html"])
	h.Set("Content-Security-Policy", "default-src 'none'; script-src "+sourceHash(script)+"; style-src "+sourceHash(style)+
		"; frame-src http://"+host+"/f/"+s.frames+"/; connect-src http://"+host+"/r/"+s.token+"/; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Write(page)
}

// save takes the choices of the page, and of the page alone: the request comes from this server's own origin, carries
// its key in a header, which a form cannot set and another origin cannot send without being allowed, and holds one
// JSON document of the choices.
func (s *Server) save(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "http://"+r.Host || !same(r.Header.Get("X-Ygg-Token"), s.token) {
		answer(w, http.StatusForbidden, map[string]string{"error": "a save comes from the review page alone"})
		return
	}
	if kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || kind != "application/json" {
		answer(w, http.StatusUnsupportedMediaType, map[string]string{"error": "a save is JSON"})
		return
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxSave))
	dec.DisallowUnknownFields()
	var c Choices
	err := dec.Decode(&c)
	if err == nil {
		if _, more := dec.Token(); !errors.Is(more, io.EOF) {
			err = errors.Join(errors.New("a save is one document"), more)
		}
	}
	var large *http.MaxBytesError
	switch {
	case errors.As(err, &large):
		answer(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "the choices are over 64 KB: shorten the reasons"})
		return
	case err != nil:
		answer(w, http.StatusBadRequest, map[string]string{"error": "the choices cannot be read: " + err.Error()})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, err := s.store.Save(c)
	var choice *ChoiceError
	switch {
	case errors.As(err, &choice):
		answer(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrStale):
		answer(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case err != nil:
		answer(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
	default:
		verb := "approve"
		if saved.Decisions.Reason != "" {
			verb = "reject"
		}
		answer(w, http.StatusOK, map[string]any{"path": saved.Path, "command": fmt.Sprintf("ygg run %s %s %s", verb, s.review.Run, s.review.Gate), "decisions": saved.Decisions})
	}
}

func answer(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// Serve listens on 127.0.0.1, on port or on a free one for 0, tells ready the address of the review page, which holds
// its key, and serves until ctx ends.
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
	ready(fmt.Sprintf("http://127.0.0.1:%d/r/%s/", port, s.token))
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
