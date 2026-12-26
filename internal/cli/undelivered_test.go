package cli

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestStatusShowsAnUndeliveredRun(t *testing.T) {
	work := workFolder(t)
	dir, copied, id := doneToy(t, work)
	records := run.Dir(copied, id)
	t.Chdir(t.TempDir())
	resume := "ygg run resume " + id

	status := func() string {
		t.Helper()
		code, out, errOut := ygg(t, "view", "status", id)
		if code != ExitDone {
			t.Errorf("view status: exit %d:\n%s%s", code, out, errOut)
		}
		return out
	}
	doctor := func() string {
		t.Helper()
		_, out, _ := ygg(t, "doctor", "--project", dir)
		return out
	}
	list := func() schema.RunListEntry {
		t.Helper()
		var e schema.RunListEntry
		for _, at := range [][2]string{{"dashboard", "unassigned/runs/api/runs"}, {"graph", "api/runs"}} {
			args := []string{at[0], "--project", dir, "--config", graphConfig(t, false), "--port", "0"}
			if at[0] == "dashboard" {
				args = []string{at[0], "serve", "--port", "0"}
			}
			address, stop := graphServing(t, args...)
			res, err := http.Get(address + at[1])
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(res.Body)
			res.Body.Close()
			stop()
			if err != nil {
				t.Fatal(err)
			}
			l, err := schema.Decode[schema.RunList](schema.ContractRunList, body)
			if err != nil || len(l.Runs) != 1 || l.Runs[0].ID != id || l.Runs[0].State == nil {
				t.Fatalf("%s: %v:\n%s", at[0], err, body)
			}
			if at[0] == "graph" && (e.Undelivered == nil) != (l.Runs[0].Undelivered == nil) {
				t.Errorf("ygg graph and the dashboard differ: %s", body)
			}
			e = l.Runs[0]
		}
		return e
	}
	delivered := func(what string) {
		t.Helper()
		if out := status(); !strings.Contains(out, "\nstatus:   done\n") || strings.Contains(out, "delivery:") {
			t.Errorf("%s: view status:\n%s", what, out)
		}
		if out := doctor(); !strings.Contains(out, "OK    run "+id+": done\n") {
			t.Errorf("%s: doctor:\n%s", what, out)
		}
		if e := list(); *e.State != "done" || e.Undelivered != nil {
			t.Errorf("%s: the list's entry is %+v", what, e)
		}
	}
	owed := func(what, why string) {
		t.Helper()
		if out := status(); !strings.Contains(out, "\nstatus:   done, not delivered ("+resume+")\n") || !strings.Contains(out, "\ndelivery: "+why) {
			t.Errorf("%s: view status, want the reason %q:\n%s", what, why, out)
		}
		if out := doctor(); !strings.Contains(out, "WARN  run "+id+": done, not delivered ("+resume+"): "+why) {
			t.Errorf("%s: doctor, want the reason %q:\n%s", what, why, out)
		}
		if e := list(); *e.State != "done" || e.Undelivered == nil || *e.Undelivered != resume {
			t.Errorf("%s: the list's entry is %+v", what, e)
		}
	}

	owed("nothing delivered", "nothing was delivered yet")
	unlock, err := run.Lock(records) // a ygg delivers it now
	if err != nil {
		t.Fatal(err)
	}
	delivered("while a ygg works on it")
	unlock()

	gitIn(t, dir, "branch", "ygg/"+id)
	if code, out, errOut := ygg(t, "run", "resume", id); code != ExitFailed {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	owed("a branch of a person", "the project: the branch ygg/"+id+" in "+dir)

	// What a person pastes into an issue names no folder.
	code, out, errOut := ygg(t, "run", "report", id, "--redact")
	if code != ExitDone || !strings.Contains(out, "done, not delivered") || strings.Contains(out, dir) || strings.Contains(out, copied) {
		t.Errorf("the evidence of the run: exit %d:\n%s%s", code, out, errOut)
	}

	gitIn(t, dir, "branch", "-D", "ygg/"+id)
	if code, out, errOut := ygg(t, "run", "resume", id); code != ExitDone {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	delivered("delivered")
}

// serial: sets HOME and YGG_HOME.
func TestADoneRunInPlaceIsNotUndelivered(t *testing.T) {
	workFolder(t)
	dir, config := project(t, "script.yaml", "mode: unattended\ngates:\n  design: auto\n")
	if code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t), "--mode", "unattended"); code != ExitDone {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	id := runID(t, dir)
	if _, out, _ := ygg(t, "view", "status", id, "--project", dir); !strings.Contains(out, "\nstatus:   done\n") || strings.Contains(out, "delivery:") {
		t.Errorf("view status:\n%s", out)
	}
	if _, out, _ := ygg(t, "doctor", "--project", dir); !strings.Contains(out, "OK    run "+id+": done\n") {
		t.Errorf("doctor:\n%s", out)
	}
	if _, err := os.Lstat(filepath.Join(run.Dir(dir, id), schema.DeliveryFile)); err == nil {
		t.Error("a run in place has a delivery.json")
	}
}
