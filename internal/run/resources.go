package run

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ouroboric-dev/gleipnir/scan"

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

// scanResources scans the listed resource files for secrets in a scratch sandbox, before any session reads them. A
// run with no sandbox accepts the files unscanned, as a checkpoint does. The sandbox and its folder are gone after.
func (r *Run) scanResources(ctx context.Context) error {
	in := r.Setup.Resources
	if in == nil || r.Sandbox == nil {
		return nil
	}
	const node = "resources-scan"
	dir := r.ScratchDir(node)
	err := r.scanResourceFiles(ctx, node)
	// The sandbox is down and the folder gone whatever the scan said.
	downErr := r.DownSandbox(ctx, "scratch/"+node)
	rmErr := os.RemoveAll(dir)
	var found *scan.FoundError
	switch {
	case errors.As(err, &found):
		lines := make([]string, 0, len(found.Findings))
		for _, f := range found.Findings {
			lines = append(lines, fmt.Sprintf("resources: a secret (rule %s) in %s:%d", f.Rule, f.File, f.Line))
		}
		return errors.New(strings.Join(lines, "\n"))
	case err != nil:
		return fmt.Errorf("resources: the secret scan of the resource files could not run: %w", err)
	case downErr != nil || rmErr != nil:
		return fmt.Errorf("resources: the secret scan of the resource files could not run: %w", errors.Join(downErr, rmErr))
	}
	return nil
}

func (r *Run) scanResourceFiles(ctx context.Context, node string) error {
	in := r.Setup.Resources
	if err := in.Write(r.ScratchDir(node), "."); err != nil {
		return err
	}
	runner, err := r.ScratchRunner(ctx, node, node)
	if err != nil {
		return err
	}
	var paths []string
	for _, e := range in.Entries() {
		paths = append(paths, e.Path)
	}
	return scan.Run(ctx, runner, paths)
}
