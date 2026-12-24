package credentials

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
)

// needRoles is a config with a role for each way a role does or does not need a credential.
func needRoles() *schema.Factory {
	return &schema.Factory{Roles: map[string]schema.Role{
		"planner":  {Agent: "claude-code", Model: "sonnet"},
		"reviewer": {Agent: "opencode", Model: "openrouter/x/y"},
		"coder":    {Agent: "pi", Model: "openrouter/x/y"},
		"local":    {Agent: "opencode", Model: "local/qwen"},
		"other":    {Agent: "pi", Model: "local/qwen"},
		"spare":    {Agent: "scripted", Model: "none"},
	}}
}

func TestNeedRefusesACredentialWithNoSource(t *testing.T) {
	t.Parallel()
	const claude = "credentials.claude: CLAUDE_CODE_OAUTH_TOKEN is not set: name a command under credentials.claude, or set the variable"
	const openrouter = "credentials.openrouter: OPENROUTER_API_KEY is not set: name a command under credentials.openrouter, or set the variable"
	f := needRoles()
	for _, c := range []struct {
		name, role, want string
		environ          []string
	}{
		{"claude-code", "planner", claude, environ()},
		{"claude-code, an empty variable", "planner", claude, environ("CLAUDE_CODE_OAUTH_TOKEN=")},
		{"opencode", "reviewer", openrouter, environ("CLAUDE_CODE_OAUTH_TOKEN=made-up")},
		{"pi", "coder", openrouter, environ()},
	} {
		err := New(&schema.Factory{}, c.environ, nil, true).Need(context.Background(), f, []string{c.role})
		if err == nil || err.Error() != c.want || !errors.Is(err, ErrNotSet) {
			t.Errorf("%s: Need() = %v, want %q wrapping ErrNotSet", c.name, err, c.want)
		}
	}
}

func TestNeedAsksOnlyForTheRolesGiven(t *testing.T) {
	t.Parallel()
	f := needRoles()
	none := New(&schema.Factory{}, environ(), nil, true)
	if err := none.Need(context.Background(), f, []string{"local", "other", "spare"}); err != nil {
		t.Errorf("Need(local and scripted roles) with no source = %v", err)
	}
	set := New(&schema.Factory{}, environ("CLAUDE_CODE_OAUTH_TOKEN=made-up"), nil, true)
	if err := set.Need(context.Background(), f, []string{"planner", "local"}); err != nil {
		t.Errorf("Need(claude-code) with its variable and none for openrouter = %v", err)
	}
	// A credential with a command needs no variable, and its command runs once.
	runs := filepath.Join(t.TempDir(), "runs")
	cfg := &schema.Factory{Credentials: map[string]schema.CredentialSource{
		schema.CredentialClaude: {Command: script(t, `echo claude >> "$1"; echo made-up-value`, runs)},
	}}
	h := New(cfg, environ(), nil, true)
	for range 2 {
		if err := h.Need(context.Background(), f, []string{"planner"}); err != nil {
			t.Fatalf("Need() with a command = %v", err)
		}
	}
	if n := lines(t, runs); n != 1 {
		t.Errorf("the command ran %d times, want once", n)
	}
}

// The tracker a caller gives is the one of a run's item: its token is asked for, however the entry names it.
func TestNeedAsksForTheTrackersToken(t *testing.T) {
	t.Parallel()
	ctx, f := context.Background(), needRoles()
	runs := filepath.Join(t.TempDir(), "runs")
	byVariable := schema.FactoryTracker{Project: "acme/shop", TokenEnv: "SHOP_TOKEN"}
	byCommand := func(body string) schema.FactoryTracker {
		return schema.FactoryTracker{Project: "acme/shop", Token: &schema.CredentialSource{Command: script(t, body, runs)}}
	}
	err := New(&schema.Factory{}, environ(), nil, true).Need(ctx, f, nil, byVariable)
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
		if err := New(&schema.Factory{}, c.environ, nil, true).Need(ctx, f, nil, c.entry); err != nil {
			t.Errorf("%s: Need() = %v", name, err)
		}
	}
	h, command := New(&schema.Factory{}, environ(), nil, true), byCommand(`echo ran >> "$1"; echo made-up-token`)
	for range 2 {
		if err := h.Need(ctx, f, nil, command); err != nil {
			t.Fatalf("Need(a command) = %v", err)
		}
	}
	if n := lines(t, runs); n != 1 {
		t.Errorf("the tracker's command ran %d times, want once", n)
	}
	err = New(&schema.Factory{}, environ(), nil, true).Need(ctx, f, nil, byCommand(`exit 1`))
	if want := "trackers.acme/shop.token: the command sh failed: exit status 1"; err == nil || err.Error() != want {
		t.Errorf("Need(a command that fails) = %v, want %q", err, want)
	}
}

// Every variable is looked at before any command runs, so that nobody unlocks a secret tool for a run that is refused.
func TestNeedLooksAtEveryVariableBeforeAnyCommand(t *testing.T) {
	t.Parallel()
	ctx, f := context.Background(), needRoles()
	runs := filepath.Join(t.TempDir(), "runs")
	command := script(t, `echo ran >> "$1"; echo made-up-value`, runs)
	claude := &schema.Factory{Credentials: map[string]schema.CredentialSource{schema.CredentialClaude: {Command: command}}}
	// The role with the command comes first; the one with no variable is the tracker's or a later role's.
	for name, need := range map[string]func() error{
		"a later role's variable": func() error {
			return New(claude, environ(), nil, true).Need(ctx, f, []string{"planner", "reviewer"})
		},
		"the tracker's variable": func() error {
			return New(claude, environ(), nil, true).Need(ctx, f, []string{"planner"}, schema.FactoryTracker{Project: "acme/shop", TokenEnv: "SHOP_TOKEN"})
		},
		"a role's variable, before the tracker's command": func() error {
			return New(&schema.Factory{}, environ(), nil, true).Need(ctx, f, []string{"reviewer"},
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
