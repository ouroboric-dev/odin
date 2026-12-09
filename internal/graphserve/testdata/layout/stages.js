// The checker of the stages of the graph editor's layout: the `stages` of YggLayout.layout(view, closed), the box of
// a closed stage, and that an open stage moves no box. It loads layout.js as a page does, as a plain script, and works
// every rule out again from the view. It prints one line for each broken rule and exits 1 when there is one; with none
// it prints one line that starts with "ok".
//
//   node stages.js LAYOUT.JS VIEW.JSON rule
//   node stages.js LAYOUT.JS VIEW.JSON closed
//   node stages.js LAYOUT.JS VIEW.JSON open DIGESTS.JSON PAD
//   node stages.js LAYOUT.JS digest VIEW.JSON...       prints the digests of the views' open layouts, as JSON
//
// The rule of a stage
//
// - The top level is the view's first list, without the nodes of a kind the layout does not know. It is a row of
//   columns: a node that reviews a node before it in the row (the first of its reviews refs, in the view's order, that
//   names one) is in that node's column; every other node starts a column.
// - Each top-level gate, in the view's order, looks back to the node its first reruns ref names, written or implied.
//   When that node is no top-level node before the gate, or its column comes after the gate's own, the gate makes no
//   stage and joins none. Else it looks back to that node's column: when the node reviews a node before it, the column
//   starts at that one, and so does the stage (ruling A).
// - With no stage yet, or with that column after the last column of the latest stage, a new stage starts at the
//   column, and the gate is its gate. Else the gate joins the latest stage, which then ends at the gate's column if
//   that is further.
// - A stage holds its columns up to the first column of the next stage, and the last stage up to its last column. Its
//   nodes are the nodes of those columns, in the view's order: so a node that reviews a node is in that node's stage,
//   or in none (ruling B).
// - id is the gate's id and "#stage"; name is the gate's id without a "-gate" at its end, or the whole id.
//
// rule. layout(view).stages is that list, in order, each { id, name, gate, nodes, x, y, w, h, closed }, open, with the
// rectangle that holds the boxes of its nodes. Laid out with stages and frames closed, the list is the same, a stage
// is closed when its id is in closed, and the rectangle of a closed stage is its box.
//
// closed. The view is laid out with each stage closed alone, with each stage and the ids of the top-level frames
// among its nodes, with every stage, and with every stage and every top-level frame (the overview of the page).
//
// - A closed stage is one box { id, kind: "stage", x, y, w: 176, h: 64, parent: "", closed: true }, and nothing it
//   holds has a box, a frame among its nodes either, whether that frame's id is in closed or not (ruling D). Every
//   other box of the open layout is there with its kind, parent and size; a top-level frame in no closed stage that
//   is in closed is a closed frame. No two boxes overlap but a box and one that holds it.
// - The top level is still a row: a closed stage is one column where its columns were, every column starts 32 after
//   the one before it, a node that hangs is at its column's x, and a closed stage has its middle on the baseline.
// - The arrows are worked out from the arrows of the open layout: each end that a closed stage holds is the stage's
//   box (and one in a closed frame is the frame's box). An arrow whose two ends are then one box is not there. The
//   arrows that then have the same two ends and kind, of which an end moved, are one, implied only when each was;
//   the others stay as many as they were. A ref that names a stage's id has no arrow. Every arrow starts and ends on
//   the edge of its boxes, in runs that are level or upright.
// - The same is checked on a copy of the view with more refs: for each stage, refs that cross its edge both ways,
//   two of one kind from one node outside to two nodes inside, refs between two nodes inside, and a ref that names
//   the stage's id. A view with a stage and a node outside it must give an arrow that ends at a closed stage.
//
// open. With nothing closed the layout is the layout of the view as it was before stages: width, height, boxes and
// arrows are, as JSON, what DIGESTS.JSON holds for the view's file name: a list of { view, sha256 } (a view made in a
// test has none, and is held by the rest). layout(view), layout(view, []), layout(view, null) give one result. And the mark of an open stage
// keeps clear: the column of an open stage, PAD wider than its rectangle at each side and as high as the map, holds no
// box that is not of the stage's nodes or inside one of them, and the columns of two open stages do not touch. That
// is held with nothing closed, and for each stage with every other stage closed.
"use strict";

