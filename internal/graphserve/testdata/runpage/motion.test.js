// Cases of the Motion switch's rules (runpage/motion.js). Run: node motion.test.js <path to motion.js>
const assert = require("assert"), fs = require("fs"), vm = require("vm");
const store = {};
const ctx = {
  console,
  localStorage: { getItem: (k) => (k in store ? store[k] : null), setItem: (k, v) => { store[k] = String(v); }, removeItem: (k) => { delete store[k]; } },
  matchMedia: () => ({ matches: false, addEventListener() {} }),
  document: { documentElement: { dataset: {} } },
};
vm.createContext(ctx);
vm.runInContext(fs.readFileSync(process.argv[2], "utf8") + "\nthis.YggMotion = YggMotion;", ctx);
const M = ctx.YggMotion;
const plain = (v) => JSON.parse(JSON.stringify(v));

// The switch: on unless chosen off; a system that asks for reduced motion wins, and the switch is locked.
assert.deepStrictEqual(plain(M.state(null, false)), { on: true, locked: false });
assert.deepStrictEqual(plain(M.state("off", false)), { on: false, locked: false });
assert.deepStrictEqual(plain(M.state("on", false)), { on: true, locked: false });
assert.deepStrictEqual(plain(M.state(null, true)), { on: false, locked: true });
assert.deepStrictEqual(plain(M.state("on", true)), { on: false, locked: true });

// choose keeps the choice and marks the root: data-motion is "off" when nothing moves, absent when it does.
M.choose(false);
assert.strictEqual(store["ygg-graph-motion"], "off");
assert.strictEqual(ctx.document.documentElement.dataset.motion, "off");
assert.strictEqual(M.on(), false);
M.choose(true);
assert.strictEqual("ygg-graph-motion" in store, false);
assert.strictEqual("motion" in ctx.document.documentElement.dataset, false);
assert.strictEqual(M.on(), true);
// When the system asks for reduced motion, the choice cannot turn it on, at the start or after.
ctx.matchMedia = () => ({ matches: true, addEventListener() {} });
M.choose(true);
assert.strictEqual(M.on(), false);
assert.strictEqual(ctx.document.documentElement.dataset.motion, "off");
console.log("ok");
