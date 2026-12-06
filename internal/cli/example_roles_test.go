package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
)

// Every example factory.yaml that names a graph pack gives a role to every role a graph of that pack names, so
// that a graph that gains a role (the designer of the UI screens) does not leave an example config that stops at
// prepare. The software graph of Voluspa is read from beside odin and the test skips without it.
func TestTheExampleConfigsGiveEveryRoleTheirGraphNames(t *testing.T) {
	t.Parallel()
	roleRe := regexp.MustCompile(`(?m)\brole:\s*([a-z-]+)`)
	cases := []struct{ example, graph string }{
		{filepath.Join("testdata", "smoke-content", "factory.example.yaml"), filepath.Join("..", "..", "..", "voluspa", "software", "graph.yaml")},
		{filepath.Join("testdata", "smoke-realms", "factory.example.yaml"), filepath.Join("testdata", "smoke-realms", "smoke-lead", "graph.yaml")},
	}
	for _, c := range cases {
		example, graph := filepath.Join("..", "..", c.example), c.graph
		if !strings.HasPrefix(graph, "..") {
			graph = filepath.Join("..", "..", graph)
		}
		g, err := os.ReadFile(graph)
		if err != nil {
			t.Logf("%s: the graph is not beside odin: %v", c.example, err)
			continue
		}
		cfg, err := schema.LoadFactory(example)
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
