package engine

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/run"
)

// homeModel is a model at $1 for a million tokens in, $0.1 from the cache, $2 into it and $3 out.
func homeModel() schema.EndpointModel {
	return schema.EndpointModel{Context: 100_000, Output: 10_000, Price: &schema.Price{Input: 1, CacheRead: 0.1, CacheWrite: 2, Output: 3}}
}

// longest is what an answer of homeModel costs that is as long as it can be.
const longest = 0.03

// shortest is what the answer to a small request costs at most: 16 tokens.
const shortest = 0.000048

// known is what an endpoint said of an answer: input holds the cached and the written ones.
func known(input, cached, write, output int64, cost *float64) *gateway.Spent {
	return &gateway.Spent{Tokens: &gateway.Tokens{Input: input, Cached: cached, CacheWrite: write, Output: output}, Cost: cost}
}

func usd(v float64) *float64 { return &v }

func whole(s *gateway.Spent) gateway.Answer {
	return gateway.Answer{Path: "/v1/chat/completions", Status: 200, Size: 1000, Spent: s}
}

func sentReport(all ...gateway.Answer) gateway.Report {
	r := gateway.Report{Ended: &gateway.Ended{}, Asked: true}
	for _, a := range all {
		r.Sent = append(r.Sent, gateway.Sent{Answer: a, N: 1})
		r.Last = &a
	}
	return r
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// setupAt is a run's setup with a step at each endpoint: openrouter, home (paid), free (not paid, with a price) and bare
// (not paid, with none).
func setupAt() *run.Setup {
	models := map[string]schema.EndpointModel{"qwen": homeModel()}
	bare := homeModel()
	bare.Price = nil
	s := &run.Setup{Config: &schema.Factory{Endpoints: map[string]schema.Endpoint{
		schema.EndpointOpenRouter: {Paid: true, Models: models}, "home": {Paid: true, Models: models}, "free": {Models: models},
		"bare": {Models: map[string]schema.EndpointModel{"qwen": bare}},
	}}}
	for name := range s.Config.Endpoints {
		s.Steps = append(s.Steps, run.Step{Name: name, Endpoint: name, Choice: schema.Choice{Agent: "opencode", Model: "qwen"}})
	}
	return s
}

// printed is what a program says that a session used, with a cost that must be in no sum.
var printed = gungnir.Usage{InTok: 40_000, CacheTok: 100_000, OutTok: 1000, Turns: 7, CostUSD: 99, CostEstimated: true}

type costCase struct {
	at        string
	rep       gateway.Report
	want      float64
	estimated bool
}

func checkCosts(t *testing.T, cases map[string]costCase) {
	t.Helper()
	s := setupAt()
	for name, c := range cases {
		st, _ := s.Step(c.at)
		got := withCost(s, st, printed, c.rep)
		billed := c.want
		if !s.Paid(st) {
			billed = 0
		}
		if !near(got.CostUSD, c.want) || got.CostEstimated != c.estimated || !near(got.BilledUSD, billed) {
			t.Errorf("%s: $%v, estimated %v, billed $%v; want $%v, %v, $%v", name, got.CostUSD, got.CostEstimated, got.BilledUSD, c.want, c.estimated, billed)
		}
		if got.CapTokens() < printed.CapTokens() || got.Turns != printed.Turns {
			t.Errorf("%s: fewer tokens, or other turns: %+v", name, got)
		}
	}
}

func TestWhatASessionCosts(t *testing.T) {
	t.Parallel()
	tokens := known(10_000, 4000, 1000, 2000, nil) // 5000 in, 4000 from the cache, 1000 into it, 2000 out
	const priced = 0.005 + 0.0004 + 0.002 + 0.006
	withCosts := func(cost float64) gateway.Answer { return whole(known(10_000, 4000, 1000, 2000, usd(cost))) }
	many := sentReport(whole(tokens))
	many.Sent = append(many.Sent, gateway.Sent{Answer: gateway.Answer{Status: 200, Size: 300_000, Spent: &gateway.Spent{}}, N: 5}) // a sum
	checkCosts(t, map[string]costCase{
		"openrouter: the reported costs":                {"openrouter", sentReport(withCosts(0.25), withCosts(0.5)), 0.75, false},
		"openrouter: a cost of 0 is one":                {"openrouter", sentReport(withCosts(0)), 0, false},
		"openrouter: a cost and no tokens":              {"openrouter", sentReport(whole(&gateway.Spent{Cost: usd(0.5)})), 0.5, false},
		"openrouter: tokens and no cost":                {"openrouter", sentReport(withCosts(0.25), whole(tokens)), 0.25 + priced, true},
		"home: tokens at the entry's price":             {"home", sentReport(whole(tokens), whole(tokens)), 2 * priced, true},
		"home: also when the server reports a cost":     {"home", sentReport(withCosts(0.25)), priced, true},
		"home: also when it reports 0":                  {"home", sentReport(withCosts(0)), priced, true},
		"free: what it would have cost":                 {"free", sentReport(withCosts(0)), priced, true},
		"bare: no price":                                {"bare", sentReport(whole(tokens), whole(nil)), 0, false},
		"a sum counts each of its requests":             {"home", many, priced + 0.3 + 5*longest, true},
		"nothing was asked":                             {"home", sentReport(), 0, false},
		"openrouter: a small request to confirm a 401":  {"openrouter", confirming(sentReport(withCosts(0.25)), 200, &gateway.Spent{Cost: usd(0.5)}), 0.75, false},
		"home: such a one with no figures":              {"home", confirming(sentReport(), 200, &gateway.Spent{}), 0.0005 + shortest, true},
		"home: such a one with no answer in time":       {"home", confirming(sentReport(), 0, nil), 0.0005 + shortest, true},
		"home: such a one that the server refused, too": {"home", confirming(sentReport(), 401, &gateway.Spent{}), 0, false},
	})
}

func confirming(r gateway.Report, status int, spent *gateway.Spent) gateway.Report {
	r.Confirms = []gateway.Small{{Status: status, Size: 500, Spent: spent, Confirms: true}}
	return r
}

func TestAServerThatReportsNothing(t *testing.T) {
	t.Parallel()
	none := &gateway.Spent{}
	big, cut, broke, ended := whole(none), whole(none), gateway.Answer{Size: 1000, Spent: none, Cut: true}, gateway.Answer{Size: 1000, Spent: none}
	big.Size, cut.Cut = 5_000_000, true
	failed := whole(none)
	failed.Failed = &gateway.Failure{}
	checkCosts(t, map[string]costCase{
		"home: a token for each byte, and the longest answer": {"home", sentReport(whole(none)), 0.001 + longest, true},
		"openrouter: the same":                                {"openrouter", sentReport(whole(none)), 0.001 + longest, true},
		"no figures at all":                                   {"home", sentReport(whole(nil)), 0.001 + longest, true},
		"home: a cost and no tokens":                          {"home", sentReport(whole(&gateway.Spent{Cost: usd(0)})), 0.001 + longest, true},
		"home: tokens of 0":                                   {"home", sentReport(whole(known(0, 0, 0, 0, nil))), 0.001 + longest, true},
		"no more than the context":                            {"home", sentReport(big), 0.1 + longest, true},
		"an answer that was cut":                              {"home", sentReport(cut), 0.001 + longest, true},
		"an error inside an answer":                           {"home", sentReport(failed), 0.001 + longest, true},
		"a connection that broke before a status":             {"home", sentReport(broke), 0.001 + longest, true},
		"a session that ended before one":                     {"home", sentReport(ended), 0.001 + longest, true},
		"beside answers with a cost":                          {"openrouter", sentReport(whole(&gateway.Spent{Cost: usd(0.5)}), whole(none)), 0.5 + 0.001 + longest, true},
	})

	// Such answers alone reach a cap, and the run stops before the next session.
	r := startWith(t, setup{nodes: twoNodes, script: spendScript, budget: caps(100000, 100, 200000, 100)})
	atPlaces(r, "home qwen", "home qwen")
	r.Setup.Config.Endpoints = setupAt().Config.Endpoints
	r.Setup.Config.Budget.PerRun.USD, r.Setup.Config.Budget.PerDay.USD = 0.03, 10
	f := newFake()
	f.reports["a"] = []gateway.Report{sentReport(whole(none))}
	r.Gateway = f
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusStopped || r.State.PendingGate != gungnir.GateBudgetCap || f.begun["b"] != 0 {
		t.Fatalf("Advance() = %+v, %v, gate %s; want a stop at budget-cap before b", out, err, r.State.PendingGate)
	}
	if u := r.State.Usage; !near(u.BilledUSD, 0.031) || !u.CostEstimated || !u.CostFromGateway {
		t.Errorf("the run's usage = %+v", u)
	}
	day := today(t, r)
	if !near(day.BilledUSD, 0.031) || day.CostFromGateway { // an older ygg would refuse the journal
		t.Errorf("the day's journal = %+v", day)
	}
	if text := ledgerText(t, r); !strings.Contains(text, `"ygg.usage.cost_estimated":true`) || strings.Contains(text, `:0.25`) {
		t.Errorf("the ledger does not mark the estimate, or holds the program's cost:\n%s", text)
	}
}

func TestAnErrorCostsNothing(t *testing.T) {
	t.Parallel()
	none := &gateway.Spent{}
	cases := map[string]costCase{}
	for _, at := range []string{"openrouter", "home"} {
		for _, status := range []int{302, 400, 401, 402, 429, 500, 503} {
			for _, cut := range []bool{false, true} {
				cases[fmt.Sprintf("%s: %d, cut %v", at, status, cut)] = costCase{at, sentReport(gateway.Answer{Status: status, Size: 1000, Spent: none, Cut: cut}), 0, false}
			}
		}
		refused := refusedReport("a field", "speed", 403) // the gateway's own, and one for which no connection was made
		refused.Cut = true
		cases[at+" refused"] = costCase{at, refused, 0, false}
	}
	cases["openrouter: unless the provider reports a cost"] = costCase{"openrouter",
		sentReport(gateway.Answer{Status: 503, Size: 1000, Spent: &gateway.Spent{Cost: usd(0.5)}}), 0.5, false}
	cases["home: a cost of an error, by its tokens"] = costCase{"home",
		sentReport(gateway.Answer{Status: 503, Size: 1000, Spent: known(1000, 0, 0, 0, usd(0.5))}), 0.001, true}
	checkCosts(t, cases)
}

func TestAGatewayThatDied(t *testing.T) {
	t.Parallel()
	const (
		program = 0.04 + 0.01 + 0.003 // of printed, at the entry's price
		open    = 0.001 + longest     // the request that no line tells of, as large as the largest of the session, or as a context
		first   = 0.1 + longest
	)
	few, lots := known(1000, 0, 0, 0, nil), known(90_000, 0, 0, 1000, nil)
	with := func(a gateway.Answer, change func(*gateway.Report)) gateway.Report {
		r := sentReport(a)
		change(&r)
		return r
	}
	gone := func(r *gateway.Report) { r.Gone = errors.New("made up") }
	checkCosts(t, map[string]costCase{
		"home: the program's tokens are more":                 {"home", with(whole(few), gone), program + open, true},
		"home: the reports are more":                          {"home", with(whole(lots), gone), 0.093 + open, true},
		"openrouter: the program's tokens are more":           {"openrouter", with(whole(&gateway.Spent{Cost: usd(0.01)}), gone), program + open, true},
		"openrouter: the reported costs are more":             {"openrouter", with(whole(&gateway.Spent{Cost: usd(0.5)}), gone), 0.5 + open, true},
		"nothing was reported":                                {"home", gateway.Report{Gone: errors.New("made up")}, program + first, true},
		"no report came":                                      {"home", with(whole(few), func(r *gateway.Report) { r.NoReport = true }), program + open, true},
		"the session went on after a restart":                 {"home", with(whole(few), func(r *gateway.Report) { r.Restarted = true }), program + open, true},
		"home: a small request to confirm a 401 comes on top": {"home", confirming(with(whole(few), gone), 200, &gateway.Spent{}), program + open + 0.0005 + shortest, true},
		"free": {"free", with(whole(few), gone), program + open, true},
		"bare": {"bare", with(whole(few), gone), 0, false},
	})
}

// A confirmation is of the model that it was sent for, which can be another one than that of the session whose report has it.
func TestAConfirmationOfAnotherModel(t *testing.T) {
	t.Parallel()
	s := setupAt()
	dear := homeModel()
	dear.As, dear.Price = "dear-q8", &schema.Price{Input: 10, Output: 30}
	s.Config.Endpoints["home"].Models["glimmer"] = dear
	st, _ := s.Step("home")
	for model, want := range map[string]float64{"dear-q8": 0.04, "qwen": 0.004} {
		rep := confirming(sentReport(), 200, known(1000, 0, 0, 1000, nil))
		rep.Confirms[0].Model = model
		if got := withCost(s, st, printed, rep); !near(got.CostUSD, want) {
			t.Errorf("%s: $%v, want $%v", model, got.CostUSD, want)
		}
	}
	// Two entries can have one name there, and nothing says which was asked: the dearer one counts, each time.
	twin := homeModel()
	twin.As = "dear-q8"
	for _, name := range []string{"a", "h", "z"} {
		s.Config.Endpoints["home"].Models[name] = twin
	}
	rep := confirming(sentReport(), 200, known(1000, 0, 0, 1000, nil))
	rep.Confirms[0].Model = "dear-q8"
	for range 20 {
		if got := withCost(s, st, printed, rep); !near(got.CostUSD, 0.04) {
			t.Fatalf("two entries of one name: $%v, want $0.04", got.CostUSD)
		}
	}
}

// The caps in tokens are the only ones at a server that is not paid, so what the gateway reported counts there when it is
// more than the program says, as after a program that ended with no usage.
func TestTheTokensOfASession(t *testing.T) {
	t.Parallel()
	s := setupAt()
	u := gungnir.Usage{InTok: 100, CacheTok: 5, OutTok: 10, Turns: 3}
	rep := sentReport(whole(known(1000, 400, 100, 20, nil)), whole(nil), whole(known(500, 0, 0, 30, nil)))
	for name, c := range map[string]struct {
		at          string
		u           gungnir.Usage
		in, out, ca int64
	}{
		"the reports are more":     {"free", u, 1100, 50, 400},
		"with a price":             {"home", u, 1100, 50, 400},
		"openrouter":               {"openrouter", u, 1100, 50, 400},
		"the program said nothing": {"free", gungnir.Usage{}, 1100, 50, 400},
		"the program says more":    {"free", printed, printed.InTok, printed.OutTok, printed.CacheTok},
	} {
		st, _ := s.Step(c.at)
		if got := withCost(s, st, c.u, rep); got.InTok != c.in || got.OutTok != c.out || got.CacheTok != c.ca || got.Turns != c.u.Turns {
			t.Errorf("%s: %+v", name, got)
		}
	}
	claude := run.Step{Name: "c", Endpoint: schema.EndpointClaude, Choice: schema.Choice{Agent: "claude-code", Model: "sonnet"}}
	if got := withCost(s, claude, u, rep); got != u {
		t.Errorf("claude: %+v, want what the program said", got)
	}
}

// The estimate for a request that nobody saw is said where a person looks: in the ledger, on the terminal and at the cap.
func TestTheEstimateForAnOpenRequestIsSaid(t *testing.T) {
	t.Parallel()
	r := startWith(t, setup{nodes: twoNodes, script: spendScript, budget: caps(100000, 100, 200000, 100)})
	atPlaces(r, "home qwen", "home qwen")
	r.Setup.Config.Endpoints = setupAt().Config.Endpoints
	r.Setup.Config.Budget.PerRun.USD, r.Setup.Config.Budget.PerDay.USD = 0.03, 10
	var said []string
	r.Say = func(line string) { said = append(said, line) }
	f := newFake()
	rep := sentReport(whole(known(1000, 0, 0, 0, nil)))
	rep.Restarted = true
	f.reports["a"] = []gateway.Report{rep}
	r.Gateway = f
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusStopped || r.State.PendingGate != gungnir.GateBudgetCap {
		t.Fatalf("Advance() = %+v, %v; want a stop at budget-cap", out, err)
	}
	const line = "the gateway of endpoints.home ended while the session a ran, or gave no report. A request may have been open then, and ygg counts $0.0310 for it, which is nearly always too much"
	if n := strings.Count(ledgerText(t, r), line); n != 1 {
		t.Errorf("the ledger says it %d times:\n%s", n, ledgerText(t, r))
	}
	if n := strings.Count(strings.Join(said, "\n"), line); n != 1 {
		t.Errorf("the terminal says it %d times: %q", n, said)
	}
	page := pendingPage(t, r)
	if !strings.Contains(page, "the per-run cap is reached: $") || !strings.Contains(page, "This run counted $0.0310 for requests that may have been open when a gateway ended. That is an estimate, nearly always too high") {
		t.Errorf("the page of the cap does not say how much is such an estimate:\n%s", page)
	}
	if r = reopen(t, r); !near(r.State.UnseenUSD, 0.031) {
		t.Errorf("run.json has $%v", r.State.UnseenUSD)
	}
}

// At a server that is not paid no cap counts dollars, so the line names none.
func TestAnOpenRequestAtAServerThatIsNotPaid(t *testing.T) {
	t.Parallel()
	r, f := smallRun(t, "a", "free qwen")
	r.Setup.Config.Endpoints = setupAt().Config.Endpoints
	r.Setup.Config.Budget.PerRun.USD, r.Setup.Config.Budget.PerDay.USD = 10, 10
	rep := sentReport(whole(known(1000, 0, 0, 0, nil)))
	rep.Restarted = true
	f.reports["a"] = []gateway.Report{rep}
	if out, err := Advance(t.Context(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	const line = "endpoints.free ended while the session a ran, or gave no report. A request may have been open then. Nothing is billed for it there\""
	if text := ledgerText(t, r); strings.Count(text, line) != 1 || r.State.UnseenUSD != 0 {
		t.Errorf("$%v kept; the ledger does not say it once, with no dollars:\n%s", r.State.UnseenUSD, text)
	}
}

func pendingPage(t *testing.T, r *run.Run) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.Dir, "gates", fmt.Sprintf("%s-%d.md", r.State.Pending, r.State.Attempts[r.State.Pending])))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
