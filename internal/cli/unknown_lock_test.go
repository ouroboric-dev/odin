package cli

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/run"
)

// Whether a ygg works on a run is told by its lock (run.Locked), and sometimes it cannot be told. No command then says
// that the run ended, and none says that it runs.

const cannotTell = "cannot tell whether a ygg works on this run"

// hideLock makes the lock at path one that cannot be looked at: a link to itself.
func hideLock(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, path); err != nil {
		t.Fatal(err)
	}
}

// lacks fails when text holds one of parts.
func lacks(t *testing.T, what, text string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if strings.Contains(text, p) {
			t.Errorf("%s holds %q:\n%s", what, p, text)
		}
	}
}

// runningRun makes a run of the project whose run.json says that it runs, and returns its id and its folder.
func runningRun(t *testing.T, dir, config string) (id, runDir string) {
	t.Helper()
	id = stoppedRun(t, dir, config)
	runDir = run.Dir(dir, id)
	s, err := run.LoadState(runDir)
	if err != nil {
		t.Fatal(err)
	}
	s.Status = run.StatusRunning
	if err := s.Save(runDir); err != nil {
		t.Fatal(err)
	}
	return id, runDir
}

// serial: uses a helper that changes the process environment or a package variable.
func TestEachCommandSaysItCannotTell(t *testing.T) {
	log := stubEngine(t)
	dir, plain := project(t, "script.yaml", "")
	config := withSandbox(t, plain)
	id, runDir := runningRun(t, dir, plain)
	stubSays(t, log, "left", leftoverJSON(id, "repos/app", "ygg-p1"))
	stubSays(t, log, "pods", podJSON(podOf(id)))
	hideLock(t, filepath.Join(runDir, "lock"))
	before := runFiles(t, runDir)

	code, out, errOut := ygg(t, "doctor", "--project", dir, "--config", config)
	wants(t, "doctor", out, "WARN  run "+id+": "+cannotTell,
		"WARN  sandboxes: cannot tell whether a ygg works on run "+id+", so its sandbox of repos/app is left alone",
		"WARN  pods: cannot tell whether a ygg works on run "+id+", so its empty pod "+podOf(id)+" is left alone")
	lacks(t, "doctor", out, "interrupted", "OK    run "+id, "ygg run clean", "ygg run resume")
	if code != ExitDone {
		t.Errorf("doctor: exit %d: a run that cannot be told is a warning:\n%s%s", code, out, errOut)
	}

	code, out, _ = ygg(t, "view", "status", id, "--project", dir)
	wants(t, "status", out, "status:   running ("+cannotTell+")\n")
	lacks(t, "status", out, "interrupted", "ygg run resume")
	if code != ExitDone {
		t.Errorf("status: exit %d", code)
	}

	code, out, errOut = ygg(t, "run", "retry", id, "gallery-T002", "--project", dir)
	if code != ExitRefused {
		t.Errorf("retry: exit %d, want %d:\n%s", code, ExitRefused, out)
	}
	wants(t, "retry", errOut, cannotTell, "ygg run resume "+id, "continues the run when the lock is free", "can start paid sessions")
	lacks(t, "retry", errOut, "is running", "Wait for it")

	code, out, errOut = ygg(t, "run", "clean", "--project", dir, "--config", config, "--apply")
	if code != ExitRefused {
		t.Errorf("clean: exit %d, want %d:\n%s", code, ExitRefused, out)
	}
	wants(t, "clean", errOut, "cannot tell whether a run is live", "run "+id, dir)
	lacks(t, "clean", errOut, "/proc/locks")

	if calls := engineCalls(t, log); calls != "" {
		t.Errorf("a container of a run that may be live was stopped:\n%s", calls)
	}
	if runFiles(t, runDir) != before {
		t.Error("a command changed the run")
	}
}

// A run from before graphs that cannot be told: doctor does not say that an older ygg runs it, nor to remove its folder.
func TestDoctorCannotTellOfARunBeforeGraphs(t *testing.T) {
	t.Parallel()
	dir, config := project(t, "script.yaml", "")
	runDir := run.Dir(dir, rmA)
	rmWrite(t, filepath.Join(runDir, "run.json"), `{"schema":"ygg.run/v2","id":"`+rmA+`","status":"running"}`)
	hideLock(t, filepath.Join(runDir, "lock"))
	_, out, _ := ygg(t, "doctor", "--project", dir, "--config", config)
	wants(t, "doctor", out, "WARN  run "+rmA+": "+cannotTell, "ygg.run/v2")
	lacks(t, "doctor", out, "still running", "remove its folder")
}

