package engine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// The fanout node of the UI design (change ui-design-per-screen, UI-D04): one scratch agent runs once for each
// screen of the outline, one at a time, and Odin joins the answers into the node's output.

// fanoutNodes is the graph of these tests. Its fanout sets render: skip (change ui-design-quality): these tests are of
// the sessions, the structure check and the join, in runs with no sandbox and no realm that draws. The tests of the
// measured check take the line out (drawnNodes in fanout_render_test.go).
func fanoutNodes() string {
	return `  - { id: spec, kind: agent, role: planner, prompt: p.md, scratch: true, input: [decisions, refusal], output: ygg.spec/v1 }
  - { id: ui-outline, kind: agent, role: planner, prompt: u.md, scratch: true, when: ui-realm, input: [spec, design_input, rejection], output: ygg.ui-outline/v1 }
  - { id: ui-recipes, kind: agent, role: planner, prompt: u.md, scratch: true, when: ui-realm, input: [spec, design_input, ui-outline, rejection], output: ygg.ui-recipes/v1 }
  - id: ui-design
    kind: fanout
    over: ui-outline
    assemble: ygg.ui/v1
    parallel: 1
    render: skip
    nodes:
      - { id: ui-screen, kind: agent, role: planner, prompt: u.md, scratch: true, input: [design_input, ui-outline, ui-recipes, rejection, date], output: ygg.ui-screen/v1 }
`
}

// screenStep is the script entry of a screen session that answers part.
func screenStep(t *testing.T, part schema.UIScreen) string {
	t.Helper()
	return "    - result: { status: ok, summary: designed " + part.ID + ", usage: { in: 100, out: 10, turns: 1 }, output: " + scriptOutput(t, schema.ContractUIScreen, part) + " }\n"
}

// fanoutRun is a run of the three stages whose screens answer as screens says, in order, for each screen id.
func fanoutRun(t *testing.T, nodes string, screens map[string][]schema.UIScreen) (*run.Run, schema.UIOutline, schema.UIRecipes) {
	t.Helper()
	outline, recipes, _ := joinParts()
	script := "steps:\n" + step("spec", uiSpec(t)) + step("ui-outline", scriptOutput(t, schema.ContractUIOutline, outline)) +
		step("ui-recipes", scriptOutput(t, schema.ContractUIRecipes, recipes))
	for _, s := range outline.Screens { // the outline's order, so the script is the same on every run
		script += "  ui-screen-" + s.ID + ":\n"
		for _, p := range screens[s.ID] {
			script += screenStep(t, p)
		}
	}
	return earlierRun(t, nodes, script), outline, recipes
}

// goodScreens are the three screens of joinParts, each answering once.
func goodScreens() map[string][]schema.UIScreen {
	_, _, parts := joinParts()
	out := map[string][]schema.UIScreen{}
	for _, p := range parts {
		out[p.ID] = []schema.UIScreen{p}
	}
	return out
}

// withScript is goodScreens with the given answers for one screen.
func withScript(id string, answers ...schema.UIScreen) map[string][]schema.UIScreen {
	m := goodScreens()
	m[id] = answers
	return m
}

// scriptedBad is the answer of screen id that the join refuses by naming it: a script in the prototype.
func scriptedBad(t *testing.T, id string) schema.UIScreen {
	t.Helper()
	_, _, parts := joinParts()
	i := slices.IndexFunc(parts, func(p schema.UIScreen) bool { return p.ID == id })
	bad := parts[i]
	bad.Prototype = `<main class="ds-page"><script>alert(1)</script></main>`
	return bad
}

func goodPart(t *testing.T, id string) schema.UIScreen {
	t.Helper()
	_, _, parts := joinParts()
	return parts[slices.IndexFunc(parts, func(p schema.UIScreen) bool { return p.ID == id })]
}

// ledgerNodes lists the node of each ledger line named event, in order.
func ledgerNodes(t *testing.T, r *run.Run, event gungnir.EventName) []string {
	t.Helper()
	var out []string
	for _, line := range strings.Split(strings.TrimSpace(ledgerText(t, r)), "\n") {
		var e struct {
			Event string `json:"event"`
			Node  string `json:"ygg.node.id"`
		}
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatal(err)
		}
		if e.Event == string(event) {
			out = append(out, e.Node)
		}
	}
	return out
}