const fs = require("fs");
const path = require("path");
const crypto = require("crypto");
const vm = require("vm");

const KNOWN = ["exec", "agent", "merge", "pointer", "publish", "tasks", "init", "grade", "reviewer", "gate", "foreach", "fanout", "loop"];
const FRAMES = ["loop", "foreach", "fanout"];
const BOX_W = 176;
const CLOSED_H = 64;
const GAP = 32;
const SHOWN = 40;

const broken = [];
let where = "";
function fail(rule) {
  broken.push(where + rule);
}

function fields(thing) {
  return Object.keys(thing).sort().join(", ");
}

function name(a) {
  return a.kind + " " + a.from + " -> " + a.to + (a.implied ? " (implied)" : "");
}

// ---- What the view says.

// columnsOf gives the top level as columns: { top, columns, columnOf }. top are the nodes of the row in order;
// columns are lists of indexes of top; columnOf gives the column of an index.
function columnsOf(view) {
  const top = view.nodes.filter((n) => KNOWN.includes(n.kind));
  const columns = [];
  const columnOf = [];
  const byId = new Map(); // an id: the column of the last node of the row with it so far
  top.forEach((n, i) => {
    const reviewed = view.refs.filter((r) => r.kind === "reviews" && r.from === n.id).map((r) => r.to).find((id) => byId.has(id));
    let column = reviewed === undefined ? -1 : byId.get(reviewed);
    if (column < 0) column = columns.push([]) - 1;
    columns[column].push(i);
    columnOf[i] = column;
    byId.set(n.id, column);
  });
  return { top: top, columns: columns, columnOf: columnOf };
}

function stageName(id) {
  return id.endsWith("-gate") && id.length > "-gate".length ? id.slice(0, -"-gate".length) : id;
}

// stagesOf works the stages of a view out by the rule above: { id, name, gate, nodes, first, end }, where first and
// end are the first and the last of its columns.
function stagesOf(view) {
  const row = columnsOf(view);
  const first = new Map();
  row.top.forEach((n, i) => {
    if (!first.has(n.id)) first.set(n.id, i);
  });
  const made = [];
  row.top.forEach((gate, at) => {
    if (gate.kind !== "gate" || first.get(gate.id) !== at) return;
    const ref = view.refs.find((r) => r.kind === "reruns" && r.from === gate.id);
    const back = ref ? first.get(ref.to) : undefined;
    if (back === undefined || back >= at) return;
    const from = row.columnOf[back];
    const to = row.columnOf[at];
    if (from > to) return;
    const latest = made[made.length - 1];
    if (latest && from <= latest.last) latest.last = Math.max(latest.last, to);
    else made.push({ gate: gate.id, first: from, last: to });
  });
  return made.map((s, k) => {
    const end = k + 1 < made.length ? made[k + 1].first - 1 : s.last;
    const held = row.top.filter((n, i) => row.columnOf[i] >= s.first && row.columnOf[i] <= end);
    return { id: s.gate + "#stage", name: stageName(s.gate), gate: s.gate, nodes: held.map((n) => n.id), first: s.first, end: end };
  });
}

// heldIn gives every id of a box that a top-level node holds, at any depth, and those of them a ref may name: the
// nodes of a body, the three boxes of a loop and its reviewers by their session keys.
function heldIn(node, holds, named) {
  if (node.kind === "loop") {
    holds.push(node.id + "#implementer", node.id + "#checks", node.id + "#reviewers");
    for (const r of node.reviewers || []) {
      holds.push(node.id + "-" + r.id);
      named.push(node.id + "-" + r.id);
    }
  }
  if (node.kind !== "foreach" && node.kind !== "fanout") return;
  for (const n of node.body || []) {
    if (!KNOWN.includes(n.kind)) continue;
    holds.push(n.id);
    named.push(n.id);
    heldIn(n, holds, named);
  }
}

// whatStagesHold gives, for each stage, every id of a box it holds and those a ref may name.
function whatStagesHold(view, stages) {
  return stages.map((s) => {
    const holds = [];
    const named = [];
    for (const id of s.nodes) {
      const node = view.nodes.find((n) => n.id === id);
      holds.push(id);
      named.push(id);
      heldIn(node, holds, named);
    }
    return { id: s.id, nodes: s.nodes, holds: holds, named: named, first: s.first, end: s.end };
  });
}

