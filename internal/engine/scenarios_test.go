package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
)

// The scenarios rung (change binding-contract-and-scenarios, CS-T15): a loop with scenarios: true runs the scenarios
// that are due as its last rung, after the leaf's checks, in a snapshot sandbox of the realm that runs them.

// scenarioNodes is each task's loop with the scenarios rung, then its land and move.
const scenarioNodes = `  - { id: plan, kind: agent, role: planner, prompt: p.md, scratch: true, input: [rejection, refusal], output: ygg.plan/v1 }
  - { id: ready, kind: tasks, from: plan }
  - id: tasks
    kind: foreach
    over: tasks
    nodes:
      - { id: implement, kind: loop, realm: leaf, role: implementer, scenarios: true, input: [task, scenarios, rejection, refusal], output: ygg.implement/v1 }
      - { id: land, kind: merge, realm: leaf }
      - { id: move, kind: pointer, realm: leaf }
`

// scenariosCheck is the web realm's scenarios check, as a pack line: it counts its runs in a file of the test's own,
// which the second value names, and prints the tags and the folder it is given and the files of the implementers it
// finds in the snapshot. Its first down runs say that a service did not answer. After them, it fails the scenario S01
// (one failure, its test the id) when the snapshot's file broken says "broken", and passes otherwise; it prints what
// that file says on a line of its own. Run untyped, as at a move, it writes no result.
func scenariosCheck(t *testing.T, broken string, down int) (check, count string) {
	t.Helper()
	doc := func(r schema.CheckResult) string {
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	service := doc(schema.CheckResult{Check: "scenarios", ExitCode: 1, DurationMS: 1, Failures: []schema.CheckFailure{{Kind: schema.FailureService, Message: serviceDown}}})
	pass := doc(schema.CheckResult{Check: "scenarios", Passed: true, DurationMS: 1, PassedTests: []string{"S01"}})
	failed := doc(schema.CheckResult{Check: "scenarios", ExitCode: 1, DurationMS: 1, Failures: []schema.CheckFailure{{Kind: "test", Test: "S01",
		Message: `Then the page says "Example Studio": the page says "Not found"`, Location: "version.feature:7"}}})
	count = filepath.Join(t.TempDir(), "runs")
	script := `n=$(cat ` + count + ` 2>/dev/null || echo 0); echo $((n+1)) > ` + count + `; ` +
		`printf 'tags=%s dir=%s work=' "$YGG_SCENARIO_TAGS" "$YGG_SCENARIOS"; ` +
		`for f in repos/api/api.txt repos/web/web.txt repos/api/api3.txt; do if test -f $f; then printf '%s ' $f; fi; done; echo; ` +
		`if [ "$n" -lt ` + string(rune('0'+down)) + ` ]; then printf '%s' '` + service + `' > "$YGG_CHECK_RESULT"; exit 1; fi; `
	if broken != "" {
		script += `echo "broken=$(cat ` + broken + ` 2>/dev/null)"; ` +
			`if grep -qs broken ` + broken + `; then printf '%s' '` + failed + `' > "$YGG_CHECK_RESULT"; exit 1; fi; `
	}
	script += `if [ -n "$YGG_CHECK_RESULT" ]; then printf '%s' '` + pass + `' > "$YGG_CHECK_RESULT"; fi`
	return "[sh, -c, '" + strings.ReplaceAll(script, "'", "''") + "']", count
}

// scenarioRealms are the gallery's realms with a sandbox: the web realm has an acceptance stack and runs the
// scenarios with check, and the API realm runs none and owns the binding contract.
func scenarioRealms(check string) []realmFiles {
	realms := galleryRealms()
	for i := range realms {
		realms[i].pack += sandboxLeaves[strings.Index(sandboxLeaves, "sandbox:\n"):]
	}
	web, api := &realms[0], &realms[1]
	web.pack += "  acceptance: { stack: " + acceptanceStack + " }\nscenarios:\n  check: " + check + "\n  steps: devcontainer/checks/scenarios/steps.txt\n"
	web.files["devcontainer/checks/scenarios/steps.txt"] = scenarioSteps
	api.pack = strings.Replace(api.pack, "  checks: [unit]\n", "  checks: [unit]\n  contract: openapi.yaml\n", 1)
	api.files["templates/leaf/openapi.yaml"] = "openapi: 3.1.0\n"
	return realms
}

// scenarioTask is a task of the test's plan that names scenarios.
func scenarioTask(id, layer string, scenarios []string, deps ...string) schema.PlanTask {
	t := taskOf(id, layer, "S", deps...)
	t.Scenarios = scenarios
	return t
}

// scenarioRun starts an unattended, sandboxed run of scenarioNodes, after the steps of scenarioFront, on the gallery's
// two leaves. The scenarios step writes S01 and S02 in one file, and S03 in another.
func scenarioRun(t *testing.T, check, plan, script string) (*run.Run, *sandboxfake.Sandbox) {
	t.Helper()
	return scenarioRunOf(t, check, plan, script, versionFeature, galleryFeature)
}

// s01Feature is versionFeature with S01 alone, for a plan that names no other scenario: readiness holds a plan to name
// every scenario the run has.
var s01Feature = feature("version.feature", versionFeature.Text[:strings.Index(versionFeature.Text, "\n  @browser")+1])

// scenarioRunOf is scenarioRun whose scenarios step writes files.
func scenarioRunOf(t *testing.T, check, plan, script string, files ...schema.FeatureFile) (*run.Run, *sandboxfake.Sandbox) {
	t.Helper()
	fake := &sandboxfake.Sandbox{}
	script = frontSteps(files...) + script
	r := startRealms(t, realmsSetup{mode: "unattended", nodes: scenarioFront + scenarioNodes, script: withPlan(plan, "steps:\n"+script), realms: scenarioRealms(check),
		leaves: map[string]string{"repos/api": "helheim-go", "repos/web": "midgard-react"}, sandbox: fake})
	return r, fake
}

// scenarioLines are the lines the scenarios check printed in each attempt of the loop of task, by attempt.
func scenarioLines(t *testing.T, r *run.Run, task string) map[int]string {
	t.Helper()
	got := map[int]string{}
	for attempt := 1; attempt <= 4; attempt++ {
		b, err := os.ReadFile(filepath.Join(r.Dir, "logs", task+"-implement-"+string(rune('0'+attempt))+"-scenarios.log"))
		if os.IsNotExist(err) {
			continue
		} else if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "tags=") {
				got[attempt] = strings.TrimSpace(line)
			}
		}
	}
	return got
}

