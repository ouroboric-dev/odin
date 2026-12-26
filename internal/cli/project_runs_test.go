package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runclean"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/runindex"
)

// copyWorld is an rmWorld with a work folder, and two projects: P has the run rmB in place and rmA and rmC in copies, Q
// has rmD in a copy.
type copyWorld struct {
	*rmWorld
	work, p, q, config string
	dirs               map[string]string // the records of each run
}

// copied writes the copy.json of a copy of project for run id, with no repository, and returns the project's copy.
func copied(t *testing.T, work, project, id string) string {
	t.Helper()
	b, err := json.Marshal(runcopy.Copy{Version: 1, Run: id, Project: project, Name: filepath.Base(project)})
	if err != nil {
		t.Fatal(err)
	}
	rmWrite(t, filepath.Join(runcopy.Root(work, id), runcopy.File), string(b))
	dir := filepath.Join(runcopy.Root(work, id), filepath.Base(project))
	rmWrite(t, filepath.Join(dir, "README.md"), "Example Studio\n")
	return dir
}

func newCopyWorld(t *testing.T) *copyWorld {
	t.Helper()
	w := &copyWorld{rmWorld: newRmWorld(t), work: t.TempDir(), p: rmProject(t, "slotbook"), q: rmProject(t, "gallery"),
		config: sandboxConfig(t, cleanEngine), dirs: map[string]string{}}
	rmWrite(t, filepath.Join(os.Getenv("YGG_HOME"), "config.yaml"), "folder: "+w.work+"\n")
	for id, dir := range map[string]string{rmA: copied(t, w.work, w.p, rmA), rmB: w.p, rmC: copied(t, w.work, w.p, rmC), rmD: copied(t, w.work, w.q, rmD)} {
		w.dirs[id] = w.add(t, dir, rmRun{id: id, config: w.config, status: "stopped", updated: time.Now().Add(-48 * time.Hour)})
		rmWrite(t, filepath.Join(w.dirs[id], "ledger.jsonl"), "")
	}
	return w
}

// sees fails unless text names the runs of P, in the order of their ids, and not the one of Q.
func (w *copyWorld) sees(t *testing.T, what, text string) {
	t.Helper()
	a, b, c := strings.Index(text, rmA), strings.Index(text, rmB), strings.Index(text, rmC)
	if a < 0 || b < a || c < b || strings.Contains(text, rmD) {
		t.Errorf("%s does not name %s, %s and %s in this order, without %s:\n%s", what, rmA, rmB, rmC, rmD, text)
	}
}

// names fails when text names the folder of a copy.
func (w *copyWorld) names(t *testing.T, what, text string) {
	t.Helper()
	if strings.Contains(text, w.work) {
		t.Errorf("%s names a copy:\n%s", what, text)
	}
}