// ygg run rm of a run that ended stops what that run left, and nothing of another run that may be live.
//
// serial: sets YGG_HOME and PATH.
func TestRmLeavesAnotherRunThatMayBeLive(t *testing.T) {
	log, project, config, ended, live := cleanWorld(t)
	stubSays(t, log, "pods", podJSON(podOf(rmA), podOf(rmB)))
	hideLock(t, filepath.Join(live, "lock"))
	code, out, errOut := ygg(t, "run", "rm", rmA, "--project", project, "--config", config, "--apply")
	if code != ExitDone || !gone(t, ended) || gone(t, live) {
		t.Fatalf("rm: exit %d:\n%s%s", code, out, errOut)
	}
	wants(t, "rm", out, "run "+rmA+" left the sandbox of repos/app (running); stopped it", "cannot tell whether a ygg works on run "+rmB)
	calls := engineCalls(t, log)
	if strings.Count(calls, "podman rm ") != 1 {
		t.Errorf("engine calls, want the ended run's container alone:\n%s", calls)
	}
	lacks(t, "the engine calls", calls, "c2c2", podOf(rmB))
}

// serial: sets YGG_HOME.
func TestRenameSaysItCannotTell(t *testing.T) {
	w := newRmWorld(t)
	p := rmProject(t, "slotbook")
	dir := w.add(t, p, rmRun{id: rmA, status: "running"})
	hideLock(t, filepath.Join(dir, "lock"))
	before := rmTree(t, p, w.cfg)
	code, out, errOut := ygg(t, "runs", "rename", rmA, "x")
	if code != ExitRefused {
		t.Errorf("exit %d, want %d:\n%s", code, ExitRefused, out)
	}
	wants(t, "rename", errOut, cannotTell, rmA, "not renamed", "try again later")
	lacks(t, "rename", errOut, "is running", "wait for", "ygg run")
	rmSame(t, "a refused rename", before, rmTree(t, p, w.cfg))
}

// The same for a bump, whose lock is the project's runs lock.
//
// serial: uses a helper that changes the process environment or a package variable.
func TestABumpThatCannotBeToldIsNamedAndLeftAlone(t *testing.T) {
	log := stubEngine(t)
	dir, plain := project(t, "script.yaml", "")
	config := withSandbox(t, plain)
	id := stoppedRun(t, dir, plain)
	plantBump(t, dir, bumpID, "")
	stubSays(t, log, "left", leftoverJSON(bumpID, "repos/app", "ygg-bump"))
	hideLock(t, run.RunsLock(dir))

	const says = "cannot tell whether a ygg works on this bump of golang.org/x/text in repos/app"
	_, out, _ := ygg(t, "doctor", "--project", dir, "--config", config)
	wants(t, "doctor", out, "WARN  bump "+bumpID+": "+says, "WARN  sandboxes: cannot tell whether a ygg works on bump "+bumpID+", so its sandbox of repos/app is left alone")
	lacks(t, "doctor", out, "stopped in", "Run: git", "remove "+filepath.Join(dir, ".factory", "deps"), "ygg run clean")

	_, out, _ = ygg(t, "view", "status", id, "--project", dir)
	wants(t, "status", out, "bump:     "+bumpID+": "+says)
	lacks(t, "status", out, "stopped in", "is left (")

	code, _, errOut := ygg(t, "run", "clean", "--project", dir, "--config", config, "--apply")
	if code != ExitRefused {
		t.Errorf("clean: exit %d, want %d", code, ExitRefused)
	}
	wants(t, "clean", errOut, "cannot tell whether a run is live", "the runs lock of "+dir)
	lacks(t, "clean", errOut, "/proc/locks")
	if calls := engineCalls(t, log); calls != "" {
		t.Errorf("a container of a bump that may be live was stopped:\n%s", calls)
	}
}

