package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
)

// A disputed contract (change binding-contract-and-scenarios, CS-T17, spec §7.1, §7.3): an implementer whose blocked
// answer says contract: true escalates as contract-disputed. In step-by-step and key-points the run stops for a
// person, whose ruling runs the contract and scenarios steps again and stops at the scenarios gate with the change
// shown; its approval writes the new contract into both leaves and starts the task again. An unattended run gives the
// task up with that reason.

// disputeFront is gateFront with the contract node named otherwise: Odin finds both nodes by their outputs, never by
// their ids, so neither is contract or scenarios here.
var disputeFront = strings.NewReplacer("id: contract,", "id: api-contract,", "from: contract,", "from: api-contract,",
	"input: [contract,", "input: [api-contract,").Replace(gateFront)

// disputeNodes is disputeFront, a planner that reads the contract, readiness and each task's loop, land and move.
var disputeNodes = disputeFront + strings.Replace(scenarioNodes, "input: [rejection, refusal], output: ygg.plan/v1",
	"input: [api-contract, rejection, refusal], output: ygg.plan/v1", 1)

// ruledContract is scenarioContract as the contract step writes it again after the ruling: getVersion answers its build.
const ruledContract = `openapi: 3.1.0
info: { title: Example Studio, version: 1.0.0 }
paths:
  /api/healthz:
    get:
      operationId: healthCheck
      responses: { "200": { description: up } }
  /api/version:
    get:
      operationId: getVersion
      responses: { "200": { description: the version and the build } }
`

// ruledVersion is versionFeature as the scenarios step writes it again after the ruling.
var ruledVersion = feature("version.feature", strings.Replace(versionFeature.Text, "Scenario: The API says its version", "Scenario: The API says its version and build", 1))

// disputedReason is what task 1's implementer says is wrong with the contract.
const disputedReason = "getVersion must say which build it is, and the contract gives its answer no build."

// theRuling is the person's ruling on the dispute.
const theRuling = "The implementer is right: getVersion answers the version and the build."

// disputeRealms are the gallery's realms with a sandbox: the web realm runs the scenarios and keeps a copy of the
// contract at contracts/api.openapi.yaml, and the API realm owns it at openapi.yaml.
func disputeRealms(t *testing.T) []realmFiles {
	t.Helper()
	check, _ := scenariosCheck(t, "", 0)
	realms := scenarioRealms(check)
	web := &realms[0]
	web.pack = strings.Replace(web.pack, "checks:\n", "checks:\n  contract: [\"true\"]\n", 1)
	web.pack = strings.Replace(web.pack, "  checks: [unit]\n", "  checks: [unit, contract]\n  contract_copy: { path: contracts/api.openapi.yaml, check: contract }\n", 1)
	web.files["templates/leaf/contracts/api.openapi.yaml"] = "openapi: 3.1.0\n"
	return realms
}

// disputePlan is two tasks that depend on nothing: T001 builds getVersion in the API leaf and names S01 and S03, and
// T002 in the web leaf names S02.
func disputePlan() string {
	return scenarioPlan(scenarioTask("p-T001", "repos/api", []string{"S01", "S03"}), scenarioTask("p-T002", "repos/web", []string{"S02"}))
}

// blockedAnswer is an implementer's blocked answer with reason; contract says it finds the binding contract wrong.
func blockedAnswer(reason string, contract bool) string {
	c := ""
	if contract {
		c = `, "contract": true`
	}
	return `'{"blocked": {"reason": "` + reason + `"` + c + `}}'`
}

// disputeRun starts a sandboxed run of disputeNodes in mode, on the gallery's two leaves. Task 1's implementer answers
// blocked with blocked first, and builds its work in its next session; task 2's builds its work. The contract and
// scenarios steps answer twice: as first written, and as written again after a ruling.
func disputeRun(t *testing.T, mode, blocked string) *run.Run {
	t.Helper()
	return disputeRunWith(t, mode, "", blocked)
}

// disputeRunWith is disputeRun with lines for factory.yaml before its roles (a gate override).
func disputeRunWith(t *testing.T, mode, config, blocked string) *run.Run {
	t.Helper()
	steps := "  api-contract:\n    - result: { status: ok, summary: wrote the contract, output: " + contractAnswer(scenarioContract) + " }\n" +
		"    - result: { status: ok, summary: wrote the contract again, output: " + contractAnswer(ruledContract) + " }\n" +
		"    - result: { status: ok, summary: wrote the contract a third time, output: " + contractAnswer(ruledContract) + " }\n" +
		"  write-scenarios:\n    - result: { status: ok, summary: wrote the scenarios, output: " + scenariosAnswer(versionFeature, galleryFeature) + " }\n" +
		"    - result: { status: ok, summary: wrote the scenarios again, output: " + scenariosAnswer(ruledVersion, galleryFeature) + " }\n" +
		"    - result: { status: ok, summary: wrote the scenarios a third time, output: " + scenariosAnswer(ruledVersion, galleryFeature) + " }\n" +
		"  p-t001-implement:\n    - result: { status: ok, output: " + blocked + " }\n" +
		"    - actions: [ { write: { path: api.txt, content: \"done\\n\" } } ]\n      result: { status: ok, summary: wrote api.txt, output: '{\"summary\": \"wrote api.txt\"}' }\n" +
		writeStep("p-t002-implement", "web.txt")
	return startRealms(t, realmsSetup{mode: mode, roles: config + defaultRoles, nodes: disputeNodes, script: withPlan(disputePlan(), "steps:\n"+steps), realms: disputeRealms(t),
		leaves: map[string]string{"repos/api": "helheim-go", "repos/web": "midgard-react"}, sandbox: &sandboxfake.Sandbox{}})
}

