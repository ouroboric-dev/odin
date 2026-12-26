package runcopy

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// home gives the test a home of its own, so that no setting of the operator counts.
func home(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("YGG_HOME", filepath.Join(dir, "ygg"))
	return dir
}

// checkedOut is a project with its leaves checked out.
func checkedOut(t *testing.T, leaves ...string) string {
	t.Helper()
	dir := treetest.Project(t, leaves...)
	run(t, dir, "submodule", "update", "-q", "--init")
	return dir
}

func TestNotes(t *testing.T) {
	const (
		missing = "not committed: the run does not have them"
		lfs     = "with the filter lfs: the run has the pointers that git holds, not the contents"
	)
	for name, c := range map[string]struct {
		change func(t *testing.T, home, dir, leaf string)
		from   string
		want   []string
	}{
		"a clean project": {change: func(*testing.T, string, string, string) {}},
		"uncommitted changes": {
			change: func(t *testing.T, _, dir, leaf string) {
				put(t, filepath.Join(dir, "docs", "one.md"), "new\n")
				put(t, filepath.Join(dir, "docs", "two.md"), "new\n")
				put(t, filepath.Join(leaf, "README.md"), "changed\n")
			},
			want: []string{"the project: 2 files " + missing, "engine/a: 1 file " + missing},
		},
		"a leaf at another commit": {
			change: func(t *testing.T, _, _, leaf string) {
				run(t, leaf, "checkout", "-q", "-b", "wip")
				commit(t, leaf, "new.txt", "new\n")
			},
			want: []string{"the project: 1 file " + missing,
				"engine/a: you are on wip, with 1 commit that the run does not have: to have it, commit the new pin of engine/a in the project, and start from that commit"},
		},
		"a branch of the project": {
			change: func(t *testing.T, _, dir, _ string) {
				run(t, dir, "checkout", "-q", "-b", "my$work")
				commit(t, dir, "one.txt", "1\n")
				commit(t, dir, "two.txt", "2\n")
			},
			want: []string{"the project: you are on my$work, with 2 commits that the run does not have: to have them, start with --from 'my$work'"},
		},
		"a branch of the project that the run starts from": {
			change: func(t *testing.T, _, dir, _ string) {
				run(t, dir, "checkout", "-q", "-b", "wip")
				run(t, dir, "update-ref", "refs/remotes/origin/wip", commit(t, dir, "one.txt", "1\n"))
			},
			from: "wip",
		},
		"a branch with no commit of its own": {
			change: func(t *testing.T, _, dir, _ string) {
				run(t, dir, "checkout", "-q", "-b", "wip")
			},
		},
		"no branch, in the project and a leaf": {
			change: func(t *testing.T, _, dir, leaf string) {
				run(t, leaf, "checkout", "-q", "--detach")
				commit(t, leaf, "new.txt", "new\n")
				run(t, dir, "checkout", "-q", "--detach")
				run(t, dir, "commit", "-q", "-m", "a pin", "--", "engine/a")
			},
			want: []string{"the project: you are on no branch, with 1 commit that the run does not have: to have it, start with --from COMMIT"},
		},
		"a leaf ahead of what the project's branch pins": {
			change: func(t *testing.T, _, dir, leaf string) {
				run(t, leaf, "checkout", "-q", "-b", "wip")
				commit(t, leaf, "new.txt", "new\n")
				run(t, dir, "checkout", "-q", "-b", "feat")
				run(t, dir, "commit", "-q", "-m", "a pin", "--", "engine/a")
				commit(t, leaf, "newer.txt", "new\n")
			},
			want: []string{"the project: 1 file " + missing, "the project: you are on feat, with 1 commit that the run does not have: to have it, start with --from feat",
				"engine/a: you are on wip, with 2 commits that the run does not have: to have them, commit the new pin of engine/a in the project, and start from that commit"},
		},
		"a branch with the name of a tag": {
			change: func(t *testing.T, _, dir, _ string) {
				run(t, dir, "tag", "feat")
				run(t, dir, "checkout", "-q", "-b", "feat")
				commit(t, dir, "new.txt", "new\n")
			},
			want: []string{"the project: you are on feat, with 1 commit that the run does not have: to have it, start with --from refs/heads/feat"},
		},
		"new files in the folder .factory of a leaf": {
			change: func(t *testing.T, _, _, leaf string) { put(t, filepath.Join(leaf, ".factory", "mine.txt"), "x\n") },
			want:   []string{"engine/a: 1 file " + missing},
		},
		"a leaf ahead on its default branch": {
			change: func(t *testing.T, _, _, leaf string) {
				run(t, leaf, "checkout", "-q", "main")
				commit(t, leaf, "new.txt", "new\n")
			},
			want: []string{"the project: 1 file " + missing, "engine/a: 1 commit on main that the pinned commit lacks: the run does not have them"},
		},
		"a branch with no commit yet": {
			change: func(t *testing.T, _, dir, _ string) {
				run(t, dir, "symbolic-ref", "HEAD", "refs/heads/new")
				run(t, dir, "read-tree", "--empty")
			},
			want: []string{"the project: 4 files " + missing},
		},
		"the records of runs in place": {
			change: func(t *testing.T, _, dir, leaf string) {
				put(t, filepath.Join(dir, ".factory", "runs", "x", "run.json"), "{}\n")
				put(t, filepath.Join(dir, ".factory-mine"), "x\n")
			},
			want: []string{"the project: 1 file " + missing},
		},
		"a changed file in .factory that git has": {
			change: func(t *testing.T, _, dir, _ string) {
				run(t, dir, "update-ref", "refs/remotes/origin/main", commit(t, dir, ".factory/notes.md", "one\n"))
				put(t, filepath.Join(dir, ".factory", "notes.md"), "two\n")
			},
			want: []string{"the project: 1 file " + missing},
		},
		"files in a leaf that is not checked out": {
			change: func(t *testing.T, _, dir, leaf string) {
				if err := os.Remove(filepath.Join(leaf, ".git")); err != nil {
					t.Fatal(err)
				}
				if err := os.RemoveAll(filepath.Join(dir, "engine", "b")); err != nil {
					t.Fatal(err)
				}
			},
			want: []string{"engine/a: the folder holds files and is not checked out: the run does not have them"},
		},
		"what an ignore file names": {
			change: func(t *testing.T, home, dir, leaf string) {
				put(t, filepath.Join(home, ".gitconfig"), "[core]\n\texcludesFile = ~/mine\n[status]\n\tshowUntrackedFiles = no\n")
				put(t, filepath.Join(home, "mine"), "*.swp\n")
				put(t, filepath.Join(home, ".config", "git", "ignore"), "*.txt\n") // not git's place when the config names another
				put(t, filepath.Join(dir, "x.swp"), "")
				put(t, filepath.Join(leaf, "x.swp"), "")
				put(t, filepath.Join(dir, "x.txt"), "")
			},
			want: []string{"the project: 1 file " + missing},
		},
		"what the ignore file in its default place names": {
			change: func(t *testing.T, home, dir, _ string) {
				put(t, filepath.Join(home, ".config", "git", "ignore"), "*.swp\n")
				put(t, filepath.Join(dir, "x.swp"), "")
			},
		},
		"commits that origin lacks": {
			change: func(t *testing.T, _, dir, _ string) {
				commit(t, dir, "one.txt", "1\n")
				commit(t, dir, "two.txt", "2\n")
			},
			want: []string{"the project: 2 commits on main that origin lacks: they are in the run"},
		},
		"a branch behind origin": {
			change: func(t *testing.T, _, dir, _ string) {
				at := run(t, dir, "rev-parse", "HEAD")
				ahead := commit(t, dir, "one.txt", "1\n")
				run(t, dir, "update-ref", "refs/remotes/origin/main", ahead)
				run(t, dir, "reset", "-q", "--hard", at)
			},
			want: []string{"the project: 1 commit on origin/main, as last fetched, that main lacks: the run does not have them"},
		},
		"a pin behind": {
			change: func(t *testing.T, _, _, leaf string) {
				pin := run(t, leaf, "rev-parse", "HEAD")
				run(t, leaf, "checkout", "-q", "main")
				ahead := commit(t, leaf, "one.txt", "1\n")
				run(t, leaf, "update-ref", "refs/remotes/origin/main", ahead)
				run(t, leaf, "reset", "-q", "--hard", pin)
			},
			want: []string{"engine/a: 1 commit on main that the pinned commit lacks: the run does not have them"},
		},
		"files in Git LFS": {
			change: func(t *testing.T, _, dir, leaf string) {
				commit(t, dir, ".gitattributes", "# filter=lfs is only spoken of\n")
				commit(t, dir, "art/.gitattributes", "*.png filter=lfs diff=lfs merge=lfs -text\n")
				commit(t, dir, "sound/.gitattributes", "*.ogg -text filter=lfs\n")
				commit(t, dir, "x.gitattributes", "*.ogg filter=lfs\n")
				run(t, leaf, "checkout", "-q", "main")
				run(t, leaf, "update-ref", "refs/remotes/origin/main", commit(t, leaf, ".gitattributes", "*.bin filter=lfs\n"))
				run(t, dir, "commit", "-q", "-m", "a pin", "--", "engine/a")
				run(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
			},
			want: []string{"the project: 2 .gitattributes files " + lfs, "engine/a: 1 .gitattributes file " + lfs},
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := home(t)
			dir := checkedOut(t, "engine/a", "engine/b")
			c.change(t, h, dir, filepath.Join(dir, "engine", "a"))
			got, err := Notes(t.Context(), dir, c.from)
			for i := range c.want {
				if strings.Contains(c.want[i], "COMMIT") {
					c.want[i] = strings.Replace(c.want[i], "COMMIT", run(t, dir, "rev-parse", "HEAD"), 1)
				}
			}
			if err != nil || !slices.Equal(got, c.want) {
				t.Errorf("Notes() = %q, %v; want %q", got, err, c.want)
			}
			for _, line := range got { // what it tells a person to type brings the commits in
				if _, from, ok := strings.Cut(line, "start with --from "); ok {
					_, commit, err := Start(t.Context(), dir, strings.Trim(from, "'"))
					if head := run(t, dir, "rev-parse", "HEAD"); err != nil || commit != head {
						t.Errorf("--from %s starts at %q, %v; want %s", from, commit, err, head)
					}
				}
			}
		})
	}
}

