// The checker of the graph editor's legend: that it has an entry for every look a box of the map can have and for
// every kind of arrow. It loads layout.js and pick.js as a page does, as plain scripts with no browser, lays out every
// view it is given, and asks YggPick.about for the look of every box. It prints one line for each broken rule and
// exits 1 when there is one; with none it prints one line that starts with "ok".
//
//   node legend.js LAYOUT.JS PICK.JS WATCH.JS STORE.JSON STATES VIEW.JSON...
//
// STATES are the states of a node of a run, joined with commas, as the contract's enum gives them.
//
// The rules
//
// - The looks the boxes of the views have are found by running YggLayout.layout and YggPick.about. There are boxes of
//   the five looks of the map.
// - The look of an arrow is what YggPick.arrowLook gives for it, asked for every arrow of every layout, with the
//   frames open and closed. The page draws an arrow with that look and with no decision of its own (page_test.go
//   holds that), so a look of a line that the map gains is a look the legend must have. A look of an arrow is "line",
//   or "line" and more after a space. There are arrows of the four looks the map has.
// - Every arrow has words, YggPick.arrowWords(arrow, index): a text that is not empty. The words of an implied arrow
//   end with "(implied)", as the legend's sentence of the implied arrow says, and the words of no other arrow do.
// - Every view is laid out again with its top-level frames closed (the nodes of its first list of kind loop, foreach
//   or fanout). The box of a closed frame has the look of the frame with "closed" in place of "frame", so a closed
//   foreach is dashed as an open one is: "closed" is one more look of the map, and the legend has its entry. The
//   views hold a closed frame of each of the two looks of a frame.
// - Every view is laid out again with its stages and its top-level frames closed (layout(view).stages), as the
//   overview of the page. The box of a closed stage (YggPick.about with the stages) and the mark of an open stage
//   (YggPick.aboutStage) are two more looks of the map, "stage" and "stage open": the legend has an entry for each,
//   with a sentence of the page's, and the views hold both.
// - YggPick.legend(store) is a list of entries { look, name, about }, three texts each, with a name. It has an entry
//   for every look a box has, for every look an arrow has, and one for "picked", the mark of what is picked.
// - Every kind of store.about.kinds is reachable in the legend, in one way: an entry named by the kind, whose about is
//   the store's sentence of that kind word for word, or the kind's name in the kinds of exactly one entry. An entry
//   with kinds (the look that several kinds share) holds no sentence of the store, has a sentence of the page's,
//   and every kind in it has the look of the entry, as YggPick.about gives it.
// - With no store, a store with no about, and a store with an about that has no kinds, the legend has the same
//   entries, and the sentence of a node kind is "". Nothing is thrown.
// - Every name is of one entry only, and the legend does not change the store.
// - For each state of STATES the legend has one entry whose look is the look of that state's mark on the map of a
//   run, "run-mark state-" and the state, named with the word the map writes beside the mark, which watch.js gives
//   (YggWatch.markWord), with a sentence of the page's. No other entry has a look of a mark.
"use strict";

const fs = require("fs");
const vm = require("vm");

const broken = [];
function fail(rule) {
  broken.push(rule);
}

const [layoutPath, pickPath, watchPath, storePath, statesList, ...viewPaths] = process.argv.slice(2);
if (!statesList || viewPaths.length === 0) {
  console.error("usage: node legend.js LAYOUT.JS PICK.JS WATCH.JS STORE.JSON STATES VIEW.JSON...");
  process.exit(2);
}
vm.runInThisContext(fs.readFileSync(layoutPath, "utf8"));
vm.runInThisContext(fs.readFileSync(pickPath, "utf8"));
vm.runInThisContext(fs.readFileSync(watchPath, "utf8"));
const states = statesList.split(",");
const store = JSON.parse(fs.readFileSync(storePath, "utf8"));
const storeBefore = JSON.stringify(store);

const pick = globalThis.YggPick;
if (!pick || typeof pick.arrowLook !== "function" || typeof pick.arrowWords !== "function") {
  console.log("pick.js sets no YggPick.arrowLook and YggPick.arrowWords: the look and the words of an arrow are decided there, so that this checker asks for them");
  process.exit(1);
}

const boxLooks = new Set(), arrowLooks = new Set(), kinds = new Set(), closedOf = new Set(), stageLooks = new Set();

