package run

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/gatewayfake"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// chosen is the choice that graph made for a step.
func chosen(graph, agent, model, reasoning string) *schema.Chosen {
	return &schema.Chosen{Choice: schema.Choice{Agent: agent, Model: model, Reasoning: reasoning}, Graph: graph}
}

// choiceGraph is a graph as it is run: a planner that the graph flow/site chose, and a task's loop with a reviewer that
// an included graph chose, one that flow/site chose, and one that no graph chose.
func choiceGraph() *schema.Graph {
	return &schema.Graph{Nodes: []schema.Node{
		{ID: "plan", Kind: schema.KindAgent, Role: "planner", Choice: chosen("flow/site", "claude-code", "opus", "high")},
		{ID: "gate", Kind: schema.KindGate},
		{ID: "tasks", Kind: schema.KindForeach, Body: []schema.Node{{
			ID: "implement", Kind: schema.KindLoop, Role: "implementer",
			Reviewers: []schema.Reviewer{
				{ID: "spec", Role: "reviewer", Choice: chosen("parts/review", "opencode", "glimmer", "medium")},
				{ID: "quality", Role: "reviewer", Choice: chosen("flow/site", "claude-code", "sonnet", "")},
				{ID: "screens", Role: "reader", Input: []string{schema.SourceScreens}},
			},
		}}},
	}}
}

// choiceConfig is a config with the entries of roles and what follows them, and a sandbox.
func choiceConfig(t *testing.T, roles, more string) *schema.Factory {
	t.Helper()
	f, err := schema.ParseFactory("factory.yaml", []byte("endpoints:\n  claude: {}\nsandbox: { engine: 'unix:///tmp/none.sock' }\n"+
		"budget:\n  per_run: { tokens: 1, turns: 1 }\n  per_day: { tokens: 1, turns: 1 }\nroles:\n"+roles+more), adapters.All)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

const (
	entryPlanner     = "  planner: { agent: opencode, model: qwen, reasoning: low, inactivity: 2m }\n"
	entryImplementer = "  implementer: { agent: scripted, model: none, options: { script: s.yaml } }\n"
	entryReader      = "  reader: { agent: claude-code, model: haiku }\n"
	entryReviewer    = "  reviewer: { inactivity: 4m }\n"
)

func stepNamed(t *testing.T, steps []Step, name string) Step {
	t.Helper()
	i := slices.IndexFunc(steps, func(st Step) bool { return st.Name == name })
	if i < 0 {
		t.Fatalf("no step %s in %+v", name, steps)
	}
	return steps[i]
}

func TestWhoChooses(t *testing.T) {
	t.Parallel()
	f := choiceConfig(t, entryPlanner+entryImplementer+entryReader+entryReviewer, "")
	steps, err := choose(f, "factory.yaml", "flow/site", choiceGraph())
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		name, role string
		choice     schema.Choice
	}{
		{"plan", "planner", schema.Choice{Agent: "claude-code", Model: "opus", Reasoning: "high"}},
		{"implement", "implementer", schema.Choice{Agent: "scripted", Model: "none"}},
		{"implement-spec", "reviewer", schema.Choice{Agent: "opencode", Model: "glimmer", Reasoning: "medium"}},
		// Its graph gives no effort, and that of the config's entry does not take its place.
		{"implement-quality", "reviewer", schema.Choice{Agent: "claude-code", Model: "sonnet"}},
		{"implement-screens", "reader", schema.Choice{Agent: "claude-code", Model: "haiku"}},
	}
	if len(steps) != len(want) {
		t.Fatalf("steps %+v, want %d", steps, len(want))
	}
	for i, w := range want {
		if got := steps[i]; got.Name != w.name || got.Role != w.role || got.Choice != w.choice || got.Screens != (w.name == "implement-screens") {
			t.Errorf("step %d is %+v, want %+v", i, got, w)
		}
	}
	notes := strings.Join(choiceNotes(f, "factory.yaml", "flow/site", steps), "\n")
	if want := "roles.planner in factory.yaml: its agent, model and reasoning are not used in the step plan, where the graph flow/site chose claude-code with opus, effort high. Its inactivity counts."; notes != want {
		t.Errorf("the run says:\n%s\nwant:\n%s", notes, want)
	}

	// What a graph names is checked before the run starts, as the config's own entries are when it is read.
	for name, tc := range map[string]struct {
		agent string
		bare  bool
		want  []string
	}{
		"an agent that ygg does not know": {"robot", false, []string{"step plan", "flow/site", `"robot"`, "claude-code, opencode, pi, scripted"}},
		"no sandbox for its agent":        {"claude-code", true, []string{"step plan", "flow/site", "claude-code runs only in a sandbox", "sandbox section"}},
	} {
		g, f := choiceGraph(), *f
		g.Nodes[0].Choice.Agent = tc.agent
		if tc.bare {
			f.Sandbox = nil
		}
		_, err := choose(&f, "factory.yaml", "flow/site", g)
		for _, w := range tc.want {
			if err == nil || !strings.Contains(err.Error(), w) {
				t.Errorf("%s: choose() = %v, want %q in it", name, err, w)
			}
		}
	}
}

