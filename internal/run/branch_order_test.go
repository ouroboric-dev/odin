package run_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// A copy in which no repository has a branch of the run never began (runcopy.NoRun), and its folder may be deleted. So no branch of a
// run may be there before its run.json: a git that comes first on PATH looks for one before and after each command.
//
// serial: sets PATH.
func TestNoBranchOfARunBeforeItsRecords(t *testing.T) {
	graph, err := filepath.Abs("../../testdata/toy")
	if err != nil {
		t.Fatal(err)
	}
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	for name, leaves := range map[string][]string{"a leaf that is there": {"repos/app"}, "a leaf that the run creates": nil} {
		t.Run(name, func(t *testing.T) {
			project, state, bin := treetest.Project(t, leaves...), t.TempDir(), t.TempDir()
			calls, early := filepath.Join(state, "calls"), filepath.Join(state, "early")
			script := "{ agent: scripted, model: none, options: { script: " + filepath.Join(graph, "script.yaml") + " } }"
			config := filepath.Join(state, "factory.yaml")
			look := `look() {
  if [ -n "$(find "$P" -path '*/refs/heads/ygg/*' -type f)" ] && [ -z "$(find "$P/.factory/runs" -name run.json 2>/dev/null)" ]; then echo "$*" >>"$S/early"; fi
}
`
			for path, body := range map[string]string{
				config: "roles:\n  planner: " + script + "\n  implementer: " + script + "\nbudget:\n  per_run: { tokens: 1000, turns: 100 }\n" +
					"  per_day: { tokens: 1500, turns: 200 }\n  journal: " + filepath.Join(state, "spend") + "\n",
				filepath.Join(bin, "git"): "#!/bin/sh\nP='" + project + "'\nS='" + state + "'\n" + look + "echo >>\"$S/calls\"\nlook before \"$@\"\n'" + real + "' \"$@\"\ncode=$?\nlook after \"$@\"\nexit $code\n",
			} {
				if err := os.WriteFile(path, []byte(body), 0o700); err != nil { //nolint:gosec // git must run
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
			r, err := run.Start(t.Context(), run.Options{Project: project, Config: config, Graph: graph})
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			if n, err := os.Stat(calls); err != nil || n.Size() < 3 {
				t.Fatalf("the test's git was not used: %v", err)
			}
			if said, err := os.ReadFile(early); err == nil {
				t.Errorf("a branch of the run was there before its run.json, at:\n%s", said)
			}
			if at, err := git.Run(t.Context(), filepath.Join(project, "repos", "app"), "rev-parse", "--verify", run.Branch(r.State.ID)); err != nil {
				t.Errorf("the leaf has no branch of the run: %q, %v", at, err)
			}
		})
	}
}
