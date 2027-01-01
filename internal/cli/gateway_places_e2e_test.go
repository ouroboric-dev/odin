//go:build sandbox

package cli

// The checks of TestGatewaySmoke that use more than one endpoint (change model-endpoints, T040): the stand-in for claude,
// one for openrouter, which has a container of its own too, and the server on this machine of endpoints_e2e_test.go.

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	gleipnir "github.com/ouroboric-dev/gleipnir/gateway"
)

// openRouterSource answers as OpenRouter whose model does what that of ownServer does. It is told the credential's hash
// alone, and its log has one line for each request.
const openRouterSource = `const fs = require('fs'), https = require('https'), crypto = require('crypto');
const { runs, hash } = JSON.parse(fs.readFileSync('/openrouter/told.json'));
https.createServer({ cert: fs.readFileSync('/openrouter/cert.pem'), key: fs.readFileSync('/openrouter/key.pem') }, (req, res) => {
  let raw = '';
  req.on('data', d => raw += d);
  req.on('end', () => {
    const auth = (req.headers.authorization || '').replace(/^Bearer /, '');
    const good = crypto.createHash('sha256').update(auth).digest('hex') === hash;
    let body = {};
    try { body = JSON.parse(raw); } catch {}
    const session = (/\[session ([a-z0-9-]+)\]/.exec(raw) || ['', ''])[1];
    console.log(JSON.stringify({ session, made_up_credential: good, path: req.url, model: body.model, stream: !!body.stream }));
    if (!good || req.method !== 'POST' || req.url !== '/api/v1/chat/completions') {
      res.writeHead(good ? 404 : 401, { 'content-type': 'application/json' });
      return res.end('{"error":{"code":' + (good ? 404 : 401) + ',"message":"made up"}}');
    }
    const usage = { prompt_tokens: 7, completion_tokens: 5, total_tokens: 12, cost: 0.0001, is_byok: false };
    const say = (object, choice) => JSON.stringify({ id: 'made-up', object, created: 1, model: body.model, choices: [{ index: 0, ...choice }], usage });
    if (!body.stream) {
      res.writeHead(200, { 'content-type': 'application/json' });
      return res.end(say('chat.completion', { message: { role: 'assistant', content: 'ok' }, finish_reason: 'length' }));
    }
    const done = body.messages.filter(m => m.role === 'tool').length;
    const calls = [['ygg_submit', { output: { summary: 'done' } }]];
    if (runs && runs[session]) calls.unshift(['bash', { command: runs[session], description: 'A step of the check', timeout: 600000 }]);
    let delta = { role: 'assistant', content: 'ok' }, finish_reason = 'stop';
    if ((body.tools || []).length && done < calls.length) {
      const [name, input] = calls[done];
      delta = { role: 'assistant', tool_calls: [{ index: 0, id: 'call_' + (done + 1), type: 'function', function: { name, arguments: JSON.stringify(input) } }] };
      finish_reason = 'tool_calls';
    }
    res.writeHead(200, { 'content-type': 'text/event-stream' });
    res.end([say('chat.completion.chunk', { delta, finish_reason: null }), say('chat.completion.chunk', { delta: {}, finish_reason }), '[DONE]']
      .map(l => 'data: ' + l + '\n\n').join(''));
  });
}).listen(8443, '0.0.0.0', () => console.log('openrouter-ready'));
`

// openRouterRequest is one line of its log.
type openRouterRequest struct {
	request
	Model  string
	Stream bool
}

// openRouter starts the stand-in for openrouter, and lets the podman wrapper send the gateways of that kind to it. The
// function that it returns lists the requests that reached it.
func (g *gatewayRig) openRouter(t *testing.T, credential string, runs map[string]string) func() []openRouterRequest {
	t.Helper()
	dir := t.TempDir()
	sum := sha256.Sum256([]byte(credential))
	told, err := json.Marshal(map[string]any{"runs": runs, "hash": hex.EncodeToString(sum[:])})
	if err != nil {
		t.Fatal(err)
	}
	g.write(filepath.Join(dir, "told.json"), string(told), 0o644)
	g.write(filepath.Join(dir, "standin.js"), openRouterSource, 0o644)
	for _, f := range []string{"cert.pem", "key.pem"} {
		g.write(filepath.Join(dir, f), g.read(filepath.Join(g.dir, "standin", f)), 0o644)
	}
	name := g.mine + "-openrouter"
	end, _ := g.ctx.Deadline()
	g.podman("run", "-d", "--rm", "--timeout", strconv.Itoa(int(time.Until(end).Seconds())+600), "--pull=never", "--name", name,
		"--memory", "1g", "--cpus", "1", "--network", "podman", "--user", "1000:1000", "--cap-drop", "all", "-v", dir+":/openrouter:ro,z",
		"--entrypoint", "node", g.work, "/openrouter/standin.js")
	t.Cleanup(func() { _, _ = g.try("rm", "-f", "-i", "-t", "0", name) })
	for i := 0; !strings.Contains(g.podman("logs", name), "openrouter-ready"); i++ {
		if i == 100 {
			t.Fatalf("the stand-in for openrouter did not start: %s", g.podman("logs", name))
		}
		time.Sleep(100 * time.Millisecond)
	}
	g.wrap(t, "openrouter", g.podman("inspect", "--format", `{{(index .NetworkSettings.Networks "podman").IPAddress}}`, name))
	return func() (all []openRouterRequest) {
		for _, line := range strings.Split(g.podman("logs", name), "\n") {
			var q openRouterRequest
			if json.Unmarshal([]byte(line), &q) == nil && q.Path != "" {
				all = append(all, q)
			}
		}
		return all
	}
}

