package cli

import (
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runname"
)

// shownName is the name a run is shown by, cleaned for a terminal: the rename, else "reference title", else the
// brief's first heading, else the run id's date and the graph.
func shownName(s *run.State) string {
	name := runname.Shown(runname.Inputs{
		Rename:    s.Name,
		Reference: s.Reference,
		Title:     s.Title,
		Heading:   runname.HeadingOfFile(s.Brief),
	}, run.CurrentUser())
	if name == "" {
		name = runname.Fallback(s.ID, s.Graph)
	}
	return metrics.Clean(name)
}
