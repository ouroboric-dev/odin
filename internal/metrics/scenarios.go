package metrics

import (
	"slices"

	"github.com/ouroboric-dev/gungnir/schema"
)

// scenariosNotRun fills the scenarios of the plan that had not run when the record was built, and why (change
// binding-contract-and-scenarios, CS-T16; spec §4.2: a scenario whose naming task was given up must not run, and the
// record must list it). A graph with no scenarios node has none: the field stays nil. A graph with one always gets a
// list, empty when no scenario is waiting or given up, even before its plan names any.
//
// The rule, for each scenario the plan names, in the order the plan first names them:
//   - given-up, when a naming task was given up (blocked): the task is the first of them in plan order. It wins over
//     not-reached, so one run always gives one record.
//   - else not-reached, when the scenario's last naming task in plan order is not done: its loop, where the scenario is
//     due, had not run when the record was built. The task is that last naming task.
//
// Otherwise every naming task is done, and the scenario ran in the loop of the last of them.
func (r *Run) scenariosNotRun(state *record) {
	if !hasScenarios(state) {
		return
	}
	type namers struct {
		givenUp string // the first naming task given up, in plan order
		last    int    // the last naming task, its place in the plan
	}
	byID := map[string]*namers{}
	var ids []string // in the order the plan first names them
	for i, f := range state.Features {
		for _, id := range f.Scenarios {
			n := byID[id]
			if n == nil {
				n = &namers{}
				byID[id] = n
				ids = append(ids, id)
			}
			n.last = i
			if f.Status == schema.TaskBlocked && n.givenUp == "" {
				n.givenUp = f.ID
			}
		}
	}
	list := []schema.ScenarioNotRun{}
	for _, id := range ids {
		n := byID[id]
		switch last := state.Features[n.last]; {
		case n.givenUp != "":
			list = append(list, schema.ScenarioNotRun{ID: id, Reason: schema.ScenarioGivenUp, Task: n.givenUp})
		case last.Status != schema.TaskDone:
			list = append(list, schema.ScenarioNotRun{ID: id, Reason: schema.ScenarioNotReached, Task: last.ID})
		}
	}
	r.ScenariosNotRun = &list
}

// hasScenarios says whether the run's graph has a scenarios node: a node that writes ygg.scenarios/v1, whatever its id,
// as Odin finds it. A graph pack that is gone or changed cannot say (runGraph); the run's own record then can: a kept
// answer of ygg.scenarios/v1, or a task that names a scenario, which readiness refuses unless the graph writes them.
func hasScenarios(state *record) bool {
	if g := runGraph(state); g != nil {
		return slices.ContainsFunc(g.All(), func(n schema.Node) bool { return schema.Contract(n.Output) == schema.ContractScenarios })
	}
	for _, ref := range state.Outputs {
		if schema.Contract(ref.Contract) == schema.ContractScenarios {
			return true
		}
	}
	return slices.ContainsFunc(state.Features, func(f schema.FeatureRecord) bool { return len(f.Scenarios) > 0 })
}
