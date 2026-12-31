package engine

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/gatewayfake"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// A realm for a test: its name and version, the lines of its pack.yaml after those, and its files.
type realmFiles struct {
	name, version, pack string
	files               map[string]string
}

// realmsSetup says how startRealms makes a run with several realms. The first realm leads, with the
// nodes; leaves maps each leaf of the project to the realm it is pinned to ("" pins none).
type realmsSetup struct {
	mode, nodes, script, roles, budget string
	noSpec                             bool // the nodes are used as they are, also when they create repositories and have no spec stage
	realms                             []realmFiles
	leaves                             map[string]string
	consumes                           map[string][]string          // the leaves each leaf of the project consumes
	below                              string                       // a project that the project lists: the leaves under this path are its own, and are checked out
	leafFiles                          map[string]map[string]string // more files of a leaf's commit, by its path
	runtime                            string                       // the realm the project pins as its runtime realm, at its version; "" pins none
	design                             string                       // the run's design input folder; "" gives none
	hooks                              run.Hooks
	built                              func(project string) // when set, called with the project before the run starts
	project                            *string              // when set, tryRealms stores the project's folder here, so a test can look at it after a refused Start
	sandbox                            *sandboxfake.Sandbox // when set, the config has a sandbox section and the fake runs the leaves' commands
	work                               string               // when set, the run works in a copy of the project in this work folder, as ygg run does
}

const defaultRoles = "roles:\n  planner: { agent: scripted, model: none, options: { script: script.yaml } }\n  implementer: { agent: scripted, model: none, options: { script: script.yaml } }\n  reviewer: { agent: scripted, model: none, options: { script: script.yaml } }\n"

