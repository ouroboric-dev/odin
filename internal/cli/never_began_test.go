package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// A ygg that was killed between the copy and the run's records leaves a folder that every command names.
//
// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestARunThatNeverBeganIsNamed(t *testing.T) {
	work := workFolder(t)
	dir, _ := project(t, "script.yaml", "")
	const id = "20261226-090000-a1b2c3"
	c, _, err := runcopy.Make(t.Context(), runcopy.Spec{Work: work, Run: id, Project: dir})
	if err != nil {
		t.Fatal(err)
	}
	root := runcopy.Root(work, id)
	copied := filepath.Join(root, c.Name)
	t.Chdir(t.TempDir())
	commands := [][]string{{"run", "resume", id}, {"view", "status", id}, {"view", "status", id, "--project", dir},
		{"run", "rm", id, "--no-containers"}, {"run", "rm", id, "--no-containers", "--project", dir}, {"run", "rm", id, "--no-containers", "--project", copied}}
	named := func(t *testing.T, want bool) {
		t.Helper()
		for _, args := range commands {
			code, out, errOut := ygg(t, args...)
			said := strings.Contains(out+errOut, "never began") && strings.Contains(out+errOut, root) && strings.Contains(out+errOut, "may be deleted")
			if code != ExitRefused || said != want {
				t.Errorf("%q: exit %d, says that it never began: %v, want %v:\n%s%s", args, code, said, want, out, errOut)
			}
		}
	}
	t.Run("made now", func(t *testing.T) {
		for _, args := range commands {
			code, out, errOut := ygg(t, args...)
			if said := out + errOut; code != ExitRefused || !strings.Contains(said, root) || !strings.Contains(said, "a ygg may be starting it now: try again later") || strings.Contains(said, "delete") {
				t.Errorf("%q: exit %d:\n%s", args, code, said)
			}
		}
	})
	aged(t, root, 2*time.Hour)
	t.Run("a whole copy", func(t *testing.T) { named(t, true) })
	t.Run("a folder for its records", func(t *testing.T) {
		if err := os.MkdirAll(filepath.Join(run.Dir(copied, id), "home"), 0o755); err != nil {
			t.Fatal(err)
		}
		put(t, filepath.Join(run.Dir(copied, id), "ledger.jsonl"), "")
		aged(t, root, 2*time.Hour)
		named(t, true)
	})
	t.Run("a copy that is not finished", func(t *testing.T) {
		if err := os.Rename(filepath.Join(copied, ".factory"), filepath.Join(work, "aside")); err != nil {
			t.Fatal(err)
		}
		note := filepath.Join(root, runcopy.File)
		kept := read(t, note)
		making := filepath.Join(root, runcopy.Making)
		put(t, making, kept) // killed between the two notes
		aged(t, root, 2*time.Hour)
		named(t, true)
		if err := os.Remove(note); err != nil {
			t.Fatal(err)
		}
		aged(t, root, 2*time.Hour)
		named(t, true)
		if err := os.Remove(making); err != nil { // and nobody knows what became of it
			t.Fatal(err)
		}
		aged(t, root, 48*time.Hour)
		named(t, false)
		put(t, note, kept)
		if err := os.Rename(filepath.Join(work, "aside"), filepath.Join(copied, ".factory")); err != nil {
			t.Fatal(err)
		}
	})
	// Its run.json is lost, and its work may be in the copy.
	t.Run("a run with a ledger", func(t *testing.T) {
		put(t, filepath.Join(run.Dir(copied, id), "ledger.jsonl"), "{}\n")
		named(t, false)
		aged(t, root, 48*time.Hour)
		s, err := runcopy.Look(t.Context(), work, time.Now())
		if err != nil || len(s.Left) != 0 || len(s.Damaged) != 1 {
			t.Errorf("the survey is %+v, %v; want one damaged folder", s, err)
		}
	})
}

// aged makes everything in dir as old as age.
func aged(t *testing.T, dir string, age time.Duration) {
	t.Helper()
	then := time.Now().Add(-age)
	if err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.Type()&os.ModeSymlink != 0 {
			return err
		}
		return os.Chtimes(p, then, then)
	}); err != nil {
		t.Fatal(err)
	}
}

