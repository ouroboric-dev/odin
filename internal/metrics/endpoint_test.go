package metrics

import (
	"bytes"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// at is e as a session at an endpoint logs it.
func at(e gungnir.Event, endpoint, own string, paid bool) gungnir.Event {
	e.Endpoint, e.EndpointModel, e.Paid = endpoint, own, &paid
	return e
}

func choiceAt(agent, model, endpoint, own string, paid bool) schema.StepChoice {
	return schema.StepChoice{Agent: agent, Model: model, Endpoint: endpoint, EndpointModel: own, Paid: &paid}
}

func differences(a, b *Run) map[string]string {
	out := map[string]string{}
	for _, d := range Compare(a, b).Differences {
		out[d.What] = d.A + " | " + d.B
	}
	return out
}

// A line that names its endpoint says itself whether the session was paid. One from before is read by the rule of its time,
// also in a ledger that has both.
func TestAnOlderLine(t *testing.T) {
	t.Parallel()
	line := func(agent, model string) gungnir.Event { return session("b", "r", agent, model, 9, 9, 1, 0.5, false) }
	for name, c := range map[string]struct {
		e      gungnir.Event
		billed float64
		local  int
	}{
		"older, by use":        {line("opencode", "openrouter/qwen/q"), 0.5, 0},
		"older, local":         {line("pi", "local/q"), 0, 1},
		"older, subscription":  {line("claude-code", "opus"), 0, 0},
		"at a free own one":    {at(line("opencode", "q"), "home", "q-4", false), 0, 1},
		"at a paid own one":    {at(line("opencode", "q"), "rack", "q-4", true), 0.5, 0},
		"at openrouter":        {at(line("pi", "q"), "openrouter", "qwen/q", true), 0.5, 0},
		"at claude":            {at(line("claude-code", "opus"), "claude", "opus", false), 0, 0},
		"at claude, paid":      {at(line("claude-code", "opus"), "claude", "opus", true), 0.5, 0},
		"a name like an older": {at(line("opencode", "local/q"), "rack", "q-4", true), 0.5, 0},
	} {
		u, ok := SessionUsage(c.e)
		if !ok || !near(u.CostUSD, 0.5) || !near(u.BilledUSD, c.billed) || u.LocalSessions != c.local {
			t.Errorf("%s: %+v, %v; want $%v billed and %d local", name, u, ok, c.billed, c.local)
		}
	}

	f := newFake(t)
	f.log(0, gungnir.Event{Name: gungnir.EventRunStarted})
	f.log(1, session("build", "implementer", "opencode", "local/q", 10, 1, 1, 0.5, true))
	f.log(2, at(session("build", "implementer", "opencode", "q", 10, 1, 1, 0.5, true), "home", "q-4", false))
	f.log(3, at(session("build", "implementer", "opencode", "q", 10, 1, 1, 0.5, true), "rack", "q-4", true))
	f.log(4, at(gungnir.Event{Name: gungnir.EventOutputRefused, Node: "build", Role: "implementer", Adapter: "opencode", Model: "q"}, "rack", "q-4", true))
	r := mustCollect(t, f.done())
	if !near(r.Usage.BilledUSD, 0.5) || r.Usage.LocalSessions != 2 || r.Usage.Sessions != 3 {
		t.Errorf("the usage is %+v; want $0.5 billed and 2 local sessions of 3", r.Usage)
	}
	for _, key := range []string{"implementer opencode local/q", "implementer opencode q at home", "implementer opencode q at rack"} {
		if r.ByRole[key].Sessions != 1 {
			t.Errorf("%q has %d sessions, want 1: %v", key, r.ByRole[key].Sessions, r.ByRole)
		}
	}
	if r.Harness.Refused["implementer opencode q at rack"] != 1 {
		t.Errorf("the refused outputs are %v", r.Harness.Refused)
	}
	if r.Steps != nil || r.Setup.Roles["implementer"].Model != "sonnet" {
		t.Errorf("a run with roles alone has the steps %v and the roles %v", r.Steps, r.Setup.Roles)
	}
}

// Who did a step and where comes from the ledger. run.json can say what the step uses from now on.
func TestTheLedgerSaysWhoDidAStep(t *testing.T) {
	t.Parallel()
	f := stepsFake(t) // in run.json, look is glimmer at home with an effort; build had a scripted session
	f.features(feature("T001", "repos/app", schema.TaskDone, ""))
	slug := f.State.Features[0].Slug()
	now, old := choiceAt("pi", "new", "home", "new-q8", false), choiceAt("pi", "old", "home", "old-q8", false)
	for step, role := range map[string]string{"build": "implementer", "build-quality": "judge", "later": "judge", "screen": "painter"} {
		f.State.Steps[step] = run.StepRecord{Role: role, StepChoice: now}
	}
	f.log(2, at(session("look", "planner", "opencode", "qwen", 10, 1, 1, 0.5, true), "rack", "qwen-q4", true))
	f.log(3, at(session("plan", "planner", "claude-code", "opus", 10, 1, 1, 0.5, false), "claude", "opus", false))
	for i, s := range []struct{ node, role string }{{slug + "-build", "implementer"}, {slug + "-build-quality", "judge"}, {"screen-main", "painter"}} {
		f.log(float64(4+i), at(session(s.node, s.role, "pi", "old", 10, 1, 1, 0.5, true), "home", "old-q8", false))
	}
	r := mustCollect(t, f.done())
	want := map[string]schema.StepChoice{
		"look": choiceAt("opencode", "qwen", "rack", "qwen-q4", true), // the effort in run.json is that of another choice
		"plan": choiceAt("claude-code", "opus", "claude", "opus", false), "build": old, "build-quality": old, "screen": old,
		"later": now, // no session yet
	}
	if !reflect.DeepEqual(r.Steps, want) {
		t.Errorf("the steps are %+v, want %+v", r.Steps, want)
	}
	for _, role := range []string{"implementer", "judge"} { // one had two choices in a step, the other two steps with one each
		if _, ok := r.Roles[role]; ok || r.Setup.Roles[role] != (RoleSetup{}) {
			t.Errorf("the %s had two models, and stands in %v and %v", role, r.Roles, r.Setup.Roles)
		}
	}
	if r.Roles["painter"].Model != "old" || r.Setup.Roles["painter"].Model != "old" {
		t.Errorf("the roles are %v and %v; want the painter's old model", r.Roles, r.Setup.Roles)
	}
	if want := []string{"the step build was done by scripted none, then pi old at home (old-q8), not paid: the record's steps has the last"}; !reflect.DeepEqual(r.Warnings, want) {
		t.Errorf("the warnings are %q, want %q", r.Warnings, want)
	}
	if _, err := Encode(r); err != nil {
		t.Errorf("Encode() = %v", err)
	}

	// The effort is not in the ledger: run.json's stands where it speaks of the same choice.
	same := stepsFake(t)
	same.log(2, at(session("look", "planner", "opencode", "glimmer", 10, 1, 1, 0.5, true), "home", "glimmer-q8", false))
	if got := mustCollect(t, same.done()).Steps["look"].Effort; got != "high" {
		t.Errorf("the effort is %q, want high", got)
	}
	// A line that names no place leaves run.json's, for the same agent and model.
	bare := stepsFake(t)
	bare.log(2, session("look", "planner", "opencode", "glimmer", 10, 1, 1, 0.5, true))
	if got := mustCollect(t, bare.done()).Steps["look"].Endpoint; got != "home" {
		t.Errorf("the endpoint is %q, want home", got)
	}
}

// The place of a step is a difference of its own: the same model at another endpoint, under another name there, or paid.
func TestAChangeOfPlace(t *testing.T) {
	t.Parallel()
	with := func(all ...schema.StepChoice) *Run {
		f := stepsFake(t)
		for i, c := range all {
			f.log(float64(2+i), at(session("look", "planner", c.Agent, c.Model, 10, 1, 1, 0.5, true), c.Endpoint, c.EndpointModel, *c.Paid))
		}
		return mustCollect(t, f.done())
	}
	home, rack := choiceAt("opencode", "glimmer", "home", "glimmer-q8", false), choiceAt("opencode", "glimmer", "rack", "glimmer-q8", false)
	a := with(home)
	for name, c := range map[string]struct {
		b    *Run
		want map[string]string
	}{
		"the same":         {with(home, home), map[string]string{}},
		"another place":    {with(rack), map[string]string{"place of look": "home (glimmer-q8), not paid | rack (glimmer-q8), not paid"}},
		"another name":     {with(choiceAt("opencode", "glimmer", "home", "glimmer-q4", false)), map[string]string{"place of look": "home (glimmer-q8), not paid | home (glimmer-q4), not paid"}},
		"paid now":         {with(choiceAt("opencode", "glimmer", "home", "glimmer-q8", true)), map[string]string{"place of look": "home (glimmer-q8), not paid | home (glimmer-q8), paid"}},
		"moved on the way": {with(rack, home), map[string]string{"place of look": "home (glimmer-q8), not paid | rack (glimmer-q8), not paid, then home (glimmer-q8), not paid"}},
		"another model":    {with(choiceAt("opencode", "qwen", "home", "glimmer-q8", false)), map[string]string{"step look": "opencode glimmer, effort high | opencode qwen"}},
	} {
		if got := differences(a, c.b); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: the differences are %q, want %q", name, got, c.want)
		}
	}
	var out bytes.Buffer
	Compare(a, with(rack)).WriteText(&out)
	if !strings.Contains(out.String(), "place of look    home (glimmer-q8), not paid  ->  rack (glimmer-q8), not paid\n") {
		t.Errorf("the comparison does not print the change:\n%s", out.String())
	}

	// A step that one run lacks is one difference, and a run of an older ygg recorded no place to compare.
	lacks := stepsFake(t)
	delete(lacks.State.Steps, "look")
	if got := differences(a, mustCollect(t, lacks.done())); !reflect.DeepEqual(got, map[string]string{"step look": "opencode glimmer, effort high | none"}) {
		t.Errorf("without the step the differences are %q", got)
	}
	for what := range differences(a, mustCollect(t, setupFake(t).done())) {
		if strings.HasPrefix(what, "place") {
			t.Errorf("from an older run there is the difference %q", what)
		}
	}
}

