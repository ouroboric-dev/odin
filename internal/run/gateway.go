package run

import (
	"context"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/gateway"
)

// Gateway is the run's gateway as the sessions know it (change credential-gateway-claude-code, R18). A run with none,
// which is every run until the adapter takes a placeholder (T015), judges its sessions by the adapters alone.
type Gateway interface {
	// Begin starts one try of the session key, which role plays. It returns nil and no error for a role that needs no
	// gateway.
	Begin(ctx context.Context, key, role string) (GatewaySession, error)
	// Rejected is closed when the provider has rejected the token.
	Rejected() <-chan struct{}
	// GivenUp is closed when the gateway cannot be started again: its live sessions then end.
	GivenUp() <-chan struct{}
}

// GatewaySession is one try of a session at the gateway.
type GatewaySession interface {
	// Gateway is what the session is given.
	Gateway() *gungnir.SessionGateway
	// Finish ends the try and returns what the gateway said of it.
	Finish(ctx context.Context) gateway.Report
}
