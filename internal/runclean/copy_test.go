package runclean

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/runindex"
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
		link(t, outside, filepath.Join(a.Dir, "..", "..", "..", "out"))
		_, b := addCopy(t, work, idB)
		ix, probe := index(t, a, b), newProbe()
		before := snapshot(t, work)

		req := Request{Dirs: []string{a.Dir}, Level: level, Work: work}
		refused(t, one(t, []runindex.Ref{a, b}, req, probe), root, "--discard-unpushed", "--level forget")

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

// A removal that stops halfway says so, and the index keeps the run: its records may be what went.
func TestACopyThatGoesInPart(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root removes any file")
	}
	work := t.TempDir()
	root, a := addCopy(t, work, idA)
	stuck := filepath.Join(root, "studio", "node_modules")
	write(t, filepath.Join(stuck, "x"), "")
	if err := os.Chmod(stuck, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(stuck, 0o700) })
	ix, probe := index(t, a), newProbe()
	p, err := Make([]runindex.Ref{a}, Request{Dirs: []string{a.Dir}, Level: Run, Work: work, DiscardUnpushed: true}, probe)
	if err != nil {
		t.Fatal(err)
	}
	gone, err := Apply(p, ix, probe, func(string) error { return os.RemoveAll(filepath.Join(a.Dir, "outputs")) })
	if err == nil || gone != nil {
		t.Fatalf("removed %q, %v", gone, err)
	}
	refused(t, Decision{Refused: true, Reason: err.Error()}, filepath.Join(root, "studio"), "podman unshare rm -rf")
	if got := dirsOf(t, ix); !slices.Equal(got, []string{a.Dir}) {
		t.Errorf("the index holds %q", got)
	}
	if _, err := os.Stat(filepath.Join(root, runcopy.File)); err != nil {
		t.Errorf("copy.json did not stay to say what is left: %v", err)
	}
}
