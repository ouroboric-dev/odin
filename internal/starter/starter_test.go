package starter

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	gstarter "github.com/ouroboric-dev/gungnir/starter"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/starter/startertest"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/golden")

// plan loads the fixture's product and plans its files.
func plan(t *testing.T, f startertest.Fixture) []File {
	t.Helper()
	p, err := Load(f.Umbrella, &realm.Store{Dir: f.Store, Kind: "realm"})
	if err != nil {
		t.Fatal(err)
	}
	files, err := p.Plan()
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// planErr loads and plans, and returns the first error.
func planErr(f startertest.Fixture) error {
	p, err := Load(f.Umbrella, &realm.Store{Dir: f.Store, Kind: "realm"})
	if err != nil {
		return err
	}
	_, err = p.Plan()
	return err
}

func model(t *testing.T, f startertest.Fixture) gstarter.Model {
	t.Helper()
	p, err := Load(f.Umbrella, &realm.Store{Dir: f.Store, Kind: "realm"})
	if err != nil {
		t.Fatal(err)
	}
	m, err := p.Model()
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func paths(files []File) []string {
	var out []string
	for _, f := range files {
		out = append(out, f.Path)
	}
	return out
}

func actions(res []Result) map[string]Action {
	out := map[string]Action{}
	for _, r := range res {
		out[r.Path] = r.Action
	}
	return out
}

// tree returns every file under dir but .git, by slash path, with its bytes.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return fs.SkipDir
		}
		if d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		if d.Type()&fs.ModeSymlink != 0 {
			out[filepath.ToSlash(rel)] = "symlink"
			return nil
		}
		b, err := os.ReadFile(p)
		out[filepath.ToSlash(rel)] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func write(t *testing.T, f startertest.Fixture, files []File, opt Options) ([]Result, error) {
	t.Helper()
	return Write(context.Background(), f.Umbrella, files, opt)
}

// The files of Example Studio are the golden ones: the runtime realm's starter templates at the root, and each leaf
// realm's Containerfile and .dockerignore in its leaf. Run with -update to rewrite testdata/golden.
func TestThePlanOfExampleStudioIsGolden(t *testing.T) {
	t.Parallel()
	f := startertest.Build(t, startertest.Umbrella)
	files := plan(t, f)
	want := []string{".devcontainer/devcontainer.json", ".env.example", ".gitignore", "Makefile", "compose.yaml",
		"repos/api/.dockerignore", "repos/api/Containerfile", "repos/web/.dockerignore", "repos/web/Containerfile"}
	if got := paths(files); !slices.Equal(got, want) {
		t.Fatalf("paths = %q, want %q (sorted)", got, want)
	}
	golden := filepath.Join(startertest.Testdata(), "golden")
	for _, file := range files {
		g := filepath.Join(golden, filepath.FromSlash(file.Path)+".golden")
		if *update {
			startertest.Write(t, g, string(file.Data))
			continue
		}
		b, err := os.ReadFile(g)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(b, file.Data) {
			t.Errorf("%s differs from %s:\n%s", file.Path, g, file.Data)
		}
	}
	for _, file := range files {
		wantRepo := ""
		if strings.HasPrefix(file.Path, "repos/") {
			wantRepo = file.Path[:strings.LastIndex(file.Path, "/")]
		}
		if file.Repo != wantRepo {
			t.Errorf("%s: Repo = %q, want %q", file.Path, file.Repo, wantRepo)
		}
	}
}

// Settings come from the packs, wired to the runtime realm's services and to the leaf the web leaf consumes.
func TestTheModelWiresTheSettings(t *testing.T) {
	t.Parallel()
	m := model(t, startertest.Build(t, startertest.Umbrella))
	got := map[string]gstarter.Setting{}
	for _, l := range m.Leaves {
		for _, s := range l.Settings {
			got[l.Service+"."+s.Name] = s
		}
	}
	for key, want := range map[string]gstarter.Setting{
		"api.DATABASE_URL":     {Name: "DATABASE_URL", Value: "postgres://postgres@postgres:5432/app?sslmode=disable"},
		"api.S3_ENDPOINT":      {Name: "S3_ENDPOINT", Value: "http://s3:8333"},
		"api.PORT":             {Name: "PORT", Value: "8080"},
		"api.S3_ACCESS_KEY_ID": {Name: "S3_ACCESS_KEY_ID", Secret: true},
		"web.API_URL":          {Name: "API_URL", Value: "http://api:8080"},
		"web.HOST":             {Name: "HOST", Value: "0.0.0.0"},
	} {
		if got[key] != want {
			t.Errorf("%s = %+v, want %+v", key, got[key], want)
		}
	}
	if m.Project != "example-studio" || m.ComposeVersion != "2.40.3" {
		t.Errorf("Project, ComposeVersion = %q, %q", m.Project, m.ComposeVersion)
	}
	api, web := m.Leaves[0], m.Leaves[1]
	if api.Image != startertest.APIImage || web.Image != startertest.WebImage {
		t.Errorf("images = %q, %q: want each leaf's dev container image", api.Image, web.Image)
	}
	if api.Realm != "helheim-go" || api.Test != "go test -race ./..." || web.Lint != "npm ci && npm run lint" {
		t.Errorf("api = %+v, web = %+v", api, web)
	}
	if !slices.Equal(web.Consumes, []gstarter.LeafRef{{Dir: "repos/api", Service: "api"}}) {
		t.Errorf("web.Consumes = %+v", web.Consumes)
	}
}

// The packs and umbrella.yaml give maps and lists in any order; Odin sorts every list the model holds, so Check
// passes and a render is the same each time.
func TestOdinSortsWhatThePacksGive(t *testing.T) {
	t.Parallel()
	m := model(t, startertest.Build(t, startertest.Umbrella))
	if err := m.Check(); err != nil {
		t.Fatal(err)
	}
	api := m.Leaves[0]
	if !slices.Equal(api.Needs, []string{"postgres", "s3"}) { // the pack says [s3, postgres]
		t.Errorf("api.Needs = %q", api.Needs)
	}
	var names []string
	for _, s := range api.Settings {
		names = append(names, s.Name)
	}
	if !slices.IsSorted(names) || len(names) != 7 {
		t.Errorf("api settings = %q, want all seven sorted", names)
	}
	if !slices.Equal(m.Secrets, []string{"S3_ACCESS_KEY_ID", "S3_SECRET_ACCESS_KEY"}) {
		t.Errorf("Secrets = %q", m.Secrets)
	}
	if m.Services[0].Name != "postgres" || m.Services[1].Name != "s3" {
		t.Errorf("services = %+v", m.Services)
	}

	// A leaf that consumes two leaves, listed against their order.
	u := strings.Replace(startertest.Umbrella, "      - repos/api\n", "      - repos/zeta\n      - repos/api\n", 1) +
		"  repos/zeta:\n    kind: leaf\n    owner: example-studio\n    visibility: private\n    realm: helheim-go\n    realm_version: 0.2.0\n"
	f := startertest.Build(t, u)
	startertest.Repo(t, filepath.Join(f.Umbrella, "repos", "zeta"), map[string]string{
		".devcontainer/devcontainer.json": `{"image": "` + startertest.APIImage + `"}`})
	m = model(t, f)
	web := m.Leaves[1]
	if want := []gstarter.LeafRef{{Dir: "repos/api", Service: "api"}, {Dir: "repos/zeta", Service: "zeta"}}; !slices.Equal(web.Consumes, want) {
		t.Errorf("web.Consumes = %+v, want %+v", web.Consumes, want)
	}
	if err := m.Check(); err != nil {
		t.Fatal(err)
	}
}

// The one published port is the PORT of the leaf whose realm has a user interface; a product with none publishes
// none.
func TestOnlyTheUILeafPublishesItsPort(t *testing.T) {
	t.Parallel()
	m := model(t, startertest.Build(t, startertest.Umbrella))
	api, web := m.Leaves[0], m.Leaves[1]
	if api.Port != 8080 || api.HostPort != 0 {
		t.Errorf("api Port, HostPort = %d, %d; want 8080, 0", api.Port, api.HostPort)
	}
	if web.Port != 3000 || web.HostPort != 3000 {
		t.Errorf("web Port, HostPort = %d, %d; want 3000, 3000", web.Port, web.HostPort)
	}

	u := strings.Split(startertest.Umbrella, "  repos/web:\n")[0]
	m = model(t, startertest.Build(t, u))
	if len(m.Leaves) != 1 || m.Leaves[0].HostPort != 0 {
		t.Errorf("an API alone publishes %+v", m.Leaves)
	}
}

func TestWriteWritesTheMissingFilesAndASecondRunNothing(t *testing.T) {
	t.Parallel()
	f := startertest.Build(t, startertest.Umbrella)
	files := plan(t, f)
	res, err := write(t, f, files, Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res {
		if r.Action != Wrote {
			t.Errorf("%s: %s, want wrote", r.Path, r.Action)
		}
	}
	on := tree(t, f.Umbrella)
	for _, file := range files {
		if on[file.Path] != string(file.Data) {
			t.Errorf("%s on disk is not the planned file", file.Path)
		}
	}
	// It stages nothing.
	if s := startertest.Git(t, f.Umbrella, "diff", "--cached", "--name-only"); s != "" {
		t.Errorf("staged: %s", s)
	}
	if s := startertest.Git(t, filepath.Join(f.Umbrella, "repos", "api"), "diff", "--cached", "--name-only"); s != "" {
		t.Errorf("staged in the leaf: %s", s)
	}

	res, err = write(t, f, plan(t, f), Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res {
		if r.Action != Kept {
			t.Errorf("second run: %s: %s, want kept", r.Path, r.Action)
		}
	}
	if n := Written(res); n != 0 {
		t.Errorf("Written = %d after a second run", n)
	}
}

func TestDryRunWritesNothing(t *testing.T) {
	t.Parallel()
	f := startertest.Build(t, startertest.Umbrella)
	startertest.Write(t, filepath.Join(f.Umbrella, "compose.yaml"), "# hand-made\n")
	startertest.Git(t, f.Umbrella, "add", "compose.yaml")
	startertest.Git(t, f.Umbrella, "commit", "-q", "-m", "hand-made compose")
	before := tree(t, f.Umbrella)
	for _, replace := range []bool{false, true} {
		res, err := write(t, f, plan(t, f), Options{DryRun: true, Replace: replace})
		if err != nil {
			t.Fatal(err)
		}
		a := actions(res)
		if a["Makefile"] != WouldWrite || a["repos/web/Containerfile"] != WouldWrite {
			t.Errorf("replace %v: %v", replace, a)
		}
		want := Kept
		if replace {
			want = WouldReplace
		}
		if a["compose.yaml"] != want {
			t.Errorf("replace %v: compose.yaml %s, want %s", replace, a["compose.yaml"], want)
		}
		if Written(res) == 0 {
			t.Errorf("replace %v: a dry run with files to write counts none", replace)
		}
	}
	if after := tree(t, f.Umbrella); !mapsEqual(before, after) {
		t.Errorf("a dry run changed the umbrella")
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if bv, ok := b[k]; !ok || bv != v {
			return false
		}
	}
	return true
}

// A file the product has, the umbrella's or a leaf's, is kept unless --replace; with it, a committed file is replaced.
func TestReplaceOverwritesACommittedFile(t *testing.T) {
	t.Parallel()
	f := startertest.Build(t, startertest.Umbrella)
	api := filepath.Join(f.Umbrella, "repos", "api")
	startertest.Write(t, filepath.Join(f.Umbrella, "compose.yaml"), "# hand-made\n")
	startertest.Git(t, f.Umbrella, "add", "compose.yaml")
	startertest.Git(t, f.Umbrella, "commit", "-q", "-m", "hand-made compose")
	startertest.Write(t, filepath.Join(api, "Containerfile"), "FROM scratch\n")
	startertest.Git(t, api, "add", "Containerfile")
	startertest.Git(t, api, "commit", "-q", "-m", "hand-made image")

	res, err := write(t, f, plan(t, f), Options{})
	if err != nil {
		t.Fatal(err)
	}
	a := actions(res)
	if a["compose.yaml"] != Kept || a["repos/api/Containerfile"] != Kept || a["Makefile"] != Wrote {
		t.Fatalf("without --replace: %v", a)
	}
	if on := tree(t, f.Umbrella); on["compose.yaml"] != "# hand-made\n" || on["repos/api/Containerfile"] != "FROM scratch\n" {
		t.Fatal("a kept file changed")
	}

	files := plan(t, f)
	res, err = write(t, f, files, Options{Replace: true})
	if err != nil {
		t.Fatal(err)
	}
	a = actions(res)
	if a["compose.yaml"] != Replaced || a["repos/api/Containerfile"] != Replaced || a["Makefile"] != Kept {
		t.Fatalf("with --replace: %v", a)
	}
	on := tree(t, f.Umbrella)
	for _, file := range files {
		if on[file.Path] != string(file.Data) {
			t.Errorf("%s is not the rendered file after --replace", file.Path)
		}
	}
	if s := startertest.Git(t, f.Umbrella, "diff", "--cached", "--name-only"); s != "" {
		t.Errorf("staged: %s", s)
	}
}

// --replace refuses a tracked file with changes that are not committed, in the umbrella or a leaf, and then writes
// nothing at all.
func TestReplaceRefusesADirtyFile(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		path   string
		staged bool
	}{{"compose.yaml", false}, {"compose.yaml", true}, {"repos/api/Containerfile", false}, {"repos/api/Containerfile", true}} {
		path := c.path
		t.Run(fmt.Sprintf("%s staged %v", strings.ReplaceAll(path, "/", "_"), c.staged), func(t *testing.T) {
			t.Parallel()
			f := startertest.Build(t, startertest.Umbrella)
			repo := f.Umbrella
			rel := path
			if strings.HasPrefix(path, "repos/api/") {
				repo, rel = filepath.Join(f.Umbrella, "repos", "api"), strings.TrimPrefix(path, "repos/api/")
			}
			startertest.Write(t, filepath.Join(repo, rel), "# committed\n")
			startertest.Git(t, repo, "add", rel)
			startertest.Git(t, repo, "commit", "-q", "-m", "commit it")
			startertest.Write(t, filepath.Join(repo, rel), "# changed, not committed\n")
			if c.staged {
				startertest.Git(t, repo, "add", rel)
			}
			before := tree(t, f.Umbrella)
			_, err := write(t, f, plan(t, f), Options{Replace: true})
			if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "not committed") {
				t.Fatalf("err = %v, want a refusal naming %s", err, path)
			}
			if !mapsEqual(before, tree(t, f.Umbrella)) {
				t.Error("a refused --replace wrote files")
			}
			// Without --replace the file is kept, dirty or not.
			res, err := write(t, f, plan(t, f), Options{})
			if err != nil {
				t.Fatal(err)
			}
			if actions(res)[path] != Kept {
				t.Errorf("without --replace: %s", actions(res)[path])
			}
		})
	}
}

// --replace overwrites only a file git tracks with nothing to commit: an untracked file, an ignored one, or any file
// of an umbrella that is no git repo is refused, left as it was, and nothing at all is written.
func TestReplaceRefusesAFileGitCannotBringBack(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		setup func(t *testing.T, f startertest.Fixture)
		path  string
		want  string
	}{
		"untracked": {func(t *testing.T, f startertest.Fixture) {
			startertest.Write(t, filepath.Join(f.Umbrella, "compose.yaml"), "# hand-made, never committed\n")
		}, "compose.yaml", "does not track"},
		"untracked in a leaf": {func(t *testing.T, f startertest.Fixture) {
			startertest.Write(t, filepath.Join(f.Umbrella, "repos", "web", "Containerfile"), "FROM scratch\n")
		}, "repos/web/Containerfile", "does not track"},
		"ignored": {func(t *testing.T, f startertest.Fixture) {
			startertest.Write(t, filepath.Join(f.Umbrella, "Makefile"), "all:\n")
			startertest.Write(t, filepath.Join(f.Umbrella, ".gitignore"), "Makefile\n")
			startertest.Git(t, f.Umbrella, "add", ".gitignore")
			startertest.Git(t, f.Umbrella, "commit", "-q", "-m", "ignore the Makefile")
		}, "Makefile", "ignores"},
		"no git repo": {func(t *testing.T, f startertest.Fixture) {
			if err := os.RemoveAll(filepath.Join(f.Umbrella, ".git")); err != nil {
				t.Fatal(err)
			}
			startertest.Write(t, filepath.Join(f.Umbrella, "compose.yaml"), "# hand-made\n")
		}, "compose.yaml", "git"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := startertest.Build(t, startertest.Umbrella)
			files := plan(t, f)
			c.setup(t, f)
			before := tree(t, f.Umbrella)
			for _, dry := range []bool{false, true} {
				_, err := write(t, f, files, Options{Replace: true, DryRun: dry})
				if err == nil || !strings.Contains(err.Error(), c.path) || !strings.Contains(err.Error(), c.want) {
					t.Fatalf("dry run %v: err = %v, want a refusal of %s that says %q", dry, err, c.path, c.want)
				}
			}
			if !mapsEqual(before, tree(t, f.Umbrella)) {
				t.Error("a refused --replace changed the umbrella")
			}
			// Without --replace the file is kept as it is.
			res, err := write(t, f, files, Options{})
			if err != nil {
				t.Fatal(err)
			}
			if actions(res)[c.path] != Kept || tree(t, f.Umbrella)[c.path] != before[c.path] {
				t.Errorf("without --replace: %s %s", c.path, actions(res)[c.path])
			}
		})
	}
}