func TestAFanoutRunsEachScreenOnceAndJoinsTheAnswers(t *testing.T) {
	t.Parallel()
	r, outline, recipes := fanoutRun(t, fanoutNodes(), goodScreens())
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone || len(out.Warn) > 0 {
		t.Fatalf("Advance() = %+v, %v; want the run done with no warning (the record of the run reads the screen sessions)", out, err)
	}
	_, _, parts := joinParts()
	want, err := joinUI(outline, recipes, parts, joinInput(t))
	if err != nil {
		t.Fatal(err)
	}
	got, err := loadOutput[schema.UI](r, "ui-design")
	if err != nil {
		t.Fatalf("the output of ui-design: %v", err)
	}
	gotJSON, _ := json.Marshal(got)
	wantJSON, _ := json.Marshal(want)
	if string(gotJSON) != string(wantJSON) {
		t.Errorf("the node's output is not the join:\n got %s\nwant %s", gotJSON, wantJSON)
	}
	if ref := r.State.Outputs["ui-design"]; schema.Contract(ref.Contract) != schema.ContractUI {
		t.Errorf("the output of ui-design is a %s, want ygg.ui/v1", ref.Contract)
	}
	// The ledger shows each screen session, in the outline's order, each with its own usage.
	if got := ledgerNodes(t, r, gungnir.EventNodeFinished); !slices.Equal(slices.DeleteFunc(got, func(n string) bool { return !strings.HasPrefix(n, "ui-screen-") }), []string{"ui-screen-home", "ui-screen-viewer", "ui-screen-login"}) {
		t.Errorf("screen sessions finished = %v", got)
	}
	text := ledgerText(t, r)
	for _, id := range []string{"home", "viewer", "login"} {
		if !strings.Contains(text, `"ygg.node.id":"ui-screen-`+id+`"`) {
			t.Errorf("the ledger lacks the session of %s", id)
		}
		if _, err := os.Stat(r.ScratchDir("ui-screen-" + id)); err != nil {
			t.Errorf("the session of %s has no scratch folder of its own: %v", id, err)
		}
		if r.State.Attempts["ui-screen-"+id] != 1 {
			t.Errorf("sessions of %s = %d, want 1", id, r.State.Attempts["ui-screen-"+id])
		}
		// Each answer is kept in the run folder.
		if _, err := os.Stat(filepath.Join(r.Dir, "outputs", "ui-screen-"+id+".json")); err != nil {
			t.Errorf("the answer of %s is not kept: %v", id, err)
		}
	}
	if r.State.Usage.InTok != 300 {
		t.Errorf("run usage in = %d, want the three sessions' 300", r.State.Usage.InTok)
	}
	// Each session is told its own screen.
	if p := promptOf(t, r, "ui-screen-viewer-1"); !strings.Contains(p, "viewer") {
		t.Errorf("the viewer's prompt does not name the screen:\n%s", p)
	}
}

func TestEachScreenSessionIsToldItsOwnScreen(t *testing.T) {
	t.Parallel()
	r, outline, _ := fanoutRun(t, fanoutNodes(), goodScreens())
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want the run done", out, err)
	}
	for _, mine := range outline.Screens {
		p := promptOf(t, r, "ui-screen-"+mine.ID+"-1")
		_, section, ok := strings.Cut(p, "\n## Your screen\n\n")
		if !ok {
			t.Fatalf("the prompt of %s has no section \"Your screen\":\n%s", mine.ID, p)
		}
		if i := strings.Index(section, "\n## "); i >= 0 {
			section = section[:i]
		}
		for _, want := range []string{mine.ID, mine.Name, mine.Address, mine.Purpose, stateText(mine)} {
			if !strings.Contains(section, want) {
				t.Errorf("the section of %s lacks %q:\n%s", mine.ID, want, section)
			}
		}
		for _, other := range outline.Screens {
			if other.ID != mine.ID && strings.Contains(section, other.Purpose) {
				t.Errorf("the section of %s holds the purpose of %s:\n%s", mine.ID, other.ID, section)
			}
		}
	}
}

