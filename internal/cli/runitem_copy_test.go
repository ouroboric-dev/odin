package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/budget"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
)

// itemInItsCopy is a run of the item B-7 that waits at the first gate in a copy that runcopy.Make made. Its project has no origin, so
// the trackers entry names the project's folder. update is the tracker's answer to every update so far.
func itemInItsCopy(t *testing.T, update string) (work, dir, copied, config, adir, id string) {
	t.Helper()
	work = workFolder(t)
	dir, config = project(t, "script.yaml", "")
	adir = folderEntry(t, dir, config, update)
	if code, out, errOut := runItem(t, "start", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t), "--mode", "step-by-step", "--item", "B-7"); code != ExitStopped {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	id = runID(t, dir)
	copied = intoItsCopy(t, work, dir, id)
	t.Chdir(t.TempDir())
	return work, dir, copied, config, adir, id
}

// folderEntry takes the origin of the project at dir away and gives it a tracker whose entry in config names its folder. It
// returns the folder of the adapter.
func folderEntry(t *testing.T, dir, config, update string) string {
	t.Helper()
	if out, err := exec.Command("git", "-C", dir, "remote", "remove", "origin").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	itemSetup(t, map[string]string{"describe": describeWith(canAll), "get": getAns(), "update": update}, dir, config)
	if !strings.Contains(read(t, config), "  - project: "+dir+"\n") {
		t.Fatalf("the entry does not name the folder %s:\n%s", dir, read(t, config))
	}
	itemEdit(t, dir, "tracker:\n", "tracker:\n  moves: true\n")
	return adirOf(t, config)
}

