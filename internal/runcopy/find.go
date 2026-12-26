package runcopy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	projects "github.com/ouroboric-dev/odin/internal/project"
	runs "github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/shell"
	"github.com/ouroboric-dev/odin/internal/tree"
)

// ErrNoRun is wrapped by FindRun's refusal of a run that is in none of the places it looked in.
var ErrNoRun = errors.New("no run")

// Place is where a run works and keeps its records.
type Place struct {
	Dir     string // the folder that holds .factory: what run.Dir and run.Open take as the project
	Project string // the operator's project; Dir for a run in place
	Copy    *Copy  // nil for a run in place
}

// InCopy reports whether the run works in a copy of its own, in the work folder.
func (p Place) InCopy() bool { return p.Copy != nil }

// UnsureError is FindRun's refusal to choose for a person who named no project: more than one at or above the current
// folder holds the run, or one does and what lies above it cannot be looked into. A session can write a project file and
// a run into its leaf, so the nearest one may be planted.
type UnsureError struct {
	ID   string
	Dirs []string // the projects that hold the run, the nearest first
	Why  error    // what could not be looked into, nil when Dirs has more than one
}

func (e *UnsureError) Error() string {
	var dirs []string
	for _, d := range e.Dirs {
		dirs = append(dirs, shell.Shown(d)) // a session may have named the folder
	}
	if len(dirs) > 1 {
		return fmt.Sprintf("run %s is in more than one project at or above the current folder: %s. One of them may have been written by a run, "+
			"so none is taken: look at each, and name the right one with --project", e.ID, strings.Join(dirs, " and "))
	}
	return fmt.Sprintf("run %s is in %s, which may have been written by a run, and whether a project above holds the run too cannot be told (%v): "+
		"look at it, and name the right project with --project", e.ID, strings.Join(dirs, ""), e.Why)
}

// FindRun is the place of run id. When a person named project, a run in place there comes first, then a copy whose
// project it is; a copy of another project is refused. Else project is the folder that the person stands in, and a copy
// comes first, then a run in place in a project at or above that folder. More than one there is an *UnsureError. With
// work "" no copy is looked for. A copy counts only in the folder of its run in work: anywhere else it is a run in place,
// whatever copy.json stands beside it. A copy.json that cannot be read or is not the run's is refused.
func FindRun(work, project string, named bool, id string) (Place, error) {
	if !runs.ValidID(id) {
		return Place{}, fmt.Errorf("%q is not a run id", id)
	}
	if !named {
		return findFrom(work, project, id)
	}
	project, err := filepath.Abs(project)
	if err != nil {
		return Place{}, err
	}
	there, err := holdsRun(project, id)
	if err != nil {
		return Place{}, err
	}
	if there && (work == "" || !same(Beside(project), Root(work, id))) {
		return Place{Dir: project, Project: project}, nil
	}
	at, found, err := CopyOf(work, id)
	switch {
	case err != nil:
		return Place{}, err
	case found && !same(project, at.Project) && !same(project, at.Dir):
		if _, err := os.Stat(at.Project); errors.Is(err, fs.ErrNotExist) {
			return Place{}, fmt.Errorf("run %s is a run of the project %s, which is no longer there, not of %s: if the project was moved, leave --project out", id, at.Project, project)
		}
		return Place{}, fmt.Errorf("run %s is a run of the project %s, not of %s", id, at.Project, project)
	case found:
		return at, nil
	case there: // a copy that lost its copy.json, and was named
		return Place{Dir: project, Project: project}, nil
	}
	return Place{}, nowhere(work, id, " in "+project)
}

