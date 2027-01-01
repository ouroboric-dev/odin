package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/gatewayfake"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
	"github.com/ouroboric-dev/odin/internal/waiter"
)

// atPlaces is a command with stand-ins for the sandbox and the gateways.
func atPlaces(ctx context.Context, out *buffer) *command {
	return &command{ctx: ctx, in: strings.NewReader(""), out: out, err: out, environ: func() []string { return []string{"PATH=" + os.Getenv("PATH")} },
		hooks: run.Hooks{Gateways: &gatewayfake.Engines{}, NewSandbox: func(*run.SandboxSetup, string) (gungnir.Sandbox, error) { return &sandboxfake.Sandbox{}, nil }}}
}

// A process that waits has the credentials of the places that the run recorded. An answer whose config changes what may
// serve the run changes no place and runs no command; one whose config needs another credential goes back to its sender,
// and so does one whose config lacks the place, which the sender refuses by name.
func TestAnAnswerThatNeedsAnotherCredential(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		edit  func(config, mark string) string
		back  bool
		says  string // what the sender is told when it runs the answer itself, and is refused
		tells string // and when it is not
		asks  int    // how often a credential's command has run by then
	}{
		"another serve in the config": {edit: func(config, _ string) string { return config + "serve: { default: [home] }\n" }, asks: 1},
		"another command at the place": {edit: func(config, mark string) string {
			i := strings.Index(config, "  rack: ")
			return config[:i] + strings.Replace(config[i:], "echo asked", "echo asked again", 1)
		}, back: true, asks: 2},
		"another address at the place": {edit: func(config, _ string) string {
			i := strings.Index(config, "  rack: ")
			return config[:i] + strings.Replace(config[i:], "/v1", "/v2", 1)
		}, back: true, asks: 2, tells: "The endpoint rack of the step build is not as it was: it has another address (endpoints.rack.url in "},
		"the place is renamed": {edit: func(config, _ string) string { return strings.Replace(config, "  rack: ", "  shelf: ", 1) }, back: true,
			says: "The run has it at rack, and ", asks: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir, _ := leafProject(t, nil)
			mark := filepath.Join(t.TempDir(), "asked")
			config := servedConfig(t, mark)
			// The gateway of today asks for claude's credential whatever serves the run (until model-endpoints-T031).
			put(t, config, strings.Replace(read(t, config), "endpoints:\n", "endpoints:\n  claude: { credential: { command: [echo, made-up] } }\n", 1))
			graph := t.TempDir() // the sandboxed graph, with a second gate before the step at rack
			if err := os.CopyFS(graph, os.DirFS(sandboxGraph(t))); err != nil {
				t.Fatal(err)
			}
			put(t, filepath.Join(graph, "graph.yaml"), strings.Replace(read(t, filepath.Join(graph, "graph.yaml")), "  - { id: build,",
				"  - { id: spec, kind: agent, role: planner, prompt: prompts/design.md, repo: repos/app, input: [rejection], output: ygg.implement/v1 }\n"+
					"  - { id: spec-gate, kind: gate, gate: spec }\n  - { id: build,", 1))
			ctx, cancel := context.WithCancel(context.Background())
			said, done := &buffer{}, make(chan struct{})
			w := atPlaces(ctx, said)
			w.waits = &waits{poll: 5 * time.Millisecond, notice: 100 * time.Millisecond}
			go func() {
				defer close(done)
				defer w.closeCredentials()
				w.runGroup([]string{"start", "--disposable-clone", "--project", dir, "--config", config, "--graph", graph, "--mode", "step-by-step", "--serve", "rack"})
			}()
			t.Cleanup(func() { cancel(); <-done })
			var id, runDir string
			until(t, "the wait", said, func() bool {
				entries, _ := os.ReadDir(filepath.Join(dir, ".factory", "runs"))
				if len(entries) != 1 {
					return false
				}
				id = entries[0].Name()
				runDir = run.Dir(dir, id)
				_, ok := waiter.Until(runDir)
				return ok
			})
			if got := read(t, mark); got != "asked\n" {
				t.Fatalf("the start asked %q", got)
			}
			put(t, config, c.edit(read(t, config), mark))
			before, err := run.LoadStateToRead(runDir)
			if err != nil {
				t.Fatal(err)
			}
			answer := waiter.Answer{Verb: "approve", Gate: before.WaitsAt(), Seen: before.Stop.Code, Build: w.myBuild()}
			reply, err := waiter.Send(ctx, runDir, answer, said, said, 5*time.Millisecond, waiter.Notice{})
			if err != nil || reply.GiveBack != c.back {
				t.Fatalf("the answer: %+v, %v, want given back: %t\n%s", reply, err, c.back, said)
			}
			after, err := run.LoadStateToRead(runDir)
			if err != nil {
				t.Fatal(err)
			}
			if c.back == (after.WaitsAt() != before.WaitsAt()) {
				t.Errorf("the run waits at %s, and waited at %s:\n%s", after.WaitsAt(), before.WaitsAt(), said)
			}
			if at := after.Steps["build"].Endpoint; at != "rack" {
				t.Errorf("the step build is at %q", at)
			}
			if c.back { // the sender runs it, with the terminal that this process has not
				out := &buffer{}
				s := atPlaces(context.Background(), out)
				defer s.closeCredentials()
				code := s.runGroup([]string{"approve", id, before.WaitsAt(), "--seen", before.Stop.Code, "--project", dir, "--config", config, "--no-wait"})
				if (code == ExitRefused) != (c.says != "") || !strings.Contains(out.String(), c.says+c.tells) {
					t.Errorf("the sender: exit %d:\n%s", code, out)
				}
			}
			text, err := os.ReadFile(mark)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			if n := strings.Count(string(text), "asked"); n != c.asks {
				t.Errorf("the commands of the credentials ran %d times, want %d: %q", n, c.asks, text)
			}
		})
	}
}

