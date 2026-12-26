package engine

import (
	"crypto/sha256"
	"encoding/hex"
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

// The binding contract (change binding-contract-and-scenarios, CS-T04): a run whose graph has a node that writes
// ygg.contract/v1 publishes it to docs/contract/openapi.yaml, gives it to readiness, writes it into the API leaf and
// the web leaf's copy at init, and gives every leaf check its hash and the operations built so far.

// bindingContract is Example Studio's contract. Its health route's operationId is not getHealth, so a test sees that
// Odin reads the id from the contract.
const bindingContract = `openapi: 3.1.0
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
  /api/galleries:
    get:
      operationId: listGalleries
      responses: { "200": { description: the galleries } }
`

// boundTail is the graph after the planner: readiness, init, and each task's loop, land and move with acceptance.
const boundTail = `  - { id: ready, kind: tasks, from: plan, leaves: docs/leaves.yaml, back_to: plan }
  - { id: leaves, kind: init, from: docs/leaves.yaml, creates: true }
  - id: tasks
    kind: foreach
    over: tasks
    nodes:
      - { id: implement, kind: loop, realm: leaf, role: implementer, input: [task, rejection, refusal], output: ygg.implement/v1 }
      - { id: land, kind: merge, realm: leaf }
      - { id: move, kind: pointer, realm: leaf, acceptance: [accept] }
`

// boundNodes is a test-local graph with a contract step, its publication, a planner that reads it, and boundTail.
const boundNodes = `  - { id: contract, kind: agent, role: planner, prompt: p.md, scratch: true, input: [rejection], output: ygg.contract/v1 }
  - { id: contract-docs, kind: publish, from: contract, to: docs }
  - { id: plan, kind: agent, role: planner, prompt: p.md, scratch: true, input: [contract, rejection, refusal], output: ygg.plan/v1 }
` + boundTail

// unboundNodes is the same graph with no contract step, as software is.
const unboundNodes = `  - { id: plan, kind: agent, role: planner, prompt: p.md, scratch: true, input: [rejection, refusal], output: ygg.plan/v1 }
` + boundTail

// boundSection is what the input of a task in a run with a binding contract says of it (boundTask).
const boundSection = "The API's contract is binding"

// showsEnv is a shell command's start that prints the two variables a binding run gives a check.
const showsEnv = "echo ops=$YGG_OPERATIONS sha=$YGG_CONTRACT_SHA256; "

// boundRealms are the gallery's realms with a sandbox: the API realm owns the contract at openapi.yaml, the web realm
// keeps its copy at contracts/api.openapi.yaml and has the acceptance check accept. Every check prints what it is
// given. withContract false gives the API realm no contract of its own.
func boundRealms(withContract bool) []realmFiles {
	realms := galleryRealms()
	for i := range realms {
		realms[i].pack = strings.Replace(realms[i].pack, `"test -f `, `"`+showsEnv+`test -f `, 1)
		realms[i].pack += sandboxLeaves[strings.Index(sandboxLeaves, "sandbox:\n"):]
	}
	web, api := &realms[0], &realms[1]
	web.pack = strings.Replace(web.pack, "checks:\n", "checks:\n  contract: [\"true\"]\n  accept: [sh, -c, \""+strings.TrimSuffix(showsEnv, "; ")+"\"]\n", 1)
	web.pack = strings.Replace(web.pack, "  checks: [unit]\n", "  checks: [unit, contract]\n  contract_copy: { path: contracts/api.openapi.yaml, check: contract }\n", 1)
	web.pack += "  acceptance: { stack: " + acceptanceStack + " }\n"
	web.files["templates/leaf/contracts/api.openapi.yaml"] = "openapi: 3.1.0\n"
	if withContract {
		api.pack = strings.Replace(api.pack, "  checks: [unit]\n", "  checks: [unit]\n  contract: openapi.yaml\n", 1)
	}
	api.files["templates/leaf/openapi.yaml"] = "openapi: 3.1.0\n"
	return realms
}

// contractAnswer is the contract step's answer: text as a ygg.contract/v1 document, as a script's single-quoted output.
func contractAnswer(text string) string {
	raw, err := json.Marshal(schema.APIContract{OpenAPI: text})
	if err != nil {
		panic(err)
	}
	return "'" + strings.ReplaceAll(string(raw), "'", "''") + "'"
}

// boundPlan is two API tasks: T001 builds getVersion and T002, after it, listGalleries. With partial, T002 builds
// nothing, so listGalleries has no task.
func boundPlan(partial bool) string {
	one, two := taskOf("p-T001", "repos/api", "S"), taskOf("p-T002", "repos/api", "S", "p-T001")
	one.Operations = []string{"getVersion"}
	if !partial {
		two.Operations = []string{"listGalleries"}
	}
	return planOf(one, two)
}

// boundRun starts a sandboxed run of nodes on a project with no leaves, with the gallery's leaves file, whose
// scripted sessions are script's.
func boundRun(t *testing.T, nodes, script string, realms []realmFiles) (*run.Run, *sandboxfake.Sandbox) {
	t.Helper()
	fake := &sandboxfake.Sandbox{}
	r := startRealms(t, realmsSetup{mode: "unattended", nodes: nodes, script: script, realms: realms, sandbox: fake})
	if err := os.MkdirAll(filepath.Join(r.Project, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.Project, "docs", "leaves.yaml"), []byte(galleryLeaves), 0o644); err != nil {
		t.Fatal(err)
	}
	return r, fake
}

// implementers are the two tasks' implementers: the first writes the file the API's check looks for, and the second
// another, so each task moves the pointer.
var implementers = writeStep("p-t001-implement", "api.txt") + writeStep("p-t002-implement", "more.txt")

// checkLines are the lines that the checks of a task printed, by log file, for the logs of the run whose names start
// with prefix.
func checkLines(t *testing.T, r *run.Run, prefix string) map[string]string {
	t.Helper()
	logs, err := filepath.Glob(filepath.Join(r.Dir, "logs", prefix+"*.log"))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, l := range logs {
		b, err := os.ReadFile(l)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "ops=") {
				got[filepath.Base(l)] = line
			}
		}
	}
	return got
}

