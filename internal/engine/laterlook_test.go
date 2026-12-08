package engine

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/run"
)

// lateLook is a reviewer that raises spec-1 on its first look, and on its second closes it and raises spec-2, a
// major, at place. more are its later answers.
func lateLook(place string, more ...string) string {
	out := "  build-spec:\n    - result: { status: ok, usage: { in: 30, out: 10, turns: 1 }, report: [ " + majorFinding + " ] }\n" +
		"    - result: { status: ok, report: [ " + fixedFinding("build.txt:1 now says it; check unit passed") + ", " + lateFinding(place, "open", "") + " ] }\n"
	for _, m := range more {
		out += "    - result: { status: ok, report: [ " + m + " ] }\n"
	}
	return out
}

func lateFinding(place, status, proof string) string {
	f := `{ id: spec-2, source: spec, severity: major, location: "` + place + `", claim: "a field is written and never read", status: ` + status
	if proof != "" {
		f += `, proof: "` + proof + `"`
	}
	return f + " }"
}

// A reviewer's later look is bounded (spec §4.6): a major that it raises for the first time then, in a line that no
// attempt changed since its last look, is kept as minor and does not hold the task. The ledger line says what the
// reviewer gave.
func TestAMajorOutsideTheChangeOnALaterLookDoesNotHoldTheTask(t *testing.T) {
	t.Parallel()
	script := "steps:\n  build:\n" + implementerStep(write("build.txt", "done v1"), write("first.txt", "one")) +
		implementerStep(write("second.txt", "two")) + lateLook("first.txt:1")
	r := startReview(t, "key-points", script)
	finish(t, r)

	rec := r.State.Loops["build"]
	if rec.State.Attempt != 2 || !rec.State.Passed {
		t.Fatalf("the loop stands at attempt %d, passed %v; want a pass in attempt 2: first.txt did not change since the reviewer's last look", rec.State.Attempt, rec.State.Passed)
	}
	late := rec.State.Book.Records["spec-2"]
	if late == nil || late.Severity != gungnir.SeverityMinor || late.Given != gungnir.SeverityMajor || late.Status != gungnir.FindingOpen {
		t.Fatalf("the record of spec-2 = %+v; want it open, kept as minor, given major", late)
	}
	var raised *gungnir.Event
	for _, e := range eventsNamed(t, r, gungnir.EventFindingRaised) {
		if e.FindingID == "spec-2" {
			raised = &e
		}
	}
	if raised == nil || raised.FindingSeverity != "minor" || raised.Attempt != 2 {
		t.Fatalf("the finding_raised line of spec-2 = %+v; want severity minor in attempt 2", raised)
	}
	for _, want := range []string{"given major", "kept as minor", "first.txt:1", "a field is written and never read"} {
		if !strings.Contains(raised.Note, want) {
			t.Errorf("the line's note lacks %q: %q", want, raised.Note)
		}
	}
}

// The same finding in a line that changed since the last look keeps its severity and sends the work back.
func TestAMajorInTheChangeOnALaterLookHoldsTheTask(t *testing.T) {
	t.Parallel()
	script := "steps:\n  build:\n" + implementerStep(write("build.txt", "done v1"), write("first.txt", "one")) +
		implementerStep(write("second.txt", "two")) + implementerStep(write("second.txt", "two, read")) +
		lateLook("second.txt:1", lateFinding("second.txt:1", "fixed", "second.txt:1 reads it; check unit passed"))
	r := startReview(t, "key-points", script)
	finish(t, r)

	rec := r.State.Loops["build"]
	if rec.State.Attempt != 3 {
		t.Fatalf("the loop passed in attempt %d; want 3: the finding lies in what attempt 2 wrote", rec.State.Attempt)
	}
	if late := rec.State.Book.Records["spec-2"]; late == nil || late.Severity != gungnir.SeverityMajor || late.Given != "" {
		t.Errorf("the record of spec-2 = %+v; want a major, as given", late)
	}
	for _, e := range eventsNamed(t, r, gungnir.EventFindingRaised) {
		if e.FindingID == "spec-2" && (e.FindingSeverity != "major" || strings.Contains(e.Note, "kept as minor")) {
			t.Errorf("the finding_raised line of spec-2 = %+v; want a major with no word of a lower severity", e)
		}
	}
}

// A reviewer may name a file with the leaf's folder before it: the place is the same.
func TestAPlaceNamedWithTheLeafsFolderIsTheSamePlace(t *testing.T) {
	t.Parallel()
	script := "steps:\n  build:\n" + implementerStep(write("build.txt", "done v1"), write("first.txt", "one")) +
		implementerStep(write("second.txt", "two")) + implementerStep(write("second.txt", "two, read")) +
		lateLook("repos/app/second.txt:1", lateFinding("repos/app/second.txt:1", "fixed", "second.txt:1 reads it; check unit passed"))
	r := startReview(t, "key-points", script)
	finish(t, r)
	if at := r.State.Loops["build"].State.Attempt; at != 3 {
		t.Fatalf("the loop passed in attempt %d; want 3: repos/app/second.txt is second.txt of the leaf, which changed", at)
	}
}

