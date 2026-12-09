// The checker of the words of the graph editor's two levels: what a closed frame says it holds, and what pick.js
// decides for the page about the frames that open and close. It loads layout.js and pick.js as a page does, as plain
// scripts with no browser, and works every rule out again from the view. It prints one line for each broken rule and
// exits 1 when there is one; with none it prints one line that starts with "ok".
//
//   node holds.js LAYOUT.JS PICK.JS VIEW.JSON
//
// The rules
//
// - YggPick.holds(node) says what a frame holds. A foreach or a fanout holds the nodes of its body at every depth,
//   those of a foreach or a fanout inside it too; a reviewer of a loop is no node. Its words are the number of the
//   nodes ("no nodes", "1 node", "7 nodes"), and after a colon, each with its number, the kinds among them that the
//   map draws with a shape of their own, in this order: foreach, fanout, loop, gate ("7 nodes: 1 loop, 4 gates").
//   With none of those kinds there is no colon. A loop holds its implementer, its checks and its reviewers, and its
//   words are the number of its reviewers ("no reviewers", "1 reviewer", "3 reviewers"). Any other node holds
//   nothing: "".
// - YggPick.frames(view) are the ids of the top-level frames, in the view's order: the nodes of the view's first
//   list whose kind is loop, foreach or fanout.
// - What the index gives for an id has frame: the id of the top-level frame that holds it, or "" when none does.
//   A top-level node, and the three inner boxes of a top-level loop, which pick the loop, have "". A reviewer of a
//   top-level loop has that loop, and everything in the body of a top-level foreach or fanout has that one.
// - YggPick.about of the box of a closed frame gives the look of the frame with "closed" in place of "frame", the
//   frame's id as its name, the note of the open frame, holds with the words above, and a name for a screen reader
//   that is the open frame's, then ", closed, holds " and the words. No two boxes of a layout have one name.
// - YggPick.about of an open frame of the top level gives closes, the name of the button that closes it: "Close the "
//   with its kind and its id. No other box has closes.
// - YggPick.levelWords() gives the names of the level button, which closes or opens every frame: overview starts with
//   "Overview" and details with "Details", and each says what it does.
// - YggPick.level(folds, closed) is the word of the one level button: "overview" when folds is not empty and no id of
//   folds is in closed (a Set), else "details". An id of closed that is no fold counts for nothing.
// - YggPick.fitWords() gives the name of the Fit button for a screen reader: it starts with "Fit" and says what the
//   button does, that it keeps the map fitted. It says nothing of on or off: aria-pressed says that.
// - YggPick.closedIn(view, before, closed) gives the frames to draw closed. With no view before, every top-level
//   frame. With the view that was on screen and its closed frames, every top-level frame that was closed or was not
//   there: what was open stays open.
//
// The stages, which the layout gives (layout(view).stages; testdata/layout/stages.js holds the rule):
//
// - YggPick.holds(stage, view) says what a stage holds, counted as a frame's words are, but of the stage's top-level
//   nodes alone: "3 nodes: 1 gate".
// - YggPick.folds(view, stages) are what opens and closes, in the view's order: each stage, at the place of its first
//   node, and each top-level frame in no stage. With no stages it is YggPick.frames(view).
// - YggPick.foldOf(found, stages) is what must be open for the box of a pick to be drawn: the stage of its top-level
//   node, else the top-level frame that holds it, else "".
// - YggPick.closedIn(view, before, closed, stages, stagesBefore) is closedIn with folds in place of frames.
// - YggPick.about(box, found, view, realms, stages) of a frame in a stage gives no closes: a frame inside an open
//   stage is open. Of the box of a closed stage it gives the look "stage", the stage's name, the note "stage", holds,
//   and says: "stage ", the name, ", closed, holds " and the words. YggPick.aboutStage(stage, view) of an open stage
//   gives the look "stage open", the name, the note "stage", says "stage " and the name, and closes, "Close the stage "
//   and the name.
// - YggPick.order(boxes, index, stages) puts the box of a closed stage at the place of its first node.
"use strict";

const fs = require("fs");
const vm = require("vm");

const FRAMES = ["loop", "foreach", "fanout"];
const NAMED = [["foreach", "foreach", "foreaches"], ["fanout", "fanout", "fanouts"], ["loop", "loop", "loops"], ["gate", "gate", "gates"]];
const SHOWN = 40; // broken rules printed at most

