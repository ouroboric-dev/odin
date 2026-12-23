package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/starter/startertest"
)

// standaloneInitRealm is the test realm vanaheim-toy 0.1.0: a leaf with an API is made from templates/api, a standalone
// one from templates/site, each with its own AGENTS.md, Containerfile and dev container.
func standaloneInitRealm() realmFiles {
	pack := "checks:\n  unit: [echo, unit]\n  lint: [echo, lint]\n" +
		"leaf:\n  description: A leaf.\n  template: templates/api\n  first_commit: [LICENSE]\n  implementer: prompts/implementer.md\n  checks: [unit]\n" +
		"  make:\n    lint: make-lint-api\n    test: make-test-api\n" +
		"  standalone:\n    template: templates/site\n    needs: []\n    settings:\n      PORT:\n        value: \"3000\"\n" +
		"    make:\n      lint: make-lint-site\n      test: make-test-site\n    checks: [lint]\n    commands:\n      lint: [echo, site-lint]\n" +
		"needs: [s3]\nsettings:\n  PORT:\n    value: \"8080\"\n"
	return realmFiles{name: "vanaheim-toy", version: "0.1.0", pack: pack, files: map[string]string{
		"prompts/implementer.md": "Build it.\n", "p.md": "Graph prompt.\n",
		"templates/api/LICENSE": "api licence\n", "templates/api/api-only.txt": "api\n", "templates/api/AGENTS.md": "rules of the api\n",
		"templates/api/Containerfile":                   "FROM scratch\n",
		"templates/api/.devcontainer/devcontainer.json": startertest.DevContainer("api", startertest.APIImage),
		"templates/site/LICENSE":                        "site licence\n", "templates/site/site.txt": "site\n", "templates/site/AGENTS.md": "rules of the site\n",
		"templates/site/Containerfile":                   "FROM scratch\n",
		"templates/site/.devcontainer/devcontainer.json": startertest.DevContainer("site", startertest.WebImage)}}
}

const standaloneSite = "leaves:\n  apps/site:\n    realm: vanaheim-toy\n    realm_version: 0.1.0\n    description: The site.\n    consumes: []\n"

const standaloneWeb = `leaves:
  services/api:
    realm: vanaheim-toy
    realm_version: 0.1.0
    description: The API.
  apps/web:
    realm: vanaheim-toy
    realm_version: 0.1.0
    description: The web app.
    consumes: [services/api]
`

// runtimeStarter is a runtime realm with starter files, so init checks the leaves' templates for them.
func runtimeStarter(t *testing.T) realmFiles {
	t.Helper()
	return realmFiles{name: "niflheim-local", version: "0.2.0", files: startertest.Realm(t, "niflheim-local")}
}

func leafTree(t *testing.T, r *run.Run, p, rev string) string {
	t.Helper()
	l, err := r.Leaf(p)
	if err != nil {
		t.Fatal(err)
	}
	out, err := l.Git(context.Background(), "ls-tree", "-r", "--name-only", rev)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestInitCreatesAStandaloneLeafFromTheStandaloneTemplate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// A leaf that consumes none: the first commit and the template commit are the standalone template's.
	r := initRun(t, standaloneSite, standaloneInitRealm())
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	l, _ := r.Leaf("apps/site")
	if first := git1(t, l.Dir(), "show", "HEAD~1:LICENSE"); first != "site licence" {
		t.Errorf("the first commit's LICENSE = %q; want the standalone template's", first)
	}
	if tree := leafTree(t, r, "apps/site", "HEAD~1"); tree != "LICENSE" {
		t.Errorf("the first commit holds %q; want the first_commit files alone", tree)
	}
	tree := leafTree(t, r, "apps/site", "main")
	if !strings.Contains(tree, "site.txt") || strings.Contains(tree, "api-only.txt") {
		t.Errorf("the template commit holds %q; want site.txt and no api-only.txt", tree)
	}
	if b, _ := os.ReadFile(filepath.Join(l.Dir(), "AGENTS.md")); string(b) != "rules of the site\n" {
		t.Errorf("AGENTS.md = %q; want the standalone template's", b)
	}

	// A leaf with an API: the pack's template, two commits as before.
	r = initRun(t, runtimeLine("niflheim-local", "0.1.0")+standaloneWeb, standaloneInitRealm(), runtimeFiles("niflheim-local", "0.1.0", "s3"))
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() with an API = %+v, %v", out, err)
	}
	tree = leafTree(t, r, "apps/web", "main")
	if !strings.Contains(tree, "api-only.txt") || strings.Contains(tree, "site.txt") {
		t.Errorf("the template commit of apps/web holds %q; want api-only.txt and no site.txt", tree)
	}
	l, _ = r.Leaf("apps/web")
	if n := git1(t, l.Dir(), "rev-list", "--count", "main"); n != "2" {
		t.Errorf("apps/web has %s commits; want 2", n)
	}
	if first := git1(t, l.Dir(), "show", "HEAD~1:LICENSE"); first != "api licence" {
		t.Errorf("the first commit's LICENSE = %q; want the template's", first)
	}
}

