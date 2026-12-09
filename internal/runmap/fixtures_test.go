package runmap_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/graphmap"
	"github.com/ouroboric-dev/odin/internal/plan"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runmap"
	"github.com/ouroboric-dev/odin/internal/runview/runviewtest"
)

// opened is a fixture run as the run view opens it: its state, its pinned graph read through slice 1's reader, the
// map, and the names of its ledger.
type opened struct {
	f     runviewtest.Fixture
	st    *run.State
	g     *schema.Graph
	m     *runmap.Map
	lines []gungnir.Event
}

func open(t *testing.T, f runviewtest.Fixture) opened {
	t.Helper()
	st, err := run.LoadState(f.Dir)
	if err != nil {
		t.Fatal(err)
	}
	pack, text, err := graphmap.GraphText(st.GraphDir)
	if err != nil {
		t.Fatal(err)
	}
	g, err := schema.ParseGraph(pack.Graph, text)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(f.Dir, "ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var lines []gungnir.Event
	for _, line := range bytes.Split(bytes.TrimSpace(b), []byte("\n")) {
		var e gungnir.Event
		if err := json.Unmarshal(line, &e); err != nil {
			t.Fatalf("a line of the ledger of %s does not parse: %v\n%s", f.ID, err, line)
		}
		lines = append(lines, e)
	}
	return opened{f: f, st: st, g: g, m: runmap.New(g, st), lines: lines}
}

func TestEveryNameOfAFixtureRunHasAPlace(t *testing.T) {
	fanout := runviewtest.Fanout(t)
	runs := map[string]runviewtest.Fixture{
		"Gate":    runviewtest.Gate(t),
		"Done":    runviewtest.Done(t),
		"Loop":    runviewtest.Loop(t),
		"Tasks":   runviewtest.Tasks(t),
		"Fanout":  fanout,
		"Resumed": runviewtest.Resumed(t),
	}
	o := open(t, fanout)
	for i, e := range o.lines {
		if e.Name == gungnir.EventNodeStarted && i > 0 && o.lines[i-1].Name == gungnir.EventNodeStarted {
			runs["Cut"] = runviewtest.Cut(t, fanout, i+1) // after the two screen sessions side by side, criterion 13
			break
		}
	}
	if _, ok := runs["Cut"]; !ok {
		t.Fatal("the fanout run has no two node_started lines in a row to cut after")
	}
	for name, f := range runs {
		t.Run(name, func(t *testing.T) {
			o := open(t, f)
			named := 0
			for _, e := range o.lines {
				if e.Node == "" {
					continue
				}
				named++
				if p := o.m.Place(e.Node); p.Kind == runmap.KindNone {
					t.Errorf("line %d, %s: the name %q has no place", e.Seq, e.Name, e.Node)
				}
			}
			if named == 0 {
				t.Error("the ledger names nothing")
			}
			var walk []string
			for _, s := range o.m.Walk() {
				walk = append(walk, s.ID)
			}
			if !slices.Equal(walk, f.Walk) {
				t.Errorf("Walk() = %v\nwant the ids of run.Setup.NodesFor %v", walk, f.Walk)
			}
		})
	}
	t.Run("Tasks/made by plan.Expand", func(t *testing.T) { madeByExpand(t, open(t, runs["Tasks"])) })
	t.Run("Fanout/items and shells", func(t *testing.T) { itemsAndShells(t, open(t, fanout)) })
}

// madeByExpand holds the place of each id and reviewer key plan.Expand makes for the run's tasks to what it was made
// from (spec criterion 5).
func madeByExpand(t *testing.T, o opened) {
	recipe := func(string) (plan.Recipe, error) {
		return plan.Recipe{Realm: "r", Implementer: "prompts/i.md", Checks: []string{"unit"}}, nil
	}
	fs := make([]schema.Feature, len(o.st.Features))
	for i, f := range o.st.Features {
		fs[i] = f.Feature
	}
	if len(fs) < 2 {
		t.Fatalf("the run has %d tasks, want at least 2", len(fs))
	}
	checked := 0
	for _, fe := range o.g.Nodes {
		if fe.Kind != schema.KindForeach {
			continue
		}
		made, err := plan.Expand(fe, fs, o.g, recipe)
		if err != nil {
			t.Fatal(err)
		}
		for i, n := range made {
			b := fe.Body[i%len(fe.Body)]
			want := runmap.Place{Kind: runmap.KindCopy, Node: b.ID, Task: n.Task}
			if got := o.m.Place(n.ID); got != want {
				t.Errorf("Place(%q) = %+v, want %+v", n.ID, got, want)
			}
			for _, rv := range n.Reviewers {
				want := runmap.Place{Kind: runmap.KindReviewer, Node: b.ID, Reviewer: rv.ID, Task: n.Task}
				if got := o.m.Place(n.SessionKey(rv)); got != want {
					t.Errorf("Place(%q) = %+v, want %+v", n.SessionKey(rv), got, want)
				}
			}
			checked++
		}
	}
	if checked == 0 {
		t.Fatal("plan.Expand made no node")
	}
}

// itemsAndShells holds the place of each item's session key and each shell's key of the run's fanouts to the fanout,
// the item and the shell (spec criterion 5). The keys are written as engine.sessionKey and engine.shellKey write them;
// each item's key is also found in the ledger, where the engine wrote it.
func itemsAndShells(t *testing.T, o opened) {
	inLedger := map[string]bool{}
	for _, e := range o.lines {
		inLedger[e.Node] = true
	}
	checked := 0
	for _, n := range o.g.Nodes {
		if n.Kind != schema.KindFanout {
			continue
		}
		ref, ok := o.st.Outputs[n.Over]
		if !ok {
			t.Fatalf("the run keeps no output of %s", n.Over)
		}
		raw, err := os.ReadFile(filepath.Join(o.f.Dir, filepath.FromSlash(ref.Path)))
		if err != nil {
			t.Fatal(err)
		}
		var outline schema.UIOutline
		if err := json.Unmarshal(raw, &outline); err != nil {
			t.Fatal(err)
		}
		if len(outline.Screens) == 0 || len(outline.Shells) == 0 {
			t.Fatalf("the outline %s has %d screens and %d shells, want some of each", n.Over, len(outline.Screens), len(outline.Shells))
		}
		for _, sc := range outline.Screens {
			key := n.Body[0].ID + "-" + sc.ID // engine.sessionKey
			if !inLedger[key] {
				t.Errorf("the ledger names no session %q of the screen %s", key, sc.ID)
			}
			want := runmap.Place{Kind: runmap.KindItem, Node: n.ID, Item: sc.ID}
			if got := o.m.Place(key); got != want {
				t.Errorf("Place(%q) = %+v, want %+v", key, got, want)
			}
			checked++
		}
		for _, sh := range outline.Shells {
			key := n.Over + "--shell-" + sh.Name // engine.shellKey
			want := runmap.Place{Kind: runmap.KindShell, Node: n.ID, Shell: sh.Name}
			if got := o.m.Place(key); got != want {
				t.Errorf("Place(%q) = %+v, want %+v", key, got, want)
			}
			checked++
		}
	}
	if checked == 0 {
		t.Fatal("the run has no fanout")
	}
}
