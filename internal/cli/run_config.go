package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/engineenv"
	projects "github.com/ouroboric-dev/odin/internal/project"
	"github.com/ouroboric-dev/odin/internal/run"
)

// runProject is the project of a new run: the folder --project names, else the nearest one at or above the current
// folder. Its project file is loaded here, so that one that cannot be read is refused by its name: tree.FindRoot takes
// a link to nothing for a plain folder.
func runProject(f *flags) (string, error) {
	var dir string
	var err error
	if f.set["project"] {
		dir, err = projects.At(f.project)
	} else if dir, err = projects.Find("."); err != nil {
		err = fmt.Errorf("%w; give --project", err)
	}
	if err != nil {
		return "", err
	}
	if _, err := schema.LoadUmbrella(dir); err != nil {
		return "", err
	}
	return dir, nil
}

// foundConfig is the path of the factory.yaml a command reads: the one --config names, else the current
// folder's, else the work folder's, as ygg run takes it (run-copy T007). Only a file that is not there is
// passed over: a factory.yaml in the current folder that cannot be read or does not load is the command's
// to refuse, and never a reason to read the other.
func foundConfig(named bool, config string) (string, error) {
	if named {
		return config, nil
	}
	here, err := filepath.Abs("factory.yaml")
	if err != nil {
		return "", err
	}
	if !missing(here) {
		return here, nil
	}
	work, err := engineenv.WorkFolder(os.Getenv, os.UserHomeDir)
	if err != nil {
		return "", fmt.Errorf("there is no %s, and no work folder to look in (%w): run ygg init, or give --config", here, err)
	}
	inWork := filepath.Join(work, "factory.yaml")
	if inWork == here {
		return "", fmt.Errorf("there is no %s, in the current folder, which is the work folder too; give --config", here)
	}
	if missing(inWork) {
		return "", fmt.Errorf("there is no factory.yaml: neither %s nor %s is there; give --config", here, inWork)
	}
	return inWork, nil
}

// missing reports whether nothing is at path. A link to nothing is something.
func missing(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, fs.ErrNotExist)
}

// asItIs is the way on that a refusal of a config that was found, and not named, gives.
const asItIs = "name it with --config <path> to use it as it is"

// continued settles the config that a command goes on with in run id, before it decides or sends anything: the one that
// --config names, which the run then records, else the run's own (run.KeptConfig). Until done is called, the command parses
// the bytes that were checked.
func (c *command) continued(f *flags, id string) (done func(), err error) {
	if f.set["config"] {
		f.config, err = filepath.Abs(f.config)
		return func() {}, err
	}
	if !run.ValidID(id) {
		return func() {}, nil
	}
	s, err := run.LoadState(run.Dir(f.project, id))
	if err != nil {
		return func() {}, nil //nolint:nilerr // run.Open refuses a run that cannot be read, in its own words
	}
	f.config = s.ConfigPath
	if done, err = run.KeptConfig(s); err != nil {
		return nil, fmt.Errorf("%w; put it back, or name it with --config <path> to go on with the change", err)
	}
	return done, nil
}
