package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// A plan of four tasks: 1 builds the api, 2 the web leaf on it, 3 depends on 2, and 4 builds more of the
// api and depends on nothing. Task 2's implementer never writes what its check wants.
func blockedRun(t *testing.T, mode string) *run.Run {
	t.Helper()
	return blockedRunOf(t, mode, planOf(taskOf("p-T001", "repos/api", "S"), taskOf("p-T002", "repos/web", "M", "p-T001"),
		taskOf("p-T003", "repos/web", "S", "p-T002"), taskOf("p-T004", "repos/api", "S", "p-T001")))
}

// blockedRunOf is blockedRun with the plan given.
func blockedRunOf(t *testing.T, mode, plan string) *run.Run {
	t.Helper()
	return blockedRunWith(t, mode, "", plan, writeStep("p-t003-implement", "web2.txt"))
}

// blockedRunWith is blockedRunOf with lines for factory.yaml before its roles (a gate override), and with the script
// of what comes after task 2's three wasted attempts: the rest of its own steps, and then task 3's.
func blockedRunWith(t *testing.T, mode, config, plan, after string) *run.Run {
	t.Helper()
	idle := "    - result: { status: ok, summary: did nothing, output: '{\"summary\": \"done\"}' }\n"
	script := writeStep("p-t001-implement", "api.txt") + writeStep("p-t004-implement", "api2.txt") +
		"  p-t002-implement:\n" + strings.Repeat(idle, 3) + after
	return startRealms(t, realmsSetup{mode: mode, roles: config + defaultRoles, nodes: taskShape, script: withPlan(plan, "steps:\n"+script),
		realms: []realmFiles{recipeRealm("midgard-react", "0.1.0", "web.txt", "Web implementer prompt."), recipeRealm("helheim-go", "0.2.0", "api.txt", "API implementer prompt.")},
		leaves: map[string]string{"repos/api": "helheim-go", "repos/web": "midgard-react"}})
}

// escalationStop is the override of spec §7.2: a run of every mode stops at a loop that gave up.
const escalationStop = "gates: { escalation: stop }\n"

// stopsAtTaskTwo advances an unattended run whose config says escalation: stop, and checks that it stopped at the
// loop of task 2 as a run of another mode does: stopped at escalation, the gate file written, no task given up.
func stopsAtTaskTwo(t *testing.T, r *run.Run) {
	t.Helper()
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusStopped || out.Gate != "p-t002-implement" || r.State.PendingGate != gungnir.GateEscalation {
		t.Fatalf("Advance() = %+v, %v, pending %s; want a stop at the escalation of task 2's loop", out, err, r.State.PendingGate)
	}
	for _, f := range r.State.Features {
		if f.Status == schema.TaskBlocked {
			t.Errorf("task %s was given up, with a config that says a person decides", f.ID)
		}
	}
	if got := strings.Join(taskEvents(t, r), ", "); got != "task_started p-t001, task_done p-t001, task_started p-t002" {
		t.Errorf("task events = %s", got)
	}
	gate, _ := os.ReadFile(filepath.Join(r.Dir, "gates", "p-t002-implement-3.md"))
	for _, want := range []string{"Escalation at loop p-t002-implement (escalation)", "- Mode: unattended", "- Reason: attempts-exhausted",
		"ygg run reject " + r.State.ID + " p-t002-implement --reason", "ygg run approve " + r.State.ID + " p-t002-implement ["} {
		if !strings.Contains(unseen(string(gate)), want) {
			t.Errorf("the gate file lacks %q:\n%s", want, gate)
		}
	}
	text := ledgerText(t, r)
	if !strings.Contains(text, `"event":"escalation"`) || !strings.Contains(text, `"ygg.result":"stopped"`) || strings.Contains(text, `"ygg.result":"blocked"`) ||
		!strings.Contains(text, `"event":"gate_pending"`) {
		t.Errorf("the ledger lacks an escalation that is stopped, or says blocked:\n%s", text)
	}
	if !Approvable(r) || !Rejectable(r) {
		t.Error("the stop takes both an approval and a rejection, as in the other modes")
	}
}

