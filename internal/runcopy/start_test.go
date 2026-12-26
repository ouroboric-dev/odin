package runcopy

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// run is git in dir, as Odin runs it.
func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git.Run(t.Context(), dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

// commit writes file in the repository dir, commits it and returns the commit.
func commit(t *testing.T, dir, file, body string) string {
	t.Helper()
	put(t, filepath.Join(dir, file), body)
	run(t, dir, "add", "--", file)
	run(t, dir, "commit", "-q", "-m", "change "+file)
	return run(t, dir, "rev-parse", "HEAD")
}

// refused fails the test unless err holds each of words.
func refused(t *testing.T, err error, words ...string) {
	t.Helper()
	if err == nil {
		t.Errorf("no refusal; want one with %q", words)
		return
	}
	for _, w := range words {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("the refusal %q does not hold %q", err, w)
		}
	}
}

func TestStart(t *testing.T) {
	t.Parallel()
	// trunk is a project whose origin names trunk, with one commit more on the local trunk, on the branch wip.
	trunk := func(t *testing.T) (dir, ahead string) {
		dir = treetest.Project(t)
		run(t, dir, "branch", "-m", "main", "trunk")
		run(t, dir, "update-ref", "refs/remotes/origin/trunk", "HEAD")
		run(t, dir, "update-ref", "-d", "refs/remotes/origin/main")
		run(t, dir, "symbolic-ref", originHead, "refs/remotes/origin/trunk")
		ahead = commit(t, dir, "a.txt", "a\n")
		run(t, dir, "checkout", "-q", "-b", "wip")
		commit(t, dir, "b.txt", "b\n")
		return dir, ahead
	}
	good := func(t *testing.T, dir, from, branch, commit string) {
		t.Helper()
		if b, c, err := Start(t.Context(), dir, from); err != nil || b != branch || c != commit {
			t.Errorf("Start(from %q) = %q, %s, %v; want %q, %s", from, b, c, err, branch, commit)
		}
	}
	bad := func(t *testing.T, dir, from string, words ...string) {
		t.Helper()
		_, _, err := Start(t.Context(), dir, from)
		refused(t, err, words...)
	}

	t.Run("the default branch of origin, the local one first", func(t *testing.T) {
		t.Parallel()
		dir, ahead := trunk(t)
		good(t, dir, "", "trunk", ahead)
		run(t, dir, "branch", "-q", "-D", "trunk")
		good(t, dir, "", "trunk", run(t, dir, "rev-parse", "refs/remotes/origin/trunk"))
		run(t, dir, "update-ref", "-d", "refs/remotes/origin/trunk")
		bad(t, dir, "", "--from", "trunk")
	})
	t.Run("main with no remote", func(t *testing.T) {
		t.Parallel()
		dir := treetest.Project(t)
		run(t, dir, "remote", "remove", "origin")
		head := run(t, dir, "rev-parse", "HEAD")
		run(t, dir, "checkout", "-q", "-b", "wip")
		commit(t, dir, "b.txt", "b\n")
		good(t, dir, "", "main", head)
		run(t, dir, "branch", "-q", "-D", "main")
		bad(t, dir, "", "--from", "main")
	})
	t.Run("a remote that says nothing", func(t *testing.T) {
		t.Parallel()
		dir := treetest.Project(t)
		run(t, dir, "remote", "set-head", "origin", "--delete")
		bad(t, dir, "", "--from", "origin")
		run(t, dir, "remote", "rename", "origin", "upstream")
		bad(t, dir, "", "--from", "origin")
	})
	t.Run("from", func(t *testing.T) {
		t.Parallel()
		dir, ahead := trunk(t)
		wip := run(t, dir, "rev-parse", "HEAD")
		run(t, dir, "tag", "-a", "-m", "a release", "v1.2", ahead)
		loose := run(t, dir, "commit-tree", "-m", "on no branch", "-p", ahead, wip+"^{tree}")
		good(t, dir, "v1.2", "", ahead)
		good(t, dir, "wip", "wip", wip)
		good(t, dir, loose, "", loose)
		good(t, dir, loose[:12], "", loose)
		for _, from := range []string{"nope", "--help", "-x", strings.Repeat("1", 40), "HEAD:a.txt"} {
			bad(t, dir, from, "--from", from)
		}
	})
	t.Run("a linked worktree has a HEAD of its own", func(t *testing.T) {
		t.Parallel()
		dir, ahead := trunk(t)
		linked := filepath.Join(t.TempDir(), "linked")
		run(t, dir, "worktree", "add", "-q", "--detach", linked, ahead)
		good(t, linked, "HEAD", "", ahead)
		good(t, linked, "", "trunk", ahead)
	})
	t.Run("a commit without the project file", func(t *testing.T) {
		t.Parallel()
		dir, _ := trunk(t)
		run(t, dir, "checkout", "-q", "trunk")
		run(t, dir, "rm", "-q", schema.UmbrellaFile)
		run(t, dir, "commit", "-q", "-m", "no project")
		run(t, dir, "checkout", "-q", "wip") // the working tree has the file; the start does not
		bad(t, dir, "", "trunk", schema.UmbrellaFile, "--from")
		bad(t, dir, "trunk", "trunk", schema.UmbrellaFile)
		bad(t, dir, run(t, dir, "rev-parse", "trunk"), run(t, dir, "rev-parse", "trunk"), schema.UmbrellaFile)
	})
	t.Run("a folder that is no repository's top", func(t *testing.T) {
		t.Parallel()
		dir, _ := trunk(t)
		inner := filepath.Join(dir, "inner")
		put(t, filepath.Join(inner, schema.UmbrellaFile), "root: true\n")
		bad(t, inner, "", inner)
		bad(t, t.TempDir(), "", "no git repository")
	})
}

// A git before 2.45 does not know GIT_NO_LAZY_FETCH, so a partial clone would ask for a commit that it lacks by the ssh of
// the operator's config.
func TestReadingAsksNoHost(t *testing.T) {
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir, ran := t.TempDir(), filepath.Join(t.TempDir(), "ran")
	run(t, dir, "init", "-q", "-b", "main")
	commit(t, dir, "a.txt", "a\n")
	for key, value := range map[string]string{"remote.origin.url": "ssh://forge.example/a.git", "remote.origin.promisor": "true",
		"remote.origin.partialclonefilter": "blob:none", "extensions.partialClone": "origin", "core.repositoryFormatVersion": "1",
		"core.sshCommand": "touch '" + ran + "'; false"} {
		run(t, dir, "config", key, value)
	}
	put(t, filepath.Join(dir, ".git/refs/remotes/origin/main"), strings.Repeat("1", 40)+"\n")
	put(t, filepath.Join(dir, ".git/refs/remotes/origin/HEAD"), "ref: refs/remotes/origin/main\n")
	bin := t.TempDir()
	put(t, filepath.Join(bin, "git"), "#!/bin/sh\nunset GIT_NO_LAZY_FETCH\nexec '"+real+"' \"$@\"\n")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if _, err := git.Run(t.Context(), dir, "cat-file", "-e", strings.Repeat("1", 40)); err == nil {
		t.Fatal("the commit is there")
	}
	if err := os.Remove(ran); err != nil {
		t.Fatalf("a plain git does not ask the host, so this test shows nothing: %v", err)
	}
	if _, _, err := Fetched(t.Context(), filepath.Join(dir, ".git"), "ygg/r1"); err == nil {
		t.Error("a default branch whose commit is not there gives no error")
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("the ssh of the operator's config ran")
	}
}
