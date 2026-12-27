package runcopy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/tree"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// A relative address is resolved as git resolves it.
func TestAgainstOriginIsGitsOwnRule(t *testing.T) {
	dir := treetest.Project(t, "engine/a")
	for _, origin := range []string{"https://host.example/o/r.git", "https://host.example/o/r.git/", "git@host.example:o/r.git", "git@host.example:r.git",
		"ssh://git@host.example/o/r.git", "/srv/git/r.git", "../near/r.git", "/srv/git/r/"} {
		for _, address := range []string{"../a.git", "./a.git", "../../p/a.git", "../a.git/", ".././a.git", "../../../a.git"} {
			run(t, dir, "config", "remote.origin.url", origin)
			run(t, dir, "config", "--file", ".gitmodules", "submodule.engine/a.url", address)
			_, _ = at(filepath.Join(dir, ".git")).Run(t.Context(), "config", "--remove-section", "submodule.engine/a")
			want, wantOK := "", true
			g := at(filepath.Join(dir, ".git"))
			g.WorkTree = dir
			if _, err := g.Run(t.Context(), "submodule", "--quiet", "init", "--", "engine/a"); err != nil {
				wantOK = false
			} else {
				want = run(t, dir, "config", "submodule.engine/a.url")
			}
			got, ok := tree.AgainstOrigin(origin, address)
			if strings.HasPrefix(want, ".:") { // git goes on where nothing is left of the host
				wantOK = false
			}
			if ok != wantOK || ok && got != want {
				t.Errorf("%s against %s is %q, %v; git has %q, %v", address, origin, got, ok, want, wantOK)
			}
		}
	}
}

func TestLeafAddress(t *testing.T) {
	const good = "https://host.example/o/r.git"
	for name, c := range map[string]struct{ origin, address, want, refused string }{
		"as it is":                       {good, "https://host.example/a.git", "https://host.example/a.git", ""},
		"relative":                       {good, "../a.git", "https://host.example/o/a.git", ""},
		"relative to a folder beside it": {"../near/r.git", "../a.git", "near/a.git", ""},
		"relative with no origin":        {"", "../a.git", "a.git", ""},
		"a remote helper":                {good, "ext::sh -c x", "", "remote helper"},
		"an option":                      {good, "-x", "", "option"},
		"another scheme":                 {good, "http://host.example/a.git", "", "not https"},
		"a token":                        {good, "https://s3cr3t@host.example/a.git", "", "password or a token"},
		"a secret":                       {good, "https://me:s3cr3t@host.example/a.git", "", "password or a token"},
		"a host that is an option":       {good, "ssh://-x/a.git", "", "option"},
		"an origin with a token":         {"https://s3cr3t@host.example/o/r.git", "../a.git", "", "origin"},
		"an origin that is a helper":     {"ext::s3cr3t/x", "../a.git", "", "origin"},
		"no address":                     {good, "", "", "empty"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := treetest.Project(t, "engine/a")
			if c.origin == "" {
				run(t, dir, "remote", "remove", "origin")
			} else {
				run(t, dir, "config", "remote.origin.url", c.origin)
			}
			run(t, dir, "config", "--file", ".gitmodules", "submodule.engine/a.url", c.address)
			run(t, dir, "commit", "-q", "-a", "-m", "an address")
			copied := &Copy{Project: dir, GitDir: filepath.Join(dir, ".git"), Start: run(t, dir, "rev-parse", "HEAD")}
			run(t, dir, "config", "--file", ".gitmodules", "submodule.engine/a.url", "https://other.example/a.git") // it does not count
			run(t, dir, "commit", "-q", "-a", "-m", "another address")
			got, err := copied.LeafAddress(t.Context(), "engine/a")
			if c.refused != "" {
				refused(t, err, c.refused)
				if strings.Contains(err.Error(), "s3cr3t") {
					t.Errorf("the refusal repeats a secret: %v", err)
				}
				return
			}
			want := c.want
			if !strings.Contains(want, "://") {
				want = filepath.Join(filepath.Dir(dir), want)
			}
			if err != nil || got != want {
				t.Errorf("the address is %q, %v; want %q", got, err, want)
			}
		})
	}
}

func TestPushFolder(t *testing.T) {
	const id = "20261226-090000-a1b2c3"
	work := t.TempDir()
	p := Place{Dir: filepath.Join(Root(work, id), "studio"), Copy: &Copy{Run: id}}
	if err := os.MkdirAll(p.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	dir, err := PushFolder(p)
	if err != nil || filepath.Dir(dir) != filepath.Join(work, "push") || !IsPushFolder(dir) {
		t.Errorf("the folder is %q, %v", dir, err)
	}
	for _, name := range []string{"x1", id, id + "-", id + "-a", "x-1"} {
		if IsPushFolder(name) {
			t.Errorf("%q passes for a folder of ygg", name)
		}
	}
	if err := os.RemoveAll(filepath.Join(work, "push")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(work, "push")); err != nil {
		t.Fatal(err)
	}
	if _, err := PushFolder(p); err == nil {
		t.Error("a link in place of push/ is taken")
	}
}
