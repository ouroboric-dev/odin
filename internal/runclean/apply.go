package runclean

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/ouroboric-dev/odin/internal/runindex"
)

// Doctor removes the containers of a project's runs, as ygg doctor does; the command passes the real one, a test a
// fake.
type Doctor func(project string) error

// Apply removes what p says of each decision that is not refused, and returns the run folders whose lines it removed
// from the index: at level forget the lines alone; at level run and clone the folders that are gone. It refuses a
// blocked plan.
//
// It looks again before it removes anything: every run is still the index's, of its shape, not running, its folders
// real folders with no symlink in them, and at level clone the clone holds no other run. When one is not, it removes
// nothing. Then, project by project, it looks at each run again and removes its folder, takes its lines out of the
// index, and once the project's runs are gone calls doctor for the project; at level clone it then looks at the clone
// again, removes it, and removes the work folder around it when nothing but the files allowed beside a clone is left.
// It stops at the first failure: the index then still holds the lines of every run folder that is on disk.
func Apply(p *Plan, ix *runindex.Index, probe Probe, doctor Doctor) (removed []string, err error) {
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
		if err := check(d, ix, probe); err != nil {
			return nil, err
		}
		if d.Level == Clone {
			if reason := cloneHolds(d.Project, func(dir string) bool { return going[dir] }, probe); reason != "" {
				return nil, errors.New(reason)
			}
			if _, link, err := scan(d.Project); err != nil || link != "" {
				return nil, errors.Join(err, errorIf(link != "", symlink(d.Project, link)))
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
		gone, err := removeRuns(byProject[project], ix, probe)
		removed = append(removed, gone...)
		if err != nil {
			if len(gone) > 0 {
				err = errors.Join(err, doctorOf(doctor, project))
			}
			return removed, err
		}
		if err := doctorOf(doctor, project); err != nil {
			return removed, err
		}
		if byProject[project][0].Level != Clone {
			continue
		}
		if reason := cloneHolds(project, func(string) bool { return false }, probe); reason != "" {
			return removed, errors.New(reason)
		}
		if err := removeClone(project); err != nil {
			return removed, err
		}
	}
	return removed, nil
}

func errorIf(cond bool, msg string) error {
	if !cond {
		return nil
	}
	return errors.New(msg)
}

func doctorOf(doctor Doctor, project string) error {
	if err := doctor(project); err != nil {
		return fmt.Errorf("the containers of %s: %w", project, err)
	}
	return nil
}

// check is why d's run cannot go now, or nil: the index no longer holds it as it did, it is not of its shape, it
// runs, or at level run and clone its folders are not real folders or hold a symlink.
func check(d Decision, ix *runindex.Index, probe Probe) error {
	l, ok := ix.Last(d.Dir)
	if !ok || l.Run != d.Run {
		return fmt.Errorf("run %s at %s is no longer in the index: nothing removed", d.Run, d.Dir)
	}
	if d.Level == Clone && !l.Disposable {
		return fmt.Errorf("the index no longer marks the project of run %s as a disposable clone", d.Run)
	}
	ref := runindex.Ref{Run: d.Run, Dir: d.Dir}
	if !shaped(ref) || runindex.ProjectOf(d.Dir) != d.Project {
		return fmt.Errorf("the folder %s is not <project>/.factory/runs/%s", d.Dir, d.Run)
	}
	if reason := running(d.Run, d.Dir, probe); reason != "" {
		return errors.New(reason)
	}
	if d.Level == Forget {
		return nil
	}
	if reason := runFolder(d.Project, d.Dir); reason != "" {
		return errors.New(reason)
	}
	_, link, err := scan(d.Dir)
	if err != nil {
		return err
	}
	if link != "" {
		return errors.New(symlink(d.Dir, link))
	}
	return nil
}

// removeRuns removes the folder of each run of ds, all of one project, after it looks at the run again, and takes
// the run's lines out of the index once its folder is gone. It returns the folders that are gone.
func removeRuns(ds []Decision, ix *runindex.Index, probe Probe) (gone []string, err error) {
	for _, d := range ds {
		if err := check(d, ix, probe); err != nil {
			return gone, err
		}
		if err := removeIn(d.Project, filepath.Join(".factory", "runs", d.Run)); err != nil {
			if _, statErr := os.Lstat(d.Dir); !errors.Is(statErr, fs.ErrNotExist) {
				return gone, fmt.Errorf("remove %s: %w", d.Dir, err)
			}
		}
		gone = append(gone, d.Dir)
		if err := ix.RemoveDirs([]string{d.Dir}); err != nil {
			return gone, fmt.Errorf("%s is gone, but the index still holds it: %w", d.Dir, err)
		}
	}
	return gone, nil
}

// removeIn removes rel under parent through an os.Root of parent, which it opens only after it saw that parent is a
// real folder and checked that the root it opened is that folder; rel is never followed out of it, and a symlink in
// it is removed, never followed.
func removeIn(parent, rel string) error {
	if reason := realDir(parent); reason != "" {
		return errors.New(reason)
	}
	r, err := openRoot(parent)
	if err != nil {
		return err
	}
	defer r.Close()
	return r.RemoveAll(rel)
}

// openRoot opens dir as an os.Root and refuses it when it is not the folder Lstat sees at dir: a symlink swapped in.
func openRoot(dir string) (*os.Root, error) {
	before, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	opened, err := r.Stat(".")
	if err != nil || !before.IsDir() || before.Mode()&fs.ModeSymlink != 0 || !os.SameFile(before, opened) {
		return nil, errors.Join(err, fmt.Errorf("%s changed while ygg opened it", dir), r.Close())
	}
	return r, nil
}

// removeClone removes the clone project, then its work folder when nothing is left in it but the files allowed
// beside a clone.
func removeClone(project string) error {
	work := filepath.Dir(project)
	if reason := cloneShape(project); reason != "" {
		return errors.New(reason)
	}
	if reason := realDir(project); reason != "" {
		return errors.New(reason)
	}
	if _, link, err := scan(project); err != nil || link != "" {
		return errors.Join(err, errorIf(link != "", symlink(project, link)))
	}
	if err := removeIn(work, "project"); err != nil {
		return fmt.Errorf("remove %s: %w", project, err)
	}
	if _, goes := workGoes(work); !goes {
		return nil
	}
	r, err := openRoot(work)
	if err != nil {
		return err
	}
	f, err := r.Open(".")
	if err != nil {
		return errors.Join(err, r.Close())
	}
	entries, err := f.ReadDir(-1)
	if err = errors.Join(err, f.Close()); err != nil {
		return errors.Join(err, r.Close())
	}
	for _, e := range entries {
		if !allowed(e.Name()) || !e.Type().IsRegular() {
			return errors.Join(fmt.Errorf("%s now holds %s: it stays", work, e.Name()), r.Close())
		}
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	slices.Sort(names)
	for _, n := range names {
		if err := r.Remove(n); err != nil {
			return errors.Join(fmt.Errorf("remove %s: %w", filepath.Join(work, n), err), r.Close())
		}
	}
	if err := r.Close(); err != nil {
		return err
	}
	if reason := realDir(work); reason != "" {
		return errors.New(reason)
	}
	if err := os.Remove(work); err != nil {
		return fmt.Errorf("remove %s: %w", work, err)
	}
	return nil
}
