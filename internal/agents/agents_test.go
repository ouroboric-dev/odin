package agents

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gleipnir/claudecode"
	"github.com/ouroboric-dev/gleipnir/opencode"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/credentials"
)

// effortOf builds the adapter of role and reads the reasoning effort that its session config names for the model.
// ok is false when the config names none.
func effortOf(t *testing.T, role schema.Role) (effort string, ok bool) {
	t.Helper()
	a, err := New(role, t.TempDir(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	oc, isOpenCode := a.(*opencode.Agent)
	if !isOpenCode {
		t.Fatalf("New(%s) is %T, want the OpenCode adapter", role.Agent, a)
	}
	conf, err := oc.ConfigJSON(gungnir.Task{})
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Provider map[string]struct {
			Models map[string]struct {
				Options struct {
					Reasoning map[string]string `json:"reasoning"`
				} `json:"options"`
			} `json:"models"`
		} `json:"provider"`
	}
	if err := json.Unmarshal([]byte(conf), &c); err != nil {
		t.Fatal(err)
	}
	r := c.Provider["openrouter"].Models[role.Model[len("openrouter/"):]].Options.Reasoning
	effort, ok = r["effort"]
	return effort, ok
}

func TestARoleReasoningReachesTheOpenCodeConfig(t *testing.T) {
	for _, v := range []string{"low", "medium", "high"} {
		if got, ok := effortOf(t, schema.Role{Agent: "opencode", Model: "openrouter/x/y", Reasoning: v}); !ok || got != v {
			t.Errorf("reasoning: %s gave effort %q (named: %v)", v, got, ok)
		}
	}
	if got, ok := effortOf(t, schema.Role{Agent: "opencode", Model: "openrouter/x/y", Reasoning: "off"}); ok {
		t.Errorf("reasoning: off named effort %q, want none", got)
	}
}

func TestARoleWithoutReasoningGetsHighEffort(t *testing.T) {
	if got, ok := effortOf(t, schema.Role{Agent: "opencode", Model: "openrouter/x/y"}); !ok || got != "high" {
		t.Errorf("an unset reasoning gave effort %q (named: %v), want high", got, ok)
	}
}

func TestOtherAdaptersIgnoreReasoning(t *testing.T) {
	a, err := New(schema.Role{Agent: "claude-code", Model: "sonnet", Reasoning: "low"}, t.TempDir(), Options{})
	if err != nil || a.Name() != "claude-code" {
		t.Errorf("a claude-code role with reasoning: %v, %v", a, err)
	}
	b, err := New(schema.Role{Agent: "claude-code", Model: "sonnet"}, t.TempDir(), Options{})
	// Each adapter reads through a function, and no two functions are equal to DeepEqual.
	for _, x := range []gungnir.Agent{a, b} {
		if c, ok := x.(*claudecode.Agent); ok {
			c.Getenv = nil
		}
	}
	if err != nil || b.Name() != a.Name() || !reflect.DeepEqual(a, b) {
		t.Errorf("the setting changed the adapter: %v vs %v (%v)", a, b, err)
	}
}

func TestNewBuildsEachAdapterAndRefusesWhatItCannotTighten(t *testing.T) {
	for agent, model := range map[string]string{"claude-code": "sonnet", "opencode": "openrouter/deepseek/deepseek-v4-flash"} {
		a, err := New(schema.Role{Agent: agent, Model: model}, t.TempDir(), Options{Privacy: "strict"})
		if err != nil || a.Name() != agent {
			t.Errorf("New(%s) = %v, %v", agent, a, err)
		}
	}
	if _, err := New(schema.Role{Agent: "opencode", Model: "anthropic/claude"}, t.TempDir(), Options{Privacy: "strict"}); err == nil {
		t.Error("privacy: strict on a model the adapter can't tighten was accepted")
	}
	if _, err := New(schema.Role{Agent: "codex", Model: "x"}, t.TempDir(), Options{}); err == nil {
		t.Error("an unknown agent was accepted")
	}
	a, err := New(schema.Role{Agent: "opencode", Model: "openrouter/x/y", Price: &schema.Price{Input: 1, Output: 2}}, t.TempDir(), Options{})
	if err != nil || a == nil {
		t.Errorf("a priced role: %v", err)
	}
}

func TestHostsAreWhatTheModelAPIsNeed(t *testing.T) {
	if len(Hosts("claude-code", "sonnet")) != 0 || // it reaches the run's gateway, and no host
		!slices.Equal(Hosts("opencode", "openrouter/x/y"), []string{"openrouter.ai"}) || Hosts("scripted", "") != nil {
		t.Errorf("hosts = %v %v %v", Hosts("claude-code", "sonnet"), Hosts("opencode", "openrouter/x/y"), Hosts("scripted", ""))
	}
}

// inactivityOf builds the adapter of role and reads the inactivity time it will use. The adapter keeps it in
// an unexported field, and reflect may read an unexported number, so this reads the field without a hook in gleipnir.
func inactivityOf(t *testing.T, role schema.Role) time.Duration {
	t.Helper()
	a, err := New(role, t.TempDir(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	oc, ok := a.(*opencode.Agent)
	if !ok {
		t.Fatalf("New(%s) is %T, want the OpenCode adapter", role.Agent, a)
	}
	p := reflect.ValueOf(oc).Elem().FieldByName("cfg").FieldByName("Inactivity")
	if p.IsNil() {
		return opencode.DefaultInactivity
	}
	return time.Duration(p.Elem().Int())
}

func TestARoleInactivityReachesTheOpenCodeConfig(t *testing.T) {
	t.Parallel()
	role := schema.Role{Agent: "opencode", Model: "openrouter/x/y", Inactivity: "45s"}
	if got := inactivityOf(t, role); got != 45*time.Second {
		t.Errorf("inactivity = %v, want 45s", got)
	}
}

func TestARoleWithoutInactivityKeepsTheAdapterDefault(t *testing.T) {
	t.Parallel()
	role := schema.Role{Agent: "opencode", Model: "openrouter/x/y"}
	if got := inactivityOf(t, role); got != opencode.DefaultInactivity {
		t.Errorf("inactivity = %v, want the default %v", got, opencode.DefaultInactivity)
	}
}

// The adapter New builds says what ygg doctor says from factory.yaml (engine.ReadsImages): an opencode role reads
// images when it sets images: true. Before this, New dropped the field, doctor passed the run, and the review of the
// first task with screens failed with "its adapter reads no images" (a paid rebuild, 2026-12-09, at task 15 of 27).
func TestARoleImagesReachTheOpenCodeAdapter(t *testing.T) {
	t.Parallel()
	for _, images := range []bool{true, false} {
		role := schema.Role{Agent: "opencode", Model: "openrouter/x/y", Images: images}
		a, err := New(role, t.TempDir(), Options{})
		if err != nil {
			t.Fatal(err)
		}
		r, ok := a.(gungnir.ImageReader)
		if !ok {
			t.Fatalf("New(opencode) is %T, which is not a gungnir.ImageReader", a)
		}
		if got := r.ReadsImages(); got != images {
			t.Errorf("images: %v gives an adapter that reads images = %v", images, got)
		}
	}
}

func TestARoleInactivityOutOfRangeIsRefused(t *testing.T) {
	t.Parallel()
	for _, v := range []string{"10s", "2h", "0s", "soon"} {
		role := schema.Role{Agent: "opencode", Model: "openrouter/x/y", Inactivity: v}
		_, err := New(role, t.TempDir(), Options{})
		if err == nil || !strings.Contains(err.Error(), "inactivity") {
			t.Errorf("inactivity %q: err = %v, want a refusal that names inactivity", v, err)
		}
	}
}

func TestAScriptedRoleTakesItsScriptFromOptions(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "replay.yaml"), []byte("steps: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, err := New(schema.Role{Agent: "scripted", Model: "none", Options: map[string]any{"script": "replay.yaml"}}, dir, Options{})
	if err != nil || a == nil || a.Name() != "scripted" {
		t.Fatalf("New with options.script relative to the config folder = %v, %v", a, err)
	}
	if _, err := New(schema.Role{Agent: "scripted", Model: "none"}, dir, Options{}); err == nil {
		t.Error("a scripted role with no options.script was accepted")
	}
}

// recording is a sandbox runner that keeps the environment of the command it is asked to run, and runs nothing.
type recording struct{ env map[string]string }

func (r *recording) Run(_ context.Context, c gungnir.Cmd) (gungnir.ExecResult, error) {
	r.env = c.Env
	return gungnir.ExecResult{ExitCode: 1}, nil
}

// sessionEnv runs one session of the adapter that New makes of role, and returns its command's environment.
func sessionEnv(t *testing.T, role schema.Role, o Options) (map[string]string, error) {
	t.Helper()
	a, err := New(role, t.TempDir(), o)
	if err != nil {
		t.Fatal(err)
	}
	rec := &recording{}
	_, err = a.Run(context.Background(), gungnir.Task{Role: "implementer", Node: "build", Attempt: 1, Prompt: "made-up",
		Workdir: t.TempDir(), TranscriptDir: t.TempDir(), Sandbox: rec})
	return rec.env, err
}

var credentialRoles = []struct {
	role     schema.Role
	variable string
	value    string
}{
	{schema.Role{Agent: "opencode", Model: "openrouter/x/y"}, "OPENROUTER_API_KEY", "made-up-openrouter"},
	{schema.Role{Agent: "pi", Model: "openrouter/x/y"}, "OPENROUTER_API_KEY", "made-up-openrouter"},
}

func TestNewGivesTheAdapterTheHoldersCredential(t *testing.T) {
	t.Parallel()
	command := func(value string) schema.CredentialSource {
		return schema.CredentialSource{Command: []string{"sh", "-c", "echo " + value}}
	}
	f := &schema.Factory{Credentials: map[string]schema.CredentialSource{
		schema.CredentialClaude:     command("made-up-claude"),
		schema.CredentialOpenRouter: command("made-up-openrouter"),
	}}
	h := credentials.New(f, []string{"PATH=/usr/bin:/bin"}, io.Discard, false)
	t.Cleanup(h.Close)
	for _, name := range []string{schema.CredentialClaude, schema.CredentialOpenRouter} {
		if _, err := h.Get(context.Background(), name); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range credentialRoles {
		env, _ := sessionEnv(t, c.role, Options{Getenv: h.Getenv}) // the session fails: the runner runs nothing
		if got := env[c.variable]; got != c.value {
			t.Errorf("%s: the session command's %s = %q, want the command's output", c.role.Agent, c.variable, got)
		}
	}
}

// Claude Code's token is for the run's gateway: a session takes the gateway's placeholder, whatever Getenv holds.
func TestAClaudeSessionTakesThePlaceholderAndNoToken(t *testing.T) {
	t.Parallel()
	a, err := New(schema.Role{Agent: "claude-code", Model: "sonnet"}, t.TempDir(), Options{Getenv: func(string) string { return "made-up-token" }})
	if err != nil {
		t.Fatal(err)
	}
	rec := &recording{}
	_, _ = a.Run(context.Background(), gungnir.Task{Role: "implementer", Node: "build", Attempt: 1, Prompt: "made-up", Workdir: t.TempDir(),
		TranscriptDir: t.TempDir(), Sandbox: rec, Gateway: &gungnir.SessionGateway{URL: "http://ygg-gateway:8443", Placeholder: "made-up-placeholder"}})
	if rec.env["CLAUDE_CODE_OAUTH_TOKEN"] != "made-up-placeholder" || rec.env["ANTHROPIC_BASE_URL"] != "http://ygg-gateway:8443" {
		t.Errorf("the session command's environment %v", rec.env)
	}
}

// serial: it sets the process environment
func TestNewWithNoGetenvReadsNothing(t *testing.T) {
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "made-up-process")
	t.Setenv("OPENROUTER_API_KEY", "made-up-process")
	for _, c := range credentialRoles {
		env, err := sessionEnv(t, c.role, Options{})
		if env != nil || err == nil || !strings.Contains(err.Error(), c.variable+" is not set") {
			t.Errorf("%s with no Getenv: env set: %t, err = %v; want %s not set", c.role.Agent, env != nil, err, c.variable)
		}
	}
}
