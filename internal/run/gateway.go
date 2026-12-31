package run

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/ouroboric-dev/gleipnir/adapters"
	gleipnir "github.com/ouroboric-dev/gleipnir/gateway"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/services"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// Gateway is the run's gateway as the sessions know it (change credential-gateway-claude-code, R18). A run with none,
// which is a run with no role that needs one, judges its sessions by the adapters alone.
type Gateway interface {
	// Begin starts one try of the session key, which is of step. It returns nil and no error for a step that needs no
	// gateway.
	Begin(ctx context.Context, key, step string) (GatewaySession, error)
	// Rejected is closed when the provider has rejected the token.
	Rejected() <-chan struct{}
	// GivenUp is closed when the gateway cannot be started again: its live sessions then end.
	GivenUp() <-chan struct{}
}

// GatewaySession is one try of a session at the gateway.
type GatewaySession = gateway.Try

// gatewayModels is the names of the models that the sessions of st may ask the gateway for, as its endpoint knows them,
// and none for a step that needs no gateway. At claude an alias stands for its full names, by the lists of the gateway.
func gatewayModels(st Step) ([]string, error) {
	switch st.Endpoint {
	case "":
		return nil, nil
	case schema.EndpointClaude:
		return gleipnir.Models(st.Choice.Model)
	}
	return []string{st.SentModel()}, nil
}

// checkGateway makes the refusals of R18, for a run that goes on to start sessions: before the credential's command
// runs, so that nobody is asked to unlock a tool for a run that is refused. It also says whether the run needs a
// gateway, and if it does sets the core limit of this process to 0 before anything is asked for its token: the
// command of the credential inherits the limit. resumed says that the run goes on, with the realms and the graph that
// it kept.
func (s *Setup) checkGateway(ctx context.Context, resumed bool) error {
	s.needsGateway = len(s.Endpoints()) > 0
	if !s.needsGateway {
		return nil
	}
	if err := checkReached(s.gateways, s.Steps); err != nil {
		return err
	}
	if s.Sandbox == nil {
		return errors.New("a role needs the gateway, and the config has no sandbox section")
	}
	for _, name := range slices.Sorted(maps.Keys(s.Realms.Realms)) {
		if p := s.Realms.Realms[name].Pack.Sandbox; p != nil {
			if err := noProvider("the realm "+name, p.Egress); err != nil {
				return orNewRun(err, resumed)
			}
		}
	}
	byUmbrella := s.byUmbrella(sortedUnique(slices.Concat(s.projectLeaves(), s.Create)))
	for _, u := range s.umbrellas() { // each alone: two of them may have different services of one name
		svcs, err := services.For(u.node.Umbrella, byUmbrella[u.at], setupLoader{s, u})
		var unmet *services.Unmet // a need that init is still to meet: the sandbox's own check sees its service
		if err != nil && !errors.As(err, &unmet) {
			return u.names(err)
		}
		if err := noGatewayName(svcs); err != nil {
			return u.names(err)
		}
	}
	has, err := s.gateways.HasImage(ctx, s.Sandbox.Engine, s.Sandbox.Config)
	if err != nil {
		return fmt.Errorf("cannot tell whether the gateway's image %s is there: %w", gleipnir.Image(), err)
	}
	if !has {
		return fmt.Errorf("the gateway's image %s is not there; build it: %s", gleipnir.Image(), s.buildCommand())
	}
	if err := syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{}); err != nil {
		return fmt.Errorf("the core limit cannot be set to 0, so no token is asked for: %w", err)
	}
	return nil
}

// buildCommand is the command that builds the gateway's image with those of the realms: all of the config's folder of
// realms, else the folder of each of the run's realms that has a stack.
func (s *Setup) buildCommand() string {
	words := []string{"ygg", "sandbox", "build"}
	if s.Config.Realms != nil {
		words = append(words, "--all")
	} else {
		for _, name := range s.Realms.Names() {
			if r := s.Realms.Realms[name]; r.Stack != "" {
				words = append(words, "--realm", r.Dir)
			}
		}
	}
	if len(words) == 3 {
		return shell.Line(words...) + " --realm <realm> " + shell.Line("--config", s.ConfigPath)
	}
	return shell.Line(append(words, "--config", s.ConfigPath)...)
}

// noProvider refuses hosts that name the gateway's provider: a sandbox reaches it through the gateway alone.
func noProvider(whose string, hosts []string) error {
	for _, h := range hosts {
		if strings.EqualFold(strings.TrimSuffix(h, "."), gateway.Provider) {
			return fmt.Errorf("%s opens %s to a sandbox, which a run with a gateway reaches through the gateway alone: take the host out",
				whose, gateway.Provider)
		}
	}
	return nil
}

// orNewRun adds, to a refusal of a host that the run keeps, that taking it out alone does not let that run go on.
func orNewRun(err error, resumed bool) error {
	if err == nil || !resumed {
		return err
	}
	return fmt.Errorf("%w, and start a new run: this one goes on with what it kept", err)
}

