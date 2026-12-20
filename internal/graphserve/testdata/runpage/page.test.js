// Holds the run list of page.js to what the rows say: each row shows the words of its own list entry, also when two
// entries share an id (two projects of one workspace). The DOM, fetch and the other scripts are stubs.
// Run: node page.test.js <page.js> <runs.js>
const assert = require("assert"), fs = require("fs"), vm = require("vm");

class El {
  constructor(tag) {
    this.tagName = tag; this.children = []; this.className = ""; this.dataset = {}; this.attrs = {}; this.hidden = false;
    this._text = ""; this.content = { firstElementChild: { cloneNode: () => new El("svg") } }; this.classList = { add: () => {} };
  }
  get textContent() { return this._text + this.children.map((c) => c.textContent).join(""); }
  set textContent(v) { this._text = String(v); this.children = []; }
  append(...kids) { this.children.push(...kids); }
  replaceChildren(...kids) { this.children = kids; this._text = ""; }
  setAttribute(k, v) { this.attrs[k] = v; }
  addEventListener() {}
  contains(el) { return el === this; }
  closest() { return null; }
  all() { return this.children.flatMap((c) => [c, ...c.all()]); }
  has(el, sel) {
    const [tag, cls] = sel.split(".");
    return (!tag || el.tagName === tag) && (!cls || el.className.split(" ").includes(cls));
  }
  querySelectorAll(sel) { return this.all().filter((e) => this.has(e, sel)); }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
}
const els = {};
const byId = (id) => els[id] || (els[id] = new El("div"));
const timers = [];
const entries = [
  { id: "20261209-000000-000516", state: "running", graph: "g", updated: "" },
  { id: "20261209-000000-000516", state: "done", graph: "g", updated: "" },
];
const ctx = {
  console, Date, Number, String, Array, Promise, Object, JSON, RegExp,
  document: { getElementById: byId, createElement: (t) => new El(t), activeElement: null, hidden: false, title: "",
    addEventListener() {}, querySelectorAll: () => [], title_: "" },
  location: { hash: "" }, history: { replaceState() {} }, localStorage: { getItem: () => null, setItem() {} },
  CSS: { escape: (s) => s }, addEventListener() {},
  setInterval: (f) => { timers.push(f); return timers.length; }, clearInterval() {}, setTimeout() { return 0; },
  fetch: async () => ({ status: 200, json: async () => ({ runs: entries }) }),
  YggMotion: { on: () => false, locked: () => false, watch() {}, choose() {} },
  YggMode: { saved: () => "system", choose() {} },
  YggDetail: { ring: () => new El("span"), open: async () => true, refresh: async () => true },
  YggClean: { routes: async () => false }, // the delete is clean.test.js's: here the server has none
};
vm.createContext(ctx);
vm.runInContext(fs.readFileSync(process.argv[3], "utf8") + "\nthis.YggRuns = YggRuns;", ctx);
vm.runInContext(fs.readFileSync(process.argv[2], "utf8"), ctx);

(async () => {
  for (let i = 0; i < 20; i++) await new Promise((r) => setImmediate(r));
  const words = () => byId("run-groups").querySelectorAll("button.run").map((b) => b.querySelector(".words").textContent);
  const before = words();
  assert.strictEqual(before.length, 2, "two rows");
  assert.notStrictEqual(before[0], before[1], "the two rows say different things: " + before);
  assert.ok(timers.length >= 2, "the page starts its timers");
  timers.forEach((f) => f()); // every tick: the rows' words are written again
  assert.deepStrictEqual(words(), before, "a tick gave a row the words of another entry of the same id");
  console.log("ok");
})().catch((e) => { console.error(e); process.exit(1); });