func TestAnUnattendedRunStopsAtALoopThatGaveUpWhenTheConfigSaysEscalationStop(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	// Each task's loop has a reviewer. Task 2's work passes its check, and its reviewer holds one finding open for
	// the three attempts: a person can judge that finding, and the work can land.
	shape := strings.Replace(taskShape, "      - { id: implement, kind: loop, realm: leaf, role: implementer, input: [rejection, refusal], output: ygg.implement/v1 }\n",
		"      - { id: implement, kind: loop, realm: leaf, role: implementer, reviewers: [ { id: spec, role: reviewer, prompt: p.md, input: [task, change, open_findings, rejection], output: ygg.review/v1 } ], input: [rejection, refusal, open_findings], output: ygg.implement/v1 }\n", 1)
	if shape == taskShape {
		t.Fatal("the task shape has no loop line to give a reviewer")
	}
	clean := func(task string) string {
		return "  " + task + "-implement-spec:\n    - result: { status: ok, summary: no findings, output: '{\"findings\": []}' }\n"
	}
	idle := "    - result: { status: ok, summary: did nothing, output: '{\"summary\": \"done\"}' }\n"
	held := "    - result: { status: ok, report: [ { id: spec-1, source: spec, severity: major, location: \"web.txt:1\", claim: \"web.txt doesn't say what the task asks\", status: open } ] }\n"
	script := writeStep("p-t001-implement", "api.txt") + clean("p-t001") + writeStep("p-t002-implement", "web.txt") + idle + idle +
		"  p-t002-implement-spec:\n" + strings.Repeat(held, 3) + writeStep("p-t003-implement", "web2.txt") + clean("p-t003") +
		writeStep("p-t004-implement", "api2.txt") + clean("p-t004")
	plan := planOf(taskOf("p-T001", "repos/api", "S"), taskOf("p-T002", "repos/web", "M", "p-T001"),
		taskOf("p-T003", "repos/web", "S", "p-T002"), taskOf("p-T004", "repos/api", "S", "p-T001"))
	r := startRealms(t, realmsSetup{mode: "unattended", roles: escalationStop + defaultRoles, nodes: shape, script: withPlan(plan, "steps:\n"+script),
		realms: []realmFiles{recipeRealm("midgard-react", "0.1.0", "web.txt", "Web implementer prompt."), recipeRealm("helheim-go", "0.2.0", "api.txt", "API implementer prompt.")},
		leaves: map[string]string{"repos/api": "helheim-go", "repos/web": "midgard-react"}})
	stopsAtTaskTwo(t, r)
	if gate, _ := os.ReadFile(filepath.Join(r.Dir, "gates", "p-t002-implement-3.md")); !strings.Contains(unseen(string(gate)), "- spec-1 (major, from spec) at web.txt:1") {
		t.Errorf("the gate file lacks the open finding:\n%s", gate)
	}
	if err := Approve(ctx, r, "p-t002-implement", Note(r, "p-t002-implement", "the finding is a matter of taste")); err != nil {
		t.Fatal(err)
	}
	out, err := Advance(ctx, r)
	if err != nil || out.Status != run.StatusDone {
		t.Fatalf("after the approval Advance() = %+v, %v; want the run done", out, err)
	}
	for _, f := range r.State.Features {
		if f.Status != schema.TaskDone {
			t.Errorf("task %s is %s, want done: the approval lets the work go on, and its dependents with it", f.ID, f.Status)
		}
	}
	if got := r.State.Summaries["p-t002-implement"]; !strings.Contains(got, "accepted by the operator after 3 attempt(s), with 1 finding(s) open") {
		t.Errorf("summary of task 2's loop = %q", got)
	}
	web, _ := r.Leaf("repos/web")
	if body, err := web.Git(ctx, "show", "main:web.txt"); err != nil || body != "done" {
		t.Errorf("task 2's work did not land: %q, %v", body, err)
	}
	if text := ledgerText(t, r); !strings.Contains(text, `"event":"gate_approved"`) || !strings.Contains(text, "a matter of taste") ||
		!strings.Contains(text, `"ygg.result":"done"`) || strings.Contains(text, `"event":"task_blocked"`) {
		t.Errorf("the ledger lacks the approval or the plain done, or gives a task up:\n%s", text)
	}
}

