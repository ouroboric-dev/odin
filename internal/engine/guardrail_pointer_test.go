package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/run"
)

const guardMove = guardMerge + "  - { id: move, kind: pointer, repo: repos/app, checks: [unit], acceptance: [e2e] }\n"

// guardProject commits a guardrails.yaml in the run's project.
func guardProject(t *testing.T, r *run.Run, list string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(r.Project, "guardrails.yaml"), []byte(list), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "guardrails.yaml"}, {"commit", "-q", "-m", "guardrails.yaml"}} {
		if _, err := git.Run(bg, r.Project, args...); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAGuardedPointerStopsTheMoveAtGuardrailChange(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"step-by-step", "key-points", "unattended"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			r := startWith(t, setup{mode: mode, pack: packChecks, nodes: guardMove, script: okScript})
			guardProject(t, r, "version: 1\nguarded:\n  - path: repos/app\n    why: the release of the app\n")
			head, _ := git.Run(bg, r.Project, "rev-parse", "HEAD")
			out, err := Advance(bg, r)
			if err != nil || out.Status != run.StatusStopped || out.Gate != "move" || r.State.PendingGate != gungnir.GateGuardrailChange {
				t.Fatalf("Advance() = %+v, %v (pending %s); want a stop at guardrail-change", out, err, r.State.PendingGate)
			}
			if now, _ := git.Run(bg, r.Project, "rev-parse", "HEAD"); now != head {
				t.Error("the project moved although the move stopped")
			}
			if b, err := os.ReadFile(filepath.Join(r.Dir, "gates", "move-1.md")); err != nil || !strings.Contains(string(b), "repos/app") || !strings.Contains(string(b), "the release of the app") {
				t.Errorf("gate file = %q, %v; want the path and its why", b, err)
			}
			if b, _ := os.ReadFile(filepath.Join(r.Dir, "gates", "move-1.md")); strings.Contains(string(b), "generated files") ||
				!strings.Contains(string(b), "Approving lets this move go through") {
				t.Errorf("gate file = %q; want what approving does, in words about the move", b)
			}
			if err := Approve(bg, r, "move", Note(r, "move", "the release is meant")); err != nil {
				t.Fatal(err)
			}
			if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
				t.Fatalf("Advance() after approval = %+v, %v", out, err)
			}
			l, _ := r.Leaf("repos/app")
			main, _ := l.Rev(bg, "main")
			if got, _ := git.Run(bg, r.Project, "rev-parse", "HEAD:repos/app"); got != main {
				t.Errorf("the project points at %s, want the approved move to %s", got, main)
			}
			if r.State.GuardWaived["move"] {
				t.Error("the waiver is still set after the move it was for")
			}
		})
	}
}

func TestAnUnguardedPointerMovesWithAListInTheProject(t *testing.T) {
	t.Parallel()
	r := startWith(t, setup{mode: "unattended", pack: packChecks, nodes: guardMove, script: okScript})
	guardProject(t, r, "version: 1\nguarded:\n  - path: elsewhere\n    why: not moved\n")
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want done", out, err)
	}
}
