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
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/gatewayfake"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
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

// claudeFrom is the endpoints of a config whose endpoint claude takes its credential from tool (secretTool).
func claudeFrom(tool string) string { return "endpoints:\n  claude: { credential: " + tool + " }\n" }

// project is a project and the hooks of a run with a fake sandbox and a fake gateway.
type project struct {
	dir   string
	fake  *sandboxfake.Sandbox
	hooks Hooks
}

func newProject(t *testing.T) *project {
	t.Helper()
	p := &project{dir: treetest.Project(t, "repos/app"), fake: &sandboxfake.Sandbox{}}
	p.hooks = Hooks{NewSandbox: func(*SandboxSetup, string) (gungnir.Sandbox, error) { return p.fake, nil }, Gateways: &gatewayfake.Engines{}}
	return p
}

// config writes a factory.yaml with a sandbox section, the given planner and implementer, and the endpoints.
func (p *project) config(t *testing.T, planner, implementer, endpoints string) string {
	t.Helper()
	return writeConfig(t, t.TempDir(), "roles:\n  planner: "+planner+"\n  implementer: "+implementer+"\n"+fullCaps+sandboxSection+withEndpoints(endpoints))
}

func scriptedRole(t *testing.T) string {
	return "{ agent: scripted, model: none, options: { script: " + filepath.Join(toySandbox(t), "script.yaml") + " } }"
}

func noRunFolder(t *testing.T, project string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(project, ".factory", "runs"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if len(entries) > 0 {
		t.Errorf("the refusal left a run folder: %v", entries)
	}
}

// madeUpCredentials is a holder that was given a made-up variable for each credential, for a test that prepares a
// real adapter and is about something else.
func madeUpCredentials(t *testing.T) *credentials.Holder {
	t.Helper()
	f := &schema.Factory{Endpoints: map[string]schema.Endpoint{schema.EndpointClaude: {}, schema.EndpointOpenRouter: {}}}
	h := credentials.New(f, []string{"CLAUDE_CODE_OAUTH_TOKEN=made-up", "OPENROUTER_API_KEY=made-up"}, io.Discard, false)
	t.Cleanup(h.Close)
	return h
}

// givenToken is what the run's gateway is given: no session is given a credential.
func givenToken(t *testing.T, s *Setup) string {
	t.Helper()
	token, err := s.gatewayToken(context.Background(), schema.EndpointClaude)
	if err != nil {
		t.Fatal(err)
	}
	return token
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
	t.Run("claude-code", func(t *testing.T) {
		t.Parallel()
		l := newProject(t)
		runs := filepath.Join(t.TempDir(), "runs")
		cfg := l.config(t, scriptedRole(t), claudeRole, claudeFrom(secretTool(t, runs, "echo made-up-answer")))
		r, err := Start(ctx, Options{Project: l.dir, Config: cfg, Graph: toySandbox(t), Hooks: l.hooks, Credentials: holderOf(t, cfg)})
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		if n := ran(t, runs); n != 1 || len(l.fake.Execs) != 0 {
			t.Fatalf("at the start the command ran %d times, and %d commands ran in a sandbox; want 1 and none", n, len(l.fake.Execs))
		}
		if got := givenToken(t, r.Setup); got != "made-up-answer" {
			t.Errorf("the gateway's token = %q, want the command's output", got)
		}
	})
	t.Run("a command that fails", func(t *testing.T) {
		t.Parallel()
		l := newProject(t)
		runs := filepath.Join(t.TempDir(), "runs")
		cfg := l.config(t, scriptedRole(t), "{ agent: claude-code, model: sonnet }",
			claudeFrom(secretTool(t, runs, "echo s3cret-value; exit 1")))
		r, err := Start(ctx, Options{Project: l.dir, Config: cfg, Graph: toySandbox(t), Hooks: l.hooks, Credentials: holderOf(t, cfg)})
		if err == nil {
			r.Close()
			t.Fatal("Start() = nil, want the holder's error")
		}
		want := "endpoints.claude.credential: the command sh failed: exit status 1; with no terminal, unlock the secret tool first"
		if err.Error() != want {
			t.Errorf("Start() = %q, want %q", err, want)
		}
		noRunFolder(t, l.dir)
		if len(l.fake.Ups) != 0 {
			t.Errorf("%d sandboxes came up", len(l.fake.Ups))
		}
	})
	// A caller that gives no holder gets one that reads no environment: the command of the config still runs.
	t.Run("no holder given", func(t *testing.T) {
		t.Parallel()
		l := newProject(t)
		runs := filepath.Join(t.TempDir(), "runs")
		cfg := l.config(t, scriptedRole(t), "{ agent: claude-code, model: sonnet }",
			claudeFrom(secretTool(t, runs, "echo made-up-answer")))
		s, err := Prepare(ctx, Options{Project: l.dir, Config: cfg, Graph: toySandbox(t), Hooks: l.hooks})
		if err != nil {
			t.Fatal(err)
		}
		if got := givenToken(t, s); got != "made-up-answer" || ran(t, runs) != 1 {
			t.Errorf("the session's token = %q after %d runs of the command", got, ran(t, runs))
		}
	})
}

// serverOf is an endpoint name of the operator's own that serves the model made-up, with the lines of its credential.
func serverOf(name, credential string) string {
	return "  " + name + ":\n    url: https://models.example/v1\n    paid: false\n" + credential + "    models: { made-up: { context: 32768, output: 4096 } }\n"
}

// Each session's agent is served at the step's endpoint, and the run asks for the credential of that endpoint alone.
func TestARunAsksForTheCredentialOfEachEndpoint(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"opencode", "pi"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newProject(t)
			asked, spare := filepath.Join(t.TempDir(), "asked"), filepath.Join(t.TempDir(), "spare")
			cfg := l.config(t, scriptedRole(t), "{ agent: "+name+", model: made-up }", "endpoints:\n"+
				serverOf("mine", "    credential: "+secretTool(t, asked, "echo made-up-answer")+"\n")+serverOf("other", "    credential: "+secretTool(t, spare, "echo made-up-answer")+"\n"))
			r, err := Start(ctx, Options{Project: l.dir, Config: cfg, Graph: toySandbox(t), Hooks: l.hooks, Credentials: holderOf(t, cfg), Serve: &schema.Serve{Default: []string{"mine"}}})
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			if a, b := ran(t, asked), ran(t, spare); a != 1 || b != 0 {
				t.Errorf("the command of mine ran %d times and that of other %d; want 1 and none", a, b)
			}
		})
	}
}

