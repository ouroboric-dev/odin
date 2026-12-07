package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/gate/uireview"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
	"github.com/ouroboric-dev/odin/internal/uimeasure"
)

// The measured check in the fanout of the UI design (change ui-design-quality, UI-Q07; spec §4.2 and §7.1): after the
// structure check of a screen, Odin draws its pages in the render sandbox and applies the rendered rules. A fault of
// the screen asks its session again with the reasons, as one attempt; a screen that still has one on the node's last
// attempt is kept, and the UI gate shows its open findings; a fault of the shell alone, and a drawing that fails, are
// no reason for a session.

// touchWord is the marker of these tests: the command that stands for the realm's writes a touches-the-side finding
// at 390 pixels for a page that holds it.
const touchWord = "Sidetouch"

// touchReason is the reason of that finding, as the session of screen reads it.
func touchReason(screen string) string {
	return "The screen " + screen + ` at 390 px, touches-the-side: <p> "` + touchWord + `" touches the side of the window (needs 12)`
}

// shellReason is the reason of the finding of the shell that a fixture gives the screen home.
const shellReason = `The screen home at 390 px, pressables-too-near: <a> "Albums" and <a> "A photo" are 2px apart (needs 8)`

// touching is the answer of screen id with the marker in its prototype: its structure passes, and its drawing shows
// the fault.
func touching(t *testing.T, id string) schema.UIScreen {
	t.Helper()
	p := goodPart(t, id)
	p.Prototype = `<main class="ds-page"><p>` + touchWord + `</p><a class="ds-link" data-variant="colour" href="home.html">Back</a></main>`
	outline, recipes, _ := joinParts()
	if _, refused := checkStructure(outline, recipes, joinInput(t), id, p); refused != nil {
		t.Fatalf("the structure check refuses the marked answer, so the test proves nothing of the measured check: %v", refused)
	}
	return p
}

// drawnNodes is the graph of fanoutNodes with the rendered check on: its fanout does not set render: skip. Each pair
// of replace changes the first text of the graph into the second.
func drawnNodes(replace ...string) string {
	nodes := strings.Replace(fanoutNodes(), "    render: skip\n", "", 1)
	if strings.Contains(nodes, "render:") {
		panic("drawnNodes: the fixture still switches the rendered check off")
	}
	return strings.NewReplacer(replace...).Replace(nodes)
}

// drawnSetup says what a drawnRun is: its graph ("" is drawnNodes()), whether the web realm names leaf.renders, and how
// each screen answers, in order (nil is goodScreens()).
type drawnSetup struct {
	nodes     string
	noRenders bool
	screens   map[string][]schema.UIScreen
	outlines  []schema.UIOutline // the answers of the outline's session, in order; nil is the outline of joinParts
}

// drawnRun is a run of the three stages of the UI design with a sandbox, whose web realm names a draw command. The
// command is a shell script that stands for the realm's: it reads which screen of joinParts the job is of, copies a
// picture for every name, and writes a measure.json of the fixtures folder. It writes the one with the
// touches-the-side finding when the screen's page holds touchWord. The file draw-<screen> changes what it does: fail
// makes it end badly, and shell makes it write a finding of the shell. It writes a line when it starts and when it
// ends, so a test sees which screens were drawn, in what order, and that no two were drawn at once.
//
// A job of a shell drawn alone is told by the name of its first picture, and has its own fixtures (shellFixtures) and
// its own log, shells: the file draw-shell-<name> says fail or wide, and the measure.json holds the touches-the-side
// finding when the shell's page holds shellTouchWord.
type drawnRun struct {
	r       *run.Run
	sandbox *sandboxfake.Sandbox
	fix     string // the host's folder of the command's fixtures
}

