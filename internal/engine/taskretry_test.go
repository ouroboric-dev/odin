package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// A given-up task is taken up again (change given-up-tasks, spec §7.3): ygg run retry puts the task, and the tasks
// blocked only because of it, back to "to do", and the run builds them in the plan's order.

const idleStep = "    - result: { status: ok, summary: did nothing, output: '{\"summary\": \"done\"}' }\n"

// givenUpFirst is a plan of "Example Studio" in two leaves: task 1 is the first of the web leaf and its implementer
// writes nothing three times, tasks 2 and 3 build on it, and task 4 builds the api and depends on nothing. The fourth
// session of task 1 writes what its check wants.
func givenUpFirst(t *testing.T) *run.Run {
	t.Helper()
	plan := planOf(taskOf("p-T001", "repos/web", "M"), taskOf("p-T002", "repos/web", "S", "p-T001"),
		taskOf("p-T003", "repos/web", "S", "p-T002"), taskOf("p-T004", "repos/api", "S"))
	script := "  p-t001-implement:\n" + strings.Repeat(idleStep, 3) +
		"    - actions: [ { write: { path: web.txt, content: \"done\\n\" } } ]\n      result: { status: ok, summary: wrote web.txt, output: '{\"summary\": \"wrote web.txt\"}' }\n" +
		writeStep("p-t002-implement", "web2.txt") + writeStep("p-t003-implement", "web3.txt") + writeStep("p-t004-implement", "api.txt")
	return startRealms(t, realmsSetup{mode: "unattended", nodes: taskShape, script: withPlan(plan, "steps:\n"+script),
		realms: []realmFiles{recipeRealm("midgard-react", "0.1.0", "web.txt", "Web implementer prompt."), recipeRealm("helheim-go", "0.2.0", "api.txt", "API implementer prompt.")},
		leaves: map[string]string{"repos/api": "helheim-go", "repos/web": "midgard-react"}})
}

// reopenForRetry closes the run and opens it again as ygg run retry does.
func reopenForRetry(t *testing.T, r *run.Run) *run.Run {
	t.Helper()
	id, project := r.State.ID, r.Project
	r.Close()
	r2, err := run.OpenForRetry(context.Background(), project, id, "")
	if err != nil {
		t.Fatalf("OpenForRetry() = %v", err)
	}
	t.Cleanup(func() { r2.Close() })
	return r2
}

func statuses(r *run.Run) map[string]schema.TaskStatus {
	out := map[string]schema.TaskStatus{}
	for _, f := range r.State.Features {
		out[f.ID] = f.Status
	}
	return out
}

func wantStatuses(t *testing.T, r *run.Run, when string, want map[string]schema.TaskStatus) {
	t.Helper()
	got := statuses(r)
	for id, st := range want {
		if got[id] != st {
			t.Errorf("%s: task %s is %s, want %s (all: %v)", when, id, got[id], st, got)
		}
	}
}

// eventsNamed are the ledger's lines with the name.
func eventsNamed(t *testing.T, r *run.Run, name gungnir.EventName) []gungnir.Event {
	t.Helper()
	var out []gungnir.Event
	for _, line := range strings.Split(strings.TrimSpace(ledgerText(t, r)), "\n") {
		var e gungnir.Event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatal(err)
		}
		if e.Name == name {
			out = append(out, e)
		}
	}
	return out
}

