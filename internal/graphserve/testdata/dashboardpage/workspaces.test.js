// Cases of the rules of the workspace list (dashboardpage/workspaces.js). Run: node workspaces.test.js <path to workspaces.js>
const assert = require("assert"), fs = require("fs"), vm = require("vm");
const ctx = { console };
vm.createContext(ctx);
vm.runInContext(fs.readFileSync(process.argv[2], "utf8") + "\nthis.YggWorkspaces = YggWorkspaces;", ctx);
const W = ctx.YggWorkspaces;
const plain = (v) => JSON.parse(JSON.stringify(v));
const deep = (a, b) => assert.deepStrictEqual(plain(a), b);

// A row links to its workspace's run page, by a relative path with the trailing slash the dashboard asks for.
assert.strictEqual(W.href("example-studio"), "example-studio/runs/");
assert.strictEqual(W.href("unassigned"), "unassigned/runs/");
assert.strictEqual(W.href("z9"), "z9/runs/");
// A name the dashboard would never give is no link: the page draws no row for it.
for (const bad of ["", "a", "api", "Up", "a/b", "..", "../x", "-x", "x y", "javascript:alert(1)", "//evil.example",
  "x".repeat(33), "%2e%2e", null, undefined, 3, {}]) {
  assert.strictEqual(W.href(bad), "", "href(" + JSON.stringify(bad) + ")");
}

// The words of a row, and of the bar.
assert.strictEqual(W.counts({ running: 2, total: 5 }), "2 running · 5 total");
assert.strictEqual(W.counts({ running: 0, total: 0 }), "0 running · 0 total");
assert.strictEqual(W.counts({}), "0 running · 0 total");
assert.strictEqual(W.counts({ running: -1, total: "7" }), "0 running · 0 total");
assert.strictEqual(W.bar([{ name: "a1", running: 1, total: 3 }, { name: "b1", running: 2, total: 4 }]), "3 running · 7 total");
assert.strictEqual(W.bar([]), "No workspaces");

// The rows: the workspaces the server gave, in its order, each with its link; a name that is no link is left out.
deep(W.rows({ workspaces: [{ name: "es", running: 1, total: 2 }, { name: "../x", running: 0, total: 1 }, { name: "unassigned", running: 0, total: 4 }] }),
  [{ name: "es", href: "es/runs/", words: "1 running · 2 total", unassigned: false },
   { name: "unassigned", href: "unassigned/runs/", words: "0 running · 4 total", unassigned: true }]);
deep(W.rows({ workspaces: [] }), []);
// A document of another shape is no list.
assert.strictEqual(W.rows(null), null);
assert.strictEqual(W.rows({}), null);
assert.strictEqual(W.rows({ workspaces: "x" }), null);

console.log("workspaces.test.js: ok");