// ygg run clean names the kernel's list of locks only when that is what it could not read.
//
// serial: changes package variables.
func TestCleanNamesTheListOfLocksOnlyWhenItCannotReadIt(t *testing.T) {
	_, project, config, _, _ := cleanWorld(t)
	oldLocked, oldList := runLocked, locksList
	defer func() { runLocked, locksList = oldLocked, oldList }()
	runLocked = func(string) (bool, bool) { return false, false }
	for list, named := range map[string]bool{writeFile(t, "locks", ""): false, filepath.Join(t.TempDir(), "none"): true} {
		locksList = list
		code, _, errOut := ygg(t, "run", "clean", "--project", project, "--config", config, "--apply")
		if code != ExitRefused || !strings.Contains(errOut, "run "+rmA) || strings.Contains(errOut, list+" cannot be read") != named {
			t.Errorf("a list that can be read: %t: exit %d: %s", !named, code, errOut)
		}
	}
}

// ygg run retry of a run that is done goes on when it cannot tell: opening the run takes the lock itself.
//
// serial: changes a package variable.
func TestRetryOfADoneRunTakesTheRealLock(t *testing.T) {
	dir, id, runDir, _, _ := givenUpGallery(t)
	old := runLocked
	runLocked = func(string) (bool, bool) { return false, false }
	defer func() { runLocked = old }()
	leaves := func() string {
		s, err := run.LoadState(runDir)
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		for _, p := range slices.Sorted(maps.Keys(s.Leaves)) {
			for _, args := range [][]string{{"rev-parse", "HEAD"}, {"branch", "-v"}, {"status", "--porcelain"}} {
				o, err := git.Run(context.Background(), filepath.Join(dir, p), args...)
				if err != nil {
					t.Fatal(err)
				}
				fmt.Fprintln(&b, o)
			}
		}
		if b.Len() == 0 {
			t.Fatal("the run has no leaf")
		}
		return b.String()
	}
	files, trees := runFiles(t, runDir), leaves()
	for path, says := range map[string]string{filepath.Join(runDir, "lock"): "another ygg process is using this run",
		run.RunsLock(dir): "another ygg process is advancing a run of this project"} {
		release, err := lock.Take(path)
		if err != nil {
			t.Fatal(err)
		}
		code, out, errOut := ygg(t, "run", "retry", id, "gallery-T002", "--project", dir)
		release()
		if code != ExitRefused || !strings.Contains(errOut, says) {
			t.Errorf("%s held: exit %d, want %d and %q:\n%s%s", filepath.Base(path), code, ExitRefused, says, out, errOut)
		}
		lacks(t, "the refusal", errOut, "ygg run resume")
		if runFiles(t, runDir) != files || leaves() != trees {
			t.Errorf("%s held: the refused retry changed the run or a leaf", filepath.Base(path))
		}
	}
	code, out, errOut := ygg(t, "run", "retry", id, "gallery-T002", "--project", dir)
	if code != ExitDone || !strings.Contains(out, "Task gallery-T002 is to do again") {
		t.Errorf("both locks free: exit %d, want %d:\n%s%s", code, ExitDone, out, errOut)
	}
}

