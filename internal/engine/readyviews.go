package engine

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"go.yaml.in/yaml/v3"
)

// The readiness of a plan's views (spec §4.2, change reviewer screenshots): a task lists the screens of the UI design
// that it builds, and a screen or a failure state that no task lists would never be built or photographed. Only the
// states of kind failure are read (change ui-design-quality): a state of the design only is in no task.

// viewProblems applies the Definition of Ready to the views of fs. ui is the run's UI design, nil when the run has
// none; hasUI says whether the leaf at a path has a user interface. bound is the run's binding contract, "" when it has
// none: a task then carries no contract text, and the example of a state's answer is the binding contract's (change
// binding-contract-and-scenarios). Every problem is listed.
func viewProblems(fs []schema.Feature, ui *schema.UI, hasUI func(layer string) bool, bound string) []schema.Problem {
	var ps []schema.Problem
	add := func(f schema.Feature, format string, a ...any) {
		ps = append(ps, schema.Problem{Task: f.ID, Text: fmt.Sprintf(format, a...)})
	}
	var design schema.UI
	if ui != nil {
		design = *ui
	}
	screens := map[string]schema.Screen{}
	for _, s := range design.Screens {
		screens[s.ID] = s
	}
	listed := map[string]bool{} // "screen" and "screen/state" that a task lists
	for _, f := range fs {
		if len(f.Screens) > 0 && !hasUI(f.Layer) {
			add(f, "lists screens, and its layer %s is a leaf with no user interface: only a leaf of a UI realm builds screens", f.Layer)
		}
		for _, v := range f.Screens {
			s, ok := screens[v.Screen]
			switch {
			case !ok:
				add(f, "the view %s is not in the UI design (its screens: %s)", v.Screen, strings.Join(screenIDs(design), ", "))
				continue
			case v.State == "":
				listed[v.Screen] = true
				continue
			}
			switch i := slices.IndexFunc(s.States, func(st schema.State) bool { return st.ID == v.State }); {
			case i < 0:
				add(f, "the state %s of the screen %s is not in the UI design", v.State, v.Screen)
				continue
			case !s.States[i].IsFailure():
				add(f, "the state %s of the screen %s is a state of the design only (%s): a task lists a screen and its failure states, so take it out", v.State, v.Screen, s.States[i].Kind)
				continue
			}
			listed[v.Screen+"/"+v.State] = true
			switch {
			case v.Answer == nil:
				add(f, "the view %s/%s names no answer of its contract that brings the state about", v.Screen, v.State)
			case bound != "" && !hasExample(bound, *v.Answer):
				add(f, "the answer %s %s %d has no example in the binding contract: name an answer of the contract that has one, so the state can be shown", v.Answer.Method, v.Answer.Path, v.Answer.Status)
			case bound == "" && !hasExample(f.Contract, *v.Answer):
				add(f, "the answer %s %s %d has no example in the contract: give one, so the state can be shown", v.Answer.Method, v.Answer.Path, v.Answer.Status)
			}
		}
	}
	if len(fs) > 0 {
		last := fs[0]
		for _, s := range design.Screens {
			if !listed[s.ID] {
				add(last, "the screen %s is in no task: list it in the screens of the task that builds it", s.ID)
			}
			for _, st := range s.States {
				if st.IsFailure() && !listed[s.ID+"/"+st.ID] {
					add(last, "the state %s of the screen %s is in no task: list it, with the answer that brings it about, in the screens of the task that builds it", st.ID, s.ID)
				}
			}
		}
	}
	return ps
}

func screenIDs(u schema.UI) []string {
	var ids []string
	for _, s := range u.Screens {
		ids = append(ids, s.ID)
	}
	return ids
}

// hasExample reports whether the OpenAPI contract gives an example for the answer a: under its path, method and
// status, in some media type, an example or a non-empty list of examples.
func hasExample(contract string, a schema.ViewAnswer) bool {
	var doc map[string]any
	if yaml.Unmarshal([]byte(contract), &doc) != nil {
		return false
	}
	at := doc
	for _, key := range []string{"paths", a.Path, strings.ToLower(a.Method), "responses", strconv.Itoa(a.Status), "content"} {
		next, ok := at[key].(map[string]any)
		if !ok {
			return false
		}
		at = next
	}
	for _, media := range at {
		m, ok := media.(map[string]any)
		if !ok {
			continue
		}
		if _, has := m["example"]; has {
			return true
		}
		if ex, ok := m["examples"].(map[string]any); ok && len(ex) > 0 {
			return true
		}
	}
	return false
}

// uiDesignOf returns the UI design that the planner node plan read, nil when it read none or the stage was skipped.
func uiDesignOf(r *run.Run, plan string) (*schema.UI, error) {
	for _, n := range r.Nodes() {
		if n.ID != plan {
			continue
		}
		for _, in := range n.Input {
			if schema.Contract(r.State.Outputs[in].Contract) != schema.ContractUI {
				continue
			}
			u, err := loadOutput[schema.UI](r, in)
			if err != nil {
				return nil, err
			}
			if u.Blocked != nil {
				return nil, nil
			}
			return &u, nil
		}
	}
	return nil, nil
}

// layerHasUI returns, for the leaves of the project and of spec (nil for none), whether the leaf at a path is of a
// realm whose leaf has a user interface (spec §9.4). A path that is no leaf has none.
func layerHasUI(r *run.Run, spec *schema.Leaves) (func(string) bool, error) {
	realmOf := map[string]string{}
	if u := r.Setup.Project.Umbrella; u != nil {
		for _, p := range u.Paths() {
			realmOf[p] = u.Children[p].Realm
		}
	}
	var pins []schema.Pin
	if spec != nil {
		for _, p := range spec.Paths() {
			realmOf[p] = spec.Leaves[p].Realm
		}
		pins = leavesPins(spec)
	}
	rs, _, err := r.PlanRealms(pins)
	if err != nil {
		return nil, err
	}
	return func(layer string) bool {
		rl := rs.Realms[realmOf[layer]]
		return rl != nil && rl.Pack.Leaf != nil && rl.Pack.Leaf.UI
	}, nil
}
