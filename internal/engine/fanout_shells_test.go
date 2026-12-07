package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/gate/uireview"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/uipage"
)

// The shells of an outline, drawn alone (change ui-design-quality, UI-Q07; spec §4.2, the founder's decision R1): a
// fault that lives only in a shell is on the page of every screen that names it, and no screen session can mend it.
// So Odin draws each shell on a page of its own when the outline's answer comes, and a fault sends the outline back
// to its session, as a shell the design input refuses does. A shell that still has one on the second answer is kept,
// and the UI gate shows its open findings once. No screen session is asked for it.

// shellTouchWord is the marker of these tests: the command that stands for the realm's writes a touches-the-side
// finding at 390 pixels for the page of a shell that holds it.
const shellTouchWord = "Sidenav"

// shellTouchReason is the reason of that finding, as the session of the outline reads it.
func shellTouchReason(shell string) string {
	return "The shell " + shell + ` at 390 px, touches-the-side: <a> "` + shellTouchWord + `" touches the side of the window (needs 12)`
}

// shellKeyOf is where the drawing of a shell of these tests is kept: the node of the outline is ui-outline.
func shellKeyOf(shell string) string { return "ui-outline--shell-" + shell }

// touchingOutline is the outline of joinParts with the marker in the header of its shell: the design input accepts
// the shell, and its drawing shows the fault.
func touchingOutline(t *testing.T) schema.UIOutline {
	t.Helper()
	o, _, _ := joinParts()
	o.Shells = []schema.Shell{{Name: "signed-in", Footer: joinFooter,
		Header: `<nav class="ds-nav" data-variant="left"><a href="home.html">` + shellTouchWord + `</a><a href="viewer.html">A photo</a></nav>`}}
	if err := o.Check(); err != nil {
		t.Fatalf("the outline's own check refuses the marked shell, so the test proves nothing: %v", err)
	}
	ids := make([]string, len(o.Screens))
	for i, s := range o.Screens {
		ids[i] = s.ID
	}
	if problems := uipage.ShellProblems(o.Shells, ids, joinInput(t)); len(problems) > 0 {
		t.Fatalf("the design input refuses the marked shell, so the test proves nothing of the measured check: %q", problems)
	}
	return o
}

// classOutline is the outline of joinParts with a shell the design input refuses: a class of its own.
func classOutline(t *testing.T) schema.UIOutline {
	t.Helper()
	o, _, _ := joinParts()
	o.Shells = []schema.Shell{{Name: "signed-in", Header: `<nav class="top-bar"><a href="home.html">Albums</a></nav>`, Footer: joinFooter}}
	if err := o.Check(); err != nil {
		t.Fatalf("the outline's own check refuses the shell, so the test proves nothing: %v", err)
	}
	return o
}

// keepSpec keeps the spec of the UI fixtures as the output of the spec node.
func keepSpec(t *testing.T, r *run.Run) {
	t.Helper()
	keepKept(t, r, "spec", schema.ContractSpec, json.RawMessage(strings.ReplaceAll(strings.Trim(uiSpec(t), "'"), "''", "'")))
}

// atTheFanout puts the run at its fanout, with the spec, outline and the recipes of joinParts kept by an earlier
// process: no session of the outline ran in this one.
func atTheFanout(t *testing.T, r *run.Run, outline schema.UIOutline) {
	t.Helper()
	_, recipes, _ := joinParts()
	keepSpec(t, r)
	keepKept(t, r, "ui-outline", schema.ContractUIOutline, outline)
	keepKept(t, r, "ui-recipes", schema.ContractUIRecipes, recipes)
	r.State.Position = slices.IndexFunc(r.Nodes(), func(n schema.Node) bool { return n.ID == "ui-design" })
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
}

// noScreenWasAskedTwice checks that each screen had one session, and that none was told of the shell's fault.
func noScreenWasAskedTwice(t *testing.T, r *run.Run) {
	t.Helper()
	sessionsOf(t, r, map[string]int{"home": 1, "viewer": 1, "login": 1}, "a fault of a shell asks no screen session again")
	for _, stem := range []string{"ui-screen-home-1", "ui-screen-viewer-1", "ui-screen-login-1"} {
		if p := promptOf(t, r, stem); strings.Contains(p, "could not be used") || strings.Contains(p, "touches-the-side") || strings.Contains(p, "were measured") {
			t.Errorf("the prompt %s holds the fault of the shell", stem)
		}
	}
}

