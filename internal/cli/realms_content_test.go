package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
	"github.com/ouroboric-dev/odin/internal/umbrellatest"
)

// The exit criterion of Phase 5b, with scripted agents: the real graph pack software (Voluspa) and the real
// realms midgard-react and helheim-go build a product from a brief, end to end, through Odin's real code: the
// graph and prompts of the graph pack, the templates and leaf recipes of the realms. Only three things are not
// the realms': the agents, which answer from a script; the check ladder's commands, which are replaced by
// plain ones because the ladder's tools live in the stack images (the ladder runs on a real engine, v0-H14
// and v0-H15); and the container engine, which stubEngine plays, because the graph draws each screen's prototype
// pages and the web realm photographs a task's screens in a sandbox only. The two commands that do it keep the
// names the realm gives them, and the stub engine's image holds a program for each (sandboxTools). The test needs
// voluspa and the realms beside odin, as they are in the yggdrasil umbrella; it skips without them.

// realRealm copies the realm repo at src into store/name, leaving out git, packages and build output, and
// swaps the ladder's scripts for commands any machine runs, but for the two that write files for Odin.
func realRealm(t *testing.T, store, name string) {
	t.Helper()
	dst := copyBesideOdin(t, store, name)
	pack := filepath.Join(dst, "pack.yaml")
	b, _ := os.ReadFile(pack)
	p, err := schema.LoadPack(dst)
	if err != nil {
		t.Fatalf("the realm %s does not load: %v", name, err)
	}
	// The commands that write files for Odin stay the realm's: no plain command draws a page or photographs a
	// screen, so the stub engine's image holds a program for each (sandboxTools).
	kept := map[string]bool{}
	if p.Leaf != nil {
		kept[p.Leaf.Captures], kept[p.Leaf.Renders] = true, true
	}
	plain := regexp.MustCompile(`(?m)^  ([a-z0-9-]+): \[/opt/ygg/checks/[a-z0-9-]+\.sh\]$`).ReplaceAllStringFunc(string(b), func(line string) string {
		check, command, _ := strings.Cut(line, ": ")
		switch {
		case kept[strings.TrimSpace(check)]:
			return line
		case command == "[/opt/ygg/checks/accept-e2e.sh]", command == "[/opt/ygg/checks/accept-api.sh]":
			return check + ": [test, -f, umbrella.yaml]"
		}
		return check + ": [test, -f, AGENTS.md]"
	})
	if plain == string(b) {
		t.Fatalf("%s: no check to replace", pack)
	}
	if err := os.WriteFile(pack, []byte(plain), 0o644); err != nil {
		t.Fatal(err)
	}
}

