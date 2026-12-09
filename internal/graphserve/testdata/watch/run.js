// The checker of the graph editor's watch.js: what the page shows of a run. It loads layout.js and watch.js as a page
// does, as plain scripts with no browser, and checks YggWatch.total, YggWatch.every and YggWatch.top on the run views
// of a folder against the rules, which it works out again from each view. It prints one line for each broken rule
// and exits 1 when there is one; with none it prints one line that starts with "ok", then for each run a line
// "top NAME JSON" with what top gave, for the Go test to hold.
//
//   node run.js LAYOUT.JS WATCH.JS DIR [refresh]
//
// DIR holds, for each run, NAME.run.json, the run view (ygg.run-view/v1), and NAME.view.json, the map of the pack it
// pinned (ygg.graph-view/v1), which is left out for a pack that gives none. The time "now" of each run is 65 s after
// its last line.
//
// The rules (watch spec §3.4, §3.9 and §3.10)
//
// - total(time, now) is ms, and with since the milliseconds from since to now added. A now before since adds nothing.
// - every(view) is 3000 while run.state is running; 15000 while it is stopped, paused, interrupted or unknown; 0 when
//   it is done or failed.
// - top(view, layout, now) gives the run's id, its graph and version, the word of its state, its time with the time
//   waiting for a person and the time stopped, the spend, the time since the last line, the stage of current, the
//   task counts, and what the asking does. The stage of current is the stage of the layout that holds current.top,
//   or current.top alone when no stage does: its time is from the earliest first of its nodes to the latest last, or
//   to now while a node of it still runs (its time has since); its wait is the sum of the totals of its gates (the
//   stage's gate, and every node the layout has as a gate), and while the run waits at a gate that is not one of them
//   (a gate in the body of tasks), the wait under way from waiting.since (ruling 10).
//
// With "refresh" it checks what every gives as the state of one run's views changes: it runs, waits, is paused, is
// interrupted, ends; and that it gives 0 to a failed run too.
//
// With "marks" it checks YggWatch.marks(view, layout, task, now, open) on each run whose pack gives a map, laid out
// three ways: with everything open; with every stage and every top-level frame closed; with the top-level frames
// closed and the stages open. open is the layout with everything open. For each, and for every box and every stage of
// the layout (watch spec §3.4, §3.10):
//
// - There is a mark { state, time, wait, sent, words }: state is one of the eight states of a node, or "" for a box of
//   the body of a foreach when no task is shown; time is null or milliseconds; wait is null, or a stage's milliseconds
//   of wait; sent is a count of rejections; words is a text. marks changes nothing of the layout it is given: a mark
//   moves no box.
// - A box of a node takes the node's state; its time is the node's total at now once it has a first, else null.
// - A box of the body of a foreach takes the state of the task that is shown: the task picked, else the task that is
//   doing, else none ("" and no time). A box the view has no node for (a loop's implementer, checks and reviewers)
//   takes the state of the box that holds it, with no time and no words.
// - A frame, open or closed, takes the state of its node, which is the state of what it holds in the order of spec
//   §3.4: waiting, paused, failed, interrupted, running, when it or a node, a reviewer, an item or a task inside it has
//   that state, else its own. The checker works that order out again from what the frame holds.
// - A stage, open or closed, takes the first state of that order among its nodes; else skipped when all are skipped,
//   done when all are done or skipped, else todo. Its time is from the earliest first of its nodes to the latest last,
//   or to now while one of them runs; null while none has started. Its wait is the time of its gates, which are the
//   stage's gate and the nodes of kind gate in the open layout (a loop that passed is none), with the wait under way at
//   a gate the run waits at inside it (ruling 10). Its sent is its nodes' rejections; its words their returns, then
//   "N of M done" when it is to do with some of its nodes done (ruling 12).
// - A node's sent is its rejections. Its words: a loop's attempt and limit ("attempt 2 of 3") once it has one, and
//   its open findings; the task counts of a foreach ("5 of 11", and the blocked), and on the open frame the task its
//   body shows ("shows <slug>"); "returned N×" for its returns; and for a loop or a fanout to do, "N of M done" of the
//   nodes of the view it holds at any depth in the open layout. They are joined with " · ".
// - A stage and a frame have the same mark open and closed, but for the task an open foreach says it shows.
// - markText(mark, drop) writes state, "sent back N×", time, wait ("N waiting for a person", a second or more), words,
//   leaving out the wait (drop 1), the time too (2), the words too (3), never the state or the rejections (ruling 11).
//   A loop that passed in its first attempt adds nothing to its stage's wait, in top as in marks.
//
// It prints, for the Go test to hold, a line "marks NAME LAYOUT TASK JSON" for each run, layout (open, closed) and
// task ("-" for none picked), and on the run with tasks also for the first task picked and for a copy of the view with
// no task doing ("idle").
"use strict";