// The rule of the delta (spec §4.2): for a task, the scenarios whose naming tasks are all done, and those for which the
// task is the last naming task not done; never one whose naming task was given up.
func TestTheScenariosThatAreDue(t *testing.T) {
	t.Parallel()
	rec := func(id string, status schema.TaskStatus, scenarios ...string) schema.FeatureRecord {
		return schema.FeatureRecord{Feature: schema.Feature{ID: id, Scenarios: scenarios}, Status: status}
	}
	cases := []struct {
		name string
		fs   []schema.FeatureRecord
		task string
		want []string
	}{
		{"the first task runs what it is last to name", []schema.FeatureRecord{
			rec("p-T001", schema.TaskDoing, "S01", "S02"), rec("p-T002", schema.TaskTodo, "S02"), rec("p-T003", schema.TaskTodo, "S03")}, "p-t001", []string{"S01"}},
		{"the second runs the first's as a regression and its own", []schema.FeatureRecord{
			rec("p-T001", schema.TaskDone, "S01", "S02"), rec("p-T002", schema.TaskDoing, "S02"), rec("p-T003", schema.TaskTodo, "S03")}, "p-t002", []string{"S01", "S02"}},
		{"the third runs them all", []schema.FeatureRecord{
			rec("p-T001", schema.TaskDone, "S01", "S02"), rec("p-T002", schema.TaskDone, "S02"), rec("p-T003", schema.TaskDoing, "S03")}, "p-t003", []string{"S01", "S02", "S03"}},
		{"a scenario a given-up task names never runs", []schema.FeatureRecord{
			rec("p-T001", schema.TaskDone, "S01"), rec("p-T002", schema.TaskBlocked, "S02"), rec("p-T003", schema.TaskDoing, "S02", "S03")}, "p-t003", []string{"S01", "S03"}},
		{"in the plan's order, so S100 comes after S99", []schema.FeatureRecord{
			rec("p-T001", schema.TaskDone, "S99"), rec("p-T002", schema.TaskDoing, "S100", "S98")}, "p-t002", []string{"S99", "S100", "S98"}},
		{"nor when the given-up task came last", []schema.FeatureRecord{
			rec("p-T001", schema.TaskDoing, "S01"), rec("p-T002", schema.TaskBlocked, "S01")}, "p-t001", nil},
		{"a scenario a later task also names waits for it", []schema.FeatureRecord{
			rec("p-T001", schema.TaskDone, "S01"), rec("p-T002", schema.TaskDoing), rec("p-T003", schema.TaskTodo, "S02")}, "p-t002", []string{"S01"}},
		{"none is due", []schema.FeatureRecord{rec("p-T001", schema.TaskDoing), rec("p-T002", schema.TaskTodo, "S01")}, "p-t001", nil},
	}
	for _, c := range cases {
		if got := dueScenarios(c.fs, c.task); !slices.Equal(got, c.want) {
			t.Errorf("%s: dueScenarios() = %v, want %v", c.name, got, c.want)
		}
	}
}