func newDrawnRun(t *testing.T, o drawnSetup) *drawnRun {
	t.Helper()
	dir, _ := designFixture(t)
	c := &drawnRun{fix: t.TempDir()}
	fix := c.fix
	states := map[string][]string{"home": {"empty"}, "viewer": nil, "login": nil}
	var names []string
	for _, s := range []string{"home", "viewer", "login"} {
		mine := renderNames(s, states[s]...)
		names = append(names, mine...)
		at390 := s + "._.light.390.png"
		c.fixture(t, "draw-"+s, []byte("ok\n"))
		c.fixture(t, "measure-"+s+"-clean.json", measureOf(t, mine, nil))
		c.fixture(t, "measure-"+s+"-touch.json", measureOf(t, mine, map[string][]uimeasure.Finding{at390: {{Rule: uimeasure.RuleTouchesTheSide,
			Key: "touches-the-side body1/main1/p0", Element: `<p> "` + touchWord + `"`, What: `<p> "` + touchWord + `" touches the side of the window (needs 12)`, Value: 4}}}))
		c.fixture(t, "measure-"+s+"-shell.json", measureOf(t, mine, map[string][]uimeasure.Finding{at390: {{Rule: uimeasure.RulePressablesTooNear,
			Key: "pressables-too-near body1/nav0/a1 body1/nav0/a2", Element: `<a> "Albums" and <a> "A photo"`, What: `<a> "Albums" and <a> "A photo" are 2px apart (needs 8)`, Value: 2}}}))
	}
	c.fixture(t, "picture.png", pictureOf(t, 8, 8))
	c.shellFixtures(t, "signed-in")
	// The name of the shell is what stands before ._shell.light.390.png in the job, after the quote that opens the name.
	shell := `set -e; case "$YGG_RENDER" in *._shell.light.390.png*) x=${YGG_RENDER%%._shell.light.390.png*}; s=${x##*\"}; ` +
		`echo "start $s" >> ` + fix + `/shells; test -f rules.js; test -f pages/$s._shell.html; test -f pages/tokens.css; test -f pages/recipes.css; ` +
		`test ! -f pages/home.html; how=$(cat ` + fix + `/draw-shell-$s); ` +
		`if test "$how" = fail; then echo "render: the browser stopped"; echo "end $s" >> ` + fix + `/shells; exit 3; fi; ` +
		`mkdir -p "$YGG_RENDER_OUT"; for n in $s._shell.light.390.png $s._shell.light.1280.png $s._shell.dark.390.png; do cp ` + fix + `/picture.png "$YGG_RENDER_OUT/$n"; done; ` +
		`m=clean; if grep -q ` + shellTouchWord + ` pages/$s._shell.html; then m=touch; fi; if test "$how" = wide; then m=wide; fi; ` +
		`cp ` + fix + `/measure-shell-$s-$m.json "$YGG_RENDER_OUT/measure.json"; echo "end $s" >> ` + fix + `/shells; exit 0;; esac; `
	script := shell + `case "$YGG_RENDER" in *viewer._.light.390.png*) s=viewer;; *login._.light.390.png*) s=login;; *) s=home;; esac; ` +
		`echo "start $s" >> ` + fix + `/log; if test -f ` + fix + `/slow; then sleep 0.05; fi; ` +
		`test -f rules.js; test -f pages/$s.html; test -f pages/tokens.css; how=$(cat ` + fix + `/draw-$s); ` +
		`if test "$how" = fail; then echo "render: the browser stopped"; echo "end $s" >> ` + fix + `/log; exit 3; fi; ` +
		`mkdir -p "$YGG_RENDER_OUT"; for n in ` + strings.Join(names, " ") + `; do cp ` + fix + `/picture.png "$YGG_RENDER_OUT/$n"; done; ` +
		`m=clean; if grep -q ` + touchWord + ` pages/$s.html; then m=touch; fi; if test "$how" = shell; then m=shell; fi; ` +
		`cp ` + fix + `/measure-$s-$m.json "$YGG_RENDER_OUT/measure.json"; echo "end $s" >> ` + fix + `/log`

	realms := uiRealms(true)
	realms[0].files["u.md"] = "Design the interface.\n"
	realms[0].pack = strings.Replace(realms[0].pack, "checks:\n  unit:", "checks:\n  render: [sh, -c, '"+script+"']\n  unit:", 1)
	if !o.noRenders {
		realms[0].pack = strings.Replace(realms[0].pack, "checks: [unit]\n", "checks: [unit]\n  renders: render\n", 1)
	}
	for i := range realms {
		realms[i].pack += sandboxLeaves[strings.Index(sandboxLeaves, "sandbox:\n"):]
	}
	if o.nodes == "" {
		o.nodes = drawnNodes()
	}
	if o.screens == nil {
		o.screens = goodScreens()
	}
	outline, recipes, _ := joinParts()
	if o.outlines == nil {
		o.outlines = []schema.UIOutline{outline}
	}
	var outlines []string
	for _, answer := range o.outlines {
		outlines = append(outlines, scriptOutput(t, schema.ContractUIOutline, answer))
	}
	steps := "steps:\n" + step("spec", uiSpec(t)) + step("ui-outline", outlines...) + step("ui-recipes", scriptOutput(t, schema.ContractUIRecipes, recipes))
	for _, s := range outline.Screens {
		steps += "  ui-screen-" + s.ID + ":\n"
		for _, p := range o.screens[s.ID] {
			steps += screenStep(t, p)
		}
	}
	c.sandbox = &sandboxfake.Sandbox{Dirs: map[string]string{RendersDir: t.TempDir()}}
	c.r = startRealms(t, realmsSetup{nodes: o.nodes, script: steps, realms: realms, design: dir, sandbox: c.sandbox})
	return c
}

