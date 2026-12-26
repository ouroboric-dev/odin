package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/run"
)

// waitsBeforeAPart is a run in place that waits at part-done before repos/api for the merge of repos/web, whose work is on its branch,
// with what the plan asks to be live. merge makes the landed work, with a later commit, the default branch as fetched
// from origin.
func waitsBeforeAPart(t *testing.T, live string) (dir, id, runDir string, merge func()) {
	t.Helper()
	dir, id, runDir, _, _ = givenUpGallery(t)
	s, err := run.LoadState(runDir)
	if err != nil {
		t.Fatal(err)
	}
	const waits, on = "repos/api", "repos/web"
	for i, f := range s.Features {
		if f.ID == "gallery-T004" {
			s.Features[i].Status, s.Features[i].Why, s.Features[i].Layer = schema.TaskTodo, "", waits
		}
	}
	s.Parts = []run.PartRecord{{Part: schema.Part{Repository: on, Alone: "x", Needs: []schema.Need{}}},
		{Part: schema.Part{Repository: waits, Alone: "x", Needs: []schema.Need{{Repository: on, Reason: "x", Live: live}}}}}
	s.Status = run.StatusFailed
	if err := s.Save(runDir); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := ygg(t, "run", "retry", id, "gallery-T002", "--project", dir); code != ExitStopped {
		t.Fatalf("retry: exit %d:\n%s%s", code, out, errOut)
	}
	if s, err = run.LoadState(runDir); err != nil {
		t.Fatal(err)
	}
	leaf := s.Leaves[on]
	raw, err := json.Marshal(schema.Delivery{Version: 1, Run: id, Repositories: []schema.DeliveredRepo{{Path: on, Kind: "leaf", GitDir: filepath.Join(dir, ".git", "modules", on),
		Branch: run.Branch(id), State: "delivered", Base: leaf.Base, Landed: leaf.Landed}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, schema.DeliveryFile), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	in := func(args ...string) {
		t.Helper()
		if _, err := git.Run(t.Context(), filepath.Join(dir, on), args...); err != nil {
			t.Fatal(err)
		}
	}
	in("remote", "add", "origin", "https://host.example/web.git")
	in("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	in("update-ref", "refs/remotes/origin/main", leaf.Base)
	return dir, id, runDir, func() {
		t.Helper()
		in("-c", "user.name=Reviewer", "-c", "user.email=reviewer@example.com", "commit", "-q", "--allow-empty", "-m", "Other work.")
		in("update-ref", "refs/remotes/origin/main", "HEAD")
		in("reset", "-q", "--hard", leaf.Landed)
	}
}

// ygg run approve <id> part-done looks for the merge, takes the word on what is live, and then the run goes on.
func TestApprovePartDone(t *testing.T) {
	t.Parallel()
	dir, id, runDir, merge := waitsBeforeAPart(t, "The page is up.")
	approve := func(want int, words string, more ...string) string {
		t.Helper()
		code, out, errOut := ygg(t, append([]string{"run", "approve", id, "part-done", "--project", dir}, more...)...)
		if code != want || !strings.Contains(out+errOut, words) {
			t.Errorf("approve %q: exit %d, want %d with %q:\n%s%s", more, code, want, words, out, errOut)
		}
		return out
	}
	approve(ExitStopped, "no merge of it was found")
	if out := approve(ExitStopped, "no merge of it was found", "--note", "I asked the team."); !strings.HasPrefix(out, "Your note was kept with this approval. The run still waits.\n") {
		t.Errorf("the output does not say that the note was kept:\n%s", out)
	}
	before := runFiles(t, runDir)
	approve(ExitRefused, "only after its merge", "--live", "repos/web")
	approve(ExitRefused, `it takes "repos/web"`, "--live", "repos/api")
	approve(ExitRefused, "want <repository>=<commit>", "--merged", "repos/web")
	approve(ExitRefused, "is no commit id", "--merged", "repos/web=main")
	approve(ExitRefused, "is named twice", "--merged", "repos/web=1234567", "--merged", "repos/web=1234567")
	if after := runFiles(t, runDir); linesOfLedger(after) != linesOfLedger(before) {
		t.Error("a refusal wrote to the ledger")
	}
	merge()
	if out := approve(ExitStopped, "Wait until this is live: \"The page is up.\"", "--note", "It is merged."); !strings.HasPrefix(out, "Warning: \"repos/web\" was merged as ") {
		t.Errorf("the output does not start with the warning:\n%s", out)
	}
	if strings.Contains(runFiles(t, runDir), `"gate_approved","ygg.gate.name":"part-done"`) {
		t.Error("the ledger has gate_approved while something was missing")
	}
	if out := approve(ExitDone, "", "--live", "repos/web"); !strings.HasPrefix(out, "Taken as your word, for the part \"repos/api\": this is live: \"The page is up.\"\n") {
		t.Errorf("the output does not start with the word that was taken:\n%s", out)
	}

	for _, gate := range []string{"tasks", "design"} {
		for _, option := range [][]string{{"--live", "repos/web"}, {"--merged", "repos/web=1234567"}, {"--part", "repos/web"}} {
			code, _, errOut := ygg(t, append([]string{"run", "approve", id, gate, "--project", dir}, option...)...)
			if code != ExitRefused || !strings.Contains(errOut, "answer the approval point part-done, and no other") {
				t.Errorf("%q at %s: exit %d, %s", option, gate, code, errOut)
			}
		}
	}

	// Only the lines where a person answered have the login name.
	raw, err := os.ReadFile(filepath.Join(runDir, "ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var with []string
	for line := range strings.Lines(string(raw)) {
		var e gungnir.Event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatal(err)
		}
		if e.Login != "" && e.Login != run.CurrentUser() {
			t.Errorf("the login name of %s is %q", e.Name, e.Login)
		}
		if e.Login != "" {
			with = append(with, string(e.Name))
		}
	}
	if got := strings.Join(with, " "); got != "part_live gate_approved" {
		t.Errorf("the login name is on the lines %q", got)
	}
}

// ygg run reject <id> part-done is refused, with what to do instead.
func TestRejectPartDone(t *testing.T) {
	t.Parallel()
	dir, id, runDir, _ := waitsBeforeAPart(t, "")
	before := runFiles(t, runDir)
	code, out, errOut := ygg(t, "run", "reject", id, "part-done", "--reason", "No.", "--project", dir)
	for _, want := range []string{"nothing can be rejected at part-done", "To end the run for good", "ygg run rm " + id} {
		if code != ExitRefused || !strings.Contains(errOut, want) {
			t.Errorf("reject: exit %d, want %d with %q:\n%s%s", code, ExitRefused, want, out, errOut)
		}
	}
	if after := runFiles(t, runDir); linesOfLedger(after) != linesOfLedger(before) {
		t.Error("the refusal wrote to the ledger")
	}
}

// A graph may have a node called part-done. What counts is the kind of the stop, not the name that was typed.
func TestANodeCalledPartDoneIsAnsweredAsItsOwnStop(t *testing.T) {
	t.Parallel()
	graph := t.TempDir()
	if err := os.CopyFS(graph, os.DirFS(toyRealm(t))); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(graph, "graph.yaml")
	was := read(t, file)
	now := strings.ReplaceAll(was, "design-gate", "part-done")
	if now == was {
		t.Fatal("the toy graph has no design-gate")
	}
	put(t, file, now)
	dir, config := project(t, "script.yaml", "")
	if code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", graph, "--mode", "step-by-step"); code != ExitStopped {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	id := runID(t, dir)
	for _, given := range [][]string{{"--part", "repos/web"}, {"--live", "repos/web"}, {"--merged", "repos/web=0123456789abcdef0123456789abcdef01234567"}} {
		before := runFiles(t, run.Dir(dir, id))
		code, out, errOut := ygg(t, append([]string{"run", "approve", id, "part-done", "--project", dir}, given...)...)
		if code != ExitRefused || !strings.Contains(errOut, "between two parts") || runFiles(t, run.Dir(dir, id)) != before {
			t.Errorf("%q: exit %d, want a refusal that changes nothing:\n%s%s", given, code, out, errOut)
		}
	}
	if code, out, errOut := ygg(t, "run", "approve", id, "part-done", "--project", dir, "--note", "Good."); code != ExitStopped || strings.Contains(out, "The run still waits") {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	if s, err := run.LoadState(run.Dir(dir, id)); err != nil || s.Pending != "spec-gate" {
		t.Errorf("the run waits at %q, want spec-gate: %v", s.Pending, err)
	}
}

// The answer names the stop: at a stop between two parts, the name of a node is no answer to it.
func TestAnotherNameIsNoAnswerBetweenTwoParts(t *testing.T) {
	t.Parallel()
	dir, id, runDir, merge := waitsBeforeAPart(t, "")
	merge()
	s, err := run.LoadState(runDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{s.Pending, "spec-gate"} {
		before := runFiles(t, runDir)
		if code, out, errOut := ygg(t, "run", "approve", id, name, "--project", dir); code != ExitRefused || runFiles(t, runDir) != before {
			t.Errorf("approve of %q: exit %d, want a refusal that changes nothing:\n%s%s", name, code, out, errOut)
		}
	}
}
