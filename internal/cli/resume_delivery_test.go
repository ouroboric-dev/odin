package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/delivery"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/runindex"
	"github.com/ouroboric-dev/odin/internal/task/tasktest"
)

// undeliveredRun is the project at dir and a run of it that is done in a copy, with nothing delivered, as a ygg leaves it that
// is killed after the run is done and before its delivery and its end line. args start the run, in place: its folder then takes
// the place of the copy, which was made from the project as it was before.
func undeliveredRun(t *testing.T, work, dir string, want int, args ...string) (copied, id string) {
	t.Helper()
	before := dir + "-before"
	if out, err := exec.Command("cp", "-a", dir, before).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if code, out, errOut := ygg(t, append([]string{"run", "--disposable-clone", "--project", dir}, args...)...); code != want {
		t.Fatalf("the run: exit %d, want %d:\n%s%s", code, want, out, errOut)
	}
	id = runID(t, dir)
	idx, err := index()
	if err != nil {
		t.Fatal(err)
	}
	line, ok := idx.Last(run.Dir(dir, id))
	if !ok {
		t.Fatal("the run has no line in the index")
	}
	if err := idx.RemoveDirs([]string{line.Dir}); err != nil {
		t.Fatal(err)
	}
	ran := dir + "-ran"
	for _, move := range [][2]string{{dir, ran}, {before, dir}} {
		if err := os.Rename(move[0], move[1]); err != nil {
			t.Fatal(err)
		}
	}
	c, _, err := runcopy.Make(t.Context(), runcopy.Spec{Work: work, Run: id, Project: dir})
	if err != nil {
		t.Fatal(err)
	}
	copied = filepath.Join(runcopy.Root(work, id), c.Name)
	if err := os.RemoveAll(copied); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(ran, copied); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(run.Dir(copied, id), "run.json")
	put(t, state, strings.ReplaceAll(read(t, state), dir, copied))
	line.Event, line.Dir, line.Project = runindex.EventStart, run.Dir(copied, id), dir
	if err := idx.Append(line); err != nil {
		t.Fatal(err)
	}
	return copied, id
}

// doneToy is an undeliveredRun of the toy graph, and doneGallery one that gave up two tasks. It returns the files that the
// run read outside its project.
func doneToy(t *testing.T, work string) (dir, copied, id string) {
	t.Helper()
	dir, config := project(t, "script.yaml", "mode: unattended\ngates:\n  design: auto\n")
	copied, id = undeliveredRun(t, work, dir, ExitDone, "--config", config, "--graph", toyRealm(t), "--mode", "unattended")
	return dir, copied, id
}

func doneGallery(t *testing.T, work string) (dir, copied, id string, outside []string) {
	t.Helper()
	dir, config, store, brief := givenUpProject(t)
	copied, id = undeliveredRun(t, work, dir, ExitBlocked, "--config", config, "--graph", "midgard-toy", "--brief", brief)
	return dir, copied, id, []string{config, store, brief}
}

// branches is the branches of the umbrella at dir and their commits.
func branches(t *testing.T, dir string) string {
	t.Helper()
	return gitIn(t, dir, "for-each-ref", "--format=%(refname:short) %(objectname:short=7)", "refs/heads")
}

// lineEvents is the events of the index's lines of the run whose records are in records.
func lineEvents(t *testing.T, records string) string {
	t.Helper()
	var out []string
	for line := range strings.Lines(read(t, filepath.Join(os.Getenv("YGG_HOME"), "index.jsonl"))) {
		if !strings.Contains(line, `"`+records+`"`) {
			continue
		}
		for _, event := range []string{runindex.EventStart, runindex.EventEnd} {
			if strings.Contains(line, `"event":"`+event+`"`) {
				out = append(out, event)
			}
		}
	}
	return strings.Join(out, " ")
}

// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestResumeDeliversADoneRun(t *testing.T) {
	work := workFolder(t)
	dir, copied, id := doneToy(t, work)
	records := run.Dir(copied, id)
	t.Chdir(t.TempDir())
	before := branches(t, dir)

	unlock, err := run.Lock(records)
	if err != nil {
		t.Fatal(err)
	}
	code, out, errOut := ygg(t, "run", "resume", id)
	if code != ExitRefused || !strings.Contains(errOut, run.ErrInUse.Error()) {
		t.Errorf("while another ygg holds the lock: exit %d:\n%s%s", code, out, errOut)
	}
	if _, err := os.Lstat(filepath.Join(records, schema.DeliveryFile)); err == nil || branches(t, dir) != before {
		t.Error("the refused resume delivered something")
	}
	if got := lineEvents(t, records); got != "start" {
		t.Errorf("the refused resume left the lines %q in the index", got)
	}
	unlock()

	// What a newer ygg wrote is not judged by this one.
	state := filepath.Join(records, "run.json")
	known := read(t, state)
	put(t, state, strings.Replace(known, "{", `{"newer_note": "x",`, 1))
	code, out, errOut = ygg(t, "run", "resume", id)
	if code != ExitRefused || !strings.Contains(errOut, "written by a newer ygg") || branches(t, dir) != before {
		t.Errorf("a run of a newer ygg: exit %d:\n%s%s", code, out, errOut)
	}
	put(t, state, known)

	code, out, errOut = ygg(t, "run", "resume", id)
	tip := gitIn(t, dir, "rev-parse", "--short=7", "ygg/"+id)
	want := "Run " + id + " is done. Its work is on the branch ygg/" + id + " in your repositories:\n"
	if code != ExitDone || errOut != "" || !strings.HasPrefix(out, want) ||
		!strings.Contains(out, "\n  the project    at "+tip+" (documents and pins)\n") ||
		!strings.HasSuffix(out, "\nNo other branch and no file of yours changed.\n") {
		t.Errorf("exit %d, want 0 and %q …:\n%s%s", code, want, out, errOut)
	}
	if got := lineEvents(t, records); got != "start end" {
		t.Errorf("the lines in the index are %q, want a start and an end", got)
	}

	code, out, errOut = ygg(t, "run", "resume", id)
	if code != ExitRefused || !strings.Contains(errOut, "run "+id+" is done; there is nothing to resume") {
		t.Errorf("a run that is delivered: exit %d:\n%s%s", code, out, errOut)
	}
	// A delivery that is owed again adds no second end.
	if err := os.Remove(filepath.Join(records, schema.DeliveryFile)); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := ygg(t, "run", "resume", id); code != ExitDone {
		t.Errorf("once more: exit %d:\n%s%s", code, out, errOut)
	}
	if got := lineEvents(t, records); got != "start end" {
		t.Errorf("the lines in the index are %q, want no second end", got)
	}
	// All of a run that ygg made and delivered is somewhere else, so its copy may go.
	if code, out, errOut := ygg(t, "run", "rm", id, "--no-containers"); code != ExitStopped || !strings.Contains(out, "removes "+runcopy.Root(work, id)) {
		t.Errorf("run rm: exit %d:\n%s%s", code, out, errOut)
	}
}

