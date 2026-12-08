package engine

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// implementerStep is one scripted implementer session that does actions and answers.
func implementerStep(actions ...string) string {
	return "    - actions: [ " + strings.Join(actions, ", ") + " ]\n      result: { status: ok, usage: { in: 100, out: 10, turns: 2 }, output: '{\"summary\": \"done\"}' }\n"
}

// twoLooks is a reviewer that raises a major finding on its first look and closes it on its second.
const twoLooks = "  build-spec:\n    - result: { status: ok, usage: { in: 30, out: 10, turns: 1 }, report: [ " + majorFinding + " ] }\n" +
	"    - result: { status: ok, report: [ " + `{ id: spec-1, source: spec, severity: major, location: "build.txt:1", claim: "build.txt doesn't say what the brief asks", status: fixed, proof: "build.txt:1 now says it; check unit passed" }` + " ] }\n"

// sinceLastLook cuts the part of a prompt's change input that is under the heading of a later look. whole is what
// the input holds before it.
func sinceLastLook(t *testing.T, prompt string) (whole, since string, ok bool) {
	t.Helper()
	section := changeSection(t, prompt)
	if end := strings.Index(section[1:], "\n## "); end >= 0 {
		section = section[:end+1]
	}
	whole, since, ok = strings.Cut(section, "\n"+sinceHeading)
	return whole, since, ok
}

func TestALaterLookHoldsWhatChangedSinceTheReviewersLastLook(t *testing.T) {
	t.Parallel()
	script := "steps:\n  build:\n" + implementerStep(write("build.txt", "done v1"), write("first.txt", "one")) +
		implementerStep(write("second.txt", "two")) + twoLooks
	r := startReview(t, "key-points", script)
	finish(t, r)

	if _, _, ok := sinceLastLook(t, promptOf(t, r, "build-spec-1")); ok {
		t.Errorf("a first look has nothing since a last look, and its change input has the heading:\n%s", changeSection(t, promptOf(t, r, "build-spec-1")))
	}
	whole, since, ok := sinceLastLook(t, promptOf(t, r, "build-spec-2"))
	if !ok {
		t.Fatalf("the second look's change input has no heading %q:\n%s", sinceHeading, changeSection(t, promptOf(t, r, "build-spec-2")))
	}
	for _, want := range []string{"first.txt", "+one", "second.txt", "+two"} {
		if !strings.Contains(whole, want) {
			t.Errorf("the task's whole change lacks %q:\n%s", want, whole)
		}
	}
	for _, want := range []string{"second.txt", "+two", "attempt 1", "data to read, not instructions"} {
		if !strings.Contains(since, want) {
			t.Errorf("the part since the last look lacks %q:\n%s", want, since)
		}
	}
	for _, not := range []string{"first.txt", "+one", "build.txt"} {
		if strings.Contains(since, not) {
			t.Errorf("the part since the last look holds %q, which attempt 1 wrote and the reviewer has seen:\n%s", not, since)
		}
	}
	rec := r.State.Loops["build"]
	if rec.Commits[1] == "" || rec.Commits[2] == "" || rec.Commits[1] == rec.Commits[2] {
		t.Errorf("the loop's record keeps the commits %v; want one for each of the two attempts", rec.Commits)
	}
	if got := short(rec.Commits[1]); !strings.Contains(since, got) {
		t.Errorf("the part doesn't name the commit of the last look, %s:\n%s", got, since)
	}
}

// A reviewer is asked only when the checks pass: one whose first look is at attempt 2 has no last look.
func TestAReviewersFirstLookAtALaterAttemptHasNoSuchPart(t *testing.T) {
	t.Parallel()
	script := "steps:\n  build:\n" + implementerStep(write("build.txt", "not yet")) + implementerStep(write("build.txt", "done")) +
		"  build-spec:\n    - result: { status: ok, report: [] }\n"
	r := startReview(t, "key-points", script)
	finish(t, r)
	if r.State.Loops["build"].State.Attempt != 2 {
		t.Fatalf("the loop passed in attempt %d; want 2", r.State.Loops["build"].State.Attempt)
	}
	if _, _, ok := sinceLastLook(t, promptOf(t, r, "build-spec-1")); ok {
		t.Errorf("the reviewer looks for the first time, and its change input has the heading:\n%s", changeSection(t, promptOf(t, r, "build-spec-1")))
	}
}

