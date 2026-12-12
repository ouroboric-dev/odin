package engine

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// viewNodes are the UI design, then a plan that reads it, and the tasks node that checks the plan against it.
const viewNodes = `  - { id: spec, kind: agent, role: planner, prompt: p.md, scratch: true, input: [decisions, refusal], output: ygg.spec/v1 }
  - { id: ui-design, kind: agent, role: planner, prompt: u.md, scratch: true, when: ui-realm, input: [spec, design_input, rejection], output: ygg.ui/v1 }
  - { id: plan, kind: agent, role: planner, prompt: p.md, scratch: true, input: [spec, ui-design, rejection, refusal], output: ygg.plan/v1 }
  - { id: ready, kind: tasks, from: plan, leaves: docs/leaves.yaml, back_to: plan }
`

// stateUI is the gallery's design with one failure state on the viewer: the link of a photo that has expired.
func stateUI() schema.UI {
	u := galleryUI()
	u.Screens[1].States = []schema.State{{ID: "expired", Name: "Expired link", Requirement: "An expired link shows that it has expired.",
		Prototype: `<main class="ds-page"><p>This link has expired.</p></main>`}}
	return u
}

// viewContract is a contract of the photo route, with an example for the success answer and, when withGone, for 410.
func viewContract(withGone bool) string {
	gone := "        '410': { description: Gone }\n"
	if withGone {
		gone = "        '410':\n          description: Gone\n          content:\n            application/json:\n              example: { error: expired }\n"
	}
	return "openapi: 3.0.3\ninfo: { title: Photos, version: '1' }\npaths:\n  /api/photos/1:\n    get:\n      responses:\n" +
		"        '200':\n          description: A photo\n          content:\n            application/json:\n              example: { id: 1 }\n" + gone
}

func viewTask(id, layer string, contract string, views ...schema.View) schema.PlanTask {
	t := taskOf(id, layer, "S")
	t.Contract, t.Screens = contract, views
	return t
}

var (
	homeView    = schema.View{Screen: "home"}
	viewerView  = schema.View{Screen: "viewer"}
	expiredView = schema.View{Screen: "viewer", State: "expired", Answer: &schema.ViewAnswer{Method: "GET", Path: "/api/photos/1", Status: 410}}
)

func viewRun(t *testing.T, ui schema.UI, plans ...string) *run.Run {
	t.Helper()
	dir, _ := designFixture(t)
	realms := uiRealms(true)
	realms[0].files["u.md"] = "Design the interface.\n"
	script := "steps:\n" + step("spec", uiSpec(t)) + step("ui-design", scriptOutput(t, schema.ContractUI, ui)) + "  plan:\n"
	for _, p := range plans {
		script += "    - result: { status: ok, summary: planned, output: " + p + " }\n"
	}
	r := startRealms(t, realmsSetup{nodes: viewNodes, script: script, realms: realms, design: dir})
	writeLeaves(t, r, galleryLeaves)
	return r
}

// A screen of the UI design that no task lists would never be built, and never photographed: the plan goes back.
func TestAScreenInNoTaskSendsThePlanBack(t *testing.T) {
	t.Parallel()
	missing := planOf(taskOf("p-T001", "repos/api", "S"), viewTask("p-T002", "repos/web", "", homeView))
	whole := planOf(taskOf("p-T001", "repos/api", "S"), viewTask("p-T002", "repos/web", "", homeView, viewerView))
	r := viewRun(t, galleryUI(), missing, whole)
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	if r.State.Attempts["plan"] != 2 || r.State.Returns["ready"] != 1 {
		t.Errorf("the planner ran %d times and the plan went back %d times; want 2 and 1", r.State.Attempts["plan"], r.State.Returns["ready"])
	}
	if p := promptOf(t, r, "plan-2"); !strings.Contains(p, "the screen viewer is in no task") {
		t.Errorf("the second prompt does not tell the planner which screen is in no task:\n%s", p)
	}
	// features.json holds the views the plan gave.
	if n := len(r.State.Features); n != 2 || len(r.State.Features[1].Screens) != 2 || r.State.Features[1].Screens[1].Screen != "viewer" {
		t.Errorf("features = %+v; want the task's two views", r.State.Features)
	}
}

