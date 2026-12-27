package private

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// project writes files, the umbrella.yaml and the .gitmodules of a project, and its git folder with an origin.
func project(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "https://example.org/studio/company.git"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

func umbrella(visibility string, children string) string {
	return "root: true\nowner: studio\nvisibility: " + visibility + "\nchildren:\n" + children
}

const (
	children = "  repos/api: {kind: leaf, owner: studio, visibility: private}\n" +
		"  repos/ledger: {kind: leaf, owner: studio, visibility: private}\n" +
		"  repos/site: {kind: leaf, owner: studio, visibility: public}\n" +
		"  products/shop: {kind: umbrella, owner: studio, visibility: public}\n"
	modules = "[submodule \"repos/api\"]\n\tpath = repos/api\n\turl = https://example.org/studio/api.git\n" +
		"[submodule \"books\"]\n\tpath = repos/ledger\n\turl = git@example.org:Studio/Zephyr.git\n" +
		"[submodule \"repos/site\"]\n\tpath = repos/site\n\turl = ../site.git\n" +
		"[submodule \"products/shop\"]\n\tpath = products/shop\n\turl = ../shop.git\n"
)

func TestWhichPrivateRepositoriesATextNames(t *testing.T) {
	t.Parallel()
	shop := "owner: studio\nvisibility: private\nchildren:\n  repos/till: {kind: leaf, owner: studio, visibility: private}\n"
	n, err := Of(t.Context(), project(t, map[string]string{"umbrella.yaml": umbrella("public", children), ".gitmodules": modules,
		"products/shop/umbrella.yaml": shop, "products/shop/.gitmodules": "[submodule \"repos/till\"]\n\tpath = repos/till\n\turl = ../till.git\n"}))
	if err != nil {
		t.Fatal(err)
	}
	if !n.Public || !n.Any() {
		t.Fatalf("Of() = %+v, want a public project with private repositories", n)
	}
	// The project's own files show what it lists, and nothing of what that lists.
	if listed, others := n.Split([]string{"products/shop", "products/shop/repos/till", "repos/api"}); !slices.Equal(listed, []string{"products/shop", "repos/api"}) || !slices.Equal(others, []string{"products/shop/repos/till"}) {
		t.Errorf("Split() = %q, %q", listed, others)
	}
	for text, want := range map[string][]string{
		"The work is in repos/api.":                       {"repos/api"},
		"See `repos/api/main.go`":                         {"repos/api"},
		"(./repos/ledger)":                                {"repos/ledger"},
		"Zephyr keeps the books.":                         {"repos/ledger"}, // the name in its address, and the name of the submodule
		"github: studio/zephyr":                           {"repos/ledger"},
		"clone https://example.org/studio/api.git":        {"repos/api"},
		"products/shop/repos/till and repos/api":          {"products/shop", "products/shop/repos/till", "repos/api"},
		"The api answers with JSON; api is a word.":       nil,           // a word that every plan has names no repository
		"In Markdown repos\\/api and zeph\\yr":            {"repos/api"}, // an escaped sign is the sign, and a letter has no escape
		"the shop":                                        nil,
		"repos/apiary, myrepos/api, repos/api-gateway":    nil,
		"products/other/repos/api":                        nil, // a repository of another umbrella
		"zephyrs, a-zephyr, zephyr_1":                     nil,
		"repos/site, studio/site and the site are public": nil,
		"": nil,
	} {
		if got := n.In("a.md", []byte(text)); !slices.Equal(got, want) {
			t.Errorf("In(%q) = %q, want %q", text, got, want)
		}
	}
	// In JSON a line break is \n, which would hide the word after it.
	if got := n.In("plan.json", []byte(`{"tasks":[{"text":"First.\nZephyr is next.","layer":"repos/api"}]}`)); !slices.Equal(got, []string{"repos/api", "repos/ledger"}) {
		t.Errorf("In(plan.json) = %q", got)
	}
	if got := n.In("plan.json", []byte("{ Zephyr")); !slices.Equal(got, []string{"repos/ledger"}) {
		t.Errorf("In() of a file that is no JSON = %q", got)
	}
}

// A repository that has the bare name of a public one is meant only where its path or its owner stands with it.
func TestANameThatAPublicRepositoryHasToo(t *testing.T) {
	t.Parallel()
	n, err := Of(t.Context(), project(t, map[string]string{
		"umbrella.yaml": umbrella("public", "  repos/zephyr: {kind: leaf, owner: studio, visibility: public}\n  inner/zephyr: {kind: leaf, owner: other, visibility: private}\n"),
		".gitmodules":   "[submodule \"repos/zephyr\"]\n\tpath = repos/zephyr\n\turl = ../zephyr.git\n[submodule \"inner/zephyr\"]\n\tpath = inner/zephyr\n\turl = https://example.org/other/zephyr\n"}))
	if err != nil {
		t.Fatal(err)
	}
	if got := n.In("a.md", []byte("zephyr, studio/zephyr")); got != nil {
		t.Errorf("In() = %q for the public one", got)
	}
	if got := n.In("a.md", []byte("other/zephyr")); !slices.Equal(got, []string{"inner/zephyr"}) {
		t.Errorf("In() = %q, want the private one", got)
	}
}

func TestAProjectWithNothingPrivate(t *testing.T) {
	t.Parallel()
	n, err := Of(t.Context(), project(t, map[string]string{"umbrella.yaml": umbrella("public", "  repos/api: {kind: leaf, owner: studio, visibility: public}\n"), ".gitmodules": modules}))
	if err != nil || n.Any() || n.In("a.md", []byte("repos/api, studio/company")) != nil {
		t.Errorf("Of() = %+v, %v, want nothing private", n, err)
	}
	// A private project is itself one: its leaves may be public, and a text for one of them can name it.
	n, err = Of(t.Context(), project(t, map[string]string{"umbrella.yaml": umbrella("private", "  repos/site: {kind: leaf, owner: studio, visibility: public}\n"), ".gitmodules": modules}))
	if err != nil || n.Public || !slices.Equal(n.In("a.md", []byte("part of studio/company")), []string{"."}) {
		t.Errorf("Of() = %+v, %v, want the project itself", n, err)
	}
}

func TestAnUmbrellaBelowThatCannotBeReadIsPrivate(t *testing.T) {
	t.Parallel()
	for name, more := range map[string]map[string]string{"not checked out": {}, "broken": {"products/shop/umbrella.yaml": "visibility: ["}} {
		files := map[string]string{"umbrella.yaml": umbrella("public", children), ".gitmodules": modules}
		for k, v := range more {
			files[k] = v
		}
		n, err := Of(t.Context(), project(t, files))
		if err != nil || !slices.Equal(n.In("a.md", []byte("products/shop/repos/till")), []string{"products/shop"}) {
			t.Errorf("%s: %+v, %v", name, n, err)
		}
	}
}

// A name with a dot is the name of a folder or a site too, and an everyday name is a word. Each counts with its owner, or in a path of the project.
func TestANameThatIsMeantOnlyInAPath(t *testing.T) {
	t.Parallel()
	n, err := Of(t.Context(), project(t, map[string]string{
		"umbrella.yaml": umbrella("public", "  org/settings: {kind: leaf, owner: studio, visibility: private}\n  sites/acme.dev: {kind: leaf, owner: studio, visibility: private}\n"+
			"  api: {kind: leaf, owner: studio, visibility: private}\n  repos/web: {kind: leaf, owner: studio, visibility: private}\n  repos/zephyr: {kind: leaf, owner: studio, visibility: private}\n"),
		".gitmodules": "[submodule \"org/settings\"]\n\tpath = org/settings\n\turl = ../.github.git\n[submodule \"sites/acme.dev\"]\n\tpath = sites/acme.dev\n\turl = ../acme.dev.git\n" +
			"[submodule \"api\"]\n\tpath = api\n\turl = ../api.git\n[submodule \"repos/web\"]\n\tpath = repos/web\n\turl = ../web.git\n[submodule \"repos/zephyr\"]\n\tpath = repos/zephyr\n\turl = ../zephyr.git\n"}), "/home/someone/Checkout")
	if err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string][]string{
		"CI is in .github/workflows/ci.yml, see .github.": nil,
		"Write to https://acme.dev/contact or acme.dev":   nil,
		"studio/.github":                   {"org/settings"},
		"see org/settings":                 {"org/settings"},
		"studio/acme.dev":                  {"sites/acme.dev"},
		"sites/acme.dev/index.html":        {"sites/acme.dev"},
		"The api answers.":                 nil,
		"api/main.go":                      {"api"},
		"/work/company/repos/web":          {"repos/web"},
		"company/repos/web/main.go":        {"repos/web"},
		"/home/someone/checkout/repos/web": {"repos/web"}, // the folder that the caller knows of
		"mycompany/repos/web":              nil,
		"other/repos/web":                  nil,
		"_zephyr_ and __more__":            {"repos/zephyr"},
		"__Zephyr__":                       {"repos/zephyr"},
		"_repos/web_":                      {"repos/web"},
		"a_zephyr, zephyr_1, _zephyr_1":    nil,
	} {
		if got := n.In("a.md", []byte(text)); !slices.Equal(got, want) {
			t.Errorf("In(%q) = %q, want %q", text, got, want)
		}
	}
}
