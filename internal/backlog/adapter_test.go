package backlog

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
)

const fakeToken = "fake-token-123"

// fakeAdapter writes an adapter script that records its input, working folder and environment, then prints answer.
func fakeAdapter(t *testing.T, answer string) (*Config, string) {
	t.Helper()
	dir := t.TempDir()
	project := filepath.Join(dir, "project")
	if err := os.Mkdir(project, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "answer"), []byte(answer), 0o600); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\ncat > '" + dir + "/stdin'\nenv > '" + dir + "/env'\npwd > '" + dir + "/pwd'\necho \"$#\" > '" + dir + "/argc'\ncat '" + dir + "/answer'\n"
	prog := filepath.Join(dir, "adapter")
	if err := os.WriteFile(prog, []byte(script), 0o700); err != nil { //nolint:gosec // a test script must be executable
		t.Fatal(err)
	}
	c := &Config{
		Project: project,
		Tracker: schema.UmbrellaTracker{Type: "github"},
		Entry:   schema.FactoryTracker{Kind: "command", Command: prog, Scope: "acme/shop", URL: "https://example.test", TokenEnv: "MY_SECRET_VAR"},
		Env:     []string{"PATH=" + os.Getenv("PATH"), gungnir.TrackerTokenEnv + "=" + fakeToken},
		Token:   fakeToken,
	}
	return c, dir
}