func TestTheReadinessCheckOfViews(t *testing.T) {
	t.Parallel()
	web := func(layer string) bool { return layer == "repos/web" }
	task := func(layer, contract string, views ...schema.View) schema.Feature {
		return schema.FeaturesFromPlan(schema.Plan{Tasks: []schema.PlanTask{viewTask("p-T001", layer, contract, views...)}})[0]
	}
	ui := stateUI()
	for _, c := range []struct {
		name  string
		fs    []schema.Feature
		ui    *schema.UI
		want  string // "" for a plan with no problem
		bound string // the run's binding contract, "" for none
	}{
		{"a whole plan", []schema.Feature{task("repos/web", viewContract(true), homeView, viewerView, expiredView)}, &ui, "", ""},
		{"no views, no design", []schema.Feature{task("repos/api", "")}, nil, "", ""},
		{"an unknown screen", []schema.Feature{task("repos/web", "", homeView, viewerView, schema.View{Screen: "cart"})}, &ui, "the view cart is not in the UI design", ""},
		{"an unknown state", []schema.Feature{task("repos/web", viewContract(true), homeView, viewerView, schema.View{Screen: "viewer", State: "gone", Answer: expiredView.Answer})}, &ui, "the state gone of the screen viewer is not in the UI design", ""},
		{"a state in no task", []schema.Feature{task("repos/web", "", homeView, viewerView)}, &ui, "the state expired of the screen viewer is in no task", ""},
		{"a state's answer with no example", []schema.Feature{task("repos/web", viewContract(false), homeView, viewerView, expiredView)}, &ui, "GET /api/photos/1 410 has no example in the contract", ""},
		{"a state's answer with no contract", []schema.Feature{task("repos/web", "", homeView, viewerView, expiredView)}, &ui, "GET /api/photos/1 410 has no example in the contract", ""},
		{"a view on a leaf with no user interface", []schema.Feature{task("repos/api", "", homeView), task("repos/web", "", viewerView, expiredView)}, &ui, "a leaf with no user interface", ""},
		{"a view with a state and no answer", []schema.Feature{task("repos/web", viewContract(true), homeView, viewerView, schema.View{Screen: "viewer", State: "expired"})}, &ui, "names no answer", ""},
		// In a run with a binding contract (CS-T04), no task carries contract text: the example is the binding contract's.
		{"a state's answer with an example in the binding contract", []schema.Feature{task("repos/web", "", homeView, viewerView, expiredView)}, &ui, "", viewContract(true)},
		{"a state's answer with no example in the binding contract", []schema.Feature{task("repos/web", viewContract(true), homeView, viewerView, expiredView)}, &ui, "GET /api/photos/1 410 has no example in the binding contract", viewContract(false)},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := viewProblems(c.fs, c.ui, web, c.bound)
			var text []string
			for _, p := range got {
				text = append(text, p.Task+": "+p.Text)
			}
			all := strings.Join(text, "\n")
			if c.want == "" && len(got) != 0 || c.want != "" && !strings.Contains(all, c.want) {
				t.Errorf("problems = %q; want %q", all, c.want)
			}
		})
	}
}

// designStateUI is stateUI with a state of the design only on the home screen: the list before any gallery.
func designStateUI() schema.UI {
	u := stateUI()
	u.Screens[1].States[0].Kind = schema.StateFailure
	u.Screens[0].States = []schema.State{{ID: "none", Name: "No gallery yet", Kind: schema.StateEmpty, Prototype: `<main class="ds-page"><p>No gallery yet.</p></main>`}}
	return u
}

// The plan, the readiness check and the capture rung read only the states of kind failure (spec §4.2): a state of the
// design only is drawn and shown at the UI gate, and it is in no task and in no picture of the built product.
func TestThePlanReadsOnlyFailureStates(t *testing.T) {
	t.Parallel()
	ui := designStateUI()
	noneView := schema.View{Screen: "home", State: "none", Answer: expiredView.Answer}
	web := func(layer string) bool { return layer == "repos/web" }
	feature := func(views ...schema.View) []schema.Feature {
		return schema.FeaturesFromPlan(schema.Plan{Tasks: []schema.PlanTask{viewTask("p-T001", "repos/web", viewContract(true), views...)}})
	}
	// The readiness check: the plan is whole without the state of the design only, and a task may not list it.
	if got := viewProblems(feature(homeView, viewerView, expiredView), &ui, web, ""); len(got) != 0 {
		t.Errorf("problems of a plan that lists the screens and the failure state = %+v, want none", got)
	}
	got := viewProblems(feature(homeView, viewerView, expiredView, noneView), &ui, web, "")
	if len(got) != 1 || !strings.Contains(got[0].Text, "the state none of the screen home is a state of the design only (empty)") {
		t.Errorf("problems of a task that lists a state of the design only = %+v, want one that says so", got)
	}

	// The plan session is shown the failure state and not the other, and its plan is ready at once.
	plan := planOf(taskOf("p-T001", "repos/api", "S"), viewTask("p-T002", "repos/web", viewContract(true), homeView, viewerView, expiredView))
	r := viewRun(t, ui, plan)
	advanceDone(t, r)
	if r.State.Attempts["plan"] != 1 || r.State.Returns["ready"] != 0 {
		t.Errorf("the planner ran %d times and the plan went back %d times; want 1 and 0", r.State.Attempts["plan"], r.State.Returns["ready"])
	}
	section := sectionOf(t, promptOf(t, r, "plan-1"), "ui-design")
	for _, want := range []string{`"id": "expired"`, `"kind": "failure"`, "An expired link shows that it has expired."} {
		if !strings.Contains(section, want) {
			t.Errorf("the plan's input lacks %q:\n%s", want, section)
		}
	}
	for _, bad := range []string{"No gallery yet", `"kind": "empty"`, "home.none.html"} {
		if strings.Contains(section, bad) {
			t.Errorf("the plan's input holds %q, of a state of the design only:\n%s", bad, section)
		}
	}

	// The capture rung: the views of the task, and no picture of the state of the design only.
	i := slices.IndexFunc(r.State.Features, func(f schema.FeatureRecord) bool { return len(f.Screens) > 0 })
	if i < 0 {
		t.Fatalf("features = %+v, want the task with the views", r.State.Features)
	}
	n := schema.Node{ID: "web", Task: r.State.Features[i].Slug()}
	p, err := planCapture(r, n)
	if err != nil || p == nil || len(p.views) != 3 {
		t.Fatalf("planCapture() = %+v, %v; want the three views of the task", p, err)
	}
	if names := strings.Join(p.names, " "); !strings.Contains(names, "viewer.expired.") || strings.Contains(names, "home.none.") {
		t.Errorf("the pictures = %s, want the failure state's and none of the state of the design only", names)
	}
	r.State.Features[i].Screens = append(r.State.Features[i].Screens, noneView)
	if _, err := planCapture(r, n); err == nil || !strings.Contains(err.Error(), "home/none") || !strings.Contains(err.Error(), "not a failure state") {
		t.Errorf("planCapture() of a task that lists a state of the design only = %v, want it refused", err)
	}
}