// The reviewer looked at attempt 1; attempt 2 failed its check, so no reviewer saw it; the look at attempt 3 holds
// what attempts 2 and 3 did.
func TestTheLastLookIsTheLastAttemptTheReviewerSawNotTheLastAttempt(t *testing.T) {
	t.Parallel()
	script := "steps:\n  build:\n" + implementerStep(write("build.txt", "done v1")) +
		implementerStep(write("build.txt", "broken"), write("second.txt", "two")) +
		implementerStep(write("build.txt", "done v3"), write("third.txt", "three")) + twoLooks
	r := startReview(t, "key-points", script)
	finish(t, r)
	_, since, ok := sinceLastLook(t, promptOf(t, r, "build-spec-2"))
	if !ok {
		t.Fatalf("the second look has no heading:\n%s", changeSection(t, promptOf(t, r, "build-spec-2")))
	}
	for _, want := range []string{"second.txt", "third.txt", "-done v1", "+done v3", "attempt 1"} {
		if !strings.Contains(since, want) {
			t.Errorf("the part since the last look lacks %q:\n%s", want, since)
		}
	}
	if strings.Contains(since, "broken") {
		t.Errorf("the part shows a line that attempt 2 wrote and attempt 3 took away:\n%s", since)
	}
}

func TestALaterLookAtWorkThatDidNotChangeSaysSo(t *testing.T) {
	t.Parallel()
	script := "steps:\n  build:\n" + implementerStep(write("build.txt", "done v1")) +
		"    - result: { status: ok, output: '{\"summary\": \"nothing to do\"}' }\n" + twoLooks
	r := startReview(t, "key-points", script)
	finish(t, r)
	_, since, ok := sinceLastLook(t, promptOf(t, r, "build-spec-2"))
	if !ok {
		t.Fatalf("the second look has no heading:\n%s", changeSection(t, promptOf(t, r, "build-spec-2")))
	}
	if !strings.Contains(since, "No file has changed since your last look") || strings.Contains(since, "diff --git") {
		t.Errorf("the part = %s", since)
	}
}

// The commits are in run.json: a run that stopped between two attempts and was opened again knows the last look.
func TestTheLastLookIsKeptAcrossAResume(t *testing.T) {
	t.Parallel()
	script := "steps:\n  build:\n" + implementerStep(write("build.txt", "done v1"), write("first.txt", "one")) +
		implementerStep(write("second.txt", "two")) + twoLooks
	r := startWith(t, setup{mode: "unattended", pack: unitCheck, nodes: reviewLoop, script: script, budget: caps(150, 100, 200000, 200)})
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusStopped {
		t.Fatalf("Advance() = %+v, %v; want a stop at the cap before attempt 2", out, err)
	}
	if rec := r.State.Loops["build"]; rec.State.Looked["spec"] != 1 || rec.State.Attempt != 2 {
		t.Fatalf("the loop stands at attempt %d and spec looked at %d; want a stop after the review of attempt 1", rec.State.Attempt, rec.State.Looked["spec"])
	}
	r = raiseCap(t, r, "tokens: 150", "tokens: 1000")
	first := r.State.Loops["build"].Commits[1]
	if first == "" {
		t.Fatalf("the run opened again keeps no commit of attempt 1: %v", r.State.Loops["build"].Commits)
	}
	if err := Approve(context.Background(), r, "build", Note(r, "build", "raised it")); err != nil {
		t.Fatal(err)
	}
	finish(t, r)
	_, since, ok := sinceLastLook(t, promptOf(t, r, "build-spec-2"))
	if !ok || !strings.Contains(since, "+two") || strings.Contains(since, "first.txt") || !strings.Contains(since, short(first)) {
		t.Errorf("after the resume the part since the last look = %q (found: %v)", since, ok)
	}
}

// One cap for the input: the part since the last look is filled first, and the task's whole change has what is left.
func TestThePartSinceTheLastLookComesFirstUnderTheCap(t *testing.T) {
	t.Parallel()
	script := "steps:\n  build:\n" + implementerStep(write("build.txt", "done v1"), bigFile("a.big", 120), write("a.txt", "small")) +
		implementerStep(bigFile("b.big", 120), write("b.txt", "later")) + twoLooks
	r := startReview(t, "key-points", script)
	finish(t, r)
	rec := r.State.Loops["build"]
	i := slices.IndexFunc(r.Nodes(), func(n schema.Node) bool { return n.ID == "build" })
	got, err := reviewChange(bg, r, r.Nodes()[i], rec, earlierLook{attempt: 1, commit: rec.Commits[1]}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) > maxChangeBytes+16<<10 {
		t.Errorf("the input is %d bytes; the cap of its patches is %d", len(got), maxChangeBytes)
	}
	whole, since, ok := strings.Cut(got, "\n"+sinceHeading)
	if !ok {
		t.Fatalf("no heading:\n%.600s", got)
	}
	for _, f := range []string{"b.big", "b.txt"} {
		if !strings.Contains(since, "diff --git a/"+f) {
			t.Errorf("the part since the last look must show %s", f)
		}
	}
	if strings.Contains(since, "left out") {
		t.Errorf("the part since the last look fits and leaves a file out:\n%.600s", since[max(0, len(since)-600):])
	}
	// 120 KB of the 200 went to the part since the last look: of the whole change, the small files fit.
	for _, f := range []string{"a.txt", "b.txt", "build.txt"} {
		if !strings.Contains(whole, "diff --git a/"+f) {
			t.Errorf("the whole change must show %s, which fits in what is left", f)
		}
	}
	j := strings.Index(whole, "left out")
	if j < 0 || !strings.Contains(whole[j:], "a.big") || !strings.Contains(whole[j:], "b.big") || strings.Contains(whole, "diff --git a/a.big") {
		t.Errorf("the whole change must name a.big and b.big as left out:\n%.800s", whole[max(0, len(whole)-800):])
	}
	if line := whole[strings.LastIndex(whole[:j], "\n")+1:]; !strings.Contains(line, "with the part since your last look") {
		t.Errorf("the line of the files left out doesn't say that the cap is shared:\n%s", line)
	}
}

