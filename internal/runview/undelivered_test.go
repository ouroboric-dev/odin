package runview

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

func TestTheListNamesAnUndeliveredRun(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YGG_HOME", filepath.Join(home, ".ygg"))
	work, project := t.TempDir(), treetest.Project(t)
	const id, atGate = "20261225-120000-aaaaaa", "20261225-120000-bbbbbb"
	done := func(s *run.State) { s.Status, s.Leaves = run.StatusDone, nil }
	inCopy := func(id string, edit func(*run.State)) string {
		c, _, err := runcopy.Make(t.Context(), runcopy.Spec{Work: work, Run: id, Project: project})
		if err != nil {
			t.Fatal(err)
		}
		return place(t, fixture(t, "Done"), filepath.Join(runcopy.Root(work, id), c.Name), id, edit)
	}
	dir := inCopy(id, done)
	inPlace := place(t, fixture(t, "Done"), project, "20261225-120000-cccccc", done)
	stopped := inCopy(atGate, func(s *run.State) { s.Status = run.StatusStopped })

	projectOf := func(dir string) string { return filepath.Dir(filepath.Dir(filepath.Dir(dir))) }
	r := NewReader(4)
	r.Work = work
	command := func(dir string) string {
		t.Helper()
		// ListRuns is the dashboard's, List that of a page on one project, here the folder of the copy.
		l, err := r.List(projectOf(dir))
		if err != nil {
			t.Fatal(err)
		}
		a, b := entryOf(t, l, filepath.Base(dir)), r.ListRuns("w", []RunRef{{Dir: dir}}).Runs[0]
		if a.Error != "" || b.Error != "" {
			t.Fatalf("errors: %q, %q", a.Error, b.Error)
		}
		if a.Undelivered == nil && b.Undelivered == nil {
			return ""
		}
		if a.Undelivered == nil || b.Undelivered == nil || *a.Undelivered != *b.Undelivered {
			t.Fatalf("List and ListRuns differ: %v, %v", a.Undelivered, b.Undelivered)
		}
		return *a.Undelivered
	}
	if got := command(dir); got != "ygg run resume "+id {
		t.Errorf("a done run with no delivery.json: %q", got)
	}
	for what, dir := range map[string]string{"a run in place": inPlace, "a run that waits": stopped} {
		if got := command(dir); got != "" {
			t.Errorf("%s: %q", what, got)
		}
	}
	unlock, err := lock.Take(filepath.Join(dir, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	if got := command(dir); got != "" {
		t.Errorf("while a ygg works on it: %q", got)
	}
	unlock()

	// run.json stays as it is, and the answer follows what the delivery writes.
	entry := func(state, reason string) string {
		commit := strings.Repeat("1", 40)
		return `{"path":"engine/a","kind":"leaf","git_dir":"/srv/a","branch":"ygg/` + id + `","base":"` + commit + `","landed":"` + commit + `","state":"` + state + `"` + reason + `}`
	}
	own := filepath.Join(projectOf(dir), ".git")
	if out, err := exec.Command("git", "--git-dir="+own, "update-ref", "refs/ygg/"+id+"/delivered", "refs/heads/main").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, c := range []struct{ state, reason, want string }{
		{"pending", `,"reason":"it is not there"`, "ygg run resume " + id},
		{"kept", `,"reason":"it is not checked out"`, ""},
		{"delivered", "", ""},
	} {
		body := `{"version":1,"run":"` + id + `","repositories":[` + entry(c.state, c.reason) + `]}`
		if err := os.WriteFile(filepath.Join(dir, "delivery.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := command(dir); got != c.want {
			t.Errorf("an entry that is %s: %q, want %q", c.state, got, c.want)
		}
	}
	r.Work = ""
	if err := os.Remove(filepath.Join(dir, "delivery.json")); err != nil {
		t.Fatal(err)
	}
	if got := command(dir); got != "" {
		t.Errorf("with no work folder known: %q", got)
	}
}
