package engine

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// The example of the change changes-across-repositories: a company with a shop, a project of its own with an API and the website that
// consumes it, and a site that consumes nothing.
const (
	shop    = "products/shop"
	shopAPI = "products/shop/repos/api"
	shopWeb = "products/shop/repos/web"
	site    = "products/site"
)

// aCompany is a run of nodes on the example.
func aCompany(t *testing.T, nodes, script string, realms []realmFiles) *run.Run {
	t.Helper()
	return startRealms(t, realmsSetup{nodes: nodes, script: script, realms: realms, sandbox: &sandboxfake.Sandbox{}, below: shop,
		leaves:    map[string]string{shopAPI: "helheim-go", shopWeb: "midgard-react", site: "midgard-react"},
		consumes:  map[string][]string{shopWeb: {"repos/api"}},
		leafFiles: map[string]map[string]string{shopAPI: {"openapi.yaml": recordedContract}}})
}

func TestLayersOfATree(t *testing.T) {
	t.Parallel()
	r := aCompany(t, planScratch+readyParts, planScript(scripted(t, planInParts(partOf(shopAPI)))), contractRealms("true"))
	layers, _, refusal, err := planLeaves(r, schema.Node{ID: "ready"})
	if want := []string{shopAPI, shopWeb, site}; err != nil || refusal != "" || !slices.Equal(layers, want) {
		t.Errorf("planLeaves() = %q, %q, %v; want the whole tree, %q, and no repos/api", layers, refusal, err, want)
	}
	if owner, err := contractLeaf(r, nil); err != nil || owner != shopAPI {
		t.Errorf("contractLeaf() = %q, %v; want %s", owner, err, shopAPI)
	}
}

func TestTheContractOfASibling(t *testing.T) {
	t.Parallel()
	node := func(id, repo string) string {
		return "  - { id: " + id + ", kind: loop, repo: " + repo + ", role: implementer, prompt: p.md, attempts: 1, checks: [contract], input: [api_contract, rejection], output: ygg.implement/v1 }\n"
	}
	script := "steps:\n" + act("web", "cp .ygg-inputs/api_contract/openapi.yaml seen.yaml", implemented) + act("site", "test ! -e .ygg-inputs && echo ok > ok.txt", implemented)
	r := aCompany(t, node("web", shopWeb)+node("site", site), script, contractRealms("true"))
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
	}
	if p := promptOf(t, r, "web-1"); !strings.Contains(p, shopAPI) || !strings.Contains(p, ".ygg-inputs/api_contract/openapi.yaml") {
		t.Errorf("the shop's website is not given the contract of the shop's API:\n%s", p)
	}
	if p := promptOf(t, r, "site-1"); strings.Contains(p, ".ygg-inputs/api_contract") {
		t.Errorf("the site is given a contract, and it consumes nothing:\n%s", p)
	}
}

// A part may need any other part of the plan, across the shop and the company, both ways. The merge meets such a need, or what is live.
// consumes, for which the landed commit is enough, holds inside the shop alone.
func TestANeedAcrossUmbrellas(t *testing.T) {
	t.Parallel()
	r := aCompany(t, planScratch+readyParts, planScript(scripted(t, planInParts(partOf(shopAPI)))), contractRealms("true"))
	for name, c := range map[string]struct {
		part  string
		need  schema.Need
		waits bool
	}{
		"the site needs the shop's API":           {site, needs(shopAPI, "openapi.yaml"), true},
		"the shop's API needs the site":           {shopAPI, needs(site, "a.txt"), true},
		"the site needs the shop's API live":      {site, needsLive(shopAPI), true},
		"the shop's API needs the site live":      {shopAPI, needsLive(site), true},
		"the shop's website needs the shop's API": {shopWeb, needs(shopAPI), false},
	} {
		if got := waitsForMerge(r.Setup.Consumes, c.part, c.need); got != c.waits {
			t.Errorf("%s: waitsForMerge() = %v, want %v", name, got, c.waits)
		}
	}
	down := []schema.Part{partOf(site, needs(shopAPI, "openapi.yaml")), partOf(shopWeb, needs(shopAPI)), partOf(shopAPI)}
	if got, want := order(orderParts(r.Setup.Consumes, down)), []string{shopAPI, shopWeb, site}; !slices.Equal(got, want) {
		t.Errorf("down: the order is %q, want %q", got, want)
	}
	if got, want := order(orderParts(r.Setup.Consumes, []schema.Part{partOf(shopAPI, needs(site, "a.txt")), partOf(site)})), []string{site, shopAPI}; !slices.Equal(got, want) {
		t.Errorf("up: the order is %q, want %q", got, want)
	}
}

// The commands for a repository that is not checked out go to the umbrella that lists it. When the shop is not there either, it comes first.
func TestAPartOfAProjectBelowThatIsNotCheckedOut(t *testing.T) {
	t.Parallel()
	r := aCompany(t, planScratch+readyParts, planScript(scripted(t, planInParts(partOf(shopAPI)))), contractRealms("true"))
	inShop := filepath.Join(r.Project, shop)
	update := func(dir, child string) string {
		return "git -C " + shell.Line(dir) + " submodule update --init -- " + child
	}
	// first is the command of the line for the shop's API, "" for no line. It is run as a person would.
	first := func() string {
		t.Helper()
		waits, err := checkOutFirst(r, shopAPI)
		if err != nil || len(waits) > 1 {
			t.Fatalf("checkOutFirst() = %+v, %v", waits, err)
		}
		if len(waits) == 0 {
			return ""
		}
		_, command, _ := strings.Cut(waits[0].Do, "run: ")
		if out, err := exec.Command("sh", "-c", command).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", command, err, out)
		}
		return command
	}
	if got := first(); got != "" {
		t.Errorf("a leaf that is checked out has the command %s", got)
	}
	gitOut(t, inShop, "submodule", "deinit", "-q", "-f", "--", "repos/api")
	if got, want := first(), update(inShop, "repos/api"); got != want {
		t.Errorf("the command is %s, want %s", got, want)
	}
	gitOut(t, inShop, "submodule", "deinit", "-q", "-f", "--all")
	gitOut(t, r.Project, "submodule", "deinit", "-q", "-f", "--", shop)
	if got, want := first(), update(r.Project, shop)+" && "+update(inShop, "repos/api"); got != want {
		t.Errorf("the command is %s, want %s", got, want)
	}
	if got := first(); got != "" {
		t.Errorf("after its command there is one more, %s", got)
	}

	at, err := pinOfPart(bg, r, shopAPI)
	if want := gitOut(t, inShop, "rev-parse", "HEAD:repos/api"); err != nil || at.Commit != want {
		t.Errorf("the pin of the shop's API is %+v, %v; want %s", at, err, want)
	}
	if err := os.RemoveAll(at.GitDir); err != nil {
		t.Fatal(err)
	}
	if _, err := pinOfPart(bg, r, shopAPI); err == nil || !strings.HasSuffix(err.Error(), "Run: "+update(inShop, "repos/api")) {
		t.Errorf("pinOfPart() = %v, want the command for the shop", err)
	}
}
