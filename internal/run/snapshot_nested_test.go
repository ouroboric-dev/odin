package run

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
)

// studioRun is a run on exampleStudio, whose two umbrellas each have a file of their own. The realms api and web define the check
// accept, each with an acceptance stack.
// With clash, the site needs postgres too, and the runtime realm of the company configures that one differently.
func studioRun(t *testing.T, clash bool) (*Run, *sandboxfake.Sandbox) {
	t.Helper()
	cfg := studioStore(t)
	b, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	_, store, _ := strings.Cut(string(b), "realms:\n  dir: ")
	store, _, _ = strings.Cut(store, "\n")
	for _, name := range []string{"api", "web"} {
		withAcceptance(t, store, name)
		pack := filepath.Join(store, name, "pack.yaml")
		b, err := os.ReadFile(pack)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(pack, []byte(strings.Replace(string(b), "checks:\n", "checks:\n  accept: [echo, accept]\n", 1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if clash {
		for name, change := range map[string][2]string{
			"web":   {"    needs: [s3]\n", "    needs: [postgres]\n"},
			"cloud": {"  s3:\n    image: " + s3Image + "\n    ports: [8333]\nprovides:\n  s3: s3\n", "  postgres:\n    image: " + pgImage + "\n    env: { POSTGRES_DB: other }\n    ports: [5432]\nprovides:\n  postgres: postgres\n"},
		} {
			pack := filepath.Join(store, name, "pack.yaml")
			b, err := os.ReadFile(pack)
			if err != nil || !strings.Contains(string(b), change[0]) {
				t.Fatalf("%s: %v\n%s", pack, err, b)
			}
			if err := os.WriteFile(pack, []byte(strings.Replace(string(b), change[0], change[1], 1)), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	project := cloned(t, exampleStudio())
	shop := filepath.Join(project, "products", "shop")
	for dir, name := range map[string]string{shop: "shop.md", project: "company.md"} {
		writeFiles(t, dir, map[string]string{name: "# Example Studio\n"})
		mustGit(t, dir, "add", name)
		mustGit(t, dir, "commit", "-q", "-m", "a file")
	}
	mustGit(t, project, "commit", "-q", "-m", "the shop", "products/shop")
	fake := &sandboxfake.Sandbox{}
	h := Hooks{NewSandbox: func(*SandboxSetup, string) (gungnir.Sandbox, error) { return fake, nil }}
	r, err := Start(ctx, Options{Project: project, Config: cfg, Graph: "softy", Hooks: h})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r, fake
}

// treeOf is the files in dir, by path.
func treeOf(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	if err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		files = append(files, filepath.ToSlash(rel))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	slices.Sort(files)
	return files
}

// The acceptance check at a move judges the umbrella that lists the leaf: its files, its direct leaves and their services, and nothing
// else of the tree. What judges or shows the whole product has the files of every umbrella.
func TestSnapshotOfAnUmbrella(t *testing.T) {
	t.Parallel()
	r, fake := studioRun(t, false)
	const api, web, site = "products/shop/repos/api", "products/shop/repos/web", "products/site"

	// A commit that the shop does not pin yet: the one that the move lands.
	dir := filepath.Join(r.Project, filepath.FromSlash(api))
	writeFiles(t, dir, map[string]string{"landed.txt": "landed\n"})
	mustGit(t, dir, "add", "landed.txt")
	mustGit(t, dir, "commit", "-q", "-m", "landed")
	landed := mustGit(t, dir, "rev-parse", "HEAD")

	inShop := []string{".gitmodules", "repos/api/README.md", "repos/web/README.md", "shop.md", "umbrella.yaml"}
	inCompany := []string{".gitmodules", "company.md", "products/site/README.md", "umbrella.yaml"}
	for name, c := range map[string]struct {
		leaf, website, realm string
		revs                 map[string]string
		files                []string
		services             string
		runs                 string
	}{
		"api":  {api, "", "api", map[string]string{api: landed}, append(slices.Clone(inShop), "repos/api/landed.txt"), "postgres=" + pgImage, "api,web"},
		"web":  {web, web, "web", nil, inShop, "postgres=" + pgImage, "api,web"},
		"site": {site, "", "web", nil, inCompany, "s3=" + s3Image, "web"},
	} {
		rl, err := r.Setup.RealmOf(c.leaf)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.MoveRunner(ctx, name, rl, c.leaf, c.website, c.revs); err != nil {
			t.Fatalf("%s: MoveRunner() = %v", name, err)
		}
		slices.Sort(c.files)
		if got := treeOf(t, filepath.Join(r.Dir, filepath.FromSlash(SnapshotKey(name, rl, c.website)))); !slices.Equal(got, c.files) {
			t.Errorf("%s: the snapshot holds %q, want %q", name, got, c.files)
		}
		if got := serviceNames(fake.Ups[len(fake.Ups)-1].Services); got != c.services {
			t.Errorf("%s: the sandbox starts %s, want %s", name, got, c.services)
		}
		runs, err := r.Setup.MoveRuns(c.leaf, "accept")
		var names []string
		for _, one := range runs {
			names = append(names, one.Realm.Name)
		}
		if err != nil || strings.Join(names, ",") != c.runs {
			t.Errorf("%s: MoveRuns() = %q, %v; want %s", name, names, err, c.runs)
		}
	}
	if err := r.Setup.CheckMove(api, ScenariosCheck); err == nil || !strings.Contains(err.Error(), "products/shop") {
		t.Errorf("CheckMove(scenarios) = %v; the scenarios are not in the shop", err)
	}
	if err := r.Setup.CheckMove(site, "contract"); err == nil || !strings.Contains(err.Error(), "the project") {
		t.Errorf("CheckMove() = %v; no realm there has the check", err)
	}

	whole := []string{".gitmodules", "company.md", "products/shop/.gitmodules", "products/shop/repos/api/README.md", "products/shop/repos/web/README.md",
		"products/shop/shop.md", "products/shop/umbrella.yaml", "products/site/README.md", "umbrella.yaml"}
	rl, _ := r.Setup.RealmOf(web)
	if _, err := r.SnapshotRunner(ctx, "loop", rl, nil); err != nil {
		t.Fatal(err)
	}
	if got := treeOf(t, filepath.Join(r.Dir, filepath.FromSlash(SnapshotKey("loop", rl, "")))); !slices.Equal(got, whole) {
		t.Errorf("the snapshot for the scenarios holds %q, want %q", got, whole)
	}
	dst := filepath.Join(t.TempDir(), "project")
	_, leaves, err := r.ExportProject(ctx, dst)
	if err != nil {
		t.Fatal(err)
	}
	if got := treeOf(t, dst); !slices.Equal(got, whole) {
		t.Errorf("the export holds %q, want %q", got, whole)
	}
	if got := slices.Sorted(maps.Keys(leaves)); !slices.Equal(got, []string{api, web, site}) {
		t.Errorf("the leaves of the export are %q", got)
	}
}

// Two umbrellas may configure one service differently: a move has the services of one of them. What runs the whole product cannot.
func TestAServiceThatTwoUmbrellasConfigureDifferently(t *testing.T) {
	t.Parallel()
	r, fake := studioRun(t, true)
	for i, leaf := range []string{"products/shop/repos/web", "products/site"} {
		rl, err := r.Setup.RealmOf(leaf)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.MoveRunner(ctx, "move-"+filepath.Base(leaf), rl, leaf, "", nil); err != nil {
			t.Fatalf("%s: MoveRunner() = %v", leaf, err)
		}
		if got := fake.Ups[i].Services; len(got) != 1 || (got[0].Env["POSTGRES_DB"] == "other") != (leaf == "products/site") {
			t.Errorf("%s: the sandbox starts %+v", leaf, got)
		}
		if _, err := r.SnapshotRunner(ctx, "loop", rl, nil); err == nil || !strings.Contains(err.Error(), "two different services named postgres") {
			t.Errorf("SnapshotRunner() = %v", err)
		}
	}
}
