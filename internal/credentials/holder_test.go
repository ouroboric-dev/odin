package credentials

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
)

// environ is a made-up environment: a test never hands a command the environment of the test process.
func environ(more ...string) []string {
	return append([]string{"PATH=/usr/bin:/bin"}, more...)
}

// script writes body as a shell script and returns the command that runs it. The script is read by sh, not
// executed itself, so that a test running in parallel never meets "text file busy".
func script(t *testing.T, body string, args ...string) []string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secret-tool.sh")
	if err := os.WriteFile(path, []byte(body+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return append([]string{"sh", path}, args...)
}

func claudeBy(command []string) *schema.Factory {
	return &schema.Factory{Credentials: map[string]schema.CredentialSource{schema.CredentialClaude: {Command: command}}}
}

func lines(t *testing.T, path string) int {
	t.Helper()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Count(b, []byte("\n"))
}

func TestGetRunsTheCommandOnce(t *testing.T) {
	t.Parallel()
	runs := filepath.Join(t.TempDir(), "runs")
	var stderr bytes.Buffer
	h := New(claudeBy(script(t, `echo run >> "$1"; echo "unlocking" >&2; sleep 0.1; echo made-up-value`, runs)), environ(), &stderr, true)
	if n := lines(t, runs); n != 0 {
		t.Fatalf("the command ran %d times before the first need", n)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if got, err := h.Get(context.Background(), schema.CredentialClaude); err != nil || got != "made-up-value" {
				t.Errorf("Get() = %q, %v, want made-up-value", got, err)
			}
		})
	}
	wg.Wait()
	if got, err := h.Get(context.Background(), schema.CredentialClaude); err != nil || got != "made-up-value" {
		t.Errorf("a later Get() = %q, %v", got, err)
	}
	if n := lines(t, runs); n != 1 {
		t.Errorf("the command ran %d times, want once", n)
	}
	if got := stderr.String(); got != "unlocking\n" {
		t.Errorf("the holder's writer got %q, want the command's standard error and nothing else", got)
	}
}

func TestGetFromTheEnvironment(t *testing.T) {
	t.Parallel()
	for name, variable := range map[string]string{
		schema.CredentialClaude:     "CLAUDE_CODE_OAUTH_TOKEN",
		schema.CredentialOpenRouter: "OPENROUTER_API_KEY",
	} {
		if got := EnvVar(name); got != variable {
			t.Errorf("EnvVar(%s) = %q, want %q", name, got, variable)
		}
		// The last of two wins, as in a process environment.
		h := New(&schema.Factory{}, environ(variable+"=first", variable+"=made-up=value"), nil, true)
		if got, err := h.Get(context.Background(), name); err != nil || got != "made-up=value" {
			t.Errorf("Get(%s) = %q, %v", name, got, err)
		}
		for _, env := range [][]string{nil, environ(), environ(variable + "=")} {
			_, err := New(&schema.Factory{}, env, nil, true).Get(context.Background(), name)
			if !errors.Is(err, ErrNotSet) || err.Error() != variable+" is not set" {
				t.Errorf("Get(%s) with %q = %v, want ErrNotSet", name, env, err)
			}
		}
	}
	if _, err := New(nil, environ(), nil, true).Get(context.Background(), "other"); err == nil || errors.Is(err, ErrNotSet) {
		t.Errorf("Get(other) = %v, want a refusal of the name", err)
	}
}

func TestGetTrimsOneLineEnd(t *testing.T) {
	t.Parallel()
	for body, want := range map[string]string{
		`printf 'value'`:       "value",
		`printf 'value\n'`:     "value",
		`printf 'value\r\n'`:   "value",
		`printf 'value\n\n'`:   "value\n",
		`printf ' value \n'`:   " value ",
		`printf 'one\ntwo\n'`:  "one\ntwo",
		`printf 'value\r'`:     "value\r",
		`echo value; sleep 4&`: "value", // a tool may leave an agent behind that keeps its output open
	} {
		got, err := New(claudeBy(script(t, body)), environ(), nil, true).Get(context.Background(), schema.CredentialClaude)
		if err != nil || got != want {
			t.Errorf("Get() after %s = %q, %v, want %q", body, got, err, want)
		}
	}
}

