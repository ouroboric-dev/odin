package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	refuseLine = `{{- raise_exception('System message must be at the beginning.') }}`
	fixLine    = `{{- '<|im_start|>system\n' + content + '<|im_end|>\n' }}`
)

// loadServer is a model server for load and template: the status of qwen, what POST /models/load answers, and the
// template /props gives.
type loadServer struct {
	mu       sync.Mutex
	status   string // "" lists no model
	failed   bool
	posts    []string
	postCode int
	postBody string
	onPost   string // the status after a post
	props    string
	propsOK  int
	listCode int
}

func (s *loadServer) handler(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch r.URL.Path {
	case "/models":
		if s.listCode != 0 {
			http.Error(w, "no", s.listCode)
			return
		}
		if s.status == "" {
			fmt.Fprint(w, `{"data":[]}`)
			return
		}
		fmt.Fprintf(w, `{"data":[{"id":"qwen","status":{"value":%q,"failed":%v,"exit_code":7}}]}`, s.status, s.failed)
	case "/models/load":
		b, _ := io.ReadAll(r.Body)
		s.posts = append(s.posts, string(b))
		if s.onPost != "" {
			s.status = s.onPost
		}
		w.WriteHeader(s.postCode)
		fmt.Fprint(w, s.postBody)
	case "/props":
		if r.URL.Query().Get("model") != "qwen" {
			http.Error(w, "model", http.StatusBadRequest)
			return
		}
		if s.propsOK != 0 {
			http.Error(w, "no", s.propsOK)
			return
		}
		b, _ := json.Marshal(map[string]string{"chat_template": s.props})
		w.Write(b)
	default:
		http.NotFound(w, r)
	}
}

func (s *loadServer) posted() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.posts...)
}