// fixture writes a file of the command's fixtures.
func (c *drawnRun) fixture(t *testing.T, name string, data []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(c.fix, name), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// shellFixtures writes what the command needs to draw the shell name alone: that it draws, and its measure.json with
// no finding (clean), with the touches-the-side finding of the shell's link (touch), and with that finding and two
// that are not of the shell's own elements (wide): one of the page as a whole and one whose key names the main.
func (c *drawnRun) shellFixtures(t *testing.T, name string) {
	t.Helper()
	names := shellNames(name)
	touch := uimeasure.Finding{Rule: uimeasure.RuleTouchesTheSide, Key: "touches-the-side body1/nav0/a0", Element: `<a> "` + shellTouchWord + `"`,
		What: `<a> "` + shellTouchWord + `" touches the side of the window (needs 12)`, Value: 4}
	c.fixture(t, "draw-shell-"+name, []byte("ok\n"))
	c.fixture(t, "measure-shell-"+name+"-clean.json", measureOf(t, names, nil))
	c.fixture(t, "measure-shell-"+name+"-touch.json", measureOf(t, names, map[string][]uimeasure.Finding{names[0]: {touch}}))
	c.fixture(t, "measure-shell-"+name+"-wide.json", measureOf(t, names, map[string][]uimeasure.Finding{names[0]: {touch,
		{Rule: uimeasure.RuleWiderThanWindow, Key: "wider-than-window", Element: `<nav> "Albums"`, What: `the page is 30px wider than the window: <nav> "Albums" is widest`, Value: 30},
		{Rule: uimeasure.RuleBlocksTouch, Key: "blocks-touch body1/nav0 body1/main1", Element: `<nav> "Albums" and <main>`, What: `<nav> "Albums" and <main> are 0px apart (needs 4)`, Value: 0}}}))
}

// shellNames are the names of the pictures of a shell drawn alone: at 390 then 1280 pixels in light mode, then at 390
// pixels in dark mode.
func shellNames(shell string) []string {
	return []string{shell + "._shell.light.390.png", shell + "._shell.light.1280.png", shell + "._shell.dark.390.png"}
}

// drawn lists the screens the command was started for, in order: one entry for each drawing.
func (c *drawnRun) drawn(t *testing.T) []string {
	t.Helper()
	return c.started(t, "log")
}

// drawnShells lists the shells the command was started for, in order: one entry for each drawing of a shell alone.
func (c *drawnRun) drawnShells(t *testing.T) []string {
	t.Helper()
	return c.started(t, "shells")
}

// started lists what the command wrote that it started, in the log name.
func (c *drawnRun) started(t *testing.T, name string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(c.fix, name))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var out []string
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if s, ok := strings.CutPrefix(line, "start "); ok {
			out = append(out, s)
		}
	}
	return out
}

// times is how many of list are id.
func times(list []string, id string) int {
	n := 0
	for _, x := range list {
		if x == id {
			n++
		}
	}
	return n
}

// renderSandboxes are the sandboxes of the drawing that came up.
func (c *drawnRun) renderSandboxes() []string {
	var out []string
	for _, up := range c.sandbox.Ups {
		if strings.HasPrefix(up.Name, "render/") {
			out = append(out, up.Name)
		}
	}
	return out
}

func (c *drawnRun) manifest(t *testing.T, key string, attempt int) keptManifest {
	t.Helper()
	return (&renderRun{r: c.r}).manifest(t, key, attempt)
}

// sessionsOf checks how many sessions each screen had.
func sessionsOf(t *testing.T, r *run.Run, want map[string]int, why string) {
	t.Helper()
	for id, n := range want {
		if got := r.State.Attempts["ui-screen-"+id]; got != n {
			t.Errorf("sessions of %s = %d, want %d: %s", id, got, n, why)
		}
	}
}

