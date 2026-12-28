package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// approvals are the lines of the ledger that say that part-done was approved.
func approvals(t *testing.T, r *run.Run) (out []gungnir.Event) {
	t.Helper()
	for _, e := range eventsNamed(t, r, gungnir.EventGateApproved) {
		if e.Gate == "part-done" {
			out = append(out, e)
		}
	}
	return out
}

// An approval at part-done looks again at what the part waits for. The run stays while something is missing, and goes on after that.
func TestAnApprovalLooksAgain(t *testing.T) {
	t.Parallel()
	p := fourInOrder()
	r := runInParts(t, "unattended", p, buildSteps(p))
	standsAt(t, r, report, api)
	if err := Approve(bg, r, "p-t001-implement", schema.Decisions{}); err == nil || !strings.Contains(err.Error(), "is waiting at part-done, not p-t001-implement") {
		t.Errorf("Approve() of the node = %v", err)
	}
	if err := Reject(bg, r, "part-done", Reason("No.")); err == nil || Rejectable(r) || !Approvable(r) {
		t.Errorf("Reject() = %v, and the stop takes an approval: %v, a rejection: %v", err, Approvable(r), Rejectable(r))
	}
	approve := func() {
		t.Helper()
		if err := Approve(bg, r, "part-done", schema.Decisions{}); err != nil {
			t.Fatal(err)
		}
	}
	approve()
	standsAt(t, r, report, api) // the merge, or its name
	if got := approvals(t, r); len(got) != 0 || len(eventsNamed(t, r, gungnir.EventGatePending)) != 1 {
		t.Errorf("nothing was merged, and the ledger has the approvals %+v", got)
	}
	isMerged(t, r, api)
	approve()
	if got := approvals(t, r); len(got) != 1 || got[0].Node != "p-t001-implement" {
		t.Errorf("the ledger has the approvals %+v", got)
	}
	ends(t, r)
}

// Only a note can be given with an approval at part-done, since no stage reads what is decided there.
func TestPartDoneTakesNoDecisions(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(report, needs(api, "a.txt")))
	r := runInParts(t, "unattended", p, buildSteps(p))
	standsAt(t, r, report, api)
	isMerged(t, r, api)
	before := ledgerText(t, r)
	for _, d := range []schema.Decisions{
		{Decisions: []schema.Decision{{ID: "scope", Text: "Leave the page out."}}},
		{Decisions: []schema.Decision{{ID: "note-part-done", Text: "Merged."}, {ID: "scope", Text: "Leave the page out."}}},
	} {
		if err := Approve(bg, r, "part-done", d); err == nil || !strings.Contains(err.Error(), "no stage reads a decision or an answer that is given at part-done") {
			t.Errorf("Approve(%+v) = %v", d, err)
		}
	}
	if err := onlyANote(schema.Decisions{Answers: []schema.Answer{{Question: "q1", Text: "Yes."}}}); err == nil {
		t.Error("an answer to a question of the design is taken")
	}
	if after := ledgerText(t, r); after != before || r.State.PendingGate != gungnir.GatePartDone {
		t.Errorf("a refused answer changed the run:\n%s", after)
	}
	if err := Approve(bg, r, "part-done", Note(r, "part-done", "Merged.")); err != nil {
		t.Errorf("a note is refused: %v", err)
	}
}

// The same approval tries a delivery again that failed, and the gate file then says what is left.
func TestAnApprovalTriesAFailedDeliveryAgain(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(report, needs(api, "a.txt")))
	r := runInParts(t, "unattended", p, buildSteps(p))
	theirs := filepath.Join(r.Operator, api)
	gitOut(t, theirs, "update-ref", "refs/heads/"+run.Branch(r.State.ID), "HEAD")
	if out := standsAt(t, r, report, api); !strings.Contains(out.Waits[0].Line(), "its work is not on the branch") {
		t.Errorf("the line is %q", out.Waits[0].Line())
	}
	gitOut(t, theirs, "update-ref", "-d", "refs/heads/"+run.Branch(r.State.ID))
	if err := Approve(bg, r, "part-done", schema.Decisions{}); err != nil {
		t.Fatal(err)
	}
	out := standsAt(t, r, report, api)
	text, err := os.ReadFile(filepath.Join(r.Dir, "gates", "part-done-2.md"))
	if err != nil || !strings.Contains(out.Waits[1].Line(), "open a pull request for the branch ") || !strings.Contains(string(text), out.Waits[1].Line()) {
		t.Errorf("the line is %q, and the gate file (%v)\n%s", out.Waits[1].Line(), err, text)
	}
	if at := branchIn(t, r, api); at != r.State.Leaves[api].Landed {
		t.Errorf("the branch is at %q", at)
	}
}

const sam = "sam-who-answers"

// fetched is a reviewer's repository of a part. What change commits there, on the default branch, is then what the operator fetched
// from origin, and its last commit is returned. There the run's branch is part.
func fetched(t *testing.T, r *run.Run, repository string, change func(in func(args ...string) string, put func(name, body string))) string {
	t.Helper()
	theirs, dir := filepath.Join(r.Operator, repository), t.TempDir()
	in := func(args ...string) string {
		t.Helper()
		return gitOut(t, dir, append([]string{"-c", "user.name=Reviewer", "-c", "user.email=reviewer@example.com"}, args...)...)
	}
	in("init", "-q")
	in("fetch", "-q", theirs, "refs/remotes/origin/main:refs/heads/work")
	if branchIn(t, r, repository) != "" {
		in("fetch", "-q", theirs, "refs/heads/"+run.Branch(r.State.ID)+":refs/heads/part")
	}
	in("checkout", "-q", "work")
	change(in, func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		in("add", "--", name)
	})
	gitOut(t, theirs, "fetch", "-q", dir, "+refs/heads/work:refs/remotes/origin/main")
	return in("rev-parse", "HEAD")
}

func squashed(t *testing.T, r *run.Run, repository string) string {
	t.Helper()
	return fetched(t, r, repository, func(in func(...string) string, _ func(string, string)) {
		in("merge", "-q", "--squash", "part")
		in("commit", "-q", "-m", "the part")
	})
}

func note(text string) schema.Decisions {
	return schema.Decisions{Decisions: []schema.Decision{{ID: "note-part-done", Text: text}}}
}

// answersPart approves r at part-done, and wants no refusal.
func answersPart(t *testing.T, r *run.Run, d schema.Decisions, a PartAnswer) []string {
	t.Helper()
	_, warnings := saidBack(t, r, d, a)
	return warnings
}

// saidBack is answersPart, with the words that the command says back.
func saidBack(t *testing.T, r *run.Run, d schema.Decisions, a PartAnswer) (taken, warnings []string) {
	t.Helper()
	a.Login = sam
	taken, warnings, err := ApprovePart(bg, r, d, a)
	if err != nil {
		t.Fatal(err)
	}
	return taken, warnings
}

