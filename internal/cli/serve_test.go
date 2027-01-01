package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gleipnir/checks"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/gatewayfake"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
)

// twoServers are the endpoints home and rack, which both serve glimmer, and a sandbox. The credential of each is a
// command that writes the file mark.
func twoServers(mark string) string {
	ask := "credential: { command: [sh, -c, 'echo asked >>" + mark + "; echo made-up-answer'] }"
	return "endpoints:\n" +
		"  home: { url: 'http://127.0.0.1:8080/v1', paid: false, " + ask + ", models: { glimmer: { context: 32768, output: 8192, efforts: [low] } } }\n" +
		"  rack: { url: 'https://models.example/v1', paid: false, private: true, " + ask + ", models: { glimmer: { as: glimmer-fp16, context: 16384, output: 2048 } } }\n" +
		"sandbox: { engine: 'unix:///tmp/none.sock' }\n"
}

// servedConfig is a config whose implementer is OpenCode with glimmer, at the two servers.
func servedConfig(t *testing.T, mark string) string {
	t.Helper()
	config := scriptedConfig(t, builtNow, twoServers(mark))
	text := read(t, config)
	i := strings.Index(text, "  implementer: ")
	end := i + strings.Index(text[i:], "\n")
	return writeFile(t, "factory.yaml", text[:i]+"  implementer: { agent: opencode, model: glimmer }"+text[end:])
}

// yggServed is ygg run with stand-ins for the sandbox and the gateway.
func yggServed(t *testing.T, args ...string) (int, string, string, *sandboxfake.Sandbox) {
	t.Helper()
	box := &sandboxfake.Sandbox{Intercept: func(c gungnir.Cmd) (gungnir.ExecResult, bool) {
		return gungnir.ExecResult{ExitCode: 1}, c.Argv[0] == "opencode"
	}}
	code, out, errOut := yggAt(t.Context(), box, &gatewayfake.Engines{}, args...)
	return code, out, errOut, box
}

func yggAt(ctx context.Context, box *sandboxfake.Sandbox, engines *gatewayfake.Engines, args ...string) (code int, out, errOut string) {
	var o, e bytes.Buffer
	c := &command{ctx: ctx, out: &o, err: &e, hooks: run.Hooks{Gateways: engines,
		NewSandbox: func(*run.SandboxSetup, string) (gungnir.Sandbox, error) { return box, nil }}}
	code = c.runGroup(withSeen(args))
	return code, o.String(), e.String()
}

// A session of OpenCode or pi gets the address of its endpoint's gateway and a placeholder, and the credential in nothing
// that it is started with (Claude Code: TestARunHidesTheToken).
//
// serial: sets HOME and YGG_HOME.
func TestNoSessionHoldsACredential(t *testing.T) {
	for _, agent := range []string{"opencode", "pi"} {
		t.Run(agent, func(t *testing.T) {
			workFolder(t)
			dir, _ := leafProject(t, nil)
			config := servedConfig(t, filepath.Join(t.TempDir(), "asked"))
			config = writeFile(t, "factory.yaml", strings.Replace(read(t, config), "agent: opencode", "agent: "+agent, 1))
			engines := &gatewayfake.Engines{}
			ctx, interrupt := context.WithCancel(t.Context())
			defer interrupt()
			var all []string
			box := &sandboxfake.Sandbox{Intercept: func(c gungnir.Cmd) (gungnir.ExecResult, bool) {
				if len(c.Env) == 0 || c.Env[checks.ResultEnv] != "" { // no session
					return gungnir.ExecResult{}, false
				}
				given := strings.Join(c.Argv, " ")
				for k, v := range c.Env {
					given += "\n" + k + "=" + v
				}
				if c.Stdin != nil {
					b, _ := io.ReadAll(c.Stdin)
					given += "\n" + string(b)
				}
				all = append(all, given)
				if strings.Contains(given, "made-up-placeholder") { // seen, and no other try is needed
					interrupt()
				}
				return gungnir.ExecResult{ExitCode: 1}, true
			}}
			_, out, errOut := yggAt(ctx, box, engines, "--project", dir, "--config", config, "--graph", sandboxGraph(t), "--serve", "rack", "--disposable-clone")
			if !slices.Equal(engines.Tokens, []string{"made-up-answer"}) || len(all) == 0 {
				t.Fatalf("%d credentials were given to a gateway, and %d sessions ran:\n%s%s", len(engines.Tokens), len(all), out, errOut)
			}
			told := strings.Join(all, "\n")
			for _, want := range []string{"http://ygg-gateway-rack:8443/v1", "made-up-placeholder-1"} {
				if !strings.Contains(told, want) {
					t.Errorf("no session was told %s:\n%s", want, told)
				}
			}
			for where, text := range map[string]string{"a session": told, "the output": out + errOut} {
				if strings.Contains(text, "made-up-answer") {
					t.Errorf("the credential is in %s", where)
				}
			}
			for _, up := range box.Ups {
				if text := fmt.Sprintf("%+v", up); strings.Contains(text, "made-up-answer") || strings.Contains(text, "models.example") {
					t.Errorf("the sandbox %s is told of the server or its credential", up.Name)
				}
			}
		})
	}
}

