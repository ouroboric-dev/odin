package run

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/ouroboric-dev/odin/internal/design"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/tree"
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

// leafDesignDir is where a leaf of a realm with leaf.ui keeps its design, from its top.
const leafDesignDir = "design"

// DesignHash is the hash that the checks of the leaf at repo compare its design/ with: the one of the run's design input,
// for every leaf, or without one the leaf's own (LeafRecord.DesignSHA256). "" is none.
func (s *State) DesignHash(repo string) string {
	if s.DesignSHA256 != "" {
		return s.DesignSHA256
	}
	return s.Leaves[repo].DesignSHA256
}

// ownDesign is the hash of the design/ that the leaf n has at commit, as design.Load gives it for a folder with these
// files, or "" when it has none that Load would take. It is an error when git cannot read the commit.
func ownDesign(ctx context.Context, n tree.Node, commit string) (string, error) {
	repo, err := git.OpenForeign(ctx, n.GitDir, n.Dir)
	if err != nil {
		return "", err
	}
	entries, err := repo.Tree(ctx, commit, leafDesignDir, git.Limits{Files: design.MaxFiles, Bytes: design.MaxBytes})
	var mode *git.ModeError
	var name *git.PathError
	var limit *git.LimitError
	if errors.As(err, &mode) || errors.As(err, &name) || errors.As(err, &limit) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	files := map[string][]byte{}
	err = repo.ReadBlobs(ctx, entries, func(e git.Entry, data []byte) error {
		files[strings.TrimPrefix(e.Name, leafDesignDir+"/")] = data
		return nil
	})
	if err != nil {
		return "", err
	}
	in, err := design.FromFiles(leafDesignDir, files)
	if err != nil {
		return "", nil // the realm's check says that there is no hash, and fails
	}
	return in.SHA256, nil
}
