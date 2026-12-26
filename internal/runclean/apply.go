package runclean

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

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
// real folders with no mount in them and nothing that this user may not remove, its records no symlinks, and at level clone the clone holds no other run. When one is not, it removes
// nothing. Then, project by project, it calls doctor for the project; takes the project's runs lock and the lock of
// each of its runs, never waiting, so a ygg that holds one keeps the whole project; with them held looks at each run
// again, unpushed work too; then removes each run folder, or the whole copy that a run works in, and takes its lines out of the index at once. At level clone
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
	// The doctor sweeps the containers at levels run and clone, unless the request said none are: its second look
	// reads the index's runs now.
	sweeps := len(todo) > 0 && todo[0].Level != Forget && !p.noContainers
	var all []runindex.Ref
	if sweeps {
		var err error
		if all, err = ix.All(); err != nil {
			return nil, fmt.Errorf("the run index: %w: nothing removed", err)
		}
	}
	for _, d := range todo {
		if _, err := check(d, ix, probe, false); err != nil {
			return nil, err
		}
		if d.Level != Forget {
			if err := checkCopy(d, p.work, probe, true); err != nil {
				return nil, err
			}
		}
		if sweeps {
			if reason := twin(d.Project, d.Run, all); reason != "" {
				return nil, fmt.Errorf("%s: nothing removed", reason)
			}
			if reason := sameEngine(d.Dir, p.engine, p.config, probe); reason != "" {
				return nil, fmt.Errorf("%s: nothing removed", reason)
			}
		}
		if d.Level != Forget {
			if reason := p.advice().stuck(d); reason != "" {
				return nil, fmt.Errorf("%s. Nothing removed", reason)
			}
		}
		if d.Level == Clone {
			if reason := cloneHolds(d.Project, func(dir string) bool { return going[dir] }, probe, true); reason != "" {
				return nil, errors.New(reason)
			}
			if !p.discard {
				if reason := umbrellaWaits(d.Project); reason != "" {
					return nil, fmt.Errorf("%s: nothing removed", reason)
				}
			}
		}
	}
	if len(todo) > 0 && todo[0].Level == Forget {
		return forget(todo, ix, probe)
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
		gone, err := applyProject(project, byProject[project], ix, probe, doctor, p)
		removed = append(removed, gone...)
		if err != nil {
			return removed, err
		}
	}
	return removed, nil
}

