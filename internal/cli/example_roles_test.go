package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/umbrellatest"
)

// Every example factory.yaml that names a graph pack gives a role to every role a graph of that pack names, so
// that a graph that gains a role (the designer of the UI screens) does not leave an example config that stops at
// prepare. The software graph of Voluspa is read from beside odin and the test skips without it.
func TestTheExampleConfigsGiveEveryRoleTheirGraphNames(t *testing.T) {
	t.Parallel()
	roleRe := regexp.MustCompile(`(?m)\brole:\s*([a-z-]+)`)
	graph := filepath.Join("..", "..", "testdata", "smoke-realms", "smoke-lead", "graph.yaml")
	voluspa, _ := umbrellatest.Leaf("voluspa") // "" without it: the read below fails and the case is logged
	if voluspa != "" {
		voluspa = filepath.Join(voluspa, "software", "graph.yaml")
	}
	cases := []struct{ example, graph string }{
		{filepath.Join("testdata", "smoke-content", "factory.example.yaml"), voluspa},
		{filepath.Join("testdata", "smoke-realms", "factory.example.yaml"), graph},
	}
	for _, c := range cases {
		example, graph := filepath.Join("..", "..", c.example), c.graph
		g, err := os.ReadFile(graph)
		if err != nil {
			t.Logf("%s: the graph is not beside odin: %v", c.example, err)
			continue
		}
		cfg, err := schema.LoadFactory(example, adapters.All)
		if err != nil {
			t.Fatalf("%s: %v", c.example, err)
		}
		for _, m := range roleRe.FindAllStringSubmatch(string(g), -1) {
			if _, ok := cfg.Roles[m[1]]; !ok {
				t.Errorf("%s has no role %s, which %s names", c.example, m[1], graph)
			}
		}
	}
}