// serial: sets HOME, YGG_HOME and PATH, and t.Chdir changes the process's folder.
func TestResumeNeedsOnlyTheCopy(t *testing.T) {
	work := workFolder(t)
	dir, _, id, outside := doneGallery(t, work)
	t.Chdir(t.TempDir())
	engine := engineStub(t, tasktest.Results(nil), "[]")
	asked := filepath.Join(t.TempDir(), "asked")
	secret := filepath.Join(t.TempDir(), "secret")
	put(t, secret, "#!/bin/sh\necho ran >> "+asked+"\necho made-up\n")
	if err := os.Chmod(secret, 0o700); err != nil {
		t.Fatal(err)
	}
	quiet := func(what string) {
		t.Helper()
		for _, log := range []string{engine, asked} {
			if data, err := os.ReadFile(log); err == nil {
				t.Errorf("%s: a program was started: %s", what, data)
			}
		}
	}

	// The config, the graphs, the realms and their skills changed since. A person's branch keeps the delivery from its end.
	config, store := outside[0], outside[1]
	put(t, config, "endpoints:\n  claude:\n    credential:\n      command: ["+secret+"]\nsandbox:\n  engine: unix:///run/ygg-test.sock\n"+read(t, config))
	if err := filepath.WalkDir(store, func(path string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		return os.WriteFile(path, []byte("changed: ["), 0o600)
	}); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "branch", "ygg/"+id)
	code, out, errOut := ygg(t, "run", "resume", id)
	if code != ExitFailed || !strings.Contains(out, "NOT DELIVERED") {
		t.Errorf("with all of it changed: exit %d, want %d:\n%s%s", code, ExitFailed, out, errOut)
	}
	quiet("changed")

	for _, path := range outside {
		if err := os.RemoveAll(path); err != nil {
			t.Fatal(err)
		}
	}
	gitIn(t, dir, "branch", "-D", "ygg/"+id)
	code, out, errOut = ygg(t, "run", "resume", id)
	if code != ExitBlocked || errOut != "" || !strings.Contains(out, "Its work is on the branch ygg/"+id) {
		t.Errorf("with all of it gone: exit %d, want %d:\n%s%s", code, ExitBlocked, out, errOut)
	}
	quiet("gone")
}

// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestExitCodesOfADelivery(t *testing.T) {
	for _, c := range []struct {
		name    string
		gallery bool // gives up two tasks
		blocked bool // a person has a branch of the run's name
		code    int
	}{
		{"everything arrived", false, false, ExitDone},
		{"a repository is pending", false, true, ExitFailed},
		{"tasks given up", true, false, ExitBlocked},
		{"tasks given up and a repository is pending", true, true, ExitFailed},
	} {
		t.Run(c.name, func(t *testing.T) {
			work := workFolder(t)
			var dir, copied, id string
			if c.gallery {
				dir, copied, id, _ = doneGallery(t, work)
			} else {
				dir, copied, id = doneToy(t, work)
			}
			t.Chdir(t.TempDir())
			if c.blocked {
				gitIn(t, dir, "branch", "ygg/"+id)
			}
			code, out, errOut := ygg(t, "run", "resume", id)
			if code != c.code {
				t.Errorf("exit %d, want %d:\n%s%s", code, c.code, out, errOut)
			}
			first := "Run " + id + " is done, with 2 task(s) given up. They are listed first, because they need you:\ngallery-T002: "
			if strings.HasPrefix(out, first) != c.gallery {
				t.Errorf("the list of the tasks given up is first is not %v:\n%s", c.gallery, out)
			}
			last := "\nNothing is lost: the work is in the run's copy, " + copied + ".\nOnce that is put right, run:\nygg run resume " + id + "\n"
			if strings.HasSuffix(out, last) != c.blocked {
				t.Errorf("the end with the command is not %v:\n%s", c.blocked, out)
			}
			if c.blocked {
				gitIn(t, dir, "branch", "-D", "ygg/"+id)
				want := ExitDone
				if c.gallery {
					want = ExitBlocked
				}
				if code, out, errOut := ygg(t, "run", "resume", id); code != want {
					t.Errorf("once it is put right: exit %d, want %d:\n%s%s", code, want, out, errOut)
				}
			}
		})
	}
	t.Run("a done run in place", func(t *testing.T) {
		workFolder(t)
		dir, config := project(t, "script.yaml", "mode: unattended\ngates:\n  design: auto\n")
		if code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t), "--mode", "unattended"); code != ExitDone {
			t.Fatalf("exit %d:\n%s%s", code, out, errOut)
		}
		id := runID(t, dir)
		code, out, errOut := ygg(t, "run", "resume", id, "--project", dir)
		if code != ExitRefused || !strings.Contains(errOut, "run "+id+" is done; there is nothing to resume") {
			t.Errorf("exit %d:\n%s%s", code, out, errOut)
		}
	})
}

