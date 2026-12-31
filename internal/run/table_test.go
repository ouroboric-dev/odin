package run

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/gatewayfake"
)

// What the project pins refuses a graph before the project is copied, and in a dry run too.
func TestThePinOfTheProjectRefusesBeforeTheCopy(t *testing.T) {
	t.Parallel()
	flow, parts := replaceLibraries(t)
	store, _ := realmStore(t, map[string]string{"toy": "0.3.0"})
	cfg := replaceConfig(t, flow, parts, "graphs:\n  dir: "+store+"\n")
	other := &schema.Umbrella{Graph: "other", GraphVersion: "1.0.0"}
	for name, c := range map[string]struct {
		graph string
		u     *schema.Umbrella
		want  string
	}{
		"a pack, another pack is pinned":        {"toy", other, "the project is built with the graph other 1.0.0, not toy 0.3.0"},
		"a pack, another version is pinned":     {"toy", &schema.Umbrella{Graph: "toy", GraphVersion: "0.2.0"}, "the project is built with the graph toy 0.2.0, not toy 0.3.0"},
		"a pack, libraries are pinned":          {"toy", &schema.Umbrella{Libraries: map[string]string{"flow": lgit(t, flow, "rev-parse", "HEAD")}}, "the project pins the libraries flow"},
		"a library's graph, a pack is pinned":   {"flow/toy", other, "the project pins the graph other 1.0.0"},
		"the pack that is pinned":               {"toy", &schema.Umbrella{Graph: "toy", GraphVersion: "0.3.0"}, ""},
		"a project that pins nothing":           {"flow/toy", &schema.Umbrella{}, ""},
		"a project whose file is not there yet": {"toy", nil, ""},
	} {
		o := Options{Project: "/made/up", Config: cfg, Graph: c.graph, Hooks: Hooks{Gateways: &gatewayfake.Engines{}}}
		_, looked := Look(o, c.u)
		for by, err := range map[string]error{"Look": looked, "CheckGraph": CheckGraph(o, c.u)} {
			if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), filepath.Join("/made/up", schema.UmbrellaFile))) {
				t.Errorf("%s: %s() = %v, want %q", name, by, err, c.want)
			}
		}
	}
}

// The table tells what a run would say of its libraries and of its choice, and why this ygg would refuse it.
func TestTheTableHasTheNotesAndTheRefusal(t *testing.T) {
	t.Parallel()
	flow, parts := replaceLibraries(t)
	cfg := replaceConfig(t, flow, parts, "replace:\n  flow/toy:\n    planner: { agent: claude-code, model: sonnet }\n")
	edit(t, filepath.Join(flow, "graphs/toy/graph.yaml"), "reasoning: high", "reasoning: low")
	o := Options{Project: "/made/up", Config: cfg, Graph: "flow/toy", Hooks: Hooks{Gateways: &gatewayfake.Engines{}}}
	table, err := Look(o, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"The library flow (" + flow + ") has changes that are not committed", "The role planner is claude-code with sonnet"} {
		if !strings.Contains(strings.Join(table.Notes, "\n"), want) {
			t.Errorf("the notes are %q, want %q", table.Notes, want)
		}
	}
	if table.Refused != "" {
		t.Errorf("refused: %s", table.Refused)
	}
}