// A screen whose drawing touches the side of the window is asked again alone, with what was measured, as one attempt
// of the fanout: the other screens are not asked again. Each attempt keeps its pictures and its manifest.
func TestAScreenThatTouchesTheWindowIsAskedAgain(t *testing.T) {
	t.Parallel()
	c := newDrawnRun(t, drawnSetup{screens: withScript("viewer", touching(t, "viewer"), goodPart(t, "viewer"))})
	r := c.r
	advanceDone(t, r)
	sessionsOf(t, r, map[string]int{"home": 1, "viewer": 2, "login": 1}, "only the screen with a measured fault is asked again")
	if got, want := screenSessions(t, r), []string{"ui-screen-home", "ui-screen-viewer", "ui-screen-login", "ui-screen-viewer"}; !slices.Equal(got, want) {
		t.Errorf("screen sessions = %v, want %v: the refusal is one attempt of the fanout, with no session of its own in the round", got, want)
	}
	if got, want := c.drawn(t), []string{"home", "viewer", "login", "viewer"}; !slices.Equal(got, want) {
		t.Errorf("the drawings were of %v, want %v: each answer is drawn once", got, want)
	}

	again := promptOf(t, r, "ui-screen-viewer-2")
	for _, want := range []string{"## Your answer could not be used", "The screen viewer was drawn at 390 and 1280 pixels, and these faults were measured:",
		"- " + touchReason("viewer"), "touches-the-side", "390", `<p> "` + touchWord + `"`, "`ygg.ui-screen/v1`"} {
		if !strings.Contains(again, want) {
			t.Errorf("the second prompt of the viewer lacks %q:\n%s", want, again)
		}
	}
	if strings.Contains(again, "cannot be joined") || strings.Contains(again, "is not a valid") {
		t.Errorf("the second prompt of the viewer speaks of the join or of the contract, and the measured check refused it:\n%s", again)
	}
	for _, stem := range []string{"ui-screen-home-1", "ui-screen-viewer-1", "ui-screen-login-1"} {
		if p := promptOf(t, r, stem); strings.Contains(p, "could not be used") || strings.Contains(p, "touches-the-side") {
			t.Errorf("the prompt %s holds the refusal of the viewer", stem)
		}
	}

	// Both attempts of the viewer are kept, each with its pictures, the dark one too, and its verdict.
	for attempt, passed := range map[int]bool{1: false, 2: true} {
		kept := filepath.Join(r.Dir, "renders", "ui-screen-viewer", fmt.Sprint(attempt))
		want := append(renderNames("viewer"), "manifest.json")
		slices.Sort(want)
		if got := listing(t, kept); !slices.Equal(got, want) || !slices.Contains(got, "viewer._.dark.390.png") {
			t.Errorf("the kept folder of attempt %d holds %v, want exactly %v", attempt, got, want)
		}
		m := c.manifest(t, "ui-screen-viewer", attempt)
		// The answer that stands is the second: the manifest of each attempt names the answer it drew.
		last := r.State.Outputs["ui-screen-viewer"].SHA256
		if m.Node != "ui-design" || m.Screen != "viewer" || m.Attempt != attempt || m.Passed != passed || len(m.Answer) != 64 || (m.Answer == last) != (attempt == 2) {
			t.Errorf("the manifest of attempt %d is of %s %s, attempt %d, passed %t, answer %s", attempt, m.Node, m.Screen, m.Attempt, m.Passed, m.Answer)
		}
		if passed != (len(m.Reasons) == 0) || (!passed && !slices.Equal(m.Reasons, []string{touchReason("viewer")})) {
			t.Errorf("the manifest of attempt %d has the reasons %q", attempt, m.Reasons)
		}
	}
	for _, key := range []string{"ui-screen-home", "ui-screen-login"} {
		if m := c.manifest(t, key, 1); !m.Passed || len(m.Files) == 0 || !strings.HasSuffix(m.Files[len(m.Files)-1].Name, "._.dark.390.png") {
			t.Errorf("the manifest of %s is %+v, want a pass that holds the dark picture last", key, m)
		}
	}
	if m := c.manifest(t, "ui-screen-home", 1); !slices.Equal(m.States, []string{"empty"}) || len(m.Files) != 5 {
		t.Errorf("home was drawn with the states %v and %d pictures, want its state empty and 5 pictures", m.States, len(m.Files))
	}

	// One sandbox drew them all: scratch, on the web realm's stack, with no way out.
	if got := c.renderSandboxes(); !slices.Equal(got, []string{"render/ui-design/midgard-react"}) {
		t.Fatalf("the sandboxes of the drawing are %v, want one, render/ui-design/midgard-react", got)
	}
	up := c.sandbox.Ups[slices.IndexFunc(c.sandbox.Ups, func(u gungnir.SandboxSpec) bool { return u.Name == "render/ui-design/midgard-react" })]
	if !up.Scratch || !strings.Contains(up.Stack, "golang:1.26.7") || up.Leaf != filepath.Join(r.Dir, "render", "ui-design") ||
		len(up.Egress) != 0 || len(up.Services) != 0 || up.Models != nil || up.GitDir != "" {
		t.Errorf("the sandbox of the drawing is %+v, want a scratch one on the realm's stack with no egress", up)
	}

	// The design holds the viewer's second answer, and no finding is open.
	got, err := loadOutput[schema.UI](r, "ui-design")
	if err != nil || len(got.Screens) != 3 || got.Screens[1].Prototype != goodPart(t, "viewer").Prototype {
		t.Errorf("the output of ui-design = %+v, %v; want the three screens joined, with the viewer's second answer", got, err)
	}
	if len(r.State.Measured) != 0 {
		t.Errorf("the run keeps open findings %+v, and every screen passed", r.State.Measured)
	}
	if _, ok := r.State.Fanouts["ui-design"]; ok {
		t.Error("a finished fanout keeps its record")
	}
}

// uiGateAfterFanout is the UI gate after the fanout, as the software graph has it.
const uiGateAfterFanout = "  - { id: ui-gate, kind: gate, gate: ui, reruns: ui-outline }\n"

