package cli

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/run"
)

// A run that a process holds is live. The test holds the run's lock itself, as ygg does. The run ends only once the
// watch has printed it running three times, however slow each print is under load.
func TestStatusWatchPrintsAgainEveryIntervalUntilTheRunStopsRunning(t *testing.T) {
	t.Parallel()
	dir, config := project(t, "script.yaml", "mode: key-points\n")
	id, _ := walk(t, dir, config)
	runDir := run.Dir(dir, id)
	st, err := run.LoadState(runDir)
	if err != nil {
		t.Fatal(err)
	}
	st.Status = run.StatusRunning
	if err := st.Save(runDir); err != nil {
		t.Fatal(err)
	}
	release, err := lock.Take(filepath.Join(runDir, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	out := &printCounter{mark: "run:      " + id, want: 3, reached: make(chan struct{})}
	returned := make(chan struct{})
	ended := make(chan error, 1)
	go func() {
		select {
		case <-out.reached:
			st.Status = run.StatusDone
			ended <- st.Save(runDir)
		case <-returned: // the watch stopped on its own: the checks below say how often it printed
			ended <- nil
		}
	}()
	var errOut bytes.Buffer
	code := Main(context.Background(), []string{"status", id, "--watch", "--interval", "100ms", "--project", dir}, out, &errOut)
	close(returned)
	if err := <-ended; err != nil {
		t.Fatal(err)
	}
	printed := out.String()
	if code != ExitDone {
		t.Fatalf("exit %d:\n%s%s", code, printed, errOut.String())
	}
	if n := strings.Count(printed, out.mark); n < 3 {
		t.Errorf("the watch printed the status %d times, want at least 3 before the run ended:\n%s", n, printed)
	}
	if !strings.Contains(printed[strings.LastIndex(printed, out.mark):], "status:   done") {
		t.Errorf("the last block does not show the run as done:\n%s", printed)
	}
}

// printCounter is the watch's stdout. It closes reached once mark has been written want times.
type printCounter struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	mark    string
	want    int
	reached chan struct{}
	closed  bool
}

func (p *printCounter) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	n, err := p.buf.Write(b)
	if !p.closed && strings.Count(p.buf.String(), p.mark) >= p.want {
		p.closed = true
		close(p.reached)
	}
	return n, err
}

func (p *printCounter) String() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.buf.String()
}

func TestStatusWatchOfARunNoProcessHoldsPrintsOnceAndReturns(t *testing.T) {
	t.Parallel()
	dir, config := project(t, "script.yaml", "mode: key-points\n")
	id, _ := walk(t, dir, config)
	runDir := run.Dir(dir, id)
	st, _ := run.LoadState(runDir)
	st.Status = run.StatusRunning // the process died: nothing holds the lock
	st.Save(runDir)               //nolint:errcheck // checked by the status below
	done := make(chan struct{})
	var out string
	go func() {
		_, out, _ = ygg(t, "status", id, "--watch", "--interval", "50ms", "--project", dir)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the watch of an interrupted run never returned")
	}
	if n := strings.Count(out, "run:      "+id); n != 1 || !strings.Contains(out, "interrupted") {
		t.Errorf("printed %d times:\n%s", n, out)
	}
}

func TestStatusWatchNeedsAPositiveIntervalAndOnlyWithWatch(t *testing.T) {
	t.Parallel()
	dir, config := project(t, "script.yaml", "mode: key-points\n")
	id, _ := walk(t, dir, config)
	for name, args := range map[string][]string{
		"a zero interval":      {"status", id, "--watch", "--interval", "0s", "--project", dir},
		"an interval too long": {"status", id, "--watch", "--interval", "2h", "--project", dir},
		"an interval alone":    {"status", id, "--interval", "5s", "--project", dir},
	} {
		if code, _, errOut := ygg(t, args...); code != ExitRefused || errOut == "" {
			t.Errorf("%s: exit %d, stderr %q; want a refusal", name, code, errOut)
		}
	}
}