// spentBy is the project of each line of the spend journal of config.
func spentBy(t *testing.T, config string) (projects []string) {
	t.Helper()
	_, rest, _ := strings.Cut(read(t, config), "journal: ")
	folder, _, _ := strings.Cut(rest, "\n")
	days, err := filepath.Glob(filepath.Join(folder, "*.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, day := range days {
		for _, line := range strings.Split(strings.TrimSpace(read(t, day)), "\n") {
			var e budget.Entry
			if err := json.Unmarshal([]byte(line), &e); err != nil {
				t.Fatal(err)
			}
			projects = append(projects, e.Project)
		}
	}
	return projects
}

// ofProject fails the test when the journal of config has no line after the first n, or one of another project than dir.
func ofProject(t *testing.T, config string, n int, dir string) {
	t.Helper()
	spent := spentBy(t, config)[n:]
	if len(spent) == 0 || slices.ContainsFunc(spent, func(p string) bool { return p != dir }) {
		t.Errorf("the sessions in the copy were spent by %q, want %s for each", spent, dir)
	}
}

// told is the updates that the tracker got after the first n requests, each as its moment.
func told(t *testing.T, adir, id string, n int) (moments []string) {
	t.Helper()
	for _, r := range requests(t, adir)[n:] {
		if r.Op == gungnir.TrackerOpUpdate {
			moments = append(moments, momentOf(t, r, id))
		}
	}
	return moments
}

// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestTheTrackerEntryIsTheOperatorsProject(t *testing.T) {
	t.Run("the first update", func(t *testing.T) {
		_, dir, copied, config, adir, id := itemInItsCopy(t, updateAns)
		if err := os.Remove(filepath.Join(adir, "state")); err != nil { // the item is ready again
			t.Fatal(err)
		}
		var errOut bytes.Buffer
		c := &command{ctx: context.Background(), out: &bytes.Buffer{}, err: &errOut, environ: func() []string { return []string{"PATH=" + os.Getenv("PATH"), "MY_TOKEN=x"} }}
		_, tracker, code := c.readItem(&flags{project: dir, config: config, item: "B-7"})
		if code != ExitDone {
			t.Fatalf("the item is not read: %s", errOut.String())
		}
		s, err := run.LoadState(run.Dir(copied, id))
		if err != nil {
			t.Fatal(err)
		}
		tracker.takes(copied, s)
		n := len(requests(t, adir))
		tracker.started(c.ctx, c.err)
		if got := told(t, adir, id, n); !slices.Equal(got, []string{"started"}) {
			t.Errorf("the tracker was told %q", got)
		}
		setUpdate(t, adir, updateDown)
		tracker.started(c.ctx, c.err)
		if req, _, ok := readPendingFile(t, copied, id); !ok || !strings.Contains(req.Comment, ": started") {
			t.Errorf("an update that the tracker does not take is not kept in the run's folder: %+v\n%s", req, errOut.String())
		}
	})
	t.Run("the update at the end", func(t *testing.T) {
		_, dir, copied, config, adir, id := itemInItsCopy(t, updateAns)
		n, code, spent := len(requests(t, adir)), ExitStopped, len(spentBy(t, config))
		for range 9 {
			if code != ExitStopped {
				break
			}
			var errOut string
			if code, _, errOut = runItem(t, "approve", id, pendingGate(t, copied, id)); errOut != "" {
				t.Errorf("exit %d:\n%s", code, errOut)
			}
		}
		if got := told(t, adir, id, n); code != ExitDone || len(got) == 0 || got[len(got)-1] != "delivered" {
			t.Errorf("exit %d; the tracker was told %q", code, got)
		}
		if _, err := os.Lstat(filepath.Join(dir, ".factory")); err == nil {
			t.Error("the commands wrote in the operator's project")
		}
		ofProject(t, config, spent, dir)
	})
	t.Run("an update that was kept", func(t *testing.T) {
		for _, args := range [][]string{{"resume", "ID"}, {"approve", "ID", "GATE"}, {"reject", "ID", "GATE", "--reason", "no"}, {"retry", "ID", "gallery-T001"},
			{"review", "ID", "GATE", "--export", filepath.Join(t.TempDir(), "page.html")}, {"grade", "ID"}, {"score", "ID", "--score", "5", "--well", "a", "--wrong", "b"},
			{"record", "ID"}, {"report", "ID"}, {"report", "ID", "--redact"}} {
			t.Run(strings.Join(args, " "), func(t *testing.T) {
				_, _, copied, _, adir, id := itemInItsCopy(t, updateDown)
				if _, _, ok := readPendingFile(t, copied, id); !ok {
					t.Fatal("no update is kept")
				}
				setUpdate(t, adir, updateAns)
				n, gate := len(requests(t, adir)), pendingGate(t, copied, id)
				filled := slices.Clone(args)
				for i := range filled {
					filled[i] = strings.NewReplacer("ID", id, "GATE", gate).Replace(filled[i])
				}
				_, _, errOut := runItem(t, filled...)
				if got := told(t, adir, id, n); len(got) == 0 || got[0] != "needs you" {
					t.Errorf("the tracker was told %q:\n%s", got, errOut)
				}
				if _, _, ok := readPendingFile(t, copied, id); ok {
					t.Error("the update is still kept")
				}
			})
		}
	})
	t.Run("a task taken up again", func(t *testing.T) {
		work := workFolder(t)
		dir, config, _, _ := givenUpProject(t)
		adir := folderEntry(t, dir, config, updateAns)
		if code, out, errOut := runItem(t, "start", "--disposable-clone", "--project", dir, "--config", config, "--graph", "midgard-toy", "--item", "B-7"); code != ExitBlocked {
			t.Fatalf("exit %d:\n%s%s", code, out, errOut)
		}
		id := runID(t, dir)
		intoItsCopy(t, work, dir, id)
		t.Chdir(t.TempDir())
		n, spent := len(requests(t, adir)), len(spentBy(t, config))
		code, out, errOut := runItem(t, "retry", id, "gallery-T002")
		if got := told(t, adir, id, n); code != ExitDone || !slices.Equal(got, []string{"delivered"}) {
			t.Errorf("exit %d; the tracker was told %q:\n%s%s", code, got, out, errOut)
		}
		ofProject(t, config, spent, dir)
	})
	t.Run("run rm", func(t *testing.T) {
		work, dir, copied, _, adir, id := itemInItsCopy(t, updateDown)
		idx, err := index()
		if err != nil {
			t.Fatal(err)
		}
		l, _ := idx.Last(run.Dir(dir, id)) // the start wrote it for the project, and not for the copy
		l.Dir = run.Dir(copied, id)
		if err := errors.Join(idx.RemoveDirs([]string{run.Dir(dir, id)}), idx.Append(l)); err != nil {
			t.Fatal(err)
		}
		setUpdate(t, adir, updateAns)
		n := len(requests(t, adir))
		code, out, errOut := runItem(t, "rm", id, "--no-containers", "--discard-unpushed", "--apply")
		if _, err := os.Lstat(runcopy.Root(work, id)); code != ExitDone || err == nil {
			t.Fatalf("exit %d, the copy: %v\n%s%s", code, err, out, errOut)
		}
		if got := told(t, adir, id, n); !slices.Equal(got, []string{"needs you", "ended: given up"}) {
			t.Errorf("the tracker was told %q:\n%s", got, errOut)
		}
	})
	// A token that has no source is said before anything is done, as for a run in place.
	for name, update := range map[string]string{"the token": updateAns, "the token, with an update that was kept": updateDown} {
		t.Run(name, func(t *testing.T) {
			_, _, copied, _, _, id := itemInItsCopy(t, update)
			before := runFiles(t, run.Dir(copied, id))
			var out, errOut bytes.Buffer
			c := &command{ctx: context.Background(), out: &out, err: &errOut, environ: func() []string { return []string{"PATH=" + os.Getenv("PATH")} }}
			if code := c.runGroup(withSeen([]string{"approve", id, pendingGate(t, copied, id)})); code != ExitRefused || !strings.Contains(errOut.String(), "MY_TOKEN") ||
				strings.Contains(errOut.String(), "warning") {
				t.Errorf("exit %d, want one refusal, that names MY_TOKEN:\n%s%s", code, out.String(), errOut.String())
			}
			if runFiles(t, run.Dir(copied, id)) != before {
				t.Error("the refused command changed the run")
			}
		})
	}
	// Private counts wherever it stands: the copy has the project as it was when the run began, and either may have changed.
	t.Run("a private project", func(t *testing.T) {
		_, dir, copied, _, _, id := itemInItsCopy(t, updateAns)
		s, err := run.LoadState(run.Dir(copied, id))
		if err != nil {
			t.Fatal(err)
		}
		c := &command{ctx: context.Background(), out: &bytes.Buffer{}, err: &bytes.Buffer{}, environ: func() []string { return []string{"PATH=" + os.Getenv("PATH"), "MY_TOKEN=x"} }}
		for _, v := range []struct{ project, copied string }{{"private", "public"}, {"public", "private"}, {"public", "public"}} {
			for at, word := range map[string]string{dir: v.project, copied: v.copied} {
				file := filepath.Join(at, "umbrella.yaml")
				put(t, file, strings.NewReplacer("visibility: private", "visibility: "+word, "visibility: public", "visibility: "+word).Replace(read(t, file)))
			}
			tracker, err := c.trackerOf(&run.Run{Project: copied, Operator: dir, State: s})
			if err != nil {
				t.Fatal(err)
			}
			if want := v.project == "private" || v.copied == "private"; tracker.private != want {
				t.Errorf("the project is %s and the copy %s: private is %v", v.project, v.copied, tracker.private)
			}
		}
	})
	// The run works in the copy, so it could change a config there.
	t.Run("a config in the copy", func(t *testing.T) {
		_, _, copied, config, adir, id := itemInItsCopy(t, updateAns)
		inside := filepath.Join(copied, "factory.yaml")
		put(t, inside, read(t, config))
		n := len(requests(t, adir))
		_, out, errOut := runItem(t, "approve", id, pendingGate(t, copied, id), "--config", inside)
		if got := told(t, adir, id, n); len(got) != 0 || !strings.Contains(errOut, "a run could change a factory.yaml inside the project") {
			t.Errorf("the tracker was told %q:\n%s%s", got, out, errOut)
		}
	})
}

