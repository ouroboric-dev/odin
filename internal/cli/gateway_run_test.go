package cli

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/engine"
	"github.com/ouroboric-dev/odin/internal/gatewayfake"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

const gatewayToken = "made-up-token-fedcba9876543210" //nolint:gosec // no credential: the tests plant it and look for it

// What a made-up Claude Code prints: a session that submitted its output and ended, and one that the provider refused.
const (
	claudeDone = `{"type":"assistant","message":{"id":"m1","role":"assistant","content":[{"type":"tool_use","id":"t1","name":"mcp__ygg__submit","input":{"output":{"summary":"done"}}}],"usage":{"input_tokens":4}}}
{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"accepted: the document is a valid ygg.implement/v1"}]}}
{"type":"result","subtype":"success","is_error":false,"duration_ms":1,"duration_api_ms":1,"num_turns":1,"result":"done","session_id":"s1","total_cost_usd":0,"usage":{"input_tokens":4,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":4},"modelUsage":{},"permission_denials":[]}
`
	claudeRefused = `{"type":"result","subtype":"success","is_error":true,"duration_ms":1,"duration_api_ms":1,"num_turns":1,"result":"Failed to authenticate. API Error: 401","session_id":"s1","total_cost_usd":0,"usage":{"input_tokens":4,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":4},"modelUsage":{},"permission_denials":[]}
`
)

// claudeRun is a project whose one node is a claude-code session, with a made-up Claude Code in a fake sandbox and a
// fake engine for the gateway. No command named claude ever reaches the host.
type claudeRun struct {
	dir, state string
	box        *sandboxfake.Sandbox
	engines    *gatewayfake.Engines
	options    run.Options

	mu       sync.Mutex
	sessions []gungnir.Cmd
	prints   string
	during   func()
}

