// Package agents builds the agent adapter a role names, from the registry of adapters.
package agents

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/agent"
	"github.com/ouroboric-dev/gungnir/schema"
)

// Options are the settings every adapter shares.
type Options struct {
	Privacy string              // factory.yaml's privacy: standard or strict
	Models  *schema.ModelList   // the list of local models; a role that names local/<name> needs it
	Getenv  func(string) string // what an adapter reads a credential from; nil reads nothing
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
	return spec.New(role, EnvFor(o, configDir))
}

// EnvFor is what the engine gives an adapter: the options and the folder of the config file. A run's New and ygg
// doctor's adapter checks both build it here, so an adapter sees the same Env in each. The Getenv it gives is never
// nil, since an adapter with none reads the environment of ygg.
func EnvFor(o Options, configDir string) agent.Env {
	get := o.Getenv
	if get == nil {
		get = func(string) string { return "" }
	}
	return agent.Env{Privacy: o.Privacy, Models: o.Models, ConfigDir: configDir, Getenv: get}
}

// ConfigDir is the folder of the config file at configPath.
func ConfigDir(configPath string) string { return filepath.Dir(configPath) }

// LoadModels reads and parses the model list m names. A config with no list (m nil) has none: it returns nil, nil.
func LoadModels(m *schema.Models) (*schema.ModelList, error) {
	if m == nil {
		return nil, nil
	}
	data, err := os.ReadFile(m.File)
	if err != nil {
		return nil, fmt.Errorf("the model list: %w", err)
	}
	return schema.ParseModels(m.File, data)
}

// Hosts returns the hosts a sandbox must open for a role's adapter: the model's API. A local model has none:
// the sandbox reaches the model server over its own network.
func Hosts(name, model string) []string {
	return agent.Hosts(adapters.All, schema.Role{Agent: name, Model: model})
}
