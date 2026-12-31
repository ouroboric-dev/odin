package gateway

import (
	"bufio"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	gleipnir "github.com/ouroboric-dev/gleipnir/gateway"
	"github.com/ouroboric-dev/gleipnir/sandbox"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/programtest"
)

// The token of every test. It is made up.
const madeUp = "made-up-token-0123456789abcdef"

// The first line of the gateway for claude, in a run that is not strict.
const firstLine = `{"endpoint":{"kind":"claude","credential":"` + madeUp + `","strict":false}}`

// world is a fake engine and a fake gateway: what ygg ran and what it wrote, and what answers.
type world struct {
	mu sync.Mutex

	engine  []string // the calls on the engine, and "start"
	wrote   []string // the lines that ygg wrote
	starts  []gleipnir.Spec
	per     [][]string          // the lines that ygg wrote to each start
	dying   []func(int, string) // ends each start
	starter func(n int) error   // run at each start, the first is 1; an error fails it
	lookups int

	internal, ipv6 bool
	containers     []string // on the network, beside what the test's gateway adds
	left           []string // containers of this run that a killed ygg left
	leftNetworks   []string
	networks       map[string]bool
	running        map[string]bool

	dies      int           // the listings after which the containers of left are gone; 0 means they stay
	says      string        // what the engine says of the network, in place of the two fields
	onCreate  func() error  // run at "network create", once the network is there
	stuck     error         // the error of "network rm"
	unremoved error         // the error of the gateway's remove
	unrm      error         // the error of "rm" of a container
	slow      time.Duration // how long the removal of a gateway takes
	apart     bool          // the gateway is not on its network
	stall     chan struct{} // while it is open, the gateway reads no input

	addresses []netip.Addr
	lookupErr error
	subnets   map[string][]string // of the engine's networks; one that is made gets made, or 10.89.0.0/24
	made      string
	lists     string // what the engine says of them in place of these

	// reply answers one line of ygg; nil gives the answers of a good gateway.
	reply func(w *world, key string, value map[string]any, say func(string))
	say   func(string)
	die   func(code int, reason string)

	at       []time.Time                 // when each start came
	mute     func(n int) bool            // the start n never says ready
	hangs    func(n int) bool            // the client of the start n never ends, and its removal never returns
	release  []func()                    // ends the clients that hang
	addr     func(n int) (string, error) // the answer to the question for the start n's address
	looked   func()                      // run at each listing of the network's containers
	unremove int                         // how many calls of the gateway's remove fail
}

func newWorld() *world {
	return &world{internal: true, networks: map[string]bool{}, running: map[string]bool{},
		subnets:   map[string][]string{"podman": {"10.88.0.0/16"}},
		addresses: []netip.Addr{netip.MustParseAddr("192.0.2.7")}}
}

func good(w *world, key string, value map[string]any, say func(string)) {
	switch key {
	case "beat":
		say(`{"ready":{}}`) // the start's say passes the first alone
	case "begin":
		say(`{"begun":{"name":` + quote(value["name"]) + `}}`)
	case "end":
		say(`{"ended":{"counts":[],"last":null,"name":` + quote(value["name"]) + `}}`)
	}
}

func quote(v any) string { b, _ := json.Marshal(v); return string(b) }

func (w *world) note(s string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.engine = append(w.engine, s)
}

func (w *world) calls() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.engine)
}

func (w *world) lines() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.wrote)
}

// keys returns the keys of the lines that ygg wrote, beats once.
func (w *world) keys() []string {
	var out []string
	for _, l := range w.lines() {
		var m map[string]any
		_ = json.Unmarshal([]byte(l), &m)
		for k := range m {
			if k != "beat" || !slices.Contains(out, k) {
				out = append(out, k)
			}
		}
	}
	return out
}

