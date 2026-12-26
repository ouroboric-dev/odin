package run_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

func TestStartTakesAnID(t *testing.T) {
	t.Parallel()
	const id = "20261226-090000-a1b2c3"
	graph, err := filepath.Abs("../../testdata/toy")
	if err != nil {
		t.Fatal(err)
	}
	options := func(t *testing.T, project, id string) run.Options {
		t.Helper()
		state := t.TempDir()
		script := "{ agent: scripted, model: none, options: { script: " + filepath.Join(graph, "script.yaml") + " } }"
		config := filepath.Join(state, "factory.yaml")
		if err := os.WriteFile(config, []byte("roles:\n  planner: "+script+"\n  implementer: "+script+"\nbudget:\n"+
			"  per_run: { tokens: 1000, turns: 100 }\n  per_day: { tokens: 1500, turns: 200 }\n  journal: "+filepath.Join(state, "spend")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return run.Options{Project: project, Config: config, Graph: graph, ID: id}
	}

	t.Run("in a copy of that id", func(t *testing.T) {
		t.Parallel()
		project, work := treetest.Project(t, "repos/app"), t.TempDir()
		o := options(t, copyOfProject(t, work, project, id), id)
		o.Operator = project
		r, err := run.Start(t.Context(), o)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		if want := run.Dir(o.Project, id); r.State.ID != id || r.Dir != want || !strings.HasPrefix(r.Dir, runcopy.Root(work, id)) {
			t.Errorf("the run is %s in %s, want %s in %s", r.State.ID, r.Dir, id, want)
		}
	})
	t.Run("none", func(t *testing.T) {
		t.Parallel()
		r, err := run.Start(t.Context(), options(t, treetest.Project(t, "repos/app"), ""))
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		if !run.ValidID(r.State.ID) || r.State.ID == id {
			t.Errorf("the run is %q", r.State.ID)
		}
	})
	for name, bad := range map[string]string{"a path": "../x", "no id": "mine"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			project := treetest.Project(t, "repos/app")
			r, err := run.Start(t.Context(), options(t, project, bad))
			if err == nil {
				r.Close()
				t.Fatalf("the run %s started", r.State.ID)
			}
			if !strings.Contains(err.Error(), "is no run id") {
				t.Errorf("Start() = %v", err)
			}
			if _, err := os.Lstat(filepath.Join(project, ".factory")); err == nil {
				t.Error("the refused run left a folder")
			}
		})
	}
	t.Run("the folder is there", func(t *testing.T) {
		t.Parallel()
		project := treetest.Project(t, "repos/app")
		kept := filepath.Join(run.Dir(project, id), "run.json")
		if err := os.MkdirAll(filepath.Dir(kept), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(kept, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		r, err := run.Start(t.Context(), options(t, project, id))
		if err == nil {
			r.Close()
			t.Fatal("a second run of one id started")
		}
		if !strings.Contains(err.Error(), "is there already") {
			t.Errorf("Start() = %v", err)
		}
		if data, err := os.ReadFile(kept); err != nil || string(data) != "{}" {
			t.Errorf("the records that were there are changed: %q, %v", data, err)
		}
	})
}
