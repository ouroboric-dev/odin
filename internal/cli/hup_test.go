package cli

import (
	"syscall"
	"testing"
	"time"

	"github.com/ouroboric-dev/odin/internal/waiter"
)

// A closed terminal ends the first process alone: the waiting process hears the signal and goes on.
func TestAHangupLeavesTheWaitingProcess(t *testing.T) {
	t.Parallel()
	p := detachedProject(t)
	p.started(t, toyRealm(t))
	if err := syscall.Kill(p.pid(t), syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	if held, _ := waiter.Held(p.runDir); !held {
		t.Error("it waits no more")
	}
}
