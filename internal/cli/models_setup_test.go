package cli

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
)

// setupFixture is a lifeFixture with a fake hf, and a model server that logs what it is asked, in the engine's log.
type setupFixture struct {
	*lifeFixture
	srv2 *httptest.Server
	mu   sync.Mutex
	gen  int // the number of run -d calls when the model was loaded; -1 for none
}

func (s *setupFixture) runs() int { return strings.Count(s.calls(), "run -d") }

func (s *setupFixture) log(line string) {
	f, _ := os.OpenFile(s.lifeFixture.log, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o600)
	fmt.Fprintln(f, line)
	f.Close()
}

func newSetupFixture(t *testing.T, listBody string) *setupFixture {
	t.Helper()
	l := newLifeFixture(t)
	s := &setupFixture{lifeFixture: l, gen: -1}
	s.srv2 = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/models":
			v := "unloaded"
			if s.gen >= 0 && s.gen == s.runs() {
				v = "loaded"
			}
			fmt.Fprintf(w, `{"data":[{"id":"qwen","status":{"value":%[1]q}},{"id":"qwen3.8-27b","status":{"value":%[1]q}}]}`, v)
		case r.Method == http.MethodPost && r.URL.Path == "/models/load":
			preset, _ := os.ReadFile(filepath.Join(l.state, "preset.ini"))
			s.log(fmt.Sprintf("HTTP load, template line in the preset: %v", strings.Contains(string(preset), "chat-template-file")))
			s.gen = s.runs()
			fmt.Fprint(w, `{"success":true}`)
		case r.URL.Path == "/props":
			fmt.Fprintf(w, `{"chat_template":%q}`, "a\n"+refusingLine+"\nb")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.srv2.Close)
	_, port, _ := net.SplitHostPort(s.srv2.Listener.Addr().String())
	body := strings.NewReplacer("PORT", port, "WEIGHTS", l.weights, "STATE", l.state).Replace(listBody)
	if err := os.WriteFile(l.list, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	hf := `#!/bin/sh
echo "hf $*" >> '` + l.log + `'
p="$2"; d=""
while [ $# -gt 0 ]; do [ "$1" = "--local-dir" ] && d="$2"; shift; done
mkdir -p "$(dirname "$d/$p")"; echo data > "$d/$p"
`
	// the path is the third argument of hf download <repo> <path>
	hf = strings.Replace(hf, `p="$2"`, `p="$3"`, 1)
	if err := os.WriteFile(filepath.Join(filepath.Dir(l.podman), "hf"), []byte(hf), 0o755); err != nil {
		t.Fatal(err)
	}
	return s
}

const setupList = `server:
  name: ygg-models
  network: ygg-models
  port: 8089
  host_port: PORT
  weights: WEIGHTS
  state: STATE
models:
  qwen:
    file: model.gguf
    context: 4096
    output: 1024
    args:
      chat-template-file: /models/chat-template.jinja
    price: { input: 0.1, output: 0.4 }
    download:
      repo: unsloth/Qwen-GGUF
      revision: abc123
      files: [model.gguf, MTP/draft.gguf]
`

