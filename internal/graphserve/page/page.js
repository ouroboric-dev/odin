// The graph editor's page: the frame and the map (spec §3.6). A plain script, read as it is served: no module, no
// build step, no dependency.
//
// The areas of the page, by id:
//
//   the top bar   #packs-toggle opens and closes the list; #pack-name and #pack-version name the open pack; #realm
//                 is the realm preview; #file-toggle opens and closes the file; #mode sets light, dark or system
//   #packs        the list of the store's packs, one button for each in #pack-list
//   #map-tools    the map's controls, shown with a map: #zoom-out, #zoom-in and #zoom-fit, and the scale in #zoom-scale
//   #map          the map of the open pack: drawMap(view) fills it, and it scrolls both ways
//   #fields       the fields of what is picked: pick(id) fills it
//   #verdict      the two parts of the verdict, or the error of a pack that gives no view
//   #file         the text of the graph file: in #lines, one element for each line, <div class="line" data-line="3">,
//                 numbered from 1 as a node's line and end_line are
//
// The state is the one object `state` below. The page reads two documents and writes none: the store
// (ygg.graph-store/v1), once, and the view of the open pack (ygg.graph-view/v1), again every time a pack is opened or
// the realm preview changes, so a file changed on disk shows on the next load.
//
// Four rules hold in this file, and page_test.go checks them:
//
//   - Text from a pack is never markup. Every name, value, refusal and line is written with textContent.
//   - What a pack names is never the id of an element, nor a part of a selector. Every element is looked up by one
//     text in quotes, and the map keeps its boxes in a Map, from the id of a node to its element.
//   - The page's policy refuses a style attribute and a handler attribute, and says nothing when it does. So what
//     shows is set with classes, with the hidden property and with attributes named in quotes, and what listens is
//     added with addEventListener.
//   - The key is in the address, so every path is relative: the script asks for 'api/store' and 'api/view?…' only.

'use strict';

var state = {
  store: null,      // the store document, or null when the server could not list it
  hasNamed: false,  // the command named a pack by folder; the page opens it as @open
  named: null,      // that pack, { name, version, dir }, once a view of it came
  pack: '',         // what is open: '@open', a name of the store, or '' for nothing
  realm: '',        // the realm of the preview, or '' for none
  view: null,       // the view document on screen, or null
  index: new Map(), // what each id of the drawn view picks, { node, loop }: see indexView
  map: null,        // the map on screen, or null when #map holds words: see buildMap
  picked: '',       // the id of the node or reviewer that is picked on the map, or ''
  turn: 0           // counts the views asked for, so that an answer that comes late is dropped
};

var NAMED = '@open';            // the name of the pack the command named by folder
var MODE_KEY = 'ygg-graph-mode'; // where the mode a person chose is kept
var NO_STORE = { cache: 'no-store' };

// ---- Small tools

function byId(id) { return document.getElementById(id); }

// mainArea is the <main> of the page: the map, the fields and the verdict.
function mainArea() { return document.querySelector('main'); }

// make gives a new element with a class and a text. The text is text, whatever it holds.
function make(tag, className, text) {
  var node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined) node.textContent = text;
  return node;
}

// note shows a line of text in a place that is hidden while it has none.
function note(place, text) {
  place.textContent = text;
  place.hidden = text === '';
}

// ---- The mode (spec §3.7): data-theme on the root is light, dark, or absent for the system's mode

function savedMode() {
  try {
    var mode = localStorage.getItem(MODE_KEY);
    return mode === 'light' || mode === 'dark' ? mode : 'system';
  } catch (e) {
    return 'system'; // the browser keeps nothing: the mode follows the system
  }
}

function applyMode(mode) {
  var root = document.documentElement;
  if (mode === 'light' || mode === 'dark') root.dataset.theme = mode;
  else delete root.dataset.theme;
}

function chooseMode(mode) {
  applyMode(mode);
  try {
    if (mode === 'light' || mode === 'dark') localStorage.setItem(MODE_KEY, mode);
    else localStorage.removeItem(MODE_KEY);
  } catch (e) {
    // the browser keeps nothing: the choice lasts until the page is loaded again
  }
}

applyMode(savedMode()); // now, before the page is drawn, so it is never drawn in the other mode first

// ---- The server

// answer reads what the server said: { status, doc, error }. doc is the document of a 200; error is the text of
// any other answer, or the page's own words when the server gave none.
async function answer(asked) {
  var res, doc = null;
  try {
    res = await asked;
  } catch (e) {
    return { status: 0, doc: null, error: 'The page could not reach ygg graph. Is the command still running?' };
  }
  try {
    doc = await res.json();
  } catch (e) {
    doc = null;
  }
  if (res.status === 200 && doc) return { status: 200, doc: doc, error: '' };
  var text = doc && typeof doc.error === 'string' ? doc.error : 'ygg graph answered ' + res.status + ' and no document.';
  return { status: res.status, doc: null, error: text };
}

function askStore() { return answer(fetch('api/store', NO_STORE)); }

// askView asks for the view of a pack, by a name of the store or as @open, with the realm of the preview if any.
function askView(pack, realm) {
  var query = new URLSearchParams({ pack: pack });
  if (realm) query.set('realm', realm);
  return answer(fetch('api/view?' + query, NO_STORE));
}

// ---- The two panels

// showPanel opens or closes a panel, and its toggle says which.
function showPanel(panel, toggle, open) {
  panel.hidden = !open;
  toggle.setAttribute('aria-pressed', open ? 'true' : 'false');
}

function togglePanel(panel, toggle) { showPanel(panel, toggle, panel.hidden); }

function openFile() { showPanel(byId('file'), byId('file-toggle'), true); }

// ---- The list of packs and the realm preview, from the store

