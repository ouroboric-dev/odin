package runclean

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runindex"
)

func mustMake(t *testing.T, all []runindex.Ref, req Request, probe Probe) *Plan {
	t.Helper()
	p, err := Make(all, req, probe)
	if err != nil {
		t.Fatal(err)
	}
	if p.Blocked() {
		t.Fatalf("plan blocked: %+v", p.Decisions)
	}
	return p
}

// Each level removes what the plan said, and the index loses the lines of what went.
func TestApplyRemovesWhatThePlanSaid(t *testing.T) {
	t.Parallel()
	t.Run("forget", func(t *testing.T) {
		t.Parallel()
		project := work(t, "w")
		a, b := addRun(t, project, idA, true), addRun(t, project, idB, true)
		ix := index(t, a, b)
		before := snapshot(t, filepath.Dir(project))
		var doc doctor
		removed, err := Apply(mustMake(t, []runindex.Ref{a, b}, Request{IDs: []string{idA}, Level: Forget}, newProbe()), ix, newProbe(), doc.run)
		if err != nil || !slices.Equal(removed, []string{a.Dir}) {
			t.Fatalf("Apply: %v, %v", removed, err)
		}
		sameSnap(t, "forget", snapshot(t, filepath.Dir(project)), before)
		if got := dirsOf(t, ix); !slices.Equal(got, []string{b.Dir}) {
			t.Errorf("index %v, want only %s", got, b.Dir)
		}
		if len(doc.calls) != 0 {
			t.Errorf("forget called the doctor: %v", doc.calls)
		}
	})
	t.Run("run", func(t *testing.T) {
		t.Parallel()
		project := work(t, "w")
		a, b := addRun(t, project, idA, true), addRun(t, project, idB, true)
		ix := index(t, a, b)
		before := snapshot(t, filepath.Dir(project))
		var doc doctor
		removed, err := Apply(mustMake(t, []runindex.Ref{a, b}, Request{IDs: []string{idA}, Level: Run}, newProbe()), ix, newProbe(), doc.run)
		if err != nil || !slices.Equal(removed, []string{a.Dir}) {
			t.Fatalf("Apply: %v, %v", removed, err)
		}
		sameSnap(t, "run", snapshot(t, filepath.Dir(project)), without(before, a.Dir))
		if got := dirsOf(t, ix); !slices.Equal(got, []string{b.Dir}) {
			t.Errorf("index %v, want only %s", got, b.Dir)
		}
		if !slices.Equal(doc.calls, []string{project}) {
			t.Errorf("doctor calls %v, want %s once", doc.calls, project)
		}
	})
	t.Run("clone", func(t *testing.T) {
		t.Parallel()
		project := work(t, "w")
		w := filepath.Dir(project)
		a, b := addRun(t, project, idA, true), addRun(t, project, idB, true)
		ix := index(t, a, b)
		before := snapshot(t, filepath.Dir(w))
		var doc doctor
		removed, err := Apply(mustMake(t, []runindex.Ref{a, b}, Request{IDs: []string{idA, idB}, Level: Clone}, newProbe()), ix, newProbe(), doc.run)
		if err != nil || !slices.Equal(removed, []string{a.Dir, b.Dir}) {
			t.Fatalf("Apply: %v, %v", removed, err)
		}
		sameSnap(t, "clone", snapshot(t, filepath.Dir(w)), without(before, w))
		if got := dirsOf(t, ix); len(got) != 0 {
			t.Errorf("index still holds %v", got)
		}
		if !slices.Equal(doc.calls, []string{project}) {
			t.Errorf("doctor calls %v, want %s once", doc.calls, project)
		}
	})
	t.Run("clone in a work folder that holds more", func(t *testing.T) {
		t.Parallel()
		project := work(t, "w")
		w := filepath.Dir(project)
		write(t, filepath.Join(w, "notes.txt"), "mine")
		a := addRun(t, project, idA, true)
		ix := index(t, a)
		before := snapshot(t, w)
		var doc doctor
		if _, err := Apply(mustMake(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Clone}, newProbe()), ix, newProbe(), doc.run); err != nil {
			t.Fatal(err)
		}
		sameSnap(t, "clone, work stays", snapshot(t, w), without(before, project))
	})
	t.Run("skip refused", func(t *testing.T) {
		t.Parallel()
		project := work(t, "w")
		a, b := addRun(t, project, idA, true), addRun(t, project, idB, true)
		ix := index(t, a, b)
		probe := newProbe()
		probe.running[b.Dir] = true
		before := snapshot(t, filepath.Dir(project))
		p, err := Make([]runindex.Ref{a, b}, Request{IDs: []string{idA, idB}, Level: Run, SkipRefused: true}, probe)
		if err != nil {
			t.Fatal(err)
		}
		var doc doctor
		removed, err := Apply(p, ix, probe, doc.run)
		if err != nil || !slices.Equal(removed, []string{a.Dir}) {
			t.Fatalf("Apply: %v, %v", removed, err)
		}
		sameSnap(t, "skip refused", snapshot(t, filepath.Dir(project)), without(before, a.Dir))
	})
}

