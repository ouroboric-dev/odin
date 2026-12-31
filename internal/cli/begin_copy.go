package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/ouroboric-dev/gleipnir/sandbox"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// begun is the copy that a new run works in.
type begun struct {
	options  run.Options // for run.Start: the copy is the project, and the operator's folder is beside it
	place    runcopy.Place
	warnings []string // what the copy leaves out
	undo     func()   // removes the copy, for a run.Start that refused; that of a run with records stays, since they say why it failed
}

// noProjectBelow refuses the project in dir for a run that works in it and makes no copy, when it lists a project of its own. Such a run
// delivers nothing: its commits would stay in the repositories of the listed one. An umbrella.yaml that can't be read is for the start of
// the run to refuse.
func noProjectBelow(dir string) error {
	u, err := schema.LoadUmbrella(dir)
	if err != nil {
		return nil
	}
	for _, path := range u.Paths() {
		if u.Children[path].Kind == schema.ChildUmbrella {
			return fmt.Errorf("the project lists %s as a project of its own (kind: umbrella), and a run that works in the project itself delivers nothing, so its commits would stay in the repositories of that one: "+
				"leave --disposable-clone out, or start the run in %s", path, filepath.Join(dir, path))
		}
	}
	return nil
}

// beginCopy makes the copy of the project of o in which a new run works, from the commit that from names (runcopy.Start). It prints
// what the run starts from before it makes anything, and what it refuses, it refuses before that too: a graph that is not there or
// a role that the config lacks as well (run.CheckGraph). look, if any, takes the place of that: its error ends it with nothing made.
func (c *command) beginCopy(o run.Options, from string, look func(runcopy.Begin) error) (*begun, error) {
	work, err := copiesFolder()
	if err != nil {
		return nil, err
	}
	if work == "" {
		return nil, errors.New("a run works in a copy of the project, which goes into the work folder, and there is none yet: run ygg init")
	}
	if info, err := os.Stat(work); errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("the work folder %s, which config.yaml names, is not there: if it is on a disk that is not mounted, mount it; else run ygg init", work)
	} else if err != nil {
		return nil, fmt.Errorf("the work folder that config.yaml names: %w", err)
	} else if !info.IsDir() {
		return nil, fmt.Errorf("the work folder %s, which config.yaml names, is no folder: name another one there", work)
	}
	cfg, err := loadFactory(o.Config)
	if err != nil {
		return nil, err
	}
	id, err := run.NewIDNow()
	if err != nil {
		return nil, err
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
			return nil, fmt.Errorf("%w (%s)", err, why)
		}
	}
	begin := func(b runcopy.Begin) error {
		if look != nil {
			return look(b)
		}
		branch := b.Branch
		if branch == "" {
			branch = "none, since --from names a commit"
		}
		shell.Tell(c.out, "project: %s\nbranch: %s\nstart: %s\nconfig: %s\n", o.Project, branch, b.Commit, absolute(o.Config))
		if err := run.CheckGraph(o, b.Umbrella); err != nil {
			return err
		}
		shell.Tell(c.out, "run: %s\n", id) // from here on there is a folder of that name, also after a kill
		return nil
	}
	made, warnings, err := runcopy.Make(c.ctx, runcopy.Spec{Work: work, Run: id, Project: o.Project, From: from, Begin: begin})
	if err != nil {
		return nil, c.interrupted(root, err)
	}
	b := &begun{options: o, place: runcopy.Place{Dir: filepath.Join(root, made.Name), Project: made.Project, Copy: made}, warnings: warnings}
	b.options.ID, b.options.Project, b.options.Operator = id, b.place.Dir, made.Project
	b.options.CommandProject = "" // a command finds the run by its id
	b.undo = func() {
		if _, err := os.Lstat(filepath.Join(run.Dir(b.place.Dir, id), "run.json")); !errors.Is(err, fs.ErrNotExist) {
			return
		}
		if err := os.RemoveAll(root); err != nil {
			shell.Tell(c.err, "ygg: warning: the copy of the run that did not start, %s, could not be removed whole: %v. Delete it by hand\n", shown(root), err)
		}
	}
	return b, nil
}

// interrupted is err, why a run did not begin, in the words for a person who stopped it: the program that was cut off, git most often,
// says only that it was killed. root is the folder of the run's copy, "" for a run in place, whose error stays as it is.
func (c *command) interrupted(root string, err error) error {
	if c.ctx.Err() == nil || root == "" {
		return err
	}
	left := ""
	if _, err := os.Lstat(root); errors.Is(err, fs.ErrNotExist) {
		left = ", and nothing is left of its copy"
	}
	return fmt.Errorf("the run was interrupted before it began%s", left)
}

// absolute is path from the root, or as it is when that cannot be told.
func absolute(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}
