package cli

import (
	"crypto/sha256"
	"fmt"
	"io"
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
	if code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", file, "--graph", toyRealm(t), "--mode", "step-by-step"); code != ExitStopped {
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

// heldItem is a run of an item with a kept update, whose config lies in another project and has changed; back puts it back.
func heldItem(t *testing.T) (dir, adir, id, file string, back func()) {
	t.Helper()
	dir, config := itemProject(t, map[string]string{"describe": describeWith(canAll), "get": getAns(), "update": updateDown})
	adir = adirOf(t, config)
	good := read(t, config)
	file = inTheProject(treetest.Project(t)) // no config with a tracker may lie in the run's own project
	put(t, file, good)
	if code, out, errOut := runItem(t, "start", "--disposable-clone", "--project", dir, "--config", file, "--graph", toyRealm(t), "--mode", "step-by-step", "--item", "B-7"); code != ExitStopped {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	id = runID(t, dir)
	if _, _, ok := readPendingFile(t, dir, id); !ok {
		t.Fatal("the run keeps no update")
	}
	setUpdate(t, adir, updateAns)
	put(t, file, good+"# changed\n")
	return dir, adir, id, file, func() { put(t, file, good) }
}

// The tracker's adapter is a program that the config names, and it runs on the host.
func TestAChangedConfigOfAProjectStartsNoAdapter(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"review", "score", "record", "report"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir, adir, id, _, back := heldItem(t)
			args := append([]string{name, id, "--project", dir}, map[string][]string{
				"score": {"--score", "5", "--well", "a", "--wrong", "b"},
			}[name]...)
			if name == "review" {
				args = []string{name, id, pendingGate(t, dir, id), "--project", dir, "--export", filepath.Join(t.TempDir(), "page.html")}
			}
			before := len(requests(t, adir))
			_, _, errOut := runItem(t, args...)
			if n := len(requests(t, adir)); n != before {
				t.Errorf("the adapter of a changed config was started %d times", n-before)
			}
			if _, _, ok := readPendingFile(t, dir, id); !ok || !strings.Contains(errOut, "kept in "+filepath.Join(run.Dir(dir, id), pendingFile)) {
				t.Errorf("the update is not kept (%v), or nothing says so:\n%s", ok, errOut)
			}
			back()
			runItem(t, args...)
			if _, _, ok := readPendingFile(t, dir, id); ok || len(requests(t, adir)) == before {
				t.Error("the kept update is not sent once the config is back")
			}
		})
	}
	t.Run("rm", func(t *testing.T) {
		t.Parallel()
		dir, adir, id, file, _ := heldItem(t)
		put(t, file, "roles: [\n") // it does not even load
		before := len(requests(t, adir))
		code, out, errOut := runItem(t, "rm", id, "--project", dir, "--no-containers", "--apply")
		if _, err := os.Stat(run.Dir(dir, id)); code != ExitDone || err == nil {
			t.Fatalf("exit %d, want %d and the run gone:\n%s%s", code, ExitDone, out, errOut)
		}
		if n := len(requests(t, adir)); n != before {
			t.Errorf("the adapter of a changed config was started %d times", n-before)
		}
		if strings.Count(errOut, "ygg: ") != 1 || strings.Contains(errOut, "kept in") || !strings.Contains(errOut, "ygg backlog update B-7 --stage ready") {
			t.Errorf("want one warning, with the command that moves the item:\n%s", errOut)
		}
	})
}

