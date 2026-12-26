package engine

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/delivery"
	"github.com/ouroboric-dev/odin/internal/run"
)

// The nodes of a change of several repositories, and its planner's answers but the plan.
const (
	deltaNodes = "  - { id: proposal, kind: agent, role: planner, prompt: p.md, scratch: true, input: [rejection], output: ygg.proposal/v1 }\n" +
		"  - { id: proposal-docs, kind: publish, from: proposal, to: docs, layout: change }\n" +
		"  - { id: spec, kind: agent, role: planner, prompt: p.md, scratch: true, input: [rejection, refusal], output: ygg.delta/v1 }\n" +
		"  - { id: spec-docs, kind: publish, from: spec, to: docs, layout: change }\n"
	partNodes = `  - id: tasks
    kind: foreach
    over: tasks
    nodes:
      - { id: implement, kind: loop, realm: leaf, role: implementer, input: [rejection, refusal], output: ygg.implement/v1 }
      - { id: feature-gate, kind: gate, gate: feature }
      - { id: land, kind: merge, realm: leaf }
      - { id: move, kind: pointer, realm: leaf }
`
)

// brokenSteps are the sessions of an implementer whose task is given up.
func brokenSteps(node string) string {
	return "  " + node + ":\n" + strings.Repeat("    - actions: [ "+write("broken.txt", "x")+" ]\n      result: { status: ok, summary: wrote it, output: '{\"summary\": \"wrote it\"}' }\n", 3)
}

// partsSetup is a run of p in a copy of a project with the repositories of fourRepositories, and no sandbox. The files that
// one part needs of another are there from the start, but for the one that each task writes. more changes the setup.
func partsSetup(t *testing.T, mode string, p schema.Plan, steps string, more ...func(*realmsSetup)) realmsSetup {
	t.Helper()
	delta := "  proposal:\n    - result: { status: ok, summary: wrote the proposal, output: '" + strings.ReplaceAll(proposalDoc, "repos/app", api) + "' }\n" +
		"  spec:\n    - result: { status: ok, summary: wrote the delta, output: '" + deltaWith("The home page shows the opening hours.", `"`+api+`"`) + "' }\n"
	realms := map[string]string{api: "go", web: "go", lib: "go", report: "go"}
	o := realmsSetup{mode: mode, nodes: deltaNodes + planScratch + readyParts + planGate + partNodes, script: withPlan(scripted(t, p), "steps:\n"+delta+steps),
		realms: []realmFiles{recipeRealm("go", "0.1.0", "built.txt && ! test -f broken.txt", "Build it.")}, leaves: realms, consumes: map[string][]string{web: {api}},
		work: t.TempDir(), built: func(project string) { withLeaves(t, project, api, web, lib, report) }}
	o.leafFiles = map[string]map[string]string{}
	for _, part := range p.Parts {
		for _, n := range part.Needs {
			for _, f := range n.Files {
				if o.leafFiles[n.Repository] == nil {
					o.leafFiles[n.Repository] = map[string]string{}
				}
				if f != "built.txt" {
					o.leafFiles[n.Repository][f] = "from before\n"
				}
			}
		}
	}
	for _, change := range more {
		change(&o)
	}
	return o
}

