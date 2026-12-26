package runclean

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/runindex"
)

// squash merges the run's branch into main of the operator's repository at dir as one commit, and removes the branch.
func squash(t *testing.T, dir string) {
	t.Helper()
	gitIn(t, dir, "config", "maintenance.auto", "false") // it writes in the background
	gitIn(t, dir, "checkout", "-q", "-B", "main")
	gitIn(t, dir, "merge", "-q", "--squash", "ygg/"+idA)
	gitIn(t, dir, "commit", "-q", "-m", "squashed", "--allow-empty")
	gitIn(t, dir, "branch", "-q", "-D", "ygg/"+idA)
}

func change(t *testing.T, dir, file, body string) string {
	t.Helper()
	write(t, filepath.Join(dir, file), body)
	gitIn(t, dir, "add", "--", file)
	gitIn(t, dir, "commit", "-q", "-m", "change "+file)
	return gitIn(t, dir, "rev-parse", "HEAD")
}

// Work that was squash-merged is in the operator's main, and the copy goes with its commits.
func TestASquashMergeHoldsTheWork(t *testing.T) {
	t.Parallel()
	const note = "2 commit(s) of engine/a were squash-merged: their changes are in main, and the commits themselves go"
	twice := func(t *testing.T, w world) {
		change(t, w.leaf("engine/a"), "a.txt", "one\n")
		change(t, w.leaf("engine/a"), "a.txt", "two\n")
		w.deliver(t)
	}
	for name, c := range map[string]struct {
		make  func(t *testing.T, w world)
		notes []string
	}{
		"a squash merge": {func(t *testing.T, w world) {
			twice(t, w)
			squash(t, w.theirs("engine/a"))
		}, []string{note}},
		"with later commits beside it": {func(t *testing.T, w world) {
			twice(t, w)
			squash(t, w.theirs("engine/a"))
			change(t, w.theirs("engine/a"), "b.txt", "theirs\n")
			change(t, w.theirs("engine/a"), "README.md", "theirs\n")
		}, []string{note}},
		"on the main that was fetched": {func(t *testing.T, w world) {
			twice(t, w)
			dir := w.theirs("engine/a")
			start := gitIn(t, dir, "rev-parse", "HEAD")
			squash(t, dir)
			gitIn(t, dir, "update-ref", "refs/remotes/origin/main", "refs/heads/main")
			gitIn(t, dir, "reset", "-q", "--hard", start)
		}, []string{strings.Replace(note, "in main", "in origin/main", 1)}},
		"documents": {func(t *testing.T, w world) {
			commit(t, w.place.Dir, "docs/one.md")
			w.deliver(t)
			squash(t, w.project)
		}, []string{"1 commit(s) of the project were squash-merged: their changes are in main, and the commits themselves go"}},
		"a branch of the project": {func(t *testing.T, w world) {
			w.deliver(t)
			start := gitIn(t, w.place.Dir, "rev-parse", "HEAD")
			at := commit(t, w.place.Dir, "docs/one.md")
			gitIn(t, w.place.Dir, "branch", "keep")
			gitIn(t, w.place.Dir, "reset", "-q", "--hard", start)
			gitIn(t, w.project, "fetch", "-q", w.place.Dir, at+":refs/heads/ygg/"+idA)
			squash(t, w.project)
		}, []string{"1 commit(s) of the project were squash-merged: their changes are in main, and the commits themselves go"}},
		"a commit that changes nothing": {func(t *testing.T, w world) {
			gitIn(t, w.leaf("engine/a"), "commit", "-q", "--allow-empty", "-m", "nothing")
			w.deliver(t)
			squash(t, w.theirs("engine/a"))
		}, []string{strings.Replace(note, "2 ", "1 ", 1)}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "engine/a", "engine/b")
			c.make(t, w)
			before := snapshot(t, filepath.Dir(w.project))
			d := one(t, []runindex.Ref{w.ref}, w.request(false), NewProbe())
			sameSnap(t, "the look", snapshot(t, filepath.Dir(w.project)), before)
			if ok(t, d); !slices.Equal(d.Notes, c.notes) {
				t.Errorf("the notes are %q, want %q", d.Notes, c.notes)
			}
			w.goes(t, false)
		})
	}
}

