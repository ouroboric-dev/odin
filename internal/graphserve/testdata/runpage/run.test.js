// Cases of the rules of the run's panel (runpage/run.js). Run: node run.test.js <path to run.js>
const assert = require("assert"), fs = require("fs"), vm = require("vm");
const ctx = { console };
vm.createContext(ctx);
vm.runInContext(fs.readFileSync(process.argv[2], "utf8") + "\nthis.YggRun = YggRun;", ctx);
const R = ctx.YggRun;
const plain = (v) => JSON.parse(JSON.stringify(v));
const deep = (a, b) => assert.deepStrictEqual(plain(a), b);
const NOW = Date.parse("2026-12-18T12:00:00Z");
const MIN = 60000, HOUR = 3600000;

// ---- Time and cost.
assert.strictEqual(R.waitsUntil(undefined), "");
assert.strictEqual(R.waitsUntil("2026-12-29T12:00:00.123456789Z"), "A ygg process waits for your answer until " + new Date("2026-12-29T12:00:00.123Z").toLocaleString() + ".");
assert.strictEqual(R.span(0), "-");
assert.strictEqual(R.span(8000), "8 s");
assert.strictEqual(R.span(9 * MIN), "9m");
assert.strictEqual(R.span(HOUR + 52 * MIN), "1h 52m");
assert.strictEqual(R.span(5 * HOUR + 2 * MIN), "5h 02m");
assert.strictEqual(R.span(26 * HOUR), "1d 2h");
// A time the run counts: ms up to the last line, and the time from since to now when it still runs.
assert.strictEqual(R.clock({ ms: 5000 }, NOW), 5000);
assert.strictEqual(R.clock({ ms: 5000, since: "2026-12-18T11:59:00.123456789Z" }, NOW), 5000 + 59877);
assert.strictEqual(R.clock(undefined, NOW), 0);
// Cost: a usage gives it, in a row as in the total. Estimated costs carry a tilde.
assert.strictEqual(R.money({ cost_usd: 37.624, cost_estimated: false }), "$37.62");
assert.strictEqual(R.money({ cost_usd: 1.5, cost_estimated: true }), "~$1.50");
assert.strictEqual(R.money({ cost_usd: 0 }), "$0.00");
assert.strictEqual(R.money(undefined), "-");

// ---- The top: the state word, and the run's line.
const head = (state, extra) => Object.assign({ id: "20261211-020655-265c40", graph: "software", graph_version: "0.1.0", mode: "unattended", state, status: state, time: { ms: 5 * HOUR + 2 * MIN }, usage: {} }, extra);
const waiting = { node: "design-gate", gate: "design-gate", box: "design-gate", since: "2026-12-18T11:00:00Z", file: "gates/design-gate-1.md" };
assert.strictEqual(R.stateWord(head("stopped"), waiting), "Waiting for you");
assert.strictEqual(R.stateWord(head("stopped"), undefined), "Stopped");
assert.strictEqual(R.stateWord(head("running")), "Running");
assert.strictEqual(R.stateWord(head("failed")), "Failed");
assert.strictEqual(R.stateWord(head("paused")), "Paused");
assert.strictEqual(R.stateWord(head("interrupted")), "Interrupted");
assert.strictEqual(R.stateWord(head("unknown")), "Unknown");
assert.strictEqual(R.stateWord(head("done")), "Done");
assert.strictEqual(R.stateWord(head("odd")), "odd");
assert.strictEqual(R.line(head("stopped"), NOW), "20261211-020655-265c40 · software 0.1.0 · unattended · 5h 02m");
assert.strictEqual(R.line(head("failed", { error: "disk full" }), NOW), "20261211-020655-265c40 · software 0.1.0 · unattended · 5h 02m · disk full");
assert.strictEqual(R.line(head("running", { time: { ms: 0, since: "2026-12-18T11:55:00Z" } }), NOW), "20261211-020655-265c40 · software 0.1.0 · unattended · 5m");

// ---- State words of a row.
deep(["todo", "running", "done", "failed", "paused", "waiting", "skipped", "interrupted", "odd"].map(R.stateWords),
  ["to do", "running", "done", "failed", "paused", "waiting for you", "skipped", "interrupted", "odd"]);
// A group's state: what needs a look wins, then running; all done is done, all todo is to do, a mix is under way.
assert.strictEqual(R.aggregate(["done", "failed", "waiting"]), "failed");
assert.strictEqual(R.aggregate(["done", "waiting", "running"]), "waiting");
assert.strictEqual(R.aggregate(["done", "interrupted"]), "interrupted");
assert.strictEqual(R.aggregate(["done", "paused"]), "paused");
assert.strictEqual(R.aggregate(["done", "running", "todo"]), "running");
assert.strictEqual(R.aggregate(["done", "skipped"]), "done");
assert.strictEqual(R.aggregate(["todo", "todo"]), "todo");
assert.strictEqual(R.aggregate(["done", "todo"]), "running");
assert.strictEqual(R.aggregate([]), "todo");

