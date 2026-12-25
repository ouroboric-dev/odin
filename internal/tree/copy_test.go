package tree_test // runcopy finds runs, and internal/run imports this package

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/tree"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

func TestACopyIsTheRootOfItsTree(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	company := treetest.Build(t, treetest.Standard())
	if _, err := tree.Resolve(t.Context(), company, "projects/gallery/repos/api"); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(company, "projects", "gallery") // its umbrella.yaml has no root: true
	work := filepath.Join(company, "projects")               // so an umbrella that does not list the copy lies above it
	c, _, err := runcopy.Make(t.Context(), runcopy.Spec{Work: work, Run: "20261225-120000-aaaaaa", Project: project})
	if err != nil {
		t.Fatal(err)
	}
	copied := filepath.Join(runcopy.Root(work, c.Run), c.Name)
	for dir, rel := range map[string]string{copied: "", filepath.Join(copied, "repos", "api"): "repos/api"} {
		if root, at, err := tree.FindRoot(t.Context(), dir); err != nil || root != copied || at != rel {
			t.Errorf("FindRoot(%s) = %s, %q, %v; want %s, %q", dir, root, at, err, copied, rel)
		}
	}
	for _, rel := range []string{"repos/api", "repos/web"} {
		nodes, err := tree.Resolve(t.Context(), copied, rel)
		if err != nil || len(nodes) != 2 || nodes[0].Dir != copied || nodes[1].Path != rel || nodes[1].GitDir != filepath.Join(copied, ".git", "modules", rel) {
			t.Errorf("Resolve(%s) = %+v, %v", rel, nodes, err)
		}
	}
	if st, err := git.Run(t.Context(), copied, "status", "--porcelain"); err != nil || st != "" {
		t.Errorf("the copy is not clean: %q, %v", st, err)
	}

	note := filepath.Join(filepath.Dir(copied), runcopy.File)
	for name, body := range map[string]string{
		"another folder's": `{"version": 1, "run": "20261225-120000-aaaaaa", "name": "other"}`,
		"no note of Odin":  `{"name": "` + c.Name + `"}`,
		"not JSON":         "copy",
	} {
		if err := os.WriteFile(note, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := tree.FindRoot(t.Context(), copied); err == nil {
			t.Errorf("a copy.json that is %s makes a root", name)
		}
	}
	if err := os.Remove(note); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(note, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := tree.FindRoot(t.Context(), copied)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a named pipe beside a folder makes it a root")
		}
	case <-time.After(5 * time.Second):
		t.Error("a named pipe for copy.json is waited for")
		if f, err := os.OpenFile(note, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil { // it ends
			_ = f.Close()
		}
	}
	if err := os.Remove(note); err != nil {
		t.Fatal(err)
	}
	if _, _, err := tree.FindRoot(t.Context(), copied); err == nil {
		t.Error("a folder with no copy.json beside it is a root")
	}
	if _, err := tree.Resolve(t.Context(), copied, "repos/api"); err == nil {
		t.Error("Resolve takes a folder with no copy.json beside it as a root")
	}
}