// What a merge into main would change, or ygg cannot tell, is not held.
func TestWhatNoSquashMergeHolds(t *testing.T) {
	t.Parallel()
	const gone = "that branch is gone. If it was squash-merged"
	for name, c := range map[string]struct {
		make  func(t *testing.T, w world, dir string)
		words []string
		lacks []string
	}{
		"the same lines were changed since": {func(t *testing.T, w world, dir string) {
			change(t, w.leaf("engine/a"), "a.txt", "one\n")
			w.deliver(t)
			squash(t, dir)
			change(t, dir, "a.txt", "theirs\n")
		}, []string{"engine/a: 1 commit(s)", gone}, nil},
		"a part alone was merged": {func(t *testing.T, w world, dir string) {
			change(t, w.leaf("engine/a"), "a.txt", "one\n")
			change(t, w.leaf("engine/a"), "b.txt", "two\n")
			w.deliver(t)
			squash(t, dir)
			gitIn(t, dir, "rm", "-q", "b.txt")
			gitIn(t, dir, "commit", "-q", "--amend", "-m", "a part")
		}, []string{"engine/a: 2 commit(s)", gone}, nil},
		"it was reverted": {func(t *testing.T, w world, dir string) {
			change(t, w.leaf("engine/a"), "a.txt", "one\n")
			w.deliver(t)
			squash(t, dir)
			gitIn(t, dir, "revert", "--no-edit", "HEAD")
		}, []string{"engine/a: 1 commit(s)", gone}, nil},
		"a file that a later commit of the run took back": {func(t *testing.T, w world, dir string) {
			change(t, w.leaf("engine/a"), "a.txt", "one\n")
			change(t, w.leaf("engine/a"), "b.txt", "two\n")
			gitIn(t, w.leaf("engine/a"), "rm", "-q", "b.txt")
			gitIn(t, w.leaf("engine/a"), "commit", "-q", "-m", "without b")
			w.deliver(t)
			squash(t, dir)
		}, []string{"engine/a: 3 commit(s)", gone}, nil},
		"a commit put aside, beside a squash merge": {func(t *testing.T, w world, dir string) {
			leaf := w.leaf("engine/a")
			gitIn(t, leaf, "update-ref", "refs/ygg/"+idA+"/discarded/1", change(t, leaf, "b.txt", "aside\n"))
			gitIn(t, leaf, "reset", "-q", "--hard", w.base["engine/a"])
			change(t, leaf, "a.txt", "one\n")
			w.deliver(t)
			squash(t, dir)
		}, []string{"engine/a: 1 commit(s), at refs/ygg/" + idA + "/discarded/1"}, []string{gone, "refs/heads/main"}},
		"no default branch that can be told": {func(t *testing.T, w world, dir string) {
			change(t, w.leaf("engine/a"), "a.txt", "one\n")
			w.deliver(t)
			squash(t, dir)
			gitIn(t, dir, "remote", "set-head", "origin", "--delete")
		}, []string{"engine/a: 1 commit(s)", gone}, []string{"cannot tell"}},
		"a file changed since": {func(t *testing.T, w world, dir string) {
			change(t, w.leaf("engine/a"), "a.txt", "one\n")
			w.deliver(t)
			squash(t, dir)
			write(t, w.leaf("engine/a/a.txt"), "more\n")
		}, []string{"engine/a: 1 file(s) changed or not in git: a.txt"}, []string{"commit(s)"}},
		"a pending delivery": {func(t *testing.T, w world, dir string) {
			change(t, w.leaf("engine/a"), "a.txt", "one\n")
			w.deliver(t)
			squash(t, dir)
			w.record(t, "engine/a", func(r *schema.DeliveredRepo) { r.State, r.Reason = "pending", "not there" })
		}, []string{"not delivered (ygg run resume " + idA + "): engine/a: not there"}, []string{"commit(s)"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "engine/a", "engine/b")
			c.make(t, w, w.theirs("engine/a"))
			lacks(t, w.stays(t, c.words...), c.lacks...)
		})
	}
}

// A driver that keeps what main has would make every merge change nothing.
func TestNoMergeDriverSaysThatWorkIsHeld(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "engine/a")
	dir, leaf, hostile := w.theirs("engine/a"), w.leaf("engine/a"), t.TempDir()
	mark, program := filepath.Join(hostile, "mark"), filepath.Join(hostile, "driver")
	write(t, program, "#!/bin/sh\necho ran >>'"+mark+"'\n")
	if err := os.Chmod(program, 0o755); err != nil {
		t.Fatal(err)
	}
	change(t, leaf, "README.md", "the run's\n")
	change(t, leaf, ".gitattributes", "* merge=keep\n")
	w.deliver(t)
	gitIn(t, dir, "checkout", "-q", "-B", "main")
	change(t, dir, ".gitattributes", "* merge=keep\n")
	change(t, dir, "README.md", "theirs\n")
	gitIn(t, dir, "branch", "-q", "-D", "ygg/"+idA)
	for _, r := range []string{dir, leaf} {
		gitDir := gitIn(t, r, "rev-parse", "--absolute-git-dir")
		gitIn(t, r, "config", "merge.keep.driver", program)
		gitIn(t, r, "config", "merge.default", "keep")
		gitIn(t, r, "config", "attr.tree", "HEAD")
		write(t, filepath.Join(gitDir, "info", "attributes"), "* merge=keep\n")
	}
	w.stays(t, "engine/a: 2 commit(s)")
	if b, err := os.ReadFile(mark); err == nil {
		t.Errorf("the driver ran: %s", b)
	}
}