// What a person reads of a delivery: what needs them first, and no more of the rest than they can read.
func TestTheReportOfADelivery(t *testing.T) {
	t.Parallel()
	const id = "20261225-120000-aaaaaa"
	commit := strings.Repeat("0123456789", 4)
	place := runcopy.Place{Dir: "/w/runs/" + id + "/studio", Project: "/srv/studio", Copy: &runcopy.Copy{}}
	there, gone := t.TempDir(), t.TempDir() // the git folders of a repository with the run's branch, and of one without it
	if err := os.MkdirAll(filepath.Join(there, "refs", "heads", "ygg"), 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(there, "refs", "heads", "ygg", id), commit+"\n")
	entry := func(path, state, reason string) schema.DeliveredRepo {
		return schema.DeliveredRepo{Path: path, State: state, Reason: reason, Landed: commit, GitDir: there}
	}
	before := func(path, reason string) schema.DeliveredRepo {
		r := entry(path, "delivered", reason)
		r.GitDir = gone
		return r
	}
	var many []schema.DeliveredRepo
	for i := range 12 {
		many = append(many, entry(fmt.Sprintf("engine/l%02d", i), "delivered", ""))
	}
	const end = "Once that is put right, run:\nygg run resume " + id + "\n" // the copy cannot be read, so nothing is said of it
	for _, c := range []struct {
		name string
		d    *schema.Delivery
		err  error
		code int
		out  string
	}{
		{"in place", nil, nil, ExitDone, "Run " + id + " is done.\n"},
		{"nothing changed", &schema.Delivery{}, nil, ExitDone, "Run " + id + " is done. It changed nothing in your repositories.\n"},
		{"in order", &schema.Delivery{Repositories: []schema.DeliveredRepo{
			entry("engine/odin", "delivered", ""),
			entry("tools/kept", "kept", "it is not checked out"),
			entry("tools/look", "delivered", "The branch moved"),
			entry("tools/no", "pending", "its repository\n\x1b[31m/srv/x is not there any more"),
			entry("tools/stopped", "pending", ""),
			entry(".", "delivered", ""),
		}}, nil, ExitFailed, "Run " + id + " is done, but 2 of 5 repositories did not get its work:\n" +
			"  tools/no         NOT DELIVERED: its repository [31m/srv/x is not there any more.\n" +
			"  tools/stopped    NOT DELIVERED: the delivery was stopped.\n" +
			"  tools/look       at 0123456. Look first: The branch moved.\n" +
			"  tools/kept       stays in the run's copy, /w/runs/" + id + "/studio/tools/kept: it is not checked out in the project. This pushes it from there: ygg run push " + id + "\n" +
			"  engine/odin      at 0123456\n" +
			"  the project      at 0123456 (documents and pins)\n" + end},
		{"many", &schema.Delivery{Repositories: many}, nil, ExitDone, "Run " + id + " is done. Its work is on the branch ygg/" + id + " in your repositories:\n" +
			strings.Join(func() (l []string) {
				for i := range 10 {
					l = append(l, fmt.Sprintf("  engine/l%02d    at 0123456\n", i))
				}
				return l
			}(), "") + "  and 2 more\nNo other branch and no file of yours changed.\n"},
		{"delivered before", &schema.Delivery{Repositories: []schema.DeliveredRepo{
			before("engine/a", ""), before("engine/b", "The branch moved"), entry("engine/c", "delivered", ""), entry(".", "pending", "no"),
		}}, nil, ExitFailed, "Run " + id + " is done, but 1 of 4 repositories did not get its work:\n" +
			"  the project    NOT DELIVERED: no.\n" +
			"  engine/b       delivered before at 0123456, not touched now. Look first: The branch moved.\n" +
			"  engine/a       delivered before at 0123456, not touched now\n" +
			"  engine/c       at 0123456\n" + end},
		{"all delivered before", &schema.Delivery{Repositories: []schema.DeliveredRepo{before("engine/a", "")}}, nil, ExitDone,
			"Run " + id + " is done. No branch and no file of yours changed:\n  engine/a    delivered before at 0123456, not touched now\n"},
		{"only kept", &schema.Delivery{Repositories: []schema.DeliveredRepo{entry("tools/kept", "kept", "")}}, nil, ExitDone,
			"Run " + id + " is done. No branch and no file of yours changed:\n  tools/kept    stays in the run's copy, /w/runs/" + id +
				"/studio/tools/kept: it is not checked out in the project. This pushes it from there: ygg run push " + id + "\n"},
		{"an error", nil, errors.New("no\nmain"), ExitFailed, "Run " + id + " is done, but the delivery of its work did not end: no main.\n" + end},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var out strings.Builder
			cmd := &command{ctx: context.Background(), out: &out, err: io.Discard}
			code := cmd.reportDone(&run.State{ID: id, Status: run.StatusDone}, place, c.d, c.err)
			if code != c.code || out.String() != c.out {
				t.Errorf("exit %d, want %d:\n%s\nwant\n%s", code, c.code, out.String(), c.out)
			}
		})
	}
}

