package run

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/agents"
	"github.com/ouroboric-dev/odin/internal/realm"
)

// GraphChecks are the checks of Prepare that need the graph pack, factory.yaml and the skills library, and
// nothing of a project (graph editor spec §3.4). pack is realm.Load's; cfgPath is for the messages.
//
// They are, in Prepare's order: for every node, that it names a repo when it works in one, and, for an agent, a
// loop and each reviewer, that the graph pack holds its prompt file and factory.yaml defines its role; a grade
// node's need of the sandbox section; checkEarlierUI; checkPublish; checkPartsGate; checkScenarios; and that the libraries hold every skill the
// graph names. A node of the realm "leaf" takes its prompt from the realm of the task's leaf, so no file is
// looked for here: RealmChecks holds it to a realm. What Prepare checks beyond these needs a project or a run:
// that the repo a node names is one of the project's, and the making of an agent from its role (agents.New),
// among others.
func GraphChecks(cfg *schema.Factory, cfgPath string, pack *realm.Realm, g *schema.Graph) error {
	graphPath := filepath.Join(pack.Dir, pack.Pack.Graph)
	// sessions checks the sessions of n, an agent or a loop: its own, then its reviewers', each named by key.
	sessions := func(n schema.Node, key func(schema.Reviewer) string) error {
		if n.Kind != schema.KindAgent && n.Kind != schema.KindLoop {
			return nil
		}
		if n.RealmFrom != schema.RealmLeaf {
			if err := checkPrompt(graphPath, n.ID, pack, n.Prompt); err != nil {
				return err
			}
		}
		if err := checkRole(graphPath, n.ID, n.Role, cfg, cfgPath); err != nil {
			return err
		}
		for _, rv := range n.Reviewers {
			if err := checkPrompt(graphPath, key(rv), pack, rv.Prompt); err != nil {
				return err
			}
			if err := checkRole(graphPath, key(rv), rv.Role, cfg, cfgPath); err != nil {
				return err
			}
		}
		return nil
	}
	for _, n := range g.Nodes {
		switch n.Kind {
		case schema.KindGrade:
			if err := checkGrade(graphPath, n, cfg, cfgPath); err != nil {
				return err
			}
		case schema.KindForeach, schema.KindFanout:
			for _, b := range n.Body {
				if err := sessions(b, func(rv schema.Reviewer) string { return bodySessionKey(n, b, rv) }); err != nil {
					return err
				}
			}
		default:
			if err := checkRepoNamed(graphPath, n); err != nil {
				return err
			}
			if err := sessions(n, n.SessionKey); err != nil {
				return err
			}
		}
	}
	if err := checkEarlierUI(graphPath, g.All()); err != nil {
		return err
	}
	if err := checkPublish(graphPath, g.Nodes, map[string]schema.Node{}); err != nil {
		return err
	}
	if err := checkPartsGate(graphPath, g.Nodes); err != nil {
		return err
	}
	if err := checkScenarios(graphPath, g.All()); err != nil {
		return err
	}
	libs, err := openLibraries(cfg)
	if err != nil {
		return err
	}
	_, err = recordSkills(libs, g)
	return err
}

// RealmChecks holds a graph to one realm, as a run holds it to the realms of its leaves: CheckRealmPrompts, and
// that the realm offers a leaf recipe when a node takes its realm from the leaf.
func RealmChecks(g *schema.Graph, rl *realm.Realm) error {
	if err := CheckRealmPrompts(g, []*realm.Realm{rl}); err != nil {
		return err
	}
	// A run asks the realm of a task's leaf for its recipe when the plan expands (plan.Expand), one task at a
	// time; here the realm is asked once, for every leaf the graph could give it.
	if slices.ContainsFunc(g.All(), func(n schema.Node) bool { return n.RealmFrom == schema.RealmLeaf }) {
		return realmRecipe(rl).CanProvide("the leaves of this graph")
	}
	return nil
}

// worksInRepo reports whether node n does its work in a repo of the project, which it must then name. A grade,
// gate, publish, tasks or init node works in the project, not in a leaf; a foreach or a fanout works through its
// body, in the leaves of its tasks or in scratch workspaces; and a scratch agent works in a workspace of its own.
func worksInRepo(n schema.Node) bool {
	switch n.Kind {
	case schema.KindGrade, schema.KindGate, schema.KindPublish, schema.KindTasks, schema.KindInit, schema.KindForeach, schema.KindFanout:
		return false
	}
	return n.Kind != schema.KindAgent || !n.Scratch
}

