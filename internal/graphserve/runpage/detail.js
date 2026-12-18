// The panel of the run picked, in the new run view: the top, the decide box when the run waits at a gate, and the table
// of stages and tasks. It reads api/run and api/view?run= and nothing else, and draws what YggRun (run.js) says. It
// writes nothing: the server has no route that takes an answer, so Approve and Reject say so.
//
//   YggDetail.open(id)      picks a run: fetches it and draws it; an empty id leaves the panel with a line of help
//   YggDetail.refresh()     fetches the run picked again, as the page's tick does
(function () {
  'use strict';
  var NO_STORE = { cache: 'no-store' };
  var picked = '';       // the run picked
  var doc = null;        // its api/run
  var view = null;       // its api/view?run=, or null when that did not come
  var problem = '';      // why the run could not be read, when it could not
  var folds = {};        // row key -> open, once a person folded or opened it
  var answered = false;  // the person pressed Approve or Reject: the notice shows
  var asked = 0;         // the number of the last fetch, so an old answer never draws over a newer one
  var drawn = Date.now();

  var ICONS = {
    check: '<path d="M20 6 9 17l-5-5"/>',
    x: '<path d="M18 6 6 18"/><path d="m6 6 12 12"/>',
    'file-text': '<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/><path d="M10 9H8"/><path d="M16 13H8"/><path d="M16 17H8"/>',
    plus: '<path d="M5 12h14"/><path d="M12 5v14"/>',
    minus: '<path d="M5 12h14"/>',
    'chevron-right': '<path d="m9 18 6-6-6-6"/>',
    'chevron-down': '<path d="m6 9 6 6 6-6"/>',
    circle: '<circle cx="12" cy="12" r="10"/>',
    play: '<polygon points="6 3 20 12 6 21 6 3"/>',
    clock: '<circle cx="12" cy="12" r="10"/><polyline points="12 6 12 12 16 14"/>',
    pause: '<rect x="14" y="4" width="4" height="16" rx="1"/><rect x="6" y="4" width="4" height="16" rx="1"/>',
    'triangle-alert': '<path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3"/><path d="M12 9v4"/><path d="M12 17h.01"/>'
  };
  var OF_STATE = { done: 'check', running: 'play', waiting: 'clock', todo: 'circle', failed: 'x', blocked: 'x', paused: 'pause', interrupted: 'triangle-alert', skipped: 'minus' };

  function make(tag, cls, text) {
    var el = document.createElement(tag);
    if (cls) el.className = cls;
    if (text !== undefined) el.textContent = text;
    return el;
  }
  function icon(name) {
    var span = make('span', 'glyph');
    span.innerHTML = '<svg class="icon" aria-hidden="true" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">' + ICONS[name] + '</svg>';
    return span.firstElementChild;
  }
  // tool is an icon-only button: the brand's target, with a tooltip and an accessible name.
  function tool(name, words, onclick) {
    var b = make('button', 'tool');
    b.type = 'button';
    b.title = words;
    b.setAttribute('aria-label', words);
    b.append(icon(name));
    b.addEventListener('click', onclick);
    return b;
  }
  function command(cls, name, words, onclick) {
    var b = make('button', 'cmd ' + cls);
    b.type = 'button';
    b.append(icon(name), document.createTextNode(words));
    b.addEventListener('click', onclick);
    return b;
  }

  // ---- The dialogs: made once, so a poll that draws the panel again does not close one that is open.
  var rejectDialog, reasonBox, rejectConfirm, rejectTitle, fileDialog, fileTitle, fileBody;

  function makeDialogs() {
    rejectDialog = make('dialog', 'modal');
    rejectDialog.setAttribute('aria-labelledby', 'reject-title');
    rejectTitle = make('h2', 'modal-title');
    rejectTitle.id = 'reject-title';
    reasonBox = make('textarea', 'reason');
    reasonBox.id = 'reject-reason';
    reasonBox.rows = 5;
    reasonBox.placeholder = 'What should change?';
    reasonBox.setAttribute('aria-label', 'Reason');
    var help = make('p', 'help', 'A reason is required.');
    var cancel = command('', 'x', 'Cancel', function () { rejectDialog.close(); });
    rejectConfirm = command('invert', 'x', 'Reject with this reason', function () {
      if (!YggRun.canReject(reasonBox.value)) return;
      rejectDialog.close();
      reasonBox.value = '';
      answer();
    });
    rejectConfirm.id = 'reject-confirm';
    rejectConfirm.hidden = true;
    reasonBox.addEventListener('input', function () { rejectConfirm.hidden = !YggRun.canReject(reasonBox.value); });
    var row = make('div', 'modal-actions');
    row.append(cancel, rejectConfirm);
    rejectDialog.append(rejectTitle, help, reasonBox, row);

    fileDialog = make('dialog', 'modal wide');
    fileDialog.setAttribute('aria-labelledby', 'file-title');
    fileTitle = make('h2', 'modal-title');
    fileTitle.id = 'file-title';
    fileBody = make('pre', 'file');
    var close = command('', 'x', 'Close', function () { fileDialog.close(); });
    var row2 = make('div', 'modal-actions');
    row2.append(close);
    fileDialog.append(fileTitle, fileBody, row2);
    document.body.append(rejectDialog, fileDialog);
  }

  function answer() {
    answered = true;
    draw();
  }

  // ---- The pieces
  function top(head, waiting) {
    var wrap = make('section', 'top');
    var word = make('h1', 'word ' + (waiting ? 'need' : head.state), YggRun.stateWord(head, waiting));
    wrap.append(word, make('p', 'line', YggRun.line(head, Date.now())));
    return wrap;
  }

  function decide(waiting) {
    var box = make('section', 'decide');
    box.setAttribute('aria-label', 'Decide');
    var since = Date.parse(String(waiting.since).replace(/(\.\d{3})\d+/, '$1'));
    var how = Number.isNaN(since) ? '' : ' · ' + YggRun.span(Date.now() - since) + ' ago';
    box.append(make('p', 'ask', waiting.node + ' waits for you' + how));
    var actions = make('div', 'actions');
    actions.append(
      command('go', 'check', 'Approve', answer),
      command('invert', 'x', 'Reject', function () {
        rejectTitle.textContent = 'Reject ' + waiting.node;
        rejectConfirm.hidden = !YggRun.canReject(reasonBox.value);
        rejectDialog.showModal();
        reasonBox.focus();
      }),
      tool('file-text', "Read the gate's file", function () {
        fileTitle.textContent = waiting.file;
        fileBody.textContent = YggRun.fileText(waiting);
        fileDialog.showModal();
      })
    );
    box.append(actions);
    var note = make('p', 'answer', YggRun.notice());
    note.setAttribute('role', 'status');
    note.hidden = !answered;
    box.append(note);
    return box;
  }

  function stateCell(row) {
    var cell = make('td', 'state');
    var span = make('span', 'st ' + row.state);
    span.append(icon(OF_STATE[row.state] || 'circle'), document.createTextNode(row.stateWords));
    cell.append(span);
    return cell;
  }

  function tableRow(row) {
    var tr = make('tr', row.parent === '' ? 'row-first' : 'row-sub');
    tr.dataset.key = row.key;
    var name = make('td', 'name');
    name.dataset.depth = String(row.depth);
    var lead = make('span', 'lead');
    if (row.fold) {
      var open = YggRun.isOpen(row, folds);
      var b = make('button', 'tg');
      b.type = 'button';
      b.dataset.fold = row.key;
      b.title = 'Breakdown of ' + row.label;
      b.setAttribute('aria-label', 'Breakdown of ' + row.label);
      b.setAttribute('aria-expanded', String(open));
      b.append(icon(open ? 'chevron-down' : 'chevron-right'));
      b.addEventListener('click', function () { folds[row.key] = !YggRun.isOpen(row, folds); draw(); });
      lead.append(b);
    }
    name.append(lead, make('span', 'label', row.label));
    tr.append(name, stateCell(row), make('td', 'n', row.time), make('td', 'n', row.cost), make('td', 'n', row.rounds));
    return tr;
  }

  function table(model) {
    var wrap = make('section', 'stages');
    wrap.setAttribute('aria-label', 'Stages and tasks');
    var head = make('div', 'stages-head');
    head.append(make('h2', '', 'Stages and tasks'),
      tool('plus', 'Expand all', function () { folds = YggRun.setAll(model.rows, true); draw(); }),
      tool('minus', 'Collapse all', function () { folds = YggRun.setAll(model.rows, false); draw(); }));
    var t = make('table');
    var thead = make('thead'), hr = make('tr');
    ['Stage / task', 'State', 'Time', 'Cost', 'Rounds'].forEach(function (w, i) {
      var th = make('th', i > 1 ? 'n' : '', w);
      th.scope = 'col';
      hr.append(th);
    });
    thead.append(hr);
    var tbody = make('tbody');
    YggRun.visible(model.rows, folds).forEach(function (row) { tbody.append(tableRow(row)); });
    var tfoot = make('tfoot'), tr = make('tr', 'total');
    tr.append(make('th', 'name', 'Total'), make('td'), make('td', 'n', model.total.time), make('td', 'n', model.total.cost), make('td'));
    tr.firstElementChild.scope = 'row';
    tfoot.append(tr);
    t.append(thead, tbody, tfoot);
    wrap.append(head, t);
    return wrap;
  }

  // ---- Drawing
  function area() { return document.getElementById('detail'); }

  function draw() {
    var el = area();
    if (!el) return;
    var focused = el.contains(document.activeElement) ? document.activeElement : null;
    var again = focused && focused.dataset.fold ? '[data-fold="' + CSS.escape(focused.dataset.fold) + '"]' : '';
    el.replaceChildren();
    if (picked === '') {
      el.append(make('p', 'help pad', 'Pick a run from the list.'));
    } else if (problem !== '') {
      el.append(make('p', 'help pad', problem));
    } else if (doc) {
      drawn = Date.now();
      el.append(top(doc.run, doc.waiting));
      if (doc.waiting) el.append(decide(doc.waiting));
      el.append(make('hr', 'rule'), table(YggRun.rows(doc, view, drawn)));
    } else {
      el.append(make('p', 'help pad', 'Reading the run.'));
    }
    if (again) { var back = el.querySelector(again); if (back) back.focus(); }
  }

  // get reads one route of the server's reading, api/<route><id>, and gives its status and its JSON, or null.
  async function get(route, id) {
    var res = await fetch('api/' + route + encodeURIComponent(id), NO_STORE);
    var json = null;
    try { json = await res.json(); } catch (e) { json = null; }
    return { status: res.status, json: json };
  }

  async function load() {
    var id = picked, n = ++asked;
    if (id === '') { draw(); return; }
    var run, pack = null;
    try {
      var both = await Promise.all([
        get('run?id=', id),
        get('view?run=', id).catch(function () { return null; })
      ]);
      run = both[0];
      pack = both[1];
    } catch (e) {
      if (n !== asked) return;
      problem = 'The run could not be read. ' + e.message;
      draw();
      return;
    }
    if (n !== asked) return;
    if (run.status !== 200 || !run.json) {
      problem = 'The run could not be read. ' + (run.json && run.json.error ? run.json.error : 'The server answered ' + run.status + '.');
      doc = null;
      draw();
      return;
    }
    problem = '';
    doc = run.json;
    // The stages come from the graph the run pinned; when it does not come, the table has no stages.
    view = pack && pack.status === 200 && pack.json ? pack.json : null;
    if (!doc.waiting) answered = false;
    draw();
  }

  window.YggDetail = {
    open: function (id) {
      if (id !== picked) { picked = id; doc = null; view = null; problem = ''; folds = {}; answered = false; }
      draw();
      return load();
    },
    refresh: function () { return load(); }
  };
  makeDialogs();
  draw();
})();
