package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// screensNodes is uiBuildNodes with the web loop's reviewer declaring the input screens, as the software graph's
// spec-compliance and quality reviewers do; the API loop's reviewer does not.
var screensNodes = strings.Replace(uiBuildNodes, "reviewers: [ { id: spec, role: reviewer, prompt: p.md, input: [ui-design, rejection]",
	"reviewers: [ { id: spec, role: reviewer, prompt: p.md, input: [ui-design, screens, rejection]", 1)

// seenSession is what a session had in its leaf at the moment its adapter ran.
type seenSession struct {
	task    gungnir.Task
	images  map[string][]byte // the bytes of each image the task names
	folder  []string          // the files of .ygg-inputs/screens
	reading bool
}

// pictureAgent wraps a scripted agent: it says whether its model reads images, and it keeps what each session was given.
type pictureAgent struct {
	gungnir.Agent
	reads bool
	mu    sync.Mutex
	seen  []seenSession
}

func (a *pictureAgent) ReadsImages() bool { return a.reads }

func (a *pictureAgent) Run(ctx context.Context, t gungnir.Task) (gungnir.Result, error) {
	s := seenSession{task: t, images: map[string][]byte{}, reading: a.reads}
	for _, img := range t.Images {
		if b, err := os.ReadFile(filepath.Join(t.Workdir, img)); err == nil {
			s.images[img] = b
		}
	}
	if len(t.Images) == 0 {
		// no screens folder to list
	} else if es, err := os.ReadDir(filepath.Join(t.Workdir, filepath.Dir(t.Images[0]))); err == nil { // the session's screens folder
		for _, e := range es {
			s.folder = append(s.folder, e.Name())
		}
	}
	a.mu.Lock()
	a.seen = append(a.seen, s)
	a.mu.Unlock()
	return a.Agent.Run(ctx, t)
}