// toTaskOne advances r past the first scenarios gate, approving it in a mode that stops there, to the stop at task 1's
// loop.
func toTaskOne(t *testing.T, r *run.Run) {
	t.Helper()
	out, err := Advance(bg, r)
	if err == nil && out.Status == run.StatusStopped && out.Gate == "scenarios-gate" {
		if err := Approve(bg, r, "scenarios-gate", schema.Decisions{}); err != nil {
			t.Fatal(err)
		}
		out, err = Advance(bg, r)
	}
	if err != nil || out.Status != run.StatusStopped || out.Gate != "p-t001-implement" || r.State.PendingGate != gungnir.GateEscalation {
		t.Fatalf("Advance() = %+v, %v, pending %s; want a stop at the escalation of task 1's loop\n%s", out, err, r.State.PendingGate, ledgerText(t, r))
	}
}

// contractAt is the file of leaf at its main, as the project records it.
func contractAt(t *testing.T, r *run.Run, leaf, file string) string {
	t.Helper()
	l, err := r.Leaf(leaf)
	if err != nil {
		t.Fatal(err)
	}
	got, err := l.Output(bg, "show", recordedAt(t, r, leaf)+":"+file)
	if err != nil {
		t.Fatalf("%s: %s at the recorded commit: %v", leaf, file, err)
	}
	if main, _ := l.Rev(bg, "main"); main != recordedAt(t, r, leaf) {
		t.Errorf("%s: main is at %s, and the project records %s", leaf, main, recordedAt(t, r, leaf))
	}
	return string(got)
}

// The named test (CS-T17), step-by-step and key-points: the run stops for a person at contract-disputed. A rejection
// with a ruling runs the contract and scenarios steps again with it as their rejection, and stops at the scenarios
// gate with the change shown. Its approval writes the new contract into both leaves and starts the task again.
func TestADisputedContractStopsForARulingThatWritesTheContractAgain(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"step-by-step", "key-points"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			r := disputeRun(t, mode, blockedAnswer(disputedReason, true))
			toTaskOne(t, r)
			rec := r.State.Loops["p-t001-implement"]
			if rec.Escalation == nil || rec.Escalation.Reason != ReasonContractDisputed || !strings.Contains(rec.Escalation.Detail, disputedReason) {
				t.Fatalf("escalation = %+v; want contract-disputed with what the implementer says is wrong", rec.Escalation)
			}
			if text := ledgerText(t, r); lineWith(text, `"event":"escalation"`, "contract-disputed: "+disputedReason) < 0 {
				t.Errorf("the ledger lacks the escalation contract-disputed with the implementer's words:\n%s", text)
			}
			stop := readFile(t, filepath.Join(r.Dir, "gates", "p-t001-implement-1.md"))
			for _, want := range []string{"- Reason: contract-disputed", disputedReason, "ygg run reject " + r.State.ID + " p-t001-implement --seen " + wantStopRecord(t, r).Code + " --reason",
				"api-contract", "write-scenarios"} {
				if !strings.Contains(stop, want) {
					t.Errorf("the stop's page lacks %q:\n%s", want, stop)
				}
			}
			if Approvable(r) || !Rejectable(r) {
				t.Errorf("approvable %v, rejectable %v; a disputed contract takes a ruling, a rejection with a reason, and no approval", Approvable(r), Rejectable(r))
			}
			if err := Approve(bg, r, "p-t001-implement", schema.Decisions{}); err == nil || !strings.Contains(err.Error(), "ruling") {
				t.Errorf("Approve() = %v; want a refusal that asks for a ruling", err)
			}
			if err := RejectOverruling(bg, r, "p-t001-implement", Reason(theRuling), []string{"x-1"}); err == nil {
				t.Error("a ruling on a disputed contract overruled a finding; the task starts again with none")
			}

			if err := Reject(bg, r, "p-t001-implement", Reason(theRuling)); err != nil {
				t.Fatal(err)
			}
			wantGiven(t, r, gungnir.EventGateRejected, Reason(theRuling))
			out, err := Advance(bg, r)
			if err != nil || out.Status != run.StatusStopped || out.Gate != "scenarios-gate" {
				t.Fatalf("Advance() = %+v, %v; want a stop at the scenarios gate after the ruling\n%s", out, err, ledgerText(t, r))
			}
			for node, want := range map[string]int{"api-contract": 2, "write-scenarios": 2, "plan": 1, "p-t002-implement": 0} {
				if got := r.State.Attempts[node]; got != want {
					t.Errorf("%s ran %d sessions; want %d", node, got, want)
				}
			}
			for _, node := range []string{"api-contract-2", "write-scenarios-2"} {
				p := promptOf(t, r, node)
				if !strings.Contains(p, "## Input: rejection") || !strings.Contains(p, theRuling) || !strings.Contains(p, disputedReason) {
					t.Errorf("%s's rejection lacks the ruling or what the implementer said:\n%s", node, p)
				}
			}
			if got := readFile(t, filepath.Join(r.Project, "docs", "contract", "openapi.yaml")); got != ruledContract {
				t.Errorf("docs/contract/openapi.yaml = %q; want the contract written again", got)
			}
			if got := readFile(t, filepath.Join(r.Project, "docs", "scenarios", "version.feature")); got != ruledVersion.Text {
				t.Errorf("docs/scenarios/version.feature = %q; want the scenarios written again", got)
			}
			page := readFile(t, filepath.Join(r.Dir, "gates", "scenarios-gate-2.md"))
			change := strings.Index(page, "## What the ruling changed")
			if change < 0 {
				t.Fatalf("the gate's page does not show the change:\n%s", page)
			}
			shown := page[change:]
			for _, want := range []string{theRuling, disputedReason, "p-T001",
				"### The contract before the ruling", "```yaml\n" + scenarioContract + "```\n",
				"### version.feature before the ruling", "```gherkin\n" + versionFeature.Text + "```\n",
				"gallery.feature: the same as before the ruling"} {
				if !strings.Contains(shown, want) {
					t.Errorf("the change shown lacks %q:\n%s", want, shown)
				}
			}
			if !strings.Contains(page, "```yaml\n"+ruledContract+"```\n") || !strings.Contains(page, "```gherkin\n"+ruledVersion.Text+"```\n") {
				t.Errorf("the gate's page lacks the contract and the scenarios after the ruling:\n%s", page)
			}

			if mode == "key-points" {
				// The gate's own rejection, while a ruling is in hand, runs both steps again, which keep the ruling; the
				// page still shows the contract and scenarios from before the ruling.
				if err := Reject(bg, r, "scenarios-gate", Reason("Keep S01 as it is.")); err != nil {
					t.Fatal(err)
				}
				if out, err := Advance(bg, r); err != nil || out.Status != run.StatusStopped || out.Gate != "scenarios-gate" {
					t.Fatalf("Advance() = %+v, %v; want a stop at the scenarios gate again\n%s", out, err, ledgerText(t, r))
				}
				if r.State.Attempts["api-contract"] != 3 || r.State.Attempts["write-scenarios"] != 3 || r.State.Attempts["plan"] != 1 {
					t.Errorf("the gate's rejection ran the contract %d times, the scenarios %d and the plan %d; want 3, 3 and 1",
						r.State.Attempts["api-contract"], r.State.Attempts["write-scenarios"], r.State.Attempts["plan"])
				}
				for _, node := range []string{"api-contract-3", "write-scenarios-3"} {
					if p := promptOf(t, r, node); !strings.Contains(p, theRuling) || !strings.Contains(p, "Keep S01 as it is.") {
						t.Errorf("%s, sent back at the gate, lost the ruling or the gate's reason:\n%s", node, p)
					}
				}
				if page := readFile(t, filepath.Join(r.Dir, "gates", "scenarios-gate-3.md")); !strings.Contains(page, "```yaml\n"+scenarioContract+"```\n") {
					t.Errorf("the gate's page lacks the contract from before the ruling:\n%s", page)
				}
			}
			if err := Approve(bg, r, "scenarios-gate", schema.Decisions{}); err != nil {
				t.Fatal(err)
			}
			if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
				t.Fatalf("Advance() = %+v, %v; want done\n%s", out, err, ledgerText(t, r))
			}
			if got := contractAt(t, r, "repos/api", "openapi.yaml"); got != ruledContract {
				t.Errorf("the API leaf's contract is %q; want the contract written again", got)
			}
			if got := contractAt(t, r, "repos/web", "contracts/api.openapi.yaml"); got != ruledContract {
				t.Errorf("the web leaf's copy is %q; want the contract written again", got)
			}
			if got := strings.Join(taskEvents(t, r), ", "); got != "task_started p-t001, task_started p-t001, task_done p-t001, task_started p-t002, task_done p-t002" {
				t.Errorf("task events = %s; want task 1 started again after the ruling", got)
			}
			again := promptOf(t, r, "p-t001-implement-2")
			if !strings.Contains(again, theRuling) {
				t.Errorf("the task started again without the ruling:\n%s", again)
			}
			if r.State.Dispute != nil {
				t.Errorf("the dispute is still open after the task started again: %+v", r.State.Dispute)
			}
			l, err := r.Leaf("repos/api")
			if err != nil {
				t.Fatal(err)
			}
			if refs, _ := git.Run(bg, l.Dir(), "for-each-ref", "--format=%(refname)", "refs/ygg/"+r.State.ID+"/disputed/"); refs != "refs/ygg/"+r.State.ID+"/disputed/p-t001" {
				t.Errorf("the disputed work is kept on %q; want refs/ygg/%s/disputed/p-t001", refs, r.State.ID)
			}
		})
	}
}

