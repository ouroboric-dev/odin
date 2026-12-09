// The checker of the two levels of the graph editor's layout: YggLayout.layout(view, closed), where closed names
// the top-level frames to draw as one box. It loads layout.js as a page does, as a plain script, and works every rule
// out again from the view and from the layout of the same view with every frame open, which run.js holds. It prints
// one line for each broken rule and exits 1 when there is one; with none it prints one line that starts with "ok".
//
//   node closed.js LAYOUT.JS VIEW.JSON boxes|arrows|as-before
//
// A top-level frame is a node of the view's first list whose kind is loop, foreach or fanout. What it holds is every
// node of its body at every depth, and of each loop (itself, or one it holds) the three inner boxes and the
// reviewers, by their session keys.
//
// boxes. The view is laid out with each top-level frame closed alone, and with all of them closed.
//
// - A closed frame is one box { id, kind, x, y, w: 176, h: 64, parent: "", closed: true }, and nothing it holds has
//   a box. Every other box of the open layout is there, with its fields, kind, parent and size, and no box else.
// - No two boxes overlap, but a box and one that holds it. A box lies inside the box that holds it.
// - The top level is a row as before: left to right in the view's order, 32 apart; a node that reviews one before
//   it hangs under that one's column. A closed frame has its middle on the row's baseline, as a plain box has.
// - The map starts at 0, 0, its width and height are its far corner, and every number is whole.
// - The result is the same on a second run, for closed in another order, and with ids in closed that are no
//   top-level frame. The view and the list are not changed.
//
// arrows. The same closings, on the view and on a copy of it with more refs: for each top-level frame, refs that
// cross its edge both ways, two of one kind from one node outside to two nodes inside and one more to the frame
// itself, and refs between two nodes inside; and two refs that are the same between two nodes of the top level. The arrows are worked out from the arrows of the open layout: each end that is inside a closed frame is
// that frame's box.
//
// - No arrow has an end that is no box of the result, so none names what a closed frame holds.
// - An arrow that crossed the edge of a closed frame has its counterpart: an arrow of its kind between the frame's
//   box and its other end. An arrow with both ends in one closed frame, or between a closed frame and what it holds,
//   is not there. An arrow that touches no closed frame is there as it was. A ref that is no arrow with every frame
//   open is none with a frame closed: the copy has, in each body, a node of a kind the layout does not know.
// - Arrows that become the same arrow are one: when an end of an arrow moved to a closed frame, every arrow with
//   its two ends and its kind is one arrow with it, in whatever order the view has them, and that one is implied
//   only when each of them was. Arrows that were the same with every frame open, none of which moved, stay as many.
// - An arrow goes from the edge of its from box to the edge of its to box, in runs that are level or upright, and
//   through neither, and no two arrows have the same points.
// - The result is the same on a second run and for closed in another order.
//
// as-before. With no closed, with an empty list, with undefined, with null, and with ids that are no top-level
// frame (an unknown id, a node that is no frame, what a frame holds), the result is the layout of the view, whole,
// and no box has a field more. And closing a top-level frame does change it: the layout reads the list.
"use strict";

const fs = require("fs");
const vm = require("vm");

const BOX_W = 176; // a closed frame's box
const CLOSED_H = 64;
const GAP = 32; // between siblings
const FRAMES = ["loop", "foreach", "fanout"];
const SHOWN = 40; // broken rules printed at most

const broken = [];
let where = "";
function fail(rule) {
  broken.push(where + rule);
}

function whole(...numbers) {
  return numbers.every(Number.isInteger);
}

function fields(thing) {
  return Object.keys(thing).sort().join(", ");
}

function name(a) {
  return a.kind + " " + a.from + " -> " + a.to + (a.implied ? " (implied)" : "");
}

// ---- What the view says.

