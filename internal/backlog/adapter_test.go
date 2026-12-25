package backlog

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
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

// answerTo is a whole answer of version 1 to op, as the protocol wants it.
func answerTo(op gungnir.TrackerOp) string {
	const item = `,"item":{"ref":"r","key":"K-1","title":"t","body":"","state":"open"}`
	switch op {
	case gungnir.TrackerOpDescribe:
		return describeOne
	case gungnir.TrackerOpGet, gungnir.TrackerOpAdd:
		return `{"version":1,"op":"` + string(op) + `"` + item + `}`
	case gungnir.TrackerOpList:
		return `{"version":1,"op":"list","items":[]}`
	}
	return `{"version":1,"op":"` + string(op) + `"}`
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
	ok := answerTo(gungnir.TrackerOpGet)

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
		{"wrong_op", answerTo(gungnir.TrackerOpList), "is missing or does not parse"},
		{"wrong_version", strings.Replace(ok, `"version":1`, `"version":2`, 1), "is missing or does not parse"},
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
		c, _ := fakeAdapter(t, strings.Replace(describeOne, `"github"`, `"gitlab"`, 1))
		_, err := c.Describe(ctx)
		var ref *Refusal
		if !errors.As(err, &ref) || !strings.Contains(err.Error(), "gitlab") || !strings.Contains(err.Error(), "github") {
			t.Errorf("err = %v", err)
		}
		c, _ = fakeAdapter(t, describeOne)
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
		c, dir := fakeAdapter(t, answerTo(req.Op))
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

const (
	describeBoth = `{"version":1,"op":"describe","tracker":"github","versions":[1,2],"fields":[],"can":{"comment":true,"edit":true,"state":true,"add":true,"delete":true},"public":"no"}`
	describeOne  = `{"version":1,"op":"describe","tracker":"github","versions":[1],"fields":[],"can":{"comment":true,"edit":true,"state":true,"add":true,"delete":true},"public":"no"}`
)

// opAdapter is fakeAdapter with an answer for describe and one for everything else; it keeps every request, one a line.
func opAdapter(t *testing.T, describe, other string) (*Config, func() []string) {
	t.Helper()
	c, dir := fakeAdapter(t, other)
	if err := os.WriteFile(filepath.Join(dir, "describe"), []byte(describe), 0o600); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nin=$(cat)\nprintf '%s\\n' \"$in\" >> '" + dir + "/log'\ncase $in in *'\"op\":\"describe\"'*) cat '" + dir +
		"/describe' ;; *) cat '" + dir + "/answer' ;; esac\n"
	if err := os.WriteFile(c.Entry.Command, []byte(script), 0o700); err != nil { //nolint:gosec // a test script must be executable
		t.Fatal(err)
	}
	return c, func() []string {
		b, err := os.ReadFile(filepath.Join(dir, "log"))
		if err != nil {
			return nil
		}
		return strings.Split(strings.TrimSpace(string(b)), "\n")
	}
}

func TestDoPassesTheSettings(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	get := gungnir.TrackerRequest{Op: gungnir.TrackerOpGet, Key: "K-1"}
	const item = `"item":{"ref":"r","key":"K-1","title":"t","body":"","state":"open"}`
	settings := map[string]string{"run": "host", "sync": "no"}

	t.Run("describe without them once, then version 2 with them", func(t *testing.T) {
		t.Parallel()
		c, log := opAdapter(t, describeBoth, `{"version":2,"op":"get",`+item+`}`)
		c.Entry.Settings = settings
		for range 2 {
			if _, err := doRetry(c, ctx, get); err != nil {
				t.Fatal(err)
			}
		}
		got := log()
		if len(got) != 3 {
			t.Fatalf("requests: %q", got)
		}
		if strings.Contains(got[0], "settings") || !strings.HasPrefix(got[0], `{"version":1,"op":"describe"`) {
			t.Errorf("describe = %s", got[0])
		}
		for _, r := range got[1:] {
			if !strings.HasPrefix(r, `{"version":2,"op":"get"`) || !strings.Contains(r, `"settings":{"run":"host","sync":"no"}`) {
				t.Errorf("request = %s", r)
			}
		}
	})

	t.Run("a describe already made is not made again", func(t *testing.T) {
		t.Parallel()
		c, log := opAdapter(t, describeBoth, `{"version":2,"op":"get",`+item+`}`)
		c.Entry.Settings = settings
		if _, err := c.Describe(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := doRetry(c, ctx, get); err != nil {
			t.Fatal(err)
		}
		if got := log(); len(got) != 2 {
			t.Errorf("requests: %q", got)
		}
	})

	for name, s := range map[string]map[string]string{"no settings": nil, "an empty map": {}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c, log := opAdapter(t, describeOne, `{"version":1,"op":"get",`+item+`}`)
			c.Entry.Settings = s
			if _, err := doRetry(c, ctx, get); err != nil {
				t.Fatal(err)
			}
			want := `{"version":1,"op":"get","key":"K-1","target":{"scope":"acme/shop","url":"https://example.test"}}`
			if got := log(); len(got) != 1 || got[0] != want {
				t.Errorf("requests: %q", got)
			}
		})
	}

	t.Run("an error of version 1 is taken", func(t *testing.T) {
		t.Parallel()
		c, _ := opAdapter(t, describeBoth, `{"version":1,"op":"get","error":{"kind":"invalid","message":"no"}}`)
		c.Entry.Settings = settings
		_, err := doRetry(c, ctx, get)
		var ae *AnswerError
		if !errors.As(err, &ae) {
			t.Errorf("err = %v", err)
		}
	})

	t.Run("an answer of version 1 with no error is not", func(t *testing.T) {
		t.Parallel()
		c, _ := opAdapter(t, describeBoth, `{"version":1,"op":"get",`+item+`}`)
		c.Entry.Settings = settings
		if _, err := doRetry(c, ctx, get); err == nil || !strings.Contains(err.Error(), "version 1") {
			t.Errorf("err = %v", err)
		}
	})

	t.Run("an error comes with its answer", func(t *testing.T) {
		t.Parallel()
		c, _ := opAdapter(t, describeBoth, `{"version":2,"op":"get","error":{"kind":"not_found","message":"no"},"not_sent":"offline"}`)
		c.Entry.Settings = settings
		ans, err := doRetry(c, ctx, get)
		if err == nil || ans.NotSent != "offline" {
			t.Errorf("ans = %+v, err = %v", ans, err)
		}
	})
}