// A shell is drawn on a page of its own, through the renderer of the fanout: in light mode at 390 and 1280 pixels,
// measured, and in dark mode at 390 pixels for the picture. What is kept has a session key and names that no screen
// has. A kept verdict is read, and a changed shell is drawn again. On the shell's own page every fault counts,
// whatever its place.
func TestAShellIsDrawnOnAPageOfItsOwnAndKeptUnderAKeyNoScreenHas(t *testing.T) {
	t.Parallel()
	c := newDrawnRun(t, drawnSetup{})
	r, ctx := c.r, context.Background()
	keepSpec(t, r)
	n := nodeOf(t, r, "ui-design")
	leaves, err := outlineLeaves(r, n)
	if err != nil {
		t.Fatal(err)
	}
	d, err := newRenderer(r, n.ID, leaves)
	if err != nil {
		t.Fatal(err)
	}
	outline, _, _ := joinParts()
	shell := outline.Shells[0]

	// The key is the outline's, and of no screen: it holds two dashes together, which no id does.
	key := shellKey(n, "signed-in")
	if key != "ui-outline--shell-signed-in" || key != shellKeyOf("signed-in") {
		t.Fatalf("the key of the shell is %q, want ui-outline--shell-signed-in", key)
	}
	for _, id := range []string{"signed-in", "shell-signed-in", "shell"} {
		if sessionKey(n, id) == key {
			t.Errorf("the screen %s has the key of the shell", id)
		}
	}
	// Only a graph could make the two one, by the name of the fanout's body: then nothing is drawn.
	named := n
	named.Body = []schema.Node{{ID: "ui-outline-"}}
	twin := outline
	twin.Screens = append(slices.Clone(outline.Screens), schema.OutlineScreen{ID: "shell-signed-in"})
	if _, _, err := measureShell(ctx, r, d, named, twin, shell, 1); err == nil || !strings.Contains(err.Error(), "ui-outline--shell-signed-in") || len(c.drawnShells(t)) != 0 {
		t.Errorf("a shell and a screen with one key: measureShell() = %v, and %d drawings; want it refused before any drawing", err, len(c.drawnShells(t)))
	}

	res, drew, err := measureShell(ctx, r, d, n, outline, shell, 1)
	if err != nil {
		t.Fatalf("measureShell() = %v", err)
	}
	if !drew || !res.Passed || len(res.Faults) != 0 {
		t.Errorf("the clean shell: drew %t, passed %t, faults %+v", drew, res.Passed, res.Faults)
	}
	env := (&renderRun{sandbox: c.sandbox}).lastRenderEnv(t)
	pages, rules, _, draws := jobOf(t, env)
	want := []jobDraw{
		{Page: "signed-in._shell.html", Name: "signed-in._shell.light.390.png", Width: 390, Mode: "light", Measure: true},
		{Page: "signed-in._shell.html", Name: "signed-in._shell.light.1280.png", Width: 1280, Mode: "light", Measure: true},
		{Page: "signed-in._shell.html", Name: "signed-in._shell.dark.390.png", Width: 390, Mode: "dark", Measure: false},
	}
	if pages != "pages" || rules != "rules.js" || !slices.Equal(draws, want) {
		t.Errorf("the job of the shell holds the draws %+v, want %+v", draws, want)
	}
	kept := filepath.Join(r.Dir, "renders", key, "1")
	names := append(shellNames("signed-in"), "manifest.json")
	slices.Sort(names)
	if got := listing(t, kept); !slices.Equal(got, names) {
		t.Errorf("the kept folder of the shell holds %v, want exactly %v", got, names)
	}
	m := c.manifest(t, key, 1)
	if m.Node != "ui-design" || m.Shell != "signed-in" || m.Screen != "" || len(m.States) != 0 || m.Session != key || m.Attempt != 1 || !m.Passed || len(m.Answer) != 64 {
		t.Errorf("the manifest is of %s, shell %q, screen %q, session %s, attempt %d, passed %t", m.Node, m.Shell, m.Screen, m.Session, m.Attempt, m.Passed)
	}
	var held []string
	for _, p := range m.Pages {
		held = append(held, p.Path)
	}
	if !slices.Contains(held, "signed-in._shell.html") || !slices.Contains(held, "recipes.css") || !slices.Contains(held, "logo/logo-dark.svg") ||
		slices.ContainsFunc(held, func(p string) bool { return strings.HasSuffix(p, ".html") && p != "signed-in._shell.html" }) {
		t.Errorf("the pages folder of the shell held %v, want the shell's page alone and what it loads", held)
	}
	if got := c.drawnShells(t); !slices.Equal(got, []string{"signed-in"}) || len(c.drawn(t)) != 0 {
		t.Errorf("the drawings were of the shells %v and the screens %v, want the shell once", got, c.drawn(t))
	}
	if log := filepath.Join(r.Dir, "logs", key+"-1-render-1.log"); !fileExists(log) {
		t.Errorf("the log of the drawing is not at %s", log)
	}

	// The kept verdict is read: no command runs.
	again, drew, err := measureShell(ctx, r, d, n, outline, shell, 1)
	if err != nil || drew || !again.Passed || len(c.drawnShells(t)) != 1 {
		t.Errorf("the second reading: %v, drew %t, and the command ran %d times; want the kept verdict and one drawing", err, drew, len(c.drawnShells(t)))
	}
	// A screen that was asked for a link more changes nothing of the shell: the verdict stands.
	more := outline
	more.Screens = append(slices.Clone(outline.Screens), schema.OutlineScreen{ID: "account"})
	if _, drew, err := measureShell(ctx, r, d, n, more, shell, 1); err != nil || drew {
		t.Errorf("an outline with one screen more: %v, drew %t; want the kept verdict of the same shell", err, drew)
	}

	// A changed shell is drawn again, and every fault of its page counts, whatever its place.
	c.fixture(t, "draw-shell-signed-in", []byte("wide\n"))
	changed := shell
	changed.Footer = `<footer><p>Example Studio, changed</p></footer>`
	bad, drew, err := measureShell(ctx, r, d, n, outline, changed, 1)
	if err != nil || !drew {
		t.Fatalf("the changed shell: %v, drew %t; want it drawn again", err, drew)
	}
	wantReasons := []string{
		`The shell signed-in at 390 px, wider-than-window: the page is 30px wider than the window: <nav> "Albums" is widest`,
		shellTouchReason("signed-in"),
		`The shell signed-in at 390 px, blocks-touch: <nav> "Albums" and <main> are 0px apart (needs 4)`,
	}
	if bad.Passed || len(bad.Faults) != 3 || !slices.Equal(shellReasons(bad), wantReasons) {
		t.Errorf("the faulty shell passed %t with the reasons\n%q\nwant\n%q", bad.Passed, shellReasons(bad), wantReasons)
	}
	if m := c.manifest(t, key, 1); m.Passed || m.Shell != "signed-in" || len(m.Faults) != 3 || m.Faults[0].Shell != "signed-in" || m.Faults[0].Screen != "" ||
		!slices.Equal(m.Reasons, wantReasons) {
		t.Errorf("the manifest of the faulty shell is passed %t with the faults %+v and the reasons %q", m.Passed, m.Faults, m.Reasons)
	}
	if _, pictures, err := renderPictures(r, key, 1); err != nil || len(pictures) != 3 || pictures[2].Mode != "dark" || pictures[0].Name != "signed-in._shell.light.390.png" {
		t.Errorf("the kept pictures of the shell read as %d pictures, %v", len(pictures), err)
	}
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// A shell whose navigation touches the side of the window sends the outline back to its session once, with what was
// measured, on the path of a shell the design input refuses. The second outline is the one that is joined, and no
// screen session hears of it.
func TestAShellThatTouchesTheWindowSendsTheOutlineBackOnce(t *testing.T) {
	t.Parallel()
	good, _, _ := joinParts()
	c := newDrawnRun(t, drawnSetup{outlines: []schema.UIOutline{touchingOutline(t), good}})
	r := c.r
	advanceDone(t, r)
	if got := r.State.Attempts["ui-outline"]; got != 2 {
		t.Fatalf("sessions of the outline = %d, want 2: the first answer is sent back once", got)
	}
	again := promptOf(t, r, "ui-outline-2")
	for _, want := range []string{"## Your answer could not be used", "The shell signed-in was drawn at 390 and 1280 pixels, and these faults were measured:",
		"- " + shellTouchReason("signed-in"), "Mend every fault", "`ygg.ui-outline/v1`"} {
		if !strings.Contains(again, want) {
			t.Errorf("the second prompt of the outline lacks %q:\n%s", want, again)
		}
	}
	if strings.Contains(again, "is not a valid") || strings.Contains(again, "/shells/0/") {
		t.Errorf("the second prompt of the outline speaks of the contract or of the static check, and the measured check refused the shell:\n%s", again)
	}
	if strings.Contains(promptOf(t, r, "ui-outline-1"), "could not be used") {
		t.Error("the first prompt of the outline holds the refusal")
	}
	text := ledgerText(t, r)
	refused, repaired, screen := strings.Index(text, `"event":"output_refused"`), strings.Index(text, `"event":"output_repaired"`), strings.Index(text, `"ygg.node.id":"ui-screen-`)
	if refused < 0 || repaired < refused || screen < repaired {
		t.Errorf("the ledger lacks the outline refused, then repaired, then the first screen session:\n%s", text)
	}
	if !strings.Contains(text, "the measured check found 1 fault of the shell signed-in") {
		t.Errorf("the ledger does not say why the outline was refused:\n%s", text)
	}
	noScreenWasAskedTwice(t, r)

	// Each answer of the outline was drawn once, at the outline's node: the fanout read what was kept.
	if got := c.drawnShells(t); !slices.Equal(got, []string{"signed-in", "signed-in"}) {
		t.Errorf("the drawings of the shell were %v, want one for each answer of the outline", got)
	}
	key := shellKeyOf("signed-in")
	for attempt, passed := range map[int]bool{1: false, 2: true} {
		m := c.manifest(t, key, attempt)
		if m.Node != "ui-design" || m.Shell != "signed-in" || m.Attempt != attempt || m.Passed != passed || (!passed && !slices.Equal(m.Reasons, []string{shellTouchReason("signed-in")})) {
			t.Errorf("the manifest of attempt %d of the shell is of %s, shell %s, passed %t, reasons %q", attempt, m.Node, m.Shell, m.Passed, m.Reasons)
		}
	}
	if got := c.renderSandboxes(); !slices.Equal(got, []string{"render/ui-design/midgard-react"}) {
		t.Errorf("the sandboxes of the drawing are %v, want the one of the fanout, for the shells and the screens", got)
	}

	// The second outline is joined, and nothing is open.
	got, err := loadOutput[schema.UI](r, "ui-design")
	if err != nil || len(got.Screens) != 3 || len(got.Shells) != 1 || got.Shells[0].Header != joinHeader {
		t.Errorf("the output of ui-design = %+v, %v; want the three screens joined with the shell of the second outline", got, err)
	}
	if len(r.State.MeasuredShells) != 0 || len(r.State.Measured) != 0 {
		t.Errorf("the run keeps open findings %+v and %+v, and the second outline passed", r.State.MeasuredShells, r.State.Measured)
	}
	// A run with no open finding of a shell writes nothing of them: its record is the one an earlier Odin reads.
	if raw, err := os.ReadFile(filepath.Join(r.Dir, "run.json")); err != nil || strings.Contains(string(raw), "measured_shells") {
		t.Errorf("run.json holds measured_shells in a run with no open finding of a shell (%v)", err)
	}
}

// A shell that still has a measured fault on the second answer is kept (the founder's decision R2, as for a screen):
// the node of the outline does not fail, no screen session is asked for the fault, and the gate file, the review
// page and its export show the open findings once, where the shells are named. The gate stops as it did.
func TestAShellStillFaultyOnTheSecondAnswerIsKeptWithItsOpenFindings(t *testing.T) {
	t.Parallel()
	bad := touchingOutline(t)
	c := newDrawnRun(t, drawnSetup{nodes: drawnNodes() + uiGateAfterFanout, outlines: []schema.UIOutline{bad, bad}})
	r := c.r
	ctx := context.Background()
	stopsAtTheUIGate(t, r)
	if got := r.State.Attempts["ui-outline"]; got != 2 {
		t.Fatalf("sessions of the outline = %d, want 2: it is asked once more, and no more", got)
	}
	noScreenWasAskedTwice(t, r)
	if got := c.drawnShells(t); !slices.Equal(got, []string{"signed-in", "signed-in"}) {
		t.Errorf("the drawings of the shell were %v, want one for each answer of the outline, and none at the fanout", got)
	}
	want := run.Measured{Reasons: []string{shellTouchReason("signed-in")}, Pictures: "renders/" + shellKeyOf("signed-in") + "/2"}
	open := r.State.MeasuredShells["ui-design"]
	if len(open) != 1 || !slices.Equal(open["signed-in"].Reasons, want.Reasons) || open["signed-in"].Pictures != want.Pictures {
		t.Fatalf("the open findings of the shells of ui-design are %+v, want only those of signed-in: %+v", open, want)
	}
	if len(r.State.Measured) != 0 {
		t.Errorf("the run keeps open findings of screens, %+v, and the fault is the shell's", r.State.Measured)
	}
	if _, err := os.Stat(filepath.Join(r.Dir, want.Pictures, "signed-in._shell.dark.390.png")); err != nil {
		t.Errorf("the folder the record names does not hold the pictures: %v", err)
	}
	if s, err := run.LoadState(r.Dir); err != nil || !slices.Equal(s.MeasuredShells["ui-design"]["signed-in"].Reasons, want.Reasons) {
		t.Errorf("run.json, read again, holds the open findings of the shells %+v, %v", s.MeasuredShells, err)
	}
	text := ledgerText(t, r)
	if n := strings.Count(text, "the outline is kept with 1 open finding of the shell signed-in"); n != 1 {
		t.Errorf("the ledger says %d times that the outline was kept with the finding of its shell, want once:\n%s", n, text)
	}
	if strings.Count(text, `"event":"output_refused"`) != 1 {
		t.Errorf("the ledger does not hold one refusal of the outline, the first:\n%s", text)
	}
	if u, err := loadOutput[schema.UI](r, "ui-design"); err != nil || len(u.Shells) != 1 || !strings.Contains(u.Shells[0].Header, shellTouchWord) {
		t.Errorf("the output of ui-design = %+v, %v; want the design joined with the shell that was kept", u, err)
	}

	// The gate file names the shells once, and marks the one with open findings there: not on the screens.
	b, err := os.ReadFile(filepath.Join(r.Dir, "gates", "ui-gate-1.md"))
	if err != nil {
		t.Fatal(err)
	}
	gateFile := string(b)
	_, shells, ok := strings.Cut(gateFile, "\n## Shells of the UI design\n\n")
	shells, screens, _ := strings.Cut(shells, "\n## Screens of the UI design\n")
	if !ok || !strings.Contains(shells, "- signed-in: around home, viewer\n") {
		t.Fatalf("the gate file does not name the shell and its screens before the screens:\n%s", gateFile)
	}
	mark, finding, folder := strings.Index(shells, "OPEN FINDINGS of the measured check, 1"), strings.Index(shells, shellTouchReason("signed-in")), strings.Index(shells, want.Pictures)
	if mark < 0 || finding < mark || folder < mark {
		t.Errorf("the gate file does not show the mark of the shell, its finding and its folder where the shells are named:\n%s", gateFile)
	}
	if strings.Count(gateFile, "OPEN FINDINGS") != 1 || strings.Count(gateFile, "renders/") != 1 || strings.Count(gateFile, shellTouchWord) != 1 || strings.Contains(screens, "OPEN FINDINGS") {
		t.Errorf("the gate file shows the findings of the shell more than once, or on a screen:\n%s", gateFile)
	}

	// The review page and its export show the same, once, before any screen.
	rv, err := OpenUIReview(r.Project, r.State.ID, "ui-gate")
	if err != nil {
		t.Fatal(err)
	}
	if len(rv.Measured) != 0 || len(rv.Shells) != 1 || !slices.Equal(rv.Shells["signed-in"].Reasons, want.Reasons) || rv.Shells["signed-in"].Pictures != want.Pictures {
		t.Fatalf("the review holds the open findings %+v of screens and %+v of shells, want only those of signed-in", rv.Measured, rv.Shells)
	}
	page, err := uireview.Export(rv.Review)
	if err != nil {
		t.Fatal(err)
	}
	_, body, _ := strings.Cut(string(page), "<body")
	named, cards, _ := strings.Cut(body, `<section class="card"`)
	mark, finding, folder = strings.Index(named, "Open findings"), strings.Index(named, `&lt;a&gt; &#34;`+shellTouchWord+`&#34; touches the side of the window`), strings.Index(named, want.Pictures)
	if mark < 0 || finding < mark || folder < 0 || !strings.Contains(named, "<strong>signed-in</strong>") {
		t.Errorf("the exported page does not show the shell, its mark, its finding as text and its folder before the screens:\n%s", named)
	}
	if strings.Count(body, "Open findings") != 1 || strings.Contains(cards, "Open findings") {
		t.Error("the exported page shows the findings of the shell more than once, or on a screen")
	}

	// The gate stops as before, and approving goes on.
	stopsAtTheUIGate(t, r)
	if err := Approve(ctx, r, "ui-gate", schema.Decisions{}); err != nil {
		t.Fatal(err)
	}
	advanceDone(t, r)
}

// The static check of a shell keeps its rule: a shell the design input refuses on the second answer still fails the
// node, whatever the measured check said of the first. A second answer that was asked for a static reason, and has
// only a measured fault, is kept: its session was asked twice.
func TestAShellTheDesignInputRefusesOnTheSecondAnswerStillFailsTheNode(t *testing.T) {
	t.Parallel()
	t.Run("measured first, then refused by the design input", func(t *testing.T) {
		t.Parallel()
		good, _, _ := joinParts()
		c := newDrawnRun(t, drawnSetup{outlines: []schema.UIOutline{touchingOutline(t), classOutline(t), good}})
		r := c.r
		out, err := Advance(context.Background(), r)
		if err != nil || out.Status != run.StatusFailed {
			t.Fatalf("Advance() = %+v, %v; want the run failed", out, err)
		}
		for _, want := range []string{"node ui-outline: ", "after being asked twice", "/shells/0/header", "top-bar"} {
			if !strings.Contains(out.Err.Error(), want) {
				t.Errorf("the run failed with %q, want it to say %q", out.Err, want)
			}
		}
		if strings.Contains(out.Err.Error(), "touches-the-side") {
			t.Errorf("the failure names the measured fault of the first answer: %q", out.Err)
		}
		if got := r.State.Attempts["ui-outline"]; got != 2 {
			t.Errorf("sessions of the outline = %d, want 2", got)
		}
		if text := ledgerText(t, r); strings.Contains(text, `"ygg.node.id":"ui-screen-`) {
			t.Errorf("a screen session started on a shell the design input refuses:\n%s", text)
		}
		if _, ok := r.State.Outputs["ui-outline"]; ok {
			t.Error("the node kept an outline")
		}
		if got := c.drawnShells(t); !slices.Equal(got, []string{"signed-in"}) {
			t.Errorf("the drawings of the shell were %v, want only that of the first answer: a shell the design input refuses is not drawn", got)
		}
	})
	t.Run("refused by the design input first, then measured: the outline is kept", func(t *testing.T) {
		t.Parallel()
		c := newDrawnRun(t, drawnSetup{outlines: []schema.UIOutline{classOutline(t), touchingOutline(t)}})
		r := c.r
		advanceDone(t, r)
		if got := r.State.Attempts["ui-outline"]; got != 2 {
			t.Fatalf("sessions of the outline = %d, want 2", got)
		}
		if again := promptOf(t, r, "ui-outline-2"); !strings.Contains(again, "/shells/0/header") || strings.Contains(again, "were measured") {
			t.Errorf("the second prompt of the outline does not hold the static reasons alone:\n%s", again)
		}
		if open := r.State.MeasuredShells["ui-design"]["signed-in"]; !slices.Equal(open.Reasons, []string{shellTouchReason("signed-in")}) {
			t.Errorf("the open findings of the shell are %+v, want the fault of the second answer", open)
		}
		noScreenWasAskedTwice(t, r)
	})
}

// An outline that an earlier process kept, before Odin drew shells, has no kept verdict: the fanout draws its shells
// itself, before any screen session. A fault stops nothing and asks nobody: the outline is kept, the design is
// joined, and the findings go to the UI gate.
func TestAKeptOutlineWithAFaultyShellDoesNotStopTheFanout(t *testing.T) {
	t.Parallel()
	c := newDrawnRun(t, drawnSetup{})
	r := c.r
	atTheFanout(t, r, touchingOutline(t))
	advanceDone(t, r)
	if got := r.State.Attempts["ui-outline"]; got != 0 {
		t.Errorf("sessions of the outline = %d, want none: the fanout asks no session of the outline", got)
	}
	noScreenWasAskedTwice(t, r)
	if got := c.drawnShells(t); !slices.Equal(got, []string{"signed-in"}) {
		t.Errorf("the drawings of the shell were %v, want one, at the fanout", got)
	}
	text := ledgerText(t, r)
	drew, screen := strings.Index(text, "the shell signed-in has 1 open finding"), strings.Index(text, `"ygg.node.id":"ui-screen-`)
	if drew < 0 || screen < drew {
		t.Errorf("the ledger does not say, before any screen session, that the shell has an open finding:\n%s", text)
	}
	want := run.Measured{Reasons: []string{shellTouchReason("signed-in")}, Pictures: "renders/" + shellKeyOf("signed-in") + "/1"}
	if open := r.State.MeasuredShells["ui-design"]; len(open) != 1 || !slices.Equal(open["signed-in"].Reasons, want.Reasons) || open["signed-in"].Pictures != want.Pictures {
		t.Errorf("the open findings of the shells of ui-design are %+v, want %+v", open, want)
	}
	if !strings.Contains(r.State.Summaries["ui-design"], "1 shell with open findings of the measured check") {
		t.Errorf("the summary of the fanout is %q, want it to say the shell has open findings", r.State.Summaries["ui-design"])
	}
}

// A resume draws no shell it kept: the fanout reads the verdict of the outline's node, and reads it again when it
// runs again. The open findings of a kept shell still reach the run.
func TestAResumeDrawsNoShellItKept(t *testing.T) {
	t.Parallel()
	bad := touchingOutline(t)
	c := newDrawnRun(t, drawnSetup{outlines: []schema.UIOutline{bad, bad}})
	c.fixture(t, "draw-login", []byte("fail\n"))
	r := c.r
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), "the screen login") {
		t.Fatalf("Advance() = %+v, %v; want the run failed at the drawing of login", out, err)
	}
	if got := c.drawnShells(t); !slices.Equal(got, []string{"signed-in", "signed-in"}) {
		t.Fatalf("the drawings of the shell were %v, want one for each answer of the outline", got)
	}
	c.fixture(t, "draw-login", []byte("ok\n"))
	spent := r.State.Usage.InTok
	advanceDone(t, r)
	if got := c.drawnShells(t); !slices.Equal(got, []string{"signed-in", "signed-in"}) {
		t.Errorf("the drawings of the shell were %v after the resume, want no new one: the verdict was kept", got)
	}
	if r.State.Attempts["ui-outline"] != 2 || r.State.Usage.InTok != spent {
		t.Errorf("the resume ran a session: %d sessions of the outline, usage %d, want 2 and %d", r.State.Attempts["ui-outline"], r.State.Usage.InTok, spent)
	}
	if open := r.State.MeasuredShells["ui-design"]["signed-in"]; !slices.Equal(open.Reasons, []string{shellTouchReason("signed-in")}) || open.Pictures != "renders/"+shellKeyOf("signed-in")+"/2" {
		t.Errorf("the open findings of the shell after the resume are %+v", open)
	}
	if n := strings.Count(ledgerText(t, r), "the shell signed-in has 1 open finding"); n != 0 {
		t.Errorf("the fanout says %d times that it found the open finding, and it only read the verdict the outline's node kept", n)
	}
}

