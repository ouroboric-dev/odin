// Package graphmap is the model of the graph editor. It reads one graph pack and gives the pack's view
// (ygg.graph-view/v1): the text of graph.yaml, the nodes with the lines they take in that text, their fields in the
// file's order, the fields the contract implies, the references between the nodes, and the contract part of the
// verdict. The machine part of the verdict is the server's. The package imports Gungnir, the YAML library and the
// standard library only, so a client can use it without the engine.
package graphmap

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
	"go.yaml.in/yaml/v3"
)

// MaxGraph is the most bytes of a graph.yaml Build reads.
const MaxGraph = 1 << 20

// Build reads the graph pack in dir and gives its view with the contract part of the verdict (spec §3.4).
// The error is for a pack that cannot be read at all; a refusal is in the view's verdict, never an error.
// Every view it gives validates against its contract.
func Build(dir string) (*schema.GraphView, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	view, err := read(abs)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(view)
	if err != nil {
		return nil, err
	}
	if err := schema.Validate(schema.ContractGraphView, raw); err != nil {
		return nil, fmt.Errorf("the view of %s: %w", abs, err)
	}
	return view, nil
}

// read runs the contract part of the verdict on the pack in dir and gives the view: LoadPack, ParseGraph, then
// CheckPrompts, stopping at the first refusal. dir is absolute, as a run gives it to the same checks, so the
// words of a refusal are the words of a run. A view the contract refuses holds no node; it holds the file when
// pack.yaml was read, which names it.
func read(dir string) (*schema.GraphView, error) {
	view := &schema.GraphView{
		Pack:  schema.GraphViewPack{Dir: dir},
		Nodes: []schema.GraphViewNode{},
		Refs:  []schema.GraphViewRef{},
	}
	refused := func(err error) (*schema.GraphView, error) {
		view.Verdict.Contract.Refusal = err.Error()
		return view, nil
	}
	// LoadPack gives an error both for a pack.yaml that cannot be read and for one it refuses. Only the second is
	// a refusal, so the file is read here first.
	if _, err := os.ReadFile(filepath.Join(dir, "pack.yaml")); err != nil {
		return nil, err
	}
	pack, err := schema.LoadPack(dir)
	if err != nil {
		return refused(err)
	}
	view.Pack.Name, view.Pack.Version, view.Pack.DesignInput = pack.Name, pack.Version, pack.DesignInput
	if pack.Graph == "" {
		return nil, fmt.Errorf("the pack %s holds no graph", pack.Name)
	}
	file := filepath.Join(dir, pack.Graph)
	text, err := readGraph(file)
	if err != nil {
		return nil, err
	}
	view.Text = string(text)
	g, err := schema.ParseGraph(file, text)
	if err != nil {
		return refused(err)
	}
	if err := g.CheckPrompts(dir); err != nil {
		return refused(err)
	}
	nodes, refs, err := mapGraph(text, g)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	view.Nodes, view.Refs = nodes, refs
	view.Verdict.Contract.OK = true
	return view, nil
}

// readGraph reads the graph file, and refuses one over MaxGraph before any of it is parsed (spec §5).
func readGraph(file string) ([]byte, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	text, err := io.ReadAll(io.LimitReader(f, MaxGraph+1))
	if err != nil {
		return nil, err
	}
	if len(text) > MaxGraph {
		return nil, fmt.Errorf("%s is over %d bytes, the most the graph editor reads of a graph", file, MaxGraph)
	}
	return text, nil
}

// mapper walks the YAML of the file beside the graph Gungnir parsed from the same bytes. The file gives the
// lines, the order of the keys and their values; the parsed graph gives the ids, the kinds, the defaults and
// the node each gate re-runs.
type mapper struct {
	lines []string        // the lines of the file: lines[i] is line i+1
	ids   map[string]bool // the id of every node of the graph
	refs  []schema.GraphViewRef
}

// errShape is for a file whose lists the mapper cannot pair with the parsed graph's. The contract accepts a
// graph that takes its nodes or reviewers from a YAML merge key, and the mapper does not follow one.
var errShape = errors.New("the lists of nodes and reviewers in the file are not the ones the contract read from it")

// mapGraph gives the nodes and the refs of the view, from the text of a graph the contract accepts.
func mapGraph(text []byte, g *schema.Graph) ([]schema.GraphViewNode, []schema.GraphViewRef, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(text, &doc); err != nil {
		return nil, nil, err
	}
	if len(doc.Content) == 0 {
		return nil, nil, errShape
	}
	m := &mapper{lines: strings.Split(string(text), "\n"), ids: map[string]bool{}, refs: []schema.GraphViewRef{}}
	for _, n := range g.All() {
		m.ids[n.ID] = true
	}
	list, last := child(plain(doc.Content[0]), "nodes", len(m.lines))
	nodes, err := m.nodes(list, g.Nodes, last)
	if err != nil {
		return nil, nil, err
	}
	return nodes, m.refs, nil
}