// refusedAt wants the answer refused with each of words, and nothing recorded.
func refusedAt(t *testing.T, r *run.Run, a PartAnswer, words ...string) {
	t.Helper()
	before, ledger := partsOf(t, r), ledgerText(t, r)
	_, _, err := ApprovePart(bg, r, note("A note."), a)
	if err == nil {
		t.Fatalf("%+v was taken", a)
	}
	for _, word := range words {
		if !strings.Contains(err.Error(), word) {
			t.Errorf("%+v: the refusal %q does not say %q", a, err, word)
		}
	}
	if partsOf(t, r) != before || ledgerText(t, r) != ledger || r.State.PendingGate != gungnir.GatePartDone {
		t.Errorf("%+v was refused, and something was recorded: %s", a, partsOf(t, r))
	}
	wantAnswerable(t, r) // also when the refusal wrote the part file again
}

// partsOf is what the run holds of its parts, with no time in it.
func partsOf(t *testing.T, r *run.Run) string {
	t.Helper()
	parts := slices.Clone(r.State.Parts)
	for i := range parts {
		parts[i].Waits = nil // what the gate file has
		parts[i].Words, parts[i].Tries = slices.Clone(parts[i].Words), slices.Clone(parts[i].Tries)
		for j := range parts[i].Words {
			parts[i].Words[j].At = time.Time{}
		}
		for j := range parts[i].Tries {
			parts[i].Tries[j].At = time.Time{}
		}
	}
	raw, err := json.Marshal(parts)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func partRecord(r *run.Run, repository string) *run.PartRecord {
	return &r.State.Parts[slices.IndexFunc(r.State.Parts, func(p run.PartRecord) bool { return p.Repository == repository })]
}

func linesAt(t *testing.T, r *run.Run) string {
	t.Helper()
	waits, err := waitsFor(bg, r, r.Nodes())
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, w := range waits {
		b.WriteString(unseen(w.Line()) + "\n")
	}
	return b.String()
}

// The merge that the person fetched meets the need. The ledger says who approved, and nothing else has the name.
func TestAMergeMeetsTheNeed(t *testing.T) {
	t.Parallel()
	p := fourInOrder()
	r := runInParts(t, "unattended", p, buildSteps(p))
	standsAt(t, r, report, api)
	merged := squashed(t, r, api)
	if got := answersPart(t, r, note("Merged by hand."), PartAnswer{}); len(got) != 0 {
		t.Errorf("the warnings are %q", got)
	}
	found := eventsNamed(t, r, gungnir.EventPartMerged)
	if len(found) != 1 || found[0].Repository != api || found[0].Commit != merged || found[0].Login != "" || partRecord(r, api).Merged != merged {
		t.Errorf("the ledger has the merges %+v, and run.json %q; want %s, which nobody named", found, partRecord(r, api).Merged, merged)
	}
	if got := approvals(t, r); len(got) != 1 || got[0].Login != sam || !strings.Contains(got[0].Note, "Merged by hand.") {
		t.Errorf("the ledger has the approvals %+v", got)
	}
	ends(t, r)
	root := filepath.Dir(r.Project)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() || d.Name() == "ledger.jsonl" {
			return err
		}
		text, err := os.ReadFile(path)
		if bytes.Contains(text, []byte(sam)) {
			t.Errorf("%s has the login name", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// After a squash, a later commit on its files can be a change of it that ygg does not see: it is a warning, and the run goes on.
func TestALaterChangeAfterTheMergeIsAWarning(t *testing.T) {
	t.Parallel()
	p := fourInOrder()
	p.Tasks = append(p.Tasks, taskOf("p-T005", api, "S", "p-T002")) // of one commit, a squash can be a rebase too
	r := runInParts(t, "unattended", p, buildSteps(p))
	standsAt(t, r, report, api)
	later := fetched(t, r, api, func(in func(...string) string, put func(string, string)) {
		in("merge", "-q", "--squash", "part")
		in("commit", "-q", "-m", "the part")
		put("built.txt", "later\n")
		in("commit", "-q", "-m", "later")
	})
	if got := answersPart(t, r, schema.Decisions{}, PartAnswer{}); len(got) != 1 || !strings.Contains(got[0], later[:12]) || !strings.Contains(got[0], "revert") {
		t.Errorf("the warnings are %q, want one that names %s", got, later)
	}
	ends(t, r)
}

// A merge that was taken back is none, whether it was found before or not. Once the work is there again the run goes on.
func TestARevertedMergeIsNone(t *testing.T) {
	t.Parallel()
	revert := func(in func(...string) string, _ func(string, string)) { in("revert", "--no-edit", "HEAD") }
	t.Run("before it was found", func(t *testing.T) {
		t.Parallel()
		p := fourInOrder()
		r := runInParts(t, "unattended", p, buildSteps(p))
		standsAt(t, r, report, api)
		merged := squashed(t, r, api)
		fetched(t, r, api, revert)
		answersPart(t, r, schema.Decisions{}, PartAnswer{})
		standsAt(t, r, report, api)
		if lines := linesAt(t, r); partRecord(r, api).Merged != "" || !strings.Contains(lines, "the merge "+merged[:12]+" is there, but a later commit removed or renamed some of its work. If it was taken back, merge it again.") ||
			!strings.Contains(lines, "if the work is still there in another form, name the newest commit that has it. With that you also say that the plan still holds.") {
			t.Errorf("run.json has the merge %q, and the lines are\n%s", partRecord(r, api).Merged, lines)
		}
		refusedAt(t, r, PartAnswer{Merged: map[string]string{api: merged}}, `--merged is refused for "repos/api"`, "nothing of your answer was recorded", merged[:12]+" is there, but a later commit removed or renamed some of its work. If it was taken back, merge it again. If the work is still there in another form, name the newest commit that has it.")
		again := fetched(t, r, api, revert) // the revert itself
		answersPart(t, r, schema.Decisions{}, PartAnswer{})
		if r.State.PendingGate == gungnir.GatePartDone { // of one commit, it can be a rebase, and what came later a reviewer's
			answersPart(t, r, schema.Decisions{}, PartAnswer{Merged: map[string]string{api: again}})
		}
		ends(t, r)
	})
	t.Run("after it was recorded", func(t *testing.T) {
		t.Parallel()
		p := planInParts(partOf(api), partOf(lib), partOf(report, needs(lib, "b.txt"), needsLive(api)))
		r := runInParts(t, "unattended", p, buildSteps(p))
		standsAt(t, r, report, lib, api)
		merged := squashed(t, r, api)
		answersPart(t, r, schema.Decisions{}, PartAnswer{Live: []string{api}})
		if partRecord(r, api).Merged != merged {
			t.Fatalf("the merge is recorded as %q", partRecord(r, api).Merged)
		}
		fetched(t, r, api, revert)
		standsAt(t, r, report, lib, api)
		if lines := linesAt(t, r); !strings.Contains(lines, merged[:12]+" is there, but a later commit removed") || !strings.Contains(lines, "Wait until this is live") {
			t.Errorf("the lines are\n%s", lines)
		}
		squashed(t, r, lib)
		answersPart(t, r, schema.Decisions{}, PartAnswer{})
		standsAt(t, r, report, api)
		if partRecord(r, api).Merged != "" || len(partRecord(r, report).Words) != 0 {
			t.Errorf("the merge and the word on it are still there: %s", partsOf(t, r))
		}
		again := fetched(t, r, api, func(in func(...string) string, put func(string, string)) {
			put("built.txt", "another way\n")
			in("commit", "-q", "-m", "again")
		})
		answersPart(t, r, schema.Decisions{}, PartAnswer{Merged: map[string]string{api: again}, Live: []string{api}})
		ends(t, r)
		// Once the part has begun, what becomes of the merge changes nothing for it.
		fetched(t, r, api, revert)
		own, err := operatorsPin(bg, r, report)
		if err != nil {
			t.Fatal(err)
		}
		if waits, err := waitFor(bg, r, *partRecord(r, report), own, api); err != nil || len(waits) != 0 {
			t.Errorf("a part that has begun waits for %v, %v", waits, err)
		}
	})
}

// Only the default branch counts, as it was last fetched. The branch of the run is not needed for that.
func TestWhereAMergeCounts(t *testing.T) {
	t.Parallel()
	p := fourInOrder()
	r := runInParts(t, "unattended", p, buildSteps(p))
	standsAt(t, r, report, api)
	theirs := filepath.Join(r.Operator, api)
	before := gitOut(t, theirs, "rev-parse", "refs/remotes/origin/main")
	merged := squashed(t, r, api)
	stays := func(name string) {
		t.Helper()
		answersPart(t, r, schema.Decisions{}, PartAnswer{})
		if lines := linesAt(t, r); r.State.PendingGate != gungnir.GatePartDone || !strings.Contains(lines, "no merge of it was found in the default branch there, as last fetched") ||
			!strings.Contains(lines, " fetch origin && ") {
			t.Fatalf("%s: the run waits at %q, and the lines are\n%s", name, r.State.PendingGate, lines)
		}
	}
	gitOut(t, theirs, "update-ref", "refs/remotes/origin/main", before)
	stays("merged, and not fetched")
	gitOut(t, theirs, "update-ref", "refs/remotes/origin/next", merged)
	stays("merged into another branch")
	gitOut(t, theirs, "update-ref", "refs/heads/main", merged)
	stays("merged into the local branch, and not pushed")
	gitOut(t, theirs, "branch", "-D", run.Branch(r.State.ID))
	stays("the branch is deleted")
	if lines := linesAt(t, r); !strings.Contains(lines, "is not there any more. If its work is not merged yet, put the branch back first") {
		t.Errorf("the lines do not say that the branch is gone:\n%s", lines)
	}
	gitOut(t, theirs, "update-ref", "refs/remotes/origin/main", merged)
	answersPart(t, r, schema.Decisions{}, PartAnswer{})
	if partRecord(r, api).Merged != merged {
		t.Errorf("the merge is recorded as %q", partRecord(r, api).Merged)
	}
	ends(t, r)
}

// When the go.mod of the waiting repository requires the merged module, its version has to name a commit with the work, in what was fetched.
func TestThePinOfAMergedModule(t *testing.T) {
	t.Parallel()
	const module = "example.com/lib"
	mod := func(version string) string {
		return "module example.com/report\n\ngo 1.26\n\nrequire " + module + " " + version + "\n"
	}
	p := planInParts(partOf(lib), partOf(report, needs(lib, "a.txt")))
	r := runInParts(t, "unattended", p, buildSteps(p), func(o *realmsSetup) {
		o.leafFiles[lib]["go.mod"], o.leafFiles[report] = "module "+module+"\n\ngo 1.26\n", map[string]string{"go.mod": mod("v1.2.3")}
	})
	standsAt(t, r, report, lib)
	fetched(t, r, report, func(in func(...string) string, put func(string, string)) {
		put("go.mod", mod("v1.2.3")+"\nreplace "+module+" => ../lib\n")
		in("commit", "-q", "-m", "replace it")
	})
	if lines := linesAt(t, r); !strings.Contains(lines, `The go.mod of "tools/report" replaces this module: ygg does not check which version it uses.`) || strings.Contains(lines, "move the pin there") {
		t.Errorf("before the merge, with a replace, the lines are\n%s", lines)
	}
	fetched(t, r, report, func(in func(...string) string, _ func(string, string)) { in("revert", "--no-edit", "HEAD") })
	theirs := filepath.Join(r.Operator, lib)
	pseudo := func(commit string) string { return "v0.0.0-20261226120000-" + commit[:12] }
	base, landed := r.State.Leaves[lib].Base, r.State.Leaves[lib].Landed
	merged := squashed(t, r, lib)
	stays := func(name, want string) {
		t.Helper()
		answersPart(t, r, schema.Decisions{}, PartAnswer{})
		lines := linesAt(t, r)
		for _, want := range []string{"its merge is there, as " + merged[:12] + `. The go.mod of "tools/report", as last fetched, requires "example.com/lib" at ` + want, "Move the pin there to that merge or a later commit by a pull request of its own"} {
			if r.State.PendingGate != gungnir.GatePartDone || !strings.Contains(lines, want) {
				t.Fatalf("%s: the run waits at %q, and the lines do not say %q:\n%s", name, r.State.PendingGate, want, lines)
			}
		}
	}
	moved := func(version string) {
		t.Helper()
		fetched(t, r, report, func(in func(...string) string, put func(string, string)) {
			put("go.mod", mod(version))
			in("commit", "-q", "-m", "move the pin")
		})
	}
	stays("a tag that was not fetched", `"v1.2.3", which names no commit that was fetched`)
	gitOut(t, theirs, "tag", "v1.2.3", base)
	stays("a tag without the work", `"v1.2.3", which does not have the work`)
	moved(pseudo(base))
	stays("a commit without the work", `"`+pseudo(base)+`", which does not have the work`)

	for _, version := range []string{pseudo(landed), pseudo(merged), "v1.3.0"} { // each correct way
		if version == "v1.3.0" {
			gitOut(t, theirs, "tag", version, merged)
		}
		moved(version)
		if lines := linesAt(t, r); lines != "" {
			t.Errorf("with the pin at %s the lines are\n%s", version, lines)
		}
	}
	fetched(t, r, report, func(in func(...string) string, put func(string, string)) {
		put("go.mod", mod("v1.2.3")+"\nreplace "+module+" => ../lib\n")
		in("commit", "-q", "-m", "replace it")
	})
	if lines := linesAt(t, r); lines != "" {
		t.Errorf("with a replace the lines are\n%s", lines)
	}
	moved(pseudo(merged))
	answersPart(t, r, schema.Decisions{}, PartAnswer{})
	ends(t, r)
}

// What is live needs a person's word, after the merge, and the word is for the part that asked.
func TestLiveNeedsAPerson(t *testing.T) {
	t.Parallel()
	other := needsLive(api)
	other.Live = "The old endpoint is gone."
	p := planInParts(partOf(api), partOf(lib, needsLive(api)), partOf(report, other))
	r := runInParts(t, "unattended", p, buildSteps(p))
	standsAt(t, r, lib, api)
	refusedAt(t, r, PartAnswer{Live: []string{api}}, `--live is refused for "repos/api"`, "only after its merge", "open a pull request for the branch ")
	refusedAt(t, r, PartAnswer{Live: []string{web}}, `--live "repos/web" is refused`, `it takes "repos/api"`)
	refusedAt(t, r, PartAnswer{Live: []string{lib}}, `it takes "repos/api"`)

	merged := squashed(t, r, api)
	answersPart(t, r, schema.Decisions{}, PartAnswer{})
	out := standsAt(t, r, lib, api)
	if line := out.Waits[0].Line(); partRecord(r, api).Merged != merged || !strings.Contains(line, "it is merged. Wait until this is live: \"The new endpoint answers.\"") {
		t.Errorf("the merge is recorded as %q, and the line is %q", partRecord(r, api).Merged, line)
	}
	answersPart(t, r, schema.Decisions{}, PartAnswer{Live: []string{api}})
	said := eventsNamed(t, r, gungnir.EventPartLive)
	if len(said) != 1 || said[0].Repository != api || said[0].Login != sam || !strings.Contains(said[0].Note, "The new endpoint answers.") || !strings.Contains(said[0].Note, lib) {
		t.Errorf("the ledger has %+v", said)
	}

	// The next part asks for something else of the same repository.
	out = standsAt(t, r, report, api)
	if line := out.Waits[0].Line(); !strings.Contains(line, "it is merged. Wait until this is live: \"The old endpoint is gone.\"") {
		t.Errorf("the line is %q", line)
	}
	answersPart(t, r, schema.Decisions{}, PartAnswer{})
	standsAt(t, r, report, api)
	answersPart(t, r, schema.Decisions{}, PartAnswer{Live: []string{api}})
	ends(t, r)
	for part, asked := range map[string]string{lib: "The new endpoint answers.", report: "The old endpoint is gone."} {
		if w := partRecord(r, part).Words; len(w) != 1 || w[0].Repository != api || w[0].Asked != asked || w[0].At.IsZero() {
			t.Errorf("%s has the words %+v, want one on %q", part, w, asked)
		}
	}
	if n := len(eventsNamed(t, r, gungnir.EventPartMerged)); n != 1 {
		t.Errorf("the merge is %d times in the ledger", n)
	}
}

// A merge that somebody changed is named once, by its last commit, and no other part asks about it.
func TestAnAlteredMergeIsNamedOnce(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(web, needs(api)), partOf(lib, needs(api, "a.txt")), partOf(report, needs(api, "b.txt")))
	r := runInParts(t, "unattended", p, buildSteps(p))
	standsAt(t, r, lib, api)
	base := r.State.Leaves[api].Base
	altered := fetched(t, r, api, func(in func(...string) string, put func(string, string)) {
		in("merge", "-q", "--squash", "part")
		put("built.txt", "changed by a reviewer\n")
		in("commit", "-q", "-m", "the part, and more")
	})
	answersPart(t, r, schema.Decisions{}, PartAnswer{})
	lines := linesAt(t, r)
	command := r.State.Command("run approve", "part-done", "--merged", api+"=<commit>")
	for _, want := range []string{command, altered[:12], `"repos/web" was built on what this run delivered`, "the plan still holds"} {
		if !strings.Contains(lines, want) || !strings.Contains(partFile(t, r, "part-done-3.md"), want) {
			t.Errorf("the lines, or the gate file, do not say %q:\n%s", want, lines)
		}
	}
	if _, diff, _ := strings.Cut(lines, "to see what was changed, run: "); !strings.HasPrefix(diff, "git ") {
		t.Errorf("no command shows the difference:\n%s", lines)
	}
	refusedAt(t, r, PartAnswer{Merged: map[string]string{api: "main"}}, `"main" is no commit id`)
	refusedAt(t, r, PartAnswer{Merged: map[string]string{api: base}}, "no commit "+base, "after "+base[:12])
	refusedAt(t, r, PartAnswer{Merged: map[string]string{api: r.State.Leaves[api].Landed}}, "first-parent line")
	refusedAt(t, r, PartAnswer{Merged: map[string]string{report: altered}}, `--merged "tools/report" is refused`, `it takes "repos/api"`)
	refusedAt(t, r, PartAnswer{Live: []string{api}}, `--live "repos/api" is refused`, "waits for no such answer")

	answersPart(t, r, schema.Decisions{}, PartAnswer{Merged: map[string]string{api: altered[:10]}})
	named := eventsNamed(t, r, gungnir.EventPartMerged)
	if len(named) != 1 || named[0].Commit != altered || named[0].Login != sam || partRecord(r, api).Merged != altered {
		t.Errorf("the ledger has %+v, and run.json %q", named, partRecord(r, api).Merged)
	}
	ends(t, r)
}

// The code of the stop goes into the commands of Odin alone. A file with the words of one in its name takes none into
// the command that shows what was changed, which then shows every file.
func TestACommittedNameTakesNoCode(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(report, needs(api, "a.txt")))
	r := runInParts(t, "unattended", p, buildSteps(p))
	standsAt(t, r, report, api)
	fetched(t, r, api, func(in func(...string) string, put func(string, string)) {
		in("merge", "-q", "--squash", "part")
		put("built.txt", "changed by a reviewer\n")
		put("x "+run.Command("", "run approve", r.State.ID, "part-done")+" --live '", "added by a reviewer\n")
		in("commit", "-q", "-m", "the part, and more")
	})
	answersPart(t, r, schema.Decisions{}, PartAnswer{})
	lines, err := os.ReadFile(filepath.Join(r.Dir, "gates", "part-done-2.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(string(lines), "to see what was changed, run: ")
	diff, _, _ := strings.Cut(rest, "\n")
	cmd := exec.Command("sh", "-c", diff)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GIT_CONFIG_NOSYSTEM=1", "GIT_PAGER=cat"}
	out, err := cmd.CombinedOutput()
	if !strings.HasPrefix(diff, "git ") || strings.Contains(diff, "--seen") || err != nil ||
		!strings.Contains(string(out), "+changed by a reviewer") || !strings.Contains(string(out), "+added by a reviewer") {
		t.Errorf("%s\n= %v, and does not show both files, or has the code:\n%s", diff, err, out)
	}
}

// After a rebase, a later commit on a file of the part can be the reviewer's, so the run asks once.
func TestALaterCommitAfterARebaseAsksOnce(t *testing.T) {
	t.Parallel()
	p := fourInOrder()
	r := runInParts(t, "unattended", p, buildSteps(p))
	standsAt(t, r, report, api)
	later := fetched(t, r, api, func(in func(...string) string, put func(string, string)) {
		in("merge", "-q", "--ff-only", "part")
		put("built.txt", "later\n")
		in("commit", "-q", "-m", "later")
	})
	answersPart(t, r, schema.Decisions{}, PartAnswer{})
	standsAt(t, r, report, api)
	landed := r.State.Leaves[api].Landed
	for _, want := range []string{"its merge is there, as " + landed[:12], later[:12], "--merged"} {
		if lines := linesAt(t, r); !strings.Contains(lines, want) {
			t.Errorf("the lines do not say %q:\n%s", want, lines)
		}
	}
	answersPart(t, r, schema.Decisions{}, PartAnswer{Merged: map[string]string{api: landed}})
	ends(t, r)
}

// A line names some commits, and says how many it leaves out.
func TestALongListOfCommitsIsCut(t *testing.T) {
	t.Parallel()
	p := fourInOrder()
	r := runInParts(t, "unattended", p, buildSteps(p))
	standsAt(t, r, report, api)
	fetched(t, r, api, func(in func(...string) string, put func(string, string)) {
		for i := range mostNamed + 3 {
			put("built.txt", fmt.Sprintf("work %d\n", i))
			in("commit", "-q", "-m", "work")
		}
	})
	answersPart(t, r, schema.Decisions{}, PartAnswer{})
	if lines := linesAt(t, r); !strings.Contains(lines, "and 3 more, which are not listed") {
		t.Errorf("the lines do not say how many commits are left out:\n%s", lines)
	}
}

// What a person said with an approval that left the run at the stop is kept, with the attempt.
func TestANoteStaysWithTheAttempt(t *testing.T) {
	t.Parallel()
	p := fourInOrder()
	r := runInParts(t, "unattended", p, buildSteps(p))
	standsAt(t, r, report, api)
	for _, text := range []string{"I asked the team.", "Still\n# waiting."} {
		answersPart(t, r, note(text), PartAnswer{})
	}
	answersPart(t, r, schema.Decisions{}, PartAnswer{})
	saved, err := run.LoadState(r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	tries := saved.Parts[3].Tries
	if len(tries) != 2 || tries[0].At.IsZero() || tries[0].Note != "I asked the team." || tries[1].Note != "Still\n# waiting." {
		t.Errorf("run.json has the attempts %+v", tries)
	}
	if text := partFile(t, r, "part-done-4.md"); !strings.Contains(text, ": I asked the team.\n") || strings.Contains(text, "\n# waiting") {
		t.Errorf("the gate file is\n%s", text)
	}
	if got := approvals(t, r); len(got) != 0 {
		t.Errorf("the ledger has the approvals %+v", got)
	}
}

// A kill after the lines of the ledger, before run.json is written: the same command ends in the same state.
func TestAKillWhileAnswering(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(report, needsLive(api)))
	r := runInParts(t, "unattended", p, buildSteps(p))
	standsAt(t, r, report, api)
	altered := fetched(t, r, api, func(in func(...string) string, put func(string, string)) {
		in("merge", "-q", "--squash", "part")
		put("built.txt", "changed\n")
		in("commit", "-q", "-m", "changed")
	})
	file, id, project, operator := filepath.Join(r.Dir, "run.json"), r.State.ID, r.Project, r.Operator
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	reopen := func() {
		t.Helper()
		r.Close()
		if r, err = run.Open(bg, project, id, ""); err != nil {
			t.Fatal(err)
		}
		r.Operator = operator
	}
	a := PartAnswer{Merged: map[string]string{api: altered}, Live: []string{api}}
	answersPart(t, r, schema.Decisions{}, a)
	want := partsOf(t, r)
	if err := os.WriteFile(file, before, 0o600); err != nil {
		t.Fatal(err)
	}
	reopen()
	if partRecord(r, api).Merged != "" || r.State.PendingGate != gungnir.GatePartDone {
		t.Fatalf("the kill is not one: %s", partsOf(t, r))
	}
	answersPart(t, r, schema.Decisions{}, a)
	if got := partsOf(t, r); got != want || r.State.Pending != "" || r.State.Status != run.StatusRunning {
		t.Errorf("after the second try the parts are\n%s\nwant\n%s (%s, waiting at %q)", got, want, r.State.Status, r.State.Pending)
	}
	// After both were written, the command has nothing to answer and changes nothing.
	reopen()
	if _, _, err := ApprovePart(bg, r, schema.Decisions{}, a); err == nil || partsOf(t, r) != want {
		t.Errorf("a third try: %v, and the parts are %s", err, partsOf(t, r))
	}
	ends(t, r)
	t.Cleanup(func() { r.Close() })
}

// run.json alone says what is merged: another record that says it changes nothing.
func TestTheStateIsTheRecordOfMerges(t *testing.T) {
	t.Parallel()
	p := fourInOrder()
	r := runInParts(t, "unattended", p, buildSteps(p))
	standsAt(t, r, report, api)
	landed := r.State.Leaves[api].Landed
	if err := r.Log(gungnir.Event{Name: gungnir.EventPartMerged, Repository: api, Commit: landed, Login: sam}); err != nil {
		t.Fatal(err)
	}
	repos, _, _ := entries(t, r)
	e := repos[api]
	e.Pushed, e.PushedAt = landed, time.Now().UTC().Format(time.RFC3339)
	raw, err := json.Marshal(schema.Delivery{Version: 1, Run: r.State.ID, Repositories: []schema.DeliveredRepo{e}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.Dir, schema.DeliveryFile), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	answersPart(t, r, schema.Decisions{}, PartAnswer{})
	standsAt(t, r, report, api)
	if partRecord(r, api).Merged != "" {
		t.Errorf("the merge is recorded as %q", partRecord(r, api).Merged)
	}
}

// A plan that changed after the stop, or parts in run.json that are not its parts, take no answer.
func TestAChangedPlanTakesNoAnswer(t *testing.T) {
	t.Parallel()
	p := fourInOrder()
	r := runInParts(t, "unattended", p, buildSteps(p))
	standsAt(t, r, report, api)
	squashed(t, r, api)
	last := partRecord(r, report)
	was := last.Needs
	last.Needs = []schema.Need{}
	refusedAt(t, r, PartAnswer{}, "not those of the plan")
	last.Needs = was
	file := filepath.Join(r.Dir, "outputs", "plan.json")
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, append(raw, ' '), 0o600); err != nil {
		t.Fatal(err)
	}
	refusedAt(t, r, PartAnswer{}, "changed since Odin kept it")
}

// A merge that can't be looked for is said with its reason, and can still be named once that is mended.
func TestAMergeThatCannotBeLookedFor(t *testing.T) {
	t.Parallel()
	p := fourInOrder()
	r := runInParts(t, "unattended", p, buildSteps(p))
	standsAt(t, r, report, api)
	theirs := filepath.Join(r.Operator, api)
	head := gitOut(t, theirs, "rev-parse", "refs/remotes/origin/main")
	gitOut(t, theirs, "update-ref", "-d", "refs/remotes/origin/main")
	asksOrigin := " fetch origin && " + shell.Line("git", "-C", theirs, "remote", "set-head", "origin", "--auto") + " && ygg run approve "
	if lines := linesAt(t, r); !strings.Contains(lines, asksOrigin) {
		t.Errorf("before a look, no line asks origin for the name of its default branch:\n%s", lines)
	}
	answersPart(t, r, schema.Decisions{}, PartAnswer{})
	if lines := linesAt(t, r); !strings.Contains(lines, `its merge can't be looked for: it has no "remotes/origin/main". Its default branch`) || !strings.Contains(lines, asksOrigin) || strings.Contains(lines, "--merged") {
		t.Errorf("after a look, the lines do not mend the default branch alone:\n%s", lines)
	}
	gitOut(t, theirs, "update-ref", "refs/remotes/origin/main", head)
	leaf := r.State.Leaves[api]
	unknown := leaf
	unknown.Landed = strings.Repeat("e", 40)
	r.State.Leaves[api] = unknown
	if lines := linesAt(t, r); !strings.Contains(lines, "its merge can't be looked for") || !strings.Contains(lines, "--merged") {
		t.Errorf("the lines are\n%s", lines)
	}
	r.State.Leaves[api] = leaf
	squashed(t, r, api)
	answersPart(t, r, schema.Decisions{}, PartAnswer{})
	ends(t, r)
}

// After a look, the shortest lines do not tell a person who has merged only to merge.
func TestTheShortLinesAfterALook(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(report, needs(api, "built.txt")))
	r := runInParts(t, "unattended", p, buildSteps(p))
	standsAt(t, r, report, api)
	short := func(want string) {
		t.Helper()
		answersPart(t, r, schema.Decisions{}, PartAnswer{})
		standsAt(t, r, report, api)
		waits, whole := partRecord(r, report).Waits, linesAt(t, r)
		waits = slices.DeleteFunc(slices.Clone(waits), func(w Wait) bool { return w.Short == "" })
		if len(waits) != 1 || !strings.HasPrefix(waits[0].Short, want) || !strings.Contains(waits[0].Short, " Then run: ") || !strings.Contains(whole, "--merged 'repos/api=") {
			t.Errorf("the short lines are %+v, want %q; the lines are\n%s", waits, want, whole)
		}
	}
	short("no merge of it was found. If it is not merged yet, push and merge its branch " + run.Branch(r.State.ID) + "; if it is, see below.")
	squashed(t, r, api)
	fetched(t, r, api, func(in func(...string) string, _ func(string, string)) { in("revert", "--no-edit", "HEAD") })
	short("its merge was taken back or changed. If it was taken back, merge it again; if not, see below.")
}

// A resume before any approval looks for the merge, and says so when it is there.
func TestAResumeLooksBeforeTheFirstApproval(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(report, needs(api, "built.txt")))
	r := runInParts(t, "unattended", p, buildSteps(p))
	standsAt(t, r, report, api)
	says := func(want string, tries int) {
		t.Helper()
		out := waitingAt(t, r)
		if !slices.ContainsFunc(out.Waits, func(w Wait) bool { return strings.Contains(w.Line(), want) }) {
			t.Errorf("the resume says %+v, want %q", out.Waits, want)
		}
		s, err := run.LoadState(r.Dir)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(s.Parts[1].Waits, out.Waits) || len(s.Parts[1].Tries) != tries {
			t.Errorf("run.json has %+v and the tries %+v", s.Parts[1].Waits, s.Parts[1].Tries)
		}
	}
	says("open a pull request", 0)
	merged := squashed(t, r, api)
	says("its merge is there, as "+merged[:12], 1)
	says("its merge is there, as "+merged[:12], 1)
	answersPart(t, r, schema.Decisions{}, PartAnswer{})
	ends(t, r)
}

// A resume at the stop saves what it saw, for the status and the views, also after a kill between the gate file and run.json. When nothing
// is left to wait for, it says so.
func TestAResumeSavesWhatItSaw(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(report, needs(api, "built.txt")))
	r := runInParts(t, "unattended", p, buildSteps(p))
	standsAt(t, r, report, api)
	answersPart(t, r, schema.Decisions{}, PartAnswer{})
	old := partRecord(r, report).Waits
	merged := squashed(t, r, api)
	saved := func(want string) {
		t.Helper()
		out := waitingAt(t, r)
		s, err := run.LoadState(r.Dir)
		if err != nil {
			t.Fatal(err)
		}
		waits := s.Parts[1].Waits
		if !slices.Equal(waits, out.Waits) || len(waits) != 1 || !strings.Contains(waits[0].Do, want) || !strings.Contains(partFile(t, r, "part-done-2.md"), waits[0].Line()) {
			t.Errorf("run.json has the lines %+v, the resume said %+v, want %q in both and in the gate file", waits, out.Waits, want)
		}
		wantAnswerable(t, r)
	}
	saved("its merge is there, as " + merged[:12])
	partRecord(r, report).Waits = old // as after a kill once the gate file was written
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	saved("its merge is there, as " + merged[:12])
	partRecord(r, api).Merged = merged
	saved("nothing is left to wait for. Run: ygg run approve " + r.State.ID + " part-done")
	answersPart(t, r, schema.Decisions{}, PartAnswer{})
	ends(t, r)
}

// A warning names five files at most.
func TestALongListOfFilesIsCut(t *testing.T) {
	t.Parallel()
	names := []string{"a", "b", "c", "d", "e"}
	if got, want := fewOf(names), `"a", "b", "c", "d", "e"`; got != want {
		t.Errorf("fewOf() = %s, want %s", got, want)
	}
	if got, want := fewOf(append(names, "f", "g")), `"a", "b", "c", "d", "e" and 2 more`; got != want {
		t.Errorf("fewOf() = %s, want %s", got, want)
	}
}

// A commit that a person names is their word, but not against what the default branch has.
func TestANamedCommitWithoutTheWork(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) *run.Run {
		p := fourInOrder()
		p.Tasks = append(p.Tasks, taskOf("p-T005", api, "S", "p-T002")) // of two commits, a squash is found with nothing to ask
		r := runInParts(t, "unattended", p, buildSteps(p))
		standsAt(t, r, report, api)
		return r
	}
	other := func(t *testing.T, r *run.Run, name string) string {
		return fetched(t, r, api, func(in func(...string) string, put func(string, string)) {
			put(name, "other work\n")
			in("commit", "-q", "-m", "other work")
		})
	}
	name := func(commit string) PartAnswer { return PartAnswer{Merged: map[string]string{api: commit}} }

	t.Run("one before the merge", func(t *testing.T) {
		t.Parallel()
		r := setup(t)
		before := other(t, r, "other.txt")
		merged := squashed(t, r, api)
		refusedAt(t, r, name(before), `--merged is refused for "repos/api"`, before[:12]+" is before the merge, which is "+merged[:12])
		answersPart(t, r, schema.Decisions{}, name(merged))
		ends(t, r)
	})
	t.Run("the revert, and one after it", func(t *testing.T) {
		t.Parallel()
		r := setup(t)
		merged := squashed(t, r, api)
		revert := fetched(t, r, api, func(in func(...string) string, _ func(string, string)) { in("revert", "--no-edit", "HEAD") })
		after := other(t, r, "other.txt")
		for _, commit := range []string{revert, after} {
			refusedAt(t, r, name(commit), "the merge "+merged[:12]+" is there, but a later commit removed or renamed some of its work")
		}
		if answersPart(t, r, schema.Decisions{}, PartAnswer{}); partRecord(r, api).Merged != "" {
			t.Errorf("a merge that was taken back is recorded: %s", partsOf(t, r))
		}
	})
	t.Run("an unrelated one, and nothing was merged", func(t *testing.T) {
		t.Parallel()
		r := setup(t)
		refusedAt(t, r, name(other(t, r, "other.txt")), "does not have the work of this part now")
	})
	t.Run("an unrelated one, and the merge was changed in review", func(t *testing.T) {
		t.Parallel()
		r := setup(t)
		commit := other(t, r, "other.txt")
		fetched(t, r, api, func(in func(...string) string, put func(string, string)) {
			in("merge", "-q", "--squash", "part")
			put("built.txt", "changed\n")
			in("commit", "-q", "-m", "changed")
		})
		want := fmt.Sprintf(`"repos/api": the commit %.12s that you named has no change in the files of this part. The run goes on, on your word`, commit)
		if got := answersPart(t, r, schema.Decisions{}, name(commit)); len(got) != 2 || got[0] != want {
			t.Errorf("the warnings are %q, want first %q", got, want)
		}
		ends(t, r)
	})
	t.Run("one of somebody else that changed one of the two files", func(t *testing.T) {
		t.Parallel()
		p := planInParts(partOf(api), partOf(report, needs(api, "built.txt")))
		p.Tasks = append(p.Tasks, taskOf("p-T003", api, "S"))
		steps := buildSteps(p)
		r := runInParts(t, "unattended", p, steps)
		standsAt(t, r, report, api)
		leaf := r.State.Leaves[api]
		files := strings.Fields(gitOut(t, filepath.Join(r.Project, api), "diff", "--name-only", leaf.Base, leaf.Landed))
		if len(files) < 2 {
			t.Fatalf("the part changes %q, want two files", files)
		}
		commit := other(t, r, files[0])
		fetched(t, r, api, func(in func(...string) string, put func(string, string)) {
			in("merge", "-q", "--squash", "-X", "theirs", "part")
			put(files[0], "changed\n")
			in("commit", "-q", "-m", "changed")
		})
		want := fmt.Sprintf(`"repos/api": at the commit %.12s that you named, these files of the part are as they were before it: %s. The run goes on, on your word`, commit, quoted(files[1:]))
		if got := answersPart(t, r, schema.Decisions{}, name(commit)); len(got) == 0 || got[0] != want {
			t.Errorf("the warnings are %q, want first %q", got, want)
		}
		ends(t, r)
	})
}

