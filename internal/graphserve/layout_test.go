package graphserve

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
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
