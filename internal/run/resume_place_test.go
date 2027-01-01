package run

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/gatewayfake"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// twoRacks is a config whose step design is Claude Code with opus, and build OpenCode with glimmer, which home and rack serve.
const twoRacks = `roles:
  planner: { agent: claude-code, model: opus }
  implementer: { agent: opencode, model: glimmer }
endpoints:
  claude: {}
  home: { url: 'http://127.0.0.1:18080/v1', paid: false, models: { glimmer: { context: 32768, output: 4096 }, qwen: { context: 32768, output: 4096 } } }
  rack: { url: 'http://127.0.0.1:18081/v1', paid: false, models: { glimmer: { as: glimmer-fp16, context: 16384, output: 2048 } } }
sandbox: { engine: 'unix:///tmp/none.sock' }
` + fullCaps

// The same with caps in dollars, for a config with an endpoint that is billed by use.
var (
	dollarCaps = strings.ReplaceAll(fullCaps, "00 }", "00, usd: 5 }")
	twoCapped  = strings.Replace(twoRacks, fullCaps, dollarCaps, 1)
)

// placedRun is a run that stands before its first step.
type placedRun struct {
	project, config, id, said string // said: what the start said, a line each
	hooks                     Hooks
}

func startPlaced(t *testing.T, config string, serve *schema.Serve, edit func(*State)) placedRun {
	t.Helper()
	p := placedRun{project: treetest.Project(t, "repos/app"), config: writeConfig(t, t.TempDir(), config),
		hooks: Hooks{Gateways: &gatewayfake.Engines{}, NewSandbox: func(*SandboxSetup, string) (gungnir.Sandbox, error) { return &sandboxfake.Sandbox{}, nil }}}
	r, err := Start(ctx, Options{Project: p.project, Config: p.config, Graph: toySandbox(t), Serve: serve, Hooks: p.hooks, Credentials: holderOf(t, p.config, "CLAUDE_CODE_OAUTH_TOKEN=made-up")})
	if err != nil {
		t.Fatal(err)
	}
	p.id, p.said = r.State.ID, strings.Join(r.Notes, "\n")
	if edit != nil {
		edit(r.State)
		if err := r.Save(); err != nil {
			t.Fatal(err)
		}
	}
	r.Close()
	return p
}

