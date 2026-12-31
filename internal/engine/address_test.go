package engine

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// Each line of a session names its endpoint, and none holds the address: not even when what the server said held it, and
// so what the session failed with. The names here are made up.
func TestNoLineHoldsAnAddress(t *testing.T) {
	t.Parallel()
	nodes := "  - { id: a, kind: agent, role: planner, prompt: p.md, repo: repos/app, input: [rejection], output: ygg.implement/v1 }\n" +
		"  - { id: b, kind: agent, role: planner, prompt: p.md, repo: repos/app, input: [rejection], output: ygg.implement/v1 }\n"
	good := "    - result: { status: ok, usage: { in: 10, out: 1, turns: 1 }, output: '{\"summary\": \"done\"}' }\n"
	r := startWith(t, setup{nodes: nodes, hooks: hooks(&waits{}),
		script: "steps:\n  a:\n" + good + good + // the first two are not reached: the sessions fail
			"    - result: { status: ok, usage: { in: 10, out: 1, turns: 1 }, output: 'no answer' }\n" + good + "  b:\n" + good})
	r.Setup.Config.Endpoints = map[string]schema.Endpoint{"home": {URL: "http://gpubox.example:18080/v1", Models: map[string]schema.EndpointModel{"qwen": homeModel()}}}
	said := []string{"no route to GPUBOX.example", "http://gpubox.example:18080/v1/chat/completions from gpubox.example:18080"}
	tries := 0
	for i := range r.Setup.Steps {
		st := &r.Setup.Steps[i]
		if st.Name != "a" {
			continue
		}
		st.Choice.Model, st.Endpoint, st.Place.Model = "qwen", "home", "qwen-q4"
		r.Setup.Agents["a"] = wrapped{r.Setup.Agents["a"], func(ctx context.Context, task gungnir.Task, a gungnir.Agent) (gungnir.Result, error) {
			tries++
			switch tries {
			case 1:
				return gungnir.Result{}, &gungnir.SessionError{Kind: gungnir.FailureTransient, Err: errors.New(said[0])}
			case 2:
				return gungnir.Result{Status: gungnir.StatusFailed, Failure: gungnir.FailureTransient, Summary: said[1]}, nil
			}
			return a.Run(ctx, task)
		}}
	}
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	text := ledgerText(t, r)
	holds := func(s string) bool {
		s = strings.ToLower(s)
		return strings.Contains(s, "gpubox") || strings.Contains(s, "18080") || strings.Contains(s, "://")
	}
	if !holds(said[0]) || !holds(said[1]) {
		t.Fatal("the test planted no address")
	}
	if holds(text) {
		t.Errorf("the ledger holds the address:\n%s", text)
	}
	for _, want := range []string{"no route to [the address of home]", "[the address of home]/chat/completions from [the address of home]"} {
		if n := strings.Count(text, want); n != 2 { // the failure and the line of the retry
			t.Errorf("the ledger holds %q %d times, want 2:\n%s", want, n, text)
		}
	}
	seen := map[gungnir.EventName]int{}
	for line := range strings.SplitSeq(strings.TrimSpace(text), "\n") {
		var e gungnir.Event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatal(err)
		}
		switch {
		case e.Adapter == "":
		case e.Node == "a":
			seen[e.Name]++
			if e.Model != "qwen" || e.Endpoint != "home" || e.EndpointModel != "qwen-q4" || e.Paid == nil || *e.Paid {
				t.Errorf("a line of a session at home does not say so: %s", line)
			}
		case e.Endpoint != "" || e.EndpointModel != "" || e.Paid != nil:
			t.Errorf("a line of a session with no endpoint names one: %s", line)
		}
	}
	for _, name := range []gungnir.EventName{gungnir.EventNodeStarted, gungnir.EventNodeFailed, gungnir.EventNodeFinished, gungnir.EventOutputRefused, gungnir.EventOutputRepaired} {
		if seen[name] == 0 {
			t.Errorf("no line %s of the session: %v", name, seen)
		}
	}
}

// Which words of a failure are an address: the url, the host with its port, and the host alone where it is a word of its
// own and not this machine, which many texts name.
func TestWithoutAddress(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ url, say, want string }{
		{"http://gpu:8080/v1", "http://gpu:8080/v1/models, http://gpu:8080/, gpu:8080, GPU and gpubox", "[x]/models, [x]/, [x], [x] and gpubox"},
		{"http://192.0.2.7:8080", "dial 192.0.2.7:8080: refused by 192.0.2.7", "dial [x]: refused by [x]"},
		{"http://127.0.0.1:8080/v1", "127.0.0.1:8080, while the test listens on 127.0.0.1:3000", "[x], while the test listens on 127.0.0.1:3000"},
		{"https://models.example/v1", "models.example and models", "[x] and models"},
		{"http://[2001:db8::7]:8080/v1", "[2001:db8::7]:8080 and 2001:db8::7", "[x] and [x]"},
	} {
		s := &run.Setup{Config: &schema.Factory{Endpoints: map[string]schema.Endpoint{"home": {URL: c.url}}}}
		want := strings.ReplaceAll(c.want, "[x]", "[the address of home]")
		res, err := withoutAddress(s, run.Step{Endpoint: "home"}, gungnir.Result{Status: gungnir.StatusFailed, Summary: c.say}, nil)
		if res.Summary != want || err != nil {
			t.Errorf("%s: %q, %v; want %q", c.url, res.Summary, err, want)
		}
		cause := &gungnir.SessionError{Kind: gungnir.FailureInfra, Usage: gungnir.Usage{Turns: 3}, Err: errors.New(c.say)}
		_, err = withoutAddress(s, run.Step{Endpoint: "home"}, gungnir.Result{}, cause)
		var se *gungnir.SessionError
		if !errors.As(err, &se) || se.Kind != gungnir.FailureInfra || se.Usage.Turns != 3 || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: the error %v; want its kind, its usage and %q", c.url, err, want)
		}
		if res, _ := withoutAddress(s, run.Step{Endpoint: "home"}, gungnir.Result{Status: gungnir.StatusOK, Summary: c.say}, nil); res.Summary != c.say {
			t.Errorf("%s: the words of a session that succeeded changed: %q", c.url, res.Summary)
		}
		if res, _ := withoutAddress(s, run.Step{}, gungnir.Result{Status: gungnir.StatusFailed, Summary: c.say}, nil); res.Summary != c.say {
			t.Errorf("%s: the words of a session with no endpoint changed: %q", c.url, res.Summary)
		}
	}
}
