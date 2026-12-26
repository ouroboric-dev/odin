package runclean

import (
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
