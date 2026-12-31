package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/runindex"
	"github.com/ouroboric-dev/odin/internal/shell"
	"github.com/ouroboric-dev/odin/internal/workspace"
)

// runWorkspace is the workspace of a new run (spec run-dashboard-workspaces §3.3): --workspace when given, else the
// config's workspace:, else "". A name the operator's list does not hold, and the reserved word unassigned, are
// refused, before the run starts. A config
// that cannot be read gives no name here: run.Start refuses it with its own message.
func (c *command) runWorkspace(f *flags) (string, error) {
	name, from := f.workspace, "--workspace"
	if !f.set["workspace"] {
		cfg, err := loadFactory(f.config)
		if errors.Is(err, credentials.ErrPlaceUnknown) { // a pipe, which is read by now: nobody after this can say why
			return "", err
		}
		if err != nil || cfg.Workspace == "" {
			return "", nil
		}
		name, from = cfg.Workspace, "the workspace: of "+f.config
	}
	if err := workspace.CheckName(name); err != nil { // unassigned, which the schema takes, is the dashboard's own
		return "", fmt.Errorf("%s: %w", from, err)
	}
	dir, err := workspace.ConfigDir(os.Getenv, os.UserHomeDir)
	if err != nil {
		return "", err
	}
	if _, err := workspace.OpenList(dir).Lookup(name); err != nil {
		if errors.Is(err, workspace.ErrUnknown) {
			return "", fmt.Errorf("%s names the workspace %q, which is not in the list of workspaces: ygg dashboard workspace list shows them, ygg dashboard workspace add <name> <dir> adds one", from, name)
		}
		return "", err
	}
	return name, nil
}

// index returns the operator's run index, or an error when there is no config folder.
func index() (*runindex.Index, error) {
	dir, err := workspace.ConfigDir(os.Getenv, os.UserHomeDir)
	if err != nil {
		return nil, err
	}
	return runindex.Open(dir), nil
}

// indexStart appends the start line of a run that run.Start began: dir is its folder, graph its graph and brief the
// file --brief named, disposable whether --disposable-clone was given. A write that fails is a warning, and changes nothing else.
func (c *command) indexStart(ws, dir, graph, brief string, leaves map[string]run.LeafRecord, disposable bool) {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	l := runindex.Line{Event: runindex.EventStart, Run: filepath.Base(dir), Workspace: ws, Dir: dir, Time: time.Now().UTC(),
		Graph: graph, Leaf: runindex.OneLeaf(leaves), Disposable: disposable}
	if brief != "" {
		l.Brief = runindex.BriefLine(brief)
	}
	place, err := placeOf(dir)
	if err != nil {
		c.indexWarn(err)
		return
	}
	setProject(&l, place)
	if s, err := run.LoadStateToRead(dir); err == nil {
		l.Reference, l.Title, l.Name = s.Reference, s.Title, s.Name
	}
	c.indexAppend(l)
}

// setProject gives the line l the operator's project of the run at place, and what is read there.
func setProject(l *runindex.Line, place runcopy.Place) {
	l.Project = ""
	if place.InCopy() {
		l.Project = place.Project
	}
	l.Org, l.Umbrella, l.Product = runindex.Chain(place.Project)
}

// placeOf is the place of the run whose records are in the folder dir (runcopy.At), or the refusal of maybeCopy.
func placeOf(dir string) (runcopy.Place, error) {
	if err := maybeCopy(runindex.ProjectOf(dir)); err != nil {
		return runcopy.Place{}, err
	}
	work, _ := copiesFolder() // "" when it is not known: the folder is then no copy
	return runcopy.At(work, dir)
}

// indexFailedStart appends the start line of a run that run.Start began and that failed (a *run.Failed): its folder
// exists, and run.json says what it can.
func (c *command) indexFailedStart(ws string, f *flags, id string) {
	project, err := filepath.Abs(f.project)
	if err != nil {
		c.indexWarn(err)
		return
	}
	dir := run.Dir(project, id)
	graph, leaves := f.graph, map[string]run.LeafRecord(nil)
	if s, err := run.LoadStateToRead(dir); err == nil {
		graph, leaves = s.Graph, s.Leaves
	}
	c.indexStart(ws, dir, graph, f.brief, leaves, f.disposable)
}

// indexEnd appends the end line of a run that is done, failed or paused (never one that stops at a gate). It carries
// the fields of the last line of the run's folder, so a run keeps the workspace its start gave it, with the leaf the
// run changed; another project's run of the same id is another folder. A run the index does not hold yet gets the
// config's workspace, when it is a name a workspace may have, else none.
func (c *command) indexEnd(r *run.Run) {
	ws := ""
	if r.Setup != nil && r.Setup.Config != nil && workspace.CheckName(r.Setup.Config.Workspace) == nil {
		ws = r.Setup.Config.Workspace
	}
	c.appendEnd(r.Dir, r.State, ws)
}

// indexEnded gives the done run s in dir an end line when a kill left it without one. A run that the index does not hold gets one
// of no workspace, since nothing but its config names it.
func (c *command) indexEnded(dir string, s *run.State) {
	if idx, err := index(); err == nil {
		if l, ok := idx.Last(dir); ok && l.Event == runindex.EventEnd {
			return
		}
	}
	c.appendEnd(dir, s, "")
}

// appendEnd appends the end line of run s, whose folder is dir. ws is the workspace of a run that the index does not hold yet.
func (c *command) appendEnd(dir string, s *run.State, ws string) {
	idx, err := index()
	if err != nil {
		c.indexWarn(err)
		return
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	l, ok := idx.Last(dir)
	if !ok {
		l = runindex.Line{Run: s.ID, Graph: s.Graph, Workspace: ws}
		if s.Brief != "" {
			l.Brief = runindex.BriefLine(s.Brief)
		}
	}
	switch place, err := placeOf(dir); {
	case err != nil && !ok:
		c.indexWarn(err)
		return
	case err == nil && (!ok || place.InCopy() && l.Project != place.Project):
		setProject(&l, place)
	}
	if s, err := run.LoadStateToRead(dir); err == nil {
		l.Reference, l.Title, l.Name = s.Reference, s.Title, s.Name
	}
	l.Event, l.Dir, l.Time, l.Leaf = runindex.EventEnd, dir, time.Now().UTC(), runindex.OneLeaf(s.Leaves)
	if err := idx.Append(l); err != nil {
		c.indexWarn(err)
	}
}

func (c *command) indexAppend(l runindex.Line) {
	idx, err := index()
	if err == nil {
		err = idx.Append(l)
	}
	if err != nil {
		c.indexWarn(err)
	}
}

func (c *command) indexWarn(err error) {
	shell.Tell(c.err, "ygg: warning: the run index was not written (%v). The run goes on as it was; "+
		"ygg dashboard workspace reindex <name> adds its runs to the index later.\n", err)
}
