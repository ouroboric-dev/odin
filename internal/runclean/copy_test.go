package runclean

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/runindex"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// addCopy makes the copy of a project for run id in the work folder, with the run's records in it, a file of the
// project and a link that a repository may hold, and returns the copy's folder and the run's ref.
func addCopy(t *testing.T, work, id string) (root string, ref runindex.Ref) {
	t.Helper()
	root = runcopy.Root(work, id)
	b, err := json.Marshal(runcopy.Copy{Version: 1, Run: id, Project: "/srv/studio", Name: "studio"})
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, runcopy.File), string(b))
	project := filepath.Join(root, "studio")
	write(t, filepath.Join(project, "README.md"), "Example Studio\n")
	if err := os.Symlink("README.md", filepath.Join(project, "LIESMICH.md")); err != nil {
		t.Fatal(err)
	}
	return root, addRun(t, project, id, false)
}

// pipe puts a named pipe at path in place of what is there. A reader that would wait for a writer gets one after a
// moment, so that a test that fails ends.
func pipe(t *testing.T, path string) {
	t.Helper()
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go func() {
		select {
		case <-stop:
		case <-time.After(5 * time.Second):
			if f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
				_ = f.Close()
			}
		}
	}()
}

func link(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

// swapped moves path aside and puts a link to it in its place.
func swapped(t *testing.T, path string) {
	t.Helper()
	aside := filepath.Join(t.TempDir(), "aside")
	if err := os.Rename(path, aside); err != nil {
		t.Fatal(err)
	}
	link(t, aside, path)
}

func TestARunInACopyGoesWithItsCopy(t *testing.T) {
	t.Parallel()
	for _, level := range []Level{Run, Clone} {
		work, outside := t.TempDir(), t.TempDir()
		write(t, filepath.Join(outside, "kept"), "kept")
		root, a := addCopy(t, work, idA)
		write(t, filepath.Join(root, runcopy.Making), "{") // of a ygg that was killed just before it removed it
		link(t, outside, filepath.Join(a.Dir, "..", "..", "..", "out"))
		_, b := addCopy(t, work, idB)
		ix, probe := index(t, a, b), newProbe()
		before := snapshot(t, work)

		req := Request{Dirs: []string{a.Dir}, Level: level, Work: work}
		probe.only = map[string][]string{idA: {"a find", "another"}}
		refused(t, one(t, []runindex.Ref{a, b}, req, probe), root, "a find; another", "--discard-unpushed", "--level forget")

		req.DiscardUnpushed = true
		p, err := Make([]runindex.Ref{a, b}, req, probe)
		if err != nil {
			t.Fatal(err)
		}
		ok(t, p.Decisions[0])
		if d := p.Decisions[0]; d.Copy != root || d.Bytes == 0 {
			t.Errorf("the decision is %+v, want the copy %s and its bytes", d, root)
		}
		sameSnap(t, "a plan", snapshot(t, work), before)
		doc := &doctor{}
		gone, err := Apply(p, ix, probe, doc.run)
		if err != nil || !slices.Equal(gone, []string{a.Dir}) {
			t.Fatalf("%v: removed %q, %v", level, gone, err)
		}
		if want := runindex.ProjectOf(a.Dir); !slices.Equal(doc.calls, []string{want}) {
			t.Errorf("the containers were swept for %q, want %q", doc.calls, want)
		}
		sameSnap(t, "the removal", snapshot(t, work), without(before, root))
		if _, err := os.Stat(filepath.Join(outside, "kept")); err != nil {
			t.Errorf("the removal went through a link: %v", err)
		}
		if got := dirsOf(t, ix); !slices.Equal(got, []string{b.Dir}) {
			t.Errorf("the index holds %q", got)
		}
	}
}

func TestForgetLeavesACopy(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	_, a := addCopy(t, work, idA)
	ix, before := index(t, a), snapshot(t, work)
	p, err := Make([]runindex.Ref{a}, Request{Dirs: []string{a.Dir}, Level: Forget, Work: work}, newProbe())
	if err != nil {
		t.Fatal(err)
	}
	ok(t, p.Decisions[0])
	if _, err := Apply(p, ix, newProbe(), nil); err != nil {
		t.Fatal(err)
	}
	sameSnap(t, "forget", snapshot(t, work), before)
	if got := dirsOf(t, ix); got != nil {
		t.Errorf("the index holds %q", got)
	}
}

// Each of these folders is refused, by the plan and, when it came about after the plan, by the removal.
func TestACopyThatMayNotGo(t *testing.T) {
	t.Parallel()
	note := func(c runcopy.Copy) func(t *testing.T, work, root string, _ *fakeProbe) {
		return func(t *testing.T, _, root string, _ *fakeProbe) {
			b, err := json.Marshal(c)
			if err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(root, runcopy.File), string(b))
		}
	}
	for name, c := range map[string]struct {
		change func(t *testing.T, work, root string, probe *fakeProbe)
		words  []string
	}{
		"no copy.json": {func(t *testing.T, _, root string, _ *fakeProbe) {
			if err := os.Remove(filepath.Join(root, runcopy.File)); err != nil {
				t.Fatal(err)
			}
		}, []string{"copy.json"}},
		"a copy.json that does not parse": {func(t *testing.T, _, root string, _ *fakeProbe) {
			write(t, filepath.Join(root, runcopy.File), "{")
		}, []string{"copy.json"}},
		"the copy.json of another run": {note(runcopy.Copy{Version: 1, Run: idB, Project: "/srv/studio", Name: "studio"}), []string{"copy.json", idB}},
		"a copy.json of another name":  {note(runcopy.Copy{Version: 1, Run: idA, Project: "/srv/studio", Name: "other"}), []string{"copy.json"}},
		"a link for the run's folder": {func(t *testing.T, _, root string, _ *fakeProbe) { swapped(t, root) },
			[]string{"is a symlink"}},
		"a link for the folder of the copies": {func(t *testing.T, work, _ string, _ *fakeProbe) { swapped(t, filepath.Join(work, "runs")) },
			[]string{"is a symlink"}},
		"a link for the project's copy": {func(t *testing.T, _, root string, _ *fakeProbe) { swapped(t, filepath.Join(root, "studio")) },
			[]string{"is a symlink"}},
		"a link for copy.json": {func(t *testing.T, _, root string, _ *fakeProbe) { swapped(t, filepath.Join(root, runcopy.File)) },
			[]string{"is a symlink"}},
		"a link in the records": {func(t *testing.T, _, root string, _ *fakeProbe) {
			link(t, "/etc", filepath.Join(run.Dir(filepath.Join(root, "studio"), idA), "x"))
		}, []string{"holds a symlink"}},
		"a second run in the copy": {func(t *testing.T, _, root string, _ *fakeProbe) {
			addRun(t, filepath.Join(root, "studio"), idC, false)
		}, []string{idC}},
		"a bump in the copy": {func(t *testing.T, _, root string, _ *fakeProbe) {
			write(t, filepath.Join(root, "studio", ".factory", "deps", idC, "x"), "")
		}, []string{"bump"}},
		"a live run": {func(_ *testing.T, _, root string, p *fakeProbe) {
			p.running[run.Dir(filepath.Join(root, "studio"), idA)] = true
		}, []string{"is running"}},
		"a ygg that works in the copy": {func(_ *testing.T, _, root string, p *fakeProbe) {
			p.busy[filepath.Join(root, "studio")] = true
		}, []string{"ygg process"}},
		"a lock of the copy that cannot be read": {func(_ *testing.T, _, root string, p *fakeProbe) {
			p.busyUnk[filepath.Join(root, "studio")] = true
		}, []string{"cannot be read"}},
		"a mount in the copy": {func(_ *testing.T, _, root string, p *fakeProbe) {
			p.mounts = func() ([]string, error) {
				return []string{"/", root + "-other", filepath.Join(root, "studio", "a b")}, nil
			}
		}, []string{"mount", "a b", "unmount"}},
		"a mount on the copy": {func(_ *testing.T, _, root string, p *fakeProbe) {
			p.mounts = func() ([]string, error) { return []string{root}, nil }
		}, []string{"mount", "unmount"}},
		"mounts that cannot be read": {func(_ *testing.T, _, _ string, p *fakeProbe) {
			p.mounts = func() ([]string, error) { return nil, errors.New("no /proc here") }
		}, []string{"mounted", "no /proc here"}},
		"another folder beside the project's copy": {func(t *testing.T, _, root string, _ *fakeProbe) {
			write(t, filepath.Join(root, "my notes", "x"), "")
		}, []string{"my notes", "copy.json"}},
		"a folder with the name of the note of a copy that is not finished": {func(t *testing.T, _, root string, _ *fakeProbe) {
			write(t, filepath.Join(root, runcopy.Making, "x"), "")
		}, []string{runcopy.Making}},
		"a file beside the project's copy": {func(t *testing.T, _, root string, _ *fakeProbe) {
			write(t, filepath.Join(root, "notes.md"), "")
		}, []string{"notes.md"}},
		"a named pipe for copy.json": {func(t *testing.T, _, root string, _ *fakeProbe) {
			pipe(t, filepath.Join(root, runcopy.File))
		}, []string{"copy.json"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			make := func(t *testing.T) (string, string, runindex.Ref, *fakeProbe) {
				work := t.TempDir()
				root, a := addCopy(t, work, idA)
				return work, root, a, newProbe()
			}
			t.Run("before the plan", func(t *testing.T) {
				work, root, a, probe := make(t)
				c.change(t, work, root, probe)
				refused(t, one(t, []runindex.Ref{a}, Request{Dirs: []string{a.Dir}, Level: Run, Work: work, DiscardUnpushed: true}, probe), c.words...)
			})
			t.Run("after the plan", func(t *testing.T) {
				work, root, a, probe := make(t)
				ix := index(t, a)
				p, err := Make([]runindex.Ref{a}, Request{Dirs: []string{a.Dir}, Level: Run, Work: work, DiscardUnpushed: true}, probe)
				if err != nil {
					t.Fatal(err)
				}
				ok(t, p.Decisions[0])
				c.change(t, work, root, probe)
				before := snapshot(t, work)
				gone, err := Apply(p, ix, probe, (&doctor{}).run)
				if err == nil || gone != nil {
					t.Fatalf("removed %q, %v", gone, err)
				}
				refused(t, Decision{Refused: true, Reason: err.Error()}, c.words...)
				sameSnap(t, "a refused removal", snapshot(t, work), before)
				if got := dirsOf(t, ix); !slices.Equal(got, []string{a.Dir}) {
					t.Errorf("the index holds %q", got)
				}
			})
		})
	}
}

