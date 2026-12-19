package graphserve

import (
	"bytes"
	"encoding/json"
	"fmt"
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
