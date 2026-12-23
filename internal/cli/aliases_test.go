package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func notice(old, nw string) string {
	return `ygg: "ygg ` + old + `" is now "ygg ` + nw + `"; the old name goes in the next release` + "\n"
}

func TestOldNamesPrintTheNewName(t *testing.T) {
	t.Parallel()
	p := t.TempDir()
	cases := []struct {
		old, nw       string
		oldArgs, args []string
	}{
		{"starter", "project init", []string{"starter", "a", "b"}, []string{"project", "init", "a", "b"}},
		{"pin", "library pin", []string{"pin", "--project", p}, []string{"library", "pin", "--project", p}},
		{"deps bump", "project deps bump", []string{"deps", "bump"}, []string{"project", "deps", "bump"}},
		{"deps", "project deps", []string{"deps"}, []string{"project", "deps"}},
		{"status", "view status", []string{"status", "nosuch", "--project", p}, []string{"view", "status", "nosuch", "--project", p}},
		{"metrics", "view metrics", []string{"metrics", "nosuch", "--project", p}, []string{"view", "metrics", "nosuch", "--project", p}},
		{"board", "view board", []string{"board", "extra", "--project", p}, []string{"view", "board", "extra", "--project", p}},
		{"workspace", "dashboard workspace", []string{"workspace"}, []string{"dashboard", "workspace"}},
		{"workspace add", "dashboard workspace add", []string{"workspace", "add"}, []string{"dashboard", "workspace", "add"}},
	}
	for _, tc := range cases {
		t.Run(strings.Join(tc.oldArgs, " "), func(t *testing.T) {
			t.Parallel()
			code, out, errs := runYgg(tc.oldArgs...)
			ncode, nout, nerrs := runYgg(tc.args...)
			if code != ncode || out != nout {
				t.Errorf("old: exit %d out %q; new: exit %d out %q", code, out, ncode, nout)
			}
			if n := notice(tc.old, tc.nw); !strings.HasPrefix(errs, n) {
				t.Errorf("old stderr %q does not start with %q", errs, n)
			}
			if strings.Contains(nerrs, "the old name goes in the next release\n") && strings.Contains(nerrs, `" is now "`) {
				t.Errorf("the new name prints a notice: %q", nerrs)
			}
		})
	}
}

func TestNewNamesPrintNoNotice(t *testing.T) {
	t.Parallel()
	p := t.TempDir()
	for _, args := range [][]string{
		{"run", "--graph", "nosuch", "--project", p},
		{"run", "start", "--graph", "nosuch", "--project", p},
		{"bridge", "--bogus"},
		{"init", "--yes", "--bogus"},
		{"runs", "rename"},
		{"dashboard", "--help"},
		{"dashboard", "url", "--port", "99999"},
	} {
		_, _, errs := runYgg(args...)
		if strings.Contains(errs, `" is now "`) {
			t.Errorf("ygg %v: notice %q", args, errs)
		}
	}
}

// The nine old names of the run group are gone: each is an unknown command, and runs nothing.
func TestOldRunNamesAreUnknown(t *testing.T) {
	t.Parallel()
	dir, config := project(t, "script.yaml", "")
	code, out, _ := ygg(t, "run", "--project", dir, "--config", config, "--graph", toyRealm(t))
	if code != ExitStopped || !strings.Contains(out, "stopped at approval point design-gate") {
		t.Fatalf("run: exit %d, %q; want 3 at design-gate", code, out)
	}
	id := runID(t, dir)
	before, err := os.ReadFile(filepath.Join(dir, ".factory", "runs", id, "state.json"))
	if err != nil {
		t.Logf("no state.json to compare: %v", err)
	}
	for _, name := range []string{"resume", "approve", "reject", "retry", "review", "grade", "score", "record", "report"} {
		args := []string{name, id, "--project", dir}
		if name == "approve" || name == "reject" || name == "retry" || name == "review" {
			args = []string{name, id, "design-gate", "--project", dir}
		}
		code, out, errs := runYgg(args...)
		if code != ExitRefused {
			t.Errorf("ygg %s: exit %d, want %d", name, code, ExitRefused)
		}
		if want := "ygg: unknown command \"" + name + "\"\n"; !strings.HasPrefix(errs, want) || !strings.HasSuffix(errs, usage) {
			t.Errorf("ygg %s: stderr %q, want it to start with %q and end with the usage", name, errs, want)
		}
		if out != "" {
			t.Errorf("ygg %s: stdout %q, want none", name, out)
		}
	}
	if code, out, _ := ygg(t, "view", "status", id, "--project", dir); code != ExitDone || !strings.Contains(out, "waiting:  design-gate") {
		t.Errorf("the gate no longer waits: exit %d:\n%s", code, out)
	}
	if after, err := os.ReadFile(filepath.Join(dir, ".factory", "runs", id, "state.json")); err == nil && string(after) != string(before) {
		t.Error("an old name changed the state of the run")
	}
}

// serial: sets YGG_HOME.
func TestRunsRmYesAndBareDashboardAreRefused(t *testing.T) {
	w := newRmWorld(t)
	project := rmProject(t, "slotbook")
	dir := w.add(t, project, rmRun{id: rmA, ws: "es"})

	code, out, errOut := ygg(t, "runs", "rm", rmA, "--no-containers", "--project", project)
	if code != ExitRefused || out != "" {
		t.Fatalf("runs rm: exit %d, out %q, err %q; want 2 and no output", code, out, errOut)
	}
	wants(t, "the refusal", errOut, `ygg runs: unknown subcommand "rm"`, "rename <run-id> [<name>] [--project <dir>]")
	if strings.Contains(errOut, "--level") {
		t.Errorf("the runs usage still names rm: %q", errOut)
	}
	if gone(t, dir) || !w.held(t, dir) {
		t.Errorf("runs rm touched the run: folder gone %v, in the index %v", gone(t, dir), w.held(t, dir))
	}

	code, out, errOut = ygg(t, "run", "rm", rmA, "--yes", "--no-containers", "--project", project)
	if code != ExitRefused {
		t.Fatalf("run rm --yes: exit %d, out %q, err %q; want 2", code, out, errOut)
	}
	if gone(t, dir) || !w.held(t, dir) {
		t.Errorf("run rm --yes touched the run")
	}
	if strings.Contains(errOut, "goes in the next release") {
		t.Errorf("a notice about --yes: %q", errOut)
	}

	helpCode, helpOut, _ := ygg(t, "dashboard", "--help")
	if helpCode != ExitDone || helpOut == "" {
		t.Fatalf("dashboard --help: exit %d, out %q", helpCode, helpOut)
	}
	for _, args := range [][]string{{"dashboard"}, {"dashboard", "--port", "0"}} {
		code, out, errOut = ygg(t, args...)
		if code != ExitRefused || out != "" || errOut != helpOut {
			t.Errorf("%v: exit %d, out %q, err %q; want 2, no output and the help on stderr", args, code, out, errOut)
		}
	}
}