// The named test (CS-T15): a scripted run of the proposal's three tasks. T001 names S01 and S02, T002 (the web leaf)
// S02, and T003 S03. Each loop runs, after the leaf's rungs, the scenarios due: T001's S01 only, since T002 names S02
// too; T002's S01 and S02; T003's all three. They run in the web realm's snapshot sandbox, the task's leaf at the
// attempt's commit and the other at the commit the project records.
func TestEachLoopRunsTheScenariosThatAreDue(t *testing.T) {
	t.Parallel()
	check, _ := scenariosCheck(t, "", 0)
	plan := scenarioPlan(scenarioTask("p-T001", "repos/api", []string{"S01", "S02"}), scenarioTask("p-T002", "repos/web", []string{"S02"}, "p-T001"),
		scenarioTask("p-T003", "repos/api", []string{"S03"}, "p-T001"))
	script := writeStep("p-t001-implement", "api.txt") + writeStep("p-t002-implement", "web.txt") + writeStep("p-t003-implement", "api3.txt")
	r, fake := scenarioRun(t, check, plan, script)
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
	}
	want := map[string]string{
		"p-t001": "tags=@S01 dir=docs/scenarios work=repos/api/api.txt",
		"p-t002": "tags=@S01 or @S02 dir=docs/scenarios work=repos/api/api.txt repos/web/web.txt",
		"p-t003": "tags=@S01 or @S02 or @S03 dir=docs/scenarios work=repos/api/api.txt repos/web/web.txt repos/api/api3.txt",
	}
	for task, line := range want {
		if got := scenarioLines(t, r, task); len(got) != 1 || got[1] != line {
			t.Errorf("%s's loop: the scenarios check printed %v; want once, in attempt 1, %q", task, got, line)
		}
	}
	t.Run("each loop's sandbox stops when the loop ends, before the next starts its own", func(t *testing.T) {
		text := ledgerText(t, r)
		for i, task := range []string{"p-t001", "p-t002", "p-t003"} {
			name := "snapshot/" + task + "-implement/midgard-react"
			up := lineWith(text, `"event":"sandbox_up","ygg.note":"`+name+`:`)
			down := lineWith(text, `"event":"sandbox_down","ygg.note":"`+name+`"`)
			land := lineWith(text, `"ygg.node.id":"`+task+`-land","event":"node_started"`)
			if up < 0 || down < up || land < down {
				t.Errorf("%s: up at line %d, down at %d, the land starts at %d; want it down when the loop ends, before the land", name, up, down, land)
			}
			if i < 2 {
				next := "snapshot/p-t00" + string(rune('2'+i)) + "-implement/midgard-react"
				if nextUp := lineWith(text, `"event":"sandbox_up","ygg.note":"`+next+`:`); nextUp < down {
					t.Errorf("%s started at line %d, before %s stopped at %d", next, nextUp, name, down)
				}
			}
		}
	})
	t.Run("in a snapshot sandbox of the web realm, on its acceptance stack", func(t *testing.T) {
		for _, task := range []string{"p-t001", "p-t002", "p-t003"} {
			name := "snapshot/" + task + "-implement/midgard-react"
			if !slices.ContainsFunc(fake.Ups, func(s gungnir.SandboxSpec) bool { return s.Name == name && s.Stack == acceptanceStack }) {
				t.Errorf("no sandbox %s started on the acceptance stack; started: %v", name, upNames(fake))
			}
			if !slices.Contains(fake.ExecEnvs, name) {
				t.Errorf("nothing ran in %s", name)
			}
		}
	})
	t.Run("after the leaf's rungs, as the last rung", func(t *testing.T) {
		text := ledgerText(t, r)
		unit := lineWith(text, `"ygg.node.id":"p-t002-implement","event":"check_result"`, `"ygg.result":"unit: exit 0"`)
		scen := lineWith(text, `"ygg.node.id":"p-t002-implement","event":"check_result"`, `"ygg.result":"scenarios: exit 0","ygg.note":"ran S01, S02 in the snapshot of midgard-react; form: full"`)
		if unit < 0 || scen < unit {
			t.Errorf("the ledger lacks task 2's unit check, or its scenarios rung after it, which says what it ran:\n%s", text)
		}
	})
	t.Run("the implementer is told the ids that will run", func(t *testing.T) {
		p := promptOf(t, r, "p-t002-implement-1")
		if !strings.Contains(p, "## Input: scenarios") || !strings.Contains(p, "- S01\n- S02\n") {
			t.Errorf("task 2's implementer was not told S01 and S02 run:\n%s", p)
		}
	})
}

