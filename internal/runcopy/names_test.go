package runcopy

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGitDirOf(t *testing.T) {
	t.Parallel()
	gitDir := t.TempDir()
	put(t, filepath.Join(gitDir, "modules", "engine", "a", "HEAD"), "ref: refs/heads/main\n")
	if err := os.Symlink(t.TempDir(), filepath.Join(gitDir, "modules", "linked")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"engine/a", "engine/none", "none", "a b", "a%20b", "a..b", ".github", "a/-x"} {
		if got, err := GitDirOf(gitDir, name); err != nil || got != filepath.Join(gitDir, "modules", name) {
			t.Errorf("GitDirOf(%q) = %q, %v", name, got, err)
		}
	}
	for _, name := range []string{"", ".", "..", "../x", "../../x", "a/../b", "a/..", "/a", "a/", "a//b", "a/./b", ".git", "a/.GIT/b",
		"-x", "a\nb", "a\x7f", "linked", "linked/a"} {
		if got, err := GitDirOf(gitDir, name); err == nil {
			t.Errorf("GitDirOf(%q) = %q, want a refusal", name, got)
		}
	}
}

func TestNoNameLiesInAnother(t *testing.T) {
	t.Parallel()
	if err := checkApart([]string{"a", "a-b", "ab/c", "b/a"}); err != nil {
		t.Error(err)
	}
	refused(t, checkApart([]string{"a", "a-b", "a/b"}), `"a/b"`, `"a"`)
}