// serial: sets YGG_HOME and PATH.
func TestViewsReadRunsInCopies(t *testing.T) {
	log := stubEngine(t)
	w := newCopyWorld(t)
	var listed []string
	for i, id := range []string{rmA, rmB, rmC, rmD} {
		n := string(rune('1' + i))
		listed = append(listed, `{"Id":"c`+strings.Repeat(n, 13)+`","State":"running","Labels":{"dev.ouroboric.ygg.run":"`+id+
			`","dev.ouroboric.ygg.leaf":"repos/app","com.docker.compose.project":"ygg-p`+n+`"}}`)
	}
	stubSays(t, log, "left", "["+strings.Join(listed, ",")+"]")
	stubSays(t, log, "pods", podJSON(podOf(rmC)))
	broken := filepath.Join(runcopy.Root(w.work, "20261201-080000-ffffff"), runcopy.File)
	rmWrite(t, broken, "{")
	view := func(t *testing.T, code int, args ...string) string {
		t.Helper()
		got, out, errOut := ygg(t, args...)
		if got != code {
			t.Fatalf("%q: exit %d, want %d:\n%s%s", args, got, code, out, errOut)
		}
		if n := strings.Count(errOut, broken); n != 1 || !strings.Contains(errOut, "warning: ") {
			t.Errorf("%q: %d warnings name %s, want one:\n%s", args, n, broken, errOut)
		}
		return out
	}

	t.Run("view metrics", func(t *testing.T) {
		w.sees(t, "the range", view(t, ExitDone, "view", "metrics", rmA+".."+rmD, "--project", w.p))
		out := view(t, ExitDone, "view", "metrics", rmA+".."+rmD, "--project", w.q)
		if !strings.Contains(out, rmD) || strings.Contains(out, rmA) {
			t.Errorf("the range of the other project:\n%s", out)
		}
	})
	t.Run("run rm", func(t *testing.T) {
		out := view(t, ExitDone, "run", "rm", "--project", w.p, "--no-containers", "--dry-run", "--discard-unpushed")
		w.sees(t, "the plan", out)
		wants(t, "the plan", out, "3 run(s) may go", runcopy.Root(w.work, rmA), runcopy.Root(w.work, rmC))
	})
	t.Run("run clean", func(t *testing.T) {
		out := view(t, ExitStopped, "run", "clean", "--project", w.p, "--config", w.config)
		w.sees(t, "the plan", out)
		wants(t, "the plan", out, "plan: 3 to stop, 1 to remove")

		release, err := lock.Take(filepath.Join(w.dirs[rmC], "lock"))
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		out = view(t, ExitDone, "run", "clean", "--project", w.p, "--config", w.config, "--apply")
		wants(t, "the clean", out, "skipped: "+w.p+": run "+rmC+" is live", "plan: 2 to stop, 0 to remove")
		if calls := engineCalls(t, log); !strings.Contains(calls, "ygg-p1") || !strings.Contains(calls, "ygg-p2") || strings.Contains(calls, "ygg-p3") || strings.Contains(calls, "ygg-p4") || strings.Contains(calls, podOf(rmC)) {
			t.Errorf("the clean reached a live run or another project's:\n%s", calls)
		}
	})
	t.Run("run clean, with a ygg that works in a copy", func(t *testing.T) {
		release, err := lock.Take(run.RunsLock(filepath.Dir(filepath.Dir(filepath.Dir(w.dirs[rmC])))))
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		wants(t, "the plan", view(t, ExitStopped, "run", "clean", "--project", w.p, "--config", w.config), "run "+rmC+" is live", "plan: 2 to stop")
	})
	t.Run("run clean --workspace", func(t *testing.T) {
		out := view(t, ExitStopped, "run", "clean", "--workspace", "unassigned")
		w.names(t, "the plan", out)
		wants(t, "the plan", out, "run "+rmA, "run "+rmB, "run "+rmC, "run "+rmD, "plan: 4 to stop, 1 to remove")

		// Each project is named, and never the copy that a run of it works in.
		release, err := lock.Take(filepath.Join(w.dirs[rmC], "lock"))
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		out = view(t, ExitStopped, "run", "clean", "--workspace", "unassigned")
		w.names(t, "the plan", out)
		wants(t, "the plan", out, "skipped: "+w.p+": run "+rmC+" is live", "plan: 3 to stop, 0 to remove")
	})
	t.Run("run clean --workspace, with a ygg that works in the project", func(t *testing.T) {
		release, err := lock.Take(run.RunsLock(w.p))
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		out := view(t, ExitStopped, "run", "clean", "--workspace", "unassigned")
		wants(t, "the plan", out, "skipped: "+w.p+": a run or bump is live", "run "+rmD, "plan: 1 to stop")
	})
	t.Run("run report --redact", func(t *testing.T) {
		now := time.Now()
		for id, age := range map[string]time.Duration{rmA: time.Hour, rmB: 2 * time.Hour, rmC: 3 * time.Hour, rmD: 0} {
			if err := os.Chtimes(filepath.Join(w.dirs[id], "run.json"), now, now.Add(-age)); err != nil {
				t.Fatal(err)
			}
		}
		wants(t, "the evidence of the newest run", view(t, ExitDone, "run", "report", "--redact", "--project", w.p), "# ygg evidence: run "+rmA)
	})
	t.Run("graph", func(t *testing.T) {
		address, stop := graphServing(t, "graph", "--config", graphConfig(t, false), "--project", w.p)
		defer stop()
		res, err := http.Get(address + "api/runs")
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		var l schema.RunList
		if err := json.Unmarshal(b, &l); err != nil {
			t.Fatal(err)
		}
		ids := map[string]bool{}
		for _, e := range l.Runs {
			ids[e.ID] = e.Error == ""
		}
		if len(ids) != 4 || !ids[rmA] || !ids[rmB] || !ids[rmC] {
			t.Errorf("the list has %v", ids)
		}
	})
}