// startRealms writes a realm store, a project pinned to those realms and a factory.yaml, and starts a run.
func startRealms(t *testing.T, o realmsSetup) *run.Run {
	t.Helper()
	r, err := tryRealms(t, o)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// madeUpCredentials is a holder that was given a made-up variable for each credential, so that a run whose roles
// name a real adapter starts: a run refuses a credential with no source.
func madeUpCredentials(t *testing.T) *credentials.Holder {
	t.Helper()
	f := &schema.Factory{Endpoints: map[string]schema.Endpoint{schema.EndpointClaude: {}}}
	h := credentials.New(f, []string{"CLAUDE_CODE_OAUTH_TOKEN=made-up", "OPENROUTER_API_KEY=made-up"}, io.Discard, false)
	t.Cleanup(h.Close)
	return h
}

// tryRealms is startRealms that returns the error Start refused with.
func tryRealms(t *testing.T, o realmsSetup) (*run.Run, error) {
	t.Helper()
	store, cfg := t.TempDir(), t.TempDir()
	lead := o.realms[0]
	if !o.noSpec {
		o.nodes, o.script = withSpecStage(o.nodes, o.script)
	}
	for i, r := range o.realms {
		dir := filepath.Join(store, r.name)
		files := map[string]string{"pack.yaml": "name: " + r.name + "\nversion: " + r.version + "\n" + r.pack}
		if i == 0 {
			files["pack.yaml"] += "graph: graph.yaml\n"
			files["spec-stage.md"] = "Write the spec.\n"
			files["graph.yaml"] = "name: " + r.name + "\nversion: 1.0.0\nschema: 2\nnodes:\n" + o.nodes
		}
		for f, body := range r.files {
			files[f] = body
		}
		for f, body := range files {
			if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, f), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	version := map[string]string{}
	for _, r := range o.realms {
		version[r.name] = r.version
	}
	root := treetest.Node{Owner: "ouroboric-dev", Visibility: "private", GraphPin: treetest.Pin{Realm: lead.name, Version: lead.version}, Children: map[string]treetest.Node{}}
	for path, name := range o.leaves {
		var pin treetest.Pin
		if name != "" {
			pin = treetest.Pin{Realm: name, Version: version[name]}
		}
		root.Children[path] = treetest.Node{Owner: "ouroboric-dev", Visibility: "private", Leaf: true, Pin: pin,
			Consumes: o.consumes[path], Files: o.leafFiles[path]}
	}
	if o.runtime != "" {
		root.RuntimePin = treetest.Pin{Realm: o.runtime, Version: version[o.runtime]}
	}
	if o.below != "" {
		shop := treetest.Node{Owner: root.Owner, Visibility: root.Visibility, RuntimePin: root.RuntimePin, Children: map[string]treetest.Node{}}
		for path, leaf := range root.Children {
			if own, in := strings.CutPrefix(path, o.below+"/"); in {
				shop.Children[own] = leaf
				delete(root.Children, path)
			}
		}
		root.Children[o.below] = shop
	}
	project := treetest.Build(t, root)
	if o.below != "" {
		treetest.Git(t, project, "submodule", "update", "-q", "--init", "--recursive")
	}
	if o.project != nil {
		*o.project = project
	}
	if o.built != nil {
		o.built(project)
	}
	if o.mode == "" {
		o.mode = "key-points"
	}
	if o.roles == "" {
		o.roles = defaultRoles
	}
	if o.budget == "" {
		o.budget = "budget:\n  per_run: { tokens: 1000000, turns: 1000 }\n  per_day: { tokens: 2000000, turns: 2000 }\n"
	}
	o.budget = strings.TrimRight(o.budget, "\n") + "\n  journal: " + filepath.Join(cfg, "spend") + "\n"
	factory := "mode: " + o.mode + "\n" + o.roles + o.budget + "realms:\n  dir: " + store + "\ngraphs:\n  dir: " + store + "\n"
	if o.sandbox != nil {
		factory += "sandbox:\n  engine: unix:///run/ygg-test.sock\n"
		o.hooks.NewSandbox = func(*run.SandboxSetup, string) (gungnir.Sandbox, error) { return o.sandbox, nil }
		o.hooks.Gateways = &gatewayfake.Engines{}
	}
	for f, body := range map[string]string{
		"script.yaml":  withPlanStep(o.nodes, o.script),
		"factory.yaml": factory,
	} {
		if err := os.WriteFile(filepath.Join(cfg, f), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	opts := run.Options{Project: project, Config: filepath.Join(cfg, "factory.yaml"), Graph: lead.name, Design: o.design, Hooks: o.hooks, Credentials: madeUpCredentials(t)}
	if o.work != "" {
		id, err := run.NewIDNow()
		if err != nil {
			t.Fatal(err)
		}
		made, _, err := runcopy.Make(t.Context(), runcopy.Spec{Work: o.work, Run: id, Project: project})
		if err != nil {
			t.Fatal(err)
		}
		opts.ID, opts.Project, opts.Operator = id, filepath.Join(runcopy.Root(o.work, id), made.Name), made.Project
	}
	r, err := run.Start(context.Background(), opts)
	if err != nil {
		return nil, err
	}
	t.Cleanup(func() { r.Close() })
	return r, nil
}

// planStep is the session of the scratch planner that a task shape starts with, for a test whose tasks do not
// matter to it: planDone, one task in repos/app. A test that needs its own tasks gives the planner's step (withPlan).
const planStep = "  plan:\n    - result: { status: ok, summary: planned, output: '" + planDone + "' }\n"

// withSpecStage puts a spec stage before the nodes of a test that creates repositories and has none, since a graph needs
// one. Its spec names each repository that such a test writes into the leaves file by hand.
func withSpecStage(nodes, script string) (string, string) {
	if !strings.Contains(nodes, "creates: true") || strings.Contains(nodes, "output: ygg.spec/v1") {
		return nodes, script
	}
	answer := "    - result: { status: ok, summary: wrote the spec, output: '" + specOf("repos/api", "repos/web", "repos/a-web", "repos/z-api", "apps/site", "apps/web", "services/api", "tools/a") + "' }\n"
	step := "  spec-stage:\n" + strings.Repeat(answer, 3) // a test may walk the run from its start again
	return "  - { id: spec-stage, kind: agent, role: planner, prompt: spec-stage.md, scratch: true, input: [decisions, rejection, refusal], output: ygg.spec/v1 }\n" + nodes,
		"steps:\n" + step + strings.TrimPrefix(strings.TrimPrefix(script, "steps: {}\n"), "steps:\n")
}

// specFirst runs the spec stage of withSpecStage, for a test that then calls runInit itself.
func specFirst(t *testing.T, r *run.Run) {
	t.Helper()
	if err := runScratch(bg, r, r.Nodes()[0]); err != nil {
		t.Fatal(err)
	}
}

// withPlanStep adds planStep to script when the nodes start with the scratch planner and the script has no
// step of its own for it.
func withPlanStep(nodes, script string) string {
	if !strings.Contains(nodes, "{ id: plan, kind: agent, role: planner, prompt: p.md, scratch: true") || strings.Contains(script, "\n  plan:\n") {
		return script
	}
	if script == "steps: {}\n" {
		return "steps:\n" + planStep
	}
	return strings.Replace(script, "steps:\n", "steps:\n"+planStep, 1)
}

// transcriptPrompt returns the prompt a scripted session of node got in attempt 1.
func transcriptPrompt(t *testing.T, r *run.Run, node string) string { return promptOf(t, r, node+"-1") }

const leadAndOther = "checks:\n  unit: [sh, -c, \"echo lead > ran-by.txt\"]\n"

func twoRealms() []realmFiles {
	return []realmFiles{
		{name: "midgard-react", version: "0.1.0", pack: leadAndOther, files: map[string]string{"p.md": "Graph prompt.\n"}},
		{name: "helheim-go", version: "0.2.0", pack: "checks:\n  unit: [sh, -c, \"echo other > ran-by.txt\"]\n", files: map[string]string{"prompts/implementer.md": "Other realm's implementer prompt.\n"}},
	}
}

func TestANodeReadsItsPromptAndRunsItsChecksFromItsOwnRealm(t *testing.T) {
	t.Parallel()
	r := startRealms(t, realmsSetup{realms: twoRealms(), leaves: map[string]string{"repos/api": "helheim-go", "repos/web": "midgard-react"},
		nodes:  "  - { id: web-build, kind: agent, role: implementer, prompt: p.md, repo: repos/web, input: [rejection], output: ygg.implement/v1 }\n  - { id: api-touch, kind: exec, run: [echo, api], repo: repos/api }\n",
		script: "steps:\n  api-web-build:\n    - result: { status: ok, summary: built, output: '{\"summary\": \"done\"}' }\n  web-build:\n    - result: { status: ok, summary: built, output: '{\"summary\": \"done\"}' }\n"})
	ctx := context.Background()
	api := schema.Node{ID: "api-web-build", Task: "api", Kind: schema.KindAgent, Role: "implementer", Prompt: "prompts/implementer.md", Repo: "repos/api", Realm: "helheim-go", Checks: []string{"unit"}, Output: string(schema.ContractImplement)}
	if err := runAgent(ctx, r, api); err != nil {
		t.Fatalf("runAgent() = %v", err)
	}
	if got := transcriptPrompt(t, r, "api-web-build"); !strings.Contains(got, "Other realm's implementer prompt.") {
		t.Errorf("the api's implementer got %q; its prompt is in the realm of its leaf", got)
	}
	web := schema.Node{ID: "web-build", Kind: schema.KindAgent, Role: "implementer", Prompt: "p.md", Repo: "repos/web", Output: string(schema.ContractImplement)}
	if err := runAgent(ctx, r, web); err != nil {
		t.Fatalf("runAgent() = %v", err)
	}
	if got := transcriptPrompt(t, r, "web-build"); !strings.Contains(got, "Graph prompt.") {
		t.Errorf("a node with no realm got %q; it is the graph pack's", got)
	}
	if err := runChecks(ctx, r, api, 1, api.Checks, "repos/api", r.RepoDir("repos/api")); err != nil {
		t.Fatalf("runChecks() = %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(r.RepoDir("repos/api"), "ran-by.txt")); strings.TrimSpace(string(b)) != "other" {
		t.Errorf("the api's check was run by %q; the check of helheim-go is the one to run", b)
	}
	web.Checks = []string{"unit"}
	if err := runChecks(ctx, r, web, 1, web.Checks, "repos/web", r.RepoDir("repos/web")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(r.RepoDir("repos/web"), "ran-by.txt")); strings.TrimSpace(string(b)) != "lead" {
		t.Errorf("the web's check was run by %q", b)
	}
}

// Replaces the test that named the realm that led a run: the move of a leaf whose
// realm has no acceptance check still runs the check of the realm that has it. The realm is now the leaf realm
// that defines the check; no realm leads a run any more.
func TestAPointersAcceptanceChecksAreTheRealmsThatDefineThemEvenInALeafOfAnotherRealm(t *testing.T) {
	t.Parallel()
	realms := twoRealms()
	realms[0].pack += "  accept: [sh, -c, \"echo midgard > accepted-by.txt\"]\n"
	r := startRealms(t, realmsSetup{realms: realms, leaves: map[string]string{"repos/api": "helheim-go", "repos/web": "midgard-react"},
		nodes: "  - { id: api-touch, kind: exec, run: [echo, api], repo: repos/api }\n  - { id: web-touch, kind: exec, run: [echo, web], repo: repos/web }\n", script: "steps: {}\n"})
	api := schema.Node{ID: "move", Kind: schema.KindPointer, Repo: "repos/api", Realm: "helheim-go", Acceptance: []string{"accept"}}
	// The acceptance check runs in the project, on the host: helheim-go defines no accept, and midgard-react does.
	if err := runAcceptance(context.Background(), r, api, 1, r.Project, "repos/api", ""); err != nil {
		t.Fatalf("runAcceptance() = %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(r.Project, "accepted-by.txt")); strings.TrimSpace(string(b)) != "midgard" {
		t.Errorf("the acceptance check was run by %q", b)
	}
	// A leaf's own checks are its realm's alone: helheim-go's leaf has no accept to run.
	var nf *nodeFailure
	if err := runChecks(context.Background(), r, api, 1, api.Acceptance, "repos/api", r.RepoDir("repos/api")); !errors.As(err, &nf) {
		t.Errorf("runChecks() = %v; a leaf's checks come from its own realm only", err)
	}
}

func TestACheckTheRealmDoesNotDefineIsAnErrorNotAPanic(t *testing.T) {
	t.Parallel()
	r := startRealms(t, realmsSetup{realms: twoRealms(), leaves: map[string]string{"repos/api": "helheim-go"},
		nodes: "  - { id: api-touch, kind: exec, run: [echo, api], repo: repos/api }\n", script: "steps: {}\n"})
	n := schema.Node{ID: "land", Kind: schema.KindMerge, Repo: "repos/api", Realm: "helheim-go", Checks: []string{"nope"}}
	err := runChecks(context.Background(), r, n, 1, n.Checks, "repos/api", r.RepoDir("repos/api"))
	var nf *nodeFailure
	if !errors.As(err, &nf) || !strings.Contains(err.Error(), "the realm helheim-go defines no check nope") {
		t.Errorf("runChecks() = %v", err)
	}
	steps := &loopSteps{r: r, n: schema.Node{ID: "build", Kind: schema.KindLoop, Repo: "repos/api", Realm: "helheim-go"}}
	if _, err := steps.Check(context.Background(), 1, "nope"); !errors.As(err, &nf) || !strings.Contains(err.Error(), "defines no check nope") {
		t.Errorf("the loop's Check() = %v", err)
	}
}