// findFrom is FindRun for a person who stands in the folder dir and named no project. What is wrong with dir, or with
// a folder above it, hides no copy.
func findFrom(work, dir, id string) (Place, error) {
	above, unsure := projects.Above(dir)
	where := " in " + strings.Join(above, " or ")
	if here, err := filepath.Abs(dir); err != nil {
		unsure, where = nil, fmt.Sprintf(": the current folder cannot be told (%v), so name the run's project with --project", err)
	} else if len(above) == 0 && unsure != nil { // a folder above it that cannot be searched may be a project
		above, where = []string{here}, fmt.Sprintf(" in %s (name the run's project with --project)", here)
	} else if len(above) == 0 {
		above, where = []string{here}, fmt.Sprintf(" in %s (%s is in no project: name the run's project with --project)", here, here)
	}
	var holders []string
	for _, p := range above {
		there, err := holdsRun(p, id)
		unsure = errors.Join(unsure, err)
		if there {
			holders = append(holders, p)
		}
	}
	at, found, err := CopyOf(work, id)
	switch {
	case err != nil && len(holders) == 1 && unsure == nil:
		return Place{}, fmt.Errorf("%w; the run is in %s too, which may have been written by a run: look at it, and %s takes it there", err, shell.Shown(holders[0]), shell.Line("--project", holders[0]))
	case err != nil:
		return Place{}, err
	case found:
		return at, nil
	case len(holders) > 1 || len(holders) == 1 && unsure != nil:
		return Place{}, &UnsureError{ID: id, Dirs: holders, Why: unsure}
	case len(holders) == 1:
		return Place{Dir: holders[0], Project: holders[0]}, nil
	case unsure != nil:
		return Place{}, fmt.Errorf("%w; %w", nowhere(work, id, where), unsure)
	}
	return Place{}, nowhere(work, id, where)
}

// CopyOf is the place of run id in its copy in the work folder, whichever project it is of; found is false when no
// finished copy is there.
func CopyOf(work, id string) (at Place, found bool, err error) {
	if work == "" {
		return Place{}, false, nil
	}
	root := Root(work, id)
	c, err := readCopy(root, id)
	if errors.Is(err, fs.ErrNotExist) {
		return Place{}, false, nil
	}
	if err != nil {
		var path *fs.PathError
		way := "mend that file"
		if errors.Is(err, errNewerCopy) {
			way = "use a newer ygg"
		} else if errors.As(err, &path) {
			way = "make that file readable"
		}
		return Place{}, false, fmt.Errorf("the copy of run %s cannot be used: %w: %s", id, err, way)
	}
	dir := filepath.Join(root, c.Name)
	switch info, err := os.Lstat(dir); {
	case errors.Is(err, fs.ErrNotExist):
		return Place{}, false, fmt.Errorf("the copy of run %s cannot be used: its folder %s is gone: put it back, since the run's records and work are in it", id, dir)
	case err != nil:
		return Place{}, false, fmt.Errorf("the copy of run %s cannot be used: %w", id, err)
	case info.Mode()&fs.ModeSymlink != 0:
		return Place{}, false, fmt.Errorf("the copy of run %s cannot be used: %s is a link, and ygg made a folder: put the folder back", id, dir)
	case !info.IsDir():
		return Place{}, false, fmt.Errorf("the copy of run %s cannot be used: %s is no folder", id, dir)
	}
	return Place{Dir: dir, Project: c.Project, Copy: c}, true, nil
}

// Unfinished is the folder of a copy of run id in the work folder that holds no copy.json, "" when there is none: a copy that
// was never finished, or one that lost its note.
func Unfinished(work, id string) string {
	root := Root(work, id)
	if work == "" {
		return ""
	}
	if _, err := os.Lstat(root); err != nil {
		return ""
	}
	if _, err := os.Lstat(filepath.Join(root, File)); !errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	return root
}

// noRunWait bounds the look into one folder for work: its repositories are asked.
const noRunWait = time.Minute

// startAfter is how long nothing changed in a folder with no records before no ygg can be at the start of a run in it.
const startAfter = time.Hour

// NoRun says why the folder of run id in the work folder holds no run that a command can use, "" when it holds one, when it is not
// there and when its copy.json cannot be read, which CopyOf says. The folder may be deleted only when the run never began, which is so
// when nothing in it can be work (recordsIn) and no ygg can be at work between the copy and the run's records.
func NoRun(work, id string) string {
	root := Root(work, id)
	if info, err := os.Lstat(root); work == "" || !runs.ValidID(id) || err != nil || !info.IsDir() {
		return ""
	}
	c, err := readCopy(root, id)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), noRunWait)
	defer cancel()
	switch began, work, err := recordsIn(ctx, root, c); {
	case began:
		return ""
	case work || err != nil:
		why := ""
		if err != nil {
			why = fmt.Sprintf(" (%v)", err)
		}
		return fmt.Sprintf("the folder of run %s, %s, is damaged: its %s or the run's records are missing or cannot be read%s: look into it first, since it can hold work that is nowhere else",
			id, root, File, why)
	case !still(ctx, root, time.Now(), startAfter):
		return fmt.Sprintf("run %s has no records in its folder %s, and something there changed in the last hour: a ygg may be starting it now: try again later", id, root)
	}
	return fmt.Sprintf("run %s never began, and its folder %s holds no work of it. The folder may be deleted; then start the run again, as a new one", id, root)
}

