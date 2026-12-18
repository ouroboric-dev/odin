// The new run view: the bar, the run list, and the picking of a run. It reads api/runs, writes nothing but text and the
// choice of a mode, and draws what YggRuns (runs.js) says; the panel of the run picked is detail.js's.
//
//   #menu-button, #menu         the menu: Runs, and Packs, which is for later
//   #counts                     the bar's counts: "2 need you · 1 failed"
//   #settings-button, #settings the settings: the mode, light, dark or system
//   #run-groups                 the five groups of runs; each head folds its group, Done starts folded
//   #runs-note                  why the list is not there, when it is not
//   #detail                     the panel of the run picked: detail.js draws it (the top, the decide box, the table)
(function () {
  'use strict';
  var NO_STORE = { cache: 'no-store' };
  var RUNS_PACE = 15000;
  var SVG = 'http://www.w3.org/2000/svg';
  var folds = {};   // group key -> open, once a person folded or opened it
  var last = null;  // the last list that came
  var picked = ''; // the run picked

  function byId(id) { return document.getElementById(id); }
  function make(tag, cls, text) {
    var el = document.createElement(tag);
    if (cls) el.className = cls;
    if (text !== undefined) el.textContent = text;
    return el;
  }

  // ---- The menu and the settings: one open at a time, closed by Escape or a click outside
  function pop(button, panel) {
    function show(on) {
      panel.hidden = !on;
      button.setAttribute('aria-expanded', String(on));
    }
    button.addEventListener('click', function () {
      var on = panel.hidden;
      closePops();
      show(on);
    });
    return show;
  }
  var pops = [];
  function closePops() { pops.forEach(function (show) { show(false); }); }

  // ---- The list
  function ring(mark) {
    var svg = document.createElementNS(SVG, 'svg');
    svg.setAttribute('class', 'ring ' + mark.color);
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('aria-hidden', 'true');
    var c = document.createElementNS(SVG, 'circle');
    c.setAttribute('cx', '12'); c.setAttribute('cy', '12'); c.setAttribute('r', '8');
    if (!mark.closed) c.setAttribute('stroke-dasharray', '41.9 8.4'); // the ring is open
    svg.append(c);
    return svg;
  }

  function runItem(entry, key, now) {
    var item = make('li'), button = make('button', 'run');
    button.type = 'button';
    button.dataset.run = entry.id;
    if (entry.id === picked) button.setAttribute('aria-current', 'true');
    var text = make('span');
    var top = make('span', 'id', entry.id);
    var line = make('span', 'words ' + key, YggRuns.words(entry, now));
    text.append(top);
    if (!entry.error && entry.graph) text.append(make('span', 'graph', entry.graph));
    text.append(make('br'), line);
    button.append(ring(YggRuns.mark(entry)), text);
    button.addEventListener('click', function () { pick(entry.id); });
    item.append(button);
    return item;
  }

  function groupBlock(g, now) {
    var open = g.key in folds ? folds[g.key] : g.open;
    var wrap = make('section'), head = make('button', 'head ' + g.key);
    var list = make('ul', 'runs');
    head.type = 'button';
    head.dataset.group = g.key;
    head.setAttribute('aria-expanded', String(open));
    head.setAttribute('aria-controls', 'runs-' + g.key);
    head.append(byId('chevron').content.firstElementChild.cloneNode(true), make('span', '', g.title), make('span', 'count', String(g.runs.length)));
    list.id = 'runs-' + g.key;
    list.hidden = !open;
    g.runs.forEach(function (entry) { list.append(runItem(entry, g.key, now)); });
    head.addEventListener('click', function () {
      var now = list.hidden; // the group opens when it was folded
      folds[g.key] = now;
      list.hidden = !now;
      head.setAttribute('aria-expanded', String(now));
    });
    wrap.append(head, list);
    return wrap;
  }

  // show draws the list, and keeps the focus on the button that had it.
  function show(doc) {
    var area = byId('run-groups');
    var focused = area.contains(document.activeElement) ? document.activeElement : null;
    var again = focused ? (focused.dataset.run ? '[data-run="' + CSS.escape(focused.dataset.run) + '"]' : '[data-group="' + focused.dataset.group + '"]') : '';
    var groups = YggRuns.group(doc.runs), now = Date.now();
    area.replaceChildren();
    groups.forEach(function (g) { area.append(groupBlock(g, now)); });
    byId('counts').textContent = YggRuns.counts(groups);
    document.title = YggRuns.title(groups);
    if (again) { var back = area.querySelector(again); if (back) back.focus(); }
  }

  function note(words) {
    var el = byId('runs-note');
    el.textContent = words;
    el.hidden = words === '';
  }

  function pick(id) {
    picked = id;
    if (location.hash !== '#run=' + id) history.replaceState(null, '', '#run=' + encodeURIComponent(id));
    if (last) show(last);
    YggDetail.open(id);
  }

  async function list() {
    var res;
    try {
      res = await fetch('api/runs', NO_STORE);
    } catch (e) {
      note('The runs could not be listed. ' + e.message);
      return;
    }
    if (res.status === 404) {
      note('This server has no project, so it has no runs.');
      return;
    }
    var doc;
    try { doc = await res.json(); } catch (e) { doc = null; }
    if (res.status !== 200 || !doc || !Array.isArray(doc.runs)) {
      note('The runs could not be listed. ' + (doc && doc.error ? doc.error : 'The server answered ' + res.status + '.'));
      return;
    }
    note('');
    last = doc;
    show(doc);
  }

  async function tick() {
    try { await list(); } catch (e) { note('The runs could not be listed. ' + e); }
    try { await YggDetail.refresh(); } catch (e) { /* the panel says why it could not be read */ }
    setTimeout(tick, RUNS_PACE);
  }

  function start() {
    pops.push(pop(byId('menu-button'), byId('menu')), pop(byId('settings-button'), byId('settings')));
    document.addEventListener('keydown', function (e) { if (e.key === 'Escape') closePops(); });
    document.addEventListener('click', function (e) {
      if (!e.target.closest('.pop, #menu-button, #settings-button')) closePops();
    });
    var saved = YggMode.saved();
    document.querySelectorAll('input[name="mode"]').forEach(function (input) {
      input.checked = input.value === saved;
      input.addEventListener('change', function () { if (input.checked) YggMode.choose(input.value); });
    });
    var named = /^#run=(.+)$/.exec(location.hash);
    if (named) { try { picked = decodeURIComponent(named[1]); } catch (e) { picked = named[1]; } }
    if (picked) YggDetail.open(picked);
    tick();
  }
  start();
})();