// The named test (CS-T17), unattended: the task is given up with the reason contract-disputed, and the run goes on to
// the other tasks. Nothing runs the contract again.
func TestAnUnattendedRunGivesADisputedTaskUp(t *testing.T) {
	t.Parallel()
	r := disputeRun(t, "unattended", blockedAnswer(disputedReason, true))
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want done\n%s", out, err, ledgerText(t, r))
	}
	got := map[string]schema.FeatureRecord{}
	for _, f := range r.State.Features {
		got[f.ID] = f
	}
	if f := got["p-T001"]; f.Status != schema.TaskBlocked || !strings.Contains(f.Why, "(contract-disputed)") || !strings.Contains(f.Why, disputedReason) {
		t.Errorf("task 1 is %s (%q); want blocked as contract-disputed, with what the implementer said", f.Status, f.Why)
	}
	if f := got["p-T002"]; f.Status != schema.TaskDone {
		t.Errorf("task 2 is %s; want done: the run goes on to the other tasks", f.Status)
	}
	if r.State.Attempts["api-contract"] != 1 || r.State.Attempts["write-scenarios"] != 1 {
		t.Errorf("the contract ran %d sessions and the scenarios %d; an unattended run rules nothing", r.State.Attempts["api-contract"], r.State.Attempts["write-scenarios"])
	}
	if text := ledgerText(t, r); lineWith(text, `"event":"escalation"`, `"ygg.result":"blocked"`, "contract-disputed: "+disputedReason) < 0 {
		t.Errorf("the ledger lacks the escalation contract-disputed, blocked:\n%s", text)
	}
}