const fs = require("fs");
const path = require("path");
const vm = require("vm");

const SHOWN = 40; // broken rules printed at most
const AFTER = 65000; // now is this long after a run's last line

const broken = [];
function fail(rule) {
  broken.push(rule);
}

const [layoutFile, watchFile, dir, mode] = process.argv.slice(2);
vm.runInThisContext(fs.readFileSync(layoutFile, "utf8"));
vm.runInThisContext(fs.readFileSync(watchFile, "utf8"));
const W = globalThis.YggWatch;
if (!W || typeof W.total !== "function" || typeof W.every !== "function" || typeof W.top !== "function") {
  console.log("watch.js sets no YggWatch with total, every and top");
  process.exit(1);
}

// at is the milliseconds of a date-time of the view.
function at(text) {
  return new Date(text.replace(/(\.\d{3})\d+/, "$1")).getTime();
}

// span is a time in the words of the page: seconds under a minute, then minutes, hours and days.
function span(ms) {
  const s = Math.floor(Math.max(ms, 0) / 1000);
  if (s < 60) return s + " s";
  const m = Math.floor(s / 60);
  if (m < 60) return m + "m";
  const h = Math.floor(m / 60);
  if (h < 24) return h + "h " + (m % 60) + "m";
  return Math.floor(h / 24) + "d " + (h % 24) + "h";
}

function want(name, what, got, expected) {
  if (got !== expected) fail(name + ": " + what + " is " + JSON.stringify(got) + ", want " + JSON.stringify(expected));
}

const runs = fs
  .readdirSync(dir)
  .filter((f) => f.endsWith(".run.json"))
  .map((f) => f.slice(0, -".run.json".length))
  .sort();
const views = new Map();
for (const name of runs) {
  const view = JSON.parse(fs.readFileSync(path.join(dir, name + ".run.json"), "utf8"));
  const mapFile = path.join(dir, name + ".view.json");
  const map = fs.existsSync(mapFile) ? JSON.parse(fs.readFileSync(mapFile, "utf8")) : null;
  views.set(name, { view: view, map: map, plan: map ? YggLayout.layout(map) : null });
}

const PACE = { running: 3000, stopped: 15000, paused: 15000, interrupted: 15000, unknown: 15000, done: 0, failed: 0 };

// withState is a copy of a view whose run has another state.
function withState(view, s) {
  const copy = JSON.parse(JSON.stringify(view));
  copy.run.state = s;
  return copy;
}

// ---- total

function checkTotal(name, what, time, now) {
  const expected = time.since ? time.ms + Math.max(0, now - at(time.since)) : time.ms;
  want(name, "total of " + what, W.total(time, now), expected);
  if (time.since) {
    want(name, "total of " + what + " a minute before its since", W.total(time, at(time.since) - 60000), time.ms);
    want(name, "total of " + what + " 1 s after its since", W.total(time, at(time.since) + 1000), time.ms + 1000);
  }
}

// ---- top, worked out again

const WORDS = {
  running: "running",
  stopped: "waiting for a person",
  paused: "paused",
  interrupted: "interrupted",
  unknown: "unknown",
  failed: "failed",
  done: "done",
};