// copyBesideOdin copies the umbrella's leaf name into store/name, leaving out git, packages and build output, and
// returns the copy. It skips the test when the repo is not beside odin.
func copyBesideOdin(t *testing.T, store, name string) string {
	t.Helper()
	src, ok := umbrellatest.Leaf(name)
	if !ok {
		t.Skipf("%s is not beside odin; run this test in the yggdrasil umbrella", name)
	}
	src, err := filepath.EvalSymlinks(src) // beside odin, the repo may be a link (a plan's reference workspace)
	if err != nil {
		t.Skipf("%s is not beside odin: %v", name, err)
	}
	dst := filepath.Join(store, name)
	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if d.Name() == ".git" { // a folder, or the file a submodule has: a copy is a plain folder
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() && (d.Name() == "node_modules" || d.Name() == "dist") {
			return filepath.SkipDir
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		info, _ := d.Info()
		return os.WriteFile(filepath.Join(dst, rel), b, info.Mode().Perm())
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

// leafReviewers are the answers of the three reviewers of task %03d's loop: ygg.review/v1 documents with no finding.
const leafReviewers = "  gallery-t%03[1]d-implement-spec-compliance:\n    - result: { status: ok, output: '{\"findings\": []}' }\n" +
	"  gallery-t%03[1]d-implement-simplicity:\n    - result: { status: ok, output: '{\"findings\": []}' }\n" +
	"  gallery-t%03[1]d-implement-quality:\n    - result: { status: ok, output: '{\"findings\": []}' }\n"

// The typed answers of the scripted stages (change typed-boundaries): each is the whole final answer of its session,
// a document of the contract its node declares, in a single-quoted YAML scalar (so it holds no apostrophe). The design asks one open question, which the design gate answers, and
// the spec cites the owner decision given there.
const (
	galleryDesign = `{"title": "Gallery", "slug": "gallery", "summary": "Families keep photo galleries.", "goals": "A family makes a gallery and sees it.", ` +
		`"non_goals": "No photo editing.", "success_criteria": "The home page lists the galleries.", "context": "A family shares photos.", ` +
		`"product_at_user_level": "A person makes a gallery, finds it on the home page and opens it.", "decisions": [], ` +
		`"open_questions": [{"id": "q1", "question": "May guests download photos?", "who_can_answer": "The owner"}]}`
	gallerySpec = `{"title": "Gallery", "slug": "gallery", "summary": "An API that stores galleries and a web app that shows them.", ` +
		`"architecture": "repos/api serves /api/galleries; repos/web calls it.", "interfaces": "GET and POST /api/galleries.", ` +
		`"data_model": "A gallery has an id and a name.", "acceptance_criteria": "A gallery made through the API is listed and shown.", ` +
		`"security": "Only the family writes.", "testing": "Unit tests in each leaf and an end-to-end test.", ` +
		`"decisions": [{"date": "2026-10-17", "decision": "Guests may download photos.", "reason": "The owner decided it.", "cites": ["guest-download"]}], ` +
		`"deviations": [], "leaves": {"runtime": {"realm": "niflheim-local", "realm_version": "NIFLHEIM_VERSION"}, "leaves": {` +
		`"repos/api": {"realm": "helheim-go", "realm_version": "HELHEIM_VERSION", "description": "The API of the gallery."}, ` +
		`"repos/web": {"realm": "midgard-react", "realm_version": "MIDGARD_VERSION", "description": "The web app of the gallery.", "consumes": ["repos/api"]}}}}`
	galleryUIDesign = `{"title": "Gallery", "slug": "gallery", "summary": "A family sees its galleries.", "screens": [` +
		`{"id": "home", "name": "Home", "address": "/", "purpose": "Lists the galleries.", "layout": "A grid under the navigation.", "sections": [{"name": "Galleries", "content": "One tile per gallery; an empty list says so."}], ` +
		`"base_components": ["navigation", "image"], "product_components": ["gallery-grid"], "prototype": "<main class=\"ds-page\" data-component=\"gallery-grid\"><a data-part=\"tile\" href=\"gallery.html\"><img class=\"ds-image\" src=\"placeholder.svg\" alt=\"Sample gallery\"/></a></main>"}, ` +
		`{"id": "gallery", "name": "Gallery", "address": "/galleries/1", "purpose": "Shows a gallery.", "layout": "The name above its photos.", "sections": [{"name": "Name", "content": "The name; an unknown gallery shows an error."}], ` +
		`"base_components": ["message"], "product_components": [], "prototype": "<main class=\"ds-page\"><h1>Sample gallery</h1><p class=\"ds-message\" data-variant=\"tint\" data-tone=\"warn\">Sample message</p></main>"}], ` +
		`"flows": [{"from": "home", "to": "gallery", "action": "Press a gallery."}], "components": [{"name": "gallery-grid", "purpose": "The galleries.", "parts": [` +
		`{"part": "root", "state": "base", "tokens": [{"property": "gap", "tokens": ["--space-2"]}], "layout": [{"property": "display", "value": "grid"}]}, ` +
		`{"part": "tile", "state": "hover", "tokens": [{"property": "box-shadow", "tokens": ["--shadow-card"]}], "layout": []}]}]}`
	// The same design as the three stages of the graph write it (changes ui-design-per-screen and ui-design-quality): the
	// outline, with a brief for each screen and the shell Odin writes around the prototypes, the recipes, and the answer
	// of each screen's session, which Odin joins into the design. A graph whose ui-design is one session reads
	// galleryUIDesign, and a graph with the three stages reads these.
	galleryUIOutline = `{"title": "Gallery", "slug": "gallery", "summary": "A family sees its galleries.", ` +
		`"shells": [{"name": "site", "header": "<nav class=\"ds-nav\" data-variant=\"left\"><a href=\"home.html\">Galleries</a></nav>"}], "screens": [` +
		`{"id": "home", "name": "Home", "address": "/", "purpose": "Lists the galleries.", "first_read": "The galleries of the family.", "primary_action": "Open a gallery", ` +
		`"density": "balanced", "shell": "site", "components": ["gallery-grid"]}, ` +
		`{"id": "gallery", "name": "Gallery", "address": "/galleries/1", "purpose": "Shows a gallery.", "first_read": "The name of the gallery.", "primary_action": "", ` +
		`"density": "spacious", "shell": "site", "components": []}], ` +
		`"flows": [{"from": "home", "to": "gallery", "action": "Press a gallery."}], "components": [{"name": "gallery-grid", "purpose": "The galleries."}]}`
	galleryUIRecipes = `{"components": [{"name": "gallery-grid", "purpose": "The galleries.", "parts": [` +
		`{"part": "root", "state": "base", "tokens": [{"property": "gap", "tokens": ["--space-2"]}], "layout": [{"property": "display", "value": "grid"}]}, ` +
		`{"part": "tile", "state": "hover", "tokens": [{"property": "box-shadow", "tokens": ["--shadow-card"]}], "layout": []}]}]}`
	galleryUIHome = `{"id": "home", "layout": "A grid under the navigation.", "sections": [{"name": "Galleries", "content": "One tile per gallery; an empty list says so."}], ` +
		`"base_components": ["navigation", "image"], "product_components": ["gallery-grid"], "prototype": "<main class=\"ds-page\" data-component=\"gallery-grid\"><a data-part=\"tile\" href=\"gallery.html\"><img class=\"ds-image\" src=\"placeholder.svg\" alt=\"Sample gallery\"/></a></main>"}`
	galleryUIGallery = `{"id": "gallery", "layout": "The name above its photos.", "sections": [{"name": "Name", "content": "The name; an unknown gallery shows an error."}], ` +
		`"base_components": ["message"], "product_components": [], "prototype": "<main class=\"ds-page\"><h1>Sample gallery</h1><p class=\"ds-message\" data-variant=\"tint\" data-tone=\"warn\">Sample message</p></main>"}`
	galleryContract = `openapi: 3.1.0\ninfo: { title: Gallery, version: 0.1.0 }\npaths:\n  /api/galleries: {}\n`
	galleryPlan     = `{"title": "Gallery", "slug": "gallery", "goal": "Galleries are stored, listed and shown.", "decisions": [], "risks": [], "tasks": [` +
		`{"id": "gallery-T001", "title": "The API stores galleries", "criteria": ["A gallery can be created.", "It is listed."], ` +
		`"named_test": "gallery_test.go TestCreateGallery", "layer": "repos/api", "size": "S", "depends_on": [], ` +
		`"text": "POST /api/galleries stores a gallery with a name; GET lists them.", "contract": "` + galleryContract + `"}, ` +
		`{"id": "gallery-T002", "title": "The web app lists them", "criteria": ["The home page lists galleries.", "An empty list says so."], ` +
		`"named_test": "e2e/galleries.spec.ts", "layer": "repos/web", "size": "M", "depends_on": ["gallery-T001"], ` +
		`"text": "The home page calls GET /api/galleries and lists each name.", "contract": "` + galleryContract + `"HOME_VIEW}, ` +
		`{"id": "gallery-T003", "title": "The web app shows a gallery", "criteria": ["A gallery page shows its name.", "An unknown gallery shows an error."], ` +
		`"named_test": "src/gallery.test.tsx", "layer": "repos/web", "size": "S", "depends_on": ["gallery-T002"], ` +
		`"text": "A gallery page shows the name of the gallery."GALLERY_VIEW}]}`
	galleryRetro = `{"went_well": [{"category": "automated-checks", "severity": "low", "text": "Each task passed its ladder first time.", ` +
		`"block": "implement", "evidence": ["task:gallery-T001"]}], "went_wrong": [], "suggestions": []}`
)

// The script says that it reads images: the two reviewers that declare screens are given the pictures of a task's
// views, and a session of an adapter that reads none does not start.
const realScript = `images: true
steps:
  design:
    - result: { status: ok, summary: wrote the design, usage: { in: 1000, out: 100, turns: 2 }, output: '` + galleryDesign + `' }
  spec:
    - result: { status: ok, summary: wrote the spec and named the leaves, usage: { in: 1000, out: 100, turns: 2 }, output: '` + gallerySpec + `' }
  conformance:
    - result: { status: ok, summary: the spec stays inside the design, usage: { in: 500, out: 50, turns: 1 }, output: '{"deviation": false}' }
  plan:
    - result: { status: ok, summary: wrote the plan, usage: { in: 1000, out: 100, turns: 2 }, output: '` + galleryPlan + `' }
  ui-design:
    - result: { status: ok, summary: designed the screens, usage: { in: 1000, out: 100, turns: 2 }, output: '` + galleryUIDesign + `' }
  ui-outline:
    - result: { status: ok, summary: outlined the screens, usage: { in: 1000, out: 100, turns: 2 }, output: '` + galleryUIOutline + `' }
  ui-recipes:
    - result: { status: ok, summary: wrote the recipes, usage: { in: 1000, out: 100, turns: 2 }, output: '` + galleryUIRecipes + `' }
  ui-screen-home:
    - result: { status: ok, summary: designed the home, usage: { in: 1000, out: 100, turns: 2 }, output: '` + galleryUIHome + `' }
  ui-screen-gallery:
    - result: { status: ok, summary: designed the gallery, usage: { in: 1000, out: 100, turns: 2 }, output: '` + galleryUIGallery + `' }
  reuse-review:
    - result: { status: ok, summary: nothing to remove, usage: { in: 500, out: 50, turns: 1 }, output: '{"verdict": "Nothing to remove.", "items": []}' }
  gallery-t001-implement:
    - actions: [ { write: { path: api.txt, content: "done\n" } } ]
      result: { status: ok, summary: built the API's galleries, usage: { in: 2000, out: 200, turns: 4 }, output: '{"summary": "done"}' }
  gallery-t002-implement:
    - actions: [ { write: { path: web.txt, content: "done\n" } } ]
      result: { status: ok, summary: built the page, usage: { in: 2000, out: 200, turns: 4 }, output: '{"summary": "done"}' }
  gallery-t003-implement:
    - actions: [ { write: { path: gallery.txt, content: "done\n" } } ]
      result: { status: ok, summary: built the gallery page, usage: { in: 2000, out: 200, turns: 4 }, output: '{"summary": "done"}' }
  retro:
    - result: { status: ok, summary: looked back, usage: { in: 1000, out: 100, turns: 2 }, output: '` + galleryRetro + `' }
`

// declareUI makes the copy of the web realm in dir declare that its leaf has a user interface, when it does not
// yet: the UI design stage runs for such a realm only (spec §4.2).
func declareUI(t *testing.T, dir string) {
	t.Helper()
	p, err := schema.LoadPack(dir)
	if err != nil {
		t.Fatal(err)
	}
	if p.Leaf.UI {
		return
	}
	path := filepath.Join(dir, "pack.yaml")
	b, _ := os.ReadFile(path)
	changed := strings.Replace(string(b), "\nleaf:\n", "\nleaf:\n  ui: true\n", 1)
	if changed == string(b) {
		t.Fatalf("%s: no leaf recipe to declare a user interface in", path)
	}
	if err := os.WriteFile(path, []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
}

// sandboxTools writes into the stub engine's image the two programs of the web realm that write files for Odin, at
// the paths its pack gives them, when the pack names them. Each stands for the realm's: it reads its job as the
// realm's does, and writes the same small picture for every file Odin asked for.
//
// The draw command (leaf.renders) reads the job in YGG_RENDER: it finds the rules and each page in its folder, writes
// the picture of each draw into YGG_RENDER_OUT, and a measure.json that names each draw, its page, and no finding. The
// capture rung (leaf.captures) reads the task's views in YGG_SCREENS: it finds the prototype page of each view in the
// leaf's input folder, and writes into YGG_CAPTURES the built and the prototype picture of each view, in each mode,
// at each width. A task with no screen gives it no view, and it writes nothing.
func sandboxTools(t *testing.T, log, realm string) {
	t.Helper()
	p, err := schema.LoadPack(realm)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	picture := filepath.Join(t.TempDir(), "picture.png")
	if err := os.WriteFile(picture, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if argv := p.Checks[p.Leaf.Renders]; len(argv) == 1 {
		stubTool(t, log, argv[0], `set -e
test -f rules.js
mkdir -p "$YGG_RENDER_OUT"
out="$YGG_RENDER_OUT/measure.json"
printf '{"browser":"none: the stub engine draws nothing","draws":[' > "$out"
sep=
for draw in $(printf '%s' "$YGG_RENDER" | grep -o '"page":"[^"]*","name":"[^"]*"'); do
  page=${draw#'"page":"'}; page=${page%%'"'*}
  name=${draw##*'"name":"'}; name=${name%'"'}
  test -f "pages/$page"
  cp `+picture+` "$YGG_RENDER_OUT/$name"
  printf '%s{"name":"%s","target":"%s","findings":[]}' "$sep" "$name" "$page" >> "$out"
  sep=,
done
printf ']}\n' >> "$out"
`)
	}
	if argv := p.Checks[p.Leaf.Captures]; len(argv) == 1 {
		stubTool(t, log, argv[0], `set -e
test -f AGENTS.md
[ -n "${YGG_SCREENS-}" ] || exit 0
mkdir -p "$YGG_CAPTURES"
for view in $(printf '%s' "$YGG_SCREENS" | grep -o '"id":"[^"]*"\(,"state":"[^"]*"\)\{0,1\},"address":"[^"]*","prototype":"[^"]*"'); do
  id=${view#'"id":"'}; id=${id%%'"'*}
  state=_
  case "$view" in *'"state":"'*) state=${view#*'"state":"'}; state=${state%%'"'*} ;; esac
  page=${view##*'"prototype":"'}; page=${page%'"'}
  test -f ".ygg-inputs/ui-design/ui/$page"
  for mode in light dark; do for width in 390 820 1280; do for side in built prototype; do
    cp `+picture+` "$YGG_CAPTURES/$id.$state.$mode.$width.$side.png"
  done; done; done
done
`)
	}
}

// realRealms is the setup of the scripted run of the real realms (TestTheRealRealmsBuildAProductFromABriefWithScriptedAgents):
// the copies of the realms in store, the realms' versions, the software graph pack and its graph, of a copy of the
// graph pack's repo that graphs.dir names, and the body of factory.yaml, whose roles answer from the script. Making it
// puts the stub engine first on PATH, so a test that makes it is serial. It skips the test when a repo is not beside
// odin.
type realRealms struct {
	store    string
	versions map[string]string
	pack     *schema.Pack
	graph    *schema.Graph
	body     string // factory.yaml with no spend journal
}

func newRealRealms(t *testing.T) *realRealms {
	t.Helper()
	engine := stubEngine(t)
	store := t.TempDir()
	realRealm(t, store, "midgard-react")
	declareUI(t, filepath.Join(store, "midgard-react"))
	sandboxTools(t, engine, filepath.Join(store, "midgard-react"))
	realRealm(t, store, "helheim-go")
	copyBesideOdin(t, store, "niflheim-local")          // the runtime realm: it has no check to replace
	graphs := copyBesideOdin(t, t.TempDir(), "voluspa") // the graph pack's repo: graphs.dir holds software
	versions := map[string]string{}
	for _, name := range []string{"midgard-react", "helheim-go", "niflheim-local"} {
		p, err := schema.LoadPack(filepath.Join(store, name))
		if err != nil {
			t.Fatalf("the realm %s does not load: %v", name, err)
		}
		versions[name] = p.Version
		if name != "niflheim-local" && p.Leaf == nil {
			t.Fatalf("%s offers no leaf recipe", name)
		}
	}
	gp, err := schema.LoadPack(filepath.Join(graphs, "software"))
	if err != nil || gp.Graph == "" {
		t.Fatalf("the software graph pack does not load: %+v, %v", gp, err)
	}
	g, err := schema.LoadGraph(filepath.Join(graphs, "software", gp.Graph))
	if err != nil {
		t.Fatal(err)
	}
	// The spec prompt offers each realm and writes no version: the author takes it from realm_rules, so a version typed
	// into the prompt would grow old and fail the leaves check.
	specPrompt, err := os.ReadFile(filepath.Join(graphs, "software", "prompts", "spec.md"))
	if err != nil {
		t.Fatal(err)
	}
	for name := range versions {
		if !strings.Contains(string(specPrompt), "`"+name+"`") {
			t.Errorf("the software graph's spec prompt does not offer %s", name)
		}
		if m := regexp.MustCompile(regexp.QuoteMeta(name) + "[`\\s:]*v?[0-9]+(\\.[0-9]+)+").Find(specPrompt); m != nil {
			t.Errorf("the software graph's spec prompt pins a realm version: %q", m)
		}
	}
	if m := regexp.MustCompile(`"?realm_version"?\s*:\s*"?v?[0-9]`).Find(specPrompt); m != nil {
		t.Errorf("the software graph's spec prompt pins a realm version: %q", m)
	}
	// A task lists the screens of the UI design that it builds (spec §4.2), and a screen in no task keeps the plan from
	// being ready. So the plan names the two screens when the graph has the stage. With no stage there is no design,
	// and a view of none is refused.
	homeView, galleryView := "", ""
	if g.Index("ui-design") >= 0 {
		homeView, galleryView = `, "screens": [{"screen": "home"}]`, `, "screens": [{"screen": "gallery"}]`
	}
	script := strings.NewReplacer("HELHEIM_VERSION", versions["helheim-go"], "NIFLHEIM_VERSION", versions["niflheim-local"], "MIDGARD_VERSION", versions["midgard-react"],
		"HOME_VIEW", homeView, "GALLERY_VIEW", galleryView).Replace(realScript)
	for i := 1; i <= 3; i++ {
		script += fmt.Sprintf(leafReviewers, i)
	}
	path := filepath.Join(t.TempDir(), "script.yaml")
	if err := os.WriteFile(path, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	roles := "{ agent: scripted, model: none, options: { script: " + path + " } }"
	// No grader section: the graph's grade is skipped, and the retrospective reads a record with no grade (ruling R63).
	// The sandbox section names no real engine: the stub engine plays the sandboxes, so the run draws the screens'
	// prototype pages and photographs a task's screens as the graph and the web realm ask.
	body := "mode: key-points\nroles:\n  planner: " + roles + "\n  designer: " + roles + "\n  implementer: " + roles + "\n  reviewer: " + roles + "\n  retrospective: " + roles + "\n" +
		"budget:\n  per_run: { tokens: 1000000, turns: 1000 }\n  per_day: { tokens: 2000000, turns: 2000 }\nrealms:\n  dir: " + store + "\ngraphs:\n  dir: " + graphs + "\n" + sandboxExtra
	return &realRealms{store: store, versions: versions, pack: gp, graph: g, body: body}
}

// config writes the setup's factory.yaml, with a spend journal of the test's own and extra added, and returns it.
func (r *realRealms) config(t *testing.T, extra string) string {
	t.Helper()
	cfg := filepath.Join(t.TempDir(), "factory.yaml")
	if err := os.WriteFile(cfg, []byte(withJournal(t, r.body+extra)), 0o644); err != nil {
		t.Fatal(err)
	}
	return cfg
}

// build runs the brief through the graph with config, in a new project, until the run is done: the owner decides at
// the design gate and answers the design's question, and, when the graph has the UI gate, chooses on the review page
// and approves it. It returns the project, the run's id, and whether the run stopped at the UI gate.
func (r *realRealms) build(t *testing.T, config, graph string) (dir, id string, uiGate bool) {
	t.Helper()
	dir = treetest.Project(t)
	brief := writeFile(t, "brief.md", "Build a photo gallery for a family: an API that stores galleries and a web app that lists and shows them.\n")
	input, err := filepath.Abs("../../testdata/design-input")
	if err != nil {
		t.Fatal(err)
	}
	code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", graph, "--brief", brief, "--design", input)
	if code != ExitStopped || !strings.Contains(out, "stopped at approval point design-gate") {
		t.Fatalf("run: exit %d:\n%s%s", code, out, errOut)
	}
	id = runID(t, dir)
	// The owner decides at the design gate and answers the design's question: the spec must cite the decision.
	decisions := writeFile(t, "decisions.json", `{"decisions": [{"id": "guest-download", "text": "Guests may download photos."}], `+
		`"answers": [{"question": "q1", "text": "Yes, guests may."}]}`)
	code, out, errOut = ygg(t, "run", "approve", id, "design-gate", "--project", dir, "--decisions", decisions)
	// When the graph has the UI gate, the run waits there: the owner chooses on the review page, and ygg run approve reads
	// what she saved (change product UI, UI-T07).
	if r.graph.Index("ui-gate") >= 0 {
		uiGate = true
		if code != ExitStopped || !strings.Contains(out, "stopped at approval point ui-gate") {
			t.Fatalf("approve: exit %d:\n%s%s", code, out, errOut)
		}
		chooseOnThePage(t, dir, id, screensApproved)
		code, out, errOut = ygg(t, "run", "approve", id, "ui-gate", "--project", dir)
	}
	if code != ExitDone || !strings.Contains(out, "is done.") {
		t.Fatalf("approve: exit %d:\n%s%s", code, out, errOut)
	}
	return dir, id, uiGate
}

// serial: the stub engine is first on PATH, which is the process's.
func TestTheRealRealmsBuildAProductFromABriefWithScriptedAgents(t *testing.T) {
	r := newRealRealms(t)
	store, versions, gp, g := r.store, r.versions, r.pack, r.graph
	dir, id, uiGate := r.build(t, r.config(t, ""), "software")

	// Each stage's document is published as its JSON and its view, named by the run's date and the slug.
	for _, f := range []string{"docs/1-product/design/*-gallery.json", "docs/1-product/design/*-gallery.md", "docs/2-engineering/specs/*-gallery.json",
		"docs/2-engineering/specs/*-gallery.md", "docs/leaves.yaml", "docs/2-engineering/plans/*-gallery/plan.json", "docs/2-engineering/plans/*-gallery/tasks.md",
		"docs/2-engineering/plans/*-gallery/plan.md", "docs/2-engineering/reviews/*-gallery-reuse-review.md"} {
		if m, _ := filepath.Glob(filepath.Join(dir, f)); len(m) != 1 {
			t.Errorf("%s was not published once: %q", f, m)
		}
	}
	// The UI design of the gallery's web app, when the graph has the stage: ui.md and one prototype for each screen,
	// which the planner was told of (change product UI, UI-T06).
	if g.Index("ui-design") >= 0 {
		for pattern, n := range map[string]int{"ui.md": 1, "ui/*.html": 2, "ui/recipes.css": 1} {
			if m, _ := filepath.Glob(filepath.Join(dir, "docs/2-engineering/ui/*-gallery", pattern)); len(m) != n {
				t.Errorf("docs/2-engineering/ui/*-gallery/%s: %q, want %d", pattern, m, n)
			}
		}
		if uiGate {
			m, _ := filepath.Glob(filepath.Join(dir, "docs/2-engineering/ui/*-gallery/ui.md"))
			if md, err := os.ReadFile(m[0]); err != nil || !strings.Contains(string(md), "Keep the grid.") {
				t.Errorf("ui.md lacks the choice saved on the review page: %v", err)
			}
		}
		plan, err := os.ReadFile(filepath.Join(run.Dir(dir, id), "transcripts", "plan-1.json"))
		if err != nil || !strings.Contains(string(plan), "ui/gallery.html") {
			t.Errorf("the plan was not told of the prototypes: %v", err)
		}
		// The sessions of a task in the web leaf that declare the design are given it there (UI-T08): the realm's own
		// implementer prompt and the graph's spec-compliance and quality reviewers name it, each reviewer in its own
		// folder (SB-T05). The API's get none.
		for stem, want := range map[string]string{
			"gallery-t002-implement-1": ".ygg-inputs/ui-design/ui/gallery.html", "gallery-t002-implement-spec-compliance-1": ".ygg-inputs/spec-compliance/ui-design/ui/gallery.html",
			"gallery-t002-implement-quality-1": ".ygg-inputs/quality/ui-design/ui/gallery.html", "gallery-t001-implement-1": "None: this leaf's realm has no user interface",
		} {
			tr, err := os.ReadFile(filepath.Join(run.Dir(dir, id), "transcripts", stem+".json"))
			if err != nil || !strings.Contains(string(tr), "## Input: ui-design") || !strings.Contains(string(tr), want) {
				t.Errorf("transcript %s lacks the UI design (%s): %v", stem, want, err)
			}
		}
		if _, err := os.Lstat(filepath.Join(dir, "repos/web", ".ygg-inputs")); err == nil {
			t.Error("the UI design is left in the web leaf")
		}
	}
	// What the web realm's two commands wrote in the stub engine's sandboxes, Odin read back and kept, when the graph
	// and the realm ask for it: the drawing of each screen passed the measured check with its three pictures, and the
	// twelve pictures of each web task's one view reached the two reviewers that declare screens, and not the third.
	web, err := schema.LoadPack(filepath.Join(store, "midgard-react"))
	if err != nil {
		t.Fatal(err)
	}
	events, _ := os.ReadFile(filepath.Join(run.Dir(dir, id), "ledger.jsonl"))
	if i := g.Index("ui-design"); i >= 0 && g.Nodes[i].Kind == schema.KindFanout && web.Leaf.Renders != "" {
		// Each screen is looked for by its own node, not by a count of the run's drawings: a drawing that is no
		// screen's, a shell drawn alone, writes the same result.
		for _, screen := range []string{"home", "gallery"} {
			if m, _ := filepath.Glob(filepath.Join(run.Dir(dir, id), "renders", "ui-screen-"+screen, "1", screen+".*.png")); len(m) != 3 {
				t.Errorf("the drawing of the screen %s kept %q, want its 3 pictures", screen, m)
			}
			passed := `"ygg.node.id":"ui-screen-` + screen + `","event":"check_result","ygg.attempt":1,"ygg.result":"` + web.Leaf.Renders + `: kept 3 pictures, passed"`
			if n := strings.Count(string(events), passed); n != 1 {
				t.Errorf("the drawing of the screen %s passed the measured check %d time(s), want once", screen, n)
			}
		}
	}
	if g.Index("ui-design") >= 0 && web.Leaf.Captures != "" {
		if n := strings.Count(string(events), `"ygg.result":"`+web.Leaf.Captures+`: kept 12 pictures"`); n != 2 {
			t.Errorf("%d capture(s) kept 12 pictures, want the 2 web tasks'", n)
		}
		for stem, want := range map[string]int{"gallery-t002-implement-spec-compliance-1": 12, "gallery-t002-implement-quality-1": 12,
			"gallery-t003-implement-quality-1": 12, "gallery-t002-implement-simplicity-1": 0, "gallery-t001-implement-quality-1": 0} {
			var session struct{ Images []string }
			if b, err := os.ReadFile(filepath.Join(run.Dir(dir, id), "transcripts", stem+".json")); err != nil || json.Unmarshal(b, &session) != nil {
				t.Errorf("transcript %s: %v", stem, err)
			} else if len(session.Images) != want {
				t.Errorf("the session %s was given %d picture(s), want %d", stem, len(session.Images), want)
			}
		}
	}
	st, err := run.LoadState(run.Dir(dir, id))
	if err != nil || st.Status != run.StatusDone {
		t.Fatalf("run.json: %+v, %v", st, err)
	}
	if len(st.Sandboxes) != 0 {
		t.Errorf("the run is done and %d sandbox(es) are recorded as up: %v", len(st.Sandboxes), st.Sandboxes)
	}
	if _, ok := st.Realms["niflheim-local"]; !ok {
		t.Errorf("run.json records the realms %v, want niflheim-local among them", st.Realms)
	}
	// The leaves were made from the real templates of their realms.
	for leaf, files := range map[string][]string{"repos/api": {"openapi.yaml", "sqlc.yaml", "internal/store/migrate.go", "cmd/api/main.go"},
		"repos/web": {"package.json", "package-lock.json", "src/lib/api.ts", "contracts/api.openapi.yaml", "e2e/smoke.spec.ts"}} {
		for _, f := range files {
			if _, err := os.Stat(filepath.Join(dir, leaf, f)); err != nil {
				t.Errorf("%s/%s: %v; the leaf is made from the template of its realm", leaf, f, err)
			}
		}
	}
	u, err := schema.LoadUmbrella(dir)
	if err != nil {
		t.Fatal(err)
	}
	if u.Graph != "software" || u.Children["repos/api"].Realm != "helheim-go" || u.Children["repos/web"].Realm != "midgard-react" {
		t.Errorf("the project's pins: graph %s; api %+v; web %+v", u.Graph, u.Children["repos/api"], u.Children["repos/web"])
	}
	for leaf, f := range map[string]string{"repos/api": "api.txt", "repos/web": "gallery.txt"} {
		if body, err := git.Run(ctx, filepath.Join(dir, leaf), "show", "main:"+f); err != nil || body != "done" {
			t.Errorf("%s: main:%s = %q, %v", leaf, f, body, err)
		}
		main, _ := git.Run(ctx, filepath.Join(dir, leaf), "rev-parse", "main")
		if got, _ := git.Run(ctx, dir, "rev-parse", "HEAD:"+leaf); got != main {
			t.Errorf("the project points at %s for %s, want main %s", got, leaf, main)
		}
	}
	feats, err := schema.LoadFeatures(filepath.Join(dir, ".factory", "features.json"))
	if err != nil || len(feats.Tasks) != 3 {
		t.Fatalf("features.json = %+v, %v", feats, err)
	}
	for _, f := range feats.Tasks {
		if f.Status != schema.TaskDone {
			t.Errorf("task %s is %s", f.ID, f.Status)
		}
	}
	// The three reviewers of the graph ran for every task, in the task's leaf, and the conformance review ran.
	for i := 1; i <= 3; i++ {
		for _, rv := range []string{"spec-compliance", "simplicity", "quality"} {
			key := fmt.Sprintf("gallery-t%03d-implement-%s", i, rv)
			if st.Attempts[key] != 1 {
				t.Errorf("reviewer session %s ran %d times, want 1", key, st.Attempts[key])
			}
		}
	}
	ledger, _ := os.ReadFile(filepath.Join(run.Dir(dir, id), "ledger.jsonl"))
	for _, want := range []string{`"event":"conformance_checked"`, `"ygg.result":"no deviation"`, `"event":"tasks_ready"`, `"event":"pointer_moved"`,
		`"ygg.result":"graded: skipped, no grader in factory.yaml"`} {
		if !strings.Contains(string(ledger), want) {
			t.Errorf("the ledger lacks %s", want)
		}
	}
	// The retrospective ran last, and record.json holds its retro and no grade.
	var rec map[string]any
	if b, err := os.ReadFile(filepath.Join(run.Dir(dir, id), "record.json")); err != nil || json.Unmarshal(b, &rec) != nil {
		t.Fatalf("record.json: %v", err)
	}
	if st.Attempts["retro"] != 1 || rec["retro"] == nil || rec["grade"] != nil {
		t.Errorf("the retro ran %d time(s); record.json: retro %v, grade %v", st.Attempts["retro"], rec["retro"], rec["grade"])
	}
	// The simplicity reviewer and the reuse review got the vendored Ponytail skill in their prompts.
	for _, stem := range []string{"reuse-review-1", "gallery-t001-implement-simplicity-1"} {
		tr, err := os.ReadFile(filepath.Join(run.Dir(dir, id), "transcripts", stem+".json"))
		if err != nil || !strings.Contains(string(tr), "Review a change like the senior developer who will be paged") {
			t.Errorf("transcript %s lacks the Ponytail skill: %v", stem, err)
		}
	}
	// The spec was told the owner's decision and the answer, with its question, and cited the decision.
	spec, err := os.ReadFile(filepath.Join(run.Dir(dir, id), "transcripts", "spec-1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var tr struct{ Prompt string }
	if err := json.Unmarshal(spec, &tr); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"## Input: decisions", "- guest-download (at design-gate): Guests may download photos.",
		"- q1 (at design-gate): Yes, guests may.\n  The question: May guests download photos?", "## Input: brief\n\nBuild a photo gallery for a family"} {
		if !strings.Contains(tr.Prompt, want) {
			t.Errorf("the spec's prompt lacks %q:\n%s", want, tr.Prompt)
		}
	}
	if st.Returns["spec"] != 0 {
		t.Errorf("the owner check sent the spec back %d time(s); it cites the one decision", st.Returns["spec"])
	}
	_, status, _ := ygg(t, "view", "status", id, "--project", dir)
	for _, want := range []string{"graph:    software " + gp.Version, "(helheim-go " + versions["helheim-go"] + ")", "tasks:    3 (3 done, 0 doing, 0 to do, 0 blocked)"} {
		if !strings.Contains(status, want) {
			t.Errorf("status lacks %q:\n%s", want, status)
		}
	}
}
