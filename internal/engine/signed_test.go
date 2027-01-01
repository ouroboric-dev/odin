package engine

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/run"
)

// atRack has every step's sessions be of opencode with the model qwen at rack.
func atRack(r *run.Run) {
	places := make([]string, len(r.Setup.Steps))
	for i := range places {
		places[i] = "rack qwen"
	}
	atPlaces(r, places...)
}

func TestSignedReasoningEndsOneSession(t *testing.T) {
	t.Parallel()
	f := newFake()
	spec := make(chan struct{}) // closed when the session of build-spec is over
	script, _ := roundScript(t, "{ in: 10, out: 10, turns: 1 }")
	r, _ := startSandboxed(t, threeReviewers, script)
	r.Gateway = f
	atRack(r)
	for role, a := range r.Setup.Agents {
		r.Setup.Agents[role] = wrapped{a, func(ctx context.Context, task gungnir.Task, a gungnir.Agent) (gungnir.Result, error) {
			switch task.Node {
			case "build":
				return a.Run(ctx, task)
			case "build-spec":
				defer close(spec)
				f.sign(task.Node)
				return untilEnded(t, ctx)
			}
			<-spec // the sessions beside it are live when it ends, and go on
			res, err := a.Run(ctx, task)
			if ctx.Err() != nil {
				t.Errorf("the session %s beside it was ended", task.Node)
			}
			return res, err
		}}
	}
	out, err := Advance(t.Context(), r)
	if err != nil || out.Status != run.StatusFailed {
		t.Fatalf("Advance() = %+v, %v; want the run stopped", out, err)
	}
	msg := out.Err.Error()
	for _, want := range []string{"build-spec", "the model qwen", "endpoints.rack", "opencode does not send", "no attempt was spent", "uncommitted work", "ygg run resume"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the message lacks %q: %s", want, msg)
		}
	}
	for _, not := range []string{" 403", "update ygg", "refuse"} { // the id of the run can hold the digits alone
		if strings.Contains(msg, not) {
			t.Errorf("the message holds %q: %s", not, msg)
		}
	}
	if !NoResumeHint(out.Err) {
		t.Error("the hint to resume follows a message that has it")
	}
	if f.begun["build"] != 1 || f.begun["build-spec"] != 1 || f.begun["build-simple"] != 1 || f.begun["build-quality"] != 1 || attempt(r) != 1 {
		t.Errorf("sessions %v, loop attempt %d; want nothing tried again", f.begun, attempt(r))
	}
}

func TestWhereSignedReasoningIsJudged(t *testing.T) {
	t.Parallel()
	signed := refusedReport("a request after signed reasoning, which its program would not send back", "", 403)
	signed.Signed = true
	rejected := signed
	rejected.Rejected = true
	for name, c := range map[string]struct {
		kind string
		rep  gateway.Report
		says string
	}{
		"before a cap":           {"token-limit", signed, "signed reasoning"},
		"after a rejected token": {"agent", rejected, "rejected the token"},
	} {
		_, _, out, _ := judged(t, failStep(c.kind, words), c.rep)
		if out.Status != run.StatusFailed || !strings.Contains(fmt.Sprint(out.Err), c.says) {
			t.Errorf("%s: Advance() = %+v; want %q", name, out, c.says)
		}
	}
}

func TestASessionThatSucceededIsKept(t *testing.T) {
	t.Parallel()
	rep := answered(200, "")
	rep.Signed = true
	r, f, out, _ := judged(t, "", rep)
	if out.Status != run.StatusDone || attempt(r) != 1 || f.begun["build"] != 1 {
		t.Errorf("Advance() = %+v, attempt %d, %d sessions", out, attempt(r), f.begun["build"])
	}
}

func TestTheWaysOn(t *testing.T) {
	t.Parallel()
	r, f := smallRun(t, "ab", "rack qwen high", "rack qwen high")
	st := r.Setup.Steps[0]
	replaced, graphs := st, st
	replaced.Replaced, graphs.Graph = true, "flow/site"
	for name, c := range map[string]struct {
		st   run.Step
		says string
	}{
		"roles chose":     {st, "change roles.planner.agent or model in "},
		"replace chose":   {replaced, ".planner.agent or model in "},
		"the graph chose": {graphs, "the graph flow/site chose it: put another choice under replace."},
	} {
		msg := signedMessage(r, "", c.st)
		if !strings.Contains(msg, c.says) || !strings.Contains(msg, "pi as the agent, or another model") || !strings.Contains(msg, "the step a:") {
			t.Errorf("%s: %s", name, msg)
		}
		if name != "roles chose" && !strings.Contains(msg, "replace.") {
			t.Errorf("%s: no replace in %s", name, msg)
		}
	}

	// The same message stops a run at a small request, also when its answer was good.
	f.small = func(context.Context, string) (*gateway.Small, error) {
		return &gateway.Small{Passed: true, Status: 200, Signed: true}, nil
	}
	out, err := Advance(t.Context(), r)
	if want := signedMessage(r, "", st, r.Setup.Steps[1]); err != nil || out.Status != run.StatusFailed || len(f.begun) != 0 ||
		!strings.Contains(fmt.Sprint(out.Err), want) || !strings.Contains(want, "the steps a, b:") {
		t.Errorf("Advance() = %+v, %v; want %q", out, err, want)
	}
	if !NoResumeHint(out.Err) {
		t.Error("the hint to resume follows a message of a small request that has it")
	}
}