function stageOf(view, plan, now) {
  const current = view.run.current;
  if (!current) return null;
  const stage = plan ? plan.stages.find((s) => s.nodes.includes(current.top)) : undefined;
  const ids = stage ? stage.nodes : [current.top];
  const kinds = new Map(plan ? plan.boxes.map((b) => [b.id, b.kind]) : []);
  const nodes = view.nodes.filter((n) => ids.includes(n.id));
  const firsts = nodes.filter((n) => n.first).map((n) => at(n.first));
  const lasts = nodes.filter((n) => n.last).map((n) => at(n.last));
  let ms = null;
  if (firsts.length > 0) {
    const first = Math.min(...firsts);
    const end = nodes.some((n) => n.time.since) ? now : lasts.length > 0 ? Math.max(...lasts) : first;
    ms = Math.max(0, end - first);
  }
  let wait = 0;
  const gates = nodes.filter((n) => kinds.get(n.id) === "gate" || (stage && n.id === stage.gate));
  for (const n of gates) wait += W.total(n.time, now);
  const waiting = view.run.state === "stopped" ? view.waiting : null;
  if (waiting && !gates.some((n) => n.id === waiting.node)) wait += Math.max(0, now - at(waiting.since));
  return { name: stage ? stage.name : current.top, staged: !!stage, ms: ms, wait: wait };
}

function expectedTop(view, plan, now) {
  const r = view.run;
  const time = W.total(r.time, now), wait = W.total(r.waiting_for_person, now), stopped = W.total(r.stopped_time, now);
  const extra = [];
  if (wait >= 1000) extra.push(span(wait) + " waiting for a person");
  if (stopped >= 1000) extra.push(span(stopped) + " stopped");
  const last = r.last_event ? Math.max(0, now - at(r.last_event)) : null;
  const stage = stageOf(view, plan, now);
  let stageWords = "";
  if (stage) {
    stageWords = "Stage: " + stage.name;
    if (stage.ms !== null) stageWords += ", for " + span(stage.ms);
    if (stage.wait >= 1000) stageWords += " (" + span(stage.wait) + " waiting for a person)";
  }
  const c = view.task_counts;
  const pace = PACE[r.state];
  return {
    run: "Run " + r.id,
    graph: r.graph_version ? r.graph + " " + r.graph_version : r.graph,
    state: WORDS[r.state],
    time: span(time) + (extra.length > 0 ? " (" + extra.join(", ") + ")" : ""),
    spend: (r.usage.cost_estimated ? "about " : "") + r.usage.cost_usd.toFixed(2) + " USD",
    last: last === null ? "no event yet" : "last event " + span(last) + " ago",
    stage: stageWords,
    tasks: c.total > 0 ? "Tasks: " + c.done + " done · " + c.doing + " running · " + c.blocked + " blocked · " + c.todo + " to do (of " + c.total + ")" : "",
    asks: pace === 0 ? "The run has ended: the page asks no more." : "Asks again every " + pace / 1000 + " s.",
    ms: { time: time, wait: wait, stopped: stopped, last: last, stage: stage ? stage.ms : null, stageWait: stage ? stage.wait : 0 },
  };
}

function checkTop(name, view, plan, now) {
  const got = W.top(view, plan, now);
  const expected = expectedTop(view, plan, now);
  for (const key of ["run", "graph", "state", "time", "spend", "last", "stage", "tasks", "asks"]) {
    want(name, "top." + key, got[key], expected[key]);
  }
  for (const key of Object.keys(expected.ms)) {
    want(name, "top.ms." + key, got.ms && got.ms[key], expected.ms[key]);
  }
  if (typeof got.why !== "string") fail(name + ": top.why is not a text");
  const r = view.run;
  if (r.state === "stopped" && view.waiting && !got.why.includes(view.waiting.node)) {
    fail(name + ": a run that waits does not say the gate it waits at: " + JSON.stringify(got.why));
  }
  if (r.state === "paused" && r.paused && !(got.why.includes(r.paused.node) && got.why.includes(r.paused.reason))) {
    fail(name + ": a paused run does not say where and why: " + JSON.stringify(got.why));
  }
  if (r.error && !got.why.includes(r.error)) fail(name + ": the run's error is not said: " + JSON.stringify(got.why));
  // A second later, a time that still runs is a second more, from the same view: the page counts it.
  if (r.time.since) {
    const later = W.top(view, plan, now + 1000);
    want(name, "top.ms.time a second later", later.ms && later.ms.time, expected.ms.time + 1000);
  }
  return got;
}

