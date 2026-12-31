package gateway

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
)

// The first line says strict or not, and all else that the program needs to know of the endpoint.
func TestAStrictRunIsSaid(t *testing.T) {
	t.Parallel()
	const secret, none = `"credential":"` + madeUp + `"`, `"credential":null`
	for what, c := range map[string]struct {
		name, url, socket, line string
		open, strict            bool // open: no credential
	}{
		"claude":               {name: "claude", line: `"kind":"claude",` + secret + `,"strict":false`},
		"claude, strict":       {name: "claude", strict: true, line: `"kind":"claude",` + secret + `,"strict":true`},
		"openrouter, strict":   {name: "openrouter", strict: true, line: `"kind":"openrouter",` + secret + `,"strict":true`},
		"an own one, strict":   {name: "home", url: "https://models.example/v1", strict: true, line: `"kind":"own",` + secret + `,"strict":true,"address":{"scheme":"https","name":"models.example","port":443,"path":"/v1"}`},
		"without a credential": {name: "home", url: "http://192.0.2.7:8080", open: true, line: `"kind":"own",` + none + `,"strict":false,"address":{"scheme":"http","name":"192.0.2.7","port":8080,"path":""}`},
		"on this machine":      {name: "home", url: "http://localhost:8080/v1", socket: "/made/up/socket", open: true, line: `"kind":"own",` + none + `,"strict":false,"socket":{"path":"/v1"}`},
	} {
		w := newWorld()
		o := w.options()
		o.Name, o.Endpoint, o.Socket, o.Strict = c.name, schema.Endpoint{URL: c.url}, c.socket, c.strict
		o.Log = filepath.Join(t.TempDir(), "gateway.jsonl")
		if c.open {
			o.Token = nil
		}
		if c.socket != "" {
			o.refresh = time.Millisecond // and still there is no look-up
		}
		g := open(t, o)
		w.restart(t, 1)
		want := []string{`{"endpoint":{` + c.line + `}}`, `{"addresses":["192.0.2.7"]}`, `{"beat":true}`}
		looks := 1
		if c.socket != "" {
			want, looks = slices.Delete(want, 1, 2), 0
		}
		for n := range 2 {
			if got := w.sent(n + 1); !slices.Equal(got, want) {
				t.Errorf("%s: the start %d got %q\nwant %q", what, n+1, got, want)
			}
			w.mu.Lock()
			if got := w.starts[n].Socket; got != c.socket || w.lookups != looks {
				t.Errorf("%s: the start %d has the socket %q, after %d look-ups", what, n+1, got, w.lookups)
			}
			w.mu.Unlock()
		}
		if err := g.Close(); err != nil {
			t.Errorf("%s: %v", what, err)
		}
		if b, err := os.ReadFile(o.Log); err != nil || !strings.Contains(string(b), `"reason":"no line for too long`) {
			t.Errorf("%s: the log holds %s, %v", what, b, err)
		}
	}
}

// What the program would end for, or could not serve, is refused before the credential is asked for.
func TestAnEndpointThatIsRefused(t *testing.T) {
	t.Parallel()
	for what, c := range map[string]struct {
		name, url, socket, why string
		open                   bool
	}{
		"no address":          {name: "home", why: "is no address"},
		"no socket":           {name: "home", url: "http://localhost:8080", why: "through a socket"},
		"a socket for claude": {name: "claude", socket: "/made/up/socket", why: "through a socket"},
		"no credential":       {name: "openrouter", open: true, why: "needs its credential"},
	} {
		w := newWorld()
		o := w.options()
		o.Name, o.Endpoint, o.Socket = c.name, schema.Endpoint{URL: c.url}, c.socket
		o.Token = func(context.Context) (string, error) {
			t.Errorf("%s: the credential was asked for", what)
			return madeUp, nil
		}
		if c.open {
			o.Token = nil
		}
		if _, err := Open(t.Context(), o); err == nil || !strings.HasPrefix(err.Error(), "endpoints."+c.name) || !strings.Contains(err.Error(), c.why) {
			t.Errorf("%s: %v", what, err)
		}
		if len(w.calls()) != 0 {
			t.Errorf("%s: the engine ran %q", what, w.calls())
		}
	}
}

// A begin that names another program, or several models where one is allowed, would end the gateway for every session.
func TestASessionThatTheEndpointDoesNotServe(t *testing.T) {
	t.Parallel()
	for name, sessions := range map[string]map[string][]string{
		"claude":     {"opencode": {"m"}, "": {"m"}},
		"openrouter": {"claude-code": {"m"}, "pi": {"m", "n"}, "opencode": {""}},
	} {
		w := newWorld()
		o := w.options()
		o.Name = name
		g := open(t, o)
		for program, models := range sessions {
			if _, err := g.Begin(t.Context(), program, models); err == nil {
				t.Errorf("%s: a session of %q with %q began", name, program, models)
			}
		}
		if slices.Contains(w.keys(), "begin") {
			t.Errorf("%s: ygg wrote %q", name, w.lines())
		}
	}
}