// ---- The stages. The rule is in layout.js ("Stages"): each top-level gate looks back to the node
// its first reruns ref names; that node starts a stage at its column, the gate ends it; a stage holds its columns up to
// the next stage's; what follows the last gate is in no stage.
const node = (id, kind, extra) => Object.assign({ id, kind }, extra);
const view = {
  nodes: [
    node("design", "agent"), node("design-gate", "gate"), node("design-docs", "publish"),
    node("spec", "agent"), node("conformance", "agent"), node("spec-gate", "gate"),
    node("ui-outline", "agent"), node("ui-design", "fanout", { body: [node("ui-screen", "agent")] }), node("ui-gate", "gate"),
    node("tasks", "foreach", { body: [node("implement", "loop", { reviewers: [node("spec-compliance", "reviewer")] }), node("feature-gate", "gate")] }),
    node("grade", "grade"), node("retro", "agent"),
  ],
  refs: [
    { from: "design-gate", to: "design", kind: "reruns", implied: true },
    { from: "conformance", to: "spec", kind: "reviews" },
    { from: "spec-gate", to: "spec", kind: "reruns" },
    { from: "ui-gate", to: "ui-outline", kind: "reruns" },
    { from: "feature-gate", to: "implement", kind: "reruns", implied: true },
  ],
};
const stages = R.stages(view);
deep(stages.map((s) => [s.id, s.name, s.nodes]), [
  ["design-gate#stage", "design", ["design", "design-gate", "design-docs"]],
  ["spec-gate#stage", "spec", ["spec", "conformance", "spec-gate"]],
  ["ui-gate#stage", "ui", ["ui-outline", "ui-design", "ui-gate"]],
]);
// A gate whose reruns node is not before it makes no stage; a view with no gates has none.
deep(R.stages({ nodes: [node("a", "agent"), node("g", "gate")], refs: [{ from: "g", to: "z", kind: "reruns" }] }), []);
deep(R.stages({ nodes: [node("a", "agent"), node("g", "gate")], refs: [{ from: "g", to: "g", kind: "reruns" }] }), []);
deep(R.stages({ nodes: [node("a", "agent")], refs: [] }), []);
deep(R.stages(undefined), []);
// Two gates that rerun the same node are one stage.
deep(R.stages({ nodes: [node("a", "agent"), node("g1", "gate"), node("g2", "gate")], refs: [{ from: "g1", to: "a", kind: "reruns" }, { from: "g2", to: "a", kind: "reruns" }] }).map((s) => [s.gate, s.nodes]),
  [["g1", ["a", "g1", "g2"]]]);

// ---- The rows.
const n = (id, state, ms, extra) => Object.assign({ id, state, time: { ms }, runs: ms || state !== "todo" ? [{ attempt: 0, start: "2026-12-18T10:00:00Z", time: { ms }, result: "finished" }] : [], rejections: 0, returns: 0 }, extra);
const task = (id, title, status, nodes, ms, extra) => Object.assign({ id, slug: id.toLowerCase(), title, leaf: "repos/x", status, time: { ms }, nodes }, extra);
const runDoc = {
  run: head("stopped", { usage: { cost_usd: 37.62, cost_estimated: false }, time: { ms: 5 * HOUR + 2 * MIN } }),
  nodes: [
    n("design", "done", 101 * MIN, { usage: { cost_usd: 4.2, cost_estimated: false } }), n("design-gate", "done", 0), n("design-docs", "done", 11 * MIN, { usage: { cost_usd: 1.1, cost_estimated: true } }),
    n("spec", "done", 14 * MIN), n("conformance", "done", 4 * MIN), n("spec-gate", "done", 0),
    n("ui-outline", "done", 9 * MIN), n("ui-design", "done", 20 * MIN, { runs: [1, 2].map((a) => ({ attempt: a, start: "2026-12-18T10:00:00Z", time: { ms: 1 }, result: "finished" })) }), n("ui-gate", "done", 0),
    n("tasks", "waiting", 109 * MIN),
    n("grade", "todo", 0), n("retro", "todo", 0),
  ],
  tasks: [
    task("T1", "auth", "done", [n("implement", "done", 28 * MIN, { loop: { attempt: 2, limit: 3, phase: "ladder", open: 0, passed: true } }), n("implement-implementer", "done", 17 * MIN, { usage: { cost_usd: 2, cost_estimated: false } }), n("implement-checks", "done", 3 * MIN), n("implement-spec-compliance", "done", 5 * MIN, { usage: { cost_usd: 0.5, cost_estimated: false } }), n("feature-gate", "done", 0)], 28 * MIN, { usage: { cost_usd: 2.5, cost_estimated: false } }),
    task("T2", "web", "doing", [n("implement", "done", 14 * MIN), n("implement-implementer", "done", 10 * MIN), n("implement-checks", "done", 2 * MIN), n("implement-spec-compliance", "done", 1), n("feature-gate", "waiting", 12 * MIN)], 19 * MIN),
    task("T3", "docs", "todo", [n("implement", "todo", 0), n("implement-spec-compliance", "todo", 0), n("feature-gate", "todo", 0)], 0),
    task("T4", "cli", "blocked", [n("implement", "failed", 0), n("implement-implementer", "failed", 0), n("implement-checks", "todo", 0), n("feature-gate", "todo", 0)], 0),
  ],
  waiting,
};
const out = R.rows(runDoc, view, NOW);
const byKey = new Map(out.rows.map((r) => [r.key, r]));
const row = (key) => { const r = byKey.get(key); assert.ok(r, "no row " + key); return plain(r); };
// Top level, in the view's order: three stages, then tasks, grade and retro, each a row of its own.
deep(out.rows.filter((r) => r.parent === "").map((r) => r.label), ["design", "spec", "ui", "tasks", "grade", "retro"]);
// A stage: the state of what it holds, the sum of the times, the most rounds, the sum of the costs (an estimate makes the sum
// one), and a fold.
let r = row("design-gate#stage");
assert.deepStrictEqual([r.depth, r.state, r.stateWords, r.time, r.cost, r.rounds, r.fold], [0, "done", "done", "1h 52m", "~$5.30", "1", true]);
deep(out.rows.filter((x) => x.parent === "design-gate#stage").map((x) => [x.label, x.time, x.cost, x.rounds, x.fold]),
  [["design", "1h 41m", "$4.20", "1", false], ["design-gate", "-", "-", "1", false], ["design-docs", "11m", "~$1.10", "1", false]]);
