package routing

import (
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
)

const fixture = "../../testdata/routing/project"

func packs() map[string]*schema.Pack {
	return map[string]*schema.Pack{
		"helheim-go":     {Name: "helheim-go", Services: map[string]schema.PackService{"postgres": {}}, Needs: []string{"s3"}},
		"midgard-react":  {Name: "midgard-react"},
		"niflheim-local": {Name: "niflheim-local", Services: map[string]schema.PackService{"s3": {}}, Provides: map[string]string{"s3": "s3"}},
	}
}

func find(es []Edge, from, kind, to string) *Edge {
	for i, e := range es {
		if e.From == from && e.Kind == kind && e.To == to {
			return &es[i]
		}
	}
	return nil
}

func TestWiringReadsManifestsLockfilesContractsAndImports(t *testing.T) {
	res, err := Wiring(fixture, packs())
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []struct{ from, kind, to, tag, source string }{
		{"web", "consumes", "api", Extracted, "umbrella.yaml"},
		{"web", "uses-realm", "realm:midgard-react@0.2.0", Extracted, "umbrella.yaml"},
		{"api", "uses-realm", "realm:helheim-go@0.2.0", Extracted, "umbrella.yaml"},
		{"api", "needs", "service:postgres", Extracted, "realm:helheim-go/pack.yaml"},
		{"api", "requires", "go:github.com/go-chi/chi/v5", Extracted, "api/go.mod"},
		{"api", "pins", "go:github.com/go-chi/chi/v5@v5.2.3", Extracted, "api/go.sum"},
		{"worker", "requires", "api", Extracted, "worker/go.mod"},
		{"worker", "imports", "api", Extracted, "worker/cmd/worker/main.go"},
		{"web", "requires", "npm:react", Extracted, "web/package.json"},
		{"web", "pins", "npm:react@19.3.0", Extracted, "web/package-lock.json"},
		{"api", "holds", "contract:api/internal/api.openapi.yaml", Extracted, "api/internal/api.openapi.yaml"},
		{"contract:web/contracts/api.openapi.yaml", "copies", "contract:api/internal/api.openapi.yaml", Extracted, "web/contracts/api.openapi.yaml"},
		{"contract:worker/internal/api.openapi.yaml", "copies", "contract:api/internal/api.openapi.yaml", Inferred, "worker/internal/api.openapi.yaml"},
		{"worker", "mentions", "web", Inferred, "worker/README.md"},
	} {
		e := find(res.Edges, w.from, w.kind, w.to)
		if e == nil {
			t.Errorf("no edge %s -%s-> %s", w.from, w.kind, w.to)
			continue
		}
		if e.Tag != w.tag || e.Source != w.source {
			t.Errorf("edge %s -%s-> %s is %s from %s, want %s from %s", w.from, w.kind, w.to, e.Tag, e.Source, w.tag, w.source)
		}
	}
	if find(res.Edges, "api", "requires", "go:github.com/jackc/pgx/v5") != nil {
		t.Error("an indirect requirement is a direct edge")
	}
}

func TestEveryEdgeIsTaggedExtractedOrInferred(t *testing.T) {
	res, err := Wiring(fixture, packs())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range res.Edges {
		if e.Tag != Extracted && e.Tag != Inferred || e.From == "" || e.To == "" || e.Kind == "" || e.Source == "" {
			t.Errorf("bad edge %+v", e)
		}
	}
	x, i := Counts(res.Edges)
	if x == 0 || i == 0 || x+i != len(res.Edges) {
		t.Errorf("counts %d extracted, %d inferred of %d", x, i, len(res.Edges))
	}
}

func TestWiringIsTheSameBytesEveryTime(t *testing.T) {
	var first []byte
	for range 3 {
		res, err := Wiring(fixture, packs())
		if err != nil {
			t.Fatal(err)
		}
		b := Block(res.Edges)
		if first == nil {
			first = b
		} else if string(b) != string(first) {
			t.Fatal("two runs gave two blocks")
		}
	}
	if !strings.HasPrefix(string(first), BeginMarker+"\n") || !strings.HasSuffix(string(first), EndMarker+"\n") {
		t.Errorf("block does not sit between the markers:\n%s", first)
	}
}

