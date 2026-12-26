package runclean

import (
	"cmp"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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

// lines is a file of twenty lines, with those of set changed.
func lines(set map[int]string) string {
	var b strings.Builder
	for i := range 20 {
		fmt.Fprintln(&b, cmp.Or(set[i], fmt.Sprintf("line %d", i)))
	}
	return b.String()
}

// Work that main had all of at one time is in its history, so the copy goes also when main was changed since.
func TestWorkThatMainHadHoldsAfterALaterEdit(t *testing.T) {
	t.Parallel()
	one := func(t *testing.T, w world) {
		change(t, w.leaf("engine/a"), "a.txt", "one\n")
		w.deliver(t)
	}
	for name, c := range map[string]struct {
		make func(t *testing.T, w world, dir string) (at string) // at is the commit of main that had all of it
		n    int
	}{
		"an edit of the same line": {func(t *testing.T, w world, dir string) string {
			one(t, w)
			squash(t, dir)
			at := gitIn(t, dir, "rev-parse", "HEAD")
			change(t, dir, "b.txt", "beside\n")
			change(t, dir, "a.txt", "theirs\n")
			change(t, dir, "a.txt", "theirs again\n")
			return at
		}, 1},
		// By decision: the part that was taken back is in the history of main.
		"a part of a file was taken back": {func(t *testing.T, w world, dir string) string {
			change(t, dir, "README.md", lines(nil))
			leaf := w.leaf("engine/a")
			gitIn(t, leaf, "fetch", "-q", "--no-tags", dir, "HEAD")
			gitIn(t, leaf, "reset", "-q", "--hard", "FETCH_HEAD")
			change(t, leaf, "README.md", lines(map[int]string{2: "two", 15: "fifteen"}))
			w.deliver(t)
			squash(t, dir)
			at := gitIn(t, dir, "rev-parse", "HEAD")
			change(t, dir, "README.md", lines(map[int]string{2: "two"}))
			return at
		}, 1},
		"a rename, and an edit under the new name": {func(t *testing.T, w world, dir string) string {
			leaf := w.leaf("engine/a")
			gitIn(t, leaf, "mv", "README.md", "READ.md")
			gitIn(t, leaf, "commit", "-q", "-m", "a new name")
			w.deliver(t)
			squash(t, dir)
			at := gitIn(t, dir, "rev-parse", "HEAD")
			change(t, dir, "READ.md", "theirs\n")
			return at
		}, 1},
		"a deletion, and another file of that name": {func(t *testing.T, w world, dir string) string {
			leaf := w.leaf("engine/a")
			gitIn(t, leaf, "rm", "-q", "README.md")
			gitIn(t, leaf, "commit", "-q", "-m", "without it")
			w.deliver(t)
			squash(t, dir)
			at := gitIn(t, dir, "rev-parse", "HEAD")
			change(t, dir, "README.md", "another\n")
			return at
		}, 1},
		"a mode and a content, and an edit": {func(t *testing.T, w world, dir string) string {
			leaf := w.leaf("engine/a")
			write(t, filepath.Join(leaf, "README.md"), "the run's\n")
			gitIn(t, leaf, "add", "README.md")
			gitIn(t, leaf, "update-index", "--chmod=+x", "README.md")
			gitIn(t, leaf, "commit", "-q", "-m", "a program")
			gitIn(t, leaf, "checkout", "-q", "--", ".")
			w.deliver(t)
			squash(t, dir)
			at := gitIn(t, dir, "rev-parse", "HEAD")
			change(t, dir, "README.md", "theirs\n")
			return at
		}, 1},
		"a mode, whose file was edited and put back": {func(t *testing.T, w world, dir string) string {
			leaf := w.leaf("engine/a")
			change(t, leaf, "a.txt", "one\n")
			gitIn(t, leaf, "update-index", "--chmod=+x", "README.md")
			gitIn(t, leaf, "commit", "-q", "-m", "a program")
			gitIn(t, leaf, "checkout", "-q", "--", ".")
			w.deliver(t)
			squash(t, dir)
			at := gitIn(t, dir, "rev-parse", "HEAD")
			change(t, dir, "a.txt", "theirs\n")
			change(t, dir, "README.md", "theirs\n")
			gitIn(t, dir, "revert", "--no-edit", "HEAD")
			return at
		}, 2},
		"a squash that came with a merge": {func(t *testing.T, w world, dir string) string {
			one(t, w)
			start := gitIn(t, dir, "rev-parse", "HEAD")
			squash(t, dir)
			side := gitIn(t, dir, "rev-parse", "HEAD")
			gitIn(t, dir, "reset", "-q", "--hard", start)
			gitIn(t, dir, "merge", "-q", "--no-ff", "-m", "with the squash", side)
			at := gitIn(t, dir, "rev-parse", "HEAD")
			change(t, dir, "a.txt", "theirs\n")
			return at
		}, 1},
		"a side branch from before it, merged with main's file": {func(t *testing.T, w world, dir string) string {
			start := gitIn(t, dir, "rev-parse", "HEAD")
			one(t, w)
			squash(t, dir)
			at := gitIn(t, dir, "rev-parse", "HEAD")
			gitIn(t, dir, "checkout", "-q", "-b", "side", start)
			change(t, dir, "b.txt", "beside\n")
			gitIn(t, dir, "checkout", "-q", "main")
			gitIn(t, dir, "merge", "-q", "--no-ff", "-m", "side", "side")
			change(t, dir, "a.txt", "theirs\n")
			return at
		}, 1},
		"a side branch from before it, with another change of the file": {func(t *testing.T, w world, dir string) string {
			base(t, w, dir, "f", lines(nil))
			start := gitIn(t, dir, "rev-parse", "HEAD")
			change(t, w.leaf("engine/a"), "f", lines(map[int]string{15: "the run's"}))
			w.deliver(t)
			squash(t, dir)
			at := gitIn(t, dir, "rev-parse", "HEAD")
			change(t, dir, "f", lines(map[int]string{15: "theirs"}))
			gitIn(t, dir, "checkout", "-q", "-b", "side", start)
			change(t, dir, "f", lines(map[int]string{2: "the side's"}))
			gitIn(t, dir, "checkout", "-q", "main")
			gitIn(t, dir, "merge", "-q", "--no-ff", "-m", "side", "side") // the file is that of neither
			return at
		}, 1},
		"two runs in one squash": {func(t *testing.T, w world, dir string) string {
			one(t, w)
			gitIn(t, dir, "checkout", "-q", "-B", "main")
			gitIn(t, dir, "checkout", "-q", "-b", "other")
			change(t, dir, "b.txt", "of another run\n")
			gitIn(t, dir, "checkout", "-q", "main")
			gitIn(t, dir, "merge", "-q", "--squash", "ygg/"+idA)
			gitIn(t, dir, "commit", "-q", "-m", "not yet")
			gitIn(t, dir, "merge", "-q", "--squash", "other")
			gitIn(t, dir, "commit", "-q", "--amend", "-m", "both")
			gitIn(t, dir, "branch", "-q", "-D", "ygg/"+idA, "other")
			at := gitIn(t, dir, "rev-parse", "HEAD")
			change(t, dir, "a.txt", "theirs\n")
			return at
		}, 1},
		"two squashes, each of a part": {func(t *testing.T, w world, dir string) string {
			one(t, w)
			change(t, w.leaf("engine/a"), "b.txt", "two\n")
			w.deliver(t)
			gitIn(t, dir, "checkout", "-q", "-B", "main")
			change(t, dir, "a.txt", "one\n")
			gitIn(t, dir, "commit", "-q", "--amend", "-m", "the first part") // else it can be the very commit of the run
			at := change(t, dir, "b.txt", "two\n")
			gitIn(t, dir, "branch", "-q", "-D", "ygg/"+idA)
			change(t, dir, "a.txt", "theirs\n")
			return at
		}, 2},
		"taken back, merged again, and changed": {func(t *testing.T, w world, dir string) string {
			one(t, w)
			squash(t, dir)
			gitIn(t, dir, "revert", "--no-edit", "HEAD")
			gitIn(t, dir, "revert", "--no-edit", "HEAD")
			at := gitIn(t, dir, "rev-parse", "HEAD")
			change(t, dir, "a.txt", "theirs\n")
			return at
		}, 1},
		"a file with an odd name": {func(t *testing.T, w world, dir string) string {
			change(t, w.leaf("engine/a"), "./:(top)*[a] \"é.txt", "one\n")
			w.deliver(t)
			squash(t, dir)
			at := gitIn(t, dir, "rev-parse", "HEAD")
			change(t, dir, "./:(top)*[a] \"é.txt", "theirs\n")
			return at
		}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "engine/a", "engine/b")
			dir := w.theirs("engine/a")
			gitIn(t, dir, "config", "maintenance.auto", "false")
			gitIn(t, dir, "checkout", "-q", "-B", "main")
			at := c.make(t, w, dir)
			d := lookAt(t, w)
			want := fmt.Sprintf("%d commit(s) of engine/a were squash-merged: their changes were all in main at %.12s and were changed there later, and the commits themselves go", c.n, at)
			if ok(t, d); !slices.Equal(d.Notes, []string{want}) {
				t.Errorf("the notes are %q, want %q", d.Notes, want)
			}
			w.goes(t, false)
		})
	}
}

