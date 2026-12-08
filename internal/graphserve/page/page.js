// The graph editor's page: the frame (spec §3.6). A plain script, read as it is served: no module, no build step,
// no dependency.
//
// The areas of the page, by id:
//
//   the top bar   #packs-toggle opens and closes the list; #pack-name and #pack-version name the open pack; #realm
//                 is the realm preview; #file-toggle opens and closes the file; #mode sets light, dark or system
//   #packs        the list of the store's packs, one button for each in #pack-list
//   #map          the map of the open pack: drawMap(view) fills it
//   #fields       the fields of what is picked: pick(id) fills it
//   #verdict      the two parts of the verdict, or the error of a pack that gives no view
//   #file         the text of the graph file: in #lines, one element for each line, <div class="line" data-line="3">,
//                 numbered from 1 as a node's line and end_line are
//
// The state is the one object `state` below. The page reads two documents and writes none: the store
// (ygg.graph-store/v1), once, and the view of the open pack (ygg.graph-view/v1), again every time a pack is opened or
// the realm preview changes, so a file changed on disk shows on the next load.
//
// Three rules hold in this file, and page_test.go checks them:
//
//   - Text from a pack is never markup. Every name, value, refusal and line is written with textContent.
//   - The page's policy refuses a style attribute and a handler attribute, and says nothing when it does. So what
//     shows is set with classes, with the hidden property and with el.style.setProperty, and what listens is added
//     with addEventListener.
//   - The key is in the address, so every path is relative: the script asks for 'api/store' and 'api/view?…' only.

'use strict';

var state = {
  store: null,      // the store document, or null when the server could not list it
  hasNamed: false,  // the command named a pack by folder; the page opens it as @open
  named: null,      // that pack, { name, version, dir }, once a view of it came
  pack: '',         // what is open: '@open', a name of the store, or '' for nothing
  realm: '',        // the realm of the preview, or '' for none
  view: null,       // the view document on screen, or null
  picked: '',       // the id of what is picked on the map, or ''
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

function setText(id, text) { byId(id).textContent = text; }

// note shows a line of text in a place that is hidden while it has none.
function note(id, text) {
  var place = byId(id);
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
function showPanel(panelId, toggleId, open) {
  byId(panelId).hidden = !open;
  byId(toggleId).setAttribute('aria-pressed', open ? 'true' : 'false');
}

function togglePanel(panelId, toggleId) { showPanel(panelId, toggleId, byId(panelId).hidden); }

// ---- The list of packs and the realm preview, from the store

function showPacks(storeError) {
  var list = byId('pack-list');
  var packs = state.store ? state.store.packs : [];
  list.replaceChildren();
  setText('graphs-dir', state.store ? state.store.graphs_dir : '');
  note('store-error', storeError ? 'The packs could not be listed. ' + storeError : '');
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
  setText('file-dir', dir);
  note('file-note', text === '' ? why : '');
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

// ---- The map and what is picked. The next task (GE-T12) fills these two functions.

// drawMap draws the map of a view in #map, from YggLayout.layout(view). For now it says how many nodes the pack has.
function drawMap(view) {
  var count = countNodes(view.nodes);
  byId('map').replaceChildren(make('p', 'hint', 'The pack has ' + count + (count === 1 ? ' node.' : ' nodes.')));
}

// countNodes counts the nodes of a graph, those of a body too.
function countNodes(nodes) {
  return (nodes || []).reduce(function (sum, node) { return sum + 1 + countNodes(node.body); }, 0);
}

// pick shows the fields of a node or a reviewer in #fields and scrolls the file to its lines; '' picks nothing, and
// #fields then says so. #fields is written here and nowhere else. For now pick remembers the id.
function pick(id) {
  state.picked = id;
  if (id === '') byId('fields').replaceChildren(make('p', 'hint', 'Nothing is picked.'));
}

// noMap says in #map why there is no map, and hides the fields. The stylesheet then gives the verdict the room.
function noMap(why) {
  byId('map').replaceChildren(make('p', 'hint', why));
  byId('fields').hidden = true;
  mainArea().dataset.map = 'none';
}

// ---- What the page shows: a view, a pack that gives none, or no pack

function showView(view) {
  state.view = view;
  if (state.pack === NAMED) state.named = view.pack;
  // A pack whose pack.yaml does not load has no name of its own: the bar then shows the name it was opened by.
  setText('pack-name', view.pack.name || (state.pack === NAMED ? '' : state.pack));
  setText('pack-version', view.pack.version);
  showFile(view.text, view.pack.dir, 'The pack has no graph file to show.');
  showVerdict(view.verdict);
  pick('');
  if (!view.verdict.contract.ok) {
    noMap('There is no map: the contract refuses this graph. The file and the refusal say why.');
    showPanel('file', 'file-toggle', true);
    return;
  }
  byId('fields').hidden = false;
  delete mainArea().dataset.map;
  // A fault in the drawing is the page's own, not the document's: #map says so, and the verdict and the file stay.
  try {
    drawMap(view);
  } catch (e) {
    byId('map').replaceChildren(make('p', 'problem', 'The map could not be drawn. ' + (e && e.message ? e.message : e)));
  }
}

// showError shows the text of an answer that is no view, in the verdict, as text. The list of packs stays in use.
function showError(text) {
  var named = state.pack && state.pack !== NAMED;
  state.view = null;
  setText('pack-name', named ? state.pack : '');
  setText('pack-version', '');
  showFile('', '', 'There is no file to show: this pack gives no view.');
  pick('');
  noMap('There is no map: this pack gives no view. The words under this say why.');
  say([said(named ? 'No view of ' + state.pack : 'No view', false, '', text)]);
}

function showNoPack() {
  state.view = null;
  setText('pack-name', '');
  setText('pack-version', '');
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
  byId('packs-toggle').addEventListener('click', function () { togglePanel('packs', 'packs-toggle'); });
  byId('file-toggle').addEventListener('click', function () { togglePanel('file', 'file-toggle'); });
  byId('realm').addEventListener('change', function (event) {
    state.realm = event.target.value;
    if (state.pack) load();
  });
  byId('mode').addEventListener('change', function (event) { chooseMode(event.target.value); });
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
  byId('mode').querySelector('input[value="' + savedMode() + '"]').checked = true;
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
  showPanel('packs', 'packs-toggle', !viewed || !byId('store-error').hidden);
}

document.addEventListener('DOMContentLoaded', start);
