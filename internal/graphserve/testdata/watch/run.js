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
//   to now while a node of it still runs (its time has since); its wait is the sum of the totals of its gates, and
//   while the run waits at a gate that is not one of them (a gate in the body of tasks), the wait under way from
//   waiting.since (ruling 10).
//
// With "refresh" it checks what every gives as the state of one run's views changes: it runs, waits, is paused, is
// interrupted, ends; and that it gives 0 to a failed run too.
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
  views.set(name, { view: view, plan: map ? YggLayout.layout(map) : null });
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

if (mode === "refresh") {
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
} else {
  console.log("ok: " + views.size + " runs");
  for (const [name, { top }] of views) console.log("top " + name + " " + JSON.stringify(top));
}
