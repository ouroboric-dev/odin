// Package agents builds the agent adapter of a session, from the registry of adapters.
package agents

import (
	"errors"
	"fmt"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/agent"
	"github.com/ouroboric-dev/gungnir/schema"
)

// Options are what every adapter of a run is made with.
type Options struct {
	Privacy   string // factory.yaml's privacy
	ConfigDir string // the config's folder: a scripted role's script path is relative to it
}

// New returns the adapter called name for one place, as the registry's spec for it makes it. An adapter for a real tool
// runs only in a sandbox, so a config that names one has a sandbox section (gungnir checks that), and a refusal here,
// such as privacy: strict on a model the adapter can't tighten, stops the run before it starts. No adapter is given a
// credential or a variable of ygg's environment.
func New(name string, s agent.Settings, place agent.Place, o Options) (gungnir.Agent, error) {
	spec, ok := adapters.All.Find(name)
	if !ok {
		return nil, fmt.Errorf("agent %q isn't in this build of ygg", name)
	}
	return spec.Make(s, place, agent.Env{Privacy: o.Privacy, ConfigDir: o.ConfigDir, Getenv: func(string) string { return "" }})
}

// EndpointOf is the endpoint that serves the sessions of the agent called name: claude for the one that speaks its
// protocol, and "" for one that asks no model, or that no endpoint serves yet (PlaceOf refuses it).
func EndpointOf(name string) string {
	if spec, _ := adapters.All.Find(name); spec.API == schema.APIAnthropic {
		return schema.EndpointClaude
	}
	return ""
}

// PlaceOf is where f serves the sessions of a choice, or the refusal of one whose agent needs an endpoint that f does
// not give it. The place of an agent that asks no model is the empty one.
func PlaceOf(c schema.Choice, f *schema.Factory) (agent.Place, error) {
	spec, ok := adapters.All.Find(c.Agent)
	if !ok || !spec.NeedsPlace() {
		return agent.Place{}, nil
	}
	at := EndpointOf(c.Agent)
	if at == "" {
		return agent.Place{}, fmt.Errorf("this build of ygg has no endpoint for %s: use claude-code", c.Agent)
	}
	e, ok := f.Endpoints[at]
	if !ok {
		return agent.Place{}, errors.New(c.Agent + " is served at the endpoint " + at + ", which the config does not have; add to it:\nendpoints:\n  " + at + ": {}")
	}
	effort, err := e.Models[c.Model].Effort(c.Reasoning) // a model that lists none is sent none, whatever the choice asks for
	if err != nil {
		return agent.Place{}, err
	}
	return agent.Place{Kind: agent.KindOf(at), Model: c.Model, Efforts: e.Models[c.Model].Efforts, Effort: effort}, nil
}