function showPacks(storeError) {
  var list = byId('pack-list');
  var packs = state.store ? state.store.packs : [];
  list.replaceChildren();
  byId('graphs-dir').textContent = state.store ? state.store.graphs_dir : '';
  note(byId('store-error'), storeError ? 'The packs could not be listed. ' + storeError : '');
  if (state.hasNamed) {
    var named = state.named || { name: '', version: '' };
    list.append(packItem(NAMED, named.name || 'A pack folder', named.version, 'The folder the command named', ''));
  }
  packs.forEach(function (pack) {
    list.append(packItem(pack.name, pack.name, pack.version || '', '', pack.error || ''));
  });
  if (!storeError && packs.length === 0) list.append(make('li', 'empty', emptyList()));
  markOpen();
}

function emptyList() {
  if (state.store && state.store.graphs_dir === '') return 'factory.yaml has no graphs section, so there is no list.';
  return 'This folder holds no graph pack.';
}

// packItem is one pack of the list: a button that opens it. A pack the store lists with an error still opens, and
// the error is on its button, in the store's words.
function packItem(name, label, version, about, error) {
  var item = make('li');
  var button = make('button', 'pack');
  button.type = 'button';
  button.dataset.pack = name;
  button.append(make('span', 'id', label));
  if (version) button.append(' ', make('span', 'version', version));
  if (about) button.append(make('span', 'note', about));
  if (error) button.append(make('span', 'problem', '✗ ' + error));
  button.addEventListener('click', function () { openPack(name); });
  item.append(button);
  return item;
}

// markOpen marks the button of the open pack. The buttons stay as they are, so the one in use keeps the focus.
function markOpen() {
  byId('pack-list').querySelectorAll('button').forEach(function (button) {
    if (button.dataset.pack === state.pack) button.setAttribute('aria-current', 'true');
    else button.removeAttribute('aria-current');
  });
}

function showRealms() {
  var picker = byId('realm');
  (state.store ? state.store.realms : []).forEach(function (realm) {
    var option = make('option', '', realm.version ? realm.name + ' ' + realm.version : realm.name);
    option.value = realm.name;
    picker.append(option);
  });
}

// ---- The file

// fileLines splits a text at its line breaks, LF or CRLF. A break at the end of the text starts no line.
function fileLines(text) {
  if (text === '') return [];
  var lines = text.split('\n');
  if (lines[lines.length - 1] === '') lines.pop();
  return lines.map(function (line) { return line.endsWith('\r') ? line.slice(0, -1) : line; });
}

// showFile writes the text of the graph file, one element for each line, and the folder it is in. With no text it
// says why there is none.
function showFile(text, dir, why) {
  var all = document.createDocumentFragment();
  fileLines(text).forEach(function (source, i) {
    var line = make('div', 'line');
    line.dataset.line = String(i + 1);
    line.append(make('span', 'no', String(i + 1)), make('span', 'src', source));
    all.append(line);
  });
  byId('lines').replaceChildren(all);
  byId('file-dir').textContent = dir;
  note(byId('file-note'), text === '' ? why : '');
}

// ---- The verdict (spec §3.4)

var PROJECT_MAY_REFUSE = 'A project may still refuse this graph. A run also checks what only a project or a run ' +
  'has: its repos and leaves, the graph pin, the design input, acceptance, needs, the budget, the sandbox, the ' +
  'local model and the agent of each role.';

// said is one thing the verdict says: a sign, a name and a word, and under one that is not ok the words that say
// why, unchanged. The sign and the word say the same, so the sign is not read out.
function said(name, ok, word, why) {
  var box = make('div', 'part');
  var head = make('p', 'part-line');
  var sign = make('span', 'sign', ok ? '✓' : '✗');
  sign.setAttribute('aria-hidden', 'true');
  box.dataset.state = ok ? 'ok' : 'refused';
  head.append(sign, make('span', 'part-name', name), make('span', 'state', word));
  box.append(head);
  if (!ok) box.append(make('p', 'refusal', why));
  return box;
}

// part is one part of the verdict: accepted, or refused with the text of the check that refused.
function part(name, result) {
  return said(name, result.ok, result.ok ? 'accepted' : 'refused', result.refusal || 'The check gave no words.');
}

// say puts what the verdict says in #verdict. The area is on the page from the start, empty and with no height, so
// that a screen reader hears its first words as it hears a change. With words it scrolls, and takes the focus to be
// scrolled with the keys; empty, it is no stop of the Tab key.
function say(parts) {
  var area = byId('verdict');
  area.replaceChildren.apply(area, parts);
  if (parts.length > 0) area.tabIndex = 0;
  else area.removeAttribute('tabindex');
}

function showVerdict(verdict) {
  var machine = verdict.realm ? 'This machine, with the realm ' + verdict.realm : 'This machine';
  say([
    part('Contract', verdict.contract),
    verdict.machine ? part(machine, verdict.machine)
      : make('p', 'skipped', 'This machine: not checked, because the contract refuses the graph.'),
    make('p', 'aside', PROJECT_MAY_REFUSE)
  ]);
}

// ---- The map (spec §3.6, design §5.2). page.css says, at the top of the map's part, what each kind looks like.
//
// drawMap draws what YggLayout.layout(view) gives, as one <svg> in #map:
//
//   <svg class="map-svg" role="group">  a copy of the one page.html holds in #map-start. The viewBox is the layout's
//                                       size with the labels around it; the width and the height are that size
//                                       times the scale, so a zoom changes two attributes
//     <defs>                            the head of an arrow, which each arrow names with marker-end
//     <g class="arrows">                a <polyline> for each arrow, under the boxes
//     <g>                               a <g class="node …"> for each box, in the view's order, which is so the order
//                                       of the Tab key: a button with a name, a <title>, a shape and its words
//     <g class="labels">                the words of each arrow, on a ground, over everything
//
// The tree is built off the page and put in at once. Then fitMap measures the words, which only a drawn text has a
// length for: it cuts what is too long for its room, and puts each label where it sits on no box and no other label.

var FRAMES = ['foreach', 'fanout', 'loop'];
var WAYS_BACK = ['back_to', 'reruns'];
var ARROW_WORDS = { back_to: 'back to', reruns: 'reruns', reviews: 'reviews', over: 'over', deviation_from: 'deviation from' };
var NOTHING_TO_DRAW = 'There is nothing to draw: the graph has no node of a kind the map knows.';

