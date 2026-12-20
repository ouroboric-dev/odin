// The new run view: the bar, the run list, and the picking of a run. It reads api/runs, writes nothing but text and the
// choice of a mode, and draws what YggRuns (runs.js) says; the panel of the run picked is detail.js's.
//
//   #menu-button, #menu         the menu: Runs, and Packs, which is for later
//   #counts                     the bar's counts: "2 need you · 1 failed"
//   #settings-button, #settings the settings: the mode, light, dark or system, and the Motion switch (motion.js)
//   #run-groups                 the five groups of runs; each head folds its group, Done starts folded
//   #runs-note                  why the list is not there, when it is not
//   #detail                     the panel of the run picked: detail.js draws it (the top, the decide box, the table)
(function () {
  'use strict';
  var NO_STORE = { cache: 'no-store' };
  var RUNS_PACE = 15000; // the list, while nothing runs
  var LIVE_PACE = 3000;  // the list, while a run runs: a ring turns when its run writes, so it must be seen soon
  var BACKSTOP = 60000;  // the picked run's panel is read at least this often, for what no write of the run tells
  var TICK = 1000;       // the words of each row ("12m ago") count on the page's clock, every second
  var FLASH = 1000;      // the dot flashes about once a second, in a tab in the background
  var LOOKED = 'ygg-graph-looked';
  var SVG = 'http://www.w3.org/2000/svg';
  var folds = {};   // group key -> open, once a person folded or opened it
  var last = null;  // the last list that came
  var picked = ''; // the run picked
  var panel = { id: '', key: '' }; // the picked run's key at the last good read of its panel (runs.js, watchKey)
  var reading = false;
  var clock = {};  // run id -> { updated, from }: what a row's time counts from (runs.js, since)
  var seen = {};   // run id -> the `updated` of its last list: a ring turns when it changes
  var looked = null; // ms: when the page last left view; a run done after it is "finished since you last looked"
  var lit = true;    // the dot's half of a flash
  var flasher = 0;   // the timer of the flash, 0 when the dot is steady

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
  // The serpent ring is drawn by detail.js, which the table's state column uses too.
  function ring(mark) { return YggDetail.ring(mark); }

  function runItem(entry, key, now, turns) {
    var item = make('li'), button = make('button', 'run');
    button.type = 'button';
    button.dataset.run = entry.id;
    button.entry = entry; // the row's own list entry: two entries can share an id, so tickWords must not look it up
    if (entry.id === picked) button.setAttribute('aria-current', 'true');
    var text = make('span');
    var top = make('span', 'id', entry.id);
    var line = make('span', 'words ' + key, YggRuns.words(entry, now, clock[entry.id] && clock[entry.id].from));
    text.append(top);
    if (!entry.error && entry.graph) text.append(make('span', 'graph', entry.graph));
    text.append(make('br'), line);
    var mark = ring(YggRuns.mark(entry));
    if (turns) mark.classList.add('turn'); // a new element each list, so it turns once and is not replayed
    button.append(mark, text);
    button.addEventListener('click', function () { pick(entry.id); });
    item.append(button);
    return item;
  }

  function groupBlock(g, now, turning) {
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
    g.runs.forEach(function (entry) { list.append(runItem(entry, g.key, now, turning.indexOf(entry.id) >= 0)); });
    head.addEventListener('click', function () {
      var now = list.hidden; // the group opens when it was folded
      folds[g.key] = now;
      list.hidden = !now;
      head.setAttribute('aria-expanded', String(now));
    });
    wrap.append(head, list);
    return wrap;
  }

  // tickWords writes the words of each row again, in place: the lists come every 3 s or 15 s, and the time counts each
  // second. Drawing the list again would restart a turn and take the focus, so only the text of each row is set.
  function tickWords() {
    if (!last) return;
    var now = Date.now();
    byId('run-groups').querySelectorAll('button.run').forEach(function (button) {
      var entry = button.entry;
      var el = button.querySelector('.words');
      if (!entry || !el) return;
      var text = YggRuns.words(entry, now, clock[entry.id] && clock[entry.id].from);
      if (el.textContent !== text) el.textContent = text;
    });
  }

  // ---- The tab's icon: the dot of the state, steady, or flashing once a second while the page is in the background.
  function syncTab() {
    var link = byId('tab-icon');
    var dot = last ? YggRuns.dot(last.runs, looked) : 'none';
    clearInterval(flasher);
    flasher = 0;
    lit = true;
    link.setAttribute('href', YggRuns.icon(dot, true));
    if (YggRuns.flashes(dot, document.hidden, YggMotion.on())) {
      flasher = setInterval(function () {
        lit = !lit;
        link.setAttribute('href', YggRuns.icon(dot, lit)); // two files take turns: the icon itself never moves
      }, FLASH);
    }
  }

  function keepLooked() {
    looked = Date.now();
    try { localStorage.setItem(LOOKED, String(looked)); } catch (e) { /* the browser keeps nothing */ }
  }

  function startLooked() {
    var kept = NaN;
    try { kept = Number(localStorage.getItem(LOOKED)); } catch (e) { /* the browser keeps nothing */ }
    if (Number.isFinite(kept) && kept > 0) looked = kept;
    else keepLooked(); // the first visit: nothing is "since" yet
    document.addEventListener('visibilitychange', function () {
      if (document.hidden) keepLooked();
      syncTab();
    });
    addEventListener('pagehide', keepLooked);
  }

  // show draws the list, and keeps the focus on the button that had it. turning is the ids whose ring turns now.
  function show(doc, turning) {
    var area = byId('run-groups');
    var focused = area.contains(document.activeElement) ? document.activeElement : null;
    var again = focused ? (focused.dataset.run ? '[data-run="' + CSS.escape(focused.dataset.run) + '"]' : '[data-group="' + focused.dataset.group + '"]') : '';
    var groups = YggRuns.group(doc.runs), now = Date.now();
    area.replaceChildren();
    groups.forEach(function (g) { area.append(groupBlock(g, now, turning || [])); });
    byId('counts').textContent = YggRuns.counts(groups);
    document.title = YggRuns.title(groups);
    if (again) { var back = area.querySelector(again); if (back) back.focus(); }
  }

  function note(words) {
    var el = byId('runs-note');
    el.textContent = words;
    el.hidden = words === '';
  }

  // openPanel opens the panel of a run and reads it once; the key it read for is kept, so the list's next answer does not
  // read it again unless the run changed. The key is the list's at the start of the read, so a change during it is read.
  async function openPanel(id) {
    var key = last ? YggRuns.needsRead('', last.runs, id) : null;
    try {
      if (await YggDetail.open(id) && key !== null && id === picked) panel = { id: id, key: key };
    } catch (e) { /* the panel says why it could not be read */ }
  }

  function pick(id) {
    picked = id;
    if (location.hash !== '#run=' + id) history.replaceState(null, '', '#run=' + encodeURIComponent(id));
    if (last) show(last);
    openPanel(id);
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
    clock = YggRuns.since(clock, doc.runs, Date.now());
    var moved = YggRuns.turned(seen, doc.runs);
    seen = moved.seen;
    show(doc, YggMotion.on() ? moved.ids : []);
    syncTab();
    syncPanel();
  }

  async function listTick() {
    try { await list(); } catch (e) { note('The runs could not be listed. ' + e); }
    var live = last && last.runs.some(function (entry) { return entry.state === 'running'; });
    setTimeout(listTick, live ? LIVE_PACE : RUNS_PACE);
  }

  // syncPanel reads the panel of the run picked, and of no other, when the list says that run changed (its `updated`,
  // its state or its lock). The key is kept only after a good read, so a read that failed is asked again by the next list.
  async function syncPanel() {
    if (reading || !last) return;
    var kept = panel.id === picked ? panel.key : '';
    var key = YggRuns.needsRead(kept, last.runs, picked);
    if (key === null) return;
    var id = picked;
    reading = true;
    try {
      if (await YggDetail.refresh() && id === picked) panel = { id: id, key: key };
    } catch (e) { /* the panel says why it could not be read */ }
    reading = false;
  }

  // backstop reads the picked run's panel now and then whatever the list says: a gate's file edited by hand moves no
  // field of the list. It reads no run that is not picked.
  function backstop() {
    if (picked === '') return;
    YggDetail.refresh().catch(function () { /* the panel says why */ });
  }

  // The Motion switch shows what holds: off and locked when the system asks for reduced motion, which wins.
  function showMotion() {
    var box = byId('motion-switch'), locked = YggMotion.locked(), on = YggMotion.on();
    box.checked = on;
    box.disabled = locked;
    byId('motion-state').textContent = on ? 'On' : 'Off';
    byId('motion-note').hidden = !locked;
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
    var motion = byId('motion-switch');
    showMotion();
    motion.addEventListener('change', function () { YggMotion.choose(motion.checked); showMotion(); syncTab(); });
    YggMotion.watch(function () { showMotion(); syncTab(); });
    startLooked();
    var named = /^#run=(.+)$/.exec(location.hash);
    if (named) { try { picked = decodeURIComponent(named[1]); } catch (e) { picked = named[1]; } }
    if (picked) openPanel(picked);
    listTick();
    setInterval(backstop, BACKSTOP);
    setInterval(tickWords, TICK);
  }
  start();
})();