// What comes about while the containers are swept, the last thing before the locks, stops the removal too.
func TestACopyIsLookedAtAgainUnderItsLocks(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(t *testing.T, root string, a runindex.Ref){
		"copy.json went": func(t *testing.T, root string, _ runindex.Ref) {
			if err := os.Remove(filepath.Join(root, runcopy.File)); err != nil {
				t.Fatal(err)
			}
		},
		"the folder became a link": func(t *testing.T, root string, _ runindex.Ref) { swapped(t, root) },
		"the run went on":          func(t *testing.T, _ string, a runindex.Ref) { held(t, filepath.Join(a.Dir, "lock")) },
		"a ygg works in the copy": func(t *testing.T, _ string, a runindex.Ref) {
			held(t, run.RunsLock(runindex.ProjectOf(a.Dir)))
		},
		"a folder came beside the project's copy": func(t *testing.T, root string, _ runindex.Ref) {
			write(t, filepath.Join(root, "notes", "x"), "")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			work := t.TempDir()
			root, a := addCopy(t, work, idA)
			ix, probe := index(t, a), newProbe()
			p, err := Make([]runindex.Ref{a}, Request{Dirs: []string{a.Dir}, Level: Run, Work: work, DiscardUnpushed: true}, probe)
			if err != nil {
				t.Fatal(err)
			}
			ok(t, p.Decisions[0])
			var before map[string]string
			gone, err := Apply(p, ix, probe, func(string) error {
				change(t, root, a)
				before = snapshot(t, work)
				return nil
			})
			if err == nil || gone != nil {
				t.Fatalf("removed %q, %v", gone, err)
			}
			sameSnap(t, "a refused removal", snapshot(t, work), before)
		})
	}
}

