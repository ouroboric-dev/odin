package cli

import (
	"path/filepath"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// A run cannot land in a project below its own yet, so ygg run refuses a company that lists one, before it makes anything, whether that
// project is checked out or not. So does a run that works in the project itself, as with --disposable-clone and under ygg bridge.
//
// serial: sets HOME and YGG_HOME.
func TestANestedRunIsStillRefused(t *testing.T) {
	work := workFolder(t)
	_, config := project(t, "script.yaml", "mode: unattended\n")
	leaf := treetest.Node{Owner: "example-studio", Visibility: gungnir.VisibilityPrivate, Leaf: true}
	company := treetest.Build(t, treetest.Node{Owner: "example-studio", Visibility: gungnir.VisibilityPrivate, Children: map[string]treetest.Node{
		"products/shop": {Owner: "example-studio", Visibility: gungnir.VisibilityPrivate, Children: map[string]treetest.Node{"repos/api": leaf, "repos/web": leaf}},
		"products/site": leaf,
	}})
	refused := func(when string) {
		t.Helper()
		code, out, errOut := ygg(t, "run", "--project", company, "--config", config, "--graph", toyRealm(t))
		if code != ExitRefused {
			t.Errorf("%s: exit %d:\n%s%s", when, code, out, errOut)
		}
		wants(t, when, errOut, "products/shop", "a project of its own", "start the run in "+filepath.Join(company, "products", "shop"))
		nothingMade(t, work, company)

		args := []string{"--project", company, "--config", config, "--graph", toyRealm(t)}
		code, out, errOut = ygg(t, append([]string{"run", "--disposable-clone"}, args...)...)
		if code != ExitRefused {
			t.Errorf("%s, in place: exit %d:\n%s%s", when, code, out, errOut)
		}
		wants(t, when+", in place", errOut, "products/shop", "a project of its own", "start the run in "+filepath.Join(company, "products", "shop"))
		nothingMade(t, work, company)
		c := quietCommand(t.Context())
		c.ownProject = true
		if code := c.runStart(args); code != ExitRefused {
			t.Errorf("%s, under the bridge: exit %d", when, code)
		}
		nothingMade(t, work, company)
	}
	refused("not checked out")
	if _, err := git.Run(t.Context(), company, "submodule", "update", "-q", "--init", "--recursive"); err != nil {
		t.Fatal(err)
	}
	refused("checked out")
}
