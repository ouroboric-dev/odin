package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/ouroboric-dev/odin/internal/engineenv"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
)

// commandLine is the command line that a person gave, with the positional arguments and no flag, for them to give again.
func commandLine(name string, pos ...string) string {
	words := []string{"ygg", name}
	for _, p := range pos {
		words = append(words, run.ShellWord(p))
	}
	return strings.Join(words, " ")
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
// when named is false. When more than one project holds the run, the refusal gives line with each. A config.yaml that is missing or cannot be read hides no run in place: the
// refusal of a run that is found nowhere says why the work folder was not looked into. A run in place that is taken for the
// current folder while the work folder gives no answer is said in one line, since a session may have written it.
func (c *command) runPlace(line, project string, named bool, id string) (runcopy.Place, error) {
	if !run.ValidID(id) {
		return runcopy.Place{Dir: project, Project: project}, nil
	}
	var why error
	work, unknown := engineenv.WorkFolder(os.Getenv, os.UserHomeDir)
	if unknown != nil {
		work = ""
		if !errors.Is(unknown, fs.ErrNotExist) {
			why = fmt.Errorf("the work folder is not known: %w", unknown)
		}
	}
	place, err := runcopy.FindRun(work, project, named, id)
	if why != nil && errors.Is(err, runcopy.ErrNoRun) {
		err = fmt.Errorf("%w; %w", err, why)
	}
	var unsure *runcopy.UnsureError
	if errors.As(err, &unsure) {
		again := ""
		for _, dir := range unsure.Dirs {
			again += "\n  " + line + " --project " + run.ShellWord(dir)
		}
		err = fmt.Errorf("%w. With the other flags that you gave:%s", err, again)
	}
	if err == nil && !named && !place.InCopy() {
		reason := ""
		if unknown != nil {
			reason = fmt.Sprintf("the work folder was not looked into for a copy of it (%s)", shown(unknown.Error()))
		} else if root := runcopy.Unfinished(work, id); root != "" {
			reason = fmt.Sprintf("%s holds an unfinished copy of it, with no %s", shown(root), runcopy.File)
		}
		if reason != "" {
			fmt.Fprintf(c.err, "ygg: warning: run %s is taken from %s, which may have been written by a run: %s. --project names the project of the run that you mean.\n",
				id, run.ShellWord(place.Dir), reason)
		}
	}
	return place, err
}
