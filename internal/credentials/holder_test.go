package credentials

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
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

// from is the entry of an endpoint whose credential comes from command, or from its usual variable when it is nil.
func from(command []string) schema.Endpoint {
	if command == nil {
		return schema.Endpoint{}
	}
	return schema.Endpoint{Credential: &schema.CredentialSource{Command: command}}
}

func claudeBy(command []string) *schema.Factory {
	return &schema.Factory{Endpoints: map[string]schema.Endpoint{schema.EndpointClaude: from(command)}}
}

// known is a config with both endpoints that ygg knows, each with its usual variable.
func known() *schema.Factory {
	f := claudeBy(nil)
	f.Endpoints[schema.EndpointOpenRouter] = from(nil)
	return f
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
			if got, err := h.Get(context.Background(), schema.EndpointClaude); err != nil || got != "made-up-value" {
				t.Errorf("Get() = %q, %v, want made-up-value", got, err)
			}
		})
	}
	wg.Wait()
	if got, err := h.Get(context.Background(), schema.EndpointClaude); err != nil || got != "made-up-value" {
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
		schema.EndpointClaude:     "CLAUDE_CODE_OAUTH_TOKEN",
		schema.EndpointOpenRouter: "OPENROUTER_API_KEY",
	} {
		// The last of two wins, as in a process environment.
		h := New(known(), environ(variable+"=first", variable+"=made-up=value"), nil, true)
		if got, err := h.Get(context.Background(), name); err != nil || got != "made-up=value" {
			t.Errorf("Get(%s) = %q, %v", name, got, err)
		}
		for _, env := range [][]string{nil, environ(), environ(variable + "=")} {
			_, err := New(known(), env, nil, true).Get(context.Background(), name)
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
		got, err := New(claudeBy(script(t, body)), environ(), nil, true).Get(context.Background(), schema.EndpointClaude)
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
		got, err := h.Get(context.Background(), schema.EndpointClaude)
		want := "endpoints.claude.credential: the command sh failed: exit status 1" + hint
		if got != "" || err == nil || err.Error() != want {
			t.Fatalf("Get() = %q, %v, want %q", got, err, want)
		}
		if _, again := h.Get(context.Background(), schema.EndpointClaude); again == nil || again.Error() != want {
			t.Errorf("a second Get() = %v, want the same error", again)
		}
		if n := lines(t, runs) - before; n != 1 {
			t.Errorf("the command ran %d times, want once", n)
		}
		if got := stderr.String(); got != "locked\n" {
			t.Errorf("the holder's writer got %q, want the standard error alone", got)
		}
	}

	// A program that is not there is not named, and no argument is: the credential itself may stand in its place.
	h := New(claudeBy([]string{"no-such-secret-tool", "vault/made-up-item"}), environ(), nil, true)
	_, err := h.Get(context.Background(), schema.EndpointClaude)
	if err == nil || err.Error() != "endpoints.claude.credential: the command whose program cannot run (its name is not shown, since it may be a pasted token) failed: executable file not found in $PATH" ||
		strings.Contains(err.Error(), "vault/made-up-item") {
		t.Errorf("Get() = %v", err)
	}
}

