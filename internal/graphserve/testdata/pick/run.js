// The checker of the graph editor's pick. It loads layout.js and pick.js as a page does, as plain scripts with no
// browser, lays one view out and checks what each box picks against the rules. It works every rule out again from
// the view: of the two scripts it calls YggLayout.layout, YggLayout.sessionKey and the functions of YggPick. It
// prints one line for each broken rule and exits 1 when there is one; with none it prints one line that starts
// with "ok".
//
//   node run.js LAYOUT.JS PICK.JS VIEW.JSON
//
// The rules
//
// - A reviewer of a loop is picked by its session key, the loop's id, a hyphen and the id the file gives it, and by
//   nothing else. Two reviewers never share a key, a box or their lines, whatever their ids start with, and a
//   reviewer named as a node is does not take that node's place.
// - Every box of the layout picks something of the view. A node's box picks the node. The three inner boxes of a
//   loop pick the loop. A reviewer's box, which the layout names by the session key, picks that reviewer.
// - The index holds its ids in the view's order: a node, then for a loop its three inner boxes and its reviewers,
//   then what a body holds. The order of the boxes is that order.
// - Every box has a name of its own for a screen reader. A reviewer's box shows the id the file gives it, and its
//   name holds its session key and its loop.
// - A loop that names its checks has those; a loop with realm: leaf has the checks of the realm the view was
//   checked with, when the store has that realm, and no names when it has not.
"use strict";

const fs = require("fs");
const vm = require("vm");

const SHOWN = 40; // broken rules printed at most

const broken = [];
function fail(rule) {
  broken.push(rule);
}

// ---- What the view asks for.

// expected reads the view: everything that can be picked, in the view's order, each { id, key, node, loop }, and
// the reviewers of its loops. It follows what the layout draws: the reviewers of a loop, and the body of a foreach
// or a fanout.
function expected(view) {
  const want = { picks: [], reviewers: [] };
  function walk(nodes) {
    for (const n of nodes || []) {
      want.picks.push({ id: n.id, key: n.id, node: n, loop: null });
      if (n.kind === "loop") {
        for (const part of ["#implementer", "#checks", "#reviewers"]) want.picks.push({ id: n.id + part, key: n.id, node: n, loop: null });
        for (const r of n.reviewers || []) {
          const pick = { id: n.id + "-" + r.id, key: n.id + "-" + r.id, node: r, loop: n };
          want.picks.push(pick);
          want.reviewers.push(pick);
        }
      }
      if (n.kind === "foreach" || n.kind === "fanout") walk(n.body);
    }
  }
  walk(view.nodes);
  return want;
}

function lines(node) {
  return node.line + " to " + node.end_line;
}

// ---- The rules.

// The index gives, for every id of the view, what the view says it picks, and holds the ids in the view's order.
function checkIndex(index, want) {
  if (!(index instanceof Map)) {
    fail("YggPick.index gives no Map");
    return false;
  }
  const first = new Map();
  for (const w of want.picks) if (!first.has(w.id)) first.set(w.id, w);
  for (const [id, w] of first) {
    const got = index.get(id);
    if (!got) fail("the index has nothing for " + id);
    else if (got.node !== w.node) fail(id + " picks " + got.node.kind + " " + got.node.id + " at lines " + lines(got.node) + ", want " + w.node.kind + " " + w.node.id + " at lines " + lines(w.node));
    else if (got.key !== w.key) fail(id + " has the key " + got.key + ", want " + w.key);
    else if ((got.loop || null) !== w.loop) fail(id + " is of the loop " + (got.loop && got.loop.id) + ", want " + (w.loop && w.loop.id));
  }
  for (const id of index.keys()) if (!first.has(id)) fail("the index has " + id + ", which the view has not");
  const order = Array.from(index.keys()).join(" ");
  if (order !== Array.from(first.keys()).join(" ")) fail("the index is not in the view's order: " + order);
  return true;
}

