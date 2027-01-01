package run

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/gatewayfake"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
)

// severalPlaces are endpoints of each kind. The credential's command of each writes its name to the file asked. spare serves
// no step.
func severalPlaces(asked, rack string) string {
	from := func(name string) string {
		return "credential: { command: [sh, -c, 'echo " + name + " >>" + asked + "; echo made-up-credential-of-" + name + "'] }"
	}
	models := "models: { glimmer: { context: 32768, output: 4096 } }"
	return `endpoints:
  claude: { ` + from("claude") + ` }
  openrouter: { ` + from("openrouter") + `, models: { glimmer: { as: z/glimmer, context: 32768, output: 4096, price: { input: 1, output: 2 } } } }
  home: { url: 'https://models.example/v1', paid: false, ` + from("home") + `, ` + models + ` }
  rack: { url: 'http://` + rack + `/v1', paid: false, ` + models + ` }
  twin: { url: 'http://` + rack + `/v1', paid: false, ` + from("twin") + `, ` + models + ` }
  spare: { url: 'https://spare.example/v1', paid: false, ` + from("spare") + `, ` + models + ` }
`
}

// at is a step of a session of claude at claude, and of opencode at any other endpoint.
func at(endpoint string, st Step) Step {
	st.Role, st.Endpoint = "implementer", endpoint
	st.Choice.Agent, st.Choice.Model, st.Place.Model = "opencode", "glimmer", "glimmer"
	if endpoint == "claude" {
		st.Choice.Agent, st.Choice.Model, st.Place.Model = "claude-code", "sonnet", "sonnet"
	}
	return st
}

// severalConfig is a config with them, and caps in dollars for the one that is billed by use.
func severalConfig(t *testing.T, implementer, asked, rack, more string) string {
	t.Helper()
	config := sandboxConfig(t, implementer, severalPlaces(asked, rack)+more)
	text := strings.Replace(string(mustRead(t, config)), fullCaps, dollarCaps, 1)
	if err := os.WriteFile(config, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return config
}

// severalRun is a run whose steps are at five endpoints, in every kind of sandbox.
func severalRun(t *testing.T, asked, rack string) (*Run, *sandboxfake.Sandbox, *gatewayfake.Engines) {
	t.Helper()
	config := severalConfig(t, claudeRole, asked, rack, "")
	o, box, engines := gatewayRun(t, claudeRole, "")
	o.Config, o.Credentials = config, holderOf(t, config)
	r, err := Start(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	r.Setup.Steps = []Step{
		at("claude", Step{Name: "notes", Scratch: true}),
		at("home", Step{Name: "screens", Scratch: true}),
		at("claude", Step{Name: "build", Repo: "repos/app"}),
		at("rack", Step{Name: "tasks-build"}), // of a foreach: any leaf
		at("openrouter", Step{Name: "other", Repo: "repos/other"}),
		at("home", Step{Name: "build-spec", Repo: "repos/app", Reviewer: "spec"}),
		at("twin", Step{Name: "tasks-build-spec", Reviewer: "spec"}),
		at("openrouter", Step{Name: "build-code", Repo: "repos/app", Reviewer: "code"}),
		{Name: "script", Repo: "repos/app"},
	}
	return r, box, engines
}

func gatewaysOf(spec gungnir.SandboxSpec) (names []string) {
	for _, g := range spec.Gateways {
		names = append(names, strings.TrimPrefix(g.Name, "ygg-gateway-"))
	}
	return names
}

// sockets are the folders of the run's sockets.
func sockets(t *testing.T, r *Run) []string {
	t.Helper()
	all, err := filepath.Glob(filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "ygg-relay-"+r.State.ID+"-*"))
	if err != nil {
		t.Fatal(err)
	}
	return all
}

func TestOneGatewayForEachEndpoint(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("made up")) }))
	defer server.Close()
	r, box, engines := severalRun(t, filepath.Join(t.TempDir(), "asked"), strings.TrimPrefix(server.URL, "http://"))
	if _, err := r.ScratchRunner(ctx, "notes", "notes"); err != nil {
		t.Fatal(err)
	}
	// All at once, before the first sandbox that can hold a session, and none for the endpoint that serves no step.
	var names []string
	for _, e := range engines.At {
		names = append(names, e.Name)
	}
	if !slices.Equal(names, []string{"claude", "home", "openrouter", "rack", "twin"}) || len(engines.Opened) != 1 {
		t.Fatalf("opened %q in %d call(s)", names, len(engines.Opened))
	}
	if got := gatewaysOf(box.Ups[0]); !slices.Equal(got, []string{"claude"}) {
		t.Errorf("the sandbox of a scratch step at claude names %q", got)
	}
	// Two endpoints at one server of this machine have a socket each, which leads there; the others have none.
	paths := map[string]bool{}
	for _, e := range engines.At {
		if here := e.Name == "rack" || e.Name == "twin"; (e.Socket != "") != here {
			t.Errorf("%s has the socket %q", e.Name, e.Socket)
		} else if here {
			paths[e.Socket] = true
			c := http.Client{Transport: &http.Transport{Dial: func(string, string) (net.Conn, error) { return net.Dial("unix", e.Socket) }}}
			answer, err := c.Get("http://localhost/")
			if err != nil {
				t.Fatalf("%s: %v", e.Name, err)
			}
			answer.Body.Close()
			c.CloseIdleConnections()
		}
	}
	if len(paths) != 2 || len(sockets(t, r)) != 2 {
		t.Errorf("%d socket(s) in %q", len(paths), sockets(t, r))
	}
	// A session begins at the gateway of its step and at no other.
	for step, want := range map[string]string{"notes": "claude", "tasks-build": "rack", "build-spec": "home", "build-code": "openrouter", "tasks-build-spec": "twin"} {
		s, err := r.Gateway.Begin(ctx, step, step)
		if err != nil {
			t.Fatal(err)
		}
		if got := engines.Places[len(engines.Places)-1]; got != want || !strings.HasPrefix(s.Gateway().URL, "http://ygg-gateway-"+want+":8443") {
			t.Errorf("a session of %s began at %s and is told %s, want %s", step, got, s.Gateway().URL, want)
		}
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if opened, closed := engines.Count(); opened != 5 || closed != 5 || len(sockets(t, r)) != 0 {
		t.Errorf("%d opened, %d closed, and the sockets %q are left", opened, closed, sockets(t, r))
	}
}

