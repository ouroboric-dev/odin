package run

import "strings"

// Command is the ygg command verb ("run approve") for run id with its other arguments, as a person copies it. It names
// project with --project, unless that is "": see State.CommandProject.
func Command(project, verb, id string, args ...string) string {
	words := append([]string{"ygg", verb, id}, args...)
	if project != "" {
		words = append(words, "--project", ShellWord(project))
	}
	return strings.Join(words, " ")
}

// Command is Command for the run of s. Every command that Odin prints for a run, or writes in its gate files, is one.
func (s *State) Command(verb string, args ...string) string {
	return Command(s.CommandProject, verb, s.ID, args...)
}
