package runcopy

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	killedRun  = "20261226-090000-a1b2c3"
	killedMake = "ODIN_TEST_KILLED_MAKE" // <work folder>\n<project>, for this program as the ygg that is killed
)

// anHourAgo gives everything in dir a time in the past, a link too, so that no ygg can be at work there.
func anHourAgo(t *testing.T, dir string) {
	t.Helper()
	then := time.Now().Add(-2 * time.Hour).Format("200601021504")
	if out, err := exec.CommandContext(t.Context(), "find", dir, "-exec", "touch", "-h", "-t", then, "{}", "+").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

// A ygg that is killed while it copies leaves a folder with no copy.json at any place of the work: git by git, and with what a git
// that is killed with it leaves. No run began there and nobody worked there, so the folder may be deleted; with a file or a commit of a
// person in it, it is damaged. The test's git comes first on PATH, and kills the ygg before its n-th command, or when that one is a clone or a checkout, in the middle of it.
//
// serial: sets HOME.
func TestAKilledCopyMayBeDeletedUnlessAPersonWorkedThere(t *testing.T) {
	if at := os.Getenv(killedMake); at != "" {
		work, project, _ := strings.Cut(at, "\n")
		if _, _, err := Make(t.Context(), Spec{Work: work, Run: killedRun, Project: project}); err != nil {
			t.Fatal(err)
		}
		return
	}
	home(t)
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := checkedOut(t, "engine/a")
	commit(t, dir, "docs/one.md", "one\n")
	commit(t, dir, ".gitattributes", "*.crlf text eol=crlf\n")
	commit(t, dir, "docs/two.crlf", "one\ntwo\n")
	if err := os.Symlink("one.md", filepath.Join(dir, "docs", "link")); err != nil {
		t.Fatal(err)
	}
	run(t, dir, "add", "docs/link")
	run(t, dir, "commit", "-q", "-m", "a link")
	run(t, dir, "checkout", "-q", "-b", "wip", "HEAD~3") // the clone has this branch first
	commit(t, dir, "docs/one.md", "another\n")

	seen, cut := map[string]int{}, map[int]bool{} // cut is the commands that can be cut off halfway
	for _, how := range []string{"before", "halfway"} {
		for n := 1; ; n++ {
			if how == "halfway" && !cut[n] {
				if n > 200 {
					break
				}
				continue
			}
			if n == 200 {
				t.Fatal("the copy does not end")
			}
			work, bin := t.TempDir(), t.TempDir()
			put(t, filepath.Join(bin, "git"), "#!/bin/sh\nR='"+real+"'\nROOT='"+Root(work, killedRun)+"'\nHOW="+how+"\nB='"+bin+"'\n"+`
[ -d "$ROOT" ] || exec "$R" "$@"
echo x >>"$B/calls"
[ "$(wc -l <"$B/calls")" -eq `+fmt.Sprint(n)+` ] || exec "$R" "$@"
[ $HOW = before ] || "$R" "$@"
case "$*" in *" clone "* | *" checkout "*"--detach"*) echo cut >>"$B/cut" ;; esac
if [ $HOW = halfway ]; then
  case "$*" in
  *" clone "*) for d in $(find "$ROOT" -name HEAD -not -path '*/logs/*' -not -path '*/refs/*' -exec dirname {} \;); do
      [ -f "$d/index" ] || { rm -rf "$d/packed-refs" "$d/refs/heads" "$d/refs/remotes"; mkdir -p "$d/refs/heads" "$d/objects/pack"; echo part >"$d/objects/pack/tmp_pack_x"; rm -f "$d"/objects/pack/*.idx; echo clone >>"$B/part"; }
    done ;;
  *" checkout "*"--detach"*)
    for a in "$@"; do case "$a" in --git-dir=*) G="${a#--git-dir=}" ;; --work-tree=*) W="${a#--work-tree=}" ;; esac; done
    rm -f "$G/index"; : >"$G/index.lock"; echo "ref: refs/heads/wip" >"$G/HEAD"; [ -f "$W/README.md" ] && : >"$W/README.md"; rm -f "$W/umbrella.yaml"; echo checkout >>"$B/part" ;;
  esac
fi
kill -9 $PPID
`)
			if err := os.Chmod(filepath.Join(bin, "git"), 0o755); err != nil { //nolint:gosec // it must run
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), self, "-test.run=^TestAKilledCopyMayBeDeletedUnlessAPersonWorkedThere$")
			cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), killedMake+"="+work+"\n"+dir)
			out, err := cmd.CombinedOutput()
			if err == nil {
				if n < 10 {
					t.Fatalf("the copy was made with %d git commands:\n%s", n-1, out)
				}
				break
			}
			if !strings.Contains(err.Error(), "killed") {
				t.Fatalf("%v\n%s", err, out)
			}
			if _, err := os.Stat(filepath.Join(bin, "cut")); err == nil {
				cut[n] = true
			}
			if part, err := os.ReadFile(filepath.Join(bin, "part")); err == nil {
				for _, p := range strings.Fields(string(part)) {
					seen[p]++
				}
			}
			root := Root(work, killedRun)
			at := fmt.Sprintf("killed %s command %d", how, n)
			anHourAgo(t, root)
			if said := NoRun(work, killedRun); !strings.Contains(said, "never began") {
				all, _ := exec.CommandContext(t.Context(), "find", root, "-not", "-path", "*/hooks/*").Output()
				t.Fatalf("%s: %s\n%s", at, said, all)
			}
			copied, _ := filepath.Glob(filepath.Join(root, "*"))
			if len(copied) != 1 {
				continue
			}
			put(t, filepath.Join(copied[0], "mine.txt"), "a person's\n")
			anHourAgo(t, root)
			if said := NoRun(work, killedRun); !strings.Contains(said, "look into it first") {
				t.Errorf("%s, with a file of a person: %s", at, said)
			}
			if err := os.Remove(filepath.Join(copied[0], "mine.txt")); err != nil {
				t.Fatal(err)
			}
			// What a person staged or committed is kept by git alone.
			for _, g := range []string{filepath.Join(copied[0], ".git"), filepath.Join(copied[0], ".git", "modules", "engine", "a")} {
				if _, err := os.Stat(filepath.Join(g, "HEAD")); err != nil {
					continue
				}
				put(t, filepath.Join(work, "mine"), "a person's\n")
				object := run(t, work, "--git-dir="+g, "hash-object", "-w", filepath.Join(work, "mine"))
				anHourAgo(t, root)
				if said := NoRun(work, killedRun); !strings.Contains(said, "look into it first") {
					t.Errorf("%s, with an object of a person in %s: %s", at, g, said)
				}
				if err := os.Remove(filepath.Join(g, "objects", object[:2], object[2:])); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	if seen["clone"] < 2 || seen["checkout"] < 2 {
		t.Errorf("the test cut off %v; want each clone and each first checkout", seen)
	}
}

// What a kill leaves by itself may go, and what stands beside it or lost more may not.
//
// serial: sets HOME.
func TestAPartOfACopyWithNoNote(t *testing.T) {
	for name, c := range map[string]struct {
		change func(t *testing.T, copied, mark string)
		gone   bool
	}{
		"a git folder with nothing in it": {func(t *testing.T, copied, _ string) {
			empty(t, copied)
			put(t, filepath.Join(copied, ".git", "description"), "x\n")
			if err := os.MkdirAll(filepath.Join(copied, ".git", "objects", "pack"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, true},
		"a file beside such a git folder": {func(t *testing.T, copied, _ string) {
			empty(t, copied)
			put(t, filepath.Join(copied, ".git", "description"), "x\n")
			put(t, filepath.Join(copied, "mine.txt"), "x\n")
		}, false},
		"a git folder that lost its HEAD": {func(t *testing.T, copied, _ string) {
			remove(t, filepath.Join(copied, ".git", "HEAD"))
			entries, err := os.ReadDir(copied)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				if e.Name() != ".git" {
					remove(t, filepath.Join(copied, e.Name()))
				}
			}
		}, false},
		"a leaf that is not joined yet": {func(t *testing.T, copied, _ string) { unjoined(t, copied) }, true},
		"a file in such a leaf": {func(t *testing.T, copied, _ string) {
			unjoined(t, copied)
			put(t, filepath.Join(copied, "engine", "a", "mine.txt"), "x\n")
		}, false},
		"a file with a filter": {func(t *testing.T, copied, mark string) {
			put(t, filepath.Join(copied, ".git", "info", "attributes"), "*.txt filter=x\n")
			put(t, filepath.Join(copied, "mine.txt"), "x\n")
			for _, key := range []string{"clean", "process"} {
				run(t, copied, "config", "filter.x."+key, "touch '"+mark+"'; cat")
			}
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			home(t)
			work, mark := t.TempDir(), filepath.Join(t.TempDir(), "mark")
			copied, _, err := Make(t.Context(), Spec{Work: work, Run: killedRun, Project: checkedOut(t, "engine/a")})
			if err != nil {
				t.Fatal(err)
			}
			root := Root(work, killedRun)
			remove(t, filepath.Join(root, File))
			c.change(t, filepath.Join(root, copied.Name), mark)
			anHourAgo(t, root)
			want := "look into it first"
			if c.gone {
				want = "never began"
			}
			if said := NoRun(work, killedRun); !strings.Contains(said, want) {
				t.Errorf("%q, want %q", said, want)
			}
			if _, err := os.Lstat(mark); err == nil {
				t.Error("a filter of the copy ran")
			}
		})
	}
}

func remove(t *testing.T, path string) {
	t.Helper()
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
}

// empty makes dir a folder with nothing in it.
func empty(t *testing.T, dir string) {
	t.Helper()
	remove(t, dir)
	if err := os.Mkdir(dir, 0o755); err != nil { //nolint:gosec // as Make does
		t.Fatal(err)
	}
}

// unjoined puts the leaf of the copy back to where git clone left it.
func unjoined(t *testing.T, copied string) {
	t.Helper()
	leaf, gitDir := filepath.Join(copied, "engine", "a"), filepath.Join(copied, ".git", "modules", "engine", "a")
	run(t, copied, "--git-dir="+gitDir, "config", "--unset", "core.worktree")
	remove(t, filepath.Join(gitDir, "index"))
	empty(t, leaf)
	put(t, filepath.Join(leaf, ".git"), "gitdir: "+gitDir+"\n")
}