func lookAt(t *testing.T, w world) Decision {
	t.Helper()
	return one(t, []runindex.Ref{w.ref}, w.request(false), NewProbe())
}

// Where two mains have diverged, each must have had the work, at any time.
func TestWorkThatTwoMainsHad(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "engine/a", "engine/b")
	dir := w.theirs("engine/a")
	change(t, w.leaf("engine/a"), "a.txt", "one\n")
	w.deliver(t)
	squash(t, dir)
	at := gitIn(t, dir, "rev-parse", "HEAD")
	fork(t, dir, func() { change(t, dir, "a.txt", "theirs\n") })
	change(t, dir, "c.txt", "mine\n")
	want := fmt.Sprintf("1 commit(s) of engine/a were squash-merged: their changes are in main, and were all in origin/main at %.12s and were changed there later, and the commits themselves go", at)
	if d := lookAt(t, w); !slices.Equal(d.Notes, []string{want}) {
		t.Errorf("the notes are %q, want %q", d.Notes, want)
	}
	w.goes(t, false)
}

// Ygg looks at the newest 1000 commits of main that touch what the work changed, and no further.
func TestALookForASquashMergeEnds(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "engine/a")
	dir := w.theirs("engine/a")
	change(t, w.leaf("engine/a"), "a.txt", "one\n")
	w.deliver(t)
	squash(t, dir)
	edits := func(from, n int) {
		var in strings.Builder
		for i := range n {
			fmt.Fprintf(&in, "commit refs/heads/main\ncommitter t <t@example.com> 1700000000 +0000\ndata 4\nedit\n")
			if i == 0 {
				fmt.Fprintln(&in, "from refs/heads/main^0")
			}
			body := fmt.Sprintf("edit %d\n", from+i)
			fmt.Fprintf(&in, "M 100644 inline a.txt\ndata %d\n%s\n", len(body), body)
		}
		cmd := exec.CommandContext(t.Context(), "git", "-C", dir, "fast-import", "--quiet")
		cmd.Stdin = strings.NewReader(in.String())
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	look := func() (found, notes []string) { // the count is what ends it, on a slow machine too: lookTime is for a person who waits
		return probe{}.Only(w.place, idA, &Look{left: time.Hour, runs: 1})
	}
	edits(0, maxLooks-1)
	if found, notes := look(); len(found) != 0 || len(notes) != 1 {
		t.Errorf("behind %d edits: %q, %q", maxLooks-1, found, notes)
	}
	merged := gitIn(t, dir, "rev-parse", fmt.Sprintf("main~%d", maxLooks-1))
	edits(maxLooks, 1)
	if found, notes := look(); len(notes) != 0 || len(found) != 1 || !strings.Contains(found[0], "ygg did not find all its changes in your main") {
		t.Errorf("behind %d edits: %q, %q", maxLooks, found, notes)
	}
	edits(maxLooks+1, 1) // all of them came with one merge
	gitIn(t, dir, "update-ref", "refs/heads/main", gitIn(t, dir, "commit-tree", "main^{tree}", "-p", merged, "-p", "main", "-m", "a side branch"))
	w.stays(t, "engine/a: 1 commit(s)", "ygg did not find all its changes in your main")
}

