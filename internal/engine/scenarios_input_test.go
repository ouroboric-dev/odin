package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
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
// the scenarios step, whose id is not the built-in source scenarios, and its publication to docs/scenarios.
const scenarioFront = `  - { id: contract, kind: agent, role: planner, prompt: p.md, scratch: true, input: [rejection], output: ygg.contract/v1 }
  - { id: contract-docs, kind: publish, from: contract, to: docs }
  - { id: write-scenarios, kind: agent, role: planner, prompt: p.md, scratch: true, input: [contract, scenario_steps, rejection], output: ygg.scenarios/v1 }
  - { id: scenarios-docs, kind: publish, from: write-scenarios, to: docs }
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

// gateFront is scenarioFront with the scenarios approval point after it.
const gateFront = scenarioFront + `  - { id: scenarios-gate, kind: gate, gate: scenarios }
`

// gateRun starts a run of gateFront in mode, whose scenarios step answers with each set of files in turn.
func gateRun(t *testing.T, mode string, answers ...[]schema.FeatureFile) *run.Run {
	t.Helper()
	steps := contractStep() + "  write-scenarios:\n"
	for i, files := range answers {
		steps += "    - result: { status: ok, summary: " + quote(fmt.Sprintf("Answer %d. I left out the rule that a gallery closes after 30 days: the spec gives no date.", i+1)) +
			", output: " + scenariosAnswer(files...) + " }\n"
	}
	return startRealms(t, realmsSetup{mode: mode, nodes: gateFront, script: "steps:\n" + steps, realms: scenarioRealms("[\"true\"]"),
		leaves: map[string]string{"repos/api": "helheim-go", "repos/web": "midgard-react"}, sandbox: &sandboxfake.Sandbox{}})
}

// The named test (CS-T16): Odin publishes the scenarios to the project's docs/scenarios/, one file a feature file, as
// the step wrote it, and commits them as it commits every published document. A new set replaces the old one whole:
// a feature file the new answer lacks is gone, so no scenario of an old answer runs.
func TestOdinPublishesTheScenariosToDocsScenarios(t *testing.T) {
	t.Parallel()
	r := gateRun(t, "key-points", []schema.FeatureFile{versionFeature, galleryFeature}, []schema.FeatureFile{galleryFeature})
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusStopped || out.Gate != "scenarios-gate" {
		t.Fatalf("Advance() = %+v, %v; want stopped at scenarios-gate\n%s", out, err, ledgerText(t, r))
	}
	ctx := bg
	for _, f := range []schema.FeatureFile{versionFeature, galleryFeature} {
		if got := readFile(t, filepath.Join(r.Project, "docs", "scenarios", f.Name)); got != f.Text {
			t.Errorf("docs/scenarios/%s = %q, want the step's file as it wrote it", f.Name, got)
		}
		if out, err := git.Run(ctx, r.Project, "log", "-1", "--format=%s", "--", "docs/scenarios/"+f.Name); err != nil || !strings.HasPrefix(out, "Publish write-scenarios's documents") {
			t.Errorf("docs/scenarios/%s was committed by %q (%v); want Odin's publication", f.Name, out, err)
		}
	}
	if text := ledgerText(t, r); lineWith(text, `"ygg.node.id":"scenarios-docs","event":"docs_published"`, "docs/scenarios/version.feature, docs/scenarios/gallery.feature") < 0 {
		t.Errorf("the ledger does not say the scenarios were published:\n%s", text)
	}
	if err := Reject(ctx, r, "scenarios-gate", Reason("Write S01 and S02 again.")); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusStopped || out.Gate != "scenarios-gate" {
		t.Fatalf("Advance() = %+v, %v; want stopped at scenarios-gate again", out, err)
	}
	if _, err := os.Stat(filepath.Join(r.Project, "docs", "scenarios", "version.feature")); err == nil {
		t.Error("docs/scenarios/version.feature is still there; the new answer lacks it")
	}
	if out, _ := git.Run(ctx, r.Project, "ls-files", "docs/scenarios"); out != "docs/scenarios/gallery.feature" {
		t.Errorf("the project's HEAD holds %q under docs/scenarios; want the new answer's one file", out)
	}
	if out, _ := git.Run(ctx, r.Project, "status", "--porcelain", "--", "docs"); out != "" {
		t.Errorf("the project has changes Odin did not commit: %q", out)
	}
}

// The named test (CS-T16): the scenarios approval point stops by mode, as the delta's row says: in step-by-step and
// key-points it stops for a person, and an unattended run passes it. Its page shows the binding contract beside the
// scenarios, and the closing summary of the step's session: its answer is feature files, which carry no notes, so a
// rule of the spec the step left out reaches the approver only there.
func TestTheScenariosGateStopsByModeAndShowsTheContractBesideTheScenarios(t *testing.T) {
	t.Parallel()
	for mode, stops := range map[string]bool{"step-by-step": true, "key-points": true, "unattended": false} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			r := gateRun(t, mode, []schema.FeatureFile{versionFeature, galleryFeature})
			out, err := Advance(bg, r)
			switch {
			case err != nil:
				t.Fatal(err)
			case stops && (out.Status != run.StatusStopped || out.Gate != "scenarios-gate"):
				t.Fatalf("Advance() = %+v; want stopped at scenarios-gate\n%s", out, ledgerText(t, r))
			case !stops && out.Status != run.StatusDone:
				t.Fatalf("Advance() = %+v; want done, the gate passed\n%s", out, ledgerText(t, r))
			}
			event := `"event":"gate_auto_passed"`
			if stops {
				event = `"event":"gate_pending"`
			}
			if text := ledgerText(t, r); lineWith(text, `"ygg.node.id":"scenarios-gate"`, event) < 0 {
				t.Errorf("the ledger lacks the gate's %s:\n%s", event, text)
			}
			page := readFile(t, filepath.Join(r.Dir, "gates", "scenarios-gate-1.md"))
			contract, scenarios, summary := strings.Index(page, "## The binding contract"), strings.Index(page, "## The scenarios"), strings.Index(page, "## What the scenarios step said as it ended")
			if contract < 0 || scenarios < contract || summary < scenarios {
				t.Fatalf("the gate's page lacks the contract, then the scenarios, then the closing summary:\n%s", page)
			}
			for _, want := range []string{
				"```yaml\n" + scenarioContract + "```\n",
				"docs/contract/openapi.yaml",
				"### version.feature\n\n```gherkin\n" + versionFeature.Text + "```\n",
				"### gallery.feature\n\n```gherkin\n" + galleryFeature.Text + "```\n",
				"docs/scenarios",
				"Answer 1. I left out the rule that a gallery closes after 30 days: the spec gives no date.",
			} {
				if !strings.Contains(page, want) {
					t.Errorf("the gate's page lacks %q:\n%s", want, page)
				}
			}
		})
	}
}

// The scenarios check reads the folder the scenarios are published to: scenarios/ under the folder of the publish node
// of the scenarios step, docs/scenarios when it publishes to docs.
func TestTheScenariosCheckReadsTheFolderTheScenariosArePublishedTo(t *testing.T) {
	t.Parallel()
	for to, want := range map[string]string{"docs": "docs/scenarios", "product/docs": "product/docs/scenarios"} {
		nodes := strings.Replace(gateFront, "from: write-scenarios, to: docs", "from: write-scenarios, to: "+to, 1)
		r := startRealms(t, realmsSetup{mode: "unattended", nodes: nodes, script: "steps: {}\n", realms: scenarioRealms("[\"true\"]"),
			leaves: map[string]string{"repos/api": "helheim-go", "repos/web": "midgard-react"}, sandbox: &sandboxfake.Sandbox{}})
		if got := scenariosFolder(r); got != want {
			t.Errorf("published to %s: scenariosFolder() = %q, want %q", to, got, want)
		}
	}
}

// seesScenarios is the script entry of an implementer that copies what its leaf's .ygg-inputs/scenarios holds, the
// names and then the texts, into the file at to, and writes file.
func seesScenarios(node, to, file string) string {
	sh := "ls .ygg-inputs/scenarios > " + to + " && cat .ygg-inputs/scenarios/* >> " + to
	return "  " + node + ":\n    - actions: [ { run: { argv: [sh, -c, " + quote(sh) + "] } }, { write: { path: " + file + ", content: \"done\\n\" } } ]\n" +
		"      result: { status: ok, summary: wrote " + file + ", output: '{\"summary\": \"wrote " + file + "\"}' }\n"
}

// The named test (CS-T16): the implementer's input scenarios holds the feature files its task names, in its leaf's
// .ygg-inputs/scenarios/, and no other, with the ids that will run. Nothing of it is committed: the folder is one git
// ignores, and Odin removes it after the session.
func TestTheImplementerReadsTheFeatureFilesItsTaskNamesAndNothingIsCommitted(t *testing.T) {
	t.Parallel()
	check, _ := scenariosCheck(t, "", 0)
	plan := scenarioPlan(scenarioTask("p-T001", "repos/api", []string{"S01"}), scenarioTask("p-T002", "repos/web", []string{"S03"}, "p-T001"),
		scenarioTask("p-T003", "repos/web", []string{"S02"}, "p-T001"))
	seen := t.TempDir()
	script := seesScenarios("p-t001-implement", filepath.Join(seen, "t001"), "api.txt") + seesScenarios("p-t002-implement", filepath.Join(seen, "t002"), "web.txt") +
		seesScenarios("p-t003-implement", filepath.Join(seen, "t003"), "web3.txt")
	r, _ := scenarioRun(t, check, plan, script)
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
	}
	for task, want := range map[string]string{
		"t001": "version.feature\n" + versionFeature.Text,
		"t002": "gallery.feature\n" + galleryFeature.Text,
		"t003": "version.feature\n" + versionFeature.Text,
	} {
		if got := readFile(t, filepath.Join(seen, task)); got != want {
			t.Errorf("task %s's implementer found in .ygg-inputs/scenarios:\n%s\nwant only the file of the scenario its task names:\n%s", task, got, want)
		}
	}
	p := promptOf(t, r, "p-t002-implement-1")
	for _, want := range []string{"## Input: scenarios\n", ".ygg-inputs/scenarios/gallery.feature", "- S03\n", "- S01\n- S03\n"} {
		if !strings.Contains(p, want) {
			t.Errorf("task 2's implementer's prompt lacks %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "version.feature") {
		t.Errorf("task 2's implementer's prompt names a file its task does not name:\n%s", p)
	}
	for _, leaf := range []string{"repos/api", "repos/web"} {
		l, err := r.Leaf(leaf)
		if err != nil {
			t.Fatal(err)
		}
		if out, _ := git.Run(bg, l.Dir(), "log", "--all", "--format=", "--name-only"); strings.Contains(out, ".ygg-inputs") || strings.Contains(out, ".feature") {
			t.Errorf("a commit of %s holds the scenarios' input:\n%s", leaf, out)
		}
		if _, err := os.Stat(filepath.Join(l.Dir(), ".ygg-inputs")); err == nil {
			t.Errorf("%s still holds .ygg-inputs after the run", leaf)
		}
	}
}

// moveLines are the lines the scenarios check printed at the move of each task, by task.
func moveLines(t *testing.T, r *run.Run, tasks ...string) map[string]string {
	t.Helper()
	got := map[string]string{}
	for _, task := range tasks {
		b, err := os.ReadFile(filepath.Join(r.Dir, "logs", task+"-move-1-scenarios-midgard-react.log"))
		if os.IsNotExist(err) {
			continue
		} else if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "tags=") {
				got[task] = strings.TrimSpace(line)
			}
		}
	}
	return got
}

// The named test (CS-T16): a move's acceptance: [accept, scenarios] finds scenarios through the realm's scenarios
// block, which no entry of its checks names, and runs the realm's scenarios check with the ids that are due at the
// move: those whose naming tasks are all done, the moving task counted, and none given up. They are the ids its loop
// ran. With none due, the check is skipped with a note.
func TestTheMovesAcceptanceRunsTheScenariosThatAreDue(t *testing.T) {
	t.Parallel()
	check, _ := scenariosCheck(t, "", 0)
	realms := scenarioRealms(check)
	realms[0].pack = strings.Replace(realms[0].pack, "checks:\n", "checks:\n  accept: [\"true\"]\n", 1)
	nodes := scenarioFront + strings.Replace(scenarioNodes, "{ id: move, kind: pointer, realm: leaf }", "{ id: move, kind: pointer, realm: leaf, acceptance: [accept, scenarios] }", 1)
	plan := scenarioPlan(scenarioTask("p-T001", "repos/api", nil), scenarioTask("p-T002", "repos/api", []string{"S01", "S02"}, "p-T001"),
		scenarioTask("p-T003", "repos/web", []string{"S02"}, "p-T002"), scenarioTask("p-T004", "repos/api", []string{"S03"}, "p-T003"))
	script := frontSteps(versionFeature, galleryFeature) + writeStep("p-t001-implement", "api.txt") + writeStep("p-t002-implement", "api2.txt") +
		writeStep("p-t003-implement", "web.txt") + writeStep("p-t004-implement", "api4.txt")
	r := startRealms(t, realmsSetup{mode: "unattended", nodes: nodes, script: withPlan(plan, "steps:\n"+script), realms: realms,
		leaves: map[string]string{"repos/api": "helheim-go", "repos/web": "midgard-react"}, sandbox: &sandboxfake.Sandbox{}})
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
	}
	want := map[string]string{
		"p-t002": "tags=@S01 dir=docs/scenarios work=repos/api/api.txt",
		"p-t003": "tags=@S01 or @S02 dir=docs/scenarios work=repos/api/api.txt repos/web/web.txt",
		"p-t004": "tags=@S01 or @S02 or @S03 dir=docs/scenarios work=repos/api/api.txt repos/web/web.txt",
	}
	got := moveLines(t, r, "p-t001", "p-t002", "p-t003", "p-t004")
	for task, line := range want {
		if got[task] != line {
			t.Errorf("%s's move: the scenarios check printed %q; want %q", task, got[task], line)
		}
	}
	if line, ran := got["p-t001"]; ran {
		t.Errorf("p-t001's move ran the scenarios check (%q); no scenario is due there", line)
	}
	text := ledgerText(t, r)
	if lineWith(text, `"ygg.node.id":"p-t001-move","event":"check_result"`, `"ygg.result":"scenarios: skipped","ygg.note":"no scenario is due"`) < 0 {
		t.Errorf("the ledger does not say p-t001's move skipped the scenarios:\n%s", text)
	}
	if lineWith(text, `"ygg.node.id":"p-t003-move","event":"check_result"`, `"ygg.result":"scenarios: exit 0"`, `"ygg.realm.name":"midgard-react"`) < 0 {
		t.Errorf("the ledger lacks p-t003's move's scenarios check:\n%s", text)
	}
}

// planCheckNodes is scenarioFront, a planner and the tasks node that applies readiness to its plan, which sends a plan
// that is not ready back to it.
const planCheckNodes = scenarioFront + `  - { id: plan, kind: agent, role: planner, prompt: p.md, scratch: true, input: [contract, rejection, refusal], output: ygg.plan/v1 }
  - { id: ready, kind: tasks, from: plan, back_to: plan }