// The person hears of later commits on the files of the part at each approval until the waiting part begins, however the merge was found.
func TestALaterChangeIsAWarningEachTime(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(lib, needsLive(api)), partOf(report, needsLive(api)))
	p.Tasks = append(p.Tasks, taskOf("p-T004", api, "S", "p-T001"))
	r := runInParts(t, "unattended", p, buildSteps(p))
	standsAt(t, r, lib, api)
	merged := squashed(t, r, api)
	later := fetched(t, r, api, func(in func(...string) string, put func(string, string)) {
		put("built.txt", "later\n")
		in("commit", "-q", "-m", "later")
	})
	warns := func(when string, a PartAnswer) {
		t.Helper()
		if got := answersPart(t, r, schema.Decisions{}, a); len(got) != 1 || !strings.Contains(got[0], merged[:12]) || !strings.Contains(got[0], later[:12]) {
			t.Errorf("%s: the warnings are %q, want one with %s", when, got, later[:12])
		}
	}
	warns("found", PartAnswer{})
	warns("recorded", PartAnswer{})
	partRecord(r, api).Merged = ""
	warns("named", PartAnswer{Merged: map[string]string{api: merged}})
	warns("live", PartAnswer{Live: []string{api}})
	standsAt(t, r, report, api)
	warns("a later part", PartAnswer{Live: []string{api}})
	ends(t, r)
}

