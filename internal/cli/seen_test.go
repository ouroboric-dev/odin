package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/run"
)

// asGiven runs ygg with args as they are: ygg of these tests adds the code of the stop to an answer that has none.
func asGiven(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := Main(context.Background(), args, &out, &errOut)
	return code, out.String(), errOut.String()
}

var printedCode = regexp.MustCompile(`ygg run (?:approve|reject) \S+ \S+ --seen ([0-9a-f]{8})`)

// codeIn is the code of the commands printed in text, as a person copies it.
func codeIn(t *testing.T, text string) string {
	t.Helper()
	m := printedCode.FindStringSubmatch(text)
	if m == nil {
		t.Fatalf("no command with a code:\n%s", text)
	}
	return m[1]
}

// atTheDesignGate is a run of the toy graph that waits at design-gate, with the code it printed. Its designer answers
// twice, so that a rejection stops the run there again.
func atTheDesignGate(t *testing.T) (dir, id, runDir, seen string) {
	t.Helper()
	dir, config := project(t, "script.yaml", "")
	toy, err := filepath.Abs("../../testdata/toy/script.yaml")
	if err != nil {
		t.Fatal(err)
	}
	again := filepath.Join(t.TempDir(), "script.yaml")
	put(t, again, strings.Replace(read(t, toy), "  spec:\n", "    - result: { status: ok, output: '{\"summary\": \"again\"}' }\n  spec:\n", 1))
	put(t, config, strings.ReplaceAll(read(t, config), toy, again))
	code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t))
	if code != ExitStopped {
		t.Fatalf("run: exit %d:\n%s%s", code, out, errOut)
	}
	id = runID(t, dir)
	return dir, id, run.Dir(dir, id), codeIn(t, out)
}

func wantSeenRefusal(t *testing.T, runDir, words string, args ...string) string {
	t.Helper()
	before := runFiles(t, runDir)
	code, out, errOut := asGiven(t, args...)
	if code != ExitRefused || !strings.Contains(errOut, words) {
		t.Errorf("%q: exit %d, want %d with %q:\n%s%s", args[1:], code, ExitRefused, words, out, errOut)
	}
	if after := runFiles(t, runDir); after != before {
		t.Errorf("%q: the refusal changed run.json or the ledger", args[1:])
	}
	return errOut
}

func TestAnAnswerNeedsTheStopsCode(t *testing.T) {
	t.Parallel()
	dir, id, runDir, seen := atTheDesignGate(t)
	gate, err := os.ReadFile(filepath.Join(runDir, "gates", "design-gate-1.md"))
	if err != nil {
		t.Fatal(err)
	}
	if got := codeIn(t, string(gate)); got != seen {
		t.Errorf("the gate file has the code %s and the terminal %s", got, seen)
	}
	for _, verb := range []string{"approve", "reject"} {
		args := []string{"run", verb, id, "design-gate", "--project", dir}
		if verb == "reject" {
			args = append(args, "--reason", "no")
		}
		for words, more := range map[string][]string{"needs --seen": nil, "is not the code": {"--seen", "00000000"}} {
			errOut := wantSeenRefusal(t, runDir, words, append(args, more...)...)
			if !strings.Contains(errOut, "ygg view status "+id) || strings.Contains(errOut, seen) {
				t.Errorf("the refusal names no command that shows the stop, or prints the code:\n%s", errOut)
			}
		}
	}
	if code, out, errOut := asGiven(t, "run", "approve", id, "design-gate", "--seen", seen, "--project", dir); code != ExitDone {
		t.Errorf("approve with the code: exit %d:\n%s%s", code, out, errOut)
	}
}

