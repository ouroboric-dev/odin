// Cases of the rules of the run list (runpage/runs.js). Run: node runs.test.js <path to runs.js>
const assert = require("assert"), fs = require("fs"), vm = require("vm");
const ctx = { console };
vm.createContext(ctx);
vm.runInContext(fs.readFileSync(process.argv[2], "utf8") + "\nthis.YggRuns = YggRuns;", ctx);
const R = ctx.YggRuns;
// Values made in the context have its own Array and Object: compare them as plain data.
const plain = (v) => JSON.parse(JSON.stringify(v));
const deep = (a, b) => assert.deepStrictEqual(plain(a), b);
const NOW = Date.parse("2026-12-18T12:00:00Z");
const ago = (ms) => new Date(NOW - ms).toISOString();
const e = (id, state, extra) => Object.assign({ id, graph: "software", graph_version: "1", status: "x", state, live: false, updated: ago(60000) }, extra);

// Group of a run, by the state of its entry.
assert.strictEqual(R.groupOf(e("a", "stopped")), "need");
assert.strictEqual(R.groupOf(e("a", "failed")), "failed");
assert.strictEqual(R.groupOf(e("a", "interrupted")), "failed");
assert.strictEqual(R.groupOf(e("a", "unknown")), "failed");
assert.strictEqual(R.groupOf({ id: "a", error: "cannot read" }), "failed");
assert.strictEqual(R.groupOf(e("a", "running")), "running");
assert.strictEqual(R.groupOf(e("a", "paused")), "paused");
assert.strictEqual(R.groupOf(e("a", "done")), "done");

// Five groups, in this order, each sorted by the run's id, not by when it changed (a run that wrote must not jump
// above one that did not); Done starts folded and the others open.
const runs = [e("r1", "running"), e("s2", "stopped"), e("d2", "done"), e("f1", "failed"), e("s1", "stopped"), e("d1", "done"), e("p1", "paused")];
const g = R.group(runs);
deep(g.map((x) => x.key), ["need", "failed", "running", "paused", "done"]);
deep(g.map((x) => x.title), ["Needs you", "Failed", "Running", "Paused", "Done"]);
deep(g.map((x) => x.runs.map((r) => r.id)), [["s1", "s2"], ["f1"], ["r1"], ["p1"], ["d1", "d2"]]);
deep(g.map((x) => x.open), [true, true, true, true, false]);
// The order is by id whatever the server gave and whatever `updated` says; ids compare as text.
deep(R.group([e("b", "running", { updated: ago(1000) }), e("a", "running", { updated: ago(90000) }), e("c", "running", { updated: ago(500) })])[2].runs.map((r) => r.id), ["a", "b", "c"]);
deep(R.group([e("20261218-100002-bbbbbb", "running"), e("20261218-100001-aaaaaa", "running"), e("20261211-020655-265c40", "running")])[2].runs.map((r) => r.id),
  ["20261211-020655-265c40", "20261218-100001-aaaaaa", "20261218-100002-bbbbbb"]);
// A folder with an error has no state, so it is with the failed, and sorts there too.
deep(R.group([e("z", "failed"), { id: "m", error: "x" }, e("a", "failed")])[1].runs.map((r) => r.id), ["a", "m", "z"]);
// An empty list still has the four groups, with no runs.
deep(R.group([]).map((x) => x.runs.length), [0, 0, 0, 0, 0]);

// The bar's counts: only what needs a person, nothing for zero.
assert.strictEqual(R.counts(g), "2 need you · 1 failed");
assert.strictEqual(R.counts(R.group([e("s", "stopped")])), "1 needs you");
assert.strictEqual(R.counts(R.group([e("f", "failed")])), "1 failed");
assert.strictEqual(R.counts(R.group([e("d", "done"), e("r", "running")])), "Nothing needs you");
assert.strictEqual(R.counts(R.group([])), "No runs");

// The tab: "Ouroboric", with the counts in front when something needs attention.
assert.strictEqual(R.title(g), "Failed 1 · Needs you 2 · Ouroboric");
assert.strictEqual(R.title(R.group([e("s", "stopped")])), "Needs you 1 · Ouroboric");
assert.strictEqual(R.title(R.group([e("d", "done")])), "Ouroboric");