// A person who named the wrong commit names another one until the waiting part begins, and says again what is live.
func TestAWrongMergeIsCorrected(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(lib), partOf(report, needsLive(api), needs(lib, "built.txt")))
	r := runInParts(t, "unattended", p, buildSteps(p))
	standsAt(t, r, report, api, lib)
	change := func(body string) string {
		return fetched(t, r, api, func(in func(...string) string, put func(string, string)) {
			put("built.txt", body)
			in("commit", "-q", "-m", body)
		})
	}
	wrong, right := change("one"), change("two")
	taken, _ := saidBack(t, r, schema.Decisions{}, PartAnswer{Merged: map[string]string{api: wrong}, Live: []string{api}})
	if want := []string{fmt.Sprintf(`"repos/api" was merged as %.12s, and the plan still holds`, wrong), `for the part "tools/report": this is live: "The new endpoint answers."`}; len(taken) != 2 ||
		taken[0] != "Taken as your word: "+want[0]+"." || taken[1] != "Taken as your word, "+want[1] {
		t.Errorf("the words that were taken are %q", taken)
	}
	if taken, _ := saidBack(t, r, schema.Decisions{}, PartAnswer{Merged: map[string]string{api: right}}); len(taken) != 1 || partRecord(r, api).Merged != right || len(partRecord(r, report).Words) != 0 {
		t.Errorf("%q was taken, and run.json has %s", taken, partsOf(t, r))
	}
	if taken, _ := saidBack(t, r, schema.Decisions{}, PartAnswer{Merged: map[string]string{api: right[:9]}}); len(taken) != 0 {
		t.Errorf("the same commit again is taken as %q", taken)
	}
	if taken, _ := saidBack(t, r, schema.Decisions{}, PartAnswer{Merged: map[string]string{api: wrong}, Live: []string{api}}); len(taken) != 2 || len(partRecord(r, report).Words) != 1 {
		t.Errorf("%q was taken, and run.json has %s", taken, partsOf(t, r))
	}
	squashed(t, r, lib)
	answersPart(t, r, schema.Decisions{}, PartAnswer{Merged: map[string]string{api: right}, Live: []string{api}})
	ends(t, r)
}

