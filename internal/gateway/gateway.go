// Package gateway runs the gateways of a run (changes credential-gateway-claude-code, R18, R9 and R10, and
// model-endpoints, R23): for each endpoint a container of Gleipnir's gateway that holds its credential outside the
// sandboxes, all on a network of the run's own. Open starts and feeds them, Begin and End stand around each session, and
// Close removes one. A credential goes to the standard input of its own gateway and nowhere else: no error, line or
// command of this package holds it, or a placeholder.
package gateway

import (
	"bufio"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	gleipnir "github.com/ouroboric-dev/gleipnir/gateway"
	"github.com/ouroboric-dev/gleipnir/sandbox"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/agent"
	"github.com/ouroboric-dev/gungnir/schema"
)

const port = 8443

// smallWait is how long ygg waits for the answer to a small request. The gateway's own limit is five minutes.
const smallWait = 6 * time.Minute

// closing is how long ygg waits for the engine. The end of a gateway and its client has longer: sandbox.EndTimeout.
const closing = 30 * time.Second

// ErrNoReport is wrapped by End when the gateway's report of a session did not come in time.
var ErrNoReport = errors.New("the gateway did not report the session's end in time")

// runID is the form of a run's id, the run package's rule. An empty one would make the filter of what is left match the
// gateway and the network of every run.
var runID = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[0-9a-f]{6}$`)

// ErrGivenUp is wrapped by the error of a gateway that cannot be started again (R21), whose text is the run's message.
var ErrGivenUp = errors.New("the gateway cannot be started again")

var errClosed = errors.New("the gateway is closed")

// Endpoint is an endpoint that a gateway of the run serves.
type Endpoint struct {
	Name   string          // as the config calls it
	Config schema.Endpoint // what the config says of it
	// Socket is the relay's socket for an endpoint on this machine, and "" for any other.
	Socket string
	// Token runs the credential's command, or is nil for an endpoint that needs none. It is called once, after the core
	// limit is 0.
	Token func(context.Context) (string, error)
	// Without, when set, says that the others do without this one: it is told why the endpoint could not be opened, and Open
	// then gives nil in its place.
	Without func(error)
}

// Options are what the gateways of a run have in common.
type Options struct {
	Engine   gleipnir.Engine // EngineOf the run's sandbox driver
	Run      string          // the run's id
	Sessions int             // the most sessions live at once: it sets a gateway's memory, and Begin waits past it
	Strict   bool            // the run's privacy is strict
	// Observe, when set, is given each line of a gateway as it comes, one at a time for each. It must not block, and must
	// not call End or Close.
	Observe func(Line)
	// Say, when set, is given each line that the terminal shows, such as that of a restart. It must not block.
	Say func(string)
	// Log is the file that the gateway's log is added to, gateway.jsonl in the run's folder; "" writes none.
	Log string
	// Resume is the command that goes on with the run, which the message of a gateway that gave up ends with: the
	// run state's own, which can name a project.
	Resume string

	// What tests set.
	now                                           func() time.Time
	beat, refresh, startWait, endWait, rejectWait time.Duration
	writeWait, beginWait, leftWait, leftPoll      time.Duration
	closing, retryWait, goneWait, ending          time.Duration
	smallWait                                     time.Duration
	lookup                                        func(context.Context, string) ([]netip.Addr, error)
	own                                           func(netip.Addr) (bool, error)
	podman                                        func(context.Context, ...string) (string, error)
	start                                         func(context.Context, gleipnir.Engine, gleipnir.Spec) (*process, error)
}

func (o Options) withDefaults() Options {
	for _, d := range []struct {
		to *time.Duration
		is time.Duration
	}{{&o.beat, time.Second}, {&o.refresh, 5 * time.Minute}, {&o.startWait, time.Minute}, {&o.endWait, 10 * time.Second},
		{&o.rejectWait, 20 * time.Second}, {&o.writeWait, 10 * time.Second}, {&o.beginWait, 30 * time.Second},
		{&o.leftWait, 10 * time.Second}, {&o.leftPoll, 500 * time.Millisecond}, {&o.closing, closing},
		{&o.retryWait, time.Second}, {&o.goneWait, 2 * time.Second}, {&o.ending, sandbox.EndTimeout},
		{&o.smallWait, smallWait}} {
		if *d.to == 0 {
			*d.to = d.is
		}
	}
	if o.now == nil {
		o.now = time.Now
	}
	if o.lookup == nil {
		o.lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		}
	}
	if o.own == nil {
		o.own = ownAddress
	}
	if o.podman == nil {
		o.podman = runner(o.Engine)
	}
	if o.start == nil {
		o.start = startGleipnir
	}
	return o
}

// process is a started gateway.
type process struct {
	name    string
	stdin   io.WriteCloser
	stdout  io.Reader
	wait    func() (int, string) // after stdout is read to its end: the exit code and the reason
	remove  func(context.Context) error
	address func(context.Context) (string, error) // the address on the run's network, once it is ready
}

func startGleipnir(ctx context.Context, e gleipnir.Engine, s gleipnir.Spec) (*process, error) {
	g, err := gleipnir.Start(ctx, e, s)
	if err != nil {
		return nil, err
	}
	return &process{name: g.Name, stdin: g.Stdin, stdout: g.Stdout, remove: g.Remove, address: g.Address,
		wait: func() (int, string) { code := g.Wait(); return code, g.Reason() }}, nil
}

// Gateway is the gateway of one endpoint of a run. One that ends is started again at the same address, with the live
// sessions, until ygg gives up (restart.go). The others of the run go on meanwhile.
type Gateway struct {
	o       Options
	at      Endpoint
	network *network
	where   where  // the endpoint
	address string // on the network, which a restart takes again
	log     *journal

	rejected     chan struct{} // closed when the gateway reported the token rejected
	rejectedOnce sync.Once

	givenUp chan struct{} // closed when the gateway cannot be started again; lost is set before
	lost    error

	stop       chan struct{} // closed by Close
	ctx        context.Context
	cancel     context.CancelFunc // ends the calls of a restart and of a look-up
	supervised chan struct{}      // closed when the supervisor left; nil before it runs
	working    sync.WaitGroup

	in sync.Mutex // the writes to the gateway, one at a time, and which start they go to

	mu        sync.Mutex
	gen       *generation         // the last one started; set under in and mu
	sessions  map[string]*Session // the live ones, by name
	count     int
	addresses []string            // of the endpoint; none for one with a socket
	born      time.Time           // of the first start
	ends      []time.Time         // when the gateway ended
	ran       bool                // a session was begun
	stuck     map[string]*process // whose containers could not be removed, by name
	asked     smallLine           // the small request that was asked for
	asks      int                 // how often, since a gateway that is started again is asked too
	answer    chan *Small         // and where its answer goes; nil when none is
	confirms  []Small             // its own requests after a 401 that no session's report has yet, one a minute at most

	slots  chan struct{} // one for each live session
	asking chan struct{} // one small request at a time

	closed   sync.Once
	closeErr error
}

// Open starts a gateway for each endpoint of at, in their order, and returns once each listens and the network was looked
// at. First it sets the core limit of this process to 0, which what starts afterwards inherits, and removes what a killed
// ygg left of the run; a gateway of the run that goes on running is another ygg's, and Open refuses. The credentials and
// the addresses of all endpoints are asked for before anything is made. A start that fails is tried again, three times in
// all; one that cannot be started ends them all. The caller closes each, also when a panic ends it. It opens them after
// the sandboxes that the run recorded were stopped, since one of them holds the old network, and before the first sandbox
// that joins the new one.
func Open(ctx context.Context, o Options, at ...Endpoint) ([]*Gateway, error) {
	o = o.withDefaults()
	if !runID.MatchString(o.Run) {
		return nil, fmt.Errorf("%q is not a run id", o.Run)
	}
	if o.Resume == "" {
		return nil, errors.New("the gateway needs the command that goes on with the run")
	}
	if o.Sessions < 1 {
		return nil, fmt.Errorf("the gateway needs at least one session, not %d", o.Sessions)
	}
	if !slices.ContainsFunc(o.Engine.Env, func(v string) bool {
		host, ok := strings.CutPrefix(v, "CONTAINER_HOST=")
		return ok && host != ""
	}) {
		return nil, errors.New("the gateway needs an engine: its environment has no CONTAINER_HOST")
	}
	if len(at) == 0 {
		return nil, errors.New("no endpoint needs a gateway")
	}
	all := make([]*Gateway, len(at))
	for i, e := range at {
		if slices.ContainsFunc(at[:i], func(b Endpoint) bool { return b.Name == e.Name }) {
			return nil, fmt.Errorf("endpoints.%s has two gateways", e.Name)
		}
		known, isKnown := schema.KnownEndpoint(e.Name)
		if isKnown { // the program has its address
			e.Config.URL = known.URL
		}
		where, err := whereOf(e.Config)
		switch {
		case err != nil:
			return nil, fmt.Errorf("endpoints.%s: %w", e.Name, err)
		case where.socket != (e.Socket != ""):
			return nil, fmt.Errorf("endpoints.%s: a server on this machine is reached through a socket, and no other one is", e.Name)
		case isKnown && e.Token == nil:
			return nil, fmt.Errorf("endpoints.%s needs its credential", e.Name)
		}
		all[i] = &Gateway{o: o, at: e, where: where, rejected: make(chan struct{}), givenUp: make(chan struct{}),
			stop: make(chan struct{}), sessions: map[string]*Session{}, stuck: map[string]*process{},
			slots: make(chan struct{}, o.Sessions), asking: make(chan struct{}, 1)}
	}
	if err := syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{}); err != nil {
		return nil, fmt.Errorf("the core limit cannot be set to 0, so no token is asked for: %w", err)
	}
	if err := removeLeft(ctx, o); err != nil {
		return nil, fmt.Errorf("removing what is left of the run's gateways: %w", err)
	}
	// without leaves out the gateway i, when the others can do without it.
	without := func(i int, why error) bool {
		if all[i].at.Without == nil || ctx.Err() != nil {
			return false
		}
		if lost := (*givenUpError)(nil); errors.As(why, &lost) { // what to do is for a run that stops
			why = errors.New(lost.what)
		}
		all[i].at.Without(why)
		all[i] = nil
		return true
	}
	tokens := make([]string, len(all)) // "" for none
	for i, g := range all {
		var err error
		if tokens[i], err = g.at.token(ctx); err != nil && !without(i, err) {
			return nil, err
		}
	}
	for i, g := range all {
		if g == nil || g.where.socket {
			continue
		}
		var err error
		if g.addresses, err = o.lookUp(ctx, g.at.Name, g.where.name, ""); err != nil {
			o.sayDetail(err)
			if !without(i, err) {
				return nil, err
			}
		}
	}
	if len(started(all)) == 0 {
		return all, nil
	}
	log, err := openLog(o.Log, o.now, tokens)
	if err != nil {
		return nil, err
	}
	network, err := makeNetwork(ctx, o, log, len(started(all)))
	if err != nil {
		return nil, err
	}
	for _, g := range started(all) {
		g.network, g.log = network, log.of(g.at.Name)
		g.ctx, g.cancel = context.WithCancel(context.WithoutCancel(ctx)) // the gateway lives as long as the run, not as ctx
	}
	for i, g := range all {
		if g == nil {
			continue
		}
		if err := g.run(ctx, tokens[i]); err != nil {
			open := started(all) // with this one, whose container may be there
			if !without(i, err) {
				return nil, errors.Join(err, CloseAll(open))
			}
			if err := g.Close(); err != nil {
				return nil, errors.Join(fmt.Errorf("endpoints.%s: closing what was opened: %w", g.at.Name, err), CloseAll(started(all)))
			}
		}
	}
	return all, nil
}

// started is all without those that were left out.
func started(all []*Gateway) []*Gateway {
	return slices.DeleteFunc(slices.Clone(all), func(g *Gateway) bool { return g == nil })
}

// CloseAll closes the gateways side by side, so that one whose engine or client hangs holds up no other.
func CloseAll[G interface{ Close() error }](all []G) error {
	errs := make([]error, len(all))
	var each sync.WaitGroup
	for i, g := range all {
		each.Go(func() { errs[i] = g.Close() })
	}
	each.Wait()
	return errors.Join(errs...)
}

// token asks for the credential, and holds it to the gateway's own rule (R9) before anything is started. The message
// gives neither value nor length.
func (e Endpoint) token(ctx context.Context) (string, error) {
	if e.Token == nil {
		return "", nil
	}
	token, err := e.Token(ctx)
	if err != nil {
		return "", err
	}
	if len(token) < 20 || strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return "", fmt.Errorf("endpoints.%s: its credential is not a token: it needs at least 20 printable ASCII characters and no space", e.Name)
	}
	return token, nil
}

// run starts the gateway on its network and feeds it.
func (g *Gateway) run(ctx context.Context, token string) error {
	// Looked at before the token goes to anything on it.
	if err := g.network.look(ctx); err != nil {
		return err
	}
	// The addresses were judged before the network was made, and the engine can have given it a subnet that holds one.
	if !g.where.socket {
		addresses := make([]netip.Addr, len(g.addresses))
		for i, a := range g.addresses {
			addresses[i] = netip.MustParseAddr(a)
		}
		if err := g.o.judge(ctx, g.at.Name, g.where.name, addresses, g.network.name); err != nil {
			g.o.sayDetail(err)
			return err
		}
	}
	g.working.Add(1)
	go g.feed()
	gen, err := g.first(ctx, token)
	if err != nil {
		return err
	}
	g.supervised = make(chan struct{})
	go g.supervise(gen, token)
	return nil
}

// opening returns the first lines for a gateway: its endpoint, and the addresses of one without a socket.
func (g *Gateway) opening(token string, addresses []string) []command {
	e := &endpointLine{Kind: agent.KindOf(g.at.Name), Strict: g.o.Strict}
	if token != "" {
		e.Credential = &token
	}
	switch _, known := schema.KnownEndpoint(g.at.Name); {
	case known:
	case g.where.socket:
		e.Socket = &socketLine{Path: g.where.path}
	default:
		e.Address = &addressLine{Scheme: g.where.scheme, Name: g.where.name, Port: g.where.port, Path: g.where.path}
	}
	out := []command{{Endpoint: e}}
	if !g.where.socket {
		out = append(out, command{Addresses: addresses})
	}
	return out
}

// write writes one line to the gateway that runs, when there is one.
func (g *Gateway) write(c command) {
	g.in.Lock()
	defer g.in.Unlock()
	g.send(g.gen, c)
}

// send writes one line to gen; the caller holds g.in. A write that fails means a gateway that ends, which read finds. A
// gateway that takes no input would block it for ever, whatever a context says, so its input is closed after a time,
// which ends both.
func (g *Gateway) send(gen *generation, c command) {
	if gen == nil || gen.proc == nil {
		return
	}
	b, err := json.Marshal(c)
	if err != nil {
		return // strings and a boolean alone: it cannot fail
	}
	stuck := time.AfterFunc(g.o.writeWait, func() {
		g.broke(gen, fmt.Errorf("the gateway took no input for %s", g.o.writeWait))
		_ = gen.proc.stdin.Close()
	})
	defer stuck.Stop()
	_, _ = gen.proc.stdin.Write(append(b, '\n'))
}

// broke keeps why ygg ends gen, when ygg is the one that ends it.
func (g *Gateway) broke(gen *generation, why error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if gen.broken == nil {
		gen.broken = why
	}
}

// feed beats for the gateway, which ends without it, and looks up the endpoint's addresses again from time to time. A
// look-up that fails or is refused keeps those of before. A gateway that starts gets no beat before its begins are
// written, since g.in is held for its first lines.
func (g *Gateway) feed() {
	defer g.working.Done()
	beat, refresh := time.NewTicker(g.o.beat), time.NewTicker(g.o.refresh)
	defer beat.Stop()
	defer refresh.Stop()
	if g.where.socket { // the only way to its endpoint
		refresh.Stop()
	}
	// By itself, so that a slow look-up never holds a beat back.
	found := make(chan []string, 1)
	g.working.Add(1)
	go func() {
		defer g.working.Done()
		said := false // a refusal is shown once, until a look-up is good again
		for {
			select {
			case <-refresh.C:
				a, err := g.o.lookUp(g.ctx, g.at.Name, g.where.name, g.network.name)
				if e := (*lookUpError)(nil); errors.As(err, &e) && e.refused && !said && g.o.Say != nil {
					said = true
					g.o.Say("the gateway of " + g.at.Name + " keeps the addresses of before: " + e.text + " (" + e.detail + ")")
				}
				if err == nil {
					said = false
					select {
					case found <- a:
					case <-g.stop:
						return
					}
				}
			case <-g.stop:
				return
			case <-g.givenUp:
				return
			}
		}
	}()
	for {
		select {
		case <-beat.C:
			g.write(command{Beat: true})
		case a := <-found:
			g.mu.Lock()
			changed := !slices.Equal(a, g.addresses)
			g.addresses = a
			g.mu.Unlock()
			if changed {
				g.write(command{Addresses: a})
			}
		case <-g.stop:
			return
		case <-g.givenUp:
			return
		}
	}
}

// read reads gen's lines to the end, then why it ended.
func (g *Gateway) read(gen *generation) {
	defer g.working.Done()
	ready := false
	lines := bufio.NewScanner(gen.proc.stdout)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		l, err := parse(lines.Bytes())
		if err != nil {
			g.broke(gen, err)
			break
		}
		if g.o.Observe != nil {
			g.o.Observe(l)
		}
		g.keep(l)
		switch {
		case l.Ready != nil && !ready:
			ready = true
			close(gen.ready)
		case l.Begun != nil:
			g.of(l.Begun.Name, func(s *Session) {
				g.ran = true
				s.begunOnce.Do(func() { close(s.begun) })
			})
		case l.Answered != nil && l.Answered.Status == 401, l.Cut != nil && l.Cut.Status == 401: // cut: the 401 came, and broke
			g.of(cmp.Or(l.Answered, l.Cut).Name, func(s *Session) { s.unauthorized.Store(true) })
		case l.Small != nil && !l.Small.Confirms:
			g.mu.Lock()
			// The answer to a request that nobody waits for any more can come while ygg waits for the next one.
			if g.answer != nil && g.asked == (smallLine{Model: l.Small.Model, Program: l.Small.Program, Effort: l.Small.Effort}) {
				g.answer <- l.Small // it holds one, and the next line finds none
				g.answer = nil
			}
			g.mu.Unlock()
		case l.Ended != nil:
			g.of(l.Ended.Name, func(s *Session) {
				select {
				case s.ended <- l.Ended:
				default:
				}
			})
		}
	}
	if err := lines.Err(); err != nil {
		g.broke(gen, fmt.Errorf("reading the gateway's lines: %w", err))
	}
	// A line that ygg does not know, or one too long: the gateway ends with its input, and the rest is not read.
	_ = gen.proc.stdin.Close()
	_, _ = io.Copy(io.Discard, gen.proc.stdout)
	code, reason := gen.proc.wait()
	g.mu.Lock()
	defer g.mu.Unlock()
	gen.why = fmt.Errorf("the gateway ended: %s (exit code %d)", reason, code)
	gen.reason = fmt.Sprintf("%s, exit code %d", reason, code)
	if gen.broken != nil {
		gen.why, gen.reason = gen.broken, gen.broken.Error()
	}
	close(gen.gone)
}

// of calls do with the live session name, when there is one.
func (g *Gateway) of(name string, do func(*Session)) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if s := g.sessions[name]; s != nil {
		do(s)
	}
}

// Sandbox is the gateway as a sandbox that can hold a session is told of it.
func (g *Gateway) Sandbox() gungnir.Gateway {
	return gungnir.Gateway{Network: g.network.name, Name: Host(g.at.Name), Port: port}
}

// Session is one try of a session, from its begin to its end.
type Session struct {
	g                  *Gateway
	name, placeholder  string
	program            string
	models             []string
	restarted          bool // the gateway ended while it was live, under g.mu
	begun              chan struct{}
	begunOnce          sync.Once
	ended              chan *Ended
	unauthorized, over atomic.Bool
	seen               Report // what the lines said of it, under g.mu
	signed             chan struct{}
}

// Signed is closed when an answer to the session held signed reasoning that its program would not send back (R19).
func (s *Session) Signed() <-chan struct{} { return s.signed }

// Begin gives a session a name and a placeholder of its own, tells the gateway, and returns once the gateway accepts
// the placeholder. The session starts after that, and End follows it whatever way it ends. With Sessions of them live it
// waits for one to end, and while the gateway is down it waits for the next one. program is the session's program, as
// agent.Spec names it. A session at any endpoint but claude may ask for one model alone.
func (g *Gateway) Begin(ctx context.Context, program string, models []string) (*Session, error) {
	if len(models) == 0 || slices.ContainsFunc(models, func(m string) bool { return !isName(m) }) {
		return nil, fmt.Errorf("a session of the gateway needs its models, each with a name of at most %d bytes", MaxName)
	}
	if !g.serves(program) || g.at.Name != schema.EndpointClaude && len(models) != 1 {
		return nil, fmt.Errorf("the endpoint %s serves no session of the program %q with %d models", g.at.Name, program, len(models))
	}
	var random [16]byte
	_, _ = rand.Read(random[:])
	select {
	case g.slots <- struct{}{}:
	case <-g.givenUp:
		return nil, g.lost
	case <-g.stop:
		return nil, errClosed
	case <-ctx.Done():
		return nil, fmt.Errorf("the gateway did not begin the session: %w", ctx.Err())
	}
	s := &Session{g: g, placeholder: base64.RawURLEncoding.EncodeToString(random[:]), program: program,
		models: slices.Clone(models), begun: make(chan struct{}), ended: make(chan *Ended, 1), signed: make(chan struct{})}
	g.log.secret(s.placeholder)
	if err := g.add(s); err != nil {
		<-g.slots
		return nil, err
	}
	limit := time.NewTimer(g.o.beginWait)
	defer limit.Stop()
	// given ends a session that was not waited for to its begun.
	given := func(why error) (*Session, error) {
		s.over.Store(true)
		g.write(command{End: &Begun{Name: s.name}})
		g.forget(s)
		return nil, fmt.Errorf("the gateway did not begin the session%w", why)
	}
	for {
		select {
		case <-s.begun:
			return s, nil
		case <-g.givenUp:
			g.forget(s)
			return nil, g.lost
		case <-g.stop:
			g.forget(s)
			return nil, errClosed
		case <-ctx.Done():
			return given(fmt.Errorf(": %w", ctx.Err()))
		case <-limit.C:
			if !g.up() { // a restart has a limit of its own
				limit.Reset(g.o.beginWait)
				continue
			}
			return given(fmt.Errorf(" within %s", g.o.beginWait))
		}
	}
}

// MaxName is how many bytes the name of a model may have, as the endpoint gets it. The gateway ends, for every session, at a
// line with a longer one (ruling 73).
const MaxName = 200

func isName(model string) bool {
	return model != "" && len(model) <= MaxName && utf8.ValidString(model) // a byte that is not valid would be written as three
}

// efforts are the words that the config has for a server, as the server gets them.
var efforts = []string{"", "none", "low", "medium", "high"}

// serves says whether program can speak to the endpoint. The gateway ends, for every session, at a line with another one.
func (g *Gateway) serves(program string) bool {
	if g.at.Name == schema.EndpointClaude {
		return program == "claude-code"
	}
	return program == "opencode" || program == "pi"
}

// Small has the gateway send one small request of its own (change model-endpoints, R20): model is its name at the
// endpoint, and effort the config's word, "" for none. It can take five minutes, since a server may load the model first.
// The error is that of a gateway that gave no answer; what the endpoint said is in Small. A gateway that ends meanwhile is
// started again, and asked again. Small.Lost counts the times without an answer. With an error after it was asked, Small
// holds it alone.
func (g *Gateway) Small(ctx context.Context, program, model, effort string) (*Small, error) {
	if effort == "off" {
		effort = "none" // as the server gets it
	}
	if !isName(model) || !g.serves(program) || !slices.Contains(efforts, effort) {
		return nil, fmt.Errorf("the endpoint %s takes no small request for the model %.250q of the program %q with the effort %q", g.at.Name, model, program, effort)
	}
	select {
	case g.asking <- struct{}{}:
		defer func() { <-g.asking }()
	case <-ctx.Done():
		return nil, fmt.Errorf("waiting for another small request: %w", ctx.Err())
	}
	answer, line := make(chan *Small, 1), smallLine{Model: model, Program: program, Effort: effort}
	expect := func(c chan *Small) { g.mu.Lock(); defer g.mu.Unlock(); g.asked, g.asks, g.answer = line, 1, c }
	defer expect(nil)
	g.in.Lock()
	expect(answer) // from here on a gateway that is started again is asked too (spawn)
	gen := g.gen
	g.send(gen, command{Small: &line})
	g.in.Unlock()
	limit := time.NewTimer(g.o.smallWait)
	defer limit.Stop()
	asks := func() int { g.mu.Lock(); defer g.mu.Unlock(); return g.asks }
	var why error
	for why == nil {
		select {
		case a := <-answer:
			a.Lost = asks() - 1
			return a, nil
		case <-g.givenUp:
			why = g.lost
		case <-g.stop:
			why = errClosed
		case <-limit.C:
			g.mu.Lock()
			now := g.gen
			g.mu.Unlock()
			if now != gen || !g.up() { // a restart has a limit of its own, and the next gateway has all the time again
				gen = now
				limit.Reset(g.o.smallWait)
				continue
			}
			why = fmt.Errorf("the gateway did not answer for the small request within %s", g.o.smallWait)
		case <-ctx.Done():
			why = fmt.Errorf("waiting for the small request: %w", ctx.Err())
		}
	}
	select {
	case a := <-answer: // it came at the same moment
		a.Lost = asks() - 1
		return a, nil
	default:
		return &Small{Lost: asks()}, why
	}
}

// add names a session and writes its begin, both under g.in, so that a gateway that is starting gets the begin once.
func (g *Gateway) add(s *Session) error {
	g.in.Lock()
	defer g.in.Unlock()
	select {
	case <-g.givenUp:
		return g.lost
	case <-g.stop:
		return errClosed
	default:
	}
	g.mu.Lock()
	g.count++
	s.name = "s" + strconv.Itoa(g.count)
	g.sessions[s.name] = s
	g.mu.Unlock()
	g.send(g.gen, s.begin())
	return nil
}

func (s *Session) begin() command {
	return command{Begin: &beginLine{Placeholder: s.placeholder, Name: s.name, Program: s.program, Models: s.models}}
}

func (g *Gateway) forget(s *Session) {
	g.mu.Lock()
	_, live := g.sessions[s.name]
	delete(g.sessions, s.name)
	g.mu.Unlock()
	if live {
		g.log.forget(s.name)
		<-g.slots
	}
}

// Gateway is what the session is given: the gateway's address and its placeholder.
func (s *Session) Gateway() *gungnir.SessionGateway {
	return &gungnir.SessionGateway{URL: "http://" + net.JoinHostPort(Host(s.g.at.Name), strconv.Itoa(port)), Placeholder: s.placeholder}
}

// End takes the session's placeholder and returns the gateway's report. It waits 10 seconds for it, and 20 for a
// session that had a 401, since the gateway then asks the provider about the token first (R9, R12). The report says
// nothing of a connection that broke at claude: that "cut" is in the Report of Finish.
func (s *Session) End(ctx context.Context) (*Ended, error) {
	if !s.over.CompareAndSwap(false, true) {
		return nil, errors.New("the session was ended before")
	}
	g := s.g
	defer g.forget(s)
	g.in.Lock()
	gen := g.gen
	g.send(gen, command{End: &Begun{Name: s.name}})
	g.in.Unlock()
	// came returns the report when it is there, and else err: it may have come at the same moment as what ends the wait.
	came := func(err error) (*Ended, error) {
		select {
		case e := <-s.ended:
			return e, nil
		default:
			return nil, err
		}
	}
	from := time.Now()
	wait := time.NewTimer(g.o.endWait)
	defer wait.Stop()
	for {
		select {
		case e := <-s.ended:
			return e, nil
		case <-gen.gone:
			select {
			case <-g.givenUp:
				return came(g.lost)
			default:
				return came(gen.why)
			}
		case <-g.givenUp: // the client of the last start may never end
			return came(g.lost)
		case <-wait.C:
			if rest := g.o.rejectWait - time.Since(from); s.unauthorized.Load() && rest > 0 {
				wait.Reset(rest)
				continue
			}
			return came(ErrNoReport)
		case <-ctx.Done():
			return came(fmt.Errorf("waiting for the gateway's report: %w", ctx.Err()))
		}
	}
}

// Close ends the gateway and removes its container, and with the last one of the run their network. The sandboxes that
// joined the network are stopped before. It does its work also when the run's context has ended. A second Close returns what the first did.
func (g *Gateway) Close() error {
	g.closed.Do(func() { g.closeErr = g.shut() })
	return g.closeErr
}

// shut does the work of Close. Each thing that it waits for has a limit, so an engine that does not answer, or a client
// that does not end, holds nothing up.
func (g *Gateway) shut() error {
	var errs []error
	close(g.stop)
	g.cancel()
	if g.supervised != nil {
		select {
		case <-g.supervised:
		case <-time.After(g.o.closing):
			errs = append(errs, errors.New("the gateway's restart did not end"))
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), g.o.ending)
	defer cancel()
	g.in.Lock()
	gen := g.gen
	g.in.Unlock()
	if gen != nil {
		_ = g.remove(ctx, gen) // removeAgain reports it
	}
	errs = append(errs, g.removeAgain(ctx))
	idle := make(chan struct{})
	go func() { defer close(idle); g.working.Wait() }()
	select {
	case <-idle:
	case <-ctx.Done():
		errs = append(errs, errors.New("the gateway's client did not end"))
	}
	g.log.end()
	return errors.Join(append(errs, g.network.leave())...)
}

// GivenUp is closed when the gateway cannot be started again (R21): every live session then ends.
func (g *Gateway) GivenUp() <-chan struct{} { return g.givenUp }

// Lost is why the gateway cannot be started again, and nil while it can.
func (g *Gateway) Lost() error {
	select {
	case <-g.givenUp:
		return g.lost
	default:
		return nil
	}
}

// Rejected is closed when the gateway reports that the provider rejected the token (R12).
func (g *Gateway) Rejected() <-chan struct{} { return g.rejected }

// Report is all that the gateway said of one session, which is what it is judged by (R19).
type Report struct {
	Ended       *Ended   // the gateway's own report; nil when none came
	Last        *Answer  // the last answer: of Ended, and of the lines when there is no report; none that a session left before it came
	Sent        []Sent   // each request that was sent, at an endpoint that is not claude, also before a restart
	Confirms    []Small  // the gateway's own requests after a 401: the first session that finishes after one has it
	Refused     []Answer // the refusals of the session's requests
	CountFailed []Answer // the requests to count tokens that the provider did not answer well
	// The refusals and failed counts past the 200 of each that are kept.
	RefusedLeft, CountFailedLeft int
	Asked                        bool  // the session sent a request, HEAD /api/hello aside
	Cut                          bool  // a connection to the provider broke, and no later answer of the session followed
	Stranger                     bool  // a request with no live placeholder came while the session ran
	Signed                       bool  // an answer held signed reasoning that its program does not send back
	Rejected                     bool  // the token was rejected
	Left                         bool  // a request had no answer when the session left it, and no other one was answered after. Never at claude
	NoReport                     bool  // the gateway lives, and its report did not come in time
	Gone                         error // why the gateway ended or does not know the session
	Died                         error // the gateway ended while the session ran, and no later answer followed
	Restarted                    bool  // it did so once at least, also when answers followed: a request may have no line
}

// Sent is a request that was sent. Past the first 200 of a session it is the sum of N of them, with one status and with
// the same figures known: then its Status, Size and Spent alone are set.
type Sent struct {
	Answer
	N int
}

// addSent adds a to all, so that no request is lost and all has a bound.
func addSent(all []Sent, a Answer) []Sent {
	if len(all) < reportKept {
		return append(all, Sent{a, 1})
	}
	var spent Spent // of its own, since a sum is added to
	if a.Spent != nil {
		if t := a.Spent.Tokens; t != nil && t.Input+t.Output > 0 { // no answer has none: a server that says 0 says nothing
			spent.Tokens = new(*t)
		}
		if c := a.Spent.Cost; c != nil {
			spent.Cost = new(*c)
		}
	}
	for i := range all[reportKept:] {
		sum := &all[reportKept+i]
		if sum.Status != a.Status || (sum.Spent.Tokens == nil) != (spent.Tokens == nil) || (sum.Spent.Cost == nil) != (spent.Cost == nil) {
			continue
		}
		sum.N++
		sum.Size += a.Size
		if t := spent.Tokens; t != nil {
			sum.Spent.Tokens.Input += t.Input
			sum.Spent.Tokens.Cached += t.Cached
			sum.Spent.Tokens.CacheWrite += t.CacheWrite
			sum.Spent.Tokens.Output += t.Output
		}
		if c := spent.Cost; c != nil {
			*sum.Spent.Cost += *c
		}
		return all
	}
	return append(all, Sent{Answer{Status: a.Status, Size: a.Size, Spent: &spent}, 1})
}

// left says of an answered line that its session went away before an answer came: at an endpoint that is not claude, the
// program then reports what it sent, and no status.
func (a *Answer) left() bool { return a.Size > 0 && a.Status == 0 }

// The paths that are never the last answer of a session (R19).
const (
	countPath = "/v1/messages/count_tokens"
	helloPath = "/api/hello"
)

// reportKept is how many refusals, and how many failed counts, a session's report keeps.
const reportKept = 200

func bounded(kept []Answer, left int, a Answer) ([]Answer, int) {
	if len(kept) >= reportKept {
		return kept, left + 1
	}
	return append(kept, a), left
}

// keep takes what a line says of the sessions.
func (g *Gateway) keep(l Line) {
	if l.Rejected != nil {
		g.rejectedOnce.Do(func() { close(g.rejected) })
		return
	}
	if l.Signed != nil {
		g.of(l.Signed.Name, func(s *Session) {
			if !s.seen.Signed { // a gateway that was started again can say it once more
				close(s.signed)
			}
			s.seen.Signed = true
		})
		return
	}
	g.log.line(l)
	if l.Small != nil && l.Small.Confirms {
		g.mu.Lock()
		g.confirms = append(g.confirms, *l.Small)
		g.mu.Unlock()
		return
	}
	a, refused, cut := l.Answered, false, false
	switch {
	case l.Refused != nil:
		a, refused = l.Refused, true
	case l.Cut != nil:
		a, cut = l.Cut, true
	}
	if a == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if a.Name == "" {
		for _, s := range g.sessions {
			s.seen.Stranger = true
		}
		return
	}
	s := g.sessions[a.Name]
	if s == nil || a.Path == helloPath {
		return
	}
	s.seen.Asked = true
	if a.Size > 0 { // it was sent, and the endpoint is not claude
		s.seen.Sent = addSent(s.seen.Sent, *a)
	}
	if refused {
		s.seen.Refused, s.seen.RefusedLeft = bounded(s.seen.Refused, s.seen.RefusedLeft, *a)
	}
	if !refused && !cut && a.left() {
		s.seen.Left = true
		return
	}
	if a.Path == countPath {
		if !refused && !cut && a.Status >= 400 {
			s.seen.CountFailed, s.seen.CountFailedLeft = bounded(s.seen.CountFailed, s.seen.CountFailedLeft, *a)
		}
		return
	}
	if !cut {
		s.seen.Died = nil // the session went on after the gateway ended
		s.seen.Left = false
	}
	s.seen.Cut = cut
	if !cut || a.Size > 0 { // a cut with a size says what the provider answered
		last := *a
		s.seen.Last = &last
	}
}

// Finish ends the session, as End does, and returns all that the gateway said of it.
func (s *Session) Finish(ctx context.Context) Report {
	g := s.g
	ended, err := s.End(ctx)
	g.mu.Lock()
	r, restarted := s.seen, s.restarted
	r.Confirms, g.confirms = g.confirms, nil
	r.Restarted = restarted
	g.mu.Unlock()
	select {
	case <-g.rejected:
		r.Rejected = true
	default:
	}
	switch {
	case errors.Is(err, ErrNoReport):
		r.NoReport = true
	case err != nil:
		r.Gone = err
	case ended.Unknown:
		r.Gone = errors.New("the gateway does not know the session")
	default:
		r.Ended = ended
		// A gateway that was started again knows no answer of the one before it.
		switch last := ended.Last; {
		case last == nil && !restarted:
			r.Last = nil
		case last != nil && !(last.left() && !last.Cut):
			r.Last = last
		}
		for _, c := range ended.Counts {
			r.Asked = r.Asked || c.Path != helloPath
		}
	}
	return r
}
