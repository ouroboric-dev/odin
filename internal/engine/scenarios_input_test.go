package engine

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
)

// The scenarios' input, the move and the gate (change binding-contract-and-scenarios, CS-T16): Odin finds the scenarios
// by the node that writes ygg.scenarios/v1, gives that step the web realm's step patterns, checks its answer against
// them and the binding contract, publishes it to docs/scenarios/ and stops at the scenarios gate, gives each
// implementer the feature files its task names, and runs the due scenarios at the move.

// scenarioSteps is the web realm's step patterns file in these tests, as the realm holds it: a comment, then the
// patterns.
const scenarioSteps = "# The generic steps of Example Studio's tests.\nI call {string}\nthe answer is {int}\nthe page says {string}\n"

// scenarioContract is Example Studio's binding contract in these tests: the health route and GET /api/version.
const scenarioContract = `openapi: 3.1.0
info: { title: Example Studio, version: 1.0.0 }
paths:
  /api/healthz:
    get:
      operationId: healthCheck
      responses: { "200": { description: up } }
  /api/version:
    get:
      operationId: getVersion
      responses: { "200": { description: the version } }
`

// scenarioFront are the nodes before the plan of a graph with scenarios: the contract step and its publication, then
// the scenarios step, whose id is not the built-in source scenarios, and its publication.
const scenarioFront = `  - { id: write-scenarios, kind: agent, role: planner, prompt: p.md, scratch: true, input: [rejection], output: ygg.scenarios/v1 }
`

// feature is one feature file of a scenarios answer.
func feature(name, text string) schema.FeatureFile { return schema.FeatureFile{Name: name, Text: text} }

// versionFeature holds S01, an @api scenario that calls getVersion, and S02, a @browser one.
var versionFeature = feature("version.feature", `Feature: The version
  @api @S01
  Scenario: The API says its version
    When I call "getVersion"
    Then the answer is 200

  @browser @S02
  Scenario: The home page shows the studio's name
    Then the page says "Example Studio"
`)

// galleryFeature holds S03, an @api scenario.
var galleryFeature = feature("gallery.feature", `Feature: The gallery
  @api @S03
  Scenario: The API is up
    When I call "healthCheck"
    Then the answer is 200
`)

// scenariosAnswer is the scenarios step's answer: files as a ygg.scenarios/v1 document, as a script's single-quoted
// output.
func scenariosAnswer(files ...schema.FeatureFile) string {
	raw, err := json.Marshal(schema.Scenarios{Files: files})
	if err != nil {
		panic(err)
	}
	return "'" + strings.ReplaceAll(string(raw), "'", "''") + "'"
}

// frontSteps are the scripted answers of scenarioFront: the contract, and the scenarios of files.
func frontSteps(files ...schema.FeatureFile) string {
	return "  write-scenarios:\n    - result: { status: ok, summary: wrote the scenarios, output: " + scenariosAnswer(files...) + " }\n"
}

// scenarioPlan is a plan of tasks in which the first task of the API leaf builds getVersion, the contract's one
// operation that is not the health route, so readiness takes it.
func scenarioPlan(tasks ...schema.PlanTask) string {
	for i := range tasks {
		if tasks[i].Layer == "repos/api" {
			tasks[i].Operations = []string{"getVersion"}
			break
		}
	}
	return planOf(tasks...)
}

// noScenariosRealm are the gallery's realms with a sandbox, the web realm's scenarios block taken out.
func noScenariosRealm() []realmFiles {
	realms := scenarioRealms("[\"true\"]")
	web := &realms[0]
	web.pack = web.pack[:strings.Index(web.pack, "scenarios:\n")]
	return realms
}

// twoScenariosRealms are the gallery's realms with a sandbox, the API realm running scenarios too.
func twoScenariosRealms() []realmFiles {
	realms := scenarioRealms("[\"true\"]")
	api := &realms[1]
	api.pack += "  acceptance: { stack: " + acceptanceStack + " }\nscenarios:\n  check: [\"true\"]\n  steps: devcontainer/checks/scenarios/steps.txt\n"
	api.files["devcontainer/checks/scenarios/steps.txt"] = scenarioSteps
	return realms
}

// refusedAtLoad starts a run of nodes on realms, with the gallery's leaves or on an empty project, and returns the
// error Start refused with; a run that starts fails the test.
func refusedAtLoad(t *testing.T, nodes string, realms []realmFiles, empty bool) error {
	t.Helper()
	leaves := map[string]string{"repos/api": "helheim-go", "repos/web": "midgard-react"}
	if empty {
		leaves = nil
	}
	_, err := tryRealms(t, realmsSetup{mode: "unattended", nodes: nodes, script: "steps: {}\n", realms: realms, leaves: leaves, sandbox: &sandboxfake.Sandbox{}})
	if err == nil {
		t.Fatal("the run started; want it refused when the graph loads")
	}
	return err
}

