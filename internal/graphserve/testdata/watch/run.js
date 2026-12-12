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
// - every(view) is 3000 while run.state is running; 15000 while it is stopped, paused, interrupted, unknown or failed
//   (ygg resume restarts a failed run: ruling 14); 0 when it is done. every(view, moved, now) is 3000 in any state but
//   done for a minute after moved, the page's clock when the run last moved, and as every(view) after it.
// - changed(before, after) is true when the state or the last line of the run differ, and false for a first view.
// - turns(before, after) is true when the run runs and its last line differs, and false for a first view, for the same
//   line, and for a new line of a run in any other state (DESIGN.md, The Serpent Rule).
// - top(view, layout, now) gives the run's id, its graph and version, the word of its state, its time with the time
//   waiting for a person and the time stopped, the spend, the time since the last line ("no new event for" it, and
//   stale, when the run runs and its last line is 10 minutes old or more), the stage of current, the task counts (the
//   task whose gate the run waits at counted as waiting for you, not running), and for a run that is done its outcome:
//   when it finished, the gates approved and sent back, the tasks done. The stage of current is the stage of the layout that holds current.top,
//   or current.top alone when no stage does: its time is from the earliest first of its nodes to the latest last, or
//   to now while a node of it still runs (its time has since); its wait is the time of the runs that were waits for a
//   person (approved, rejected, waiting) of its nodes, and of every task's nodes that copy a box of the body of a
//   foreach among them: a wait at a gate in the body of tasks counts, decided or under way (ruling 10), and once.
//
// With "refresh" it checks what every gives as the state of one run's views changes: it runs, waits, is paused, is
// interrupted, fails and is asked on (ruling 14), ends; and that a run that moved is asked for every 3 s for a minute.
//
// With "gate" it checks gate(view) on each run stopped at a gate whose file the view holds: why, decides, more,
// rejects and file, read again from the file's lines; and since(view, mark, now): "" with no mark and with nothing
// after it, and from a mark before the run's first line, the answers at its gates, its nodes done and its state.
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
//   or to now while one of them runs; null while none has started. Its wait is the time of the runs that were waits
//   for a person (approved, rejected, waiting) of its nodes and of the tasks' copies of the body of a foreach among
//   them, in the open layout (a loop that passed is none). Its sent is the rejections of the same nodes; its words
//   their returns, then "N of M done" when it is to do with some of its nodes done (ruling 12).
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
//
// With "rows" it checks YggWatch.rows(view, what, now, id, task) on each run, the tables of the side panel and of the
// fields (watch spec §3.10): a list of rows, each a list of { key, value }, every value a text, and the same keys in the
// same order in every row of a table. It works each table out again from the view:
//
// - tasks: for each task of the view, in its order: Task, its slug; Title; Status, the word of its status (to do,
//   running, done, blocked); Step, the body node of the step at position when it is the task's, else ""; Attempt, the
//   attempt of the task's loop, "a of l", from the loop at its step, else its last loop with an attempt, else "";
//   Time, its time at now once it started (ms more than 0, or since), else ""; Note, why it is blocked, or "".
// - items, of the fanout id: for each item: Item, its id; State, the word of its state; Attempt; Time, at now once it
//   ran, else ""; Note, the note of its last run, or "".
// - runs, of the node id, a node of the view, else of the task shown (the one picked, else the one that is doing): for
//   each run: Attempt, or "" for 0; Start, the clock time of its start in the page's time zone, HH:MM:SS, with the date
//   before it when that is not the date of now; Time, at now; Result, the word of its result (gave up, sent back, else
//   the result); Note, or "".
// - sessions: for each session: Task or item, its task's slug, else its item, else ""; Node, its box; Role; Attempt,
//   the loop's "a of l" for a session under a loop, else its attempt; Attempt's time, from the start of the loop's
//   attempt, else from its own start, to now; Task's time, the time of its task at now, or "".
// - unplaced: for each name with no place: Name; Lines, how many; The lines, one line of text for each of the first
//   lines, "#seq event at HH:MM:SS", and "…and N more" for those past them.
//
// An unknown table, an id of no node, and a node with no items give no row. Every value is the text of the view as it
// is: a name, a note or a reason is never escaped, cut or changed (review focus 3). YggWatch.ledgerWords(view) says
// nothing while every line of the ledger parses, and else how many do not and where the first is, and that ygg
// metrics verifies the ledger. It prints for each table a line "rows JSON", the JSON { name, what, id, task, rows },
// for the Go test to hold.
//
// YggWatch.noRuns(view, id, task), what the table of the runs of a node says with no row, is "It has not run." for a
// node of the view; for a body node of a foreach, which runs only in a task, "It has not run in the task <slug>." with
// the task shown (picked, else doing), and with none shown, "Pick a task in the tasks table to see its runs.": on each
// run, and on a copy with no task doing.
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
  if (typeof expected === "object" && expected !== null ? JSON.stringify(got) === JSON.stringify(expected) : got === expected) return;
  fail(name + ": " + what + " is " + JSON.stringify(got) + ", want " + JSON.stringify(expected));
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

