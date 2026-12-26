// The new run view: the bar, the run list, the picking of a run, and the delete of a run. It reads api/runs, writes nothing
// but text and the choice of a mode, and draws what YggRuns (runs.js) says; the panel of the run picked is detail.js's,
// and the delete's rules and requests are YggClean's (clean.js).
//
//   #menu-button, #menu         the menu: Runs, and Packs, which is for later
//   #counts                     the bar's counts: "2 need you · 1 failed"
//   #settings-button, #settings the settings: the mode, light, dark or system, and the Motion switch (motion.js)
//   #run-groups                 the five groups of runs; each head folds its group, Done starts folded
//   #runs-note                  why the list is not there, when it is not
//   #detail                     the panel of the run picked: detail.js draws it (the top, the decide box, the table)
//   button.del                  the delete of the picked row (trash), shown once one GET of api/clean-log (no id, it
//                               walks nothing) said the server has the delete's routes; #clean-dialog, made at the
//                               first press, asks for the level, reads the plan of that level then, and confirms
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
  var query = '';   // the filter's text: kept between lists, which draw the rows again
  var picked = ''; // the run picked
  var panel = { id: '', key: '' }; // the picked run's key at the last good read of its panel (runs.js, watchKey)
  var reading = false;
  var clock = {};  // run id -> { updated, from }: what a row's time counts from (runs.js, since)
  var seen = {};   // run id -> the `updated` of its last list: a ring turns when it changes
  var looked = null; // ms: when the page last left view; a run done after it is "finished since you last looked"
  var lit = true;    // the dot's half of a flash
  var flasher = 0;   // the timer of the flash, 0 when the dot is steady
  var CLEAN_PACE = 2000; // the list and the log, while a delete this page started runs
  var cleanable = false; // true once the probe said the server has the delete's routes (the graph editor's has none)
  var probed = false;    // the probe answered, or a plan read found the routes absent: it is not asked again
  var probing = false;
  // the list's line for a delete that ended badly while its dialog was closed; gone: its run left the list, and the line
  // stays, as what it left behind does
  var cleanNote = { id: '', text: '', gone: false };
  var cleaning = {};     // run id -> its level: a delete this page started, until the run leaves the list or the delete ends
  var trailing = {};     // run id -> reads left: a delete whose run left the list before its log said how it ended
  var TRAIL = 300;       // reads of such a log, at CLEAN_PACE, before the page stops waiting for its end
  var cleanLogs = {};    // run id -> the log of its last delete, which ended with the run still listed, or did not end well
  var cleanTimer = 0;
  var del = null;        // the parts of the delete's dialog, made at the first press of a delete
  var target = { id: '', level: '', asked: 0, plan: null, seen: false, copy: false, phase: '' }; // what the dialog is for, and where it is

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
    if (typeof entry.name === 'string' && entry.name !== '') text.append(make('span', 'name', entry.name)); // text, never HTML
    var line = make('span', 'words ' + key, YggRuns.words(entry, now, clock[entry.id] && clock[entry.id].from));
    text.append(top);
    if (!entry.error && entry.graph) text.append(make('span', 'graph', entry.graph));
    text.append(make('br'), line);
    var mark = ring(YggRuns.mark(entry));
    if (turns) mark.classList.add('turn'); // a new element each list, so it turns once and is not replayed
    button.append(mark, text);
    button.addEventListener('click', function () { pick(entry.id); });
    item.append(button);
    if (cleanable && entry.id === picked) item.append(deleteButton(entry.id));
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
    var again = !focused ? '' : focused.dataset.del ? '[data-del="' + CSS.escape(focused.dataset.del) + '"]'
      : focused.dataset.run ? '[data-run="' + CSS.escape(focused.dataset.run) + '"]' : '[data-group="' + focused.dataset.group + '"]';
    var groups = YggRuns.group(doc.runs), now = Date.now();
    var found = doc.runs.filter(function (entry) { return YggRuns.match(entry, query); });
    var shown = query === '' ? groups : YggRuns.group(found);
    area.replaceChildren();
    shown.forEach(function (g) { area.append(groupBlock(g, now, turning || [])); });
    if (found.length === 0 && query !== '' && cleanNote.text === '') note('No run matches the filter.');
    else if (byId('runs-note').textContent === 'No run matches the filter.') note(cleanNote.text);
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
    if (id === '') history.replaceState(null, '', location.pathname + location.search);
    else if (location.hash !== '#run=' + id) history.replaceState(null, '', '#run=' + encodeURIComponent(id));
    if (last) show(last);
    openPanel(id);
  }

  async function list() {
    var res;
    try {
      res = await fetch('api/runs', NO_STORE);
    } catch (e) {
      note('The runs could not be listed. ' + e.message);
      return false;
    }
    if (res.status === 404) {
      note('This server has no project, so it has no runs.');
      return false;
    }
    var doc;
    try { doc = await res.json(); } catch (e) { doc = null; }
    if (res.status !== 200 || !doc || !Array.isArray(doc.runs)) {
      note('The runs could not be listed. ' + (doc && doc.error ? doc.error : 'The server answered ' + res.status + '.'));
      return false;
    }
    last = doc;
    if (cleanNote.id !== '' && !cleanNote.gone && !listed(cleanNote.id)) cleanNote = { id: '', text: '', gone: false }; // the run is gone
    note(cleanNote.text);
    clock = YggRuns.since(clock, doc.runs, Date.now());
    var moved = YggRuns.turned(seen, doc.runs);
    seen = moved.seen;
    show(doc, YggMotion.on() ? moved.ids : []);
    syncTab();
    syncPanel();
    probeRoutes();
    return true;
  }

  // probeRoutes asks once whether the server has the delete's routes, and draws the list again when it does. A request
  // that failed tells nothing: the next list asks again.
  async function probeRoutes() {
    if (probed || probing) return;
    probing = true;
    var has = await YggClean.routes(fetch);
    probing = false;
    if (has === null || probed) return;
    probed = true;
    cleanable = has;
    if (has && last) show(last);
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

  // ---- The delete of a run (run-cleaning spec §3.5). The picked row has a delete; it opens a dialog, made once so that a
  // list drawn again does not close it, that asks for the level and only then reads the plan of that level (the plan
  // walks folders and may run git, so it is never read for a row that was not pressed). A refusal shows in words, with
  // no confirm; a plan that is ok shows the size and a confirm. Work no pull request holds is let go only by the
  // person's own tick, and the confirm waits until the plan was read again with it.
  function icon(name) { return byId(name).content.firstElementChild.cloneNode(true); }

  function deleteButton(id) {
    var b = make('button', 'tool del');
    b.type = 'button';
    b.dataset.del = id;
    b.title = 'Delete run ' + id;
    b.setAttribute('aria-label', 'Delete run ' + id);
    b.append(icon('trash'));
    b.addEventListener('click', function () { openDelete(id); });
    return b;
  }

  function command(cls, name, words, onclick) {
    var b = make('button', 'cmd' + (cls ? ' ' + cls : ''));
    b.type = 'button';
    if (name) b.append(icon(name));
    b.append(make('span', '', words));
    b.addEventListener('click', onclick);
    return b;
  }

  function makeDelete() {
    var d = { dialog: make('dialog', 'modal clean'), title: make('h2', 'modal-title'), radios: [], rows: [] };
    d.dialog.id = 'clean-dialog';
    d.dialog.setAttribute('aria-labelledby', 'clean-title');
    d.title.id = 'clean-title';
    var levels = make('fieldset', 'levels');
    levels.append(make('legend', 'label', 'What to delete'));
    YggClean.levels.forEach(function (level) {
      var row = make('label', 'choice'), input = make('input'), text = make('span');
      input.type = 'radio';
      input.name = 'clean-level';
      input.value = level.key;
      input.addEventListener('change', function () { if (input.checked) chooseLevel(level.key); });
      text.append(make('span', 'choice-name', level.name), make('span', 'choice-words', level.words));
      row.append(input, text);
      levels.append(row);
      d.radios.push(input);
      d.rows.push(row);
    });
    d.lead = make('p', 'plan-lead');
    d.lead.id = 'clean-plan';
    d.lead.setAttribute('role', 'status');
    d.detail = make('p', 'plan-detail');
    d.detail.id = 'clean-detail';
    d.boxWrap = make('label', 'discard');
    d.boxWrap.id = 'clean-discard-wrap';
    d.box = make('input');
    d.box.type = 'checkbox';
    d.box.id = 'clean-discard';
    d.box.addEventListener('change', readPlan);
    d.boxWords = make('span');
    d.boxWrap.append(d.box, d.boxWords);
    d.log = make('pre', 'file clean-log');
    d.log.id = 'clean-log';
    d.cancel = command('', 'close', 'Cancel', function () { d.dialog.close(); });
    d.cancel.id = 'clean-cancel';
    d.cancelWords = d.cancel.querySelector('span');
    d.confirm = command('invert', 'trash', 'Delete', confirmDelete);
    d.confirm.id = 'clean-confirm';
    d.again = command('', '', 'Read again', readPlan); // after a plan or a start that failed, at the same level
    d.again.id = 'clean-again';
    var row = make('div', 'modal-actions');
    row.append(d.again, d.cancel, d.confirm);
    d.dialog.append(d.title, levels, d.lead, d.detail, d.boxWrap, d.log, row);
    // Closed (Cancel, Escape): an answer still on its way counts for nothing, and the focus goes back to the row.
    d.dialog.addEventListener('close', function () {
      var id = target.id;
      target.asked++;
      var area = byId('run-groups');
      var back = area.querySelector('[data-del="' + CSS.escape(id) + '"]') || area.querySelector('[data-run="' + CSS.escape(id) + '"]') ||
        area.querySelector('button.run') || area.querySelector('button.head'); // the run is gone: the list itself
      if (back) back.focus();
    });
    document.body.append(d.dialog);
    return d;
  }

  function drawDelete() {
    if (!del) return;
    var f = document.activeElement; // taken first: a browser moves the focus to the body as soon as its control hides
    var phase = target.phase, busy = phase !== '' && phase !== 'reading';
    var said = YggClean.words(phase, target.plan, target.id);
    del.title.textContent = 'Delete run ' + target.id;
    del.lead.textContent = said.lead;
    del.lead.className = 'plan-lead' + (said.tone ? ' ' + said.tone : '');
    var log = phase === 'ended' || phase === 'gone-badly' || phase === '' ? cleanLogs[target.id] || '' : '';
    var detail = said.detail === '' && log !== '' ? 'The last delete of this run ended so:' : said.detail;
    del.detail.textContent = detail;
    del.detail.hidden = detail === '';
    // Once it is confirmed, the level is no longer a choice: only the level chosen stays on view, so it reads plainly.
    del.radios.forEach(function (r, i) { r.disabled = busy; del.rows[i].hidden = busy && !r.checked; });
    var o = YggClean.offer(target.plan, del.box.checked, target.seen);
    if (YggClean.inCopy(target.plan)) target.copy = true; // kept while the plan is read again
    del.boxWords.textContent = YggClean.boxWords(target.copy);
    del.box.disabled = busy;
    del.boxWrap.hidden = busy || !o.box;
    del.confirm.hidden = busy || o.confirm === 'hidden';
    del.confirm.disabled = o.confirm !== 'ready';
    del.again.hidden = phase !== '' || target.level === '' || !target.plan || target.plan.kind !== 'error';
    del.log.textContent = log;
    del.log.hidden = log === '';
    del.cancelWords.textContent = busy ? 'Close' : 'Cancel';
    // A control that has the focus and stops applying (the confirm once pressed, a level while it deletes) gives it to
    // Cancel, which is Close then: the focus never falls out of the dialog.
    if (del.dialog.open && f && del.dialog.contains(f) && (f.hidden || f.disabled)) del.cancel.focus();
  }

  function openDelete(id) {
    if (!del) del = makeDelete();
    target = { id: id, level: '', asked: target.asked + 1, plan: null, seen: false, copy: false, phase: cleaning[id] ? 'cleaning' : '' };
    if (cleanNote.id === id) { cleanNote = { id: '', text: '', gone: false }; note(''); } // its words are in the dialog now
    del.radios.forEach(function (r) { r.checked = r.value === cleaning[id]; }); // none, unless it is being deleted
    del.box.checked = false; // never ticked for the person
    drawDelete();
    del.dialog.showModal();
    (target.phase === '' ? del.radios[0] : del.cancel).focus();
  }

  function chooseLevel(level) {
    target.level = level;
    target.seen = false;
    del.box.checked = false; // a tick is for the plan of one level
    readPlan();
  }

  async function readPlan() {
    if (target.level === '' || (target.phase !== '' && target.phase !== 'reading')) return;
    var n = ++target.asked, id = target.id;
    target.plan = null;
    target.phase = 'reading';
    drawDelete();
    var p = await YggClean.plan(fetch, id, target.level, del.box.checked);
    if (n !== target.asked || id !== target.id) return; // a later choice, or the dialog closed: this answer is old
    if (p.kind === 'absent') {
      cleanable = false;
      probed = true;
      target.phase = 'absent';
      drawDelete();
      if (last) show(last);
      return;
    }
    target.phase = '';
    if (p.unpushed) target.seen = true;
    target.plan = p;
    drawDelete();
  }

  async function confirmDelete() {
    var p = target.plan, id = target.id;
    if (target.phase !== '' || YggClean.offer(p, del.box.checked, target.seen).confirm !== 'ready') return;
    var n = ++target.asked;
    target.phase = 'sending';
    drawDelete();
    var res = await YggClean.start(fetch, id, p.level, p.discard && del.box.checked);
    if (res.started) { // followed whatever the dialog shows now
      cleaning[id] = p.level;
      delete cleanLogs[id];
      watchCleans();
    }
    if (n !== target.asked || id !== target.id) return; // closed, or asked something else since: draw nothing over it
    if (res.started) {
      target.phase = 'cleaning';
    } else {
      target.phase = '';
      target.plan = res.plan;
      if (res.plan.unpushed) target.seen = true;
    }
    drawDelete();
  }

  function watchCleans() {
    if (!cleanTimer && Object.keys(cleaning).length + Object.keys(trailing).length > 0) cleanTimer = setTimeout(cleanTick, CLEAN_PACE);
  }

  function listed(id) { return last !== null && last.runs.some(function (entry) { return entry.id === id; }); }

  // finish ends the watch of a delete: the run left the list ("deleted"), or the delete ended with the run still in it
  // ("ended", its log kept for the dialog).
  function finish(id, how) {
    delete cleaning[id];
    if (how === 'deleted' && picked === id) { pick(''); }
    if (del && target.id === id && del.dialog.open) {
      target.phase = how;
      drawDelete();
    } else if (how === 'ended' && YggClean.endNote(id, cleanLogs[id]) !== '') {
      cleanNote = { id: id, text: YggClean.endNote(id, cleanLogs[id]), gone: false }; // no one sees the dialog: the list says it
      note(cleanNote.text);
    }
  }

  // gone ends the watch of a delete whose run left the list, and goes on reading its log until it ends: a clone may
  // still be going, and a delete that does not end with exit 0 (files a container's user owns) says so only there.
  function gone(id) {
    finish(id, 'deleted');
    trailing[id] = TRAIL;
  }

  // goneEnded says how a delete whose run left the list ended, when not with exit 0: a note in the list, which stays,
  // and the log in its dialog when that is open on it.
  function goneEnded(id, log) {
    delete trailing[id];
    var text = YggClean.goneNote(id, log);
    if (text === '') return;
    cleanLogs[id] = log;
    cleanNote = { id: id, text: text, gone: true };
    note(text);
    if (del && target.id === id && del.dialog.open && target.phase === 'deleted') {
      target.phase = 'gone-badly';
      drawDelete();
    }
  }

  // cleanTick reads the list, then the log of each delete whose run is still listed, and of each whose run left the
  // list before its delete ended. The row goes when the list no longer holds the run; a log that says how the delete
  // ended, with the run still listed, is shown as text; one that ended badly after the run left is a note.
  async function cleanTick() {
    cleanTimer = 0;
    var ids = Object.keys(cleaning);
    var read = false;
    try { read = await list(); } catch (e) { read = false; }
    for (var i = 0; i < ids.length; i++) {
      var id = ids[i];
      if (read && !listed(id)) { gone(id); continue; }
      var l = await YggClean.log(fetch, id);
      if (!l.ok || !l.ended) continue;
      try { read = await list(); } catch (e) { read = false; } // it may have left the list as the delete ended
      if (read && !listed(id)) { finish(id, 'deleted'); goneEnded(id, l.log); continue; }
      cleanLogs[id] = l.log;
      finish(id, 'ended');
    }
    var after = Object.keys(trailing);
    for (var j = 0; j < after.length; j++) {
      var t = after[j], tl = await YggClean.log(fetch, t);
      if (tl.ok && tl.ended) { goneEnded(t, tl.log); continue; }
      if (--trailing[t] <= 0) delete trailing[t]; // no end in sight (the dashboard restarted?): stop asking
    }
    watchCleans();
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
    var filter = byId('run-filter');
    filter.addEventListener('input', function () {
      query = String(filter.value || '');
      if (last) show(last);
    });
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