func noGatewayName(svcs []gungnir.Service) error {
	for _, v := range svcs {
		if strings.EqualFold(v.Name, gateway.Host) {
			return fmt.Errorf("a service is named %s, the name of the gateway: give it another", v.Name)
		}
	}
	return nil
}

// sessionsAtOnce is the most sessions that the graph may run at once: the screens of a fanout, or the reviewers of
// an attempt, side by side.
func sessionsAtOnce(nodes []schema.Node) int {
	most := 1
	for _, n := range nodes {
		most = max(most, n.Parallel, len(n.Reviewers))
	}
	return most
}

// sessionGateway is what a sandbox that can hold a session is told of the run's gateway, which it opens the first
// time: before the first such sandbox, after those that an earlier ygg left were stopped. It is nil for a run with no
// role that needs one. The hosts and the services are the sandbox's: a realm that was added since the start is
// held to the same rules. A gateway that could not be opened is not tried again by this ygg.
func (r *Run) sessionGateway(ctx context.Context, hosts []string, svcs []gungnir.Service) ([]gungnir.Gateway, error) {
	s := r.Setup
	if !s.needsGateway {
		return nil, nil // no role needs one
	}
	// A realm is recorded by the run before its sandbox starts, so taking the host out does not let this run go on.
	if err := errors.Join(orNewRun(noProvider("this sandbox's realm", hosts), true), noGatewayName(svcs)); err != nil {
		return nil, err
	}
	if r.gateway == nil {
		if r.gatewayErr != nil {
			return nil, r.gatewayErr
		}
		g, err := s.gateways.Open(ctx, s.Sandbox.Engine, s.Sandbox.Config, filepath.Join(r.Dir, "gateway"), gateway.Options{
			Run: r.State.ID, Sessions: sessionsAtOnce(s.Graph.All()), Needed: true,
			Name: schema.EndpointClaude, Endpoint: s.Config.Endpoints[schema.EndpointClaude], Strict: s.Config.Privacy == "strict",
			Token: s.gatewayToken,
			Say:   r.say, Log: filepath.Join(r.Dir, "gateway.jsonl"), Resume: r.State.Command("run resume"),
		})
		if err != nil {
			err = &GatewayStartError{err}
			if ctx.Err() == nil {
				r.gatewayErr = err
			}
			return nil, err
		}
		r.gateway, r.Gateway = g, &sessions{g, s}
	}
	return []gungnir.Gateway{*r.gateway.Sandbox()}, nil
}

// SayOnce shows line on the terminal, the first time that it is asked to.
func (r *Run) SayOnce(line string) {
	r.sayOnce.Do(func() { r.say(line) })
}

// say shows one line of the run on the terminal.
func (r *Run) say(line string) {
	if r.Say != nil {
		r.Say(line)
	}
}

// gatewayToken gives the gateway the token, as the holder has it at that moment. Its error holds nothing that the
// holder, or the credential's command, wrote.
func (s *Setup) gatewayToken(ctx context.Context) (string, error) {
	token, err := s.credentials.Get(ctx, schema.EndpointClaude)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("the credential of the endpoint %s could not be had from its command or its variable", schema.EndpointClaude)
	}
	return token, nil
}

// GatewayStartError is the gateway of a run that did not start: no sandbox of a session starts without it.
type GatewayStartError struct{ Err error }

func (e *GatewayStartError) Error() string {
	return "the run's gateway did not start: " + e.Err.Error()
}
func (e *GatewayStartError) Unwrap() error { return e.Err }

// sessions is the gateway of a run as the engine asks it, by step.
type sessions struct {
	gateway.Running
	setup *Setup
}

func (g *sessions) Begin(ctx context.Context, _, step string) (GatewaySession, error) {
	st, ok := g.setup.Step(step)
	if !ok { // an error of Odin's own
		return nil, fmt.Errorf("the graph lacks the step %q", step)
	}
	names, err := gatewayModels(st)
	if err != nil || len(names) == 0 {
		return nil, err
	}
	spec, _ := adapters.All.Find(st.Choice.Agent) // a step with an endpoint has an agent that is known
	try, err := g.Running.Begin(ctx, spec.Program, names)
	if err != nil {
		return nil, err
	}
	return pathed{try, g.setup.path(st)}, nil
}

// pathed is a try whose session is told the endpoint's path too.
type pathed struct {
	GatewaySession
	path string
}

func (p pathed) Gateway() *gungnir.SessionGateway {
	gw := *p.GatewaySession.Gateway()
	gw.URL += p.path
	return &gw
}

// path is the path of the endpoint of st, such as /api/v1 at openrouter: the gateway passes on the path of a request
// as it comes, and a program adds only what its protocol says.
func (s *Setup) path(st Step) string {
	u, err := url.Parse(s.Config.Endpoints[st.Endpoint].URL)
	if err != nil { // the config was refused with such an address
		return ""
	}
	return u.Path
}
