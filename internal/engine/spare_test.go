package engine

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/run"
)

// A step that was done has work again while its endpoint is not open: the run stops before the session, and says what helps.
func TestAStepWhoseEndpointIsNotOpen(t *testing.T) {
	t.Parallel()
	for name, at := range map[string]func(*fakeGateway){
		"at the small request": func(f *fakeGateway) {
			f.small = func(context.Context, string) (*gateway.Small, error) {
				return nil, &run.NotOpenError{Msg: "made up: not open"}
			}
		},
		"at the session": func(f *fakeGateway) { f.beginErr["a"] = []error{&run.NotOpenError{Msg: "made up: not open"}} },
	} {
		r, f := smallRun(t, "a", "rack qwen")
		at(f)
		out, err := Advance(t.Context(), r)
		if err != nil || out.Status != run.StatusFailed || out.Err == nil {
			t.Fatalf("%s: Advance() = %+v, %v", name, out, err)
		}
		if msg := out.Err.Error(); !strings.Contains(msg, "made up: not open. No attempt was spent.") || strings.Contains(msg, "fault of the factory") || !NoResumeHint(out.Err) {
			t.Errorf("%s: %s", name, msg)
		}
		if b, err := os.ReadFile(r.Dir + "/ledger.jsonl"); err == nil && strings.Contains(string(b), `"attempt":2`) {
			t.Errorf("%s: it was tried again", name)
		}
	}
}