// resume opens the run with config in place of its own, writes it, and gives what run.json has then.
func (p placedRun) resume(t *testing.T, config string, opts ...OpenOption) (moved string, s *State, err error) {
	t.Helper()
	if err := os.WriteFile(p.config, []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := OpenWith(ctx, p.project, p.id, "", p.hooks, append(opts, WithCredentials(holderOf(t, p.config, "CLAUDE_CODE_OAUTH_TOKEN=made-up")))...)
	if err != nil {
		return "", nil, err
	}
	defer r.Close()
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	for _, st := range r.Setup.Steps {
		if got := r.State.Steps[st.Name]; got.Endpoint != st.Endpoint || got.Model != st.Choice.Model {
			t.Errorf("run.json has the step %s as %+v, and it goes on with %s at %s", st.Name, got, st.Choice.Model, st.Endpoint)
		}
	}
	if s, err = LoadState(r.Dir); err != nil {
		t.Fatal(err)
	}
	return strings.Join(r.Moved, "\n"), s, nil
}

func (p placedRun) ledger(t *testing.T) string {
	t.Helper()
	return string(mustRead(t, filepath.Join(Dir(p.project, p.id), "ledger.jsonl")))
}

// A run goes on where it was, whatever the config's serve says by then: what chose its places was said when it started.
func TestAResumeKeepsThePlaces(t *testing.T) {
	t.Parallel()
	atRack, atHome := "serve: { default: [claude, rack] }\n", "serve: { default: [claude, home] }\n"
	for name, c := range map[string]struct {
		config string
		serve  *schema.Serve
	}{
		"--serve said it":    {twoRacks, &schema.Serve{Default: []string{"claude", "rack"}}},
		"the config said it": {twoRacks + atRack, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := startPlaced(t, c.config, c.serve, nil)
			moved, s, err := p.resume(t, twoRacks+atHome)
			if err != nil {
				t.Fatal(err)
			}
			if at := s.Steps["build"].Endpoint; at != "rack" {
				t.Errorf("the step build goes on at %q, want rack", at)
			}
			if s.Serve == nil || !strings.Contains(strings.Join(s.Serve.Default, ","), "rack") {
				t.Errorf("run.json has %+v of who chose the places", s.Serve)
			}
			if moved != "" {
				t.Errorf("nothing changed, and the run says %q", moved)
			}

			// Agent and model are read again, and what changed is said and recorded, once.
			other := strings.Replace(twoRacks, "model: opus", "model: sonnet", 1) + atHome
			moved, s, err = p.resume(t, other)
			if err != nil {
				t.Fatal(err)
			}
			const said = "The step design is claude-code with sonnet at claude from now on. It was claude-code with opus at claude."
			if s.Steps["design"].Model != "sonnet" || s.Steps["design"].Endpoint != "claude" || s.Steps["build"].Endpoint != "rack" || moved != said {
				t.Errorf("the run has %+v, and says %q, want %q", s.Steps, moved, said)
			}
			if !strings.Contains(p.ledger(t), said) {
				t.Errorf("the ledger does not say it:\n%s", p.ledger(t))
			}
			if moved, _, err = p.resume(t, other); err != nil || moved != "" {
				t.Errorf("a second resume says %q, %v", moved, err)
			}
		})
	}
}

