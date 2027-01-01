package run

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"

	"github.com/ouroboric-dev/gleipnir/adapters"
	gleipnir "github.com/ouroboric-dev/gleipnir/gateway"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/relay"
	"github.com/ouroboric-dev/odin/internal/services"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// Gateway is the gateways of a run as the sessions know them (changes credential-gateway-claude-code, R18, and
// model-endpoints, R23): one for each endpoint that serves a step. A run with none, which is a run with no step that needs
// one, judges its sessions by the adapters alone.
type Gateway interface {
	// Begin starts one try of the session key, which is of step, at the gateway of the step's endpoint. It returns nil and
	// no error for a step that needs no gateway.
	Begin(ctx context.Context, key, step string) (GatewaySession, error)
	// Small has the gateway of the step's endpoint send one small request of its own, for what the sessions of step ask for.
	Small(ctx context.Context, step string) (*gateway.Small, error)
	// Rejected is closed when an endpoint has rejected its credential, and RejectedAt is then the endpoint.
	Rejected() <-chan struct{}
	RejectedAt() string
	// GivenUp is closed when the gateway of step cannot be started again: its live sessions then end. Those at the others
	// go on, and no session of the run begins any more.
	GivenUp(step string) <-chan struct{}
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
// gateway, and if it does sets the core limit of this process to 0 before anything is asked for a credential, whatever
// the kind of its endpoint: the command of the credential inherits the limit. resumed says that the run goes on, with the realms and the graph that
// it kept.
func (s *Setup) checkGateway(ctx context.Context, resumed bool) error {
	if s.needsGateway = len(s.Endpoints()) > 0; !s.needsGateway {
		return nil
	}
	for _, x := range s.realmList() { // no need of a step: also when the endpoints are spare, or none is left to open
		if err := RefusedRealm(s.Config, x); err != nil {
			return orNewRun(err, resumed)
		}
	}
	needed, spare := s.toOpen()
	for _, name := range slices.Concat(needed, spare) {
		if err := RefusedServer(s.Config.Endpoints[name]); err != nil {
			if slices.Contains(needed, name) {
				return fmt.Errorf("endpoints.%s: %w", name, err)
			}
			s.without(name, err)
		}
	}
	if needed, spare = s.toOpen(); len(needed)+len(spare) == 0 {
		return nil
	}
	if err := s.checkEngine(ctx); err != nil {
		if len(needed) > 0 || ctx.Err() != nil {
			return err
		}
		for _, name := range spare {
			s.without(name, err)
		}
		return nil
	}
	if err := syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{}); err != nil {
		return fmt.Errorf("the core limit cannot be set to 0, so no token is asked for: %w", err)
	}
	return nil
}