// runInParts is that run at the first task of the plan. The node that reads such a plan refuses a run with no sandbox, so the test
// takes that step for it.
func runInParts(t *testing.T, mode string, p schema.Plan, steps string, more ...func(*realmsSetup)) *run.Run {
	t.Helper()
	r := startRealms(t, partsSetup(t, mode, p, steps, more...))
	if !severalRepositories(p) {
		return r
	}
	was := r.Sandbox
	r.Sandbox = nil
	out, err := Advance(bg, r)
	if err != nil || out.Err == nil || !strings.Contains(out.Err.Error(), "a run with no sandbox pushes nothing") {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	r.Sandbox = was
	ordered := order(orderParts(r.Setup.Project.Umbrella, p.Parts))
	fs := schema.FeaturesFromPlan(p)
	slices.SortStableFunc(fs, func(a, b schema.Feature) int {
		return cmp.Compare(slices.Index(ordered, a.Layer), slices.Index(ordered, b.Layer))
	})
	for _, f := range fs {
		r.State.Features = append(r.State.Features, schema.FeatureRecord{Feature: f, Status: schema.TaskTodo})
	}
	r.State.Parts = partRecords(r.Setup.Project.Umbrella, p)
	r.State.Position += 2 // past the plan gate too, which only a run with a sandbox passes
	if err := writeFeatures(r); err != nil {
		t.Fatal(err)
	}
	return r
}

// entries are the entries of the run's delivery.json, each as "<path> <state>", and its spec.md.
func entries(t *testing.T, r *run.Run) (repos map[string]schema.DeliveredRepo, all, spec string) {
	t.Helper()
	repos, err := delivery.Recorded(r.Dir, r.State.ID)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for path, e := range repos {
		lines = append(lines, path+" "+e.State)
	}
	slices.Sort(lines)
	text, err := os.ReadFile(filepath.Join(r.Dir, delivery.SpecFile))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return repos, strings.Join(lines, ", "), string(text)
}

// branchIn is the commit of the run's branch in the operator's repository at path, "" for none.
func branchIn(t *testing.T, r *run.Run, path string) string {
	t.Helper()
	return gitOut(t, filepath.Join(r.Operator, path), "for-each-ref", "--format=%(objectname)", "refs/heads/"+run.Branch(r.State.ID))
}

// partsDelivered are the repositories that the ledger says were delivered.
func partsDelivered(t *testing.T, r *run.Run) string {
	t.Helper()
	var all []string
	for _, e := range eventsNamed(t, r, gungnir.EventPartDelivered) {
		if e.Commit != r.State.Leaves[e.Repository].Landed {
			t.Errorf("the ledger says that %s was delivered at %q, and %q landed", e.Repository, e.Commit, r.State.Leaves[e.Repository].Landed)
		}
		all = append(all, e.Repository)
	}
	return strings.Join(all, ", ")
}

// A part is in the operator's repository once its last task is over, and the run goes on with the next one.
func TestARunGoesOnAfterADelivery(t *testing.T) {
	t.Parallel()
	inTwoParts := func() schema.Plan {
		p := planInParts(partOf(web, needs(api)), partOf(api)) // the tasks are web 1, api 2
		p.Tasks = append(p.Tasks, taskOf("p-T003", api, "S", "p-T002"))
		return p
	}
	steps := writeStep("p-t001-implement", "built.txt") + writeStep("p-t002-implement", "built.txt") + writeStep("p-t003-implement", "more.txt")
	t.Run("the next part is being built", func(t *testing.T) {
		t.Parallel()
		r := runInParts(t, "step-by-step", inTwoParts(), steps)
		next := func(gate string) {
			t.Helper()
			if out, err := Advance(bg, r); err != nil || out.Status != run.StatusStopped || out.Gate != gate {
				t.Fatalf("Advance() = %+v, %v; want a stop at %s\n%s", out, err, gate, ledgerText(t, r))
			}
		}
		approve := func(gate string) {
			t.Helper()
			if err := Approve(bg, r, gate, Note(r, gate, "")); err != nil {
				t.Fatal(err)
			}
		}
		next("p-t002-feature-gate")
		approve("p-t002-feature-gate")
		next("p-t003-feature-gate")
		if _, all, spec := entries(t, r); all != "" || spec != "" || branchIn(t, r, api) != "" {
			t.Errorf("before the last task of the part, delivery.json has %q, and spec.md is %q", all, spec)
		}
		approve("p-t003-feature-gate")
		next("p-t001-feature-gate")
		_, all, spec := entries(t, r)
		if landed := r.State.Leaves[api].Landed; all != api+" delivered" || landed == "" || branchIn(t, r, api) != landed {
			t.Errorf("delivery.json has %q and the branch is at %q; want %s alone, at %q", all, branchIn(t, r, api), api, landed)
		}
		if branchIn(t, r, web) != "" || branchIn(t, r, ".") != "" {
			t.Error("a branch of the next part, or of the project, is there already")
		}
		ref := r.State.Outputs["spec"]
		if want := string(readProject(t, r, ref.View)); spec != want || !strings.Contains(spec, "opening hours") {
			t.Errorf("spec.md is\n%s\nwant the published delta\n%s", spec, want)
		}
		approve("p-t001-feature-gate")
		if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
			t.Fatalf("Advance() = %+v, %v", out, err)
		}
		// The command that ends the run delivers the last part, as it does for every run.
		if _, all, _ := entries(t, r); all != api+" delivered" || partsDelivered(t, r) != api {
			t.Errorf("at the end delivery.json has %q, and the ledger %q", all, partsDelivered(t, r))
		}
	})
	t.Run("a branch that a person made", func(t *testing.T) {
		t.Parallel()
		r := runInParts(t, "unattended", inTwoParts(), steps)
		theirs := gitOut(t, filepath.Join(r.Operator, api), "rev-parse", "HEAD")
		gitOut(t, filepath.Join(r.Operator, api), "update-ref", "refs/heads/"+run.Branch(r.State.ID), theirs)
		if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
			t.Fatalf("Advance() = %+v, %v", out, err)
		}
		repos, all, _ := entries(t, r)
		if all != api+" pending" || !strings.Contains(repos[api].Reason, theirs) || branchIn(t, r, api) != theirs || partsDelivered(t, r) != "" {
			t.Errorf("delivery.json has %+v, and the ledger %q", repos, partsDelivered(t, r))
		}
	})
	t.Run("a plan of one repository", func(t *testing.T) {
		t.Parallel()
		p := planInParts(partOf(api))
		p.Parts = nil
		r := runInParts(t, "unattended", p, writeStep("p-t001-implement", "built.txt"))
		if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
			t.Fatalf("Advance() = %+v, %v", out, err)
		}
		if _, all, spec := entries(t, r); all != "" || spec != "" || partsDelivered(t, r) != "" {
			t.Errorf("before its command delivers it, delivery.json has %q, spec.md is %q, the ledger has %q", all, spec, partsDelivered(t, r))
		}
	})
	t.Run("the delivery cannot be written", func(t *testing.T) {
		t.Parallel()
		r := runInParts(t, "unattended", inTwoParts(), steps)
		file := filepath.Join(r.Dir, schema.DeliveryFile)
		if err := os.Mkdir(file, 0o700); err != nil {
			t.Fatal(err)
		}
		out, err := Advance(bg, r)
		if err != nil || out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), file) {
			t.Fatalf("Advance() = %+v, %v; want a failed run that names %s", out, err, file)
		}
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
		if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
			t.Fatalf("the resume: Advance() = %+v, %v", out, err)
		}
		if _, all, _ := entries(t, r); all != api+" delivered" {
			t.Errorf("after the resume delivery.json has %q", all)
		}
	})
}