func TestARejectionAtThatStopGivesTheLoopItsAttemptsAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	plan := planOf(taskOf("p-T001", "repos/api", "S"), taskOf("p-T002", "repos/web", "M", "p-T001"),
		taskOf("p-T003", "repos/web", "S", "p-T002"), taskOf("p-T004", "repos/api", "S", "p-T001"))
	// Task 2's fourth attempt, the first the rejection allows, writes what its check wants.
	fourth := "    - actions: [ { write: { path: web.txt, content: \"done\\n\" } } ]\n      result: { status: ok, summary: wrote web.txt, output: '{\"summary\": \"wrote web.txt\"}' }\n"
	r := blockedRunWith(t, "unattended", escalationStop, plan, fourth+writeStep("p-t003-implement", "web2.txt"))
	stopsAtTaskTwo(t, r)
	if err := Reject(ctx, r, "p-t002-implement", Reason("The check wants the file web.txt.")); err != nil {
		t.Fatal(err)
	}
	out, err := Advance(ctx, r)
	if err != nil || out.Status != run.StatusDone {
		t.Fatalf("after the rejection Advance() = %+v, %v; want the run done", out, err)
	}
	for _, f := range r.State.Features {
		if f.Status != schema.TaskDone {
			t.Errorf("task %s is %s, want done", f.ID, f.Status)
		}
	}
	if got := promptOf(t, r, "p-t002-implement-4"); !strings.Contains(got, "## Input: rejection") || !strings.Contains(got, "The check wants the file web.txt.") {
		t.Errorf("the fourth attempt was not told the reason:\n%s", got)
	}
	web, _ := r.Leaf("repos/web")
	if body, err := web.Git(ctx, "show", "main:web.txt"); err != nil || body != "done" {
		t.Errorf("task 2's work did not land: %q, %v", body, err)
	}
}

func TestWithoutThatLineAnUnattendedRunGivesTheTaskUpWhateverElseItsGatesSay(t *testing.T) {
	t.Parallel()
	// Another gate's override is not this one: the task is given up and the run goes on, as before.
	r := blockedRunWith(t, "unattended", "gates: { feature: stop }\n", planOf(taskOf("p-T001", "repos/api", "S"), taskOf("p-T002", "repos/web", "M", "p-T001"),
		taskOf("p-T003", "repos/web", "S", "p-T002")), writeStep("p-t003-implement", "web2.txt"))
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusStopped || out.Gate != "p-t001-feature-gate" {
		t.Fatalf("Advance() = %+v, %v; want the stop the config asks for, at task 1's feature gate", out, err)
	}
	if err := Approve(context.Background(), r, out.Gate, Note(r, out.Gate, "")); err != nil {
		t.Fatal(err)
	}
	if out, err = Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want the run done, with task 2 given up", out, err)
	}
	if r.State.Features[1].Status != schema.TaskBlocked || r.State.Features[2].Status != schema.TaskBlocked {
		t.Errorf("tasks = %+v; want tasks 2 and 3 blocked", r.State.Features)
	}
	if text := ledgerText(t, r); !strings.Contains(text, `"event":"escalation"`) || !strings.Contains(text, `"ygg.result":"blocked"`) {
		t.Errorf("the ledger lacks an escalation that is blocked:\n%s", text)
	}
}