func TestAFailedCommandNeverPrintsItsOutput(t *testing.T) {
	t.Parallel()
	runs := filepath.Join(t.TempDir(), "runs")
	command := script(t, `echo run >> "$1"; echo s3cret-value; echo "locked" >&2; exit 1`, runs, "vault/made-up-item")
	for terminal, hint := range map[bool]string{true: "", false: "; with no terminal, unlock the secret tool first"} {
		var stderr bytes.Buffer
		h := New(claudeBy(command), environ(), &stderr, terminal)
		before := lines(t, runs)
		got, err := h.Get(context.Background(), schema.CredentialClaude)
		want := "credentials.claude: the command sh failed: exit status 1" + hint
		if got != "" || err == nil || err.Error() != want {
			t.Fatalf("Get() = %q, %v, want %q", got, err, want)
		}
		if _, again := h.Get(context.Background(), schema.CredentialClaude); again == nil || again.Error() != want {
			t.Errorf("a second Get() = %v, want the same error", again)
		}
		if n := lines(t, runs) - before; n != 1 {
			t.Errorf("the command ran %d times, want once", n)
		}
		if got := stderr.String(); got != "locked\n" {
			t.Errorf("the holder's writer got %q, want the standard error alone", got)
		}
	}

	// A program that cannot start is named, and its arguments are not.
	h := New(claudeBy([]string{"no-such-secret-tool", "vault/made-up-item"}), environ(), nil, true)
	_, err := h.Get(context.Background(), schema.CredentialClaude)
	if err == nil || !strings.HasPrefix(err.Error(), "credentials.claude: the command no-such-secret-tool failed: ") ||
		strings.Contains(err.Error(), "vault/made-up-item") {
		t.Errorf("Get() = %v", err)
	}
}

// serial: it changes the package variable Timeout.
func TestTheCommandIsLimited(t *testing.T) {
	get := func(body string) (string, error) {
		return New(claudeBy(script(t, body, "vault/made-up-item")), environ(), nil, true).Get(context.Background(), schema.CredentialClaude)
	}
	for body, want := range map[string]string{
		`true`:                                "credentials.claude: the command sh printed nothing",
		`echo`:                                "credentials.claude: the command sh printed nothing",
		`printf '\r\n'`:                       "credentials.claude: the command sh printed nothing",
		`head -c 65537 /dev/zero | tr '\0' s`: "credentials.claude: the command sh printed more than 64 KiB",
		// A command that never stops printing still ends, and is reported for what it printed.
		`while :; do echo s3cret-value; done`: "credentials.claude: the command sh printed more than 64 KiB",
	} {
		if got, err := get(body); got != "" || err == nil || err.Error() != want {
			t.Errorf("Get() after %s gave %d bytes and %v, want %q", body, len(got), err, want)
		}
	}
	if got, err := get(`head -c 65536 /dev/zero | tr '\0' s`); err != nil || len(got) != 64<<10 {
		t.Errorf("Get() of 64 KiB gave %d bytes and %v", len(got), err)
	}

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := New(claudeBy(script(t, `echo s3cret-value`)), environ(), nil, true).Get(cancelled, schema.CredentialClaude)
	if !errors.Is(err, context.Canceled) || !strings.HasPrefix(err.Error(), "credentials.claude: the command sh ") {
		t.Errorf("Get() with a cancelled context = %v", err)
	}

	was := Timeout
	t.Cleanup(func() { Timeout = was })
	Timeout = 200 * time.Millisecond
	start := time.Now()
	got, err := get(`echo s3cret-value; sleep 5`)
	if want := "credentials.claude: the command sh did not end within 200ms"; got != "" || err == nil || err.Error() != want {
		t.Errorf("Get() = %q, %v, want %q", got, err, want)
	}
	if took := time.Since(start); took > 4*time.Second {
		t.Errorf("Get() took %s: the command was not stopped", took)
	}
}