// nodes gives the view of one list of nodes: seq is the list in the file, parsed the same list as the contract
// read it, and last the last line of the file the list may reach.
func (m *mapper) nodes(seq *yaml.Node, parsed []schema.Node, last int) ([]schema.GraphViewNode, error) {
	entries, err := entriesOf(seq, len(parsed), last)
	if err != nil {
		return nil, err
	}
	var out []schema.GraphViewNode
	for i, e := range entries {
		n := parsed[i]
		v, err := m.node(e, n.ID, string(n.Kind))
		if err != nil {
			return nil, err
		}
		v.Implied = implied(e.at, n)
		m.addRefs(e.at, n)

		list, reach := child(e.at, "reviewers", e.limit)
		reviewers, err := entriesOf(list, len(n.Reviewers), reach)
		if err != nil {
			return nil, err
		}
		for j, r := range reviewers {
			rv, err := m.node(r, n.Reviewers[j].ID, schema.KindReviewer)
			if err != nil {
				return nil, err
			}
			v.Reviewers = append(v.Reviewers, rv)
		}

		list, reach = child(e.at, "nodes", e.limit)
		if v.Body, err = m.nodes(list, n.Body, reach); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// node gives the part of a view node the file alone decides: its lines and its fields.
func (m *mapper) node(e entry, id, kind string) (schema.GraphViewNode, error) {
	fields, err := fieldsOf(e.at)
	if err != nil {
		return schema.GraphViewNode{}, err
	}
	return schema.GraphViewNode{ID: id, Kind: kind, Line: e.at.Line, EndLine: m.end(e), Fields: fields}, nil
}

// entry is one entry of a list of the file, a node or a reviewer: its mapping, and the last line it may reach.
type entry struct {
	at    *yaml.Node
	limit int
}

// entriesOf gives the entries of the list at seq, which the contract read as want entries; seq is nil for a node
// with no such list. An entry may reach the line before the next entry, and the last entry the line last.
func entriesOf(seq *yaml.Node, want, last int) ([]entry, error) {
	if seq == nil {
		seq = &yaml.Node{Kind: yaml.SequenceNode}
	}
	if seq.Kind != yaml.SequenceNode || len(seq.Content) != want {
		return nil, errShape
	}
	out := make([]entry, want)
	for i, c := range seq.Content {
		at := plain(c)
		if at.Kind != yaml.MappingNode {
			return nil, errShape
		}
		out[i] = entry{at: at, limit: last}
		if i+1 < want {
			out[i].limit = seq.Content[i+1].Line - 1
		}
	}
	return out, nil
}

// plain gives the node an alias stands for, and any other node as it is.
func plain(n *yaml.Node) *yaml.Node {
	if n.Kind == yaml.AliasNode {
		return n.Alias
	}
	return n
}

// child gives the value of a key of the mapping at at, or nil when the mapping has no such key, and the last
// line the value may reach: the line before the mapping's next key, or limit when the key is the last.
func child(at *yaml.Node, key string, limit int) (*yaml.Node, int) {
	for i := 0; i+1 < len(at.Content); i += 2 {
		if at.Content[i].Value != key {
			continue
		}
		if i+2 < len(at.Content) {
			limit = at.Content[i+2].Line - 1
		}
		return plain(at.Content[i+1]), limit
	}
	return nil, limit
}

// has says whether the file gives the mapping at at the key.
func has(at *yaml.Node, key string) bool {
	v, _ := child(at, key, 0)
	return v != nil
}

// line gives line i of the file, counted from 1, and nothing for a line the file does not have.
func (m *mapper) line(i int) string {
	if i < 1 || i > len(m.lines) {
		return ""
	}
	return m.lines[i-1]
}

// end gives the last line of an entry: the last line it may reach, less the blank lines and the comments at the
// end of that stretch, which stand between the entry and what follows it. It is never before the line of the
// entry's last value.
func (m *mapper) end(e entry) int {
	floor := m.lastValue(e)
	end := min(e.limit, len(m.lines))
	for end > floor && between(m.line(end)) {
		end--
	}
	return max(end, floor)
}

// between says whether a line holds nothing of a node: it is blank, or a comment alone.
func between(line string) bool {
	s := strings.TrimSpace(line)
	return s == "" || strings.HasPrefix(s, "#")
}

// lastValue gives the last line of the last value of an entry. A value is on one line, but for a block scalar
// (| or >): its text is the lines after its header that are indented as the first of them, with the blank lines
// among them, and such a line is text even when it starts with #. The contract accepts no empty text in a node,
// so the first line after the header is text.
func (m *mapper) lastValue(e entry) int {
	n := e.at
	for len(n.Content) > 0 {
		n = n.Content[len(n.Content)-1]
	}
	if n.Kind != yaml.ScalarNode || n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) == 0 {
		return n.Line
	}
	last, text := n.Line, -1
	for i := n.Line + 1; i <= e.limit; i++ {
		l := m.line(i)
		if strings.TrimSpace(l) == "" {
			continue
		}
		if text < 0 {
			text = indent(l)
		}
		if indent(l) < text {
			break
		}
		last = i
	}
	return last
}

// indent counts the spaces a line starts with.
func indent(line string) int { return len(line) - len(strings.TrimLeft(line, " ")) }

// shown lists the keys of a node that the view gives as something other than a field: the node's id and kind,
// and the nodes inside it.
var shown = map[string]bool{"id": true, "kind": true, "nodes": true, "reviewers": true}

// fieldsOf gives the keys of the mapping at at, in the file's order, each with its value as JSON.
func fieldsOf(at *yaml.Node) ([]schema.GraphViewField, error) {
	out := []schema.GraphViewField{}
	for i := 0; i+1 < len(at.Content); i += 2 {
		key, val := at.Content[i], at.Content[i+1]
		if shown[key.Value] {
			continue
		}
		v, err := value(val)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", val.Line, err)
		}
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("line %d: the value of %s has no JSON form: %w", val.Line, key.Value, err)
		}
		out = append(out, schema.GraphViewField{Key: key.Value, Value: raw})
	}
	return out, nil
}

