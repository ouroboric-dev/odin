package runclean

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runindex"
)

// Doctor removes the containers of a project's runs, as ygg doctor does; the command passes the real one, a test a
// fake. It finds a run's containers through the run's folder and leaves those of a run whose lock is held, so Apply
// calls it before it takes a lock or removes anything.
type Doctor func(project string) error

// Apply removes what p says of each decision that is not refused, and returns the run folders whose lines it removed
// from the index: at level forget the lines alone; at level run and clone the folders that are gone. It refuses a
// plan Make did not make, and a blocked one.
//
// It looks again before it removes anything: every run is still the index's, of its shape, not running, its folders
// real folders with no symlink in them, and at level clone the clone holds no other run. When one is not, it removes
// nothing. Then, project by project, it calls doctor for the project; takes the project's runs lock and the lock of
// each of its runs, never waiting, so a ygg that holds one keeps the whole project; with them held looks at each run
// again, unpushed work too; then removes each run folder and takes its lines out of the index at once. At level clone
// it then looks at the clone again, removes it, and removes the work folder around it when nothing but the files
// allowed beside a clone is left. It stops at the first failure: the index then still holds the lines of every run
// folder that is on disk.
func Apply(p *Plan, ix *runindex.Index, probe Probe, doctor Doctor) (removed []string, err error) {
	if p == nil || !p.made {
		return nil, errors.New("the plan was not made by runclean.Make: nothing removed")
	}
	if p.Blocked() {
		return nil, errors.New("the plan refuses a run: nothing removed")
	}
	var todo []Decision
	for _, d := range p.Decisions {
		if !d.Refused {
			todo = append(todo, d)
		}
	}
	going := map[string]bool{}
	for _, d := range todo {
		going[d.Dir] = true
	}
	for _, d := range todo {
		if _, err := check(d, ix, probe, false); err != nil {
			return nil, err
		}
		if d.Level == Clone {
			if reason := cloneHolds(d.Project, func(dir string) bool { return going[dir] }, probe, true); reason != "" {
				return nil, errors.New(reason)
			}
			if err := noLink(d.Project); err != nil {
				return nil, err
			}
		}
	}
	if len(todo) > 0 && todo[0].Level == Forget {
		dirs := make([]string, 0, len(todo))
		for _, d := range todo {
			dirs = append(dirs, d.Dir)
		}
		if err := ix.RemoveDirs(dirs); err != nil {
			return nil, fmt.Errorf("the index: %w", err)
		}
		return dirs, nil
	}
	if doctor == nil {
		return nil, errors.New("no doctor to remove the runs' containers")
	}
	var projects []string
	byProject := map[string][]Decision{}
	for _, d := range todo {
		if _, ok := byProject[d.Project]; !ok {
			projects = append(projects, d.Project)
		}
		byProject[d.Project] = append(byProject[d.Project], d)
	}
	for _, project := range projects {
		gone, err := applyProject(project, byProject[project], ix, probe, doctor, p.discard)
		removed = append(removed, gone...)
		if err != nil {
			return removed, err
		}
	}
	return removed, nil
}

// applyProject removes the runs ds of project, and at level clone the clone, as Apply says.
func applyProject(project string, ds []Decision, ix *runindex.Index, probe Probe, doctor Doctor, discard bool) (gone []string, err error) {
	if err := doctor(project); err != nil {
		return nil, fmt.Errorf("the containers of %s: %w: nothing of it removed", project, err)
	}
	release, err := lockAll(project, ds)
	if err != nil {
		return nil, err
	}
	defer release()
	for _, d := range ds {
		l, err := check(d, ix, probe, true)
		if err != nil {
			return nil, err
		}
		if !discard {
			if reason := unpushed(runindex.Ref{Run: d.Run, Dir: d.Dir, Disposable: l.Disposable}, probe); reason != "" {
				return nil, fmt.Errorf("%s: nothing of %s removed", reason, project)
			}
		}
	}
	for _, d := range ds {
		if err := removeRun(project, d.Run); err != nil {
			if _, statErr := os.Lstat(d.Dir); !errors.Is(statErr, fs.ErrNotExist) {
				return gone, err
			}
		}
		gone = append(gone, d.Dir)
		if err := ix.RemoveDirs([]string{d.Dir}); err != nil {
			return gone, fmt.Errorf("%s is gone, but the index still holds it: %w", d.Dir, err)
		}
	}
	if ds[0].Level != Clone {
		return gone, nil
	}
	if reason := cloneHolds(project, func(string) bool { return false }, probe, false); reason != "" {
		return gone, errors.New(reason)
	}
	return gone, removeClone(project)
}

