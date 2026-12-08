// The checker of the realm preview's words: what the graph editor says of a realm picked, and of a picker with no
// realm. It loads layout.js and pick.js as a page does, as plain scripts with no browser, and checks
// YggPick.realmNotice and YggPick.realmWords against the rules. It works every rule out again from the view
// (ygg.graph-view/v1) and the store (ygg.graph-store/v1). It prints one line for each broken rule and exits 1 when
// there is one; with none it prints one line that starts with "ok".
//
//   node realm.js LAYOUT.JS PICK.JS VIEW.JSON STORE.JSON REALM
//
// REALM is "-" to take the view as it is, or the name the view's verdict is given before the check: "" for no realm.
//
// The rules
//
// - With no realm in the view's verdict, there is no notice: realmNotice gives null.
// - With one, the notice names the realm, and has a loop for each loop of the view with realm: leaf, in the view's
//   order, at any depth. A loop is { id, checks, says, words }. checks are the names of the store's realm of that
//   name, in order, and none when the store has no such realm. says names what the loop's button does and holds the
//   loop's id. words holds the number of the checks and their names, or says "no checks" when there is none.
// - words, the notice's sentence, names the realm. With a loop that has realm: leaf it says that the realm gives
//   the checks of those loops; with none it says that the preview changes only the machine part of the verdict.
// - realmWords gives a line that says what the preview is for: a loop with realm: leaf takes its checks from the
//   realm of each task's leaf, and the preview shows the graph with one realm. It gives a sentence for an empty
//   picker, when the store lists no realm, that says factory.yaml may have no realms section, or the folder may
//   hold no realm; for a store with a realm, or no store, that sentence is "".
// - Neither function changes the view or the store.
"use strict";

const fs = require("fs");
const vm = require("vm");

const broken = [];
function fail(rule) {
  broken.push(rule);
}

const [layoutPath, pickPath, viewPath, storePath, realmArg] = process.argv.slice(2);
if (!storePath || realmArg === undefined) {
  console.error("usage: node realm.js LAYOUT.JS PICK.JS VIEW.JSON STORE.JSON REALM");
  process.exit(2);
}
vm.runInThisContext(fs.readFileSync(layoutPath, "utf8"));
vm.runInThisContext(fs.readFileSync(pickPath, "utf8"));
const view = JSON.parse(fs.readFileSync(viewPath, "utf8"));
const store = JSON.parse(fs.readFileSync(storePath, "utf8"));
if (realmArg !== "-") view.verdict.realm = realmArg;
const viewBefore = JSON.stringify(view), storeBefore = JSON.stringify(store);

// leafLoops are the loops of the view with realm: leaf, in the view's order, at any depth.
function leafLoops(nodes, found) {
  for (const n of nodes || []) {
    const realm = (n.fields || []).concat(n.implied || []).find((f) => f.key === "realm");
    if (n.kind === "loop" && realm && realm.value === "leaf") found.push(n.id);
    leafLoops(n.body, found);
  }
  return found;
}

const realm = view.verdict && view.verdict.realm ? view.verdict.realm : "";
const got = globalThis.YggPick.realmNotice(view, store);
if (!realm) {
  if (got !== null) fail("with no realm picked the notice is " + JSON.stringify(got) + ", want null");
} else if (!got || typeof got !== "object") {
  fail("with the realm " + realm + " picked the notice is " + JSON.stringify(got) + ", want an object");
} else {
  const ids = leafLoops(view.nodes, []);
  const own = store.realms.find((r) => r.name === realm);
  const names = own ? own.checks : [];
  if (got.realm !== realm) fail("the notice names the realm " + JSON.stringify(got.realm) + ", want " + realm);
  const loops = Array.isArray(got.loops) ? got.loops : [];
  if (loops.map((l) => l.id).join() !== ids.join()) fail("the notice has the loops " + loops.map((l) => l.id).join(" ") + ", want " + ids.join(" "));
  loops.forEach((l, i) => {
    if (JSON.stringify(l.checks) !== JSON.stringify(names)) fail("the loop " + l.id + " has the checks " + JSON.stringify(l.checks) + ", want " + JSON.stringify(names));
    if (typeof l.says !== "string" || !l.says.includes(l.id) || !/pick/i.test(l.says)) fail("the loop " + l.id + " says " + JSON.stringify(l.says) + " for its button, want the words of a pick that hold its id");
    if (typeof l.words !== "string") {
      fail("the loop " + l.id + " has no words");
    } else if (names.length === 0) {
      if (!l.words.includes("no checks")) fail("the loop " + l.id + " says " + JSON.stringify(l.words) + ", want it to say no checks");
    } else {
      const wantNumber = names.length + (names.length === 1 ? " check" : " checks");
      if (!l.words.includes(wantNumber) || !l.words.includes(names.join(", "))) fail("the loop " + l.id + " says " + JSON.stringify(l.words) + ", want " + wantNumber + " and the names " + names.join(", "));
    }
  });
  if (typeof got.words !== "string" || !got.words.includes(realm)) {
    fail("the sentence of the notice is " + JSON.stringify(got.words) + ", want it to name " + realm);
  } else if (ids.length === 0) {
    if (!got.words.includes("only the machine part of the verdict")) fail("with no loop of realm: leaf the sentence is " + JSON.stringify(got.words) + ", want it to say the preview changes only the machine part of the verdict");
  } else if (!got.words.includes("realm: leaf") || got.words.includes("only the machine part")) {
    fail("with a loop of realm: leaf the sentence is " + JSON.stringify(got.words) + ", want it to say the realm gives the checks of those loops");
  }
}

const words = globalThis.YggPick.realmWords(store), none = globalThis.YggPick.realmWords(null);
if (!words || typeof words.line !== "string" || typeof words.empty !== "string") {
  fail("realmWords gives " + JSON.stringify(words) + ", want { line, empty }");
} else {
  for (const need of ["realm: leaf", "checks", "implementer prompt", "leaf", "one realm"]) {
    if (!words.line.includes(need)) fail("the line beside the picker is " + JSON.stringify(words.line) + ", want it to hold " + JSON.stringify(need));
  }
  if (store.realms.length === 0) {
    for (const need of ["factory.yaml", "realms section", "folder", "no realm"]) {
      if (!words.empty.includes(need)) fail("the sentence of an empty picker is " + JSON.stringify(words.empty) + ", want it to hold " + JSON.stringify(need));
    }
  } else if (words.empty !== "") {
    fail("a store with realms gives the empty picker the sentence " + JSON.stringify(words.empty) + ", want none");
  }
  if (!none || none.line !== words.line || none.empty !== "") fail("with no store realmWords gives " + JSON.stringify(none) + ", want the same line and no sentence for an empty picker");
}

if (JSON.stringify(view) !== viewBefore) fail("a function changed the view");
if (JSON.stringify(store) !== storeBefore) fail("a function changed the store");

if (broken.length > 0) {
  console.log(broken.slice(0, 40).join("\n"));
  process.exit(1);
}
console.log("ok: " + (realm ? "the notice of " + realm : "no notice") + ", and the words of the picker");
