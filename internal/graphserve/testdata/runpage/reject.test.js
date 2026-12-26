// Holds the page's rule of which stop takes a rejection to what the engine says.
// Run: node reject.test.js <run.js> <the stops: [{ Doc, View, Want, What }]>
const assert = require("assert"), fs = require("fs"), vm = require("vm");
const ctx = { console };
vm.createContext(ctx);
vm.runInContext(fs.readFileSync(process.argv[2], "utf8") + "\nthis.YggRun = YggRun;", ctx);
const stops = JSON.parse(fs.readFileSync(process.argv[3], "utf8"));
for (const s of stops) assert.strictEqual(ctx.YggRun.rejectable(s.Doc, s.View), s.Want, s.What);
assert.ok(stops.some((s) => s.Want) && stops.some((s) => !s.Want), "stops of both kinds");
assert.strictEqual(ctx.YggRun.rejectable(stops.find((s) => !s.Want && s.Doc.waiting.gate !== "part-done").Doc, null), true, "without the graph the engine says whether the stop takes one");
assert.strictEqual(ctx.YggRun.rejectable(stops.find((s) => s.Doc.waiting.gate === "part-done").Doc, null), false, "between two parts nothing is rejected, with the graph or without it");
console.log("ok");
