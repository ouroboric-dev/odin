package gateway

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
)

const provider = "api.anthropic.com"

// Another machine's address of each kind that an operator's own network has, and one of the internet.
const elsewhere = "192.0.2.7 10.1.2.3 172.16.5.5 192.168.7.9 100.64.0.9"

func isRefused(err error) bool {
	e := (*lookUpError)(nil)
	return errors.As(err, &e) && e.refused
}

func addrs(list string) (out []netip.Addr) {
	for _, s := range strings.Fields(list) {
		out = append(out, netip.MustParseAddr(s))
	}
	return out
}

func TestAnAddressThatIsRefused(t *testing.T) {
	t.Parallel()
	const machine, linkLocal, network, noOne = " leads to this machine", " leads to a link-local address", " leads to the network ", " leads to an address that is not of one machine"
	for list, why := range map[string]string{
		"127.0.0.1":              machine,
		"127.8.9.1":              machine,
		"0.0.0.0":                machine, // Linux takes it to this machine
		"0.1.2.3":                machine,
		"::":                     machine,
		"::1":                    machine,
		"192.168.7.20":           machine, // what an interface has
		"2001:db8::20":           machine,
		"169.254.169.254":        linkLocal, // the metadata of a cloud
		"169.254.1.2":            linkLocal, // this machine, as the engine names it to a container
		"fe80::1":                linkLocal,
		"fe80::1%eth0":           linkLocal,
		"10.88.0.1":              network + "podman",
		"10.89.4.7":              network + "ygg-gw-run",
		"fd00:89::7":             network + "six",
		"fd00:89::7%eth0":        network + "six",
		"224.0.0.1":              noOne,
		"239.1.2.3":              noOne,
		"240.0.0.1":              noOne,
		"255.255.255.255":        noOne,
		"ff02::1":                noOne,
		"::ffff:127.0.0.1":       machine, // IPv4 inside IPv6, in each form
		"::ffff:10.89.4.7":       network + "ygg-gw-run",
		"::ffff:169.254.169.254": linkLocal,
		"::127.0.0.1":            machine,
		"::ffff:0:127.0.0.1":     machine,
		"64:ff9b::127.0.0.1":     machine,
		"64:ff9b::a9fe:a9fe":     linkLocal,
		"64:ff9b:1::10.89.4.7":   network + "ygg-gw-run",
		"2002:7f00:1::":          machine,
		"2002:c0a8:714::1":       machine,
		"192.0.2.7 127.0.0.1":    machine, // one of several
		"127.0.0.1 192.0.2.7":    machine,
		"192.0.2.7 ::1":          machine,
		"192.0.2.7 2001:db8::20": machine,
		elsewhere:                "",
		"100.64.0.1":             "", // 100.64.0.0/10 is what Tailscale gives the machines of a home network
		"100.127.255.254":        "",
		// IPv6 of another machine is left out, since a gateway has none.
		"192.0.2.7 2001:db8::1 64:ff9b::192.0.2.8 2002:c000:207::1": "",
		// A machine of a home network can have a link-local one too. It takes nothing from the rules of the others.
		"192.168.1.30 fe80::5%eth0": "",
		"fe80::5%eth0 192.168.1.30": "",
		"fe80::5 127.0.0.1":         machine,
		"fe80::5 2001:db8::1":       linkLocal,
	} {
		w := newWorld()
		w.addresses = addrs(list)
		w.subnets = map[string][]string{"podman": {"10.88.0.0/16"}, "ygg-gw-run": {"10.89.4.0/24"}, "six": {"10.89.5.0/24", "fd00:89::/64"}}
		o := w.options().withDefaults()
		o.own = func(a netip.Addr) (bool, error) { return slices.Contains(addrs("192.168.7.20 2001:db8::20"), a), nil }
		got, err := o.lookUp(t.Context(), "home", "models.example", "ygg-gw-run")
		switch {
		case why == "":
			if err != nil || !slices.Equal(got, slices.DeleteFunc(strings.Fields(list), func(a string) bool { return strings.Contains(a, ":") })) {
				t.Errorf("%s: %v, %v", list, got, err)
			}
		case got != nil || !isRefused(err) || !strings.HasPrefix(err.Error(), "endpoints.home: its name") || !strings.Contains(err.Error(), why):
			t.Errorf("%s: %v, %v; want it refused as %s", list, got, err, why)
		}
	}
}