// The small requests before the first session are a part of the run's cost, of no role and no session.
func TestTheSmallRequestsAreAPartOfTheCost(t *testing.T) {
	t.Parallel()
	small := func(cost float64, estimated bool) gungnir.Event {
		return gungnir.Event{Name: gungnir.EventSmallRequest, Adapter: "opencode", Model: "glimmer", Result: "passed", InputTokens: 9, OutputTokens: 16, CostUSD: cost, CostEstimated: estimated}
	}
	f := stepsFake(t)
	f.log(1, at(small(0.02, true), "home", "glimmer-q8", false))
	f.log(1, at(small(0.03, false), "openrouter", "z/glimmer", true))
	f.log(2, at(session("look", "planner", "opencode", "glimmer", 10, 1, 1, 0.5, true), "home", "glimmer-q8", false))
	f.State.Usage = gungnir.Usage{InTok: 38, OutTok: 34, Turns: 2, CostUSD: 0.55} // with the session that every such run has
	dir := f.done()
	r := mustCollect(t, dir)
	if s := r.SmallRequests; s == nil || !near(s.CostUSD, 0.05) || !near(s.BilledUSD, 0.03) || !near(s.EstimatedUSD, 0.02) || s.InTok != 18 || s.Sessions != 0 {
		t.Errorf("the small requests are %+v", s)
	}
	if u := r.Usage; !near(u.CostUSD, 0.55) || !near(u.BilledUSD, 0.03) || u.Sessions != 2 || u.LocalSessions != 1 || u.Unpriced != 0 {
		t.Errorf("the usage is %+v", u)
	}
	if len(r.ByRole) != 2 || !near(r.ByRole["planner opencode glimmer at home"].CostUSD, 0.5) || len(r.Warnings) != 0 {
		t.Errorf("by role %v, warnings %q", r.ByRole, r.Warnings)
	}
	if data, err := Encode(r); err != nil || !strings.Contains(string(data), `"small_requests"`) {
		t.Errorf("Encode() = %v, or the part is not in\n%s", err, data)
	}
	var w bytes.Buffer
	r.WriteText(&w)
	if want := "small requests:"; !strings.Contains(w.String(), want) || !strings.Contains(w.String(), "$0.0500, $0.0200 of it estimated, $0.0300 billed") {
		t.Errorf("the text lacks the small requests:\n%s", w.String())
	}
	lines, err := ReadLedgerFile(filepath.Join(dir, "ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	w.Reset()
	WriteCost(&w, lines)
	if want := "ygg-cost: 2 session line(s): 38 tokens in, 34 out, 40 cache read, 2 turns\n" +
		"ygg-cost: cost $0.5500 (at least one session's cost is an estimate); $0.0500 of it for small requests\n"; w.String() != want {
		t.Errorf("WriteCost() wrote\n%swant\n%s", w.String(), want)
	}

	// A ledger of an older ygg has no such line, and its record no such part. A cost that no line has is said.
	for more, want := range map[float64]bool{0: false, 0.02: true} {
		old := stepsFake(t)
		old.log(2, at(session("look", "planner", "opencode", "glimmer", 10, 1, 1, 0.5, true), "home", "glimmer-q8", false))
		old.State.Usage = gungnir.Usage{InTok: 20, OutTok: 2, Turns: 2, CostUSD: 0.5 + more}
		r := mustCollect(t, old.done())
		data, err := Encode(r)
		if err != nil || r.SmallRequests != nil || strings.Contains(string(data), "small_requests") {
			t.Errorf("a run with no such line has the part: %v\n%s", err, data)
		}
		if got := strings.Contains(strings.Join(r.Warnings, "; "), "run.json has $0.0200 more than the lines of the ledger"); got != want {
			t.Errorf("with $%v more in run.json the warning is there: %v", more, got)
		}
	}
}

// What was billed is said beside the cost, with a mark of its own (ruling 89).
func TestWhatWasBilledIsShown(t *testing.T) {
	t.Parallel()
	f := stepsFake(t)
	f.log(2, at(session("plan", "planner", "claude-code", "opus", 10, 1, 1, 4, true), "claude", "opus", false))
	f.log(3, at(session("look", "planner", "opencode", "glimmer", 10, 1, 1, 0.25, false), "openrouter", "z/g", true))
	f.log(4, at(session("look", "planner", "pi", "glimmer", 10, 1, 1, 0.5, true), "rack", "g", true))
	r := mustCollect(t, f.done())
	var w bytes.Buffer
	r.WriteText(&w)
	for _, want := range []string{
		"1 turns, 1 sessions, $4.0000 (estimated)\n",
		"1 turns, 1 sessions, $0.2500, $0.2500 billed\n",
		"1 turns, 1 sessions, $0.5000 (estimated), $0.5000 (estimated) billed\n",
	} {
		if !strings.Contains(w.String(), want) {
			t.Errorf("no %q in\n%s", want, w.String())
		}
	}
	w.Reset()
	exact := &Run{ID: "b", Usage: Usage{CostUSD: 4.25, EstimatedUSD: 4, BilledUSD: 0.25}}
	WriteRange(&w, []*Run{exact})
	if text := w.String(); !strings.Contains(text, "billed") || strings.Count(text, " ~$4.2500 ") != 2 || strings.Count(text, "  $0.2500 ") != 2 {
		t.Errorf("the range is\n%s", text)
	}
	w.Reset()
	WriteRange(&w, []*Run{exact, r})
	if text := w.String(); !strings.Contains(text, " ~$0.7500 ") || !strings.Contains(text, " ~$1.0000 ") {
		t.Errorf("the range with an estimate that was billed is\n%s", text)
	}
}

// A cost that is an estimate, or has one in it, is marked wherever the text of the metrics shows it.
func TestAnEstimatedCostIsMarked(t *testing.T) {
	t.Parallel()
	a, b := &Run{ID: "a", Usage: Usage{CostUSD: 2, EstimatedUSD: 0.5}}, &Run{ID: "b", Usage: Usage{CostUSD: 3}}
	var w bytes.Buffer
	WriteRange(&w, []*Run{a, b})
	for _, want := range []string{" ~$2.0000 ", "  $3.0000 ", " ~$5.0000 ", "~ is in part or in whole an estimate"} {
		if !strings.Contains(w.String(), want) {
			t.Errorf("the range lacks %q:\n%s", want, w.String())
		}
	}
	w.Reset()
	WriteRange(&w, []*Run{b})
	if strings.Contains(w.String(), "~") {
		t.Errorf("a cost with no estimate is marked:\n%s", w.String())
	}
	w.Reset()
	Compare(a, b).WriteText(&w)
	if want := "estimated:    $0.5000 of A's cost and $0.0000 of B's"; !strings.Contains(w.String(), want) {
		t.Errorf("the comparison lacks %q:\n%s", want, w.String())
	}
}