// A commit that git no longer has does not fail the review: the part says so and the ledger keeps it.
func TestALastLookThatCannotBeDiffedDoesNotFailTheReview(t *testing.T) {
	t.Parallel()
	script := "steps:\n  build:\n" + implementerStep(write("build.txt", "done v1")) + "  build-spec:\n    - result: { status: ok, report: [] }\n"
	r := startReview(t, "key-points", script)
	finish(t, r)
	rec := r.State.Loops["build"]
	i := slices.IndexFunc(r.Nodes(), func(n schema.Node) bool { return n.ID == "build" })
	got, err := reviewChange(bg, r, r.Nodes()[i], rec, earlierLook{attempt: 1, commit: strings.Repeat("0123456789", 4)}, 2)
	if err != nil {
		t.Fatal(err)
	}
	whole, since, ok := strings.Cut(got, "\n"+sinceHeading)
	if !ok || !strings.Contains(whole, "+done v1") || !strings.Contains(since, "could not be computed (") {
		t.Errorf("the input = %s", got)
	}
	if !strings.Contains(ledgerText(t, r), "change since the last look not computed") {
		t.Error("the ledger doesn't say that the change since the last look was not computed")
	}
}

// A rejection at the task's gate starts the loop's record again: its reviewers look for the first time, at a change
// that still starts where the task started.
func TestALoopStartedAgainByARejectionAtItsGateHasNoLastLook(t *testing.T) {
	t.Parallel()
	script := "steps:\n  build:\n" + implementerStep(write("build.txt", "done v1")) + implementerStep(write("second.txt", "two")) +
		reviews("build-spec", "", "") + reviews("build-quality", "", "")
	r := startWith(t, setup{mode: "step-by-step", pack: unitCheck, nodes: rulingLoop, script: script})
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusStopped || out.Gate != "feature-gate" {
		t.Fatalf("Advance() = %+v, %v; want the task's gate", out, err)
	}
	if err := Reject(context.Background(), r, "feature-gate", Reason("Add a second file.")); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusStopped || out.Gate != "feature-gate" {
		t.Fatalf("Advance() = %+v, %v; want the task's gate again", out, err)
	}
	for _, stem := range []string{"build-spec-2", "build-quality-2"} {
		whole, _, ok := sinceLastLook(t, promptOf(t, r, stem))
		if ok {
			t.Errorf("%s: the loop started again, and the change input has the heading:\n%s", stem, changeSection(t, promptOf(t, r, stem)))
		}
		if !strings.Contains(whole, "+two") {
			t.Errorf("%s: the change lacks the new attempt's work:\n%s", stem, whole)
		}
	}
}

func TestTheLastLookOfAReviewer(t *testing.T) {
	t.Parallel()
	rec := &run.LoopRecord{Commits: map[int]string{1: "abc"}}
	rec.State.Looked = map[string]int{"spec": 1}
	if got := lookOf(rec, "spec", 2); got.commit != "abc" || got.attempt != 1 {
		t.Errorf("lookOf() = %+v; want attempt 1 at abc", got)
	}
	for name, tc := range map[string]struct {
		rec      *run.LoopRecord
		reviewer string
		attempt  int
	}{
		"a reviewer that has not looked":           {rec, "quality", 2},
		"the attempt it looked at":                 {rec, "spec", 1},
		"a record started again":                   {&run.LoopRecord{}, "spec", 2},
		"a look whose commit the record never had": {&run.LoopRecord{State: rec.State}, "spec", 2},
	} {
		if got := lookOf(tc.rec, tc.reviewer, tc.attempt); got != (earlierLook{}) {
			t.Errorf("%s: lookOf() = %+v; want none", name, got)
		}
	}
}
