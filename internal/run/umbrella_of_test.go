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
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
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
	if in, out := s.VisibilityOf(api), s.VisibilityOf("repos/api"); in != gungnir.VisibilityPrivate || out != "" {
		t.Errorf("VisibilityOf() = %q of the shop's API and %q of what no umbrella lists", in, out)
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
	if _, _, svcs, err := s.snapshotSandbox(rl, wholeTree); err != nil || serviceNames(svcs) != "postgres="+pgImage+",s3="+s3Image {
		t.Errorf("snapshotSandbox() starts %q, %v; want what the shop and the company each need", serviceNames(svcs), err)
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

// Nobody can say which repositories an umbrella below lists, nor who judges them, while it is not checked out.
func TestAnUmbrellaBelowThatIsNotCheckedOut(t *testing.T) {
	t.Parallel()
	project := treetest.Build(t, exampleStudio())
	o := Options{Project: project, Config: studioStore(t), Graph: "softy"}
	command := "git -C " + project + " submodule update --init -- products/shop"
	if _, err := Prepare(ctx, o); err == nil || !strings.Contains(err.Error(), "the project products/shop: it is not checked out") || !strings.Contains(err.Error(), command) {
		t.Fatalf("Prepare() = %v, want it refused with %q", err, command)
	}
	treetest.Git(t, project, "submodule", "update", "-q", "--init", "--", "products/shop")
	if _, err := Prepare(ctx, o); err != nil {
		t.Errorf("Prepare() = %v after the command, though no leaf of the shop is checked out", err)
	}
}

// A repository that two umbrellas list, or one twice, would be judged by the entry whose path a plan names. So a run refuses it, however the
// two addresses are written.
func TestOneRepositoryListedTwice(t *testing.T) {
	t.Parallel()
	const shop = "products/shop"
	for name, c := range map[string]struct {
		in, path, a string // the umbrella and the repository whose address is a
		other, b    string // the path in the company whose address is b
		want        []string
	}{
		"in two umbrellas":         {shop, "repos/api", "https://example.org/studio/api", "products/site", "git@example.org:Studio/API.git", []string{"products/shop/repos/api", "products/site"}},
		"in one umbrella":          {"", "products/tool", "ssh://git@example.org:2222/studio/api/", "products/site", "https://example.org/studio/api", []string{"products/tool", "products/site"}},
		"an umbrella and its leaf": {"", "products/shop", "https://example.org/studio/shop", "products/site", "https://example.org/studio/shop.git", []string{"products/shop", "products/site"}},
		"relative to its umbrella": {shop, "repos/api", "../site.git", "products/site", "https://example.org/studio/site", []string{"products/shop/repos/api", "products/site"}},
		"two ports of one host":    {shop, "repos/api", "https://example.org:3000/studio/api", "products/site", "https://example.org:4000/studio/api", nil},
		"with a password":          {shop, "repos/api", "https://name:pass-word@example.org/studio/api", "products/site", "https://example.org/studio/api", []string{"products/shop/repos/api", "products/site"}},
		"two repositories":         {shop, "repos/api", "https://example.org/studio/api", "products/site", "https://example.org/studio/site", nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			studio := exampleStudio()
			studio.Children["products/tool"] = studio.Children["products/site"]
			project := cloned(t, studio)
			lgit(t, filepath.Join(project, shop), "remote", "set-url", "origin", "https://example.org/studio/shop")
			address := func(in, p, to string) {
				names := lgit(t, filepath.Join(project, in), "config", "-f", ".gitmodules", "--get-regexp", `\.path$`)
				for line := range strings.Lines(names) {
					if key, at, _ := strings.Cut(strings.TrimSpace(line), " "); at == p {
						lgit(t, filepath.Join(project, in), "config", "-f", ".gitmodules", strings.TrimSuffix(key, "path")+"url", to)
					}
				}
			}
			address(c.in, c.path, c.a)
			address("", c.other, c.b)
			_, err := Prepare(ctx, Options{Project: project, Config: studioStore(t), Graph: "softy"})
			if len(c.want) == 0 {
				if err != nil {
					t.Errorf("Prepare() = %v", err)
				}
				return
			}
			if err != nil && (strings.Contains(err.Error(), "example.org") || strings.Contains(err.Error(), "pass-word")) {
				t.Errorf("Prepare() = %v, which has an address", err)
			}
			for _, w := range append(c.want, "are one repository", "list it once") {
				if err == nil || !strings.Contains(err.Error(), w) {
					t.Errorf("Prepare() = %v, want %q", err, w)
				}
			}
		})
	}
}

// readsChildren are the files that may read the Children of an umbrella, and why.
var readsChildren = map[string]string{
	"internal/run/umbrella.go":           "the one helper",
	"internal/run/prepare.go":            "CheckNewLeaves: the leaves that init is about to make",
	"internal/run/newrun.go":             "what each umbrella of the tree pins now, umbrella by umbrella",
	"internal/run/committed.go":          "the version of a realm that each umbrella of the tree commits, umbrella by umbrella",
	"internal/engine/init.go":            "it makes a new project",
	"internal/services/services.go":      "it is given the umbrella",
	"internal/tree/tree.go":              "it reads the tree",
	"internal/tree/address.go":           "it reads the tree",
	"internal/runcopy/source.go":         "it copies the tree",
	"internal/remote/local.go":           "it makes a repository, for a new project",
	"internal/starter/starter.go":        "it makes a new project",
	"internal/cli/deps.go":               "ygg project deps bump: of no run",
	"internal/routing/wiring.go":         "it reads each umbrella of the tree itself, for the indexes that a run ships",
	"internal/cli/begin_copy.go":         "a run that makes no copy is refused in a project that lists one",
	"internal/cli/runitem.go":            "it reads each umbrella of the tree, before there is a run",
	"internal/private/private.go":        "it reads each umbrella of the tree itself, for the names of what is private",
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

// What an umbrella below pins is compared too, at the commit that the one above pins, and named with its own file.
func TestWhatAnUmbrellaBelowPinsNow(t *testing.T) {
	t.Parallel()
	const shop = "products/shop"
	file := filepath.Join(shop, schema.UmbrellaFile)
	for name, c := range map[string]struct {
		was, now string
		pointer  bool // the company pins the new commit of the shop
		own      bool // so does the run
		gone     bool // the operator's shop lacks the commit
		want     string
	}{
		"another realm":                    {"realm: api", "realm: other", true, false, false, "in what guards: products/shop: children.repos/api.realm (was api, is other) ("},
		"a runtime":                        {"runtime: local", "runtime: cloud", true, false, false, "in what guards: products/shop: runtime (was local, is cloud) ("},
		"the company does not pin it yet":  {"realm: api", "realm: other", false, false, false, ""},
		"the run has it too":               {"realm: api", "realm: other", true, true, false, ""},
		"another version":                  {"realm: api\n    realm_version: 0.1.0", "realm: api\n    realm_version: 0.2.0", true, false, false, ""},
		"a graph, which no run here takes": {"runtime: local", "graph: softy\ngraph_version: 0.1.0\nruntime: local", true, false, false, ""},
		"a commit that is not there":       {"realm: api", "realm: other", true, false, true, "If the commit is not there yet, run: git -C "},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			project := cloned(t, exampleStudio()) // the run's copy
			operator := filepath.Join(t.TempDir(), "operator")
			lgit(t, project, "clone", "-q", "--recurse-submodules", lgit(t, project, "remote", "get-url", "origin"), operator)
			from := madeFrom(t, operator, lgit(t, project, "rev-parse", "HEAD"))
			edit(t, filepath.Join(operator, file), c.was, c.now)
			lgit(t, filepath.Join(operator, shop), "commit", "-q", "-am", "pin")
			if c.pointer {
				lgit(t, operator, "commit", "-q", "-am", "the shop moves")
			}
			if c.own {
				edit(t, filepath.Join(project, file), c.was, c.now)
			}
			if c.gone {
				lgit(t, operator, "update-index", "--cacheinfo", "160000,"+strings.Repeat("a", 40)+","+shop)
				lgit(t, operator, "commit", "-q", "-m", "the shop moves on")
			}
			_, err := newRun{operator: from}.pins(ctx, &State{}, project)
			if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), filepath.Join(operator, file))) {
				t.Errorf("pins() = %v, want %q with the shop's file", err, c.want)
			}
		})
	}
}