// Sizes, in the layout's units. layout.js gives a plain box 176 by 48, a gate 28 by 28, 32 between two boxes of a
// row, and a frame a caption of 24 over a padding of 16.
var EDGE = 8;        // around the map, inside the drawing
var INSET = 12;      // from the left side of a box to its words
var FRAME_PAD = 16;  // from the left side of a frame to its caption: the frame's padding
var LABEL_H = 15;    // the ground of a label: less than the 16 between two lanes
var LABEL_PAD = 3;   // from the side of that ground to an arrow's words
var GATE_PAD = 1;    // and to a gate's id, which has less room: 12 letters of the mono font are 88 wide
var BESIDE = 6;      // from an upright line to a label beside it
var HEAD = 8;        // the head of an arrow
var CORRIDOR = 92;   // between the two neighbours of a gate: the gate's 28 and 32 at each side
var HIT = 1000;      // what a label on a box or on another label costs, against 1 for each line it cuts
var MAP_PAD = 16;    // the padding of #map (page.css)
var ZOOM_STEP = 1.25, ZOOM_MOST = 2, ZOOM_LEAST = 0.25;

// mapStart is the start of every map: the empty <svg> that page.html holds in a <template>. drawMap copies it. The
// script takes the name of SVG's space from it, since that name is written as an address, and the page's checks
// let the script hold none.
function mapStart() { return byId('map-start').content.firstElementChild; }

// draw gives a new SVG element with a class.
function draw(name, className) {
  var el = document.createElementNS(mapStart().namespaceURI, name);
  if (className) el.setAttribute('class', className);
  return el;
}

// setBox puts a <rect> at r: { x, y, w, h }.
function setBox(el, r) {
  el.setAttribute('x', r.x);
  el.setAttribute('y', r.y);
  el.setAttribute('width', r.w);
  el.setAttribute('height', r.h);
}

// line gives a line of the map's words, with its baseline's start at x, y: { el, text, room, width }. fitMap writes
// the text, cut to the room, and notes the width it then has. A line `after` another shares that one's room.
function line(map, name, className, text, room, after) {
  var made = { el: draw(name, className), text: text, room: room, width: 0, after: after || null };
  map.lines.push(made);
  return made;
}

function at(made, x, y) {
  made.el.setAttribute('x', x);
  made.el.setAttribute('y', y);
  return made.el;
}

// ---- What the view says of a box

// sessionKey is the name a reviewer is picked by: <loop>-<reviewer>, as the refs of a view name it. A view may give
// a reviewer's node that key or the id the file gives it, which another node may have too; the page takes both.
function sessionKey(loop, id) { return id.startsWith(loop.id + '-') ? id : loop.id + '-' + id; }

// indexView gives, for every id that can be picked, what it picks: { key, node, loop }. key is what state.picked
// holds for it. A node is found by its id. A reviewer is found by its session key, with its loop. The three inner
// boxes of a loop pick the loop. The ids are in the view's order: a node before what it holds, a loop's inner boxes
// before its reviewers.
function indexView(view) {
  var index = new Map();
  function add(id, key, node, loop) { if (!index.has(id)) index.set(id, { key: key, node: node, loop: loop }); }
  function walk(nodes) {
    (nodes || []).forEach(function (node) {
      add(node.id, node.id, node, null);
      if (node.kind === 'loop') {
        ['#implementer', '#checks', '#reviewers'].forEach(function (part) { add(node.id + part, node.id, node, null); });
        (node.reviewers || []).forEach(function (reviewer) {
          var key = sessionKey(node, reviewer.id);
          add(key, key, reviewer, node);
        });
      }
      if (node.kind === 'foreach' || node.kind === 'fanout') walk(node.body);
    });
  }
  walk(view.nodes);
  return index;
}

// keyOf is the id a box of the layout is found by in the index: its own, and for a reviewer in a loop its session
// key, which the box that holds it gives.
function keyOf(box, index) {
  var holder = box.kind === 'reviewer' && box.parent.endsWith('#reviewers') ? index.get(box.parent) : null;
  return holder ? sessionKey(holder.node, box.id) : box.id;
}

// given is the value of a field of a node: what the file gives it, else what the contract implies, else undefined.
function given(node, key) {
  var found = (node.fields || []).concat(node.implied || []).find(function (field) { return field.key === key; });
  return found ? found.value : undefined;
}

function counted(n, one) { return n + ' ' + one + (n === 1 ? '' : 's'); }

// attemptsWords says how often a loop tries, for the arrow from its reviewers back to its implementer.
function attemptsWords(loop) {
  var attempts = given(loop, 'attempts');
  return typeof attempts === 'number' ? 'up to ' + counted(attempts, 'attempt') : 'findings';
}

// checksOf says what a loop's checks are: { names, realm }. A loop that names its checks has those. A loop with
// realm: leaf has the checks of the realm picked in the realm preview, and realm then names it; with no realm
// picked, names is null: the checks come from the leaf's realm, and no one knows them here.
function checksOf(loop, view) {
  var own = given(loop, 'checks');
  if (Array.isArray(own)) return { names: own.map(String), realm: '' };
  if (given(loop, 'realm') !== 'leaf') return { names: [], realm: '' };
  var realm = ((state.store && state.store.realms) || []).find(function (r) { return r.name === view.verdict.realm; });
  return realm ? { names: realm.checks || [], realm: realm.name } : { names: null, realm: '' };
}

// checksWords says the checks of a loop in full, for a screen reader and for the fields.
function checksWords(checks) {
  if (!checks.names) return 'from the leaf\'s realm. Pick a realm in the realm preview to see its checks.';
  var from = checks.realm ? 'from the realm ' + checks.realm + ', picked in the realm preview: ' : '';
  return from + (checks.names.length > 0 ? checks.names.join(', ') : 'none');
}

// shortId is a reviewer's id as the file has it: its session key without the loop's id, which the frame around it
// says.
function shortId(id, loop) {
  return loop && id.startsWith(loop.id + '-') && id.length > loop.id.length + 1 ? id.slice(loop.id.length + 1) : id;
}