func TestDoRefusesAnAdapterWithoutVersion2(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	body := "b"
	reqs := []gungnir.TrackerRequest{
		{Op: gungnir.TrackerOpGet, Key: "K-1"},
		{Op: gungnir.TrackerOpList, States: []string{"open"}},
		{Op: gungnir.TrackerOpAdd, Title: "t", Body: &body, State: "open", ID: "i"},
		{Op: gungnir.TrackerOpUpdate, Key: "K-1", Title: "t"},
		{Op: gungnir.TrackerOpDelete, Key: "K-1"},
	}
	for _, req := range reqs {
		t.Run(string(req.Op), func(t *testing.T) {
			t.Parallel()
			c, log := opAdapter(t, describeOne, "")
			c.Entry.Settings, c.Entry.Project = map[string]string{"sync": "no"}, "github.com/acme/shop"
			_, err := doRetry(c, ctx, req)
			var ref *Refusal
			want := `trackers: project "github.com/acme/shop": the adapter ` + c.Entry.Command +
				` does not speak version 2 of the tracker protocol, which settings need`
			if !errors.As(err, &ref) || err.Error() != want {
				t.Errorf("err = %v", err)
			}
			if got := log(); len(got) != 1 || !strings.Contains(got[0], `"op":"describe"`) {
				t.Errorf("requests: %q", got)
			}
		})
	}
	t.Run("a describe that fails", func(t *testing.T) {
		t.Parallel()
		c, log := opAdapter(t, `{"version":1,"op":"describe","error":{"kind":"unreachable","message":"down"}}`, "")
		c.Entry.Settings = map[string]string{"sync": "no"}
		_, err := doRetry(c, ctx, reqs[0])
		var ae *AnswerError
		if !errors.As(err, &ae) || len(log()) != 1 {
			t.Errorf("err = %v, requests %q", err, log())
		}
	})
}

