package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"

	gleipnir "github.com/ouroboric-dev/gleipnir/gateway"
	"github.com/ouroboric-dev/gleipnir/sandbox"
	"github.com/ouroboric-dev/odin/internal/engineenv"
	"github.com/ouroboric-dev/odin/internal/shell"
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
		cmd := engineenv.Command(ctx, append([]string{}, e.Env...), e.Podman, args...)
		// A group of its own: a signal to the terminal's group, such as an interrupt, does not end the removal.
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		// A child of the client that holds its pipes does not hold the call past the end of ctx.
		cmd.WaitDelay = time.Second
		out, err := cmd.Output()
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

// removeLeft removes what a killed ygg left of the run: the containers with the gateway's label, then the networks with
// it. The run's lock does not say that nothing of them is live: a copy of a project has a lock of its own and the same
// run ids. So only what has ended is removed at once. A gateway whose ygg is dead ends by itself after eight seconds, so
// one that runs is waited for, and one that goes on running has a ygg that feeds it. A container that never ran, which a
// client killed during the start leaves, is waited for too, since another ygg may be starting it. Nothing is removed by
// force: the engine refuses a plain rm of a container that runs.
func removeLeft(ctx context.Context, o Options) error {
	label := "label=" + gleipnir.Label + "=" + o.Run
	remove := func(name string) error {
		_, err := o.podman(ctx, "rm", "-i", name)
		return err
	}
	for deadline := time.Now().Add(o.leftWait); ; {
		containers, err := o.podman(ctx, "ps", "-a", "--filter", label, "--format", "{{.Names}} {{.State}}")
		if err != nil {
			return err
		}
		var waited [][2]string // the name and state of each that has not ended
		for _, line := range strings.Split(containers, "\n") {
			name, state, _ := strings.Cut(strings.TrimSpace(line), " ")
			switch {
			case name == "":
			case state == "exited" || state == "stopped":
				if err := remove(name); err != nil {
					return err
				}
			default:
				waited = append(waited, [2]string{name, state})
			}
		}
		if len(waited) > 0 && time.Now().Before(deadline) {
			select {
			case <-time.After(o.leftPoll):
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		for _, c := range waited {
			if c[1] == "running" || c[1] == "paused" {
				return fmt.Errorf("another ygg may be working on this run, for example in a copy of the project: its gateway %s is %s. "+
					"If none is, remove it: %s", c[0], c[1], shell.Line("podman", "rm", "-f", c[0]))
			}
		}
		for _, c := range waited {
			if err := remove(c[0]); err != nil {
				return err
			}
		}
		break
	}
	networks, err := o.podman(ctx, "network", "ls", "--filter", label, "--format", "{{.Name}}")
	if err != nil {
		return err
	}
	for _, name := range strings.Fields(networks) {
		if err := removeNetwork(ctx, o.podman, name); err != nil {
			return err
		}
	}
	return nil
}

// removeNetwork removes a network of a gateway, never by force. When a container is still on it, the error names it and
// the commands that see to it.
func removeNetwork(ctx context.Context, podman func(context.Context, ...string) (string, error), network string) error {
	_, err := podman(ctx, "network", "rm", network)
	if err == nil {
		return nil
	}
	if on, lerr := podman(ctx, "ps", "-a", "--filter", "network="+network, "--format", "{{.Names}}"); lerr == nil && on != "" {
		return fmt.Errorf("the gateway's network %s still holds %s: ygg doctor names what is left and ygg run clean removes it: %w",
			network, strings.Join(strings.Fields(on), ", "), err)
	}
	return err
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
