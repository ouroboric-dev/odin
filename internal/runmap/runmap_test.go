package runmap

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/plan"
	"github.com/ouroboric-dev/odin/internal/run"
)

// The graphs and states of these tests are made by hand: no graph file is parsed, so a graph may hold what
// ParseGraph would refuse, which is how two rules come to match one name.

func agent(id string) schema.Node { return schema.Node{ID: id, Kind: schema.KindAgent} }

func gate(id string) schema.Node { return schema.Node{ID: id, Kind: schema.KindGate} }

func loop(id string, reviewers ...string) schema.Node {
	n := schema.Node{ID: id, Kind: schema.KindLoop}
	for _, r := range reviewers {
		n.Reviewers = append(n.Reviewers, schema.Reviewer{ID: r})
	}
	return n
}

func foreach(id string, body ...schema.Node) schema.Node {
	return schema.Node{ID: id, Kind: schema.KindForeach, Over: "tasks", Body: body}
}

func fanout(id, over string, body ...schema.Node) schema.Node {
	return schema.Node{ID: id, Kind: schema.KindFanout, Over: over, Body: body}
}

func graph(nodes ...schema.Node) *schema.Graph {
	return &schema.Graph{Name: "hand", Schema: 2, Nodes: nodes}
}

func tasks(ids ...string) []schema.FeatureRecord {
	out := make([]schema.FeatureRecord, len(ids))
	for i, id := range ids {
		out[i] = schema.FeatureRecord{Feature: schema.Feature{ID: id, Layer: "repos/app"}}
	}
	return out
}

func state() *run.State { return &run.State{} }

func wantPlace(t *testing.T, m *Map, name string, want Place) {
	t.Helper()
	if got := m.Place(name); got != want {
		t.Errorf("Place(%q) = %+v, want %+v", name, got, want)
	}
}

func none() Place { return Place{Kind: KindNone} }

// Rule 1 before rule 2: build-spec is a node of the graph and the session key of build's reviewer spec.
func TestRule1ANodeOfTheGraphAtAnyDepth(t *testing.T) {
	g := graph(loop("build", "spec"), agent("build-spec"), foreach("tasks", loop("implement", "review")),
		fanout("ui-design", "build", agent("ui-screen")))
	m := New(g, state())
	wantPlace(t, m, "build-spec", Place{Kind: KindNode, Node: "build-spec"})
	wantPlace(t, m, "build", Place{Kind: KindNode, Node: "build"})
	wantPlace(t, m, "implement", Place{Kind: KindNode, Node: "implement"})
	wantPlace(t, m, "ui-screen", Place{Kind: KindNode, Node: "ui-screen"})
}

// Rule 2 before rule 3: t1-implement is the session key of t1's reviewer implement and the name of task t1's copy of
// the body node implement.
func TestRule2AReviewerOfALoopAtAnyDepth(t *testing.T) {
	g := graph(loop("t1", "implement"), foreach("tasks", loop("implement", "review"), gate("feature-gate")))
	st := state()
	st.Features = tasks("T1")
	m := New(g, st)
	wantPlace(t, m, "t1-implement", Place{Kind: KindReviewer, Node: "t1", Reviewer: "implement"})
	wantPlace(t, m, "implement-review", Place{Kind: KindReviewer, Node: "implement", Reviewer: "review"})
}

// Rule 3 before rule 4: t1-implement is task t1's copy of implement, and a key of st.Attempts that is the first body
// node of a fanout, t1, a dash and an item.
func TestRule3ATaskCopyOfABodyNode(t *testing.T) {
	g := graph(agent("outline"), fanout("ui-design", "outline", agent("t1")),
		foreach("tasks", loop("implement", "review"), gate("feature-gate")))
	st := state()
	st.Features = tasks("T1", "T2")
	st.Expanded = map[string]bool{"tasks": true}
	st.Attempts = map[string]int{"t1-implement": 1}
	m := New(g, st)
	wantPlace(t, m, "t1-implement", Place{Kind: KindCopy, Node: "implement", Task: "t1"})
	wantPlace(t, m, "t2-feature-gate", Place{Kind: KindCopy, Node: "feature-gate", Task: "t2"})
	wantPlace(t, m, "t2-implement-review", Place{Kind: KindReviewer, Node: "implement", Reviewer: "review", Task: "t2"})
}

