// Holds the map's rules (runpage/map.js) and the shared layout (page/layout.js) to a real run.
// Run: node map-real.test.js <layout.js> <map.js> <api/run answer> <api/view?run= answer>
const assert = require("assert"), fs = require("fs"), vm = require("vm");
const ctx = { console, globalThis: null };
ctx.globalThis = ctx;
vm.createContext(ctx);
vm.runInContext(fs.readFileSync(process.argv[2], "utf8"), ctx);
vm.runInContext(fs.readFileSync(process.argv[3], "utf8") + "\nthis.YggMap = YggMap;", ctx);
const doc = JSON.parse(fs.readFileSync(process.argv[4], "utf8"));
const view = JSON.parse(fs.readFileSync(process.argv[5], "utf8"));
const plan = JSON.parse(JSON.stringify(ctx.YggLayout.layout(view)));
const M = ctx.YggMap;
assert.ok(plan.boxes.length > 0, "a run with a graph has boxes");
const known = new Set(["todo", "running", "done", "failed", "paused", "waiting", "skipped", "interrupted", "blocked"]);
for (const b of plan.boxes) assert.ok(known.has(M.stateOf(doc, b.id)), b.id + " has a state the page cannot colour");
const gate = M.gateBox(doc);
if (gate !== "") assert.ok(plan.boxes.some((b) => b.id === gate), "the gate " + gate + " is no box of the map");
const f = M.fit({ width: plan.width, height: plan.height }, { w: 400, h: 300 }, 8);
assert.ok(f.scale > 0 && f.scale <= 1);
assert.ok(plan.width * f.scale <= 400 + 1e-6 && plan.height * f.scale <= 300 + 1e-6, "the map does not fit its pane");
// Closing every stage and loop leaves only closed boxes at the top level: the four stages of the software pack, say.
const stages = JSON.parse(JSON.stringify(ctx.YggLayout.layout(view).stages));
const shut = M.collapseAll(view, stages);
const folded = JSON.parse(JSON.stringify(ctx.YggLayout.layout(view, shut)));
assert.ok(folded.boxes.length > 0 && folded.boxes.every((b) => b.closed || (b.kind !== "foreach" && b.kind !== "fanout" && b.kind !== "loop" && b.kind !== "stage")), "a stage or loop is left open");
assert.ok(folded.boxes.filter((b) => b.kind === "stage").length === stages.length, "a stage has no closed box");
assert.ok(M.allShut(view, stages, shut) === (shut.length > 0));
for (const id of M.overviewClosed(view, doc, stages)) assert.ok(shut.includes(id), id + " is closed in the overview and is no stage or loop");
console.log("ok");