// Two runs that start at the same time may use one server: each has a gateway and a socket of its own, and the end of one takes
// nothing from the other.
func TestTwoRunsAtOneServer(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("made up")) }))
	defer server.Close()
	type one struct {
		o       Options
		engines *gatewayfake.Engines
		r       *Run
		err     error
	}
	runs := make([]one, 2)
	for i := range runs { // the fixtures one after the other: they may end the test
		o, _, engines := gatewayRun(t, "{ agent: opencode, model: glimmer }", "endpoints:\n  rack: { url: '"+server.URL+"/v1', paid: false, models: { glimmer: { context: 32768, output: 4096 } } }\n")
		o.Credentials = holderOf(t, o.Config)
		runs[i] = one{o: o, engines: engines}
	}
	var both sync.WaitGroup
	for i := range runs {
		both.Go(func() {
			x := &runs[i]
			if x.r, x.err = Start(ctx, x.o); x.err == nil {
				_, x.err = x.r.Runner(ctx, "repos/app")
			}
		})
	}
	both.Wait()
	for _, x := range runs {
		if x.r != nil {
			t.Cleanup(func() { x.r.Close() })
		}
		if x.err != nil {
			t.Fatal(x.err)
		}
	}
	answers := func(e *gatewayfake.Engines) error {
		c := http.Client{Transport: &http.Transport{DisableKeepAlives: true, Dial: func(string, string) (net.Conn, error) { return net.Dial("unix", e.At[0].Socket) }}}
		answer, err := c.Get("http://localhost/")
		if err == nil {
			answer.Body.Close()
		}
		return err
	}
	for _, x := range runs {
		if len(x.engines.At) != 1 || len(sockets(t, x.r)) != 1 {
			t.Fatalf("%d gateways and the sockets %q; want one of each", len(x.engines.At), sockets(t, x.r))
		}
		if err := answers(x.engines); err != nil {
			t.Error(err)
		}
	}
	if err := runs[0].r.Close(); err != nil {
		t.Fatal(err)
	}
	if answers(runs[0].engines) == nil {
		t.Error("the socket of the run that ended still leads to the server")
	}
	if _, closed := runs[1].engines.Count(); closed != 0 || answers(runs[1].engines) != nil {
		t.Errorf("the end of one run took the other's way to the server: %d gateways closed, %v", closed, answers(runs[1].engines))
	}
}