// A blocked plan changes nothing.
func TestApplyRefusesABlockedPlan(t *testing.T) {
	t.Parallel()
	project := work(t, "w")
	a, b := addRun(t, project, idA, true), addRun(t, project, idB, true)
	ix := index(t, a, b)
	probe := newProbe()
	probe.running[b.Dir] = true
	p, err := Make([]runindex.Ref{a, b}, Request{IDs: []string{idA, idB}, Level: Run}, probe)
	if err != nil || !p.Blocked() {
		t.Fatalf("plan %+v, %v; want blocked", p, err)
	}
	before := snapshot(t, filepath.Dir(project))
	var doc doctor
	if removed, err := Apply(p, ix, probe, doc.run); err == nil || len(removed) != 0 {
		t.Errorf("Apply of a blocked plan: %v, %v", removed, err)
	}
	sameSnap(t, "blocked", snapshot(t, filepath.Dir(project)), before)
	if got := dirsOf(t, ix); len(got) != 2 {
		t.Errorf("index %v", got)
	}
}

// A run that starts again between the plan and the apply is not removed, and nothing else is either.
func TestApplyLocksAgain(t *testing.T) {
	t.Parallel()
	for _, lvl := range levels {
		project := work(t, "w")
		a, b := addRun(t, project, idA, true), addRun(t, project, idB, true)
		ix := index(t, a, b)
		probe := newProbe()
		p := mustMake(t, []runindex.Ref{a, b}, Request{IDs: []string{idA, idB}, Level: lvl}, probe)
		probe.running[b.Dir] = true // a resume starts
		before := snapshot(t, filepath.Dir(filepath.Dir(project)))
		var doc doctor
		removed, err := Apply(p, ix, probe, doc.run)
		if err == nil || !strings.Contains(err.Error(), idB) || len(removed) != 0 {
			t.Errorf("%v: Apply = %v, %v; want an error naming %s and nothing removed", lvl, removed, err, idB)
		}
		sameSnap(t, lvl.String(), snapshot(t, filepath.Dir(filepath.Dir(project))), before)
		if got := dirsOf(t, ix); len(got) != 2 {
			t.Errorf("%v: index %v, want both runs", lvl, got)
		}
		if len(doc.calls) != 0 {
			t.Errorf("%v: doctor called %v", lvl, doc.calls)
		}
	}
}

// Apply takes no folder the index does not hold now: a second clean of the same run finds it gone.
func TestApplyReadsTheIndexAgain(t *testing.T) {
	t.Parallel()
	project := work(t, "w")
	a := addRun(t, project, idA, true)
	ix := index(t, a)
	p := mustMake(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Run}, newProbe())
	if err := ix.RemoveDirs([]string{a.Dir}); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, project)
	var doc doctor
	if removed, err := Apply(p, ix, newProbe(), doc.run); err == nil || len(removed) != 0 {
		t.Errorf("Apply of a run the index no longer holds: %v, %v", removed, err)
	}
	sameSnap(t, "gone from the index", snapshot(t, project), before)
}

// A symlink on the way to what would go, or in the place of a record of the run, is refused; one further down goes as a
// link (TestLinksGoAsLinks). None is followed: its target stays.
func TestSymlinkIsNeverFollowed(t *testing.T) {
	t.Parallel()
	outside := t.TempDir()
	write(t, filepath.Join(outside, "keep.txt"), "precious")
	keep := snapshot(t, outside)

	t.Run("in the run folder", func(t *testing.T) {
		t.Parallel()
		project := work(t, "w")
		a := addRun(t, project, idA, true)
		if err := os.Symlink(outside, filepath.Join(a.Dir, "outputs", "link")); err != nil {
			t.Fatal(err)
		}
		for _, lvl := range []Level{Run, Clone} {
			ok(t, one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: lvl}, newProbe()))
		}
		ok(t, one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Forget}, newProbe()))
	})
	t.Run("in the clone", func(t *testing.T) {
		t.Parallel()
		project := work(t, "w")
		a := addRun(t, project, idA, true)
		if err := os.Symlink(outside, filepath.Join(project, "node_modules")); err != nil {
			t.Fatal(err)
		}
		ok(t, one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Clone}, newProbe()))
		ok(t, one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Run}, newProbe()))
	})
	t.Run("a symlinked project", func(t *testing.T) {
		t.Parallel()
		real := work(t, "real")
		addRun(t, real, idA, true)
		w := filepath.Join(t.TempDir(), "w")
		if err := os.MkdirAll(w, 0o755); err != nil {
			t.Fatal(err)
		}
		project := filepath.Join(w, "project")
		if err := os.Symlink(real, project); err != nil {
			t.Fatal(err)
		}
		ref := runindex.Ref{Run: idA, Workspace: "es", Dir: filepath.Join(project, ".factory", "runs", idA), Disposable: true}
		before := snapshot(t, filepath.Dir(real))
		for _, lvl := range []Level{Run, Clone} {
			refused(t, one(t, []runindex.Ref{ref}, Request{IDs: []string{idA}, Level: lvl}, newProbe()), "symlink", project)
		}
		sameSnap(t, "the project's target", snapshot(t, filepath.Dir(real)), before)
	})
	t.Run("a symlinked .factory", func(t *testing.T) {
		t.Parallel()
		real := work(t, "real")
		addRun(t, real, idA, true)
		project := work(t, "w")
		if err := os.Symlink(filepath.Join(real, ".factory"), filepath.Join(project, ".factory")); err != nil {
			t.Fatal(err)
		}
		ref := runindex.Ref{Run: idA, Workspace: "es", Dir: filepath.Join(project, ".factory", "runs", idA), Disposable: true}
		refused(t, one(t, []runindex.Ref{ref}, Request{IDs: []string{idA}, Level: Run}, newProbe()), "symlink")
	})
	t.Run("planted after the plan", func(t *testing.T) {
		t.Parallel()
		project := work(t, "w")
		a := addRun(t, project, idA, true)
		ix := index(t, a)
		p := mustMake(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Run}, newProbe())
		if err := os.Symlink(outside, filepath.Join(a.Dir, "link")); err != nil {
			t.Fatal(err)
		}
		before := snapshot(t, project)
		var doc doctor
		if removed, err := Apply(p, ix, newProbe(), doc.run); err == nil || !strings.Contains(err.Error(), "symlink") || len(removed) != 0 {
			t.Errorf("Apply: %v, %v; want a symlink refused", removed, err)
		}
		sameSnap(t, "planted", snapshot(t, project), before)
	})
	sameSnap(t, "the link's target", snapshot(t, outside), keep)
}