// applyProject removes the runs ds of project, and at level clone the clone, as Apply says.
func applyProject(project string, ds []Decision, ix *runindex.Index, probe Probe, doctor Doctor, p *Plan) (gone []string, err error) {
	marks := map[string]mark{}
	for _, d := range ds {
		marks[d.Dir] = markOf(d.Dir)
	}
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
		if markOf(d.Dir) != marks[d.Dir] {
			return nil, fmt.Errorf("run %s moved while ygg cleaned it: nothing of %s removed; run again", d.Run, project)
		}
		if err := checkCopy(d, p.work, probe, false); err != nil {
			return nil, err
		}
		if !p.discard && d.Copy != "" {
			if reason, _ := onlyCopy(p.work, runindex.Ref{Run: d.Run, Dir: d.Dir}, probe); reason != "" {
				return nil, fmt.Errorf("%s. Nothing of %s was removed", reason, project)
			}
		}
		if !p.discard && d.Copy == "" {
			if reason := unpushed(runindex.Ref{Run: d.Run, Dir: d.Dir, Disposable: l.Disposable}, probe); reason != "" {
				return nil, fmt.Errorf("%s: nothing of %s removed", reason, project)
			}
			// Phase 1 of ygg-run-prs.sh may have pushed while the doctor ran.
			if d.Level == Clone {
				if reason := cmp.Or(umbrellaWaits(project), givenUp(project, d.Run)); reason != "" {
					return nil, fmt.Errorf("%s: nothing of %s removed", reason, project)
				}
			}
		}
	}
	for _, d := range ds { // last, as a container may have written until it was stopped
		if reason := p.advice().stuck(d); reason != "" {
			return nil, fmt.Errorf("%s. Nothing of %s removed", reason, quote(project))
		}
	}
	for _, d := range ds {
		what, remove := d.Dir, func() error { return removeRun(project, d.Run) }
		if d.Copy != "" {
			what, remove = d.Copy, func() error {
				if err := restOf(p.work, d, probe); err != nil {
					return err
				}
				return removeCopy(d.Copy, filepath.Base(project), d.Run)
			}
		}
		if err := remove(); err != nil {
			if _, statErr := os.Lstat(what); !errors.Is(statErr, fs.ErrNotExist) {
				return gone, p.advice().halfway(d, err)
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
	if err := removeClone(project); err != nil {
		return gone, p.advice().halfway(ds[0], err)
	}
	return gone, nil
}

// forget takes the lock of each run of ds, looks at each again, and takes their lines out of the index. A run whose
// folder is gone has no lock to take: nothing can run there.
func forget(ds []Decision, ix *runindex.Index, probe Probe) ([]string, error) {
	release, locked, err := lockRuns("", ds, true)
	if err != nil {
		return nil, err
	}
	defer release()
	dirs := make([]string, 0, len(ds))
	for _, d := range ds {
		if _, err := check(d, ix, probe, locked[d.Dir]); err != nil {
			return nil, err
		}
		dirs = append(dirs, d.Dir)
	}
	if err := ix.RemoveDirs(dirs); err != nil {
		return nil, fmt.Errorf("the index: %w", err)
	}
	return dirs, nil
}

// mark is what changes in a run folder when a run moves: run.json's size and time, and the ledger's size.
type mark struct {
	stateSize, ledgerSize int64
	stateTime             int64
}

// markOf is the mark of the run folder dir; what cannot be read is -1.
func markOf(dir string) mark {
	m := mark{stateSize: -1, ledgerSize: -1, stateTime: -1}
	if st, err := os.Lstat(filepath.Join(dir, "run.json")); err == nil {
		m.stateSize, m.stateTime = st.Size(), st.ModTime().UnixNano()
	}
	if st, err := os.Lstat(filepath.Join(dir, "ledger.jsonl")); err == nil {
		m.ledgerSize = st.Size()
	}
	return m
}

// lockAll takes the lock of each run of ds, then, at level clone and for a copy, project's runs lock, in the order a run takes its
// own (run.takeLocks), and never waits: a lock another process holds refuses the project. Levels forget and run take
// no runs lock: a sibling that advances walks the shared leaves, never a stopped run's folder. It returns the
// function that releases them all.
func lockAll(project string, ds []Decision) (func(), error) {
	releaseRuns, _, err := lockRuns(project, ds, false)
	if err != nil {
		return nil, err
	}
	if ds[0].Level != Clone && ds[0].Copy == "" {
		return releaseRuns, nil
	}
	releaseProject, err := takeLock(run.RunsLock(project), true)
	switch {
	case errors.Is(err, fs.ErrNotExist): // no .factory/locks: no run ever advanced here, there is nothing to lock
		return releaseRuns, nil
	case errors.Is(err, lock.ErrHeld):
		releaseRuns()
		return nil, fmt.Errorf("a ygg process is advancing a run of %s: nothing of it removed; wait for it", project)
	case err != nil:
		releaseRuns()
		return nil, fmt.Errorf("%w: nothing of %s removed", err, project)
	}
	return func() { releaseProject(); releaseRuns() }, nil
}

// lockRuns takes the lock of each run of ds, never waiting. For forget, which removes no folder, a run with no lock
// to take (its folder gone, a symlink or no folder, its lock file missing or a symlink) is nothing to lock, and no
// lock file is made; otherwise such a run refuses them. The same holds for a run whose folder is reached through a link.
// locked is the run folders whose lock was taken.
func lockRuns(project string, ds []Decision, forget bool) (release func(), locked map[string]bool, err error) {
	var releases []func()
	locked = map[string]bool{}
	releaseAll := func() {
		for _, r := range slices.Backward(releases) {
			r()
		}
	}
	for _, d := range ds {
		where := project
		if where == "" {
			where = d.Project
		}
		var r func()
		err := errNoLock
		if reason := runFolder(d.Project, d.Dir); reason == "" {
			r, err = takeLock(filepath.Join(d.Dir, "lock"), !forget)
		} else if _, serr := os.Lstat(d.Dir); errors.Is(serr, fs.ErrNotExist) {
			err = fmt.Errorf("%s: %w %w", quote(reason), errNoLock, fs.ErrNotExist)
		} else {
			err = fmt.Errorf("%s: %w", quote(reason), errNoLock)
		}
		switch {
		case err == nil:
			releases = append(releases, r)
			locked[d.Dir] = true
			continue
		case errors.Is(err, errNoLock) && forget:
			continue
		}
		releaseAll()
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil, nil, fmt.Errorf("the folder of run %s is gone: another clean may have removed it; nothing of %s removed", d.Run, where)
		case errors.Is(err, lock.ErrHeld):
			return nil, nil, fmt.Errorf("run %s is in use by another ygg process: nothing of %s removed; %s%s",
				d.Run, quote(where), shows(d.Run, d.Project), stopIt)
		}
		return nil, nil, fmt.Errorf("run %s: %w: nothing of %s removed", d.Run, err, where)
	}
	return releaseAll, locked, nil
}

// errNoLock is why takeLock found no lock it may take: no real folder holds it, or the lock file is missing (and not
// to be made), a symlink or not a regular file.
var errNoLock = errors.New("no lock to take")

// lockMode is the mode lock.Take makes a lock file with.
const lockMode fs.FileMode = 0o644

// takeLock takes the flock of the lock file at path, as lock.Take does, so it excludes a ygg that takes the same
// lock, and never waits: a held lock is lock.ErrHeld. It writes into the file which process holds it, as lock.Take
// does. Unlike lock.Take it makes no folder, so it never brings back a run folder another clean removed (a missing
// folder is fs.ErrNotExist and errNoLock), and it never follows a symlink: a lock file is made, when create is set,
// only in a real folder and only when it is not there. Nor does it take a lock file with more than one name. Every other lock it cannot take is errNoLock.
func takeLock(path string, create bool) (func(), error) {
	path = filepath.Clean(path)
	if reason := realDir(filepath.Dir(path)); reason != "" {
		if _, err := os.Lstat(filepath.Dir(path)); errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%s: %w %w", reason, errNoLock, fs.ErrNotExist)
		}
		return nil, fmt.Errorf("%s: %w", reason, errNoLock)
	}
	f, err := os.OpenFile(path, os.O_RDWR|syscall.O_NOFOLLOW, 0)
	if errors.Is(err, fs.ErrNotExist) {
		if !create {
			return nil, fmt.Errorf("%s: %w", path, errNoLock)
		}
		f, err = os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, lockMode)
		if errors.Is(err, fs.ErrExist) {
			f, err = os.OpenFile(path, os.O_RDWR|syscall.O_NOFOLLOW, 0)
		}
	}
	if errors.Is(err, syscall.ELOOP) {
		return nil, fmt.Errorf("%s: %w", symlink(path, path), errNoLock)
	}
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	if now, err := os.Lstat(path); err != nil || !opened.Mode().IsRegular() || !os.SameFile(opened, now) {
		return nil, errors.Join(fmt.Errorf("%s is not the lock file ygg opened: %w", path, errNoLock), err, f.Close())
	}
	if st, ok := opened.Sys().(*syscall.Stat_t); !ok || st.Nlink != 1 { // ygg writes into it
		return nil, errors.Join(fmt.Errorf("%s has more than one name: %w", quote(path), errNoLock), f.Close())
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			err = fmt.Errorf("%s: %w", path, lock.ErrHeld)
		}
		return nil, errors.Join(err, f.Close())
	}
	_ = lock.WriteHolder(f) // as lock.Take: the lock is held with or without its entry
	// Unlock before closing, as lock.Take's release does; a lock that cannot be released is dropped by the close, and
	// at the latest by the kernel when the process ends.
	return func() { _ = errors.Join(syscall.Flock(int(f.Fd()), syscall.LOCK_UN), f.Close()) }, nil
}