// A retry of a done run goes on when the lock cannot be told, and the config is still checked before anything is written.
func TestRetryWithAChangedConfigWhenTheLockCannotBeTold(t *testing.T) {
	t.Parallel()
	dir, adir, id, file, back := heldItem(t)
	runDir := run.Dir(dir, id)
	s, err := run.LoadState(runDir)
	if err != nil {
		t.Fatal(err)
	}
	s.Status = run.StatusDone
	if err := s.Save(runDir); err != nil {
		t.Fatal(err)
	}
	hideLock(t, filepath.Join(runDir, "lock"))
	files, sent := stateAndLedger(t, runDir), len(requests(t, adir))
	_, kept, _ := readPendingFile(t, dir, id)
	retry := func(says string) {
		t.Helper()
		code, out, errOut := runItem(t, "retry", id, "gallery-T001", "--project", dir)
		if code != ExitRefused || !strings.Contains(errOut, says) {
			t.Errorf("exit %d, want %d and %q:\n%s%s", code, ExitRefused, says, out, errOut)
		}
		if _, now, _ := readPendingFile(t, dir, id); now != kept || stateAndLedger(t, runDir) != files {
			t.Error("run.json, the ledger or the kept update changed")
		}
		if n := len(requests(t, adir)); n != sent {
			t.Errorf("the tracker was asked %d time(s)", n-sent)
		}
	}
	retry(file + " changed since the run")
	back()
	retry("gallery-T001") // the config is taken, and the run has no such task
}

// A run folder that rm removes takes a kept update with it, and nothing says that it is kept.
func TestRmSaysOnceWhatBecomesOfAKeptUpdate(t *testing.T) {
	t.Parallel()
	dir, _, _, st := startItem(t, map[string]string{"describe": describeWith(canAll), "get": getAns(), "update": updateDown}, "tracker:\n", "tracker:\n  moves: true\n")
	id := st["id"].(string)
	code, out, errOut := runItem(t, "rm", id, "--project", dir, "--no-containers", "--apply")
	if code != ExitDone || strings.Count(errOut, "ygg: ") != 1 || strings.Contains(errOut, "kept in") || !strings.Contains(errOut, "ygg backlog update B-7 --stage ready") {
		t.Errorf("exit %d, want %d and one warning, with the command that moves the item:\n%s%s", code, ExitDone, out, errOut)
	}
}

// The tracker takes the move and refuses only the kept update: the one line says that the update is lost.
func TestRmSaysThatAKeptUpdateIsLost(t *testing.T) {
	t.Parallel()
	dir, adir, _, st := startItem(t, map[string]string{"describe": describeWith(canAll), "get": getAns(), "update": updateDown}, "tracker:\n", "tracker:\n  moves: true\n")
	id := st["id"].(string)
	setUpdate(t, adir, updateAns)
	put(t, filepath.Join(run.Dir(dir, id), pendingFile), "{")
	code, out, errOut := runItem(t, "rm", id, "--project", dir, "--no-containers", "--apply")
	if code != ExitDone || strings.Count(errOut, "ygg: ") != 1 || strings.Contains(errOut, "kept in") || !strings.Contains(errOut, "was not sent, and is gone") {
		t.Errorf("exit %d, want %d and one warning that the update is gone:\n%s%s", code, ExitDone, out, errOut)
	}
}

// What a changed config hid is unknown, and the changed file is a session's to have written.
func TestAReportOfAChangedConfigOfAProjectIsNotWritten(t *testing.T) {
	t.Parallel()
	dir, file, id, raised := waiting(t, inTheProject)
	good := read(t, file)
	copied := filepath.Join(t.TempDir(), "mine.yaml")
	report := func(more ...string) (int, string, string) {
		return redactedReport(t, append([]string{id, "--project", dir}, more...)...)
	}
	put(t, file, raised)
	put(t, copied, raised)
	for _, more := range [][]string{nil, {"--config", file}, {"--config", copied}} {
		if code, out, errOut := report(more...); code != ExitRefused || out != "" || !strings.Contains(errOut, file) || !strings.Contains(errOut, "changed since the run") {
			t.Errorf("%v: exit %d, want %d and no report:\n%s%s", more, code, ExitRefused, out, errOut)
		}
	}
	put(t, copied, good)
	if code, out, errOut := report("--config", copied); code != ExitDone {
		t.Errorf("a copy of what the run recorded: exit %d, want %d:\n%s%s", code, ExitDone, out, errOut)
	}
	put(t, file, good)
	if code, out, errOut := report(); code != ExitDone {
		t.Errorf("put back: exit %d, want %d:\n%s%s", code, ExitDone, out, errOut)
	}
}

