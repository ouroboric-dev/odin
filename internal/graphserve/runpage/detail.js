// The panel of the run picked, in the new run view: the top, the decide box when the run waits at a gate, and the table
// of stages and tasks. It reads api/run and api/view?run= and nothing else, and draws what YggRun (run.js) says. It
// writes nothing: the server has no route that takes an answer, so Approve and Reject say so.
//
// Under the decide box the lower part has two halves: the Map overview (the run's map, laid out by YggLayout from
// layout.js and coloured by the node states of api/run, see map.js and mapview.js) and the table. Each half hides
// to its own edge, one at a time. The overview's button opens the full map in the place of the lower part.
//
//   YggDetail.open(id)      picks a run: fetches it and draws it; an empty id leaves the panel with a line of help
//   YggDetail.refresh()     fetches the run picked again; open and refresh say (a promise of true or false) whether the read
//                           gave the run, so the page keeps its old key when it did not and asks again
(function () {
  'use strict';
  var NO_STORE = { cache: 'no-store' };
  var picked = '';       // the run picked
  var doc = null;        // its api/run
  var view = null;       // its api/view?run=, or null when that did not come
  var problem = '';      // why the run could not be read, when it could not
  var folds = {};        // row key -> open, once a person folded or opened it
  var said = '';         // the words the box says of the person's last answer: that it was sent, or why it was not
  var aside = '';        // the words of an answer to another run than the one shown
  var lastSent = null;   // the last reason that the server took: { run, waiting, text }, until its run leaves the stop
  var anew = null;       // the stop that came into an open box in place of another: { waiting, until }, until when Approve takes no click
  var copied = '';       // the command that Copy took last
  var drawnAnew = null;  // anew, at the last draw: the focus stays on a button of the box, but not from one stop to the next
  var held = null;       // the stop in which what to do changed, and the button with it: { waiting, until }, as anew
  var NEW_STOP = 1000;
  var saidEarlier = false; // said is of an answer that did not count, to a stop that the page had not seen left
  var sending = null;    // the answer on its way: a second press waits
  var prevStamps = null; // what each row and each loop of the map depended on at the last read of this run: null before the first
  var turning = [];      // the keys whose ring turns in the draw of the read that just came; empty in any other draw
  var asked = 0;         // the number of the last fetch, so an old answer never draws over a newer one
  var drawn = Date.now();
  var hidden = YggMap.hidden; // the half hidden to its edge: "", "map" or "stages"; it stays when another run is picked
  var fullOpen = false;  // the full map is open, in the place of the decide box and the halves
  var mv = null;         // the full map's view { scale, x, y }; null until it was fitted
  var onBox = '';        // the box of the full map the detail panel is open for
  var shut = [];         // the stages and loops the full map shows closed
  var fitted = true;     // the full map is fitted to its pane: zooming or moving it, and Go to the gate, end that
  var stageFor = null, stageCache = [];
  var layoutNow = 'tall'; // the overview's arrangement, 'tall' or 'wide'; it stays through the page's refreshes
  var resizing = null;    // the window's resize listener of the overview drawn now
  var watcher = null;     // watches the overview's frame, to choose the arrangement again when it changes
  var goGate = false;    // Go to the gate opened a fold: once the map is drawn again, the gate is put in the middle

  var ICONS = {
    check: '<path d="M20 6 9 17l-5-5"/>',
    x: '<path d="M18 6 6 18"/><path d="m6 6 12 12"/>',
    'file-text': '<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/><path d="M10 9H8"/><path d="M16 13H8"/><path d="M16 17H8"/>',
    plus: '<path d="M5 12h14"/><path d="M12 5v14"/>',
    'chevrons-down-up': '<path d="m7 20 5-5 5 5"/><path d="m7 4 5 5 5-5"/>',
    'chevrons-up-down': '<path d="m7 15 5 5 5-5"/><path d="m7 9 5-5 5 5"/>',
    'chevron-left': '<path d="m15 18-6-6 6-6"/>',
    'arrow-left': '<path d="m12 19-7-7 7-7"/><path d="M19 12H5"/>',
    maximize: '<path d="M8 3H5a2 2 0 0 0-2 2v3"/><path d="M21 8V5a2 2 0 0 0-2-2h-3"/><path d="M3 16v3a2 2 0 0 0 2 2h3"/><path d="M16 21h3a2 2 0 0 0 2-2v-3"/>',
    'maximize-2': '<path d="M15 3h6v6"/><path d="m21 3-7 7"/><path d="m3 21 7-7"/><path d="M9 21H3v-6"/>',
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
  // foldButton is the arrow that hides a half to its edge, and the button at the edge that brings it back: one function,
  // so both are the same size, and page.css puts both at the same place (see .fold), the pointer stays where it is.
  function foldButton(side, words, name, onclick) {
    var b = tool(name, words, onclick);
    b.classList.add('fold', 'fold-' + side);
    return b;
  }

  // ring is the serpent ring of the run list: a mark of { color, closed }.
  function ring(mark, turn) {
    var NS = 'http://www.w3.org/2000/svg';
    var svg = document.createElementNS(NS, 'svg');
    svg.setAttribute('class', 'ring ' + mark.color + (turn ? ' turn' : ''));
    svg.setAttribute('viewBox', '0 0 20 20');
    svg.setAttribute('aria-hidden', 'true');
    var c = document.createElementNS(NS, 'path');
    c.setAttribute('d', mark.closed ? SERPENT.closed : SERPENT.open);
    svg.append(c);
    return svg;
  }

  function command(cls, name, words, onclick) {
    var b = make('button', 'cmd ' + cls);
    b.type = 'button';
    if (name !== '') b.append(icon(name));
    b.append(document.createTextNode(words));
    b.addEventListener('click', onclick);
    return b;
  }

  // ---- The dialogs: made once, so a poll that draws the panel again does not close one that is open.
  var rejectFor = null;  // the stop that the reject dialog was opened for: { run, waiting }
  var refusal = '';      // what the server said of an answer to a stop that the run had left
  var rejectDialog, stopNote, reasonBox, rejectConfirm, rejectTitle, fileDialog, fileTitle, fileBody;

  function makeDialogs() {
    rejectDialog = make('dialog', 'modal');
    rejectDialog.setAttribute('aria-labelledby', 'reject-title');
    rejectTitle = make('h2', 'modal-title');
    rejectTitle.id = 'reject-title';
    reasonBox = make('input', 'reason');
    reasonBox.type = 'text';
    reasonBox.id = 'reject-reason';
    reasonBox.autocomplete = 'off';
    reasonBox.placeholder = 'What should change?';
    reasonBox.setAttribute('aria-label', 'Reason');
    var help = make('p', 'help', 'A reason is required, in one line.');
    stopNote = make('p', 'help');
    stopNote.id = 'reject-stop';
    stopNote.setAttribute('role', 'status');
    stopNote.hidden = true;
    var cancel = command('', 'x', 'Cancel', function () { rejectDialog.close(); });
    rejectConfirm = command('invert', 'x', 'Reject with this reason', function () {
      if (!YggRun.canReject(reasonBox.value)) return;
      var left = !stopNote.hidden; // then the dialog stays open, with the person's text and what the server says
      if (!left) rejectDialog.close();
      var stop = rejectFor, reason = reasonBox.value;
      answer('reject', stop, reason).then(function (res) {
        if (!res) return;
        if (res.sent) {
          // Only what was sent goes: the person may have written another reason, or opened the dialog for another stop, by now.
          if (rejectFor === stop && reasonBox.value === reason) { reasonBox.value = ''; rejectDialog.close(); }
        } else if (left && rejectFor === stop) {
          refusal = res.words;
          checkStop();
        }
      });
    });
    rejectConfirm.id = 'reject-confirm';
    rejectConfirm.hidden = true;
    reasonBox.addEventListener('input', function () { rejectConfirm.hidden = !YggRun.canReject(reasonBox.value); });
    reasonBox.addEventListener('keydown', function (e) { if (e.key === 'Enter') { e.preventDefault(); rejectConfirm.click(); } }); // one line: Enter confirms
    var row = make('div', 'modal-actions');
    row.append(cancel, rejectConfirm);
    rejectDialog.append(rejectTitle, help, stopNote, reasonBox, row);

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

  // butForCode is sameStop without the code, which a resume and a look between two parts renew at the stop.
  function butForCode(a, b) { return !!a && !!b && YggRun.sameStop(Object.assign({}, a, { seen: b.seen }), b); }

  // checkStop says in the open reject dialog what became of the stop that it was opened for. The person's text stays.
  function checkStop() {
    if (!rejectFor || !rejectDialog.open) return;
    var words = refusal;
    if (words === '' && picked !== rejectFor.run) {
      words = 'This answer is for run ' + rejectFor.run + ', which is not the one shown.';
    } else if (words === '') {
      if (!doc) return; // not read yet
      if (!YggRun.sameStop(doc.waiting, rejectFor.waiting)) words = 'The run no longer waits at this stop, so an answer to it does not count. Copy your text if you want to use it again.';
    }
    if (stopNote.textContent !== words) stopNote.textContent = words; // said once, and not at each poll
    stopNote.hidden = words === '';
  }

  // answer sends the person's answer to the stop (its run, and what waited there) that the box or the dialog was made for, then
  // says so in the box. It gives what send gives, or null when another answer is on its way; the next poll shows what it did.
  async function answer(verb, stop, text) {
    if (sending) return null;
    var mine = sending = {};
    var res = await YggRun.send(fetch, stop.run, verb, stop.waiting, text);
    if (sending === mine) sending = null;
    if (res.sent && verb === 'reject') lastSent = { run: stop.run, waiting: stop.waiting, text: text };
    if (stop.run !== picked) { // the box is of another run by now
      aside = 'Run ' + stop.run + ': ' + res.words;
      draw();
      return res;
    }
    said = res.words;
    saidEarlier = !!res.earlier && YggRun.sameStop(stop.waiting, doc && doc.waiting);
    draw();
    if (res.sent || res.earlier) load();
    return res;
  }

  // ---- The pieces
  function top(head, waiting) {
    var wrap = make('section', 'top');
    var word = make('h1', 'word ' + (waiting ? 'need' : head.state), YggRun.stateWord(head, waiting));
    wrap.append(word, make('p', 'line', YggRun.line(head, Date.now())));
    if (aside !== '') {
      var p = make('p', 'line', aside);
      p.setAttribute('role', 'status');
      wrap.append(p);
    }
    return wrap;
  }

  // whatToDo is the lines of a stop between two parts: what each says, and under it its command, alone, with Copy.
  function whatToDo(steps) {
    var list = make('ul', 'what-to-do');
    steps.forEach(function (s, i) {
      var li = make('li');
      var says = make('p', 'says');
      if (s.repository !== '') says.append(make('span', 'repo', s.repository), document.createTextNode(' '));
      says.append(document.createTextNode(s.text));
      li.append(says);
      if (s.command !== '') {
        var row = make('div', 'does');
        var code = make('code', 'shell');
        s.command.split(/( --[a-z-]+)(?= )/).forEach(function (piece, at) { // a line does not break inside an option
          code.append(at % 2 === 1 ? make('span', 'option', piece) : document.createTextNode(piece));
        });
        code.id = 'command-' + i;
        row.append(code);
        if (s.shell) {
          var b = make('button', 'cmd copy', copied === s.command ? 'Copied' : 'Copy');
          b.type = 'button';
          b.dataset.keep = 'copy-' + i;
          b.setAttribute('aria-describedby', code.id);
          b.addEventListener('click', function () { copy(s.command, code); });
          row.append(b);
        }
        li.append(row);
        if (s.note !== '') li.append(make('p', 'put', s.note));
      }
      list.append(li);
    });
    return list;
  }

  // chosen is the command that the person has selected, '' for none: a click selects a command whole.
  function chosen(el) {
    var now = window.getSelection();
    if (!now || now.isCollapsed) return '';
    var code = Array.from(el.querySelectorAll('.shell')).find(function (c) { return c.contains(now.anchorNode); });
    return code ? code.textContent : '';
  }

  // copy puts a command on the clipboard. Where the browser does not let it, the command is selected, for the person to copy.
  async function copy(command, code) {
    try {
      await navigator.clipboard.writeText(command);
      copied = command;
      draw();
    } catch (e) {
      copied = '';
      draw();
      window.getSelection().selectAllChildren(area().querySelector('#' + code.id) || code);
    }
  }

  // parts is the parts of the plan in the order in which they are built, each with the ring and the word of its state.
  function parts(list) {
    var wrap = make('section', 'parts');
    wrap.setAttribute('aria-label', 'Parts of the plan, in the order in which they are built');
    var ol = make('ol');
    list.forEach(function (p) {
      var li = make('li');
      li.append(ring(p.mark, false), make('span', 'repo', p.repository), make('span', 'words', p.words));
      ol.append(li);
    });
    wrap.append(make('h2', '', 'Parts'), ol);
    return wrap;
  }

  // freshKeys lets a key press b only when it went down on it while open says so. The focus stays when b takes the place of another
  // button, and a key that is held then goes on to b: Enter presses with each repeat, and Space when it comes up.
  function freshKeys(b, open) {
    var down = false; // Space went down on b as a press of its own
    b.addEventListener('keydown', function (e) {
      if (e.key !== 'Enter' && e.key !== ' ') return;
      var press = !e.repeat && open();
      if (e.key === ' ' && !e.repeat) down = press;
      if (!press) e.preventDefault();
    });
    b.addEventListener('keyup', function (e) {
      if (e.key !== ' ') return;
      if (!down) e.preventDefault();
      down = false;
    });
  }

  function decide(waiting) {
    var part = YggRun.waitOf(doc); // null but at a stop between two parts of a plan
    var stop = { run: picked, waiting: waiting }; // what the person sees: an answer names it, whatever a poll brings
    var box = make('section', part ? 'decide at-part' : 'decide');
    box.setAttribute('aria-label', 'Decide');
    var since = Date.parse(String(waiting.since).replace(/(\.\d{3})\d+/, '$1'));
    var how = Number.isNaN(since) ? '' : ' · ' + YggRun.span(Date.now() - since) + ' ago';
    var kind = YggRun.stopWords(waiting.gate);
    box.append(make('p', 'ask', (part ? part.ask : waiting.node + ' waits for you' + (kind ? ': ' + kind : '')) + how));
    if (waiting.until) box.append(make('p', 'help', YggRun.waitsUntil(waiting.until)));
    var fresh = anew && YggRun.sameStop(anew.waiting, waiting) ? anew : null;
    if (fresh) {
      var said2 = make('p', 'answer', 'The run stopped again: this is a new stop.');
      said2.id = 'new-stop';
      said2.tabIndex = -1; // it takes the focus of the box that it changed
      said2.setAttribute('role', 'status');
      box.append(said2);
    }
    if (part) {
      if (part.steps.length > 0) box.append(make('p', 'help', 'What to do, as last looked at'), whatToDo(part.steps));
      part.notes.forEach(function (words) { box.append(make('p', 'answer', words)); });
    }
    var actions = make('div', 'actions');
    var until = Math.max(fresh ? fresh.until : 0, held && YggRun.sameStop(held.waiting, waiting) ? held.until : 0);
    var way = !part || part.go; // it brings the run forward; else a command does, and the button is a quiet one
    var approve = command(way ? 'go' : '', way ? 'check' : '', part ? part.button : 'Approve', function () { if (Date.now() >= until) answer('approve', stop); });
    var wait = until - Date.now();
    if (wait > 0) { // a press that was on its way to the stop or the button before must not land on this one
      approve.setAttribute('aria-disabled', 'true');
      setTimeout(function () { approve.removeAttribute('aria-disabled'); }, wait);
    }
    freshKeys(approve, function () { return Date.now() >= until; });
    approve.dataset.keep = 'approve';
    actions.append(approve);
    if (YggRun.rejectable(doc, view)) {
      var reject = command('invert', 'x', 'Reject', function () {
        rejectFor = stop;
        refusal = '';
        stopNote.textContent = '';
        stopNote.hidden = true;
        if (reasonBox.value === '' && lastSent && lastSent.run === stop.run) reasonBox.value = lastSent.text;
        rejectTitle.textContent = 'Reject ' + waiting.node;
        rejectConfirm.hidden = !YggRun.canReject(reasonBox.value);
        rejectDialog.showModal();
        reasonBox.focus();
      });
      reject.dataset.keep = 'reject';
      actions.append(reject);
    }
    var file = tool('file-text', "Read the gate's file", function () {
      fileTitle.textContent = waiting.file;
      fileBody.textContent = YggRun.fileText(waiting);
      fileDialog.showModal();
    });
    file.dataset.keep = 'file';
    actions.append(file);
    box.append(actions);
    var note = make('p', 'answer', said);
    note.setAttribute('role', 'status');
    note.hidden = said === '';
    box.append(note);
    // what the answers printed (ygg run approve and ygg run reject), as text: the head line, then the text as it came
    YggRun.answerLines(doc, Date.now()).forEach(function (words) {
      var p = make('p', 'answer', words);
      box.append(p);
    });
    return box;
  }

  function stateCell(row) {
    // The serpent ring of the run list in the state's colour; the words are its tooltip and its accessible name.
    var cell = make('td', 'state');
    var span = make('span', 'st ' + row.state);
    span.title = row.stateWords;
    span.setAttribute('role', 'img');
    span.setAttribute('aria-label', row.stateWords);
    // An open row gives its ring to the rows under it: the ring is gone, and the state stays in the tooltip and the name.
    if (YggRun.ringShown(row, folds)) span.append(ring(YggRun.mark(row.state), turning.indexOf(row.key) >= 0));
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
    var wrap = make('div', 'stages');
    var head = make('div', 'stages-head');
    // One button for all the folds, as the map has: it expands when every fold is closed, and collapses otherwise.
    head.append(make('h2', '', 'Stages and tasks'),
      YggRun.allShut(model.rows, folds)
        ? tool('chevrons-up-down', 'Expand all', function () { folds = YggRun.setAll(model.rows, true); draw(); })
        : tool('chevrons-down-up', 'Collapse all', function () { folds = YggRun.setAll(model.rows, false); draw(); }));
    if (YggMap.canHide(hidden, 'stages')) head.append(foldButton('right', 'Hide stages and tasks', 'chevron-right', function () { hidden = YggMap.hide(hidden, 'stages'); draw(); }));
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

  // ---- The map: the overview, and the full map

  function turnsOnMap(id) { return turning.indexOf('map:' + id) >= 0; }

  // The overview draws every loop closed but the one at work; the full map starts so, and the person opens and closes.
  // stageList: the stages of the view, which fold like loops; worked out once for each view that comes.
  function stageList() {
    if (stageFor !== view) { stageFor = view; stageCache = YggMapView.stages(view); }
    return stageCache;
  }

  function mapPlan(closed) { return YggMapView.plan(view, closed); }

  function overview(p) {
    var wrap = make('div', 'overview');
    var head = make('div', 'stages-head');
    // The hide arrow faces the edge it hides to: the map's is at the left, the table's at the right.
    if (YggMap.canHide(hidden, 'map')) head.append(foldButton('left', 'Hide the map', 'chevron-left', function () { hidden = YggMap.hide(hidden, 'map'); draw(); }));
    head.append(make('h2', '', 'Map overview'));
    var open = tool('maximize-2', 'Open the full map', function () { fullOpen = true; mv = null; fitted = true; onBox = ''; shut = YggMap.overviewClosed(view, doc, stageList()); draw(); });
    open.disabled = !p;
    head.append(open);
    wrap.append(head);
    if (p) {
      var frame = make('div', 'miniature');
      // Two arrangements of the same map. The tall one: the loops done in a column above the open one, those to come in a
      // column under it. The wide one, for a frame that is wide and low: the columns at its left and right. The page draws
      // the one that comes out larger in the frame, and again when the frame changes (the window, a half hidden).
      var plans = { tall: YggMap.stack(p, 32, 24), wide: YggMap.stackWide(p, 32, 24) };
      var sizes = { tall: YggMapView.size(plans.tall), wide: YggMapView.size(plans.wide) };
      var drawnWith = '';
      var arrange = function () {
        var f = frame.getBoundingClientRect();
        var next = YggMap.choose(sizes, { w: f.width, h: f.height }, layoutNow);
        if (next === drawnWith && frame.firstChild) return;
        layoutNow = next;
        drawnWith = next;
        frame.setAttribute('data-arrangement', next);
        frame.replaceChildren(YggMapView.svg(plans[next], doc, { words: false, pick: null, toggle: null, turn: turnsOnMap }));
      };
      arrange();
      wrap.arrange = arrange;
      // The frame changes with its half, and with the window: the observer sees both, and the window's own event is a second way
      // to hear of the second (an observer that does not fire must not leave the drawing as it was).
      if (resizing) window.removeEventListener('resize', resizing);
      resizing = arrange;
      window.addEventListener('resize', resizing);
      if (typeof ResizeObserver !== 'undefined') {
        watcher = new ResizeObserver(arrange);
        watcher.observe(frame);
      }
      wrap.append(frame);
    } else {
      wrap.append(make('p', 'help', 'This run has no map to show.'));
    }
    return wrap;
  }

  // edge is what a hidden half leaves at its edge: a button that brings it back, and its name written upright.
  function edge(side, name, words, icon) {
    var wrap = make('div', 'edge');
    wrap.append(foldButton(side === 'map' ? 'left' : 'right', words, icon, function () { hidden = YggMap.show(hidden); draw(); }), make('span', 'edge-name', name));
    return wrap;
  }

  function halves(model, p) {
    var wrap = make('div', 'halves');
    wrap.setAttribute('data-hidden', hidden);
    var left = make('section', 'pane pane-map');
    left.setAttribute('aria-label', 'Map');
    left.append(hidden === 'map' ? edge('map', 'Map', 'Show the map', 'chevron-right') : overview(p));
    var right = make('section', 'pane pane-stages');
    right.setAttribute('aria-label', 'Stages and tasks');
    right.append(hidden === 'stages' ? edge('stages', 'Stages and tasks', 'Show stages and tasks', 'chevron-left') : table(model));
    wrap.append(left, make('div', 'vr'), right);
    return wrap;
  }

  function fullMap(p) {
    var wrap = make('section', 'fullmap');
    wrap.setAttribute('aria-label', 'Full map');
    var bar = make('div', 'mapbar');
    var canvas = make('div', 'canvas');
    var sheet = make('div', 'sheet');
    var level = make('span', 'level');
    var size = YggMapView.size(p);
    function pane() { return { w: canvas.clientWidth, h: canvas.clientHeight }; }
    function apply() {
      sheet.style.transform = 'translate(' + mv.x + 'px, ' + mv.y + 'px) scale(' + mv.scale + ')';
      level.textContent = YggMap.percent(mv);
    }
    var fitButton;
    function pressed() { if (fitButton) fitButton.setAttribute('aria-pressed', String(fitted)); }
    function fitIt() { mv = YggMap.fit(size, pane(), 16); fitted = true; apply(); pressed(); }
    // unfit: the person moved or zoomed the map, so it is no longer the fitted one and later folds leave it where it is.
    function unfit() { fitted = false; pressed(); }
    function centreGate() {
      var o = YggMapView.origin;
      var boxes = p.boxes.map(function (b) { return { id: b.id, x: b.x + o.x, y: b.y + o.y, w: b.w, h: b.h }; });
      mv = YggMap.atGate(boxes, YggMap.gateBox(doc), pane()); // in the middle, at 100%
      unfit();
      apply();
    }
    // The gate may be inside a loop or stage that is folded, with no box on the map: open what hides it, draw the map
    // again, and then go to it.
    function reach() {
      var open = YggMap.reveal(view, stageList(), shut, YggMap.gateBox(doc));
      if (open.length !== shut.length) { shut = open; goGate = true; draw(); return; }
      centreGate();
    }
    function shutTo(list) { shut = list; fitted = true; draw(); } // all at once: the map is fitted again
    bar.append(
      command('', 'arrow-left', 'Back', function () { fullOpen = false; onBox = ''; draw(); }),
      tool('minus', 'Zoom out', function () { mv = YggMap.zoom(mv, -1, pane()); unfit(); apply(); }),
      tool('plus', 'Zoom in', function () { mv = YggMap.zoom(mv, 1, pane()); unfit(); apply(); }),
      fitButton = command('', 'maximize', 'Fit', fitIt));
    fitButton.title = 'Fit the whole map';
    if (YggMap.gateBox(doc) !== '') bar.append(command('', 'clock', 'Go to the gate', reach));
    bar.append(
      // One button for all the folds: it expands when every stage and loop is closed, and collapses otherwise.
      YggMap.allShut(view, stageList(), shut)
        ? tool('chevrons-up-down', 'Expand all', function () { shutTo([]); })
        : tool('chevrons-down-up', 'Collapse all', function () { shutTo(YggMap.collapseAll(view, stageList())); }),
      level);
    pressed();

    sheet.append(YggMapView.svg(p, doc, { words: true, turn: turnsOnMap, pick: function (id) { onBox = id; draw(); }, toggle: function (id) { shut = YggMap.toggle(shut, id); draw(); } }));
    canvas.append(sheet);
    // A press on the map's ground and a drag moves it; a press on a box picks the box and leaves the view alone.
    var from = null;
    canvas.addEventListener('wheel', function (e) {
      e.preventDefault();
      var r = canvas.getBoundingClientRect();
      mv = YggMap.wheel(mv, { deltaX: e.deltaX, deltaY: e.deltaY, shiftKey: e.shiftKey }, { x: e.clientX - r.left, y: e.clientY - r.top });
      unfit();
      apply();
    }, { passive: false });
    canvas.addEventListener('pointerdown', function (e) { if (e.target.closest('.box')) return; e.preventDefault(); from = { x: e.clientX - mv.x, y: e.clientY - mv.y }; canvas.setPointerCapture(e.pointerId); });
    canvas.addEventListener('pointermove', function (e) { if (from && mv) { mv = { scale: mv.scale, x: e.clientX - from.x, y: e.clientY - from.y }; unfit(); apply(); } });
    canvas.addEventListener('pointerup', function () { from = null; });
    canvas.addEventListener('click', function () { if (onBox !== '') { onBox = ''; draw(); } });
    wrap.append(bar, canvas);
    if (onBox !== '') wrap.append(boxDetail());
    // The canvas has its size once it is on the page: the first view is the whole map, fitted.
    wrap.fit = function () {
      if (mv && !fitted) apply(); else fitIt();
      if (goGate) { goGate = false; centreGate(); }
    };
    return wrap;
  }

  function boxDetail() {
    var d = YggMap.detail(onBox, doc, view);
    var aside = make('aside', 'boxdetail');
    aside.setAttribute('aria-label', 'Detail of ' + d.title);
    var head = make('div', 'stages-head');
    head.append(make('h2', '', d.title), tool('x', 'Close the detail', function () { onBox = ''; draw(); }));
    aside.append(head);
    if (d.kind !== '') aside.append(make('p', 'line', d.kind));
    var st = make('p', 'st ' + d.state);
    st.append(icon(OF_STATE[d.state] || 'circle'), document.createTextNode(d.words));
    aside.append(st);
    return aside;
  }

  // ---- Drawing
  function area() { return document.getElementById('detail'); }

  function draw() {
    var el = area();
    if (!el) return;
    checkStop();
    var focused = el.contains(document.activeElement) ? document.activeElement : null;
    var again = focused && focused.dataset.fold ? '[data-fold="' + CSS.escape(focused.dataset.fold) + '"]' : '';
    if (focused && focused.dataset.keep) again = drawnAnew === anew ? '[data-keep="' + focused.dataset.keep + '"]' : '#new-stop';
    drawnAnew = anew;
    var selected = chosen(el);
    if (watcher) { watcher.disconnect(); watcher = null; }
    if (resizing) { window.removeEventListener('resize', resizing); resizing = null; }
    el.replaceChildren();
    if (picked === '') {
      el.append(make('p', 'help pad', 'Pick a run from the list.'));
    } else if (problem !== '') {
      el.append(make('p', 'help pad', problem));
    } else if (doc) {
      drawn = Date.now();
      el.append(top(doc.run, doc.waiting));
      var p = mapPlan(fullOpen ? shut : YggMap.overviewClosed(view, doc, stageList()));
      if (fullOpen && p) {
        var full = fullMap(p);
        el.append(make('hr', 'rule'), full);
        full.fit();
      } else {
        fullOpen = false;
        if (doc.waiting) el.append(decide(doc.waiting));
        var plan = YggRun.partsOf(doc);
        if (plan.length > 0) el.append(parts(plan));
        el.append(make('hr', 'rule'), halves(YggRun.rows(doc, view, drawn), p));
        var shown = el.querySelector('.overview'); // its frame has a size now that it is on the page
        if (shown && shown.arrange) shown.arrange();
      }
    } else {
      el.append(make('p', 'help pad', 'Reading the run.'));
    }
    if (again) { var back = el.querySelector(again); if (back) back.focus(); }
    var same = selected === '' ? null : Array.from(el.querySelectorAll('.shell')).find(function (c) { return c.textContent === selected; });
    if (same) window.getSelection().selectAllChildren(same);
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
    if (id === '') { draw(); return false; }
    var run, pack = null;
    try {
      var both = await Promise.all([
        get('run?id=', id),
        get('view?run=', id).catch(function () { return null; })
      ]);
      run = both[0];
      pack = both[1];
    } catch (e) {
      if (n !== asked) return false;
      problem = 'The run could not be read. ' + e.message;
      draw();
      return false;
    }
    if (n !== asked) return false;
    if (run.status !== 200 || !run.json) {
      problem = 'The run could not be read. ' + (run.json && run.json.error ? run.json.error : 'The server answered ' + run.status + '.');
      doc = null;
      draw();
      return false;
    }
    problem = '';
    var before = doc && doc.waiting, did = doc && YggRun.waitOf(doc);
    doc = run.json;
    if (!(doc.waiting && doc.waiting.gate === 'part-done' ? butForCode : YggRun.sameStop)(before, doc.waiting)) {
      anew = before && doc.waiting ? { waiting: doc.waiting, until: Date.now() + NEW_STOP } : null;
      if (before && !saidEarlier) said = ''; // it was said of the stop before
      saidEarlier = false;
      copied = '';
    } else {
      if (before.seen !== doc.waiting.seen) saidEarlier = false; // the words are of this stop now
      var does = YggRun.waitOf(doc);
      if (did && does && did.button !== does.button) held = { waiting: doc.waiting, until: Date.now() + NEW_STOP };
    }
    if (lastSent && lastSent.run === id && !butForCode(lastSent.waiting, doc.waiting)) lastSent = null;
    // The stages come from the graph the run pinned; when it does not come, the table has no stages.
    view = pack && pack.status === 200 && pack.json ? pack.json : null;
    if (!doc.waiting) said = '';
    // Each row and each loop on the map has a stamp of what it holds: a ring turns once when its stamp is new while it runs. The
    // panel is drawn again whole, so a ring made now turns once and a later draw (a fold, a zoom) does not turn it again.
    var now = Object.assign(YggRun.stamps(YggRun.rows(doc, view, Date.now()).rows), YggMap.loopStamps(view, doc));
    turning = YggMotion.on() ? YggRun.changed(prevStamps, now) : [];
    prevStamps = now;
    draw();
    turning = [];
    return true;
  }

  window.YggDetail = {
    ring: ring,
    open: function (id) {
      if (id !== picked) { picked = id; prevStamps = null; doc = null; view = null; problem = ''; aside = ''; anew = null; held = null; folds = {}; said = ''; sending = null; fullOpen = false; mv = null; fitted = true; onBox = ''; shut = []; }
      draw();
      return load();
    },
    refresh: function () { return load(); }
  };
  makeDialogs();
  draw();
})();
