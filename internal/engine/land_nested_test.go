package engine

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/sandboxfake"
)

// builtRealm is a realm with a recipe, whose leaves are done when they hold build.txt, and with the acceptance check accept, "" for none.
func builtRealm(name, accept string) realmFiles {
	r := recipeRealm(name, "0.1.0", "build.txt", "Build it.")
	if accept != "" {
		r.pack = strings.Replace(r.pack, "checks:\n", "checks:\n  accept: "+accept+"\n", 1)
	}
	r.pack += toySandboxBlock(accept != "", "registry.npmjs.org")
	return r
}

// tasksInTheTree are a planner and, for each task of its plan, a loop, a merge and the nodes more.
func tasksInTheTree(more string) string {
	before, _, _ := strings.Cut(taskShape, "      - { id: feature-gate")
	return before + "      - { id: land, kind: merge, realm: leaf }\n" + more
}

// A task of a project below stops before it starts when its graph has what works for a leaf of the project alone, or a check that no
// realm of that project has. The same graph with a task of the project goes on.
func TestWhatNoTaskOfAProjectBelowCanHave(t *testing.T) {
	t.Parallel()
	const gate = "      - { id: judge, kind: gate, gate: pointer-contract }\n"
	move := func(more string) string { return "      - { id: move, kind: pointer, realm: leaf" + more + " }\n" }
	for name, c := range map[string]struct {
		nodes  string // the nodes of a task after its merge
		accept string // the realm that has the check accept
		at     string
		want   []string // in the refusal; none when the task starts
	}{
		"a contract gate":                 {gate + move(""), "", shopAPI, []string{shopAPI, "judge", "pointer-contract", shop}},
		"a contract gate in the project":  {gate + move(""), "", site, nil},
		"an index":                        {move(", generated: [REPOS.md]"), "", shopAPI, []string{shopAPI, "move", "REPOS.md", shop}},
		"an index in the project":         {move(", generated: [REPOS.md]"), "", site, nil},
		"a check of the site alone":       {move(", acceptance: [accept]"), "web-toy", shopAPI, []string{shopAPI, "move", "accept", shop}},
		"that check in the project":       {move(", acceptance: [accept]"), "web-toy", site, nil},
		"a check of the shop alone":       {move(", acceptance: [accept]"), "api-toy", site, []string{site, "move", "accept", "the project"}},
		"that check in the project below": {move(", acceptance: [accept]"), "api-toy", shopAPI, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			realm := func(name string) realmFiles {
				accept := ""
				if name == c.accept {
					accept = `["true"]`
				}
				return builtRealm(name, accept)
			}
			r := startRealms(t, realmsSetup{nodes: tasksInTheTree(c.nodes), script: planScript(planOf(taskOf("p-T001", c.at, "S"))), realms: []realmFiles{realm("web-toy"), realm("api-toy")},
				sandbox: &sandboxfake.Sandbox{}, below: shop, leaves: map[string]string{shopAPI: "api-toy", site: "web-toy"}})
			if err := runScratch(bg, r, r.Nodes()[0]); err != nil {
				t.Fatal(err)
			}
			err := runTasks(bg, r, r.Nodes()[1])
			var failed *nodeFailure
			if len(c.want) == 0 && err != nil || len(c.want) > 0 && !errors.As(err, &failed) {
				t.Fatalf("runTasks() = %v, want words %q", err, c.want)
			}
			for _, w := range c.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("runTasks() = %v, want %q in it", err, w)
				}
			}
			if err != nil && strings.Contains(err.Error(), " start a run in ") && !strings.HasSuffix(err.Error(), filepath.Join(r.Project, shop)) {
				t.Errorf("runTasks() = %v, which names another folder", err)
			}
			if ready := len(r.State.Features) == 1; ready != (len(c.want) == 0) {
				t.Errorf("the tasks are ready: %v", ready)
			}
		})
	}
}