// replaceLibraries makes two libraries in git repositories: flow, whose graph toy chooses its planner, includes the graph
// parts/review and says nothing of the implementer; and parts, whose graph review chooses a planner of its own.
func replaceLibraries(t *testing.T) (flow, parts string) {
	t.Helper()
	flow, parts = libraryPair(t)
	graph := strings.Replace(flowGraph, "TURNS", "5", 1)
	graph = strings.Replace(graph, ", acceptance: [e2e]", "", 1) // which would need an acceptance stack in a sandbox
	graph = strings.Replace(graph, "nodes:\n", "roles:\n  planner: { agent: claude-code, model: opus, reasoning: high }\nnodes:\n", 1)
	graph = strings.Replace(graph, "  - { id: check,", "  - { id: review, graph: parts/review }\n  - { id: check,", 1)
	putFile(t, flow, "graphs/toy/graph.yaml", graph)
	putFile(t, parts, "library.yaml", "name: parts\nlevels: [steps, graphs]\n")
	putFile(t, parts, "graphs/review/graph.yaml", `name: review
version: 1.0.0
schema: 3
serves: [toy]
roles:
  planner: { agent: claude-code, model: claude-sonnet-5 }
nodes:
  - { id: look, kind: agent, role: planner, prompt: prompts/look.md, repo: repos/app, input: [rejection], output: ygg.implement/v1 }
`)
	putFile(t, parts, "graphs/review/prompts/look.md", "Look at it.\n")
	for _, d := range []string{flow, parts} {
		lgit(t, d, "add", "-A")
		lgit(t, d, "commit", "-q", "-m", "the roles")
	}
	return flow, parts
}

// replaceConfig is a config with the two libraries, a sandbox, and the lines of replace.
func replaceConfig(t *testing.T, flow, parts, replace string) string {
	t.Helper()
	return writeConfig(t, t.TempDir(), scriptedRoles+fullCaps+"endpoints:\n  claude: {}\nsandbox: { engine: 'unix:///tmp/none.sock' }\n"+
		"libraries:\n  flow: { dir: "+flow+" }\n  parts: { dir: "+parts+" }\n"+replace)
}