function topFrames(view) {
  return view.nodes.filter((n) => FRAMES.includes(n.kind)).map((n) => {
    const holds = [];
    const named = [];
    heldIn(n, holds, named);
    return { id: n.id, kind: n.kind, holds: holds };
  });
}

// ---- Geometry.

function overlap(a, b) {
  return a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h;
}

function inside(b, p) {
  return b.x >= p.x && b.y >= p.y && b.x + b.w <= p.x + p.w && b.y + b.h <= p.y + p.h;
}

function hull(boxes) {
  const x = Math.min(...boxes.map((b) => b.x));
  const y = Math.min(...boxes.map((b) => b.y));
  return { x: x, y: y, w: Math.max(...boxes.map((b) => b.x + b.w)) - x, h: Math.max(...boxes.map((b) => b.y + b.h)) - y };
}

function byIdOf(result) {
  const byId = new Map();
  for (const b of result.boxes) {
    if (!byId.has(b.id)) byId.set(b.id, b);
  }
  return byId;
}

// topOf gives, for the id of every box of a layout, the id of the top-level box that holds it, itself at the top.
function topOf(result) {
  const byId = byIdOf(result);
  const top = new Map();
  for (const b of byId.values()) {
    let up = b;
    while (up.parent !== "" && byId.has(up.parent)) up = byId.get(up.parent);
    top.set(b.id, up.id);
  }
  return top;
}

// ---- Laying out.

function lay(layout, view, closed) {
  try {
    const got = layout(view, closed);
    if (!got || !Array.isArray(got.stages) || !Array.isArray(got.boxes) || !Array.isArray(got.arrows)) {
      fail("the result has no list of stages, boxes and arrows");
      return null;
    }
    return got;
  } catch (e) {
    fail("layout throws: " + (e && e.stack ? e.stack : e));
    return null;
  }
}

// ---- rule.

function checkStageList(got, want, shut, label) {
  const ids = got.stages.map((s) => s.id);
  if (JSON.stringify(ids) !== JSON.stringify(want.map((s) => s.id))) {
    fail(label + "the stages are " + JSON.stringify(ids) + ", want " + JSON.stringify(want.map((s) => s.id)));
    return;
  }
  const byId = byIdOf(got);
  const top = got.boxes.filter((b) => b.parent === "");
  got.stages.forEach((s, i) => {
    const w = want[i];
    if (fields(s) !== "closed, gate, h, id, name, nodes, w, x, y") fail(label + "the stage " + s.id + " has the fields " + fields(s));
    if (s.name !== w.name || s.gate !== w.gate) fail(label + "the stage " + s.id + " is named " + JSON.stringify(s.name) + " with the gate " + JSON.stringify(s.gate) + ", want " + JSON.stringify(w.name) + " and " + JSON.stringify(w.gate));
    if (JSON.stringify(s.nodes) !== JSON.stringify(w.nodes)) fail(label + "the stage " + s.id + " holds " + JSON.stringify(s.nodes) + ", want " + JSON.stringify(w.nodes));
    if (s.closed !== shut.includes(s.id)) fail(label + "the stage " + s.id + " has closed " + JSON.stringify(s.closed) + ", want " + shut.includes(s.id));
    const at = { x: s.x, y: s.y, w: s.w, h: s.h };
    if (![s.x, s.y, s.w, s.h].every(Number.isInteger)) fail(label + "the stage " + s.id + " is not at whole numbers");
    if (s.closed) {
      const box = byId.get(s.id);
      if (!box || JSON.stringify({ x: box.x, y: box.y, w: box.w, h: box.h }) !== JSON.stringify(at)) fail(label + "the closed stage " + s.id + " is at " + JSON.stringify(at) + ", and its box is not");
      return;
    }
    const own = top.filter((b) => w.nodes.includes(b.id));
    if (own.length === 0) {
      fail(label + "the open stage " + s.id + " has no box of its nodes");
      return;
    }
    if (JSON.stringify(hull(own)) !== JSON.stringify(at)) fail(label + "the open stage " + s.id + " is at " + JSON.stringify(at) + ", want the rectangle of its boxes, " + JSON.stringify(hull(own)));
  });
}