// lineWith is the number of the first line of text that holds every one of parts, from 0; -1 for none.
func lineWith(text string, parts ...string) int {
	for i, line := range strings.Split(text, "\n") {
		if !slices.ContainsFunc(parts, func(p string) bool { return !strings.Contains(line, p) }) {
			return i
		}
	}
	return -1
}

// upNames are the names of the sandboxes the fake started.
func upNames(fake *sandboxfake.Sandbox) []string {
	var names []string
	for _, s := range fake.Ups {
		names = append(names, s.Name)
	}
	return names
}

// A failing scenario is one finding, which uses an attempt. Task 2's work breaks S01, which its loop runs as a
// regression, in each of three attempts: the task is given up, and S02, which it names with task 3, never runs, not even
// in task 3's loop, where it would be due.
func TestAFailingScenarioIsOneFindingThatUsesAnAttemptAndAGivenUpTasksScenarioNeverRuns(t *testing.T) {
	t.Parallel()
	check, _ := scenariosCheck(t, "repos/api/broken.txt", 0)
	plan := scenarioPlan(scenarioTask("p-T001", "repos/api", []string{"S01"}), scenarioTask("p-T002", "repos/api", []string{"S02"}, "p-T001"),
		scenarioTask("p-T003", "repos/web", []string{"S02", "S03"}, "p-T001"))
	breaks := "    - actions: [ { write: { path: broken.txt, content: \"broken\\n\" } } ]\n      result: { status: ok, summary: broke it, output: '{\"summary\": \"done\"}' }\n"
	script := writeStep("p-t001-implement", "api.txt") + "  p-t002-implement:\n" + strings.Repeat(breaks, 3) + writeStep("p-t003-implement", "web.txt")
	r, _ := scenarioRun(t, check, plan, script)
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
	}
	if got := scenarioLines(t, r, "p-t002"); len(got) != 3 || got[1] != got[3] || got[1] != "tags=@S01 dir=docs/scenarios work=repos/api/api.txt" {
		t.Errorf("task 2's loop ran the scenarios %v; want S01 alone in each of three attempts", got)
	}
	rec := r.State.Loops["p-t002-implement"]
	if r.State.Attempts["p-t002-implement"] != 3 || rec.Escalation == nil || rec.Escalation.Reason != jormungandr.ReasonExhausted {
		t.Fatalf("task 2's loop used %d attempts and ended %+v; want three, and attempts-exhausted", r.State.Attempts["p-t002-implement"], rec.Escalation)
	}
	if got := rec.State.Book.All(); len(got) != 1 || got[0].Finding.Source != "scenarios" || !strings.Contains(got[0].Finding.Claim, `the page says "Not found"`) {
		t.Errorf("task 2's findings = %+v; want one, of the scenarios rung, that says what S01's step found", got)
	}
	if r.State.Features[1].Status != schema.TaskBlocked {
		t.Fatalf("task 2 is %s; want it given up", r.State.Features[1].Status)
	}
	text := ledgerText(t, r)
	if down, next := lineWith(text, `"event":"sandbox_down","ygg.note":"snapshot/p-t002-implement/midgard-react"`),
		lineWith(text, `"event":"sandbox_up","ygg.note":"snapshot/p-t003-implement/midgard-react:`); down < 0 || next < down {
		t.Errorf("the sandbox of the loop that gave up stopped at line %d, and task 3's started at %d; want it stopped first", down, next)
	}
	if got := scenarioLines(t, r, "p-t003"); len(got) != 1 || got[1] != "tags=@S01 or @S03 dir=docs/scenarios work=repos/api/api.txt repos/web/web.txt" {
		t.Errorf("task 3's loop ran %v; want S01 and S03, never S02, whose task was given up", got)
	}
	// The record lists S02, which never ran, and why (CS-T16); the retrospective's record input says so in words.
	m, err := metrics.Collect(r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := []schema.ScenarioNotRun{{ID: "S02", Reason: schema.ScenarioGivenUp, Task: "p-T002"}}; m.ScenariosNotRun == nil || !slices.Equal(*m.ScenariosNotRun, want) {
		t.Errorf("the record's scenarios_not_run = %+v; want S02 given up with p-T002", m.ScenariosNotRun)
	}
	body, err := recordBody(r, "retro")
	if want := "### scenarios_not_run\n\n- S02, given-up: task p-T002, which names it, was given up, so it must not run.\n"; err != nil || !strings.Contains(body, want) {
		t.Errorf("recordBody() = %v; want the scenarios not run in words, %q:\n%s", err, want, body)
	}
	if strings.Contains(body, "not final") {
		t.Errorf("the record of a done run says its list is not final:\n%s", body)
	}
}