// What cannot be judged is not taken.
func TestAnAddressThatCannotBeJudged(t *testing.T) {
	t.Parallel()
	for what, change := range map[string]func(*world, *Options){
		"the interfaces": func(_ *world, o *Options) {
			o.own = func(netip.Addr) (bool, error) { return false, errors.New("made up") }
		},
		"no list of networks":         func(w *world, _ *Options) { w.lists = "no list" },
		"a subnet that is none":       func(w *world, _ *Options) { w.subnets["podman"] = []string{"10.88"} },
		"the run's network is absent": func(w *world, _ *Options) { delete(w.subnets, "ygg-gw-run") },
		"the run's has no subnet":     func(w *world, _ *Options) { w.subnets["ygg-gw-run"] = nil },
	} {
		w := newWorld()
		w.subnets = map[string][]string{"podman": {"10.88.0.0/16"}, "ygg-gw-run": {"10.89.4.0/24"}}
		o := w.options().withDefaults()
		change(w, &o)
		if got, err := o.lookUp(t.Context(), "home", "models.example", "ygg-gw-run"); err == nil || isRefused(err) {
			t.Errorf("%s: %v, %v", what, got, err)
		}
	}
}

// A network of the engine that hangs on the operator's own one holds other machines.
func TestANetworkOfTheEngineOnTheOperatorsOwn(t *testing.T) {
	t.Parallel()
	w := newWorld()
	w.addresses = addrs("192.168.7.9")
	for how, taken := range map[string]bool{`"driver":"macvlan"`: true, `"driver":"ipvlan"`: true, `"driver":"bridge","options":{"mode":"unmanaged"}`: true,
		`"driver":"bridge"`: false, `"driver":"bridge","options":{"isolate":"true"}`: false} {
		w.lists = `[{"name":"lan",` + how + `,"subnets":[{"subnet":"192.168.7.0/24"}]},{"name":"dhcp","driver":"macvlan"}]`
		if got, err := w.options().withDefaults().lookUp(t.Context(), "home", "models.example", ""); taken != (err == nil && len(got) == 1) || taken == isRefused(err) {
			t.Errorf("%s: %v, %v", how, got, err)
		}
	}
}

func TestTheSecondLookup(t *testing.T) {
	t.Parallel()
	w := newWorld()
	o := w.options()
	o.refresh = 10 * time.Millisecond
	var mu sync.Mutex
	var said []string
	o.Say = func(s string) { mu.Lock(); defer mu.Unlock(); said = append(said, s) }
	open(t, o)
	sent := func() (out []string) {
		for _, l := range w.lines() {
			if strings.HasPrefix(l, `{"addresses"`) {
				out = append(out, l)
			}
		}
		return out
	}
	set := func(list string) { w.mu.Lock(); defer w.mu.Unlock(); w.addresses = addrs(list) }
	lookups := func() int { w.mu.Lock(); defer w.mu.Unlock(); return w.lookups }
	bad := []string{"127.0.0.1", "::1", "::ffff:127.0.0.1", "192.0.2.8 127.0.0.1", "169.254.169.254", "10.89.0.9"}
	for _, list := range bad {
		set(list)
		before := lookups()
		waitFor(t, "three more look-ups", func() bool { return lookups() > before+3 })
	}
	if got := sent(); !slices.Equal(got, []string{`{"addresses":["192.0.2.7"]}`}) {
		t.Errorf("the gateway got %q", got)
	}
	shown := func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(said) }
	if s := shown(); len(s) != 1 || !strings.Contains(s[0], "keeps the addresses of before: endpoints.claude: ") || !strings.Contains(s[0], "("+provider+" leads to 127.0.0.1)") {
		t.Errorf("the terminal shows %q; want one line", s)
	}
	set("192.0.2.8")
	waitFor(t, "the good address", func() bool { return slices.Contains(sent(), `{"addresses":["192.0.2.8"]}`) })
	// It is shown again after a good one.
	set("127.0.0.1")
	waitFor(t, "a second line", func() bool { return len(shown()) == 2 })
}

// The addresses that a refused look-up keeps are the last good ones: a gateway that is started again gets them.
func TestTheLastGoodAddressesAreKept(t *testing.T) {
	t.Parallel()
	w := newWorld()
	o := w.options()
	o.refresh = 10 * time.Millisecond
	open(t, o)
	set := func(list string) { w.mu.Lock(); defer w.mu.Unlock(); w.addresses = addrs(list) }
	lookups := func() int { w.mu.Lock(); defer w.mu.Unlock(); return w.lookups }
	const last = `{"addresses":["192.0.2.8","192.0.2.9"]}`
	set("192.0.2.8 192.0.2.9")
	waitFor(t, "the second addresses", func() bool { return slices.Contains(w.lines(), last) })
	set("192.0.2.7 127.0.0.1")
	before := lookups()
	waitFor(t, "three more look-ups", func() bool { return lookups() > before+3 })
	w.restart(t, 1)
	if got := w.sent(2); len(got) < 2 || got[1] != last {
		t.Errorf("the gateway that was started again got %q", got)
	}
}