// ---- refresh: what every gives as one run runs, waits, ends

function checkRefresh() {
  const base = views.get("Gate");
  const done = views.get("Done");
  if (!base || !done) {
    fail("refresh needs the runs Gate and Done");
    return;
  }
  const steps = [
    ["running", withState(base.view, "running"), 3000],
    ["waiting", base.view, 15000],
    ["paused", withState(base.view, "paused"), 15000],
    ["interrupted", withState(base.view, "interrupted"), 15000],
    ["done", done.view, 0],
    ["failed", withState(base.view, "failed"), 0],
  ];
  for (const [what, view, pace] of steps) want("refresh", "every of a run " + what, W.every(view), pace);
}

// ---- marks, worked out again

const STATES = ["todo", "running", "done", "failed", "paused", "waiting", "skipped", "interrupted"];
const ORDER = ["waiting", "paused", "failed", "interrupted", "running"]; // spec §3.4, for a frame and a stage
const FRAMES = ["loop", "foreach", "fanout"];
const NONE = { state: "", time: null, wait: null, sent: 0, words: "" };
const printed = [];

function counted(n, one) {
  return n + " " + (n === 1 ? one : one + "s");
}

// first is the first state of ORDER among states, or "".
function first(states) {
  return ORDER.find((s) => states.includes(s)) || "";
}

// shownTask is the task whose states the body of a foreach shows: the one picked, else the one that is doing.
function shownTask(view, task) {
  return (task && view.tasks.find((t) => t.slug === task)) || view.tasks.find((t) => t.status === "doing") || null;
}

// doneOf is "N of M done" for a stage or a frame to do with some of its nodes done, else "".
function doneOf(state, nodes) {
  const done = nodes.filter((n) => n.state === "done").length;
  return state === "todo" && done > 0 ? done + " of " + nodes.length + " done" : "";
}

function nodeWords(n, box, view, shown, held) {
  const parts = [];
  if (n.loop && n.loop.attempt > 0) parts.push("attempt " + n.loop.attempt + " of " + n.loop.limit);
  if (n.loop && n.loop.open > 0) parts.push(counted(n.loop.open, "finding") + " open");
  if (box.kind === "foreach" && view.task_counts.total > 0) {
    parts.push(view.task_counts.done + " of " + view.task_counts.total);
    if (view.task_counts.blocked > 0) parts.push(view.task_counts.blocked + " blocked");
    if (!box.closed && shown) parts.push("shows " + shown.slug);
  }
  if (n.returns > 0) parts.push("returned " + n.returns + "×");
  if (doneOf(n.state, held)) parts.push(doneOf(n.state, held));
  return parts.join(" · ");
}

// stageMark works the mark of a stage out from its nodes.
function stageMark(view, stage, open, now) {
  const nodes = view.nodes.filter((n) => stage.nodes.includes(n.id));
  if (nodes.length === 0) return NONE;
  const states = nodes.map((n) => n.state);
  let s = first(states);
  if (!s) s = states.every((x) => x === "skipped") ? "skipped" : states.every((x) => x === "done" || x === "skipped") ? "done" : "todo";
  const firsts = nodes.filter((n) => n.first).map((n) => at(n.first));
  const lasts = nodes.filter((n) => n.last).map((n) => at(n.last));
  let time = null;
  if (firsts.length > 0) {
    const end = nodes.some((n) => n.time.since) ? now : lasts.length > 0 ? Math.max(...lasts) : Math.min(...firsts);
    time = Math.max(0, end - Math.min(...firsts));
  }
  // The gates are the stage's and the nodes the open layout draws as gates.
  const gates = nodes.filter((n) => n.id === stage.gate || open.boxes.some((b) => b.id === n.id && b.kind === "gate"));
  let wait = 0;
  for (const n of gates) wait += W.total(n.time, now);
  const waiting = view.run.state === "stopped" ? view.waiting : null;
  const current = view.run.current;
  if (waiting && current && stage.nodes.includes(current.top) && !gates.some((n) => n.id === waiting.node)) {
    wait += Math.max(0, now - at(waiting.since));
  }
  const parts = [];
  const rejections = nodes.reduce((sum, n) => sum + n.rejections, 0), returns = nodes.reduce((sum, n) => sum + n.returns, 0);
  if (returns > 0) parts.push("returned " + returns + "×");
  if (doneOf(s, nodes)) parts.push(doneOf(s, nodes));
  return { state: s, time: time, wait: wait, sent: rejections, words: parts.join(" · ") };
}

