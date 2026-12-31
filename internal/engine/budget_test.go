package engine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/budget"
	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
)

var twoNodes = "  - { id: a, kind: agent, role: planner, prompt: p.md, repo: repos/app, input: [rejection], output: ygg.implement/v1 }\n  - { id: b, kind: agent, role: planner, prompt: p.md, repo: repos/app, input: [rejection], output: ygg.implement/v1 }\n"

const spendScript = `steps:
  a:
    - actions: [ { write: { path: a.txt, content: "a\n" } } ]
      result: { status: ok, summary: did a, usage: { in: 100, out: 20, cache: 1000, turns: 3, cost_usd: 0.25 }, output: '{"summary": "done"}' }
  b:
    - actions: [ { write: { path: b.txt, content: "b\n" } } ]
      result: { status: ok, summary: did b, usage: { in: 10, out: 1, turns: 1 }, output: '{"summary": "done"}' }
    - result: { status: ok, summary: did b again, usage: { in: 10, out: 1, turns: 1 }, output: '{"summary": "done"}' }
`

func caps(runTokens, runTurns, dayTokens, dayTurns int) string {
	return "budget:\n  per_run: { tokens: " + itoa(runTokens) + ", turns: " + itoa(runTurns) + " }\n  per_day: { tokens: " + itoa(dayTokens) + ", turns: " + itoa(dayTurns) + " }\n"
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

// reopen closes the run and opens it again from its files, as ygg run resume or approve does, so a
// change to factory.yaml takes effect.
func reopen(t *testing.T, r *run.Run) *run.Run {
	t.Helper()
	id, project := r.State.ID, r.Project
	r.Close()
	r2, err := run.Open(context.Background(), project, id, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r2.Close() })
	return r2
}

func today(t *testing.T, r *run.Run) gungnir.Usage {
	t.Helper()
	// A run that went over midnight spent on two days.
	j := r.Setup.Journal
	u, err := j.Day(r.State.Created)
	if err == nil && j.File(time.Now()) != j.File(r.State.Created) {
		var next gungnir.Usage
		next, err = j.Day(time.Now())
		u = u.Add(next)
	}
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestASessionsUsageIsCountedInTheRunAndInTheDaysJournal(t *testing.T) {
	t.Parallel()
	r := start(t, "key-points", "", twoNodes, spendScript)
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	want := gungnir.Usage{InTok: 110, OutTok: 21, CacheTok: 1000, Turns: 4, CostUSD: 0.25}
	if r.State.Usage != want {
		t.Errorf("run usage = %+v, want %+v", r.State.Usage, want)
	}
	if got := today(t, r); got != want {
		t.Errorf("the day's journal = %+v, want %+v", got, want)
	}
}

func TestAFailedSessionsUsageStillCounts(t *testing.T) {
	t.Parallel()
	script := "steps:\n  a:\n    - error: timed out half way\n      usage: { in: 500, out: 50, turns: 4 }\n"
	r := start(t, "key-points", "", twoNodes, script)
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusFailed {
		t.Fatalf("Advance() = %+v, %v; want failed", out, err)
	}
	if u := r.State.Usage; u.InTok != 500 || u.OutTok != 50 || u.Turns != 4 {
		t.Errorf("run usage = %+v; a session that timed out still spent its tokens", u)
	}
	if u := today(t, r); u.InTok != 500 || u.Turns != 4 {
		t.Errorf("the day's journal = %+v", u)
	}
	if !strings.Contains(ledgerText(t, r), `"event":"node_failed"`) || !strings.Contains(ledgerText(t, r), `"gen_ai.usage.input_tokens":500`) {
		t.Errorf("the failed session's usage is not in the ledger:\n%s", ledgerText(t, r))
	}
}

func TestARunThatReachesItsCapStopsAtBudgetCapInEveryModeBeforeTheNextSession(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"key-points", "unattended", "step-by-step"} {
		r := startWith(t, setup{mode: mode, nodes: twoNodes, script: spendScript, budget: caps(120, 100, 200000, 200)})
		out, err := Advance(context.Background(), r)
		if err != nil || out.Status != run.StatusStopped || r.State.PendingGate != gungnir.GateBudgetCap || out.Gate != "b" {
			t.Fatalf("%s: Advance() = %+v, %v, gate %s; want a stop at budget-cap before node b", mode, out, err, r.State.PendingGate)
		}
		if r.State.Attempts["b"] != 0 {
			t.Errorf("%s: node b started %d sessions over the cap", mode, r.State.Attempts["b"])
		}
		text := ledgerText(t, r)
		if !strings.Contains(text, `"event":"gate_pending"`) || !strings.Contains(text, "budget-cap") || !strings.Contains(text, "per-run tokens cap is reached: 120 used of 120") {
			t.Errorf("%s: the ledger doesn't say why:\n%s", mode, text)
		}
		gate, _ := os.ReadFile(filepath.Join(r.Dir, "gates", "b-0.md"))
		if !strings.Contains(string(gate), "budget-cap") || !strings.Contains(string(gate), "factory.yaml") {
			t.Errorf("%s: the gate file doesn't tell the operator what to do:\n%s", mode, gate)
		}
	}
}