// No two reviewers share a key or their lines, and each is picked by its own key.
function checkReviewers(index, want) {
  const seen = new Map();
  for (const w of want.reviewers) {
    if (seen.has(w.key)) fail("reviewers " + seen.get(w.key).node.id + " and " + w.node.id + " of loop " + w.loop.id + " share the key " + w.key);
    seen.set(w.key, w);
    const got = index.get(w.key);
    if (!got || got.node !== w.node) fail("the key " + w.key + " does not pick the reviewer " + w.node.id + " of loop " + w.loop.id + " at lines " + lines(w.node));
    else if (got.node.line !== w.node.line || got.node.end_line !== w.node.end_line) fail("the key " + w.key + " picks other lines than " + lines(w.node));
  }
}

// Every box picks something; a reviewer has one box, named by its session key, in its loop's reviewers box.
function checkBoxes(result, index, want) {
  for (const box of result.boxes) {
    const got = index.get(box.id);
    if (!got) {
      fail("box " + box.id + " picks nothing");
      continue;
    }
    const inLoop = box.kind === "reviewer" && box.parent.endsWith("#reviewers");
    if (inLoop && (!got.loop || got.loop.id + "#reviewers" !== box.parent)) fail("box " + box.id + " in " + box.parent + " picks " + got.node.id + " of the loop " + (got.loop && got.loop.id));
    if (!inLoop && got.loop) fail("box " + box.id + " is no reviewer of a loop, and picks the reviewer " + got.node.id + " of loop " + got.loop.id);
  }
  for (const w of want.reviewers) {
    const boxes = result.boxes.filter((b) => b.id === w.key);
    if (boxes.length !== 1) fail("the reviewer " + w.node.id + " of loop " + w.loop.id + " has " + boxes.length + " boxes named " + w.key + ", want 1");
    else if (boxes[0].kind !== "reviewer" || boxes[0].parent !== w.loop.id + "#reviewers") fail("box " + w.key + " is a " + boxes[0].kind + " in " + JSON.stringify(boxes[0].parent) + ", want a reviewer in " + w.loop.id + "#reviewers");
  }
}

// The boxes in order are the same boxes, in the index's order.
function checkOrder(pick, result, index) {
  const ordered = pick.order(result.boxes, index);
  if (!Array.isArray(ordered) || ordered.length !== result.boxes.length || !result.boxes.every((b) => ordered.includes(b))) {
    fail("YggPick.order does not give every box of the layout once");
    return;
  }
  const place = new Map(Array.from(index.keys()).map((id, i) => [id, i]));
  for (let i = 1; i < ordered.length; i++) {
    if (place.get(ordered[i - 1].id) > place.get(ordered[i].id)) fail("box " + ordered[i].id + " comes after " + ordered[i - 1].id + ", and the view has it before");
  }
}

// Every box has a name of its own; a reviewer's shows the file's id and names the key and the loop.
function checkNames(pick, view, result, index) {
  const names = new Map();
  for (const box of result.boxes) {
    const found = index.get(box.id);
    if (!found) continue; // checkBoxes says so
    let what;
    try {
      what = pick.about(box, found, view, []);
    } catch (e) {
      fail("YggPick.about throws on box " + box.id + ": " + e);
      continue;
    }
    if (!what || typeof what.says !== "string" || what.says === "" || typeof what.look !== "string") {
      fail("box " + box.id + " has no name and look");
      continue;
    }
    if (names.has(what.says)) fail("boxes " + names.get(what.says) + " and " + box.id + " have one name: " + what.says);
    names.set(what.says, box.id);
    if (!what.says.includes(found.key)) fail("the name of box " + box.id + " does not hold the key " + found.key + ": " + what.says);
    if (found.loop) {
      if (what.name !== found.node.id) fail("the reviewer's box " + box.id + " shows " + JSON.stringify(what.name) + ", want the id the file gives: " + found.node.id);
      if (!what.says.includes(" of loop " + found.loop.id)) fail("the name of box " + box.id + " does not say its loop: " + what.says);
    }
  }
}

function fieldOf(node, key) {
  const found = (node.fields || []).concat(node.implied || []).find((f) => f.key === key);
  return found ? found.value : undefined;
}

