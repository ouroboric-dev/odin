package cli

import (
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"github.com/ouroboric-dev/odin/internal/engine"
)

// lookedUp is what ygg says of a look-up (internal/gateway, address.go): the host, and what the look-up gave.
var lookedUp = regexp.MustCompile(`\b(looking up |lookup )([A-Za-z0-9][A-Za-z0-9.-]*)((?:: | on [\[0-9])[^"\n]*)`)

// ledTo is the other thing that it says: a host and one address of it.
var ledTo = regexp.MustCompile(`([A-Za-z0-9][A-Za-z0-9.-]*)( leads to )([0-9A-Fa-f:.]*[0-9A-Fa-f])\b`)

// ipLike is what can be an IP address, with a port or without.
var ipLike = regexp.MustCompile(`\[?[0-9A-Fa-f]*[.:][0-9A-Fa-f:.]*[0-9A-Fa-f]\]?(:[0-9]+)?`)

// cutAddresses puts [REDACTED] in the place of each address of the endpoints at urls, and of the hosts and IP addresses that ygg
// itself names when it looks one up. An address that a host led to is cut wherever it stands, and a port after any of them.
func cutAddresses(text string, urls []string) string {
	var ips []string
	learn := func(said string) {
		for _, w := range ipLike.FindAllString(said, -1) {
			a, err := netip.ParseAddr(strings.Trim(w, "[]"))
			if at, withPort := netip.ParseAddrPort(w); withPort == nil {
				a, err = at.Addr(), nil
			}
			if err == nil && !a.IsLoopback() && !a.IsUnspecified() { // those name any machine
				ips = append(ips, a.String())
			}
		}
	}
	for _, m := range lookedUp.FindAllStringSubmatch(text, -1) {
		learn(m[3])
	}
	for _, m := range ledTo.FindAllStringSubmatch(text, -1) {
		learn(m[3])
	}
	text = ledTo.ReplaceAllStringFunc(text, func(said string) string {
		m := ledTo.FindStringSubmatch(said)
		if _, err := netip.ParseAddr(m[3]); err != nil { // of a folder, and not of a host
			return said
		}
		return redacted + m[2] + m[3]
	})
	for {
		was := text
		text = lookedUp.ReplaceAllString(text, "${1}"+redacted+"${3}") // what follows can say it once more
		if text == was {
			break
		}
	}
	for _, u := range urls {
		if address := engine.AddressIn(u); address != nil {
			text = address.ReplaceAllLiteralString(text, redacted)
		}
	}
	slices.SortFunc(ips, func(a, b string) int { return len(b) - len(a) })
	for _, ip := range slices.Compact(ips) {
		text = regexp.MustCompile(`(?i)\[?\b`+regexp.QuoteMeta(ip)+`\b\]?`).ReplaceAllLiteralString(text, redacted)
	}
	return portAfter.ReplaceAllLiteralString(text, redacted)
}

// portAfter is a port that is left of an address that was cut.
var portAfter = regexp.MustCompile(regexp.QuoteMeta(redacted) + `:[0-9]{1,5}\b`)