// A part with a task that was given up waits in the copy while another part needs it. One that nobody needs is delivered.
func TestAGivenUpTaskHoldsThePart(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(lib), partOf(web, needs(api)))
	p.Tasks = append(p.Tasks, taskOf("p-T004", api, "S", "p-T001"), taskOf("p-T005", lib, "S"))
	r := runInParts(t, "unattended", p, brokenSteps("p-t004-implement")+
		"    - actions: [ "+write("built.txt", "mended")+" ]\n      result: { status: ok, summary: mended it, output: '{\"summary\": \"mended it\"}' }\n"+
		writeStep("p-t001-implement", "built.txt")+writeStep("p-t002-implement", "built.txt")+brokenSteps("p-t005-implement")+writeStep("p-t003-implement", "built.txt"))
	standsAt(t, r, web, api)
	wantStatuses(t, r, "at the stop", map[string]schema.TaskStatus{"p-T001": schema.TaskDone, "p-T004": schema.TaskBlocked, "p-T002": schema.TaskDone, "p-T005": schema.TaskBlocked})
	if _, all, _ := entries(t, r); all != lib+" delivered" || branchIn(t, r, api) != "" || branchIn(t, r, lib) != r.State.Leaves[lib].Landed || partsDelivered(t, r) != lib {
		t.Errorf("delivery.json has %q, and the ledger %q; want %s alone", all, partsDelivered(t, r), lib)
	}
	operator := r.Operator
	r = reopenForRetry(t, r)
	r.Operator = operator
	if _, _, err := Retry(bg, r, "p-T004", ""); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("after the retry: Advance() = %+v, %v", out, err)
	}
	if _, all, _ := entries(t, r); all != api+" delivered, "+lib+" delivered" || branchIn(t, r, api) != r.State.Leaves[api].Landed || partsDelivered(t, r) != lib+", "+api {
		t.Errorf("after the retry delivery.json has %q, and the ledger %q", all, partsDelivered(t, r))
	}
}

// spec.md is the delta, or the proposal of a graph that has no delta.
func TestTheSpecOfAPart(t *testing.T) {
	t.Parallel()
	r := start(t, "unattended", "", changeNodes, changeScript)
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	want := func(node string) {
		t.Helper()
		got, err := approvedSpec(r)
		if view := string(readProject(t, r, r.State.Outputs[node].View)); err != nil || string(got) != view {
			t.Errorf("approvedSpec() = %q, %v; want the view of %s, %q", got, err, node, view)
		}
	}
	want("spec")
	delete(r.State.Outputs, "spec")
	want("proposal")
	delete(r.State.Outputs, "proposal")
	if got, err := approvedSpec(r); got != nil || err != nil {
		t.Errorf("approvedSpec() = %q, %v, and nothing was published", got, err)
	}
}
