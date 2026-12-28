package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/run"
)

// twoChecksTwoReviewers is a loop with the checks lint and unit, in that order, and the reviewers spec and quality.
const twoChecksTwoReviewers = `  - id: build
    kind: loop
    input: [rejection, refusal, open_findings, check_results]
    output: ygg.implement/v1
    repo: repos/app
    role: planner
    prompt: p.md
    attempts: 3
    checks: [lint, unit]
    reviewers:
      - { id: spec, role: planner, prompt: p.md, input: [change, open_findings, check_results, rejection], output: ygg.review/v1 }
      - { id: quality, role: planner, prompt: p.md, input: [change, open_findings, check_results, rejection], output: ygg.review/v1 }
`

const lintAndUnit = "checks:\n  lint: [grep, -q, tidy, build.txt]\n  unit: [grep, -q, done, build.txt]\n"

// gaveUp runs a loop of twoChecksTwoReviewers whose three attempts write the three contents, to the escalation it
// ends in, and returns its gate file. The reviewer spec holds one major finding open at each look, and quality finds
// nothing.
func gaveUp(t *testing.T, contents [3]string) (*run.Run, string) {
	t.Helper()
	script := "steps:\n  build:\n"
	for _, c := range contents {
		script += "    - actions: [ " + write("build.txt", c) + " ]\n      result: { status: ok, output: '{\"summary\": \"done\"}' }\n"
	}
	script += "  build-spec:\n" + strings.Repeat("    - result: { status: ok, report: [ "+majorFinding+" ] }\n", 3)
	script += "  build-quality:\n" + strings.Repeat("    - result: { status: ok, report: [] }\n", 3)
	r := startWith(t, setup{mode: "key-points", pack: lintAndUnit, nodes: twoChecksTwoReviewers, script: script})
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusStopped || r.State.Loops["build"].Escalation == nil ||
		r.State.Loops["build"].Escalation.Reason != jormungandr.ReasonExhausted {
		t.Fatalf("Advance() = %+v, %v; want a stop for attempts run out", out, err)
	}
	b, err := os.ReadFile(filepath.Join(r.Dir, "gates", "build-3.md"))
	if err != nil {
		t.Fatal(err)
	}
	return r, string(b)
}

// The change review-loop, step 7 (spec §7.3): the gate file of a loop that gave up says what each source has seen. The
// first attempt passes its checks, so both reviewers look; the second fails unit; the third fails lint, so unit does
// not run. A person who reads the file knows that only lint judged the third attempt.
func TestTheGateFileOfALoopThatGaveUpSaysWhatEachSourceLastLookedAt(t *testing.T) {
	t.Parallel()
	r, gate := gaveUp(t, [3]string{"tidy done", "tidy todo", "messy todo"})
	headings, html := parsedMarkdown([]byte(gate))
	want := []string{"# Escalation at loop build (escalation)", "## What happened", "## Findings still open",
		"## Findings not looked at since: attempt 3 may have repaired them", "## Reviewers that have not looked at attempt 3", "## Cost so far", "## Decide"}
	if html != 0 || !slices.Equal(headings, want) {
		t.Errorf("goldmark reads %d HTML block(s) and the headings %q; want none, and %q:\n%s", html, headings, want, gate)
	}
	open, rest, _ := strings.Cut(gate, "## Findings not looked at since: attempt 3 may have repaired them\n")
	since, rest, _ := strings.Cut(rest, "## Reviewers that have not looked at attempt 3\n")
	reviewers, decide, _ := strings.Cut(rest, "## Decide\n")
	// The finding of the check that judged the last attempt stays where it was, and says so.
	if !strings.Contains(open, "- check-lint-result (blocker, from lint)") || !strings.Contains(open, "\n  The check lint last ran in attempt 3.\n") ||
		strings.Contains(open, "spec-1") || strings.Contains(open, "check-unit-result") {
		t.Errorf("the findings still open:\n%s", open)
	}
	// The finding of a check that the ladder did not reach, and the reviewer's finding, are apart from it.
	for _, want := range []string{"The source of each of these has not looked at attempt 3",
		"- check-unit-result (blocker, from unit)", "\n  The check unit last ran in attempt 2.\n",
		"- spec-1 (major, from spec) at build.txt:1\n  build.txt doesn't say what the brief asks\n  The reviewer spec last looked at attempt 1.\n"} {
		if !strings.Contains(since, want) {
			t.Errorf("the findings not looked at since lack %q:\n%s", want, since)
		}
	}
	for _, want := range []string{"- spec, which last looked at attempt 1\n", "- quality, which last looked at attempt 1\n"} {
		if !strings.Contains(reviewers, want) {
			t.Errorf("the reviewers that have not looked lack %q:\n%s", want, reviewers)
		}
	}
	if want := "After an approval, the work goes on without a look at attempt 3 by spec and quality."; !strings.Contains(decide, want) {
		t.Errorf("the Decide section lacks %q:\n%s", want, decide)
	}
	if rec := r.State.Loops["build"]; rec.CheckRan["lint"] != 3 || rec.CheckRan["unit"] != 2 {
		t.Errorf("the loop's record says the checks last ran in %v; want lint in 3 and unit in 2", rec.CheckRan)
	}
}