// Review focus: leaf files are written by an agent. A link must not lead the generator out of the leaf,
// and a name must not be able to break the table or the markers.
func TestWiringIgnoresSymlinksHugeFilesAndNamesThatBreakTheTable(t *testing.T) {
	dir := t.TempDir()
	copyTree(t, fixture, dir)
	outside := filepath.Join(t.TempDir(), "secret.openapi.yaml")
	os.WriteFile(outside, []byte("openapi: 3.0.3\ninfo: {title: secret}\n"), 0o644)
	if err := os.Symlink(outside, filepath.Join(dir, "api/internal/leak.openapi.yaml")); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "web/package.json"), []byte(`{"dependencies":{"a|b":"1.0.0","x\n`+EndMarker+`":"1.0.0","ok":"1.0.0"}}`), 0o644)
	os.WriteFile(filepath.Join(dir, "worker/big.go"), []byte("package big\n"+strings.Repeat("// pad\n", 200000)), 0o644)
	// Over 1 MiB, and it would give the edge worker -requires-> api if it were read.
	os.WriteFile(filepath.Join(dir, "worker/go.mod"), []byte("module example.test/worker\n\nrequire example.test/api v0.0.0\n"+strings.Repeat("// pad\n", 200000)), 0o644)
	res, err := Wiring(dir, packs())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range res.Edges {
		if strings.Contains(e.To+e.From+e.Source, "leak") || strings.ContainsAny(e.To, "|\n") {
			t.Errorf("edge %+v came from a link or a bad name", e)
		}
	}
	if find(res.Edges, "web", "requires", "npm:ok") == nil {
		t.Error("a good dependency was dropped with the bad ones")
	}
	if find(res.Edges, "worker", "requires", "api") != nil {
		t.Error("a go.mod over the size limit gave an edge")
	}
	over := false
	for _, k := range res.Skipped {
		if strings.HasPrefix(k, "worker/go.mod: over ") {
			over = true
		}
	}
	if !over {
		t.Errorf("skipped = %v; want worker/go.mod reported as over the limit", res.Skipped)
	}
	if len(res.Skipped) < 3 {
		t.Errorf("skipped = %v; want the link, the two names and the big file reported", res.Skipped)
	}
}

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(to, rel), 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(to, rel), b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The block of the fixture is pinned byte by byte. A change of the generator that moves a row shows here.
// Run `go test ./internal/routing -run Golden -update` to write it again, and read the diff.
func TestTheFixtureBlockMatchesItsGoldenFile(t *testing.T) {
	res, err := Wiring(fixture, packs())
	if err != nil {
		t.Fatal(err)
	}
	golden := "../../testdata/routing/wiring.golden.md"
	got := Block(res.Edges)
	if *update {
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil || string(want) != string(got) {
		t.Errorf("the block differs from %s (%v):\n%s", golden, err, got)
	}
}

var update = flag.Bool("update", false, "write the golden files again")

// A leaf's realm is its own pin and nothing else: the top of the umbrella pins a graph, which is no realm.
func TestTheWiringIndexTakesALeafsRealmFromItsOwnPinOnly(t *testing.T) {
	u, err := schema.LoadUmbrella(fixture)
	if err != nil || u.Graph != "software" || u.GraphVersion != "0.1.0" {
		t.Fatalf("the fixture's umbrella = %+v, %v; want it pinned to graph software 0.1.0", u, err)
	}
	if c := u.Children["web"]; c.Realm != "midgard-react" || c.RealmVersion != "0.2.0" {
		t.Fatalf("web pins %q %q; the fixture pins it to midgard-react 0.2.0", c.Realm, c.RealmVersion)
	}
	res, err := Wiring(fixture, packs())
	if err != nil {
		t.Fatal(err)
	}
	if find(res.Edges, "web", "uses-realm", "realm:midgard-react@0.2.0") == nil {
		t.Error("web has no uses-realm edge from its own pin")
	}
	// The golden files hold the same bytes as before the graph pin: TestTheFixtureBlockMatchesItsGoldenFile
	// and TestTheImpactIndexIsTheSameBytesEveryTimeAndRoundTrips.
	dir := filepath.Join(t.TempDir(), "p")
	if err := os.CopyFS(dir, os.DirFS(fixture)); err != nil {
		t.Fatal(err)
	}
	v, err := schema.LoadUmbrella(dir)
	if err != nil {
		t.Fatal(err)
	}
	c := v.Children["web"]
	c.Realm, c.RealmVersion = "", ""
	v.Children["web"] = c
	if err := v.Save(dir); err != nil {
		t.Fatal(err)
	}
	res, err = Wiring(dir, packs())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range res.Edges {
		if e.From == "web" && (e.Kind == "uses-realm" || e.Kind == "needs") {
			t.Errorf("web pins no realm, and has the edge %+v", e)
		}
	}
}

// A leaf's needs edges go to the services its sandbox starts: the runtime realm's provider of each need of the
// leaf's realm, by the provider's name, and the services the realm's pack still names itself.
func TestWiringNeedsEdges(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "p")
	if err := os.CopyFS(dir, os.DirFS(fixture)); err != nil {
		t.Fatal(err)
	}
	ps := map[string]*schema.Pack{
		"helheim-go":    {Name: "helheim-go", Needs: []string{"postgres", "s3"}},
		"midgard-react": {Name: "midgard-react"},
		"niflheim-local": {Name: "niflheim-local", Services: map[string]schema.PackService{"postgres": {}, "s3": {}, "mail": {}},
			Provides: map[string]string{"postgres": "postgres", "s3": "s3"}},
	}
	res, err := Wiring(dir, ps)
	if err != nil {
		t.Fatal(err)
	}
	for _, to := range []string{"service:postgres", "service:s3"} {
		e := find(res.Edges, "api", "needs", to)
		if e == nil || e.Tag != Extracted || e.Source != "realm:helheim-go/pack.yaml" {
			t.Errorf("api -needs-> %s is %+v; want it extracted from realm:helheim-go/pack.yaml", to, e)
		}
	}
	for _, e := range res.Edges {
		if e.Kind == "needs" && (e.From == "web" || e.To == "service:mail") {
			t.Errorf("the edge %+v is no service a sandbox of the leaf starts", e)
		}
	}
	// With no runtime realm to provide them, the needs give no edge, and the wiring says what it left out.
	u, err := schema.LoadUmbrella(dir)
	if err != nil {
		t.Fatal(err)
	}
	u.Runtime, u.RuntimeVersion = "", ""
	if err := u.Save(dir); err != nil {
		t.Fatal(err)
	}
	if res, err = Wiring(dir, ps); err != nil {
		t.Fatal(err)
	}
	if e := find(res.Edges, "api", "needs", "service:s3"); e != nil {
		t.Errorf("a need with no provider has the edge %+v", e)
	}
	if !slices.ContainsFunc(res.Skipped, func(s string) bool { return strings.Contains(s, "the realm helheim-go needs postgres") }) {
		t.Errorf("skipped = %v; want the need with no provider reported", res.Skipped)
	}
}

