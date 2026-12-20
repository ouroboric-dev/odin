// Package agents builds the agent adapter a role names, from the registry of adapters.
package agents

import (
	"fmt"
	"os"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/agent"
	"github.com/ouroboric-dev/gungnir/schema"
)

// Options are the settings every adapter shares.
type Options struct {
	Privacy string            // factory.yaml's privacy: standard or strict
	Models  *schema.ModelList // the list of local models; a role that names local/<name> needs it
}

// New returns the adapter for role, as the registry's spec for its agent makes it. A scripted role's script path is
// relative to configDir. An adapter for a real tool runs only in a sandbox, so a config that names one has a sandbox
// section (gungnir checks that), and a refusal here, such as privacy: strict on a model the adapter can't tighten,
// stops the run before it starts.
func New(role schema.Role, configDir string, o Options) (gungnir.Agent, error) {
	spec, ok := adapters.All.Find(role.Agent)
	if !ok {
		return nil, fmt.Errorf("agent %q isn't in this build of ygg", role.Agent)
	}
	return spec.New(role, agent.Env{Privacy: o.Privacy, Models: o.Models, Getenv: os.Getenv, ConfigDir: configDir})
}

// Hosts returns the hosts a sandbox must open for a role's adapter: the model's API. A local model has none:
// the sandbox reaches the model server over its own network.
func Hosts(name, model string) []string {
	return agent.Hosts(adapters.All, schema.Role{Agent: name, Model: model})
}