func held(t *testing.T, path string) {
	t.Helper()
	release, err := lock.Take(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
}

func TestACopyOfAnotherWorkFolder(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	root, a := addCopy(t, work, idA)
	for name, other := range map[string]string{"with none known": "", "with another": t.TempDir()} {
		t.Run(name, func(t *testing.T) {
			for _, level := range []Level{Run, Clone} {
				refused(t, one(t, []runindex.Ref{a}, Request{Dirs: []string{a.Dir}, Level: level, Work: other, DiscardUnpushed: true}, newProbe()),
					root, "work folder", "--level forget")
			}
		})
	}
	t.Run("named by a link", func(t *testing.T) {
		by := filepath.Join(t.TempDir(), "work")
		link(t, work, by)
		ok(t, one(t, []runindex.Ref{a}, Request{Dirs: []string{a.Dir}, Level: Run, Work: by, DiscardUnpushed: true}, newProbe()))
	})
	// A copy that was put elsewhere, as an experiment thaws one, holds a run in place: its records alone go.
	thawed := filepath.Join(t.TempDir(), "cell")
	if err := os.Rename(root, thawed); err != nil {
		t.Fatal(err)
	}
	a.Dir = run.Dir(filepath.Join(thawed, "studio"), idA)
	ix, before := index(t, a), snapshot(t, thawed)
	p, err := Make([]runindex.Ref{a}, Request{Dirs: []string{a.Dir}, Level: Run, Work: work}, newProbe())
	if err != nil {
		t.Fatal(err)
	}
	ok(t, p.Decisions[0])
	if _, err := Apply(p, ix, newProbe(), (&doctor{}).run); err != nil {
		t.Fatal(err)
	}
	sameSnap(t, "a thawed run", snapshot(t, thawed), without(before, a.Dir))
}

// A removal that stops halfway, at a folder that came after the last look, says so. What the plan reads goes last, so the
// same command names the folder, and ends the removal once the person did what the message says.
func TestACopyThatGoesInPart(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root removes any file")
	}
	for name, at := range map[string]string{
		"in the project":            "studio/node_modules",
		"in the project's .factory": "studio/.factory/cache",
		"in the run's records":      "studio/.factory/runs/" + idA + "/scratch/s1",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			work := t.TempDir()
			root, a := addCopy(t, work, idA)
			stuck := filepath.Join(root, filepath.FromSlash(at))
			write(t, filepath.Join(stuck, "x"), "")
			t.Cleanup(func() { _ = os.Chmod(stuck, 0o700) })
			ix, probe := index(t, a), newProbe()
			remove := func() ([]string, error) {
				t.Helper()
				// The engine of the config that run.json records: a run whose run.json is gone has none.
				if _, err := os.Stat(filepath.Join(a.Dir, "run.json")); err != nil {
					probe.engineErr[a.Dir] = err
				}
				p, err := Make([]runindex.Ref{a}, Request{Dirs: []string{a.Dir}, Level: Run, Work: work, DiscardUnpushed: true, Left: noneLeft}, probe)
				if err != nil {
					t.Fatal(err)
				}
				if d := p.Decisions[0]; d.Refused {
					return nil, errors.New(d.Reason)
				}
				return Apply(p, ix, probe, (&doctor{}).run)
			}
			// The rest of a delivery makes the removal ask for the mounts once more, after its last look.
			gitDir := filepath.Join(t.TempDir(), ".git")
			write(t, filepath.Join(gitDir, "HEAD"), gitHead)
			for _, d := range []string{"objects", "refs", "ygg-" + idA} {
				if err := os.MkdirAll(filepath.Join(gitDir, d), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			b, err := json.Marshal(runcopy.Copy{Version: 1, Run: idA, Project: "/srv/studio", Name: "studio", GitDir: gitDir})
			if err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(root, runcopy.File), string(b))
			probe.mounts = func() ([]string, error) {
				if strings.Contains(string(debug.Stack()), "runclean.restOf") {
					return nil, os.Chmod(stuck, 0o500)
				}
				return nil, nil
			}
			gone, err := remove()
			probe.mounts = nil
			if err == nil || gone != nil {
				t.Fatalf("removed %q, %v", gone, err)
			}
			refused(t, Decision{Refused: true, Reason: err.Error()}, shell.Line("podman", "unshare", "rm", "-rf", stuck), "the same command again, with --discard-unpushed")
			if _, err := os.Lstat(filepath.Join(root, "studio", "README.md")); at == "studio/.factory/cache" && err == nil {
				t.Error("nothing went, so this is no removal that stopped halfway")
			}
			if strings.Contains(err.Error(), shell.Line("rm", "-rf", filepath.Join(root, "studio"))+";") {
				t.Errorf("the command takes the records too, so that no second try can go: %v", err)
			}
			if got := dirsOf(t, ix); !slices.Equal(got, []string{a.Dir}) {
				t.Errorf("the index holds %q", got)
			}
			if _, err := os.Stat(filepath.Join(root, runcopy.File)); err != nil {
				t.Errorf("copy.json did not stay to say what is left: %v", err)
			}
			if _, err := os.Stat(filepath.Join(a.Dir, "run.json")); err != nil {
				t.Errorf("run.json did not stay for the second try: %v", err)
			}

			if got := dirsOf(t, ix); !slices.Equal(got, []string{a.Dir}) {
				t.Errorf("the index holds %q", got)
			}
			gone, err = remove()
			if err == nil || gone != nil {
				t.Fatalf("removed %q, %v", gone, err)
			}
			refused(t, Decision{Refused: true, Reason: err.Error()}, shell.Line("podman", "unshare", "rm", "-rf", stuck), "the same command again")
			if err := os.Chmod(stuck, 0o700); err != nil {
				t.Fatal(err)
			}
			if gone, err = remove(); err != nil || !slices.Equal(gone, []string{a.Dir}) {
				t.Fatalf("the second try: removed %q, %v", gone, err)
			}
			if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the copy is still there: %v", err)
			}
			if got := dirsOf(t, ix); got != nil {
				t.Errorf("the index holds %q", got)
			}
		})
	}
}

// A ygg that was killed between the last steps leaves copy.json alone, or beside empty folders: the refusal says how to go
// on.
func TestACopyOfWhichCopyJSONAloneIsLeft(t *testing.T) {
	t.Parallel()
	for name, left := range map[string]string{
		"copy.json alone": "", "an empty project": "studio", "an empty .factory": "studio/.factory", "no run": "studio/.factory/runs",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			work := t.TempDir()
			root, a := addCopy(t, work, idA)
			if err := os.RemoveAll(filepath.Join(root, "studio")); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(left)), 0o755); err != nil {
				t.Fatal(err)
			}
			refused(t, one(t, []runindex.Ref{a}, Request{Dirs: []string{a.Dir}, Level: Run, Work: work, DiscardUnpushed: true}, newProbe()),
				"is gone", "--level forget", "ygg doctor --host")
		})
	}
}