// framesOf gives the top-level frames of a view: { id, kind, holds, named }. holds are the ids of every box it
// holds; named are those of them a ref can name, a node or a reviewer by its session key.
function framesOf(view) {
  function inLoop(n, holds, named) {
    holds.push(n.id + "#implementer", n.id + "#checks", n.id + "#reviewers");
    for (const r of n.reviewers || []) {
      holds.push(n.id + "-" + r.id);
      named.push(n.id + "-" + r.id);
    }
  }
  function walk(nodes, holds, named) {
    for (const n of nodes || []) {
      holds.push(n.id);
      named.push(n.id);
      if (n.kind === "loop") inLoop(n, holds, named);
      if (n.kind === "foreach" || n.kind === "fanout") walk(n.body, holds, named);
    }
  }
  return view.nodes.filter((n) => FRAMES.includes(n.kind)).map((n) => {
    const frame = { id: n.id, kind: n.kind, holds: [], named: [] };
    if (n.kind === "loop") inLoop(n, frame.holds, frame.named);
    else walk(n.body, frame.holds, frame.named);
    return frame;
  });
}

// closings are the lists of frames to close: each one alone, and all of them when there is more than one.
function closings(frames) {
  const lists = frames.map((f) => [f.id]);
  if (frames.length > 1) lists.push(frames.map((f) => f.id));
  return lists;
}

// noFrames are ids that are no top-level frame: an id of no node, a top-level node that is no frame, and what the
// frames hold.
function noFrames(view, frames) {
  const plain = view.nodes.filter((n) => !FRAMES.includes(n.kind)).map((n) => n.id);
  return ["no-such-node", ""].concat(plain.slice(0, 2), frames.flatMap((f) => f.holds));
}

function byIdOf(result) {
  const byId = new Map();
  for (const b of result.boxes) {
    if (byId.has(b.id)) fail("box " + b.id + " is there twice");
    else byId.set(b.id, b);
  }
  return byId;
}

// ---- boxes.

function overlap(a, b) {
  return a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h;
}

function inside(b, p) {
  return b.x >= p.x && b.y >= p.y && b.x + b.w <= p.x + p.w && b.y + b.h <= p.y + p.h;
}

// holder says whether box a holds box b, at any depth.
function holder(a, b, byId) {
  for (let up = byId.get(b.parent); up; up = byId.get(up.parent)) {
    if (up === a) return true;
  }
  return false;
}

function checkBoxList(open, got, frames, shut) {
  const byId = byIdOf(got);
  const gone = new Set(frames.filter((f) => shut.includes(f.id)).flatMap((f) => f.holds));
  for (const f of frames.filter((f) => shut.includes(f.id))) {
    const b = byId.get(f.id);
    if (!b) {
      fail("no box for the closed frame " + f.id);
      continue;
    }
    if (fields(b) !== "closed, h, id, kind, parent, w, x, y") fail("the closed frame " + f.id + " has the fields " + fields(b));
    if (b.closed !== true) fail("the closed frame " + f.id + " has closed " + JSON.stringify(b.closed) + ", want true");
    if (b.kind !== f.kind || b.parent !== "") fail("the closed frame " + f.id + " is a " + b.kind + " in " + JSON.stringify(b.parent) + ", want a " + f.kind + " at the top level");
    if (b.w !== BOX_W || b.h !== CLOSED_H) fail("the closed frame " + f.id + " is " + b.w + " by " + b.h + ", want " + BOX_W + " by " + CLOSED_H);
  }
  for (const b of got.boxes) {
    if (gone.has(b.id)) fail("box " + b.id + " is there, and the frame that holds it is closed");
    if (gone.has(b.parent) || shut.includes(b.parent)) fail("box " + b.id + " is in " + b.parent + ", which is closed or in a closed frame");
  }
  let kept = 0;
  for (const was of open.boxes) {
    if (gone.has(was.id) || shut.includes(was.id)) continue;
    kept++;
    const b = byId.get(was.id);
    if (!b) fail("no box for " + was.id + ", which no closed frame holds");
    else if (fields(b) !== "h, id, kind, parent, w, x, y") fail("box " + b.id + " has the fields " + fields(b));
    else if (b.kind !== was.kind || b.parent !== was.parent || b.w !== was.w || b.h !== was.h) {
      fail("box " + b.id + " is a " + b.kind + " in " + JSON.stringify(b.parent) + ", " + b.w + " by " + b.h + "; with every frame open it is a " + was.kind + " in " + JSON.stringify(was.parent) + ", " + was.w + " by " + was.h);
    }
  }
  if (got.boxes.length !== kept + shut.length) fail("the result has " + got.boxes.length + " boxes, want " + (kept + shut.length) + ": what no closed frame holds, and a box for each closed frame");
  for (const b of got.boxes) {
    if (!whole(b.x, b.y, b.w, b.h)) fail("box " + b.id + " is not at whole numbers");
  }
  return byId;
}