// An umbrella that came after the start is compared once the run has it too, as the run has it.
func TestAnUmbrellaBelowThatCameAfterTheStart(t *testing.T) {
	t.Parallel()
	const shop = "products/shop"
	for name, c := range map[string]struct {
		unknown bool // the run does not have it
		change  bool // the operator's shop pins another realm than that of the run
		want    string
	}{
		"as the run has it":        {false, false, ""},
		"another realm":            {false, true, "in what guards: products/shop: children.repos/api.realm (was api, is other) ("},
		"the run does not have it": {true, true, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			project := cloned(t, exampleStudio()) // the run's copy
			whole := lgit(t, project, "rev-parse", "HEAD")
			lgit(t, project, "rm", "-q", "--cached", shop)
			file := filepath.Join(project, schema.UmbrellaFile)
			u, err := schema.LoadUmbrella(project)
			if err != nil {
				t.Fatal(err)
			}
			delete(u.Children, shop)
			if err := u.Save(project); err != nil {
				t.Fatal(err)
			}
			lgit(t, project, "commit", "-q", "-m", "no shop yet", "--", file, shop)
			start := lgit(t, project, "rev-parse", "HEAD")
			lgit(t, project, "revert", "--no-edit", "HEAD")
			if whole == start {
				t.Fatal("the start has the shop")
			}
			operator := filepath.Join(t.TempDir(), "operator")
			lgit(t, project, "clone", "-q", "--recurse-submodules", project, operator)
			from := madeFrom(t, operator, start)
			if c.unknown {
				lgit(t, project, "reset", "-q", "--hard", start)
			}
			if c.change {
				edit(t, filepath.Join(operator, shop, schema.UmbrellaFile), "realm: api", "realm: other")
				lgit(t, filepath.Join(operator, shop), "commit", "-q", "-am", "pin")
				lgit(t, operator, "commit", "-q", "-am", "the shop moves")
			}
			_, err = newRun{operator: from}.pins(ctx, &State{}, project)
			if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
				t.Errorf("pins() = %v, want %q", err, c.want)
			}
		})
	}
}

