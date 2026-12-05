package run

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/ouroboric-dev/odin/internal/design"
)

// designDir is where the project keeps its run's copy of the design input, from the project (spec §4.1).
const designDir = ".factory/design"

// DesignDir is the project's copy of the design input of its run, which only Odin writes.
func DesignDir(project string) string { return filepath.Join(project, designDir) }

// loadDesign reads and checks the run's design input: the folder the operator named, or, on a resume, the project's
// copy. A graph pack that declares it needs one is refused without it, before any session starts (spec §4.1).
func (s *Setup) loadDesign(o Options) error {
	dir := o.Design
	if o.Resume != nil {
		if o.Resume.DesignSHA256 == "" {
			return nil
		}
		dir = filepath.Join(s.Project.Dir, designDir)
	}
	if dir == "" {
		if s.GraphPack.Pack.DesignInput {
			return fmt.Errorf("the graph %s needs a design input: name the folder of the company's identity (tokens.json, tokens.css, fonts.css, the fonts, logo/ and reference/) with --design", s.GraphPack.Name)
		}
		return nil
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if s.Design, err = design.Load(abs); err != nil {
		if o.Resume != nil {
			return errors.Join(errors.New("the design input changed since the run started; start a new run"), err)
		}
		return err
	}
	return nil
}
