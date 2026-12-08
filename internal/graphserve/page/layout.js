// The layout of the graph editor's map: from a view document (ygg.graph-view/v1) to the place of every box and
// the path of every arrow. It draws nothing and knows nothing of the browser; the page draws from its result.
//
//   YggLayout.layout(view)  ->  { width, height, boxes, arrows }
//   a box:    { id, kind, x, y, w, h, parent }      x and y are its top left corner on the map
//   an arrow: { from, to, kind, implied, points }   points are { x, y }, from the from box to the to box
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
// - One arrow for each ref of kind back_to, reruns, reviews, over or deviation_from whose two ends have a box,
//   in the view's order, with the ref's implied. Then one of kind findings for each loop, from <loop>#reviewers
//   to <loop>#implementer.
// - Every run of an arrow is level or upright. An arrow leaves a box and meets a box on its edge, and at the
//   middle of a side unless it is the straight arrow below. A gate's diamond has its corners there.
// - Straight: when one box is above the other and the middle of the narrower one is over the other, the arrow
//   is one upright run between the two sides that face, through that middle. A reviews arrow is this one.
// - An elbow: when one box is above the other and not over it, the arrow leaves the top or the bottom of its
//   from box, goes to the height of the middle of its to box, and turns into that box's near side.
// - Over the top: in every other case (two boxes side by side, or one in the other) the arrow goes up from the
//   top of its from box, along a lane above the whole map, and down to the top of its to box. Lanes are 16
//   apart and the lowest is 16 above the map. An arrow takes the lowest lane that no arrow before it uses
//   between its two ends.
// - Findings: up from the top of the reviewers, along a line 8 above the loop's three boxes, in the frame's
//   padding, and down to the top of the implementer.
// - An arrow runs through neither of the two boxes it joins, unless one of them holds the other. It knows no
//   other box, so it may cross one that lies between them.
//
// What is skipped, without an error: a node of a kind that is not named here, with what it holds; reviewers of a
// node that is no loop and a body of a node that is no foreach or fanout; a ref of another kind (from and input
// are labels in the fields); a ref with an end that has no box.
(function () {
  "use strict";

  const BOX_W = 176; // a plain box
  const BOX_H = 48;
  const GATE = 28; // a gate's square
  const PAD = 16; // a frame's padding
  const CAPTION = 24; // a frame's caption, above the padding
  const GAP = 32; // between siblings
  const LANE = 16; // between two lanes above the map
  const PLAIN = ["exec", "agent", "merge", "pointer", "publish", "tasks", "init", "grade", "reviewer"];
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

  function loopParts(node, reviews) {
    return [
      plain(node.id + "#implementer", "implementer"),
      plain(node.id + "#checks", "checks"),
      reviewersBox(node.id + "#reviewers", cells(node.reviewers, reviews)),
    ];
  }

  // The reviewers of a loop are one column, with no padding around it.
  function reviewersBox(id, reviewers) {
    if (reviewers.length === 0) return plain(id, "reviewers");
    const inner = measure([{ cells: reviewers }]);
    return { id: id, kind: "reviewers", w: inner.w, h: inner.h, base: inner.base, row: inner, inset: { x: 0, y: 0 } };
  }

  // row puts cells in columns, left to right. A cell that reviews a cell before it in the row joins that cell's
  // column, under what the column holds; every other cell starts a column. reviews gives, for an id, the ids it
  // reviews.
  function row(cells, reviews) {
    const columns = [];
    const columnOf = new Map(); // the id of a cell of this row: its column
    for (const c of cells) {
      const reviewed = (reviews.get(c.id) || []).find((id) => columnOf.has(id));
      let column = columnOf.get(reviewed);
      if (!column) {
        column = { cells: [] };
        columns.push(column);
      }
      column.cells.push(c);
      columnOf.set(c.id, column);
    }
    return measure(columns);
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

  // placeRow gives every cell of a row its box, the row's top left corner at x, y.
  function placeRow(row, x, y, parent, boxes) {
    for (const column of row.columns) {
      let top = y + row.base - column.cells[0].base;
      for (const c of column.cells) {
        placeCell(c, x, top, parent, boxes);
        top += c.h + GAP;
      }
      x += column.w + GAP;
    }
  }

  function placeCell(c, x, y, parent, boxes) {
    boxes.push({ id: c.id, kind: c.kind, x: x, y: y, w: c.w, h: c.h, parent: parent });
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

  // route gives the path of an arrow between two boxes. Before the lanes are known the map's top is at y 0 and
  // the lanes are above it, at y under 0; lower() moves everything down afterwards.
  function route(from, to, lanes) {
    const oneAboveTheOther = from.y + from.h <= to.y || to.y + to.h <= from.y;
    if (!oneAboveTheOther) return overTheTop(from, to, lanes);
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

  function layout(view) {
    const refs = view.refs || [];
    const reviews = reviewsOf(refs);
    const top = row(cells(view.nodes, reviews), reviews);

    const boxes = [];
    placeRow(top, 0, 0, "", boxes);
    const byId = new Map();
    for (const box of boxes) {
      if (!byId.has(box.id)) byId.set(box.id, box);
    }

    const arrows = [];
    const lanes = [];
    for (const ref of refs) {
      const from = byId.get(ref.from);
      const to = byId.get(ref.to);
      if (!DRAWN.includes(ref.kind) || !from || !to) continue;
      arrows.push({ from: ref.from, to: ref.to, kind: ref.kind, implied: ref.implied === true, points: route(from, to, lanes) });
    }
    for (const box of boxes) {
      if (box.kind === "loop") arrows.push(findings(box, byId));
    }

    const room = LANE * lanes.length;
    lower(boxes, arrows, room);
    return { width: top.w, height: top.h + room, boxes: boxes, arrows: arrows };
  }

  globalThis.YggLayout = { layout: layout };
})();
