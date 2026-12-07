package engine

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// The fanout of the UI design runs its screens side by side (change ui-design-per-screen, UI-D05): parallel: N runs
// N sessions together; the state, the ledger and the usage are written under a lock; a cap stops the next launch only.

// together holds each screen session of a fanout inside its agent until want of them are there at once, so a test
// shows sessions that run together, and a run that does not run them together fails.
type together struct {
	gungnir.Agent
	want    int
	mu      sync.Mutex
	arrived int
	all     chan struct{}
}

func newTogether(inner gungnir.Agent, want int) *together {
	return &together{Agent: inner, want: want, all: make(chan struct{})}
}

func (g *together) Run(ctx context.Context, t gungnir.Task) (gungnir.Result, error) {
	if strings.HasPrefix(t.Node, "ui-screen-") {
		g.mu.Lock()
		g.arrived++
		if g.arrived == g.want {
			close(g.all)
		}
		g.mu.Unlock()
		select {
		case <-g.all:
		case <-time.After(10 * time.Second):
			return gungnir.Result{}, fmt.Errorf("the session %s ran alone: %d of %d sessions came together", t.Node, g.arrived, g.want)
		}
	}
	return g.Agent.Run(ctx, t)
}

// parallelRun is a run of the three stages whose fanout runs parallel sessions together, under the caps in budget
// ("" for roomy ones).
func parallelRun(t *testing.T, parallel int, budget string) *run.Run {
	t.Helper()
	outline, recipes, _ := joinParts()
	script := "steps:\n" + step("spec", uiSpec(t)) + step("ui-outline", scriptOutput(t, schema.ContractUIOutline, outline)) +
		step("ui-recipes", scriptOutput(t, schema.ContractUIRecipes, recipes))
	for id, answers := range goodScreens() {
		script += "  ui-screen-" + id + ":\n"
		for _, p := range answers {
			script += screenStep(t, p)
		}
	}
	dir, _ := designFixture(t)
	realms := uiRealms(true)
	realms[0].files["u.md"] = "Design the interface.\n"
	nodes := strings.Replace(fanoutNodes(), "parallel: 1", fmt.Sprintf("parallel: %d", parallel), 1)
	return startRealms(t, realmsSetup{nodes: nodes, script: script, realms: realms, design: dir, budget: budget})
}

func TestParallelFanoutPassesTheRaceDetector(t *testing.T) {
	t.Parallel()
	r := parallelRun(t, 3, "")
	r.Setup.Agents["planner"] = newTogether(r.Setup.Agents["planner"], 3)
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want the run done, its three screen sessions run together", out, err)
	}
	outline, recipes, parts := joinParts()
	want, err := joinUI(outline, recipes, parts, joinInput(t))
	if err != nil {
		t.Fatal(err)
	}
	got, err := loadOutput[schema.UI](r, "ui-design")
	if err != nil {
		t.Fatalf("the output of ui-design: %v", err)
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("the node's output is not the join of the answers:\n got %v\nwant %v", got, want)
	}
	for _, id := range []string{"home", "viewer", "login"} {
		if n := r.State.Attempts["ui-screen-"+id]; n != 1 {
			t.Errorf("sessions of %s = %d, want 1", id, n)
		}
	}
	if r.State.Usage.InTok != 300 || r.State.Usage.Turns != 3 {
		t.Errorf("run usage = %+v, want the three sessions' 300 tokens in and 3 turns", r.State.Usage)
	}
	// Every session wrote its lines whole, and the ledger holds each of them once.
	if got := ledgerNodes(t, r, gungnir.EventNodeStarted); len(got) < 3 {
		t.Errorf("node_started lines = %v, want one for each screen", got)
	}
	finished := 0
	for _, n := range ledgerNodes(t, r, gungnir.EventNodeFinished) {
		if strings.HasPrefix(n, "ui-screen-") {
			finished++
		}
	}
	if finished != 3 {
		t.Errorf("screen sessions finished in the ledger = %d, want 3", finished)
	}
}

func TestACapStopsTheNextLaunchOnly(t *testing.T) {
	t.Parallel()
	// One turn is all the run may use: the two sessions that start together finish, and the third never starts.
	r := parallelRun(t, 2, caps(1000000, 1, 2000000, 2000))
	r.Setup.Agents["planner"] = newTogether(r.Setup.Agents["planner"], 2)
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusStopped || r.State.PendingGate != gungnir.GateBudgetCap {
		t.Fatalf("Advance() = %+v, %v, gate %s; want a stop at budget-cap", out, err, r.State.PendingGate)
	}
	for id, want := range map[string]int{"home": 1, "viewer": 1, "login": 0} {
		if n := r.State.Attempts["ui-screen-"+id]; n != want {
			t.Errorf("sessions of %s = %d, want %d: the sessions running finish, the next one is not launched", id, n, want)
		}
	}
	rec := r.State.Fanouts["ui-design"]
	if rec == nil || !rec.Done["home"] || !rec.Done["viewer"] || rec.Done["login"] {
		t.Errorf("the node's record = %+v; the two answers that came stand, the third screen has none", rec)
	}
}

// The structure check of a screen runs in its session's turn, under the lock of the sessions that run together: a
// screen it refuses is asked again alone in the next round, and the answers of the others stand.
func TestAParallelFanoutAsksARefusedScreenAgainAlone(t *testing.T) {
	t.Parallel()
	bad := scriptedBad(t, "viewer")
	nodes := strings.Replace(fanoutNodes(), "parallel: 1", "parallel: 3", 1)
	r, _, _ := fanoutRun(t, nodes, withScript("viewer", bad, goodPart(t, "viewer")))
	r.Setup.Agents["planner"] = newTogether(r.Setup.Agents["planner"], 3)
	advanceDone(t, r)
	for id, want := range map[string]int{"home": 1, "viewer": 2, "login": 1} {
		if got := r.State.Attempts["ui-screen-"+id]; got != want {
			t.Errorf("sessions of %s = %d, want %d: only the refused screen is asked again", id, got, want)
		}
	}
	if again := promptOf(t, r, "ui-screen-viewer-2"); !strings.Contains(again, joinRefusal(t, "viewer", bad)) {
		t.Errorf("the second prompt of the viewer lacks the reasons:\n%s", again)
	}
	if got, err := loadOutput[schema.UI](r, "ui-design"); err != nil || len(got.Screens) != 3 {
		t.Errorf("the output of ui-design = %+v, %v; want the three screens joined", got, err)
	}
}
