package engine

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/run"
)

// smallLines are the lines of the small requests in the ledger of r, in their order.
func smallLines(t *testing.T, r *run.Run) []gungnir.Event {
	t.Helper()
	var out []gungnir.Event
	for _, line := range strings.Split(strings.TrimSpace(ledgerText(t, r)), "\n") {
		var e gungnir.Event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatal(err)
		}
		if e.Name == gungnir.EventSmallRequest {
			out = append(out, e)
		}
	}
	return out
}

// Each small request has a line with what it asked for, what it used and how it ended, and together with the lines of the
// sessions they are what run.json counts.
func TestASmallRequestHasALine(t *testing.T) {
	t.Parallel()
	r, f := smallRun(t, "abc", "openrouter qwen high", "home qwen", "home qwen")
	r.Setup.Config.Endpoints = setupAt().Config.Endpoints
	r.Setup.Config.Budget.PerRun.USD, r.Setup.Config.Budget.PerDay.USD = 10, 10
	f.small = func(_ context.Context, step string) (*gateway.Small, error) {
		if step == "a" {
			return &gateway.Small{Passed: true, Status: 200, Size: 500, Spent: known(30, 10, 0, 16, usd(0.5))}, nil
		}
		return &gateway.Small{Passed: true, Status: 200, Size: 500, Spent: known(1000, 0, 0, 1000, nil), Lost: 1}, nil
	}
	for _, step := range []string{"a", "b", "c"} {
		f.reports[step] = []gateway.Report{sentReport()}
	}
	if out, err := Advance(t.Context(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	got := map[string]gungnir.Event{}
	for _, e := range smallLines(t, r) {
		got[e.Endpoint] = e
	}
	if len(got) != 2 || len(smallLines(t, r)) != 2 {
		t.Fatalf("the lines are %+v, want one at each endpoint", smallLines(t, r))
	}
	a, b := got["openrouter"], got["home"]
	if a.Adapter != "opencode" || a.Model != "qwen" || a.EndpointModel != "sent-qwen" || a.Paid == nil || !*a.Paid || a.Effort != "high" || a.Result != "passed" ||
		a.InputTokens != 20 || a.CacheReadTokens != 10 || a.OutputTokens != 16 || !near(a.CostUSD, 0.5) || a.CostEstimated {
		t.Errorf("the line of openrouter is %+v", a)
	}
	if b.Effort != "" || b.InputTokens != 1000 || b.OutputTokens != 1000 || !near(b.CostUSD, 0.004+0.001024+shortest) || !b.CostEstimated {
		t.Errorf("the line of home is %+v", b)
	}
	var in, out int64
	var cost float64
	for _, line := range strings.Split(strings.TrimSpace(ledgerText(t, r)), "\n") {
		var e gungnir.Event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatal(err)
		}
		if e.Name == gungnir.EventSmallRequest || e.Name == gungnir.EventNodeFinished {
			in, out, cost = in+e.InputTokens, out+e.OutputTokens, cost+e.CostUSD
		}
	}
	if u := r.State.Usage; u.InTok != in || u.OutTok != out || !near(u.CostUSD, cost) {
		t.Errorf("run.json has %+v, and the lines %d in, %d out and $%v", u, in, out, cost)
	}
	// The bill of openrouter is exact in the day's journal too, beside the estimate at home.
	if u := today(t, r); !near(u.BilledUSD, cost) {
		t.Errorf("the day has %+v, want $%v billed", u, cost)
	}
}

func TestHowASmallRequestEndedIsInItsLine(t *testing.T) {
	t.Parallel()
	code := func(n int) *gateway.Failure { return &gateway.Failure{Code: &n} }
	for name, c := range map[string]struct {
		a    gateway.Small
		err  error
		want string // "" is no line
	}{
		"passed":                     {gateway.Small{Passed: true, Status: 200}, nil, "passed"},
		"signed":                     {gateway.Small{Passed: true, Status: 200, Signed: true}, nil, "signed_reasoning"},
		"a status":                   {gateway.Small{Status: 503, Size: 5}, nil, "503"},
		"a code inside a 200":        {gateway.Small{Status: 200, Failed: code(429)}, nil, "429"},
		"a code that is no status":   {gateway.Small{Status: 200, Failed: code(1302)}, nil, "error"},
		"an error with no code":      {gateway.Small{Status: 200, Failed: &gateway.Failure{}}, nil, "error"},
		"half an answer":             {gateway.Small{Status: 200}, nil, "not_whole"},
		"none":                       {gateway.Small{Size: 5}, nil, "no_answer"},
		"refused":                    {gateway.Small{Refused: "a model's name"}, nil, "refused"},
		"a gateway that ended":       {gateway.Small{Lost: 2}, errors.New("made up"), "no_answer"},
		"a gateway that never asked": {gateway.Small{}, errors.New("made up"), ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, f := smallRun(t, "a", "rack qwen")
			f.small = func(context.Context, string) (*gateway.Small, error) { return &c.a, c.err }
			if _, err := Advance(t.Context(), r); err != nil {
				t.Fatal(err)
			}
			got := smallLines(t, r)
			if c.want == "" && len(got) == 0 {
				return
			}
			if len(got) != 1 || got[0].Result != c.want {
				t.Errorf("the lines are %+v, want one that ended with %q", got, c.want)
			}
		})
	}
}

