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
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/ouroboric-dev/gleipnir/checks"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/uimeasure"
	"github.com/ouroboric-dev/odin/internal/uipage"
)

// The drawing of a screen's prototype pages (spec §4.2, "the measured check"; change ui-design-quality, UI-Q07). The
// rules are Odin's (internal/uimeasure) and the browser is the UI realm's: its pack names in leaf.renders the command
// that draws pages and runs the rules in them. Odin writes the pages of one screen and the rules into a folder of the
// run, which is all the render sandbox holds (run.RenderRunner: no network, no model, no service, no git dir), gives
// the command its job in YGG_RENDER, and reads back each picture and the measure.json by names it built itself. It
// never asks the sandbox what the folder holds: a file nobody asked for is never taken. What it read is kept in the
// run folder with a manifest, so a resume draws nothing again, and the review and the UI gate read the same pictures.
//
// A drawing that fails is no fault of the screen: Odin draws once more, and a second failure is a *drawFailed, never
// a reason for a session. Nothing here decides what a fault does to a screen: the fanout does.
//
// A shell of the outline is drawn the same way, on a page of its own (renderRequest.Shell; fanout_shells.go): one
// page, in light mode at each width with the rules run, and in dark mode for the picture.

const (
	// RendersDir is the folder of the sandbox the draw command writes its pictures and its measure.json to, and
	// RenderOutEnv names it to the command. RenderEnv holds the job, a JSON document (renderJob).
	RendersDir   = "/tmp/ygg-render"
	RenderOutEnv = "YGG_RENDER_OUT"
	RenderEnv    = "YGG_RENDER"

	renderPrefix = "renders"      // the folder of the run's kept drawings: renders/<session key>/<attempt>/
	renderPages  = "pages"        // the folder of the render folder that holds the pages and what they load
	renderRules  = "rules.js"     // the file of the render folder that holds uimeasure.Rules()
	measureName  = "measure.json" // the file the command writes its findings to, beside the pictures

	// A screen is drawn with at most maxRenderStates of its states: maxScreenDraws draws, two for each page and one
	// of dark mode. The protocol lets a job hold 32; Odin never writes one over its own bound.
	maxRenderStates = 6
	maxScreenDraws  = 2*(1+maxRenderStates) + 1
)

// noSandboxToDraw is why a run with no sandbox draws nothing.
const noSandboxToDraw = "this run has no sandbox, and prototype pages are drawn only in one (the sandbox section of factory.yaml)"

// cannotDraw is why a run cannot draw the prototypes of a UI design: no UI realm of the spec's leaves names
// leaf.renders, the realm that does has no stack, or the run has no sandbox. It is known before any screen session.
type cannotDraw struct{ why string }

func (e *cannotDraw) Error() string { return e.why }

// drawFailed is a drawing that failed twice: the command ended badly or ran out of time, a picture is missing or out
// of bounds, or the measure.json is unreadable or refused. It names the screen, or the shell that was drawn alone,
// and the log of the second drawing, from the run folder. It is a failure of the realm's drawing, never a fault of
// the screen or of the shell: a caller tells the two apart by this type, and sends no session back for it.
type drawFailed struct {
	Screen string
	Shell  string // the shell that was drawn alone; "" for a screen
	Log    string
	Err    error
}

func (e *drawFailed) Error() string {
	of := "the screen " + e.Screen
	if e.Shell != "" {
		of = "the shell " + e.Shell
	}
	return fmt.Sprintf("the drawing of %s failed twice: %v (its log is %s)", of, e.Err, e.Log)
}
func (e *drawFailed) Unwrap() error { return e.Err }

// renderer is what draws the screens of one fanout node: the UI realm, its command, and the config of the rules. One
// is built for a run of the node, before any screen session (newRenderer).
type renderer struct {
	fanout string       // the fanout node's id: it names the render sandbox and its folder
	realm  *realm.Realm // the UI realm whose pack names leaf.renders
	check  string       // the name of that check
	argv   []string     // its command
	config []byte       // the config of the rules as the job holds it, a uimeasure.Config as JSON
	basis  string       // the hash of the design input the config and the pages come from
	noLine bool         // the design input sets no character limit of a line: the line rule is off
}