func TestOneFailingScreenIsAskedAgainAlone(t *testing.T) {
	t.Parallel()
	r, _, _ := fanoutRun(t, fanoutNodes(), withScript("viewer", scriptedBad(t, "viewer"), goodPart(t, "viewer")))
	advanceDone(t, r)
	for id, want := range map[string]int{"home": 1, "viewer": 2, "login": 1} {
		if got := r.State.Attempts["ui-screen-"+id]; got != want {
			t.Errorf("sessions of %s = %d, want %d: only the failing screen is asked again", id, got, want)
		}
	}
	again := promptOf(t, r, "ui-screen-viewer-2")
	for _, want := range []string{"## Your answer could not be used", "screen viewer", "script"} {
		if !strings.Contains(again, want) {
			t.Errorf("the second prompt lacks %q:\n%s", want, again)
		}
	}
	if strings.Contains(promptOf(t, r, "ui-screen-viewer-1"), "could not be used") {
		t.Error("the first prompt holds the join's error")
	}
	if _, err := loadOutput[schema.UI](r, "ui-design"); err != nil {
		t.Errorf("the output of ui-design: %v", err)
	}
}

// joinRefusal is what the join says of the screen id when its answer is bad and every other answer is good: the
// sentence its next session is given.
func joinRefusal(t *testing.T, id string, bad schema.UIScreen) string {
	t.Helper()
	outline, recipes, parts := joinParts()
	parts[slices.IndexFunc(parts, func(p schema.UIScreen) bool { return p.ID == id })] = bad
	_, err := joinUI(outline, recipes, parts, joinInput(t))
	var je *joinError
	if !errors.As(err, &je) || !slices.Equal(je.screens(), []string{id}) {
		t.Fatalf("joinUI() = %v, want it to refuse the screen %s alone", err, id)
	}
	return joinReason(je, id)
}

// screenSessions lists the screen sessions that finished, in the order of the ledger.
func screenSessions(t *testing.T, r *run.Run) []string {
	t.Helper()
	return slices.DeleteFunc(ledgerNodes(t, r, gungnir.EventNodeFinished), func(n string) bool { return !strings.HasPrefix(n, "ui-screen-") })
}

// The structure check of a screen runs when its answer comes (change ui-design-quality, spec §4.2: the first step of
// a screen), not at the join. Here the sign-in screen first answers for another screen, so no join can run after the
// first round: the viewer, whose prototype the design input refuses, is asked again in the second round all the
// same, with the reasons the join gave before. A join would have asked it one round later.
func TestAScreenThePrototypeCheckRefusesIsAskedAgainBeforeTheJoin(t *testing.T) {
	t.Parallel()
	bad := scriptedBad(t, "viewer")
	other := goodPart(t, "login")
	other.ID = "home"
	screens := withScript("viewer", bad, goodPart(t, "viewer"))
	screens["login"] = []schema.UIScreen{other, goodPart(t, "login")}
	r, _, _ := fanoutRun(t, fanoutNodes(), screens)
	advanceDone(t, r)
	if got, want := screenSessions(t, r), []string{"ui-screen-home", "ui-screen-viewer", "ui-screen-login", "ui-screen-viewer", "ui-screen-login"}; !slices.Equal(got, want) {
		t.Errorf("screen sessions = %v, want %v: the viewer is asked again in the second round, before any join", got, want)
	}
	for id, want := range map[string]int{"home": 1, "viewer": 2, "login": 2} {
		if got := r.State.Attempts["ui-screen-"+id]; got != want {
			t.Errorf("sessions of %s = %d, want %d: a screen whose answer stands is not asked again", id, got, want)
		}
	}
	again := promptOf(t, r, "ui-screen-viewer-2")
	for _, want := range []string{"## Your answer could not be used", joinRefusal(t, "viewer", bad), "/screens/1/prototype: ", "script"} {
		if !strings.Contains(again, want) {
			t.Errorf("the second prompt of the viewer lacks %q:\n%s", want, again)
		}
	}
	for _, stem := range []string{"ui-screen-home-1", "ui-screen-viewer-1", "ui-screen-login-1", "ui-screen-login-2"} {
		if strings.Contains(promptOf(t, r, stem), "/screens/1/prototype") {
			t.Errorf("the prompt %s holds the reasons of the viewer", stem)
		}
	}
	got, err := loadOutput[schema.UI](r, "ui-design")
	if err != nil || len(got.Screens) != 3 || got.Screens[1].Prototype != goodPart(t, "viewer").Prototype {
		t.Errorf("the output of ui-design = %+v, %v; want the three screens joined, with the viewer's second answer", got, err)
	}
}

