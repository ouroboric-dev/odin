package realm

import (
	"path/filepath"
	"reflect"
	"testing"
)

const shapePack = `name: shaped
version: 0.1.0
needs: [postgres]
checks:
  lint: ["true"]
  unit: ["true"]
leaf:
  description: A leaf.
  template: templates/api
  first_commit: [LICENSE]
  implementer: prompts/implementer.md
  checks: [unit]
  standalone:
    template: templates/site
    needs: [s3]
    settings:
      PORT: { value: "3000" }
    checks: [lint, prerender]
    commands:
      prerender: [/opt/ygg/checks/prerender.sh]
`

func shapeRealm(t *testing.T, pack string) *Realm {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "shaped")
	write(t, dir, "pack.yaml", pack, 0o644)
	write(t, dir, "prompts/implementer.md", "Build it.\n", 0o644)
	write(t, dir, "templates/api/LICENSE", "x\n", 0o644)
	write(t, dir, "templates/site/LICENSE", "x\n", 0o644)
	r, err := Load(dir)
	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	return r
}

func TestALeafThatConsumesNoLeafGetsTheStandaloneShape(t *testing.T) {
	r := shapeRealm(t, shapePack)
	beforePack := *r.Pack

	s := r.ForLeaf(nil)
	if s == r || !s.Standalone {
		t.Fatalf("ForLeaf(nil) = %p, Standalone %v; want a shaped copy", s, s.Standalone)
	}
	if s.Pack.Leaf.Template != "templates/site" {
		t.Errorf("template = %q", s.Pack.Leaf.Template)
	}
	if !reflect.DeepEqual(s.Pack.Needs, []string{"s3"}) {
		t.Errorf("needs = %v", s.Pack.Needs)
	}
	if st, ok := s.Pack.Settings["PORT"]; !ok || len(s.Pack.Settings) != 1 {
		t.Errorf("settings = %v (PORT %+v)", s.Pack.Settings, st)
	}
	if !reflect.DeepEqual(s.Pack.Leaf.Checks, []string{"lint", "prerender"}) {
		t.Errorf("checks = %v", s.Pack.Leaf.Checks)
	}
	if s.Name != r.Name || s.Version != r.Version || s.Dir != r.Dir || s.Hash != r.Hash || s.Stack != r.Stack || s.Acceptance != r.Acceptance {
		t.Errorf("the copy lost a field: %+v vs %+v", s, r)
	}
	if r.Standalone || r.Pack.Leaf.Template != "templates/api" || !reflect.DeepEqual(r.Pack.Needs, []string{"postgres"}) ||
		r.Pack.Leaf.Standalone == nil || !reflect.DeepEqual(r.Pack.Leaf.Checks, []string{"unit"}) {
		t.Errorf("the realm's pack changed: %+v", r.Pack)
	}
	if !reflect.DeepEqual(*r.Pack, beforePack) {
		t.Error("the realm's pack differs from before")
	}
}

func TestALeafThatConsumesAnotherOrHasNoBlockKeepsTheRealm(t *testing.T) {
	r := shapeRealm(t, shapePack)
	if got := r.ForLeaf([]string{"services/api"}); got != r || got.Standalone {
		t.Errorf("ForLeaf(consumes) = %+v, want the realm", got)
	}
	plain := shapeRealm(t, "name: shaped\nversion: 0.1.0\nchecks:\n  unit: [\"true\"]\nleaf:\n  description: A leaf.\n  template: templates/api\n  first_commit: [LICENSE]\n  implementer: prompts/implementer.md\n  checks: [unit]\n")
	if got := plain.ForLeaf(nil); got != plain || got.Standalone {
		t.Errorf("ForLeaf(nil) without a block = %+v, want the realm", got)
	}
}