// newRenderer says whether the run can draw the prototypes of fanout node fanout, for a spec whose leaves are leaves:
// it returns what draws them, or a *cannotDraw with the reason. The realm that draws is the first UI realm, in the
// order of the leaves' paths, whose pack names leaf.renders. The config of the rules holds Gungnir's numbers, the
// character limit of a line that the design input's stylesheet sets (none switches that one rule off, and the ledger
// says so) and the target height of its tokens.
func newRenderer(r *run.Run, fanout string, leaves *schema.Leaves) (*renderer, error) {
	d, err := rendererOf(r, fanout, leaves)
	if err != nil {
		return nil, err
	}
	if d.noLine {
		err := r.Log(gungnir.Event{Name: gungnir.EventCheckResult, Node: fanout, Realm: d.realm.Name, Result: d.check + ": the line rule is off",
			Note: "the design input's reference/components.css sets no character limit of a line in ds-page, so no line is measured"})
		if err != nil {
			return nil, err
		}
	}
	return d, nil
}

// rendererOf is newRenderer with no line of the ledger: the node of the outline, which draws the shells with the
// renderer of the fanout before the fanout runs, leaves the saying to the fanout.
func rendererOf(r *run.Run, fanout string, leaves *schema.Leaves) (*renderer, error) {
	uis, _, err := uiRealmsOf(r, leaves)
	if err != nil {
		return nil, err
	}
	if len(uis) == 0 {
		return nil, &cannotDraw{"the spec names no leaf of a UI realm, so no realm draws the prototypes"}
	}
	i := slices.IndexFunc(uis, func(rl *realm.Realm) bool { return rl.Pack.Leaf.Renders != "" })
	if i < 0 {
		names := make([]string, len(uis))
		for j, rl := range uis {
			names[j] = rl.Name
		}
		return nil, &cannotDraw{fmt.Sprintf("the UI realm %s names no leaf.renders in its pack.yaml: the check that draws prototype pages for the rendered check", strings.Join(names, ", "))}
	}
	rl := uis[i]
	d := &renderer{fanout: fanout, realm: rl, check: rl.Pack.Leaf.Renders, argv: rl.Pack.Checks[rl.Pack.Leaf.Renders]}
	switch {
	case len(d.argv) == 0:
		return nil, fmt.Errorf("the realm %s defines no check %s, which its leaf.renders names", rl.Name, d.check)
	case rl.Stack == "":
		return nil, &cannotDraw{fmt.Sprintf("the realm %s names leaf.renders and names no sandbox stack in its pack.yaml, so it has no pinned browser to draw with", rl.Name)}
	case r.Sandbox == nil:
		return nil, &cannotDraw{noSandboxToDraw}
	case r.Setup.Design == nil:
		return nil, errors.New("the run has no design input, and the rendered check reads its numbers from one")
	}
	in := r.Setup.Design
	css, _ := in.File("reference/components.css")
	chars := schema.LineChars(string(css))
	cfg, err := uimeasure.NewConfig(schema.MinSideGap, schema.MinPressableGap, schema.MinLoneLinkHeight, schema.MinBlockGap, float64(chars), in.Target())
	if err != nil {
		return nil, err
	}
	if d.config, err = json.Marshal(cfg); err != nil {
		return nil, err
	}
	d.basis, d.noLine = in.SHA256, chars == 0
	return d, nil
}

// renderDraw is one draw of a job: a page of the pages folder, drawn in a mode at a width into the picture name, with
// the rules run in it or not.
type renderDraw struct {
	Page    string `json:"page"`
	Name    string `json:"name"`
	Width   int    `json:"width"`
	Mode    string `json:"mode"`
	Measure bool   `json:"measure"`
	state   string // the state the page is of; "" is the screen's own page
}

