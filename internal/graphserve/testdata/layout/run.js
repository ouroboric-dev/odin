// The checker of the graph editor's layout. It loads layout.js as a page does, as a plain script, lays one view
// out and checks the result against the rules. It works every rule out again from the view and from the numbers
// below: of layout.js it calls layout() and, to hold it to its rule, sessionKey(). It prints one line for each
// broken rule and exits 1 when there is one; with none it prints one line that starts with "ok".
//
//   node run.js LAYOUT.JS VIEW.JSON
//
// Of the rules layout.js states, it does not hold these: the size of a plain box; which of the straight arrow,
// the elbow and the way around an arrow between two boxes takes, but that the first to the box right above is
// straight and that no two take one path; where on a side an arrow meets a box that is no gate; that an arrow
// over the top takes the lowest free lane, and how far apart the lanes are above the first; how far above a
// loop's three boxes its findings arrow runs, but that it stays inside the loop's frame; the order of the arrows.
"use strict";

const fs = require("fs");
const vm = require("vm");

const GATE = 28; // a gate is a square this wide
const PAD = 16; // a frame's padding
const CAPTION = 24; // a frame's caption, above the padding
const GAP = 32; // between siblings
const LANE = 16; // from the boxes up to the lowest arrow that goes over the top
const FRAMES = ["loop", "foreach", "fanout"];
const ARROWS = ["back_to", "reruns", "reviews", "over", "deviation_from"];
const SHOWN = 40; // broken rules printed at most

const broken = [];
function fail(rule) {
  broken.push(rule);
}

function whole(...numbers) {
  return numbers.every(Number.isInteger);
}

// ---- What the view asks for.

// expected reads the view: the boxes it asks for, each with its kind and parent; its rows, the lists that go left
// to right (the top level and each body); and its loops with their reviewers.
function expected(view) {
  const want = { boxes: [], rows: [], loops: [], first: new Map() };
  function walk(nodes, parent) {
    want.rows.push({ parent: parent, ids: nodes.map((n) => n.id) });
    if (nodes.length > 0) want.first.set(parent, nodes[0].id);
    for (const n of nodes) {
      want.boxes.push({ id: n.id, kind: n.kind, parent: parent });
      if (n.kind === "loop") loop(n);
      if (n.kind === "foreach" || n.kind === "fanout") walk(n.body || [], n.id);
    }
  }
  function loop(n) {
    const group = n.id + "#reviewers";
    want.boxes.push({ id: n.id + "#implementer", kind: "implementer", parent: n.id });
    want.boxes.push({ id: n.id + "#checks", kind: "checks", parent: n.id });
    want.boxes.push({ id: group, kind: "reviewers", parent: n.id });
    // A reviewer's node has the id the file gives it. Its box has its session key, the loop's id, a hyphen and that
    // id, whatever the id starts with: the refs of a view name a reviewer so.
    const reviewers = (n.reviewers || []).map((r) => ({ id: n.id + "-" + r.id, kind: r.kind }));
    for (const r of reviewers) want.boxes.push({ id: r.id, kind: r.kind, parent: group });
    want.loops.push({ id: n.id, reviewers: reviewers.map((r) => r.id) });
    want.first.set(n.id, n.id + "#implementer");
    if (reviewers.length > 0) want.first.set(group, reviewers[0].id);
  }
  walk(view.nodes, "");
  return want;
}

// ---- The boxes.

// boxesById checks that the result holds the boxes the view asks for, each once, and returns them by id.
function boxesById(result, want) {
  const byId = new Map();
  for (const b of result.boxes) {
    if (byId.has(b.id)) fail("box " + b.id + " is there twice");
    else byId.set(b.id, b);
  }
  const asked = new Set(want.boxes.map((w) => w.id));
  for (const b of result.boxes) if (!asked.has(b.id)) fail("box " + b.id + " is of nothing in the view");
  for (const w of want.boxes) {
    const b = byId.get(w.id);
    if (!b) fail("no box for " + w.id);
    else if (b.kind !== w.kind) fail("box " + w.id + " has kind " + b.kind + ", want " + w.kind);
    else if (b.parent !== w.parent) fail("box " + w.id + " has parent " + JSON.stringify(b.parent) + ", want " + JSON.stringify(w.parent));
  }
  return byId;
}

