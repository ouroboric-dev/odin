package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// waiting starts a run with a config at file and returns the project, the run's id, and the config with a cap raised.
func waiting(t *testing.T, at func(dir string) string) (dir, file, id, raised string) {
	t.Helper()
	dir, config := project(t, "script.yaml", "")
	good, err := os.ReadFile(config) //nolint:gosec // the test's own file
	if err != nil {
		t.Fatal(err)
	}
	file = at(dir)
	put(t, file, string(good))
	if code, out, errOut := ygg(t, "run", "--project", dir, "--config", file, "--graph", toyRealm(t), "--mode", "step-by-step"); code != ExitStopped {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	raised = strings.Replace(string(good), "tokens: 100000", "tokens: 199999", 1)
	if raised == string(good) {
		t.Fatal("the config has no cap to raise")
	}
	return dir, file, runID(t, dir), raised
}

func inTheProject(dir string) string { return filepath.Join(dir, "factory.yaml") }

func configChanges(t *testing.T, dir, id string) int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(run.Dir(dir, id), "ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(b), "config_changed")
}

// A run's config inside a project is one a session can reach: a command that goes on with the run takes it as the run
// recorded it, or as a person names it.
func TestAContinuedRunKeepsTheConfigOfAProject(t *testing.T) {
	t.Parallel()
	commands := map[string][]string{
		"resume":  {"resume", "ID"},
		"approve": {"approve", "ID", "GATE", "--note", "go on"},
		"reject":  {"reject", "ID", "GATE", "--reason", "again"},
		"retry":   {"retry", "ID", "plan-T001"},
		"grade":   {"grade", "ID"},
	}
	line := func(t *testing.T, name, dir, id string, more ...string) []string {
		args := append([]string{"run"}, commands[name]...)
		args[2] = id
		if len(args) > 3 && args[3] == "GATE" {
			args[3] = pendingGate(t, dir, id)
		}
		return append(append(args, "--project", dir), more...)
	}
	const change = "changed since the run"
	for name := range commands {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir, file, id, raised := waiting(t, inTheProject)
			before := stateAndLedger(t, run.Dir(dir, id))
			for what, do := range map[string]func(){
				"changed": func() { put(t, file, raised) },
				"gone": func() {
					if err := os.Remove(file); err != nil {
						t.Fatal(err)
					}
				},
			} {
				do()
				code, out, errOut := ygg(t, line(t, name, dir, id)...)
				if code != ExitRefused || out != "" || !strings.Contains(errOut, file) || !strings.Contains(errOut, change) ||
					!strings.Contains(errOut, "put it back") || !strings.Contains(errOut, "--config") {
					t.Errorf("%s: exit %d, want %d and both ways on:\n%s%s", what, code, ExitRefused, out, errOut)
				}
				if after := stateAndLedger(t, run.Dir(dir, id)); after != before {
					t.Errorf("%s: the refused command changed the run's files", what)
				}
			}
			put(t, file, raised)
			if _, _, errOut := ygg(t, line(t, name, dir, id, "--config", file)...); strings.Contains(errOut, change) || strings.Contains(errOut, "flag provided but not defined") {
				t.Errorf("a config that is named is refused:\n%s", errOut)
			}
		})
	}
	t.Run("put back", func(t *testing.T) {
		t.Parallel()
		dir, file, id, raised := waiting(t, inTheProject)
		good, _ := os.ReadFile(file) //nolint:gosec // the test's own file
		put(t, file, raised)
		put(t, file, string(good))
		if code, out, errOut := ygg(t, line(t, "approve", dir, id)...); code != ExitStopped || configChanges(t, dir, id) != 0 {
			t.Errorf("exit %d, want %d and no change of config:\n%s%s", code, ExitStopped, out, errOut)
		}
	})
	t.Run("named", func(t *testing.T) {
		t.Parallel()
		dir, file, id, raised := waiting(t, inTheProject)
		named := filepath.Join(t.TempDir(), "mine.yaml")
		put(t, file, raised)
		put(t, named, raised)
		if code, out, errOut := ygg(t, line(t, "approve", dir, id, "--config", named)...); code != ExitStopped {
			t.Fatalf("exit %d, want %d:\n%s%s", code, ExitStopped, out, errOut)
		}
		s, err := run.LoadState(run.Dir(dir, id))
		if err != nil || s.ConfigPath != named || configChanges(t, dir, id) != 1 {
			t.Errorf("the run recorded %q (%v) with %d changes of config, want %s and one", s.ConfigPath, err, configChanges(t, dir, id), named)
		}
		if code, out, errOut := ygg(t, "run", "resume", id, "--project", dir); code != ExitStopped || configChanges(t, dir, id) != 1 {
			t.Errorf("the next command: exit %d, want %d:\n%s%s", code, ExitStopped, out, errOut)
		}
	})
	t.Run("the same file, named", func(t *testing.T) {
		t.Parallel()
		dir, file, id, raised := waiting(t, inTheProject)
		put(t, file, raised)
		if code, out, errOut := ygg(t, line(t, "approve", dir, id, "--config", file)...); code != ExitStopped || configChanges(t, dir, id) != 1 {
			t.Fatalf("exit %d, want %d and one change of config:\n%s%s", code, ExitStopped, out, errOut)
		}
		if code, out, errOut := ygg(t, "run", "resume", id, "--project", dir); code != ExitStopped {
			t.Errorf("the next command: exit %d, want %d:\n%s%s", code, ExitStopped, out, errOut)
		}
	})
	t.Run("in another project", func(t *testing.T) {
		t.Parallel()
		other := treetest.Project(t)
		dir, file, id, raised := waiting(t, func(string) string { return inTheProject(other) })
		put(t, file, raised)
		if code, out, errOut := ygg(t, line(t, "approve", dir, id)...); code != ExitRefused || !strings.Contains(errOut, change) {
			t.Errorf("exit %d, want %d:\n%s%s", code, ExitRefused, out, errOut)
		}
	})
	t.Run("outside every project", func(t *testing.T) {
		t.Parallel()
		dir, file, id, raised := waiting(t, func(string) string { return filepath.Join(t.TempDir(), "factory.yaml") })
		put(t, file, raised)
		if code, out, errOut := ygg(t, line(t, "approve", dir, id)...); code != ExitStopped || configChanges(t, dir, id) != 1 {
			t.Errorf("exit %d, want %d and one change of config:\n%s%s", code, ExitStopped, out, errOut)
		}
	})
}