// A project whose runs are all in copies has runs to show, with no graphs section too.
// serial: sets YGG_HOME.
func TestGraphOfAProjectWithCopiesAlone(t *testing.T) {
	w := newCopyWorld(t)
	_, stop := graphServing(t, "graph", "--config", noConfig(t), "--project", w.q)
	stop()
}

// serial: sets YGG_HOME.
func TestBoardOfSeveralRuns(t *testing.T) {
	work := workFolder(t)
	p := rmProject(t, "slotbook")
	put(t, filepath.Join(p, "umbrella.yaml"), backlogUmbrella+"root: true\n")
	save := func(dir, id string, status run.Status, task string) {
		t.Helper()
		st := &run.State{ID: id, Status: status, Mode: gungnir.ModeKeyPoints, Loops: map[string]*run.LoopRecord{}, Features: []schema.FeatureRecord{
			{Feature: schema.Feature{ID: task, Title: "title of " + task, Layer: "repos/app"}, Status: schema.TaskTodo}}}
		if err := os.MkdirAll(run.Dir(dir, id), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := st.Save(run.Dir(dir, id)); err != nil {
			t.Fatal(err)
		}
	}
	save(p, rmA, run.StatusDone, "g-T1")
	save(copied(t, work, p, rmB), rmB, run.StatusStopped, "g-T1") // the same task again, of another run
	save(copied(t, work, p, rmC), rmC, run.StatusDone, "g-T2")
	list := filepath.Join(t.TempDir(), "projects.yaml")
	other := rmProject(t, "gallery")
	put(t, filepath.Join(other, "umbrella.yaml"), backlogUmbrella+"root: true\n")
	put(t, list, "projects:\n  - "+p+"\n  - "+other+"\n")
	broken := filepath.Join(runcopy.Root(work, rmD), runcopy.File)
	rmWrite(t, broken, "{")
	for _, args := range [][]string{{"--project", p}, {"--all", "--projects", list}} {
		code, out, errOut := ygg(t, append([]string{"view", "board"}, args...)...)
		if code != ExitDone {
			t.Fatalf("exit %d:\n%s%s", code, out, errOut)
		}
		wants(t, "the board", out, "title of g-T1  "+rmB, "title of g-T2  "+rmC, "Ready (2)")
		if strings.Contains(out, rmA) {
			t.Errorf("the board shows a done run that is not the newest:\n%s", out)
		}
		if n := strings.Count(errOut, broken); n != 1 {
			t.Errorf("%q: %d warnings name %s, want one:\n%s", args, n, broken, errOut)
		}
	}
}

// serial: sets YGG_HOME.
func TestRunRmOfACopy(t *testing.T) {
	w := newCopyWorld(t)
	rm := func(code int, args ...string) string {
		t.Helper()
		got, out, errOut := ygg(t, append([]string{"run", "rm", "--no-containers"}, args...)...)
		if got != code {
			t.Fatalf("%q: exit %d, want %d:\n%s%s", args, got, code, out, errOut)
		}
		return out + errOut
	}
	root := runcopy.Root(w.work, rmA)
	before := rmTree(t, w.work, w.p, w.q)
	wants(t, "a copy that may hold the only work", rm(ExitRefused, rmA, "--apply"), "refused", root, "--discard-unpushed")
	wants(t, "a run of another project", rm(ExitRefused, rmD, "--project", w.p, "--apply", "--discard-unpushed"), "not in the index")
	release, err := lock.Take(filepath.Join(w.dirs[rmA], "lock"))
	if err != nil {
		t.Fatal(err)
	}
	wants(t, "a live run", rm(ExitRefused, rmA, "--project", w.p, "--apply", "--discard-unpushed"), "is running")
	release()
	rmWrite(t, filepath.Join(w.dirs[rmA], "lock"), "")
	wants(t, "the plan", rm(ExitStopped, rmA, "--project", w.p, "--discard-unpushed"), "removes "+root+" with everything in it")
	rmSame(t, "a plan or a refusal", before, rmTree(t, w.work, w.p, w.q))

	wants(t, "the removal", rm(ExitDone, rmA, "--project", w.p, "--apply", "--discard-unpushed"), "removed run "+rmA, root)
	if !gone(t, root) || w.held(t, w.dirs[rmA]) {
		t.Errorf("the copy went: %v; the index holds the run: %v", gone(t, root), w.held(t, w.dirs[rmA]))
	}
	for _, id := range []string{rmB, rmC, rmD} {
		if gone(t, w.dirs[id]) || !w.held(t, w.dirs[id]) {
			t.Errorf("run %s went too", id)
		}
	}
}

// serial: sets YGG_HOME.
func TestReportCommitOfARunInACopy(t *testing.T) {
	w := newCopyWorld(t)
	before := rmTree(t, w.work, w.p)
	code, out, errOut := ygg(t, "run", "report", rmA, "--commit")
	if code != ExitRefused {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	wants(t, "the refusal", errOut, "--commit", "ygg run report "+rmA, filepath.Join(w.dirs[rmA], "report.md"), filepath.Join(w.p, "docs", "runs", rmA+".md"))
	rmSame(t, "a refused report", before, rmTree(t, w.work, w.p))
	if code, out, errOut := ygg(t, "run", "report", rmA); code != ExitDone {
		t.Errorf("without --commit: exit %d:\n%s%s", code, out, errOut)
	}
}

// A copy that the index names and that is not in the work folder of config.yaml is not cleaned unseen. The config that the
// runs of a project name is the newest's, wherever that run worked.
// serial: sets YGG_HOME and PATH.
func TestRunCleanWorkspaceSaysWhatItLeaves(t *testing.T) {
	log := stubEngine(t)
	w := newCopyWorld(t)
	if err := w.ix.Append(runindex.Line{Event: runindex.EventEnd, Run: rmC, Dir: w.dirs[rmC], Project: w.p, Time: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	stubSays(t, log, "left", leftoverJSON(rmA, "repos/app", "ygg-p1"))
	rmWrite(t, filepath.Join(os.Getenv("YGG_HOME"), "config.yaml"), "folder: "+t.TempDir()+"\n")
	code, out, errOut := ygg(t, "run", "clean", "--workspace", "unassigned", "--apply")
	if code != ExitDone {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	for _, id := range []string{rmA, rmC, rmD} {
		if !strings.Contains(out, "skipped: ") || !strings.Contains(out, "run "+id+" is left alone") {
			t.Errorf("run %s is not said to be left:\n%s", id, out)
		}
	}
	if calls := engineCalls(t, log); calls != "" {
		t.Errorf("the clean reached a run that it could not place:\n%s", calls)
	}
}

func TestThePlanNamesTheCommitsThatWereSquashMerged(t *testing.T) {
	t.Parallel()
	var out strings.Builder
	c := &command{out: &out}
	c.printPlan(&runclean.Plan{Decisions: []runclean.Decision{{Run: "r1", Project: "/w/runs/r1/p", Level: runclean.Run, Copy: "/w/runs/r1",
		Notes: []string{"2 commit(s) of engine/a were squash-merged"}}}})
	if !strings.Contains(out.String(), " with everything in it\n  2 commit(s) of engine/a were squash-merged\n1 run(s) may go") {
		t.Errorf("the plan is:\n%s", out.String())
	}
}