// A symlink anywhere on the way to a file is refused, and nothing is written.
func TestASymlinkOnThePathIsRefused(t *testing.T) {
	t.Parallel()
	cases := map[string]func(t *testing.T, f startertest.Fixture){
		"folder": func(t *testing.T, f startertest.Fixture) {
			if err := os.Symlink(t.TempDir(), filepath.Join(f.Umbrella, ".devcontainer")); err != nil {
				t.Fatal(err)
			}
		},
		"file": func(t *testing.T, f startertest.Fixture) {
			if err := os.Symlink(filepath.Join(t.TempDir(), "elsewhere"), filepath.Join(f.Umbrella, "Makefile")); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := startertest.Build(t, startertest.Umbrella)
			files := plan(t, f)
			setup(t, f)
			before := tree(t, f.Umbrella)
			for _, replace := range []bool{false, true} {
				_, err := write(t, f, files, Options{Replace: replace})
				if err == nil || !strings.Contains(err.Error(), "symlink") {
					t.Fatalf("replace %v: err = %v, want a symlink refusal", replace, err)
				}
			}
			if !mapsEqual(before, tree(t, f.Umbrella)) {
				t.Error("a refused write wrote files")
			}
		})
	}
}

// A file whose name differs only in case from one on disk, or from another planned file, is refused: on a
// case-insensitive file system the two are one.
func TestACaseCollisionIsRefused(t *testing.T) {
	t.Parallel()
	f := startertest.Build(t, startertest.Umbrella)
	files := plan(t, f)
	startertest.Write(t, filepath.Join(f.Umbrella, "MAKEFILE"), "all:\n")
	if _, err := write(t, f, files, Options{}); err == nil || !strings.Contains(err.Error(), "MAKEFILE") {
		t.Fatalf("err = %v, want a refusal naming MAKEFILE", err)
	}
	if _, err := os.Stat(filepath.Join(f.Umbrella, "compose.yaml")); err == nil {
		t.Error("a refused write wrote compose.yaml")
	}

	g := startertest.Build(t, startertest.Umbrella)
	if err := os.Mkdir(filepath.Join(g.Umbrella, ".DevContainer"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := write(t, g, plan(t, g), Options{}); err == nil || !strings.Contains(err.Error(), ".DevContainer") {
		t.Fatalf("err = %v, want a refusal naming .DevContainer", err)
	}

	h := startertest.Build(t, startertest.Umbrella)
	twins := []File{{Path: "notes.md", Data: []byte("a")}, {Path: "Notes.md", Data: []byte("b")}}
	if _, err := write(t, h, twins, Options{}); err == nil || !strings.Contains(err.Error(), "Notes.md") {
		t.Fatalf("err = %v, want a refusal of two files one in case", err)
	}
}

// A file outside the umbrella or inside a .git folder is refused.
func TestATargetOutsideTheUmbrellaOrInGitIsRefused(t *testing.T) {
	t.Parallel()
	f := startertest.Build(t, startertest.Umbrella)
	for _, p := range []string{".git/hooks/pre-commit", ".GIT/config", "repos/api/.git/config", "../escape", "/etc/escape", "", ".", "a/../../b", `a\b`} {
		_, err := write(t, f, []File{{Path: p, Data: []byte("x")}}, Options{})
		if err == nil {
			t.Errorf("%q: no refusal", p)
		}
	}
	if _, err := os.Stat(filepath.Join(f.Umbrella, ".git", "hooks", "pre-commit")); err == nil {
		t.Error("wrote into .git")
	}
	// A path inside the umbrella, outside .git, is written: the refusals above are of the path alone.
	if res, err := write(t, f, []File{{Path: "docs/.github/ok.md", Data: []byte("x")}}, Options{}); err != nil || len(res) != 1 || res[0].Action != Wrote {
		t.Errorf("docs/.github/ok.md: %v, %v", res, err)
	}
}

func TestAnUmbrellaWithNoRuntimeRealmIsRefused(t *testing.T) {
	t.Parallel()
	u := strings.Replace(startertest.Umbrella, "runtime: niflheim-local\nruntime_version: 0.2.0\n", "", 1)
	err := planErr(startertest.Build(t, u))
	if err == nil || !strings.Contains(err.Error(), "no runtime realm") {
		t.Fatalf("err = %v, want a refusal that says there is no runtime realm", err)
	}
}

func TestALeafWithNoDevContainerIsRefusedByName(t *testing.T) {
	t.Parallel()
	f := startertest.Build(t, startertest.Umbrella)
	if err := os.RemoveAll(filepath.Join(f.Umbrella, "repos", "web", ".devcontainer")); err != nil {
		t.Fatal(err)
	}
	err := planErr(f)
	if err == nil || !strings.Contains(err.Error(), "repos/web") || !strings.Contains(err.Error(), "dev container") {
		t.Fatalf("err = %v, want a refusal naming repos/web and its dev container", err)
	}

	g := startertest.Build(t, startertest.Umbrella)
	startertest.Write(t, filepath.Join(g.Umbrella, "repos", "api", ".devcontainer", "devcontainer.json"), `{"name": "api", "build": {}}`)
	if err := planErr(g); err == nil || !strings.Contains(err.Error(), "repos/api") || !strings.Contains(err.Error(), "image") {
		t.Fatalf("err = %v, want a refusal naming repos/api and its missing image", err)
	}
}

// API_URL is wired from the consumed leaf named api; a web leaf that consumes none, or one of another name, is a
// refusal that names the setting (a renamed API never becomes a wrong address).
func TestAnUnknownConsumedLeafIsRefusedByItsSetting(t *testing.T) {
	t.Parallel()
	none := strings.Replace(startertest.Umbrella, "    consumes:\n      - repos/api\n", "", 1)
	renamed := strings.ReplaceAll(startertest.Umbrella, "repos/api", "repos/backend")
	for name, u := range map[string]string{"none": none, "renamed": renamed} {
		f := startertest.Build(t, u)
		if name == "renamed" {
			if err := os.Rename(filepath.Join(f.Umbrella, "repos", "api"), filepath.Join(f.Umbrella, "repos", "backend")); err != nil {
				t.Fatal(err)
			}
		}
		err := planErr(f)
		if err == nil || !strings.Contains(err.Error(), "API_URL") || !strings.Contains(err.Error(), "repos/web") {
			t.Errorf("%s: err = %v, want a refusal naming repos/web's API_URL", name, err)
		}
	}
	// Two consumed leaves of one name leave API_URL ambiguous.
	twice := strings.Replace(startertest.Umbrella, "      - repos/api\n", "      - repos/api\n      - services/api\n", 1) +
		"  services/api:\n    kind: leaf\n    owner: example-studio\n    visibility: private\n    realm: helheim-go\n    realm_version: 0.2.0\n"
	f := startertest.Build(t, twice)
	startertest.Repo(t, filepath.Join(f.Umbrella, "services", "api"), map[string]string{
		".devcontainer/devcontainer.json": `{"image": "` + startertest.APIImage + `"}`})
	if err := planErr(f); err == nil || !strings.Contains(err.Error(), "API_URL") || !strings.Contains(err.Error(), "services/api") {
		t.Errorf("twice: err = %v, want a refusal naming API_URL and both leaves", err)
	}
}

// What Gungnir's Model.Check refuses comes back as Plan's error: here a runtime realm with no compose version.
func TestACheckRefusalIsPlansError(t *testing.T) {
	t.Parallel()
	f := startertest.Build(t, startertest.Umbrella)
	pack := filepath.Join(f.Store, "niflheim-local", "pack.yaml")
	b, err := os.ReadFile(pack)
	if err != nil {
		t.Fatal(err)
	}
	startertest.Write(t, pack, strings.Replace(string(b), "compose_version: \"2.40.3\"\n", "", 1))
	err = planErr(f)
	if err == nil || !strings.Contains(err.Error(), "compose version") {
		t.Fatalf("err = %v, want Check's refusal of the compose version", err)
	}
}

// The realms are the store's, at the versions the umbrella pins.
func TestARealmAtAnotherVersionIsRefused(t *testing.T) {
	t.Parallel()
	u := strings.Replace(startertest.Umbrella, "realm: midgard-react\n    realm_version: 0.2.0", "realm: midgard-react\n    realm_version: 0.1.0", 1)
	err := planErr(startertest.Build(t, u))
	if err == nil || !strings.Contains(err.Error(), "midgard-react") || !strings.Contains(err.Error(), "0.1.0") {
		t.Fatalf("err = %v, want a refusal of midgard-react 0.1.0", err)
	}
}

// A root template may not write into a leaf: a leaf's files come from its own realm.
func TestARootTemplateIntoALeafIsRefused(t *testing.T) {
	t.Parallel()
	f := startertest.Build(t, startertest.Umbrella)
	startertest.Write(t, filepath.Join(f.Store, "niflheim-local", "templates", "starter", "repos", "api", "x.tmpl"), "x\n")
	err := planErr(f)
	if err == nil || !strings.Contains(err.Error(), "repos/api/x") {
		t.Fatalf("err = %v, want a refusal of repos/api/x", err)
	}
}

// A model built by hand from packs in memory, for the cases no fixture file holds.
func TestAUILeafWithNoPortIsRefused(t *testing.T) {
	t.Parallel()
	f := startertest.Build(t, startertest.Umbrella)
	p, err := Load(f.Umbrella, &realm.Store{Dir: f.Store, Kind: "realm"})
	if err != nil {
		t.Fatal(err)
	}
	web := p.Realms["midgard-react"]
	settings := map[string]schema.PackSetting{}
	for k, v := range web.Pack.Settings {
		if k != "PORT" {
			settings[k] = v
		}
	}
	web.Pack.Settings = settings
	if _, err := p.Model(); err == nil || !strings.Contains(err.Error(), "repos/web") || !strings.Contains(err.Error(), "PORT") {
		t.Fatalf("err = %v, want a refusal naming repos/web's PORT", err)
	}
}

// The umbrella's .gitignore is merged by lines, never written whole or replaced: the product's own lines stay, in
// its order, and the plan's lines it lacks are appended once each.
func TestTheGitignoreIsMergedByLinesInEveryMode(t *testing.T) {
	t.Parallel()
	for _, replace := range []bool{false, true} {
		for name, c := range map[string]struct{ have, want string }{
			"the product's own lines":    {".factory/\n", ".factory/\n.env\n.data/\n"},
			"no final newline":           {".factory/", ".factory/\n.env\n.data/\n"},
			"one of the lines already":   {".data/\n.factory/\n", ".data/\n.factory/\n.env\n"},
			"a line with trailing space": {".env  \n", ".env  \n.data/\n"},
			"CRLF line endings":          {".factory/\r\nbuild/\r\n", ".factory/\r\nbuild/\r\n.env\r\n.data/\r\n"},
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				f := startertest.Build(t, startertest.Umbrella)
				startertest.Write(t, filepath.Join(f.Umbrella, ".gitignore"), c.have)
				startertest.Git(t, f.Umbrella, "add", ".gitignore")
				startertest.Git(t, f.Umbrella, "commit", "-q", "-m", "a .gitignore")
				res, err := write(t, f, plan(t, f), Options{Replace: replace})
				if err != nil {
					t.Fatal(err)
				}
				if got := actions(res)[".gitignore"]; got != Merged {
					t.Errorf("action = %s, want merged", got)
				}
				if got := tree(t, f.Umbrella)[".gitignore"]; got != c.want {
					t.Errorf(".gitignore = %q, want %q", got, c.want)
				}
				// A second run has nothing to add.
				res, err = write(t, f, plan(t, f), Options{Replace: replace})
				if err != nil {
					t.Fatal(err)
				}
				if got := actions(res)[".gitignore"]; got != Kept {
					t.Errorf("second run: %s, want kept", got)
				}
				if got := tree(t, f.Umbrella)[".gitignore"]; got != c.want {
					t.Errorf("second run: .gitignore = %q, want %q", got, c.want)
				}
			})
		}
	}
}