// A place that does not serve what the step is to run is refused by name, and never left for another one in silence. --serve
// gives the steps that are left new places.
func TestANewModelNeedsAPlace(t *testing.T) {
	t.Parallel()
	served := &schema.Serve{Default: []string{"claude", "rack"}}
	noGlimmerAtRack := strings.Replace(twoRacks, "glimmer: { as: glimmer-fp16,", "other: {", 1)
	i := strings.Index(twoRacks, "  rack: ")
	noRack := twoRacks[:i] + twoRacks[i+strings.Index(twoRacks[i:], "\n")+1:]
	qwen := strings.Replace(twoRacks, "model: glimmer }", "model: qwen }", 1)
	for name, c := range map[string]struct {
		config string
		want   []string
	}{
		// The model is at home alone, which was never named: no run goes there without a word.
		"the endpoint has it no more":   {noGlimmerAtRack, []string{"build: opencode with glimmer. The run has it at rack, which does not serve that. home does"}},
		"the config lacks the endpoint": {noRack, []string{"build: opencode with glimmer. The run has it at rack, and ", "has no such endpoint any more: put endpoints.rack back"}},
		"another model":                 {qwen, []string{"build: opencode with qwen. The run has it at rack, which does not serve that. home does"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := startPlaced(t, twoRacks, served, nil)
			before := string(mustRead(t, filepath.Join(Dir(p.project, p.id), "run.json")))
			_, _, err := p.resume(t, c.config, WithCommandProject("/shop"))
			command := "ygg run resume " + p.id + " --serve claude,home --config " + p.config + " --project /shop"
			for _, want := range append(c.want, command, "change roles.implementer.model in "+p.config) {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("Open() = %v\nwant %q in it", err, want)
				}
			}
			if err != nil && strings.Contains(err.Error(), "design:") {
				t.Errorf("a step that keeps its place is refused too: %v", err)
			}
			if after := string(mustRead(t, filepath.Join(Dir(p.project, p.id), "run.json"))); after != before {
				t.Error("a refused resume wrote run.json")
			}
			// What the message says helps.
			moved, s, err := p.resume(t, c.config, WithServe("claude,home"))
			if err != nil {
				t.Fatal(err)
			}
			if s.Steps["build"].Endpoint != "home" || s.Steps["design"].Endpoint != "claude" || s.Serve.By != "--serve" ||
				!strings.Contains(moved, " at home from now on. It was opencode with glimmer at rack (there: glimmer-fp16).") || strings.Contains(moved, "design") {
				t.Errorf("the run has %+v by %+v, and says %q", s.Steps, s.Serve, moved)
			}
		})
	}

	t.Run("--serve alone changes a place, and is recorded", func(t *testing.T) {
		t.Parallel()
		p := startPlaced(t, twoRacks, served, nil)
		moved, _, err := p.resume(t, twoRacks, WithServe("claude,home"))
		if err != nil || moved == "" || !strings.Contains(p.ledger(t), moved) {
			t.Errorf("the run says %q, %v, and the ledger:\n%s", moved, err, p.ledger(t))
		}
		if _, s, err := p.resume(t, twoRacks); err != nil || s.Steps["build"].Endpoint != "home" {
			t.Errorf("the next resume has %+v, %v", s, err)
		}
		if _, _, err := p.resume(t, twoRacks, WithServe("claude")); err == nil || !strings.Contains(err.Error(), "the choice of this run, claude, does not name any of them") {
			t.Errorf("--serve with a name that serves no model of build: %v", err)
		}
		if _, _, err := p.resume(t, twoRacks, WithServe("hme")); err == nil || !strings.Contains(err.Error(), `"hme"`) {
			t.Errorf("--serve with a slip: %v", err)
		}
	})
	t.Run("--serve moves no step that is done", func(t *testing.T) {
		t.Parallel()
		p := startPlaced(t, strings.Replace(twoRacks, "planner: { agent: claude-code, model: opus }", "planner: { agent: opencode, model: glimmer }", 1), &schema.Serve{Default: []string{"rack"}},
			func(s *State) { s.Position = 1 })
		moved, s, err := p.resume(t, string(mustRead(t, p.config)), WithServe("home"))
		if err != nil {
			t.Fatal(err)
		}
		if a, b := s.Steps["design"].Endpoint, s.Steps["build"].Endpoint; a != "rack" || b != "home" {
			t.Errorf("design is at %s and build at %s, want rack and home", a, b)
		}
		if want := "The step design is done and stays at rack, also when a rejection sends the work back to it."; !strings.Contains(moved, want) || strings.Contains(moved, "build is done") {
			t.Errorf("the run says %q, want %q", moved, want)
		}
	})
}

// A step whose agent asked no model has no place yet. What the run started with says it, and never the config's word of today.
func TestAStepThatHadNoPlace(t *testing.T) {
	t.Parallel()
	scripted := strings.Replace(twoRacks, "{ agent: opencode, model: glimmer }", "{ agent: scripted, model: none, options: { script: "+filepath.Join(toySandbox(t), "script.yaml")+" } }", 1)
	p := startPlaced(t, scripted, nil, nil)
	if _, _, err := p.resume(t, twoRacks+"serve: { default: [claude, home] }\n"); err == nil || !strings.Contains(err.Error(), "home and rack serve it, and nothing said which one does when the run started") {
		t.Errorf("with no choice: %v", err)
	}
	p = startPlaced(t, scripted, &schema.Serve{Default: []string{"claude", "rack"}}, nil)
	if _, s, err := p.resume(t, twoRacks+"serve: { default: [claude, home] }\n"); err != nil || s.Steps["build"].Endpoint != "rack" {
		t.Errorf("with a choice: %+v, %v", s, err)
	}
	p = startPlaced(t, scripted, &schema.Serve{Default: []string{"claude"}}, nil)
	if _, _, err := p.resume(t, twoRacks); err == nil || !strings.Contains(err.Error(), "the choice that the run started with, claude (--serve), does not name any of them") {
		t.Errorf("with a choice that names neither: %v", err)
	}
}