// doRetry runs c.Do again while the kernel says the freshly written script is busy: a parallel test that forks holds
// the write descriptor for an instant before it closes on exec.
func doRetry(c *Config, ctx context.Context, req gungnir.TrackerRequest) (gungnir.TrackerAnswer, error) { //nolint:revive // the test helper reads best with the config first
	for i := 0; ; i++ {
		a, err := c.Do(ctx, req)
		if err == nil || i >= 50 || !strings.Contains(err.Error(), "text file busy") {
			return a, err
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestDo(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	get := gungnir.TrackerRequest{Op: gungnir.TrackerOpGet, Key: "K-1"}
	ok := `{"version":1,"op":"get"}`

	t.Run("request_and_target", func(t *testing.T) {
		t.Parallel()
		c, dir := fakeAdapter(t, ok)
		if _, err := doRetry(c, ctx, get); err != nil {
			t.Fatal(err)
		}
		var req gungnir.TrackerRequest
		if err := json.Unmarshal([]byte(read(t, dir+"/stdin")), &req); err != nil {
			t.Fatal(err)
		}
		if req.Version != 1 || req.Op != gungnir.TrackerOpGet || req.Key != "K-1" {
			t.Errorf("request = %+v", req)
		}
		if req.Target == nil || req.Target.Scope != "acme/shop" || req.Target.URL != "https://example.test" {
			t.Errorf("target = %+v", req.Target)
		}
		if got := strings.TrimSpace(read(t, dir+"/argc")); got != "0" {
			t.Errorf("arguments = %s", got)
		}
		want, _ := filepath.EvalSymlinks(c.Project)
		if got := strings.TrimSpace(read(t, dir+"/pwd")); got != want {
			t.Errorf("folder = %s, want %s", got, want)
		}
	})

	t.Run("no_credential_in_request", func(t *testing.T) {
		t.Parallel()
		c, dir := fakeAdapter(t, ok)
		if _, err := doRetry(c, ctx, get); err != nil {
			t.Fatal(err)
		}
		in := read(t, dir+"/stdin")
		if strings.Contains(in, fakeToken) || strings.Contains(in, "MY_SECRET_VAR") {
			t.Errorf("request holds the credential: %s", in)
		}
	})

	t.Run("environment", func(t *testing.T) {
		t.Parallel()
		c, dir := fakeAdapter(t, ok)
		if _, err := doRetry(c, ctx, get); err != nil {
			t.Fatal(err)
		}
		env := read(t, dir+"/env")
		if strings.Contains(env, "HOME=") || !strings.Contains(env, gungnir.TrackerTokenEnv+"="+fakeToken) {
			t.Errorf("environment = %s", env)
		}
	})

	failures := []struct{ name, answer, want string }{
		{"missing_answer", "", "is missing or does not parse"},
		{"bad_json", "not json", "is missing or does not parse"},
		{"wrong_op", `{"version":1,"op":"list"}`, "is missing or does not parse"},
		{"wrong_version", `{"version":2,"op":"get"}`, "is missing or does not parse"},
		{"bad_item", `{"version":1,"op":"get","item":{"key":"K-1"}}`, "is missing or does not parse"},
		{"two_objects", ok + ok, "is missing or does not parse"},
	}
	for _, tc := range failures {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c, _ := fakeAdapter(t, tc.answer)
			_, err := doRetry(c, ctx, get)
			if err == nil {
				t.Fatal("no error")
			}
			var ref *Refusal
			if errors.As(err, &ref) {
				t.Errorf("a failure was a refusal: %v", err)
			}
			for _, w := range []string{c.Entry.Command, "get", tc.want} {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q lacks %q", err, w)
				}
			}
		})
	}

	t.Run("error_kinds", func(t *testing.T) {
		t.Parallel()
		for _, kind := range gungnir.AllTrackerErrorKinds() {
			e := gungnir.TrackerError{Kind: kind, Message: "boom"}
			want := "the tracker answered " + string(kind) + ": boom"
			switch kind {
			case gungnir.TrackerErrorMoved:
				e.State = "Done"
				want += "; the item is now in Done"
			case gungnir.TrackerErrorUnknownState:
				e.States = []string{"Todo", "Done"}
				want += "; the tracker's states: Todo, Done"
			}
			b, _ := json.Marshal(gungnir.TrackerAnswer{Version: 1, Op: gungnir.TrackerOpGet, Error: &e})
			c, _ := fakeAdapter(t, string(b))
			_, err := doRetry(c, ctx, get)
			var ae *AnswerError
			if !errors.As(err, &ae) {
				t.Fatalf("%s: err = %v", kind, err)
			}
			if err.Error() != want {
				t.Errorf("%s: %q, want %q", kind, err, want)
			}
		}
	})

	t.Run("redaction", func(t *testing.T) {
		t.Parallel()
		c, _ := fakeAdapter(t, `{"version":1,"op":"get","error":{"kind":"invalid","message":"bad `+fakeToken+` here"}}`)
		_, err := doRetry(c, ctx, get)
		if err == nil || strings.Contains(err.Error(), fakeToken) || !strings.Contains(err.Error(), "bad [REDACTED] here") {
			t.Errorf("err = %v", err)
		}
	})

	t.Run("describe_type_mismatch", func(t *testing.T) {
		t.Parallel()
		c, _ := fakeAdapter(t, `{"version":1,"op":"describe","tracker":"gitlab"}`)
		_, err := c.Describe(ctx)
		var ref *Refusal
		if !errors.As(err, &ref) || !strings.Contains(err.Error(), "gitlab") || !strings.Contains(err.Error(), "github") {
			t.Errorf("err = %v", err)
		}
		c, _ = fakeAdapter(t, `{"version":1,"op":"describe","tracker":"github"}`)
		if ans, err := c.Describe(ctx); err != nil || ans.Tracker != "github" {
			t.Errorf("ans = %+v, err = %v", ans, err)
		}
	})

	t.Run("require_ability", func(t *testing.T) {
		t.Parallel()
		all := &gungnir.TrackerCan{Add: true, Delete: true, Comment: true, Edit: true, State: true}
		for _, a := range []string{"add", "delete", "comment", "edit", "state"} {
			if err := Require(all, a); err != nil {
				t.Errorf("%s: %v", a, err)
			}
			want := "the adapter cannot " + a + " (describe says can." + a + " is false)"
			for _, can := range []*gungnir.TrackerCan{nil, {}} {
				err := Require(can, a)
				var ref *Refusal
				if !errors.As(err, &ref) || err.Error() != want {
					t.Errorf("%s: err = %v", a, err)
				}
			}
		}
	})
}

