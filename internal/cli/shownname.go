package cli

import (
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
)

// shownName is the name a run is shown by, cleaned for a terminal (see run.ShownName).
func shownName(s *run.State) string {
	return metrics.Clean(run.ShownName(s))
}
