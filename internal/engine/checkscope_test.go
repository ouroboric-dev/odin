package engine

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
)

// fullLoopShape is a task shape whose foreach-body loop may carry a full: setting, the only form the
// schema allows one in. full "" leaves the setting off.
func fullLoopShape(full string) string {
	loop := "      - { id: implement, kind: loop, realm: leaf, role: implementer, input: [task, rejection, refusal, open_findings, check_results], output: ygg.implement/v1, attempts: 3"
	if full != "" {
		loop += ", full: " + full
	}
	loop += " }\n"
	return "  - { id: plan, kind: agent, role: planner, prompt: p.md, scratch: true, input: [rejection, refusal], output: ygg.plan/v1 }\n" +
		"  - { id: ready, kind: tasks, from: plan }\n" +
		"  - id: tasks\n    kind: foreach\n    over: tasks\n    nodes:\n" + loop
}

func startFullLoop(t *testing.T, full, script string) (*run.Run, *sandboxfake.Sandbox) {
	t.Helper()
	return startFullLoopCheck(t, full, typedCheck(t, "unit", []string{"TestBuild"}, nil), script)
}

func startFullLoopCheck(t *testing.T, full, check, script string) (*run.Run, *sandboxfake.Sandbox) {
	t.Helper()
	fake := &sandboxfake.Sandbox{}
	realm := realmFiles{name: "test", version: "0.1.0",
		pack: "checks:\n" + check +
			"leaf:\n  description: the app leaf\n  template: templates/leaf\n  first_commit: [LICENSE]\n  implementer: prompts/implementer.md\n  checks: [unit]\n",
		files: map[string]string{"templates/leaf/LICENSE": "licence\n", "templates/leaf/AGENTS.md": "rules\n",
			"prompts/implementer.md": "Implementer prompt.\n", "p.md": "Graph prompt.\n"}}
	realm.pack += sandboxLeaves[strings.Index(sandboxLeaves, "sandbox:\n"):]
	r := startRealms(t, realmsSetup{mode: "unattended", nodes: fullLoopShape(full),
		script: withPlan(planOf(taskOf("p-T001", "repos/app", "S")), "steps:\n"+script),
		realms: []realmFiles{realm}, leaves: map[string]string{"repos/app": "test"}, sandbox: fake})
	return r, fake
}

// scopedOnlyCheck passes when build.txt says done and YGG_CHECK_SCOPE is set, and fails in full form.
func scopedOnlyCheck(t *testing.T) string {
	t.Helper()
	pass, err := json.Marshal(schema.CheckResult{Check: "unit", Passed: true, DurationMS: 1, PassedTests: []string{"TestBuild"}})
	if err != nil {
		t.Fatal(err)
	}
	fail, err := json.Marshal(schema.CheckResult{Check: "unit", Passed: false, ExitCode: 1, DurationMS: 1, Failures: []schema.CheckFailure{{Kind: "other", Message: "fails only in full form"}}})
	if err != nil {
		t.Fatal(err)
	}
	script := `if grep -q done build.txt && [ -n "${YGG_CHECK_SCOPE:-}" ]; then printf '%s' '` + string(pass) + `' > "$YGG_CHECK_RESULT"; else printf '%s' '` + string(fail) + `' > "$YGG_CHECK_RESULT"; exit 1; fi`
	return "  unit: [sh, -c, '" + strings.ReplaceAll(script, "'", "''") + "']\n"
}

func implementStep(content string) string {
	return "  p-t001-implement:\n    - actions: [ " + write("build.txt", content) + " ]\n      result: { status: ok, output: '{\"summary\": \"done\"}' }\n"
}

// checkScopes returns, for each run of the typed unit check through the fake sandbox, the value of
// YGG_CHECK_SCOPE in its environment and whether the variable was present.
func checkScopes(fake *sandboxfake.Sandbox) [][2]any {
	var got [][2]any
	for _, c := range fake.Execs {
		if len(c.Argv) < 3 || c.Argv[0] != "sh" || c.Argv[1] != "-c" || !strings.Contains(c.Argv[2], "YGG_CHECK_RESULT") {
			continue
		}
		v, ok := c.Env["YGG_CHECK_SCOPE"]
		got = append(got, [2]any{v, ok})
	}
	return got
}

func wantCheckScopes(t *testing.T, fake *sandboxfake.Sandbox, want [][2]any) {
	t.Helper()
	got := checkScopes(fake)
	if len(got) != len(want) {
		t.Fatalf("unit check environments = %v; want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("unit check %d environment = %v; want %v", i, got[i], want[i])
		}
	}
}

func wantRecordForm(t *testing.T, r *run.Run, want string) {
	t.Helper()
	checked := r.State.Leaves["repos/app"].Checked
	if len(checked) != 1 || checked[0].Check != "unit" || checked[0].Form != want {
		t.Errorf("records = %+v; want one unit record with form %q", checked, want)
	}
}

func checkResultNotes(t *testing.T, r *run.Run) []string {
	t.Helper()
	var notes []string
	for _, ln := range strings.Split(ledgerText(t, r), "\n") {
		var raw map[string]any
		if json.Unmarshal([]byte(ln), &raw) == nil && raw["event"] == "check_result" {
			notes = append(notes, asString(raw["ygg.note"]))
		}
	}
	return notes
}

