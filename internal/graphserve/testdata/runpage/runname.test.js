// Holds the run list of page.js to the names and the filter: a row shows entry.name (as text) with the run id; the filter
// finds runs by reference, and two runs of one reference are both listed. The DOM, fetch and the scripts are stubs.
// Run: node runname.test.js <page.js> <runs.js>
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
  addEventListener(t, f) { (this.on = this.on || {})[t] = f; }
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
const html = "<img src=x onerror=alert(1)>";
const entries = [
  { id: "r-1", state: "running", graph: "g", updated: "", reference: "OU-42", title: "First try", name: "alpha" },
  { id: "r-2", state: "done", graph: "g", updated: "", reference: "OU-42", title: "Second try" },
  { id: "r-3", state: "done", graph: "g", updated: "", reference: "OU-7", title: "Other", name: html },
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
  const rows = () => byId("run-groups").querySelectorAll("button.run");
  const ids = () => rows().map((b) => b.querySelector(".id").textContent);
  assert.deepStrictEqual(ids().sort(), ["r-1", "r-2", "r-3"]);
  const row = (id) => rows().find((b) => b.querySelector(".id").textContent === id);
  assert.strictEqual(row("r-1").querySelector(".name").textContent, "alpha", "a named row shows its name");
  assert.strictEqual(row("r-2").querySelector(".name"), null, "an unnamed row shows what it showed");
  assert.strictEqual(row("r-3").querySelector(".name").textContent, html, "an HTML name is text");
  assert.ok(!rows().some((b) => b.all().some((e) => e.tagName === "img")), "no element was made from a name");
  const filter = byId("run-filter");
  assert.strictEqual(typeof filter.on.input, "function", "the filter listens");
  filter.value = "ou-42";
  filter.on.input();
  assert.deepStrictEqual(ids().sort(), ["r-1", "r-2"], "both runs of one reference are listed");
  assert.deepStrictEqual(rows().map((b) => b.entry.title).sort(), ["First try", "Second try"]);
  filter.value = "alph";
  filter.on.input();
  assert.deepStrictEqual(ids(), ["r-1"], "a name is found");
  timers.forEach((f) => f());
  assert.deepStrictEqual(ids(), ["r-1"], "the filter stays through a tick");
  filter.value = "zzz-no-such";
  filter.on.input();
  assert.strictEqual(ids().length, 0);
  assert.strictEqual(byId("runs-note").textContent, "No run matches the filter.", "no match is said");
  assert.strictEqual(byId("runs-note").hidden, false);
  filter.value = "";
  filter.on.input();
  assert.strictEqual(ids().length, 3);
  assert.strictEqual(byId("runs-note").textContent, "", "the message goes with the filter");
  assert.strictEqual(byId("runs-note").hidden, true);
  console.log("ok");
})().catch((e) => { console.error(e); process.exit(1); });
