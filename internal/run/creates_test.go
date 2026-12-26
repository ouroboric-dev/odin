package run

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/tree"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// A graph that creates no repository needs one: the project's, or one that its own pack has the recipe for.
func TestAGraphThatCreatesNothingNeedsARepository(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		creates bool
		nodes   []schema.Node
		has     map[string]schema.Child
		recipe  []string
		refused bool
	}{
		"none":                             {refused: true},
		"the graph creates them":           {creates: true, nodes: []schema.Node{{ID: "spec", Kind: schema.KindAgent, Output: string(schema.ContractSpec)}}},
		"it creates what no spec names":    {creates: true, refused: true},
		"it does so in a project with one": {creates: true, has: map[string]schema.Child{"repos/app": {Kind: schema.ChildLeaf}}, refused: true},
		"the project has one":              {has: map[string]schema.Child{"repos/app": {Kind: schema.ChildLeaf}}},
		"the pack has a recipe for it":     {recipe: []string{"repos/app"}},
	} {
		s := &Setup{GraphPack: &realm.Realm{Name: "toy"}, Project: tree.Node{Dir: "/p", Umbrella: &schema.Umbrella{Children: c.has}}, Create: c.recipe,
			Graph: &schema.Graph{Nodes: append(c.nodes, schema.Node{ID: "leaves", Kind: schema.KindInit, Creates: c.creates})}}
		if err := s.checkCreates(); (err != nil) != c.refused {
			t.Errorf("%s: checkCreates() = %v", name, err)
		}
	}
}

// The refusal of a library graph names the graph as the person did, and the library that may be old; one read from its
// folder as it is has no pin to move.
func TestTheRefusalOfALibraryGraphNamesTheGraphAndItsLibrary(t *testing.T) {
	t.Parallel()
	flow, parts := libraryPair(t)
	putFile(t, flow, "graphs/grow/graph.yaml", "name: grow\nversion: 1.0.0\nschema: 3\nserves: [toy]\nnodes:\n  - { id: leaves, kind: init, from: docs/leaves.yaml }\n")
	lgit(t, flow, "add", "-A")
	lgit(t, flow, "commit", "-q", "-m", "grow")
	project := treetest.Build(t, treetest.Node{Owner: "o", Visibility: "private"})
	o := Options{Project: project, Config: libraryConfig(t, flow, parts), Graph: "flow/grow"}
	const pin = " If this is one already, its library is older than this ygg: run ygg library pin flow."
	want := "the graph flow/grow changes existing software, so it creates no repository, and the project " + project +
		" has none. To build new software, run a graph such as voluspa/software."
	if _, err := Start(context.Background(), o); err == nil || err.Error() != want+pin {
		t.Errorf("Start() = %v; want %q", err, want+pin)
	}
	o.Libraries = map[string]string{"flow": flow}
	if _, err := Start(context.Background(), o); err == nil || err.Error() != want {
		t.Errorf("Start() with the library's folder = %v; want %q", err, want)
	}
	if left, _ := os.ReadDir(filepath.Join(project, ".factory", "runs")); len(left) != 0 {
		t.Errorf("the refused runs left %d folders", len(left))
	}
}

// One whose library was read from its folder has no pin to move, also when it is taken up again.
func TestAResumedRunOfALocalLibraryNamesNoPin(t *testing.T) {
	t.Parallel()
	flow, parts := libraryPair(t)
	r, err := Start(context.Background(), Options{Project: libraryProject(t), Config: libraryConfig(t, flow, parts), Graph: "flow/toy", Libraries: map[string]string{"flow": flow}})
	if err != nil {
		t.Fatal(err)
	}
	id, project := r.State.ID, r.Project
	r.Close()
	if r, err = Open(context.Background(), project, id, ""); err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if got := r.Setup.NoNewRepository("why"); !strings.Contains(got, "the graph flow/toy changes") || strings.Contains(got, "run ygg library pin flow") {
		t.Errorf("the message is %q; want the graph and no pin of its library", got)
	}
}

// Only a run of another build may be an older ygg's. A build that cannot be told from another counts as one.
func TestARunOfThisBuildIsNoOlderYggs(t *testing.T) {
	t.Parallel()
	const clean = "odin 0123456789ab gungnir ba9876543210"
	for _, c := range []struct {
		recorded, own string
		want          bool
	}{
		{clean, clean, false}, {"odin 111111111111 gungnir ba9876543210", clean, true}, {"", clean, true},
		{"odin unknown", "odin unknown", true}, {"odin 0123456789ab+dirty", "odin 0123456789ab+dirty", true},
	} {
		if got := maybeOlder(c.recorded, c.own); got != c.want {
			t.Errorf("maybeOlder(%q, %q) = %v, want %v", c.recorded, c.own, got, c.want)
		}
	}
}

// A run that is taken up again names its graph as it did when it started.
func TestAResumedLibraryRunStillNamesItsGraph(t *testing.T) {
	t.Parallel()
	flow, parts := libraryPair(t)
	r, err := Start(context.Background(), Options{Project: libraryProject(t), Config: libraryConfig(t, flow, parts), Graph: "flow/toy"})
	if err != nil {
		t.Fatal(err)
	}
	id, project := r.State.ID, r.Project
	r.Close()
	r, err = Open(context.Background(), project, id, "")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	got := r.Setup.NoNewRepository("the spec names repos/new, which the project lacks")
	for _, want := range []string{"the graph flow/toy changes", "run ygg library pin flow.", "If this run started with an older ygg, nothing is lost"} {
		if !strings.Contains(got, want) {
			t.Errorf("the message is %q; want %q", got, want)
		}
	}
}
