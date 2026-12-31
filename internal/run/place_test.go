package run

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir/agent"
	"github.com/ouroboric-dev/gungnir/schema"
)

// placeConfig is a config with two servers of the operator's own, home and rack, beside claude and openrouter. glimmer
// is served by three of them, with other facts at each; qwen by home alone.
func placeConfig(t *testing.T, more string) *schema.Factory {
	t.Helper()
	f, err := schema.ParseFactory("factory.yaml", []byte(`endpoints:
  claude: {}
  openrouter:
    models:
      glimmer: { as: z/glimmer, context: 200000, output: 65536, efforts: [low, medium, high], price: { input: 1, output: 2 } }
      router: { as: openrouter/auto, context: 1000, output: 100, price: { input: 1, output: 2 } }
      online: { as: "z/glimmer:online", context: 1000, output: 100, price: { input: 1, output: 2 } }
  home:
    url: http://127.0.0.1:8080/v1
    paid: false
    inactivity: 20m
    models:
      glimmer: { as: glimmer-q8, context: 32768, output: 8192, images: true, efforts: [low] }
      qwen: { context: 65536, output: 4096 }
      preset: { as: "@preset/mine", context: 1000, output: 100 }
      sonnet: { context: 1000, output: 100 }
  rack:
    url: https://models.example/v1
    paid: false
    models:
      glimmer: { context: 16384, output: 2048 }
sandbox: { engine: 'unix:///tmp/none.sock' }
budget:
  per_run: { tokens: 1, turns: 1, usd: 1 }
  per_day: { tokens: 1, turns: 1, usd: 1 }
`+more), adapters.All)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// step is a step of the graph with its choice, as choose gives it.
func step(name, agent, model, reasoning string) Step {
	return Step{Name: name, Role: name, Choice: schema.Choice{Agent: agent, Model: model, Reasoning: reasoning}}
}

func TestWhereAStepIsServed(t *testing.T) {
	t.Parallel()
	f := placeConfig(t, "")
	standing := placeConfig(t, "serve: { default: [rack] }\n")
	atHome := agent.Place{Kind: agent.OwnEndpoint, Model: "glimmer-q8", Context: 32768, Output: 8192, Images: true, Efforts: []string{"low"}, Effort: "low"}
	atRack := agent.Place{Kind: agent.OwnEndpoint, Model: "glimmer", Context: 16384, Output: 2048}
	atRouter := agent.Place{Kind: schema.EndpointOpenRouter, Model: "z/glimmer", Context: 200000, Output: 65536, Efforts: []string{"low", "medium", "high"}, Effort: "high"}
	atClaude := agent.Place{Kind: schema.EndpointClaude, Model: "opus"}
	glimmer := step("build", "opencode", "glimmer", "")
	for name, c := range map[string]struct {
		f     *schema.Factory
		serve *schema.Serve
		step  Step
		at    string
		place agent.Place
	}{
		"the first of default":                     {f, &schema.Serve{Default: []string{"home", "openrouter"}}, glimmer, "home", atHome},
		"the first that serves it":                 {f, &schema.Serve{Default: []string{"claude", "openrouter", "home"}}, glimmer, "openrouter", atRouter},
		"the step's entry goes before default":     {f, &schema.Serve{Default: []string{"home"}, Steps: map[string]string{"build": "openrouter"}}, glimmer, "openrouter", atRouter},
		"the operator's standing choice":           {standing, nil, glimmer, "rack", atRack},
		"a given choice takes its place whole":     {standing, &schema.Serve{Default: []string{"home"}}, glimmer, "home", atHome},
		"no choice, and one endpoint serves it":    {f, nil, step("build", "pi", "qwen", ""), "home", agent.Place{Kind: agent.OwnEndpoint, Model: "qwen", Context: 65536, Output: 4096}},
		"claude serves its own protocol alone":     {f, nil, step("build", "claude-code", "opus", "high"), "claude", atClaude},
		"an effort that the model lists none for":  {f, &schema.Serve{Default: []string{"rack"}}, step("build", "opencode", "glimmer", "high"), "rack", atRack},
		"a scripted step has no place, needs none": {f, &schema.Serve{Default: []string{"home"}}, step("build", "scripted", "none", ""), "", agent.Place{}},
	} {
		steps := []Step{c.step}
		if err := place(c.f, "factory.yaml", "flow/site", c.serve, nil, steps); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got := steps[0]; got.Endpoint != c.at || !samePlace(got.Place, c.place) {
			t.Errorf("%s: at %q, %+v; want %q, %+v", name, got.Endpoint, got.Place, c.at, c.place)
		}
	}

	// The endpoint's time of silence goes before the role's.
	steps := []Step{glimmer, step("look", "opencode", "glimmer", "")}
	f.Roles = map[string]schema.Role{"build": {Inactivity: "2m"}, "look": {Inactivity: "2m"}}
	if err := place(f, "factory.yaml", "flow/site", &schema.Serve{Default: []string{"home"}, Steps: map[string]string{"look": "rack"}}, nil, steps); err != nil {
		t.Fatal(err)
	}
	if a, b := steps[0].settings(f).Inactivity, steps[1].settings(f).Inactivity; a != "20m" || b != "2m" {
		t.Errorf("the inactivity is %q at home and %q at rack, want 20m and 2m", a, b)
	}

	// All steps without a place are in one message, each with its model and what to add.
	two := []Step{glimmer, step("review", "pi", "missing", ""), step("look", "claude-code", "gpt", ""), step("read", "opencode", "qwen", ""), step("done", "scripted", "none", "")}
	for name, c := range map[string]struct {
		serve *schema.Serve
		steps []Step
		want  []string
		never string
	}{
		"nobody chose": {nil, two, []string{"flow/site",
			"build: opencode with glimmer. home, openrouter and rack serve it, and nothing says which one does",
			"review: pi with missing. No endpoint of factory.yaml serves it: add missing, with its context and its output, and its price where the endpoint is paid, under endpoints.<name>.models",
			"look: claude-code with gpt.", "sonnet"}, "read:"},
		"the choice serves some": {&schema.Serve{Default: []string{"rack", "claude"}, Steps: map[string]string{"build": "claude"}}, two, []string{
			"build: opencode with glimmer. The run file has claude for this step, which does not serve it. home, openrouter and rack do",
			"read: opencode with qwen. home serves it, and the choice of this run, rack and claude, does not name it"}, "done:"},
		"a step that the graph lacks":      {&schema.Serve{Default: []string{"home"}, Steps: map[string]string{"Biuld": "home"}}, []Step{glimmer}, []string{`"Biuld"`, "flow/site", "build"}, ""},
		"an entry for a scripted step":     {&schema.Serve{Default: []string{"home"}, Steps: map[string]string{"done": "home"}}, two, []string{"steps.done", "scripted", "asks no model"}, ""},
		"a model that the router picks":    {&schema.Serve{Default: []string{"openrouter"}}, []Step{step("build", "pi", "router", "")}, []string{"build", "endpoints.openrouter.models.router.as"}, ""},
		"a name that searches the web":     {nil, []Step{step("build", "pi", "online", "")}, []string{"endpoints.openrouter.models.online.as", ":online"}, ""},
		"settings that are kept elsewhere": {nil, []Step{step("build", "pi", "preset", "")}, []string{"endpoints.home.models.preset.as", "@preset/"}, ""},
	} {
		err := place(f, "factory.yaml", "flow/site", c.serve, nil, append([]Step(nil), c.steps...))
		for _, w := range c.want {
			if err == nil || !strings.Contains(err.Error(), w) {
				t.Errorf("%s: place() = %v\nwant %q in it", name, err, w)
			}
		}
		if c.never != "" && err != nil && strings.Contains(err.Error(), c.never) {
			t.Errorf("%s: place() = %v\nwant no %q in it", name, err, c.never)
		}
	}

	// A strict run needs the operator's word for a server of their own that a step uses, and for no other.
	f.Privacy = "strict"
	if err := place(f, "factory.yaml", "flow/site", &schema.Serve{Default: []string{"home"}}, nil, []Step{glimmer}); err == nil || !strings.Contains(err.Error(), "endpoints.home: privacy is strict") {
		t.Errorf("a strict run at home: %v", err)
	}
	if err := place(f, "factory.yaml", "flow/site", &schema.Serve{Default: []string{"openrouter", "home"}}, nil, []Step{glimmer}); err != nil {
		t.Errorf("a strict run at openrouter: %v", err)
	}
}

// A name that has the endpoint pick the model, or search the web, is refused before a run, by the rule of the gateway,
// which would refuse the first request (rulings 62 and 62b). A leading ~ marks a name that moves, and is dropped first.
func TestANameThatLetsTheEndpointChooseIsRefused(t *testing.T) {
	t.Parallel()
	for as, refused := range map[string][]string{
		"auto": {"own", "openrouter"}, "OpenRouter/Auto": {"own", "openrouter"}, "~openai/gpt-latest": nil, "~openrouter/auto": {"own", "openrouter"}, "~auto": {"own", "openrouter"}, "~openrouter/fusion": {"openrouter"},
		"openrouter/fusion": {"openrouter"}, "x:online": {"own", "openrouter"}, "x:online:free": {"own", "openrouter"},
		"x@preset/mine": {"own", "openrouter"}, "x:onlinefoo": nil, "z/automatic": nil,
	} {
		for _, kind := range []string{agent.OwnEndpoint, schema.EndpointOpenRouter} {
			err := CheckSentName(kind, as)
			if want := slices.Contains(refused, kind); (err != nil) != want || want && strings.Contains(err.Error(), strconv.Quote(as)) {
				t.Errorf("%s at %s: %v, want a refusal: %v", as, kind, err, want)
			}
		}
	}
}

// A name that is too long for the gateway is refused before a run, by the key of the config (ruling 73).
func TestANameThatIsTooLongIsRefused(t *testing.T) {
	t.Parallel()
	f := placeConfig(t, "")
	for as, ok := range map[string]bool{strings.Repeat("n", 200): true, strings.Repeat("n", 201): false, strings.Repeat("\u00e9", 101): false} {
		f.Endpoints["home"].Models["glimmer"] = schema.EndpointModel{As: as}
		err := place(f, "factory.yaml", "flow/site", &schema.Serve{Default: []string{"home"}}, nil, []Step{step("build", "pi", "glimmer", "")})
		if ok != (err == nil) || !ok && (!strings.Contains(err.Error(), "endpoints.home.models.glimmer.as: the name has 20") || strings.Contains(err.Error(), as)) {
			t.Errorf("a name of %d bytes: %v", len(as), err)
		}
	}
}

func samePlace(a, b agent.Place) bool {
	x, y := strings.Join(a.Efforts, ","), strings.Join(b.Efforts, ",")
	return x == y && a.Kind == b.Kind && a.Model == b.Model && a.Context == b.Context && a.Output == b.Output && a.Images == b.Images && a.Effort == b.Effort
}

// The first endpoint of default that serves the model is the place. One that then cannot give what the step asks for
// refuses the run: the next one may be in the cloud.
func TestNoSecondEndpointIsTried(t *testing.T) {
	t.Parallel()
	f := placeConfig(t, "")
	steps := []Step{step("build", "opencode", "glimmer", "high")}
	err := place(f, "factory.yaml", "flow/site", &schema.Serve{Default: []string{"home", "openrouter"}}, nil, steps)
	if err == nil {
		t.Fatalf("the step went to %s", steps[0].Endpoint)
	}
	for _, want := range []string{"build", "glimmer", "home", `"high"`, "low", "change roles.build.reasoning in factory.yaml"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("place() = %v, want %q in it", err, want)
		}
	}
	// openrouter would have taken the effort.
	if err := place(f, "factory.yaml", "flow/site", &schema.Serve{Default: []string{"openrouter"}}, nil, steps); err != nil {
		t.Errorf("at openrouter: %v", err)
	}
	// Claude Code goes to no server of the operator's own, though one lists a model by the name it asks for.
	if at := []Step{step("build", "claude-code", "sonnet", "")}; place(f, "factory.yaml", "flow/site", &schema.Serve{Default: []string{"home"}}, nil, at) == nil {
		t.Errorf("claude-code went to %s", at[0].Endpoint)
	}
	// Nor is another one tried when the named one does not serve the model at all.
	if err := place(f, "factory.yaml", "flow/site", &schema.Serve{Default: []string{"rack"}}, nil, []Step{step("read", "opencode", "qwen", "")}); err == nil {
		t.Error("a step went to an endpoint that its choice does not name")
	}
}