// The join still checks the whole design, and what it refuses of a screen still sends that screen back alone. An
// answer kept as accepted is not read again when it comes, so the join is where a bad one is found: here the
// viewer's, kept by an earlier process of the run.
func TestAKeptAnswerTheJoinRefusesIsAskedAgainAlone(t *testing.T) {
	t.Parallel()
	bad := scriptedBad(t, "viewer")
	r, outline, recipes := fanoutRun(t, fanoutNodes(), map[string][]schema.UIScreen{"viewer": {goodPart(t, "viewer")}})
	keepKept(t, r, "spec", schema.ContractSpec, json.RawMessage(strings.ReplaceAll(strings.Trim(uiSpec(t), "'"), "''", "'")))
	keepKept(t, r, "ui-outline", schema.ContractUIOutline, outline)
	keepKept(t, r, "ui-recipes", schema.ContractUIRecipes, recipes)
	keepKept(t, r, "ui-screen-home", schema.ContractUIScreen, goodPart(t, "home"))
	keepKept(t, r, "ui-screen-viewer", schema.ContractUIScreen, bad)
	keepKept(t, r, "ui-screen-login", schema.ContractUIScreen, goodPart(t, "login"))
	r.State.Fanouts = map[string]*run.FanoutRecord{"ui-design": {Basis: r.State.Outputs["ui-outline"].SHA256 + "+" + r.State.Outputs["ui-recipes"].SHA256,
		Done: map[string]bool{"home": true, "viewer": true, "login": true}}}
	r.State.Position = slices.IndexFunc(r.Nodes(), func(n schema.Node) bool { return n.ID == "ui-design" })
	advanceDone(t, r)
	if got, want := screenSessions(t, r), []string{"ui-screen-viewer"}; !slices.Equal(got, want) {
		t.Errorf("screen sessions = %v, want %v: the join refuses the viewer's kept answer, and only the viewer is asked", got, want)
	}
	if again := promptOf(t, r, "ui-screen-viewer-1"); !strings.Contains(again, "## Your answer could not be used") || !strings.Contains(again, joinRefusal(t, "viewer", bad)) {
		t.Errorf("the viewer's session was not given the join's reasons:\n%s", again)
	}
	if got, err := loadOutput[schema.UI](r, "ui-design"); err != nil || len(got.Screens) != 3 {
		t.Errorf("the output of ui-design = %+v, %v; want the three screens joined", got, err)
	}
}

// A screen whose answer is refused on the node's last attempt fails the node, and the failure says what the join
// said before: the screen and the rules its answer breaks.
func TestAScreenRefusedOnTheLastAttemptFailsTheNodeWithTheRules(t *testing.T) {
	t.Parallel()
	bad := scriptedBad(t, "viewer")
	r, _, _ := fanoutRun(t, fanoutNodes(), withScript("viewer", bad, bad, bad))
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusFailed {
		t.Fatalf("Advance() = %+v, %v; want the run failed", out, err)
	}
	for _, want := range []string{"after 3 tries: the parts of the UI design do not join: screen viewer: /screens/1/prototype: ", "script"} {
		if !strings.Contains(out.Err.Error(), want) {
			t.Errorf("the run failed with %q, want it to say %q", out.Err, want)
		}
	}
	rec := r.State.Fanouts["ui-design"]
	if rec == nil || rec.Done["viewer"] || rec.Why["viewer"] != joinRefusal(t, "viewer", bad) || !rec.Done["home"] || !rec.Done["login"] {
		t.Errorf("the fanout record = %+v, want the viewer not done with the reasons for its next session, and the others done", rec)
	}
}

// The failure names every screen with no answer that stands: the one a step refused, with the rules, and the one
// whose answer is for another screen.
func TestTheFailureOfTheNodeNamesARefusedScreenAndOneThatAnsweredForAnother(t *testing.T) {
	t.Parallel()
	bad := scriptedBad(t, "viewer")
	other := goodPart(t, "login")
	other.ID = "home"
	screens := withScript("viewer", bad, bad, bad)
	screens["login"] = []schema.UIScreen{other, other, other}
	r, _, _ := fanoutRun(t, fanoutNodes(), screens)
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusFailed {
		t.Fatalf("Advance() = %+v, %v; want the run failed", out, err)
	}
	for _, want := range []string{"after 3 tries: the parts of the UI design do not join: screen viewer: /screens/1/prototype: ", "; the answers for login are not for the screen asked"} {
		if !strings.Contains(out.Err.Error(), want) {
			t.Errorf("the run failed with %q, want it to say %q", out.Err, want)
		}
	}
	if strings.Contains(out.Err.Error(), "\n") {
		t.Errorf("the failure is not one line: %q", out.Err)
	}
}

