package cli

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/runindex"
	"github.com/ouroboric-dev/odin/internal/task/tasktest"
)

// intoItsCopy moves the run id, which works in place in the project at dir, into a copy in the work folder work, as if it had
// started there, and returns the project's copy. The folder dir is the operator's project afterwards, without the run.
func intoItsCopy(t *testing.T, work, dir, id string) string {
	t.Helper()
	c, _, err := runcopy.Make(t.Context(), runcopy.Spec{Work: work, Run: id, Project: dir})
	if err != nil {
		t.Fatal(err)
	}
	copied, aside := filepath.Join(runcopy.Root(work, id), c.Name), dir+"-aside"
	for _, move := range [][2]string{{copied, aside}, {dir, copied}, {aside, dir}} {
		if err := os.Rename(move[0], move[1]); err != nil {
			t.Fatal(err)
		}
	}
	state := filepath.Join(run.Dir(copied, id), "run.json") // it names the folder that the run started in
	put(t, state, strings.ReplaceAll(read(t, state), dir, copied))
	return copied
}

// runAtAGate is a project with a run that waits at the toy graph's first gate.
func runAtAGate(t *testing.T) (dir, id string) {
	t.Helper()
	dir, config := project(t, "script.yaml", "")
	if code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t), "--mode", "step-by-step"); code != ExitStopped {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	return dir, runID(t, dir)
}

// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestEveryCommandFindsARunInItsCopy(t *testing.T) {
	givenUp := func(t *testing.T) (string, string) {
		dir, id, _, _, _ := givenUpGallery(t)
		return dir, id
	}
	done := func(t *testing.T) (string, string) {
		dir, _, id, _ := gradedRun(t, true)
		engineStub(t, tasktest.Results(nil), "[]")
		return dir, id
	}
	export := filepath.Join(t.TempDir(), "review.html")
	for _, c := range []struct {
		name  string
		start func(t *testing.T) (dir, id string)
		args  []string // ID is the run's id, GATE the gate it waits at
		code  int
		out   string // what the command prints, DIR being the folder of the run's records
	}{
		{"resume", runAtAGate, []string{"run", "resume", "ID"}, ExitStopped, "Read DIR/gates"},
		{"approve", runAtAGate, []string{"run", "approve", "ID", "GATE"}, ExitStopped, "Read DIR/gates"},
		{"reject", runAtAGate, []string{"run", "reject", "ID", "GATE", "--reason", "again"}, ExitFailed, `no attempt 2 for node "design"`},
		{"retry", givenUp, []string{"run", "retry", "ID", "gallery-T002"}, ExitDone, "Task gallery-T002 is to do again"},
		{"review", uiToy, []string{"run", "review", "ID", "GATE", "--export", export}, ExitDone, "Wrote " + export},
		{"grade", done, []string{"run", "grade", "ID"}, ExitDone, "DIR/score.json"},
		{"score", runAtAGate, []string{"run", "score", "ID", "--score", "7", "--well", "a", "--wrong", "b"}, ExitDone, "DIR/record.json"},
		{"record", runAtAGate, []string{"run", "record", "ID"}, ExitDone, "DIR/record.json"},
		{"report", runAtAGate, []string{"run", "report", "ID"}, ExitDone, "report: DIR/report.md"},
		{"report --redact", runAtAGate, []string{"run", "report", "ID", "--redact"}, ExitDone, "# ygg evidence: run ID"},
		{"view status", runAtAGate, []string{"view", "status", "ID"}, ExitDone, "folder:   DIR\n"},
		{"view metrics", runAtAGate, []string{"view", "metrics", "ID"}, ExitDone, "ID"},
		{"view metrics --compare", runAtAGate, []string{"view", "metrics", "--compare", "ID", "ID"}, ExitDone, "ID"},
		{"runs rename", runAtAGate, []string{"runs", "rename", "ID", "Fix the login"}, ExitDone, "renamed ID"},
	} {
		t.Run(c.name, func(t *testing.T) {
			work := workFolder(t)
			dir, id := c.start(t)
			gate := pendingGate(t, dir, id)
			copied := intoItsCopy(t, work, dir, id)
			t.Chdir(t.TempDir())
			fill := strings.NewReplacer("ID", id, "GATE", gate, "DIR", run.Dir(copied, id)).Replace
			args := make([]string, len(c.args))
			for i, a := range c.args {
				args[i] = fill(a)
			}
			code, out, errOut := ygg(t, args...)
			if code != c.code || !strings.Contains(out+errOut, fill(c.out)) {
				t.Errorf("exit %d, want %d with %q:\n%s%s", code, c.code, fill(c.out), out, errOut)
			}
			if _, err := os.Lstat(filepath.Join(dir, ".factory")); err == nil {
				t.Error("the command wrote in the operator's project")
			}
		})
	}
	t.Run("graph --run", func(t *testing.T) {
		work := workFolder(t)
		dir, id := runAtAGate(t)
		intoItsCopy(t, work, dir, id)
		config := graphConfig(t, false)
		t.Chdir(t.TempDir())
		address, stop := graphServing(t, "graph", "--config", config, "--run", id)
		res, err := http.Get(address + "api/run?id=" + id)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Errorf("the run = %d, want 200", res.StatusCode)
		}
		stop()
	})
}

// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestARunIsLookedForInTheProjectThatIsNamed(t *testing.T) {
	work := workFolder(t)
	const unknown = "20261225-120000-ffffff"
	dir, id := runAtAGate(t)
	copied := intoItsCopy(t, work, dir, id)
	other, placed := runAtAGate(t)
	inside := filepath.Join(other, "docs", "deep")
	if err := os.MkdirAll(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	status := func(t *testing.T, words []string, code int, args ...string) {
		t.Helper()
		got, out, errOut := ygg(t, append([]string{"view", "status"}, args...)...)
		if got != code {
			t.Errorf("%q: exit %d, want %d:\n%s%s", args, got, code, out, errOut)
		}
		for _, w := range words {
			if !strings.Contains(out+errOut, w) {
				t.Errorf("%q: no %q in:\n%s%s", args, w, out, errOut)
			}
		}
	}
	lines := func(project, folder, id string) []string {
		return []string{"\nproject:  " + project + "\n", "\nfolder:   " + run.Dir(folder, id) + "\n"}
	}

	t.Chdir(inside)
	status(t, lines(dir, copied, id), ExitDone, id)
	status(t, lines(dir, copied, id), ExitDone, id, "--project", dir)
	status(t, lines(dir, copied, id), ExitDone, id, "--project", copied)
	status(t, lines(other, other, placed), ExitDone, placed) // the nearest project
	status(t, lines(other, other, placed), ExitDone, placed, "--project", other)
	status(t, []string{id, dir}, ExitRefused, id, "--project", other)
	status(t, []string{"no run " + unknown + " in " + other, filepath.Join(work, "runs")}, ExitRefused, unknown)

	// A person's name for another project's run changes nothing in it.
	before := runFiles(t, run.Dir(copied, id))
	for _, args := range [][]string{{"runs", "rename", id, "x"}, {"run", "approve", id, pendingGate(t, copied, id)}, {"run", "resume", id}} {
		if code, out, errOut := ygg(t, append(args, "--project", other)...); code != ExitRefused || !strings.Contains(errOut, dir) {
			t.Errorf("%q in another project: exit %d:\n%s%s", args, code, out, errOut)
		}
	}
	if runFiles(t, run.Dir(copied, id)) != before {
		t.Error("a refused command changed the run")
	}
	if code, out, errOut := ygg(t, "runs", "rename", id, "Fix the login", "--project", dir); code != ExitDone {
		t.Errorf("rename with the operator's project: exit %d:\n%s%s", code, out, errOut)
	}

	// With no config.yaml, or one that cannot be read, a run in place is still found.
	file := filepath.Join(os.Getenv("YGG_HOME"), "config.yaml")
	put(t, file, "folder: [\n")
	status(t, lines(other, other, placed), ExitDone, placed)
	status(t, []string{"no run " + id + " in " + other, "config.yaml"}, ExitRefused, id)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	status(t, lines(other, other, placed), ExitDone, placed)
	status(t, []string{"no run " + id + " in " + other}, ExitRefused, id)
}

// serial: sets HOME and YGG_HOME.
func TestRenameOfARunInItsCopy(t *testing.T) {
	work := workFolder(t)
	dir, id := runAtAGate(t)
	copied := intoItsCopy(t, work, dir, id)
	idx, err := index()
	if err != nil {
		t.Fatal(err)
	}
	rename := func(name string) {
		t.Helper()
		if code, out, errOut := ygg(t, "runs", "rename", id, name); code != ExitDone {
			t.Fatalf("exit %d:\n%s%s", code, out, errOut)
		}
		if s, err := run.LoadState(run.Dir(copied, id)); err != nil || s.Name != name {
			t.Errorf("the name in run.json is %q, %v; want %q", s.Name, err, name)
		}
	}
	rename("Not in the index")
	if l, ok := idx.Last(run.Dir(copied, id)); ok {
		t.Errorf("the index got the line %+v, with no more than a name", l)
	}
	if err := idx.Append(runindex.Line{Event: runindex.EventStart, Run: id, Dir: run.Dir(copied, id), Workspace: "lab"}); err != nil {
		t.Fatal(err)
	}
	rename("In the index")
	if l, ok := idx.Last(run.Dir(copied, id)); !ok || l.Name != "In the index" || l.Workspace != "lab" {
		t.Errorf("the index has %+v", l)
	}
}

// Evidence that a person pastes names no folder of the machine.
func TestTheEvidenceLeavesTheFoldersOut(t *testing.T) {
	t.Parallel()
	dir, id := runAtAGate(t)
	code, out, errOut := ygg(t, "run", "report", "--redact", id, "--project", dir)
	if code != ExitDone || !strings.Contains(out, "run:      "+id) || strings.Contains(out, "folder:") || strings.Contains(out, "project:") {
		t.Errorf("exit %d:\n%s%s", code, out, errOut)
	}
}