const PACE = { running: 3000, stopped: 15000, paused: 15000, interrupted: 15000, unknown: 15000, failed: 15000, done: 0 };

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

// WAITS are the results of a run that was a wait for a person.
const WAITS = new Set(["approved", "rejected", "waiting"]);

// waitsOf gives what the nodes ids of a stage were waited at and sent back: the runs of WAITS and the rejections of the
// nodes, and of the nodes of every task whose box is in the body of a foreach among them, in the open layout.
function waitsOf(view, ids, open, now) {
  const counted = view.nodes.filter((n) => ids.includes(n.id));
  if (open) {
    const parent = new Map(open.boxes.map((b) => [b.id, b.parent]));
    const foreachs = open.boxes.filter((b) => b.kind === "foreach" && ids.includes(b.id)).map((b) => b.id);
    const inBody = (id) => {
      for (let p = parent.get(id); p; p = parent.get(p)) if (foreachs.includes(p)) return true;
      return false;
    };
    for (const t of view.tasks) counted.push(...t.nodes.filter((n) => inBody(n.id)));
  }
  let wait = 0, sent = 0;
  for (const n of counted) {
    sent += n.rejections;
    wait += n.runs.filter((r) => WAITS.has(r.result)).reduce((sum, r) => sum + W.total(r.time, now), 0);
  }
  return { wait: wait, sent: sent };
}

function stageOf(view, plan, now) {
  const current = view.run.current;
  if (!current) return null;
  const stage = plan ? plan.stages.find((s) => s.nodes.includes(current.top)) : undefined;
  const ids = stage ? stage.nodes : [current.top];
  const nodes = view.nodes.filter((n) => ids.includes(n.id));
  const firsts = nodes.filter((n) => n.first).map((n) => at(n.first));
  const lasts = nodes.filter((n) => n.last).map((n) => at(n.last));
  let ms = null;
  if (firsts.length > 0) {
    const first = Math.min(...firsts);
    const end = nodes.some((n) => n.time.since) ? now : lasts.length > 0 ? Math.max(...lasts) : first;
    ms = Math.max(0, end - first);
  }
  const wait = waitsOf(view, ids, plan, now).wait;
  return { name: stage ? stage.name : current.top, staged: !!stage, ms: ms, wait: wait };
}