assert.strictEqual(row("ui-gate#stage").rounds, "2", "a stage has the most rounds of its nodes");
// What follows the last gate has no stage: a row of its own. A node with no run has a dash for time and rounds.
r = row("grade");
assert.deepStrictEqual([r.depth, r.stateWords, r.time, r.cost, r.rounds, r.fold], [0, "to do", "-", "-", "-", false]);
// Tasks hang under the foreach that holds their nodes, and fold into steps. The reviewers of a loop are not steps.
r = row("tasks");
assert.deepStrictEqual([r.stateWords, r.fold, r.time], ["waiting for you", true, "1h 49m"]);
deep(out.rows.filter((x) => x.parent === "tasks").map((x) => [x.label, x.stateWords, x.time, x.cost, x.rounds, x.fold, x.depth]), [
  ["T1 · auth", "done", "28m", "$2.50", "2", true, 1],
  ["T2 · web", "waiting for you", "19m", "-", "1", true, 1],
  ["T3 · docs", "to do", "-", "-", "-", true, 1],
  ["T4 · cli", "blocked", "-", "-", "1", true, 1],
]);
// A loop's row folds, and its reviewers are the breakdown under it (they are not steps of the task).
deep(out.rows.filter((x) => x.parent === "task:T1").map((x) => [x.label, x.depth, x.fold]), [["implement · loop", 2, true], ["feature-gate", 2, false]]);
// Its parts are the implementer, the checks and then the reviewers, as the map's three inner boxes are. Each is a node of the
// run with its own state and time; the page works nothing out.
deep(out.rows.filter((x) => x.parent === "task:T1/implement").map((x) => [x.key, x.label, x.depth, x.fold, x.stateWords, x.time, x.rounds]),
  [["task:T1/implement/implementer", "implementer", 3, false, "done", "17m", "2"],
   ["task:T1/implement/checks", "checks", 3, false, "done", "3m", "2"],
   ["task:T1/implement/spec-compliance", "spec-compliance", 3, false, "done", "5m", "1"]]);
// A loop with no reviewer in the run (T4 has none) still has its implementer and its checks.
deep(out.rows.filter((x) => x.parent === "task:T4").map((x) => [x.label, x.fold]), [["implement · loop", true], ["feature-gate", false]]);
deep(out.rows.filter((x) => x.parent === "task:T4/implement").map((x) => [x.label, x.stateWords]), [["implementer", "failed"], ["checks", "to do"]]);
// A run that gives no node for a part (an older Odin) leaves its row to do and with a dash, not a guess from the loop's phase.
{
  const old = { run: head("running", {}), nodes: [n("tasks", "running", 1)], tasks: [task("T1", "auth", "doing", [n("implement", "running", 1, { loop: { attempt: 1, limit: 3, phase: "ladder", open: 0, passed: false } }), n("feature-gate", "todo", 0)], 1)] };
  const lv = { nodes: [node("tasks", "foreach", { body: [node("implement", "loop", { reviewers: [] }), node("feature-gate", "gate")] })] };
  deep(R.rows(old, lv, NOW).rows.filter((x) => x.parent === "task:T1/implement").map((x) => [x.label, x.stateWords, x.time]), [["implementer", "to do", "-"], ["checks", "to do", "-"]]);
}
// Folded away, the reviewers are out of the table; opened, they are in, under their loop.
{
  const shut = R.visible(out.rows, { "task:T1": true, "task:T1/implement": false }).map((x) => x.key);
  assert.ok(shut.includes("task:T1/implement") && !shut.includes("task:T1/implement/spec-compliance"));
  const open = R.visible(out.rows, { "task:T1": true, "task:T1/implement": true }).map((x) => x.key);
  deep(open.slice(open.indexOf("task:T1/implement") + 1, open.indexOf("task:T1/implement") + 4), ["task:T1/implement/implementer", "task:T1/implement/checks", "task:T1/implement/spec-compliance"]);
}
assert.strictEqual(plain(out.rows.find((x) => x.parent === "task:T1" && x.label === "implement · loop")).rounds, "2", "a loop's rounds are its attempt");
// A loop's row sums its parts (it carries none of its own); a part reads its own node; a row with none has a dash.
deep(out.rows.filter((x) => x.parent === "task:T1" ).map((x) => [x.label, x.cost]), [["implement · loop", "$2.50"], ["feature-gate", "-"]]);
deep(out.rows.filter((x) => x.parent === "task:T1/implement").map((x) => [x.label, x.cost]), [["implementer", "$2.00"], ["checks", "-"], ["spec-compliance", "$0.50"]]);
assert.ok(out.rows.filter((x) => x.key.startsWith("task:T2") || x.key.startsWith("task:T3") || x.key.startsWith("task:T4")).every((x) => x.cost === "-"), "a task with no usage has dashes");
// An older view (no usage anywhere) draws as it did: a dash in every row, the total's dash too.
{
  const strip = (v) => JSON.parse(JSON.stringify(v), (k, x) => (k === "usage" ? undefined : x));
  const o = R.rows(strip(runDoc), view, NOW);
  assert.ok(o.rows.every((x) => x.cost === "-"), "no usage, no cost in a row");
  assert.strictEqual(o.total.cost, "-");
}
// A row opens at the start when it needs a look or runs; a done or a waiting-to-start one is folded.
assert.strictEqual(row("design-gate#stage").open, false);
assert.strictEqual(row("tasks").open, true);
assert.strictEqual(row("task:T2").open, true);
assert.strictEqual(row("task:T1").open, false);
assert.strictEqual(row("task:T3").open, false);
// The total: the run's time and its usage, not the sum of the rows.
deep(out.total, { time: "5h 02m", cost: "$37.62" });