func TestTracker(t *testing.T) {
	t.Parallel()
	runs := filepath.Join(t.TempDir(), "runs")
	byCommand := schema.FactoryTracker{Project: "acme/shop", TokenEnv: "",
		Token: &schema.CredentialSource{Command: script(t, `echo run >> "$1"; echo made-up-shop`, runs)}}
	other := schema.FactoryTracker{Project: "acme/blog",
		Token: &schema.CredentialSource{Command: script(t, `echo made-up-blog`)}}
	byVariable := schema.FactoryTracker{Project: "acme/docs", TokenEnv: "DOCS_TOKEN"}
	failing := schema.FactoryTracker{Project: "acme/bad",
		Token: &schema.CredentialSource{Command: script(t, `echo s3cret-value; exit 1`)}}
	f := &schema.Factory{Trackers: []schema.FactoryTracker{byCommand, other, byVariable, failing}}
	h := New(f, environ("DOCS_TOKEN=made-up-docs"), nil, true)
	ctx := context.Background()

	for _, c := range []struct {
		entry schema.FactoryTracker
		token string
		ok    bool
	}{
		{byCommand, "made-up-shop", true},
		{other, "made-up-blog", true},
		{byCommand, "made-up-shop", true},
		{byVariable, "made-up-docs", true},
		{schema.FactoryTracker{Project: "acme/open"}, "", false},
	} {
		token, ok, err := h.Tracker(ctx, c.entry)
		if token != c.token || ok != c.ok || err != nil {
			t.Errorf("Tracker(%s) = %q, %t, %v, want %q, %t", c.entry.Project, token, ok, err, c.token, c.ok)
		}
	}
	if n := lines(t, runs); n != 1 {
		t.Errorf("the command ran %d times, want once", n)
	}

	token, ok, err := h.Tracker(ctx, failing)
	if want := "trackers.acme/bad.token: the command sh failed: exit status 1"; token != "" || !ok || err == nil || err.Error() != want {
		t.Errorf("Tracker(acme/bad) = %q, %t, %v, want %q", token, ok, err, want)
	}
	token, ok, err = New(f, environ(), nil, true).Tracker(ctx, byVariable)
	if token != "" || !ok || !errors.Is(err, ErrNotSet) || err.Error() != "DOCS_TOKEN is not set" {
		t.Errorf("Tracker() with an unset variable = %q, %t, %v", token, ok, err)
	}
}

func TestACommandIsGivenNoCredentialVariable(t *testing.T) {
	t.Parallel()
	seen := filepath.Join(t.TempDir(), "seen")
	// The script writes which of these names are set, never a value.
	command := script(t, `for n in CLAUDE_CODE_OAUTH_TOKEN OPENROUTER_API_KEY SHOP_TOKEN DOCS_TOKEN KEPT; do
	eval "[ -n \"\${$n+set}\" ]" && echo "$n" >> "$1"
done
echo made-up-value`, seen)
	f := claudeBy(command)
	f.Trackers = []schema.FactoryTracker{
		{Project: "acme/shop", TokenEnv: "SHOP_TOKEN"},
		{Project: "acme/docs", TokenEnv: "DOCS_TOKEN"},
		{Project: "acme/blog", Token: &schema.CredentialSource{Command: command}},
	}
	env := environ("CLAUDE_CODE_OAUTH_TOKEN=made-up-a", "OPENROUTER_API_KEY=made-up-b", "SHOP_TOKEN=made-up-c",
		"DOCS_TOKEN=made-up-d", "KEPT=1")
	h := New(f, env, nil, true)
	if _, err := h.Get(context.Background(), schema.CredentialClaude); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.Tracker(context.Background(), f.Trackers[2]); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(seen)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "KEPT\nKEPT\n" {
		t.Errorf("the commands saw %q, want KEPT alone each time", got)
	}
	// The holder keeps the environment it was given: openrouter is still read from it.
	if v, err := h.Get(context.Background(), schema.CredentialOpenRouter); err != nil || v != "made-up-b" {
		t.Errorf("Get(openrouter) = %q, %v", v, err)
	}
}
