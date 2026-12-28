package cli

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/engine"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
)

// What goes wrong with the gateway of a run leaves a run that ygg run push still pushes, once a resume has ended it
// done: its ledger says why a session had no sandbox.
// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestPushAfterAGatewayWentWrong(t *testing.T) {
	for name, wrong := range map[string]func(c *claudeRun, interrupt func()) (repair func()){
		"it did not open": func(c *claudeRun, _ func()) func() {
			c.engines.OpenErr = errors.New("made-up: the engine gives no gateway")
			return func() { c.engines.OpenErr = nil }
		},
		"an interrupt while it opened": func(c *claudeRun, interrupt func()) func() {
			c.engines.OnOpen = func() error { interrupt(); return context.Canceled }
			return func() { c.engines.OnOpen = nil }
		},
		"the provider rejected the token in a session": func(c *claudeRun, _ func()) func() {
			c.engines.Status, c.prints = 401, claudeRefused
			return func() { c.engines.Status, c.prints = 0, claudeDone }
		},
	} {
		t.Run(name, func(t *testing.T) {
			engineStub(t, "{}", "[]")
			work := workFolder(t)
			c := newClaudeRun(t, "sonnet")
			const id = "20261227-090000-a1b2c3"
			made, _, err := runcopy.Make(t.Context(), runcopy.Spec{Work: work, Run: id, Project: c.dir})
			if err != nil {
				t.Fatal(err)
			}
			copied := filepath.Join(runcopy.Root(work, id), made.Name)
			t.Chdir(t.TempDir())
			c.options.ID, c.options.Project, c.options.Operator = id, copied, made.Project
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			repair := wrong(c, cancel)
			r, err := run.Start(context.Background(), c.options)
			if err != nil {
				t.Fatal(err)
			}
			out, err := engine.Advance(ctx, r)
			if cerr := r.Close(); cerr != nil {
				t.Fatal(cerr)
			}
			if err != nil || out.Status != run.StatusFailed {
				t.Fatalf("Advance() = %+v, %v", out, err)
			}
			// Without a gateway no sandbox starts, and so no session.
			if name == "it did not open" && len(c.box.Ups)+len(c.sessions) != 0 {
				t.Errorf("%d sandbox(es) and %d session(s) started with no gateway", len(c.box.Ups), len(c.sessions))
			}
			repair()
			again, err := run.OpenWith(context.Background(), copied, id, "", c.options.Hooks, run.WithCredentials(c.options.Credentials))
			if err != nil {
				t.Fatal(err)
			}
			if err := again.Resumed(""); err != nil { // as ygg run resume records it
				t.Fatal(err)
			}
			out, err = engine.Advance(context.Background(), again)
			if cerr := again.Close(); cerr != nil {
				t.Fatal(cerr)
			}
			if err != nil || out.Status != run.StatusDone {
				t.Fatalf("after the resume: %+v, %v", out, err)
			}
			if len(c.box.Ups) == 0 || len(c.sessions) == 0 {
				t.Fatalf("after the resume %d sandbox(es) and %d session(s): the counts above show nothing", len(c.box.Ups), len(c.sessions))
			}
			put(t, filepath.Join(copied, "note.md"), "a note\n") // something that a push takes to the project
			gitIn(t, copied, "add", "--", "note.md")
			gitIn(t, copied, "commit", "-q", "-m", "a note")
			if code, said, errOut := ygg(t, "run", "resume", id); code != ExitDone {
				t.Fatalf("the delivery: exit %d:\n%s%s", code, said, errOut)
			}
			code, said, errOut := ygg(t, "run", "push", id)
			if code != ExitDone || !strings.Contains(said, "pushed ygg/"+id) {
				t.Errorf("the push: exit %d:\n%s%s", code, said, errOut)
			}
		})
	}
}
