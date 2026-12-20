package cli

import (
	"os"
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
	"github.com/ouroboric-dev/odin/internal/umbrellatest"
	"go.yaml.in/yaml/v3"
)

// smokeContentGoDir is the Go-only content smoke's kit (B-478, GA-T07): the brief of a product that has an API and no
// web app, its scripted answers and its example factory.yaml. ygg-smoke-content.sh --kit smoke-content-go runs it.
var smokeContentGoDir = filepath.Join("..", "..", "testdata", "smoke-content-go")

// smokeContentGoScript is the Go-only kit's script.yaml, as data.
func smokeContentGoScript(t *testing.T) scripted.Script {
	t.Helper()
	return smokeContentScriptAt(t, filepath.Join(smokeContentGoDir, "script.yaml"))
}

// smokeContentScriptAt is the script at path, as data.
func smokeContentScriptAt(t *testing.T, path string) scripted.Script {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var sc scripted.Script
	if err := yaml.Unmarshal(raw, &sc); err != nil {
		t.Fatal(err)
	}
	return sc
}

// The Go-only kit loads, and every scripted answer is a valid document of its session's contract. The spec names the
// API leaf alone, of helheim-go, with the runtime realm the real pack needs; the plan has the one task of that leaf,
// and no screen; the brief asks for the API's version and says there is no web app. It needs nothing beside odin.
func TestTheGoOnlyContentSmokeFilesLoad(t *testing.T) {
	t.Parallel()
	if _, err := scripted.Load(filepath.Join(smokeContentGoDir, "script.yaml")); err != nil {
		t.Fatalf("script.yaml does not load: %v", err)
	}
	sc := smokeContentGoScript(t)
	plan, err := schema.Decode[schema.Plan](schema.ContractPlan, []byte(mustSmokeContentOutput(t, sc, "plan")))
	if err != nil {
		t.Fatalf("the plan: %v", err)
	}
	// No UI outline: the spec names no UI realm, so the UI stages are skipped and the script answers none of them.
	sessions := map[string]schema.Contract{"design": schema.ContractDesign, "spec": schema.ContractSpec, "conformance": schema.ContractConformance,
		"plan": schema.ContractPlan, "reuse-review": schema.ContractReuseReview, "retro": schema.ContractRetro}
	for _, task := range schema.FeaturesFromPlan(plan) {
		key := task.Slug() + "-implement"
		sessions[key] = schema.ContractImplement
		for _, rv := range []string{"spec-compliance", "simplicity", "quality"} {
			sessions[key+"-"+rv] = schema.ContractReview
		}
	}
	checkSmokeContentAnswers(t, sc, sessions)

	spec, err := schema.Decode[schema.Spec](schema.ContractSpec, []byte(mustSmokeContentOutput(t, sc, "spec")))
	if err != nil {
		t.Fatalf("the spec: %v", err)
	}
	if r := spec.Leaves.Runtime; r == nil || r.Realm != "niflheim-local" {
		t.Errorf("the spec's leaves pin the runtime %+v, want niflheim-local", r)
	}
	if got := spec.Leaves.Paths(); !slices.Equal(got, []string{"repos/api"}) {
		t.Errorf("the spec names the leaves %v, want repos/api alone: this kit has no web app", got)
	}
	if l := spec.Leaves.Leaves["repos/api"]; l.Realm != "helheim-go" {
		t.Errorf("the spec's leaf repos/api is %+v, want helheim-go", l)
	}
	if err := schema.CheckReady(schema.FeaturesFromPlan(plan), []string{"repos/api"}); err != nil {
		t.Errorf("the plan is not ready: %v", err)
	}
	if len(plan.Tasks) != 1 {
		t.Fatalf("the plan has %d tasks, want the one task of the API", len(plan.Tasks))
	}
	for _, task := range plan.Tasks {
		if task.Layer != "repos/api" || len(task.Screens) != 0 || task.Text == "" || task.Contract == "" {
			t.Errorf("task %s: layer %q, screens %+v, text %q: want the API's task, with no screen", task.ID, task.Layer, task.Screens, task.Text)
		}
		var c struct {
			Paths map[string]any `yaml:"paths"`
		}
		if err := yaml.Unmarshal([]byte(task.Contract), &c); err != nil || len(c.Paths) == 0 {
			t.Errorf("task %s: the contract has no paths: %v", task.ID, err)
		}
		for path := range c.Paths {
			if !strings.HasPrefix(path, "/api/") {
				t.Errorf("task %s: the contract's path %s does not start with /api/", task.ID, path)
			}
		}
	}
	brief, err := os.ReadFile(filepath.Join(smokeContentGoDir, "brief.md"))
	if err != nil || !strings.Contains(string(brief), "`GET /api/version`") || !strings.Contains(string(brief), "no web app") {
		t.Errorf("brief.md does not ask for GET /api/version with no web app: %q, %v", brief, err)
	}

	example, err := os.ReadFile(filepath.Join(smokeContentGoDir, "factory.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"planner", "designer", "implementer", "reviewer", "retrospective"} {
		want := role + ": { agent: scripted, model: none, options: { script: /home/OPERATOR/yggdrasil/engine/odin/testdata/smoke-content-go/script.yaml"
		if !strings.Contains(string(example), want) {
			t.Errorf("factory.example.yaml does not give the %s the Go-only script", role)
		}
	}
	cfg, err := schema.LoadFactory(filepath.Join(smokeContentGoDir, "factory.example.yaml"), adapters.All)
	if err != nil {
		t.Fatalf("factory.example.yaml: %v", err)
	}
	for _, gate := range []gungnir.Gate{gungnir.GateDesign, gungnir.GateUI} {
		if cfg.Gates[gate] != "auto" {
			t.Errorf("factory.example.yaml: the gate %s is %q, want auto", gate, cfg.Gates[gate])
		}
	}
}

// The Go-only kit answers every session voluspa/software runs for it, and no other: the graph resolved from Voluspa
// and Jormungandr beside odin, as `ygg run --graph` resolves it. With the spec naming no UI realm the UI stages are
// not among them. The test skips without the graph beside odin.
func TestTheGoOnlyContentSmokeAnswersEverySessionOfTheSoftwareGraph(t *testing.T) {
	t.Parallel()
	voluspa, vok := umbrellatest.Leaf("voluspa")
	jorm, jok := umbrellatest.Leaf("jormungandr")
	if !vok || !jok {
		t.Skip("voluspa and jormungandr are not beside odin: run this test in the yggdrasil umbrella")
	}
	if _, err := os.Stat(filepath.Join(voluspa, "graphs", "software", "graph.yaml")); err != nil {
		t.Skipf("the graph software is not beside odin: %v", err)
	}
	res, err := process.Resolve(process.Request{Graph: "voluspa/software", Switches: jormungandr.Switches(), Libraries: map[string]process.Library{
		"voluspa":     {Name: "voluspa", FS: os.DirFS(voluspa), Local: true},
		"jormungandr": {Name: "jormungandr", FS: os.DirFS(jorm), Local: true},
	}})
	if err != nil {
		t.Fatalf("Resolve(voluspa/software) = %v", err)
	}
	sc := smokeContentGoScript(t)
	sessions := smokeContentGraphSessions(t, res.Flat, sc)
	for key := range sessions {
		if strings.HasPrefix(key, "ui-") {
			t.Errorf("the graph runs the UI session %s for a spec with no web app", key)
		}
	}
	checkSmokeContentAnswers(t, sc, sessions)
}

// A spec in a kit's script pins each realm at the version its pack has (the run refuses another), so a realm that
// moves on moves the kits with it: this holds the three scripts to the packs beside odin. It skips without them.
func TestTheContentSmokeKitsPinTheRealmsAtTheirPackVersions(t *testing.T) {
	t.Parallel()
	for _, path := range []string{
		filepath.Join(smokeContentDir, "script.yaml"),
		filepath.Join(smokeContentDir, "script-no-api-prefix.yaml"),
		filepath.Join(smokeContentGoDir, "script.yaml"),
	} {
		sc := smokeContentScriptAt(t, path)
		spec, err := schema.Decode[schema.Spec](schema.ContractSpec, []byte(mustSmokeContentOutput(t, sc, "spec")))
		if err != nil {
			t.Fatalf("%s: the spec: %v", path, err)
		}
		pins := map[string]string{}
		if r := spec.Leaves.Runtime; r != nil {
			pins[r.Realm] = r.RealmVersion
		}
		for _, p := range spec.Leaves.Paths() {
			pins[spec.Leaves.Leaves[p].Realm] = spec.Leaves.Leaves[p].RealmVersion
		}
		for realm, version := range pins {
			dir, ok := umbrellatest.Leaf(realm)
			if !ok {
				t.Logf("%s: %s is not beside odin: its pin is not compared", path, realm)
				continue
			}
			pack, err := schema.LoadPack(dir)
			if err != nil {
				t.Logf("%s: %s is not beside odin: %v", path, realm, err)
				continue
			}
			if pack.Version != version {
				t.Errorf("%s pins %s at %s, and its pack is at %s", path, realm, version, pack.Version)
			}
		}
	}
}