// What a person reads, and what a run keeps of it: the text goes into the ledger and run.json, so it has neither the host nor
// an address. Those are on the terminal alone.
func TestWhatALookUpSays(t *testing.T) {
	t.Parallel()
	const blocker = "endpoints.claude: its name leads to this machine, which no gateway may reach. A blocker of names can answer so: look at the resolver and the hosts file of this machine"
	for what, c := range map[string]struct {
		endpoint, addresses string
		err                 error
		text, detail        string
	}{
		"a server in a container": {"home", "10.88.0.4", nil, "endpoints.home: its name leads to the network podman of the container engine, which no gateway may reach. " +
			"For a server in a container, publish its port on this machine and name it by localhost and that port in the url", "models.example leads to 10.88.0.4"},
		"a server here": {"home", "127.0.0.1", nil, "endpoints.home: its name leads to this machine, which no gateway may reach. " +
			"A server on this machine is named by localhost or 127.0.0.1 in the url", "models.example leads to 127.0.0.1"},
		"a provider in a container": {"openrouter", "10.88.0.4", nil, "endpoints.openrouter: its name leads to the network podman of the container engine, which no gateway may reach. " +
			"A blocker of names can answer so: look at the resolver and the hosts file of this machine", "models.example leads to 10.88.0.4"},
		"a blocker":            {"claude", "0.0.0.0", nil, blocker, "models.example leads to 0.0.0.0"},
		"the hosts file":       {"claude", "127.0.0.1", nil, blocker, "models.example leads to 127.0.0.1"},
		"a blocker of its own": {"home", "0.0.0.0", nil, strings.Replace(blocker, "claude", "home", 1), "models.example leads to 0.0.0.0"},
		"IPv6 alone":           {"home", "2001:db8::1", nil, "endpoints.home: its name has no IPv4 address, and a gateway reaches IPv4 alone", "looking up models.example: [2001:db8::1]"},
		"no such host": {"home", "", &net.DNSError{Err: "no such host", Name: "models.example", Server: "192.168.1.1:53"},
			"endpoints.home: its name could not be looked up on this machine", "looking up models.example: lookup models.example on 192.168.1.1:53: no such host"},
	} {
		w := newWorld()
		w.addresses, w.lookupErr = addrs(c.addresses), c.err
		var said []string
		o := w.options().withDefaults()
		o.Say = func(s string) { said = append(said, s) }
		_, err := o.lookUp(t.Context(), c.endpoint, "models.example", "")
		if err == nil || err.Error() != c.text {
			t.Errorf("%s: %v\nwant %s", what, err, c.text)
			continue
		}
		if o.sayDetail(fmt.Errorf("made up: %w", err)); !slices.Equal(said, []string{c.detail}) {
			t.Errorf("%s: the terminal shows %q, want %q", what, said, c.detail)
		}
	}
}

// Nothing of a gateway that did not open, or that keeps its addresses, has the host or an address, but for the terminal.
func TestNoAddressIsKept(t *testing.T) {
	t.Parallel()
	const secret = "10.99.98.97"
	clean := func(what, text string) {
		t.Helper()
		for _, s := range []string{secret, provider, "192.168.1.1"} {
			if strings.Contains(text, s) {
				t.Errorf("%s holds %s: %s", what, s, text)
			}
		}
	}
	for what, change := range map[string]func(*world){
		"a refused look-up": func(w *world) { w.subnets["other"] = []string{"10.99.98.0/24"} },
		"a failed look-up": func(w *world) {
			w.lookupErr = &net.DNSError{Err: "no such host", Name: provider, Server: "192.168.1.1:53"}
		},
		"the run's network": func(w *world) { w.made = "10.99.98.0/24" },
	} {
		w := newWorld()
		w.addresses = addrs(secret)
		change(w)
		o := w.options()
		var said []string
		o.Say = func(s string) { said = append(said, s) }
		_, err := openOne(t.Context(), o)
		if err == nil {
			t.Fatalf("%s: the gateway opened", what)
		}
		clean(what, err.Error())
		if len(said) != 1 || !strings.Contains(said[0], provider) {
			t.Errorf("%s: the terminal shows %q", what, said)
		}
	}

	w := newWorld()
	o := w.options()
	o.Log = filepath.Join(t.TempDir(), "gateway.jsonl")
	o.refresh = 10 * time.Millisecond
	shown := make(chan string, 1)
	o.Say = func(s string) { shown <- s }
	g := open(t, o)
	w.mu.Lock()
	w.subnets["other"], w.addresses = []string{"10.99.98.0/24"}, addrs(secret)
	w.mu.Unlock()
	if s := <-shown; !strings.Contains(s, secret) {
		t.Errorf("the terminal shows %q", s)
	}
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(o.Log)
	if err != nil {
		t.Fatal(err)
	}
	clean("the log", string(b))
}

