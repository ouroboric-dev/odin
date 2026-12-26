package runclean

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The work of a run is in the default branch however it was merged, until it is taken back, and again once it is there again.
func TestHasWork(t *testing.T) {
	t.Parallel()
	const id = "refs/heads/work"
	merges := map[string]func(in func(...string) string){
		"squash":       func(in func(...string) string) { in("merge", "-q", "--squash", id); in("commit", "-q", "-m", "squash") },
		"merge commit": func(in func(...string) string) { in("merge", "-q", "--no-ff", "-m", "merge", id) },
		"fast-forward": func(in func(...string) string) { in("merge", "-q", "--ff-only", id) },
	}
	for name, merge := range merges {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			in := func(args ...string) string { t.Helper(); return gitIn(t, dir, args...) }
			in("init", "-q", "-b", "main")
			in("config", "user.name", "Test")
			in("config", "user.email", "test@example.com")
			in("config", "maintenance.auto", "false")
			change(t, dir, "a.txt", "1\n2\n3\n4\n5\n6\n7\n8\n9\n")
			base := in("rev-parse", "HEAD")
			in("checkout", "-q", "-b", "work")
			change(t, dir, "new.txt", "new\n")
			landed := change(t, dir, "a.txt", "1\nrun\n3\n4\n5\n6\n7\n8\n9\n")
			in("checkout", "-q", "main")
			merge(in)
			merged := in("rev-parse", "HEAD")
			has := func(when, at string, want bool) {
				t.Helper()
				if got, err := HasWork(t.Context(), filepath.Join(dir, ".git"), base, landed, merged, at); err != nil || got != want {
					t.Errorf("%s: %v, %v; want %v", when, got, err, want)
				}
			}
			has("merged", merged, true)
			has("before the merge", base, false)
			has("the branch of the run", landed, true)
			has("other work after it", change(t, dir, "a.txt", "1\nrun\n3\n4\n5\n6\n7\n8\nother\n"), true)
			has("its line changed after it", change(t, dir, "a.txt", "1\nbetter\n3\n4\n5\n6\n7\n8\nother\n"), true)
			in("checkout", "-q", "--detach", merged)
			in("checkout", base, "--", "a.txt")
			in("rm", "-q", "new.txt")
			in("commit", "-q", "-m", "revert")
			has("taken back", in("rev-parse", "HEAD"), false)
			has("other work after that", change(t, dir, "other.txt", "x\n"), false)
			in("checkout", landed, "--", "a.txt", "new.txt")
			in("commit", "-q", "-m", "again")
			has("there again", in("rev-parse", "HEAD"), true)
			in("checkout", "-q", "--detach", base)
			has("a default branch that somebody pushed over", change(t, dir, "other.txt", "x\n"), false)
			if _, err := HasWork(t.Context(), filepath.Join(dir, ".git"), base, landed, strings.Repeat("1", len(base)), merged); err == nil {
				t.Error("a merge that is not there is no error")
			}
		})
	}
}

// history is a repository with a part of one file on the branch work, and main at the base.
func history(t *testing.T) (in func(...string) string, has func(merge, at string) bool) {
	t.Helper()
	dir := t.TempDir()
	in = func(args ...string) string { t.Helper(); return gitIn(t, dir, args...) }
	in("init", "-q", "-b", "main")
	in("config", "user.name", "Test")
	in("config", "user.email", "test@example.com")
	in("config", "maintenance.auto", "false")
	change(t, dir, "docs/a.txt", "1\n2\n3\n4\n5\n6\n7\n8\n9\n")
	base := in("rev-parse", "HEAD")
	in("checkout", "-q", "-b", "work")
	change(t, dir, "docs/new.txt", "one\ntwo\nthree\nfour\nfive\nsix\n")
	landed := change(t, dir, "docs/a.txt", "1\nrun\n3\n4\n5\n6\n7\n8\n9\n")
	in("checkout", "-q", "main")
	return in, func(merge, at string) bool {
		t.Helper()
		got, err := HasWork(t.Context(), filepath.Join(dir, ".git"), base, landed, merge, at)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
}

// The commit in need not have the merge in its history: a version of a module can name another commit with the work.
func TestHasWorkOnAnotherLine(t *testing.T) {
	t.Parallel()
	in, has := history(t)
	dir := in("rev-parse", "--show-toplevel")
	in("merge", "-q", "--no-ff", "--no-commit", "work")
	change(t, dir, "docs/a.txt", "1\nreviewed\n3\n4\n5\n6\n7\n8\n9\n")
	merge := in("rev-parse", "HEAD")
	if !has(merge, in("rev-parse", "work")) {
		t.Error("the branch of the run, whose merge was changed, does not have the work")
	}
	in("checkout", "-q", "--detach", "work~2")
	in("merge", "-q", "--squash", "work")
	in("commit", "-q", "-m", "picked")
	if at := change(t, dir, "docs/a.txt", "1\nrun\n3\n4\n5\n6\n7\n8\nother\n"); !has(merge, at) {
		t.Error("another line with the whole work and more does not have it")
	}
}

// A merge that a person named can have nothing of the work. It counts only while the work can be there in another form.
func TestHasWorkOfACommitWithoutIt(t *testing.T) {
	t.Parallel()
	in, has := history(t)
	dir := in("rev-parse", "--show-toplevel")
	other := change(t, dir, "other.txt", "x\n")
	if has(other, other) {
		t.Error("nothing was merged, and the work is there")
	}
	in("checkout", "work", "--", "docs/new.txt")
	if err := os.Mkdir(filepath.Join(dir, "papers"), 0o750); err != nil {
		t.Fatal(err)
	}
	in("mv", "docs/new.txt", "papers/new.txt")
	change(t, dir, "papers/new.txt", "one\ntwo\nthree\nfour\nfive\nchanged\n")
	if !has(other, in("rev-parse", "HEAD")) {
		t.Error("a new file of the part under another name, and changed, does not count")
	}
}