func TestInitAsksOnlyTheNeedsOfTheShapesTheLeavesHave(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	runtime := realmFiles{name: "niflheim-local", version: "0.1.0", pack: "services: {}\nprovides: {}\n"} // provides nothing
	r := initRun(t, runtimeLine("niflheim-local", "0.1.0")+standaloneSite, standaloneInitRealm(), runtime)
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; the standalone leaf needs nothing", out, err)
	}
	if _, err := r.Leaf("apps/site"); err != nil {
		t.Errorf("the leaf was not created: %v", err)
	}

	// An unmet need of the standalone shape fails, and nothing is created.
	pack := strings.Replace(standaloneInitRealm().pack, "needs: []", "needs: [postgres]", 1)
	needy := standaloneInitRealm()
	needy.pack = pack
	r = initRun(t, runtimeLine("niflheim-local", "0.1.0")+standaloneSite, needy, runtime)
	out, err := Advance(ctx, r)
	unmetIn(t, "standalone need", out, err, "postgres", "vanaheim-toy")
	if u, _ := schema.LoadUmbrella(r.Project); len(u.Children) != 0 {
		t.Errorf("a refused init created %+v", u.Children)
	}
}

func TestInitRefusesATemplateWithNoContainerfileBeforeItCreatesALeaf(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, c := range []struct{ name, leaves, drop, want string }{
		{"standalone", standaloneSite, "templates/site/Containerfile", "apps/site: the leaf template of the realm vanaheim-toy 0.1.0 has no Containerfile"},
		{"with an API", standaloneWeb, "templates/api/Containerfile", "the leaf template of the realm vanaheim-toy 0.1.0 has no Containerfile"},
	} {
		rf := standaloneInitRealm()
		delete(rf.files, c.drop)
		r := initRun(t, runtimeLine("niflheim-local", "0.2.0")+c.leaves, rf, runtimeStarter(t))
		out, err := Advance(ctx, r)
		if err != nil || out.Status != run.StatusFailed || out.Err == nil || !strings.Contains(out.Err.Error(), c.want) {
			t.Errorf("%s: Advance() = %+v, %v; want %q", c.name, out, err, c.want)
			continue
		}
		if u, _ := schema.LoadUmbrella(r.Project); len(u.Children) != 0 {
			t.Errorf("%s: a refused init created %+v", c.name, u.Children)
		}
	}
}

func TestInitStillRefusesToRewireALeafThatExists(t *testing.T) {
	t.Parallel()
	r := startRealms(t, realmsSetup{nodes: initNode, script: "steps: {}\n", realms: []realmFiles{standaloneInitRealm()},
		leaves:   map[string]string{"apps/site": "vanaheim-toy", "services/api": "vanaheim-toy"},
		consumes: map[string][]string{"apps/site": {}}})
	writeLeaves(t, r, "leaves:\n  services/api:\n    realm: vanaheim-toy\n    realm_version: 0.1.0\n    description: The API.\n"+
		"  apps/site:\n    realm: vanaheim-toy\n    realm_version: 0.1.0\n    description: The site.\n    consumes: [services/api]\n")
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusFailed || out.Err == nil || !strings.Contains(out.Err.Error(), "rewiring a leaf that exists is not something a run does") {
		t.Errorf("Advance() = %+v, %v; want the refusal to rewire", out, err)
	}
}