// readOnly makes dir a folder nothing can be removed from, until the test ends.
func readOnly(t *testing.T, dir string) {
	t.Helper()
	st, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, st.Mode().Perm()&^0o222); err != nil { // no write bit
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, st.Mode().Perm()) })
}

// A delete that fails half-way leaves the index holding the lines of what is still on disk.
func TestApplyKeepsTheIndexTrue(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root removes from a folder it cannot write")
	}
	t.Run("a run folder that does not go", func(t *testing.T) {
		t.Parallel()
		p1, p2 := work(t, "w1"), work(t, "w2")
		a, b := addRun(t, p1, idA, true), addRun(t, p2, idB, true)
		ix := index(t, a, b)
		plan := mustMake(t, []runindex.Ref{a, b}, Request{IDs: []string{idA, idB}, Level: Run}, newProbe())
		removed, err := Apply(plan, ix, newProbe(), func(p string) error {
			if p == p2 {
				readOnly(t, filepath.Dir(b.Dir))
			}
			return nil
		})
		if err == nil || !slices.Equal(removed, []string{a.Dir}) {
			t.Fatalf("Apply = %v, %v; want %s removed and an error", removed, err, a.Dir)
		}
		if !strings.Contains(err.Error(), filepath.Dir(b.Dir)) || !strings.Contains(err.Error(), "nothing of "+p2+" removed") {
			t.Errorf("error %q does not name the folder in the way", err)
		}
		if err := removeRun(p2, idB); err == nil || !strings.Contains(err.Error(), "podman unshare rm -rf '"+b.Dir+"'") || !strings.Contains(err.Error(), "container") {
			t.Errorf("error %q does not name the way out", err)
		}
		if _, err := os.Lstat(b.Dir); err != nil {
			t.Errorf("%s: %v", b.Dir, err)
		}
		if got := dirsOf(t, ix); !slices.Equal(got, []string{b.Dir}) {
			t.Errorf("index %v, want %s", got, b.Dir)
		}
	})
	t.Run("a doctor that fails", func(t *testing.T) {
		t.Parallel()
		p1, p2 := work(t, "w1"), work(t, "w2")
		a, b := addRun(t, p1, idA, true), addRun(t, p2, idB, true)
		ix := index(t, a, b)
		plan := mustMake(t, []runindex.Ref{a, b}, Request{IDs: []string{idA, idB}, Level: Clone}, newProbe())
		before := snapshot(t, filepath.Dir(p2))
		doc := doctor{fail: map[string]bool{p2: true}}
		removed, err := Apply(plan, ix, newProbe(), doc.run)
		if err == nil || !slices.Equal(removed, []string{a.Dir}) {
			t.Fatalf("Apply = %v, %v; want %s removed and an error", removed, err, a.Dir)
		}
		sameSnap(t, "the clone whose containers may still hold it", snapshot(t, filepath.Dir(p2)), before)
		if got := dirsOf(t, ix); !slices.Equal(got, []string{b.Dir}) {
			t.Errorf("index %v, want %s", got, b.Dir)
		}
	})
	t.Run("a clone that does not go", func(t *testing.T) {
		t.Parallel()
		project := work(t, "w")
		w := filepath.Dir(project)
		a := addRun(t, project, idA, true)
		ix := index(t, a)
		plan := mustMake(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Clone}, newProbe())
		probe := newProbe()
		probe.mounts = func() ([]string, error) { // the last look before the clone goes, and after its run went
			if _, err := os.Lstat(a.Dir); err != nil {
				readOnly(t, w)
			}
			return nil, nil
		}
		var doc doctor
		removed, err := Apply(plan, ix, probe, doc.run)
		if err == nil || !slices.Equal(removed, []string{a.Dir}) {
			t.Fatalf("Apply = %v, %v; want the run removed and an error", removed, err)
		}
		if !strings.Contains(err.Error(), "podman unshare rm -rf '"+project+"'") || !strings.Contains(err.Error(), "container") {
			t.Errorf("error %q does not name the way out", err)
		}
		if got := dirsOf(t, ix); len(got) != 0 {
			t.Errorf("index %v, want the removed run gone", got)
		}
	})
}

