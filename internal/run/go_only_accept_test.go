package run

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// goOnlyRun starts a run of a project with one leaf, an API of helheim-go and no web leaf, on a graph whose pointer
// move runs the acceptance check accept (change 2026-12-17-go-only-accept, GA-T03). With accept, the API's realm
// defines it and names an acceptance stack, as the real realm does since its version 0.3.0.
func goOnlyRun(t *testing.T, accept bool) error {
	t.Helper()
	store := t.TempDir()
	sandboxRealm(t, store, "midgard-react", "0.1.0", nodeStack, "registry.npmjs.org", "")
	sandboxRealm(t, store, "helheim-go", "0.3.0", nodeStack, "proxy.golang.org, sum.golang.org", apiServices)
	// The graph is the web realm's, bound to the one leaf, and its move runs accept: the project has no web leaf to define it.
	graph := filepath.Join(store, "midgard-react", "graph.yaml")
	b, err := os.ReadFile(graph)
	if err != nil {
		t.Fatal(err)
	}
	g := strings.ReplaceAll(string(b), "repos/app", "repos/api")
	g = strings.Replace(g, "kind: pointer, repo: repos/api, checks: [unit] }", "kind: pointer, repo: repos/api, checks: [unit], acceptance: [accept] }", 1)
	if err := os.WriteFile(graph, []byte(g), 0o644); err != nil {
		t.Fatal(err)
	}
	if accept {
		withAcceptance(t, store, "helheim-go")
		replaceIn(t, filepath.Join(store, "helheim-go", "pack.yaml"), "checks:\n", "checks:\n  accept: [\"true\"]\n")
	}
	root := treetest.Node{Owner: "ouroboric-dev", Visibility: "private", GraphPin: treetest.Pin{Realm: "midgard-react", Version: "0.1.0"}, Children: map[string]treetest.Node{
		"repos/api": {Owner: "ouroboric-dev", Visibility: "private", Leaf: true, Pin: treetest.Pin{Realm: "helheim-go", Version: "0.3.0"}},
	}}
	h := Hooks{NewSandbox: func(*SandboxSetup, string) (gungnir.Sandbox, error) { return &sandboxfake.Sandbox{}, nil }}
	script := "{ agent: scripted, model: none, options: { script: " + filepath.Join(toySandbox(t), "script.yaml") + " } }"
	r, err := Start(ctx, Options{Project: treetest.Build(t, root), Config: sandboxConfig(t, script, "realms:\n  dir: "+store+"\ngraphs:\n  dir: "+store+"\n"), Graph: "midgard-react", Hooks: h})
	if err == nil {
		t.Cleanup(func() { r.Close() })
	}
	return err
}

// A project with an API and no web leaf starts when the API's realm defines accept and names an acceptance stack, and is
// refused when no realm does: the refusal stays, the realm gets the check, and no check is weakened.
func TestAGoOnlyProjectStartsWhenItsRealmDefinesAccept(t *testing.T) {
	t.Parallel()
	if err := goOnlyRun(t, true); err != nil {
		t.Errorf("an API leaf whose realm defines accept: %v", err)
	}
	err := goOnlyRun(t, false)
	if err == nil || !strings.Contains(err.Error(), "no realm of this project has an acceptance check accept") {
		t.Errorf("an API leaf whose realm has no accept: %v; want the refusal that names the check", err)
	}
}