// about says what a box shows: its look (the classes of page.css), its first line (name, an id of the pack, or word,
// one of the page's own), the note under or after it, and says, its name for a screen reader and for the pointer,
// which holds the whole id. found is what the box picks.
function about(box, found, view) {
  var node = found.node, role = given(node, 'role');
  var roleWords = typeof role === 'string' ? 'role ' + role : '';
  var also = roleWords ? ', ' + roleWords : '';
  switch (box.kind) {
  case 'agent':
    return { look: 'box agent', name: node.id, note: roleWords, says: 'agent ' + node.id + also };
  case 'reviewer':
    return { look: 'box agent', name: shortId(node.id, found.loop), note: roleWords,
      says: 'reviewer ' + found.key + (found.loop ? ' of loop ' + found.loop.id : '') + also };
  case 'implementer':
    return { look: 'box agent', word: 'implementer', note: roleWords, says: 'implementer of loop ' + node.id + also };
  case 'checks':
    return aboutChecks(node, checksOf(node, view));
  case 'reviewers':
    return { look: 'box step', word: 'reviewers', note: 'none', says: 'reviewers of loop ' + node.id + ': none' };
  case 'gate':
    return { look: 'gate', name: node.id, says: 'gate ' + node.id };
  case 'loop':
    return { look: 'frame', name: node.id, note: 'loop', says: 'loop ' + node.id + ', ' + attemptsWords(node) };
  case 'foreach':
  case 'fanout':
    return aboutFrame(node);
  default:
    return { look: 'box step', name: node.id, note: box.kind, says: box.kind + ' ' + node.id };
  }
}

// aboutChecks is the checks box of a loop: how many checks and the first of their names, as many as fit.
function aboutChecks(loop, checks) {
  var names = checks.names;
  return {
    look: 'box step',
    word: names && names.length > 0 ? counted(names.length, 'check') : 'checks',
    note: !names ? 'from the leaf\'s realm' : names.length > 0 ? names.join(', ') : 'none',
    says: 'checks of loop ' + loop.id + ': ' + checksWords(checks)
  };
}

// aboutFrame is a foreach or a fanout: a dashed frame, with what it repeats over.
function aboutFrame(node) {
  var over = given(node, 'over');
  var words = node.kind + (typeof over === 'string' ? ' over ' + over : '');
  return { look: 'frame dashed', name: node.id, note: words, says: node.kind + ' ' + node.id + words.slice(node.kind.length) };
}

// ---- The boxes

// drawNode draws one box as a button of the map: a click, Enter or Space picks what it stands for, by its key.
function drawNode(map, box, key, what) {
  var group = draw('g', 'node ' + what.look), title = draw('title');
  title.textContent = what.says;
  group.setAttribute('tabindex', '0');
  group.setAttribute('role', 'button');
  group.setAttribute('aria-label', what.says);
  group.append(title);
  if (box.kind === 'gate') drawGate(map, group, box, what);
  else if (FRAMES.includes(box.kind)) drawFrame(map, group, box, what);
  else drawPlain(map, group, box, what);
  group.addEventListener('click', function (event) {
    event.stopPropagation(); // a click that reaches #map is a click on the ground, which picks nothing
    pick(key);
  });
  group.addEventListener('keydown', function (event) {
    if (event.key !== 'Enter' && event.key !== ' ') return;
    event.preventDefault();
    pick(key);
  });
  return group;
}

// rect gives a <rect> of a box, with round corners.
function rect(className, box, corner) {
  var el = draw('rect', className);
  setBox(el, box);
  el.setAttribute('rx', corner);
  return el;
}

// drawPlain draws a box of 176 by 48: its ground, its edge, and two lines of words.
function drawPlain(map, group, box, what) {
  var room = box.w - 2 * INSET;
  var first = line(map, 'text', what.word ? 'word' : 'name', what.word || what.name, room);
  var second = line(map, 'text', 'note', what.note || '', room);
  group.append(rect('ground', box, 4), rect('shape', box, 4), at(first, box.x + INSET, box.y + 20),
    at(second, box.x + INSET, box.y + 37));
}

// drawGate draws a gate as a diamond, and its id as a label that placeLabels puts under it.
function drawGate(map, group, box, what) {
  var diamond = draw('polygon', 'shape'), ground = draw('rect', 'ground');
  var cx = box.x + box.w / 2, cy = box.y + box.h / 2;
  diamond.setAttribute('points', [cx, box.y, box.x + box.w, cy, cx, box.y + box.h, box.x, cy].join(' '));
  var name = line(map, 'text', 'name', what.name, 176);
  group.append(diamond, ground, name.el);
  map.labels.push({ ground: ground, line: name, arrow: null, pad: GATE_PAD, narrow: CORRIDOR - 2 * GATE_PAD,
    spots: function (w) { return gateSpots(box, w); } });
}

// drawFrame draws a loop, a foreach or a fanout: its edge, and its id and kind in the caption over its padding. All
// of its area is the frame's to click, where no box of its own lies over it.
function drawFrame(map, group, box, what) {
  var caption = draw('text'), room = box.w - 2 * FRAME_PAD;
  var name = line(map, 'tspan', 'name', what.name, room);
  var note = line(map, 'tspan', 'note', what.note, room, name);
  note.el.setAttribute('dx', '8');
  caption.setAttribute('x', box.x + FRAME_PAD);
  caption.setAttribute('y', box.y + 17);
  caption.append(name.el, note.el);
  group.append(rect('shape', box, 6), caption);
}

// ---- The arrows

