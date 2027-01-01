package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"syscall"

	"github.com/ouroboric-dev/gungnir/schema"
)

// Which address a gateway may reach (change model-endpoints, R14). The gateway dials what ygg gives it and judges no
// address itself, so this is the only place that refuses one.

// lookUpError says why the name of an endpoint gives a gateway no address. A run keeps its text in its records, so the text
// names the endpoint as the config does, and never the host or an address: those are in detail, for the terminal alone.
type lookUpError struct {
	text, detail string
	refused      bool // an address came that no gateway may reach
	cause        error
}

func (e *lookUpError) Error() string { return e.text }
func (e *lookUpError) Unwrap() error { return e.cause }

// sayDetail shows on the terminal what the text of err leaves out.
func (o Options) sayDetail(err error) {
	if e := (*lookUpError)(nil); errors.As(err, &e) && e.detail != "" && o.Say != nil {
		o.Say(e.detail)
	}
}

// where is how an endpoint is reached: the parts of its url, and whether they mean the socket of this machine.
type where struct {
	scheme, name string
	port         int
	path         string
	socket       bool
}

// OnThisMachine returns the address of an endpoint that is a server on this machine, which a gateway reaches through a
// socket alone, and false for any other.
func OnThisMachine(e schema.Endpoint) (netip.AddrPort, bool, error) {
	if !e.OnThisMachine() {
		return netip.AddrPort{}, false, nil
	}
	w, err := whereOf(e)
	return netip.AddrPortFrom(netip.AddrFrom4([4]byte{127, 0, 0, 1}), uint16(w.port)), true, err //nolint:gosec // a url's port, which whereOf read
}

// whereOf reads the url of an endpoint, which has the one form that the config gives it.
func whereOf(e schema.Endpoint) (where, error) {
	u, err := url.Parse(e.URL)
	if err != nil || u.Hostname() == "" {
		return where{}, errors.New("the endpoint's url is no address") // err holds the url
	}
	w := where{scheme: u.Scheme, name: u.Hostname(), port: map[string]int{"https": 443, "http": 80}[u.Scheme],
		path: u.EscapedPath(), socket: e.OnThisMachine()}
	if p := u.Port(); p != "" {
		if w.port, err = strconv.Atoi(p); err != nil {
			return where{}, errors.New("the port of the endpoint's url is no number")
		}
	}
	// The config is refused for both of these before a run. A gateway cannot serve them.
	if a, err := netip.ParseAddr(w.name); err == nil && !a.Is4() {
		return where{}, errors.New("the endpoint's url holds an IPv6 address")
	}
	if w.scheme != "http" && w.scheme != "https" || w.port < 1 || w.port > 65535 || w.socket && w.scheme != "http" {
		return where{}, errors.New("the endpoint's url must be http on this machine, and http or https elsewhere")
	}
	return w, nil
}

// lookUp returns the IPv4 addresses that host leads to, the one of the endpoint that the config calls endpoint: a gateway
// has no IPv6. When one address is refused, all are: a name that also leads there is not the name of a server elsewhere.
// network is the run's own, or "" before it is made.
func (o Options) lookUp(ctx context.Context, endpoint, host, network string) ([]string, error) {
	all, err := o.lookup(ctx, host)
	if err != nil {
		return nil, &lookUpError{text: "endpoints." + endpoint + ": its name could not be looked up on this machine",
			detail: fmt.Sprintf("looking up %s: %v", host, err), cause: err}
	}
	if err := o.judge(ctx, endpoint, host, all, network); err != nil {
		return nil, err
	}
	var out []string
	for _, a := range all {
		if a = a.Unmap(); a.Is4() {
			out = append(out, a.String())
		}
	}
	if len(out) == 0 {
		return nil, &lookUpError{text: "endpoints." + endpoint + ": its name has no IPv4 address, and a gateway reaches IPv4 alone",
			detail: fmt.Sprintf("looking up %s: %v", host, all)}
	}
	return out, nil
}

const blocker = ". A blocker of names can answer so: look at the resolver and the hosts file of this machine"