// resolvedSteps is the steps of the library graph flow/toy with the config, as the resolver writes the graph.
func resolvedSteps(t *testing.T, config string) (*schema.Factory, []Step, error) {
	t.Helper()
	o := Options{Config: config, Graph: "flow/toy"}
	f, _, _, err := libraryRun(o)
	if err != nil {
		t.Fatal(err)
	}
	rv, err := resolveProcess(o, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	steps, err := choose(f, config, "flow/toy", rv.res.Flat)
	return f, steps, err
}

func TestReplaceReachesAnIncludedGraph(t *testing.T) {
	t.Parallel()
	flow, parts := replaceLibraries(t)

	_, steps, err := resolvedSteps(t, replaceConfig(t, flow, parts, ""))
	if err != nil {
		t.Fatal(err)
	}
	if a, b := stepNamed(t, steps, "design").Choice, stepNamed(t, steps, "review--look").Choice; a.Model != "opus" || b.Model != "claude-sonnet-5" {
		t.Fatalf("with no replace: design has %+v and the included look %+v; each graph's own choice holds for its steps", a, b)
	}

	// The entry has no effort, and the graph's does not stay. An entry of another graph reaches nothing.
	cfg := replaceConfig(t, flow, parts, "replace:\n  flow/toy:\n    planner: { agent: claude-code, model: sonnet }\n  parts/review:\n    planner: { agent: claude-code, model: fable }\n")
	f, steps, err := resolvedSteps(t, cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"design", "spec", "plan", "review--look"} {
		if got, want := stepNamed(t, steps, name).Choice, (schema.Choice{Agent: "claude-code", Model: "sonnet"}); got != want {
			t.Errorf("step %s has %+v, want %+v", name, got, want)
		}
	}
	if got := stepNamed(t, steps, "build").Choice.Agent; got != "scripted" {
		t.Errorf("build has the agent %s, want that of roles", got)
	}
	notes := strings.Join(choiceNotes(f, cfg, "flow/toy", steps), "\n")
	for _, want := range []string{
		"The role planner is claude-code with sonnet, by replace.flow/toy in " + cfg + ".",
		"It was claude-code with opus, effort high (the graph flow/toy) in the steps design, spec, plan;",
		"claude-code with claude-sonnet-5 (the graph parts/review) in the step review--look.",
	} {
		if !strings.Contains(notes, want) {
			t.Errorf("the run says:\n%s\nwant in it:\n%s", notes, want)
		}
	}

	// A role that the graph lacks.
	cfg = replaceConfig(t, flow, parts, "replace:\n  flow/toy:\n    critic: { agent: claude-code, model: sonnet }\n")
	if _, _, err := resolvedSteps(t, cfg); err == nil || !strings.Contains(err.Error(), "replace.flow/toy.critic") || !strings.Contains(err.Error(), "implementer, planner") {
		t.Errorf("an entry for a role that the graph lacks: %v", err)
	}
	if err := CheckGraph(Options{Config: cfg, Graph: "flow/toy"}, nil); err == nil || !strings.Contains(err.Error(), "replace.flow/toy.critic") {
		t.Errorf("CheckGraph() = %v", err)
	}
	project := libraryProject(t)
	if _, err := Start(ctx, Options{Project: project, Config: cfg, Graph: "flow/toy"}); err == nil || !strings.Contains(err.Error(), "replace.flow/toy.critic") {
		t.Errorf("Start() = %v", err)
	}
	if got := runFolders(t, project); len(got) > 0 {
		t.Errorf("a refused run left %v", got)
	}
}

// sandboxedStore is a store with the realm toy, which has a sandbox.
func sandboxedStore(t *testing.T) string {
	t.Helper()
	store, _ := realmStore(t, map[string]string{"toy": "0.3.0"})
	pack := string(mustRead(t, filepath.Join(toySandbox(t), "pack.yaml")))
	putFile(t, store, "toy/pack.yaml", string(mustRead(t, filepath.Join(store, "toy", "pack.yaml")))+pack[strings.Index(pack, "sandbox:\n"):])
	return store
}

// A run of a graph that chooses its agents keeps the choice in its own copy of the graph, and a resume reads it there.
func TestARunKeepsTheChoiceOfItsGraph(t *testing.T) {
	t.Parallel()
	flow, parts := replaceLibraries(t)
	store := sandboxedStore(t)
	hooks := Hooks{Gateways: &gatewayfake.Engines{},
		NewSandbox: func(*SandboxSetup, string) (gungnir.Sandbox, error) { return &sandboxfake.Sandbox{}, nil }}
	start := func(replace string) (*Run, Options, error) {
		o := Options{Project: libraryProject(t), Config: replaceConfig(t, flow, parts, "realms:\n  dir: "+store+"\n"+replace), Graph: "flow/toy", Credentials: madeUpCredentials(t), Hooks: hooks}
		r, err := Start(ctx, o)
		return r, o, err
	}

	r, o, err := start("replace:\n  flow/toy:\n    planner: { agent: claude-code, model: sonnet }\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := r.State.Roles["planner"]; got != (RoleRecord{Agent: "claude-code", Model: "sonnet"}) {
		t.Errorf("run.json has the planner as %+v", got)
	}
	if !slices.ContainsFunc(r.Notes, func(n string) bool { return strings.Contains(n, "The role planner is claude-code with sonnet") }) {
		t.Errorf("the run says %q, and nothing of the replaced role", r.Notes)
	}
	id := r.State.ID
	r.Close()
	if r, err = OpenWith(ctx, o.Project, id, "", o.Hooks, WithCredentials(o.Credentials)); err != nil {
		t.Fatalf("the resume: %v", err)
	}
	defer r.Close()
	if got := stepNamed(t, r.Setup.Steps, "review--look"); got.Choice.Model != "sonnet" || got.Graph != "parts/review" {
		t.Errorf("the resume has the step %+v", got)
	}
}

// A graph that chooses another agent or model than it did when the run started stops the run, with the ways on; for a role
// that replace covers it is no difference (rulings 19 and 25).
func TestAChangedChoiceOfAGraph(t *testing.T) {
	t.Parallel()
	const covered = "replace:\n  flow/toy:\n    planner: { agent: claude-code, model: sonnet }\n"
	for name, c := range map[string]struct{ replace, line, refusal string }{
		"replace has the role": {covered, "It changed since, and a new run takes that.", ""},
		"replace has it not":   {"", "", "the graph flow/toy chooses other agents or models than it did when the run started: the step review--look was claude-code with claude-sonnet-5, and is claude-code with haiku"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			flow, parts := replaceLibraries(t)
			cfg := replaceConfig(t, flow, parts, "realms:\n  dir: "+sandboxedStore(t)+"\n"+c.replace)
			hooks := Hooks{Gateways: &gatewayfake.Engines{},
				NewSandbox: func(*SandboxSetup, string) (gungnir.Sandbox, error) { return &sandboxfake.Sandbox{}, nil }}
			project := libraryProject(t)
			start := lgit(t, project, "rev-parse", "HEAD")
			r, err := Start(ctx, Options{Project: project, Config: cfg, Graph: "flow/toy", Credentials: madeUpCredentials(t), Hooks: hooks})
			if err != nil {
				t.Fatal(err)
			}
			id := r.State.ID
			r.Close()
			edit(t, filepath.Join(parts, "graphs/review/graph.yaml"), "model: claude-sonnet-5", "model: haiku")
			lgit(t, parts, "commit", "-q", "-am", "another model")
			r, err = OpenWith(ctx, project, id, "", hooks, WithCredentials(madeUpCredentials(t)), WithOperator(madeFrom(t, libraryProject(t), start)))
			if c.refusal == "" {
				if err != nil {
					t.Fatal(err)
				}
				defer r.Close()
				if got := strings.Join(r.Moved, "\n"); !strings.Contains(got, c.line) {
					t.Errorf("the run says %q, want %q", got, c.line)
				}
				return
			}
			if err == nil {
				r.Close()
				t.Fatal("the run goes on with another choice")
			}
			for _, want := range []string{c.refusal, "replace.flow/toy.planner in " + cfg, "git -C " + parts + " checkout --detach ", "start a new run"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Open() = %v, want in it %q", err, want)
				}
			}
			if strings.Contains(err.Error(), "guards") {
				t.Errorf("an agent and a model are no guard: %v", err)
			}
		})
	}
}