// The folding of rows: a row is shown when every parent above it is open.
const shown = (open) => R.visible(out.rows, open).map((x) => x.key);
const allShut = {}; out.rows.forEach((x) => { allShut[x.key] = false; });
deep(shown(allShut), ["design-gate#stage", "spec-gate#stage", "ui-gate#stage", "tasks", "grade", "retro"]);
const taskOnly = Object.assign({}, allShut, { tasks: true });
deep(shown(taskOnly), ["design-gate#stage", "spec-gate#stage", "ui-gate#stage", "tasks", "task:T1", "task:T2", "task:T3", "task:T4", "grade", "retro"]);
const deepOpen = Object.assign({}, taskOnly, { "task:T2": true });
assert.ok(shown(deepOpen).includes("task:T2/feature-gate"));
assert.ok(!shown(taskOnly).includes("task:T2/feature-gate"));
// open(rows, folds) gives each row's open state: a person's choice, else the row's own start.
assert.strictEqual(R.isOpen(row("tasks"), {}), true);
assert.strictEqual(R.isOpen(row("tasks"), { tasks: false }), false);
assert.strictEqual(R.isOpen(row("task:T1"), { "task:T1": true }), true);
// Expand all and Collapse all: every row that folds.
deep(R.setAll(out.rows, true).tasks, true);
assert.strictEqual(R.setAll(out.rows, false).tasks, false);
assert.ok(!("grade" in R.setAll(out.rows, true)), "a row with nothing under it has no fold");
// One button for all the folds, as the map has: it offers Expand only when every fold is closed, and Collapse otherwise.
assert.strictEqual(R.allShut(out.rows, R.setAll(out.rows, false)), true);
assert.strictEqual(R.allShut(out.rows, R.setAll(out.rows, true)), false);
assert.strictEqual(R.allShut(out.rows, {}), false, "the rows that start open make it Collapse");
assert.strictEqual(R.allShut(out.rows, Object.assign(R.setAll(out.rows, false), { tasks: true })), false, "one open fold is enough");
assert.strictEqual(R.allShut([{ key: "a", fold: false, open: false }], {}), false, "nothing folds: nothing is shut");

// ---- Without the graph, the rows are the run's nodes in the run's order, and the tasks come last.
const flat = R.rows(runDoc, undefined, NOW);
deep(flat.rows.filter((x) => x.parent === "").map((x) => x.label).slice(0, 3), ["design", "design-gate", "design-docs"]);
assert.ok(flat.rows.some((x) => x.label === "T1 · auth" && x.parent === ""), "tasks are rows of the top without the graph");

// ---- A run with no tasks, nodes or waiting is still a table with a total.
const bare = R.rows({ run: head("done", { usage: { cost_usd: 0 } }), nodes: [], tasks: [] }, { nodes: [], refs: [] }, NOW);
deep(bare.rows, []);
deep(bare.total, { time: "5h 02m", cost: "$0.00" });

