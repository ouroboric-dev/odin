package gateway

import (
	"context"
	"errors"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
)

// Another machine's address of each kind that an operator's own network has, and one of the internet.
const elsewhere = "192.0.2.7 10.1.2.3 172.16.5.5 192.168.7.9 100.64.0.9"

func addrs(list string) (out []netip.Addr) {
	for _, s := range strings.Fields(list) {
		out = append(out, netip.MustParseAddr(s))
	}
	return out
}

func TestAnAddressThatIsRefused(t *testing.T) {
	t.Parallel()
	const machine, linkLocal, network, noOne = "an address of this machine", "a link-local address", "in the network ", "not the address of one machine"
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
	} {
		w := newWorld()
		w.addresses = addrs(list)
		w.subnets = map[string][]string{"podman": {"10.88.0.0/16"}, "ygg-gw-run": {"10.89.4.0/24"}, "six": {"10.89.5.0/24", "fd00:89::/64"}}
		o := w.options().withDefaults()
		o.own = func() ([]netip.Addr, error) { return addrs("192.168.7.20 2001:db8::20"), nil }
		got, err := o.lookUp(t.Context(), "models.example", "ygg-gw-run")
		switch {
		case why == "":
			if err != nil || !slices.Equal(got, strings.Fields(strings.Split(list, " 2001:")[0])) {
				t.Errorf("%s: %v, %v", list, got, err)
			}
		case got != nil || !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "models.example leads to ") || !strings.Contains(err.Error(), why):
			t.Errorf("%s: %v, %v; want it refused as %s", list, got, err, why)
		}
	}
}

// What cannot be judged is not taken.
func TestAnAddressThatCannotBeJudged(t *testing.T) {
	t.Parallel()
	for what, change := range map[string]func(*world, *Options){
		"the interfaces":              func(_ *world, o *Options) { o.own = func() ([]netip.Addr, error) { return nil, errors.New("made up") } },
		"no list of networks":         func(w *world, _ *Options) { w.lists = "no list" },
		"a subnet that is none":       func(w *world, _ *Options) { w.subnets["podman"] = []string{"10.88"} },
		"the run's network is absent": func(w *world, _ *Options) { delete(w.subnets, "ygg-gw-run") },
		"the run's has no subnet":     func(w *world, _ *Options) { w.subnets["ygg-gw-run"] = nil },
	} {
		w := newWorld()
		w.subnets = map[string][]string{"podman": {"10.88.0.0/16"}, "ygg-gw-run": {"10.89.4.0/24"}}
		o := w.options().withDefaults()
		change(w, &o)
		if got, err := o.lookUp(t.Context(), "models.example", "ygg-gw-run"); err == nil || errors.Is(err, errRefused) {
			t.Errorf("%s: %v, %v", what, got, err)
		}
	}
}

// A network of the engine that hangs on the operator's own one holds other machines.
func TestANetworkOfTheEngineOnTheOperatorsOwn(t *testing.T) {
	t.Parallel()
	w := newWorld()
	w.addresses = addrs("192.168.7.9")
	w.lists = `[{"name":"lan","driver":"macvlan","subnets":[{"subnet":"192.168.7.0/24"}]},{"name":"dhcp","driver":"ipvlan"}]`
	if got, err := w.options().withDefaults().lookUp(t.Context(), "models.example", ""); err != nil || len(got) != 1 {
		t.Errorf("%v, %v", got, err)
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
	if s := shown(); len(s) != 1 || !strings.Contains(s[0], "keeps the addresses of before: "+provider+" leads to 127.0.0.1") {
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

// A server in a container has an address that leads nowhere from the gateway's: the message says what to write.
func TestAServerInAContainer(t *testing.T) {
	t.Parallel()
	w := newWorld()
	w.addresses = addrs("10.88.0.4")
	_, err := w.options().withDefaults().lookUp(t.Context(), "models.example", "")
	if want := "models.example leads to 10.88.0.4, so no gateway may reach it: this is in the network podman of the container engine; " +
		"for a server in a container, publish its port on this machine and name it by localhost and that port in the url"; err == nil || err.Error() != want {
		t.Errorf("%v\nwant %s", err, want)
	}
}

// The first look-up comes before the run's network, which can be given a subnet that holds the address.
func TestTheRunsNetworkTakesTheAddress(t *testing.T) {
	t.Parallel()
	w := newWorld()
	w.addresses = addrs("10.89.0.9")
	o := w.options()
	_, err := Open(t.Context(), o)
	if !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "in the network ygg-gw-"+o.Run) {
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
	if _, err := Open(t.Context(), w.options()); !errors.Is(err, errRefused) {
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
	for _, url := range []string{"https://localhost/v1", "https://127.0.0.1:8443", "http://[::1]:8080", "https://[::ffff:127.0.0.1]/v1", "", "models.example"} {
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
	o = o.withDefaults()
	if got, err := o.lookUp(context.Background(), "192.0.2.7", ""); err != nil || !slices.Equal(got, []string{"192.0.2.7"}) {
		t.Errorf("%v, %v", got, err)
	}
	if _, err := o.lookUp(context.Background(), "127.0.0.2", ""); !errors.Is(err, errRefused) {
		t.Errorf("127.0.0.2: %v", err)
	}
}

// The addresses that this machine's interfaces have are asked for by the program itself.
func TestTheAddressesOfThisMachine(t *testing.T) {
	t.Parallel()
	got, err := ownAddresses()
	if err != nil || !slices.Contains(got, netip.MustParseAddr("127.0.0.1")) {
		t.Errorf("%v, %v", got, err)
	}
}