// Only a folder in runs/ of the work folder is the place of a copy.
func TestAFolderBesideRunsHoldsNoCopy(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	root, a := addCopy(t, work, idA)
	attic := filepath.Join(work, "attic", idA)
	if err := os.MkdirAll(filepath.Dir(attic), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(root, attic); err != nil {
		t.Fatal(err)
	}
	a.Dir = run.Dir(filepath.Join(attic, "studio"), idA)
	d := one(t, []runindex.Ref{a}, Request{Dirs: []string{a.Dir}, Level: Run, Work: work}, newProbe())
	ok(t, d)
	if d.Copy != "" {
		t.Errorf("the whole of %s would go", d.Copy)
	}
}

// The shape of a copy with no copy.json may be a copy too, of a work folder that ygg does not know.
func TestTheShapeOfACopyWithNoNote(t *testing.T) {
	t.Parallel()
	work, other := t.TempDir(), t.TempDir()
	root, a := addCopy(t, work, idA)
	if err := os.Remove(filepath.Join(root, runcopy.File)); err != nil {
		t.Fatal(err)
	}
	ask := func(work string) Decision {
		return one(t, []runindex.Ref{a}, Request{Dirs: []string{a.Dir}, Level: Run, Work: work, DiscardUnpushed: true}, newProbe())
	}
	refused(t, ask(""), root, "config.yaml", "work folder", "--level forget")
	refused(t, ask(other), root, other, "--level forget")
}

// The name that the removal opens is a real folder at that moment too.
func TestRemoveCopyOpensNoLink(t *testing.T) {
	t.Parallel()
	work, outside := t.TempDir(), t.TempDir()
	root, _ := addCopy(t, work, idA)
	write(t, filepath.Join(outside, "kept"), "kept")
	if err := os.Rename(filepath.Join(root, "studio"), filepath.Join(root, "aside")); err != nil {
		t.Fatal(err)
	}
	link(t, outside, filepath.Join(root, "studio"))
	before, there := snapshot(t, work), snapshot(t, outside)
	if err := removeCopy(root, "studio", idA); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Errorf("removed through a link: %v", err)
	}
	sameSnap(t, "the copy", snapshot(t, work), before)
	sameSnap(t, "the target", snapshot(t, outside), there)
}

// A run whose work arrived goes without the flag, and the operator keeps the branches.
func TestACopyGoesWhole(t *testing.T) {
	t.Parallel()
	t.Run("delivered", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t, "engine/a")
		landed := commit(t, w.leaf("engine/a"), "one.txt")
		commit(t, w.place.Dir, "docs/one.md")
		w.create(t, "repos/new")
		commit(t, w.leaf("repos/new"), "one.txt")
		w.deliver(t)
		rest := filepath.Join(w.project, ".git", "ygg-"+idA)
		write(t, filepath.Join(rest, "HEAD"), "ref: refs/heads/main\n")
		outside := t.TempDir()
		write(t, filepath.Join(outside, "kept"), "")
		link(t, outside, filepath.Join(rest, "out"))
		write(t, filepath.Join(w.project, ".git", "ygg-"+idB, "HEAD"), "")
		w.goes(t, false)
		if at := gitIn(t, w.theirs("engine/a"), "rev-parse", "refs/heads/ygg/"+idA); at != landed {
			t.Errorf("the operator's branch is at %s, want %s", at, landed)
		}
		if _, err := os.Lstat(rest); err == nil {
			t.Error("the rest of a delivery is still there")
		}
		for _, p := range []string{filepath.Join(outside, "kept"), filepath.Join(w.project, ".git", "ygg-"+idB, "HEAD")} {
			if _, err := os.Lstat(p); err != nil {
				t.Errorf("it took more than the rest: %v", err)
			}
		}
	})
	t.Run("a link for the rest", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t, "engine/a")
		w.deliver(t)
		outside := t.TempDir()
		write(t, filepath.Join(outside, "kept"), "")
		link(t, outside, filepath.Join(w.project, ".git", "ygg-"+idA))
		w.goes(t, false)
		if _, err := os.Lstat(filepath.Join(outside, "kept")); err != nil {
			t.Errorf("the removal went through a link: %v", err)
		}
	})
	t.Run("at the level clone", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t, "engine/a")
		w.deliver(t)
		req := w.request(false)
		req.Level = Clone
		d := one(t, []runindex.Ref{w.ref}, req, NewProbe())
		ok(t, d)
		if d.Copy != runcopy.Root(w.work, idA) || d.Level != Run {
			t.Errorf("the decision is %+v", d)
		}
		commit(t, w.leaf("engine/a"), "late.txt")
		refused(t, one(t, []runindex.Ref{w.ref}, req, NewProbe()), "engine/a: 1 commit(s)")
	})
}

