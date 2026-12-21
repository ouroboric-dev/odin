package engine

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

func lastTaskRun(t *testing.T) *run.Run {
	t.Helper()
	r := startRealms(t, realmsSetup{nodes: taskShape, script: "steps: {}\n",
		realms: []realmFiles{recipeRealm("midgard-react", "0.1.0", "web.txt", "Web implementer prompt."), recipeRealm("helheim-go", "0.2.0", "api.txt", "API implementer prompt.")},
		leaves: map[string]string{"repos/api": "helheim-go", "repos/web": "midgard-react"}})
	if r.State.Summaries == nil {
		r.State.Summaries = map[string]string{}
	}
	if r.State.Reasons == nil {
		r.State.Reasons = map[string]string{}
	}
	if r.State.Refusals == nil {
		r.State.Refusals = map[string]string{}
	}
	r.State.Features = []schema.FeatureRecord{
		{Feature: schema.Feature{ID: "p-T001", Layer: "repos/api"}, Status: schema.TaskTodo},
		{Feature: schema.Feature{ID: "p-T002", Layer: "repos/web"}, Status: schema.TaskTodo},
		{Feature: schema.Feature{ID: "p-T003", Layer: "repos/api"}, Status: schema.TaskTodo},
		{Feature: schema.Feature{ID: "p-T004", Layer: "repos/web"}, Status: schema.TaskTodo},
	}
	return r
}

func TestWhenLastTaskSelectsTheLastTaskOfEachLeaf(t *testing.T) {
	t.Parallel()
	shape := strings.Replace(taskShape, "      - { id: implement, kind: loop, realm: leaf, role: implementer, input: [rejection, refusal], output: ygg.implement/v1 }\n",
		"      - { id: implement, kind: loop, realm: leaf, role: implementer, input: [rejection, refusal], output: ygg.implement/v1 }\n"+
			"      - { id: finish, kind: loop, realm: leaf, role: implementer, when: last-task, input: [rejection, refusal], output: ygg.implement/v1 }\n", 1)
	if shape == taskShape {
		t.Fatal("the test shape has no finish loop")
	}
	plan := planOf(
		taskOf("p-T001", "repos/api", "S"),
		taskOf("p-T002", "repos/web", "S", "p-T001"),
		taskOf("p-T003", "repos/api", "S", "p-T001"),
		taskOf("p-T004", "repos/web", "S", "p-T002"),
	)
	script := "steps:\n" +
		writeStep("p-t001-implement", "api.txt") + writeStep("p-t001-finish", "api.txt") +
		writeStep("p-t002-implement", "web.txt") + writeStep("p-t002-finish", "web.txt") +
		writeStep("p-t003-implement", "api.txt") + writeStep("p-t003-finish", "api.txt") +
		writeStep("p-t004-implement", "web.txt") + writeStep("p-t004-finish", "web.txt")
	r := startRealms(t, realmsSetup{mode: "key-points", nodes: shape, script: withPlan(plan, script),
		realms: []realmFiles{recipeRealm("midgard-react", "0.1.0", "web.txt", "Web implementer prompt."), recipeRealm("helheim-go", "0.2.0", "api.txt", "API implementer prompt.")},
		leaves: map[string]string{"repos/api": "helheim-go", "repos/web": "midgard-react"}})
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	for _, id := range []string{"p-t003-finish", "p-t004-finish"} {
		if r.State.Loops[id] == nil {
			t.Errorf("loop %s has no record; want it to run as the last task of its leaf", id)
		}
		if s := r.State.Summaries[id]; !strings.HasPrefix(s, "passed in attempt") {
			t.Errorf("summary of %s = %q; want a passed loop", id, s)
		}
	}
	for _, id := range []string{"p-t001-finish", "p-t002-finish"} {
		if r.State.Loops[id] != nil {
			t.Errorf("loop %s has a record; want it skipped with no loop record", id)
		}
		if got, want := r.State.Summaries[id], "skipped: the task is not the last of its leaf"; got != want {
			t.Errorf("summary of %s = %q; want %q", id, got, want)
		}
	}
	if err := runPublish(context.Background(), r, schema.Node{ID: "finish-docs", Kind: schema.KindPublish, From: "p-t001-finish", To: "docs"}); err != nil {
		t.Fatalf("runPublish() = %v", err)
	}
	if got, want := r.State.Summaries["finish-docs"], "skipped: p-t001-finish did not run"; got != want {
		t.Errorf("summary of the publish = %q; want %q", got, want)
	}
}

func TestMeetsConditionLastTask(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name     string
		node     schema.Node
		wantRuns bool
		wantFail bool
	}{
		{"last of api", schema.Node{ID: "p-t003-finish", Kind: schema.KindLoop, When: schema.WhenLastTask, Repo: "repos/api", Task: "p-t003"}, true, false},
		{"last of web", schema.Node{ID: "p-t004-finish", Kind: schema.KindLoop, When: schema.WhenLastTask, Repo: "repos/web", Task: "p-t004"}, true, false},
		{"first of api", schema.Node{ID: "p-t001-finish", Kind: schema.KindLoop, When: schema.WhenLastTask, Repo: "repos/api", Task: "p-t001"}, false, false},
		{"first of web", schema.Node{ID: "p-t002-finish", Kind: schema.KindLoop, When: schema.WhenLastTask, Repo: "repos/web", Task: "p-t002"}, false, false},
		{"task of another leaf", schema.Node{ID: "x", Kind: schema.KindLoop, When: schema.WhenLastTask, Repo: "repos/api", Task: "p-t004"}, false, false},
		{"no task", schema.Node{ID: "x", Kind: schema.KindLoop, When: schema.WhenLastTask, Repo: "repos/api"}, false, true},
		{"unknown task", schema.Node{ID: "x", Kind: schema.KindLoop, When: schema.WhenLastTask, Repo: "repos/api", Task: "p-t999"}, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := lastTaskRun(t)
			runs, err := meetsCondition(r, c.node)
			if c.wantFail {
				var nf *nodeFailure
				if !errors.As(err, &nf) {
					t.Fatalf("meetsCondition() = %v, %v; want a nodeFailure", runs, err)
				}
				return
			}
			if err != nil || runs != c.wantRuns {
				t.Fatalf("meetsCondition() = %v, %v; want %v, nil", runs, err, c.wantRuns)
			}
			if !c.wantRuns && r.State.Summaries[c.node.ID] != "skipped: the task is not the last of its leaf" {
				t.Errorf("summary = %q; want skipped", r.State.Summaries[c.node.ID])
			}
		})
	}
}

func TestMeetsConditionWithoutConditionRuns(t *testing.T) {
	t.Parallel()
	r := lastTaskRun(t)
	runs, err := meetsCondition(r, schema.Node{ID: "plain", Kind: schema.KindLoop, Repo: "repos/api", Task: "p-t001"})
	if err != nil || !runs {
		t.Fatalf("meetsCondition() = %v, %v; want true, nil", runs, err)
	}
}

func TestMeetsConditionUIRealmStillFailsWithoutSpecInput(t *testing.T) {
	t.Parallel()
	r := lastTaskRun(t)
	runs, err := meetsCondition(r, schema.Node{ID: "design", Kind: schema.KindAgent, When: schema.WhenUIRealm})
	var nf *nodeFailure
	if runs || !errors.As(err, &nf) || !strings.Contains(nf.err.Error(), "runs for a UI realm only") {
		t.Fatalf("meetsCondition() = %v, %v; want a UI-realm nodeFailure", runs, err)
	}
}