// With the override gates: { escalation: stop } (spec §7.2), an unattended run stops for a ruling as the other modes
// do. The scenarios gate then passes on its own, as it does in unattended mode, with its page written for the record,
// and the task starts again on the new contract.
func TestAnUnattendedRunThatStopsAtEscalationsTakesARuling(t *testing.T) {
	t.Parallel()
	r := disputeRunWith(t, "unattended", escalationStop, blockedAnswer(disputedReason, true))
	toTaskOne(t, r)
	if rec := r.State.Loops["p-t001-implement"]; !disputed(rec) {
		t.Fatalf("escalation = %+v; want contract-disputed", rec.Escalation)
	}
	if err := Reject(bg, r, "p-t001-implement", Reason(theRuling)); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want done\n%s", out, err, ledgerText(t, r))
	}
	if text := ledgerText(t, r); lineWith(text, `"ygg.node.id":"scenarios-gate","event":"gate_auto_passed","ygg.attempt":2`) < 0 {
		t.Errorf("the scenarios gate did not pass on its own after the ruling:\n%s", text)
	}
	if page := readFile(t, filepath.Join(r.Dir, "gates", "scenarios-gate-2.md")); !strings.Contains(page, "## What the ruling changed") {
		t.Errorf("the gate's page does not show the change:\n%s", page)
	}
	for leaf, file := range map[string]string{"repos/api": "openapi.yaml", "repos/web": "contracts/api.openapi.yaml"} {
		if got := contractAt(t, r, leaf, file); got != ruledContract {
			t.Errorf("%s: %s = %q; want the contract written again", leaf, file, got)
		}
	}
	for _, f := range r.State.Features {
		if f.Status != schema.TaskDone {
			t.Errorf("task %s is %s; want done", f.ID, f.Status)
		}
	}
}

// droppedContract is scenarioContract without getVersion, which task 1 builds: a contract written again by a ruling
// that no longer fits the plan.
const droppedContract = `openapi: 3.1.0
info: { title: Example Studio, version: 1.0.0 }
paths:
  /api/healthz:
    get:
      operationId: healthCheck
      responses: { "200": { description: up } }
`

// healthVersion is versionFeature whose S01 calls healthCheck: scenarios that fit droppedContract.
var healthVersion = feature("version.feature", strings.Replace(versionFeature.Text, `I call "getVersion"`, `I call "healthCheck"`, 1))

// misfitRun is disputeRun whose steps, written again by the ruling, first drop getVersion from the contract, and then,
// sent back at the scenarios gate, write it again.
func misfitRun(t *testing.T, mode, config string) *run.Run {
	t.Helper()
	steps := "  api-contract:\n    - result: { status: ok, summary: wrote the contract, output: " + contractAnswer(scenarioContract) + " }\n" +
		"    - result: { status: ok, summary: dropped getVersion, output: " + contractAnswer(droppedContract) + " }\n" +
		"    - result: { status: ok, summary: wrote getVersion again, output: " + contractAnswer(ruledContract) + " }\n" +
		"  write-scenarios:\n    - result: { status: ok, summary: wrote the scenarios, output: " + scenariosAnswer(versionFeature, galleryFeature) + " }\n" +
		"    - result: { status: ok, summary: S01 calls healthCheck, output: " + scenariosAnswer(healthVersion, galleryFeature) + " }\n" +
		"    - result: { status: ok, summary: S01 calls getVersion again, output: " + scenariosAnswer(ruledVersion, galleryFeature) + " }\n" +
		"  p-t001-implement:\n    - result: { status: ok, output: " + blockedAnswer(disputedReason, true) + " }\n" +
		"    - actions: [ { write: { path: api.txt, content: \"done\\n\" } } ]\n      result: { status: ok, summary: wrote api.txt, output: '{\"summary\": \"wrote api.txt\"}' }\n" +
		writeStep("p-t002-implement", "web.txt")
	return startRealms(t, realmsSetup{mode: mode, roles: config + defaultRoles, nodes: disputeNodes, script: withPlan(disputePlan(), "steps:\n"+steps), realms: disputeRealms(t),
		leaves: map[string]string{"repos/api": "helheim-go", "repos/web": "midgard-react"}, sandbox: &sandboxfake.Sandbox{}})
}