// value gives a YAML value as a Go value that marshals to its JSON. A date written without quotes stays the
// text of the file, which is what the contract reads into a field that is a string.
func value(n *yaml.Node) (any, error) {
	switch {
	case n.Kind == yaml.AliasNode:
		return value(n.Alias)
	case n.Kind == yaml.SequenceNode:
		list := make([]any, len(n.Content))
		for i, c := range n.Content {
			v, err := value(c)
			if err != nil {
				return nil, err
			}
			list[i] = v
		}
		return list, nil
	case n.Kind == yaml.ScalarNode && n.ShortTag() == "!!timestamp":
		return n.Value, nil
	}
	var v any
	err := n.Decode(&v)
	return v, err
}

// implied gives what the contract set for a node whose file does not (spec §3.2): the attempts of a loop, the
// returns of a node with back_to, the node a gate re-runs, and the reviews of a fanout whose body holds a
// review node.
func implied(at *yaml.Node, n schema.Node) []schema.GraphViewField {
	var out []schema.GraphViewField
	add := func(key string, v any) {
		raw, _ := json.Marshal(v) // a whole number or a string: it always has a JSON form
		out = append(out, schema.GraphViewField{Key: key, Value: raw})
	}
	if n.Kind == schema.KindLoop && !has(at, "attempts") {
		add("attempts", n.Attempts)
	}
	if n.BackTo != "" && !has(at, "returns") {
		add("returns", n.Returns)
	}
	if n.Kind == schema.KindGate && !has(at, "reruns") {
		add("reruns", n.Reruns)
	}
	if _, reviewed := n.ReviewNode(); reviewed && !has(at, "reviews") {
		add("reviews", n.ReviewRounds)
	}
	return out
}

// addRefs adds the references of a node and of its reviewers (spec §3.2). A value that names no node gives no
// ref: the from of an init node is a file, the over of a foreach is the word tasks, and an input may be a
// built-in source.
func (m *mapper) addRefs(at *yaml.Node, n schema.Node) {
	ref := func(to, kind string) {
		if to != "" {
			m.refs = append(m.refs, schema.GraphViewRef{From: n.ID, To: to, Kind: kind})
		}
	}
	ref(n.BackTo, "back_to")
	if n.Kind == schema.KindGate && n.Reruns != "" {
		m.refs = append(m.refs, schema.GraphViewRef{From: n.ID, To: n.Reruns, Kind: "reruns", Implied: !has(at, "reruns")})
	}
	if n.Kind == schema.KindAgent { // a fanout's reviews is a number
		ref(n.Reviews, "reviews")
	}
	if n.Kind != schema.KindInit {
		ref(n.From, "from")
	}
	ref(n.DeviationFrom, "deviation_from")
	if n.Kind == schema.KindFanout {
		ref(n.Over, "over")
	}
	m.addInputs(n.ID, n.Input)
	for _, r := range n.Reviewers {
		m.addInputs(n.SessionKey(r), r.Input)
	}
}

// addInputs adds a ref for every input that names a node; from is the node, or a reviewer's session key.
func (m *mapper) addInputs(from string, input []string) {
	for _, in := range input {
		if m.ids[in] {
			m.refs = append(m.refs, schema.GraphViewRef{From: from, To: in, Kind: "input"})
		}
	}
}