// Work of a run that is done and that the operator's repositories do not have, or do not have any more.
func TestACopyThatHoldsTheOnlyWorkStays(t *testing.T) {
	t.Parallel()
	branch := "refs/heads/ygg/" + idA
	for name, c := range map[string]struct {
		make  func(t *testing.T, w world) (words []string)
		lacks []string
	}{
		"not delivered": {make: func(t *testing.T, w world) []string {
			at := commit(t, w.leaf("engine/a"), "one.txt")
			return []string{"not delivered (ygg run resume " + idA + "): nothing was delivered yet", "engine/a: 1 commit(s), at refs/heads/main (" + at[:12] + ")"}
		}, lacks: []string{"engine/b", "is gone"}},
		"the branch was deleted": {make: func(t *testing.T, w world) []string {
			at := commit(t, w.leaf("engine/a"), "one.txt")
			w.deliver(t)
			gitIn(t, w.theirs("engine/a"), "update-ref", "-d", branch)
			return []string{"engine/a: 1 commit(s), at refs/heads/main (" + at[:12] + "), delivered as ygg/" + idA + ", and that branch is gone. " +
				"ygg did not find all its changes in your main (as last fetched). They may have been merged in part, changed when they were merged, or taken back since, or not fetched: run git fetch and try again"}
		}, lacks: []string{"not delivered", "the project"}},
		"the umbrella's branch was deleted": {make: func(t *testing.T, w world) []string {
			commit(t, w.place.Dir, "docs/one.md")
			w.deliver(t)
			at := gitIn(t, w.project, "rev-parse", branch)
			gitIn(t, w.project, "update-ref", "-d", branch)
			return []string{"the project: documents or pins at " + at + ", delivered as ygg/" + idA + ", and that branch is gone. ygg did not find"}
		}, lacks: []string{"not delivered", "engine/"}},
		"a document since the delivery": {make: func(t *testing.T, w world) []string {
			commit(t, w.place.Dir, "docs/one.md")
			w.deliver(t)
			commit(t, w.place.Dir, "docs/two.md")
			return []string{"the project: documents or pins at "}
		}},
		"a created repository is pending": {make: func(t *testing.T, w world) []string {
			w.create(t, "repos/new")
			write(t, filepath.Join(w.project, ".git", "modules", "repos", "new", "HEAD"), "ref: refs/heads/main\n")
			w.deliver(t)
			return []string{"not delivered (ygg run resume " + idA + "): repos/new: ", "; .: ", "repos/new: 1 commit(s)", "the project: documents or pins"}
		}},
		"an operator's repository is gone": {make: func(t *testing.T, w world) []string {
			commit(t, w.leaf("engine/a"), "one.txt")
			w.deliver(t)
			for _, p := range []string{w.theirs("engine/a"), filepath.Join(w.project, ".git", "modules", "engine", "a")} {
				if err := os.RemoveAll(p); err != nil {
					t.Fatal(err)
				}
			}
			return []string{"engine/a: 1 commit(s)"}
		}, lacks: []string{"cannot tell"}},
		"a task was given up": {make: func(t *testing.T, w world) []string {
			dir := w.leaf("engine/a")
			commit(t, dir, "one.txt")
			at := commit(t, dir, "two.txt")
			gitIn(t, dir, "update-ref", "refs/ygg/"+idA+"/blocked/a-T001", at)
			gitIn(t, dir, "reset", "-q", "--hard", w.base["engine/a"])
			w.deliver(t)
			return []string{"engine/a: 2 commit(s), at refs/ygg/" + idA + "/blocked/a-T001 (" + at[:12] + ")"}
		}, lacks: []string{"not delivered", "refs/heads/main"}},
		"commits that a resume put aside": {make: func(t *testing.T, w world) []string {
			dir := w.leaf("engine/a")
			at := commit(t, dir, "one.txt")
			gitIn(t, dir, "update-ref", "refs/ygg/"+idA+"/discarded/1", at)
			gitIn(t, dir, "reset", "-q", "--hard", w.base["engine/a"])
			w.deliver(t)
			return []string{"engine/a: 1 commit(s), at refs/ygg/" + idA + "/discarded/1"}
		}},
		"commits put aside in a leaf whose branch was merged and removed": {make: func(t *testing.T, w world) []string {
			dir := w.leaf("engine/a")
			gitIn(t, dir, "update-ref", "refs/ygg/"+idA+"/discarded/1", commit(t, dir, "one.txt"))
			gitIn(t, dir, "reset", "-q", "--hard", w.base["engine/a"])
			at := commit(t, dir, "two.txt")
			w.deliver(t)
			gitIn(t, w.theirs("engine/a"), "update-ref", "refs/heads/work", at)
			gitIn(t, w.theirs("engine/a"), "update-ref", "-d", branch)
			return []string{"engine/a: 1 commit(s), at refs/ygg/" + idA + "/discarded/1"}
		}, lacks: []string{"delivered as", "refs/heads/main"}},
		"a tag that a session made": {make: func(t *testing.T, w world) []string {
			dir := w.leaf("engine/a")
			commit(t, dir, "one.txt")
			gitIn(t, dir, "tag", "-a", "-m", "keep", "keep-this")
			gitIn(t, dir, "reset", "-q", "--hard", w.base["engine/a"])
			w.deliver(t)
			return []string{"engine/a: 1 commit(s), at refs/tags/keep-this"}
		}},
		"a tag on a file": {make: func(t *testing.T, w world) []string {
			dir := w.leaf("engine/a")
			write(t, filepath.Join(dir, "note"), "a note\n")
			gitIn(t, dir, "tag", "a-note", gitIn(t, dir, "hash-object", "-w", "note"))
			if err := os.Remove(filepath.Join(dir, "note")); err != nil {
				t.Fatal(err)
			}
			w.deliver(t)
			return []string{"engine/a: what refs/tags/a-note names"}
		}},
		"a commit of no branch": {make: func(t *testing.T, w world) []string {
			dir := w.leaf("engine/a")
			gitIn(t, dir, "checkout", "-q", "--detach")
			commit(t, dir, "one.txt")
			w.deliver(t)
			return []string{"engine/a: 1 commit(s), at HEAD"}
		}},
		"an older push": {make: func(t *testing.T, w world) []string {
			first := commit(t, w.leaf("engine/a"), "one.txt")
			commit(t, w.leaf("engine/a"), "two.txt")
			w.deliver(t)
			gitIn(t, w.theirs("engine/a"), "update-ref", "-d", branch)
			w.record(t, "engine/a", pushed(first))
			return []string{"engine/a: 1 commit(s)"}
		}},
		"a delivery.json that cannot be read": {make: func(t *testing.T, w world) []string {
			w.deliver(t)
			write(t, filepath.Join(w.ref.Dir, schema.DeliveryFile), "{")
			return []string{schema.DeliveryFile + ": ygg cannot tell"}
		}},
		"a repository in the folder of a submodule that nobody checked out": {make: func(t *testing.T, w world) []string {
			dir := w.leaf("engine/a")
			gitIn(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+w.base["engine/a"]+",libs/deep")
			gitIn(t, dir, "commit", "-q", "-m", "a submodule")
			w.deliver(t)
			gitIn(t, dir, "init", "-q", "libs/deep")
			commit(t, filepath.Join(dir, "libs/deep"), "one.txt")
			return []string{"engine/a: files in libs/deep, which git has as a repository of its own and which ygg does not look into"}
		}, lacks: []string{"commit(s)", "changed or not in git"}},
		"a file in the folder of a submodule that nobody checked out": {make: func(t *testing.T, w world) []string {
			gitIn(t, w.place.Dir, "update-index", "--add", "--cacheinfo", "160000,"+w.base["engine/a"]+",engine/c")
			gitIn(t, w.place.Dir, "commit", "-q", "-m", "a pointer")
			write(t, w.leaf("engine/c/one.txt"), "")
			return []string{"the project: files in engine/c, which git has as a repository of its own and which ygg does not look into"}
		}},
		"a leaf with a git folder of its own": {make: func(t *testing.T, w world) []string {
			dir := w.leaf("engine/a")
			w.deliver(t)
			if err := os.Remove(filepath.Join(dir, ".git")); err != nil {
				t.Fatal(err)
			}
			gitIn(t, dir, "init", "-q")
			return []string{"engine/a: its .git is a folder, which ygg did not make"}
		}},
		"changes in a leaf of a leaf": {make: func(t *testing.T, w world) []string {
			dir := w.nested(t)
			w.deliver(t)
			write(t, filepath.Join(dir, "README.md"), "changed\n")
			at := commit(t, dir, "one.txt")
			return []string{"engine/a/libs/deep: 1 commit(s), at refs/heads/main (" + at[:12] + ")", "engine/a/libs/deep: 1 file(s) changed or not in git: README.md"}
		}, lacks: []string{"modules", "engine/a: files in"}},
		"linked working trees": {make: func(t *testing.T, w world) []string {
			w.deliver(t)
			tree := filepath.Join(filepath.Dir(w.project), "beside")
			gitIn(t, w.leaf("engine/a"), "worktree", "add", "-q", "--detach", tree)
			gitIn(t, w.leaf("engine/a"), "-c", "worktree.useRelativePaths=true", "worktree", "add", "-q", "--detach", tree+"-2")
			return []string{"engine/a: 2 linked working tree(s), which ygg does not look into: " + tree + ", " + tree + "-2"}
		}},
		"what git set aside": {make: func(t *testing.T, w world) []string {
			w.deliver(t)
			for path, file := range map[string]string{"engine/a": "rebase-merge/autostash", "engine/b": "rebase-apply/patch", ".": "MERGE_AUTOSTASH"} {
				write(t, filepath.Join(gitIn(t, w.leaf(path), "rev-parse", "--absolute-git-dir"), file), w.base["engine/a"]+"\n")
			}
			const says = ", and ygg does not look into what git set aside for it"
			return []string{"engine/a: a rebase that has not ended (rebase-merge)" + says, "engine/b: a rebase that has not ended (rebase-apply)" + says,
				"the project: a merge that has not ended (MERGE_AUTOSTASH)" + says}
		}},
		"a created repository whose branch was deleted": {make: func(t *testing.T, w world) []string {
			w.create(t, "repos/new")
			commit(t, w.leaf("repos/new"), "one.txt")
			w.deliver(t)
			theirs := filepath.Join(w.project, ".git", "modules", "repos", "new")
			gitIn(t, theirs, "--git-dir="+theirs, "remote", "add", "origin", "https://host.example/new.git")
			gitIn(t, theirs, "--git-dir="+theirs, "update-ref", "-d", branch)
			return []string{"repos/new: 1 commit(s)", "ygg does not know your default branch"}
		}},
		"files that are hidden from git status": {make: func(t *testing.T, w world) []string {
			w.deliver(t)
			dir := w.leaf("engine/a")
			gitIn(t, dir, "update-index", "--skip-worktree", "README.md")
			write(t, filepath.Join(dir, "README.md"), "changed\n")
			gitIn(t, w.place.Dir, "update-index", "--assume-unchanged", "umbrella.yaml")
			return []string{"engine/a: ygg cannot tell: 1 file(s) are hidden from git status: README.md", "the project: ygg cannot tell: 1 file(s) are hidden from git status: umbrella.yaml"}
		}, lacks: []string{"changed or not in git"}},
		"a commit that only a bisect of the operator holds": {make: func(t *testing.T, w world) []string {
			at := commit(t, w.leaf("engine/a"), "one.txt")
			w.deliver(t)
			for _, ref := range []string{"refs/bisect/bad", "refs/stash", "refs/notes/x"} {
				gitIn(t, w.theirs("engine/a"), "update-ref", ref, at)
			}
			gitIn(t, w.theirs("engine/a"), "update-ref", "-d", branch)
			return []string{"engine/a: 1 commit(s)"}
		}},
		"a document on a branch that main then lost": {make: func(t *testing.T, w world) []string {
			at := commit(t, w.place.Dir, "docs/one.md")
			gitIn(t, w.place.Dir, "branch", "keep")
			gitIn(t, w.place.Dir, "rm", "-q", "docs/one.md")
			gitIn(t, w.place.Dir, "commit", "-q", "-m", "drop it")
			w.deliver(t)
			return []string{"the project: 1 commit(s), at refs/heads/keep (" + at[:12] + ")"}
		}, lacks: []string{"refs/heads/main", "HEAD", "documents or pins"}},
		"what lies beside the run's records": {make: func(t *testing.T, w world) []string {
			w.deliver(t)
			write(t, filepath.Join(w.place.Dir, ".gitignore"), "!.factory/\n")
			write(t, filepath.Join(w.place.Dir, ".factory", "notes"), "")
			write(t, filepath.Join(w.place.Dir, ".factory", "locks", "notes"), "")
			return []string{"the project: 3 file(s) changed or not in git: .factory/locks/notes, .factory/notes, .gitignore"}
		}},
		"many files": {make: func(t *testing.T, w world) []string {
			w.deliver(t)
			for _, name := range []string{"a", "b", "c", "d", "e"} {
				write(t, filepath.Join(w.leaf("engine/a"), "new", name), "")
			}
			return []string{"engine/a: 5 file(s) changed or not in git: new/a, new/b, new/c and 2 more"}
		}},
		"documents that no branch can have": {make: func(t *testing.T, w world) []string {
			w.deliver(t)
			gitIn(t, w.place.Dir, "rm", "-q", "--cached", "engine/b")
			gitIn(t, w.place.Dir, "commit", "-q", "-m", "drop engine/b")
			return []string{"the project's documents and pins: ", "engine/b"}
		}},
		"a git folder of the copy that is gone": {make: func(t *testing.T, w world) []string {
			w.deliver(t)
			if err := os.RemoveAll(filepath.Join(w.place.Dir, ".git", "modules", "engine", "a")); err != nil {
				t.Fatal(err)
			}
			return []string{"engine/a: ygg cannot tell"}
		}, lacks: []string{"engine/b"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "engine/a", "engine/b")
			words := c.make(t, w)
			lacks(t, w.stays(t, words...), c.lacks...)
		})
	}
}

