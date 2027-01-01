package gateway

import (
	"context"
	"os"

	"github.com/ouroboric-dev/gleipnir/sandbox"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/engineenv"
)

// Try is one try of a session at the gateway.
type Try interface {
	// Gateway is what the session is given.
	Gateway() *gungnir.SessionGateway
	// Signed is closed when an answer to it held signed reasoning that its program would not send back.
	Signed() <-chan struct{}
	// Finish ends the try and returns what the gateway said of it.
	Finish(ctx context.Context) Report
}

// Running is the gateway of an endpoint, as the run uses it.
type Running interface {
	// Begin starts a session of program (agent.Spec.Program) that may ask for models.
	Begin(ctx context.Context, program string, models []string) (Try, error)
	// Small has the gateway send one small request of its own, and says what it came to.
	Small(ctx context.Context, program, model, effort string) (*Small, error)
	Rejected() <-chan struct{}
	GivenUp() <-chan struct{}
	// Lost is why the gateway cannot be started again, once GivenUp is closed, and nil before.
	Lost() error
	// Sandbox is what a sandbox that can hold a session is told of the gateway.
	Sandbox() gungnir.Gateway
	Close() error
}

// Engines is what a run asks of the container engine for its gateways. A run's own is Podman; tests replace it, as
// they replace the sandbox.
type Engines interface {
	// Serves says whether a gateway can serve an endpoint of the kind (agent.KindOf).
	Serves(kind string) bool
	// HasImage says whether engine holds the gateway's image.
	HasImage(ctx context.Context, engine string, cfg sandbox.Config) (bool, error)
	// Open opens the gateways of a run on engine, as the function Open does; dir is where its calls may write, and
	// o.Engine is set from them.
	Open(ctx context.Context, engine string, cfg sandbox.Config, dir string, o Options, at ...Endpoint) ([]Running, error)
}

// Podman is the engine that factory.yaml names, reached as the run's sandbox driver reaches it.
type Podman struct{}

// Serves implements Engines: the gateway of today serves claude alone (model-endpoints-T031 adds the others).
func (Podman) Serves(kind string) bool { return kind == schema.EndpointClaude }

// HasImage implements Engines.
func (Podman) HasImage(ctx context.Context, engine string, cfg sandbox.Config) (bool, error) {
	work, err := os.MkdirTemp("", "ygg-gateway-")
	if err != nil {
		return false, err
	}
	defer func() { _ = os.RemoveAll(work) }()
	d, err := engineenv.NewDriver(engine, cfg, work, engineenv.OperatorWork())
	if err != nil {
		return false, err
	}
	return HasImage(ctx, EngineOf(d, ""))
}

// Open implements Engines.
func (Podman) Open(ctx context.Context, engine string, cfg sandbox.Config, dir string, o Options, at ...Endpoint) ([]Running, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	d, err := engineenv.NewDriver(engine, cfg, dir, engineenv.OperatorWork())
	if err != nil {
		return nil, err
	}
	o.Engine = EngineOf(d, dir)
	all, err := Open(ctx, o, at...)
	if err != nil {
		return nil, err
	}
	out := make([]Running, len(all))
	for i, g := range all {
		if g != nil {
			out[i] = running{g}
		}
	}
	return out, nil
}

// running is a Gateway as Running: its Begin returns the interface.
type running struct{ *Gateway }

func (r running) Begin(ctx context.Context, program string, models []string) (Try, error) {
	s, err := r.Gateway.Begin(ctx, program, models)
	if err != nil {
		return nil, err
	}
	return s, nil
}
