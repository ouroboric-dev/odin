package run

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/task/tasktest"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// leadPack copies the toy lead graph pack, whose task shape takes its loop's prompt and its checks from the realm
// of the task's leaf, and lets a test change its graph.
func leadPack(t *testing.T, change func(graph string) string) string {
	t.Helper()
	src, err := filepath.Abs("../../testdata/realms/midgard-toy")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	if change != nil {
		b, err := os.ReadFile(filepath.Join(dir, "graph.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "graph.yaml"), []byte(change(string(b))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// loadForChecks loads what GraphChecks reads, as Prepare loads it: factory.yaml, the graph pack and its graph.
func loadForChecks(t *testing.T, cfgPath, packDir string) (*schema.Factory, *realm.Realm, *schema.Graph) {
	t.Helper()
	cfg, err := schema.LoadFactory(cfgPath, adapters.All)
	if err != nil {
		t.Fatal(err)
	}
	pack, err := realm.Load(packDir)
	if err != nil {
		t.Fatal(err)
	}
	g, err := schema.LoadGraph(filepath.Join(pack.Dir, pack.Pack.Graph))
	if err != nil {
		t.Fatal(err)
	}
	return cfg, pack, g
}

// The graph editor's verdict is in the words of ygg run (graph editor spec §3.4): what GraphChecks refuses, it
// refuses with the text Prepare gives for a project on the same pack and config.
func TestGraphChecksSameWords(t *testing.T) {
	t.Parallel()
	tk := tasktest.New(t)
	sandboxScript := filepath.Join(toySandbox(t), "script.yaml")
	cases := map[string]struct {
		pack, cfg string
		leaves    []string // of the project Prepare runs on
		says      string   // what the refusal is about
	}{
		"a role factory.yaml lacks": {
			pack: leadPack(t, nil),
			cfg:  writeConfig(t, t.TempDir(), "roles:\n  planner: { agent: scripted, model: none, options: { script: SCRIPT } }\n"+fullCaps),
			says: "no agent and no model: implement (role implementer)",
		},
		"a missing prompt file": {
			pack: loopRealm(t, map[string]func(string) string{"graph.yaml": func(s string) string {
				return strings.Replace(s, "prompts/review-quality.md", "prompts/nope.md", 1)
			}}),
			cfg:    loopConfig(t, loopRoles),
			leaves: []string{"repos/app"},
			says:   "node build-quality: stat ",
		},
		"a skill the library lacks": {
			pack:   realmWithSkills(t, "no-such-skill"),
			cfg:    writeConfig(t, t.TempDir(), scriptedRoles+fullCaps),
			leaves: []string{"repos/app"},
			says:   "the graph names a skill the library lacks",
		},
		"a publish whose source takes no rejection": {
			// With its gate gone, nothing but the publish sends the design back, so the graph itself still parses.
			pack: leadPack(t, func(g string) string {
				g = strings.Replace(g, "  - { id: design-gate, kind: gate, gate: design }\n", "", 1)
				return strings.Replace(g, "input: [brief, rejection], output: ygg.design/v1", "input: [brief], output: ygg.design/v1", 1)
			}),
			cfg:  writeConfig(t, t.TempDir(), scriptedRoles+fullCaps),
			says: "node design-docs: when the secret scan stops it, publish runs design again",
		},
		"a grade node with a grader and no sandbox section": {
			pack: gradeRealm(t),
			cfg: writeConfig(t, t.TempDir(), "roles:\n  planner: { agent: scripted, model: none, options: { script: "+sandboxScript+" } }\n  implementer: { agent: scripted, model: none, options: { script: "+sandboxScript+" } }\n"+
				fullCaps+graderBlock(tk)),
			leaves: []string{"repos/app"},
			says:   "node score grades the run with the grader of",
		},
		"a missing prompt file of a reviewer of a task's loop": {
			pack: leadPack(t, func(g string) string {
				return strings.Replace(g, "input: [task, rejection, refusal, open_findings, check_results], output: ygg.implement/v1 }",
					"input: [task, rejection, refusal, open_findings, check_results], output: ygg.implement/v1, reviewers: [ { id: quality, role: planner, prompt: prompts/nope.md, input: [change, open_findings, check_results, rejection], output: ygg.review/v1 } ] }", 1)
			}),
			cfg:  writeConfig(t, t.TempDir(), scriptedRoles+fullCaps),
			says: "node tasks-implement-quality: stat ",
		},
		"parts, and no plan gate before the tasks": {
			pack: leadPack(t, func(g string) string {
				return strings.Replace(strings.Replace(g, "kind: tasks,", "kind: tasks, parts: true,", 1), "gate: plan,", "gate: feature,", 1)
			}),
			cfg:  writeConfig(t, t.TempDir(), scriptedRoles+fullCaps),
			says: "asks for the parts of a plan, and no plan gate stands between it and tasks",
		},
		"a node that names no repo": {
			pack: leadPack(t, func(g string) string { return g + "  - { id: stray, kind: exec, run: [echo] }\n" }),
			cfg:  writeConfig(t, t.TempDir(), scriptedRoles+fullCaps),
			says: "node stray names no repo",
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, want := Prepare(ctx, Options{Project: treetest.Project(t, c.leaves...), Config: c.cfg, Graph: c.pack})
			if want == nil || !strings.Contains(want.Error(), c.says) {
				t.Fatalf("Prepare() = %v, want a refusal that says %q", want, c.says)
			}
			cfg, pack, g := loadForChecks(t, c.cfg, c.pack)
			if got := GraphChecks(cfg, c.cfg, pack, g); got == nil || got.Error() != want.Error() {
				t.Errorf("GraphChecks() = %v\nPrepare()     = %v\nwant the same text", got, want)
			}
		})
	}
}

// A task's loop takes its prompt from the realm of its leaf, so the graph pack holds no prompt file for it.
func TestGraphChecksLeafRealmPrompt(t *testing.T) {
	t.Parallel()
	cfgPath := writeConfig(t, t.TempDir(), scriptedRoles+fullCaps)
	cfg, pack, g := loadForChecks(t, cfgPath, leadPack(t, nil))
	fe := g.Index("tasks")
	loop := &g.Nodes[fe].Body[0]
	if loop.Kind != schema.KindLoop || loop.RealmFrom != schema.RealmLeaf || loop.Prompt != "" {
		t.Fatalf("the fixture's first task node = %+v, want a loop of realm leaf with no prompt", *loop)
	}
	if err := GraphChecks(cfg, cfgPath, pack, g); err != nil {
		t.Errorf("GraphChecks() = %v, want none: the realm of the leaf gives the loop its prompt", err)
	}
	// The prompt a task's loop runs with is a file of the leaf's realm (plan.Expand names it), never one the graph
	// pack must hold.
	loop.Prompt = "prompts/of-the-leafs-realm.md"
	if err := GraphChecks(cfg, cfgPath, pack, g); err != nil {
		t.Errorf("GraphChecks() = %v, want none: the loop's prompt is not looked for in the graph pack", err)
	}
}

// A graph whose task shape takes its realm from the leaf needs a realm that offers a leaf recipe: a run refuses
// any other when the plan expands (plan.Expand), so the verdict refuses it for the whole graph.
func TestRealmChecksNoLeafRecipe(t *testing.T) {
	t.Parallel()
	bare, err := realm.Load(toy(t)) // a pack with checks and leaves of its own, and no leaf recipe
	if err != nil {
		t.Fatal(err)
	}
	if bare.Pack.Leaf != nil {
		t.Fatalf("the toy pack has a leaf recipe: %+v", bare.Pack.Leaf)
	}
	lead, err := schema.LoadGraph(filepath.Join(leadPack(t, nil), "graph.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	want := "the realm toy offers no leaf recipe, so it can't provide the leaves of this graph"
	if err := RealmChecks(lead, bare); err == nil || err.Error() != want {
		t.Errorf("RealmChecks() = %v, want %q", err, want)
	}
	// The toy graph names its own repos and no node of it takes its realm from the leaf, so it asks the realm for
	// no recipe.
	own, err := schema.LoadGraph(filepath.Join(bare.Dir, bare.Pack.Graph))
	if err != nil {
		t.Fatal(err)
	}
	if err := RealmChecks(own, bare); err != nil {
		t.Errorf("RealmChecks() = %v, want none: no node of the graph has realm: leaf", err)
	}
	// And the lead graph is accepted with a realm that offers a recipe.
	if err := RealmChecks(lead, midgardToy(t, "Build the `task` you are given.\n")); err != nil {
		t.Errorf("RealmChecks() = %v, want none: the realm offers a leaf recipe", err)
	}
}

// RealmChecks holds the realm's implementer prompt to the graph's loops, as CheckRealmPrompts does for a run.
func TestRealmChecksImplementerPrompt(t *testing.T) {
	t.Parallel()
	rl := midgardToy(t, "Build the `task` you are given. Read the `brief` too.\n")
	g, err := schema.LoadGraph(filepath.Join(rl.Dir, "graph.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	want := CheckRealmPrompts(g, []*realm.Realm{rl})
	if want == nil || !strings.Contains(want.Error(), "names the input brief, which loop implement does not declare") {
		t.Fatalf("CheckRealmPrompts() = %v, want a refusal: the loop does not declare brief", want)
	}
	if err := RealmChecks(g, rl); err == nil || err.Error() != want.Error() {
		t.Errorf("RealmChecks() = %v, want %q", err, want)
	}
}

// The plan gate counts only between the node that asks for parts and the tasks. A graph that builds no tasks needs none.
func TestAGraphWithPartsNeedsAPlanGate(t *testing.T) {
	t.Parallel()
	asks := schema.Node{ID: "ready", Kind: schema.KindTasks, Parts: true}
	gate := schema.Node{ID: "plan-gate", Kind: schema.KindGate, Gate: gungnir.GatePlan}
	other := schema.Node{ID: "spec-gate", Kind: schema.KindGate, Gate: gungnir.GateSpec}
	tasks := schema.Node{ID: "tasks", Kind: schema.KindForeach}
	plain := schema.Node{ID: "ready", Kind: schema.KindTasks}
	for name, c := range map[string]struct {
		nodes   []schema.Node
		refused bool
	}{
		"a gate between":      {[]schema.Node{asks, other, gate, tasks}, false},
		"no gate":             {[]schema.Node{asks, tasks}, true},
		"another gate":        {[]schema.Node{asks, other, tasks}, true},
		"a gate before":       {[]schema.Node{gate, asks, tasks}, true},
		"a gate after":        {[]schema.Node{asks, tasks, gate}, true},
		"it builds no tasks":  {[]schema.Node{asks}, false},
		"it asks for no part": {[]schema.Node{plain, tasks}, false},
		"a second plan with no parts after the gate": {[]schema.Node{asks, gate, plain, tasks}, true},
		"a first plan with no parts":                 {[]schema.Node{plain, asks, gate, tasks}, true},
		"two plans with parts, each with its gate":   {[]schema.Node{asks, gate, tasks, asks, gate, tasks}, false},
	} {
		if err := checkPartsGate("graph.yaml", c.nodes); (err != nil) != c.refused {
			t.Errorf("%s: checkPartsGate() = %v, want refused: %v", name, err, c.refused)
		}
	}
}
