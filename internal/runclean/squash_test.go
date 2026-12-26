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

// fork moves origin/main of the repository at dir to what make adds to main, which stays where it is.
func fork(t *testing.T, dir string, make func()) {
	t.Helper()
	at := gitIn(t, dir, "rev-parse", "HEAD")
	make()
	gitIn(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
	gitIn(t, dir, "reset", "-q", "--hard", at)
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
			gitIn(t, w.theirs("engine/a"), "branch", "-q", "-D", "ygg/"+idA)
		}, []string{"1 commit(s) of engine/a change nothing in the end, and go"}},
		"on both of two mains that differ": {func(t *testing.T, w world) {
			twice(t, w)
			dir := w.theirs("engine/a")
			squash(t, dir)
			fork(t, dir, func() { change(t, dir, "b.txt", "theirs\n") })
			change(t, dir, "c.txt", "mine\n")
		}, []string{strings.Replace(note, "in main", "in main and origin/main", 1)}},
		"reverted on an older main alone": {func(t *testing.T, w world) {
			twice(t, w)
			dir := w.theirs("engine/a")
			squash(t, dir)
			gitIn(t, dir, "revert", "--no-edit", "HEAD")
			gitIn(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
			gitIn(t, dir, "revert", "--no-edit", "HEAD")
		}, []string{note}},
		"files that the run took back": {func(t *testing.T, w world) {
			leaf := w.leaf("engine/a")
			change(t, leaf, "old name.txt", "one\n")
			change(t, leaf, ".keep", "")
			change(t, leaf, "README.md", "on the way\n")
			gitIn(t, leaf, "mv", "old name.txt", "new.txt")
			gitIn(t, leaf, "rm", "-q", ".keep")
			gitIn(t, leaf, "commit", "-q", "-m", "a new name")
			gitIn(t, leaf, "checkout", "-q", w.base["engine/a"], "--", "README.md")
			gitIn(t, leaf, "commit", "-q", "-m", "back")
			w.deliver(t)
			squash(t, w.theirs("engine/a"))
		}, []string{strings.Replace(note, "2 ", "5 ", 1)}},
		"files that went and lost nothing": {func(t *testing.T, w world) {
			leaf := w.leaf("engine/a")
			readme, err := os.ReadFile(filepath.Join(leaf, "README.md"))
			if err != nil {
				t.Fatal(err)
			}
			change(t, leaf, "copy.txt", string(readme))
			gitIn(t, leaf, "rm", "-q", "copy.txt")
			change(t, leaf, "README.md", "on the way\n")
			gitIn(t, leaf, "rm", "-q", "README.md")
			change(t, leaf, "a.txt", "one\n")
			gitIn(t, leaf, "rm", "-q", "a.txt")
			gitIn(t, leaf, "commit", "-q", "-m", "without a")
			change(t, leaf, "a.txt", "two\n")
			w.deliver(t)
			squash(t, w.theirs("engine/a"))
		}, []string{strings.Replace(note, "2 ", "5 ", 1)}},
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
	const gone = "that branch is gone. ygg did not find all its changes in your main"
	const apart = ", and the two have diverged: merge origin/main into main, or rebase main on it, and try again"
	const lost = "A commit of it added b.txt and a later one took it away; its content is nowhere else"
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
		}, []string{"engine/a: 3 commit(s)", "that branch is gone. " + lost}, []string{"git fetch", gone}},
		"such a file in work that did not land": {func(t *testing.T, w world, dir string) {
			leaf := w.leaf("engine/a")
			change(t, leaf, "a.txt", "one\n")
			change(t, leaf, "b.txt", "two\n")
			gitIn(t, leaf, "rm", "-q", "b.txt")
			gitIn(t, leaf, "commit", "-q", "-m", "without b")
			gitIn(t, dir, "checkout", "-q", "-B", "main")
			change(t, dir, "a.txt", "one\n")
			gitIn(t, dir, "commit", "-q", "--amend", "-m", "the same change") // else it can be the very commit of the run
		}, []string{"engine/a: 3 commit(s)", lost}, []string{"git fetch", gone}},
		"a commit put aside, beside a squash merge": {func(t *testing.T, w world, dir string) {
			leaf := w.leaf("engine/a")
			gitIn(t, leaf, "update-ref", "refs/ygg/"+idA+"/discarded/1", change(t, leaf, "b.txt", "aside\n"))
			gitIn(t, leaf, "reset", "-q", "--hard", w.base["engine/a"])
			change(t, leaf, "a.txt", "one\n")
			w.deliver(t)
			squash(t, dir)
		}, []string{"engine/a: 1 commit(s), at refs/ygg/" + idA + "/discarded/1"}, []string{gone, "refs/heads/main"}},
		"reverted on the main that was fetched": {func(t *testing.T, w world, dir string) {
			change(t, w.leaf("engine/a"), "a.txt", "one\n")
			w.deliver(t)
			squash(t, dir)
			fork(t, dir, func() { gitIn(t, dir, "revert", "--no-edit", "HEAD") })
		}, []string{"engine/a: 1 commit(s)", gone + " (as last fetched)"}, []string{apart}},
		"reverted on the local main": {func(t *testing.T, w world, dir string) {
			change(t, w.leaf("engine/a"), "a.txt", "one\n")
			w.deliver(t)
			squash(t, dir)
			gitIn(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
			gitIn(t, dir, "revert", "--no-edit", "HEAD")
		}, []string{"engine/a: 1 commit(s)", gone + " (as last fetched)"}, []string{apart}},
		"on one of two mains that differ": {func(t *testing.T, w world, dir string) {
			change(t, w.leaf("engine/a"), "a.txt", "one\n")
			w.deliver(t)
			fork(t, dir, func() { change(t, dir, "b.txt", "theirs\n") })
			squash(t, dir)
		}, []string{"engine/a: 1 commit(s)", "that branch is gone. Changes of it are in main and not in origin/main" + apart}, []string{gone}},
		"on the other of two mains that differ": {func(t *testing.T, w world, dir string) {
			change(t, w.leaf("engine/a"), "a.txt", "one\n")
			w.deliver(t)
			start := gitIn(t, dir, "rev-parse", "HEAD")
			squash(t, dir)
			gitIn(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
			gitIn(t, dir, "reset", "-q", "--hard", start)
			change(t, dir, "b.txt", "mine\n")
		}, []string{"engine/a: 1 commit(s)", "Changes of it are in origin/main and not in main" + apart}, []string{gone}},
		"a file that a merge of the run dropped": {func(t *testing.T, w world, dir string) {
			leaf := w.leaf("engine/a")
			change(t, leaf, "a.txt", "one\n")
			gitIn(t, leaf, "checkout", "-q", "-b", "side", w.base["engine/a"])
			change(t, leaf, "b.txt", "two\n")
			gitIn(t, leaf, "checkout", "-q", "main")
			gitIn(t, leaf, "merge", "-q", "--no-commit", "side")
			gitIn(t, leaf, "rm", "-q", "-f", "b.txt")
			gitIn(t, leaf, "commit", "-q", "-m", "without b")
			gitIn(t, leaf, "branch", "-q", "-D", "side")
			w.deliver(t)
			squash(t, dir)
		}, []string{"engine/a: 3 commit(s)", lost}, []string{"git fetch", gone}},
		"more than one merge base": {func(t *testing.T, w world, dir string) {
			leaf := w.leaf("engine/a")
			gitIn(t, dir, "config", "maintenance.auto", "false")
			gitIn(t, dir, "checkout", "-q", "-B", "main")
			first := change(t, leaf, "a.txt", "one\n")
			theirs := change(t, dir, "b.txt", "theirs\n")
			gitIn(t, leaf, "fetch", "-q", "--no-tags", dir, theirs)
			gitIn(t, leaf, "merge", "-q", "-m", "take theirs", theirs)
			change(t, leaf, "c.txt", "two\n")
			gitIn(t, dir, "fetch", "-q", "--no-tags", leaf, first)
			gitIn(t, dir, "merge", "-q", "-m", "take one", first)
			w.deliver(t)
			squash(t, dir)
		}, []string{"engine/a: 2 commit(s)", gone}, nil},
		"it was reverted, with no remote": {func(t *testing.T, w world, dir string) {
			change(t, w.leaf("engine/a"), "a.txt", "one\n")
			w.deliver(t)
			squash(t, dir)
			gitIn(t, dir, "revert", "--no-edit", "HEAD")
			gitIn(t, dir, "remote", "remove", "origin")
		}, []string{"engine/a: 1 commit(s)", gone + ". They may have been changed or taken back since. Keep what"}, []string{"git fetch"}},
		"no default branch that can be told": {func(t *testing.T, w world, dir string) {
			change(t, w.leaf("engine/a"), "a.txt", "one\n")
			w.deliver(t)
			squash(t, dir)
			gitIn(t, dir, "remote", "set-head", "origin", "--delete")
		}, []string{"engine/a: 1 commit(s)", "that branch is gone. ygg does not know your default branch, so it did not look for its changes there"}, []string{"cannot tell", gone}},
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

// The machine's own attributes, which no test can write, would name a driver too.
func TestAMergeReadsNoAttributesOfTheMachine(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "engine/a")
	r := repoIn{path: "engine/a", operator: w.place.Copy.Leaves["engine/a"].GitDir}
	r.gitDir = filepath.Join(w.place.Dir, ".git", "modules", "engine", "a")
	m, err := newMerger(t.Context(), r, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(m.repo.Env, "GIT_ATTR_NOSYSTEM=1") {
		t.Errorf("git runs with %q", m.repo.Env)
	}
}
