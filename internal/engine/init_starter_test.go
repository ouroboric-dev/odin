package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/starter/startertest"
)

// starterMessage is the subject of the commit in which init writes the starter files of the fixture runtime realm.
const starterMessage = "ygg init: write the starter files of the runtime realm niflheim-local 0.1.0"

// starterRootFiles are the starter files init writes at the project's root (its .gitignore lines it merges instead).
var starterRootFiles = []string{".devcontainer/devcontainer.json", ".env.example", "Makefile", "compose.yaml"}

// exampleStudioLeaves is the leaves file of Example Studio: the starter fixtures' realms, and their runtime realm.
const exampleStudioLeaves = runtimeLineFixture + `leaves:
  repos/api:
    realm: helheim-go
    realm_version: 0.1.0
    description: Example Studio's API.
  repos/web:
    realm: midgard-react
    realm_version: 0.1.0
    description: Example Studio's web app.
    consumes: [repos/api]
`

const runtimeLineFixture = "runtime:\n  realm: niflheim-local\n  realm_version: 0.1.0\n"

// starterRealms are a graph realm and the starter fixtures' realms (internal/starter/testdata/realms): the runtime
// realm niflheim-local with its templates/starter/ and a product start, and the build realms helheim-go and
// midgard-react, whose leaf templates ship a dev container as a real realm's do.
func starterRealms(t *testing.T) []realmFiles {
	t.Helper()
	runtime := startertest.Realm(t, "niflheim-local")
	runtime["pack.yaml"] += "product:\n  start: start.sh\n"
	runtime["start.sh"] = realmStart
	api := startertest.Realm(t, "helheim-go")
	api["templates/api/.devcontainer/devcontainer.json"] = startertest.DevContainer("api", startertest.APIImage)
	web := startertest.Realm(t, "midgard-react")
	web["templates/web/.devcontainer/devcontainer.json"] = startertest.DevContainer("web", startertest.WebImage)
	return []realmFiles{{name: "software", version: "0.1.0"},
		{name: "niflheim-local", version: "0.1.0", files: runtime},
		{name: "helheim-go", version: "0.1.0", files: api},
		{name: "midgard-react", version: "0.1.0", files: web}}
}

// starterRun is a run on a project with no leaves, of the starter realms, with the design input the web leaf's
// realm wants, and Example Studio's leaves file.
func starterRun(t *testing.T) *run.Run {
	t.Helper()
	dir, _ := designFixture(t)
	r := startRealms(t, realmsSetup{nodes: initNode, script: "steps: {}\n", realms: starterRealms(t), design: dir})
	writeLeaves(t, r, exampleStudioLeaves)
	return r
}

// golden is the starter golden file of path, with the project's name in place of Example Studio's folder name where
// the template names the project.
func golden(t *testing.T, path, project string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(startertest.Testdata(), "golden", filepath.FromSlash(path)+".golden"))
	if err != nil {
		t.Fatal(err)
	}
	s := strings.Replace(string(b), "# example-studio:", "# "+project+":", 1)
	return strings.Replace(s, `"name": "example-studio"`, `"name": "`+project+`"`, 1)
}

// starterCommits are the commits of the project whose subject is starterMessage.
func starterCommits(t *testing.T, project string) []string {
	t.Helper()
	return strings.Fields(git1(t, project, "log", "--format=%H", "-F", "--grep="+starterMessage))
}

// committedFiles are the files a commit changed, sorted.
func committedFiles(t *testing.T, project, sha string) []string {
	t.Helper()
	files := strings.Fields(git1(t, project, "show", "--name-only", "--format=", sha))
	slices.Sort(files)
	return files
}