// expectedMarks works the mark of every box and stage of a layout out again.
function expectedMarks(view, layout, task, now, open) {
  const boxes = new Map(layout.boxes.map((b) => [b.id, b]));
  const shown = shownTask(view, task);
  const inBody = (box) => {
    for (let p = boxes.get(box.parent); p; p = boxes.get(p.parent)) if (p.kind === "foreach") return true;
    return false;
  };
  const got = new Map();
  function mark(box) {
    if (got.has(box.id)) return got.get(box.id);
    let m;
    const stage = layout.stages.find((s) => s.id === box.id);
    if (box.kind === "stage" && stage) m = stageMark(view, stage, open, now);
    else if (inBody(box) && !shown) m = NONE;
    else {
      const n = (inBody(box) ? shown.nodes : view.nodes).find((x) => x.id === box.id);
      // what a loop or a fanout holds: the nodes of the view under it in the open layout, outside a body
      const all = new Map(open.boxes.map((b) => [b.id, b]));
      const under = (b) => {
        for (let p = all.get(b.parent); p; p = all.get(p.parent)) if (p.id === box.id) return true;
        return false;
      };
      const held = ["loop", "fanout"].includes(box.kind) && !inBody(box)
        ? open.boxes.filter(under).map((b) => view.nodes.find((x) => x.id === b.id)).filter((x) => x)
        : [];
      if (n) m = { state: n.state, time: n.first ? W.total(n.time, now) : null, wait: null, sent: n.rejections, words: nodeWords(n, box, view, shown, held) };
      else if (boxes.has(box.parent)) m = Object.assign({}, NONE, { state: mark(boxes.get(box.parent)).state });
      else m = NONE;
    }
    got.set(box.id, m);
    return m;
  }
  for (const box of layout.boxes) mark(box);
  for (const stage of layout.stages) got.set(stage.id, stageMark(view, stage, open, now));
  return got;
}

// heldStates are the states of what a top-level frame holds: the nodes and reviewers of the view under it in the open
// layout, the items of a fanout, and every task's nodes for a foreach.
function heldStates(view, open, frame) {
  const boxes = new Map(open.boxes.map((b) => [b.id, b]));
  const under = (box) => {
    for (let p = boxes.get(box.parent); p; p = boxes.get(p.parent)) if (p.id === frame.id) return true;
    return false;
  };
  const states = [];
  for (const box of open.boxes) {
    const n = under(box) && view.nodes.find((x) => x.id === box.id);
    if (n) states.push(n.state);
  }
  for (const item of frame.items || []) states.push(item.state);
  if (open.boxes.some((b) => b.id === frame.id && b.kind === "foreach")) {
    for (const t of view.tasks) for (const n of t.nodes) states.push(n.state);
  }
  return states;
}

const KEYS = ["state", "time", "wait", "sent", "words"];

function sameMark(a, b) {
  return a && b && KEYS.every((k) => a[k] === b[k]);
}