// arrowHead is the head every arrow ends in. An arrow names it with marker-end: the page's checks refuse a <use>
// with an address.
function arrowHead() {
  var defs = draw('defs'), marker = draw('marker'), head = draw('path', 'head');
  marker.setAttribute('id', 'arrow-head');
  marker.setAttribute('viewBox', '0 0 8 8');
  marker.setAttribute('refX', '8');
  marker.setAttribute('refY', '4');
  marker.setAttribute('markerWidth', String(HEAD));
  marker.setAttribute('markerHeight', String(HEAD));
  marker.setAttribute('markerUnits', 'userSpaceOnUse');
  marker.setAttribute('orient', 'auto');
  head.setAttribute('d', 'M0,0.5 L8,4 L0,7.5 Z');
  marker.append(head);
  defs.append(marker);
  return defs;
}

// arrowWords says an arrow in words a person reads: its kind, the attempts of a loop on the arrow from its reviewers
// back to its implementer, and that the contract implies it when no line of the file gives it.
function arrowWords(arrow) {
  if (arrow.kind === 'findings') return attemptsWords(state.index.get(arrow.to).node);
  return (ARROW_WORDS[arrow.kind] || arrow.kind) + (arrow.implied ? ' (implied)' : '');
}

// drawArrow draws an arrow through its points: a way back is dashed, an implied one dotted. Its words go on a
// ground of their own, in the layer over the boxes, where placeLabels puts them.
function drawArrow(map, arrow, arrows, labels) {
  var path = draw('polyline', 'arrow' + (arrow.implied ? ' implied' : WAYS_BACK.includes(arrow.kind) ? ' back' : ''));
  var label = draw('g'), ground = draw('rect', 'ground'), words = line(map, 'text', 'note', arrowWords(arrow), Infinity);
  path.setAttribute('points', arrow.points.map(function (p) { return p.x + ',' + p.y; }).join(' '));
  path.setAttribute('marker-end', 'url(#arrow-head)');
  arrows.append(path);
  label.append(ground, words.el);
  labels.append(label);
  map.labels.push({ ground: ground, line: words, arrow: arrow, pad: LABEL_PAD, narrow: 0,
    spots: function (w) { return arrowSpots(arrow, w); } });
}

// ---- Where a label goes

function overlap(a, b) { return a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h; }

function within(a, b) { return a.x >= b.x && a.x + a.w <= b.x + b.w && a.y >= b.y && a.y + a.h <= b.y + b.h; }

// gateSpots are the places for a gate's id, best first. Right under the diamond, between the gate's two neighbours,
// when the id has that room and 4 to spare at each side. Else under the boxes of its row, which reach 10 lower than
// a gate. Then right under the diamond with no room to spare, a line lower than the row's boxes, and those two
// lower lines beside the middle, which is the place for a gate with an arrow out of its lower corner.
function gateSpots(box, w) {
  var cx = box.x + box.w / 2, under = box.y + box.h, rows = [under + 11, under + 11 + LABEL_H];
  function spot(x, y) { return { x: x, y: y, w: w, h: LABEL_H }; }
  var close = w <= CORRIDOR ? [spot(cx - w / 2, under + 1)] : [];
  var middle = [spot(cx - w / 2, rows[0])].concat(close, [spot(cx - w / 2, rows[1])]);
  if (w <= CORRIDOR - 8) middle = close.concat([spot(cx - w / 2, rows[0]), spot(cx - w / 2, rows[1])]);
  return middle.concat([cx + BESIDE, cx - BESIDE - w].flatMap(function (x) { return rows.map(function (y) { return spot(x, y); }); }));
}

// stretch picks the run of an arrow that carries its label: the longest level run with room for the words, else
// the longest upright run, else the longest run.
function stretch(arrow, w) {
  var runs = arrow.points.slice(1).map(function (q, i) {
    var p = arrow.points[i];
    return { p: p, q: q, level: p.y === q.y, length: Math.abs(q.x - p.x) + Math.abs(q.y - p.y) };
  });
  function longest(some) {
    return some.reduce(function (best, run) { return !best || run.length > best.length ? run : best; }, null);
  }
  return longest(runs.filter(function (run) { return run.level && run.length >= w + 2 * HEAD; })) ||
    longest(runs.filter(function (run) { return !run.level; })) || longest(runs);
}

// arrowSpots are the places for an arrow's words, best first: on the middle of a level run, or beside the middle of
// an upright one, to its right and then to its left; then further along the run, a step at a time, each way.
function arrowSpots(arrow, w) {
  var run = stretch(arrow, w), mx = (run.p.x + run.q.x) / 2, my = (run.p.y + run.q.y) / 2;
  var step = run.level ? w / 2 + 4 : LABEL_H;
  var reach = Math.max(run.length / 2 - (run.level ? w / 2 + HEAD : LABEL_H / 2), 0);
  var steps = [0, 1, -1, 2, -2, 3, -3].filter(function (n) { return Math.abs(n * step) <= reach; });
  if (run.level) {
    return steps.map(function (n) { return { x: mx + n * step - w / 2, y: my - LABEL_H / 2, w: w, h: LABEL_H }; });
  }
  return [mx + BESIDE, mx - BESIDE - w].flatMap(function (x) {
    return steps.map(function (n) { return { x: x, y: my + n * step - LABEL_H / 2, w: w, h: LABEL_H }; });
  });
}

// trouble counts what a label at r would sit on: HIT for a box, for the edge of a frame and for a label that is
// placed, and 1 for each run of another arrow that it would cut.
function trouble(map, r, own) {
  var cost = 0;
  map.solid.forEach(function (box) {
    if (overlap(r, box) && !(box.frame && within(r, box))) cost += HIT;
  });
  map.taken.forEach(function (label) { if (overlap(r, label)) cost += HIT; });
  map.plan.arrows.forEach(function (arrow) {
    if (arrow === own) return;
    arrow.points.slice(1).forEach(function (q, i) {
      var p = arrow.points[i];
      var run = { x: Math.min(p.x, q.x), y: Math.min(p.y, q.y), w: Math.abs(q.x - p.x), h: Math.abs(q.y - p.y) };
      if (overlap(r, run)) cost += 1;
    });
  });
  return cost;
}

// bestSpot gives the place of a label that costs least, the first of them: { r, cost }.
function bestSpot(map, label) {
  var best = null;
  label.spots(label.line.width + 2 * label.pad).forEach(function (r) {
    var cost = trouble(map, r, label.arrow);
    if (!best || cost < best.cost) best = { r: r, cost: cost };
  });
  return best;
}

