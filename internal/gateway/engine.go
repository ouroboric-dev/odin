package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"

	gleipnir "github.com/ouroboric-dev/gleipnir/gateway"
	"github.com/ouroboric-dev/gleipnir/sandbox"
	"github.com/ouroboric-dev/odin/internal/engineenv"
)

// EngineOf is the engine of a run's gateway: the one of its sandbox driver, with the driver's environment. work is where
// the gateway's calls may write.
func EngineOf(d *sandbox.Driver, work string) gleipnir.Engine {
	return gleipnir.Engine{Podman: d.Podman, Env: d.Env(), Work: work}
}

// runner calls the engine's client in the engine's environment alone. Its errors hold the engine's text.
func runner(e gleipnir.Engine) func(context.Context, ...string) (string, error) {
	return func(ctx context.Context, args ...string) (string, error) {
		// Never nil: a nil environment is the whole environment of this process.
		out, err := engineenv.Command(ctx, append([]string{}, e.Env...), e.Podman, args...).Output()
		if err != nil {
			var exit *exec.ExitError
			if errors.As(err, &exit) && len(exit.Stderr) > 0 {
				err = fmt.Errorf("%w: %s", err, strings.TrimSpace(string(exit.Stderr)))
			}
			return "", fmt.Errorf("podman %s: %w", strings.Join(args[:min(2, len(args))], " "), err)
		}
		return strings.TrimSpace(string(out)), nil
	}
}

// removeLeft removes what a killed ygg left of the run: the containers with the gateway's label, in every state, then
// the networks with it. The run's lock is held by the one ygg that works on it, so nothing of it is live.
func removeLeft(ctx context.Context, podman func(context.Context, ...string) (string, error), run string) error {
	label := "label=" + gleipnir.Label + "=" + run
	containers, err := podman(ctx, "ps", "-a", "--filter", label, "--format", "{{.Names}}")
	if err != nil {
		return err
	}
	for _, name := range strings.Fields(containers) {
		if _, err := podman(ctx, "rm", "-f", "-i", "-t", "0", name); err != nil {
			return err
		}
	}
	networks, err := podman(ctx, "network", "ls", "--filter", label, "--format", "{{.Name}}")
	if err != nil {
		return err
	}
	for _, name := range strings.Fields(networks) {
		if _, err := podman(ctx, "network", "rm", name); err != nil {
			return err
		}
	}
	return nil
}

// lookAt asks the engine about the run's network: it is internal, has no IPv6, and holds the containers want alone.
func lookAt(ctx context.Context, podman func(context.Context, ...string) (string, error), network string, want ...string) error {
	out, err := podman(ctx, "network", "inspect", "--format", "json", network)
	if err != nil {
		return err
	}
	// Pointers: an engine that does not say is not taken at its word.
	var said []struct {
		Internal *bool `json:"internal"`
		IPv6     *bool `json:"ipv6_enabled"`
	}
	if err := json.Unmarshal([]byte(out), &said); err != nil || len(said) != 1 || said[0].Internal == nil || said[0].IPv6 == nil {
		return fmt.Errorf("the gateway's network %s: the engine does not say whether it is internal and has IPv6", network)
	}
	if !*said[0].Internal {
		return fmt.Errorf("the gateway's network %s is not internal", network)
	}
	if *said[0].IPv6 {
		return fmt.Errorf("the gateway's network %s has IPv6", network)
	}
	// Containers in every state: the engine's inspect of a network leaves out those that do not run.
	names, err := podman(ctx, "ps", "-a", "--filter", "network="+network, "--format", "{{.Names}}")
	if err != nil {
		return err
	}
	for _, name := range strings.Fields(names) {
		if !slices.Contains(want, name) {
			return fmt.Errorf("the gateway's network %s holds %s beside the gateway", network, name)
		}
	}
	for _, name := range want {
		if !slices.Contains(strings.Fields(names), name) {
			return fmt.Errorf("the gateway's network %s does not hold the gateway", network)
		}
	}
	return nil
}
