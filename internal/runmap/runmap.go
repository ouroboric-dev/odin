// Package runmap says where a name of a run's ledger is on the run's graph (spec §3.3 of the watch slice of the graph
// editor): a node, a reviewer, a task's copy of a body node, an item of a fanout or a shell of its outline. It works
// from the parsed graph and the run's state only, and reads no file.
//
// The names are made by the engine and the plan: plan.Expand (a task's copy, and its reviewers), schema.Node.SessionKey
// (a reviewer), engine.sessionKey (an item) and engine.shellKey (a shell). The tests of this package hold the two
// directions together.
package runmap

import (
	"maps"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// Kind is what a name is on the graph.
type Kind string

const (
	KindNode     Kind = "node"     // a node of the graph, at any depth
	KindReviewer Kind = "reviewer" // a reviewer of a loop, or of a task's copy of a loop
	KindCopy     Kind = "copy"     // a task's copy of a body node of a foreach
	KindItem     Kind = "item"     // the session of one item of a fanout
	KindShell    Kind = "shell"    // a shell of a fanout's outline, drawn alone
	KindNone     Kind = "none"     // not placed
)

// Place is what the name of a ledger line is on the graph.
type Place struct {
	Kind     Kind
	Node     string // the graph's id: the node; a reviewer's loop; a copy's body node; an item's or a shell's fanout
	Reviewer string // the reviewer's id, for KindReviewer
	Task     string // the task's slug, for a copy and for a reviewer of a copy
	Item     string // the item's id, for KindItem
	Shell    string // the shell's name, for KindShell
}

// Box is the id the graph view gives the place: Node, or for a reviewer the loop's SessionKey of the reviewer.
func (p Place) Box() string {
	if p.Kind == KindReviewer {
		return schema.Node{ID: p.Node}.SessionKey(schema.Reviewer{ID: p.Reviewer})
	}
	return p.Node
}

// Step is one node the run walks.
type Step struct {
	ID   string // the walked node's id: a node of the graph, or a task's copy
	Top  string // the top-level node of the graph that holds it
	Body string // for a copy, the body node's id
	Task string // for a copy, the task's slug
}

// Map holds the places of a run's names.
type Map struct {
	places  map[string]Place // the names rules 1 to 4 place, each by the first rule that matches it
	fanouts []schema.Node    // the fanout nodes of the graph, at any depth, in the graph's order: rule 5
	walk    []Step
}

// New gives the places of a run's names, from the pinned graph and the run's state. It reads no file.
func New(g *schema.Graph, st *run.State) *Map {
	m := &Map{places: map[string]Place{}}
	var all []schema.Node // every node of the graph, at any depth, in the graph's order
	var visit func([]schema.Node)
	visit = func(nodes []schema.Node) {
		for _, n := range nodes {
			all = append(all, n)
			visit(n.Body)
		}
	}
	visit(g.Nodes)
	// A name a rule places is kept only when no earlier rule placed it: the rules are applied in order.
	add := func(name string, p Place) {
		if _, ok := m.places[name]; !ok && name != "" {
			m.places[name] = p
		}
	}

	// Rule 1: a node of the graph, at any depth.
	for _, n := range all {
		add(n.ID, Place{Kind: KindNode, Node: n.ID})
	}
	// Rule 2: a reviewer of a loop of the graph, at any depth.
	for _, n := range all {
		if n.Kind == schema.KindLoop {
			for _, rv := range n.Reviewers {
				add(n.SessionKey(rv), Place{Kind: KindReviewer, Node: n.ID, Reviewer: rv.ID})
			}
		}
	}
	// Rule 3: a task's copy of a body node of a foreach, and a reviewer of a copy of a loop, as plan.Expand names
	// them. Every task of the state has its copies, whether or not the foreach is expanded now.
	for _, fe := range all {
		if fe.Kind != schema.KindForeach {
			continue
		}
		for _, f := range st.Features {
			slug := f.Slug()
			for _, b := range fe.Body {
				c := b
				c.ID = copyID(slug, b.ID)
				add(c.ID, Place{Kind: KindCopy, Node: b.ID, Task: slug})
				if b.Kind == schema.KindLoop {
					for _, rv := range b.Reviewers {
						add(c.SessionKey(rv), Place{Kind: KindReviewer, Node: b.ID, Reviewer: rv.ID, Task: slug})
					}
				}
			}
		}
	}
	// Rule 4: an item of a fanout, among the keys of the state, as engine.sessionKey names it.
	for _, n := range all {
		if n.Kind == schema.KindFanout {
			m.fanouts = append(m.fanouts, n)
		}
	}
	for _, n := range m.fanouts {
		rec := st.Fanouts[n.ID]
		if rec == nil || len(n.Body) == 0 {
			continue
		}
		items := []string{rec.Blocked}
		for _, keys := range [][]string{keysOf(rec.Done), keysOf(rec.Why), keysOf(rec.Answered), keysOf(rec.Measured)} {
			items = append(items, keys...)
		}
		for _, x := range items {
			if x != "" {
				add(itemKey(n, x), Place{Kind: KindItem, Node: n.ID, Item: x})
			}
		}
	}
	// A key that two fanouts' body ids are prefixes of goes to the longest body id: ui-screen-x-home is item home of
	// the fanout of ui-screen-x before it is item x-home of the fanout of ui-screen. Two body ids of one length that
	// are both prefixes of a key are one id, which the graph gives one node.
	longest := slices.Clone(m.fanouts)
	slices.SortStableFunc(longest, func(a, b schema.Node) int { return len(bodyID(b)) - len(bodyID(a)) })
	for _, keys := range [][]string{keysOf(st.Attempts), keysOf(st.Outputs), keysOf(st.Summaries)} {
		for _, k := range keys {
			for _, n := range longest {
				if len(n.Body) == 0 {
					continue
				}
				if x, ok := strings.CutPrefix(k, n.Body[0].ID+"-"); ok && x != "" {
					add(k, Place{Kind: KindItem, Node: n.ID, Item: x})
					break
				}
			}
		}
	}
	// Rule 5 is a pattern: Place applies it to a name none of these placed.

	m.walk = walk(g, st)
	return m
}

// Place says what the name of a ledger line is on the graph.
func (m *Map) Place(name string) Place {
	if p, ok := m.places[name]; ok {
		return p
	}
	// Rule 5: a shell of the outline a fanout fans out over, drawn alone, as engine.shellKey names it.
	for _, n := range m.fanouts {
		if n.Over == "" {
			continue
		}
		if x, ok := strings.CutPrefix(name, n.Over+"--shell-"); ok && x != "" {
			return Place{Kind: KindShell, Node: n.ID, Shell: x}
		}
	}
	// Rule 6.
	return Place{Kind: KindNone}
}

// Walk gives the nodes the run walks, in order, as Setup.NodesFor gives them: run.json's position indexes it.
func (m *Map) Walk() []Step { return append([]Step(nil), m.walk...) }

// walk makes the ids run.Setup.NodesFor makes, without the realms: the graph's top-level nodes, with each foreach that
// st has expanded replaced by its body once for each task of st, in the order the tasks are built.
func walk(g *schema.Graph, st *run.State) []Step {
	var out []Step
	for _, n := range g.Nodes {
		if n.Kind != schema.KindForeach || !st.Expanded[n.ID] {
			out = append(out, Step{ID: n.ID, Top: n.ID})
			continue
		}
		for _, f := range st.Features {
			slug := f.Slug()
			for _, b := range n.Body {
				out = append(out, Step{ID: copyID(slug, b.ID), Top: n.ID, Body: b.ID, Task: slug})
			}
		}
	}
	return out
}

// copyID is the id of the copy of body node b for the task with slug, as plan.Expand makes it.
func copyID(slug, b string) string { return slug + "-" + b }

// bodyID is the id of the first body node of fanout n, or "" with no body.
func bodyID(n schema.Node) string {
	if len(n.Body) == 0 {
		return ""
	}
	return n.Body[0].ID
}

// itemKey is the session key of item x of fanout node n, as engine.sessionKey makes it.
func itemKey(n schema.Node, x string) string { return n.Body[0].ID + "-" + x }

// keysOf gives the keys of a map of the state, sorted, so the map is the same for the same state.
func keysOf[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }
