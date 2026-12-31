package gateway

import (
	"context"
	"fmt"
	"os"

	"github.com/ouroboric-dev/gleipnir/sandbox"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/engineenv"
)

// Host is the name a sandbox reaches the gateway by, which no service and no model server may have.
const Host = name

// Provider is the provider's host, which no sandbox of a run with a gateway may reach by itself.
const Provider = provider

// Try is one try of a session at the gateway.
type Try interface {
	// Gateway is what the session is given.
	Gateway() *gungnir.SessionGateway
	// Finish ends the try and returns what the gateway said of it.
	Finish(ctx context.Context) Report
}

// Running is the gateway of a run that goes, as the run uses it.
type Running interface {
	// Begin starts a session of program (agent.Spec.Program) that may ask for models.
	Begin(ctx context.Context, program string, models []string) (Try, error)
	// Small has the gateway send one small request of its own, and says what it came to.
	Small(ctx context.Context, program, model, effort string) (*Small, error)
	Rejected() <-chan struct{}
	GivenUp() <-chan struct{}
	// Sandbox is what a sandbox that can hold a session is told of the gateway.
	Sandbox() *gungnir.Gateway
	Close() error
}

// Engines is what a run asks of the container engine for its gateway. A run's own is Podman; tests replace it, as
// they replace the sandbox.
type Engines interface {
	// Serves says whether a gateway can serve an endpoint of the kind (agent.KindOf).
	Serves(kind string) bool
	// HasImage says whether engine holds the gateway's image.
	HasImage(ctx context.Context, engine string, cfg sandbox.Config) (bool, error)
	// Open opens the gateway of a run on engine, as the function Open does; dir is where its calls may write, and
	// o.Engine is set from them.
	Open(ctx context.Context, engine string, cfg sandbox.Config, dir string, o Options) (Running, error)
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
func (Podman) Open(ctx context.Context, engine string, cfg sandbox.Config, dir string, o Options) (Running, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	d, err := engineenv.NewDriver(engine, cfg, dir, engineenv.OperatorWork())
	if err != nil {
		return nil, err
	}
	o.Engine = EngineOf(d, dir)
	g, err := Open(ctx, o)
	if err != nil {
		return nil, err
	}
	if g == nil {
		return nil, fmt.Errorf("run %s: a gateway was asked for and none is needed", o.Run)
	}
	return running{g}, nil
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
