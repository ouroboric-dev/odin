package gateway

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	gleipnir "github.com/ouroboric-dev/gleipnir/gateway"
)

// network is the internal network of a run, which all its gateways are on, and the log that they share. The last gateway
// that leaves removes the one and closes the other.
type network struct {
	name string
	o    Options
	log  *logFile

	// One start of a gateway, or one look at the network, at a time: a container is on the network as soon as its client
	// runs, and a look that came between would find one that is not among ours yet.
	turn chan struct{}
	ours []string // the containers that ygg started on it; the holder of turn has it

	mu    sync.Mutex
	users int // the gateways that have not left
}

// makeNetwork makes the network of the run for users gateways, and looks at it before anything is on it.
func makeNetwork(ctx context.Context, o Options, log *logFile, users int) (*network, error) {
	n := &network{name: "ygg-gw-" + o.Run, o: o, log: log, turn: make(chan struct{}, 1), users: users}
	if _, err := o.podman(ctx, "network", "create", "--internal", "--label", gleipnir.Label+"="+o.Run, n.name); err != nil {
		err = errors.Join(err, log.close())
		if ctx.Err() != nil {
			// The engine may have made the network although the call was cancelled.
			after, cancel := context.WithTimeout(context.WithoutCancel(ctx), o.ending)
			defer cancel()
			err = errors.Join(err, removeLeft(after, o))
		}
		return nil, err
	}
	return n, nil
}

// alone runs do while no other start and no other look at the network runs.
func (n *network) alone(ctx context.Context, do func() error) error {
	select {
	case n.turn <- struct{}{}:
	case <-ctx.Done():
		return fmt.Errorf("waiting for the start of another gateway: %w", ctx.Err())
	}
	defer func() { <-n.turn }()
	return do()
}

// start starts a gateway on the network.
func (n *network) start(ctx context.Context, s gleipnir.Spec) (p *process, err error) {
	err = n.alone(ctx, func() error {
		var err error
		if p, err = n.o.start(ctx, n.o.Engine, s); err == nil {
			n.ours = append(n.ours, p.name)
		}
		return err
	})
	return p, err
}

// look asks the engine about the network: it is internal, has no IPv6, and holds want and no container but the run's
// gateways.
func (n *network) look(ctx context.Context, want ...string) error {
	return n.alone(ctx, func() error {
		held, err := lookAt(ctx, n.o.podman, n.name)
		if err != nil {
			return err
		}
		for _, name := range held {
			if !slices.Contains(n.ours, name) {
				return fmt.Errorf("the gateway's network %s holds %s beside the run's gateways", n.name, name)
			}
		}
		for _, name := range want {
			if !slices.Contains(held, name) {
				return fmt.Errorf("the gateway's network %s does not hold the gateway %s", n.name, name)
			}
		}
		return nil
	})
}

// leave is called once by each gateway, at its end.
func (n *network) leave() error {
	n.mu.Lock()
	n.users--
	last := n.users == 0
	n.mu.Unlock()
	if !last {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), n.o.closing)
	defer cancel()
	return errors.Join(n.log.close(), removeNetwork(ctx, n.o.podman, n.name))
}

// hostStart begins the name that a sandbox reaches a gateway by.
const hostStart = "ygg-gateway"

// Host is the name that a sandbox reaches the gateway of an endpoint by.
func Host(endpoint string) string { return hostStart + "-" + endpoint }

// IsHost says whether name is one that a gateway has or could have, so that nothing else may.
func IsHost(name string) bool { return strings.HasPrefix(strings.ToLower(name), hostStart) }