// judge refuses the addresses of host when one is of this machine, link-local, in a network of the engine, or not the
// address of one machine. It asks this machine and the engine each time, since both change during a run. A link-local
// IPv6 address beside an IPv4 one is passed over: a machine of a home network can have both, and no gateway dials it.
func (o Options) judge(ctx context.Context, endpoint, host string, all []netip.Addr, network string) error {
	networks, err := engineNetworks(ctx, o.podman, network)
	if err != nil {
		return err
	}
	hasIPv4 := slices.ContainsFunc(all, func(a netip.Addr) bool { return a.Unmap().Is4() })
	for _, a := range all {
		if hasIPv4 && a.Unmap().Is6() && a.IsLinkLocalUnicast() {
			continue
		}
		for _, a := range forms(a) {
			own, err := o.own(a)
			if err != nil {
				return fmt.Errorf("the addresses of this machine cannot be read: %w", err)
			}
			where, help := "", ""
			switch {
			case a.IsUnspecified(), a.Is4() && a.As4()[0] == 0:
				where, help = "this machine", blocker
			case own, a.IsLoopback():
				where, help = "this machine", ". A server on this machine is named by localhost or 127.0.0.1 in the url"
			case a.IsLinkLocalUnicast():
				where = "a link-local address"
			case a.IsMulticast(), a.Is4() && a.As4()[0] >= 240:
				where = "an address that is not of one machine"
			}
			for _, n := range networks {
				if where == "" && n.subnet.Contains(a) {
					where, help = "the network "+n.name+" of the container engine", ". For a server in a container, publish its port on "+
						"this machine and name it by localhost and that port in the url"
				}
			}
			if _, known := schema.KnownEndpoint(endpoint); known {
				help = blocker // no server of the operator's has that name
			}
			if where != "" {
				return &lookUpError{text: "endpoints." + endpoint + ": its name leads to " + where + ", which no gateway may reach" + help,
					detail: fmt.Sprintf("%s leads to %s", host, a), refused: true}
			}
		}
	}
	return nil
}

// forms returns a without its zone, and the IPv4 address that it holds when it is an IPv6 address of a form that
// carries one.
func forms(a netip.Addr) []netip.Addr {
	a = a.WithZone("").Unmap()
	out := []netip.Addr{a}
	if a.Is4() {
		return out
	}
	b := a.As16()
	if netip.MustParsePrefix("2002::/16").Contains(a) { // 6to4
		return append(out, netip.AddrFrom4([4]byte(b[2:6])))
	}
	for _, p := range []string{"::/96", "::ffff:0:0:0/96", "64:ff9b::/96", "64:ff9b:1::/48"} { // compatible, translated, NAT64
		if netip.MustParsePrefix(p).Contains(a) {
			return append(out, netip.AddrFrom4([4]byte(b[12:])))
		}
	}
	return out
}

// ownAddress says whether a is of this machine: an interface has it, or the kernel takes it as its own by a route. For the
// second a socket is connected to it, which sends nothing with UDP: its own end is then a itself. Without a route there,
// or without IPv6, a is not here; any other failure is an error, which has no address in it.
func ownAddress(a netip.Addr) (bool, error) {
	all, err := net.InterfaceAddrs()
	if err != nil {
		return false, err
	}
	for _, i := range all {
		if n, ok := i.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(n.IP); ok && ip.Unmap() == a {
				return true, nil
			}
		}
	}
	if a.IsLinkLocalUnicast() || a.IsMulticast() { // the kernel wants to know the interface, and both are refused anyway
		return false, nil
	}
	c, err := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(netip.AddrPortFrom(a, 9)))
	if err != nil {
		for _, not := range []error{syscall.ENETUNREACH, syscall.EHOSTUNREACH, syscall.EADDRNOTAVAIL, syscall.EAFNOSUPPORT} {
			if errors.Is(err, not) {
				return false, nil
			}
		}
		if op := (*net.OpError)(nil); errors.As(err, &op) {
			err = op.Err
		}
		return false, err
	}
	defer c.Close()
	from, err := netip.ParseAddrPort(c.LocalAddr().String())
	return err == nil && from.Addr().Unmap() == a, err
}

type engineNetwork struct {
	name   string
	subnet netip.Prefix
}

// engineNetworks returns the subnets of the engine's networks. They are more than the run's own: from the gateway's
// container each of them leads to containers, and to no server elsewhere. When run is set, the network of that name has
// to be among them.
func engineNetworks(ctx context.Context, podman func(context.Context, ...string) (string, error), run string) ([]engineNetwork, error) {
	out, err := podman(ctx, "network", "ls", "--format", "json")
	if err != nil {
		return nil, err
	}
	var said []struct {
		Name    string `json:"name"`
		Driver  string `json:"driver"`
		Options struct {
			Mode string `json:"mode"`
		} `json:"options"`
		Subnets []struct {
			Subnet string `json:"subnet"`
		} `json:"subnets"`
	}
	if err := json.Unmarshal([]byte(out), &said); err != nil {
		return nil, errors.New("the engine does not say which networks it has")
	}
	var all []engineNetwork
	for _, n := range said {
		// Such a one hangs on the operator's own network.
		if n.Driver == "macvlan" || n.Driver == "ipvlan" || n.Options.Mode == "unmanaged" {
			continue
		}
		for _, s := range n.Subnets {
			p, err := netip.ParsePrefix(s.Subnet)
			if err != nil {
				return nil, fmt.Errorf("the engine gives its network %s a subnet that is none", n.Name)
			}
			all = append(all, engineNetwork{n.Name, p})
		}
	}
	if run != "" && !slices.ContainsFunc(all, func(n engineNetwork) bool { return n.name == run }) {
		return nil, fmt.Errorf("the engine does not say which subnet the network %s has", run)
	}
	return all, nil
}
