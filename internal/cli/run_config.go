package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/ouroboric-dev/odin/internal/engineenv"
	projects "github.com/ouroboric-dev/odin/internal/project"
)

// runProject is the project of a new run: the folder --project names, else the nearest one at or above the current
// folder.
func runProject(f *flags) (string, error) {
	if f.set["project"] {
		return projects.At(f.project)
	}
	dir, err := projects.Find(".")
	if err != nil {
		return "", fmt.Errorf("%w; give --project", err)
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
