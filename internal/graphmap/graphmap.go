// Package graphmap is the model of the graph editor. It reads one graph pack and gives the pack's view
// (ygg.graph-view/v1): the text of graph.yaml, the nodes with the lines they take in that text, their fields in the
// file's order, the fields the contract implies, the references between the nodes, and the contract part of the
// verdict. The machine part of the verdict is the server's. The package imports Gungnir, the YAML library and the
// standard library only, so a client can use it without the engine.
//
// A line of a view is exact, or Build gives no view. The contract accepts some graphs whose lines this package
// does not map; for each of these Build returns an error that names the file, the line and the construct:
//
//   - a graph.yaml that is not UTF-8, or that has a line break other than LF or CRLF (a lone CR, U+0085, U+2028,
//     U+2029);
//   - a list of nodes or of reviewers in flow style ([ ]), so a graph written as JSON;
//   - a list of nodes or of reviewers, or an entry of one, that is an alias (*name);
//   - a merge key (<<) in the file's mapping, in a node or in a reviewer;
//   - an explicit key (?) in the file's mapping, in a node or in a reviewer, with the mark on the key's line or
//     alone on a line above it; this covers a list of nodes whose first dash follows the colon of such a key, the
//     one layout known to hide a dash from this package;
//   - as the last value of a node or of a reviewer: a block scalar (| or >) with an indentation indicator, an
//     anchor or a tag, or whose header is not on the line of its key or dash; and a quoted value with an anchor
//     or a tag.
//
// It also returns an error, and reads nothing, for a pack.yaml or a graph file that is not a regular file of the
// pack (a symbolic link, a folder, a pipe) or that is over MaxGraph.
package graphmap

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
	"go.yaml.in/yaml/v3"
)

// MaxGraph is the most bytes of a graph.yaml Build reads. pack.yaml is held to the same limit.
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

// read runs the contract part of the verdict on the pack in dir and gives the view: GraphText, ParseGraph, then
// CheckPrompts, stopping at the first refusal. dir is absolute, as a run gives it to the same checks, so the
// words of a refusal are the words of a run. A view the contract refuses holds no node; it holds the file when
// the file was read.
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
	pack, text, err := GraphText(dir)
	if pack != nil {
		view.Pack.Name, view.Pack.Version, view.Pack.DesignInput = pack.Name, pack.Version, pack.DesignInput
	}
	var refusal *Refusal
	if errors.As(err, &refusal) {
		return refused(err)
	}
	if err != nil {
		return nil, err
	}
	file := filepath.Join(dir, pack.Graph)
	if err := checkText(file, text); err != nil {
		return nil, err
	}
	view.Text = string(text)
	g, err := Parse(dir, file, text)
	if err != nil {
		return refused(err)
	}
	if err := g.CheckPrompts(dir); err != nil {
		return refused(err)
	}
	if view.Nodes, view.Refs, err = mapGraph(file, text, g); err != nil {
		return nil, err
	}
	view.Verdict.Contract.OK = true
	return view, nil
}

// Parse parses the text of the graph file of the pack in dir. In the process pack of a run, which has a process.json, the
// resolver wrote the graph, with the choice of an agent and a model at each step; in any other pack that is refused, since
// a person writes such a choice under roles.
func Parse(dir, file string, text []byte) (*schema.Graph, error) {
	if _, err := os.Lstat(filepath.Join(dir, "process.json")); err == nil {
		return schema.ParseRunGraph(file, text)
	}
	return schema.ParseGraph(file, text)
}

// Refusal is the contract's refusal of a pack: a pack.yaml that LoadPack refuses, or a graph file the pack names that
// is not there. It is not a failure to read: a run stops on the same words.
type Refusal struct{ Err error }

func (r *Refusal) Error() string { return r.Err.Error() }
func (r *Refusal) Unwrap() error { return r.Err }

