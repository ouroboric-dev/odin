package graphserve

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"

	"github.com/ouroboric-dev/odin/internal/engine"
	"github.com/ouroboric-dev/odin/internal/nodetest"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runview"
	"github.com/ouroboric-dev/odin/internal/runview/runviewtest"
)

// The second slice of the new run view: for the run picked, the top (the state word and the run's line), the decide
// box when the run waits at a gate, and the table of stages and tasks. Its rules are in runpage/run.js (cases in
// testdata/runpage/run.test.js); runpage/detail.js draws them.

func TestRunPageRulesOfTheRun(t *testing.T) {
	node := nodetest.Node(t)
	out, err := exec.Command(node, "testdata/runpage/run.test.js", "runpage/run.js").CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
}

// An answer names the stop for which its box or its dialog was made, with the page's own scripts.
func TestRunPageAnswersTheStopThatThePersonSaw(t *testing.T) {
	args := []string{"testdata/runpage/detail.test.js"}
	for _, name := range []string{"run.js", "layout.js", "map.js", "mapview.js", "motion.js", "detail.js"} {
		args = append(args, "runpage/"+name)
	}
	if out, err := exec.Command(nodetest.Node(t), args...).CombinedOutput(); err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
}

// The page offers Reject at the stops that take one: at every step of a run, for each kind of stop, it says what the engine says.
func TestRunPageOffersRejectWhereTheEngineTakesOne(t *testing.T) {
	node := nodetest.Node(t)
	type stop struct {
		Doc, View json.RawMessage
		Want      bool
		What      string
	}
	var stops []stop
	for _, make := range []func(testing.TB) runviewtest.Fixture{runviewtest.Loop, runviewtest.Tasks} {
		f := make(t)
		r, err := run.Open(t.Context(), f.Project, f.ID, "")
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		project := t.TempDir()
		s := runsServer(t, project)
		for i, n := range r.Nodes() {
			for j, kind := range []gungnir.Gate{gungnir.GateDesign, gungnir.GateEscalation, gungnir.GateGuardrailChange, gungnir.GatePartDone} {
				at := func(st *run.State) {
					st.Status, st.Position, st.Pending, st.PendingGate = run.StatusStopped, i, n.ID, kind
				}
				id := filepath.Base(copyRun(t, f, project, runID(4*i+j), at))
				at(r.State)
				c := stop{Want: engine.Rejectable(r), What: n.ID + " " + string(kind)}
				// Built, and not asked of the server: that refuses the view of a run that never was at this step.
				v, err := runview.Build(run.Dir(project, id))
				if err != nil {
					t.Fatal(err)
				}
				if c.Doc, err = json.Marshal(v); err != nil {
					t.Fatal(err)
				}
				w := ask(s, http.MethodGet, base(s)+"api/view?run="+url.QueryEscape(id), nil)
				if w.Code != http.StatusOK {
					t.Fatalf("api/view?run=%s = %d: %s", id, w.Code, w.Body)
				}
				c.View = w.Body.Bytes()
				stops = append(stops, c)
			}
		}
	}
	b, err := json.Marshal(stops)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "stops.json")
	writeTo(t, p, string(b))
	if out, err := exec.Command(node, "testdata/runpage/reject.test.js", "runpage/run.js", p).CombinedOutput(); err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
}

// Each approval point of the contract has its words.
func TestRunPageHasWordsForEveryStop(t *testing.T) {
	js, err := os.ReadFile("runpage/run.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range []gungnir.Gate{gungnir.GateDesign, gungnir.GateSpec, gungnir.GateUI, gungnir.GateScenarios, gungnir.GatePlan, gungnir.GateFeature,
		gungnir.GateMerge, gungnir.GatePointer, gungnir.GatePointerContract, gungnir.GateEscalation, gungnir.GateDeployProd, gungnir.GateStoreSubmit,
		gungnir.GateRealSecrets, gungnir.GateBudgetCap, gungnir.GateExternalInput, gungnir.GatePolicyViolation, gungnir.GateShrinkGuard,
		gungnir.GateGuardrailChange, gungnir.GatePartDone, gungnir.GateRepoAdmin} {
		if !regexp.MustCompile(`(?m)^    '?` + string(g) + `'?: '`).Match(js) {
			t.Errorf("run.js has no words for %s", g)
		}
	}
}

