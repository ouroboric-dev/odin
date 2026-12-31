package gateway

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	gleipnir "github.com/ouroboric-dev/gleipnir/gateway"
	"github.com/ouroboric-dev/gungnir/schema"
)

const testRun = "20261225-100000-abc123"

// three are claude, openrouter, and a server of the operator's elsewhere, each with a credential of its own.
func three() []Endpoint {
	at := func(name, url string) Endpoint {
		return Endpoint{Name: name, Config: schema.Endpoint{URL: url},
			Token: func(context.Context) (string, error) { return "made-up-credential-of-" + name, nil }}
	}
	return []Endpoint{at("claude", ""), at("openrouter", ""), at("home", "https://models.example/v1")}
}

func openThree(t *testing.T, w *world, change func(*Options)) []*Gateway {
	t.Helper()
	o := w.options().Options
	if change != nil {
		change(&o)
	}
	all, err := Open(t.Context(), o, three()...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = CloseAll(all) })
	return all
}

func (w *world) count(call string) (n int) {
	for _, c := range w.calls() {
		if strings.HasPrefix(c, call) {
			n++
		}
	}
	return n
}

// written are the lines that ygg wrote to the start n, from 0.
func (w *world) written(n int) string {
	return strings.Join(w.sent(n+1), "\n")
}

func TestSeveralGatewaysOnOneNetwork(t *testing.T) {
	t.Parallel()
	w := newWorld()
	all := openThree(t, w, nil)
	if n := w.count("network create"); n != 1 || len(w.starts) != 3 {
		t.Fatalf("%d network(s) and %d start(s)", n, len(w.starts))
	}
	for i, name := range []string{"claude", "openrouter", "home"} {
		if spec, box := w.starts[i], all[i].Sandbox(); spec.Name != "ygg-gateway-"+name || box.Name != spec.Name ||
			spec.Network != "ygg-gw-"+testRun || box.Network != spec.Network {
			t.Errorf("%s: started as %+v, and a sandbox is told %+v", name, spec, box)
		}
		for _, other := range []string{"claude", "openrouter", "home"} {
			if got := strings.Contains(w.written(i), "made-up-credential-of-"+other); got != (other == name) {
				t.Errorf("the gateway of %s got the credential of %s: %v", name, other, got)
			}
		}
	}
	// A placeholder goes to the gateway of its session alone.
	s, err := all[2].Begin(t.Context(), "pi", []string{"glimmer"})
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Gateway(); got.URL != "http://ygg-gateway-home:8443" || !strings.Contains(w.written(2), got.Placeholder) ||
		strings.Contains(w.written(0)+w.written(1), got.Placeholder) {
		t.Errorf("the session at home is given %s, and its placeholder is not at home alone", got.URL)
	}
	if _, err := s.End(t.Context()); err != nil {
		t.Error(err)
	}
	// The network goes with the last.
	for i, g := range all {
		if n := w.count("network rm"); n != 0 {
			t.Errorf("the network was removed with %d gateway(s) on it", 3-i)
		}
		if err := g.Close(); err != nil {
			t.Error(err)
		}
	}
	if len(w.networks) != 0 || len(w.running) != 0 {
		t.Errorf("left: %v, %v", w.networks, w.running)
	}
}

