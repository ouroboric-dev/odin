package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/ledger"
	"github.com/ouroboric-dev/odin/internal/run"
)

// meet is a reviewer's step that runs side by side with the others' if the loop lets it (change
// reviewers-side-by-side): it marks that it started, waits up to two seconds for the round's three, and writes how
// many it saw. Asked one after another, the first sees 1 and the last 3. Then it reports findings.
func meet(marks, seen, name, findings string) string {
	script := `touch "$0/$1"; i=0; while [ "$(ls "$0" | wc -l)" -lt 3 ] && [ $i -lt 100 ]; do sleep 0.02; i=$((i+1)); done; ls "$0" | wc -l > "$2/$1"`
	return fmt.Sprintf("    - actions: [ { run: { argv: [sh, -c, %s, %s, %s, %s] } } ]\n      result: { status: ok, report: [ %s ] }\n",
		strconv.Quote(script), strconv.Quote(marks), name, strconv.Quote(seen), findings)
}

// seenBy reads how many reviewers each one saw started (meet).
func seenBy(t *testing.T, seen string) map[string]int {
	t.Helper()
	out := map[string]int{}
	for _, rv := range []string{"spec", "simple", "quality"} {
		b, err := os.ReadFile(filepath.Join(seen, rv))
		if err != nil {
			t.Fatalf("reviewer %s wrote nothing: %v", rv, err)
		}
		n, err := strconv.Atoi(strings.TrimSpace(string(b)))
		if err != nil {
			t.Fatal(err)
		}
		out[rv] = n
	}
	return out
}

// bigWork is an implementer's step that writes a file large enough that each reviewer is given the change in a file
// of its input folder, not inline.
func bigWork(usage string) string {
	return "steps:\n  build:\n    - actions: [ " + write("build.txt", "done") + ", " + write("big.txt", strings.Repeat("a line of the work\\n", 6000)) +
		" ]\n      result: { status: ok, usage: " + usage + ", output: '{\"summary\": \"done\"}' }\n"
}

func roundScript(t *testing.T, usage string, last ...string) (script, seen string) {
	t.Helper()
	marks, seen := t.TempDir(), t.TempDir()
	script = bigWork(usage)
	for i, rv := range []string{"spec", "simple", "quality"} {
		f := reviewerFinding(rv+"-1", rv, "open", "")
		f = strings.Replace(f, "severity: major", "severity: minor", 1)
		script += "  build-" + rv + ":\n" + meet(marks, seen, rv, f)
		if i < len(last) {
			script += last[i]
		}
	}
	return script, seen
}

// The reviewers of an attempt run side by side, each with its own input folder, and their findings reach the ledger
// in the graph's order. The ledger stays one chain.
func TestTheReviewersOfAnAttemptRunSideBySide(t *testing.T) {
	t.Parallel()
	script, seen := roundScript(t, "{ in: 10, out: 10, turns: 1 }")
	r, _ := startSandboxed(t, threeReviewers, script)
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want a run that is done; escalation %+v", out, err, r.State.Loops["build"].Escalation)
	}
	for rv, n := range seenBy(t, seen) {
		if n != 3 {
			t.Errorf("reviewer %s saw %d reviewer(s) started; want all 3, side by side", rv, n)
		}
	}
	if _, err := ledger.Verify(filepath.Join(r.Dir, "ledger.jsonl"), r.Ledger.Head()); err != nil {
		t.Errorf("the ledger is not one chain: %v", err)
	}
	text := ledgerText(t, r)
	at := func(id string) int { return strings.Index(text, `"ygg.finding.id":"`+id+`"`) }
	if !(at("spec-1") >= 0 && at("spec-1") < at("simple-1") && at("simple-1") < at("quality-1")) {
		t.Errorf("the findings reached the ledger at %d, %d, %d; want the graph's order", at("spec-1"), at("simple-1"), at("quality-1"))
	}
	for _, rv := range []string{"spec", "simple", "quality"} {
		if !strings.Contains(promptOf(t, r, "build-"+rv+"-1"), ".ygg-inputs/"+rv+"/change.md") {
			t.Errorf("reviewer %s was not given its change in its own input folder", rv)
		}
	}
	if _, err := os.Stat(filepath.Join(r.RepoDir("repos/app"), ".ygg-inputs")); err == nil {
		if left, _ := os.ReadDir(filepath.Join(r.RepoDir("repos/app"), ".ygg-inputs")); len(left) > 0 {
			t.Errorf("input files were left behind: %v", left)
		}
	}
}