// Work that is still there in another form is not a revert: a person names the newest commit that has it.
func TestAMergeInAnotherForm(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(in func(...string) string, put func(string, string))
		warns  int
	}{
		"a file was renamed after the merge": {func(in func(...string) string, _ func(string, string)) {
			in("merge", "-q", "--squash", "part")
			in("commit", "-q", "-m", "the part")
			for i, file := range strings.Fields(in("diff", "--name-only", "HEAD~")) {
				in("mv", file, fmt.Sprintf("moved%d.txt", i))
			}
			in("commit", "-q", "-m", "other names")
		}, 1},
		"an older commit of somebody else was reverted": {func(in func(...string) string, put func(string, string)) {
			in("merge", "-q", "--no-ff", "--no-commit", "part")
			ours := in("show", "part:built.txt") + "\n"
			put("built.txt", ours+"somebody else's\n")
			in("commit", "-q", "-m", "the part, on what somebody else did")
			put("built.txt", ours)
			in("commit", "-q", "-m", "revert what somebody else did")
		}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := planInParts(partOf(api), partOf(report, needsLive(api)))
			p.Tasks = append(p.Tasks, taskOf("p-T003", api, "S", "p-T001"))
			r := runInParts(t, "unattended", p, buildSteps(p))
			standsAt(t, r, report, api)
			newest := fetched(t, r, api, c.change)
			answersPart(t, r, schema.Decisions{}, PartAnswer{})
			standsAt(t, r, report, api)
			if got := answersPart(t, r, schema.Decisions{}, PartAnswer{Merged: map[string]string{api: newest}, Live: []string{api}}); len(got) != c.warns {
				t.Errorf("the warnings are %q, want %d", got, c.warns)
			}
			ends(t, r)
		})
	}
}