// The retrospective reads the scenarios that never ran as a list in the schema's words, each with its task; an empty list
// says that none is waiting or given up. The retro runs while the run is running, so the list says it is not final
// only when it holds a not-reached scenario, which a run that is not done may still reach; given-up ones never run.
func TestTheRetroReadsTheScenariosThatNeverRanInWords(t *testing.T) {
	t.Parallel()
	list := []schema.ScenarioNotRun{{ID: "S02", Reason: schema.ScenarioGivenUp, Task: "p-T002"}, {ID: "S03", Reason: schema.ScenarioNotReached, Task: "p-T003"}}
	const givenUp = "- S02, given-up: task p-T002, which names it, was given up, so it must not run.\n"
	const notReached = "- S03, not-reached: the loop of task p-T003, its last naming task, had not run when the record was built.\n"
	const empty = "No scenario is waiting or given up.\n"
	note := func(status string) string {
		return "\nThe run is " + status + ", so this list is not final: a run that is not done can resume, and a scenario it has not reached may still run.\n"
	}
	for _, c := range []struct {
		status string
		list   []schema.ScenarioNotRun
		want   string
	}{
		{"done", list, givenUp + notReached},
		{"done", list[1:], notReached},
		{"done", nil, empty},
		{"running", list[:1], givenUp},
		{"running", nil, empty},
		{"running", list[1:], notReached + note("running")},
		{"stopped", list, givenUp + notReached + note("stopped")},
		{"stopped", nil, empty},
	} {
		raw, err := json.Marshal(c.list)
		if err != nil {
			t.Fatal(err)
		}
		if c.list == nil {
			raw = []byte("[]")
		}
		if got, err := scenariosNotRunBody(c.status)(raw); err != nil || got != c.want {
			t.Errorf("status %s, %s: got %q, %v; want %q", c.status, raw, got, err, c.want)
		}
	}
}

// Each attempt's scenarios run at that attempt's commit: the loop's sandbox holds a new snapshot each time. Attempt 1
// breaks S01; attempt 2 repairs it and passes.
func TestEachAttemptRunsTheScenariosAtItsOwnCommit(t *testing.T) {
	t.Parallel()
	check, count := scenariosCheck(t, "repos/api/broken.txt", 0)
	plan := scenarioPlan(scenarioTask("p-T001", "repos/api", []string{"S01"}), scenarioTask("p-T002", "repos/web", nil, "p-T001"))
	result := "      result: { status: ok, summary: wrote it, output: '{\"summary\": \"done\"}' }\n"
	script := "  p-t001-implement:\n" +
		"    - actions: [ { write: { path: api.txt, content: \"done\\n\" } }, { write: { path: broken.txt, content: \"broken\\n\" } } ]\n" + result +
		"    - actions: [ { write: { path: broken.txt, content: \"fixed\\n\" } } ]\n" + result +
		writeStep("p-t002-implement", "web.txt")
	r, fake := scenarioRunOf(t, check, plan, script, s01Feature)
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
	}
	rec := r.State.Loops["p-t001-implement"]
	if !rec.State.Passed || rec.State.Attempt != 2 || checkRuns(t, count) != "3" {
		t.Fatalf("task 1's loop = %+v, the check ran %s times; want a pass in attempt 2, and three runs with task 2's", rec.State, checkRuns(t, count))
	}
	for attempt, want := range map[int]string{1: "broken=broken", 2: "broken=fixed"} {
		b, err := os.ReadFile(filepath.Join(r.Dir, "logs", "p-t001-implement-"+string(rune('0'+attempt))+"-scenarios.log"))
		if err != nil || !strings.Contains(string(b), want+"\n") {
			t.Errorf("attempt %d's scenarios check saw %q (%v); want %s, its own commit", attempt, b, err, want)
		}
	}
	ups := 0
	for _, s := range fake.Ups {
		if s.Name == "snapshot/p-t001-implement/midgard-react" {
			ups++
		}
	}
	if ups != 1 {
		t.Errorf("task 1's loop started its sandbox %d times; want once, for both attempts", ups)
	}
}