// render: skip on the fanout that fans out over the outline draws no shell: the node of the outline has no renderer,
// starts no sandbox and keeps nothing, and the static check of the shell still holds.
func TestRenderSkipDrawsNoShell(t *testing.T) {
	t.Parallel()
	c := newDrawnRun(t, drawnSetup{nodes: fanoutNodes(), outlines: []schema.UIOutline{touchingOutline(t)}})
	r := c.r
	advanceDone(t, r)
	if got := r.State.Attempts["ui-outline"]; got != 1 {
		t.Errorf("sessions of the outline = %d, want 1: nothing was measured", got)
	}
	if got := c.drawnShells(t); len(got) != 0 || len(c.drawn(t)) != 0 || len(c.renderSandboxes()) != 0 {
		t.Errorf("the command drew the shells %v and the screens %v in the sandboxes %v, and the fanout sets render: skip", got, c.drawn(t), c.renderSandboxes())
	}
	for _, dir := range []string{"renders", "render"} {
		if _, err := os.Stat(filepath.Join(r.Dir, dir)); !os.IsNotExist(err) {
			t.Errorf("the run folder holds %s (%v), and nothing was drawn", dir, err)
		}
	}
	if len(r.State.MeasuredShells) != 0 {
		t.Errorf("the run keeps open findings of shells, %+v, and nothing was measured", r.State.MeasuredShells)
	}

	// The static check is not switched off.
	good, _, _ := joinParts()
	static := newDrawnRun(t, drawnSetup{nodes: fanoutNodes(), outlines: []schema.UIOutline{classOutline(t), good}})
	advanceDone(t, static.r)
	if again := promptOf(t, static.r, "ui-outline-2"); !strings.Contains(again, "/shells/0/header") || !strings.Contains(again, "top-bar") {
		t.Errorf("the static check did not send the outline back:\n%s", again)
	}
}

