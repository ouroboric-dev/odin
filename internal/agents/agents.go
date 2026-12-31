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

// EndpointOf is the endpoint that serves the sessions of role: claude for the agent that speaks its protocol, and "" for
// one that asks no model, or that no endpoint serves yet (PlaceOf refuses it).
func EndpointOf(role schema.Role) string {
	if spec, _ := adapters.All.Find(role.Agent); spec.API == schema.APIAnthropic {
		return schema.EndpointClaude
	}
	return ""
}

// PlaceOf is where f serves the sessions of role, or the refusal of a role whose agent needs an endpoint that f does
// not give it. The place of a role that asks no model is the empty one.
func PlaceOf(role schema.Role, f *schema.Factory) (agent.Place, error) {
	spec, ok := adapters.All.Find(role.Agent)
	if !ok || !spec.NeedsPlace() {
		return agent.Place{}, nil
	}
	at := EndpointOf(role)
	if at == "" {
		return agent.Place{}, fmt.Errorf("this build of ygg has no endpoint for %s: use claude-code", role.Agent)
	}
	if _, ok := f.Endpoints[at]; !ok {
		return agent.Place{}, errors.New(role.Agent + " is served at the endpoint " + at + ", which the config does not have; add to it:\nendpoints:\n  " + at + ": {}")
	}
	return agent.Place{Kind: agent.KindOf(at), Model: role.Model}, nil
}
