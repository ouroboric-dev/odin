package cli

import (
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gleipnir/scripted"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/process"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/design"
	"github.com/ouroboric-dev/odin/internal/engine"
	"github.com/ouroboric-dev/odin/internal/umbrellatest"
	"go.yaml.in/yaml/v3"
)

// smokeContentDir is the content smoke's kit: the scripted agents' answers, the example factory.yaml and the brief.
var smokeContentDir = filepath.Join("..", "..", "testdata", "smoke-content")

// The content smoke run (v0-H15) reads these files on a real engine; this test keeps them loadable, and every
// scripted answer a valid document of its session's contract. It needs nothing beside odin, so it runs in CI; the
// guard below holds its list of sessions to the software graph itself where voluspa is beside odin.
func TestTheContentSmokeFilesLoad(t *testing.T) {
	t.Parallel()
	if _, err := scripted.Load(filepath.Join(smokeContentDir, "script.yaml")); err != nil {
		t.Errorf("script.yaml does not load: %v", err)
	}
	sc := smokeContentScript(t)
	// The sessions the software graph runs for the script's plan and UI outline, each with its contract: every one
	// has a scripted answer, and the script answers for no other.
	plan, err := schema.Decode[schema.Plan](schema.ContractPlan, []byte(mustSmokeContentOutput(t, sc, "plan")))
	if err != nil {
		t.Fatalf("the plan: %v", err)
	}
	outline, err := schema.Decode[schema.UIOutline](schema.ContractUIOutline, []byte(mustSmokeContentOutput(t, sc, "ui-outline")))
	if err != nil {
		t.Fatalf("the UI outline: %v", err)
	}
	checkSmokeContentAnswers(t, sc, withBoundSessions(smokeContentSessions(plan, outline)))
	// The spec's leaves pin the runtime realm the real helheim-go needs, and the realms at the versions their packs
	// have; the plan is ready for those leaves, and each task has its text and its contract.
	spec, err := schema.Decode[schema.Spec](schema.ContractSpec, []byte(mustSmokeContentOutput(t, sc, "spec")))
	if err != nil {
		t.Fatalf("the spec: %v", err)
	}
	if r := spec.Leaves.Runtime; r == nil || r.Realm != "niflheim-local" || r.RealmVersion != "0.2.0" {
		t.Errorf("the spec's leaves pin the runtime %+v, want niflheim-local 0.2.0", r)
	}
	// The versions are the packs' (TestTheContentSmokeKitsPinTheRealmsAtTheirPackVersions holds them to the packs).
	for leaf, want := range map[string][2]string{"repos/api": {"helheim-go", "0.3.0"}, "repos/web": {"midgard-react", "0.4.0"}} {
		if l := spec.Leaves.Leaves[leaf]; l.Realm != want[0] || l.RealmVersion != want[1] {
			t.Errorf("the spec's leaf %s is %+v, want %s %s", leaf, l, want[0], want[1])
		}
	}
	if err := schema.CheckReady(schema.FeaturesFromPlan(plan), []string{"repos/api", "repos/web"}); err != nil {
		t.Errorf("the plan is not ready: %v", err)
	}
	// A graph with the contract step (change binding-contract-and-scenarios, CS-T07): the script's contract is a valid
	// ygg.contract/v1, the API's health route and the brief's one operation, and the same plan, as plan-bound's answer,
	// builds that operation in the API leaf. Software's plan reads the operations as nothing new.
	contract, err := schema.Decode[schema.APIContract](schema.ContractAPI, []byte(mustSmokeContentOutput(t, sc, "contract")))
	if err != nil {
		t.Fatalf("the contract: %v", err)
	}
	ops, err := contract.Operations()
	if err != nil {
		t.Fatalf("the contract's operations: %v", err)
	}
	var ids []string
	for _, o := range ops {
		ids = append(ids, o.Method+" "+o.Path+" "+o.ID)
	}
	if want := []string{"GET /api/healthz getHealth", "GET /api/version getVersion"}; !slices.Equal(ids, want) {
		t.Errorf("the contract's operations are %v, want %v", ids, want)
	}
	if err := schema.CheckReady(schema.FeaturesFromPlan(plan), []string{"repos/api", "repos/web"}, schema.WithContract("repos/api", ops)); err != nil {
		t.Errorf("the plan is not ready with the script's binding contract: %v", err)
	}
	// A graph with scenarios too (CS-T19, voluspa/software-scenarios): the scenarios step, the node write-scenarios,
	// answers one feature file of two scenarios of GET /api/version, the @api S01 and the @browser S02. The same plan
	// names them: the API task, which builds getVersion, names both, and the web task after it names S02, so S01 runs
	// from the API task's loop on and S02 from the web task's. Software and the contract graph read no task's scenarios.
	scenarios, err := schema.Decode[schema.Scenarios](schema.ContractScenarios, []byte(mustSmokeContentOutput(t, sc, "write-scenarios")))
	if err != nil {
		t.Fatalf("the scenarios: %v", err)
	}
	read, err := scenarios.Read(nil)
	if err != nil {
		t.Fatalf("the scenarios: %v", err)
	}
	var got []string
	for _, s := range read {
		got = append(got, s.ID+" "+s.Level+" "+strings.Join(s.Operations, ","))
	}
	if want := []string{"S01 api getVersion", "S02 browser getVersion"}; !slices.Equal(got, want) {
		t.Errorf("the scenarios are %v, want %v", got, want)
	}
	named := map[string][]string{}
	for _, task := range plan.Tasks {
		named[task.ID] = task.Scenarios
	}
	if want := map[string][]string{"version-T001": {"S01", "S02"}, "version-T002": {"S02"}}; !maps.EqualFunc(named, want, slices.Equal) {
		t.Errorf("the plan's tasks name the scenarios %v, want %v", named, want)
	}
	if err := schema.CheckReady(schema.FeaturesFromPlan(plan), []string{"repos/api", "repos/web"}, schema.WithContract("repos/api", ops),
		schema.WithScenarios("repos/web", read)); err != nil {
		t.Errorf("the plan is not ready with the script's binding contract and scenarios: %v", err)
	}
	// The /api rule (helheim-go#24, midgard-react#57): every path of a task's contract starts with /api/, as the API
	// serves it and the web server forwards it. The web task builds the outline's one screen, home.
	for _, task := range plan.Tasks {
		if task.Text == "" || task.Contract == "" {
			t.Errorf("task %s has no text or no contract", task.ID)
		}
		var contract struct {
			Paths map[string]any `yaml:"paths"`
		}
		if err := yaml.Unmarshal([]byte(task.Contract), &contract); err != nil || len(contract.Paths) == 0 {
			t.Errorf("task %s: the contract has no paths: %v", task.ID, err)
		}
		for path := range contract.Paths {
			if !strings.HasPrefix(path, "/api/") {
				t.Errorf("task %s: the contract's path %s does not start with /api/", task.ID, path)
			}
		}
		want := []schema.View(nil)
		if task.Layer == "repos/web" {
			want = []schema.View{{Screen: "home"}}
		}
		if !slices.EqualFunc(task.Screens, want, func(a, b schema.View) bool { return a.Screen == b.Screen && a.State == b.State }) {
			t.Errorf("task %s builds the screens %+v, want %+v", task.ID, task.Screens, want)
		}
	}
	if len(outline.Screens) != 1 || outline.Screens[0].ID != "home" || outline.Screens[0].Address != "/" {
		t.Errorf("the UI outline's screens are %+v, want the one screen home at /", outline.Screens)
	}
	brief, err := os.ReadFile(filepath.Join(smokeContentDir, "brief.md"))
	if err != nil || !strings.Contains(string(brief), "`GET /api/version`") {
		t.Errorf("brief.md does not ask for GET /api/version: %q, %v", brief, err)
	}
	example, err := os.ReadFile(filepath.Join(smokeContentDir, "factory.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"planner", "designer", "implementer", "reviewer", "retrospective"} {
		if !strings.Contains(string(example), role+": { agent: scripted, model: none, options: { script: ") {
			t.Errorf("factory.example.yaml gives the %s no script", role)
		}
	}
	if !strings.Contains(string(example), "graphs:\n  dir: /home/OPERATOR/yggdrasil/libraries/voluspa") {
		t.Errorf("factory.example.yaml has no graphs: dir for the graph pack of Voluspa")
	}
	if !strings.Contains(string(example), "realms:\n  dir: /home/OPERATOR/yggdrasil/realms") {
		t.Errorf("factory.example.yaml has no realms: dir under realms/")
	}
	// The run is unattended: the design and the UI gates pass by themselves. The libraries let the same config run
	// the library graph voluspa/software, whose steps and loops are jormungandr's.
	cfg, err := schema.LoadFactory(filepath.Join(smokeContentDir, "factory.example.yaml"), adapters.All)
	if err != nil {
		t.Fatalf("factory.example.yaml: %v", err)
	}
	for _, gate := range []gungnir.Gate{gungnir.GateDesign, gungnir.GateUI} {
		if cfg.Gates[gate] != "auto" {
			t.Errorf("factory.example.yaml: the gate %s is %q, want auto", gate, cfg.Gates[gate])
		}
	}
	for name, want := range map[string]string{
		"voluspa":     "/home/OPERATOR/yggdrasil/libraries/voluspa",
		"jormungandr": "/home/OPERATOR/yggdrasil/engine/jormungandr",
	} {
		if cfg.Libraries[name].Dir != want {
			t.Errorf("factory.example.yaml: the library %s is in %q, want %s", name, cfg.Libraries[name].Dir, want)
		}
	}
}

// The content smoke proves an icon end to end (B-399): its home screen's prototype names one icon of the company's
// set, and the web task draws it with the template's Icon, in the line the prototype puts it in. The kit's default
// design input (midgard-react's testdata/design-input, ygg-smoke-content.sh --design) holds that icon, and the
// prototype passes the check Odin holds it to with that input; that part skips without midgard-react beside odin.
func TestTheContentSmokeDrawsAnIconOfItsDesignInput(t *testing.T) {
	t.Parallel()
	sc := smokeContentScript(t)
	var screen struct {
		Prototype string `json:"prototype"`
	}
	if err := json.Unmarshal([]byte(mustSmokeContentOutput(t, sc, "ui-screen-home")), &screen); err != nil {
		t.Fatal(err)
	}
	var named []string
	for _, m := range regexp.MustCompile(`<svg data-icon="([a-z0-9-]+)"></svg>`).FindAllStringSubmatch(screen.Prototype, -1) {
		named = append(named, m[1])
	}
	if !slices.Equal(named, []string{"check"}) {
		t.Fatalf("the home screen's prototype names the icons %v, want check on the health line", named)
	}
	if !strings.Contains(screen.Prototype, `<p><svg data-icon="check"></svg>API: ok</p>`) {
		t.Errorf("the prototype does not put the check icon before API: ok: %s", screen.Prototype)
	}
	var view string
	for _, st := range sc.Steps["version-t002-implement"] {
		for _, a := range st.Actions {
			if a.Write != nil && a.Write.Path == "src/screens/home/view.tsx" {
				view = a.Write.Content
			}
		}
	}
	for _, want := range []string{`import { Icon } from "@/components/ui/icon";`, `<Icon name="check" /> API: {health(screen)}`} {
		if !strings.Contains(view, want) {
			t.Errorf("the web task's src/screens/home/view.tsx does not hold %s", want)
		}
	}

	realm, ok := umbrellatest.Leaf("midgard-react")
	if !ok {
		t.Skip("midgard-react is not beside odin: run this test in the yggdrasil umbrella")
	}
	dir := filepath.Join(realm, "testdata", "design-input")
	if _, err := os.Stat(dir); err != nil {
		t.Skipf("midgard-react is not beside odin: %v", err)
	}
	in, err := design.Load(dir)
	if err != nil {
		t.Fatalf("the kit's default design input: %v", err)
	}
	if !slices.Contains(in.Icons(), "check") {
		t.Errorf("the kit's default design input has the icons %v, and no check", in.Icons())
	}
	ctx := schema.PrototypeContext{Classes: in.Classes(), Screens: []string{"home"}, GapSteps: in.GapSteps(), PrimaryButton: in.PrimaryButton(), Icons: in.Icons()}
	if r := schema.CheckPrototype(screen.Prototype, ctx); len(r.Problems) != 0 {
		t.Errorf("the home screen's prototype, with the kit's default design input: %v", r.Problems)
	}
}

// The content smoke answers every session the software graph of Voluspa runs for it, and no other, so that a graph
// that gains an agent node, a stage or a reviewer fails here and not in the founder's smoke run; a graph that gains a
// role fails TestTheExampleConfigsGiveEveryRoleTheirGraphNames, which reads the same graph and example. The sessions
// are derived from the graph beside odin: every agent node outside the task loop by its id, a node with when:
// ui-realm only when the script's spec names a leaf of a UI realm; the fanout's node once for each screen of the
// script's outline (<node>-<screen>); and for each task of the script's plan, by its slug as the engine keys it, its
// loop (<task>-<loop>) and each reviewer of the loop (<task>-<loop>-<reviewer>). A role that declares the input
// screens needs a script that reads images. The hand list
// of TestTheContentSmokeFilesLoad, which runs without voluspa, must equal the derived set. The test skips without the
// graph beside odin.
func TestTheContentSmokeAnswersEverySessionOfTheSoftwareGraph(t *testing.T) {
	t.Parallel()
	voluspa, ok := umbrellatest.Leaf("voluspa")
	if !ok {
		t.Skip("the software graph is not beside odin: run this test in the yggdrasil umbrella")
	}
	path := filepath.Join(voluspa, "software", "graph.yaml")
	if _, err := os.Stat(path); err != nil {
		t.Skipf("the software graph is not beside odin: %v", err)
	}
	g, err := schema.LoadGraph(path)
	if err != nil {
		t.Fatal(err)
	}
	sc := smokeContentScript(t)
	sessions := smokeContentGraphSessions(t, g, sc)
	checkSmokeContentAnswers(t, sc, withBoundSessions(sessions))

	// The hand list cannot drift from the graph silently.
	plan, perr := schema.Decode[schema.Plan](schema.ContractPlan, []byte(smokeContentOutput(sc, "plan")))
	outline, oerr := schema.Decode[schema.UIOutline](schema.ContractUIOutline, []byte(smokeContentOutput(sc, "ui-outline")))
	if perr == nil && oerr == nil {
		if hand := smokeContentSessions(plan, outline); !maps.Equal(hand, sessions) {
			t.Errorf("smokeContentSessions lists %v; the software graph runs %v", slices.Sorted(maps.Keys(hand)), slices.Sorted(maps.Keys(sessions)))
		}
	}

	// A reviewer that declares the input screens is refused before the UI design when its adapter reads no images
	// (engine.checkScreenReaders): the scripted adapter reads them when its script says images: true.
	cfg, err := schema.LoadFactory(filepath.Join(smokeContentDir, "factory.example.yaml"), adapters.All)
	if err != nil {
		t.Fatalf("factory.example.yaml: %v", err)
	}
	agent, err := scripted.Load(filepath.Join(smokeContentDir, "script.yaml"))
	if err != nil {
		t.Fatalf("script.yaml does not load: %v", err)
	}
	for _, role := range engine.ScreenRoles(g) {
		if _, ok := cfg.Roles[role]; !ok {
			continue // TestTheExampleConfigsGiveEveryRoleTheirGraphNames names a role the example lacks
		}
		if r, ok := any(agent).(gungnir.ImageReader); !ok || !r.ReadsImages() {
			t.Errorf("the role %s declares the input screens in the software graph, and script.yaml does not say images: true; its sessions would not start", role)
		}
	}
}

// The content smoke answers every session the library graph voluspa/software-scenarios runs for it, and no other
// (CS-T19): the graph resolved from Voluspa and Jormungandr beside odin, as `ygg run --graph` resolves it, runs the
// software graph's sessions, the contract step's and the scenarios step's, which is the hand list of
// TestTheContentSmokeFilesLoad. The test skips without the graph beside odin.
func TestTheContentSmokeAnswersEverySessionOfTheScenariosGraph(t *testing.T) {
	t.Parallel()
	voluspa, vok := umbrellatest.Leaf("voluspa")
	jorm, jok := umbrellatest.Leaf("jormungandr")
	if !vok || !jok {
		t.Skip("voluspa and jormungandr are not beside odin: run this test in the yggdrasil umbrella")
	}
	if _, err := os.Stat(filepath.Join(voluspa, "graphs", "software-scenarios", "graph.yaml")); err != nil {
		t.Skipf("the graph software-scenarios is not beside odin: %v", err)
	}
	res, err := process.Resolve(process.Request{Graph: "voluspa/software-scenarios", Switches: jormungandr.Switches(), Libraries: map[string]process.Library{
		"voluspa":     {Name: "voluspa", FS: os.DirFS(voluspa), Local: true},
		"jormungandr": {Name: "jormungandr", FS: os.DirFS(jorm), Local: true},
	}})
	if err != nil {
		t.Fatalf("Resolve(voluspa/software-scenarios) = %v", err)
	}
	sc := smokeContentScript(t)
	sessions := smokeContentGraphSessions(t, res.Flat, sc)
	checkSmokeContentAnswers(t, sc, sessions)
	plan, perr := schema.Decode[schema.Plan](schema.ContractPlan, []byte(smokeContentOutput(sc, "plan")))
	outline, oerr := schema.Decode[schema.UIOutline](schema.ContractUIOutline, []byte(smokeContentOutput(sc, "ui-outline")))
	if perr == nil && oerr == nil {
		if hand := withBoundSessions(smokeContentSessions(plan, outline)); !maps.Equal(hand, sessions) {
			t.Errorf("the hand list is %v; voluspa/software-scenarios runs %v", slices.Sorted(maps.Keys(hand)), slices.Sorted(maps.Keys(sessions)))
		}
	}
}

// The scenarios step's answer passes Odin's own check of it (CS-T16): every step line matches a pattern of the web
// realm's step patterns (midgard-react's pack.yaml scenarios.steps), which Odin gives the step, and every "I call"
// names an operation of the script's binding contract. The test skips without midgard-react beside odin.
func TestTheContentSmokeScenariosUseTheWebRealmsSteps(t *testing.T) {
	t.Parallel()
	sc := smokeContentScript(t)
	scenarios, err := schema.Decode[schema.Scenarios](schema.ContractScenarios, []byte(mustSmokeContentOutput(t, sc, "write-scenarios")))
	if err != nil {
		t.Fatalf("the scenarios: %v", err)
	}
	c, err := schema.Decode[schema.APIContract](schema.ContractAPI, []byte(mustSmokeContentOutput(t, sc, "contract")))
	if err != nil {
		t.Fatalf("the contract: %v", err)
	}
	ops, err := c.Operations()
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, len(ops))
	for i, o := range ops {
		ids[i] = o.ID
	}
	dir, ok := umbrellatest.Leaf("midgard-react")
	if !ok {
		t.Skip("midgard-react is not beside odin: run this test in the yggdrasil umbrella")
	}
	pack, err := schema.LoadPack(dir)
	if err != nil {
		t.Fatal(err)
	}
	if pack.Scenarios == nil {
		t.Skip("midgard-react beside odin runs no scenarios (no scenarios block in its pack.yaml)")
	}
	text, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(pack.Scenarios.Steps)))
	if err != nil {
		t.Fatal(err)
	}
	steps, err := schema.ParseStepPatterns(string(text))
	if err != nil {
		t.Fatal(err)
	}
	if err := scenarios.CheckAnswer(steps, ids); err != nil {
		t.Errorf("the scenarios, with midgard-react's step patterns and the script's contract: %v", err)
	}
}