const broken = [];
function fail(rule) {
  broken.push(rule);
}

// ---- What the view says.

function words(node) {
  if (node.kind === "loop") {
    const n = (node.reviewers || []).length;
    return n === 0 ? "no reviewers" : n === 1 ? "1 reviewer" : n + " reviewers";
  }
  if (node.kind !== "foreach" && node.kind !== "fanout") return "";
  const kinds = [];
  (function walk(nodes) {
    for (const n of nodes || []) {
      kinds.push(n.kind);
      if (n.kind === "foreach" || n.kind === "fanout") walk(n.body);
    }
  })(node.body);
  const count = kinds.length === 0 ? "no nodes" : kinds.length === 1 ? "1 node" : kinds.length + " nodes";
  const named = [];
  for (const [kind, one, many] of NAMED) {
    const n = kinds.filter((k) => k === kind).length;
    if (n > 0) named.push(n + " " + (n === 1 ? one : many));
  }
  return named.length > 0 ? count + ": " + named.join(", ") : count;
}

// expected reads the view: every node and reviewer with the top-level frame that holds it, and the top-level frames.
function expected(view) {
  const want = { frames: [], nodes: [], frameOf: new Map() };
  const put = (id, frame) => {
    if (!want.frameOf.has(id)) want.frameOf.set(id, frame);
  };
  function walk(nodes, frame) {
    for (const n of nodes || []) {
      want.nodes.push(n);
      put(n.id, frame);
      if (n.kind === "loop") {
        for (const part of ["#implementer", "#checks", "#reviewers"]) put(n.id + part, frame);
        for (const r of n.reviewers || []) {
          want.nodes.push(r);
          put(n.id + "-" + r.id, frame || n.id);
        }
      }
      if (n.kind === "foreach" || n.kind === "fanout") walk(n.body, frame || n.id);
    }
  }
  walk(view.nodes, "");
  want.frames = view.nodes.filter((n) => FRAMES.includes(n.kind)).map((n) => n.id);
  return want;
}

// ---- The rules.

function checkHolds(pick, want) {
  for (const n of want.nodes) {
    let got;
    try {
      got = pick.holds(n);
    } catch (e) {
      fail("YggPick.holds throws on " + n.kind + " " + n.id + ": " + e);
      continue;
    }
    if (got !== words(n)) fail(n.kind + " " + n.id + " holds " + JSON.stringify(got) + ", want " + JSON.stringify(words(n)));
  }
}

function checkFrames(pick, view, want) {
  const got = pick.frames(view);
  if (JSON.stringify(got) !== JSON.stringify(want.frames)) fail("YggPick.frames gives " + JSON.stringify(got) + ", want " + JSON.stringify(want.frames));
  const index = pick.index(view);
  for (const [id, frame] of want.frameOf) {
    const found = index.get(id);
    if (!found) fail("the index has nothing for " + id);
    else if (found.frame !== frame) fail(id + " is in the top-level frame " + JSON.stringify(found.frame) + ", want " + JSON.stringify(frame));
  }
}

function checkClosedBoxes(layout, pick, view, want) {
  const index = pick.index(view);
  const node = new Map(view.nodes.map((n) => [n.id, n]));
  const open = new Map();
  for (const box of layout(view).boxes) {
    const what = pick.about(box, index.get(box.id), view, []);
    open.set(box.id, what);
    const top = box.parent === "" && want.frames.includes(box.id);
    const closes = top ? "Close the " + box.kind + " " + box.id : undefined;
    if (what.closes !== closes) fail("the open box " + box.id + " has closes " + JSON.stringify(what.closes) + ", want " + JSON.stringify(closes));
    if (what.holds !== undefined) fail("the open box " + box.id + " has holds " + JSON.stringify(what.holds) + ": only a closed frame says what it holds");
  }
  const lists = want.frames.map((id) => [id]).concat(want.frames.length > 1 ? [want.frames] : []);
  let boxes = 0;
  for (const shut of lists) {
    const names = new Map();
    for (const box of layout(view, shut).boxes) {
      const found = index.get(box.id);
      if (!found) {
        fail("closed " + shut.join(", ") + ": box " + box.id + " picks nothing");
        continue;
      }
      const what = pick.about(box, found, view, []);
      if (names.has(what.says)) fail("closed " + shut.join(", ") + ": boxes " + names.get(what.says) + " and " + box.id + " have one name: " + what.says);
      names.set(what.says, box.id);
      if (!shut.includes(box.id)) {
        if (box.closed !== undefined) fail("box " + box.id + " is closed, and it was not asked for");
        continue;
      }
      boxes++;
      const was = open.get(box.id);
      const held = words(node.get(box.id));
      const look = was.look.replace("frame", "closed");
      if (box.closed !== true) fail("the layout gives the frame " + box.id + " no closed box");
      if (what.look !== look) fail("the closed frame " + box.id + " has the look " + JSON.stringify(what.look) + ", want " + JSON.stringify(look));
      if (what.name !== box.id || what.note !== was.note) fail("the closed frame " + box.id + " shows " + JSON.stringify([what.name, what.note]) + ", want its id and the note of the open frame, " + JSON.stringify(was.note));
      if (what.holds !== held) fail("the closed frame " + box.id + " holds " + JSON.stringify(what.holds) + ", want " + JSON.stringify(held));
      if (what.says !== was.says + ", closed, holds " + held) fail("the closed frame " + box.id + " is named " + JSON.stringify(what.says) + ", want " + JSON.stringify(was.says + ", closed, holds " + held));
      if (what.closes !== undefined) fail("the closed frame " + box.id + " has a button that closes it");
    }
  }
  return boxes;
}