func newLoadFixture(t *testing.T) (*lifeFixture, *loadServer) {
	t.Helper()
	l := newLifeFixture(t)
	s := &loadServer{status: "unloaded", postCode: 200, onPost: "loaded", propsOK: 0}
	srv := httptest.NewServer(http.HandlerFunc(s.handler))
	t.Cleanup(srv.Close)
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	_, old, _ := net.SplitHostPort(l.srv.Listener.Addr().String())
	data, _ := os.ReadFile(l.list)
	if err := os.WriteFile(l.list, []byte(strings.Replace(string(data), "host_port: "+old, "host_port: "+port, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	l.runContainer(t)
	return l, s
}

func (l *lifeFixture) errText() string { return l.out.String() }

// serial: sets the environment.
func TestModelsLoadAndTemplate(t *testing.T) {
	loadPoll = 5 * time.Millisecond
	t.Run("load posts the name and waits for loaded", func(t *testing.T) {
		l, s := newLoadFixture(t)
		code, out := l.run("load", "qwen")
		if code != ExitDone || out != "loaded qwen\n" {
			t.Fatalf("exit %d: %q %s", code, out, l.errText())
		}
		if p := s.posted(); len(p) != 1 || p[0] != `{"model":"qwen"}` {
			t.Errorf("posts %q", p)
		}
	})
	t.Run("a loaded model posts nothing", func(t *testing.T) {
		l, s := newLoadFixture(t)
		s.status = "loaded"
		code, out := l.run("load", "qwen")
		if code != ExitDone || out != "loaded qwen\n" || len(s.posted()) != 0 {
			t.Errorf("exit %d: %q %q", code, out, s.posted())
		}
	})
	t.Run("a 400 that says already running is success", func(t *testing.T) {
		l, s := newLoadFixture(t)
		s.postCode, s.postBody, s.onPost = 400, `{"error":"model is already running"}`, ""
		s.status = "loading"
		go func() {
			time.Sleep(50 * time.Millisecond)
			s.mu.Lock()
			s.status = "loaded"
			s.mu.Unlock()
		}()
		if code, out := l.run("load", "qwen"); code != ExitDone || out != "loaded qwen\n" {
			t.Errorf("exit %d: %q %s", code, out, l.errText())
		}
	})
	t.Run("another 400 and another code exit 1", func(t *testing.T) {
		for _, c := range []int{400, 500} {
			l, s := newLoadFixture(t)
			s.postCode, s.postBody = c, "bad thing"
			code, _ := l.run("load", "qwen")
			want := fmt.Sprintf("ygg models: model qwen: the load request answered %d: bad thing", c)
			if code != ExitFailed || !strings.Contains(l.errText(), want) {
				t.Errorf("%d: exit %d: %s", c, code, l.errText())
			}
		}
	})
	t.Run("a model the server does not list", func(t *testing.T) {
		l, s := newLoadFixture(t)
		s.status = ""
		code, _ := l.run("load", "qwen")
		if code != ExitFailed || !strings.Contains(l.errText(), "ygg models: model qwen: the model server does not list it") || len(s.posted()) != 0 {
			t.Errorf("exit %d: %s", code, l.errText())
		}
	})
	t.Run("a list that answers another code", func(t *testing.T) {
		l, s := newLoadFixture(t)
		s.listCode = 503
		code, _ := l.run("load", "qwen")
		if code != ExitFailed || !strings.Contains(l.errText(), "ygg models: model qwen: GET /models answered 503 at http://") ||
			!strings.Contains(l.errText(), "(start the server: ygg models start)") {
			t.Errorf("exit %d: %s", code, l.errText())
		}
	})
	t.Run("a server that is not running", func(t *testing.T) {
		l, _ := newLoadFixture(t)
		os.Remove(filepath.Join(l.st, "name"))
		for _, sub := range []string{"load", "template"} {
			code, _ := l.run(sub, "qwen")
			if code != ExitFailed || !strings.Contains(l.errText(), "ygg models: the model server is not running; start it: ygg models start") {
				t.Errorf("%s: exit %d: %s", sub, code, l.errText())
			}
		}
	})
	t.Run("a failed load", func(t *testing.T) {
		l, s := newLoadFixture(t)
		s.onPost, s.postCode = "unloaded", 200
		s.failed = true
		code, _ := l.run("load", "qwen")
		if code != ExitFailed || !strings.Contains(l.errText(), "ygg models: model qwen: the load failed, exit_code 7") {
			t.Errorf("exit %d: %s", code, l.errText())
		}
	})
	t.Run("a load that times out", func(t *testing.T) {
		l, s := newLoadFixture(t)
		t.Setenv("YGG_MODELS_TIMEOUT", "1")
		s.onPost = "loading"
		code, _ := l.run("load", "qwen")
		if code != ExitFailed || !strings.Contains(l.errText(), "ygg models: model qwen: not loaded within 1s (status loading, wanted loaded)") {
			t.Errorf("exit %d: %s", code, l.errText())
		}
	})
	t.Run("a bad timeout and a missing name", func(t *testing.T) {
		l, _ := newLoadFixture(t)
		t.Setenv("YGG_MODELS_TIMEOUT", "x")
		if code, _ := l.run("load", "qwen"); code != ExitRefused {
			t.Errorf("timeout: exit %d", code)
		}
		t.Setenv("YGG_MODELS_TIMEOUT", "")
		if code, _ := l.run("load"); code != ExitRefused {
			t.Errorf("name: exit %d", code)
		}
	})

	saved := func(l *lifeFixture) string { return filepath.Join(l.weights, "chat-template.jinja") }
	t.Run("template saves the fix atomically", func(t *testing.T) {
		l, s := newLoadFixture(t)
		s.status = "loaded"
		s.props = "a\n" + refuseLine + "\nb\n"
		code, out := l.run("template", "qwen")
		want := "saved " + saved(l) + "; the list's chat-template-file: /models/chat-template.jinja uses it from the next start:\n  ygg models stop && ygg models start\n"
		if code != ExitDone || out != want {
			t.Fatalf("exit %d: %q %s", code, out, l.errText())
		}
		got, err := os.ReadFile(saved(l))
		if err != nil || string(got) != "a\n"+fixLine+"\nb\n" {
			t.Errorf("file %q: %v", got, err)
		}
		ents, _ := os.ReadDir(l.weights)
		if len(ents) != 1 {
			t.Errorf("weights folder holds %d entries", len(ents))
		}
	})
	t.Run("template with the fix in place saves nothing", func(t *testing.T) {
		l, s := newLoadFixture(t)
		s.status = "loaded"
		s.props = "a\n" + fixLine + "\n"
		code, out := l.run("template", "qwen")
		if code != ExitDone || out != "model qwen: the fix is already in place (the server's template has the system turn); nothing saved\n" {
			t.Errorf("exit %d: %q", code, out)
		}
		if _, err := os.Stat(saved(l)); err == nil {
			t.Error("a file was saved")
		}
	})
	t.Run("template refuses no refusing line or two", func(t *testing.T) {
		for _, tpl := range []string{"nothing here", refuseLine + "\n" + refuseLine} {
			l, s := newLoadFixture(t)
			s.status = "loaded"
			s.props = tpl
			code, _ := l.run("template", "qwen")
			if code != ExitFailed || !strings.Contains(l.errText(), "ygg models: did not find the line that refuses later system messages in the chat template exactly once; check the template by hand") {
				t.Errorf("exit %d: %s", code, l.errText())
			}
			if _, err := os.Stat(saved(l)); err == nil {
				t.Error("a file was saved")
			}
		}
	})
	t.Run("template of a model that is not loaded", func(t *testing.T) {
		l, _ := newLoadFixture(t)
		code, _ := l.run("template", "qwen")
		if code != ExitFailed || !strings.Contains(l.errText(), "ygg models: model qwen is not loaded (status unloaded); load it first: ygg models load qwen") {
			t.Errorf("exit %d: %s", code, l.errText())
		}
	})
	t.Run("template refuses a bad name, a missing weights folder and a props error", func(t *testing.T) {
		l, s := newLoadFixture(t)
		if code, _ := l.run("template", "../x"); code != ExitRefused {
			t.Errorf("name: exit %d", code)
		}
		s.status = "loaded"
		s.propsOK = 500
		if code, _ := l.run("template", "qwen"); code != ExitFailed || !strings.Contains(l.errText(), "GET /props") {
			t.Errorf("props: exit %d: %s", code, l.errText())
		}
		os.RemoveAll(l.weights)
		if code, _ := l.run("template", "qwen"); code != ExitFailed || !strings.Contains(l.errText(), "the weights folder "+l.weights+" does not exist") {
			t.Errorf("weights: exit %d: %s", code, l.errText())
		}
	})
}