// A drawing of a shell that fails is no reason for a session: Odin draws once more, and the second failure fails the
// node it ran in, which names the shell, the cause and the log. At the node of the outline, no session is asked again
// and no screen session starts. At the fanout, the outline stays kept, and a resume draws with no session.
func TestAFailedDrawingOfAShellFailsTheNodeAndAsksNoSession(t *testing.T) {
	t.Parallel()
	log := "logs/" + shellKeyOf("signed-in") + "-1-render-2.log"
	t.Run("at the node of the outline", func(t *testing.T) {
		t.Parallel()
		good, _, _ := joinParts()
		c := newDrawnRun(t, drawnSetup{outlines: []schema.UIOutline{good, good}})
		c.fixture(t, "draw-shell-signed-in", []byte("fail\n"))
		r := c.r
		out, err := Advance(context.Background(), r)
		if err != nil || out.Status != run.StatusFailed {
			t.Fatalf("Advance() = %+v, %v; want the run failed at the drawing of the shell", out, err)
		}
		for _, want := range []string{"node ui-outline: ", "the drawing of the shell signed-in failed twice", "exit status 3", "render: the browser stopped", log, "no session is asked again for it"} {
			if !strings.Contains(out.Err.Error(), want) {
				t.Errorf("the run failed with %q, want it to say %q", out.Err, want)
			}
		}
		if strings.Contains(out.Err.Error(), "\n") {
			t.Errorf("the failure is not one line: %q", out.Err)
		}
		if !fileExists(filepath.Join(r.Dir, filepath.FromSlash(log))) {
			t.Errorf("the log the failure names is not there: %s", log)
		}
		if got := r.State.Attempts["ui-outline"]; got != 1 {
			t.Errorf("sessions of the outline = %d, want 1: a failed drawing asks no session again", got)
		}
		if got := c.drawnShells(t); !slices.Equal(got, []string{"signed-in", "signed-in"}) {
			t.Errorf("the drawings of the shell were %v, want two: a failed drawing is made once more", got)
		}
		text := ledgerText(t, r)
		if strings.Contains(text, `"event":"output_refused"`) || strings.Contains(text, `"ygg.node.id":"ui-screen-`) || strings.Contains(text, `"ygg.node.id":"ui-recipes"`) {
			t.Errorf("the outline was refused, or a later session started, after a drawing that failed:\n%s", text)
		}
		if _, err := os.Stat(filepath.Join(r.Dir, "renders")); !os.IsNotExist(err) {
			t.Errorf("a drawing that failed kept something: %v", err)
		}
	})
	t.Run("at the fanout", func(t *testing.T) {
		t.Parallel()
		good, _, _ := joinParts()
		c := newDrawnRun(t, drawnSetup{})
		c.fixture(t, "draw-shell-signed-in", []byte("fail\n"))
		r := c.r
		atTheFanout(t, r, good)
		out, err := Advance(context.Background(), r)
		if err != nil || out.Status != run.StatusFailed {
			t.Fatalf("Advance() = %+v, %v; want the run failed at the drawing of the shell", out, err)
		}
		for _, want := range []string{"node ui-design: ", "the drawing of the shell signed-in failed twice", log, "the outline is kept, and a resume draws it again"} {
			if !strings.Contains(out.Err.Error(), want) {
				t.Errorf("the run failed with %q, want it to say %q", out.Err, want)
			}
		}
		if text := ledgerText(t, r); strings.Contains(text, `"ygg.node.id":"ui-screen-`) || len(c.drawn(t)) != 0 {
			t.Errorf("a screen session started, or a screen was drawn, before the shell had its verdict:\n%s", text)
		}
		// The browser works again: the resume draws the shell and goes on, and asks no session of the outline.
		c.fixture(t, "draw-shell-signed-in", []byte("ok\n"))
		advanceDone(t, r)
		if got := c.drawnShells(t); !slices.Equal(got, []string{"signed-in", "signed-in", "signed-in"}) {
			t.Errorf("the drawings of the shell were %v, want the two that failed and the one of the resume", got)
		}
		if got := r.State.Attempts["ui-outline"]; got != 0 {
			t.Errorf("sessions of the outline = %d, want none", got)
		}
		sessionsOf(t, r, map[string]int{"home": 1, "viewer": 1, "login": 1}, "the resume runs each screen once")
	})
}