// ---- The decision: Approve asks for nothing; Reject needs a reason that has text. The answer goes to the server's two routes.
assert.strictEqual(R.canReject(""), false);
assert.strictEqual(R.canReject("  \n\t"), false);
assert.strictEqual(R.canReject(undefined), false);
assert.strictEqual(R.canReject("the contract is wrong"), true);
// The kind of a stop is said in words; one that the page does not know is said by its name.
assert.strictEqual(R.stopWords("guardrail-change"), "a change to guarded files");
assert.strictEqual(R.stopWords("escalation"), "a loop that gave up");
assert.strictEqual(R.stopWords("design"), "the design");
assert.strictEqual(R.stopWords("made-up"), "made-up");
assert.strictEqual(R.stopWords("constructor"), "constructor");
assert.strictEqual(R.stopWords(""), "");
(async () => {
  const calls = [];
  const fake = (status, json) => async (url, init) => { calls.push([url, init]); return { status, json: async () => { if (json === undefined) throw new Error("no body"); return json; } }; };
  const w = { node: "design-gate", gate: "design", since: "2026-12-20T10:00:00.123456789Z", seen: "4f0c9a2e" };
  // Approve: POST api/approve?run=<id>, JSON, {gate, stop, since, seen}; a 202 is sent. seen is the code of the stop.
  let res = await R.send(fake(202, { run: "r 1", gate: "design-gate", started: true }), "r 1", "approve", w);
  assert.deepStrictEqual(plain(res), { sent: true, words: "Approve sent to design-gate." });
  assert.strictEqual(calls[0][0], "api/approve?run=r%201");
  assert.strictEqual(calls[0][1].method, "POST");
  assert.strictEqual(calls[0][1].headers["Content-Type"], "application/json");
  assert.deepStrictEqual(JSON.parse(calls[0][1].body), { gate: "design-gate", stop: "design", since: w.since, seen: "4f0c9a2e" });
  // Reject: {gate, stop, since, seen, reason}, the reason as the person wrote it, trimmed.
  res = await R.send(fake(202, {}), "r1", "reject", w, "  the contract is wrong \n");
  assert.strictEqual(res.sent, true);
  assert.strictEqual(calls[1][0], "api/reject?run=r1");
  assert.deepStrictEqual(JSON.parse(calls[1][1].body), { gate: "design-gate", stop: "design", since: w.since, seen: "4f0c9a2e", reason: "the contract is wrong" });
  // A reject with a blank reason sends nothing.
  const before = calls.length;
  for (const bad of ["", "  \n", undefined]) {
    res = await R.send(fake(202, {}), "r1", "reject", w, bad);
    assert.deepStrictEqual(plain(res), { sent: false, words: "A reason is required." });
  }
  assert.strictEqual(calls.length, before, "nothing was sent");
  // A refusal shows the server's words; with no words, its status; a failed request says so.
  res = await R.send(fake(409, { error: "run r1 is waiting at other-gate, not design-gate" }), "r1", "approve", w);
  assert.deepStrictEqual(plain(res), { sent: false, words: "run r1 is waiting at other-gate, not design-gate" });
  res = await R.send(fake(409, { error: "Load the page again", earlier_stop: true }), "r1", "approve", w);
  assert.deepStrictEqual(plain(res), { sent: false, words: "Your answer did not count: it was for an earlier stop.", earlier: true });
  res = await R.send(fake(500), "r1", "approve", w);
  assert.deepStrictEqual(plain(res), { sent: false, words: "The server answered 500." });
  res = await R.send(async () => { throw new Error("offline"); }, "r1", "approve", w);
  assert.strictEqual(res.sent, false);
  assert.ok(/offline/.test(res.words), res.words);
  // What the answers print: only a running one, or an ended one whose gate is still the one waited at.
  const ans = (gate, verb, state, text) => ({ gate, verb, state, since: "2026-12-18T11:59:00Z", text });
  deep(R.answerLines({ waiting: w, answers: [ans("design-gate", "approve", "running", "approving\nline 2")] }, NOW),
    ["Approve of design-gate is running · 1m ago", "approving\nline 2"]);
  deep(R.answerLines({ waiting: { ...w, since: new Date(NOW - 90000).toISOString() }, answers: [ans("design-gate", "reject", "ended", "no good <b>x</b>")] }, NOW),
    ["Reject of design-gate ended, and the gate still waits · 1m ago", "no good <b>x</b>"]);
  deep(R.answerLines({ waiting: w, answers: [ans("other-gate", "approve", "ended", "done")] }, NOW), []);
  deep(R.answerLines({ waiting: w, answers: [{ gate: "design-gate", verb: "approve", state: "running" }] }, NOW), ["Approve of design-gate is running"]);
  // An answer to the stop before: that it was given, and nothing of what it printed, which is about that stop.
  const next = (since) => ({ ...w, since });
  const took = (verb) => R.answerLines({ waiting: next("2026-12-20T10:00:05.5Z"), answers: [{ gate: "design-gate", verb, state: "ended", since: "2026-12-20T10:00:04Z", text: "ygg run approve r1" }] }, NOW);
  deep(took("reject"), ["Your rejection of design-gate ended. The run stopped again since then."]);
  deep(took("approve"), ["Your approval of design-gate ended. The run stopped again since then."]);
  // The log has the time of an answer in whole seconds: an answer in the second of its stop is to that stop.
  deep(R.answerLines({ waiting: next("2026-12-20T10:00:04.9Z"), answers: [{ gate: "design-gate", verb: "reject", state: "ended", since: "2026-12-20T10:00:04Z", text: "refused" }] }, Date.parse("2026-12-20T10:00:09Z")),
    ["Reject of design-gate ended, and the gate still waits · 5 s ago", "refused"]);
  deep(R.answerLines({ waiting: w }, NOW), []);
  deep(R.answerLines({ waiting: w, answers: [] }, NOW), []);
})().then(() => {}, (e) => { console.error(e); process.exit(1); });
// The gate's file: its text, or why there is none.
assert.strictEqual(R.fileText({ file: "gates/g.md", text: "# Gate" }), "# Gate");
assert.ok(/gates\/g\.md/.test(R.fileText({ file: "gates/g.md", error: "cannot read" })));
assert.ok(/cannot read/.test(R.fileText({ file: "gates/g.md", error: "cannot read" })));
assert.ok(/gates\/g\.md/.test(R.fileText({ file: "gates/g.md" })));

// ---- The state column draws the serpent ring of the run list, in the state's colour token, closed when there is no more to do;
// the words are its tooltip.
deep(R.mark("done"), { color: "ok", closed: true });
deep(R.mark("waiting"), { color: "accent", closed: false });
deep(R.mark("running"), { color: "text", closed: false });
deep(R.mark("failed"), { color: "crit", closed: false });
deep(R.mark("blocked"), { color: "crit", closed: false });
deep(R.mark("interrupted"), { color: "crit", closed: false });
deep(R.mark("paused"), { color: "muted", closed: false });
deep(R.mark("todo"), { color: "muted", closed: false });
deep(R.mark("skipped"), { color: "muted", closed: true });
deep(R.mark("odd"), { color: "muted", closed: false });