// The named test (CS-T16): Odin finds the scenarios by the node that writes ygg.scenarios/v1, so a graph with two such
// nodes, and a graph that runs or reads scenarios with none, are refused when the graph loads, before anything runs.
func TestAGraphWhoseScenariosCannotBeFoundIsRefusedAtLoad(t *testing.T) {
	t.Parallel()
	loop := func(head string) string {
		return `  - { id: plan, kind: agent, role: planner, prompt: p.md, scratch: true, input: [rejection, refusal], output: ygg.plan/v1 }
  - { id: ready, kind: tasks, from: plan }
  - id: tasks
    kind: foreach
    over: tasks
    nodes:
      - { id: implement, kind: loop, realm: leaf, role: implementer, ` + head + `, rejection, refusal], output: ygg.implement/v1 }
`
	}
	second := "  - { id: more-scenarios, kind: agent, role: planner, prompt: p.md, scratch: true, input: [rejection], output: ygg.scenarios/v1 }\n"
	cases := []struct {
		name, nodes, says string
	}{
		{"two nodes write the scenarios", scenarioFront + second + loop("scenarios: true, input: [task, scenarios"),
			"the graph has 2 nodes that write the scenarios (ygg.scenarios/v1): write-scenarios, more-scenarios; a run has one set of scenarios"},
		{"a loop runs the scenarios and no node writes them", loop("scenarios: true, input: [task, scenarios"),
			"node implement runs the scenarios (scenarios: true), and no node of the graph writes them (ygg.scenarios/v1)"},
		{"a loop reads the scenarios and no node writes them", loop("input: [task, scenarios"),
			"node implement reads the input scenarios, and no node of the graph writes them (ygg.scenarios/v1)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if err := refusedAtLoad(t, c.nodes, scenarioRealms("[\"true\"]"), false); !strings.Contains(err.Error(), c.says) {
				t.Errorf("Start() = %v; want it to say %q", err, c.says)
			}
		})
	}
}

// The named test (CS-T16): a graph whose loop runs the scenarios is refused when the build realms the run can make its
// leaves from hold no scenarios block, or more than one, on a project with leaves and on an empty project, whose leaves
// a kickstart run's init makes later. With one, the run starts, on an empty project too.
func TestAGraphThatRunsScenariosNeedsOneRealmThatRunsThem(t *testing.T) {
	t.Parallel()
	nodes := scenarioFront + scenarioNodes
	for _, empty := range []bool{false, true} {
		where := "a project with leaves"
		if empty {
			where = "an empty project"
		}
		t.Run("none, on "+where, func(t *testing.T) {
			t.Parallel()
			err := refusedAtLoad(t, nodes, noScenariosRealm(), empty)
			if want := "node implement runs the scenarios (scenarios: true), and no realm the run can build a leaf from runs them (scenarios in its pack.yaml): helheim-go, midgard-react"; !strings.Contains(err.Error(), want) {
				t.Errorf("Start() = %v; want it to say %q", err, want)
			}
		})
		t.Run("two, on "+where, func(t *testing.T) {
			t.Parallel()
			err := refusedAtLoad(t, nodes, twoScenariosRealms(), empty)
			if want := "the realms helheim-go, midgard-react each run scenarios, and a run's scenarios run in one"; !strings.Contains(err.Error(), want) {
				t.Errorf("Start() = %v; want it to say %q", err, want)
			}
		})
		t.Run("one, on "+where, func(t *testing.T) {
			t.Parallel()
			leaves := map[string]string{"repos/api": "helheim-go", "repos/web": "midgard-react"}
			if empty {
				leaves = nil
			}
			if _, err := tryRealms(t, realmsSetup{mode: "unattended", nodes: nodes, script: "steps: {}\n", realms: scenarioRealms("[\"true\"]"), leaves: leaves,
				sandbox: &sandboxfake.Sandbox{}}); err != nil {
				t.Errorf("Start() = %v; want the run to start", err)
			}
		})
	}
	t.Run("a graph with no loop that runs scenarios is not held to it", func(t *testing.T) {
		t.Parallel()
		if _, err := tryRealms(t, realmsSetup{mode: "unattended", nodes: taskShape, script: "steps: {}\n", realms: noScenariosRealm(),
			leaves: map[string]string{"repos/api": "helheim-go", "repos/web": "midgard-react"}, sandbox: &sandboxfake.Sandbox{}}); err != nil {
			t.Errorf("Start() = %v; want the run to start", err)
		}
	})
}
