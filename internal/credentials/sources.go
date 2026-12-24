package credentials

import (
	"cmp"
	"maps"
	"slices"

	"github.com/ouroboric-dev/gungnir/schema"
)

// Source says where one credential comes from: a command's program, or else an environment variable. It holds no
// credential and none of the command's arguments, one of which may name a secret.
type Source struct {
	Name    string // claude, openrouter, or trackers.<project>
	Program string // the command's program, or ""
	EnvVar  string // the variable, when Program is ""
	Set     bool   // with EnvVar: whether the holder's environment holds it
}

// Sources lists the credentials the roles and the tracker entries of f need, in the order claude, openrouter,
// then the trackers by project. A tracker entry that names no token needs none. It asks for nothing: no command runs.
func (h *Holder) Sources(f *schema.Factory) []Source {
	source := func(name string, command []string, variable string) Source {
		if len(command) > 0 {
			return Source{Name: name, Program: command[0]}
		}
		_, err := h.variable(variable) // an empty variable is not set, as for Get
		return Source{Name: name, EnvVar: variable, Set: err == nil}
	}
	needed := map[string]bool{}
	for role := range maps.Values(f.Roles) {
		needed[For(role)] = true
	}
	var sources []Source
	for _, name := range []string{schema.CredentialClaude, schema.CredentialOpenRouter} {
		if needed[name] {
			sources = append(sources, source(name, f.Credentials[name].Command, EnvVar(name)))
		}
	}
	trackers := slices.SortedStableFunc(slices.Values(f.Trackers), func(a, b schema.FactoryTracker) int {
		return cmp.Compare(a.Project, b.Project)
	})
	for _, t := range trackers {
		var command []string
		if t.Token != nil {
			command = t.Token.Command
		}
		if len(command) > 0 || t.TokenEnv != "" {
			sources = append(sources, source("trackers."+t.Project, command, t.TokenEnv))
		}
	}
	return sources
}