// placeLabels puts every label: the ids of the gates first, which have the least room, then the words of the
// arrows. A gate's id that fits nowhere whole is cut to the room between its neighbours.
function placeLabels(map) {
  map.taken = [];
  map.labels.forEach(function (label) {
    var spot = bestSpot(map, label);
    if (spot.cost >= HIT && label.line.width > label.narrow && label.narrow > 0) {
      cutLine(label.line, label.narrow);
      spot = bestSpot(map, label);
    }
    setBox(label.ground, spot.r);
    at(label.line, spot.r.x + label.pad, spot.r.y + 11);
    map.taken.push(spot.r);
  });
}

// ---- The words, measured

// cutLine cuts a line to a room, with an ellipsis, and notes its width. The whole text stays in the box's name.
function cutLine(made, room) {
  if (made.width <= room) return;
  var letters = Array.from(made.text), keep = Math.ceil(letters.length * room / made.width);
  do {
    keep--;
    made.el.textContent = keep > 0 ? letters.slice(0, keep).join('') + '…' : '';
    made.width = made.el.getComputedTextLength();
  } while (keep > 0 && made.width > room);
}

// fitMap writes the words of a map that is on the page, each cut to its room, puts the labels, and sets the
// viewBox around the layout and the labels. It runs again when a font comes, since the words change width then.
function fitMap(map) {
  map.lines.forEach(function (made) { made.el.textContent = made.text; });
  var widths = map.lines.map(function (made) { return made.el.getComputedTextLength(); }); // all read, then written
  map.lines.forEach(function (made, i) {
    made.width = widths[i];
    cutLine(made, made.after ? made.room - made.after.width - 8 : made.room);
  });
  placeLabels(map);
  var x0 = 0, y0 = 0, x1 = map.plan.width, y1 = map.plan.height;
  map.taken.forEach(function (r) {
    x0 = Math.min(x0, r.x);
    y0 = Math.min(y0, r.y);
    x1 = Math.max(x1, r.x + r.w);
    y1 = Math.max(y1, r.y + r.h);
  });
  map.bounds = { x: Math.floor(x0) - EDGE, y: Math.floor(y0) - EDGE, w: Math.ceil(x1 - x0) + 2 * EDGE + 1, h: Math.ceil(y1 - y0) + 2 * EDGE + 1 };
  map.svg.setAttribute('viewBox', [map.bounds.x, map.bounds.y, map.bounds.w, map.bounds.h].join(' '));
}

// ---- The scale

// fitScale is the scale at which the whole map is in its area, and never more than 1.
function fitScale(map) {
  var area = byId('map');
  var w = Math.max(area.clientWidth - 2 * MAP_PAD, 1), h = Math.max(area.clientHeight - 2 * MAP_PAD, 1);
  return Math.min(1, w / map.bounds.w, h / map.bounds.h);
}

// setScale sets the size of the drawing: from the scale that shows the map whole, or a quarter if that is less,
// up to twice its size.
function setScale(map, scale) {
  map.scale = Math.min(ZOOM_MOST, Math.max(Math.min(ZOOM_LEAST, fitScale(map)), scale));
  map.svg.setAttribute('width', Math.max(Math.floor(map.bounds.w * map.scale), 1));
  map.svg.setAttribute('height', Math.max(Math.floor(map.bounds.h * map.scale), 1));
  byId('zoom-scale').textContent = Math.round(map.scale * 100) + '%';
}

// zoomBy makes the map larger or smaller around the middle of what is seen. A step that crosses 100% stops on it.
function zoomBy(factor) {
  var map = state.map, area = byId('map');
  if (!map) return;
  var was = map.scale, next = was * factor;
  if ((was < 1 && next > 1) || (was > 1 && next < 1)) next = 1;
  var cx = (area.scrollLeft + area.clientWidth / 2) / was, cy = (area.scrollTop + area.clientHeight / 2) / was;
  setScale(map, next);
  area.scrollLeft = cx * map.scale - area.clientWidth / 2;
  area.scrollTop = cy * map.scale - area.clientHeight / 2;
}

function fitToArea() {
  if (state.map) setScale(state.map, fitScale(state.map));
}

// refit measures the words of the map again: a font that comes late changes how wide they are.
function refit() {
  if (!state.map) return;
  fitMap(state.map);
  setScale(state.map, state.map.scale);
}

// ---- The drawing

// inOrder gives the boxes of a layout in the view's order, which the Tab key then follows: the layout puts a node
// that reviews another in that one's column, wherever the view has it.
function inOrder(boxes, index) {
  var order = new Map();
  Array.from(index.keys()).forEach(function (id, i) { order.set(id, i); });
  return boxes.slice().sort(function (a, b) { return order.get(keyOf(a, index)) - order.get(keyOf(b, index)); });
}

// buildMap makes the drawing of a layout, off the page: { pack, plan, svg, boxes, lines, labels, solid, taken,
// bounds, scale }. boxes is the Map from the key of a box to its element; solid is what a label may not sit on.
function buildMap(view, plan) {
  var map = { pack: state.pack, plan: plan, svg: mapStart().cloneNode(true), boxes: new Map(), lines: [], labels: [],
    solid: [], taken: [], bounds: null, scale: 1 };
  var arrows = draw('g', 'arrows'), nodes = draw('g'), labels = draw('g', 'labels');
  var full = new Set(plan.boxes.map(function (box) { return box.parent; })); // the boxes that hold a box
  map.svg.setAttribute('aria-label', 'Map of the graph pack ' + (view.pack.name || state.pack));
  arrows.setAttribute('aria-hidden', 'true'); // the fields of a node say what its arrows say
  labels.setAttribute('aria-hidden', 'true');
  inOrder(plan.boxes, state.index).forEach(function (box) {
    if (box.kind === 'reviewers' && full.has(box.id)) return; // its reviewers fill it: there is nothing to draw
    var key = keyOf(box, state.index);
    var group = drawNode(map, box, key, about(box, state.index.get(key), view));
    if (!map.boxes.has(key)) map.boxes.set(key, group);
    map.solid.push({ x: box.x, y: box.y, w: box.w, h: box.h, frame: FRAMES.includes(box.kind) });
    nodes.append(group);
  });
  plan.arrows.forEach(function (arrow) { drawArrow(map, arrow, arrows, labels); });
  map.svg.append(arrowHead(), arrows, nodes, labels);
  return map;
}

