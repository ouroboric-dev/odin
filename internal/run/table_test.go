package run

import (
	"path/filepath"
	"slices"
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

// The table says of each step who does it, where, and what a person should know of that before the run.
func TestTheTable(t *testing.T) {
	t.Parallel()
	f := placeConfig(t, "")
	rack := f.Endpoints["rack"]
	rack.Private = true
	f.Endpoints["rack"] = rack
	plan, build, look, read, note := step("plan", "claude-code", "opus", "high"), step("build", "opencode", "glimmer", ""), step("look", "pi", "glimmer", "high"),
		step("read", "pi", "qwen", ""), step("note", "scripted", "none", "")
	build.Screens, look.Screens, plan.Screens = true, true, true
	read.AtOnce = 3
	steps := []Step{plan, build, look, read, note}
	serve := &schema.Serve{Default: []string{"home", "claude"}, Steps: map[string]string{"look": "rack", "build": "openrouter"}}
	if err := place(f, "factory.yaml", "flow/site", serve, nil, steps); err != nil {
		t.Fatal(err)
	}
	table := newTable(f, "flow/site", steps)
	var got []string
	for _, l := range table.Lines() {
		got = append(got, strings.Join(strings.Fields(l), " "))
	}
	want := []string{
		"The steps of flow/site (sizes in tokens, - where ygg knows none):",
		"STEP AGENT MODEL SERVED AT CONTEXT LONGEST ANSWER EFFORT BILLED BY USE",
		"plan claude-code opus claude - - none sent no",
		"build opencode glimmer (there: z/glimmer) openrouter 200000 65536 high yes",
		"look pi glimmer rack 16384 2048 none sent no",
		"read pi qwen home 65536 4096 none sent no",
		"note scripted none - - - - no",
		"plan: it asks for the effort high, and none is sent: no efforts are listed for opus at claude, so the server decides.",
		"build: it may get pictures, and its model reads none at openrouter. If the spec names a user interface, the run stops after the spec.",
		"look: it may get pictures, and its model reads none at rack. If the spec names a user interface, the run stops after the spec.",
		"look: it asks for the effort high, and none is sent: no efforts are listed for glimmer at rack, so the server decides.",
	}
	for i, w := range want {
		if i >= len(got) || got[i] != w {
			t.Fatalf("line %d is not %q in:\n%s", i, w, strings.Join(got, "\n"))
		}
	}
	rest := got[len(want):]
	if len(rest) != 4 || !strings.HasPrefix(rest[0], "look: the name glimmer shows no maker, ") || !strings.HasPrefix(rest[1], "read: the name qwen shows no maker, ") ||
		rest[2] != "Your config says that sessions at home, rack are not billed by use: they do not count towards a cap in dollars." ||
		rest[3] != "Your config says that rack is private: ygg cannot check that nothing sent there is kept." {
		t.Errorf("the last lines:\n%s", strings.Join(rest, "\n"))
	}

	// What a program may want to know as well: who else could serve a step, and how many of its sessions run together.
	also, atOnce := map[string][]string{"plan": nil, "build": {"home", "rack"}, "look": {"home", "openrouter"}, "read": nil, "note": nil}, map[string]int{"read": 3}
	for _, r := range table.Steps {
		if !slices.Equal(r.AlsoServedBy, also[r.Step]) || r.SessionsAtOnce != max(1, atOnce[r.Step]) {
			t.Errorf("%s: also at %q, %d at once", r.Step, r.AlsoServedBy, r.SessionsAtOnce)
		}
	}
}

// The steps of a fanout run together, and so does no other step's.
func TestHowManySessionsOfAStepRunTogether(t *testing.T) {
	t.Parallel()
	g := &schema.Graph{Nodes: []schema.Node{
		{ID: "draw", Kind: schema.KindAgent, Role: "designer", Parallel: 4},
		{ID: "work", Kind: schema.KindLoop, Role: "implementer", Reviewers: []schema.Reviewer{{Role: "a"}, {Role: "b"}}},
	}}
	var got []int
	for _, st := range stepsOf(g) {
		got = append(got, st.AtOnce)
	}
	if !slices.Equal(got, []int{4, 1, 1, 1}) {
		t.Errorf("sessions at once: %v", got)
	}
}