// The plan is not written again by a ruling, so readiness reads the kept plan against the contract and the scenarios
// written again, at the scenarios gate. While it finds problems, the page shows them in their own section, approval
// is refused, and the gate stops even where it would pass on its own (unattended with escalation: stop). A rejection
// runs both steps again; once they fit the plan, the page is clean and the gate passes.
func TestARulingWhoseContractDoesNotFitThePlanStopsAtTheGate(t *testing.T) {
	t.Parallel()
	for name, o := range map[string]struct{ mode, config string }{
		"key-points":                   {"key-points", ""},
		"unattended, escalation: stop": {"unattended", escalationStop},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := misfitRun(t, o.mode, o.config)
			toTaskOne(t, r)
			if err := Reject(bg, r, "p-t001-implement", Reason(theRuling)); err != nil {
				t.Fatal(err)
			}
			out, err := Advance(bg, r)
			if err != nil || out.Status != run.StatusStopped || out.Gate != "scenarios-gate" {
				t.Fatalf("Advance() = %+v, %v; want a stop at the scenarios gate, whose plan does not fit\n%s", out, err, ledgerText(t, r))
			}
			if text := ledgerText(t, r); lineWith(text, `"ygg.node.id":"scenarios-gate","event":"gate_pending","ygg.attempt":2`) < 0 {
				t.Errorf("the gate did not stop for a person:\n%s", text)
			}
			page := readFile(t, filepath.Join(r.Dir, "gates", "scenarios-gate-2.md"))
			unfit := strings.Index(page, "## The plan does not fit")
			if unfit < 0 || !strings.Contains(page[unfit:], "getVersion") || !strings.Contains(page[unfit:], "ygg run reject") {
				t.Fatalf("the gate's page lacks the plan's problems with getVersion, and what to do:\n%s", page)
			}
			if err := Approve(bg, r, "scenarios-gate", schema.Decisions{}); err == nil || !strings.Contains(err.Error(), "reject") {
				t.Fatalf("Approve() = %v; want a refusal that says to reject the gate with a reason", err)
			}
			if err := Reject(bg, r, "scenarios-gate", Reason("Task p-T001 builds getVersion: keep it.")); err != nil {
				t.Fatal(err)
			}
			out, err = Advance(bg, r)
			if o.mode == "key-points" {
				if err != nil || out.Status != run.StatusStopped || out.Gate != "scenarios-gate" {
					t.Fatalf("Advance() = %+v, %v; want a stop at the scenarios gate again\n%s", out, err, ledgerText(t, r))
				}
				page := readFile(t, filepath.Join(r.Dir, "gates", "scenarios-gate-3.md"))
				if strings.Contains(page, "## The plan does not fit") || !strings.Contains(page, "## What the ruling changed") {
					t.Fatalf("the page after the fix still shows problems, or not the change:\n%s", page)
				}
				if err := Approve(bg, r, "scenarios-gate", schema.Decisions{}); err != nil {
					t.Fatal(err)
				}
				out, err = Advance(bg, r)
			}
			if err != nil || out.Status != run.StatusDone {
				t.Fatalf("Advance() = %+v, %v; want done\n%s", out, err, ledgerText(t, r))
			}
			if r.State.Attempts["api-contract"] != 3 || r.State.Attempts["write-scenarios"] != 3 {
				t.Errorf("the contract ran %d sessions and the scenarios %d; want 3 each", r.State.Attempts["api-contract"], r.State.Attempts["write-scenarios"])
			}
			if p := promptOf(t, r, "api-contract-3"); !strings.Contains(p, theRuling) || !strings.Contains(p, "Task p-T001 builds getVersion: keep it.") {
				t.Errorf("the contract sent back at the gate lost the ruling or the gate's reason:\n%s", p)
			}
			if got := contractAt(t, r, "repos/api", "openapi.yaml"); got != ruledContract {
				t.Errorf("the API leaf's contract is %q; want the one that fits the plan", got)
			}
		})
	}
}

// A blocked answer without contract: true stays implementer-blocked, as before, in a run with a binding contract; and
// contract: true in a run with none is implementer-blocked too, since there is no binding contract to dispute.
func TestABlockedAnswerWithoutTheContractStaysImplementerBlocked(t *testing.T) {
	t.Parallel()
	t.Run("a run with a binding contract", func(t *testing.T) {
		t.Parallel()
		r := disputeRun(t, "key-points", blockedAnswer("The task names a page I was not given.", false))
		toTaskOne(t, r)
		if rec := r.State.Loops["p-t001-implement"]; rec.Escalation == nil || rec.Escalation.Reason != jormungandr.ReasonBlocked {
			t.Fatalf("escalation = %+v; want implementer-blocked", rec.Escalation)
		}
		if !Approvable(r) {
			t.Error("implementer-blocked takes an approval, as before")
		}
		if err := Reject(bg, r, "p-t001-implement", Reason("The page is in the design.")); err != nil {
			t.Fatal(err)
		}
		if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
			t.Fatalf("Advance() = %+v, %v; want done\n%s", out, err, ledgerText(t, r))
		}
		if r.State.Attempts["api-contract"] != 1 || r.State.Attempts["write-scenarios"] != 1 {
			t.Errorf("a rejection of implementer-blocked ran the contract %d times and the scenarios %d; want once each", r.State.Attempts["api-contract"], r.State.Attempts["write-scenarios"])
		}
		if got := strings.Join(taskEvents(t, r), ", "); got != "task_started p-t001, task_done p-t001, task_started p-t002, task_done p-t002" {
			t.Errorf("task events = %s; the task goes on in its loop, not again from its start", got)
		}
	})
	t.Run("a run with no binding contract", func(t *testing.T) {
		t.Parallel()
		blocked := `'{"blocked": {"reason": "no contract", "contract": true}}'`
		script := "steps:\n  build:\n    - result: { status: ok, output: " + blocked + " }\n  build-spec:\n    - result: { status: ok, report: [] }\n"
		r := startWith(t, setup{mode: "key-points", pack: unitCheck, nodes: typedLoop, script: script})
		if out, err := Advance(bg, r); err != nil || out.Status != run.StatusStopped || r.State.PendingGate != gungnir.GateEscalation {
			t.Fatalf("Advance() = %+v, %v; want a stop at escalation", out, err)
		}
		if rec := r.State.Loops["build"]; rec.Escalation == nil || rec.Escalation.Reason != jormungandr.ReasonBlocked {
			t.Fatalf("escalation = %+v; want implementer-blocked: the run binds no contract", rec.Escalation)
		}
	})
}

