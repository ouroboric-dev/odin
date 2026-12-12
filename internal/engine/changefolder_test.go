package engine

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
	"github.com/ouroboric-dev/odin/internal/views"
)

// The publish layout change (change graph spec §3.7, CG-T10): a change's proposal, delta and plan go into one change
// folder of the project, named for the run's start date and the proposal's slug.

// The typed outputs of a change, as a test's planners hand them back.
const (
	proposalDoc = `{"title": "Show the opening hours", "slug": "opening-hours", "why": "Visitors of Example Studio cannot see when it is open.", ` +
		`"changes": ["The home page shows the opening hours."], "unchanged": ["The booking form stays as it is."], "leaves": ["repos/app"], ` +
		`"success": ["A visitor sees the hours on the home page."], "risks": [], "decisions": [], ` +
		`"open_questions": [{"id": "q1", "question": "Are holidays listed?", "who_can_answer": "The studio owner"}]}`
	deltaDoc = `{"title": "Show the opening hours", "requirements": [{"id": "R1", "kind": "added", "where": "v0 spec §4.2", ` +
		`"text": "The home page shows the opening hours."}], "leaves": ["repos/app"]}`
)

// deltaWith is a delta whose one requirement reads text, naming leaves (a JSON list's items).
func deltaWith(text, leaves string) string {
	return `{"title": "Show the opening hours", "requirements": [{"id": "R1", "kind": "added", "where": "v0 spec §4.2", "text": "` + text +
		`"}], "leaves": [` + leaves + `]}`
}

// changeNodes are a change's three planners and their publications, with layout change.
const changeNodes = "  - { id: proposal, kind: agent, role: planner, prompt: p.md, scratch: true, input: [rejection], output: ygg.proposal/v1 }\n" +
	"  - { id: proposal-docs, kind: publish, from: proposal, to: docs, layout: change }\n" +
	"  - { id: spec, kind: agent, role: planner, prompt: p.md, scratch: true, input: [proposal, rejection, refusal], output: ygg.delta/v1 }\n" +
	"  - { id: spec-docs, kind: publish, from: spec, to: docs, layout: change }\n" +
	"  - { id: plan, kind: agent, role: planner, prompt: p.md, scratch: true, input: [spec, proposal, rejection], output: ygg.plan/v1 }\n" +
	"  - { id: plan-docs, kind: publish, from: plan, to: docs, layout: change }\n"

const changeScript = "steps:\n" +
	"  proposal:\n    - result: { status: ok, summary: wrote the proposal, output: '" + proposalDoc + "' }\n" +
	"  spec:\n    - result: { status: ok, summary: wrote the delta, output: '" + deltaDoc + "' }\n" +
	"  plan:\n    - result: { status: ok, summary: wrote the plan, output: '" + planDone + "' }\n"

// changeDir is the change folder of the test's proposal, started on the test's day.
const changeDir = "docs/2-engineering/changes/2026-10-24-opening-hours/"

// startedOn sets the run's start, the date of its change folder, to the test's day.
func startedOn(r *run.Run) {
	r.State.Created = time.Date(2026, 10, 24, 21, 0, 0, 0, time.UTC)
}

