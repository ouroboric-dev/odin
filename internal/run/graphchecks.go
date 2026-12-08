package run

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/realm"
)

// GraphChecks are the checks of Prepare that need the graph pack, factory.yaml and the skills library, and
// nothing of a project (graph editor spec §3.4). pack is realm.Load's; cfgPath is for the messages.
//
// They are, in Prepare's order: for every agent, loop and reviewer, that the graph pack holds its prompt file and
// factory.yaml defines its role; a grade node's need of the sandbox section; checkEarlierUI; checkPublish; and
// that the libraries hold every skill the graph names. A node of the realm "leaf" takes its prompt from the realm
// of the task's leaf, so no file is looked for here: RealmChecks holds it to a realm. What Prepare checks beyond
// these needs a project or a run, the making of an agent from its role (agents.New) included.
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
			for _, b := range n.Body { // as checkBody names a reviewer of the body: by the outer node too
				if err := sessions(b, func(rv schema.Reviewer) string { return n.ID + "-" + b.ID + "-" + rv.ID }); err != nil {
					return err
				}
			}
		default:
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
	libs, err := openLibraries(cfg)
	if err != nil {
		return err
	}
	_, err = recordSkills(libs, g)
	return err
}

// RealmChecks holds a graph to one realm, as a run holds it to the realms of its leaves: CheckRealmPrompts, and
// that the realm defines every check a node with realm: leaf names.
func RealmChecks(g *schema.Graph, rl *realm.Realm) error {
	if err := CheckRealmPrompts(g, []*realm.Realm{rl}); err != nil {
		return err
	}
	for _, n := range g.All() {
		if n.RealmFrom != schema.RealmLeaf {
			continue
		}
		if err := checkDefined(n, rl); err != nil {
			return err
		}
	}
	return nil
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

// checkPrompt checks that the graph pack holds the prompt file of a session of node (a node, or a loop's
// reviewer).
func checkPrompt(graphPath, node string, pack *realm.Realm, prompt string) error {
	if _, err := os.Stat(filepath.Join(pack.Dir, prompt)); err != nil {
		return fmt.Errorf("%s: node %s: %w", graphPath, node, err)
	}
	return nil
}

// checkRole checks that factory.yaml defines the role of a session of node (a node, or a loop's reviewer).
func checkRole(graphPath, node, role string, cfg *schema.Factory, cfgPath string) error {
	if _, ok := cfg.Roles[role]; !ok {
		return fmt.Errorf("%s: node %s uses role %s, which %s doesn't define", graphPath, node, role, cfgPath)
	}
	return nil
}

// checkDefined refuses a check that node n names and the realm rl doesn't define. The caller that knows the
// graph's path puts it before the words.
func checkDefined(n schema.Node, rl *realm.Realm) error {
	for _, c := range n.Checks {
		if _, ok := rl.Pack.Checks[c]; !ok {
			return fmt.Errorf("node %s runs check %s, which the realm %s doesn't define", n.ID, c, rl.Name)
		}
	}
	return nil
}