// A run that is not done has delivered nothing, and is judged by what its copy holds.
func TestACopyWithUnlandedWork(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		status run.Status
		make   func(t *testing.T, w world)
		words  []string
	}{
		"failed with two commits": {run.StatusFailed, func(t *testing.T, w world) {
			gitIn(t, w.leaf("engine/a"), "checkout", "-q", "-b", "ygg/"+idA)
			commit(t, w.leaf("engine/a"), "one.txt")
			commit(t, w.leaf("engine/a"), "two.txt")
		}, []string{"engine/a: 2 commit(s), at refs/heads/ygg/" + idA}},
		"killed in its first task": {run.StatusRunning, func(t *testing.T, w world) {
			write(t, filepath.Join(w.leaf("engine/a"), "README.md"), "changed\n")
			write(t, filepath.Join(w.leaf("engine/a"), "new", "file"), "")
		}, []string{"engine/a: 2 file(s) changed or not in git"}},
		"killed while it made a repository": {run.StatusRunning, func(t *testing.T, w world) {
			gitIn(t, w.place.Dir, "init", "-q", "repos/new")
			commit(t, w.leaf("repos/new"), "one.txt")
		}, []string{"the project: 1 file(s) changed or not in git"}},
		"a repository that main does not have": {run.StatusStopped, func(t *testing.T, w world) {
			w.create(t, "repos/new")
			write(t, filepath.Join(w.leaf("repos/new"), "new"), "")
			gitIn(t, w.place.Dir, "update-ref", "refs/heads/main", w.place.Copy.Start)
			gitIn(t, w.place.Dir, "read-tree", "HEAD")
		}, []string{"repos/new: 1 commit(s), at refs/heads/main", "repos/new: 1 file(s)"}},
		"stopped with a document": {run.StatusStopped, func(t *testing.T, w world) { commit(t, w.place.Dir, "docs/one.md") },
			[]string{"the project: documents or pins at "}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "engine/a", "engine/b")
			w.status(t, c.status)
			c.make(t, w)
			lacks(t, w.stays(t, c.words...), "not delivered", "engine/b")
		})
	}
}