// Between the first look and the lock another ygg can deliver the run, or take a task of it up again.
//
// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestAResumeLooksAgainUnderTheLock(t *testing.T) {
	for name, meanwhile := range map[string]func(t *testing.T, place runcopy.Place, records string, s *run.State){
		"it was delivered": func(t *testing.T, place runcopy.Place, records string, s *run.State) {
			if _, err := delivery.Deliver(t.Context(), place, s, records); err != nil {
				t.Fatal(err)
			}
		},
		"a task was taken up again": func(t *testing.T, _ runcopy.Place, records string, s *run.State) {
			s.Status = run.StatusStopped
			if err := s.Save(records); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			work := workFolder(t)
			dir, copied, id := doneToy(t, work)
			records := run.Dir(copied, id)
			t.Chdir(t.TempDir())
			place, err := placeOf(records)
			if err != nil {
				t.Fatal(err)
			}
			var out, errOut strings.Builder
			after := ""
			c := &command{ctx: t.Context(), out: &out, err: &errOut}
			c.beforeLock = func() {
				s, err := run.LoadState(records)
				if err != nil {
					t.Fatal(err)
				}
				meanwhile(t, place, records, s)
				after = branches(t, dir)
			}
			code, ok := c.resumeDelivery(place, id)
			if !ok || code != ExitRefused || out.String() != "" || !strings.Contains(errOut.String(), "another ygg worked on run "+id+" meanwhile: ygg view status "+id) {
				t.Errorf("exit %d, %v:\n%s%s", code, ok, out.String(), errOut.String())
			}
			if got := branches(t, dir); got != after {
				t.Errorf("the refused resume moved a branch:\n%s\nwas\n%s", got, after)
			}
		})
	}
}

// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestAResumeHoldsTheLockUntilTheWorkIsDelivered(t *testing.T) {
	work := workFolder(t)
	_, copied, id := doneToy(t, work)
	records := run.Dir(copied, id)
	t.Chdir(t.TempDir())
	place, err := placeOf(records)
	if err != nil {
		t.Fatal(err)
	}
	c := &command{ctx: t.Context(), out: io.Discard, err: io.Discard}
	asked := false
	c.beforeDelivery = func() {
		asked = true
		if unlock, err := run.Lock(records); !errors.Is(err, run.ErrInUse) {
			t.Errorf("the lock is free while the work is delivered: %v", err)
			if err == nil {
				unlock()
			}
		}
	}
	if code, ok := c.resumeDelivery(place, id); !ok || code != ExitDone || !asked {
		t.Errorf("exit %d, %v, %v", code, ok, asked)
	}
	if unlock, err := run.Lock(records); err != nil {
		t.Errorf("the lock is held after it: %v", err)
	} else {
		unlock()
	}
}

