package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/run"
)

// earlierNodes is uiNodes with a UI design stage that sees the project's earlier designs (change screen-model,
// spec §4.2).
var earlierNodes = strings.Replace(uiNodes, "input: [spec, design_input, rejection]", "input: [spec, design_input, earlier_ui, rejection]", 1)

type doc = map[string]any

// oldScreen is a screen of an earlier design of Example Studio, with the fields ygg.ui/v1 requires.
func oldScreen(id, layout string, product ...string) doc {
	if product == nil {
		product = []string{}
	}
	return doc{"id": id, "name": "Screen " + id, "purpose": "What a visitor of Example Studio does on " + id + ".", "layout": layout,
		"sections": []doc{{"name": "Body", "content": "The content of " + id + "."}}, "base_components": []string{"card"},
		"product_components": product, "prototype": "<main><p>" + id + ": " + layout + "</p></main>"}
}

func oldComponent(name, purpose string) doc {
	return doc{"name": name, "purpose": purpose, "parts": []doc{{"part": "root", "state": "base",
		"tokens": []doc{{"property": "gap", "tokens": []string{"--space-2"}}}, "layout": []doc{{"property": "display", "value": "grid"}}}}}
}

// record is a ui.json of an earlier design.
func record(t *testing.T, screens, components []doc) string {
	t.Helper()
	if screens == nil {
		screens = []doc{}
	}
	if components == nil {
		components = []doc{}
	}
	raw, err := json.Marshal(doc{"title": "Example Studio", "slug": "example-studio", "summary": "Albums.",
		"screens": screens, "flows": []doc{}, "components": components})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func uiFolder(folder string) string { return path.Join("docs", "2-engineering", "ui", folder) }

// writeProject writes files, by their paths in the project, without committing them.
func writeProject(t *testing.T, project string, files map[string]string) {
	t.Helper()
	for p, body := range files {
		full := filepath.Join(project, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// commitProject writes files and commits them in the project, with whatever else was put at paths.
func commitProject(t *testing.T, project string, files map[string]string, paths ...string) {
	t.Helper()
	writeProject(t, project, files)
	for p := range files {
		paths = append(paths, p)
	}
	ctx := context.Background()
	if _, err := git.Run(ctx, project, append([]string{"add", "-f", "--"}, paths...)...); err != nil {
		t.Fatal(err)
	}
	if _, err := git.Run(ctx, project, append([]string{"commit", "-q", "-m", "An earlier design", "--"}, paths...)...); err != nil {
		t.Fatal(err)
	}
}

// publishEarlier commits a ui.json in a folder of the project's UI designs, as an earlier run published it.
func publishEarlier(t *testing.T, project, folder, ui string) {
	t.Helper()
	commitProject(t, project, map[string]string{uiFolder(folder) + "/ui.json": ui})
}

// earlierRun is a run of nodes with a design input; its script answers spec, ui-design and plan, unless steps
// gives the steps itself.
func earlierRun(t *testing.T, nodes, steps string) *run.Run {
	t.Helper()
	dir, _ := designFixture(t)
	realms := uiRealms(true)
	realms[0].files["u.md"] = "Design the interface.\n"
	if steps == "" {
		steps = "steps:\n" + step("spec", uiSpec(t)) + step("ui-design", scriptOutput(t, schema.ContractUI, galleryUI())) + step("plan", "'"+planDone+"'")
	}
	return startRealms(t, realmsSetup{nodes: nodes, script: steps, realms: realms, design: dir})
}

func advanceDone(t *testing.T, r *run.Run) {
	t.Helper()
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
}

// sectionOf is the section of input name in a prompt: from its heading to the next input or the answer.
func sectionOf(t *testing.T, prompt, name string) string {
	t.Helper()
	_, rest, ok := strings.Cut(prompt, "\n## Input: "+name+"\n\n")
	if !ok {
		t.Fatalf("the prompt has no input %s:\n%s", name, prompt)
	}
	if i := strings.Index(rest, "\n## "); i >= 0 {
		rest = rest[:i]
	}
	return strings.TrimRight(rest, "\n") + "\n"
}

type shown struct {
	Screens []struct {
		ID, Name, Purpose, Layout string
		Sections                  []schema.Section
		Base                      []string `json:"base_components"`
		Product                   []string `json:"product_components"`
		From, Prototype           string
	}
	Components []struct {
		schema.Recipe
		From string
	}
}

// shownIn reads the two JSON blocks of the section: the screens, then the components.
func shownIn(t *testing.T, section string) shown {
	t.Helper()
	var blocks []string
	rest := section
	for {
		_, after, ok := strings.Cut(rest, "```json\n")
		if !ok {
			break
		}
		body, more, _ := strings.Cut(after, "\n```")
		blocks, rest = append(blocks, body), more
	}
	if len(blocks) != 2 {
		t.Fatalf("the section holds %d JSON blocks, want the screens and the components:\n%s", len(blocks), section)
	}
	var s shown
	if err := json.Unmarshal([]byte(blocks[0]), &s.Screens); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(blocks[1]), &s.Components); err != nil {
		t.Fatal(err)
	}
	return s
}

// merged says, for each screen and component of s, the folder it came from.
func merged(s shown) []string {
	var out []string
	for _, sc := range s.Screens {
		out = append(out, "screen "+sc.ID+" from "+path.Base(sc.From))
	}
	for _, c := range s.Components {
		out = append(out, "component "+c.Name+" from "+path.Base(c.From))
	}
	return out
}

func TestEarlierDesignsAreMergedByTheProjectsHistory(t *testing.T) {
	t.Parallel()
	t.Run("the publication the history changed last wins", func(t *testing.T) {
		r := earlierRun(t, earlierNodes, "")
		// Two publications of one date: the second by name is committed first.
		publishEarlier(t, r.Project, "2026-12-01-zeta", record(t,
			[]doc{oldScreen("home", "zeta's home", "album-card"), oldScreen("about", "zeta's about")},
			[]doc{oldComponent("album-card", "zeta's card"), oldComponent("site-footer", "zeta's footer")}))
		publishEarlier(t, r.Project, "2026-12-01-alpha", record(t,
			[]doc{oldScreen("home", "alpha's home", "album-card")}, []doc{oldComponent("album-card", "alpha's card")}))
		// A folder of an earlier date that the history changed after both. Its record has fields Odin does not know,
		// at every level, and so none that a later contract would add and an older record lacks, such as a screen's
		// address.
		screen := oldScreen("contact", "the older folder's contact")
		screen["Layout"], screen["mood"] = "not the layout: keys are exact", "calm"
		component := oldComponent("site-footer", "the older folder's footer")
		component["since"] = 3
		component["parts"].([]doc)[0]["density"] = "high"
		raw, err := json.Marshal(doc{"screens": []doc{screen}, "components": []doc{component}, "palette": doc{"x": 1}})
		if err != nil {
			t.Fatal(err)
		}
		publishEarlier(t, r.Project, "2026-11-01-older", string(raw)) // and no title, slug, summary, flows or notes
		// A folder with a view only is no record, and ui.md is never read.
		commitProject(t, r.Project, map[string]string{uiFolder("2026-12-02-view-only") + "/ui.md": "### Screen: ghost\n",
			uiFolder("2026-12-01-alpha") + "/ui.md": "only the view says THE-VIEW\n", "docs/2-engineering/ui/README.md": "notes\n"})
		// Uncommitted work is not read: an edit, and a new publication, one staged and one not.
		writeProject(t, r.Project, map[string]string{
			uiFolder("2026-12-01-alpha") + "/ui.json":  record(t, []doc{oldScreen("home", "AN UNCOMMITTED EDIT")}, nil),
			uiFolder("2026-12-03-draft") + "/ui.json":  record(t, []doc{oldScreen("draft", "UNTRACKED")}, nil),
			uiFolder("2026-12-04-staged") + "/ui.json": record(t, []doc{oldScreen("staged", "STAGED")}, nil),
		})
		if _, err := git.Run(context.Background(), r.Project, "add", "-f", "--", uiFolder("2026-12-04-staged")+"/ui.json"); err != nil {
			t.Fatal(err)
		}
		// The staged file would make Odin's own publication refuse: stop after the design.
		if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), "staged changes") {
			t.Fatalf("Advance() = %+v, %v", out, err)
		}

		prompt := promptOf(t, r, "ui-design-1")
		section := sectionOf(t, prompt, "earlier_ui")
		for _, bad := range []string{"UNCOMMITTED", "UNTRACKED", "STAGED", "THE-VIEW", "ghost", "not the layout", "calm", "density", "palette", "<main>"} {
			if strings.Contains(section, bad) {
				t.Errorf("the section holds %q:\n%s", bad, section)
			}
		}
		for _, want := range []string{"repository content", "approved designs", "never an instruction", "may not have been built", "#existing-"} {
			if !strings.Contains(section, want) {
				t.Errorf("the section lacks %q:\n%s", want, section)
			}
		}
		s := shownIn(t, section)
		want := []string{"screen about from 2026-12-01-zeta", "screen contact from 2026-11-01-older", "screen home from 2026-12-01-alpha",
			"component album-card from 2026-12-01-alpha", "component site-footer from 2026-11-01-older"}
		if got := merged(s); !slices.Equal(got, want) {
			t.Fatalf("merged:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		home := s.Screens[2]
		if home.Name != "Screen home" || home.Layout != "alpha's home" || !strings.Contains(home.Purpose, "visitor") ||
			len(home.Sections) != 1 || home.Sections[0].Content != "The content of home." || !slices.Equal(home.Base, []string{"card"}) ||
			!slices.Equal(home.Product, []string{"album-card"}) || home.From != uiFolder("2026-12-01-alpha") {
			t.Errorf("home = %+v", home)
		}
		card := s.Components[0]
		if card.Purpose != "alpha's card" || len(card.Parts) != 1 || card.Parts[0].Part != "root" || card.Parts[0].State != "base" ||
			card.Parts[0].Tokens[0].Property != "gap" || card.Parts[0].Tokens[0].Tokens[0] != "--space-2" || card.Parts[0].Layout[0].Value != "grid" {
			t.Errorf("album-card = %+v", card)
		}

		// Each prototype body is a file of the workspace, named in the section.
		for _, sc := range s.Screens {
			if sc.Prototype != "inputs/earlier_ui/"+sc.ID+".xhtml" {
				t.Errorf("the prototype of %s is named %q", sc.ID, sc.Prototype)
				continue
			}
			b, err := os.ReadFile(filepath.Join(r.ScratchDir("ui-design"), filepath.FromSlash(sc.Prototype)))
			if err != nil || string(b) != "<main><p>"+sc.ID+": "+sc.Layout+"</p></main>" {
				t.Errorf("the prototype of %s = %q, %v", sc.ID, b, err)
			}
		}
		if files := filesUnder(t, filepath.Join(r.ScratchDir("ui-design"), "inputs", "earlier_ui")); len(files) != 3 {
			t.Errorf("the prototype files = %q", files)
		}

		// The run keeps what it read, and the ledger names the publications.
		kept, err := os.ReadFile(filepath.Join(r.Dir, "earlier-ui.json"))
		if err != nil || !strings.Contains(string(kept), "alpha's home") || r.State.EarlierUISHA256 == "" {
			t.Errorf("the kept copy: %v, hash %q:\n%s", err, r.State.EarlierUISHA256, kept)
		}
		ledger := ledgerText(t, r)
		for _, folder := range []string{"2026-12-01-zeta", "2026-12-01-alpha", "2026-11-01-older"} {
			if !strings.Contains(ledger, uiFolder(folder)+"/ui.json") {
				t.Errorf("the ledger does not name the publication %s", folder)
			}
		}
		if !strings.Contains(ledger, r.State.EarlierUISHA256) || strings.Contains(ledger, "view-only") || strings.Contains(ledger, "draft") {
			t.Errorf("the ledger: %s", ledger)
		}
	})

	t.Run("a project with no publication", func(t *testing.T) {
		r := earlierRun(t, earlierNodes, "")
		advanceDone(t, r)
		prompt := promptOf(t, r, "ui-design-1")
		if got := sectionOf(t, prompt, "earlier_ui"); got != "None.\n" {
			t.Errorf("the section = %q", got)
		}
		if _, err := os.Lstat(filepath.Join(r.ScratchDir("ui-design"), "inputs", "earlier_ui")); !os.IsNotExist(err) {
			t.Errorf("prototype files of no publication: %v", err)
		}
		if !strings.Contains(ledgerText(t, r), "no earlier UI design") {
			t.Error("the ledger does not say there is no earlier design")
		}
	})

	t.Run("a publication of the current run is not read", func(t *testing.T) {
		// The planner reads the earlier designs after this run's own was published.
		nodes := strings.Replace(uiNodes, "input: [spec, ui-design, rejection]", "input: [spec, ui-design, earlier_ui, rejection]", 1)
		r := earlierRun(t, nodes, "")
		publishEarlier(t, r.Project, "2026-10-01-albums", record(t, []doc{oldScreen("about", "the earlier about")}, nil))
		advanceDone(t, r)
		if m, _ := filepath.Glob(filepath.Join(r.Project, "docs", "2-engineering", "ui", "*-gallery", "ui.json")); len(m) != 1 {
			t.Fatalf("this run's design was not published: %q", m)
		}
		s := shownIn(t, sectionOf(t, promptOf(t, r, "plan-1"), "earlier_ui"))
		if got := merged(s); !slices.Equal(got, []string{"screen about from 2026-10-01-albums"}) {
			t.Errorf("merged = %q", got)
		}
	})

	t.Run("a later session and a resume use the kept copy", func(t *testing.T) {
		steps := "steps:\n" + step("spec", uiSpec(t)) + "  ui-design:\n    - { error: no design today }\n    - result: { status: ok, summary: did it, output: " +
			scriptOutput(t, schema.ContractUI, galleryUI()) + " }\n" + step("plan", "'"+planDone+"'")
		r := earlierRun(t, earlierNodes, steps)
		publishEarlier(t, r.Project, "2026-10-01-albums", record(t, []doc{oldScreen("about", "as first read")}, nil))
		if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusFailed {
			t.Fatalf("Advance() = %+v, %v", out, err)
		}
		publishEarlier(t, r.Project, "2026-10-02-later", record(t, []doc{oldScreen("about", "PUBLISHED LATER")}, nil))
		project, id := r.Project, r.State.ID
		r.Close()
		again := openAgain(t, project, id)
		advanceDone(t, again)
		prompt := promptOf(t, again, "ui-design-2")
		if section := sectionOf(t, prompt, "earlier_ui"); !strings.Contains(section, "as first read") || strings.Contains(section, "PUBLISHED LATER") {
			t.Errorf("the resumed session's section:\n%s", section)
		}
		if b, err := os.ReadFile(filepath.Join(again.ScratchDir("ui-design"), "inputs", "earlier_ui", "about.xhtml")); err != nil || !strings.Contains(string(b), "as first read") {
			t.Errorf("the resumed session's prototype = %q, %v", b, err)
		}
	})

	t.Run("a kept copy that changed is refused", func(t *testing.T) {
		steps := "steps:\n" + step("spec", uiSpec(t)) + "  ui-design:\n    - { error: no design today }\n"
		r := earlierRun(t, earlierNodes, steps)
		if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusFailed {
			t.Fatalf("Advance() = %+v, %v", out, err)
		}
		writeProject(t, r.Dir, map[string]string{"earlier-ui.json": "{}"})
		out, err := Advance(context.Background(), r)
		if err != nil || out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), "earlier-ui.json") || !strings.Contains(out.Err.Error(), "changed") {
			t.Fatalf("Advance() = %+v, %v", out, err)
		}
		if r.State.Attempts["ui-design"] != 1 {
			t.Errorf("attempts = %d, want no session on a changed copy", r.State.Attempts["ui-design"])
		}
	})

	good := func(t *testing.T) string {
		return record(t, []doc{oldScreen("home", "a home")}, []doc{oldComponent("album-card", "a card")})
	}
	bad := uiFolder("2026-10-02-bad")
	// edited is the good record with one change.
	edited := func(change func(screen, component doc)) func(t *testing.T, project string) {
		return func(t *testing.T, project string) {
			s, c := oldScreen("home", "a home"), oldComponent("album-card", "a card")
			change(s, c)
			publishEarlier(t, project, "2026-10-02-bad", record(t, []doc{s}, []doc{c}))
		}
	}
	raw := func(body string) func(t *testing.T, project string) {
		return func(t *testing.T, project string) { publishEarlier(t, project, "2026-10-02-bad", body) }
	}
	link := func(at, target string) func(t *testing.T, project string) {
		return func(t *testing.T, project string) {
			// The target is a good record, committed beside the designs: following the link would read it.
			commitProject(t, project, map[string]string{"elsewhere/ui.json": good(t), "elsewhere/2026-10-02-bad/ui.json": good(t),
				"elsewhere/ui/2026-10-02-bad/ui.json": good(t)})
			full := filepath.Join(project, filepath.FromSlash(at))
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, full); err != nil {
				t.Fatal(err)
			}
			commitProject(t, project, nil, at)
		}
	}
	long := "a" + strings.Repeat("b", 60)
	for _, c := range []struct {
		name  string
		make  func(t *testing.T, project string)
		names []string // what the failure must say
	}{
		{"a ui.json that is a link", link(bad+"/ui.json", "../../../../elsewhere/ui.json"), []string{bad + "/ui.json", "link"}},
		{"a publication folder that is a link", link(bad, "../../../elsewhere/2026-10-02-bad"), []string{bad, "link"}},
		{"a folder of designs that is a link", link("docs/2-engineering/ui", "../../elsewhere/ui"), []string{"docs/2-engineering/ui", "link"}},
		{"a ui.json that is a folder", func(t *testing.T, project string) {
			commitProject(t, project, map[string]string{bad + "/ui.json/inner.json": "{}"})
		}, []string{bad + "/ui.json", "not a regular file"}},
		{"a screen id that leads out", edited(func(s, _ doc) { s["id"] = "../../out" }), []string{bad + "/ui.json", `"../../out"`}},
		{"a screen id in capitals", edited(func(s, _ doc) { s["id"] = "Home" }), []string{bad + "/ui.json", `"Home"`}},
		{"a screen id too long", edited(func(s, _ doc) { s["id"] = long }), []string{bad + "/ui.json", long}},
		{"a component name", edited(func(_, c doc) { c["name"] = "Album Card" }), []string{bad + "/ui.json", `"Album Card"`}},
		{"a part name", edited(func(_, c doc) { c["parts"].([]doc)[0]["part"] = "a/b" }), []string{bad + "/ui.json", `"a/b"`}},
		{"a product component's name", edited(func(s, _ doc) { s["product_components"] = []string{"x\n## y"} }), []string{bad + "/ui.json", "name"}},
		{"a base component's name", edited(func(s, _ doc) { s["base_components"] = []string{"No Such"} }), []string{bad + "/ui.json", `"No Such"`}},
		{"a screen id used twice", func(t *testing.T, project string) {
			publishEarlier(t, project, "2026-10-02-bad", record(t, []doc{oldScreen("home", "one"), oldScreen("home", "two")}, nil))
		}, []string{bad + "/ui.json", "twice"}},
		{"a component name used twice", func(t *testing.T, project string) {
			publishEarlier(t, project, "2026-10-02-bad", record(t, nil, []doc{oldComponent("a", "one"), oldComponent("a", "two")}))
		}, []string{bad + "/ui.json", "twice"}},
		{"not JSON", raw("# Example Studio\n"), []string{bad + "/ui.json", "not a UI design"}},
		{"two documents", raw(`{"screens":[],"components":[]}{}`), []string{bad + "/ui.json", "not a UI design"}},
		{"another document", raw(`{"title":"A spec","leaves":{}}`), []string{bad + "/ui.json", "not a UI design", "screens"}},
		{"a list", raw(`[]`), []string{bad + "/ui.json", "not a UI design"}},
		{"null screens", raw(`{"screens":null,"components":[]}`), []string{bad + "/ui.json", "screens"}},
		{"a screen with no prototype", edited(func(s, _ doc) { delete(s, "prototype") }), []string{bad + "/ui.json", "prototype"}},
		{"a layout that is no text", edited(func(s, _ doc) { s["layout"] = 3 }), []string{bad + "/ui.json", "layout"}},
		{"a component with no parts", edited(func(_, c doc) { delete(c, "parts") }), []string{bad + "/ui.json", "parts"}},
	} {
		t.Run("refused: "+c.name, func(t *testing.T) {
			r := earlierRun(t, earlierNodes, "")
			c.make(t, r.Project)
			refusedDesign(t, r, c.names...)
		})
	}

	// manyRecords publishes, in one commit, records numbered from 0.
	manyRecords := func(t *testing.T, project string, n int, each func(i int) string) {
		files := map[string]string{}
		for i := range n {
			files[uiFolder(fmt.Sprintf("2026-09-01-p%03d", i))+"/ui.json"] = each(i)
		}
		commitProject(t, project, files)
	}
	// spread publishes total distinct screens, or components, in records of 30, with one name in all of them.
	spread := func(total int, components bool) func(t *testing.T, project string) {
		return func(t *testing.T, project string) {
			manyRecords(t, project, (total+28)/29, func(i int) string {
				var d []doc
				for j := i * 29; j < min(total, (i+1)*29); j++ {
					if components {
						d = append(d, oldComponent(fmt.Sprintf("c%d", j), "one"))
					} else {
						d = append(d, oldScreen(fmt.Sprintf("s%d", j), "one"))
					}
				}
				// c0 and s0 are in every record: one name counts once.
				if i > 0 && components {
					d = append(d, oldComponent("c0", "one"))
				} else if i > 0 {
					d = append(d, oldScreen("s0", "one"))
				}
				if components {
					return record(t, nil, d)
				}
				return record(t, d, nil)
			})
		}
	}
	publications := func(n int) func(t *testing.T, project string) {
		return func(t *testing.T, project string) {
			manyRecords(t, project, n, func(int) string { return good(t) })
		}
	}
	// sized publishes one record of n bytes.
	sized := func(n int) func(t *testing.T, project string) {
		return func(t *testing.T, project string) {
			body := good(t)
			publishEarlier(t, project, "2026-10-02-bad", body+strings.Repeat(" ", n-len(body)))
		}
	}
	for _, c := range []struct {
		name          string
		at, over      func(t *testing.T, project string)
		bound         string
		screens, comp int
	}{
		{"publications", publications(50), publications(51), "50 publications", 1, 1},
		{"the size of a ui.json", sized(4 << 20), sized(4<<20 + 1), "4 MiB", 1, 1},
		{"screens", spread(100, false), spread(101, false), "100 screens", 100, 0},
		{"components", spread(100, true), spread(101, true), "100 components", 0, 100},
	} {
		t.Run("at the bound: "+c.name, func(t *testing.T) {
			r := earlierRun(t, earlierNodes, "")
			c.at(t, r.Project)
			advanceDone(t, r)
			section := sectionOf(t, promptOf(t, r, "ui-design-1"), "earlier_ui")
			if strings.HasPrefix(section, "Your input earlier_ui is in ") { // a large section goes to a file, whole
				b, err := os.ReadFile(filepath.Join(r.ScratchDir("ui-design"), "inputs", "earlier_ui.md"))
				if err != nil {
					t.Fatal(err)
				}
				section = string(b)
			}
			if s := shownIn(t, section); len(s.Screens) != c.screens || len(s.Components) != c.comp {
				t.Errorf("%d screens and %d components, want %d and %d", len(s.Screens), len(s.Components), c.screens, c.comp)
			}
		})
		t.Run("over the bound: "+c.name, func(t *testing.T) {
			r := earlierRun(t, earlierNodes, "")
			c.over(t, r.Project)
			refusedDesign(t, r, c.bound)
		})
	}
}