func TestAnUnattendedRunGivesUpATaskWhoseLoopGaveUpAndGoesOnWithTheRest(t *testing.T) {
	t.Parallel()
	r := blockedRun(t, "unattended")
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want the run done, with a task given up", out, err)
	}
	status := map[string]schema.TaskStatus{}
	for _, f := range r.State.Features {
		status[f.ID] = f.Status
	}
	want := map[string]schema.TaskStatus{"p-T001": schema.TaskDone, "p-T002": schema.TaskBlocked, "p-T003": schema.TaskBlocked, "p-T004": schema.TaskDone}
	for id, st := range want {
		if status[id] != st {
			t.Errorf("task %s is %s, want %s (all: %v)", id, status[id], st, status)
		}
	}
	if why := r.State.Features[1].Why; !strings.Contains(why, "attempts-exhausted") || !strings.Contains(why, "refs/ygg/"+r.State.ID+"/blocked/p-t002") {
		t.Errorf("task 2's reason = %q", why)
	}
	if why := r.State.Features[2].Why; !strings.Contains(why, "depends on p-T002, which is blocked") {
		t.Errorf("task 3's reason = %q", why)
	}
	if r.State.Attempts["p-t003-implement"] != 0 {
		t.Error("a task that depends on a blocked task was started")
	}
	if got := strings.Join(taskEvents(t, r), ", "); got != "task_started p-t001, task_done p-t001, task_started p-t002, task_blocked p-t002, task_blocked p-t003, task_started p-t004, task_done p-t004" {
		t.Errorf("task events = %s", got)
	}
	web, _ := r.Leaf("repos/web")
	main, _ := web.Rev(context.Background(), "main")
	if head, _ := web.Head(context.Background()); head != main || r.State.Leaves["repos/web"].Checkpoint != main {
		t.Errorf("repos/web is at %s with checkpoint %s, want main %s: the blocked task's work is not left on the run's branch", head, r.State.Leaves["repos/web"].Checkpoint, main)
	}
	if kept, err := web.Git(context.Background(), "rev-parse", "refs/ygg/"+r.State.ID+"/blocked/p-t002"); err != nil || kept == "" {
		t.Errorf("the blocked task's work is not kept on a ref: %q, %v", kept, err)
	}
	api, _ := r.Leaf("repos/api")
	if body, err := api.Git(context.Background(), "show", "main:api2.txt"); err != nil || body != "done" {
		t.Errorf("the task that doesn't depend on the blocked one did not land: %q, %v", body, err)
	}
	f, err := schema.LoadFeatures(filepath.Join(r.Project, ".factory", "features.json"))
	if err != nil || f.Tasks[1].Status != schema.TaskBlocked || f.Tasks[1].Why == "" {
		t.Errorf("features.json = %+v, %v", f, err)
	}
	text := ledgerText(t, r)
	if !strings.Contains(text, `"ygg.result":"done, with 2 task(s) blocked: p-T002, p-T003"`) || !strings.Contains(text, `"ygg.result":"blocked"`) {
		t.Errorf("the ledger doesn't list the blocked tasks:\n%s", text)
	}
}

func TestOtherModesStopAtTheLoopThatGaveUp(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"step-by-step", "key-points"} {
		r := blockedRun(t, mode)
		if mode == "step-by-step" {
			// every task's feature gate stops in this mode: approve them as they come
			for {
				out, err := Advance(context.Background(), r)
				if err != nil {
					t.Fatal(err)
				}
				if out.Status == run.StatusStopped && strings.HasSuffix(out.Gate, "feature-gate") {
					if err := Approve(context.Background(), r, out.Gate, Note(r, out.Gate, "")); err != nil {
						t.Fatal(err)
					}
					continue
				}
				if out.Status != run.StatusStopped || out.Gate != "p-t002-implement" || r.State.PendingGate != "escalation" {
					t.Errorf("%s: Advance() = %+v, pending %s; want a stop at the escalation of task 2's loop", mode, out, r.State.PendingGate)
				}
				break
			}
			continue
		}
		out, err := Advance(context.Background(), r)
		if err != nil || out.Status != run.StatusStopped || out.Gate != "p-t002-implement" || r.State.PendingGate != "escalation" {
			t.Errorf("%s: Advance() = %+v, %v; want a stop at the escalation of task 2's loop", mode, out, err)
		}
		if r.State.Features[1].Status == schema.TaskBlocked {
			t.Errorf("%s: a task was given up with an operator there to decide", mode)
		}
	}
}

