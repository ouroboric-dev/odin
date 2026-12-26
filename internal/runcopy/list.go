package runcopy

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	runs "github.com/ouroboric-dev/odin/internal/run"
)

// Run is a run of a project, and where it works.
type Run struct {
	ID string
	Place
}

// Records is the folder of the run's records.
func (r Run) Records() string { return runs.Dir(r.Dir, r.ID) }

// Unread is what may hold a copy of any project and cannot be read: the folder of a run in the work folder's runs/, or
// runs/ itself.
type Unread struct {
	ID  string // the folder's name
	Err error  // names the file or folder
}

// RunsOf is the runs of project, in the order of their ids: those in place in it, and those of every copy in the work
// folder whose copy.json names it. An id that is in place and in a copy too is there twice, the one in place first. With
// work "" there are no copies. A copy with no records is no run yet, and a folder with no copy.json is no copy: neither
// is listed. A copy.json that cannot be read, or a link in place of a copy, hides no other run: it is in unread. err is of the runs in
// place alone.
func RunsOf(work, project string) (list []Run, unread []Unread, err error) {
	if project, err = filepath.Abs(project); err != nil {
		return nil, nil, err
	}
	entries, err := os.ReadDir(filepath.Join(project, ".factory", "runs"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, nil, err
	}
	for _, e := range entries {
		id := e.Name()
		if !e.IsDir() || !runs.ValidID(id) {
			continue
		}
		place, err := At(work, runs.Dir(project, id)) // project may be the folder of a copy
		if err != nil {
			place = Place{Dir: project, Project: project}
		}
		list = append(list, Run{id, place})
	}
	if work == "" {
		return list, nil, nil
	}
	entries, err = os.ReadDir(filepath.Dir(Root(work, "-")))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		unread = append(unread, Unread{"runs", err})
	}
	for _, e := range entries {
		id := e.Name()
		if !runs.ValidID(id) {
			continue
		}
		root := Root(work, id)
		if !e.IsDir() {
			unread = append(unread, Unread{id, fmt.Errorf("%s is a link or a file, and not the folder of a copy", root)})
			continue
		}
		c, err := readCopy(root, id)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			unread = append(unread, Unread{id, err})
			continue
		}
		if !same(project, c.Project) {
			continue
		}
		place := Place{Dir: filepath.Join(root, c.Name), Project: c.Project, Copy: c}
		if there, err := holdsRun(place.Dir, id); err != nil {
			unread = append(unread, Unread{id, err})
		} else if there {
			list = append(list, Run{id, place})
		}
	}
	slices.SortStableFunc(list, func(a, b Run) int { return strings.Compare(a.ID, b.ID) })
	return list, unread, nil
}

// Survey is what the work folder holds of copies.
type Survey struct {
	Copies  int   // the copies whose run began
	Bytes   int64 // of their files, together
	AtLeast bool  // a part of them could not be read
	// Left is the folders in runs/ that a killed ygg left behind, which nothing changed for a day: one with no copy.json
	// and no records, and one whose copy.json names a run that never began. None holds a commit that ygg did not put there. Pushes is those in push/: nothing says yet
	// which names ygg gives there, so one may be anybody's.
	Left, Pushes []string
	// Damaged is the folders in runs/ that can hold work and that no command can use: with records or work and no copy.json of
	// theirs, with work and no records, or with a copy.json that cannot be read.
	Damaged []string
}

// leftAfter is how long nothing changed in a folder before it is called left behind: a copy or a push that goes on now is not.
const leftAfter = 24 * time.Hour

// Look surveys the work folder at the time now. It follows no link, and changes nothing. A folder in runs/ whose name is
// no run id is none of ygg's.
func Look(ctx context.Context, work string, now time.Time) (Survey, error) {
	var s Survey
	entries, err := folders(filepath.Dir(Root(work, "-")))
	if err != nil {
		return s, err
	}
	for _, root := range entries {
		id := filepath.Base(root)
		if !runs.ValidID(id) {
			continue
		}
		c, err := readCopy(root, id)
		noted := err == nil
		switch began, anyRecords, readErr := recordsIn(ctx, root, c); {
		case noted && began:
			s.Copies++
			n, whole := bytesIn(ctx, root)
			s.Bytes += n
			s.AtLeast = s.AtLeast || !whole
		case readErr != nil, anyRecords, !noted && !errors.Is(err, fs.ErrNotExist):
			s.Damaged = append(s.Damaged, root)
		case still(ctx, root, now, leftAfter):
			s.Left = append(s.Left, root)
		}
	}
	pushes, err := folders(filepath.Join(work, "push"))
	if err != nil {
		return s, err
	}
	for _, dir := range pushes {
		if still(ctx, dir, now, leftAfter) {
			s.Pushes = append(s.Pushes, dir)
		}
	}
	return s, ctx.Err()
}

// folders is the folders in dir, none when dir is not there. A link is none.
func folders(dir string) (out []string, err error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out, err
}

// recordsIn reports what root, a folder in runs/, holds of records: began when the run of its note c has a run.json;
// others when a folder in it has the records of a run, which with a note needs a run.json or a ledger with a line too, or when it can
// hold work of a run whose records are gone (holdsWork). c is nil with no note.
func recordsIn(ctx context.Context, root string, c *Copy) (began, others bool, err error) {
	if c != nil {
		_, err := os.Lstat(filepath.Join(runs.Dir(filepath.Join(root, c.Name), c.Run), "run.json"))
		if err == nil {
			return true, true, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return false, false, err
		}
	}
	// A run writes the first line of its ledger just before its run.json.
	holds := func(dir string) bool {
		_, err := os.Lstat(filepath.Join(dir, "run.json"))
		info, ledgerErr := os.Lstat(filepath.Join(dir, "ledger.jsonl"))
		return !errors.Is(err, fs.ErrNotExist) || !errors.Is(ledgerErr, fs.ErrNotExist) && (ledgerErr != nil || info.Size() > 0)
	}
	projects, err := folders(root)
	if err != nil {
		return false, false, err
	}
	for _, p := range projects {
		dirs, err := folders(filepath.Join(p, ".factory", "runs"))
		if err != nil {
			return false, false, err
		}
		for _, dir := range dirs {
			if c == nil {
				return false, true, nil
			}
			if holds(dir) {
				return false, true, nil
			}
		}
	}
	others, err = holdsWork(ctx, root, c)
	return false, others, err
}

// bytesIn is the bytes of the files under dir, and whether all of it could be read. A file that goes meanwhile is none.
func bytesIn(ctx context.Context, dir string) (n int64, whole bool) {
	whole = true
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var info fs.FileInfo
		if err == nil && d.Type().IsRegular() {
			if info, err = d.Info(); err == nil {
				n += info.Size()
			}
		}
		whole = whole && (err == nil || errors.Is(err, fs.ErrNotExist))
		return nil
	})
	return n, whole && ctx.Err() == nil
}

// still reports whether nothing in dir changed for the time after before now. What cannot be read may have changed.
func still(ctx context.Context, dir string, now time.Time, after time.Duration) bool {
	return nil == filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if now.Sub(info.ModTime()) < after {
			return fmt.Errorf("%s changed", p)
		}
		return ctx.Err()
	})
}