// The words of a row: the state and how long ago the run last changed.
assert.strictEqual(R.words(e("a", "stopped", { updated: ago(12 * 60000) }), NOW), "waiting for you · 12m ago");
assert.strictEqual(R.words(e("a", "running", { updated: ago(8000) }), NOW), "running · 8 s ago");
assert.strictEqual(R.words(e("a", "failed", { updated: ago(3 * 3600000 + 5 * 60000) }), NOW), "failed · 3h 5m ago");
assert.strictEqual(R.words(e("a", "done", { updated: ago(2 * 86400000) }), NOW), "done · 2d 0h ago");
// A done run whose work is not delivered needs the person, and its row names the command. Its ring is closed: the run is done.
{
  const owed = e("a", "done", { undelivered: "ygg run resume a" });
  assert.strictEqual(R.groupOf(owed), "need");
  assert.strictEqual(R.words(owed, NOW), "done, not delivered: ygg run resume a · 1m ago");
  deep(R.mark(owed), { color: "accent", closed: true });
  assert.strictEqual(R.dot([owed], null), "waiting");
  assert.strictEqual(R.counts(R.group([owed])), "1 needs you");
  assert.notStrictEqual(R.watchKey(owed), R.watchKey(e("a", "done")));
}
assert.strictEqual(R.words(e("a", "paused"), NOW), "paused · 1m ago");
assert.strictEqual(R.words(e("a", "done", { updated: undefined }), NOW), "done");
assert.strictEqual(R.words({ id: "a", error: "cannot read" }, NOW), "cannot read");
// A date from the server has nanoseconds; the browser reads milliseconds.
assert.strictEqual(R.words(e("a", "running", { updated: "2026-12-18T11:59:30.123456789Z" }), NOW), "running · 29 s ago");

// The mark: the serpent ring in the state's colour token, closed when done.
deep(R.mark(e("a", "stopped")), { color: "accent", closed: false });
deep(R.mark(e("a", "failed")), { color: "crit", closed: false });
deep(R.mark(e("a", "running")), { color: "text", closed: false });
deep(R.mark(e("a", "paused")), { color: "muted", closed: false });
deep(R.mark(e("a", "done")), { color: "ok", closed: true });
deep(R.mark({ id: "a", error: "x" }), { color: "crit", closed: false });

// ---- The time since a run's last update counts on the page's clock, and starts again at 0 when a new update comes.
{
  const t0 = ago(60000), t1 = ago(1500);
  let r = R.since({}, [e("a", "running", { updated: t0 }), { id: "z", error: "x" }], NOW);
  deep(r, { a: { updated: t0, from: NOW - 60000 } });            // first sight: from the server's time
  assert.strictEqual(R.words(e("a", "running", { updated: t0 }), NOW + 5000, r.a.from), "running · 1m ago");
  r = R.since(r, [e("a", "running", { updated: t0 })], NOW + 9000);
  deep(r, { a: { updated: t0, from: NOW - 60000 } });            // no new update: it keeps counting
  const LATER = NOW + 12000;
  r = R.since(r, [e("a", "running", { updated: t1 })], LATER);
  deep(r, { a: { updated: t1, from: LATER } });                  // a new update: the clock is 0
  assert.strictEqual(R.words(e("a", "running", { updated: t1 }), LATER, r.a.from), "running · 0 s ago");
  assert.strictEqual(R.words(e("a", "running", { updated: t1 }), LATER + 7000, r.a.from), "running · 7 s ago");
  deep(R.since(r, [], LATER), {});                               // a run gone is forgotten
  // words without a clock still reads the server's time, as before.
  assert.strictEqual(R.words(e("a", "running", { updated: ago(8000) }), NOW), "running · 8 s ago");
}

// ---- The panel of the picked run is read again only when the list says its run changed: updated, state or live.
{
  const a = e("a", "running", { updated: ago(5000), live: true }), b = e("b", "stopped", { updated: ago(9000) });
  const key = R.watchKey(a);
  assert.notStrictEqual(key, R.watchKey(e("a", "running", { updated: ago(1000), live: true })));   // a new update
  assert.notStrictEqual(key, R.watchKey(e("a", "interrupted", { updated: ago(5000), live: true }))); // the state moved, no write
  assert.notStrictEqual(key, R.watchKey(e("a", "running", { updated: ago(5000), live: false })));    // the lock went
  assert.strictEqual(key, R.watchKey(e("a", "running", { updated: ago(5000), live: true })));         // the same
  assert.strictEqual(R.watchKey({ id: "z", error: "x" }), "error:x");
  // Nothing picked, or the picked run is not in the list: nothing to read.
  assert.strictEqual(R.needsRead("", [a, b], ""), null);
  assert.strictEqual(R.needsRead("", [a, b], "gone"), null);
  // Never read: read. Read with this key: no. Another run's change: no, only the picked run counts.
  assert.strictEqual(R.needsRead("", [a, b], "a"), key);
  assert.strictEqual(R.needsRead(key, [a, b], "a"), null);
  assert.strictEqual(R.needsRead(key, [a, e("b", "failed")], "a"), null);
  // A change of the picked run gives the new key to read for; a read that failed leaves the old key, so it asks again.
  const moved = e("a", "running", { updated: ago(100), live: true });
  assert.strictEqual(R.needsRead(key, [moved, b], "a"), R.watchKey(moved));
  assert.strictEqual(R.needsRead(key, [moved, b], "a"), R.watchKey(moved));
}

