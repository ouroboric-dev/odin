package run

import (
	"encoding/json"
	"errors"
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

// placedRun is a run that stands before its first step.
type placedRun struct {
	project, config, id string
	hooks               Hooks
}

func startPlaced(t *testing.T, config string, serve *schema.Serve, edit func(*State)) placedRun {
	t.Helper()
	p := placedRun{project: treetest.Project(t, "repos/app"), config: writeConfig(t, t.TempDir(), config),
		hooks: Hooks{Gateways: &gatewayfake.Engines{}, NewSandbox: func(*SandboxSetup, string) (gungnir.Sandbox, error) { return &sandboxfake.Sandbox{}, nil }}}
	r, err := Start(ctx, Options{Project: p.project, Config: p.config, Graph: toySandbox(t), Serve: serve, Hooks: p.hooks, Credentials: holderOf(t, p.config, "CLAUDE_CODE_OAUTH_TOKEN=made-up")})
	if err != nil {
		t.Fatal(err)
	}
	p.id = r.State.ID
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
		_, s, err := p.resume(t, string(mustRead(t, p.config)), WithServe("home"))
		if err != nil {
			t.Fatal(err)
		}
		if a, b := s.Steps["design"].Endpoint, s.Steps["build"].Endpoint; a != "rack" || b != "home" {
			t.Errorf("design is at %s and build at %s, want rack and home", a, b)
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
