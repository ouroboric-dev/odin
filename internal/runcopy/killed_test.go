package runcopy

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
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
		if _, _, err := Make(t.Context(), Spec{Work: work, Run: killedRun, Project: project, Nested: true}); err != nil {
			t.Fatal(err)
		}
		return
	}
	home(t)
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
	killedAnywhere(t, dir, ".git", ".git/modules/engine/a")
}

// The same for a project that lists one, which has a git folder of its own in the copy.
//
// serial: sets HOME.
func TestAKilledNestedCopyMayBeDeleted(t *testing.T) {
	home(t)
	leaf := treetest.Node{Owner: "example-studio", Visibility: gungnir.VisibilityPrivate, Leaf: true}
	dir := treetest.Build(t, treetest.Node{Owner: "example-studio", Visibility: gungnir.VisibilityPrivate, Children: map[string]treetest.Node{
		"products/shop": {Owner: "example-studio", Visibility: gungnir.VisibilityPrivate, Children: map[string]treetest.Node{"repos/api": leaf}}}})
	run(t, dir, "submodule", "update", "-q", "--init", "--recursive")
	killedAnywhere(t, dir, ".git", "products/shop/.git", "products/shop/.git/modules/repos/api")
}

// killedAnywhere kills a ygg at each git command of its copy of the project at dir, and looks at what is left. gitDirs is the git folders
// of the copy.
func killedAnywhere(t *testing.T, dir string, gitDirs ...string) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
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
			copied, _ := filepath.Glob(filepath.Join(root, "*", ".git"))
			for i := range copied {
				copied[i] = filepath.Dir(copied[i])
			}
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
			for _, in := range gitDirs {
				g := filepath.Join(copied[0], in)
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
	if seen["clone"] < len(gitDirs) || seen["checkout"] < len(gitDirs) {
		t.Errorf("the test cut off %v; want each clone and each first checkout", seen)
	}
}

