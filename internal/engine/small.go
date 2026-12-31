package engine

// The small requests before the first session of a run (change model-endpoints, R24): one for each model, place, program
// and effort of the steps that are left, so that a wrong name, a credential or an effort that a server does not take is
// found before anybody works. docs/architecture.md §Gateway.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/run"
)

// quietFor is how long a small request may take before the terminal says what ygg waits for.
const quietFor = 15 * time.Second

// askSmall asks for the small requests: those to one endpoint one after the other, and the endpoints side by side. The
// first that fails ends the others, and is the error. What they all cost is added to spent.
func askSmall(ctx context.Context, r *run.Run, spent *gungnir.Usage) error {
	type kind struct{ endpoint, agent, model, effort string }
	steps, kinds := map[kind][]run.Step{}, map[string][]kind{}
	for _, st := range r.StepsLeft() {
		k := kind{st.Endpoint, st.Choice.Agent, st.SentModel(), st.Place.Effort}
		if steps[k] == nil {
			kinds[k.endpoint] = append(kinds[k.endpoint], k)
		}
		steps[k] = append(steps[k], st)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var first error
	var once sync.Once
	var mu sync.Mutex
	count := func(u gungnir.Usage) { mu.Lock(); defer mu.Unlock(); *spent = spent.Add(u) }
	var all sync.WaitGroup
	for _, some := range kinds {
		all.Go(func() {
			for _, k := range some {
				if err := smallRequest(ctx, r, steps[k], count); err != nil {
					once.Do(func() { first = err })
					cancel()
					return
				}
			}
		})
	}
	all.Wait()
	return first
}

// smallRequest asks for the one of the steps, which have the same choice and place, and judges it.
// count is given what it cost.
func smallRequest(ctx context.Context, r *run.Run, steps []run.Step, count func(gungnir.Usage)) error {
	st := steps[0]
	if r.Say != nil {
		waits := time.AfterFunc(quietFor, func() {
			r.Say(fmt.Sprintf("ygg waits for endpoints.%s to answer a small request to the model %s, five minutes at most: the server may be loading it", st.Endpoint, st.Choice.Model))
		})
		defer waits.Stop()
	}
	a, err := r.Gateway.Small(ctx, st.Name)
	count(costOfSmall(r.Setup, st, a))
	if err != nil {
		return atGateway(ctx, err)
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
	says, status := fmt.Sprintf("it answered %d", a.Status), a.Status
	if a.Failed != nil {
		says, status = "its answer holds an error with no code", 0
		if a.Failed.Code != nil {
			status = *a.Failed.Code
			says = fmt.Sprintf("its answer holds the error %d", status)
		}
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
	case a.Status == 0, status == 503:
		if a.Status == 0 {
			says = "no answer came"
		}
		return stops(says + ". Look whether the server runs. It may also not load a model by a request, or take more than five minutes for it: load the model first")
	case a.Status == 200 && a.Failed == nil:
		return stops("it answered 200, and not with one whole answer")
	}
	return stops(says)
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