// A screen and a shell may have one name: their drawings are kept apart, and neither is read for the other.
func TestAShellNamedAsAScreenIsKeptApart(t *testing.T) {
	t.Parallel()
	o, _, _ := joinParts()
	o.Shells = []schema.Shell{{Name: "home", Header: joinHeader, Footer: joinFooter}}
	for i := range o.Screens {
		if o.Screens[i].Shell != "" {
			o.Screens[i].Shell = "home"
		}
	}
	if err := o.Check(); err != nil {
		t.Fatalf("the outline's own check refuses a shell named as a screen, so the test proves nothing: %v", err)
	}
	c := newDrawnRun(t, drawnSetup{outlines: []schema.UIOutline{o}})
	c.shellFixtures(t, "home")
	r := c.r
	advanceDone(t, r)
	if got := c.drawnShells(t); !slices.Equal(got, []string{"home"}) {
		t.Errorf("the drawings of shells were %v, want the shell home once", got)
	}
	if got := c.drawn(t); !slices.Equal(got, []string{"home", "viewer", "login"}) {
		t.Errorf("the drawings of screens were %v, want each screen once", got)
	}
	shell, screen := c.manifest(t, shellKeyOf("home"), 1), c.manifest(t, "ui-screen-home", 1)
	if shell.Shell != "home" || shell.Screen != "" || screen.Screen != "home" || screen.Shell != "" || shell.Session == screen.Session {
		t.Errorf("the manifests are of shell %q screen %q (%s) and of shell %q screen %q (%s)", shell.Shell, shell.Screen, shell.Session, screen.Shell, screen.Screen, screen.Session)
	}
	want := append(shellNames("home"), "manifest.json")
	slices.Sort(want)
	if got := listing(t, filepath.Join(r.Dir, "renders", shellKeyOf("home"), "1")); !slices.Equal(got, want) {
		t.Errorf("the kept folder of the shell holds %v, want %v", got, want)
	}
}