// serial: sets the environment.
func TestModelsSetupIsSafeToRunAgain(t *testing.T) {
	startPoll, loadPoll = 10*time.Millisecond, 10*time.Millisecond
	s := newSetupFixture(t, setupList)
	t.Setenv("YGG_MODELS_START_TIMEOUT", "5")
	t.Setenv("YGG_MODELS_TIMEOUT", "5")
	list0, _ := os.ReadFile(s.list)

	code, out := s.run("setup")
	if code != ExitDone {
		t.Fatalf("exit %d:\n%s\n%s", code, out, s.calls())
	}
	for _, want := range []string{
		"gpu: already in place (NVIDIA RTX 4090 24564 MiB)\n",
		"model list: already in place (" + s.list + ")\n",
		"download: MTP/draft.gguf: done\n",
		"download: model.gguf: done\n",
		"image: built ",
		"server: started on " + s.srv2.URL + ", without the chat template for now\n",
		"load: qwen: loaded\n",
		"template: saved " + filepath.Join(s.weights, "chat-template.jinja") + "\n",
		"server: started again on " + s.srv2.URL + ", with the chat template\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	calls := s.calls()
	if !strings.Contains(calls, "hf download unsloth/Qwen-GGUF model.gguf --revision abc123 --local-dir "+s.weights+"\n") ||
		!strings.Contains(calls, "hf download unsloth/Qwen-GGUF MTP/draft.gguf --revision abc123 --local-dir "+s.weights+"\n") {
		t.Errorf("the downloads:\n%s", calls)
	}
	// start without the line, load, template, stop, start, load.
	order := []string{"run -d", "HTTP load, template line in the preset: false", "stop -t 30", "run -d", "HTTP load, template line in the preset: true"}
	rest := calls
	for _, w := range order {
		i := strings.Index(rest, w)
		if i < 0 {
			t.Fatalf("%q is missing or out of order in:\n%s", w, calls)
		}
		rest = rest[i+len(w):]
	}
	if got, _ := os.ReadFile(s.list); string(got) != string(list0) {
		t.Errorf("the list changed:\n%s", got)
	}

	// The second run: everything is in place.
	before := s.calls()
	code, out = s.run("setup")
	if code != ExitDone {
		t.Fatalf("second run: exit %d:\n%s", code, out)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for _, l := range lines {
		if !strings.Contains(l, "already in place") && !strings.Contains(l, "already running") && !strings.Contains(l, "already loaded") {
			t.Errorf("not an already line: %q", l)
		}
	}
	if len(lines) != 8 {
		t.Errorf("want 8 lines, got:\n%s", out)
	}
	added := strings.TrimPrefix(s.calls(), before)
	for _, bad := range []string{"hf ", "build", "run -d", "HTTP load", "stop"} {
		if strings.Contains(added, bad) {
			t.Errorf("the second run called %q:\n%s", bad, added)
		}
	}
	// A flag for a list that exists is told so.
	_, out = s.run("setup", "--price", "1:2")
	if !strings.Contains(out, "ygg models: "+s.list+" exists: --weights, --state and --price count only for a new list, so it is used as is\n") {
		t.Errorf("no note:\n%s", out)
	}
}

// serial: sets the environment.
func TestModelsSetupOnlyFetchesWhatIsMissing(t *testing.T) {
	startPoll, loadPoll = 10*time.Millisecond, 10*time.Millisecond
	s := newSetupFixture(t, setupList)
	t.Setenv("YGG_MODELS_START_TIMEOUT", "5")
	if err := os.WriteFile(filepath.Join(s.weights, "model.gguf"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out := s.run("setup")
	if code != ExitDone || !strings.Contains(out, "download: model.gguf: already in place\n") || !strings.Contains(out, "download: MTP/draft.gguf: done\n") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if b, _ := os.ReadFile(filepath.Join(s.weights, "model.gguf")); string(b) != "mine" {
		t.Errorf("the file was overwritten: %q", b)
	}
	if strings.Contains(s.calls(), "hf download unsloth/Qwen-GGUF model.gguf") {
		t.Errorf("fetched a file that was there:\n%s", s.calls())
	}
}

// serial: sets the environment.
func TestModelsSetupFallsBackToUvx(t *testing.T) {
	startPoll, loadPoll = 10*time.Millisecond, 10*time.Millisecond
	s := newSetupFixture(t, setupList)
	t.Setenv("YGG_MODELS_START_TIMEOUT", "5")
	bin := filepath.Dir(s.podman)
	if err := os.Rename(filepath.Join(bin, "hf"), filepath.Join(bin, "hf-real")); err != nil {
		t.Fatal(err)
	}
	uvx := "#!/bin/sh\necho \"uvx $*\" >> '" + s.lifeFixture.log + "'\nshift 3\nexec '" + filepath.Join(bin, "hf-real") + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "uvx"), []byte(uvx), 0o755); err != nil {
		t.Fatal(err)
	}
	// hf must not be found: hide any real one behind the bin directory by naming a PATH without it.
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	if _, err := os.Stat("/usr/bin/hf"); err == nil {
		t.Skip("a real hf is on PATH")
	}
	code, out := s.run("setup")
	if code != ExitDone {
		t.Fatalf("exit %d:\n%s\n%s", code, out, s.calls())
	}
	if !strings.Contains(s.calls(), "uvx --from huggingface_hub hf download unsloth/Qwen-GGUF model.gguf --revision abc123 --local-dir "+s.weights) {
		t.Errorf("no uvx call:\n%s", s.calls())
	}
}

// serial: sets the environment.
func TestModelsSetupWithATemplateInPlaceDoesNotRunTemplate(t *testing.T) {
	startPoll, loadPoll = 10*time.Millisecond, 10*time.Millisecond
	s := newSetupFixture(t, setupList)
	t.Setenv("YGG_MODELS_START_TIMEOUT", "5")
	if err := os.WriteFile(filepath.Join(s.weights, "chat-template.jinja"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out := s.run("setup")
	if code != ExitDone || !strings.Contains(out, "server: started on "+s.srv2.URL+"\n") ||
		!strings.Contains(out, "template: already in place ("+filepath.Join(s.weights, "chat-template.jinja")+")\n") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if strings.Count(s.calls(), "run -d") != 1 || strings.Contains(s.calls(), "stop -t") {
		t.Errorf("the server was restarted:\n%s", s.calls())
	}
}

// serial: sets the environment.
func TestModelsSetupGPUProblemStopsBeforeTheList(t *testing.T) {
	s := newSetupFixture(t, setupList)
	if err := os.WriteFile(s.ctk, []byte("#!/bin/sh\necho 'version 1.19.0'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	code, out := s.run("setup")
	if code != ExitStopped || strings.Contains(out, "model list") || strings.Contains(s.calls(), "hf ") {
		t.Errorf("exit %d:\n%s", code, out)
	}
}

// serial: sets the environment.
func TestModelsSetupRefusesBeforeTheGPUStep(t *testing.T) {
	cases := []struct {
		name string
		list string // "" for no list
		args []string
		path string // PATH, when not the fixture's
		want string
	}{
		{"no price", "", nil, "", "--price"},
		{"bad price", "", []string{"--price", "a:b"}, "", "plain decimals"},
		{"price with one part", "", []string{"--price", "1"}, "", "plain decimals"},
		{"price of zero", "", []string{"--price", "0:0"}, "", "price"},
		{"relative weights", "", []string{"--price", "1:2", "--weights", "rel"}, "", "--weights"},
		{"state with a space", "", []string{"--price", "1:2", "--state", "/tmp/a b"}, "", "--state"},
		{"unknown model", "", []string{"--price", "1:2", "--model", "nope"}, "", `model "nope"`},
		{"unknown model in a list", setupList, []string{"--model", "nope"}, "", `model "nope"`},
		{"no hf and no uvx", setupList, nil, "bin", "neither hf nor uvx"},
		{"bad download path", strings.Replace(setupList, "MTP/draft.gguf", "../x.gguf", 1), nil, "", "download"},
		{"bad repo", strings.Replace(setupList, "unsloth/Qwen-GGUF", "bad repo", 1), nil, "", "repo"},
		{"bad revision", strings.Replace(setupList, "abc123", "-x", 1), nil, "", "revision"},
		{"no model", "server:\n  name: ygg-models\n  network: ygg-models\n  port: 8089\n  host_port: 9\n  weights: WEIGHTS\n  state: STATE\nmodels: {}\n", nil, "", "model"},
		{"template that is not plain", strings.Replace(setupList, "/models/chat-template.jinja", "/models/../x.jinja", 1), nil, "", "chat-template-file"},
		{"other template that is missing", strings.Replace(setupList, "/models/chat-template.jinja", "/models/other.jinja", 1), nil, "", "chat-template-file"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newSetupFixture(t, setupList)
			if tc.list == "" {
				os.Remove(s.list)
			} else {
				body := strings.NewReplacer("PORT", "9", "WEIGHTS", s.weights, "STATE", s.state).Replace(tc.list)
				if err := os.WriteFile(s.list, []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if tc.path == "bin" {
				t.Setenv("PATH", filepath.Dir(s.podman))
				os.Remove(filepath.Join(filepath.Dir(s.podman), "hf"))
			}
			code, out := s.run(append([]string{"setup"}, tc.args...)...)
			if code != ExitRefused || !strings.HasSuffix(out, "; nothing was changed\n") || strings.Contains(out, "gpu:") {
				t.Errorf("exit %d, out %q", code, out)
			}
			if calls := s.calls(); calls != "" {
				t.Errorf("the engine or hf was called:\n%s", calls)
			}
			for _, d := range []string{s.state, filepath.Join(s.weights, "MTP")} {
				if _, err := os.Stat(d); err == nil {
					t.Errorf("%s was made", d)
				}
			}
			if _, err := os.Stat(s.list); tc.list == "" && err == nil {
				t.Errorf("the list was written")
			}
		})
	}
}

// serial: sets the environment.
func TestModelsSetupRefusesTheMessageAndAnotherContainer(t *testing.T) {
	s := newSetupFixture(t, setupList)
	var errb strings.Builder
	s.cmd.err = &errb
	code, _ := s.run("setup", "--model", "nope")
	if code != ExitRefused || !strings.HasPrefix(errb.String(), "ygg models: ") || !strings.HasSuffix(errb.String(), "; nothing was changed\n") {
		t.Errorf("exit %d: %q", code, errb.String())
	}
	// Another container is on the network and the template is to be made.
	errb.Reset()
	s.touch(t, "name", "ygg-models\nsomeone-else\n")
	code, _ = s.run("setup")
	if code != ExitRefused || !strings.Contains(errb.String(), "someone-else") {
		t.Errorf("exit %d: %q", code, errb.String())
	}
	if strings.Contains(s.calls(), "run ") || strings.Contains(s.calls(), "hf ") {
		t.Errorf("calls:\n%s", s.calls())
	}
}

func TestModelsExampleList(t *testing.T) {
	t.Parallel()
	lines := strings.Split(exampleModels, "\n")
	for i := 0; i < 8; i++ {
		if !strings.HasPrefix(lines[i], "#") {
			t.Errorf("line %d is not a comment: %q", i+1, lines[i])
		}
	}
	head := strings.Join(lines[:8], "\n")
	for _, w := range []string{"ygg models setup", "chat-template-file", "ygg models template"} {
		if !strings.Contains(head, w) {
			t.Errorf("the header lacks %q", w)
		}
	}
	for _, bad := range []string{"/home/", "/Users/", "/mnt/", "/root/"} {
		if strings.Contains(exampleModels, bad) {
			t.Errorf("the example names %s", bad)
		}
	}
	got := newList("/w/weights", "/w/state", []string{"0.30", "1.20", "0.06"})
	if !strings.HasPrefix(got, "# Written by ygg models setup from Odin's example list.\n") {
		t.Errorf("first line: %q", got)
	}
	l, err := schema.ParseModels("x.yaml", []byte(got))
	if err != nil {
		t.Fatal(err)
	}
	m := l.Models["qwen3.8-27b"]
	if l.Server.Weights != "/w/weights" || l.Server.State != "/w/state" || m.Price.Input != 0.30 || m.Price.Output != 1.20 || m.Price.CacheRead != 0.06 ||
		m.Args["chat-template-file"] != "/models/chat-template.jinja" || m.Download == nil || len(m.Download.Files) != 2 {
		t.Errorf("parsed: %+v %+v", l.Server, m)
	}
	re := regexp.MustCompile(`(?m)^  (weights|state): .*\n|^    price: .*\n`)
	if re.ReplaceAllString(got, "") != "# Written by ygg models setup from Odin's example list.\n"+re.ReplaceAllString(exampleModels, "") {
		t.Errorf("the rest of the example changed")
	}
}

// serial: it listens on the example's host port.
func TestModelsSetupWritesTheNewList(t *testing.T) {
	startPoll, loadPoll = 10*time.Millisecond, 10*time.Millisecond
	ln, err := net.Listen("tcp", "127.0.0.1:8088")
	if err != nil {
		t.Skipf("the example's host port is taken: %v", err)
	}
	s := newSetupFixture(t, setupList)
	t.Setenv("YGG_MODELS_START_TIMEOUT", "5")
	t.Setenv("YGG_MODELS_TIMEOUT", "5")
	srv := httptest.NewUnstartedServer(s.srv2.Config.Handler)
	srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	defer srv.Close()
	os.Remove(s.list)
	w, st := filepath.Join(s.st, "nw", "weights"), filepath.Join(s.st, "nw", "state")
	code, out := s.run("setup", "--price", "0.30:1.20:0.06", "--weights", w, "--state", st)
	if code != ExitDone {
		t.Fatalf("exit %d:\n%s\n%s", code, out, s.calls())
	}
	if !strings.Contains(out, "model list: written "+s.list+" (weights "+w+", state "+st+")\n") {
		t.Errorf("no written line:\n%s", out)
	}
	data, err := os.ReadFile(s.list)
	if err != nil {
		t.Fatal(err)
	}
	want := newList(w, st, []string{"0.30", "1.20", "0.06"})
	if string(data) != want || !strings.Contains(want, "price: {input: 0.30, output: 1.20, cache_read: 0.06}\n") {
		t.Errorf("the list:\n%s", data)
	}
	for _, d := range []string{w, st} {
		if fi, err := os.Stat(d); err != nil || !fi.IsDir() {
			t.Errorf("%s: %v", d, err)
		}
	}
	if m, _ := filepath.Glob(filepath.Join(filepath.Dir(s.list), ".models-*")); len(m) > 0 {
		t.Errorf("a temporary file is left: %v", m)
	}
}
