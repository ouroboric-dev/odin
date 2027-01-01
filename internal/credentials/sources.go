package credentials

import (
	"cmp"
	"slices"

	"github.com/ouroboric-dev/gungnir/schema"
)

// Source says where one credential comes from: a command's program, or else an environment variable. It holds no
// credential and none of the command's arguments, one of which may name a secret.
type Source struct {
	Key     string // where it stands in the config: endpoints.<name>.credential, or trackers.<project>.token
	Program string // the command's program, as shownProgram gives it, or ""
	EnvVar  string // the variable, when Program is "", as Shown gives it
	Set     bool   // with EnvVar: whether the holder's environment holds it
}

// Sources lists the credentials of the endpoints given, in their order, and of the tracker entries of f, by project. An
// endpoint or a tracker entry that needs none is left out. It asks for nothing: no command runs.
func (h *Holder) Sources(f *schema.Factory, endpoints []string) []Source {
	var sources []Source
	add := func(key string, command []string, variable string) {
		switch {
		case len(command) > 0:
			sources = append(sources, Source{Key: key, Program: shownProgram(command[0])})
		case variable != "":
			_, err := h.variable(variable) // an empty variable is not set, as for Get
			sources = append(sources, Source{Key: key, EnvVar: Shown(variable, err == nil), Set: err == nil})
		}
	}
	for _, name := range endpoints {
		command, variable := SourceOf(f, name)
		add(key(name), command, variable)
	}
	trackers := slices.SortedStableFunc(slices.Values(f.Trackers), func(a, b schema.FactoryTracker) int {
		return cmp.Compare(a.Project, b.Project)
	})
	for _, t := range trackers {
		var command []string
		if t.Token != nil {
			command = t.Token.Command
		}
		add("trackers."+t.Project+".token", command, t.TokenEnv)
	}
	return sources
}
