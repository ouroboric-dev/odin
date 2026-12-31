package run

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/ouroboric-dev/gleipnir/sandbox"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/gatewayfake"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
	"github.com/ouroboric-dev/odin/internal/shell"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// gatewayRun builds a run of the sandboxed toy realm with fakes for the sandbox and the gateway.
func gatewayRun(t *testing.T, implementer, extra string) (Options, *sandboxfake.Sandbox, *gatewayfake.Engines) {
	t.Helper()
	box, engines := &sandboxfake.Sandbox{}, &gatewayfake.Engines{}
	h := Hooks{NewSandbox: func(*SandboxSetup, string) (gungnir.Sandbox, error) { return box, nil }, Gateways: engines}
	return Options{Project: treetest.Project(t, "repos/app"), Config: sandboxConfig(t, implementer, extra), Graph: toySandbox(t),
		Credentials: madeUpCredentials(t), Hooks: h}, box, engines
}

const claudeRole = "{ agent: claude-code, model: sonnet }"

func TestWhichSandboxesGetAGateway(t *testing.T) {
	t.Parallel()
	o, box, engines := gatewayRun(t, claudeRole, "")
	r, err := Start(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	if n, _ := engines.Count(); n != 0 || r.Gateway != nil {
		t.Fatalf("a gateway before any sandbox: %d", n)
	}
	r.Setup.Steps = append(r.Setup.Steps, at("claude", Step{Name: "notes", Scratch: true}), at("claude", Step{Name: "build-spec", Reviewer: "spec"}))
	rl, err := r.Setup.RealmOf("repos/app")
	if err != nil {
		t.Fatal(err)
	}
	acceptance := *rl
	acceptance.Acceptance = rl.Stack
	opened := func() int { n, _ := engines.Count(); return n }
	var before []int
	box.BeforeUp = func(gungnir.SandboxSpec) error { before = append(before, opened()); return nil }
	if _, err := r.Runner(ctx, "repos/app"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReviewRunner(ctx, "repos/app", "spec", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ScratchRunner(ctx, "notes", "notes"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SnapshotRunner(ctx, "move", &acceptance, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RenderRunner(ctx, "screens", &acceptance); err != nil {
		t.Fatal(err)
	}
	if len(box.Ups) != 5 || !slices.Equal(before, []int{1, 1, 1, 1, 1}) {
		t.Fatalf("%d sandboxes, gateways open before each %v: want five, and one gateway before the first", len(box.Ups), before)
	}
	for i, up := range box.Ups {
		if holds := i < 3; (len(up.Gateways) > 0) != holds {
			t.Errorf("the sandbox %s names a gateway: %v; want %v", up.Name, len(up.Gateways) > 0, holds)
		}
		if slices.Contains(up.Egress, "api.anthropic.com") {
			t.Errorf("the sandbox %s opens the provider: %v", up.Name, up.Egress)
		}
	}
	got := engines.Opened[0]
	if got.Run != r.State.ID || got.Sessions != 1 || got.Log != filepath.Join(r.Dir, "gateway.jsonl") ||
		len(engines.At) != 1 || engines.At[0].Name != "claude" || got.Strict || got.Say == nil || got.Resume != r.State.Command("run resume") {
		t.Errorf("opened with %+v", got)
	}
	// What the gateway says, such as the line of a restart, reaches the run's Say, set after the run was made.
	var said []string
	r.Say = func(line string) { said = append(said, line) }
	got.Say("made-up line")
	if !slices.Equal(said, []string{"made-up line"}) {
		t.Errorf("said %q", said)
	}
	if err := r.DownSandboxes(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if n, closed := engines.Count(); n != 1 || closed != 1 {
		t.Errorf("%d gateway(s) opened, %d closed", n, closed)
	}
}

// With steps at several endpoints, a sandbox names the gateways of the steps whose sessions it can hold, and no other.
func TestWhichSandboxesGetWhichGateways(t *testing.T) {
	t.Parallel()
	r, box, _ := severalRun(t, filepath.Join(t.TempDir(), "asked"), "127.0.0.1:18081")
	rl, err := r.Setup.RealmOf("repos/app")
	if err != nil {
		t.Fatal(err)
	}
	acceptance := *rl
	acceptance.Acceptance = rl.Stack
	var errs []error
	up := func(_ gungnir.Runner, err error) { errs = append(errs, err) }
	up(r.Runner(ctx, "repos/app"))
	up(r.ReviewRunner(ctx, "repos/app", "spec", nil))
	up(r.ReviewRunner(ctx, "repos/app", "code", nil))
	up(r.ScratchRunner(ctx, "notes", "notes"))
	up(r.ScratchRunner(ctx, "screens-login", "screens")) // one session of a fanout
	up(r.SnapshotRunner(ctx, "move", &acceptance, nil))
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"claude", "rack"}, {"home", "twin"}, {"openrouter"}, {"claude"}, {"home"}, nil}
	for i, spec := range box.Ups {
		if got := gatewaysOf(spec); !slices.Equal(got, want[i]) {
			t.Errorf("the sandbox %s names %q, want %q", spec.Name, got, want[i])
		}
		// No sandbox opens a provider or the server of an endpoint, or names a network but that of the gateways.
		for _, h := range spec.Egress {
			if slices.Contains([]string{"api.anthropic.com", "openrouter.ai", "models.example", "localhost", "127.0.0.1"}, h) {
				t.Errorf("the sandbox %s opens %s", spec.Name, h)
			}
		}
		for _, g := range spec.Gateways {
			if g.Network != spec.Gateways[0].Network {
				t.Errorf("the sandbox %s is on two networks", spec.Name)
			}
		}
	}
}

func TestTheGatewayOfAStrictRunIsStrict(t *testing.T) {
	t.Parallel()
	o, _, engines := gatewayRun(t, claudeRole, "privacy: strict\n")
	r, err := Start(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	if _, err := r.Runner(ctx, "repos/app"); err != nil {
		t.Fatal(err)
	}
	if !engines.Opened[0].Strict {
		t.Error("the gateway was not told that the run is strict")
	}
}

// The gateway is sized for the most sessions that the graph may run at once, and ygg starts no more: the screens of a
// fanout run together, and so do the reviewers of a loop, also of one in a foreach body. The two are never added.
func TestTheGatewayIsOpenedForTheSessionsAtOnce(t *testing.T) {
	t.Parallel()
	fanout := func(parallel int) schema.Node {
		return schema.Node{ID: "screens", Kind: schema.KindFanout, Parallel: parallel}
	}
	loop := func(reviewers int) schema.Node {
		return schema.Node{ID: "build", Kind: schema.KindLoop, Reviewers: make([]schema.Reviewer, reviewers)}
	}
	for name, c := range map[string]struct {
		nodes []schema.Node
		want  int
	}{
		"one session after another":      {[]schema.Node{fanout(1), loop(1)}, 1},
		"a fanout with parallel":         {[]schema.Node{loop(1), fanout(3)}, 3},
		"reviewers side by side":         {[]schema.Node{loop(3), fanout(1)}, 3},
		"reviewers in a foreach body":    {[]schema.Node{{ID: "tasks", Kind: schema.KindForeach, Body: []schema.Node{loop(4)}}}, 4},
		"more reviewers than a fanout's": {[]schema.Node{fanout(2), loop(5)}, 5},
		"a wider fanout than reviewers":  {[]schema.Node{loop(2), fanout(6)}, 6},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o, _, engines := gatewayRun(t, claudeRole, "")
			r, err := Start(ctx, o)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { r.Close() })
			r.Setup.Graph = &schema.Graph{Nodes: c.nodes} // the gateway opens at the first sandbox, and reads it then
			if _, err := r.Runner(ctx, "repos/app"); err != nil {
				t.Fatal(err)
			}
			if len(engines.At) != 1 || engines.Opened[0].Sessions != c.want {
				t.Errorf("opened %+v; want one gateway for %d sessions", engines.Opened, c.want)
			}
		})
	}
}

// refusedBeforeTheToken starts a run whose credential's command writes a file, and checks that the start is refused
// with each of want and that the command never ran. It returns the refusal.
func refusedBeforeTheToken(t *testing.T, implementer, extra string, change func(*Options, *gatewayfake.Engines), want ...string) string {
	t.Helper()
	mark := filepath.Join(t.TempDir(), "asked")
	o, box, engines := gatewayRun(t, implementer, claudeFrom("{ command: [sh, -c, 'echo asked >"+mark+"; echo made-up-token-0123456789'] }")+extra)
	o.Credentials = nil
	if change != nil {
		change(&o, engines)
	}
	r, err := Start(ctx, o)
	if err == nil {
		r.Close()
		t.Fatal("the run started")
	}
	for _, w := range want {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("the refusal %q does not say %q", err, w)
		}
	}
	if _, serr := os.Stat(mark); serr == nil {
		t.Error("the credential's command ran for a run that was refused")
	}
	if n, _ := engines.Count(); n != 0 || len(box.Ups) != 0 {
		t.Errorf("something was started: %d gateway(s), %d sandbox(es)", n, len(box.Ups))
	}
	return err.Error()
}

func TestTheRefusalsComeFirst(t *testing.T) {
	t.Parallel()
	t.Run("a model the lists lack", func(t *testing.T) {
		t.Parallel()
		refusedBeforeTheToken(t, "{ agent: claude-code, model: haiku }", "", nil,
			"build", "haiku", "sonnet", "opus", "claude-opus-5-5", "claude-sonnet-5-5")
	})
	t.Run("no image", func(t *testing.T) {
		t.Parallel()
		refusedBeforeTheToken(t, claudeRole, "", func(_ *Options, e *gatewayfake.Engines) { e.NoImage = true },
			"image", "ygg sandbox build", "--realm "+shell.Line(toySandbox(t)))
	})
	t.Run("a realm that opens the provider", func(t *testing.T) {
		t.Parallel()
		realm := variant(t, "pack.yaml", func(s string) string {
			return strings.Replace(s, "egress: [", "egress: [api.anthropic.com, ", 1)
		})
		refusedBeforeTheToken(t, claudeRole, "", func(o *Options, _ *gatewayfake.Engines) { o.Graph = realm },
			"api.anthropic.com", "toy-sandbox")
	})
	// The address of any endpoint of the config, also of one that serves no step. An error may be kept with the run, so it names
	// the endpoint and never the address.
	for name, c := range map[string]struct{ url, old, new, want string }{
		"a realm that opens an endpoint's host": {"https://models.example/v1", "egress: [", "egress: [models.example, ", "the realm toy-sandbox opens the host of endpoints.home"},
		"the same host at another port":         {"http://models.example:8000/v1", "egress: [", "egress: [models.example, ", "endpoints.home"},
		"a service with an endpoint's host":     {"http://rack:8000/v1", "checks:\n", service("rack") + "checks:\n", "the realm toy-sandbox has a service with the name of the host of endpoints.home"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			realm := variant(t, "pack.yaml", func(s string) string { return strings.Replace(s, c.old, c.new, 1) })
			home := "  home: { url: '" + c.url + "', paid: false, models: { glimmer: { context: 32768, output: 4096 } } }\n"
			if said := refusedBeforeTheToken(t, claudeRole, home, func(o *Options, _ *gatewayfake.Engines) { o.Graph = realm }, c.want); strings.Contains(strings.ToLower(said), "models.example") {
				t.Errorf("the refusal shows the address: %s", said)
			}
		})
	}
	t.Run("the core limit is 0 when the command runs", func(t *testing.T) {
		t.Parallel()
		limit := filepath.Join(t.TempDir(), "limit")
		o, _, engines := gatewayRun(t, claudeRole, claudeFrom("{ command: [sh, -c, 'ulimit -c >"+limit+"; echo made-up-token-0123456789'] }"))
		o.Credentials = nil
		r, err := Start(ctx, o)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		b, err := os.ReadFile(limit)
		if err != nil || strings.TrimSpace(string(b)) != "0" {
			t.Errorf("the command saw the core limit %q, %v; want 0", b, err)
		}
		var now syscall.Rlimit
		if err := syscall.Getrlimit(syscall.RLIMIT_CORE, &now); err != nil || now.Cur != 0 {
			t.Errorf("the core limit is %+v, %v", now, err)
		}
		if _, err := r.Runner(ctx, "repos/app"); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(engines.Tokens, []string{"made-up-token-0123456789"}) {
			t.Errorf("the gateway was given %d token(s), not the holder's", len(engines.Tokens))
		}
	})
}