// A run of an older ygg has no places on record: they come from the config, and the run says so.
func TestARunWithNoRecordedPlaces(t *testing.T) {
	t.Parallel()
	served := twoRacks + "serve: { default: [claude, home] }\n"
	p := startPlaced(t, served, nil, func(s *State) { s.Steps, s.Serve = nil, nil })
	moved, s, err := p.resume(t, served)
	if err != nil {
		t.Fatal(err)
	}
	if want := "An older ygg started run " + p.id + " and recorded no places. They come from " + p.config + ": design at claude, build at home."; moved != want {
		t.Errorf("the run says %q, want %q", moved, want)
	}
	if s.Steps["build"].Endpoint != "home" || s.Serve == nil || s.Serve.By != p.config {
		t.Errorf("run.json has %+v by %+v", s.Steps, s.Serve)
	}
	if moved, _, err = p.resume(t, served); err != nil || moved != "" {
		t.Errorf("a second resume says %q, %v", moved, err)
	}
}

// A run that has ended starts no session, so what run.json says of its steps, their places and its config is never taken from
// the config of today. That one is kept beside it, since a report hides the values of each config that was used.
func TestARunThatHasEndedKeepsItsRecord(t *testing.T) {
	t.Parallel()
	private := strings.Replace(twoRacks, "paid: false, models: { glimmer: { as:", "paid: false, private: true, models: { glimmer: { as:", 1)
	i := strings.Index(private, "  rack: ")
	for name, today := range map[string]string{
		"a comment":           private + "# a note\n",
		"another model":       strings.Replace(private, "model: opus", "model: sonnet", 1),
		"the endpoint is out": private[:i] + private[i+strings.Index(private[i:], "\n")+1:],
		"another serve":       private + "serve: { default: [claude, home] }\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := startPlaced(t, private, &schema.Serve{Default: []string{"claude"}, Steps: map[string]string{"build": "rack"}}, func(s *State) { s.Status = StatusDone })
			dir := Dir(p.project, p.id)
			was, err := LoadState(dir)
			if err != nil {
				t.Fatal(err)
			}
			if st := was.Steps["build"]; st.Endpoint != "rack" || !st.Private || was.Serve == nil || was.Serve.By != "--serve" {
				t.Fatalf("the run began with %+v by %+v", st, was.Serve)
			}
			if err := os.WriteFile(p.config, []byte(today), 0o644); err != nil {
				t.Fatal(err)
			}
			for range 2 { // the second time it says nothing new
				r, err := OpenWith(ctx, p.project, p.id, "", p.hooks)
				if err != nil {
					t.Fatal(err)
				}
				err = errors.Join(r.Log(gungnir.Event{Name: gungnir.EventGradeRefused}), r.Save())
				r.Close()
				if err != nil {
					t.Fatal(err)
				}
			}
			is, err := LoadState(dir)
			if err != nil {
				t.Fatal(err)
			}
			if want := []UsedConfig{{Path: p.config, SHA256: sum([]byte(today))}}; !slices.Equal(is.EarlierConfigs, want) {
				t.Errorf("the other configs are %+v, want %+v", is.EarlierConfigs, want)
			}
			if n := strings.Count(p.ledger(t), `"config_changed"`); n != 1 {
				t.Errorf("the ledger says %d times that another config was used, want once", n)
			}
			// Field by field, as the file has them.
			fields := func(s *State) (out map[string]any) {
				b, err := json.Marshal(s)
				if err := errors.Join(err, json.Unmarshal(b, &out)); err != nil {
					t.Fatal(err)
				}
				return out
			}
			before, after := fields(was), fields(is)
			maps.Copy(after, map[string]any{"earlier_configs": nil, "ledger": nil, "updated": nil})
			maps.Copy(before, map[string]any{"earlier_configs": nil, "ledger": nil, "updated": nil})
			for key := range after {
				if !reflect.DeepEqual(after[key], before[key]) {
					t.Errorf("%s was %v and is %v", key, before[key], after[key])
				}
			}
			if len(after) != len(before) {
				t.Errorf("run.json has %d fields, and had %d", len(after), len(before))
			}
		})
	}
}

