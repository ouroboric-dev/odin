// Holds the rules of the run's panel (runpage/run.js) to a real run: what api/run and api/view?run= gave for a fixture.
// Run: node run-real.test.js <run.js> <api/run answer> <api/view?run= answer>
const assert = require("assert"), fs = require("fs"), vm = require("vm");
const ctx = { console };
vm.createContext(ctx);
vm.runInContext(fs.readFileSync(process.argv[2], "utf8") + "\nthis.YggRun = YggRun;", ctx);
const R = ctx.YggRun;
const doc = JSON.parse(fs.readFileSync(process.argv[3], "utf8"));
const view = JSON.parse(fs.readFileSync(process.argv[4], "utf8"));
const now = Date.now();
const out = JSON.parse(JSON.stringify(R.rows(doc, view, now)));
const top = out.rows.filter((r) => r.parent === "");
assert.ok(top.length > 0, "a run with nodes has rows");
// Every node of the graph's top level is a row, in a stage or on its own.
const keys = new Set(out.rows.map((r) => r.label));
for (const node of view.nodes) assert.ok(keys.has(node.id), "no row for " + node.id);
// Every task is a row, and its steps are under it.
for (const task of doc.tasks) {
  const row = out.rows.find((r) => r.key === "task:" + task.id);
  assert.ok(row, "no row for task " + task.id);
  assert.ok(out.rows.some((r) => r.parent === row.key), "no steps under " + task.id);
}
assert.ok(out.rows.every((r) => /^(-|~?\$\d+\.\d\d)$/.test(r.cost)), "a row has a dash or a cost");
assert.ok(/^~?\$\d+\.\d\d$/.test(out.total.cost), out.total.cost);
assert.ok(out.total.time !== "", "the total has a time");
// A row that is under another names a row that is there.
const all = new Set(out.rows.map((r) => r.key));
for (const r of out.rows) assert.ok(r.parent === "" || all.has(r.parent), r.key + " hangs under nothing");
assert.strictEqual(new Set(out.rows.map((r) => r.key)).size, out.rows.length, "the keys of the rows are not all different");
// Folding every row away leaves the top, and opening every row shows all.
const shut = {}, open = R.setAll(out.rows, true);
out.rows.forEach((r) => { if (r.fold) shut[r.key] = false; });
assert.strictEqual(R.visible(out.rows, shut).length, top.length);
assert.strictEqual(R.visible(out.rows, open).length, out.rows.length);
console.log("ok");