// A session asks its gateway for the endpoint's own name of the model, and is told the endpoint's path. At claude an alias
// is its full names, and there is no path.
func TestASessionAsksForTheEndpointsOwnName(t *testing.T) {
	t.Parallel()
	engines := &gatewayfake.Engines{}
	all, err := engines.Open(ctx, "", sandbox.Config{}, "", gateway.Options{}, gateway.Endpoint{Name: "openrouter"}, gateway.Endpoint{Name: "home"}, gateway.Endpoint{Name: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	f := placeConfig(t, "")
	s := &Setup{Config: f, Steps: []Step{step("far", "opencode", "glimmer", ""), step("near", "pi", "qwen", ""), step("plan", "claude-code", "opus", ""), step("build", "scripted", "none", "")}}
	if err := place(f, "factory.yaml", "flow/site", &schema.Serve{Default: []string{"openrouter", "home", "claude"}}, nil, s.Steps); err != nil {
		t.Fatal(err)
	}
	g := &gateways{setup: s, at: map[string]gateway.Running{"openrouter": all[0], "home": all[1], "claude": all[2]}}
	for role, want := range map[string]struct{ at, path, model string }{"far": {"openrouter", "/api/v1", "z/glimmer"}, "near": {"home", "/v1", "qwen"}, "plan": {"claude", "", "claude-opus-5-5"}} {
		try, err := g.Begin(ctx, role, role)
		if err != nil {
			t.Fatal(err)
		}
		if got := try.Gateway().URL; got != "http://"+gateway.Host(want.at)+":8443"+want.path {
			t.Errorf("%s is told %s, want the path %q", role, got, want.path)
		}
		if got := engines.Sessions[len(engines.Sessions)-1]; !slices.Equal(got, []string{want.model}) {
			t.Errorf("%s may ask for %q, want %s", role, got, want.model)
		}
		if got := engines.Programs[len(engines.Programs)-1]; got != map[string]string{"far": "opencode", "near": "pi", "plan": "claude-code"}[role] {
			t.Errorf("%s is a session of the program %q", role, got)
		}
	}
	if try, err := g.Begin(ctx, "build", "build"); try != nil || err != nil {
		t.Errorf("a scripted session began at the gateway: %v, %v", try, err)
	}
}

func TestARunWithoutOneIsUnchanged(t *testing.T) {
	t.Parallel()
	scripted := "{ agent: scripted, model: none, options: { script: " + filepath.Join(toySandbox(t), "script.yaml") + " } }"
	o, box, engines := gatewayRun(t, scripted, "")
	engines.NoImage = true // never asked
	r, err := Start(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := r.Runner(ctx, "repos/app"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ScratchRunner(ctx, "notes", "notes"); err != nil {
		t.Fatal(err)
	}
	for _, up := range box.Ups {
		if len(up.Gateways) > 0 {
			t.Errorf("the sandbox %s names a gateway", up.Name)
		}
	}
	if n, _ := engines.Count(); n != 0 || engines.Images != 0 || r.Gateway != nil {
		t.Errorf("%d gateway(s), %d question(s) about the image", n, engines.Images)
	}
}

func TestTheNamesThatAreTheGateways(t *testing.T) {
	t.Parallel()
	own := map[string]schema.Endpoint{"home": {URL: "https://models.example/v1"}, "rack": {URL: "http://rack:8000/v1"}}
	for _, h := range []string{"models.example", "models.example.", "rack", "api.anthropic.com", "API.Anthropic.com", "api.anthropic.com.", "openrouter.ai", "OpenRouter.ai"} {
		if noModelHost(own, "x", []string{"proxy.golang.org", h}) == nil {
			t.Errorf("the host %s is taken", h)
		}
	}
	if err := noModelHost(own, "x", []string{"proxy.golang.org", "docs.anthropic.com", "www.models.example"}); err != nil {
		t.Error(err)
	}
	// An endpoint of the operator's own can go too. One that ygg knows is refused whatever the config has.
	const other = "take endpoints.home out of the config"
	if err := noModelHost(own, "x", []string{"models.example"}); !strings.Contains(err.Error(), other) || !strings.Contains(err.Error(), "under another name") || !strings.Contains(err.Error(), "take the host out") {
		t.Errorf("the ways out: %v", err)
	}
	if err := noModelHost(own, "x", []string{"openrouter.ai"}); strings.Contains(err.Error(), "out of the config") {
		t.Errorf("a way that leads nowhere: %v", err)
	}
	if err := noTakenName(own, []gungnir.Service{{Name: "rack"}}); !strings.Contains(err.Error(), "take endpoints.rack out of the config") {
		t.Errorf("the ways out: %v", err)
	}
	// It names each realm that has the service, and no other.
	has := func(name string, services ...string) *realm.Realm {
		p := &schema.Pack{Services: map[string]schema.PackService{}}
		for _, v := range services {
			p.Services[v] = schema.PackService{}
		}
		return &realm.Realm{Name: name, Pack: p}
	}
	if err := noTakenName(own, []gungnir.Service{{Name: "rack"}}, has("a", "rack"), has("b", "db"), has("c", "rack")); !strings.HasPrefix(err.Error(), "the realms a and c have a service with the name of the host of endpoints.rack,") {
		t.Errorf("the realms: %v", err)
	}
	for _, name := range []string{"ygg-gateway", "ygg-gateway-claude", "YGG-Gateway-home"} {
		if err := noTakenName(own, []gungnir.Service{{Name: "postgres"}, {Name: name}}); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("a service %s of a gateway's name: %v", name, err)
		}
	}
	if err := noTakenName(own, []gungnir.Service{{Name: "gateway"}}); err != nil {
		t.Error(err)
	}
}

// What gives the gateway the token says nothing of what the holder, or the credential's command, wrote.
func TestTheTokensErrorQuotesNothing(t *testing.T) {
	t.Parallel()
	const planted = "made-up-token-planted-5555555555"
	for name, command := range map[string][]string{
		"a command that prints it on standard error and fails": {"sh", "-c", "echo " + planted + " >&2; echo " + planted + "; exit 1"},
		"a holder whose own error holds it":                    {"/nonexistent/" + planted},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var stderr bytes.Buffer
			h := credentials.New(&schema.Factory{Endpoints: map[string]schema.Endpoint{schema.EndpointClaude: {Credential: &schema.CredentialSource{Command: command}}}}, nil, &stderr, false)
			t.Cleanup(h.Close)
			token, err := (&Setup{credentials: h}).gatewayToken(context.Background(), schema.EndpointClaude)
			if err == nil || token != "" {
				t.Fatalf("a token and no error: %q, %v", token, err)
			}
			if strings.Contains(err.Error(), planted) || !strings.Contains(err.Error(), schema.EndpointClaude) {
				t.Errorf("the error: %v", err)
			}
		})
	}
}

// A run keeps its realm. One that began with no gateway and a realm that opens the provider cannot drop the host from
// what it kept, so the refusal of a resume says that a new run is what goes on.
func TestARunThatKeptARealmWithTheProviderIsToldToStartANewOne(t *testing.T) {
	t.Parallel()
	realm := variant(t, "pack.yaml", func(s string) string {
		return strings.Replace(s, "egress: [", "egress: [api.anthropic.com, ", 1)
	})
	scripted := "{ agent: scripted, model: none, options: { script: " + filepath.Join(realm, "script.yaml") + " } }"
	o, box, engines := gatewayRun(t, scripted, "")
	o.Graph = realm
	r, err := Start(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	id := r.State.ID
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	was, err := os.ReadFile(o.Config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(o.Config, []byte(strings.ReplaceAll(string(was), scripted, claudeRole)), 0o600); err != nil {
		t.Fatal(err)
	}
	again, err := OpenWith(ctx, o.Project, id, "", Hooks{Gateways: engines,
		NewSandbox: func(*SandboxSetup, string) (gungnir.Sandbox, error) { return box, nil }}, WithCredentials(o.Credentials))
	if err == nil {
		again.Close()
		t.Fatal("the run was opened")
	}
	for _, want := range []string{"api.anthropic.com", "take the host out", "start a new run"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal %q does not say %q", err, want)
		}
	}
}

// A realm that joined after the start is held to the rule when its sandbox starts. The run has recorded it by then, so
// the refusal says that a new run is what goes on.
func TestARealmThatJoinedAndOpensTheProviderAsksForANewRun(t *testing.T) {
	t.Parallel()
	o, _, _ := gatewayRun(t, claudeRole, "")
	r, err := Start(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	r.Setup.Config.Endpoints["home"] = schema.Endpoint{URL: "http://rack:8000/v1"}
	all := func(Step) bool { return true }
	for host, name := range map[string]string{"api.anthropic.com": "api.anthropic.com", "rack": "endpoints.home"} {
		_, err = r.sessionGateways(ctx, []string{host}, nil, all)
		for _, want := range []string{name, "take the host out", "start a new run"} {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("the refusal %v does not say %q", err, want)
			}
		}
	}
	if _, err = r.sessionGateways(ctx, nil, []gungnir.Service{{Name: "rack"}}, all); err == nil || !strings.Contains(err.Error(), "endpoints.home") {
		t.Errorf("a service with the host of an endpoint: %v", err)
	}
}