// The checks of a loop: its own, or those of the realm the view was checked with, or none known.
function checkChecks(pick, view, want) {
  const realms = [{ name: "a-realm", version: "1.0.0", checks: ["one", "two"] }];
  const withRealm = Object.assign({}, view, { verdict: Object.assign({}, view.verdict, { realm: "a-realm" }) });
  const withNone = Object.assign({}, view, { verdict: Object.assign({}, view.verdict, { realm: "" }) });
  for (const w of want.picks) {
    if (w.node.kind !== "loop" || w.id !== w.node.id) continue;
    const own = fieldOf(w.node, "checks");
    const leaf = fieldOf(w.node, "realm") === "leaf";
    const picked = pick.checksOf(w.node, withRealm, realms);
    const none = pick.checksOf(w.node, withNone, realms);
    if (Array.isArray(own)) {
      if (JSON.stringify(picked.names) !== JSON.stringify(own.map(String))) fail("loop " + w.id + " names its checks, and has " + JSON.stringify(picked.names));
    } else if (leaf) {
      if (JSON.stringify(picked.names) !== '["one","two"]' || picked.realm !== "a-realm") fail("loop " + w.id + " with a realm picked has the checks " + JSON.stringify(picked));
      if (none.names !== null) fail("loop " + w.id + " with no realm picked has the checks " + JSON.stringify(none) + ", want no names");
      if (!pick.checksWords(none).includes("leaf's realm")) fail("loop " + w.id + " with no realm picked does not say its checks come from the leaf's realm");
      if (!pick.checksWords(picked).includes("a-realm") || !pick.checksWords(picked).includes("one, two")) fail("loop " + w.id + " with a realm picked does not say the realm and its checks");
    }
  }
}

// ---- The run.

function check(layout, pick, view) {
  const before = JSON.stringify(view);
  let result, index;
  try {
    result = layout(view);
    index = pick.index(view);
  } catch (e) {
    fail("the layout or the index throws: " + (e && e.stack ? e.stack : e));
    return "";
  }
  const want = expected(view);
  if (!checkIndex(index, want)) return "";
  checkReviewers(index, want);
  checkBoxes(result, index, want);
  checkOrder(pick, result, index);
  checkNames(pick, view, result, index);
  checkChecks(pick, view, want);
  if (JSON.stringify(view) !== before) fail("the pick changes the view it is given");
  return "ok: " + index.size + " ids, " + want.reviewers.length + " reviewers of loops, " + result.boxes.length + " boxes";
}

function main(args) {
  if (args.length !== 3) {
    console.log("usage: node run.js LAYOUT.JS PICK.JS VIEW.JSON");
    return 2;
  }
  const globals = Object.keys(globalThis);
  vm.runInThisContext(fs.readFileSync(args[0], "utf8"), { filename: args[0] });
  vm.runInThisContext(fs.readFileSync(args[1], "utf8"), { filename: args[1] });
  const layout = globalThis.YggLayout && globalThis.YggLayout.layout;
  const key = globalThis.YggLayout && globalThis.YggLayout.sessionKey;
  const pick = globalThis.YggPick;
  if (typeof layout !== "function" || typeof key !== "function") {
    console.log("layout.js sets no globalThis.YggLayout.layout and YggLayout.sessionKey");
    return 1;
  }
  const missing = ["index", "order", "about", "checksOf", "checksWords"].filter((fn) => !pick || typeof pick[fn] !== "function");
  if (missing.length > 0) {
    console.log("pick.js sets no globalThis.YggPick with " + missing.join(", "));
    return 1;
  }
  const set = Object.keys(globalThis).filter((name) => !globals.includes(name));
  if (set.join() !== "YggLayout,YggPick") fail("the two scripts set the globals " + set.join(", ") + ", want YggLayout and YggPick alone");
  if (key("implement", "quality") !== "implement-quality" || key("implement", "implement-quality") !== "implement-implement-quality") {
    fail("YggLayout.sessionKey is not the loop's id, a hyphen and the reviewer's id, whatever the reviewer's id starts with");
  }
  const ok = check(layout, pick, JSON.parse(fs.readFileSync(args[2], "utf8")));
  if (broken.length === 0) {
    console.log(ok);
    return 0;
  }
  for (const rule of broken.slice(0, SHOWN)) console.log(rule);
  if (broken.length > SHOWN) console.log("and " + (broken.length - SHOWN) + " more");
  return 1;
}

process.exitCode = main(process.argv.slice(2));