function checkMarks(name, view, map, now) {
  const open = YggLayout.layout(map);
  const frames = map.nodes.filter((n) => FRAMES.includes(n.kind)).map((n) => n.id);
  const ways = { open: [], closed: open.stages.map((s) => s.id).concat(frames), frames: frames };
  const tasks = [["-", ""]];
  if (view.tasks.length > 0) tasks.push([view.tasks[0].slug, view.tasks[0].slug]);
  const byWay = {};
  for (const [way, closed] of Object.entries(ways)) {
    for (const [label, task] of tasks) {
      const layout = YggLayout.layout(map, closed);
      const before = JSON.stringify(layout);
      let got;
      try {
        got = W.marks(view, layout, task, now, open);
      } catch (e) {
        fail(name + " " + way + ": marks throws: " + e);
        continue;
      }
      if (JSON.stringify(layout) !== before) fail(name + " " + way + ": marks changed the layout it was given");
      if (!(got instanceof Map)) {
        fail(name + " " + way + ": marks gives " + JSON.stringify(got) + ", want a Map from the id of a box to its mark");
        continue;
      }
      const want = expectedMarks(view, layout, task, now, open);
      const shown = shownTask(view, task);
      for (const [id, w] of want) {
        const m = got.get(id);
        const said = name + " " + way + " task " + label + ": the mark of " + id;
        if (!m) {
          fail(said + " is missing");
          continue;
        }
        if (!(STATES.includes(m.state) || (m.state === "" && !shown))) fail(said + " has the state " + JSON.stringify(m.state));
        if (!(m.time === null || (typeof m.time === "number" && m.time >= 0))) fail(said + " has the time " + JSON.stringify(m.time));
        if (!(m.wait === null || (typeof m.wait === "number" && m.wait >= 0))) fail(said + " has the wait " + JSON.stringify(m.wait));
        if (!(Number.isInteger(m.sent) && m.sent >= 0)) fail(said + " has sent " + JSON.stringify(m.sent));
        if (typeof m.words !== "string") fail(said + " has the words " + JSON.stringify(m.words));
        want2(said, m, w);
      }
      for (const id of got.keys()) if (!want.has(id)) fail(name + " " + way + ": a mark for " + id + ", which is no box and no stage of the layout");
      // A closed frame holds the state of what it holds, in the order of spec §3.4.
      for (const box of layout.boxes.filter((b) => b.closed && FRAMES.includes(b.kind))) {
        const n = view.nodes.find((x) => x.id === box.id);
        const held = first([n.state].concat(heldStates(view, open, n))) || n.state;
        if (got.get(box.id) && got.get(box.id).state !== held) fail(name + " " + way + ": the closed frame " + box.id + " is " + got.get(box.id).state + ", what it holds is " + held);
      }
      byWay[way + " " + label] = got;
      if (way !== "frames") printed.push("marks " + name + " " + way + " " + label + " " + JSON.stringify(Object.fromEntries(got)));
    }
  }
  // A stage, and a frame, are the same open and closed; an open foreach says too which task its body shows.
  for (const [label] of tasks) {
    const o = byWay["open " + label], c = byWay["closed " + label], f = byWay["frames " + label];
    if (!o || !c || !f) continue;
    for (const stage of open.stages) {
      if (!sameMark(o.get(stage.id), c.get(stage.id))) fail(name + ": the stage " + stage.id + " is " + JSON.stringify(c.get(stage.id)) + " closed and " + JSON.stringify(o.get(stage.id)) + " open");
    }
    for (const id of frames) {
      const a = o.get(id), b = f.get(id);
      if (a && b && !sameMark(Object.assign({}, a, { words: a.words.replace(/ · shows [^ ]+/, "") }), b)) {
        fail(name + ": the frame " + id + " is " + JSON.stringify(b) + " closed and " + JSON.stringify(a) + " open");
      }
    }
  }
}

function want2(said, got, expected) {
  for (const key of KEYS) {
    if (got[key] !== expected[key]) fail(said + ": " + key + " is " + JSON.stringify(got[key]) + ", want " + JSON.stringify(expected[key]));
  }
}

