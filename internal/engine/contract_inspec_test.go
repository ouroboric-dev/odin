package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/routing"
	"github.com/ouroboric-dev/odin/internal/run"
)

// The API contract of "Example Studio" as the first task ships it: one operation.
const studioContract = "openapi: 3.0.3\ninfo: { title: Example Studio, version: 1.0.0 }\npaths:\n" +
	"  /api/health:\n    get:\n      responses:\n        \"200\": { description: ok }\n"

// The two operations the second task adds, as they stand in the leaf's contract.
const studioGalleries = "  /api/galleries:\n    get:\n      responses:\n        \"200\": { description: ok }\n" +
	"    post:\n      responses:\n        \"201\": { description: created }\n"

// A third operation, which no task's contract text holds.
const studioThird = "  /api/galleries/{id}:\n    delete:\n      responses:\n        \"204\": { description: gone }\n"

// The second task's contract text, as the plan gives it: an OpenAPI document as JSON, with its two operations.
const studioGalleriesText = `{"openapi": "3.0.3", "info": {"title": "galleries", "version": "1.0.0"}, "paths": {"/api/galleries": {` +
	`"get": {"responses": {"200": {"description": "ok"}}}, "post": {"responses": {"201": {"description": "created"}}}}}}`

// fakeOasdiff answers every comparison alike.
type fakeOasdiff struct {
	delta routing.Delta
	err   error
}

func (f fakeOasdiff) Diff(context.Context, []byte, []byte) (routing.Delta, error) {
	return f.delta, f.err
}

func withOasdiff(t *testing.T, d routing.Differ) {
	old := contractDiffer
	contractDiffer = d
	t.Cleanup(func() { contractDiffer = old })
}

// studioRun is a plan of two tasks in the API leaf of "Example Studio", whose contract the web leaf reads.
// p-T001 ships the contract, and has no contract text. p-T002 has the text of two operations, and its implementer
// writes second into the leaf's contract and the files of extra beside it. The run is in key-points mode and
// stands after the approval of p-T001's contract gate, which a contract that is new in its move always needs.
func studioRun(t *testing.T, d routing.Differ, second string, extra ...string) *run.Run {
	t.Helper()
	return studioRunWith(t, d, 0, []string{"web"}, second, extra...)
}

// studioRunWith is studioRun with an index that left leftOut repositories out and knows readers of the contract.
func studioRunWith(t *testing.T, d routing.Differ, leftOut int, readers []string, second string, extra ...string) *run.Run {
	t.Helper()
	withOasdiff(t, d)
	second2 := "        - write: { path: api.openapi.yaml, content: " + quote(second) + " }\n"
	for _, f := range extra {
		second2 += "        - write: { path: " + f + ", content: \"a: 1\\n\" }\n"
	}
	script := "steps:\n  p-t001-implement:\n    - actions:\n" +
		"        - write: { path: api.txt, content: \"done\\n\" }\n" +
		"        - write: { path: api.openapi.yaml, content: " + quote(studioContract) + " }\n" +
		"      result: { status: ok, summary: shipped the contract, output: '{\"summary\": \"done\"}' }\n" +
		"  p-t002-implement:\n    - actions:\n" + second2 +
		"      result: { status: ok, summary: added the galleries, output: '{\"summary\": \"done\"}' }\n"
	galleries := taskOf("p-T002", "repos/api", "S", "p-T001")
	galleries.Contract = studioGalleriesText
	r := startRealms(t, realmsSetup{mode: "key-points", nodes: contractTaskShape, script: withPlan(planOf(taskOf("p-T001", "repos/api", "S"), galleries), script),
		realms: []realmFiles{recipeRealm("midgard-react", "0.1.0", "web.txt", "Web implementer prompt."), recipeRealm("helheim-go", "0.2.0", "api.txt", "API implementer prompt.")},
		leaves: map[string]string{"repos/api": "helheim-go", "repos/web": "midgard-react"}})
	imp := &routing.Impact{Schema: routing.ImpactSchema, Bound: "lower", Contracts: []routing.ContractEntry{
		{ID: "contract:repos/api/api.openapi.yaml", Path: "repos/api/api.openapi.yaml", Owner: "repos/api",
			Readers: routing.Reached{Extracted: readers, Inferred: []string{}}}},
		Reach: map[string]routing.Reached{}, InferredEdges: []routing.Edge{}, LeftOut: leftOut}
	if err := routing.WriteImpact(r.Project, imp); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", routing.ImpactFile}, {"commit", "-q", "-m", "the impact index"}} {
		if _, err := git.Run(bg, r.Project, args...); err != nil {
			t.Fatal(err)
		}
	}
	out, err := Advance(bg, r)
	if err != nil || out.Status != run.StatusStopped || out.Gate != "p-t001-contract-gate" {
		t.Fatalf("Advance() = %+v, %v; want a stop at the first task's contract gate: its contract is new in the move", out, err)
	}
	first := contractGateFile(t, r, "p-t001-contract-gate-1.md")
	for _, want := range []string{"stopped for a decision", "- In the approved spec: no: the task has no contract text"} {
		if !strings.Contains(first, want) {
			t.Fatalf("the first task's gate file lacks %q:\n%s", want, first)
		}
	}
	if err := Approve(bg, r, "p-t001-contract-gate", Note(r, "p-t001-contract-gate", "the first contract of the leaf")); err != nil {
		t.Fatal(err)
	}
	return r
}

