package cli

import (
	"context"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gleipnir/scripted"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/process"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/jormungandr"
	"go.yaml.in/yaml/v3"
)

// smokeChangeDir is the change smoke's kit (change graph CG-T15): the scripted agents' answers, the example
// factory.yaml, the brief and the fixture project, Example Studio's umbrella with its one leaf.
var smokeChangeDir = filepath.Join("..", "..", "testdata", "smoke-change")

// smokeChangeLeaf is the fixture's one leaf, by its path in the umbrella; the kit keeps its files in project/leaf.
// ouroboric's ygg-smoke-change.sh adds the leaf at this path.
const smokeChangeLeaf = "tools/hello"

// smokeChangeMark is the line the kit's proposal planner writes into its copy of the project: the file WRITTEN, and
// a copied file it edits. ygg-smoke-change.sh looks for it in every commit of the project and of the leaf, and
// fails when it finds it: what a planner writes in its copy never reaches the project (spec §3.3).
const smokeChangeMark = "smoke-change: the proposal planner wrote this in its copy of the project"

// The change smoke run reads these files on a real engine; this test keeps them loadable, every scripted answer a
// valid document of its session's contract, the proposal and the delta inside the fixture's leaves, and the
// implementer's change a real one: it builds, passes its tests and its new test fails on the leaf as it was. The
// hand list of sessions needs nothing beside odin, so it runs in CI; the subtest that resolves voluspa/change from
// the libraries beside odin holds the hand list to the graph, and skips without them.
func TestTheChangeSmokeFilesLoad(t *testing.T) {
	t.Parallel()
	if _, err := scripted.Load(filepath.Join(smokeChangeDir, "script.yaml")); err != nil {
		t.Fatalf("script.yaml does not load: %v", err)
	}
	sc := smokeChangeScript(t)

	// The fixture: Example Studio's umbrella, with one leaf of nidavellir-go.
	u, err := schema.LoadUmbrella(filepath.Join(smokeChangeDir, "project"))
	if err != nil {
		t.Fatalf("the fixture's umbrella.yaml: %v", err)
	}
	if !u.Root || u.Owner != "example-studio" {
		t.Errorf("the fixture's umbrella is root %v, owner %q; want Example Studio's project, example-studio", u.Root, u.Owner)
	}
	if c := u.Children[smokeChangeLeaf]; len(u.Children) != 1 || c.Kind != schema.ChildLeaf || c.Realm != "nidavellir-go" || c.RealmVersion != "0.1.0" {
		t.Errorf("the fixture's umbrella lists %+v; want the one leaf %s of nidavellir-go 0.1.0", u.Children, smokeChangeLeaf)
	}
	leaves := []string{smokeChangeLeaf}
	mod, err := os.ReadFile(filepath.Join(smokeChangeDir, "project", "leaf", "go.mod"))
	if err != nil || strings.Contains(string(mod), "require") {
		t.Errorf("the leaf's go.mod is %q (%v); a tool on the standard library, as the realm's template is", mod, err)
	}

	// The planners' documents: each passes its contract, and names only the fixture's leaf.
	proposal, err := schema.Decode[schema.Proposal](schema.ContractProposal, []byte(mustSmokeContentOutput(t, sc, "proposal")))
	if err != nil {
		t.Fatalf("the proposal: %v", err)
	}
	if !slices.Equal(proposal.Leaves, leaves) {
		t.Errorf("the proposal names the leaves %v, want %v", proposal.Leaves, leaves)
	}
	delta, err := schema.Decode[schema.Delta](schema.ContractDelta, []byte(mustSmokeContentOutput(t, sc, "spec")))
	if err != nil {
		t.Fatalf("the delta: %v", err)
	}
	if !slices.Equal(delta.Leaves, leaves) {
		t.Errorf("the delta names the leaves %v, want %v (Odin refuses a leaf the project does not list)", delta.Leaves, leaves)
	}
	plan, err := schema.Decode[schema.Plan](schema.ContractPlan, []byte(mustSmokeContentOutput(t, sc, "plan")))
	if err != nil {
		t.Fatalf("the plan: %v", err)
	}
	if err := schema.CheckReady(schema.FeaturesFromPlan(plan), leaves); err != nil {
		t.Errorf("the plan is not ready: %v", err)
	}
	for _, task := range plan.Tasks {
		// change-plan's rule: a task's text names the files and the functions it changes.
		if task.Layer != smokeChangeLeaf || !strings.Contains(task.Text, "main.go") || !strings.Contains(task.Text, "run") {
			t.Errorf("task %s is in %s and says %q; want the leaf %s, naming main.go and its function run", task.ID, task.Layer, task.Text, smokeChangeLeaf)
		}
	}
	checkSmokeContentAnswers(t, sc, smokeChangeSessions(plan))

	// The proposal planner writes WRITTEN in its copy of the project and edits a copied file, in a copy laid out as
	// Odin exports it (the umbrella's files, the leaf's at its path).
	t.Run("the proposal planner writes in its copy", func(t *testing.T) {
		t.Parallel()
		checkSmokeChangePlannerWrites(t, sc)
	})
	// The implementer's change is real: it builds, it is formatted, vet and its tests pass, and its new test fails on
	// the leaf as the fixture has it (the realm's tdd rung).
	t.Run("the implementer's change holds on the leaf", func(t *testing.T) {
		t.Parallel()
		checkSmokeChangeImplementer(t, sc, plan)
	})

	brief, err := os.ReadFile(filepath.Join(smokeChangeDir, "brief.md"))
	if err != nil || !strings.Contains(string(brief), "`hello NAME`") {
		t.Errorf("brief.md does not ask for hello NAME: %q, %v", brief, err)
	}
	// The example: scripted agents for every role the graph names, the libraries and the realms under the umbrella,
	// unattended, with the proposal's gate (design) passing by itself, and no grader.
	cfg, err := schema.LoadFactory(filepath.Join(smokeChangeDir, "factory.example.yaml"), adapters.All)
	if err != nil {
		t.Fatalf("factory.example.yaml: %v", err)
	}
	example, err := os.ReadFile(filepath.Join(smokeChangeDir, "factory.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"planner", "implementer", "reviewer", "retrospective"} {
		if !strings.Contains(string(example), role+": { agent: scripted, model: none, options: { script: /home/OPERATOR/yggdrasil/engine/odin/testdata/smoke-change/script.yaml } }") {
			t.Errorf("factory.example.yaml gives the %s no script", role)
		}
	}
	if cfg.Mode != gungnir.ModeUnattended || cfg.Gates[gungnir.GateDesign] != "auto" || cfg.Grader != nil {
		t.Errorf("factory.example.yaml: mode %s, the design gate %q, a grader %v; want unattended, auto, none", cfg.Mode, cfg.Gates[gungnir.GateDesign], cfg.Grader != nil)
	}
	if !strings.Contains(string(example), "realms:\n  dir: /home/OPERATOR/yggdrasil/realms") {
		t.Errorf("factory.example.yaml has no realms: dir under realms/")
	}
	for name, want := range map[string]string{
		"voluspa":     "/home/OPERATOR/yggdrasil/libraries/voluspa",
		"jormungandr": "/home/OPERATOR/yggdrasil/engine/jormungandr",
	} {
		if cfg.Libraries[name].Dir != want {
			t.Errorf("factory.example.yaml: the library %s is in %q, want %s", name, cfg.Libraries[name].Dir, want)
		}
	}

	// The graph itself, resolved from the libraries beside odin as a run resolves it: the script answers every
	// session it runs and no other, the hand list above is that set, the proposal reads the project, and the
	// example gives every role the graph names.
	t.Run("the resolved voluspa/change", func(t *testing.T) {
		t.Parallel()
		base := t.TempDir()
		voluspa, jorm := copyBesideOdin(t, base, "voluspa"), copyBesideOdin(t, base, "jormungandr")
		res, err := process.Resolve(process.Request{Graph: "voluspa/change", Switches: jormungandr.Switches(), Libraries: map[string]process.Library{
			"voluspa":     {Name: "voluspa", FS: os.DirFS(voluspa), Local: true},
			"jormungandr": {Name: "jormungandr", FS: os.DirFS(jorm), Local: true},
		}})
		if err != nil {
			t.Fatalf("Resolve(voluspa/change) = %v", err)
		}
		sessions := smokeContentGraphSessions(t, res.Flat, sc)
		checkSmokeContentAnswers(t, sc, sessions)
		if hand := smokeChangeSessions(plan); !maps.Equal(hand, sessions) {
			t.Errorf("smokeChangeSessions lists %v; voluspa/change runs %v", slices.Sorted(maps.Keys(hand)), slices.Sorted(maps.Keys(sessions)))
		}
		i := res.Flat.Index("proposal")
		if i < 0 || !slices.Contains(res.Flat.Nodes[i].Input, schema.SourceProject) {
			t.Errorf("the node proposal does not read %s, so its planner has no copy to write in", schema.SourceProject)
		}
		for _, n := range res.Flat.All() {
			roles := []string{n.Role}
			for _, rv := range n.Reviewers {
				roles = append(roles, rv.Role)
			}
			for _, role := range roles {
				if _, ok := cfg.Roles[role]; role != "" && !ok {
					t.Errorf("factory.example.yaml has no role %s, which the node %s of voluspa/change names", role, n.ID)
				}
			}
		}
	})
}

// smokeChangeSessions are the sessions voluspa/change runs for plan, by key, each with the contract its node
// declares: the proposal, the delta (node spec), its conformance review, the plan, its reuse review and the retro by
// node id, and for each task its implementer (<task>-implement) and the loop's three reviewers. The grade runs no
// session, and with no grader in factory.yaml it is skipped. It mirrors the graph by hand, so that
// TestTheChangeSmokeFilesLoad needs nothing beside odin; its subtest that resolves the graph derives the same set.
func smokeChangeSessions(plan schema.Plan) map[string]schema.Contract {
	sessions := map[string]schema.Contract{"proposal": schema.ContractProposal, "spec": schema.ContractDelta,
		"conformance": schema.ContractConformance, "plan": schema.ContractPlan, "reuse-review": schema.ContractReuseReview,
		"retro": schema.ContractRetro}
	for _, task := range schema.FeaturesFromPlan(plan) {
		key := task.Slug() + "-implement"
		sessions[key] = schema.ContractImplement
		for _, rv := range []string{"spec-compliance", "simplicity", "quality"} {
			sessions[key+"-"+rv] = schema.ContractReview
		}
	}
	return sessions
}

// checkSmokeChangePlannerWrites runs the proposal planner's answer in a workspace whose project/ holds the fixture
// as Odin exports it, and holds it to spec §3.3's proof: it writes project/WRITTEN and edits at least one file the
// copy holds, each with the mark. That the project never sees either is the smoke run's to prove.
func checkSmokeChangePlannerWrites(t *testing.T, sc scripted.Script) {
	ws := t.TempDir()
	cp := filepath.Join(ws, "project")
	if err := os.CopyFS(filepath.Join(cp, filepath.FromSlash(smokeChangeLeaf)), os.DirFS(filepath.Join(smokeChangeDir, "project", "leaf"))); err != nil {
		t.Fatal(err)
	}
	umbrella, err := os.ReadFile(filepath.Join(smokeChangeDir, "project", schema.UmbrellaFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cp, schema.UmbrellaFile), umbrella, 0o644); err != nil {
		t.Fatal(err)
	}
	before := map[string]string{}
	var edits []string
	for _, a := range sc.Steps["proposal"][0].Actions {
		if a.Write == nil || a.Write.Path == "project/WRITTEN" {
			continue
		}
		rel, ok := strings.CutPrefix(a.Write.Path, "project/")
		if !ok {
			continue
		}
		b, err := os.ReadFile(filepath.Join(cp, filepath.FromSlash(rel)))
		if err != nil {
			t.Errorf("the proposal planner writes %s, which is no file of the project's copy: %v", a.Write.Path, err)
			continue
		}
		before[rel] = string(b)
		edits = append(edits, rel)
	}
	agent, err := scripted.Load(filepath.Join(smokeChangeDir, "script.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := agent.Run(context.Background(), gungnir.Task{Node: "proposal", Attempt: 1, Workdir: ws, TranscriptDir: t.TempDir()}); err != nil {
		t.Fatalf("the proposal planner's answer: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(cp, "WRITTEN")); err != nil || !strings.Contains(string(b), smokeChangeMark) {
		t.Errorf("the proposal planner did not write project/WRITTEN with the mark: %q, %v", b, err)
	}
	if len(edits) == 0 {
		t.Errorf("the proposal planner edits no file of the project's copy")
	}
	for _, rel := range edits {
		after, err := os.ReadFile(filepath.Join(cp, filepath.FromSlash(rel)))
		if err != nil || string(after) == before[rel] || !strings.Contains(string(after), smokeChangeMark) {
			t.Errorf("the proposal planner's edit of project/%s does not change it with the mark: %v", rel, err)
		}
	}
}

// checkSmokeChangeImplementer applies each task's first attempt to a copy of the fixture's leaf and holds the result
// to what the realm's ladder asks that this machine can run: gofmt, go vet and go test in module mode, and the tdd
// rung's rule that the task's changed tests fail on the leaf as it was. golangci-lint runs with the leaf's own config
// when it is installed. It skips without go.
func checkSmokeChangeImplementer(t *testing.T, sc scripted.Script, plan schema.Plan) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skipf("go is not installed: %v", err)
	}
	leaf := filepath.Join(smokeChangeDir, "project", "leaf")
	for _, task := range schema.FeaturesFromPlan(plan) {
		key := task.Slug() + "-implement"
		after, parent := t.TempDir(), t.TempDir()
		for _, dir := range []string{after, parent} {
			if err := os.CopyFS(dir, os.DirFS(leaf)); err != nil {
				t.Fatal(err)
			}
		}
		var tests []string
		for _, a := range sc.Steps[key][0].Actions {
			if a.Write == nil {
				t.Fatalf("%s: an action that is no write; this test applies writes only", key)
			}
			p := filepath.Join(after, filepath.FromSlash(a.Write.Path))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(a.Write.Content), 0o644); err != nil {
				t.Fatal(err)
			}
			if strings.HasSuffix(a.Write.Path, "_test.go") {
				tests = append(tests, a.Write.Path)
				if err := os.WriteFile(filepath.Join(parent, filepath.FromSlash(a.Write.Path)), []byte(a.Write.Content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
		if len(tests) == 0 {
			t.Errorf("%s changes no test; the tdd rung refuses Go code without a new or changed test", key)
		}
		if !slices.ContainsFunc(tests, func(f string) bool { return strings.HasPrefix(task.Test, f+" ") }) {
			t.Errorf("%s: the task's named test %q is in none of the tests it writes %v", key, task.Test, tests)
		}
		goTool := func(dir string, args ...string) (string, error) {
			cmd := exec.Command("go", args...)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod", "GOTOOLCHAIN=local")
			out, err := cmd.CombinedOutput()
			return string(out), err
		}
		if out, err := exec.Command("gofmt", "-l", after).CombinedOutput(); err != nil || len(out) != 0 {
			t.Errorf("%s: not gofmt-clean: %s %v", key, out, err)
		}
		for _, args := range [][]string{{"build", "./..."}, {"vet", "./..."}, {"test", "-count=1", "./..."}} {
			if out, err := goTool(after, args...); err != nil {
				t.Errorf("%s: go %s: %v\n%s", key, strings.Join(args, " "), err, out)
			}
		}
		if out, err := goTool(parent, "test", "-count=1", "./..."); err == nil {
			t.Errorf("%s: its tests pass on the leaf as it was, so the tdd rung refuses them:\n%s", key, out)
		}
		if lint, err := exec.LookPath("golangci-lint"); err != nil {
			t.Logf("golangci-lint is not installed: %s is not linted", key)
		} else {
			cmd := exec.Command(lint, "run", "./...")
			cmd.Dir = after
			cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod", "GOTOOLCHAIN=local")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%s: golangci-lint with the leaf's config: %v\n%s", key, err, out)
			}
		}
	}
}

// smokeChangeScript is the kit's script.yaml, as data.
func smokeChangeScript(t *testing.T) scripted.Script {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(smokeChangeDir, "script.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var sc scripted.Script
	if err := yaml.Unmarshal(raw, &sc); err != nil {
		t.Fatal(err)
	}
	return sc
}