// A watch goes on while it cannot tell: the run may be live.
func TestAWatchGoesOnWhenItCannotTell(t *testing.T) {
	t.Parallel()
	dir, config := project(t, "script.yaml", "")
	id, runDir := runningRun(t, dir, config)
	hideLock(t, filepath.Join(runDir, "lock"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := &cancelAfter{n: 3, cancel: cancel}
	ended := make(chan int, 1)
	go func() {
		ended <- Main(ctx, []string{"view", "status", id, "--project", dir, "--watch", "--interval", "50ms"}, out, &bytes.Buffer{})
	}()
	select {
	case code := <-ended:
		if code != ExitDone || out.seen < 3 {
			t.Errorf("the watch ended with exit %d after %d prints, want 3", code, out.seen)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the watch did not end")
	}
}

// cancelAfter calls cancel once it was given n statuses.
type cancelAfter struct {
	n, seen int
	cancel  func()
}

func (w *cancelAfter) Write(b []byte) (int, error) {
	if w.seen += strings.Count(string(b), "status: "); w.seen >= w.n {
		w.cancel()
	}
	return len(b), nil
}

// Each command calls a run live that a ygg holds. The lock is a real one, in the folder of the tests: with TMPDIR on a
// btrfs file system this shows that the device numbers there do no harm.
//
// serial: sets YGG_HOME and PATH.
func TestEachCommandCallsALiveRunRunning(t *testing.T) {
	stubEngine(t)
	newRmWorld(t)
	dir, plain := project(t, "script.yaml", "")
	config := withSandbox(t, plain)
	id, runDir := runningRun(t, dir, plain)
	release, err := run.Lock(runDir)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	for _, c := range []struct {
		args []string
		says string
	}{
		{[]string{"doctor", "--project", dir, "--config", config}, "OK    run " + id + ": running\n"},
		{[]string{"view", "status", id, "--project", dir}, "status:   running\n"},
		{[]string{"run", "retry", id, "gallery-T002", "--project", dir}, "run " + id + " is running"},
		{[]string{"runs", "rename", id, "x"}, "holds its lock: it is running"},
		{[]string{"run", "clean", "--project", dir, "--config", config}, "run " + id + " is live"},
	} {
		_, out, errOut := ygg(t, c.args...)
		wants(t, strings.Join(c.args[:2], " "), out+errOut, c.says)
		lacks(t, strings.Join(c.args[:2], " "), out+errOut, "cannot tell", "interrupted")
	}
}

// ygg run retry sends a kept tracker update only when the run's lock is free: until then it writes nothing.
func TestRetryKeepsTheKeptUpdateUntilTheLockIsFree(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		held, done bool
		says       string
	}{
		"held":              {held: true, says: "is running"},
		"cannot tell":       {says: cannotTell},
		"cannot tell, done": {done: true, says: "gallery-T001"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir, config := itemProject(t, map[string]string{"describe": describeWith(canAll), "get": getAns(), "update": updateDown})
			itemEdit(t, dir, "tracker:\n", "tracker:\n  moves: true\n")
			adir := adirOf(t, config)
			if code, out, errOut := runItem(t, "start", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t), "--mode", "step-by-step", "--item", "B-7"); code != ExitStopped {
				t.Fatalf("exit %d:\n%s%s", code, out, errOut)
			}
			id := runID(t, dir)
			runDir := run.Dir(dir, id)
			if c.done {
				s, err := run.LoadState(runDir)
				if err != nil {
					t.Fatal(err)
				}
				s.Status = run.StatusDone
				if err := s.Save(runDir); err != nil {
					t.Fatal(err)
				}
			}
			if c.held {
				release, err := run.Lock(runDir)
				if err != nil {
					t.Fatal(err)
				}
				defer release()
			} else {
				hideLock(t, filepath.Join(runDir, "lock"))
			}
			setUpdate(t, adir, updateAns) // the tracker would take it now
			files, sent := runFiles(t, runDir), len(requests(t, adir))
			_, kept, ok := readPendingFile(t, dir, id)
			if !ok {
				t.Fatal("no update is kept")
			}
			code, out, errOut := runItem(t, "retry", id, "gallery-T001", "--project", dir)
			if code != ExitRefused || !strings.Contains(errOut, c.says) {
				t.Errorf("exit %d, want %d and %q:\n%s%s", code, ExitRefused, c.says, out, errOut)
			}
			if _, now, _ := readPendingFile(t, dir, id); now != kept {
				t.Errorf("the kept update changed: %q", now)
			}
			if runFiles(t, runDir) != files {
				t.Error("run.json or the ledger changed")
			}
			if n := len(requests(t, adir)); n != sent {
				t.Errorf("the tracker was asked %d time(s)", n-sent)
			}
		})
	}
}

// The command that a refused retry names works as printed: with the project the person named, quoted for a shell.
func TestRetryNamesTheProjectOfTheResume(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "slot book")
	runDir := run.Dir(dir, rmA)
	rmWrite(t, filepath.Join(runDir, "run.json"), `{"schema":"ygg.run/v3","id":"`+rmA+`","status":"stopped"}`)
	hideLock(t, filepath.Join(runDir, "lock"))
	_, _, errOut := ygg(t, "run", "retry", rmA, "gallery-T002", "--project", dir)
	wants(t, "retry", errOut, "ygg run resume "+rmA+" --project '"+dir+"'")
}
