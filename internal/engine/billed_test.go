package engine

import (
	"context"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

func TestOnlyASessionAtAPaidEndpointIsBilled(t *testing.T) {
	t.Parallel()
	// Whether an endpoint is paid is the config's to say, for the endpoint that serves the step.
	for _, paid := range []bool{true, false} {
		s := &run.Setup{Config: &schema.Factory{
			Endpoints: map[string]schema.Endpoint{schema.EndpointClaude: {Paid: paid}, "mine": {Paid: true}},
		}, Steps: []run.Step{
			{Name: "plan", Role: "planner", Choice: schema.Choice{Agent: "claude-code", Model: "sonnet"}, Endpoint: schema.EndpointClaude},
			{Name: "build", Role: "spare", Choice: schema.Choice{Agent: "scripted", Model: "none"}},
		}}
		// Claude Code's own figure stays, whatever the gateway says.
		u, want := gungnir.Usage{InTok: 100, CostUSD: 0.30, CostEstimated: true}, 0.0
		if paid {
			want = 0.30
		}
		if got := withCost(s, s.Steps[0], u, sentReport(whole(known(1000, 0, 0, 1000, nil)))); got.BilledUSD != want || got.CostUSD != 0.30 || got.InTok != 100 || got.CostFromGateway {
			t.Errorf("claude paid %t: %+v; want BilledUSD %v and the rest as it was", paid, got, want)
		}
		if s.Paid(s.Steps[0]) != paid || s.Paid(s.Steps[1]) {
			t.Errorf("claude paid: %t: Paid(plan) = %t, Paid(build) = %t", paid, s.Paid(s.Steps[0]), s.Paid(s.Steps[1]))
		}
	}
}

// The session asks for the model by the endpoint's own name, and the ledger holds the common one.
//
// serial: sets the state folder in the process environment.
func TestASessionIsGivenTheEndpointsNameOfTheModel(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	r := startWith(t, setup{nodes: twoNodes, script: spendScript, budget: caps(100000, 100, 200000, 100)})
	for i := range r.Setup.Steps {
		r.Setup.Steps[i].Choice.Model, r.Setup.Steps[i].Place.Model = "glimmer", "glimmer-q8"
	}
	var given string
	setAgent(r, "planner", wrapped{agentOf(r, "planner"), func(c context.Context, task gungnir.Task, a gungnir.Agent) (gungnir.Result, error) {
		given = task.Model
		return a.Run(c, task)
	}})
	if _, _, err := session(context.Background(), r, sessionSpec{key: "a", step: "a", role: "planner", repo: "repos/app", text: "Do the work."}); err != nil {
		t.Fatal(err)
	}
	if given != "glimmer-q8" {
		t.Errorf("the session was given the model %q", given)
	}
	if text := ledgerText(t, r); !strings.Contains(text, `"gen_ai.request.model":"glimmer"`) || strings.Contains(text, "glimmer-q8") {
		t.Errorf("the ledger:\n%s", text)
	}
}