// checkOrder gives the nodes of the largest stage of the finished run states the fixtures do not hold together, and
// checks the stage's state: of two states of the order of spec §3.4 the earlier wins, whichever node has it; with
// none of them, skipped when all are skipped, done when all are done or skipped, else todo.
function checkOrder() {
  const done = views.get("Done");
  if (!done || !done.plan) {
    fail("the order of the states needs the run Done and its map");
    return;
  }
  const stage = done.plan.stages.reduce((a, b) => (b.nodes.length > a.nodes.length ? b : a));
  const cases = [];
  ORDER.forEach((a, i) => ORDER.slice(i + 1).forEach((b) => {
    cases.push([[b, a], a], [[a, b], a], [["done", b, "todo", a], a]);
  }));
  cases.push([["skipped", "skipped"], "skipped"], [["done", "skipped"], "done"], [["done", "todo"], "todo"], [["todo", "skipped"], "todo"], [["done"], "done"]);
  for (const [states, expected] of cases) {
    const copy = JSON.parse(JSON.stringify(done.view));
    const ids = stage.nodes.slice(0, states.length);
    for (const n of copy.nodes) {
      if (!stage.nodes.includes(n.id)) continue;
      const k = ids.indexOf(n.id);
      n.state = k >= 0 ? states[k] : states[states.length - 1];
    }
    const got = W.marks(copy, YggLayout.layout(done.map, [stage.id]), "", at(copy.run.last_event) + AFTER, done.plan).get(stage.id);
    if (!got || got.state !== expected) fail("the stage " + stage.id + " whose nodes are " + states.join(", ") + " is " + (got && got.state) + ", want " + expected);
    const all = copy.nodes.filter((n) => stage.nodes.includes(n.id)), finished = all.filter((n) => n.state === "done").length;
    const words = expected === "todo" && finished > 0 ? finished + " of " + all.length + " done" : "";
    if (got && got.words !== words) fail("the stage " + stage.id + " whose nodes are " + states.join(", ") + " says " + JSON.stringify(got.words) + ", want " + JSON.stringify(words));
  }
  // A loop to do with a reviewer done says how many of its nodes are done (ruling 12), open and closed.
  const loop = views.get("Loop");
  if (loop && loop.plan) {
    const copy = JSON.parse(JSON.stringify(loop.view));
    const build = copy.nodes.find((n) => n.loop);
    const inner = loop.plan.boxes.filter((b) => b.kind === "reviewer").map((b) => copy.nodes.find((n) => n.id === b.id)).filter((n) => n);
    build.state = "todo";
    inner.forEach((n, i) => { n.state = i === 0 ? "done" : "todo"; });
    for (const closed of [[], [build.id]]) {
      const got = W.marks(copy, YggLayout.layout(loop.map, closed), "", at(copy.run.last_event) + AFTER, loop.plan).get(build.id);
      want("Loop to do with one reviewer done", "the words of " + build.id + (closed.length ? ", closed" : ""), got && got.words,
        ["attempt " + build.loop.attempt + " of " + build.loop.limit, "1 of " + inner.length + " done"].join(" · "));
    }
  }
}

// checkPassedLoop gives the loop of the run Loop one attempt, which passed: a loop's run ends passed as an auto-passed
// gate's does, and it is no gate. Its time adds nothing to its stage's wait, in the top line as in the stage's mark:
// the wait is the waiting gate's alone.
function checkPassedLoop() {
  const loop = views.get("Loop");
  if (!loop || !loop.plan) {
    fail("a loop that passed needs the run Loop and its map");
    return;
  }
  const copy = JSON.parse(JSON.stringify(loop.view));
  const build = copy.nodes.find((n) => n.loop && n.runs.length > 0);
  if (!build) {
    fail("the run Loop has no loop with a run");
    return;
  }
  build.runs = [Object.assign({}, build.runs[build.runs.length - 1], { result: "passed" })];
  const now = at(copy.run.last_event) + AFTER;
  const stage = loop.plan.stages.find((s) => s.nodes.includes(build.id));
  const gate = copy.nodes.find((n) => n.id === copy.waiting.node);
  const wait = W.total(gate.time, now);
  want("Loop with one attempt that passed", "the stage's wait in top", W.top(copy, loop.plan, now).ms.stageWait, wait);
  for (const closed of [[], [stage.id]]) {
    const m = W.marks(copy, YggLayout.layout(loop.map, closed), "", now, loop.plan).get(stage.id);
    want("Loop with one attempt that passed", "the wait of the stage's mark, " + (closed.length ? "closed" : "open"), m && m.wait, wait);
  }
}

