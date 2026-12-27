package run

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/credentials"
)

// secretTool writes a script that adds a line to runs and then does body, and returns the YAML of the command.
func secretTool(t *testing.T, runs, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secret-tool.sh")
	if err := os.WriteFile(path, []byte("echo run >> "+runs+"\n"+body+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return "{ command: [sh, " + path + "] }"
}

func ran(t *testing.T, runs string) int {
	t.Helper()
	b, err := os.ReadFile(runs)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return strings.Count(string(b), "\n")
}

// paid gives the config at path the spend limits that a role on a paid API needs.
func paid(t *testing.T, path string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	limited := strings.Replace(string(b), fullCaps, "budget:\n  per_run: { tokens: 100000, turns: 100, usd: 1 }\n  per_day: { tokens: 200000, turns: 200, usd: 2 }\n", 1)
	if err := os.WriteFile(path, []byte(limited), 0o600); err != nil {
		t.Fatal(err)
	}
}

// madeUpCredentials is a holder that was given a made-up variable for each credential, for a test that prepares a
// real adapter and is about something else.
func madeUpCredentials(t *testing.T) *credentials.Holder {
	t.Helper()
	h := credentials.New(nil, []string{"CLAUDE_CODE_OAUTH_TOKEN=made-up", "OPENROUTER_API_KEY=made-up"}, io.Discard, false)
	t.Cleanup(h.Close)
	return h
}

// sessionToken runs one session of the role's adapter with a runner that runs nothing, and returns what the session
// command's environment holds under variable.
func sessionToken(t *testing.T, s *Setup, role, variable string) string {
	t.Helper()
	if variable == "CLAUDE_CODE_OAUTH_TOKEN" { // no session takes it: what the run's gateway is given
		token, err := s.gatewayToken(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	rec := &recordingRunner{}
	_, _ = s.Agents[role].Run(context.Background(), gungnir.Task{Role: role, Node: "build", Attempt: 1, Prompt: "made-up",
		Workdir: t.TempDir(), TranscriptDir: t.TempDir(), Sandbox: rec})
	return rec.env[variable]
}

type recordingRunner struct{ env map[string]string }

func (r *recordingRunner) Run(_ context.Context, c gungnir.Cmd) (gungnir.ExecResult, error) {
	r.env = c.Env
	return gungnir.ExecResult{ExitCode: 1}, nil
}

// holderOf is the holder a command makes of the config as it is now, with the given environment.
func holderOf(t *testing.T, config string, environ ...string) *credentials.Holder {
	t.Helper()
	f, _, err := credentials.Load(config, adapters.All)
	if err != nil {
		t.Fatal(err)
	}
	h := credentials.New(f, append([]string{"PATH=/usr/bin:/bin"}, environ...), io.Discard, false)
	t.Cleanup(h.Close)
	return h
}

func TestStartAsksForTheCredentialsItsRolesNeed(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, role, credential, variable string }{
		{"claude-code", "{ agent: claude-code, model: sonnet }", "claude", "CLAUDE_CODE_OAUTH_TOKEN"},
		{"opencode", "{ agent: opencode, model: openrouter/x/y }", "openrouter", "OPENROUTER_API_KEY"},
		{"pi", "{ agent: pi, model: openrouter/x/y }", "openrouter", "OPENROUTER_API_KEY"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			l := newLocalSetup(t, "alpha")
			runs := filepath.Join(t.TempDir(), "runs")
			cfg := l.config(t, scriptedRole(t), c.role, "credentials:\n  "+c.credential+": "+secretTool(t, runs, "echo made-up-answer")+"\n")
			paid(t, cfg)
			h := holderOf(t, cfg)
			r, err := Start(ctx, Options{Project: l.project, Config: cfg, Graph: toySandbox(t), Hooks: l.hooks, Credentials: h})
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			if n := ran(t, runs); n != 1 || len(l.fake.Execs) != 0 {
				t.Fatalf("at the start the command ran %d times, and %d commands ran in a sandbox; want 1 and none", n, len(l.fake.Execs))
			}
			if got := sessionToken(t, r.Setup, "implementer", c.variable); got != "made-up-answer" {
				t.Errorf("the session command's %s = %q, want the command's output", c.variable, got)
			}
		})
	}
	t.Run("a command that fails", func(t *testing.T) {
		t.Parallel()
		l := newLocalSetup(t, "alpha")
		runs := filepath.Join(t.TempDir(), "runs")
		cfg := l.config(t, scriptedRole(t), "{ agent: claude-code, model: sonnet }",
			"credentials:\n  claude: "+secretTool(t, runs, "echo s3cret-value; exit 1")+"\n")
		r, err := Start(ctx, Options{Project: l.project, Config: cfg, Graph: toySandbox(t), Hooks: l.hooks, Credentials: holderOf(t, cfg)})
		if err == nil {
			r.Close()
			t.Fatal("Start() = nil, want the holder's error")
		}
		want := "credentials.claude: the command sh failed: exit status 1; with no terminal, unlock the secret tool first"
		if err.Error() != want {
			t.Errorf("Start() = %q, want %q", err, want)
		}
		noRunFolder(t, l.project)
		if len(l.fake.Ups) != 0 {
			t.Errorf("%d sandboxes came up", len(l.fake.Ups))
		}
	})
	// A caller that gives no holder gets one that reads no environment: the command of the config still runs.
	t.Run("no holder given", func(t *testing.T) {
		t.Parallel()
		l := newLocalSetup(t, "alpha")
		runs := filepath.Join(t.TempDir(), "runs")
		cfg := l.config(t, scriptedRole(t), "{ agent: claude-code, model: sonnet }",
			"credentials:\n  claude: "+secretTool(t, runs, "echo made-up-answer")+"\n")
		s, err := Prepare(ctx, Options{Project: l.project, Config: cfg, Graph: toySandbox(t), Hooks: l.hooks})
		if err != nil {
			t.Fatal(err)
		}
		if got := sessionToken(t, s, "implementer", "CLAUDE_CODE_OAUTH_TOKEN"); got != "made-up-answer" || ran(t, runs) != 1 {
			t.Errorf("the session's token = %q after %d runs of the command", got, ran(t, runs))
		}
	})
}

// A role whose variable is not set refuses the start before another role's command runs.
func TestNoCommandRunsForAStartThatAVariableRefuses(t *testing.T) {
	t.Parallel()
	l := newLocalSetup(t, "alpha")
	runs := filepath.Join(t.TempDir(), "runs")
	cfg := l.config(t, "{ agent: opencode, model: openrouter/x/y }", "{ agent: claude-code, model: sonnet }",
		"credentials:\n  claude: "+secretTool(t, runs, "echo made-up-answer")+"\n")
	paid(t, cfg)
	r, err := Start(ctx, Options{Project: l.project, Config: cfg, Graph: toySandbox(t), Hooks: l.hooks, Credentials: holderOf(t, cfg)})
	if err == nil {
		r.Close()
	}
	if !errors.Is(err, credentials.ErrNotSet) || !strings.HasPrefix(err.Error(), "credentials.openrouter: ") {
		t.Errorf("Start() = %v, want the refusal of openrouter", err)
	}
	if n := ran(t, runs); n != 0 {
		t.Errorf("claude's command ran %d times", n)
	}
	noRunFolder(t, l.project)
}

func TestAScriptedRunAsksForNone(t *testing.T) {
	t.Parallel()
	for name, implementer := range map[string]string{
		"scripted": "", "a local model": "{ agent: opencode, model: local/alpha }",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newLocalSetup(t, "alpha")
			runs := filepath.Join(t.TempDir(), "runs")
			tool := secretTool(t, runs, "exit 1")
			if implementer == "" {
				implementer = scriptedRole(t)
			}
			cfg := l.config(t, scriptedRole(t), implementer, "credentials:\n  claude: "+tool+"\n  openrouter: "+tool+"\n")
			// A role the graph does not use asks for nothing either.
			b, err := os.ReadFile(cfg)
			if err != nil {
				t.Fatal(err)
			}
			b = []byte(strings.Replace(string(b), "roles:\n", "roles:\n  spare: { agent: claude-code, model: sonnet }\n", 1))
			if err := os.WriteFile(cfg, b, 0o600); err != nil {
				t.Fatal(err)
			}
			r, err := Start(ctx, Options{Project: l.project, Config: cfg, Graph: toySandbox(t), Hooks: l.hooks, Credentials: holderOf(t, cfg)})
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			if n := ran(t, runs); n != 0 {
				t.Errorf("a command ran %d times", n)
			}
		})
	}
}