func TestDoChecksTheAnswer(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const item = `"item":{"ref":"r","key":"K-1","title":"t","body":"","state":"open"}`
	for name, tc := range map[string]struct {
		op     gungnir.TrackerOp
		answer string
	}{
		"news in version 1":       {"get", `{"version":1,"op":"get",` + item + `,"not_sent":"x"}`},
		"a control in not_sent":   {"get", `{"version":2,"op":"get",` + item + `,"not_sent":"a\u001bb"}`},
		"a control in stale":      {"get", `{"version":2,"op":"get",` + item + `,"stale":"a\u009bb"}`},
		"an as_of that is none":   {"get", `{"version":2,"op":"get",` + item + `,"as_of":"yesterday"}`},
		"an as_of of no day":      {"get", `{"version":2,"op":"get",` + item + `,"as_of":"2026-02-30T00:00:00Z"}`},
		"stale in an update":      {"update", `{"version":2,"op":"update","stale":"x"}`},
		"a field of no protocol":  {"get", `{"version":2,"op":"get",` + item + `,"surprise":1}`},
		"a hostile field name":    {"get", `{"version":2,"op":"get",` + item + `,"\u202e\u001b[2J` + strings.Repeat("x", 2000) + `":1}`},
		"no item":                 {"get", `{"version":2,"op":"get"}`},
		"a token in a value only": {"get", `{"version":2,"op":"get",` + item + `,"stale":"` + fakeToken + `\n"}`},
		"a token written escaped": {"get", `{"version":2,"op":"get",` + item + `,"\u0066` + fakeToken[1:] + `":1}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c, _ := opAdapter(t, describeBoth, tc.answer)
			c.Entry.Settings = map[string]string{"sync": "no"}
			ans, err := doRetry(c, ctx, gungnir.TrackerRequest{Op: tc.op, Key: "K-1"})
			if err == nil || !strings.Contains(err.Error(), "is missing or does not parse") {
				t.Fatalf("ans = %+v, err = %v", ans, err)
			}
			if ans.NotSent != "" || ans.Stale != "" || ans.Item != nil {
				t.Errorf("a refused answer is used: %+v", ans)
			}
			s := err.Error()
			if strings.ContainsAny(s, "\x1b\u009b\u202e\n") || strings.Contains(s, fakeToken) || len([]rune(s)) > 800 {
				t.Errorf("the error is not tame: %q", s)
			}
		})
	}
	t.Run("the error names the field at fault before the cut", func(t *testing.T) {
		t.Parallel()
		for field, answer := range map[string]string{
			"/not_sent": `{"version":2,"op":"update","not_sent":"a\tb"}`,
			"/stale":    `{"version":2,"op":"get",` + item + `,"stale":" "}`,
			"/as_of":    `{"version":2,"op":"get",` + item + `,"as_of":"yesterday"}`,
		} {
			c, _ := opAdapter(t, describeBoth, answer)
			c.Entry.Settings = map[string]string{"sync": "no"}
			op := gungnir.TrackerOpGet
			if field == "/not_sent" {
				op = gungnir.TrackerOpUpdate
			}
			if _, err := doRetry(c, ctx, gungnir.TrackerRequest{Op: op, Key: "K-1"}); err == nil || !strings.Contains(err.Error(), field) {
				t.Errorf("%s: %v", field, err)
			}
		}
	})
	t.Run("a describe is checked too", func(t *testing.T) {
		t.Parallel()
		c, _ := opAdapter(t, `{"version":1,"op":"describe","tracker":"github","versions":[1]}`, "")
		if _, err := c.Describe(ctx); err == nil || !strings.Contains(err.Error(), "is missing or does not parse") {
			t.Errorf("err = %v", err)
		}
	})
}

func TestNewsIsCutAndHoldsNoDirectionMark(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	if got := News(gungnir.TrackerAnswer{}, now); got != nil {
		t.Errorf("News of no news = %q", got)
	}
	got := News(gungnir.TrackerAnswer{NotSent: "offline", Stale: "no agent", AsOf: "2026-12-25T09:56:54.5Z"}, now)
	want := []string{
		"warning: a change is not sent to the tracker: offline",
		"warning: the tracker's copy is not up to date: no agent",
		"the answer is from the tracker's copy, last pulled 2h3m5s ago",
	}
	if !slices.Equal(got, want) {
		t.Errorf("News = %q", got)
	}
	if got := News(gungnir.TrackerAnswer{AsOf: "2027-01-01T00:00:00Z"}, now); len(got) != 1 || !strings.HasSuffix(got[0], " 0s ago") {
		t.Errorf("a time to come: %q", got)
	}
	marks := "\u061c\u200e\u200f\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069"
	long := "a" + marks + "b\nc\x1bd\u2028e" + strings.Repeat("é", 1000)
	for _, line := range News(gungnir.TrackerAnswer{NotSent: long, Stale: long}, now) {
		if strings.ContainsAny(line, marks+"\n\x1b\u2028") || len([]rune(line)) != 500 || !strings.Contains(line, "ab c d e") {
			t.Errorf("line of %d: %q", len([]rune(line)), line)
		}
	}
}

func TestAnErrorAnswerIsTamed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	get := gungnir.TrackerRequest{Op: gungnir.TrackerOpGet, Key: "K-1"}
	// hostile is a JSON text: an escape, a mark that turns the text, a line break and a length past the cut.
	hostile := `a\u001b[2J\u202eb\nc\u2066` + strings.Repeat("x", 1000)
	escaped := `\u0066` + fakeToken[1:] // the token, written so that its bytes are not in the answer
	answer := func(t *testing.T, doc string) (gungnir.TrackerAnswer, *AnswerError) {
		t.Helper()
		c, _ := opAdapter(t, describeBoth, doc)
		c.Entry.Settings = map[string]string{"sync": "no"}
		ans, err := doRetry(c, ctx, get)
		var ae *AnswerError
		if !errors.As(err, &ae) {
			t.Fatalf("err = %v", err)
		}
		return ans, ae
	}
	for name, e := range map[string]string{
		"message": `{"kind":"invalid","message":"` + hostile + `"}`,
		"state":   `{"kind":"moved","message":"m","state":"` + hostile + `"}`,
		"states":  `{"kind":"unknown_state","message":"m","states":["` + hostile + `","z\u202e"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, ae := answer(t, `{"version":2,"op":"get","error":`+e+`}`)
			s := ae.Error()
			fixed := len("the tracker answered unknown_state: m; the tracker's states: ")
			if strings.ContainsAny(s, "\x1b\n\u202e\u2066") || len([]rune(s)) > lineLimit+fixed+len(", z") {
				t.Errorf("not tame, %d characters: %q", len([]rune(s)), s)
			}
			if !strings.Contains(s, "a [2Jb cxx") {
				t.Errorf("the text is lost: %q", s)
			}
		})
	}
	t.Run("the fields stay as the adapter wrote them, for code that compares them", func(t *testing.T) {
		t.Parallel()
		_, ae := answer(t, `{"version":2,"op":"get","error":{"kind":"moved","message":"m","state":"In\u202eProgress"}}`)
		if ae.Err.State != "In\u202eProgress" {
			t.Errorf("state = %q", ae.Err.State)
		}
	})
	t.Run("a token written escaped", func(t *testing.T) {
		t.Parallel()
		for _, e := range []string{
			`{"kind":"moved","message":"bad ` + escaped + `","state":"` + escaped + `"}`,
			`{"kind":"unknown_state","message":"m","states":["` + escaped + `"]}`,
		} {
			ans, ae := answer(t, `{"version":2,"op":"get","error":`+e+`,"not_sent":"`+escaped+`"}`)
			all := ae.Error() + ae.Err.Message + ae.Err.State + strings.Join(ae.Err.States, " ") + ans.NotSent
			if strings.Contains(all, fakeToken) || !strings.Contains(ae.Error(), "[REDACTED]") {
				t.Errorf("the token is left: %q", all)
			}
		}
		c, _ := opAdapter(t, describeBoth, `{"version":2,"op":"get","item":{"ref":"r","key":"K-1","title":"t","body":"","state":"open"},"stale":"`+escaped+`"}`)
		c.Entry.Settings = map[string]string{"sync": "no"}
		if ans, err := doRetry(c, ctx, get); err != nil || ans.Stale != "[REDACTED]" {
			t.Errorf("stale = %q, %v", ans.Stale, err)
		}
	})
}

func TestALongMessageDoesNotHideTheState(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", 1000)
	for name, e := range map[string]gungnir.TrackerError{
		"state":  {Kind: gungnir.TrackerErrorMoved, Message: long, State: "Done"},
		"states": {Kind: gungnir.TrackerErrorUnknownState, Message: long, States: []string{"Todo", "Done"}},
	} {
		s := (&AnswerError{Err: e}).Error()
		if !strings.HasSuffix(s, "Done") || strings.Contains(s, strings.Repeat("x", lineLimit+1)) {
			t.Errorf("%s: %q", name, s)
		}
	}
	for name, e := range map[string]gungnir.TrackerError{
		"state":  {Kind: gungnir.TrackerErrorMoved, Message: "m", State: long},
		"states": {Kind: gungnir.TrackerErrorUnknownState, Message: "m", States: []string{long, long}},
	} {
		if s := (&AnswerError{Err: e}).Error(); strings.Contains(s, strings.Repeat("x", lineLimit+1)) {
			t.Errorf("a long %s is not cut: %d characters", name, len(s))
		}
	}
}

func TestATokenWithAMarkInsideIsNotPrinted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	get := gungnir.TrackerRequest{Op: gungnir.TrackerOpGet, Key: "K-1"}
	for name, mark := range map[string]string{
		"left to right": "\u200e", "override": "\u202e", "isolate": "\u2066", "arabic": "\u061c",
		"zero width space": "\u200b", "byte order mark": "\ufeff", "soft hyphen": "\u00ad", "word joiner": "\u2060",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			split := fakeToken[:4] + mark + fakeToken[4:] // as the JSON escape writes it
			c, _ := opAdapter(t, describeBoth, `{"version":2,"op":"get","error":{"kind":"invalid","message":"bad `+split+`"},"not_sent":"at `+split+`"}`)
			c.Entry.Settings = map[string]string{"sync": "no"}
			ans, err := doRetry(c, ctx, get)
			if err == nil {
				t.Fatal("no error")
			}
			lines := append(News(ans, time.Now()), err.Error())
			want := []string{"warning: a change is not sent to the tracker: at [REDACTED]", "the tracker answered invalid: bad [REDACTED]"}
			if !slices.Equal(lines, want) {
				t.Errorf("printed %q", lines)
			}
		})
	}
	t.Run("a text with a mark and no token stays as written", func(t *testing.T) {
		t.Parallel()
		if got := redact("a\u200bb", fakeToken); got != "a\u200bb" {
			t.Errorf("redact = %q", got)
		}
	})
}