// As soon as the run has a choice of any kind, an endpoint that it does not name is never used, in silence least of
// all: a step that no entry and no default reaches is refused by name, with what to write.
func TestAnEndpointThatTheChoiceDoesNotNameIsNeverUsed(t *testing.T) {
	t.Parallel()
	build, read := step("build", "opencode", "glimmer", ""), step("read", "opencode", "qwen", "") // home alone serves qwen
	for name, c := range map[string]struct {
		config string
		serve  *schema.Serve
		want   []string
	}{
		"entries alone":                      {"", &schema.Serve{Steps: map[string]string{"build": "rack"}}, []string{"read: home under steps", "default: [home]"}},
		"entries alone over a standing word": {"serve: { default: [home] }\n", &schema.Serve{Steps: map[string]string{"build": "rack"}}, []string{"read: home under steps", "default: [home]"}},
		"the config's own word":              {"serve: { default: [rack] }\n", nil, []string{"the choice of this run, rack, does not name it", "add home to default"}},
		"names":                              {"", &schema.Serve{Default: []string{"rack", "openrouter"}}, []string{"the choice of this run, rack and openrouter, does not name it", "add home to default"}},
	} {
		steps := []Step{build, read}
		err := place(placeConfig(t, c.config), "factory.yaml", "flow/site", c.serve, nil, steps)
		if err == nil {
			t.Errorf("%s: the step read went to %q", name, steps[1].Endpoint)
			continue
		}
		for _, w := range append(c.want, "read: opencode with qwen. home serves it") {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%s: place() = %v\nwant %q in it", name, err, w)
			}
		}
		if strings.Contains(err.Error(), "build: ") {
			t.Errorf("%s: a step with a place is refused too: %v", name, err)
		}
	}
}

// A refusal names what chose the value, so that the line it sends to is the one that helps.
func TestARefusalNamesWhatChose(t *testing.T) {
	t.Parallel()
	f := placeConfig(t, "")
	for want, st := range map[string]Step{
		"change roles.build.model in factory.yaml":                                                        {},
		"change replace.flow/site.build.model in factory.yaml":                                            {Replaced: true, Graph: "flow/parts"},
		"the graph flow/parts chose it: put another choice under replace.flow/site.build in factory.yaml": {Graph: "flow/parts"},
	} {
		for _, c := range []schema.Choice{{Agent: "claude-code", Model: "gpt"}, {Agent: "opencode", Model: "missing"}} {
			st.Name, st.Role, st.Choice = "build", "build", c
			for name, err := range map[string]error{"place": place(f, "factory.yaml", "flow/site", nil, nil, []Step{st}), "the graph editor": checkServed(f, "factory.yaml", "flow/site", []Step{st})} {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("%s says of %s: %v\nwant %q in it", name, c.Model, err, want)
				}
			}
		}
	}
}