// Before the clone goes, Apply looks again: a run that appeared in it since the plan keeps it.
func TestApplyLooksAtTheCloneAgain(t *testing.T) {
	t.Parallel()
	project := work(t, "w")
	a := addRun(t, project, idA, true)
	ix := index(t, a)
	plan := mustMake(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Clone}, newProbe())
	c := addRun(t, project, idC, true)
	var doc doctor
	removed, err := Apply(plan, ix, newProbe(), doc.run)
	if err == nil || !strings.Contains(err.Error(), idC) || len(removed) != 0 {
		t.Fatalf("Apply = %v, %v; want an error naming %s and nothing removed", removed, err, idC)
	}
	if _, err := os.Lstat(c.Dir); err != nil {
		t.Errorf("the new run went: %v", err)
	}
}

// The doctor finds a run's containers through its folder and skips a run whose lock is held: Apply calls it once a
// project, before it takes a lock or removes anything.
func TestDoctorRunsBeforeAnythingGoes(t *testing.T) {
	t.Parallel()
	for _, lvl := range []Level{Run, Clone} {
		project := work(t, "w")
		a, b := addRun(t, project, idA, true), addRun(t, project, idB, true)
		ix := index(t, a, b)
		calls := 0
		doc := func(p string) error {
			calls++
			if p != project {
				t.Errorf("%v: doctor of %s, want %s", lvl, p, project)
			}
			for _, r := range []runindex.Ref{a, b} {
				if _, err := os.Stat(filepath.Join(r.Dir, "run.json")); err != nil {
					t.Errorf("%v: when the doctor runs, %s: %v", lvl, r.Dir, err)
				}
				if held, known := lock.HeldOrUnknown(filepath.Join(r.Dir, "lock")); held || !known {
					t.Errorf("%v: the lock of %s is held when the doctor runs", lvl, r.Run)
				}
			}
			if held, known := lock.HeldOrUnknown(run.RunsLock(project)); held || !known {
				t.Errorf("%v: the project's runs lock is held when the doctor runs", lvl)
			}
			return nil
		}
		if _, err := Apply(mustMake(t, []runindex.Ref{a, b}, Request{IDs: []string{idA, idB}, Level: lvl}, newProbe()), ix, newProbe(), doc); err != nil {
			t.Fatalf("%v: %v", lvl, err)
		}
		if calls != 1 {
			t.Errorf("%v: %d doctor calls, want 1", lvl, calls)
		}
	}
}

// Apply holds each run's lock while it removes or forgets the run, and at level clone the project's runs lock too: a
// lock another process holds refuses it with nothing removed. A sibling that advances (it holds the runs lock) keeps
// no stopped run of the project at levels forget and run, whose folders it never touches. A resume that starts while
// Apply works finds the run, and at level clone the project, in use.
func TestApplyTakesTheLocks(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		held   string
		level  Level
		refuse bool
	}{
		{"run", Forget, true}, {"run", Run, true}, {"run", Clone, true},
		{"project", Forget, false}, {"project", Run, false}, {"project", Clone, true},
	} {
		name := fmt.Sprintf("%s lock held, level %v", c.held, c.level)
		project := work(t, "w")
		a, b := addRun(t, project, idA, true), addRun(t, project, idB, true)
		ix := index(t, a, b)
		p := mustMake(t, []runindex.Ref{a, b}, Request{IDs: []string{idA, idB}, Level: c.level}, newProbe())
		path := filepath.Join(b.Dir, "lock")
		if c.held == "project" {
			path = run.RunsLock(project)
		}
		release, err := lock.Take(path)
		if err != nil {
			t.Fatal(err)
		}
		before := snapshot(t, filepath.Dir(project))
		var doc doctor
		removed, err := Apply(p, ix, newProbe(), doc.run)
		release()
		if !c.refuse {
			if err != nil || len(removed) != 2 {
				t.Errorf("%s: Apply = %v, %v; want both runs gone", name, removed, err)
			}
			continue
		}
		if err == nil || len(removed) != 0 {
			t.Errorf("%s: Apply = %v, %v; want an error and nothing removed", name, removed, err)
		}
		sameSnap(t, name, without(snapshot(t, filepath.Dir(project)), filepath.Join(a.Dir, "lock")), without(before, filepath.Join(a.Dir, "lock")))
		if got := dirsOf(t, ix); len(got) != 2 {
			t.Errorf("%s: index %v", name, got)
		}
	}

	project := work(t, "w")
	a := addRun(t, project, idA, true)
	ix := index(t, a)
	probe := newProbe()
	p := mustMake(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Clone}, probe)
	var runErr, projectErr error
	probe.onLanded = func(dir string) { // a resume starts while Apply looks at the run again
		if release, err := run.Lock(dir); err == nil {
			release()
		} else {
			runErr = err
		}
		if release, err := lock.Take(run.RunsLock(project)); err == nil {
			release()
		} else {
			projectErr = err
		}
	}
	var doc doctor
	if _, err := Apply(p, ix, probe, doc.run); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(runErr, run.ErrInUse) || !errors.Is(projectErr, lock.ErrHeld) {
		t.Errorf("a resume during Apply: run lock %v, project lock %v; want both in use", runErr, projectErr)
	}
}