// wantChecksSaw checks that the loop, the land and the move's acceptance of the task whose node ids start with prefix
// ran, and that each check of it printed want.
func wantChecksSaw(t *testing.T, r *run.Run, prefix, want string) {
	t.Helper()
	got := checkLines(t, r, prefix)
	for _, log := range []string{prefix + "-implement-1-unit.log", prefix + "-land-1-unit.log", prefix + "-move-1-accept-midgard-react.log"} {
		if _, ok := got[log]; !ok {
			t.Errorf("no check printed its variables in %s; the logs: %v", log, got)
		}
	}
	for log, line := range got {
		if line != want {
			t.Errorf("%s: a check saw %q; want %q", log, line, want)
		}
	}
}

// The named test (CS-T04): a scripted run with a contract step.
func TestARunWithAContractStepBindsTheContract(t *testing.T) {
	t.Parallel()
	sum := sha256.Sum256([]byte(bindingContract))
	sha := hex.EncodeToString(sum[:])
	script := "steps:\n  contract:\n    - result: { status: ok, summary: wrote the contract, output: " + contractAnswer(bindingContract) + " }\n" +
		"  plan:\n    - result: { status: ok, summary: planned, output: " + boundPlan(true) + " }\n" +
		"    - result: { status: ok, summary: planned, output: " + boundPlan(false) + " }\n" + implementers
	r, fake := boundRun(t, boundNodes, script, boundRealms(true))
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
	}

	t.Run("Odin publishes the contract to docs/contract/openapi.yaml", func(t *testing.T) {
		// Byte for byte, in the working copy and in the commit: a trimmed read would let a changed space through.
		if got, err := os.ReadFile(filepath.Join(r.Project, "docs", "contract", "openapi.yaml")); err != nil || string(got) != bindingContract {
			t.Errorf("docs/contract/openapi.yaml = %q, %v; want the contract's bytes", got, err)
		}
		if got, err := git.Output(bg, r.Project, "show", "HEAD:docs/contract/openapi.yaml"); err != nil || string(got) != bindingContract {
			t.Errorf("HEAD:docs/contract/openapi.yaml = %q, %v; want the contract's bytes", got, err)
		}
		if prompt := promptOf(t, r, "plan-1"); !strings.Contains(prompt, "## Input: contract") || !strings.Contains(prompt, "operationId: listGalleries") {
			t.Errorf("the planner was not given the contract:\n%s", prompt)
		}
	})
	t.Run("readiness gets the contract", func(t *testing.T) {
		// The planner's input names listGalleries anyway: the refusal is what readiness alone says.
		if prompt := promptOf(t, r, "plan-2"); !strings.Contains(prompt, "no task builds the operation listGalleries") {
			t.Errorf("the plan that builds no listGalleries went back without saying so:\n%s", prompt)
		}
	})
	t.Run("both leaves hold the same bytes after init", func(t *testing.T) {
		for leaf, file := range map[string]string{"repos/api": "openapi.yaml", "repos/web": "contracts/api.openapi.yaml"} {
			recorded := recordedAt(t, r, leaf)
			l, err := r.Leaf(leaf)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := l.Output(bg, "show", recorded+":"+file); err != nil || string(got) != bindingContract {
				t.Errorf("%s: %s at the recorded commit = %q, %v; want the contract's bytes", leaf, file, got, err)
			}
		}
	})
	t.Run("the checks of task 1 see only its operations and the health operation", func(t *testing.T) {
		wantChecksSaw(t, r, "p-t001", "ops=healthCheck,getVersion sha="+sha)
		wantChecksSaw(t, r, "p-t002", "ops=healthCheck,getVersion,listGalleries sha="+sha)
		if len(fake.Execs) == 0 {
			t.Fatal("no command went through the sandbox")
		}
	})
	t.Run("a task's prompt lists its operations", func(t *testing.T) {
		prompt := promptOf(t, r, "p-t001-implement-1")
		if !strings.Contains(prompt, boundSection) || !strings.Contains(prompt, "- getVersion") || strings.Contains(prompt, "listGalleries") {
			t.Errorf("task 1's prompt does not list its operation alone, as binding:\n%s", prompt)
		}
	})
	t.Run("a check's record holds what the check was given", func(t *testing.T) {
		got := r.State.Leaves["repos/api"].Checked
		if len(got) == 0 || got[len(got)-1].Bound != sha+" healthCheck,getVersion,listGalleries" {
			t.Errorf("the API leaf has the records %+v; want unit's, with the contract's hash and task 2's operations", got)
		}
	})
}

