package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ouroboric-dev/gungnir/agent"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/run"
)

// smallRun is a run of a node for each letter of nodes. The steps are at the places, "" for one that asks no model.
func smallRun(t *testing.T, nodes string, places ...string) (*run.Run, *fakeGateway) {
	t.Helper()
	var all, script string
	for _, n := range nodes {
		all += strings.Replace(oneNode, "id: a", "id: "+string(n), 1)
		script += "  " + string(n) + ":\n" + goodStep + goodStep // the second is of a resume
	}
	r := startWith(t, setup{nodes: all, script: "steps:\n" + script})
	r.Setup.Sleep = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	f := newFake()
	r.Gateway = f
	atPlaces(r, places...)
	return r, f
}

// atPlaces gives each step its place, as "endpoint model effort agent", where opencode is the usual agent.
func atPlaces(r *run.Run, places ...string) {
	for i, p := range places {
		if w := strings.Fields(p); len(w) > 0 {
			st := &r.Setup.Steps[i]
			st.Endpoint, st.Choice.Agent, st.Choice.Model, st.Place = w[0], "opencode", w[1], agent.Place{Model: "sent-" + w[1]}
			if len(w) > 2 {
				st.Place.Effort = w[2]
			}
			if len(w) > 3 {
				st.Choice.Agent = w[3]
			}
		}
	}
}

