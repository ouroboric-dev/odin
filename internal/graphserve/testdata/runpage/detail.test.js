// Holds the answer of the run page to the stop that the person saw: detail.js with the page's other scripts, the DOM and fetch stubbed.
// Run: node detail.test.js <run.js> <layout.js> <map.js> <mapview.js> <motion.js> <detail.js>
const assert = require("assert"), fs = require("fs"), vm = require("vm");
const scripts = process.argv.slice(2).map((p) => fs.readFileSync(p, "utf8"));
const settle = async () => { for (let i = 0; i < 30; i++) await new Promise((r) => setImmediate(r)); };

function boot() {
  class El {
    constructor(tag) { Object.assign(this, { tagName: tag, children: [], className: "", dataset: {}, attrs: {}, style: {}, listeners: {}, hidden: false, open: false, value: "", id: "", _text: "" }); this.classList = { add() {}, remove() {}, toggle() {}, contains: () => false }; }
    get textContent() { return this._text + this.children.map((c) => c.textContent).join(""); }
    set textContent(v) { this._text = String(v); this.children = []; }
    set innerHTML(v) { this.children = [new El("svg")]; }
    get firstElementChild() { return this.children[0]; }
    append(...kids) { this.children.push(...kids); }
    replaceChildren(...kids) { this.children = kids; }
    setAttribute(k, v) { this.attrs[k] = String(v); }
    addEventListener(t, f) { (this.listeners[t] = this.listeners[t] || []).push(f); }
    click() { (this.listeners.click || []).forEach((f) => f({ target: this })); }
    enter(text) { this.value = text; (this.listeners.input || []).forEach((f) => f({ target: this })); }
    focus() {}
    contains() { return false; }
    showModal() { this.open = true; }
    close() { this.open = false; }
    all() { return this.children.flatMap((c) => [c, ...c.all()]); }
    querySelector() { return null; }
    querySelectorAll() { return []; }
  }
  const panel = new El("div"), body = new El("body"), posts = [];
  const page = { posts, waiting: null, answer: { status: 202, json: {} } };
  const fetch = async (url, init) => {
    if (init && init.method === "POST") { posts.push({ url, body: JSON.parse(init.body) }); return { status: page.answer.status, json: async () => page.answer.json }; }
    if (url.startsWith("api/run?")) return { status: 200, json: async () => ({ run: { id: "r1", state: "stopped", status: "stopped", usage: {} }, nodes: [], tasks: [], answers: [], waiting: page.waiting }) };
    return { status: 404, json: async () => null };
  };
  const ctx = {
    console, fetch, CSS: { escape: (s) => s }, localStorage: { getItem: () => null, setItem() {} }, addEventListener() {}, removeEventListener() {},
    matchMedia: () => ({ matches: false, addEventListener() {} }),
    document: { createElement: (t) => new El(t), createElementNS: (n, t) => new El(t), createTextNode: (t) => { const n = new El("#text"); n._text = String(t); return n; },
      getElementById: (id) => (id === "detail" ? panel : null), documentElement: new El("html"), querySelectorAll: () => [], addEventListener() {}, activeElement: null, body },
  };
  ctx.window = ctx;
  vm.createContext(ctx);
  scripts.forEach((s) => vm.runInContext(s, ctx));
  const button = (root, words) => { const b = root.all().find((e) => e.tagName === "button" && e.textContent === words); assert.ok(b, "no button " + words); return b; };
  return Object.assign(page, {
    detail: ctx.YggDetail,
    press: (words) => button(panel, words).click(),
    has: (words) => panel.textContent.includes(words),
    dialog: () => body.children[0],
    reason: () => body.all().find((e) => e.id === "reject-reason"),
    confirm: () => button(body, "Reject with this reason").click(),
    notice: () => body.all().find((e) => e.id === "reject-stop"),
  });
}

const first = { node: "build", gate: "escalation", since: "2026-12-20T10:00:00.123456789Z", file: "gates/a.md" };
const second = { node: "build", gate: "escalation", since: "2026-12-20T11:00:00.000000005Z", file: "gates/b.md" };
const names = (w, more) => ({ gate: w.node, stop: w.gate, since: w.since, ...more });

(async () => {
  // The dialog answers the stop for which it was opened, whatever a poll brought since, and says that the run left it.
  for (const next of [second, { ...first, gate: "guardrail-change" }, null]) {
    const page = boot();
    page.waiting = first;
    await page.detail.open("r1");
    page.press("Reject");
    page.reason().enter("the contract is wrong");
    await page.detail.refresh();
    assert.strictEqual(page.notice().hidden, true, "the run still waits at this stop");
    page.waiting = next;
    await page.detail.refresh();
    assert.strictEqual(page.dialog().open, true, "a poll closes no dialog");
    assert.strictEqual(page.notice().hidden, false, "the dialog says that the run left the stop");
    assert.strictEqual(page.reason().value, "the contract is wrong");
    page.answer = { status: 409, json: { error: "Load the page again" } };
    page.confirm();
    await settle();
    assert.deepStrictEqual(page.posts, [{ url: "api/reject?run=r1", body: names(first, { reason: "the contract is wrong" }) }]);
    assert.strictEqual(page.reason().value, "the contract is wrong", "a refused answer keeps the person's text");
    assert.strictEqual(page.dialog().open, true, "and the dialog, so that the person can copy it");
    assert.ok(page.notice().textContent.includes("Load the page again"), "with what the server says");
    page.dialog().close();
    if (!next) continue;
    assert.ok(page.has("Load the page again"), "the box says why");
    // Opened again, it is for the stop that the run waits at now.
    page.answer = { status: 202, json: {} };
    page.press("Reject");
    assert.strictEqual(page.notice().hidden, true);
    page.confirm();
    await settle();
    assert.deepStrictEqual(page.posts[1].body, names(next, { reason: "the contract is wrong" }));
    assert.strictEqual(page.reason().value, "", "a sent answer clears the text");
    assert.strictEqual(page.dialog().open, false);
  }
  // Approve answers the stop of the box that it is in.
  const page = boot();
  page.waiting = first;
  await page.detail.open("r1");
  page.press("Approve");
  await settle();
  assert.deepStrictEqual(page.posts[0].body, names(first));
  // An answer goes to the run for which the dialog was opened.
  const other = boot();
  other.waiting = first;
  await other.detail.open("r1");
  other.press("Reject");
  other.reason().enter("no");
  await other.detail.open("r2");
  assert.strictEqual(other.notice().hidden, false);
  other.confirm();
  await settle();
  assert.strictEqual(other.posts[0].url, "api/reject?run=r1");
  other.dialog().close();
  other.press("Approve");
  await settle();
  assert.strictEqual(other.posts[1].url, "api/approve?run=r2", "the next answer is not held up");
  console.log("ok");
})().catch((e) => { console.error(e); process.exit(1); });