func TestResumeUsesTheSourceOfTheConfigAsItIs(t *testing.T) {
	t.Parallel()
	l := newLocalSetup(t, "alpha")
	const role, env = "{ agent: claude-code, model: sonnet }", "CLAUDE_CODE_OAUTH_TOKEN=made-up-variable"
	cfg := l.config(t, scriptedRole(t), role, "")
	plain, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	// configure writes the run's own config again, with more lines.
	configure := func(more string) {
		t.Helper()
		if err := os.WriteFile(cfg, append(append([]byte{}, plain...), more...), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	token := func(r *Run) string { return sessionToken(t, r.Setup, "implementer", "CLAUDE_CODE_OAUTH_TOKEN") }

	r, err := Start(ctx, Options{Project: l.project, Config: cfg, Graph: toySandbox(t), Hooks: l.hooks, Credentials: holderOf(t, cfg, env)})
	if err != nil {
		t.Fatal(err)
	}
	if got := token(r); got != "made-up-variable" {
		t.Errorf("at the start the token = %q, want the environment's", got)
	}
	id := r.State.ID
	r.State.Status = StatusFailed
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	r.Close()

	runs := filepath.Join(t.TempDir(), "runs")
	configure("credentials:\n  claude: " + secretTool(t, runs, "echo made-up-command") + "\n")
	r, err = OpenWith(ctx, l.project, id, "", l.hooks, WithCredentials(holderOf(t, cfg, env)))
	if err != nil {
		t.Fatal(err)
	}
	if got := token(r); got != "made-up-command" || ran(t, runs) != 1 {
		t.Errorf("with a command in the config the token = %q after %d runs of it, want the command's", got, ran(t, runs))
	}
	r.Close()

	// The reverse: the command is gone, and the environment is read again.
	configure("")
	r, err = OpenWith(ctx, l.project, id, "", l.hooks, WithCredentials(holderOf(t, cfg, env)))
	if err != nil {
		t.Fatal(err)
	}
	if got := token(r); got != "made-up-variable" || ran(t, runs) != 1 {
		t.Errorf("with no command in the config the token = %q after %d runs of it, want the environment's", got, ran(t, runs))
	}
	r.Close()

	// A resume whose command fails is refused, and leaves the run as it was. An export runs no session and asks for
	// nothing, and neither does opening a run that is done.
	failing := filepath.Join(t.TempDir(), "runs")
	configure("credentials:\n  claude: " + secretTool(t, failing, "exit 1") + "\n")
	before, err := os.ReadFile(filepath.Join(Dir(l.project, id), "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenWith(ctx, l.project, id, "", l.hooks, WithCredentials(holderOf(t, cfg, env))); err == nil || !strings.HasPrefix(err.Error(), "credentials.claude: the command sh failed") {
		t.Errorf("OpenWith() = %v, want the holder's error", err)
	}
	if after, err := os.ReadFile(filepath.Join(Dir(l.project, id), "run.json")); err != nil || string(after) != string(before) {
		t.Errorf("the refused resume changed run.json: %v", err)
	}
	asked := ran(t, failing)
	r, err = OpenForExport(ctx, l.project, id, l.hooks)
	if err != nil {
		t.Fatalf("OpenForExport() = %v; an export needs no credential", err)
	}
	r.State.Status = StatusDone
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	r.Close()
	r, err = OpenWith(ctx, l.project, id, "", l.hooks, WithCredentials(holderOf(t, cfg, env)))
	if err != nil {
		t.Fatalf("OpenWith() of a done run = %v; it needs no credential", err)
	}
	r.Close()
	if n := ran(t, failing); n != asked {
		t.Errorf("an export or a done run ran the command %d times", n-asked)
	}
}
