// The layout of the graph editor's map: from a view document (ygg.graph-view/v1) to the place of every box and
// the path of every arrow. It draws nothing and knows nothing of the browser; the page draws from its result.
//
//   YggLayout.layout(view, closed)  ->  { width, height, boxes, arrows, stages }
//   a box:    { id, kind, x, y, w, h, parent }      x and y are its top left corner on the map
//   an arrow: { from, to, kind, implied, points }   points are { x, y }, from the from box to the to box
//   a stage:  { id, name, gate, nodes, x, y, w, h, closed }   see "Stages" below
//   YggLayout.sessionKey(loop id, reviewer id)  ->  the id of that reviewer's box, which the page finds it by
//
// closed is a list of the ids of the top-level frames and of the stages to draw closed, in any order: see "Two
// levels" and "Stages" below. It may be left out, and layout(view) is then the map with everything open.
//
// Every number is whole, and one view always gives one result. The map starts at 0, 0, and width and height are
// the far corner of its boxes and arrows, with no margin: the page adds its own. A view with no nodes gives no
// boxes, no arrows and a width and height of 0.
//
// The boxes
//
// - Every node has one box, with the node's id and kind. Its parent is the id of the box that holds it, "" at
//   the top level.
// - A plain box is 176 by 48: an agent, a step Odin does itself, a reviewer. A gate is a square 28 wide, which
//   the page draws as a diamond.
// - A foreach or a fanout is a frame around its body. A loop is a frame around three boxes: <loop>#implementer
//   (kind implementer) and <loop>#checks (kind checks), both plain, and <loop>#reviewers (kind reviewers), which
//   holds the loop's reviewers one under the other and is as large as they are together (as a plain box when
//   the loop has none). A reviewer's box has the reviewer's session key as its id, and <loop>#reviewers as parent.
//   The view gives a reviewer the id the file gives it, and names it in a ref by its session key, the loop's id,
//   a hyphen and that id: the layout makes the key so for every reviewer, and looks at no prefix.
// - A frame is its children's bounds, a padding of 16 on every side, and a caption of 24 above the padding.
// - A row goes left to right in the view's order, 32 apart, on one baseline. The top level is a row, and so are
//   a body and the three boxes of a loop. The baseline runs through the middle of a plain box and of a gate. A
//   frame sits so that the baseline of its own row is the baseline of the row it is in, and a loop's first
//   reviewer is on it too: one line runs through the whole map, and everything else hangs under it.
// - A node that reviews a node before it in its row takes no place in the row. It goes under that node, at the
//   same x, 32 under what that column already holds. A node that reviews anything else stays in the row.
//
// The arrows
//
// - One arrow for each ref of kind back_to, reruns, reviews, over or deviation_from whose two ends are two boxes,
//   in the view's order, with the ref's implied. Then one of kind findings for each loop, from <loop>#reviewers
//   to <loop>#implementer.
// - Every run of an arrow is level or upright. An arrow leaves a box and meets a box on its edge. On a gate that
//   is the middle of a side, where the diamond has a corner.
// - No two arrows take the same path. Two arrows that join the same two boxes, whichever way they point, each
//   have a run of their own, so both can be seen.
// - Straight: when one box is above the other and the middle of the narrower one is over the other, the arrow
//   is one upright run between the two sides that face, through that middle. A reviews arrow is this one.
// - An elbow: when one box is above the other and not over it, the arrow leaves the middle of the top or the
//   bottom of its from box, goes to the height of the middle of its to box, and turns into that box's near side.
// - Around: the straight arrow and the elbow are for the first arrow between two boxes. The next ones go around
//   the right: out of the right side of the from box, up or down a line of their own, 8 further right for each
//   arrow, the first 8 right of both boxes, and into the right side of the to box. The n-th of them leaves and
//   meets a side 8 times n under its middle, and no lower than the corner; on a gate, at the middle. This is
//   how a gate right after a reviewer shows both its deviation_from and the reruns it is given.
// - Over the top: in every other case (two boxes side by side, or one in the other) the arrow goes up from the
//   middle of the top of its from box, along a lane above the whole map, and down to the middle of the top of
//   its to box. Lanes are 16 apart and the lowest is 16 above the map. An arrow takes the lowest lane that no
//   arrow before it uses between its two ends, so two arrows between the same two boxes have a lane each.
// - Findings: up from the middle of the top of the reviewers, along a line 8 above the loop's three boxes, in
//   the frame's padding, and down to the middle of the top of the implementer.
// - An arrow runs through neither of the two boxes it joins, unless one of them holds the other. It knows no
//   other box, so it may cross one that lies between them.
//
// Two levels
//
// - A top-level frame is a foreach, a fanout or a loop of the view's first list. One whose id is in closed is
//   drawn closed: one box { id, kind, x, y, w: 176, h: 64, parent: "", closed: true }, of the frame's own kind,
//   with the baseline through its middle. Nothing it holds has a box: no node of its body at any depth, and of a
//   loop neither its three boxes nor its reviewers. No other box has the field closed.
// - Nothing else of the boxes changes: the top level is the same row, in the same columns, and a frame that is
//   open shows all of its inside, a frame inside it too. An id in closed that is no top-level frame changes
//   nothing, and with no closed, or an empty one, the result is the layout with every frame open.
// - An end of a ref that is inside a closed frame is that frame's box, so an arrow that crosses the frame's edge
//   ends at the box. A ref whose two ends are then one box has no arrow: both its ends are inside the frame, or it
//   joins the frame and something inside it. A closed loop has no findings arrow.
// - Arrows that become the same arrow are one. When an end of a ref moves to a closed frame, every ref with its
//   two ends and its kind is one arrow with it, at the place of the first of them in the view's order, and that
//   arrow is implied only when each of those refs is. Refs that are the same with every frame open, none of which
//   has an end in a closed frame, stay as many arrows as they are.
//
// Stages
//
// A stage is the work of one point where a person decides, which the page folds into one box. It is the page's
// drawing, not a part of the graph contract: the file does not write it, and no verdict reads it. This is the one
// place that works the stages out; the page and pick.js take them from the result.
//
// - The top level is a row of columns, as above. Each top-level gate, in the view's order, looks back to the node its
//   first reruns ref names, written or implied. When that node is no top-level node before the gate, or its column
//   comes after the gate's own, the gate makes no stage and joins none. Else it looks back to that node's column,
//   which starts at the node it hangs under when it reviews one.
// - With no stage yet, or with that column after the last column of the latest stage, a new stage starts at that
//   column, and the gate is its gate. Else the gate joins the latest stage, which then ends at the gate's column if
//   that is further on.
// - A stage holds its columns up to the first column of the next stage: so a step that follows a gate, such as the
//   publish of what was approved, is in the gate's stage. The last stage ends at its last column. The nodes of a stage
//   are the nodes of its columns, in the view's order: a node that reviews another is in that one's stage, or in none.
// - id is the gate's id and "#stage", name the gate's id without a "-gate" at its end (or the whole id), gate the
//   gate's id, nodes the ids of its top-level nodes. x, y, w and h are the rectangle that holds their boxes; closed
//   says whether its id is in closed.
// - A stage whose id is in closed is one box { id, kind: "stage", x, y, w: 176, h: 64, parent: "", closed: true },
//   one column in the place of its columns, with the baseline through its middle. Nothing it holds has a box, a
//   frame among its nodes either, whether that frame's id is in closed or not. Its arrows end at its box as a closed
//   frame's do (see "Two levels"), and a ref that names a stage's id has no arrow: a stage is no node.
// - An open stage changes nothing: with nothing closed, width, height, boxes and arrows are what they are without
//   stages. Its rectangle is the hull of its columns, and the columns of two stages never meet, so the page can mark
//   an open stage around its boxes without moving one.
//
// What is skipped, without an error: a node of a kind that is not named here, with what it holds; reviewers of a
// node that is no loop and a body of a node that is no foreach or fanout; a ref of another kind (from and input
// are labels in the fields); a ref with an end that has no box; a ref from a node to itself.
(function () {
  "use strict";

  const BOX_W = 176; // a plain box
  const BOX_H = 48;
  const CLOSED_H = 64; // a closed frame: as wide as a plain box, and higher by a line of words
  const GATE = 28; // a gate's square
  const PAD = 16; // a frame's padding
  const CAPTION = 24; // a frame's caption, above the padding
  const GAP = 32; // between siblings
  const LANE = 16; // between two lanes above the map
  const STEP = 8; // between two arrows that go around the same two boxes
  const PLAIN = ["exec", "agent", "merge", "pointer", "publish", "tasks", "init", "grade", "reviewer"];
  const FRAMES = ["foreach", "fanout", "loop"];
  const DRAWN = ["back_to", "reruns", "reviews", "over", "deviation_from"];

  // Every size above is even, so the middle of every box is at whole numbers.

  // ---- Pass 1: sizes.
  //
  // A cell is a box that has no place yet: { id, kind, w, h, base }. base is how far under its top the baseline
  // runs. A cell that holds others has them in `row`, and `inset` says where the row starts inside it.

  function plain(id, kind) {
    return { id: id, kind: kind, w: BOX_W, h: BOX_H, base: BOX_H / 2 };
  }

  // cell sizes a node from its kind and from what it holds. It gives null for a kind it does not know.
  function cell(node, reviews) {
    if (node.kind === "gate") return { id: node.id, kind: node.kind, w: GATE, h: GATE, base: GATE / 2 };
    if (PLAIN.includes(node.kind)) return plain(node.id, node.kind);
    if (node.kind === "foreach" || node.kind === "fanout") return frame(node, row(cells(node.body, reviews), reviews));
    if (node.kind === "loop") return frame(node, row(loopParts(node, reviews), reviews));
    return null;
  }

  function cells(nodes, reviews) {
    return (nodes || []).map((node) => cell(node, reviews)).filter(Boolean);
  }

  // closedCell is a top-level frame drawn closed: one box, with nothing of its inside.
  function closedCell(node) {
    return { id: node.id, kind: node.kind, w: BOX_W, h: CLOSED_H, base: CLOSED_H / 2, closed: true };
  }

  function frame(node, inner) {
    return {
      id: node.id,
      kind: node.kind,
      w: inner.w + 2 * PAD,
      h: CAPTION + inner.h + 2 * PAD,
      base: CAPTION + PAD + inner.base,
      row: inner,
      inset: { x: PAD, y: CAPTION + PAD },
    };
  }

  // sessionKey is the name of a reviewer of a loop: the loop's id, a hyphen and the id the file gives the reviewer,
  // whatever that id starts with. The refs of a view name a reviewer so, and its node has the file's id.
  function sessionKey(loopId, reviewerId) {
    return loopId + "-" + reviewerId;
  }

  function loopParts(node, reviews) {
    const reviewers = (node.reviewers || []).map((r) => ({ id: sessionKey(node.id, r.id), kind: r.kind }));
    return [
      plain(node.id + "#implementer", "implementer"),
      plain(node.id + "#checks", "checks"),
      reviewersBox(node.id + "#reviewers", cells(reviewers, reviews)),
    ];
  }

  // The reviewers of a loop are one column, with no padding around it.
  function reviewersBox(id, reviewers) {
    if (reviewers.length === 0) return plain(id, "reviewers");
    const inner = measure([{ cells: reviewers }]);
    return { id: id, kind: "reviewers", w: inner.w, h: inner.h, base: inner.base, row: inner, inset: { x: 0, y: 0 } };
  }

  // row puts cells in columns, left to right, and measures them.
  function row(inRow, reviews) {
    return measure(columnsOf(inRow, reviews));
  }

  // columnsOf puts cells in columns, left to right. A cell that reviews a cell before it in the row joins that cell's
  // column, under what the column holds; every other cell starts a column. reviews gives, for an id, the ids it
  // reviews.
  function columnsOf(inRow, reviews) {
    const columns = [];
    const columnOf = new Map(); // the id of a cell of this row: its column
    for (const c of inRow) {
      const reviewed = (reviews.get(c.id) || []).find((id) => columnOf.has(id));
      let column = columnOf.get(reviewed);
      if (!column) {
        column = { cells: [] };
        columns.push(column);
      }
      column.cells.push(c);
      columnOf.set(c.id, column);
    }
    return columns;
  }

  // ---- Stages: see "Stages" at the top of this file.

  // stageName is the name of a stage: its gate's id without a "-gate" at its end.
  function stageName(gate) {
    return gate.endsWith("-gate") && gate.length > "-gate".length ? gate.slice(0, -"-gate".length) : gate;
  }

  // stagesOf works the stages out of the top level, every frame open: inRow are its cells in the view's order, and
  // columns are the columns columnsOf puts them in. A stage is { id, name, gate, first, end, cells }: first and end
  // are the indexes of its first and its last column, and cells are the cells of its columns in the view's order.
  function stagesOf(inRow, columns, refs) {
    const column = new Map(); // a cell: the index of its column
    columns.forEach((c, i) => c.cells.forEach((cell) => column.set(cell, i)));
    const at = new Map(); // an id: the place of its first cell in the row
    inRow.forEach((cell, i) => {
      if (!at.has(cell.id)) at.set(cell.id, i);
    });
    const made = []; // { gate, first, last }
    inRow.forEach((gate, i) => {
      if (gate.kind !== "gate" || at.get(gate.id) !== i) return;
      const ref = refs.find((r) => r.kind === "reruns" && r.from === gate.id);
      const back = ref ? at.get(ref.to) : undefined;
      if (back === undefined || back >= i) return;
      const from = column.get(inRow[back]);
      const to = column.get(gate);
      if (from > to) return;
      const latest = made[made.length - 1];
      if (latest && from <= latest.last) latest.last = Math.max(latest.last, to);
      else made.push({ gate: gate.id, first: from, last: to });
    });
    return made.map((s, k) => {
      const end = k + 1 < made.length ? made[k + 1].first - 1 : s.last;
      const cells = inRow.filter((cell) => column.get(cell) >= s.first && column.get(cell) <= end);
      return { id: s.gate + "#stage", name: stageName(s.gate), gate: s.gate, first: s.first, end: end, cells: cells };
    });
  }

  // stageCell is a closed stage: one box, with nothing of its inside.
  function stageCell(stage) {
    return { id: stage.id, kind: "stage", w: BOX_W, h: CLOSED_H, base: CLOSED_H / 2, closed: true };
  }

  // shutColumns gives the columns of the top level with each closed stage as one column of its one box, in the
  // place of its columns. A closed stage keeps its box in its cell.
  function shutColumns(columns, shut) {
    const kept = [];
    columns.forEach((column, i) => {
      const stage = shut.find((s) => i >= s.first && i <= s.end);
      if (!stage) kept.push(column);
      else if (i === stage.first) {
        stage.cell = stageCell(stage);
        kept.push({ cells: [stage.cell] });
      }
    });
    return kept;
  }

  // hull is the rectangle that holds boxes.
  function hull(boxes) {
    const x = Math.min(...boxes.map((b) => b.x));
    const y = Math.min(...boxes.map((b) => b.y));
    return { x: x, y: y, w: Math.max(...boxes.map((b) => b.x + b.w)) - x, h: Math.max(...boxes.map((b) => b.y + b.h)) - y };
  }

  // measure sizes a row from its columns, and gives each column its width. The first cell of a column is on the
  // baseline; the others hang under it.
  function measure(columns) {
    let w = 0;
    let base = 0; // the tallest reach above the baseline
    let under = 0; // the deepest reach under it
    for (const column of columns) {
      const first = column.cells[0];
      let depth = -first.base - GAP;
      column.w = 0;
      for (const c of column.cells) {
        column.w = Math.max(column.w, c.w);
        depth += c.h + GAP;
      }
      w += column.w;
      base = Math.max(base, first.base);
      under = Math.max(under, depth);
    }
    w += GAP * Math.max(0, columns.length - 1);
    return { columns: columns, w: w, h: base + under, base: base };
  }

  // ---- Pass 2: places.

  // placeRow gives every cell of a measured row its box, the row's top left corner at x, y.
  function placeRow(measured, x, y, parent, boxes) {
    for (const column of measured.columns) {
      let top = y + measured.base - column.cells[0].base;
      for (const c of column.cells) {
        placeCell(c, x, top, parent, boxes);
        top += c.h + GAP;
      }
      x += column.w + GAP;
    }
  }

  // placeCell gives a cell its box, and notes the box on the cell, where a stage finds the boxes of its cells.
  function placeCell(c, x, y, parent, boxes) {
    const box = { id: c.id, kind: c.kind, x: x, y: y, w: c.w, h: c.h, parent: parent };
    if (c.closed) box.closed = true;
    c.box = box;
    boxes.push(box);
    if (c.row) placeRow(c.row, x + c.inset.x, y + c.inset.y, c.id, boxes);
  }

  // ---- Pass 3: arrows.

  function point(x, y) {
    return { x: x, y: y };
  }

  function midX(box) {
    return box.x + box.w / 2;
  }

  function midY(box) {
    return box.y + box.h / 2;
  }

  // route gives the path of an arrow between two boxes. used holds what the arrows before it took: the lanes,
  // and for two boxes, one above the other, how many arrows join them. Before the lanes are known the map's top
  // is at y 0 and the lanes are above it, at y under 0; lower() moves everything down afterwards.
  function route(from, to, used) {
    const oneAboveTheOther = from.y + from.h <= to.y || to.y + to.h <= from.y;
    if (!oneAboveTheOther) return overTheTop(from, to, used.lanes);
    const pair = JSON.stringify([from.id, to.id].sort());
    const before = used.pairs.get(pair) || 0;
    used.pairs.set(pair, before + 1);
    if (before > 0) return around(from, to, before);
    return straight(from, to) || elbow(from, to);
  }

  // straight is null when the middle of the narrower box is not over or under the other box.
  function straight(from, to) {
    const narrow = from.w <= to.w ? from : to;
    const wide = narrow === from ? to : from;
    const x = midX(narrow);
    if (x < wide.x || x > wide.x + wide.w) return null;
    if (from.y < to.y) return [point(x, from.y + from.h), point(x, to.y)];
    return [point(x, from.y), point(x, to.y + to.h)];
  }

  function elbow(from, to) {
    const x = midX(from);
    const y = midY(to);
    const start = to.y < from.y ? from.y : from.y + from.h;
    const side = x < to.x ? to.x : to.x + to.w;
    return [point(x, start), point(x, y), point(side, y)];
  }

  // around is the path of the n-th arrow after the first between two boxes, one above the other: from the right
  // side of one to the right side of the other, along a line of its own to the right of both.
  function around(from, to, n) {
    const x = Math.max(from.x + from.w, to.x + to.w) + STEP * n;
    const leave = sideY(from, n);
    const meet = sideY(to, n);
    return [point(from.x + from.w, leave), point(x, leave), point(x, meet), point(to.x + to.w, meet)];
  }

  // sideY is where the n-th arrow around is on a box's right side: a step under the last one, and no lower than
  // the corner. A gate's diamond touches its side at the middle alone.
  function sideY(box, n) {
    return midY(box) + (box.kind === "gate" ? 0 : Math.min(STEP * n, box.h / 2));
  }

  function overTheTop(from, to, lanes) {
    const a = midX(from);
    const b = midX(to);
    const y = -LANE * (freeLane(lanes, Math.min(a, b), Math.max(a, b)) + 1);
    return [point(a, from.y), point(a, y), point(b, y), point(b, to.y)];
  }

  // freeLane gives the lowest lane with nothing between lo and hi, and takes that stretch of it. A lane is the
  // list of the stretches taken on it; lane 0 is the lowest.
  function freeLane(lanes, lo, hi) {
    let lane = lanes.findIndex((taken) => taken.every((t) => hi < t.lo || lo > t.hi));
    if (lane < 0) lane = lanes.push([]) - 1;
    lanes[lane].push({ lo: lo, hi: hi });
    return lane;
  }

  // findings is the arrow of a loop, from its reviewers back to its implementer, above its three boxes.
  function findings(loop, byId) {
    const implementer = byId.get(loop.id + "#implementer");
    const checks = byId.get(loop.id + "#checks");
    const reviewers = byId.get(loop.id + "#reviewers");
    const y = Math.min(implementer.y, checks.y, reviewers.y) - PAD / 2;
    const points = [
      point(midX(reviewers), reviewers.y),
      point(midX(reviewers), y),
      point(midX(implementer), y),
      point(midX(implementer), implementer.y),
    ];
    return { from: reviewers.id, to: implementer.id, kind: "findings", implied: false, points: points };
  }

  // lower moves every box and every point down by dy, to make room for the lanes.
  function lower(boxes, arrows, dy) {
    for (const box of boxes) box.y += dy;
    for (const arrow of arrows) {
      for (const p of arrow.points) p.y += dy;
    }
  }

  // ---- The layout.

  // reviewsOf gives, for the id of a node, the ids its reviews refs name, in the view's order.
  function reviewsOf(refs) {
    const reviews = new Map();
    for (const ref of refs) {
      if (ref.kind !== "reviews") continue;
      if (!reviews.has(ref.from)) reviews.set(ref.from, []);
      reviews.get(ref.from).push(ref.to);
    }
    return reviews;
  }

  // heldBy gives, for the id of everything the closed stages and frames hold that has a box when they are open, the
  // id of the stage or the frame: a node of a stage, a node of a body at any depth, and a reviewer of a loop by its
  // session key, which is how a ref names them. What is skipped when the frame is open is skipped here: a node of a
  // kind that is not known has no box, open or closed, and so no arrow. An id that is there twice has its first
  // holder, and the stages come first: a frame in a closed stage is the stage's.
  function heldBy(stages, frames) {
    const held = new Map();
    const known = (kind) => kind === "gate" || PLAIN.includes(kind) || FRAMES.includes(kind);
    const hold = (id, frame) => {
      if (!held.has(id)) held.set(id, frame);
    };
    function walk(node, frame) {
      if (node.kind === "loop") {
        for (const r of node.reviewers || []) if (known(r.kind)) hold(sessionKey(node.id, r.id), frame);
      }
      if (node.kind !== "foreach" && node.kind !== "fanout") return;
      for (const inner of node.body || []) {
        if (!known(inner.kind)) continue;
        hold(inner.id, frame);
        walk(inner, frame);
      }
    }
    for (const stage of stages) {
      for (const node of stage.nodes) {
        hold(node.id, stage.id);
        walk(node, stage.id);
      }
    }
    for (const frame of frames) walk(frame, frame.id);
    return held;
  }

  function layout(view, closed) {
    const refs = view.refs || [];
    const reviews = reviewsOf(refs);
    const named = new Set(Array.isArray(closed) ? closed : []);
    const shut = (view.nodes || []).filter((node) => FRAMES.includes(node.kind) && named.has(node.id));
    const nodeOf = new Map(); // a cell of the top level: its node
    const inRow = [];
    for (const node of view.nodes || []) {
      const c = shut.includes(node) ? closedCell(node) : cell(node, reviews);
      if (!c) continue;
      nodeOf.set(c, node);
      inRow.push(c);
    }
    const columns = columnsOf(inRow, reviews);
    const stages = stagesOf(inRow, columns, refs);
    const shutStages = stages.filter((s) => named.has(s.id));
    const top = measure(shutColumns(columns, shutStages));

    const boxes = [];
    placeRow(top, 0, 0, "", boxes);
    const byId = new Map();
    for (const box of boxes) {
      if (!byId.has(box.id)) byId.set(box.id, box);
    }

    // An end with no box of its own that a closed stage or frame holds is that one's box. `one` holds the two ends and
    // the kind of every ref an end of which moved so: the refs of such a key are one arrow, drawn at the first of them.
    const inShut = shutStages.map((s) => ({ id: s.id, nodes: s.cells.map((c) => nodeOf.get(c)) }));
    const hidden = new Set(inShut.flatMap((s) => s.nodes));
    const held = heldBy(inShut, shut.filter((node) => !hidden.has(node)));
    const boxOf = (id) => {
      const own = byId.get(id);
      return own && own.kind !== "stage" ? own : byId.get(held.get(id));
    };
    const ended = [];
    const one = new Map();
    for (const ref of refs) {
      const from = boxOf(ref.from);
      const to = boxOf(ref.to);
      if (!DRAWN.includes(ref.kind) || !from || !to || from === to) continue;
      const key = JSON.stringify([ref.kind, from.id, to.id]);
      if (from.id !== ref.from || to.id !== ref.to) one.set(key, null);
      ended.push({ key: key, from: from, to: to, kind: ref.kind, implied: ref.implied === true });
    }

    const arrows = [];
    const used = { lanes: [], pairs: new Map() };
    for (const e of ended) {
      const same = one.get(e.key);
      if (same) {
        same.implied = same.implied && e.implied;
        continue;
      }
      const arrow = { from: e.from.id, to: e.to.id, kind: e.kind, implied: e.implied, points: route(e.from, e.to, used) };
      arrows.push(arrow);
      if (one.has(e.key)) one.set(e.key, arrow);
    }
    for (const box of boxes) {
      if (box.kind === "loop" && !box.closed) arrows.push(findings(box, byId));
    }

    const room = LANE * used.lanes.length;
    lower(boxes, arrows, room);
    return { width: farRight(arrows, top.w), height: top.h + room, boxes: boxes, arrows: arrows, stages: stages.map(stageOut) };
  }

  // stageOut is a stage as the result gives it, once its boxes have their places.
  function stageOut(stage) {
    const r = stage.cell ? stage.cell.box : hull(stage.cells.map((c) => c.box));
    return {
      id: stage.id,
      name: stage.name,
      gate: stage.gate,
      nodes: stage.cells.map((c) => c.id),
      x: r.x,
      y: r.y,
      w: r.w,
      h: r.h,
      closed: !!stage.cell,
    };
  }

  // farRight gives the map's width: its boxes', or more when an arrow goes around the last of them.
  function farRight(arrows, width) {
    for (const arrow of arrows) {
      for (const p of arrow.points) width = Math.max(width, p.x);
    }
    return width;
  }

  globalThis.YggLayout = { layout: layout, sessionKey: sessionKey };
})();