func TestAMergedGitignoreCountsItsLinesAndADryRunWritesNothing(t *testing.T) {
	t.Parallel()
	f := startertest.Build(t, startertest.Umbrella)
	startertest.Write(t, filepath.Join(f.Umbrella, ".gitignore"), ".factory/\n")
	res, err := write(t, f, plan(t, f), Options{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res {
		if r.Path == ".gitignore" && (r.Action != WouldMerge || r.Added != 2) {
			t.Errorf("dry run: %s +%d, want would merge +2", r.Action, r.Added)
		}
	}
	if got := tree(t, f.Umbrella)[".gitignore"]; got != ".factory/\n" {
		t.Errorf("a dry run changed .gitignore: %q", got)
	}
}

// With no .gitignore the plan's file is written as it renders.
func TestAMissingGitignoreIsCreated(t *testing.T) {
	t.Parallel()
	f := startertest.Build(t, startertest.Umbrella)
	files := plan(t, f)
	res, err := write(t, f, files, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if actions(res)[".gitignore"] != Wrote {
		t.Errorf("action = %s, want wrote", actions(res)[".gitignore"])
	}
	for _, file := range files {
		if file.Path == ".gitignore" && tree(t, f.Umbrella)[".gitignore"] != string(file.Data) {
			t.Error(".gitignore is not the rendered file")
		}
	}
}

// A leaf that consumes no leaf of a realm with a standalone block gets the starter files of that shape; a leaf of
// the same realm that consumes a leaf gets the files of the realm's own leaf.
func TestAStandaloneLeafGetsTheStarterFilesOfItsShape(t *testing.T) {
	t.Parallel()
	u := `root: true
owner: example-studio
visibility: private
graph: software
graph_version: 0.1.0
runtime: niflheim-local
runtime_version: 0.2.0
children:
  repos/solo:
    kind: leaf
    owner: example-studio
    visibility: private
    realm: helheim-go
    realm_version: 0.2.0
  repos/app:
    kind: leaf
    owner: example-studio
    visibility: private
    realm: helheim-go
    realm_version: 0.2.0
    consumes:
      - repos/solo
`
	f := startertest.Build(t, u)
	for _, d := range []string{"solo", "app"} {
		startertest.Repo(t, filepath.Join(f.Umbrella, "repos", d), map[string]string{
			".devcontainer/devcontainer.json": startertest.DevContainer(d, startertest.APIImage)})
	}
	realmDir := filepath.Join(f.Store, "helheim-go")
	pack := filepath.Join(realmDir, "pack.yaml")
	b, err := os.ReadFile(pack)
	if err != nil {
		t.Fatal(err)
	}
	const block = `  standalone:
    template: templates/solo
    needs: [s3]
    settings:
      S3_ENDPOINT:
        need: s3
        format: http://{host}:{port}
    make:
      lint: solo-lint
      test: solo-test
`
	body := strings.Replace(string(b), "  make:\n", block+"  make:\n", 1)
	if body == string(b) {
		t.Fatal("the fixture pack has no leaf.make to put the block before")
	}
	startertest.Write(t, pack, body)
	startertest.Write(t, filepath.Join(realmDir, "templates", "solo", "README.md"), "# solo\n")
	startertest.Write(t, filepath.Join(realmDir, "templates", "solo", "Containerfile"), "FROM scratch AS solo-image\n")

	m := model(t, f)
	var solo, app gstarter.Leaf
	for _, l := range m.Leaves {
		switch l.Dir {
		case "repos/solo":
			solo = l
		case "repos/app":
			app = l
		}
	}
	if !slices.Equal(solo.Needs, []string{"s3"}) {
		t.Errorf("solo.Needs = %q, want only the standalone block's s3", solo.Needs)
	}
	var names []string
	for _, s := range solo.Settings {
		names = append(names, s.Name)
	}
	if !slices.Equal(names, []string{"S3_ENDPOINT"}) {
		t.Errorf("solo settings = %q, want only S3_ENDPOINT", names)
	}
	if solo.Lint != "solo-lint" || solo.Test != "solo-test" {
		t.Errorf("solo make = %q, %q; want the block's", solo.Lint, solo.Test)
	}
	if !slices.Equal(app.Needs, []string{"postgres", "s3"}) || len(app.Settings) != 7 || app.Test != "go test -race ./..." {
		t.Errorf("app = %+v, want today's shape", app)
	}

	got := map[string]string{}
	for _, file := range plan(t, f) {
		got[file.Path] = string(file.Data)
	}
	if c := got["repos/solo/Containerfile"]; c != "FROM scratch AS solo-image\n" {
		t.Errorf("solo Containerfile = %q, want the standalone template's", c)
	}
	if c := got["repos/app/Containerfile"]; !strings.Contains(c, "/out/api") {
		t.Errorf("app Containerfile = %q, want the API template's", c)
	}
}
