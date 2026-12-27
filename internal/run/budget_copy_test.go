package run_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/budget"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// copyOfProject is the project's copy that runcopy.Make made of project in work, for a run of that id.
func copyOfProject(t *testing.T, work, project, id string) string {
	t.Helper()
	c, _, err := runcopy.Make(t.Context(), runcopy.Spec{Work: work, Run: id, Project: project})
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(runcopy.Root(work, id), c.Name)
}

func TestTheDayCapCountsAllCopies(t *testing.T) {
	t.Parallel()
	project, work, state := treetest.Project(t, "repos/app"), t.TempDir(), t.TempDir()
	graph, err := filepath.Abs("../../testdata/toy")
	if err != nil {
		t.Fatal(err)
	}
	script := "{ agent: scripted, model: none, options: { script: " + filepath.Join(graph, "script.yaml") + " } }"
	config := filepath.Join(state, "factory.yaml")
	if err := os.WriteFile(config, []byte("roles:\n  planner: "+script+"\n  implementer: "+script+"\nbudget:\n"+
		"  per_run: { tokens: 1000, turns: 100 }\n  per_day: { tokens: 1500, turns: 200 }\n  journal: "+filepath.Join(state, "spend")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	start := func(id string) *run.Run {
		t.Helper()
		r, err := run.Start(t.Context(), run.Options{Project: copyOfProject(t, work, project, id), Operator: project, Config: config, Graph: graph})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	first, second := start("20261225-090000-a1b2c3"), start("20261225-091000-d4e5f6")
	defer second.Close()
	if first.Project == project || first.Project == second.Project {
		t.Fatalf("the runs work in %s and %s, not in a copy each", first.Project, second.Project)
	}

	if err := first.Spend("a", gungnir.Usage{InTok: 900, Turns: 1}); err != nil {
		t.Fatal(err)
	}
	if hit := second.Meter().Check(); hit != nil {
		t.Fatalf("the second is refused below the cap: %v", hit)
	}
	head, err := git.Run(t.Context(), first.Project, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	// A command that takes the run up again names the project as the start did.
	first.Close()
	again, err := run.Open(t.Context(), first.Project, first.State.ID, "", run.WithOperator(run.Operator{Project: project, Start: head}))
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if err := again.Spend("b", gungnir.Usage{InTok: 50, Turns: 1}); err != nil {
		t.Fatal(err)
	}
	if err := second.Spend("a", gungnir.Usage{InTok: 550, Turns: 1}); err != nil {
		t.Fatal(err)
	}
	if hit := second.Meter().Check(); hit == nil || hit.Scope != gungnir.CapDay || !strings.Contains(hit.Error(), "per-day tokens cap is reached: 1500 used of 1500") {
		t.Errorf("the second at the cap for a day: %v", hit)
	}

	data, err := os.ReadFile(second.Setup.Journal.File(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 3 {
		t.Errorf("the journal has %d lines, want 3:\n%s", len(lines), data)
	}
	for _, line := range lines {
		var e budget.Entry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatal(err)
		}
		if e.Project != project {
			t.Errorf("the line of node %s of run %s holds the project %s, want %s", e.Node, e.Run, e.Project, project)
		}
	}
}
