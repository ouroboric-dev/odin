package graphserve

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/graphmap"
	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/run"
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
		writeWatched(t, dir, name, v)
	}
	return dir
}

// writeWatched writes a run's view to dir as NAME.run.json, and the map of the pack it pinned as NAME.view.json.
func writeWatched(t *testing.T, dir, name string, v *schema.RunView) {
	t.Helper()
	write := func(file string, doc any) {
		b, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, file), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(name+".run.json", v)
	m, err := graphmap.Build(v.Pack.Dir)
	if err != nil {
		t.Fatalf("%s: the map of %s: %v", name, v.Pack.Dir, err)
	}
	write(name+".view.json", m)
}

// topLine is what YggWatch.top gives, as the test reads it.
type topLine struct {
	Run, Graph, State, Why, Time, Spend, Last, Stage, Tasks, Outcome string
	MS                                                               struct {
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
// the latest last; the wait is the time of the runs of its nodes that were waits for a person (approved, rejected,
// waiting), and with tasks, the stage holding their foreach, of every task's nodes too (ruling 10, I-2).
func stageOfView(t *testing.T, v schema.RunView, now int64, ids []string, tasks bool) (ms, wait int64) {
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
	}
	if first < 0 {
		t.Fatalf("no node of %v has started", ids)
	}
	counted := slices.DeleteFunc(slices.Clone(v.Nodes), func(n schema.RunViewNode) bool { return !slices.Contains(ids, n.ID) })
	if tasks {
		for _, k := range v.Tasks {
			counted = append(counted, k.Nodes...)
		}
	}
	for _, n := range counted {
		for _, r := range n.Runs {
			if r.Result == "approved" || r.Result == "rejected" || r.Result == "waiting" {
				wait += total(r.Time)
			}
		}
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
			"Last": "last event 1m ago", "Tasks": ""},
			map[string]string{"Run": "Run 2", "Time": "1m (1m waiting for a person)"}},
		"Done": {map[string]string{"State": "done", "Stage": "", "Tasks": ""}, map[string]string{"Outcome": "Finished at "}},
		"Loop": {map[string]string{"Graph": "toy-loop 0.1.0", "State": "waiting for a person", "Why": "It waits at feature-gate."},
			nil},
		// The task whose gate the run waits at waits for the person, and does not run (critique F3).
		"Tasks": {map[string]string{"State": "waiting for a person", "Tasks": "Tasks: 1 done · 1 waiting for you · 0 running · 0 blocked · 2 to do (of 4)"},
			nil},
		"Fanout":  {map[string]string{"Why": "It waits at ui-gate."}, map[string]string{"Stage": "Stage: ui, for "}},
		"Resumed": {map[string]string{"State": "done"}, map[string]string{"Outcome": "Finished at "}},
		"Cut":     {map[string]string{"State": "interrupted", "Outcome": ""}, nil},
	} {
		top, ok := tops[name]
		if !ok {
			t.Errorf("the checker gave no top line of %s", name)
			continue
		}
		fields := map[string]string{"Run": top.Run, "Graph": top.Graph, "State": top.State, "Why": top.Why, "Time": top.Time, "Spend": top.Spend,
			"Last": top.Last, "Stage": top.Stage, "Tasks": top.Tasks, "Outcome": top.Outcome}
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
	// and feature of Loop, each with the wait at its gate, and tasks of Tasks, which no stage holds, with the waits at
	// the gates in the body of tasks: the one its first task's gate had, which a person approved, and the one under
	// way at its second task's (ruling 10, I-2). The wait of tasks does not go back when a person decides.
	for name, c := range map[string]struct {
		stage string
		ids   []string
		tasks bool
	}{
		"Gate":  {"design", []string{"design", "design-gate"}, false},
		"Loop":  {"feature", []string{"build", "feature-gate"}, false},
		"Tasks": {"tasks", []string{"tasks"}, true},
	} {
		b, err := os.ReadFile(filepath.Join(dir, name+".run.json"))
		if err != nil {
			t.Fatal(err)
		}
		var v schema.RunView
		if err := json.Unmarshal(b, &v); err != nil {
			t.Fatal(err)
		}
		ms, wait := stageOfView(t, v, v.Run.LastEvent.UnixMilli()+65000, c.ids, c.tasks)
		if c.tasks && v.Waiting != nil && wait <= v.Run.LastEvent.UnixMilli()+65000-v.Waiting.Since.UnixMilli() {
			t.Errorf("%s: the waits of the tasks are %d ms, no more than the wait under way: the fixture has no decided task gate", name, wait)
		}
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

// The band of a run that waits at a gate says why the run stopped, what the gate decides on and what a rejection runs
// again, read from the gate's file (DESIGN.md, The waiting band); and the page says what changed since the person
// last looked (critique F2, F5). testdata/watch/run.js reads each fixture run's gate file again and checks
// YggWatch.gate and YggWatch.since against it; here the words of the toy's design gate are held, as odin's engine
// writes them (internal/engine/gates.go): a change of the engine's words that the page no longer reads fails here.
func TestWatchReadsTheGate(t *testing.T) {
	node := nodeOrSkip(t)
	layout, watch := pageScript(t, "layout.js"), pageScript(t, "watch.js")
	checked(t, node, "testdata/watch/run.js", layout, watch, watchRuns(t), "gate")

	dir := t.TempDir()
	v, err := runview.Build(fixture(t, "Gate").Dir)
	if err != nil {
		t.Fatal(err)
	}
	if v.Waiting == nil || v.Waiting.Text == "" {
		t.Fatal("the run Gate waits at no gate whose file the view holds")
	}
	writeWatched(t, dir, "Gate", v)
	script := `const fs = require("fs"), vm = require("vm");
const [layout, watch, view] = process.argv.slice(1);
vm.runInThisContext(fs.readFileSync(layout, "utf8"));
vm.runInThisContext(fs.readFileSync(watch, "utf8"));
console.log(JSON.stringify(YggWatch.gate(JSON.parse(fs.readFileSync(view, "utf8")))));`
	out, err := exec.Command(node, "-e", script, layout, watch, filepath.Join(dir, "Gate.run.json")).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var got struct {
		Why     string   `json:"why"`
		Decides []string `json:"decides"`
		Rejects string   `json:"rejects"`
		File    string   `json:"file"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if got.Why != "the run is in step-by-step mode, which stops at the design gate for a person" {
		t.Errorf("why is %q", got.Why)
	}
	if len(got.Decides) != 1 || !strings.HasPrefix(got.Decides[0], "design (agent, attempt 1): ") {
		t.Errorf("decides is %q, want what design did", got.Decides)
	}
	if got.Rejects != "design" || got.File != v.Waiting.File {
		t.Errorf("rejects is %q and file %q, want design and %q", got.Rejects, got.File, v.Waiting.File)
	}
}

// The band's third line says what the person decides on (DESIGN.md, The waiting band; critique 2026-12-12 F2): the
// gate file's own sections after "## What happened", each by its name and its verdict or first line, and with none,
// what ran, made short. Here are the words odin's engine writes at each kind of gate (internal/engine/gates.go,
// conformance.go, contract.go, uigate.go and escalation.go), so a change of them that the band no longer reads fails.
func TestWatchSaysWhatTheGateDecides(t *testing.T) {
	node := nodeOrSkip(t)
	layout, watch := pageScript(t, "layout.js"), pageScript(t, "watch.js")
	head := "# Approval point g (plan)\n\n- Run: r\n- Mode: step-by-step\n- Decision: stopped for a decision\n- Time: t\n\n## What happened\n\n"
	tail := "\n## Cost so far\n\n- Tokens: 1 in, 1 out, 0 from cache\n- Turns: 1\n- Cost: $0.0000\n\n## Decide\n\n    ygg approve r g\n\nA rejection re-runs plan with the reason.\n"
	type said struct {
		Lead  string   `json:"lead"`
		Items []string `json:"items"`
		More  int      `json:"more"`
	}
	cases := map[string]struct {
		text string
		want said
	}{
		"a review's verdict, and not the paths it published": {
			head + "- ui-docs (publish, attempt 1): 2 file(s) under docs: docs/a/ui.json, docs/a/ui.md\n- plan (agent, attempt 1): wrote the plan\n\n## Reuse review\n\nThe verdict: Nothing to remove.\n\nIt lists no findings.\n" + tail,
			said{"It decides on", []string{"Reuse review: Nothing to remove"}, 0}},
		"the design's open questions": {
			head + "- design (agent, attempt 1): wrote the design\n\n## Open questions of the design\n\nNone.\n" + tail,
			said{"It decides on", []string{"Open questions of the design: None"}, 0}},
		"a list, by its first item": {
			head + "- design (agent, attempt 1): wrote the design\n\n## Open questions of the design\n\n- q1: Which store?\n(Who can answer: owner)\n- q2: Which port?\n(Who can answer: owner)\n" + tail,
			said{"It decides on", []string{"Open questions of the design: q1: Which store? (and 1 more)"}, 0}},
		"the conformance and the contract, each a section": {
			head + "\n## Design conformance\n\nThe spec does not deviate from the design.\n\n## Contract evidence\n\n- Move: repos/api: a -> b\n- Verdict: escalate\n- Why: it looks like a contract\n" + tail,
			said{"It decides on", []string{"Design conformance: The spec does not deviate from the design", "Contract evidence: escalate"}, 0}},
		"what ran, short, where the file says nothing more": {
			head + "- ui-docs (publish, attempt 1): 15 file(s) under docs: docs/a/ui.json, docs/a/ui.md\n- impl (loop, attempt 2): passed in attempt 2 of 3 with 0 minor finding(s) open\n- plan (agent, attempt 1): wrote the plan: three tasks\n- land (merge, attempt 1): merged b into main\n" + tail,
			said{"What happened", []string{"ui-docs: 15 file(s) under docs", "impl (attempt 2): passed in attempt 2 of 3 with 0 minor finding(s) open", "plan: wrote the plan: three tasks"}, 1}},
		"an escalation, by its findings": {
			"# Escalation at loop impl (escalation)\n\n- Run: r\n- Mode: step-by-step\n- Time: t\n- Reason: attempts\n\n## What happened\n\nThe loop ran out of attempts.\n\n## Findings still open\n\n- F1 (major, from quality) at a.go:3\n  It fails.\n" + tail,
			said{"It decides on", []string{"Findings still open: F1 (major, from quality) at a.go:3"}, 0}},
		"nothing, where nothing ran": {head + tail, said{"", []string{}, 0}},
	}
	texts := map[string]string{}
	for name, c := range cases {
		texts[name] = c.text
	}
	in := filepath.Join(t.TempDir(), "texts.json")
	b, err := json.Marshal(texts)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(in, b, 0o600); err != nil {
		t.Fatal(err)
	}
	script := `const fs = require("fs"), vm = require("vm");
const [layout, watch, texts] = process.argv.slice(1);
vm.runInThisContext(fs.readFileSync(layout, "utf8"));
vm.runInThisContext(fs.readFileSync(watch, "utf8"));
const out = {};
for (const [name, text] of Object.entries(JSON.parse(fs.readFileSync(texts, "utf8")))) {
  out[name] = YggWatch.decision({ run: { state: "stopped" }, waiting: { node: "g", text: text } });
}
out["a run that waits at no gate"] = YggWatch.decision({ run: { state: "running" }, waiting: null });
console.log(JSON.stringify(out));`
	out, err := exec.Command(node, "-e", script, layout, watch, in).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var got map[string]said
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	cases["a run that waits at no gate"] = struct {
		text string
		want said
	}{"", said{"", []string{}, 0}}
	for name, c := range cases {
		g := got[name]
		if g.Lead != c.want.Lead || !slices.Equal(g.Items, c.want.Items) || g.More != c.want.More {
			t.Errorf("%s: decision is %+v, want %+v", name, g, c.want)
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
		stage string
		ids   []string
	}{
		"Gate": {"design-gate#stage", []string{"design", "design-gate"}},
		"Loop": {"feature-gate#stage", []string{"build", "feature-gate"}},
	} {
		v := views[name]
		took, wait := stageOfView(t, v, v.Run.LastEvent.UnixMilli()+65000, c.ids, false)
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
// 3 s for a run that runs, 15 s for one that waits or failed (ygg resume restarts it: ruling 14), and 0 once the view
// is done. The page's source holds the rest, which no test of Node can drive: refreshFaults.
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
function askNow() {
  var run = state.run;
  if (!run || run.asking || run.pace === 0) return;
  clearTimeout(run.timer);
  refresh();
}
async function refresh() {
  var run = state.run;
  if (!run) return;
  run.asking = true;
  var got = await askRun(run.id);
  if (state.run !== run) return; // the run was left
  run.asking = false;
  if (got.status === 200) {
    if (YggWatch.changed(run.view, got.doc)) run.moved = Date.now();
    run.view = got.doc;
    run.pace = YggWatch.every(got.doc, run.moved, Date.now());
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
		"refuses a pace not taken from the view": {"run.pace = YggWatch.every(got.doc, run.moved, Date.now());", "run.pace = 3000;", "does not hold run.pace = YggWatch.every(got.doc, run.moved, Date.now());"},
		"refuses an asking at once over an answer on its way": {"  if (!run || run.asking || run.pace === 0) return;\n", "  if (!run) return;\n",
			"askNow() does not hold if (!run || run.asking || run.pace === 0) return;"},
		"refuses an asking at once that keeps the timer": {"  clearTimeout(run.timer);\n  refresh();", "  refresh();", "askNow() does not hold clearTimeout(run.timer);"},
		"refuses a first answer that fails for good":     {"pace: FIRST_PACE", "pace: 0", "openRun(id) does not hold pace: FIRST_PACE"},
		"refuses a run left with its timer":              {"  clearTimeout(state.run.timer);\n", "", "endRun() does not hold clearTimeout(state.run.timer);"},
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

// ---- The tables (watch spec §3.10)

// ledgerLines is the lines of the ledger of a run folder.
func ledgerLines(t *testing.T, dir string) []gungnir.Event {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var out []gungnir.Event
	for _, l := range bytes.Split(bytes.TrimSpace(b), []byte("\n")) {
		var e gungnir.Event
		if err := json.Unmarshal(l, &e); err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	return out
}

// lineAfter is the number, from 1, of the nth line of the ledger that matches, counted from the end when nth is
// negative.
func lineAfter(t *testing.T, events []gungnir.Event, nth int, match func(gungnir.Event) bool) int {
	t.Helper()
	var at []int
	for i, e := range events {
		if match(e) {
			at = append(at, i+1)
		}
	}
	switch {
	case nth > 0 && nth <= len(at):
		return at[nth-1]
	case nth < 0 && -nth <= len(at):
		return at[len(at)+nth]
	}
	t.Fatalf("the ledger has %d such lines, not the %dth", len(at), nth)
	return 0
}

// heldView is the view of a run folder built while this process holds the run's lock, as the engine does while it
// runs.
func heldView(t *testing.T, dir string) *schema.RunView {
	t.Helper()
	release, err := lock.Take(filepath.Join(dir, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	v, err := runview.Build(dir)
	if err != nil {
		t.Fatal(err)
	}
	if v.Run.State != "running" {
		t.Fatalf("the view of %s with its lock held is %s, want running", dir, v.Run.State)
	}
	return v
}

// rowRuns writes to a folder the runs of watchRuns, and three more for the tables, and gives the folder:
//
//   - CutFanout, the parallel fanout run cut after the second node_started of its items, with the lock held: two
//     sessions, of two items (spec criterion 13);
//   - CutTasks, the run with tasks cut after its last node_started, which is of a session of the task that is doing,
//     with the lock held: a session of a task, under its loop;
//   - Changed, the finished run whose pack changed since it started, its node design renamed sketch: the lines of
//     design have no place (GW-T05, TestAChangedPackIsSaidAndItsLostNamesAreListed).
func rowRuns(t *testing.T) string {
	t.Helper()
	dir := watchRuns(t)
	fan := fixture(t, "Fanout")
	n := lineAfter(t, ledgerLines(t, fan.Dir), 2, func(e gungnir.Event) bool {
		return e.Name == gungnir.EventNodeStarted && strings.HasPrefix(e.Node, "ui-screen-")
	})
	writeWatched(t, dir, "CutFanout", heldView(t, runviewtest.Cut(t, fan, n).Dir))
	tasks := fixture(t, "Tasks")
	n = lineAfter(t, ledgerLines(t, tasks.Dir), -1, func(e gungnir.Event) bool { return e.Name == gungnir.EventNodeStarted })
	writeWatched(t, dir, "CutTasks", heldView(t, runviewtest.Cut(t, tasks, n).Dir))

	done := fixture(t, "Done")
	st, err := run.LoadState(done.Dir)
	if err != nil {
		t.Fatal(err)
	}
	pack := filepath.Join(t.TempDir(), "toy")
	if err := os.CopyFS(pack, os.DirFS(st.GraphDir)); err != nil {
		t.Fatal(err)
	}
	graphFile := filepath.Join(pack, "graph.yaml")
	text, err := os.ReadFile(graphFile)
	if err != nil {
		t.Fatal(err)
	}
	renamed := strings.Replace(string(text), "{ id: design,", "{ id: sketch,", 1)
	if renamed == string(text) {
		t.Fatal("the toy graph has no node design to rename")
	}
	writeTo(t, graphFile, renamed)
	v, err := runview.Build(copyRun(t, done, t.TempDir(), done.ID, func(s *run.State) { s.GraphDir = pack }))
	if err != nil {
		t.Fatal(err)
	}
	if v.Pack.State != "changed" || len(v.Unplaced) == 0 {
		t.Fatalf("the changed pack is %s with %d names unplaced, want changed, with design unplaced", v.Pack.State, len(v.Unplaced))
	}
	writeWatched(t, dir, "Changed", v)
	return dir
}

// cell is a value of a row of YggWatch.rows, as the test reads it.
type cell struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// rowTable is a table the checker printed: the rows of a table of a run.
type rowTable struct {
	Name, What, ID, Task string
	Rows                 [][]cell
}

// tablesOf runs the checker of the tables on the runs of dir and gives the tables it printed, by "NAME WHAT ID TASK".
func tablesOf(t *testing.T, dir string) map[string]rowTable {
	t.Helper()
	node := nodeOrSkip(t)
	layout, watch := pageScript(t, "layout.js"), pageScript(t, "watch.js")
	said := checked(t, node, "testdata/watch/run.js", layout, watch, dir, "rows")
	tables := map[string]rowTable{}
	for _, line := range strings.Split(said, "\n") {
		doc, ok := strings.CutPrefix(line, "rows ")
		if !ok {
			continue
		}
		var tb rowTable
		if err := json.Unmarshal([]byte(doc), &tb); err != nil {
			t.Fatalf("the checker's line %q: %v", line, err)
		}
		tables[strings.Join([]string{tb.Name, tb.What, tb.ID, tb.Task}, " ")] = tb
	}
	return tables
}

// value is the value of the key in a row, or "" with a fault when the row has no such key.
func value(t *testing.T, row []cell, key string) string {
	t.Helper()
	for _, c := range row {
		if c.Key == key {
			return c.Value
		}
	}
	t.Errorf("the row %v has no %s", row, key)
	return ""
}

func readRunView(t *testing.T, dir, name string) schema.RunView {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name+".run.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v schema.RunView
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// The tables of a run (watch spec §3.10): testdata/watch/run.js works every table of every run out again from its view,
// at 65 s after its last line (YggWatch.rows), and the notice of the lines of the ledger that do not parse; then this
// test holds what the tables of the fixtures are. On Tasks, a row for each task with its status, step, attempt and
// time; on Fanout, a row for each item with its state, attempt, time and note; for a picked node, a row for each of its
// runs; on the runs cut with the lock held, a row for each session with the task or item, the node, the role, the
// attempt, the attempt's time and the task's time; on the changed pack, a row for the name with no place.
func TestRowsOfEachFixtureRun(t *testing.T) {
	dir := rowRuns(t)
	tables := tablesOf(t, dir)
	get := func(key string, rows int) [][]cell {
		t.Helper()
		tb, ok := tables[key]
		if !ok {
			t.Fatalf("the checker gave no table %q", key)
		}
		if len(tb.Rows) != rows {
			t.Fatalf("%s has %d rows, want %d: %v", key, len(tb.Rows), rows, tb.Rows)
		}
		return tb.Rows
	}
	keys := func(key string, rows [][]cell, want ...string) {
		t.Helper()
		for _, row := range rows {
			var got []string
			for _, c := range row {
				got = append(got, c.Key)
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s: a row has the keys %v, want %v", key, got, want)
			}
		}
	}

	// Tasks: one done, one doing at its gate in the first attempt of its loop, two to do.
	tv := readRunView(t, dir, "Tasks")
	now := tv.Run.LastEvent.UnixMilli() + 65000
	tasks := get("Tasks tasks  ", len(tv.Tasks))
	keys("Tasks tasks", tasks, "Task", "Title", "Status", "Step", "Attempt", "Time", "Note")
	statuses := map[string]int{}
	for i, row := range tasks {
		k := tv.Tasks[i]
		status := value(t, row, "Status")
		statuses[status]++
		if value(t, row, "Task") != k.Slug || value(t, row, "Title") != k.Title {
			t.Errorf("the row %d of the tasks is %v, want the task %s, %q", i, row, k.Slug, k.Title)
		}
		switch status {
		case "waiting for you": // the task that is doing waits at its gate (critique F3)
			if value(t, row, "Step") != "feature-gate" || value(t, row, "Attempt") != "1 of 2" || value(t, row, "Time") != spanWords(k.Time.MS+now-k.Time.Since.UnixMilli()) {
				t.Errorf("the task that is doing is %v, want at feature-gate, in attempt 1 of 2, with its time", row)
			}
		case "done":
			if value(t, row, "Step") != "" || value(t, row, "Attempt") != "1 of 2" || value(t, row, "Time") != spanWords(k.Time.MS) {
				t.Errorf("the task that is done is %v, want no step, attempt 1 of 2, and its time", row)
			}
		case "to do":
			if value(t, row, "Step") != "" || value(t, row, "Attempt") != "" || value(t, row, "Time") != "" {
				t.Errorf("a task to do is %v, want no step, no attempt and no time", row)
			}
		}
	}
	if statuses["done"] != 1 || statuses["waiting for you"] != 1 || statuses["to do"] != len(tv.Tasks)-2 {
		t.Errorf("the tasks' statuses are %v, want 1 done, 1 waiting for you, the rest to do", statuses)
	}

	// Fanout: three items, each done in attempt 1, with its time and its note.
	fv := readRunView(t, dir, "Fanout")
	items := get("Fanout items ui-design ", 3)
	keys("Fanout items", items, "Item", "State", "Attempt", "Time", "Note")
	for i, row := range items {
		it := nodeOfView(t, fv, "ui-design").Items[i]
		if value(t, row, "Item") != it.ID || value(t, row, "State") != "done" || value(t, row, "Attempt") != "1" ||
			value(t, row, "Time") != spanWords(it.Time.MS) || value(t, row, "Note") != it.Note || it.Note == "" {
			t.Errorf("the item row %v, want %s done in attempt 1, %s, with its note", row, it.ID, spanWords(it.Time.MS))
		}
	}

	// A picked node: the gate a person sent back once, then approved; the loop sent back, then passed; a body node of
	// a task, for the task picked.
	runs := get("Done runs spec-gate ", 2)
	keys("Done runs", runs, "Attempt", "Start", "Time", "Result", "Note")
	if value(t, runs[0], "Result") != "rejected" || value(t, runs[0], "Note") != "Name the users." || value(t, runs[1], "Result") != "approved" {
		t.Errorf("the runs of spec-gate are %v, want rejected with the reason, then approved", runs)
	}
	clock := regexp.MustCompile(`^(\d{4}-\d\d-\d\d )?\d\d:\d\d:\d\d$`)
	for _, row := range runs {
		if !clock.MatchString(value(t, row, "Start")) {
			t.Errorf("a run starts at %q, want a clock time", value(t, row, "Start"))
		}
	}
	if loop := get("Loop runs build ", 2); value(t, loop[0], "Result") != "sent back" || value(t, loop[0], "Attempt") != "1" ||
		value(t, loop[1], "Result") != "passed" || value(t, loop[1], "Attempt") != "2" {
		t.Errorf("the runs of the loop are %v, want attempt 1 sent back, attempt 2 passed", loop)
	}
	first := tv.Tasks[0]
	var implement schema.RunViewNode
	for _, n := range first.Nodes {
		if n.ID == "implement" {
			implement = n
		}
	}
	if got := get("Tasks runs implement "+first.Slug, len(implement.Runs)); len(got) == 0 {
		t.Errorf("the loop of the task %s has no run", first.Slug)
	}

	// The sessions of the runs cut with the lock held: two items of the fanout, and the session of the task that is
	// doing, under its loop.
	cf := readRunView(t, dir, "CutFanout")
	now = cf.Run.LastEvent.UnixMilli() + 65000
	sessions := get("CutFanout sessions  ", 2)
	keys("CutFanout sessions", sessions, "Task or item", "Node", "Role", "Attempt", "Attempt's time", "Task's time")
	for i, row := range sessions {
		s := cf.Sessions[i]
		if value(t, row, "Task or item") != s.Item || s.Item == "" || value(t, row, "Node") != "ui-design" || value(t, row, "Role") != "planner" ||
			value(t, row, "Attempt") != "1" || value(t, row, "Attempt's time") != spanWords(now-s.Since.UnixMilli()) || value(t, row, "Task's time") != "" {
			t.Errorf("the session row %v, want the item %s of ui-design, planner, attempt 1, its time, and no task", row, s.Item)
		}
	}
	ct := readRunView(t, dir, "CutTasks")
	now = ct.Run.LastEvent.UnixMilli() + 65000
	sessions = get("CutTasks sessions  ", 1)
	s := ct.Sessions[0]
	var task schema.RunViewTask
	for _, k := range ct.Tasks {
		if k.Slug == s.Task {
			task = k
		}
	}
	if s.Task == "" || s.Loop == nil || task.Slug == "" {
		t.Fatalf("the session of the cut run with tasks is %+v, want one of a task, under its loop", s)
	}
	taskTime := task.Time.MS
	if task.Time.Since != nil {
		taskTime += now - task.Time.Since.UnixMilli()
	}
	row := sessions[0]
	if value(t, row, "Task or item") != s.Task || value(t, row, "Node") != s.Box || value(t, row, "Role") != s.Role ||
		value(t, row, "Attempt") != fmt.Sprintf("%d of %d", s.Loop.Attempt, s.Loop.Limit) ||
		value(t, row, "Attempt's time") != spanWords(now-s.Loop.Since.UnixMilli()) || value(t, row, "Task's time") != spanWords(taskTime) {
		t.Errorf("the session row %v, want %s at %s as %s, in the loop's attempt %d of %d, with the attempt's and the task's time",
			row, s.Task, s.Box, s.Role, s.Loop.Attempt, s.Loop.Limit)
	}

	// The changed pack: the lines of design have no place.
	cv := readRunView(t, dir, "Changed")
	unplaced := get("Changed unplaced  ", 1)
	keys("Changed unplaced", unplaced, "Name", "Lines", "The lines")
	u := cv.Unplaced[0]
	if value(t, unplaced[0], "Name") != "design" || value(t, unplaced[0], "Lines") != fmt.Sprint(u.Count) ||
		len(strings.Split(value(t, unplaced[0], "The lines"), "\n")) != len(u.Lines) || !strings.HasPrefix(value(t, unplaced[0], "The lines"), fmt.Sprintf("#%d %s at ", u.Lines[0].Seq, u.Lines[0].Event)) {
		t.Errorf("the name with no place is %v, want design with its %d lines", unplaced[0], u.Count)
	}
	for _, name := range []string{"Gate", "Done", "Loop", "Tasks", "Fanout", "Resumed"} {
		if got := get(name+" unplaced  ", 0); len(got) != 0 {
			t.Errorf("%s has names with no place: %v", name, got)
		}
	}
}

func nodeOfView(t *testing.T, v schema.RunView, id string) schema.RunViewNode {
	t.Helper()
	for _, n := range v.Nodes {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("the view has no node %s", id)
	return schema.RunViewNode{}
}

// evil is text a run could hold, from an agent's output or the ledger: markup, an entity, the marks that turn text
// right to left (watch spec §3.10), and a space and a line break at its ends, which a value keeps too.
const evil = " <script>alert(1)</script>\u200f\u202e<b>bold</b> &amp; </td>\n"

// Review focus 3: a value of a row is the text of the view as it is, never escaped, cut or changed, and the page writes
// every value with textContent (tableFaults). The view is the run with tasks cut in a session, with markup and a
// right-to-left mark in the title, the slug and the reason of a task, the note of a run, an item's id and note, the
// role and the box of a session, and a name with no place.
func TestRowsKeepTextAsText(t *testing.T) {
	for _, f := range tableFaults(string(read(t, "page.js")), pageHTML(t)) {
		t.Error("page.js: " + f)
	}
	src := rowRuns(t)
	v := readRunView(t, src, "CutTasks")
	if len(v.Sessions) == 0 || len(v.Tasks) == 0 || len(v.Nodes) == 0 {
		t.Fatal("the cut run with tasks has no session, task or node")
	}
	for i := range v.Tasks {
		if v.Tasks[i].Slug == v.Sessions[0].Task {
			v.Tasks[i].Slug, v.Tasks[i].Title, v.Tasks[i].Why = evil, evil, evil
		}
	}
	v.Sessions[0].Task, v.Sessions[0].Role, v.Sessions[0].Box = evil, evil, evil
	at := v.Nodes[0]
	at.Runs = append(at.Runs, schema.RunViewRun{Attempt: 1, Start: *v.Run.LastEvent, Result: "finished", Note: evil})
	at.Items = []schema.RunViewItem{{ID: evil, State: "done", Attempt: 1, Runs: []schema.RunViewRun{}, Note: evil}}
	v.Nodes[0] = at
	v.Unplaced = []schema.RunViewUnplaced{{Name: evil, Count: 1, Lines: []schema.RunViewLine{{Seq: 1, Event: "node_started", Time: *v.Run.LastEvent}}}}
	dir := t.TempDir()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Text.run.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	tables := tablesOf(t, dir)
	for key, cells := range map[string][]string{
		"Text tasks  ":              {"Task", "Title", "Note"},
		"Text sessions  ":           {"Task or item", "Node", "Role"},
		"Text unplaced  ":           {"Name"},
		"Text items " + at.ID + " ": {"Item", "Note"},
		"Text runs " + at.ID + " ":  {"Note"},
	} {
		tb, ok := tables[key]
		if !ok {
			t.Errorf("the checker gave no table %q", key)
			continue
		}
		found := false
		for _, row := range tb.Rows {
			if value(t, row, cells[0]) != evil {
				continue
			}
			found = true
			for _, k := range cells {
				if got := value(t, row, k); got != evil {
					t.Errorf("%s: %s is %q, want the view's text as it is, %q", key, k, got, evil)
				}
			}
		}
		if !found {
			t.Errorf("%s: no row has the view's text %q as its %s: %v", key, evil, cells[0], tb.Rows)
		}
	}
}

// tabWords are the words YggWatch.top gives the run's state where the page leads with it, as the test reads them.
type tabWords struct {
	Now, Title, Said, Waits, Besides string
	Answers                          []string
}

// The words of the run's state where the page leads with it (DESIGN.md, The tab and The One Lever Rule): the state
// word that leads the top line, the tab's title, what a screen reader says when the state changes, and the band of a
// run that waits at a gate with the commands that answer it. testdata/watch/tab.js runs top on the view of the run
// stopped at design-gate, put in each of the seven states of a run, and checks the rules it states; then this test
// holds the words: the title starts with the state, as a browser cuts a title from its end; a run stopped at a gate
// waits for the one who reads the page; the commands are README.md's ygg approve and ygg reject, with the run's id and
// the gate's node filled in and only the words each requires; and a run id or a node a shell would split is quoted.
func TestWatchTellsTheState(t *testing.T) {
	node := nodeOrSkip(t)
	layout, watch := pageScript(t, "layout.js"), pageScript(t, "watch.js")
	dir := t.TempDir()
	v, err := runview.Build(fixture(t, "Gate").Dir)
	if err != nil {
		t.Fatal(err)
	}
	writeWatched(t, dir, "Gate", v)
	said := checked(t, node, "testdata/watch/tab.js", layout, watch, filepath.Join(dir, "Gate.run.json"))
	got := map[string]tabWords{}
	for _, line := range strings.Split(said, "\n") {
		rest, ok := strings.CutPrefix(line, "tab ")
		if !ok {
			continue
		}
		i := strings.Index(rest, " {")
		var w tabWords
		if i < 0 || json.Unmarshal([]byte(rest[i+1:]), &w) != nil {
			t.Fatalf("the checker's line %q", line)
		}
		got[rest[:i]] = w
	}
	id := v.Run.ID
	run := "Run " + id
	for name, want := range map[string]tabWords{
		"running": {Now: "Running", Title: "Running · " + run + " · Graph editor", Said: run + ": running."},
		"stopped": {Now: "Waiting for you", Title: "Waiting for you · " + run + " · Graph editor", Said: run + ": waiting for you at design-gate.",
			Waits: "Waiting for you at design-gate.", Answers: []string{"ygg approve " + id + " design-gate", `ygg reject ` + id + ` design-gate --reason "..."`}},
		"paused":      {Now: "Paused", Title: "Paused · " + run + " · Graph editor", Said: run + ": paused."},
		"interrupted": {Now: "Interrupted", Title: "Interrupted · " + run + " · Graph editor", Said: run + ": interrupted.", Besides: "No process holds the run, and it did not end."},
		"unknown":     {Now: "Unknown", Title: "Unknown · " + run + " · Graph editor", Said: run + ": unknown.", Besides: "The page cannot tell whether a process holds the run."},
		"failed":      {Now: "Failed", Title: "Failed · " + run + " · Graph editor", Said: run + ": failed."},
		"done":        {Now: "Done", Title: "Done · " + run + " · Graph editor", Said: run + ": done."},
		"a gate in a task": {Now: "Waiting for you", Title: "Waiting for you · " + run + " · Graph editor", Said: run + ": waiting for you at design-gate.",
			Waits: "Waiting for you at design-gate, in the task t1.", Answers: []string{"ygg approve " + id + " design-gate", `ygg reject ` + id + ` design-gate --reason "..."`}},
		"an id and a node a shell splits": {Now: "Waiting for you", Title: "Waiting for you · Run run 1; it's · Graph editor", Said: "Run run 1; it's: waiting for you at $(gate).",
			Waits: "Waiting for you at $(gate).", Answers: []string{`ygg approve 'run 1; it'\''s' '$(gate)'`, `ygg reject 'run 1; it'\''s' '$(gate)' --reason "..."`}},
		"stopped, with an error": {Now: "Waiting for you", Title: "Waiting for you · " + run + " · Graph editor", Said: run + ": waiting for you at design-gate.",
			Waits: "Waiting for you at design-gate.", Answers: []string{"ygg approve " + id + " design-gate", `ygg reject ` + id + ` design-gate --reason "..."`},
			Besides: "Error: the disk is full"},
	} {
		w, ok := got[name]
		if !ok {
			t.Errorf("the checker gave no words for %s", name)
			continue
		}
		if want.Answers == nil {
			want.Answers = []string{}
		}
		if fmt.Sprintf("%q", w) != fmt.Sprintf("%q", want) {
			t.Errorf("%s: top gives %+v\nwant %+v", name, w, want)
		}
	}
	// The title out of the run mode is page.html's own, which ends the title of a run.
	if !strings.Contains(pageHTML(t), "<title>Graph editor</title>") {
		t.Error(`page.html's title is not "Graph editor", which ends the tab's title of a run`)
	}
}

// placeWords is what YggWatch.place gives, as testdata/watch/place.js prints it, with the id the page takes.
type placeWords struct {
	IDs   []string
	Go    string
	Found string
}

// The run's place on the map (DESIGN.md, The map: the run's place): where the run is, for the page to keep it in view
// and to go back to it. testdata/watch/place.js runs YggWatch.place on the view of each fixture run, and on copies put
// in other states, checks the rules it states, and finds the place on the map of the pack the run pinned; then this
// test holds what it gave: the run stopped at design-gate is at the gate, the finished run has no place, and the run
// with tasks is at the body node of its task (a gate there), inside tasks.
func TestWatchPlace(t *testing.T) {
	node := nodeOrSkip(t)
	layout, pick, watch := pageScript(t, "layout.js"), pageScript(t, "pick.js"), pageScript(t, "watch.js")
	dir := watchRuns(t)
	said := checked(t, node, "testdata/watch/place.js", layout, pick, watch, dir)
	got := map[string]placeWords{}
	for _, line := range strings.Split(said, "\n") {
		rest, ok := strings.CutPrefix(line, "place ")
		if !ok {
			continue
		}
		name, doc, ok := strings.Cut(rest, " ")
		var w placeWords
		if !ok || json.Unmarshal([]byte(doc), &w) != nil {
			t.Fatalf("the checker's line %q", line)
		}
		got[name] = w
	}
	for _, name := range append(slices.Clone(fixtureNames), "Cut") {
		if _, ok := got[name]; !ok {
			t.Errorf("the checker gave no place of %s", name)
		}
	}
	if w := got["Gate"]; w.Go != "Go to the gate" || w.Found != "design-gate" || !slices.Contains(w.IDs, "design-gate") {
		t.Errorf("Gate: place gives %+v, want the gate design-gate", w)
	}
	if w := got["Done"]; len(w.IDs) != 0 || w.Go != "" {
		t.Errorf("Done: place gives %+v, want no place", w)
	}
	b, err := os.ReadFile(filepath.Join(dir, "Tasks.run.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v schema.RunView
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	if v.Run.Current == nil || v.Run.Current.Body == "" {
		t.Fatalf("the fixture Tasks has no current step in a task: %+v", v.Run.Current)
	}
	goes := "Go to the node"
	if v.Run.State == "stopped" && v.Waiting != nil {
		goes = "Go to the gate"
	}
	if w, c := got["Tasks"], v.Run.Current; w.Go != goes || w.Found != c.Body || len(w.IDs) < 2 || w.IDs[0] != c.Body || w.IDs[1] != c.Top {
		t.Errorf("Tasks: place gives %+v, want %q, the body node %s of the task, then %s", w, goes, c.Body, c.Top)
	}
}