// A scenarios check whose service did not answer judged nothing: it runs again in the same attempt, and the loop
// goes on as if it had not run, with no finding and no attempt used.
func TestAScenariosCheckWhoseServiceDidNotAnswerUsesNoAttempt(t *testing.T) {
	t.Parallel()
	check, count := scenariosCheck(t, "", 1)
	plan := scenarioPlan(scenarioTask("p-T001", "repos/api", nil), scenarioTask("p-T002", "repos/web", []string{"S01"}, "p-T001"))
	r, _ := scenarioRunOf(t, check, plan, writeStep("p-t001-implement", "api.txt")+writeStep("p-t002-implement", "web.txt"), s01Feature)
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
	}
	rec := r.State.Loops["p-t002-implement"]
	if !rec.State.Passed || rec.State.Attempt != 1 || len(rec.State.Book.Records) != 0 || r.State.Attempts["p-t002-implement"] != 1 || checkRuns(t, count) != "2" {
		t.Errorf("loop %+v, implementer sessions %d, check runs %s; want a pass in attempt 1, no finding, one session and two runs",
			rec.State, r.State.Attempts["p-t002-implement"], checkRuns(t, count))
	}
	if text := ledgerText(t, r); !strings.Contains(text, `"ygg.result":"scenarios: exit status 1","ygg.note":"a service did not answer: `+serviceDown) {
		t.Errorf("the ledger does not say the service did not answer:\n%s", text)
	}
}

// With no scenario due, the rung is skipped with a note: no snapshot sandbox starts and the check does not run.
func TestWithNoScenarioDueTheRungIsSkippedWithANote(t *testing.T) {
	t.Parallel()
	check, count := scenariosCheck(t, "", 0)
	plan := scenarioPlan(scenarioTask("p-T001", "repos/api", nil), scenarioTask("p-T002", "repos/web", []string{"S01"}, "p-T001"))
	r, fake := scenarioRunOf(t, check, plan, writeStep("p-t001-implement", "api.txt")+writeStep("p-t002-implement", "web.txt"), s01Feature)
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
	}
	if got := scenarioLines(t, r, "p-t001"); len(got) != 0 {
		t.Errorf("task 1's loop ran the scenarios check: %v", got)
	}
	if slices.Contains(upNames(fake), "snapshot/p-t001-implement/midgard-react") {
		t.Errorf("task 1's loop started a snapshot sandbox: %v", upNames(fake))
	}
	if checkRuns(t, count) != "1" {
		t.Errorf("the check ran %s times; want once, in task 2's loop", checkRuns(t, count))
	}
	if text := ledgerText(t, r); !strings.Contains(text, `"ygg.node.id":"p-t001-implement","event":"check_result","ygg.attempt":1,"ygg.result":"scenarios: skipped","ygg.note":"no scenario is due"`) {
		t.Errorf("the ledger does not say task 1's scenarios rung was skipped:\n%s", text)
	}
}

// The scenarios check runs within the loop's scenarios_timeout, which the graph's scenarios-timeout sets, not the
// ladder's fixed limit, and typed. A node that sets none (a written zero is refused) takes Gungnir's default.
func TestTheScenariosCheckRunsTypedWithinItsOwnTimeout(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		set, want time.Duration
	}{{0, 15 * time.Minute}, {40 * time.Minute, 40 * time.Minute}, {2 * time.Minute, 2 * time.Minute}} {
		n := schema.Node{ID: "p-t001-implement", Kind: schema.KindLoop, Scenarios: true, ScenariosTimeout: schema.Duration(c.set)}
		spec := scenariosSpec([]string{"/opt/ygg/checks/accept-scenarios.sh"}, n)
		if spec.Name != ScenariosRung || !spec.Typed || spec.Timeout != c.want || spec.Timeout == ExecTimeout {
			t.Errorf("scenarios_timeout %s: spec = %+v; want the typed check scenarios within %s", c.set, spec, c.want)
		}
	}
}