// A leaf's files are a session's: neither its .git file nor a .gitattributes there starts a program of the operator's
// repository or finds another one.
func TestNotesStartNoProgram(t *testing.T) {
	home(t)
	dir := checkedOut(t, "engine/a")
	leaf := filepath.Join(dir, "engine", "a")
	mark := filepath.Join(t.TempDir(), "mark")
	program := filepath.Join(t.TempDir(), "program")
	put(t, program, "#!/bin/sh\ntouch '"+mark+"'\ncat\n")
	real := filepath.Join(dir, ".git", "modules", "engine", "a")
	for _, key := range []string{"filter.a=b.clean", "filter.a=b.smudge", "filter.a=b.process", "core.fsmonitor"} {
		run(t, leaf, "config", key, program)
	}
	run(t, leaf, "config", "filter.a=b.required", "true")
	put(t, filepath.Join(leaf, ".gitattributes"), "* filter=a=b\n")
	readme := filepath.Join(leaf, "README.md")
	was, err := os.ReadFile(readme)
	if err != nil {
		t.Fatal(err)
	}
	put(t, readme, strings.Repeat("x", len(was)))                             // of the same size, so git has to read it
	_, _ = git.Run(t.Context(), leaf, "-c", "core.fsmonitor=false", "status") // Odin's plain git runs the filter
	if _, err := os.Stat(mark); err != nil {
		t.Fatalf("the plant does not work: %v", err)
	}
	if err := os.Remove(mark); err != nil {
		t.Fatal(err)
	}
	planted := filepath.Join(t.TempDir(), "planted")
	run(t, dir, "clone", "-q", "--bare", real, planted)
	run(t, planted, "config", "core.bare", "false")
	run(t, planted, "config", "core.fsmonitor", program)
	put(t, filepath.Join(leaf, ".git"), "gitdir: "+planted+"\n")

	got, err := Notes(t.Context(), dir, "")
	if want := []string{"engine/a: 2 files not committed: the run does not have them"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("Notes() = %q, %v; want %q", got, err, want)
	}
	if _, err := os.Stat(mark); err == nil {
		t.Error("a program of the leaf's repository ran")
	}
}