// check is why d's run cannot go now, or nil, and the index's last line of it: the index no longer holds it as it
// did, it is not of its shape, it runs (asked of probe unless locked: the caller holds its lock), or at level run and
// clone its folders are not real folders or one of its records is a symlink, or something is mounted in what goes.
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
		if reason := running(d.Run, d.Dir, d.Level, probe); reason != "" {
			return l, errors.New(reason)
		}
	}
	if d.Level == Forget {
		return l, nil
	}
	if reason := runFolder(d.Project, d.Dir); reason != "" {
		return l, errors.New(reason)
	}
	goes := d.Dir
	if d.Level == Clone { // its runs go before it does
		goes = d.Project
	}
	if reason := mounted(goes, probe); reason != "" {
		return l, fmt.Errorf("%s: nothing removed", reason)
	}
	if reason := linkedRecord(d.Dir); reason != "" {
		return l, errors.New(reason)
	}
	return l, nil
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
		return &notRemoved{dir, err}
	}
	return nil
}

// shellQuote is s in single quotes for a shell, a single quote in it written '\”.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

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

// removeClone removes the clone project through an os.Root of its work folder, so that a link in it goes and is never
// followed, then the work folder when nothing is left in it but the files allowed beside a clone.
func removeClone(project string) error {
	work := filepath.Dir(project)
	if reason := cloneShape(project); reason != "" {
		return errors.New(reason)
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
		return &notRemoved{project, err}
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