function expectedTop(view, plan, now) {
  const r = view.run;
  const time = W.total(r.time, now), wait = W.total(r.waiting_for_person, now), stopped = W.total(r.stopped_time, now);
  const extra = [];
  if (wait >= 1000) extra.push(span(wait) + " waiting for a person");
  if (stopped >= 1000) extra.push(span(stopped) + " stopped");
  const last = r.last_event ? Math.max(0, now - at(r.last_event)) : null;
  const stale = r.state === "running" && last !== null && last >= 600000;
  const stage = stageOf(view, plan, now);
  let stageWords = "";
  if (stage) {
    stageWords = "Stage: " + stage.name;
    if (stage.ms !== null) stageWords += ", for " + span(stage.ms);
    if (stage.wait >= 1000) stageWords += " (" + span(stage.wait) + " waiting for a person)";
  }
  const c = view.task_counts;
  const waits = r.state === "stopped" && view.waiting && view.waiting.task && view.tasks.some((t) => t.slug === view.waiting.task && t.status === "doing") ? 1 : 0;
  return {
    run: "Run " + r.id,
    graph: r.graph_version ? r.graph + " " + r.graph_version : r.graph,
    state: WORDS[r.state],
    time: span(time) + (extra.length > 0 ? " (" + extra.join(", ") + ")" : ""),
    spend: (r.usage.cost_estimated ? "about " : "") + r.usage.cost_usd.toFixed(2) + " USD",
    last: last === null ? "no event yet" : stale ? "no new event for " + span(last) : "last event " + span(last) + " ago",
    stale: stale,
    stage: stageWords,
    tasks: c.total > 0 ? "Tasks: " + c.done + " done · " + (waits ? "1 waiting for you · " : "") + (c.doing - waits) + " running · " + c.blocked + " blocked · " + c.todo + " to do (of " + c.total + ")" : "",
    ms: { time: time, wait: wait, stopped: stopped, last: last, stage: stage ? stage.ms : null, stageWait: stage ? stage.wait : 0 },
  };
}

function checkTop(name, view, plan, now) {
  const got = W.top(view, plan, now);
  const expected = expectedTop(view, plan, now);
  for (const key of ["run", "graph", "state", "time", "spend", "last", "stale", "stage", "tasks"]) {
    want(name, "top." + key, got[key], expected[key]);
  }
  if (typeof got.outcome !== "string") fail(name + ": top.outcome is not a text");
  const r = view.run;
  if ((r.state === "done") !== (got.outcome !== "")) fail(name + ": top.outcome is " + JSON.stringify(got.outcome) + " for a run " + r.state);
  if (r.state === "done" && !got.outcome.startsWith("Finished")) fail(name + ": the outcome does not say when the run finished: " + JSON.stringify(got.outcome));
  // A run that runs with no line for 10 minutes says so (stale), and one with a recent line does not.
  if (r.last_event) {
    const running = withState(view, "running"), late = at(r.last_event) + 600000;
    want(name, "top.stale of a run that runs, 10 minutes after its last line", W.top(running, plan, late).stale, true);
    want(name, "top.last of a run that runs, 10 minutes after its last line", W.top(running, plan, late).last, "no new event for 10m");
    want(name, "top.stale of a run that runs, 9 minutes after its last line", W.top(running, plan, late - 60000).stale, false);
  }
  for (const key of Object.keys(expected.ms)) {
    want(name, "top.ms." + key, got.ms && got.ms[key], expected.ms[key]);
  }
  if (typeof got.why !== "string") fail(name + ": top.why is not a text");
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
    ["failed", withState(base.view, "failed"), 15000],
    ["done", done.view, 0],
  ];
  for (const [what, view, pace] of steps) want("refresh", "every of a run " + what, W.every(view), pace);
  const moved = 1000000;
  for (const [what, view, pace] of steps) {
    want("refresh", "every of a run " + what + ", 59 s after it moved", W.every(view, moved, moved + 59000), pace === 0 ? 0 : 3000);
    want("refresh", "every of a run " + what + ", 60 s after it moved", W.every(view, moved, moved + 60000), pace);
  }
  want("refresh", "changed of a first view", W.changed(null, base.view), false);
  want("refresh", "changed of the same view", W.changed(base.view, base.view), false);
  want("refresh", "changed of a view with a new state", W.changed(base.view, withState(base.view, "running")), true);
  const later = JSON.parse(JSON.stringify(base.view));
  later.run.last_event = new Date(at(base.view.run.last_event) + 1000).toISOString();
  want("refresh", "changed of a view with a new line", W.changed(base.view, later), true);
  const running = withState(base.view, "running"), runs = withState(later, "running");
  want("refresh", "turns of a first view", W.turns(null, running), false);
  want("refresh", "turns of a running run with the same line", W.turns(running, running), false);
  want("refresh", "turns of a running run with a new line", W.turns(running, runs), true);
  want("refresh", "turns of a run that stopped at a gate with a new line", W.turns(running, later), false);
  for (const s of ["paused", "interrupted", "unknown", "failed", "done"]) {
    want("refresh", "turns of a run " + s + " with a new line", W.turns(running, withState(later, s)), false);
  }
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
  const { wait, sent } = waitsOf(view, stage.nodes, open, now);
  const parts = [];
  const returns = nodes.reduce((sum, n) => sum + n.returns, 0);
  if (returns > 0) parts.push("returned " + returns + "×");
  if (doneOf(s, nodes)) parts.push(doneOf(s, nodes));
  return { state: s, time: time, wait: wait, sent: sent, words: parts.join(" · ") };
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

