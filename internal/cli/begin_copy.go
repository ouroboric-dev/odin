package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/ouroboric-dev/gleipnir/sandbox"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
)

// beginCopy makes the copy of the project of o in which a new run works, from the commit that from names (runcopy.Start), and returns
// the options for run.Start, with the copy as the project and the operator's folder beside it. What it refuses, it refuses before it
// makes a folder. warnings are what the copy leaves out. undo removes the copy again, for a run.Start that refused; the copy of a run
// that has records stays, since they say why it failed.
func (c *command) beginCopy(o run.Options, from string) (_ run.Options, warnings []string, undo func(), err error) {
	refuse := func(err error) (run.Options, []string, func(), error) { return run.Options{}, nil, nil, err }
	work, err := copiesFolder()
	if err != nil {
		return refuse(err)
	}
	if work == "" {
		return refuse(errors.New("a run works in a copy of the project, which goes into the work folder, and there is none yet: run ygg init"))
	}
	if info, err := os.Stat(work); errors.Is(err, fs.ErrNotExist) {
		return refuse(fmt.Errorf("the work folder %s, which config.yaml names, is not there: if it is on a disk that is not mounted, mount it; else run ygg init", work))
	} else if err != nil {
		return refuse(fmt.Errorf("the work folder that config.yaml names: %w", err))
	} else if !info.IsDir() {
		return refuse(fmt.Errorf("the work folder %s, which config.yaml names, is no folder: name another one there", work))
	}
	cfg, err := loadFactory(o.Config)
	if err != nil {
		return refuse(err)
	}
	id, err := run.NewIDNow()
	if err != nil {
		return refuse(err)
	}
	root := runcopy.Root(work, id)
	if cfg.Sandbox != nil {
		var sc sandbox.Config
		for _, m := range cfg.Sandbox.Mounts {
			sc.Mounts = append(sc.Mounts, sandbox.PathMap{Host: m.Host, Engine: m.Engine})
		}
		if _, err := sc.MapPath(runcopy.Copies(work)); err != nil {
			why := "the runs' copies go there"
			if at, lerr := filepath.EvalSymlinks(work); lerr == nil && at != work {
				why += fmt.Sprintf(", and %s leads to %s: a run uses the first path", work, at)
			}
			return refuse(fmt.Errorf("%w (%s)", err, why))
		}
	}
	made, warnings, err := runcopy.Make(c.ctx, runcopy.Spec{Work: work, Run: id, Project: o.Project, From: from})
	if err != nil {
		if _, left := os.Lstat(root); c.ctx.Err() != nil && errors.Is(left, fs.ErrNotExist) { // git's own message says that it was killed
			err = fmt.Errorf("the run did not start, and nothing is left of its copy: %w", c.ctx.Err())
		}
		return refuse(err)
	}
	o.ID, o.Project, o.Operator = id, filepath.Join(root, made.Name), made.Project
	o.CommandProject = "" // a command finds the run by its id
	return o, warnings, func() {
		if _, err := os.Lstat(filepath.Join(run.Dir(o.Project, id), "run.json")); !errors.Is(err, fs.ErrNotExist) {
			return
		}
		if err := os.RemoveAll(root); err != nil {
			fmt.Fprintf(c.err, "ygg: warning: the copy of the run that did not start, %s, could not be removed whole: %v. Delete it by hand\n", shown(root), err)
		}
	}, nil
}
