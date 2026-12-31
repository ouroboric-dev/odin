package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/design"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
	"github.com/ouroboric-dev/odin/internal/uimeasure"
	"github.com/ouroboric-dev/odin/internal/uipage"
)

// The drawing of a screen's prototype pages (change ui-design-quality, the measured check): Odin writes the pages and
// its rules into a folder of the run, the UI realm's leaf.renders command draws them in a sandbox with no network,
// and Odin keeps the pictures and what the rules found.

const renderBrowser = "chromium 140.0.7339.16"

// renderNames are the names of the pictures of a screen and its states, in the order the delta gives them: the screen
// and each state at 390 then 1280 pixels in light mode, then the screen at 390 pixels in dark mode.
func renderNames(screen string, states ...string) []string {
	names := []string{screen + "._.light.390.png", screen + "._.light.1280.png"}
	for _, st := range states {
		names = append(names, screen+"."+st+".light.390.png", screen+"."+st+".light.1280.png")
	}
	return append(names, screen+"._.dark.390.png")
}

// pageOf is the page that the picture name shows.
func pageOf(name string) string {
	parts := strings.Split(name, ".")
	if parts[1] == "_" {
		return parts[0] + ".html"
	}
	return parts[0] + "." + parts[1] + ".html"
}

// measureOf is the measure.json a draw command writes for the draws names: each with its page as its target and the
// findings that found gives it, or none.
func measureOf(t *testing.T, names []string, found map[string][]uimeasure.Finding) []byte {
	t.Helper()
	type draw struct {
		Name     string              `json:"name"`
		Target   string              `json:"target"`
		Findings []uimeasure.Finding `json:"findings"`
	}
	doc := struct {
		Browser string `json:"browser"`
		Draws   []draw `json:"draws"`
	}{Browser: renderBrowser}
	for _, name := range names {
		fs := found[name]
		if fs == nil {
			fs = []uimeasure.Finding{}
		}
		doc.Draws = append(doc.Draws, draw{name, pageOf(name), fs})
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// renderSetup says what a renderRun lacks: its sandbox, the web realm's leaf.renders, or the web realm's stack. design,
// when set, changes a copy of the design fixture before the run reads it.
type renderSetup struct {
	noSandbox, noRenders, noStack bool
	design                        func(t *testing.T, dir string)
}

// renderRun is a run whose web realm names a draw command, with the pages of stateUI to draw: the screen home, and
// the screen viewer with its state expired. The command is a shell script that stands for the realm's: for each
// name of the two screens it copies a picture of the fixtures folder to the folder of the sandbox's pictures, made a
// folder of the host, and it copies the measure.json of the screen it was asked for. A test changes what a draw
// leaves by changing the fixtures: <name> is the picture of that name, skip-<name> leaves it out, measure-<screen>.json
// is the result, and extra.sh is run last.
type renderRun struct {
	r       *run.Run
	sandbox *sandboxfake.Sandbox
	fix     string // the host's folder of the command's fixtures
	out     string // the host's folder for /tmp/ygg-render
	leaves  *schema.Leaves
	in      *design.Input
	files   []uipage.File
}

func newRenderRun(t *testing.T, o renderSetup) *renderRun {
	t.Helper()
	dir, _ := designFixture(t)
	if o.design != nil {
		changed := t.TempDir()
		if err := os.CopyFS(changed, os.DirFS(dir)); err != nil {
			t.Fatal(err)
		}
		o.design(t, changed)
		dir = changed
	}
	c := &renderRun{fix: t.TempDir(), out: t.TempDir()}
	names := append(renderNames("home"), renderNames("viewer", "expired")...)
	fix := c.fix
	script := `set -e; echo draw >> ` + fix + `/count; test -f rules.js; test -f pages/home.html; test -f pages/viewer.expired.html; test -f pages/tokens.css; ` +
		`mkdir -p "$YGG_RENDER_OUT"; for n in ` + strings.Join(names, " ") + `; do if test -f ` + fix + `/skip-$n; then continue; fi; ` +
		`if test -f ` + fix + `/$n; then cp ` + fix + `/$n "$YGG_RENDER_OUT/$n"; else cp ` + fix + `/picture.png "$YGG_RENDER_OUT/$n"; fi; done; ` +
		`case "$YGG_RENDER" in *viewer._.light*) s=viewer;; *) s=home;; esac; cp ` + fix + `/measure-$s.json "$YGG_RENDER_OUT/measure.json"; ` +
		`if test -f ` + fix + `/extra.sh; then . ` + fix + `/extra.sh; fi`
	c.fixture(t, "picture.png", pictureOf(t, 8, 8))
	c.fixture(t, "measure-home.json", measureOf(t, renderNames("home"), nil))
	c.fixture(t, "measure-viewer.json", measureOf(t, renderNames("viewer", "expired"), nil))

	realms := uiRealms(true)
	realms[0].files["u.md"] = "Design the interface.\n"
	realms[0].pack = strings.Replace(realms[0].pack, "checks:\n  unit:", "checks:\n  render: [sh, -c, '"+script+"']\n  unit:", 1)
	if !o.noRenders {
		realms[0].pack = strings.Replace(realms[0].pack, "checks: [unit]\n", "checks: [unit]\n  renders: render\n", 1)
	}
	for i := range realms {
		if i == 0 && o.noStack {
			continue
		}
		realms[i].pack += sandboxLeaves[strings.Index(sandboxLeaves, "sandbox:\n"):]
	}
	setup := realmsSetup{nodes: fanoutNodes(), script: "steps: {}\n", realms: realms, design: dir}
	if !o.noSandbox {
		c.sandbox = &sandboxfake.Sandbox{Dirs: map[string]string{RendersDir: c.out}}
		setup.sandbox = c.sandbox
	}
	c.r = startRealms(t, setup)
	c.in = c.r.Setup.Design
	c.leaves = &schema.Leaves{Leaves: map[string]schema.LeafSpec{
		"repos/api": {Realm: "helheim-go", RealmVersion: "0.2.0", Description: "The API."},
		"repos/web": {Realm: "midgard-react", RealmVersion: "0.1.0", Description: "The web app.", Consumes: []string{"repos/api"}},
	}}
	var err error
	if c.files, err = uipage.Files(stateUI(), c.in); err != nil {
		t.Fatal(err)
	}
	return c
}

// fixture writes a file of the command's fixtures.
func (c *renderRun) fixture(t *testing.T, name string, data []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(c.fix, name), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// renderer is the run's renderer of the fanout ui-design.
func (c *renderRun) renderer(t *testing.T) *renderer {
	t.Helper()
	d, err := newRenderer(c.r, "ui-design", c.leaves)
	if err != nil {
		t.Fatalf("newRenderer() = %v", err)
	}
	return d
}

// request asks for the pictures of a screen of stateUI, as attempt 1 of its session.
func (c *renderRun) request(screen string, states ...string) renderRequest {
	sum := sha256.Sum256([]byte("the answer for " + screen))
	return renderRequest{Key: "ui-screen-" + screen, Attempt: 1, Screen: screen, States: states, Answer: hex.EncodeToString(sum[:]), Files: c.files}
}

// draws is how many times the command ran.
func (c *renderRun) draws(t *testing.T) int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(c.fix, "count"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return strings.Count(string(b), "\n")
}

func (c *renderRun) kept(key string, attempt int) string {
	return filepath.Join(c.r.Dir, "renders", key, fmt.Sprint(attempt))
}

// keptManifest is the manifest of a kept render as its file holds it. The test reads it with its own names: a field
// the file has and this does not is an error.
type keptManifest struct {
	Node    string   `json:"node"`
	Screen  string   `json:"screen"`
	States  []string `json:"states"`
	Shell   string   `json:"shell"`
	Session string   `json:"session"`
	Attempt int      `json:"attempt"`
	Answer  string   `json:"answer_sha256"`
	Basis   string   `json:"basis"`
	Realm   struct {
		Name    string `json:"name"`
		Version string `json:"version"`
		SHA256  string `json:"sha256"`
		Stack   string `json:"stack"`
	} `json:"realm"`
	Rules   string         `json:"rules_sha256"`
	Config  map[string]any `json:"config"`
	Browser string         `json:"browser"`
	Pages   []struct {
		Path   string `json:"path"`
		SHA256 string `json:"sha256"`
	} `json:"pages"`
	Passed  bool     `json:"passed"`
	Reasons []string `json:"reasons"`
	Faults  []struct {
		Screen  string             `json:"screen"`
		State   string             `json:"state"`
		Shell   string             `json:"shell"`
		Rule    string             `json:"rule"`
		Key     string             `json:"key"`
		Element string             `json:"element"`
		What    string             `json:"what"`
		Widths  []int              `json:"widths"`
		Values  map[string]float64 `json:"values"`
		Place   string             `json:"place"`
	} `json:"faults"`
	Files []struct {
		Name   string `json:"name"`
		SHA256 string `json:"sha256"`
		Bytes  int    `json:"bytes"`
		Width  int    `json:"width"`
		Height int    `json:"height"`
	} `json:"files"`
}

func (c *renderRun) manifest(t *testing.T, key string, attempt int) keptManifest {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(c.kept(key, attempt), "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m keptManifest
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		t.Fatalf("manifest.json: %v\n%s", err, raw)
	}
	return m
}

func hashOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// wantConfig is the config of the rendered rules for the design fixture: Gungnir's numbers, the line limit of the
// fixture's stylesheet and the target height of its tokens.
var wantConfig = map[string]any{"side": 12.0, "pressables": 8.0, "link_height": 24.0, "blocks": 4.0, "line_chars": 65.0, "target": 44.0, "static": false}

// A clean screen is drawn once, in the render sandbox, and kept: the pictures by the names Odin built, and a
// manifest that says what was drawn, of what, with what, and that it passed.
func TestACleanScreenIsDrawnKeptAndPasses(t *testing.T) {
	t.Parallel()
	c := newRenderRun(t, renderSetup{})
	ctx := context.Background()
	d := c.renderer(t)
	req := c.request("viewer", "expired")
	res, err := renderScreen(ctx, c.r, d, req)
	if err != nil {
		t.Fatalf("renderScreen() = %v\n%s", err, ledgerText(t, c.r))
	}
	if !res.Passed || len(res.Faults) != 0 || len(res.Reasons) != 0 || res.Manifest == nil {
		t.Fatalf("the result is %+v, want a pass with no fault and its manifest", res)
	}
	if c.draws(t) != 1 {
		t.Errorf("the command ran %d times, want 1", c.draws(t))
	}

	// The sandbox is the render sandbox: the web realm's stack, the run's render folder, and no way out.
	if len(c.sandbox.Ups) != 1 {
		t.Fatalf("%d sandboxes came up, want 1", len(c.sandbox.Ups))
	}
	up := c.sandbox.Ups[0]
	folder := filepath.Join(c.r.Dir, "render", "ui-design")
	if up.Name != "render/ui-design/midgard-react" || !up.Scratch || !strings.Contains(up.Stack, "golang:1.26.7") || up.Leaf != folder ||
		len(up.Egress) != 0 || len(up.Services) != 0 || len(up.Gateways) != 0 || up.GitDir != "" {
		t.Errorf("the sandbox of the drawing is %+v", up)
	}
	// The folder holds what Odin wrote: the pages with what they load, and the rules.
	if got := listing(t, folder); !slices.Equal(got, []string{"pages", "rules.js"}) {
		t.Errorf("the render folder holds %v, want pages and rules.js", got)
	}
	if b, err := os.ReadFile(filepath.Join(folder, "rules.js")); err != nil || !bytes.Equal(b, uimeasure.Rules()) {
		t.Errorf("rules.js is not Odin's rules (%v)", err)
	}
	for _, f := range c.files {
		if b, err := os.ReadFile(filepath.Join(folder, "pages", filepath.FromSlash(f.Path))); err != nil || !bytes.Equal(b, f.Data) {
			t.Errorf("pages/%s is not the file given (%v)", f.Path, err)
		}
	}

	// The kept folder holds exactly the five pictures and the manifest.
	names := renderNames("viewer", "expired")
	kept := c.kept("ui-screen-viewer", 1)
	want := append(slices.Clone(names), "manifest.json")
	slices.Sort(want)
	if got := listing(t, kept); !slices.Equal(got, want) {
		t.Errorf("the kept folder holds %v, want exactly %v", got, want)
	}
	m := c.manifest(t, "ui-screen-viewer", 1)
	if m.Node != "ui-design" || m.Screen != "viewer" || !slices.Equal(m.States, []string{"expired"}) || m.Session != "ui-screen-viewer" || m.Attempt != 1 {
		t.Errorf("the manifest is of %s, %s %v, %s, attempt %d", m.Node, m.Screen, m.States, m.Session, m.Attempt)
	}
	if m.Answer != req.Answer || m.Basis != c.in.SHA256 || m.Rules != uimeasure.RulesHash() || m.Browser != renderBrowser {
		t.Errorf("the manifest has answer %q, basis %q, rules %q, browser %q", m.Answer, m.Basis, m.Rules, m.Browser)
	}
	web := c.r.Setup.Realms.Realms["midgard-react"]
	if web == nil {
		t.Fatal("the run holds no web realm to compare with")
	}
	if m.Realm.Name != "midgard-react" || m.Realm.Version != "0.1.0" || m.Realm.SHA256 != web.Hash || len(m.Realm.SHA256) != 64 || m.Realm.Stack != up.Stack {
		t.Errorf("the manifest's realm is %+v, want midgard-react 0.1.0 with the hash %s and the stack %s", m.Realm, web.Hash, up.Stack)
	}
	if !reflect.DeepEqual(m.Config, wantConfig) {
		t.Errorf("the manifest's config is %v, want %v", m.Config, wantConfig)
	}
	if !m.Passed || m.Reasons == nil || len(m.Reasons) != 0 || m.Faults == nil || len(m.Faults) != 0 {
		t.Errorf("the manifest says passed %t, reasons %v, faults %v; want a pass with two empty lists", m.Passed, m.Reasons, m.Faults)
	}
	if len(m.Pages) != len(c.files) {
		t.Fatalf("the manifest lists %d files of the pages, want %d", len(m.Pages), len(c.files))
	}
	for i, f := range c.files {
		if m.Pages[i].Path != f.Path || m.Pages[i].SHA256 != hashOf(f.Data) {
			t.Errorf("page %d is %+v, want %s with its hash", i, m.Pages[i], f.Path)
		}
	}
	good := pictureOf(t, 8, 8)
	if len(m.Files) != len(names) {
		t.Fatalf("the manifest lists %d pictures, want %d", len(m.Files), len(names))
	}
	for i, f := range m.Files {
		if f.Name != names[i] || f.SHA256 != hashOf(good) || f.Bytes != len(good) || f.Width != 8 || f.Height != 8 {
			t.Errorf("picture %d is %+v, want %s with the hash of the picture", i, f, names[i])
		}
	}
	if !strings.Contains(ledgerText(t, c.r), "render: kept 5 pictures, passed") || !strings.Contains(ledgerText(t, c.r), "renders/ui-screen-viewer/1/manifest.json") {
		t.Errorf("the ledger does not log the drawing:\n%s", ledgerText(t, c.r))
	}
}

// A screen with a fault is kept too, as refused, with its reasons. The faults are split by where they are: the
// caller sends a session only those that are not of the shell alone.
func TestAScreenWithAFaultIsKeptAsRefusedWithItsReasons(t *testing.T) {
	t.Parallel()
	c := newRenderRun(t, renderSetup{})
	names := renderNames("viewer", "expired")
	low := func(v float64) uimeasure.Finding {
		return uimeasure.Finding{Rule: uimeasure.RuleLowLink, Key: "low-link body1/main1/div0/a0", Element: `<a.ds-link> "Back"`, What: fmt.Sprintf(`<a.ds-link> "Back" stands alone and is %vpx high (needs 24)`, v), Value: v}
	}
	nav := uimeasure.Finding{Rule: uimeasure.RulePressablesTooNear, Key: "pressables-too-near body1/header0/a0 body1/header0/a1", Element: `<a> "Home" and <a> "Photos"`,
		What: `<a> "Home" and <a> "Photos" are 2px apart (needs 8)`, Value: 2}
	c.fixture(t, "measure-viewer.json", measureOf(t, names, map[string][]uimeasure.Finding{
		"viewer._.light.390.png":  {low(18), nav},
		"viewer._.light.1280.png": {low(19)},
		"viewer._.dark.390.png":   {low(18)}, // a dark draw is for the picture: its findings are not read
	}))
	res, err := renderScreen(context.Background(), c.r, c.renderer(t), c.request("viewer", "expired"))
	if err != nil {
		t.Fatalf("renderScreen() = %v", err)
	}
	wantReasons := []string{
		`The screen viewer at 390 px, pressables-too-near: <a> "Home" and <a> "Photos" are 2px apart (needs 8)`,
		`The screen viewer at 390 and 1280 px, low-link: <a.ds-link> "Back" stands alone and is 18px high (needs 24)`,
	}
	if res.Passed || len(res.Faults) != 2 || !slices.Equal(res.Reasons, wantReasons) {
		t.Fatalf("the result is passed %t, %d faults, reasons %q; want refused with %q", res.Passed, len(res.Faults), res.Reasons, wantReasons)
	}
	if !slices.Equal(res.Reasons, uimeasure.Reasons(res.Faults)) {
		t.Errorf("the reasons are not those of the faults: %q", res.Reasons)
	}
	screen, shell := res.ofScreen(), res.ofShell()
	if len(screen) != 1 || screen[0].Rule != uimeasure.RuleLowLink || screen[0].Place != uimeasure.InMain || !slices.Equal(screen[0].Widths, []int{390, 1280}) {
		t.Errorf("the faults of the screen are %+v, want the low link of main at both widths", screen)
	}
	if len(shell) != 1 || shell[0].Rule != uimeasure.RulePressablesTooNear || shell[0].Place != uimeasure.InShell {
		t.Errorf("the faults of the shell are %+v, want the two links of the header", shell)
	}

	// It is kept, with the pictures, as a refused attempt.
	m := c.manifest(t, "ui-screen-viewer", 1)
	if m.Passed || !slices.Equal(m.Reasons, wantReasons) || len(m.Faults) != 2 || len(m.Files) != 5 {
		t.Fatalf("the manifest says passed %t, reasons %q, %d faults, %d pictures", m.Passed, m.Reasons, len(m.Faults), len(m.Files))
	}
	if f := m.Faults[0]; f.Rule != "pressables-too-near" || f.Place != "shell" || f.Screen != "viewer" || f.State != "" || !slices.Equal(f.Widths, []int{390}) || f.Values["390"] != 2 {
		t.Errorf("the manifest's first fault is %+v", f)
	}
	if f := m.Faults[1]; f.Rule != "low-link" || f.Place != "main" || f.Key != "low-link body1/main1/div0/a0" || !slices.Equal(f.Widths, []int{390, 1280}) || f.Values["1280"] != 19 {
		t.Errorf("the manifest's second fault is %+v", f)
	}
	if !strings.Contains(ledgerText(t, c.r), "render: kept 5 pictures, 2 faults") {
		t.Errorf("the ledger does not log the refused drawing:\n%s", ledgerText(t, c.r))
	}

	// Read back, it is the same verdict, with the faults as they were.
	kept, err := keptRender(c.r, c.renderer(t), c.request("viewer", "expired"))
	if err != nil {
		t.Fatalf("keptRender() = %v", err)
	}
	if kept.Passed || !slices.Equal(kept.Reasons, wantReasons) || !reflect.DeepEqual(kept.Faults, res.Faults) {
		t.Errorf("the kept verdict is %+v, want the one that was kept: %+v", kept, res)
	}
}

// lastRenderEnv is the environment of the last command that was given a job.
func (c *renderRun) lastRenderEnv(t *testing.T) map[string]string {
	t.Helper()
	for _, e := range slices.Backward(c.sandbox.Execs) {
		if _, ok := e.Env[RenderEnv]; ok && len(e.Argv) == 3 && e.Argv[0] == "sh" {
			return e.Env
		}
	}
	t.Fatalf("no command ran with %s", RenderEnv)
	return nil
}

// jobDraw is a draw of the job, as the realm's command reads it.
type jobDraw struct {
	Page    string `json:"page"`
	Name    string `json:"name"`
	Width   int    `json:"width"`
	Mode    string `json:"mode"`
	Measure bool   `json:"measure"`
}

// jobOf decodes a job with the names of the protocol: a field it does not know is an error.
func jobOf(t *testing.T, env map[string]string) (pages, rules string, config map[string]any, draws []jobDraw) {
	t.Helper()
	var job struct {
		Pages  string         `json:"pages"`
		Rules  string         `json:"rules"`
		Config map[string]any `json:"config"`
		Draws  []jobDraw      `json:"draws"`
	}
	dec := json.NewDecoder(strings.NewReader(env[RenderEnv]))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&job); err != nil {
		t.Fatalf("%s is not the job of the protocol: %v\n%s", RenderEnv, err, env[RenderEnv])
	}
	return job.Pages, job.Rules, job.Config, job.Draws
}

// The command is given the job in YGG_RENDER and the folder to write to in YGG_RENDER_OUT: exactly the draws Odin
// planned, in the order of the pictures, and the config of the rules from Gungnir's numbers and the design input.
func TestTheJobHoldsExactlyThePlannedDrawsAndTheConfigOfTheDesignInput(t *testing.T) {
	t.Parallel()
	c := newRenderRun(t, renderSetup{})
	if _, err := renderScreen(context.Background(), c.r, c.renderer(t), c.request("viewer", "expired")); err != nil {
		t.Fatalf("renderScreen() = %v", err)
	}
	env := c.lastRenderEnv(t)
	if env[RenderOutEnv] != "/tmp/ygg-render" || RendersDir != "/tmp/ygg-render" || RenderEnv != "YGG_RENDER" || RenderOutEnv != "YGG_RENDER_OUT" {
		t.Errorf("%s = %q, want /tmp/ygg-render", RenderOutEnv, env[RenderOutEnv])
	}
	pages, rules, config, draws := jobOf(t, env)
	if pages != "pages" || rules != "rules.js" {
		t.Errorf("the job names the pages %q and the rules %q, want pages and rules.js", pages, rules)
	}
	if !reflect.DeepEqual(config, wantConfig) {
		t.Errorf("the job's config is %v, want %v", config, wantConfig)
	}
	want := []jobDraw{
		{"viewer.html", "viewer._.light.390.png", 390, "light", true},
		{"viewer.html", "viewer._.light.1280.png", 1280, "light", true},
		{"viewer.expired.html", "viewer.expired.light.390.png", 390, "light", true},
		{"viewer.expired.html", "viewer.expired.light.1280.png", 1280, "light", true},
		{"viewer.html", "viewer._.dark.390.png", 390, "dark", false},
	}
	if !slices.Equal(draws, want) {
		t.Errorf("the job's draws are\n%+v\nwant exactly\n%+v", draws, want)
	}
}

// A stylesheet with no character limit of a line switches that one rule off: the config holds no limit, and the
// ledger says so. The other rules stay.
func TestADesignInputWithNoLineLimitSwitchesTheLineRuleOff(t *testing.T) {
	t.Parallel()
	c := newRenderRun(t, renderSetup{design: func(t *testing.T, dir string) {
		p := filepath.Join(dir, "reference", "components.css")
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), "{ max-width: 65ch; }") {
			t.Fatal("the fixture's stylesheet has no line limit to take away")
		}
		if err := os.WriteFile(p, []byte(strings.Replace(string(b), "{ max-width: 65ch; }", "{ }", 1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}})
	if _, err := renderScreen(context.Background(), c.r, c.renderer(t), c.request("home")); err != nil {
		t.Fatalf("renderScreen() = %v", err)
	}
	_, _, config, _ := jobOf(t, c.lastRenderEnv(t))
	want := map[string]any{"side": 12.0, "pressables": 8.0, "link_height": 24.0, "blocks": 4.0, "target": 44.0, "static": false}
	if !reflect.DeepEqual(config, want) {
		t.Errorf("the job's config is %v, want %v, with no line limit", config, want)
	}
	if !strings.Contains(ledgerText(t, c.r), "no character limit") {
		t.Errorf("the ledger does not say that the line rule is off:\n%s", ledgerText(t, c.r))
	}
}

// A drawing that fails is not a fault of the screen: Odin draws once more, and a second failure is an error of its
// own type, which names the screen and the log. Nothing is kept, and nothing is turned into reasons for a session.
func TestAFailedDrawingIsDrawnOnceMoreAndThenFails(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write := func(name string, b []byte) []byte {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
		return b
	}
	names := renderNames("viewer", "expired")
	unknownRule := measureOf(t, names, map[string][]uimeasure.Finding{names[0]: {{Rule: "too-many-words", Key: "too-many-words body1/main1/p0", Element: "<p>", What: "too long"}}})
	otherDraw := measureOf(t, append(slices.Clone(names), "home._.light.390.png"), nil)
	otherTarget := bytes.Replace(measureOf(t, names, nil), []byte(`"target":"viewer.expired.html"`), []byte(`"target":"home.html"`), 1)
	cases := []struct {
		name    string
		fixture string // the fixture a file replaces, or "" for none
		data    []byte
		extra   string // the lines of extra.sh; FIXTURES is the fixtures folder
		want    string
	}{
		{"the command exits non-zero", "", nil, "echo drawing home; echo render: no browser at /opt/chromium >&2; echo done; exit 3", "exit status 3: render: no browser at /opt/chromium"},
		{"the command says the job was not as promised", "", nil, "echo render: the job names no draw >&2; exit 2", "exit status 2: render: the job names no draw"},
		{"a draw fails", "", nil, "echo render: the page viewer.html did not settle >&2; exit 1", "exit status 1: render: the page viewer.html did not settle"},
		{"a picture is missing", "skip-viewer.expired.light.1280.png", []byte{}, "", "viewer.expired.light.1280.png is missing"},
		{"a picture is a link", "linked.png", pictureOf(t, 8, 8), `ln -sf FIXTURES/linked.png "$YGG_RENDER_OUT/viewer._.dark.390.png"`, "is a link"},
		{"a picture is not a PNG", "viewer._.light.390.png", write("text.png", []byte("not a picture, only words, and more words to be long enough")), "", "is not a PNG"},
		{"a picture is too wide", "viewer._.light.1280.png", write("wide.png", pictureOf(t, 1281, 10)), "", "viewer._.light.1280.png is 1281 pixels wide"},
		{"a picture is too high", "viewer._.light.390.png", write("high.png", pictureOf(t, 10, 1633)), "", "1633 pixels high"},
		{"a picture is over 2 MiB", "viewer._.dark.390.png", write("big.png", append(pictureOf(t, 8, 8), make([]byte, 2<<20)...)), "", "limit"},
		{"measure.json is missing", "", nil, `mv "$YGG_RENDER_OUT/measure.json" "$YGG_RENDER_OUT/measure.old"`, "measure.json is missing"},
		{"measure.json is no JSON", "measure-viewer.json", []byte("the browser stopped\n"), "", "measure.json"},
		{"measure.json names a rule that is no rendered rule", "measure-viewer.json", unknownRule, "", "no rendered rule"},
		{"measure.json holds a draw nobody asked for", "measure-viewer.json", otherDraw, "", "was not asked for"},
		{"measure.json lacks a draw", "measure-viewer.json", measureOf(t, names[:4], nil), "", "holds no draw viewer._.dark.390.png"},
		{"measure.json says a draw is of another page", "measure-viewer.json", otherTarget, "", "home.html"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := newRenderRun(t, renderSetup{})
			if tc.fixture != "" {
				c.fixture(t, tc.fixture, tc.data)
			}
			if tc.extra != "" {
				c.fixture(t, "extra.sh", []byte(strings.ReplaceAll(tc.extra, "FIXTURES", c.fix)+"\n"))
			}
			res, err := renderScreen(context.Background(), c.r, c.renderer(t), c.request("viewer", "expired"))
			var failed *drawFailed
			if !errors.As(err, &failed) {
				t.Fatalf("renderScreen() = %+v, %v; want the error of a failed drawing", res, err)
			}
			if res != nil {
				t.Errorf("a failed drawing gave the verdict %+v: it is never a reason for a session", res)
			}
			if !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "the screen viewer") {
				t.Errorf("the error is %q, want it to name the screen viewer and say %q", err, tc.want)
			}
			if failed.Screen != "viewer" || failed.Log != "logs/ui-screen-viewer-1-render-2.log" || !strings.Contains(err.Error(), failed.Log) {
				t.Errorf("the error names the screen %q and the log %q: %v", failed.Screen, failed.Log, err)
			}
			for _, log := range []string{"logs/ui-screen-viewer-1-render-1.log", failed.Log} {
				if _, err := os.Stat(filepath.Join(c.r.Dir, filepath.FromSlash(log))); err != nil {
					t.Errorf("the log of a drawing is not kept: %v", err)
				}
			}
			if c.draws(t) != 2 {
				t.Errorf("the command ran %d times, want 2: once, and once more", c.draws(t))
			}
			if _, err := os.Lstat(c.kept("ui-screen-viewer", 1)); err == nil {
				t.Errorf("a failed drawing was kept: %v", listing(t, c.kept("ui-screen-viewer", 1)))
			}
			if _, err := keptRender(c.r, c.renderer(t), c.request("viewer", "expired")); err == nil {
				t.Error("a failed drawing reads back as a kept verdict")
			}
			if text := ledgerText(t, c.r); !strings.Contains(text, "render: the drawing failed, and is drawn once more") || !strings.Contains(text, "render: the drawing failed twice") {
				t.Errorf("the ledger does not log the two failures:\n%s", text)
			}
		})
	}
}

// The second drawing may succeed: then the screen has its verdict, and the first failure is only a line of the ledger.
func TestADrawingThatFailsOnceAndThenSucceedsIsKept(t *testing.T) {
	t.Parallel()
	c := newRenderRun(t, renderSetup{})
	// The first run of the command fails; it leaves a mark, and the next run finds it.
	c.fixture(t, "extra.sh", []byte("if ! test -f "+c.fix+"/failed; then : > "+c.fix+"/failed; exit 3; fi\n"))
	res, err := renderScreen(context.Background(), c.r, c.renderer(t), c.request("home"))
	if err != nil || !res.Passed {
		t.Fatalf("renderScreen() = %+v, %v; want a pass on the second drawing", res, err)
	}
	if c.draws(t) != 2 {
		t.Errorf("the command ran %d times, want 2", c.draws(t))
	}
	if m := c.manifest(t, "ui-screen-home", 1); !m.Passed || len(m.Files) != 3 {
		t.Errorf("the manifest says passed %t with %d pictures", m.Passed, len(m.Files))
	}
	if text := ledgerText(t, c.r); !strings.Contains(text, "render: the drawing failed, and is drawn once more") || strings.Contains(text, "failed twice") {
		t.Errorf("the ledger does not log one failure:\n%s", text)
	}
}

// A resume reads what was kept: the same verdict, and no command runs.
func TestAResumeReadsWhatWasKeptAndRunsNoCommand(t *testing.T) {
	t.Parallel()
	c := newRenderRun(t, renderSetup{})
	ctx := context.Background()
	names := renderNames("viewer", "expired")
	c.fixture(t, "measure-viewer.json", measureOf(t, names, map[string][]uimeasure.Finding{
		names[2]: {{Rule: uimeasure.RuleLongLine, Key: "long-line body1/main1/p0", Element: `<p> "This link has"`, What: `<p> "This link has" has a line of 80 characters (limit 65)`, Value: 80}},
	}))
	first, err := renderScreen(ctx, c.r, c.renderer(t), c.request("viewer", "expired"))
	if err != nil || first.Passed {
		t.Fatalf("renderScreen() = %+v, %v; want a refused screen", first, err)
	}
	ran := c.sandbox.ExecCount()
	// A resume builds its renderer again, from the same realm and the same design input.
	again, err := renderScreen(ctx, c.r, c.renderer(t), c.request("viewer", "expired"))
	if err != nil {
		t.Fatalf("the second renderScreen() = %v", err)
	}
	if c.draws(t) != 1 || c.sandbox.ExecCount() != ran {
		t.Errorf("the resume ran the command again: %d drawings, %d commands after %d", c.draws(t), c.sandbox.ExecCount(), ran)
	}
	if again.Passed || !slices.Equal(again.Reasons, first.Reasons) || !reflect.DeepEqual(again.Faults, first.Faults) || !reflect.DeepEqual(again.Manifest, first.Manifest) {
		t.Errorf("the kept verdict is %+v, want the first: %+v", again, first)
	}
	want := []string{`The state expired of the screen viewer at 390 px, long-line: <p> "This link has" has a line of 80 characters (limit 65)`}
	if !slices.Equal(again.Reasons, want) {
		t.Errorf("the kept reasons are %q, want %q", again.Reasons, want)
	}
}

// What was kept stands only for what it was drawn from and with. A picture that changed, a file the manifest does not
// name, another answer, another page, other rules or another config: each is drawn again, and kept anew.
func TestAKeptRenderThatNoLongerHoldsIsDrawnAgain(t *testing.T) {
	t.Parallel()
	rewrite := func(t *testing.T, c *renderRun, old, new string) {
		t.Helper()
		p := filepath.Join(c.kept("ui-screen-viewer", 1), "manifest.json")
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), old) {
			t.Fatalf("the manifest does not hold %q:\n%s", old, b)
		}
		if err := os.WriteFile(p, []byte(strings.Replace(string(b), old, new, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name   string
		change func(t *testing.T, c *renderRun, req *renderRequest)
		want   string // what keptRender says
	}{
		{"a picture changed", func(t *testing.T, c *renderRun, _ *renderRequest) {
			if err := os.WriteFile(filepath.Join(c.kept("ui-screen-viewer", 1), "viewer._.dark.390.png"), pictureOf(t, 9, 9), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "viewer._.dark.390.png"},
		{"a picture is gone", func(t *testing.T, c *renderRun, _ *renderRequest) {
			if err := os.Remove(filepath.Join(c.kept("ui-screen-viewer", 1), "viewer.expired.light.390.png")); err != nil {
				t.Fatal(err)
			}
		}, "viewer.expired.light.390.png"},
		{"a file nobody kept is in the folder", func(t *testing.T, c *renderRun, _ *renderRequest) {
			if err := os.WriteFile(filepath.Join(c.kept("ui-screen-viewer", 1), "stale.png"), pictureOf(t, 8, 8), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "does not name"},
		{"the answer changed", func(_ *testing.T, _ *renderRun, req *renderRequest) { req.Answer = strings.Repeat("0", 64) }, "answer"},
		{"a page changed", func(_ *testing.T, _ *renderRun, req *renderRequest) {
			req.Files = slices.Clone(req.Files)
			i := slices.IndexFunc(req.Files, func(f uipage.File) bool { return f.Path == "viewer.html" })
			req.Files[i].Data = append(slices.Clone(req.Files[i].Data), "<!-- another shell -->\n"...)
		}, "pages"},
		{"the rules changed", func(t *testing.T, c *renderRun, _ *renderRequest) {
			rewrite(t, c, uimeasure.RulesHash(), strings.Repeat("0", 64))
		}, "rules"},
		{"the config changed", func(t *testing.T, c *renderRun, _ *renderRequest) { rewrite(t, c, `"side": 12`, `"side": 16`) }, "config"},
		{"the design input changed", func(t *testing.T, c *renderRun, _ *renderRequest) {
			rewrite(t, c, c.in.SHA256, strings.Repeat("0", 64))
		}, "design input"},
		{"the realm changed", func(t *testing.T, c *renderRun, _ *renderRequest) {
			rewrite(t, c, c.r.Setup.Realms.Realms["midgard-react"].Hash, strings.Repeat("0", 64))
		}, "realm"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := newRenderRun(t, renderSetup{})
			ctx := context.Background()
			d := c.renderer(t)
			req := c.request("viewer", "expired")
			if _, err := renderScreen(ctx, c.r, d, req); err != nil {
				t.Fatalf("renderScreen() = %v", err)
			}
			if _, err := keptRender(c.r, d, req); err != nil {
				t.Fatalf("keptRender() = %v, before anything changed", err)
			}
			tc.change(t, c, &req)
			if _, err := keptRender(c.r, d, req); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("keptRender() = %v, want a refusal that says %q", err, tc.want)
			}
			res, err := renderScreen(ctx, c.r, d, req)
			if err != nil || !res.Passed {
				t.Fatalf("the second renderScreen() = %+v, %v", res, err)
			}
			if c.draws(t) != 2 {
				t.Errorf("the command ran %d times, want 2: what was kept no longer holds", c.draws(t))
			}
			// What is kept now is whole again, and of the request.
			want := append(renderNames("viewer", "expired"), "manifest.json")
			slices.Sort(want)
			if got := listing(t, c.kept("ui-screen-viewer", 1)); !slices.Equal(got, want) {
				t.Errorf("the kept folder holds %v, want exactly %v", got, want)
			}
			if _, err := keptRender(c.r, d, req); err != nil {
				t.Errorf("keptRender() = %v, after the second drawing", err)
			}
		})
	}
}

// Odin takes the files it asked for by their names, and never asks the sandbox what its folder holds: a file the
// command left beside them is never taken. The render folder is the sandbox's to write, so it is emptied before each
// drawing, and what a command planted there does not reach the next one.
func TestAFileNobodyAskedForIsNeverTaken(t *testing.T) {
	t.Parallel()
	c := newRenderRun(t, renderSetup{})
	ctx := context.Background()
	// The command leaves files nobody asked for beside the pictures, and plants what it can in its own folder: a file,
	// a folder, and a link to a folder of the host in the place of pages/.
	outside := filepath.Join(c.fix, "outside")
	if err := os.Mkdir(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	c.fixture(t, "extra.sh", []byte(`cp `+c.fix+`/picture.png "$YGG_RENDER_OUT/stale.png"; cp `+c.fix+`/picture.png "$YGG_RENDER_OUT/home._.light.820.png"; echo hi > "$YGG_RENDER_OUT/notes.txt"; `+
		`echo planted > planted.txt; mkdir -p cache/deep; echo x > cache/deep/file; mv pages pages.old; ln -s `+outside+` pages`+"\n"))
	d := c.renderer(t)
	if _, err := renderScreen(ctx, c.r, d, c.request("home")); err != nil {
		t.Fatalf("renderScreen() = %v", err)
	}
	want := append(renderNames("home"), "manifest.json")
	slices.Sort(want)
	if got := listing(t, c.kept("ui-screen-home", 1)); !slices.Equal(got, want) {
		t.Errorf("the kept folder holds %v, want exactly %v", got, want)
	}
	if m := c.manifest(t, "ui-screen-home", 1); len(m.Files) != 3 {
		t.Errorf("the manifest lists %d pictures, want the 3 that were asked for", len(m.Files))
	}
	for _, e := range c.sandbox.Execs {
		if e.Argv[0] == "ls" || e.Argv[0] == "find" {
			t.Errorf("Odin listed the sandbox's folder: %q", e.Argv)
		}
	}
	folder := filepath.Join(c.r.Dir, "render", "ui-design")
	if _, err := os.Lstat(filepath.Join(folder, "planted.txt")); err != nil {
		t.Fatalf("the test's command planted nothing: %v", err)
	}

	// The next drawing starts from a folder Odin wrote: nothing of the last one is in it.
	if err := os.Rename(filepath.Join(c.fix, "extra.sh"), filepath.Join(c.fix, "extra.done")); err != nil {
		t.Fatal(err)
	}
	if _, err := renderScreen(ctx, c.r, d, c.request("viewer", "expired")); err != nil {
		t.Fatalf("the second renderScreen() = %v", err)
	}
	if got := listing(t, folder); !slices.Equal(got, []string{"pages", "rules.js"}) {
		t.Errorf("the render folder holds %v after the next drawing, want pages and rules.js", got)
	}
	var pages []string
	for _, f := range c.files {
		pages = append(pages, strings.Split(f.Path, "/")[0])
	}
	slices.Sort(pages)
	if got := listing(t, filepath.Join(folder, "pages")); !slices.Equal(got, slices.Compact(pages)) {
		t.Errorf("pages/ holds %v after the next drawing, want exactly %v", got, slices.Compact(pages))
	}
	if st, err := os.Lstat(filepath.Join(folder, "pages")); err != nil || !st.IsDir() {
		t.Errorf("pages/ is not a folder of Odin's own after the next drawing: %v", err)
	}
	if got := listing(t, outside); len(got) != 0 {
		t.Errorf("Odin wrote the pages through the link the command planted: %v", got)
	}
}

// A run draws only when a UI realm of the spec's leaves names the command that draws, has a stack to draw on, and the
// run has a sandbox. Otherwise the caller is told why, before any screen session.
func TestARunThatCannotDrawSaysWhy(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		setup  renderSetup
		leaves func(*schema.Leaves)
		want   string
	}{
		{"the run has no sandbox", renderSetup{noSandbox: true}, nil, "this run has no sandbox"},
		{"the realm names no leaf.renders", renderSetup{noRenders: true}, nil, "names no leaf.renders"},
		{"the realm has no stack", renderSetup{noStack: true}, nil, "names no sandbox stack"},
		{"the spec names no leaf of a UI realm", renderSetup{}, func(l *schema.Leaves) { delete(l.Leaves, "repos/web") }, "names no leaf of a UI realm"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := newRenderRun(t, tc.setup)
			if tc.leaves != nil {
				tc.leaves(c.leaves)
			}
			d, err := newRenderer(c.r, "ui-design", c.leaves)
			var cannot *cannotDraw
			if d != nil || !errors.As(err, &cannot) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("newRenderer() = %+v, %v; want the reason %q", d, err, tc.want)
			}
			if c.sandbox != nil && len(c.sandbox.Ups) != 0 {
				t.Errorf("a sandbox came up for a run that cannot draw: %+v", c.sandbox.Ups)
			}
		})
	}
}

// The realm that draws is the first UI realm, in the order of the leaves' paths, whose pack names leaf.renders.
func TestTheRealmThatDrawsIsTheFirstUIRealmThatNamesTheCommand(t *testing.T) {
	t.Parallel()
	c := newRenderRun(t, renderSetup{})
	d := c.renderer(t)
	if d.realm == nil || d.realm.Name != "midgard-react" || d.fanout != "ui-design" {
		t.Errorf("the renderer is of the realm %+v and the fanout %q", d.realm, d.fanout)
	}
	// Another leaf of the same UI realm, earlier in path order, changes nothing; the API's realm is no UI realm.
	c.leaves.Leaves["repos/admin"] = schema.LeafSpec{Realm: "midgard-react", RealmVersion: "0.1.0", Description: "The admin app."}
	if d := c.renderer(t); d.realm.Name != "midgard-react" {
		t.Errorf("the renderer is of the realm %s", d.realm.Name)
	}
	uis, _, err := uiRealmsOf(c.r, c.leaves)
	if err != nil || len(uis) != 1 || uis[0].Name != "midgard-react" {
		t.Errorf("uiRealmsOf() = %v, %v; want the web realm once", uis, err)
	}
}

// A screen is drawn with its states: at most the screen and six states, 15 draws. More is an error, and so is a job
// of 16 draws: the realm's command is never given more than Odin can bound.
func TestSixteenDrawsAreRefused(t *testing.T) {
	t.Parallel()
	six := []string{"a", "b", "c", "d", "e", "f"}
	draws, err := planDraws("booking", six)
	if err != nil || len(draws) != 15 {
		t.Fatalf("planDraws(6 states) = %d draws, %v; want 15", len(draws), err)
	}
	var names []string
	for _, d := range draws {
		names = append(names, d.Name)
		if want := uimeasure.DrawName("booking", strings.TrimPrefix(strings.Split(d.Name, ".")[1], "_"), d.Mode, d.Width); d.Name != want {
			t.Errorf("the draw %+v is not named %s", d, want)
		}
		if d.Page != pageOf(d.Name) || d.Measure != (d.Mode == "light") {
			t.Errorf("the draw %+v is not of the page %s, measured only in light mode", d, pageOf(d.Name))
		}
	}
	if !slices.Equal(names, renderNames("booking", six...)) {
		t.Errorf("the draws are %v, want %v", names, renderNames("booking", six...))
	}
	if draws, err := planDraws("booking", append(six, "g")); err == nil || !strings.Contains(err.Error(), "booking") || !strings.Contains(err.Error(), "7 states") {
		t.Errorf("planDraws(7 states) = %d draws, %v; want an error that names the screen and its 7 states", len(draws), err)
	}
	if _, err := planDraws("booking", []string{"a", "a"}); err == nil {
		t.Error("planDraws took a state twice")
	}

	c := newRenderRun(t, renderSetup{})
	d := c.renderer(t)
	if env, err := d.job(draws); err != nil || env[RenderEnv] == "" || env[RenderOutEnv] != RendersDir {
		t.Fatalf("job(15 draws) = %v, %v", env, err)
	}
	sixteen := append(slices.Clone(draws), renderDraw{Page: "booking.html", Name: "booking._.dark.1280.png", Width: 1280, Mode: "dark"})
	if env, err := d.job(sixteen); err == nil || !strings.Contains(err.Error(), "16 draws") {
		t.Errorf("job(16 draws) = %v, %v; want it refused", env, err)
	}
	// A request with a seventh state never reaches the sandbox.
	req := c.request("viewer", "a", "b", "c", "d", "e", "f", "g")
	if _, err := renderScreen(context.Background(), c.r, d, req); err == nil || c.draws(t) != 0 || len(c.sandbox.Ups) != 0 {
		t.Errorf("renderScreen(7 states) = %v, with %d drawings and %d sandboxes; want it refused before anything starts", err, c.draws(t), len(c.sandbox.Ups))
	}
}

// The review node and the UI gate read the kept pictures in the order of the delta: the screen and each state at 390
// then 1280 pixels in light mode, then the screen at 390 pixels in dark mode. A picture that changed is refused.
func TestTheKeptPicturesAreListedInTheOrderTheyAreRead(t *testing.T) {
	t.Parallel()
	c := newRenderRun(t, renderSetup{})
	// Each picture is told apart by its size.
	names := renderNames("viewer", "expired")
	for i, name := range names {
		c.fixture(t, name, pictureOf(t, 8+i, 8))
	}
	if _, err := renderScreen(context.Background(), c.r, c.renderer(t), c.request("viewer", "expired")); err != nil {
		t.Fatalf("renderScreen() = %v", err)
	}
	m, pics, err := renderPictures(c.r, "ui-screen-viewer", 1)
	if err != nil || m == nil || len(pics) != 5 {
		t.Fatalf("renderPictures() = %v, %d pictures, %v", m, len(pics), err)
	}
	want := []renderPicture{
		{Name: "viewer._.light.390.png", Screen: "viewer", Mode: "light", Width: 390},
		{Name: "viewer._.light.1280.png", Screen: "viewer", Mode: "light", Width: 1280},
		{Name: "viewer.expired.light.390.png", Screen: "viewer", State: "expired", Mode: "light", Width: 390},
		{Name: "viewer.expired.light.1280.png", Screen: "viewer", State: "expired", Mode: "light", Width: 1280},
		{Name: "viewer._.dark.390.png", Screen: "viewer", Mode: "dark", Width: 390},
	}
	for i, p := range pics {
		w := want[i]
		w.Path, w.Data = filepath.Join(c.kept("ui-screen-viewer", 1), w.Name), pictureOf(t, 8+i, 8)
		if !reflect.DeepEqual(p, w) {
			t.Errorf("picture %d is %s (%s %q %s %d) at %s, want %s at %s with its bytes", i, p.Name, p.Screen, p.State, p.Mode, p.Width, p.Path, w.Name, w.Path)
		}
	}
	if m.Screen != "viewer" || len(m.Files) != 5 {
		t.Errorf("the manifest is of %s with %d pictures", m.Screen, len(m.Files))
	}

	// A picture that changed since it was kept is refused, as a reviewer's screenshots are.
	if err := os.WriteFile(pics[2].Path, pictureOf(t, 30, 30), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := renderPictures(c.r, "ui-screen-viewer", 1); err == nil || !strings.Contains(err.Error(), "viewer.expired.light.390.png") || !strings.Contains(err.Error(), "not the one that was kept") {
		t.Errorf("renderPictures() = %v, want the changed picture refused", err)
	}
	if _, _, err := renderPictures(c.r, "ui-screen-home", 1); err == nil {
		t.Error("renderPictures gave the pictures of a screen that was never drawn")
	}
	if _, _, err := renderPictures(c.r, "../outputs", 1); err == nil {
		t.Error("renderPictures took a session key that leaves the kept folder")
	}
}

// One sandbox draws one screen at a time: its folder holds the pages of one screen, and a command that ends kills
// every process of the container. Two screens of a parallel fanout wait for each other, with the lock of the run's
// state let go while they draw.
func TestOneSandboxDrawsOneScreenAtATime(t *testing.T) {
	t.Parallel()
	c := newRenderRun(t, renderSetup{})
	// A drawing that finds another one at work says so.
	c.fixture(t, "extra.sh", []byte("mkdir "+c.fix+"/busy || echo overlap >> "+c.fix+"/overlap; sleep 0.3; rmdir "+c.fix+"/busy\n"))
	d := c.renderer(t)
	pool := &fanPool{}
	ctx := context.WithValue(context.Background(), fanPoolKey{}, pool)
	reqs := []renderRequest{c.request("home"), c.request("viewer", "expired")}
	errs := make([]error, len(reqs))
	results := make([]*renderResult, len(reqs))
	var wg sync.WaitGroup
	for i := range reqs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pool.mu.Lock() // as a session of a parallel fanout holds it
			defer pool.mu.Unlock()
			results[i], errs[i] = renderScreen(ctx, c.r, d, reqs[i])
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil || !results[i].Passed {
			t.Fatalf("renderScreen(%s) = %+v, %v", reqs[i].Screen, results[i], err)
		}
	}
	if b, err := os.ReadFile(filepath.Join(c.fix, "overlap")); err == nil {
		t.Errorf("two drawings ran in the sandbox at once: %s", b)
	}
	if c.draws(t) != 2 || len(c.sandbox.Ups) != 1 {
		t.Errorf("%d drawings in %d sandboxes, want 2 in 1", c.draws(t), len(c.sandbox.Ups))
	}
	for _, req := range reqs {
		if _, err := keptRender(c.r, d, req); err != nil {
			t.Errorf("keptRender(%s) = %v", req.Screen, err)
		}
	}
}

// The pages are written into the render folder and nowhere else: a file whose path leaves the folder, or is there
// twice, and a request with no page for one of its draws, are refused before anything is written or drawn.
func TestThePagesStayInsideTheRenderFolder(t *testing.T) {
	t.Parallel()
	c := newRenderRun(t, renderSetup{})
	d := c.renderer(t)
	page := func(path string) uipage.File { return uipage.File{Path: path, Data: []byte("<!doctype html>\n")} }
	cases := map[string][]uipage.File{
		"a path that leaves the folder":   append(slices.Clone(c.files), page("../../outputs/escaped.html")),
		"a path that leaves and returns":  append(slices.Clone(c.files), page("fonts/../../escaped.html")),
		"an absolute path":                append(slices.Clone(c.files), page(filepath.Join(c.r.Dir, "escaped.html"))),
		"a path with no name":             append(slices.Clone(c.files), page("")),
		"a file twice":                    append(slices.Clone(c.files), page("home.html")),
		"no page for a draw of the state": slices.DeleteFunc(slices.Clone(c.files), func(f uipage.File) bool { return f.Path == "viewer.expired.html" }),
	}
	for name, files := range cases {
		req := c.request("viewer", "expired")
		req.Files = files
		if res, err := renderScreen(context.Background(), c.r, d, req); err == nil {
			t.Errorf("%s: renderScreen() = %+v, want it refused", name, res)
		}
	}
	if c.draws(t) != 0 || len(c.sandbox.Ups) != 0 {
		t.Errorf("%d drawings in %d sandboxes, want nothing started", c.draws(t), len(c.sandbox.Ups))
	}
	for _, p := range []string{filepath.Join(c.r.Dir, "escaped.html"), filepath.Join(c.r.Dir, "outputs", "escaped.html"), filepath.Join(c.r.Dir, "render", "escaped.html"), filepath.Join(c.r.Dir, "render", "ui-design")} {
		if _, err := os.Lstat(p); err == nil {
			t.Errorf("%s was written for a refused request", p)
		}
	}
}
