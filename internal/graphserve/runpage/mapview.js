// The drawing of the run's map, in the new run view: one <svg> from the layout YggLayout gives (page/layout.js, the
// file the old page uses too), each box in the colour of its node's state in api/run, the gate in orange. It reads
// the rules of map.js and writes nothing but the elements it returns. Every colour is a token, set by page.css.
//
//   YggMapView.plan(view, closed)              ->  the layout of a view with the loops of closed drawn closed, or null
//   YggMapView.stages(view)                    ->  the stages the layout works out, which fold like loops
//   YggMapView.svg(plan, doc, opts)            ->  an <svg>; opts: { words: boolean, pick: function(id) | null, toggle: function(id) | null,
//                                                  turn: function(id) | null }; turn says whether a loop's serpent ring turns now
//   YggMapView.size(plan), .origin             ->  the svg's size in pixels, and where the map's 0, 0 is in it
//
// The svg's groups: <g class="arrows"> then <g class="boxes">; a box is <g class="box state-X" data-id>, the gate's
// also "gate-box". With opts.pick a box is a button to the keyboard and its press calls pick(id).
var YggMapView = (function () {
  'use strict';
  var NS = 'http://www.w3.org/2000/svg';

  // ORIGIN is where the map's 0, 0 is in the svg: room for a gate's name and "waits for you", and for an arrow that goes around.
  var ORIGIN = { x: 16, y: 40 };
  var BOTTOM = 72; // under the map: gate names, which go a line lower each when they would touch

  function el(tag, attrs, text) {
    var e = document.createElementNS(NS, tag);
    for (var k in attrs || {}) e.setAttribute(k, attrs[k]);
    if (text !== undefined) e.textContent = text;
    return e;
  }

  // plan lays the view out with the loops of closed drawn as one box each; null when there is nothing to draw.
  function plan(view, closed) {
    if (!view || !view.nodes || view.nodes.length === 0) return null;
    var p = YggLayout.layout(view, closed || []);
    return p.boxes.length === 0 ? null : p;
  }

  // stages are the stages of a view as the layout works them out (design, spec, ui and plan of the software pack):
  // each folds into one box, like a loop.
  function stages(view) {
    return view && view.nodes && view.nodes.length > 0 ? YggLayout.layout(view).stages : [];
  }

  function label(box) {
    var inner = /#(implementer|checks|reviewers)$/.exec(box.id);
    return inner ? inner[1] : box.id;
  }

  var FRAME_KINDS = ['foreach', 'fanout', 'loop'];
  var CHAR = 0.6; // the mono face's advance, in em

  // words writes a line that fits the width: smaller first, then cut, and the whole text in a tooltip when it was cut.
  function words(cls, text, x, y, width, max, min) {
    var fit = YggMap.fitText(text, width, max, min);
    var t = el('text', { 'class': cls, x: x, y: y, 'font-size': fit.size.toFixed(2) }, fit.text);
    if (fit.text !== text) t.append(el('title', {}, text));
    return t;
  }

  // chevron is the glyph of a loop's toggle: up to collapse an open loop, down to open a closed one.
  function toggle(box, closed, opts, what) {
    var name = (closed ? 'Expand ' : 'Collapse ') + what;
    var g = el('g', { 'class': 'toggle', role: 'button', tabindex: '0', 'aria-label': name });
    var x = box.x + box.w - 24, y = box.y + 4;
    g.append(el('title', {}, name), el('rect', { 'class': 'hit', x: x, y: y, width: 20, height: 20, rx: 3 }));
    g.append(el('path', { 'class': 'chev', transform: 'translate(' + (x + 4) + ' ' + (y + 4) + ') scale(0.5)', d: closed ? 'm6 9 6 6 6-6' : 'm18 15-6-6-6 6' }));
    function go(e) { e.stopPropagation(); e.preventDefault(); opts.toggle(box.id); }
    g.addEventListener('click', go);
    g.addEventListener('pointerdown', function (e) { e.stopPropagation(); });
    g.addEventListener('keydown', function (e) { if (e.key === 'Enter' || e.key === ' ') go(e); });
    return g;
  }

  // stageMark is the column an open stage is marked with, around its boxes: they do not move, and the columns of two
  // stages never meet. It has the stage's name, and the toggle that folds it.
  function stageMark(s, p, doc, opts) {
    var x = s.x - 12, w = s.w + 24, top = -32, h = p.height + 32 + 28;
    var g = el('g', { 'class': 'stagemark state-' + YggMap.stageState(doc, s.nodes), 'data-id': s.id });
    g.append(el('rect', { 'class': 'column', x: x, y: top, width: w, height: h, rx: 6 }));
    g.append(words('name', s.name, x + 10, top + 18, w - 48, 13, 9));
    if (opts.toggle) g.append(toggle({ id: s.id, x: x, y: top, w: w }, false, opts, s.name));
    return g;
  }

  // ring is a loop's serpent, 14 px, in the colour of its state and closed when the loop is done (The Serpent Rule). It stands in
  // the 16 px padding under what an open loop holds, and at the top right of a closed one. It turns once when turns is true.
  function ring(x, y, state, turns) {
    var mark = YggRun.mark(state);
    var outer = el('g', { transform: 'translate(' + x + ' ' + y + ') scale(' + (14 / 24).toFixed(4) + ')', 'aria-hidden': 'true' });
    var inner = el('g', { 'class': 'mapring ' + mark.color + (turns ? ' turn' : '') });
    var c = el('circle', { cx: 12, cy: 12, r: 8 });
    if (!mark.closed) c.setAttribute('stroke-dasharray', '41.9 8.4');
    inner.append(c);
    outer.append(inner);
    return outer;
  }

  function drawBox(box, holders, doc, gate, opts, tiers, byStage) {
    var info = byStage.get(box.id); // a closed stage's box has the stage's name and state
    var state = info ? YggMap.stageState(doc, info.nodes) : YggMap.stateOf(doc, box.id);
    var isGate = box.kind === 'gate';
    var frame = holders.has(box.id);
    var shut = !!box.closed;
    var cls = 'box state-' + state + (frame ? ' frame' : '') + (shut ? ' closed' : '') + (isGate ? ' diamond' : '') + (box.id === gate ? ' gate-box' : '');
    var g = el('g', { 'class': cls, 'data-id': box.id });
    var inside = box.w - 24;
    if (isGate) {
      var cx = box.x + box.w / 2, cy = box.y + box.h / 2;
      g.append(el('rect', { 'class': 'shape', x: box.x, y: box.y, width: box.w, height: box.h, transform: 'rotate(45 ' + cx + ' ' + cy + ')' }));
      var tier = tiers.get(box.id) || 0, ty = box.y + box.h + 18 + tier * 13;
      if (tier > 0) g.append(el('line', { 'class': 'leader', x1: cx, y1: box.y + box.h + 4, x2: cx, y2: ty - 10 }));
      g.append(el('text', { 'class': 'name tier', x: cx, y: ty, 'text-anchor': 'middle', 'font-size': 11 }, box.id));
    } else if (shut) {
      // A closed loop: two boxes, one behind the other, the sign that it holds more.
      g.append(el('rect', { 'class': 'shape back', x: box.x + 6, y: box.y + 6, width: box.w - 6, height: box.h - 6, rx: 6 }));
      g.append(el('rect', { 'class': 'shape', x: box.x, y: box.y, width: box.w - 6, height: box.h - 6, rx: 6 }));
      g.append(words('name', info ? info.name : box.id, box.x + 12, box.y + 22, inside - 24, 13, 9));
      g.append(words('words', box.kind + ' · ' + YggMap.words(state), box.x + 12, box.y + 42, inside - 6, 11, 8));
      if (box.kind === 'loop' && !info) g.append(ring(box.x + box.w - 6 - 12 - 14, box.y + 8, state, !!(opts.turn && opts.turn(box.id))));
    } else if (frame) {
      g.append(el('rect', { 'class': 'shape', x: box.x, y: box.y, width: box.w, height: box.h, rx: 6 }));
      g.append(words('name', label(box), box.x + 12, box.y + 18, box.w - 48, 13, 9));
      if (box.kind === 'loop') g.append(ring(box.x + 12, box.y + box.h - 15, state, !!(opts.turn && opts.turn(box.id))));
    } else {
      g.append(el('rect', { 'class': 'shape', x: box.x, y: box.y, width: box.w, height: box.h, rx: 4 }));
      g.append(words('name', label(box), box.x + 12, box.y + 20, inside, 13, 9));
      if (opts.words) g.append(words('words', (box.kind || '') + ' · ' + YggMap.detail(box.id, doc, null).words, box.x + 12, box.y + 38, inside, 11, 8));
    }
    if (box.id === gate) {
      g.append(el('text', { 'class': 'waits', x: box.x + box.w / 2, y: box.y - 10, 'text-anchor': 'middle' }, 'waits for you'));
    }
    var top = box.parent === '' && (FRAME_KINDS.indexOf(box.kind) >= 0 || !!info);
    if (opts.toggle && top && (frame || shut)) g.append(toggle(box, shut, opts, info ? info.name : box.id));
    if (opts.pick) {
      g.setAttribute('tabindex', '0');
      g.setAttribute('role', 'button');
      g.setAttribute('aria-label', 'Detail of ' + box.id);
      g.addEventListener('click', function (e) { e.stopPropagation(); opts.pick(box.id); });
      g.addEventListener('keydown', function (e) { if (e.target === g && (e.key === 'Enter' || e.key === ' ')) { e.preventDefault(); opts.pick(box.id); } });
    }
    return g;
  }

  function svg(p, doc, opts) {
    opts = opts || {};
    var gate = YggMap.gateBox(doc);
    var w = p.width + 2 * ORIGIN.x, h = p.height + ORIGIN.y + BOTTOM;
    var root = el('svg', { 'class': 'mapsvg', xmlns: NS, viewBox: '0 0 ' + w + ' ' + h, width: w, height: h, role: 'img', 'aria-label': 'The run\'s map' });
    var defs = el('defs');
    var marker = el('marker', { id: 'head', markerWidth: 8, markerHeight: 8, refX: 7, refY: 4, orient: 'auto' });
    marker.append(el('path', { 'class': 'head', d: 'M0 0L8 4L0 8z' }));
    defs.append(marker);
    var arrows = el('g', { 'class': 'arrows' });
    p.arrows.forEach(function (a) {
      arrows.append(el('polyline', {
        'class': 'arrow' + (a.implied ? ' implied' : '') + (a.kind === 'order' ? ' order' : ''),
        points: a.points.map(function (pt) { return pt.x + ',' + pt.y; }).join(' '),
        'marker-end': 'url(#head)'
      }));
    });
    var holders = new Set(p.boxes.map(function (b) { return b.parent; }));
    var boxes = el('g', { 'class': 'boxes' });
    // Frames first, so a box inside one is drawn over it.
    var ordered = p.boxes.filter(function (b) { return holders.has(b.id); }).concat(p.boxes.filter(function (b) { return !holders.has(b.id); }));
    var tiers = new Map();
    YggMap.labelTiers(p.boxes.filter(function (b) { return b.kind === 'gate'; }).map(function (b) { return { id: b.id, cx: b.x + b.w / 2 }; }), 11 * CHAR, 6)
      .forEach(function (g) { tiers.set(g.id, g.tier); });
    var byStage = new Map(p.stages.map(function (s) { return [s.id, s]; }));
    var marks = el('g', { 'class': 'stagemarks' });
    p.stages.forEach(function (s) { if (!s.closed) marks.append(stageMark(s, p, doc, opts)); });
    ordered.forEach(function (b) { boxes.append(drawBox(b, holders, doc, gate, opts, tiers, byStage)); });
    var sheet = el('g', { transform: 'translate(' + ORIGIN.x + ' ' + ORIGIN.y + ')' });
    sheet.append(marks, arrows, boxes);
    root.append(defs, sheet);
    return root;
  }

  return { plan: plan, stages: stages, svg: svg, origin: ORIGIN, size: function (p) { return { width: p.width + 2 * ORIGIN.x, height: p.height + ORIGIN.y + BOTTOM }; } };
})();
