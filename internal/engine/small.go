package engine

// The small requests before the first session of a run (change model-endpoints, R24): one for each model, place, program
// and effort of the steps that are left, so that a wrong name, a credential or an effort that a server does not take is
// found before anybody works. docs/architecture.md §Gateway.

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/run"
)

const (
	// quietFor is how long a small request may take before the terminal says what ygg waits for.
	quietFor = 15 * time.Second
	// gatewayTries is how long the gateway asks for one small request, and tries a 429 and a 503 again by itself.
	gatewayTries = 5 * time.Minute
)

// askSmall asks for the small requests: those to one endpoint one after the other, and the endpoints side by side. The
// first that fails ends the others, and is the error. lines has one for each that was asked, for the ledger.
func askSmall(ctx context.Context, r *run.Run) (lines []smallLine, first error) {
	type kind struct{ endpoint, agent, model, effort string }
	steps, kinds := map[kind][]run.Step{}, map[string][]kind{}
	var left []run.Step
	locked(ctx, func() { left = r.StepsLeft(func(n schema.Node) bool { return knownToSkip(r, n) }) })
	for _, st := range left {
		k := kind{st.Endpoint, st.Choice.Agent, st.SentModel(), st.Place.Effort}
		if steps[k] == nil {
			kinds[k.endpoint] = append(kinds[k.endpoint], k)
		}
		steps[k] = append(steps[k], st)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var once sync.Once
	var mu sync.Mutex
	var all sync.WaitGroup
	for _, some := range kinds {
		all.Go(func() {
			for _, k := range some {
				var got smallTries
				err := smallRequest(ctx, r, steps[k], &got)
				if result := got.result(ctx); result != "" {
					mu.Lock()
					lines = append(lines, smallLine{steps[k][0], got.used, result})
					mu.Unlock()
				}
				if err != nil {
					once.Do(func() { first = err })
					cancel()
					return
				}
			}
		})
	}
	all.Wait()
	return lines, first
}

// smallTries is what the tries of one small request came to.
type smallTries struct {
	used gungnir.Usage
	last *gateway.Small // the last that came to something; nil before that
}

// add counts one more try for st.
func (s *smallTries) add(r *run.Run, st run.Step, a *gateway.Small) {
	if a != nil {
		s.used, s.last = s.used.Add(costOfSmall(r.Setup, st, a)), a
	}
}

// result is how the request ended, in the words of the ledger's schema and never in those of a server; "" when none was
// asked. ctx ends when another request failed first, or on an interrupt.
func (s *smallTries) result(ctx context.Context) string {
	a := s.last
	switch {
	case a == nil:
		return ""
	case a.Signed:
		return "signed_reasoning"
	case a.Passed:
		return "passed"
	case a.Refused != "":
		return "refused"
	case a.Failed != nil:
		if c := a.Failed.Code; c != nil && *c >= 100 && *c <= 599 {
			return strconv.Itoa(*c)
		}
		return "error"
	case a.Status == 200:
		return "not_whole"
	case a.Status >= 100 && a.Status <= 599:
		return strconv.Itoa(a.Status)
	case a.Status != 0:
		return "error"
	case ctx.Err() != nil && a.Lost > 0:
		return "given_up"
	case a.Size > 0 || a.Lost > 0 || s.used != (gungnir.Usage{}):
		return "no_answer"
	}
	return ""
}

// smallLine is a small request for the ledger: the step that it was asked for, what it used and how it ended.
type smallLine struct {
	step   run.Step
	used   gungnir.Usage
	result string
}

// event is the line. It names no step, since one request is for all that have its place and effort.
func (l smallLine) event(s *run.Setup) gungnir.Event {
	paid := s.Paid(l.step)
	return gungnir.Event{Name: gungnir.EventSmallRequest, Adapter: l.step.Choice.Agent, Model: l.step.Choice.Model, Effort: l.step.Place.Effort,
		Endpoint: l.step.Endpoint, EndpointModel: l.step.SentModel(), Paid: &paid, Result: l.result}.WithUsage(l.used)
}

// smallRequest asks for the one of the steps, which have the same choice and place, and judges it. A fault that can pass is
// asked again as often as a session is, with the same waits. got is given what the tries came to.
func smallRequest(ctx context.Context, r *run.Run, steps []run.Step, got *smallTries) error {
	st := steps[0]
	say := func(line string) {
		if r.Say != nil {
			r.Say(line)
		}
	}
	own := st.Endpoint != schema.EndpointClaude && st.Endpoint != schema.EndpointOpenRouter // a server of the operator's
	mayLoad := ""
	if own {
		mayLoad = ": the server may be loading it"
	}
	var a *gateway.Small
	var asked error
	tries := 0
	// Its sleep is not a session's (backoffSleep): the lock of the sessions side by side is let go already.
	retrier := jormungandr.Retrier{Backoff: r.Setup.Backoff, Sleep: r.Setup.Sleep, OnRetry: func(_ int, wait time.Duration, why string) error {
		say(fmt.Sprintf("endpoints.%s failed a small request to the model %s: %s. ygg asks again in %s", st.Endpoint, st.Choice.Model, why, wait))
		return nil
	}}
	_, stopped := retrier.Do(ctx, func(ctx context.Context, try int) (gungnir.Result, error) {
		tries = try
		quiet := time.AfterFunc(quietFor, func() {
			say(fmt.Sprintf("ygg waits for endpoints.%s to answer a small request to the model %s, five minutes at most%s", st.Endpoint, st.Choice.Model, mayLoad))
		})
		defer quiet.Stop()
		began := time.Now()
		a, asked = r.Gateway.Small(ctx, st.Name)
		got.add(r, st, a)
		if asked == nil && canPass(a) && time.Since(began) < gatewayTries {
			return gungnir.Result{}, &gungnir.SessionError{Kind: gungnir.FailureTransient, Err: errors.New(saysOf(a))}
		}
		return gungnir.Result{}, nil // what it came to is judged below
	})
	if asked != nil {
		return atGateway(ctx, asked)
	}
	if ctx.Err() != nil { // while it waited to ask again
		return atGateway(ctx, stopped)
	}
	if a.Signed {
		return &gungnir.SessionError{Kind: gungnir.FailureInfra, Err: &GatewayFault{signedMessage(r, "", steps...), true}}
	}
	if a.Passed {
		return nil
	}
	var names []string
	for _, s := range steps {
		names = append(names, s.Name)
	}
	effort := "no effort"
	if st.Place.Effort != "" {
		effort = "the effort " + st.Place.Effort
	}
	what := fmt.Sprintf("endpoints.%s failed the small request that comes before the first session, to the model %s with %s (steps: %s): ",
		st.Endpoint, st.Choice.Model, effort, strings.Join(names, ", "))
	says, status := saysOf(a), codeOf(a)
	if tries > 1 {
		says += fmt.Sprintf(", at the last of %d tries", tries)
	}
	stops := func(why string) error {
		return &gungnir.SessionError{Kind: gungnir.FailureInfra, Err: &GatewayFault{Msg: what + why + "." + noSpend}}
	}
	switch {
	case a.Refused != "":
		return stops("the gateway sent nothing, since it refuses " + a.Refused)
	case status == 402:
		return &jormungandr.QuotaError{Reason: what + says + toDo(status, st)}
	case status == 429:
		return &jormungandr.QuotaError{Reason: what + says + ", also after five minutes"}
	case status == 401:
		return stops(says + ", so it does not take the credential. " + credentialOf(r, st.Endpoint))
	case status == 404:
		return stops(says + toDo(status, st))
	case (status == 400 || status == 500) && st.Place.Effort != "":
		return stops(says + ". It may not take the effort: " + r.Setup.Change(st, "reasoning"))
	case (a.Status == 0 || status == 503) && own:
		return stops(says + ". Look whether the server runs. It may also not load a model by a request, or take more than five minutes for it: load the model first")
	case a.Status == 0:
		return stops(says + ". Look at the network of this machine, and whether the provider has an outage")
	case a.Status == 200 && a.Failed == nil: // to wait may not help: a server of another kind can answer so
		if own {
			says += ". The url of endpoints." + st.Endpoint + " may be wrong: look whether it is that of a server which speaks " + schema.APIOpenAI // the config allows no other there
		}
		return stops(says)
	case canPass(a):
		return stops(says + ". Such a fault can pass by itself: try again later")
	}
	return stops(says)
}

// codeOf is what the small request failed with: its HTTP status, or the code of an error inside its answer, 0 for none.
func codeOf(a *gateway.Small) int {
	if a.Failed == nil {
		return a.Status
	}
	if a.Failed.Code == nil {
		return 0
	}
	return *a.Failed.Code
}

// saysOf is the same for a person.
func saysOf(a *gateway.Small) string {
	switch {
	case a.Failed != nil && a.Failed.Code == nil:
		return "its answer holds an error with no code"
	case a.Failed != nil:
		return fmt.Sprintf("its answer holds the error %d", *a.Failed.Code)
	case a.Status == 0:
		return "no answer came"
	case a.Status == 200:
		return "it answered 200, and not with one whole answer"
	}
	return fmt.Sprintf("it answered %d", a.Status)
}

// canPass says whether the small request failed with what a session is tried again for: a 5xx, also inside its answer (one
// with no code is a 500, as in failed), and a connection that broke before the answer or in it.
func canPass(a *gateway.Small) bool {
	switch {
	case a.Passed, a.Signed, a.Refused != "":
		return false
	case a.Failed != nil:
		return a.Failed.Code == nil || *a.Failed.Code >= 500
	}
	return a.Status == 0 || a.Status == 200 || a.Status >= 500
}

// toDo is what a person can look at after the code that the endpoint of st failed with, to be said after it; "" for most.
func toDo(code int, st run.Step) string {
	switch code {
	case 402:
		return ": the credit is used up"
	case 404:
		return ". It may not know the model by the name in endpoints." + st.Endpoint + ".models." + st.Choice.Model + ".as, or the path in its url is another one"
	}
	return ""
}

// credentialOf says where the credential of an endpoint is to be replaced.
func credentialOf(r *run.Run, endpoint string) string {
	switch command, variable := credentials.SourceOf(r.Setup.Config, endpoint); {
	case len(command) > 0:
		return "Replace it where the command of endpoints." + endpoint + ".credential gets it"
	case variable != "":
		return "Replace it in the variable " + variable
	}
	return "The config names none: give one in endpoints." + endpoint + ".credential"
}

// atGateway is the error of a gateway that gave no session, or no answer to a small request.
func atGateway(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err() // the operator's interrupt, which is no fault of the factory
	}
	if errors.Is(err, gateway.ErrGivenUp) {
		return &gungnir.SessionError{Kind: gungnir.FailureInfra, Err: &GatewayFault{err.Error(), true}}
	}
	if closed := (*run.NotOpenError)(nil); errors.As(err, &closed) { // which says itself what to do
		return &gungnir.SessionError{Kind: gungnir.FailureInfra, Err: &GatewayFault{err.Error() + "." + unspent, true}}
	}
	return &gungnir.SessionError{Kind: gungnir.FailureInfra, Err: &GatewayFault{Msg: err.Error() + "." + noSpend}}
}
