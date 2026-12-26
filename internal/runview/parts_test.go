package runview

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// The view has the parts of a run in their order, each with how far it is, and the lines of the gate, whole, for the one that waits.
func TestTheViewHasTheParts(t *testing.T) {
	t.Parallel()
	const api, web, report, line = "repos/api", "repos/web", "tools/report", `push the branch, "merge" it. Then run: ygg run approve x part-done`
	project := t.TempDir()
	build := func(n int, edit func(*run.State)) string {
		id := fmt.Sprintf("20261226-09000%d-a1b2c3", n)
		dir := place(t, fixture(t, "Gate"), project, id, func(st *run.State) {
			st.Status, st.Pending, st.PendingGate = run.StatusFailed, "", ""
			st.Parts = []run.PartRecord{{Part: schema.Part{Repository: api, Alone: "x"}, Start: "a1"}, {Part: schema.Part{Repository: web, Alone: "x"}},
				{Part: schema.Part{Repository: report, Alone: "x"}}}
			st.Features = []schema.FeatureRecord{{Feature: schema.Feature{ID: "x-T001", Title: "x", Layer: api}, Status: schema.TaskDoing}}
			st.Leaves = map[string]run.LeafRecord{api: {Base: "a1"}, web: {Base: "b1"}}
			edit(st)
		})
		raw, err := json.Marshal(schema.Delivery{Version: 1, Run: id, Repositories: []schema.DeliveredRepo{{Path: api, Kind: "leaf", GitDir: "/x", Branch: run.Branch(id),
			State: "delivered", Base: strings.Repeat("a", 40), Landed: strings.Repeat("b", 40)}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, schema.DeliveryFile), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	landed := func(st *run.State) {
		st.Leaves[api] = run.LeafRecord{Base: strings.Repeat("a", 40), Landed: strings.Repeat("b", 40)}
		st.Parts[1].Start, st.Parts[1].On, st.Leaves[web] = "b1", []string{api}, run.LeafRecord{Base: "b1", Landed: "b2"}
	}
	waits := func(st *run.State) {
		landed(st)
		st.Status, st.Pending, st.PendingGate = run.StatusStopped, "x", gungnir.GatePartDone
		st.Parts[2].Waits = []run.PartWait{{Repository: api, Short: "merge it.", Do: line}}
	}
	for i, c := range []struct {
		name string
		edit func(*run.State)
		want string
	}{
		{"the first part is built", func(*run.State) {}, "repos/api building, repos/web todo, tools/report todo"},
		{"the second one is built on what landed", landed, "repos/api delivered, repos/web building after repos/api, tools/report todo"},
		{"more landed after the delivery", func(st *run.State) {
			st.Leaves[api] = run.LeafRecord{Base: strings.Repeat("a", 40), Landed: strings.Repeat("c", 40)}
		}, "repos/api building, repos/web todo, tools/report todo"},
		{"the first one changed nothing", func(st *run.State) { st.Features[0].Status = schema.TaskDone }, "repos/api delivered, repos/web todo, tools/report todo"},
		{"the last one waits", waits, "repos/api delivered, repos/web building after repos/api, tools/report waiting"},
		{"it waits for live", func(st *run.State) { waits(st); st.Parts[0].Merged = "a4" }, "repos/api merged, repos/web building, tools/report waiting"},
	} {
		v := viewOf(t, NewReader(1), build(i, c.edit))
		var got []string
		for _, p := range v.Parts {
			said := p.Repository + " " + string(p.State)
			if len(p.MergeFirst) > 0 {
				said += " after " + strings.Join(p.MergeFirst, ", ")
			}
			got = append(got, said)
			var want []string
			if p.State == schema.PartWaiting {
				want = []string{`"repos/api": ` + line}
			}
			if !slices.Equal(p.Lines, want) {
				t.Errorf("%s: %s has the lines %q, want %q", c.name, p.Repository, p.Lines, want)
			}
		}
		if s := strings.Join(got, ", "); s != c.want {
			t.Errorf("%s: the parts are %s\nwant %s", c.name, s, c.want)
		}
	}

	v, err := NewReader(1).View(build(9, func(st *run.State) { waits(st); st.Parts[2].Waits = nil }))
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Check(); err == nil || !strings.Contains(err.Error(), "has no line that says for what") {
		t.Errorf("Check() of a part that waits with no line = %v", err)
	}
}