// A screen that still has a measured fault on the node's last attempt is kept (the founder, 2026-12-07): the node
// succeeds, the join runs, and the gate file and the review page show the open findings before the screen's
// prototype. The gate stops as it did, and approving it goes on.
func TestAScreenWithAFaultOnTheLastAttemptIsKeptWithItsOpenFindings(t *testing.T) {
	t.Parallel()
	bad := touching(t, "viewer")
	c := newDrawnRun(t, drawnSetup{nodes: drawnNodes() + uiGateAfterFanout, screens: withScript("viewer", bad, bad, bad, goodPart(t, "viewer"))})
	r := c.r
	ctx := context.Background()
	stopsAtTheUIGate(t, r)
	sessionsOf(t, r, map[string]int{"home": 1, "viewer": 3, "login": 1}, "the viewer has the node's three attempts and no more")
	got, err := loadOutput[schema.UI](r, "ui-design")
	if err != nil || len(got.Screens) != 3 || got.Screens[1].Prototype != bad.Prototype {
		t.Fatalf("the output of ui-design = %+v, %v; want the three screens joined, with the viewer's last answer", got, err)
	}
	want := run.Measured{Reasons: []string{touchReason("viewer")}, Pictures: "renders/ui-screen-viewer/3"}
	open := r.State.Measured["ui-design"]
	if len(open) != 1 || !slices.Equal(open["viewer"].Reasons, want.Reasons) || open["viewer"].Pictures != want.Pictures {
		t.Fatalf("the open findings of ui-design are %+v, want only the viewer's: %+v", open, want)
	}
	if _, ok := r.State.Fanouts["ui-design"]; ok {
		t.Error("a finished fanout keeps its record, which a later run of the node would use")
	}
	if _, err := os.Stat(filepath.Join(r.Dir, want.Pictures, "viewer._.dark.390.png")); err != nil {
		t.Errorf("the folder the record names does not hold the pictures: %v", err)
	}
	if text := ledgerText(t, r); !strings.Contains(text, "the screen is kept with 1 open finding") {
		t.Errorf("the ledger does not say the viewer was kept with its finding:\n%s", text)
	}
	// It is saved with the run: another process reads it.
	if s, err := run.LoadState(r.Dir); err != nil || !slices.Equal(s.Measured["ui-design"]["viewer"].Reasons, want.Reasons) {
		t.Errorf("run.json, read again, holds the open findings %+v, %v", s.Measured, err)
	}

	// The gate file marks the viewer before its prototype, lists the findings and names the folder of the pictures.
	b, err := os.ReadFile(filepath.Join(r.Dir, "gates", "ui-gate-1.md"))
	if err != nil {
		t.Fatal(err)
	}
	gateFile := string(b)
	_, viewer, _ := strings.Cut(gateFile, "\n- viewer: ")
	viewer, _, _ = strings.Cut(viewer, "\n- login: ")
	mark, finding, folder, proto := strings.Index(viewer, "OPEN FINDINGS"), strings.Index(viewer, touchReason("viewer")), strings.Index(viewer, "renders/ui-screen-viewer/3"),
		strings.Index(viewer, "prototype ui/viewer.html")
	if mark < 0 || finding < mark || folder < mark || proto < finding || proto < folder {
		t.Errorf("the gate file does not show the viewer's mark, its finding and its folder before its prototype:\n%s", gateFile)
	}
	if strings.Count(gateFile, "OPEN FINDINGS") != 1 || strings.Count(gateFile, "renders/") != 1 {
		t.Errorf("the gate file marks a screen with no open finding:\n%s", gateFile)
	}

	// The review page and its export show the same, before the prototype of the screen.
	rv, err := OpenUIReview(r.Project, r.State.ID, "ui-gate")
	if err != nil {
		t.Fatal(err)
	}
	if len(rv.Measured) != 1 || !slices.Equal(rv.Measured["viewer"], want.Reasons) {
		t.Fatalf("the review holds the open findings %+v, want the viewer's", rv.Measured)
	}
	page, err := uireview.Export(rv.Review)
	if err != nil {
		t.Fatal(err)
	}
	_, card, _ := strings.Cut(string(page), `data-screen="viewer"`)
	card, _, _ = strings.Cut(card, `data-screen="login"`)
	mark, finding, proto = strings.Index(card, "Open findings"), strings.Index(card, `&lt;p&gt; &#34;`+touchWord+`&#34; touches the side of the window`), strings.Index(card, "<iframe")
	if mark < 0 || finding < mark || proto < finding {
		t.Errorf("the exported page does not show the viewer's mark and its finding, as text, before its prototype:\n%s", card)
	}
	if strings.Count(string(page), "Open findings") != 1 {
		t.Error("the exported page marks a screen with no open finding")
	}

	// The gate stops as before, and approving goes on.
	stopsAtTheUIGate(t, r)
	if err := Approve(ctx, r, "ui-gate", schema.Decisions{}); err != nil {
		t.Fatal(err)
	}
	advanceDone(t, r)
}

// A screen that fails the structure check on the node's last attempt still fails the node, whatever the measured
// check said of its earlier answers. So does a screen that answered for another screen.
func TestAScreenThatFailsTheStructureCheckOnTheLastAttemptStillFailsTheNode(t *testing.T) {
	t.Parallel()
	other := goodPart(t, "login")
	other.ID = "home"
	for name, tc := range map[string]struct {
		last schema.UIScreen
		want string
	}{
		"a prototype the design input refuses": {scriptedBad(t, "viewer"), "after 3 tries: the parts of the UI design do not join: screen viewer: /screens/1/prototype: "},
		"an answer for another screen":         {other, "after 3 tries: the answers for viewer are not for the screen asked"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := newDrawnRun(t, drawnSetup{screens: withScript("viewer", touching(t, "viewer"), touching(t, "viewer"), tc.last)})
			r := c.r
			out, err := Advance(context.Background(), r)
			if err != nil || out.Status != run.StatusFailed {
				t.Fatalf("Advance() = %+v, %v; want the run failed", out, err)
			}
			if !strings.Contains(out.Err.Error(), tc.want) {
				t.Errorf("the run failed with %q, want it to say %q", out.Err, tc.want)
			}
			if strings.Contains(out.Err.Error(), "touches-the-side") {
				t.Errorf("the failure names a measured fault of an earlier answer: %q", out.Err)
			}
			sessionsOf(t, r, map[string]int{"home": 1, "viewer": 3, "login": 1}, "the viewer has the node's three attempts")
			rec := r.State.Fanouts["ui-design"]
			if rec == nil || rec.Done["viewer"] || len(rec.Measured) != 0 || rec.Why["viewer"] == "" || !rec.Done["home"] || !rec.Done["login"] {
				t.Errorf("the fanout record = %+v, want the viewer not done, with the reason of its last answer and no measured finding", rec)
			}
			if len(r.State.Measured) != 0 {
				t.Errorf("the run keeps open findings %+v of a node that failed", r.State.Measured)
			}
			if _, ok := r.State.Outputs["ui-design"]; ok {
				t.Error("the node kept a design")
			}
		})
	}
}

