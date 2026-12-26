package run

import (
	"slices"
	"strings"

	"github.com/ouroboric-dev/odin/internal/shell"
)

// Command is the ygg command verb ("run approve") for run id with its other arguments, as a person copies it (shell.Line). It names
// project with --project, unless that is "": see State.CommandProject.
func Command(project, verb, id string, args ...string) string {
	words := slices.Concat([]string{"ygg"}, strings.Fields(verb), []string{id}, args)
	if project != "" {
		words = append(words, "--project", project)
	}
	return shell.Line(words...)
}

// Command is Command for the run of s. Every command that Odin prints for a run, or writes in its gate files, is one.
func (s *State) Command(verb string, args ...string) string {
	return Command(s.CommandProject, verb, s.ID, args...)
}
