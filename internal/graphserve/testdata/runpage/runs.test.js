// Cases of the rules of the run list (runpage/runs.js). Run: node runs.test.js <path to runs.js>
const assert = require("assert"), fs = require("fs"), vm = require("vm");
const ctx = { console };
vm.createContext(ctx);
vm.runInContext(fs.readFileSync(process.argv[2], "utf8") + "\nthis.YggRuns = YggRuns;", ctx);
const R = ctx.YggRuns;
// Values made in the context have its own Array and Object: compare them as plain data.
const plain = (v) => JSON.parse(JSON.stringify(v));
const deep = (a, b) => assert.deepStrictEqual(plain(a), b);
const NOW = Date.parse("2026-12-18T12:00:00Z");
const ago = (ms) => new Date(NOW - ms).toISOString();
const e = (id, state, extra) => Object.assign({ id, graph: "software", graph_version: "1", status: "x", state, live: false, updated: ago(60000) }, extra);

// Group of a run, by the state of its entry.
assert.strictEqual(R.groupOf(e("a", "stopped")), "need");
assert.strictEqual(R.groupOf(e("a", "failed")), "failed");
assert.strictEqual(R.groupOf(e("a", "interrupted")), "failed");
assert.strictEqual(R.groupOf(e("a", "unknown")), "failed");
assert.strictEqual(R.groupOf({ id: "a", error: "cannot read" }), "failed");
assert.strictEqual(R.groupOf(e("a", "running")), "running");
assert.strictEqual(R.groupOf(e("a", "paused")), "paused");
assert.strictEqual(R.groupOf(e("a", "done")), "done");

// Five groups, in this order, each keeps the server's order; Done starts folded and the others open.
const runs = [e("r1", "running"), e("s1", "stopped"), e("d1", "done"), e("f1", "failed"), e("s2", "stopped"), e("d2", "done"), e("p1", "paused")];
const g = R.group(runs);
deep(g.map((x) => x.key), ["need", "failed", "running", "paused", "done"]);
deep(g.map((x) => x.title), ["Needs you", "Failed", "Running", "Paused", "Done"]);
deep(g.map((x) => x.runs.map((r) => r.id)), [["s1", "s2"], ["f1"], ["r1"], ["p1"], ["d1", "d2"]]);
deep(g.map((x) => x.open), [true, true, true, true, false]);
// An empty list still has the four groups, with no runs.
deep(R.group([]).map((x) => x.runs.length), [0, 0, 0, 0, 0]);

// The bar's counts: only what needs a person, nothing for zero.
assert.strictEqual(R.counts(g), "2 need you · 1 failed");
assert.strictEqual(R.counts(R.group([e("s", "stopped")])), "1 needs you");
assert.strictEqual(R.counts(R.group([e("f", "failed")])), "1 failed");
assert.strictEqual(R.counts(R.group([e("d", "done"), e("r", "running")])), "Nothing needs you");
assert.strictEqual(R.counts(R.group([])), "No runs");

// The tab: "Ouroboric", with the counts in front when something needs attention.
assert.strictEqual(R.title(g), "Failed 1 · Needs you 2 · Ouroboric");
assert.strictEqual(R.title(R.group([e("s", "stopped")])), "Needs you 1 · Ouroboric");
assert.strictEqual(R.title(R.group([e("d", "done")])), "Ouroboric");

// The words of a row: the state and how long ago the run last changed.
assert.strictEqual(R.words(e("a", "stopped", { updated: ago(12 * 60000) }), NOW), "waiting for you · 12m ago");
assert.strictEqual(R.words(e("a", "running", { updated: ago(8000) }), NOW), "running · 8 s ago");
assert.strictEqual(R.words(e("a", "failed", { updated: ago(3 * 3600000 + 5 * 60000) }), NOW), "failed · 3h 5m ago");
assert.strictEqual(R.words(e("a", "done", { updated: ago(2 * 86400000) }), NOW), "done · 2d 0h ago");
assert.strictEqual(R.words(e("a", "paused"), NOW), "paused · 1m ago");
assert.strictEqual(R.words(e("a", "done", { updated: undefined }), NOW), "done");
assert.strictEqual(R.words({ id: "a", error: "cannot read" }, NOW), "cannot read");
// A date from the server has nanoseconds; the browser reads milliseconds.
assert.strictEqual(R.words(e("a", "running", { updated: "2026-12-18T11:59:30.123456789Z" }), NOW), "running · 29 s ago");

// The mark: the serpent ring in the state's colour token, closed when done.
deep(R.mark(e("a", "stopped")), { color: "accent", closed: false });
deep(R.mark(e("a", "failed")), { color: "crit", closed: false });
deep(R.mark(e("a", "running")), { color: "text", closed: false });
deep(R.mark(e("a", "paused")), { color: "muted", closed: false });
deep(R.mark(e("a", "done")), { color: "ok", closed: true });
deep(R.mark({ id: "a", error: "x" }), { color: "crit", closed: false });
console.log("ok");
