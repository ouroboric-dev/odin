// Holds the delete of the run page (run-cleaning spec §3.5, RC-T06): the rules of clean.js, then the page's flow with
// page.js, against a stubbed DOM and fetch. The delete asks for the level, reads api/clean-plan only then, shows a
// refusal in words with no confirm, or the size and a confirm that POSTs exactly {id, level, discard_unpushed}; the
// discard of unpushed work is the person's own tick, read again before the confirm; after a 202 the row goes when the
// list no longer holds the run, and a clean that ends with the run still listed shows its log, as text.
// Run: node clean.test.js <clean.js> <runs.js> <page.js>
const assert = require("assert"), fs = require("fs"), vm = require("vm");
const [cleanJS, runsJS, pageJS] = process.argv.slice(2).map((p) => fs.readFileSync(p, "utf8"));

const settle = async () => { for (let i = 0; i < 30; i++) await new Promise((r) => setImmediate(r)); };
const reply = (status, json) => ({ status, json: async () => { if (json === undefined) throw new SyntaxError("not JSON"); return json; } });
const plain = (o) => JSON.parse(JSON.stringify(o));

// ---- clean.js alone
const C = (() => {
  const ctx = { console, Promise, JSON, Number, String, RegExp, Object, encodeURIComponent };
  vm.createContext(ctx);
  vm.runInContext(cleanJS + "\nthis.YggClean = YggClean;", ctx);
  return ctx.YggClean;
})();

const UNPUSHED = "run r1 landed abc123 in tools/hello, which no pull request holds (prs.txt does not name it and it is not on origin/main): open its pull request, or pass --discard-unpushed";
const RUNNING = "run r1 is running: ygg status r1 --project /w/p shows it; it can go once it has stopped: wait for it to end or stop its process";
const CONFIG = "the dashboard removes a run's folder only once the sandbox engine of the config the run ran with has stopped the run's containers, and its run.json records no config, so the engine that holds its containers is not known: run ygg run rm r1 --level run --project /w/p --config <factory.yaml> in a shell, or use --level forget, which removes only the run's lines of the index";
const MARKER = "the project /w/p is not a disposable clone: the index has no marker for run r1; --level run removes the run alone";
const SHARED = "the clone /w/p holds the run r2, which is not in the request: name it too, or use --level run";
const UMBRELLA = "the clone holds the run's documents for the umbrella's pull request: run scripts/ygg-run-prs.sh --after-merge first, or --discard-unpushed";
const COPY = "run r1 works in a copy, /w/runs/r1, which holds what is nowhere else: engine/a: 2 commit(s), at refs/heads/main (abc123). Keep what you want of it, then pass --discard-unpushed, which lets all of it go; --level forget leaves the folder";
const UNTOLD = "cannot read what run r1 landed: no such file; --discard-unpushed lets it go";
const MOUNT = "/w/runs/r1/p/data is a mount in /w/runs/r1, and a removal would take the files behind it: unmount it first";
const STUCK = "/w/runs/r1 holds folders that ygg may not empty, as a container's user may own them: /w/runs/r1/p/data. ygg did not look whether a container of the run is still there. Before you remove a folder, stop them first: ygg run clean --project /w/p --config <factory.yaml> --apply; then ygg run rm r1 says how to remove the folders";
const HALF = "ygg: remove /w/p/data: permission denied. /w/p holds folders that ygg may not empty, as a container's user may own them. This removes them: podman unshare rm -rf '/w/p/data'; then run the same command again\nexit 1\n";
const TWIN = "another run folder holds the same run id (an experiment cell?), /w/cell/project/.factory/runs/r1: the container sweep cannot tell them apart; use --no-containers, or forget the other folder first (ygg run rm r1 --project /w/cell/project --level forget)";
const NOLOCK = "the lock of run r1 cannot be read, so the container sweep cannot tell a live run of /w/p from a stopped one: --level forget removes its lines alone";