// A fault that lives only in the shell is not a reason for a screen (the founder, 2026-12-07): no session is asked
// again for it. It stays in the kept manifest as it was measured, and the ledger says so, and where the verdict of
// the shell drawn alone is: that one is the outline's, and here the shell alone has no fault, so nothing is open.
func TestAFaultOfTheShellAloneAsksNoScreenAgain(t *testing.T) {
	t.Parallel()
	c := newDrawnRun(t, drawnSetup{})
	c.fixture(t, "draw-home", []byte("shell\n"))
	r := c.r
	advanceDone(t, r)
	sessionsOf(t, r, map[string]int{"home": 1, "viewer": 1, "login": 1}, "a fault of the shell asks no screen again")
	m := c.manifest(t, "ui-screen-home", 1)
	if m.Passed || len(m.Faults) != 1 || m.Faults[0].Place != "shell" || m.Faults[0].Rule != "pressables-too-near" || !slices.Equal(m.Reasons, []string{shellReason}) {
		t.Errorf("the manifest of home is passed %t with the faults %+v and the reasons %q; want the fault of the shell kept as it was measured", m.Passed, m.Faults, m.Reasons)
	}
	text := ledgerText(t, r)
	if n := strings.Count(text, "1 fault of the shell is no reason for the screen"); n != 1 {
		t.Errorf("the ledger says %d times that a fault of the shell is no reason for the screen, want once, for home:\n%s", n, text)
	}
	if !strings.Contains(text, "pressables-too-near") {
		t.Errorf("the ledger does not name the fault of the shell:\n%s", text)
	}
	if want := "The shell signed-in was measured alone, before any screen session: its own verdict is in renders/ui-outline--shell-signed-in/1/manifest.json"; strings.Count(text, want) != 1 {
		t.Errorf("the ledger does not say once that the shell was measured alone, and where its verdict is:\n%s", text)
	}
	if m := c.manifest(t, "ui-outline--shell-signed-in", 1); !m.Passed || m.Shell != "signed-in" {
		t.Errorf("the verdict the ledger names is passed %t, of the shell %q; want the pass of the shell drawn alone", m.Passed, m.Shell)
	}
	if len(r.State.Measured) != 0 || len(r.State.MeasuredShells) != 0 {
		t.Errorf("the run keeps open findings %+v and %+v: the fault is the shell's, and the shell drawn alone has none", r.State.Measured, r.State.MeasuredShells)
	}
	for _, stem := range []string{"ui-screen-home-1", "ui-screen-viewer-1", "ui-screen-login-1"} {
		if strings.Contains(promptOf(t, r, stem), "pressables-too-near") {
			t.Errorf("the prompt %s holds the fault of the shell", stem)
		}
	}
}

// A drawing that fails is no reason for a session: Odin draws once more, and the second failure stops the node, which
// names the screen, the cause and the log. The answer is kept, so a resume only draws: it asks no session for the
// screen, and it draws no screen that was done.
func TestAFailedDrawingStopsTheNodeAndTheResumeDrawsWithNoSession(t *testing.T) {
	t.Parallel()
	c := newDrawnRun(t, drawnSetup{})
	c.fixture(t, "draw-login", []byte("fail\n"))
	r := c.r
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusFailed {
		t.Fatalf("Advance() = %+v, %v; want the run failed at the drawing of login", out, err)
	}
	for _, want := range []string{"node ui-design: ", "the screen login", "failed twice", "exit status 3", "render: the browser stopped", "logs/ui-screen-login-1-render-2.log"} {
		if !strings.Contains(out.Err.Error(), want) {
			t.Errorf("the run failed with %q, want it to say %q", out.Err, want)
		}
	}
	if _, err := os.Stat(filepath.Join(r.Dir, "logs", "ui-screen-login-1-render-2.log")); err != nil {
		t.Errorf("the log the failure names is not there: %v", err)
	}
	sessionsOf(t, r, map[string]int{"home": 1, "viewer": 1, "login": 1}, "a failed drawing asks no session")
	if got, want := c.drawn(t), []string{"home", "viewer", "login", "login"}; !slices.Equal(got, want) {
		t.Errorf("the drawings were of %v, want %v: a failed drawing is made once more", got, want)
	}
	rec := r.State.Fanouts["ui-design"]
	if rec == nil || !rec.Answered["login"] || rec.Done["login"] || rec.Why["login"] != "" || len(rec.Measured) != 0 || !rec.Done["home"] || !rec.Done["viewer"] {
		t.Fatalf("the fanout record = %+v, want the answer of login kept, not done and with no reason for a session, and the others done", rec)
	}
	// Another process reads the record from run.json.
	if s, err := run.LoadState(r.Dir); err != nil || s.Fanouts["ui-design"] == nil || !s.Fanouts["ui-design"].Answered["login"] {
		t.Fatalf("run.json, read again, does not say the answer of login is kept: %v", err)
	}

	// The browser works again: the resume draws login, and runs no session.
	c.fixture(t, "draw-login", []byte("ok\n"))
	spent := r.State.Usage.InTok
	advanceDone(t, r)
	sessionsOf(t, r, map[string]int{"home": 1, "viewer": 1, "login": 1}, "a resume after a failed drawing runs no session")
	if r.State.Usage.InTok != spent {
		t.Errorf("usage = %d, want %d: the resume spends nothing", r.State.Usage.InTok, spent)
	}
	if got, want := c.drawn(t), []string{"home", "viewer", "login", "login", "login"}; !slices.Equal(got, want) {
		t.Errorf("the drawings were of %v, want %v: the resume draws only the screen whose drawing failed", got, want)
	}
	if m := c.manifest(t, "ui-screen-login", 1); !m.Passed || m.Answer != r.State.Outputs["ui-screen-login"].SHA256 {
		t.Errorf("the manifest of login is %+v, want a pass of the answer that was kept", m)
	}
	if got, err := loadOutput[schema.UI](r, "ui-design"); err != nil || len(got.Screens) != 3 {
		t.Errorf("the output of ui-design = %+v, %v; want the three screens joined", got, err)
	}
}

