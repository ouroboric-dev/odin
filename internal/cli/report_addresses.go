package cli

import (
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/ouroboric-dev/odin/internal/engine"
)

// lookedUp is what ygg says of a look-up (internal/gateway, address.go): the host, and what the look-up gave.
var lookedUp = regexp.MustCompile(`((?:\b|\\[nrt]|\[[0-9;]*m)(?:looking up |lookup ))([A-Za-z0-9][A-Za-z0-9.-]*)((?:: | on [\[0-9])[^"\n]*)`)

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
	text = inEachLine(text, func(line string) string {
		return ledTo.ReplaceAllStringFunc(line, func(said string) string {
			m := ledTo.FindStringSubmatch(said)
			if _, err := netip.ParseAddr(m[3]); err != nil { // of a folder, and not of a host
				return said
			}
			return redacted + m[2] + m[3]
		})
	})
	cut := func(words *regexp.Regexp) {
		text = inEachLine(text, func(line string) string { return words.ReplaceAllLiteralString(line, redacted) })
	}
	for {
		was := text
		text = lookedUp.ReplaceAllString(text, "${1}"+redacted+"${3}") // what follows can say it once more
		if text == was {
			break
		}
	}
	for _, u := range urls {
		if short := shortHost(u); short != nil {
			for _, words := range short {
				text = inEachLine(text, func(line string) string { return words.ReplaceAllString(line, "${1}"+redacted+"${2}") })
			}
		} else if address := engine.AddressIn(u); address != nil {
			cut(address)
		}
	}
	slices.SortFunc(ips, func(a, b string) int { return len(b) - len(a) })
	for _, ip := range slices.Compact(ips) {
		cut(regexp.MustCompile(`(?i)\[?\b` + regexp.QuoteMeta(ip) + `\b\]?`))
	}
	return portAfter.ReplaceAllLiteralString(text, redacted)
}

// inEachLine is text with change made to each part between two breaks, and then to the whole. A line of the ledger holds the line
// breaks of a text as JSON writes them, a backslash and an n: that n is no part of the word after it, and has to stay for the line
// to be JSON. After a backslash of the text itself, as in a path, the letter is the word's, which the whole then shows.
func inEachLine(text string, change func(string) string) string {
	var out strings.Builder
	from := 0
	for _, at := range breaks.FindAllStringIndex(text, -1) {
		out.WriteString(change(text[from:at[0]]))
		out.WriteString(text[at[0]:at[1]])
		from = at[1]
	}
	out.WriteString(change(text[from:]))
	return cutLetter.ReplaceAllStringFunc(change(out.String()), func(found string) string {
		if strings.Count(found, `\`)%2 == 0 {
			return found
		}
		return `\` + found // the letter of an escape was cut, and a backslash alone is no JSON
	})
}

// breaks are the escapes of JSON, and the colours of a terminal, whose own escape may have been taken out.
var breaks = regexp.MustCompile(`\\(?:[bfnrt]|u[0-9A-Fa-f]{4})|\x1b?\[[0-9;]*m`)

var cutLetter = regexp.MustCompile(`\\+` + regexp.QuoteMeta(redacted))

// portAfter is a port that is left of an address that was cut.
var portAfter = regexp.MustCompile(regexp.QuoteMeta(redacted) + `:[0-9]{1,5}\b`)

// shortHost finds the host of the url in a text where it is a host, when its name has no dot: in a url, with the port of the
// endpoint, and where an error of a look-up or a connection names it. Elsewhere such a name is a word, or that of an endpoint or a
// step. It is nil for any other host. Each has the words to keep before and after the host in its two groups.
func shortHost(endpoint string) []*regexp.Regexp {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || u.Hostname() == "localhost" || strings.ContainsAny(u.Hostname(), ".:") {
		return nil
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	host := regexp.QuoteMeta(u.Hostname())
	const starts = `(^|[^.\w-])` // not in a longer name, such as endpoints.NAME
	var found []*regexp.Regexp
	for _, words := range []string{
		`()\b[a-z][a-z0-9+.-]*://` + host + `(?:(?::[0-9]+)?` + regexp.QuoteMeta(strings.TrimSuffix(u.Path, "/")) + `\b|(?::[0-9]+)?\b)()`,
		starts + host + `:` + port + `\b()`,
		`((?:looking up|lookup|resolve host:|hostname|ENOTFOUND|EAI_AGAIN) \\?["'` + "`" + `]?)` + host + `\b()`,
		`((?:failed to resolve |\bhost=)\\?["'])` + host + `\b()`, // Python's
		starts + host + `\b(\\?["'` + "`" + `]?(?: port [0-9]|: (?:no such host|Name or service not known|Temporary failure|nodename nor servname)))`,
	} {
		found = append(found, regexp.MustCompile(`(?im)`+words))
	}
	return found
}