// lockAll takes project's runs lock, then the lock of each run of ds, as a run takes its locks (run.takeLocks), and
// never waits: a lock another process holds refuses the project. It returns the function that releases them all.
func lockAll(project string, ds []Decision) (func(), error) {
	locks := filepath.Join(project, ".factory", "locks")
	if st, err := os.Lstat(locks); err == nil && (!st.IsDir() || st.Mode()&fs.ModeSymlink != 0) {
		return nil, fmt.Errorf("%s is not a folder: nothing of %s removed", locks, project)
	}
	releaseProject, err := lock.Take(run.RunsLock(project))
	if errors.Is(err, lock.ErrHeld) {
		return nil, fmt.Errorf("a ygg process is advancing a run of %s: nothing of it removed; wait for it", project)
	}
	if err != nil {
		return nil, err
	}
	releases := []func(){releaseProject}
	releaseAll := func() {
		for _, r := range slices.Backward(releases) {
			r()
		}
	}
	for _, d := range ds {
		r, err := run.Lock(d.Dir)
		if err != nil {
			releaseAll()
			if errors.Is(err, run.ErrInUse) {
				return nil, fmt.Errorf("run %s: %w: nothing of %s removed; ygg status %s --project %s shows it", d.Run, err, project, d.Run, project)
			}
			return nil, err
		}
		releases = append(releases, r)
	}
	return releaseAll, nil
}

// check is why d's run cannot go now, or nil, and the index's last line of it: the index no longer holds it as it
// did, it is not of its shape, it runs (asked of probe unless locked: the caller holds its lock), or at level run and
// clone its folders are not real folders or hold a symlink.
func check(d Decision, ix *runindex.Index, probe Probe, locked bool) (runindex.Line, error) {
	l, ok := ix.Last(d.Dir)
	if !ok || l.Run != d.Run {
		return l, fmt.Errorf("run %s at %s is no longer in the index: nothing removed", d.Run, d.Dir)
	}
	if d.Level == Clone && !l.Disposable {
		return l, fmt.Errorf("the index no longer marks the project of run %s as a disposable clone", d.Run)
	}
	ref := runindex.Ref{Run: d.Run, Dir: d.Dir}
	if !shaped(ref) || runindex.ProjectOf(d.Dir) != d.Project {
		return l, fmt.Errorf("the folder %s is not <project>/.factory/runs/%s", d.Dir, d.Run)
	}
	if !locked {
		if reason := running(d.Run, d.Dir, probe); reason != "" {
			return l, errors.New(reason)
		}
	}
	if d.Level == Forget {
		return l, nil
	}
	if reason := runFolder(d.Project, d.Dir); reason != "" {
		return l, errors.New(reason)
	}
	return l, noLink(d.Dir)
}

// noLink is an error when dir holds a symlink, or cannot be read.
func noLink(dir string) error {
	_, link, err := scan(dir)
	if err != nil {
		return err
	}
	if link != "" {
		return errors.New(symlink(dir, link))
	}
	return nil
}