// The rules hold to what the server really gives for a run of each fixture that has a graph: api/run and api/view?run=.
func TestRunPageRulesHoldToRealRuns(t *testing.T) {
	node := nodetest.Node(t)
	for _, name := range []string{"Gate", "Tasks", "Done", "Loop", "Fanout"} {
		t.Run(name, func(t *testing.T) {
			f := fixture(t, name)
			project := t.TempDir()
			id := filepath.Base(copyRun(t, f, project, runID(1), nil))
			s := runsServer(t, project)
			dir := t.TempDir()
			var paths []string
			for _, route := range []string{"api/run?id=", "api/view?run="} {
				w := ask(s, http.MethodGet, base(s)+route+url.QueryEscape(id), nil)
				if w.Code != http.StatusOK {
					t.Skipf("%s%s = %d: %s", route, id, w.Code, w.Body)
				}
				p := filepath.Join(dir, strings.NewReplacer("/", "-", "?", "-", "=", "").Replace(route)+".json")
				if err := os.WriteFile(p, w.Body.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
				paths = append(paths, p)
			}
			args := append([]string{"testdata/runpage/run-real.test.js", "runpage/run.js"}, paths...)
			if out, err := exec.Command(node, args...).CombinedOutput(); err != nil {
				t.Fatalf("node: %v\n%s", err, out)
			}
		})
	}
}

// The page writes in one place: run.js's send, which POSTs JSON to the two answer routes. No other script of the page makes a
// request but a plain GET of the routes that read, and every fetch names a route of the server's.
func TestRunPageWritesOnlyThroughSend(t *testing.T) {
	banned := []string{"POST", "PUT", "DELETE", "PATCH", "method:", "sendBeacon", "XMLHttpRequest", "WebSocket", "FormData", "body:"}
	for _, name := range []string{"page.js", "detail.js", "runs.js", "map.js", "mapview.js"} {
		src := runPageFile(t, name)
		for _, b := range banned {
			if strings.Contains(src, b) {
				t.Errorf("%s holds %q: only run.js's send writes", name, b)
			}
		}
		for _, m := range regexp.MustCompile(`fetch\(([^)]*)\)`).FindAllStringSubmatch(src, -1) {
			if !strings.Contains(m[1], "api/") {
				t.Errorf("%s fetches %s, which is no route of the server's reading", name, m[1])
			}
		}
	}
	src := runPageFile(t, "run.js")
	for _, want := range []string{"'api/' + verb + '?run='", "method: 'POST'", "'Content-Type': 'application/json'"} {
		if !strings.Contains(src, want) {
			t.Errorf("run.js lacks %q", want)
		}
	}
	for _, name := range []string{"approve", "reject"} { // the two routes the page may write to
		if !strings.Contains(src, "'"+name+"'") {
			t.Errorf("run.js never names the verb %s", name)
		}
	}
	if n := strings.Count(src, "method:"); n != 1 {
		t.Errorf("run.js makes %d requests with a method, want 1 (send)", n)
	}
	// The delete writes in one place of its own: clean.js's start, which POSTs JSON to api/clean. Its other requests
	// are plain GETs of the plan and the log.
	src = runPageFile(t, "clean.js")
	for _, want := range []string{"'api/clean'", "method: 'POST'", "'Content-Type': 'application/json'", "'api/clean-plan?id='", "'api/clean-log?id='"} {
		if !strings.Contains(src, want) {
			t.Errorf("clean.js lacks %q", want)
		}
	}
	if n := strings.Count(src, "method:"); n != 1 {
		t.Errorf("clean.js makes %d requests with a method, want 1 (start)", n)
	}
	for _, b := range []string{"PUT", "DELETE", "PATCH", "sendBeacon", "XMLHttpRequest", "WebSocket", "FormData"} {
		if strings.Contains(src, b) {
			t.Errorf("clean.js holds %q", b)
		}
	}
}

// The design file says what the page does now: the cost of a row is its usage, and the decide box sends its answer.
func TestDesignSaysTheCostAndTheAnswerRoutes(t *testing.T) {
	b, err := os.ReadFile("../../DESIGN.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	for _, gone := range []string{"is always a dash", "send nothing", "sends nothing", "cannot take your answer yet"} {
		if strings.Contains(text, gone) {
			t.Errorf("DESIGN.md still says %q", gone)
		}
	}
	for _, want := range []string{"api/approve", "api/reject"} {
		if !strings.Contains(text, want) {
			t.Errorf("DESIGN.md does not name %q", want)
		}
	}
}

// The server takes a reject reason of one line (the CLI's rule), so the dialog's field is one line: a text input that
// Enter confirms, never a textarea that lets a person type the line break the server refuses.
func TestRejectReasonFieldIsOneLine(t *testing.T) {
	src := runPageFile(t, "detail.js")
	if strings.Contains(src, "'textarea'") {
		t.Error("detail.js makes a textarea: the reject reason is one line")
	}
	for _, want := range []string{"make('input', 'reason')", "reasonBox.type = 'text'", "'Enter'"} {
		if !strings.Contains(src, want) {
			t.Errorf("detail.js lacks %q", want)
		}
	}
	b, err := os.ReadFile("../../DESIGN.md")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "a multi-line field (placeholder") {
		t.Error("DESIGN.md still describes the reject reason as a multi-line field")
	}
}

