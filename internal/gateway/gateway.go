// Package gateway runs the gateway of a run (change credential-gateway-claude-code, R18, R9 and R10): the container of
// Gleipnir's gateway that holds Claude Code's token outside the sandboxes, on a network of the run's own. Open starts
// and feeds it, Begin and End stand around each session, and Close removes it. The token goes to the gateway's standard
// input and nowhere else: no error, line or command of this package holds it, or a placeholder.
package gateway

import (
	"bufio"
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

	gleipnir "github.com/ouroboric-dev/gleipnir/gateway"
	"github.com/ouroboric-dev/gungnir"
)

const (
	name     = "ygg-gateway" // by which a sandbox reaches the gateway
	port     = 8443
	provider = "api.anthropic.com"
)

// closing is how long Close waits for the gateway and for the engine.
const closing = 30 * time.Second

// ErrNoReport is wrapped by End when the gateway's report of a session did not come in time.
var ErrNoReport = errors.New("the gateway did not report the session's end in time")

// runID is the form of a run's id, the run package's rule. An empty one would make the filter of what is left match the
// gateway and the network of every run.
var runID = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[0-9a-f]{6}$`)

// ErrGivenUp is wrapped by the error of a gateway that cannot be started again (R21). Nothing returns it yet: the
// restarts and their limit are credential-gateway-claude-code-T021.
var ErrGivenUp = errors.New("the gateway cannot be started again")

var errClosed = errors.New("the gateway is closed")

// Options say which gateway a run needs.
type Options struct {
	Engine   gleipnir.Engine // EngineOf the run's sandbox driver
	Run      string          // the run's id
	Sessions int             // the most sessions that can be live at once: it sets the gateway's memory
	Needed   bool            // a role of the run's graph needs a gateway; without it Open does nothing
	// Token runs the credential's command. It is called once, after the core limit is 0.
	Token func(context.Context) (string, error)
	// Observe, when set, is given each line of the gateway as it comes, one at a time. It must not block, and must not
	// call End or Close.
	Observe func(Line)

	// What tests set.
	beat, refresh, startWait, endWait, rejectWait time.Duration
	writeWait, beginWait, leftWait, leftPoll      time.Duration
	lookup                                        func(context.Context, string) ([]netip.Addr, error)
	podman                                        func(context.Context, ...string) (string, error)
	start                                         func(context.Context, gleipnir.Engine, gleipnir.Spec) (*process, error)
}

func (o Options) withDefaults() Options {
	for _, d := range []struct {
		to *time.Duration
		is time.Duration
	}{{&o.beat, time.Second}, {&o.refresh, 5 * time.Minute}, {&o.startWait, time.Minute}, {&o.endWait, 10 * time.Second},
		{&o.rejectWait, 20 * time.Second}, {&o.writeWait, 10 * time.Second}, {&o.beginWait, 30 * time.Second},
		{&o.leftWait, 10 * time.Second}, {&o.leftPoll, 500 * time.Millisecond}} {
		if *d.to == 0 {
			*d.to = d.is
		}
	}
	if o.lookup == nil {
		o.lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		}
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
	name   string
	stdin  io.WriteCloser
	stdout io.Reader
	wait   func() (int, string) // after stdout is read to its end: the exit code and the reason
	remove func(context.Context) error
}

func startGleipnir(ctx context.Context, e gleipnir.Engine, s gleipnir.Spec) (*process, error) {
	g, err := gleipnir.Start(ctx, e, s)
	if err != nil {
		return nil, err
	}
	return &process{name: g.Name, stdin: g.Stdin, stdout: g.Stdout, remove: g.Remove,
		wait: func() (int, string) { code := g.Wait(); return code, g.Reason() }}, nil
}

// Gateway is the gateway of a run. A nil Gateway is that of a run that needs none.
type Gateway struct {
	o       Options
	network string
	proc    *process

	ready chan struct{}
	dead  chan struct{} // closed when the gateway ended; why is set before
	why   error

	rejected     chan struct{} // closed when the gateway reported the token rejected
	rejectedOnce sync.Once

	stop    chan struct{} // closed by Close
	working sync.WaitGroup

	in sync.Mutex // the writes to the gateway, one at a time

	mu       sync.Mutex
	sessions map[string]*Session // the live ones, by name
	count    int
	broken   error // a line that ygg does not know

	closed   sync.Once
	closeErr error
}

// Open starts the gateway of a run and returns once it listens and its network was looked at. It returns nil when the
// run needs none. First it sets the core limit of this process to 0, which what starts afterwards inherits, and removes
// what a killed ygg left of the run; a gateway of the run that goes on running is another ygg's, and Open refuses. The
// token and the addresses of the provider are asked for before anything is made. The caller closes the gateway, also
// when a panic ends it. It opens it after the sandboxes that the run recorded were stopped, since one of them holds the
// old network, and before the first sandbox that joins the new one.
func Open(ctx context.Context, o Options) (*Gateway, error) {
	if !o.Needed {
		return nil, nil //nolint:nilnil // a run with no such role has no gateway, and every method takes nil
	}
	o = o.withDefaults()
	if !runID.MatchString(o.Run) {
		return nil, fmt.Errorf("%q is not a run id", o.Run)
	}
	if !slices.ContainsFunc(o.Engine.Env, func(v string) bool {
		host, ok := strings.CutPrefix(v, "CONTAINER_HOST=")
		return ok && host != ""
	}) {
		return nil, errors.New("the gateway needs an engine: its environment has no CONTAINER_HOST")
	}
	if err := syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{}); err != nil {
		return nil, fmt.Errorf("the core limit cannot be set to 0, so the token is not asked for: %w", err)
	}
	if err := removeLeft(ctx, o); err != nil {
		return nil, fmt.Errorf("removing what is left of the run's gateway: %w", err)
	}
	token, err := o.Token(ctx)
	if err != nil {
		return nil, err
	}
	// The gateway's own rule (R9), checked before anything is started. The message gives neither value nor length.
	if len(token) < 20 || strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return nil, errors.New("credentials.claude is not a token: it needs at least 20 printable ASCII characters and no space")
	}
	addresses, err := resolve(ctx, o.lookup)
	if err != nil {
		return nil, err
	}

	g := &Gateway{o: o, network: "ygg-gw-" + o.Run, ready: make(chan struct{}), dead: make(chan struct{}),
		rejected: make(chan struct{}), stop: make(chan struct{}), sessions: map[string]*Session{}}
	if _, err := o.podman(ctx, "network", "create", "--internal", "--label", gleipnir.Label+"="+o.Run, g.network); err != nil {
		if ctx.Err() != nil {
			// The engine may have made the network although the call was cancelled.
			after, cancel := context.WithTimeout(context.WithoutCancel(ctx), closing)
			defer cancel()
			err = errors.Join(err, removeLeft(after, o))
		}
		return nil, err
	}
	if err := g.run(ctx, token, addresses); err != nil {
		return nil, errors.Join(err, g.Close())
	}
	return g, nil
}

// run starts the gateway on its network and feeds it.
func (g *Gateway) run(ctx context.Context, token string, addresses []string) error {
	// Looked at before the token goes to anything on it.
	if err := lookAt(ctx, g.o.podman, g.network); err != nil {
		return err
	}
	proc, err := g.o.start(ctx, g.o.Engine, gleipnir.Spec{Run: g.o.Run, Network: g.network, Name: name, Port: port,
		Sessions: g.o.Sessions})
	if err != nil {
		return err
	}
	g.proc = proc
	g.working.Add(2)
	go g.read()
	g.write(command{Token: token})
	g.write(command{Addresses: addresses})
	go g.feed(context.WithoutCancel(ctx), addresses) // it lives as long as the gateway, not as ctx
	wait := time.NewTimer(g.o.startWait)
	defer wait.Stop()
	select {
	case <-g.ready:
	case <-g.dead:
		return g.why
	case <-wait.C:
		return fmt.Errorf("the gateway was not ready within %s", g.o.startWait)
	case <-ctx.Done():
		return fmt.Errorf("the gateway was not ready: %w", ctx.Err())
	}
	// And again before the first sandbox joins it (R18).
	return lookAt(ctx, g.o.podman, g.network, proc.name)
}

// resolve returns the provider's IPv4 addresses.
func resolve(ctx context.Context, lookup func(context.Context, string) ([]netip.Addr, error)) ([]string, error) {
	all, err := lookup(ctx, provider)
	var out []string
	for _, a := range all {
		if a = a.Unmap(); a.Is4() {
			out = append(out, a.String())
		}
	}
	switch {
	case err != nil:
		return nil, fmt.Errorf("looking up %s: %w", provider, err)
	case len(out) == 0:
		return nil, fmt.Errorf("%s has no IPv4 address", provider)
	}
	return out, nil
}

// write writes one line. A write that fails means a gateway that ends, which read finds. A gateway that takes no input
// would block it for ever, whatever a context says, so its input is closed after a time, which ends both.
func (g *Gateway) write(c command) {
	b, err := json.Marshal(c)
	if err != nil {
		return // strings and a boolean alone: it cannot fail
	}
	g.in.Lock()
	defer g.in.Unlock()
	stuck := time.AfterFunc(g.o.writeWait, func() {
		g.mu.Lock()
		if g.broken == nil {
			g.broken = fmt.Errorf("the gateway took no input for %s", g.o.writeWait)
		}
		g.mu.Unlock()
		_ = g.proc.stdin.Close()
	})
	defer stuck.Stop()
	_, _ = g.proc.stdin.Write(append(b, '\n'))
}

// feed beats for the gateway, which ends without it, and looks up the provider's addresses again from time to time. A
// look-up that fails keeps those of before.
func (g *Gateway) feed(parent context.Context, addresses []string) {
	defer g.working.Done()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	beat, refresh := time.NewTicker(g.o.beat), time.NewTicker(g.o.refresh)
	defer beat.Stop()
	defer refresh.Stop()
	// By itself, so that a slow look-up never holds a beat back.
	found := make(chan []string, 1)
	g.working.Add(1)
	go func() {
		defer g.working.Done()
		for {
			select {
			case <-refresh.C:
				if a, err := resolve(ctx, g.o.lookup); err == nil {
					select {
					case found <- a:
					case <-g.stop:
						return
					}
				}
			case <-g.stop:
				cancel()
				return
			case <-g.dead:
				return
			}
		}
	}()
	g.write(command{Beat: true})
	for {
		select {
		case <-beat.C:
			g.write(command{Beat: true})
		case a := <-found:
			if !slices.Equal(a, addresses) {
				addresses = a
				g.write(command{Addresses: a})
			}
		case <-g.stop:
			return
		case <-g.dead:
			return
		}
	}
}

// read reads the gateway's lines to the end, then why it ended.
func (g *Gateway) read() {
	defer g.working.Done()
	ready := false
	lines := bufio.NewScanner(g.proc.stdout)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		l, err := parse(lines.Bytes())
		if err != nil {
			g.mu.Lock()
			g.broken = err
			g.mu.Unlock()
			break
		}
		if g.o.Observe != nil {
			g.o.Observe(l)
		}
		g.keep(l)
		switch {
		case l.Ready != nil && !ready:
			ready = true
			close(g.ready)
		case l.Begun != nil:
			g.of(l.Begun.Name, func(s *Session) { s.begunOnce.Do(func() { close(s.begun) }) })
		case l.Answered != nil && l.Answered.Status == 401:
			g.of(l.Answered.Name, func(s *Session) { s.unauthorized.Store(true) })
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
		g.mu.Lock()
		g.broken = fmt.Errorf("reading the gateway's lines: %w", err)
		g.mu.Unlock()
	}
	// A line that ygg does not know, or one too long: the gateway ends with its input, and the rest is not read.
	_ = g.proc.stdin.Close()
	_, _ = io.Copy(io.Discard, g.proc.stdout)
	code, reason := g.proc.wait()
	g.mu.Lock()
	defer g.mu.Unlock()
	g.why = fmt.Errorf("the gateway ended: %s (exit code %d)", reason, code)
	if g.broken != nil {
		g.why = g.broken
	}
	close(g.dead)
}

// of calls do with the live session name, when there is one.
func (g *Gateway) of(name string, do func(*Session)) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if s := g.sessions[name]; s != nil {
		do(s)
	}
}

// Sandbox is the gateway as a sandbox that can hold a session is told of it, or nil.
func (g *Gateway) Sandbox() *gungnir.Gateway {
	if g == nil {
		return nil
	}
	return &gungnir.Gateway{Network: g.network, Name: name, Port: port}
}

// Session is one try of a session, from its begin to its end.
type Session struct {
	g                  *Gateway
	name, placeholder  string
	begun              chan struct{}
	begunOnce          sync.Once
	ended              chan *Ended
	unauthorized, over atomic.Bool
	seen               Report // what the lines said of it, under g.mu
}

// Begin gives a session a name and a placeholder of its own, tells the gateway, and returns once the gateway accepts
// the placeholder. The session starts after that, and End follows it whatever way it ends.
func (g *Gateway) Begin(ctx context.Context, models []string) (*Session, error) {
	if g == nil {
		return nil, errors.New("this run has no gateway")
	}
	// The program ends the gateway, for every session, at a begin that names no model.
	if len(models) == 0 || slices.Contains(models, "") {
		return nil, errors.New("a session of the gateway needs its models, each with a name")
	}
	var random [16]byte
	_, _ = rand.Read(random[:])
	select {
	case <-g.dead:
		return nil, g.why
	case <-g.stop:
		return nil, errClosed
	default:
	}
	g.mu.Lock()
	g.count++
	s := &Session{g: g, name: "s" + strconv.Itoa(g.count), placeholder: base64.RawURLEncoding.EncodeToString(random[:]),
		begun: make(chan struct{}), ended: make(chan *Ended, 1)}
	g.sessions[s.name] = s
	g.mu.Unlock()
	g.write(command{Begin: &beginLine{Placeholder: s.placeholder, Name: s.name, Models: models}})
	limit := time.NewTimer(g.o.beginWait)
	defer limit.Stop()
	// given ends a session that was not waited for to its begun.
	given := func(why error) (*Session, error) {
		g.write(command{End: &Begun{Name: s.name}})
		g.forget(s)
		return nil, fmt.Errorf("the gateway did not begin the session%w", why)
	}
	select {
	case <-s.begun:
		return s, nil
	case <-g.dead:
		g.forget(s)
		return nil, g.why
	case <-g.stop:
		g.forget(s)
		return nil, errClosed
	case <-ctx.Done():
		return given(fmt.Errorf(": %w", ctx.Err()))
	case <-limit.C:
		return given(fmt.Errorf(" within %s", g.o.beginWait))
	}
}

func (g *Gateway) forget(s *Session) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.sessions, s.name)
}

// Gateway is what the session is given: the gateway's address and its placeholder.
func (s *Session) Gateway() *gungnir.SessionGateway {
	return &gungnir.SessionGateway{URL: "http://" + net.JoinHostPort(name, strconv.Itoa(port)), Placeholder: s.placeholder}
}

// End takes the session's placeholder and returns the gateway's report. It waits 10 seconds for it, and 20 for a
// session that had a 401, since the gateway then asks the provider about the token first (R9, R12). The report says
// nothing of a connection that broke: a "cut" is seen through Observe alone.
func (s *Session) End(ctx context.Context) (*Ended, error) {
	if !s.over.CompareAndSwap(false, true) {
		return nil, errors.New("the session was ended before")
	}
	g := s.g
	defer g.forget(s)
	g.write(command{End: &Begun{Name: s.name}})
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
		case <-g.dead:
			return came(g.why)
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

// Close ends the gateway and removes its container and its network. The sandboxes that joined the network are stopped
// before. It does its work also when the run's context has ended. A second Close returns what the first did.
func (g *Gateway) Close() error {
	if g == nil {
		return nil
	}
	g.closed.Do(func() {
		close(g.stop)
		ctx, cancel := context.WithTimeout(context.Background(), closing)
		defer cancel()
		var errs []error
		if g.proc != nil {
			// The input first: the gateway ends by itself, also when the engine has no container of it yet.
			_ = g.proc.stdin.Close()
			select {
			case <-g.dead:
			case <-time.After(closing / 3):
			}
			errs = append(errs, g.proc.remove(ctx))
			select {
			case <-g.dead:
				g.working.Wait()
			case <-ctx.Done():
				errs = append(errs, errors.New("the gateway's client did not end"))
			}
		}
		err := removeNetwork(ctx, g.o.podman, g.network)
		g.closeErr = errors.Join(append(errs, err)...)
	})
	return g.closeErr
}

// Rejected is closed when the gateway reports that the provider rejected the token (R12).
func (g *Gateway) Rejected() <-chan struct{} { return g.rejected }

// Report is all that the gateway said of one session, which is what it is judged by (R19).
type Report struct {
	Ended       *Ended   // the gateway's own report; nil when none came
	Last        *Answer  // the last answer: of Ended, and of the lines when there is no report
	Refused     []Answer // the refusals of the session's requests
	CountFailed []Answer // the requests to count tokens that the provider did not answer well
	// The refusals and failed counts past the 200 of each that are kept.
	RefusedLeft, CountFailedLeft int
	Asked                        bool  // the session sent a request, HEAD /api/hello aside
	Cut                          bool  // a connection to the provider broke, and no later answer of the session followed
	Stranger                     bool  // a request with no live placeholder came while the session ran
	Rejected                     bool  // the token was rejected
	NoReport                     bool  // the gateway lives, and its report did not come in time
	Gone                         error // why the gateway ended or does not know the session
}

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
	if refused {
		s.seen.Refused, s.seen.RefusedLeft = bounded(s.seen.Refused, s.seen.RefusedLeft, *a)
	}
	if a.Path == countPath {
		if !refused && !cut && a.Status >= 400 {
			s.seen.CountFailed, s.seen.CountFailedLeft = bounded(s.seen.CountFailed, s.seen.CountFailedLeft, *a)
		}
		return
	}
	s.seen.Cut = cut
	if !cut {
		last := *a
		s.seen.Last = &last
	}
}

// Finish ends the session, as End does, and returns all that the gateway said of it.
func (s *Session) Finish(ctx context.Context) Report {
	g := s.g
	ended, err := s.End(ctx)
	g.mu.Lock()
	r := s.seen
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
		r.Last = ended.Last
		for _, c := range ended.Counts {
			r.Asked = r.Asked || c.Path != helloPath
		}
	}
	return r
}
