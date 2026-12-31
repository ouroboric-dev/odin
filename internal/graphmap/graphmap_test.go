package graphmap

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
)

// build gives the view of the pack in dir and holds it to its contract: every view of these tests passes here.
func build(t *testing.T, dir string) *schema.GraphView {
	t.Helper()
	v, err := Build(dir)
	if err != nil {
		t.Fatalf("Build(%s): %v", dir, err)
	}
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(schema.ContractGraphView, raw); err != nil {
		t.Fatalf("the view of %s breaks its contract: %v", dir, err)
	}
	if _, err := schema.Decode[schema.GraphView](schema.ContractGraphView, raw); err != nil {
		t.Fatalf("the view of %s does not decode: %v", dir, err)
	}
	return v
}

// fixture is the folder of a pack of testdata.
func fixture(name string) string { return filepath.Join("testdata", name) }

// abs is the absolute path Build gives the contract's checks, so a test can ask them for the same words.
func abs(t *testing.T, path string) string {
	t.Helper()
	a, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// writePack writes a pack of its own into a new folder: the files by their path in the pack.
func writePack(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const smallPack = "name: small\nversion: 0.1.0\ngraph: graph.yaml\n"

// smallGraph is a graph the contract accepts when prompts/design.md names no input the node lacks.
const smallGraph = `name: small
version: 0.1.0
schema: 2
nodes:
  - id: design
    kind: agent
    role: planner
    prompt: prompts/design.md
    scratch: true
    input: [brief, rejection]
    output: ygg.design/v1
  - id: design-gate
    kind: gate
    gate: design
`

// each calls f for every node of a view: a node, then its reviewers, then its body.
func each(nodes []schema.GraphViewNode, f func(n schema.GraphViewNode)) {
	for _, n := range nodes {
		f(n)
		each(n.Reviewers, f)
		each(n.Body, f)
	}
}

// viewWalk lists "kind id" of every node of a view, in the order of each.
func viewWalk(nodes []schema.GraphViewNode) []string {
	var out []string
	each(nodes, func(n schema.GraphViewNode) { out = append(out, n.Kind+" "+n.ID) })
	return out
}

// graphWalk lists the same of a parsed graph: a node, then its reviewers, then its body.
func graphWalk(nodes []schema.Node) []string {
	var out []string
	for _, n := range nodes {
		out = append(out, string(n.Kind)+" "+n.ID)
		for _, r := range n.Reviewers {
			out = append(out, schema.KindReviewer+" "+r.ID)
		}
		out = append(out, graphWalk(n.Body)...)
	}
	return out
}

func TestBuildEveryNode(t *testing.T) {
	dir := fixture("all-kinds")
	v := build(t, dir)
	g, err := schema.LoadGraph(filepath.Join(dir, "graph.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	got, want := viewWalk(v.Nodes), graphWalk(g.Nodes)
	if !slices.Equal(got, want) {
		t.Errorf("the nodes of the view:\n%s\nthose of the parsed graph:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// The fixture holds what the brief asks of it: each kind, and a reviewer.
	kinds := map[string]bool{}
	for _, line := range got {
		kind, _, _ := strings.Cut(line, " ")
		kinds[kind] = true
	}
	for _, k := range []schema.NodeKind{schema.KindExec, schema.KindAgent, schema.KindGate, schema.KindMerge,
		schema.KindPointer, schema.KindLoop, schema.KindForeach, schema.KindPublish, schema.KindTasks, schema.KindInit,
		schema.KindFanout, schema.KindGrade, schema.KindReviewer} {
		if !kinds[string(k)] {
			t.Errorf("the fixture holds no node of kind %s", k)
		}
	}

	if want := (schema.GraphViewPack{Name: "all-kinds", Version: "0.1.0", Dir: abs(t, dir), DesignInput: true}); v.Pack != want {
		t.Errorf("pack = %+v, want %+v", v.Pack, want)
	}
	text, err := os.ReadFile(filepath.Join(dir, "graph.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if v.Text != string(text) {
		t.Error("text is not the bytes of graph.yaml")
	}
	if !v.Verdict.Contract.OK || v.Verdict.Contract.Refusal != "" {
		t.Errorf("contract = %+v, want accepted", v.Verdict.Contract)
	}
	if v.Verdict.Machine != nil || v.Verdict.Realm != "" {
		t.Errorf("the model gave a machine part or a realm: %+v", v.Verdict)
	}
}

func TestBuildRefs(t *testing.T) {
	v := build(t, fixture("all-kinds"))
	want := []schema.GraphViewRef{
		{From: "design-gate", To: "design", Kind: "reruns", Implied: true},
		{From: "design-docs", To: "design", Kind: "from"},
		{From: "spec", To: "design", Kind: "input"},
		{From: "conformance", To: "spec", Kind: "reviews"},
		{From: "conformance", To: "spec", Kind: "input"},
		{From: "conformance", To: "design", Kind: "input"},
		{From: "spec-gate", To: "spec", Kind: "reruns"},
		{From: "spec-gate", To: "conformance", Kind: "deviation_from"},
		{From: "outline", To: "spec", Kind: "input"},
		{From: "ui-design", To: "outline", Kind: "over"},
		{From: "screen", To: "outline", Kind: "input"},
		{From: "screen-review", To: "screen", Kind: "input"},
		{From: "plan", To: "spec", Kind: "input"},
		{From: "ready", To: "plan", Kind: "back_to"},
		{From: "ready", To: "plan", Kind: "from"},
		// leaves is an init node: its from is a file. tasks is a foreach: its over is the word tasks.
		{From: "implement", To: "plan", Kind: "input"},
		{From: "implement-spec-compliance", To: "spec", Kind: "input"},
		{From: "feature-gate", To: "implement", Kind: "reruns"},
		{From: "land", To: "implement", Kind: "back_to"},
		{From: "move", To: "implement", Kind: "back_to"},
	}
	if !slices.Equal(v.Refs, want) {
		t.Errorf("refs:\n%s\nwant:\n%s", refLines(v.Refs), refLines(want))
	}
}

func refLines(refs []schema.GraphViewRef) string {
	var b strings.Builder
	for _, r := range refs {
		fmt.Fprintf(&b, "  %s -> %s (%s, implied %v)\n", r.From, r.To, r.Kind, r.Implied)
	}
	return b.String()
}

// noText is the test's own rule for a line of the file that belongs to no node: it is blank, or holds only a
// comment.
func noText(line string) bool {
	s := strings.TrimSpace(line)
	return s == "" || strings.HasPrefix(s, "#")
}

func TestBuildLines(t *testing.T) {
	v := build(t, fixture("all-kinds"))
	lines := strings.Split(v.Text, "\n")

	// The lines of every node, read from the fixture by hand.
	want := map[string][2]int{
		"prepare": {7, 11}, "design": {14, 22}, "design-gate": {23, 25}, "design-docs": {26, 29}, "spec": {31, 40},
		"conformance": {41, 50}, "spec-gate": {51, 55}, "outline": {59, 65}, "ui-design": {66, 87}, "screen": {71, 77},
		"screen-review": {80, 86}, "plan": {89, 95}, "ready": {96, 100}, "leaves": {101, 103}, "tasks": {106, 146},
		"implement": {110, 131}, "spec-compliance": {117, 121}, "quality": {124, 130}, "feature-gate": {132, 135},
		"land": {136, 140}, "move": {141, 146}, "grade": {149, 150},
	}
	seen := 0
	each(v.Nodes, func(n schema.GraphViewNode) {
		seen++
		if got := [2]int{n.Line, n.EndLine}; got != want[n.ID] {
			t.Errorf("node %s spans lines %v, want %v", n.ID, got, want[n.ID])
		}
		// Line is the line of the node's dash. The id is on it, or on one of the lines of keys after it
		// (TestBuildLayouts holds a dash alone on its line); in this fixture every id is on the dash's line.
		if n.Line < 1 || n.Line > len(lines) || strings.TrimSpace(lines[n.Line-1]) != "- id: "+n.ID {
			t.Errorf("node %s: line %d does not hold its dash and its id", n.ID, n.Line)
		}
	})
	if seen != len(want) {
		t.Errorf("the view holds %d nodes, want %d", seen, len(want))
	}

	// The rule, for every list of siblings: a node ends on the line before the next one, without the blank lines
	// and the comments between them, and holds the nodes inside it.
	var siblings func(nodes []schema.GraphViewNode, first, last int)
	siblings = func(nodes []schema.GraphViewNode, first, last int) {
		for i, n := range nodes {
			if n.Line < first || n.EndLine > last || n.EndLine < n.Line {
				t.Errorf("node %s spans %d to %d, outside %d to %d", n.ID, n.Line, n.EndLine, first, last)
				continue
			}
			if i+1 < len(nodes) {
				end := nodes[i+1].Line - 1
				for end > n.Line && noText(lines[end-1]) {
					end--
				}
				if n.EndLine != end {
					t.Errorf("node %s ends on line %d, want %d: the line before %s, less blank lines and comments", n.ID, n.EndLine, end, nodes[i+1].ID)
				}
			}
			if noText(lines[n.EndLine-1]) {
				t.Errorf("node %s ends on line %d, which is blank or a comment", n.ID, n.EndLine)
			}
			siblings(n.Reviewers, n.Line+1, n.EndLine)
			siblings(n.Body, n.Line+1, n.EndLine)
		}
	}
	siblings(v.Nodes, 1, len(lines))
	for i := 1; i < len(v.Nodes); i++ {
		if a, b := v.Nodes[i-1], v.Nodes[i]; a.EndLine >= b.Line {
			t.Errorf("the lines of %s (to %d) and %s (from %d) overlap", a.ID, a.EndLine, b.ID, b.Line)
		}
	}
}

// Two values the fixtures do not hold. A line of a block scalar that starts with # is the scalar's text, not a
// comment between two nodes. A date without quotes is the text of the file, as the contract reads it.
func TestBuildBlockScalarAndDate(t *testing.T) {
	graph := `name: small
version: 0.1.0
schema: 2
nodes:
  - id: script
    kind: exec
    run:
      - sh
      - -c
      - |
        make

        # the last line of the script

  # A comment between the two nodes.
  - id: design
    kind: agent
    role: planner
    prompt: prompts/design.md
    scratch: true
    input: [brief]
    output: ygg.design/v1
  - id: stamp
    kind: exec
    run: [touch, 2026-01-01]
`
	v := build(t, writePack(t, map[string]string{"pack.yaml": smallPack, "graph.yaml": graph, "prompts/design.md": "Design it.\n"}))
	if !v.Verdict.Contract.OK || len(v.Nodes) != 3 {
		t.Fatalf("contract = %+v with %d nodes, want the graph accepted with 3", v.Verdict.Contract, len(v.Nodes))
	}
	for i, want := range [][2]int{{5, 13}, {16, 22}, {23, 25}} {
		if n := v.Nodes[i]; [2]int{n.Line, n.EndLine} != want {
			t.Errorf("node %s spans lines %d to %d, want %v", n.ID, n.Line, n.EndLine, want)
		}
	}
	if got, want := fieldLine(v.Nodes[0].Fields), `run=["sh","-c","make\n\n# the last line of the script\n"]`; got != want {
		t.Errorf("script: fields are %s, want %s", got, want)
	}
	if got, want := fieldLine(v.Nodes[2].Fields), `run=["touch","2026-01-01"]`; got != want {
		t.Errorf("stamp: fields are %s, want %s", got, want)
	}
}

// A loop that runs the scenarios and sets no scenarios_timeout shows the time limit Gungnir gives it, as it shows the
// attempts; one that sets it shows nothing implied of it (change binding-contract-and-scenarios, CS-T11c).
func TestBuildShowsTheImpliedScenariosTimeout(t *testing.T) {
	graph := `name: small
version: 0.1.0
schema: 2
nodes:
  - { id: plan, kind: agent, role: planner, prompt: prompts/plan.md, scratch: true, input: [rejection], output: ygg.plan/v1 }
  - { id: ready, kind: tasks, from: plan }
  - id: tasks
    kind: foreach
    over: tasks
    nodes:
      - { id: build, kind: loop, realm: leaf, role: implementer, scenarios: true, input: [task, scenarios, rejection], output: ygg.implement/v1 }
      - { id: timed, kind: loop, realm: leaf, role: implementer, scenarios: true, scenarios_timeout: 40m, input: [task, scenarios, rejection], output: ygg.implement/v1 }
      - { id: plain, kind: loop, realm: leaf, role: implementer, input: [task, rejection], output: ygg.implement/v1 }
`
	v := build(t, writePack(t, map[string]string{"pack.yaml": smallPack, "graph.yaml": graph, "prompts/plan.md": "Plan it.\n"}))
	if !v.Verdict.Contract.OK {
		t.Fatalf("contract = %+v, want the graph accepted", v.Verdict.Contract)
	}
	want := map[string]string{"build": `attempts=3; scenarios_timeout="15m"`, "timed": `attempts=3`, "plain": `attempts=3`}
	seen := 0
	each(v.Nodes, func(n schema.GraphViewNode) {
		if w, ok := want[n.ID]; ok {
			seen++
			if got := fieldLine(n.Implied); got != w {
				t.Errorf("node %s: implied is %q, want %q", n.ID, got, w)
			}
		}
	})
	if seen != len(want) {
		t.Errorf("the view holds %d of the loops, want %d", seen, len(want))
	}
}

// fieldLine writes fields as "key=value; key=value", the value as its JSON.
func fieldLine(fields []schema.GraphViewField) string {
	parts := make([]string, len(fields))
	for i, f := range fields {
		parts[i] = f.Key + "=" + string(f.Value)
	}
	return strings.Join(parts, "; ")
}

func TestBuildFields(t *testing.T) {
	v := build(t, fixture("all-kinds"))

	// The keys of every node in the file's order, read from the fixture by hand.
	keys := map[string]string{
		"prepare":         "run repo timeout",
		"design":          "role prompt scratch input output max_turns timeout",
		"design-gate":     "gate",
		"design-docs":     "from to",
		"spec":            "role prompt scratch input output",
		"conformance":     "role prompt scratch reviews input output timeout",
		"spec-gate":       "gate reruns deviation_from",
		"outline":         "role prompt scratch input output",
		"ui-design":       "over assemble parallel",
		"screen":          "role prompt scratch input output",
		"screen-review":   "role prompt scratch input output",
		"plan":            "role prompt scratch input output",
		"ready":           "from leaves back_to",
		"leaves":          "from",
		"tasks":           "over",
		"implement":       "realm role input output max_turns",
		"spec-compliance": "role prompt input output",
		"quality":         "role prompt skills input output timeout",
		"feature-gate":    "gate reruns",
		"land":            "realm back_to returns",
		"move":            "realm acceptance generated back_to",
		"grade":           "",
	}
	// What Gungnir sets for the nodes whose file does not; every other node has nothing implied.
	implied := map[string]string{
		"design-gate": `reruns="design"`,
		"ui-design":   `reviews=2`,
		"ready":       `returns=2`,
		"implement":   `attempts=3`,
		"move":        `returns=2`,
	}
	// The values of some nodes: each type of scalar, a flow list and a block list.
	values := map[string]string{
		"design":  `role="planner"; prompt="prompts/design.md"; scratch=true; input=["brief","decisions","rejection","date"]; output="ygg.design/v1"; max_turns=30; timeout="20m"`,
		"spec":    `role="planner"; prompt="prompts/spec.md"; scratch=true; input=["design","decisions","rejection"]; output="ygg.spec/v1"`,
		"move":    `realm="leaf"; acceptance=["accept"]; generated=["REPOS.md",".ygg/impact.json"]; back_to="implement"`,
		"quality": `role="reviewer"; prompt="prompts/reviewer-quality.md"; skills=["review-quality"]; input=["task","change","open_findings"]; output="ygg.review/v1"; timeout="10m"`,
		"land":    `realm="leaf"; back_to="implement"; returns=3`,
	}
	seen := 0
	each(v.Nodes, func(n schema.GraphViewNode) {
		seen++
		var got []string
		for _, f := range n.Fields {
			got = append(got, f.Key)
			if !json.Valid(f.Value) {
				t.Errorf("node %s: the value of %s is not JSON: %s", n.ID, f.Key, f.Value)
			}
		}
		want, known := keys[n.ID]
		if !known {
			t.Errorf("node %s is not in the test's list", n.ID)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("node %s: the keys of its fields are %q, want %q", n.ID, strings.Join(got, " "), want)
		}
		if n.Fields == nil {
			t.Errorf("node %s: fields is null, and the contract wants a list", n.ID)
		}
		if got := fieldLine(n.Implied); got != implied[n.ID] {
			t.Errorf("node %s: implied is %q, want %q", n.ID, got, implied[n.ID])
		}
		if want, ok := values[n.ID]; ok && fieldLine(n.Fields) != want {
			t.Errorf("node %s: fields are\n  %s\nwant\n  %s", n.ID, fieldLine(n.Fields), want)
		}
	})
	if seen != len(keys) {
		t.Errorf("the view holds %d nodes, want %d", seen, len(keys))
	}
}

func TestBuildRefusal(t *testing.T) {
	for _, name := range []string{"broken-yaml", "unknown-key"} {
		t.Run(name, func(t *testing.T) {
			dir := fixture(name)
			file := filepath.Join(abs(t, dir), "graph.yaml")
			text, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			_, refusal := schema.ParseGraph(file, text)
			if refusal == nil {
				t.Fatal("the contract accepts the fixture")
			}
			v := build(t, dir)
			if v.Verdict.Contract.OK {
				t.Error("contract.ok is true")
			}
			if v.Verdict.Contract.Refusal != refusal.Error() {
				t.Errorf("refusal:\n%s\nwant the words of ParseGraph:\n%s", v.Verdict.Contract.Refusal, refusal)
			}
			if v.Verdict.Machine != nil {
				t.Errorf("machine = %+v, want none after a contract that refused", v.Verdict.Machine)
			}
			if v.Text != string(text) {
				t.Error("text is not the bytes of graph.yaml")
			}
			if v.Nodes == nil || len(v.Nodes) != 0 || v.Refs == nil || len(v.Refs) != 0 {
				t.Errorf("nodes = %v and refs = %v, want two empty lists", v.Nodes, v.Refs)
			}
			if want := (schema.GraphViewPack{Name: name, Version: "0.1.0", Dir: abs(t, dir)}); v.Pack != want {
				t.Errorf("pack = %+v, want %+v", v.Pack, want)
			}
		})
	}
}

// The third check of the contract part: a prompt that names an input its node does not declare.
func TestBuildRefusalOfAPrompt(t *testing.T) {
	dir := writePack(t, map[string]string{"pack.yaml": smallPack, "graph.yaml": smallGraph,
		"prompts/design.md": "Read `decisions` first.\n"})
	g, err := schema.LoadGraph(filepath.Join(dir, "graph.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	refusal := g.CheckPrompts(dir)
	if refusal == nil {
		t.Fatal("the contract accepts the prompt")
	}
	v := build(t, dir)
	if v.Verdict.Contract.OK || v.Verdict.Contract.Refusal != refusal.Error() {
		t.Errorf("contract = %+v, want the refusal of CheckPrompts: %s", v.Verdict.Contract, refusal)
	}
	if v.Text != smallGraph || len(v.Nodes) != 0 || len(v.Refs) != 0 || v.Verdict.Machine != nil {
		t.Errorf("want the file in text, no nodes, no refs and no machine part; got %+v", v)
	}
}

// The first check of the contract part: a pack.yaml the contract refuses. The graph it names is not known, so the
// view has no text.
func TestBuildRefusalOfThePack(t *testing.T) {
	dir := writePack(t, map[string]string{"pack.yaml": smallPack + "colour: red\n", "graph.yaml": smallGraph,
		"prompts/design.md": "Design it.\n"})
	_, refusal := schema.LoadPack(dir)
	if refusal == nil {
		t.Fatal("the contract accepts the pack")
	}
	v := build(t, dir)
	if v.Verdict.Contract.OK || v.Verdict.Contract.Refusal != refusal.Error() {
		t.Errorf("contract = %+v, want the refusal of LoadPack: %s", v.Verdict.Contract, refusal)
	}
	if want := (schema.GraphViewPack{Dir: dir}); v.Pack != want {
		t.Errorf("pack = %+v, want %+v", v.Pack, want)
	}
	if v.Text != "" || len(v.Nodes) != 0 || len(v.Refs) != 0 || v.Verdict.Machine != nil {
		t.Errorf("want no text, no nodes, no refs and no machine part; got %+v", v)
	}
}

// A pack that cannot be read at all is an error, not a view.
func TestBuildUnreadable(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside.yaml")
	if err := os.WriteFile(outside, []byte(smallGraph), 0o644); err != nil {
		t.Fatal(err)
	}
	link := func(t *testing.T, target, name string) {
		t.Helper()
		if err := os.Symlink(target, name); err != nil {
			t.Fatal(err)
		}
	}
	fifo := func(t *testing.T, name string) {
		t.Helper()
		if err := syscall.Mkfifo(name, 0o600); err != nil {
			t.Skipf("this system makes no pipe here: %v", err)
		}
	}
	prompt := "Design it.\n"
	cases := []struct {
		name  string
		files map[string]string
		after func(t *testing.T, dir string) // what the pack gets after its files
		want  func(dir string) string        // the whole error
	}{
		{"no pack.yaml", map[string]string{"graph.yaml": smallGraph}, nil, func(dir string) string {
			return "open " + dir + "/pack.yaml: no such file or directory"
		}},
		{"no graph", map[string]string{"pack.yaml": "name: small\nversion: 0.1.0\n"}, nil, func(string) string {
			return "the pack small holds no graph"
		}},
		{"graph.yaml is a link out of the pack", map[string]string{"pack.yaml": smallPack, "prompts/design.md": prompt},
			func(t *testing.T, dir string) { link(t, outside, filepath.Join(dir, "graph.yaml")) },
			func(dir string) string {
				return dir + "/graph.yaml is a symbolic link: the graph editor reads only a regular file of the pack"
			}},
		{"graph.yaml is a link inside the pack", map[string]string{"pack.yaml": smallPack, "g.yaml": smallGraph, "prompts/design.md": prompt},
			func(t *testing.T, dir string) { link(t, "g.yaml", filepath.Join(dir, "graph.yaml")) },
			func(dir string) string {
				return dir + "/graph.yaml is a symbolic link: the graph editor reads only a regular file of the pack"
			}},
		{"graph.yaml is a folder", map[string]string{"pack.yaml": smallPack, "graph.yaml/x": ""}, nil, func(dir string) string {
			return dir + "/graph.yaml is a folder: the graph editor reads only a regular file of the pack"
		}},
		{"the graph is in a folder that is a link out of the pack",
			map[string]string{"pack.yaml": "name: small\nversion: 0.1.0\ngraph: sub/outside.yaml\n", "prompts/design.md": prompt},
			func(t *testing.T, dir string) { link(t, filepath.Dir(outside), filepath.Join(dir, "sub")) },
			func(dir string) string {
				return dir + "/sub is a symbolic link: the graph editor reads only a regular file of the pack"
			}},
		{"the graph is in a folder that is a link inside the pack",
			map[string]string{"pack.yaml": "name: small\nversion: 0.1.0\ngraph: sub/graph.yaml\n", "real/graph.yaml": smallGraph, "prompts/design.md": prompt},
			func(t *testing.T, dir string) { link(t, "real", filepath.Join(dir, "sub")) },
			func(dir string) string {
				return dir + "/sub is a symbolic link: the graph editor reads only a regular file of the pack"
			}},
		{"pack.yaml is a link", map[string]string{"real.yaml": smallPack, "graph.yaml": smallGraph, "prompts/design.md": prompt},
			func(t *testing.T, dir string) { link(t, "real.yaml", filepath.Join(dir, "pack.yaml")) },
			func(dir string) string {
				return dir + "/pack.yaml is a symbolic link: the graph editor reads only a regular file of the pack"
			}},
		// A pipe with no writer blocks whoever opens it: Build must refuse it unopened.
		{"graph.yaml is a pipe", map[string]string{"pack.yaml": smallPack, "prompts/design.md": prompt},
			func(t *testing.T, dir string) { fifo(t, filepath.Join(dir, "graph.yaml")) },
			func(dir string) string {
				return dir + "/graph.yaml is a pipe: the graph editor reads only a regular file of the pack"
			}},
		{"pack.yaml is a pipe", map[string]string{"graph.yaml": smallGraph, "prompts/design.md": prompt},
			func(t *testing.T, dir string) { fifo(t, filepath.Join(dir, "pack.yaml")) },
			func(dir string) string {
				return dir + "/pack.yaml is a pipe: the graph editor reads only a regular file of the pack"
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := writePack(t, c.files)
			if c.after != nil {
				c.after(t, dir)
			}
			// Build runs apart, so a Build that opens a pipe fails the test and does not hang it.
			done := make(chan error, 1)
			go func() {
				v, err := Build(dir)
				if err == nil {
					err = fmt.Errorf("Build gave a view, want an error: %+v", v)
				}
				done <- err
			}()
			select {
			case err := <-done:
				if err.Error() != c.want(dir) {
					t.Errorf("error = %v\nwant    %s", err, c.want(dir))
				}
			case <-time.After(5 * time.Second):
				t.Fatal("Build did not return in 5 seconds: it waits on a file it must not open")
			}
		})
	}
	absent := filepath.Join(t.TempDir(), "absent")
	if v, err := Build(absent); err == nil || err.Error() != "open "+absent+": no such file or directory" {
		t.Errorf("Build of a folder that is not there: view %+v, error %v", v, err)
	}
}

// A pack whose graph file is not there is still a pack: the view says why it has no map, in the words a run has
// for it.
func TestBuildRefusalOfAMissingGraph(t *testing.T) {
	dir := writePack(t, map[string]string{"pack.yaml": smallPack})
	v := build(t, dir)
	want := "open " + dir + "/graph.yaml: no such file or directory"
	if _, err := os.ReadFile(filepath.Join(dir, "graph.yaml")); err == nil || err.Error() != want {
		t.Fatalf("the read of a run fails with %v, and the test expects %s", err, want)
	}
	if v.Verdict.Contract.OK || v.Verdict.Contract.Refusal != want {
		t.Errorf("contract = %+v, want the refusal %s", v.Verdict.Contract, want)
	}
	if v.Pack.Name != "small" || v.Text != "" || len(v.Nodes) != 0 || len(v.Refs) != 0 || v.Verdict.Machine != nil {
		t.Errorf("want the pack's name, no text, no nodes, no refs and no machine part; got %+v", v)
	}
}

func TestBuildTooLarge(t *testing.T) {
	// A comment as long as the limit allows keeps the graph one the contract accepts.
	pad := func(size int) string {
		return smallGraph + "#" + strings.Repeat("x", size-len(smallGraph)-2) + "\n"
	}
	files := map[string]string{"pack.yaml": smallPack, "prompts/design.md": "Design it.\n"}

	files["graph.yaml"] = pad(MaxGraph)
	if v := build(t, writePack(t, files)); !v.Verdict.Contract.OK || len(v.Text) != MaxGraph {
		t.Errorf("a graph.yaml of MaxGraph bytes: contract %+v, %d bytes of text", v.Verdict.Contract, len(v.Text))
	}

	files["graph.yaml"] = pad(MaxGraph + 1)
	v, err := Build(writePack(t, files))
	if err == nil {
		t.Fatalf("a graph.yaml over MaxGraph gave a view with %d bytes of text", len(v.Text))
	}
	if !strings.Contains(err.Error(), strconv.Itoa(MaxGraph)) {
		t.Errorf("the error does not name the limit of %d bytes: %v", MaxGraph, err)
	}

	// pack.yaml is held to the same limit, before the contract reads it.
	files["graph.yaml"] = smallGraph
	files["pack.yaml"] = smallPack + "#" + strings.Repeat("x", MaxGraph) + "\n"
	v, err = Build(writePack(t, files))
	if err == nil {
		t.Fatalf("a pack.yaml over MaxGraph gave a view: %+v", v.Verdict)
	}
	if !strings.Contains(err.Error(), "pack.yaml") || !strings.Contains(err.Error(), strconv.Itoa(MaxGraph)) {
		t.Errorf("the error does not name pack.yaml and the limit of %d bytes: %v", MaxGraph, err)
	}
}

// ReadFile reads a regular file at a local path inside a folder, and nothing else.
func TestReadFile(t *testing.T) {
	dir := writePack(t, map[string]string{"a.md": "text\n", "sub/b.md": "inner\n"})
	outside := filepath.Join(t.TempDir(), "x.md")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link.md")); err != nil {
		t.Fatal(err)
	}
	for rel, want := range map[string]string{"a.md": "text\n", "sub/b.md": "inner\n", "./sub/../a.md": "text\n"} {
		if got, err := ReadFile(dir, rel, "realm"); err != nil || string(got) != want {
			t.Errorf("ReadFile(%q) = %q, %v, want %q", rel, got, err, want)
		}
	}
	for _, rel := range []string{"../x.md", outside, "", "a/../../x.md", "."} {
		got, err := ReadFile(dir, rel, "realm")
		if err == nil || got != nil || strings.Contains(string(got), "secret") {
			t.Errorf("ReadFile(%q) = %q, %v, want an error", rel, got, err)
		}
	}
	if _, err := ReadFile(dir, "link.md", "realm"); err == nil || !strings.HasSuffix(err.Error(), "of the realm") || !strings.Contains(err.Error(), "symbolic link") {
		t.Errorf("a link: %v, want the words for a realm", err)
	}
	if _, err := ReadFile(dir, "sub", "pack"); err == nil || !strings.HasSuffix(err.Error(), "of the pack") {
		t.Errorf("a folder: %v", err)
	}
	if _, err := ReadFile(dir, "none.md", "pack"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing file: %v, want not exist", err)
	}
}

// A link at any part of the path is refused, one that stays inside the folder too, and nothing is read.
func TestReadFileRefusesALinkAtAnyPart(t *testing.T) {
	dir := writePack(t, map[string]string{"real/b.md": "inner\n", "file": "x", "a/b/c.md": "deep\n"})
	for name, target := range map[string]string{"prompts": "real", "a/link": "b"} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "out")); err != nil {
		t.Fatal(err)
	}
	for rel, want := range map[string]string{
		"prompts/b.md":  dir + "/prompts is a symbolic link: the graph editor reads only a regular file of the realm",
		"a/link/c.md":   dir + "/a/link is a symbolic link: the graph editor reads only a regular file of the realm",
		"out/x.md":      dir + "/out is a symbolic link: the graph editor reads only a regular file of the realm",
		"file/x.md":     dir + "/file is not a folder",
		"a/b/c.md/more": dir + "/a/b/c.md is not a folder",
	} {
		got, err := ReadFile(dir, rel, "realm")
		if err == nil || err.Error() != want || got != nil {
			t.Errorf("ReadFile(%q) = %q, %v\nwant error %s", rel, got, err, want)
		}
	}
	if got, err := ReadFile(dir, "a/b/c.md", "realm"); err != nil || string(got) != "deep\n" {
		t.Errorf("a path with no link = %q, %v", got, err)
	}
}

// A pack.yaml that cannot be read is a refusal of the view, as LoadPack words it, and not an error of Build.
func TestBuildPackYamlThatCannotBeRead(t *testing.T) {
	dir := writePack(t, map[string]string{"pack.yaml": smallPack, "graph.yaml": smallGraph, "prompts/design.md": "Design it.\n"})
	if err := os.Chmod(filepath.Join(dir, "pack.yaml"), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(filepath.Join(dir, "pack.yaml")); err == nil {
		t.Skip("this process reads a file with no permission (root?)")
	}
	v, err := Build(dir)
	if err != nil {
		t.Fatalf("Build = %v, want a view that holds the refusal", err)
	}
	if v.Verdict.Contract.OK || !strings.Contains(v.Verdict.Contract.Refusal, "permission denied") {
		t.Errorf("contract = %+v, want the refusal of LoadPack", v.Verdict.Contract)
	}
}

// The graph that a run keeps has the choice of an agent and a model at each step, which the resolver wrote. In a pack
// that a person writes, the choice stands under roles.
func TestAChoiceAtAStepIsReadInARunsPackAlone(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"pack.yaml":    "name: small\nversion: 0.1.0\ngraph: graph.yaml\n",
		"graph.yaml":   "name: small\nversion: 0.1.0\nschema: 2\nnodes:\n  - { id: a, kind: agent, role: planner, prompt: prompts/a.md, repo: repos/app, output: ygg.implement/v1,\n      choice: { agent: claude-code, model: opus, graph: flow/small } }\n",
		"prompts/a.md": "Do it.\n",
	}
	if v := build(t, writePack(t, files)); v.Verdict.Contract.OK || !strings.Contains(v.Verdict.Contract.Refusal, "choice") {
		t.Errorf("a pack with a choice at a step: %+v", v.Verdict.Contract)
	}
	files["process.json"] = "{}\n"
	if v := build(t, writePack(t, files)); !v.Verdict.Contract.OK {
		t.Errorf("the pack of a run: %+v", v.Verdict.Contract)
	}
}