func sumOf(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// screensRun is a captured run whose web reviewer declares screens, with a reviewer that reads images, and the
// pictures of attempt 1 kept.
func screensRun(t *testing.T, review string) (*captureRun, *pictureAgent, []byte) {
	t.Helper()
	good := pictureOf(t, 8, 8)
	fixture := filepath.Join(t.TempDir(), "ok.png")
	if err := os.WriteFile(fixture, good, 0o644); err != nil {
		t.Fatal(err)
	}
	agent := &pictureAgent{reads: true}
	c := newCaptureRunOf(t, screensNodes, review, func(r *run.Run) {
		agent.Agent = r.Setup.Agents["reviewer"]
		r.Setup.Agents["reviewer"] = agent
	}, fixture, "", "")
	if out, err := c.steps.Check(context.Background(), 1, "screens"); err != nil || !out.Passed {
		t.Fatalf("Check(screens) = %+v, %v\n%s", out, err, ledgerText(t, c.r))
	}
	return c, agent, good
}

// A reviewer that declares screens is given the pictures that the attempt kept, and only those: they are written into
// the leaf's input folder before the read-only snapshot, each is attached in the order the section lists them, they
// are gone after the session, and none is committed. A file that the implementer left in the folder is gone before the
// reviewer starts; a link in its place is never followed.
func TestPlantedCapturesNeverReachAReviewer(t *testing.T) {
	t.Parallel()
	// A reviewer's inputs are in a folder of its own (change reviewers-side-by-side); nothing left in the repo's
	// input folder reaches it.
	seeing := "test -f .ygg-inputs/spec/screens/home._.light.390.built.png && test -f .ygg-inputs/spec/screens/viewer.expired.dark.1280.prototype.png" +
		" && test ! -e .ygg-inputs/screens"
	c, agent, good := screensRun(t, act("web-spec", seeing, noFindings))
	ctx := context.Background()
	leaf := c.r.RepoDir("repos/web")
	// What the implementer left: a picture, and a link that leads out of the leaf.
	planted := filepath.Join(leaf, ".ygg-inputs", "spec", "screens")
	if err := os.MkdirAll(planted, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(planted, "stale.png"), good, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(leaf, ".ygg-inputs", "screens"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(leaf, ".ygg-inputs", "screens", "stale.png"), good, 0o644); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "secret.png")
	if err := os.WriteFile(outside, good, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(planted, "home._.light.390.built.png")); err != nil {
		t.Fatal(err)
	}

	report, err := c.steps.Review(ctx, 1, "spec", nil, nil)
	if err != nil {
		t.Fatalf("Review() = %+v, %v\n%s", report, err, ledgerText(t, c.r))
	}
	if len(agent.seen) != 1 {
		t.Fatalf("the reviewer ran %d sessions, want 1", len(agent.seen))
	}
	s := agent.seen[0]
	names := captureNames()
	var want []string
	for _, n := range names {
		want = append(want, ".ygg-inputs/spec/screens/"+n)
	}
	if !slices.Equal(s.task.Images, want) {
		t.Errorf("the session attaches %v, want the 36 pictures in the order of the section", s.task.Images)
	}
	for _, img := range s.task.Images {
		if sumOf(s.images[img]) != sumOf(good) {
			t.Errorf("the picture %s was not in the leaf with the kept bytes when the session ran", img)
		}
	}
	wantFolder := slices.Clone(names)
	slices.Sort(wantFolder)
	if !slices.Equal(s.folder, wantFolder) {
		t.Errorf("the session found %v in the screens folder, want exactly the 36 kept pictures", s.folder)
	}
	if !strings.Contains(s.task.Prompt, "## Input: screens") || !strings.Contains(s.task.Prompt, `"picture": ".ygg-inputs/spec/screens/home._.light.390.built.png"`) ||
		!strings.Contains(s.task.Prompt, `"address": "/photo/1"`) || !strings.Contains(s.task.Prompt, `"state": "expired"`) {
		t.Errorf("the prompt does not list the pictures with screen, state, address, mode, width and side:\n%s", s.task.Prompt)
	}
	if strings.Index(s.task.Prompt, `home._.light.390.built.png`) > strings.Index(s.task.Prompt, `home._.light.390.prototype.png`) {
		t.Error("the section does not list the pictures in the order of the attachments")
	}
	if _, err := os.Lstat(filepath.Join(leaf, ".ygg-inputs")); err == nil {
		t.Error("the pictures are still in the leaf after the session")
	}
	lf, err := c.r.Leaf("repos/web")
	if err != nil {
		t.Fatal(err)
	}
	if tracked, err := lf.Git(ctx, "ls-files"); err != nil || strings.Contains(tracked, "png") {
		t.Errorf("a picture is in the leaf's commit: %q, %v", tracked, err)
	}
	if b, err := os.ReadFile(outside); err != nil || sumOf(b) != sumOf(good) {
		t.Error("the link the implementer planted was followed")
	}
}

// A review of a task with screens does not start without every picture of the attempt's commit, and a reviewer of a
// task with no screen is given none and told so.
func TestAReviewDoesNotStartWithAPictureMissing(t *testing.T) {
	t.Parallel()
	c, agent, good := screensRun(t, act("web-spec", "true", noFindings))
	ctx := context.Background()
	kept := c.keptFolder(1)

	if err := os.WriteFile(filepath.Join(kept, captureNames()[3]), pictureOf(t, 9, 9), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := c.steps.Review(ctx, 1, "spec", nil, nil); err == nil || !strings.Contains(err.Error(), "is not the one that was kept") {
		t.Errorf("Review() with a changed picture = %v", err)
	}
	if err := os.WriteFile(filepath.Join(kept, captureNames()[3]), good, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(kept, captureNames()[5])); err != nil {
		t.Fatal(err)
	}
	if _, err := c.steps.Review(ctx, 1, "spec", nil, nil); err == nil {
		t.Error("Review() started with a picture missing")
	}
	if _, err := c.steps.Review(ctx, 2, "spec", nil, nil); err == nil {
		t.Error("Review() started in an attempt that kept nothing")
	}
	if len(agent.seen) != 0 {
		t.Errorf("%d review sessions started with pictures missing", len(agent.seen))
	}
	if _, err := os.Lstat(filepath.Join(c.r.RepoDir("repos/web"), ".ygg-inputs")); err == nil {
		t.Error("a refused review left input files in the leaf")
	}

	// A task that lists no screen: nothing to attach, and the section says so.
	c.steps.n.Task = ""
	c.r.State.Features = nil
	if _, err := c.steps.Review(ctx, 1, "spec", nil, nil); err != nil {
		t.Fatalf("Review() of a task with no screen: %v", err)
	}
	if len(agent.seen) != 1 || len(agent.seen[0].task.Images) != 0 || !strings.Contains(agent.seen[0].task.Prompt, "## Input: screens\n\nNone: the task lists no screen") {
		t.Errorf("a task with no screen was given %+v", agent.seen)
	}
}

// A repair session, asked again for the answer of a review, gets the pictures too.
func TestARepairSessionOfAReviewGetsThePictures(t *testing.T) {
	t.Parallel()
	bad := "  web-spec:\n    - result: { status: ok, summary: first, output: '{\"nope\": 1}' }\n" +
		"    - result: { status: ok, summary: second, output: '" + noFindings + "' }\n"
	c, agent, _ := screensRun(t, bad)
	if _, err := c.steps.Review(context.Background(), 1, "spec", nil, nil); err != nil {
		t.Fatalf("Review() = %v\n%s", err, ledgerText(t, c.r))
	}
	if len(agent.seen) != 2 {
		t.Fatalf("the review ran %d sessions, want the review and its repair", len(agent.seen))
	}
	for i, s := range agent.seen {
		if len(s.task.Images) != 36 || len(s.images) != 36 {
			t.Errorf("session %d was given %d images, %d of them in the leaf, want 36", i, len(s.task.Images), len(s.images))
		}
	}
}

// A run whose reviewer declares screens is refused before the UI design when the role's adapter reads no images,
// whatever the role's images flag says; one that reads them goes on to the design.
func TestAReviewerWithoutImagesRefusesAUIRun(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		roles string // the roles of factory.yaml
		reads *bool  // the wrapper that stands for the adapter; nil leaves the scripted adapter
		ok    bool
	}{
		{"an adapter that reads none", defaultRoles, nil, false},
		{"the flag alone, with an adapter that reads none", strings.Replace(defaultRoles, "reviewer: { agent: scripted,", "reviewer: { images: true, agent: scripted,", 1), nil, false},
		{"an adapter that says it reads none", defaultRoles, new(false), false},
		{"an adapter that reads images", defaultRoles, new(true), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir, _ := designFixture(t)
			realms := uiRealms(true)
			realms[0].files["u.md"] = "Design the interface.\n"
			realms[0].files["p.md"] = "Build.\n"
			realms[1].files["p.md"] = "Build.\n"
			r := startRealms(t, realmsSetup{nodes: screensNodes, realms: realms, design: dir, roles: tc.roles,
				leaves: map[string]string{"repos/web": "midgard-react", "repos/api": "helheim-go"},
				script: "steps:\n" + step("spec", uiSpec(t)) + step("ui-design", scriptOutput(t, schema.ContractUI, stateUI()))})
			if tc.reads != nil {
				r.Setup.Agents["reviewer"] = &pictureAgent{Agent: r.Setup.Agents["reviewer"], reads: *tc.reads}
			}
			out, err := Advance(context.Background(), r)
			if err != nil {
				t.Fatal(err)
			}
			if tc.ok {
				if out.Gate != "ui-gate" {
					t.Errorf("Advance() = %+v, want the run at the UI gate\n%s", out, ledgerText(t, r))
				}
				return
			}
			if out.Status != run.StatusFailed || out.Err == nil || !strings.Contains(out.Err.Error(), "reviewer") || !strings.Contains(out.Err.Error(), "none") ||
				!strings.Contains(out.Err.Error(), "reads no images") {
				t.Errorf("Advance() = %+v, want a run refused for the role reviewer and its model", out)
			}
			if r.State.Attempts["ui-design"] != 0 || strings.Contains(ledgerText(t, r), `"ygg.node.id":"ui-design","event":"node_started"`) {
				t.Errorf("the UI design started before the refusal:\n%s", ledgerText(t, r))
			}
		})
	}
}

