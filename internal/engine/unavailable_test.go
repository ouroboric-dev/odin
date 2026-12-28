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
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
)

// serviceDown is what a check says of the service that did not answer: the message of its one failure.
const serviceDown = "postgres at db:5432 did not answer in 30 s"

// serviceCheck is the realm check name whose service does not answer in its first down runs: each of them writes a
// typed result (ygg.check/v1) with one failure of the kind service, and fails. After them the service answers, and
// the check passes when the shell test works holds, with a test failure otherwise. It counts its runs in a file of
// the test's own, which the second value names: the leaf holds nothing of it.
func serviceCheck(t *testing.T, name, works string, down int) (line, count string) {
	t.Helper()
	doc := func(r schema.CheckResult) string {
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	out := doc(schema.CheckResult{Check: name, ExitCode: 1, DurationMS: 1, Failures: []schema.CheckFailure{{Kind: schema.FailureService, Message: serviceDown}}})
	pass := doc(schema.CheckResult{Check: name, Passed: true, DurationMS: 1, PassedTests: []string{"TestBuild"}})
	fail := doc(schema.CheckResult{Check: name, ExitCode: 1, DurationMS: 1, Failures: []schema.CheckFailure{{Kind: "test", Test: "TestBuild", Message: "the work is not done"}}})
	count = filepath.Join(t.TempDir(), "runs")
	script := `n=$(cat ` + count + ` 2>/dev/null || echo 0); echo $((n+1)) > ` + count + `; ` +
		`if [ "$n" -lt ` + string(rune('0'+down)) + ` ]; then printf '%s' '` + out + `' > "$YGG_CHECK_RESULT"; exit 1; fi; ` +
		`if ` + works + `; then printf '%s' '` + pass + `' > "$YGG_CHECK_RESULT"; else printf '%s' '` + fail + `' > "$YGG_CHECK_RESULT"; exit 1; fi`
	return "  " + name + ": [sh, -c, '" + strings.ReplaceAll(script, "'", "''") + "']\n", count
}

// checkRuns is how often a serviceCheck ran.
func checkRuns(t *testing.T, count string) string {
	t.Helper()
	b, err := os.ReadFile(count)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

// builtOnce is a loop whose one implementer session writes what the unit check wants, and whose reviewer finds
// nothing: the work is good, and only the service can stop it.
const builtOnce = "steps:\n  build:\n    - actions: [ { write: { path: build.txt, content: \"done\\n\" } } ]\n      result: { status: ok, output: '{\"summary\": \"done\"}' }\n" +
	"  build-spec:\n    - result: { status: ok, report: [] }\n"

// Spec §9.5 (change review-loop, Q5): a check whose service did not answer judged nothing. It is run once more in
// the same attempt; when the service answers then, the loop goes on as if the first run had not been. Its ledger
// line says what happened, and nothing else of the run does: no finding, no attempt, no stop.
func TestACheckWhoseServiceDidNotAnswerOnceIsRunAgainInTheSameAttempt(t *testing.T) {
	t.Parallel()
	check, count := serviceCheck(t, "unit", "grep -q done build.txt", 1)
	r, _ := startTyped(t, check, reviewLoop, builtOnce)
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want done: the service answered the second time", out, err)
	}
	rec := r.State.Loops["build"]
	if !rec.State.Passed || rec.State.Attempt != 1 || rec.Escalation != nil || len(rec.State.Book.Records) != 0 {
		t.Errorf("loop record = %+v; want a pass in attempt 1 with no finding and no escalation", rec)
	}
	if r.State.Attempts["build"] != 1 || r.State.Attempts["build-spec"] != 1 || checkRuns(t, count) != "2" {
		t.Errorf("implementer sessions %d, reviewer sessions %d, check runs %s; want 1, 1 and 2", r.State.Attempts["build"], r.State.Attempts["build-spec"], checkRuns(t, count))
	}
	text := ledgerText(t, r)
	if n := strings.Count(text, `"event":"check_result"`); n != 2 {
		t.Errorf("the ledger has %d check_result lines, want 2: the run with no service, and the one after it:\n%s", n, text)
	}
	for _, want := range []string{`"ygg.result":"unit: exit status 1","ygg.note":"a service did not answer: ` + serviceDown + `; the check judged nothing: no finding, no attempt; form: full"`, "unit: exit 0"} {
		if !strings.Contains(text, want) {
			t.Errorf("the ledger lacks %s:\n%s", want, text)
		}
	}
	for _, not := range []string{`"event":"finding_raised"`, `"event":"escalation"`, `"event":"gate_pending"`, "attempt 2 of 3"} {
		if strings.Contains(text, not) {
			t.Errorf("the ledger holds %s for a check that did not run:\n%s", not, text)
		}
	}
	// The reviewer reads how the checks of the attempt ended: the one that ran and passed, and no failed one.
	if p := promptOf(t, r, "build-spec-1"); !strings.Contains(p, `"check": "unit",`+"\n"+`    "passed": true`) || strings.Contains(p, `"passed": false`) {
		t.Errorf("the reviewer was told of a failed check:\n%s", p)
	}
}

// Spec §7.3: when the service does not answer the second time either, the loop stops for a person with the reason
// check-unavailable, in the attempt it was in. Nothing passes because a service was down: an approval is refused and
// changes nothing. A rejection runs the checks and the reviewers again on the same work, and not the implementer.
func TestACheckWhoseServiceDidNotAnswerTwiceStopsTheLoopForAPersonWhoCanOnlySendItBack(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	check, count := serviceCheck(t, "unit", "grep -q done build.txt", 2)
	r, _ := startTyped(t, check, reviewLoop, builtOnce)
	out, err := Advance(ctx, r)
	if err != nil || out.Status != run.StatusStopped || out.Gate != "build" || r.State.PendingGate != gungnir.GateEscalation {
		t.Fatalf("Advance() = %+v, %v, at %s; want a stop at the loop's escalation", out, err, r.State.PendingGate)
	}
	rec := r.State.Loops["build"]
	if e := rec.Escalation; e == nil || e.Reason != jormungandr.ReasonCheckUnavailable || e.Check != "unit" || e.Service != serviceDown ||
		!strings.Contains(e.Detail, "check unit could not run, twice in attempt 1: "+serviceDown) {
		t.Fatalf("escalation = %+v; want check-unavailable, naming the check and the service", rec.Escalation)
	}
	if rec.State.Attempt != 1 || rec.State.Limit != 3 || len(rec.State.Book.Records) != 0 || len(rec.Checks) != 0 {
		t.Errorf("loop state = %+v, checks kept %+v; want attempt 1 of 3, no finding, and no check result kept for the sessions", rec.State, rec.Checks)
	}
	if r.State.Attempts["build"] != 1 || r.State.Attempts["build-spec"] != 0 || checkRuns(t, count) != "2" {
		t.Errorf("implementer sessions %d, reviewer sessions %d, check runs %s; want 1, 0 and 2", r.State.Attempts["build"], r.State.Attempts["build-spec"], checkRuns(t, count))
	}
	text := ledgerText(t, r)
	if strings.Count(text, `"event":"check_result"`) != 2 || strings.Count(text, "a service did not answer: "+serviceDown) != 2 || strings.Contains(text, `"event":"finding_raised"`) {
		t.Errorf("want two check_result lines that say a service did not answer, and no finding:\n%s", text)
	}
	if !strings.Contains(text, `"ygg.note":"check-unavailable: check unit could not run, twice in attempt 1: `+serviceDown+`"`) {
		t.Errorf("the ledger's escalation lacks the reason, the check and the service:\n%s", text)
	}
	gate, _ := os.ReadFile(filepath.Join(r.Dir, "gates", "build-1.md"))
	id := r.State.ID
	decide := "## Decide\n\nThe check unit could not run, twice in this attempt: a service that the sandbox gives it did not answer (" + serviceDown + "). " +
		"Nothing judged the work: no finding was raised, and no attempt was used.\n\n" +
		"    ygg run reject " + id + " build --reason \"...\" | --decisions <file>\n\n" +
		"The checks and the reviewers run again on the same work, and the implementer does not. The reason is kept in the ledger, for the record: " +
		"no session reads it. Reject when the service answers again.\n\n" +
		"Approving is not offered: a check that did not run has passed nothing.\n"
	for _, want := range []string{"# Escalation at loop build (escalation)", "- Reason: check-unavailable",
		"## What happened\n\ncheck unit could not run, twice in attempt 1: " + serviceDown + "\n\nWhat the check wrote is in logs/build-1-unit.log.\n\n",
		"## Findings still open\n\nNone.\n", decide} {
		if !strings.Contains(unseen(string(gate)), want) {
			t.Errorf("the gate file lacks %q:\n%s", want, gate)
		}
	}
	if strings.Contains(unseen(string(gate)), "ygg run approve") {
		t.Errorf("the gate file offers an approval:\n%s", gate)
	}
	if strings.Contains(unseen(string(gate)), "--overrule") { // the stop is about a service: words do not overrule a check
		t.Errorf("the gate file offers to overrule a finding at a check that did not run:\n%s", gate)
	}
	if Approvable(r) || !Rejectable(r) {
		t.Errorf("Approvable() = %v, Rejectable() = %v; a check that did not run takes a rejection only", Approvable(r), Rejectable(r))
	}

	// An approval is refused, in words, and nothing changed.
	err = Approve(ctx, r, "build", Note(r, "build", "the work is fine, the database was down"))
	const refusal = "loop build stopped because its check unit could not run, and a check that did not run has passed nothing; " +
		"when the service answers again, reject the stop to run the checks again"
	if err == nil || err.Error() != refusal {
		t.Fatalf("Approve() = %v; want the refusal %q", err, refusal)
	}
	if s := r.State; s.Status != run.StatusStopped || s.Pending != "build" || s.PendingGate != gungnir.GateEscalation || rec.Escalation == nil || rec.State.Passed || len(s.Rulings) != 0 {
		t.Errorf("after the refused approval: status %s, pending %s at %s, escalation %+v, rulings %v; want the stop as it was", s.Status, s.Pending, s.PendingGate, rec.Escalation, s.Rulings)
	}
	if text := ledgerText(t, r); strings.Contains(text, `"event":"gate_approved"`) {
		t.Errorf("the ledger records the refused approval:\n%s", text)
	}
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusStopped || checkRuns(t, count) != "2" {
		t.Errorf("after the refused approval Advance() = %+v, %v, check runs %s; want the run still stopped, and no check run", out, err, checkRuns(t, count))
	}

	// A rejection: the check runs again, passes now, and the reviewer looks at the same work. No implementer session.
	const reason = "The database is back."
	if err := Reject(ctx, r, "build", Reason(reason)); err != nil {
		t.Fatal(err)
	}
	if rec.Escalation != nil || rec.State.Attempt != 1 || rec.State.Limit != 3 || len(r.State.Reasons) != 0 {
		t.Errorf("after the rejection: escalation %+v, attempt %d of %d, reasons %v; want none, 1 of 3, and no reason for a session", rec.Escalation, rec.State.Attempt, rec.State.Limit, r.State.Reasons)
	}
	out, err = Advance(ctx, r)
	if err != nil || out.Status != run.StatusDone {
		t.Fatalf("after the rejection Advance() = %+v, %v; want done", out, err)
	}
	if r.State.Attempts["build"] != 1 || r.State.Attempts["build-spec"] != 1 || checkRuns(t, count) != "3" || !rec.State.Passed || rec.State.Attempt != 1 {
		t.Errorf("implementer sessions %d, reviewer sessions %d, check runs %s, loop %+v; want 1, 1 and 3, and a pass in attempt 1",
			r.State.Attempts["build"], r.State.Attempts["build-spec"], checkRuns(t, count), rec.State)
	}
	if got := r.State.Summaries["build"]; !strings.Contains(got, "passed in attempt 1 of 3") {
		t.Errorf("summary = %q", got)
	}
	if p := promptOf(t, r, "build-spec-1"); strings.Contains(p, reason) || !strings.Contains(p, "## Input: rejection\n\nNone.") {
		t.Errorf("the reviewer read the reason of a rejection that was about a service:\n%s", p)
	}
	text = ledgerText(t, r)
	if strings.Count(text, `"event":"check_result"`) != 3 || !strings.Contains(text, `"event":"gate_rejected"`) || !strings.Contains(text, reason) || strings.Contains(text, "attempt 2 of 3") {
		t.Errorf("want three check_result lines, the rejection with its reason, and no second attempt:\n%s", text)
	}

	// Spec §10.2: the stop is one escalation, and no attempt. The loop ended once, in a pass in its first attempt.
	m, err := metrics.Collect(r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if l := m.Loops; m.Interventions.Escalations != 1 || l.Finished != 1 || l.Passed != 1 || l.GaveUp != 0 || l.FirstPass != (metrics.Ratio{N: 1, D: 1}) || l.AvgAttempts != 1 {
		t.Errorf("metrics: %d escalation(s), loops %+v; want 1 escalation, and 1 loop that passed in its first attempt, with 1 attempt on average", m.Interventions.Escalations, l)
	}
}

// A check with a failure of the kind service and one of another kind judged the work: it is a failure as any other,
// with a finding for each, and the next attempt follows. It is not run again in the attempt.
func TestACheckWithAServiceFailureAndAnotherIsAFailureOfTheWork(t *testing.T) {
	t.Parallel()
	failures := []schema.CheckFailure{{Kind: schema.FailureService, Message: serviceDown}, {Kind: "test", Test: "TestBuild", Message: "build.txt is not done"}}
	script := "steps:\n  build:\n    - actions: [ " + write("build.txt", "todo") + " ]\n      result: { status: ok, output: '{\"summary\": \"done\"}' }\n" +
		"    - actions: [ " + write("build.txt", "done") + " ]\n      result: { status: ok, output: '{\"summary\": \"done\"}' }\n" +
		"  build-spec:\n    - result: { status: ok, report: [] }\n"
	r, fake := startTyped(t, typedCheck(t, "unit", []string{"TestBuild"}, failures), reviewLoop, script)
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want done in the second attempt", out, err)
	}
	rec := r.State.Loops["build"]
	if rec.State.Attempt != 2 || len(rec.State.Book.Records) != 2 || r.State.Attempts["build"] != 2 {
		t.Errorf("loop attempt %d, %d finding(s), %d implementer session(s); want 2, 2 and 2", rec.State.Attempt, len(rec.State.Book.Records), r.State.Attempts["build"])
	}
	text := ledgerText(t, r)
	if strings.Count(text, `"event":"check_result"`) != 2 || strings.Count(text, `"event":"finding_raised"`) != 2 || strings.Contains(text, "a service did not answer") || strings.Contains(text, `"event":"escalation"`) {
		t.Errorf("want one check_result line an attempt, a finding for each failure, and no word of a check that did not run:\n%s", text)
	}
	if n := typedRuns(fake); n != 2 {
		t.Errorf("the check ran %d times, want 2: once an attempt", n)
	}
}

// typedRuns counts the typed checks that went through the fake sandbox.
func typedRuns(fake *sandboxfake.Sandbox) int {
	n := 0
	for _, c := range fake.Execs {
		if c.Env["YGG_CHECK_RESULT"] != "" {
			n++
		}
	}
	return n
}

// serviceTasks is a plan of four tasks, as blockedRun's, in a sandbox: 1 builds the api, 2 the web leaf on it, 3
// depends on 2, and 4 builds more of the api. The web leaf's check has no service in its first two runs, which are
// task 2's. config is lines for factory.yaml before its roles.
func serviceTasks(t *testing.T, config string) *run.Run {
	t.Helper()
	check, _ := serviceCheck(t, "unit", "test -f web.txt", 2)
	web, api := recipeRealm("midgard-react", "0.1.0", "web.txt", "Web implementer prompt."), recipeRealm("helheim-go", "0.2.0", "api.txt", "API implementer prompt.")
	const plain = "  unit: [sh, -c, \"test -f web.txt\"]\n"
	if !strings.Contains(web.pack, plain) {
		t.Fatal("the web realm's pack has no unit check to give a service")
	}
	web.pack = strings.Replace(web.pack, plain, check, 1)
	sandbox := sandboxLeaves[strings.Index(sandboxLeaves, "sandbox:\n"):]
	web.pack += sandbox
	api.pack += sandbox
	plan := planOf(taskOf("p-T001", "repos/api", "S"), taskOf("p-T002", "repos/web", "M", "p-T001"),
		taskOf("p-T003", "repos/web", "S", "p-T002"), taskOf("p-T004", "repos/api", "S", "p-T001"))
	script := writeStep("p-t001-implement", "api.txt") + writeStep("p-t002-implement", "web.txt") + writeStep("p-t003-implement", "web2.txt") + writeStep("p-t004-implement", "api2.txt")
	return startRealms(t, realmsSetup{mode: "unattended", roles: config + defaultRoles, nodes: taskShape, script: withPlan(plan, "steps:\n"+script),
		realms: []realmFiles{web, api}, leaves: map[string]string{"repos/api": "helheim-go", "repos/web": "midgard-react"}, sandbox: &sandboxfake.Sandbox{}})
}

// Spec §7.3: an unattended run gives the task up, as for the other reasons, with the reason, and goes on with the
// tasks that do not depend on it.
func TestAnUnattendedRunGivesUpATaskWhoseCheckHasNoService(t *testing.T) {
	t.Parallel()
	r := serviceTasks(t, "")
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want the run done, with a task given up", out, err)
	}
	status := map[string]schema.TaskStatus{}
	for _, f := range r.State.Features {
		status[f.ID] = f.Status
	}
	for id, want := range map[string]schema.TaskStatus{"p-T001": schema.TaskDone, "p-T002": schema.TaskBlocked, "p-T003": schema.TaskBlocked, "p-T004": schema.TaskDone} {
		if status[id] != want {
			t.Errorf("task %s is %s, want %s (all: %v)", id, status[id], want, status)
		}
	}
	if why := r.State.Features[1].Why; !strings.Contains(why, "its loop gave up (check-unavailable): check unit could not run, twice in attempt 1: "+serviceDown) {
		t.Errorf("task 2's reason = %q", why)
	}
	if r.State.Attempts["p-t002-implement"] != 1 {
		t.Errorf("task 2 had %d implementer session(s), want 1: a check that did not run sends nothing back", r.State.Attempts["p-t002-implement"])
	}
	text := ledgerText(t, r)
	if !strings.Contains(text, `"ygg.result":"blocked"`) || strings.Contains(text, `"event":"gate_pending"`) || strings.Contains(text, `"event":"finding_raised"`) {
		t.Errorf("the ledger lacks the blocked escalation, or stops, or raises a finding:\n%s", text)
	}
}

