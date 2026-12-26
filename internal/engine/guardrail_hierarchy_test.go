package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
)

// A run stops where a repository's place in the layers changes, and where the hook that checks the layers does, with no
// guardrails.yaml anywhere.

const (
	hierarchyPath = ".ygg/guardrails/hierarchy.yaml"
	hierarchyWhy  = "built in: where the repository sits in the layers, and what guards it"
	lintPath      = ".pre-commit-config.yaml"
	lintWhy       = "built in: the hook that checks the layers"
)

// The gate file of a stop at a path that no guardrails.yaml names says that ygg itself guards it.
func TestTheGateNamesOdinsOwnGuard(t *testing.T) {
	t.Parallel()
	r := startWith(t, setup{mode: "unattended", pack: packChecks, nodes: guardMerge, script: factoryScript(hierarchyPath)})
	wantGuardStop(t, r, "merge", hierarchyPath+" ("+hierarchyWhy+")", "guarded, by a guardrails.yaml or, where it says so, by ygg itself")
	l, _ := r.Leaf("repos/app")
	if inTree(t, l.Dir(), "main", hierarchyPath) {
		t.Error("main holds the file although the land stopped")
	}
	approveFactory(t, r, "merge")
	wantDone(t, r)
	if !inTree(t, l.Dir(), "main", hierarchyPath) {
		t.Error("the approved land did not land the file")
	}
}

// The lint config of a repository stops a land once the repository has its place in the layers, and not before.
func TestALandThatChangesTheLintConfig(t *testing.T) {
	t.Parallel()
	for name, layered := range map[string]bool{"in the layers": true, "in none": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := startWith(t, setup{mode: "unattended", pack: packChecks, nodes: guardMerge, script: factoryScript(lintPath)})
			if !layered {
				wantDone(t, r)
				return
			}
			l, _ := r.Leaf("repos/app")
			branch := git1(t, l.Dir(), "branch", "--show-current")
			git1(t, l.Dir(), "switch", "-q", "main")
			writeHierarchy(t, l.Dir())
			git1(t, l.Dir(), "switch", "-q", branch)
			wantGuardStop(t, r, "merge", lintPath, lintWhy)
			approveFactory(t, r, "merge")
			wantDone(t, r)
		})
	}
}

// writeHierarchy commits a hierarchy file of a person's in the repository at dir.
func writeHierarchy(t *testing.T, dir string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(hierarchyPath))
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("version: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git1(t, dir, "add", hierarchyPath)
	git1(t, dir, "commit", "-q", "-m", "a person's hierarchy")
}

func TestAMoveThatCommitsAHierarchyStops(t *testing.T) {
	t.Parallel()
	nodes := guardMerge + "  - { id: move, kind: pointer, repo: repos/app, checks: [unit], generated: [" + hierarchyPath + "] }\n"
	r := startWith(t, setup{mode: "unattended", pack: packChecks, nodes: nodes, script: okScript})
	full := filepath.Join(r.Project, filepath.FromSlash(hierarchyPath))
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("version: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wantGuardStop(t, r, "move", hierarchyPath, hierarchyWhy)
	approveFactory(t, r, "move")
	wantDone(t, r)
}

// The starter files go into the root of the project, so they could give it a place in the layers.
func TestAStarterHierarchyStops(t *testing.T) {
	t.Parallel()
	realms := starterRealms(t)
	realms[1].files["templates/starter/"+hierarchyPath+".tmpl"] = "version: 1\n"
	dir, _ := designFixture(t)
	r := startRealms(t, realmsSetup{nodes: initNode, script: "steps: {}\n", realms: realms, design: dir})
	writeLeaves(t, r, exampleStudioLeaves)
	wantGuardStop(t, r, "leaves", hierarchyPath, hierarchyWhy)
	if _, err := os.Stat(filepath.Join(r.Project, filepath.FromSlash(hierarchyPath))); err == nil {
		t.Error("the file was written although init stopped")
	}
	approveFactory(t, r, "leaves")
	wantDone(t, r)
}

// What a run writes into the project itself is judged by the project's own place in the layers.
func TestAFileForTheProjectThatIsItsLintConfig(t *testing.T) {
	t.Parallel()
	r := startWith(t, setup{nodes: guardMerge, pack: packChecks, script: okScript})
	n := schema.Node{ID: "docs", Kind: schema.KindPublish}
	write := map[string][]byte{lintPath: []byte("repos: []\n")}
	if err := guardFiles(bg, r, n, "", write, nil); err != nil {
		t.Errorf("guardFiles() = %v in a project that is in no layers", err)
	}
	writeHierarchy(t, r.Project)
	if err := guardFiles(bg, r, n, "", write, nil); err == nil || !strings.Contains(err.Error(), lintWhy) {
		t.Errorf("guardFiles() = %v in a project in the layers", err)
	}
	// Its place before the change counts, also when the same publication takes it away.
	if err := guardFiles(bg, r, n, "", write, []string{hierarchyPath}); err == nil || !strings.Contains(err.Error(), lintWhy) || !strings.Contains(err.Error(), hierarchyWhy) {
		t.Errorf("guardFiles() = %v for a publication that takes the hierarchy away too", err)
	}
}

// A template could give the repository that a run creates its place in the layers: it stops in the first commit, which is
// made with the repository, and in the rest of the template, which goes to main after it.
func TestACreatedRepositoryWithAHierarchyStops(t *testing.T) {
	t.Parallel()
	const later = ".ygg/guardrails/later.yaml"
	for name, c := range map[string]struct {
		first string // of the first commit, beside the licence
		files []string
		stops []string
	}{
		"in the first commit": {", " + hierarchyPath, []string{hierarchyPath, later}, []string{hierarchyPath, later}},
		"in the rest":         {"", []string{hierarchyPath, lintPath}, []string{hierarchyPath}},
		"in neither":          {", " + lintPath, []string{lintPath, "docs/" + hierarchyPath}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			realms := galleryRealms()
			for i := range realms {
				if realms[i].name == "helheim-go" {
					realms[i].pack = strings.Replace(realms[i].pack, "first_commit: [LICENSE]", "first_commit: [LICENSE"+c.first+"]", 1)
					for _, f := range c.files {
						realms[i].files["templates/leaf/"+f] = "version: 1\n"
					}
				}
			}
			r := initRun(t, galleryLeaves, realms...)
			api := filepath.Join(r.Project, "repos", "api")
			for i, p := range c.stops {
				wantGuardStop(t, r, "leaves", "repos/api/"+p+" ("+hierarchyWhy+")", hierarchyWhy)
				if _, err := os.Stat(api); err == nil && c.first != "" && i == 0 {
					t.Error("the leaf was created although init stopped")
				}
				approveFactory(t, r, "leaves")
			}
			wantDone(t, r)
			for _, f := range c.files {
				if !inTree(t, api, "main", f) {
					t.Errorf("main lacks %s", f)
				}
			}
		})
	}
}