// nowhere is the refusal of a run that is not where (" in <folder>") nor in a copy.
func nowhere(work, id, where string) error {
	err := fmt.Errorf("%w %s%s", ErrNoRun, id, where)
	if work == "" {
		return err
	}
	if why := NoRun(work, id); why != "" {
		return fmt.Errorf("%w: %s", err, why)
	}
	root := Root(work, id)
	if _, look := os.Lstat(root); look == nil {
		return fmt.Errorf("%w, and %s is no folder of a copy: look into it first", err, root)
	}
	return fmt.Errorf("%w, and no copy of it in %s", err, filepath.Dir(root))
}

// At is the place of the run whose records lie in the folder records, <folder>/.factory/runs/<run-id>. It is in a copy only
// when that folder is the one that a copy.json in the run's folder in work names, as FindRun and RunsOf take it. A copy.json there that
// cannot be read is an error.
func At(work, records string) (Place, error) {
	id, dir := filepath.Base(records), filepath.Dir(filepath.Dir(filepath.Dir(records)))
	place := Place{Dir: dir, Project: dir}
	if work == "" || !runs.ValidID(id) || !same(Beside(dir), Root(work, id)) {
		return place, nil
	}
	c, err := readCopy(Root(work, id), id)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Place{}, err
	}
	if err == nil && same(filepath.Join(Root(work, id), c.Name), dir) {
		place.Project, place.Copy = c.Project, c
	}
	return place, nil
}

// holdsRun reports whether the folder dir holds the records of run id. A link counts, for the reader of the records to
// follow or refuse.
func holdsRun(dir, id string) (bool, error) {
	info, err := os.Lstat(runs.Dir(dir, id))
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return false, nil
	}
	return err == nil && (info.IsDir() || info.Mode()&fs.ModeSymlink != 0), err
}

// errNewerCopy is wrapped by readCopy's refusal of a version that this build does not know.
var errNewerCopy = errors.New("a newer ygg wrote it")

// readCopy is the copy.json in root, the folder of run id. One that is not there is an error that wraps fs.ErrNotExist.
func readCopy(root, id string) (*Copy, error) { return readNote(filepath.Join(root, File), id) }

// readNote is readCopy for the note in file, which may be a Making one.
func readNote(file, id string) (*Copy, error) {
	data, err := tree.ReadNote(file)
	if err != nil {
		return nil, err
	}
	var c Copy
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	switch {
	case c.Version > 1:
		return nil, fmt.Errorf("%s has version %d, and this ygg reads version 1: %w", file, c.Version, errNewerCopy)
	case c.Version != 1:
		return nil, fmt.Errorf("%s has version %d, and this ygg reads version 1", file, c.Version)
	case c.Run != id:
		return nil, fmt.Errorf("%s is of run %q", file, c.Run)
	case !filepath.IsAbs(c.Project):
		return nil, fmt.Errorf("%s names the project %q, which is no absolute path", file, c.Project)
	}
	if err := checkPlain(c.Name); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	} else if strings.Contains(c.Name, "/") {
		return nil, fmt.Errorf("%s: %q is not the name of one folder", file, c.Name)
	}
	return &c, nil
}

// Beside is the folder in which a copy.json would stand if dir were the project's copy: the one above the folder that dir
// leads to, since a link to a copy is that copy.
func Beside(dir string) string {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	return filepath.Dir(dir)
}

// same reports whether a and b are one folder, by whichever links they are named. Neither need be there.
func same(a, b string) bool {
	a, errA := resolved(a)
	b, errB := resolved(b)
	return errA == nil && errB == nil && a == b
}