// A resume does not draw what it kept. Here the process stopped after the drawing of home was kept and before the
// record said the screen was done: the resume reads the kept verdict, and runs no command and no session for home.
func TestAResumeDoesNotDrawWhatItKept(t *testing.T) {
	t.Parallel()
	c := newDrawnRun(t, drawnSetup{})
	c.fixture(t, "draw-login", []byte("fail\n"))
	r := c.r
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusFailed {
		t.Fatalf("Advance() = %+v, %v; want the run failed at the drawing of login", out, err)
	}
	rec := r.State.Fanouts["ui-design"]
	if rec == nil || !rec.Done["home"] {
		t.Fatalf("the fanout record = %+v, want home done", rec)
	}
	delete(rec.Done, "home")
	rec.Answered = map[string]bool{"home": true, "login": true}
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	c.fixture(t, "draw-login", []byte("ok\n"))
	advanceDone(t, r)
	sessionsOf(t, r, map[string]int{"home": 1, "viewer": 1, "login": 1}, "the resume runs no session")
	drawn := c.drawn(t)
	if times(drawn, "home") != 1 || times(drawn, "viewer") != 1 || times(drawn, "login") != 3 {
		t.Errorf("the drawings were of %v; want home and viewer drawn once, by the first process, and login three times", drawn)
	}
	if got, err := loadOutput[schema.UI](r, "ui-design"); err != nil || len(got.Screens) != 3 {
		t.Errorf("the output of ui-design = %+v, %v; want the three screens joined", got, err)
	}
}

// render: skip on the fanout switches the rendered check off: nothing is drawn, no sandbox of the drawing starts, the
// ledger says so once, and the static rules still hold.
func TestRenderSkipDrawsNothingAndStartsNoSandbox(t *testing.T) {
	t.Parallel()
	if !strings.Contains(fanoutNodes(), "    render: skip\n") {
		t.Fatal("the graph of the fanout tests does not set render: skip")
	}
	c := newDrawnRun(t, drawnSetup{nodes: fanoutNodes(), screens: withScript("viewer", scriptedBad(t, "viewer"), touching(t, "viewer"))})
	r := c.r
	advanceDone(t, r)
	sessionsOf(t, r, map[string]int{"home": 1, "viewer": 2, "login": 1}, "the static rules still refuse, and the marked answer is not drawn")
	if again := promptOf(t, r, "ui-screen-viewer-2"); !strings.Contains(again, "/screens/1/prototype: ") {
		t.Errorf("the static rules did not send the viewer back:\n%s", again)
	}
	if got := c.drawn(t); len(got) != 0 {
		t.Errorf("the command drew %v, and the fanout sets render: skip", got)
	}
	if got := c.renderSandboxes(); len(got) != 0 {
		t.Errorf("the sandboxes %v came up, and the fanout sets render: skip", got)
	}
	for _, dir := range []string{"renders", "render"} {
		if _, err := os.Stat(filepath.Join(r.Dir, dir)); !os.IsNotExist(err) {
			t.Errorf("the run folder holds %s (%v), and nothing was drawn", dir, err)
		}
	}
	if n := strings.Count(ledgerText(t, r), "the rendered check is off"); n != 1 {
		t.Errorf("the ledger says %d times that the rendered check is off, want once:\n%s", n, ledgerText(t, r))
	}
	if got, err := loadOutput[schema.UI](r, "ui-design"); err != nil || got.Screens[1].Prototype != touching(t, "viewer").Prototype {
		t.Errorf("the output of ui-design = %+v, %v; want the viewer's marked answer joined", got, err)
	}
}

