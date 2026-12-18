// The rules of the run's map in the new run view: the colour of a box, the gate, how the map fits its pane, zooms and
// goes to the gate, the words of a box's detail panel, and which half of the lower part is hidden to its edge. It
// draws nothing and knows nothing of the browser; detail.js draws from what it gives. The cases are in
// testdata/runpage/map.test.js. The places of the boxes come from YggLayout (page/layout.js, the file the old page
// uses too), not from here.
//
//   YggMap.stateOf(doc, id)                  ->  the state of the box with that id, by api/run: "todo" when it has none
//   YggMap.gateBox(doc)                      ->  the id of the box the run waits at, or ""
//   YggMap.fit(size, pane, pad, max)         ->  { scale, x, y }: the whole map in the pane, centred, at most max (1)
//   YggMap.zoom(view, dir, pane)             ->  the view one step in (dir 1) or out (-1), about the pane's middle
//   YggMap.centreOn(boxes, id, view, pane)   ->  the view with that box in the middle of the pane
//   YggMap.atGate(boxes, id, pane)           ->  the same at 100%: what Go to the gate does
//   YggMap.percent(view)                     ->  "125%"
//   YggMap.detail(id, doc, view, now)        ->  { title, kind, state, words }: the panel of a box
//   YggMap.hide(hidden, side), show(hidden), canHide(hidden, side)   ->  the halves: "", "map" or "stages" is hidden
//   YggMap.topFrames(view)                   ->  the ids of the loops, foreachs and fanouts of the top level
//   YggMap.collapsible(view, stages)         ->  what folds: the stages (YggLayout's) and those loops
//   YggMap.overviewClosed(view, doc, stages) ->  the ones to collapse in the overview: all but the one at work
//   YggMap.toggle(closed, id), collapseAll(view, stages), allShut(view, stages, closed)   ->  the folds, one at a time and all
//   YggMap.stageState(doc, nodes)            ->  the state of a stage: what its nodes say
//   YggMap.stack(plan, gapX, gapY)           ->  the overview's plan: closed boxes before the open part above it, after it under
//   YggMap.stackWide(plan, gapX, gapY)       ->  the same for a wide, low frame: the closed boxes in columns at the left and the right
//   YggMap.choose(sizes, frame, current)     ->  "tall" or "wide": the arrangement that draws larger in the frame
//   YggMap.reveal(view, stages, closed, id)  ->  the folds without the ones that hide that box
//   YggMap.wheel(view, event, at)            ->  the view after a turn of the wheel: zoom about at, or with shift, across
//   YggMap.fitText(text, width, max, min)    ->  { text, size }: the text smaller to fit width, then cut with an ellipsis
//   YggMap.labelTiers(gates, charWidth, gap) ->  the gates { id, cx } each with a tier, so names on one tier do not touch
//
// A view is { scale, x, y }: a point of the map is at x + scale * point on the pane.
var YggMap = (function () {
  'use strict';

  const STEP = 1.25, LEAST = 0.1, MOST = 4;
  const WORDS = { todo: 'to do', running: 'running', done: 'done', failed: 'failed', paused: 'paused', waiting: 'waiting for you', skipped: 'skipped', interrupted: 'interrupted' };
  const NEEDS = ['failed', 'waiting', 'interrupted', 'paused', 'running']; // what needs a look first, in that order
  const INNER = /^(.+)#(implementer|checks|reviewers)$/; // the three boxes inside a loop

  // ---- The colour of a box

  function stateOf(doc, id) {
    if (!doc) return 'todo';
    const inner = INNER.exec(id);
    const key = inner ? inner[1] : id;
    const own = (doc.nodes || []).find((n) => n.id === key);
    if (own) return own.state;
    // A box only the tasks have, a reviewer's session key: what its tasks say, the state needing a look first.
    const states = [];
    for (const t of doc.tasks || []) for (const n of t.nodes || []) if (n.id === key) states.push(n.state);
    for (const s of NEEDS) if (states.includes(s)) return s;
    return states.length > 0 && states.every((s) => s === 'done' || s === 'skipped') ? 'done' : 'todo';
  }

  function gateBox(doc) {
    return doc && doc.waiting && doc.waiting.box ? doc.waiting.box : '';
  }

  // ---- Fit, zoom, go to the gate

  function fit(size, pane, pad, max) {
    const limit = max === undefined ? 1 : max;
    const room = { w: pane.w - 2 * pad, h: pane.h - 2 * pad };
    if (!(size.width > 0) || !(size.height > 0) || !(room.w > 0) || !(room.h > 0)) return { scale: 1, x: 0, y: 0 };
    const scale = Math.min(room.w / size.width, room.h / size.height, limit);
    return { scale: scale, x: (pane.w - size.width * scale) / 2, y: (pane.h - size.height * scale) / 2 };
  }

  function zoom(view, dir, pane) {
    const scale = Math.min(Math.max(view.scale * (dir > 0 ? STEP : 1 / STEP), LEAST), MOST);
    const mx = pane.w / 2, my = pane.h / 2;
    // The point of the map under the pane's middle stays under it.
    const px = (mx - view.x) / view.scale, py = (my - view.y) / view.scale;
    return { scale: scale, x: mx - px * scale, y: my - py * scale };
  }

  function centreOn(boxes, id, view, pane) {
    const box = (boxes || []).find((b) => b.id === id);
    if (!box) return view;
    return { scale: view.scale, x: pane.w / 2 - (box.x + box.w / 2) * view.scale, y: pane.h / 2 - (box.y + box.h / 2) * view.scale };
  }

  // atGate: Go to the gate puts the gate's box in the middle of the pane at 100%; with no such box, the map at 100%.
  function atGate(boxes, id, pane) {
    return centreOn(boxes, id, { scale: 1, x: 0, y: 0 }, pane);
  }

  function percent(view) { return Math.round(view.scale * 100) + '%'; }

  // ---- The detail panel of a box

  function find(nodes, id) {
    for (const n of nodes || []) {
      if (n.id === id) return n;
      const inner = find(n.body, id) || find(n.reviewers, id);
      if (inner) return inner;
    }
    return null;
  }

  function detail(id, doc, view) {
    const inner = INNER.exec(id);
    const known = find(view && view.nodes, inner ? inner[1] : id);
    const state = stateOf(doc, id);
    return { title: id, kind: known ? known.kind : '', state: state, words: WORDS[state] || state };
  }

  // ---- Loops and stages: what the map folds into one box

  const FRAMES = ['foreach', 'fanout', 'loop'];
  const AT_WORK = ['running', 'waiting'];

  function topFrames(view) {
    return ((view && view.nodes) || []).filter((n) => FRAMES.includes(n.kind)).map((n) => n.id);
  }

  // collapsible: what a person can fold, as the layout's closed list takes it: the stages (from YggLayout's result),
  // then the loops of the top level.
  function collapsible(view, stages) {
    return (stages || []).map((s) => s.id).concat(topFrames(view));
  }

  // aggregate: the state of a group from the states of what it holds; what needs a look first, then what runs.
  function aggregate(list) {
    for (const s of NEEDS) if (list.includes(s)) return s;
    if (list.length > 0 && list.every((s) => s === 'done' || s === 'skipped')) return 'done';
    if (list.length === 0 || list.every((s) => s === 'todo' || s === 'skipped')) return 'todo';
    return 'running';
  }

  function stageState(doc, nodes) { return aggregate(nodes.map((id) => stateOf(doc, id))); }

  // overviewClosed: the overview shows the stage or loop at work open and every other one as one closed box.
  function overviewClosed(view, doc, stages) {
    const stageOf = new Map((stages || []).map((s) => [s.id, s]));
    return collapsible(view, stages).filter((id) => {
      const state = stageOf.has(id) ? stageState(doc, stageOf.get(id).nodes) : stateOf(doc, id);
      return !AT_WORK.includes(state);
    });
  }

  function toggle(closed, id) {
    return closed.includes(id) ? closed.filter((x) => x !== id) : closed.concat([id]);
  }

  function collapseAll(view, stages) { return collapsible(view, stages); }

  // allShut: everything that folds is folded, so the one button offers to expand; else it offers to collapse.
  function allShut(view, stages, closed) {
    const all = collapsible(view, stages);
    return all.length > 0 && all.every((id) => closed.includes(id));
  }

  // ---- The overview's arrangement
  //
  // The layout is one row, left to right, and a run's is too wide for the overview's half of the page. The overview
  // reads top to bottom instead: the closed boxes before the open part (the loops that are done) in a column above it,
  // its left side on the open part's; the open part, which is the work, in the middle; the closed boxes after it (the loops to come) in a
  // column under it, at the right. The arrows of the open part keep their shape. The order the row had is drawn as
  // arrows of kind "order", and they go down a lane of their own, 24 wide, at the left of the open part (in at its left
  // side) and at its right (out of its right side), so they cross none of its arrows. Arrows of the moved boxes are made again. With no open part, or nothing
  // outside it, the plan is as it came.

  const mid = (a, b) => Math.round((a + b) / 2);
  const LANE_W = 24;

  // split finds the open part of a plan and what lies before and after it in the row: the boxes of the top level that are
  // closed or plain before the first frame or stage that is open (lead), and after the last (tail). It gives null when there is
  // no open part or nothing outside it, and the plan is then as it came.
  function split(plan) {
    const top = plan.boxes.filter((b) => b.parent === '').sort((a, b) => a.x - b.x);
    const openStage = new Set();
    for (const s of plan.stages || []) if (!s.closed) for (const id of s.nodes) openStage.add(id);
    const anchor = (b) => (FRAMES.includes(b.kind) && !b.closed) || openStage.has(b.id);
    const first = top.findIndex(anchor);
    if (first < 0) return null;
    let last = top.length - 1;
    while (!anchor(top[last])) last--;
    const lead = top.slice(0, first), tail = top.slice(last + 1);
    if (lead.length === 0 && tail.length === 0) return null;
    const isLead = (id) => lead.some((b) => b.id === id);
    const isTail = (id) => tail.some((b) => b.id === id);
    const isMoved = (id) => isLead(id) || isTail(id);
    return {
      lead, tail, isLead, isTail, isMoved, first: top[first], last: top[last],
      rest: plan.boxes.filter((b) => !isMoved(b.id)),
      kept: plan.arrows.filter((a) => !isMoved(a.from) && !isMoved(a.to)),
    };
  }

  // order gives the pairs the row had, box to box, that touch a box in a column.
  function orderPairs(sp) {
    const seq = [];
    for (let i = 1; i < sp.lead.length; i++) seq.push([sp.lead[i - 1].id, sp.lead[i].id]);
    if (sp.lead.length) seq.push([sp.lead[sp.lead.length - 1].id, sp.first.id]);
    if (sp.tail.length) seq.push([sp.last.id, sp.tail[0].id]);
    for (let i = 1; i < sp.tail.length; i++) seq.push([sp.tail[i - 1].id, sp.tail[i].id]);
    return seq;
  }

  // extent is the box that holds the boxes and the arrows given.
  function extent(boxes, arrows) {
    let minX = Infinity, minY = Infinity, maxX = -Infinity, maxY = -Infinity;
    const see = (x0, y0, x1, y1) => { minX = Math.min(minX, x0); minY = Math.min(minY, y0); maxX = Math.max(maxX, x1); maxY = Math.max(maxY, y1); };
    for (const b of boxes) see(b.x, b.y, b.x + b.w, b.y + b.h);
    for (const a of arrows) for (const p of a.points) see(p.x, p.y, p.x, p.y);
    return { minX, minY, maxX, maxY };
  }

  function stack(plan, gapX, gapY) {
    const sp = split(plan);
    if (!sp) return plan;
    const { lead, tail, isLead, isTail, isMoved, rest } = sp;
    const keptArrows = sp.kept, boxes = plan.boxes;
    // The open part, with the arrows that stay in it, keeps its shape: it goes under the column above, a lane in from the left.
    const { minX, minY, maxX, maxY } = extent(rest, keptArrows);
    const column = (list, x, y, rightAlign, edge) => {
      let at = y;
      return list.map((b) => {
        const r = Object.assign({}, b, { x: rightAlign ? edge - b.w : x, y: at });
        at += b.h + gapY;
        return r;
      });
    };
    const aboveBoxes = column(lead, LANE_W, 0, false, 0); // its left side is the open part's
    const aboveWidth = LANE_W + Math.max(0, ...lead.map((b) => b.w));
    const aboveBottom = aboveBoxes.length ? aboveBoxes[aboveBoxes.length - 1].y + aboveBoxes[aboveBoxes.length - 1].h : 0;
    const dx = LANE_W - minX, dy = (lead.length ? aboveBottom + gapY : 0) - minY;
    const edgeRight = Math.max(maxX + dx, aboveWidth);
    const underBoxes = column(tail, 0, maxY + dy + gapY, true, edgeRight);
    const now = new Map();
    for (const b of aboveBoxes.concat(underBoxes)) now.set(b.id, b);
    const out = boxes.map((b) => now.get(b.id) || Object.assign({}, b, { x: b.x + dx, y: b.y + dy }));
    const at = new Map(out.map((b) => [b.id, b]));

    let margins = 0;
    const P = (x, y) => ({ x: x, y: y });
    // route joins two boxes of which one is in a column, from an edge of the one to an edge of the other.
    function route(fromId, toId, order) {
      const f = at.get(fromId), t = at.get(toId);
      const fcx = f.x + f.w / 2, tcx = t.x + t.w / 2, fcy = f.y + f.h / 2, tcy = t.y + t.h / 2;
      if ((isLead(fromId) && isTail(toId)) || (isTail(fromId) && isLead(toId))) {
        // Round the left margin: out of the left side of the box above, down, and into the left side of the box under.
        const k = 8 * ++margins, l = isLead(fromId) ? f : t, u = isLead(fromId) ? t : f;
        const path = [P(l.x, l.y + l.h / 2), P(-k, l.y + l.h / 2), P(-k, u.y + u.h / 2), P(u.x, u.y + u.h / 2)];
        return isLead(fromId) ? path : path.reverse();
      }
      if (order && isLead(toId) === false && isLead(fromId) && !isTail(toId)) {
        // Out of the column above, down the lane at the left of the open part, and in at its left side.
        const y = mid(f.y + f.h, t.y);
        return [P(fcx, f.y + f.h), P(fcx, y), P(LANE_W / 2, y), P(LANE_W / 2, tcy), P(t.x, tcy)];
      }
      if (order && isTail(toId) && !isMoved(fromId)) {
        // Out of the right side of the open part, down the lane at its right, and in at the top of the box: as the lane at
        // the left brings the order in, with the side and the end the other way round.
        const lane = edgeRight + LANE_W / 2, y = mid(f.y + f.h, t.y);
        return [P(f.x + f.w, fcy), P(lane, fcy), P(lane, y), P(tcx, y), P(tcx, t.y)];
      }
      // Else down or up, from the bottom or top of the one to the top or bottom of the other.
      const down = f.y + f.h <= t.y, y0 = down ? f.y + f.h : f.y, y1 = down ? t.y : t.y + t.h, y = mid(y0, y1);
      return fcx === tcx ? [P(fcx, y0), P(tcx, y1)] : [P(fcx, y0), P(fcx, y), P(tcx, y), P(tcx, y1)];
    }
    const arrows = keptArrows.map((a) => Object.assign({}, a, { points: a.points.map((p) => P(p.x + dx, p.y + dy)) }));
    for (const a of plan.arrows) if (isMoved(a.from) || isMoved(a.to)) arrows.push(Object.assign({}, a, { points: route(a.from, a.to, false) }));
    for (const [from, to] of orderPairs(sp)) arrows.push({ from: from, to: to, kind: 'order', implied: false, points: route(from, to, true) });

    const stages = (plan.stages || []).map((s) => (s.closed ? s : Object.assign({}, s, { x: s.x + dx, y: s.y + dy })));
    const bottom = underBoxes.length ? underBoxes[underBoxes.length - 1].y + underBoxes[underBoxes.length - 1].h : maxY + dy;
    return { width: tail.length ? edgeRight + LANE_W : edgeRight, height: bottom, boxes: out, arrows: arrows, stages: stages };
  }

  // ---- The wide arrangement
  //
  // For a frame that is wide and low (an ultra-wide screen, the table hidden) the tall arrangement above is limited by its
  // height. Here the loops done stand in a column at the left, the open part in the middle, and the loops to come in a
  // column at the right, each centred on the open part, which is in the middle of the drawing: as high as the part, or the column that is higher, with as much above the part as below it. The order goes level
  // through the gap between the open part and a column, out of one side and in at the other; an arrow from a column to the
  // other goes round the margins and over the top.

  function stackWide(plan, gapX, gapY) {
    const sp = split(plan);
    if (!sp) return plan;
    const { lead, tail, isLead, isTail, isMoved, rest } = sp;
    const { minX, minY, maxX, maxY } = extent(sp.rest, sp.kept);
    const column = (list, x, y0) => {
      let y = y0;
      return list.map((b) => { const r = Object.assign({}, b, { x: x, y: y }); y += b.h + gapY; return r; });
    };
    const height = (list) => (list.length ? list.reduce((sum, b) => sum + b.h, 0) + gapY * (list.length - 1) : 0);
    const leadWidth = Math.max(0, ...lead.map((b) => b.w)), tailWidth = Math.max(0, ...tail.map((b) => b.w));
    // Each column is centred on the open part, the current loop, and the loop is in the middle of the drawing. How far the drawing
    // goes above the loop's middle (a lane of arrows, the column) and below it gives where the loop's middle is: when a column is
    // higher than the loop, the drawing is as high above the loop as it is below it, whichever of the two reaches further.
    const shown = rest.filter((b) => b.parent === '');
    const loopTop = Math.min(...shown.map((b) => b.y)), loopBottom = Math.max(...shown.map((b) => b.y + b.h));
    const loopMid = (loopTop + loopBottom) / 2;
    const reach = Math.max(height(lead), height(tail)) / 2; // how far a column goes above and below the loop's middle
    let up = Math.max(loopMid - minY, reach), down = Math.max(maxY - loopMid, reach);
    if (reach * 2 > loopBottom - loopTop) up = down = Math.max(up, down);
    up = Math.ceil(up); down = Math.ceil(down);
    const dx = (lead.length ? leadWidth + gapX : 0) - minX, dy = up - loopMid;
    const leadTop = Math.round(up - height(lead) / 2), tailTop = Math.round(up - height(tail) / 2);
    const above = column(lead, 0, leadTop);
    const tailX = maxX + dx + gapX;
    const under = column(tail, tailX, tailTop);
    const now = new Map();
    for (const b of above.concat(under)) now.set(b.id, b);
    const out = plan.boxes.map((b) => now.get(b.id) || Object.assign({}, b, { x: b.x + dx, y: b.y + dy }));
    const at = new Map(out.map((b) => [b.id, b]));

    let margins = 0;
    const P = (x, y) => ({ x: x, y: y });
    function route(fromId, toId) {
      const f = at.get(fromId), t = at.get(toId);
      const fcx = f.x + f.w / 2, tcx = t.x + t.w / 2, fcy = f.y + f.h / 2, tcy = t.y + t.h / 2;
      if ((isLead(fromId) && isTail(toId)) || (isTail(fromId) && isLead(toId))) {
        // Round the left margin, over the top, and down the right margin into the right side of the box at the right.
        const k = 8 * ++margins, l = isLead(fromId) ? f : t, u = isLead(fromId) ? t : f;
        const path = [P(l.x, l.y + l.h / 2), P(-k, l.y + l.h / 2), P(-k, -k), P(u.x + u.w + k, -k), P(u.x + u.w + k, u.y + u.h / 2), P(u.x + u.w, u.y + u.h / 2)];
        return isLead(fromId) ? path : path.reverse();
      }
      if ((isLead(fromId) && isLead(toId)) || (isTail(fromId) && isTail(toId))) { // along its column
        const down = f.y < t.y, y0 = down ? f.y + f.h : f.y, y1 = down ? t.y : t.y + t.h, y = mid(y0, y1);
        return fcx === tcx ? [P(fcx, y0), P(tcx, y1)] : [P(fcx, y0), P(fcx, y), P(tcx, y), P(tcx, y1)];
      }
      // Between a column and the open part: out of the side that faces, level to the middle of the gap, up or down, and in.
      const fromLeft = f.x < t.x, out0 = fromLeft ? f.x + f.w : f.x, into = fromLeft ? t.x : t.x + t.w, x = mid(out0, into);
      return fcy === tcy ? [P(out0, fcy), P(into, tcy)] : [P(out0, fcy), P(x, fcy), P(x, tcy), P(into, tcy)];
    }
    const arrows = sp.kept.map((a) => Object.assign({}, a, { points: a.points.map((p) => P(p.x + dx, p.y + dy)) }));
    for (const a of plan.arrows) if (isMoved(a.from) || isMoved(a.to)) arrows.push(Object.assign({}, a, { points: route(a.from, a.to) }));
    for (const [from, to] of orderPairs(sp)) arrows.push({ from: from, to: to, kind: 'order', implied: false, points: route(from, to) });

    const stages = (plan.stages || []).map((s) => (s.closed ? s : Object.assign({}, s, { x: s.x + dx, y: s.y + dy })));
    const right = tail.length ? tailX + tailWidth : maxX + dx;
    return { width: right + 8 * margins, height: up + down, boxes: out, arrows: arrows, stages: stages };
  }

  // ---- Which arrangement

  // choose: the arrangement that draws the current loop larger. The loop is the same in both, only moved, so it is drawn as large
  // as the map is: the one whose map has the larger scale in the frame, in both ways at once. With nothing to tell them apart,
  // or no frame, the arrangement stays as it is.
  function choose(sizes, frame, current) {
    const scale = (s) => (s.width > 0 && s.height > 0 ? Math.min(frame.w / s.width, frame.h / s.height) : 0);
    if (!(frame.w > 0) || !(frame.h > 0)) return current;
    const tall = scale(sizes.tall), wide = scale(sizes.wide);
    if (tall === wide) return current;
    return wide > tall ? 'wide' : 'tall';
  }

  // ---- Go to the gate when what holds it is folded

  // holder gives the node of the top level that holds the box with this id, at any depth, or null.
  function holder(view, id) {
    const inner = INNER.exec(id);
    const want = inner ? inner[1] : id;
    const has = (n) => n.id === want || (n.body || []).some(has) || (n.reviewers || []).some(has);
    return ((view && view.nodes) || []).find(has) || null;
  }

  // reveal gives the folded stages and loops without those that hide the box: the loop of the top level that holds it,
  // and the stage that holds that. Else, or when the box is not on the map, the folds as they were.
  function reveal(view, stages, closed, id) {
    const top = id === '' ? null : holder(view, id);
    if (!top) return closed;
    const hiding = new Set([top.id]);
    for (const s of stages || []) if (s.nodes.includes(top.id)) hiding.add(s.id);
    return closed.filter((x) => !hiding.has(x));
  }

  // ---- The wheel

  function wheel(view, ev, at) {
    // With shift the wheel moves the map across; so does a turn across (a second wheel, a tilt) with none.
    if (ev.shiftKey || (ev.deltaX !== 0 && ev.deltaY === 0)) {
      const d = ev.deltaX !== 0 ? ev.deltaX : ev.deltaY;
      return { scale: view.scale, x: view.x - d, y: view.y };
    }
    const scale = Math.min(Math.max(view.scale * Math.exp(-ev.deltaY * 0.0015), LEAST), MOST);
    const px = (at.x - view.x) / view.scale, py = (at.y - view.y) / view.scale;
    return { scale: scale, x: at.x - px * scale, y: at.y - py * scale };
  }

  // ---- Text in a box. The map's mono face is 0.6 of its size wide at every letter.

  const ADVANCE = 0.6;

  function fitText(text, width, max, min) {
    const size = Math.min(max, width / (text.length * ADVANCE));
    if (size >= min) return { text: text, size: size };
    const room = Math.floor(width / (min * ADVANCE));
    return { text: text.slice(0, room - 1) + '\u2026', size: min };
  }

  // labelTiers: a gate's name is written under its diamond, wider than the diamond and its gap, so the names of two near
  // gates would lie on one another. Each name goes to the first tier (a line lower each) where it touches none.
  function labelTiers(gates, charWidth, gap) {
    const placed = [];
    return gates.slice().sort((a, b) => a.cx - b.cx).map((g) => {
      const half = (g.id.length * charWidth) / 2;
      let tier = 0;
      while (placed.some((p) => p.tier === tier && Math.abs(p.cx - g.cx) < p.half + half + gap)) tier++;
      placed.push({ cx: g.cx, half: half, tier: tier });
      return { id: g.id, cx: g.cx, tier: tier };
    });
  }

  // ---- Hide to the edge: only one half at a time

  const SIDES = ['map', 'stages'];

  function canHide(hidden, side) { return hidden === '' && SIDES.includes(side); }
  function hide(hidden, side) { return canHide(hidden, side) ? side : hidden; }
  function show() { return ''; }

  // loopStamps gives, for each loop of the view at any depth, what its serpent on the map depends on: the stamp of its node and its
  // reviewers' (at the run's graph level and in every task) and the loop's state. The key is "map:" and the loop's id. The
  // serpent of a loop turns when the stamp changes while the loop runs.
  function loopStamps(view, doc) {
    const out = {};
    if (!view || !doc) return out;
    const lists = [doc.nodes || []].concat((doc.tasks || []).map((t) => t.nodes || []));
    function walk(list) {
      for (const n of list || []) {
        if (n.kind === 'loop') {
          const ids = [n.id].concat((n.reviewers || []).map((r) => n.id + '-' + r.id));
          const held = [];
          for (const l of lists) for (const x of l) if (ids.includes(x.id)) held.push(x.id + ':' + x.state + ':' + (x.last || '') + (x.loop ? ':' + x.loop.phase + x.loop.attempt : ''));
          out['map:' + n.id] = { stamp: held.join('|'), state: stateOf(doc, n.id) };
        }
        walk(n.body);
      }
    }
    walk(view.nodes);
    return out;
  }

  return { loopStamps: loopStamps, stateOf: stateOf, gateBox: gateBox, fit: fit, zoom: zoom, centreOn: centreOn, atGate: atGate, percent: percent, detail: detail, topFrames: topFrames, words: function (state) { return WORDS[state] || state; }, stack: stack, stackWide: stackWide, choose: choose, reveal: reveal, collapsible: collapsible, aggregate: aggregate, stageState: stageState, allShut: allShut, overviewClosed: overviewClosed, toggle: toggle, collapseAll: collapseAll, wheel: wheel, fitText: fitText, labelTiers: labelTiers, canHide: canHide, hide: hide, show: show, hidden: '' };
})();