// Work that main had and that was taken back later is nowhere but in the history, and by mistake maybe: the copy stays. What was
// there before the work is what main had then, not what the run began with.
func TestWorkThatWasTakenBackStays(t *testing.T) {
	t.Parallel()
	rename := func(t *testing.T, dir, from, to string) {
		gitIn(t, dir, "mv", from, to)
		gitIn(t, dir, "commit", "-q", "-m", "a new name")
	}
	// edited is a run that changed line 15 of f, where main changed line 2 before the merge, or renamed it to g, and the run then added h. at is main before the merge.
	edited := func(t *testing.T, w world, dir string, renamed bool) (at string) {
		base(t, w, dir, "f", lines(nil))
		if renamed {
			change(t, w.leaf("engine/a"), "h", "the run's\n")
		}
		change(t, w.leaf("engine/a"), "f", lines(map[int]string{15: "the run's"}))
		w.deliver(t)
		change(t, dir, "f", lines(map[int]string{2: "theirs"}))
		if renamed {
			rename(t, dir, "f", "g")
		}
		at = gitIn(t, dir, "rev-parse", "HEAD")
		squash(t, dir)
		return at
	}
	theirs := lines(map[int]string{2: "theirs"}) // f before the merge
	for name, make := range map[string]func(t *testing.T, w world, dir string){
		"a revert, where main had changed the file before": func(t *testing.T, w world, dir string) {
			edited(t, w, dir, false)
			gitIn(t, dir, "revert", "--no-edit", "HEAD")
		},
		"such a revert, and an edit": func(t *testing.T, w world, dir string) {
			edited(t, w, dir, false)
			gitIn(t, dir, "revert", "--no-edit", "HEAD")
			change(t, dir, "f", lines(map[int]string{2: "theirs", 9: "again"}))
		},
		"two squashes, and the second reverted": func(t *testing.T, w world, dir string) {
			base(t, w, dir, "f", lines(nil))
			first := change(t, w.leaf("engine/a"), "f", lines(map[int]string{15: "the run's"}))
			change(t, w.leaf("engine/a"), "f", lines(map[int]string{9: "the run's", 15: "the run's"}))
			w.deliver(t)
			gitIn(t, dir, "merge", "-q", "--squash", first)
			gitIn(t, dir, "commit", "-q", "-m", "the first part")
			squash(t, dir)
			gitIn(t, dir, "revert", "--no-edit", "HEAD")
		},
		"two squashes, and the first reverted": func(t *testing.T, w world, dir string) {
			base(t, w, dir, "f", lines(nil))
			first := change(t, w.leaf("engine/a"), "f", lines(map[int]string{15: "the run's"}))
			change(t, w.leaf("engine/a"), "g", "the run's\n")
			w.deliver(t)
			change(t, dir, "f", theirs)
			gitIn(t, dir, "merge", "-q", "--squash", first)
			gitIn(t, dir, "commit", "-q", "-m", "the first part")
			squash(t, dir)
			gitIn(t, dir, "revert", "--no-edit", "HEAD^")
		},
		"a file of it was deleted": func(t *testing.T, w world, dir string) {
			edited(t, w, dir, false)
			gitIn(t, dir, "rm", "-q", "f")
			gitIn(t, dir, "commit", "-q", "-m", "without f")
		},
		"a file of it was renamed": func(t *testing.T, w world, dir string) {
			edited(t, w, dir, false)
			rename(t, dir, "f", "g")
			change(t, dir, "g", lines(map[int]string{15: "another"}))
		},
		"renamed before the merge, and reverted": func(t *testing.T, w world, dir string) {
			edited(t, w, dir, true)
			change(t, dir, "g", theirs)
		},
		"renamed after the merge, and put back": func(t *testing.T, w world, dir string) {
			edited(t, w, dir, false)
			rename(t, dir, "f", "g")
			change(t, dir, "g", theirs)
		},
		"renamed and put back in one commit": func(t *testing.T, w world, dir string) {
			edited(t, w, dir, false)
			gitIn(t, dir, "mv", "f", "g")
			change(t, dir, "g", theirs)
		},
		"reverted in a side branch, and changed there": func(t *testing.T, w world, dir string) {
			edited(t, w, dir, false)
			gitIn(t, dir, "checkout", "-q", "-b", "side")
			gitIn(t, dir, "revert", "--no-edit", "HEAD")
			change(t, dir, "f", lines(map[int]string{2: "theirs", 9: "again"}))
			gitIn(t, dir, "checkout", "-q", "main")
			gitIn(t, dir, "merge", "-q", "--no-ff", "-m", "side", "side")
		},
		"a side branch that took main without it": func(t *testing.T, w world, dir string) {
			at := edited(t, w, dir, false)
			gitIn(t, dir, "checkout", "-q", "-b", "side", at)
			change(t, dir, "g", "beside\n")
			gitIn(t, dir, "merge", "-q", "-s", "ours", "-m", "nothing of it", "main")
			change(t, dir, "f", lines(map[int]string{2: "theirs", 9: "again"}))
			gitIn(t, dir, "checkout", "-q", "main")
			change(t, dir, "i", "beside\n")
			gitIn(t, dir, "merge", "-q", "--no-ff", "-m", "side", "side")
		},
		"reverted in a side branch, and main took nothing of it": func(t *testing.T, w world, dir string) {
			edited(t, w, dir, false)
			gitIn(t, dir, "checkout", "-q", "-b", "side")
			gitIn(t, dir, "revert", "--no-edit", "HEAD")
			gitIn(t, dir, "checkout", "-q", "main")
			gitIn(t, dir, "merge", "-q", "--no-ff", "-s", "ours", "-m", "side", "side")
			change(t, dir, "f", lines(map[int]string{15: "another"}))
		},
		"a merge that took the old file of a side branch": func(t *testing.T, w world, dir string) {
			at := edited(t, w, dir, false)
			gitIn(t, dir, "branch", "side", at)
			gitIn(t, dir, "checkout", "-q", "side")
			change(t, dir, "g", "beside\n")
			gitIn(t, dir, "checkout", "-q", "main")
			change(t, dir, "i", "beside\n")
			gitIn(t, dir, "merge", "-q", "--no-ff", "--no-commit", "side")
			gitIn(t, dir, "checkout", "-q", "side", "--", "f")
			gitIn(t, dir, "commit", "-q", "-m", "side")
			change(t, dir, "f", lines(map[int]string{2: "theirs", 9: "again"}))
		},
		"the operator's repository lost a file of it that main has under another name": func(t *testing.T, w world, dir string) {
			base(t, w, dir, "f", lines(nil))
			change(t, w.leaf("engine/a"), "f", lines(map[int]string{15: "the run's"}))
			w.deliver(t)
			rename(t, dir, "f", "g")
			squash(t, dir)
			lose(t, w, dir, gitIn(t, dir, "rev-parse", "HEAD:g"))
		},
		"a conflict solved with the file of a side branch": func(t *testing.T, w world, dir string) {
			side(t, dir, edited(t, w, dir, false))
			conflict(t, dir, "side")
			gitIn(t, dir, "checkout", "--theirs", "--", "f")
			gitIn(t, dir, "commit", "-q", "-a", "-m", "side")
		},
		"such a merge, and later edits": func(t *testing.T, w world, dir string) {
			side(t, dir, edited(t, w, dir, false))
			conflict(t, dir, "side")
			gitIn(t, dir, "checkout", "--theirs", "--", "f")
			gitIn(t, dir, "commit", "-q", "-a", "-m", "side")
			change(t, dir, "i", "beside\n")
			change(t, dir, "f", lines(map[int]string{2: "theirs", 9: "later", 15: "the side's"}))
			change(t, dir, "f", lines(map[int]string{2: "theirs", 9: "later still", 15: "the side's"}))
		},
		"a merge that took the changed file of a side branch, and later edits": func(t *testing.T, w world, dir string) {
			side(t, dir, edited(t, w, dir, false))
			conflict(t, dir, "side")
			gitIn(t, dir, "checkout", "-q", "side", "--", "f")
			gitIn(t, dir, "commit", "-q", "-m", "side")
			change(t, dir, "f", lines(map[int]string{2: "theirs", 9: "later", 15: "the side's"}))
		},
		"a side branch that changed the file and took main without it": func(t *testing.T, w world, dir string) {
			side(t, dir, edited(t, w, dir, false))
			gitIn(t, dir, "checkout", "-q", "side")
			gitIn(t, dir, "merge", "-q", "-s", "ours", "-m", "nothing of it", "main")
			gitIn(t, dir, "checkout", "-q", "main")
			change(t, dir, "i", "beside\n")
			gitIn(t, dir, "merge", "-q", "--no-ff", "-m", "side", "side")
		},
		"such a side branch, and later edits in it and in main": func(t *testing.T, w world, dir string) {
			side(t, dir, edited(t, w, dir, false))
			gitIn(t, dir, "checkout", "-q", "side")
			gitIn(t, dir, "merge", "-q", "-s", "ours", "-m", "nothing of it", "main")
			change(t, dir, "f", lines(map[int]string{2: "theirs", 9: "later", 15: "the side's"}))
			gitIn(t, dir, "checkout", "-q", "main")
			change(t, dir, "i", "beside\n")
			gitIn(t, dir, "merge", "-q", "--no-ff", "-m", "side", "side")
			change(t, dir, "f", lines(map[int]string{2: "theirs", 9: "later still", 15: "the side's"}))
		},
		"a file that the run deleted, and a side branch brought back": func(t *testing.T, w world, dir string) {
			base(t, w, dir, "f", lines(nil))
			at := gitIn(t, dir, "rev-parse", "HEAD")
			gitIn(t, w.leaf("engine/a"), "rm", "-q", "f")
			gitIn(t, w.leaf("engine/a"), "commit", "-q", "-m", "without f")
			w.deliver(t)
			squash(t, dir)
			side(t, dir, at)
			conflict(t, dir, "side")
			gitIn(t, dir, "add", "f")
			gitIn(t, dir, "commit", "-q", "-m", "side")
		},
		"the operator's repository lost a file of it": func(t *testing.T, w world, dir string) {
			base(t, w, dir, "f", lines(nil))
			change(t, w.leaf("engine/a"), "f", lines(map[int]string{15: "the run's"}))
			w.deliver(t)
			squash(t, dir)
			lose(t, w, dir, gitIn(t, dir, "rev-parse", "HEAD:f"))
			change(t, dir, "f", lines(map[int]string{15: "another"}))
		},
		"the operator's repository lost a file of it, and nothing came later": func(t *testing.T, w world, dir string) {
			base(t, w, dir, "f", lines(nil))
			change(t, w.leaf("engine/a"), "f", lines(map[int]string{15: "the run's"}))
			w.deliver(t)
			squash(t, dir)
			lose(t, w, dir, gitIn(t, dir, "rev-parse", "HEAD:f"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "engine/a", "engine/b")
			dir := w.theirs("engine/a")
			gitIn(t, dir, "config", "maintenance.auto", "false")
			gitIn(t, dir, "checkout", "-q", "-B", "main")
			make(t, w, dir)
			w.stays(t, "engine/a: ", " commit(s)", "that branch is gone. ")
		})
	}
}

