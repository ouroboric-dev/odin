package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/run"
)

// A run of a newer ygg: its run.json has a field this build does not know. The commands that only read the run read
// it; the commands that would save it refuse it and say why, and leave run.json as it was (change run-state-readers).
func TestANewerYggsRunIsReadButNotWritten(t *testing.T) {
	t.Parallel()
	dir, config := project(t, "script.yaml", "")
	if code, out, _ := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t)); code != ExitStopped {
		t.Fatalf("run: exit %d, %q; want a stop at design-gate", code, out)
	}
	id := runID(t, dir)
	name := filepath.Join(run.Dir(dir, id), "run.json")
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	newer := strings.Replace(string(b), "{", `{"newer_note": "x",`, 1)
	if err := os.WriteFile(name, []byte(newer), 0o644); err != nil {
		t.Fatal(err)
	}
	const why = "was written by a newer ygg (it has fields this ygg does not know: newer_note); update ygg to go on with this run"

	t.Run("readers", func(t *testing.T) {
		if code, out, errOut := ygg(t, "view", "status", id, "--project", dir); code != ExitDone || !strings.Contains(out, "waiting:  design-gate") {
			t.Errorf("status: exit %d, %q, %q", code, out, errOut)
		}
		if code, out, errOut := ygg(t, "run", "report", id, "--project", dir); code != ExitDone {
			t.Errorf("report: exit %d, %q, %q", code, out, errOut)
		}
		code, out, errOut := ygg(t, "doctor", "--project", dir)
		if !strings.Contains(out, "WARN") || !strings.Contains(out, "run "+id) || !strings.Contains(out, why) {
			t.Errorf("doctor: exit %d, %q, %q; want a warning that names the field", code, out, errOut)
		}
	})
	t.Run("writers", func(t *testing.T) {
		for verb, args := range map[string][]string{
			"approve": {"run", "approve", id, "design-gate", "--project", dir},
			"reject":  {"run", "reject", id, "design-gate", "--reason", "again", "--project", dir},
			"resume":  {"run", "resume", id, "--project", dir},
			"retry":   {"run", "retry", id, "T001", "--reason", "again", "--project", dir},
		} {
			code, _, errOut := ygg(t, args...)
			if code != ExitRefused || !strings.Contains(errOut, why) {
				t.Errorf("%s: exit %d, %q; want a refusal that says why", verb, code, errOut)
			}
		}
		if after, _ := os.ReadFile(name); string(after) != newer {
			t.Error("a refused command changed run.json")
		}
	})
}

// The bridge reads the spend of the newest run, and whether it waits at a gate, as a reader.
func TestTheBridgeReadsARunOfANewerYgg(t *testing.T) {
	t.Parallel()
	project := t.TempDir()
	dir := run.Dir(project, "20261210-010203-a1b2c3")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	s := &run.State{ID: "20261210-010203-a1b2c3", Status: run.StatusStopped, Pending: "design-gate"}
	s.Usage.BilledUSD = 1.5
	if err := s.Save(dir); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir, "run.json")
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(strings.Replace(string(b), "{", `{"newer_note": "x",`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := lastState(project); got == nil || got.Pending != "design-gate" || spentUSD(got) != 1.5 {
		t.Errorf("lastState() = %+v; want the run", got)
	}
}