// serial: sets HOME and YGG_HOME, and changes the process folder.
func TestServeIsAFileOrNames(t *testing.T) {
	workFolder(t)
	dir, _ := leafProject(t, nil)
	mark := filepath.Join(t.TempDir(), "asked")
	config, graph := servedConfig(t, mark), sandboxGraph(t)
	served, err := loadFactory(config)
	if err != nil {
		t.Fatal(err)
	}
	here := t.TempDir()
	for name, body := range map[string]string{
		"where.yaml": "default: [rack]\n", "sub/where": "default: [home]\nsteps: { build: rack }\n",
		"slip.yml": "default: [hme]\n", "home": "default: [rack]\n",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(here, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(here, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(here)
	for arg, want := range map[string]struct {
		at  string
		err []string
	}{
		"home":        {"home", nil}, // a name, though a file is called so
		"rack,home":   {"rack", nil},
		"where.yaml":  {"rack", nil},
		"./sub/where": {"rack", nil},
		"slip.yml":    {"", []string{"slip.yml", `"hme"`, "home, rack"}},
		"hme":         {"", []string{"--serve", `"hme"`, "home, rack"}},
		"home,":       {"", []string{"--serve", `""`}},
		"gone.yaml":   {"", []string{"gone.yaml", "no such file"}},
	} {
		serve, err := run.ReadServe(arg, served)
		if want.at != "" {
			if err != nil {
				t.Errorf("--serve %s: %v", arg, err)
				continue
			}
			err = run.CheckGraph(run.Options{Config: config, Graph: graph, Serve: serve, Hooks: run.Hooks{Gateways: &gatewayfake.Engines{}}}, nil)
			if at := serve.Steps["build"]; err != nil || at != want.at && (at != "" || serve.Default[0] != want.at) {
				t.Errorf("--serve %s gives %+v, %v; want %s", arg, serve, err, want.at)
			}
			continue
		}
		code, _, errOut, _ := yggServed(t, "--project", dir, "--config", config, "--graph", graph, "--serve", arg)
		if code != ExitRefused {
			t.Errorf("--serve %s: exit %d", arg, code)
		}
		for _, w := range want.err {
			if !strings.Contains(errOut, w) {
				t.Errorf("--serve %s says:\n%s\nwant %q in it", arg, errOut, w)
			}
		}
	}

	// The process that waits leaves the folder: a file is found from the caller's, and names stay names.
	for arg, want := range map[string]string{"where.yaml": filepath.Join(here, "where.yaml"), "./sub/where": filepath.Join(here, "sub/where"), "home,rack": "home,rack", "": ""} {
		f := &flags{serve: arg}
		absolutePaths(f)
		if f.serve != want {
			t.Errorf("--serve %q is %q for the second process, want %q", arg, f.serve, want)
		}
	}
}

// A config that did not load when ygg took its credentials, and loads a moment later, starts no run that lost its --serve.
func TestServeOfAConfigThatLoadsLater(t *testing.T) {
	t.Parallel()
	config := servedConfig(t, filepath.Join(t.TempDir(), "asked"))
	c := &command{ctx: t.Context()} // which has learnt no config
	if serve, err := c.serveOf(&flags{set: map[string]bool{"serve": true}, serve: "home", config: config}); err == nil || !strings.Contains(err.Error(), "loads only now") {
		t.Errorf("--serve is %+v, %v", serve, err)
	}
	gone := filepath.Join(t.TempDir(), "factory.yaml")
	if _, err := c.serveOf(&flags{set: map[string]bool{"serve": true}, serve: "home", config: gone}); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a config that is not there: %v", err)
	}
}

// A run whose steps have no place is refused before there is a copy, a container or a run folder, and before any
// credential's command runs: in a copy of the project, and in the project itself.
//
// serial: sets HOME and YGG_HOME.
func TestARefusedPlaceLeavesNothing(t *testing.T) {
	work := workFolder(t)
	dir, _ := leafProject(t, nil)
	mark := filepath.Join(t.TempDir(), "asked")
	config, graph := servedConfig(t, mark), sandboxGraph(t)
	entry := writeFile(t, "run.yaml", "default: [home]\nsteps: { biuld: home }\n")
	effort := writeFile(t, "factory.yaml", strings.Replace(read(t, config), "model: glimmer }", "model: glimmer, reasoning: high }", 1))
	text := read(t, config)
	i := strings.Index(text, "  planner: ")
	planner := func(role string) string {
		return writeFile(t, "factory.yaml", text[:i]+"  planner: "+role+text[i+strings.Index(text[i:], "\n"):])
	}
	list := strings.Replace(read(t, planner("{ agent: claude-code, model: haiku }")), "endpoints:\n", "endpoints:\n  claude: {}\n", 1)
	list, script := writeFile(t, "factory.yaml", list), planner("{ agent: scripted, model: none, options: { script: gone.yaml } }")
	for name, c := range map[string]struct {
		config string
		serve  []string
		want   string
	}{
		"several serve it":            {config, nil, "home and rack serve it"},
		"a step that the graph lacks": {config, []string{"--serve", entry}, `"biuld"`},
		"an effort it does not take":  {effort, []string{"--serve", "home,rack"}, `"high"`},
		"a model that claude lacks":   {list, nil, "haiku"},
		"what an adapter refuses":     {script, []string{"--serve", "home"}, "gone.yaml"},
	} {
		for _, place := range [][]string{nil, {"--disposable-clone"}} {
			args := append(append([]string{"--project", dir, "--config", c.config, "--graph", graph}, c.serve...), place...)
			code, _, errOut, box := yggServed(t, args...)
			if code != ExitRefused || !strings.Contains(errOut, c.want) {
				t.Errorf("%s %v: exit %d, want %q in:\n%s", name, place, code, c.want, errOut)
			}
			if _, err := os.Lstat(runcopy.Copies(work)); err == nil {
				t.Errorf("%s %v: a copy was begun", name, place)
			}
			if entries, _ := os.ReadDir(filepath.Join(dir, ".factory", "runs")); len(entries) > 0 {
				t.Errorf("%s %v: a run folder is left", name, place)
			}
			if len(box.Ups) != 0 {
				t.Errorf("%s %v: %d containers came up", name, place, len(box.Ups))
			}
			if _, err := os.Stat(mark); err == nil {
				t.Fatalf("%s %v: the credential's command ran", name, place)
			}
		}
	}

	// With a place, the same command does ask for the credential, of the endpoint that serves the step and of no other.
	if _, _, errOut, _ := yggServed(t, "--project", dir, "--config", config, "--graph", graph, "--serve", "home", "--disposable-clone"); read(t, mark) != "asked\n" {
		t.Errorf("the credential's commands ran %q times:\n%s", read(t, mark), errOut)
	}
}

// A server that rejects its credential in the middle of a run stops it, and the message names that endpoint and its
// command, not claude's.
//
// serial: sets HOME and YGG_HOME.
func TestARejectedCredentialNamesItsOwnEndpoint(t *testing.T) {
	workFolder(t)
	dir, _ := leafProject(t, nil)
	config := servedConfig(t, filepath.Join(t.TempDir(), "asked"))
	engines := &gatewayfake.Engines{Status: 401}
	box := &sandboxfake.Sandbox{Intercept: func(c gungnir.Cmd) (gungnir.ExecResult, bool) {
		return gungnir.ExecResult{ExitCode: 1}, c.Argv[0] == "opencode"
	}}
	code, out, errOut := yggAt(t.Context(), box, engines, "--project", dir, "--config", config, "--graph", sandboxGraph(t), "--serve", "rack", "--disposable-clone")
	if said := out + errOut; code != ExitFailed || len(engines.Sessions) != 1 || !strings.Contains(said, "endpoints.rack: the provider rejected the token (401), twice.") ||
		!strings.Contains(said, "where the command sh gets it, then run: ygg run resume") || strings.Contains(said, "endpoints.claude") {
		t.Errorf("exit %d after %d sessions:\n%s", code, len(engines.Sessions), said)
	}
}
