package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
)

// pictureOf is a PNG of w by h pixels.
func pictureOf(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// The three views of the gallery's task: the home screen, the viewer, and the viewer's expired state.
var captureViews = []schema.View{homeView, viewerView, expiredView}

// captureNames are the 36 names of the pictures of captureViews, as the capture rung writes them.
func captureNames() []string {
	var names []string
	for _, v := range []string{"home._", "viewer._", "viewer.expired"} {
		for _, m := range []string{"light", "dark"} {
			for _, w := range []string{"390", "820", "1280"} {
				for _, side := range []string{"built", "prototype"} {
					names = append(names, v+"."+m+"."+w+"."+side+".png")
				}
			}
		}
	}
	return names
}

// captureRun is a run past the UI gate whose web realm has a capture rung, a task with the three views and the
// folder of the sandbox's pictures made a folder of the host. The rung is the shell script rung: it copies the
// picture at fixture to each name of the views, except the names that skip lists, and adds what extra says.
type captureRun struct {
	r        *run.Run
	sandbox  *sandboxfake.Sandbox
	captured string // the host's folder for /tmp/ygg-captures
	steps    *loopSteps
}

func newCaptureRun(t *testing.T, fixture, skip, extra string) *captureRun {
	t.Helper()
	return newCaptureRunOf(t, uiBuildNodes, "", nil, fixture, skip, extra)
}

// newCaptureRunOf is newCaptureRun for a graph of nodes, with the steps of more after the design's, and agents, when set, to change the run's adapters before it advances.
func newCaptureRunOf(t *testing.T, nodes, more string, agents func(*run.Run), fixture, skip, extra string) *captureRun {
	t.Helper()
	dir, _ := designFixture(t)
	web, _ := ownDesign(t, "") // the website holds its copy of the design input, as init gives it
	realms := uiRealms(true)
	realms[0].files["u.md"] = "Design the interface.\n"
	realms[0].files["p.md"] = "Build.\n"
	realms[1].files["p.md"] = "Build.\n"
	script := `set -e; mkdir -p "$YGG_CAPTURES"; ` +
		`test -f .ygg-inputs/ui-design/ui/home.html; test -f .ygg-inputs/ui-design/ui/viewer.expired.html; ` +
		`for v in home._ viewer._ viewer.expired; do for m in light dark; do for w in 390 820 1280; do for s in built prototype; do ` +
		`n="$v.$m.$w.$s.png"; case " ` + skip + ` " in *" $n "*) ;; *) cp ` + fixture + ` "$YGG_CAPTURES/$n";; esac; done; done; done; done; ` + extra
	realms[0].pack = strings.Replace(realms[0].pack, "checks:\n  unit:", "checks:\n  screens: [sh, -c, '"+script+"']\n  unit:", 1)
	realms[0].pack = strings.Replace(realms[0].pack, "checks: [unit]\n", "checks: [unit, screens]\n  captures: screens\n", 1)
	for i := range realms {
		realms[i].pack += sandboxLeaves[strings.Index(sandboxLeaves, "sandbox:\n"):]
	}
	host := t.TempDir()
	sb := &sandboxfake.Sandbox{Dirs: map[string]string{CapturesDir: host}}
	r := startRealms(t, realmsSetup{nodes: nodes, realms: realms, design: dir, sandbox: sb,
		leaves: map[string]string{"repos/web": "midgard-react", "repos/api": "helheim-go"}, leafFiles: map[string]map[string]string{"repos/web": web},
		script: "steps:\n" + step("spec", uiSpec(t)) + step("ui-design", scriptOutput(t, schema.ContractUI, stateUI())) + more})
	if agents != nil {
		agents(r)
	}
	ctx := context.Background()
	if out, err := Advance(ctx, r); err != nil || out.Gate != "ui-gate" {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	if err := Approve(ctx, r, "ui-gate", schema.Decisions{Decisions: []schema.Decision{{ID: "grid", Text: "Two tiles in a row on a phone."}}}); err != nil {
		t.Fatal(err)
	}
	// The task, as the plan gave it, and the node that works for it.
	f := schema.Feature{ID: "P-T001", Title: "the screens", Layer: "repos/web", Screens: captureViews}
	r.State.Features = []schema.FeatureRecord{{Feature: f, Status: schema.TaskDoing}}
	var n schema.Node
	for _, x := range r.Nodes() {
		if x.ID == "web" {
			n = x
		}
	}
	n.Task = f.Slug()
	rec := &run.LoopRecord{}
	return &captureRun{r: r, sandbox: sb, captured: host, steps: &loopSteps{r: r, n: n, rec: rec}}
}

func (c *captureRun) keptFolder(attempt int) string {
	return filepath.Join(c.r.Dir, "captures", "web", fmt.Sprint(attempt))
}

func (c *captureRun) lastScreensEnv(t *testing.T) map[string]string {
	t.Helper()
	for _, e := range slices.Backward(c.sandbox.Execs) {
		if _, ok := e.Env[ScreensEnv]; ok {
			return e.Env
		}
	}
	t.Fatalf("no command ran with %s", ScreensEnv)
	return nil
}

func listing(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	return names
}

// The capture rung passes some files, and Odin takes the ones it asked for by their names, never what the sandbox
// holds: a file the rung (or the implementer, before it) left in the folder is never taken, a file that is missing,
// not a PNG or out of bounds stops the node, and what is kept has the commit and each file's hash.
func TestOnlyTheExpectedCapturesAreKept(t *testing.T) {
	t.Parallel()
	good := pictureOf(t, 8, 8)
	fixture := filepath.Join(t.TempDir(), "ok.png")
	if err := os.WriteFile(fixture, good, 0o644); err != nil {
		t.Fatal(err)
	}
	// What a planted file looks like: a picture, a link, a file that is no picture.
	plant := `cp ` + fixture + ` "$YGG_CAPTURES/stale.png"; ln -sf /etc/hostname "$YGG_CAPTURES/viewer.link.light.390.built.png"; echo hi > "$YGG_CAPTURES/notes.txt"`
	ctx := context.Background()

	c := newCaptureRun(t, fixture, "", plant)
	out, err := c.steps.Check(ctx, 1, "screens")
	if err != nil || !out.Passed {
		t.Fatalf("Check(screens) = %+v, %v\n%s", out, err, ledgerText(t, c.r))
	}
	names := captureNames()
	if len(names) != 36 {
		t.Fatalf("the test lists %d names, want 36", len(names))
	}
	kept := c.keptFolder(1)
	want := append(slices.Clone(names), "manifest.json")
	slices.Sort(want)
	if got := listing(t, kept); !slices.Equal(got, want) {
		t.Errorf("the kept folder holds %v, want exactly the 36 pictures and the manifest", got)
	}

	// The rung got the task's views from the run's record, and the folder it writes to.
	env := c.lastScreensEnv(t)
	var views []captureView
	if err := json.Unmarshal([]byte(env[ScreensEnv]), &views); err != nil {
		t.Fatalf("%s is not JSON: %v\n%s", ScreensEnv, err, env[ScreensEnv])
	}
	wantViews := []captureView{
		{ID: "home", Address: "/", Prototype: "home.html"},
		{ID: "viewer", Address: "/photo/1", Prototype: "viewer.html"},
		{ID: "viewer", State: "expired", Address: "/photo/1", Prototype: "viewer.expired.html", Answer: &schema.ViewAnswer{Method: "GET", Path: "/api/photos/1", Status: 410}},
	}
	if !reflect.DeepEqual(views, wantViews) {
		t.Errorf("%s = %+v, want %+v", ScreensEnv, views, wantViews)
	}
	if env[CapturesEnv] != CapturesDir {
		t.Errorf("%s = %q, want %q", CapturesEnv, env[CapturesEnv], CapturesDir)
	}

	// The manifest has the commit of the attempt and the hash of each file.
	raw, err := os.ReadFile(filepath.Join(kept, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m captureManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	head, err := leafHead(ctx, c.r, "repos/web")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(good)
	if m.Commit != head || m.Node != "web" || m.Attempt != 1 || len(m.Files) != 36 {
		t.Errorf("manifest = commit %q node %q attempt %d, %d files; want commit %q, web, 1, 36", m.Commit, m.Node, m.Attempt, len(m.Files), head)
	}
	for i, f := range m.Files {
		if f.Name != names[i] || f.SHA256 != hex.EncodeToString(sum[:]) || f.Bytes != len(good) || f.Width != 8 || f.Height != 8 {
			t.Errorf("manifest file %d = %+v, want %s with the hash of the picture", i, f, names[i])
		}
	}
	if !strings.Contains(ledgerText(t, c.r), `"ygg.ref.commit":"`+head+`"`) || !strings.Contains(ledgerText(t, c.r), "screens: kept 36 pictures") {
		t.Errorf("the ledger does not log the capture with the commit:\n%s", ledgerText(t, c.r))
	}
	// The prototype pages were Odin's, for the rung only: gone after it.
	if _, err := os.Lstat(filepath.Join(c.r.RepoDir("repos/web"), ".ygg-inputs")); err == nil {
		t.Error("the prototype pages are still in the leaf after the rung")
	}

	// A resume captures again: the kept files are gone, and the rung puts them back (a stale file does not stay).
	if err := os.Remove(filepath.Join(kept, names[0])); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(kept, "stale.png"), good, 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := c.steps.Check(ctx, 1, "screens"); err != nil || !out.Passed {
		t.Fatalf("the second Check(screens) = %+v, %v", out, err)
	}
	if got := listing(t, kept); !slices.Equal(got, want) {
		t.Errorf("after the second capture the kept folder holds %v, want exactly the 36 pictures and the manifest", got)
	}
	if _, err := keptCaptures(c.r, c.steps.n, 1, head); err != nil {
		t.Errorf("keptCaptures: %v", err)
	}
	if _, err := keptCaptures(c.r, c.steps.n, 1, strings.Repeat("0", 40)); err == nil {
		t.Error("keptCaptures accepted pictures of another commit")
	}
	if err := os.Remove(filepath.Join(kept, names[5])); err != nil {
		t.Fatal(err)
	}
	if _, err := keptCaptures(c.r, c.steps.n, 1, head); err == nil {
		t.Error("keptCaptures accepted a kept folder with a picture missing")
	}
}

// A picture that is missing, is no PNG, is too wide or too high, or is a link stops the node: a failure of the realm,
// with nothing kept, never a failed check that a review follows.
func TestARefusedCaptureStopsTheNodeAndKeepsNothing(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	good := write("ok.png", pictureOf(t, 8, 8))
	cases := []struct {
		name, fixture, skip, extra, want string
	}{
		{"a picture is missing", good, "viewer.expired.dark.820.prototype.png", "", "viewer.expired.dark.820.prototype.png is missing"},
		{"it is a link", good, "", `ln -sf /etc/hostname "$YGG_CAPTURES/home._.light.390.built.png"`, "is a link"},
		{"it is not a PNG", write("text.png", []byte("not a picture, only words, and more words to be long enough")), "", "", "is not a PNG"},
		{"it is too wide", write("wide.png", pictureOf(t, 1281, 10)), "", "", "wide"},
		{"it is too high", write("high.png", pictureOf(t, 10, 1633)), "", "", "high"},
		{"it is over 2 MiB", write("big.png", append(pictureOf(t, 8, 8), make([]byte, 2<<20)...)), "", "", "limit"},
		{"the total is over 18 MiB", write("heavy.png", append(pictureOf(t, 8, 8), make([]byte, 1<<20)...)), "", "", "total"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := newCaptureRun(t, tc.fixture, tc.skip, tc.extra)
			out, err := c.steps.Check(context.Background(), 1, "screens")
			var nf *nodeFailure
			if err == nil || !errors.As(err, &nf) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Check(screens) = %+v, %v; want a failure of the node that says %q", out, err, tc.want)
			}
			if _, err := os.Lstat(c.keptFolder(1)); err == nil {
				t.Errorf("a refused capture was kept: %v", listing(t, c.keptFolder(1)))
			}
		})
	}
}

// A task with no screen gets nothing from the capture: the rung is not given views, and nothing is read.
func TestATaskWithNoScreenIsGivenNoViewsAndKeepsNothing(t *testing.T) {
	t.Parallel()
	good := filepath.Join(t.TempDir(), "ok.png")
	if err := os.WriteFile(good, pictureOf(t, 8, 8), 0o644); err != nil {
		t.Fatal(err)
	}
	c := newCaptureRun(t, good, "", "")
	f := c.r.State.Features[0]
	f.Screens = nil
	c.r.State.Features[0] = f
	if out, err := c.steps.Check(context.Background(), 1, "screens"); err != nil {
		t.Fatalf("Check(screens) = %+v, %v", out, err)
	}
	for _, e := range c.sandbox.Execs {
		if _, ok := e.Env[ScreensEnv]; ok {
			t.Errorf("a task with no screen ran %q with %s", e.Argv, ScreensEnv)
		}
	}
	if _, err := os.Lstat(filepath.Join(c.r.Dir, "captures")); err == nil {
		t.Error("a task with no screen kept captures")
	}
}
