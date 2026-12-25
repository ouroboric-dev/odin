package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/ouroboric-dev/odin/internal/engineenv"
	projects "github.com/ouroboric-dev/odin/internal/project"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
)

// findRun makes f.project the folder that holds the records of run id, so that a command with a run id works from any
// folder. What is not a run id is left for the command to refuse, in its own words.
func (c *command) findRun(f *flags, id string) (err error) {
	f.place, err = runPlace(f.project, f.set["project"], id)
	if err == nil {
		f.project = f.place.Dir
	}
	return err
}

// runPlace is the place of run id (runcopy.FindRun): project is what --project names, or its default when named is
// false, for which the nearest project stands. A config.yaml that is missing or cannot be read hides no run in place: the
// refusal of a run that is found nowhere says why the work folder was not looked into.
func runPlace(project string, named bool, id string) (runcopy.Place, error) {
	if !run.ValidID(id) {
		return runcopy.Place{Dir: project, Project: project}, nil
	}
	var why []error
	if !named {
		if nearest, err := projects.Find(project); err == nil {
			project = nearest
		} else if !errors.Is(err, projects.ErrNone) {
			why = append(why, err)
		}
	}
	work, err := engineenv.WorkFolder(os.Getenv, os.UserHomeDir)
	if err != nil {
		work = ""
		if !errors.Is(err, fs.ErrNotExist) {
			why = append(why, fmt.Errorf("the work folder is not known: %w", err))
		}
	}
	place, err := runcopy.FindRun(work, project, named, id)
	if errors.Is(err, runcopy.ErrNoRun) {
		for _, w := range why {
			err = fmt.Errorf("%w; %w", err, w)
		}
	}
	return place, err
}
