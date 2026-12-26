package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// workFolder sets HOME and YGG_HOME to folders of the test's own, whose config.yaml names the work folder it returns.
func workFolder(t *testing.T) string {
	t.Helper()
	home, work := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YGG_HOME", filepath.Join(home, ".ygg"))
	if err := os.Mkdir(filepath.Join(home, ".ygg"), 0o700); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(home, ".ygg", "config.yaml"), "folder: "+work+"\n")
	return work
}

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// noRun fails the test when dir holds a run.
func noRun(t *testing.T, dir string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(dir, ".factory")); err == nil {
		t.Errorf("a refused run made .factory/ in %s", dir)
	}
}

// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestRunReadsTheConfigOfTheWorkFolder(t *testing.T) {
	work, toy := workFolder(t), toyRealm(t)
	inWork := filepath.Join(work, "factory.yaml")
	const broken = "roles: [\n"
	for _, c := range []struct {
		name       string
		here, work string   // what each factory.yaml holds: "good", "" for no file, else its text
		flag       string   // --config, when not ""
		read       string   // the config the run reads, "here", "work" or "flag"; "" for a refusal
		names      []string // a refusal: what the message holds, "here" and "work" being the two paths
		notNames   []string // and what it does not
	}{
		{name: "only the work folder has one", work: "good", read: "work"},
		{name: "the current folder's comes first", here: "good", work: broken, read: "here"},
		{name: "--config comes before both", here: broken, work: broken, flag: "good.yaml", read: "flag"},
		{name: "the current folder's does not parse", here: broken, work: "good", names: []string{"here"}, notNames: []string{"work"}},
		{name: "the current folder's is a link to nothing", here: "link", work: "good", names: []string{"here"}, notNames: []string{"work"}},
		{name: "the work folder's does not parse", work: broken, names: []string{"work"}},
		{name: "neither is there", names: []string{"here", "work"}},
		{name: "--config names no file", here: "good", work: "good", flag: "x.yaml", names: []string{"x.yaml"}, notNames: []string{"here", "work"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, config := project(t, "script.yaml", "")
			good, err := os.ReadFile(config) //nolint:gosec // the test's own file
			if err != nil {
				t.Fatal(err)
			}
			here := t.TempDir()
			t.Chdir(here)
			paths := map[string]string{"here": filepath.Join(here, "factory.yaml"), "work": inWork, "flag": filepath.Join(here, "good.yaml")}
			_ = os.Remove(inWork)
			put(t, paths["flag"], string(good))
			for which, body := range map[string]string{"here": c.here, "work": c.work} {
				switch body {
				case "":
				case "link":
					if err := os.Symlink(filepath.Join(here, "gone.yaml"), paths[which]); err != nil {
						t.Fatal(err)
					}
				case "good":
					put(t, paths[which], string(good))
				default:
					put(t, paths[which], body)
				}
			}
			args := []string{"run", "--disposable-clone", "--project", dir, "--graph", toy}
			if c.flag != "" {
				args = append(args, "--config", c.flag)
			}
			code, out, errOut := ygg(t, args...)
			if c.read != "" {
				if head := "project: " + dir + "\nconfig: " + paths[c.read] + "\n"; code != ExitStopped || !strings.HasPrefix(out, head) {
					t.Fatalf("exit %d, want %d and first the lines\n%s\ngot:\n%s%s", code, ExitStopped, head, out, errOut)
				}
				if s, err := run.LoadState(run.Dir(dir, runID(t, dir))); err != nil || s.ConfigPath != paths[c.read] {
					t.Errorf("the run recorded the config %q (%v), want %s", s.ConfigPath, err, paths[c.read])
				}
				return
			}
			if code != ExitRefused || strings.Contains(out, "config: ") {
				t.Errorf("exit %d, want %d and no config: line:\n%s%s", code, ExitRefused, out, errOut)
			}
			noRun(t, dir)
			name := func(s string) string {
				if p, ok := paths[s]; ok {
					return p
				}
				return s
			}
			for _, s := range c.names {
				if !strings.Contains(errOut, name(s)) {
					t.Errorf("the refusal does not name %s:\n%s", name(s), errOut)
				}
			}
			for _, s := range c.notNames {
				if strings.Contains(out+errOut, name(s)) {
					t.Errorf("the refusal names %s:\n%s", name(s), errOut)
				}
			}
		})
	}
	t.Run("the current folder is the work folder", func(t *testing.T) {
		dir := treetest.Project(t)
		_ = os.Remove(inWork)
		t.Chdir(work)
		code, _, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--graph", toy)
		if code != ExitRefused || strings.Count(errOut, inWork) != 1 {
			t.Errorf("exit %d, want %d naming %s once:\n%s", code, ExitRefused, inWork, errOut)
		}
	})
	t.Run("there is no config.yaml", func(t *testing.T) {
		dir := treetest.Project(t)
		here, home := t.TempDir(), filepath.Join(t.TempDir(), "ygg")
		t.Setenv("YGG_HOME", home)
		t.Chdir(here)
		code, _, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--graph", toy)
		if code != ExitRefused || !strings.Contains(errOut, filepath.Join(here, "factory.yaml")) ||
			!strings.Contains(errOut, filepath.Join(home, "config.yaml")) || !strings.Contains(errOut, "ygg init") {
			t.Errorf("exit %d, want %d naming both files and ygg init:\n%s", code, ExitRefused, errOut)
		}
	})
}

// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestRunFindsTheNearestProject(t *testing.T) {
	workFolder(t)
	toy := toyRealm(t)
	inside := func(t *testing.T, project string) string {
		t.Helper()
		d := filepath.Join(project, "engine", "odin", "internal")
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
		return d
	}
	t.Run("from a folder deep in the project", func(t *testing.T) {
		dir, config := project(t, "script.yaml", "")
		t.Chdir(inside(t, dir))
		code, out, errOut := ygg(t, "run", "--disposable-clone", "--config", config, "--graph", toy)
		if code != ExitStopped || !strings.HasPrefix(out, "project: "+dir+"\n") {
			t.Fatalf("exit %d, want %d and first the line project: %s:\n%s%s", code, ExitStopped, dir, out, errOut)
		}
		runID(t, dir) // the one run is in the project
	})
	t.Run("a product of a company, not the company", func(t *testing.T) {
		_, config := project(t, "script.yaml", "")
		company, product := treetest.SubProject(t)
		t.Chdir(inside(t, product))
		code, out, errOut := ygg(t, "run", "--disposable-clone", "--config", config, "--graph", toy)
		if code != ExitStopped {
			t.Fatalf("exit %d, want %d:\n%s%s", code, ExitStopped, out, errOut)
		}
		runID(t, product)
		noRun(t, company)
	})
	t.Run("--project names a folder in the project", func(t *testing.T) {
		dir, config := project(t, "script.yaml", "")
		inside(t, dir)
		t.Chdir(dir)
		named := filepath.Join("engine", "odin")
		code, _, errOut := ygg(t, "run", "--disposable-clone", "--project", named, "--config", config, "--graph", toy)
		if code != ExitRefused || !strings.Contains(errOut, filepath.Join(dir, named)) || !strings.Contains(errOut, "umbrella.yaml") {
			t.Errorf("exit %d, want %d naming the folder and umbrella.yaml:\n%s", code, ExitRefused, errOut)
		}
		noRun(t, dir)
		noRun(t, filepath.Join(dir, named))
	})
	for name, listed := range map[string]bool{"that the company lists": true, "that the company does not list": false} {
		t.Run("a project file that is a link to nothing, in a product "+name, func(t *testing.T) {
			_, config := project(t, "script.yaml", "")
			company, product := treetest.SubProject(t)
			if !listed {
				product = filepath.Join(company, "products", "e")
				if err := os.MkdirAll(product, 0o750); err != nil {
					t.Fatal(err)
				}
			}
			file := filepath.Join(product, "umbrella.yaml")
			_ = os.Remove(file)
			if err := os.Symlink(filepath.Join(product, "gone.yaml"), file); err != nil {
				t.Fatal(err)
			}
			t.Chdir(product)
			code, out, errOut := ygg(t, "run", "--disposable-clone", "--config", config, "--graph", toy)
			if code != ExitRefused || !strings.Contains(errOut, file) {
				t.Errorf("exit %d, want %d naming %s:\n%s%s", code, ExitRefused, file, out, errOut)
			}
			noRun(t, company)
			noRun(t, product)
		})
	}
	t.Run("a folder in no project", func(t *testing.T) {
		_, config := project(t, "script.yaml", "")
		here := t.TempDir()
		t.Chdir(here)
		code, _, errOut := ygg(t, "run", "--disposable-clone", "--config", config, "--graph", toy)
		if code != ExitRefused || !strings.Contains(errOut, here) || !strings.Contains(errOut, "umbrella.yaml") {
			t.Errorf("exit %d, want %d naming %s and umbrella.yaml:\n%s", code, ExitRefused, here, errOut)
		}
		noRun(t, here)
	})
}

