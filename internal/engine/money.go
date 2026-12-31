package engine

// What a session cost (change model-endpoints, R29). At an endpoint of protocol openai it is added up from what the gateway
// reported of each request, and never from what the program printed as its cost. A figure that nobody knows is estimated,
// nearly always too high, and never taken as 0. docs/architecture.md §Gateway.

import (
	"cmp"
	"context"
	"errors"
	"fmt"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/run"
)

// smallNode is the name under which the spend journal has each small request.
const smallNode = "small-requests"

// smallBytes is more than a small request has: the size of one whose gateway ended before it said it.
const smallBytes = 1 << 10

// smallAnswer is the longest answer, in tokens, that a small request asks for (Gleipnir's gateway).
const smallAnswer = 16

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
		u.BilledEstimated = u.BilledEstimated || estimated
	}
}

// withCost is u, what the program of a session of st says that it used, with what the session cost.
func withCost(s *run.Setup, st run.Step, u gungnir.Usage, rep gateway.Report) gungnir.Usage {
	p, ok := placeOf(s, st)
	if !ok {
		// A subscription's session has a cost figure, what it would cost on the API, and bills nothing (spec §7.4).
		if s.Paid(st) {
			u.BilledUSD, u.BilledEstimated = u.CostUSD, u.CostEstimated
		}
		return u
	}
	u.CostUSD, u.CostEstimated, u.BilledUSD, u.BilledEstimated = 0, false, 0, false
	program := p.atPrice(u.InTok, u.CacheTok, 0, u.OutTok)
	u = moreTokens(u, rep.Sent)
	for _, a := range rep.Sent {
		usd, estimated := p.cost(a.Answer, a.N)
		p.add(&u, usd, estimated)
	}
	// Requests can be missing from the reports of a gateway that ended or gave none: the larger counts, and with it one
	// request more, since neither has the one that was open then.
	if lost(rep) {
		p.add(&u, max(0, program-u.CostUSD), p.model.Price != nil)
		p.add(&u, openRequest(s, st, rep), p.model.Price != nil)
	}
	for _, a := range rep.Confirms { // the program knows nothing of these, so they come on top of the larger
		answer := gateway.Answer{Status: a.Status, Size: a.Size, Spent: a.Spent}
		usd, estimated, found := 0.0, false, false
		for name, m := range s.Config.Endpoints[st.Endpoint].Models {
			if a.Model != cmp.Or(m.As, name) {
				continue
			}
			// It was sent for this one, which can be another step's. Of two with one name there the dearer counts.
			of := p
			of.model = m
			if c, e := of.small().cost(answer, 1); !found || c > usd {
				usd, estimated, found = c, e, true
			}
		}
		if !found {
			usd, estimated = p.small().cost(answer, 1)
		}
		p.add(&u, usd, estimated)
	}
	return u
}

// lost says that a request can be missing from rep.
func lost(rep gateway.Report) bool { return rep.Gone != nil || rep.NoReport || rep.Restarted }

// openRequest is the estimate for the request that may have been open when the gateway of a session ended. Its size is not
// known, so it is that of the session's largest.
func openRequest(s *run.Setup, st run.Step, rep gateway.Report) float64 {
	p, ok := placeOf(s, st)
	if !ok || !lost(rep) {
		return 0
	}
	size := 0
	for _, a := range rep.Sent {
		if a.N == 1 {
			size = max(size, a.Size)
		}
	}
	if size == 0 {
		size = p.model.Context
	}
	usd, _ := p.cost(gateway.Answer{Size: size}, 1)
	return usd
}

// sayUnseen says in the ledger and on the terminal what openRequest added to the cost of the session key.
func sayUnseen(r *run.Run, st run.Step, key string, rep gateway.Report) error {
	usd := openRequest(r.Setup, st, rep)
	if usd == 0 {
		return nil
	}
	line := fmt.Sprintf("the gateway of endpoints.%s ended while the session %s ran, or gave no report. A request may have been open then", st.Endpoint, key)
	if r.Setup.Paid(st) {
		r.State.UnseenUSD += usd
		line += fmt.Sprintf(", and ygg counts $%.4f for it, which is nearly always too much", usd)
	} else {
		line += ". Nothing is billed for it there"
	}
	if r.Say != nil {
		r.Say(line)
	}
	return r.Log(gungnir.Event{Name: gungnir.EventBudgetWarning, Node: key, Note: line})
}