// checkEngine is the part of checkGateway that is no endpoint's own.
func (s *Setup) checkEngine(ctx context.Context) error {
	if s.Sandbox == nil {
		return errors.New("a role needs the gateway, and the config has no sandbox section")
	}
	byUmbrella := s.byUmbrella(sortedUnique(slices.Concat(s.projectLeaves(), s.Create)))
	for _, u := range s.umbrellas() { // each alone: two of them may have different services of one name
		svcs, err := services.For(u.node.Umbrella, byUmbrella[u.at], setupLoader{s, u})
		var unmet *services.Unmet // a need that init is still to meet: the sandbox's own check sees its service
		if err != nil && !errors.As(err, &unmet) {
			return u.names(err)
		}
		if err := noTakenName(s.Config.Endpoints, svcs, s.realmList()...); err != nil {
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
	return nil
}

// RefusedRealm says why a run with a gateway does not take the realm r: it opens the host of an endpoint. It is nil for one
// that it takes.
func RefusedRealm(f *schema.Factory, r *realm.Realm) error {
	if r.Pack.Sandbox == nil {
		return nil
	}
	return noModelHost(f.Endpoints, "the realm "+r.Name, r.Pack.Sandbox.Egress)
}

// RefusedService says why a run with a gateway does not take a sandbox with the services of the realm r: one has the name of
// the host of an endpoint, or of a gateway. It is nil when none has.
func RefusedService(f *schema.Factory, r *realm.Realm) error {
	return noTakenName(f.Endpoints, r.Pack.ServiceList(), r)
}

// realmList is the realms of the run, by name.
func (s *Setup) realmList() []*realm.Realm {
	var out []*realm.Realm
	for _, name := range s.Realms.Names() {
		out = append(out, s.Realms.Realms[name])
	}
	return out
}

// RefusedServer says why no gateway could reach the server of e, which is on this machine: there is no place for its
// socket. It is nil for a server elsewhere, and when there is a place.
func RefusedServer(e schema.Endpoint) error {
	if !e.OnThisMachine() {
		return nil
	}
	return relay.Check(runtimeFolder(), aRunID)
}

// runtimeFolder is where the sockets to the servers of this machine are.
func runtimeFolder() string { return os.Getenv("XDG_RUNTIME_DIR") }

// aRunID has the length of every run's id, which a new run has not got yet.
const aRunID = "20260101-000000-000000"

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

// hostOf is the endpoint whose server is at host, "" for none: one that ygg knows, or any other of the config, whether or
// not a step is there.
func hostOf(endpoints map[string]schema.Endpoint, host string) string {
	host = strings.TrimSuffix(host, ".")
	is := func(e schema.Endpoint) bool {
		u, err := url.Parse(e.URL)
		return err == nil && strings.EqualFold(host, u.Hostname())
	}
	for _, name := range []string{schema.EndpointClaude, schema.EndpointOpenRouter} {
		if known, _ := schema.KnownEndpoint(name); is(known) {
			return name
		}
	}
	for _, name := range slices.Sorted(maps.Keys(endpoints)) {
		if is(endpoints[name]) {
			return name
		}
	}
	return ""
}

// noModelHost refuses the hosts of the endpoints: a sandbox reaches one through its gateway alone. The error, which a
// run may keep, names the operator's own server by its endpoint and never by its address.
func noModelHost(endpoints map[string]schema.Endpoint, whose string, hosts []string) error {
	for _, h := range hosts {
		name := hostOf(endpoints, h)
		if name == "" {
			continue
		}
		what, other := "the host of endpoints."+name, "take endpoints."+name+" out of the config, or, if the realm needs something else at that host, serve that under another name; else "
		if _, known := schema.KnownEndpoint(name); known {
			what, other = h, ""
		}
		return fmt.Errorf("%s opens %s to a sandbox, which a run with a gateway reaches through the gateway alone: %stake the host out", whose, what, other)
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

// noTakenName refuses a service with the name of a gateway, or with that of the host of an endpoint, which would stand for
// the model server inside the sandbox. The error names those of realms that have the service.
func noTakenName(endpoints map[string]schema.Endpoint, svcs []gungnir.Service, realms ...*realm.Realm) error {
	for _, v := range svcs {
		var names []string
		for _, r := range realms {
			if _, has := r.Pack.Services[v.Name]; has {
				names = append(names, r.Name)
			}
		}
		whose := "a sandbox has"
		switch len(names) {
		case 0:
		case 1:
			whose = "the realm " + names[0] + " has"
		default:
			whose = "the realms " + strings.Join(names, " and ") + " have"
		}
		if name := hostOf(endpoints, v.Name); name != "" {
			return fmt.Errorf("%[2]s a service with the name of the host of endpoints.%[1]s, which a sandbox reaches through the gateway alone: give it another, or take endpoints.%[1]s out of the config", name, whose)
		}
		if gateway.IsHost(v.Name) {
			return fmt.Errorf("%s a service named %s, and names that begin so are those of the run's gateways: give it another", whose, v.Name)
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

// sessionGateways is what a sandbox whose sessions are of the steps in is told of the run's gateways: those of the
// endpoints of these steps, and of no other. The first time it opens all that the run needs: before the first sandbox that
// can hold a session, after those that an earlier ygg left were stopped. It is nil for a run with no step that needs one.
// The hosts and the services are the sandbox's: a realm that was added since the start is held to the same rules.
// Gateways that could not be opened are not tried again by this ygg.
func (r *Run) sessionGateways(ctx context.Context, hosts []string, svcs []gungnir.Service, in func(Step) bool) ([]gungnir.Gateway, error) {
	s := r.Setup
	if !s.needsGateway {
		return nil, nil // no step needs one
	}
	// A realm is recorded by the run before its sandbox starts, so taking the host out does not let this run go on.
	if err := errors.Join(orNewRun(noModelHost(s.Config.Endpoints, "this sandbox's realm", hosts), true), noTakenName(s.Config.Endpoints, svcs, s.realmList()...)); err != nil {
		return nil, err
	}
	if r.gateways == nil {
		if r.gatewayErr != nil {
			return nil, r.gatewayErr
		}
		g, err := r.openGateways(ctx)
		if err != nil {
			err = &GatewayStartError{err}
			if ctx.Err() == nil {
				r.gatewayErr = err
			}
			return nil, err
		}
		r.gateways, r.Gateway = g, g
	}
	var out []gungnir.Gateway
	for _, name := range r.gateways.names {
		if r.gateways.at[name] != nil && slices.ContainsFunc(s.Steps, func(st Step) bool { return st.Endpoint == name && in(st) }) {
			out = append(out, r.gateways.at[name].Sandbox())
		}
	}
	return out, nil
}

// openGateways opens a gateway for each endpoint of toOpen, and first a socket for each that is a server on this machine,
// so that a socket that cannot be made is refused before a gateway asks for its credential. It says which spare ones the run
// goes on without.
func (r *Run) openGateways(ctx context.Context) (*gateways, error) {
	s := r.Setup
	// The run's lock is held, so what is there is of a ygg that is dead.
	if err := relay.RemoveLeft(runtimeFolder(), r.State.ID); err != nil {
		return nil, err
	}
	needed, spare := s.toOpen()
	g := &gateways{run: r, setup: s, names: slices.Sorted(slices.Values(slices.Concat(needed, spare))), at: map[string]gateway.Running{}, said: map[string]bool{}, rejected: make(chan struct{}), closed: make(chan struct{})}
	var at []gateway.Endpoint
	for _, name := range g.names {
		e := gateway.Endpoint{Name: name, Config: s.Config.Endpoints[name]}
		if slices.Contains(spare, name) {
			e.Without = func(err error) { s.without(name, err) }
		}
		if command, variable := credentials.SourceOf(s.Config, name); len(command) > 0 || variable != "" {
			e.Token = func(ctx context.Context) (string, error) { return s.gatewayToken(ctx, name) }
		}
		address, here, err := gateway.OnThisMachine(e.Config)
		if here && err == nil {
			var socket *relay.Relay
			if socket, err = relay.Start(runtimeFolder(), r.State.ID, address); err == nil {
				g.relays, e.Socket = append(g.relays, socket), socket.Path()
			}
		}
		if err != nil && e.Without != nil {
			e.Without(err)
			continue
		}
		if err != nil {
			return nil, errors.Join(fmt.Errorf("endpoints.%s: %w", name, err), g.close())
		}
		at = append(at, e)
	}
	if len(at) == 0 {
		g.sayWithout()
		return g, nil
	}
	all, err := s.gateways.Open(ctx, s.Sandbox.Engine, s.Sandbox.Config, filepath.Join(r.Dir, "gateway"), gateway.Options{
		Run: r.State.ID, Sessions: sessionsAtOnce(s.Graph.All()), Strict: s.Config.Privacy == "strict",
		Say: r.say, Log: filepath.Join(r.Dir, "gateway.jsonl"), Resume: r.State.Command("run resume"),
	}, at...)
	if err != nil {
		return nil, errors.Join(err, g.close())
	}
	for i, one := range all {
		if one != nil {
			g.at[at[i].Name] = one
			go g.watch(one)
		}
	}
	g.sayWithout()
	return g, nil
}

// hasWork says whether a step at the endpoint name has work left now: a rejection can have sent the work back to it.
func (g *gateways) hasWork(name string) bool {
	done := doneSteps(g.setup.Graph, g.run.State, false)
	return slices.ContainsFunc(g.setup.Steps, func(st Step) bool { return st.Endpoint == name && !done[st.Name] })
}

// sayWithout says, once for each, which spare endpoints are not open. Of one whose step has work again it says nothing: the
// refusal of the step's session does.
func (g *gateways) sayWithout() {
	g.saying.Lock()
	defer g.saying.Unlock()
	for _, name := range slices.Sorted(maps.Keys(g.setup.unopened)) {
		if !g.said[name] && !g.hasWork(name) {
			g.said[name] = true
			g.run.say(fmt.Sprintf("endpoints.%s is not open: %s. Only steps that are done use it, so the run goes on.", name, strings.TrimSuffix(g.setup.unopened[name].Error(), ".")))
		}
	}
}

// StepsLeft are the steps with work from the run's position on that ask a model at an endpoint, without those of the nodes
// that skipped says will not run.
func (r *Run) StepsLeft(skipped func(schema.Node) bool) []Step {
	left := stepsLeft(r.Setup.Graph, r.State, skipped)
	return slices.DeleteFunc(slices.Clone(r.Setup.Steps), func(st Step) bool { return st.Endpoint == "" || !left[st.Name] })
}

// BeforeSessions calls do before the first session that this ygg starts, while those beside it wait. Its error is every
// session's, but for that of an interrupt.
func (r *Run) BeforeSessions(ctx context.Context, do func() error) error {
	b := &r.before
	b.Lock()
	defer b.Unlock()
	if !b.done && ctx.Err() == nil {
		err := do()
		b.done, b.err = ctx.Err() == nil, err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return b.err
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

// gatewayToken gives the gateway of an endpoint its credential, as the holder has it at that moment. Its error holds nothing that the
// holder, or the credential's command, wrote.
func (s *Setup) gatewayToken(ctx context.Context, endpoint string) (string, error) {
	token, err := s.credentials.Get(ctx, endpoint)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("the credential of the endpoint %s could not be had from its command or its variable", endpoint)
	}
	return token, nil
}

// GatewayStartError is the gateway of a run that did not start: no sandbox of a session starts without it.
type GatewayStartError struct{ Err error }

func (e *GatewayStartError) Error() string {
	return "the run's gateway did not start: " + e.Err.Error()
}
func (e *GatewayStartError) Unwrap() error { return e.Err }

// gateways are those of a run, by endpoint, with the sockets to the servers of this machine.
type gateways struct {
	run    *Run
	setup  *Setup
	names  []string // of the endpoints that toOpen gave, sorted
	at     map[string]gateway.Running
	relays []*relay.Relay

	saying sync.Mutex      // what follows, and unopened of setup, once the gateways are open
	said   map[string]bool // the endpoints of which the terminal was told that they are not open

	rejected chan struct{} // closed when one of them says so
	once     sync.Once
	closed   chan struct{}
}

// watch tells the run when the endpoint of one rejects its credential.
func (g *gateways) watch(one gateway.Running) {
	select {
	case <-one.Rejected():
		g.once.Do(func() { close(g.rejected) })
	case <-g.closed:
	}
}

func (g *gateways) Rejected() <-chan struct{} { return g.rejected }

// RejectedAt asks the gateways themselves: a session can have the report of its own before watch has seen it.
func (g *gateways) RejectedAt() string {
	for _, name := range g.names {
		if g.at[name] == nil {
			continue
		}
		select {
		case <-g.at[name].Rejected():
			return name
		default:
		}
	}
	return ""
}

func (g *gateways) GivenUp(step string) <-chan struct{} {
	st, _ := g.setup.Step(step)
	if one := g.at[st.Endpoint]; one != nil {
		return one.GivenUp()
	}
	return nil
}

func (g *gateways) Begin(ctx context.Context, _, step string) (GatewaySession, error) {
	st, ok := g.setup.Step(step)
	if !ok { // an error of Odin's own
		return nil, fmt.Errorf("the graph lacks the step %q", step)
	}
	if err := g.lost(); err != nil {
		return nil, err
	}
	names, err := gatewayModels(st)
	if err != nil || len(names) == 0 {
		return nil, err
	}
	one, err := g.of(st)
	if err != nil {
		return nil, err
	}
	try, err := one.Begin(ctx, programOf(st), names)
	if err != nil {
		return nil, err
	}
	return pathed{try, g.setup.path(st)}, nil
}

// lost is the error of a gateway that cannot be started again and that a step with work left needs: the run cannot end well
// without it, so it stops now and not where the first such step begins. It goes on without any other.
func (g *gateways) lost() error {
	for _, name := range g.names {
		if g.at[name] == nil {
			continue
		}
		err := g.at[name].Lost()
		if err == nil {
			continue
		}
		g.saying.Lock()
		dropped := g.setup.unopened[name] != nil
		if !dropped && !g.hasWork(name) {
			g.setup.without(name, errors.New("its gateway ended and could not be started again"))
			dropped = true
		}
		g.saying.Unlock()
		if !dropped {
			return err
		}
	}
	g.sayWithout()
	return nil
}

// of is the gateway of a step that has an endpoint.
func (g *gateways) of(st Step) (gateway.Running, error) {
	g.saying.Lock()
	defer g.saying.Unlock()
	why := g.setup.unopened[st.Endpoint]
	if one := g.at[st.Endpoint]; one != nil && why == nil {
		return one, nil
	}
	if why == nil {
		why = errors.New("the choice of the endpoints that this ygg started with does not name it")
	}
	return nil, &NotOpenError{fmt.Sprintf("the step %s has work again, and endpoints.%s, where it runs, is not open, since only steps that were done used it: %s. "+
		"What sent the work back is recorded, such as a rejection: do not give it again. "+
		"To open the endpoint and go on, run: %s. To give the step another place, add --serve <endpoint> to that command",
		st.Name, st.Endpoint, strings.TrimSuffix(why.Error(), "."), g.run.State.Command("run resume"))}
}

// NotOpenError is the refusal of a session whose step was done, and its endpoint not opened, when this ygg started.
type NotOpenError struct{ Msg string }

func (e *NotOpenError) Error() string { return e.Msg }

func (g *gateways) Small(ctx context.Context, step string) (*gateway.Small, error) {
	st, _ := g.setup.Step(step)
	names, err := gatewayModels(st)
	if err != nil {
		return nil, err
	}
	if len(names) == 0 { // an error of Odin's own
		return nil, fmt.Errorf("the step %q asks no model at an endpoint", step)
	}
	one, err := g.of(st)
	if err != nil {
		return nil, err
	}
	return one.Small(ctx, programOf(st), names[0], st.Place.Effort)
}

// programOf is the program of the sessions of a step that has an endpoint, whose agent is known.
func programOf(st Step) string {
	spec, _ := adapters.All.Find(st.Choice.Agent)
	return spec.Program
}

// close ends the gateways, and then the sockets that they used.
func (g *gateways) close() error {
	close(g.closed)
	errs := []error{gateway.CloseAll(slices.Collect(maps.Values(g.at)))}
	for _, r := range g.relays {
		errs = append(errs, r.Close())
	}
	return errors.Join(errs...)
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
