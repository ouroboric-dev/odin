package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// aCompany is a company that lists a shop, which is a project with an app of its own, and a site.
func aCompany(t *testing.T) string { return aCompanyWith(t, nil) }

// aCompanyWith is aCompany with these files in the app alone, by path.
func aCompanyWith(t *testing.T, files map[string]string) string {
	t.Helper()
	leaf := treetest.Node{Owner: "example-studio", Visibility: gungnir.VisibilityPrivate, Leaf: true}
	app := leaf
	app.Files = files
	return treetest.Build(t, treetest.Node{Owner: "example-studio", Visibility: gungnir.VisibilityPrivate, Children: map[string]treetest.Node{
		"products/shop": {Owner: "example-studio", Visibility: gungnir.VisibilityPrivate, Children: map[string]treetest.Node{"repos/app": app}},
		"products/site": leaf,
	}})
}

// A run of a company works in an app of the shop that the company lists, and delivers the app's branch into the person's repository of it.
// Nothing else of the company or the shop changes: a person moves the pointers after the merge.
//
// serial: sets HOME and YGG_HOME.
func TestARunInAProjectBelow(t *testing.T) {
	work := workFolder(t)
	company := aCompany(t)
	gitIn(t, company, "submodule", "update", "-q", "--init", "--recursive")
	const app = "products/shop/repos/app"
	graph := t.TempDir()
	if err := os.CopyFS(graph, os.DirFS("../../testdata/toy")); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"graph.yaml", "script.yaml"} {
		put(t, filepath.Join(graph, f), strings.ReplaceAll(read(t, filepath.Join(graph, f)), "repos/app", app))
	}
	config := scriptedConfig(t, builtNow, "")
	dirs := []string{company, filepath.Join(company, "products", "shop"), filepath.Join(company, app)}
	var before []string
	for _, dir := range dirs {
		before = append(before, checkout(t, dir))
	}
	code, out, errOut := ygg(t, "run", "--project", company, "--config", config, "--graph", graph)
	if code != ExitDone {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	place, id := onlyRun(t, work)
	for i, dir := range dirs {
		if got := checkout(t, dir); got != before[i] {
			t.Errorf("the run changed %s:\n%s\nwas\n%s", dir, got, before[i])
		}
	}
	if !delivered(t, dirs[2], id) {
		t.Errorf("the app has no branch of the run:\n%s%s", out, errOut)
	}
	if delivered(t, dirs[1], id) {
		t.Error("the shop has a branch of the run, whose pointer a person moves")
	}
	inCopy := filepath.Join(place.Dir, "products", "shop")
	if got, want := gitIn(t, inCopy, "rev-parse", "HEAD:repos/app"), gitIn(t, dirs[2], "rev-parse", "ygg/"+id); got != want {
		t.Errorf("the shop in the copy points at %s, and the delivered branch is at %s", got, want)
	}
	// What a killed ygg left of the run is the run's by its id, whichever project lists the leaf.
	log := stubEngine(t)
	stubSays(t, log, "left", leftoverJSON(id, app, "ygg-p1"))
	stubSays(t, log, "gateways", gatewayJSON([3]string{"ygg-gateway-" + id + "-aa", id, "exited"}))
	stubSays(t, log, "gateway-networks", networkJSON(id))
	code, out, errOut = ygg(t, "run", "clean", "--project", company, "--config", sandboxConfig(t, cleanEngine), "--apply")
	if code != ExitDone {
		t.Errorf("ygg run clean: exit %d:\n%s%s", code, out, errOut)
	}
	wants(t, "the clean", out, "stopped the sandbox of "+app+" of run "+id, "removed the gateway container ygg-gateway-"+id+"-aa of run "+id,
		"removed the gateway network ygg-gw-"+id+" of run "+id)
	if code, out, errOut := ygg(t, "run", "rm", id, "--apply", "--no-containers", "--project", company); code != ExitDone {
		t.Errorf("ygg run rm: exit %d:\n%s%s", code, out, errOut)
	}
	if left := copiesIn(t, work); len(left) != 0 {
		t.Errorf("the copy is still there, and it held only the run's own pointer beside what was delivered: %v", left)
	}
}

// A graph that takes no task in the shop says so when the run starts, before anything is paid for.
//
// serial: sets HOME and YGG_HOME.
func TestTheStartNamesAProjectThatGetsNoTask(t *testing.T) {
	workFolder(t)
	company := aCompany(t)
	gitIn(t, company, "submodule", "update", "-q", "--init", "--recursive")
	for move, says := range map[string]bool{"": false, ", generated: [REPOS.md]": true} {
		graph := t.TempDir()
		if err := os.CopyFS(graph, os.DirFS("../../testdata/toy")); err != nil {
			t.Fatal(err)
		}
		put(t, filepath.Join(graph, "graph.yaml"), "name: toy\nversion: 3.0.0\nschema: 2\nnodes:\n"+
			"  - { id: design, kind: agent, role: planner, prompt: prompts/design.md, repo: products/site, input: [rejection], output: ygg.implement/v1 }\n"+
			"  - { id: design-gate, kind: gate, gate: design }\n"+
			"  - { id: plan, kind: agent, role: planner, prompt: prompts/plan.md, scratch: true, input: [rejection, refusal], output: ygg.plan/v1 }\n"+
			"  - { id: ready, kind: tasks, from: plan }\n"+
			"  - { id: tasks, kind: foreach, over: tasks, nodes: [{ id: land, kind: merge, realm: leaf }, { id: move, kind: pointer, realm: leaf"+move+" }] }\n")
		_, out, errOut := ygg(t, "run", "--mode", "step-by-step", "--project", company, "--config", scriptedConfig(t, builtNow, ""), "--graph", graph)
		started, line := strings.Index(out, " started in "), strings.Index(out, "\nThis graph takes no task in products/shop: its node move commits REPOS.md")
		if started < 0 || (line > started) != says || strings.Contains(out, "no task in products/site") {
			t.Errorf("with %q:\n%s%s", move, out, errOut)
		}
		if stopped := strings.Index(out, "stopped at approval point design-gate"); says && stopped < line {
			t.Errorf("the line does not come before the first stop:\n%s", out)
		}
	}
}

// A run that works in the project itself, as with --disposable-clone and under ygg bridge, delivers nothing. In a company that lists a
// project it is refused before anything is made, whether that project is checked out or not.
//
// serial: sets HOME and YGG_HOME.
func TestARunInPlaceIsRefusedInACompany(t *testing.T) {
	work := workFolder(t)
	_, config := project(t, "script.yaml", "mode: unattended\n")
	company := aCompany(t)
	args := []string{"--project", company, "--config", config, "--graph", toyRealm(t)}
	for _, when := range []string{"not checked out", "checked out"} {
		code, out, errOut := ygg(t, append([]string{"run", "--disposable-clone"}, args...)...)
		if code != ExitRefused {
			t.Errorf("%s: exit %d:\n%s%s", when, code, out, errOut)
		}
		wants(t, when, errOut, "products/shop", "a project of its own", "delivers nothing", "start the run in "+filepath.Join(company, "products", "shop"))
		nothingMade(t, work, company)
		c := quietCommand(t.Context())
		c.ownProject = true
		if code := c.runStart(args); code != ExitRefused {
			t.Errorf("%s, under the bridge: exit %d", when, code)
		}
		nothingMade(t, work, company)
		gitIn(t, company, "submodule", "update", "-q", "--init", "--recursive")
	}
}
