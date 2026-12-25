package runcopy

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	runs "github.com/ouroboric-dev/odin/internal/run"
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

// FindRun is the place of run id. When a person named project, a run in place there comes first, then a copy whose
// project it is; a copy of another project is refused. Else a copy comes first, then a run in place in project, the
// nearest one. With work "" no copy is looked for. A copy counts only in the folder of its run in work: anywhere else it is a
// run in place, whatever copy.json stands beside it. A copy.json that cannot be read or is not the run's is refused.
func FindRun(work, project string, named bool, id string) (Place, error) {
	if !runs.ValidID(id) {
		return Place{}, fmt.Errorf("%q is not a run id", id)
	}
	project, err := filepath.Abs(project)
	if err != nil {
		return Place{}, err
	}
	there, err := holdsRun(project, id)
	if err != nil {
		return Place{}, err
	}
	place := Place{Dir: project, Project: project}
	if there && (work == "" || named && !same(filepath.Dir(project), Root(work, id))) {
		return place, nil
	}
	nowhere := fmt.Errorf("%w %s in %s", ErrNoRun, id, project)
	if work == "" {
		return Place{}, nowhere
	}
	root := Root(work, id)
	c, err := readCopy(root, id)
	switch {
	case errors.Is(err, fs.ErrNotExist) && there:
		return place, nil
	case errors.Is(err, fs.ErrNotExist):
		if _, err := os.Lstat(root); err == nil {
			return Place{}, fmt.Errorf("%w, and %s is no copy that was finished: it holds no %s", nowhere, root, File)
		}
		return Place{}, fmt.Errorf("%w, and no copy of it in %s", nowhere, filepath.Dir(root))
	case err != nil:
		return Place{}, fmt.Errorf("the copy of run %s cannot be used: %w", id, err)
	}
	at := Place{Dir: filepath.Join(root, c.Name), Project: c.Project, Copy: c}
	if named && !same(project, c.Project) && !same(project, at.Dir) {
		return Place{}, fmt.Errorf("run %s is a run of the project %s, not of %s", id, c.Project, project)
	}
	return at, nil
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

// readCopy is the copy.json in root, the folder of run id. One that is not there is an error that wraps fs.ErrNotExist.
func readCopy(root, id string) (*Copy, error) {
	file := filepath.Join(root, File)
	data, err := os.ReadFile(file) //nolint:gosec // Odin's own note, in the work folder
	if err != nil {
		return nil, err
	}
	var c Copy
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	switch {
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

// same reports whether a and b are one folder, by whichever links they are named. Neither need be there.
func same(a, b string) bool {
	a, errA := resolved(a)
	b, errB := resolved(b)
	return errA == nil && errB == nil && a == b
}
