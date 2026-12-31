package credentials

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
)

// The holder gives a credential by the name of its endpoint: from the command or the variable that the entry names,
// from the usual variable at claude and openrouter when it names none, and nothing at an own endpoint that names none.
func TestTheCredentialOfAnEndpoint(t *testing.T) {
	t.Parallel()
	runs := filepath.Join(t.TempDir(), "runs")
	f := &schema.Factory{Endpoints: map[string]schema.Endpoint{
		schema.EndpointClaude:     {},
		schema.EndpointOpenRouter: {Credential: &schema.CredentialSource{Env: "TEAM_ROUTER_KEY"}},
		"by-command":              {Credential: &schema.CredentialSource{Command: script(t, `echo run >> "$1"; echo made-up-command`, runs)}},
		"by-variable":             {Credential: &schema.CredentialSource{Env: "MINE_KEY"}},
		"open":                    {},
	}}
	env := environ("CLAUDE_CODE_OAUTH_TOKEN=made-up-claude", "OPENROUTER_API_KEY=made-up-usual",
		"TEAM_ROUTER_KEY=made-up-team", "MINE_KEY=made-up-mine", "OTHER=kept")
	var out taken
	h := New(f, env, nil, true, Unsetting(out.unset))
	defer h.Close()
	for endpoint, want := range map[string]string{
		schema.EndpointClaude: "made-up-claude", schema.EndpointOpenRouter: "made-up-team",
		"by-command": "made-up-command", "by-variable": "made-up-mine", "open": "",
	} {
		for range 2 {
			if got, err := h.Get(context.Background(), endpoint); err != nil || got != want {
				t.Errorf("Get(%s) = %q, %v, want %q", endpoint, got, err, want)
			}
		}
	}
	if n := lines(t, runs); n != 1 {
		t.Errorf("the command ran %d times, want once", n)
	}
	if _, err := h.Get(context.Background(), "other"); err == nil || errors.Is(err, ErrNotSet) {
		t.Errorf("Get(other) = %v, want a refusal of an endpoint the config does not have", err)
	}
	// Every variable that holds a credential is out of what ygg starts, the usual ones too.
	for _, name := range []string{"CLAUDE_CODE_OAUTH_TOKEN", "OPENROUTER_API_KEY", "TEAM_ROUTER_KEY", "MINE_KEY"} {
		if !slices.Contains(out.names, name) {
			t.Errorf("%s stays in the environment: %q", name, out.names)
		}
	}
	// Each of them is a value to hide. The usual variable of openrouter is one, though the entry names another.
	values, err := h.Values(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"made-up-claude", "made-up-usual", "made-up-team", "made-up-mine", "made-up-command"} {
		if !slices.Contains(values, want) {
			t.Errorf("Values() has no %q: %q", want, values)
		}
	}
}

// The command of one endpoint sees the variable of no other.
func TestTheCommandOfAnEndpointSeesNoOtherCredential(t *testing.T) {
	t.Parallel()
	f := known()
	f.Endpoints["by-variable"] = schema.Endpoint{Credential: &schema.CredentialSource{Env: "MINE_KEY"}}
	f.Endpoints["by-command"] = from(script(t, `echo "[$MINE_KEY$CLAUDE_CODE_OAUTH_TOKEN$OPENROUTER_API_KEY$PLAIN]"`))
	h := New(f, environ("MINE_KEY=made-up-mine", "CLAUDE_CODE_OAUTH_TOKEN=made-up-claude", "OPENROUTER_API_KEY=made-up-key", "PLAIN=kept"), nil, true)
	defer h.Close()
	if got, err := h.Get(context.Background(), "by-command"); err != nil || got != "[kept]" {
		t.Errorf("the command saw %q, %v, want [kept]", got, err)
	}
}

func TestTheSourcesOfTheEndpointsGiven(t *testing.T) {
	t.Parallel()
	f := known()
	f.Endpoints[schema.EndpointClaude] = from([]string{"op", "made-up-item"})
	f.Endpoints["mine"] = schema.Endpoint{Credential: &schema.CredentialSource{Env: "MINE_KEY"}}
	f.Endpoints["open"] = schema.Endpoint{}
	h := New(f, environ("MINE_KEY=made-up"), nil, true)
	defer h.Close()
	got := h.Sources(f, []string{"claude", "mine", "open", "openrouter"})
	want := []Source{
		{Key: "endpoints.claude.credential", Program: "op"},
		{Key: "endpoints.mine.credential", EnvVar: "MINE_KEY", Set: true},
		{Key: "endpoints.openrouter.credential", EnvVar: "OPENROUTER_API_KEY"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("Sources() = %+v, want %+v", got, want)
	}
}