// contractGateFile is a gate file of the run, by its name.
func contractGateFile(t *testing.T, r *run.Run, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.Dir, "gates", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Review focus: this is the one case in which the pointer-contract gate opens by itself on a contract that a
// leaf reads (spec §3.4, §7.1).
// serial: withOasdiff swaps the package variable contractDiffer.
func TestATaskThatAddsTheOperationsOfItsContractTextPassesItsContractGate(t *testing.T) {
	r := studioRun(t, fakeOasdiff{delta: routing.Delta{Changed: true}}, studioContract+studioGalleries)
	out, err := Advance(bg, r)
	if err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want the run done: the second task's contract change is in its contract text", out, err)
	}
	if got, _ := git.Run(bg, r.Project, "rev-parse", "HEAD:repos/api"); got != mainOfLeaf(t, r, "repos/api") {
		t.Error("the pointer did not move to the second task's work")
	}
	file := contractGateFile(t, r, "p-t002-contract-gate-1.md")
	for _, want := range []string{"passed automatically", "- Verdict: fail", "[web] read by extracted edges",
		"- In the approved spec: yes: the contract text of task p-T002 holds every operation the move adds, the move removes none and oasdiff reports no breaking change",
		"- Operation added: GET /api/galleries (repos/api/api.openapi.yaml)", "- Operation added: POST /api/galleries (repos/api/api.openapi.yaml)"} {
		if !strings.Contains(file, want) {
			t.Errorf("the gate file lacks %q:\n%s", want, file)
		}
	}
	text := ledgerText(t, r)
	for _, want := range []string{`in the approved spec: the contract text of task p-T002 holds the 2 operation(s) the move adds (GET /api/galleries (repos/api/api.openapi.yaml), POST /api/galleries (repos/api/api.openapi.yaml))`,
		`"ygg.node.id":"p-t002-contract-gate","event":"gate_auto_passed"`} {
		if !strings.Contains(text, want) {
			t.Errorf("the ledger lacks %s:\n%s", want, text)
		}
	}
	if n := strings.Count(text, `"event":"gate_pending"`); n != 1 {
		t.Errorf("the run stopped at %d gates, want only the first task's", n)
	}
}

// serial: withOasdiff swaps the package variable contractDiffer.
func TestAContractChangeOutsideTheTasksContractTextStillStops(t *testing.T) {
	notBreaking := fakeOasdiff{delta: routing.Delta{Changed: true}}
	for _, c := range []struct {
		name   string
		d      routing.Differ
		second string
		extra  []string
		want   string // in the gate file
	}{
		{"a third operation", notBreaking, studioContract + studioGalleries + studioThird, nil,
			"- In the approved spec: no: repos/api/api.openapi.yaml: the move adds DELETE /api/galleries/{id}, which the task's contract text does not hold"},
		{"a removed operation", notBreaking, strings.Replace(studioContract, "/api/health", "/api/ready", 1) + studioGalleries, nil,
			"- In the approved spec: no: repos/api/api.openapi.yaml: the move removes GET /api/health"},
		{"a breaking change", fakeOasdiff{delta: routing.Delta{Changed: true, Breaking: true}}, studioContract + studioGalleries, nil,
			"- In the approved spec: no: repos/api/api.openapi.yaml: oasdiff reports a breaking change"},
		{"no oasdiff on the host", nil, studioContract + studioGalleries, nil,
			"- In the approved spec: no: no oasdiff on the host"},
		{"an oasdiff that fails", fakeOasdiff{err: os.ErrDeadlineExceeded}, studioContract + studioGalleries, nil,
			"- In the approved spec: no: repos/api/api.openapi.yaml: oasdiff could not compare the contract"},
		{"a contract that is not OpenAPI", notBreaking, "paths: [", nil,
			"- In the approved spec: no: repos/api/api.openapi.yaml: the contract can't be read as OpenAPI"},
		{"a YAML file beside the contract", notBreaking, studioContract + studioGalleries, []string{"schemas.yaml"},
			"- Verdict: escalate"},
	} {
		r := studioRun(t, c.d, c.second, c.extra...)
		out, err := Advance(bg, r)
		if err != nil || out.Status != run.StatusStopped || out.Gate != "p-t002-contract-gate" || r.State.PendingGate != gungnir.GatePointerContract {
			t.Fatalf("%s: Advance() = %+v, %v; want a stop at the second task's contract gate", c.name, out, err)
		}
		file := contractGateFile(t, r, "p-t002-contract-gate-1.md")
		for _, want := range []string{"stopped for a decision", c.want} {
			if !strings.Contains(file, want) {
				t.Errorf("%s: the gate file lacks %q:\n%s", c.name, want, file)
			}
		}
		if strings.Contains(file, "- In the approved spec: yes") || strings.Contains(file, "- Operation added:") {
			t.Errorf("%s: the gate file says the change is in the approved spec:\n%s", c.name, file)
		}
		if r.State.Features[1].Status == schema.TaskBlocked || r.State.Features[1].Status == schema.TaskDone {
			t.Errorf("%s: the second task is %s before a person decided", c.name, r.State.Features[1].Status)
		}
	}
}