function checkLevels(pick) {
  const got = pick.levelWords();
  if (!got || typeof got.overview !== "string" || typeof got.details !== "string") {
    fail("YggPick.levelWords gives " + JSON.stringify(got) + ", want { overview, details }");
    return;
  }
  if (!got.overview.startsWith("Overview") || !/\bclose/i.test(got.overview)) fail("the name of Overview is " + JSON.stringify(got.overview) + ", want Overview and that it closes every frame");
  if (!got.details.startsWith("Details") || !/\bopen/i.test(got.details)) fail("the name of Details is " + JSON.stringify(got.details) + ", want Details and that it opens every frame");
}

function checkLevel(pick) {
  const rules = [
    ["no folds", [], [], "details"],
    ["no folds and an id in closed", [], ["a"], "details"],
    ["every fold open", ["a", "b"], [], "overview"],
    ["one fold closed", ["a", "b"], ["b"], "details"],
    ["every fold closed", ["a", "b"], ["a", "b"], "details"],
    ["an id in closed that is no fold", ["a", "b"], ["zz"], "overview"],
  ];
  for (const [name, folds, closed, want] of rules) {
    const got = pick.level(folds, new Set(closed));
    if (got !== want) fail("YggPick.level with " + name + " is " + JSON.stringify(got) + ", want " + JSON.stringify(want));
  }
}

function near(a, b) {
  return typeof a === "number" && Math.abs(a - b) < 1e-9;
}

// YggPick.wheelScale(scale, deltaY, deltaMode): 100 px up (deltaY -100) is one step of 1.25 more, 100 px down is
// one step less, 3 lines (deltaMode 1) are 100 px, a page (deltaMode 2) of deltaY 1 is 100 px, a half notch is
// the half power, a turn that crosses 1 stops on 1, and the result stays between 0.25 and 2.
function checkWheel(pick) {
  if (pick.ZOOM_STEP !== 1.25 || pick.ZOOM_MOST !== 2 || pick.ZOOM_LEAST !== 0.25) {
    fail("YggPick gives the zoom constants " + [pick.ZOOM_STEP, pick.ZOOM_MOST, pick.ZOOM_LEAST] + ", want 1.25, 2 and 0.25");
  }
  const rules = [
    ["100 px up from 1.25", [1.25, -100, 0], 1.25 * 1.25],
    ["100 px down from 1.5", [1.5, 100, 0], 1.5 / 1.25],
    ["no turn", [0.7, 0, 0], 0.7],
    ["3 lines are 100 px", [1.25, -3, 1], 1.25 * 1.25],
    ["3 lines down are 100 px down", [1.5, 3, 1], 1.5 / 1.25],
    ["a page (deltaMode 2) of 1 is 100 px", [1.2, -1, 2], 1.2 * 1.25],
    ["50 px up", [0.5, -50, 0], 0.5 * Math.pow(1.25, 0.5)],
    ["50 px down", [0.5, 50, 0], 0.5 / Math.pow(1.25, 0.5)],
    ["a crossing of 1 upward stops on 1", [0.9, -100, 0], 1],
    ["a crossing of 1 downward stops on 1", [1.1, 100, 0], 1],
    ["a turn that ends on 1 is 1", [0.8, -100, 0], 1],
    ["a turn from 1 leaves it", [1, -100, 0], 1.25],
    ["the most", [1.9, -100, 0], 2],
    ["at the most, up", [2, -100, 0], 2],
    ["below the least, a notch down stays", [0.2, 100, 0], 0.2],
    ["below the least, a notch up goes to the least", [0.2, -100, 0], 0.25],
    ["below the least, a small notch up", [0.2, -10, 0], 0.2 * Math.pow(1.25, 0.1)],
    ["the least", [0.26, 100, 0], 0.25],
    ["at the least, down", [0.25, 100, 0], 0.25],
  ];
  for (const [name, args, want] of rules) {
    const got = pick.wheelScale(args[0], args[1], args[2]);
    if (!near(got, want)) fail("YggPick.wheelScale with " + name + " is " + JSON.stringify(got) + ", want " + want);
  }
}