// usesConfigs is a run that went on with a second config; each holds a credential of its own, and the first lies at first.
func usesConfigs(t *testing.T, first func(dir string) string) (dir, id, one, two, output string) {
	t.Helper()
	dir, config := project(t, "script.yaml", "")
	good := read(t, config)
	one, two = first(dir), filepath.Join(t.TempDir(), "two.yaml")
	early, _ := printer(t, fromTracker, "")
	late, _ := printer(t, fromClaude, "")
	put(t, one, "endpoints:\n  claude:\n    credential:\n      command: "+early+"\n"+good)
	put(t, two, "endpoints:\n  claude:\n    credential:\n      command: "+late+"\n"+good)
	if code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", one, "--graph", toyRealm(t), "--mode", "step-by-step"); code != ExitStopped {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	id = runID(t, dir)
	if code, out, errOut := ygg(t, "run", "approve", id, pendingGate(t, dir, id), "--project", dir, "--config", two); code != ExitStopped {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	return dir, id, one, two, plant(t, dir, id, fromTracker+" "+fromClaude)
}

// A report hides what each config of the run names, also one that the run used before --config named another.
func TestAReportHidesTheValuesOfAnEarlierConfig(t *testing.T) {
	t.Parallel()
	outside := func(string) string { return filepath.Join(t.TempDir(), "one.yaml") }
	// No repository: a config that names a credential's command is not taken from one.
	inPlain := func(string) string {
		dir := t.TempDir()
		put(t, filepath.Join(dir, "umbrella.yaml"), "root: true\nowner: acme\nvisibility: private\nchildren: {}\n")
		return inTheProject(dir)
	}
	const warning, earlier = "values of a config that run ", "its earlier config "
	report := func(t *testing.T, dir, id, output string, more ...string) (int, string, string) {
		t.Helper()
		return redactedReport(t, append([]string{id, "--project", dir, "--output", output}, more...)...)
	}
	for name, at := range map[string]func(string) string{"in a project": inPlain, "outside every project": outside} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir, id, one, _, output := usesConfigs(t, at)
			code, out, errOut := report(t, dir, id, output)
			wantHidden(t, code, out, errOut, fromTracker, fromClaude)
			if errOut != "" {
				t.Errorf("a warning with every config there: %s", errOut)
			}
			was := read(t, one)
			copied := filepath.Join(t.TempDir(), "copy.yaml")
			put(t, copied, was)
			for what, do := range map[string]func() error{
				"changed": func() error { return os.WriteFile(one, []byte(was+"# changed\n"), 0o600) },
				"gone":    func() error { return os.Remove(one) },
			} {
				if err := do(); err != nil {
					t.Fatal(err)
				}
				code, out, errOut = report(t, dir, id, output)
				if code != ExitDone || strings.Contains(out, fromClaude) || strings.Count(errOut, "ygg: ") != 1 || !strings.Contains(errOut, warning) ||
					!strings.Contains(errOut, earlier+one) || !strings.Contains(errOut, "--config <copy>") {
					t.Errorf("%s: exit %d, want %d, one warning that names the file and a copy, and the later value hidden:\n%s%s", what, code, ExitDone, out, errOut)
				}
				code, out, errOut = report(t, dir, id, output, "--config", copied)
				wantHidden(t, code, out, errOut, fromTracker, fromClaude)
				if strings.Contains(errOut, warning) {
					t.Errorf("%s: a warning although a copy is named: %s", what, errOut)
				}
			}
		})
	}
	t.Run("the command of an earlier config fails, then the current one's", func(t *testing.T) {
		t.Parallel()
		dir, id, one, two, output := usesConfigs(t, outside)
		tool := func(file string) string {
			t.Helper()
			_, tail, _ := strings.Cut(read(t, file), "[sh, ")
			path, _, _ := strings.Cut(tail, "]")
			return path
		}
		put(t, tool(one), "exit 1\n")
		code, out, errOut := report(t, dir, id, output)
		if code != ExitDone || strings.Contains(out, fromClaude) || strings.Count(errOut, "ygg: ") != 1 || !strings.Contains(errOut, warning) ||
			!strings.Contains(errOut, earlier+one) || !strings.Contains(errOut, "endpoints.claude.credential: the command sh failed") {
			t.Errorf("exit %d, want %d and one warning that names the earlier config:\n%s%s", code, ExitDone, out, errOut)
		}
		put(t, tool(two), "exit 1\n")
		if code, out, errOut := report(t, dir, id, output); code != ExitRefused || out != "" || !strings.Contains(errOut, "the command sh failed") {
			t.Errorf("the current one's: exit %d, want %d:\n%s%s", code, ExitRefused, out, errOut)
		}
	})
	t.Run("the current config is gone and another is named", func(t *testing.T) {
		t.Parallel()
		dir, id, one, two, output := usesConfigs(t, outside)
		if err := os.Remove(two); err != nil {
			t.Fatal(err)
		}
		code, out, errOut := report(t, dir, id, output, "--config", one)
		if code != ExitDone || strings.Count(errOut, "ygg: ") != 1 || !strings.Contains(errOut, "its current config "+two+" is gone") || strings.Contains(errOut, "earlier") {
			t.Errorf("exit %d, want %d and one warning that calls the config the current one:\n%s%s", code, ExitDone, out, errOut)
		}
	})
	t.Run("a cap raised twice in the project's file", func(t *testing.T) {
		t.Parallel()
		dir, file, id, raised := waiting(t, inTheProject)
		for _, text := range []string{raised, strings.Replace(raised, "tokens: 199999", "tokens: 199998", 1)} {
			put(t, file, text)
			if code, out, errOut := ygg(t, "run", "approve", id, pendingGate(t, dir, id), "--project", dir, "--config", file); code != ExitStopped {
				t.Fatalf("exit %d:\n%s%s", code, out, errOut)
			}
		}
		if s, err := run.LoadState(run.Dir(dir, id)); err != nil || len(s.EarlierConfigs) != 2 {
			t.Fatalf("the run keeps %d earlier configs (%v), want 2", len(s.EarlierConfigs), err)
		}
		output := plant(t, dir, id, "a note")
		code, out, errOut := report(t, dir, id, output)
		if code != ExitDone || !strings.Contains(out, "## ledger") || strings.Count(errOut, "ygg: ") != 1 || !strings.Contains(errOut, warning) || !strings.Contains(errOut, earlier+file) {
			t.Errorf("exit %d, want %d and one warning that names the file:\n%s%s", code, ExitDone, out, errOut)
		}
		put(t, file, raised) // the bytes of an earlier one are not those of the current one
		if code, out, errOut := report(t, dir, id, output); code != ExitRefused || out != "" || !strings.Contains(errOut, "changed since the run") {
			t.Errorf("the current config changed: exit %d, want %d:\n%s%s", code, ExitRefused, out, errOut)
		}
	})
	t.Run("a run with no recorded config", func(t *testing.T) {
		t.Parallel()
		dir, id, _, _, output := usesConfigs(t, outside)
		file := filepath.Join(run.Dir(dir, id), "run.json")
		s, err := run.LoadState(run.Dir(dir, id))
		if err != nil {
			t.Fatal(err)
		}
		s.ConfigPath, s.ConfigSHA256, s.EarlierConfigs = "", "", nil
		if err := s.Save(run.Dir(dir, id)); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(read(t, file), "earlier_configs") {
			t.Error("run.json holds an empty list")
		}
		if code, out, errOut := report(t, dir, id, output); code != ExitDone || strings.Count(errOut, "ygg: ") != 1 || !strings.Contains(errOut, "may show") {
			t.Errorf("exit %d, want %d and one warning:\n%s%s", code, ExitDone, out, errOut)
		}
	})
}