// checkRepoNamed refuses a node that works in a repo of the project and names none.
func checkRepoNamed(graphPath string, n schema.Node) error {
	if worksInRepo(n) && n.Repo == "" {
		return fmt.Errorf("%s: node %s names no repo; every node that does work runs in a repo of the project", graphPath, n.ID)
	}
	return nil
}

// bodySessionKey names the session of reviewer rv of loop, a node of the body of fe, in a refusal: the body is
// not expanded yet, so the name starts with the foreach node's id where a task's id will be.
func bodySessionKey(fe, loop schema.Node, rv schema.Reviewer) string {
	return fe.ID + "-" + loop.ID + "-" + rv.ID
}

// checkGrade refuses a grade node when factory.yaml has a grader and no sandbox section. Grading runs the hidden
// suite in a container of the engine the sandbox section names, so a grader needs the sandbox section, before
// anything runs. With no grader section the node is skipped (ruling R63).
func checkGrade(graphPath string, n schema.Node, cfg *schema.Factory, cfgPath string) error {
	if cfg.Grader != nil && cfg.Sandbox == nil {
		return fmt.Errorf("%s: node %s grades the run with the grader of %s, which needs the sandbox section: it names the engine the grader runs on", graphPath, n.ID, cfgPath)
	}
	return nil
}

// checkPartsGate refuses a graph that asks for the parts of a plan and has no plan gate before the tasks are built: a person
// confirms the parts there, and without the gate nobody would. In such a graph every tasks node asks for them, or a plan
// of several repositories could go by one that does not, and by no gate.
func checkPartsGate(graphPath string, nodes []schema.Node) error {
	readsPlan := func(parts bool) int {
		return slices.IndexFunc(nodes, func(n schema.Node) bool { return n.Kind == schema.KindTasks && n.Parts == parts })
	}
	if with, without := readsPlan(true), readsPlan(false); with >= 0 && without >= 0 {
		return fmt.Errorf("%s: node %s asks for the parts of a plan, and node %s, which reads a plan too, does not: set parts: true on both, or on neither",
			graphPath, nodes[with].ID, nodes[without].ID)
	}
	asks := ""
	for _, n := range nodes {
		switch {
		case n.Kind == schema.KindTasks && n.Parts:
			asks = n.ID
		case n.Kind == schema.KindGate && n.Gate == gungnir.GatePlan:
			asks = ""
		case n.Kind == schema.KindForeach && asks != "":
			return fmt.Errorf("%s: node %s asks for the parts of a plan, and no plan gate stands between it and %s, which builds the tasks: add a node of kind gate with gate: plan after %s, where a person confirms the parts",
				graphPath, asks, n.ID, asks)
		}
	}
	return nil
}

// checkPrompt checks that the graph pack holds the prompt file of a session of node (a node, or a loop's
// reviewer).
func checkPrompt(graphPath, node string, pack *realm.Realm, prompt string) error {
	if _, err := os.Stat(filepath.Join(pack.Dir, prompt)); err != nil {
		return fmt.Errorf("%s: node %s: %w", graphPath, node, err)
	}
	return nil
}

// checkRole checks that factory.yaml defines the role of a session of node (a node, or a loop's reviewer), and has the
// endpoint that serves it.
func checkRole(graphPath, node, role string, cfg *schema.Factory, cfgPath string) error {
	r, ok := cfg.Roles[role]
	if !ok {
		return fmt.Errorf("%s: node %s uses role %s, which %s doesn't define", graphPath, node, role, cfgPath)
	}
	if _, err := agents.PlaceOf(r, cfg); err != nil {
		return fmt.Errorf("%s: role %s: %w", cfgPath, role, err)
	}
	if at := agents.EndpointOf(r); at != "" {
		if err := checkPrivacy(cfg, at); err != nil {
			return fmt.Errorf("%s: %w", cfgPath, err)
		}
	}
	return nil
}

// checkPrivacy refuses an endpoint of the operator's own in a strict run when nobody says that it is private, or when
// others on the way could read the prompts. The gateway sees to the strict settings of the endpoints that ygg knows.
func checkPrivacy(f *schema.Factory, endpoint string) error {
	if _, known := schema.KnownEndpoint(endpoint); known || f.Privacy != "strict" {
		return nil
	}
	switch e := f.Endpoints[endpoint]; {
	case !e.Private:
		return fmt.Errorf("endpoints.%s: privacy is strict, and the endpoint does not say private: true", endpoint)
	case !strings.HasPrefix(e.URL, "https://") && !e.OnThisMachine():
		return fmt.Errorf("endpoints.%s.url: privacy is strict, so the address must be https, or a server on this machine", endpoint)
	}
	return nil
}