`

// goodScenarioPlan names every scenario of versionFeature and galleryFeature: the API task builds getVersion and
// names S01 and S03, and the web task after it names the @browser scenario S02.
func goodScenarioPlan() string {
	return scenarioPlan(scenarioTask("p-T001", "repos/api", []string{"S01", "S03"}), scenarioTask("p-T002", "repos/web", []string{"S02"}, "p-T001"))
}

// planCheckRun runs nodes in unattended mode on the gallery's leaves (leaves, when given, in their place): the
// scenarios step writes files, and the planner answers with each plan in turn.
func planCheckRun(t *testing.T, nodes string, leaves map[string]string, files []schema.FeatureFile, plans ...string) *run.Run {
	t.Helper()
	steps := contractStep()
	if strings.Contains(nodes, "id: write-scenarios") {
		steps += "  write-scenarios:\n    - result: { status: ok, summary: wrote the scenarios, output: " + scenariosAnswer(files...) + " }\n"
	}
	steps += "  plan:\n"
	for _, p := range plans {
		steps += "    - result: { status: ok, summary: planned, output: " + p + " }\n"
	}
	if leaves == nil {
		leaves = map[string]string{"repos/api": "helheim-go", "repos/web": "midgard-react"}
	}
	return startRealms(t, realmsSetup{mode: "unattended", nodes: nodes, script: "steps:\n" + steps, realms: scenarioRealms("[\"true\"]"),
		leaves: leaves, sandbox: &sandboxfake.Sandbox{}})
}

// The named test (CS-T16): readiness reads the plan against the run's scenarios (Gungnir's WithScenarios, CS-T10),
// with the web leaf, the leaf whose realm runs them, beside the binding contract. Each rule a plan breaks reaches the
// planner as a readiness problem, and the plan it writes again is read the same way. A plan that keeps them passes at
// once.
func TestThePlanIsCheckedAgainstTheScenarios(t *testing.T) {
	t.Parallel()
	// The node of the scenarios is no scratch session here, so Odin's own check of its answer (verifyScenarios) does
	// not hold it to the contract first: readiness alone refuses the call of deleteGallery.
	unchecked := strings.Replace(planCheckNodes, "{ id: write-scenarios, kind: agent, role: planner, prompt: p.md, scratch: true, input: [contract, scenario_steps, rejection], output: ygg.scenarios/v1 }\n  - { id: scenarios-docs, kind: publish, from: write-scenarios, to: docs }",
		"{ id: write-scenarios, kind: agent, role: planner, prompt: p.md, repo: repos/web, input: [contract, rejection], output: ygg.scenarios/v1 }", 1)
	deleting := feature("gallery.feature", strings.Replace(galleryFeature.Text, `When I call "healthCheck"`, `When I call "deleteGallery"`, 1))
	cases := []struct {
		name, nodes, plan, says string
		files                   []schema.FeatureFile
	}{
		{"a scenario no task names", planCheckNodes,
			scenarioPlan(scenarioTask("p-T001", "repos/api", []string{"S01"}), scenarioTask("p-T002", "repos/web", []string{"S02"}, "p-T001")),
			"no task names the scenario S03", []schema.FeatureFile{versionFeature, galleryFeature}},
		{"an id that is no scenario", planCheckNodes,
			scenarioPlan(scenarioTask("p-T001", "repos/api", []string{"S01", "S03", "S09"}), scenarioTask("p-T002", "repos/web", []string{"S02"}, "p-T001")),
			"the scenario S09 is not one of the scenarios", []schema.FeatureFile{versionFeature, galleryFeature}},
		{"a @browser scenario no web task names", planCheckNodes,
			scenarioPlan(scenarioTask("p-T001", "repos/api", []string{"S01", "S02", "S03"}), scenarioTask("p-T002", "repos/web", nil, "p-T001")),
			"no task of repos/web names the @browser scenario S02", []schema.FeatureFile{versionFeature, galleryFeature}},
		{"a scenario named before the operation it calls is built", planCheckNodes,
			scenarioPlan(scenarioTask("p-T001", "repos/web", []string{"S01", "S02"}), scenarioTask("p-T002", "repos/api", []string{"S03"}, "p-T001")),
			"is the last task to name the scenario S01, which calls getVersion, but p-T002 builds getVersion after it", []schema.FeatureFile{versionFeature, galleryFeature}},
		{"a call of an operation the contract lacks", unchecked, goodScenarioPlan(),
			"the scenario S03 calls the operation deleteGallery, which is not in the binding contract", []schema.FeatureFile{versionFeature, deleting}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := planCheckRun(t, c.nodes, nil, c.files, c.plan, goodScenarioPlan())
			out, err := Advance(bg, r)
			if c.name == "a call of an operation the contract lacks" {
				// The plan it writes again calls deleteGallery too: the scenarios, not the plan, call it.
				if err != nil || out.Status != run.StatusFailed {
					t.Fatalf("Advance() = %+v, %v; want the tasks node failed after the planner's second plan\n%s", out, err, ledgerText(t, r))
				}
			} else if err != nil || out.Status != run.StatusDone {
				t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
			}
			if p := promptOf(t, r, "plan-2"); !strings.Contains(p, c.says) {
				t.Errorf("the planner was not told %q:\n%s", c.says, p)
			}
		})
	}
	t.Run("a plan that keeps the rules passes", func(t *testing.T) {
		t.Parallel()
		r := planCheckRun(t, planCheckNodes, nil, []schema.FeatureFile{versionFeature, galleryFeature}, goodScenarioPlan())
		if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
			t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
		}
		if _, err := os.Stat(filepath.Join(r.Dir, "transcripts", "plan-2.json")); !os.IsNotExist(err) {
			t.Errorf("the plan went back to the planner (%v)\n%s", err, ledgerText(t, r))
		}
	})
	t.Run("a graph with no scenarios node reads no scenarios", func(t *testing.T) {
		t.Parallel()
		nodes := strings.Replace(planCheckNodes, "  - { id: write-scenarios, kind: agent, role: planner, prompt: p.md, scratch: true, input: [contract, scenario_steps, rejection], output: ygg.scenarios/v1 }\n  - { id: scenarios-docs, kind: publish, from: write-scenarios, to: docs }\n", "", 1)
		r := planCheckRun(t, nodes, nil, nil, scenarioPlan(scenarioTask("p-T001", "repos/api", nil), scenarioTask("p-T002", "repos/web", nil, "p-T001")))
		if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
			t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
		}
		if _, err := os.Stat(filepath.Join(r.Dir, "transcripts", "plan-2.json")); !os.IsNotExist(err) {
			t.Errorf("the plan went back to the planner (%v)\n%s", err, ledgerText(t, r))
		}
	})
}

// The web leaf of the scenarios is Odin's to find, never the planner's (CheckReady's ErrWebLeaf): with two leaves of
// the realm that runs the scenarios, the tasks node fails, and the plan does not go back to the planner.
func TestTwoLeavesOfTheRealmThatRunsTheScenariosFailTheTasksNode(t *testing.T) {
	t.Parallel()
	r := planCheckRun(t, planCheckNodes, map[string]string{"repos/api": "helheim-go", "repos/web": "midgard-react", "repos/site": "midgard-react"},
		[]schema.FeatureFile{versionFeature, galleryFeature}, goodScenarioPlan(), goodScenarioPlan())
	out, err := Advance(bg, r)
	if err != nil || out.Status != run.StatusFailed || out.Err == nil || !strings.Contains(out.Err.Error(), "repos/site, repos/web") {
		t.Fatalf("Advance() = %+v, %v; want the tasks node failed on the web leaf\n%s", out, err, ledgerText(t, r))
	}
	if _, err := os.Stat(filepath.Join(r.Dir, "transcripts", "plan-2.json")); !os.IsNotExist(err) {
		t.Errorf("the plan went back to the planner (%v)", err)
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
