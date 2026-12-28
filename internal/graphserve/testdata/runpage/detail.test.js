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
    contains(el) { return this === el || this.children.some((c) => c.contains(el)); }
    removeAttribute(k) { delete this.attrs[k]; }
    getBoundingClientRect() { return { width: 0, height: 0, left: 0, top: 0 }; }
    get firstChild() { return this.children[0]; }
    showModal() { this.open = true; }
    close() { this.open = false; }
    all() { return this.children.flatMap((c) => [c, ...c.all()]); }
    querySelector(q) { const m = /^\[data-(\w+)="(.*)"\]$/.exec(q); return this.all().find((e) => (m ? e.dataset[m[1]] === m[2] : q === "#" + e.id && e.id)) || null; }
    querySelectorAll(q) { return q === ".shell" ? this.all().filter((e) => e.className === "shell") : []; }
  }
  let clock = Date.parse("2026-12-20T12:00:00Z");
  let timers = [];
  const FakeDate = class extends Date { constructor(...a) { super(...(a.length ? a : [clock])); } static now() { return clock; } };
  const panel = new El("div"), body = new El("body"), posts = [];
  const page = { posts, waiting: null, answer: { status: 202, json: {} }, hold: null, answers: [] };
  const fetch = async (url, init) => {
    if (init && init.method === "POST") { posts.push({ url, body: JSON.parse(init.body) }); if (page.hold) await page.hold; return { status: page.answer.status, json: async () => page.answer.json }; }
    if (url.startsWith("api/run?")) return { status: 200, json: async () => ({ run: { id: url.slice("api/run?id=".length), state: "stopped", status: "stopped", usage: {}, current: { id: "build", top: "build" } }, nodes: [], tasks: [], answers: page.answers, waiting: page.waiting, parts: page.parts && structuredClone(page.parts), }) };
    if (url.startsWith("api/view?")) return { status: 200, json: async () => ({ nodes: [{ id: "build", kind: page.kind || "gate" }], refs: [] }) };
    return { status: 404, json: async () => null };
  };
  const ctx = {
    console, fetch, SERPENT: { open: "", closed: "" }, Date: FakeDate, setTimeout: (f, ms) => { timers.push({ f, at: clock + ms }); return timers.length; }, clearTimeout() {}, CSS: { escape: (s) => s }, navigator: { clipboard: { writeText: async (t) => { if (page.noClipboard) throw new Error("no"); page.copied = t; } } }, getSelection: () => ({ anchorNode: page.anchor || null, isCollapsed: !page.anchor, selectAllChildren: (el) => { page.anchor = el; page.selected = el.textContent; } }), localStorage: { getItem: () => null, setItem() {} }, addEventListener() {}, removeEventListener() {},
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
    find: (cls) => panel.all().filter((e) => e.className.split(" ").includes(cls)),
    order: () => panel.children.map((e) => e.className),
    drawn: (el) => { const say = (e) => "<" + e.tagName + (e.className ? "." + e.className : "") + (e.hidden ? " hidden" : "") + ">" + e._text + e.children.map(say).join(""); return say(el); },
    // key is what a browser does with a key on the element with the focus: Enter is a press when it goes down, again for each repeat, and
    // Space when it comes up, unless the page takes the event.
    key: (type, key, repeat) => {
      const el = ctx.document.activeElement;
      let taken = false;
      (el.listeners[type] || []).forEach((f) => f({ key, repeat: !!repeat, target: el, preventDefault() { taken = true; } }));
      if (!taken && el.tagName === "button" && (type === "keydown" ? key === "Enter" : key === " ")) el.click();
    },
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

const first = { node: "build", gate: "escalation", since: "2026-12-20T10:00:00.123456789Z", seen: "0123abcd", file: "gates/a.md" };
const second = { node: "build", gate: "escalation", since: "2026-12-20T11:00:00.000000005Z", seen: "4567cdef", file: "gates/b.md" };
const names = (w, more) => ({ gate: w.node, stop: w.gate, since: w.since, seen: w.seen, ...more });
// An answer that left the run at its stop renews the code alone: that is a new stop to the page, whose answer is to the new code.
{
  const R = {};
  vm.createContext(R);
  vm.runInContext(fs.readFileSync(require("path").join(__dirname, "../../runpage/run.js"), "utf8"), Object.assign(R, { window: R }));
  assert.ok(!R.YggRun.sameStop(first, { ...first, seen: "89ab0123" }));
  assert.ok(R.YggRun.sameStop(first, { ...first }));
}

(async () => {
  // The dialog answers the stop for which it was opened, whatever a poll brought since, and says that the run left it.
  for (const next of [second, { ...first, gate: "guardrail-change" }, { ...first, seen: "89ab0123" }, null]) {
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

  // The page of a run without parts is as it was.
  const none = boot();
  none.waiting = { ...first, gate: "design" };
  await none.detail.open("r1");
  assert.deepStrictEqual(none.order(), ["top", "decide", "rule", "halves"]);
  const glyph = "<svg>";
  assert.strictEqual(none.drawn(none.find("decide")[0]), "<section.decide><p.ask>build waits for you: the design · 1h 59m ago<div.actions><button.cmd go>" + glyph + "<#text>Approve<button.cmd invert>" + glyph + "<#text>Reject<button.tool>" + glyph + "<p.answer hidden>");

  // A stop between two parts: which one waits, what to do with each command alone, then the button, and no Reject.
  const between = boot();
  between.waiting = { ...first, gate: "part-done" };
  const push = "ygg run push r1 --project '/work/<b>my</b> folder'", go = "git -C '/work/<b>my</b> folder/repos/api' fetch origin && ygg run approve r1 part-done";
  between.parts = [{ repository: "repos/api", state: "delivered" }, { repository: "repos/web", state: "waiting", lines: ['"repos/api": push it. Run: ' + push, '"repos/api": merge "<img src=x>" it. Then run: ' + go] }];
  await between.detail.open("r1");
  assert.deepStrictEqual(between.order(), ["top", "decide at-part", "parts", "rule", "halves"]);
  const box = between.find("decide")[0];
  assert.ok(!box.textContent.includes("build") && box.textContent.startsWith("repos/web waits for repos/api · "), box.textContent);
  assert.deepStrictEqual(between.find("shell").map((e) => e.textContent), [push, go], "each command is alone, as text");
  const places = ["repos/web waits", push, go, "does not fetch", "Look again and go on"].map((x) => box.textContent.indexOf(x));
  assert.ok(places.every((at, i) => at >= 0 && (i === 0 || at > places[i - 1])), "in this order: " + places);
  assert.ok(!between.button("Reject") && !between.button("Approve"));
  assert.strictEqual(between.find("parts")[0].textContent, "Partsrepos/apideliveredrepos/webwaiting");

  // Copy takes the command and says so; it keeps the focus and its words through a poll, and where nothing can be copied it is selected.
  const copies = () => between.find("copy");
  copies()[1].focus();
  copies()[1].click();
  await settle();
  assert.strictEqual(between.copied, go);
  assert.deepStrictEqual(copies().map((b) => b.textContent), ["Copy", "Copied"]);
  assert.strictEqual(between.active(), copies()[1]);
  await between.detail.refresh();
  assert.strictEqual(between.active(), copies()[1]);
  between.noClipboard = true;
  copies()[0].click();
  await settle();
  assert.strictEqual(between.selected, push);
  assert.deepStrictEqual(copies().map((b) => b.textContent), ["Copy", "Copy"]);
  // A poll that draws the panel anew keeps the command selected, and selects no other in its place.
  between.selected = "";
  await between.detail.refresh();
  assert.strictEqual(between.selected, push);
  assert.strictEqual(between.anchor, between.find("shell")[0]);
  between.selected = "";
  between.parts[1].lines[0] += " --other";
  await between.detail.refresh();
  assert.strictEqual(between.selected, "");
  between.anchor = null;

  between.press("Look again and go on");
  await settle();
  assert.deepStrictEqual(between.posts[0], { url: "api/approve?run=r1", body: names(between.waiting) });
  assert.ok(between.has("Sent. The run looks again.") && !between.has("sent to build"));

  assert.strictEqual(between.button("Look again and go on").className, "cmd go");

  // Where the command brings the run forward, and not the button, the button is a quiet one.
  between.parts = [{ repository: "repos/api", state: "delivered" }, { repository: "repos/web", state: "waiting", lines: ['"repos/api": the task T1 was given up. To go on, run: ygg run retry r1 T1', '"repos/api": you did merge it. Then run: ygg run approve r1 part-done --merged \'repos/api=<commit>\''] }];
  await between.detail.refresh();
  assert.strictEqual(between.drawn(between.button("Look again")), "<button.cmd ><#text>Look again");
  assert.deepStrictEqual(between.find("what-to-do")[0].children.map((li) => li.children.map((e) => e.className)), [["says", "does"], ["says", "does", "put"]]);

  // When what to do changes within the stop, and the button with it, the button takes no press for a second and keeps the focus.
  const merge = '"repos/api": merge it. Then run: ygg run approve r1 part-done', sent = between.posts.length;
  between.later(1000); // it had changed too
  between.button("Look again").focus();
  between.parts[1].lines = [merge];
  await between.detail.refresh();
  const on = () => between.button("Look again and go on");
  assert.strictEqual(on().attrs["aria-disabled"], "true");
  assert.strictEqual(between.active(), on());
  assert.ok(!between.has("this is a new stop"));
  between.press("Look again and go on");
  between.later(900);
  between.parts[1].lines = [merge + " "]; // the same button: the second is not begun again
  await between.detail.refresh();
  between.press("Look again and go on");
  await settle();
  assert.strictEqual(between.posts.length, sent);
  between.later(100);
  assert.strictEqual(on().attrs["aria-disabled"], undefined);
  between.press("Look again and go on");
  await settle();
  assert.strictEqual(between.posts.length, sent + 1);

  // A key that was down when the button changed is no press of the new one, for as long as it is held.
  for (const key of ["Enter", " "]) {
    between.parts[1].lines = [merge.replace("approve", "retry")];
    await between.detail.refresh();
    between.later(1000);
    between.button("Look again").focus();
    between.parts[1].lines = [merge];
    await between.detail.refresh();
    const before = between.posts.length;
    between.key("keydown", key, true);
    between.key("keydown", key); // down again in the pause
    between.later(1000);
    between.key("keydown", key, true);
    between.key("keydown", key, true);
    between.key("keyup", key);
    await settle();
    assert.strictEqual(between.posts.length, before, "held: " + JSON.stringify(key));
    between.key("keydown", key);
    between.key("keyup", key);
    await settle();
    assert.strictEqual(between.posts.length, before + 1, "pressed anew: " + JSON.stringify(key));
  }

  // A look between two parts renews the code alone, at the stop that the box is of: no words of a new stop, the focus stays, and
  // the button sends the code that the box is drawn with now.
  between.button("Look again and go on").focus();
  between.waiting = { ...between.waiting, seen: "89ab0123" };
  await between.detail.refresh();
  assert.ok(!between.has("this is a new stop"));
  assert.strictEqual(between.active(), between.button("Look again and go on"));
  const looks = between.posts.length;
  between.press("Look again and go on");
  await settle();
  assert.deepStrictEqual(between.posts[looks].body, names(between.waiting));

  // That an answer was for an earlier stop is said until the next stop, also when only the code changed meanwhile.
  between.waiting = { ...between.waiting, seen: "9ab01234" };
  between.answer = { status: 409, json: { error: "Load the page again", earlier_stop: true } };
  between.later(1000);
  between.press("Look again and go on");
  await settle();
  assert.ok(between.has("Your answer did not count: it was for an earlier stop."));
  between.waiting = { ...between.waiting, since: "2026-11-30T12:00:00Z", seen: "ab012345" };
  await between.detail.refresh();
  assert.ok(!between.has("Your answer did not count: it was for an earlier stop."), "it is not of this stop");

  // A reason that was sent and then refused by the command is in the dialog again, also after a resume renewed the code.
  const renewed = boot();
  renewed.waiting = first;
  await renewed.detail.open("r1");
  renewed.press("Reject");
  renewed.reason().enter("the contract is wrong");
  renewed.confirm();
  await settle();
  renewed.waiting = { ...first, seen: "89ab0123" };
  await renewed.detail.refresh();
  renewed.press("Reject");
  assert.strictEqual(renewed.reason().value, "the contract is wrong");
  renewed.confirm();
  await settle();
  assert.deepStrictEqual(renewed.posts[1].body, names(renewed.waiting, { reason: "the contract is wrong" }));

  // At every other stop a new code is a new stop: something that it showed changed, and a press on its way must not land on it.
  const changed = boot();
  changed.waiting = first;
  await changed.detail.open("r1");
  changed.button("Approve").focus();
  changed.waiting = { ...first, seen: "89ab0123" };
  await changed.detail.refresh();
  assert.ok(changed.has("The run stopped again: this is a new stop."));
  assert.ok(/new stop/.test(changed.active().textContent));
  changed.press("Approve");
  await settle();
  assert.deepStrictEqual(changed.posts, []);

  // A run that goes on has its parts, and no box.
  between.waiting = null;
  between.parts = [{ repository: "repos/api", state: "merged" }, { repository: "repos/web", state: "building" }];
  await between.detail.refresh();
  assert.deepStrictEqual(between.order(), ["top", "parts", "rule", "halves"]);
  console.log("ok");
})().catch((e) => { console.error(e); process.exit(1); });
