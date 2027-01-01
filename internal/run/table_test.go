package run

import (
	"os"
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

// The table tells what a run would say of its libraries and of its choice.
func TestTheTableHasTheNotes(t *testing.T) {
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

// What the gateways of a run would refuse, a look refuses too: a realm of the project or of the graph's own pack that opens
// the host of an endpoint, and a server of this machine that no socket can lead to.
//
// serial: sets XDG_RUNTIME_DIR.
func TestALookRefusesWhatTheGatewaysWould(t *testing.T) {
	opens := variant(t, "pack.yaml", func(s string) string { return strings.Replace(s, "egress: [", "egress: [models.example, ", 1) })
	store := t.TempDir()
	put := func(name, egress string) {
		dir := filepath.Join(store, name)
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "pack.yaml"), []byte("name: "+name+"\nversion: 0.1.0\nsandbox:\n  stack: docker.io/library/made-up@sha256:"+strings.Repeat("a", 64)+"\n  egress: ["+egress+"]\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put("open", "models.example")
	put("closed", "proxy.golang.org")
	put("serves", "proxy.golang.org")
	pack := filepath.Join(store, "serves", "pack.yaml")
	if err := os.WriteFile(pack, append(mustRead(t, pack), service("rack")...), 0o600); err != nil {
		t.Fatal(err)
	}
	leaf := func(realm string) *schema.Umbrella {
		return &schema.Umbrella{Children: map[string]schema.Child{"repos/app": {Kind: schema.ChildLeaf, Realm: realm, RealmVersion: "0.1.0"}}}
	}
	scripted := "{ agent: scripted, model: none, options: { script: " + filepath.Join(toySandbox(t), "script.yaml") + " } }"
	const (
		glimmer = "{ agent: opencode, model: glimmer }"
		realm   = "the realm open opens the host of endpoints.far "
	)
	long := "/" + strings.Repeat("r", 100)
	for name, c := range map[string]struct {
		role, serve, graph string
		u                  *schema.Umbrella
		runtime            string
		want               string
	}{
		"nothing to refuse":                     {glimmer, "near", toySandbox(t), leaf("closed"), os.Getenv("XDG_RUNTIME_DIR"), ""},
		"the realm of a leaf":                   {glimmer, "near", toySandbox(t), leaf("open"), os.Getenv("XDG_RUNTIME_DIR"), realm},
		"the runtime realm":                     {glimmer, "near", toySandbox(t), &schema.Umbrella{Runtime: "open", RuntimeVersion: "0.1.0"}, os.Getenv("XDG_RUNTIME_DIR"), realm},
		"the graph's own pack":                  {glimmer, "near", opens, nil, os.Getenv("XDG_RUNTIME_DIR"), "the realm toy-sandbox opens the host of endpoints.far "},
		"a service of a leaf's realm":           {glimmer, "near", toySandbox(t), leaf("serves"), os.Getenv("XDG_RUNTIME_DIR"), "the realm serves has a service with the name of the host of endpoints.rack,"},
		"no step needs a gateway":               {scripted, "", opens, leaf("open"), "", ""},
		"no runtime folder":                     {glimmer, "near", toySandbox(t), nil, "", "endpoints.near: the socket of a model server: XDG_RUNTIME_DIR is not set"},
		"a runtime folder with too long a path": {glimmer, "near", toySandbox(t), nil, long, "endpoints.near: the socket of a model server: "},
		"no server of this machine":             {glimmer, "far", toySandbox(t), nil, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("XDG_RUNTIME_DIR", c.runtime)
			server := func(url string) string {
				return "{ url: '" + url + "', paid: false, models: { glimmer: { context: 32768, output: 4096 } } }\n"
			}
			o := Options{Project: "/made/up", Graph: c.graph, Hooks: Hooks{Gateways: &gatewayfake.Engines{}},
				Config: sandboxConfig(t, c.role, "endpoints:\n  near: "+server("http://127.0.0.1:1/v1")+"  far: "+server("https://models.example/v1")+"  rack: "+server("http://rack:8000/v1")+"realms:\n  dir: "+store+"\n")}
			if c.serve != "" {
				o.Serve = &schema.Serve{Default: []string{c.serve}}
			}
			_, err := Look(o, c.u)
			if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
				t.Errorf("Look() = %v, want %q", err, c.want)
			}
			if err != nil && strings.Contains(err.Error(), "models.example") {
				t.Errorf("the refusal shows the address: %v", err)
			}
		})
	}
}