// ygg doctor asks the configuration, not the adapter: claude-code reads images, opencode when the role says so, and
// no other adapter does. ScreenRoles lists the roles whose sessions declare screens, once each.
func TestTheConfigSaysWhichRolesReadImages(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		role schema.Role
		want bool
	}{
		{schema.Role{Agent: "claude-code", Model: "opus"}, true},
		{schema.Role{Agent: "opencode", Model: "qwen/qwen3.8-27b"}, false},
		{schema.Role{Agent: "opencode", Model: "qwen/qwen3.8-27b", Images: true}, true},
		{schema.Role{Agent: "scripted", Model: "none", Images: true}, false},
	} {
		if got := ReadsImages(tc.role); got != tc.want {
			t.Errorf("ReadsImages(%+v) = %v, want %v", tc.role, got, tc.want)
		}
	}
	g, err := schema.ParseGraph("g.yaml", []byte("name: g\nversion: 1.0.0\nschema: 2\nnodes:\n"+screensNodes))
	if err != nil {
		t.Fatal(err)
	}
	if got := ScreenRoles(g); !slices.Equal(got, []string{"reviewer"}) {
		t.Errorf("ScreenRoles() = %v, want [reviewer]", got)
	}
}

// screensInTasks is a graph shaped as the software graph is: the spec and the UI design, then a plan, its tasks and
// a foreach whose body holds the loop, which takes its realm from the task's leaf. loop and reviewer are the inputs
// of the loop and of its first reviewer; the second reviewer, of the role critic, never declares screens.
func screensInTasks(loop, reviewer string) string {
	head, _, _ := strings.Cut(uiBuildNodes, "  - { id: web,")
	return head +
		"  - { id: plan, kind: agent, role: planner, prompt: p.md, scratch: true, input: [spec, ui-design, rejection, refusal], output: ygg.plan/v1 }\n" +
		"  - { id: ready, kind: tasks, from: plan, back_to: plan }\n" +
		"  - id: tasks\n    kind: foreach\n    over: tasks\n    nodes:\n" +
		"      - id: implement\n        kind: loop\n        realm: leaf\n        role: implementer\n        attempts: 1\n" +
		"        input: [" + loop + "]\n        output: ygg.implement/v1\n        reviewers:\n" +
		"          - { id: spec-compliance, role: reviewer, prompt: p.md, input: [" + reviewer + "], output: ygg.review/v1 }\n" +
		"          - { id: simplicity, role: critic, prompt: p.md, input: [task, change, rejection], output: ygg.review/v1 }\n" +
		"      - { id: land, kind: merge, realm: leaf, back_to: implement }\n"
}