func (w *world) podman(ctx context.Context, args ...string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	line := strings.Join(args, " ")
	w.note(line)
	w.mu.Lock()
	looked := w.looked
	w.mu.Unlock()
	if looked != nil && strings.HasPrefix(line, "ps -a --filter network=") {
		looked()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	last := args[len(args)-1]
	switch {
	case strings.HasPrefix(line, "ps -a --filter label="):
		var out []string
		for _, c := range w.left {
			if !strings.Contains(c, " ") {
				c += " exited"
			}
			out = append(out, c)
		}
		if w.dies > 0 {
			if w.dies--; w.dies == 0 {
				w.left = nil
			}
		}
		return strings.Join(out, "\n"), nil
	case line == "network ls --format json":
		if w.lists != "" {
			return w.lists, nil
		}
		list := []map[string]any{}
		for name, subnets := range w.subnets {
			in := []map[string]string{}
			for _, s := range subnets {
				in = append(in, map[string]string{"subnet": s})
			}
			list = append(list, map[string]any{"name": name, "driver": "bridge", "subnets": in})
		}
		b, _ := json.Marshal(list)
		return string(b), nil
	case strings.HasPrefix(line, "network ls"):
		return strings.Join(w.leftNetworks, "\n"), nil
	case strings.HasPrefix(line, "network create"):
		w.networks[last] = true
		w.subnets[last] = []string{cmp.Or(w.made, "10.89.0.0/24")}
		if w.onCreate != nil {
			w.leftNetworks = []string{last}
			return "", w.onCreate()
		}
	case strings.HasPrefix(line, "network inspect"):
		if w.says != "" {
			return w.says, nil
		}
		b, _ := json.Marshal([]map[string]any{{"internal": w.internal, "ipv6_enabled": w.ipv6}})
		return string(b), nil
	case strings.HasPrefix(line, "ps -a --filter network="):
		names := slices.Clone(w.containers)
		for n := range w.running {
			if !w.apart {
				names = append(names, n)
			}
		}
		return strings.Join(names, "\n"), nil
	case strings.HasPrefix(line, "network rm"):
		if w.stuck != nil {
			return "", w.stuck
		}
		delete(w.networks, last)
	case strings.HasPrefix(line, "rm "):
		if w.unrm != nil {
			return "", w.unrm
		}
		delete(w.running, last)
		w.left = slices.DeleteFunc(slices.Clone(w.left), func(c string) bool { n, _, _ := strings.Cut(c, " "); return n == last })
	}
	return "", nil
}

func (w *world) start(_ context.Context, _ gleipnir.Engine, spec gleipnir.Spec) (*process, error) {
	w.note("start")
	w.mu.Lock()
	name := "ygg-gateway-" + spec.Run + "-" + strconv.Itoa(len(w.starts))
	w.starts = append(w.starts, spec)
	n := len(w.starts)
	w.per = append(w.per, nil)
	w.at = append(w.at, time.Now())
	w.running[name] = true
	reply, starter := w.reply, w.starter
	mute, hangs := w.mute != nil && w.mute(n), w.hangs != nil && w.hangs(n)
	w.mu.Unlock()
	if starter != nil {
		if err := starter(n); err != nil {
			w.mu.Lock()
			delete(w.running, name)
			w.dying = append(w.dying, nil)
			w.mu.Unlock()
			return nil, err
		}
	}
	if reply == nil {
		reply = good
	}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	var outMu sync.Mutex
	ready := false
	say := func(s string) {
		outMu.Lock()
		defer outMu.Unlock()
		if s == `{"ready":{}}` { // once for each start, as the program says it
			if ready || mute {
				return
			}
			ready = true
			w.note("ready")
		}
		_, _ = io.WriteString(outW, s+"\n")
	}
	end := make(chan struct{})
	var once sync.Once
	code, reason := gleipnir.ExitClosed, "standard input closed"
	die := func(c int, r string) {
		once.Do(func() {
			code, reason = c, r
			_ = outW.Close()
			_ = inR.Close()
			close(end)
		})
	}
	w.mu.Lock()
	if hangs {
		end := die
		w.release = append(w.release, func() { end(1, "released") })
		die = func(int, string) {}
	}
	w.say, w.die = say, die
	w.dying = append(w.dying, die)
	w.mu.Unlock()
	go func() {
		for s := bufio.NewScanner(inR); ; {
			w.mu.Lock()
			stall := w.stall
			w.mu.Unlock()
			if stall != nil {
				<-stall
			}
			if !s.Scan() {
				break
			}
			var m map[string]any
			_ = json.Unmarshal(s.Bytes(), &m)
			w.mu.Lock()
			w.wrote = append(w.wrote, s.Text())
			w.per[n-1] = append(w.per[n-1], s.Text())
			w.mu.Unlock()
			for k, v := range m {
				value, _ := v.(map[string]any)
				go reply(w, k, value, say)
			}
		}
		die(gleipnir.ExitClosed, "standard input closed")
	}()
	return &process{name: name, stdin: inW, stdout: outR,
		wait: func() (int, string) { <-end; return code, reason },
		address: func(context.Context) (string, error) {
			w.mu.Lock()
			addr := w.addr
			w.mu.Unlock()
			if addr != nil {
				return addr(n)
			}
			return "10.89.0.2", nil
		},
		remove: func(ctx context.Context) error {
			w.mu.Lock()
			slow := w.slow
			w.mu.Unlock()
			select {
			case <-time.After(slow):
			case <-ctx.Done():
				return ctx.Err()
			}
			if hangs {
				w.note("remove " + name)
				<-end
				return nil
			}
			_ = inW.Close()
			w.note("remove " + name)
			w.mu.Lock()
			defer w.mu.Unlock()
			if w.unremove > 0 {
				w.unremove--
				return errors.New("made-up removal failure")
			}
			delete(w.running, name)
			return w.unremoved
		},
	}, nil
}

// options are those of a run with one role that needs a gateway, against the fake.
func (w *world) options() oneOptions {
	return oneOptions{Endpoint: Endpoint{Name: "claude", Token: func(context.Context) (string, error) { return madeUp, nil }}, Options: Options{
		Engine: gleipnir.Engine{Podman: "podman", Env: []string{"CONTAINER_HOST=unix:///made-up"}, Work: os.TempDir()},
		Run:    "20261225-100000-abc123", Sessions: 3,
		Resume: "ygg run resume 20261225-100000-abc123", retryWait: time.Millisecond, goneWait: 20 * time.Millisecond,
		beat: 10 * time.Millisecond, podman: w.podman, start: w.start,
		own: func(a netip.Addr) (bool, error) { return slices.Contains(addrs("127.0.0.1 ::1"), a), nil },
		lookup: func(context.Context, string) ([]netip.Addr, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.lookups++
			return slices.Clone(w.addresses), w.lookupErr
		},
	}}
}

// oneOptions are those of a run with one gateway.
type oneOptions struct {
	Options
	Endpoint
}

func openOne(ctx context.Context, o oneOptions) (*Gateway, error) {
	all, err := Open(ctx, o.Options, o.Endpoint)
	if err != nil {
		return nil, err
	}
	return all[0], nil
}

func open(t *testing.T, o oneOptions) *Gateway {
	t.Helper()
	g, err := openOne(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = g.Close() })
	return g
}

