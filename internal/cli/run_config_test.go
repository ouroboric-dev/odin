package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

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
			args := []string{"run", "--project", dir, "--graph", toy}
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
		code, _, errOut := ygg(t, "run", "--project", dir, "--graph", toy)
		if code != ExitRefused || strings.Count(errOut, inWork) != 1 {
			t.Errorf("exit %d, want %d naming %s once:\n%s", code, ExitRefused, inWork, errOut)
		}
	})
	t.Run("there is no config.yaml", func(t *testing.T) {
		dir := treetest.Project(t)
		here, home := t.TempDir(), filepath.Join(t.TempDir(), "ygg")
		t.Setenv("YGG_HOME", home)
		t.Chdir(here)
		code, _, errOut := ygg(t, "run", "--project", dir, "--graph", toy)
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
		code, out, errOut := ygg(t, "run", "--config", config, "--graph", toy)
		if code != ExitStopped || !strings.HasPrefix(out, "project: "+dir+"\n") {
			t.Fatalf("exit %d, want %d and first the line project: %s:\n%s%s", code, ExitStopped, dir, out, errOut)
		}
		runID(t, dir) // the one run is in the project
	})
	t.Run("a product of a company, not the company", func(t *testing.T) {
		_, config := project(t, "script.yaml", "")
		company, product := treetest.SubProject(t)
		t.Chdir(inside(t, product))
		code, out, errOut := ygg(t, "run", "--config", config, "--graph", toy)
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
		code, _, errOut := ygg(t, "run", "--project", named, "--config", config, "--graph", toy)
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
			code, out, errOut := ygg(t, "run", "--config", config, "--graph", toy)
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
		code, _, errOut := ygg(t, "run", "--config", config, "--graph", toy)
		if code != ExitRefused || !strings.Contains(errOut, here) || !strings.Contains(errOut, "umbrella.yaml") {
			t.Errorf("exit %d, want %d naming %s and umbrella.yaml:\n%s", code, ExitRefused, here, errOut)
		}
		noRun(t, here)
	})
}