// What changed behind the name of an endpoint is said for each step that is left there, and recorded, with no address.
func TestAServerThatChangedUnderItsName(t *testing.T) {
	t.Parallel()
	const sent, longer = "http://127.0.0.1:18081/v1", "glimmer: { as: glimmer-fp16, context: 8192,"
	rack := func(from, to string) string {
		i := strings.Index(twoCapped, "  rack: ")
		return twoCapped[:i] + strings.Replace(twoCapped[i:], from, to, 1)
	}
	const about = "The endpoint rack of the step build is not as it was: "
	for name, c := range map[string]struct{ config, want string }{
		"nothing":    {twoCapped + "# a note\n", ""},
		"address":    {rack(sent, "https://cloud.example/v1"), about + "it has another address (endpoints.rack.url in %s)."},
		"port":       {rack("18081", "18082"), about + "it has another address (endpoints.rack.url in %s)."},
		"paid":       {rack("paid: false, models: { glimmer: { as: glimmer-fp16, context: 16384, output: 2048 }", "paid: true, models: { glimmer: { as: glimmer-fp16, context: 16384, output: 2048, price: { input: 1, output: 2 } }"), about + "its sessions are billed by use now."},
		"private":    {rack("paid: false,", "paid: false, private: true,"), about + "your config calls it private now."},
		"context":    {rack("glimmer: { as: glimmer-fp16, context: 16384,", longer), about + "the context of its model is 8192, and was 16384."},
		"credential": {rack("paid: false,", "paid: false, credential: { command: [echo, made-up-credential-of-rack] },"), about + "its credential comes from another place."},
		"two":        {strings.Replace(rack(sent, "https://cloud.example/v1"), "glimmer: { as: glimmer-fp16, context: 16384,", longer, 1), about + "it has another address (endpoints.rack.url in %s); the context of its model is 8192, and was 16384."},
		// Nobody works there.
		"another endpoint": {strings.Replace(twoCapped, "18080", "18090", 1), ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := startPlaced(t, twoCapped, &schema.Serve{Default: []string{"claude", "rack"}}, nil)
			want := strings.Replace(c.want, "%s", p.config, 1)
			moved, s, err := p.resume(t, c.config)
			if err != nil {
				t.Fatal(err)
			}
			if moved != want || s.Steps["build"].Endpoint != "rack" {
				t.Errorf("the run says %q at %s, want %q", moved, s.Steps["build"].Endpoint, want)
			}
			if want != "" && !strings.Contains(p.ledger(t), want) {
				t.Errorf("the ledger does not say it:\n%s", p.ledger(t))
			}
			for _, file := range []string{p.ledger(t), string(mustRead(t, filepath.Join(Dir(p.project, p.id), "run.json")))} {
				for _, secret := range []string{"127.0.0.1", ":18081", "cloud.example", "made-up-credential"} {
					if strings.Contains(file, secret) {
						t.Errorf("a record holds %s:\n%s", secret, file)
					}
				}
			}
			if moved, _, err := p.resume(t, c.config); err != nil || moved != "" {
				t.Errorf("a second resume says %q, %v", moved, err)
			}
		})
	}
	// A rejection can send the work back to it, and then nothing else would say so.
	t.Run("a step that is done", func(t *testing.T) {
		t.Parallel()
		p := startPlaced(t, twoCapped, &schema.Serve{Default: []string{"claude", "rack"}}, func(s *State) { s.Position = 9 })
		want := "The endpoint rack of the step build, which is done, is not as it was: it has another address (endpoints.rack.url in " + p.config + "). A rejection can send the work back to it."
		if moved, _, err := p.resume(t, rack(sent, "https://cloud.example/v1")); err != nil || moved != want {
			t.Errorf("the run says %q, %v, want %q", moved, err, want)
		}
	})
	t.Run("no way to tell", func(t *testing.T) {
		t.Parallel()
		config := func(journal string) string {
			return strings.Replace(twoCapped, "per_day:", "journal: "+journal+"\n  per_day:", 1)
		}
		p := startPlaced(t, config(t.TempDir()), &schema.Serve{Default: []string{"claude", "rack"}}, nil)
		moved, _, err := p.resume(t, config(t.TempDir()))
		if want := about + "ygg cannot tell whether its address or its credential changed, since the key that it compared them with is gone."; err != nil || !strings.Contains(moved, want) {
			t.Errorf("the run says %q, %v, want %q", moved, err, want)
		}
	})
}

