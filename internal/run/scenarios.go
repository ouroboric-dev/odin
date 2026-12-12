package run

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
)

// The scenarios of a graph (change binding-contract-and-scenarios, CS-T16). Odin finds them by the node that writes
// ygg.scenarios/v1, never by a node id, as it finds the binding contract by the node that writes ygg.contract/v1: a
// graph may name that node anything. These are the refusals of a graph whose scenarios Odin could not find, made when
// the graph loads, before anything runs.

// checkScenarios refuses a graph with two nodes that write the scenarios (ygg.scenarios/v1), and one with none in
// which a loop runs them (scenarios: true) or a session reads them (the input scenarios). nodes are the graph's, with
// each foreach body's.
func checkScenarios(graphPath string, nodes []schema.Node) error {
	var writers []string
	for _, n := range nodes {
		if schema.Contract(n.Output) == schema.ContractScenarios {
			writers = append(writers, n.ID)
		}
	}
	switch {
	case len(writers) > 1:
		return fmt.Errorf("%s: the graph has %d nodes that write the scenarios (%s): %s; a run has one set of scenarios",
			graphPath, len(writers), schema.ContractScenarios, strings.Join(writers, ", "))
	case len(writers) == 1:
		return nil
	}
	for _, n := range nodes {
		if n.Scenarios {
			return fmt.Errorf("%s: node %s runs the scenarios (scenarios: true), and no node of the graph writes them (%s)", graphPath, n.ID, schema.ContractScenarios)
		}
		reads := slices.Contains(n.Input, schema.SourceScenarios) ||
			slices.ContainsFunc(n.Reviewers, func(rv schema.Reviewer) bool { return slices.Contains(rv.Input, schema.SourceScenarios) })
		if reads {
			return fmt.Errorf("%s: node %s reads the input %s, and no node of the graph writes them (%s)", graphPath, n.ID, schema.SourceScenarios, schema.ContractScenarios)
		}
	}
	return nil
}

// checkScenariosRealm refuses a graph whose loop runs the scenarios when the build realms the run can make its leaves
// from hold no scenarios block (pack.yaml scenarios), or more than one: the scenarios of a run run on one realm's
// acceptance stack, with one file of step patterns. Those realms are the ones BuildRealms names, the realms the run
// loaded that hold a leaf recipe and those of the realm store, not the realms of the project's leaves: on an empty
// project a kickstart run's init makes the leaves later, after the scenarios step has run.
func (s *Setup) checkScenariosRealm(graphPath string) error {
	i := slices.IndexFunc(s.Graph.All(), func(n schema.Node) bool { return n.Scenarios })
	if i < 0 {
		return nil
	}
	loop := s.Graph.All()[i]
	packs, err := s.buildPacks()
	if err != nil {
		return err
	}
	var all, runs []string
	for _, name := range slices.Sorted(maps.Keys(packs)) {
		all = append(all, name)
		if packs[name].Scenarios != nil {
			runs = append(runs, name)
		}
	}
	switch {
	case len(runs) == 0:
		return fmt.Errorf("%s: node %s runs the scenarios (scenarios: true), and no realm the run can build a leaf from runs them (scenarios in its pack.yaml): %s",
			graphPath, loop.ID, orNone(all))
	case len(runs) > 1:
		return fmt.Errorf("%s: node %s runs the scenarios (scenarios: true), and the realms %s each run scenarios, and a run's scenarios run in one",
			graphPath, loop.ID, strings.Join(runs, ", "))
	}
	return nil
}

func orNone(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}