// stateAndLedger is the text of a run's state and ledger.
func stateAndLedger(t *testing.T, dir string) string {
	t.Helper()
	var all string
	for _, f := range []string{"run.json", "ledger.jsonl"} {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			t.Fatal(err)
		}
		all += string(b)
	}
	return all
}

// The tracker's adapter is a program that the config names, and it runs on the host.
func TestAChangedConfigOfAProjectStartsNoAdapter(t *testing.T) {
	t.Parallel()
	dir, config := itemProject(t, map[string]string{"describe": describeWith(canAll), "get": getAns(), "update": updateDown})
	adir := adirOf(t, config)
	good, err := os.ReadFile(config) //nolint:gosec // the test's own file
	if err != nil {
		t.Fatal(err)
	}
	file := inTheProject(treetest.Project(t)) // no config with a tracker may lie in the run's own project
	put(t, file, string(good))
	if code, out, errOut := runItem(t, "start", "--project", dir, "--config", file, "--graph", toyRealm(t), "--mode", "step-by-step", "--item", "B-7"); code != ExitStopped {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	id := runID(t, dir)
	setUpdate(t, adir, updateAns)
	put(t, file, string(good)+"# changed\n")
	before := len(requests(t, adir))
	if _, _, errOut := runItem(t, "record", id, "--project", dir); len(requests(t, adir)) != before || !strings.Contains(errOut, "kept in") {
		t.Errorf("the adapter of a changed config was started, or nothing says so:\n%s", errOut)
	}
	put(t, file, string(good))
	if runItem(t, "record", id, "--project", dir); len(requests(t, adir)) == before {
		t.Error("the kept update is not sent once the config is back")
	}
}
