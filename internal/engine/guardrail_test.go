package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/run"
)

// guardOutTxt is a leaf's guardrails.yaml that guards out.txt, the file that okScript's agent writes.
const guardOutTxt = "version: 1\nguarded:\n  - path: out.txt\n    why: the file the tests guard\n"

const guardMerge = build + "  - { id: merge, kind: merge, repo: repos/app, checks: [unit] }\n"

func TestAGuardedPathStopsTheMergeAtGuardrailChangeInEveryMode(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"step-by-step", "key-points", "unattended"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			r := startWith(t, setup{mode: mode, pack: packChecks, nodes: guardMerge, script: okScript,
				leafFiles: map[string]string{"guardrails.yaml": guardOutTxt}})
			base := r.State.Leaves["repos/app"].Base
			out, err := Advance(bg, r)
			if err != nil || out.Status != run.StatusStopped || out.Gate != "merge" || r.State.PendingGate != gungnir.GateGuardrailChange {
				t.Fatalf("Advance() = %+v, %v (pending %s); want a stop at guardrail-change", out, err, r.State.PendingGate)
			}
			l, _ := r.Leaf("repos/app")
			if main, _ := l.Rev(bg, "main"); main != base {
				t.Error("main moved although the gate stopped")
			}
			b, err := os.ReadFile(filepath.Join(r.Dir, "gates", "merge-1.md"))
			if err != nil || !strings.Contains(string(b), "out.txt") || !strings.Contains(string(b), "the file the tests guard") {
				t.Errorf("gate file = %q, %v; want the path and its why", b, err)
			}
			if strings.Contains(string(b), "generated files") {
				t.Errorf("gate file = %q; it speaks of generated files, which is the shrink guard's text", b)
			}
			if !strings.Contains(string(b), "Approving lets this land go through") || !strings.Contains(string(b), "for this one only") {
				t.Errorf("gate file = %q; want what approving does, and that it is for this land only", b)
			}
			if strings.Contains(ledgerText(t, r), `"ygg.node.id":"merge","event":"node_finished"`) {
				t.Error("the ledger says the merge node finished")
			}
		})
	}
}

func TestAnApprovedGuardrailChangeLandsAndTheWaiverIsForThatLandOnly(t *testing.T) {
	t.Parallel()
	r := startWith(t, setup{mode: "unattended", pack: packChecks, nodes: guardMerge, script: okScript,
		leafFiles: map[string]string{"guardrails.yaml": guardOutTxt}})
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusStopped {
		t.Fatalf("Advance() = %+v, %v; want a stop", out, err)
	}
	if err := Reject(bg, r, "merge", Reason("no")); err == nil {
		t.Error("Reject() of a hard stop succeeded; a hard stop takes approve, or a new run")
	}
	if err := Approve(bg, r, "merge", Note(r, "merge", "the guarded file is meant to change")); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() after approval = %+v, %v", out, err)
	}
	l, _ := r.Leaf("repos/app")
	main, _ := l.Rev(bg, "main")
	if head, _ := l.Head(bg); main != head {
		t.Errorf("main %s, head %s; want the approved work landed", main, head)
	}
	if r.State.GuardWaived["merge"] {
		t.Error("the waiver is still set after the land it was for")
	}
}

func TestAShrinkGuardApprovalDoesNotPassAGuardrailStop(t *testing.T) {
	t.Parallel()
	r := startWith(t, setup{mode: "unattended", pack: packChecks, nodes: guardMerge, script: okScript,
		leafFiles: map[string]string{"guardrails.yaml": guardOutTxt}})
	r.State.Waived["merge"] = true // a shrink-guard waiver on the same node
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusStopped || r.State.PendingGate != gungnir.GateGuardrailChange {
		t.Fatalf("Advance() = %+v, %v (pending %s); a shrink waiver must not excuse a guardrail stop", out, err, r.State.PendingGate)
	}
}

func TestAMergeThatTouchesNoGuardedPathLandsWithAListInTheLeaf(t *testing.T) {
	t.Parallel()
	list := "version: 1\nguarded:\n  - path: elsewhere/**\n    why: not touched\n"
	r := startWith(t, setup{mode: "unattended", pack: packChecks, nodes: guardMerge, script: okScript,
		leafFiles: map[string]string{"guardrails.yaml": list}})
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want done: the stop must not fire on every run", out, err)
	}
}

func TestAStateWrittenBeforeTheWaiverRecordResumes(t *testing.T) {
	t.Parallel()
	r := startPack(t, "key-points", "", packChecks, guardMerge, okScript)
	r.State.GuardWaived = nil // a run.json written before the field has none
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	s, err := run.LoadState(r.Dir)
	if err != nil || s.GuardWaived == nil {
		t.Errorf("LoadState() = %+v, %v; want the record made again, empty", s, err)
	}
}