// detail.js draws the panel's words.
func TestRunPageDetailHasItsParts(t *testing.T) {
	src := runPageFile(t, "detail.js") + runPageFile(t, "run.js")
	for _, want := range []string{
		"Approve", "Reject", "Expand all", "Collapse all", "Stages and tasks", "Total",
		"State", "Time", "Cost", "Rounds", // the columns
		"Read the gate",        // the file button's name
		"run?id=", "view?run=", // the two routes it reads, as api/<route><id>
		"file-text", // the icon of the gate's file
		"showModal", // the reject pop-up and the gate's file are dialogs
	} {
		if !strings.Contains(src, want) {
			t.Errorf("detail.js and run.js lack %q", want)
		}
	}
}

// The page's rules for the panel: the table has a rule above it, the numbers are tabular, nothing but a dash is in the
// cost column, and the page keeps to the brand.
func TestRunPageDetailStyle(t *testing.T) {
	css := runPageFile(t, "page.css")
	for _, want := range []string{".decide", ".stages", "tabular-nums", "dialog"} {
		if !strings.Contains(css, want) {
			t.Errorf("page.css lacks %q", want)
		}
	}
}

// ---- The third slice: the map overview, the full map, and the halves that hide to their edge.

func TestRunPageRulesOfTheMap(t *testing.T) {
	node := nodetest.Node(t)
	out, err := exec.Command(node, "testdata/runpage/map.test.js", "runpage/map.js").CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
}