function checkRule(layout, view) {
  const want = stagesOf(view);
  const seen = new Set();
  for (const s of want) {
    for (const id of s.nodes) {
      if (seen.has(id)) fail("the rule of the checker puts " + id + " in two stages");
      seen.add(id);
    }
  }
  const frames = topFrames(view).map((f) => f.id);
  const closings = [[], frames];
  for (const s of want) closings.push([s.id]);
  if (want.length > 0) closings.push(want.map((s) => s.id), want.map((s) => s.id).concat(frames));
  for (const shut of closings) {
    const got = lay(layout, view, shut);
    if (got) checkStageList(got, want, shut, shut.length === 0 ? "" : "closed " + shut.join(", ") + ": ");
  }
  const total = want.reduce((n, s) => n + s.nodes.length, 0);
  return "ok: " + want.length + " stages, " + total + " nodes in them, " + closings.length + " closings";
}

// ---- closed.

// rowOf gives the top level of a closing as the checker expects it: for each column the ids of its boxes, a closed
// stage as one column with its id, in place of its columns.
function rowOf(view, stages, shutStages) {
  const row = columnsOf(view);
  const columns = [];
  row.columns.forEach((column, c) => {
    const s = stages.find((st) => shutStages.includes(st.id) && c >= st.first && c <= st.end);
    if (!s) columns.push(column.map((i) => row.top[i].id));
    else if (c === s.first) columns.push([s.id]);
  });
  return columns;
}

function checkBoxes(view, open, got, stages, frames, shut) {
  const shutStages = stages.filter((s) => shut.includes(s.id));
  const gone = new Set(shutStages.flatMap((s) => s.holds));
  const shutFrames = frames.filter((f) => shut.includes(f.id) && !gone.has(f.id));
  for (const f of shutFrames) for (const id of f.holds) gone.add(id);
  const byId = byIdOf(got);
  for (const s of shutStages) {
    const b = byId.get(s.id);
    if (!b) {
      fail("no box for the closed stage " + s.id);
      continue;
    }
    if (fields(b) !== "closed, h, id, kind, parent, w, x, y") fail("the closed stage " + s.id + " has the fields " + fields(b));
    if (b.kind !== "stage" || b.parent !== "" || b.closed !== true) fail("the closed stage " + s.id + " is a " + b.kind + " in " + JSON.stringify(b.parent) + " with closed " + b.closed + ", want a stage at the top level, closed");
    if (b.w !== BOX_W || b.h !== CLOSED_H) fail("the closed stage " + s.id + " is " + b.w + " by " + b.h + ", want " + BOX_W + " by " + CLOSED_H);
  }
  for (const f of shutFrames) {
    const b = byId.get(f.id);
    if (!b || b.closed !== true || b.kind !== f.kind) fail("the top-level frame " + f.id + " is in closed and in no closed stage, and has no closed box");
  }
  for (const b of got.boxes) {
    if (gone.has(b.id)) fail("box " + b.id + " is there, and a closed stage or frame holds it");
  }
  let kept = 0;
  for (const was of open.boxes) {
    if (gone.has(was.id) || shutFrames.some((f) => f.id === was.id)) continue;
    kept++;
    const b = byId.get(was.id);
    if (!b) fail("no box for " + was.id + ", which nothing closed holds");
    else if (b.closed !== undefined || b.kind !== was.kind || b.parent !== was.parent || b.w !== was.w || b.h !== was.h) {
      fail("box " + b.id + " is a " + b.kind + " in " + JSON.stringify(b.parent) + ", " + b.w + " by " + b.h + "; open it is a " + was.kind + " in " + JSON.stringify(was.parent) + ", " + was.w + " by " + was.h);
    }
  }
  const want = kept + shutStages.length + shutFrames.length;
  if (got.boxes.length !== want) fail("the result has " + got.boxes.length + " boxes, want " + want);
  const boxes = got.boxes;
  for (let i = 0; i < boxes.length; i++) {
    const up = byId.get(boxes[i].parent);
    if (up && !inside(boxes[i], up)) fail("box " + boxes[i].id + " is not inside " + up.id);
    for (let j = i + 1; j < boxes.length; j++) {
      if (!overlap(boxes[i], boxes[j])) continue;
      const holds = (a, b) => {
        for (let p = byId.get(b.parent); p; p = byId.get(p.parent)) if (p === a) return true;
        return false;
      };
      if (!holds(boxes[i], boxes[j]) && !holds(boxes[j], boxes[i])) fail("boxes " + boxes[i].id + " and " + boxes[j].id + " overlap");
    }
  }
  // The row.
  let x = 0;
  let line = null;
  for (const column of rowOf(view, stages, shutStages.map((s) => s.id))) {
    const cells = column.map((id) => byId.get(id)).filter(Boolean);
    if (cells.length === 0) continue;
    if (cells[0].x !== x) fail("the column of " + cells[0].id + " is at x " + cells[0].x + ", want " + x + ": 32 after the column before it");
    for (const c of cells.slice(1)) if (c.x !== cells[0].x) fail(c.id + " hangs under " + cells[0].id + " and is at x " + c.x + ", not " + cells[0].x);
    const head = cells[0];
    if (head.kind === "stage" || head.closed || head.kind === "gate" || !FRAMES.includes(head.kind)) {
      const mid = head.y + head.h / 2;
      if (line === null) line = mid;
      else if (mid !== line) fail(head.id + " has its middle at " + mid + ", and the row's baseline is at " + line);
    }
    x = Math.max(...cells.map((c) => c.x + c.w)) + GAP;
  }
  return gone;
}