function fields(thing) {
  return Object.keys(thing).sort().join(", ");
}

// A box is {id, kind, x, y, w, h, parent} and an arrow {from, to, kind, implied, points}, with whole numbers.
function checkNumbers(result) {
  if (!whole(result.width, result.height)) fail("width and height are not whole numbers");
  for (const a of result.arrows) {
    if (fields(a) !== "from, implied, kind, points, to") fail("arrow " + name(a) + " has the fields " + fields(a));
  }
  for (const b of result.boxes) {
    if (fields(b) !== "h, id, kind, parent, w, x, y") fail("box " + b.id + " has the fields " + fields(b));
    if (!whole(b.x, b.y, b.w, b.h)) fail("box " + b.id + " is not at whole numbers");
    if (!(b.w > 0 && b.h > 0)) fail("box " + b.id + " has no size");
    if (b.kind === "gate" && (b.w !== GATE || b.h !== GATE)) fail("gate " + b.id + " is " + b.w + " by " + b.h + ", want a square of " + GATE);
  }
}

function kidsByParent(result) {
  const kids = new Map();
  for (const b of result.boxes) {
    if (!kids.has(b.parent)) kids.set(b.parent, []);
    kids.get(b.parent).push(b);
  }
  return kids;
}

function overlap(a, b) {
  return a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h;
}

function inside(b, p) {
  return b.x >= p.x && b.y >= p.y && b.x + b.w <= p.x + p.w && b.y + b.h <= p.y + p.h;
}

function bounds(boxes) {
  return {
    left: Math.min(...boxes.map((b) => b.x)),
    top: Math.min(...boxes.map((b) => b.y)),
    right: Math.max(...boxes.map((b) => b.x + b.w)),
    bottom: Math.max(...boxes.map((b) => b.y + b.h)),
  };
}

// No two boxes with one parent overlap, and every box lies inside its parent's.
function checkNesting(byId, kids) {
  for (const [parent, group] of kids) {
    for (let i = 0; i < group.length; i++) {
      for (let j = i + 1; j < group.length; j++) {
        if (overlap(group[i], group[j])) fail("boxes " + group[i].id + " and " + group[j].id + " overlap");
      }
    }
    const p = byId.get(parent);
    if (!p) continue;
    for (const b of group) if (!inside(b, p)) fail("box " + b.id + " is not inside " + parent);
  }
}

// A frame is its children's bounds, a padding and a caption above; a loop's reviewers box is its reviewers' bounds.
function checkFrames(result, kids) {
  for (const f of result.boxes) {
    const group = kids.get(f.id) || [];
    if (FRAMES.includes(f.kind)) {
      const around = group.length > 0 ? bounds(group) : { left: f.x + PAD, top: f.y + CAPTION + PAD, right: f.x + PAD, bottom: f.y + CAPTION + PAD };
      const want = { x: around.left - PAD, y: around.top - PAD - CAPTION, w: around.right - around.left + 2 * PAD, h: around.bottom - around.top + 2 * PAD + CAPTION };
      if (f.x !== want.x || f.y !== want.y || f.w !== want.w || f.h !== want.h) {
        fail("frame " + f.id + " is " + [f.x, f.y, f.w, f.h] + ", want its children's bounds, " + PAD + " and a caption of " + CAPTION + ": " + [want.x, want.y, want.w, want.h]);
      }
    }
    if (f.kind === "reviewers" && group.length > 0) {
      const around = bounds(group);
      if (f.x !== around.left || f.y !== around.top || f.x + f.w !== around.right || f.y + f.h !== around.bottom) {
        fail("box " + f.id + " is not its reviewers' bounds");
      }
    }
  }
}

// ---- The order.

// The baseline of a box: of a box that holds others, the baseline of the first it holds; of any other box, its
// middle line. A frame that holds nothing has it where its row would start.
function baseline(box, byId, want) {
  const first = byId.get(want.first.get(box.id));
  if (first) return baseline(first, byId, want);
  return FRAMES.includes(box.kind) ? box.y + CAPTION + PAD : box.y + box.h / 2;
}