// ---- Slice 4: the turn of a ring, and the dot of the tab.
// A ring turns when its own run, still running, has a new updated since the last list. A run seen for the first time does not.
{
  const t0 = ago(9000), t1 = ago(3000);
  let r = R.turned({}, [e("a", "running", { updated: t0 }), e("b", "running", { updated: t0 })]);
  deep(r.ids, []);                       // the first list: nothing turns
  deep(r.seen, { a: t0, b: t0 });
  r = R.turned(r.seen, [e("a", "running", { updated: t1 }), e("b", "running", { updated: t0 })]);
  deep(r.ids, ["a"]);                    // only the run that wrote
  r = R.turned(r.seen, [e("a", "running", { updated: t1 }), e("b", "running", { updated: t0 }), e("c", "running", { updated: t1 })]);
  deep(r.ids, []);                       // the same list again; c is new, so it does not turn
  // Waiting, failed, paused, interrupted, unknown and done runs stay still, though they wrote.
  const was = { s: t0, f: t0, p: t0, i: t0, u: t0, d: t0, x: t0 };
  r = R.turned(was, ["stopped", "failed", "paused", "interrupted", "unknown", "done"].map((st, i) => e("sfpiud"[i], st, { updated: t1 })));
  deep(r.ids, []);
  deep(r.seen.s, t1);                    // it is still remembered, so a later turn compares with it
  // A folder with an error has no updated and never turns, and is not remembered.
  r = R.turned({}, [{ id: "z", error: "cannot read" }]);
  deep(r.ids, []); deep(r.seen, {});
  // A run that was waiting and runs again turns on its next write, not on the change of state alone.
  r = R.turned({ a: t0 }, [e("a", "running", { updated: t0 })]);
  deep(r.ids, []);
  // Runs gone from the list are forgotten.
  deep(R.turned({ a: t0, gone: t0 }, [e("a", "running", { updated: t0 })]).seen, { a: t0 });
}

// The dot: red for a failed run, then orange for a gate that waits, then green for a run finished since the last look.
{
  const LOOKED = NOW - 60000, before = ago(120000), after = ago(30000);
  const dot = (list) => R.dot(list, LOOKED);
  assert.strictEqual(dot([]), "none");
  assert.strictEqual(dot([e("a", "running")]), "none");
  assert.strictEqual(dot([e("a", "stopped")]), "waiting");
  assert.strictEqual(dot([e("a", "failed")]), "failed");
  assert.strictEqual(dot([e("a", "interrupted")]), "failed");
  assert.strictEqual(dot([e("a", "unknown")]), "failed");
  assert.strictEqual(dot([{ id: "a", error: "cannot read" }]), "failed");
  assert.strictEqual(dot([e("a", "paused")]), "none");               // no grey dot in the brief
  assert.strictEqual(dot([e("a", "done", { updated: after })]), "done");
  assert.strictEqual(dot([e("a", "done", { updated: before })]), "none"); // finished before the last look
  assert.strictEqual(dot([e("a", "done", { updated: after }), e("b", "stopped")]), "waiting");
  assert.strictEqual(dot([e("a", "stopped"), e("b", "failed"), e("c", "done", { updated: after })]), "failed");
  assert.strictEqual(R.dot([e("a", "done", { updated: after })], null), "none"); // never looked: nothing is since
  assert.strictEqual(R.dot([e("a", "done", { updated: undefined })], LOOKED), "none");
}

// The icon: one file per state beside the favicon; the plain favicon for no dot, and for the dark half of a flash.
assert.strictEqual(R.icon("failed", true), "a/logo/favicon-failed.svg");
assert.strictEqual(R.icon("waiting", true), "a/logo/favicon-waiting.svg");
assert.strictEqual(R.icon("done", true), "a/logo/favicon-done.svg");
assert.strictEqual(R.icon("none", true), "a/logo/favicon.svg");
assert.strictEqual(R.icon("failed", false), "a/logo/favicon.svg");

// The flash: only with a dot, in a hidden tab, with motion on.
assert.strictEqual(R.flashes("failed", true, true), true);
assert.strictEqual(R.flashes("failed", false, true), false);  // in view: steady
assert.strictEqual(R.flashes("failed", true, false), false);  // Motion off or reduced motion: steady
assert.strictEqual(R.flashes("none", true, true), false);     // no dot, nothing to flash
console.log("ok");

// match: the lower-cased query is a substring of the reference, name, title or id; empty matches all.
{
  const m = e("run-9", "done", { reference: "OU-42", name: "Alpha", title: "Fix the Thing" });
  assert.strictEqual(R.match(m, ""), true);
  assert.strictEqual(R.match(m, "ou-42"), true);
  assert.strictEqual(R.match(m, "ALPHA"), true);
  assert.strictEqual(R.match(m, "the thing"), true);
  assert.strictEqual(R.match(m, "run-9"), true);
  assert.strictEqual(R.match(m, "zzz"), false);
  assert.strictEqual(R.match(e("x", "done"), "ou"), false);
}