func TestAnAnswerSentTwice(t *testing.T) {
	t.Parallel()
	dir, id, runDir, seen := atTheDesignGate(t)
	reject := []string{"run", "reject", id, "design-gate", "--seen", seen, "--reason", "again", "--project", dir}
	code, out, errOut := asGiven(t, reject...)
	if code != ExitStopped || !strings.Contains(out, "approval point design-gate") {
		t.Fatalf("reject: exit %d:\n%s%s", code, out, errOut)
	}
	if next := codeIn(t, out); next == seen {
		t.Error("the run stops at the same node again with the same code")
	}
	wantSeenRefusal(t, runDir, "is not the code", reject...)
	ledger := read(t, filepath.Join(runDir, "ledger.jsonl"))
	if n := strings.Count(ledger, `"event":"gate_rejected"`); n != 1 {
		t.Errorf("the ledger has %d rejections", n)
	}
	if !strings.Contains(ledger, `"ygg.gate.seen":{"code":"`+seen+`"`) {
		t.Errorf("the rejection does not hold what was seen:\n%s", ledger)
	}
	if strings.Contains(ledger, `"ygg.person.login"`) {
		t.Error("the ledger names a person")
	}
}

func TestAnAnswerSentTwiceBetweenTwoParts(t *testing.T) {
	t.Parallel()
	dir, id, runDir, _ := waitsBeforeAPart(t, "The page is up.")
	s, err := run.LoadState(runDir)
	if err != nil {
		t.Fatal(err)
	}
	approve := []string{"run", "approve", id, "part-done", "--seen", s.Stop.Code, "--note", "I asked the team.", "--project", dir}
	code, out, errOut := asGiven(t, approve...)
	if code != ExitStopped {
		t.Fatalf("approve: exit %d:\n%s%s", code, out, errOut)
	}
	next := codeIn(t, out)
	if next == s.Stop.Code {
		t.Error("an answer that was taken left the stop its code")
	}
	wantSeenRefusal(t, runDir, "is not the code", approve...)
	if s, err = run.LoadState(runDir); err != nil {
		t.Fatal(err)
	}
	if n := len(s.Parts[1].Tries); n != 1 {
		t.Errorf("%d tries, want 1", n)
	}
	// The part file that ygg wrote again has the new code, and it is taken.
	part := read(t, filepath.Join(runDir, "gates", "part-done-2.md"))
	if got := codeIn(t, part); got != next {
		t.Errorf("the part file has the code %s, the terminal %s", got, next)
	}
	if code, out, errOut := asGiven(t, "run", "approve", id, "part-done", "--seen", next, "--project", dir); code != ExitStopped {
		t.Errorf("approve with the new code: exit %d:\n%s%s", code, out, errOut)
	}
}

func TestAChangedDocument(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(t *testing.T, dir, id, runDir string) string{
		"the gate file": func(t *testing.T, _, _, runDir string) string {
			path := filepath.Join(runDir, "gates", "design-gate-1.md")
			put(t, path, read(t, path)+"\nmore\n")
			return "gates/design-gate-1.md"
		},
		"an output": func(t *testing.T, _, _, runDir string) string {
			path := filepath.Join(runDir, "outputs", "design.json")
			put(t, path, read(t, path)+"\n")
			return "outputs/design.json"
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir, id, runDir, seen := atTheDesignGate(t)
			changed := change(t, dir, id, runDir)
			approve := []string{"run", "approve", id, "design-gate", "--seen", seen, "--project", dir}
			errOut := wantSeenRefusal(t, runDir, changed, approve...)
			if !strings.Contains(errOut, "ygg run resume "+id) {
				t.Errorf("the refusal does not say how to record what is there now:\n%s", errOut)
			}
			code, out, errOut := asGiven(t, "run", "resume", id, "--project", dir)
			if code != ExitStopped || !strings.Contains(out+errOut, changed) {
				t.Fatalf("resume: exit %d, want %d naming %s:\n%s%s", code, ExitStopped, changed, out, errOut)
			}
			next := codeIn(t, out)
			if next == seen {
				t.Fatal("resume recorded a change and kept the code")
			}
			wantSeenRefusal(t, runDir, "is not the code", approve...)
			if code, out, errOut := asGiven(t, "run", "approve", id, "design-gate", "--seen", next, "--project", dir); code != ExitDone {
				t.Errorf("approve after resume: exit %d:\n%s%s", code, out, errOut)
			}
		})
	}
}

