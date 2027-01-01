package run

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/gatewayfake"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
)

// gatewayStudio is a run on exampleStudio with a session of Claude Code. edits are changes of the packs, by the name of the realm.
func gatewayStudio(t *testing.T, edits map[string][]string) (Options, *sandboxfake.Sandbox, *gatewayfake.Engines) {
	t.Helper()
	cfg := studioStore(t)
	edit := func(file string, oldNew ...string) {
		t.Helper()
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < len(oldNew); i += 2 {
			if !strings.Contains(string(b), oldNew[i]) {
				t.Fatalf("%s has no %q:\n%s", file, oldNew[i], b)
			}
		}
		if err := os.WriteFile(file, []byte(strings.NewReplacer(oldNew...).Replace(string(b))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	_, store, _ := strings.Cut(string(b), "realms:\n  dir: ")
	store, _, _ = strings.Cut(store, "\n")
	script := filepath.Join(toySandbox(t), "script.yaml")
	edit(cfg, "  implementer: { agent: scripted, model: none, options: { script: "+script+" } }", "  implementer: "+claudeRole)
	edit(filepath.Join(store, "softy", "graph.yaml"), "nodes:\n",
		"nodes:\n  - { id: note, kind: agent, role: implementer, prompt: p.md, scratch: true, input: [rejection], output: ygg.implement/v1 }\n")
	if err := os.WriteFile(filepath.Join(store, "softy", "p.md"), []byte("Write a note.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, oldNew := range edits {
		edit(filepath.Join(store, name, "pack.yaml"), oldNew...)
	}
	box, engines := &sandboxfake.Sandbox{}, &gatewayfake.Engines{}
	h := Hooks{NewSandbox: func(*SandboxSetup, string) (gungnir.Sandbox, error) { return box, nil }, Gateways: engines}
	return Options{Project: cloned(t, exampleStudio()), Config: cfg, Graph: "softy", Credentials: madeUpCredentials(t), Hooks: h}, box, engines
}

// service is the block of a realm that brings this service.
func service(name string) string {
	return "services:\n  " + name + ":\n    image: " + pgImage + "\n    ports: [5432]\n"
}

// A leaf of a project below gets the run's one gateway, as a leaf of the project does. The API of the shop may have a service
// s3 that is not the one of the site: no sandbox of a leaf holds both.
func TestALeafBelowGetsTheGateway(t *testing.T) {
	t.Parallel()
	o, box, engines := gatewayStudio(t, map[string][]string{"api": {"needs: [postgres]\n", "needs: [postgres]\n" + service("s3")}})
	r, err := Start(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	r.Setup.Steps = append(r.Setup.Steps, at("claude", Step{Name: "tasks-build"}), at("claude", Step{Name: "tasks-build-spec", Reviewer: "spec"}))
	leaves := []string{"products/shop/repos/web", "products/site"}
	for _, leaf := range leaves {
		if _, err := r.Runner(ctx, leaf); err != nil {
			t.Fatal(err)
		}
		if _, err := r.ReviewRunner(ctx, leaf, "spec", nil); err != nil {
			t.Fatal(err)
		}
	}
	if len(box.Ups) != 2*len(leaves) {
		t.Fatalf("%d sandboxes", len(box.Ups))
	}
	for _, up := range box.Ups {
		if len(up.Gateways) == 0 {
			t.Errorf("the sandbox %s names no gateway", up.Name)
		}
	}
	if n, _ := engines.Count(); n != 1 {
		t.Errorf("%d gateways", n)
	}
}

// What a realm of a project below may not have is refused at the start, before the token is asked for.
func TestTheGatewayRefusesARealmOfAProjectBelow(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		edits map[string][]string
		want  []string
	}{
		"a service with the gateway's name": {map[string][]string{"api": {"needs: [postgres]\n", "needs: [postgres]\n" + service(gateway.Host("claude"))}},
			[]string{"products/shop: ", "the realm api has a service named " + gateway.Host("claude")}},
		"the same in the project": {map[string][]string{"web": {"checks:\n", service(gateway.Host("claude")) + "checks:\n"}},
			[]string{"the realm web has a service named " + gateway.Host("claude")}},
		"the provider's host":     {map[string][]string{"api": {"egress: [", "egress: [api.anthropic.com, "}}, []string{"the realm api", "api.anthropic.com"}},
		"the host of an endpoint": {map[string][]string{"api": {"egress: [", "egress: [models.example, "}}, []string{"the realm api", "endpoints.home"}},
		"a service with the host of an endpoint": {map[string][]string{"api": {"needs: [postgres]\n", "needs: [postgres]\n" + service("rack")}},
			[]string{"products/shop: ", "endpoints.rack"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o, box, engines := gatewayStudio(t, c.edits)
			models := "paid: false, models: { glimmer: { context: 32768, output: 4096 } } }\n"
			config := strings.Replace(string(mustRead(t, o.Config)), "  claude: {}\n", "  claude: {}\n  home: { url: 'https://models.example/v1', "+models+
				"  rack: { url: 'http://rack:8000/v1', "+models, 1)
			if err := os.WriteFile(o.Config, []byte(config), 0o600); err != nil {
				t.Fatal(err)
			}
			r, err := Start(ctx, o)
			if err == nil {
				r.Close()
				t.Fatal("the run started")
			}
			for _, w := range c.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("the refusal %q does not say %q", err, w)
				}
			}
			if n, _ := engines.Count(); n != 0 || len(box.Ups) != 0 {
				t.Errorf("something was started: %d gateway(s), %d sandbox(es)", n, len(box.Ups))
			}
		})
	}
}

// A run that is taken up again stops the sandbox of a leaf below that a killed ygg left, and opens a gateway for the next one.
func TestAResumeStopsWhatALeafBelowLeft(t *testing.T) {
	t.Parallel()
	o, box, engines := gatewayStudio(t, nil)
	r, err := Start(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	const web = "products/shop/repos/web"
	inLeaves := at("claude", Step{Name: "tasks-build"})
	r.Setup.Steps = append(r.Setup.Steps, inLeaves)
	if _, err := r.Runner(ctx, web); err != nil {
		t.Fatal(err)
	}
	left := r.State.Sandboxes[web]
	r.Close() // as if ygg died: the sandbox is still in run.json
	r, err = OpenWith(ctx, o.Project, r.State.ID, "", o.Hooks, WithCredentials(madeUpCredentials(t)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	if len(box.Downs) != 1 || box.Downs[0].Name != left.Name || len(r.State.Sandboxes) != 0 {
		t.Errorf("stopped %+v, want %+v; still recorded: %v", box.Downs, left, r.State.Sandboxes)
	}
	r.Setup.Steps = append(r.Setup.Steps, inLeaves)
	if _, err := r.Runner(ctx, web); err != nil {
		t.Fatal(err)
	}
	if n, _ := engines.Count(); n != 2 || len(box.Ups) != 2 || len(box.Ups[1].Gateways) == 0 {
		t.Errorf("%d gateways and %d sandboxes; the second names %+v", n, len(box.Ups), box.Ups[len(box.Ups)-1].Gateways)
	}
}

// A realm that joined after the start is held to the rule on the gateway's name when its sandbox starts, before the token is asked for.
func TestARealmThatJoinedMayNotHaveTheGatewaysName(t *testing.T) {
	t.Parallel()
	o, box, engines := gatewayStudio(t, nil)
	r, err := Start(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	// The start did not see this service, as it does not see the realm of a leaf that the run adds.
	r.Setup.Realms.Realms["api"].Pack.Services = map[string]schema.PackService{gateway.Host("claude"): {Image: pgImage, Ports: []int{5432}}}
	_, err = r.Runner(ctx, "products/shop/repos/web")
	if want := "the realm api has a service named " + gateway.Host("claude"); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("Runner() = %v, want %q", err, want)
	}
	if n, _ := engines.Count(); n != 0 || len(box.Ups) != 0 {
		t.Errorf("something was started: %d gateway(s), %d sandbox(es)", n, len(box.Ups))
	}
}
