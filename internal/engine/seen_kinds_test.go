package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"testing"

	"github.com/ouroboric-dev/gungnir"

	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/run"
)

// Each of the five functions that stop a run records the gate file, the outputs that the stop shows and the commit of
// each leaf's branch, and every command in the gate file has the stop's code (change a-run-that-waits R1, T002).
func TestEveryKindOfStopRecordsItsWork(t *testing.T) {
	t.Parallel()
	advance := func(t *testing.T, r *run.Run) {
		t.Helper()
		if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusStopped {
			t.Fatalf("Advance() = %+v, %v", out, err)
		}
	}
	for _, c := range []struct {
		stops string // the function that makes the stop
		at    func(t *testing.T) *run.Run
		gate  gungnir.Gate
		shows []string // the nodes whose kept output the stop shows
		file  string   // the gate file, where the gate does not tell the stop apart: the ruling waits as the escalation does
	}{
		{"reachGate", func(t *testing.T) *run.Run {
			script := works(1) + "  build-spec:\n    - result: { status: ok, report: [] }\n"
			r := startWith(t, setup{mode: "step-by-step", pack: unitCheck, nodes: typedLoop + "  - { id: after, kind: gate, gate: feature }\n", script: script})
			advanceTo(t, r, "after")
			return r
		}, gungnir.GateFeature, []string{"build"}, ""},
		{"stopHard", func(t *testing.T) *run.Run {
			nodes := "  - { id: design, kind: agent, role: planner, prompt: p.md, scratch: true, input: [decisions, rejection, refusal], output: ygg.design/v1 }\n" +
				"  - { id: design-docs, kind: publish, from: design, to: docs }\n"
			script := "steps:\n  design:\n    - result: { status: ok, summary: could not, output: '{\"blocked\": {\"reason\": \"No way in.\"}}' }\n"
			r, _ := startSandboxed(t, nodes, script)
			onDay(r)
			advance(t, r)
			return r
		}, gungnir.GateExternalInput, []string{"design"}, ""},
		{"stopEscalation", func(t *testing.T) *run.Run {
			r := startLoop(t, "unattended", neverPasses())
			advance(t, r)
			return r
		}, gungnir.GateEscalation, []string{"build"}, ""},
		{"stopForRuling", func(t *testing.T) *run.Run {
			r := rulingRun(t, "key-points", "", noGateNodes, noGatePlan(), contractAnswer(scenarioContract), contractAnswer(ruledContract))
			toDisputedLoop(t, r)
			if err := Reject(bg, r, "p-t001-implement", Reason(theRuling)); err != nil {
				t.Fatal(err)
			}
			advance(t, r)
			return r
		}, gungnir.GateEscalation, []string{"api-contract"}, "gates/p-t001-implement-ruling-1.md"},
		{"stopAtPart", func(t *testing.T) *run.Run {
			p := fourInOrder()
			r := runInParts(t, "unattended", p, buildSteps(p))
			standsAt(t, r, report, api)
			return r
		}, gungnir.GatePartDone, nil, ""},
	} {
		t.Run(c.stops, func(t *testing.T) {
			t.Parallel()
			r := c.at(t)
			if r.State.PendingGate != c.gate {
				t.Fatalf("the run waits at a %q stop, want %q", r.State.PendingGate, c.gate)
			}
			stop := wantStopRecord(t, r) // the gate file, the hash of each file and the code of each command
			if c.file != "" {
				wantRecorded(t, stop, gungnir.SeenGateFile, c.file)
			}
			for _, node := range c.shows {
				out, kept := r.State.Outputs[node]
				if !kept {
					t.Fatalf("the run keeps no output of %s: %v", node, r.State.Outputs)
				}
				wantRecorded(t, stop, gungnir.SeenOutput, out.Path)
			}
			commits := map[string]string{}
			for _, it := range stop.Shown {
				if it.Kind == gungnir.SeenCommit {
					commits[it.Name] = it.Hash
				}
			}
			for repo, leaf := range r.State.Leaves {
				head, err := git.Run(bg, filepath.Join(r.Project, filepath.FromSlash(repo)), "rev-parse", "-q", "--verify", "refs/heads/"+leaf.Branch)
				if err != nil {
					continue // the leaf has no such branch yet
				}
				if commits[repo] != head {
					t.Errorf("the record has the commit %q of %s, want %s", commits[repo], repo, head)
				}
				delete(commits, repo)
			}
			if len(commits) != 0 {
				t.Errorf("the record holds commits of no leaf's branch: %v", commits)
			}
			t.Logf("%d items, %d leaves", len(stop.Shown), len(r.State.Leaves))
		})
	}
}

// A publish node records the path and the SHA-256 of each file it writes (change a-run-that-waits T002).
func TestAPublishNodeRecordsPathAndHash(t *testing.T) {
	t.Parallel()
	nodes := "  - { id: design, kind: agent, role: planner, prompt: p.md, scratch: true, input: [rejection], output: ygg.design/v1 }\n" +
		"  - { id: design-docs, kind: publish, from: design, to: docs }\n  - { id: design-gate, kind: gate, gate: design }\n"
	r := start(t, "step-by-step", "", nodes, publishScript)
	onDay(r)
	advanceTo(t, r, "design-gate")
	got := map[string]string{}
	for _, f := range r.State.Published["design-docs"] {
		got[f.Path] = f.SHA256
	}
	if len(got) != 2 {
		t.Fatalf("the publish node recorded %+v", r.State.Published["design-docs"])
	}
	for _, path := range []string{designJSON, designMD} {
		sum := sha256.Sum256([]byte(readFile(t, filepath.Join(r.Project, filepath.FromSlash(path)))))
		if want := hex.EncodeToString(sum[:]); got[path] != want {
			t.Errorf("%s is recorded as %q, want %s", path, got[path], want)
		}
	}
}