// Apply looks at unpushed work again, with the locks held: a commit landed since the plan keeps the run.
func TestApplyChecksUnpushedAgain(t *testing.T) {
	t.Parallel()
	for _, discard := range []bool{false, true} {
		project := work(t, "w")
		a := addRun(t, project, idA, true)
		ix := index(t, a)
		probe := newProbe()
		p := mustMake(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Run, DiscardUnpushed: discard}, probe)
		probe.landed[a.Dir] = []Landed{{Leaf: "repos/app", Commit: commit1}}
		before := snapshot(t, project)
		var doc doctor
		removed, err := Apply(p, ix, probe, doc.run)
		if discard {
			if err != nil || len(removed) != 1 {
				t.Errorf("discard: Apply = %v, %v; want it removed", removed, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), "--discard-unpushed") || len(removed) != 0 {
			t.Errorf("Apply = %v, %v; want unpushed work refused and nothing removed", removed, err)
		}
		sameSnap(t, "unpushed", snapshot(t, project), before)
	}
}

// Apply takes only a plan Make made: one built by hand skips no rule.
func TestApplyRefusesAPlanItDidNotMake(t *testing.T) {
	t.Parallel()
	project := work(t, "w")
	a := addRun(t, project, idA, false)
	ix := index(t, a)
	before := snapshot(t, filepath.Dir(project))
	p := &Plan{Decisions: []Decision{{Run: idA, Dir: a.Dir, Project: project, Level: Run}}}
	var doc doctor
	if removed, err := Apply(p, ix, newProbe(), doc.run); err == nil || len(removed) != 0 {
		t.Errorf("Apply of a hand-made plan: %v, %v", removed, err)
	}
	sameSnap(t, "hand-made plan", snapshot(t, filepath.Dir(project)), before)
	if len(doc.calls) != 0 {
		t.Errorf("doctor called: %v", doc.calls)
	}
}

// The removal of a run folder opens each folder on the way and never goes through one swapped for a symlink, even
// one that points inside the project.
func TestRemovalNeverGoesThroughASwappedFolder(t *testing.T) {
	t.Parallel()
	for _, swapped := range []string{".factory", filepath.Join(".factory", "runs")} {
		project := work(t, "w")
		addRun(t, project, idA, true)
		other := filepath.Join(project, "elsewhere")
		addRun(t, other, idA, true)
		link := filepath.Join(project, swapped)
		target, err := filepath.Rel(filepath.Dir(link), filepath.Join(other, swapped)) // relative: os.Root follows it
		if err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(link); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		before := snapshot(t, other)
		if err := removeRun(project, idA); err == nil {
			t.Errorf("%s swapped: removeRun went through it", swapped)
		}
		sameSnap(t, swapped+" swapped", snapshot(t, other), before)
	}
}

// A run that a resume moved between the doctor and the locks (its run.json changed) may have left containers the
// doctor did not see: Apply refuses its project.
func TestApplyRefusesARunThatMoved(t *testing.T) {
	t.Parallel()
	for _, lvl := range []Level{Run, Clone} {
		project := work(t, "w")
		a := addRun(t, project, idA, true)
		ix := index(t, a)
		p := mustMake(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: lvl}, newProbe())
		var before map[string]string
		doc := func(string) error { // a resume starts and is killed while the doctor runs
			write(t, filepath.Join(a.Dir, "run.json"), `{"schema":"ygg.run/v3","id":"`+idA+`","status":"running","position":3}`)
			before = snapshot(t, filepath.Dir(project))
			return nil
		}
		removed, err := Apply(p, ix, newProbe(), doc)
		if err == nil || !strings.Contains(err.Error(), "moved") || len(removed) != 0 {
			t.Errorf("%v: Apply = %v, %v; want the moved run refused and nothing removed", lvl, removed, err)
		}
		sameSnap(t, lvl.String(), without(snapshot(t, filepath.Dir(project)), filepath.Join(a.Dir, "lock")), without(before, filepath.Join(a.Dir, "lock")))
	}
}

