package graphserve

import (
	"io/fs"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/nodetest"
)

// The fourth slice of the new run view: the Motion switch, the turn of each run's ring, and the dot of the favicon.
// The rules are in runs.js and motion.js (cases run by node); these tests hold what the files and the page must say.

func TestRunPageRulesOfTheMotionSwitch(t *testing.T) {
	node := nodetest.Node(t)
	out, err := exec.Command(node, "testdata/runpage/motion.test.js", "runpage/motion.js").CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
}

// The Motion switch is in the settings, under Mode, and is a switch of its own: one for all motion.
func TestRunPageSettingsHaveTheMotionSwitch(t *testing.T) {
	html := pageOf(t, runPageServer(t))
	mode, motion := strings.Index(html, `id="mode-label"`), strings.Index(html, `id="motion-label"`)
	if mode < 0 || motion < 0 || motion < mode {
		t.Fatalf("the Motion switch must come after Mode in the settings (Mode at %d, Motion at %d)", mode, motion)
	}
	if !regexp.MustCompile(`<input[^>]*type="checkbox"[^>]*role="switch"[^>]*name="motion"|<input[^>]*name="motion"[^>]*role="switch"`).MatchString(html) {
		t.Error(`the settings lack <input type="checkbox" role="switch" name="motion">`)
	}
	if n := strings.Count(html, `name="motion"`); n != 1 {
		t.Errorf("there are %d motion switches, want one for all motion", n)
	}
	if !strings.Contains(html, `id="motion-note"`) {
		t.Error("the settings lack the note that says a system asking for reduced motion wins")
	}
	// motion.js runs in the head, before the body, so nothing moves before the choice is applied.
	head := html[:strings.Index(html, "</head>")]
	if !strings.Contains(head, `src="a/motion.js"`) {
		t.Error("motion.js must load in the head, not deferred")
	}
}

// A ring turns once, for 700 ms, and nothing moves with Motion off or reduced motion asked for.
func TestRunPageStyleTurnsTheRingOnce(t *testing.T) {
	css := runPageFile(t, "page.css")
	if !regexp.MustCompile(`@keyframes\s+turn\s*\{[^}]*rotate\(360deg\)`).MatchString(css) {
		t.Error("page.css has no @keyframes turn that makes one full turn")
	}
	m := regexp.MustCompile(`\.ring\.turn\s*\{([^}]*)\}`).FindStringSubmatch(css)
	if m == nil {
		t.Fatal("page.css has no .ring.turn rule")
	}
	if !strings.Contains(m[1], "700ms") || !regexp.MustCompile(`\b1\b`).MatchString(strings.ReplaceAll(m[1], "700ms", "")) || strings.Contains(m[1], "infinite") {
		t.Errorf(".ring.turn must run 700ms, once: %q", m[1])
	}
	if !regexp.MustCompile(`html\[data-motion="off"\][^{]*\{[^}]*animation:\s*none`).MatchString(css) {
		t.Error(`page.css does not stop animation under html[data-motion="off"]`)
	}
	if !regexp.MustCompile(`html\[data-motion="off"\][^{]*\{[^}]*transition:\s*none`).MatchString(css) {
		t.Error(`page.css does not stop transitions under html[data-motion="off"]`)
	}
	reduced := css[strings.Index(css, "@media (prefers-reduced-motion: reduce)"):]
	if !strings.Contains(reduced, "animation: none") {
		t.Error("with no script, a system that asks for reduced motion must still stop the turn")
	}
}

