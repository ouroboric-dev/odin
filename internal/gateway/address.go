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

	"github.com/ouroboric-dev/gungnir/schema"
)

// Which address a gateway may reach (change model-endpoints, R14). The gateway dials what ygg gives it and judges no
// address itself, so this is the only place that refuses one.

// errRefused is wrapped by the error of an address that no gateway may reach.
var errRefused = errors.New("no gateway may reach it")

// where is how an endpoint is reached: the parts of its url, and whether they mean the socket of this machine.
type where struct {
	scheme, name string
	port         int
	path         string
	socket       bool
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
	if w.port == 0 || w.socket && w.scheme != "http" {
		return where{}, errors.New("the endpoint's url must be http on this machine, and http or https elsewhere")
	}
	return w, nil
}

// lookUp returns the IPv4 addresses that host leads to, since a gateway has no IPv6. When one address of any kind is
// refused, all are: a name that also leads there is not the name of a server elsewhere. network is the run's own, or
// "" before it is made.
func (o Options) lookUp(ctx context.Context, host, network string) ([]string, error) {
	all, err := o.lookup(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("looking up %s: %w", host, err)
	}
	if err := o.judge(ctx, host, all, network); err != nil {
		return nil, err
	}
	var out []string
	for _, a := range all {
		if a = a.Unmap(); a.Is4() {
			out = append(out, a.String())
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s has no IPv4 address", host)
	}
	return out, nil
}

// judge refuses the addresses of host when one is of this machine, link-local, in a network of the engine, or not the
// address of one machine. It asks for the interfaces and the networks each time, since both change during a run.
func (o Options) judge(ctx context.Context, host string, all []netip.Addr, network string) error {
	own, err := o.own()
	if err != nil {
		return fmt.Errorf("the addresses of this machine cannot be read: %w", err)
	}
	networks, err := engineNetworks(ctx, o.podman, network)
	if err != nil {
		return err
	}
	for _, a := range all {
		for _, a := range forms(a) {
			why := ""
			switch {
			case a.IsLoopback(), a.IsUnspecified(), a.Is4() && a.As4()[0] == 0, slices.Contains(own, a):
				why = "an address of this machine; a server on this machine is named by localhost or 127.0.0.1 in the url"
			case a.IsLinkLocalUnicast():
				why = "a link-local address"
			case a.IsMulticast(), a.Is4() && a.As4()[0] >= 240:
				why = "not the address of one machine"
			}
			for _, n := range networks {
				if why == "" && n.subnet.Contains(a) {
					why = "in the network " + n.name + " of the container engine; for a server in a container, " +
						"publish its port on this machine and name it by localhost and that port in the url"
				}
			}
			if why != "" {
				return fmt.Errorf("%s leads to %s, so %w: this is %s", host, a, errRefused, why)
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

// ownAddresses returns the addresses that the interfaces of this machine have.
func ownAddresses() ([]netip.Addr, error) {
	all, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	var out []netip.Addr
	for _, a := range all {
		if n, ok := a.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(n.IP); ok {
				out = append(out, ip.Unmap())
			}
		}
	}
	return out, nil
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
		Subnets []struct {
			Subnet string `json:"subnet"`
		} `json:"subnets"`
	}
	if err := json.Unmarshal([]byte(out), &said); err != nil {
		return nil, errors.New("the engine does not say which networks it has")
	}
	var all []engineNetwork
	for _, n := range said {
		if n.Driver == "macvlan" || n.Driver == "ipvlan" { // such a one hangs on the operator's own network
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