// noWorkFolder is what can be wrong with config.yaml, so that no copy is known. Each makes it so, and returns what mends it.
var noWorkFolder = map[string]func(t *testing.T) (mend func()){
	"broken": func(t *testing.T) func() {
		return configYAML(t, func(p string) error { return os.WriteFile(p, []byte("folder: [\n"), 0o600) })
	},
	"missing": func(t *testing.T) func() { return configYAML(t, os.Remove) },
}

func configYAML(t *testing.T, spoil func(path string) error) (mend func()) {
	t.Helper()
	path := filepath.Join(os.Getenv("YGG_HOME"), "config.yaml")
	good := read(t, path)
	if err := spoil(path); err != nil {
		t.Fatal(err)
	}
	return func() { put(t, path, good) }
}

// A copy that is not known for one would be a project of its own: its folder in the journal and as the tracker's entry, and its own
// word for private. The tracker's entry here is one for the copy's folder, as the advice for a missing entry would have it.
//
// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestACopyIsNoProjectWithoutTheWorkFolder(t *testing.T) {
	for name, spoil := range noWorkFolder {
		for _, way := range []string{"named", "from inside"} {
			t.Run(name+" "+way, func(t *testing.T) {
				_, dir, copied, config, adir, id := itemInItsCopy(t, updateAns)
				entry := "  - project: " + dir + "\n"
				_, rest, _ := strings.Cut(read(t, config), entry)
				for line := range strings.Lines(rest) {
					if !strings.HasPrefix(line, "    ") {
						break
					}
					entry += line
				}
				put(t, config, strings.Replace(read(t, config), entry, entry+strings.Replace(entry, dir, copied, 1), 1))
				for at, word := range map[string]string{dir: "private", copied: "public"} {
					file := filepath.Join(at, "umbrella.yaml")
					put(t, file, strings.NewReplacer("visibility: private", "visibility: "+word, "visibility: public", "visibility: "+word).Replace(read(t, file)))
				}
				args := []string{"approve", id, pendingGate(t, copied, id)}
				switch way {
				case "named":
					args = append(args, "--project", copied)
				case "from inside":
					t.Chdir(copied)
				}
				before, n, spent := runFiles(t, run.Dir(copied, id)), len(requests(t, adir)), len(spentBy(t, config))
				mend := spoil(t)
				code, out, errOut := runItem(t, args...)
				if code != ExitRefused || !strings.Contains(errOut, "config.yaml") || !strings.Contains(errOut, runcopy.File) || !strings.Contains(errOut, "folder:") {
					t.Errorf("exit %d, want a refusal that names config.yaml:\n%s%s", code, out, errOut)
				}
				if got := spentBy(t, config)[spent:]; len(got) != 0 {
					t.Errorf("the journal has sessions of %q", got)
				}
				for _, r := range requests(t, adir)[n:] {
					t.Errorf("the tracker was told %q", r.Comment)
				}
				if runFiles(t, run.Dir(copied, id)) != before {
					t.Error("the refused command changed the run")
				}
				mend()
				if code, out, errOut := runItem(t, args...); code != ExitStopped {
					t.Errorf("with config.yaml mended: exit %d:\n%s%s", code, out, errOut)
				}
				ofProject(t, config, spent, dir)
				for _, r := range requests(t, adir)[n:] {
					if r.Op == gungnir.TrackerOpUpdate && strings.Contains(strings.TrimSpace(r.Comment), "\n") {
						t.Errorf("more than the bare line went out for a private project: %q", r.Comment)
					}
				}
			})
		}
	}
}