// side makes the branch side at the commit at, with a change of f, and leaves main checked out.
func side(t *testing.T, dir, at string) {
	t.Helper()
	gitIn(t, dir, "checkout", "-q", "-b", "side", at)
	change(t, dir, "f", lines(map[int]string{2: "theirs", 15: "the side's"}))
	gitIn(t, dir, "checkout", "-q", "main")
}

// conflict begins to merge branch into what is checked out in dir, which has a conflict.
func conflict(t *testing.T, dir, branch string) {
	t.Helper()
	if out, err := exec.CommandContext(t.Context(), "git", "-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "merge", "-q", "--no-ff", branch).CombinedOutput(); err == nil || !strings.Contains(string(out), "CONFLICT") {
		t.Fatalf("the merge of %s has no conflict: %v\n%s", branch, err, out)
	}
}

// base puts file into main of the operator's repository at dir and into the copy, before the run changes anything.
func base(t *testing.T, w world, dir, file, body string) {
	t.Helper()
	change(t, dir, file, body)
	leaf := w.leaf("engine/a")
	gitIn(t, leaf, "fetch", "-q", "--no-tags", dir, "HEAD")
	gitIn(t, leaf, "reset", "-q", "--hard", "FETCH_HEAD")
}

// lose takes object, which the copy has too, out of the operator's repository at dir.
func lose(t *testing.T, w world, dir, object string) {
	t.Helper()
	gitIn(t, w.leaf("engine/a"), "cat-file", "-e", object)
	objects := filepath.Join(gitIn(t, dir, "rev-parse", "--absolute-git-dir"), "objects")
	packs, err := filepath.Glob(filepath.Join(objects, "pack", "pack-*.pack"))
	if err != nil {
		t.Fatal(err)
	}
	for _, pack := range packs {
		aside := filepath.Join(t.TempDir(), "pack")
		if err := os.Rename(pack, aside); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(strings.TrimSuffix(pack, ".pack") + ".idx"); err != nil {
			t.Fatal(err)
		}
		in, err := os.Open(aside)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), "git", "-C", dir, "unpack-objects", "-q")
		cmd.Stdin = in
		out, err := cmd.CombinedOutput()
		in.Close()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	if err := os.Remove(filepath.Join(objects, object[:2], object[2:])); err != nil {
		t.Fatal(err)
	}
}

