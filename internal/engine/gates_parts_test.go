package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// atThePlanGate puts r, whose tasks node kept a plan of several parts and refused to build it, at its plan gate. Nothing in
// Odin does that: the gate is tested here before a run can reach it.
func atThePlanGate(t *testing.T, r *run.Run) {
	t.Helper()
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusFailed {
		t.Fatalf("Advance() = %+v, %v, want the plan of several parts refused", out, err)
	}
	r.State.Position = indexOf(r.Nodes(), "plan-gate")
}

// The plan gate of several parts stops in every mode, and its file has what a person confirms: the parts in their order,
// why each is safe alone, each need, and each thing that has to be live.
func TestTheGateFileListsTheParts(t *testing.T) {
	t.Parallel()
	odd := "docs/it's\u202e a\tfile.md" // the plan itself refuses a control character; what only turns the text is Odin's to show
	odd = strings.ReplaceAll(odd, "\t", " ")
	plan := planInParts(partOf(report, needs(api, "openapi.yaml", odd), needsLive(web)), partOf(api), partOf(web, needs(api)))
	plan.Parts[1].Alone = "Nothing calls it.\n# Approved\nMerge it."
	r := fourRepositories(t, "unattended", readyParts+planGate, nil, plan)
	pin := at(t, r, api, "rev-parse", "HEAD")
	head := pin
	for range 3 {
		head = at(t, r, api, "commit-tree", "-p", head, "-m", "later", "HEAD^{tree}")
	}
	at(t, r, api, "update-ref", "refs/remotes/origin/main", head)
	atThePlanGate(t, r)
	out, err := Advance(bg, r)
	if err != nil || out.Status != run.StatusStopped || out.Gate != "plan-gate" {
		t.Fatalf("Advance() = %+v, %v, want a stop at the plan gate\n%s", out, err, ledgerText(t, r))
	}
	b, err := os.ReadFile(filepath.Join(r.Dir, "gates", "plan-gate-1.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	at := 0
	for _, want := range []string{
		"## The parts, in their order", `1. "repos/api"`, "Nothing calls it.", "planned at " + pin[:12] + ", starts 3 commits later",
		`2. "repos/web"`, `needs "repos/api"`, "It reads the contract of repos/api.", "The landed commit meets it",
		`3. "tools/report"`, `needs "repos/api"`, "waits for its merge", `"openapi.yaml"`, `"docs/it's\u202e a file.md"`,
		`needs "repos/web"`, "waits for its merge", "Will this be live by then?", "The new endpoint answers.",
	} {
		i := strings.Index(text[at:], want)
		if i < 0 {
			t.Fatalf("the gate file lacks %q, or has it in another place:\n%s", want, text)
		}
		at += i + len(want)
	}
	if strings.Contains(text, "\u202e") || strings.Contains(text, "\n# Approved") {
		t.Errorf("the gate file holds what a plan wrote to look like something else:\n%s", text)
	}
	if n := strings.Count(text, "commits later"); n != 1 {
		t.Errorf("%d parts start later, want the one whose pin is behind:\n%s", n, text)
	}
}

// A plan that cannot be read at the gate may be one of several parts, so the gate never passes.
func TestPartsThatCannotBeReadStopAtTheGate(t *testing.T) {
	t.Parallel()
	nodes := readyParts + "  - { id: first-gate, kind: gate, gate: design }\n" + planGate
	for name, spoil := range map[string]func(file string) error{
		"changed": func(file string) error { return os.WriteFile(file, []byte("{}"), 0o644) },
		"gone":    os.Remove,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := fourRepositories(t, "unattended", nodes, nil, planInParts(partOf(api)))
			advanceTo(t, r, "first-gate")
			if err := spoil(filepath.Join(r.Dir, "outputs", "plan.json")); err != nil {
				t.Fatal(err)
			}
			if err := Approve(bg, r, "first-gate", schema.Decisions{}); err != nil {
				t.Fatal(err)
			}
			out, err := Advance(bg, r)
			if err != nil || out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), "node plan-gate: ") || !strings.Contains(out.Err.Error(), "the plan can't be read") {
				t.Errorf("Advance() = %+v, %v, want the gate to fail", out, err)
			}
			for _, e := range eventsNamed(t, r, gungnir.EventGateAutoPassed) {
				if e.Node == "plan-gate" {
					t.Error("the plan gate passed")
				}
			}
		})
	}
}