// The inputs of screensInTasks: a loop and a reviewer that declare screens, and ones that do not.
const (
	loopPlain       = "task, ui-design, rejection, refusal"
	loopScreens     = "task, ui-design, screens, rejection, refusal"
	reviewerPlain   = "task, ui-design, change, rejection"
	reviewerScreens = "task, ui-design, change, screens, rejection"
)

// The software graph holds its loop in the body of a foreach, so that is where its roles declare screens. ScreenRoles
// reads a body as it reads the graph: the loop's own role and each reviewer's, once each, in the graph's order. A
// fanout's body has none to name: the graph check lets only a loop and its reviewers declare screens.
func TestScreenRolesReadsTheBodyOfAForeach(t *testing.T) {
	t.Parallel()
	// A loop of the graph itself, ahead of the foreach: two of its reviewers declare screens, its own role does not.
	before := "  - { id: web, kind: loop, repo: repos/web, role: seer, prompt: p.md, input: [ui-design], output: ygg.implement/v1, reviewers: [ " +
		"{ id: look, role: reviewer, prompt: p.md, input: [screens], output: ygg.review/v1 }, { id: again, role: seer, prompt: p.md, input: [screens], output: ygg.review/v1 } ] }\n"
	for _, tc := range []struct {
		name, nodes string
		want        []string
	}{
		{"a reviewer of a loop in the body", screensInTasks(loopPlain, reviewerScreens), []string{"reviewer"}},
		{"a loop in the body", screensInTasks(loopScreens, reviewerPlain), []string{"implementer"}},
		{"both, in the graph's order", screensInTasks(loopScreens, reviewerScreens), []string{"implementer", "reviewer"}},
		{"a loop of the graph before the one of a body, each role once", strings.Replace(screensInTasks(loopPlain, reviewerScreens), "  - { id: plan,", before+"  - { id: plan,", 1),
			[]string{"reviewer", "seer"}},
		{"none in the body", screensInTasks(loopPlain, reviewerPlain), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g, err := schema.ParseGraph("g.yaml", []byte("name: g\nversion: 1.0.0\nschema: 2\nnodes:\n"+tc.nodes))
			if err != nil {
				t.Fatal(err)
			}
			if got := ScreenRoles(g); !slices.Equal(got, tc.want) {
				t.Errorf("ScreenRoles() = %v, want %v", got, tc.want)
			}
		})
	}
}