func TestEverythingFoundIsListed(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "engine/a", "engine/b")
	commit(t, w.place.Dir, "docs/one.md")
	gitIn(t, w.leaf("engine/a"), "update-ref", "refs/ygg/"+idA+"/blocked/a-T001", commit(t, w.leaf("engine/a"), "one.txt"))
	gitIn(t, w.leaf("engine/a"), "update-ref", "refs/ygg/"+idA+"/discarded/1", commit(t, w.leaf("engine/a"), "two.txt"))
	write(t, filepath.Join(w.leaf("engine/b"), "new"), "")
	w.stays(t, "not delivered", "engine/a: 2 commit(s), at refs/heads/main", "/blocked/a-T001", "/discarded/1", "the project: documents or pins",
		"engine/b: 1 file(s)")
}

// The tree of a document and a moved pointer is in no repository yet. The look makes it elsewhere.
func TestTheLookWritesNothingInTheCopy(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "engine/a")
	commit(t, w.leaf("engine/a"), "one.txt")
	gitIn(t, w.place.Dir, "add", "engine/a")
	commit(t, w.place.Dir, "docs/one.md")
	objects := filepath.Join(w.place.Dir, ".git", "objects")
	before := snapshot(t, w.place.Dir)
	for _, dir := range []string{filepath.Dir(objects), objects} {
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	}
	lines, _ := NewProbe().Only(w.place, idA, newLook(1))
	found := strings.Join(lines, "\n")
	for _, dir := range []string{filepath.Dir(objects), objects} {
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(found, "the project: documents or pins at ") || strings.Contains(found, "cannot tell") {
		t.Errorf("the look finds %q", found)
	}
	sameSnap(t, "the copy", snapshot(t, w.place.Dir), before)
}

// What the operator has, or had when the run began, is not the run's to lose.
func TestWhatTheRunDidNotAddDoesNotCount(t *testing.T) {
	t.Parallel()
	branch := "refs/heads/ygg/" + idA
	for name, c := range map[string]struct {
		before func(t *testing.T, project string) // in the operator's project, before the copy is made
		out    []string                           // not checked out
		after  func(t *testing.T, w world)
	}{
		"nothing": {after: func(t *testing.T, w world) { w.deliver(t) }},
		"a run that stopped before it did a thing": {after: func(t *testing.T, w world) { w.status(t, run.StatusStopped) }},
		"a moved pointer alone": {after: func(t *testing.T, w world) {
			commit(t, w.leaf("engine/a"), "one.txt")
			gitIn(t, w.place.Dir, "commit", "-q", "-m", "move", "--", "engine/a")
			w.deliver(t)
		}},
		"a leaf with a history is not checked out": {out: []string{"engine/b"}, after: func(t *testing.T, w world) {
			commit(t, w.leaf("engine/a"), "one.txt")
			w.deliver(t)
		}},
		"a topic branch that is deleted": {before: func(t *testing.T, project string) {
			dir := filepath.Join(project, "engine/a")
			gitIn(t, dir, "checkout", "-q", "-b", "topic")
			commit(t, dir, "topic.txt")
			gitIn(t, dir, "checkout", "-q", "-")
		}, after: func(t *testing.T, w world) {
			w.deliver(t)
			gitIn(t, w.theirs("engine/a"), "branch", "-q", "-D", "topic")
		}},
		"an amended start": {before: func(t *testing.T, project string) { commit(t, project, "plan.md") }, after: func(t *testing.T, w world) {
			commit(t, w.leaf("engine/a"), "one.txt")
			w.deliver(t)
			gitIn(t, w.project, "commit", "-q", "--amend", "-m", "again")
			gitIn(t, w.project, "reflog", "expire", "--expire=now", "--all")
			gitIn(t, w.project, "gc", "-q", "--prune=now")
		}},
		"a kept leaf that is pushed": {out: []string{"engine/b"}, after: func(t *testing.T, w world) {
			at := commit(t, w.leaf("engine/b"), "one.txt")
			w.deliver(t)
			w.record(t, "engine/b", pushed(at))
		}},
		"a pushed leaf whose checkout is gone": {after: func(t *testing.T, w world) {
			at := commit(t, w.leaf("engine/a"), "one.txt")
			w.deliver(t)
			w.record(t, "engine/a", pushed(at))
			if err := os.RemoveAll(filepath.Join(w.project, ".git", "modules", "engine", "a")); err != nil {
				t.Fatal(err)
			}
		}},
		"a pushed umbrella whose branch is deleted": {after: func(t *testing.T, w world) {
			commit(t, w.place.Dir, "docs/one.md")
			w.deliver(t)
			w.record(t, ".", pushed(gitIn(t, w.project, "rev-parse", branch)))
			gitIn(t, w.project, "update-ref", "-d", branch)
		}},
		"a commit in a remote-tracking ref alone": {after: func(t *testing.T, w world) {
			at := commit(t, w.leaf("engine/a"), "one.txt")
			w.deliver(t)
			gitIn(t, w.theirs("engine/a"), "update-ref", "refs/remotes/origin/theirs", at)
			gitIn(t, w.theirs("engine/a"), "update-ref", "-d", branch)
		}},
		"a commit in a tag alone": {after: func(t *testing.T, w world) {
			at := commit(t, w.leaf("engine/a"), "one.txt")
			w.deliver(t)
			gitIn(t, w.theirs("engine/a"), "tag", "-a", "-m", "v1", "v1", at)
			gitIn(t, w.theirs("engine/a"), "update-ref", "-d", branch)
		}},
		"a created repository that got an address since": {after: func(t *testing.T, w world) {
			w.create(t, "repos/new")
			w.deliver(t)
			dir := filepath.Join(w.project, ".git", "modules", "repos", "new")
			gitIn(t, dir, "--git-dir="+dir, "remote", "add", "origin", "https://host.example/new.git")
		}},
		"a created repository that is pushed": {after: func(t *testing.T, w world) {
			w.create(t, "repos/new")
			at := commit(t, w.leaf("repos/new"), "one.txt")
			w.deliver(t)
			w.record(t, "repos/new", pushed(at))
			theirs := filepath.Join(w.project, ".git", "modules", "repos", "new")
			gitIn(t, theirs, "--git-dir="+theirs, "remote", "add", "origin", "https://host.example/new.git")
			gitIn(t, theirs, "--git-dir="+theirs, "update-ref", "-d", branch)
		}},
		"a pointer that moved after a delivery": {after: func(t *testing.T, w world) {
			commit(t, w.place.Dir, "docs/one.md")
			w.deliver(t)
			commit(t, w.leaf("engine/a"), "one.txt")
			gitIn(t, w.place.Dir, "commit", "-q", "-m", "move", "--", "engine/a")
			w.deliver(t)
		}},
		"commits that were merged and built on": {after: func(t *testing.T, w world) {
			commit(t, w.leaf("engine/a"), "one.txt")
			commit(t, w.place.Dir, "docs/one.md")
			w.deliver(t)
			for _, dir := range []string{w.theirs("engine/a"), w.project} {
				gitIn(t, dir, "checkout", "-q", "-B", "work")
				commit(t, dir, "theirs.txt")
				gitIn(t, dir, "merge", "-q", "-m", "take it", "ygg/"+idA)
				commit(t, dir, "after.txt")
				gitIn(t, dir, "update-ref", "-d", branch)
			}
		}},
		"a tag of the operator on a file": {before: func(t *testing.T, project string) {
			dir := filepath.Join(project, "engine/a")
			gitIn(t, dir, "tag", "a-note", gitIn(t, dir, "rev-parse", "HEAD:README.md"))
		}, after: func(t *testing.T, w world) { w.deliver(t) }},
		"the run's records where the project does not ignore them": {before: func(t *testing.T, project string) {
			write(t, filepath.Join(project, ".gitignore"), "!.factory/\n")
			gitIn(t, project, "add", ".gitignore")
			gitIn(t, project, "commit", "-q", "-m", "ignore")
		}, after: func(t *testing.T, w world) { w.deliver(t) }},
		"a file that git ignores": {before: func(t *testing.T, project string) {
			write(t, filepath.Join(project, ".gitignore"), "*.log\n")
			gitIn(t, project, "add", ".gitignore")
			gitIn(t, project, "commit", "-q", "-m", "ignore")
		}, after: func(t *testing.T, w world) {
			w.deliver(t)
			write(t, filepath.Join(w.place.Dir, "x.log"), "")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			work, project := operator(t, []string{"engine/a", "engine/b"}, c.out...)
			for _, l := range []string{"engine/a", "engine/b"} {
				if c.before != nil && !slices.Contains(c.out, l) {
					gitIn(t, filepath.Join(project, l), "checkout", "-q", "-B", "work")
				}
			}
			if c.before != nil {
				c.before(t, project)
			}
			w := copied(t, work, project)
			c.after(t, w)
			w.goes(t, false)
		})
	}
}