// A resume of a done run asks for no credential, so an update of the tracker that is kept needs another command.
//
// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestAResumeNamesTheCommandThatSendsAKeptUpdate(t *testing.T) {
	work := workFolder(t)
	_, copied, id := doneToy(t, work)
	kept := filepath.Join(run.Dir(copied, id), pendingFile)
	put(t, kept, "{}")
	t.Chdir(t.TempDir())
	code, _, errOut := ygg(t, "run", "resume", id)
	if want := "ygg: an update of the tracker is kept, and this command sends it: ygg run report " + id + "\n"; code != ExitDone || errOut != want {
		t.Errorf("exit %d:\n%s\nwant\n%s", code, errOut, want)
	}
	if code, _, errOut := ygg(t, "run", "resume", id); code != ExitRefused || !strings.Contains(errOut, "ygg run report "+id+"\n") || !strings.Contains(errOut, "there is nothing to resume") {
		t.Errorf("of a run that is delivered: exit %d:\n%s", code, errOut)
	}
	if _, err := os.Lstat(kept); err != nil {
		t.Errorf("the resume sent it: %v", err)
	}
}

// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestADeliveryThatAPersonStops(t *testing.T) {
	work := workFolder(t)
	_, copied, id := doneToy(t, work)
	t.Chdir(t.TempDir())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var out, said bytes.Buffer
	c := &command{ctx: ctx, out: &out, err: &said, beforeDelivery: cancel}
	code := c.runGroup([]string{"resume", id})
	want := "Run " + id + " is done, but the delivery of its work was stopped by you.\nNothing is lost: the work is in the run's copy, " + copied +
		".\nTo go on with it, run:\nygg run resume " + id + "\n"
	if code != ExitFailed || out.String() != want {
		t.Errorf("exit %d:\n%s%s\nwant\n%s", code, out.String(), said.String(), want)
	}
}

// What is damaged in the copy may be the only one of its kind.
//
// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestNothingIsLostIsSaidOfAWholeCopyAlone(t *testing.T) {
	const safe = "Nothing is lost"
	for name, spoil := range map[string]func(t *testing.T, dir, copied, id string) (said bool){
		"a branch of a person": func(t *testing.T, dir, _, id string) bool { gitIn(t, dir, "branch", "ygg/"+id); return true },
		"a commit of the leaf": func(t *testing.T, _, copied, _ string) bool {
			gitDir := gitIn(t, filepath.Join(copied, "repos/app"), "rev-parse", "--absolute-git-dir")
			tree := gitIn(t, filepath.Join(copied, "repos/app"), "rev-parse", "HEAD^{tree}")
			if err := os.Remove(filepath.Join(gitDir, "objects", tree[:2], tree[2:])); err != nil {
				t.Fatal(err)
			}
			return false
		},
		"the project's main": func(t *testing.T, _, copied, _ string) bool {
			put(t, filepath.Join(copied, ".git", "refs", "heads", "main"), "nothing\n")
			return false
		},
	} {
		t.Run(name, func(t *testing.T) {
			work := workFolder(t)
			dir, copied, id := doneToy(t, work)
			said := spoil(t, dir, copied, id)
			t.Chdir(t.TempDir())
			code, out, errOut := ygg(t, "run", "resume", id)
			if code != ExitFailed || strings.Contains(out, safe) != said || !strings.HasSuffix(out, "Once that is put right, run:\nygg run resume "+id+"\n") {
				t.Errorf("exit %d, want 1 and %q said: %v:\n%s%s", code, safe, said, out, errOut)
			}
		})
	}
}