function checkFit(pick) {
  const got = pick.fitWords();
  if (typeof got !== "string" || !got.startsWith("Fit") || !/\bfitted\b/.test(got)) fail("the name of Fit is " + JSON.stringify(got) + ", want Fit and that it keeps the map fitted");
  else if (/\b(on|off)\b/i.test(got)) fail("the name of Fit is " + JSON.stringify(got) + ": it says on or off, which aria-pressed says");
}

function checkClosedIn(pick, view, want) {
  const same = (got, list, when) => {
    if (JSON.stringify(got) !== JSON.stringify(list)) fail("closedIn " + when + " gives " + JSON.stringify(got) + ", want " + JSON.stringify(list));
  };
  same(pick.closedIn(view, null, []), want.frames, "with no view before");
  same(pick.closedIn(view, null, ["no-such-node"]), want.frames, "with no view before and a list");
  same(pick.closedIn(view, view, want.frames), want.frames, "with every frame closed before");
  same(pick.closedIn(view, view, []), [], "with every frame open before");
  if (want.frames.length === 0) return;
  const first = want.frames[0];
  const rest = want.frames.slice(1);
  same(pick.closedIn(view, view, rest), rest, "with the frame " + first + " open before");
  same(pick.closedIn(view, view, [first]), [first], "with the frame " + first + " closed before");
  // A frame the view before did not have starts closed, and what was open stays open.
  const before = Object.assign({}, view, { nodes: view.nodes.filter((n) => n.id !== first) });
  same(pick.closedIn(view, before, []), [first], "with the frame " + first + " new in the file, and the others open");
}

// countWords says a count of nodes of these kinds as holds says it: "7 nodes: 1 loop, 4 gates".
function countWords(kinds) {
  const count = kinds.length === 0 ? "no nodes" : kinds.length === 1 ? "1 node" : kinds.length + " nodes";
  const named = [];
  for (const [kind, one, many] of NAMED) {
    const n = kinds.filter((k) => k === kind).length;
    if (n > 0) named.push(n + " " + (n === 1 ? one : many));
  }
  return named.length > 0 ? count + ": " + named.join(", ") : count;
}