func TestACredentialReachesItsGatewayAlone(t *testing.T) {
	t.Parallel()
	asked := filepath.Join(t.TempDir(), "asked")
	r, box, engines := severalRun(t, asked, "127.0.0.1:18081")
	for range 2 {
		if _, err := r.ScratchRunner(ctx, "notes", "notes"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.Runner(ctx, "repos/app"); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"claude": "made-up-credential-of-claude", "home": "made-up-credential-of-home",
		"openrouter": "made-up-credential-of-openrouter", "twin": "made-up-credential-of-twin", "rack": ""}
	for i, e := range engines.At {
		if engines.Tokens[i] != want[e.Name] || (e.Token == nil) != (e.Name == "rack") {
			t.Errorf("the gateway of %s was not given its own credential alone", e.Name)
		}
	}
	// Each command ran once, and that of the endpoint that no step uses never did.
	ran := strings.Fields(string(mustRead(t, asked)))
	slices.Sort(ran)
	if !slices.Equal(ran, []string{"claude", "home", "openrouter", "twin"}) {
		t.Errorf("the commands of %q ran", ran)
	}
	// No sandbox and no record holds one.
	for _, up := range box.Ups {
		for _, text := range append(slices.Clone(up.Egress), up.Stack) {
			if strings.Contains(text, "made-up-credential") {
				t.Errorf("the sandbox %s is told a credential", up.Name)
			}
		}
	}
	for _, file := range []string{"run.json", "ledger.jsonl"} {
		if strings.Contains(string(mustRead(t, filepath.Join(r.Dir, file))), "made-up-credential") {
			t.Errorf("%s holds a credential", file)
		}
	}
}

// The end of one gateway for good ends its own sessions alone, and then no session of the run begins. A restart that ygg
// can make is seen by nobody here (internal/gateway, TestOneOfSeveralEnds).
func TestARestartOfOne(t *testing.T) {
	t.Parallel()
	r, _, engines := severalRun(t, filepath.Join(t.TempDir(), "asked"), "127.0.0.1:18081")
	if _, err := r.ScratchRunner(ctx, "notes", "notes"); err != nil {
		t.Fatal(err)
	}
	ended := func(c <-chan struct{}) bool {
		select {
		case <-c:
			return true
		default:
			return false
		}
	}
	engines.GiveUp("home")
	for step, want := range map[string]bool{"notes": false, "build-spec": true, "tasks-build": false, "script": false} {
		if got := ended(r.Gateway.GivenUp(step)); got != want {
			t.Errorf("the sessions of %s end: %v, want %v", step, got, want)
		}
	}
	if ended(r.Gateway.Rejected()) || r.Gateway.RejectedAt() != "" {
		t.Error("a gateway that was lost reads as a credential that was rejected")
	}
	for _, step := range []string{"notes", "build-spec"} {
		if _, err := r.Gateway.Begin(ctx, step, step); !errors.Is(err, gateway.ErrGivenUp) || !strings.Contains(err.Error(), "home") {
			t.Errorf("a session of %s began after a gateway was lost: %v", step, err)
		}
	}
	engines.Reject("openrouter")
	<-r.Gateway.Rejected()
	if got := r.Gateway.RejectedAt(); got != "openrouter" {
		t.Errorf("rejected at %q", got)
	}
}

// What a ygg that was killed left of the sockets goes before the new ones are made, also when no gateway is left of it, and
// a socket that cannot be made stops the run with no gateway and nothing left.
func TestTheSocketsThatAKilledYggLeft(t *testing.T) {
	t.Parallel()
	r, _, engines := severalRun(t, filepath.Join(t.TempDir(), "asked"), "127.0.0.1:18081")
	left := filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "ygg-relay-"+r.State.ID+"-00000000")
	if err := os.Mkdir(left, 0o700); err != nil {
		t.Fatal(err)
	}
	engines.OnOpen = func() error {
		if _, err := os.Stat(left); err == nil {
			t.Error("the old folder is there when the gateways open")
		}
		return errors.New("made-up engine failure")
	}
	if _, err := r.ScratchRunner(ctx, "notes", "notes"); err == nil || !strings.Contains(err.Error(), "made-up engine failure") {
		t.Errorf("the sandbox started: %v", err)
	}
	if got := sockets(t, r); len(got) != 0 {
		t.Errorf("left: %q", got)
	}
}

