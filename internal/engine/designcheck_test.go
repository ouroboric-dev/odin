package engine

import (
	"slices"
	"testing"

	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
)

// designChecked runs a loop's typed check, a merge gate, a pointer move and an exec node in the leaves' sandboxes,
// with the design input in dir ("" for none), and returns the run and the sandbox.
func designChecked(t *testing.T, dir string) (*run.Run, *sandboxfake.Sandbox) {
	t.Helper()
	nodes := "  - { id: build, kind: loop, repo: repos/web, role: planner, prompt: p.md, checks: [unit], input: [rejection, refusal, open_findings, check_results], output: ygg.implement/v1 }\n" +
		"  - { id: merge, kind: merge, repo: repos/web, checks: [gate] }\n" +
		"  - { id: move, kind: pointer, repo: repos/web, checks: [move] }\n" +
		"  - { id: touch, kind: exec, repo: repos/web, run: [echo, touched] }\n"
	web := acceptanceRealm("web-toy", "", false, "registry.npmjs.org", "")
	web.pack = "checks:\n" + typedCheck(t, "unit", nil, nil) + "  gate: [\"true\"]\n  move: [\"true\", move]\n" + toySandboxBlock(false, "registry.npmjs.org")
	fake := &sandboxfake.Sandbox{}
	r := startRealms(t, realmsSetup{mode: "unattended", nodes: nodes, script: loopBuildScript, realms: []realmFiles{web},
		leaves: map[string]string{"repos/web": "web-toy"}, design: dir, sandbox: fake})
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
	}
	return r, fake
}

// The design-copy check of a UI leaf compares design/ with the hash the run records (spec §9.5): every command Odin
// runs in a leaf's sandbox for a check or an exec node is given it, from run.json, never from anything the leaf holds.
func TestEveryCheckInALeafSandboxIsGivenTheRunsDesignHash(t *testing.T) {
	t.Parallel()
	dir, in := designFixture(t)
	r, fake := designChecked(t, dir)
	if r.State.DesignSHA256 != in.SHA256 {
		t.Fatalf("the run records %q, want %s", r.State.DesignSHA256, in.SHA256)
	}
	seen := map[string]bool{}
	for _, c := range fake.Execs {
		var node string
		switch {
		case c.Env["YGG_CHECK_RESULT"] != "":
			node = "loop"
		case slices.Equal(c.Argv, []string{"true"}):
			node = "merge"
		case slices.Equal(c.Argv, []string{"true", "move"}):
			node = "move"
		case slices.Equal(c.Argv, []string{"echo", "touched"}):
			node = "exec"
		default:
			continue
		}
		seen[node] = true
		if got := c.Env[DesignEnv]; got != in.SHA256 {
			t.Errorf("%s ran %q with %s=%q, want %s", node, c.Argv, DesignEnv, got, in.SHA256)
		}
	}
	if len(seen) != 4 {
		t.Errorf("saw the commands of %v, want the loop's check, the merge's, the move's and the exec node's", seen)
	}
}

func TestARunWithNoDesignInputGivesNoDesignHash(t *testing.T) {
	t.Parallel()
	_, fake := designChecked(t, "")
	for _, c := range fake.Execs {
		if v, ok := c.Env[DesignEnv]; ok {
			t.Errorf("%q ran with %s=%q in a run with no design input", c.Argv, DesignEnv, v)
		}
	}
}