// claude does not say what a small request used, so only the gateway's end shows that one was asked there.
func TestASmallRequestToClaudeWhoseGatewayEndedHasALine(t *testing.T) {
	t.Parallel()
	r, f := smallRun(t, "a", "claude sonnet")
	r.Setup.Steps[0].Choice.Agent = "claude-code"
	f.small = func(context.Context, string) (*gateway.Small, error) {
		return &gateway.Small{Lost: 1}, errors.New("made up")
	}
	_, _ = Advance(t.Context(), r)
	if got := smallLines(t, r); len(got) != 1 || got[0].Endpoint != "claude" || got[0].Result != "no_answer" {
		t.Errorf("the lines are %+v, want one at claude that had no answer", got)
	}
}

// A small request that was asked again is one line: what all its tries used, and how the last one that came to something
// ended.
func TestTheTriesOfASmallRequestAreOneLine(t *testing.T) {
	t.Parallel()
	spent := func(status int) *gateway.Small {
		return &gateway.Small{Status: status, Passed: status == 200, Size: 5, Spent: known(10, 0, 0, 1, nil)}
	}
	for name, c := range map[string]struct {
		second func() (*gateway.Small, error)
		want   string
		in     int64
	}{
		"then it passes":      {func() (*gateway.Small, error) { return spent(200), nil }, "passed", 20},
		"then nothing at all": {func() (*gateway.Small, error) { return nil, context.Canceled }, "503", 10},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, f := smallRun(t, "a", "home qwen")
			r.Setup.Config.Endpoints = setupAt().Config.Endpoints
			r.Setup.Config.Budget.PerRun.USD, r.Setup.Config.Budget.PerDay.USD = 10, 10
			r.Setup.Sleep = func(context.Context, time.Duration) error { return nil }
			tries := 0
			f.small = func(context.Context, string) (*gateway.Small, error) {
				if tries++; tries == 1 {
					return spent(503), nil
				}
				return c.second()
			}
			_, _ = Advance(t.Context(), r)
			got := smallLines(t, r)
			if tries != 2 || len(got) != 1 || got[0].Result != c.want || got[0].InputTokens != c.in {
				t.Errorf("%d tries, and the lines %+v; want one with %d tokens in that ended with %q", tries, got, c.in, c.want)
			}
		})
	}
}

// What a provider reported is no estimate because of another cost beside it that nobody billed (ruling 89).
func TestTheBilledPartIsMarkedByItself(t *testing.T) {
	t.Parallel()
	s := setupAt()
	at := func(endpoint string) run.Step {
		return run.Step{Endpoint: endpoint, Choice: schema.Choice{Agent: "opencode", Model: "qwen"}}
	}
	exact := withCost(s, at("openrouter"), gungnir.Usage{}, sentReport(gateway.Answer{Status: 200, Size: 5, Spent: &gateway.Spent{Cost: usd(0.25)}}))
	guess := withCost(s, at("home"), gungnir.Usage{}, sentReport(gateway.Answer{Status: 200, Size: 5, Spent: &gateway.Spent{}}))
	claude := withCost(s, at("claude"), gungnir.Usage{CostUSD: 4, CostEstimated: true}, gateway.Report{})
	byUse := &run.Setup{Config: &schema.Factory{Endpoints: map[string]schema.Endpoint{"claude": {Paid: true}}}}
	if u := withCost(byUse, at("claude"), gungnir.Usage{CostUSD: 4, CostEstimated: true}, gateway.Report{}); !near(u.BilledUSD, 4) || !u.BilledEstimated {
		t.Errorf("claude that is paid by use, with the program's estimate: %+v", u)
	}
	if exact.BilledEstimated || !guess.BilledEstimated || claude.BilledEstimated {
		t.Errorf("the marks of the billed part: %v at openrouter, %v at a paid server with no figures, %v at claude", exact.BilledEstimated, guess.BilledEstimated, claude.BilledEstimated)
	}
	if u := exact.Add(claude); !u.CostEstimated || u.BilledEstimated {
		t.Errorf("beside a subscription's session: %+v", u)
	}
}

