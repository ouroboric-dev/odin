package graphserve

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/graphmap"
	"github.com/ouroboric-dev/odin/internal/runview"
	"github.com/ouroboric-dev/odin/internal/runview/runviewtest"
)

// What the page shows of a run is worked out by watch.js, a script of the page that knows nothing of the browser
// (watch spec §3.10). Its tests run it in Node on the views of the fixture runs and the maps of the packs they pinned,
// built at test time, as the layout tests of slice 1 run layout.js. They skip where node is not installed.

// watchRuns writes, for each fixture run and for a copy of Done cut after five lines with no process, the run's view
// (runview.Build) and the map of the pack it pinned (graphmap.Build) to a folder of the test, as NAME.run.json and
// NAME.view.json, and gives the folder.
func watchRuns(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	write := func(name string, doc any) {
		b, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	runs := map[string]runviewtest.Fixture{}
	for _, name := range fixtureNames {
		runs[name] = fixture(t, name)
	}
	runs["Cut"] = runviewtest.Cut(t, runs["Done"], 5)
	for name, f := range runs {
		v, err := runview.Build(f.Dir)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		write(name+".run.json", v)
		m, err := graphmap.Build(v.Pack.Dir)
		if err != nil {
			t.Fatalf("%s: the map of %s: %v", name, v.Pack.Dir, err)
		}
		write(name+".view.json", m)
	}
	return dir
}

// topLine is what YggWatch.top gives, as the test reads it.
type topLine struct {
	Run, Graph, State, Why, Time, Spend, Last, Stage, Tasks, Asks string
}

// The top line and the pace of the asking (watch spec §3.9 and §3.10, criterion 7). testdata/watch/run.js works every
// figure of the top line out again from each view and its map, at a time 65 s after the run's last line, and checks
// total, every for each state, and top; then this test holds the words top gives each run. The run stopped at a gate
// waits for a person at it, the finished run asks no more, the run killed in a session is interrupted, and the run
// with tasks is at tasks, which is in no stage and is named as its own stage, with one task done, one running and two
// to do.
func TestWatchTopAndEvery(t *testing.T) {
	node := nodeOrSkip(t)
	layout, watch := pageScript(t, "layout.js"), pageScript(t, "watch.js")
	said := checked(t, node, "testdata/watch/run.js", layout, watch, watchRuns(t))
	tops := map[string]topLine{}
	for _, line := range strings.Split(said, "\n") {
		rest, ok := strings.CutPrefix(line, "top ")
		if !ok {
			continue
		}
		name, doc, _ := strings.Cut(rest, " ")
		var top topLine
		if err := json.Unmarshal([]byte(doc), &top); err != nil {
			t.Fatalf("the checker's line of %s: %v", name, err)
		}
		tops[name] = top
	}
	type words struct{ exact, prefix map[string]string }
	for name, w := range map[string]words{
		"Gate": {map[string]string{"Graph": "toy 0.3.0", "State": "waiting for a person", "Why": "It waits at design-gate.", "Spend": "0.00 USD",
			"Last": "last event 1m ago", "Tasks": "", "Asks": "Asks again every 15 s."},
			map[string]string{"Run": "Run 2", "Stage": "Stage: design, for ", "Time": "1m (1m waiting for a person)"}},
		"Done": {map[string]string{"State": "done", "Stage": "", "Tasks": "", "Asks": "The run has ended: the page asks no more."}, nil},
		"Loop": {map[string]string{"Graph": "toy-loop 0.1.0", "State": "waiting for a person", "Why": "It waits at feature-gate."},
			map[string]string{"Stage": "Stage: feature, for "}},
		"Tasks": {map[string]string{"State": "waiting for a person", "Tasks": "Tasks: 1 done · 1 running · 0 blocked · 2 to do (of 4)"},
			map[string]string{"Stage": "Stage: tasks, for "}},
		"Fanout":  {map[string]string{"Why": "It waits at ui-gate."}, map[string]string{"Stage": "Stage: ui, for "}},
		"Resumed": {map[string]string{"State": "done", "Asks": "The run has ended: the page asks no more."}, nil},
		"Cut":     {map[string]string{"State": "interrupted", "Asks": "Asks again every 15 s."}, nil},
	} {
		top, ok := tops[name]
		if !ok {
			t.Errorf("the checker gave no top line of %s", name)
			continue
		}
		fields := map[string]string{"Run": top.Run, "Graph": top.Graph, "State": top.State, "Why": top.Why, "Time": top.Time, "Spend": top.Spend,
			"Last": top.Last, "Stage": top.Stage, "Tasks": top.Tasks, "Asks": top.Asks}
		for field, text := range w.exact {
			if fields[field] != text {
				t.Errorf("%s: top's %s is %q, want %q", name, field, fields[field], text)
			}
		}
		for field, text := range w.prefix {
			if !strings.HasPrefix(fields[field], text) {
				t.Errorf("%s: top's %s is %q, want it to start with %q", name, field, fields[field], text)
			}
		}
	}
}

// A tab left open overnight (watch spec §3.9, review focus 5): the run ends, and the page stops asking; the server is
// stopped, and the page shows the error, keeps the last view and asks again at the same pace. In Node, every gives
// 3 s for a run that runs, 15 s for one that waits, and 0 once the view is done, after which nothing is asked. The
// page's source holds the rest, which no test of Node can drive: refreshFaults.
func TestTheRefreshStopsAndSurvives(t *testing.T) {
	for _, f := range refreshFaults(string(read(t, "page.js"))) {
		t.Error("page.js: " + f)
	}
	const good = `var FIRST_PACE = 15000;
function openRun(id) {
  state.run = { id: id, view: null, plan: null, pace: FIRST_PACE, timer: 0, error: '' };
  refresh();
}
function endRun() {
  clearTimeout(state.run.timer);
  state.run = null;
}
async function refresh() {
  var run = state.run;
  if (!run) return;
  var got = await askRun(run.id);
  if (state.run !== run) return; // the run was left
  if (got.status === 200) {
    run.view = got.doc;
    run.pace = YggWatch.every(got.doc);
  }
  run.error = got.status === 200 ? '' : got.error;
  showRun(run);
  if (run.pace > 0) run.timer = setTimeout(refresh, run.pace);
}
`
	t.Run("accepts the one function that asks again", func(t *testing.T) { expectFaults(t, refreshFaults(good)) })
	for name, c := range map[string]struct{ from, to, want string }{
		"refuses a failed answer that drops the view": {"  run.error = got.status", "  if (got.status !== 200) run.view = null;\n  run.error = got.status",
			"writes a run's view 2 times"},
		"refuses a failed answer that slows the asking": {"  run.error = got.status", "  if (got.status !== 200) run.pace = 60000;\n  run.error = got.status",
			"writes a pace 2 times"},
		"refuses a failed answer that stops the asking": {"  run.error = got.status", "  if (got.status !== 200) return;\n  run.error = got.status",
			"refresh() returns after the answer when the run was not left"},
		"refuses an asking that does not stop at 0": {"if (run.pace > 0) run.timer = setTimeout(refresh, run.pace);", "run.timer = setTimeout(refresh, run.pace || 3000);",
			"refresh() does not hold if (run.pace > 0)"},
		"refuses a second function that asks": {"function endRun() {", "function poll() {\n  askRun(state.run.id);\n}\nfunction endRun() {",
			`askRun( is in "poll()"`},
		"refuses an asking at a pace of its own": {"function endRun() {", "function watchRun() {\n  setInterval(refresh, 3000);\n}\nfunction endRun() {",
			"setInterval(refresh asks at a pace of its own"},
		"refuses a pace not taken from the view":     {"run.pace = YggWatch.every(got.doc);", "run.pace = 3000;", "does not hold run.pace = YggWatch.every(got.doc);"},
		"refuses a first answer that fails for good": {"pace: FIRST_PACE", "pace: 0", "openRun(id) does not hold pace: FIRST_PACE"},
		"refuses a run left with its timer":          {"  clearTimeout(state.run.timer);\n", "", "endRun() does not hold clearTimeout(state.run.timer);"},
	} {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(good, c.from) {
				t.Fatalf("the script of the test does not hold %q", c.from)
			}
			got := refreshFaults(strings.Replace(good, c.from, c.to, 1))
			if !slices.ContainsFunc(got, func(f string) bool { return strings.Contains(f, c.want) }) {
				t.Errorf("want a fault that holds %q, got %q", c.want, got)
			}
		})
	}

	node := nodeOrSkip(t)
	layout, watch := pageScript(t, "layout.js"), pageScript(t, "watch.js")
	checked(t, node, "testdata/watch/run.js", layout, watch, watchRuns(t), "refresh")
}