// When the second socket cannot be made, the first goes too, and no gateway asks for a credential.
func TestTheSecondSocketFails(t *testing.T) {
	t.Parallel()
	r, _, engines := severalRun(t, filepath.Join(t.TempDir(), "asked"), "127.0.0.1:18081")
	twin := r.Setup.Config.Endpoints["twin"]
	twin.URL = "https://127.0.0.1:18081/v1" // after rack, and refused there
	r.Setup.Config.Endpoints["twin"] = twin
	if _, err := r.ScratchRunner(ctx, "notes", "notes"); err == nil || !strings.Contains(err.Error(), "endpoints.twin: ") {
		t.Errorf("the sandbox started: %v", err)
	}
	if got := sockets(t, r); len(got) != 0 {
		t.Errorf("left: %q", got)
	}
	if len(engines.Opened) != 0 {
		t.Error("the gateways were opened")
	}
	// This ygg does not try again, also when it could by now: each session that waits would ask for the credentials again.
	twin.URL = "http://127.0.0.1:18081/v1"
	r.Setup.Config.Endpoints["twin"] = twin
	if _, err := r.ScratchRunner(ctx, "notes", "notes"); err == nil || !strings.Contains(err.Error(), "endpoints.twin: ") || len(engines.Opened) != 0 {
		t.Errorf("the second sandbox: %v, after %d openings", err, len(engines.Opened))
	}
}

func TestTheGatewaysCloseBeforeTheirSockets(t *testing.T) {
	t.Parallel()
	r, _, engines := severalRun(t, filepath.Join(t.TempDir(), "asked"), "127.0.0.1:18081")
	if _, err := r.ScratchRunner(ctx, "notes", "notes"); err != nil {
		t.Fatal(err)
	}
	engines.OnClose = func() {
		if n := len(sockets(t, r)); n != 2 {
			t.Errorf("%d sockets while a gateway closes, want both", n)
		}
	}
	if err := r.Close(); err != nil {
		t.Error(err)
	}
	if got := sockets(t, r); engines.Closed != 5 || len(got) != 0 {
		t.Errorf("%d gateways closed, and left: %q", engines.Closed, got)
	}
}

// serial: sets XDG_RUNTIME_DIR.
func TestNoSocketNoCredential(t *testing.T) {
	asked := filepath.Join(t.TempDir(), "asked")
	config := severalConfig(t, "{ agent: opencode, model: glimmer }", asked, "127.0.0.1:18081", "serve: { default: [twin] }\n")
	o, _, engines := gatewayRun(t, claudeRole, "")
	o.Config, o.Credentials = config, holderOf(t, config)
	t.Setenv("XDG_RUNTIME_DIR", "")
	r, err := Start(ctx, o)
	if err == nil {
		r.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "endpoints.twin: ") || !strings.Contains(err.Error(), "XDG_RUNTIME_DIR is not set") {
		t.Errorf("Start() = %v", err)
	}
	if _, serr := os.Stat(asked); serr == nil || engines.Images != 0 {
		t.Error("a credential was asked for, or the engine")
	}
}

func TestASmallRequestGoesToThePlaceOfItsStep(t *testing.T) {
	t.Parallel()
	r, _, engines := severalRun(t, filepath.Join(t.TempDir(), "asked"), "127.0.0.1:18081")
	r.Setup.Steps[3].Place.Effort = "high"
	if _, err := r.ScratchRunner(ctx, "notes", "notes"); err != nil {
		t.Fatal(err)
	}
	for _, step := range []string{"notes", "tasks-build", "other"} {
		if a, err := r.Gateway.Small(ctx, step); err != nil || !a.Passed {
			t.Errorf("Small(%s) = %+v, %v", step, a, err)
		}
	}
	full, err := gatewayModels(r.Setup.Steps[0])
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"claude claude-code " + full[0], "rack opencode glimmer high", "openrouter opencode glimmer"}
	if !slices.Equal(engines.Smalls, want) {
		t.Errorf("asked for %q, want %q", engines.Smalls, want)
	}
	if _, err := r.Gateway.Small(ctx, "script"); err == nil {
		t.Error("a step that asks no model has a small request")
	}
}

// Sessions that begin side by side wait for one call, and an interrupt is not kept as its result.
func TestBeforeSessions(t *testing.T) {
	t.Parallel()
	var r Run
	stopped, cancel := context.WithCancel(ctx)
	if err := r.BeforeSessions(stopped, func() error { cancel(); return errors.New("made up") }); !errors.Is(err, context.Canceled) {
		t.Errorf("BeforeSessions() = %v, want the interrupt", err)
	}
	calls, out := 0, make(chan error)
	for range 5 {
		go func() { out <- r.BeforeSessions(ctx, func() error { calls++; return errors.New("made up") }) }()
	}
	for range 5 {
		if err := <-out; err == nil || err.Error() != "made up" {
			t.Errorf("BeforeSessions() = %v", err)
		}
	}
	if calls != 1 {
		t.Errorf("%d calls", calls)
	}
}