// The log is one for all, so what one gateway was asked can hold the credential of another.
func TestTheLogHoldsNoCredentialOfAny(t *testing.T) {
	t.Parallel()
	w, file := newWorld(), filepath.Join(t.TempDir(), "gateway.jsonl")
	all := openThree(t, w, func(o *Options) { o.Log = file })
	s, err := all[2].Begin(t.Context(), "pi", []string{"glimmer"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"claude", "openrouter", "home"} { // w.say is that of the last gateway, home's
		w.say(`{"refused":{"name":` + quote(s.name) + `,"path":"/v1/made-up-credential-of-` + name + `","status":403,"kind":"a path","refused":"/v1/made-up-credential-of-` + name + `"}}`)
	}
	if _, err := s.End(t.Context()); err != nil {
		t.Error(err)
	}
	if err := CloseAll(all); err != nil {
		t.Error(err)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if text := string(b); strings.Contains(text, "made-up-credential") || !strings.Contains(text, "/v1/[removed]") {
		t.Errorf("the log: %s", text)
	}
}

func TestOneOfSeveralEnds(t *testing.T) {
	t.Parallel()
	w := newWorld()
	w.addr = func(n int) (string, error) { return netip.AddrFrom4([4]byte{10, 89, 0, byte(n + 1)}).String(), nil }
	log := filepath.Join(t.TempDir(), "gateway.jsonl")
	said := make(chan string, 9)
	all := openThree(t, w, func(o *Options) { o.Say = func(l string) { said <- l }; o.Log = log })
	at := begin(t, all[0])
	lost, err := all[1].Begin(t.Context(), "opencode", []string{"z/glimmer"})
	if err != nil {
		t.Fatal(err)
	}
	w.dying[1](1, "made up")
	waitFor(t, "the start of another", func() bool { w.mu.Lock(); defer w.mu.Unlock(); return len(w.starts) == 4 })
	waitFor(t, "its begin", func() bool { return strings.Contains(w.written(3), lost.placeholder) })
	if got := w.starts[3]; got.Name != "ygg-gateway-openrouter" || got.Address != "10.89.0.3" {
		t.Errorf("started again as %+v", got)
	}
	if got := w.written(3); !strings.Contains(got, "made-up-credential-of-openrouter") || strings.Contains(got, "of-claude") || strings.Contains(got, "of-home") {
		t.Error("the gateway that was started again got another's credential, or not its own")
	}
	if got := <-said; got != "the gateway of openrouter ended (made up, exit code 1); ygg starts it again (restart 1)" {
		t.Errorf("said %q", got)
	}
	if ended, err := at.End(t.Context()); err != nil || ended == nil || at.restarted {
		t.Errorf("the session at claude: %v, %v, restarted %v", ended, err, at.restarted)
	}
	if w.count("network create") != 1 || w.count("network rm") != 0 {
		t.Errorf("the network was made or removed: %q", w.calls())
	}
	// What one gateway says can hold the placeholder of a session at another.
	w.say(`{"refused":{"name":"` + lost.name + `","path":"/` + lost.placeholder + `","status":403,"kind":"a path"}}`)
	waitFor(t, "the refusal in the log", func() bool { b, _ := os.ReadFile(log); return strings.Contains(string(b), "refused") })
	all[2].log.line(Line{Refused: &Answer{Path: "/" + lost.placeholder, Kind: "a path"}})
	b, _ := os.ReadFile(log)
	for _, want := range []string{`"event":"restart","endpoint":"openrouter"`, `"event":"refused","endpoint":"openrouter"`, `"event":"refused","endpoint":"home"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("the log lacks %s:\n%s", want, b)
		}
	}
	if strings.Contains(string(b), lost.placeholder) || strings.Contains(string(b), "made-up-credential") {
		t.Errorf("the log holds a placeholder or a credential:\n%s", b)
	}
}

// One that cannot be started takes the others and the network with it, and its message names its endpoint.
func TestOneOfSeveralThatDoesNotStart(t *testing.T) {
	t.Parallel()
	w := newWorld()
	w.starter = func(n int) error {
		if n > 1 {
			return errors.New("made-up engine failure")
		}
		return nil
	}
	_, err := Open(t.Context(), w.options().Options, three()...)
	if !errors.Is(err, ErrGivenUp) || !strings.HasPrefix(err.Error(), "the gateway of openrouter ended 3 times in 1 minute (last: made-up engine failure)") {
		t.Errorf("Open() = %v", err)
	}
	if len(w.running) != 0 || len(w.networks) != 0 || w.count("network rm") != 1 {
		t.Errorf("left %v and %v after %q", w.running, w.networks, w.calls())
	}
	// Nothing is made for a credential or an address that is refused, whichever endpoint's it is.
	for what, change := range map[string]func(w *world, at []Endpoint){
		"a credential": func(_ *world, at []Endpoint) {
			at[2].Token = func(context.Context) (string, error) { return "", errors.New("made up") }
		},
		"an address":   func(w *world, _ []Endpoint) { w.addresses = addrs("127.0.0.1") },
		"a name twice": func(_ *world, at []Endpoint) { at[2].Name = "claude" },
	} {
		w, at := newWorld(), three()
		change(w, at)
		if _, err := Open(t.Context(), w.options().Options, at...); err == nil || w.count("network create") != 0 || len(w.starts) != 0 {
			t.Errorf("%s: Open() = %v after %q", what, err, w.calls())
		}
	}
	if _, err := Open(t.Context(), w.options().Options); err == nil {
		t.Error("Open() took no endpoint")
	}
}

// An endpoint that the others can do without is left out with whatever it has, and they go on.
func TestTheOthersDoWithoutOne(t *testing.T) {
	t.Parallel()
	for what, c := range map[string]struct {
		change func(w *world, at []Endpoint)
		says   string
		asked  bool // the engine was asked for its gateway
	}{
		"a credential": {func(_ *world, at []Endpoint) {
			at[1].Token = func(context.Context) (string, error) { return "", errors.New("made up: locked") }
		}, "made up: locked", false},
		"a gateway": {func(w *world, _ []Endpoint) {
			w.starter = func(n int) error {
				if n > 1 && n < 5 { // the three tries of the second
					return errors.New("made-up engine failure")
				}
				return nil
			}
		}, "the gateway of openrouter ended 3 times", true},
	} {
		w, at, why := newWorld(), three(), ""
		c.change(w, at)
		at[1].Without = func(err error) { why = err.Error() }
		all, err := Open(t.Context(), w.options().Options, at...)
		if err != nil || len(all) != 3 || all[0] == nil || all[1] != nil || all[2] == nil {
			t.Fatalf("%s: Open() = %v, %v", what, all, err)
		}
		if !strings.Contains(why, c.says) || strings.Contains(why, "ygg ") || strings.Contains(why, "fault") || (len(w.starts) > 2) != c.asked {
			t.Errorf("%s: it is left out for %q, after %d starts", what, why, len(w.starts))
		}
		if len(w.running) != 2 || w.count("network rm") != 0 {
			t.Errorf("%s: %v run, after %q", what, w.running, w.calls())
		}
		if _, err := all[2].Begin(t.Context(), "pi", []string{"glimmer"}); err != nil {
			t.Errorf("%s: a session at another: %v", what, err)
		}
		if err := CloseAll([]*Gateway{all[0], all[2]}); err != nil || len(w.running) != 0 || len(w.networks) != 0 {
			t.Errorf("%s: left %v and %v, %v", what, w.running, w.networks, err)
		}
	}
	// With none left there is nothing to make, and an interrupt leaves nothing out.
	w, at := newWorld(), three()[:1]
	at[0].Token = func(context.Context) (string, error) { return "short", nil }
	at[0].Without = func(error) {}
	if all, err := Open(t.Context(), w.options().Options, at...); err != nil || len(all) != 1 || all[0] != nil || w.count("network create") != 0 {
		t.Errorf("Open() = %v, %v after %q", all, err, w.calls())
	}
	ctx, cancel := context.WithCancel(t.Context())
	at[0].Token = func(context.Context) (string, error) { cancel(); return "", ctx.Err() }
	if _, err := Open(ctx, w.options().Options, at...); !errors.Is(err, context.Canceled) {
		t.Errorf("an interrupted Open() = %v", err)
	}
}

// A look at the network waits for a start that is under way: the engine can show the container before ygg has its name.
func TestALookWaitsForAStart(t *testing.T) {
	t.Parallel()
	w := newWorld()
	shown, go_ := make(chan struct{}), make(chan struct{})
	o := w.options().Options
	o.start = func(context.Context, gleipnir.Engine, gleipnir.Spec) (*process, error) {
		w.mu.Lock()
		w.running["made-up-gateway"] = true
		w.mu.Unlock()
		close(shown)
		<-go_
		return &process{name: "made-up-gateway"}, nil
	}
	n, err := makeNetwork(t.Context(), o.withDefaults(), nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	started, looked := make(chan error, 1), make(chan error, 1)
	go func() { _, err := n.start(t.Context(), gleipnir.Spec{}); started <- err }()
	<-shown
	go func() { looked <- n.look(t.Context()) }()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := n.look(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a look during a start = %v", err)
	}
	close(go_)
	if err := errors.Join(<-started, <-looked); err != nil {
		t.Error(err)
	}
}

// What a ygg that was killed left between the first gateway and the last, or after them.
func TestWhatIsLeftOfSeveral(t *testing.T) {
	t.Parallel()
	const one, two, last = "ygg-gateway-" + testRun + "-aa", "ygg-gateway-" + testRun + "-bb", "ygg-gateway-" + testRun + "-cc"
	for what, left := range map[string][]string{
		"the network alone":              nil,
		"one of three, which still ends": {one + " running"},
		"one that ended, one never ran":  {one + " exited", two + " created"},
		"all of them, none has ended":    {one + " running", two + " running", last + " running"},
		"all of them, and one has":       {one + " running", two + " exited", last + " running"},
	} {
		w := newWorld()
		w.left, w.leftNetworks = left, []string{"ygg-gw-" + testRun}
		w.dies = 2
		all := openThree(t, w, func(o *Options) { o.leftPoll, o.leftWait = 5*time.Millisecond, time.Second })
		calls := w.calls()
		if rm := slices.Index(calls, "network rm ygg-gw-"+testRun); len(w.left) != 0 || rm < 0 || rm > slices.Index(calls, "start") {
			t.Errorf("%s: left %v after %q", what, w.left, calls)
		}
		if len(all) != 3 {
			t.Errorf("%s: %d gateways", what, len(all))
		}
	}
	// One that goes on running is another ygg's, and no credential is asked for.
	w := newWorld()
	w.left = []string{one + " exited", two + " running"}
	o, at := w.options().Options, three()
	o.leftPoll, o.leftWait = time.Millisecond, 20*time.Millisecond
	at[0].Token = func(context.Context) (string, error) { t.Error("a credential was asked for"); return "", nil }
	if _, err := Open(t.Context(), o, at...); err == nil || !strings.Contains(err.Error(), two+" is running") {
		t.Errorf("Open() = %v", err)
	}
}

// sideBySide is a gateway whose Close ends once the other's has begun, or after a second with an error.
type sideBySide struct{ mine, other chan struct{} }

func (c sideBySide) Close() error {
	close(c.mine)
	select {
	case <-c.other:
		return nil
	case <-time.After(time.Second):
		return errors.New("it waited for the other")
	}
}

func TestTheGatewaysCloseSideBySide(t *testing.T) {
	t.Parallel()
	a, b := make(chan struct{}), make(chan struct{})
	if err := CloseAll([]sideBySide{{a, b}, {b, a}}); err != nil {
		t.Error(err)
	}
}

func TestTheNamesOfTheGateways(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{Host("rack"): true, "ygg-gateway": true, "YGG-Gateway-rack": true, "db": false, "my-ygg-gateway": false} {
		if IsHost(name) != want {
			t.Errorf("IsHost(%q) = %v", name, !want)
		}
	}
}