// A small request that was open when another one failed, or when the run was interrupted, has a word of its own: nothing is
// known of its server.
func TestASmallRequestThatWasGivenUp(t *testing.T) {
	t.Parallel()
	for name, interrupted := range map[string]bool{"another failed": false, "an interrupt": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, f := smallRun(t, "ab", "home qwen", "rack qwen")
			r.Setup.Config.Endpoints = setupAt().Config.Endpoints
			r.Setup.Config.Endpoints["rack"] = schema.Endpoint{}
			r.Setup.Config.Budget.PerRun.USD, r.Setup.Config.Budget.PerDay.USD = 10, 10
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			open := make(chan struct{})
			f.small = func(ctx context.Context, step string) (*gateway.Small, error) {
				if step == "a" {
					close(open)
					<-ctx.Done()
					return &gateway.Small{Lost: 1}, ctx.Err() // as the gateway gives it
				}
				<-open
				if interrupted {
					cancel()
					return nil, context.Canceled // it still waited for its turn
				}
				return &gateway.Small{Status: 404, Size: 5}, nil
			}
			_, _ = Advance(ctx, r)
			got := map[string]string{}
			for _, e := range smallLines(t, r) {
				got[e.Endpoint] = e.Result
			}
			want := map[string]string{"home": "given_up"}
			if !interrupted {
				want["rack"] = "404"
			}
			if !maps.Equal(got, want) {
				t.Errorf("the lines ended with %v, want %v", got, want)
			}
			if !near(r.State.Usage.BilledUSD, 0.001024+shortest) {
				t.Errorf("$%v billed for the one that may have been sent", r.State.Usage.BilledUSD)
			}
		})
	}
}

// The ygg of before reads the day's file strictly, and one line with a key that it does not know takes the whole day from it
// (ruling 91). These are the keys that it knows.
func TestTheOlderYggReadsTheDaysFile(t *testing.T) {
	t.Parallel()
	r, f := smallRun(t, "a", "home qwen")
	r.Setup.Config.Endpoints = setupAt().Config.Endpoints
	r.Setup.Config.Budget.PerRun.USD, r.Setup.Config.Budget.PerDay.USD = 10, 10
	f.small = func(context.Context, string) (*gateway.Small, error) {
		return &gateway.Small{Passed: true, Status: 200, Size: 500, Spent: &gateway.Spent{}}, nil
	}
	f.reports["a"] = []gateway.Report{sentReport(whole(&gateway.Spent{}))}
	if _, err := Advance(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	if u := r.State.Usage; !u.BilledEstimated || !u.CostFromGateway {
		t.Fatalf("run.json has %+v, want both marks there", u)
	}
	data, err := os.ReadFile(r.Setup.Journal.File(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("%d entries, want the small request and the session:\n%s", len(lines), data)
	}
	entry := []string{"time", "run", "project", "node", "usage"}
	usage := []string{"in_tok", "out_tok", "cache_tok", "turns", "compactions", "cost_usd", "cost_estimated", "billed_usd"}
	for _, line := range lines {
		var e map[string]json.RawMessage
		var u map[string]any
		if err := errors.Join(json.Unmarshal([]byte(line), &e), json.Unmarshal(e["usage"], &u)); err != nil {
			t.Fatal(err)
		}
		for k := range e {
			if !slices.Contains(entry, k) {
				t.Errorf("an entry has the key %q: %s", k, line)
			}
		}
		for k := range u {
			if !slices.Contains(usage, k) {
				t.Errorf("the usage of an entry has the key %q: %s", k, line)
			}
		}
		if u["cost_estimated"] != true || u["billed_usd"] == nil {
			t.Errorf("no estimate that was billed: %s", line)
		}
	}
}
