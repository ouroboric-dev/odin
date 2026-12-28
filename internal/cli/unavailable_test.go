package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/engine"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
	"github.com/ouroboric-dev/odin/internal/shell"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// Spec §7.3 at the command line: a loop that stopped because a check could not reach its service waits for a person
// (exit 3), offers a rejection only, and refuses an approval in words. The run gets to its stop with a fake sandbox,
// whose check writes a typed result with one failure of the kind service; the commands after it open the run as the
// real command line does, with the stubs of engineStub for the engine.
//
// serial: uses a helper that changes the process environment.
func TestApprovingALoopWhoseCheckDidNotRunIsRefusedAtTheCommandLine(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	realm, cfgDir := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(realm, "t"), 0o755)
	const down = `{"check":"unit","passed":false,"exit_code":1,"timed_out":false,"duration_ms":1,"failures":[{"kind":"service","message":"postgres at db:5432 did not answer in 30 s"}]}`
	check := "checks:\n  unit: [sh, -c, 'printf ''%s'' ''" + down + "'' > \"$YGG_CHECK_RESULT\"; exit 1']\n"
	loop := "  - { id: build, kind: loop, repo: repos/app, role: planner, prompt: p.md, attempts: 3, checks: [unit], input: [rejection, refusal, open_findings, check_results], output: ygg.implement/v1 }\n"
	for p, body := range map[string]string{
		filepath.Join(realm, "t", "LICENSE"): "MIT\n",
		filepath.Join(realm, "pack.yaml"):    "name: test\nversion: 0.1.0\ngraph: graph.yaml\n" + check + gradePack,
		filepath.Join(realm, "graph.yaml"):   "name: test\nversion: 1.0.0\nschema: 2\nnodes:\n" + loop,
		filepath.Join(realm, "p.md"):         "Do the work.\n",
		filepath.Join(cfgDir, "script.yaml"): "steps:\n  build:\n    - actions: [ { write: { path: build.txt, content: \"done\\n\" } } ]\n      result: { status: ok, summary: built, output: '{\"summary\": \"done\"}' }\n",
		filepath.Join(cfgDir, "factory.yaml"): "mode: key-points\nroles:\n  planner: { agent: scripted, model: none, options: { script: script.yaml } }\n" +
			"budget:\n  per_run: { tokens: 100000, turns: 100 }\n  per_day: { tokens: 200000, turns: 200 }\nsandbox:\n  engine: unix:///run/ygg-test.sock\n",
	} {
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	dir := treetest.Project(t, "repos/app")
	h := run.Hooks{NewSandbox: func(*run.SandboxSetup, string) (gungnir.Sandbox, error) { return &sandboxfake.Sandbox{}, nil }}
	r, err := run.Start(context.Background(), run.Options{Project: dir, Config: filepath.Join(cfgDir, "factory.yaml"), Graph: realm, Hooks: h})
	if err != nil {
		t.Fatal(err)
	}
	out, err := engine.Advance(context.Background(), r)
	id := r.State.ID
	r.Close()
	if err != nil || out.Status != run.StatusStopped || out.Gate != "build" {
		t.Fatalf("Advance() = %+v, %v; want a stop at the loop", out, err)
	}
	engineStub(t, "{}", "[]")

	code, text, _ := ygg(t, "view", "status", id, "--project", dir)
	if code != ExitDone || !strings.Contains(text, "waiting:  build (escalation)") || !strings.Contains(text, "in attempt 1 (check-unavailable), 0 finding(s) open") {
		t.Errorf("status: exit %d:\n%s", code, text)
	}
	code, text, errOut := ygg(t, "run", "approve", id, "build", "--note", "the database was down", "--project", dir)
	if code != ExitRefused || !strings.Contains(errOut, "its check unit could not run, and a check that did not run has passed nothing") || !strings.Contains(errOut, "reject the stop to run the checks again") {
		t.Errorf("approve: exit %d, %q%q; want a refusal that says a check that did not run has passed nothing", code, text, errOut)
	}
	s, err := run.LoadState(run.Dir(dir, id))
	if err != nil || s.Status != run.StatusStopped || s.Pending != "build" || s.Loops["build"].Escalation == nil || s.Loops["build"].State.Passed {
		t.Errorf("after the refused approval the run is %+v, %v; want it stopped at the loop as it was", s, err)
	}
	// The run stays stopped, with exit 3, and the stop offers a rejection only.
	code, text, errOut = ygg(t, "run", "resume", id, "--project", dir)
	if code != ExitStopped || !strings.Contains(text, "stopped at approval point build, which takes no approval") || !strings.Contains(text, "ygg run reject "+id+" build --seen "+codeIn(t, text)+" --project "+shell.Line(dir)+" --reason") || strings.Contains(text, "ygg run approve") {
		t.Errorf("resume: exit %d:\n%s%s\nwant exit 3 and a stop that offers a rejection only", code, text, errOut)
	}
}