// Spec §7.2: with gates: { escalation: stop } the unattended run stops there for a person, as the other modes do.
func TestAnUnattendedRunStopsAtACheckWithNoServiceWhenTheConfigSaysEscalationStop(t *testing.T) {
	t.Parallel()
	r := serviceTasks(t, escalationStop)
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusStopped || out.Gate != "p-t002-implement" || r.State.PendingGate != gungnir.GateEscalation {
		t.Fatalf("Advance() = %+v, %v, pending %s; want a stop at the escalation of task 2's loop", out, err, r.State.PendingGate)
	}
	for _, f := range r.State.Features {
		if f.Status == schema.TaskBlocked {
			t.Errorf("task %s was given up, with a config that says a person decides", f.ID)
		}
	}
	gate, _ := os.ReadFile(filepath.Join(r.Dir, "gates", "p-t002-implement-1.md"))
	if !strings.Contains(unseen(string(gate)), "- Mode: unattended") || !strings.Contains(unseen(string(gate)), "- Reason: check-unavailable") || strings.Contains(unseen(string(gate)), "ygg run approve") {
		t.Errorf("the gate file:\n%s", gate)
	}
	if text := ledgerText(t, r); !strings.Contains(text, `"ygg.result":"stopped"`) || strings.Contains(text, `"ygg.result":"blocked"`) {
		t.Errorf("the ledger's escalation is not stopped, or says blocked:\n%s", text)
	}
	if Approvable(r) || !Rejectable(r) {
		t.Error("the stop takes a rejection only, as in the other modes")
	}
}
