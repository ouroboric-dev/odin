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

// A graph says that it builds new software with creates: true on its init node. One that says nothing creates no repository:
// the run is refused before anything is created, and the leaves that the project has stay part of it.
func TestAnInitNodeThatDoesNotCreateRefusesANewRepository(t *testing.T) {
	t.Parallel()
	const plainInit = "  - { id: leaves, kind: init, from: docs/leaves.yaml }\n"
	const web = "leaves:\n  repos/web:\n    realm: midgard-react\n    realm_version: 0.1.0\n    description: The web app.\n"
	const api = "  repos/api:\n    realm: helheim-go\n    realm_version: 0.2.0\n    description: The API.\n"
	for name, c := range map[string]struct {
		node, leaves string
		refused      bool
	}{
		"a new one, and no key":           {plainInit, web + api, true},
		"a new one, and creates: false":   {strings.Replace(plainInit, " }", ", creates: false }", 1), web + api, true},
		"a new one, and creates: true":    {strings.Replace(plainInit, " }", ", creates: true }", 1), web + api, false},
		"the project's alone, and no key": {plainInit, web, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := startRealms(t, realmsSetup{nodes: c.node, script: "steps: {}\n", leaves: map[string]string{"repos/web": "midgard-react"},
				realms: []realmFiles{recipeRealm("midgard-react", "0.1.0", "web.txt", "Web."), recipeRealm("helheim-go", "0.2.0", "api.txt", "API.")}})
			writeProject(t, r.Project, map[string]string{"docs/leaves.yaml": c.leaves})
			head := git1(t, r.Project, "rev-parse", "HEAD")
			out, err := Advance(bg, r)
			if !c.refused {
				if err != nil || out.Status != run.StatusDone {
					t.Fatalf("Advance() = %+v, %v (%s)", out, err, r.State.Error)
				}
				return
			}
			if err != nil || out.Status != run.StatusFailed {
				t.Fatalf("Advance() = %+v, %v; want a refusal", out, err)
			}
			for _, want := range []string{"repos/api", "creates: true", "nothing was created"} {
				if !strings.Contains(r.State.Error, want) {
					t.Errorf("the refusal says %q; want %q", r.State.Error, want)
				}
			}
			if strings.Contains(r.State.Error, "repos/web") {
				t.Errorf("the refusal names a leaf that the project has: %q", r.State.Error)
			}
			if _, err := os.Lstat(filepath.Join(r.Project, "repos", "api")); err == nil || git1(t, r.Project, "rev-parse", "HEAD") != head || len(eventsNamed(t, r, gungnir.EventRepoCreated)) != 0 {
				t.Error("the run made something in the project")
			}
		})
	}
}

// With no repository in the project, a graph whose init node creates none can do nothing: the run does not start.
func TestARunThatCanHaveNoRepositoryDoesNotStart(t *testing.T) {
	t.Parallel()
	o := realmsSetup{nodes: "  - { id: leaves, kind: init, from: docs/leaves.yaml }\n", script: "steps: {}\n", realms: []realmFiles{recipeRealm("midgard-react", "0.1.0", "web.txt", "Web.")}}
	_, err := tryRealms(t, o)
	if err == nil {
		t.Fatal("the run started")
	}
	for _, want := range []string{"node leaves", "has no repository", "creates: true", "graph library", "a graph that builds new software"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal says %q; want %q", err, want)
		}
	}
}