// rulingRun starts a sandboxed run of nodes in mode, with lines for factory.yaml before its roles (config), on the
// gallery's two leaves and plan. The contract step gives each of contracts in turn, as an answer; the scenarios step,
// where nodes have one, gives the scenarios as first written and then as written again. Task 1's implementer disputes
// the contract first, and builds its work in its next session; task 2's builds its work.
func rulingRun(t *testing.T, mode, config, nodes, plan string, contracts ...string) *run.Run {
	t.Helper()
	steps := "  api-contract:\n"
	for i, c := range contracts {
		steps += fmt.Sprintf("    - result: { status: ok, summary: answer %d, output: %s }\n", i+1, c)
	}
	steps += "  write-scenarios:\n    - result: { status: ok, summary: wrote the scenarios, output: " + scenariosAnswer(versionFeature, galleryFeature) + " }\n" +
		"    - result: { status: ok, summary: wrote the scenarios again, output: " + scenariosAnswer(ruledVersion, galleryFeature) + " }\n" +
		"    - result: { status: ok, summary: wrote the scenarios a third time, output: " + scenariosAnswer(ruledVersion, galleryFeature) + " }\n" +
		"  p-t001-implement:\n    - result: { status: ok, output: " + blockedAnswer(disputedReason, true) + " }\n" +
		"    - actions: [ { write: { path: api.txt, content: \"done\\n\" } } ]\n      result: { status: ok, summary: wrote api.txt, output: '{\"summary\": \"wrote api.txt\"}' }\n" +
		writeStep("p-t002-implement", "web.txt")
	return startRealms(t, realmsSetup{mode: mode, roles: config + defaultRoles, nodes: nodes, script: withPlan(plan, "steps:\n"+steps), realms: disputeRealms(t),
		leaves: map[string]string{"repos/api": "helheim-go", "repos/web": "midgard-react"}, sandbox: &sandboxfake.Sandbox{}})
}

// A contract step that answers blocked after a ruling stops at its publish node's external-input, as it does outside a
// dispute, and the run goes on: the person's answer runs the step again, with the ruling still in its rejection, and
// the ruling ends at the scenarios gate as before.
func TestABlockedContractAfterARulingStopsForAPerson(t *testing.T) {
	t.Parallel()
	blocked := `'{"blocked": {"reason": "The ruling does not say what the build is."}}'`
	r := rulingRun(t, "key-points", "", disputeNodes, disputePlan(), contractAnswer(scenarioContract), blocked, contractAnswer(ruledContract))
	toTaskOne(t, r)
	if err := Reject(bg, r, "p-t001-implement", Reason(theRuling)); err != nil {
		t.Fatal(err)
	}
	out, err := Advance(bg, r)
	if err != nil || out.Status != run.StatusStopped || out.Gate != "contract-docs" || r.State.PendingGate != gungnir.GateExternalInput {
		t.Fatalf("Advance() = %+v, %v, pending %s; want a stop at contract-docs for the blocked contract\n%s", out, err, r.State.PendingGate, ledgerText(t, r))
	}
	const answer = "The build is the commit's short hash."
	if err := Approve(bg, r, "contract-docs", Note(r, "contract-docs", answer)); err != nil {
		t.Fatal(err)
	}
	out, err = Advance(bg, r)
	if err != nil || out.Status != run.StatusStopped || out.Gate != "scenarios-gate" {
		t.Fatalf("Advance() = %+v, %v; want a stop at the scenarios gate\n%s", out, err, ledgerText(t, r))
	}
	if p := promptOf(t, r, "api-contract-3"); !strings.Contains(p, theRuling) || !strings.Contains(p, answer) {
		t.Errorf("the contract step, run again after its blocked answer, lost the ruling or the person's answer:\n%s", p)
	}
	if err := Approve(bg, r, "scenarios-gate", schema.Decisions{}); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want done\n%s", out, err, ledgerText(t, r))
	}
	if got := contractAt(t, r, "repos/api", "openapi.yaml"); got != ruledContract {
		t.Errorf("the API leaf's contract is %q; want the contract written after the answer", got)
	}
}

// noGateNodes is a graph with a binding contract and no scenarios step or gate: the contract, its publish, a planner
// that reads it, readiness and each task's loop, land and move.
var noGateNodes = "  - { id: api-contract, kind: agent, role: planner, prompt: p.md, scratch: true, input: [rejection], output: ygg.contract/v1 }\n" +
	"  - { id: contract-docs, kind: publish, from: api-contract, to: docs }\n" +
	strings.NewReplacer("input: [rejection, refusal], output: ygg.plan/v1", "input: [api-contract, rejection, refusal], output: ygg.plan/v1",
		"scenarios: true, input: [task, scenarios, rejection, refusal]", "input: [task, rejection, refusal]").Replace(scenarioNodes)

// noGatePlan is disputePlan with no scenarios: T001 builds getVersion in the API leaf, and T002 is in the web leaf.
func noGatePlan() string {
	return scenarioPlan(scenarioTask("p-T001", "repos/api", nil), scenarioTask("p-T002", "repos/web", nil))
}

// toDisputedLoop advances r, approving every stop before it, to the stop at task 1's loop.
func toDisputedLoop(t *testing.T, r *run.Run) {
	t.Helper()
	for range 10 {
		out, err := Advance(bg, r)
		if err != nil || out.Status != run.StatusStopped {
			t.Fatalf("Advance() = %+v, %v; want a stop\n%s", out, err, ledgerText(t, r))
		}
		if out.Gate == "p-t001-implement" {
			return
		}
		if err := Approve(bg, r, out.Gate, schema.Decisions{}); err != nil {
			t.Fatal(err)
		}
	}
	t.Fatalf("the run never stopped at task 1's loop\n%s", ledgerText(t, r))
}