func TestTheBridgeExportsNothingWithAChangedConfigOfAProject(t *testing.T) {
	t.Parallel()
	dir, file, _, raised := waiting(t, inTheProject)
	good := read(t, file)
	export := func() (string, error) {
		dst := t.TempDir()
		c := &command{ctx: t.Context(), in: strings.NewReader(""), out: io.Discard, err: io.Discard}
		return dst, c.exportProduct(dir, dst)
	}
	put(t, file, raised)
	dst, err := export()
	if files, _ := os.ReadDir(dst); err == nil || !strings.Contains(err.Error(), "changed since the run") || len(files) != 0 {
		t.Errorf("exportProduct() = %v with %d files; want a refusal and none", err, len(files))
	}
	put(t, file, good)
	if _, err := export(); err != nil && strings.Contains(err.Error(), "changed since the run") {
		t.Errorf("a config that is back is refused: %v", err)
	}
}

// serial: sets YGG_HOME and PATH. The socket of a changed config is not asked.
func TestAChangedConfigOfAProjectNamesNoEngine(t *testing.T) {
	log := stubEngine(t)
	w := newRmWorld(t)
	inside := inTheProject(treetest.Project(t))
	put(t, inside, read(t, sandboxConfig(t, cleanEngine)))
	dir := rmProject(t, "slotbook")
	w.add(t, dir, rmRun{id: rmA, ws: "es", config: inside}) // its run.json holds no hash, as after a change
	stubSays(t, log, "left", leftoverJSON(rmA, "repos/app", "ygg-p1"))
	code, out, errOut := ygg(t, "run", "clean", "--workspace", "es", "--apply")
	if !strings.Contains(out, "skipped: "+dir+": ") || !strings.Contains(out, "changed since the run") || !strings.Contains(out, "ygg run clean --project "+dir+" --config "+inside) {
		t.Errorf("clean: exit %d, want the project skipped:\n%s%s", code, out, errOut)
	}
	code, out, errOut = ygg(t, "run", "rm", rmA, "--dry-run", "--config", inside)
	if code != ExitRefused || !strings.Contains(out, "changed since the run") {
		t.Errorf("rm: exit %d, want %d:\n%s%s", code, ExitRefused, out, errOut)
	}
	if code, out, errOut = ygg(t, "view", "status", rmA, "--project", dir); code != ExitDone {
		t.Errorf("status: exit %d, want %d:\n%s%s", code, ExitDone, out, errOut)
	}
	if b, _ := os.ReadFile(log); len(b) != 0 {
		t.Errorf("the engine was asked:\n%s", b)
	}
}