// Only copies lie in the runs/ of the work folder, and a run works in each.
//
// serial: sets HOME and YGG_HOME.
func TestATrackersConfigLiesOutsideTheCopies(t *testing.T) {
	realm, here := toyRealm(t), filepath.Dir(filepath.Dir(toyRealm(t)))
	work, _, copied, config, adir, id := itemInItsCopy(t, updateAns)
	other := filepath.Join(work, "runs", "20261201-080000-ffffff", "studio")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(other, "factory.yaml")
	put(t, inside, read(t, config))
	n := len(requests(t, adir))
	_, out, errOut := runItem(t, "approve", id, pendingGate(t, copied, id), "--config", inside)
	if got := told(t, adir, id, n); len(got) != 0 || !strings.Contains(errOut, "a run could change a factory.yaml inside") || !strings.Contains(errOut, filepath.Join(work, "runs")) {
		t.Errorf("the tracker was told %q:\n%s%s", got, out, errOut)
	}
	t.Chdir(filepath.Join(here, "internal", "cli"))
	dir, config := project(t, "script.yaml", "")
	itemSetup(t, map[string]string{"describe": describeWith(canAll), "get": getAns(), "update": updateAns}, dir, config)
	put(t, inside, read(t, config))
	t.Setenv("MY_TOKEN", "x")
	for _, args := range [][]string{
		{"run", "start", "--disposable-clone", "--project", dir, "--config", inside, "--graph", realm, "--mode", "step-by-step", "--item", "B-7"},
		{"backlog", "get", "B-7", "--project", dir, "--config", inside},
	} {
		if code, out, errOut := ygg(t, args...); code != ExitRefused || !strings.Contains(errOut, "a run could change a factory.yaml inside") {
			t.Errorf("%q: exit %d:\n%s%s", args, code, out, errOut)
		}
	}
}