// Work that comes about while the containers are swept is seen with the locks held.
func TestLateWorkKeepsTheCopy(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		late func(t *testing.T, w world)
		word string
	}{
		"a commit": {func(t *testing.T, w world) { commit(t, w.leaf("engine/a"), "late.txt") }, "engine/a: 1 commit(s)"},
		"a repository in the folder of a submodule": {func(t *testing.T, w world) {
			gitIn(t, w.leaf("engine/a"), "init", "-q", "libs/deep")
			commit(t, w.leaf("engine/a/libs/deep"), "late.txt")
		}, "engine/a: files in libs/deep"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "engine/a")
			gitIn(t, w.leaf("engine/a"), "update-index", "--add", "--cacheinfo", "160000,"+w.base["engine/a"]+",libs/deep")
			gitIn(t, w.leaf("engine/a"), "commit", "-q", "-m", "a submodule")
			if err := os.MkdirAll(w.leaf("engine/a/libs/deep"), 0o755); err != nil { // empty, as git leaves it: no reason to stay
				t.Fatal(err)
			}
			w.deliver(t)
			ix, probe := index(t, w.ref), NewProbe()
			p, err := Make([]runindex.Ref{w.ref}, w.request(false), probe)
			if err != nil {
				t.Fatal(err)
			}
			ok(t, p.Decisions[0])
			gone, err := Apply(p, ix, probe, func(string) error { c.late(t, w); return nil })
			if err == nil || len(gone) != 0 || !strings.Contains(err.Error(), c.word) ||
				!strings.HasSuffix(err.Error(), "--level forget leaves the folder. Nothing of "+w.place.Dir+" was removed") {
				t.Errorf("removed %q, %v", gone, err)
			}
			if _, err := os.Lstat(w.ref.Dir); err != nil {
				t.Error(err)
			}
		})
	}
}

// A run with no sandbox can write the git folders of its copy. Nothing that they name runs, and nothing there hides a commit.
func TestRemoveIgnoresAHostileCopy(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "engine/a")
	at := commit(t, w.leaf("engine/a"), "one.txt")
	hostile := t.TempDir()
	mark, program := filepath.Join(hostile, "mark"), filepath.Join(hostile, "hooks", "program")
	for _, name := range []string{"program", "post-checkout", "reference-transaction", "post-index-change"} {
		file := filepath.Join(hostile, "hooks", name)
		write(t, file, "#!/bin/sh\necho \"$0\" >>'"+mark+"'\ncat\n")
		if err := os.Chmod(file, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	leafDir, real := w.leaf("engine/a"), filepath.Join(w.place.Dir, ".git", "modules", "engine", "a")
	planted := filepath.Join(hostile, "planted") // a repository in which there is nothing to find
	gitIn(t, hostile, "clone", "-q", "--bare", w.theirs("engine/a"), planted)
	gitIn(t, planted, "config", "core.bare", "false")
	for _, config := range []string{filepath.Join(planted, "config"), filepath.Join(real, "config"), filepath.Join(w.place.Dir, ".git", "config")} {
		for key, value := range map[string]string{"core.fsmonitor": program, "core.sshCommand": program, "core.hooksPath": filepath.Join(hostile, "hooks"),
			"filter.x.clean": program, "filter.x.smudge": program, "filter.x.required": "true", "filter.a.b=c.process": program,
			"diff.external": program, "status.showUntrackedFiles": "no"} {
			gitIn(t, hostile, "config", "--file", config, key, value)
		}
	}
	write(t, filepath.Join(leafDir, ".git"), "gitdir: "+planted+"\n")
	write(t, filepath.Join(leafDir, ".gitattributes"), "* filter=x\n*.md filter=a.b=c\n")
	// Each of the same size as before, so that git must read it, one through each kind of filter.
	readme, err := os.ReadFile(filepath.Join(leafDir, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(leafDir, "README.md"), strings.ToUpper(string(readme)))
	write(t, filepath.Join(leafDir, "one.txt"), "one.TXT\n")
	// The start of the run is given the run's commit as its parent, which would make that commit older than the start.
	write(t, filepath.Join(real, "info", "grafts"), w.base["engine/a"]+" "+at+"\n")
	gitIn(t, real, "--git-dir="+real, "update-ref", "refs/replace/"+at, w.base["engine/a"])

	w.stays(t, "not delivered", "engine/a: 1 commit(s)", at[:12], "engine/a: 3 file(s)")
	if b, err := os.ReadFile(mark); err == nil {
		t.Errorf("a program ran: %s", b)
	}
}