// serial: sets YGG_HOME and PATH. What asks the engine takes the bytes the run recorded, or those a person committed
// since; each way out that a refusal names works.
func TestTheEngineOfARunWhoseConfigAPersonEdited(t *testing.T) {
	log := stubEngine(t)
	w := newRmWorld(t)
	home := treetest.Project(t)
	file := inTheProject(home)
	good := read(t, sandboxConfig(t, cleanEngine))
	raised := good + "# raised\n"
	commit := func() {
		t.Helper()
		gitIn(t, home, "add", "factory.yaml")
		gitIn(t, home, "commit", "-q", "-m", "a config")
	}
	dir := rmProject(t, "slotbook")
	runJSON := filepath.Join(w.add(t, dir, rmRun{id: rmA, ws: "es", config: file}), "run.json")
	put(t, runJSON, strings.Replace(read(t, runJSON), `"config_path"`, fmt.Sprintf(`"config_sha256":"%x","config_path"`, sha256.Sum256([]byte(good))), 1))
	copied := filepath.Join(t.TempDir(), "the run's.yaml")
	put(t, copied, good)
	stubSays(t, log, "left", leftoverJSON(rmA, "repos/app", "ygg-p1"))
	rm := func(want int, config string) string {
		t.Helper()
		code, out, errOut := ygg(t, "run", "rm", rmA, "--dry-run", "--config", config)
		if code != want {
			t.Errorf("rm --config %s: exit %d, want %d:\n%s%s", config, code, want, out, errOut)
		}
		return out
	}
	const plan = "would stop the sandbox of repos/app of run " + rmA
	clean := func() string {
		t.Helper()
		_, out, _ := ygg(t, "run", "clean", "--workspace", "es")
		return out
	}

	put(t, file, raised)
	wants(t, "a changed file", rm(ExitRefused, file), "changed since the run", "not committed", "put it back", "commit it", "an unchanged copy", "--no-containers")
	wants(t, "a changed file", clean(), "skipped: ", "changed since the run")
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	gone := clean()
	wants(t, "a file that is gone", gone, "skipped: ", file+" is gone", "ygg run clean --project "+dir+" --config '<factory.yaml>'")
	lacks(t, "a file that is gone", gone, "--config "+file)
	if _, out, errOut := ygg(t, "run", "clean", "--project", dir, "--config", copied); !strings.Contains(out, plan) {
		t.Errorf("the way it names does not work:\n%s%s", out, errOut)
	}
	put(t, file, raised)
	rm(ExitDone, copied) // the copy
	commit()
	rm(ExitDone, file) // the commit
	wants(t, "a committed change", clean(), plan)
	put(t, file, raised+"# more\n")
	rm(ExitRefused, file)
	put(t, file, good) // back as the run recorded it, and not as committed
	rm(ExitDone, file)
	wants(t, "the recorded bytes", clean(), plan)
	put(t, copied, raised)
	put(t, file, raised+"# more\n")
	rm(ExitRefused, copied) // no copy of what the run recorded
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	put(t, copied, good)
	rm(ExitDone, copied)
	put(t, file, raised) // committed
}