(async () => {
  // The three levels, in order, with their words.
  assert.deepStrictEqual(plain(C.levels).map((l) => l.key), ["forget", "run", "clone"]);
  assert.ok(/list only; files stay/.test(C.levels[0].words), C.levels[0].words);
  assert.ok(/folder and stop its containers/.test(C.levels[1].words), C.levels[1].words);
  assert.ok(/whole clone made for this run/.test(C.levels[2].words), C.levels[2].words);
  // Sizes as ygg run rm prints them.
  assert.strictEqual(C.size(0), "0 B");
  assert.strictEqual(C.size(1023), "1023 B");
  assert.strictEqual(C.size(1536), "1.5 KiB");
  assert.strictEqual(C.size(5 * 1024 * 1024), "5.0 MiB");
  assert.strictEqual(C.size(3 * 1024 ** 3), "3.0 GiB");
  // Each refusal in words of its own.
  assert.ok(/running/i.test(C.why(RUNNING)), C.why(RUNNING));
  assert.ok(/no pull request/i.test(C.why(UNPUSHED)), C.why(UNPUSHED));
  assert.ok(/config/i.test(C.why(CONFIG)), C.why(CONFIG));
  assert.ok(/not marked disposable/i.test(C.why(MARKER)), C.why(MARKER));
  assert.ok(/another run/i.test(C.why(SHARED)), C.why(SHARED));
  assert.ok(/same id/i.test(C.why(TWIN)), C.why(TWIN));
  assert.ok(/umbrella/i.test(C.why(UMBRELLA)), C.why(UMBRELLA));
  assert.strictEqual(C.unpushed(UMBRELLA), true, "the discard box lets the documents go too");
  assert.ok(/lock cannot be read/i.test(C.why(NOLOCK)), C.why(NOLOCK));
  assert.ok(C.why("something new") !== "", "an unknown reason still has words");
  assert.strictEqual(C.unpushed(UNPUSHED), true);
  // The engine refuses also when it cannot tell, so the words say no more than that the work may be lost.
  assert.ok(/may have landed work/i.test(C.why(UNPUSHED)) && C.why(UNTOLD) === C.why(UNPUSHED), C.why(UNTOLD));
  assert.ok(/works in a copy/i.test(C.why(COPY)) && /may hold work that is nowhere else/i.test(C.why(COPY)), C.why(COPY));
  assert.ok(!/pull request/i.test(C.why(COPY)), C.why(COPY));
  assert.strictEqual(C.unpushed(COPY), true);
  assert.ok(/mounted/i.test(C.why(MOUNT)), C.why(MOUNT));
  assert.ok(/user of a container/i.test(C.why(STUCK)), C.why(STUCK));
  assert.strictEqual(C.unpushed(RUNNING), false);

  // The plan: one GET of api/clean-plan, the discard only when asked.
  const calls = [];
  const fake = (status, json) => async (url, init) => { calls.push([url, init]); return reply(status, json); };
  let p = await C.plan(fake(200, { decision: "ok", reason: "", bytes: 2048, level: "run" }), "r 1", "run", false);
  assert.strictEqual(calls[0][0], "api/clean-plan?id=r%201&level=run");
  assert.ok(!calls[0][1] || !calls[0][1].method, "the plan is a plain GET");
  assert.deepStrictEqual(plain(p), { kind: "ok", level: "run", bytes: 2048, reason: "", discard: false, unpushed: false });
  p = await C.plan(fake(200, { decision: "ok", reason: "", bytes: 1, level: "clone" }), "r1", "clone", true);
  assert.strictEqual(calls[1][0], "api/clean-plan?id=r1&level=clone&discard_unpushed=true");
  assert.strictEqual(p.discard, true);
  for (const level of ["run", "clone"]) {
    p = await C.plan(fake(200, { decision: "ok", reason: "", bytes: 1536, level, copy: "/w/runs/r1" }), "r1", level, true);
    assert.strictEqual(p.copy, "/w/runs/r1");
    const said = plain(C.words("", p, "r1"));
    assert.strictEqual(said.lead, "Deletes the run's whole copy, with all work in it, 1.5 KiB, and stops the run's containers.");
    assert.strictEqual(said.detail, "/w/runs/r1 goes for good, also what is nowhere else.");
    // Without the discard the engine has found all of it somewhere else.
    const kept = await C.plan(fake(200, { decision: "ok", reason: "", bytes: 1536, level, copy: "/w/runs/r1" }), "r1", level, false);
    assert.strictEqual(plain(C.words("", kept, "r1")).detail, "/w/runs/r1 goes for good. What the run added is somewhere else too.");
    // Commits that go although their changes are in main: said, as text.
    const note = "2 commit(s) of engine/a were squash-merged: their changes are in main, and the commits themselves go";
    const merged = await C.plan(fake(200, { decision: "ok", reason: "", bytes: 1536, level, copy: "/w/runs/r1", notes: [note, "b"] }), "r1", level, false);
    assert.strictEqual(plain(C.words("", merged, "r1")).detail, "/w/runs/r1 goes for good. What the run added is somewhere else too.\n" + note + ".\nb.");
  }
  p = await C.plan(fake(200, { decision: "refused", reason: UNPUSHED, bytes: 0, level: "run" }), "r1", "run", false);
  assert.strictEqual(p.kind, "refused");
  assert.strictEqual(p.unpushed, true);
  // A 404 that is not the dashboard's answer: the server has no such route.
  p = await C.plan(fake(404), "r1", "run", false);
  assert.strictEqual(p.kind, "absent");
  assert.ok(C.words("absent", null, "r1").detail.includes("ygg dashboard serve can, and so can ygg run rm in a shell."));
  // A 404 of the dashboard's (JSON with an error): the run is not there, and the words say so.
  p = await C.plan(fake(404, { error: "no run r1 in the workspace" }), "r1", "run", false);
  assert.strictEqual(p.kind, "error");
  assert.ok(/no run r1/.test(p.reason));
  // An answer for another level than the one asked is no plan of it.
  p = await C.plan(fake(200, { decision: "ok", reason: "", bytes: 1, level: "clone" }), "r1", "run", false);
  assert.strictEqual(p.kind, "error");
  p = await C.plan(async () => { throw new Error("offline"); }, "r1", "run", false);
  assert.strictEqual(p.kind, "error");
  assert.ok(/offline/.test(p.reason));

  // The start: exactly {id, level, discard_unpushed}, as JSON, as the answers are sent.
  calls.length = 0;
  let s = await C.start(fake(202, { run: "r1", level: "run", started: true }), "r1", "run", false);
  assert.strictEqual(s.started, true);
  assert.strictEqual(calls[0][0], "api/clean");
  assert.strictEqual(calls[0][1].method, "POST");
  assert.strictEqual(calls[0][1].headers["Content-Type"], "application/json");
  assert.deepStrictEqual(JSON.parse(calls[0][1].body), { id: "r1", level: "run", discard_unpushed: false });
  s = await C.start(fake(202, {}), "r1", "clone", "yes"); // only true itself discards
  assert.deepStrictEqual(JSON.parse(calls[1][1].body), { id: "r1", level: "clone", discard_unpushed: false });
  s = await C.start(fake(409, { error: RUNNING }), "r1", "run", false);
  assert.strictEqual(s.started, false);
  assert.strictEqual(s.plan.kind, "refused");
  assert.strictEqual(s.plan.reason, RUNNING);
  s = await C.start(fake(500), "r1", "run", false);
  assert.strictEqual(s.started, false);
  assert.strictEqual(s.plan.kind, "error");

  // The probe of the routes: GET api/clean-log with no id walks nothing. The dashboard answers its JSON 404; a server
  // with no delete answers a plain 404; a request that failed tells nothing (null), so the page asks again.
  calls.length = 0;
  assert.strictEqual(await C.routes(fake(404, { error: "name one run, with id" })), true);
  assert.strictEqual(calls[0][0], "api/clean-log");
  assert.ok(!calls[0][1] || !calls[0][1].method, "the probe is a plain GET");
  assert.strictEqual(await C.routes(fake(404)), false);
  assert.strictEqual(await C.routes(async () => { throw new Error("offline"); }), null);
  // The line of the list for a delete that ended badly while its dialog was closed; none for exit 0.
  assert.strictEqual(C.endNote("r1", "--- clean r1\nexit 0\n"), "");
  assert.strictEqual(C.endNote("r1", "--- clean r1\nexit 1\n"), "The delete of run r1 ended with exit 1: open its delete to read why.");
  assert.ok(/start failed: no ygg/.test(C.endNote("r1", "--- clean r1\nstart failed: no ygg\n")));
  // The list's line for a delete whose run left the list, but that did not end with exit 0: the error it printed.
  assert.strictEqual(C.goneNote("r1", "--- clean r1\nremoved run r1 (/w/p)\nexit 0\n"), "");
  assert.strictEqual(C.goneNote("r1", "--- clean r1\nremoved run r1 (/w/p)\n" + HALF), "Run r1 left the list, but its delete ended with exit 1: " +
    "remove /w/p/data: permission denied. /w/p holds folders that ygg may not empty, as a container's user may own them. This removes them: podman unshare rm -rf '/w/p/data'; then run the same command again");
  assert.strictEqual(C.goneNote("r1", "--- clean r1\nended: signal: killed\n"), "Run r1 left the list, but its delete ended with ended: signal: killed.");

  // The log, and whether the clean ended.
  assert.strictEqual(C.ended("--- clean r1 level run workspace w t\nremoving\n"), false);
  assert.strictEqual(C.ended("--- clean r1 level run workspace w t\nremoving\nexit 1\n"), true);
  assert.strictEqual(C.ended("--- clean r1\nended: signal: killed\n"), true);
  assert.strictEqual(C.ended("--- clean r1\nstart failed: no ygg\n"), true);
  calls.length = 0;
  let l = await C.log(fake(200, { log: "--- clean r1\nexit 0\n" }), "r 1");
  assert.strictEqual(calls[0][0], "api/clean-log?id=r%201");
  assert.deepStrictEqual(plain(l), { ok: true, log: "--- clean r1\nexit 0\n", ended: true });
  l = await C.log(fake(404, { error: "no clean" }), "r1");
  assert.strictEqual(l.ok, false);

  // The confirm: hidden with no plan or a refusal; for unpushed work it shows, and stays disabled until the person
  // ticked the box and the plan was read again with that tick.
  const ok = (discard) => ({ kind: "ok", discard, unpushed: false });
  const unp = { kind: "refused", discard: false, unpushed: true };
  const run = { kind: "refused", discard: false, unpushed: false };
  assert.deepStrictEqual(plain(C.offer(null, false, false)), { confirm: "hidden", box: false });
  assert.deepStrictEqual(plain(C.offer(ok(false), false, false)), { confirm: "ready", box: false });
  assert.deepStrictEqual(plain(C.offer(run, false, false)), { confirm: "hidden", box: false });
  assert.deepStrictEqual(plain(C.offer(unp, false, true)), { confirm: "disabled", box: true });
  assert.deepStrictEqual(plain(C.offer(null, true, true)), { confirm: "disabled", box: true }); // reading again
  assert.deepStrictEqual(plain(C.offer(ok(true), true, true)), { confirm: "ready", box: true });
  assert.deepStrictEqual(plain(C.offer(ok(true), false, true)), { confirm: "disabled", box: true }); // unticked since
  assert.deepStrictEqual(plain(C.offer(ok(false), true, true)), { confirm: "disabled", box: true }); // ticked since

  await pageFlows();
  console.log("ok");
})().catch((e) => { console.error(e); process.exit(1); });