// The command that a refusal prints moves no step that has a good place, and where no order of names does that, the message
// gives the run file.
func TestAPrintedServeMovesNoOtherStep(t *testing.T) {
	t.Parallel()
	models := `roles:
  planner: { agent: opencode, model: glimmer }
  implementer: { agent: opencode, model: qwen }
endpoints:
  claude: {}
  openrouter: { models: { glimmer: { as: z/glimmer, context: 200000, output: 4096, price: { input: 1, output: 2 } }, other: { as: z/other, context: 200000, output: 4096, price: { input: 1, output: 2 } } } }
  home: { url: 'http://127.0.0.1:18080/v1', paid: false, models: { other: { context: 32768, output: 4096 }, glimmer: { context: 32768, output: 4096 } } }
  rack: { url: 'http://127.0.0.1:18081/v1', paid: false, models: { glimmer: { context: 16384, output: 2048 }, qwen: { context: 16384, output: 2048 } } }
sandbox: { engine: 'unix:///tmp/none.sock' }
` + dollarCaps
	p := startPlaced(t, models, &schema.Serve{Default: []string{"rack"}}, nil)
	today := strings.Replace(models, "model: qwen }", "model: other }", 1)
	_, _, err := p.resume(t, today)
	if err == nil || !strings.Contains(err.Error(), "--serve rack,home ") {
		t.Fatalf("Open() = %v", err)
	}
	if _, s, err := p.resume(t, today, WithServe("rack,home")); err != nil || s.Steps["design"].Endpoint != "rack" || s.Steps["build"].Endpoint != "home" {
		t.Errorf("after the command: %+v, %v", s, err)
	}

	f := placeConfig(t, "")
	f.Endpoints["openrouter"].Models["both"], f.Endpoints["rack"].Models["both"] = schema.EndpointModel{}, schema.EndpointModel{}
	f.Endpoints["openrouter"].Models["wide"], f.Endpoints["home"].Models["wide"] = schema.EndpointModel{}, schema.EndpointModel{}
	f.Endpoints["home"].Models["vary"] = schema.EndpointModel{Efforts: []string{"low"}}
	f.Endpoints["rack"].Models["vary"] = schema.EndpointModel{Efforts: []string{"high"}}
	at := func(places ...string) map[string]StepRecord {
		out := map[string]StepRecord{}
		for i := 0; i < len(places); i += 2 {
			out[places[i]] = StepRecord{StepChoice: schema.StepChoice{Endpoint: places[i+1]}}
		}
		return out
	}
	a, b, c, q, s := step("a", "opencode", "glimmer", ""), step("b", "pi", "glimmer", ""), step("c", "opencode", "glimmer", ""), step("q", "pi", "qwen", ""), step("s", "scripted", "none", "")
	for name, c := range map[string]struct {
		was   map[string]StepRecord
		steps []Step
		names string
		file  map[string]string
	}{
		"kept first":                     {at("a", "rack", "q", "gone"), []Step{a, q, s}, "rack,home", nil},
		"the cloud stays":                {at("a", "openrouter", "q", "rack"), []Step{a, q}, "openrouter,home", nil},
		"never the cloud where it costs": {at("d", "gone"), []Step{step("d", "opencode", "both", "")}, "rack", nil},
		"the second place that is tried": {at("a", "rack", "q", "home", "b", "gone"), []Step{a, q, b}, "rack,home", nil},
		"where another step is":          {at("a", "rack", "b", "gone"), []Step{a, b}, "rack", nil},
		"two that lost their place":      {at("a", "gone", "q", "gone"), []Step{a, q}, "home", nil},
		"free, though no order does it":  {at("a", "openrouter", "b", "gone"), []Step{step("a", "opencode", "wide", ""), step("b", "pi", "wide", "")}, "", map[string]string{"a": "openrouter", "b": "home"}},
		"home refuses the effort":        {at("d", "rack", "q", "gone"), []Step{step("d", "opencode", "vary", "high"), q}, "rack,home", nil},
		"each refuses the other's":       {at("d", "rack", "e", "gone"), []Step{step("d", "opencode", "vary", "high"), step("e", "pi", "vary", "low")}, "", map[string]string{"d": "rack", "e": "home"}},
		"no order does it":               {at("a", "home", "b", "rack", "c", "gone"), []Step{a, b, c, s}, "", map[string]string{"a": "home", "b": "rack", "c": "home"}},
	} {
		left := map[string]bool{}
		for _, st := range c.steps {
			left[st.Name] = true
		}
		g := &goingOn{id: "made-up", steps: c.was, left: left, now: c.steps}
		serve := g.again(f)
		if serve == nil || strings.Join(serve.Default, ",") != c.names || !maps.Equal(serve.Steps, c.file) {
			t.Errorf("%s: %+v, want the names %q or the entries %v", name, serve, c.names, c.file)
			continue
		}
		for _, st := range c.steps {
			if was := c.was[st.Name].Endpoint; st.Choice.Agent != "scripted" {
				if got, why := settle(f, "factory.yaml", "g", serve, st); why != "" || was != "gone" && was != got && slices.Contains(Servers(f, st.Choice), was) {
					t.Errorf("%s: %s goes from %s to %s %s", name, st.Name, was, got, why)
				}
			}
		}
	}
	g := &goingOn{id: "made-up", steps: at("a", "home", "b", "rack", "c", "gone"), left: map[string]bool{"a": true, "b": true, "c": true}, now: []Step{a, b, c}}
	if _, why := g.settle(f, "factory.yaml", "g", nil, c); !strings.Contains(why, "ygg run resume made-up --serve FILE.yaml, where FILE.yaml holds: steps: {a: home, b: rack, c: home}. Or ") {
		t.Errorf("the message is %q", why)
	}
}