func TestTheSmallRequests(t *testing.T) {
	t.Parallel()
	r, f := smallRun(t, "abcdefgh", "home qwen high", "rack qwen high", "", "home qwen high", "home qwen low", "home glimmer", "rack qwen high", "rack qwen high pi")
	var mu sync.Mutex
	var asked []string
	live, both := map[string]int{}, make(chan struct{})
	watch := func(f *fakeGateway) {
		f.small = func(_ context.Context, step string) (*gateway.Small, error) {
			st, _ := r.Setup.Step(step)
			mu.Lock()
			asked = append(asked, step)
			if live[st.Endpoint]++; live[st.Endpoint] > 1 {
				t.Errorf("two small requests at %s at once", st.Endpoint)
			}
			if len(asked) == 2 {
				close(both) // the endpoints are asked side by side: the first request of each waits for the other's
			}
			mu.Unlock()
			if len(f.begun) > 0 {
				t.Error("a session began before the small requests were over")
			}
			select {
			case <-both:
			case <-time.After(10 * time.Second):
				t.Error("the endpoints are not asked side by side")
			}
			mu.Lock()
			live[st.Endpoint]--
			mu.Unlock()
			return &gateway.Small{Passed: true, Status: 200}, nil
		}
	}
	watch(f)
	if out, err := Advance(t.Context(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	slices.Sort(asked)
	if got := strings.Join(asked, ""); got != "abefh" {
		t.Errorf("asked for the steps %q, want one for each model, place, effort and program", got)
	}

	// A resume asks for the steps that are left alone.
	r, f = smallRun(t, "abc", "home qwen", "rack qwen", "rack glimmer")
	r.State.Position = 1
	asked, both = nil, make(chan struct{})
	close(both)
	f.small = func(_ context.Context, step string) (*gateway.Small, error) {
		asked = append(asked, step)
		return &gateway.Small{Passed: true, Status: 200}, nil
	}
	if _, err := Advance(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(asked, ""); got != "bc" {
		t.Errorf("a run that goes on asked for %q, want bc", got)
	}
}

func TestHowASmallRequestFails(t *testing.T) {
	t.Parallel()
	code := func(n int) *gateway.Failure { return &gateway.Failure{Code: &n} }
	const later = "Such a fault can pass by itself: try again later."
	for name, c := range map[string]struct {
		a      gateway.Small
		err    error
		status run.Status
		says   []string
		noHint bool
	}{
		"402":                 {gateway.Small{Status: 402}, nil, run.StatusPaused, []string{"it answered 402: the credit is used up"}, false},
		"429":                 {gateway.Small{Status: 429}, nil, run.StatusPaused, []string{"it answered 429, also after five minutes"}, false},
		"429 inside a 200":    {gateway.Small{Status: 200, Failed: code(429)}, nil, run.StatusPaused, []string{"its answer holds the error 429"}, false},
		"401":                 {gateway.Small{Status: 401}, nil, run.StatusFailed, []string{"it answered 401", "The config names none: give one in endpoints.rack.credential"}, false},
		"400":                 {gateway.Small{Status: 400}, nil, run.StatusFailed, []string{"it answered 400. It may not take the effort: change roles.planner.reasoning in "}, false},
		"500":                 {gateway.Small{Status: 500}, nil, run.StatusFailed, []string{"it answered 500, at the last of 4 tries. It may not take the effort"}, false},
		"404":                 {gateway.Small{Status: 404}, nil, run.StatusFailed, []string{"it answered 404", "endpoints.rack.models.qwen.as"}, false},
		"403":                 {gateway.Small{Status: 403}, nil, run.StatusFailed, []string{"it answered 403. This is"}, false},
		"529":                 {gateway.Small{Status: 529}, nil, run.StatusFailed, []string{"it answered 529, at the last of 4 tries. " + later}, false},
		"502 inside a 200":    {gateway.Small{Status: 200, Failed: code(502)}, nil, run.StatusFailed, []string{"its answer holds the error 502, at the last of 4 tries. " + later}, false},
		"an error, no code":   {gateway.Small{Status: 200, Failed: &gateway.Failure{}}, nil, run.StatusFailed, []string{"its answer holds an error with no code, at the last of 4 tries. " + later}, false},
		"504":                 {gateway.Small{Status: 504}, nil, run.StatusFailed, []string{"it answered 504, at the last of 4 tries. " + later}, false},
		"half an answer":      {gateway.Small{Status: 200}, nil, run.StatusFailed, []string{"it answered 200, and not with one whole answer, at the last of 4 tries. The url of endpoints.rack may be wrong: look whether it is that of a server which speaks openai."}, false},
		"a refused name":      {gateway.Small{Refused: "a model's name that lets the provider choose"}, nil, run.StatusFailed, []string{"the gateway sent nothing, since it refuses a model's name that lets the provider choose"}, false},
		"the gateway is lost": {gateway.Small{}, lostGateway{}, run.StatusFailed, []string{"the gateway ended 4 times in 10 minutes"}, true},
		"the gateway is mute": {gateway.Small{}, errors.New("the gateway did not answer"), run.StatusFailed, []string{"the gateway did not answer. This is a fault of the factory, and no attempt was spent."}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, f := smallRun(t, "ab", "rack qwen high", "rack qwen high")
			f.small = func(context.Context, string) (*gateway.Small, error) { return &c.a, c.err }
			out, err := Advance(t.Context(), r)
			if err != nil || out.Status != c.status || len(f.begun) != 0 {
				t.Fatalf("Advance() = %+v, %v after %d sessions; want %s before the first", out, err, len(f.begun), c.status)
			}
			msg := fmt.Sprint(out.Err)
			if c.status == run.StatusPaused {
				msg = r.State.Paused.Reason
			}
			if c.err == nil {
				c.says = append(c.says, "endpoints.rack", "the model qwen", "the effort high", "steps: a, b")
			}
			for _, want := range c.says {
				if !strings.Contains(msg, want) {
					t.Errorf("the message lacks %q: %s", want, msg)
				}
			}
			if c.a.Status == 200 && c.a.Failed == nil && strings.Contains(msg, "again later") {
				t.Errorf("the message says to wait: %s", msg)
			}
			if strings.Contains(msg, "sent-qwen") {
				t.Errorf("the message holds the endpoint's own name of the model: %s", msg)
			}
			if c.status == run.StatusFailed && (NoResumeHint(out.Err) != c.noHint || c.err == nil && !strings.Contains(msg, "no attempt was spent")) {
				t.Errorf("the hint to resume, or that no attempt was spent, is wrong: %s", msg)
			}
			// The next ygg asks again.
			r = reopen(t, r)
			atPlaces(r, "rack qwen high", "rack qwen high")
			f = newFake()
			r.Gateway = f
			if out, err := Advance(t.Context(), r); err != nil || out.Status != run.StatusDone || len(f.begun) != 2 {
				t.Errorf("the resume: %+v, %v, %d sessions", out, err, len(f.begun))
			}
		})
	}
	t.Run("one endpoint ends the wait for the others", func(t *testing.T) {
		t.Parallel()
		r, f := smallRun(t, "ab", "home qwen", "rack qwen")
		waits := make(chan struct{})
		f.small = func(ctx context.Context, step string) (*gateway.Small, error) {
			if step == "a" {
				close(waits)
				<-ctx.Done()
				return nil, ctx.Err()
			}
			<-waits
			return &gateway.Small{Status: 404}, nil
		}
		if out, err := Advance(t.Context(), r); err != nil || out.Status != run.StatusFailed || !strings.Contains(fmt.Sprint(out.Err), "endpoints.rack") {
			t.Errorf("Advance() = %+v, %v", out, err)
		}
	})
	t.Run("the credential", func(t *testing.T) {
		t.Parallel()
		r, _ := smallRun(t, "a")
		r.Setup.Config.Endpoints = map[string]schema.Endpoint{"home": {Credential: &schema.CredentialSource{Env: "HOME_TOKEN"}}, "rack": {Credential: &schema.CredentialSource{Command: []string{"made-up", "secret-name"}}}}
		for at, want := range map[string]string{"home": "in the variable HOME_TOKEN", "rack": "the command of endpoints.rack.credential"} {
			if got := credentialOf(r, at); !strings.Contains(got, want) || strings.Contains(got, "secret-name") {
				t.Errorf("credentialOf(%s) = %q", at, got)
			}
		}
	})
}

func TestAModelThatIsNotLoaded(t *testing.T) {
	t.Parallel()
	for status, says := range map[int]string{0: "no answer came", 503: "it answered 503"} {
		r, f := smallRun(t, "a", "rack qwen")
		f.small = func(context.Context, string) (*gateway.Small, error) { return &gateway.Small{Status: status}, nil }
		out, err := Advance(t.Context(), r)
		if msg := fmt.Sprint(out.Err); err != nil || out.Status != run.StatusFailed || !strings.Contains(msg, says) || !strings.Contains(msg, "It may also not load a model by a request") ||
			!strings.Contains(msg, "load the model first") || !strings.Contains(msg, "with no effort") {
			t.Errorf("%d: Advance() = %+v, %v", status, out, err)
		}
	}
}

func TestAnInterruptEndsASmallRequest(t *testing.T) {
	t.Parallel()
	r, f := smallRun(t, "ab", "home qwen", "rack qwen")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f.small = func(ctx context.Context, step string) (*gateway.Small, error) {
		if step == "a" {
			cancel()
		}
		<-ctx.Done()
		return nil, fmt.Errorf("waiting for the small request: %w", ctx.Err())
	}
	out, err := Advance(ctx, r)
	if msg := fmt.Sprint(out.Err, err); strings.Contains(msg, "fault of the factory") || !strings.Contains(msg, "context canceled") || len(f.begun) != 0 {
		t.Errorf("Advance() = %+v, %v; want the interrupt", out, err)
	}
}

// A fault that can pass is asked again as a session is, at claude as at each other endpoint, and each try is counted.
func TestASmallRequestIsAskedAgain(t *testing.T) {
	t.Parallel()
	answer := func(status int) gateway.Small { return gateway.Small{Status: status} }
	inside := func(code int) gateway.Small {
		return gateway.Small{Status: 200, Failed: &gateway.Failure{Code: &code}}
	}
	passed := gateway.Small{Status: 200, Passed: true}
	for name, c := range map[string]struct {
		answers []gateway.Small // the last one stays
		tries   int
		says    string // "" for a request that passes
	}{
		"529, then well":              {[]gateway.Small{answer(529), passed}, 2, ""},
		"no connection, then well":    {[]gateway.Small{answer(0), answer(0), answer(0), passed}, 4, ""},
		"cut in its answer":           {[]gateway.Small{answer(200), passed}, 2, ""},
		"500 inside its answer":       {[]gateway.Small{inside(500), passed}, 2, ""},
		"an error inside, no code":    {[]gateway.Small{{Status: 200, Failed: &gateway.Failure{}}, passed}, 2, ""},
		"529 for ever":                {[]gateway.Small{answer(529)}, 4, "it answered 529, at the last of 4 tries"},
		"502, then a wrong name":      {[]gateway.Small{answer(502), answer(404)}, 2, "it answered 404, at the last of 2 tries"},
		"400":                         {[]gateway.Small{answer(400)}, 1, "it answered 400."},
		"404 inside its answer":       {[]gateway.Small{inside(404)}, 1, "holds the error 404."},
		"a refused name":              {[]gateway.Small{{Refused: "made up"}}, 1, "since it refuses made up"},
		"signed reasoning, not whole": {[]gateway.Small{{Status: 200, Signed: true}}, 1, "signed reasoning"},
	} {
		for _, at := range []string{"claude sonnet  claude-code", "home qwen"} {
			r, f := smallRun(t, "a", at)
			r.Setup.Config.Endpoints = setupAt().Config.Endpoints
			var w []time.Duration
			r.Setup.Sleep = func(_ context.Context, d time.Duration) error { w = append(w, d); return nil }
			var said []string
			r.Say = func(line string) { said = append(said, line) }
			tries := 0
			f.small = func(context.Context, string) (*gateway.Small, error) {
				tries++
				a := c.answers[min(tries, len(c.answers))-1]
				a.Size, a.Spent = 5, known(10, 0, 0, 0, nil)
				return &a, nil
			}
			var got smallTries
			err := smallRequest(t.Context(), r, r.Setup.Steps, &got)
			counted := int(got.used.InTok / 10)
			if at != "home qwen" { // claude does not say what a small request used
				counted = tries
			}
			if (err == nil) != (c.says == "") || err != nil && !strings.Contains(err.Error(), c.says) {
				t.Errorf("%s at %s: %v, want %q", name, at, err, c.says)
			}
			want := []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second}[:c.tries-1]
			if tries != c.tries || counted != c.tries || !slices.Equal(w, want) || len(said) != c.tries-1 {
				t.Errorf("%s at %s: %d tries, %d counted, want %d; it waited %v and said %q", name, at, tries, counted, c.tries, w, said)
			}
		}
	}
	// An interrupt ends the wait before the next try.
	r, f := smallRun(t, "a", "rack qwen")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r.Setup.Sleep = func(ctx context.Context, _ time.Duration) error { cancel(); return ctx.Err() }
	f.small = func(context.Context, string) (*gateway.Small, error) { return &gateway.Small{Status: 502}, nil }
	if err := smallRequest(ctx, r, r.Setup.Steps, &smallTries{}); !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "fault") {
		t.Errorf("an interrupt while it waits: %v", err)
	}
}