// A reviewer that writes in the leaf still stops the run at policy-violation, side by side; the others' input files
// are not taken for its doing.
func TestAReviewerThatWritesStillStopsTheRunSideBySide(t *testing.T) {
	t.Parallel()
	marks, seen := t.TempDir(), t.TempDir()
	script := bigWork("{ in: 10, out: 10, turns: 1 }") +
		"  build-spec:\n" + meet(marks, seen, "spec", "") +
		"  build-simple:\n" + strings.Replace(meet(marks, seen, "simple", ""), "} } ]", "} }, "+write("stray.txt", "x")+" ]", 1) +
		"  build-quality:\n" + meet(marks, seen, "quality", "")
	r, _ := startSandboxed(t, threeReviewers, script)
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusStopped || r.State.PendingGate != gungnir.GatePolicyViolation {
		t.Fatalf("Advance() = %+v, %v, gate %s; want a stop at policy-violation", out, err, r.State.PendingGate)
	}
	gates, _ := filepath.Glob(filepath.Join(r.Dir, "gates", "*.md"))
	var gate string
	for _, g := range gates {
		b, _ := os.ReadFile(g)
		gate += string(b)
	}
	if !strings.Contains(gate, "stray.txt") || strings.Contains(gate, ".ygg-inputs") {
		t.Errorf("the gate files say:\n%s\nwant stray.txt named, and no input file", gate)
	}
}

// Past 80% of a cap, the reviewers are asked one after another: a cap is passed by one session at most, as before.
func TestPastEightyPercentOfACapTheReviewersAreAskedInOrder(t *testing.T) {
	t.Parallel()
	script, seen := roundScript(t, "{ in: 10, out: 10, turns: 85 }")
	r, _ := startSandboxed(t, threeReviewers, script)
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want a run that is done; escalation %+v", out, err, r.State.Loops["build"].Escalation)
	}
	got := seenBy(t, seen)
	if got["spec"] != 1 || got["simple"] != 2 || got["quality"] != 3 {
		t.Errorf("the reviewers saw %v started; want 1, 2 and 3: one after another", got)
	}
}

var turnLine = regexp.MustCompile(`You have (\d+) turns`)

// Side by side, the reviewers share the turns the caps still allow: what they are given together never passes it.
func TestReviewersSideBySideShareTheTurnsLeft(t *testing.T) {
	t.Parallel()
	script, _ := roundScript(t, "{ in: 10, out: 10, turns: 10 }")
	nodes := strings.ReplaceAll(threeReviewers, "output: ygg.review/v1 }", "output: ygg.review/v1, max_turns: 40 }")
	r, _ := startSandboxed(t, nodes, script)
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want a run that is done; escalation %+v", out, err, r.State.Loops["build"].Escalation)
	}
	sum := 0
	for _, rv := range []string{"spec", "simple", "quality"} {
		m := turnLine.FindStringSubmatch(promptOf(t, r, "build-"+rv+"-1"))
		if m == nil {
			t.Fatalf("reviewer %s was told no turn budget", rv)
		}
		n, _ := strconv.Atoi(m[1])
		if n < 1 {
			t.Errorf("reviewer %s was given %d turns", rv, n)
		}
		sum += n
	}
	if sum > 90 {
		t.Errorf("the three reviewers were given %d turns together; the caps allowed 90", sum)
	}
}