// A UI realm that names no leaf.renders, on a fanout that does not set render: skip, stops the node before any screen
// session. The failure says why and names both ways out.
func TestARealmThatCannotDrawStopsTheFanoutBeforeAnySession(t *testing.T) {
	t.Parallel()
	c := newDrawnRun(t, drawnSetup{noRenders: true})
	r := c.r
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusFailed {
		t.Fatalf("Advance() = %+v, %v; want the run failed", out, err)
	}
	for _, want := range []string{"node ui-design: ", "the UI realm midgard-react names no leaf.renders in its pack.yaml", "leaf.renders", "render: skip"} {
		if !strings.Contains(out.Err.Error(), want) {
			t.Errorf("the run failed with %q, want it to say %q", out.Err, want)
		}
	}
	if strings.Contains(out.Err.Error(), "\n") {
		t.Errorf("the failure is not one line: %q", out.Err)
	}
	if text := ledgerText(t, r); strings.Contains(text, `"ygg.node.id":"ui-screen-`) {
		t.Errorf("a screen session started in a run that cannot draw:\n%s", text)
	}
	if got := c.renderSandboxes(); len(got) != 0 || len(c.drawn(t)) != 0 {
		t.Errorf("the sandboxes %v came up and %v was drawn", got, c.drawn(t))
	}
}

// A parallel fanout runs its sessions together and draws one screen at a time: one sandbox holds the pages of one
// screen. The race detector reads the record, the ledger and the kept folders while it does.
func TestAParallelFanoutDrawsOneScreenAtATime(t *testing.T) {
	t.Parallel()
	c := newDrawnRun(t, drawnSetup{nodes: drawnNodes("parallel: 1", "parallel: 3"), screens: withScript("viewer", touching(t, "viewer"), goodPart(t, "viewer"))})
	c.fixture(t, "slow", nil)
	r := c.r
	r.Setup.Agents["planner"] = newTogether(r.Setup.Agents["planner"], 3)
	advanceDone(t, r)
	sessionsOf(t, r, map[string]int{"home": 1, "viewer": 2, "login": 1}, "only the screen with a measured fault is asked again")
	b, err := os.ReadFile(filepath.Join(c.fix, "log"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 8 {
		t.Fatalf("the command wrote %d lines, want the start and the end of four drawings:\n%s", len(lines), b)
	}
	for i := 0; i < len(lines); i += 2 {
		s, ok := strings.CutPrefix(lines[i], "start ")
		if !ok || lines[i+1] != "end "+s {
			t.Fatalf("two screens were drawn at once:\n%s", b)
		}
	}
	if got := c.renderSandboxes(); !slices.Equal(got, []string{"render/ui-design/midgard-react"}) {
		t.Errorf("the sandboxes of the drawing are %v, want one", got)
	}
	if again := promptOf(t, r, "ui-screen-viewer-2"); !strings.Contains(again, touchReason("viewer")) {
		t.Errorf("the second prompt of the viewer lacks the measured fault:\n%s", again)
	}
}

// A record written before the measured check holds neither the answers that are kept nor what was measured: it loads,
// its done screens stay done, and the screen it lacks is asked and drawn.
func TestARecordWrittenBeforeTheMeasuredCheckStillRuns(t *testing.T) {
	t.Parallel()
	c := newDrawnRun(t, drawnSetup{screens: map[string][]schema.UIScreen{"viewer": {touching(t, "viewer"), goodPart(t, "viewer")}}})
	r := c.r
	outline, recipes, _ := joinParts()
	keepKept(t, r, "spec", schema.ContractSpec, json.RawMessage(strings.ReplaceAll(strings.Trim(uiSpec(t), "'"), "''", "'")))
	keepKept(t, r, "ui-outline", schema.ContractUIOutline, outline)
	keepKept(t, r, "ui-recipes", schema.ContractUIRecipes, recipes)
	keepKept(t, r, "ui-screen-home", schema.ContractUIScreen, goodPart(t, "home"))
	keepKept(t, r, "ui-screen-login", schema.ContractUIScreen, goodPart(t, "login"))
	r.State.Fanouts = map[string]*run.FanoutRecord{"ui-design": {Basis: r.State.Outputs["ui-outline"].SHA256 + "+" + r.State.Outputs["ui-recipes"].SHA256,
		Done: map[string]bool{"home": true, "login": true}}}
	r.State.Position = slices.IndexFunc(r.Nodes(), func(n schema.Node) bool { return n.ID == "ui-design" })
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	s, err := run.LoadState(r.Dir)
	if err != nil || s.Fanouts["ui-design"] == nil || s.Fanouts["ui-design"].Answered != nil || s.Fanouts["ui-design"].Measured != nil {
		t.Fatalf("run.json, read again, is %+v, %v; want the record as an earlier Odin wrote it", s.Fanouts["ui-design"], err)
	}
	advanceDone(t, r)
	if got, want := screenSessions(t, r), []string{"ui-screen-viewer", "ui-screen-viewer"}; !slices.Equal(got, want) {
		t.Errorf("screen sessions = %v, want %v: the screens that were done are not asked", got, want)
	}
	if got, want := c.drawn(t), []string{"viewer", "viewer"}; !slices.Equal(got, want) {
		t.Errorf("the drawings were of %v, want %v", got, want)
	}
	if again := promptOf(t, r, "ui-screen-viewer-2"); !strings.Contains(again, touchReason("viewer")) {
		t.Errorf("the second prompt of the viewer lacks the measured fault:\n%s", again)
	}
}