// checkTaskWaits holds what a stage that holds tasks counts of the gates of its tasks (I-2): a stage made of tasks
// alone, on the run Tasks, whose first task's gate was decided and whose second task's gate waits. Its wait is the
// time of every task's waits, the decided ones too, and its sent their rejections, in the mark as in the top line; a
// rejection given at the first task's gate adds one to sent and its time to the wait.
function checkTaskWaits() {
  const tasks = views.get("Tasks");
  if (!tasks || !tasks.plan) {
    fail("the waits of the tasks need the run Tasks and its map");
    return;
  }
  const now = at(tasks.view.run.last_event) + AFTER;
  const decided = tasks.view.tasks.some((t) => t.nodes.some((n) => n.runs.some((r) => r.result === "approved")));
  if (!decided) fail("the run Tasks has no task whose gate a person decided");
  const sent = JSON.parse(JSON.stringify(tasks.view));
  const gate = sent.tasks[0].nodes.find((n) => n.runs.some((r) => r.result === "approved"));
  if (gate) {
    gate.rejections++;
    gate.runs.unshift(Object.assign({}, gate.runs[0], { result: "rejected", time: { ms: 60000 } }));
  }
  for (const [what, view] of [["as it is", tasks.view], ["with a rejection at a task's gate", sent]]) {
    const layout = JSON.parse(JSON.stringify(tasks.plan));
    layout.stages.push({ id: "tasks#check", name: "tasks", gate: "", nodes: ["tasks"], x: 0, y: 0, w: 0, h: 0, closed: false });
    const m = W.marks(view, layout, "", now, layout).get("tasks#check");
    const expected = waitsOf(view, ["tasks"], tasks.plan, now);
    want("Tasks " + what, "the wait of a stage of tasks", m && m.wait, expected.wait);
    want("Tasks " + what, "the rejections of a stage of tasks", m && m.sent, expected.sent);
    want("Tasks " + what, "the stage's wait in top", W.top(view, tasks.plan, now).ms.stageWait, expected.wait);
  }
  const base = waitsOf(tasks.view, ["tasks"], tasks.plan, now), more = waitsOf(sent, ["tasks"], tasks.plan, now);
  if (gate && (more.sent !== base.sent + 1 || more.wait !== base.wait + 60000)) {
    fail("a rejection at a task's gate gives the stage of tasks " + JSON.stringify(more) + ", from " + JSON.stringify(base));
  }
}

