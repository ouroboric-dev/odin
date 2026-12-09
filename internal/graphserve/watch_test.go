package graphserve

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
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
	MS                                                            struct {
		Stage     *int64 `json:"stage"`
		StageWait int64  `json:"stageWait"`
	} `json:"ms"`
}

// spanWords is a time in the page's words, as spec §3.10's example writes them: seconds under a minute, then minutes,
// hours and days.
func spanWords(ms int64) string {
	s := max(ms, 0) / 1000
	switch {
	case s < 60:
		return fmt.Sprintf("%d s", s)
	case s < 3600:
		return fmt.Sprintf("%dm", s/60)
	case s < 86400:
		return fmt.Sprintf("%dh %dm", s/3600, s/60%60)
	}
	return fmt.Sprintf("%dd %dh", s/86400, s/3600%24)
}

// stageOfView works out, from a run view alone, the time and the wait of a stage at now, in milliseconds as the page
// reads a date (to the millisecond): from the earliest first of its nodes to now, since one of them still runs, or to
// the latest last; the wait is the totals of its gates, and the wait under way at a gate of the run that is none of
// them (ruling 10).
func stageOfView(t *testing.T, v schema.RunView, now int64, ids, gates []string) (ms, wait int64) {
	t.Helper()
	first, last, runs := int64(-1), int64(-1), false
	total := func(tm schema.RunViewTime) int64 {
		if tm.Since == nil {
			return tm.MS
		}
		return tm.MS + max(0, now-tm.Since.UnixMilli())
	}
	for _, n := range v.Nodes {
		if !slices.Contains(ids, n.ID) {
			continue
		}
		if n.First != nil && (first < 0 || n.First.UnixMilli() < first) {
			first = n.First.UnixMilli()
		}
		if n.Last != nil && n.Last.UnixMilli() > last {
			last = n.Last.UnixMilli()
		}
		runs = runs || n.Time.Since != nil
		if slices.Contains(gates, n.ID) {
			wait += total(n.Time)
		}
	}
	if first < 0 {
		t.Fatalf("no node of %v has started", ids)
	}
	if v.Waiting != nil && !slices.Contains(gates, v.Waiting.Node) {
		wait += max(0, now-v.Waiting.Since.UnixMilli())
	}
	if runs {
		return now - first, wait
	}
	return last - first, wait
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
	dir := watchRuns(t)
	said := checked(t, node, "testdata/watch/run.js", layout, watch, dir)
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
			map[string]string{"Run": "Run 2", "Time": "1m (1m waiting for a person)"}},
		"Done": {map[string]string{"State": "done", "Stage": "", "Tasks": "", "Asks": "The run has ended: the page asks no more."}, nil},
		"Loop": {map[string]string{"Graph": "toy-loop 0.1.0", "State": "waiting for a person", "Why": "It waits at feature-gate."},
			nil},
		"Tasks": {map[string]string{"State": "waiting for a person", "Tasks": "Tasks: 1 done · 1 running · 0 blocked · 2 to do (of 4)"},
			nil},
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

	// The stage line of three runs, worked out here from the view alone, to the millisecond: the stage design of Gate
	// and feature of Loop, each with the wait at its gate, and tasks of Tasks, which no stage holds, with the wait at
	// the gate of its second task, which is in the body of tasks (ruling 10).
	for name, c := range map[string]struct {
		stage      string
		ids, gates []string
	}{
		"Gate":  {"design", []string{"design", "design-gate"}, []string{"design-gate"}},
		"Loop":  {"feature", []string{"build", "feature-gate"}, []string{"feature-gate"}},
		"Tasks": {"tasks", []string{"tasks"}, nil},
	} {
		b, err := os.ReadFile(filepath.Join(dir, name+".run.json"))
		if err != nil {
			t.Fatal(err)
		}
		var v schema.RunView
		if err := json.Unmarshal(b, &v); err != nil {
			t.Fatal(err)
		}
		ms, wait := stageOfView(t, v, v.Run.LastEvent.UnixMilli()+65000, c.ids, c.gates)
		want := "Stage: " + c.stage + ", for " + spanWords(ms) + " (" + spanWords(wait) + " waiting for a person)"
		top := tops[name]
		if top.Stage != want {
			t.Errorf("%s: top's stage is %q, want %q", name, top.Stage, want)
		}
		if top.MS.Stage == nil || *top.MS.Stage != ms || top.MS.StageWait != wait {
			t.Errorf("%s: top's stage is %v ms with a wait of %d ms, want %d ms and %d ms", name, top.MS.Stage, top.MS.StageWait, ms, wait)
		}
	}
}