func TestACopyIsPlacedWhenItsForeachIsNoLongerExpanded(t *testing.T) {
	g := graph(agent("plan"), foreach("tasks", loop("implement", "review"), gate("feature-gate")))
	st := state()
	st.Features = tasks("T1")
	st.Expanded = map[string]bool{} // Unexpand took the foreach back, for a walk to before the tasks node
	m := New(g, st)
	wantPlace(t, m, "t1-implement", Place{Kind: KindCopy, Node: "implement", Task: "t1"})
	wantPlace(t, m, "t1-implement-review", Place{Kind: KindReviewer, Node: "implement", Reviewer: "review", Task: "t1"})
	wantPlace(t, m, "t1-feature-gate", Place{Kind: KindCopy, Node: "feature-gate", Task: "t1"})
}

// Rule 4 before rule 5: outline--shell-nav is the first body node of ui-design, outline--shell, a dash and the item
// nav, and it is the shell nav of the outline ui-design fans out over.
func TestRule4AnItemOfAFanout(t *testing.T) {
	g := graph(agent("outline"), fanout("ui-design", "outline", agent("outline--shell")),
		agent("cards"), fanout("cards-design", "cards", agent("card"), agent("card-review")))
	st := state()
	st.Outputs = map[string]run.OutputRef{"outline--shell-nav": {}}
	st.Attempts = map[string]int{"outline--shell-home": 1, "outline--shell-": 1}
	st.Summaries = map[string]string{"outline--shell-login": "done"}
	st.Fanouts = map[string]*run.FanoutRecord{"cards-design": {
		Done:     map[string]bool{"a": true},
		Why:      map[string]string{"b": "why"},
		Answered: map[string]bool{"c": true},
		Measured: run.OpenFindings{"d": {}},
		Blocked:  "e",
	}}
	m := New(g, st)
	wantPlace(t, m, "outline--shell-nav", Place{Kind: KindItem, Node: "ui-design", Item: "nav"})
	wantPlace(t, m, "outline--shell-home", Place{Kind: KindItem, Node: "ui-design", Item: "home"})
	wantPlace(t, m, "outline--shell-login", Place{Kind: KindItem, Node: "ui-design", Item: "login"})
	for _, x := range []string{"a", "b", "c", "d", "e"} {
		wantPlace(t, m, "card-"+x, Place{Kind: KindItem, Node: "cards-design", Item: x})
	}
	// The item is not empty, and a name the state does not hold is no item.
	wantPlace(t, m, "outline--shell-", none())
	wantPlace(t, m, "card-f", none())
}

// Rule 4, a key of the state that two fanouts' body ids are prefixes of: the longest body id wins, whatever the graph's
// order. ui-screen-x-home is item home of the second fanout, not item x-home of the first.
func TestRule4TheLongestBodyIDWins(t *testing.T) {
	g := graph(agent("outline"), fanout("f1", "outline", agent("ui-screen")), agent("other"), fanout("f2", "other", agent("ui-screen-x")))
	st := state()
	st.Attempts = map[string]int{"ui-screen-x-home": 1, "ui-screen-home": 1}
	m := New(g, st)
	wantPlace(t, m, "ui-screen-x-home", Place{Kind: KindItem, Node: "f2", Item: "home"})
	wantPlace(t, m, "ui-screen-home", Place{Kind: KindItem, Node: "f1", Item: "home"})
}

// Rule 5 before rule 6: a shell's key is a name no other rule places.
func TestRule5AShellOfAFanoutsOutline(t *testing.T) {
	g := graph(agent("ui-outline"), fanout("ui-design", "ui-outline", agent("ui-screen")))
	m := New(g, state())
	wantPlace(t, m, "ui-outline--shell-signed-in", Place{Kind: KindShell, Node: "ui-design", Shell: "signed-in"})
	wantPlace(t, m, "ui-outline--shell-", none())
	wantPlace(t, m, "ui-screen--shell-nav", none()) // the body is not what the fanout fans out over
}

// Rule 6: a name the rules do not place is none, and no task is guessed from a prefix.
func TestRule6AnyOtherNameIsNotPlaced(t *testing.T) {
	g := graph(agent("ui-outline"), fanout("ui-design", "ui-outline", agent("ui-screen")),
		foreach("tasks", loop("implement", "review")))
	st := state()
	st.Features = tasks("T1")
	m := New(g, st)
	for _, name := range []string{"", "t9-implement", "t9-implement-review", "t1-review", "ui-screen-home", "tasks-t1", "nothing"} {
		wantPlace(t, m, name, none())
	}
}