// The content smoke of a graph with the contract step (CS-T07): Odin writes the binding contract into the API leaf
// before any task, so the API implementer's first attempt, which appends /api/version to openapi.yaml as it does in
// software, changes the contract, and a check refuses it (helheim-go's go-static.sh, with YGG_CONTRACT_SHA256). Its
// second attempt puts the contract back, byte for byte. In software, whose leaf starts from the template, the same
// first attempt passes. The web implementer copies /api/version into its copy only when the copy lacks it, so in the
// bound run it leaves the contract's copy as Odin wrote it. The template parts skip without the realms beside odin.
func TestTheContentSmokeAPIImplementerEditsTheBindingContractOnce(t *testing.T) {
	t.Parallel()
	sc := smokeContentScript(t)
	c, err := schema.Decode[schema.APIContract](schema.ContractAPI, []byte(mustSmokeContentOutput(t, sc, "contract")))
	if err != nil {
		t.Fatalf("the contract: %v", err)
	}
	api, web := sc.Steps["version-t001-implement"], sc.Steps["version-t002-implement"]
	if len(api) != 2 {
		t.Fatalf("the API task has %d attempts in script.yaml, want 2: the first edits the contract, the second puts it back", len(api))
	}
	// apply runs every action of a step's attempt that touches file in a folder that holds file as before, and
	// returns file after them: a write of it, or a run whose command names it.
	apply := func(st scripted.Step, file, before string) string {
		t.Helper()
		dir := t.TempDir()
		path := filepath.Join(dir, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(before), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, a := range st.Actions {
			switch {
			case a.Write != nil && a.Write.Path == file:
				if err := os.WriteFile(path, []byte(a.Write.Content), 0o644); err != nil {
					t.Fatal(err)
				}
			case a.Run != nil && slices.ContainsFunc(a.Run.Argv, func(s string) bool { return strings.Contains(s, file) }):
				cmd := exec.Command(a.Run.Argv[0], a.Run.Argv[1:]...)
				cmd.Dir = dir
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%v: %v\n%s", a.Run.Argv, err, out)
				}
			}
		}
		after, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(after)
	}
	if got := apply(api[0], "openapi.yaml", c.OpenAPI); got == c.OpenAPI {
		t.Errorf("the API task's first attempt leaves the binding contract as it is; it must change it, so a check refuses it")
	}
	if got := apply(api[1], "openapi.yaml", c.OpenAPI+"  /api/other: {}\n"); got != c.OpenAPI {
		t.Errorf("the API task's second attempt does not put the binding contract back:\n%s", got)
	}
	if got := apply(web[0], "contracts/api.openapi.yaml", c.OpenAPI); got != c.OpenAPI {
		t.Errorf("the web task changes a copy that holds the binding contract:\n%s", got)
	}
	for _, tc := range []struct{ realm, template, file string }{
		{"helheim-go", "templates/api/openapi.yaml", "openapi.yaml"},
		{"midgard-react", "templates/web/contracts/api.openapi.yaml", "contracts/api.openapi.yaml"},
	} {
		dir, ok := umbrellatest.Leaf(tc.realm)
		if !ok {
			t.Logf("%s is not beside odin: its template is not compared", tc.realm)
			continue
		}
		template, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(tc.template)))
		if err != nil {
			t.Fatalf("%s: %v", tc.realm, err)
		}
		st := web[0]
		if tc.realm == "helheim-go" {
			st = api[0]
		}
		// In software, the leaf starts from its template, and the task makes it the contract the bound run binds.
		if got := apply(st, tc.file, string(template)); got != c.OpenAPI {
			t.Errorf("%s's template %s, after its task's first attempt, is not the script's binding contract:\n%s", tc.realm, tc.template, got)
		}
	}
}

// smokeContentBoundSessions are the sessions a graph with the contract step and the scenarios step
// (voluspa/software-scenarios) runs beyond software's: the contract step's, and the scenarios step's, the node
// write-scenarios. Its plan step, plan-bound, is the node plan, whose answer serves every graph; its loop,
// implement-scenarios, is the node implement, so its sessions are software's.
var smokeContentBoundSessions = map[string]schema.Contract{"contract": schema.ContractAPI, "write-scenarios": schema.ContractScenarios}

// withBoundSessions is sessions with smokeContentBoundSessions.
func withBoundSessions(sessions map[string]schema.Contract) map[string]schema.Contract {
	all := maps.Clone(sessions)
	maps.Copy(all, smokeContentBoundSessions)
	return all
}

// smokeContentGraphSessions derives from g the sessions it runs for the script sc, by key, each with the contract its
// node declares. A node of a kind it does not know, and a fanout it cannot list the items of, fail the test, so a
// graph that grows a new way to start a session is taught here.
func smokeContentGraphSessions(t *testing.T, g *schema.Graph, sc scripted.Script) map[string]schema.Contract {
	t.Helper()
	outputs := map[string]schema.Contract{}
	for _, n := range g.Nodes {
		outputs[n.ID] = schema.Contract(n.Output)
	}
	sessions := map[string]schema.Contract{}
	ran := map[string]bool{} // the agent nodes that run, which a fanout runs over
	addLoop := func(key string, n schema.Node) {
		sessions[key] = schema.Contract(n.Output)
		for _, rv := range n.Reviewers {
			sessions[key+"-"+rv.ID] = schema.Contract(rv.Output)
		}
	}
	for _, n := range g.Nodes {
		switch n.Kind {
		case schema.KindAgent:
			if n.When == schema.WhenUIRealm && !smokeContentNamesUIRealm(t, sc, n, outputs) {
				continue
			}
			ran[n.ID] = true
			sessions[n.ID] = schema.Contract(n.Output)
		case schema.KindLoop:
			addLoop(n.ID, n)
		case schema.KindFanout:
			// A fanout runs for the condition of the node it fans out over (engine.skipped).
			if !ran[n.Over] {
				continue
			}
			body := n.Body[0]
			if review, ok := n.ReviewNode(); ok {
				t.Errorf("the fanout %s has the review node %s: this test does not know its sessions", n.ID, review.ID)
			}
			if outputs[n.Over] != schema.ContractUIOutline {
				t.Errorf("the fanout %s runs over %s, whose output %s this test cannot list the items of", n.ID, n.Over, outputs[n.Over])
				continue
			}
			if len(sc.Steps[n.Over]) == 0 {
				t.Errorf("script.yaml has no answer for %s, so the sessions of %s (%s-<screen>) are not known", n.Over, body.ID, body.ID)
				continue
			}
			outline, err := schema.Decode[schema.UIOutline](schema.ContractUIOutline, []byte(smokeContentOutput(sc, n.Over)))
			if err != nil {
				t.Errorf("the answer of %s, whose screens %s designs: %v", n.Over, body.ID, err)
				continue
			}
			for _, s := range outline.Screens {
				sessions[body.ID+"-"+s.ID] = schema.Contract(body.Output)
			}
		case schema.KindForeach:
			// A task's nodes are keyed by its slug, as the engine expands them (plan.Expand).
			for _, task := range schema.FeaturesFromPlan(smokeContentPlan(t, g, sc, n)) {
				prefix := task.Slug() + "-"
				for _, m := range n.Body {
					switch m.Kind {
					case schema.KindLoop:
						addLoop(prefix+m.ID, m)
					case schema.KindAgent:
						sessions[prefix+m.ID] = schema.Contract(m.Output)
					case schema.KindGate, schema.KindMerge, schema.KindPointer, schema.KindExec:
					default:
						t.Errorf("the node %s of %s is of kind %s, which this test does not know", m.ID, n.ID, m.Kind)
					}
				}
			}
		case schema.KindGate, schema.KindPublish, schema.KindTasks, schema.KindInit, schema.KindExec:
		case schema.KindGrade:
			// It runs no session; with no grader in factory.yaml it is skipped.
		default:
			t.Errorf("the node %s is of kind %s, which this test does not know", n.ID, n.Kind)
		}
	}
	return sessions
}

