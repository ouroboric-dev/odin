package run

import (
	"errors"
	"path/filepath"

	"github.com/ouroboric-dev/odin/internal/resources"
)

// resourcesDir is where the project keeps its run's copy of the resource files, from the project.
const resourcesDir = ".factory/resources"

// ResourcesDir is the project's copy of the resource files of its run, which only Odin writes.
func ResourcesDir(project string) string { return filepath.Join(project, resourcesDir) }

// loadResources reads and checks the operator's resource files, the folder --resources names, or, on a resume, the
// project's copy. A run with no folder has none, and a resume of a run that started with none reads none.
func (s *Setup) loadResources(o Options) error {
	if o.Resume != nil {
		if o.Resume.ResourcesSHA256 == "" {
			return nil
		}
		var err error
		if s.Resources, err = resources.Load(filepath.Join(s.Project.Dir, resourcesDir)); err != nil {
			return errors.Join(errors.New("the resource files changed since the run started; start a new run"), err)
		}
		return nil
	}
	if o.Resources == "" {
		return nil
	}
	abs, err := filepath.Abs(o.Resources)
	if err != nil {
		return err
	}
	s.Resources, err = resources.Load(abs)
	return err
}