// A ruling in a graph with no scenarios gate is never applied unseen: once the contract is written again, the walk
// stops at the loop's escalation again, whose page shows the ruling and the contract before and after it. Advancing
// again does not pass the stop, in any mode. Its approval writes the contract into both leaves and starts the task
// again.
func TestARulingWithNoScenariosGateStopsAtTheLoopAgain(t *testing.T) {
	t.Parallel()
	for name, o := range map[string]struct{ mode, config string }{
		"step-by-step":                 {"step-by-step", ""},
		"key-points":                   {"key-points", ""},
		"unattended, escalation: stop": {"unattended", escalationStop},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := rulingRun(t, o.mode, o.config, noGateNodes, noGatePlan(), contractAnswer(scenarioContract), contractAnswer(ruledContract))
			toDisputedLoop(t, r)
			if err := Reject(bg, r, "p-t001-implement", Reason(theRuling)); err != nil {
				t.Fatal(err)
			}
			for i := range 2 {
				out, err := Advance(bg, r)
				if err != nil || out.Status != run.StatusStopped || out.Gate != "p-t001-implement" || r.State.PendingGate != gungnir.GateEscalation {
					t.Fatalf("Advance() %d = %+v, %v, pending %s; want a stop at task 1's loop with the ruling\n%s", i+1, out, err, r.State.PendingGate, ledgerText(t, r))
				}
			}
			if r.State.Attempts["api-contract"] != 2 || r.State.Attempts["p-t001-implement"] != 1 {
				t.Errorf("attempts %v; want the contract written again, and the task not yet started again", r.State.Attempts)
			}
			if text := ledgerText(t, r); lineWith(text, `"ygg.node.id":"p-t001-implement","event":"gate_auto_passed"`) >= 0 || lineWith(text, `"ygg.node.id":"p-t001-implement","event":"gate_approved"`) >= 0 {
				t.Errorf("the ruling's stop passed without a person:\n%s", text)
			}
			// The graph has no init node: the leaves hold no contract until the ruling is applied.
			api, err := r.Leaf("repos/api")
			if err != nil {
				t.Fatal(err)
			}
			if got, err := api.Output(bg, "show", recordedAt(t, r, "repos/api")+":openapi.yaml"); err == nil {
				t.Errorf("the API leaf holds a contract before anyone approved the ruling:\n%s", got)
			}
			page := readFile(t, filepath.Join(r.Dir, r.State.Dispute.Page))
			wantRecorded(t, wantStopRecord(t, r), gungnir.SeenGateFile, filepath.ToSlash(r.State.Dispute.Page))
			for _, want := range []string{"## What the ruling changed", theRuling, disputedReason, "```yaml\n" + ruledContract + "```\n",
				"### The contract before the ruling", "```yaml\n" + scenarioContract + "```\n",
				"ygg run approve " + r.State.ID + " p-t001-implement", "ygg run reject " + r.State.ID + " p-t001-implement"} {
				if !strings.Contains(page, want) {
					t.Errorf("the ruling's page lacks %q:\n%s", want, page)
				}
			}
			if strings.Contains(strings.ToLower(page), "the scenarios") {
				t.Errorf("the ruling's page names scenarios in a graph that has none:\n%s", page)
			}
			if !Approvable(r) || !Rejectable(r) {
				t.Errorf("approvable %v, rejectable %v; want both", Approvable(r), Rejectable(r))
			}
			agreed := Note(r, "p-t001-implement", "The contract reads well.")
			if err := Approve(bg, r, "p-t001-implement", agreed); err != nil {
				t.Fatal(err)
			}
			wantGiven(t, r, gungnir.EventGateApproved, agreed)
			if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
				t.Fatalf("Advance() = %+v, %v; want done\n%s", out, err, ledgerText(t, r))
			}
			for leaf, file := range map[string]string{"repos/api": "openapi.yaml", "repos/web": "contracts/api.openapi.yaml"} {
				if got := contractAt(t, r, leaf, file); got != ruledContract {
					t.Errorf("%s's %s is %q; want the contract written again", leaf, file, got)
				}
			}
			if got := strings.Join(taskEvents(t, r), ", "); got != "task_started p-t001, task_started p-t001, task_done p-t001, task_started p-t002, task_done p-t002" {
				t.Errorf("task events = %s; want task 1 started again after the ruling", got)
			}
		})
	}
}

// The same, with a ruling whose contract drops the operation task 1 builds: readiness reads the kept plan against it,
// the page shows the problem and offers no approval, and approval is refused. A rejection is another ruling; once the
// contract fits, the stop takes an approval.
func TestARulingWithNoScenariosGateThatDoesNotFitThePlan(t *testing.T) {
	t.Parallel()
	r := rulingRun(t, "key-points", "", noGateNodes, noGatePlan(), contractAnswer(scenarioContract), contractAnswer(droppedContract), contractAnswer(ruledContract))
	toDisputedLoop(t, r)
	if err := Reject(bg, r, "p-t001-implement", Reason(theRuling)); err != nil {
		t.Fatal(err)
	}
	out, err := Advance(bg, r)
	if err != nil || out.Status != run.StatusStopped || out.Gate != "p-t001-implement" {
		t.Fatalf("Advance() = %+v, %v; want a stop at task 1's loop with the ruling\n%s", out, err, ledgerText(t, r))
	}
	page := readFile(t, filepath.Join(r.Dir, r.State.Dispute.Page))
	unfit := strings.Index(page, "## The plan does not fit")
	if unfit < 0 || !strings.Contains(page[unfit:], "getVersion") {
		t.Fatalf("the ruling's page lacks the plan's problem with getVersion:\n%s", page)
	}
	if strings.Contains(page, "ygg run approve") || !strings.Contains(page, "ygg run reject "+r.State.ID+" p-t001-implement") {
		t.Errorf("the page of a ruling that does not fit the plan offers an approval, or no rejection:\n%s", page)
	}
	if strings.Contains(strings.ToLower(page), "the scenarios") {
		t.Errorf("the ruling's page names scenarios in a graph that has none:\n%s", page)
	}
	if Approvable(r) || !Rejectable(r) {
		t.Errorf("approvable %v, rejectable %v; want only a rejection", Approvable(r), Rejectable(r))
	}
	if err := Approve(bg, r, "p-t001-implement", schema.Decisions{}); err == nil || !strings.Contains(err.Error(), "reject") {
		t.Fatalf("Approve() = %v; want a refusal that says to reject with a reason", err)
	}
	if err := Reject(bg, r, "p-t001-implement", Reason("Task p-T001 builds getVersion: keep it.")); err != nil {
		t.Fatal(err)
	}
	out, err = Advance(bg, r)
	if err != nil || out.Status != run.StatusStopped || out.Gate != "p-t001-implement" {
		t.Fatalf("Advance() = %+v, %v; want a stop at task 1's loop again\n%s", out, err, ledgerText(t, r))
	}
	if p := promptOf(t, r, "api-contract-3"); !strings.Contains(p, theRuling) || !strings.Contains(p, "Task p-T001 builds getVersion: keep it.") {
		t.Errorf("the contract sent back lost the ruling or the reason:\n%s", p)
	}
	if page := readFile(t, filepath.Join(r.Dir, r.State.Dispute.Page)); strings.Contains(page, "## The plan does not fit") {
		t.Errorf("the page after the fix still shows problems:\n%s", page)
	}
	if err := Approve(bg, r, "p-t001-implement", schema.Decisions{}); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want done\n%s", out, err, ledgerText(t, r))
	}
	if got := contractAt(t, r, "repos/web", "contracts/api.openapi.yaml"); got != ruledContract {
		t.Errorf("the web leaf's copy is %q; want the contract that fits the plan", got)
	}
}