function checkNoOverlap(got, byId) {
  const boxes = got.boxes;
  for (let i = 0; i < boxes.length; i++) {
    const up = byId.get(boxes[i].parent);
    if (up && !inside(boxes[i], up)) fail("box " + boxes[i].id + " is not inside " + up.id);
    for (let j = i + 1; j < boxes.length; j++) {
      if (!overlap(boxes[i], boxes[j])) continue;
      if (holder(boxes[i], boxes[j], byId) || holder(boxes[j], boxes[i], byId)) continue;
      fail("boxes " + boxes[i].id + " and " + boxes[j].id + " overlap");
    }
  }
}

// The node the box at ids[i] hangs under: the first node it reviews that is in its row and before it.
function hangsUnder(view, ids, i) {
  const before = ids.slice(0, i);
  const ref = view.refs.find((r) => r.kind === "reviews" && r.from === ids[i] && before.includes(r.to));
  return ref ? ref.to : "";
}

// The top level is a row. The baseline runs through the middle of a closed frame, of a plain box and of a gate; a
// frame that is open sits on it as it does with every frame open.
function checkTopRow(view, open, byId) {
  const ids = view.nodes.map((n) => n.id);
  const was = new Map(open.boxes.filter((b) => b.parent === "").map((b) => [b.id, b]));
  const seen = [];
  let line = null; // the baseline, from the first box whose middle is on it
  let wasLine = null;
  const frames = [];
  for (let i = 0; i < ids.length; i++) {
    const b = byId.get(ids[i]);
    if (!b || b.parent !== "") continue;
    const target = byId.get(hangsUnder(view, ids, i));
    if (target) {
      const column = seen.filter((s) => s.x === target.x);
      const under = Math.max(...column.map((s) => s.y + s.h)) + GAP;
      if (b.x !== target.x) fail(b.id + " reviews " + target.id + " and is at x " + b.x + ", not its " + target.x);
      if (b.y !== under) fail(b.id + " is at y " + b.y + ", want " + under + ": a gap of " + GAP + " under its column");
    } else {
      const x = seen.length > 0 ? Math.max(...seen.map((s) => s.x + s.w)) + GAP : 0;
      if (b.x !== x) fail(b.id + " is at x " + b.x + ", want " + x + ": a gap of " + GAP + " after what comes before it");
      if (FRAMES.includes(b.kind) && !b.closed) {
        frames.push(b);
      } else {
        const at = b.y + b.h / 2;
        if (line === null) line = at;
        if (at !== line) fail(b.id + " has its middle at y " + at + ", and its row's baseline is at " + line);
        if (!b.closed && wasLine === null) wasLine = was.get(b.id).y + was.get(b.id).h / 2;
      }
    }
    seen.push(b);
  }
  for (const f of frames) {
    if (line === null || wasLine === null) continue;
    if (f.y - line !== was.get(f.id).y - wasLine) fail("the open frame " + f.id + " is " + (f.y - line) + " from the baseline, and " + (was.get(f.id).y - wasLine) + " with every frame open");
  }
}

function checkArea(result) {
  if (!whole(result.width, result.height)) fail("width and height are not whole numbers");
  const points = result.arrows.flatMap((a) => (Array.isArray(a.points) ? a.points : []));
  const xs = result.boxes.flatMap((b) => [b.x, b.x + b.w]).concat(points.map((p) => p.x));
  const ys = result.boxes.flatMap((b) => [b.y, b.y + b.h]).concat(points.map((p) => p.y));
  if (Math.min(...xs) !== 0 || Math.min(...ys) !== 0) fail("the map starts at " + [Math.min(...xs), Math.min(...ys)] + ", want 0,0");
  if (Math.max(...xs) !== result.width) fail("width is " + result.width + ", and the map reaches " + Math.max(...xs));
  if (Math.max(...ys) !== result.height) fail("height is " + result.height + ", and the map reaches " + Math.max(...ys));
}

