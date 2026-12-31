package engine

import (
	"fmt"
	"strings"

	"github.com/ouroboric-dev/odin/internal/run"
)

// signedMessage is of steps with one choice and place, to whose program the model answered with signed reasoning that it
// would not send back (change model-endpoints, R19), and names the ways on. also is said before them, as in rejectedMessage.
func signedMessage(r *run.Run, also string, steps ...run.Step) string {
	st, names := steps[0], make([]string, len(steps))
	for i, s := range steps {
		names[i] = s.Name
	}
	what := "the step "
	if len(steps) > 1 {
		what = "the steps "
	}
	return fmt.Sprintf("%s%s: the model %s at endpoints.%s answers with signed reasoning, which %s does not send back there, so no session of it can go on.%s%s "+
		"Take pi as the agent, or another model: %s. Then run: %s", what, strings.Join(names, ", "), st.Choice.Model, st.Endpoint, st.Choice.Agent,
		noSpend, also, r.Setup.Change(st, "agent or model"), resumeCommand(r))
}

// resumeCommand ends a message: a full stop after it follows the run's id alone, never the path of --project.
func resumeCommand(r *run.Run) string {
	line := r.State.Command("run resume")
	if r.State.CommandProject == "" {
		line += "."
	}
	return line
}