// A fetch in the folder of an umbrella that is not checked out would be one of the repository above it.
func TestAnUmbrellaBelowThatTheOperatorHasNotCheckedOut(t *testing.T) {
	t.Parallel()
	project := cloned(t, exampleStudio()) // the run's copy
	operator := filepath.Join(t.TempDir(), "operator")
	lgit(t, project, "clone", "-q", lgit(t, project, "remote", "get-url", "origin"), operator)
	_, err := newRun{operator: madeFrom(t, operator, lgit(t, project, "rev-parse", "HEAD"))}.pins(ctx, &State{}, project)
	want := "products/shop is not checked out there. Run: git -C " + operator + " submodule update --init -- products/shop"
	if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "fetch") {
		t.Errorf("pins() = %v, want %q and no fetch", err, want)
	}
}

// A run that keeps its realms names the umbrella whose pin moved.
func TestAKeptPinOfAnUmbrellaBelow(t *testing.T) {
	t.Parallel()
	project := cloned(t, exampleStudio())
	hooks := Hooks{NewSandbox: func(*SandboxSetup, string) (gungnir.Sandbox, error) { return &sandboxfake.Sandbox{}, nil }}
	r, err := Start(ctx, Options{Project: project, Config: studioStore(t), Graph: "softy", Hooks: hooks})
	if err != nil {
		t.Fatalf("Start() = %v", err)
	}
	id := r.State.ID
	r.Close()
	file := filepath.Join(project, "products", "shop", schema.UmbrellaFile)
	edit(t, file, "realm: api\n    realm_version: 0.1.0", "realm: api\n    realm_version: 0.2.0")
	_, err = OpenWith(ctx, project, id, "", hooks)
	if want := "the project now pins 0.2.0 for products/shop/repos/api (" + file + ")"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("Open() = %v, want %q", err, want)
	}
}