func TestTheTokenIsNotPrintedFromOtherTexts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	escaped := `\u0066` + fakeToken[1:]
	split := fakeToken[:4] + `\u200e` + fakeToken[4:]
	for name, tracker := range map[string]string{"escaped": escaped, "split": split, "hostile": `a\u001b\u202eb`} {
		t.Run("the tracker's name, "+name, func(t *testing.T) {
			t.Parallel()
			c, _ := opAdapter(t, strings.Replace(describeOne, `"github"`, `"`+tracker+`"`, 1), "")
			_, err := c.Describe(ctx)
			var ref *Refusal
			if !errors.As(err, &ref) || strings.Contains(err.Error(), fakeToken) || strings.ContainsAny(err.Error(), "\x1b\u200e\u202e") {
				t.Errorf("err = %q", err)
			}
		})
	}
	item := `{"ref":"r","key":"K-1","title":"t ` + escaped + `","body":"b ` + split + `","state":"open"}`
	for op, answer := range map[gungnir.TrackerOp]string{
		gungnir.TrackerOpGet:  `{"version":1,"op":"get","item":` + item + `}`,
		gungnir.TrackerOpList: `{"version":1,"op":"list","items":[` + item + `]}`,
	} {
		t.Run("an item of "+string(op), func(t *testing.T) {
			t.Parallel()
			c, _ := opAdapter(t, describeOne, answer)
			ans, err := doRetry(c, ctx, gungnir.TrackerRequest{Op: op, Key: "K-1"})
			if err != nil {
				t.Fatal(err)
			}
			if ans.Item != nil {
				ans.Items = append(ans.Items, *ans.Item)
			}
			if len(ans.Items) != 1 || ans.Items[0].Title != "t [REDACTED]" || ans.Items[0].Body != "b [REDACTED]" {
				t.Errorf("items = %+v", ans.Items)
			}
		})
	}
}

func TestDoRefusesAnErrorOfVersion2ToARequestOfVersion1(t *testing.T) {
	t.Parallel()
	c, _ := opAdapter(t, describeBoth, `{"version":2,"op":"get","error":{"kind":"invalid","message":"no"}}`)
	_, err := doRetry(c, context.Background(), gungnir.TrackerRequest{Op: gungnir.TrackerOpGet, Key: "K-1"})
	var ae *AnswerError
	if err == nil || errors.As(err, &ae) || !strings.Contains(err.Error(), "the answer has the version 2") {
		t.Errorf("err = %v", err)
	}
}