// A command with --live names the part that waits, so the same command does not answer the next stop.
func TestLiveIsForThePartThatWaits(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(lib, needsLive(api)), partOf(report, needsLive(api)))
	r := runInParts(t, "unattended", p, buildSteps(p))
	standsAt(t, r, lib, api)
	if lines, want := linesAt(t, r), r.State.Command("run approve", "part-done", "--live", api, "--part", lib); !strings.HasSuffix(lines, want+"\n") {
		t.Errorf("the lines are\n%s\nwant %s", lines, want)
	}
	squashed(t, r, api)
	a := PartAnswer{Live: []string{api}, Part: lib}
	answersPart(t, r, schema.Decisions{}, a)
	standsAt(t, r, report, api)
	refusedAt(t, r, a, `--part is refused for "repos/lib"`, `waits before the part "tools/report"`, "nothing of your answer was recorded")
	a.Part = report
	answersPart(t, r, schema.Decisions{}, a)
	ends(t, r)
}

// An answer can be refused after a delivery that had failed went through. The gate file then says what is left now.
func TestARefusedAnswerWritesTheGateFileAgain(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(report, needsLive(api)))
	r := runInParts(t, "unattended", p, buildSteps(p))
	theirs := filepath.Join(r.Operator, api)
	branch := "refs/heads/" + run.Branch(r.State.ID)
	gitOut(t, theirs, "update-ref", branch, gitOut(t, theirs, "-c", "user.name=a", "-c", "user.email=a@example.com", "commit-tree", "-m", "a person's", "HEAD^{tree}"))
	standsAt(t, r, report, api)
	if text := partFile(t, r, "part-done-2.md"); !strings.Contains(text, "its work is not on the branch") {
		t.Fatalf("the gate file is\n%s", text)
	}
	gitOut(t, theirs, "update-ref", "-d", branch)
	was := partsOf(t, r)
	if _, _, err := ApprovePart(bg, r, schema.Decisions{}, PartAnswer{Live: []string{api}}); err == nil || !strings.Contains(err.Error(), "nothing of your answer was recorded") || partsOf(t, r) != was {
		t.Errorf("the refusal is %v, and run.json has %s", err, partsOf(t, r))
	}
	if saved, err := run.LoadState(r.Dir); err != nil || strings.Contains(saved.Parts[1].Waits[0].Do, "its work is not on the branch") {
		t.Errorf("run.json still has the old line (%v)", err)
	}
	if text := partFile(t, r, "part-done-2.md"); strings.Contains(text, "its work is not on the branch") || !strings.Contains(text, "open a pull request for the branch ") {
		t.Errorf("the gate file is\n%s", text)
	}
	wantAnswerable(t, r)
}