// A note of a copy that is not finished lets the folder go when all that is in it is as Make can have left it. What a person did there
// keeps it, wherever git put that, and so does a folder with no such note.
//
// serial: sets HOME.
func TestAPartOfACopy(t *testing.T) {
	const name, email = "user.name=t", "user.email=t@example.com"
	staged := func(t *testing.T, copied string, how ...string) {
		put(t, filepath.Join(copied, "mine.txt"), "a person's\n")
		run(t, copied, append(how, "add", "mine.txt")...)
		remove(t, filepath.Join(copied, "mine.txt"))
	}
	// takenBack leaves a commit that no ref has.
	takenBack := func(t *testing.T, copied string) {
		run(t, copied, "-c", name, "-c", email, "commit", "-q", "--allow-empty", "-m", "mine")
		run(t, copied, "reset", "-q", "HEAD^")
		remove(t, filepath.Join(copied, ".git", "ORIG_HEAD"))
	}
	leafOf := func(copied string) (tree, gitDir string) {
		return filepath.Join(copied, "engine", "a"), filepath.Join(copied, ".git", "modules", "engine", "a")
	}
	// begun puts the project of the copy back to a checkout that was cut off: no index, and a part of the files.
	begun := func(t *testing.T, copied string) {
		_, gitDir := leafOf(copied)
		remove(t, gitDir)
		remove(t, filepath.Join(copied, "engine", "a", ".git"))
		empty(t, filepath.Join(copied, "engine", "a"))
		remove(t, filepath.Join(copied, ".git", "index"))
		remove(t, filepath.Join(copied, ".gitmodules"))
		put(t, filepath.Join(copied, "umbrella.yaml"), "")
	}
	for name, c := range map[string]struct {
		change func(t *testing.T, copied, mark string)
		gone   bool
	}{
		"all of it":            {func(*testing.T, string, string) {}, true},
		"nothing but the note": {func(t *testing.T, copied, _ string) { remove(t, copied) }, true},
		"an empty folder":      {func(t *testing.T, copied, _ string) { empty(t, copied) }, true},
		"a note cut off": {func(t *testing.T, copied, _ string) {
			remove(t, copied)
			put(t, filepath.Join(filepath.Dir(copied), Making), "{")
		}, true},
		"a note cut off, beside a copy": {func(t *testing.T, copied, _ string) {
			put(t, filepath.Join(filepath.Dir(copied), Making), "{")
		}, false},
		"copy.json cut off": {func(t *testing.T, copied, _ string) {
			put(t, filepath.Join(filepath.Dir(copied), "copy-123456"), "{")
		}, true},
		"a file named almost so": {func(t *testing.T, copied, _ string) {
			put(t, filepath.Join(filepath.Dir(copied), "copy-notes"), "a person's\n")
		}, false},
		"no note": {func(t *testing.T, copied, _ string) {
			remove(t, filepath.Join(filepath.Dir(copied), Making))
		}, false},
		"a leaf that is not joined yet": {func(t *testing.T, copied, _ string) { unjoined(t, copied) }, true},
		"a file in such a leaf": {func(t *testing.T, copied, _ string) {
			unjoined(t, copied)
			put(t, filepath.Join(copied, "engine", "a", "mine.txt"), "x\n")
		}, false},
		"a rebase in such a leaf": {func(t *testing.T, copied, _ string) {
			unjoined(t, copied)
			_, gitDir := leafOf(copied)
			put(t, filepath.Join(gitDir, "rebase-merge", "autostash"), "x\n")
		}, false},
		"a working tree linked to such a leaf": {func(t *testing.T, copied, _ string) {
			unjoined(t, copied)
			_, gitDir := leafOf(copied)
			run(t, copied, "--git-dir="+gitDir, "worktree", "add", "-q", "--detach", filepath.Join(t.TempDir(), "linked"))
		}, false},
		"a checkout cut off": {func(t *testing.T, copied, _ string) { begun(t, copied) }, true},
		"a new file in it": {func(t *testing.T, copied, _ string) {
			begun(t, copied)
			put(t, filepath.Join(copied, "mine.txt"), "")
		}, false},
		"a changed file in it": {func(t *testing.T, copied, _ string) {
			begun(t, copied)
			put(t, filepath.Join(copied, "umbrella.yaml"), "x\n")
		}, false},
		"another mode in it": {func(t *testing.T, copied, _ string) {
			begun(t, copied)
			put(t, filepath.Join(copied, "umbrella.yaml"), run(t, copied, "show", "main:umbrella.yaml")+"\n")
			if err := os.Chmod(filepath.Join(copied, "umbrella.yaml"), 0o755); err != nil { //nolint:gosec // the change to find
				t.Fatal(err)
			}
		}, false},
		"a file in the folder of a leaf that is not there yet": {func(t *testing.T, copied, _ string) {
			begun(t, copied)
			put(t, filepath.Join(copied, "engine", "a", "mine.txt"), "x\n")
		}, false},
		"staged, and git gc": {func(t *testing.T, copied, _ string) {
			staged(t, copied)
			run(t, copied, "gc", "-q")
		}, false},
		"staged, and git repack": {func(t *testing.T, copied, _ string) {
			staged(t, copied)
			run(t, copied, "repack", "-q", "-adk")
		}, false},
		"staged, and the loose objects packed": {func(t *testing.T, copied, _ string) {
			staged(t, copied)
			run(t, copied, "maintenance", "run", "--task=loose-objects")
			run(t, copied, "maintenance", "run", "--task=loose-objects") // the second removes them
		}, false},
		"a large file staged, which git packs at once": {func(t *testing.T, copied, _ string) {
			staged(t, copied, "-c", "core.bigFileThreshold=1")
		}, false},
		"a commit taken back, and its log": {func(t *testing.T, copied, _ string) {
			takenBack(t, copied)
			run(t, copied, "repack", "-q", "-ad", "-n")
		}, false},
		"a commit taken back, and what git repack leaves": {func(t *testing.T, copied, _ string) {
			takenBack(t, copied)
			run(t, copied, "repack", "-q", "-ad")
			remove(t, filepath.Join(copied, ".git", "logs"))
		}, false},
		"a commit taken back, and the pack of the maintenance": {func(t *testing.T, copied, _ string) {
			takenBack(t, copied)
			run(t, copied, "maintenance", "run", "--task=loose-objects")
			run(t, copied, "maintenance", "run", "--task=loose-objects")
			remove(t, filepath.Join(copied, ".git", "logs"))
		}, false},
		"a checkout cut off, where git splits the index": {func(t *testing.T, copied, _ string) {
			begun(t, copied)
			run(t, copied, "config", "core.splitIndex", "true")
		}, true},
		"files in a submodule that the project does not list": {func(t *testing.T, copied, _ string) {
			begun(t, copied)
			put(t, filepath.Join(copied, "unlisted", "mine.txt"), "x\n")
		}, false},
		"the git folder lost its HEAD and objects, and a leaf has a commit": {func(t *testing.T, copied, _ string) {
			tree, _ := leafOf(copied)
			commit(t, tree, "mine.txt", "x\n")
			remove(t, filepath.Join(copied, ".git", "HEAD"))
			remove(t, filepath.Join(copied, ".git", "objects"))
			alone(t, copied)
		}, false},
		"a git folder that lost its HEAD": {func(t *testing.T, copied, _ string) {
			remove(t, filepath.Join(copied, ".git", "HEAD"))
			alone(t, copied)
		}, false},
		"a file alone in the git folder": {func(t *testing.T, copied, _ string) {
			empty(t, copied)
			put(t, filepath.Join(copied, ".git", "mine.txt"), "x\n")
		}, false},
		"a file among the git folders of the leaves": {func(t *testing.T, copied, _ string) {
			put(t, filepath.Join(copied, ".git", "modules", "engine", "mine.txt"), "x\n")
		}, false},
		"a repository that ygg did not make": {func(t *testing.T, copied, _ string) {
			run(t, copied, "init", "-q", "--bare", filepath.Join(copied, ".git", "modules", "mine"))
		}, false},
		"git mv":     {func(t *testing.T, copied, _ string) { run(t, copied, "mv", "umbrella.yaml", "mine.yaml") }, false},
		"a deletion": {func(t *testing.T, copied, _ string) { remove(t, filepath.Join(copied, "umbrella.yaml")) }, false},
		"another mode": {func(t *testing.T, copied, _ string) {
			if err := os.Chmod(filepath.Join(copied, "umbrella.yaml"), 0o755); err != nil { //nolint:gosec // the change to find
				t.Fatal(err)
			}
		}, false},
		"an empty new file": {func(t *testing.T, copied, _ string) { put(t, filepath.Join(copied, "mine.txt"), "") }, false},
		"a file with a filter": {func(t *testing.T, copied, mark string) {
			put(t, filepath.Join(copied, ".git", "info", "attributes"), "*.txt filter=x\n")
			put(t, filepath.Join(copied, "mine.txt"), "x\n")
			for _, key := range []string{"clean", "process"} {
				run(t, copied, "config", "filter.x."+key, "touch '"+mark+"'; cat")
			}
		}, false},
		"a changed file with a filter in a checkout cut off": {func(t *testing.T, copied, mark string) {
			begun(t, copied)
			put(t, filepath.Join(copied, ".git", "info", "attributes"), "* filter=x\n")
			put(t, filepath.Join(copied, "umbrella.yaml"), "x\n")
			for _, key := range []string{"clean", "process"} {
				run(t, copied, "config", "filter.x."+key, "touch '"+mark+"'; cat")
			}
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			home(t)
			work, mark := t.TempDir(), filepath.Join(t.TempDir(), "mark")
			dir := checkedOut(t, "engine/a")
			run(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+run(t, dir, "rev-parse", "HEAD:engine/a")+",unlisted")
			run(t, dir, "commit", "-q", "-m", "a submodule that is no leaf")
			copied, _, err := Make(t.Context(), Spec{Work: work, Run: killedRun, Project: dir})
			if err != nil {
				t.Fatal(err)
			}
			root := Root(work, killedRun)
			unfinished(t, root)
			c.change(t, filepath.Join(root, copied.Name), mark)
			anHourAgo(t, root)
			before := files(t, root)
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
			if after := files(t, root); len(after) != len(before) {
				t.Errorf("the look changed the folder: %d files, and %d before", len(after), len(before))
			}
		})
	}
}