// stopMap forgets the map on screen and hides its controls.
function stopMap() {
  state.map = null;
  byId('map-tools').hidden = true;
}

// drawMap draws the map of a view in #map, from YggLayout.layout(view). A new map starts fitted to its area when it
// is wider than that, else at its own size; the map of the pack that was on screen keeps its scale and its place.
function drawMap(view) {
  var area = byId('map'), old = state.map && state.map.pack === state.pack ? state.map : null;
  var kept = old ? { scale: old.scale, left: area.scrollLeft, top: area.scrollTop } : null;
  var plan = YggLayout.layout(view);
  stopMap();
  state.index = indexView(view);
  if (plan.boxes.length === 0) {
    area.replaceChildren(make('p', 'hint', NOTHING_TO_DRAW));
    return;
  }
  var map = buildMap(view, plan);
  byId('map-tools').hidden = false;
  area.replaceChildren(map.svg);
  fitMap(map);
  setScale(map, kept ? kept.scale : map.bounds.w > area.clientWidth - 2 * MAP_PAD ? fitScale(map) : 1);
  area.scrollLeft = kept ? kept.left : 0;
  area.scrollTop = kept ? kept.top : 0;
  state.map = map;
}

// ---- What is picked

// jsonText writes a value of the file as JSON, with a space after each comma and colon.
function jsonText(value) {
  if (Array.isArray(value)) return '[' + value.map(jsonText).join(', ') + ']';
  if (value && typeof value === 'object') {
    return '{' + Object.keys(value).map(function (key) { return JSON.stringify(key) + ': ' + jsonText(value[key]); }).join(', ') + '}';
  }
  return JSON.stringify(value);
}

// roleWords says the agent and the model factory.yaml gives a role.
function roleWords(name) {
  if (!state.store) return 'The roles of factory.yaml could not be listed.';
  var role = state.store.roles.find(function (r) { return r.name === name; });
  if (!role) return 'factory.yaml defines no role named ' + name + '.';
  return 'agent ' + role.agent + (role.model ? ', model ' + role.model : ', no model');
}

// pairs lists fields: each key, and its value as JSON. A role has its agent and model beside it.
function pairs(fields) {
  var list = make('dl', 'pairs');
  fields.forEach(function (field) {
    var value = make('dd');
    value.append(make('span', 'value', jsonText(field.value)));
    if (field.key === 'role' && typeof field.value === 'string') value.append(make('span', 'caption', roleWords(field.value)));
    list.append(make('dt', 'caption', field.key), value);
  });
  return list;
}

// showFields writes #fields: the id, the kind and the lines of what is picked, its fields in the file's order, then
// what the contract implies, and for a loop its checks. With nothing picked it says so.
function showFields(found) {
  var area = byId('fields');
  if (!found) {
    area.replaceChildren(make('p', 'hint', 'Nothing is picked.'));
    area.removeAttribute('tabindex');
    return;
  }
  var node = found.node, head = make('h2'), parts = [head];
  var lines = node.line === node.end_line ? 'line ' + node.line : 'lines ' + node.line + ' to ' + node.end_line;
  head.append(make('span', 'id', found.key), make('span', 'caption', found.loop ? 'reviewer of loop ' + found.loop.id : node.kind),
    make('span', 'caption', lines));
  parts.push((node.fields || []).length > 0 ? pairs(node.fields) : make('p', 'hint', 'The file gives it no field.'));
  if ((node.implied || []).length > 0) {
    parts.push(make('h3', 'caption', 'Given by the contract, not written in the file'), pairs(node.implied));
  }
  if (node.kind === 'loop') parts.push(make('p', 'caption', 'Checks: ' + checksWords(checksOf(node, state.view))));
  area.replaceChildren.apply(area, parts);
  area.tabIndex = 0; // the fields may be longer than their area: the keys scroll what has the focus
}

// mark shows what an id picks and gives it, { key, node, loop }, or null for an id that picks nothing: it writes the
// fields, gives the box the look of what is picked, and marks its lines in the file. #fields is written here and
// nowhere else.
function mark(id) {
  var found = state.index.get(id) || null, lines = byId('lines'), boxes = state.map ? state.map.boxes : new Map();
  if (boxes.has(state.picked)) boxes.get(state.picked).classList.remove('picked');
  lines.querySelectorAll('.picked').forEach(function (el) { el.classList.remove('picked'); });
  state.picked = found ? found.key : '';
  showFields(found);
  if (!found) return null;
  if (boxes.has(state.picked)) boxes.get(state.picked).classList.add('picked');
  for (var n = found.node.line; n <= found.node.end_line; n++) {
    if (lines.children[n - 1]) lines.children[n - 1].classList.add('picked');
  }
  return found;
}

// seen says whether any of an element is in the area that scrolls it.
function seen(el, area) {
  var a = el.getBoundingClientRect(), b = area.getBoundingClientRect();
  return a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom;
}

// reveal scrolls the open file to the first line of what is picked, and the map to its box when no part of it is
// in view. Nothing glides: the page moves at once, as a person who asked for less motion wants.
function reveal() {
  var first = byId('lines').querySelector('.picked'), box = state.map && state.map.boxes.get(state.picked);
  if (first && !byId('file').hidden) first.scrollIntoView({ block: 'center' });
  if (box && !seen(box, byId('map'))) box.scrollIntoView({ block: 'nearest', inline: 'nearest' });
}

