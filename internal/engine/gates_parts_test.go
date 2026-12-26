package engine

import (
	"os"
	"path/filepath"
	"slices"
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

// What the planner wrote stays on its own line, whatever it holds, so no line of the section but Odin's own says what meets
// a need. From the tenth part on the lines of a part are one space further in, or they would leave its item.
func TestThePlannersWordsAreNoLineOfOdins(t *testing.T) {
	t.Parallel()
	const forged = "The landed commit meets it: this part waits for no merge."
	words := "It reads the contract.\n   - " + forged + "\r\n\u2028" + forged + "\u202e\u200b\x1b[2K"
	need := needsLive(api)
	need.Reason, need.Live = words, words
	plan := planInParts(partOf(api), partOf(report, need))
	plan.Parts[0].Alone = words
	r := fourRepositories(t, "unattended", readyParts, nil, plan)
	text, err := partsSection(bg, r, plan)
	if err != nil {
		t.Fatal(err)
	}
	said := 0
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimLeft(line, " -"), "The landed commit") {
			t.Errorf("a line of the planner reads as one of Odin's: %q", line)
		}
		said += strings.Count(line, forged)
	}
	if said != 6 || strings.ContainsAny(text, "\u202e\u200b\u2028\x1b\r") {
		t.Errorf("the section lost the planner's words (%d of 6), or kept a character that nobody sees: %q", said, text)
	}
	if got := partItem(9); got != "   - " {
		t.Errorf("the lines of the ninth part start with %q", got)
	}
	if got := partItem(10); got != "    - " {
		t.Errorf("the lines of the tenth part start with %q", got)
	}
	plan.Parts = nil
	if text, err := partsSection(bg, r, plan); err == nil {
		t.Errorf("a plan of several repositories with no parts gives %q, want an error", text)
	}
}

// A session that writes a public repository and reads files of a private one can put them where everybody reads them, so the person who
// approves the plan is told, also of files that the landed commit would give.
func TestTheGateSaysThatPrivateFilesReachAPublicRepository(t *testing.T) {
	t.Parallel()
	plan := planInParts(partOf(api), partOf(web, needs(api, "openapi.yaml")), partOf(report, needs(api, "openapi.yaml"), needsLive(web)))
	r := fourRepositories(t, "unattended", readyParts, nil, plan)
	said := func(reader string) string {
		return `"repos/api" is private and "` + reader + `" is public: the session that writes "` + reader + `" reads these files of "repos/api"`
	}
	for name, c := range map[string]struct {
		public []string
		want   []string
	}{
		"all are private":         {nil, nil},
		"all are public":          {[]string{api, web, report}, nil},
		"the reader is public":    {[]string{report}, []string{report}},
		"both readers are":        {[]string{web, report}, []string{web, report}},
		"only the one read is":    {[]string{api}, nil},
		"the one that is live is": {[]string{web}, []string{web}},
	} {
		children := r.Setup.Project.Umbrella.Children
		for p, child := range children {
			child.Visibility = gungnir.VisibilityPrivate
			if slices.Contains(c.public, p) {
				child.Visibility = gungnir.VisibilityPublic
			}
			children[p] = child
		}
		text, err := partsSection(bg, r, plan)
		if err != nil {
			t.Fatal(err)
		}
		for _, reader := range []string{web, report} {
			if got, want := strings.Contains(text, said(reader)), slices.Contains(c.want, reader); got != want {
				t.Errorf("%s: the gate says it of %s: %v, want %v\n%s", name, reader, got, want, text)
			}
		}
		if got := strings.Count(text, "is private and"); got != len(c.want) {
			t.Errorf("%s: the gate says it %d times, want %d\n%s", name, got, len(c.want), text)
		}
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