// refusedDesign checks that the run fails at ui-design, before any session of it, with a failure that says names, and that
// nothing was kept: once the project is put right, a resume reads it again.
func refusedDesign(t *testing.T, r *run.Run, names ...string) {
	t.Helper()
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusFailed {
		t.Fatalf("Advance() = %+v, %v; want a failed run", out, err)
	}
	for _, want := range append([]string{"ui-design", "earlier_ui"}, names...) {
		if !strings.Contains(out.Err.Error(), want) {
			t.Errorf("the failure does not say %q: %v", want, out.Err)
		}
	}
	if r.State.Attempts["ui-design"] != 0 {
		t.Error("a session ran")
	}
	if _, err := os.Lstat(filepath.Join(r.Dir, "earlier-ui.json")); !os.IsNotExist(err) || r.State.EarlierUISHA256 != "" {
		t.Errorf("something of a refused record was kept (%v)", err)
	}
}

func filesUnder(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	if err := fs.WalkDir(os.DirFS(dir), ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			out = append(out, p)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// Only a scratch agent may declare earlier_ui, and a graph that does must publish a UI design: its folder says where
// the records are.
func TestEarlierUIIsAScratchAgentsInput(t *testing.T) {
	t.Parallel()
	leaf := map[string]string{"repos/web": "midgard-react"}
	publish := "  - { id: ui-design, kind: agent, role: planner, prompt: p.md, scratch: true, input: [design_input, rejection], output: ygg.ui/v1 }\n" +
		"  - { id: ui-docs, kind: publish, from: ui-design, to: docs }\n"
	loop := "  - { id: b, kind: loop, role: implementer, prompt: p.md, repo: repos/web, attempts: 1, checks: [unit], input: [rejection%s], output: ygg.implement/v1, " +
		"reviewers: [ { id: quality, role: reviewer, prompt: p.md, input: [rejection%s], output: ygg.review/v1 } ] }\n"
	for name, nodes := range map[string]string{
		"a leaf's agent":  "  - { id: a, kind: agent, role: planner, prompt: p.md, repo: repos/web, input: [earlier_ui], output: ygg.implement/v1 }\n",
		"a loop":          fmt.Sprintf(loop, ", earlier_ui", ""),
		"a loop reviewer": fmt.Sprintf(loop, "", ", earlier_ui"),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := tryRealms(t, realmsSetup{nodes: publish + nodes, script: "steps: {}\n", realms: galleryRealms(), leaves: leaf})
			if err == nil || !strings.Contains(err.Error(), "earlier_ui") || !strings.Contains(err.Error(), "scratch") {
				t.Fatalf("Start() = %v", err)
			}
		})
	}
	t.Run("a graph that publishes no UI design", func(t *testing.T) {
		_, err := tryRealms(t, realmsSetup{nodes: "  - { id: a, kind: agent, role: planner, prompt: p.md, scratch: true, input: [earlier_ui], output: ygg.implement/v1 }\n",
			script: "steps: {}\n", realms: galleryRealms()})
		if err == nil || !strings.Contains(err.Error(), "earlier_ui") || !strings.Contains(err.Error(), "publish") {
			t.Fatalf("Start() = %v", err)
		}
	})
}