// The scenarios gate of a ruling whose plan does not fit offers no approval on its page, and takes none.
func TestAnUnfitRulingsGateOffersOnlyARejection(t *testing.T) {
	t.Parallel()
	r := misfitRun(t, "key-points", "")
	toTaskOne(t, r)
	if err := Reject(bg, r, "p-t001-implement", Reason(theRuling)); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(bg, r); err != nil || out.Gate != "scenarios-gate" {
		t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
	}
	page := readFile(t, filepath.Join(r.Dir, "gates", "scenarios-gate-2.md"))
	if strings.Contains(page, "ygg run approve") || !strings.Contains(page, "ygg run reject "+r.State.ID+" scenarios-gate") {
		t.Errorf("the page offers an approval, or no rejection:\n%s", page)
	}
	if Approvable(r) || !Rejectable(r) {
		t.Errorf("approvable %v, rejectable %v; want only a rejection", Approvable(r), Rejectable(r))
	}
}

// A ruling that fails between its writes of the two leaves (here, the web leaf's copy cannot be written) fails the
// run; resumed, it does not put the task back a second time, and ends as one that did not fail.
func TestARulingThatFailsBetweenTheLeavesResumes(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root writes a read-only file")
	}
	r := disputeRun(t, "key-points", blockedAnswer(disputedReason, true))
	toTaskOne(t, r)
	if err := Reject(bg, r, "p-t001-implement", Reason(theRuling)); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(bg, r); err != nil || out.Gate != "scenarios-gate" {
		t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
	}
	if err := Approve(bg, r, "scenarios-gate", schema.Decisions{}); err != nil {
		t.Fatal(err)
	}
	web, err := r.Leaf("repos/web")
	if err != nil {
		t.Fatal(err)
	}
	// The run has no init node, so the copy is new to the web leaf: a folder it may not write to keeps it out.
	cp := filepath.Join(web.Dir(), "contracts")
	if err := os.Mkdir(cp, 0o555); err != nil {
		t.Fatal(err)
	}
	out, err := Advance(bg, r)
	if err != nil || out.Status != run.StatusFailed {
		t.Fatalf("Advance() = %+v, %v; want the run failed on the web leaf's copy\n%s", out, err, ledgerText(t, r))
	}
	if got := contractAt(t, r, "repos/api", "openapi.yaml"); got != ruledContract {
		t.Fatalf("the API leaf's contract is %q; want it written before the web leaf failed", got)
	}
	if err := os.Chmod(cp, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want done\n%s", out, err, ledgerText(t, r))
	}
	if got := contractAt(t, r, "repos/web", "contracts/api.openapi.yaml"); got != ruledContract {
		t.Errorf("the web leaf's copy is %q; want the contract written again", got)
	}
	l, err := r.Leaf("repos/api")
	if err != nil {
		t.Fatal(err)
	}
	if refs, _ := git.Run(bg, l.Dir(), "for-each-ref", "--format=%(refname)", "refs/ygg/"+r.State.ID+"/disputed/"); refs != "refs/ygg/"+r.State.ID+"/disputed/p-t001" {
		t.Errorf("the disputed work is kept on %q; want refs/ygg/%s/disputed/p-t001 alone", refs, r.State.ID)
	}
	if got := strings.Join(taskEvents(t, r), ", "); got != "task_started p-t001, task_started p-t001, task_done p-t001, task_started p-t002, task_done p-t002" {
		t.Errorf("task events = %s", got)
	}
}

// What readiness cannot read at a ruling's scenarios gate fails the run on the gate, as any other failure there does.
func TestARulingsReadinessThatCannotReadThePlanFailsTheGate(t *testing.T) {
	t.Parallel()
	r := disputeRun(t, "key-points", blockedAnswer(disputedReason, true))
	toTaskOne(t, r)
	if err := Reject(bg, r, "p-t001-implement", Reason(theRuling)); err != nil {
		t.Fatal(err)
	}
	plan := filepath.Join(r.Dir, filepath.FromSlash(r.State.Outputs["plan"].Path))
	if err := os.WriteFile(plan, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := Advance(bg, r)
	if err != nil || out.Status != run.StatusFailed || !strings.Contains(r.State.Error, "node scenarios-gate") {
		t.Fatalf("Advance() = %+v, %v, error %q; want the run failed at the scenarios gate", out, err, r.State.Error)
	}
}
