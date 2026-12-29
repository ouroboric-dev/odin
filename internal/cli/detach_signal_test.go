package cli

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/ouroboric-dev/odin/internal/run"
)

// Whoever ends the waiting process itself is rid of it, and of the credentials that it holds, also while it works on an
// answer that has not acted yet.
func TestASignalAtTheWaitingProcessEndsIt(t *testing.T) {
	t.Parallel()
	for name, sig := range map[string]syscall.Signal{"SIGINT": syscall.SIGINT, "SIGTERM": syscall.SIGTERM} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := detachedProject(t)
			hold := holding(t, p, "asked=")
			p.started(t, toyRealm(t))
			pid := p.pid(t)
			sender := p.begin(t, p.approve(t)...)
			heldAt(t, hold)
			if err := syscall.Kill(pid, sig); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(hold); err != nil {
				t.Fatal(err)
			}
			// The process ends by itself, in order: the sender gets a result, and nothing of the wait is left.
			if code := sender.ended(t); code == ExitDone || strings.Contains(sender.said.String(), "the process that waited for run") {
				t.Errorf("exit %d:\n%s", code, sender.said)
			}
			p.noWait(t)
			if _, err := os.Stat(filepath.Join(p.runDir, "waiter.json")); err == nil {
				t.Error("the wait left its file")
			}
			p.is(t, run.StatusStopped)
		})
	}
}