func TestALoopWithAFullSettingRunsScopedAndRecordsScoped(t *testing.T) {
	t.Parallel()
	r, fake := startFullLoop(t, schema.FullLast, implementStep("done"))
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want done", out, err)
	}
	wantCheckScopes(t, fake, [][2]any{{"changed", true}})
	wantRecordForm(t, r, run.FormScoped)
	notes := checkResultNotes(t, r)
	if len(notes) != 1 || notes[0] != "form: scoped" {
		t.Errorf("check_result notes = %q; want [\"form: scoped\"]", notes)
	}
}

func TestALoopWithFullTaskRunsScopedEveryAttempt(t *testing.T) {
	t.Parallel()
	script := "  p-t001-implement:\n" +
		"    - actions: [ " + write("build.txt", "still pending") + " ]\n      result: { status: ok, output: '{\"summary\": \"done\"}' }\n" +
		"    - actions: [ " + write("build.txt", "done") + " ]\n      result: { status: ok, output: '{\"summary\": \"done\"}' }\n"
	r, fake := startFullLoop(t, schema.FullTask, script)
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want done", out, err)
	}
	wantCheckScopes(t, fake, [][2]any{{"changed", true}, {"changed", true}, {"", false}})
	wantRecordForm(t, r, run.FormFull)
	notes := checkResultNotes(t, r)
	if len(notes) != 3 || notes[0] != "form: scoped" || notes[1] != "form: scoped" || notes[2] != "form: full" {
		t.Errorf("check_result notes = %q; want scoped, scoped, full", notes)
	}
}

func TestAFullTaskLoopRunsOneFullRunAfterItsFirstPassingAttempt(t *testing.T) {
	t.Parallel()
	script := "  p-t001-implement:\n" +
		"    - actions: [ " + write("build.txt", "still pending") + " ]\n      result: { status: ok, output: '{\"summary\": \"done\"}' }\n" +
		"    - actions: [ " + write("build.txt", "done") + " ]\n      result: { status: ok, output: '{\"summary\": \"done\"}' }\n"
	r, fake := startFullLoop(t, schema.FullTask, script)
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want done", out, err)
	}
	wantCheckScopes(t, fake, [][2]any{{"changed", true}, {"changed", true}, {"", false}})
	wantRecordForm(t, r, run.FormFull)
	notes := checkResultNotes(t, r)
	if len(notes) != 3 || notes[0] != "form: scoped" || notes[1] != "form: scoped" || notes[2] != "form: full" {
		t.Errorf("check_result notes = %q; want scoped, scoped, full", notes)
	}
	if rec := r.State.Loops["p-t001-implement"]; rec == nil || !slices.Contains(rec.FullRan, "unit") {
		t.Errorf("loop record FullRan = %+v; want unit", rec)
	}
}

func TestAFullTaskLoopRunsNoSecondFullRunOnALaterAttempt(t *testing.T) {
	t.Parallel()
	script := "  p-t001-implement:\n" +
		"    - actions: [ " + write("build.txt", "done") + " ]\n      result: { status: ok, output: '{\"summary\": \"done\"}' }\n" +
		"    - actions: [ " + write("build.txt", "done") + " ]\n      result: { status: ok, output: '{\"summary\": \"done\"}' }\n"
	r, fake := startFullLoopCheck(t, schema.FullTask, scopedOnlyCheck(t), script)
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want done", out, err)
	}
	wantCheckScopes(t, fake, [][2]any{{"changed", true}, {"", false}, {"changed", true}})
	wantRecordForm(t, r, run.FormScoped)
}

func TestAFullTaskLoopFullRunFailureFailsTheAttemptAndKeepsNoFullRecord(t *testing.T) {
	t.Parallel()
	script := "  p-t001-implement:\n" +
		"    - actions: [ " + write("build.txt", "done") + " ]\n      result: { status: ok, output: '{\"summary\": \"done\"}' }\n" +
		"    - actions: [ " + write("build.txt", "done") + " ]\n      result: { status: ok, output: '{\"summary\": \"done\"}' }\n"
	r, fake := startFullLoopCheck(t, schema.FullTask, scopedOnlyCheck(t), script)
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want done", out, err)
	}
	wantCheckScopes(t, fake, [][2]any{{"changed", true}, {"", false}, {"changed", true}})
	for _, c := range r.State.Leaves["repos/app"].Checked {
		if c.Form == run.FormFull {
			t.Errorf("records = %+v; want no full record", r.State.Leaves["repos/app"].Checked)
		}
	}
	notes := checkResultNotes(t, r)
	if len(notes) != 3 || notes[1] != "form: full" {
		t.Errorf("check_result notes = %q; want second note form: full", notes)
	}
	second := promptOf(t, r, "p-t001-implement-2")
	if !strings.Contains(second, "fails only in full form") || !strings.Contains(second, "logs/p-t001-implement-1-unit-full.log:1") {
		t.Errorf("second attempt was not told the full run's finding:\n%s", second)
	}
}

func TestALoopWithNoFullSettingRunsFullAndRecordsFull(t *testing.T) {
	t.Parallel()
	r, fake := startFullLoop(t, "", implementStep("done"))
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want done", out, err)
	}
	wantCheckScopes(t, fake, [][2]any{{"", false}})
	wantRecordForm(t, r, run.FormFull)
	notes := checkResultNotes(t, r)
	if len(notes) != 1 || notes[0] != "form: full" {
		t.Errorf("check_result notes = %q; want [\"form: full\"]", notes)
	}
}
