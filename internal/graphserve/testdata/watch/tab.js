// The checker of the words watch.js gives the run's state where the page leads with it: the state word that leads the
// top line, the tab's title, what a screen reader says when the state changes, and the band of a run that waits at a
// gate, with the commands that answer it (DESIGN.md, The tab and The One Lever Rule). It loads layout.js and watch.js
// as a page does, as plain scripts with no browser, and runs YggWatch.top on one run view put in each of the seven
// states of a run, and on copies of it whose run id and gate node a shell would read as more than one word. It prints
// one line for each broken rule and exits 1 when there is one; with none it prints one line that starts with "ok",
// then for each case a line "tab CASE JSON" with the words top gave, for the Go test to hold.
//
//   node tab.js LAYOUT.JS WATCH.JS VIEW.JSON
//
// VIEW.JSON is the view of a run stopped at a gate (ygg.run-view/v1).
//
// The rules
//
// - now, title, said and waits are texts, answers a list of texts, and besides a text.
// - The words hold no time: top at now and an hour later gives the same now, title, said, waits and answers, so the
//   page writes them only when the state changes.
// - The title starts with now, and is now · Run <id> · Graph editor.
// - A run that is not stopped waits at no gate: waits is "" and answers is [].
// - besides is why with the gate's sentence left out: why is "It waits at <node>." before besides when the run waits,
//   and besides alone when it does not.

const fs = require("fs");
const vm = require("vm");

const broken = [];
function fail(rule) {
  broken.push(rule);
}
function want(name, what, got, expected) {
  if (JSON.stringify(got) !== JSON.stringify(expected)) fail(name + ": " + what + " is " + JSON.stringify(got) + ", want " + JSON.stringify(expected));
}

const [layoutFile, watchFile, viewFile] = process.argv.slice(2);
vm.runInThisContext(fs.readFileSync(layoutFile, "utf8"));
vm.runInThisContext(fs.readFileSync(watchFile, "utf8"));
const W = globalThis.YggWatch;
if (!W || typeof W.top !== "function") {
  console.log("watch.js sets no YggWatch with top");
  process.exit(1);
}

const gate = JSON.parse(fs.readFileSync(viewFile, "utf8"));
if (gate.run.state !== "stopped" || !gate.waiting) {
  console.log(viewFile + " is not a run stopped at a gate");
  process.exit(1);
}
const now = new Date(gate.run.last_event.replace(/(\.\d{3})\d+/, "$1")).getTime() + 65000;
const HOUR = 3600000;

function copy(view, change) {
  const c = JSON.parse(JSON.stringify(view));
  change(c);
  return c;
}

const cases = [];
for (const s of ["running", "stopped", "paused", "interrupted", "unknown", "failed", "done"]) {
  cases.push([s, copy(gate, (c) => {
    c.run.state = s;
    if (s !== "stopped") c.waiting = null;
  })]);
}
cases.push(["a gate in a task", copy(gate, (c) => { c.waiting.task = "t1"; })]);
cases.push(["an id and a node a shell splits", copy(gate, (c) => { c.run.id = "run 1; it's"; c.waiting.node = "$(gate)"; })]);
cases.push(["stopped, with an error", copy(gate, (c) => { c.run.error = "the disk is full"; })]);

const printed = [];
for (const [name, view] of cases) {
  const top = W.top(view, null, now), later = W.top(view, null, now + HOUR);
  for (const key of ["now", "title", "said", "waits", "besides"]) {
    if (typeof top[key] !== "string") fail(name + ": top." + key + " is not a text");
  }
  if (!Array.isArray(top.answers) || !top.answers.every((a) => typeof a === "string")) fail(name + ": top.answers is not a list of texts");
  for (const key of ["now", "title", "said", "waits", "answers"]) want(name, "top." + key + " an hour later", later[key], top[key]);
  want(name, "top.title", top.title, top.now + " · Run " + view.run.id + " · Graph editor");
  if (view.run.state !== "stopped") {
    want(name, "top.waits", top.waits, "");
    want(name, "top.answers", top.answers, []);
    want(name, "top.besides", top.besides, top.why);
  } else {
    want(name, "top.why", top.why, ["It waits at " + view.waiting.node + ".", top.besides].filter(Boolean).join(" "));
  }
  printed.push("tab " + name + " " + JSON.stringify({ now: top.now, title: top.title, said: top.said, waits: top.waits, answers: top.answers, besides: top.besides }));
}

if (broken.length > 0) {
  for (const rule of broken) console.log(rule);
  process.exit(1);
}
console.log("ok: the words of " + cases.length + " cases of a run's state");
for (const line of printed) console.log(line);