// The first look-up comes before the run's network, which can be given a subnet that holds the address.
func TestTheRunsNetworkTakesTheAddress(t *testing.T) {
	t.Parallel()
	w := newWorld()
	w.addresses = addrs("10.89.0.9")
	o := w.options()
	_, err := openOne(t.Context(), o)
	if !isRefused(err) || !strings.Contains(err.Error(), "the network ygg-gw-"+o.Run) {
		t.Errorf("Open() = %v", err)
	}
	if slices.Contains(w.calls(), "start") || len(w.networks) != 0 {
		t.Errorf("the engine ran %q", w.calls())
	}
}

func TestAFirstLookUpThatIsRefused(t *testing.T) {
	t.Parallel()
	w := newWorld()
	w.addresses = addrs("127.0.0.1")
	if _, err := openOne(t.Context(), w.options()); !isRefused(err) {
		t.Errorf("Open() = %v", err)
	}
	if slices.ContainsFunc(w.calls(), func(c string) bool { return c == "start" || strings.HasPrefix(c, "network create") }) {
		t.Errorf("the engine ran %q", w.calls())
	}
}

func TestWhereAnEndpointIs(t *testing.T) {
	t.Parallel()
	for url, want := range map[string]where{
		"http://localhost:8088/v1":      {scheme: "http", name: "localhost", port: 8088, path: "/v1", socket: true},
		"http://127.0.0.1":              {scheme: "http", name: "127.0.0.1", port: 80, socket: true},
		"https://models.example/v1":     {scheme: "https", name: "models.example", port: 443, path: "/v1"},
		"https://models.example:8443":   {scheme: "https", name: "models.example", port: 8443},
		"http://192.168.7.9:8080/a/b":   {scheme: "http", name: "192.168.7.9", port: 8080, path: "/a/b"},
		"http://127.0.0.2:8080":         {scheme: "http", name: "127.0.0.2", port: 8080}, // refused when it is looked up
		"http://box.localhost:8080":     {scheme: "http", name: "box.localhost", port: 8080},
		"http://localhost.example:8080": {scheme: "http", name: "localhost.example", port: 8080},
	} {
		if got, err := whereOf(schema.Endpoint{URL: url}); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, %v", url, got, err)
		}
	}
	for _, url := range []string{"https://localhost/v1", "https://127.0.0.1:8443", "http://[::1]:8080", "https://[::ffff:127.0.0.1]/v1", "ftp://models.example:21", "http://models.example:0", "", "models.example"} {
		if got, err := whereOf(schema.Endpoint{URL: url}); err == nil {
			t.Errorf("%s: %+v; want it refused", url, got)
		}
	}
}

// The resolver of this machine gives an address in a url back as it is, so it is judged like a name's.
func TestAnAddressInAURL(t *testing.T) {
	t.Parallel()
	w := newWorld()
	o := w.options()
	o.lookup = nil
	o.Options = o.withDefaults()
	if got, err := o.lookUp(context.Background(), "home", "192.0.2.7", ""); err != nil || !slices.Equal(got, []string{"192.0.2.7"}) {
		t.Errorf("%v, %v", got, err)
	}
	if _, err := o.lookUp(context.Background(), "home", "127.0.0.2", ""); !isRefused(err) {
		t.Errorf("127.0.0.2: %v", err)
	}
}

func TestAnAddressOfThisMachine(t *testing.T) {
	t.Parallel()
	for a, want := range map[string]bool{"127.0.0.1": true, "192.0.2.7": false, "2001:db8::1": false,
		"fe80::1": false, "ff02::1": false, "255.255.255.255": false} {
		if got, err := ownAddress(netip.MustParseAddr(a)); err != nil || got != want {
			t.Errorf("%s: %v, %v", a, got, err)
		}
	}
}