// The lines of a patch that git made with no context: what the change wrote, and the lines beside what it took away.
func TestChangedLinesReadsTheNewSideOfEachHunk(t *testing.T) {
	t.Parallel()
	patch := strings.Join([]string{
		"diff --git a/api/auth.go b/api/auth.go",
		"index 1111111..2222222 100644",
		"--- a/api/auth.go",
		"+++ b/api/auth.go",
		"@@ -10,2 +10,3 @@ func login() {",
		"-old",
		"-old",
		"+new",
		"+new",
		"+new",
		"@@ -40 +41 @@",
		"-+++ b/not/a/file",
		"++++ b/not/a/file",
		"@@ -60,2 +60,0 @@",
		"-gone",
		"-gone",
		"diff --git a/api/new.go b/api/new.go",
		"new file mode 100644",
		"index 0000000..3333333",
		"--- /dev/null",
		"+++ b/api/new.go",
		"@@ -0,0 +1,2 @@",
		"+package api",
		"+@@ -1 +1 @@ not a hunk",
		"diff --git a/api/gone.go b/api/gone.go",
		"deleted file mode 100644",
		"index 4444444..0000000",
		"--- a/api/gone.go",
		"+++ /dev/null",
		"@@ -1,2 +0,0 @@",
		"-package api",
		"-var x = 1",
		"diff --git a/top.txt b/top.txt",
		"index 5555555..6666666 100644",
		"--- a/top.txt",
		"+++ b/top.txt",
		"@@ -1 +0,0 @@",
		"-first line",
		"\\ No newline at end of file",
		"diff --git a/mode.sh b/mode.sh",
		"old mode 100644",
		"new mode 100755",
		"",
	}, "\n")
	got, err := changedLines(strings.NewReader(patch))
	if err != nil {
		t.Fatal(err)
	}
	want := jormungandr.Changed{
		"api/auth.go": {{From: 10, To: 12}, {From: 41, To: 41}, {From: 60, To: 61}},
		"api/new.go":  {{From: 1, To: 2}},
		"api/gone.go": nil,
		"top.txt":     {{From: 1, To: 1}},
		"mode.sh":     nil,
	}
	if len(got) != len(want) {
		t.Fatalf("changedLines() = %v, want %v", got, want)
	}
	for file, spans := range want {
		g, ok := got[file]
		if !ok || len(g) != len(spans) {
			t.Errorf("%s: %v (held: %v), want %v", file, g, ok, spans)
			continue
		}
		for i := range spans {
			if g[i] != spans[i] {
				t.Errorf("%s: %v, want %v", file, g, spans)
			}
		}
	}
}

// A loop whose record keeps no commit for the reviewer's last look (a state written before the commits were kept)
// bounds nothing: the major holds the task, as given.
func TestALaterLookWithNoCommitOfTheLastLookIsNotBounded(t *testing.T) {
	t.Parallel()
	script := "steps:\n  build:\n" + implementerStep(write("build.txt", "done v1"), write("first.txt", "one")) +
		implementerStep(write("second.txt", "two")) + implementerStep(write("first.txt", "one, read")) +
		lateLook("first.txt:1", lateFinding("first.txt:1", "fixed", "first.txt:1 reads it; check unit passed"))
	r := startWith(t, setup{mode: "unattended", pack: unitCheck, nodes: reviewLoop, script: script, budget: caps(150, 100, 200000, 200)})
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusStopped {
		t.Fatalf("Advance() = %+v, %v; want a stop at the cap before attempt 2", out, err)
	}
	r = raiseCap(t, r, "tokens: 150", "tokens: 100000")
	r.State.Loops["build"].Commits = nil // as a state written before the field
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	if err := Approve(context.Background(), r, "build", Note(r, "build", "raised it")); err != nil {
		t.Fatal(err)
	}
	finish(t, r)
	rec := r.State.Loops["build"]
	if late := rec.State.Book.Records["spec-2"]; rec.State.Attempt != 3 || late == nil || late.Given != "" {
		t.Fatalf("the loop passed in attempt %d, spec-2 = %+v; want attempt 3 and a major as given", rec.State.Attempt, late)
	}
}

// The step that says what changed, asked by hand: the lines that attempt 2 wrote, under both names of each file;
// and a commit that git no longer has makes the change not known, with a line in the ledger, so nothing is lowered
// on a guess.
func TestChangedGivesTheLinesSinceTheLastLookAndSaysWhenItCannot(t *testing.T) {
	t.Parallel()
	script := "steps:\n  build:\n" + implementerStep(write("build.txt", "done v1"), write("first.txt", "one")) +
		implementerStep(write("second.txt", "two")) + twoLooks
	r := startReview(t, "key-points", script)
	finish(t, r)
	rec := r.State.Loops["build"]
	i := slices.IndexFunc(r.Nodes(), func(n schema.Node) bool { return n.ID == "build" })
	steps := &loopSteps{r: r, n: r.Nodes()[i], rec: rec}
	rec.State.Looked["spec"] = 1 // as when the second look's report comes in

	got, known, err := steps.Changed(bg, 2, "spec", 1)
	if err != nil || !known {
		t.Fatalf("Changed() = %v, %v, %v", got, known, err)
	}
	for _, file := range []string{"second.txt", "repos/app/second.txt"} {
		if s := got[file]; len(s) != 1 || s[0] != (jormungandr.Span{From: 1, To: 1}) {
			t.Errorf("%s: %v; want its one line", file, s)
		}
	}
	if _, ok := got["first.txt"]; ok || len(got) != 2 {
		t.Errorf("Changed() = %v; only second.txt changed since attempt 1", got)
	}
	if _, known, err := steps.Changed(bg, 2, "simplicity", 1); err != nil || known {
		t.Errorf("a reviewer that has not looked: known %v, %v", known, err)
	}

	rec.Commits[1] = strings.Repeat("0123456789", 4)
	if _, known, err := steps.Changed(bg, 2, "spec", 1); err != nil || known {
		t.Fatalf("with a commit git does not have: known %v, %v; want it not known and no error", known, err)
	}
	if !strings.Contains(ledgerText(t, r), "lines changed since the last look of spec not computed") {
		t.Error("the ledger doesn't say that the changed lines were not computed")
	}
}
