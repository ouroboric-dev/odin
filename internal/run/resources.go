package run

import (
	"path/filepath"

	"github.com/ouroboric-dev/odin/internal/resources"
)

// loadResources reads and checks the operator's resource files, the folder --resources names. A resume does nothing
// yet, and neither does a run with no folder.
func (s *Setup) loadResources(o Options) error {
	if o.Resume != nil || o.Resources == "" {
		return nil
	}
	abs, err := filepath.Abs(o.Resources)
	if err != nil {
		return err
	}
	s.Resources, err = resources.Load(abs)
	return err
}