// lay lays a view out with a list of frames closed, and holds what is true of every such call: the result's
// shape, that a second run and another order give the same, and that nothing given is changed.
function lay(layout, view, shut) {
  const before = JSON.stringify(view);
  const list = shut.slice();
  let got;
  try {
    got = layout(view, list);
  } catch (e) {
    fail("layout throws: " + (e && e.stack ? e.stack : e));
    return null;
  }
  const shape = got && Object.keys(got).sort().join(",");
  if (shape !== "arrows,boxes,height,stages,width" || !Array.isArray(got.boxes) || !Array.isArray(got.arrows)) {
    fail("the result is not {width, height, boxes, arrows}");
    return null;
  }
  const text = JSON.stringify(got);
  if (JSON.stringify(layout(view, list)) !== text) fail("layout gives two results for one view and one list");
  if (JSON.stringify(layout(view, shut.slice().reverse())) !== text) fail("layout gives another result for the same frames in another order");
  if (JSON.stringify(layout(view, shut.concat(shut))) !== text) fail("layout gives another result when a frame is named twice");
  if (JSON.stringify(view) !== before) fail("layout changes the view it is given");
  if (JSON.stringify(list) !== JSON.stringify(shut)) fail("layout changes the list it is given");
  return got;
}

function checkBoxes(layout, view) {
  const frames = framesOf(view);
  const open = layout(view);
  const others = noFrames(view, frames);
  for (const shut of closings(frames)) {
    where = "closed " + shut.join(", ") + ": ";
    const got = lay(layout, view, shut);
    if (!got) continue;
    const byId = checkBoxList(open, got, frames, shut);
    checkNoOverlap(got, byId);
    checkTopRow(view, open, byId);
    checkArea(got);
    if (JSON.stringify(layout(view, others.concat(shut, others))) !== JSON.stringify(got)) fail("ids that are no top-level frame change the result");
  }
  where = "";
  return "ok: " + frames.length + " top-level frames, " + closings(frames).length + " closings, " + open.boxes.length + " boxes with every frame open";
}

// ---- arrows.

// topOf gives, for the id of every box of the open layout, the id of the top-level box that holds it, itself for a
// box of the top level.
function topOf(open) {
  const byId = new Map();
  for (const b of open.boxes) if (!byId.has(b.id)) byId.set(b.id, b);
  const top = new Map();
  for (const b of byId.values()) {
    let up = b;
    while (up.parent !== "" && byId.has(up.parent)) up = byId.get(up.parent);
    top.set(b.id, up.id);
  }
  return top;
}