// Two steps with one role run with two models at two places: each has its own adapter, and its sessions are let through for
// its own model at its own endpoint.
func TestTwoStepsOfOneRoleAtTwoPlaces(t *testing.T) {
	t.Parallel()
	flow, parts := replaceLibraries(t)
	graph := string(mustRead(t, filepath.Join(parts, "graphs/review/graph.yaml")))
	putFile(t, parts, "graphs/review/graph.yaml", strings.Replace(graph, "agent: claude-code, model: claude-sonnet-5", "agent: opencode, model: glimmer", 1))
	lgit(t, parts, "commit", "-q", "-a", "-m", "another model")
	store := sandboxedStore(t)
	cfg := replaceConfig(t, flow, parts, "realms:\n  dir: "+store+"\n")
	text := strings.Replace(string(mustRead(t, cfg)), "endpoints:\n  claude: {}\n", "endpoints:\n  claude: {}\n"+
		"  home: { url: 'http://127.0.0.1:18080/v1', api: openai, paid: false, private: true, models: { glimmer: { as: glimmer-q8, context: 65536, output: 4096 } } }\n"+
		"  rack: { url: 'http://127.0.0.1:18081/v1', api: openai, paid: false, models: { glimmer: { context: 65536, output: 4096 } } }\n", 1) // so that --serve alone gives the place
	if err := os.WriteFile(cfg, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	engines := &gatewayfake.Engines{}
	hooks := Hooks{Gateways: engines, NewSandbox: func(*SandboxSetup, string) (gungnir.Sandbox, error) { return &sandboxfake.Sandbox{}, nil }}
	r, err := Start(ctx, Options{Project: libraryProject(t), Config: cfg, Graph: "flow/toy", Credentials: holderOf(t, cfg, "CLAUDE_CODE_OAUTH_TOKEN=made-up"),
		Serve: &schema.Serve{Default: []string{"claude"}, Steps: map[string]string{"review--look": "home"}},
		Hooks: hooks})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if a, b := r.Setup.Agents["design"].Name(), r.Setup.Agents["review--look"].Name(); a != "claude-code" || b != "opencode" {
		t.Errorf("the adapters of the two steps are %s and %s", a, b)
	}
	kept, err := LoadState(r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	free := false
	for name, want := range map[string]StepRecord{
		"design": {Role: "planner", StepChoice: schema.StepChoice{Agent: "claude-code", Model: "opus", Endpoint: "claude", EndpointModel: "opus", Paid: &free}},
		"review--look": {Role: "planner", StepChoice: schema.StepChoice{Agent: "opencode", Model: "glimmer", Endpoint: "home", EndpointModel: "glimmer-q8", Paid: &free},
			Context: 65536, Output: 4096, Private: true},
	} {
		got := kept.Steps[name]
		if name == "design" && len(got.Remarks) != 1 { // its effort is asked for, and none is sent
			t.Errorf("run.json has the remarks %q of the step %s", got.Remarks, name)
		}
		got.Remarks = nil
		if !reflect.DeepEqual(got, want) {
			t.Errorf("run.json has the step %s as %+v, want %+v", name, got, want)
		}
	}
	if want := (&ServeRecord{By: "--serve", Default: []string{"claude"}, Steps: map[string]string{"review--look": "home"}}); !reflect.DeepEqual(kept.Serve, want) {
		t.Errorf("run.json has %+v of --serve, want %+v", kept.Serve, want)
	}
	if _, ok := r.State.Roles["planner"]; ok {
		t.Errorf("run.json has one agent and model for a role with two: %+v", r.State.Roles)
	}
	if _, err := r.Runner(ctx, "repos/app"); err != nil {
		t.Fatal(err)
	}
	for step, want := range map[string]string{"design": "claude-opus-5-5", "review--look": "glimmer-q8"} {
		if _, err := r.Gateway.Begin(ctx, step, step); err != nil {
			t.Fatal(err)
		}
		if got := engines.Sessions[len(engines.Sessions)-1]; !slices.Equal(got, []string{want}) {
			t.Errorf("a session of %s may ask for %q, want %s", step, got, want)
		}
	}

	// A run that is opened to run no session opens though no endpoint serves its model any more; to go on it is refused.
	project, id := r.Setup.Project.Dir, r.State.ID
	r.Close()
	if err := os.WriteFile(cfg, []byte(strings.ReplaceAll(text, "models: { glimmer:", "models: { other:")), 0o644); err != nil {
		t.Fatal(err)
	}
	if read, err := OpenForExport(ctx, project, id, hooks); err != nil {
		t.Errorf("to read it: %v", err)
	} else {
		read.Close()
	}
	if on, err := OpenWith(ctx, project, id, "", hooks, WithCredentials(holderOf(t, cfg, "CLAUDE_CODE_OAUTH_TOKEN=made-up"))); err == nil {
		on.Close()
		t.Error("the run goes on with a model that no endpoint serves")
	}
}

func TestTheLimitsOfAnEntryCount(t *testing.T) {
	t.Parallel()
	f := choiceConfig(t, entryPlanner+entryImplementer+entryReader+entryReviewer, "replace:\n  flow/site:\n    implementer: { agent: pi, model: qwen }\n")
	steps, err := choose(f, "factory.yaml", "flow/site", choiceGraph())
	if err != nil {
		t.Fatal(err)
	}
	// The graph chose, and the entry's limit counts all the same: of one with an agent, and of one with limits alone.
	for name, want := range map[string]string{"plan": "2m", "implement-spec": "4m", "implement-quality": "4m", "implement-screens": ""} {
		if got := stepNamed(t, steps, name).settings(f).Inactivity; got != want {
			t.Errorf("step %s has the inactivity %q, want %q", name, got, want)
		}
	}
	// The options belong to the entry's agent (ruling 24): another agent never gets them, and the run says so.
	if got := stepNamed(t, steps, "implement").settings(f).Options; got != nil {
		t.Errorf("pi got the options of the scripted agent: %v", got)
	}
	notes := strings.Join(choiceNotes(f, "factory.yaml", "flow/site", steps), "\n")
	if want := "roles.implementer in factory.yaml: its agent, model and options are not used in the step implement"; !strings.Contains(notes, want) {
		t.Errorf("the run says:\n%s\nwant in it:\n%s", notes, want)
	}
	if strings.Contains(notes, "roles.reviewer") {
		t.Errorf("an entry with limits alone has nothing that is not used:\n%s", notes)
	}
	plain := choiceConfig(t, entryPlanner+entryImplementer+entryReader, "")
	if steps, err = choose(plain, "factory.yaml", "flow/site", choiceGraph()); err != nil {
		t.Fatal(err)
	}
	if got := stepNamed(t, steps, "implement").settings(plain).Options["script"]; got != "s.yaml" {
		t.Errorf("the scripted agent of roles lost its options: %v", got)
	}
}

func TestEveryStepWithoutAChoiceIsNamed(t *testing.T) {
	t.Parallel()
	f := choiceConfig(t, entryPlanner+"  implementer: { inactivity: 4m }\n", "")
	_, err := choose(f, "factory.yaml", "flow/site", choiceGraph())
	if err == nil {
		t.Fatal("choose() took steps with no agent and model")
	}
	for _, want := range []string{"factory.yaml", "flow/site", "implement (role implementer)", "implement-screens (role reader)", "roles:\n  reader: {agent: ", "roles.implementer is there with limits alone: give it an agent and a model"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("choose() = %v\nwant %q in it", err, want)
		}
	}
	if strings.Contains(err.Error(), "\n  implementer: ") {
		t.Errorf("the message says to write a key a second time: %v", err)
	}
	if strings.Contains(err.Error(), "plan") {
		t.Errorf("the message names a step that has one: %v", err)
	}

	// The same refusal stands before the copy of the project and before the run's folder.
	cfg := writeConfig(t, t.TempDir(), "roles: {}\n"+fullCaps)
	project := libraryProject(t)
	pack := toy(t)
	for name, err := range map[string]error{
		"CheckGraph": CheckGraph(Options{Config: cfg, Graph: pack}, nil),
		"Start":      func() error { _, err := Start(ctx, Options{Project: project, Config: cfg, Graph: pack}); return err }(),
	} {
		for _, want := range []string{filepath.Base(cfg), "design (role planner)", "build (role implementer)"} {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s() = %v, want %q in it", name, err, want)
			}
		}
	}
	if got := runFolders(t, project); len(got) > 0 {
		t.Errorf("a refused run left %v", got)
	}
}

