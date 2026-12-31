package credentials

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
)

func TestNeedRefusesACredentialWithNoSource(t *testing.T) {
	t.Parallel()
	const claude = "endpoints.claude.credential: CLAUDE_CODE_OAUTH_TOKEN is not set: name a command under endpoints.claude.credential, or set the variable"
	const openrouter = "endpoints.openrouter.credential: OPENROUTER_API_KEY is not set: name a command under endpoints.openrouter.credential, or set the variable"
	const mine = "endpoints.mine.credential: MINE_KEY is not set: name a command under endpoints.mine.credential, or set the variable"
	f := known()
	f.Endpoints["mine"] = schema.Endpoint{Credential: &schema.CredentialSource{Env: "MINE_KEY"}}
	for _, c := range []struct {
		name, endpoint, want string
		environ              []string
	}{
		{"claude", "claude", claude, environ()},
		{"claude, an empty variable", "claude", claude, environ("CLAUDE_CODE_OAUTH_TOKEN=")},
		{"openrouter", "openrouter", openrouter, environ("CLAUDE_CODE_OAUTH_TOKEN=made-up")},
		{"an own endpoint", "mine", mine, environ("CLAUDE_CODE_OAUTH_TOKEN=made-up")},
	} {
		err := New(f, c.environ, nil, true).Need(context.Background(), []string{c.endpoint})
		if err == nil || err.Error() != c.want || !errors.Is(err, ErrNotSet) {
			t.Errorf("%s: Need() = %v, want %q wrapping ErrNotSet", c.name, err, c.want)
		}
	}
}

func TestNeedAsksOnlyForTheEndpointsGiven(t *testing.T) {
	t.Parallel()
	set := New(known(), environ("CLAUDE_CODE_OAUTH_TOKEN=made-up"), nil, true)
	if err := set.Need(context.Background(), []string{schema.EndpointClaude}); err != nil {
		t.Errorf("Need(claude) with its variable and none for openrouter = %v", err)
	}
	if err := New(known(), environ(), nil, true).Need(context.Background(), nil); err != nil {
		t.Errorf("Need(no endpoint) with no source = %v", err)
	}
}

// The tracker a caller gives is the one of a run's item: its token is asked for, however the entry names it.
func TestNeedAsksForTheTrackersToken(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	runs := filepath.Join(t.TempDir(), "runs")
	byVariable := schema.FactoryTracker{Project: "acme/shop", TokenEnv: "SHOP_TOKEN"}
	byCommand := func(body string) schema.FactoryTracker {
		return schema.FactoryTracker{Project: "acme/shop", Token: &schema.CredentialSource{Command: script(t, body, runs)}}
	}
	err := New(&schema.Factory{}, environ(), nil, true).Need(ctx, nil, byVariable)
	want := "trackers.acme/shop.token: SHOP_TOKEN is not set: name a command under trackers.acme/shop.token, or set the variable"
	if err == nil || err.Error() != want || !errors.Is(err, ErrNotSet) {
		t.Errorf("Need(token_env) = %v, want %q wrapping ErrNotSet", err, want)
	}
	for name, c := range map[string]struct {
		entry   schema.FactoryTracker
		environ []string
	}{
		"set":           {byVariable, environ("SHOP_TOKEN=made-up")},
		"set and empty": {byVariable, environ("SHOP_TOKEN=")}, // the adapter is handed it as it is
		"no token":      {schema.FactoryTracker{Project: "acme/shop"}, environ()},
	} {
		if err := New(&schema.Factory{}, c.environ, nil, true).Need(ctx, nil, c.entry); err != nil {
			t.Errorf("%s: Need() = %v", name, err)
		}
	}
	h, command := New(&schema.Factory{}, environ(), nil, true), byCommand(`echo ran >> "$1"; echo made-up-token`)
	for range 2 {
		if err := h.Need(ctx, nil, command); err != nil {
			t.Fatalf("Need(a command) = %v", err)
		}
	}
	if n := lines(t, runs); n != 1 {
		t.Errorf("the tracker's command ran %d times, want once", n)
	}
	err = New(&schema.Factory{}, environ(), nil, true).Need(ctx, nil, byCommand(`exit 1`))
	if want := "trackers.acme/shop.token: the command sh failed: exit status 1"; err == nil || err.Error() != want {
		t.Errorf("Need(a command that fails) = %v, want %q", err, want)
	}
}

// Every variable is looked at before any command runs, so that nobody unlocks a secret tool for a run that is refused.
func TestNeedLooksAtEveryVariableBeforeAnyCommand(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	runs := filepath.Join(t.TempDir(), "runs")
	command := script(t, `echo ran >> "$1"; echo made-up-value`, runs)
	claude := known()
	claude.Endpoints[schema.EndpointClaude] = from(command)
	// The endpoint with the command comes first; the one with no variable is the tracker's or a later endpoint's.
	for name, need := range map[string]func() error{
		"a later endpoint's variable": func() error {
			return New(claude, environ(), nil, true).Need(ctx, []string{schema.EndpointClaude, schema.EndpointOpenRouter})
		},
		"the tracker's variable": func() error {
			return New(claude, environ(), nil, true).Need(ctx, []string{schema.EndpointClaude}, schema.FactoryTracker{Project: "acme/shop", TokenEnv: "SHOP_TOKEN"})
		},
		"an endpoint's variable, before the tracker's command": func() error {
			return New(known(), environ(), nil, true).Need(ctx, []string{schema.EndpointOpenRouter},
				schema.FactoryTracker{Project: "acme/shop", Token: &schema.CredentialSource{Command: command}})
		},
	} {
		if err := need(); !errors.Is(err, ErrNotSet) {
			t.Errorf("%s: Need() = %v, want ErrNotSet", name, err)
		}
	}
	if n := lines(t, runs); n != 0 {
		t.Errorf("a command ran %d times before the refusal", n)
	}
}
