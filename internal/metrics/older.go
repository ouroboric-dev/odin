package metrics

import "regexp"

// A ledger line from before endpoints does not say whether its session was paid or on a local model. These are the
// rules that ygg had when it wrote such lines, kept here so that an older ledger gives the same figures.

var olderLocalModel = regexp.MustCompile(`^local/[a-z0-9][a-z0-9._-]{0,63}$`)

// olderLocal reports whether the model of an older line ran on the operator's own model server.
func olderLocal(model string) bool { return olderLocalModel.MatchString(model) }

// olderPaid reports whether the session of an older line billed a paid API. An agent that nobody knows counts as paid.
func olderPaid(agent, model string) bool {
	return !olderLocal(model) && agent != "claude-code" && agent != "scripted"
}