// unfinished puts the note of the copy in root back to what it is while the copy is made.
func unfinished(t *testing.T, root string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, File))
	if err != nil {
		t.Fatal(err)
	}
	var c Copy
	if err := json.Unmarshal(data, &c); err != nil {
		t.Fatal(err)
	}
	c.Tips = nil
	for path, l := range c.Leaves {
		l.Tips = nil
		c.Leaves[path] = l
	}
	if data, err = json.Marshal(c); err != nil {
		t.Fatal(err)
	}
	remove(t, filepath.Join(root, File))
	put(t, filepath.Join(root, Making), string(data))
}

// alone leaves nothing in dir but its git folder.
func alone(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != ".git" {
			remove(t, filepath.Join(dir, e.Name()))
		}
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

// Alone in the folder, only a file that ends before its JSON does is the note of a Make that was killed when it wrote it.
func TestWhatIsNoNoteThatWasCutOff(t *testing.T) {
	t.Parallel()
	const id = "20261226-120000-aaaaaa"
	for name, c := range map[string]struct {
		put  func(t *testing.T, note string)
		work bool
	}{
		"an empty file":         {func(t *testing.T, note string) { put(t, note, "") }, false},
		"the start of a note":   {func(t *testing.T, note string) { put(t, note, `{"version":1,"run":"2026`) }, false},
		"a folder":              {func(t *testing.T, note string) { put(t, filepath.Join(note, "x"), "") }, true},
		"a note of another run": {func(t *testing.T, note string) { put(t, note, `{"version":1,"run":"b","project":"/p","name":"a"}`) }, true},
		"a note of a newer ygg": {func(t *testing.T, note string) { put(t, note, `{"version":2}`) }, true},
		"a link that leads nowhere": {func(t *testing.T, note string) {
			if err := os.Symlink("nowhere", note); err != nil {
				t.Fatal(err)
			}
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := filepath.Join(t.TempDir(), id)
			if err := os.Mkdir(root, 0o700); err != nil {
				t.Fatal(err)
			}
			c.put(t, filepath.Join(root, Making))
			if work, _ := holdsWork(t.Context(), root, nil); work != c.work {
				t.Errorf("holdsWork = %v, want %v", work, c.work)
			}
		})
	}
}
