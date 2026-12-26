package remote

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/git"
)

// Odin creates a repository on this machine only: never on GitHub, nor on any other host.

func TestANewRepositoryIsOnThisMachineOnly(t *testing.T) {
	_, parent := gallery(t)
	if err := NewLocal(parent).Create(ctx, blog()); err != nil {
		t.Fatal(err)
	}
	if url, err := git.Run(ctx, parent.Dir, "config", "-f", ".gitmodules", "submodule.repos/blog.url"); err != nil || url != "./repos/blog" {
		t.Errorf("the project records the leaf at %q, %v; want the path in the project", url, err)
	}
	if remotes, err := git.Run(ctx, filepath.Join(parent.Dir, "repos", "blog"), "remote"); err != nil || remotes != "" {
		t.Errorf("the leaf has the remotes %q, %v; want none", remotes, err)
	}
}

// This package holds the one remote there is, and no code of Odin pushes or starts the command of a host.
func TestOdinHasNoRemoteOfAHost(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if n := e.Name(); strings.HasSuffix(n, ".go") && !strings.HasSuffix(n, "_test.go") && n != "local.go" {
			t.Errorf("%s: a new remote? Only a person decides that Odin creates repositories elsewhere", n)
		}
	}
	files := 0
	for _, dir := range []string{"../../internal", "../../cmd"} {
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return err
			}
			files++
			b, err := os.ReadFile(p)
			for _, word := range []string{`"push"`, `"gh"`, `"glab"`, "api.github.com"} {
				if word == `"push"` && filepath.ToSlash(p) == "../../internal/runcopy/list.go" {
					continue // the name of a folder
				}
				if strings.Contains(string(b), word) {
					t.Errorf("%s holds %s", p, word)
				}
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if files < 100 {
		t.Errorf("only %d files were looked at", files)
	}
}