func TestAScreenThatKeepsFailingStopsTheNodeAndKeepsTheOthers(t *testing.T) {
	t.Parallel()
	bad := scriptedBad(t, "viewer")
	r, _, _ := fanoutRun(t, fanoutNodes(), withScript("viewer", bad, bad, bad, goodPart(t, "viewer")))
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), "viewer") {
		t.Fatalf("Advance() = %+v, %v; want the run failed, naming the screen", out, err)
	}
	if got := r.State.Attempts["ui-screen-viewer"]; got != schema.DefaultAttempts {
		t.Errorf("sessions of viewer = %d, want the default attempts, %d", got, schema.DefaultAttempts)
	}
}

func TestAResumeRunsOnlyTheScreensWithNoAnswer(t *testing.T) {
	t.Parallel()
	bad := scriptedBad(t, "viewer")
	r, _, _ := fanoutRun(t, fanoutNodes(), withScript("viewer", bad, bad, bad, goodPart(t, "viewer")))
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusFailed {
		t.Fatalf("Advance() = %+v, %v; want the run failed at the viewer", out, err)
	}
	spent := r.State.Usage.InTok
	if spent != 500 {
		t.Fatalf("usage after the failure = %d, want five sessions' 500", spent)
	}
	// The record keeps the screens that were done, and a second process reads it from run.json.
	if rec := r.State.Fanouts["ui-design"]; rec == nil || !rec.Done["home"] || !rec.Done["login"] || rec.Done["viewer"] {
		t.Fatalf("the fanout record = %+v, want home and login done and the viewer not", rec)
	}
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	advanceDone(t, r)
	for id, want := range map[string]int{"home": 1, "viewer": 4, "login": 1} {
		if got := r.State.Attempts["ui-screen-"+id]; got != want {
			t.Errorf("sessions of %s = %d, want %d: a resume spends nothing on a screen it has", id, got, want)
		}
	}
	if got := r.State.Usage.InTok; got != spent+100 {
		t.Errorf("usage = %d, want %d: one more session", got, spent+100)
	}
	if _, ok := r.State.Fanouts["ui-design"]; ok {
		t.Error("a finished fanout keeps its record, which a later run of the node would use")
	}
}

func TestAFreshRunOfTheNodeDoesNotUseTheAnswersOfAnother(t *testing.T) {
	t.Parallel()
	twice := map[string][]schema.UIScreen{}
	for id, parts := range goodScreens() {
		twice[id] = append(parts, parts...)
	}
	r, _, _ := fanoutRun(t, fanoutNodes(), twice)
	advanceDone(t, r)
	// A rejection at a gate after the node runs the stage again from the outline: the walk goes back to it.
	r.State.Position = slices.IndexFunc(r.Nodes(), func(n schema.Node) bool { return n.ID == "ui-design" })
	advanceDone(t, r)
	for _, id := range []string{"home", "viewer", "login"} {
		if got := r.State.Attempts["ui-screen-"+id]; got != 2 {
			t.Errorf("sessions of %s = %d, want 2: the second run of the node asks every screen", id, got)
		}
	}
}

func TestABlockedScreenStopsTheNodeForAPersonWhoNamesIt(t *testing.T) {
	t.Parallel()
	blocked := schema.UIScreen{ID: "viewer", Blocked: &gungnir.Blocked{Reason: "The photo page needs a decision: can a visitor download?"}}
	r, _, _ := fanoutRun(t, fanoutNodes(), withScript("viewer", blocked, goodPart(t, "viewer")))
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusStopped || out.Gate != "ui-design" {
		t.Fatalf("Advance() = %+v, %v; want the run stopped at ui-design for a person", out, err)
	}
	if r.State.PendingGate != gungnir.GateExternalInput {
		t.Errorf("the stop is %q, want %s", r.State.PendingGate, gungnir.GateExternalInput)
	}
	gate, err := os.ReadFile(filepath.Join(r.Dir, "gates", "ui-design-"+strconv.Itoa(r.State.Attempts["ui-design"])+".md"))
	if err != nil || !strings.Contains(string(gate), "viewer") || !strings.Contains(string(gate), "can a visitor download") {
		t.Errorf("the gate file = %q, %v; want the screen and the reason", gate, err)
	}
	// The person answers: only the blocked screen runs again, with the answer.
	if err := Approve(context.Background(), r, "ui-design", Note(r, "ui-design", "Yes, a visitor may download.")); err != nil {
		t.Fatal(err)
	}
	advanceDone(t, r)
	for id, want := range map[string]int{"home": 1, "viewer": 2, "login": 1} {
		if got := r.State.Attempts["ui-screen-"+id]; got != want {
			t.Errorf("sessions of %s = %d, want %d", id, got, want)
		}
	}
	if p := promptOf(t, r, "ui-screen-viewer-2"); !strings.Contains(p, "a visitor may download") {
		t.Errorf("the second session was not given the person's answer:\n%s", p)
	}
}

