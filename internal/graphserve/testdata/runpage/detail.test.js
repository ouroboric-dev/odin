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
    focus() { ctx.document.activeElement = this; }
    contains(el) { return this.children.some((c) => c === el || c.contains(el)); }
    removeAttribute(k) { delete this.attrs[k]; }
    getBoundingClientRect() { return { width: 0, height: 0, left: 0, top: 0 }; }
    get firstChild() { return this.children[0]; }
    showModal() { this.open = true; }
    close() { this.open = false; }
    all() { return this.children.flatMap((c) => [c, ...c.all()]); }
    querySelector(q) { const m = /^\[data-(\w+)="(.*)"\]$/.exec(q); return this.all().find((e) => (m ? e.dataset[m[1]] === m[2] : q === "#" + e.id && e.id)) || null; }
    querySelectorAll() { return []; }
  }
  let clock = Date.parse("2026-12-20T12:00:00Z");
  let timers = [];
  const FakeDate = class extends Date { constructor(...a) { super(...(a.length ? a : [clock])); } static now() { return clock; } };
  const panel = new El("div"), body = new El("body"), posts = [];
  const page = { posts, waiting: null, answer: { status: 202, json: {} }, hold: null, answers: [] };
  const fetch = async (url, init) => {
    if (init && init.method === "POST") { posts.push({ url, body: JSON.parse(init.body) }); if (page.hold) await page.hold; return { status: page.answer.status, json: async () => page.answer.json }; }
    if (url.startsWith("api/run?")) return { status: 200, json: async () => ({ run: { id: url.slice("api/run?id=".length), state: "stopped", status: "stopped", usage: {}, current: { id: "build", top: "build" } }, nodes: [], tasks: [], answers: page.answers, waiting: page.waiting, }) };
    if (url.startsWith("api/view?")) return { status: 200, json: async () => ({ nodes: [{ id: "build", kind: page.kind || "gate" }], refs: [] }) };
    return { status: 404, json: async () => null };
  };
  const ctx = {
    console, fetch, SERPENT: { open: "", closed: "" }, Date: FakeDate, setTimeout: (f, ms) => { timers.push({ f, at: clock + ms }); return timers.length; }, clearTimeout() {}, CSS: { escape: (s) => s }, localStorage: { getItem: () => null, setItem() {} }, addEventListener() {}, removeEventListener() {},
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
    later: (ms) => { clock += ms; const due = timers.filter((t) => t.at <= clock); timers = timers.filter((t) => t.at > clock); due.forEach((t) => t.f()); },
    button: (words) => panel.all().find((e) => e.tagName === "button" && e.textContent === words),
    active: () => ctx.document.activeElement,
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
    page.answer = { status: 409, json: { error: "Load the page again", earlier_stop: true } };
    page.confirm();
    await settle();
    assert.deepStrictEqual(page.posts, [{ url: "api/reject?run=r1", body: names(first, { reason: "the contract is wrong" }) }]);
    assert.strictEqual(page.reason().value, "the contract is wrong", "a refused answer keeps the person's text");
    assert.strictEqual(page.dialog().open, true, "and the dialog, so that the person can copy it");
    assert.ok(page.notice().textContent === "Your answer did not count: it was for an earlier stop.", "with what became of the answer");
    page.dialog().close();
    if (!next) continue;
    assert.ok(page.has("Your answer did not count: it was for an earlier stop."), "the box says why");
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
  assert.strictEqual(other.notice().textContent, "This answer is for run r1, which is not the one shown.");
  other.confirm();
  await settle();
  assert.ok(other.has("Run r1: Reject sent to build."), "the panel names the run that was answered");
  assert.strictEqual(other.dialog().open, false);
  await other.detail.open("r1");
  assert.ok(!other.has("Run r1: "), "until another run is picked");
  await other.detail.open("r2");
  assert.strictEqual(other.posts[0].url, "api/reject?run=r1");
  other.press("Approve");
  await settle();
  assert.strictEqual(other.posts[1].url, "api/approve?run=r2", "the next answer is not held up");
  // Back at the run for which it was opened, the dialog says nothing of another.
  const back = boot();
  back.waiting = first;
  await back.detail.open("r1");
  back.press("Reject");
  await back.detail.open("r2");
  await back.detail.open("r1");
  assert.strictEqual(back.notice().hidden, true);

  // The box says what the stop is for.
  assert.ok(back.has("build waits for you: a loop that gave up"), "the kind of the stop");

  // Another stop in an open box: the box says so, and Approve takes no click for a second.
  const again = boot();
  again.waiting = first;
  await again.detail.open("r1");
  assert.ok(!again.has("this is a new stop"));
  again.button("Approve").focus();
  await again.detail.refresh();
  assert.strictEqual(again.active(), again.button("Approve"), "a poll keeps the focus on the button");
  again.waiting = second;
  await again.detail.refresh();
  assert.ok(again.has("The run stopped again: this is a new stop."));
  assert.notStrictEqual(again.active(), again.button("Approve"), "the focus is not on the new stop's button");
  assert.ok(/new stop/.test(again.active().textContent), "but on the words, for who does not see them");
  assert.strictEqual(again.button("Approve").attrs["aria-disabled"], "true");
  again.press("Approve");
  again.later(900);
  await again.detail.refresh(); // a poll in that second changes nothing
  again.press("Approve");
  await settle();
  assert.deepStrictEqual(again.posts, []);
  again.later(100);
  assert.strictEqual(again.button("Approve").attrs["aria-disabled"], undefined);
  assert.ok(again.has("this is a new stop"), "the words stay");
  again.press("Approve");
  await settle();
  assert.deepStrictEqual(again.posts[0].body, names(second));

  // An answer that did not count has the page read the run at once, and its words stay in the box of the stop that came.
  const late = boot();
  late.waiting = first;
  await late.detail.open("r1");
  late.waiting = second;
  late.answer = { status: 409, json: { error: "Load the page again", earlier_stop: true } };
  late.press("Approve");
  await settle();
  assert.ok(late.has("this is a new stop") && late.has("Your answer did not count: it was for an earlier stop."));
  await late.detail.refresh();
  assert.ok(late.has("Your answer did not count"));

  // A text that the person changed while the answer was on its way stays, and so does the dialog that they opened.
  const typed = boot();
  typed.waiting = first;
  await typed.detail.open("r1");
  typed.press("Reject");
  typed.reason().enter("one");
  let arrive;
  typed.hold = new Promise((r) => { arrive = r; });
  typed.confirm();
  typed.press("Reject");
  typed.reason().enter("two");
  arrive();
  await settle();
  assert.strictEqual(typed.reason().value, "two");
  assert.strictEqual(typed.dialog().open, true);

  // The command can still refuse a text that the server took: at the same stop it is there again, and not at the next.
  const kept = boot();
  kept.waiting = first;
  await kept.detail.open("r1");
  kept.press("Reject");
  kept.reason().enter("the contract is wrong");
  kept.confirm();
  await settle();
  assert.strictEqual(kept.reason().value, "");
  await kept.detail.refresh();
  kept.press("Reject");
  assert.strictEqual(kept.reason().value, "the contract is wrong");
  kept.reason().enter("");
  kept.dialog().close();
  kept.waiting = second;
  await kept.detail.refresh();
  kept.press("Reject");
  assert.strictEqual(kept.reason().value, "");

  // Reject is there only at a stop that takes one.
  for (const [kind, gate, there] of [["gate", "design", true], ["loop", "escalation", true], ["loop", "guardrail-change", false], ["exec", "policy-violation", false]]) {
    const p = boot();
    p.kind = kind;
    p.waiting = { ...first, gate };
    await p.detail.open("r1");
    assert.strictEqual(!!p.button("Reject"), there, kind + " " + gate);
    assert.ok(p.button("Approve"));
  }
  console.log("ok");
})().catch((e) => { console.error(e); process.exit(1); });