// The node the box at ids[i] hangs under: the first node it reviews that is in its row and before it.
function hangsUnder(view, ids, i) {
  const before = ids.slice(0, i);
  const ref = view.refs.find((r) => r.kind === "reviews" && r.from === ids[i] && before.includes(r.to));
  return ref ? ref.to : "";
}

// In a row the boxes go left to right in the view's order, on one baseline, a gap after the widest thing before
// them. A box that reviews one before it in the row shares that one's x and comes a gap under what the column holds.
function checkRows(view, want, byId) {
  for (const row of want.rows) {
    const seen = []; // the row's boxes so far
    let line = null;
    for (let i = 0; i < row.ids.length; i++) {
      const b = byId.get(row.ids[i]);
      if (!b) continue;
      const target = byId.get(hangsUnder(view, row.ids, i));
      if (target) {
        const column = seen.filter((s) => s.x === target.x);
        const under = Math.max(...column.map((s) => s.y + s.h)) + GAP;
        if (b.x !== target.x) fail(b.id + " reviews " + target.id + " and is at x " + b.x + ", not its " + target.x);
        if (b.y < target.y + target.h) fail(b.id + " reviews " + target.id + " and does not lie below it");
        if (b.y !== under) fail(b.id + " is at y " + b.y + ", want " + under + ": a gap of " + GAP + " under its column");
      } else {
        const x = seen.length > 0 ? Math.max(...seen.map((s) => s.x + s.w)) + GAP : null;
        if (x !== null && b.x !== x) fail(b.id + " is at x " + b.x + ", want " + x + ": a gap of " + GAP + " after what comes before it");
        const at = baseline(b, byId, want);
        if (line === null) line = at;
        if (at !== line) fail(b.id + " has its baseline at " + at + ", and its row's is at " + line);
      }
      seen.push(b);
    }
  }
}

// A loop holds, left to right on one baseline, the implementer, the checks and the reviewers, a gap apart; the
// reviewers go top to bottom in the view's order, at one x, a gap apart, the first of them on the baseline.
function checkLoops(want, byId) {
  for (const loop of want.loops) {
    const parts = ["#implementer", "#checks", "#reviewers"].map((p) => byId.get(loop.id + p));
    if (parts.includes(undefined)) continue;
    for (let i = 1; i < parts.length; i++) {
      const x = parts[i - 1].x + parts[i - 1].w + GAP;
      if (parts[i].x !== x) fail(parts[i].id + " is at x " + parts[i].x + ", want " + x);
      if (baseline(parts[i], byId, want) !== baseline(parts[0], byId, want)) fail(parts[i].id + " is not on the baseline of " + parts[0].id);
    }
    const stack = loop.reviewers.map((id) => byId.get(id));
    if (stack.includes(undefined)) continue;
    for (let i = 0; i < stack.length; i++) {
      const y = i === 0 ? parts[2].y : stack[i - 1].y + stack[i - 1].h + GAP;
      if (stack[i].x !== parts[2].x || stack[i].y !== y) fail("reviewer " + stack[i].id + " is at " + [stack[i].x, stack[i].y] + ", want " + [parts[2].x, y]);
    }
  }
}

// ---- The arrows.

function name(a) {
  return a.kind + " " + a.from + " -> " + a.to + (a.implied ? " (implied)" : "");
}

// One arrow for each ref of a kind that is drawn, when its two ends are two boxes, and one of findings for each
// loop. No arrow goes from a box to itself.
function checkArrowList(view, want, result, byId) {
  const asked = new Map();
  const ask = (a) => asked.set(name(a), (asked.get(name(a)) || 0) + 1);
  for (const r of view.refs) {
    if (!ARROWS.includes(r.kind) || !byId.has(r.from) || !byId.has(r.to) || r.from === r.to) continue;
    ask({ from: r.from, to: r.to, kind: r.kind, implied: r.implied === true });
  }
  for (const loop of want.loops) ask({ from: loop.id + "#reviewers", to: loop.id + "#implementer", kind: "findings", implied: false });
  for (const a of result.arrows) {
    if (a.from === a.to) fail("arrow " + name(a) + " goes from a box to itself");
    else if (typeof a.implied !== "boolean") fail("arrow " + name(a) + ": implied is not true or false");
    else if (!asked.get(name(a))) fail("arrow " + name(a) + " is of nothing in the view, or is there too often");
    else asked.set(name(a), asked.get(name(a)) - 1);
  }
  for (const [n, left] of asked) if (left > 0) fail("no arrow " + n);
}