// A run with no contract node behaves as today: no check is given either variable, and no task is told of a binding
// contract.
func TestARunWithNoContractStepSetsNeitherVariable(t *testing.T) {
	t.Parallel()
	plan := planOf(taskOf("p-T001", "repos/api", "S"), taskOf("p-T002", "repos/api", "S", "p-T001"))
	script := "steps:\n  plan:\n    - result: { status: ok, summary: planned, output: " + plan + " }\n" + implementers
	r, fake := boundRun(t, unboundNodes, script, boundRealms(true))
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
	}
	for _, c := range fake.Execs {
		for _, name := range []string{ContractEnv, OperationsEnv} {
			if _, ok := c.Env[name]; ok {
				t.Errorf("%v was given %s", c.Argv, name)
			}
		}
	}
	wantChecksSaw(t, r, "p-t001", "ops= sha=")
	// The answer's schema speaks of a binding contract in every run (blocked.contract): the task's section does not.
	if prompt := promptOf(t, r, "p-t001-implement-1"); strings.Contains(prompt, boundSection) {
		t.Errorf("a task of a run with no contract was told of a binding contract:\n%s", prompt)
	}
	if _, err := os.Stat(filepath.Join(r.Project, "docs", "contract")); !os.IsNotExist(err) {
		t.Errorf("docs/contract exists (%v)", err)
	}
	if got := r.State.Leaves["repos/api"].Checked; len(got) == 0 || got[0].Bound != "" {
		t.Errorf("the API leaf has the records %+v; want unit's, with no binding", got)
	}
}

// A binding contract that no leaf of the project owns is Odin's failure, not the planner's (CheckReady's
// ErrContractLeaf): the tasks node fails, and the plan does not go back to the planner.
func TestABindingContractWithNoLeafToOwnItFailsTheTasksNode(t *testing.T) {
	t.Parallel()
	script := "steps:\n  contract:\n    - result: { status: ok, summary: wrote the contract, output: " + contractAnswer(bindingContract) + " }\n" +
		"  plan:\n    - result: { status: ok, summary: planned, output: " + boundPlan(false) + " }\n" +
		"    - result: { status: ok, summary: planned, output: " + boundPlan(false) + " }\n"
	r, _ := boundRun(t, boundNodes, script, boundRealms(false))
	out, err := Advance(bg, r)
	if err != nil || out.Status != run.StatusFailed || out.Err == nil || !strings.Contains(out.Err.Error(), schema.ErrContractLeaf.Error()) {
		t.Fatalf("Advance() = %+v, %v; want the tasks node failed on the contract's leaf\n%s", out, err, ledgerText(t, r))
	}
	if _, err := os.Stat(filepath.Join(r.Dir, "transcripts", "plan-2.json")); !os.IsNotExist(err) {
		t.Errorf("the plan went back to the planner (%v)", err)
	}
	if strings.Contains(ledgerText(t, r), `"event":"repo_created"`) {
		t.Error("init ran")
	}
}

// The binding is read once for each contract the run kept, not once for each check: the same output gives the same
// binding, which every check after it reads.
func TestTheBindingIsReadOnceForEachKeptContract(t *testing.T) {
	t.Parallel()
	script := "steps:\n  contract:\n    - result: { status: ok, summary: wrote the contract, output: " + contractAnswer(bindingContract) + " }\n" +
		"  plan:\n    - result: { status: ok, summary: planned, output: " + boundPlan(false) + " }\n"
	r, _ := boundRun(t, boundNodes, script, boundRealms(false))
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusFailed {
		t.Fatalf("Advance() = %+v, %v; want the run past the contract step", out, err)
	}
	first, err := bindingOf(r)
	if err != nil || first == nil {
		t.Fatalf("bindingOf() = %v, %v", first, err)
	}
	if again, err := bindingOf(r); err != nil || again != first {
		t.Errorf("bindingOf() read the same kept contract again: %p, %v; want %p", again, err, first)
	}
	if first.sha256 != fmt.Sprintf("%x", sha256.Sum256([]byte(bindingContract))) || len(first.ops) != 3 {
		t.Errorf("binding = %+v; want the contract's hash and its three operations", first)
	}
}
