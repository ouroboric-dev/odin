package runclean

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/runindex"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// The copy that ygg makes goes whole: a project with a leaf, whose git objects nobody may write.
func TestARealCopyGoes(t *testing.T) {
	t.Parallel()
	project, work := treetest.Project(t, "repos/api"), t.TempDir()
	c, _, err := runcopy.Make(t.Context(), runcopy.Spec{Work: work, Run: idA, Project: project})
	if err != nil {
		t.Fatal(err)
	}
	root := runcopy.Root(work, idA)
	copied := filepath.Join(root, c.Name)
	if _, err := os.Stat(filepath.Join(copied, "repos", "api", "README.md")); err != nil {
		t.Fatalf("the copy has no leaf: %v", err)
	}
	locked := 0 // git's files that nobody may write
	if err := filepath.WalkDir(copied, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if info, err := d.Info(); err == nil && info.Mode()&0o222 == 0 {
				locked++
			}
		}
		return err
	}); err != nil || locked == 0 {
		t.Fatalf("the copy has %d read-only files, %v", locked, err)
	}
	a := addRun(t, copied, idA, false)
	ix, probe, before := index(t, a), NewProbe(), snapshot(t, project)
	p, err := Make([]runindex.Ref{a}, Request{Dirs: []string{a.Dir}, Level: Run, Work: work, DiscardUnpushed: true, NoContainers: true}, probe)
	if err != nil {
		t.Fatal(err)
	}
	ok(t, p.Decisions[0])
	gone, err := Apply(p, ix, probe, func(string) error { return nil })
	if err != nil || !slices.Equal(gone, []string{a.Dir}) {
		t.Fatalf("removed %q, %v", gone, err)
	}
	if _, err := os.Lstat(root); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the copy is still there: %v", err)
	}
	sameSnap(t, "the operator's project", snapshot(t, project), before)
}