// The looks into the history of main have some seconds for a whole command. Work that main has now needs none of them.
func TestTheLooksOfACommandEndTogether(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "engine/a")
	dir := w.theirs("engine/a")
	change(t, w.leaf("engine/a"), "a.txt", "one\n")
	w.deliver(t)
	squash(t, dir)
	found, notes := probe{}.Only(w.place, idA, &Look{})
	if len(found) > 0 || len(notes) != 1 {
		t.Errorf("main has it now, and with no time left: %q, %q", found, notes)
	}
	change(t, dir, "a.txt", "theirs\n")
	found, _ = probe{}.Only(w.place, idA, &Look{})
	const want = "ygg cannot tell whether your main had its changes at an earlier time: it looks for 10 seconds in all, and they are over"
	const fewer = ". With fewer runs at once it can look longer for each"
	if len(found) != 1 || !strings.Contains(found[0], want) || strings.Contains(found[0], "fewer") {
		t.Errorf("with no time left: %q, want %q", found, want)
	}
	if found, _ = (probe{}).Only(w.place, idA, &Look{runs: 2}); len(found) != 1 || !strings.Contains(found[0], want+fewer) {
		t.Errorf("with no time left, for two runs: %q, want %q", found, want+fewer)
	}
	look := newLook(1)
	if found, _ = (probe{}).Only(w.place, idA, look); len(found) > 0 || look.left <= 0 || look.left >= lookTime {
		t.Errorf("with %v left of %v: %q", look.left, lookTime, found)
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
		"a part alone was merged": {func(t *testing.T, w world, dir string) {
			change(t, w.leaf("engine/a"), "a.txt", "one\n")
			change(t, w.leaf("engine/a"), "b.txt", "two\n")
			w.deliver(t)
			squash(t, dir)
			gitIn(t, dir, "rm", "-q", "b.txt")
			gitIn(t, dir, "commit", "-q", "--amend", "-m", "a part")
		}, []string{"engine/a: 2 commit(s)", gone}, nil},
		"it was reverted, and the file made again later": {func(t *testing.T, w world, dir string) {
			change(t, w.leaf("engine/a"), "a.txt", "one\n")
			w.deliver(t)
			squash(t, dir)
			gitIn(t, dir, "revert", "--no-edit", "HEAD")
			change(t, dir, "a.txt", "theirs\n")
		}, []string{"engine/a: 1 commit(s)", gone}, nil},
		"one of its files was reverted, and another changed": {func(t *testing.T, w world, dir string) {
			change(t, w.leaf("engine/a"), "a.txt", "one\n")
			change(t, w.leaf("engine/a"), "README.md", "the run's\n")
			w.deliver(t)
			squash(t, dir)
			change(t, dir, "a.txt", "theirs\n")
			gitIn(t, dir, "checkout", "-q", w.base["engine/a"], "--", "README.md")
			gitIn(t, dir, "commit", "-q", "-m", "back")
		}, []string{"engine/a: 2 commit(s)", gone}, nil},
		"a mode was taken back": {func(t *testing.T, w world, dir string) {
			leaf := w.leaf("engine/a")
			gitIn(t, leaf, "update-index", "--chmod=+x", "README.md")
			gitIn(t, leaf, "commit", "-q", "-m", "a program")
			gitIn(t, leaf, "checkout", "-q", "--", ".")
			w.deliver(t)
			squash(t, dir)
			gitIn(t, dir, "update-index", "--chmod=-x", "README.md")
			gitIn(t, dir, "commit", "-q", "-m", "no program")
		}, []string{"engine/a: 1 commit(s)", gone}, nil},
		"a mode was taken back, and the content changed": {func(t *testing.T, w world, dir string) {
			leaf := w.leaf("engine/a")
			gitIn(t, leaf, "update-index", "--chmod=+x", "README.md")
			gitIn(t, leaf, "commit", "-q", "-m", "a program")
			gitIn(t, leaf, "checkout", "-q", "--", ".")
			w.deliver(t)
			squash(t, dir)
			change(t, dir, "README.md", "theirs\n")
			gitIn(t, dir, "update-index", "--chmod=-x", "README.md")
			gitIn(t, dir, "commit", "-q", "--amend", "-m", "theirs, and no program")
		}, []string{"engine/a: 1 commit(s)", gone}, nil},
		"a content was taken back, and the mode kept": {func(t *testing.T, w world, dir string) {
			leaf := w.leaf("engine/a")
			write(t, filepath.Join(leaf, "README.md"), "the run's\n")
			gitIn(t, leaf, "add", "README.md")
			gitIn(t, leaf, "update-index", "--chmod=+x", "README.md")
			gitIn(t, leaf, "commit", "-q", "-m", "a program")
			gitIn(t, leaf, "checkout", "-q", "--", ".")
			w.deliver(t)
			squash(t, dir)
			gitIn(t, dir, "cat-file", "-e", w.base["engine/a"]+":README.md")
			change(t, dir, "README.md", gitIn(t, dir, "show", w.base["engine/a"]+":README.md")+"\n")
			if gitIn(t, dir, "rev-parse", "HEAD:README.md") != gitIn(t, dir, "rev-parse", w.base["engine/a"]+":README.md") {
				t.Fatal("the content is not that of the start")
			}
		}, []string{"engine/a: 1 commit(s)", gone}, nil},
		"one file of a folder was reverted, and another changed": {func(t *testing.T, w world, dir string) {
			leaf := w.leaf("engine/a")
			change(t, leaf, "d/a.txt", "one\n")
			change(t, leaf, "d/b.txt", "two\n")
			w.deliver(t)
			squash(t, dir)
			gitIn(t, dir, "rm", "-q", "d/b.txt")
			gitIn(t, dir, "commit", "-q", "-m", "without b")
			change(t, dir, "d/a.txt", "theirs\n")
		}, []string{"engine/a: 2 commit(s)", gone}, nil},
		"a side branch had it, and main took nothing of it": {func(t *testing.T, w world, dir string) {
			change(t, w.leaf("engine/a"), "a.txt", "one\n")
			w.deliver(t)
			start := gitIn(t, dir, "rev-parse", "HEAD")
			squash(t, dir)
			side := gitIn(t, dir, "rev-parse", "HEAD")
			gitIn(t, dir, "reset", "-q", "--hard", start)
			change(t, dir, "a.txt", "theirs\n")
			gitIn(t, dir, "merge", "-q", "-s", "ours", "-m", "nothing of it", side)
		}, []string{"engine/a: 1 commit(s)", gone}, nil},
		"changed since, and a file that the run dropped": {func(t *testing.T, w world, dir string) {
			leaf := w.leaf("engine/a")
			change(t, leaf, "a.txt", "one\n")
			change(t, leaf, "b.txt", "two\n")
			gitIn(t, leaf, "rm", "-q", "b.txt")
			gitIn(t, leaf, "commit", "-q", "-m", "without b")
			w.deliver(t)
			squash(t, dir)
			change(t, dir, "a.txt", "theirs\n")
		}, []string{"engine/a: 3 commit(s)", "that branch is gone. " + lost}, []string{"git fetch", gone}},
		"changed on one of two mains that differ, and never on the other": {func(t *testing.T, w world, dir string) {
			change(t, w.leaf("engine/a"), "a.txt", "one\n")
			w.deliver(t)
			fork(t, dir, func() { change(t, dir, "b.txt", "theirs\n") })
			squash(t, dir)
			change(t, dir, "a.txt", "mine\n")
		}, []string{"engine/a: 1 commit(s)", "Changes of it are in main and not in origin/main" + apart}, []string{gone}},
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
		}, []string{"engine/a: 1 commit(s)", gone + ". They may have been merged in part, changed when they were merged, or taken back since. Keep what"}, []string{"git fetch"}},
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

// The time is one for all the runs of a plan, and one for all that a removal looks at again.
func TestTheRunsOfACommandShareTheirLooks(t *testing.T) {
	t.Parallel()
	work, probe := t.TempDir(), newProbe()
	_, a := addCopy(t, work, idA)
	_, b := addCopy(t, work, idB)
	refs := []runindex.Ref{a, b}
	p, err := Make(refs, Request{Dirs: []string{a.Dir, b.Dir}, Level: Run, Work: work}, probe)
	if err != nil {
		t.Fatal(err)
	}
	if gone, err := Apply(p, index(t, refs...), probe, (&doctor{}).run); err != nil || len(gone) != 2 {
		t.Fatalf("removed %q, %v", gone, err)
	}
	if l := probe.looks; len(l) != 4 || l[0] == nil || l[0] != l[1] || l[2] == nil || l[2] != l[3] || l[0] == l[2] || l[0].runs != 2 || l[2].runs != 2 {
		t.Errorf("the looks are %v, want one for the plan and one for the removal", l)
	}
}