func TestTheChangeLayoutPublishesThreeDocumentsInOneFolder(t *testing.T) {
	t.Parallel()
	r := start(t, "unattended", "", changeNodes, changeScript)
	startedOn(r)
	onDay(r)
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
	}
	// Each publish commits its output's JSON and its view in the change folder, in a commit of its own.
	want := map[string]string{
		"proposal-docs": changeDir + "proposal.json\n" + changeDir + "proposal.md",
		"spec-docs":     changeDir + "delta.json\n" + changeDir + "delta.md",
		"plan-docs":     changeDir + "plan.json\n" + changeDir + "tasks.md",
	}
	if got := publishCommits(t, r); !reflect.DeepEqual(got, want) {
		t.Errorf("the publish commits hold %q, want %q", got, want)
	}
	if _, err := os.Stat(filepath.Join(r.Project, filepath.FromSlash(changeDir), "plan.md")); err == nil {
		t.Error("the change layout published plan.md; a change's plan is its tasks.md")
	}
	for node, file := range map[string]string{"proposal": "proposal.json", "spec": "delta.json", "plan": "plan.json"} {
		kept, err := os.ReadFile(filepath.Join(r.Dir, "outputs", node+".json"))
		if got := readProject(t, r, changeDir+file); err != nil || string(got) != string(kept) {
			t.Errorf("%s holds %q; want the output of %s Odin kept, %q (%v)", file, got, node, kept, err)
		}
	}
	proposal := decodeDoc[schema.Proposal](t, schema.ContractProposal, proposalDoc)
	delta := decodeDoc[schema.Delta](t, schema.ContractDelta, deltaDoc)
	plan := decodeDoc[schema.Plan](t, schema.ContractPlan, planDone)
	for file, render := range map[string]func() ([]byte, error){
		"proposal.md": func() ([]byte, error) {
			return views.Render(schema.ContractProposal, proposal, views.Front{Title: "Show the opening hours proposal", Date: "2026-10-24", Related: []string{}})
		},
		"delta.md": func() ([]byte, error) {
			return views.Render(schema.ContractDelta, delta, views.Front{Title: "Show the opening hours delta", Date: "2026-10-24", Related: []string{"proposal.md"}})
		},
		"tasks.md": func() ([]byte, error) {
			return views.Tasks(plan, views.Front{Title: "Plan tasks", Date: "2026-10-24", Related: []string{"delta.md", "proposal.md"}})
		},
	} {
		view, err := render()
		if err != nil {
			t.Fatal(err)
		}
		if got := readProject(t, r, changeDir+file); string(got) != string(view) {
			t.Errorf("%s =\n%s\nwant the view of its output:\n%s", file, got, view)
		}
	}
	if ref := r.State.Outputs["plan"]; ref.View != changeDir+"tasks.md" {
		t.Errorf("the plan's view is %q, want its tasks.md", ref.View)
	}
}

func TestTheChangeFolderUsesTheRunsStartDate(t *testing.T) {
	t.Parallel()
	// The run starts at half past midnight in a zone two hours east of UTC: on 2026-10-24, in UTC. The clock reads
	// 23:59 on that day for the first publish, and 00:01 the next day after it.
	nodes := strings.Replace(changeNodes, "  - { id: spec,", "  - { id: spec-gate, kind: gate, gate: spec }\n  - { id: spec,", 1)
	r := start(t, "step-by-step", "", nodes, changeScript)
	r.State.Created = time.Date(2026, 10, 25, 0, 30, 0, 0, time.FixedZone("UTC+2", 2*60*60))
	var late atomic.Bool
	r.Setup.Clock = func() time.Time {
		if late.Load() {
			return time.Date(2026, 10, 25, 0, 1, 0, 0, time.UTC)
		}
		return time.Date(2026, 10, 24, 23, 59, 0, 0, time.UTC)
	}
	advanceTo(t, r, "spec-gate")
	late.Store(true)
	if err := Approve(bg, r, "spec-gate", Note(r, "spec-gate", "")); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
	}
	for _, f := range []string{"proposal.json", "proposal.md", "delta.json", "delta.md", "plan.json", "tasks.md"} {
		if _, err := os.Stat(filepath.Join(r.Project, filepath.FromSlash(changeDir), f)); err != nil {
			t.Errorf("%s is not in the folder of the run's start date: %v", f, err)
		}
	}
	changes, err := os.ReadDir(filepath.Join(r.Project, "docs", "2-engineering", "changes"))
	if err != nil || len(changes) != 1 {
		t.Errorf("docs/2-engineering/changes holds %v (%v); want the one folder of the run's start date", changes, err)
	}
	if got := readProject(t, r, changeDir+"tasks.md"); !strings.Contains(string(got), "\ndate: 2026-10-24\n") {
		t.Errorf("tasks.md, published after midnight, does not carry the run's start date:\n%s", got)
	}
}