// madeUp is a new made-up credential, and the file that a config's command reads it from.
func (g *gatewayRig) madeUp(t *testing.T) (value, file string) {
	t.Helper()
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		t.Fatal(err)
	}
	value = "made-up-token-" + hex.EncodeToString(random)
	return value, g.write(filepath.Join(t.TempDir(), "credential"), value+"\n", 0o600)
}

// threeStandIns: Claude Code at claude, and OpenCode at a server of this machine and at openrouter, one after the other in
// one run. While each session works, each of the three credentials is looked for everywhere.
func threeStandIns(t *testing.T, g *gatewayRig) {
	adopt(t)
	names := []string{"claude", "rack", "openrouter"}
	credential, file := map[string]string{}, map[string]string{}
	for _, n := range names {
		credential[n], file[n] = g.madeUp(t)
	}
	// The stand-in for claude knows the hash of the rig's token alone.
	credential["claude"] = g.token
	g.write(file["claude"], g.token+"\n", 0o600)

	// Each session asks each gateway, looks at its own environment, and waits until the test has looked: in one process,
	// since the search says of one that ends under it that it was not read.
	command := `mkdir -p out; { env; tr '\0' '\n' </proc/$PPID/environ; } >out/env.txt
for n in claude rack openrouter; do
  node -e "fetch('http://ygg-gateway-$n:8443/', { signal: AbortSignal.timeout(5000) }).then(() => 'reached', () => 'closed').then(s => console.log('$n ' + s))"
done >out/gateways.txt
touch out/ready
node -e "const end = Date.now() + 500000; setInterval(() => { if (fs.existsSync('out/go') || Date.now() > end) process.exit(); }, 300)"`
	server := newOwnServer(t, map[string]string{"at-rack": command})
	asked := g.openRouter(t, credential["openrouter"], map[string]string{"at-openrouter": command})
	g.order(t, map[string]any{"at-claude": steps(bash(command))})

	from := func(n string) string { return "    credential: { command: [cat, '" + file[n] + "'] }\n" }
	none := ""
	r := g.newRun(t, smokeSpec{nodes: []string{"a:at-claude", "b:at-rack:implementer", "c:at-openrouter:reviewer"}, token: &none,
		roles: "  planner: { agent: claude-code, model: sonnet }\n  implementer: { agent: opencode, model: glimmer }\n  reviewer: { agent: opencode, model: quill }\n",
		endpoints: "endpoints:\n  claude:\n" + from("claude") +
			"  rack:\n    url: " + server.URL + "/v1\n    paid: false\n" + from("rack") + "    models: { glimmer: { context: 65536, output: 4096 } }\n" +
			"  openrouter:\n" + from("openrouter") + "    models: { quill: { as: made-up/quill, context: 65536, output: 4096, price: { input: 1, output: 2 } } }\n"})
	before := g.given()
	keep := slices.Collect(maps.Values(file))
	r.start()
	for i, node := range []string{"a", "b", "c"} {
		r.until("the session of "+node, func() bool { return r.has(node, "ready") })
		if n := len(r.containers(gleipnir.Label)); n != 3 {
			t.Errorf("%d gateways run beside the session of %s, want three", n, node)
		}
		for _, n := range names {
			if i == 0 {
				g.finds(t, r, n, credential[n], keep)
			}
			r.never("while the session at "+names[i]+" works, the credential of "+n, credential[n], keep...)
		}
		want := ""
		for j, n := range names {
			want += n + " " + map[bool]string{true: "reached", false: "closed"}[i == j] + "\n"
		}
		if got := r.scratch(node, "gateways.txt"); got != want {
			t.Errorf("the session at %s: %q", names[i], got)
		}
		if env := r.scratch(node, "env.txt"); !strings.Contains(env, "ygg-gateway-"+names[i]+":8443") {
			t.Errorf("the environment of the session at %s does not name its gateway", names[i])
		}
		g.write(r.file("scratch", node, "out", "go"), "", 0o644)
	}
	r.ends(ExitDone, 5*time.Minute)
	for _, n := range names {
		r.never("after the run, the credential of "+n, credential[n], keep...)
	}

	// Each gateway was given its own credential, and no other gateway was given it.
	given := g.given()[len(before):]
	var want []string
	for _, n := range names {
		want = append(want, fmt.Sprintf("ygg-gateway-%s %x", n, sha256.Sum256([]byte(credential[n]))))
	}
	slices.Sort(want)
	slices.Sort(given)
	if !slices.Equal(given, want) {
		t.Errorf("the gateways were given %q, want %q", given, want)
	}

	// And each stand-in was asked with its own.
	if got := g.reached("at-claude"); len(got) < 3 || slices.ContainsFunc(got, func(q request) bool { return !q.Good }) {
		t.Errorf("claude was asked: %+v", got)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if len(server.asked) < 4 || slices.ContainsFunc(server.asked, func(a string) bool { return a != "/v1/chat/completions Bearer "+credential["rack"]+" glimmer" }) {
		t.Errorf("the server on this machine was asked %d times, or with another path, credential or model", len(server.asked))
	}
	if got := asked(); len(got) < 4 || slices.ContainsFunc(got, func(q openRouterRequest) bool {
		return !q.Good || q.Path != "/api/v1/chat/completions" || q.Model != "made-up/quill"
	}) {
		t.Errorf("openrouter was asked: %+v", got)
	}
	r.nothingLeft(nil)
}

// finds plants the credential of an endpoint where it must not be, in a file of the run and in a process of the session's
// sandbox, and has the search find both.
func (g *gatewayRig) finds(t *testing.T, r *smokeRun, endpoint, credential string, keep []string) {
	t.Helper()
	planted, box := g.write(filepath.Join(r.home, "planted"), credential, 0o600), r.workContainer()
	g.podman("exec", "-d", "--env", "PLANTED="+credential, box, "sh", "-c", "echo $$ >/tmp/planted.pid; exec sleep 600")
	f := r.search(credential, keep...)
	if !slices.Contains(f.places, planted) || !slices.ContainsFunc(f.places, func(p string) bool { return strings.HasPrefix(p, "the processes of ") }) {
		t.Errorf("the search does not find the credential of %s where the test planted it: %q", endpoint, f.places)
	}
	g.write(planted, "", 0o600)
	g.podman("exec", box, "sh", "-c", "kill $(cat /tmp/planted.pid)")
}

// given is what the wrapper saw of each start of a gateway: its name in the run's network, and the hash of its credential.
func (g *gatewayRig) given() []string {
	b, _ := os.ReadFile(filepath.Join(g.dir, "starts")) // there is none before the first
	return strings.FieldsFunc(string(b), func(c rune) bool { return c == '\n' })
}

// threeRunFiles: one graph with one config, and only the run file says where its two steps go.
func threeRunFiles(t *testing.T, g *gatewayRig) {
	server := newOwnServer(t, nil)
	_, home := g.madeUp(t)
	credential, router := g.madeUp(t)
	asked := g.openRouter(t, credential, nil)
	from := func(file string) string { return "    credential: { command: [cat, '" + file + "'] }\n" }
	spec := smokeSpec{nodes: []string{"a:first", "b:second"}, roles: "  planner: { agent: opencode, model: glimmer }\n",
		endpoints: "endpoints:\n  home:\n    url: " + server.URL + "/v1\n    paid: false\n" + from(home) + "    models: { glimmer: { context: 65536, output: 4096 } }\n" +
			"  openrouter:\n" + from(router) + "    models: { glimmer: { as: made-up/glimmer, context: 65536, output: 4096, price: { input: 1, output: 2 } } }\n"}
	graph, config := "", ""
	for _, c := range []struct{ name, file, home, router string }{
		{"wholly at home", "default: [home]\n", "first second", ""},
		{"wholly at openrouter", "default: [openrouter]\n", "", "first second"},
		{"split by step", "default: [home]\nsteps: { b: openrouter }\n", "first", "second"},
	} {
		server.mu.Lock()
		atHome := len(server.by)
		server.mu.Unlock()
		atRouter := len(asked())
		r := g.newRun(t, spec)
		if graph == "" {
			graph, config = r.realm, r.config
		}
		r.realm, r.config = graph, config
		file := g.write(filepath.Join(t.TempDir(), "where.yaml"), c.file, 0o644)
		r.start("run", "--project", r.project, "--config", config, "--graph", graph, "--serve", file)
		r.ends(ExitDone, 5*time.Minute)

		server.mu.Lock()
		home := slices.Clone(server.by[atHome:])
		server.mu.Unlock()
		var router []string
		for _, q := range asked()[atRouter:] {
			if !q.Good || q.Model != "made-up/glimmer" {
				t.Errorf("%s: openrouter was asked %+v", c.name, q)
			}
			router = append(router, q.Session)
		}
		// A small request names no session: one for each place that has a step.
		for place, got := range map[string]struct {
			by   []string
			want string
		}{"home": {home, c.home}, "openrouter": {router, c.router}} {
			small := len(got.by) - len(slices.DeleteFunc(slices.Clone(got.by), func(s string) bool { return s == "" }))
			sessions := slices.Compact(slices.DeleteFunc(slices.Clone(got.by), func(s string) bool { return s == "" }))
			if strings.Join(sessions, " ") != got.want || (small > 0) != (got.want != "") {
				t.Errorf("%s: %s was asked by %q, and %d times by none, want %q", c.name, place, sessions, small, got.want)
			}
		}
	}
}
