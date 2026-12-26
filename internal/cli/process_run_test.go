package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// A library graph's fixture: flow holds the graph short, a design session, its gate and a use of the step
// parts/build; parts holds the step. The toy realm serves the leaf repos/app, and the toy script answers.
const shortGraph = `name: short
version: 1.0.0
schema: 3
serves: [toy]
params:
  turns: { kind: count, default: 5, min: 1, max: 9, sets: build.turns }
nodes:
  - { id: design, kind: agent, role: planner, prompt: prompts/design.md, repo: repos/app, input: [rejection], output: ygg.implement/v1 }
  - { id: design-gate, kind: gate, gate: design }
  - { id: build, step: parts/build, repo: repos/app }
`

const shortStep = `name: build
version: 1.0.0
role: implementer
prompt: prompt.md
input: [rejection, refusal]
output: ygg.implement/v1
params:
  turns: { kind: count, default: 3, min: 1, max: 20, sets: max_turns }
`

// libGit runs git in dir with an identity of its own and no global config.
func libGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

// libRepo makes a git repo at dir with the files, committed.
func libRepo(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for p, body := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, p), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	libGit(t, dir, "init", "-q")
	libGit(t, dir, "add", "-A")
	libGit(t, dir, "commit", "-q", "-m", "the library")
}

func TestALibraryGraphRunsFromTheCommandLine(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	flow, parts, store := filepath.Join(base, "flow"), filepath.Join(base, "parts"), filepath.Join(base, "realms")
	libRepo(t, flow, map[string]string{"library.yaml": "name: flow\nlevels: [graphs]\n", "graphs/short/graph.yaml": shortGraph,
		"graphs/short/prompts/design.md": "Write design.\n"})
	libRepo(t, parts, map[string]string{"library.yaml": "name: parts\nlevels: [steps]\n", "steps/build/step.yaml": shortStep,
		"steps/build/prompt.md": "Write build.\n"})
	if err := os.CopyFS(filepath.Join(store, "toy"), os.DirFS(toyRealm(t))); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(toyRealm(t), "script.yaml")
	config := filepath.Join(t.TempDir(), "factory.yaml")
	body := withJournal(t, "roles:\n  planner: { agent: scripted, model: none, options: { script: "+script+" } }\n"+
		"  implementer: { agent: scripted, model: none, options: { script: "+script+" } }\n"+
		"budget:\n  per_run: { tokens: 100000, turns: 100 }\n  per_day: { tokens: 200000, turns: 200 }\n"+
		"realms:\n  dir: "+store+"\nlibraries:\n  flow: { dir: "+flow+" }\n  parts: { dir: "+parts+" }\n")
	if err := os.WriteFile(config, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	newProject := func() string {
		return treetest.Build(t, treetest.Node{Owner: "ouroboric-dev", Visibility: "private", Children: map[string]treetest.Node{
			"repos/app": {Owner: "ouroboric-dev", Visibility: "private", Leaf: true, Pin: treetest.Pin{Realm: "toy", Version: "0.3.0"}}}})
	}

	// Flags a library run refuses before anything is made.
	dir := newProject()
	for name, args := range map[string][]string{
		"--set twice":           {"--set", "turns=2", "--set", "turns=3"},
		"--library with no dir": {"--library", "flow"},
		"--library twice":       {"--library", "flow=" + flow, "--library", "flow=" + parts},
	} {
		code, _, errOut := ygg(t, append([]string{"run", "--disposable-clone", "--project", dir, "--config", config, "--graph", "flow/short"}, args...)...)
		if code != ExitRefused {
			t.Errorf("%s: exit %d, %q; want %d", name, code, errOut, ExitRefused)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".factory", "runs")); err == nil {
		t.Error("a refused run made a run folder")
	}

	// A run sets a parameter, reads a library from a folder, stops at its gate, and an approval runs the step.
	local := filepath.Join(t.TempDir(), "parts")
	if err := os.CopyFS(local, os.DirFS(parts)); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", "flow/short", "--set", "turns=4", "--library", "parts="+local)
	if code != ExitStopped || !strings.Contains(out, "stopped at approval point design-gate") {
		t.Fatalf("run: exit %d:\n%s%s", code, out, errOut)
	}
	id := runID(t, dir)
	graph, err := os.ReadFile(filepath.Join(dir, ".factory", "runs", id, "process", "graph.yaml"))
	if err != nil || !strings.Contains(string(graph), "max_turns: 4") {
		t.Errorf("the process pack's graph.yaml (%v):\n%s", err, graph)
	}
	if code, out, errOut := ygg(t, "run", "approve", id, "design-gate", "--project", dir); code != ExitDone {
		t.Fatalf("approve: exit %d:\n%s%s", code, out, errOut)
	}
	u, err := schema.LoadUmbrella(dir)
	if err != nil || len(u.Libraries) != 1 || u.Libraries["flow"] == "" {
		t.Errorf("umbrella.yaml pins %v (%v), want flow alone", u.Libraries, err)
	}
}
