package run

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// mustGit runs git in dir and returns its trimmed output.
func mustGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	if dir == "" {
		t.Fatal("no folder: git would work in the repository of this test")
	}
	out, err := git.Run(ctx, dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// writeFiles writes files, by path under dir.
func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	if dir == "" {
		t.Fatal("no folder: the files would go beside this test")
	}
	for p, body := range files {
		f := filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// The named test (CG-T09): the input project is the project's committed files, the umbrella's and each listed leaf's at
// the commit the umbrella records, as the grade's export takes them. An untracked file and an ignored .env, in the
// umbrella and in the leaf, a leaf commit the umbrella does not record yet, an unlisted submodule and every .git stay
// out of it.
func TestTheProjectCopyHoldsOnlyCommittedFilesOfListedLeaves(t *testing.T) {
	t.Parallel()
	leaf := treetest.Node{Owner: "ouroboric-dev", Visibility: gungnir.VisibilityPrivate, Leaf: true,
		Files: map[string]string{".gitignore": ".env\n", "main.go": "package main\n"}}
	project := treetest.Build(t, treetest.Node{Owner: "ouroboric-dev", Visibility: gungnir.VisibilityPrivate,
		Children: map[string]treetest.Node{"repos/app": leaf}, Plain: []string{"assets"}})
	writeFiles(t, project, map[string]string{".gitignore": ".env\n", "README.md": "# Example Studio\n"})
	mustGit(t, project, "add", ".gitignore", "README.md")
	mustGit(t, project, "commit", "-q", "-m", "a readme")
	realm := toySandbox(t)
	h := Hooks{NewSandbox: func(*SandboxSetup, string) (gungnir.Sandbox, error) { return &sandboxfake.Sandbox{}, nil }}
	r, err := Start(ctx, Options{Project: project, Config: sandboxConfig(t, "{ agent: scripted, model: none, options: { script: "+filepath.Join(realm, "script.yaml")+" } }", ""), Graph: realm, Hooks: h})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	app := filepath.Join(r.Project, "repos", "app")
	recorded := mustGit(t, r.Project, "rev-parse", "HEAD:repos/app")
	umbrella := mustGit(t, r.Project, "rev-parse", "HEAD")
	// A leaf commit the umbrella does not record yet, then what neither repo committed.
	writeFiles(t, app, map[string]string{"later.go": "package main\n"})
	mustGit(t, app, "add", "later.go")
	mustGit(t, app, "commit", "-q", "-m", "not recorded yet")
	writeFiles(t, r.Project, map[string]string{".env": "SECRET=umbrella\n", "stray.txt": "not added\n"})
	writeFiles(t, app, map[string]string{".env": "SECRET=leaf\n", "stray.txt": "not added\n", "main.go": "package main // edited\n"})

	dst := filepath.Join(t.TempDir(), "project")
	gotUmbrella, leaves, err := r.ExportProject(ctx, dst)
	if err != nil {
		t.Fatalf("ExportProject() = %v", err)
	}
	if gotUmbrella != umbrella {
		t.Errorf("the umbrella's commit = %q, want HEAD, %s", gotUmbrella, umbrella)
	}
	if !maps.Equal(leaves, map[string]string{"repos/app": recorded}) {
		t.Errorf("the leaves = %v, want repos/app at the commit the umbrella records, %s", leaves, recorded)
	}
	var files []string
	filepath.WalkDir(dst, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(dst, p)
		if d.Name() == ".git" {
			t.Errorf("the copy holds %s", rel)
		}
		if !d.IsDir() {
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	slices.Sort(files)
	want := []string{".gitignore", ".gitmodules", "README.md", "repos/app/.gitignore", "repos/app/README.md", "repos/app/main.go", "umbrella.yaml"}
	if !slices.Equal(files, want) {
		t.Errorf("the copy holds %v, want %v", files, want)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "repos/app/main.go")); string(b) != "package main\n" {
		t.Errorf("repos/app/main.go = %q, want the committed file", b)
	}
	if entries, err := os.ReadDir(filepath.Join(dst, "assets")); err == nil && len(entries) > 0 {
		t.Errorf("the unlisted submodule assets is in the copy: %v", entries)
	}
}

// A project over the cap is refused with its size, its file count and the cap.
func TestTheProjectCopyErrorNamesTheSizeTheCountAndTheCap(t *testing.T) {
	t.Parallel()
	err := &ProjectTooLargeError{Bytes: 70 << 20, Files: 12, MaxBytes: MaxProjectBytes, MaxFiles: MaxProjectFiles}
	for _, want := range []string{"73400320 bytes", "12 files", "67108864 bytes", "10000 files"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q lacks %q", err.Error(), want)
		}
	}
}