// gitIn runs git in dir as a person does.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git.Run(t.Context(), dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestRunTakesOnlyACommittedConfigOfTheProject(t *testing.T) {
	work, toy := workFolder(t), toyRealm(t)
	const refusal = "--config"
	commit := func(t *testing.T, repo string) {
		t.Helper()
		gitIn(t, repo, "add", "-f", "factory.yaml")
		gitIn(t, repo, "commit", "-q", "-m", "a config")
	}
	change := func(t *testing.T, repo string) {
		t.Helper()
		f, err := os.OpenFile(filepath.Join(repo, "factory.yaml"), os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString("# changed\n"); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name string
		do   func(t *testing.T, repo string) // factory.yaml is in repo, untracked
		why  string                          // what the refusal says; "" when the file is used
	}{
		{"committed", commit, ""},
		{"untracked", func(*testing.T, string) {}, "not committed"},
		{"ignored", func(t *testing.T, repo string) {
			put(t, filepath.Join(repo, ".gitignore"), "factory.yaml\n")
			gitIn(t, repo, "add", ".gitignore")
			gitIn(t, repo, "commit", "-q", "-m", "ignore")
		}, "not committed"},
		{"only staged", func(t *testing.T, repo string) { gitIn(t, repo, "add", "factory.yaml") }, "not committed"},
		{"changed", func(t *testing.T, repo string) { commit(t, repo); change(t, repo) }, "differs"},
		{"changed and staged", func(t *testing.T, repo string) {
			commit(t, repo)
			change(t, repo)
			gitIn(t, repo, "add", "factory.yaml")
		}, "differs"},
		{"changed under assume-unchanged", func(t *testing.T, repo string) {
			commit(t, repo)
			gitIn(t, repo, "update-index", "--assume-unchanged", "factory.yaml")
			change(t, repo)
		}, "differs"},
		{"changed under skip-worktree", func(t *testing.T, repo string) {
			commit(t, repo)
			gitIn(t, repo, "update-index", "--skip-worktree", "factory.yaml")
			change(t, repo)
		}, "differs"},
		{"a committed link", func(t *testing.T, repo string) {
			file := filepath.Join(repo, "factory.yaml")
			if err := os.Rename(file, filepath.Join(repo, "real.yaml")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("real.yaml", file); err != nil {
				t.Fatal(err)
			}
			gitIn(t, repo, "add", "real.yaml")
			commit(t, repo)
		}, "symbolic link"},
		{"a branch of a run", func(t *testing.T, repo string) {
			commit(t, repo)
			gitIn(t, repo, "switch", "-q", "-c", "ygg/20260101-000000-abcdef")
		}, "ygg/20260101-000000-abcdef"},
		{"no commit at HEAD", func(t *testing.T, repo string) {
			commit(t, repo)
			gitIn(t, repo, "symbolic-ref", "HEAD", "refs/heads/none")
		}, "git"},
	} {
		for _, in := range []string{"the project", "a leaf"} {
			t.Run(c.name+" in "+in, func(t *testing.T) {
				_, config := project(t, "script.yaml", "")
				good, err := os.ReadFile(config) //nolint:gosec // the test's own file
				if err != nil {
					t.Fatal(err)
				}
				var dir, repo string
				if in == "a leaf" {
					dir = treetest.Project(t, "repos/app")
					gitIn(t, dir, "submodule", "update", "--init", "-q")
					repo = filepath.Join(dir, "repos", "app")
				} else {
					dir = treetest.Project(t)
					repo = dir
				}
				put(t, filepath.Join(work, "factory.yaml"), "roles: [\n") // never read
				put(t, filepath.Join(repo, "factory.yaml"), string(good))
				c.do(t, repo)
				t.Chdir(repo)
				code, out, errOut := ygg(t, "run", "--disposable-clone", "--graph", toy)
				if c.why == "" {
					if code != ExitStopped || !strings.Contains(out, "config: "+filepath.Join(repo, "factory.yaml")+"\n") {
						t.Fatalf("exit %d, want %d with the file:\n%s%s", code, ExitStopped, out, errOut)
					}
					return
				}
				line := strings.TrimSpace(errOut)
				if code != ExitRefused || strings.Contains(line, "\n") || !strings.Contains(line, filepath.Join(repo, "factory.yaml")) ||
					!strings.Contains(line, c.why) || !strings.Contains(line, refusal) || out != "" {
					t.Errorf("exit %d, want %d and one line with the path, %q and --config:\n%s%s", code, ExitRefused, c.why, out, errOut)
				}
				noRun(t, dir)
				if _, _, errOut := ygg(t, "run", "--disposable-clone", "--config", "factory.yaml", "--graph", toy); strings.Contains(errOut, refusal) {
					t.Errorf("a file that --config names is checked:\n%s", errOut)
				}
			})
		}
	}
	t.Run("the .git file of the leaf points elsewhere", func(t *testing.T) {
		_, config := project(t, "script.yaml", "")
		good, _ := os.ReadFile(config) //nolint:gosec // the test's own file
		dir, other := treetest.Project(t, "repos/app"), t.TempDir()
		gitIn(t, dir, "submodule", "update", "--init", "-q")
		leaf := filepath.Join(dir, "repos", "app")
		put(t, filepath.Join(leaf, "factory.yaml"), string(good))
		gitIn(t, other, "init", "-q")
		put(t, filepath.Join(other, "factory.yaml"), string(good))
		commit(t, other)
		put(t, filepath.Join(leaf, ".git"), "gitdir: "+filepath.Join(other, ".git")+"\n")
		if gitIn(t, leaf, "ls-files") != "factory.yaml" {
			t.Fatal("a plain git in the leaf does not read the other repository")
		}
		t.Chdir(leaf)
		if code, out, errOut := ygg(t, "run", "--disposable-clone", "--graph", toy); code != ExitRefused || !strings.Contains(errOut, "not committed") {
			t.Errorf("exit %d, want %d:\n%s%s", code, ExitRefused, out, errOut)
		}
	})
	t.Run("the folder is reached through a link", func(t *testing.T) {
		dir, config := project(t, "script.yaml", "")
		good, _ := os.ReadFile(config) //nolint:gosec // the test's own file
		put(t, filepath.Join(dir, "factory.yaml"), string(good))
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(dir, link); err != nil {
			t.Fatal(err)
		}
		t.Chdir(link)
		if code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--graph", toy); code != ExitRefused || !strings.Contains(errOut, "not committed") {
			t.Errorf("exit %d, want %d:\n%s%s", code, ExitRefused, out, errOut)
		}
	})
	t.Run("a link in the project leads out of it", func(t *testing.T) {
		dir, config := project(t, "script.yaml", "")
		link := filepath.Join(dir, "conf")
		if err := os.Symlink(filepath.Dir(config), link); err != nil {
			t.Fatal(err)
		}
		t.Chdir(link)
		if code, out, errOut := ygg(t, "run", "--disposable-clone", "--graph", toy); code != ExitRefused || !strings.Contains(errOut, "symbolic link") {
			t.Errorf("exit %d, want %d:\n%s%s", code, ExitRefused, out, errOut)
		}
	})
	t.Run("the file is in another project than the run's", func(t *testing.T) {
		dir, config := project(t, "script.yaml", "")
		good, _ := os.ReadFile(config) //nolint:gosec // the test's own file
		other := treetest.Project(t, "repos/app")
		gitIn(t, other, "submodule", "update", "--init", "-q")
		for _, repo := range []string{other, filepath.Join(other, "repos", "app")} {
			put(t, filepath.Join(repo, "factory.yaml"), string(good))
			t.Chdir(repo)
			if code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--graph", toy); code != ExitRefused || !strings.Contains(errOut, "not committed") {
				t.Errorf("in %s: exit %d, want %d:\n%s%s", repo, code, ExitRefused, out, errOut)
			}
			noRun(t, dir)
		}
		gitIn(t, other, "add", "factory.yaml")
		gitIn(t, other, "commit", "-q", "-m", "a config", "--", "factory.yaml")
		t.Chdir(other)
		if code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--graph", toy); code != ExitStopped {
			t.Errorf("a committed one: exit %d, want %d:\n%s%s", code, ExitStopped, out, errOut)
		}
	})
	// The leaf is a leaf because the project above lists it, whatever a session writes into it.
	t.Run("the leaf holds a project file and a repository of a session's", func(t *testing.T) {
		_, config := project(t, "script.yaml", "")
		good, _ := os.ReadFile(config) //nolint:gosec // the test's own file
		dir := treetest.Project(t, "repos/app")
		gitIn(t, dir, "submodule", "update", "--init", "-q")
		leaf := filepath.Join(dir, "repos", "app")
		put(t, filepath.Join(leaf, "factory.yaml"), string(good))
		own, err := os.ReadFile(filepath.Join(treetest.Project(t), "umbrella.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		put(t, filepath.Join(leaf, "umbrella.yaml"), string(own))
		planted := filepath.Join(leaf, "planted")
		if err := os.Mkdir(planted, 0o750); err != nil {
			t.Fatal(err)
		}
		gitIn(t, planted, "init", "-q")
		put(t, filepath.Join(planted, "factory.yaml"), string(good))
		commit(t, planted)
		put(t, filepath.Join(leaf, ".git"), "gitdir: planted/.git\n")
		t.Chdir(leaf)
		if code, out, errOut := ygg(t, "run", "--disposable-clone", "--graph", toy); code != ExitRefused || !strings.Contains(errOut, "not committed") {
			t.Errorf("exit %d, want %d:\n%s%s", code, ExitRefused, out, errOut)
		}
		noRun(t, leaf)
	})
	// setup is a project with one leaf, checked out when leaf is set, and the text of a good config.
	setup := func(t *testing.T, leaf bool) (dir, good string) {
		t.Helper()
		_, config := project(t, "script.yaml", "")
		b, err := os.ReadFile(config) //nolint:gosec // the test's own file
		if err != nil {
			t.Fatal(err)
		}
		dir = treetest.Project(t, "repos/app")
		if leaf {
			gitIn(t, dir, "submodule", "update", "--init", "-q")
		}
		return dir, string(b)
	}
	refused := func(t *testing.T, at, why string) {
		t.Helper()
		t.Chdir(at)
		if code, out, errOut := ygg(t, "run", "--disposable-clone", "--graph", toy); code != ExitRefused || !strings.Contains(errOut, why) || !strings.Contains(errOut, refusal) {
			t.Errorf("in %s: exit %d, want %d, %q and --config:\n%s%s", at, code, ExitRefused, why, out, errOut)
		}
	}
	// own makes at a project and a repository of its own, with the config committed.
	own := func(t *testing.T, at, good string) {
		t.Helper()
		umbrella, err := os.ReadFile(filepath.Join(treetest.Project(t), "umbrella.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(at, 0o750); err != nil {
			t.Fatal(err)
		}
		put(t, filepath.Join(at, "umbrella.yaml"), string(umbrella))
		put(t, filepath.Join(at, "factory.yaml"), good)
		gitIn(t, at, "init", "-q")
		gitIn(t, at, "add", "umbrella.yaml")
		commit(t, at)
	}
	t.Run("a project in a run's scratch folder", func(t *testing.T) {
		dir, good := setup(t, false)
		at := filepath.Join(dir, ".factory", "runs", "x", "scratch", "p")
		own(t, at, good)
		refused(t, at, ".factory/")
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(at, link); err != nil {
			t.Fatal(err)
		}
		refused(t, link, ".factory/")
		if err := os.RemoveAll(filepath.Join(at, ".git")); err != nil { // no git is asked: the reason is the same
			t.Fatal(err)
		}
		refused(t, at, ".factory/")
	})
	t.Run("a worktree of the operator's in the project", func(t *testing.T) {
		dir, good := setup(t, false)
		put(t, filepath.Join(dir, "factory.yaml"), good)
		commit(t, dir)
		at := filepath.Join(dir, ".worktrees", "x")
		gitIn(t, dir, "worktree", "add", "-q", "-b", "mine", at)
		t.Chdir(at)
		if code, out, errOut := ygg(t, "run", "--disposable-clone", "--graph", toy); code != ExitStopped {
			t.Fatalf("exit %d, want %d:\n%s%s", code, ExitStopped, out, errOut)
		}
		put(t, filepath.Join(at, "factory.yaml"), good+"# changed\n")
		refused(t, at, "differs")
	})
	t.Run("an outer project", func(t *testing.T) {
		const list = "owner: acme\nvisibility: private\nchildren:\n  in/p: { kind: leaf, owner: acme, visibility: private, realm: toy }\n"
		for _, c := range []struct{ name, root, umbrella, why string }{
			{"in no repository", "root: true\n", "owner: acme\nvisibility: private\nchildren: {}\n", ""},
			{"with no root", "", "owner: acme\nvisibility: private\nchildren: {}\n", ""},
			{"that lists the folder as a leaf", "", list, "cannot be found"},
			{"that cannot be read", "", "owner: [\n", "umbrella.yaml"},
		} {
			t.Run(c.name, func(t *testing.T) {
				_, good := setup(t, false)
				outer := t.TempDir()
				at := filepath.Join(outer, "in", "p")
				own(t, at, good)
				put(t, filepath.Join(outer, "umbrella.yaml"), c.root+c.umbrella)
				if c.why != "" {
					refused(t, at, c.why)
					return
				}
				t.Chdir(at)
				if code, out, errOut := ygg(t, "run", "--disposable-clone", "--graph", toy); code != ExitStopped {
					t.Errorf("exit %d, want %d:\n%s%s", code, ExitStopped, out, errOut)
				}
			})
		}
	})
	t.Run("a leaf that is not checked out", func(t *testing.T) {
		dir, good := setup(t, false)
		leaf := filepath.Join(dir, "repos", "app")
		put(t, filepath.Join(leaf, "factory.yaml"), good)
		refused(t, leaf, "not committed")
		if _, err := os.Stat(filepath.Join(dir, ".git", "modules")); err == nil {
			t.Error("the check checked the leaf out")
		}
	})
	// The clone's config names the program that a fetch would start.
	t.Run("a partial clone without the file's blob", func(t *testing.T) {
		dir, good := setup(t, false)
		put(t, filepath.Join(dir, "factory.yaml"), good)
		commit(t, dir)
		blob := gitIn(t, dir, "rev-parse", "HEAD:factory.yaml")
		if err := os.Remove(filepath.Join(dir, ".git", "objects", blob[:2], blob[2:])); err != nil {
			t.Fatal(err)
		}
		marker, tool := filepath.Join(t.TempDir(), "started"), filepath.Join(t.TempDir(), "ssh.sh")
		put(t, tool, "touch '"+marker+"'\nexit 1\n")
		for _, kv := range [][2]string{{"core.repositoryFormatVersion", "1"}, {"extensions.partialClone", "origin"}, {"remote.origin.promisor", "true"},
			{"remote.origin.url", "ssh://git.example/x.git"}, {"core.sshCommand", "sh " + tool}} {
			gitIn(t, dir, "config", kv[0], kv[1])
		}
		refused(t, dir, "not committed")
		if _, err := os.Stat(marker); err == nil {
			t.Error("the check started the program that a fetch uses")
		}
	})
	t.Run("the work folder is the current one", func(t *testing.T) {
		dir, config := project(t, "script.yaml", "")
		good, _ := os.ReadFile(config) //nolint:gosec // the test's own file
		put(t, filepath.Join(work, "factory.yaml"), string(good))
		t.Chdir(work)
		if code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--graph", toy); code != ExitStopped {
			t.Errorf("exit %d, want %d:\n%s%s", code, ExitStopped, out, errOut)
		}
	})
	// The real shape: a session adds the file, and the run stops with the leaf on its branch, where the file is committed.
	t.Run("a stopped run left the leaf on its branch", func(t *testing.T) {
		dir, config := project(t, "script.yaml", "")
		good, _ := os.ReadFile(config) //nolint:gosec // the test's own file
		script, err := os.ReadFile(filepath.Join(toy, "script.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		const built = `{ write: { path: build.txt, content: "done\n" } }`
		if !strings.Contains(string(script), built) {
			t.Fatal("the toy script writes no build.txt")
		}
		mine := filepath.Join(t.TempDir(), "script.yaml")
		put(t, mine, strings.Replace(string(script), built, built+fmt.Sprintf(", { write: { path: factory.yaml, content: %q } }", good), 1))
		put(t, config, strings.ReplaceAll(string(good), filepath.Join(toy, "script.yaml"), mine))
		code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toy, "--mode", "unattended")
		s, err := run.LoadState(run.Dir(dir, runID(t, dir)))
		for i := 0; i < 5 && err == nil && code == ExitStopped && s.PendingGate != gungnir.GateGuardrailChange; i++ { // design, spec, plan
			code, out, errOut = ygg(t, "run", "approve", s.ID, s.Pending, "--project", dir, "--note", "go on")
			s, err = run.LoadState(run.Dir(dir, s.ID))
		}
		if err != nil || code != ExitStopped || s.PendingGate != gungnir.GateGuardrailChange {
			t.Fatalf("exit %d, %v, waiting at %v; want the run stopped at guardrail-change:\n%s%s", code, err, s.PendingGate, out, errOut)
		}
		leaf := filepath.Join(dir, "repos", "app")
		t.Chdir(leaf)
		code, out, errOut = ygg(t, "run", "--disposable-clone", "--graph", toy)
		if code != ExitRefused || out != "" {
			t.Errorf("exit %d, want %d:\n%s%s", code, ExitRefused, out, errOut)
		}
		for _, want := range []string{filepath.Join(leaf, "factory.yaml"), run.Branch(s.ID), "switch back", refusal} {
			if !strings.Contains(errOut, want) {
				t.Errorf("the refusal does not hold %q: %s", want, errOut)
			}
		}
		runID(t, dir) // no second run
	})
}