// GraphText gives the pack in dir and the bytes of its graph file, read as Build reads them and nothing more: the
// pack.yaml and the graph file must be regular files of the pack, at most MaxGraph bytes (ReadFile), and nothing
// else of the pack is opened, no prompt included. The graph is not parsed. The error is a *Refusal for a pack.yaml
// the contract refuses and for a graph file that is not there (the pack is then still returned, for the name), and
// another error for what cannot be read: no folder, no pack.yaml, a pack that names no graph, a file that is not a
// regular file or is too large.
func GraphText(dir string) (*schema.Pack, []byte, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, nil, err
	}
	// LoadPack gives an error both for a pack.yaml that cannot be read and for one it refuses. Only the second is
	// a refusal, so the file is looked at here first.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, nil, err
	}
	err = checkFile(root, dir, "pack.yaml", "pack")
	root.Close()
	if err != nil {
		return nil, nil, err
	}
	pack, err := schema.LoadPack(dir)
	if err != nil {
		return nil, nil, &Refusal{err}
	}
	if pack.Graph == "" {
		return pack, nil, fmt.Errorf("the pack %s holds no graph", pack.Name)
	}
	text, err := ReadFile(dir, pack.Graph, "pack")
	if errors.Is(err, fs.ErrNotExist) {
		return pack, nil, &Refusal{err} // the pack is there, and its graph file is not: a run stops on the same words
	}
	if err != nil {
		return pack, nil, err
	}
	return pack, text, nil
}

// ReadFile reads the file rel of the folder dir. rel is a local path (filepath.IsLocal). Each part of it, from the
// first, is looked at with Lstat through an os.Root of dir, and nothing is opened before every part has passed: a
// symbolic link at any part, one that stays inside dir too, is an error, so nothing behind a link is read; so is a
// part that is not a folder (a middle part), and a last part that is a folder, a pipe (which would block the read)
// or not a regular file, or that is over MaxGraph bytes. of says where the file lives, "pack" or "realm", for the
// words of an error. A part that is not there gives the error os.ReadFile does.
func ReadFile(dir, rel, of string) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err := checkFile(root, dir, rel, of); err != nil {
		return nil, err
	}
	rel = filepath.Clean(rel)
	file := filepath.Join(dir, rel)
	f, err := root.Open(rel)
	if err != nil {
		return nil, openError(file, err)
	}
	defer f.Close()
	text, err := io.ReadAll(io.LimitReader(f, MaxGraph+1))
	if err != nil {
		return nil, err
	}
	if len(text) > MaxGraph {
		return nil, tooLarge(file)
	}
	return text, nil
}

// checkFile looks at each part of the path rel in the folder dir, which root holds open, and opens nothing: ReadFile
// reads the file when it passes, and GraphText only needs to know it passes before LoadPack reads pack.yaml.
func checkFile(root *os.Root, dir, rel, of string) error {
	if !filepath.IsLocal(rel) {
		return fmt.Errorf("%s is not a path inside %s", rel, dir)
	}
	file := filepath.Join(dir, rel)
	parts := strings.Split(filepath.Clean(rel), string(filepath.Separator))
	for i := range parts {
		at := filepath.Join(parts[:i+1]...)
		info, err := root.Lstat(at)
		if err != nil {
			return openError(file, err)
		}
		last := i == len(parts)-1
		switch mode := info.Mode(); {
		case mode&fs.ModeSymlink != 0:
			return fmt.Errorf("%s is a symbolic link: the graph editor reads only a regular file of the %s", filepath.Join(dir, at), of)
		case !last && !mode.IsDir():
			return fmt.Errorf("%s is not a folder", filepath.Join(dir, at))
		case !last:
		case mode.IsDir():
			return fmt.Errorf("%s is a folder: the graph editor reads only a regular file of the %s", file, of)
		case mode&fs.ModeNamedPipe != 0:
			return fmt.Errorf("%s is a pipe: the graph editor reads only a regular file of the %s", file, of)
		case !mode.IsRegular():
			return fmt.Errorf("%s is not a regular file: the graph editor reads only a regular file of the %s", file, of)
		case info.Size() > MaxGraph:
			return tooLarge(file)
		}
	}
	return nil
}

// openError gives a failure to reach a file of the pack the words os.ReadFile has for it, which are the words
// of a run: "open FILE: no such file or directory".
func openError(file string, err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return &fs.PathError{Op: "open", Path: file, Err: pe.Err}
	}
	return fmt.Errorf("%s: %w", file, err)
}

func tooLarge(file string) error {
	return fmt.Errorf("%s is over %d bytes, the most the graph editor reads of a file", file, MaxGraph)
}

