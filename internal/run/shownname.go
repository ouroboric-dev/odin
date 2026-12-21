package run

import "github.com/ouroboric-dev/odin/internal/runname"

// ShownName is the name a run is shown by: the rename, else "reference title", else the brief's first heading,
// else the run id's date and the graph. It is not cleaned for a terminal; a caller that prints it cleans it.
func ShownName(s *State) string {
	name := runname.Shown(runname.Inputs{
		Rename:    s.Name,
		Reference: s.Reference,
		Title:     s.Title,
		Heading:   runname.HeadingOfFile(s.Brief),
	}, CurrentUser())
	if name == "" {
		name = runname.Fallback(s.ID, s.Graph)
	}
	return name
}