// A loop whose last attempt passed its checks was seen by every reviewer: its file has no heading for findings not
// looked at since, names no reviewer as behind, and its approval has no sentence about one.
func TestTheGateFileOfALoopWhoseLastAttemptPassedItsChecksNamesNoReviewerAsBehind(t *testing.T) {
	t.Parallel()
	_, gate := gaveUp(t, [3]string{"tidy done", "tidy done", "tidy done"})
	for _, not := range []string{"not looked at since", "Reviewers that have not looked", "goes on without a look"} {
		if strings.Contains(gate, not) {
			t.Errorf("the gate file holds %q, and every reviewer looked at the last attempt:\n%s", not, gate)
		}
	}
	if want := "- spec-1 (major, from spec) at build.txt:1\n  build.txt doesn't say what the brief asks\n  The reviewer spec last looked at attempt 3.\n"; !strings.Contains(gate, want) {
		t.Errorf("the gate file lacks %q:\n%s", want, gate)
	}
}

// A reviewer that never looked, because no attempt passed its checks, is named as such.
func TestTheGateFileNamesAReviewerThatNeverLooked(t *testing.T) {
	t.Parallel()
	_, gate := gaveUp(t, [3]string{"messy todo", "messy todo", "messy todo"})
	for _, want := range []string{"- spec, which has looked at no attempt\n", "- quality, which has looked at no attempt\n",
		"After an approval, the work goes on without a look at attempt 3 by spec and quality."} {
		if !strings.Contains(gate, want) {
			t.Errorf("the gate file lacks %q:\n%s", want, gate)
		}
	}
	if strings.Contains(gate, "not looked at since") {
		t.Errorf("the gate file has the heading, and the one open finding is of the check that ran in attempt 3:\n%s", gate)
	}
}

// A state written before Odin kept the attempt of each check has the checks of its last ladder only: a check among them
// ran in that attempt, and of any other the file says that the record does not hold it. The same holds for a reviewer
// of a state written before the loop kept its looks.
func TestTheGateFileSaysSoWhenTheRecordDoesNotHoldASourcesLastLook(t *testing.T) {
	t.Parallel()
	var n schema.Node
	n.Reviewers = []schema.Reviewer{{ID: "spec"}}
	var rec run.LoopRecord
	old := `{"state": {"attempt": 3, "limit": 3, "phase": "implement", "book": {}}, "checks": [{"check": "lint", "passed": false}], "checks_attempt": 3}`
	if err := json.Unmarshal([]byte(old), &rec); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	listFindings(&b, &rec, n, []gungnir.Finding{{ID: "a", Source: "lint", Severity: "blocker", Location: "x:1", Claim: "c"},
		{ID: "b", Source: "unit", Severity: "blocker", Location: "x:1", Claim: "c"}, {ID: "c", Source: "spec", Severity: "major", Location: "x:1", Claim: "c"}})
	for _, want := range []string{"  The check lint last ran in attempt 3.\n", "  The run's record does not say which attempt the check unit last ran in.\n",
		"  The run's record does not say which attempt the reviewer spec last looked at.\n"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("the findings lack %q:\n%s", want, b.String())
		}
	}
}

// A check whose service did not answer judged nothing (spec §9.5), so no reviewer looked at that attempt: the file of
// such a stop names them too. It offers no approval, so it has no sentence about one.
func TestTheGateFileOfACheckWithNoServiceNamesTheReviewersThatDidNotLook(t *testing.T) {
	t.Parallel()
	check, _ := serviceCheck(t, "unit", "grep -q done build.txt", 2)
	r, _ := startTyped(t, check, reviewLoop, builtOnce)
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusStopped || r.State.Loops["build"].Escalation.Reason != jormungandr.ReasonCheckUnavailable {
		t.Fatalf("Advance() = %+v, %v; want a stop for a check with no service", out, err)
	}
	gate, _ := os.ReadFile(filepath.Join(r.Dir, "gates", "build-1.md"))
	if want := "## Reviewers that have not looked at attempt 1\n\n- spec, which has looked at no attempt\n"; !strings.Contains(unseen(string(gate)), want) {
		t.Errorf("the gate file lacks %q:\n%s", want, gate)
	}
	if strings.Contains(unseen(string(gate)), "After an approval") || strings.Contains(unseen(string(gate)), "not looked at since") {
		t.Errorf("the gate file speaks of an approval, or of findings, and it has neither:\n%s", gate)
	}
}
