package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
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
const scenarioFront = `  - { id: contract, kind: agent, role: planner, prompt: p.md, scratch: true, input: [rejection], output: ygg.contract/v1 }
  - { id: contract-docs, kind: publish, from: contract, to: docs }
  - { id: write-scenarios, kind: agent, role: planner, prompt: p.md, scratch: true, input: [contract, scenario_steps, rejection], output: ygg.scenarios/v1 }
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
	return contractStep() + "  write-scenarios:\n    - result: { status: ok, summary: wrote the scenarios, output: " + scenariosAnswer(files...) + " }\n"
}

// contractStep is the contract step's scripted answer, scenarioContract.
func contractStep() string {
	return "  contract:\n    - result: { status: ok, summary: wrote the contract, output: " + contractAnswer(scenarioContract) + " }\n"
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
	second := "  - { id: more-scenarios, kind: agent, role: planner, prompt: p.md, scratch: true, input: [contract, scenario_steps, rejection], output: ygg.scenarios/v1 }\n"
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

// frontRun starts a run of scenarioFront alone, in mode, on the gallery's leaves, with a sandbox, whose scripted
// sessions are steps (the script's entries) and whose retries wait no time.
func frontRun(t *testing.T, mode, steps string) *run.Run {
	t.Helper()
	w := &waits{}
	r := startRealms(t, realmsSetup{mode: mode, nodes: scenarioFront, script: "steps:\n" + steps, realms: scenarioRealms("[\"true\"]"),
		leaves: map[string]string{"repos/api": "helheim-go", "repos/web": "midgard-react"}, sandbox: &sandboxfake.Sandbox{}, hooks: hooks(w)})
	return r
}

// copyInputs is a scripted action that copies the two files of the scenarios step's workspace that ygg-submit reads
// into the folder to, under the names steps-<try> and contract-<try>, or writes "absent" when a file is not there.
func copyInputs(to, try string) string {
	sh := "for f in scenario_steps.txt:steps contract.yaml:contract; do src=inputs/${f%%:*}; dst=" + to + "/${f##*:}-" + try + "; " +
		"if test -f $src; then cp $src $dst; else echo absent > $dst; fi; done"
	return "{ run: { argv: [sh, -c, " + quote(sh) + "] } }"
}

// The named test (CS-T16): the step that declares scenario_steps gets the web realm's step patterns, in its prompt and
// as inputs/scenario_steps.txt, the file as the realm holds it, beside inputs/contract.yaml, the binding contract's
// OpenAPI text: the files ygg-submit's rules of the scenarios read. Odin empties inputs/ at every prompt, so both are
// written after it, on every try: a retry after a failure that was not the agent's starts from a fresh workspace, and
// finds them there too.
func TestTheScenariosStepGetsTheStepPatternsAndTheContractOnEveryTry(t *testing.T) {
	t.Parallel()
	seen := t.TempDir()
	steps := contractStep() + "  write-scenarios:\n" +
		"    - actions: [ " + copyInputs(seen, "1") + " ]\n      error: the CLI crashed\n      kind: transient\n" +
		"    - actions: [ " + copyInputs(seen, "2") + " ]\n      result: { status: ok, summary: wrote the scenarios, output: " + scenariosAnswer(versionFeature) + " }\n"
	r := frontRun(t, "unattended", steps)
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
	}
	for _, try := range []string{"1", "2"} {
		if got := readFile(t, filepath.Join(seen, "steps-"+try)); got != scenarioSteps {
			t.Errorf("try %s: inputs/scenario_steps.txt held %q; want the realm's file as it is, %q", try, got, scenarioSteps)
		}
		if got := readFile(t, filepath.Join(seen, "contract-"+try)); got != scenarioContract {
			t.Errorf("try %s: inputs/contract.yaml held %q; want the binding contract's OpenAPI text", try, got)
		}
	}
	p := promptOf(t, r, "write-scenarios-1")
	if !strings.Contains(p, "## Input: scenario_steps\n") || !strings.Contains(p, "I call {string}\nthe answer is {int}\nthe page says {string}\n") ||
		!strings.Contains(p, "inputs/scenario_steps.txt") {
		t.Errorf("the scenarios step's prompt does not hold the step patterns and name their file:\n%s", p)
	}
}

// On an empty project, whose leaves a kickstart run's init makes after the scenarios step, the step finds the realm
// whose leaf runs the scenarios through the leaves of the spec it reads.
func TestOnAnEmptyProjectTheScenariosStepFindsTheWebRealmThroughTheSpec(t *testing.T) {
	t.Parallel()
	spec := strings.NewReplacer(`"runtime": {"realm": "niflheim-local", "realm_version": "0.1.0"}, `, "", `"realm_version": "0.1.0", "description": "The API."`,
		`"realm_version": "0.2.0", "description": "The API."`).Replace(specDoc)
	nodes := "  - { id: spec, kind: agent, role: planner, prompt: p.md, scratch: true, input: [decisions, refusal, rejection], output: ygg.spec/v1 }\n" +
		strings.Replace(scenarioFront, "input: [contract, scenario_steps, rejection]", "input: [spec, contract, scenario_steps, rejection]", 1)
	seen := t.TempDir()
	steps := "steps:\n  spec:\n    - result: { status: ok, summary: wrote the spec, output: '" + spec + "' }\n" + contractStep() + "  write-scenarios:\n" +
		"    - actions: [ " + copyInputs(seen, "1") + " ]\n      result: { status: ok, summary: wrote the scenarios, output: " + scenariosAnswer(versionFeature) + " }\n"
	r := startRealms(t, realmsSetup{mode: "unattended", nodes: nodes, script: steps, realms: scenarioRealms("[\"true\"]"), sandbox: &sandboxfake.Sandbox{}})
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
	}
	if got := readFile(t, filepath.Join(seen, "steps-1")); got != scenarioSteps {
		t.Errorf("inputs/scenario_steps.txt held %q; want the web realm's file", got)
	}
	if p := promptOf(t, r, "write-scenarios-1"); !strings.Contains(p, "The step patterns of the realm midgard-react") {
		t.Errorf("the prompt does not name the web realm:\n%s", p)
	}
}

// The named test (CS-T16): Odin checks the scenarios step's answer against the web realm's step patterns and the
// binding contract's operations (Gungnir's CheckAnswer), which its output's own check does not know. An answer with a
// step line no pattern matches, or one that calls an operation the contract lacks, is refused at the step that wrote
// it: its session is asked once more, with the problem, in the same workspace, which still holds both input files.
func TestTheScenariosStepsAnswerIsCheckedAgainstThePatternsAndTheContract(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, line, says string
	}{
		{"a step line no pattern matches", "Then the studio dances", `the step \"the studio dances\" matches no step pattern`},
		{"a call of an operation the contract lacks", `When I call "deleteGallery"`, "the step calls the operation deleteGallery, which is not in the binding contract: call one of healthCheck, getVersion"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			bad := feature("version.feature", strings.Replace(versionFeature.Text, `    Then the answer is 200`, "    "+c.line, 1))
			seen := t.TempDir()
			steps := contractStep() + "  write-scenarios:\n" +
				"    - result: { status: ok, summary: wrote the scenarios, output: " + scenariosAnswer(bad) + " }\n" +
				"    - actions: [ " + copyInputs(seen, "2") + " ]\n      result: { status: ok, summary: wrote them again, output: " + scenariosAnswer(versionFeature) + " }\n"
			r := frontRun(t, "unattended", steps)
			if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
				t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
			}
			text := ledgerText(t, r)
			if lineWith(text, `"ygg.node.id":"write-scenarios","event":"output_refused"`, c.says) < 0 {
				t.Errorf("the ledger does not refuse the first answer for %q:\n%s", c.says, text)
			}
			if p := promptOf(t, r, "write-scenarios-2"); !strings.Contains(p, "## Your answer could not be used") || !strings.Contains(p, strings.ReplaceAll(c.says, `\"`, `"`)) {
				t.Errorf("the session asked again was not told the problem:\n%s", p)
			}
			if got := readFile(t, filepath.Join(seen, "steps-2")); got != scenarioSteps {
				t.Errorf("the session asked again found inputs/scenario_steps.txt as %q", got)
			}
			if got := readFile(t, filepath.Join(seen, "contract-2")); got != scenarioContract {
				t.Errorf("the session asked again found inputs/contract.yaml as %q", got)
			}
		})
	}
}

// readFile is the text of the file at path.
func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