// A link to the copy itself leads to the copy, whose project is the operator's, and passes for no project of its own.
//
// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestALinkToACopyIsNoProject(t *testing.T) {
	work := workFolder(t)
	dir, id := runAtAGate(t)
	copied := intoItsCopy(t, work, dir, id)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(copied, link); err != nil {
		t.Fatal(err)
	}
	ways := map[string]func(t *testing.T) (string, bool){
		"named":       func(*testing.T) (string, bool) { return link, true },
		"from inside": func(t *testing.T) (string, bool) { t.Chdir(link); return ".", false },
	}
	place := func(project string, named bool) (runcopy.Place, string, error) {
		var errOut bytes.Buffer
		c := &command{ctx: context.Background(), out: &bytes.Buffer{}, err: &errOut}
		at, err := c.runPlace([]string{"ygg", "view", "status", id}, project, named, id)
		return at, errOut.String(), err
	}
	for way, stand := range ways {
		t.Run(way, func(t *testing.T) {
			project, named := stand(t)
			if at, said, err := place(project, named); err != nil || !at.InCopy() || at.Project != dir || said != "" {
				t.Errorf("the place is %+v, %v; said %q; want the copy of %s", at, err, said, dir)
			}
		})
		for name, spoil := range noWorkFolder {
			t.Run(way+" "+name, func(t *testing.T) {
				project, named := stand(t)
				defer spoil(t)()
				if at, _, err := place(project, named); err == nil || !strings.Contains(err.Error(), "config.yaml") || !strings.Contains(err.Error(), filepath.Join(runcopy.Root(work, id), runcopy.File)) {
					t.Errorf("the place is %+v, %v; want a refusal that names config.yaml", at, err)
				}
			})
		}
	}
	if at, err := runcopy.At(work, run.Dir(link, id)); err != nil || !at.InCopy() || at.Project != dir {
		t.Errorf("runcopy.At gives %+v, %v", at, err)
	}
}