// withUnseen is the stop h, which says how much of the dollars of its cap is an estimate for such requests. The day's
// journal does not have it of other runs.
func withUnseen(r *run.Run, h *hardStop) *hardStop {
	c, ok := jormungandr.IsCap(h.err)
	if !ok || c.Dimension != gungnir.CapUSD || r.State.UnseenUSD == 0 {
		return h
	}
	out := *h
	out.err = fmt.Errorf("%w. This run counted $%.4f for requests that may have been open when a gateway ended. That is an estimate, nearly always too high", h.err, r.State.UnseenUSD)
	return &out
}

// moreTokens is u with the tokens that the gateway reported, when they are more than the program said. At a server that is
// not paid the caps in tokens are the only ones, and a program can end without saying what it used.
func moreTokens(u gungnir.Usage, sent []gateway.Sent) gungnir.Usage {
	var in, out, cached int64
	for _, a := range sent {
		if a.Spent != nil && a.Spent.Tokens != nil {
			t := a.Spent.Tokens
			in, out, cached = in+max(0, t.Input-t.Cached), out+t.Output, cached+t.Cached
		}
	}
	if in+out > u.CapTokens() {
		u.InTok, u.OutTok, u.CacheTok = in, out, cached
	}
	return u
}

// small is p for a small request: its answer is no longer than what it asks for.
func (p place) small() place {
	p.model.Output = min(p.model.Output, smallAnswer)
	return p
}

// costOfSmall is what the small request for st used, with those that had no answer.
func costOfSmall(s *run.Setup, st run.Step, a *gateway.Small) gungnir.Usage {
	var u gungnir.Usage
	p, ok := placeOf(s, st)
	if a == nil || !ok {
		return u
	}
	p = p.small()
	if a.Size > 0 { // it was sent
		usd, estimated := p.cost(gateway.Answer{Status: a.Status, Size: a.Size, Spent: a.Spent}, 1)
		p.add(&u, usd, estimated)
		if a.Spent != nil && a.Spent.Tokens != nil {
			t := a.Spent.Tokens
			u.InTok, u.OutTok, u.CacheTok = max(0, t.Input-t.Cached), t.Output, t.Cached
		}
	}
	if a.Lost > 0 {
		usd, estimated := p.cost(gateway.Answer{Size: a.Lost * smallBytes}, a.Lost)
		p.add(&u, usd, estimated)
	}
	return u
}

// beginCounted starts one try of the session at its gateway, as beginAtGateway does, after the small requests that come
// before the first one. They count before any session goes on, and can reach a cap by themselves: then none starts.
func beginCounted(ctx context.Context, r *run.Run, sp sessionSpec) (gs run.GatewaySession, err error) {
	if r.Gateway == nil {
		return nil, nil //nolint:nilnil // no gateway: the adapter alone judges
	}
	released(ctx, func() {
		err = beforeSessions(ctx, r, func() error {
			lines, err := askSmall(ctx, r)
			if len(lines) == 0 {
				return err
			}
			var serr error
			locked(ctx, func() {
				// Each is an entry of its own: what a provider billed is no estimate because of another one's.
				for _, l := range lines {
					serr = errors.Join(serr, r.Spend(smallNode, l.used), r.Log(l.event(r.Setup)))
				}
				serr = errors.Join(serr, r.Save())
			})
			return cmp.Or(err, serr)
		})
	})
	if err != nil {
		return nil, err
	}
	if hit := r.Meter().Check(); hit != nil {
		return nil, hit
	}
	released(ctx, func() { gs, err = beginAtGateway(ctx, r, sp) })
	return gs, err
}
