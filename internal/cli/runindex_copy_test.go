package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/runindex"
)

// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestTheIndexNamesTheOperatorsProject(t *testing.T) {
	work := workFolder(t)
	dir, id := runAtAGate(t)
	idx, err := index()
	if err != nil {
		t.Fatal(err)
	}
	if l, ok := idx.Last(run.Dir(dir, id)); !ok || l.Project != "" {
		t.Errorf("the start line of a run in place is %+v, %v; want no project in it", l, ok)
	}
	if err := idx.RemoveDirs([]string{run.Dir(dir, id)}); err != nil {
		t.Fatal(err)
	}
	copied := intoItsCopy(t, work, dir, id)
	records := run.Dir(copied, id)
	// The project gets another origin after the copy was made: what the lines say is read in the project.
	_ = exec.Command("git", "-C", dir, "remote", "remove", "origin").Run()
	if out, err := exec.Command("git", "-C", dir, "remote", "add", "origin", "https://example.com/example-org/example-studio.git").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	owner := func() string {
		u, err := schema.LoadUmbrella(dir)
		if err != nil {
			t.Fatal(err)
		}
		return u.Owner
	}()
	check := func(what, event string) {
		t.Helper()
		if l, ok := idx.Last(records); !ok || l.Event != event || l.Project != dir || l.Product != "example-studio" || l.Org != owner {
			t.Errorf("%s: the last line is %+v; want an %s line of %s, with its product example-studio", what, l, event, dir)
		}
	}
	var errOut bytes.Buffer
	c := &command{ctx: context.Background(), out: io.Discard, err: &errOut}
	c.indexStart("", records, "toy", "", nil, false)
	check("the start", runindex.EventStart)

	t.Chdir(t.TempDir())
	end := func(what string) {
		t.Helper()
		s, err := run.LoadState(records)
		if err != nil {
			t.Fatal(err)
		}
		c.indexEnd(&run.Run{Project: copied, Dir: records, State: s})
		check(what, runindex.EventEnd)
	}
	end("the end")
	if err := idx.RemoveDirs([]string{records}); err != nil {
		t.Fatal(err)
	}
	end("the end of a run that the index does not hold")
	for code := ExitStopped; code == ExitStopped; {
		var out, e string
		if code, out, e = ygg(t, "run", "approve", id, pendingGate(t, copied, id)); code != ExitStopped && code != ExitDone {
			t.Fatalf("exit %d:\n%s%s", code, out, e)
		}
	}
	check("the end after an approval", runindex.EventEnd)
	if errOut.Len() > 0 {
		t.Errorf("warned: %s", errOut.String())
	}

	address, stop := graphServing(t, "dashboard", "serve", "--port", "0")
	defer stop()
	res, err := http.Get(address + "unassigned/runs/api/runs")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	l, err := schema.Decode[schema.RunList](schema.ContractRunList, body)
	if err != nil {
		t.Fatalf("%v:\n%s", err, body)
	}
	if len(l.Runs) != 1 || l.Runs[0].ID != id || l.Runs[0].Product == nil || *l.Runs[0].Product != "example-studio" {
		t.Errorf("the dashboard's list is %s; want the run %s of example-studio", body, id)
	}
}

// serial: sets HOME and YGG_HOME.
func TestReindexNamesTheOperatorsProject(t *testing.T) {
	work := workFolder(t)
	dir, id := runAtAGate(t)
	copied := intoItsCopy(t, work, dir, id)
	if code, _, errOut := ygg(t, "dashboard", "workspace", "add", "es", filepath.Join(t.TempDir(), "es")); code != ExitDone {
		t.Fatalf("add: exit %d: %s", code, errOut)
	}
	reindex := func(n string) string {
		t.Helper()
		code, out, errOut := ygg(t, "dashboard", "workspace", "reindex", "es", "--root", work)
		if code != ExitDone || !strings.HasPrefix(out, n+" run(s) added") {
			t.Errorf("exit %d, want %s added:\n%s%s", code, n, out, errOut)
		}
		return errOut
	}
	note := filepath.Join(runcopy.Root(work, id), runcopy.File)
	whole := read(t, note)
	put(t, note, "{")
	if errOut := reindex("0"); !strings.Contains(errOut, "ygg: warning: ") || !strings.Contains(errOut, note) {
		t.Errorf("a copy.json that cannot be read: %q", errOut)
	}
	put(t, note, whole)
	if errOut := reindex("1"); errOut != "" {
		t.Errorf("warned: %s", errOut)
	}
	idx, err := index()
	if err != nil {
		t.Fatal(err)
	}
	if l, ok := idx.Last(run.Dir(copied, id)); !ok || l.Project != dir {
		t.Errorf("the line is %+v; want the project %s", l, dir)
	}

	// With a config.yaml that cannot be read no copy is known, and a line that took one for a project would stay.
	put(t, filepath.Join(os.Getenv("YGG_HOME"), "config.yaml"), "folder: [\n")
	if code, _, errOut := ygg(t, "dashboard", "workspace", "reindex", "es", "--root", work); code != ExitRefused || !strings.Contains(errOut, "config.yaml") {
		t.Errorf("a config.yaml that cannot be read: exit %d: %s", code, errOut)
	}
}

// serial: sets HOME and YGG_HOME.
func TestTheIndexGetsNoLineForACopyThatIsNotKnown(t *testing.T) {
	for name, spoil := range noWorkFolder {
		t.Run(name, func(t *testing.T) {
			work := workFolder(t)
			dir, id := runAtAGate(t)
			copied := intoItsCopy(t, work, dir, id)
			inPlace, other := runAtAGate(t)
			idx, err := index()
			if err != nil {
				t.Fatal(err)
			}
			spoil(t)
			for _, at := range []struct{ dir, id, warns string }{{copied, id, "config.yaml"}, {inPlace, other, ""}} {
				records := run.Dir(at.dir, at.id)
				s, err := run.LoadState(records)
				if err != nil {
					t.Fatal(err)
				}
				for event, write := range map[string]func(c *command){
					runindex.EventStart: func(c *command) { c.indexStart("", records, "toy", "", nil, false) },
					runindex.EventEnd:   func(c *command) { c.indexEnd(&run.Run{Project: at.dir, Dir: records, State: s}) },
				} {
					if err := idx.RemoveDirs([]string{records}); err != nil {
						t.Fatal(err)
					}
					var errOut bytes.Buffer
					write(&command{ctx: context.Background(), out: io.Discard, err: &errOut})
					l, ok := idx.Last(records)
					if at.warns != "" && (ok || !strings.Contains(errOut.String(), "ygg: warning: ") || !strings.Contains(errOut.String(), at.warns)) {
						t.Errorf("%s of a copy: the line %+v, %v; said %q", event, l, ok, errOut.String())
					}
					if at.warns == "" && (!ok || l.Event != event || l.Project != "" || errOut.Len() != 0) {
						t.Errorf("%s of a run in place: the line %+v, %v; said %q", event, l, ok, errOut.String())
					}
				}
			}
		})
	}
}