// arrowsOf asks pick.js for the look and the words of every arrow of a layout.
function arrowsOf(plan, found) {
  for (const arrow of plan.arrows) {
    const said = "the arrow " + arrow.kind + " from " + arrow.from + " to " + arrow.to;
    let look, words;
    try {
      look = pick.arrowLook(arrow);
      words = pick.arrowWords(arrow, found);
    } catch (e) {
      fail("YggPick.arrowLook or YggPick.arrowWords throws on " + said + ": " + e);
      continue;
    }
    if (typeof look !== "string" || (look !== "line" && !look.startsWith("line "))) fail(said + " has the look " + JSON.stringify(look) + ", want line, or line and more after a space");
    else arrowLooks.add(look);
    if (typeof words !== "string" || words === "") fail(said + " has the words " + JSON.stringify(words) + ", want a text");
    else if (words.endsWith("(implied)") !== (arrow.implied === true)) fail(said + (arrow.implied ? ", which is implied, does not say so: " : ", which is not implied, says that it is: ") + JSON.stringify(words));
  }
}

for (const path of viewPaths) {
  const view = JSON.parse(fs.readFileSync(path, "utf8"));
  const plan = globalThis.YggLayout.layout(view);
  const found = globalThis.YggPick.index(view);
  for (const box of plan.boxes) {
    kinds.add(box.kind);
    const what = globalThis.YggPick.about(box, found.get(box.id), view, store.realms);
    boxLooks.add(what.look);
  }
  arrowsOf(plan, found);
  const frames = view.nodes.filter((node) => ["loop", "foreach", "fanout"].includes(node.kind)).map((node) => node.id);
  const closed = globalThis.YggLayout.layout(view, frames);
  arrowsOf(closed, found);
  for (const box of closed.boxes) {
    const what = globalThis.YggPick.about(box, found.get(box.id), view, store.realms);
    if (!frames.includes(box.id) || box.parent !== "") {
      boxLooks.add(what.look);
      continue;
    }
    const open = globalThis.YggPick.about(Object.assign({}, box, { closed: undefined }), found.get(box.id), view, store.realms).look;
    if (box.closed !== true) fail("the layout gives the frame " + box.id + " no closed box");
    else if (what.look !== open.replace("frame", "closed")) fail("the closed frame " + box.id + " has the look " + JSON.stringify(what.look) + ", want that of the open frame, " + JSON.stringify(open) + ", with closed in place of frame");
    else closedOf.add(open);
  }
  // The stages: the box of a closed stage, and the mark of an open one, are looks of the map too.
  const stages = globalThis.YggLayout.layout(view).stages;
  for (const stage of stages) stageLooks.add(globalThis.YggPick.aboutStage(stage, view).look);
  const overview = globalThis.YggLayout.layout(view, stages.map((s) => s.id).concat(frames));
  arrowsOf(overview, found);
  for (const box of overview.boxes) {
    const what = globalThis.YggPick.about(box, found.get(box.id), view, store.realms, overview.stages);
    if (box.kind === "stage") stageLooks.add(what.look);
  }
}
for (const look of stageLooks) boxLooks.add(look);
for (const look of ["stage", "stage open"]) {
  if (!stageLooks.has(look)) fail("no stage of the views has the look " + JSON.stringify(look) + ": the views do not cover the map");
}
if (closedOf.size > 0) boxLooks.add("closed");
for (const look of ["frame", "frame dashed"]) {
  if (!closedOf.has(look)) fail("no closed frame of the views has the look of " + JSON.stringify(look) + ": the views do not cover the map");
}
for (const look of ["box agent", "box step", "gate", "frame", "frame dashed"]) {
  if (!boxLooks.has(look)) fail("no box of the views has the look " + JSON.stringify(look) + ": the views do not cover the map");
}
for (const look of ["line", "line back", "line implied", "line return"]) {
  if (!arrowLooks.has(look)) fail("no arrow of the views has the look " + JSON.stringify(look) + ": the views do not cover the map");
}