// ---- The page: page.js with runs.js and clean.js, the DOM and fetch stubbed.

function boot(over) {
  const made = [];
  class El {
    constructor(tag) {
      this.tagName = tag; this.children = []; this.className = ""; this.dataset = {}; this.attrs = {}; this._hidden = false;
      this._text = ""; this.listeners = {}; this.checked = false; this._disabled = false; this.open = false; this.id = "";
      this.type = ""; this.name = ""; this.value = ""; this.title = "";
      const self = this;
      this.classList = {
        add: (...cs) => { for (const c of cs) if (!self.classes().includes(c)) self.className = (self.className + " " + c).trim(); },
        remove: (...cs) => { self.className = self.classes().filter((c) => !cs.includes(c)).join(" "); },
        contains: (c) => self.classes().includes(c),
      };
      this.content = { firstElementChild: { cloneNode: () => new El("svg") } };
      made.push(this);
    }
    classes() { return this.className.split(" ").filter(Boolean); }
    // As a browser does, an element that has the focus and is hidden or disabled loses it to the body at once.
    get hidden() { return this._hidden; }
    set hidden(v) { this._hidden = !!v; if (v && ctx.document.activeElement === this) ctx.document.activeElement = ctx.document.body; }
    get disabled() { return this._disabled; }
    set disabled(v) { this._disabled = !!v; if (v && ctx.document.activeElement === this) ctx.document.activeElement = ctx.document.body; }
    get textContent() { return this._text + this.children.map((c) => c.textContent).join(""); }
    set textContent(v) { this._text = String(v); this.children = []; }
    set innerHTML(v) { throw new Error("the page wrote markup: " + v); }
    get innerHTML() { throw new Error("the page read markup"); }
    append(...kids) { for (const k of kids) { k.parent = this; this.children.push(k); } }
    replaceChildren(...kids) { this.children = []; this._text = ""; this.append(...kids); }
    setAttribute(k, v) { this.attrs[k] = String(v); }
    getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; }
    removeAttribute(k) { delete this.attrs[k]; }
    addEventListener(t, f) { (this.listeners[t] = this.listeners[t] || []).push(f); }
    fire(t) { (this.listeners[t] || []).forEach((f) => f({ target: this, key: "", preventDefault() {} })); }
    click() { if (!this.disabled) this.fire("click"); }
    focus() { ctx.document.activeElement = this; }
    showModal() { this.open = true; }
    close() { if (this.open) { this.open = false; this.fire("close"); } }
    contains(el) { return el === this || this.children.some((c) => c.contains(el)); }
    closest() { return null; }
    all() { return this.children.flatMap((c) => [c, ...c.all()]); }
    has(el, sel) { const [tag, cls] = sel.split("."); return (!tag || el.tagName === tag) && (!cls || el.classes().includes(cls)); }
    querySelectorAll(sel) { return this.all().filter((e) => this.has(e, sel)); }
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
  }
  const els = {};
  const byId = (id) => els[id] || made.find((e) => e.id === id) || (els[id] = new El("div"));
  const timeouts = [];
  const calls = [];
  const state = {
    runs: [{ id: "r1", state: "done", graph: "g", updated: "" }, { id: "r2", state: "done", graph: "g", updated: "" }],
    plan: async () => reply(200, { decision: "ok", reason: "", bytes: 1536, level: "run" }),
    clean: async () => reply(202, { run: "r1", level: "run", started: true }),
    log: async () => reply(200, { log: "--- clean r1 level run workspace w t\nremoving\n" }),
    probe: async () => reply(404, { error: "name one run, with id" }),
    ...(over || {}),
  };
  const fetch = async (url, init) => {
    calls.push({ url, init });
    if (url === "api/runs") return reply(200, { runs: state.runs });
    if (url.startsWith("api/clean-plan?")) return state.plan(url);
    if (url === "api/clean") return state.clean(init);
    if (url.startsWith("api/clean-log?")) return state.log(url);
    if (url === "api/clean-log") return state.probe(url);
    return reply(404);
  };
  const body = new El("body");
  const ctx = {
    console, Date, Number, String, Array, Promise, Object, JSON, RegExp, Error, encodeURIComponent, decodeURIComponent,
    document: { getElementById: byId, createElement: (t) => new El(t), createTextNode: (t) => { const n = new El("#text"); n._text = String(t); return n; },
      createElementNS: (ns, t) => new El(t), activeElement: null, hidden: false, title: "", body, addEventListener() {}, querySelectorAll: () => [] },
    location: { hash: "", pathname: "/g/k/w/runs/", search: "" }, history: { replaceState() {} },
    localStorage: { getItem: () => null, setItem() {} }, CSS: { escape: (s) => s }, addEventListener() {},
    setInterval: () => 1, clearInterval() {}, setTimeout: (f) => { timeouts.push(f); return timeouts.length; }, clearTimeout() {},
    fetch,
    YggMotion: { on: () => false, locked: () => false, watch() {}, choose() {} },
    YggMode: { saved: () => "system", choose() {} },
    YggDetail: { ring: () => new El("span"), open: async () => true, refresh: async () => true },
  };
  ctx.window = ctx;
  vm.createContext(ctx);
  vm.runInContext(runsJS + "\nthis.YggRuns = YggRuns;", ctx);
  vm.runInContext(cleanJS + "\nthis.YggClean = YggClean;", ctx);
  vm.runInContext(pageJS, ctx);
  const page = {
    ctx, calls, state, byId, made,
    plans: () => calls.filter((c) => c.url.startsWith("api/clean-plan?")),
    posts: () => calls.filter((c) => c.url === "api/clean"),
    logs: () => calls.filter((c) => c.url.startsWith("api/clean-log?")),
    probes: () => calls.filter((c) => c.url === "api/clean-log"),
    note: () => byId("runs-note"),
    readAgain: () => byId("clean-again"),
    rows: () => byId("run-groups").querySelectorAll("button.run"),
    dels: () => byId("run-groups").querySelectorAll("button.del"),
    row: (id) => page.rows().find((b) => b.dataset.run === id),
    dialog: () => byId("clean-dialog"),
    radio: (level) => made.find((e) => e.name === "clean-level" && e.value === level),
    choose: (level) => { const r = page.radio(level); r.checked = true; r.fire("change"); },
    box: () => byId("clean-discard"),
    tick: (on) => { const b = page.box(); b.checked = on; b.fire("change"); },
    confirm: () => byId("clean-confirm"),
    lead: () => byId("clean-plan").textContent,
    detail: () => byId("clean-detail").textContent,
    log: () => byId("clean-log"),
    // the timers that are due: the list's own and the clean's watch
    later: async () => { const due = timeouts.splice(0); for (const f of due) await f(); await settle(); },
    pick: async (id) => { page.row(id).click(); await settle(); },
    openDelete: async (id) => { await page.pick(id); const d = page.dels(); assert.strictEqual(d.length, 1, "one delete, on the picked row"); d[0].click(); await settle(); },
  };
  return page;
}