// checkWords holds markText's order and what each drop leaves out (ruling 11): never the state or the rejections.
function checkWords() {
  const mark = { state: "done", time: 25 * 60000, wait: 12 * 60000, sent: 1, words: "returned 1×" };
  const cases = [
    [mark, 0, "done · sent back 1× · 25m · 12m waiting for a person · returned 1×"],
    [mark, 1, "done · sent back 1× · 25m · returned 1×"],
    [mark, 2, "done · sent back 1× · returned 1×"],
    [mark, 3, "done · sent back 1×"],
    [Object.assign({}, mark, { sent: 0, wait: 999 }), 0, "done · 25m · returned 1×"],
    [Object.assign({}, mark, { state: "todo", time: null, wait: null, sent: 0, words: "2 of 5 done" }), 0, "to do · 2 of 5 done"],
    [Object.assign({}, NONE), 0, ""],
  ];
  if (typeof W.markText !== "function" || typeof W.markParts !== "function") {
    fail("watch.js sets no YggWatch.markText and markParts");
    return;
  }
  for (const [m, drop, text] of cases) want("markText", JSON.stringify(m) + " with drop " + drop, W.markText(m, drop), text);
  want("markParts", "of a mark", JSON.stringify(W.markParts(mark)),
    JSON.stringify({ head: "done · sent back 1×", time: "25m", wait: "12m waiting for a person", words: "returned 1×" }));
}

// idle is a copy of a view with no task doing: the one that was is to do again.
function idle(view) {
  const copy = JSON.parse(JSON.stringify(view));
  for (const t of copy.tasks) if (t.status === "doing") t.status = "todo";
  return copy;
}

if (mode === "marks") {
  if (typeof W.marks !== "function") {
    console.log("watch.js sets no YggWatch.marks");
    process.exit(1);
  }
  let laid = 0;
  for (const [name, { view, map }] of views) {
    if (!map) continue;
    laid++;
    const now = at(view.run.last_event || view.run.updated) + AFTER;
    checkMarks(name, view, map, now);
    if (view.tasks.some((t) => t.status === "doing")) {
      const quiet = idle(view);
      const layout = YggLayout.layout(map);
      const got = W.marks(quiet, layout, "", now, layout);
      const want = expectedMarks(quiet, layout, "", now, layout);
      for (const [id, w] of want) want2(name + " idle: the mark of " + id, got.get(id) || {}, w);
      printed.push("marks " + name + " open idle " + JSON.stringify(Object.fromEntries(got)));
    }
  }
  if (laid === 0) fail("no run gives a map: marks was checked on nothing");
  checkOrder();
  checkPassedLoop();
  checkWords();
} else if (mode === "refresh") {
  checkRefresh();
} else {
  for (const [name, { view, plan }] of views) {
    const now = at(view.run.last_event || view.run.updated) + AFTER;
    for (const s of Object.keys(PACE)) want(name, "every as " + s, W.every(withState(view, s)), PACE[s]);
    checkTotal(name, "run.time", view.run.time, now);
    checkTotal(name, "run.waiting_for_person", view.run.waiting_for_person, now);
    checkTotal(name, "run.stopped_time", view.run.stopped_time, now);
    for (const n of view.nodes) checkTotal(name, "node " + n.id, n.time, now);
    views.get(name).top = checkTop(name, view, plan, now);
  }
}

if (broken.length > 0) {
  for (const rule of broken.slice(0, SHOWN)) console.log(rule);
  if (broken.length > SHOWN) console.log("and " + (broken.length - SHOWN) + " more");
  process.exit(1);
}
if (mode === "refresh") {
  console.log("ok: every gives 3 s to a run that runs, 15 s to one that waits, and 0 to one that ended");
} else if (mode === "marks") {
  console.log("ok: the marks of " + views.size + " runs");
  for (const line of printed) console.log(line);
} else {
  console.log("ok: " + views.size + " runs");
  for (const [name, { top }] of views) console.log("top " + name + " " + JSON.stringify(top));
}