// A run folder another clean removed after the plan stays gone: taking its lock makes no stub of it.
func TestApplyMakesNoStubOfAGoneRun(t *testing.T) {
	t.Parallel()
	for _, lvl := range levels {
		project := work(t, "w")
		a := addRun(t, project, idA, true)
		ix := index(t, a)
		p := mustMake(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: lvl}, newProbe())
		probe := newProbe()
		gone := func() {
			if err := os.RemoveAll(a.Dir); err != nil {
				t.Fatal(err)
			}
		}
		doc := func(string) error { gone(); return nil }
		if lvl == Forget { // forget calls no doctor: the folder goes before Apply
			gone()
		}
		_, err := Apply(p, ix, probe, doc)
		if lvl != Forget && err == nil {
			t.Errorf("%v: Apply of a run whose folder went: no error", lvl)
		}
		if _, err := os.Lstat(a.Dir); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%v: %s is back: %v", lvl, a.Dir, err)
		}
	}
}

// A symlink planted at a run's lock after the plan is refused, and its target is never created.
func TestASymlinkedLockIsRefused(t *testing.T) {
	t.Parallel()
	for _, lvl := range levels {
		project := work(t, "w")
		a := addRun(t, project, idA, true)
		ix := index(t, a)
		target := filepath.Join(t.TempDir(), "made-by-the-lock")
		plant := func() {
			if err := os.Remove(filepath.Join(a.Dir, "lock")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, filepath.Join(a.Dir, "lock")); err != nil {
				t.Fatal(err)
			}
		}
		p := mustMake(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: lvl}, newProbe())
		probe := newProbe()
		if lvl == Forget {
			probe.onRunning = func(dir string) { // between Apply's first look and the lock
				if dir == a.Dir {
					probe.onRunning = nil
					plant()
				}
			}
		}
		doc := func(string) error { plant(); return nil }
		removed, err := Apply(p, ix, probe, doc)
		if _, err := os.Lstat(target); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%v: the lock's target was made: %v", lvl, err)
		}
		if lvl == Forget { // forget removes no folder: a lock it cannot take is nothing to lock
			if err != nil || len(removed) != 1 || len(dirsOf(t, ix)) != 0 {
				t.Errorf("forget: Apply = %v, %v, index %v; want the lines gone", removed, err, dirsOf(t, ix))
			}
			continue
		}
		if err == nil || len(removed) != 0 {
			t.Errorf("%v: Apply = %v, %v; want the symlinked lock refused", lvl, removed, err)
		}
		if got := dirsOf(t, ix); len(got) != 1 {
			t.Errorf("%v: index %v", lvl, got)
		}
	}
}

// Level forget takes the lines of a run whose folder is a symlink, or no folder, and touches nothing at the link's
// target; levels run and clone refuse it (TestSymlinkIsNeverFollowed).
func TestForgetARunFolderThatIsNoFolder(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"symlink", "file"} {
		project := work(t, "w")
		a := addRun(t, project, idA, true)
		elsewhere := filepath.Join(t.TempDir(), "elsewhere")
		addRun(t, elsewhere, idA, true)
		if err := os.Remove(filepath.Join(run.Dir(elsewhere, idA), "lock")); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(a.Dir); err != nil {
			t.Fatal(err)
		}
		if kind == "symlink" {
			if err := os.Symlink(run.Dir(elsewhere, idA), a.Dir); err != nil {
				t.Fatal(err)
			}
		} else {
			write(t, a.Dir, "not a folder")
		}
		ix := index(t, a)
		before := snapshot(t, filepath.Dir(elsewhere))
		beforeProject := snapshot(t, project)
		removed, err := Apply(mustMake(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Forget}, newProbe()), ix, newProbe(), nil)
		if err != nil || !slices.Equal(removed, []string{a.Dir}) || len(dirsOf(t, ix)) != 0 {
			t.Errorf("%s: Apply = %v, %v, index %v; want the lines gone", kind, removed, err, dirsOf(t, ix))
		}
		sameSnap(t, kind+": the link's target", snapshot(t, filepath.Dir(elsewhere)), before)
		sameSnap(t, kind+": the project", snapshot(t, project), beforeProject)
	}
}

