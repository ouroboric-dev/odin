package runcopy

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/shell"
	"github.com/ouroboric-dev/odin/internal/tree"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// company is the example of the change changes-across-repositories, in a company with every repository checked out: the shop, a project
// of its own with two leaves, and the site, a leaf.
func company(t *testing.T) string {
	t.Helper()
	leaf := treetest.Node{Owner: "example-studio", Visibility: gungnir.VisibilityPrivate, Leaf: true}
	web := leaf
	web.Consumes = []string{"repos/api"}
	dir := treetest.Build(t, treetest.Node{Owner: "example-studio", Visibility: gungnir.VisibilityPrivate, Children: map[string]treetest.Node{
		"products/shop": {Owner: "example-studio", Visibility: gungnir.VisibilityPrivate, Children: map[string]treetest.Node{"repos/api": leaf, "repos/web": web}},
		"products/site": leaf,
	}})
	run(t, dir, "submodule", "update", "-q", "--init", "--recursive")
	return dir
}

// nested is Make of a project that lists projects, and the folder of its copy.
func nested(t *testing.T, project string) (c *Copy, dir string) {
	t.Helper()
	work := t.TempDir()
	c, _, err := Make(t.Context(), Spec{Work: work, Run: runID, Project: project, Nested: true})
	if err != nil {
		t.Fatal(err)
	}
	return c, filepath.Join(Root(work, runID), c.Name)
}

// notNested fails the test unless Make refuses project with words, and makes no folder.
func notNested(t *testing.T, project string, words ...string) {
	t.Helper()
	work := t.TempDir()
	_, _, err := Make(t.Context(), Spec{Work: work, Run: runID, Project: project, Nested: true})
	refused(t, err, words...)
	if _, err := os.Lstat(Root(work, runID)); err == nil {
		t.Error("a refused copy left its folder")
	}
}