// Which steps are left: those of the nodes from the position on, where an expanded foreach counts once for each task.
func TestStepsLeft(t *testing.T) {
	t.Parallel()
	node := func(id string) schema.Node { return schema.Node{ID: id, Kind: schema.KindAgent, Role: id} }
	g := &schema.Graph{Nodes: []schema.Node{node("plan"), {ID: "each", Kind: schema.KindForeach, Body: []schema.Node{node("build"), node("land")}}, node("close")}}
	all := []string{"build", "close", "land", "plan"}
	for name, c := range map[string]struct {
		expanded bool
		at       int
		want     []string
	}{
		"at the start":                {false, 0, all},
		"at the foreach":              {false, 1, all[:3]},
		"after it":                    {false, 2, all[1:2]},
		"done":                        {false, 3, nil},
		"at the first of two tasks":   {true, 1, all[:3]},
		"at the second task's build":  {true, 3, all[:3]},
		"at the second task's land":   {true, 4, all[1:3]},
		"after both":                  {true, 5, all[1:2]},
		"done, with an expanded node": {true, 6, nil},
	} {
		st := &State{Position: c.at, Expanded: map[string]bool{"each": c.expanded}}
		st.Features = make([]schema.FeatureRecord, 2)
		if got := slices.Sorted(maps.Keys(stepsLeft(g, st, nil))); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
		// A task that is taken up again has the walk go back to it, wherever it stands: what comes before the tasks alone is done.
		again := slices.Sorted(maps.Keys(doneSteps(g, st, true)))
		if past := c.expanded && c.at > 1; past && !slices.Equal(again, all[3:]) || !past && len(again)+len(c.want) != len(all) {
			t.Errorf("%s: %v are done for a retry", name, again)
		}
	}
}