func TestARetryBuildsTheGivenUpTaskAndTheTasksBlockedOnlyBecauseOfItAndNoDoneTaskAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r := givenUpFirst(t)
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want the run done, with task 1 given up", out, err)
	}
	wantStatuses(t, r, "before the retry", map[string]schema.TaskStatus{"p-T001": schema.TaskBlocked, "p-T002": schema.TaskBlocked, "p-T003": schema.TaskBlocked, "p-T004": schema.TaskDone})
	web, _ := r.Leaf("repos/web")
	ref := "refs/ygg/" + r.State.ID + "/blocked/p-t001"
	kept, err := web.Git(ctx, "rev-parse", ref)
	if err != nil || kept == "" {
		t.Fatalf("the given-up work is not on %s: %q, %v", ref, kept, err)
	}
	main, _ := web.Rev(ctx, "main")
	before := len(taskEvents(t, r))

	r = reopenForRetry(t, r)
	const reason = "The realm's rule wins: write web.txt."
	todo, _, err := Retry(ctx, r, "p-T001", reason)
	if err != nil {
		t.Fatalf("Retry() = %v", err)
	}
	if got := strings.Join(todo, " "); got != "p-T001 p-T002 p-T003" {
		t.Errorf("Retry() made %q to do, want the task and the two blocked only because of it, in the plan's order", got)
	}
	wantStatuses(t, r, "after the retry", map[string]schema.TaskStatus{"p-T001": schema.TaskTodo, "p-T002": schema.TaskTodo, "p-T003": schema.TaskTodo, "p-T004": schema.TaskDone})
	for _, f := range r.State.Features {
		if f.Status == schema.TaskTodo && f.Why != "" {
			t.Errorf("task %s is to do and still says why it was blocked: %q", f.ID, f.Why)
		}
	}
	feats, err := schema.LoadFeatures(filepath.Join(r.Project, ".factory", "features.json"))
	if err != nil || feats.Tasks[0].Status != schema.TaskTodo || feats.Tasks[2].Status != schema.TaskTodo {
		t.Errorf("features.json = %+v, %v; want the three tasks to do", feats, err)
	}
	retried := eventsNamed(t, r, gungnir.EventTaskRetried)
	if len(retried) != 1 || retried[0].Task != "p-t001" || retried[0].Note != reason || retried[0].Result != "p-T001 p-T002 p-T003" {
		t.Errorf("task_retried = %+v; want one line with the task, the reason and the tasks that became to do", retried)
	}

	out, err := Advance(ctx, r)
	if err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() after the retry = %+v, %v; want the run done", out, err)
	}
	wantStatuses(t, r, "after the run went on", map[string]schema.TaskStatus{"p-T001": schema.TaskDone, "p-T002": schema.TaskDone, "p-T003": schema.TaskDone, "p-T004": schema.TaskDone})
	if got := strings.Join(taskEvents(t, r)[before:], ", "); got != "task_retried p-t001, task_started p-t001, task_done p-t001, task_started p-t002, task_done p-t002, task_started p-t003, task_done p-t003" {
		t.Errorf("task events after the retry = %s; want the three built in the plan's order, and task 4 not again", got)
	}
	if n := r.State.Attempts["p-t004-implement"]; n != 1 {
		t.Errorf("the done task had %d session(s), want 1: a done task is not built again", n)
	}
	if n := r.State.Attempts["p-t004-land"]; n != 1 {
		t.Errorf("the done task landed %d time(s), want 1", n)
	}
	prompt := promptOf(t, r, "p-t001-implement-4")
	if !strings.Contains(prompt, reason) {
		t.Errorf("the implementer's prompt after the retry lacks the reason:\n%s", prompt)
	}
	if strings.Contains(prompt, "check-unit") {
		t.Errorf("the implementer's prompt after the retry holds a finding of the given-up attempts; the loop starts with none open:\n%s", prompt)
	}
	loop := r.State.Loops["p-t001-implement"]
	if !loop.State.Passed || loop.State.Attempt != 4 || loop.State.Limit != 6 || len(loop.State.Book.All()) != 0 {
		t.Errorf("task 1's loop = %+v; want it passed in attempt 4 of 6, its attempts given again, with no finding", loop.State)
	}
	if loop.Base != main {
		t.Errorf("the new attempt started from %s, want the leaf's main %s", loop.Base, main)
	}
	if now, err := web.Git(ctx, "rev-parse", ref); err != nil || now != kept {
		t.Errorf("%s = %q, %v; want it left as it was, at %s", ref, now, err, kept)
	}
	for _, f := range []string{"web.txt", "web2.txt", "web3.txt"} {
		if body, err := web.Git(ctx, "show", "main:"+f); err != nil || body != "done" {
			t.Errorf("main:%s = %q, %v; want the retried tasks landed", f, body, err)
		}
	}
	if _, ok := r.State.Reasons["p-t001-implement"]; ok {
		t.Error("the reason is still kept after the loop passed")
	}
	for _, d := range r.State.Decisions {
		if strings.Contains(d.Gate+noteOf(d.Decisions), "realm's rule") {
			t.Errorf("the reason of a retry was kept as an owner decision: %+v", d)
		}
	}
	finished := eventsNamed(t, r, gungnir.EventRunFinished)
	if len(finished) != 2 || finished[1].Result != "done" {
		t.Errorf("run_finished lines = %+v; want a second one that says done", finished)
	}
}

