package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/engine"
	"github.com/ouroboric-dev/odin/internal/run"
)

// reported is what a run that ended as out prints, and its exit code.
func reported(t *testing.T, out engine.Outcome) (string, int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	c := &command{ctx: context.Background(), out: &stdout, err: &stderr}
	code := c.reportAdvance(&run.Run{Dir: t.TempDir(), State: &run.State{ID: "20261225-000000-abcdef"}}, out)
	return stdout.String() + stderr.String(), code
}

func TestAPauseSaysThatTheProviderTakesNoMoreRequests(t *testing.T) {
	t.Parallel()
	text, code := reported(t, engine.Outcome{Status: run.StatusPaused, Err: &jormungandr.QuotaError{Reason: "the provider still answers 429"}})
	if code != ExitPaused || !strings.Contains(text, "Once the provider takes requests again") || strings.Contains(text, "quota is") {
		t.Errorf("exit %d:\n%s", code, text)
	}
	if !strings.Contains(usage, "4 paused: the provider takes no more requests for now") {
		t.Errorf("the help of exit code 4:\n%s", usage)
	}
}

func TestTheOutputSaysWhereAPartStarted(t *testing.T) {
	t.Parallel()
	text, _ := reported(t, engine.Outcome{Status: run.StatusFailed, Err: errors.New("no"), Starts: []string{`the part "repos/api" started from abc, as last fetched`}})
	if !strings.Contains(text, `In run 20261225-000000-abcdef the part "repos/api" started from abc, as last fetched.`+"\n") {
		t.Errorf("the output is\n%s", text)
	}
}

func TestNoHintToResumeUnderARefusalThatWouldComeAgain(t *testing.T) {
	t.Parallel()
	hint := "Fix the cause, then run: ygg run resume"
	for _, noHint := range []bool{true, false} {
		cause := fmt.Errorf("node build: %w", &engine.GatewayFault{Msg: "the gateway refused a field", NoHint: noHint})
		text, code := reported(t, engine.Outcome{Status: run.StatusFailed, Err: cause})
		if code != ExitFailed || strings.Contains(text, hint) == noHint || !strings.Contains(text, "the gateway refused a field") {
			t.Errorf("NoHint %v, exit %d:\n%s", noHint, code, text)
		}
	}
	if text, _ := reported(t, engine.Outcome{Status: run.StatusFailed, Err: errors.New("down")}); !strings.Contains(text, hint) {
		t.Errorf("any other failure has the hint:\n%s", text)
	}
}
