package run

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// needsShapedSetup prepares (Prepare asks the needs, so an unmet one is its error) a project whose leaves are of the realm shaped, which needs top and, as a standalone leaf,
// standalone, under a runtime realm that provides provides. Each of leaves pins the realm; a leaf that consumes
// another has the shape with an API.
func needsShapedSetup(t *testing.T, top, standalone, provides []string, leaves map[string][]string) (*Setup, error) {
	t.Helper()
	store, cfg := realmStore(t, map[string]string{"shaped": "0.1.0"})
	dir := filepath.Join(store, "shaped")
	pack := strings.Replace(shapedPack, "    commands:\n", "    needs: ["+strings.Join(standalone, ", ")+"]\n    commands:\n", 1)
	pack += "needs: [" + strings.Join(top, ", ") + "]\n"
	if err := os.WriteFile(filepath.Join(dir, "pack.yaml"), []byte(pack), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "prompts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "prompts", "implementer.md"), []byte("Build it.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runtimeRealm(t, store, "niflheim-local", "0.1.0", provides...)
	root := withRuntime(pinned("shaped", "0.1.0", nil), "niflheim-local", "0.1.0")
	pin := treetest.Pin{Realm: "shaped", Version: "0.1.0"}
	if _, ok := leaves["repos/app"]; !ok { // the graph's nodes work in it
		leaves["repos/app"] = nil
	}
	for path, consumes := range leaves {
		root.Children[path] = treetest.Node{Owner: "ouroboric-dev", Visibility: "private", Leaf: true, Pin: pin, Consumes: consumes}
	}
	return Prepare(ctx, Options{Project: treetest.Build(t, root), Config: cfg, Graph: "shaped"})
}

func TestCheckNeedsAsksTheNeedsOfEachShapeTheProjectHolds(t *testing.T) {
	t.Parallel()
	both := func() map[string][]string {
		return map[string][]string{"apps/site": nil, "apps/web": {"services/api"}, "services/api": nil}
	}
	_, err := needsShapedSetup(t, []string{"postgres"}, []string{"s3"}, []string{"postgres"}, both())
	if err == nil || !strings.Contains(err.Error(), "the realm shaped needs s3") || strings.Contains(err.Error(), "needs postgres") {
		t.Errorf("CheckNeeds() = %v; want the need s3 of the standalone shape, and the realm, unmet", err)
	}
	s, err := needsShapedSetup(t, []string{"postgres"}, []string{"s3"}, []string{"postgres", "s3"}, both())
	if err != nil {
		t.Fatalf("Prepare() = %v; the runtime realm provides both", err)
	}
	if err := s.CheckNeeds(nil); err != nil {
		t.Errorf("CheckNeeds() = %v; the runtime realm provides both", err)
	}
	// The shape with an API is asked the top-level needs.
	_, err = needsShapedSetup(t, []string{"postgres"}, []string{"s3"}, []string{"s3"}, both())
	if err == nil || !strings.Contains(err.Error(), "the realm shaped needs postgres") {
		t.Errorf("CheckNeeds() = %v; want the need postgres of the shape with an API unmet", err)
	}
}

func TestCheckNeedsAsksOnlyTheStandaloneNeedsOfAProjectOfStandaloneLeaves(t *testing.T) {
	t.Parallel()
	s, err := needsShapedSetup(t, []string{"s3"}, nil, nil, map[string][]string{"apps/site": nil, "apps/docs": nil})
	if err != nil {
		t.Fatalf("Prepare() = %v; the leaves are all standalone, which needs nothing", err)
	}
	if err := s.CheckNeeds(nil); err != nil {
		t.Errorf("CheckNeeds() = %v; the leaves are all standalone, which needs nothing", err)
	}
}