// serial: it changes the package value Timeout
func TestDoTimeout(t *testing.T) {
	c, dir := fakeAdapter(t, "")
	if err := os.WriteFile(c.Entry.Command, []byte("#!/bin/sh\nsleep 5\n"), 0o700); err != nil { //nolint:gosec // a test script must be executable
		t.Fatal(err)
	}
	_ = dir
	old := Timeout
	t.Cleanup(func() { Timeout = old })
	Timeout = 200 * time.Millisecond
	start := time.Now()
	_, err := doRetry(c, context.Background(), gungnir.TrackerRequest{Op: gungnir.TrackerOpGet, Key: "K-1"})
	if err == nil || !strings.Contains(err.Error(), "timed out after 0.2s") || !strings.Contains(err.Error(), c.Entry.Command) {
		t.Errorf("err = %v", err)
	}
	if time.Since(start) > 4*time.Second {
		t.Errorf("took %v", time.Since(start))
	}
}

func TestDoMappedStates(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r2 := gungnir.TrackerStages{"triage": {"open"}, "ready": {"ygg:ready"}, "done": {"closed"}}
	get := gungnir.TrackerRequest{Op: gungnir.TrackerOpGet, Key: "K-1"}
	send := func(t *testing.T, stages gungnir.TrackerStages, req gungnir.TrackerRequest) string {
		t.Helper()
		c, dir := fakeAdapter(t, `{"version":1,"op":"`+string(req.Op)+`"}`)
		c.Tracker.Stages = stages
		c.Entry.URL = "https://api.github.com"
		if _, err := doRetry(c, ctx, req); err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(read(t, dir+"/stdin"))
	}

	t.Run("exact_bytes", func(t *testing.T) {
		t.Parallel()
		want := `{"version":1,"op":"get","key":"K-1","mapped_states":["open","ygg:ready","closed"],"target":{"scope":"acme/shop","url":"https://api.github.com"}}`
		if got := send(t, r2, get); got != want {
			t.Errorf("stdin = %s", got)
		}
	})
	t.Run("stage_order_then_map_order", func(t *testing.T) {
		t.Parallel()
		got := send(t, gungnir.TrackerStages{"done": {"closed"}, "triage": {"open", "new"}}, get)
		if !strings.Contains(got, `"mapped_states":["open","new","closed"]`) {
			t.Errorf("stdin = %s", got)
		}
	})
	t.Run("each_word_once", func(t *testing.T) {
		t.Parallel()
		got := send(t, gungnir.TrackerStages{"triage": {"open"}, "ready": {"open", "go"}}, get)
		if !strings.Contains(got, `"mapped_states":["open","go"]`) {
			t.Errorf("stdin = %s", got)
		}
	})
	t.Run("caller_value_replaced", func(t *testing.T) {
		t.Parallel()
		req := get
		req.MappedStates = []string{"x"}
		got := send(t, r2, req)
		if !strings.Contains(got, `"mapped_states":["open","ygg:ready","closed"]`) || strings.Contains(got, `"x"`) {
			t.Errorf("stdin = %s", got)
		}
	})
	t.Run("empty_map_leaves_key_out", func(t *testing.T) {
		t.Parallel()
		req := get
		req.MappedStates = []string{"x"}
		if got := send(t, gungnir.TrackerStages{}, req); strings.Contains(got, "mapped_states") {
			t.Errorf("stdin = %s", got)
		}
	})
	t.Run("schema_valid", func(t *testing.T) {
		t.Parallel()
		body := "b"
		reqs := []gungnir.TrackerRequest{
			{Op: gungnir.TrackerOpDescribe},
			get,
			{Op: gungnir.TrackerOpList, States: []string{"open"}},
			{Op: gungnir.TrackerOpAdd, ID: "r-1", Title: "t", Body: &body, State: "open"},
			{Op: gungnir.TrackerOpUpdate, Key: "K-1", State: "closed", Expected: "open"},
			{Op: gungnir.TrackerOpDelete, Key: "K-1"},
		}
		for name, stages := range map[string]gungnir.TrackerStages{"r2": r2, "empty": {}} {
			for _, req := range reqs {
				t.Run(name+"/"+string(req.Op), func(t *testing.T) {
					t.Parallel()
					if err := schema.ValidateTrackerRequest([]byte(send(t, stages, req))); err != nil {
						t.Error(err)
					}
				})
			}
		}
	})
}