func TestARetryLeavesBlockedATaskThatAlsoDependsOnAnotherBlockedTask(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	// Tasks 1 (web) and 2 (api) are both given up. Task 3 builds on both, task 4 on task 1 only.
	plan := planOf(taskOf("p-T001", "repos/web", "M"), taskOf("p-T002", "repos/api", "M"),
		taskOf("p-T003", "repos/web", "S", "p-T001", "p-T002"), taskOf("p-T004", "repos/web", "S", "p-T001"))
	script := "  p-t001-implement:\n" + strings.Repeat(idleStep, 3) +
		"    - actions: [ { write: { path: web.txt, content: \"done\\n\" } } ]\n      result: { status: ok, summary: wrote web.txt, output: '{\"summary\": \"wrote web.txt\"}' }\n" +
		"  p-t002-implement:\n" + strings.Repeat(idleStep, 3) + writeStep("p-t003-implement", "web3.txt") + writeStep("p-t004-implement", "web4.txt")
	r := startRealms(t, realmsSetup{mode: "unattended", nodes: taskShape, script: withPlan(plan, "steps:\n"+script),
		realms: []realmFiles{recipeRealm("midgard-react", "0.1.0", "web.txt", "Web implementer prompt."), recipeRealm("helheim-go", "0.2.0", "api.txt", "API implementer prompt.")},
		leaves: map[string]string{"repos/api": "helheim-go", "repos/web": "midgard-react"}})
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	r = reopenForRetry(t, r)
	todo, _, err := Retry(ctx, r, "p-T001", "")
	if err != nil {
		t.Fatalf("Retry() = %v", err)
	}
	if got := strings.Join(todo, " "); got != "p-T001 p-T004" {
		t.Errorf("Retry() made %q to do, want p-T001 and p-T004: p-T003 also depends on p-T002, which is still blocked", got)
	}
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() after the retry = %+v, %v", out, err)
	}
	wantStatuses(t, r, "after the run went on", map[string]schema.TaskStatus{"p-T001": schema.TaskDone, "p-T002": schema.TaskBlocked, "p-T003": schema.TaskBlocked, "p-T004": schema.TaskDone})
	if why := r.State.Features[2].Why; !strings.Contains(why, "p-T002") {
		t.Errorf("task 3's reason = %q; want it to name p-T002, the task that still blocks it", why)
	}
	if got := strings.Join(promptLacking(t, r, "p-t001-implement-4", "A person sent the last attempt back"), ""); got != "" {
		t.Errorf("a retry with no reason gave the implementer a rejection:\n%s", got)
	}
	if n := r.State.Attempts["p-t003-implement"]; n != 0 {
		t.Errorf("task 3 had %d session(s); it is still blocked", n)
	}
}

// promptLacking returns the prompt of the session stem when it holds text, and nothing when it does not.
func promptLacking(t *testing.T, r *run.Run, stem, text string) []string {
	t.Helper()
	if p := promptOf(t, r, stem); strings.Contains(p, text) {
		return []string{p}
	}
	return nil
}

func TestARetryIsRefusedAndChangesNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r := givenUpFirst(t)
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	r = reopenForRetry(t, r)
	ledgerBefore := ledgerText(t, r)
	stateBefore, _ := os.ReadFile(filepath.Join(r.Dir, "run.json"))
	for _, c := range []struct {
		name, task, reason string
		want               []string
	}{
		{"a task that is done", "p-T004", "", []string{"p-T004", "done", "not blocked"}},
		{"a task blocked only because of another", "p-T002", "", []string{"p-T002", "depends on p-T001", "ygg run retry " + r.State.ID + " p-T001"}},
		{"a task two steps down the chain", "p-T003", "", []string{"p-T003", "depends on p-T002", "ygg run retry " + r.State.ID + " p-T001"}},
		{"a task the plan lacks", "p-T009", "", []string{"p-T009", "no task", "p-T001"}},
		{"a reason too long for a decisions file", "p-T001", strings.Repeat("x", 5000), []string{"reason"}},
	} {
		_, _, err := Retry(ctx, r, c.task, c.reason)
		if err == nil {
			t.Fatalf("%s: Retry() = nil, want a refusal", c.name)
		}
		for _, w := range c.want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%s: the refusal %q lacks %q", c.name, err, w)
			}
		}
	}
	if got := ledgerText(t, r); got != ledgerBefore {
		t.Errorf("a refused retry wrote to the ledger:\n%s", strings.TrimPrefix(got, ledgerBefore))
	}
	if stateNow, _ := os.ReadFile(filepath.Join(r.Dir, "run.json")); string(stateNow) != string(stateBefore) {
		t.Error("a refused retry changed run.json")
	}
	wantStatuses(t, r, "after the refusals", map[string]schema.TaskStatus{"p-T001": schema.TaskBlocked, "p-T002": schema.TaskBlocked, "p-T003": schema.TaskBlocked, "p-T004": schema.TaskDone})
}

func TestARetryOfARunThatWaitsAtAnApprovalPointKeepsTheStopAndBuildsTheTaskAfterTheOneInHand(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	// Task 1 (web) is given up. Task 2 (api) lands, and its session uses the run's tokens, so task 3 (api) stops at
	// the hard approval point budget-cap before its first session. Task 4 (web) builds on task 1.
	plan := planOf(taskOf("p-T001", "repos/web", "M"), taskOf("p-T002", "repos/api", "S"),
		taskOf("p-T003", "repos/api", "S", "p-T002"), taskOf("p-T004", "repos/web", "S", "p-T001"))
	script := "  p-t001-implement:\n" + strings.Repeat(idleStep, 3) +
		"    - actions: [ { write: { path: web.txt, content: \"done\\n\" } } ]\n      result: { status: ok, summary: wrote web.txt, output: '{\"summary\": \"wrote web.txt\"}' }\n" +
		"  p-t002-implement:\n    - actions: [ { write: { path: api.txt, content: \"done\\n\" } } ]\n      result: { status: ok, summary: wrote api.txt, usage: { in: 100, out: 10, turns: 2 }, output: '{\"summary\": \"done\"}' }\n" +
		writeStep("p-t003-implement", "api3.txt") + writeStep("p-t004-implement", "web4.txt")
	r := startRealms(t, realmsSetup{mode: "unattended", nodes: taskShape, script: withPlan(plan, "steps:\n"+script), budget: caps(110, 1000, 200000, 2000),
		realms: []realmFiles{recipeRealm("midgard-react", "0.1.0", "web.txt", "Web implementer prompt."), recipeRealm("helheim-go", "0.2.0", "api.txt", "API implementer prompt.")},
		leaves: map[string]string{"repos/api": "helheim-go", "repos/web": "midgard-react"}})
	out, err := Advance(ctx, r)
	if err != nil || out.Status != run.StatusStopped || out.Gate != "p-t003-implement" || r.State.PendingGate != gungnir.GateBudgetCap {
		t.Fatalf("Advance() = %+v, %v, gate %s; want a stop at budget-cap in task 3", out, err, r.State.PendingGate)
	}
	wantStatuses(t, r, "at the stop", map[string]schema.TaskStatus{"p-T001": schema.TaskBlocked, "p-T002": schema.TaskDone, "p-T003": schema.TaskDoing, "p-T004": schema.TaskTodo})
	before := len(taskEvents(t, r))

	r = reopenForRetry(t, r)
	todo, _, err := Retry(ctx, r, "p-T001", "Write web.txt.")
	if err != nil || strings.Join(todo, " ") != "p-T001" {
		t.Fatalf("Retry() = %v, %v; want p-T001 to do", todo, err)
	}
	// The retry passes no hard stop: the run still waits at the cap.
	out, err = Advance(ctx, r)
	if err != nil || out.Status != run.StatusStopped || out.Gate != "p-t003-implement" || r.State.PendingGate != gungnir.GateBudgetCap {
		t.Fatalf("Advance() after the retry = %+v, %v, gate %s; want the run still stopped at budget-cap", out, err, r.State.PendingGate)
	}
	if n := r.State.Attempts["p-t001-implement"]; n != 3 {
		t.Errorf("task 1 had %d sessions while the run waits at the cap, want the 3 it had", n)
	}
	r = raiseCap(t, r, "tokens: 110", "tokens: 100000")
	if err := Approve(ctx, r, "p-t003-implement", Note(r, "p-t003-implement", "raised it")); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() after the cap was raised = %+v, %v; want the run done", out, err)
	}
	wantStatuses(t, r, "at the end", map[string]schema.TaskStatus{"p-T001": schema.TaskDone, "p-T002": schema.TaskDone, "p-T003": schema.TaskDone, "p-T004": schema.TaskDone})
	if got := strings.Join(taskEvents(t, r)[before:], ", "); got != "task_retried p-t001, task_done p-t003, task_started p-t001, task_done p-t001, task_started p-t004, task_done p-t004" {
		t.Errorf("task events after the retry = %s; want the task in hand finished first, then the retried task, then the task that builds on it", got)
	}
	if n := r.State.Attempts["p-t002-implement"]; n != 1 {
		t.Errorf("the done task 2 had %d sessions, want 1", n)
	}
}