// A public index that left repositories out does not know who reads a contract. That alone does not stop a change that the approved spec holds,
// since a person approved it there. Every other change stops.
// serial: withOasdiff swaps the package variable contractDiffer.
func TestAChangeWithReadersThatTheIndexDoesNotNameIsAskedOfTheSpec(t *testing.T) {
	notBreaking := fakeOasdiff{delta: routing.Delta{Changed: true}}
	for _, c := range []struct {
		name   string
		d      routing.Differ
		second string
		extra  []string
		want   string // in the gate file
		done   bool
	}{
		{"in the spec", notBreaking, studioContract + studioGalleries, nil, "- In the approved spec: yes: the contract text of task p-T002", true},
		{"a change that adds no operation", notBreaking, studioContract + "# A note.\n", nil, "- In the approved spec: no: the move adds no operation", false},
		{"a third operation", notBreaking, studioContract + studioGalleries + studioThird, nil, "- In the approved spec: no: repos/api/api.openapi.yaml: the move adds DELETE", false},
		{"a breaking change", fakeOasdiff{delta: routing.Delta{Changed: true, Breaking: true}}, studioContract + studioGalleries, nil, "- In the approved spec: no: repos/api/api.openapi.yaml: oasdiff reports", false},
		{"no oasdiff on the host", nil, studioContract + studioGalleries, nil, "- In the approved spec: no: no oasdiff on the host", false},
		{"a YAML file beside the contract", notBreaking, studioContract + studioGalleries, []string{"schemas.yaml"}, "repos/api/schemas.yaml: a YAML or JSON file under the folder", false},
	} {
		r := studioRunWith(t, c.d, 2, []string{}, c.second, c.extra...)
		out, err := Advance(bg, r)
		if err != nil || (out.Status == run.StatusDone) != c.done || !c.done && out.Gate != "p-t002-contract-gate" {
			t.Fatalf("%s: Advance() = %+v, %v; want it done: %v", c.name, out, err, c.done)
		}
		file := contractGateFile(t, r, "p-t002-contract-gate-1.md")
		for _, want := range []string{"- Verdict: escalate", c.want} {
			if !strings.Contains(file, want) {
				t.Errorf("%s: the gate file lacks %q:\n%s", c.name, want, file)
			}
		}
	}
}

// A gate that is in no task lands no task's work, so no contract text can open it.
// serial: withOasdiff swaps the package variable contractDiffer.
func TestAContractGateOutsideATaskIsNeverInTheApprovedSpec(t *testing.T) {
	withOasdiff(t, fakeOasdiff{delta: routing.Delta{Changed: true}})
	r := startPack(t, "key-points", "", packChecks, contractNodes, scriptWriting("api.openapi.yaml"))
	shipIndex(t, r, routing.Reached{Extracted: []string{"web"}})
	out, err := Advance(bg, r)
	if err != nil || out.Status != run.StatusStopped || out.Gate != "contract-gate" {
		t.Fatalf("Advance() = %+v, %v; want a stop at the gate", out, err)
	}
	if file := contractGateFile(t, r, "contract-gate-1.md"); !strings.Contains(file, "- In the approved spec: no: the gate is in no task") {
		t.Errorf("the gate file does not say why the change is not in the approved spec:\n%s", file)
	}
}
