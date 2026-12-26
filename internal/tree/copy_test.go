package tree_test // runcopy finds runs, and internal/run imports this package

import (
	"os"
	"path/filepath"
	"strings"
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
	aside := filepath.Join(work, "aside")
	if err := os.CopyFS(filepath.Join(aside, c.Run), os.DirFS(filepath.Dir(copied))); err != nil {
		t.Fatal(err)
	}
	if _, _, err := tree.FindRoot(t.Context(), filepath.Join(aside, c.Run, c.Name)); err == nil {
		t.Error("a folder that is not in runs is the copy of a run")
	}
	for name, body := range map[string]string{
		"another folder's": `{"version": 1, "run": "20261225-120000-aaaaaa", "name": "other"}`,
		"another run's":    `{"version": 1, "run": "20261225-120000-bbbbbb", "name": "` + c.Name + `"}`,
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

// In a run's copy the git folder of a project is a real folder .git, and that of a leaf is in the one of its project. Anywhere else, and
// for a leaf, a folder .git is what somebody put there.
func TestTheGitFolderOfANestedUmbrella(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	company := treetest.Build(t, treetest.Deep())
	if _, err := git.Run(t.Context(), company, "submodule", "update", "-q", "--init", "--recursive"); err != nil {
		t.Fatal(err)
	}
	const gallery, backend, api = "projects/gallery", "projects/gallery/services/backend", "projects/gallery/services/backend/repos/api"
	work := t.TempDir()
	c, _, err := runcopy.Make(t.Context(), runcopy.Spec{Work: work, Run: "20261225-120000-aaaaaa", Project: company, Nested: true})
	if err != nil {
		t.Fatal(err)
	}
	copied := filepath.Join(runcopy.Root(work, c.Run), c.Name)
	inCopy := []string{".git", gallery + "/.git", backend + "/.git", backend + "/.git/modules/repos/api"}
	inCheckout := []string{".git", ".git/modules/" + gallery, ".git/modules/" + gallery + "/modules/services/backend", ".git/modules/" + gallery + "/modules/services/backend/modules/repos/api"}
	want := func(when, root string, gitDirs []string) {
		t.Helper()
		nodes, err := tree.Resolve(t.Context(), root, api)
		if err != nil || len(nodes) != len(gitDirs) {
			t.Fatalf("%s: Resolve() = %+v, %v", when, nodes, err)
		}
		walked := map[string]string{}
		if err := tree.Walk(t.Context(), root, func(n tree.Node) error { walked[n.Path] = n.GitDir; return nil }); err != nil {
			t.Fatal(err)
		}
		for i, n := range nodes {
			if at := filepath.Join(root, gitDirs[i]); n.GitDir != at || !n.Present || walked[n.Path] != at {
				t.Errorf("%s: the git folder of %q is %s, and %s in Walk; want %s", when, n.Path, n.GitDir, walked[n.Path], at)
			}
		}
	}
	want("in the copy", copied, inCopy)
	want("in the checkout", company, inCheckout)
	if root, rel, err := tree.FindRoot(t.Context(), filepath.Join(copied, api)); err != nil || root != copied || rel != api {
		t.Errorf("FindRoot() = %s, %q, %v", root, rel, err)
	}

	// planted puts a repository in the place of the .git of path.
	planted := func(root, path string) {
		t.Helper()
		dir := filepath.Join(root, path)
		if err := os.RemoveAll(filepath.Join(dir, ".git")); err != nil {
			t.Fatal(err)
		}
		if _, err := git.Run(t.Context(), dir, "init", "-q"); err != nil {
			t.Fatal(err)
		}
	}
	planted(copied, api)
	want("a folder .git in a leaf of the copy", copied, inCopy)
	planted(company, api)
	want("a folder .git in a leaf of the checkout", company, inCheckout)
	planted(company, backend)
	want("a folder .git in a project of the checkout", company, inCheckout)

	// What is no folder leads nowhere, and nothing is fetched in its place.
	own := filepath.Join(copied, backend, ".git")
	if err := os.Rename(own, own+".moved"); err != nil {
		t.Fatal(err)
	}
	for name, put := range map[string]func() error{
		"a file":  func() error { return os.WriteFile(own, []byte("gitdir: .git.moved\n"), 0o600) },
		"a link":  func() error { return os.Symlink(own+".moved", own) },
		"nothing": func() error { return nil },
	} {
		if err := put(); err != nil {
			t.Fatal(err)
		}
		if nodes, err := tree.Resolve(t.Context(), copied, api); err == nil || !strings.Contains(err.Error(), own) {
			t.Errorf("%s in place of the git folder of a project of the copy: Resolve() = %+v, %v", name, nodes, err)
		}
		if err := os.RemoveAll(own); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Lstat(filepath.Join(copied, gallery, ".git", "modules", "services", "backend")); err == nil {
		t.Error("the project was fetched into the git folder of the one above it")
	}
	if err := os.Rename(own+".moved", own); err != nil {
		t.Fatal(err)
	}

	// Neither is a leaf that the copy lacks.
	leaf := filepath.Join(own, "modules", "repos", "api")
	if err := os.Rename(leaf, leaf+".moved"); err != nil {
		t.Fatal(err)
	}
	if nodes, err := tree.Resolve(t.Context(), copied, api); err == nil || !strings.Contains(err.Error(), leaf) {
		t.Errorf("a leaf that the copy lacks: Resolve() = %+v, %v", nodes, err)
	}
	if _, err := os.Lstat(leaf); err == nil {
		t.Error("the leaf was fetched")
	}
	if err := os.Rename(leaf+".moved", leaf); err != nil {
		t.Fatal(err)
	}
	want("put back", copied, inCopy)

	// A link on the way to a project leads nowhere either, and nor does one that GitDirIn meets.
	for _, link := range []string{"projects", gallery, gallery + "/services", backend} {
		at := filepath.Join(copied, link)
		if err := os.Rename(at, at+".moved"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(at+".moved", at); err != nil {
			t.Fatal(err)
		}
		if nodes, err := tree.Resolve(t.Context(), copied, api); err == nil || !strings.Contains(err.Error(), at+" is not a folder") {
			t.Errorf("a link at %s: Resolve() = %+v, %v", link, nodes, err)
		}
		if dir, err := c.GitDirIn(copied, api); err == nil || !strings.Contains(err.Error(), at+" is a symbolic link") {
			t.Errorf("a link at %s: GitDirIn() = %s, %v", link, dir, err)
		}
		if err := os.Remove(at); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(at+".moved", at); err != nil {
			t.Fatal(err)
		}
	}
}