// ---- The serpent of a row. A row that is open gives its ring to the rows under it; a row that is shut keeps it, and its
// ring turns when anything under it changes. The loop's reviewers run side by side, so each has a ring of its own.
{
  const rv = (id, state, last) => n(id, state, 1, { last });
  const taskOf = (a, b, c, loopState) => ({ run: head("running", {}), nodes: [n("tasks", "running", 1)], tasks: [task("T1", "auth", "doing", [
    n("implement", loopState || "running", 1, { last: "2026-12-18T10:00:00Z", loop: { attempt: 1, limit: 3, phase: "ladder", open: 0, passed: false } }),
    n("implement-implementer", "done", 1), n("implement-checks", "done", 1), rv("implement-spec-compliance", a[0], a[1]), rv("implement-simplicity", b[0], b[1]), rv("implement-quality", c[0], c[1]), n("feature-gate", "todo", 0)], 1)] });
  const loopView = { nodes: [node("tasks", "foreach", { body: [node("implement", "loop", { reviewers: [node("spec-compliance", "reviewer"), node("simplicity", "reviewer"), node("quality", "reviewer")] }), node("feature-gate", "gate")] })] };
  const A = taskOf(["running", "t1"], ["running", "t1"], ["running", "t1"]);
  const rowsA = R.rows(A, loopView, NOW).rows;
  deep(rowsA.filter((x) => x.parent === "task:T1/implement").map((x) => x.label), ["implementer", "checks", "spec-compliance", "simplicity", "quality"]);
  assert.ok(rowsA.every((x) => typeof x.stamp === "string"), "every row has a stamp");
  const before = R.stamps(rowsA);
  // The first read has nothing to compare: nothing turns.
  deep(R.changed(null, before), []);
  deep(R.changed(before, before), []);
  // One reviewer writes: its own ring turns, and the loop's, and the task's, and the foreach's (they hold it); no other reviewer's.
  const B = taskOf(["running", "t2"], ["running", "t1"], ["running", "t1"]);
  deep(R.changed(before, R.stamps(R.rows(B, loopView, NOW).rows)).sort(),
    ["task:T1", "task:T1/implement", "task:T1/implement/spec-compliance", "tasks"]);
  // Two reviewers write: both turn, and the third does not (they are not tied to one another).
  const C = taskOf(["running", "t2"], ["running", "t3"], ["running", "t1"]);
  deep(R.changed(before, R.stamps(R.rows(C, loopView, NOW).rows)).filter((k) => k.includes("/implement/")).sort(),
    ["task:T1/implement/simplicity", "task:T1/implement/spec-compliance"]);
  // A reviewer that changes state while the others run turns the shut loop's ring, though no line of the loop's own came.
  const D = taskOf(["done", "t1"], ["running", "t1"], ["running", "t1"]);
  assert.ok(R.changed(before, R.stamps(R.rows(D, loopView, NOW).rows)).includes("task:T1/implement"));
  // A reviewer that ends does not turn its own ring: only a row that is running turns.
  assert.ok(!R.changed(before, R.stamps(R.rows(D, loopView, NOW).rows)).includes("task:T1/implement/spec-compliance"));
  // A row that is waiting, failed, paused or done stays still though it wrote.
  const E = taskOf(["failed", "t2"], ["running", "t1"], ["running", "t1"], "failed");
  assert.ok(!R.changed(before, R.stamps(R.rows(E, loopView, NOW).rows)).includes("task:T1/implement"));
  // While the implementer works, its ring turns with the loop's own line; the checks and reviewers wait and stay still.
  const impl = (last) => ({ run: head("running", {}), nodes: [n("tasks", "running", 1)], tasks: [task("T1", "auth", "doing", [
    n("implement", "running", 1, { last, loop: { attempt: 1, limit: 3, phase: "implement", open: 0, passed: false } }),
    n("implement-implementer", "running", 1, { last }), n("implement-checks", "todo", 0), rv("implement-spec-compliance", "todo", ""), rv("implement-simplicity", "todo", ""), rv("implement-quality", "todo", ""), n("feature-gate", "todo", 0)], 1)] });
  const i1 = R.stamps(R.rows(impl("t1"), loopView, NOW).rows), i2 = R.stamps(R.rows(impl("t2"), loopView, NOW).rows);
  deep(R.changed(i1, i2).filter((k) => k.includes("/implement")).sort(), ["task:T1/implement", "task:T1/implement/implementer"]);
  // A row that is new (a task met after the first read) does not turn.
  deep(R.changed({}, before), []);

  // The ring is shown on a row that is shut, or has nothing to fold; an open row gives it to the rows under it.
  const loopRow = rowsA.find((x) => x.key === "task:T1/implement"), leaf = rowsA.find((x) => x.key === "task:T1/implement/simplicity");
  assert.strictEqual(R.ringShown(loopRow, { "task:T1/implement": false }), true);
  assert.strictEqual(R.ringShown(loopRow, { "task:T1/implement": true }), false);
  assert.strictEqual(R.ringShown(loopRow, {}), false, "a loop that is running starts open, so it has no ring of its own");
  assert.strictEqual(R.ringShown(leaf, {}), true);
  assert.strictEqual(R.ringShown(leaf, { "task:T1/implement": true }), true);
  // Every foldable row follows the rule, a stage's too.
  const stage = R.rows(runDoc, view, NOW).rows.find((x) => x.key === "ui-gate#stage");
  assert.strictEqual(R.ringShown(stage, { "ui-gate#stage": true }), false);
  assert.strictEqual(R.ringShown(stage, { "ui-gate#stage": false }), true);
}