// A resume whose config no longer has the model at the recorded place is refused with the command that helps, and that
// command, with names or with a run file of the caller's folder, gives the step a new place while the run stands at its gate.
//
// serial: it changes the process folder.
func TestAResumeWithServe(t *testing.T) {
	dir, _ := leafProject(t, nil)
	config, graph := servedConfig(t, filepath.Join(t.TempDir(), "asked")), sandboxGraph(t)
	put(t, config, strings.Replace(read(t, config), "endpoints:\n", "endpoints:\n  claude: { credential: { command: [echo, made-up] } }\n", 1))
	ygg := func(args ...string) (int, string) {
		out := &buffer{}
		c := atPlaces(context.Background(), out)
		defer c.closeCredentials()
		return c.runGroup(args), out.String()
	}
	if code, out := ygg("start", "--disposable-clone", "--project", dir, "--config", config, "--graph", graph, "--mode", "step-by-step", "--serve", "rack"); code != ExitStopped {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	id := runID(t, dir)
	at := func() string {
		s, err := run.LoadStateToRead(run.Dir(dir, id))
		if err != nil {
			t.Fatal(err)
		}
		return s.Steps["build"].Endpoint
	}
	resume := []string{"resume", id, "--project", dir}
	if code, out := ygg(append(resume, "--serve", "")...); code != ExitRefused || !strings.Contains(out, "--serve needs") {
		t.Errorf("an empty --serve: exit %d:\n%s", code, out)
	}
	was := read(t, config)
	i := strings.Index(was, "  rack: ")
	put(t, config, was[:i]+strings.Replace(was[i:], "glimmer: {", "other: {", 1))
	code, out := ygg(resume...)
	if code != ExitRefused || !strings.Contains(out, "The run has it at rack, which does not serve that. home does") || !strings.Contains(out, "ygg run resume "+id+" --serve home") || at() != "rack" {
		t.Errorf("a place that has the model no more: exit %d, at %s:\n%s", code, at(), out)
	}
	if code, out := ygg(append(resume, "--serve", "home")...); code != ExitStopped || at() != "home" || !strings.Contains(out, "The step build is opencode with glimmer, effort low at home from now on.") {
		t.Errorf("--serve home: exit %d, at %s:\n%s", code, at(), out)
	}
	put(t, config, was)
	here := t.TempDir()
	put(t, filepath.Join(here, "where.yaml"), "steps: { build: rack }\n")
	t.Chdir(here)
	if code, out := ygg(append(resume, "--serve", "where.yaml")...); code != ExitStopped || at() != "rack" {
		t.Errorf("--serve where.yaml: exit %d, at %s:\n%s", code, at(), out)
	}
}
