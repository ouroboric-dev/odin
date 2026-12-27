package delivery

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// The company and its shop, a project of its own, each have a leaf repos/api, and so each a submodule of that name.
const (
	theShop = "products/shop"
	shopAPI = "products/shop/repos/api"
	ownAPI  = "repos/api"
)

// beginNested is a run of the company. The leaves of the shop that out names are not checked out.
func beginNested(t *testing.T, out ...string) result {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("YGG_HOME", filepath.Join(home, "ygg"))
	leaf := treetest.Node{Owner: "example-studio", Visibility: gungnir.VisibilityPrivate, Leaf: true}
	base := t.TempDir()
	dir := filepath.Join(base, "studio")
	if err := os.Rename(treetest.Build(t, treetest.Node{Owner: "example-studio", Visibility: gungnir.VisibilityPrivate, Children: map[string]treetest.Node{
		theShop: {Owner: "example-studio", Visibility: gungnir.VisibilityPrivate, Children: map[string]treetest.Node{ownAPI: leaf, "repos/web": leaf}},
		ownAPI:  leaf,
	}}), dir); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "submodule", "update", "-q", "--init", "--recursive")
	for _, l := range out {
		gitIn(t, filepath.Join(dir, theShop), "submodule", "deinit", "-q", "-f", "--", l)
		if err := os.RemoveAll(inShop(filepath.Join(dir, ".git"), l)); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := runcopy.Make(t.Context(), runcopy.Spec{Work: filepath.Join(base, "work"), Run: runID, Project: dir, Nested: true}); err != nil {
		t.Fatal(err)
	}
	return opened(t, base)
}

// inShop is the git folder of the shop's leaf l in the operator's project, whose git folder is own.
func inShop(own, l string) string {
	return filepath.Join(own, "modules", theShop, "modules", l)
}

// movesTo commits in the shop's copy that its leaf l is at what landed there, as a pointer node does.
func (r result) movesTo(t *testing.T, l string) string {
	t.Helper()
	in := filepath.Join(r.place.Dir, theShop)
	gitIn(t, in, "add", "--", l)
	gitIn(t, in, "commit", "-q", "-m", "move "+l)
	return gitIn(t, in, "rev-parse", "HEAD")
}

// A leaf of the shop is delivered into the operator's repository of it. The shop's moved pointer stays in the copy, and has no entry.
func TestDeliverFromAProjectBelow(t *testing.T) {
	r := beginNested(t, "repos/web")
	own := filepath.Join(r.project, ".git")
	before := refs(t, filepath.Join(own, "modules", theShop))
	api, web := r.land(t, shopAPI, "one.txt"), r.land(t, theShop+"/repos/web", "two.txt")
	r.movesTo(t, ownAPI)
	d := r.deliver(t)
	wantStates(t, d, shopAPI+" delivered, "+theShop+"/repos/web kept")
	e, kept := of(t, d, shopAPI), of(t, d, theShop+"/repos/web")
	same(t, "the git folder", e.GitDir, inShop(own, ownAPI))
	same(t, "the branch", at(t, e.GitDir), api)
	same(t, "the refs of the shop", refs(t, filepath.Join(own, "modules", theShop)), before)
	same(t, "the git folder of the one that is not checked out", kept.GitDir, filepath.Join(r.place.Dir, theShop, ".git", "modules", "repos", "web"))
	same(t, "its commit", kept.Landed, web)
	same(t, "its address", kept.Address, gitIn(t, filepath.Join(r.project, theShop), "config", "--file", ".gitmodules", "submodule.repos/web.url"))
	records(t, r.runDir)
	if _, err := OpenPush(t.Context(), r.place, r.state, r.runDir); err != nil {
		t.Errorf("the push does not know its folders: %v", err)
	}
}

// Two umbrellas can each have a submodule of one name, and each is delivered, pushed and checked as the repository that it is.
func TestOneNameInTwoUmbrellas(t *testing.T) {
	r := beginNested(t)
	own := filepath.Join(r.project, ".git")
	company, below := r.land(t, ownAPI, "company.txt"), r.land(t, shopAPI, "shop.txt")
	r.movesTo(t, ownAPI)
	d := r.deliver(t)
	wantStates(t, d, shopAPI+" delivered, "+ownAPI+" delivered")
	same(t, "the branch of the company's", at(t, filepath.Join(own, "modules", ownAPI)), company)
	same(t, "the branch of the shop's", at(t, inShop(own, ownAPI)), below)
	if err := CheckCopy(t.Context(), r.place); err != nil {
		t.Fatalf("a whole copy: %v", err)
	}
	for path, commit := range map[string]string{ownAPI: company, shopAPI: below} {
		gitDir, err := r.place.Copy.GitDirIn(r.place.Dir, path)
		if err != nil {
			t.Fatal(err)
		}
		object := filepath.Join(gitDir, "objects", commit[:2], commit[2:])
		if err := os.Rename(object, object+".away"); err != nil {
			t.Fatal(err)
		}
		if err := CheckCopy(t.Context(), r.place); err == nil {
			t.Errorf("a copy whose %s lacks its commit passes", path)
		}
		if err := os.Rename(object+".away", object); err != nil {
			t.Fatal(err)
		}
	}
	shopDir := filepath.Join(r.place.Dir, theShop, ".git")
	head := gitIn(t, filepath.Join(r.place.Dir, theShop), "rev-parse", "HEAD")
	if err := os.Remove(filepath.Join(shopDir, "objects", head[:2], head[2:])); err != nil {
		t.Fatal(err)
	}
	if err := CheckCopy(t.Context(), r.place); err == nil {
		t.Error("a copy whose shop lacks its moved pointer passes")
	}
}

// A part of the shop is delivered by its path from the company.
func TestDeliverAPartOfAProjectBelow(t *testing.T) {
	r := beginNested(t)
	landed := r.land(t, shopAPI, "one.txt")
	r.land(t, ownAPI, "other.txt")
	d, told := r.part(t, shopAPI)
	wantStates(t, d, shopAPI+" delivered")
	if len(told) != 1 || of(t, d, shopAPI).Landed != landed {
		t.Errorf("it told of %q, and landed %+v", told, d.Repositories)
	}
	same(t, "the kind", string(of(t, d, shopAPI).Kind), string(schema.ChildLeaf))
}