// A run takes a changed config of a project only as a person names it, so the stop says that too.
func TestTheCapStopNamesTheConfigOfAProject(t *testing.T) {
	t.Parallel()
	for name, inside := range map[string]bool{"in a project": true, "outside every project": false} {
		o := startOptions(t, setup{nodes: twoNodes, script: spendScript, budget: caps(120, 100, 200000, 200)})
		if inside {
			data, err := os.ReadFile(o.Config)
			if err != nil {
				t.Fatal(err)
			}
			text := strings.ReplaceAll(string(data), "script: script.yaml", "script: "+filepath.Join(filepath.Dir(o.Config), "script.yaml"))
			o.Config = filepath.Join(o.Project, "my conf", "factory.yaml")
			if err := os.Mkdir(filepath.Dir(o.Config), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(o.Config, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		r, err := run.Start(bg, o)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { r.Close() })
		if out, err := Advance(bg, r); err != nil || r.State.PendingGate != gungnir.GateBudgetCap {
			t.Fatalf("%s: Advance() = %+v, %v; want a stop at budget-cap", name, out, err)
		}
		gate, _ := os.ReadFile(filepath.Join(r.Dir, "gates", "b-0.md"))
		if got := strings.Contains(string(gate), "--config '"+o.Config+"'"); got != inside || !strings.Contains(string(gate), "Raise the cap in factory.yaml") {
			t.Errorf("%s: the stop names --config: %v, want %v:\n%s", name, got, inside, gate)
		}
	}
}

func TestApprovingBudgetCapDoesNotWaiveTheCapButRaisingItDoes(t *testing.T) {
	t.Parallel()
	r := startWith(t, setup{nodes: twoNodes, script: spendScript, budget: caps(120, 100, 200000, 200)})
	if out, _ := Advance(context.Background(), r); out.Status != run.StatusStopped {
		t.Fatalf("Advance() = %+v", out)
	}
	if err := Approve(context.Background(), r, "b", Note(r, "b", "go on")); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusStopped || r.State.PendingGate != gungnir.GateBudgetCap {
		t.Fatalf("Advance() = %+v, %v; approving does not lift a cap that is still reached", out, err)
	}
	if err := Reject(context.Background(), r, "b", Reason("no")); err == nil {
		t.Error("a hard stop took a rejection")
	}
	// The operator raises the cap in factory.yaml; the run is opened again and approved.
	cfg, _ := os.ReadFile(r.Setup.ConfigPath)
	if err := os.WriteFile(r.Setup.ConfigPath, []byte(strings.Replace(string(cfg), "tokens: 120", "tokens: 1000", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	r = reopen(t, r)
	if err := Approve(context.Background(), r, "b", Note(r, "b", "raised the cap")); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want done after the cap was raised", out, err)
	}
	if !strings.Contains(ledgerText(t, r), `"event":"config_changed"`) {
		t.Error("the raised cap is not in the ledger as a config change")
	}
}

func TestThePerDayCapCountsWhatOtherRunsSpent(t *testing.T) {
	t.Parallel()
	journal := filepath.Join(t.TempDir(), "spend")
	j := &budget.Journal{Dir: journal}
	if err := j.Append(budget.Entry{Run: "20261016-090000-aaaaaa", Project: "/another/project", Node: "x", Usage: gungnir.Usage{InTok: 1990, OutTok: 10, Turns: 5}}); err != nil {
		t.Fatal(err)
	}
	r := startWith(t, setup{nodes: twoNodes, script: spendScript, journal: journal, budget: caps(100000, 100, 2000, 200)})
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusStopped || r.State.PendingGate != gungnir.GateBudgetCap || out.Gate != "a" || r.State.Attempts["a"] != 0 {
		t.Fatalf("Advance() = %+v, %v; want a stop at budget-cap before the first session", out, err)
	}
	if !strings.Contains(ledgerText(t, r), "per-day tokens cap is reached") {
		t.Errorf("the ledger doesn't name the day's cap:\n%s", ledgerText(t, r))
	}
}

func TestAJournalThatCannotBeReadStopsTheRun(t *testing.T) {
	t.Parallel()
	journal := filepath.Join(t.TempDir(), "spend")
	os.MkdirAll(journal, 0o700)
	// Tomorrow's too, since midnight may come before the run reads the day's.
	for _, day := range []time.Time{time.Now(), time.Now().AddDate(0, 0, 1)} {
		os.WriteFile((&budget.Journal{Dir: journal}).File(day), []byte("not json\nnot json\n"), 0o600)
	}
	r := startWith(t, setup{nodes: twoNodes, script: spendScript, journal: journal})
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusStopped || r.State.PendingGate != gungnir.GateBudgetCap || r.State.Attempts["a"] != 0 {
		t.Fatalf("Advance() = %+v, %v; a cap that can't be checked is reached", out, err)
	}
	if !strings.Contains(ledgerText(t, r), "can't be checked") {
		t.Errorf("the ledger doesn't say the journal is unreadable:\n%s", ledgerText(t, r))
	}
}

func TestASessionIsGivenOnlyTheTurnsTheCapsStillAllow(t *testing.T) {
	t.Parallel()
	nodes := "  - { id: a, kind: agent, role: planner, prompt: p.md, repo: repos/app, max_turns: 50, input: [rejection], output: ygg.implement/v1 }\n  - { id: b, kind: agent, role: planner, prompt: p.md, repo: repos/app, max_turns: 2, input: [rejection], output: ygg.implement/v1 }\n  - { id: c, kind: agent, role: planner, prompt: p.md, repo: repos/app, input: [rejection], output: ygg.implement/v1 }\n"
	script := "steps:\n  a:\n    - result: { status: ok, usage: { turns: 3 }, output: '{\"summary\": \"done\"}' }\n  b:\n    - result: { status: ok, output: '{\"summary\": \"done\"}' }\n  c:\n    - result: { status: ok, output: '{\"summary\": \"done\"}' }\n"
	r := startWith(t, setup{nodes: nodes, script: script, budget: caps(100000, 10, 200000, 200)})
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	turns := map[string]int{}
	for _, n := range []string{"a", "b", "c"} {
		b, err := os.ReadFile(filepath.Join(r.Dir, "transcripts", n+"-1.json"))
		if err != nil {
			t.Fatal(err)
		}
		var tr struct {
			MaxTurns int `json:"max_turns"`
		}
		json.Unmarshal(b, &tr)
		turns[n] = tr.MaxTurns
	}
	// 10 turns in the run: a is bounded by its own 50 to the 10 left; b, after a spent 3, by its own 2; c by the 7 left.
	if turns["a"] != 10 || turns["b"] != 2 || turns["c"] != 7 {
		t.Errorf("max turns given = %v, want a:10 b:2 c:7", turns)
	}
	// The prompt's turn budget is the cap the session was given, after its answer section; a node with no max_turns
	// of its own has none, though the caps bound it.
	for n, want := range map[string]int{"a": 10, "b": 2} {
		if got := promptOf(t, r, n+"-1"); !strings.HasSuffix(got, "\n\n"+jormungandr.TurnBudget(want)+"\n") ||
			!strings.Contains(got, "## Your answer\n\n") {
			t.Errorf("the prompt of %s does not end with its answer and its turn budget of %d:\n%s", n, want, got)
		}
	}
	if got := promptOf(t, r, "c-1"); strings.Contains(got, "turns; each model step is one") {
		t.Errorf("the prompt of c, which has no max_turns, has a turn budget:\n%s", got)
	}
}

func TestTheLedgerWarnsOnceWhenACapIsEightyPercentUsed(t *testing.T) {
	t.Parallel()
	script := `steps:
  a: [ { result: { status: ok, usage: { in: 70, out: 10, turns: 1 }, output: '{"summary": "done"}' } } ]
  b: [ { result: { status: ok, usage: { in: 5, out: 0, turns: 1 }, output: '{"summary": "done"}' } } ]
  c: [ { result: { status: ok, usage: { in: 4, out: 0, turns: 1 }, output: '{"summary": "done"}' } } ]
`
	nodes := twoNodes + "  - { id: c, kind: agent, role: planner, prompt: p.md, repo: repos/app, input: [rejection], output: ygg.implement/v1 }\n"
	r := startWith(t, setup{nodes: nodes, script: script, budget: caps(100, 100, 200000, 200)})
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	text := ledgerText(t, r)
	if n := strings.Count(text, `"event":"budget_warning"`); n != 1 || !strings.Contains(text, "per-run tokens cap is 80% used: 80 of 100") {
		t.Errorf("want one warning, at the session that took the tokens to 80 of 100 (%d found):\n%s", n, text)
	}
	if !r.State.Warned["run/tokens"] {
		t.Errorf("warned = %v; the warning must be remembered, so a resume doesn't repeat it", r.State.Warned)
	}
}

// journalBreaker runs its agent, and then puts a file where the journal's folder, not made yet, would
// be, as a disk that stopped taking writes would: the session's spend can't be appended.
type journalBreaker struct {
	gungnir.Agent
	dir string
}

func (b journalBreaker) Run(ctx context.Context, t gungnir.Task) (gungnir.Result, error) {
	res, err := b.Agent.Run(ctx, t)
	return res, errors.Join(err, os.WriteFile(b.dir, nil, 0o600))
}

// Review I4: a session whose spend the journal can't take stops the run at budget-cap, since the
// per-day cap can't be kept. The spend still counts in the run and stays pending in run.json, the
// leaf is put back to its checkpoint with what the session wrote set aside, and once the journal is
// fixed, approving runs the node again and the journal gets the first session's spend.
// serial: sets the state folder in the process environment.
// serial: changes the process environment or folder.
func TestASpendTheJournalCannotTakeStopsAtBudgetCapWithTheWorkSetAside(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	journal := filepath.Join(t.TempDir(), "spend")
	again := "    - actions: [ { write: { path: a.txt, content: \"a again\\n\" } } ]\n      result: { status: ok, summary: did a again, usage: { in: 5, out: 1, turns: 1 }, output: '{\"summary\": \"done\"}' }\n"
	script := strings.Replace(spendScript, "  b:\n", again+"  b:\n", 1)
	r := startWith(t, setup{nodes: twoNodes, script: script, journal: journal})
	setAgent(r, "planner", journalBreaker{Agent: agentOf(r, "planner"), dir: journal})
	r.Saved = []string{"repos/app: an earlier discard in this process"} // not this stop's: the gate must not list it
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusStopped || r.State.PendingGate != gungnir.GateBudgetCap || out.Gate != "a" {
		t.Fatalf("Advance() = %+v, %v, gate %s; want a stop at budget-cap at node a", out, err, r.State.PendingGate)
	}
	s, err := run.LoadState(r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.Usage.InTok != 100 || s.Usage.Turns != 3 || len(s.PendingSpend) != 1 {
		t.Errorf("run.json usage = %+v, pending = %+v; the session's spend counts though the journal didn't take it", s.Usage, s.PendingSpend)
	}
	l, err := r.Leaf("repos/app")
	if err != nil {
		t.Fatal(err)
	}
	head, _ := l.Head(context.Background())
	st, _ := l.Git(context.Background(), "status", "--porcelain")
	if head != s.Leaves["repos/app"].Checkpoint || st != "" {
		t.Errorf("the leaf is at %s with changes %q; want it back at its checkpoint %s", head, st, s.Leaves["repos/app"].Checkpoint)
	}
	gate, _ := os.ReadFile(filepath.Join(r.Dir, "gates", "a-1.md"))
	for _, want := range []string{journal, "ygg doctor checks only today's journal file", "run.json", "refs/ygg/" + s.ID + "/discarded/"} {
		if !strings.Contains(string(gate), want) {
			t.Errorf("the gate file doesn't name %q:\n%s", want, gate)
		}
	}
	for _, wrong := range []string{"Raise the cap", "wait until", "an earlier discard"} {
		if strings.Contains(string(gate), wrong) {
			t.Errorf("the gate file says %q, which doesn't help a journal that can't be written:\n%s", wrong, gate)
		}
	}
	// The operator fixes the journal and approves: the run goes on.
	if err := os.Remove(journal); err != nil {
		t.Fatal(err)
	}
	r = reopen(t, r)
	if err := Approve(context.Background(), r, "a", Note(r, "a", "the journal is fixed")); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want done", out, err)
	}
	if r.State.Attempts["a"] != 2 {
		t.Errorf("node a ran %d session(s), want 2: approving runs it again", r.State.Attempts["a"])
	}
	if got := today(t, r); got != r.State.Usage || got.InTok != 100+5+10 {
		t.Errorf("the day's journal = %+v, run usage = %+v; want every session's spend, the first one's too", got, r.State.Usage)
	}
}

// countingAgent counts the sessions its agent was asked to run.
type countingAgent struct {
	gungnir.Agent
	calls *int
}

func (c countingAgent) Run(ctx context.Context, t gungnir.Task) (gungnir.Result, error) {
	*c.calls++
	return c.Agent.Run(ctx, t)
}

// Review M3: another run can spend the day's last turns after the meter let a session start. The
// session must not then start with no turn bound, which a MaxTurns of 0 would mean.
// serial: sets the state folder in the process environment.
// serial: changes the process environment or folder.
func TestASessionTheCapsLeaveNoTurnsForDoesNotStart(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	r := startWith(t, setup{nodes: twoNodes, script: spendScript, budget: caps(100000, 100, 200000, 5)})
	var calls int
	setAgent(r, "planner", countingAgent{Agent: agentOf(r, "planner"), calls: &calls})
	// The meter has let the session start; then another run spends the day's last turns.
	spend := func() error {
		return r.Setup.Journal.Append(budget.Entry{Run: "20261016-090000-aaaaaa", Project: "/another/project", Node: "x", Usage: gungnir.Usage{InTok: 10, OutTok: 1, Turns: 5}})
	}
	_, _, err := session(context.Background(), r, sessionSpec{key: "a", step: "a", role: "planner", repo: "repos/app", text: "Do the work.", started: spend})
	if calls != 0 {
		t.Errorf("the agent ran %d session(s) though the caps left no turns", calls)
	}
	c, ok := jormungandr.IsCap(err)
	if !ok || c.Dimension != gungnir.CapTurns || c.Scope != gungnir.CapDay || c.Used != 5 || c.Limit != 5 {
		t.Fatalf("session() error = %v (%+v); want the per-day turns cap, 5 used of 5", err, c)
	}
	if r.State.Attempts["a"] != 0 {
		t.Errorf("attempts = %d; a session that never started counts none", r.State.Attempts["a"])
	}
	if strings.Contains(ledgerText(t, r), `"event":"node_started"`) {
		t.Errorf("the ledger says a session started that never did:\n%s", ledgerText(t, r))
	}
}

// interrupter runs its agent, and then cancels the run, as an operator's interrupt that lands as the session ends.
type interrupter struct {
	gungnir.Agent
	cancel context.CancelFunc
}

func (i interrupter) Run(ctx context.Context, t gungnir.Task) (gungnir.Result, error) {
	res, err := i.Agent.Run(ctx, t)
	i.cancel()
	return res, err
}

// A session that comes back at its turn cap as the run is interrupted is logged as any failed session is: its
// usage is on its node_failed line, and the ledger adds up to what run.json counts.
func TestACappedSessionInterruptedAsItEndsIsLogged(t *testing.T) {
	t.Parallel()
	nodes := "  - { id: a, kind: agent, role: planner, prompt: p.md, repo: repos/app, max_turns: 20, input: [rejection], output: ygg.implement/v1 }\n"
	script := "steps:\n  a:\n    - result: { status: failed, failure: turn-limit, summary: \"the session reached its turn cap (20 turns) without handing back its output\", " +
		"usage: { in: 123, out: 4, turns: 20 }, output: 'reading' }\n"
	r := startWith(t, setup{nodes: nodes, script: script})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	setAgent(r, "planner", interrupter{Agent: agentOf(r, "planner"), cancel: cancel})
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusFailed {
		t.Fatalf("Advance() = %+v, %v; want a run failed by the interrupt", out, err)
	}
	text := ledgerText(t, r)
	if n := strings.Count(text, `"event":"node_failed"`); n != 1 || strings.Contains(text, `"event":"output_refused"`) {
		t.Fatalf("want one node_failed line and no output_refused (%d found):\n%s", n, text)
	}
	failed := text[strings.Index(text, `"event":"node_failed"`):]
	failed = failed[:strings.Index(failed, "\n")]
	if !strings.Contains(failed, `"gen_ai.usage.input_tokens":123`) || !strings.Contains(failed, `"ygg.usage.turns":20`) {
		t.Errorf("the node_failed line lacks the session's usage:\n%s", failed)
	}
	m, err := metrics.Collect(r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range m.Warnings {
		if strings.Contains(w, "add up to") {
			t.Errorf("the ledger and run.json disagree: %s", w)
		}
	}
}

// A loop's reviewer with max_turns is told its turn budget after its review request, with the turns the caps still
// allow; the implementer, with no max_turns of its own, is told none.
func TestALoopReviewerIsToldItsTurnBudgetAfterItsReviewRequest(t *testing.T) {
	t.Parallel()
	nodes := strings.Replace(typedLoop, "output: ygg.review/v1 }", "output: ygg.review/v1, max_turns: 12 }", 1)
	script := "steps:\n  build:\n    - actions: [ " + write("build.txt", "done") + " ]\n      result: { status: ok, usage: { turns: 95 }, output: '{\"summary\": \"done\"}' }\n" +
		"  build-spec:\n    - result: { status: ok, report: [] }\n"
	r := startWith(t, setup{mode: "unattended", pack: unitCheck, nodes: nodes, script: script})
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	request, err := jormungandr.ReviewRequest("spec", nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	// 100 turns in the run, 95 spent by the implementer: the reviewer's own 12 are bounded to 5.
	if got := promptOf(t, r, "build-spec-1"); !strings.HasSuffix(got, strings.TrimRight(request, "\n")+"\n\n"+jormungandr.TurnBudget(5)+"\n") {
		t.Errorf("the reviewer's prompt does not end with its review request and its turn budget of 5:\n%s", got[max(0, len(got)-1500):])
	}
	if got := promptOf(t, r, "build-1"); strings.Contains(got, "turns; each model step is one") {
		t.Errorf("the implementer, with no max_turns, was told a turn budget:\n%s", got)
	}
}

// errCapper reports a turn limit as an error, as gungnir allows (a *gungnir.SessionError of kind turn-limit), and then
// cancels the run, as an operator's interrupt that lands as the session ends.
type errCapper struct {
	gungnir.Agent
	cancel context.CancelFunc
}

func (c errCapper) Run(context.Context, gungnir.Task) (gungnir.Result, error) {
	c.cancel()
	return gungnir.Result{}, &gungnir.SessionError{Kind: gungnir.FailureTurnLimit, Err: errors.New("the agent stopped at 20 turns"),
		Usage: gungnir.Usage{InTok: 77, Turns: 20}}
}

// A capped session reported as an error and interrupted as it ends is logged with that error, not an empty report.
func TestACappedSessionErrorInterruptedAsItEndsIsLoggedWithItsError(t *testing.T) {
	t.Parallel()
	nodes := "  - { id: a, kind: agent, role: planner, prompt: p.md, repo: repos/app, max_turns: 20, input: [rejection], output: ygg.implement/v1 }\n"
	r := startWith(t, setup{nodes: nodes, script: "steps:\n  a:\n    - result: { status: ok, output: '{\"summary\": \"unused\"}' }\n"})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	setAgent(r, "planner", errCapper{Agent: agentOf(r, "planner"), cancel: cancel})
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusFailed {
		t.Fatalf("Advance() = %+v, %v; want a run failed by the interrupt", out, err)
	}
	text := ledgerText(t, r)
	if n := strings.Count(text, `"event":"node_failed"`); n != 1 {
		t.Fatalf("want one node_failed line (%d found):\n%s", n, text)
	}
	failed := text[strings.Index(text, `"event":"node_failed"`):]
	failed = failed[:strings.Index(failed, "\n")]
	if !strings.Contains(failed, `"ygg.result":"the agent stopped at 20 turns"`) || !strings.Contains(failed, `"gen_ai.usage.input_tokens":77`) {
		t.Errorf("the node_failed line lacks the session's error or its usage:\n%s", failed)
	}
}

// What the small requests before the first session cost counts, also when no answer came, and reaches a cap by itself.
func TestTheSmallRequestsCount(t *testing.T) {
	t.Parallel()
	one := gateway.Spent{Cost: usd(0.5)}
	for name, c := range map[string]struct {
		at    string
		small gateway.Small
		err   error
		want  float64
	}{
		"openrouter: its cost":                  {"openrouter", gateway.Small{Passed: true, Status: 200, Size: 500, Spent: &one}, nil, 0.5},
		"home: its tokens":                      {"home", gateway.Small{Passed: true, Status: 200, Size: 500, Spent: known(1000, 0, 0, 1000, nil)}, nil, 0.004},
		"home: nothing known":                   {"home", gateway.Small{Passed: true, Status: 200, Size: 500, Spent: &gateway.Spent{}}, nil, 0.0005 + shortest},
		"home: one was lost, and then its cost": {"home", gateway.Small{Passed: true, Status: 200, Size: 500, Spent: known(1000, 0, 0, 1000, nil), Lost: 1}, nil, 0.004 + 0.001024 + shortest},
		"home: four connections that broke":     {"home", gateway.Small{Size: 500, Spent: &gateway.Spent{}}, nil, 4 * (0.0005 + shortest)},
		"home: nor does a 503":                  {"home", gateway.Small{Status: 503, Size: 500, Spent: &gateway.Spent{}}, nil, 0},
		"home: a 404 costs nothing":             {"home", gateway.Small{Status: 404, Size: 500, Spent: &gateway.Spent{}}, nil, 0},
		"home: the gateway sent nothing":        {"home", gateway.Small{Refused: "a model"}, nil, 0},
		"home: the gateway ended twice":         {"home", gateway.Small{Lost: 2}, errors.New("made up"), 2 * (0.001024 + shortest)},
		"claude: it counts tokens, for nothing": {"claude", gateway.Small{Passed: true, Status: 200}, nil, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, f := smallRun(t, "a", c.at+" qwen")
			r.Setup.Config.Endpoints = setupAt().Config.Endpoints
			r.Setup.Config.Budget.PerRun.USD, r.Setup.Config.Budget.PerDay.USD = 10, 10
			f.small = func(context.Context, string) (*gateway.Small, error) { return &c.small, c.err }
			f.reports["a"] = []gateway.Report{sentReport()} // the session itself costs nothing
			if _, err := Advance(t.Context(), r); err != nil {
				t.Fatal(err)
			}
			if u, day := r.State.Usage, today(t, r); !near(u.BilledUSD, c.want) || !near(day.BilledUSD, c.want) {
				t.Errorf("billed $%v in the run and $%v in the day, want $%v", u.BilledUSD, day.BilledUSD, c.want)
			}
		})
	}
	t.Run("they reach a cap", func(t *testing.T) {
		t.Parallel()
		r, f := smallRun(t, "a", "home qwen")
		r.Setup.Config.Endpoints = setupAt().Config.Endpoints
		r.Setup.Config.Budget.PerRun.USD, r.Setup.Config.Budget.PerDay.USD = 0.0005, 10
		f.small = func(context.Context, string) (*gateway.Small, error) {
			return &gateway.Small{Passed: true, Status: 200, Size: 500, Spent: &gateway.Spent{}}, nil
		}
		ran := false
		setAgent(r, "planner", wrapped{agentOf(r, "planner"), func(c context.Context, task gungnir.Task, a gungnir.Agent) (gungnir.Result, error) {
			ran = true
			return a.Run(c, task)
		}})
		out, err := Advance(t.Context(), r)
		if err != nil || out.Status != run.StatusStopped || r.State.PendingGate != gungnir.GateBudgetCap || ran {
			t.Fatalf("Advance() = %+v, %v, the agent ran: %v; want a stop at budget-cap before the session", out, err, ran)
		}
		if f.begun["a"] != 0 {
			t.Errorf("%d sessions begun at the gateway", f.begun["a"])
		}
	})
	t.Run("the sessions that waited beside them stop at that cap too", func(t *testing.T) {
		t.Parallel()
		r, f := smallRun(t, "ab", "home qwen", "home qwen")
		r.Setup.Config.Endpoints = setupAt().Config.Endpoints
		r.Setup.Config.Budget.PerRun.USD, r.Setup.Config.Budget.PerDay.USD = 0.0005, 10
		f.small = func(context.Context, string) (*gateway.Small, error) {
			return &gateway.Small{Passed: true, Status: 200, Size: 500, Spent: &gateway.Spent{}}, nil
		}
		pool := reviewPool()
		ctx := context.WithValue(t.Context(), fanPoolKey{}, pool)
		errs := make([]error, 3)
		var all sync.WaitGroup
		for i := range errs {
			all.Go(func() {
				pool.mu.Lock()
				defer pool.mu.Unlock()
				_, errs[i] = beginCounted(ctx, r, sessionSpec{key: "a", step: "a"})
			})
		}
		all.Wait()
		for _, err := range errs {
			if _, ok := jormungandr.IsCap(err); !ok {
				t.Errorf("a session began over the cap: %v", err)
			}
		}
		if len(f.begun) != 0 || !near(r.State.Usage.BilledUSD, 0.0005+shortest) {
			t.Errorf("begun %v, $%v counted", f.begun, r.State.Usage.BilledUSD)
		}
	})
	t.Run("run.json has them while the first session runs", func(t *testing.T) {
		t.Parallel()
		r, f := smallRun(t, "a", "home qwen")
		r.Setup.Config.Endpoints = setupAt().Config.Endpoints
		r.Setup.Config.Budget.PerRun.USD, r.Setup.Config.Budget.PerDay.USD = 10, 10
		f.small = func(context.Context, string) (*gateway.Small, error) {
			return &gateway.Small{Passed: true, Status: 200, Size: 500, Spent: &gateway.Spent{}}, nil
		}
		var saved *run.State
		setAgent(r, "planner", wrapped{agentOf(r, "planner"), func(c context.Context, task gungnir.Task, a gungnir.Agent) (gungnir.Result, error) {
			saved, _ = run.LoadState(r.Dir)
			return a.Run(c, task)
		}})
		if _, err := Advance(t.Context(), r); err != nil || saved == nil || !near(saved.Usage.BilledUSD, 0.0005+shortest) {
			t.Errorf("run.json had %+v, %v", saved, err)
		}
	})
}