func TestATaskGivenUpAgainAfterARetryKeepsTheWorkOfBothTimes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	plan := planOf(taskOf("p-T001", "repos/web", "M"))
	// The first session writes a file the check does not want; the five after it write nothing.
	script := "  p-t001-implement:\n    - actions: [ { write: { path: other.txt, content: \"x\\n\" } } ]\n      result: { status: ok, summary: wrote other.txt, output: '{\"summary\": \"done\"}' }\n" +
		strings.Repeat(idleStep, 5)
	r := startRealms(t, realmsSetup{mode: "unattended", nodes: taskShape, script: withPlan(plan, "steps:\n"+script),
		realms: []realmFiles{recipeRealm("midgard-react", "0.1.0", "web.txt", "Web implementer prompt.")}, leaves: map[string]string{"repos/web": "midgard-react"}})
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	web, _ := r.Leaf("repos/web")
	ref := "refs/ygg/" + r.State.ID + "/blocked/p-t001"
	first, err := web.Git(ctx, "rev-parse", ref)
	if err != nil {
		t.Fatal(err)
	}
	r = reopenForRetry(t, r)
	if _, _, err := Retry(ctx, r, "p-T001", "Try again."); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() after the retry = %+v, %v", out, err)
	}
	if r.State.Features[0].Status != schema.TaskBlocked {
		t.Fatalf("task 1 is %s, want it given up again", r.State.Features[0].Status)
	}
	if now, err := web.Git(ctx, "rev-parse", ref); err != nil || now != first {
		t.Errorf("%s = %q, %v; the work of the first time must stay at %s", ref, now, err, first)
	}
	if second, err := web.Git(ctx, "rev-parse", ref+"-2"); err != nil || second == "" {
		t.Errorf("the work of the second time is not kept on %s-2: %q, %v", ref, second, err)
	}
	if why := r.State.Features[0].Why; !strings.Contains(why, ref+"-2") {
		t.Errorf("task 1's reason = %q; want it to name the ref of the second time", why)
	}
}