// mapper walks the YAML of the file beside the graph Gungnir parsed from the same bytes. The file gives the
// lines, the order of the keys and their values; the parsed graph gives the ids, the kinds, the defaults and
// the node each gate re-runs. The lines are found in lines.go.
type mapper struct {
	file  string          // the graph file, for the errors
	lines []string        // the lines of the file: lines[i] is line i+1
	ids   map[string]bool // the id of every node of the graph
	refs  []schema.GraphViewRef
}

// mapGraph gives the nodes and the refs of the view, from the text of a graph the contract accepts.
func mapGraph(file string, text []byte, g *schema.Graph) ([]schema.GraphViewNode, []schema.GraphViewRef, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(text, &doc); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", file, err)
	}
	m := &mapper{file: file, lines: splitLines(text), ids: map[string]bool{}, refs: []schema.GraphViewRef{}}
	for _, n := range g.All() {
		m.ids[n.ID] = true
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, nil, m.errAt(1, "the file is not the mapping the contract read")
	}
	top := doc.Content[0]
	if err := m.plainKeys(top); err != nil {
		return nil, nil, err
	}
	nodes, err := m.nodes(top, g.Nodes, len(m.lines))
	if err != nil {
		return nil, nil, err
	}
	return nodes, m.refs, nil
}

// nodes gives the view of the nodes that the mapping at at holds under its key nodes: the file's mapping, or a
// foreach or fanout node. parsed is the same list as the contract read it, and limit the last line the mapping
// may reach.
func (m *mapper) nodes(at *yaml.Node, parsed []schema.Node, limit int) ([]schema.GraphViewNode, error) {
	entries, err := m.entries(at, "nodes", len(parsed), limit)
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

		reviewers, err := m.entries(e.at, "reviewers", len(n.Reviewers), e.limit)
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
		if v.Body, err = m.nodes(e.at, n.Body, e.limit); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// node gives the part of a view node the file alone decides: its lines, from its dash to its last line, and its
// fields.
func (m *mapper) node(e entry, id, kind string) (schema.GraphViewNode, error) {
	end, err := m.end(e)
	if err != nil {
		return schema.GraphViewNode{}, err
	}
	fields, err := m.fields(e.at)
	if err != nil {
		return schema.GraphViewNode{}, err
	}
	return schema.GraphViewNode{ID: id, Kind: kind, Line: e.line, EndLine: end, Fields: fields}, nil
}

// shown lists the keys of a node that the view gives as something other than a field: the node's id and kind,
// and the nodes inside it.
var shown = map[string]bool{"id": true, "kind": true, "nodes": true, "reviewers": true}

// fields gives the keys of the mapping at at, in the file's order, each with its value as JSON.
func (m *mapper) fields(at *yaml.Node) ([]schema.GraphViewField, error) {
	out := []schema.GraphViewField{}
	for i := 0; i+1 < len(at.Content); i += 2 {
		key, val := at.Content[i], at.Content[i+1]
		if shown[key.Value] {
			continue
		}
		v, err := value(val)
		if err != nil {
			return nil, m.errAt(val.Line, "the value of %s: %v", key.Value, err)
		}
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, m.errAt(val.Line, "the value of %s has no JSON form: %v", key.Value, err)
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

// implied gives what the contract set for a node whose file does not (spec §3.2): the attempts of a loop and the
// scenarios_timeout of one that runs the scenarios, the returns of a node with back_to, the node a gate re-runs, and
// the reviews of a fanout whose body holds a review node.
func implied(at *yaml.Node, n schema.Node) []schema.GraphViewField {
	var out []schema.GraphViewField
	add := func(key string, v any) {
		raw, _ := json.Marshal(v) // a whole number or a string: it always has a JSON form
		out = append(out, schema.GraphViewField{Key: key, Value: raw})
	}
	if n.Kind == schema.KindLoop && !has(at, "attempts") {
		add("attempts", n.Attempts)
	}
	if n.Kind == schema.KindLoop && n.Scenarios && !has(at, "scenarios_timeout") {
		add("scenarios_timeout", shortDuration(time.Duration(n.ScenariosTimeout)))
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

// shortDuration is d as a graph file writes it, without the zero units Go adds: "15m", not "15m0s".
func shortDuration(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}
