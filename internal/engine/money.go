package engine

// What a session cost (change model-endpoints, R29). At an endpoint of protocol openai it is added up from what the gateway
// reported of each request, and never from what the program printed as its cost. A figure that nobody knows is estimated,
// nearly always too high, and never taken as 0. docs/architecture.md §Gateway.

import (
	"context"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/run"
)

// smallNode is the name under which the spend journal has the small requests.
const smallNode = "small-requests"

// smallBytes is more than a small request has: the size of one whose gateway ended before it said it.
const smallBytes = 1 << 10

// place is where a step's money is counted: its endpoint and what the config says of its model there.
type place struct {
	reports bool // its reported costs count: openrouter's do, and those of a server of the operator's own never
	paid    bool
	model   schema.EndpointModel
}

// placeOf is the place of st, and false for a step whose adapter knows its cost: at claude, or with no endpoint.
func placeOf(s *run.Setup, st run.Step) (place, bool) {
	if st.Endpoint == "" || st.Endpoint == schema.EndpointClaude {
		return place{}, false
	}
	return place{st.Endpoint == schema.EndpointOpenRouter, s.Paid(st), s.Config.Endpoints[st.Endpoint].Models[st.Choice.Model]}, true
}

// atPrice is what tokens cost at the price of the entry, in dollars. Input is without the cached ones.
func (p place) atPrice(input, cached, cacheWrite, output int64) float64 {
	if p.model.Price == nil {
		return 0
	}
	c := *p.model.Price
	return (float64(input)*c.Input + float64(cached)*c.CacheRead + float64(cacheWrite)*c.CacheWrite + float64(output)*c.Output) / 1e6
}

// cost is what n requests cost that add up to a, and whether that is an estimate.
func (p place) cost(a gateway.Answer, n int) (usd float64, estimated bool) {
	var spent gateway.Spent
	if a.Spent != nil {
		spent = *a.Spent
	}
	switch t := spent.Tokens; {
	case p.reports && spent.Cost != nil:
		return *spent.Cost, false
	case a.Status >= 300 && (spent.Cost == nil || *spent.Cost == 0): // an error costs nothing unless the provider says so
		return 0, false
	case p.model.Price == nil: // of an endpoint that is not paid
		return 0, false
	case t != nil && t.Input+t.Output > 0: // no answer has none, so a server that says 0 says nothing
		return p.atPrice(max(0, t.Input-t.Cached-t.CacheWrite), t.Cached, t.CacheWrite, t.Output), true
	}
	return p.atPrice(int64(min(a.Size, n*p.model.Context)), 0, 0, int64(n*p.model.Output)), true
}

// add adds a cost to u.
func (p place) add(u *gungnir.Usage, usd float64, estimated bool) {
	u.CostUSD += usd
	u.CostEstimated = u.CostEstimated || estimated
	u.CostFromGateway = true
	if p.paid {
		u.BilledUSD += usd
	}
}

// withCost is u, what the program of a session of st says that it used, with what the session cost.
func withCost(s *run.Setup, st run.Step, u gungnir.Usage, rep gateway.Report) gungnir.Usage {
	p, ok := placeOf(s, st)
	if !ok {
		// A subscription's session has a cost figure, what it would cost on the API, and bills nothing (spec §7.4).
		if s.Paid(st) {
			u.BilledUSD = u.CostUSD
		}
		return u
	}
	u.CostUSD, u.CostEstimated, u.BilledUSD = 0, false, 0
	program := p.atPrice(u.InTok, u.CacheTok, 0, u.OutTok)
	for _, a := range rep.Sent {
		usd, estimated := p.cost(a.Answer, a.N)
		p.add(&u, usd, estimated)
	}
	for _, a := range rep.Confirms {
		usd, estimated := p.cost(gateway.Answer{Status: a.Status, Size: a.Size, Spent: a.Spent}, 1)
		p.add(&u, usd, estimated)
	}
	// Requests can be missing from the reports of a gateway that ended or gave none. The larger counts, and with it one
	// request more: neither has the one that was open then. Its size is not known, so it is that of the session's largest.
	if rep.Gone != nil || rep.NoReport || rep.Restarted {
		p.add(&u, max(0, program-u.CostUSD), p.model.Price != nil)
		size := 0
		for _, a := range rep.Sent {
			if a.N == 1 {
				size = max(size, a.Size)
			}
		}
		if size == 0 {
			size = p.model.Context
		}
		usd, estimated := p.cost(gateway.Answer{Size: size}, 1)
		p.add(&u, usd, estimated)
	}
	return u
}

// costOfSmall is what the small request for st cost, with those that had no answer.
func costOfSmall(s *run.Setup, st run.Step, a *gateway.Small) gungnir.Usage {
	var u gungnir.Usage
	p, ok := placeOf(s, st)
	if a == nil || !ok {
		return u
	}
	if a.Size > 0 { // it was sent
		status := a.Status
		if status == 429 || status == 503 {
			status = 0 // it was tried again, and the last try may have been cut with this status kept: then no figure is known
		}
		usd, estimated := p.cost(gateway.Answer{Status: status, Size: a.Size, Spent: a.Spent}, 1)
		p.add(&u, usd, estimated)
	}
	if a.Lost > 0 {
		usd, estimated := p.cost(gateway.Answer{Size: a.Lost * smallBytes}, a.Lost)
		p.add(&u, usd, estimated)
	}
	return u
}

// beginCounted starts one try of the session at its gateway, as beginAtGateway does, and counts the small requests that came
// before it. They can reach a cap by themselves, and the session then does not start.
func beginCounted(ctx context.Context, r *run.Run, sp sessionSpec) (run.GatewaySession, error) {
	var small gungnir.Usage
	var gs run.GatewaySession
	var err error
	released(ctx, func() { gs, err = beginAtGateway(ctx, r, sp, &small) })
	if small == (gungnir.Usage{}) {
		return gs, err
	}
	serr := r.Spend(smallNode, small)
	if hit := r.Meter().Check(); serr == nil && hit != nil {
		serr = hit
	}
	if err != nil || serr == nil {
		return gs, err
	}
	if gs != nil {
		released(ctx, func() { gs.Finish(context.WithoutCancel(ctx)) })
	}
	return nil, serr
}