// A project where no lock was ever taken (no <run>/lock, no .factory/locks) is cleaned at every level; level forget
// makes no lock file in the folder it keeps.
func TestApplyWithNoLockFiles(t *testing.T) {
	t.Parallel()
	for _, lvl := range levels {
		project := work(t, "w")
		a, b := addRun(t, project, idA, true), addRun(t, project, idB, true)
		for _, p := range []string{filepath.Join(a.Dir, "lock"), filepath.Join(b.Dir, "lock"), filepath.Dir(run.RunsLock(project))} {
			if err := os.RemoveAll(p); err != nil {
				t.Fatal(err)
			}
		}
		ix := index(t, a, b)
		before := snapshot(t, filepath.Dir(project))
		var doc doctor
		removed, err := Apply(mustMake(t, []runindex.Ref{a, b}, Request{IDs: []string{idA, idB}, Level: lvl}, newProbe()), ix, newProbe(), doc.run)
		if err != nil || len(removed) != 2 || len(dirsOf(t, ix)) != 0 {
			t.Errorf("%v: Apply = %v, %v, index %v; want both gone", lvl, removed, err, dirsOf(t, ix))
		}
		after := snapshot(t, filepath.Dir(filepath.Dir(project)))
		switch lvl {
		case Forget:
			sameSnap(t, "forget", snapshot(t, filepath.Dir(project)), before)
		case Run:
			sameSnap(t, "run", snapshot(t, filepath.Dir(project)), without(before, a.Dir, b.Dir))
		case Clone:
			if _, ok := after[filepath.Dir(project)]; ok {
				t.Errorf("clone: %s is still there", filepath.Dir(project))
			}
		}
	}
}

// takeLock is the flock of ygg's own locks: it excludes lock.Take on the same file, and makes no folder.
func TestTakeLock(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "lock")
	if _, err := takeLock(path, false); !errors.Is(err, errNoLock) {
		t.Errorf("takeLock of a missing lock, not to create: %v, want errNoLock", err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("takeLock not to create made the file: %v", err)
	}
	release, err := takeLock(path, true)
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "by-lock-take")
	r0, err := lock.Take(other)
	if err != nil {
		t.Fatal(err)
	}
	r0()
	mine, _ := os.Stat(path)
	theirs, _ := os.Stat(other)
	if mine.Mode().Perm() != theirs.Mode().Perm() {
		t.Errorf("takeLock made the lock %v, lock.Take makes %v", mine.Mode().Perm(), theirs.Mode().Perm())
	}
	if _, err := lock.Take(path); !errors.Is(err, lock.ErrHeld) {
		t.Errorf("lock.Take while takeLock holds it: %v, want ErrHeld", err)
	}
	if _, err := takeLock(path, true); !errors.Is(err, lock.ErrHeld) {
		t.Errorf("takeLock twice: %v, want ErrHeld", err)
	}
	release()
	r, err := lock.Take(path)
	if err != nil {
		t.Fatalf("lock.Take after release: %v", err)
	}
	if _, err := takeLock(path, true); !errors.Is(err, lock.ErrHeld) {
		t.Errorf("takeLock while lock.Take holds it: %v, want ErrHeld", err)
	}
	r()
	missing := filepath.Join(dir, "gone", "lock")
	if _, err := takeLock(missing, true); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("takeLock in a missing folder: %v, want not exist", err)
	}
	if _, err := os.Lstat(filepath.Dir(missing)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("takeLock made the folder: %v", err)
	}
}