// The records of a run can go while its commits are still in the copy, and nowhere else. No command then says that the run never began, or
// that its folder may go.
//
// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestACopyWithCommitsIsNeverCalledUnbegun(t *testing.T) {
	remove := func(t *testing.T, paths ...string) {
		t.Helper()
		for _, p := range paths {
			if err := os.RemoveAll(p); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, lose := range map[string]func(t *testing.T, copied, records string){
		"git clean in the copy":                func(t *testing.T, copied, _ string) { gitIn(t, copied, "clean", "-ffdxq") },
		"the folder of the records is deleted": func(t *testing.T, _, records string) { remove(t, records) },
		"no run.json and no ledger": func(t *testing.T, _, records string) {
			remove(t, filepath.Join(records, "run.json"), filepath.Join(records, "ledger.jsonl"))
		},
		"no run.json and an empty ledger": func(t *testing.T, _, records string) {
			remove(t, filepath.Join(records, "run.json"))
			put(t, filepath.Join(records, "ledger.jsonl"), "")
		},
		"no copy.json and no .factory": func(t *testing.T, copied, _ string) {
			remove(t, filepath.Join(copied, ".factory"), filepath.Join(filepath.Dir(copied), runcopy.File))
		},
		"no copy.json, and a link in place of the copy": func(t *testing.T, copied, _ string) {
			remove(t, filepath.Join(filepath.Dir(copied), runcopy.File))
			away := filepath.Join(t.TempDir(), "away")
			if err := os.Rename(copied, away); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(away, copied); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			work := workFolder(t)
			dir, copied, id := doneToy(t, work)
			root := runcopy.Root(work, id)
			lose(t, copied, run.Dir(copied, id))
			aged(t, root, 48*time.Hour)
			t.Chdir(t.TempDir())
			for _, forgotten := range []bool{false, true} { // rm of a run that the index holds, and of one that it does not
				if forgotten {
					idx, err := index()
					if err != nil {
						t.Fatal(err)
					}
					if err := idx.RemoveDirs([]string{run.Dir(copied, id)}); err != nil {
						t.Fatal(err)
					}
				}
				for _, args := range [][]string{{"run", "resume", id}, {"view", "status", id}, {"view", "status", id, "--project", dir},
					{"run", "rm", id, "--no-containers"}, {"run", "rm", id, "--no-containers", "--project", dir}} {
					code, out, errOut := ygg(t, args...)
					said := out + errOut
					for _, w := range []string{"never began", "delete", "by hand", "start the run again", "try again later"} {
						if strings.Contains(said, w) {
							t.Errorf("%q says %q:\n%s", args, w, said)
						}
					}
					if code != ExitRefused || (forgotten || args[1] != "rm") && (!strings.Contains(said, root) || !strings.Contains(said, "look into it first")) {
						t.Errorf("%q: exit %d:\n%s", args, code, said)
					}
				}
			}
			var out strings.Builder
			c := &command{ctx: t.Context(), out: &out, err: &out}
			c.checkHostCopies(work, func(level, what, msg, fix string) { out.WriteString(level + " " + msg + "\nfix: " + fix + "\n") }, func(level, what, msg string) {})
			if strings.Contains(out.String(), "rm -r") || !strings.Contains(out.String(), "WARN "+root+" is damaged") || !strings.Contains(out.String(), "look into it first") {
				t.Errorf("doctor says:\n%s", out.String())
			}
			if _, err := os.Lstat(root); err != nil {
				t.Error(err)
			}
		})
	}
}