func TestBoxIsTheGraphsIdOfThePlace(t *testing.T) {
	for _, c := range []struct {
		p    Place
		want string
	}{
		{Place{Kind: KindNode, Node: "spec"}, "spec"},
		{Place{Kind: KindReviewer, Node: "build", Reviewer: "spec"}, "build-spec"},
		{Place{Kind: KindReviewer, Node: "implement", Reviewer: "review", Task: "t1"}, "implement-review"},
		{Place{Kind: KindCopy, Node: "implement", Task: "t1"}, "implement"},
		{Place{Kind: KindItem, Node: "ui-design", Item: "home"}, "ui-design"},
		{Place{Kind: KindShell, Node: "ui-design", Shell: "nav"}, "ui-design"},
		{Place{Kind: KindNone}, ""},
	} {
		if got := c.p.Box(); got != c.want {
			t.Errorf("%+v.Box() = %q, want %q", c.p, got, c.want)
		}
	}
}

func TestWalkGivesTheNodesOfTheRunInOrder(t *testing.T) {
	g := graph(agent("plan"), foreach("tasks", loop("implement"), gate("feature-gate")), agent("retro"))
	st := state()
	st.Features = tasks("T1", "T-2")
	if got, want := New(g, st).Walk(), []Step{
		{ID: "plan", Top: "plan"}, {ID: "tasks", Top: "tasks"}, {ID: "retro", Top: "retro"},
	}; !slices.Equal(got, want) {
		t.Errorf("Walk() before the expansion = %+v, want %+v", got, want)
	}
	st.Expanded = map[string]bool{"tasks": true}
	if got, want := New(g, st).Walk(), []Step{
		{ID: "plan", Top: "plan"},
		{ID: "t1-implement", Top: "tasks", Body: "implement", Task: "t1"},
		{ID: "t1-feature-gate", Top: "tasks", Body: "feature-gate", Task: "t1"},
		{ID: "t-2-implement", Top: "tasks", Body: "implement", Task: "t-2"},
		{ID: "t-2-feature-gate", Top: "tasks", Body: "feature-gate", Task: "t-2"},
		{ID: "retro", Top: "retro"},
	}; !slices.Equal(got, want) {
		t.Errorf("Walk() after the expansion = %+v, want %+v", got, want)
	}
}

// Review focus 4: t1-a-implement is task t1's copy of a-implement and task t1-a's copy of implement. plan.Expand
// refuses that; with a body it accepts, every name it makes has one place, on its own task.
func TestASlugThatExtendsAnotherIsPlacedOnItsOwnTask(t *testing.T) {
	recipe := func(string) (plan.Recipe, error) {
		return plan.Recipe{Realm: "r", Implementer: "prompts/i.md", Checks: []string{"unit"}}, nil
	}
	st := state()
	st.Features = tasks("T1", "T1-A")
	st.Expanded = map[string]bool{"tasks": true}
	fs := []schema.Feature{st.Features[0].Feature, st.Features[1].Feature}

	clash := foreach("tasks", loop("implement"), loop("a-implement"))
	if _, err := plan.Expand(clash, fs, graph(clash), recipe); err == nil {
		t.Fatal("plan.Expand accepted tasks t1 and t1-a with the body nodes implement and a-implement; want a refusal")
	}

	fe := foreach("tasks", loop("implement", "review"), gate("feature-gate"), agent("a"))
	g := graph(fe)
	made, err := plan.Expand(fe, fs, g, recipe)
	if err != nil {
		t.Fatal(err)
	}
	m := New(g, st)
	seen := map[string]bool{}
	for i, n := range made {
		b := fe.Body[i%len(fe.Body)]
		names := map[string]Place{n.ID: {Kind: KindCopy, Node: b.ID, Task: n.Task}}
		for _, rv := range n.Reviewers {
			names[n.SessionKey(rv)] = Place{Kind: KindReviewer, Node: b.ID, Reviewer: rv.ID, Task: n.Task}
		}
		for name, want := range names {
			if seen[name] {
				t.Errorf("plan.Expand made %q twice", name)
			}
			seen[name] = true
			wantPlace(t, m, name, want)
		}
	}
	if len(seen) != 8 { // 2 tasks: 3 body nodes and 1 reviewer each
		t.Errorf("plan.Expand made %d names, want 8", len(seen))
	}
}

// New and Place read no file: the package imports neither os nor io/fs.
func TestTheMapReadsNoFile(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range parsed.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			if path == "os" || path == "io/fs" || path == "io/ioutil" || strings.HasPrefix(path, "os/") {
				t.Errorf("%s imports %s; the map reads no file", f, path)
			}
		}
		checked++
	}
	if checked == 0 {
		t.Fatal("no file of the package was checked")
	}
}