// runMark is a mark of YggWatch.marks, as the test reads it.
type runMark struct {
	State string `json:"state"`
	Time  *int64 `json:"time"`
	Wait  *int64 `json:"wait"`
	Sent  int    `json:"sent"`
	Words string `json:"words"`
}

// The run on the map (watch spec §3.10, criterion 15): every box of the layout of each fixture run's pack has a mark,
// with every stage and frame closed and with every one open. testdata/watch/run.js checks YggWatch.marks on each run
// against the rules, which it works out again from the view (a node's state and time, a box with no node of its own,
// the body of a foreach and the task it shows, a frame and a stage in the order of spec §3.4, a stage's time and wait,
// the words, and the gates from the kinds of the open layout), that a mark moves no box of the layout, that a loop that
// passed at once is no wait, and the order of a mark's words (ruling 11); then this test holds what the marks of the
// fixtures are: the gate that waits, a stage's time and wait worked out here from the view alone, the gate a person
// sent back once,
// the loop that passed in its second attempt, the node that returned the work, the tasks and the task their body
// shows, picked or doing or none, the run killed in a session with its stages done and skipped.
func TestMarksOfEachFixtureRun(t *testing.T) {
	node := nodeOrSkip(t)
	layout, watch := pageScript(t, "layout.js"), pageScript(t, "watch.js")
	dir := watchRuns(t)
	said := checked(t, node, "testdata/watch/run.js", layout, watch, dir, "marks")
	marks := map[string]map[string]runMark{} // by "NAME WAY TASK", then by the id of a box
	for _, line := range strings.Split(said, "\n") {
		rest, ok := strings.CutPrefix(line, "marks ")
		if !ok {
			continue
		}
		parts := strings.SplitN(rest, " ", 4)
		if len(parts) != 4 {
			t.Fatalf("the checker's line %q", line)
		}
		var got map[string]runMark
		if err := json.Unmarshal([]byte(parts[3]), &got); err != nil {
			t.Fatalf("the checker's line of %s: %v", parts[0], err)
		}
		marks[strings.Join(parts[:3], " ")] = got
	}
	for _, name := range append(slices.Clone(fixtureNames), "Cut") {
		for _, way := range []string{"open", "closed"} {
			if len(marks[name+" "+way+" -"]) == 0 {
				t.Errorf("the checker gave no marks of %s with everything %s", name, way)
			}
		}
	}
	views := map[string]schema.RunView{}
	for _, name := range []string{"Gate", "Loop"} {
		b, err := os.ReadFile(filepath.Join(dir, name+".run.json"))
		if err != nil {
			t.Fatal(err)
		}
		var v schema.RunView
		if err := json.Unmarshal(b, &v); err != nil {
			t.Fatal(err)
		}
		views[name] = v
	}
	ms := func(n int64) *int64 { return &n }
	type want struct {
		state string
		time  *int64 // nil: not held; use noTime for a mark with no time
		sent  int
		words string
	}
	noTime := ms(-1)
	cases := map[string]map[string]want{
		"Gate open -": {"design": {"done", nil, 0, ""}, "spec": {"todo", noTime, 0, ""}, "design-gate": {"waiting", nil, 0, ""}},
		"Gate closed -": {"spec-gate#stage": {"todo", noTime, 0, ""}, "plan-gate#stage": {"todo", noTime, 0, ""},
			"feature-gate#stage": {"todo", noTime, 0, ""}},
		"Done open -":   {"spec-gate": {"done", nil, 1, ""}, "spec": {"done", nil, 0, ""}},
		"Done closed -": {"design-gate#stage": {"done", nil, 0, ""}, "spec-gate#stage": {"done", nil, 1, ""}, "feature-gate#stage": {"done", nil, 0, ""}},
		"Loop open -": {"build": {"done", nil, 0, "attempt 2 of 3"}, "build#implementer": {"done", noTime, 0, ""}, "build#checks": {"done", noTime, 0, ""},
			"build-spec": {"done", nil, 0, ""}, "build-quality": {"done", nil, 0, ""}, "feature-gate": {"waiting", nil, 0, ""}, "merge": {"todo", noTime, 0, ""}},
		"Tasks open -": {"tasks": {"waiting", nil, 0, "1 of 4 · shows gallery-t002"}, "ready": {"done", nil, 0, "returned 1×"},
			"implement": {"done", nil, 0, "attempt 1 of 2"}, "implement#implementer": {"done", noTime, 0, ""}, "feature-gate": {"waiting", nil, 0, ""},
			"land": {"todo", noTime, 0, ""}, "move": {"todo", noTime, 0, ""}},
		"Tasks open gallery-t001": {"tasks": {"waiting", nil, 0, "1 of 4 · shows gallery-t001"}, "implement": {"done", nil, 0, "attempt 1 of 2"},
			"feature-gate": {"done", nil, 0, ""}, "land": {"done", nil, 0, ""}, "move": {"done", nil, 0, ""}},
		"Tasks open idle": {"tasks": {"waiting", nil, 0, "1 of 4"}, "implement": {"", noTime, 0, ""}, "implement#implementer": {"", noTime, 0, ""},
			"feature-gate": {"", noTime, 0, ""}, "land": {"", noTime, 0, ""}, "move": {"", noTime, 0, ""}},
		"Tasks closed -": {"tasks": {"waiting", nil, 0, "1 of 4"}, "plan-gate#stage": {"done", nil, 0, "returned 1×"}},
		// The body node of a fanout takes its fanout's state, and has no time of its own: its items have theirs.
		"Fanout open -":   {"ui-design": {"done", nil, 0, ""}, "ui-screen": {"done", noTime, 0, ""}, "ui-gate": {"waiting", nil, 0, ""}},
		"Fanout closed -": {"spec": {"done", nil, 0, ""}, "ui-gate#stage": {"waiting", nil, 0, ""}},
		"Cut closed -": {"design-gate#stage": {"done", nil, 0, ""}, "spec-gate#stage": {"skipped", noTime, 0, ""},
			"feature-gate#stage": {"skipped", noTime, 0, ""}},
		"Resumed closed -": {"design-gate#stage": {"done", nil, 0, ""}, "feature-gate#stage": {"done", nil, 0, ""}},
	}
	waits := map[string]int64{} // "NAME WAY TASK ID": the wait a stage's mark holds, to the millisecond
	// The stage that waits, of Gate and of Loop, worked out here from the view alone, to the millisecond: its time from
	// the earliest first of its nodes to now, since its gate still waits, and its wait at that gate.
	for name, c := range map[string]struct {
		stage      string
		ids, gates []string
	}{
		"Gate": {"design-gate#stage", []string{"design", "design-gate"}, []string{"design-gate"}},
		"Loop": {"feature-gate#stage", []string{"build", "feature-gate"}, []string{"feature-gate"}},
	} {
		v := views[name]
		took, wait := stageOfView(t, v, v.Run.LastEvent.UnixMilli()+65000, c.ids, c.gates)
		for _, way := range []string{" closed -", " open -"} {
			if cases[name+way] == nil {
				cases[name+way] = map[string]want{}
			}
			cases[name+way][c.stage] = want{"waiting", ms(took), 0, ""}
			waits[name+way+" "+c.stage] = wait
		}
	}
	for key, boxes := range cases {
		got, ok := marks[key]
		if !ok {
			t.Errorf("the checker gave no marks of %s", key)
			continue
		}
		for id, w := range boxes {
			m, ok := got[id]
			switch {
			case !ok:
				t.Errorf("%s: no mark of %s", key, id)
			case m.State != w.state || m.Words != w.words || m.Sent != w.sent:
				t.Errorf("%s: %s is %q, sent back %d×, with the words %q, want %q, %d×, %q", key, id, m.State, m.Sent, m.Words, w.state, w.sent, w.words)
			case waits[key+" "+id] != 0 && (m.Wait == nil || *m.Wait != waits[key+" "+id]):
				t.Errorf("%s: %s has the wait %v, want %d", key, id, m.Wait, waits[key+" "+id])
			case w.time == noTime && m.Time != nil:
				t.Errorf("%s: %s has the time %d, want none", key, id, *m.Time)
			case w.time != nil && w.time != noTime && (m.Time == nil || *m.Time != *w.time):
				t.Errorf("%s: %s has the time %v, want %d", key, id, m.Time, *w.time)
			case w.time == nil && w.state != "" && w.state != "todo" && m.Time == nil:
				t.Errorf("%s: %s, which ran, has no time", key, id)
			}
		}
	}
}