// checkZeroWait holds that a run stopped at a gate with no gate_pending line, whose waiting has the zero time and an
// error, adds nothing to its stage's wait (M-7): the run Tasks, with its waits under way taken out.
function checkZeroWait() {
  const tasks = views.get("Tasks");
  if (!tasks || !tasks.plan || !tasks.view.waiting) {
    fail("a wait with the zero time needs the run Tasks, its map and its wait");
    return;
  }
  const copy = JSON.parse(JSON.stringify(tasks.view));
  copy.waiting.since = "0001-01-01T00:00:00Z";
  copy.waiting.error = "no line of the ledger names the gate the run waits at";
  for (const n of copy.nodes.concat(...copy.tasks.map((t) => t.nodes))) n.runs = n.runs.filter((r) => r.result !== "waiting");
  const now = at(copy.run.last_event) + AFTER;
  const top = W.top(copy, tasks.plan, now);
  want("Tasks with a wait of the zero time", "the stage's wait in top", top.ms.stageWait, waitsOf(copy, ["tasks"], tasks.plan, now).wait);
  if (!(top.ms.stageWait <= top.ms.time)) fail("Tasks with a wait of the zero time: the stage waited " + top.ms.stageWait + " ms, more than the run's " + top.ms.time);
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

// ---- rows, worked out again

const TASK_WORDS = { todo: "to do", doing: "running", done: "done", blocked: "blocked" };
const STATE_WORDS = { todo: "to do", running: "running", done: "done", failed: "failed", paused: "paused", waiting: "waiting", skipped: "skipped", interrupted: "interrupted" };
const RESULT_WORDS = {
  finished: "finished", failed: "failed", retried: "retried", stopped: "stopped", interrupted: "interrupted", running: "running",
  skipped: "skipped", approved: "approved", rejected: "rejected", passed: "passed", waiting: "waiting", "gave-up": "gave up", "sent-back": "sent back",
};

function two(n) {
  return String(n).padStart(2, "0");
}

// clock is the time of a date of the view in the local time zone, with its date before it when that is not now's.
function clock(ms, now) {
  const d = new Date(ms), n = new Date(now);
  const time = two(d.getHours()) + ":" + two(d.getMinutes()) + ":" + two(d.getSeconds());
  if (d.getFullYear() === n.getFullYear() && d.getMonth() === n.getMonth() && d.getDate() === n.getDate()) return time;
  return d.getFullYear() + "-" + two(d.getMonth() + 1) + "-" + two(d.getDate()) + " " + time;
}

function table(rows) {
  return rows.map((row) => row.map(([key, value]) => ({ key: key, value: value })));
}

function expectedRows(view, what, now, id, task) {
  const shown = shownTask(view, task);
  if (what === "tasks") {
    return table(view.tasks.map((t) => {
      const loops = t.nodes.filter((n) => n.loop && n.loop.attempt > 0);
      const loop = loops.find((n) => n.id === t.step) || loops[loops.length - 1];
      const ran = t.time.ms > 0 || !!t.time.since;
      const waits = view.run.state === "stopped" && view.waiting && view.waiting.task === t.slug;
      return [["Task", t.slug], ["Title", t.title], ["Status", waits ? "waiting for you" : TASK_WORDS[t.status]], ["Step", t.step || ""],
        ["Attempt", loop ? loop.loop.attempt + " of " + loop.loop.limit : ""], ["Time", ran ? span(W.total(t.time, now)) : ""], ["Note", t.why || ""]];
    }));
  }
  if (what === "items") {
    const n = view.nodes.find((x) => x.id === id);
    return table(((n && n.items) || []).map((it) => [["Item", it.id], ["State", STATE_WORDS[it.state]], ["Attempt", String(it.attempt)],
      ["Time", it.runs.length > 0 ? span(W.total(it.time, now)) : ""], ["Note", it.note || ""]]));
  }
  if (what === "runs") {
    const n = view.nodes.find((x) => x.id === id) || (shown && shown.nodes.find((x) => x.id === id));
    return table((n ? n.runs : []).map((r) => [["Attempt", r.attempt > 0 ? String(r.attempt) : ""], ["Start", clock(at(r.start), now)],
      ["Time", span(W.total(r.time, now))], ["Result", RESULT_WORDS[r.result]], ["Note", r.note || ""]]));
  }
  if (what === "sessions") {
    return table(view.sessions.map((s) => {
      const t = s.task ? view.tasks.find((x) => x.slug === s.task) : null;
      return [["Task or item", s.task || s.item || ""], ["Node", s.box], ["Role", s.role], ["Attempt", s.loop ? s.loop.attempt + " of " + s.loop.limit : String(s.attempt)],
        ["Attempt's time", span(now - at(s.loop ? s.loop.since : s.since))], ["Task's time", t ? span(W.total(t.time, now)) : ""]];
    }));
  }
  if (what === "gates") {
    const words = { approved: "approved", rejected: "sent back", waiting: "waiting for you" };
    const all = [];
    const add = (n, task) => {
      for (const r of n.runs) {
        if (!words[r.result]) continue;
        const start = at(r.start), end = r.result === "waiting" ? start : start + r.time.ms;
        all.push([start, [["Gate", n.id], ["Task", task], ["Answer", words[r.result]], ["When", clock(end, now)], ["Note", r.note || ""]]]);
      }
    };
    for (const n of view.nodes) add(n, "");
    for (const t of view.tasks) for (const n of t.nodes) add(n, t.slug);
    return table(all.sort((a, b) => a[0] - b[0]).map((x) => x[1]));
  }
  if (what === "unplaced") {
    return table(view.unplaced.map((u) => {
      const lines = u.lines.map((l) => "#" + l.seq + " " + l.event + " at " + clock(at(l.time), now));
      if (u.count > u.lines.length) lines.push("…and " + (u.count - u.lines.length) + " more");
      return [["Name", u.name], ["Lines", String(u.count)], ["The lines", lines.join("\n")]];
    }));
  }
  return [];
}

// checkRows checks one table and prints it.
function checkRows(name, view, what, now, id, task) {
  let got;
  try {
    got = W.rows(view, what, now, id, task);
  } catch (e) {
    fail(name + ": rows of " + what + " " + id + " throws: " + e);
    return;
  }
  const said = name + ": rows of " + what + (id ? " " + id : "") + (task ? " with the task " + task : "");
  if (!Array.isArray(got)) {
    fail(said + " is " + JSON.stringify(got) + ", want a list");
    return;
  }
  for (const row of got) {
    if (!Array.isArray(row) || !row.every((c) => c && typeof c.key === "string" && typeof c.value === "string" && Object.keys(c).length === 2)) {
      fail(said + ": the row " + JSON.stringify(row) + " is not a list of { key, value } texts");
    }
  }
  const keys = got.length > 0 && Array.isArray(got[0]) ? got[0].map((c) => c && c.key).join() : "";
  if (got.some((row) => !Array.isArray(row) || row.map((c) => c && c.key).join() !== keys)) fail(said + ": the rows do not have the same keys");
  want(said, "the rows", JSON.stringify(got), JSON.stringify(expectedRows(view, what, now, id, task)));
  printed.push("rows " + JSON.stringify({ name: name, what: what, id: id || "", task: task || "", rows: got }));
}

// checkNoRuns holds what the table of the runs of each node says with no row, with no task picked and with each task
// picked.
function checkNoRuns(name, view) {
  if (typeof W.noRuns !== "function") {
    fail("watch.js sets no YggWatch.noRuns");
    return;
  }
  const body = new Set(view.tasks.flatMap((t) => t.nodes.map((n) => n.id)));
  for (const task of [""].concat(view.tasks.map((t) => t.slug))) {
    const shown = shownTask(view, task);
    for (const id of view.nodes.map((n) => n.id).concat(...body)) {
      const expected = view.nodes.some((n) => n.id === id) ? "It has not run."
        : shown ? "It has not run in the task " + shown.slug + "." : "Pick a task in the tasks table to see its runs.";
      want(name, "the words of no run of " + id + (task ? " with the task " + task : ""), W.noRuns(view, id, task), expected);
    }
  }
}

// checkLedger holds the notice of the lines of the ledger that do not parse.
function checkLedger(name, view) {
  if (typeof W.ledgerWords !== "function") {
    fail("watch.js sets no YggWatch.ledgerWords");
    return;
  }
  const expected = (l) => l.unreadable > 0
    ? "Lines of the ledger that do not parse: " + l.unreadable + (l.first_unreadable ? ", the first at line " + l.first_unreadable : "") +
      ". The view leaves them out, and does not verify the ledger: ygg metrics verifies it."
    : "";
  want(name, "the ledger's notice", W.ledgerWords(view), expected(view.ledger));
  const copy = JSON.parse(JSON.stringify(view));
  for (const [unreadable, first] of [[0, 0], [3, 7], [1, 0]]) {
    copy.ledger.unreadable = unreadable;
    if (first) copy.ledger.first_unreadable = first;
    else delete copy.ledger.first_unreadable;
    want(name, "the ledger's notice with " + unreadable + " lines unread", W.ledgerWords(copy), expected(copy.ledger));
  }
  want(name, "the ledger's notice with 3 lines unread", W.ledgerWords(Object.assign({}, view, { ledger: { lines: 9, unreadable: 3, first_unreadable: 7 } })),
    "Lines of the ledger that do not parse: 3, the first at line 7. The view leaves them out, and does not verify the ledger: ygg metrics verifies it.");
}

if (mode === "rows") {
  if (typeof W.rows !== "function") {
    console.log("watch.js sets no YggWatch.rows");
    process.exit(1);
  }
  for (const [name, { view }] of views) {
    const now = at(view.run.last_event || view.run.updated) + AFTER;
    for (const what of ["tasks", "sessions", "unplaced", "gates"]) checkRows(name, view, what, now, "", "");
    for (const n of view.nodes) {
      checkRows(name, view, "runs", now, n.id, "");
      if (n.items) checkRows(name, view, "items", now, n.id, "");
    }
    for (const t of view.tasks) for (const n of t.nodes) checkRows(name, view, "runs", now, n.id, t.slug);
    want(name, "rows of a table of no name", JSON.stringify(W.rows(view, "nothing", now, "", "")), "[]");
    want(name, "runs of no node", JSON.stringify(W.rows(view, "runs", now, "no-such-node", "")), "[]");
    want(name, "items of no node", JSON.stringify(W.rows(view, "items", now, "no-such-node", "")), "[]");
    checkNoRuns(name, view);
    checkNoRuns(name + " idle", idle(view));
    if (typeof W.noRuns === "function" && view.tasks.length > 0) {
      const id = view.tasks[0].nodes[0].id;
      want(name + " idle", "the words of no run of the body node " + id, W.noRuns(idle(view), id, ""), "Pick a task in the tasks table to see its runs.");
    }
    checkLedger(name, view);
  }
} else if (mode === "marks") {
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
  checkTaskWaits();
  checkZeroWait();
  checkWords();
} else if (mode === "refresh") {
  checkRefresh();
} else if (mode === "gate") {
  let read = 0;
  for (const [name, { view }] of views) {
    if (view.run.state === "stopped" && view.waiting && view.waiting.text) read++;
    checkGate(name, view);
    checkSince(name, view);
  }
  if (read === 0) fail("no run waits at a gate whose file the view holds: gate was checked on nothing");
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

// ---- the gate and since, worked out again

function checkGate(name, view) {
  const got = W.gate(view);
  const none = { why: "", decides: [], more: 0, rejects: "", file: "" };
  if (!(view.run.state === "stopped" && view.waiting)) {
    want(name, "gate of a run that waits at no gate", got, none);
    return;
  }
  const lines = String(view.waiting.text || "").split("\n");
  const why = lines.filter((l) => /^- (Why|Reason): /.test(l)).map((l) => l.replace(/^- (Why|Reason): /, "").trim());
  const start = lines.indexOf("## What happened"), items = [];
  for (let i = start + 1; start >= 0 && i < lines.length && !lines[i].startsWith("## "); i++) if (lines[i].startsWith("- ")) items.push(lines[i].slice(2).trim());
  const re = lines.map((l) => /^A rejection re-runs (\S+) with the reason\./.exec(l)).find(Boolean);
  const mode = lines.map((l) => /^- Mode: (\S+)/.exec(l)).find(Boolean), kind = /^# Approval point \S+ \(([^)]+)\)/.exec(lines[0]);
  const expected = why.length > 0 ? why.join("; ") : mode && kind ? "the run is in " + mode[1] + " mode, which stops at the " + kind[1] + " gate for a person" : "";
  want(name, "gate.why", got.why, expected);
  want(name, "gate.decides", got.decides, items.slice(0, 3));
  want(name, "gate.more", got.more, Math.max(0, items.length - 3));
  want(name, "gate.rejects", got.rejects, re ? re[1] : "");
  want(name, "gate.file", got.file, view.waiting.file || "");
  // A file with a reason of its own says it, and none of the page's words in its place.
  const c = JSON.parse(JSON.stringify(view));
  c.waiting.text = "# Approval point g (pointer-contract)\n\n- Mode: unattended\n\n## What happened\n\n- a (agent, attempt 1): one\n- b: two\n- c: three\n- d: four\n\n## Contract evidence\n\n- Why: it looks like a contract\n\n## Decide\n\nA rejection re-runs a with the reason. More.";
  want(name, "gate of a file with a why", W.gate(c), { why: "it looks like a contract", decides: ["a (agent, attempt 1): one", "b: two", "c: three"], more: 1, rejects: "a", file: view.waiting.file || "" });
}

function checkSince(name, view) {
  const now = at(view.run.last_event || view.run.updated) + AFTER;
  want(name, "since with no mark", W.since(view, null, now), "");
  const after = { ms: now, state: view.run.state, away: true };
  want(name, "since a mark after the last line, in the same state", W.since(view, after, now), "");
  const first = view.nodes.filter((n) => n.first).map((n) => at(n.first));
  if (first.length === 0) return;
  const mark = { ms: Math.min(...first) - 1000, state: "running", away: true };
  const got = W.since(view, mark, now);
  // Past three, the names of the gates approved end in "and N more".
  let approved = 0;
  for (const n of view.nodes.concat(...view.tasks.map((t) => t.nodes))) approved += n.runs.filter((r) => r.result === "approved").length;
  if (approved > 3 && !got.includes(" and " + (approved - 3) + " more approved")) fail(name + ": since does not count the gates approved past three: " + JSON.stringify(got));
  if (!got.startsWith("Since you last looked at " + clock(mark.ms, now))) fail(name + ": since does not say when the person last looked: " + JSON.stringify(got));
  for (const n of view.nodes) {
    const answered = n.runs.some((r) => r.result === "approved" || r.result === "rejected" || r.result === "waiting");
    if (n.state === "done" && !answered && n.last && !got.includes(n.id) && !got.includes(" more done")) fail(name + ": since leaves out " + n.id + ", done after the mark: " + JSON.stringify(got));
    for (const r of n.runs) if (approved <= 3 && r.result === "approved" && !got.includes(n.id)) fail(name + ": since leaves out the approval of " + n.id + ": " + JSON.stringify(got));
  }
  if (view.run.state !== "running" && !got.includes("It was running, and ")) fail(name + ": since does not say that the state changed: " + JSON.stringify(got));
  const opened = W.since(view, Object.assign({}, mark, { away: false }), now);
  if (!opened.startsWith("Since you opened the run at ")) fail(name + ": since a run was opened says " + JSON.stringify(opened));
}

if (broken.length > 0) {
  for (const rule of broken.slice(0, SHOWN)) console.log(rule);
  if (broken.length > SHOWN) console.log("and " + (broken.length - SHOWN) + " more");
  process.exit(1);
}
if (mode === "gate") {
  console.log("ok: the gate and since of " + views.size + " runs");
} else if (mode === "refresh") {
  console.log("ok: every gives 3 s to a run that runs, 15 s to one that waits or failed, and 0 to one that is done");
} else if (mode === "marks") {
  console.log("ok: the marks of " + views.size + " runs");
  for (const line of printed) console.log(line);
} else if (mode === "rows") {
  console.log("ok: the rows of " + views.size + " runs");
  for (const line of printed) console.log(line);
} else {
  console.log("ok: " + views.size + " runs");
  for (const [name, { top }] of views) console.log("top " + name + " " + JSON.stringify(top));
}
