package engine

import (
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

func TestOnlyASessionAtAPaidEndpointIsBilled(t *testing.T) {
	t.Parallel()
	u := gungnir.Usage{InTok: 100, CostUSD: 0.30, CostEstimated: true}
	for paid, want := range map[bool]float64{true: 0.30, false: 0} {
		if got := billed(paid, u); got.BilledUSD != want || got.CostUSD != 0.30 || got.InTok != 100 {
			t.Errorf("billed(%t) = %+v; want BilledUSD %v and the rest as it was", paid, got, want)
		}
	}
	// Whether an endpoint is paid is the config's to say, for the endpoint that serves the role.
	for _, paid := range []bool{true, false} {
		s := &run.Setup{Config: &schema.Factory{
			Endpoints: map[string]schema.Endpoint{schema.EndpointClaude: {Paid: paid}, "mine": {Paid: true}},
		}, Steps: []run.Step{
			{Name: "plan", Role: "planner", Choice: schema.Choice{Agent: "claude-code", Model: "sonnet"}},
			{Name: "build", Role: "spare", Choice: schema.Choice{Agent: "scripted", Model: "none"}},
		}}
		if s.Paid("planner") != paid || s.Paid("spare") {
			t.Errorf("claude paid: %t: Paid(planner) = %t, Paid(spare) = %t", paid, s.Paid("planner"), s.Paid("spare"))
		}
	}
}