// For every place that three steps can have had, and every way in which two free servers and one that is billed by use serve
// their models: a good place is kept, and nothing goes where it costs while a free server has its model.
func TestAPrintedServeCostsNothingWithoutNeed(t *testing.T) {
	t.Parallel()
	f := placeConfig(t, "")
	names := []string{"home", "rack", "openrouter"}
	var models [][]string // the servers of each model
	for set := 1; set < 8; set++ {
		var at []string
		for i, name := range names {
			if set&(1<<i) != 0 {
				at = append(at, name)
				f.Endpoints[name].Models[fmt.Sprint("m", set)] = schema.EndpointModel{}
			}
		}
		models = append(models, at)
	}
	cases := 0
	for i := range len(models) * len(models) * len(models) {
		for w := range 4 * 4 * 4 {
			g, set, was := &goingOn{id: "made-up", steps: map[string]StepRecord{}, left: map[string]bool{}}, i, w
			for _, name := range []string{"a", "b", "c"} {
				g.now = append(g.now, step(name, "pi", fmt.Sprint("m", set%len(models)+1), ""))
				g.left[name] = true
				g.steps[name] = StepRecord{StepChoice: schema.StepChoice{Endpoint: append(names, "gone")[was%4]}}
				set, was = set/len(models), was/4
			}
			serve := g.again(f)
			if serve == nil {
				t.Fatalf("no command for %+v", g.steps)
			}
			cases++
			for _, st := range g.now {
				servers, was := Servers(f, st.Choice), g.steps[st.Name].Endpoint
				at, why := settle(f, "factory.yaml", "g", serve, st)
				free := slices.Contains(servers, "home") || slices.Contains(servers, "rack")
				switch kept := slices.Contains(servers, was); {
				case why != "", kept && at != was, !kept && free && at == "openrouter":
					t.Fatalf("%s of %+v, which %v serve, goes to %q by %+v: %s", st.Name, g.steps, servers, at, serve, why)
				}
			}
		}
	}
	if cases != 7*7*7*4*4*4 {
		t.Errorf("%d cases", cases)
	}
}

// In a strict run the printed command names no endpoint that the run would refuse, and there is none when nothing is left.
func TestAPrintedServeInAStrictRun(t *testing.T) {
	t.Parallel()
	f := placeConfig(t, "privacy: strict\n")
	private := f.Endpoints["rack"]
	private.Private = true
	f.Endpoints["rack"] = private
	a := step("a", "pi", "glimmer", "")
	for name, c := range map[string]struct {
		model, was string
		done       bool
		want       string
	}{
		"home is not private":           {"glimmer", "gone", false, "rack"},
		"and the step was there":        {"glimmer", "home", false, "rack"},
		"and is done, so it stays":      {"glimmer", "home", true, ""},
		"home alone has it, no command": {"qwen", "gone", false, ""},
	} {
		a.Choice.Model = c.model
		g := &goingOn{id: "made-up", steps: map[string]StepRecord{"a": {StepChoice: schema.StepChoice{Endpoint: c.was}}}, left: map[string]bool{"a": !c.done}, now: []Step{a}}
		got := ""
		if serve := g.again(f); serve != nil {
			got = strings.Join(serve.Default, ",")
		}
		if got != c.want {
			t.Errorf("%s: --serve %q, want %q", name, got, c.want)
		}
	}
}