func newClaudeRun(t *testing.T, model string) *claudeRun {
	t.Helper()
	realm, cfgDir := t.TempDir(), t.TempDir()
	c := &claudeRun{dir: treetest.Project(t, "repos/app"), state: t.TempDir(), box: &sandboxfake.Sandbox{}, engines: &gatewayfake.Engines{}, prints: claudeDone}
	if err := os.MkdirAll(filepath.Join(realm, "t"), 0o755); err != nil {
		t.Fatal(err)
	}
	for p, body := range map[string]string{
		filepath.Join(realm, "t", "LICENSE"): "MIT\n",
		filepath.Join(realm, "pack.yaml"):    "name: test\nversion: 0.1.0\ngraph: graph.yaml\n" + gradePack,
		filepath.Join(realm, "graph.yaml"):   "name: test\nversion: 1.0.0\nschema: 2\nnodes:\n  - { id: a, kind: agent, role: planner, prompt: p.md, repo: repos/app, input: [rejection], output: ygg.implement/v1 }\n",
		filepath.Join(realm, "p.md"):         "Do the work.\n",
		filepath.Join(cfgDir, "factory.yaml"): withJournal(t, "mode: key-points\nendpoints:\n  claude: {}\nroles:\n  planner: { agent: claude-code, model: "+model+" }\n"+
			"budget:\n  per_run: { tokens: 100000, turns: 100 }\n  per_day: { tokens: 200000, turns: 200 }\nsandbox:\n  engine: unix:///run/ygg-test.sock\n"),
	} {
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c.box.Intercept = func(cmd gungnir.Cmd) (gungnir.ExecResult, bool) {
		if cmd.Argv[0] != "claude" {
			return gungnir.ExecResult{}, false
		}
		if slices.Contains(cmd.Argv, "--version") {
			_, _ = io.WriteString(cmd.Stdout, "2.1.0 (Claude Code)\n")
			return gungnir.ExecResult{}, true
		}
		c.mu.Lock()
		c.sessions = append(c.sessions, cmd)
		prints, during := c.prints, c.during
		c.mu.Unlock()
		if during != nil {
			during()
		}
		_, _ = io.WriteString(cmd.Stdout, prints)
		return gungnir.ExecResult{}, true
	}
	holder := credentials.New(&schema.Factory{Endpoints: map[string]schema.Endpoint{schema.EndpointClaude: {}}}, []string{"CLAUDE_CODE_OAUTH_TOKEN=" + gatewayToken}, io.Discard, false)
	t.Cleanup(holder.Close)
	c.options = run.Options{Project: c.dir, Config: filepath.Join(cfgDir, "factory.yaml"), Graph: realm, Credentials: holder,
		Hooks: run.Hooks{Gateways: c.engines, NewSandbox: func(*run.SandboxSetup, string) (gungnir.Sandbox, error) { return c.box, nil }}}
	return c
}

// holdsNoToken looks in every file of the project, the run's folder among them, in what the sessions were given and in
// more for the token that the gateway was given.
func (c *claudeRun) holdsNoToken(t *testing.T, more ...string) {
	t.Helper()
	found := func(where, s string) {
		if strings.Contains(s, gatewayToken) {
			t.Errorf("the token is in %s", where)
		}
	}
	for _, s := range more {
		found("the output", s)
	}
	for _, cmd := range c.sessions {
		found("a session's arguments", strings.Join(cmd.Argv, " "))
		for k, v := range cmd.Env {
			found("a session's environment", k+"="+v)
		}
	}
	files := 0
	if err := filepath.WalkDir(c.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		b, err := os.ReadFile(p)
		files++
		found(p, string(b))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if files == 0 {
		t.Error("no file was looked at")
	}
}

// advance starts the run and walks it, and returns all that a person would be shown of it.
func (c *claudeRun) advance(ctx context.Context, t *testing.T) (engine.Outcome, string) {
	t.Helper()
	r, err := run.Start(context.Background(), c.options)
	if err != nil {
		t.Fatal(err)
	}
	var said []string
	r.Say = func(line string) { said = append(said, line) }
	out, err := engine.Advance(ctx, r)
	said = append(said, out.Warn...)
	for _, e := range []error{err, out.Err, r.Close()} {
		if e != nil {
			said = append(said, e.Error())
		}
	}
	_, status, errOut := ygg(t, "view", "status", r.State.ID, "--project", c.dir)
	return out, strings.Join(append(said, r.State.Error, status, errOut), "\n")
}

// serial: uses a helper that changes the process environment.
func TestARunHidesTheToken(t *testing.T) {
	t.Run("done", func(t *testing.T) {
		engineStub(t, "{}", "[]")
		c := newClaudeRun(t, "sonnet")
		out, shown := c.advance(context.Background(), t)
		if out.Status != run.StatusDone {
			t.Fatalf("status %s: %s", out.Status, shown)
		}
		if !slices.Equal(c.engines.Tokens, []string{gatewayToken}) || len(c.sessions) != 1 ||
			c.sessions[0].Env["CLAUDE_CODE_OAUTH_TOKEN"] != "made-up-placeholder-1" || c.sessions[0].Env["ANTHROPIC_BASE_URL"] != "http://ygg-gateway-claude:8443" {
			t.Errorf("the gateway was given %d token(s), %d session(s) ran", len(c.engines.Tokens), len(c.sessions))
		}
		if opened, closed := c.engines.Count(); opened != 1 || closed != 1 {
			t.Errorf("%d gateway(s) opened, %d closed", opened, closed)
		}
		c.holdsNoToken(t, shown)
	})
	t.Run("refused", func(t *testing.T) {
		c := newClaudeRun(t, "haiku")
		r, err := run.Start(context.Background(), c.options)
		if err == nil {
			r.Close()
			t.Fatal("the run started")
		}
		if opened, _ := c.engines.Count(); opened != 0 || len(c.sessions) != 0 {
			t.Errorf("%d gateway(s), %d session(s)", opened, len(c.sessions))
		}
		c.holdsNoToken(t, err.Error())
	})
	t.Run("killed", func(t *testing.T) {
		engineStub(t, "{}", "[]")
		c := newClaudeRun(t, "sonnet")
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		c.during, c.prints = cancel, ""
		out, shown := c.advance(ctx, t)
		if out.Status == run.StatusDone || len(c.sessions) != 1 {
			t.Fatalf("status %s, %d session(s): %s", out.Status, len(c.sessions), shown)
		}
		if opened, closed := c.engines.Count(); opened != 1 || closed != 1 {
			t.Errorf("after the interrupt: %d gateway(s) opened, %d closed", opened, closed)
		}
		c.holdsNoToken(t, shown)
	})
	t.Run("the provider answers 401", func(t *testing.T) {
		engineStub(t, "{}", "[]")
		c := newClaudeRun(t, "sonnet")
		c.engines.Status, c.prints = 401, claudeRefused
		out, shown := c.advance(context.Background(), t)
		if out.Status != run.StatusFailed || !strings.Contains(shown, "token") {
			t.Fatalf("status %s: %s", out.Status, shown)
		}
		c.holdsNoToken(t, shown)
	})
}

// serial: uses a helper that changes the process environment.
func TestAResumeOfAnOlderRun(t *testing.T) {
	engineStub(t, "{}", "[]")
	c := newClaudeRun(t, "sonnet")
	r, err := run.Start(context.Background(), c.options)
	if err != nil {
		t.Fatal(err)
	}
	// As an older ygg left it when it was killed: a sandbox recorded, and no gateway.
	r.State.Sandboxes = map[string]gungnir.Env{"repos/app": {Name: "repos/app", Container: "older", Workdir: filepath.Join(c.dir, "repos/app")}}
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	id := r.State.ID
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	var downs int // the sandboxes stopped when the first session began
	c.engines.OnBegin = func() { downs = len(c.box.Downs) }
	again, err := run.OpenWith(context.Background(), c.dir, id, "", c.options.Hooks, run.WithCredentials(c.options.Credentials))
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	out, err := engine.Advance(context.Background(), again)
	if err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	if opened, _ := c.engines.Count(); opened != 1 || downs == 0 || len(c.box.Ups) != 1 || len(c.box.Ups[0].Gateways) == 0 {
		t.Errorf("%d gateway(s), %d sandbox(es) stopped before the first session, sandboxes %+v", opened, downs, c.box.Ups)
	}
}

// A session holds a placeholder in place of the token, and may quote it, in its result or in its error. It is cut out of
// both before they are recorded, so it is in no ledger, run.json, report or page. The gateway's address may stay: it is
// a fixed name inside the run's own network, which nothing outside reaches. The transcript is what the agent wrote, and
// is left as it is.
// serial: uses a helper that changes the process environment.
func TestAPlaceholderThatASessionQuotesIsNotRecorded(t *testing.T) {
	const quoted = "PLACEHOLDER at http://ygg-gateway-claude:8443"
	for name, session := range map[string]struct {
		stdout, stderr string
		exit           int
		status         run.Status
	}{
		"in its result":                {stdout: strings.ReplaceAll(claudeDone, "done", quoted), status: run.StatusDone},
		"in the error that it reports": {stdout: strings.Replace(claudeRefused, "Failed to authenticate. API Error: 401", quoted, 1), status: run.StatusFailed},
		"in what it dies with":         {stderr: "panic: " + quoted + "\n", exit: 1, status: run.StatusFailed},
	} {
		t.Run(name, func(t *testing.T) {
			engineStub(t, "{}", "[]")
			c := newClaudeRun(t, "sonnet")
			c.options.Hooks.Sleep = func(context.Context, time.Duration) error { return nil } // a dead session is tried again
			version := c.box.Intercept
			c.box.Intercept = func(cmd gungnir.Cmd) (gungnir.ExecResult, bool) {
				if cmd.Argv[0] != "claude" || slices.Contains(cmd.Argv, "--version") {
					return version(cmd)
				}
				held := ""
				for _, v := range cmd.Env {
					if strings.HasPrefix(v, "made-up-placeholder") {
						held = v
					}
				}
				if held == "" {
					t.Error("the session holds no placeholder")
				}
				_, _ = io.WriteString(cmd.Stdout, strings.ReplaceAll(session.stdout, "PLACEHOLDER", held))
				if cmd.Stderr != nil {
					_, _ = io.WriteString(cmd.Stderr, strings.ReplaceAll(session.stderr, "PLACEHOLDER", held))
				}
				return gungnir.ExecResult{ExitCode: session.exit}, true
			}
			out, shown := c.advance(context.Background(), t)
			if out.Status != session.status {
				t.Fatalf("status %s: %s", out.Status, shown)
			}
			id := runID(t, c.dir)
			code, report, errOut := ygg(t, "run", "report", id, "--redact", "--project", c.dir)
			if code != ExitDone {
				t.Fatalf("exit %d: %s%s", code, report, errOut)
			}
			if strings.Contains(shown+report+errOut, "made-up-placeholder") {
				t.Errorf("the placeholder is shown:\n%s\n%s", shown, report)
			}
			quotes := 0
			if err := filepath.WalkDir(run.Dir(c.dir, id), func(path string, d fs.DirEntry, err error) error {
				if d != nil && d.IsDir() && d.Name() == "transcripts" {
					return filepath.SkipDir
				}
				if err != nil || !d.Type().IsRegular() {
					return err
				}
				data, err := os.ReadFile(path)
				if bytes.Contains(data, []byte("made-up-placeholder")) {
					t.Errorf("the placeholder is in %s", path)
				}
				quotes += bytes.Count(data, []byte(" at http://ygg-gateway-claude:8443"))
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if quotes == 0 {
				t.Error("no file holds what the session quoted, so this shows nothing")
			}
		})
	}
}