// An entry of replace that nothing in the run uses is said: a slip in the graph's name costs money in silence.
func TestAReplaceForAnotherGraphIsSaid(t *testing.T) {
	t.Parallel()
	f := choiceConfig(t, entryPlanner+entryImplementer+entryReader, "replace:\n  site: { planner: { agent: claude-code, model: sonnet }, reader: { agent: claude-code, model: sonnet } }\n"+
		"  flow/other: { planner: { agent: claude-code, model: sonnet } }\n  flow/site: { reader: { agent: claude-code, model: sonnet } }\n")
	steps, err := choose(f, "factory.yaml", "flow/site", choiceGraph())
	if err != nil {
		t.Fatal(err)
	}
	notes := choiceNotes(f, "factory.yaml", "flow/site", steps)
	want := "Not used in this run, which is of the graph flow/site: replace.flow/other.planner, replace.site.planner, replace.site.reader in factory.yaml."
	if !slices.Contains(notes, want) {
		t.Errorf("the run says:\n%s\nwant the line:\n%s", strings.Join(notes, "\n"), want)
	}
}

// The adapter itself gets the limits of the entry for its role, and never the options of an entry that did not choose it.
func TestWhatTheAdapterIsMadeWith(t *testing.T) {
	t.Parallel()
	g := &schema.Graph{Nodes: []schema.Node{{ID: "build", Kind: schema.KindAgent, Role: "implementer"}}}
	cfg := filepath.Join(t.TempDir(), "factory.yaml")
	put := func(more string) *schema.Factory { return choiceConfig(t, entryImplementer, more) }
	putFile(t, filepath.Dir(cfg), "s.yaml", string(mustRead(t, filepath.Join(toySandbox(t), "script.yaml"))))
	if _, err := planSteps(put(""), cfg, "flow/site", nil, g); err != nil {
		t.Fatalf("the entry's own agent does not get its options: %v", err)
	}
	if _, err := planSteps(put("replace: { flow/site: { implementer: { agent: scripted, model: none } } }\n"), cfg, "flow/site", nil, g); err == nil || !strings.Contains(err.Error(), "script") {
		t.Errorf("the agent that replace chose has the options of the entry: %v", err)
	}
	limits := choiceConfig(t, "  implementer: { agent: claude-code, model: opus, inactivity: 2m }\n", "")
	entry := limits.Roles["implementer"]
	entry.Inactivity = "not a time" // an adapter refuses it, so this one was given it
	limits.Roles["implementer"] = entry
	if _, err := planSteps(limits, cfg, "flow/site", nil, g); err == nil || !strings.Contains(err.Error(), "not a time") {
		t.Errorf("the adapter was not given the entry's limit: %v", err)
	}
}

