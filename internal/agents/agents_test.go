package agents

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gleipnir/opencode"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/agent"
	"github.com/ouroboric-dev/gungnir/schema"
)

var (
	atClaude     = agent.Place{Kind: schema.EndpointClaude, Model: "sonnet"}
	atOpenRouter = agent.Place{Kind: schema.EndpointOpenRouter, Model: "x/y", Context: 32768, Output: 4096,
		Efforts: []string{"low", "high"}, Effort: "high"}
	gateway = &gungnir.SessionGateway{URL: "http://ygg-gateway:8443", Placeholder: "made-up-placeholder"}
)

// openCode makes the OpenCode adapter for place.
func openCode(t *testing.T, s agent.Settings, place agent.Place) *opencode.Agent {
	t.Helper()
	a, err := New("opencode", s, place, Options{ConfigDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	oc, ok := a.(*opencode.Agent)
	if !ok {
		t.Fatalf("New(opencode) is %T, want the OpenCode adapter", a)
	}
	return oc
}

func TestThePlacesEffortReachesTheOpenCodeConfig(t *testing.T) {
	t.Parallel()
	for _, v := range []string{"low", "high"} {
		place := atOpenRouter
		place.Effort = v
		conf, err := openCode(t, agent.Settings{}, place).ConfigJSON(gungnir.Task{Gateway: gateway})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(conf, `"effort":"`+v+`"`) {
			t.Errorf("the config names no effort %s:\n%s", v, conf)
		}
	}
}

func TestNewBuildsEachAdapterAndRefusesWhatItCannotMake(t *testing.T) {
	t.Parallel()
	for name, place := range map[string]agent.Place{"claude-code": atClaude, "opencode": atOpenRouter, "pi": atOpenRouter} {
		for _, privacy := range []string{"", "standard", "strict"} {
			a, err := New(name, agent.Settings{}, place, Options{Privacy: privacy})
			if err != nil || a.Name() != name {
				t.Errorf("New(%s, %q) = %v, %v", name, privacy, a, err)
			}
		}
	}
	if _, err := New("codex", agent.Settings{}, atOpenRouter, Options{}); err == nil {
		t.Error("an unknown agent was accepted")
	}
	if _, err := New("opencode", agent.Settings{}, agent.Place{}, Options{}); err == nil {
		t.Error("an adapter that needs a place was made without one")
	}
}

// The adapter keeps its inactivity time in an unexported field, and reflect may read an unexported number, so this
// reads the field without a hook in gleipnir.
func TestTheInactivityReachesTheOpenCodeAdapter(t *testing.T) {
	t.Parallel()
	of := func(set string) reflect.Value {
		return reflect.ValueOf(openCode(t, agent.Settings{Inactivity: set}, atOpenRouter)).Elem().FieldByName("cfg").FieldByName("Inactivity")
	}
	if p := of("45s"); p.IsNil() || time.Duration(p.Elem().Int()) != 45*time.Second {
		t.Errorf("inactivity = %v, want 45s", p)
	}
	if p := of(""); !p.IsNil() {
		t.Errorf("no inactivity gave %v, want the adapter's own", p.Elem())
	}
	for _, v := range []string{"10s", "2h", "0s", "soon"} {
		_, err := New("opencode", agent.Settings{Inactivity: v}, atOpenRouter, Options{})
		if err == nil || !strings.Contains(err.Error(), "inactivity") {
			t.Errorf("inactivity %q: err = %v, want a refusal that names inactivity", v, err)
		}
	}
}

// The adapter New builds says what ygg doctor says from the config (engine.ReadsImages). Before this, New dropped the
// setting, doctor passed the run, and the review of the first task with screens failed with "its adapter reads no
// images" (a paid rebuild, 2026-12-09, at task 15 of 27).
func TestThePlacesImagesReachTheOpenCodeAdapter(t *testing.T) {
	t.Parallel()
	for _, images := range []bool{true, false} {
		place := atOpenRouter
		place.Images = images
		if got := gungnir.ImageReader(openCode(t, agent.Settings{}, place)).ReadsImages(); got != images {
			t.Errorf("images: %v gives an adapter that reads images = %v", images, got)
		}
	}
}

func TestAScriptedRoleTakesItsScriptFromOptions(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "replay.yaml"), []byte("steps: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := New("scripted", agent.Settings{Options: map[string]any{"script": "replay.yaml"}}, agent.Place{}, Options{ConfigDir: dir})
	if err != nil || a == nil || a.Name() != "scripted" {
		t.Fatalf("New with options.script relative to the config folder = %v, %v", a, err)
	}
	if _, err := New("scripted", agent.Settings{}, agent.Place{}, Options{ConfigDir: dir}); err == nil {
		t.Error("a scripted role with no options.script was accepted")
	}
}

func TestPlaceOf(t *testing.T) {
	t.Parallel()
	with := &schema.Factory{Endpoints: map[string]schema.Endpoint{schema.EndpointClaude: {}, schema.EndpointOpenRouter: {}}}
	for _, c := range []struct {
		agent string
		f     *schema.Factory
		want  agent.Place
		err   string // "" when the role is served, or needs no endpoint
	}{
		{"claude-code", with, atClaude, ""},
		{"scripted", &schema.Factory{}, agent.Place{}, ""},
		{"claude-code", &schema.Factory{}, agent.Place{}, "claude-code is served at the endpoint claude, which the config does not have; add to it:\nendpoints:\n  claude: {}"},
		{"opencode", with, agent.Place{}, "this build of ygg has no endpoint for opencode: use claude-code"},
		{"pi", with, agent.Place{}, "this build of ygg has no endpoint for pi: use claude-code"},
	} {
		got, err := PlaceOf(schema.Choice{Agent: c.agent, Model: "sonnet", Reasoning: "low"}, c.f) // claude lists no efforts, so none is sent
		if !reflect.DeepEqual(got, c.want) || (err == nil) != (c.err == "") || err != nil && err.Error() != c.err {
			t.Errorf("PlaceOf(%s) = %+v, %v, want %+v, %q", c.agent, got, err, c.want, c.err)
		}
	}
}

// recording is a sandbox runner that keeps what the commands it is asked to run are given, and runs nothing.
type recording struct{ given []string }

func (r *recording) Run(_ context.Context, c gungnir.Cmd) (gungnir.ExecResult, error) {
	r.given = append(slices.Clone(c.Argv), slices.Collect(maps.Values(c.Env))...)
	return gungnir.ExecResult{ExitCode: 1}, nil
}

// No session is given a credential, wherever ygg has it: each reaches its endpoint through the run's gateway with the
// gateway's placeholder.
//
// serial: it sets the process environment.
func TestNoAdapterIsGivenACredential(t *testing.T) {
	const planted = "made-up-credential"
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", planted)
	t.Setenv("OPENROUTER_API_KEY", planted)
	t.Setenv("MINE_KEY", planted) // the variable of an own endpoint, which no list of the adapters knows
	given := func(name string, place agent.Place, gw *gungnir.SessionGateway) []string {
		a, err := New(name, agent.Settings{}, place, Options{ConfigDir: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		rec := &recording{}
		// The session fails: the runner runs nothing.
		_, _ = a.Run(context.Background(), gungnir.Task{Role: "implementer", Node: "build", Attempt: 1, Prompt: "made-up",
			Model: place.Model, Workdir: t.TempDir(), TranscriptDir: t.TempDir(), Sandbox: rec, Gateway: gw,
			EnvAllowlist: []string{"MINE_KEY"}})
		return rec.given
	}
	holds := func(given []string, what string) bool {
		return slices.ContainsFunc(given, func(s string) bool { return strings.Contains(s, what) })
	}
	for name, place := range map[string]agent.Place{"claude-code": atClaude, "opencode": atOpenRouter, "pi": atOpenRouter} {
		if got := given(name, place, gateway); !holds(got, gateway.Placeholder) || holds(got, planted) {
			t.Errorf("%s: the placeholder is given: %t, the credential: %t; want the placeholder alone",
				name, holds(got, gateway.Placeholder), holds(got, planted))
		}
		// The look finds the credential where it stands: here in the place of the placeholder.
		if got := given(name, place, &gungnir.SessionGateway{URL: gateway.URL, Placeholder: planted}); !holds(got, planted) {
			t.Errorf("%s: the look does not find a planted credential", name)
		}
	}
}