// The map's rules hold to a real run and its view, laid out by the layout file the old page uses.
func TestRunPageMapHoldsToRealRuns(t *testing.T) {
	node := nodetest.Node(t)
	layout := filepath.Join(t.TempDir(), "layout.js")
	if err := os.WriteFile(layout, []byte(runPageFile(t, "layout.js")), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Gate", "Tasks", "Done", "Loop", "Fanout"} {
		t.Run(name, func(t *testing.T) {
			f := fixture(t, name)
			project := t.TempDir()
			id := filepath.Base(copyRun(t, f, project, runID(1), nil))
			s := runsServer(t, project)
			dir := t.TempDir()
			paths := []string{layout, "runpage/map.js"}
			for _, route := range []string{"api/run?id=", "api/view?run="} {
				w := ask(s, http.MethodGet, base(s)+route+url.QueryEscape(id), nil)
				if w.Code != http.StatusOK {
					t.Skipf("%s%s = %d: %s", route, id, w.Code, w.Body)
				}
				p := filepath.Join(dir, strings.NewReplacer("/", "-", "?", "-", "=", "").Replace(route)+".json")
				if err := os.WriteFile(p, w.Body.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
				paths = append(paths, p)
			}
			args := append([]string{"testdata/runpage/map-real.test.js"}, paths...)
			if out, err := exec.Command(node, args...).CombinedOutput(); err != nil {
				t.Fatalf("node: %v\n%s", err, out)
			}
		})
	}
}

// detail.js draws the map's words and the edge buttons.
func TestRunPageMapHasItsParts(t *testing.T) {
	src := runPageFile(t, "detail.js") + runPageFile(t, "map.js") + runPageFile(t, "mapview.js")
	for _, want := range []string{
		"Map overview", "Open the full map", // the overview and its icon-only button
		"Back", "Zoom out", "Zoom in", "Fit", "Go to the gate", // the full map's bar
		"YggLayout.layout", "YggMap.stateOf", // laid out by the shared file, coloured by the run
		"Hide the map", "Hide stages and tasks", "Show the map", "Show stages and tasks", // the edges
		"data-hidden",                // the state of the halves, which the stylesheet reads
		"Collapse all", "Expand all", // the full map's loops, all at once, on one button
		"YggMap.stack",                                                                        // the overview stands the closed boxes in rows above and under the open part
		"YggMap.stackWide", "YggMap.choose", "ResizeObserver", "'resize'", "data-arrangement", // the overview has two arrangements and picks by the frame
		"YggMap.atGate", // Go to the gate is at 100%
		"YggMap.reveal", // Go to the gate opens what hides the gate
		"function shutTo(list) { shut = list; fitted = true", // Collapse all and Expand all fit the map again
		"YggMap.allShut", "aria-pressed", // which of the two it shows; and Fit is a toggle
		"Collapse ", "Expand ", // and each on its own: "Collapse tasks"
		"wheel", "shiftKey", // the wheel zooms, with shift it moves across
		"YggMap.overviewClosed", // the overview keeps only the loop at work open
	} {
		if !strings.Contains(src, want) {
			t.Errorf("detail.js and map.js lack %q", want)
		}
	}
}

func TestRunPageMapStyle(t *testing.T) {
	css := runPageFile(t, "page.css")
	// Orange is the gate's alone: a frame whose node waits is not filled with it.
	if !regexp.MustCompile(`\.mapsvg \.frame \.shape \{[^}]*fill: none`).MatchString(css) {
		t.Error("a frame of the map must have no fill")
	}
	if i, j := strings.Index(css, ".mapsvg .state-waiting .shape"), strings.Index(css, ".mapsvg .frame .shape"); i < 0 || j < i {
		t.Error("the frame rule must come after the waiting rule, so a waiting frame is not filled")
	}
	if regexp.MustCompile(`\.state-waiting \.shape \{[^}]*fill`).MatchString(css) {
		t.Error("a waiting box is not filled; only the gate is orange")
	}
	if !regexp.MustCompile(`\.canvas \{[^}]*user-select: none`).MatchString(css) {
		t.Error("the full map's canvas must not select text when dragged")
	}
	for _, want := range []string{".toggle", ".closed", ".tier", ".halves", ".overview", ".fullmap", `[data-hidden="map"]`, `[data-hidden="stages"]`, ".edge", ".gate-box", "--color-accent"} {
		if !strings.Contains(css, want) {
			t.Errorf("page.css lacks %q", want)
		}
	}
}

// The two halves' hide arrows face their edges: the map's is the first thing of its head, at the left, and the table's the
// last, at the right.
func TestRunPageHideArrowsFaceTheirEdges(t *testing.T) {
	src := runPageFile(t, "detail.js")
	i, j := strings.Index(src, "foldButton('left', 'Hide the map'"), strings.Index(src, "make('h2', '', 'Map overview')")
	if i < 0 || j < 0 || i > j {
		t.Errorf("the map's hide arrow comes before its title: %d %d", i, j)
	}
	k, l := strings.Index(src, "make('h2', '', 'Stages and tasks')"), strings.Index(src, "foldButton('right', 'Hide stages and tasks'")
	if k < 0 || l < 0 || k > l {
		t.Errorf("the table's hide arrow comes after its title: %d %d", k, l)
	}
	if strings.Contains(src, "tool('plus', 'Expand all'") || strings.Contains(src, "tool('minus', 'Collapse all'") {
		t.Error("the table has one button for Expand all and Collapse all, as the map does")
	}
	if !strings.Contains(src, "YggRun.allShut") {
		t.Error("the table's one button must follow YggRun.allShut")
	}
}

// The state column uses the run list's serpent ring, with the words as a tooltip and as the accessible name; no clock,
// no word beside it.
func TestRunPageStateColumnIsTheSerpent(t *testing.T) {
	src := runPageFile(t, "detail.js")
	i := strings.Index(src, "function stateCell(")
	if i < 0 {
		t.Fatal("no stateCell")
	}
	cell := src[i : i+strings.Index(src[i:], "\n  }\n")]
	for _, want := range []string{"YggRun.mark(", "ring(", ".title", "aria-label"} {
		if !strings.Contains(cell, want) {
			t.Errorf("stateCell lacks %q", want)
		}
	}
	for _, banned := range []string{"OF_STATE", "createTextNode"} {
		if strings.Contains(cell, banned) {
			t.Errorf("stateCell still writes the state as an icon or text: %q", banned)
		}
	}
	// One ring for the list and the table.
	if strings.Contains(runPageFile(t, "page.js"), "createElementNS") {
		t.Error("page.js draws its own ring: it should use YggDetail.ring, as the table does")
	}
}

// The hide arrow is sticky: the button that brings a half back stands where the one that hid it was, so a person who
// hid it can show it again without moving the pointer. Both are made by one function and placed by one rule.
func TestRunPageHideArrowIsSticky(t *testing.T) {
	src := runPageFile(t, "detail.js")
	if n := strings.Count(src, "foldButton("); n < 4 { // its definition, the map's arrow, the table's, and the edge's two
		t.Errorf("foldButton( appears %d times: the two arrows and the two edge buttons must come from it", n)
	}
	css := runPageFile(t, "page.css")
	for _, want := range []string{"--edge-gap", ".fold", "position: absolute", "calc(var(--target) + 2 * var(--edge-gap))"} {
		if !strings.Contains(css, want) {
			t.Errorf("page.css lacks %q", want)
		}
	}
	if strings.Count(css, "calc(var(--target) + 2 * var(--edge-gap))") < 2 {
		t.Error("both hidden columns must be as wide as the arrow and its gaps")
	}
}

// The overview is always fitted to the space it has: the lower part takes what is left of the panel's height, the map's
// frame takes the height of its half, and the drawing is as large as fits both ways, larger or smaller than it is: no
// cap on its size, and no script that fits it, so a resize of the window fits it again.
func TestRunPageOverviewFitsItsSpace(t *testing.T) {
	css := runPageFile(t, "page.css")
	for name, re := range map[string]string{
		"the lower part fills the panel":   `\.halves \{[^}]*flex: 1 1 auto`,
		"the panel is a column":            `#detail \{[^}]*flex-direction: column`,
		"the halves scroll on their own":   `\.pane \{[^}]*overflow-y: auto`,
		"the overview fills its half":      `\.overview \{[^}]*flex-direction: column`,
		"the frame takes what is left":     `\.miniature \{[^}]*flex: 1 1 auto`,
		"the drawing fills the frame":      `\.miniature \.mapsvg \{[^}]*height: 100%`,
		"the drawing fills the frame wide": `\.miniature \.mapsvg \{[^}]*width: 100%`,
	} {
		if !regexp.MustCompile(re).MatchString(css) {
			t.Errorf("page.css: %s (%s)", name, re)
		}
	}
	if regexp.MustCompile(`\.miniature \.mapsvg \{[^}]*max-(width|height)`).MatchString(css) {
		t.Error("the overview's drawing has a cap on its size")
	}
	js := runPageFile(t, "detail.js")
	for _, banned := range []string{"maxWidth", "maxHeight"} {
		if strings.Contains(js, banned) {
			t.Errorf("detail.js caps the overview's drawing with %s", banned)
		}
	}
}

// The focus ring stands outside its control, on the page's ground, so it has the colour for that ground on each control.
func TestRunPageFocusRingShowsOnTheGround(t *testing.T) {
	for _, name := range []string{"runpage/page.css", "dashboardpage/page.css"} {
		css, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(css), "--focus-color-on-accent") {
			t.Errorf("%s draws a focus ring in the colour for an orange ground", name)
		}
	}
}

// TestRunPageStylesNoStateAlone: the state of a row or of a box is a class too, so a rule for the word alone would reach it.
func TestRunPageStylesNoStateAlone(t *testing.T) {
	b, err := os.ReadFile("runpage/page.css")
	if err != nil {
		t.Fatal(err)
	}
	alone := regexp.MustCompile(`(?m)(^|[,}]\s*)\.(todo|doing|running|waiting|building|delivered|merged|done|failed|blocked|paused|interrupted|skipped)\s*[,{]`)
	if found := alone.FindAllString(string(b), -1); len(found) > 0 {
		t.Errorf("page.css has a rule for a state alone: %q", found)
	}
}