// renderJob is what the draw command reads from YGG_RENDER: where the pages and the rules are in its working folder,
// the config to give the rules, and the draws, in the order of its measure.json.
type renderJob struct {
	Pages  string          `json:"pages"`
	Rules  string          `json:"rules"`
	Config json.RawMessage `json:"config"`
	Draws  []renderDraw    `json:"draws"`
}

// planDraws are the draws of a screen and its states, in the order the pictures are read: the screen's page and then
// each state's, in light mode at each of schema.ReviewWidths() with the rules run, and last the screen's page in dark
// mode at schema.DarkWidth, for the picture only. A screen with more than maxRenderStates states is an error.
func planDraws(screen string, states []string) ([]renderDraw, error) {
	if len(states) > maxRenderStates {
		return nil, fmt.Errorf("the screen %s has %d states, and a screen is drawn with at most %d", screen, len(states), maxRenderStates)
	}
	var draws []renderDraw
	for i, state := range append([]string{""}, states...) {
		page := screen + ".html"
		if i > 0 {
			if state == "" || slices.Contains(states[:i-1], state) {
				return nil, fmt.Errorf("the screen %s lists the state %q twice, or a state with no id", screen, state)
			}
			page = uipage.StatePage(screen, state)
		}
		for _, w := range schema.ReviewWidths() {
			draws = append(draws, renderDraw{Page: page, Name: uimeasure.DrawName(screen, state, schema.ModeLight, w), Width: w, Mode: schema.ModeLight, Measure: true, state: state})
		}
	}
	return append(draws, renderDraw{Page: screen + ".html", Name: uimeasure.DrawName(screen, "", schema.ModeDark, schema.DarkWidth), Width: schema.DarkWidth, Mode: schema.ModeDark}), nil
}

// planShellDraws are the draws of the page of a shell drawn alone, in the order the pictures are read: in light mode
// at each of schema.ReviewWidths() with the rules run, and last in dark mode at schema.DarkWidth, for the picture
// only. The page and the pictures have names that no screen's have (uipage.ShellPage, uimeasure.ShellDrawName).
func planShellDraws(shell string) []renderDraw {
	page := uipage.ShellPage(shell)
	var draws []renderDraw
	for _, w := range schema.ReviewWidths() {
		draws = append(draws, renderDraw{Page: page, Name: uimeasure.ShellDrawName(shell, schema.ModeLight, w), Width: w, Mode: schema.ModeLight, Measure: true})
	}
	return append(draws, renderDraw{Page: page, Name: uimeasure.ShellDrawName(shell, schema.ModeDark, schema.DarkWidth), Width: schema.DarkWidth, Mode: schema.ModeDark})
}

// drawsOf are the draws of what a kept folder or a request is of: the screen with its states, or, when shell is set,
// the shell drawn alone, which has neither.
func drawsOf(screen string, states []string, shell string) ([]renderDraw, error) {
	if shell == "" {
		return planDraws(screen, states)
	}
	if screen != "" || len(states) > 0 {
		return nil, fmt.Errorf("the drawing of the shell %s names the screen %q or a state, and a shell is drawn alone", shell, screen)
	}
	return planShellDraws(shell), nil
}

// job is what the draw command is given for draws: the job and the folder it writes to. A job of no draw, or of more
// than one screen can have, is refused.
func (d *renderer) job(draws []renderDraw) (map[string]string, error) {
	if len(draws) == 0 || len(draws) > maxScreenDraws {
		return nil, fmt.Errorf("the job holds %d draws, and a screen has from 1 to %d", len(draws), maxScreenDraws)
	}
	raw, err := json.Marshal(renderJob{Pages: renderPages, Rules: renderRules, Config: d.config, Draws: draws})
	if err != nil {
		return nil, err
	}
	return map[string]string{RenderEnv: string(raw), RenderOutEnv: RendersDir}, nil
}

