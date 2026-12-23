package engine

import (
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
)

// standaloneRealm is a realm whose pack has a standalone block: the leaf with an API runs lint, the standalone leaf
// runs lint and then prerender, with a command of its own.
func standaloneRealm() realmFiles {
	pack := "checks:\n  lint: [echo, pack-lint]\n  prerender: [echo, pack-prerender]\n" +
		"leaf:\n  description: A leaf.\n  template: t\n  first_commit: [LICENSE]\n  implementer: prompts/implementer.md\n  checks: [lint]\n" +
		"  standalone:\n    template: t\n    checks: [lint, prerender]\n    commands:\n      prerender: [/opt/ygg/checks/prerender.sh]\n" +
		toySandboxBlock(false, "proxy.golang.org")
	return realmFiles{name: "shaped", version: "0.1.0", pack: pack,
		files: map[string]string{"p.md": "Graph prompt.\n", "prompts/implementer.md": "Build it.\n", "t/LICENSE": "MIT\n"}}
}

// checksOfLoop runs the ladder of a task loop on repo, one rung after another, and returns the commands the
// sandbox ran for it and the check_result lines of the ledger.
func checksOfLoop(t *testing.T, repo string, ladder []string) (cmds [][]string, results string) {
	t.Helper()
	fake := &sandboxfake.Sandbox{}
	r := startRealms(t, realmsSetup{mode: "unattended", realms: []realmFiles{standaloneRealm()}, sandbox: fake, script: "steps: {}\n",
		nodes:    "  - { id: touch-site, kind: exec, run: [echo, site], repo: repos/site }\n  - { id: touch-web, kind: exec, run: [echo, web], repo: repos/web }\n",
		leaves:   map[string]string{"repos/site": "shaped", "repos/web": "shaped", "repos/api": "shaped"},
		consumes: map[string][]string{"repos/site": {}, "repos/web": {"repos/api"}}})
	fake.Intercept = func(c gungnir.Cmd) (gungnir.ExecResult, bool) {
		if c.Argv[0] == "echo" || strings.HasPrefix(c.Argv[0], "/opt/") { // the checks, not the plumbing around them
			cmds = append(cmds, c.Argv)
		}
		return gungnir.ExecResult{}, true
	}
	n := schema.Node{ID: "implement", Kind: schema.KindLoop, Repo: repo, Realm: "shaped", Checks: ladder}
	steps := &loopSteps{r: r, n: n, rec: &run.LoopRecord{State: *jormungandr.NewState(loopConfig(n))}}
	for _, name := range ladder {
		out, err := steps.Check(bg, 1, name)
		if err != nil || !out.Passed {
			t.Fatalf("Check(%s) = %+v, %v", name, out, err)
		}
	}
	var lines []string
	for _, l := range strings.Split(ledgerText(t, r), "\n") {
		if strings.Contains(l, `"event":"check_result"`) {
			lines = append(lines, l)
		}
	}
	return cmds, strings.Join(lines, "\n")
}

func TestATaskLoopOnAStandaloneLeafRunsTheStandaloneLadder(t *testing.T) {
	t.Parallel()
	cmds, results := checksOfLoop(t, "repos/site", []string{"lint", "prerender"})
	if len(cmds) != 2 || strings.Join(cmds[0], " ") != "echo pack-lint" || strings.Join(cmds[1], " ") != "/opt/ygg/checks/prerender.sh" {
		t.Errorf("the sandbox ran %v; want lint with the pack's command, then prerender with the standalone command", cmds)
	}
	for _, want := range []string{"lint: exit 0", "prerender: exit 0"} {
		if !strings.Contains(results, want) {
			t.Errorf("the check results lack %q:\n%s", want, results)
		}
	}
}

func TestATaskLoopOnALeafWithAnAPIRunsLeafChecksOnly(t *testing.T) {
	t.Parallel()
	cmds, results := checksOfLoop(t, "repos/web", []string{"lint"})
	if len(cmds) != 1 || strings.Join(cmds[0], " ") != "echo pack-lint" {
		t.Errorf("the sandbox ran %v; want lint with the pack's command", cmds)
	}
	if !strings.Contains(results, "lint: exit 0") || strings.Contains(results, "prerender") {
		t.Errorf("the check results:\n%s", results)
	}
}
