package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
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
		"500":                 {gateway.Small{Status: 500}, nil, run.StatusFailed, []string{"it answered 500. It may not take the effort"}, false},
		"404":                 {gateway.Small{Status: 404}, nil, run.StatusFailed, []string{"it answered 404", "endpoints.rack.models.qwen.as"}, false},
		"403":                 {gateway.Small{Status: 403}, nil, run.StatusFailed, []string{"it answered 403."}, false},
		"an error, no code":   {gateway.Small{Status: 200, Failed: &gateway.Failure{}}, nil, run.StatusFailed, []string{"its answer holds an error with no code"}, false},
		"half an answer":      {gateway.Small{Status: 200}, nil, run.StatusFailed, []string{"not with one whole answer"}, false},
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