// renderRequest asks for the pictures and the verdict of one attempt of one screen, or of one shell drawn alone.
type renderRequest struct {
	Key     string        // the session key of the screen: <body id>-<screen id>; of a shell, shellKey
	Attempt int           // the attempt of the screen's session, from 1; for a shell, that of the outline's session
	Screen  string        // the screen's id
	Shell   string        // the name of a shell, for the drawing of its own page: then there is no screen and no state
	States  []string      // the ids of its states, in the answer's order
	Answer  string        // the SHA-256 of the screen's answer file (outputs/<key>.json); for a shell, of the shell as the outline holds it
	Files   []uipage.File // the pages folder: the page of the screen, of each state, and what they load; or the page of the shell
}

// of names what the request draws, in an error: the screen, or the shell.
func (req renderRequest) of() string {
	if req.Shell != "" {
		return "the shell " + req.Shell
	}
	return "the screen " + req.Screen
}

// renderedFile is a file of the pages folder as it was drawn: its slash path in the folder and its hash.
type renderedFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// renderPlan is a request read: its draws, the names of their pictures, and the files of its pages folder.
type renderPlan struct {
	draws []renderDraw
	names []string
	pages []renderedFile
}

// plan reads req: the key and the attempt name a kept folder, the files are inside the pages folder, each once, and
// they hold the page of every draw.
func (d *renderer) plan(req renderRequest) (*renderPlan, error) {
	if _, err := outputPath(req.Key); err != nil {
		return nil, err
	}
	if req.Attempt < 1 || req.Answer == "" {
		return nil, fmt.Errorf("the drawing of %s needs an attempt from 1 and the hash of its answer", req.Key)
	}
	draws, err := drawsOf(req.Screen, req.States, req.Shell)
	if err != nil {
		return nil, err
	}
	p := &renderPlan{draws: draws}
	held := map[string]bool{}
	for _, f := range req.Files {
		if f.Path == "" || strings.Contains(f.Path, `\`) || !filepath.IsLocal(filepath.FromSlash(f.Path)) || path.Clean(f.Path) != f.Path || held[f.Path] {
			return nil, fmt.Errorf("the pages of %s hold %q, which is no path inside their folder, or is there twice", req.of(), f.Path)
		}
		held[f.Path] = true
		sum := sha256.Sum256(f.Data)
		p.pages = append(p.pages, renderedFile{Path: f.Path, SHA256: hex.EncodeToString(sum[:])})
	}
	for _, dr := range draws {
		if !held[dr.Page] {
			return nil, fmt.Errorf("the pages of %s do not hold %s", req.of(), dr.Page)
		}
		p.names = append(p.names, dr.Name)
	}
	return p, nil
}

// renderRealm is the realm that drew, as a manifest records it.
type renderRealm struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	Stack   string `json:"stack"`
}

// keptFault is a uimeasure.Fault as a manifest holds it.
type keptFault struct {
	Screen  string          `json:"screen"`
	State   string          `json:"state"`
	Shell   string          `json:"shell,omitempty"`
	Rule    string          `json:"rule"`
	Key     string          `json:"key"`
	Element string          `json:"element"`
	What    string          `json:"what"`
	Widths  []int           `json:"widths"`
	Values  map[int]float64 `json:"values"`
	Place   uimeasure.Place `json:"place"`
}

// renderManifest says what a kept folder of one attempt of one screen holds, and what it was drawn from and with: the
// fanout node, the screen and its states, the session key and the attempt; the hash of the screen's answer and of the
// design input (basis); the realm that drew; the hash of the rules, the config as the job held it and the browser as
// the command named it; each file of the pages folder with its hash; the verdict, its reasons and its faults; and
// each picture with its hash, in the order they are read. The manifest of a shell drawn alone names the shell, and no
// screen: its answer is the hash of the shell.
type renderManifest struct {
	Node    string          `json:"node"`
	Screen  string          `json:"screen"`
	States  []string        `json:"states"`
	Shell   string          `json:"shell,omitempty"`
	Key     string          `json:"session"`
	Attempt int             `json:"attempt"`
	Answer  string          `json:"answer_sha256"`
	Basis   string          `json:"basis"`
	Realm   renderRealm     `json:"realm"`
	Rules   string          `json:"rules_sha256"`
	Config  json.RawMessage `json:"config"`
	Browser string          `json:"browser"`
	Pages   []renderedFile  `json:"pages"`
	Passed  bool            `json:"passed"`
	Reasons []string        `json:"reasons"`
	Faults  []keptFault     `json:"faults"`
	Files   []capturedFile  `json:"files"`
}

// renderResult is the measured check's verdict on one attempt of one screen: whether the rules found no fault, the
// faults, each named once, the reasons a session reads for them, and the manifest of what is kept.
type renderResult struct {
	Passed   bool
	Faults   []uimeasure.Fault
	Reasons  []string
	Manifest *renderManifest
}

// ofScreen are the faults that are not of the shell alone: those of the screen's main, and those of the page as a
// whole. uimeasure.Reasons writes the reasons of a list of faults.
func (res *renderResult) ofScreen() []uimeasure.Fault {
	return slices.DeleteFunc(slices.Clone(res.Faults), func(f uimeasure.Fault) bool { return f.Place == uimeasure.InShell })
}

// ofShell are the faults whose every element is of the shell Odin wrote around the prototype.
func (res *renderResult) ofShell() []uimeasure.Fault {
	return slices.DeleteFunc(slices.Clone(res.Faults), func(f uimeasure.Fault) bool { return f.Place != uimeasure.InShell })
}

// result is the verdict a manifest holds. The reasons are written again from the faults, so each is one bounded line
// whatever the file holds.
func (m *renderManifest) result() *renderResult {
	res := &renderResult{Manifest: m, Faults: []uimeasure.Fault{}}
	for _, f := range m.Faults {
		res.Faults = append(res.Faults, uimeasure.Fault(f))
	}
	res.Passed, res.Reasons = len(res.Faults) == 0, reasonsOf(res.Faults)
	return res
}

// reasonsOf is uimeasure.Reasons, as a list that is never nil.
func reasonsOf(faults []uimeasure.Fault) []string {
	return append([]string{}, uimeasure.Reasons(faults)...)
}

// renderKeptDir is where the drawing of attempt of the session key is kept, in the run folder.
func renderKeptDir(r *run.Run, key string, attempt int) string {
	return filepath.Join(r.Dir, renderPrefix, key, strconv.Itoa(attempt))
}

// renderScreen is the verdict of the measured check on a screen's attempt: the one that was kept, when it was drawn
// from this request with this renderer, and otherwise a new drawing.
func renderScreen(ctx context.Context, r *run.Run, d *renderer, req renderRequest) (*renderResult, error) {
	if res, err := keptRender(r, d, req); err == nil {
		return res, nil
	}
	return drawScreen(ctx, r, d, req)
}

// keptRender reads the verdict that was kept for req, with no drawing. It is an error, and the screen is drawn
// again, when the kept folder is not whole (a picture that is missing or changed, a file the manifest does not name)
// or was drawn from something else: another answer, other pages, another design input, another realm, other rules or
// another config.
func keptRender(r *run.Run, d *renderer, req renderRequest) (*renderResult, error) {
	p, err := d.plan(req)
	if err != nil {
		return nil, err
	}
	of := fmt.Sprintf("%s, attempt %d", req.Key, req.Attempt)
	m, _, err := readKeptDir(renderKeptDir(r, req.Key, req.Attempt), of, func(m *renderManifest) ([]capturedFile, error) {
		if why := d.differs(m, req, p); why != "" {
			return nil, fmt.Errorf("the kept drawing of %s %s", of, why)
		}
		return m.Files, nil
	})
	if err != nil {
		return nil, err
	}
	return m.result(), nil
}

// differs says how the manifest m is not that of req drawn by d, or "".
func (d *renderer) differs(m *renderManifest, req renderRequest, p *renderPlan) string {
	faults := make([]uimeasure.Fault, len(m.Faults))
	for i, f := range m.Faults {
		faults[i] = uimeasure.Fault(f)
	}
	switch {
	case m.Node != d.fanout || m.Key != req.Key || m.Attempt != req.Attempt || m.Screen != req.Screen || m.Shell != req.Shell || !slices.Equal(m.States, req.States):
		return "is of another screen, shell or attempt"
	case m.Answer != req.Answer:
		return "is of another answer of the screen, or of a shell that changed"
	case !slices.Equal(m.Pages, p.pages):
		return "was drawn from other pages"
	case m.Basis != d.basis:
		return "is of another design input"
	case m.Realm != d.realmRef():
		return "was drawn by another realm, or another version of it"
	case m.Rules != uimeasure.RulesHash():
		return "was measured with other rules"
	case !sameJSON(m.Config, d.config):
		return "was measured with another config"
	case !slices.Equal(pictureNamesOf(m.Files), p.names):
		return "does not hold the pictures of " + req.of()
	case m.Passed != (len(faults) == 0) || !slices.Equal(m.Reasons, uimeasure.Reasons(faults)):
		return "holds a verdict that is not that of its faults"
	}
	return ""
}

func (d *renderer) realmRef() renderRealm {
	return renderRealm{Name: d.realm.Name, Version: d.realm.Version, SHA256: d.realm.Hash, Stack: d.realm.Stack}
}

func pictureNamesOf(files []capturedFile) []string {
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = f.Name
	}
	return names
}

// sameJSON says whether a and b are one JSON document, whatever their white space.
func sameJSON(a, b []byte) bool {
	var x, y bytes.Buffer
	return json.Compact(&x, a) == nil && json.Compact(&y, b) == nil && bytes.Equal(x.Bytes(), y.Bytes())
}

// renderLocks holds one lock for each render folder. A render sandbox holds the pages of one screen, and a command
// that ends kills every process of its container, so one sandbox draws one screen at a time.
var renderLocks sync.Map

func renderLock(dir string) *sync.Mutex {
	mu, _ := renderLocks.LoadOrStore(dir, &sync.Mutex{})
	return mu.(*sync.Mutex)
}

// drawScreen draws the pages of req in the render sandbox and keeps what it read: the pictures and the manifest,
// under the session key and the attempt, in place of what an earlier drawing of the attempt kept. A screen with
// faults is kept too, as refused. A drawing that fails is made once more, and the second failure is a *drawFailed
// that keeps nothing. In a parallel fanout the command runs with the lock of the run's state let go (released), and
// one drawing at a time.
func drawScreen(ctx context.Context, r *run.Run, d *renderer, req renderRequest) (*renderResult, error) {
	p, err := d.plan(req)
	if err != nil {
		return nil, err
	}
	env, err := d.job(p.draws)
	if err != nil {
		return nil, err
	}
	runner, err := r.RenderRunner(ctx, d.fanout, d.realm)
	if err != nil {
		return nil, sandboxStart(err)
	}
	if runner == nil {
		return nil, &cannotDraw{noSandboxToDraw}
	}
	runner = envRunner{runner, env}
	for try := 1; ; try++ {
		rel := path.Join("logs", fmt.Sprintf("%s-%d-%s-%d.log", req.Key, req.Attempt, d.check, try))
		var (
			got      map[string][]byte
			measured uimeasure.Measure
			why, own error
		)
		released(ctx, func() {
			got, measured, why, own = d.drawOnce(ctx, r, runner, req, p, filepath.Join(r.Dir, filepath.FromSlash(rel)))
		})
		switch {
		case own != nil:
			return nil, own
		case why == nil:
			return d.keep(r, req, p, got, measured)
		}
		ev := gungnir.Event{Name: gungnir.EventCheckResult, Node: req.Key, Attempt: req.Attempt, Realm: d.realm.Name,
			Result: d.check + ": the drawing failed, and is drawn once more", Note: firstLine(why.Error()) + "; its log is " + rel}
		if try == 2 {
			ev.Result = d.check + ": the drawing failed twice"
		}
		if err := r.Log(ev); err != nil {
			return nil, err
		}
		if try == 2 {
			return nil, &drawFailed{Screen: req.Screen, Shell: req.Shell, Log: rel, Err: why}
		}
	}
}

// drawOnce writes the render folder, runs the draw command in the sandbox and reads back each picture and the
// measure.json, by name and within the capture rung's bounds. why says how the drawing failed: the command, a file or
// a refused result. own is Odin's own failure, or the context's end. It holds the lock of the render folder.
func (d *renderer) drawOnce(ctx context.Context, r *run.Run, runner gungnir.Runner, req renderRequest, p *renderPlan, logPath string) (got map[string][]byte, measured uimeasure.Measure, why, own error) {
	dir := r.RenderDir(d.fanout)
	mu := renderLock(dir)
	mu.Lock()
	defer mu.Unlock()
	if err := writeRenderFolder(dir, req.Files); err != nil {
		return nil, measured, nil, fmt.Errorf("writing the pages of %s to draw them: %w", req.of(), err)
	}
	spec := checks.Spec{Name: d.check, Argv: d.argv, Timeout: ExecTimeout, Typed: true,
		ReadDir: RendersDir, ReadFiles: append(slices.Clone(p.names), measureName), MaxFile: maxPicture, MaxTotal: maxPictures}
	res, err := checks.Run(ctx, runner, spec, logPath)
	switch {
	case err != nil && ctx.Err() != nil:
		return nil, measured, nil, ctx.Err()
	case err != nil:
		return nil, measured, err, nil
	case res.TimedOut:
		return nil, measured, fmt.Errorf("check %s timed out after %s%s", d.check, ExecTimeout, renderLine(res.Tail)), nil
	case !res.Passed:
		return nil, measured, fmt.Errorf("check %s ended with exit status %d%s", d.check, res.ExitCode, renderLine(res.Tail)), nil
	}
	for _, name := range p.names {
		data, ok := res.Files[name]
		if !ok {
			return nil, measured, fmt.Errorf("the picture %s is missing", name), nil
		}
		if _, _, err := pictureSize(data); err != nil {
			return nil, measured, fmt.Errorf("the picture %s %v", name, err), nil
		}
	}
	if measured, err = uimeasure.Decode(bytes.NewReader(res.Files[measureName]), p.names); err != nil {
		return nil, measured, err, nil
	}
	for i, dr := range measured.Draws {
		if dr.Target != p.draws[i].Page {
			return nil, measured, fmt.Errorf("measure.json says the draw %s is of %s, and it was asked of %s", dr.Name, strconv.Quote(firstLine(dr.Target)), p.draws[i].Page), nil
		}
	}
	return res.Files, measured, nil, nil
}

// renderLine is what the draw command said of its failure, to follow the exit status in an error: the last line of
// its output that starts with "render: ", as one bounded line after a colon, or "" when it wrote none.
func renderLine(tail string) string {
	lines := strings.Split(strings.ToValidUTF8(tail, "�"), "\n")
	for _, line := range slices.Backward(lines) {
		if line = strings.TrimSpace(line); strings.HasPrefix(line, "render: ") {
			return ": " + firstLine(line)
		}
	}
	return ""
}

// writeRenderFolder makes dir, the folder the render sandbox mounts, hold the pages folder with files and the rules,
// and nothing else. The folder itself stays: the sandbox holds it. What a command left in it goes first, a link
// without what it points to.
func writeRenderFolder(dir string, files []uipage.File) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	for _, f := range files {
		p := filepath.Join(dir, renderPages, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, f.Data, 0o644); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(dir, renderRules), uimeasure.Rules(), 0o644)
}

// keep keeps a drawing that was read whole: the pictures and the manifest, with the verdict of the rules. It returns
// the verdict as it reads back from the kept folder, which is what a resume gets.
func (d *renderer) keep(r *run.Run, req renderRequest, p *renderPlan, got map[string][]byte, measured uimeasure.Measure) (*renderResult, error) {
	faults := uimeasure.Merge(measured.Draws)
	m := &renderManifest{Node: d.fanout, Screen: req.Screen, States: append([]string{}, req.States...), Shell: req.Shell, Key: req.Key, Attempt: req.Attempt,
		Answer: req.Answer, Basis: d.basis, Realm: d.realmRef(), Rules: uimeasure.RulesHash(), Config: d.config, Browser: measured.Browser,
		Pages: p.pages, Passed: len(faults) == 0, Reasons: reasonsOf(faults), Faults: []keptFault{}}
	for _, f := range faults {
		m.Faults = append(m.Faults, keptFault(f))
	}
	for _, name := range p.names {
		w, h, err := pictureSize(got[name])
		if err != nil {
			return nil, fmt.Errorf("the picture %s %v", name, err)
		}
		sum := sha256.Sum256(got[name])
		m.Files = append(m.Files, capturedFile{Name: name, SHA256: hex.EncodeToString(sum[:]), Bytes: len(got[name]), Width: w, Height: h})
	}
	if err := writeKept(renderKeptDir(r, req.Key, req.Attempt), m, m.Files, got); err != nil {
		return nil, err
	}
	verdict := "passed"
	if n := len(faults); n == 1 {
		verdict = "1 fault"
	} else if n > 1 {
		verdict = strconv.Itoa(n) + " faults"
	}
	err := r.Log(gungnir.Event{Name: gungnir.EventCheckResult, Node: req.Key, Attempt: req.Attempt, Realm: d.realm.Name,
		Result: fmt.Sprintf("%s: kept %d pictures, %s", d.check, len(m.Files), verdict),
		Note:   "in " + path.Join(renderPrefix, req.Key, strconv.Itoa(req.Attempt), manifestName)})
	if err != nil {
		return nil, err
	}
	return keptRender(r, d, req)
}

// renderPicture is one kept picture of a screen, or of a shell drawn alone: its name, where it is in the run folder,
// what it shows, and its bytes as they were checked against the manifest.
type renderPicture struct {
	Name   string
	Path   string
	Screen string // "" for a picture of a shell drawn alone, which the manifest names
	State  string // "" is the screen's own page
	Mode   string
	Width  int
	Data   []byte
}

// renderPictures lists the pictures that the attempt of the session key kept, in the order the review and the UI gate
// read them: the screen and then each state at 390 and 1280 pixels in light mode, and last the screen at 390 pixels
// in dark mode. Of a shell drawn alone they are its page at the same widths and in the same order. Each picture is checked against the manifest's hash, as a reviewer's screenshots are: a kept folder
// with a picture that is missing or changed, or with a file the manifest does not name, gives none.
func renderPictures(r *run.Run, key string, attempt int) (*renderManifest, []renderPicture, error) {
	if _, err := outputPath(key); err != nil || attempt < 1 {
		return nil, nil, fmt.Errorf("%q, attempt %d, names no kept drawing", key, attempt)
	}
	dir, of := renderKeptDir(r, key, attempt), fmt.Sprintf("%s, attempt %d", key, attempt)
	var draws []renderDraw
	m, got, err := readKeptDir(dir, of, func(m *renderManifest) ([]capturedFile, error) {
		var err error
		if draws, err = drawsOf(m.Screen, m.States, m.Shell); err != nil {
			return nil, err
		}
		if !slices.EqualFunc(draws, m.Files, func(d renderDraw, f capturedFile) bool { return d.Name == f.Name }) {
			return nil, fmt.Errorf("the kept drawing of %s does not hold the pictures of %s", of, renderRequest{Screen: m.Screen, Shell: m.Shell}.of())
		}
		return m.Files, nil
	})
	if err != nil {
		return nil, nil, err
	}
	pictures := make([]renderPicture, len(draws))
	for i, dr := range draws {
		pictures[i] = renderPicture{Name: dr.Name, Path: filepath.Join(dir, dr.Name), Screen: m.Screen, State: dr.state, Mode: dr.Mode, Width: dr.Width, Data: got[dr.Name]}
	}
	return m, pictures, nil
}
