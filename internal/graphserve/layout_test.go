package graphserve

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/graphmap"
)

// viewFiles are the views the layout is tested on.
func viewFiles(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("testdata/views/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no view in testdata/views: %v", err)
	}
	return files
}

func readView(t *testing.T, name string) schema.GraphView {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata/views", name))
	if err != nil {
		t.Fatal(err)
	}
	v, err := schema.Decode[schema.GraphView](schema.ContractGraphView, data)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return v
}

// each calls visit for every node of the view, a loop's reviewers and a body's nodes included, with the kind of
// the node that holds it ("" at the top level).
func each(nodes []schema.GraphViewNode, in string, visit func(n schema.GraphViewNode, in string)) {
	for _, n := range nodes {
		visit(n, in)
		each(n.Reviewers, n.Kind, visit)
		each(n.Body, n.Kind, visit)
	}
}

// Every view the layout is tested on is a document of the contract.
func TestLayoutViewsValid(t *testing.T) {
	for _, file := range viewFiles(t) {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if err := schema.Validate(schema.ContractGraphView, data); err != nil {
			t.Errorf("%s: %v", file, err)
		}
	}
}

// all-kinds.json holds what the layout must draw: every kind of node, a loop with two reviewers in a foreach
// body, a fanout with a review node, a gate with an implied reruns, and a ref of every kind.
func TestAllKindsViewHoldsEveryKind(t *testing.T) {
	v := readView(t, "all-kinds.json")
	kinds := map[string]bool{}
	var loopInForeach, reviewedFanout bool
	each(v.Nodes, "", func(n schema.GraphViewNode, in string) {
		kinds[n.Kind] = true
		loopInForeach = loopInForeach || (n.Kind == "loop" && in == "foreach" && len(n.Reviewers) == 2)
		reviewedFanout = reviewedFanout || (n.Kind == "fanout" && len(n.Body) == 2)
	})
	for _, k := range []schema.NodeKind{
		schema.KindExec, schema.KindAgent, schema.KindGate, schema.KindMerge, schema.KindPointer, schema.KindLoop,
		schema.KindForeach, schema.KindPublish, schema.KindTasks, schema.KindInit, schema.KindFanout, schema.KindGrade,
		schema.KindReviewer,
	} {
		if !kinds[string(k)] {
			t.Errorf("no node of kind %s", k)
		}
	}
	if !loopInForeach {
		t.Error("no loop with two reviewers in a foreach body")
	}
	if !reviewedFanout {
		t.Error("no fanout whose body holds a review node")
	}
	for _, k := range []string{"back_to", "reruns", "reviews", "from", "deviation_from", "over", "input"} {
		if !slices.ContainsFunc(v.Refs, func(r schema.GraphViewRef) bool { return r.Kind == k }) {
			t.Errorf("no ref of kind %s", k)
		}
	}
	if !slices.ContainsFunc(v.Refs, func(r schema.GraphViewRef) bool { return r.Kind == "reruns" && r.Implied }) {
		t.Error("no gate with an implied reruns")
	}
}

// large.json holds 200 nodes, a fanout, and a loop inside a foreach body.
func TestLargeViewIsLarge(t *testing.T) {
	v := readView(t, "large.json")
	var nodes int
	var fanout, loopInForeach bool
	each(v.Nodes, "", func(n schema.GraphViewNode, in string) {
		if n.Kind != schema.KindReviewer {
			nodes++
		}
		fanout = fanout || n.Kind == "fanout"
		loopInForeach = loopInForeach || (n.Kind == "loop" && in == "foreach")
	})
	if nodes != 200 || !fanout || !loopInForeach {
		t.Errorf("large.json holds %d nodes (want 200), a fanout: %v, a loop in a foreach body: %v", nodes, fanout, loopInForeach)
	}
}

// refused.json is a view of a graph the contract refuses: no node, and the refusal.
func TestRefusedViewHoldsNoNode(t *testing.T) {
	v := readView(t, "refused.json")
	if len(v.Nodes) != 0 || len(v.Refs) != 0 || v.Verdict.Contract.OK || v.Verdict.Contract.Refusal == "" {
		t.Errorf("refused.json: %d nodes, %d refs, verdict %+v", len(v.Nodes), len(v.Refs), v.Verdict)
	}
}

// gate-after-reviewer.json holds two refs that join one pair of nodes: the reruns Gungnir gives a gate right after
// a reviewer, and the gate's deviation_from.
func TestGateAfterReviewerViewHoldsTwoRefsOfOnePair(t *testing.T) {
	v := readView(t, "gate-after-reviewer.json")
	for _, want := range []schema.GraphViewRef{
		{From: "spec-gate", To: "conformance", Kind: "reruns", Implied: true},
		{From: "spec-gate", To: "conformance", Kind: "deviation_from"},
	} {
		if !slices.Contains(v.Refs, want) {
			t.Errorf("no ref %+v", want)
		}
	}
}

func nodeOrSkip(t *testing.T) string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	return node
}

// large.json is what its script writes. It runs where node is installed.
func TestLargeViewMadeAgain(t *testing.T) {
	node := nodeOrSkip(t)
	want, err := exec.Command(node, "testdata/views/make-large.js").Output()
	if err != nil {
		t.Fatalf("node: %v", err)
	}
	got, err := os.ReadFile("testdata/views/large.json")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Error("large.json is not what make-large.js writes: make it again, as the script's first lines say")
	}
}

