package metrics

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// The scenarios that never ran (change binding-contract-and-scenarios, CS-T16): the record lists each scenario of the
// plan that had not run when it was built, and why, on every run of a graph with a scenarios node.

// planNode is a graph's plan step; scenariosNode is a step that writes the scenarios, whose id is no source's name.
const (
	planNode      = "  - { id: plan, kind: agent, role: planner, prompt: p.md, input: [rejection], output: ygg.plan/v1 }\n"
	scenariosNode = "  - { id: write-scenarios, kind: agent, role: planner, prompt: p.md, scratch: true, input: [rejection], output: ygg.scenarios/v1 }\n"
)

// graph gives the fake run a graph pack of nodes, as run.json keeps it: its folder and its graph's hash.
func (f *fake) graph(nodes string) *fake {
	f.t.Helper()
	dir := f.t.TempDir()
	graph := []byte("name: g\nversion: 1.0.0\nschema: 2\nnodes:\n" + nodes)
	for name, body := range map[string][]byte{"pack.yaml": []byte("name: g\nversion: 1.0.0\ngraph: graph.yaml\n"), "graph.yaml": graph} {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o644); err != nil {
			f.t.Fatal(err)
		}
	}
	f.State.GraphDir, f.State.GraphSHA256 = dir, sum(graph)
	return f
}

// naming is a task of the plan that names scenarios ids.
func naming(id string, status schema.TaskStatus, ids ...string) schema.FeatureRecord {
	fr := feature(id, "repos/api", status, "")
	fr.Scenarios = ids
	return fr
}

func notRun(id string, reason schema.ScenarioNotRunReason, task string) schema.ScenarioNotRun {
	return schema.ScenarioNotRun{ID: id, Reason: reason, Task: task}
}

// The field is absent with no scenarios node, [] when nothing is waiting or given up, and a list otherwise; each
// validates against the record's schema.
func TestTheScenariosNotRunAreAbsentEmptyOrAList(t *testing.T) {
	base := mustCollect(t, newFake(t).done())
	one := []schema.ScenarioNotRun{notRun("S02", schema.ScenarioGivenUp, "p-T002")}
	for _, c := range []struct {
		name string
		list *[]schema.ScenarioNotRun
		want string // what the record holds, or "" for no field
	}{
		{"no scenarios node", nil, ""},
		{"none waiting", &[]schema.ScenarioNotRun{}, `"scenarios_not_run": []`},
		{"one given up", &one, `"scenarios_not_run": [
    {
      "id": "S02",
      "reason": "given-up",
      "task": "p-T002"
    }
  ]`},
	} {
		r := *base
		r.ScenariosNotRun = c.list
		b, err := Encode(&r)
		if err != nil {
			t.Fatalf("%s: Encode() = %v; want a record that validates", c.name, err)
		}
		switch {
		case c.want == "" && strings.Contains(string(b), "scenarios_not_run"):
			t.Errorf("%s: the record holds the field:\n%s", c.name, b)
		case c.want != "" && !strings.Contains(string(b), c.want):
			t.Errorf("%s: the record does not hold %s:\n%s", c.name, c.want, b)
		}
	}
}