// One file per state beside the favicon; favicon.svg and every other logo file stay as they are.
func TestRunPageFaviconDots(t *testing.T) {
	tokens := runPageFile(t, "tokens.css")
	colour := func(name string) (light, dark string) {
		all := regexp.MustCompile(`--color-`+name+`:\s*(#[0-9A-Fa-f]{6});`).FindAllStringSubmatch(tokens, -1)
		if len(all) < 2 {
			t.Fatalf("tokens.css has no light and dark --color-%s", name)
		}
		return all[0][1], all[1][1]
	}
	base := runPageFile(t, "logo/favicon.svg")
	if base != string(read(t, "logo/favicon.svg")) {
		t.Error("runpage/logo/favicon.svg differs from the old page's: the favicon is the founder's trademark and stays as it is")
	}
	for _, c := range []struct{ state, token string }{{"failed", "crit"}, {"waiting", "accent"}, {"done", "ok"}} {
		svg := runPageFile(t, "logo/favicon-"+c.state+".svg")
		light, dark := colour(c.token)
		// The dot's rule is added at the end of the favicon's own style; its drawing and its rules are kept as they are.
		rules, drawing, _ := strings.Cut(strings.TrimSuffix(strings.TrimSpace(base), "</svg>"), "</style>")
		if !strings.HasPrefix(svg, rules) || !strings.Contains(svg, "</style>"+drawing) {
			t.Errorf("favicon-%s.svg does not keep the favicon's own drawing and rules", c.state)
		}
		if !regexp.MustCompile(`<circle[^>]*cx="16"[^>]*cy="16"[^>]*r="5"|<circle[^>]*r="5"[^>]*cx="16"[^>]*cy="16"`).MatchString(svg) {
			t.Errorf("favicon-%s.svg has no dot of 10 units, centred in the ring", c.state)
		}
		if !strings.Contains(svg, light) || !strings.Contains(svg, "prefers-color-scheme") || !strings.Contains(svg, dark) {
			t.Errorf("favicon-%s.svg lacks the %s token's light %s and dark %s", c.state, c.token, light, dark)
		}
		for _, bad := range []string{"<animate", "<script", "@keyframes", "animation", "data:", "<image", "opacity"} {
			if strings.Contains(svg, bad) {
				t.Errorf("favicon-%s.svg holds %q: the icon is a still drawing", c.state, bad)
			}
		}
	}
	// No file for running or paused: they have no dot. And the icon file that was there is the old page's.
	for _, f := range []string{"favicon.ico"} {
		if runPageFile(t, "logo/"+f) != string(read(t, "logo/"+f)) {
			t.Errorf("logo/%s differs from the old page's", f)
		}
	}
	if _, err := fs.Stat(Assets(), "logo/favicon-paused.svg"); err == nil {
		t.Error("a paused run has no dot, so it has no file")
	}
}

// The page swaps the icon's href with the rules of runs.js, and reads the motion's rules from motion.js.
func TestRunPageSwapsTheIcon(t *testing.T) {
	js := runPageFile(t, "page.js")
	for _, want := range []string{"YggRuns.dot(", "YggRuns.icon(", "YggRuns.flashes(", "YggRuns.turned(", "YggMotion.on()", "visibilitychange"} {
		if !strings.Contains(js, want) {
			t.Errorf("page.js does not use %s", want)
		}
	}
	if !strings.Contains(pageOf(t, runPageServer(t)), `id="tab-icon"`) {
		t.Error("the svg icon link has no id the page can swap")
	}
}

// The words of each row count on a clock of the page, every second, and start again at 0 on a new update: the rows are
// written in place, since drawing the list again would restart a turn and take the focus.
func TestRunPageRowsCountEachSecond(t *testing.T) {
	js := runPageFile(t, "page.js")
	for _, want := range []string{"YggRuns.since(", "TICK = 1000", "setInterval(tickWords, TICK)"} {
		if !strings.Contains(js, want) {
			t.Errorf("page.js lacks %s", want)
		}
	}
	m := regexp.MustCompile(`function tickWords\(\) \{([\s\S]*?)\n  \}`).FindStringSubmatch(js)
	if m == nil {
		t.Fatal("page.js has no tickWords")
	}
	if strings.Contains(m[1], "show(") || strings.Contains(m[1], "replaceChildren") {
		t.Error("tickWords draws the list again; it must write the words in place")
	}
}