// smokeContentNamesUIRealm reports whether the spec among the inputs of node n, as the script answers it, names a
// leaf whose realm says it has a user interface (engine.meetsCondition). The realms are read beside odin.
func smokeContentNamesUIRealm(t *testing.T, sc scripted.Script, n schema.Node, outputs map[string]schema.Contract) bool {
	t.Helper()
	i := slices.IndexFunc(n.Input, func(in string) bool { return outputs[in] == schema.ContractSpec })
	if i < 0 {
		t.Errorf("the node %s runs for a UI realm only, and none of its inputs is the spec", n.ID)
		return false
	}
	spec, err := schema.Decode[schema.Spec](schema.ContractSpec, []byte(smokeContentOutput(sc, n.Input[i])))
	if err != nil {
		t.Errorf("the answer of %s, which says whether %s runs: %v", n.Input[i], n.ID, err)
		return false
	}
	for _, p := range spec.Leaves.Paths() {
		realm := spec.Leaves.Leaves[p].Realm
		dir, ok := umbrellatest.Leaf(realm)
		if !ok {
			t.Skipf("the realm %s of the spec's leaf %s is not beside odin, so whether %s runs is not known", realm, p, n.ID)
		}
		pack, err := schema.LoadPack(dir)
		if err != nil {
			t.Skipf("the realm %s of the spec's leaf %s is not beside odin, so whether %s runs is not known: %v", realm, p, n.ID, err)
		}
		if pack.Leaf != nil && pack.Leaf.UI {
			return true
		}
	}
	return false
}

