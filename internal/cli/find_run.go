package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ouroboric-dev/odin/internal/engineenv"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// commandLine is the words of the command line that a person gave, with the positional arguments and no flag, for them to give
// again.
func commandLine(name string, pos ...string) []string {
	return slices.Concat([]string{"ygg"}, strings.Fields(name), pos)
}

// named is the folder that a printed command for f's run names with --project (run.State.CommandProject): a run in place
// that this command found with --project. A run in a copy is found by its id, from anywhere.
func (f *flags) named() string {
	if !f.set["project"] || f.place.InCopy() {
		return ""
	}
	return f.place.Dir
}

// findRun makes f.project the folder that holds the records of run id, so that a command with a run id works from any
// folder. What is not a run id is left for the command to refuse, in its own words.
func (c *command) findRun(f *flags, id string) (err error) {
	f.place, err = c.runPlace(f.command, f.project, f.set["project"], id)
	if err == nil {
		f.project = f.place.Dir
	}
	return err
}

// runPlace is the place of run id (runcopy.FindRun): project is what --project names, or its default, the current folder,
// when named is false. When more than one project holds the run, the refusal gives line with each. A config.yaml that is
// missing or cannot be read hides no run in place, but for one that may be in a copy (maybeCopy): the refusal of a run that
// is found nowhere says why the work folder was not looked into. A run in place that is taken for the current folder while
// the work folder gives no answer is said in one line, since a session may have written it.
func (c *command) runPlace(line []string, project string, named bool, id string) (runcopy.Place, error) {
	if !run.ValidID(id) {
		return runcopy.Place{Dir: project, Project: project}, nil
	}
	work, why := copiesFolder()
	place, err := runcopy.FindRun(work, project, named, id)
	if err == nil && place.InCopy() {
		if why := runcopy.NoRun(work, id); why != "" {
			return runcopy.Place{}, errors.New(why)
		}
	}
	if why != nil && errors.Is(err, runcopy.ErrNoRun) {
		err = fmt.Errorf("%w; %w", err, why)
	}
	var unsure *runcopy.UnsureError
	if errors.As(err, &unsure) {
		again := ""
		for _, dir := range unsure.Dirs {
			again += "\n  " + shell.Line(slices.Concat(line, []string{"--project", dir})...)
		}
		err = fmt.Errorf("%w. With the other flags that you gave:%s", err, again)
	}
	if err == nil && !place.InCopy() {
		if err := maybeCopy(place.Dir); err != nil {
			return runcopy.Place{}, err
		}
	}
	if err == nil && !named && !place.InCopy() {
		reason := ""
		if work == "" {
			_, unknown := engineenv.WorkFolder(os.Getenv, os.UserHomeDir) // a missing config.yaml too
			reason = fmt.Sprintf("the work folder was not looked into for a copy of it (%s)", shown(fmt.Sprint(unknown)))
		} else if root := runcopy.Unfinished(work, id); root != "" {
			reason = fmt.Sprintf("%s holds an unfinished copy of it, with no %s", shown(root), runcopy.File)
		}
		if reason != "" {
			fmt.Fprintf(c.err, "ygg: warning: run %s is taken from %s, which may have been written by a run: %s. --project names the project of the run that you mean.\n",
				id, shown(place.Dir), reason)
		}
	}
	return place, err
}

// maybeCopy refuses the folder dir, which holds a run's records, when a copy.json stands beside it and the work folder is not
// known: it may be a copy, whose project cannot be told, and it must not pass for a project of its own.
func maybeCopy(dir string) error {
	_, unknown := engineenv.WorkFolder(os.Getenv, os.UserHomeDir)
	if unknown == nil {
		return nil
	}
	note := filepath.Join(runcopy.Beside(dir), runcopy.File)
	if _, err := os.Lstat(note); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return fmt.Errorf("%s may be a run's copy of a project, since %s is beside it, and which project cannot be told, since the work folder is not known (%v): "+
		"give config.yaml a line folder: with the work folder", dir, note, unknown)
}

// copiesFolder is the operator's work folder, whose runs/ holds the copies that runs work in, "" when no config.yaml names
// one. One that cannot be read is an error, with "" too.
func copiesFolder() (string, error) {
	work, err := engineenv.WorkFolder(os.Getenv, os.UserHomeDir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("the work folder is not known: %w", err)
	}
	return work, nil
}

// runsOf is the runs of the project at that folder, in place and in copies (runcopy.RunsOf), and what may hide others: a
// config.yaml or a copy.json that cannot be read.
func runsOf(project string) (runs []runcopy.Run, hidden []error, err error) {
	work, err := copiesFolder()
	if err != nil {
		hidden = append(hidden, err)
	}
	runs, unread, err := runcopy.RunsOf(work, project)
	for _, u := range unread {
		hidden = append(hidden, u.Err)
	}
	return runs, hidden, err
}

// projectRuns is runsOf, with one warning for each thing that may hide a run, however many projects the command reads.
func (c *command) projectRuns(project string) ([]runcopy.Run, error) {
	runs, hidden, err := runsOf(project)
	for _, h := range hidden {
		if c.warned[h.Error()] {
			continue
		}
		if c.warned == nil {
			c.warned = map[string]bool{}
		}
		c.warned[h.Error()] = true
		fmt.Fprintf(c.err, "ygg: warning: a run may be missing here: %s\n", shown(h.Error()))
	}
	return runs, err
}