// wanted works the arrows of a closing out from those of the open layout.
function wanted(open, endOf) {
  const top = topOf(open);
  const end = (id) => endOf(id, top.get(id));
  const want = { arrows: [], moved: 0, merged: 0, dropped: 0 };
  const ended = [];
  const one = new Set();
  for (const a of open.arrows) {
    const from = end(a.from);
    const to = end(a.to);
    if (from === to) {
      want.dropped++;
      continue;
    }
    const key = JSON.stringify([a.kind, from, to]);
    if (from !== a.from || to !== a.to) one.add(key);
    ended.push({ key: key, from: from, to: to, kind: a.kind, implied: a.implied });
  }
  const made = new Map();
  for (const e of ended) {
    const same = made.get(e.key);
    if (same) {
      same.implied = same.implied && e.implied;
      want.merged++;
      continue;
    }
    const arrow = { from: e.from, to: e.to, kind: e.kind, implied: e.implied };
    want.arrows.push(arrow);
    if (!one.has(e.key)) continue;
    made.set(e.key, arrow);
    want.moved++;
  }
  return want;
}

function onEdge(p, b) {
  if (b.kind === "gate") {
    const mx = b.x + b.w / 2;
    const my = b.y + b.h / 2;
    return (p.x === mx && (p.y === b.y || p.y === b.y + b.h)) || (p.y === my && (p.x === b.x || p.x === b.x + b.w));
  }
  const inX = p.x >= b.x && p.x <= b.x + b.w;
  const inY = p.y >= b.y && p.y <= b.y + b.h;
  return ((p.x === b.x || p.x === b.x + b.w) && inY) || ((p.y === b.y || p.y === b.y + b.h) && inX);
}

function checkArrows(got, want) {
  const byId = byIdOf(got);
  const left = new Map();
  for (const w of want.arrows) left.set(name(w), (left.get(name(w)) || 0) + 1);
  for (const a of got.arrows) {
    if (!byId.has(a.from) || !byId.has(a.to)) fail("arrow " + name(a) + " has an end with no box");
    if (!left.get(name(a))) fail("arrow " + name(a) + " is not an arrow of the open layout with its ends at what is closed, or is there too often");
    else left.set(name(a), left.get(name(a)) - 1);
    const from = byId.get(a.from);
    const to = byId.get(a.to);
    const pts = a.points;
    if (!from || !to || !Array.isArray(pts) || pts.length < 2) continue;
    if (!onEdge(pts[0], from)) fail("arrow " + name(a) + " does not start on the edge of " + a.from);
    if (!onEdge(pts[pts.length - 1], to)) fail("arrow " + name(a) + " does not end on the edge of " + a.to);
    for (let i = 1; i < pts.length; i++) {
      if (pts[i].x !== pts[i - 1].x && pts[i].y !== pts[i - 1].y) fail("arrow " + name(a) + " has a run that is neither level nor upright");
    }
  }
  for (const [n, count] of left) if (count > 0) fail("no arrow " + n);
}

