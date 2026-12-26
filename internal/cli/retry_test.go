package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// ygg run retry (spec §7.3, change given-up-tasks): a given-up task of a run that is not running is taken up again.

// givenUpGallery runs the toy realms' graph unattended on "Example Studio"'s toy product, from a realm store of the
// test's own: task 2's implementer builds nothing twice, so its loop gives up, task 4 is blocked with it, and the
// run ends with exit code 5. A third session of task 2 would build the page. It returns the project, the run's id
// and folder, the realm store and the brief.
func givenUpGallery(t *testing.T) (dir, id, runDir, store, brief string) {
	t.Helper()
	dir, cfg, store, brief := givenUpProject(t)
	code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", cfg, "--graph", "midgard-toy", "--brief", brief)
	if code != ExitBlocked || !strings.Contains(out, "gallery-T004: it depends on gallery-T002, which is blocked") {
		t.Fatalf("run: exit %d, want %d with tasks 2 and 4 given up:\n%s%s", code, ExitBlocked, out, errOut)
	}
	id = runID(t, dir)
	return dir, id, run.Dir(dir, id), store, brief
}

// givenUpProject is the project, the config, the realm store and the brief of givenUpGallery, before the run.
func givenUpProject(t *testing.T) (dir, cfg, store, brief string) {
	t.Helper()
	dir = treetest.Project(t)
	script, err := os.ReadFile("../../testdata/realms-scripts/gallery.yaml")
	if err != nil {
		t.Fatal(err)
	}
	built := "    - actions: [ { write: { path: web.txt, content: \"done\\n\" } } ]\n      result: { status: ok, summary: built the page, usage: { in: 2000, out: 200, turns: 4 }, output: '{\"summary\": \"done\"}' }\n"
	idle := "    - result: { status: ok, summary: did nothing, output: '{\"summary\": \"done\"}' }\n"
	broken := strings.Replace(string(script), built, idle+idle+built, 1)
	if broken == string(script) {
		t.Fatal("the script was not changed")
	}
	path := filepath.Join(t.TempDir(), "gallery-given-up.yaml")
	if err := os.WriteFile(path, []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	store = t.TempDir()
	if err := os.CopyFS(store, os.DirFS(realmsDir(t))); err != nil {
		t.Fatal(err)
	}
	body := "mode: unattended\ngates:\n  design: auto\nroles:\n  planner: { agent: scripted, model: none, options: { script: " + path + " } }\n  implementer: { agent: scripted, model: none, options: { script: " + path + " } }\n" +
		"budget:\n  per_run: { tokens: 1000000, turns: 1000 }\n  per_day: { tokens: 2000000, turns: 2000 }\nrealms:\n  dir: " + store + "\ngraphs:\n  dir: " + store + "\n"
	cfg = filepath.Join(t.TempDir(), "factory.yaml")
	if err := os.WriteFile(cfg, []byte(withJournal(t, body)), 0o644); err != nil {
		t.Fatal(err)
	}
	brief = writeFile(t, "brief.md", "Build the toy product of Example Studio.\n")
	return dir, cfg, store, brief
}

// runFiles are the run's state and ledger, as bytes: a refused command leaves both as they were.
func runFiles(t *testing.T, runDir string) string {
	t.Helper()
	var b strings.Builder
	for _, f := range []string{"run.json", "ledger.jsonl"} {
		data, err := os.ReadFile(filepath.Join(runDir, f))
		if err != nil {
			t.Fatal(err)
		}
		b.Write(data)
	}
	feats, _ := os.ReadFile(filepath.Join(runDir, "..", "..", "features.json"))
	b.Write(feats)
	return b.String()
}

func TestRetryBuildsAGivenUpTaskOfARunThatEndedAndItsDependents(t *testing.T) {
	t.Parallel()
	dir, id, runDir, _, _ := givenUpGallery(t)
	code, out, errOut := ygg(t, "run", "retry", id, "gallery-T002", "--reason", "Build the page this time.", "--project", dir)
	if code != ExitDone {
		t.Fatalf("retry: exit %d, want %d:\n%s%s", code, ExitDone, out, errOut)
	}
	for _, want := range []string{"Task gallery-T002 is to do again", "gallery-T004", "Run " + id + " is done."} {
		if !strings.Contains(out, want) {
			t.Errorf("the output lacks %q:\n%s", want, out)
		}
	}
	_, status, _ := ygg(t, "view", "status", id, "--project", dir)
	if !strings.Contains(status, "tasks:    4 (4 done, 0 doing, 0 to do, 0 blocked)") || strings.Contains(status, "blocked:") {
		t.Errorf("status after the retry:\n%s", status)
	}
	ledger, _ := os.ReadFile(filepath.Join(runDir, "ledger.jsonl"))
	if !strings.Contains(string(ledger), `"event":"task_retried"`) || !strings.Contains(string(ledger), `"ygg.result":"gallery-T002 gallery-T004"`) ||
		!strings.Contains(string(ledger), `"ygg.note":"Build the page this time."`) {
		t.Errorf("the ledger lacks the retry:\n%s", ledger)
	}
	s, err := run.LoadState(runDir)
	if err != nil {
		t.Fatal(err)
	}
	if s.Attempts["gallery-t001-implement"] != 1 || s.Attempts["gallery-t003-implement"] != 1 || s.Attempts["gallery-t002-implement"] != 3 || s.Attempts["gallery-t004-implement"] != 1 {
		t.Errorf("sessions = %v; want the done tasks 1 and 3 built once, task 2 a third time, task 4 once", s.Attempts)
	}
	_, metrics, _ := ygg(t, "view", "metrics", id, "--project", dir)
	if !strings.Contains(metrics, "1 of them retries of a given-up task") {
		t.Errorf("ygg metrics does not count the retry as an intervention:\n%s", metrics)
	}
	// Nothing is blocked now: a second retry is refused.
	if code, _, errOut := ygg(t, "run", "retry", id, "gallery-T002", "--project", dir); code != ExitRefused || !strings.Contains(errOut, "not blocked") {
		t.Errorf("a retry of a done task: exit %d, %q", code, errOut)
	}
}

func TestRetryRefusesARunThatIsRunning(t *testing.T) {
	t.Parallel()
	dir, id, runDir, _, _ := givenUpGallery(t)
	before := runFiles(t, runDir)
	unlock, err := run.Lock(runDir) // what a ygg process that walks the run holds
	if err != nil {
		t.Fatal(err)
	}
	code, out, errOut := ygg(t, "run", "retry", id, "gallery-T002", "--project", dir)
	unlock()
	if code != ExitRefused || !strings.Contains(errOut, "is running") || !strings.Contains(errOut, id) {
		t.Errorf("retry of a running run: exit %d:\n%s%s\nwant a refusal that says the run is running", code, out, errOut)
	}
	if runFiles(t, runDir) != before {
		t.Error("the refused retry changed the run")
	}
}

func TestRetryRefusesATaskThatIsNotBlocked(t *testing.T) {
	t.Parallel()
	dir, id, runDir, _, _ := givenUpGallery(t)
	before := runFiles(t, runDir)
	code, out, errOut := ygg(t, "run", "retry", id, "gallery-T001", "--project", dir)
	if code != ExitRefused || !strings.Contains(errOut, "task gallery-T001 is done, not blocked") {
		t.Errorf("retry of a done task: exit %d:\n%s%s", code, out, errOut)
	}
	if code, _, errOut := ygg(t, "run", "retry", id, "gallery-T009", "--project", dir); code != ExitRefused || !strings.Contains(errOut, "has no task gallery-T009") || !strings.Contains(errOut, "gallery-T002") {
		t.Errorf("retry of a task the plan lacks: exit %d, %q; want a refusal that lists the task given up", code, errOut)
	}
	if runFiles(t, runDir) != before {
		t.Error("the refused retries changed the run")
	}
}

func TestRetryRefusesATaskBlockedOnlyBecauseOfAnotherAndNamesThatTask(t *testing.T) {
	t.Parallel()
	dir, id, runDir, _, _ := givenUpGallery(t)
	before := runFiles(t, runDir)
	code, out, errOut := ygg(t, "run", "retry", id, "gallery-T004", "--project", dir)
	if code != ExitRefused || !strings.Contains(errOut, "task gallery-T004 is blocked only because it depends on gallery-T002") || !strings.Contains(errOut, "ygg run retry "+id+" gallery-T002") {
		t.Errorf("retry of a dependent: exit %d:\n%s%s\nwant a refusal that names gallery-T002", code, out, errOut)
	}
	if runFiles(t, runDir) != before {
		t.Error("the refused retry changed the run")
	}
}

func TestRetryRefusesARunThatCannotBeResumed(t *testing.T) {
	t.Parallel()
	t.Run("a realm that changed since the run started", func(t *testing.T) {
		t.Parallel()
		dir, id, runDir, store, _ := givenUpGallery(t)
		before := runFiles(t, runDir)
		// The fix of a realm's rule: the run's prompts and checks are no longer the ones it began with (Q5).
		rules := filepath.Join(store, "helheim-toy", "prompts", "implementer.md")
		old, err := os.ReadFile(rules)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(rules, append(old, []byte("\nA rule added after the run started.\n")...), 0o644); err != nil {
			t.Fatal(err)
		}
		code, out, errOut := ygg(t, "run", "retry", id, "gallery-T002", "--project", dir)
		if code != ExitRefused || !strings.Contains(errOut, "can't be resumed") || !strings.Contains(errOut, "the realm helheim-toy changed since the run started") {
			t.Errorf("retry after a realm changed: exit %d:\n%s%s\nwant the refusal of a resume", code, out, errOut)
		}
		if runFiles(t, runDir) != before {
			t.Error("the refused retry changed the run")
		}
	})
	t.Run("a brief that changed", func(t *testing.T) {
		t.Parallel()
		dir, id, runDir, _, brief := givenUpGallery(t)
		before := runFiles(t, runDir)
		if err := os.WriteFile(brief, []byte("Build another product.\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		code, out, errOut := ygg(t, "run", "retry", id, "gallery-T002", "--project", dir)
		if code != ExitRefused || !strings.Contains(errOut, "can't be resumed") || !strings.Contains(errOut, "the brief changed") {
			t.Errorf("retry after the brief changed: exit %d:\n%s%s", code, out, errOut)
		}
		if runFiles(t, runDir) != before {
			t.Error("the refused retry changed the run")
		}
	})
}

func TestRetryRefusesBadUsageAndAReasonOfMoreThanOneLine(t *testing.T) {
	t.Parallel()
	dir, id, runDir, _, _ := givenUpGallery(t)
	before := runFiles(t, runDir)
	for name, args := range map[string][]string{
		"no task":             {"run", "retry", id, "--project", dir},
		"a reason of 2 lines": {"run", "retry", id, "gallery-T002", "--reason", "one\ntwo", "--project", dir},
		"a bad run id":        {"run", "retry", "not-a-run", "gallery-T002", "--project", dir},
		"a run that is not":   {"run", "retry", "20200101-000000-abcdef", "gallery-T002", "--project", dir},
	} {
		if code, out, errOut := ygg(t, args...); code != ExitRefused {
			t.Errorf("%s: exit %d, want %d:\n%s%s", name, code, ExitRefused, out, errOut)
		}
	}
	if runFiles(t, runDir) != before {
		t.Error("the refused retries changed the run")
	}
	if _, out, _ := ygg(t); out != "" {
		t.Errorf("ygg with no command wrote to stdout: %q", out)
	}
	if _, _, errOut := ygg(t, "nope"); !strings.Contains(errOut, "ygg run        retry   <run-id> <task> [--reason <text>]") {
		t.Errorf("the usage lacks ygg run retry:\n%s", errOut)
	}
}

// A run that waits before a part of the plan says what to do. A resume and an approval that finds nothing new end with exit code 3, a
// rejection is refused, and the retry takes the run up again. No plan of several parts starts yet, so the test makes the wait.
func TestARunThatWaitsBeforeAPart(t *testing.T) {
	t.Parallel()
	dir, id, runDir, _, _ := givenUpGallery(t)
	s, err := run.LoadState(runDir)
	if err != nil {
		t.Fatal(err)
	}
	const waits, on = "repos/api", "repos/web"
	for i, f := range s.Features {
		if f.ID == "gallery-T004" { // the task that depends on the given-up one, moved to the other repository
			s.Features[i].Status, s.Features[i].Why, s.Features[i].Layer = schema.TaskTodo, "", waits
		}
	}
	s.Parts = []run.PartRecord{{Part: schema.Part{Repository: on, Alone: "x", Needs: []schema.Need{}}},
		{Part: schema.Part{Repository: waits, Alone: "x", Needs: []schema.Need{{Repository: on, Reason: "x"}}}}}
	s.Status = run.StatusFailed
	if err := s.Save(runDir); err != nil {
		t.Fatal(err)
	}
	want := "Run " + id + " waits before the part \"" + waits + "\", at the approval point part-done. Nothing runs meanwhile. What to do:\n" +
		"- \"" + on + "\": the task gallery-T002 was given up, and \"" + waits + "\" needs all of this part. To take it up again and go on, run: ygg run retry " + id + " gallery-T002 --project " + dir + "\n"
	for i, args := range [][]string{{"run", "resume", id}, {"run", "resume", id}, {"run", "approve", id, "part-done"}} {
		before := runFiles(t, runDir)
		if code, out, errOut := ygg(t, append(args, "--project", dir)...); code != ExitStopped || out != want {
			t.Fatalf("%q: exit %d, want %d:\n%s%s\nwant\n%s", args, code, ExitStopped, out, errOut, want)
		}
		if after := runFiles(t, runDir); i > 0 && linesOfLedger(after) != linesOfLedger(before) {
			t.Errorf("%q wrote to the ledger", args)
		}
	}
	if code, out, errOut := ygg(t, "view", "status", id, "--project", dir); code != ExitDone || !strings.Contains(out, "\nwaiting:  part-done (before ") {
		t.Errorf("status: exit %d, without the name that approve takes:\n%s%s", code, out, errOut)
	}
	if code, _, errOut := ygg(t, "run", "reject", id, "part-done", "--reason", "No.", "--project", dir); code != ExitRefused {
		t.Errorf("reject: exit %d, %s", code, errOut)
	}
	// The retry builds the task and goes on. This run is in place, so nothing can be delivered, and the part waits for that now.
	code, out, errOut := ygg(t, "run", "retry", id, "gallery-T002", "--project", dir)
	if code != ExitStopped || !strings.Contains(out, "\n- \""+on+"\": its work is not on the branch "+run.Branch(id)+" of your repository: \"it was not delivered\". Once that is put right, run: ygg run approve "+id+" part-done") {
		t.Errorf("retry: exit %d, want %d:\n%s%s", code, ExitStopped, out, errOut)
	}
	if s, err = run.LoadState(runDir); err != nil || s.Features[1].ID != "gallery-T002" || s.Features[1].Status != schema.TaskDone {
		t.Errorf("after the retry the tasks are %+v, %v", s.Features, err)
	}
}

// linesOfLedger is how many lines the ledger has in what runFiles returned.
func linesOfLedger(files string) int { return strings.Count(files, `"ygg.run.id"`) }