// removeRun removes project/.factory/runs/id through an os.Root of each folder on the way, each opened only after
// Lstat saw a real folder and checked to be that folder once open: a folder swapped for a symlink, even one that
// points inside the project, is refused, and the run folder's own symlinks are removed, never followed.
func removeRun(project, id string) error {
	r, err := openRoot(project)
	if err != nil {
		return err
	}
	defer r.Close()
	factory, err := openSub(r, project, ".factory")
	if err != nil {
		return err
	}
	defer factory.Close()
	runs, err := openSub(factory, filepath.Join(project, ".factory"), "runs")
	if err != nil {
		return err
	}
	defer runs.Close()
	dir := run.Dir(project, id)
	if err := isRealDir(runs, dir, id); err != nil {
		return err
	}
	if err := runs.RemoveAll(id); err != nil {
		return removeError(dir, err)
	}
	return nil
}

// removeError is the error of a folder path that did not go; a permission error names the way out, as a container's
// user may own files in it.
func removeError(path string, err error) error {
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("remove %s: %w; it may hold files that a container's user owns: podman unshare rm -rf %s removes them", path, err, path)
	}
	return fmt.Errorf("remove %s: %w", path, err)
}

// openRoot opens dir as an os.Root and refuses it when it is not the folder Lstat sees at dir: a symlink swapped in.
func openRoot(dir string) (*os.Root, error) {
	before, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if before.Mode()&fs.ModeSymlink != 0 || !before.IsDir() {
		return nil, errors.New(symlink(dir, dir))
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	if err := same(r, before, dir); err != nil {
		return nil, errors.Join(err, r.Close())
	}
	return r, nil
}

// openSub opens name, a folder in parent (whose path is at), as an os.Root, as openRoot does.
func openSub(parent *os.Root, at, name string) (*os.Root, error) {
	path := filepath.Join(at, name)
	if err := isRealDir(parent, path, name); err != nil {
		return nil, err
	}
	before, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	sub, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	if err := same(sub, before, path); err != nil {
		return nil, errors.Join(err, sub.Close())
	}
	return sub, nil
}

// isRealDir is an error when name in r (whose path is path) is not a folder, or is a symlink.
func isRealDir(r *os.Root, path, name string) error {
	st, err := r.Lstat(name)
	switch {
	case err != nil:
		return err
	case st.Mode()&fs.ModeSymlink != 0:
		return errors.New(symlink(path, path))
	case !st.IsDir():
		return fmt.Errorf("%s is not a folder", path)
	}
	return nil
}

// same is an error when the root r opened is not the folder Lstat saw as before.
func same(r *os.Root, before fs.FileInfo, path string) error {
	opened, err := r.Stat(".")
	if err != nil {
		return err
	}
	if !os.SameFile(before, opened) {
		return fmt.Errorf("%s changed while ygg opened it", path)
	}
	return nil
}

// removeClone removes the clone project, then its work folder when nothing is left in it but the files allowed
// beside a clone.
func removeClone(project string) error {
	work := filepath.Dir(project)
	if reason := cloneShape(project); reason != "" {
		return errors.New(reason)
	}
	if err := noLink(project); err != nil {
		return err
	}
	r, err := openRoot(work)
	if err != nil {
		return err
	}
	defer r.Close()
	if err := isRealDir(r, project, "project"); err != nil {
		return err
	}
	if err := r.RemoveAll("project"); err != nil {
		return removeError(project, err)
	}
	if _, goes := workGoes(work); !goes {
		return nil
	}
	f, err := r.Open(".")
	if err != nil {
		return err
	}
	entries, err := f.ReadDir(-1)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !allowed(e.Name()) || !e.Type().IsRegular() {
			return fmt.Errorf("%s now holds %s: it stays", work, e.Name())
		}
		names = append(names, e.Name())
	}
	slices.Sort(names)
	for _, n := range names {
		if err := r.Remove(n); err != nil {
			return fmt.Errorf("remove %s: %w", filepath.Join(work, n), err)
		}
	}
	if reason := realDir(work); reason != "" {
		return errors.New(reason)
	}
	if err := os.Remove(work); err != nil {
		return fmt.Errorf("remove %s: %w", work, err)
	}
	return nil
}