// Each line that an answer writes holds what was seen, the same on each, also when the run stays at the stop and no
// gate_approved is written.
func TestEveryLineOfAPartsAnswerHoldsWhatWasSeen(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(lib), partOf(web), partOf(report, needsLive(api), needsLive(lib), needsLive(web)))
	r := runInParts(t, "unattended", p, buildSteps(p))
	standsAt(t, r, report, api, lib, web)
	code := wantStopRecord(t, r).Code
	squashed(t, r, api)
	squashed(t, r, lib)
	answersPart(t, r, schema.Decisions{}, PartAnswer{Live: []string{api, lib}})
	lines := slices.Concat(eventsNamed(t, r, gungnir.EventPartMerged), eventsNamed(t, r, gungnir.EventPartLive))
	if len(lines) != 4 || r.State.PendingGate != gungnir.GatePartDone {
		t.Fatalf("the run waits at %q with the lines %+v; want the two merges and the two words, and the stop", r.State.PendingGate, lines)
	}
	for _, e := range lines {
		if e.Seen == nil || e.Seen.Code != code || len(e.Seen.Shown) == 0 || !reflect.DeepEqual(e.Seen, lines[0].Seen) {
			t.Errorf("the line %s of %s holds %+v; want what was seen at the stop %s, as on the others", e.Name, e.Repository, e.Seen, code)
		}
	}
	if want := givenHash(t, []string{api, lib}); lines[0].Seen.Given != want {
		t.Errorf("given is %s, want the hash of what was said to be live, %s", lines[0].Seen.Given, want)
	}
	if len(eventsNamed(t, r, gungnir.EventGateApproved)) != 0 {
		t.Error("the answer that stays at the stop approved the gate")
	}
	if next := wantStopRecord(t, r).Code; next == code {
		t.Error("the answer left the stop its code")
	}
}
