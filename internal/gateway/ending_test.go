package gateway

import (
	"testing"
	"time"

	"github.com/ouroboric-dev/gleipnir/sandbox"
)

// A starved host removes a container slowly. The removal of the gateway's has the limit that the processes of a
// sandbox have, which is longer than the wait for an answer.
func TestASlowRemovalOfTheGatewayIsWaitedFor(t *testing.T) {
	t.Parallel()
	if d := (Options{}).withDefaults(); d.ending != sandbox.EndTimeout {
		t.Errorf("the default for the end of a gateway = %s, want %s", d.ending, sandbox.EndTimeout)
	}
	w := newWorld()
	o := w.options()
	o.closing = 100 * time.Millisecond
	g := open(t, o)
	w.mu.Lock()
	w.slow = 400 * time.Millisecond
	w.mu.Unlock()
	inTime(t, "Close", func() {
		if err := g.Close(); err != nil {
			t.Errorf("Close() = %v; want the slow removal waited for", err)
		}
	})
}
