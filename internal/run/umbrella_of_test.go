package run

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// exampleStudio is the example of the change changes-across-repositories: a company with a shop, a project of its own with an API and a
// website that consumes it, and a site, a website that consumes nothing. Each of the two umbrellas pins a runtime realm of its own.
func exampleStudio() treetest.Node {
	leaf := func(realm string, consumes ...string) treetest.Node {
		return treetest.Node{Owner: "example-studio", Visibility: gungnir.VisibilityPrivate, Leaf: true, Pin: treetest.Pin{Realm: realm, Version: "0.1.0"}, Consumes: consumes}
	}
	umbrella := func(runtime string, children map[string]treetest.Node) treetest.Node {
		return withRuntime(treetest.Node{Owner: "example-studio", Visibility: gungnir.VisibilityPrivate, Children: children}, runtime, "0.1.0")
	}
	return umbrella("cloud", map[string]treetest.Node{
		"products/shop": umbrella("local", map[string]treetest.Node{"repos/api": leaf("api"), "repos/web": leaf("web", "repos/api")}),
		"products/site": leaf("web"),
	})
}

// studioStore is a store with the realms of exampleStudio, and a config that names it. A website needs s3 when it consumes nothing, and an
// API needs postgres. The runtime realm of the shop, local, provides postgres, and the company's, cloud, s3.
func studioStore(t *testing.T) (cfg string) {
	t.Helper()
	store := t.TempDir()
	put := func(name, file, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(store, name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(store, name, file), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("softy", "pack.yaml", "name: softy\nversion: 0.1.0\ngraph: graph.yaml\n")
	put("softy", "graph.yaml", "name: softy\nversion: 0.1.0\nschema: 2\nnodes:\n"+
		"  - { id: shop, kind: exec, run: [echo, hi], repo: products/shop/repos/web }\n  - { id: site, kind: exec, run: [echo, hi], repo: products/site }\n")
	recipe := "leaf:\n  description: A leaf.\n  template: templates/app\n  first_commit: [LICENSE]\n  implementer: implementer.md\n  checks: [lint]\n"
	pack := func(name, more string) {
		put(name, "pack.yaml", "name: "+name+"\nversion: 0.1.0\nchecks:\n  lint: [echo, lint]\nsandbox:\n  stack: "+nodeStack+"\n  egress: ["+name+".example.org]\n"+recipe+more)
		put(name, "implementer.md", "Build it.\n")
		put(filepath.Join(name, "templates", "app"), "LICENSE", "None.\n")
		put(filepath.Join(name, "templates", "app"), "openapi.yaml", "openapi: 3.1.0\n")
	}
	pack("api", "  contract: openapi.yaml\nneeds: [postgres]\n")
	pack("web", "  standalone:\n    template: templates/app\n    checks: [lint]\n    needs: [s3]\n")
	runtimeRealm(t, store, "local", "0.1.0", "postgres")
	runtimeRealm(t, store, "cloud", "0.1.0", "s3")
	return sandboxConfig(t, "{ agent: scripted, model: none, options: { script: "+filepath.Join(toySandbox(t), "script.yaml")+" } }",
		"realms:\n  dir: "+store+"\ngraphs:\n  dir: "+store+"\n")
}

// cloned is the root of the tree n with every repository of it checked out, as the copy of a run has them.
func cloned(t *testing.T, n treetest.Node) string {
	t.Helper()
	dir := treetest.Build(t, n)
	treetest.Git(t, dir, "submodule", "update", "-q", "--init", "--recursive")
	return dir
}

func TestALeafHasItsOwnUmbrella(t *testing.T) {
	t.Parallel()
	s, err := Prepare(ctx, Options{Project: cloned(t, exampleStudio()), Config: studioStore(t), Graph: "softy"})
	if err != nil {
		t.Fatalf("Prepare() = %v", err)
	}
	const shop, api, web, site = "products/shop", "products/shop/repos/api", "products/shop/repos/web", "products/site"

	for repo, want := range map[string][2]string{api: {shop, "repos/api"}, web: {shop, "repos/web"}, site: {"", site}, shop: {"", shop}} {
		u, child, c, ok := s.UmbrellaOf(repo)
		if !ok || u.Path != want[0] || child != want[1] || c.Owner != "example-studio" {
			t.Errorf("UmbrellaOf(%s) = %q, %q, %+v, %v; want %q", repo, u.Path, child, c, ok, want)
		}
	}
	for _, repo := range []string{"repos/api", "repos/web", "products/shop/repos", "products/shopkeeper", "products/site/repos/web", ".", ""} {
		if u, child, _, ok := s.UmbrellaOf(repo); ok {
			t.Errorf("UmbrellaOf(%q) = %q, %q; no umbrella lists it", repo, u.Path, child)
		}
	}
	if got, want := s.ProjectLeaves(), []string{api, web, site}; !slices.Equal(got, want) {
		t.Errorf("ProjectLeaves() = %q, want the leaves of the whole tree, %q", got, want)
	}
	if err := s.addLeaf(ctx, api); err != nil {
		t.Errorf("addLeaf(%s) = %v", api, err)
	}
	if err := s.addLeaf(ctx, "repos/api"); err == nil || !strings.Contains(err.Error(), "repos/api is not a leaf of the project") {
		t.Errorf("addLeaf(repos/api) = %v; the company has no such leaf", err)
	}
	if _, err := s.recipeOf(web); err != nil {
		t.Errorf("recipeOf(%s) = %v", web, err)
	}
	if _, err := s.recipeOf("repos/web"); err == nil {
		t.Error("recipeOf(repos/web) found a leaf that the company has not")
	}

	// The site consumes nothing, so it has the standalone shape. What the shop's website consumes is the shop's API.
	for repo, want := range map[string]struct {
		realm      string
		standalone bool
		owners     []string
		services   string
		runtime    string
	}{
		api:  {"api", false, nil, "postgres=" + pgImage, "local"},
		web:  {"web", false, []string{api}, "postgres=" + pgImage, "local"},
		site: {"web", true, nil, "s3=" + s3Image, "cloud"},
	} {
		rl, err := s.RealmOf(repo)
		if err != nil || rl.Name != want.realm || rl.Standalone != want.standalone {
			t.Errorf("RealmOf(%s) = %+v, %v; want %s, standalone %v", repo, rl, err, want.realm, want.standalone)
		}
		if owners, err := s.ContractOwners(repo); err != nil || !slices.Equal(owners, want.owners) {
			t.Errorf("ContractOwners(%s) = %q, %v; want %q", repo, owners, err, want.owners)
		}
		_, _, svcs, err := s.SandboxFor(repo)
		if err != nil || serviceNames(svcs) != want.services {
			t.Errorf("SandboxFor(%s) starts %q, %v; want %s", repo, serviceNames(svcs), err, want.services)
		}
		if rt := s.RuntimeOf(repo); rt == nil || rt.Name != want.runtime {
			t.Errorf("RuntimeOf(%s) = %+v, want %s", repo, rt, want.runtime)
		}
	}
	rl, _ := s.RealmOf(site)
	rl.Acceptance = nodeStack
	if _, _, svcs, err := s.SnapshotSandbox(rl); err != nil || serviceNames(svcs) != "postgres="+pgImage+",s3="+s3Image {
		t.Errorf("SnapshotSandbox() starts %q, %v; want what the shop and the company each need", serviceNames(svcs), err)
	}
}

// The check of a website from before the standalone command looks for an API at repos/api of the website's own umbrella.
func TestTheDefaultAPIIsOfTheLeafsUmbrella(t *testing.T) {
	t.Parallel()
	s, err := Prepare(ctx, Options{Project: cloned(t, exampleStudio()), Config: studioStore(t), Graph: "softy"})
	if err != nil {
		t.Fatalf("Prepare() = %v", err)
	}
	web := s.Realms.Realms["web"] // lint is one command for both shapes
	if err := s.checkStandaloneCommand(web, "products/site", "lint"); err != nil {
		t.Errorf("the site: %v; the company has no repos/api", err)
	}
	err = s.checkStandaloneCommand(web, "products/shop/repos/web", "lint")
	if err == nil || !strings.Contains(err.Error(), "would take products/shop/repos/api for its API") || !strings.Contains(err.Error(), "in products/shop/umbrella.yaml") {
		t.Errorf("the shop's website: %v; want the shop's API and umbrella named", err)
	}
	if err := s.checkConsumesAnAPI(web, "products/shop/repos/web", "lint", nil); err != nil {
		t.Errorf("the shop's website consumes the API at the default place of the shop: %v", err)
	}
}

// The needs of the shop are asked of the shop's runtime realm, and never of the company's.
func TestTheNeedsOfAnUmbrellaAreItsOwn(t *testing.T) {
	t.Parallel()
	studio := exampleStudio()
	shop := studio.Children["products/shop"]
	shop.RuntimePin = treetest.Pin{Realm: "cloud", Version: "0.1.0"}
	studio.Children["products/shop"] = shop
	_, err := Prepare(ctx, Options{Project: cloned(t, studio), Config: studioStore(t), Graph: "softy"})
	if err == nil || !strings.Contains(err.Error(), "products/shop: the realm api needs postgres") || strings.Contains(err.Error(), "needs s3") {
		t.Errorf("Prepare() = %v; want the need of the shop's API unmet, and it alone", err)
	}

	shop.RuntimePin = treetest.Pin{Realm: "web", Version: "0.1.0"}
	studio.Children["products/shop"] = shop
	_, err = Prepare(ctx, Options{Project: cloned(t, studio), Config: studioStore(t), Graph: "softy"})
	if err == nil || !strings.Contains(err.Error(), "the runtime realm of products/shop would be web 0.1.0, which is a build realm") {
		t.Errorf("Prepare() = %v; want the shop's runtime realm refused", err)
	}
}

func TestTwoVersionsOfARealm(t *testing.T) {
	t.Parallel()
	of := func(change func(shop *treetest.Node)) error {
		studio := exampleStudio()
		shop := studio.Children["products/shop"]
		change(&shop)
		studio.Children["products/shop"] = shop
		_, err := Prepare(ctx, Options{Project: cloned(t, studio), Config: studioStore(t), Graph: "softy"})
		return err
	}
	for name, c := range map[string]struct {
		change func(shop *treetest.Node)
		want   []string
	}{
		"a website of each": {func(shop *treetest.Node) {
			web := shop.Children["repos/web"]
			web.Pin.Version = "0.2.0"
			shop.Children["repos/web"] = web
		}, []string{"realm web is pinned at 0.1.0 by products/site (umbrella.yaml) and at 0.2.0 by products/shop/repos/web (products/shop/umbrella.yaml)"}},
		"the runtime realm of each": {func(shop *treetest.Node) { shop.RuntimePin = treetest.Pin{Realm: "cloud", Version: "0.2.0"} },
			[]string{"realm cloud is pinned at 0.1.0 by runtime and at 0.2.0 by runtime of products/shop (products/shop/umbrella.yaml)"}},
	} {
		err := of(c.change)
		for _, w := range c.want {
			if err == nil || !strings.Contains(err.Error(), w) {
				t.Errorf("%s: Prepare() = %v; want %q", name, err, w)
			}
		}
	}
}

// A project whose umbrella below is not checked out runs as before: that one's leaves are none of the run's.
func TestAnUmbrellaBelowThatIsNotCheckedOut(t *testing.T) {
	t.Parallel()
	studio := exampleStudio()
	cfg := graphOnlyStoreWith(t, "  - { id: look, kind: exec, run: [echo, hi], repo: . }\n")
	delete(studio.Children, "products/site")
	studio.RuntimePin = treetest.Pin{}
	s, err := Prepare(ctx, Options{Project: treetest.Build(t, studio), Config: cfg, Graph: "softy"})
	if err != nil {
		t.Fatalf("Prepare() = %v", err)
	}
	if got := s.ProjectLeaves(); len(got) != 0 {
		t.Errorf("ProjectLeaves() = %q", got)
	}
}

// readsChildren are the files that may read the Children of an umbrella, and why.
var readsChildren = map[string]string{
	"internal/run/umbrella.go":           "the one helper",
	"internal/run/prepare.go":            "CheckNewLeaves: the leaves that init is about to make",
	"internal/run/committed.go":          "the version of a realm that each umbrella of the tree commits, umbrella by umbrella",
	"internal/engine/init.go":            "it makes a new project",
	"internal/services/services.go":      "it is given the umbrella",
	"internal/tree/tree.go":              "it reads the tree",
	"internal/runcopy/source.go":         "it copies the tree",
	"internal/remote/local.go":           "it makes a repository, for a new project",
	"internal/starter/starter.go":        "it makes a new project",
	"internal/cli/deps.go":               "ygg project deps bump: of no run",
	"internal/engine/binding.go":         "cross-repo T005, its second pull request",
	"internal/engine/parts.go":           "cross-repo T005, its second pull request",
	"internal/engine/ownercheck.go":      "cross-repo T005, its second pull request",
	"internal/engine/readyviews.go":      "cross-repo T005, its second pull request",
	"internal/engine/realmrules.go":      "cross-repo T005, its second pull request",
	"internal/engine/scenarios.go":       "cross-repo T005, its second pull request",
	"internal/engine/stages.go":          "cross-repo T005, its second pull request",
	"internal/routing/wiring.go":         "cross-repo T005, its second pull request",
	"internal/cli/runitem.go":            "cross-repo T005, its second pull request",
	"internal/tree/treetest/treetest.go": "it makes the trees of tests",
}

// A leaf is judged by the umbrella that lists it, so nothing but UmbrellaOf looks a repository up in the project's own.
func TestNobodyReadsTheProjectsChildren(t *testing.T) {
	t.Parallel()
	found := map[string]bool{}
	err := filepath.WalkDir("..", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if x, ok := n.(*ast.SelectorExpr); ok && x.Sel.Name == "Children" {
				found["internal/"+filepath.ToSlash(strings.TrimPrefix(p, "../"))] = true
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for f := range found {
		if readsChildren[f] == "" {
			t.Errorf("%s reads the children of an umbrella: a leaf may be of an umbrella below the project, so ask Setup.UmbrellaOf", f)
		}
	}
	for f := range readsChildren {
		if !found[f] {
			t.Errorf("%s reads no children any more: take it out of readsChildren", f)
		}
	}
}