async function pageFlows() {
  // (a) and (c): the delete asks for the level, reads the plan then and only then, shows the size, and the confirm POSTs
  // exactly the three fields.
  let page = boot();
  await settle();
  assert.strictEqual(page.rows().length, 2, "two rows");
  assert.strictEqual(page.dels().length, 0, "no delete before a run is picked");
  await page.pick("r1");
  assert.strictEqual(page.dels().length, 1, "the picked row has a delete");
  assert.strictEqual(page.dels()[0].dataset.del, "r1");
  assert.ok(/r1/.test(page.dels()[0].getAttribute("aria-label")), "the delete names its run");
  assert.strictEqual(page.plans().length, 0, "no plan is read before the delete is pressed");
  page.dels()[0].click();
  await settle();
  assert.strictEqual(page.dialog().open, true, "the delete opens a dialog");
  assert.ok(/r1/.test(byId(page, "clean-title").textContent), "the dialog names the run");
  assert.strictEqual(page.plans().length, 0, "the plan waits for the level");
  assert.ok(["forget", "run", "clone"].every((l) => page.radio(l) && !page.radio(l).checked), "three levels, none chosen for the person");
  assert.ok(/choose/i.test(page.lead()), page.lead());
  assert.strictEqual(page.confirm().hidden, true, "no confirm before a plan");
  page.choose("run");
  await settle();
  assert.deepStrictEqual(page.plans().map((c) => c.url), ["api/clean-plan?id=r1&level=run"], "one plan, of the run picked, at the level chosen");
  assert.ok(/1\.5 KiB/.test(page.lead()), "the size: " + page.lead());
  assert.ok(/folder/.test(page.lead()), "the level's words: " + page.lead());
  assert.strictEqual(page.confirm().hidden, false, "a confirm");
  assert.strictEqual(page.confirm().disabled, false, "the confirm can be pressed");
  assert.strictEqual(page.box().checked, false);
  page.confirm().focus();
  page.confirm().click();
  await settle();
  assert.strictEqual(page.posts().length, 1, "one POST");
  const post = page.posts()[0].init;
  assert.strictEqual(post.method, "POST");
  assert.strictEqual(post.headers["Content-Type"], "application/json");
  assert.deepStrictEqual(Object.keys(JSON.parse(post.body)).sort(), ["discard_unpushed", "id", "level"]);
  assert.deepStrictEqual(JSON.parse(post.body), { id: "r1", level: "run", discard_unpushed: false });
  assert.ok(/deleting/i.test(page.lead()), "it says it deletes: " + page.lead());
  assert.strictEqual(page.confirm().hidden, true, "no second confirm while it deletes");
  assert.strictEqual(page.ctx.document.activeElement, byId(page, "clean-cancel"), "the focus leaves the hidden confirm for Close");
  assert.ok(/close/i.test(byId(page, "clean-cancel").textContent), byId(page, "clean-cancel").textContent);
  assert.deepStrictEqual(["forget", "run", "clone"].map((l) => page.radio(l).parent.hidden), [true, false, true], "only the chosen level stays on view");

  // Closed and opened again while it deletes: it says so, at its level, with no confirm.
  page.dialog().close();
  page.dels()[0].click();
  await settle();
  assert.ok(/deleting/i.test(page.lead()), page.lead());
  assert.deepStrictEqual(["forget", "run", "clone"].map((l) => page.radio(l).parent.hidden), [true, false, true], "the level it deletes at");
  assert.strictEqual(page.confirm().hidden, true);
  assert.strictEqual(page.plans().length, 1, "no plan is read for a run that is being deleted");
  // (e): the row goes when the next list no longer holds the run.
  assert.ok(page.row("r1"), "the row stays while the list holds the run");
  page.state.runs = [{ id: "r2", state: "done", graph: "g", updated: "" }];
  await page.later();
  assert.strictEqual(page.row("r1"), undefined, "the row is gone");
  assert.ok(page.row("r2"), "the other row stays");
  assert.ok(/deleted/i.test(page.lead()), "the dialog says it is done: " + page.lead());
  page.dialog().close();
  assert.strictEqual(page.ctx.document.activeElement, page.row("r2"), "closed, the focus goes to a row of the list, the run's being gone");

  // (f): a clean that ends while the run is still listed: its log, as text.
  page = boot();
  await settle();
  await page.openDelete("r1");
  page.state.plan = async () => reply(200, { decision: "ok", reason: "", bytes: 10, level: "clone" });
  page.choose("clone");
  await settle();
  page.confirm().click();
  await settle();
  assert.strictEqual(page.log().hidden, true, "no log while it runs");
  await page.later(); // the log has no end yet
  assert.ok(page.row("r1"));
  assert.ok(/deleting/i.test(page.lead()), page.lead());
  const LOG = "--- clean r1 level clone workspace w t\n<b>removing</b>\nexit 1\n";
  page.state.log = async () => reply(200, { log: LOG });
  const before = page.logs().length;
  await page.later();
  assert.ok(page.logs().length > before, "the log is read");
  assert.ok(page.row("r1"), "the run is still listed");
  assert.strictEqual(page.log().hidden, false, "the log shows");
  assert.strictEqual(page.log().textContent, LOG, "the log, as text");
  assert.ok(/still listed/i.test(page.lead()), page.lead());
  const n = page.logs().length;
  await page.later();
  assert.strictEqual(page.logs().length, n, "the watch stops once the clean ended");
  // Opened again, the dialog asks for a level anew, and keeps the log of the delete that ended under it.
  page.dialog().close();
  page.dels()[0].click();
  await settle();
  assert.ok(/choose/i.test(page.lead()), page.lead());
  assert.strictEqual(page.log().textContent, LOG);
  assert.ok(/last delete/i.test(page.detail()), page.detail());
  assert.strictEqual(page.confirm().hidden, true);

  // (b): a refusal in words, with no confirm and no box.
  for (const [reason, word] of [[RUNNING, /running/i], [CONFIG, /config/i], [MARKER, /not marked disposable/i], [SHARED, /another run/i]]) {
    page = boot();
    await settle();
    await page.openDelete("r1");
    page.state.plan = async () => reply(200, { decision: "refused", reason, bytes: 0, level: "clone" });
    page.choose("clone");
    await settle();
    assert.ok(word.test(page.lead()), "the refusal in words: " + page.lead());
    assert.ok(page.detail().includes(reason), "and the server's reason");
    assert.strictEqual(page.confirm().hidden, true, "no confirm on a refusal");
    assert.strictEqual(byId(page, "clean-discard-wrap").hidden, true, "no box");
    page.confirm().click();
    await settle();
    assert.strictEqual(page.posts().length, 0, "nothing is sent");
  }

  // (d): unpushed work: the box, never ticked for the person; the confirm stays disabled until the plan was read
  // again with the tick; discard_unpushed true is sent only then.
  page = boot();
  await settle();
  await page.openDelete("r1");
  const pending = [];
  page.state.plan = (url) => new Promise((resolve) => pending.push({ url, resolve }));
  page.choose("run");
  await settle();
  pending.shift().resolve(reply(200, { decision: "refused", reason: UNPUSHED, bytes: 0, level: "run" }));
  await settle();
  assert.ok(/no pull request/i.test(page.lead()), page.lead());
  assert.strictEqual(byId(page, "clean-discard-wrap").hidden, false, "the box is offered");
  assert.strictEqual(page.box().checked, false, "and not ticked");
  assert.strictEqual(page.confirm().hidden, false);
  assert.strictEqual(page.confirm().disabled, true, "the confirm is disabled");
  page.confirm().click();
  await settle();
  assert.strictEqual(page.posts().length, 0);
  page.tick(true);
  await settle();
  assert.strictEqual(pending.length, 1, "the plan is read again");
  assert.ok(pending[0].url.endsWith("&discard_unpushed=true"), pending[0].url);
  assert.strictEqual(page.confirm().disabled, true, "still disabled while the plan is read");
  // the person unticks before that answer comes: the late answer counts for nothing
  page.tick(false);
  await settle();
  assert.strictEqual(pending.length, 2);
  assert.ok(!pending[1].url.includes("discard_unpushed"), pending[1].url);
  pending.shift().resolve(reply(200, { decision: "ok", reason: "", bytes: 4096, level: "run" }));
  await settle();
  assert.strictEqual(page.confirm().disabled, true, "an old answer does not enable the confirm");
  assert.ok(!/4\.0 KiB/.test(page.lead()), "an old answer is not drawn: " + page.lead());
  pending.shift().resolve(reply(200, { decision: "refused", reason: UNPUSHED, bytes: 0, level: "run" }));
  await settle();
  assert.strictEqual(page.confirm().disabled, true);
  page.tick(true);
  await settle();
  pending.shift().resolve(reply(200, { decision: "ok", reason: "", bytes: 4096, level: "run" }));
  await settle();
  assert.ok(/4\.0 KiB/.test(page.lead()), page.lead());
  assert.ok(/no pull request/i.test(page.detail()), "it says the work goes: " + page.detail());
  assert.strictEqual(page.confirm().disabled, false, "ticked and read again: the confirm");
  page.confirm().click();
  await settle();
  assert.deepStrictEqual(JSON.parse(page.posts()[0].init.body), { id: "r1", level: "run", discard_unpushed: true });
  // Another level unticks the box: the tick is for one plan.
  page = boot();
  await settle();
  await page.openDelete("r1");
  page.state.plan = async () => reply(200, { decision: "refused", reason: UNPUSHED, bytes: 0, level: "run" });
  page.choose("run");
  await settle();
  page.state.plan = async () => reply(200, { decision: "ok", reason: "", bytes: 1, level: "run" });
  page.tick(true);
  await settle();
  assert.strictEqual(page.confirm().disabled, false);
  page.state.plan = async () => reply(200, { decision: "ok", reason: "", bytes: 1, level: "forget" });
  page.choose("forget");
  await settle();
  assert.strictEqual(page.box().checked, false, "a new level unticks the box");
  assert.ok(!page.plans().at(-1).url.includes("discard_unpushed"), page.plans().at(-1).url);
  page.confirm().click();
  await settle();
  assert.deepStrictEqual(JSON.parse(page.posts()[0].init.body), { id: "r1", level: "forget", discard_unpushed: false });

  // A refusal of the POST itself (409): its words, and no confirm.
  page = boot();
  await settle();
  await page.openDelete("r1");
  page.choose("run");
  await settle();
  page.state.clean = async () => reply(409, { error: RUNNING });
  page.confirm().click();
  await settle();
  assert.ok(/running/i.test(page.lead()), page.lead());
  assert.strictEqual(page.confirm().hidden, true);

  // (g): a server with no plan route (the graph editor's: a plain 404) hides the delete.
  page = boot();
  await settle();
  await page.openDelete("r1");
  page.state.plan = async () => reply(404);
  page.choose("run");
  await settle();
  assert.strictEqual(page.confirm().hidden, true);
  assert.ok(/cannot delete/i.test(page.lead()), page.lead());
  page.dialog().close();
  await page.later();
  assert.strictEqual(page.dels().length, 0, "no delete any more");
  await page.pick("r2");
  assert.strictEqual(page.dels().length, 0, "on no row");
  // The dashboard's own 404 (a run that left the index): its words, and the delete stays.
  page = boot();
  await settle();
  await page.openDelete("r1");
  page.state.plan = async () => reply(404, { error: "no run r1 in the workspace" });
  page.choose("run");
  await settle();
  assert.ok(/no run r1/.test(page.detail()), page.detail());
  assert.strictEqual(page.confirm().hidden, true);
  page.dialog().close();
  await page.later();
  assert.strictEqual(page.dels().length, 1, "the delete stays");

  // I1: one probe per load says whether the server has the delete's routes; the trash shows only once it said so.
  page = boot({ probe: async () => reply(404) });
  await settle();
  await page.pick("r1");
  assert.strictEqual(page.dels().length, 0, "a plain 404 on the probe: no delete, before any press");
  await page.later();
  await page.pick("r2");
  assert.strictEqual(page.dels().length, 0);
  assert.strictEqual(page.probes().length, 1, "the probe is asked once");
  assert.strictEqual(page.plans().length, 0, "and no plan is read");
  let probeAnswer = new Promise(() => {});
  page = boot({ probe: () => probeAnswer });
  await settle();
  await page.pick("r1");
  assert.strictEqual(page.dels().length, 0, "no delete until the probe answered");
  page.state.probe = async () => { throw new Error("offline"); };
  page = boot({ probe: async () => { throw new Error("offline"); } });
  await settle();
  await page.pick("r1");
  assert.strictEqual(page.dels().length, 0, "a probe that failed shows no delete");
  page.state.probe = async () => reply(404, { error: "name one run, with id" });
  await page.later();
  assert.strictEqual(page.probes().length, 2, "a probe that failed is asked again with the next list");
  assert.strictEqual(page.dels().length, 1, "and the delete shows once it answered");
  await page.later();
  assert.strictEqual(page.probes().length, 2, "never again once it answered");

  // M2: a delete that ends badly while its dialog is closed puts one line in the list's note, cleared when its delete
  // is opened.
  page = boot();
  await settle();
  await page.openDelete("r1");
  page.choose("run");
  await settle();
  page.confirm().click();
  await settle();
  page.dialog().close();
  page.state.log = async () => reply(200, { log: "--- clean r1 level run workspace w t\nexit 3\n" });
  await page.later();
  assert.strictEqual(page.note().hidden, false, "the note shows");
  assert.strictEqual(page.note().textContent, "The delete of run r1 ended with exit 3: open its delete to read why.");
  await page.later();
  assert.strictEqual(page.note().textContent, "The delete of run r1 ended with exit 3: open its delete to read why.", "a list read keeps it");
  page.dels()[0].click();
  await settle();
  assert.strictEqual(page.note().hidden, true, "opening its delete clears it");
  assert.strictEqual(page.log().textContent, "--- clean r1 level run workspace w t\nexit 3\n");
  // ... and the run leaving the list clears it too; an exit 0 with the run still listed puts none.
  page = boot();
  await settle();
  await page.openDelete("r1");
  page.choose("run");
  await settle();
  page.confirm().click();
  await settle();
  page.dialog().close();
  page.state.log = async () => reply(200, { log: "--- clean r1\nexit 1\n" });
  await page.later();
  assert.ok(/exit 1/.test(page.note().textContent));
  page.state.runs = [{ id: "r2", state: "done", graph: "g", updated: "" }];
  await page.later();
  assert.strictEqual(page.note().hidden, true, "the run is gone: the note goes");
  page = boot();
  await settle();
  await page.openDelete("r1");
  page.choose("run");
  await settle();
  page.confirm().click();
  await settle();
  page.dialog().close();
  page.state.log = async () => reply(200, { log: "--- clean r1\nexit 0\n" });
  await page.later();
  assert.strictEqual(page.note().hidden, true, "exit 0: no note");

  // RC-T07 M3: the run leaves the list before its delete has ended (a clone still being removed): the watch reads the
  // log until it ends, and a delete that did not end with exit 0 leaves a note in the list, with what it printed.
  page = boot();
  await settle();
  await page.openDelete("r1");
  page.choose("run");
  await settle();
  page.confirm().click();
  await settle();
  page.dialog().close();
  page.state.runs = [{ id: "r2", state: "done", graph: "g", updated: "" }];
  await page.later(); // the log has no end yet
  assert.strictEqual(page.row("r1"), undefined, "the row is gone");
  assert.strictEqual(page.note().hidden, true, "no note while the delete runs");
  page.state.log = async () => reply(200, { log: "--- clean r1 level clone workspace w t\nremoved run r1 (/w/p)\n" + HALF });
  let logsBefore = page.logs().length;
  await page.later();
  assert.ok(page.logs().length > logsBefore, "the log is read after the run left the list");
  assert.strictEqual(page.note().hidden, false, "a note");
  assert.ok(/r1 left the list, but its delete ended with exit 1/.test(page.note().textContent), page.note().textContent);
  assert.ok(/podman unshare rm -rf/.test(page.note().textContent), "the way out it printed: " + page.note().textContent);
  logsBefore = page.logs().length;
  await page.later();
  assert.strictEqual(page.logs().length, logsBefore, "the watch stops once the delete ended");
  assert.ok(/podman unshare/.test(page.note().textContent), "a list read keeps the note: the run is gone, the files are not");
  // ... with exit 0, no note.
  page = boot();
  await settle();
  await page.openDelete("r1");
  page.choose("run");
  await settle();
  page.confirm().click();
  await settle();
  page.dialog().close();
  page.state.runs = [{ id: "r2", state: "done", graph: "g", updated: "" }];
  page.state.log = async () => reply(200, { log: "--- clean r1 level run workspace w t\nremoved run r1 (/w/p)\nexit 0\n" });
  await page.later();
  assert.strictEqual(page.note().hidden, true, "exit 0: no note");
  logsBefore = page.logs().length;
  await page.later();
  assert.strictEqual(page.logs().length, logsBefore, "nothing more is read");
  // ... and the dialog, open on it, shows what it printed.
  page = boot();
  await settle();
  await page.openDelete("r1");
  page.choose("run");
  await settle();
  page.confirm().click();
  await settle();
  page.state.runs = [{ id: "r2", state: "done", graph: "g", updated: "" }];
  await page.later();
  assert.ok(/deleted/i.test(page.lead()), page.lead());
  page.state.log = async () => reply(200, { log: "--- clean r1\n" + HALF });
  await page.later();
  assert.ok(/left the list/i.test(page.lead()), "the dialog says it did not end well: " + page.lead());
  assert.strictEqual(page.log().hidden, false, "the log shows");
  assert.strictEqual(page.log().textContent, "--- clean r1\n" + HALF);

  // M3: the dialog closed and opened again while the POST is on its way: the late answer draws nothing over the new
  // question, and the delete it started is still followed.
  page = boot();
  await settle();
  await page.openDelete("r1");
  page.choose("run");
  await settle();
  let posted;
  page.state.clean = () => new Promise((resolve) => { posted = resolve; });
  page.confirm().click();
  await settle();
  page.dialog().close();
  page.dels()[0].click();
  await settle();
  assert.ok(/choose/i.test(page.lead()), page.lead());
  posted(reply(202, {}));
  await settle();
  assert.ok(/choose/i.test(page.lead()), "the late 202 draws nothing: " + page.lead());
  page.state.runs = [{ id: "r2", state: "done", graph: "g", updated: "" }];
  await page.later();
  assert.strictEqual(page.row("r1"), undefined, "the delete it started is followed");
  // ... and a late refusal does not take the place of the new plan.
  page = boot();
  await settle();
  await page.openDelete("r1");
  page.choose("run");
  await settle();
  page.state.clean = () => new Promise((resolve) => { posted = resolve; });
  page.confirm().click();
  await settle();
  page.dialog().close();
  page.dels()[0].click();
  await settle();
  page.state.plan = async () => reply(200, { decision: "ok", reason: "", bytes: 0, level: "forget" });
  page.choose("forget");
  await settle();
  posted(reply(409, { error: RUNNING }));
  await settle();
  assert.ok(/forgets/i.test(page.lead()), "the late 409 draws nothing: " + page.lead());
  assert.strictEqual(page.confirm().disabled, false);

  // M4: a second press while the first is on its way sends nothing.
  page = boot();
  await settle();
  await page.openDelete("r1");
  page.choose("run");
  await settle();
  page.state.clean = () => new Promise(() => {});
  page.confirm().click();
  page.confirm().click();
  await settle();
  page.confirm().click();
  await settle();
  assert.strictEqual(page.posts().length, 1, "one POST for two presses");
  // The box says what a tick lets go: of a run in a copy, all that is nowhere else. It says so while the plan is read again
  // too, and for the next run it is as before.
  page = boot();
  await settle();
  await page.openDelete("r1");
  const boxWords = () => byId(page, "clean-discard-wrap").textContent;
  page.state.plan = async () => reply(200, { decision: "refused", reason: COPY, bytes: 0, level: "run" });
  page.choose("run");
  await settle();
  assert.strictEqual(byId(page, "clean-discard-wrap").hidden, false);
  assert.strictEqual(boxWords(), "Discard work that is nowhere else");
  const ticked = [];
  page.state.plan = () => new Promise((resolve) => ticked.push(resolve));
  page.tick(true);
  await settle();
  assert.strictEqual(boxWords(), "Discard work that is nowhere else", "while the plan is read");
  ticked.shift()(reply(200, { decision: "ok", reason: "", bytes: 4096, level: "run", copy: "/w/runs/r1" }));
  await settle();
  assert.strictEqual(boxWords(), "Discard work that is nowhere else", "and once it is read");
  page.dialog().close();
  await page.openDelete("r2");
  page.state.plan = async () => reply(200, { decision: "refused", reason: UNPUSHED, bytes: 0, level: "run" });
  page.choose("run");
  await settle();
  assert.strictEqual(boxWords(), "Discard work no pull request holds", "a run in place");

  // M4: a new level forgets the unpushed refusal of the old one: no box, no confirm while its plan is read.
  page = boot();
  await settle();
  await page.openDelete("r1");
  page.state.plan = async () => reply(200, { decision: "refused", reason: UNPUSHED, bytes: 0, level: "run" });
  page.choose("run");
  await settle();
  assert.strictEqual(byId(page, "clean-discard-wrap").hidden, false);
  page.state.plan = () => new Promise(() => {});
  page.choose("forget");
  await settle();
  assert.strictEqual(byId(page, "clean-discard-wrap").hidden, true, "the box was for the other level");
  assert.strictEqual(page.confirm().hidden, true, "no confirm while the plan of the new level is read");

  // M6: a POST that failed (not a refusal) offers to read the plan again, at the same level, and the delete can be
  // confirmed then.
  page = boot();
  await settle();
  await page.openDelete("r1");
  page.choose("run");
  await settle();
  assert.strictEqual(page.readAgain().hidden, true, "no Read again with a plan");
  page.state.clean = async () => reply(500, { error: "disk full" });
  page.confirm().click();
  await settle();
  assert.ok(/not started/i.test(page.lead()), page.lead());
  assert.ok(/disk full/.test(page.detail()), page.detail());
  assert.strictEqual(page.confirm().hidden, true);
  assert.strictEqual(page.readAgain().hidden, false, "Read again is offered");
  const plansBefore = page.plans().length;
  page.state.clean = async () => reply(202, {});
  page.readAgain().click();
  await settle();
  assert.strictEqual(page.plans().length, plansBefore + 1, "the plan is read again");
  assert.ok(page.plans().at(-1).url.endsWith("level=run"), page.plans().at(-1).url);
  assert.strictEqual(page.readAgain().hidden, true);
  page.confirm().click();
  await settle();
  assert.strictEqual(page.posts().length, 2, "the second try is sent");
  // A plan that could not be read offers it too.
  page = boot();
  await settle();
  await page.openDelete("r1");
  page.state.plan = async () => reply(500, { error: "boom" });
  page.choose("clone");
  await settle();
  assert.strictEqual(page.readAgain().hidden, false);
}

function byId(page, id) { return page.byId(id); }
