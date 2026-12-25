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
	lookup                                        func(context.Context, string) ([]netip.Addr, error)
	podman                                        func(context.Context, ...string) (string, error)
	start                                         func(context.Context, gleipnir.Engine, gleipnir.Spec) (*process, error)
}

func (o Options) withDefaults() Options {
	for _, d := range []struct {
		to *time.Duration
		is time.Duration
	}{{&o.beat, time.Second}, {&o.refresh, 5 * time.Minute}, {&o.startWait, time.Minute}, {&o.endWait, 10 * time.Second},
		{&o.rejectWait, 20 * time.Second}} {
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
// what a killed ygg left of the run. The token and the addresses of the provider are asked for before anything is
// made. The caller closes the gateway, also when a panic ends it, and opens it before the first sandbox that joins it.
func Open(ctx context.Context, o Options) (*Gateway, error) {
	if !o.Needed {
		return nil, nil //nolint:nilnil // a run with no such role has no gateway, and every method takes nil
	}
	o = o.withDefaults()
	if !slices.ContainsFunc(o.Engine.Env, func(v string) bool {
		host, ok := strings.CutPrefix(v, "CONTAINER_HOST=")
		return ok && host != ""
	}) {
		return nil, errors.New("the gateway needs an engine: its environment has no CONTAINER_HOST")
	}
	if err := syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{}); err != nil {
		return nil, fmt.Errorf("the core limit cannot be set to 0, so the token is not asked for: %w", err)
	}
	if err := removeLeft(ctx, o.podman, o.Run); err != nil {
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
		stop: make(chan struct{}), sessions: map[string]*Session{}}
	if _, err := o.podman(ctx, "network", "create", "--internal", "--label", gleipnir.Label+"="+o.Run, g.network); err != nil {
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

// write writes one line. A write that fails means a gateway that ends, which read finds.
func (g *Gateway) write(c command) {
	b, err := json.Marshal(c)
	if err != nil {
		return // strings and a boolean alone: it cannot fail
	}
	g.in.Lock()
	defer g.in.Unlock()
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
}

// Begin gives a session a name and a placeholder of its own, tells the gateway, and returns once the gateway accepts
// the placeholder. The session starts after that, and End follows it whatever way it ends.
func (g *Gateway) Begin(ctx context.Context, models []string) (*Session, error) {
	if g == nil {
		return nil, errors.New("this run has no gateway")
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
		g.write(command{End: &Begun{Name: s.name}})
		g.forget(s)
		return nil, fmt.Errorf("the gateway did not begin the session: %w", ctx.Err())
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
// session that had a 401, since the gateway then asks the provider about the token first (R9, R12).
func (s *Session) End(ctx context.Context) (*Ended, error) {
	if !s.over.CompareAndSwap(false, true) {
		return nil, errors.New("the session was ended before")
	}
	g := s.g
	defer g.forget(s)
	g.write(command{End: &Begun{Name: s.name}})
	from := time.Now()
	wait := time.NewTimer(g.o.endWait)
	defer wait.Stop()
	for {
		select {
		case e := <-s.ended:
			return e, nil
		case <-g.dead:
			// The report may have come just before the end.
			select {
			case e := <-s.ended:
				return e, nil
			default:
				return nil, g.why
			}
		case <-wait.C:
			if rest := g.o.rejectWait - time.Since(from); s.unauthorized.Load() && rest > 0 {
				wait.Reset(rest)
				continue
			}
			return nil, ErrNoReport
		case <-ctx.Done():
			return nil, fmt.Errorf("waiting for the gateway's report: %w", ctx.Err())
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
		_, err := g.o.podman(ctx, "network", "rm", g.network)
		g.closeErr = errors.Join(append(errs, err)...)
	})
	return g.closeErr
}