const got = globalThis.YggPick.legend(store);
if (!Array.isArray(got)) {
  console.log("legend gives " + JSON.stringify(got) + ", want a list of entries");
  process.exit(1);
}
got.forEach((entry, i) => {
  for (const key of ["look", "name", "about"]) {
    if (typeof entry[key] !== "string") fail("entry " + i + " has " + key + " " + JSON.stringify(entry[key]) + ", want a text");
  }
  if (!entry.name) fail("entry " + i + " (" + entry.look + ") has no name");
});
const looks = new Set(got.map((entry) => entry.look));
for (const look of [...boxLooks, ...arrowLooks, "picked"]) {
  if (!looks.has(look)) fail("the legend has no entry for the look " + JSON.stringify(look));
}
const names = got.map((entry) => entry.name);
if (new Set(names).size !== names.length) fail("two entries have the same name: " + names.join(", "));

const kindWords = (store.about && store.about.kinds) || {};
const sentences = Object.values(kindWords);
const lookOf = (kind) => globalThis.YggPick.about({ kind: kind }, { key: "", node: { id: "", kind: kind }, loop: null }, { nodes: [] }, []).look;
for (const kind of Object.keys(kindWords)) {
  const own = got.filter((e) => e.name === kind && e.about === kindWords[kind]);
  const shared = got.filter((e) => Array.isArray(e.kinds) && e.kinds.includes(kind));
  if (own.length + shared.length !== 1) {
    fail("the kind " + kind + " is reachable " + (own.length + shared.length) + " times in the legend, want once: an entry of its own with the store's sentence, or the kinds of one entry");
  }
}
for (const entry of got) {
  const many = Array.isArray(entry.kinds) && entry.kinds.length > 0;
  if (!many) continue;
  if (entry.about === "") fail("the entry " + entry.name + " names kinds and has no sentence of the page's");
  for (const said of sentences) {
    if (entry.about.includes(said)) fail("the entry " + entry.name + " holds a sentence of the store: " + JSON.stringify(said));
  }
  for (const kind of entry.kinds) {
    if (lookOf(kind) !== entry.look) fail("the entry " + entry.name + " names the kind " + kind + ", whose look is " + lookOf(kind) + ", not " + entry.look);
  }
}
// The states of a run: one entry each, with the look of its mark and the word the map writes.
const markWord = globalThis.YggWatch && globalThis.YggWatch.markWord;
if (typeof markWord !== "function") fail("watch.js sets no YggWatch.markWord: the word of a state is said there, and the legend names an entry by it");
for (const s of states) {
  const look = "run-mark state-" + s;
  const entries = got.filter((e) => e.look === look);
  if (entries.length !== 1) fail("the legend has " + entries.length + " entries for the state " + s + " (the look " + JSON.stringify(look) + "), want one");
  else if (markWord && entries[0].name !== markWord(s)) fail("the entry of the state " + s + " is named " + JSON.stringify(entries[0].name) + ", and the map writes " + JSON.stringify(markWord(s)));
}
for (const entry of got) {
  if (entry.look.startsWith("run-mark") && !states.some((s) => entry.look === "run-mark state-" + s)) fail("the entry " + entry.name + " has the look " + JSON.stringify(entry.look) + ", which is the mark of no state of a run");
}
for (const entry of got) {
  if (entry.look.startsWith("line") || entry.look === "picked" || entry.look.startsWith("stage") || entry.look.startsWith("run-mark")) {
    if (entry.about === "") fail("the entry " + entry.name + " has no sentence of its own: the page's words are written in pick.js");
  }
}

for (const [label, without] of [["no store", null], ["a store with no about", {}], ["an about with no kinds", { about: {} }]]) {
  let bare;
  try {
    bare = globalThis.YggPick.legend(without);
  } catch (e) {
    fail("legend throws with " + label + ": " + e);
    continue;
  }
  if (JSON.stringify(bare.map((e) => [e.look, e.name])) !== JSON.stringify(got.map((e) => [e.look, e.name]))) {
    fail("with " + label + " the legend has other entries than with a store");
  }
  for (const entry of bare) {
    if (kindWords[entry.name] !== undefined && entry.about !== "") {
      fail("with " + label + " the entry " + entry.name + " says " + JSON.stringify(entry.about) + ", want none");
    }
  }
}
if (JSON.stringify(store) !== storeBefore) fail("legend changed the store");

if (broken.length > 0) {
  console.log(broken.slice(0, 40).join("\n"));
  process.exit(1);
}
console.log("ok: " + got.length + " entries cover " + boxLooks.size + " looks of boxes and " + arrowLooks.size + " of arrows, and the " + states.length + " states of a run");