// smokeContentPlan is the script's answer for the plan that foreach node n runs over: the output of the tasks node's
// plan.
func smokeContentPlan(t *testing.T, g *schema.Graph, sc scripted.Script, n schema.Node) schema.Plan {
	t.Helper()
	i := slices.IndexFunc(g.Nodes, func(m schema.Node) bool { return m.Kind == schema.KindTasks })
	if n.Over != "tasks" || i < 0 {
		t.Fatalf("the foreach %s runs over %q, and the graph's tasks node is at %d: this test does not know its tasks", n.ID, n.Over, i)
	}
	from := g.Nodes[i].From
	plan, err := schema.Decode[schema.Plan](schema.ContractPlan, []byte(smokeContentOutput(sc, from)))
	if err != nil {
		t.Fatalf("the answer of %s, whose tasks %s runs: %v", from, n.ID, err)
	}
	return plan
}

// checkSmokeContentAnswers holds the script to sessions: every session has an answer, and every answer of the script
// is a session's, each attempt's output a document of the session's contract (change typed-boundaries): the whole
// final answer, which Odin validates as the real run would.
func checkSmokeContentAnswers(t *testing.T, sc scripted.Script, sessions map[string]schema.Contract) {
	t.Helper()
	for _, key := range slices.Sorted(maps.Keys(sessions)) {
		if len(sc.Steps[key]) == 0 {
			t.Errorf("script.yaml has no answer for the session %s", key)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(sc.Steps)) {
		c, ok := sessions[key]
		if !ok {
			t.Errorf("script.yaml answers for %s, which is no session of the graph for this script", key)
			continue
		}
		for i, st := range sc.Steps[key] {
			if st.Result == nil || st.Result.Output == "" || st.Result.Report != nil {
				t.Errorf("%s, attempt %d: no output; a session answers with its %s document", key, i+1, c)
				continue
			}
			if _, err := schema.Decode[json.RawMessage](c, []byte(st.Result.Output)); err != nil {
				t.Errorf("%s, attempt %d: %v", key, i+1, err)
			}
		}
	}
}

// smokeContentSessions are the sessions the software graph of Voluspa runs for plan and outline, by key, each with
// the contract its node declares: the stages, the UI outline and recipes, and the retrospective by node id; each
// screen of the outline by ui-screen-<screen>; and for each task its implementer (<task>-implement) and the loop's
// three reviewers (<task>-implement-<reviewer>). The grade before the retro runs no session, and with no grader in
// factory.yaml it is skipped. It mirrors voluspa's software/graph.yaml by hand, so that TestTheContentSmokeFilesLoad
// needs nothing beside odin; TestTheContentSmokeAnswersEverySessionOfTheSoftwareGraph derives the same set from the
// graph and fails when they differ.
func smokeContentSessions(plan schema.Plan, outline schema.UIOutline) map[string]schema.Contract {
	sessions := map[string]schema.Contract{"design": schema.ContractDesign, "spec": schema.ContractSpec, "conformance": schema.ContractConformance,
		"ui-outline": schema.ContractUIOutline, "ui-recipes": schema.ContractUIRecipes, "plan": schema.ContractPlan,
		"reuse-review": schema.ContractReuseReview, "retro": schema.ContractRetro}
	for _, s := range outline.Screens {
		sessions["ui-screen-"+s.ID] = schema.ContractUIScreen
	}
	for _, task := range schema.FeaturesFromPlan(plan) {
		key := task.Slug() + "-implement"
		sessions[key] = schema.ContractImplement
		for _, rv := range []string{"spec-compliance", "simplicity", "quality"} {
			sessions[key+"-"+rv] = schema.ContractReview
		}
	}
	return sessions
}

// smokeContentScript is the kit's script.yaml, as data.
func smokeContentScript(t *testing.T) scripted.Script {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(smokeContentDir, "script.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var sc scripted.Script
	if err := yaml.Unmarshal(raw, &sc); err != nil {
		t.Fatal(err)
	}
	return sc
}

// smokeContentOutput is the output of the first attempt of the session key, or "" without one.
func smokeContentOutput(sc scripted.Script, key string) string {
	if len(sc.Steps[key]) == 0 || sc.Steps[key][0].Result == nil {
		return ""
	}
	return sc.Steps[key][0].Result.Output
}

// mustSmokeContentOutput is smokeContentOutput, and the test stops without an answer.
func mustSmokeContentOutput(t *testing.T, sc scripted.Script, key string) string {
	t.Helper()
	out := smokeContentOutput(sc, key)
	if out == "" {
		t.Fatalf("script.yaml has no answer for %s", key)
	}
	return out
}

// smokeContentNoAPIPrefix is the kit's variant script for a second run of voluspa/software-scenarios (CS-T19,
// ygg-smoke-content.sh --variant no-api-prefix): a copy of script.yaml whose web task first calls the API without the
// /api prefix, as proof run 1's web app did, and then does what script.yaml's web task does.
var smokeContentNoAPIPrefix = filepath.Join(smokeContentDir, "script-no-api-prefix.yaml")

// The variant no-api-prefix differs from script.yaml only in the web task's implementer: its first attempt reads the
// version from /version, past the typed client, and adds no end-to-end test of the version line, so every leaf check
// passes and only the browser scenario S02, which runs from the web task's loop on, can see that the home page shows
// no version; its second attempt is script.yaml's web attempt, which fixes it. Every other session answers as in
// script.yaml.
func TestTheContentSmokeNoAPIPrefixVariantDiffersOnlyInTheWebTask(t *testing.T) {
	t.Parallel()
	if _, err := scripted.Load(smokeContentNoAPIPrefix); err != nil {
		t.Fatalf("script-no-api-prefix.yaml does not load: %v", err)
	}
	base := smokeContentScript(t)
	raw, err := os.ReadFile(smokeContentNoAPIPrefix)
	if err != nil {
		t.Fatal(err)
	}
	var variant scripted.Script
	if err := yaml.Unmarshal(raw, &variant); err != nil {
		t.Fatal(err)
	}
	const web = "version-t002-implement"
	if variant.Images != base.Images || variant.Submits != base.Submits {
		t.Errorf("the variant says images %v, submits %v; script.yaml says %v, %v", variant.Images, variant.Submits, base.Images, base.Submits)
	}
	for _, key := range slices.Sorted(maps.Keys(base.Steps)) {
		if key != web && !reflect.DeepEqual(base.Steps[key], variant.Steps[key]) {
			t.Errorf("the variant answers %s otherwise than script.yaml", key)
		}
	}
	for key := range variant.Steps {
		if _, ok := base.Steps[key]; !ok {
			t.Errorf("the variant answers %s, which script.yaml does not", key)
		}
	}
	steps := variant.Steps[web]
	if len(steps) != 2 || len(base.Steps[web]) != 1 {
		t.Fatalf("the web task has %d attempts in the variant and %d in script.yaml, want 2 and 1", len(steps), len(base.Steps[web]))
	}
	if !reflect.DeepEqual(steps[1], base.Steps[web][0]) {
		t.Errorf("the variant's second web attempt is not script.yaml's web attempt")
	}
	var hook string
	for _, a := range steps[0].Actions {
		if a.Write != nil && a.Write.Path == "src/screens/home/hook.ts" {
			hook = a.Write.Content
		}
	}
	if touched := e2eTouches(steps[0].Actions); len(touched) > 0 {
		t.Errorf("the variant's first web attempt touches the end-to-end tests (%v): their version line would fail before the scenarios", touched)
	}
	if !strings.Contains(hook, `"/version"`) || strings.Contains(hook, "/api/version") {
		t.Errorf("the variant's first web attempt does not read the version from /version alone:\n%s", hook)
	}
}

// e2eTouches names the actions that touch the leaf's end-to-end tests under e2e/: a write or a removal there, or a
// command that names the folder.
func e2eTouches(actions []scripted.Action) []string {
	var touched []string
	for _, a := range actions {
		switch {
		case a.Write != nil && strings.HasPrefix(a.Write.Path, "e2e/"):
			touched = append(touched, "write "+a.Write.Path)
		case strings.HasPrefix(a.Remove, "e2e/"):
			touched = append(touched, "remove "+a.Remove)
		case a.Run != nil && slices.ContainsFunc(a.Run.Argv, func(s string) bool { return strings.Contains(s, "e2e/") }):
			touched = append(touched, "run "+strings.Join(a.Run.Argv, " "))
		}
	}
	return touched
}

// The drift test's guard sees every way an attempt can touch e2e/: a write, a removal, and a command.
func TestE2ETouchesSeesEveryAction(t *testing.T) {
	t.Parallel()
	actions := []scripted.Action{
		{Write: &scripted.Write{Path: "src/screens/home/hook.ts"}},
		{Write: &scripted.Write{Path: "e2e/version.spec.ts"}},
		{Remove: "e2e/smoke.spec.ts"},
		{Remove: "src/old.ts"},
		{Run: &scripted.Run{Argv: []string{"npx", "playwright", "test", "e2e/smoke.spec.ts"}}},
		{Run: &scripted.Run{Argv: []string{"npm", "test"}}},
	}
	want := []string{"write e2e/version.spec.ts", "remove e2e/smoke.spec.ts", "run npx playwright test e2e/smoke.spec.ts"}
	if got := e2eTouches(actions); !reflect.DeepEqual(got, want) {
		t.Errorf("e2eTouches = %q, want %q", got, want)
	}
}