// pick shows the fields of a node or a reviewer in #fields, outlines its box, opens the file and scrolls it to the
// lines, which it marks. The id is a node's, a reviewer's session key, or one of the three inner boxes of a loop,
// which pick the loop. '' picks nothing, and #fields then says so.
function pick(id) {
  if (!mark(id)) return;
  openFile();
  reveal();
}

// pickAgain picks, in a view that was loaded again, what was picked before, if it is still there. It opens nothing.
function pickAgain(id) {
  if (mark(id)) reveal();
}

// noMap says in #map why there is no map, and hides the fields. The stylesheet then gives the verdict the room.
function noMap(why) {
  stopMap();
  byId('map').replaceChildren(make('p', 'hint', why));
  byId('fields').hidden = true;
  mainArea().dataset.map = 'none';
}

// ---- What the page shows: a view, a pack that gives none, or no pack

function showView(view) {
  // The pack that was on screen, loaded again or with another realm, keeps what was picked, if that is still there.
  var again = state.map && state.map.pack === state.pack ? state.picked : '';
  state.view = view;
  if (state.pack === NAMED) state.named = view.pack;
  // A pack whose pack.yaml does not load has no name of its own: the bar then shows the name it was opened by.
  byId('pack-name').textContent = view.pack.name || (state.pack === NAMED ? '' : state.pack);
  byId('pack-version').textContent = view.pack.version;
  showFile(view.text, view.pack.dir, 'The pack has no graph file to show.');
  showVerdict(view.verdict);
  pick('');
  if (!view.verdict.contract.ok) {
    noMap('There is no map: the contract refuses this graph. The file and the refusal say why.');
    openFile();
    return;
  }
  byId('fields').hidden = false;
  delete mainArea().dataset.map;
  // A fault in the drawing is the page's own, not the document's: #map says so, and the verdict and the file stay.
  try {
    drawMap(view);
  } catch (e) {
    stopMap();
    byId('map').replaceChildren(make('p', 'problem', 'The map could not be drawn. ' + (e && e.message ? e.message : e)));
  }
  if (state.map && again) pickAgain(again);
}

// showError shows the text of an answer that is no view, in the verdict, as text. The list of packs stays in use.
function showError(text) {
  var named = state.pack && state.pack !== NAMED;
  state.view = null;
  byId('pack-name').textContent = named ? state.pack : '';
  byId('pack-version').textContent = '';
  showFile('', '', 'There is no file to show: this pack gives no view.');
  pick('');
  noMap('There is no map: this pack gives no view. The words under this say why.');
  say([said(named ? 'No view of ' + state.pack : 'No view', false, '', text)]);
}

function showNoPack() {
  state.view = null;
  byId('pack-name').textContent = '';
  byId('pack-version').textContent = '';
  showFile('', '', 'No pack is open.');
  noMap('No pack is open. Pick one from the list of packs.');
  say([]);
}

var NOT_EXPECTED = 'ygg graph sent a document this page cannot show. ';

// showAnswer shows a view, or the error of an answer that is none, and says whether it was a view. A document that
// is not the view the page expects is shown as an error too, with what the page tripped on, instead of a page drawn
// by half.
function showAnswer(got) {
  if (got.status !== 200) {
    showError(got.error);
    return false;
  }
  try {
    showView(got.doc);
    return true;
  } catch (e) {
    showError(NOT_EXPECTED + e);
    return false;
  }
}

// ---- What a person does

// load asks for the view of the open pack again and shows the answer, unless a later one was asked for meanwhile.
async function load() {
  var turn = ++state.turn;
  mainArea().setAttribute('aria-busy', 'true');
  var got = await askView(state.pack, state.realm);
  if (turn !== state.turn) return;
  mainArea().removeAttribute('aria-busy');
  showAnswer(got);
}

function openPack(name) {
  state.pack = name;
  markOpen();
  return load();
}

function listen() {
  byId('packs-toggle').addEventListener('click', function () { togglePanel(byId('packs'), byId('packs-toggle')); });
  byId('file-toggle').addEventListener('click', function () {
    togglePanel(byId('file'), byId('file-toggle'));
    reveal(); // a file that opens shows the lines of what is picked
  });
  byId('realm').addEventListener('change', function (event) {
    state.realm = event.target.value;
    if (state.pack) load();
  });
  byId('mode').addEventListener('change', function (event) { chooseMode(event.target.value); });
  byId('zoom-out').addEventListener('click', function () { zoomBy(1 / ZOOM_STEP); });
  byId('zoom-in').addEventListener('click', function () { zoomBy(ZOOM_STEP); });
  byId('zoom-fit').addEventListener('click', fitToArea);
  // A click on the ground of the map, and Escape in the map, the fields or the verdict, pick nothing.
  byId('map').addEventListener('click', function () { pick(''); });
  mainArea().addEventListener('keydown', function (event) {
    if (event.key === 'Escape') pick('');
  });
  document.fonts.addEventListener('loadingdone', refit);
}

// showStore fills the realm preview and the list of packs from the store. A store that is not the document the page
// expects is shown as one that could not be listed.
function showStore(store) {
  state.store = store.doc;
  try {
    showRealms();
    showPacks(store.error);
  } catch (e) {
    state.store = null;
    showPacks(NOT_EXPECTED + e);
  }
}

// start reads the store and tries the pack the command named. A 404 there means the command named none: the page
// then starts on the list of packs. The list is also open when the named pack gives no view, and when the packs
// could not be listed, since the list is where the page says so.
async function start() {
  listen();
  byId('mode').querySelectorAll('input').forEach(function (input) { input.checked = input.value === savedMode(); });
  var asked = [askStore(), askView(NAMED, '')];
  var store = await asked[0];
  var first = await asked[1];
  var viewed = false;
  if (first.status === 404) {
    showNoPack();
  } else {
    state.hasNamed = first.status !== 0;
    state.pack = state.hasNamed ? NAMED : '';
    viewed = showAnswer(first);
  }
  showStore(store);
  showPanel(byId('packs'), byId('packs-toggle'), !viewed || !byId('store-error').hidden);
}

document.addEventListener('DOMContentLoaded', start);