// stateText is the requirement of the first state of s, or its name when it has none: text its section must show.
func stateText(s schema.OutlineScreen) string {
	if len(s.States) == 0 {
		return s.Name
	}
	return s.States[0].Requirement
}

// A shell is checked with the classes of the design input before any screen session starts (spec §4.2): the outline's
// own check cannot know them. An outline whose shell leaves them goes back to its session once, with the reasons, as
// an outline that fails its check does.
func TestAShellWithAnUnknownClassSendsTheOutlineBack(t *testing.T) {
	t.Parallel()
	good, recipes, _ := joinParts()
	bad := good
	bad.Shells = []schema.Shell{{Name: "signed-in", Header: `<nav class="top-bar"><a href="home.html">Albums</a></nav>`, Footer: joinFooter}}
	if err := bad.Check(); err != nil {
		t.Fatalf("the outline's own check refuses the shell, so the test proves nothing: %v", err)
	}
	script := func(outlines ...schema.UIOutline) string {
		var answers []string
		for _, o := range outlines {
			answers = append(answers, scriptOutput(t, schema.ContractUIOutline, o))
		}
		s := "steps:\n" + step("spec", uiSpec(t)) + step("ui-outline", answers...) + step("ui-recipes", scriptOutput(t, schema.ContractUIRecipes, recipes))
		for _, sc := range good.Screens {
			s += "  ui-screen-" + sc.ID + ":\n" + screenStep(t, goodPart(t, sc.ID))
		}
		return s
	}
	t.Run("the outline is asked again with the reasons, and the design is joined", func(t *testing.T) {
		t.Parallel()
		r := earlierRun(t, fanoutNodes(), script(bad, good))
		advanceDone(t, r)
		again := promptOf(t, r, "ui-outline-2")
		for _, want := range []string{"## Your answer could not be used", "/shells/0/header", "top-bar"} {
			if !strings.Contains(again, want) {
				t.Errorf("the second prompt of the outline lacks %q:\n%s", want, again)
			}
		}
		if strings.Contains(promptOf(t, r, "ui-outline-1"), "could not be used") {
			t.Error("the first prompt holds the refusal")
		}
		text := ledgerText(t, r)
		refused, repaired, screen := strings.Index(text, `"event":"output_refused"`), strings.Index(text, `"event":"output_repaired"`), strings.Index(text, `"ygg.node.id":"ui-screen-`)
		if refused < 0 || repaired < refused || screen < repaired {
			t.Errorf("the ledger lacks the outline refused, then repaired, then the first screen session:\n%s", text)
		}
		for _, id := range []string{"home", "viewer", "login"} {
			if got := r.State.Attempts["ui-screen-"+id]; got != 1 {
				t.Errorf("sessions of %s = %d, want 1", id, got)
			}
		}
	})
	t.Run("an outline that keeps the shell fails the run, and no screen session starts", func(t *testing.T) {
		t.Parallel()
		r := earlierRun(t, fanoutNodes(), script(bad, bad, good))
		out, err := Advance(context.Background(), r)
		if err != nil || out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), "top-bar") {
			t.Fatalf("Advance() = %+v, %v; want the run failed, naming the class", out, err)
		}
		if text := ledgerText(t, r); strings.Contains(text, `"ygg.node.id":"ui-screen-`) {
			t.Errorf("a screen session started on a shell the design input refuses:\n%s", text)
		}
	})
	t.Run("a kept outline with such a shell stops the fanout before any session", func(t *testing.T) {
		t.Parallel()
		r := earlierRun(t, fanoutNodes(), script(good))
		keepKept(t, r, "spec", schema.ContractSpec, json.RawMessage(strings.ReplaceAll(strings.Trim(uiSpec(t), "'"), "''", "'")))
		keepKept(t, r, "ui-outline", schema.ContractUIOutline, bad)
		keepKept(t, r, "ui-recipes", schema.ContractUIRecipes, recipes)
		r.State.Position = slices.IndexFunc(r.Nodes(), func(n schema.Node) bool { return n.ID == "ui-design" })
		out, err := Advance(context.Background(), r)
		if err != nil || out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), "/shells/0/header") || !strings.Contains(out.Err.Error(), "top-bar") {
			t.Fatalf("Advance() = %+v, %v; want the run failed, naming the shell and the class", out, err)
		}
		if text := ledgerText(t, r); strings.Contains(text, `"ygg.node.id":"ui-screen-`) {
			t.Errorf("a screen session started on a shell the design input refuses:\n%s", text)
		}
	})
}

