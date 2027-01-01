//go:build sandbox

package cli

// A run at two endpoints at once on a real engine: Claude Code at the stand-in for its provider, and OpenCode at a
// stand-in for a server of the operator's on this machine, which the test serves on 127.0.0.1 (change model-endpoints). It
// needs what TestARunThroughTheGatewayOnARealEngine needs:
//
//	go test -tags sandbox -run '^TestTwoEndpointsOnARealEngine$' -v -timeout 20m ./internal/cli

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	gleipnir "github.com/ouroboric-dev/gleipnir/gateway"
)

// ownServer answers as a server of the OpenAI protocol whose model runs the session's command, if it has one, and then
// calls ygg_submit once. It keeps who asked.
type ownServer struct {
	*httptest.Server
	mu    sync.Mutex
	asked []string // the path, the header authorization and the model of each request
	small []int    // which of them were small requests of the gateway's own, which asks for no stream
	by    []string // the session of each request, "" for one that names none
	runs  map[string]string
}

var sessionName = regexp.MustCompile(`\[session ([a-z0-9-]+)\]`)

func newOwnServer(t *testing.T, runs map[string]string) *ownServer {
	t.Helper()
	o := &ownServer{runs: runs}
	o.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model    string
			Stream   bool
			Messages []struct{ Role string }
			Tools    []struct{ Function struct{ Name string } }
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil || json.Unmarshal(raw, &body) != nil {
			http.Error(w, "made up", http.StatusBadRequest)
			return
		}
		session := ""
		if m := sessionName.FindSubmatch(raw); m != nil {
			session = string(m[1])
		}
		o.mu.Lock()
		o.by = append(o.by, session)
		if !body.Stream {
			o.small = append(o.small, len(o.asked))
		}
		o.asked = append(o.asked, r.URL.Path+" "+r.Header.Get("Authorization")+" "+body.Model)
		o.mu.Unlock()
		if !body.Stream {
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "made-up", "object": "chat.completion", "created": 1, "model": body.Model,
				"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": "ok"}, "finish_reason": "length"}},
				"usage":   map[string]any{"prompt_tokens": 7, "completion_tokens": 1, "total_tokens": 8}})
			return
		}
		delta, finish := map[string]any{"role": "assistant", "content": "ok"}, "stop"
		done := 0
		for _, m := range body.Messages {
			if m.Role == "tool" {
				done++
			}
		}
		calls := [][2]string{{"ygg_submit", `{"output":{"summary":"done"}}`}}
		if command := o.runs[session]; command != "" {
			input, _ := json.Marshal(map[string]any{"command": command, "description": "A step of the check", "timeout": 600000})
			calls = append([][2]string{{"bash", string(input)}}, calls...)
		}
		if len(body.Tools) > 0 && done < len(calls) {
			delta, finish = map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"index": 0, "id": fmt.Sprint("call_", done+1), "type": "function",
				"function": map[string]any{"name": calls[done][0], "arguments": calls[done][1]}}}}, "tool_calls"
		}
		w.Header().Set("Content-Type", "text/event-stream")
		say := func(delta map[string]any, finish any) {
			b, _ := json.Marshal(map[string]any{"id": "made-up", "object": "chat.completion.chunk", "created": 1, "model": body.Model,
				"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}},
				"usage":   map[string]any{"prompt_tokens": 7, "completion_tokens": 5, "total_tokens": 12}})
			fmt.Fprintf(w, "data: %s\n\n", b)
		}
		say(delta, nil)
		say(map[string]any{}, finish)
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(o.Close)
	return o
}

// serial: changes the process environment.
func TestTwoEndpointsOnARealEngine(t *testing.T) {
	g := newGatewayRig(t, 15*time.Minute)
	server := newOwnServer(t, nil)
	own := g.token + "-of-the-rack" // made up when the test starts
	r := g.newRun(t, smokeSpec{nodes: []string{"a:one", "b:two"}, endpoints: "endpoints:\n  claude: {}\n  rack:\n    url: " + server.URL + "/v1\n" +
		"    paid: false\n    credential: { command: [cat, " + g.write(filepath.Join(g.dir, "rack-credential"), own+"\n", 0o600) + "] }\n" +
		"    models: { glimmer: { context: 65536, output: 4096 } }\n"})
	g.order(t, map[string]any{"one": steps(node(`(async () => {
  for (const name of ['claude', 'rack']) {
    const seen = await fetch('http://ygg-gateway-' + name + ':8443/', { signal: AbortSignal.timeout(5000) }).then(() => 'reached', () => 'closed');
    console.log('RESULT[' + name + ' ' + seen + ']');
  }
})()`))})
	change := func(path, from, to string) {
		text := g.read(path)
		if strings.Count(text, from) != 1 {
			t.Fatalf("%s has no single %q", path, from)
		}
		g.write(path, strings.Replace(text, from, to, 1), 0o644)
	}
	change(filepath.Join(r.realm, "graph.yaml"), "id: b, kind: agent, role: planner", "id: b, kind: agent, role: implementer")
	change(r.config, "implementer: { agent: claude-code, model: sonnet }", "implementer: { agent: opencode, model: glimmer }")

	r.start()
	r.until("the two gateways at once", func() bool { return len(r.containers(gleipnir.Label)) == 2 })
	out := r.ends(ExitDone, 10*time.Minute)
	if strings.Contains(out, g.token) { // the other one begins with it
		t.Error("a credential is in ygg's output")
	}

	// Each server was asked with its own credential, and never with the other's or a placeholder.
	server.mu.Lock()
	asked, small := server.asked, server.small
	server.mu.Unlock()
	if len(asked) < 2 || !slices.Equal(small, []int{0}) {
		t.Errorf("%d requests reached the server on this machine, and those at %v were small ones; want the first alone", len(asked), small)
	}
	for _, a := range asked {
		if a != "/v1/chat/completions Bearer "+own+" glimmer" {
			t.Errorf("the server on this machine was asked: %s", r.clean(a))
		}
	}
	reached := g.reached("one")
	if len(reached) == 0 {
		t.Error("nothing reached the stand-in of the provider")
	}
	for _, q := range reached {
		if !q.Good {
			t.Errorf("the provider was asked with another credential: %+v", q)
		}
	}

	// A session reaches the gateway of its own step alone, and no container is made with a credential in what it is given.
	if got := g.results("one"); got != "RESULT[claude reached]RESULT[rack closed]" {
		t.Errorf("the session of Claude Code: %q", got)
	}
	r.mu.Lock()
	looked := r.looked
	r.mu.Unlock()
	for id, said := range looked {
		if strings.Contains(said, g.token) {
			t.Errorf("a credential is in what the engine says of the container %s", id)
		}
	}
	if len(looked) < 4 { // two gateways, and a sandbox for each step
		t.Errorf("%d containers were looked at", len(looked))
	}

	files := 0
	if err := filepath.WalkDir(r.work, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		b, err := os.ReadFile(p)
		files++
		if strings.Contains(string(b), g.token) {
			t.Errorf("a credential is in %s", p)
		}
		return err
	}); err != nil || files == 0 {
		t.Errorf("%d files were looked at: %v", files, err)
	}
	if left := r.containers(gleipnir.Label, "-a"); len(left) != 0 {
		t.Errorf("gateways are left: %v", left)
	}
	if left, _ := filepath.Glob(filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "ygg-relay-"+r.id()+"-*")); len(left) != 0 {
		t.Errorf("sockets are left: %v", left)
	}
}
