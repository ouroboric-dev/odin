// Package agents builds the agent adapter of a session, from the registry of adapters.
package agents

import (
	"fmt"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/agent"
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

// ReadsImages says whether the sessions of agent at a place read images, without the adapter, as the registry's spec
// for it says: claude-code's do, those of opencode and pi when the model does there, and no other's. An agent the
// registry does not hold reads none. ygg doctor and the table of steps ask it.
func ReadsImages(name string, place agent.Place) bool {
	spec, ok := adapters.All.Find(name)
	return ok && spec.ReadsImages != nil && spec.ReadsImages(place)
}