func TestMakeNested(t *testing.T) {
	home(t)
	t.Run("the example", func(t *testing.T) {
		dir := moved(t, company(t), "Example Studio 100% real")
		shop := filepath.Join(dir, "products", "shop")
		// The shop pins a commit of its API that is not the last one.
		api := filepath.Join(shop, "repos", "api")
		run(t, api, "checkout", "-q", "main")
		pin := commit(t, api, "one.txt", "1\n")
		run(t, shop, "checkout", "-q", "main")
		run(t, shop, "add", "--", "repos/api")
		run(t, shop, "commit", "-q", "-m", "the API")
		start := run(t, shop, "rev-parse", "HEAD")
		run(t, dir, "add", "--", "products/shop")
		run(t, dir, "commit", "-q", "-m", "the shop")
		commit(t, api, "two.txt", "2\n")

		before := digest(t, dir)
		c, copied := nested(t, dir)
		if digest(t, dir) != before {
			t.Error("the operator's repositories changed")
		}
		whole(t, c, copied)
		git := filepath.Join(dir, ".git", "modules", "products")
		type repository struct {
			kind                          schema.ChildKind
			umbrella, name, start, gitDir string
		}
		got := map[string]repository{}
		for path, l := range note(t, filepath.Dir(copied)).Leaves {
			got[path] = repository{l.Kind, l.Umbrella, l.Name, l.Start, l.GitDir}
		}
		want := map[string]repository{
			"products/shop":           {schema.ChildUmbrella, "", "products/shop", start, filepath.Join(git, "shop")},
			"products/shop/repos/api": {"", "products/shop", "repos/api", pin, filepath.Join(git, "shop", "modules", "repos", "api")},
			"products/shop/repos/web": {"", "products/shop", "repos/web", run(t, filepath.Join(shop, "repos", "web"), "rev-parse", "HEAD"), filepath.Join(git, "shop", "modules", "repos", "web")},
			"products/site":           {"", "", "products/site", run(t, filepath.Join(dir, "products", "site"), "rev-parse", "HEAD"), filepath.Join(git, "site")},
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("copy.json has\n%v\nwant\n%v", got, want)
		}
		for path, in := range map[string]string{"products/shop": "products/shop/.git", "products/shop/repos/api": "products/shop/.git/modules/repos/api", "products/site": ".git/modules/products/site"} {
			if at, err := c.GitDirIn(copied, path); err != nil || at != filepath.Join(copied, in) {
				t.Errorf("GitDirIn(%s) = %s, %v; want %s", path, at, err, in)
			}
		}
		if _, err := os.Lstat(filepath.Join(copied, ".git", "modules", "products", "shop")); err == nil {
			t.Error("the shop has a second git folder in that of the company")
		}
		if work, err := holdsWork(t.Context(), filepath.Dir(copied), c); work || err != nil {
			t.Errorf("a new copy holds work: %v, %v", work, err)
		}
	})
	t.Run("no path of the operator", func(t *testing.T) {
		dir := moved(t, company(t), "a%20b c")
		shop := filepath.Join(dir, "products", "shop")
		for repo, name := range map[string]string{"": "company", "products/shop": "shop", "products/shop/repos/api": "api", "products/shop/repos/web": "web", "products/site": "site"} {
			run(t, filepath.Join(dir, repo), "config", "remote.origin.url", "https://host.example/"+name+".git")
		}
		for _, name := range []string{"api", "web"} {
			run(t, shop, "config", "-f", ".gitmodules", "submodule.repos/"+name+".url", "../"+name+".git")
		}
		run(t, shop, "commit", "-q", "-a", "-m", "addresses")
		for _, name := range []string{"shop", "site"} {
			run(t, dir, "config", "-f", ".gitmodules", "submodule.products/"+name+".url", "../"+name+".git")
		}
		run(t, dir, "commit", "-q", "-a", "-m", "addresses")
		c, copied := nested(t, dir)
		whole(t, c, copied)
		if found := holding(t, copied, dir, filepath.Dir(dir), "a%2520b"); len(found) > 0 {
			t.Errorf("%q hold a path of the operator", found)
		}
		inShop := filepath.Join(copied, "products", "shop")
		if url := run(t, inShop, "config", "submodule.repos/api.url"); url != "https://host.example/api.git" { // against the shop's origin
			t.Errorf("the address of the shop's API is %q", url)
		}
		if url := run(t, inShop, "config", "remote.origin.url"); url != "https://host.example/shop.git" {
			t.Errorf("the origin of the shop is %q", url)
		}
	})
	t.Run("one more level", func(t *testing.T) {
		dir := treetest.Build(t, treetest.Deep())
		run(t, dir, "submodule", "update", "-q", "--init", "--recursive")
		c, copied := nested(t, dir)
		whole(t, c, copied)
		const backend = "projects/gallery/services/backend"
		if l := c.Leaves[backend+"/repos/api"]; len(c.Leaves) != 3 || l.Umbrella != backend || c.Leaves[backend].Umbrella != "projects/gallery" {
			t.Errorf("copy.json has %+v", c.Leaves)
		}
		if at, err := c.GitDirIn(copied, backend+"/repos/api"); err != nil || at != filepath.Join(copied, backend, ".git", "modules", "repos", "api") {
			t.Errorf("the git folder of the leaf is %s, %v", at, err)
		}
	})
	t.Run("a leaf that is not checked out is cloned, a project is not", func(t *testing.T) {
		dir := company(t)
		run(t, filepath.Join(dir, "products", "shop"), "submodule", "deinit", "-q", "-f", "repos/web")
		remove(t, filepath.Join(dir, ".git", "modules", "products", "shop", "modules", "repos", "web"))
		c, copied := nested(t, dir)
		whole(t, c, copied)
		if l := c.Leaves["products/shop/repos/web"]; l.GitDir != "" {
			t.Errorf("the leaf that is not checked out is %+v", l)
		}
		run(t, dir, "submodule", "deinit", "-q", "-f", "products/shop")
		remove(t, filepath.Join(dir, ".git", "modules", "products", "shop"))
		// Nobody can say which repositories it lists before it is there.
		notNested(t, dir, "products/shop", "not checked out", "run "+shell.Line("git", "-C", dir, "submodule", "update", "--init", "--", "products/shop"))
	})
	t.Run("a leaf below that is not checked out, beside a project with no origin", func(t *testing.T) {
		dir := company(t)
		shop := filepath.Join(dir, "products", "shop")
		remote := run(t, shop, "config", "-f", ".gitmodules", "submodule.repos/web.url")
		run(t, shop, "submodule", "deinit", "-q", "-f", "repos/web")
		remove(t, filepath.Join(dir, ".git", "modules", "products", "shop", "modules", "repos", "web"))
		run(t, shop, "config", "-f", ".gitmodules", "submodule.repos/web.url", "../beside.git")
		run(t, shop, "commit", "-q", "-a", "-m", "an address")
		run(t, shop, "remote", "remove", "origin")
		run(t, dir, "add", "--", "products/shop")
		run(t, dir, "commit", "-q", "-m", "the shop")
		if err := os.Symlink(remote, filepath.Join(dir, "products", "beside.git")); err != nil {
			t.Fatal(err)
		}
		c, copied := nested(t, dir)
		whole(t, c, copied)
		if l := c.Leaves["products/shop/repos/web"]; l.GitDir != "" {
			t.Errorf("the leaf that is not checked out is %+v", l)
		}
	})
	t.Run("a pin that a repository below lacks", func(t *testing.T) {
		dir := company(t)
		shop := filepath.Join(dir, "products", "shop")
		run(t, shop, "update-index", "--cacheinfo", "160000,"+strings.Repeat("1", 40)+",repos/api")
		run(t, shop, "commit", "-q", "-m", "a pin of nowhere")
		run(t, dir, "add", "--", "products/shop")
		run(t, dir, "commit", "-q", "-m", "the shop")
		notNested(t, dir, "products/shop/repos/api", strings.Repeat("1", 40), "run "+shell.Line("git", "-C", filepath.Join(shop, "repos", "api"), "fetch"))
	})
	t.Run("a pin with no umbrella.yaml", func(t *testing.T) {
		dir := company(t)
		shop := filepath.Join(dir, "products", "shop")
		run(t, shop, "rm", "-q", schema.UmbrellaFile)
		run(t, shop, "commit", "-q", "-m", "no project any more")
		run(t, dir, "add", "--", "products/shop")
		run(t, dir, "commit", "-q", "-m", "the shop")
		notNested(t, dir, "products/shop", schema.UmbrellaFile)
	})
}

