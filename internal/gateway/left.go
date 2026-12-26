package gateway

// What the commands of an operator ask the engine about the gateway (change credential-gateway-claude-code, R23): the
// image of a run, and the containers and networks that a killed ygg left.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	gleipnir "github.com/ouroboric-dev/gleipnir/gateway"
)

// HasImage says whether the engine has the image that a run starts its gateway on.
func HasImage(ctx context.Context, e gleipnir.Engine) (bool, error) {
	_, err := runner(e)(ctx, "image", "exists", gleipnir.Image())
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 { // the engine's answer for an image that is not there
		return false, nil
	}
	return err == nil, err
}

// Leftover is a container or a network of a gateway that the engine holds, with the run that it is labelled with.
type Leftover struct {
	Run, Name string
	Network   bool
	State     string // of a container
}

// Leftovers lists what the engine holds of the gateways of all runs, live ones included: the containers, then the
// networks.
func Leftovers(ctx context.Context, e gleipnir.Engine) ([]Leftover, error) {
	podman := runner(e)
	list := func(into any, args ...string) error {
		out, err := podman(ctx, append(args, "--filter", "label="+gleipnir.Label, "--format", "json")...)
		if err != nil || out == "" { // no answer at all lists nothing
			return err
		}
		if err := json.Unmarshal([]byte(out), into); err != nil {
			return fmt.Errorf("the engine's list of the gateways: %w", err)
		}
		return nil
	}
	var containers []struct {
		Names  []string
		State  string
		Labels map[string]string
	}
	if err := list(&containers, "ps", "-a"); err != nil {
		return nil, err
	}
	var networks []struct {
		Name   string
		Labels map[string]string
	}
	if err := list(&networks, "network", "ls"); err != nil {
		return nil, err
	}
	var left []Leftover
	for _, c := range containers {
		if run, ok := c.Labels[gleipnir.Label]; ok && len(c.Names) > 0 {
			left = append(left, Leftover{Run: run, Name: c.Names[0], State: strings.ToLower(c.State)})
		}
	}
	for _, n := range networks {
		if run, ok := n.Labels[gleipnir.Label]; ok {
			left = append(left, Leftover{Run: run, Name: n.Name, Network: true})
		}
	}
	return left, nil
}

// RemoveLeftover removes l, never by force: the engine refuses a container that runs, and a network that holds one.
func RemoveLeftover(ctx context.Context, e gleipnir.Engine, l Leftover) error {
	if l.Network {
		return removeNetwork(ctx, runner(e), l.Name)
	}
	_, err := runner(e)(ctx, "rm", "-i", l.Name)
	return err
}