func TestATaskDoneJustBeforeTasksThatAreSkippedIsStillDone(t *testing.T) {
	t.Parallel()
	// T3 is the last task that runs: T4 comes after it and depends on the blocked T2, so the walk skips it.
	r := blockedRunOf(t, "unattended", planOf(taskOf("p-T001", "repos/api", "S"), taskOf("p-T002", "repos/web", "M", "p-T001"), taskOf("p-T003", "repos/api", "S", "p-T001"), taskOf("p-T004", "repos/web", "S", "p-T002")))
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	got := map[string]schema.TaskStatus{}
	for _, f := range r.State.Features {
		got[f.ID] = f.Status
	}
	if got["p-T003"] != schema.TaskDone || got["p-T004"] != schema.TaskBlocked || got["p-T002"] != schema.TaskBlocked || got["p-T001"] != schema.TaskDone {
		t.Errorf("statuses = %v", got)
	}
}

func TestATaskBlockedAfterItsMergeLandedPutsTheLeafsMainBackToWhereTheTaskFoundIt(t *testing.T) {
	t.Parallel()
	// The task's work passes its loop and lands on the leaf's main; the pointer's acceptance refuses it and
	// sends it back, and the loop then gives up. Its work must not stay on main for a later task to build on.
	shape := strings.Replace(taskShape, "realm: leaf, role: implementer, input:", "realm: leaf, role: implementer, attempts: 2, input:", 1)
	shape = strings.Replace(shape, "      - { id: move, kind: pointer, realm: leaf }\n", "      - { id: move, kind: pointer, realm: leaf, acceptance: [accept], back_to: implement }\n", 1)
	lead := recipeRealm("midgard-react", "0.1.0", "web.txt", "Web implementer prompt.")
	lead.pack = strings.Replace(lead.pack, "checks:\n", "checks:\n  accept: [sh, -c, \"test -f repos/web/never.txt\"]\n", 1)
	script := "steps:\n  p-t001-implement:\n" +
		"    - actions: [ { write: { path: web.txt, content: \"done\\n\" } } ]\n      result: { status: ok, summary: wrote web.txt, output: '{\"summary\": \"done\"}' }\n" +
		"    - actions: [ { remove: web.txt } ]\n      result: { status: ok, summary: removed web.txt, output: '{\"summary\": \"done\"}' }\n" +
		"    - result: { status: ok, summary: did nothing, output: '{\"summary\": \"done\"}' }\n    - result: { status: ok, summary: did nothing, output: '{\"summary\": \"done\"}' }\n"
	r := startRealms(t, realmsSetup{mode: "unattended", nodes: shape, script: withPlan(planOf(taskOf("p-T001", "repos/web", "S")), script), realms: []realmFiles{lead},
		leaves: map[string]string{"repos/web": "midgard-react"}})
	ctx := context.Background()
	out, err := Advance(ctx, r)
	if err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want the run done, with the task given up", out, err)
	}
	if r.State.Returns["p-t001-move"] != 1 || r.State.Features[0].Status != schema.TaskBlocked {
		t.Fatalf("returns %d, task %s; want the pointer's refusal sent back once and the task blocked", r.State.Returns["p-t001-move"], r.State.Features[0].Status)
	}
	// The leaf joined the run with the plan, at its main then, and the task is the first in it.
	web, _ := r.Leaf("repos/web")
	before := r.State.Leaves["repos/web"].Base
	if main, _ := web.Rev(ctx, "main"); main != before {
		t.Errorf("repos/web's main is at %s, want %s, where it was before the task: the work the pointer refused is still on main", main, before)
	}
	if head, _ := web.Head(ctx); head != before || r.State.Leaves["repos/web"].Checkpoint != before {
		t.Errorf("repos/web is at %s with checkpoint %s, want %s", head, r.State.Leaves["repos/web"].Checkpoint, before)
	}
	if _, err := web.Git(ctx, "show", "main:web.txt"); err == nil {
		t.Error("main holds web.txt, which the pointer refused")
	}
	ref := "refs/ygg/" + r.State.ID + "/blocked/p-t001"
	if landed, err := web.Git(ctx, "log", "--format=%H", "-1", ref, "--", "web.txt"); err != nil || landed == "" {
		t.Errorf("the work the task landed is not kept on %s: %q, %v", ref, landed, err)
	}
}