// The panel of the picked run is read when the list says its run changed, and at a slow backstop; no other run's panel is
// read, and there is no loop of the panel's own at 15 s.
func TestRunPagePanelFollowsTheList(t *testing.T) {
	js := runPageFile(t, "page.js")
	for _, want := range []string{"YggRuns.needsRead(", "BACKSTOP = 60000", "setInterval(backstop, BACKSTOP)"} {
		if !strings.Contains(js, want) {
			t.Errorf("page.js lacks %s", want)
		}
	}
	if strings.Contains(js, "detailTick") {
		t.Error("page.js still has the panel's own loop (detailTick)")
	}
	m := regexp.MustCompile(`function backstop\(\) \{([\s\S]*?)\n  \}`).FindStringSubmatch(js)
	if m == nil || !strings.Contains(m[1], "picked") {
		t.Error("the backstop must read only the picked run")
	}
	d := runPageFile(t, "detail.js")
	if !regexp.MustCompile(`refresh: function \(\) \{ return load\(\); \}`).MatchString(d) || !strings.Contains(d, "return true;") {
		t.Error("detail.js must say whether a read succeeded, so the page keeps the old key when it did not")
	}
}

// The stages and tasks table and the map: a ring turns once when what it stands for changed while it runs. A row that is open
// gives its ring to the rows under it; a loop on the map has a ring of its own.
func TestRunPageTableAndMapRingsTurn(t *testing.T) {
	d := runPageFile(t, "detail.js")
	for _, want := range []string{"YggRun.stamps(", "YggRun.changed(", "YggRun.ringShown(", "YggMap.loopStamps(", "YggMotion.on()"} {
		if !strings.Contains(d, want) {
			t.Errorf("detail.js lacks %s", want)
		}
	}
	if strings.Contains(d, "turnNow") || strings.Contains(d, "YggRun.wrote(") {
		t.Error("detail.js still turns every running row with the run's last line; each row turns with its own stamp")
	}
	if strings.Count(d, "turn: ") < 2 {
		t.Error("detail.js must give the overview and the full map the loops that turn")
	}
	v := runPageFile(t, "mapview.js")
	for _, want := range []string{"mapring", "opts.turn", "YggRun.mark("} {
		if !strings.Contains(v, want) {
			t.Errorf("mapview.js lacks %s: a loop on the map has a serpent ring", want)
		}
	}
	css := runPageFile(t, "page.css")
	m := regexp.MustCompile(`\.mapring\.turn\s*\{([^}]*)\}`).FindStringSubmatch(css)
	if m == nil || !strings.Contains(m[1], "animation: turn 700ms") {
		t.Error("page.css has no .mapring.turn that makes the same turn of 700 ms")
	}
	if !regexp.MustCompile(`\.mapring\s*\{[^}]*transform-box:\s*fill-box[^}]*transform-origin:\s*center|\.mapring\s*\{[^}]*transform-origin:\s*center[^}]*transform-box:\s*fill-box`).MatchString(css) {
		t.Error("the ring on the map must turn on its own centre (transform-box: fill-box)")
	}
}

// The table indents each level of the breakdown: a stage or a task's step is at depth 1 or 2, and a loop's parts under a task's
// step at depth 3.
func TestRunPageTableIndentsDeepRows(t *testing.T) {
	css := runPageFile(t, "page.css")
	for _, depth := range []string{"1", "2", "3", "4"} {
		if !strings.Contains(css, `.stages .name[data-depth="`+depth+`"]`) {
			t.Errorf("page.css has no indent for depth %s of the table", depth)
		}
	}
}

// The rings are the founder's serpent drawings (serpent.js), open or closed, not circles.
func TestRunPageRingsAreTheSerpent(t *testing.T) {
	for _, f := range []string{"detail.js", "mapview.js"} {
		js := runPageFile(t, f)
		if !strings.Contains(js, "SERPENT.closed") || !strings.Contains(js, "SERPENT.open") {
			t.Errorf("%s does not draw its ring from SERPENT", f)
		}
	}
	if !regexp.MustCompile(`(?s)\nvar SERPENT = \{\n\s+open: '[^']+',\n\s+closed: '[^']+',\n\s+head: '[^']+'\n\};`).MatchString(runPageFile(t, "serpent.js")) {
		t.Error("serpent.js holds no SERPENT with its three drawings")
	}
}