function onEdge(p, b) {
  const inX = p.x >= b.x && p.x <= b.x + b.w;
  const inY = p.y >= b.y && p.y <= b.y + b.h;
  return ((p.x === b.x || p.x === b.x + b.w) && inY) || ((p.y === b.y || p.y === b.y + b.h) && inX);
}

// A gate is drawn as a diamond, which touches its square only at the middle of each side.
function onDiamond(p, b) {
  const midX = b.x + b.w / 2;
  const midY = b.y + b.h / 2;
  return (p.x === midX && (p.y === b.y || p.y === b.y + b.h)) || (p.y === midY && (p.x === b.x || p.x === b.x + b.w));
}

function meets(p, b) {
  return b.kind === "gate" ? onDiamond(p, b) : onEdge(p, b);
}

// through says whether the run from p to q, level or upright, passes inside the box.
function through(p, q, b) {
  const left = Math.min(p.x, q.x);
  const right = Math.max(p.x, q.x);
  const top = Math.min(p.y, q.y);
  const bottom = Math.max(p.y, q.y);
  if (left === right) return left > b.x && left < b.x + b.w && top < b.y + b.h && bottom > b.y;
  return top > b.y && top < b.y + b.h && left < b.x + b.w && right > b.x;
}

// An arrow goes from its from box's edge to its to box's edge, in runs that are level or upright, and through
// neither of the two, unless one of them holds the other.
function checkArrowPaths(result, byId) {
  for (const a of result.arrows) {
    const pts = a.points;
    if (!Array.isArray(pts) || pts.length < 2 || !pts.every((p) => p && whole(p.x, p.y))) {
      fail("arrow " + name(a) + " has no two points at whole numbers");
      continue;
    }
    const from = byId.get(a.from);
    const to = byId.get(a.to);
    if (!from || !to) continue; // checkArrowList says so
    if (!meets(pts[0], from)) fail("arrow " + name(a) + " does not start on the edge of " + a.from);
    if (!meets(pts[pts.length - 1], to)) fail("arrow " + name(a) + " does not end on the edge of " + a.to);
    const apart = !inside(from, to) && !inside(to, from);
    for (let i = 1; i < pts.length; i++) {
      if (pts[i].x !== pts[i - 1].x && pts[i].y !== pts[i - 1].y) fail("arrow " + name(a) + " has a run that is neither level nor upright");
      else if (apart && (through(pts[i - 1], pts[i], from) || through(pts[i - 1], pts[i], to))) fail("arrow " + name(a) + " runs through a box it joins");
    }
  }
}

// The runs of an arrow that have a length, each from its lower corner to its higher one.
function runsOf(a) {
  const runs = [];
  for (let i = 1; i < a.points.length; i++) {
    const p = a.points[i - 1];
    const q = a.points[i];
    if (p.x !== q.x || p.y !== q.y) runs.push({ x: Math.min(p.x, q.x), y: Math.min(p.y, q.y), toX: Math.max(p.x, q.x), toY: Math.max(p.y, q.y) });
  }
  return runs;
}

// Two runs share a stretch when they lie on one line and have more than a point in common.
function shareStretch(r, s) {
  const level = r.y === r.toY && s.y === s.toY && r.y === s.y && r.x < s.toX && s.x < r.toX;
  const upright = r.x === r.toX && s.x === s.toX && r.x === s.x && r.y < s.toY && s.y < r.toY;
  return level || upright;
}

// ownRun says whether arrow a has a run that shares no stretch with any run of arrow b.
function ownRun(a, b) {
  return runsOf(a).some((r) => !runsOf(b).some((s) => shareStretch(r, s)));
}

