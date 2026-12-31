package engine

import (
	"context"
	"maps"
	"strings"
	"sync"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/run"
)

// eachWith gives each step of models its own model at an endpoint of its own, and returns what the sessions of each step
// were asked with: "<adapter of the step> <model that was sent>".
func eachWith(t *testing.T, r *run.Run, models map[string]string) func() map[string]string {
	t.Helper()
	var mu sync.Mutex
	asked := map[string]string{}
	for i := range r.Setup.Steps {
		st := &r.Setup.Steps[i]
		model, ok := models[st.Name]
		if !ok {
			t.Fatalf("the test gives the step %s no model", st.Name)
		}
		st.Choice.Model, st.Endpoint, st.Place.Model = model, "at-"+model, model+"-there"
		name := st.Name
		r.Setup.Agents[name] = wrapped{r.Setup.Agents[name], func(ctx context.Context, task gungnir.Task, a gungnir.Agent) (gungnir.Result, error) {
			mu.Lock()
			defer mu.Unlock()
			asked[task.Node] = name + " " + task.Model
			return a.Run(ctx, task)
		}}
	}
	return func() map[string]string { return asked }
}

// Two steps with one role and two models start two different sessions, each with the adapter, the model and the price of
// its own step.
func TestTwoStepsOfOneRole(t *testing.T) {
	t.Parallel()
	nodes := "  - { id: a, kind: agent, role: planner, prompt: p.md, repo: repos/app, input: [rejection], output: ygg.implement/v1 }\n" +
		"  - { id: b, kind: agent, role: planner, prompt: p.md, repo: repos/app, input: [rejection], output: ygg.implement/v1 }\n"
	result := "    - result: { status: ok, usage: { in: 10, out: 1, turns: 1, cost_usd: 0.5 }, output: '{\"summary\": \"done\"}' }\n"
	r := start(t, "key-points", "", nodes, "steps:\n  a:\n"+result+"  b:\n"+result)
	asked := eachWith(t, r, map[string]string{"a": "opus", "b": "glimmer"})
	model := map[string]schema.EndpointModel{"opus": homeModel(), "glimmer": homeModel()}
	r.Setup.Config.Endpoints = map[string]schema.Endpoint{"at-opus": {Models: model}, "at-glimmer": {Paid: true, Models: model}}
	r.Setup.Config.Budget.PerRun.USD, r.Setup.Config.Budget.PerDay.USD = 10, 10
	f := newFake()
	half := sentReport(whole(known(20_000, 0, 0, 10_000, nil)))
	f.reports["a"], f.reports["b"] = []gateway.Report{half}, []gateway.Report{half}
	r.Gateway = f
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	if want := map[string]string{"a": "a opus-there", "b": "b glimmer-there"}; !maps.Equal(asked(), want) {
		t.Errorf("the sessions were asked with %v, want %v", asked(), want)
	}
	text := ledgerText(t, r)
	for _, want := range []string{`"gen_ai.request.model":"opus"`, `"gen_ai.request.model":"glimmer"`} {
		if !strings.Contains(text, want) {
			t.Errorf("the ledger lacks %s:\n%s", want, text)
		}
	}
	if u := r.State.Usage; !near(u.BilledUSD, 0.05) || !near(u.CostUSD, 0.1) {
		t.Errorf("billed $%v of $%v, want the $0.05 of the step that is paid by use, and nothing that a program printed", u.BilledUSD, u.CostUSD)
	}
}

func TestAReviewerHasItsOwnModel(t *testing.T) {
	t.Parallel()
	r := startReview(t, "key-points", "steps:\n  build:\n    - actions: [ "+write("build.txt", "done")+" ]\n      result: { status: ok, output: '{\"summary\": \"done\"}' }\n"+
		"  build-spec:\n    - result: { status: ok, report: [] }\n")
	asked := eachWith(t, r, map[string]string{"build": "glimmer", "build-spec": "opus"})
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	if want := map[string]string{"build": "build glimmer-there", "build-spec": "build-spec opus-there"}; !maps.Equal(asked(), want) {
		t.Errorf("the sessions were asked with %v, want %v", asked(), want)
	}
}

// The step of a session is found from what names the session: a task's copy of a node, a reviewer of one, and a screen of a
// fanout belong to the step of the graph.
func TestTheStepOfASession(t *testing.T) {
	t.Parallel()
	rv := &schema.Reviewer{ID: "quality"}
	for want, got := range map[string]string{
		"plan":              stepOf(schema.Node{ID: "plan"}, nil, nil),
		"implement":         stepOf(schema.Node{ID: "t1-implement", Task: "t1"}, nil, nil),
		"implement-quality": stepOf(schema.Node{ID: "t1-implement", Task: "t1"}, rv, nil),
		"screen":            stepOf(schema.Node{ID: "screen-home"}, nil, map[string]string{extraScreen: "home"}),
		"build-quality":     stepOf(schema.Node{ID: "build"}, rv, map[string]string{schema.SourceScreens: "{}"}),
	} {
		if got != want {
			t.Errorf("the step is %q, want %q", got, want)
		}
	}
}

// submitting is an adapter whose sessions hand back their answer through submit.
type submitting struct{ gungnir.Agent }

func (submitting) Submits() bool { return true }

// How an answer is handed back goes by the adapter of the session's own step: not by the implementer's for a reviewer, and
// for a screen by that of its node.
func TestTheAnswerIsAskedForAsTheStepsAdapterTakesIt(t *testing.T) {
	t.Parallel()
	const submit = "Hand back your answer by calling the tool `submit`"
	says := func(r *run.Run, session string, want bool) {
		t.Helper()
		if got := strings.Contains(promptOf(t, r, session), submit); got != want {
			t.Errorf("the prompt of %s says to submit: %v, want %v", session, got, want)
		}
	}
	// What the sessions answer is not looked at: the script submits nothing.
	r := startReview(t, "key-points", "steps:\n  build:\n    - actions: [ "+write("build.txt", "done")+" ]\n      result: { status: ok, output: '{\"summary\": \"done\"}' }\n"+
		"  build-spec:\n    - result: { status: ok, report: [] }\n")
	r.Setup.Agents["build-spec"] = submitting{r.Setup.Agents["build-spec"]}
	if _, err := Advance(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	says(r, "build-1", false)
	says(r, "build-spec-1", true)

	r, _, _ = fanoutRun(t, fanoutNodes(), goodScreens())
	r.Setup.Agents["ui-screen"] = submitting{r.Setup.Agents["ui-screen"]}
	if _, err := Advance(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	says(r, "ui-outline-1", false)
	says(r, "ui-screen-home-1", true)
}
