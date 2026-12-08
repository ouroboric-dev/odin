package graphserve

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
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

// checked runs a checker of testdata on a view and fails unless it says ok.
func checked(t *testing.T, node, checker string, args ...string) {
	t.Helper()
	out, err := exec.Command(node, append([]string{checker}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s: node: %v\n%s", checker, err, out)
	}
	if !strings.HasPrefix(string(out), "ok: ") {
		t.Errorf("%s exits 0 and does not say ok:\n%s", checker, out)
	}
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
