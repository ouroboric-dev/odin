package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// A run creates a repository only at an init node, and only one that the spec names. One part is open: a graph whose own
// pack.yaml has a recipe for a repository (leaves:) still creates it. No graph that is shipped has one.

func TestInitCreatesTheRepositoriesTheSpecNamesAndNoOther(t *testing.T) {
	t.Parallel()
	r := initRun(t, galleryLeaves)
	u, err := schema.LoadUmbrella(r.Project)
	if err != nil {
		t.Fatal(err)
	}
	had := u.Paths()
	wantDone(t, r)
	if u, err = schema.LoadUmbrella(r.Project); err != nil {
		t.Fatal(err)
	}
	made := slices.DeleteFunc(u.Paths(), func(p string) bool { return slices.Contains(had, p) })
	if got := strings.Join(made, ","); got != "repos/api,repos/web" {
		t.Errorf("the run created %q, want the two leaves of the spec", got)
	}
	if n := len(eventsNamed(t, r, gungnir.EventRepoCreated)); n != 2 {
		t.Errorf("the ledger tells of %d new repositories, want 2", n)
	}
}

// A graph with no init node, such as the one of a change, creates none, also when its plan names one.
func TestARunWithNoInitNodeCreatesNoRepository(t *testing.T) {
	t.Parallel()
	plan := planOf(taskOf("p-T001", "repos/new", "S"))
	r := startRealms(t, realmsSetup{mode: "unattended", nodes: taskShape, script: withPlan(plan, "steps:\n"+writeStep("p-t001-implement", "web.txt")),
		realms: []realmFiles{recipeRealm("midgard-react", "0.1.0", "web.txt", "Web.")}, leaves: map[string]string{"repos/web": "midgard-react"}})
	head := git1(t, r.Project, "rev-parse", "HEAD")
	out, err := Advance(bg, r)
	if err != nil || out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), `"repos/new" is not a leaf of this project`) {
		t.Errorf("Advance() = %+v, %v; want a refusal of the leaf that the project lacks", out, err)
	}
	if _, err := os.Lstat(filepath.Join(r.Project, "repos", "new")); err == nil || git1(t, r.Project, "rev-parse", "HEAD") != head {
		t.Error("the run made something in the project")
	}
	if n := len(eventsNamed(t, r, gungnir.EventRepoCreated)); n != 0 {
		t.Errorf("the ledger tells of %d new repositories", n)
	}
}