// An older pack that names its own service and has a need no runtime realm provides still gets the edge to its
// own service; the unmet need is reported.
func TestWiringNeedsEdgesKeepAnOwnServiceWhenANeedIsUnmet(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "p")
	if err := os.CopyFS(dir, os.DirFS(fixture)); err != nil {
		t.Fatal(err)
	}
	ps := map[string]*schema.Pack{
		"helheim-go":     {Name: "helheim-go", Needs: []string{"s3"}, Services: map[string]schema.PackService{"postgres": {}}},
		"midgard-react":  {Name: "midgard-react"},
		"niflheim-local": {Name: "niflheim-local"},
	}
	res, err := Wiring(dir, ps)
	if err != nil {
		t.Fatal(err)
	}
	if e := find(res.Edges, "api", "needs", "service:postgres"); e == nil || e.Source != "realm:helheim-go/pack.yaml" {
		t.Errorf("api -needs-> service:postgres is %+v; want the pack's own service", e)
	}
	if !slices.ContainsFunc(res.Skipped, func(s string) bool { return strings.Contains(s, "the realm helheim-go needs s3") }) {
		t.Errorf("skipped = %v; want the unmet need reported", res.Skipped)
	}
}

// The leaves of a project below have their edges too, by their paths from the root, and their services from the runtime realm of their own.
func TestWiringOfATree(t *testing.T) {
	dir := t.TempDir()
	for p, body := range map[string]string{
		"umbrella.yaml": "root: true\nowner: acme\nvisibility: private\nruntime: cloud\nruntime_version: 0.1.0\nchildren:\n" +
			"  products/shop: { kind: umbrella, owner: acme, visibility: private }\n  products/away: { kind: umbrella, owner: acme, visibility: private }\n" +
			"  products/site: { kind: leaf, owner: acme, visibility: private, realm: helheim-go, realm_version: 0.2.0 }\n",
		"products/shop/umbrella.yaml": "owner: acme\nvisibility: private\nruntime: local\nruntime_version: 0.1.0\nchildren:\n" +
			"  repos/api: { kind: leaf, owner: acme, visibility: private, realm: helheim-go, realm_version: 0.2.0 }\n" +
			"  repos/web: { kind: leaf, owner: acme, visibility: private, consumes: [repos/api] }\n",
		"products/shop/repos/api/go.mod": "module example.org/api\n",
		"products/site/go.mod":           "module example.org/site\nrequire example.org/api v0.1.0\n",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, p), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res, err := Wiring(dir, map[string]*schema.Pack{
		"helheim-go": {Name: "helheim-go", Needs: []string{"postgres"}},
		"local":      {Name: "local", Services: map[string]schema.PackService{"pg-local": {}}, Provides: map[string]string{"postgres": "pg-local"}},
		"cloud":      {Name: "cloud", Services: map[string]schema.PackService{"pg-cloud": {}}, Provides: map[string]string{"postgres": "pg-cloud"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	const api, web, site, file = "products/shop/repos/api", "products/shop/repos/web", "products/site", "products/shop/umbrella.yaml"
	if want := []string{api, web, site}; !slices.Equal(res.Leaves, want) || len(res.Skipped) > 0 {
		t.Errorf("leaves = %q, skipped %q; want %q", res.Leaves, res.Skipped, want)
	}
	for _, w := range [][4]string{{web, "consumes", api, file}, {api, "uses-realm", "realm:helheim-go@0.2.0", file}, {api, "needs", "service:pg-local", "realm:helheim-go/pack.yaml"},
		{site, "needs", "service:pg-cloud", "realm:helheim-go/pack.yaml"}, {site, "requires", api, "products/site/go.mod"}} {
		if e := find(res.Edges, w[0], w[1], w[2]); e == nil || e.Source != w[3] {
			t.Errorf("%s -%s-> %s is %+v, want it from %s", w[0], w[1], w[2], e, w[3])
		}
	}
	if e := find(res.Edges, api, "needs", "service:pg-cloud"); e != nil {
		t.Errorf("the shop's API has a service of the company: %+v", e)
	}
}

// The indexes of a public umbrella are read by everybody, so they name no private repository, and nothing of a project below that is
// private, or that can't be read, so that nobody knows.
func TestTheIndexesOfAPublicUmbrellaNameNothingPrivate(t *testing.T) {
	t.Parallel()
	umbrella := func(visibility string, children ...string) string {
		s := "owner: example-studio\nvisibility: " + visibility + "\n"
		if len(children) > 0 {
			s += "children:\n"
		}
		for _, c := range children {
			f := strings.Fields(c) // path kind visibility [consumes]
			s += "  " + f[0] + ": {kind: " + f[1] + ", owner: example-studio, visibility: " + f[2]
			if f[1] == "leaf" {
				s += ", realm: helheim-go, realm_version: 0.1.0"
			}
			if len(f) > 3 {
				s += ", consumes: [" + f[3] + "]"
			}
			s += "}\n"
		}
		return s
	}
	contract := func(title string) string { return "openapi: 3.0.3\ninfo: {title: " + title + "}\n" }
	files := func(visibility string) map[string]string {
		return map[string]string{
			"umbrella.yaml": "root: true\n" + umbrella(visibility, "repos/site leaf public repos/core", "repos/core leaf private",
				"products/open umbrella public", "products/shop umbrella public", "products/lab umbrella private", "products/gone umbrella public", "products/broken umbrella public"),
			"repos/site/go.mod":                       "module example.test/site\n\nrequire (\n\texample.test/core v0.0.0\n\texample.test/shopmod v0.0.0\n\texample.test/seen v0.0.0\n)\n",
			"repos/site/go.sum":                       "example.test/core v0.0.0 h1:x\n",
			"repos/site/main.go":                      "package main\n\nimport _ \"example.test/core/x\"\n",
			"repos/site/package.json":                 `{"dependencies":{"@studio/lab-ui":"1.0.0","seen-ui":"1.0.0"}}`,
			"repos/site/README.md":                    "It reads repos/core and products/open/repos/secret.\n",
			"repos/core/go.mod":                       "module example.test/core\n",
			"repos/core/openapi.yaml":                 contract("core"),
			"products/open/umbrella.yaml":             umbrella("public", "repos/api leaf public", "repos/secret leaf private"),
			"products/open/repos/api/openapi.yaml":    contract("api"),
			"products/open/repos/secret/openapi.yaml": contract("secret"),
			"products/shop/umbrella.yaml":             umbrella("private", "repos/api leaf public"),
			"products/shop/repos/api/go.mod":          "module example.test/shopmod\n",
			"products/lab/umbrella.yaml":              umbrella("public", "repos/ui leaf public"),
			"products/lab/repos/ui/package.json":      `{"name":"@studio/lab-ui"}`,
			"products/broken/umbrella.yaml":           "visibility: [",
		}
	}
	names := []string{"core", "shop", "lab", "gone", "broken", "secret"}
	for _, visibility := range []string{"public", "private"} {
		dir := t.TempDir()
		for p, body := range files(visibility) {
			if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, p), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		res, err := Wiring(dir, packs())
		if err != nil {
			t.Fatal(err)
		}
		impact, err := ImpactOf(res).JSON()
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{"products/open/repos/api", "repos/site"}; visibility == "public" && !slices.Equal(res.Leaves, want) {
			t.Errorf("Leaves = %q, want %q", res.Leaves, want)
		}
		if find(res.Edges, "repos/site", "requires", "go:example.test/seen") == nil || find(res.Edges, "repos/site", "requires", "npm:seen-ui") == nil {
			t.Errorf("%s: a dependency that is not private was dropped", visibility)
		}
		for _, name := range names {
			said := strings.Contains(string(Block(res.Edges))+string(impact)+strings.Join(res.Skipped, "\n"), name)
			if visibility == "public" && said {
				t.Errorf("a public umbrella: %q is named in\n%s\n%s\n%q", name, Block(res.Edges), impact, res.Skipped)
			} else if visibility == "private" && !said && name != "gone" {
				t.Errorf("a private umbrella: %q is not named", name)
			}
		}
		if left := ImpactOf(res).LeftOut; (left != 0) != (visibility == "public") || visibility == "public" && left != 6 {
			t.Errorf("%s: LeftOut = %d", visibility, left)
		}
		if want := "6 private, or in a project below that can't be read: left out with no name"; visibility == "public" && !slices.Contains(res.Skipped, want) {
			t.Errorf("Skipped = %q, want %q", res.Skipped, want)
		}
	}
}