// A commit made in a leaf while the run waits refuses the answer too. A resume does not record it: it refuses a leaf
// that moved, as it did before, until the leaf is put back.
func TestACommitInALeafRefusesTheAnswer(t *testing.T) {
	t.Parallel()
	dir, id, runDir, seen := atTheDesignGate(t)
	leaf := filepath.Join(dir, "repos", "app")
	in := func(args ...string) {
		t.Helper()
		if _, err := git.Run(t.Context(), leaf, args...); err != nil {
			t.Fatal(err)
		}
	}
	in("-c", "user.name=Reviewer", "-c", "user.email=reviewer@example.com", "commit", "-q", "--allow-empty", "-m", "Other work.")
	approve := []string{"run", "approve", id, "design-gate", "--seen", seen, "--project", dir}
	wantSeenRefusal(t, runDir, "repos/app", approve...)
	if code, _, errOut := asGiven(t, "run", "resume", id, "--project", dir); code != ExitRefused {
		t.Errorf("resume: exit %d, %s", code, errOut)
	}
	in("reset", "-q", "--hard", "HEAD~1")
	if code, out, errOut := asGiven(t, approve...); code != ExitDone {
		t.Errorf("approve once the leaf is back: exit %d:\n%s%s", code, out, errOut)
	}
}

func TestResumeKeepsTheCodeAndRecordsAnOlderStop(t *testing.T) {
	t.Parallel()
	dir, id, runDir, seen := atTheDesignGate(t)
	code, out, errOut := asGiven(t, "run", "resume", id, "--project", dir)
	if code != ExitStopped || codeIn(t, out) != seen {
		t.Fatalf("resume: exit %d, want the code %s:\n%s%s", code, seen, out, errOut)
	}
	s, err := run.LoadState(runDir)
	if err != nil {
		t.Fatal(err)
	}
	s.Stop = nil // as an older ygg left it
	if err := s.Save(runDir); err != nil {
		t.Fatal(err)
	}
	wantSeenRefusal(t, runDir, "ygg run resume "+id, "run", "approve", id, "design-gate", "--seen", seen, "--project", dir)
	code, out, errOut = asGiven(t, "run", "resume", id, "--project", dir)
	if code != ExitStopped {
		t.Fatalf("resume: exit %d:\n%s%s", code, out, errOut)
	}
	if code, out, errOut = asGiven(t, "run", "approve", id, "design-gate", "--seen", codeIn(t, out), "--project", dir); code != ExitDone {
		t.Errorf("approve: exit %d:\n%s%s", code, out, errOut)
	}
}

// A refusal comes before a source runs and before a kept update is sent.
func TestARefusalRunsNoSource(t *testing.T) {
	t.Parallel()
	dir, adir, id, file, back := heldItem(t)
	back()
	before := len(requests(t, adir))
	for _, args := range [][]string{
		{"run", "approve", id, pendingGate(t, dir, id), "--project", dir, "--config", file},
		{"run", "approve", id, pendingGate(t, dir, id), "--seen", "00000000", "--project", dir, "--config", file},
	} {
		// With the tracker's made-up token there, so that nothing but the stop's code can stop the source.
		var o, e bytes.Buffer
		c := &command{ctx: context.Background(), in: strings.NewReader(""), out: &o, err: &e,
			environ: func() []string { return []string{"PATH=" + os.Getenv("PATH"), "MY_TOKEN=fake-token-123"} }}
		code := c.runGroup(args[1:])
		c.closeCredentials()
		out, errOut := o.String(), e.String()
		if code != ExitRefused {
			t.Errorf("%q: exit %d:\n%s%s", args, code, out, errOut)
		}
	}
	if after := len(requests(t, adir)); after != before {
		t.Errorf("a refusal started the tracker's adapter %d time(s)", after-before)
	}
	if _, _, ok := readPendingFile(t, dir, id); !ok {
		t.Error("the kept update was sent")
	}
	if _, err := os.Stat(run.Dir(dir, id)); err != nil {
		t.Fatal(err)
	}
}