func ignoreLines(t *testing.T, project string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(project, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

func TestInitWritesTheStarterFilesOfTheRuntimeRealm(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r := starterRun(t)
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	project := filepath.Base(r.Project)
	for _, f := range starterRootFiles {
		b, err := os.ReadFile(filepath.Join(r.Project, filepath.FromSlash(f)))
		if err != nil {
			t.Errorf("%s is not at the project's root: %v", f, err)
			continue
		}
		if want := golden(t, f, project); string(b) != want {
			t.Errorf("%s =\n%s\nwant the starter's render:\n%s", f, b, want)
		}
	}
	if b, err := os.ReadFile(filepath.Join(r.Project, "start.sh")); err != nil || string(b) != realmStart {
		t.Errorf("start.sh = %q, %v; want the realm's product start", b, err)
	}
	// The starter files are in one commit of their own, after the leaves were created.
	shas := starterCommits(t, r.Project)
	if len(shas) != 1 {
		t.Fatalf("commits that say %q: %v; want one", starterMessage, shas)
	}
	if got := committedFiles(t, r.Project, shas[0]); !slices.Equal(got, starterRootFiles) {
		t.Errorf("the starter commit holds %v; want %v", got, starterRootFiles)
	}
	if got := git1(t, r.Project, "log", "--format=%s", shas[0]+"..HEAD"); strings.Contains(got, "Create leaf") {
		t.Errorf("a leaf was created after the starter files: %q", got)
	}
	// The template's .gitignore lines are merged into the project's .gitignore.
	if got := ignoreLines(t, r.Project); !slices.Contains(got, ".factory/") || !slices.Contains(got, ".env") || !slices.Contains(got, ".data/") {
		t.Errorf(".gitignore = %q; want .factory/, .env and .data/", got)
	}
	if st := git1(t, r.Project, "status", "--porcelain", "--untracked-files=all", "--", "."); st != "" && !onlyRunFiles(st) {
		t.Errorf("init left changes in the project: %q", st)
	}

	// Run again, init adds no commit.
	head := git1(t, r.Project, "rev-parse", "HEAD")
	if err := runInit(ctx, r, schema.Node{ID: "leaves", Kind: schema.KindInit, From: "docs/leaves.yaml"}); err != nil {
		t.Fatalf("init run again = %v", err)
	}
	if again := git1(t, r.Project, "rev-parse", "HEAD"); again != head {
		t.Errorf("init run again moved the project from %s to %s", head, again)
	}

	// A stop between the write and the commit leaves the plan's file untracked: run again, init commits it.
	git1(t, r.Project, "rm", "-q", "--cached", "--", "Makefile")
	git1(t, r.Project, "commit", "-q", "-m", "untrack the Makefile")
	if err := runInit(ctx, r, schema.Node{ID: "leaves", Kind: schema.KindInit, From: "docs/leaves.yaml"}); err != nil {
		t.Fatalf("init run again over an untracked Makefile = %v", err)
	}
	if shas := starterCommits(t, r.Project); len(shas) != 2 || !slices.Equal(committedFiles(t, r.Project, shas[0]), []string{"Makefile"}) {
		t.Errorf("init run again over an untracked Makefile made starter commits %v; want a second one holding the Makefile", shas)
	}
}

// onlyRunFiles says whether a status lists only the leaves file the test wrote by hand.
func onlyRunFiles(st string) bool {
	for _, l := range strings.Split(st, "\n") {
		if !strings.HasSuffix(l, "docs/leaves.yaml") {
			return false
		}
	}
	return true
}

// A gallery-shaped umbrella that has its own compose.yaml and .gitignore keeps the compose.yaml byte for byte, and
// gets the template's .gitignore lines added to its own. A starter file its .gitignore ignores is written, and not
// committed.
func TestInitKeepsTheProjectsOwnStarterFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r := starterRun(t)
	const own = "# the gallery's own compose file\nservices:\n  db:\n    image: postgres\n"
	commitFile(t, r.Project, "compose.yaml", own, 0o644)
	commitFile(t, r.Project, ".gitignore", "node_modules/\n.env.example\n", 0o644)
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	if b, _ := os.ReadFile(filepath.Join(r.Project, "compose.yaml")); string(b) != own {
		t.Errorf("compose.yaml = %q; want the project's own, byte for byte", b)
	}
	shas := starterCommits(t, r.Project)
	if len(shas) != 1 {
		t.Fatalf("commits that say %q: %v; want one", starterMessage, shas)
	}
	if got, want := committedFiles(t, r.Project, shas[0]), []string{".devcontainer/devcontainer.json", "Makefile"}; !slices.Equal(got, want) {
		t.Errorf("the starter commit holds %v; want %v", got, want)
	}
	if _, err := os.Stat(filepath.Join(r.Project, ".env.example")); err != nil {
		t.Errorf("the ignored .env.example was not written: %v", err)
	}
	if got, want := ignoreLines(t, r.Project), []string{"node_modules/", ".env.example", ".factory/", ".data/", ".env"}; !slices.Equal(got, want) {
		t.Errorf(".gitignore = %q; want %q", got, want)
	}
}

// A project with no runtime realm, or whose runtime realm has no templates/starter/, gets no starter files.
func TestInitRendersNoStarterFilesWithoutTheRuntimeRealmsTemplates(t *testing.T) {
	t.Parallel()
	for name, r := range map[string]*run.Run{
		"no runtime realm":    initRun(t, galleryLeaves, galleryRealms()...),
		"no starter template": initRun(t, runtimeLine("niflheim-local", "0.1.0")+galleryLeaves, append(galleryRealms(), runtimeFiles("niflheim-local", "0.1.0", "postgres", "s3"))...),
	} {
		if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
			t.Fatalf("%s: Advance() = %+v, %v", name, out, err)
		}
		for _, f := range starterRootFiles {
			if _, err := os.Stat(filepath.Join(r.Project, filepath.FromSlash(f))); err == nil {
				t.Errorf("%s: init wrote %s", name, f)
			}
		}
		if shas := starterCommits(t, r.Project); len(shas) != 0 {
			t.Errorf("%s: init made starter commits %v", name, shas)
		}
		if got := ignoreLines(t, r.Project); slices.Contains(got, ".env") {
			t.Errorf("%s: .gitignore = %q; want no .env", name, got)
		}
	}
}