// serial: sets YGG_HOME and PATH. With no config of its run to read, clean takes the project's own as ygg run does.
func TestCleanOfAWorkspaceTakesOnlyACommittedConfigOfTheProject(t *testing.T) {
	log := stubEngine(t)
	w := newRmWorld(t)
	dir := treetest.Project(t)
	file := inTheProject(dir)
	good := read(t, sandboxConfig(t, cleanEngine))
	put(t, file, good)
	w.add(t, dir, rmRun{id: rmA, ws: "es"})
	stubSays(t, log, "left", leftoverJSON(rmA, "repos/app", "ygg-p1"))
	clean := func(args ...string) string {
		t.Helper()
		code, out, errOut := ygg(t, append([]string{"run", "clean"}, args...)...)
		if errOut != "" {
			t.Errorf("clean: exit %d:\n%s%s", code, out, errOut)
		}
		return out
	}
	way := "ygg run clean --project " + dir + " --config " + file
	wants(t, "an untracked file", clean("--workspace", "es", "--apply"), "skipped: "+dir+": ", "not committed", way)
	if b, _ := os.ReadFile(log); len(b) != 0 {
		t.Errorf("the engine was asked:\n%s", b)
	}
	const plan = "would stop the sandbox of repos/app of run " + rmA
	wants(t, "the way it names", clean("--project", dir, "--config", file), plan)
	gitIn(t, dir, "add", "factory.yaml")
	gitIn(t, dir, "commit", "-q", "-m", "a config")
	wants(t, "a committed file", clean("--workspace", "es"), plan)
	put(t, file, good+"# changed\n")
	wants(t, "a changed file", clean("--workspace", "es"), "skipped: "+dir+": ", "differs", way)
}

// The bytes that were checked are the bytes that are parsed: a file that changes after the check is not taken.
func TestAConfigThatChangesAfterItsCheckIsNotTaken(t *testing.T) {
	t.Parallel()
	const late = "changed after ygg checked it"
	dir, config := project(t, "script.yaml", "")
	good := read(t, config)
	file := inTheProject(dir)
	put(t, file, good)
	gitIn(t, dir, "add", "factory.yaml")
	gitIn(t, dir, "commit", "-q", "-m", "a config")
	s := &run.State{ConfigPath: file, ConfigSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(good)))}
	for name, check := range map[string]func() (func(), error){
		"a new run":       func() (func(), error) { return run.CommittedConfig(t.Context(), file) },
		"a continued run": func() (func(), error) { return run.KeptConfig(s) },
	} {
		put(t, file, good)
		done, err := check()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		put(t, file, good+"# changed\n")
		if _, err := loadFactory(file); err == nil || !strings.Contains(err.Error(), late) {
			t.Errorf("%s: a config that changed after the check loads: %v", name, err)
		}
		done()
		if _, err := loadFactory(file); err != nil {
			t.Errorf("%s: after the command: %v", name, err)
		}
	}
}