// The layout the page is served lays out every view by the rules: run.js prints one line for each rule the result
// breaks. It runs where node is installed.
func TestLayout(t *testing.T) {
	node := nodeOrSkip(t)
	script := filepath.Join(t.TempDir(), "layout.js")
	if err := os.WriteFile(script, read(t, "layout.js"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, view := range viewFiles(t) {
		t.Run(filepath.Base(view), func(t *testing.T) {
			out, err := exec.Command(node, "testdata/layout/run.js", script, view).CombinedOutput()
			if err != nil {
				t.Fatalf("node: %v\n%s", err, out)
			}
			if !strings.HasPrefix(string(out), "ok: ") {
				t.Errorf("run.js exits 0 and does not say ok:\n%s", out)
			}
		})
	}
}

// keys.json holds reviewers whose names clash: in one loop a reviewer named <loop>-quality and one named quality,
// whose session keys a guess from the loop's prefix would make one, and a reviewer named as a top-level node is. A
// reviewer's node has the id the file gives it; a ref names a reviewer by its session key.
func TestKeysViewHoldsReviewersThatClash(t *testing.T) {
	v := readView(t, "keys.json")
	top := map[string]bool{}
	for _, n := range v.Nodes {
		top[n.ID] = true
	}
	var prefixed, plain, twin bool
	each(v.Nodes, "", func(n schema.GraphViewNode, _ string) {
		if n.Kind != "loop" {
			return
		}
		ids := map[string]bool{}
		for _, r := range n.Reviewers {
			ids[r.ID] = true
			twin = twin || top[r.ID]
		}
		for id := range ids {
			if rest, ok := strings.CutPrefix(id, n.ID+"-"); ok && ids[rest] {
				prefixed, plain = true, true
				key := n.ID + "-" + id
				if !slices.ContainsFunc(v.Refs, func(r schema.GraphViewRef) bool { return r.To == key && r.Kind == "deviation_from" }) {
					t.Errorf("no drawn ref names the reviewer %s by its session key %s", id, key)
				}
			}
		}
	})
	if !prefixed || !plain {
		t.Error("no loop with a reviewer named <loop>-x and a reviewer named x")
	}
	if !twin {
		t.Error("no reviewer named as a top-level node is")
	}
}

// pageScript writes a script of the page to a folder of the test and gives its path: the checkers load the scripts
// the page is served.
func pageScript(t *testing.T, name string) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(script, read(t, name), 0o600); err != nil {
		t.Fatal(err)
	}
	return script
}

// checked runs a checker of testdata on a view and fails unless it says ok. It gives what the checker said.
func checked(t *testing.T, node, checker string, args ...string) string {
	t.Helper()
	out, err := exec.Command(node, append([]string{checker}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s: node: %v\n%s", checker, err, out)
	}
	if !strings.HasPrefix(string(out), "ok: ") {
		t.Errorf("%s exits 0 and does not say ok:\n%s", checker, out)
	}
	return string(out)
}

// What a box of the map picks is worked out by pick.js, a script of the page that knows nothing of the browser:
// testdata/pick/run.js prints one line for each rule the index breaks on a view. A reviewer is picked by its
// session key and by nothing else, so two reviewers whose names clash each have their own key, box and lines. It
// runs where node is installed.
func TestPick(t *testing.T) {
	node := nodeOrSkip(t)
	layout, pick := pageScript(t, "layout.js"), pageScript(t, "pick.js")
	for _, view := range viewFiles(t) {
		t.Run(filepath.Base(view), func(t *testing.T) {
			checked(t, node, "testdata/pick/run.js", layout, pick, view)
		})
	}
}

// The edges of the map (DESIGN.md, The map: the edges): the map's area shows no scroll bar, so at each edge a cue says
// how many boxes lie past it. testdata/pick/edges.js runs YggPick.beyond on boxes made for each case and on the layout
// of every view at three scales, as the page counts its boxes, and YggPick.edgeWords on each side. It runs where node
// is installed.
func TestPickEdges(t *testing.T) {
	node := nodeOrSkip(t)
	layout, pick := pageScript(t, "layout.js"), pageScript(t, "pick.js")
	checked(t, node, "testdata/pick/edges.js", append([]string{layout, pick}, viewFiles(t)...)...)
}

// A cue at an edge of the map lies over it, and what it lies over is not seen (DESIGN.md, The map: the edges; audit
// 2026-12-12, P2): YggPick.under counts the boxes a cue covers, all or in part, that beyond does not already count
// past the cue's edge, so the cue's number holds them. It runs where node is installed.
func TestPickCountsWhatACueCovers(t *testing.T) {
	node := nodeOrSkip(t)
	layout, pick := pageScript(t, "layout.js"), pageScript(t, "pick.js")
	script := `const fs = require("fs"), vm = require("vm");
vm.runInThisContext(fs.readFileSync(process.argv[1], "utf8"));
vm.runInThisContext(fs.readFileSync(process.argv[2], "utf8"));
const seen = { left: 0, top: 0, right: 800, bottom: 300 };
const right = { left: 700, top: 138, right: 792, bottom: 162 }, down = { left: 360, top: 268, right: 440, bottom: 292 };
const boxes = [
  { x: 650, y: 120, w: 100, h: 48 }, // under the right cue, in view: counted
  { x: 760, y: 130, w: 100, h: 48 }, // under the right cue and past the right edge: beyond counts it, under does not
  { x: 650, y: 20, w: 100, h: 48 },  // at the right edge, above the cue: not under it
  { x: 380, y: 260, w: 176, h: 48 }, // under the bottom cue, and cut by the bottom edge: beyond counts it
  { x: 100, y: 240, w: 176, h: 40 }, // beside the bottom cue: not under it
];
console.log(JSON.stringify([YggPick.under(boxes, right, "right", seen), YggPick.under(boxes, down, "down", seen),
  YggPick.under(boxes, right, "up", seen), YggPick.under(boxes, right, "sideways", seen), YggPick.under([], right, "right", seen)]));`
	out, err := exec.Command(node, "-e", script, layout, pick).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "[1,0,2,0,0]" {
		t.Errorf("under gives %s, want [1,0,2,0,0]: one box under the right cue that is in view; none under the bottom cue that beyond does not count; two under it, read as the top cue's; none for no side; none with no box", got)
	}
}

// laidOut is what layout.js gives for a view, as far as the test reads it.
type laidOut struct {
	Boxes []struct{ ID, Kind, Parent string }
}

const layOut = `const fs = require("fs");
require("vm").runInThisContext(fs.readFileSync(process.argv[1], "utf8"));
console.log(JSON.stringify(YggLayout.layout(JSON.parse(fs.readFileSync(process.argv[2], "utf8")))));`

// The model, the layout and the pick agree on a reviewer. The view graphmap.Build gives of a pack has a reviewer
// under the id the file gives it; the layout of that view has, for every reviewer of every loop, one box whose id is
// <loop>-<id> and whose parent is <loop>#reviewers; and both checkers accept the view. The packs are the model's own
// with every kind, and that pack with its first reviewer named implement-quality beside the reviewer quality. It
// runs where node is installed.
func TestReviewerOfTheModelHasItsBox(t *testing.T) {
	node := nodeOrSkip(t)
	layout, pick := pageScript(t, "layout.js"), pageScript(t, "pick.js")
	const model = "../graphmap/testdata/all-kinds"
	clash := filepath.Join(t.TempDir(), "clash")
	if err := os.CopyFS(clash, os.DirFS(model)); err != nil {
		t.Fatal(err)
	}
	graph, err := os.ReadFile(filepath.Join(clash, "graph.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Count(graph, []byte("- id: spec-compliance\n")) != 1 {
		t.Fatal("the model's pack has no reviewer spec-compliance to name again")
	}
	graph = bytes.Replace(graph, []byte("- id: spec-compliance\n"), []byte("- id: implement-quality\n"), 1)
	if err := os.WriteFile(filepath.Join(clash, "graph.yaml"), graph, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		dir  string
		want []string // the reviewers of the loop implement, as the file names them
	}{
		"the model's pack":         {model, []string{"spec-compliance", "quality"}},
		"reviewers named to clash": {clash, []string{"implement-quality", "quality"}},
	} {
		t.Run(name, func(t *testing.T) {
			v, err := graphmap.Build(c.dir)
			if err != nil {
				t.Fatal(err)
			}
			if !v.Verdict.Contract.OK {
				t.Fatalf("the contract refuses the pack: %s", v.Verdict.Contract.Refusal)
			}
			raw, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			view := filepath.Join(t.TempDir(), "view.json")
			if err := os.WriteFile(view, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			out, err := exec.Command(node, "-e", layOut, layout, view).Output()
			if err != nil {
				t.Fatalf("node: %v\n%s", err, out)
			}
			var got laidOut
			if err := json.Unmarshal(out, &got); err != nil {
				t.Fatalf("the layout's result: %v\n%s", err, out)
			}
			var reviewers []string
			each(v.Nodes, "", func(n schema.GraphViewNode, _ string) {
				if n.Kind != "loop" {
					return
				}
				for _, r := range n.Reviewers {
					reviewers = append(reviewers, r.ID)
					var boxes int
					for _, b := range got.Boxes {
						if b.ID == n.ID+"-"+r.ID && b.Parent == n.ID+"#reviewers" && b.Kind == schema.KindReviewer {
							boxes++
						}
					}
					if boxes != 1 {
						t.Errorf("the reviewer %s of loop %s has %d boxes named %s-%s in %s#reviewers, want 1", r.ID, n.ID, boxes, n.ID, r.ID, n.ID)
					}
				}
			})
			if !slices.Equal(reviewers, c.want) {
				t.Errorf("the view names the reviewers %v, want the ids of the file: %v", reviewers, c.want)
			}
			// A ref names a reviewer by its session key: the first reviewer reads the node spec.
			if key := "implement-" + c.want[0]; !slices.ContainsFunc(v.Refs, func(r schema.GraphViewRef) bool { return r.From == key && r.Kind == "input" }) {
				t.Errorf("no ref of the view is from the session key %s", key)
			}
			checked(t, node, "testdata/layout/run.js", layout, view)
			checked(t, node, "testdata/pick/run.js", layout, pick, view)
		})
	}
}

// rowsStore writes a store for the rows of a pick and gives its path: Gungnir's words whole (schema.About), so a
// sentence the test expects cannot drift from the contract's, one realm, and three of the roles the software graph
// names: one with all that factory.yaml may set, one with an agent and a model alone, and one with an agent and no
// model, as a scripted role has. The graph's other roles, reviewer among them, are not defined.
func rowsStore(t *testing.T) string {
	t.Helper()
	store := schema.GraphStore{
		GraphsDir: "/packs",
		Packs:     []schema.GraphStorePack{{Name: "software", Version: "0.1.0", Dir: "/packs/software"}},
		Roles: []schema.GraphStoreRole{
			{Name: "designer", Agent: "scripted", Model: ""},
			{Name: "implementer", Agent: "claude-code", Model: "sonnet"},
			{Name: "planner", Agent: "opencode", Model: "a-model", Reasoning: "low", Images: true, Inactivity: "5m"},
		},
		Realms: []schema.GraphStoreRealm{{Name: "midgard-react", Version: "1.0.0", Checks: []string{"lint", "test"}}},
		About:  schema.About(),
	}
	raw, err := json.Marshal(store)
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(schema.ContractGraphStore, raw); err != nil {
		t.Fatalf("the store of the test is no store: %v", err)
	}
	path := filepath.Join(t.TempDir(), "store.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// pickRow is a row of YggPick.rows, and pickHead what YggPick.head gives. Value is what the file or factory.yaml
// holds; Note is the page's own words where there is no such value.
type pickRow struct {
	Key, Value, About string
	Note              string
	Implied           bool
	Rows              []pickRow
	Opens             *struct{ Node, Realm string }
	Picks, Says       string
	Label             string
}

type pickHead struct{ ID, Kind, Lines, About string }

// row gives the one row with a key, or with a value when the rows have no keys, as the entries of an input.
func row(t *testing.T, rows []pickRow, name string) pickRow {
	t.Helper()
	var found []pickRow
	for _, r := range rows {
		if r.Key == name || (r.Key == "" && r.Value == name) {
			found = append(found, r)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d rows named %s, want 1, in %+v", len(found), name, rows)
	}
	return found[0]
}

const rowsOf = `const fs = require("fs"), vm = require("vm");
vm.runInThisContext(fs.readFileSync(process.argv[1], "utf8"));
vm.runInThisContext(fs.readFileSync(process.argv[2], "utf8"));
const view = JSON.parse(fs.readFileSync(process.argv[3], "utf8")), store = JSON.parse(fs.readFileSync(process.argv[4], "utf8"));
view.verdict.realm = process.argv[5];
const found = YggPick.index(view).get(process.argv[6]);
console.log(JSON.stringify({ head: YggPick.head(found, store), rows: YggPick.rows(found, view, store) }));`

// The fields of a pick explain themselves (spec §3.6, criterion 12): pick.js gives, for what is picked, a head with
// the kind's sentence and a row for each key with its sentence, the rows of the role, for each input the node it
// picks or the source's sentence, and what a prompt opens. testdata/pick/rows.js works the rows of every node and
// reviewer out again from the view and the store, for every view of the tests; then the rows of three picks of the
// software graph are held to what the file and Gungnir say. It runs where node is installed.
func TestPickRows(t *testing.T) {
	node := nodeOrSkip(t)
	layout, pick, store := pageScript(t, "layout.js"), pageScript(t, "pick.js"), rowsStore(t)
	for _, view := range viewFiles(t) {
		t.Run(filepath.Base(view), func(t *testing.T) {
			checked(t, node, "testdata/pick/rows.js", layout, pick, view, store)
		})
	}

	// rows gives the head and the rows of one pick of the software graph, checked with a realm or with none.
	rows := func(t *testing.T, key, realm string) (pickHead, []pickRow) {
		t.Helper()
		var said bytes.Buffer
		cmd := exec.Command(node, "-e", rowsOf, layout, pick, "testdata/views/software.json", store, realm, key)
		cmd.Stderr = &said
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("node: %v\n%s%s", err, out, said.Bytes())
		}
		var got struct {
			Head pickHead
			Rows []pickRow
		}
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatalf("the rows of %s: %v\n%s", key, err, out)
		}
		return got.Head, got.Rows
	}
	keys := func(rows []pickRow, implied bool) []string {
		var keys []string
		for _, r := range rows {
			if r.Implied == implied {
				keys = append(keys, r.Key)
			}
		}
		return keys
	}
	uiDesign := "The output of ui-design: ygg.ui/v1. " + schema.AboutContract("ygg.ui/v1")

	t.Run("an agent: design", func(t *testing.T) {
		head, got := rows(t, "design", "")
		if want := (pickHead{"design", "agent", "lines 19 to 27", schema.AboutKind("agent")}); head != want {
			t.Errorf("the head is %+v, want %+v", head, want)
		}
		if written := keys(got, false); !slices.Equal(written, []string{"role", "prompt", "scratch", "input", "output", "max_turns", "timeout"}) || len(keys(got, true)) != 0 {
			t.Fatalf("the rows are %v and, implied, %v; want the seven keys the file writes, in its order", written, keys(got, true))
		}
		for _, key := range []string{"role", "prompt", "scratch", "input", "max_turns", "timeout"} {
			if r := row(t, got, key); r.About == "" || r.About != schema.AboutField(key) {
				t.Errorf("%s has the sentence %q, want Gungnir's for the key: %q", key, r.About, schema.AboutField(key))
			}
		}
		if r := row(t, got, "max_turns"); r.Value != "30" || len(r.Rows) != 0 || r.Opens != nil || r.Picks != "" {
			t.Errorf("max_turns is %+v, want the value 30 and nothing under it", r)
		}
		role := row(t, got, "role")
		var settings []string
		for _, r := range role.Rows {
			settings = append(settings, r.Key+"="+r.Value+r.About)
		}
		if role.Value != `"planner"` || !slices.Equal(settings, []string{"agent=opencode", "model=a-model", "reasoning=low", "images=true", "inactivity=5m"}) {
			t.Errorf("role is %s with %v, want planner with what factory.yaml gives it", role.Value, settings)
		}
		prompt := row(t, got, "prompt")
		if prompt.Value != `"prompts/design.md"` || prompt.Opens == nil || prompt.Opens.Node != "design" || prompt.Opens.Realm != "" ||
			prompt.Says != "Open the prompt prompts/design.md" || prompt.Label != "prompts/design.md" {
			t.Errorf("prompt is %+v, want a row that opens the prompt of design", prompt)
		}
		input := row(t, got, "input")
		for i, source := range []string{"brief", "decisions", "rejection", "date"} {
			if len(input.Rows) != 4 {
				t.Fatalf("input has the rows %+v, want its four entries", input.Rows)
			}
			if r := input.Rows[i]; r.Value != source || r.About == "" || r.About != schema.AboutSource(source) || r.Picks != "" || r.Says != "" {
				t.Errorf("the entry %d of input is %+v, want the source %s with its sentence, and no pick", i, r, source)
			}
		}
		if r := row(t, got, "output"); r.Value != `"ygg.design/v1"` || r.About == "" || r.About != schema.AboutContract("ygg.design/v1") {
			t.Errorf("output is %+v, want the sentence of its contract", r)
		}
	})

	t.Run("an input that is a node: spec reads design", func(t *testing.T) {
		_, got := rows(t, "spec", "")
		want := "The output of design: ygg.design/v1. " + schema.AboutContract("ygg.design/v1")
		if r := row(t, row(t, got, "input").Rows, "design"); r.Picks != "design" || r.Says != "Pick the node design" || r.About != want {
			t.Errorf("the entry design is %+v, want a pick of design with the sentence %q", r, want)
		}
	})

	t.Run("a loop with the realm of its leaf: implement", func(t *testing.T) {
		head, got := rows(t, "implement", "")
		if want := (pickHead{"implement", "loop", "lines 168 to 199", schema.AboutKind("loop")}); head != want {
			t.Errorf("the head is %+v, want %+v", head, want)
		}
		if written, implied := keys(got, false), keys(got, true); slices.Contains(written, "prompt") || !slices.Equal(implied, []string{"prompt"}) {
			t.Fatalf("the rows are %v and, implied, %v; want a prompt the file does not write", written, implied)
		}
		prompt := row(t, got, "prompt")
		if prompt.Opens != nil || prompt.Says != "" || !strings.Contains(prompt.Note, "leaf's realm") || !strings.Contains(prompt.Note, "realm preview") ||
			prompt.About == "" || prompt.About != schema.AboutField("realm") {
			t.Errorf("with no realm, prompt is %+v, want a row that opens nothing and says to pick a realm in the realm preview", prompt)
		}
		// The file holds no prompt for this loop: what the row says is the page's own words, a note, and no value.
		if prompt.Value != "" {
			t.Errorf("with no realm, prompt has the value %q, want none: the sentence is the page's, a note", prompt.Value)
		}
		role := row(t, got, "role")
		if len(role.Rows) != 2 || role.Rows[0].Key+"="+role.Rows[0].Value != "agent=claude-code" || role.Rows[1].Key+"="+role.Rows[1].Value != "model=sonnet" {
			t.Errorf("role has the rows %+v, want the agent and the model alone", role.Rows)
		}
		input := row(t, got, "input").Rows
		if r := row(t, input, "ui-design"); r.Picks != "ui-design" || r.Says != "Pick the node ui-design" || r.About != uiDesign {
			t.Errorf("the entry ui-design is %+v, want a pick of the fanout with what it assembles: %q", r, uiDesign)
		}
		for _, source := range []string{"task", "open_findings", "check_results", "rejection", "refusal"} {
			if r := row(t, input, source); r.Picks != "" || r.About == "" || r.About != schema.AboutSource(source) {
				t.Errorf("the entry %s is %+v, want the source's sentence and no pick", source, r)
			}
		}

		_, got = rows(t, "implement", "midgard-react")
		prompt = row(t, got, "prompt")
		if !prompt.Implied || prompt.Opens == nil || prompt.Opens.Node != "implement" || prompt.Opens.Realm != "midgard-react" || prompt.Value != "" ||
			!strings.Contains(prompt.Note, "midgard-react") || !strings.HasPrefix(prompt.Says, "Open ") || !strings.Contains(prompt.Says, "midgard-react") ||
			!strings.Contains(prompt.Label, "midgard-react") {
			t.Errorf("with the realm midgard-react, prompt is %+v, want a row that opens that realm's prompt", prompt)
		}
	})

	t.Run("a role with no model: ui-screen", func(t *testing.T) {
		_, got := rows(t, "ui-screen", "")
		role := row(t, got, "role")
		if len(role.Rows) != 2 || role.Rows[0].Key+"="+role.Rows[0].Value+role.Rows[0].Note != "agent=scripted" {
			t.Fatalf("role has the rows %+v, want the agent and the model", role.Rows)
		}
		if model := role.Rows[1]; model.Key != "model" || model.Value != "" || model.Note != "no model" {
			t.Errorf("the model of a role that has none is %+v, want the key model with no value and the note \"no model\"", model)
		}
	})

	t.Run("a reviewer of a loop: quality", func(t *testing.T) {
		head, got := rows(t, "implement-quality", "")
		if want := (pickHead{"implement-quality", "reviewer of loop implement", "lines 193 to 199", schema.AboutKind(schema.KindReviewer)}); head != want {
			t.Errorf("the head is %+v, want %+v", head, want)
		}
		role := row(t, got, "role")
		if len(role.Rows) != 1 || role.Rows[0].Note != "factory.yaml defines no role named reviewer." || role.Rows[0].Value != "" || role.Rows[0].Key != "" {
			t.Errorf("role has the rows %+v, want one whose note says factory.yaml defines no such role, with no key and no value", role.Rows)
		}
		if r := row(t, got, "prompt"); r.Opens == nil || r.Opens.Node != "implement-quality" || r.Opens.Realm != "" || r.Label != "prompts/reviewer-quality.md" {
			t.Errorf("prompt is %+v, want a row that opens the prompt of the session implement-quality", r)
		}
		input := row(t, got, "input").Rows
		if r := row(t, input, "ui-design"); r.Picks != "ui-design" || r.About != uiDesign {
			t.Errorf("the entry ui-design is %+v, want a pick of the fanout", r)
		}
		if r := row(t, input, "change"); r.Picks != "" || r.About != schema.AboutSource("change") {
			t.Errorf("the entry change is %+v, want the source's sentence", r)
		}
		if r := row(t, got, "output"); r.About == "" || r.About != schema.AboutContract("ygg.review/v1") {
			t.Errorf("output is %+v, want the sentence of its contract", r)
		}
	})
}

// realmStoreFile writes a store with these realms and gives its path.
func realmStoreFile(t *testing.T, realms []schema.GraphStoreRealm) string {
	t.Helper()
	raw, err := json.Marshal(schema.GraphStore{
		GraphsDir: "/packs",
		Packs:     []schema.GraphStorePack{{Name: "software", Version: "0.1.0", Dir: "/packs/software"}},
		Roles:     []schema.GraphStoreRole{},
		Realms:    realms,
		About:     schema.About(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(schema.ContractGraphStore, raw); err != nil {
		t.Fatalf("the store of the test is no store: %v", err)
	}
	path := filepath.Join(t.TempDir(), "store.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// The realm preview says what it does (spec §3.6): a line for the picker, a notice with the realm and the checks
// of each loop with realm: leaf, and a sentence for a picker with no realm. pick.js gives the words and the choices;
// testdata/pick/realm.js works them out again from the view and the store. It runs where node is installed.
func TestRealmNotice(t *testing.T) {
	node := nodeOrSkip(t)
	layout, pick := pageScript(t, "layout.js"), pageScript(t, "pick.js")
	store := realmStoreFile(t, []schema.GraphStoreRealm{
		{Name: "helheim-go", Version: "1.0.0", Checks: []string{"static", "unit", "tdd", "contract", "deps", "security", "authz", "integration"}},
		{Name: "niflheim-local", Version: "1.0.0", Checks: []string{}},
	})
	empty := realmStoreFile(t, []schema.GraphStoreRealm{})
	check := func(view, store, realm string) func(t *testing.T) {
		return func(t *testing.T) { checked(t, node, "testdata/pick/realm.js", layout, pick, view, store, realm) }
	}
	helheim := "testdata/views/software-helheim-go.json"
	t.Run("software with helheim-go", check(helheim, store, "-"))
	t.Run("a realm of no checks", check(helheim, store, "niflheim-local"))
	t.Run("a realm the store lacks", check(helheim, store, "midgard-react"))
	t.Run("a graph with no loop of realm leaf", check("testdata/views/gate-after-reviewer.json", store, "helheim-go"))
	t.Run("a graph with no realm picked", check("testdata/views/software.json", store, "-"))
	t.Run("a loop inside a foreach", check("testdata/views/all-kinds.json", store, "helheim-go"))
	t.Run("a store with no realm", check(helheim, empty, "-"))

	// The notice of software with helheim-go, as the page draws it.
	var said bytes.Buffer
	cmd := exec.Command(node, "-e", `const fs = require("fs"), vm = require("vm");
vm.runInThisContext(fs.readFileSync(process.argv[1], "utf8"));
vm.runInThisContext(fs.readFileSync(process.argv[2], "utf8"));
const view = JSON.parse(fs.readFileSync(process.argv[3], "utf8")), store = JSON.parse(fs.readFileSync(process.argv[4], "utf8"));
console.log(JSON.stringify(YggPick.realmNotice(view, store)));`, layout, pick, helheim, store)
	cmd.Stderr = &said
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("node: %v\n%s%s", err, out, said.Bytes())
	}
	var got struct {
		Realm string
		Loops []struct {
			ID     string
			Checks []string
		}
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("the notice: %v\n%s", err, out)
	}
	want := []string{"static", "unit", "tdd", "contract", "deps", "security", "authz", "integration"}
	if got.Realm != "helheim-go" || len(got.Loops) != 1 || got.Loops[0].ID != "implement" || !slices.Equal(got.Loops[0].Checks, want) {
		t.Errorf("the notice of software with helheim-go is %s, want the realm helheim-go and the loop implement with %v", out, want)
	}
}

// The legend has an entry for every look a box of the map can have and for every kind of arrow (spec §3.6, criterion
// 15): testdata/pick/legend.js lays out every view, asks pick.js for the look of every box (YggPick.about) and of
// every arrow (YggPick.arrowLook), and fails on a look that YggPick.legend does not name. The page draws a box and an
// arrow from those two and decides neither look itself (TestPageDrawsArrowsAsPickSays holds that for an arrow), so a
// look the map gains is a look this test sees. The sentence of a node kind is the store's, whole. And it has an entry
// for each of the eight states a node of a run has (watch spec §3.10), which this test reads from the enum of the
// contract ygg.run-view/v1: the look of a state's mark, named with the word the map writes beside it
// (YggWatch.markWord). It runs where node is installed.
func TestLegendHoldsEveryLook(t *testing.T) {
	node := nodeOrSkip(t)
	layout, pick, watch, store := pageScript(t, "layout.js"), pageScript(t, "pick.js"), pageScript(t, "watch.js"), rowsStore(t)
	states := nodeStates(t)
	if len(states) != 8 {
		t.Fatalf("the contract gives a node %d states %v, want the eight of watch spec §7", len(states), states)
	}
	args := append([]string{layout, pick, watch, store, strings.Join(states, ",")}, viewFiles(t)...)
	said := checked(t, node, "testdata/pick/legend.js", args...)
	if !strings.Contains(said, "and the 8 states of a run") {
		t.Errorf("the checker says %q: it checked no state of a run", said)
	}
}

// nodeStates are the states of a node of a run view, as the enum of the contract's schema gives them.
func nodeStates(t *testing.T) []string {
	t.Helper()
	name, ok := schema.ContractRunView.SchemaFile()
	if !ok {
		t.Fatal("ygg.run-view/v1 has no schema file")
	}
	b, err := fs.ReadFile(schema.SchemaFS(), name)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Defs map[string]struct {
			Properties map[string]struct {
				Enum []string `json:"enum"`
			} `json:"properties"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Defs["node"].Properties["state"].Enum
}

// closedCheck runs testdata/layout/closed.js in one of its modes on every view the layout is tested on, and holds what
// it says of the views that have top-level frames to close: the three the page is checked on by hand (all-kinds, large
// and the view of the software graph), odd.json, which has a loop at the top level and arrows that cross the edge of
// a frame, and keys.json, whose top-level loop has a reviewer an arrow ends at.
func closedCheck(t *testing.T, mode string, want map[string]string) {
	t.Helper()
	node := nodeOrSkip(t)
	layout := pageScript(t, "layout.js")
	said := map[string]string{}
	for _, view := range viewFiles(t) {
		t.Run(filepath.Base(view), func(t *testing.T) {
			said[filepath.Base(view)] = checked(t, node, "testdata/layout/closed.js", layout, view, mode)
		})
	}
	for view, words := range want {
		if !strings.Contains(said[view], words) {
			t.Errorf("of %s the checker says %q, want it to say %q: the view holds what the check is for", view, said[view], words)
		}
	}
}

// A closed top-level frame is one box (spec §3.6, criterion 14): layout(view, closed) gives each frame named in
// closed one box of its own kind with closed: true, 176 by 64, and no box for anything it holds; every other box is
// there as it was, no two boxes overlap, and the top level is still one row. The result is the same on a second run
// and for the same frames in another order. testdata/layout/closed.js closes each top-level frame alone and all of
// them together. It runs where node is installed.
func TestClosedFrameIsOneBox(t *testing.T) {
	closedCheck(t, "boxes", map[string]string{
		"all-kinds.json": "ok: 2 top-level frames, 3 closings",
		"large.json":     "ok: 2 top-level frames, 3 closings",
		"software.json":  "ok: 2 top-level frames, 3 closings",
		"odd.json":       "ok: 3 top-level frames, 4 closings",
		"keys.json":      "ok: 1 top-level frames, 1 closings",
	})
}

// An arrow that crosses the edge of a closed frame ends at the frame's box, an arrow with both ends inside it is not
// in the result, and two arrows that become the same are one (spec §3.6, criterion 14). The checker works the arrows
// out from those of the open layout, on each view and on a copy of it with refs that cross each frame's edge both
// ways, two of one kind to two nodes inside, and refs that stay inside; it fails when a view with a frame gave it no
// arrow to move and none to make one. Of the views as they are, odd.json and keys.json have arrows that cross. It
// runs where node is installed.
func TestArrowsOfAClosedFrameEndAtItsBox(t *testing.T) {
	closedCheck(t, "arrows", map[string]string{
		"all-kinds.json": "ok: 2 top-level frames, 3 closings",
		"large.json":     "ok: 2 top-level frames, 3 closings",
		"software.json":  "ok: 2 top-level frames, 3 closings",
		"odd.json":       "ok: 3 top-level frames, 4 closings",
		"keys.json":      "ok: 1 top-level frames, 1 closings",
	})
}

// With no closed the layout is what it was (spec §3.6, criterion 14): layout(view), layout(view, []),
// layout(view, undefined), layout(view, null) and a list of ids that are no top-level frame give one result, compared
// whole, for every view, and no box of it has a field more. The other tests of the layout call layout(view) and pass
// unchanged. And a top-level frame named in the list does change the result, so the list is read. It runs where node
// is installed.
func TestNoClosedIsTheLayoutAsBefore(t *testing.T) {
	closedCheck(t, "as-before", map[string]string{
		"all-kinds.json":           "2 top-level frames change it",
		"large.json":               "2 top-level frames change it",
		"software.json":            "2 top-level frames change it",
		"odd.json":                 "3 top-level frames change it",
		"keys.json":                "1 top-level frames change it",
		"gate-after-reviewer.json": "0 top-level frames change it",
		"refused.json":             "0 top-level frames change it",
	})
}

// madeViews writes the views made for the stages, beside the fixtures, and gives their paths by name. Each holds what
// no fixture holds:
//
//   - back.json: a gate that sends the work back into an earlier stage (g3 to a) joins the latest stage.
//   - nothing-before.json: a gate first in the row, a gate whose reruns names no node, and one that names itself:
//     none makes a stage.
//   - no-gate.json: a view with no gate has no stage.
//   - crossing.json: a node of a later range (r) that reviews a node of an earlier stage (a) is in that stage, and a
//     ref from the later stage's gate to it crosses between the two stages.
func madeViews(t *testing.T) map[string]string {
	t.Helper()
	node := func(id, kind string) string {
		return fmt.Sprintf(`{"id": %q, "kind": %q, "line": 1, "end_line": 1, "fields": []}`, id, kind)
	}
	ref := func(from, to, kind string) string {
		return fmt.Sprintf(`{"from": %q, "to": %q, "kind": %q}`, from, to, kind)
	}
	view := func(nodes, refs []string) string {
		return `{"nodes": [` + strings.Join(nodes, ", ") + `], "refs": [` + strings.Join(refs, ", ") + `]}`
	}
	made := map[string]string{
		"back.json": view(
			[]string{node("a", "agent"), node("g1", "gate"), node("b", "agent"), node("g2", "gate"), node("c", "publish"), node("g3", "gate"), node("d", "agent")},
			[]string{ref("g1", "a", "reruns"), ref("g2", "b", "reruns"), ref("g3", "a", "reruns"), ref("d", "c", "back_to")}),
		"nothing-before.json": view(
			[]string{node("g0", "gate"), node("a", "agent"), node("g1", "gate"), node("b", "agent"), node("g2", "gate")},
			[]string{ref("g0", "a", "reruns"), ref("g1", "no-such-node", "reruns"), ref("g2", "g2", "reruns"), ref("b", "a", "back_to")}),
		"no-gate.json": view(
			[]string{node("a", "agent"), node("b", "agent"), node("c", "publish")},
			[]string{ref("b", "a", "reviews"), ref("c", "a", "back_to")}),
		"crossing.json": view(
			[]string{node("a", "agent"), node("g1", "gate"), node("b", "agent"), node("r", "agent"), node("g2", "gate")},
			[]string{ref("g1", "a", "reruns"), ref("r", "a", "reviews"), ref("g2", "b", "reruns"), ref("g2", "r", "deviation_from")}),
	}
	dir := t.TempDir()
	paths := map[string]string{}
	for name, text := range made {
		paths[name] = filepath.Join(dir, name)
		if err := os.WriteFile(paths[name], []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return paths
}

// stageViews are the fixtures and the made views, by name.
func stageViews(t *testing.T) map[string]string {
	t.Helper()
	views := madeViews(t)
	for _, view := range viewFiles(t) {
		views[filepath.Base(view)] = view
	}
	return views
}

// stagesCheck runs testdata/layout/stages.js in one of its modes on the fixtures and the made views, and holds what it
// says of some of them.
func stagesCheck(t *testing.T, want map[string]string, mode ...string) {
	t.Helper()
	node := nodeOrSkip(t)
	layout := pageScript(t, "layout.js")
	said := map[string]string{}
	for name, view := range stageViews(t) {
		t.Run(name, func(t *testing.T) {
			said[name] = checked(t, node, "testdata/layout/stages.js", append([]string{layout, view}, mode...)...)
		})
	}
	for view, words := range want {
		if !strings.Contains(said[view], words) {
			t.Errorf("of %s the checker says %q, want it to say %q", view, said[view], words)
		}
	}
}

const stagesSaid = `const fs = require("fs");
require("vm").runInThisContext(fs.readFileSync(process.argv[1], "utf8"));
const got = YggLayout.layout(JSON.parse(fs.readFileSync(process.argv[2], "utf8")));
console.log(JSON.stringify(got.stages.map((s) => [s.id, s.name, s.gate].concat(s.nodes))));`

// A view has stages (spec §3.6, criterion 17): one for each gate that sends the work back to a node before it, from
// that node, or from the node it hangs under when it reviews one (ruling A), up to the start of the next stage; the
// last ends at its last gate. A node that reviews a node is in that node's stage (ruling B). A gate that sends the work
// back into an earlier stage joins the latest one; a gate with no top-level node before it to send the work back to
// has none. testdata/layout/stages.js works the stages out again from the view, for every fixture and every made view,
// and holds the result's list with nothing closed and with stages and frames closed. Then the stages of some views are
// held as they are: the four of voluspa/software, with tasks, grade and retro in none. It runs where node is installed.
func TestStagesOfAView(t *testing.T) {
	stagesCheck(t, map[string]string{"software.json": "ok: 4 stages, 19 nodes in them", "large.json": "ok: 51 stages", "refused.json": "ok: 0 stages"}, "rule")
	node := nodeOrSkip(t)
	layout := pageScript(t, "layout.js")
	views := stageViews(t)
	for view, want := range map[string][][]string{
		"software.json": {
			{"design-gate#stage", "design", "design-gate", "design", "design-gate", "design-docs"},
			{"spec-gate#stage", "spec", "spec-gate", "spec", "conformance", "spec-gate", "spec-docs"},
			{"ui-gate#stage", "ui", "ui-gate", "ui-outline", "ui-recipes", "ui-design", "ui-gate", "ui-docs"},
			{"plan-gate#stage", "plan", "plan-gate", "plan", "reuse-review", "plan-docs", "reuse-docs", "ready", "leaves", "plan-gate"},
		},
		// The gate's implied reruns names the reviewer conformance, which hangs under spec: the stage starts at spec.
		"gate-after-reviewer.json": {{"spec-gate#stage", "spec", "spec-gate", "spec", "conformance", "spec-gate"}},
		"keys.json":                {{"check#stage", "check", "check", "implement", "check"}},
		"odd.json":                 {{"under-last#stage", "under-last", "under-last", "last", "under-last"}},
		"refused.json":             {},
		"back.json":                {{"g1#stage", "g1", "g1", "a", "g1"}, {"g2#stage", "g2", "g2", "b", "g2", "c", "g3"}},
		"nothing-before.json":      {},
		"no-gate.json":             {},
		"crossing.json":            {{"g1#stage", "g1", "g1", "a", "g1", "r"}, {"g2#stage", "g2", "g2", "b", "g2"}},
	} {
		t.Run("the stages of "+view, func(t *testing.T) {
			var said bytes.Buffer
			cmd := exec.Command(node, "-e", stagesSaid, layout, views[view])
			cmd.Stderr = &said
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("node: %v\n%s%s", err, out, said.Bytes())
			}
			var got [][]string
			if err := json.Unmarshal(out, &got); err != nil {
				t.Fatalf("the stages of %s: %v\n%s", view, err, out)
			}
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("the stages of %s are %v, want %v", view, got, want)
			}
		})
	}
}

// A closed stage is one box (spec §3.6, criterion 17): layout(view, closed) gives each stage named in closed one box of
// the kind stage with closed: true, 176 by 64, in the place of its columns, and no box for anything it holds, a frame
// among its nodes either, even with that frame's id in closed. Its arrows end at its box as a closed frame's do
// (criterion 14). testdata/layout/stages.js closes each stage alone, with its frames, all of them, and all with every
// top-level frame, on each view and on a copy with refs that cross each stage's edge. It runs where node is installed.
func TestClosedStageIsOneBox(t *testing.T) {
	stagesCheck(t, map[string]string{
		"software.json":            "ok: 4 stages, 7 closings",
		"keys.json":                "ok: 1 stages, 3 closings",
		"gate-after-reviewer.json": "ok: 1 stages, 2 closings",
		"crossing.json":            "ok: 2 stages, 4 closings",
	}, "closed")
}

// STAGE_PAD is how far the mark of an open stage reaches past its rectangle at each side, as page.js draws it.
var jsStagePad = regexp.MustCompile(`(?m)^var STAGE_PAD = (\d+);`)

// An open stage moves no box (ruling 6): with nothing closed the layout of every fixture is, as JSON, what it was before
// stages (testdata/layout/open-digests.json holds a digest of each, made with the layout.js of the commit before them:
// make it again only for a change that means to move a box). And the mark of an open stage keeps clear: its column, as
// wide as page.js draws its outline (STAGE_PAD more at each side), holds no box that is not the stage's, and two open
// stages' columns do not touch, with every stage open and with one open among closed ones. It runs where node is
// installed.
func TestOpenStagesMoveNoBox(t *testing.T) {
	m := jsStagePad.FindStringSubmatch(string(read(t, "page.js")))
	if m == nil {
		t.Fatal("page.js has no var STAGE_PAD: the room of a stage's mark at each side")
	}
	stagesCheck(t, map[string]string{
		"software.json":            "ok: 4 stages, the layout as before stages, 8 open stages keep clear by " + m[1],
		"gate-after-reviewer.json": "the layout as before stages",
		"large.json":               "the layout as before stages",
		"crossing.json":            "ok: 2 stages",
	}, "open", "testdata/layout/open-digests.json", m[1])
}

const stageWordsOf = `const fs = require("fs"), vm = require("vm");
vm.runInThisContext(fs.readFileSync(process.argv[1], "utf8"));
vm.runInThisContext(fs.readFileSync(process.argv[2], "utf8"));
const view = JSON.parse(fs.readFileSync(process.argv[3], "utf8"));
const plan = YggLayout.layout(view, YggLayout.layout(view).stages.map((s) => s.id));
const boxes = plan.boxes.filter((box) => box.kind === "stage");
console.log(JSON.stringify(boxes.map((box) => { const what = YggPick.about(box, undefined, view, [], plan.stages); return [box.id, what.holds, what.says]; })));`

// What a closed stage says (spec §3.6): its name, the word stage, and what it holds, counted as a frame's words are but
// of its top-level nodes alone (ruling 3), with that it is closed for a screen reader. testdata/pick/holds.js works
// the words of every stage out again, with what else pick.js decides of them, on the made views here and on every
// fixture in TestHoldsWords. Then the words of the stages of voluspa/software and two more views are held. It runs
// where node is installed.
func TestHoldsWordsOfAStage(t *testing.T) {
	node := nodeOrSkip(t)
	layout, pick := pageScript(t, "layout.js"), pageScript(t, "pick.js")
	views := stageViews(t)
	for name, view := range madeViews(t) {
		t.Run(name, func(t *testing.T) {
			checked(t, node, "testdata/pick/holds.js", layout, pick, view)
		})
	}
	for view, want := range map[string][][3]string{
		"software.json": {
			{"design-gate#stage", "3 nodes: 1 gate", "stage design, closed, holds 3 nodes: 1 gate"},
			{"spec-gate#stage", "4 nodes: 1 gate", "stage spec, closed, holds 4 nodes: 1 gate"},
			{"ui-gate#stage", "5 nodes: 1 fanout, 1 gate", "stage ui, closed, holds 5 nodes: 1 fanout, 1 gate"},
			{"plan-gate#stage", "7 nodes: 1 gate", "stage plan, closed, holds 7 nodes: 1 gate"},
		},
		"keys.json":     {{"check#stage", "2 nodes: 1 loop, 1 gate", "stage check, closed, holds 2 nodes: 1 loop, 1 gate"}},
		"crossing.json": {{"g1#stage", "3 nodes: 1 gate", "stage g1, closed, holds 3 nodes: 1 gate"}, {"g2#stage", "2 nodes: 1 gate", "stage g2, closed, holds 2 nodes: 1 gate"}},
	} {
		t.Run("the words of "+view, func(t *testing.T) {
			var said bytes.Buffer
			cmd := exec.Command(node, "-e", stageWordsOf, layout, pick, views[view])
			cmd.Stderr = &said
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("node: %v\n%s%s", err, out, said.Bytes())
			}
			var got [][3]string
			if err := json.Unmarshal(out, &got); err != nil {
				t.Fatalf("the closed stages of %s: %v\n%s", view, err, out)
			}
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("the closed stages of %s say %v, want %v", view, got, want)
			}
		})
	}
}

const holdsOf = `const fs = require("fs"), vm = require("vm");
vm.runInThisContext(fs.readFileSync(process.argv[1], "utf8"));
vm.runInThisContext(fs.readFileSync(process.argv[2], "utf8"));
const view = JSON.parse(fs.readFileSync(process.argv[3], "utf8")), found = YggPick.index(view), frames = YggPick.frames(view);
const boxes = YggLayout.layout(view, frames).boxes.filter((box) => box.closed);
console.log(JSON.stringify(boxes.map((box) => { const what = YggPick.about(box, found.get(box.id), view, []); return [box.id, what.holds, what.says]; })));`

// What a closed frame says it holds (spec §3.6): pick.js gives the words, and the page writes them. A foreach or a
// fanout says the number of the nodes of its body at every depth and, of them, the frames, the loops and the gates; a
// loop says the number of its reviewers. testdata/pick/holds.js works the words of every node of every view out
// again, with what else pick.js decides for the two levels: the top-level frames, the frame that holds each id, the
// look and the name of a closed frame, the name of the button that closes an open one, the names of Overview and
// Details, and which frames a view starts closed with. Then the words of the frames are held, as they are written on
// the map: the software graph's two, a frame with one node (ui-design), frames with a frame inside (a loop, a
// fanout), a frame with nothing, and loops with reviewers and with none. It runs where node is installed.
func TestHoldsWords(t *testing.T) {
	node := nodeOrSkip(t)
	layout, pick := pageScript(t, "layout.js"), pageScript(t, "pick.js")
	for _, view := range viewFiles(t) {
		t.Run(filepath.Base(view), func(t *testing.T) {
			checked(t, node, "testdata/pick/holds.js", layout, pick, view)
		})
	}
	for view, want := range map[string][][3]string{
		"software.json": {
			{"ui-design", "1 node", "fanout ui-design over ui-outline, closed, holds 1 node"},
			{"tasks", "7 nodes: 1 loop, 4 gates", "foreach tasks over tasks, closed, holds 7 nodes: 1 loop, 4 gates"},
		},
		"all-kinds.json": {{"ui-design", "2 nodes", ""}, {"tasks", "4 nodes: 1 loop, 1 gate", ""}},
		"large.json":     {{"ui-design", "2 nodes", ""}, {"tasks", "6 nodes: 1 loop, 3 gates", ""}},
		"odd.json":       {{"empty", "no nodes", ""}, {"bare", "no reviewers", "loop bare, findings, closed, holds no reviewers"}, {"outer", "6 nodes: 1 fanout, 1 gate", ""}},
		"keys.json":      {{"implement", "3 reviewers", ""}},
	} {
		t.Run("the words of "+view, func(t *testing.T) {
			var said bytes.Buffer
			cmd := exec.Command(node, "-e", holdsOf, layout, pick, filepath.Join("testdata/views", view))
			cmd.Stderr = &said
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("node: %v\n%s%s", err, out, said.Bytes())
			}
			var got [][3]string
			if err := json.Unmarshal(out, &got); err != nil {
				t.Fatalf("the closed frames of %s: %v\n%s", view, err, out)
			}
			if len(got) != len(want) {
				t.Fatalf("%s has the closed frames %v, want %d of them", view, got, len(want))
			}
			for i, w := range want {
				if got[i][0] != w[0] || got[i][1] != w[1] {
					t.Errorf("the frame %s holds %q, want %s with %q", got[i][0], got[i][1], w[0], w[1])
				}
				if w[2] != "" && got[i][2] != w[2] {
					t.Errorf("the closed frame %s is named %q, want %q", w[0], got[i][2], w[2])
				}
			}
		})
	}
}