// ---- The parts of a plan. A line of a wait is taken apart into what it says and its command, which loses nothing.
{
  const line = (repo, text) => JSON.stringify(repo) + ": " + text;
  const approve = "ygg run approve r1 part-done --project /work/p";
  const fetched = "git -C /work/p/repos/api fetch origin && " + approve;
  const part = (repository, state, more) => Object.assign({ repository, state }, more);
  const doc = (lines, gate) => ({ run: { id: "r1", state: "stopped" }, waiting: { node: "tasks", gate: gate || "part-done", since: "2026-12-20T10:00:00Z" },
    parts: [part("repos/api", "delivered"), part("repos/web", "waiting", { lines })] });

  deep(R.step(line("repos/api", 'open a pull request for the branch ygg/r1 in "/work/p/repos/api" and merge it. Then run: ' + fetched)),
    { repository: "repos/api", text: 'Open a pull request for the branch ygg/r1 in "/work/p/repos/api" and merge it. Then run:', command: fetched, shell: true });
  // Words between quote marks are of the plan or of a program: what looks like a command there is none.
  deep(R.step(line("repos/api", 'Wait until this is live: "Then run: \\" run: rm x". Then run: ' + approve)),
    { repository: "repos/api", text: 'Wait until this is live: "Then run: \\" run: rm x". Then run:', command: approve, shell: true });
  deep(R.step(line("repos/api", "it is not checked out in the project. Before all else, run: git -C '/work/a run: b' submodule update")),
    { repository: "repos/api", text: "It is not checked out in the project. Before all else, run:", command: "git -C '/work/a run: b' submodule update", shell: true });
  deep(R.step(line("repos/api", "This run cannot go on with its next part: start a new run.")),
    { repository: "repos/api", text: "This run cannot go on with its next part: start a new run.", command: "", shell: false });
  // A phrase that stands for a command is no command to copy.
  deep(R.step(line("repos/api", "Run: git fetch, then (by hand (a command cannot hold a character that does not show): ygg, with the words run)")),
    { repository: "repos/api", text: "Run:", command: "git fetch, then (by hand (a command cannot hold a character that does not show): ygg, with the words run)", shell: false });
  assert.strictEqual(R.step(line("repos/api", "x. Run: git -C '/work/a (b)' fetch origin")).shell, true, "a bracket in a quoted word");
  deep(R.step("no name here"), { repository: "", text: "No name here", command: "", shell: false });

  // Copy is for a command of ygg or git in a line that names its repository first, and for nothing else.
  for (const text of ["x. Run: rm y", "x. Run: yggdrasil run", "x. Run: git", "x. Run:  git fetch"]) assert.strictEqual(R.step(line("repos/api", text)).shell, false, text);
  for (const l of ["x. Run: git fetch origin", 'repos/api: x. Run: git fetch origin', '"": x. Run: git fetch origin']) assert.strictEqual(R.step(l).shell, false, l);
  assert.strictEqual(R.step(line("repos/api", 'it has no "remotes/origin/ma\\"in", so its part cannot start. Then run: git -C /work/p remote set-head origin --auto')).shell, true);

  // A name that holds a character that does not show is there as Go would write it, wherever it stands.
  const names = [['"a\\u200bb"', "a\\u200bb"], ['"a\\x07\\U000e0041"', "a\\u0007\\u{e0041}"], ['"a\u3164b"', "a\\u3164b"], ['"a\\"b c"', 'a"b c'], ['"caf\u00e9"', "caf\u00e9"], ['"a\\xff"', "a\\xff"]];
  for (const [said, shown] of names) assert.strictEqual(R.step(said + ": x").repository, shown);
  assert.strictEqual(R.waitOf({ waiting: { gate: "part-done" }, parts: [part("a b", "waiting", { lines: ['"a\\u200bb": it is not there. Then run: ' + approve] })] }).ask, "a b cannot start yet", "the view has a space for such a character");
  deep(R.partsOf({ parts: [part("a\u3164", "delivered", { merge_first: ["b\u3164"] })] }).map((p) => [p.repository, p.words]), [["a\\u3164", "delivered, merge b\\u3164 first"]]);

  // Which part waits, for which, what to do, and what the button does here.
  const ask = (lines) => R.waitOf(doc(lines)).ask;
  assert.strictEqual(ask([line("repos/api", "x. Run: " + approve), line("repos/api", "y."), line("tools/a", "z.")]), "repos/web waits for repos/api and tools/a");
  assert.strictEqual(ask([line("a", "x"), line("b", "x"), line("c", "x"), line("repos/web", "x")]), "repos/web waits for a, b and c");
  assert.strictEqual(ask([line("repos/web", "it is not checked out in the project. Then run: " + approve)]), "repos/web cannot start yet");
  assert.strictEqual(ask([line("repos/web", 'what it waits for is in the file "/x".')]), "repos/web waits for you");
  const plain = R.waitOf(doc([line("repos/api", "merge it. Then run: " + approve)]));
  assert.strictEqual(plain.steps.length, 1);
  assert.strictEqual(plain.button, "Look again and go on");
  deep(plain.notes, []);
  const withFetch = R.waitOf(doc([line("repos/api", "merge it. Then run: " + fetched)]));
  assert.strictEqual(withFetch.button, "Look again and go on");
  assert.ok(withFetch.notes.length === 1 && /does not fetch/.test(withFetch.notes[0]));
  const live = R.waitOf(doc([line("repos/api", "it is merged. Then run: " + approve + " --live repos/api --part repos/web")]));
  assert.strictEqual(live.button, "Look again", "a word that something is live is not given on the page");
  assert.ok(live.notes.length === 2 && /in the terminal/.test(live.notes[0]) && /--live/.test(live.notes[0]));
  const either = R.waitOf(doc([line("repos/api", "merge it. Then run: " + approve), line("repos/api", "if you did merge it. Then run: " + approve + " --merged 'repos/api=<commit>'")]));
  assert.strictEqual(either.button, "Look again and go on");
  // What to put in a command stands under that command alone, and not where its line says it.
  deep(either.steps.map((s) => s.note), ["", "Put the commit in the place of <commit>."]);
  deep(either.notes, []);
  const told = R.waitOf(doc([line("repos/api", "merge it, and give the last commit of it as <commit>. Then run: " + approve + " --merged 'repos/api=<commit>'")]));
  assert.strictEqual(told.steps[0].note, "");
  const quoted = R.waitOf(doc([line("repos/api", 'its files: "<commit>". Then run: ' + approve + " --merged 'repos/api=<commit>'")]));
  assert.strictEqual(quoted.steps[0].note, "Put the commit in the place of <commit>.", "a word of the plan says nothing of the command");
  // The button is the way on only where the run can go on with it.
  deep([plain, withFetch, live, either].map((w) => w.go), [true, true, false, true]);
  const named = R.waitOf(doc([line("repos/api", "name it. Then run: " + approve + " --merged 'repos/api=<commit>'")]));
  assert.strictEqual(named.button, "Look again");
  assert.strictEqual(named.go, false);
  const given = R.waitOf(doc([line("repos/api", "the task T1 was given up. To take it up again and go on, run: ygg run retry r1 T1")]));
  assert.strictEqual(given.button, "Look again");
  assert.strictEqual(given.go, false);
  assert.ok(given.notes.length === 1 && /in the terminal/.test(given.notes[0]));
  // The run goes on with the button only when it can do so for each repository that is waited for.
  const other = (text) => line("tools/lib", text);
  const mixed = R.waitOf(doc([line("repos/api", "it is merged. Then run: " + approve + " --live repos/api --part repos/web"), other("merge it. Then run: " + fetched)]));
  deep([mixed.button, mixed.go], ["Look again", false]);
  assert.strictEqual(mixed.notes[mixed.notes.length - 1], "The button below only looks again, and it does not fetch.");
  const both = R.waitOf(doc([line("repos/api", "push it. Run: ygg run push r1"), line("repos/api", "merge it. Then run: " + approve), line("repos/api", "x. Then run: " + approve + " --merged 'repos/api=<commit>'"), other("merge it. Then run: " + fetched)]));
  deep([both.button, both.go, both.notes.length], ["Look again and go on", true, 1]);
  for (const rest of [other("the task T1 was given up. To go on, run: ygg run retry r1 T1"), other("start a new run."), "a line with no name"]) {
    assert.strictEqual(R.waitOf(doc([line("repos/api", "merge it. Then run: " + approve), rest])).go, false, rest);
  }
  // Two names that are shown alike are two repositories.
  const alike = ['"a\\u200b": merge it. Then run: ' + approve, '"a\\\\u200b": it is merged. Then run: ' + approve + " --live a --part b"];
  deep(alike.map((l) => R.step(l).repository), ["a\\u200b", "a\\u200b"]);
  assert.strictEqual(R.waitOf(doc(alike)).go, false);
  const fetchLive = R.waitOf(doc([line("repos/api", "merge it. Then run: " + fetched + " --live repos/api --part repos/web")]));
  assert.strictEqual(fetchLive.notes[fetchLive.notes.length - 1], "The button below only looks again, and it does not fetch.");
  assert.strictEqual(live.notes[1], "The button below only looks again.");
  // An option is one of the command, and not a word of a folder's name or of the plan.
  const folder = R.waitOf(doc([line("repos/api", "\"needs --live \". Then run: git -C '/work/a --live b' fetch origin && " + approve)]));
  assert.strictEqual(folder.button, "Look again and go on");
  // The parts can't be told: the page still names no node.
  deep(R.waitOf({ run: {}, waiting: { node: "tasks", gate: "part-done" } }), { ask: "The next part of the plan waits for you", steps: [], button: "Look again", go: false, notes: ["What to do is in the gate's file."] });
  // Another stop, also of a run with parts, is as it was.
  assert.strictEqual(R.waitOf(doc([line("a", "x")], "design")), null);
  assert.strictEqual(R.waitOf({ run: {}, waiting: null, parts: [part("a", "building")] }), null);

  deep(R.partsOf({ parts: [part("a", "merged"), part("b", "delivered", { merge_first: ["a", "c"] }), part("c", "building", { merge_first: ["b"] }), part("d", "waiting", { lines: [] }), part("e", "todo")] }).map((p) => [p.repository, p.words, p.mark.color, p.mark.closed]), [
    ["a", "merged", "ok", true], ["b", "delivered, merge a and c first", "ok", false], ["c", "building on b", "text", false], ["d", "waiting", "accent", false], ["e", "to do", "muted", false]]);
  deep(R.partsOf({}), []);

  // What the answer printed has no line that the box shows already.
  const w = doc([line("repos/api", "merge it. Then run: " + approve)]);
  const ended = (text, since) => R.answerLines(Object.assign({}, w, { answers: [{ gate: "tasks", verb: "approve", state: "ended", since: since || "2026-12-20T10:00:03Z", text }] }), Date.parse("2026-12-20T10:00:09Z"));
  const said = 'Run r1 waits before the part "repos/web", at the approval point part-done. Nothing runs meanwhile. What to do:\n- ' + w.parts[1].lines[0];
  deep(ended('Warning: "x" was changed.\n' + said), ["The last look ended, and the run still waits · 6 s ago", 'Warning: "x" was changed.']);
  deep(ended(said), ["The last look ended, and the run still waits · 6 s ago"]);
  deep(ended(said + "\n- another line"), ["The last look ended, and the run still waits · 6 s ago", said.split("\n")[0] + "\n- another line"]);
  deep(ended(said, "2026-12-20T09:00:03Z"), ["Your last answer ended. The run stopped again since then."]);
  deep(R.answerLines(Object.assign({}, w, { answers: [{ gate: "tasks", verb: "approve", state: "running" }] }), 0), ["The run is looking again"]);
}
console.log("ok");