// probed is a copy of the view with more refs for each stage, which change no column and no stage: no reruns, and
// reviews only to and from a stage's id, which no cell of the open row has.
function probed(view, stages) {
  const more = JSON.parse(JSON.stringify(view));
  const ids = view.nodes.filter((n) => KNOWN.includes(n.kind)).map((n) => n.id);
  for (const s of stages) {
    const out = ids.find((id) => !s.holds.includes(id));
    const first = s.named[0];
    const last = s.named[s.named.length - 1];
    if (!out) continue;
    more.refs.push({ from: out, to: first, kind: "back_to" }, { from: first, to: out, kind: "deviation_from" });
    more.refs.push({ from: last, to: out, kind: "over", implied: true }, { from: first, to: out, kind: "over", implied: true });
    // A stage is no node: refs that name its id have no arrow, of kinds no other ref here has, so none hides them.
    more.refs.push({ from: out, to: s.id, kind: "reviews" }, { from: s.id, to: out, kind: "reviews" });
    if (last !== first) more.refs.push({ from: first, to: last, kind: "deviation_from" }, { from: out, to: last, kind: "back_to", implied: true });
  }
  const outside = ids.filter((id) => !stages.some((s) => s.holds.includes(id)));
  if (outside.length > 1) more.refs.push({ from: outside[0], to: outside[outside.length - 1], kind: "deviation_from" }, { from: outside[0], to: outside[outside.length - 1], kind: "deviation_from" });
  return more;
}

function checkClosed(layout, view) {
  const stages = whatStagesHold(view, stagesOf(view));
  const frames = topFrames(view);
  if (stages.length === 0) {
    const got = lay(layout, view, frames.map((f) => f.id));
    if (got && got.stages.length > 0) fail("the view has no stage, and the layout gives " + got.stages.length);
    return "ok: 0 stages, nothing to close";
  }
  const closings = [];
  for (const s of stages) {
    closings.push([s.id]);
    const inner = frames.filter((f) => s.nodes.includes(f.id)).map((f) => f.id);
    if (inner.length > 0) closings.push([s.id].concat(inner));
  }
  if (stages.length > 1) closings.push(stages.map((s) => s.id));
  closings.push(stages.map((s) => s.id).concat(frames.map((f) => f.id)));
  const total = { moved: 0, merged: 0, dropped: 0 };
  for (const [label, v] of [["", view], ["with more refs, ", probed(view, stages)]]) {
    const open = lay(layout, v, []);
    if (!open) continue;
    for (const shut of closings) {
      where = label + "closed " + shut.join(", ") + ": ";
      const got = lay(layout, v, shut);
      if (!got) continue;
      if (JSON.stringify(layout(v, shut.slice().reverse())) !== JSON.stringify(got)) fail("layout gives another result for the same ids in another order");
      checkBoxes(v, open, got, stages, frames, shut);
      const shutStages = stages.filter((s) => shut.includes(s.id));
      const endOf = (id, top) => {
        const s = shutStages.find((st) => st.nodes.includes(top));
        if (s) return s.id;
        return shut.includes(top) && FRAMES.includes((v.nodes.find((n) => n.id === top) || {}).kind) ? top : id;
      };
      const want = wanted(open, endOf);
      checkArrows(got, want);
      if (label === "") continue;
      for (const key of Object.keys(total)) total[key] += want[key];
    }
  }
  where = "";
  const some = stages.some((s) => view.nodes.some((n) => KNOWN.includes(n.kind) && !s.holds.includes(n.id)));
  if (some && total.moved === 0) fail("no arrow of any closing ends at a closed stage: the check had nothing to hold");
  return "ok: " + stages.length + " stages, " + closings.length + " closings, " + total.moved + " arrows end at a closed stage, " + total.merged + " became one with another, " + total.dropped + " stayed inside";
}

// ---- open.

function digestOf(result) {
  const before = { width: result.width, height: result.height, boxes: result.boxes, arrows: result.arrows };
  return crypto.createHash("sha256").update(JSON.stringify(before)).digest("hex");
}