// While ygg run clean holds a lock, the lock file names its process, as lock.Take's does; a lock that takeLock does not
// get keeps the file as it was.
func TestTakeLockNamesItsHolder(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "lock")
	const longer = "4194304 18446744073709551615\nan earlier holder's\n"
	write(t, path, longer)
	held, err := lock.Take(path)
	if err != nil {
		t.Fatal(err)
	}
	write(t, path, longer)
	if _, err := takeLock(path, true); !errors.Is(err, lock.ErrHeld) {
		t.Fatalf("takeLock of a held lock: %v, want ErrHeld", err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != longer {
		t.Errorf("takeLock of a held lock left %q, %v; want it unchanged", b, err)
	}
	held()
	want := myEntry(t)
	for _, create := range []bool{true, false} {
		release, err := takeLock(path, create)
		if err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(path); err != nil || string(b) != want {
			t.Errorf("while takeLock holds the lock the file holds %q, %v; want %q", b, err, want)
		}
		release()
		write(t, path, longer)
	}
}

func TestShellQuote(t *testing.T) {
	t.Parallel()
	if got, want := shellQuote("/w/it's here"), `'/w/it'\''s here'`; got != want {
		t.Errorf("shellQuote = %s, want %s", got, want)
	}
}

// Apply looks again at what the sweep could reach: a twin of a run of the project that the index took after the plan
// (an experiment's cell made since), or a lock that can no longer be read, removes nothing and calls no doctor; a plan
// of --no-containers is not held by the twin.
func TestApplyLooksAgainAtTheSweep(t *testing.T) {
	t.Parallel()
	for _, no := range []bool{false, true} {
		p1, p2 := work(t, "cell-a"), work(t, "cell-b")
		a1 := addRun(t, p1, idA, true)
		ix := index(t, a1)
		plan := mustMake(t, []runindex.Ref{a1}, Request{Dirs: []string{a1.Dir}, Level: Run, NoContainers: no}, newProbe())
		a2 := addRun(t, p2, idA, true)
		if err := ix.Append(runindex.Line{Event: runindex.EventStart, Run: idA, Workspace: "lab", Dir: a2.Dir}); err != nil {
			t.Fatal(err)
		}
		before := snapshot(t, filepath.Dir(p1))
		var doc doctor
		removed, err := Apply(plan, ix, newProbe(), doc.run)
		if no {
			if err != nil || len(removed) != 1 {
				t.Errorf("--no-containers: Apply %v, %v; want the run removed", removed, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), "same run id") || len(removed) != 0 || len(doc.calls) != 0 {
			t.Errorf("a twin since the plan: Apply %v, %v, doctor %v; want refused, nothing removed", removed, err, doc.calls)
		}
		sameSnap(t, "a twin since the plan", snapshot(t, filepath.Dir(p1)), before)
	}

	project := work(t, "w")
	a := addRun(t, project, idA, true)
	ix := index(t, a)
	plan := mustMake(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Run, NoContainers: true}, newProbe())
	probe := newProbe()
	probe.unknown[a.Dir] = true
	var doc doctor
	if removed, err := Apply(plan, ix, probe, doc.run); err == nil || !strings.Contains(err.Error(), "cannot be read") || len(removed) != 0 || len(doc.calls) != 0 {
		t.Errorf("a lock that cannot be read since the plan: Apply %v, %v, doctor %v; want refused", removed, err, doc.calls)
	}
}

// Apply looks again at the umbrella's pull request: a clone whose umbrella-pr.txt went since the plan keeps it all.
func TestApplyLooksAgainAtTheUmbrellaPR(t *testing.T) {
	t.Parallel()
	project := work(t, "w")
	a := addRun(t, project, idA, true)
	ix := index(t, a)
	plan := mustMake(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Clone}, newProbe())
	if err := os.Remove(filepath.Join(filepath.Dir(project), "umbrella-pr.txt")); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, filepath.Dir(project))
	var doc doctor
	removed, err := Apply(plan, ix, newProbe(), doc.run)
	if err == nil || !strings.Contains(err.Error(), "--after-merge") || len(removed) != 0 || len(doc.calls) != 0 {
		t.Errorf("Apply %v, %v, doctor %v; want refused, nothing removed", removed, err, doc.calls)
	}
	sameSnap(t, "a clone whose umbrella pull request waits", snapshot(t, filepath.Dir(project)), before)
}

// Apply looks again at the engine: a config the run recorded that names another engine since the plan keeps the run.
func TestApplyLooksAgainAtTheEngine(t *testing.T) {
	t.Parallel()
	project := work(t, "w")
	a := addRun(t, project, idA, true)
	ix := index(t, a)
	probe := newProbe()
	probe.configs[a.Dir], probe.engines[a.Dir] = "/home/es/factory.yaml", "unix:///run/es.sock"
	plan := mustMake(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Run, Engine: "unix:///run/es.sock"}, probe)
	probe.engines[a.Dir] = "unix:///run/other.sock"
	var doc doctor
	removed, err := Apply(plan, ix, probe, doc.run)
	if err == nil || !strings.Contains(err.Error(), "unix:///run/other.sock") || len(removed) != 0 || len(doc.calls) != 0 {
		t.Errorf("Apply %v, %v, doctor %v; want refused, nothing removed", removed, err, doc.calls)
	}
}

// Phase 1 of ygg-run-prs.sh can write prs.txt while the doctor runs: Apply looks at the umbrella's pull request again
// with the locks held, and a clone whose leaves were pushed meanwhile keeps it all.
func TestApplyLooksAgainAtTheUmbrellaPRWithTheLocks(t *testing.T) {
	t.Parallel()
	project := work(t, "w")
	w := filepath.Dir(project)
	write(t, filepath.Join(w, "prs.txt"), "") // nothing pushed yet
	if err := os.Remove(filepath.Join(w, "umbrella-pr.txt")); err != nil {
		t.Fatal(err)
	}
	a := addRun(t, project, idA, true)
	ix := index(t, a)
	plan := mustMake(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Clone}, newProbe())
	before := snapshot(t, w)
	pushed := "repos/app example-studio https://example.com/pr/1 backlog/B-001-x " + commit1 + "\n"
	doctor := func(string) error { // phase 1 pushes while the containers are stopped
		write(t, filepath.Join(w, "prs.txt"), pushed)
		return nil
	}
	removed, err := Apply(plan, ix, newProbe(), doctor)
	if err == nil || !strings.Contains(err.Error(), "--after-merge") || len(removed) != 0 {
		t.Errorf("Apply %v, %v; want refused, nothing removed", removed, err)
	}
	want := before
	want[filepath.Join(w, "prs.txt")] = strings.Replace(before[filepath.Join(w, "prs.txt")], "-rw-r--r-- 0 ", fmt.Sprintf("-rw-r--r-- %d %s", len(pushed), pushed), 1)
	sameSnap(t, "a clone pushed during the doctor", snapshot(t, w), want)
}