// Only a graph that the resolver wrote may have a choice at a step (ruling 27). A person's pack with one is refused, by
// Prepare itself too.
func TestAPlainPackWithAChoiceAtAStepIsRefused(t *testing.T) {
	t.Parallel()
	pack := t.TempDir()
	if err := os.CopyFS(pack, os.DirFS(toySandbox(t))); err != nil {
		t.Fatal(err)
	}
	text := string(mustRead(t, filepath.Join(pack, "graph.yaml")))
	putFile(t, pack, "graph.yaml", strings.Replace(text, "role: planner,", "role: planner, choice: { agent: claude-code, model: opus, graph: flow/site },", 1))
	o := Options{Project: treetest.Project(t, "repos/app"), Config: sandboxConfig(t, claudeRole, "endpoints:\n  claude: {}\n"), Graph: pack,
		Hooks: Hooks{Gateways: &gatewayfake.Engines{}}, Credentials: madeUpCredentials(t)}
	for name, check := range map[string]func() error{"CheckGraph": func() error { return CheckGraph(o, nil) }, "Prepare": func() error { _, err := Prepare(ctx, o); return err }} {
		if err := check(); err == nil || !strings.Contains(err.Error(), "choice") {
			t.Errorf("%s() = %v, want the refusal of choice", name, err)
		}
	}
}

// What a graph chooses is no guard at any step: not of a reviewer, nor in a foreach.
func TestAGraphWithoutItsChoice(t *testing.T) {
	t.Parallel()
	was := choiceGraph()
	bare := withoutChoice(was)
	for _, st := range stepsOf(bare) {
		if st.Graph != "" || st.Choice != (schema.Choice{}) {
			t.Errorf("the step %s still has %+v of the graph %s", st.Name, st.Choice, st.Graph)
		}
	}
	if n, want := len(stepsOf(bare)), len(stepsOf(was)); n != want {
		t.Errorf("%d steps, want %d", n, want)
	}
	if !reflect.DeepEqual(was, choiceGraph()) {
		t.Error("the graph that was given was changed")
	}
}