// No two arrows have the same points. Of the arrows that join one pair of boxes, whichever way they point, every
// two can both be seen: each has a run that shares no stretch with the other. The first of them, when one box is
// right above the other at the same x, is one upright run.
function checkPairs(result, byId) {
  const paths = new Map();
  const pairs = new Map();
  for (const a of result.arrows) {
    if (!Array.isArray(a.points) || !byId.has(a.from) || !byId.has(a.to)) continue; // said elsewhere
    const path = JSON.stringify(a.points);
    if (paths.has(path)) fail("arrows " + name(paths.get(path)) + " and " + name(a) + " have the same points");
    else paths.set(path, a);
    const pair = JSON.stringify([a.from, a.to].sort());
    if (!pairs.has(pair)) pairs.set(pair, []);
    pairs.get(pair).push(a);
  }
  for (const group of pairs.values()) {
    const from = byId.get(group[0].from);
    const to = byId.get(group[0].to);
    const stacked = from.y + from.h <= to.y || to.y + to.h <= from.y;
    if (stacked && from.x === to.x && group[0].points.length !== 2) fail("arrow " + name(group[0]) + " is not one upright run");
    for (let i = 0; i < group.length; i++) {
      for (let j = i + 1; j < group.length; j++) {
        if (!ownRun(group[i], group[j]) || !ownRun(group[j], group[i])) fail("arrows " + name(group[i]) + " and " + name(group[j]) + " join one pair of boxes, and one has no run of its own");
      }
    }
  }
}

// The findings arrow of a loop stays inside the loop's frame.
function checkFindings(want, result, byId) {
  for (const loop of want.loops) {
    const frame = byId.get(loop.id);
    const arrow = result.arrows.find((a) => a.kind === "findings" && a.from === loop.id + "#reviewers");
    if (!frame || !arrow || !Array.isArray(arrow.points)) continue; // said elsewhere
    const out = arrow.points.some((p) => p.x < frame.x || p.x > frame.x + frame.w || p.y < frame.y || p.y > frame.y + frame.h);
    if (out) fail("arrow " + name(arrow) + " leaves the frame of " + loop.id);
  }
}

// An arrow between two boxes of which neither is above the other goes over the top: it runs level a lane or more
// above every box. No two arrows share a stretch of one line there.
function checkLanes(result, byId) {
  const top = Math.min(...result.boxes.map((b) => b.y));
  const runs = [];
  for (const a of result.arrows) {
    const from = byId.get(a.from);
    const to = byId.get(a.to);
    const pts = a.points;
    if (!from || !to || !Array.isArray(pts) || a.kind === "findings") continue;
    const mine = [];
    for (let i = 1; i < pts.length; i++) {
      if (pts[i].y === pts[i - 1].y && pts[i].y <= top - LANE) mine.push({ arrow: a, y: pts[i].y, lo: Math.min(pts[i].x, pts[i - 1].x), hi: Math.max(pts[i].x, pts[i - 1].x) });
    }
    const stacked = from.y + from.h <= to.y || to.y + to.h <= from.y;
    if (!stacked && mine.length === 0) fail("arrow " + name(a) + " does not go over the top of the map");
    runs.push(...mine);
  }
  for (let i = 0; i < runs.length; i++) {
    for (let j = i + 1; j < runs.length; j++) {
      const a = runs[i];
      const b = runs[j];
      if (a.y === b.y && a.lo <= b.hi && b.lo <= a.hi) fail("arrows " + name(a.arrow) + " and " + name(b.arrow) + " share a stretch above the map, at y " + a.y);
    }
  }
}

// The map starts at 0, 0, and width and height are the far corner of its boxes and arrows.
function checkArea(result) {
  const points = result.arrows.flatMap((a) => (Array.isArray(a.points) ? a.points : []));
  const xs = result.boxes.flatMap((b) => [b.x, b.x + b.w]).concat(points.map((p) => p.x));
  const ys = result.boxes.flatMap((b) => [b.y, b.y + b.h]).concat(points.map((p) => p.y));
  if (Math.min(...xs) !== 0 || Math.min(...ys) !== 0) fail("the map starts at " + [Math.min(...xs), Math.min(...ys)] + ", want 0,0");
  if (Math.max(...xs) !== result.width) fail("width is " + result.width + ", and the map reaches " + Math.max(...xs));
  if (Math.max(...ys) !== result.height) fail("height is " + result.height + ", and the map reaches " + Math.max(...ys));
}

// ---- A view the layout must not fail on.

