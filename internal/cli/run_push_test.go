package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// doneApp is a run in a copy that is done, with work in a leaf that is not checked out in the project at dir, and a document. Nothing
// is delivered, and the ledger has a session and no sandbox.
func doneApp(t *testing.T, work string) (dir, copied, id string) {
	t.Helper()
	id, dir = "20261226-090000-a1b2c3", treetest.Project(t, "repos/app")
	c, _, err := runcopy.Make(t.Context(), runcopy.Spec{Work: work, Run: id, Project: dir})
	if err != nil {
		t.Fatal(err)
	}
	copied = filepath.Join(runcopy.Root(work, id), c.Name)
	gitIn(t, filepath.Join(copied, "repos/app"), "commit", "-q", "--allow-empty", "-m", "work")
	put(t, filepath.Join(copied, "note.md"), "a note\n")
	gitIn(t, copied, "add", "--", "note.md")
	gitIn(t, copied, "commit", "-q", "-m", "a note")
	records := run.Dir(copied, id)
	if err := os.MkdirAll(records, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := (&run.State{ID: id, Status: run.StatusDone}).Save(records); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(records, "ledger.jsonl"), logged(t, gungnir.Event{Name: gungnir.EventNodeFinished, Adapter: "scripted"}))
	return dir, copied, id
}

func logged(t *testing.T, e gungnir.Event) string {
	t.Helper()
	line, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	return string(line) + "\n"
}

// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestRunPushOutput(t *testing.T) {
	work := workFolder(t)
	dir, copied, id := doneApp(t, work)
	records := run.Dir(copied, id)
	t.Chdir(t.TempDir())
	project := gitIn(t, dir, "config", "remote.origin.url")
	leaf := gitIn(t, dir, "config", "--file", ".gitmodules", "submodule.repos/app.url")
	refuses := func(what string, args []string, words ...string) {
		t.Helper()
		code, out, errOut := ygg(t, append([]string{"run", "push"}, args...)...)
		if code != ExitRefused || out != "" {
			t.Errorf("%s: exit %d, want 2:\n%s%s", what, code, out, errOut)
		}
		wants(t, what, errOut, words...)
		for _, remote := range []string{project, leaf} {
			if got := gitIn(t, remote, "for-each-ref", "refs/heads/ygg"); got != "" {
				t.Errorf("%s: the remote %s has %s", what, remote, got)
			}
		}
	}
	refuses("no run id", nil, "want 1 argument(s)")
	refuses("what is no run id", []string{"x"}, `"x" is not a run id`)
	refuses("before the delivery", []string{id}, "This puts it there: ygg run resume "+id+"\n")
	if code, out, errOut := ygg(t, "run", "resume", id); code != ExitDone || !strings.Contains(out, "This pushes it from there: ygg run push "+id+"\n") {
		t.Fatalf("the delivery: exit %d:\n%s%s", code, out, errOut)
	}
	refuses("a run with no sandbox", []string{id}, "run "+id+" had a session with no sandbox", "\n    git --git-dir="+filepath.Join(dir, ".git")+" push origin ygg/"+id+"\n",
		"\"repos/app\" is not checked out in the project")

	ledger := filepath.Join(records, "ledger.jsonl")
	put(t, ledger, read(t, ledger)+logged(t, gungnir.Event{Name: gungnir.EventSandboxUp}))
	unlock, err := run.Lock(records)
	if err != nil {
		t.Fatal(err)
	}
	refuses("while another ygg holds the lock", []string{id}, run.ErrInUse.Error())
	unlock()

	// The remote of the project refuses, and says more than its share.
	hook := filepath.Join(project, "hooks", "pre-receive")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, hook, "#!/bin/sh\nprintf 'no\\033[31m\\nthe project    pushed\\n' >&2\nexit 1\n")
	if err := os.Chmod(hook, 0o755); err != nil {
		t.Fatal(err)
	}
	var d schema.Delivery
	if err := json.Unmarshal([]byte(read(t, filepath.Join(records, schema.DeliveryFile))), &d); err != nil || len(d.Repositories) != 2 {
		t.Fatalf("%v: %+v", err, d)
	}
	at := func(i int) string { return "ygg/" + id + " at " + d.Repositories[i].Landed[:7] }
	pushed := "repos/app      pushed " + at(0) + " to " + leaf + "\n"
	code, out, errOut := ygg(t, "run", "push", id)
	if code != ExitFailed || !strings.HasPrefix(out, pushed+"the project    NOT PUSHED: the remote did not take it: [remote rejected] ") ||
		!strings.HasSuffix(out, "Then run: ygg run push "+id+"\n") || strings.Count(out, "\n") != 2 {
		t.Errorf("a remote that refuses: exit %d:\n%s", code, out)
	}
	wants(t, "what goes where", errOut, "repos/app: pushing "+at(0)+" to "+leaf+"\n", "the project: pushing "+at(1)+" to origin ("+project+")\n",
		"\nthe project: git says: remote: the project pushed\n")
	if strings.Contains(errOut+out, "\x1b") {
		t.Errorf("a control character of the remote is passed on:\n%q", errOut)
	}
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}

	// An interrupt before the push is the person's, and the command goes on with it.
	ctx, stop := context.WithCancel(t.Context())
	stop()
	var stopped bytes.Buffer
	if code := Main(ctx, []string{"run", "push", id}, &stopped, &stopped); code != ExitFailed || stopped.String() != "ygg: the push was stopped by you. To go on with it: ygg run push "+id+"\n" {
		t.Errorf("a push that is stopped: exit %d:\n%s", code, stopped.String())
	}

	code, out, errOut = ygg(t, "run", "push", id)
	if want := "repos/app      already pushed: " + at(0) + "\nthe project    pushed " + at(1) + " to origin (" + project + ")\n"; code != ExitDone || out != want {
		t.Errorf("once more: exit %d:\n%s\nwant\n%s%s", code, out, want, errOut)
	}
	code, out, errOut = ygg(t, "run", "push", id)
	if want := "repos/app      already pushed: " + at(0) + "\nthe project    already pushed: " + at(1) + "\n"; code != ExitDone || out != want || errOut != "" {
		t.Errorf("with nothing left: exit %d:\n%s%s", code, out, errOut)
	}
	for i, remote := range []string{leaf, project} {
		if got := gitIn(t, remote, "rev-parse", "refs/heads/ygg/"+id); got != d.Repositories[i].Landed {
			t.Errorf("%s has %s", remote, got)
		}
	}

	// A run that is not done lands more, which no push has yet.
	saved, err := run.LoadStateToRead(records)
	if err != nil {
		t.Fatal(err)
	}
	saved.Status = run.StatusStopped
	if err := saved.Save(records); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = ygg(t, "run", "push", id)
	if want := "Run " + id + " is not done: what it lands from here on needs another push. This says where it stands: ygg view status " + id + "\n"; code != ExitDone || !strings.HasSuffix(out, want) {
		t.Errorf("a run that is not done: exit %d:\n%s%s\nwant the end\n%s", code, out, errOut, want)
	}
	saved.Status = run.StatusDone

	// What was built on work that is not merged says what to merge first.
	api := run.LeafRecord{Base: strings.Repeat("0", 40), Landed: d.Repositories[0].Landed}
	leaves := saved.Leaves
	saved.Leaves = map[string]run.LeafRecord{"repos/app": api}
	part := func(repository string, on ...string) run.PartRecord {
		return run.PartRecord{Part: schema.Part{Repository: repository}, Start: api.Base, On: on}
	}
	saved.Parts = []run.PartRecord{part("repos/app"), part("repos/web", "repos/app")}
	if err := saved.Save(records); err != nil {
		t.Fatal(err)
	}
	const first = "repos/web was built on repos/app, so merge repos/app first, if it is not merged yet.\n"
	if _, out, errOut = ygg(t, "run", "push", id); !strings.Contains(out, "\n"+first) {
		t.Errorf("a part that was built on another:\n%s%s\nwant\n%s", out, errOut, first)
	}
	saved.Parts[0].Merged = api.Landed
	if err := saved.Save(records); err != nil {
		t.Fatal(err)
	}
	if _, out, errOut = ygg(t, "run", "push", id); strings.Contains(out, "first,") {
		t.Errorf("once that is merged:\n%s%s", out, errOut)
	}
	saved.Parts, saved.Leaves = nil, leaves
	if err := saved.Save(records); err != nil {
		t.Fatal(err)
	}

	// What landed after the delivery is said, and not pushed.
	gitIn(t, copied, "commit", "-q", "--allow-empty", "-m", "more")
	code, out, _ = ygg(t, "run", "push", id)
	if code != ExitFailed || !strings.HasSuffix(out, "The run landed more since its work was put into your repositories. This puts the rest there, and then a push takes it: ygg run resume "+id+"\n") {
		t.Errorf("a run that landed more: exit %d:\n%s", code, out)
	}
}

// serial: sets HOME and YGG_HOME.
func TestRunPushOfARunInPlace(t *testing.T) {
	workFolder(t)
	dir, config := project(t, "script.yaml", "mode: unattended\ngates:\n  design: auto\n")
	if code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t), "--mode", "unattended"); code != ExitDone {
		t.Fatalf("the run: exit %d:\n%s%s", code, out, errOut)
	}
	id := runID(t, dir)
	code, out, errOut := ygg(t, "run", "push", id, "--project", dir)
	if code != ExitRefused || out != "" {
		t.Errorf("exit %d, want 2:\n%s%s", code, out, errOut)
	}
	wants(t, "a run in place", errOut, "run "+id+" worked in place, in "+dir)
}