// What stands in a repository of the project below is refused as in the project itself.
func TestMakeNestedRefusesAHostileName(t *testing.T) {
	home(t)
	module := func(name, path string) string {
		return fmt.Sprintf("[submodule %q]\n\tpath = %s\n\turl = https://host.example/x.git\n", name, path)
	}
	// hostile is the company whose shop has body in file at its pin.
	hostile := func(t *testing.T, file, body string) string {
		t.Helper()
		dir := company(t)
		commit(t, filepath.Join(dir, "products", "shop"), file, body)
		run(t, dir, "add", "--", "products/shop")
		run(t, dir, "commit", "-q", "-m", "the shop")
		return dir
	}
	for _, name := range []string{"../../x", "a/../b", ".git", "a/.Git", "-x"} {
		t.Run("a submodule named "+name, func(t *testing.T) {
			notNested(t, hostile(t, ".gitmodules", module(name, "repos/api")), "products/shop", fmt.Sprintf("%q", name))
		})
	}
	t.Run("one name inside another", func(t *testing.T) {
		notNested(t, hostile(t, ".gitmodules", module("x", "repos/api")+module("x/hooks", "repos/web")), "products/shop", `"x/hooks"`, `"x"`)
	})
	t.Run("two names for one path", func(t *testing.T) {
		notNested(t, hostile(t, ".gitmodules", module("x", "repos/api")+module("y", "repos/api")), "products/shop", `"x"`, `"y"`, "repos/api")
	})
	t.Run("a command in .gitmodules", func(t *testing.T) {
		notNested(t, hostile(t, ".gitmodules", module("repos/api", "repos/api")+"\tupdate = !touch mark\n"), "products/shop/repos/api", "update", "a command")
	})
	t.Run("a submodule with no address", func(t *testing.T) {
		notNested(t, hostile(t, ".gitmodules", "[submodule \"repos/api\"]\n\tpath = repos/api\n"), "products/shop/repos/api", "no address")
	})
	t.Run("a child outside its project", func(t *testing.T) {
		b, err := os.ReadFile(filepath.Join(company(t), "products", "shop", schema.UmbrellaFile))
		if err != nil {
			t.Fatal(err)
		}
		notNested(t, hostile(t, schema.UmbrellaFile, strings.ReplaceAll(string(b), "repos/api", "../x")), "../x")
	})
	t.Run("a link in place of a git folder", func(t *testing.T) {
		dir := company(t)
		folder := filepath.Join(dir, ".git", "modules", "products", "shop", "modules", "repos")
		if err := os.Rename(folder, folder+".moved"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(folder+".moved", folder); err != nil {
			t.Fatal(err)
		}
		notNested(t, dir, "products/shop/repos/api", folder)
	})
}

// namesakes is a company that has a leaf repos/api, and whose shop has one too. Each of the two umbrellas has a submodule of that name.
func namesakes(t *testing.T) string {
	t.Helper()
	leaf := treetest.Node{Owner: "example-studio", Visibility: gungnir.VisibilityPrivate, Leaf: true}
	dir := treetest.Build(t, treetest.Node{Owner: "example-studio", Visibility: gungnir.VisibilityPrivate, Children: map[string]treetest.Node{
		"products/shop": {Owner: "example-studio", Visibility: gungnir.VisibilityPrivate, Children: map[string]treetest.Node{"repos/api": leaf}},
		"repos/api":     leaf,
	}})
	run(t, dir, "submodule", "update", "-q", "--init", "--recursive")
	return dir
}

// The address of a leaf is what its own umbrella says of it at the pin, and a relative one is from the origin of that umbrella.
func TestTheAddressOfALeafOfAProjectBelow(t *testing.T) {
	home(t)
	dir := namesakes(t)
	shop := filepath.Join(dir, "products", "shop")
	run(t, dir, "config", "remote.origin.url", "https://host.example/studio/company.git")
	run(t, shop, "config", "remote.origin.url", "https://other.example/shops/shop.git")
	run(t, dir, "config", "-f", ".gitmodules", "submodule.repos/api.url", "../api.git")
	run(t, shop, "config", "-f", ".gitmodules", "submodule.repos/api.url", "../api.git")
	run(t, shop, "commit", "-q", "-a", "-m", "an address")
	run(t, dir, "commit", "-q", "-a", "-m", "addresses")
	c, copied := nested(t, dir)
	run(t, shop, "config", "-f", ".gitmodules", "submodule.repos/api.url", "../later.git") // the company does not pin it
	run(t, shop, "commit", "-q", "-a", "-m", "another address")
	for path, want := range map[string]string{"repos/api": "https://host.example/studio/api.git", "products/shop/repos/api": "https://other.example/shops/api.git"} {
		if got, err := c.LeafAddress(t.Context(), path); err != nil || got != want {
			t.Errorf("LeafAddress(%s) = %q, %v; want %s", path, got, err, want)
		}
		if got, err := c.AddressIn(t.Context(), copied, path); err != nil || got != want {
			t.Errorf("AddressIn(%s) = %q, %v; want %s", path, got, err, want)
		}
	}
	run(t, shop, "config", "remote.origin.url", "https://s3cr3t@other.example/shops/shop.git")
	_, err := c.LeafAddress(t.Context(), "products/shop/repos/api")
	refused(t, err, "the origin of products/shop")
	if strings.Contains(err.Error(), "s3cr3t") {
		t.Errorf("the refusal repeats a secret: %v", err)
	}
	run(t, shop, "remote", "remove", "origin")
	if got, err := c.LeafAddress(t.Context(), "products/shop/repos/api"); err != nil || got != filepath.Join(dir, "products", "api.git") {
		t.Errorf("with no origin the address is %q, %v", got, err) // as git resolves it, from the folder of the shop
	}
}

// The pin of a leaf is the one of its own umbrella in the run's copy, and its repository the one of that umbrella in the operator's project.
func TestThePinOfALeafOfAProjectBelow(t *testing.T) {
	home(t)
	dir := namesakes(t)
	shop := filepath.Join(dir, "products", "shop")
	ofShop := commit(t, filepath.Join(shop, "repos", "api"), "shop.txt", "1\n")
	run(t, shop, "add", "--", "repos/api")
	run(t, shop, "commit", "-q", "-m", "the API")
	run(t, dir, "add", "--", "products/shop")
	run(t, dir, "commit", "-q", "-m", "the shop")
	c, copied := nested(t, dir)
	pinOfLeaf := func(path string) Pin {
		t.Helper()
		nodes, err := tree.Resolve(t.Context(), copied, path)
		if err != nil {
			t.Fatal(err)
		}
		pin, err := PinOf(t.Context(), nodes[:len(nodes)-1], dir, path)
		if err != nil {
			t.Fatal(err)
		}
		return pin
	}
	for path, commit := range map[string]string{"repos/api": c.Leaves["repos/api"].Start, "products/shop/repos/api": ofShop} {
		if pin := pinOfLeaf(path); pin.Commit != commit || pin.GitDir != c.Leaves[path].GitDir || pin.Out != nil {
			t.Errorf("the pin of %s is %+v, want %s in %s", path, pin, commit, c.Leaves[path].GitDir)
		}
	}
	// What is not checked out any more is named with the umbrella that lists it, the outer one first.
	run(t, shop, "submodule", "deinit", "-q", "-f", "repos/api")
	remove(t, c.Leaves["products/shop/repos/api"].GitDir)
	if pin := pinOfLeaf("products/shop/repos/api"); pin.GitDir != "" || !slices.Equal(pin.Out, []string{"-C", shop, "submodule", "update", "--init", "--", "repos/api"}) {
		t.Errorf("the pin of a leaf that is not checked out is %+v", pin)
	}
	run(t, dir, "submodule", "deinit", "-q", "-f", "products/shop")
	remove(t, c.Leaves["products/shop"].GitDir)
	if pin := pinOfLeaf("products/shop/repos/api"); pin.GitDir != "" || !slices.Equal(pin.Out, []string{"-C", dir, "submodule", "update", "--init", "--", "products/shop"}) {
		t.Errorf("the pin of a leaf whose project is not checked out is %+v", pin)
	}
}

// The notes name a repository below by its path from the project, and say where its new pin goes.
func TestNotesOfANestedProject(t *testing.T) {
	home(t)
	dir := company(t)
	shop := filepath.Join(dir, "products", "shop")
	api := filepath.Join(shop, "repos", "api")
	run(t, api, "checkout", "-q", "-b", "wip")
	commit(t, api, "one.txt", "1\n")
	put(t, filepath.Join(shop, "mine.txt"), "mine\n")
	_, notes, err := Make(t.Context(), Spec{Work: t.TempDir(), Run: runID, Project: dir, Nested: true})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"products/shop: 2 files not committed: the run does not have them",
		"products/shop/repos/api: you are on wip, with 1 commit that the run does not have: to have it, commit the new pin of repos/api in products/shop and that of products/shop in the project, and start from that commit",
	}
	if !slices.Equal(notes, want) {
		t.Errorf("the notes are\n%s\nwant\n%s", strings.Join(notes, "\n"), strings.Join(want, "\n"))
	}

	// Files behind a link in place of the shop are not of the project.
	if err := os.Rename(shop, shop+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(shop+".moved", shop); err != nil {
		t.Fatal(err)
	}
	src, err := openSource(t.Context(), dir, "", true)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range src.leaves {
		if strings.HasPrefix(l.path, "products/shop") && l.inWorkTree() {
			t.Errorf("%s is taken for checked out", l.path)
		}
	}
}

// What a person did in a repository below keeps the copy, and an unfinished copy of a project below is no work.
func TestWorkInANestedCopy(t *testing.T) {
	home(t)
	dir := company(t)
	for name, change := range map[string]func(t *testing.T, copied string){
		"a file in the project below": func(t *testing.T, copied string) { put(t, filepath.Join(copied, "products/shop/mine.txt"), "mine\n") },
		"a file in a leaf below": func(t *testing.T, copied string) {
			put(t, filepath.Join(copied, "products/shop/repos/api/mine.txt"), "mine\n")
		},
		"a commit in a leaf below": func(t *testing.T, copied string) {
			commit(t, filepath.Join(copied, "products/shop/repos/api"), "mine.txt", "mine\n")
		},
		"a repository in a leaf below": func(t *testing.T, copied string) {
			run(t, filepath.Join(copied, "products/shop/repos/api"), "init", "-q", "inner")
		},
		"a repository of the project below that is gone": func(t *testing.T, copied string) {
			remove(t, filepath.Join(copied, "products/shop/.git/modules/repos/api"))
		},
		"a stash in the project below": func(t *testing.T, copied string) {
			shop := filepath.Join(copied, "products/shop")
			put(t, filepath.Join(shop, "mine.txt"), "mine\n")
			run(t, shop, "stash", "push", "-q", "-u")
		},
		"a commit on no branch in the project below": func(t *testing.T, copied string) {
			shop := filepath.Join(copied, "products/shop")
			run(t, shop, "checkout", "-q", "--detach")
			commit(t, shop, "mine.txt", "mine\n")
		},
		"a link in place of its .git": func(t *testing.T, copied string) {
			own := filepath.Join(copied, "products/shop/.git")
			away := filepath.Join(t.TempDir(), "git")
			if err := os.Rename(own, away); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(away, own); err != nil {
				t.Fatal(err)
			}
		},
		"a file in place of its .git": func(t *testing.T, copied string) {
			own := filepath.Join(copied, "products/shop/.git")
			away := filepath.Join(t.TempDir(), "git")
			if err := os.Rename(own, away); err != nil {
				t.Fatal(err)
			}
			put(t, own, "gitdir: "+away+"\n")
		},
		"the project below is gone": func(t *testing.T, copied string) { remove(t, filepath.Join(copied, "products/shop/.git")) },
	} {
		t.Run(name, func(t *testing.T) {
			c, copied := nested(t, dir)
			change(t, copied)
			if work, _ := holdsWork(t.Context(), filepath.Dir(copied), c); !work {
				t.Error("it is not seen")
			}
		})
	}
	t.Run("an unfinished copy", func(t *testing.T) {
		c, copied := nested(t, dir)
		root := filepath.Dir(copied)
		unfinished(t, root)
		for _, step := range []struct {
			name string
			do   func()
		}{
			{"whole", func() {}},
			{"without the last leaf", func() {
				remove(t, filepath.Join(copied, "products/site"))
				remove(t, filepath.Join(copied, ".git/modules/products/site"))
			}},
			{"without the leaves below", func() {
				remove(t, filepath.Join(copied, "products/shop/.git/modules"))
				empty(t, filepath.Join(copied, "products/shop/repos/api"))
				empty(t, filepath.Join(copied, "products/shop/repos/web"))
			}},
			{"without the project below", func() { empty(t, filepath.Join(copied, "products/shop")) }},
		} {
			step.do()
			if work, err := holdsWork(t.Context(), root, nil); work || err != nil {
				t.Errorf("%s: holdsWork() = %v, %v", step.name, work, err)
			}
		}
		put(t, filepath.Join(copied, "products/shop/mine.txt"), "mine\n")
		if work, _ := holdsWork(t.Context(), root, nil); !work {
			t.Error("a file of a person where the project below was to go is not seen")
		}
		_ = c
	})
}