// What a person did in a copy whose run never began is in none of the operator's repositories.
//
// serial: sets HOME and YGG_HOME.
func TestACopyWithWorkOfAPersonIsNeverCalledUnbegun(t *testing.T) {
	const id = "20261226-090000-a1b2c3"
	commit := func(t *testing.T, repo string) {
		t.Helper()
		if _, err := git.Run(t.Context(), repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "mine"); err != nil {
			t.Fatal(err)
		}
	}
	for name, change := range map[string]func(t *testing.T, copied string){
		"on main":      commit,
		"in the leaf":  func(t *testing.T, copied string) { commit(t, filepath.Join(copied, "repos", "app")) },
		"on no branch": func(t *testing.T, copied string) { gitIn(t, copied, "switch", "-q", "--detach"); commit(t, copied) },
		"taken back": func(t *testing.T, copied string) {
			commit(t, copied)
			gitIn(t, copied, "reset", "-q", "--hard", "HEAD^")
		},
		"in a stash": func(t *testing.T, copied string) {
			put(t, filepath.Join(copied, "umbrella.yaml"), "x\n")
			gitIn(t, copied, "-c", "user.name=t", "-c", "user.email=t@example.com", "stash", "-q")
		},
		"in a repository of their own": func(t *testing.T, copied string) {
			gitIn(t, copied, "init", "-q", "mine")
			commit(t, filepath.Join(copied, "mine"))
		},
		"a branch of the run": func(t *testing.T, copied string) {
			gitIn(t, filepath.Join(copied, "repos", "app"), "branch", "ygg/"+id)
		},
		"records that cannot be read": func(t *testing.T, copied string) {
			if err := os.MkdirAll(filepath.Join(copied, ".factory", "runs"), 0o700); err != nil {
				t.Fatal(err)
			}
		},
		"a new file":             func(t *testing.T, copied string) { put(t, filepath.Join(copied, "mine.txt"), "x\n") },
		"a changed file":         func(t *testing.T, copied string) { put(t, filepath.Join(copied, "umbrella.yaml"), "x\n") },
		"a new file in the leaf": func(t *testing.T, copied string) { put(t, filepath.Join(copied, "repos", "app", "mine.txt"), "x\n") },
		"a staged file, gone from the disk": func(t *testing.T, copied string) {
			put(t, filepath.Join(copied, "mine.txt"), "x\n")
			gitIn(t, copied, "add", "mine.txt")
			if err := os.Remove(filepath.Join(copied, "mine.txt")); err != nil {
				t.Fatal(err)
			}
		},
		"a changed file that git is told not to look at": func(t *testing.T, copied string) {
			gitIn(t, copied, "update-index", "--skip-worktree", "umbrella.yaml")
			put(t, filepath.Join(copied, "umbrella.yaml"), "x\n")
		},
		"a linked working tree": func(t *testing.T, copied string) {
			gitIn(t, copied, "worktree", "add", "-q", "--detach", filepath.Join(t.TempDir(), "linked"))
		},
		"a file beside the copy":   func(t *testing.T, copied string) { put(t, filepath.Join(filepath.Dir(copied), "notes.md"), "x\n") },
		"a folder beside the copy": func(t *testing.T, copied string) { madeDir(t, filepath.Join(filepath.Dir(copied), "notes")) },
		"no .git": func(t *testing.T, copied string) {
			if err := os.RemoveAll(filepath.Join(copied, ".git")); err != nil {
				t.Fatal(err)
			}
		},
		"an empty copy": func(t *testing.T, copied string) {
			if err := os.RemoveAll(copied); err != nil {
				t.Fatal(err)
			}
			madeDir(t, copied)
		},
		"another name": func(t *testing.T, copied string) {
			if err := os.Rename(copied, copied+"-2"); err != nil {
				t.Fatal(err)
			}
		},
		"no copy.json, and a folder beside the copy": func(t *testing.T, copied string) {
			madeDir(t, filepath.Join(filepath.Dir(copied), "notes"))
			if err := os.Remove(filepath.Join(filepath.Dir(copied), runcopy.File)); err != nil {
				t.Fatal(err)
			}
		},
		"no git folder of the leaf": func(t *testing.T, copied string) {
			if err := os.RemoveAll(filepath.Join(copied, ".git", "modules")); err != nil {
				t.Fatal(err)
			}
		},
		"no copy.json, and a new file in the leaf": func(t *testing.T, copied string) {
			put(t, filepath.Join(copied, "repos", "app", "mine.txt"), "x\n")
			if err := os.Remove(filepath.Join(filepath.Dir(copied), runcopy.File)); err != nil {
				t.Fatal(err)
			}
		},
		"no copy.json and no .git": func(t *testing.T, copied string) {
			for _, p := range []string{filepath.Join(copied, ".git"), filepath.Join(filepath.Dir(copied), runcopy.File)} {
				if err := os.RemoveAll(p); err != nil {
					t.Fatal(err)
				}
			}
		},
		"not readable": func(t *testing.T, copied string) { put(t, filepath.Join(copied, ".git", "HEAD"), "nonsense\n") },
	} {
		t.Run(name, func(t *testing.T) {
			work := workFolder(t)
			dir, _ := leafWithFiles(t)
			c, _, err := runcopy.Make(t.Context(), runcopy.Spec{Work: work, Run: id, Project: dir})
			if err != nil {
				t.Fatal(err)
			}
			root := runcopy.Root(work, id)
			aged(t, root, 48*time.Hour)
			if said := runcopy.NoRun(work, id); !strings.Contains(said, "never began") {
				t.Fatalf("before: %q", said)
			}
			change(t, filepath.Join(root, c.Name))
			aged(t, root, 48*time.Hour)
			if name == "records that cannot be read" {
				if os.Getuid() == 0 {
					t.Skip("root reads any folder")
				}
				runs := filepath.Join(root, c.Name, ".factory", "runs")
				if err := os.Chmod(runs, 0); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(runs, 0o700) }) //nolint:gosec // t.TempDir removes it
			}
			if said := runcopy.NoRun(work, id); strings.Contains(said, "delete") || !strings.Contains(said, "look into it first") {
				t.Errorf("after: %q", said)
			}
			s, err := runcopy.Look(t.Context(), work, time.Now())
			if err != nil || len(s.Left) != 0 || len(s.Damaged) != 1 {
				t.Errorf("the survey is %+v, %v; want one damaged folder", s, err)
			}
		})
	}
}

func leafWithFiles(t *testing.T) (dir, leaf string) {
	t.Helper()
	dir = treetest.Project(t, "repos/app")
	gitIn(t, dir, "submodule", "update", "-q", "--init")
	return dir, filepath.Join(dir, "repos", "app")
}
