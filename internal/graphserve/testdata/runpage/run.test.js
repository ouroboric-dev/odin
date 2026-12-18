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
// Cost: only the run's usage has it. Estimated costs carry a tilde.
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

// ---- The stages. The rule is the old page's (page/layout.js, "Stages"): each top-level gate looks back to the node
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
const task = (id, title, status, nodes, ms) => ({ id, slug: id.toLowerCase(), title, leaf: "repos/x", status, time: { ms }, nodes });
const runDoc = {
  run: head("stopped", { usage: { cost_usd: 37.62, cost_estimated: false }, time: { ms: 5 * HOUR + 2 * MIN } }),
  nodes: [
    n("design", "done", 101 * MIN), n("design-gate", "done", 0), n("design-docs", "done", 11 * MIN),
    n("spec", "done", 14 * MIN), n("conformance", "done", 4 * MIN), n("spec-gate", "done", 0),
    n("ui-outline", "done", 9 * MIN), n("ui-design", "done", 20 * MIN, { runs: [1, 2].map((a) => ({ attempt: a, start: "2026-12-18T10:00:00Z", time: { ms: 1 }, result: "finished" })) }), n("ui-gate", "done", 0),
    n("tasks", "waiting", 109 * MIN),
    n("grade", "todo", 0), n("retro", "todo", 0),
  ],
  tasks: [
    task("T1", "auth", "done", [n("implement", "done", 28 * MIN, { loop: { attempt: 2, limit: 3, phase: "ladder", open: 0, passed: true } }), n("implement-spec-compliance", "done", 5 * MIN), n("feature-gate", "done", 0)], 28 * MIN),
    task("T2", "web", "doing", [n("implement", "done", 14 * MIN), n("implement-spec-compliance", "done", 1), n("feature-gate", "waiting", 12 * MIN)], 19 * MIN),
    task("T3", "docs", "todo", [n("implement", "todo", 0), n("implement-spec-compliance", "todo", 0), n("feature-gate", "todo", 0)], 0),
    task("T4", "cli", "blocked", [n("implement", "failed", 0), n("feature-gate", "todo", 0)], 0),
  ],
  waiting,
};
const out = R.rows(runDoc, view, NOW);
const byKey = new Map(out.rows.map((r) => [r.key, r]));
const row = (key) => { const r = byKey.get(key); assert.ok(r, "no row " + key); return plain(r); };
// Top level, in the view's order: three stages, then tasks, grade and retro, each a row of its own.
deep(out.rows.filter((r) => r.parent === "").map((r) => r.label), ["design", "spec", "ui", "tasks", "grade", "retro"]);
// A stage: the state of what it holds, the sum of the times, the most rounds, a dash for the cost, and a fold.
let r = row("design-gate#stage");
assert.deepStrictEqual([r.depth, r.state, r.stateWords, r.time, r.cost, r.rounds, r.fold], [0, "done", "done", "1h 52m", "-", "1", true]);
deep(out.rows.filter((x) => x.parent === "design-gate#stage").map((x) => [x.label, x.time, x.cost, x.rounds, x.fold]),
  [["design", "1h 41m", "-", "1", false], ["design-gate", "-", "-", "1", false], ["design-docs", "11m", "-", "1", false]]);
assert.strictEqual(row("ui-gate#stage").rounds, "2", "a stage has the most rounds of its nodes");
// What follows the last gate has no stage: a row of its own. A node with no run has a dash for time and rounds.
r = row("grade");
assert.deepStrictEqual([r.depth, r.stateWords, r.time, r.cost, r.rounds, r.fold], [0, "to do", "-", "-", "-", false]);
// Tasks hang under the foreach that holds their nodes, and fold into steps. The reviewers of a loop are not steps.
r = row("tasks");
assert.deepStrictEqual([r.stateWords, r.fold, r.time], ["waiting for you", true, "1h 49m"]);
deep(out.rows.filter((x) => x.parent === "tasks").map((x) => [x.label, x.stateWords, x.time, x.cost, x.rounds, x.fold, x.depth]), [
  ["T1 · auth", "done", "28m", "-", "2", true, 1],
  ["T2 · web", "waiting for you", "19m", "-", "1", true, 1],
  ["T3 · docs", "to do", "-", "-", "-", true, 1],
  ["T4 · cli", "blocked", "-", "-", "1", true, 1],
]);
deep(out.rows.filter((x) => x.parent === "task:T1").map((x) => [x.label, x.depth, x.fold]), [["implement · loop", 2, false], ["feature-gate", 2, false]]);
assert.strictEqual(plain(out.rows.find((x) => x.parent === "task:T1" && x.label === "implement · loop")).rounds, "2", "a loop's rounds are its attempt");
// Cost is a dash in every row.
assert.ok(out.rows.every((x) => x.cost === "-"), "no row but the total has a cost");
// A row opens at the start when it needs a look or runs; a done or a waiting-to-start one is folded.
assert.strictEqual(row("design-gate#stage").open, false);
assert.strictEqual(row("tasks").open, true);
assert.strictEqual(row("task:T2").open, true);
assert.strictEqual(row("task:T1").open, false);
assert.strictEqual(row("task:T3").open, false);
// The total: the run's time and its usage; the only cost.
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

// ---- The decision: Approve asks for nothing; Reject needs a reason that has text. Nothing is sent: the server has no
// route that takes an answer, so the page says so.
assert.strictEqual(R.canReject(""), false);
assert.strictEqual(R.canReject("  \n\t"), false);
assert.strictEqual(R.canReject(undefined), false);
assert.strictEqual(R.canReject("the contract is wrong"), true);
assert.ok(/cannot take your answer yet/.test(R.notice()), R.notice());
assert.ok(/nothing was sent/i.test(R.notice()), R.notice());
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
console.log("ok");