func begin(t *testing.T, g *Gateway) *Session {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	s, err := g.Begin(ctx, "claude-code", []string{"claude-sonnet-5"})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestTheOrderOfTheLines(t *testing.T) {
	w := newWorld()
	late := make(chan struct{})
	w.reply = func(w *world, key string, value map[string]any, say func(string)) {
		if key == "begin" {
			<-late
		}
		good(w, key, value, say)
	}
	g := open(t, w.options())
	got := make(chan *Session)
	go func() {
		s, err := g.Begin(t.Context(), "claude-code", []string{"claude-sonnet-5"})
		if err != nil {
			t.Error(err)
		}
		got <- s
	}()
	select {
	case <-got:
		t.Fatal("the session started before its begun")
	case <-time.After(200 * time.Millisecond):
	}
	close(late)
	s := <-got
	if _, err := s.End(t.Context()); err != nil {
		t.Fatal(err)
	}
	if want := []string{"endpoint", "addresses", "beat", "begin", "end"}; !slices.Equal(w.keys(), want) {
		t.Errorf("ygg wrote %q, want %q", w.keys(), want)
	}
	lines := w.lines()
	if lines[0] != firstLine || lines[1] != `{"addresses":["192.0.2.7"]}` || lines[2] != `{"beat":true}` {
		t.Errorf("the first lines: %q", lines[:3])
	}
	to := s.Gateway()
	sandboxSide := g.Sandbox()
	if to.URL != "http://ygg-gateway-claude:8443" || sandboxSide.Name != "ygg-gateway-claude" || sandboxSide.Port != 8443 ||
		sandboxSide.Network != "ygg-gw-20261225-100000-abc123" {
		t.Errorf("the session's %s, the sandbox's %+v", to.URL, sandboxSide)
	}
	spec := w.starts[0]
	if spec.Sessions != 3 || spec.Network != sandboxSide.Network || spec.Name != "ygg-gateway-claude" || spec.Port != 8443 {
		t.Errorf("the start: %+v", spec)
	}
}

func TestTheAddresses(t *testing.T) {
	w := newWorld()
	w.addresses = []netip.Addr{netip.MustParseAddr("2001:db8::1"), netip.MustParseAddr("::ffff:192.0.2.9"), netip.MustParseAddr("192.0.2.7")}
	o := w.options()
	o.refresh = 20 * time.Millisecond
	var asked []string
	inner := o.lookup
	var mu sync.Mutex
	o.lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
		mu.Lock()
		asked = append(asked, host)
		mu.Unlock()
		return inner(ctx, host)
	}
	open(t, o)
	sent := func() (out []string) {
		for _, l := range w.lines() {
			if strings.HasPrefix(l, `{"addresses"`) {
				out = append(out, l)
			}
		}
		return out
	}
	first := `{"addresses":["192.0.2.9","192.0.2.7"]}`
	if got := sent(); len(got) == 0 || got[0] != first {
		t.Fatalf("the gateway got %q", got)
	}
	set := func(a []netip.Addr, err error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.addresses, w.lookupErr = a, err
	}
	// A later look-up that fails, or gives no IPv4 address, keeps those of before.
	set(nil, errors.New("no name server"))
	time.Sleep(100 * time.Millisecond)
	set([]netip.Addr{netip.MustParseAddr("2001:db8::1")}, nil)
	time.Sleep(100 * time.Millisecond)
	for _, l := range sent() {
		if l != first {
			t.Errorf("after a failed look-up the gateway got %s", l)
		}
	}
	set([]netip.Addr{netip.MustParseAddr("192.0.2.8")}, nil)
	waitFor(t, "the new address", func() bool { return slices.Contains(sent(), `{"addresses":["192.0.2.8"]}`) })
	mu.Lock()
	defer mu.Unlock()
	if asked[0] != "api.anthropic.com" {
		t.Errorf("looked up %q", asked[0])
	}

	// A first look-up that fails, or gives no IPv4 address, stops the run before anything is started.
	for what, bad := range map[string]struct {
		a   []netip.Addr
		err error
	}{"it fails": {nil, errors.New("no name server")}, "IPv6 alone": {[]netip.Addr{netip.MustParseAddr("2001:db8::1")}, nil}} {
		w := newWorld()
		w.addresses, w.lookupErr = bad.a, bad.err
		_, err := openOne(t.Context(), w.options())
		if err == nil || !strings.Contains(err.Error(), "endpoints.claude: its name ") || strings.Contains(err.Error(), "api.anthropic.com") {
			t.Errorf("%s: %v", what, err)
		}
		if slices.Contains(w.calls(), "start") || len(w.networks) != 0 {
			t.Errorf("%s: the engine ran %q", what, w.calls())
		}
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; !ok(); i++ {
		if i == 500 {
			t.Fatalf("never: %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestTheNetworkIsCheckedFirst(t *testing.T) {
	const network = "ygg-gw-20261225-100000-abc123"
	for what, c := range map[string]struct {
		break_ func(w *world)
		says   string
		starts bool
	}{
		"not internal":      {func(w *world) { w.internal = false }, "not internal", false},
		"IPv6":              {func(w *world) { w.ipv6 = true }, "IPv6", false},
		"a container there": {func(w *world) { w.containers = []string{"another"} }, "another", false},
		"a container that comes": {func(w *world) {
			w.reply = func(w *world, key string, value map[string]any, say func(string)) {
				if key == "beat" { // before the ready that good says at the first one
					w.mu.Lock()
					w.containers = []string{"came-later"}
					w.mu.Unlock()
				}
				good(w, key, value, say)
			}
		}, "came-later", true},
	} {
		w := newWorld()
		c.break_(w)
		g, err := openOne(t.Context(), w.options())
		if err == nil {
			_ = g.Close()
			t.Errorf("%s: Open() took the network", what)
			continue
		}
		if !strings.Contains(err.Error(), network) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", what, err)
		}
		if got := slices.Contains(w.calls(), "start"); got != c.starts {
			t.Errorf("%s: started = %v", what, got)
		}
		if len(w.running) != 0 || len(w.networks) != 0 {
			t.Errorf("%s: left %v and %v", what, w.running, w.networks)
		}
	}
	// A good one is looked at before the gateway starts, and again once it is ready.
	w := newWorld()
	open(t, w.options())
	calls := w.calls()
	create := "network create --internal --label dev.ouroboric.ygg.gateway=20261225-100000-abc123 " + network
	inspect := "network inspect --format json " + network
	ready := slices.Index(calls, "ready")
	if !slices.Contains(calls, create) || slices.Index(calls, inspect) > slices.Index(calls, "start") ||
		ready < 0 || !slices.Contains(calls[ready:], inspect) || !slices.Contains(calls[ready:], "ps -a --filter network="+network+" --format {{.Names}}") {
		t.Errorf("the engine ran %q", calls)
	}
	o := w.options()
	o.Engine.Env = []string{"PATH=/usr/bin"}
	before := len(w.calls())
	if _, err := openOne(t.Context(), o); err == nil || !strings.Contains(err.Error(), "CONTAINER_HOST") || len(w.calls()) != before {
		t.Errorf("with no engine named: %v", err)
	}
}

func TestPlaceholdersAndNames(t *testing.T) {
	w := newWorld()
	g := open(t, w.options())
	for range 1000 {
		if _, err := begin(t, g).End(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string]bool{}
	for _, l := range w.lines() {
		var line struct {
			Begin *struct {
				Placeholder, Name string
				Models            []string
			}
		}
		if err := json.Unmarshal([]byte(l), &line); err != nil {
			t.Fatal(err)
		}
		if line.Begin == nil {
			continue
		}
		raw, err := base64.RawURLEncoding.DecodeString(line.Begin.Placeholder)
		if err != nil || len(raw) != 16 || !slices.Equal(line.Begin.Models, []string{"claude-sonnet-5"}) {
			t.Fatalf("begin: %s", l)
		}
		for _, v := range []string{line.Begin.Placeholder, "name " + line.Begin.Name} {
			if seen[v] {
				t.Fatal("a placeholder or a name came twice")
			}
			seen[v] = true
		}
	}
	if len(seen) != 2000 {
		t.Errorf("%d placeholders and names", len(seen))
	}
}

func TestEndedIsWaitedFor(t *testing.T) {
	if d := (Options{}).withDefaults(); d.endWait != 10*time.Second || d.rejectWait != 20*time.Second {
		t.Fatalf("ended is waited for %s, and %s after a 401", d.endWait, d.rejectWait)
	}
	const short, long = 200 * time.Millisecond, 600 * time.Millisecond
	for what, c := range map[string]struct {
		status  int
		delay   time.Duration // of ended after end; 0: never
		comes   bool
		atLeast time.Duration
		line    string // answered or cut
	}{
		"late":                         {200, 100 * time.Millisecond, true, 100 * time.Millisecond, "answered"},
		"never":                        {200, 0, false, short, "answered"},
		"too late":                     {200, 400 * time.Millisecond, false, short, "answered"},
		"too late after a cut":         {200, 400 * time.Millisecond, false, short, "cut"},
		"late after a 401":             {401, 400 * time.Millisecond, true, 400 * time.Millisecond, "answered"},
		"late after a 401 that broke":  {401, 400 * time.Millisecond, true, 400 * time.Millisecond, "cut"},
		"never after a 401":            {401, 0, false, long, "answered"},
		"never after a 401 that broke": {401, 0, false, long, "cut"},
	} {
		w := newWorld()
		w.reply = func(w *world, key string, value map[string]any, say func(string)) {
			switch key {
			case "begin":
				good(w, key, value, say)
				say(`{"` + c.line + `":{"name":` + quote(value["name"]) + `,"path":"/v1/messages","status":` + strconv.Itoa(c.status) + `}}`)
			case "end":
				if c.delay > 0 {
					time.Sleep(c.delay)
					good(w, key, value, say)
				}
			default:
				good(w, key, value, say)
			}
		}
		o := w.options()
		o.endWait, o.rejectWait = short, long
		g := open(t, o)
		s := begin(t, g)
		time.Sleep(20 * time.Millisecond)
		from := time.Now()
		ended, err := s.End(t.Context())
		took := time.Since(from)
		if c.comes != (err == nil && ended != nil) {
			t.Errorf("%s: End() = %v, %v", what, ended, err)
		}
		if !c.comes && !errors.Is(err, ErrNoReport) {
			t.Errorf("%s: %v", what, err)
		}
		if took < c.atLeast || took > c.atLeast+time.Second || c.status == 200 && !c.comes && took >= long {
			t.Errorf("%s: waited %s", what, took)
		}
	}
}

func TestWhatIsLeftIsRemoved(t *testing.T) {
	const run = "20261225-100000-abc123"
	gone := func(w *world) bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		return len(w.running) == 0 && len(w.networks) == 0
	}

	// What a killed ygg left goes first, whatever its state: containers by the label, then their networks.
	w := newWorld()
	w.left, w.leftNetworks = []string{"left-one", "left-two"}, []string{"ygg-gw-" + run}
	g := open(t, w.options())
	calls := w.calls()
	want := []string{
		"ps -a --filter label=dev.ouroboric.ygg.gateway=" + run + " --format {{.Names}} {{.State}}",
		"rm -i left-one",
		"rm -i left-two",
		"network ls --filter label=dev.ouroboric.ygg.gateway=" + run + " --format {{.Name}}",
		"network rm ygg-gw-" + run,
	}
	if len(calls) < len(want) || !slices.Equal(calls[:len(want)], want) {
		t.Errorf("the engine ran %q", calls)
	}
	// When the run ends.
	if err := g.Close(); err != nil || !gone(w) {
		t.Errorf("Close() = %v; left %v %v", err, w.running, w.networks)
	}
	calls = w.calls()
	if n := len(calls); calls[n-1] != "network rm ygg-gw-"+run || !strings.HasPrefix(calls[n-2], "remove ") {
		t.Errorf("Close ran %q", calls)
	}
	if _, err := g.Begin(t.Context(), "claude-code", []string{"m"}); err == nil {
		t.Error("a session began on a closed gateway")
	}
	if err := g.Close(); err != nil {
		t.Errorf("a second Close() = %v", err)
	}

	// Interrupted: the run's context has ended.
	w = newWorld()
	ctx, cancel := context.WithCancel(t.Context())
	g, err := openOne(ctx, w.options())
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := g.Close(); err != nil || !gone(w) {
		t.Errorf("after an interrupt: %v; left %v %v", err, w.running, w.networks)
	}

	// A panic: the deferred Close runs.
	w = newWorld()
	func() {
		defer func() { _ = recover() }()
		g, err := openOne(t.Context(), w.options())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = g.Close() }()
		panic("made up")
	}()
	if !gone(w) {
		t.Errorf("after a panic: left %v %v", w.running, w.networks)
	}

	// An interrupt while the gateway is not ready yet.
	w = newWorld()
	w.reply = func(*world, string, map[string]any, func(string)) {}
	ctx, cancel = context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := openOne(ctx, w.options()); err == nil || !gone(w) {
		t.Errorf("never ready: %v; left %v %v", err, w.running, w.networks)
	}

	// A gateway that ends says why, and no begin waits for it.
	w = newWorld()
	w.reply = func(w *world, key string, value map[string]any, say func(string)) {
		if key == "begin" {
			w.die(gleipnir.ExitFailed, "no line for too long")
			return
		}
		good(w, key, value, say)
	}
	g = open(t, w.options())
	if _, err := g.Begin(t.Context(), "claude-code", []string{"m"}); err == nil || !strings.Contains(err.Error(), "no line for too long") {
		t.Errorf("Begin() on a gateway that ends = %v", err)
	}
}

// Open sets the hard core limit of its process to 0, for good, so after any other test of this package there is nothing
// left to show. TestNoCoreDump therefore runs in a process of its own for each kind of endpoint, which TestMain starts
// before the first test, while the limit is still what this process was given. The variable names the kind.
const coreChild = "YGG_TEST_CORE_CHILD"

type coreReport struct {
	out []byte
	err error
}

var coreReports = map[string]coreReport{}

// ofKind makes the options those of a gateway for an endpoint of the kind.
func ofKind(kind string, o *oneOptions) {
	if o.Name = kind; kind == "own" {
		o.Name, o.Config = "home", schema.Endpoint{URL: "https://models.example/v1"}
	}
}

var kinds = []string{"claude", "openrouter", "own"}

func TestMain(m *testing.M) {
	if os.Getenv(coreChild) == "" {
		for _, kind := range kinds {
			child := exec.Command(os.Args[0], "-test.run=^TestNoCoreDump$", "-test.v", "-test.timeout=1m")
			child.Env = append(os.Environ(), coreChild+"="+kind)
			out, err := child.CombinedOutput()
			coreReports[kind] = coreReport{out, err}
		}
	}
	os.Exit(programtest.Main(m.Run))
}

// The core limit is 0 before the credential's command runs, and the client of the gateway has it too. The client here
// is a script that stands in for podman, started by Gleipnir's own Start.
func TestNoCoreDump(t *testing.T) {
	if os.Getenv(coreChild) == "" {
		for _, kind := range kinds {
			t.Run(kind, func(t *testing.T) {
				r := coreReports[kind]
				switch out := string(r.out); {
				case r.err == nil && strings.Contains(out, "--- SKIP: TestNoCoreDump"):
					t.Skip("in a process of its own: " + out)
				case r.err != nil || !strings.Contains(out, "--- PASS: TestNoCoreDump"):
					t.Errorf("in a process of its own: %v\n%s", r.err, out)
				}
			})
		}
		return
	}
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_CORE, &limit); err != nil {
		t.Fatal(err)
	}
	if limit.Max == 0 {
		t.Skip("the hard core limit is 0 already, so nothing can be shown")
	}
	limit.Cur = limit.Max
	if err := syscall.Setrlimit(syscall.RLIMIT_CORE, &limit); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	seen := filepath.Join(dir, "limit")
	script := filepath.Join(dir, "podman")
	body := "#!/bin/sh\nif [ \"$1\" = network ]; then echo '10.89.7.0/24 '; exit 0; fi\nulimit -c >" + seen + "\ncat >/dev/null\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	w := newWorld()
	o := w.options()
	ofKind(os.Getenv(coreChild), &o)
	o.Engine = gleipnir.Engine{Podman: script, Env: []string{"CONTAINER_HOST=unix:///made-up", "PATH=/usr/bin:/bin"}, Work: dir}
	o.start = nil // Gleipnir's own
	asked := false
	o.Token = func(context.Context) (string, error) {
		var now syscall.Rlimit
		if err := syscall.Getrlimit(syscall.RLIMIT_CORE, &now); err != nil || now.Cur != 0 || now.Max != 0 {
			t.Errorf("at the credential's command the core limit is %+v (%v)", now, err)
		}
		asked = true
		return madeUp, nil
	}
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond) // the script never says ready
	defer cancel()
	if _, err := openOne(ctx, o); err == nil {
		t.Error("Open() took a gateway that never said ready")
	}
	b, err := os.ReadFile(seen)
	if !asked || err != nil || strings.TrimSpace(string(b)) != "0" {
		t.Errorf("asked %v; the client's core limit: %q, %v", asked, b, err)
	}
}

