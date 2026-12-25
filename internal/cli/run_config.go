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

// runConfig is the path of the factory.yaml a new run reads: the one --config names, else the current folder's, else
// the work folder's. Only a file that is not there is passed over: a factory.yaml in the current folder that cannot be
// read or does not load is the run's to refuse, and never a reason to read the other.
func runConfig(f *flags) (string, error) {
	if f.set["config"] {
		return f.config, nil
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
