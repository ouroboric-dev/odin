package run

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

const shapedPack = `name: shaped
version: 0.1.0
graph: graph.yaml
checks:
  unit: [echo, unit]
  e2e: [echo, e2e]
  lint: [echo, pack-lint]
  prerender: [echo, pack-prerender]
leaf:
  description: The shaped leaf.
  template: templates/app
  first_commit: [LICENSE]
  implementer: prompts/implementer.md
  checks: [lint]
  standalone:
    template: templates/app
    checks: [lint, prerender]
    commands:
      prerender: [/opt/ygg/checks/prerender.sh]
      smoke: [echo, smoke]
`

// shapedSetup prepares a run of a project with a standalone leaf (apps/site), a leaf with an API (apps/web) and the
// API (services/api), all pinned to one realm whose pack has a standalone block.
func shapedSetup(t *testing.T) *Setup {
	t.Helper()
	store, cfg := realmStore(t, map[string]string{"shaped": "0.1.0"})
	dir := filepath.Join(store, "shaped")
	if err := os.WriteFile(filepath.Join(dir, "pack.yaml"), []byte(shapedPack), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "prompts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "prompts", "implementer.md"), []byte("Build it.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := pinned("shaped", "0.1.0", nil)
	pin := treetest.Pin{Realm: "shaped", Version: "0.1.0"}
	for path, consumes := range map[string][]string{"apps/site": {}, "apps/web": {"services/api"}, "services/api": nil, "repos/app": {"services/api"}} {
		root.Children[path] = treetest.Node{Owner: "ouroboric-dev", Visibility: "private", Leaf: true, Pin: pin, Consumes: consumes}
	}
	s, err := Prepare(ctx, Options{Project: treetest.Build(t, root), Config: cfg, Graph: "shaped"})
	if err != nil {
		t.Fatalf("Prepare() = %v", err)
	}
	return s
}

func TestAStandaloneLeafIsReadFromTheStandaloneShape(t *testing.T) {
	t.Parallel()
	s := shapedSetup(t)

	site, err := s.RealmOf("apps/site")
	if err != nil || !site.Standalone {
		t.Fatalf("RealmOf(apps/site) = %+v, %v; a leaf that consumes none has the standalone shape", site, err)
	}
	web, err := s.RealmOf("apps/web")
	if err != nil || web.Standalone || !reflect.DeepEqual(web.Pack.Leaf.Checks, []string{"lint"}) {
		t.Fatalf("RealmOf(apps/web) = %+v, %v; a leaf with an API has the shape with an API", web, err)
	}

	n, err := s.NodeRealm(schema.Node{ID: "implement", Kind: schema.KindLoop, Repo: "apps/site", Realm: "shaped"})
	if err != nil || !n.Standalone {
		t.Errorf("NodeRealm(a loop on apps/site) = %+v, %v; want the standalone shape", n, err)
	}
	n, err = s.NodeRealm(schema.Node{ID: "implement", Kind: schema.KindLoop, Repo: "apps/web", Realm: "shaped"})
	if err != nil || n.Standalone {
		t.Errorf("NodeRealm(a loop on apps/web) = %+v, %v; want the shape with an API", n, err)
	}

	rec, err := s.recipeOf("apps/site")
	if err != nil || !reflect.DeepEqual(rec.Checks, []string{"lint", "prerender"}) {
		t.Errorf("recipeOf(apps/site) = %+v, %v; want the ladder [lint prerender]", rec, err)
	}
	rec, err = s.recipeOf("apps/web")
	if err != nil || !reflect.DeepEqual(rec.Checks, []string{"lint"}) {
		t.Errorf("recipeOf(apps/web) = %+v, %v; want leaf.checks", rec, err)
	}
}

func TestACreatedLeafsCheckIsDefinedByEitherShapeOfItsRealm(t *testing.T) {
	t.Parallel()
	s := shapedSetup(t)
	s.Create = []string{"apps/new"} // the run creates it: its consumes is not known yet
	node := func(check string) schema.Node {
		return schema.Node{ID: "land", Kind: schema.KindMerge, Repo: "apps/new", Realm: "shaped", Checks: []string{check}}
	}
	for _, check := range []string{"lint", "smoke"} { // the pack's, and the one only the standalone shape defines
		if err := s.checkNode(ctx, "graph.yaml", node(check)); err != nil {
			t.Errorf("checkNode(%s) = %v; either shape of the realm defines it", check, err)
		}
	}
	if err := s.checkNode(ctx, "graph.yaml", node("nope")); err == nil || !strings.Contains(err.Error(), "runs check nope, which the realm shaped doesn't define") {
		t.Errorf("checkNode(nope) = %v", err)
	}
}