func TestNothingHoldsTheToken(t *testing.T) {
	for _, kind := range kinds {
		t.Run(kind, func(t *testing.T) { nothingHoldsTheToken(t, kind) })
	}
}

func nothingHoldsTheToken(t *testing.T, kind string) {
	w := newWorld()
	var placeholder string
	var seen []Line
	var mu sync.Mutex
	o := w.options()
	ofKind(kind, &o)
	o.Observe = func(l Line) { mu.Lock(); seen = append(seen, l); mu.Unlock() }
	var shown []string
	o.Say = func(l string) { mu.Lock(); shown = append(shown, l); mu.Unlock() }
	g := open(t, o)
	program := map[string]string{"claude": "claude-code"}[kind]
	s, err := g.Begin(t.Context(), cmp.Or(program, "pi"), []string{"made-up-model"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(w.lines()[0], madeUp) { // where it has to be
		t.Fatal("the gateway did not get its credential")
	}
	placeholder = s.Gateway().Placeholder
	if _, err := s.End(t.Context()); err != nil {
		t.Fatal(err)
	}
	w.say(`{"x":"` + madeUp + `"}`) // a line that ygg does not know ends the gateway, and is not quoted
	w.up(t, 2)
	mu.Lock()
	defer mu.Unlock()
	if len(shown) != 1 {
		t.Errorf("the terminal got %q", shown)
	}
	said := strings.Join(w.calls(), "\n") + strings.Join(shown, "\n") + quote(seen) + quote(w.starts)
	for _, secret := range []string{madeUp, placeholder} {
		if strings.Contains(said, secret) {
			t.Errorf("the token or a placeholder is in: %s", said)
		}
	}
	// Errors of a start hold neither.
	for what, token := range map[string]string{"short": "made-up-short", "a space": "made-up token 0123456789abcdef"} {
		w := newWorld()
		o := w.options()
		ofKind(kind, &o)
		o.Token = func(context.Context) (string, error) { return token, nil }
		_, err := openOne(t.Context(), o)
		if err == nil || !strings.Contains(err.Error(), "endpoints."+o.Name+":") || strings.Contains(err.Error(), token) ||
			strings.Contains(err.Error(), strconv.Itoa(len(token))) {
			t.Errorf("%s: %v", what, err)
		}
		if len(w.lines()) != 0 || slices.Contains(w.calls(), "start") || len(w.networks) != 0 {
			t.Errorf("%s: something was started: %q", what, w.calls())
		}
	}
}

func TestEngineOfADriver(t *testing.T) {
	d, err := sandbox.New("unix:///made-up", sandbox.Config{}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := EngineOf(d, "/made-up/work")
	if e.Podman != d.Podman || !slices.Equal(e.Env, d.Env()) || e.Work != "/made-up/work" {
		t.Errorf("EngineOf() = %+v", e)
	}
}