func TestAChangeFolderThatIsNotThisRunsIsRefused(t *testing.T) {
	t.Parallel()
	t.Run("a person's file", func(t *testing.T) {
		t.Parallel()
		r := start(t, "unattended", "", changeNodes, changeScript)
		startedOn(r)
		notes := filepath.Join(r.Project, filepath.FromSlash(changeDir), "notes.md")
		if err := os.MkdirAll(filepath.Dir(notes), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(notes, []byte("# Notes of Example Studio\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitOut(t, r.Project, "add", changeDir+"notes.md")
		gitOut(t, r.Project, "commit", "-q", "-m", "Notes on the opening hours")
		out, err := Advance(bg, r)
		if err != nil || out.Status != run.StatusFailed || out.Err == nil || !strings.Contains(out.Err.Error(), changeDir+"notes.md") {
			t.Fatalf("Advance() = %+v, %v; want failed, naming notes.md", out, err)
		}
		if _, err := os.Stat(filepath.Join(r.Project, filepath.FromSlash(changeDir), "proposal.md")); err == nil {
			t.Error("the proposal was published into a folder that is not the run's")
		}
	})
	t.Run("this run's own delta", func(t *testing.T) {
		t.Parallel()
		nodes := changeNodes[:strings.Index(changeNodes, "  - { id: plan,")] + "  - { id: spec-gate, kind: gate, gate: spec, reruns: spec }\n"
		script := "steps:\n" +
			"  proposal:\n    - result: { status: ok, summary: wrote the proposal, output: '" + proposalDoc + "' }\n" +
			"  spec:\n    - result: { status: ok, summary: wrote the delta, output: '" + deltaDoc + "' }\n" +
			"    - result: { status: ok, summary: wrote it again, output: '" + deltaWith("The home page and the footer show the opening hours.", `"repos/app"`) + "' }\n"
		r := start(t, "step-by-step", "", nodes, script)
		startedOn(r)
		onDay(r)
		advanceTo(t, r, "spec-gate")
		first := readProject(t, r, changeDir+"delta.md")
		if err := Reject(bg, r, "spec-gate", Reason("Name the footer too.")); err != nil {
			t.Fatal(err)
		}
		advanceTo(t, r, "spec-gate")
		again := readProject(t, r, changeDir+"delta.md")
		if string(again) == string(first) || !strings.Contains(string(again), "The home page and the footer show the opening hours.") {
			t.Errorf("delta.md was not published over: it holds\n%s", again)
		}
		if log := gitOut(t, r.Project, "log", "--format=%s", "--", changeDir+"delta.md"); strings.Count(log, runMark(r.State.ID)+"spec-docs)") != 2 {
			t.Errorf("delta.md's commits are %q; want two of this run's spec-docs", log)
		}
	})
}

func TestADeltaLeafTheProjectLacksIsAskedAgain(t *testing.T) {
	t.Parallel()
	// A run whose project lists the leaf engine/odin, of a proposal and a delta whose answers are deltas naming each.
	odinRun := func(t *testing.T, answers ...string) *run.Run {
		t.Helper()
		script := "steps:\n  proposal:\n    - result: { status: ok, summary: wrote the proposal, output: '" + proposalDoc + "' }\n  spec:\n"
		for _, a := range answers {
			script += "    - result: { status: ok, summary: wrote the delta, output: '" + a + "' }\n"
		}
		nodes := changeNodes[:strings.Index(changeNodes, "  - { id: spec-docs,")]
		o := startOptions(t, setup{nodes: nodes, script: script, mode: "unattended"})
		o.Project = treetest.Project(t, "engine/odin")
		r, err := run.Start(bg, o)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { r.Close() })
		startedOn(r)
		return r
	}
	const says = "the delta names odin, which the project does not list as a leaf; the project's leaves are engine/odin"
	t.Run("asked again", func(t *testing.T) {
		t.Parallel()
		r := odinRun(t, deltaWith("x", `"odin"`), deltaWith("x", `"engine/odin"`))
		if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
			t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
		}
		if text := ledgerText(t, r); lineWith(text, `"ygg.node.id":"spec","event":"output_refused"`, says) < 0 {
			t.Errorf("the ledger does not refuse the first delta for %q:\n%s", says, text)
		}
		if p := promptOf(t, r, "spec-2"); !strings.Contains(p, "## Your answer could not be used") || !strings.Contains(p, says) {
			t.Errorf("the second session is not told the project's leaves:\n%s", p)
		}
	})
	t.Run("a second wrong answer", func(t *testing.T) {
		t.Parallel()
		r := odinRun(t, deltaWith("x", `"odin"`), deltaWith("x", `"engine/odin", "odin"`))
		out, err := Advance(bg, r)
		if err != nil || out.Status != run.StatusFailed || out.Err == nil || !strings.Contains(out.Err.Error(), "after being asked twice") ||
			!strings.Contains(out.Err.Error(), says) {
			t.Fatalf("Advance() = %+v, %v; want spec failed after being asked twice, for %q", out, err, says)
		}
	})
	t.Run("the project itself", func(t *testing.T) {
		t.Parallel()
		r := odinRun(t, deltaWith("x", `"."`), deltaWith("x", `"engine/odin"`))
		if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
			t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
		}
		const contract = `the leaf . must be a relative path with no \"..\", and not \".\"`
		if text := ledgerText(t, r); lineWith(text, `"ygg.node.id":"spec","event":"output_refused"`, contract) < 0 {
			t.Errorf("the ledger does not refuse . for the contract's own reason, %q:\n%s", contract, text)
		}
	})
}