// A shell is checked with the gap steps and the button variant of the design input too (spec §4.2), which the
// outline's own check does not have: a gap that is no step of the stylesheet, and a second button of the company's
// variant, send the outline back with the reasons, and stop a kept outline before any screen session.
func TestAShellWithAGapOrAButtonTheDesignInputRefusesSendsTheOutlineBack(t *testing.T) {
	t.Parallel()
	good, recipes, _ := joinParts()
	bad := good
	bad.Shells = []schema.Shell{{Name: "signed-in", Footer: joinFooter, Header: `<header class="ds-row" data-gap="9">` +
		`<button class="ds-btn" data-variant="filled" type="button">Sign in</button><button class="ds-btn" data-variant="filled" type="button">Join</button></header>`}}
	if err := bad.Check(); err != nil {
		t.Fatalf("the outline's own check refuses the shell, so the test proves nothing: %v", err)
	}
	wants := []string{`/shells/0/header: data-gap "9" is not a step of the spacing scale: use one of 1, 2, 3, 4, 5, 6, 7`,
		`/shells/0/header: the markup outside any section holds 2 filled buttons ("Sign in", "Join"), and it holds at most one`}
	script := "steps:\n" + step("spec", uiSpec(t)) + step("ui-outline", scriptOutput(t, schema.ContractUIOutline, bad), scriptOutput(t, schema.ContractUIOutline, good)) +
		step("ui-recipes", scriptOutput(t, schema.ContractUIRecipes, recipes))
	for _, sc := range good.Screens {
		script += "  ui-screen-" + sc.ID + ":\n" + screenStep(t, goodPart(t, sc.ID))
	}
	t.Run("the outline is asked again with the reasons", func(t *testing.T) {
		t.Parallel()
		r := earlierRun(t, fanoutNodes(), script)
		advanceDone(t, r)
		again := promptOf(t, r, "ui-outline-2")
		for _, want := range append([]string{"## Your answer could not be used"}, wants...) {
			if !strings.Contains(again, want) {
				t.Errorf("the second prompt of the outline lacks %q:\n%s", want, again)
			}
		}
	})
	t.Run("a kept outline with such a shell stops the fanout before any session", func(t *testing.T) {
		t.Parallel()
		r := earlierRun(t, fanoutNodes(), script)
		keepKept(t, r, "spec", schema.ContractSpec, json.RawMessage(strings.ReplaceAll(strings.Trim(uiSpec(t), "'"), "''", "'")))
		keepKept(t, r, "ui-outline", schema.ContractUIOutline, bad)
		keepKept(t, r, "ui-recipes", schema.ContractUIRecipes, recipes)
		r.State.Position = slices.IndexFunc(r.Nodes(), func(n schema.Node) bool { return n.ID == "ui-design" })
		out, err := Advance(context.Background(), r)
		if err != nil || out.Status != run.StatusFailed {
			t.Fatalf("Advance() = %+v, %v; want the run failed", out, err)
		}
		for _, want := range wants {
			if !strings.Contains(out.Err.Error(), want) {
				t.Errorf("the run failed with %v, want it to say %q", out.Err, want)
			}
		}
		if text := ledgerText(t, r); strings.Contains(text, `"ygg.node.id":"ui-screen-`) {
			t.Errorf("a screen session started on a shell the design input refuses:\n%s", text)
		}
	})
}
