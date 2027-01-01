package run

import (
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
)

// A strict run sends its prompts to an endpoint of the operator's own only when the operator says that it is private,
// and only where nobody on the way can read them.
func TestAStrictRunAndAnOwnEndpoint(t *testing.T) {
	t.Parallel()
	const (
		notPrivate = "endpoints.home: privacy is strict, and the endpoint does not say private: true"
		open       = "endpoints.home.url: privacy is strict, so the address must be https, or a server on this machine"
	)
	for name, c := range map[string]struct {
		endpoint string
		e        schema.Endpoint
		want     string
	}{
		"https and private":         {"home", schema.Endpoint{URL: "https://models.example/v1", Private: true}, ""},
		"this machine and private":  {"home", schema.Endpoint{URL: "http://127.0.0.1:8080/v1", Private: true}, ""},
		"localhost and private":     {"home", schema.Endpoint{URL: "http://localhost:8080/v1", Private: true}, ""},
		"https and not private":     {"home", schema.Endpoint{URL: "https://models.example/v1"}, notPrivate},
		"this machine, not private": {"home", schema.Endpoint{URL: "http://127.0.0.1:8080/v1"}, notPrivate},
		"private and in the open":   {"home", schema.Endpoint{URL: "http://192.0.2.7:8080/v1", Private: true}, open},
		"claude":                    {schema.EndpointClaude, schema.Endpoint{}, ""},
		"openrouter":                {schema.EndpointOpenRouter, schema.Endpoint{}, ""},
	} {
		f := &schema.Factory{Privacy: "strict", Endpoints: map[string]schema.Endpoint{c.endpoint: c.e}}
		got := ""
		if err := checkPrivacy(f, c.endpoint); err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("%s: checkPrivacy() = %q, want %q", name, got, c.want)
		}
		f.Privacy = "standard"
		if err := checkPrivacy(f, c.endpoint); err != nil {
			t.Errorf("%s: checkPrivacy() of a standard run = %v, want nil", name, err)
		}
		if strings.Contains(got, "example") || strings.Contains(got, "192.0.2.7") {
			t.Errorf("%s: the refusal shows the address: %s", name, got)
		}
	}
}