function checkStages(layout, pick, view, want) {
  const same = (got, list, what) => {
    if (JSON.stringify(got) !== JSON.stringify(list)) fail(what + " gives " + JSON.stringify(got) + ", want " + JSON.stringify(list));
  };
  const stages = layout(view).stages;
  const staged = new Map();
  for (const s of stages) for (const id of s.nodes) staged.set(id, s);
  for (const s of stages) {
    const kinds = s.nodes.map((id) => view.nodes.find((n) => n.id === id).kind);
    same(pick.holds(s, view), countWords(kinds), "YggPick.holds of the stage " + s.id);
  }
  const folds = [];
  for (const n of view.nodes) {
    const s = staged.get(n.id);
    if (s && s.nodes[0] === n.id && !folds.includes(s.id)) folds.push(s.id);
    if (!s && FRAMES.includes(n.kind)) folds.push(n.id);
  }
  same(pick.folds(view, stages), folds, "YggPick.folds with the stages");
  same(pick.folds(view), want.frames, "YggPick.folds with no stages");
  const index = pick.index(view);
  for (const [id, found] of index) {
    const s = staged.get(found.frame || found.key);
    same(pick.foldOf(found, stages), s ? s.id : found.frame, "YggPick.foldOf for " + id);
  }
  same(pick.closedIn(view, null, [], stages, []), folds, "closedIn with stages and no view before");
  same(pick.closedIn(view, view, [], stages, stages), [], "closedIn with stages, every one open before");
  same(pick.closedIn(view, view, folds, stages, stages), folds, "closedIn with stages, every one closed before");
  if (folds.length > 0) same(pick.closedIn(view, view, folds.slice(1), stages, stages), folds.slice(1), "closedIn with stages, the first open before");
  // The frames of the open layout: one in a stage has no button that closes it.
  for (const box of layout(view).boxes) {
    if (box.parent !== "" || !FRAMES.includes(box.kind)) continue;
    const what = pick.about(box, index.get(box.id), view, [], stages);
    const closes = staged.has(box.id) ? undefined : "Close the " + box.kind + " " + box.id;
    same(what.closes, closes, "about of the top-level frame " + box.id + ", closes");
  }
  // The closed stages, and the open ones.
  const shut = layout(view, stages.map((s) => s.id));
  for (const box of shut.boxes.filter((b) => b.kind === "stage")) {
    const s = shut.stages.find((st) => st.id === box.id);
    const kinds = s.nodes.map((id) => view.nodes.find((n) => n.id === id).kind);
    const what = pick.about(box, index.get(box.id), view, [], shut.stages);
    const words = countWords(kinds);
    same([what.look, what.name, what.note, what.holds, what.says, what.closes], ["stage", s.name, "stage", words, "stage " + s.name + ", closed, holds " + words, undefined], "about of the closed stage " + s.id);
  }
  for (const s of stages) {
    const what = pick.aboutStage(s, view);
    same([what.look, what.name, what.note, what.says, what.closes, what.holds], ["stage open", s.name, "stage", "stage " + s.name, "Close the stage " + s.name, undefined], "aboutStage of the open stage " + s.id);
  }
  const place = new Map(Array.from(index.keys()).map((id, i) => [id, i]));
  const at = (box) => (box.kind === "stage" ? place.get(shut.stages.find((s) => s.id === box.id).nodes[0]) : place.get(box.id));
  const ordered = pick.order(shut.boxes, index, shut.stages).map(at);
  if (ordered.some((p, i) => p === undefined || (i > 0 && p < ordered[i - 1]))) fail("YggPick.order with closed stages gives the places " + JSON.stringify(ordered) + ", want the index's order, a stage at its first node");
  return stages.length;
}

// ---- The run.

function main(args) {
  if (args.length !== 3) {
    console.log("usage: node holds.js LAYOUT.JS PICK.JS VIEW.JSON");
    return 2;
  }
  vm.runInThisContext(fs.readFileSync(args[0], "utf8"), { filename: args[0] });
  vm.runInThisContext(fs.readFileSync(args[1], "utf8"), { filename: args[1] });
  const layout = globalThis.YggLayout && globalThis.YggLayout.layout;
  const pick = globalThis.YggPick;
  const missing = ["holds", "frames", "folds", "foldOf", "aboutStage", "order", "levelWords", "level", "wheelScale", "fitWords", "closedIn", "index", "about"].filter((fn) => !pick || typeof pick[fn] !== "function");
  if (typeof layout !== "function" || missing.length > 0) {
    console.log("pick.js sets no globalThis.YggPick with " + missing.join(", "));
    return 1;
  }
  const view = JSON.parse(fs.readFileSync(args[2], "utf8"));
  const before = JSON.stringify(view);
  const want = expected(view);
  let boxes = 0;
  let stages = 0;
  try {
    checkHolds(pick, want);
    checkFrames(pick, view, want);
    boxes = checkClosedBoxes(layout, pick, view, want);
    checkLevels(pick);
    checkLevel(pick);
    checkWheel(pick);
    checkFit(pick);
    checkClosedIn(pick, view, want);
    stages = checkStages(layout, pick, view, want);
  } catch (e) {
    fail("the check throws: " + (e && e.stack ? e.stack : e));
  }
  if (JSON.stringify(view) !== before) fail("the pick changes the view it is given");
  if (broken.length === 0) {
    console.log("ok: " + want.frames.length + " top-level frames, " + want.nodes.length + " nodes and reviewers with their words, " + boxes + " closed boxes, " + stages + " stages");
    return 0;
  }
  for (const rule of broken.slice(0, SHOWN)) console.log(rule);
  if (broken.length > SHOWN) console.log("and " + (broken.length - SHOWN) + " more");
  return 1;
}

process.exitCode = main(process.argv.slice(2));