function checkColumns(got, pad, label) {
  const top = topOf(got);
  const open = got.stages.filter((s) => !s.closed);
  for (const s of open) {
    const column = { x: s.x - pad, y: -1e9, w: s.w + 2 * pad, h: 2e9 };
    for (const b of got.boxes) {
      if (s.nodes.includes(top.get(b.id))) continue;
      if (overlap(column, b)) fail(label + "the column of the open stage " + s.id + " holds the box " + b.id + ", which is not the stage's");
    }
  }
  for (let i = 0; i < open.length; i++) {
    for (let j = i + 1; j < open.length; j++) {
      const a = open[i];
      const b = open[j];
      if (a.x - pad <= b.x + b.w + pad && b.x - pad <= a.x + a.w + pad) fail(label + "the columns of the open stages " + a.id + " and " + b.id + " touch");
    }
  }
  return open.length;
}

function checkOpen(layout, view, digests, pad, file) {
  const got = lay(layout, view, []);
  if (!got) return "";
  const text = JSON.stringify(got);
  for (const [label, closed] of [["undefined", undefined], ["null", null], ["an id of nothing", ["no-such-node"]]]) {
    if (JSON.stringify(layout(view, closed)) !== text) fail("with " + label + " the result is not the layout with nothing closed");
  }
  const base = path.basename(file);
  let compared = "no digest, a view made in a test";
  if (digests[base] !== undefined) {
    if (digestOf(got) !== digests[base]) fail("with nothing closed, the width, the height, the boxes and the arrows are not what they were before stages");
    compared = "as before stages";
  }
  for (const s of got.stages) if (s.closed) fail("the stage " + s.id + " is closed, and nothing was closed");
  let marks = checkColumns(got, pad, "");
  for (const s of got.stages) {
    const others = got.stages.filter((o) => o !== s).map((o) => o.id);
    const one = lay(layout, view, others);
    if (one) marks += checkColumns(one, pad, "the stage " + s.id + " open alone: ");
  }
  return "ok: " + got.stages.length + " stages, the layout " + compared + ", " + marks + " open stages keep clear by " + pad;
}

// ---- The run.

function main(args) {
  if (args[1] === "digest") {
    vm.runInThisContext(fs.readFileSync(args[0], "utf8"), { filename: args[0] });
    const out = args.slice(2).map((file) => ({ view: path.basename(file), sha256: digestOf(globalThis.YggLayout.layout(JSON.parse(fs.readFileSync(file, "utf8")))) }));
    console.log(JSON.stringify(out, null, 2));
    return 0;
  }
  const modes = ["rule", "closed", "open"];
  if (args.length < 3 || !modes.includes(args[2]) || (args[2] === "open" && args.length !== 5)) {
    console.log("usage: node stages.js LAYOUT.JS VIEW.JSON rule|closed|open [DIGESTS.JSON PAD]");
    return 2;
  }
  vm.runInThisContext(fs.readFileSync(args[0], "utf8"), { filename: args[0] });
  const layout = globalThis.YggLayout && globalThis.YggLayout.layout;
  if (typeof layout !== "function") {
    console.log("layout.js sets no globalThis.YggLayout.layout");
    return 1;
  }
  const view = JSON.parse(fs.readFileSync(args[1], "utf8"));
  const before = JSON.stringify(view);
  let ok = "";
  if (args[2] === "rule") ok = checkRule(layout, view);
  if (args[2] === "closed") ok = checkClosed(layout, view);
  if (args[2] === "open") {
    const digests = Object.fromEntries(JSON.parse(fs.readFileSync(args[3], "utf8")).map((d) => [d.view, d.sha256]));
    ok = checkOpen(layout, view, digests, Number(args[4]), args[1]);
  }
  if (JSON.stringify(view) !== before) fail("layout changes the view it is given");
  if (broken.length === 0) {
    console.log(ok);
    return 0;
  }
  for (const rule of broken.slice(0, SHOWN)) console.log(rule);
  if (broken.length > SHOWN) console.log("and " + (broken.length - SHOWN) + " more");
  return 1;
}

process.exitCode = main(process.argv.slice(2));
