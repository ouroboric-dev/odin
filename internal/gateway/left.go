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

// Named says whether container l has the form of name that ygg gives the gateway of its run. Leftovers has no other.
func (l Leftover) Named() bool {
	return runID.MatchString(l.Run) && strings.HasPrefix(l.Name, "ygg-gateway-"+l.Run+"-")
}

// Leftovers lists what the engine holds of the gateways of all runs, live ones included: the containers, then the
// networks. The label alone does not decide: the run is a run id, and the name has the form that ygg gives.
func Leftovers(ctx context.Context, e gleipnir.Engine) ([]Leftover, error) {
	containers, err := Containers(ctx, e)
	if err != nil {
		return nil, err
	}
	var networks []struct {
		Name   string
		Labels map[string]string
	}
	if err := labelled(ctx, e, &networks, "network", "ls"); err != nil {
		return nil, err
	}
	var left []Leftover
	for _, c := range containers {
		if c.Named() {
			left = append(left, c)
		}
	}
	for _, n := range networks {
		if run := n.Labels[gleipnir.Label]; runID.MatchString(run) && n.Name == "ygg-gw-"+run {
			left = append(left, Leftover{Run: run, Name: n.Name, Network: true})
		}
	}
	return left, nil
}

// Containers lists every container that the engine labels as the gateway of a run, whatever the label and the name are.
func Containers(ctx context.Context, e gleipnir.Engine) ([]Leftover, error) {
	var containers []struct {
		Names  []string
		State  string
		Labels map[string]string
	}
	if err := labelled(ctx, e, &containers, "ps", "-a"); err != nil {
		return nil, err
	}
	var all []Leftover
	for _, c := range containers {
		l := Leftover{Run: c.Labels[gleipnir.Label], State: strings.ToLower(c.State)}
		if len(c.Names) > 0 {
			l.Name = c.Names[0]
		}
		all = append(all, l)
	}
	return all, nil
}

// labelled reads into into what the engine lists for args with the label of a gateway.
func labelled(ctx context.Context, e gleipnir.Engine, into any, args ...string) error {
	out, err := runner(e)(ctx, append(args, "--filter", "label="+gleipnir.Label, "--format", "json")...)
	if err != nil || out == "" { // no answer at all lists nothing
		return err
	}
	if err := json.Unmarshal([]byte(out), into); err != nil {
		return fmt.Errorf("the engine's list of the gateways: %w", err)
	}
	return nil
}

// ComposeNetwork is a network that compose made, with the project that it is labelled with.
type ComposeNetwork struct{ Name, Project string }

// ComposeNetworks lists every network that compose made, those of the sandboxes and of any other project.
func ComposeNetworks(ctx context.Context, e gleipnir.Engine) ([]ComposeNetwork, error) {
	const label = "com.docker.compose.project"
	out, err := runner(e)(ctx, "network", "ls", "--filter", "label="+label, "--format", "json")
	if err != nil || out == "" { // no answer at all lists nothing
		return nil, err
	}
	var networks []struct {
		Name   string
		Labels map[string]string
	}
	if err := json.Unmarshal([]byte(out), &networks); err != nil {
		return nil, fmt.Errorf("the engine's list of the networks: %w", err)
	}
	var all []ComposeNetwork
	for _, n := range networks {
		all = append(all, ComposeNetwork{n.Name, n.Labels[label]})
	}
	return all, nil
}

// RemoveComposeNetwork removes the network, never by force: the engine refuses one that holds a container.
func RemoveComposeNetwork(ctx context.Context, e gleipnir.Engine, name string) error {
	_, err := runner(e)(ctx, "network", "rm", name)
	return err
}

// RemoveLeftover removes l, never by force: the engine refuses a container that runs, and a network that holds one.
func RemoveLeftover(ctx context.Context, e gleipnir.Engine, l Leftover) error {
	if l.Network {
		return removeNetwork(ctx, runner(e), l.Name)
	}
	_, err := runner(e)(ctx, "rm", "-i", l.Name)
	return err
}