// wanted works out the arrows of a closing from the arrows of the open layout: { arrows, crossed, moved, merged,
// dropped }. Each arrow has its ends at the closed frames. The arrows of two ends and a kind are one arrow when an
// end of any of them moved, and that one is implied only when each is; else they are as many as they were.
function wanted(open, shut) {
  const top = topOf(open);
  const end = (id) => (shut.includes(top.get(id)) ? top.get(id) : id);
  const want = { arrows: [], crossed: [], moved: 0, merged: 0, dropped: 0 };
  const ended = [];
  const one = new Set(); // the two ends and the kind of every arrow an end of which moved
  for (const a of open.arrows) {
    const from = end(a.from);
    const to = end(a.to);
    if (from === to) {
      want.dropped++;
      continue;
    }
    const key = JSON.stringify([a.kind, from, to]);
    if (from !== a.from || to !== a.to) {
      one.add(key);
      want.crossed.push({ was: a, from: from, to: to });
    }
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
  const inX = p.x >= b.x && p.x <= b.x + b.w;
  const inY = p.y >= b.y && p.y <= b.y + b.h;
  return ((p.x === b.x || p.x === b.x + b.w) && inY) || ((p.y === b.y || p.y === b.y + b.h) && inX);
}

function onDiamond(p, b) {
  const midX = b.x + b.w / 2;
  const midY = b.y + b.h / 2;
  return (p.x === midX && (p.y === b.y || p.y === b.y + b.h)) || (p.y === midY && (p.x === b.x || p.x === b.x + b.w));
}

function through(p, q, b) {
  const left = Math.min(p.x, q.x);
  const right = Math.max(p.x, q.x);
  const top = Math.min(p.y, q.y);
  const bottom = Math.max(p.y, q.y);
  if (left === right) return left > b.x && left < b.x + b.w && top < b.y + b.h && bottom > b.y;
  return top > b.y && top < b.y + b.h && left < b.x + b.w && right > b.x;
}

function checkPaths(got, byId) {
  const paths = new Map();
  for (const a of got.arrows) {
    if (fields(a) !== "from, implied, kind, points, to") fail("arrow " + name(a) + " has the fields " + fields(a));
    const pts = a.points;
    const from = byId.get(a.from);
    const to = byId.get(a.to);
    if (!from || !to) continue; // said by checkArrowList
    if (!Array.isArray(pts) || pts.length < 2 || !pts.every((p) => p && whole(p.x, p.y))) {
      fail("arrow " + name(a) + " has no two points at whole numbers");
      continue;
    }
    const meets = (p, b) => (b.kind === "gate" ? onDiamond(p, b) : onEdge(p, b));
    if (!meets(pts[0], from)) fail("arrow " + name(a) + " does not start on the edge of " + a.from);
    if (!meets(pts[pts.length - 1], to)) fail("arrow " + name(a) + " does not end on the edge of " + a.to);
    const apart = !inside(from, to) && !inside(to, from);
    for (let i = 1; i < pts.length; i++) {
      if (pts[i].x !== pts[i - 1].x && pts[i].y !== pts[i - 1].y) fail("arrow " + name(a) + " has a run that is neither level nor upright");
      else if (apart && (through(pts[i - 1], pts[i], from) || through(pts[i - 1], pts[i], to))) fail("arrow " + name(a) + " runs through a box it joins");
    }
    const path = JSON.stringify(pts);
    if (paths.has(path)) fail("arrows " + name(paths.get(path)) + " and " + name(a) + " have the same points");
    else paths.set(path, a);
  }
}

function checkArrowList(got, want, byId, frames, shut) {
  const gone = new Set(frames.filter((f) => shut.includes(f.id)).flatMap((f) => f.holds));
  for (const a of got.arrows) {
    for (const id of [a.from, a.to]) {
      if (gone.has(id)) fail("arrow " + name(a) + " has an end in a closed frame: " + id);
      else if (!byId.has(id)) fail("arrow " + name(a) + " has an end with no box: " + id);
    }
    if (a.from === a.to) fail("arrow " + name(a) + " goes from a box to itself");
  }
  for (const c of want.crossed) {
    if (!got.arrows.some((a) => a.kind === c.was.kind && a.from === c.from && a.to === c.to)) {
      fail("arrow " + name(c.was) + " crossed the edge of a closed frame, and no arrow " + c.was.kind + " " + c.from + " -> " + c.to + " stands for it");
    }
  }
  const left = new Map();
  for (const w of want.arrows) left.set(name(w), (left.get(name(w)) || 0) + 1);
  const seen = new Map();
  for (const a of got.arrows) {
    const key = JSON.stringify([a.kind, a.from, a.to]);
    seen.set(key, (seen.get(key) || 0) + 1);
    if (!left.get(name(a))) fail("arrow " + name(a) + " is not an arrow of the open layout with its ends at the closed frames, or is there too often");
    else left.set(name(a), left.get(name(a)) - 1);
  }
  for (const [n, count] of left) if (count > 0) fail("no arrow " + n);
  for (const [key, count] of seen) {
    const [kind, from, to] = JSON.parse(key);
    const most = want.arrows.filter((w) => w.kind === kind && w.from === from && w.to === to).length;
    if (count > 1 && count > most) fail("the arrow " + kind + " " + from + " -> " + to + " is there " + count + " times");
  }
}

// probed is a copy of the view with more refs: for each top-level frame that holds something a ref can name, refs
// that cross its edge both ways, two of one kind that end in it from one node outside, and refs that stay in it.
function probed(view, frames) {
  const more = JSON.parse(JSON.stringify(view));
  for (const f of frames) {
    const out = view.nodes.map((n) => n.id).find((id) => id !== f.id);
    const first = f.named[0];
    const last = f.named[f.named.length - 1];
    if (!out || !first) continue;
    // Twice from the frame itself, then once from inside it: the three are one arrow when the frame is closed.
    more.refs.push({ from: f.id, to: out, kind: "deviation_from" }, { from: f.id, to: out, kind: "deviation_from" });
    more.refs.push({ from: out, to: first, kind: "back_to" }, { from: first, to: out, kind: "deviation_from" }, { from: f.id, to: first, kind: "over" });
    more.refs.push({ from: out, to: f.id, kind: "back_to" }); // to the frame itself: one with the ref before it, when closed
    more.refs.push({ from: first, to: out, kind: "back_to" }); // the other way: an arrow of its own
    // A node of a kind the layout does not know has no box, open or closed: a ref to it is no arrow to its frame.
    const body = more.nodes.find((n) => n.id === f.id).body;
    if (body) {
      body.push({ id: f.id + "-of-no-kind", kind: "mystery", line: 1, end_line: 1, fields: [] });
      more.refs.push({ from: out, to: f.id + "-of-no-kind", kind: "deviation_from" });
    }
    if (last === first) continue;
    more.refs.push({ from: out, to: last, kind: "back_to", implied: true }, { from: first, to: last, kind: "over" }, { from: last, to: first, kind: "reruns", implied: true });
    more.refs.push({ from: last, to: out, kind: "reruns", implied: true }, { from: first, to: out, kind: "reruns", implied: true });
    // From the frame itself first, then from two nodes inside: one arrow, and not implied, since the file writes one.
    more.refs.push({ from: f.id, to: out, kind: "over", implied: true }, { from: last, to: out, kind: "over", implied: true }, { from: first, to: out, kind: "over" });
  }
  // Two refs that are the same with every frame open, between two nodes of the top level: they stay two arrows.
  const [one, other] = twoOfTheTop(view);
  if (other) more.refs.push({ from: one, to: other, kind: "deviation_from" }, { from: one, to: other, kind: "deviation_from" });
  return more;
}

// twoOfTheTop gives the ids of the first and the last node of the view's first list, when they are two.
function twoOfTheTop(view) {
  const ids = view.nodes.map((n) => n.id);
  return ids.length > 1 ? [ids[0], ids[ids.length - 1]] : [];
}

function checkArrows(layout, view) {
  const frames = framesOf(view);
  const total = { moved: 0, merged: 0, dropped: 0 };
  const lists = closings(frames);
  for (const [label, v] of [["", view], ["with more refs, ", probed(view, frames)]]) {
    const open = layout(v);
    for (const shut of lists) {
      where = label + "closed " + shut.join(", ") + ": ";
      const got = lay(layout, v, shut);
      if (!got) continue;
      const want = wanted(open, shut);
      const byId = byIdOf(got);
      checkArrowList(got, want, byId, frames, shut);
      checkPaths(got, byId);
      checkArea(got);
      for (const key of Object.keys(total)) total[key] += want[key];
      if (label === "") continue;
      // What the refs added to the copy must show for each frame that is closed.
      for (const f of frames.filter((f) => shut.includes(f.id))) {
        const out = view.nodes.map((n) => n.id).find((id) => id !== f.id);
        if (!out || f.named.length === 0) continue;
        const into = got.arrows.filter((a) => a.kind === "back_to" && a.from === out && a.to === f.id);
        if (into.length !== 1) fail(into.length + " arrows back_to " + out + " -> " + f.id + ", want 1 for the refs to what the frame holds");
        else if (into[0].implied) fail("the arrow back_to " + out + " -> " + f.id + " is implied, and a ref the file writes is one of those it stands for");
        const outOf = got.arrows.filter((a) => a.kind === "deviation_from" && a.from === f.id && a.to === out);
        if (outOf.length !== 1) fail(outOf.length + " arrows deviation_from " + f.id + " -> " + out + ", want 1 for two refs from the frame and one from what it holds");
        if (f.named.length > 1) {
          const back = got.arrows.filter((a) => a.kind === "reruns" && a.from === f.id && a.to === out && a.implied);
          if (back.length < 1) fail("no implied arrow reruns " + f.id + " -> " + out + " for two implied refs from what the frame holds");
          const over = got.arrows.filter((a) => a.kind === "over" && a.from === f.id && a.to === out);
          if (over.length !== 1 || over[0].implied) fail("the arrow over " + f.id + " -> " + out + " is there " + over.length + " times, or implied; want one that is not, for an implied ref and one the file writes");
        }
      }
      const [one, other] = twoOfTheTop(view);
      if (other && got.arrows.filter((a) => a.kind === "deviation_from" && a.from === one && a.to === other && !a.implied).length < 2) {
        fail("two refs deviation_from " + one + " -> " + other + ", which no closed frame holds, are not two arrows");
      }
    }
  }
  where = "";
  const some = frames.some((f) => f.named.length > 0 && view.nodes.length > 1);
  const two = frames.some((f) => f.named.length > 1 && view.nodes.length > 1);
  if (some && total.moved === 0) fail("no arrow of any closing ends at a closed frame: the check had nothing to hold");
  if (two && total.merged === 0) fail("no two arrows of any closing became one: the check had nothing to hold");
  return "ok: " + frames.length + " top-level frames, " + lists.length + " closings, " + total.moved + " arrows end at a closed frame, " + total.merged + " became one with another, " + total.dropped + " stayed inside";
}

// ---- as-before.

function checkAsBefore(layout, view) {
  const frames = framesOf(view);
  const base = layout(view);
  const text = JSON.stringify(base);
  for (const b of base.boxes) {
    if (fields(b) !== "h, id, kind, parent, w, x, y") fail("with no closed, box " + b.id + " has the fields " + fields(b));
  }
  const others = noFrames(view, frames);
  const calls = [["an empty list", []], ["undefined", undefined], ["null", null], ["ids that are no top-level frame", others]];
  for (const id of others) calls.push(["the id " + JSON.stringify(id) + ", which is no top-level frame", [id]]);
  for (const [label, closed] of calls) {
    let got;
    try {
      got = JSON.stringify(layout(view, closed));
    } catch (e) {
      fail("with " + label + " the layout throws: " + e);
      continue;
    }
    if (got !== text) fail("with " + label + " the result is not the layout of the view");
  }
  for (const f of frames) {
    if (JSON.stringify(layout(view, [f.id])) === text) fail("closing the top-level frame " + f.id + " changes nothing: the layout does not read the list");
  }
  return "ok: " + calls.length + " calls give the layout of the view, " + frames.length + " top-level frames change it";
}

// ---- The run.

function main(args) {
  const checks = { boxes: checkBoxes, arrows: checkArrows, "as-before": checkAsBefore };
  if (args.length !== 3 || !checks[args[2]]) {
    console.log("usage: node closed.js LAYOUT.JS VIEW.JSON boxes|arrows|as-before");
    return 2;
  }
  vm.runInThisContext(fs.readFileSync(args[0], "utf8"), { filename: args[0] });
  const layout = globalThis.YggLayout && globalThis.YggLayout.layout;
  if (typeof layout !== "function") {
    console.log("layout.js sets no globalThis.YggLayout.layout");
    return 1;
  }
  const view = JSON.parse(fs.readFileSync(args[1], "utf8"));
  const ok = view.nodes.length === 0 && args[2] !== "as-before" ? "ok: no nodes, nothing to close" : checks[args[2]](layout, view);
  if (broken.length === 0) {
    console.log(ok);
    return 0;
  }
  for (const rule of broken.slice(0, SHOWN)) console.log(rule);
  if (broken.length > SHOWN) console.log("and " + (broken.length - SHOWN) + " more");
  return 1;
}

process.exitCode = main(process.argv.slice(2));
