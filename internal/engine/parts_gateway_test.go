package engine

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/gatewayfake"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
)

// A run that waits between two repositories, begun with no gateway, is taken up with Claude Code roles. Without the
// gateway's image nothing changes and the run still waits. With it, the approval opens no gateway, and the sessions of
// the part go through one.
func TestARunThatWaitsBetweenPartsGetsAGateway(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(report, needs(api, "a.txt")))
	r := runInParts(t, "unattended", p, buildSteps(p), inToySandbox)
	standsAt(t, r, report, api)
	isMerged(t, r, api)
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	project, operator, id, config := r.Project, r.Operator, r.State.ID, r.State.ConfigPath
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	was, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	cfg := string(was)
	scriptedRole := "{ agent: scripted, model: none, options: { script: script.yaml } }"
	if !strings.Contains(cfg, scriptedRole) {
		t.Fatalf("no scripted role in %s", cfg)
	}
	if err := os.WriteFile(config, []byte("endpoints:\n  claude: {}\n"+strings.ReplaceAll(cfg, scriptedRole, "{ agent: claude-code, model: sonnet }")), 0o600); err != nil {
		t.Fatal(err)
	}
	box, engines := &sandboxfake.Sandbox{}, &gatewayfake.Engines{NoImage: true}
	box.Intercept = func(cmd gungnir.Cmd) (gungnir.ExecResult, bool) {
		if cmd.Argv[0] != "claude" {
			return gungnir.ExecResult{}, false
		}
		out := "{}\n" // no result: the session fails, and how it got there is what is looked at
		if slices.Contains(cmd.Argv, "--version") {
			out = "2.1.0 (Claude Code)\n"
		}
		_, _ = cmd.Stdout.Write([]byte(out))
		return gungnir.ExecResult{}, true
	}
	open := func() (*run.Run, error) {
		return run.OpenWith(bg, project, id, "", run.Hooks{Gateways: engines,
			NewSandbox: func(*run.SandboxSetup, string) (gungnir.Sandbox, error) { return box, nil }},
			run.WithCredentials(madeUpCredentials(t)))
	}
	state := func() string {
		t.Helper()
		data, err := os.ReadFile(run.Dir(project, id) + "/run.json")
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	before := state()
	if again, err := open(); err == nil {
		again.Close()
		t.Fatal("a run without the gateway's image was opened")
	} else if !strings.Contains(err.Error(), "ygg sandbox build") {
		t.Fatal(err)
	}
	if state() != before {
		t.Error("the refusal changed the run")
	}
	engines.NoImage = false
	again, err := open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { again.Close() })
	again.Operator = operator
	if _, _, err := ApprovePart(bg, again, schema.Decisions{}, PartAnswer{}); err != nil {
		t.Fatal(err)
	}
	if opened, _ := engines.Count(); opened != 0 {
		t.Errorf("an approval between two parts opened %d gateway(s)", opened)
	}
	if out, err := Advance(bg, again); err != nil {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	if opened, _ := engines.Count(); opened != 1 || len(engines.Sessions) == 0 {
		t.Fatalf("%d gateway(s), %d session(s) through it", opened, len(engines.Sessions))
	}
	held := 0
	for _, up := range box.Ups {
		if len(up.Gateways) > 0 {
			held++
		}
		if slices.Contains(up.Egress, "api.anthropic.com") {
			t.Errorf("the sandbox %s opens the provider", up.Name)
		}
	}
	if held == 0 {
		t.Error("no sandbox names the gateway")
	}
}