// A run of a graph shaped as the software graph is refused before the UI design too, when a role that declares
// screens in the body of the foreach has an adapter that reads no images: a reviewer of the body's loop, or the loop's
// own role. It is not left to the first review, after the design, the plan and the implementer are paid for.
func TestARoleInAForeachBodyWithoutImagesRefusesAUIRun(t *testing.T) {
	t.Parallel()
	roles := defaultRoles + "  critic: { agent: scripted, model: none, options: { script: script.yaml } }\n"
	for _, tc := range []struct {
		name, nodes string
		reads       string // the role whose adapter is made to read images; "" leaves the scripted adapters
		refused     string // the role the run is refused for; "" is a run that goes on to the UI gate
	}{
		{"a reviewer of the body's loop", screensInTasks(loopPlain, reviewerScreens), "", "reviewer"},
		{"the body's loop", screensInTasks(loopScreens, reviewerPlain), "", "implementer"},
		{"a reviewer of the body's loop that reads images", screensInTasks(loopPlain, reviewerScreens), "reviewer", ""},
		{"no role of the body declares screens", screensInTasks(loopPlain, reviewerPlain), "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir, _ := designFixture(t)
			realms := uiRealms(true)
			realms[0].files["u.md"] = "Design the interface.\n"
			realms[0].files["p.md"] = "Build.\n"
			r := startRealms(t, realmsSetup{nodes: tc.nodes, realms: realms, design: dir, roles: roles,
				leaves: map[string]string{"repos/web": "midgard-react", "repos/api": "helheim-go"},
				script: "steps:\n" + step("spec", uiSpec(t)) + step("ui-design", scriptOutput(t, schema.ContractUI, stateUI()))})
			if tc.reads != "" {
				r.Setup.Agents[tc.reads] = &pictureAgent{Agent: r.Setup.Agents[tc.reads], reads: true}
			}
			out, err := Advance(context.Background(), r)
			if err != nil {
				t.Fatal(err)
			}
			if tc.refused == "" {
				if out.Gate != "ui-gate" {
					t.Errorf("Advance() = %+v, want the run at the UI gate\n%s", out, ledgerText(t, r))
				}
				return
			}
			want := "the role " + tc.refused + " (model none) declares the input screens, and its adapter scripted reads no images"
			if out.Status != run.StatusFailed || out.Err == nil || !strings.Contains(out.Err.Error(), want) {
				t.Errorf("Advance() = %+v, want a run refused with %q", out, want)
			}
			if r.State.Attempts["ui-design"] != 0 || strings.Contains(ledgerText(t, r), `"ygg.node.id":"ui-design","event":"node_started"`) {
				t.Errorf("the UI design started before the refusal:\n%s", ledgerText(t, r))
			}
		})
	}
}

// TestReadsImagesTable is the "reads images" column of the capability table of the agent-adapters spec (§4.1).
func TestReadsImagesTable(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		role schema.Role
		want bool
	}{
		{"claude-code", schema.Role{Agent: "claude-code", Model: "opus"}, true},
		{"claude-code with images: false", schema.Role{Agent: "claude-code", Model: "opus", Images: false}, true},
		{"opencode", schema.Role{Agent: "opencode", Model: "qwen/qwen3.8-27b"}, false},
		{"opencode with images: true", schema.Role{Agent: "opencode", Model: "qwen/qwen3.8-27b", Images: true}, true},
		{"scripted", schema.Role{Agent: "scripted", Model: "none"}, false},
		{"scripted with images: true", schema.Role{Agent: "scripted", Model: "none", Images: true}, false},
		{"an unknown agent", schema.Role{Agent: "nothing", Model: "x", Images: true}, false},
	} {
		if got := ReadsImages(tc.role); got != tc.want {
			t.Errorf("%s: ReadsImages = %v, want %v", tc.name, got, tc.want)
		}
	}
}