// Collect lists every scenario of the plan that had not run: given-up when a naming task was given up (the first in
// plan order), else not-reached when its last naming task is not done; once each, in the order the plan first names them.
func TestCollectListsTheScenariosThatNeverRan(t *testing.T) {
	for _, c := range []struct {
		name   string
		nodes  string
		status run.Status
		tasks  []schema.FeatureRecord
		want   *[]schema.ScenarioNotRun
	}{
		{"no scenarios node", planNode, run.StatusDone, []schema.FeatureRecord{naming("p-T001", schema.TaskDone)}, nil},
		{"a scenarios graph before its plan", planNode + scenariosNode, run.StatusRunning, nil, &[]schema.ScenarioNotRun{}},
		{"every scenario ran", planNode + scenariosNode, run.StatusDone, []schema.FeatureRecord{
			naming("p-T001", schema.TaskDone, "S01"), naming("p-T002", schema.TaskDone, "S01", "S02")}, &[]schema.ScenarioNotRun{}},
		{"a given-up naming task", planNode + scenariosNode, run.StatusDone, []schema.FeatureRecord{
			naming("p-T001", schema.TaskDone, "S01"), naming("p-T002", schema.TaskBlocked, "S02"), naming("p-T003", schema.TaskDone, "S02", "S03")},
			&[]schema.ScenarioNotRun{notRun("S02", schema.ScenarioGivenUp, "p-T002")}},
		{"two given-up naming tasks give the first in plan order", planNode + scenariosNode, run.StatusDone, []schema.FeatureRecord{
			naming("p-T009", schema.TaskBlocked, "S01"), naming("p-T002", schema.TaskBlocked, "S01")},
			&[]schema.ScenarioNotRun{notRun("S01", schema.ScenarioGivenUp, "p-T009")}},
		{"a run stopped before the last naming task's loop", planNode + scenariosNode, run.StatusFailed, []schema.FeatureRecord{
			naming("p-T001", schema.TaskDone, "S01"), naming("p-T002", schema.TaskDoing, "S02"), naming("p-T003", schema.TaskTodo, "S02", "S03")},
			&[]schema.ScenarioNotRun{notRun("S02", schema.ScenarioNotReached, "p-T003"), notRun("S03", schema.ScenarioNotReached, "p-T003")}},
		{"given-up wins over not-reached", planNode + scenariosNode, run.StatusRunning, []schema.FeatureRecord{
			naming("p-T001", schema.TaskBlocked, "S01"), naming("p-T002", schema.TaskTodo, "S01")},
			&[]schema.ScenarioNotRun{notRun("S01", schema.ScenarioGivenUp, "p-T001")}},
		{"the plan's order, each id once", planNode + scenariosNode, run.StatusRunning, []schema.FeatureRecord{
			naming("p-T001", schema.TaskTodo, "S100", "S03"), naming("p-T002", schema.TaskTodo, "S03", "S99", "S100"), naming("p-T003", schema.TaskBlocked, "S99")},
			&[]schema.ScenarioNotRun{notRun("S100", schema.ScenarioNotReached, "p-T002"), notRun("S03", schema.ScenarioNotReached, "p-T002"),
				notRun("S99", schema.ScenarioGivenUp, "p-T003")}},
	} {
		f := newFake(t).graph(c.nodes).features(c.tasks...)
		f.State.Status = c.status
		r := mustCollect(t, f.done())
		if !reflect.DeepEqual(r.ScenariosNotRun, c.want) {
			t.Errorf("%s: ScenariosNotRun = %s; want %s", c.name, show(r.ScenariosNotRun), show(c.want))
		}
		if _, err := Encode(r); err != nil {
			t.Errorf("%s: the record does not validate: %v", c.name, err)
		}
	}
}

// A graph pack that is gone, or no longer the one the run read, cannot say whether the graph has a scenarios node; the
// run's own plan and outputs can: a task that names a scenario, or a kept answer of ygg.scenarios/v1.
func TestARunWhoseGraphIsGoneListsTheScenariosItsPlanNames(t *testing.T) {
	f := newFake(t).graph(planNode + scenariosNode).features(naming("p-T001", schema.TaskBlocked, "S01"))
	f.State.GraphSHA256 = strings.Repeat("0", 64)
	if r := mustCollect(t, f.done()); !reflect.DeepEqual(r.ScenariosNotRun, &[]schema.ScenarioNotRun{notRun("S01", schema.ScenarioGivenUp, "p-T001")}) {
		t.Errorf("ScenariosNotRun = %s; want S01 given up", show(r.ScenariosNotRun))
	}
	f = newFake(t).features(naming("p-T001", schema.TaskDone))
	f.State.Outputs = map[string]run.OutputRef{"write-scenarios": {Contract: string(schema.ContractScenarios), Path: "outputs/write-scenarios.json"}}
	if r := mustCollect(t, f.done()); r.ScenariosNotRun == nil || len(*r.ScenariosNotRun) != 0 {
		t.Errorf("ScenariosNotRun = %s; want []", show(r.ScenariosNotRun))
	}
}

func show(l *[]schema.ScenarioNotRun) string {
	if l == nil {
		return "nil"
	}
	b, _ := json.Marshal(*l)
	return string(b)
}