// A resume records no stop whose gate file is gone: what it showed can't be hashed, and no answer is bound to nothing.
func TestResumeRefusesAStopWhoseGateFileIsGone(t *testing.T) {
	t.Parallel()
	dir, id, runDir, seen := atTheDesignGate(t)
	files, err := filepath.Glob(filepath.Join(runDir, "gates", "*.md"))
	if err != nil || len(files) != 1 {
		t.Fatalf("the gate files are %v, %v", files, err)
	}
	if err := os.Remove(files[0]); err != nil {
		t.Fatal(err)
	}
	wantSeenRefusal(t, runDir, "design-gate", "run", "approve", id, "design-gate", "--seen", seen, "--project", dir)
	code, _, errOut := asGiven(t, "run", "resume", id, "--project", dir)
	if code == ExitDone || code == ExitStopped || !strings.Contains(errOut, "is gone") {
		t.Errorf("resume: exit %d, %s; want a refusal that says the gate file is gone", code, errOut)
	}
}

// unseen is s with the codes of the stops taken out of its commands, for a test of their other words.
func unseen(s string) string {
	return regexp.MustCompile(` --seen [0-9a-f]{8}`).ReplaceAllString(s, "")
}

// The status of a stopped run gives the code on a line of its own, which a script reads; for a stop with no record it
// says in words that it takes no answer yet, and how to record it, and has no such line.
func TestStatusGivesTheCode(t *testing.T) {
	t.Parallel()
	dir, id, runDir, seen := atTheDesignGate(t)
	line := regexp.MustCompile(`(?m)^seen:.*$`)
	status := func() string {
		t.Helper()
		code, out, errOut := asGiven(t, "view", "status", id, "--project", dir)
		if code != ExitDone {
			t.Fatalf("status: exit %d:\n%s%s", code, out, errOut)
		}
		return out
	}
	out := status()
	if got := line.FindAllString(out, -1); len(got) != 1 || !regexp.MustCompile(`^seen: +`+seen+`$`).MatchString(got[0]) {
		t.Errorf("the lines of the code are %q; want one, with %s and nothing else:\n%s", got, seen, out)
	}
	if waiting := regexp.MustCompile(`(?m)^waiting:.*$`).FindString(out); waiting == "" || strings.Contains(waiting, seen) {
		t.Errorf("the waiting line is %q", waiting)
	}

	s, err := run.LoadState(runDir)
	if err != nil {
		t.Fatal(err)
	}
	s.Stop = nil
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(runDir, "run.json"), string(b))
	out = status()
	if line.MatchString(out) || !strings.Contains(out, "takes no answer") || !strings.Contains(out, "ygg run resume "+id+" --project ") {
		t.Errorf("a stop with no record has the status:\n%s", out)
	}

	if code, out, errOut := asGiven(t, "run", "resume", id, "--project", dir); code != ExitStopped {
		t.Fatalf("resume: exit %d:\n%s%s", code, out, errOut)
	}
	got := line.FindString(status())
	if code, out, errOut := asGiven(t, "run", "approve", id, "design-gate", "--seen", strings.TrimSpace(strings.TrimPrefix(got, "seen:")), "--project", dir); code != ExitDone {
		t.Fatalf("approve with the status's code %q: exit %d:\n%s%s", got, code, out, errOut)
	}
	if out := status(); line.MatchString(out) {
		t.Errorf("a run that does not wait has a line of a code:\n%s", out)
	}
	// The flag of the run page's earlier answers is gone.
	if code, _, errOut := asGiven(t, "run", "approve", id, "design-gate", "--expect-stop", "design@x", "--project", dir); code != ExitRefused || !strings.Contains(errOut, "expect-stop") {
		t.Errorf("--expect-stop: exit %d, %s", code, errOut)
	}
}