// What the terminal says after 15 seconds, and a server that took the gateway's five minutes is not asked again. Only a
// server of the operator's own loads a model.
func TestASmallRequestThatTakesLong(t *testing.T) {
	t.Parallel()
	for _, at := range []string{"claude sonnet  claude-code", "openrouter qwen", "home qwen"} {
		for _, takes := range []time.Duration{14 * time.Second, 16 * time.Second, 5 * time.Minute} {
			r, f := smallRun(t, "a", at)
			r.Setup.Sleep = nil // the real one, in the bubble's time
			synctest.Test(t, func(t *testing.T) {
				tries := 0
				var mu sync.Mutex
				var said []string
				r.Say = func(line string) { mu.Lock(); defer mu.Unlock(); said = append(said, line) }
				f.small = func(context.Context, string) (*gateway.Small, error) {
					time.Sleep(takes)
					if tries++; takes < 5*time.Minute {
						return &gateway.Small{Status: 200, Passed: true}, nil
					}
					return &gateway.Small{Size: 500, Spent: &gateway.Spent{}}, nil // sent, and the time ran out
				}
				r.Setup.Config.Endpoints = setupAt().Config.Endpoints
				var got smallTries
				err := smallRequest(t.Context(), r, r.Setup.Steps, &got)
				spent := got.used
				time.Sleep(time.Minute) // nothing is said once the answer is there
				synctest.Wait()
				own := strings.HasPrefix(at, "home")
				if takes == 5*time.Minute && at == "home qwen" && !near(spent.BilledUSD, 0.0005+shortest) {
					t.Errorf("no answer in time is billed $%v, want that of one request", spent.BilledUSD)
				}
				if tries != 1 || len(said) != min(1, int(takes/(15*time.Second))) {
					t.Errorf("%s, %s: %d tries, and said %q", at, takes, tries, said)
				}
				for _, line := range said {
					if !strings.Contains(line, "ygg waits for endpoints."+strings.Fields(at)[0]+" to answer") || strings.Contains(line, "loading") != own {
						t.Errorf("%s: said %q", at, line)
					}
				}
				if takes == 5*time.Minute && (err == nil || !strings.Contains(err.Error(), "no answer came. Look") || strings.Contains(err.Error(), "load the model first") != own) {
					t.Errorf("%s: %v", at, err)
				}
				if takes < 5*time.Minute && err != nil {
					t.Errorf("%s, %s: %v", at, takes, err)
				}
			})
		}
	}
}
