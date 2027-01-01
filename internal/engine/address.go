package engine

import (
	"net/netip"
	"net/url"
	"regexp"
	"strings"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/run"
)

// withoutAddress cuts the address of the endpoint of st out of the words of a session that failed, before they are recorded
// (change model-endpoints, R30), at claude and openrouter too. A session at an endpoint does not know its address, but what
// a server or a program says can hold it.
func withoutAddress(s *run.Setup, st run.Step, res gungnir.Result, err error) (gungnir.Result, error) {
	if st.Endpoint == "" || err == nil && res.Status != gungnir.StatusFailed {
		return res, err
	}
	address := AddressIn(s.Config.Endpoints[st.Endpoint].URL)
	if address == nil {
		return res, err
	}
	cut := func(text string) string {
		return address.ReplaceAllLiteralString(text, "[the address of "+st.Endpoint+"]")
	}
	res.Summary = cut(res.Summary)
	return res, reword(err, cut)
}

// AddressIn finds the address of an endpoint's url in a text: the url itself, its host with the port, and its host alone.
// It is nil when the url names none.
func AddressIn(endpoint string) *regexp.Regexp {
	u, bad := url.Parse(endpoint)
	if bad != nil || u.Host == "" {
		return nil
	}
	origin := regexp.QuoteMeta(u.Scheme + "://" + u.Host)
	words := []string{origin + regexp.QuoteMeta(strings.TrimSuffix(u.Path, "/")) + `\b`, origin + `\b`}
	if u.Port() != "" {
		words = append(words, regexp.QuoteMeta(u.Host)+`\b`)
	}
	// Many texts name this machine, and that says nothing of the endpoint.
	if at, err := netip.ParseAddr(u.Hostname()); u.Hostname() != "localhost" && (err != nil || !at.IsLoopback()) {
		words = append(words, `\b`+regexp.QuoteMeta(u.Hostname())+`\b`)
	}
	return regexp.MustCompile(`(?i)` + strings.Join(words, "|"))
}
