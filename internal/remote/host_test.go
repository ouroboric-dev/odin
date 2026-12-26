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

// This package holds the one remote there is, and no code of Odin starts the command of a host. One function pushes,
// git.PushAsOperator, for ygg run push alone, which a person runs (change run-copy-and-single-repository, R17). Each word below stands
// in the files that are named, as often as that, and in no other: a new one is a new way to push, which a person decides.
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
	known := map[string]map[string]int{
		`"push"`: {
			"internal/git/operator.go":  1, // the push
			"internal/cli/groups.go":    1, // the name of the command
			"internal/delivery/push.go": 2, // commands that are printed for a person
			"internal/runcopy/push.go":  1, // the name of a folder
		},
		"PushAsOperator(": {"internal/git/operator.go": 1, "internal/delivery/push.go": 1},
		"OpenPush(":       {"internal/delivery/push.go": 1, "internal/cli/push.go": 1},
		"runPush":         {"internal/cli/push.go": 2, "internal/cli/groups.go": 1}, // the comment, the function and the command
		`"gh"`:            {}, `"glab"`: {}, "api.github.com": {},
	}
	files := 0
	for _, dir := range []string{"../../internal", "../../cmd"} {
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return err
			}
			files++
			b, err := os.ReadFile(p)
			for word, in := range known {
				if n, want := strings.Count(string(b), word), in[strings.TrimPrefix(filepath.ToSlash(p), "../../")]; n != want {
					t.Errorf("%s holds %s %d time(s), want %d", p, word, n, want)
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