// A role whose variable is not set refuses the start before another role's command runs.
func TestNoCommandRunsForAStartThatAVariableRefuses(t *testing.T) {
	t.Parallel()
	l := newProject(t)
	runs := filepath.Join(t.TempDir(), "runs")
	cfg := l.config(t, "{ agent: opencode, model: made-up }", claudeRole, claudeFrom(secretTool(t, runs, "echo made-up-answer"))+
		serverOf("mine", "    credential: { env: MINE_TOKEN }\n"))
	r, err := Start(ctx, Options{Project: l.dir, Config: cfg, Graph: toySandbox(t), Hooks: l.hooks, Credentials: holderOf(t, cfg)})
	if err == nil {
		r.Close()
	}
	if !errors.Is(err, credentials.ErrNotSet) || !strings.HasPrefix(err.Error(), "endpoints.mine.credential: ") {
		t.Errorf("Start() = %v, want the refusal of mine", err)
	}
	if n := ran(t, runs); n != 0 {
		t.Errorf("claude's command ran %d times", n)
	}
	noRunFolder(t, l.dir)
}

func TestAScriptedRunAsksForNone(t *testing.T) {
	t.Parallel()
	l := newProject(t)
	runs := filepath.Join(t.TempDir(), "runs")
	// A role the graph does not use asks for nothing either.
	cfg := l.config(t, scriptedRole(t), scriptedRole(t)+"\n  spare: "+claudeRole, claudeFrom(secretTool(t, runs, "exit 1")))
	r, err := Start(ctx, Options{Project: l.dir, Config: cfg, Graph: toySandbox(t), Hooks: l.hooks, Credentials: holderOf(t, cfg)})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if n := ran(t, runs); n != 0 {
		t.Errorf("a command ran %d times", n)
	}
}

func TestResumeUsesTheSourceOfTheConfigAsItIs(t *testing.T) {
	t.Parallel()
	l := newProject(t)
	const role, env = "{ agent: claude-code, model: sonnet }", "CLAUDE_CODE_OAUTH_TOKEN=made-up-variable"
	cfg := l.config(t, scriptedRole(t), role, "")
	plain, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	// configure writes the run's own config again, with other endpoints, or with those it had.
	configure := func(endpoints string) {
		t.Helper()
		body := strings.Replace(string(plain), withEndpoints(""), withEndpoints(endpoints), 1)
		if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	token := func(r *Run) string { return givenToken(t, r.Setup) }

	r, err := Start(ctx, Options{Project: l.dir, Config: cfg, Graph: toySandbox(t), Hooks: l.hooks, Credentials: holderOf(t, cfg, env)})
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
	configure(claudeFrom(secretTool(t, runs, "echo made-up-command")))
	r, err = OpenWith(ctx, l.dir, id, "", l.hooks, WithCredentials(holderOf(t, cfg, env)))
	if err != nil {
		t.Fatal(err)
	}
	if got := token(r); got != "made-up-command" || ran(t, runs) != 1 {
		t.Errorf("with a command in the config the token = %q after %d runs of it, want the command's", got, ran(t, runs))
	}
	r.Close()

	// The reverse: the command is gone, and the environment is read again.
	configure("")
	r, err = OpenWith(ctx, l.dir, id, "", l.hooks, WithCredentials(holderOf(t, cfg, env)))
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
	configure(claudeFrom(secretTool(t, failing, "exit 1")))
	before, err := os.ReadFile(filepath.Join(Dir(l.dir, id), "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenWith(ctx, l.dir, id, "", l.hooks, WithCredentials(holderOf(t, cfg, env))); err == nil || !strings.HasPrefix(err.Error(), "endpoints.claude.credential: the command sh failed") {
		t.Errorf("OpenWith() = %v, want the holder's error", err)
	}
	if after, err := os.ReadFile(filepath.Join(Dir(l.dir, id), "run.json")); err != nil || string(after) != string(before) {
		t.Errorf("the refused resume changed run.json: %v", err)
	}
	asked := ran(t, failing)
	r, err = OpenForExport(ctx, l.dir, id, l.hooks)
	if err != nil {
		t.Fatalf("OpenForExport() = %v; an export needs no credential", err)
	}
	r.State.Status = StatusDone
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	r.Close()
	r, err = OpenWith(ctx, l.dir, id, "", l.hooks, WithCredentials(holderOf(t, cfg, env)))
	if err != nil {
		t.Fatalf("OpenWith() of a done run = %v; it needs no credential", err)
	}
	r.Close()
	if n := ran(t, failing); n != asked {
		t.Errorf("an export or a done run ran the command %d times", n-asked)
	}
}