// probe lays out a copy of the view with a node of a kind the layout does not know and refs to an id no node has:
// the layout skips them and does not throw.
function probe(layout, view) {
  const odd = JSON.parse(JSON.stringify(view));
  const first = odd.nodes[0].id;
  const lost = odd.nodes[odd.nodes.length - 1];
  lost.kind = "mystery";
  odd.refs.push({ from: first, to: "no-such-node", kind: "back_to" }, { from: "no-such-node", to: first, kind: "reruns" });
  odd.refs.push({ from: first, to: lost.id, kind: "back_to" }, { from: first, to: first, kind: "mystery" });
  let got;
  try {
    got = layout(odd);
  } catch (e) {
    fail("layout throws on a node of an unknown kind and a ref to an unknown id: " + e);
    return;
  }
  const ids = new Set(got.boxes.map((b) => b.id));
  if (ids.has(lost.id)) fail("a node of an unknown kind has a box");
  for (const a of got.arrows) {
    if (!ids.has(a.from) || !ids.has(a.to)) fail("with an unknown id: arrow " + name(a) + " has an end with no box");
    if (a.kind === "mystery") fail("a ref of an unknown kind has an arrow");
  }
}

// ---- The run.

function check(layout, view) {
  const before = JSON.stringify(view);
  let result;
  try {
    result = layout(view);
  } catch (e) {
    fail("layout throws: " + (e && e.stack ? e.stack : e));
    return "";
  }
  if (JSON.stringify(view) !== before) fail("layout changes the view it is given");
  if (JSON.stringify(layout(view)) !== JSON.stringify(result)) fail("layout gives two results for one view");
  const shape = result && Object.keys(result).sort().join(",");
  if (shape !== "arrows,boxes,height,stages,width" || !Array.isArray(result.boxes) || !Array.isArray(result.arrows)) {
    fail("the result is not {width, height, boxes, arrows}");
    return "";
  }
  if (view.nodes.length === 0) {
    if (JSON.stringify([result.width, result.height, result.boxes, result.arrows]) !== "[0,0,[],[]]") {
      fail("a view with no nodes gives " + JSON.stringify(result) + ", want no boxes, no arrows and a width and height of 0");
    }
    return "ok: no nodes, nothing drawn";
  }
  const want = expected(view);
  const byId = boxesById(result, want);
  const kids = kidsByParent(result);
  checkNumbers(result);
  checkNesting(byId, kids);
  checkFrames(result, kids);
  checkRows(view, want, byId);
  checkLoops(want, byId);
  checkArrowList(view, want, result, byId);
  checkArrowPaths(result, byId);
  checkPairs(result, byId);
  checkFindings(want, result, byId);
  checkLanes(result, byId);
  checkArea(result);
  probe(layout, view);
  return "ok: " + result.boxes.length + " boxes, " + result.arrows.length + " arrows, " + result.width + " by " + result.height;
}

function main(args) {
  if (args.length !== 2) {
    console.log("usage: node run.js LAYOUT.JS VIEW.JSON");
    return 2;
  }
  const globals = Object.keys(globalThis);
  vm.runInThisContext(fs.readFileSync(args[0], "utf8"), { filename: args[0] });
  const layout = globalThis.YggLayout && globalThis.YggLayout.layout;
  if (typeof layout !== "function") {
    console.log("layout.js sets no globalThis.YggLayout.layout");
    return 1;
  }
  const set = Object.keys(globalThis).filter((key) => !globals.includes(key));
  if (set.join() !== "YggLayout") fail("layout.js sets the globals " + set.join(", ") + ", want YggLayout alone");
  // The key of a reviewer is made one way, which the page uses too: no test of what the reviewer's id starts with.
  const key = globalThis.YggLayout.sessionKey;
  if (typeof key !== "function" || key("implement", "quality") !== "implement-quality" || key("implement", "implement-quality") !== "implement-implement-quality") {
    fail("YggLayout.sessionKey(loop, reviewer) is not the loop's id, a hyphen and the reviewer's id");
  }
  const ok = check(layout, JSON.parse(fs.readFileSync(args[1], "utf8")));
  if (broken.length === 0) {
    console.log(ok);
    return 0;
  }
  for (const rule of broken.slice(0, SHOWN)) console.log(rule);
  if (broken.length > SHOWN) console.log("and " + (broken.length - SHOWN) + " more");
  return 1;
}

process.exitCode = main(process.argv.slice(2));