// serial: it changes the package variable Timeout.
func TestTheCommandIsLimited(t *testing.T) {
	get := func(body string) (string, error) {
		return New(claudeBy(script(t, body, "vault/made-up-item")), environ(), nil, true).Get(context.Background(), schema.EndpointClaude)
	}
	for body, want := range map[string]string{
		`true`:                                "endpoints.claude.credential: the command sh printed nothing",
		`echo`:                                "endpoints.claude.credential: the command sh printed nothing",
		`printf '\r\n'`:                       "endpoints.claude.credential: the command sh printed nothing",
		`head -c 65537 /dev/zero | tr '\0' s`: "endpoints.claude.credential: the command sh printed more than 64 KiB",
		// A command that never stops printing still ends, and is reported for what it printed.
		`while :; do echo s3cret-value; done`: "endpoints.claude.credential: the command sh printed more than 64 KiB",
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
	_, err := New(claudeBy(script(t, `echo s3cret-value`)), environ(), nil, true).Get(cancelled, schema.EndpointClaude)
	if !errors.Is(err, context.Canceled) || !strings.HasPrefix(err.Error(), "endpoints.claude.credential: the command sh ") {
		t.Errorf("Get() with a cancelled context = %v", err)
	}

	was := Timeout
	t.Cleanup(func() { Timeout = was })
	Timeout = 200 * time.Millisecond
	start := time.Now()
	got, err := get(`echo s3cret-value; sleep 5`)
	if want := "endpoints.claude.credential: the command sh did not end within 200ms"; got != "" || err == nil || err.Error() != want {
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

func TestTrackerEnv(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r2 := schema.FactoryTracker{Project: "acme/r2", Settings: map[string]string{
		"auth": "env", "env": "AWS_ACCESS_KEY_ID,AWS_SECRET_ACCESS_KEY", "run": "container", "remote": "s3://bucket/tracker",
	}}
	plain := schema.FactoryTracker{Project: "acme/open"}
	h := New(&schema.Factory{Trackers: []schema.FactoryTracker{r2, plain}},
		environ("AWS_ACCESS_KEY_ID=made-up-key", "AWS_SECRET_ACCESS_KEY=made-up-secret"), nil, true)

	got, err := h.TrackerEnv(ctx, r2)
	if want := []string{"AWS_ACCESS_KEY_ID=made-up-key", "AWS_SECRET_ACCESS_KEY=made-up-secret"}; !slices.Equal(got, want) || err != nil {
		t.Errorf("TrackerEnv(r2) = %v, %v, want %v", got, err, want)
	}
	if got, err := h.TrackerEnv(ctx, plain); got != nil || err != nil {
		t.Errorf("TrackerEnv(plain) = %v, %v, want nil, nil", got, err)
	}
	// The named values are kept from every other program: they are out of the child's environment,
	// and they are among the values a report hides.
	for _, kv := range h.child {
		if strings.HasPrefix(kv, "AWS_") {
			t.Errorf("child environment holds %q", kv)
		}
	}
	values, err := h.Values(ctx)
	if err != nil || !slices.Contains(values, "made-up-key") || !slices.Contains(values, "made-up-secret") {
		t.Errorf("Values() = %v, %v, want both named values", values, err)
	}

	// A name that is not set is refused, naming the variable and no value.
	hMissing := New(&schema.Factory{Trackers: []schema.FactoryTracker{r2}}, environ("AWS_ACCESS_KEY_ID=made-up-key"), nil, true)
	got, err = hMissing.TrackerEnv(ctx, r2)
	if got != nil || !errors.Is(err, ErrNotSet) || !strings.Contains(err.Error(), "AWS_SECRET_ACCESS_KEY") ||
		strings.Contains(err.Error(), "made-up-key") {
		t.Errorf("TrackerEnv(missing) = %v, %v, want a refusal naming only AWS_SECRET_ACCESS_KEY", got, err)
	}

	// A malformed env list is refused, with no value in the message.
	for _, envList := range []string{"", "AWS_ACCESS_KEY_ID,AWS_ACCESS_KEY_ID", "lowercase", "AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY"} {
		bad := schema.FactoryTracker{Project: "acme/bad", Settings: map[string]string{"auth": "env", "env": envList}}
		if _, err := h.TrackerEnv(ctx, bad); err == nil || strings.Contains(err.Error(), "made-up-key") {
			t.Errorf("TrackerEnv(env=%q) = %v, want a refusal holding no value", envList, err)
		}
	}
}

func TestACommandIsGivenNoCredentialVariable(t *testing.T) {
	t.Parallel()
	seen := filepath.Join(t.TempDir(), "seen")
	// The script writes which of these names are set, never a value.
	command := script(t, `for n in CLAUDE_CODE_OAUTH_TOKEN OPENROUTER_API_KEY SHOP_TOKEN DOCS_TOKEN YGG_TRACKER_TOKEN KEPT; do
	eval "[ -n \"\${$n+set}\" ]" && echo "$n" >> "$1"
done
echo made-up-value`, seen)
	f := known()
	f.Endpoints[schema.EndpointClaude] = from(command)
	f.Trackers = []schema.FactoryTracker{
		{Project: "acme/shop", TokenEnv: "SHOP_TOKEN"},
		{Project: "acme/docs", TokenEnv: "DOCS_TOKEN"},
		{Project: "acme/blog", Token: &schema.CredentialSource{Command: command}},
	}
	env := environ("CLAUDE_CODE_OAUTH_TOKEN=made-up-a", "OPENROUTER_API_KEY=made-up-b", "SHOP_TOKEN=made-up-c",
		"DOCS_TOKEN=made-up-d", "YGG_TRACKER_TOKEN=made-up-e", "KEPT=1")
	h := New(f, env, nil, true)
	if _, err := h.Get(context.Background(), schema.EndpointClaude); err != nil {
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
	if v, err := h.Get(context.Background(), schema.EndpointOpenRouter); err != nil || v != "made-up-b" {
		t.Errorf("Get(openrouter) = %q, %v", v, err)
	}
}

// waitFor returns when path exists.
func waitFor(t *testing.T, path string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(path); err == nil {
			return
		} else if time.Now().After(deadline) {
			t.Fatalf("%s did not appear: %v", path, err)
		}
	}
}

func TestACancelledCallerDoesNotSpoilTheAnswer(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runs, started, release := filepath.Join(dir, "runs"), filepath.Join(dir, "started"), filepath.Join(dir, "release")
	// The command prints its value only when the test says so, and gives up after some seconds.
	h := New(claudeBy(script(t, `echo run >> "$1"; : > "$2"
i=0
while [ ! -e "$3" ]; do i=$((i+1)); [ "$i" -gt 1000 ] && exit 1; sleep 0.01; done
echo made-up-value`, runs, started, release)), environ(), nil, true)

	// A caller that has already ended starts nothing.
	ended, cancelEnded := context.WithCancel(context.Background())
	cancelEnded()
	if _, err := h.Get(ended, schema.EndpointClaude); !errors.Is(err, context.Canceled) {
		t.Errorf("Get() with an ended context = %v", err)
	}
	if n := lines(t, runs); n != 0 {
		t.Fatalf("the command ran %d times for a caller that had ended", n)
	}

	type result struct {
		value string
		err   error
	}
	get := func(ctx context.Context) <-chan result {
		ch := make(chan result, 1)
		go func() {
			v, err := h.Get(ctx, schema.EndpointClaude)
			ch <- result{v, err}
		}()
		return ch
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := get(ctx)
	waitFor(t, started)
	second := get(context.Background())
	cancel()
	// The first caller returns while the command still runs.
	got := <-first
	want := "endpoints.claude.credential: the command sh was not waited for: context canceled"
	if got.value != "" || !errors.Is(got.err, context.Canceled) || got.err.Error() != want {
		t.Errorf("the cancelled Get() = %q, %v, want %q", got.value, got.err, want)
	}
	// A waiting caller leaves at its own deadline.
	short, cancelShort := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancelShort()
	if got := <-get(short); !errors.Is(got.err, context.DeadlineExceeded) {
		t.Errorf("Get() past its own deadline = %q, %v", got.value, got.err)
	}
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, ch := range map[string]<-chan result{"waiting": second, "later": get(context.Background())} {
		if got := <-ch; got.err != nil || got.value != "made-up-value" {
			t.Errorf("the %s Get() = %q, %v, want the value", name, got.value, got.err)
		}
	}
	if n := lines(t, runs); n != 1 {
		t.Errorf("the command ran %d times, want once", n)
	}
}

func TestAHolderPrintsNothingItHolds(t *testing.T) {
	t.Parallel()
	f := claudeBy(script(t, `echo made-up-answer`))
	h := New(f, environ("OPENROUTER_API_KEY=made-up-variable", "OTHER=made-up-other"), nil, true)
	if _, err := h.Get(context.Background(), schema.EndpointClaude); err != nil {
		t.Fatal(err)
	}
	got := fmt.Sprintf("%v %+v %#v %s", h, h, h, h)
	if want := strings.TrimSuffix(strings.Repeat("credentials.Holder{...} ", 4), " "); got != want {
		t.Errorf("a holder prints as %q, want %q", got, want)
	}
}

// gone fails unless the process whose id the file at path holds is no more.
func gone(t *testing.T, path string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatalf("%s holds %q: %v", path, b, err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		// A process that has ended and that nobody has reaped yet runs no more.
		if err != nil || strings.Contains(string(stat), ") Z ") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the process %d of %s still runs", pid, filepath.Base(path))
		}
	}
}

func TestCloseStopsARunningCommandAndWhatItStarted(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	self, child, started := filepath.Join(dir, "self"), filepath.Join(dir, "child"), filepath.Join(dir, "started")
	h := New(claudeBy(script(t, `echo $$ > "$1"; sleep 30 & echo $! > "$2"; : > "$3"; wait; echo made-up-value`, self, child, started)),
		environ(), nil, true)
	waiting := make(chan error, 1)
	go func() {
		_, err := h.Get(context.Background(), schema.EndpointClaude)
		waiting <- err
	}()
	waitFor(t, started)
	began := time.Now()
	h.Close()
	if d := time.Since(began); d > 10*time.Second {
		t.Errorf("Close() took %s", d)
	}
	// Close has waited for the command, so it is gone already.
	gone(t, self)
	gone(t, child)
	select {
	case err := <-waiting:
		if want := "endpoints.claude.credential: the command sh was stopped: ygg is ending"; err == nil || err.Error() != want {
			t.Errorf("the waiting Get() = %v, want %q", err, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a caller still waits after Close")
	}
	h.Close() // a second Close does nothing
}

func TestAClosedHolderStartsNothing(t *testing.T) {
	t.Parallel()
	runs := filepath.Join(t.TempDir(), "runs")
	command := script(t, `echo run >> "$1"; echo made-up-value`, runs)
	f := claudeBy(command)
	f.Endpoints[schema.EndpointOpenRouter] = from(nil)
	f.Trackers = []schema.FactoryTracker{{Project: "acme/shop", Token: &schema.CredentialSource{Command: command}}}
	h := New(f, environ("OPENROUTER_API_KEY=made-up-variable"), nil, true)
	h.Close()
	for _, name := range []string{schema.EndpointClaude, schema.EndpointOpenRouter} {
		if got, err := h.Get(context.Background(), name); got != "" || !errors.Is(err, ErrClosed) {
			t.Errorf("Get(%s) after Close = %q, %v", name, got, err)
		}
	}
	if token, ok, err := h.Tracker(context.Background(), f.Trackers[0]); token != "" || !ok || !errors.Is(err, ErrClosed) {
		t.Errorf("Tracker() after Close = %q, %t, %v", token, ok, err)
	}
	if n := lines(t, runs); n != 0 {
		t.Errorf("the command ran %d times after Close", n)
	}
}

func TestAnAnswerAlreadyGivenServesACallerThatHasEnded(t *testing.T) {
	t.Parallel()
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	h := New(claudeBy(script(t, `echo made-up-value`)), environ(), nil, true)
	if _, err := h.Get(context.Background(), schema.EndpointClaude); err != nil {
		t.Fatal(err)
	}
	// A select with two ready cases picks at random: many calls tell a check of the answer from a lucky pick.
	for range 200 {
		if got, err := h.Get(ended, schema.EndpointClaude); got != "made-up-value" || err != nil {
			t.Fatalf("Get() with an ended context after the answer = %q, %v", got, err)
		}
	}
}

func TestACallerThatDidNotWaitGetsTheUnlockHint(t *testing.T) {
	t.Parallel()
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	h := New(claudeBy(script(t, `echo made-up-value`)), environ(), nil, false)
	_, err := h.Get(ended, schema.EndpointClaude)
	want := "endpoints.claude.credential: the command sh was not waited for: context canceled; with no terminal, unlock the secret tool first"
	if !errors.Is(err, context.Canceled) || err.Error() != want {
		t.Errorf("Get() = %v, want %q", err, want)
	}
}

func TestNeedAsksForTheEndpointsCredentialsAlone(t *testing.T) {
	t.Parallel()
	runs := filepath.Join(t.TempDir(), "runs")
	f := &schema.Factory{Endpoints: map[string]schema.Endpoint{
		schema.EndpointClaude:     from(script(t, `echo claude >> "$1"; echo made-up-value`, runs)),
		schema.EndpointOpenRouter: from(script(t, `echo openrouter >> "$1"; exit 1`, runs)),
		"mine":                    {},
	}}
	h := New(f, environ(), nil, true)
	if err := h.Need(context.Background(), []string{"mine"}); err != nil || lines(t, runs) != 0 {
		t.Fatalf("Need(an endpoint with no credential) = %v, after %d commands", err, lines(t, runs))
	}
	for range 2 {
		if err := h.Need(context.Background(), []string{schema.EndpointClaude, "mine"}); err != nil || lines(t, runs) != 1 {
			t.Fatalf("Need(claude) = %v, after %d commands, want one", err, lines(t, runs))
		}
	}
	err := h.Need(context.Background(), []string{schema.EndpointClaude, schema.EndpointOpenRouter})
	if want := "endpoints.openrouter.credential: the command sh failed: exit status 1"; err == nil || err.Error() != want {
		t.Errorf("Need() = %v, want %q", err, want)
	}
}

func TestValues(t *testing.T) {
	t.Parallel()
	runs := filepath.Join(t.TempDir(), "runs")
	claude := claudeBy(script(t, `echo run >> "$1"; [ -z "$OTHER_PAT" ] || exit 9; echo made-up-claude`, runs))
	other := &schema.Factory{Trackers: []schema.FactoryTracker{
		{Project: "acme/shop", Token: &schema.CredentialSource{Command: script(t, `echo made-up-shop`)}},
		{Project: "acme/docs", TokenEnv: "OTHER_PAT"},
		{Project: "acme/blog", TokenEnv: "UNSET_PAT"},
	}}
	env := environ("OTHER_PAT=made-up-pat", "OPENROUTER_API_KEY=made-up-router", "PLAIN=kept")
	h := New(claude, env, nil, true)
	defer h.Close()
	h.Add(other)
	// The command sees no variable that either config names as a token's.
	if _, err := h.Get(context.Background(), schema.EndpointClaude); err != nil {
		t.Fatal(err)
	}
	got, err := h.Values(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	if want := []string{"made-up-claude", "made-up-pat", "made-up-router", "made-up-shop"}; !slices.Equal(got, want) {
		t.Errorf("Values() = %q, want %q", got, want)
	}
	if n := lines(t, runs); n != 1 {
		t.Errorf("the command ran %d times, want once", n)
	}

	failing := New(claudeBy(script(t, `echo s3cret-value; exit 1`)), env, nil, true)
	defer failing.Close()
	got, err = failing.Values(context.Background())
	if want := "endpoints.claude.credential: the command sh failed: exit status 1"; got != nil || err == nil || err.Error() != want {
		t.Errorf("Values() = %q, %v, want no values and %q", got, err, want)
	}
}

// A holder takes further configs after it is made, before any command starts: none is given a variable that any of
// them names for a token, and what was asked is not asked again.
func TestAdd(t *testing.T) {
	t.Parallel()
	runs := filepath.Join(t.TempDir(), "runs")
	first := claudeBy(script(t, `echo run >> "$1"; echo made-up-claude`, runs))
	second := &schema.Factory{Trackers: []schema.FactoryTracker{
		{Project: "acme/shop", Token: &schema.CredentialSource{Command: script(t, `[ -z "$LATER_PAT$SECOND_PAT" ] || exit 9; echo made-up-shop`)}},
		{Project: "acme/docs", TokenEnv: "SECOND_PAT"},
	}}
	third := &schema.Factory{Trackers: []schema.FactoryTracker{{Project: "acme/blog", TokenEnv: "LATER_PAT"}}}
	h := New(first, environ("SECOND_PAT=made-up-second", "LATER_PAT=made-up-later"), nil, true)
	defer h.Close()
	ctx := context.Background()
	var wg sync.WaitGroup
	for _, f := range []*schema.Factory{second, third} {
		wg.Go(func() {
			if err := h.Add(f); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	for range 3 {
		wg.Go(func() {
			if _, err := h.Get(ctx, schema.EndpointClaude); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	got, err := h.Values(ctx)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	if want := []string{"made-up-claude", "made-up-later", "made-up-second", "made-up-shop"}; !slices.Equal(got, want) {
		t.Errorf("Values() = %q, want %q", got, want)
	}
	if n := lines(t, runs); n != 1 {
		t.Errorf("the command ran %d times, want once", n)
	}
}

func TestAddOfNoConfigDoesNothing(t *testing.T) {
	t.Parallel()
	h := New(known(), environ("CLAUDE_CODE_OAUTH_TOKEN=made-up-claude"), nil, true)
	defer h.Close()
	h.Add(nil)
	if got, err := h.Get(context.Background(), schema.EndpointClaude); err != nil || got != "made-up-claude" {
		t.Errorf("Get() = %q, %v", got, err)
	}
}

// Once a command has started, it has the environment of then: a config that names a further variable for a token,
// one that is set, is refused. A config whose names the holder has, or whose variable is not set, is taken.
func TestAddAfterACommandStartedRefusesANewTokenVariable(t *testing.T) {
	t.Parallel()
	first := claudeBy(script(t, `echo made-up-claude`))
	first.Trackers = []schema.FactoryTracker{{Project: "acme/shop", TokenEnv: "FIRST_PAT"}}
	late := &schema.Factory{Trackers: []schema.FactoryTracker{{Project: "acme/docs", TokenEnv: "LATE_PAT"}}}
	h := New(first, environ("FIRST_PAT=made-up-first", "LATE_PAT=made-up-late"), nil, true)
	defer h.Close()
	if _, err := h.Get(context.Background(), schema.EndpointClaude); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		err := h.Add(late)
		if !errors.Is(err, ErrAddedLate) || !strings.Contains(err.Error(), "LATE_PAT") || strings.Contains(err.Error(), "made-up") {
			t.Errorf("Add() = %v, want ErrAddedLate naming LATE_PAT and no value", err)
		}
	}
	if err := h.Add(first); err != nil {
		t.Errorf("the same config again: %v", err)
	}
	unset := &schema.Factory{Trackers: []schema.FactoryTracker{{Project: "acme/blog", TokenEnv: "UNSET_PAT"}}}
	if err := h.Add(unset); err != nil {
		t.Errorf("a variable that is not set: %v", err)
	}
}

// taken records the names a holder or a load takes out of the environment.
type taken struct{ names []string }

func (t *taken) unset(name string) error {
	t.names = append(t.names, name)
	slices.Sort(t.names)
	return nil
}

func TestTheHolderTakesWhatItReadOutOfTheEnvironment(t *testing.T) {
	t.Parallel()
	f := known()
	f.Trackers = []schema.FactoryTracker{{Project: "acme/shop", TokenEnv: "SHOP_TOKEN"}}
	env := environ("CLAUDE_CODE_OAUTH_TOKEN=made-up-claude", "SHOP_TOKEN=made-up-shop", "OTHER=kept")
	var out taken
	h := New(f, env, nil, true, Unsetting(out.unset))
	defer h.Close()
	want := []string{"CLAUDE_CODE_OAUTH_TOKEN", "OPENROUTER_API_KEY", "SHOP_TOKEN", "YGG_TRACKER_TOKEN"}
	if !slices.Equal(out.names, want) {
		t.Errorf("taken out: %q, want %q", out.names, want)
	}
	// What was read is still served, and Environ gives what the holder was given.
	if got, err := h.Get(context.Background(), schema.EndpointClaude); err != nil || got != "made-up-claude" {
		t.Errorf("Get() = %q, %v", got, err)
	}
	if got, ok, err := h.Tracker(context.Background(), f.Trackers[0]); err != nil || !ok || got != "made-up-shop" {
		t.Errorf("Tracker() = %q, %t, %v", got, ok, err)
	}
	if got := h.Environ(); !slices.Equal(got, env) {
		t.Errorf("Environ() = %q, want %q", got, env)
	}
	// A config taken later has its new name taken out, and no name twice.
	if err := h.Add(&schema.Factory{Trackers: []schema.FactoryTracker{{Project: "acme/docs", TokenEnv: "DOCS_TOKEN"}, f.Trackers[0]}}); err != nil {
		t.Fatal(err)
	}
	want = []string{"CLAUDE_CODE_OAUTH_TOKEN", "DOCS_TOKEN", "OPENROUTER_API_KEY", "SHOP_TOKEN", "YGG_TRACKER_TOKEN"}
	if !slices.Equal(out.names, want) {
		t.Errorf("taken out after Add: %q, want %q", out.names, want)
	}
}

// serial: the test sets environment variables with t.Setenv.
func TestAHolderWithNoHookChangesNoEnvironment(t *testing.T) {
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "made-up-claude")
	h := New(known(), environ("CLAUDE_CODE_OAUTH_TOKEN=made-up-claude"), nil, true)
	defer h.Close()
	if _, err := h.Get(context.Background(), schema.EndpointClaude); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("CLAUDE_CODE_OAUTH_TOKEN"); got != "made-up-claude" {
		t.Error("the variable left the process's environment")
	}
}

// A config that did not come from Load may name anything: the hook still gets no name that is not a secret's.
func TestTheHookNeverGetsANameThatIsNotASecrets(t *testing.T) {
	t.Parallel()
	var out taken
	h := New(&schema.Factory{Trackers: []schema.FactoryTracker{{Project: "p", TokenEnv: "PATH"}, {Project: "q", TokenEnv: "XDG_STATE_HOME"}}},
		environ(), nil, true, Unsetting(out.unset))
	defer h.Close()
	if !slices.Equal(out.names, Variables()) {
		t.Errorf("taken out: %q, want %q", out.names, Variables())
	}
}

// Once sealed, a holder gives what it has and starts no command, for any way of asking.
func TestASealedHolderRunsNothing(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	asked, late := filepath.Join(dir, "asked"), filepath.Join(dir, "late")
	command := script(t, `echo run >> "$1"; echo made-up-claude`, asked)
	shop := schema.FactoryTracker{Project: "acme/shop", Token: &schema.CredentialSource{
		Command: script(t, `echo run >> "$1"; echo made-up-shop`, late)}}
	f := claudeBy(command)
	f.Endpoints[schema.EndpointOpenRouter] = from(script(t, `echo run >> "$1"; exit 1`, asked))
	f.Trackers = []schema.FactoryTracker{shop, {Project: "acme/docs", TokenEnv: "DOCS_PAT"}}
	h := New(f, environ("DOCS_PAT=made-up-docs"), nil, true)
	defer h.Close()
	ctx := context.Background()
	if _, err := h.Get(ctx, schema.EndpointClaude); err != nil {
		t.Fatal(err)
	}
	_, failure := h.Get(ctx, schema.EndpointOpenRouter)
	if failure == nil {
		t.Fatal("the failing command gave a credential")
	}
	h.Seal()
	h.Seal() // a second one does nothing

	if got, err := h.Get(ctx, schema.EndpointClaude); err != nil || got != "made-up-claude" {
		t.Errorf("Get(claude) = %q, %v, want the answer it had", got, err)
	}
	if _, err := h.Get(ctx, schema.EndpointOpenRouter); err == nil || err.Error() != failure.Error() {
		t.Errorf("Get(openrouter) = %v, want the failure it had: %v", err, failure)
	}
	if got, ok, err := h.Tracker(ctx, f.Trackers[1]); err != nil || !ok || got != "made-up-docs" {
		t.Errorf("Tracker(docs) = %q, %t, %v, want the variable", got, ok, err)
	}

	want := "trackers.acme/shop.token: the command sh was not run: " + ErrSealed.Error()
	if got, ok, err := h.Tracker(ctx, shop); got != "" || !ok || !errors.Is(err, ErrSealed) || err.Error() != want {
		t.Errorf("Tracker(shop) = %q, %t, %v, want %q", got, ok, err, want)
	}
	if err := h.Need(ctx, nil, shop); !errors.Is(err, ErrSealed) {
		t.Errorf("Need() = %v, want ErrSealed", err)
	}
	// The failure of before Seal is passed over, so that the command that was never run is reached.
	got, err := h.ValuesBut(ctx, func(_ *schema.Factory, err error) bool { return !errors.Is(err, ErrSealed) })
	if got != nil || !errors.Is(err, ErrSealed) {
		t.Errorf("Values() = %q, %v, want no values and ErrSealed", got, err)
	}
	if n := lines(t, late); n != 0 {
		t.Errorf("a command ran %d times after Seal", n)
	}
	if n := lines(t, asked); n != 2 {
		t.Errorf("the commands asked before Seal ran %d times, want once each", n)
	}
}

func TestCanGive(t *testing.T) {
	t.Parallel()
	runs := filepath.Join(t.TempDir(), "runs")
	gives := func(value string) []string { return script(t, `echo run >> "$1"; echo `+value, runs) }
	claude, router, shopBy := gives("made-up-claude"), gives("made-up-router"), gives("made-up-shop")
	fails := script(t, `echo run >> "$1"; exit 1`, runs)
	other := gives("made-up-other")

	config := func(claude, router []string, trackers ...schema.FactoryTracker) *schema.Factory {
		return &schema.Factory{Trackers: trackers, Endpoints: map[string]schema.Endpoint{
			schema.EndpointClaude: from(claude), schema.EndpointOpenRouter: from(router), "mine": {},
		}}
	}
	byCommand := func(project string, command []string) schema.FactoryTracker {
		return schema.FactoryTracker{Project: project, Token: &schema.CredentialSource{Command: command}}
	}
	byVariable := func(project, variable string) schema.FactoryTracker {
		return schema.FactoryTracker{Project: project, TokenEnv: variable}
	}
	shop := byCommand("acme/shop", shopBy)
	docs := byVariable("acme/docs", "DOCS_PAT")
	empty := byVariable("acme/empty", "EMPTY_PAT")
	unset := byVariable("acme/unset", "UNSET_PAT")
	broken := byCommand("acme/broken", fails)
	idle := byCommand("acme/idle", other) // made from, and never asked
	none := schema.FactoryTracker{Project: "acme/none", Command: "made-up-adapter"}
	otherNone := schema.FactoryTracker{Project: "acme/none", Command: "made-up-other"}
	addedNone := schema.FactoryTracker{Project: "acme/added", Command: "made-up-adapter"}

	made := config(claude, nil, shop, docs, empty, unset, broken, idle, none)
	h := New(made, environ("DOCS_PAT=made-up-docs", "EMPTY_PAT=", "BLOG_PAT=made-up-blog",
		"OPENROUTER_API_KEY=made-up-router"), nil, true)
	defer h.Close()
	ctx := context.Background()
	atClaude, atRouter := []string{schema.EndpointClaude}, []string{schema.EndpointOpenRouter}

	if h.CanGive(made, atClaude) {
		t.Error("CanGive() before the command was asked, want no")
	}
	if n := lines(t, runs); n != 0 {
		t.Fatalf("CanGive() ran %d commands", n)
	}
	if err := h.Need(ctx, atClaude, shop); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.Tracker(ctx, broken); err == nil {
		t.Fatal("the failing command gave a token")
	}
	before := lines(t, runs)
	moved := func(edit func(*schema.Endpoint)) *schema.Factory {
		f := config(claude, nil, shop)
		e := f.Endpoints[schema.EndpointClaude]
		edit(&e)
		f.Endpoints[schema.EndpointClaude] = e
		return f
	}

	for name, c := range map[string]struct {
		f         *schema.Factory
		endpoints []string
		trackers  []schema.FactoryTracker
		want      bool
	}{
		"nothing needed":                    {f: made, want: true},
		"what was asked":                    {f: made, endpoints: atClaude, trackers: []schema.FactoryTracker{shop}, want: true},
		"a variable that is set":            {f: made, endpoints: atRouter, trackers: []schema.FactoryTracker{docs}, want: true},
		"a token variable set and empty":    {f: made, trackers: []schema.FactoryTracker{empty}, want: true},
		"an endpoint with no credential":    {f: made, endpoints: []string{"mine"}, want: true},
		"claude with another address":       {f: moved(func(e *schema.Endpoint) { e.URL = "https://models.example/v1" }), endpoints: atClaude},
		"claude with another protocol":      {f: moved(func(e *schema.Endpoint) { e.API = schema.APIOpenAI }), endpoints: atClaude},
		"another address, not needed":       {f: moved(func(e *schema.Endpoint) { e.URL = "https://models.example/v1" }), endpoints: atRouter, want: true},
		"an entry with no token":            {f: made, trackers: []schema.FactoryTracker{none}, want: true},
		"no token, another command":         {f: made, trackers: []schema.FactoryTracker{otherNone}},
		"an added tracker with no token":    {f: made, trackers: []schema.FactoryTracker{addedNone}},
		"a config read anew":                {f: config(slices.Clone(claude), nil, shop), endpoints: atClaude, trackers: []schema.FactoryTracker{shop}, want: true},
		"a token variable that is not set":  {f: made, trackers: []schema.FactoryTracker{unset}},
		"a command that failed":             {f: made, trackers: []schema.FactoryTracker{broken}},
		"a command never asked":             {f: made, trackers: []schema.FactoryTracker{shop, idle}},
		"another command for claude":        {f: config(other, nil), endpoints: atClaude},
		"claude by the variable, not asked": {f: config(nil, nil), endpoints: atClaude},
		"a command in place of a variable":  {f: config(claude, router), endpoints: atRouter},
		"an added tracker by a variable":    {f: made, trackers: []schema.FactoryTracker{byVariable("acme/blog", "BLOG_PAT")}},
		"an added tracker by a command":     {f: made, trackers: []schema.FactoryTracker{byCommand("acme/blog", shopBy)}},
		"a tracker's other command":         {f: made, trackers: []schema.FactoryTracker{byCommand("acme/shop", other)}},
		"a tracker's variable for command":  {f: made, trackers: []schema.FactoryTracker{byVariable("acme/shop", "BLOG_PAT")}},
		"a tracker's other variable":        {f: made, trackers: []schema.FactoryTracker{byVariable("acme/docs", "BLOG_PAT")}},
		"an added tracker by a given name":  {f: made, trackers: []schema.FactoryTracker{byVariable("acme/blog", "DOCS_PAT")}},
	} {
		if got := h.CanGive(c.f, c.endpoints, c.trackers...); got != c.want {
			t.Errorf("%s: CanGive() = %t, want %t", name, got, c.want)
		}
	}
	if n := lines(t, runs); n != before {
		t.Errorf("CanGive() ran %d commands", n-before)
	}

	// An added endpoint needs what the holder does not have: no.
	bare := New(config(claude, nil), environ(), nil, true)
	defer bare.Close()
	if _, err := bare.Get(ctx, schema.EndpointClaude); err != nil {
		t.Fatal(err)
	}
	if !bare.CanGive(config(claude, nil), atClaude) || bare.CanGive(config(claude, nil), []string{schema.EndpointClaude, schema.EndpointOpenRouter}) {
		t.Error("CanGive() with an added endpoint, want yes before it and no with it")
	}
	// A config that the holder took later is not the one it was made from.
	if err := bare.Add(config(claude, nil, docs)); err != nil {
		t.Fatal(err)
	}
	if bare.CanGive(config(claude, nil, docs), atClaude, docs) {
		t.Error("CanGive() of a tracker of a config taken later, want no")
	}
	h.Close()
	if h.CanGive(made, atClaude) {
		t.Error("CanGive() of a closed holder, want no")
	}
}

// The whole of a tracker's entry is what the holder was made from: its token is handed to what the entry says.
func TestCanGiveComparesTheWholeEntry(t *testing.T) {
	t.Parallel()
	entry := func() schema.FactoryTracker {
		return schema.FactoryTracker{Project: "acme/docs", Kind: "command", Command: "made-up-adapter", Scope: "acme/docs",
			URL: "https://tracker.invalid", TokenEnv: "DOCS_PAT", Settings: map[string]string{"run": "made-up"}}
	}
	h := New(&schema.Factory{Trackers: []schema.FactoryTracker{entry()}}, environ("DOCS_PAT=made-up-docs"), nil, true)
	defer h.Close()
	if !h.CanGive(&schema.Factory{}, nil, entry()) {
		t.Error("CanGive() of the same entry read anew = false, want true")
	}
	for name, change := range map[string]func(*schema.FactoryTracker){
		"another kind":    func(e *schema.FactoryTracker) { e.Kind = "other" },
		"another command": func(e *schema.FactoryTracker) { e.Command = "made-up-other" },
		"another scope":   func(e *schema.FactoryTracker) { e.Scope = "acme/all" },
		"another url":     func(e *schema.FactoryTracker) { e.URL = "https://other.invalid" },
		"other settings":  func(e *schema.FactoryTracker) { e.Settings["run"] = "container" },
		"no settings":     func(e *schema.FactoryTracker) { e.Settings = nil },
	} {
		changed := entry()
		change(&changed)
		if h.CanGive(&schema.Factory{}, nil, changed) {
			t.Errorf("%s: CanGive() = true, want false", name)
		}
	}
}

// CanGive says no to a config that Add would refuse as too late.
func TestCanGiveRefusesWhatAddRefuses(t *testing.T) {
	t.Parallel()
	first := claudeBy(script(t, `echo made-up-claude`))
	with := func(variable string) *schema.Factory {
		f := *first
		f.Trackers = []schema.FactoryTracker{{Project: "acme/docs", TokenEnv: variable}}
		return &f
	}
	h := New(first, environ("LATE_PAT=made-up-late"), nil, true)
	defer h.Close()
	// Before a command has started, the variable can still be kept from every command.
	if !h.CanGive(with("LATE_PAT"), nil) {
		t.Error("CanGive() before a command started = false, want true")
	}
	if _, err := h.Get(context.Background(), schema.EndpointClaude); err != nil {
		t.Fatal(err)
	}
	for variable, want := range map[string]bool{"LATE_PAT": false, "UNSET_PAT": true} {
		f := with(variable)
		if got := h.CanGive(f, []string{schema.EndpointClaude}); got != want {
			t.Errorf("%s: CanGive() = %t, want %t", variable, got, want)
		}
		if err := h.Add(f); errors.Is(err, ErrAddedLate) == want {
			t.Errorf("%s: Add() = %v, CanGive() said %t", variable, err, want)
		}
	}
}

// A command that still runs has given nothing yet; a holder sealed while it runs still waits for its answer.
func TestACommandThatStillRuns(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	started, release := filepath.Join(dir, "started"), filepath.Join(dir, "release")
	f := claudeBy(script(t, `echo run >> "$1"; while [ ! -e "$2" ]; do sleep 0.01; done; echo made-up-claude`, started, release))
	h := New(f, environ(), nil, true)
	defer h.Close()
	type got struct {
		value string
		err   error
	}
	first := make(chan got, 1)
	go func() {
		value, err := h.Get(context.Background(), schema.EndpointClaude)
		first <- got{value, err}
	}()
	for deadline := time.Now().Add(time.Minute); lines(t, started) == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the command did not start")
		}
	}
	if h.CanGive(f, []string{schema.EndpointClaude}) {
		t.Error("CanGive() while the command runs = true, want false")
	}
	h.Seal()
	// A caller that has ended is told that it did not wait, and not that the command may not run.
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := h.Get(ended, schema.EndpointClaude); !errors.Is(err, context.Canceled) || errors.Is(err, ErrSealed) {
		t.Errorf("Get() of an ended caller while the command runs = %v, want context.Canceled", err)
	}
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if g := <-first; g.err != nil || g.value != "made-up-claude" {
		t.Errorf("Get() of the caller that waited through Seal = %q, %v", g.value, g.err)
	}
	if value, err := h.Get(context.Background(), schema.EndpointClaude); err != nil || value != "made-up-claude" {
		t.Errorf("Get() afterwards = %q, %v", value, err)
	}
	if !h.CanGive(f, []string{schema.EndpointClaude}) {
		t.Error("CanGive() once the command has answered = false, want true")
	}
}

// What is compared is the config the holder was made from: not an endpoint's variable in place of its command, and not a
// config that was taken later.
func TestCanGiveComparesWithTheConfigItWasMadeFrom(t *testing.T) {
	t.Parallel()
	f := claudeBy(script(t, `echo made-up-claude`))
	docs := schema.FactoryTracker{Project: "acme/docs", TokenEnv: "DOCS_PAT"}
	h := New(f, environ("CLAUDE_CODE_OAUTH_TOKEN=made-up-variable", "DOCS_PAT=made-up-docs"), nil, true)
	defer h.Close()
	// Taken before any command, as a process of several configs does.
	if err := h.Add(&schema.Factory{Trackers: []schema.FactoryTracker{docs}}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Get(context.Background(), schema.EndpointClaude); err != nil {
		t.Fatal(err)
	}
	if !h.CanGive(f, []string{schema.EndpointClaude}) {
		t.Error("CanGive() of what the holder was made from = false, want true")
	}
	if h.CanGive(claudeBy(nil), []string{schema.EndpointClaude}) {
		t.Error("CanGive() of an endpoint with no command now = true, want false")
	}
	if h.CanGive(&schema.Factory{}, nil, docs) {
		t.Error("CanGive() of a tracker of a config taken later = true, want false")
	}
}

// No config is none, as for Add: it needs nothing, before a command has started and after.
func TestCanGiveOfNoConfig(t *testing.T) {
	t.Parallel()
	h := New(claudeBy(script(t, `echo made-up-claude`)), environ("LATE_PAT=made-up-late"), nil, true)
	defer h.Close()
	for _, when := range []string{"before", "after"} {
		if !h.CanGive(nil, nil) {
			t.Errorf("%s a command: CanGive(nil) = false, want true", when)
		}
		if h.CanGive(nil, nil, schema.FactoryTracker{Project: "acme/docs", TokenEnv: "LATE_PAT"}) {
			t.Errorf("%s a command: CanGive(nil) of an added tracker = true, want false", when)
		}
		if _, err := h.Get(context.Background(), schema.EndpointClaude); err != nil {
			t.Fatal(err)
		}
	}
}

// A process that leaves its terminal waits for the command that still runs: after Seal and Settle none does.
func TestSettleWaitsForACommandThatRuns(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	started, release := filepath.Join(dir, "started"), filepath.Join(dir, "release")
	f := claudeBy(script(t, `: > "$1"; while [ ! -e "$2" ]; do sleep 0.01; done; echo made-up-claude`, started, release))
	h := New(f, environ(), nil, true)
	defer h.Close()
	ctx, cancel := context.WithCancel(context.Background())
	asked := make(chan struct{})
	go func() { defer close(asked); _, _ = h.Get(ctx, schema.EndpointClaude) }()
	waitFor(t, started)
	cancel() // the caller stops waiting, and the command runs on
	<-asked
	h.Seal()
	settled := make(chan struct{})
	go func() { defer close(settled); h.Settle() }()
	select {
	case <-settled:
		t.Fatal("Settle() returned while the command runs")
	case <-time.After(100 * time.Millisecond):
	}
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	<-settled
	if got, err := h.Get(context.Background(), schema.EndpointClaude); err != nil || got != "made-up-claude" {
		t.Errorf("Get() = %q, %v", got, err)
	}
}

// A config that names another variable for an endpoint is another config: the holder was never asked for that one.
func TestCanGiveComparesTheVariable(t *testing.T) {
	t.Parallel()
	named := func(variable string) *schema.Factory {
		return &schema.Factory{Endpoints: map[string]schema.Endpoint{"mine": {Credential: &schema.CredentialSource{Env: variable}}}}
	}
	h := New(named("MINE_TOKEN"), environ("MINE_TOKEN=made-up", "OTHER_TOKEN=made-up"), nil, true)
	defer h.Close()
	if !h.CanGive(named("MINE_TOKEN"), []string{"mine"}) {
		t.Error("CanGive() of the same variable = false")
	}
	if h.CanGive(named("OTHER_TOKEN"), []string{"mine"}) {
		t.Error("CanGive() of another variable = true")
	}
}

// The name of a variable that is not set is shown only in the form that names have: a token may stand in its place.
func TestAPastedTokenIsNotShownAsAName(t *testing.T) {
	t.Parallel()
	const pasted = "esecret_madeup1234567890abcdef"
	f := &schema.Factory{Endpoints: map[string]schema.Endpoint{"mine": {Credential: &schema.CredentialSource{Env: pasted}}},
		Trackers: []schema.FactoryTracker{{Project: "acme/docs", TokenEnv: pasted}}}
	h := New(f, environ(), nil, true)
	defer h.Close()
	for name, err := range map[string]error{
		"an endpoint": h.NeedVariables(context.Background(), []string{"mine"}),
		"a tracker":   h.NeedVariables(context.Background(), nil, f.Trackers...),
	} {
		if !errors.Is(err, ErrNotSet) || strings.Contains(err.Error(), pasted) || !strings.Contains(err.Error(), "a variable whose name is not shown (it has lower case letters, so it may be a pasted token) is not set") {
			t.Errorf("%s: %v", name, err)
		}
	}
	f.Endpoints["other"] = schema.Endpoint{Credential: &schema.CredentialSource{Command: []string{pasted}}}
	for _, s := range h.Sources(f, []string{"mine", "other"}) {
		if s.EnvVar == pasted || strings.Contains(s.Program, pasted) {
			t.Errorf("the source %s shows it", s.Key)
		}
	}
	// One that is set is a name.
	set := New(f, environ(pasted+"=made-up"), nil, true)
	defer set.Close()
	if got := set.Sources(f, []string{"mine"}); len(got) == 0 || got[0].EnvVar != pasted {
		t.Errorf("a variable that is set: %+v", got)
	}
}