// A tab left open overnight (watch spec §3.9, review focus 5): the run ends, and the page stops asking; the server is
// stopped, and the page shows the error, keeps the last view and asks again at the same pace. In Node, every gives
// 3 s for a run that runs, 15 s for one that waits, and 0 once the view is done or failed. The page's source holds the
// rest, which no test of Node can drive: refreshFaults.
func TestTheRefreshStopsAndSurvives(t *testing.T) {
	for _, f := range refreshFaults(string(read(t, "page.js"))) {
		t.Error("page.js: " + f)
	}
	const good = `var FIRST_PACE = 15000;
function openRun(id) {
  endRun();
  state.run = { id: id, view: null, plan: null, pace: FIRST_PACE, timer: 0, error: '' };
  refresh();
}
function endRun() {
  clearTimeout(state.run.timer);
  state.run = null;
}
function openPack(name) {
  quitRun();
  state.pack = name;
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
  if (run.pace > 0) run.timer = setTimeout(refresh, run.pace);
  try {
    showRun(run);
  } catch (e) {
    note(byId('run-problem'), NOT_EXPECTED + e);
  }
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
		"refuses a run opened over the one before": {"  endRun();\n  state.run = {", "  state.run = {", "openRun(id) does not hold endRun();"},
		"refuses a run stopped after it is opened": {"  endRun();\n  state.run = { id: id, view: null, plan: null, pace: FIRST_PACE, timer: 0, error: '' };",
			"  state.run = { id: id, view: null, plan: null, pace: FIRST_PACE, timer: 0, error: '' };\n  endRun();", "opens the run before it stops the one before"},
		"refuses a pack that leaves the run asking": {"  quitRun();\n", "", "openPack(name) does not hold quitRun();"},
		"refuses a second caller of refresh":        {"function openPack(name) {", "function followHash() {\n  refresh();\n}\nfunction openPack(name) {", `refresh() is in "followHash()"`},
		"refuses a fault of the drawing that stops the asking": {"  if (run.pace > 0) run.timer = setTimeout(refresh, run.pace);\n  try {\n    showRun(run);\n  } catch (e) {\n    note(byId('run-problem'), NOT_EXPECTED + e);\n  }",
			"  showRun(run);\n  if (run.pace > 0) run.timer = setTimeout(refresh, run.pace);", "refresh() sets the next request after it draws the answer"},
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