// A run that ended, with a retrospective after its tasks: the retry runs the nodes after the tasks again, and what
// they wrote before is kept beside the new.
func TestARetryOfARunThatEndedKeepsWhatItsGradeAndRetroWroteBesideTheNew(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	plan := planOf(taskOf("p-T001", "repos/web", "M"))
	const first = `{"went_well": [], "went_wrong": [{"category": "navigation", "severity": "low", "text": "a task was given up", "block": "tasks", "evidence": ["ledger:3"]}], "suggestions": []}`
	script := "  p-t001-implement:\n" + strings.Repeat(idleStep, 3) +
		"    - actions: [ { write: { path: web.txt, content: \"done\\n\" } } ]\n      result: { status: ok, summary: wrote web.txt, output: '{\"summary\": \"wrote web.txt\"}' }\n" +
		"  retro:\n    - result: { status: ok, summary: looked back, output: '" + first + "' }\n    - result: { status: ok, summary: looked back again, output: '" + retroOutput + "' }\n"
	nodes := taskShape + "  - { id: grade, kind: grade }\n" + retroNode
	r := startRealms(t, realmsSetup{mode: "unattended", nodes: nodes, script: withPlan(plan, "steps:\n"+script), roles: defaultRoles + "  retrospective: { agent: scripted, model: none, options: { script: script.yaml } }\n",
		realms: []realmFiles{recipeRealm("midgard-react", "0.1.0", "web.txt", "Web implementer prompt.")}, leaves: map[string]string{"repos/web": "midgard-react"}})
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	// No grader is configured, so the grade node wrote nothing: a stand-in log is a file a grade leaves.
	if err := os.MkdirAll(filepath.Join(r.Dir, "grade"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.Dir, "grade", "grade.log"), []byte("the stand-in log of the first grade\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	record, err := os.ReadFile(filepath.Join(r.Dir, "record.json"))
	if err != nil {
		t.Fatal(err)
	}
	r = reopenForRetry(t, r)
	_, kept, err := Retry(ctx, r, "p-T001", "Write web.txt.")
	if err != nil {
		t.Fatal(err)
	}
	if kept != filepath.Join(r.Dir, "earlier", "1") {
		t.Errorf("Retry() kept the earlier files in %q, want %s", kept, filepath.Join(r.Dir, "earlier", "1"))
	}
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() after the retry = %+v, %v", out, err)
	}
	if r.State.Features[0].Status != schema.TaskDone || r.State.Attempts["retro"] != 2 || r.State.Attempts["grade"] != 2 {
		t.Errorf("task 1 is %s, with %d retro session(s) and %d grade(s); want the task done and the nodes after the tasks run again",
			r.State.Features[0].Status, r.State.Attempts["retro"], r.State.Attempts["grade"])
	}
	for file, want := range map[string]string{"outputs/retro.json": first, "grade/grade.log": "the stand-in log of the first grade\n", "record.json": string(record)} {
		got, err := os.ReadFile(filepath.Join(kept, filepath.FromSlash(file)))
		if err != nil || strings.TrimSpace(string(got)) != strings.TrimSpace(want) {
			t.Errorf("%s in %s = %q, %v; want what the run wrote before the retry", file, kept, got, err)
		}
	}
	if now, _ := os.ReadFile(filepath.Join(r.Dir, "outputs", "retro.json")); strings.TrimSpace(string(now)) != retroOutput {
		t.Errorf("outputs/retro.json = %q; want the new retrospective", now)
	}
}

// The score of a grade is kept as its other files are. The run here has no grader, so a stand-in is the file; the
// run is not advanced after the retry, since nothing may read a score that is not one.
func TestARetryKeepsTheScoreOfTheEarlierGrade(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	script := "  p-t001-implement:\n" + strings.Repeat(idleStep, 3)
	r := startRealms(t, realmsSetup{mode: "unattended", nodes: taskShape + "  - { id: grade, kind: grade }\n", script: withPlan(planOf(taskOf("p-T001", "repos/web", "M")), "steps:\n"+script),
		realms: []realmFiles{recipeRealm("midgard-react", "0.1.0", "web.txt", "Web implementer prompt.")}, leaves: map[string]string{"repos/web": "midgard-react"}})
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	if err := os.WriteFile(filepath.Join(r.Dir, "score.json"), []byte("{\"stand-in\": 1}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r = reopenForRetry(t, r)
	_, kept, err := Retry(ctx, r, "p-T001", "")
	if err != nil || kept != filepath.Join(r.Dir, "earlier", "1") {
		t.Fatalf("Retry() kept %q, %v; want earlier/1", kept, err)
	}
	if got, err := os.ReadFile(filepath.Join(kept, "score.json")); err != nil || string(got) != "{\"stand-in\": 1}\n" {
		t.Errorf("the kept score = %q, %v", got, err)
	}
	// The task is to do now, so a second retry is refused, and a refusal keeps nothing.
	if _, kept, err := Retry(ctx, r, "p-T001", ""); err == nil || kept != "" {
		t.Errorf("a retry of a task that is to do = %q, %v; want a refusal that keeps nothing", kept, err)
	}
	if _, err := os.Stat(filepath.Join(r.Dir, "earlier", "2")); err == nil {
		t.Error("a refused retry made a folder of earlier files")
	}
}

// reviewedShape is the task shape with one reviewer, spec, in each task's loop.
func reviewedShape(t *testing.T) string {
	t.Helper()
	shape := strings.Replace(taskShape, "      - { id: implement, kind: loop, realm: leaf, role: implementer, input: [rejection, refusal], output: ygg.implement/v1 }\n",
		"      - { id: implement, kind: loop, realm: leaf, role: implementer, reviewers: [ { id: spec, role: reviewer, prompt: p.md, input: [task, change, open_findings, rejection], output: ygg.review/v1 } ], input: [rejection, refusal, open_findings], output: ygg.implement/v1 }\n", 1)
	if shape == taskShape {
		t.Fatal("the task shape has no loop line to give a reviewer")
	}
	return shape
}

// The reason of a retry is a person's ruling on the task (change given-up-tasks, §7.2 Decide and §7.3): the loop's
// reviewers read it too, under the heading "The operator's ruling", so they do not hold against the work what the
// person asked for.
func TestARetrysReasonReachesTheReviewerOfTheTaskAsTheOperatorsRuling(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	plan := planOf(taskOf("p-T001", "repos/web", "M"))
	// Three sessions write nothing, so the check fails and no reviewer looks. The fourth, after the retry, writes
	// what the check wants, and the reviewer finds nothing.
	script := "  p-t001-implement:\n" + strings.Repeat(idleStep, 3) +
		"    - actions: [ { write: { path: web.txt, content: \"done\\n\" } } ]\n      result: { status: ok, summary: wrote web.txt, output: '{\"summary\": \"wrote web.txt\"}' }\n" +
		"  p-t001-implement-spec:\n    - result: { status: ok, summary: no findings, output: '{\"findings\": []}' }\n"
	r := startRealms(t, realmsSetup{mode: "unattended", nodes: reviewedShape(t), script: withPlan(plan, "steps:\n"+script),
		realms: []realmFiles{recipeRealm("midgard-react", "0.1.0", "web.txt", "Web implementer prompt.")}, leaves: map[string]string{"repos/web": "midgard-react"}})
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone || r.State.Features[0].Status != schema.TaskBlocked {
		t.Fatalf("Advance() = %+v, %v, task 1 %s; want the run done with task 1 given up", out, err, r.State.Features[0].Status)
	}
	r = reopenForRetry(t, r)
	const reason = "The realm's rule wins: the page is web.txt, whatever the task's text names."
	if _, _, err := Retry(ctx, r, "p-T001", reason); err != nil {
		t.Fatalf("Retry() = %v", err)
	}
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone || r.State.Features[0].Status != schema.TaskDone {
		t.Fatalf("Advance() after the retry = %+v, %v, task 1 %s; want the run done and the task built", out, err, r.State.Features[0].Status)
	}
	if p := promptOf(t, r, "p-t001-implement-4"); !strings.Contains(p, ownRejectionAt(4)+reason) {
		t.Errorf("the implementer's prompt after the retry lacks the reason as its rejection:\n%s", p)
	}
	if p := promptOf(t, r, "p-t001-implement-spec-1"); !strings.Contains(p, "## Input: rejection\n\n"+operatorsRuling+rulingSentBackAt(4)+reason+"\n") {
		t.Errorf("the reviewer's prompt after the retry lacks the reason as the operator's ruling:\n%s", p)
	}
	if len(r.State.Reasons) != 0 || len(r.State.Rulings) != 0 {
		t.Errorf("after the loop passed: reasons %v, rulings %v; want none", r.State.Reasons, r.State.Rulings)
	}
}

// A retry does not pass the override of spec §7.2. A person who retries a task, and now wants to decide at a loop
// that gave up, writes gates: { escalation: stop } before the retry: the task that gives up again is not given up a
// second time. The run stops at its loop, with the task in hand, and takes an approval or a rejection there; ygg run
// retry refuses it, since the task is not blocked.
func TestARetriedTaskThatGivesUpAgainStopsForAPersonWhenTheConfigSaysEscalationStop(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	plan := planOf(taskOf("p-T001", "repos/web", "M"))
	r := startRealms(t, realmsSetup{mode: "unattended", nodes: taskShape, script: withPlan(plan, "steps:\n  p-t001-implement:\n"+strings.Repeat(idleStep, 6)),
		realms: []realmFiles{recipeRealm("midgard-react", "0.1.0", "web.txt", "Web implementer prompt.")}, leaves: map[string]string{"repos/web": "midgard-react"}})
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone || r.State.Features[0].Status != schema.TaskBlocked {
		t.Fatalf("Advance() = %+v, %v, task 1 %s; want the run done with task 1 given up", out, err, r.State.Features[0].Status)
	}
	config := r.Setup.ConfigPath
	body, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, append(body, escalationStop...), 0o644); err != nil {
		t.Fatal(err)
	}
	r = reopenForRetry(t, r)
	if _, _, err := Retry(ctx, r, "p-T001", "Try again."); err != nil {
		t.Fatalf("Retry() = %v", err)
	}
	out, err := Advance(ctx, r)
	if err != nil || out.Status != run.StatusStopped || out.Gate != "p-t001-implement" || r.State.PendingGate != gungnir.GateEscalation {
		t.Fatalf("Advance() after the retry = %+v, %v, pending %s; want a stop at the escalation of task 1's loop", out, err, r.State.PendingGate)
	}
	if st := r.State.Features[0].Status; st != schema.TaskDoing {
		t.Errorf("task 1 is %s, want it in hand: with the override a person decides, and no task is given up", st)
	}
	if loop := r.State.Loops["p-t001-implement"].State; loop.Attempt != 7 || loop.Limit != 6 {
		t.Errorf("task 1's loop is at attempt %d of %d; want the three more attempts used, 4 to 6", loop.Attempt, loop.Limit)
	}
	web, _ := r.Leaf("repos/web")
	ref := "refs/ygg/" + r.State.ID + "/blocked/p-t001"
	if _, err := web.Git(ctx, "rev-parse", "--verify", "--quiet", ref+"-2"); err == nil {
		t.Errorf("%s-2 exists: the task was given up a second time", ref)
	}
	if blocked := eventsNamed(t, r, gungnir.EventTaskBlocked); len(blocked) != 1 {
		t.Errorf("task_blocked lines = %d, want the one of before the retry", len(blocked))
	}
	if !Approvable(r) || !Rejectable(r) {
		t.Error("the stop takes both an approval and a rejection")
	}
	before := ledgerText(t, r)
	if _, err := Retriable(r.State, "p-T001"); err == nil || !strings.Contains(err.Error(), "not blocked") {
		t.Errorf("Retriable() = %v; want a refusal: the task is in hand at an approval point, not blocked", err)
	}
	if ledgerText(t, r) != before {
		t.Error("the refusal wrote to the ledger")
	}
}
