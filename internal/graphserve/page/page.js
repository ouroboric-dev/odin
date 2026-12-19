// The graph editor's page: the frame and the map (spec §3.6). A plain script, read as it is served: no module, no
// build step, no dependency. Three scripts are loaded before it, which know nothing of the browser: layout.js
// (YggLayout: where each box and arrow of a view goes), pick.js (YggPick: what each box stands for, and its words)
// and watch.js (YggWatch: what the page shows of a run, and how often it asks for it). This file draws what they give.
//
// The areas of the page, by id:
//
//   the top bar   #packs-toggle opens and closes the list; #pack-name and #pack-version name the open pack, and
//                 #verdict-chip says its verdict in two words, out of the run mode (showChip); #realm is the realm
//                 preview; #mode sets light, dark or system; #motion-toggle lets the serpent turn, or keeps it
//                 still (see "The serpent's turn")
//   #realm-help   what the realm preview is for, in a row of its own under the top bar, so that the bar keeps its
//                 room for the name of the open pack: #realm-line, and #realm-empty when the picker holds no realm.
//                 It is the picker's description (aria-describedby)
//   #realm-notice what a picked realm changes, under that row: showNotice(view) fills it, and it is empty with no realm
//   #run-top      the top line of the open run, in the run mode only: the run's serpent (runSerpent) and the
//                 word of its state in #run-state, which lead the line, then #run-line and #run-stage, the outcome of a run that is done in #run-outcome, the
//                 sentence of its state in #run-why, what changed since the person last looked in #run-since, the notice of
//                 the lines of its ledger that do not parse in #run-ledger, the error of an answer that failed in
//                 #run-problem, the band of a run that waits at a gate in #run-waits (#waits-words, #gate-read,
//                 #waits-why, #waits-decides, #answer-approve and #approve-does, #answer-reject and #reject-does), what a
//                 screen reader says when the state changes in #run-said, and #run-leave,
//                 which leaves the run mode (see "The run mode" below)
//   #run-notice   what the page says of the pack the run pinned: changed, or gone or refused, which has no map
//   #packs        the list of the store's packs, one button for each in #pack-list, and in #runs the list of the
//                 project's runs, one button for each in #run-list
//   #map-tools    the map's row, always shown, in three groups: #legend-toggle (#legend-group); #zoom-out, #zoom-in,
//                 #zoom-fit, #level-toggle, #go-place and the scale in #zoom-scale (#zoom-group); and #file-toggle.
//                 With no map only File shows (stopMap). #level-toggle says the level it moves to and closes or opens
//                 every stage and frame (showLevelWord, showLevel). #go-place, in the run mode only, goes back to the
//                 node the run is at (see "The run's place")
//   #map          the map of the open pack: drawMap(view, pack) fills it, and it scrolls both ways
//   .edge         four cues over the edges of the map's area, one for each side, each hidden while no box of the map
//                 lies past its edge: how many do, and a press moves the map that way (see "The edges")
//   #legend       a panel over the map's top left corner, closed until a person opens it: showLegend(store) fills
//                 #legend-list with the entries YggPick.legend gives, each a sample drawn as the map draws it. While
//                 it is open the map has its room at the left (setLegend), and what is under it is out of view (mapView)
//   #fields       the fields of what is picked: pick(id) fills it with the rows YggPick.rows gives, and in the run mode
//                 the table of its runs
//   #unplaced     in the run mode, the table of the names the map has no place for, when there are some
//   #verdict      the two parts of the verdict, or the error of a pack that gives no view
//   #file         the side panel, with texts of which it shows one: #show-graph, #show-prompt and, in the run mode,
//                 #show-run choose
//     #graph-text   the text of the graph file: in #lines, one element for each line, <div class="line" data-line="3">,
//                   numbered from 1 as a node's line and end_line are; the pack's folder in #file-dir
//     #prompt-text  the text of the prompt opened last, in #prompt-lines, under its name in #prompt-path; a prompt
//                   the server refuses has the refusal in #prompt-note
//     #run-text     in the run mode, the gate that waits for a person and the run's tables (see "The tables of a run")
//
// The state is the one object `state` below. The page reads two documents and writes none: the store
// (ygg.graph-store/v1), once, and the view of the open pack (ygg.graph-view/v1), again every time a pack is opened or
// the realm preview changes, so a file changed on disk shows on the next load. It also reads the text of a prompt,
// when a person opens one from the fields. With a project it reads the list of its runs (ygg.run-list/v1), and in
// the run mode the view of the open run (ygg.run-view/v1), again and again while the run goes on.
//
// Four rules hold in this file, and page_test.go checks them:
//
//   - Text from a pack is never markup. Every name, value, refusal and line is written with textContent.
//   - What a pack names is never the id of an element, nor a part of a selector. Every element is looked up by one
//     text in quotes, and the map keeps its boxes in a Map, from the id of a node to its element.
//   - The page's policy refuses a style attribute and a handler attribute, and says nothing when it does. So what
//     shows is set with classes, with the hidden property and with attributes named in quotes, and what listens is
//     added with addEventListener.
//   - The key is in the address, so every path is relative: the script asks for 'api/store', 'api/view?…',
//     'api/prompt?…', 'api/runs' and 'api/run?…' only.

'use strict';

var state = {
  store: null,      // the store document, or null when the server could not list it
  hasNamed: false,  // the command named a pack by folder; the page opens it as @open
  named: null,      // that pack, { name, version, dir }, once a view of it came
  pack: '',         // what is open: '@open', a name of the store, or '' for nothing
  realm: '',        // the realm of the preview, or '' for none
  view: null,       // the view document on screen, or null
  index: new Map(), // what each id of the drawn view picks, { key, node, loop, frame }: see pick.js
  map: null,        // the map on screen, or null when #map holds words: see buildMap
  picked: '',       // the id of the node or reviewer that is picked on the map, or ''
  fit: false,      // Fit is on: the map stays fitted to its area, see "The scale"
  motion: true,    // Motion is on: the serpent turns when the run writes, see "The serpent's turn"
  closed: new Set(), // the ids of the stages and top-level frames of the view that are drawn closed: see "Two levels"
  turn: 0,          // counts the views asked for, so that an answer that comes late is dropped
  asked: 0,         // counts the prompts asked for, and the packs opened, for the same reason
  run: null,        // the open run in the run mode, or null: see "The run mode"
  runs: false,      // the server lists the project's runs
  listed: 0         // counts the lists of runs asked for, so that an answer that comes late is dropped
};

var NAMED = '@open';            // the name of the pack the command named by folder
var RUN = 'run/';               // state.pack in the run mode is this and the run's id: no name of a pack holds a slash
var MODE_KEY = 'ygg-graph-mode'; // where the mode a person chose is kept
var LEGEND_KEY = 'ygg-graph-legend'; // where the page keeps that the legend is open (absent when it is closed)
var FIT_KEY = 'ygg-graph-fit'; // where the page keeps that Fit is on (absent when it is off)
var MOTION_KEY = 'ygg-graph-motion'; // where the page keeps that Motion is off (absent when it is on)
var SEEN_KEY = 'ygg-graph-seen:'; // and the run's id: when the person last looked at that run, and its state then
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

// answer reads what the server said: { status, doc, error }. doc is the document of a 200, or with asText its text,
// which may be empty; error is the text of any other answer, or the page's own words when the server gave none. Each
// route the page asks (api/...) answers a 404 with a document; a 404 with none is the server's answer to a key it does
// not know, as when ygg graph was started again, with a new key, under the page that was open.
async function answer(asked, asText) {
  var res, doc = null;
  try {
    res = await asked;
  } catch (e) {
    return { status: 0, doc: null, error: 'The page could not reach ygg graph. Is the command still running?' };
  }
  try {
    doc = asText && res.status === 200 ? await res.text() : await res.json();
  } catch (e) {
    doc = null;
  }
  if (res.status === 200 && (asText ? doc !== null : doc)) return { status: 200, doc: doc, error: '' };
  var text = doc && typeof doc.error === 'string' ? doc.error : 'ygg graph answered ' + res.status + ' and no document.';
  if (res.status === 404 && !(doc && typeof doc.error === 'string')) {
    text = 'ygg graph answered 404 and no document: the address of this page holds a key the server does not know, as when ' +
      'ygg graph was started again. Open the new address the command printed.';
  }
  return { status: res.status, doc: null, error: text };
}

function askStore() { return answer(fetch('api/store', NO_STORE)); }

// askView asks for the view of a pack, by a name of the store or as @open, with the realm of the preview if any. In
// the run mode it asks for the map of the pack the run pinned, which has no realm preview.
function askView(pack, realm) {
  var run = pack.indexOf(RUN) === 0;
  var query = new URLSearchParams(run ? { run: pack.slice(RUN.length) } : { pack: pack });
  if (realm && !run) query.set('realm', realm);
  return answer(fetch('api/view?' + query, NO_STORE));
}

// nameOf is the name the page shows for what it opened (state.pack, or the pack of a map): a pack's name; in the run
// mode the name of the pack the run pinned, or the run's id while there is no view of the run. The page's own name of
// a run, RUN and its id, is never shown.
function nameOf(pack) {
  if (pack.indexOf(RUN) !== 0) return pack;
  var run = state.run;
  return run && run.view && run.view.pack.name ? run.view.pack.name : 'the run ' + pack.slice(RUN.length);
}

// askRuns asks for the list of the project's runs, and askRun for the view of one run.
function askRuns() { return answer(fetch('api/runs', NO_STORE)); }

function askRun(id) { return answer(fetch('api/run?' + new URLSearchParams({ id: id }), NO_STORE)); }

// askPrompt asks for the text of the prompt a row of the fields opens: opens is { node } or { node, realm }, as
// YggPick.rows gives it, and pack is what askView takes.
function askPrompt(pack, opens) {
  var query = new URLSearchParams({ pack: pack, node: opens.node });
  if (opens.realm) query.set('realm', opens.realm);
  return answer(fetch('api/prompt?' + query, NO_STORE), true);
}

// ---- The two panels

// showPanel opens or closes a panel, and its toggle says which.
function showPanel(panel, toggle, open) {
  panel.hidden = !open;
  toggle.setAttribute('aria-pressed', open ? 'true' : 'false');
  fitAgain(); // a panel that opens or closes changes the room of the map
}

function togglePanel(panel, toggle) { showPanel(panel, toggle, panel.hidden); }

// ---- The legend (spec §3.6): a panel over a corner of the map, with a toggle of its own

// savedLegend says whether the page kept the legend open. It starts closed.
function savedLegend() {
  try {
    return localStorage.getItem(LEGEND_KEY) === 'open';
  } catch (e) {
    return false; // the browser keeps nothing: the legend starts closed
  }
}

// mapView is the part of the map's area a person sees, on the screen: { left, top, right, bottom }. The open legend
// lies over the area's left side and may be as high as the area, so all of the area to the left of the legend's right
// edge counts as out of view, whatever the legend's height. What asks whether a box is seen, how far to scroll to
// one, and how much room the map has, asks this and does not measure #map.
function mapView() {
  var area = byId('map'), b = area.getBoundingClientRect(), legend = byId('legend');
  var covered = legend.hidden ? b.left : legend.getBoundingClientRect().right; // 0 for a legend the stylesheet hides
  return { left: Math.max(b.left, covered), top: b.top, right: b.left + area.clientWidth, bottom: b.top + area.clientHeight };
}

// setLegend opens or closes the legend, and its toggle says which. With keep, the page keeps the choice as it keeps
// the mode.
//
// The page says on <main> that the legend is open, and page.css then gives the map the legend's room at its left:
// the map at its start is clear of the legend, and it scrolls under it. So a legend that opens moves the map aside by
// that room. One that closes gives the room back, and the map is scrolled back by as much, as far as it goes, so
// that what a person looks at stays where it is.
function setLegend(open, keep) {
  var area = byId('map'), left = area.scrollLeft, was = mapView().left;
  byId('legend').hidden = !open;
  byId('legend-toggle').setAttribute('aria-expanded', open ? 'true' : 'false');
  if (open) mainArea().dataset.legend = 'open';
  else delete mainArea().dataset.legend;
  if (!open) area.scrollLeft = left - (was - mapView().left);
  fitAgain(); // the legend takes the room it has at the left of the map, or gives it back
  if (!keep) return;
  try {
    if (open) localStorage.setItem(LEGEND_KEY, 'open');
    else localStorage.removeItem(LEGEND_KEY);
  } catch (e) {
    // the browser keeps nothing: the choice lasts until the page is loaded again
  }
}

// chooseText shows one of the side panel's texts, by the id of its element: #graph-text, the graph file; #prompt-text,
// the prompt opened last; or #run-text, the run's text in the run mode (see "The tables of a run"). The buttons say
// which.
function chooseText(text) {
  byId('graph-text').hidden = text !== 'graph-text';
  byId('prompt-text').hidden = text !== 'prompt-text';
  byId('run-text').hidden = text !== 'run-text';
  byId('show-graph').setAttribute('aria-pressed', text === 'graph-text' ? 'true' : 'false');
  byId('show-prompt').setAttribute('aria-pressed', text === 'prompt-text' ? 'true' : 'false');
  byId('show-run').setAttribute('aria-pressed', text === 'run-text' ? 'true' : 'false');
}

// openFile opens the side panel on the graph file.
function openFile() {
  chooseText('graph-text');
  showPanel(byId('file'), byId('file-toggle'), true);
}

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
  var words = YggPick.realmWords(state.store);
  // A picker with no realm says why instead of what it is for, in the same place: the row under the top bar.
  byId('realm-line').textContent = words.empty ? '' : words.line;
  byId('realm-empty').textContent = words.empty;
}

// showNotice writes #realm-notice for the realm of the view: the realm, what it changes, and for each loop that takes
// its checks from the leaf's realm a button that picks the loop, with the number and the names of the checks. The area
// stays on the page, so a screen reader hears a change; with no realm it is empty and has no height. The words are
// YggPick.realmNotice's.
function showNotice(view) {
  var area = byId('realm-notice'), notice = YggPick.realmNotice(view, state.store);
  if (!notice) {
    area.replaceChildren();
    return;
  }
  var parts = [make('p', '', notice.words)];
  if (notice.loops.length > 0) {
    var list = make('ul');
    notice.loops.forEach(function (loop) {
      var button = make('button', 'id', loop.id), item = make('li');
      button.type = 'button';
      button.setAttribute('aria-label', loop.says);
      button.addEventListener('click', function () { pickFrom(loop.id); });
      item.append(button, make('span', 'caption', loop.words));
      list.append(item);
    });
    parts.push(list);
  }
  area.replaceChildren.apply(area, parts);
}

// ---- The side panel's two texts: the graph file and a prompt

// fileLines splits a text at its line breaks, LF or CRLF. A break at the end of the text starts no line.
function fileLines(text) {
  if (text === '') return [];
  var lines = text.split('\n');
  if (lines[lines.length - 1] === '') lines.pop();
  return lines.map(function (line) { return line.endsWith('\r') ? line.slice(0, -1) : line; });
}

// lineList gives the lines of a text, one element for each, with its number.
function lineList(text) {
  var all = document.createDocumentFragment();
  fileLines(text).forEach(function (source, i) {
    var line = make('div', 'line');
    line.dataset.line = String(i + 1);
    line.append(make('span', 'no', String(i + 1)), make('span', 'src', source));
    all.append(line);
  });
  return all;
}

// showFile writes the text of the graph file, one element for each line, and the folder it is in. With no text it
// says why there is none.
function showFile(text, dir, why) {
  byId('lines').replaceChildren(lineList(text));
  byId('file-dir').textContent = dir;
  note(byId('file-note'), text === '' ? why : '');
}

// showPrompt writes the prompt opened last: its name on its button and over its text, and its lines. For a prompt
// the server refuses it writes the refusal in place of the lines, as text.
function showPrompt(label, got) {
  var button = byId('show-prompt'), place = byId('prompt-note'), refused = got.status !== 200;
  button.textContent = label;
  button.hidden = false;
  byId('prompt-path').textContent = label;
  byId('prompt-lines').replaceChildren(lineList(refused ? '' : got.doc));
  place.className = refused ? 'problem' : 'hint';
  note(place, refused ? 'The prompt could not be opened. ' + got.error : got.doc === '' ? 'The prompt file is empty.' : '');
}

// forgetPrompt forgets the prompt opened last, and drops the answer to one that is still asked for: the side panel
// has the graph file alone again.
function forgetPrompt() {
  state.asked++;
  byId('show-prompt').hidden = true;
  byId('prompt-path').textContent = '';
  byId('prompt-lines').replaceChildren();
  note(byId('prompt-note'), '');
  chooseText('graph-text');
}

// openPrompt asks for the prompt a row of the fields opens and shows the answer in the side panel, which it opens:
// the text, or the server's refusal. An answer that comes after a later prompt was asked for, or after a pack was
// opened, is dropped. While another pack is loading the fields are still of the pack that is being left, and they
// open no prompt: to open a pack forgets the prompt, and the view that arrives would not forget this one.
async function openPrompt(row) {
  if (!state.map || state.map.pack !== state.pack) return;
  var asked = ++state.asked;
  var got = state.run ? { status: 404, doc: null, error: RUN_NO_PROMPT } : await askPrompt(state.pack, row.opens);
  if (asked !== state.asked) return;
  showPrompt(row.label, got);
  chooseText('prompt-text');
  showPanel(byId('file'), byId('file-toggle'), true);
}

// ---- The verdict (spec §3.4)

var PROJECT_MAY_REFUSE = 'A project may still refuse this graph. A run also checks what only a project or a run ' +
  'has: its repos and leaves, the graph pin, the design input, acceptance, needs, the budget, the sandbox, the ' +
  'local model and the agent of each role.';

// said is one thing the verdict says: a sign, a name and a word, and under one that is not ok the words that say
// why, as YggPick.refusal reads them: the paths of the pack written from its folder, a node of the pack as a button
// that picks it, and under them how to fix it when the page knows. The sign and the word say the same, so the sign is
// not read out.
function said(name, ok, word, why) {
  var box = make('div', 'part');
  var head = make('p', 'part-line');
  var sign = make('span', 'sign', ok ? '✓' : '✗');
  sign.setAttribute('aria-hidden', 'true');
  box.dataset.state = ok ? 'ok' : 'refused';
  head.append(sign, make('span', 'part-name', name), make('span', 'state', word));
  box.append(head);
  if (ok) return box;
  var view = state.view, read = YggPick.refusal(why, view ? view.pack.dir : '', Array.from(state.index.keys()));
  var words = make('p', 'refusal');
  read.parts.forEach(function (p) {
    if (!p.node) {
      words.append(p.text);
      return;
    }
    var button = make('button', 'value', p.node);
    button.type = 'button';
    button.setAttribute('aria-label', 'Pick the node ' + p.node + ' on the map');
    button.addEventListener('click', function () { pickFrom(p.node); });
    words.append(button);
  });
  box.append(words);
  if (read.fix) box.append(make('p', 'fix', 'To fix it: ' + read.fix));
  return box;
}

// showChip writes the verdict of the open pack in the bar, next to its name, in two words and a sign: accepted, or
// which part refused. It goes to the verdict. A run's pack has none: the run checked it when it started.
function showChip(verdict) {
  var chip = byId('verdict-chip');
  chip.hidden = !verdict || !!state.run;
  if (chip.hidden) return;
  var ok = verdict.contract.ok && !!verdict.machine && verdict.machine.ok;
  var words = ok ? 'Accepted' : !verdict.contract.ok ? 'Refused by the contract' : 'Refused on this machine';
  chip.dataset.state = ok ? 'ok' : 'refused';
  byId('chip-sign').textContent = ok ? '✓' : '✗';
  byId('chip-words').textContent = words;
  chip.setAttribute('aria-label', 'Verdict: ' + words.toLowerCase() + '. Go to the verdict');
}

// goToVerdict is #verdict-chip: the verdict takes the focus, and comes into view.
function goToVerdict() {
  var area = byId('verdict');
  if (!area.firstChild) return;
  area.focus({ preventScroll: true });
  area.scrollIntoView({ block: 'nearest' });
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
  if (parts.length === 0) showChip(null);
  area.replaceChildren.apply(area, parts);
  if (parts.length > 0) area.tabIndex = 0;
  else area.removeAttribute('tabindex');
}

// The map of a run's pack has the contract part of the verdict only: the run checked its machine when it started.
var RUN_MACHINE = 'This machine: not checked again, since the run checked it when it started.';
var RUN_NO_PROMPT = 'The page does not open the prompts of a run\'s pack. They are in the pack\'s folder.';

function showVerdict(verdict) {
  var machine = verdict.realm ? 'This machine, with the realm ' + verdict.realm : 'This machine';
  say([
    part('Contract', verdict.contract),
    verdict.machine ? part(machine, verdict.machine)
      : make('p', 'skipped', state.run ? RUN_MACHINE : 'This machine: not checked, because the contract refuses the graph.'),
    make('p', 'aside', PROJECT_MAY_REFUSE)
  ]);
  showChip(verdict);
}

// ---- The map (spec §3.6, design §5.2). page.css says, at the top of the map's part, what each kind looks like.
//
// drawMap draws what YggLayout.layout(view) gives, as one <svg> in #map:
//
//   <svg class="map-svg" role="group">  a copy of the one page.html holds in #map-start. The viewBox is the layout's
//                                       size with the labels and the marks of the open stages around it; the width
//                                       and the height are that size times the scale, so a zoom changes two attributes
//     <defs>                            the heads of the arrows, which each arrow names with marker-end: the
//                                       triangle, and the serpent's head of a loop's return
//     <g class="stages">                the mark of each open stage, under everything: see drawMark
//     <g class="arrows">                a <polyline> for each arrow, under the boxes
//     <g>                               a <g class="node …"> for each box, in the view's order, which is so the order
//                                       of the Tab key: a button with a name, a <title>, a shape and its words
//     <g class="labels">                the words of each arrow, on a ground, over everything
//
// The tree is built off the page and put in at once. Then fitMap measures the words, which only a drawn text has a
// length for: it cuts what is too long for its room, and puts each label where it sits on no box and no other label.

var FRAMES = ['foreach', 'fanout', 'loop'];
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
var STACK = 4;       // how far the box behind a closed frame shows, under it and at its right
var SIGN = 12;       // the square with the plus or the minus of a frame that opens or closes
var SIGN_GAP = 6;    // from that square to the frame's id
var CLOSER = 24;     // the square that takes the press of the button that closes a frame: the caption's height
var STAGE_PAD = 12;  // from the boxes of an open stage to its mark, at each side: the boxes of two stages are 32 apart
var STAGE_HEAD = 32; // the mark's caption, a CLOSER high, above the map's top, which is the top of the arrows' lanes,
                     // and 8 clear of it, where the words of an arrow in the top lane reach
var STAGE_FOOT = 20; // from the boxes of an open stage down to its mark: room for a gate's id under the row
var STAGE_FOOT_RUN = 36; // the same in the run mode: room for a gate's id and its mark under it
var MAP_PAD = 16;    // the padding of #map (page.css)
var FOCUS_ROOM = 8;  // around a box that is scrolled into view: its outline is 4 off it and 2 wide (page.css)
var DRAG_FROM = 4;   // px a press must move to be a drag of the map and not a click
var EDGE_STEP = 0.75; // of what is seen: how far a press on a cue at an edge moves the map, so a part of what was seen stays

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
//
// pick.js says it, with no browser: YggPick.index(view) gives what each id picks, { key, node, loop }, a reviewer
// under its session key; YggPick.about gives the words of a box; YggPick.checksOf gives the checks of a loop. The
// layout names every box by the id the index has it under, so the page makes no key of its own.

// realms are the realms of the store, for the checks of a loop with the realm of its leaf.
function realms() { return (state.store && state.store.realms) || []; }

// ---- The boxes

// control gives a <g> that is a button of the map, with its name for a screen reader and for the pointer.
function control(className, says) {
  var group = draw('g', className), title = draw('title');
  title.textContent = says;
  group.setAttribute('tabindex', '0');
  group.setAttribute('role', 'button');
  group.setAttribute('aria-label', says);
  group.append(title);
  return group;
}

// onPress makes a click, Enter and Space on a button of the map do one thing.
function onPress(group, act) {
  group.addEventListener('click', function (event) {
    event.stopPropagation(); // a click that reaches #map is a click on the ground, which picks nothing
    act();
  });
  group.addEventListener('keydown', function (event) {
    if (event.key !== 'Enter' && event.key !== ' ') return;
    event.preventDefault();
    act();
  });
}

// drawNode draws one box as a button of the map: a click, Enter or Space picks what it stands for, by the box's id,
// and opens a frame that is closed.
function drawNode(map, box, what) {
  var group = control('node ' + what.look, what.says);
  if (box.closed) drawClosed(map, group, box, what);
  else if (box.kind === 'gate') drawGate(map, group, box, what);
  else if (FRAMES.includes(box.kind)) drawFrame(map, group, box, what);
  else drawPlain(map, group, box, what);
  if (map.run && FRAMES.includes(box.kind) && !box.closed) frameMark(map, group, box, what);
  onPress(group, function () { press(box); });
  return group;
}

// rect gives a <rect> of a box, with round corners.
function rect(className, box, corner) {
  var el = draw('rect', className);
  setBox(el, box);
  el.setAttribute('rx', corner);
  return el;
}

// drawPlain draws a box of 176 by 48: its ground, its edge, and two lines of words. In the run mode the second line
// is the box's mark, in the place of its note.
function drawPlain(map, group, box, what) {
  var room = box.w - 2 * INSET;
  var first = line(map, 'text', what.word ? 'word' : 'name', what.word || what.name, room);
  group.append(rect('ground', box, 4), rect('shape', box, 4), at(first, box.x + INSET, box.y + 20));
  if (map.run) {
    markSlot(map, group, box.id, box.x + INSET, box.y + 37, room, group);
    return;
  }
  var second = line(map, 'text', 'note', what.note || '', room);
  group.append(at(second, box.x + INSET, box.y + 37));
}

// drawGate draws a gate as a diamond, and its id as a label that placeLabels puts under it. In the run mode its mark
// is a second label, which placeLabels puts after the id, where it finds room.
function drawGate(map, group, box, what) {
  var diamond = draw('polygon', 'shape'), ground = draw('rect', 'ground');
  var cx = box.x + box.w / 2, cy = box.y + box.h / 2;
  diamond.setAttribute('points', [cx, box.y, box.x + box.w, cy, cx, box.y + box.h, box.x, cy].join(' '));
  var name = line(map, 'text', 'name', what.name, 176);
  group.append(diamond, ground, name.el);
  var label = { ground: ground, line: name, arrow: null, pad: GATE_PAD, narrow: CORRIDOR - 2 * GATE_PAD,
    spots: function (w) { return gateSpots(box, w); } };
  map.labels.push(label);
  if (map.run) gateMark(map, group, box, label);
}

// drawFrame draws a loop, a foreach or a fanout: its edge, and its id and kind in the caption over its padding. All
// of its area is the frame's to click, where no box of its own lies over it. A frame that closes (what.closes) leaves
// room at the start of its caption for the button that closes it, which drawCloser draws. It gives the line of the
// kind, after which the caption of an open stage has its mark in the run mode.
function drawFrame(map, group, box, what) {
  var caption = draw('text'), start = what.closes ? SIGN + SIGN_GAP : 0, room = box.w - 2 * FRAME_PAD - start;
  var name = line(map, 'tspan', 'name', what.name, room);
  var note = line(map, 'tspan', 'note', what.note, room, name);
  note.el.setAttribute('dx', '8');
  caption.setAttribute('x', box.x + FRAME_PAD + start);
  caption.setAttribute('y', box.y + 17);
  caption.append(name.el, note.el);
  group.append(rect('shape', box, 6), caption);
  return note;
}

// stacked draws a box as two, one behind the other and a little down and to the right: the look of a closed frame,
// which says that there is more inside. Both lie in r. The legend draws its sample with it too.
function stacked(group, r, corner) {
  var back = { x: r.x + STACK, y: r.y + STACK, w: r.w - STACK, h: r.h - STACK };
  var front = { x: r.x, y: r.y, w: r.w - STACK, h: r.h - STACK };
  group.append(rect('ground', back, corner), rect('shape back', back, corner), rect('ground', front, corner), rect('shape', front, corner));
}

// foldSign draws the sign of a frame that opens or closes, its top left corner at x, y: a small square with a plus
// when a press opens the frame, and with a minus when it closes it.
function foldSign(group, x, y, plus) {
  var edge = rect('fold', { x: x, y: y, w: SIGN, h: SIGN }, 2), bar = draw('path', 'fold'), mid = SIGN / 2;
  var across = 'M' + (x + 3) + ',' + (y + mid) + ' H' + (x + SIGN - 3);
  bar.setAttribute('d', plus ? across + ' M' + (x + mid) + ',' + (y + 3) + ' V' + (y + SIGN - 3) : across);
  group.append(edge, bar);
}

// drawClosed draws a closed frame, a box of 176 by 64: two boxes, one behind the other, the sign that a press opens
// it, its id, and under it its kind and what it holds. As a button it says that it is not open. In the run mode the
// mark of what it holds has two lines: the third line, in the place of the words of what it holds, has the glyph, the
// state, the rejections and the mark's other words; the second, after the kind, its time and its wait (ruling 11).
function drawClosed(map, group, box, what) {
  var room = box.w - STACK - 2 * INSET;
  var name = line(map, 'text', 'name', what.name, room - SIGN - SIGN_GAP);
  var note = line(map, 'text', 'note', what.note, room);
  group.setAttribute('aria-expanded', 'false');
  stacked(group, box, 6);
  foldSign(group, box.x + INSET, box.y + 9, true);
  group.append(at(name, box.x + INSET + SIGN + SIGN_GAP, box.y + 20), at(note, box.x + INSET, box.y + 37));
  if (map.run) {
    var slot = markSlot(map, group, box.id, box.x + INSET, box.y + 53, room, group);
    slot.second = line(map, 'text', 'mark-words', '', room, note);
    slot.secondAt = { x: box.x + INSET, y: box.y + 37 };
    slot.group.append(slot.second.el);
    return;
  }
  var holds = line(map, 'text', 'note', what.holds, room);
  group.append(at(holds, box.x + INSET, box.y + 53));
}

// closerBox is the square that takes the press of the button that closes a frame: at the start of the caption.
function closerBox(box) {
  return { x: box.x + FRAME_PAD - (CLOSER - SIGN) / 2, y: box.y, w: CLOSER, h: CLOSER };
}

// drawCloser draws the button that closes an open frame of the top level, on its caption: the sign with a minus, in
// the square that takes its press. It is a button of the map as a box is, with a name from pick.js, and it says that
// what it closes is open. It comes after its frame in the drawing, so in the order of the Tab key too: the frame, the
// button that closes it, then what the frame holds.
function drawCloser(box, what) {
  var group = control('closer', what.closes), hit = draw('rect', 'hit');
  setBox(hit, closerBox(box));
  group.setAttribute('aria-expanded', 'true');
  group.append(hit);
  foldSign(group, box.x + FRAME_PAD, box.y + (CLOSER - SIGN) / 2, false);
  onPress(group, function () { closeFold(box.id); });
  return group;
}

// ---- The mark of an open stage
//
// An open stage is marked as one group by a column around its boxes: STAGE_PAD wider than the stage's rectangle at
// each side, from STAGE_HEAD above the map's top down to STAGE_FOOT under the stage's boxes (STAGE_FOOT_RUN in the run
// mode, where a gate has its mark under its id). The layout keeps the
// columns of two stages apart, and the boxes of no other stage or of none in them, so the mark needs no box to move.
// Its caption is above the map's top, where the arrows' lanes are not, so no arrow runs through it, the stage's own
// way back neither. Arrows that pass over the stage cross the column's sides. The caption is a frame's: the button
// that closes the stage (drawCloser, with the stage's id), the stage's name and the word stage. The edge is the
// stage's own look, dash-dot (page.css), so it is told from a loop's frame and a dashed one by its line as well as by
// its words. The mark is no button and takes no click: the button that closes it says its name.

// markOf is the rectangle of the mark of an open stage of the layout. In the run mode (run) it reaches lower, so that a
// gate's mark has room under its id inside the stage: no box moves for it.
function markOf(stage, run) {
  return { x: stage.x - STAGE_PAD, y: -STAGE_HEAD, w: stage.w + 2 * STAGE_PAD, h: stage.y + stage.h + (run ? STAGE_FOOT_RUN : STAGE_FOOT) + STAGE_HEAD };
}

// drawMark draws the mark of an open stage: its edge, and its caption after the room of the button that closes it.
// mark is the mark's rectangle with the stage's id. In the run mode the caption ends with the stage's run mark, after
// its name and the word stage, in the room they leave; button, the button that closes the stage, then says it too.
function drawMark(map, mark, what, button) {
  var group = draw('g', 'mark ' + what.look);
  var note = drawFrame(map, group, mark, what), start = what.closes ? SIGN + SIGN_GAP : 0;
  if (map.run) markSlot(map, group, mark.id, mark.x + FRAME_PAD + start, mark.y + 17, mark.w - 2 * FRAME_PAD - start, button).line.after = note;
  return group;
}

// ---- The arrows

// arrowHead gives the heads the arrows end in: the triangle of every arrow, and the serpent's head of a loop's return
// (DESIGN.md, The Serpent Rule). An arrow names its head with marker-end (headOf): the page's checks refuse a <use>
// with an address.
function arrowHead() {
  var defs = draw('defs'), triangle = headMarker(HEAD, TRIANGLE), serpent = headMarker(SERPENT_HEAD, SERPENT.head);
  triangle.setAttribute('id', 'arrow-head');
  serpent.setAttribute('id', 'serpent-head');
  defs.append(triangle, serpent);
  return defs;
}

// The heads of the arrows, pointing right, their tip at the right edge of a box w wide and 8 high. The triangle is
// HEAD square. The serpent's head is drawn new for the page, in the manner of the logo's serpent: a neck as thick as
// the line, a jaw wider than the triangle, and a snout that narrows to the tip, so that it still reads as an arrow.
var TRIANGLE = 'M0,0.5 L8,4 L0,7.5 Z';
var SERPENT_HEAD = 10; // its length: the triangle's 8 and the neck

// headMarker makes the <marker> of a head, its length w and its path d. Its id is the caller's to give.
function headMarker(w, d) {
  var marker = draw('marker'), head = draw('path', 'head');
  marker.setAttribute('viewBox', '0 0 ' + w + ' 8');
  marker.setAttribute('refX', String(w));
  marker.setAttribute('refY', '4');
  marker.setAttribute('markerWidth', String(w));
  marker.setAttribute('markerHeight', String(HEAD));
  marker.setAttribute('markerUnits', 'userSpaceOnUse');
  marker.setAttribute('orient', 'auto');
  head.setAttribute('d', d);
  marker.append(head);
  return marker;
}

// headOf is the address of the head an arrow of a look ends in: a loop's return ends in the serpent's head.
function headOf(look) {
  return look === 'line return' ? 'url(#serpent-head)' : 'url(#arrow-head)';
}

// lineOf draws the line of a look of an arrow, "line", "line back" or "line implied": a <polyline> with the classes
// page.css draws that look with, arrow, arrow back or arrow implied. The map's arrows and the legend's samples are
// both drawn with it.
function lineOf(look) {
  return draw('polyline', look.replace('line', 'arrow'));
}

// drawArrow draws an arrow through its points, with the look and the words pick.js gives it: a way back is dashed,
// an implied one dotted, and a loop's return ends in a serpent's head. The page decides none of it, so the test of
// the legend holds what the map draws. The words go
// on a ground of their own, in the layer over the boxes, where placeLabels puts them.
function drawArrow(map, arrow, arrows, labels) {
  var look = YggPick.arrowLook(arrow), path = lineOf(look);
  var label = draw('g'), ground = draw('rect', 'ground');
  var words = line(map, 'text', 'note', YggPick.arrowWords(arrow, state.index), Infinity);
  path.setAttribute('points', arrow.points.map(function (p) { return p.x + ',' + p.y; }).join(' '));
  path.setAttribute('marker-end', headOf(look));
  arrows.append(path);
  label.append(ground, words.el);
  labels.append(label);
  map.labels.push({ ground: ground, line: words, arrow: arrow, pad: LABEL_PAD, narrow: 0,
    spots: function (w) { return arrowSpots(arrow, w); } });
}

// ---- The marks of a run (watch spec §3.10)
//
// In the run mode each box of the map shows the state of the run there as a mark: a glyph and the words of
// YggWatch.markText, the word of the state, the rejections, its time, a stage's wait and what it says besides ("done ·
// sent back 1× · 6m"). Where the room is short the wait goes first, then the time, then the other words are cut: the
// state and the rejections stay (ruling 11), and the button's name and the top line keep the whole. The state
// is never told by colour alone: the glyph has a shape of its own and the word says it (page.css gives each state its
// colour). watch.js works every mark out (YggWatch.marks); the page draws them where the layout left room, and moves no
// box: a plain box has its mark as its second line, in the place of its note; a closed frame and a closed stage as
// their third, in the place of what they hold, with the time and the wait on the second, after the kind; an open frame
// in the padding under what it holds; an open stage in its caption, after its name; a gate as a second label, which
// placeLabels puts under the gate's id, inside the open stage that holds it. The name of a box's button, and of the
// button that closes an open stage, says its mark too.
//
// A place of a mark is { id, group, badge, glyph, line, x, y, room, button, says, taken, second, secondAt, label,
// level }: the <g class="run-mark state-…">, the badge and the glyph in it (12 square, its bottom on the baseline
// of the words), the line of its words, the start and the baseline of the glyph (x, y), for a gate's label the room it
// was given, for an open frame what a label may not sit on, for a closed box the line of its time and where it starts,
// and for a gate's label that it is one and what it left out of the words when it was placed (YggWatch.markText's
// drop). The page asks YggWatch.marks for the
// marks of the map's layout as it is drawn, with the folds that are closed, and the task picked (state.run.task, the
// slug of a task, or '' for the task that is doing): when the map is built, once a second from tick to count the
// times that run, and after each answer of the run (showMarks). A mark whose words outgrow the room of its label has
// the labels placed again after an answer (refit); between two answers its words are cut to the room it has.

var GLYPH = 12;      // the square of a glyph
var GLYPH_GAP = 4;   // from a glyph to its words
var MARK_SLACK = 8;  // what a gate's mark keeps for its words to grow, a time that counts on, before its next answer

// The glyph of each state, in a square of 12: an open circle, a solid triangle, a tick, a cross, two bars, an
// hourglass (on a badge of the colour of approval points), two arrows, a broken line.
var GLYPHS = {
  todo: 'M6,2 A4,4 0 1,1 5.99,2 Z',
  running: 'M3.5,2 L10,6 L3.5,10 Z',
  done: 'M2.5,6.5 L5,9 L9.5,3',
  failed: 'M3,3 L9,9 M9,3 L3,9',
  paused: 'M4,2.5 V9.5 M8,2.5 V9.5',
  waiting: 'M3,2 H9 L3,10 H9 Z',
  skipped: 'M2,3 L5,6 L2,9 M6.5,3 L9.5,6 L6.5,9',
  interrupted: 'M7.5,1.5 L4,6 H8 L4.5,10.5'
};

// The serpent (DESIGN.md, The Serpent Rule): Jormungandr, who bites his own tail, is the loop. He is drawn new for the
// page, in the manner of the logo's serpent and never cut from it: a thick ring, filled and never stroked, with a
// blunt head at the top that chases a tail thinning to a point, clockwise. He is open, with a gap of about a sixth of
// the ring from head to tail, until the run or the loop is done, and closed, the head biting the tail, when it is:
// the shape tells done from every other state without colour. Both are in a square of 20 (SERPENT_BOX). The run's
// top line leads with one of 20 (runSerpent); a loop's mark on the map is one of SERPENT_MARK in place of
// the glyph of its state, in that state's colour. head is the serpent's head a loop's return ends in (headMarker).
// The three are drawn in docs/serpent, and go run ./internal/graphserve/serpentart writes these lines from them
// (docs/serpent/serpent.md); a test holds them to the drawings.
var SERPENT = {
  open: 'M17.3,8.7 L17.6,9.7 L17.7,10.8 L17.6,11.8 L17.4,12.9 L17.1,13.9 L16.6,14.9 L15.9,15.8 L15.1,16.7 L14.2,17.4 L13.2,18 L12.1,18.4 L10.9,18.7 L9.7,18.9 L8.5,18.8 L7.3,18.6 L6.1,18.3 L5,17.7 L4,17 L3.1,16.1 L2.3,15.1 L1.7,14 L1.3,12.8 L0.9,11.6 L0.8,10.4 L0.8,9.1 L1,7.9 L1.4,6.7 L1.9,5.6 L2.6,4.5 L3.4,3.5 L4.4,2.7 L5.4,2 L6.6,1.5 L7.9,4.8 L7.2,5.1 L6.6,5.6 L6,6.1 L5.5,6.7 L5.1,7.3 L4.8,8 L4.5,8.7 L4.4,9.5 L4.4,10.2 L4.5,11 L4.7,11.7 L5,12.4 L5.3,13.1 L5.8,13.7 L6.3,14.2 L7,14.7 L7.6,15.1 L8.3,15.5 L9,15.8 L9.8,15.9 L10.6,16 L11.5,15.9 L12.3,15.8 L13.1,15.5 L13.9,15.1 L14.6,14.6 L15.3,14 L15.9,13.3 L16.4,12.5 L16.8,11.6 L17,10.7 L17.2,9.7 L17.3,8.7 Z M6.6,1.5 L8.4,0.2 L11.3,0.1 L12.8,2.2 L12.2,3.9 L10.7,4.8 L9.1,4.8 L7.9,4.8 Z',
  closed: 'M11.8,2.8 L12.8,3 L13.8,3.3 L14.8,3.8 L15.7,4.4 L16.5,5.2 L17.2,6.1 L17.8,7.1 L18.2,8.1 L18.5,9.3 L18.6,10.5 L18.5,11.6 L18.3,12.8 L17.9,14 L17.4,15.1 L16.7,16.1 L15.8,17.1 L14.8,17.8 L13.7,18.4 L12.5,18.9 L11.3,19.1 L10,19.2 L8.7,19.1 L7.5,18.9 L6.3,18.4 L5.2,17.8 L4.2,17.1 L3.2,16.2 L2.4,15.2 L1.8,14.2 L1.3,13 L1,11.8 L0.8,10.5 L0.8,9.2 L1,8 L1.4,6.8 L1.9,5.6 L2.6,4.5 L3.4,3.6 L4.4,2.7 L5.4,2 L6.6,1.5 L7.9,4.8 L7.2,5.1 L6.6,5.6 L6,6.1 L5.5,6.7 L5.1,7.3 L4.8,8 L4.5,8.8 L4.4,9.5 L4.4,10.3 L4.5,11.1 L4.7,11.8 L5,12.5 L5.4,13.2 L5.9,13.8 L6.4,14.3 L7.1,14.8 L7.8,15.1 L8.5,15.4 L9.2,15.5 L10,15.6 L10.8,15.5 L11.5,15.4 L12.3,15.1 L12.9,14.8 L13.6,14.3 L14.2,13.9 L14.8,13.3 L15.3,12.7 L15.7,11.9 L16,11.2 L16.2,10.3 L16.3,9.5 L16.2,8.6 L16.1,7.7 L15.8,6.8 L15.4,6 L14.9,5.2 L14.2,4.5 L13.5,3.9 L12.7,3.3 L11.8,2.8 Z M6.6,1.5 L8.4,0.2 L11.3,0.1 L12.8,2.2 L12.2,3.9 L10.7,4.8 L9.1,4.8 L7.9,4.8 Z',
  head: 'M0,3.1 L2,0.3 L5,0.9 L10,3.7 L10,4.3 L5,7.1 L2,7.7 L0,4.9 Z'
};
var SERPENT_BOX = 20;
var SERPENT_MARK = 14; // the room of a mark: an open frame's is the 16 of its padding, and its edge is the last of it

// serpentOf is the shape of the serpent of a state: closed when it is done, else open. A run that failed stays open,
// since ygg resume can still go on with it.
function serpentOf(s) {
  return s === 'done' ? SERPENT.closed : SERPENT.open;
}

// isLoop says whether the id of a mark is a loop's, whose mark is the serpent: not one of the boxes inside it.
function isLoop(id) {
  var found = state.index.get(id);
  return !!found && found.node.id === id && found.node.kind === 'loop';
}

// runMarks are the marks of a layout of the open run's map at now, or null with no view of the run.
function runMarks(plan, now) {
  if (!state.run || !state.run.view) return null;
  return YggWatch.marks(state.run.view, plan, state.run.task, now, state.run.plan);
}

// glyphOf draws the badge and the glyph of a mark into group, the square's top left corner at x, y.
function glyphOf(group, x, y, scale) {
  var badge = draw('rect', 'badge'), glyph = draw('path', 'glyph'), place = 'translate(' + x + ',' + y + ') scale(' + scale + ')';
  badge.setAttribute('width', GLYPH);
  badge.setAttribute('height', GLYPH);
  badge.setAttribute('rx', '2');
  badge.setAttribute('transform', place);
  glyph.setAttribute('transform', place);
  group.append(badge, glyph);
  return { badge: badge, glyph: glyph };
}

// markSlot makes the place of the mark of the box or stage id in parent: the glyph at x, its words after it, on the
// baseline y, in room with the glyph. button is the box's button, whose name then says the mark, or null. The words
// are written, and measured with the map's other words by fitMap. A loop's glyph is the serpent, of SERPENT_MARK
// (serpent, size): the words after it start that much further on.
function markSlot(map, parent, id, x, y, room, button) {
  var serpent = isLoop(id), size = serpent ? SERPENT_MARK : GLYPH;
  var group = draw('g', 'run-mark'), shapes = glyphOf(group, 0, 0, 1);
  var words = line(map, 'text', 'mark-words', '', room - size - GLYPH_GAP);
  group.append(words.el);
  parent.append(group);
  var slot = { id: id, group: group, badge: shapes.badge, glyph: shapes.glyph, line: words, x: x, y: y, room: null, button: button,
    says: button ? button.getAttribute('aria-label') : '', serpent: serpent, size: size };
  map.states.push(slot);
  writeMark(slot, map.run.get(id), false);
  return slot;
}

// frameMark makes the place of an open frame's mark: in the padding under what it holds, where a label does not sit on
// it. What a label may not sit on is as wide as the mark's words, which fitMap measures (taken).
function frameMark(map, group, box) {
  var slot = markSlot(map, group, box.id, box.x + FRAME_PAD, box.y + box.h - 4, box.w - 2 * FRAME_PAD, group);
  slot.taken = { x: slot.x, y: box.y + box.h - FRAME_PAD, w: box.w - 2 * FRAME_PAD, h: FRAME_PAD, frame: false };
  map.solid.push(slot.taken);
}

// gateMark makes the place of a gate's mark: a label of its own, on a ground, that placeLabels puts after the gate's
// id, with the room of the glyph and some to spare. Its places are first right under the id (id, once placeLabels put
// it: its left edge, its right edge, the gate's middle, and the inner edge of its open stage), then those of a gate's
// id. A gate in an open stage keeps its mark inside the stage (inside). Where no place is free, placeLabels makes its
// words shorter (shorter: the wait, the time, the other words), never by the state or the rejections (ruling 11).
// Its words are fitted to the room it was given until it is placed again.
function gateMark(map, group, box, id) {
  var label = draw('g'), ground = draw('rect', 'ground');
  label.append(ground);
  group.append(label);
  var slot = markSlot(map, label, box.id, 0, 0, Infinity, group);
  var extra = GLYPH + GLYPH_GAP + MARK_SLACK, inside = stageAround(map, box);
  slot.label = true;
  slot.level = 0;
  function words(level) {
    slot.level = level;
    setText(slot.line, YggWatch.markText(map.run.get(box.id), level));
  }
  map.labels.push({ ground: ground, line: slot.line, arrow: null, pad: GATE_PAD, narrow: 0, extra: extra, inside: inside,
    first: function () { words(0); },
    shorter: function () {
      if (slot.level >= 3) return false;
      words(slot.level + 1);
      return true;
    },
    spots: function (w) {
      var xs = id.r ? [id.r.x, id.r.x + id.r.w - w, box.x + box.w / 2 - w / 2] : [];
      if (id.r && inside) xs.push(inside.x + inside.w - w - GATE_PAD);
      var under = xs.map(function (x) { return { x: x, y: id.r.y + LABEL_H, w: w, h: LABEL_H }; });
      return under.concat(gateSpots(box, w));
    },
    placed: function (r) {
      slot.x = r.x + GATE_PAD;
      slot.y = r.y + 11;
      slot.room = r.w - 2 * GATE_PAD - GLYPH - GLYPH_GAP;
    } });
}

// stageAround is the rectangle of the open stage that holds a box of the top level, or null.
function stageAround(map, box) {
  var stage = map.plan.stages.find(function (s) { return !s.closed && s.nodes.indexOf(box.id) >= 0; });
  return stage ? markOf(stage, true) : null;
}

// setText writes a line's text whole, and notes its width.
function setText(made, text) {
  made.text = text;
  made.el.textContent = text;
  made.width = made.el.getComputedTextLength();
}

// fitWords writes in made the first of texts that fits room, else the last of them cut to the room, but never by the
// first keep letters. It gives the index of what it wrote, or the number of texts when it cut.
function fitWords(made, texts, room, keep) {
  for (var i = 0; i < texts.length; i++) {
    setText(made, texts[i]);
    if (made.width <= room) return i;
  }
  cutLine(made, room, keep);
  return texts.length;
}

// fitMark fits the words of a mark to their room, with what YggWatch.markText leaves out where the room is short: the
// wait, then the time, then the other words, cut; never the state or the rejections (ruling 11). A closed box has the
// state, the rejections and the other words on its third line, and the time and the wait on its second. It gives what
// was left out of the words (markText's drop).
function fitMark(slot, mark) {
  var room = (slot.room === null ? slot.line.room : slot.room) - before(slot.line);
  var head = Array.from(YggWatch.markText(mark, 3)).length;
  if (slot.second) {
    var p = YggWatch.markParts(mark);
    fitWords(slot.second, [[p.time, p.wait].filter(Boolean).join(' · '), p.time, ''], slot.second.room - before(slot.second), 0);
    return fitWords(slot.line, [YggWatch.markText(mark, 2)], room, head) === 0 ? 0 : 3;
  }
  return fitWords(slot.line, [0, 1, 2].map(function (drop) { return YggWatch.markText(mark, drop); }), room, head);
}

// writeMark writes a mark in its place: the class of its state, its glyph, its words, and the name of the box's
// button, which says the whole. measured, with the map on the page, it also fits the words to their room (fitMark)
// and puts the glyph and the words where they go, and says whether a label's words lost more than when it was placed,
// which more room would show.
function writeMark(slot, mark, measured) {
  var s = mark && mark.state ? mark.state : 'none', text = YggWatch.markText(mark, 0);
  slot.group.setAttribute('class', 'run-mark state-' + s + (slot.serpent ? ' serpent' : ''));
  // A gate a person decided, or that the run skipped, is drawn as an outline: orange is where a person decides now.
  if (slot.button && slot.button.classList.contains('gate')) slot.button.classList.toggle('decided', s === 'done' || s === 'skipped');
  slot.glyph.setAttribute('d', slot.serpent ? serpentOf(s) : GLYPHS[s] || '');
  slot.line.text = text;
  if (slot.button) {
    var says = text ? slot.says + ', ' + text : slot.says;
    slot.button.setAttribute('aria-label', says);
    slot.button.querySelector('title').textContent = says;
  }
  if (!measured) return false;
  var level = fitMark(slot, mark);
  placeMark(slot);
  return !!slot.label && level > slot.level;
}

// placeMark puts the glyph of a mark and its words in their place, after the lines before them in a caption. A glyph
// of 12 has its bottom 2 under the baseline; a serpent of SERPENT_MARK is centred on the words' capitals, 4.5 over
// the baseline, so that under an open frame's mark it keeps clear of the frame's edge.
function placeMark(slot) {
  var x = slot.x + before(slot.line), top = slot.y - (slot.serpent ? 4.5 : 4) - slot.size / 2;
  var place = 'translate(' + x + ',' + top + ') scale(' + (slot.serpent ? slot.size / SERPENT_BOX : 1) + ')';
  slot.at = { x: x, y: top }; // where a serpent's turn keeps it (turnSerpents)
  slot.badge.setAttribute('transform', place);
  slot.glyph.setAttribute('transform', place);
  at(slot.line, x + slot.size + GLYPH_GAP, slot.y);
  if (slot.second) at(slot.second, slot.secondAt.x + before(slot.second), slot.secondAt.y);
}

// showMarks writes the marks of the map on screen at now, from the open run's last view: once a second, as tick
// counts the times that run, and after each answer (again), when a mark whose words were cut in a label has the labels
// placed again. It draws nothing on a map that is not the open run's.
function showMarks(now, again) {
  var map = state.map;
  if (!map || !map.run) return;
  var marks = runMarks(map.plan, now);
  if (!marks) return;
  var cut = false;
  map.run = marks;
  map.states.forEach(function (slot) { cut = writeMark(slot, marks.get(slot.id), true) || cut; });
  if (again && cut) refit();
}

// pickTask shows the states of a task of the run on the body of its foreach: slug is the task's, or '' for the task
// that is doing. The tasks table of the run picks a task with it, and says which is picked; the runs of a body node
// picked on the map are then the picked task's.
function pickTask(slug) {
  if (!state.run) return;
  state.run.task = slug;
  showMarks(Date.now(), true);
  showTables(Date.now());
  if (slug) showTask(slug);
}

// showTask shows on the map the task a person picked in the tasks table: it picks the node of the body its step is
// at, else the first node of its body, which opens the stage or the frame that holds the body (pick), so the states
// of the task are seen. The focus stays on the table.
function showTask(slug) {
  var task = (state.run.view.tasks || []).find(function (t) { return t.slug === slug; });
  if (!task) return;
  var ids = [task.step].concat(task.nodes.map(function (n) { return n.id; })).filter(Boolean);
  var id = ids.find(function (x) { return state.index.has(x); });
  if (id) pick(id);
}

// ---- The legend's samples
//
// A sample is a small <svg> drawn with the classes the map draws its look with, so that the rules of page.css that
// style the map style it: a change of a look of the map changes the sample. It is for the eye only: the name and the
// sentence next to it carry the meaning, so a screen reader skips it.

var SAMPLE_W = 56; // the room of a sample
var SAMPLE_H = 28;

// sampleOf draws the sample of a look: a look YggPick.about gives a box, "closed" for a closed frame, "stage" for a
// closed stage, "stage open" for the mark of an open one, "line", "line back", "line implied" or "line return" for an
// arrow, "picked", "run-mark state-" and a state for the mark of a run's state, whose glyph it draws half as large
// again, or "serpent open" and "serpent closed" for the serpent, drawn at the size of the run's (SERPENT_BOX), as a
// running loop's and a done loop's are coloured.
function sampleOf(look) {
  var svg = draw('svg', 'sample'), shape;
  svg.setAttribute('width', SAMPLE_W);
  svg.setAttribute('height', SAMPLE_H);
  svg.setAttribute('viewBox', '0 0 ' + SAMPLE_W + ' ' + SAMPLE_H);
  svg.setAttribute('aria-hidden', 'true');
  if (look.indexOf('line') === 0) {
    var path = lineOf(look), head = draw('path', 'head');
    var end = SAMPLE_W - 2, mid = SAMPLE_H / 2, serpent = look === 'line return', w = serpent ? SERPENT_HEAD : HEAD;
    path.setAttribute('points', [2, mid, end - w, mid].join(','));
    head.setAttribute('d', serpent ? SERPENT.head : TRIANGLE);
    head.setAttribute('transform', 'translate(' + (end - w) + ',' + (mid - 4) + ')');
    svg.append(path, head);
    return svg;
  }
  var group = draw('g', 'node ' + look);
  svg.append(group);
  if (look.indexOf('run-mark state-') === 0) {
    var big = 1.5, shapes = glyphOf(group, (SAMPLE_W - big * GLYPH) / 2, (SAMPLE_H - big * GLYPH) / 2, big);
    shapes.glyph.setAttribute('d', GLYPHS[look.slice('run-mark state-'.length)] || '');
    return svg;
  }
  if (look.indexOf('serpent') === 0) {
    var done = look === 'serpent closed', mark = draw('g', 'run-mark serpent state-' + (done ? 'done' : 'running'));
    var ring = glyphOf(mark, (SAMPLE_W - SERPENT_BOX) / 2, (SAMPLE_H - SERPENT_BOX) / 2, 1);
    ring.glyph.setAttribute('d', done ? SERPENT.closed : SERPENT.open);
    group.append(mark);
    return svg;
  }
  if (look === 'closed' || look === 'stage') {
    stacked(group, { x: 2, y: 2, w: SAMPLE_W - 4, h: SAMPLE_H - 4 }, 6);
    foldSign(group, 8, 6, true);
    return svg;
  }
  if (look === 'stage open') {
    group.append(rect('shape', { x: 2, y: 2, w: SAMPLE_W - 4, h: SAMPLE_H - 4 }, 6));
    foldSign(group, 8, 6, false);
    return svg;
  }
  if (look === 'gate') {
    shape = draw('polygon', 'shape');
    var cx = SAMPLE_W / 2, cy = SAMPLE_H / 2, half = SAMPLE_H / 2 - 2;
    shape.setAttribute('points', [cx, cy - half, cx + half, cy, cx, cy + half, cx - half, cy].join(' '));
  } else if (look.indexOf('frame') === 0) {
    shape = rect('shape', { x: 2, y: 2, w: SAMPLE_W - 4, h: SAMPLE_H - 4 }, 6);
  } else {
    shape = rect('shape', { x: 2, y: 5, w: SAMPLE_W - 4, h: SAMPLE_H - 10 }, 4);
  }
  group.append(shape);
  return svg;
}

// showLegend fills the legend from the entries YggPick.legend gives: for each, the sample and the name, and under
// them the sentence, when there is one.
function showLegend(store) {
  var list = byId('legend-list');
  list.replaceChildren();
  YggPick.legend(store).forEach(function (entry) {
    var item = make('div', 'entry'), term = make('dt'), name = make('span', 'entry-name', entry.name);
    term.append(sampleOf(entry.look), name);
    item.append(term);
    if (entry.about) item.append(make('dd', 'caption', entry.about));
    if (entry.kinds.length > 0) item.append(make('dd', 'id', entry.kinds.join(', ')));
    list.append(item);
  });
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

// bestSpot gives the place of a label that costs least, the first of them: { r, cost }. A label that must stay inside
// a rectangle (inside) pays as for a box out of it.
function bestSpot(map, label) {
  var best = null;
  label.spots(label.line.width + 2 * label.pad + (label.extra || 0)).forEach(function (r) {
    var cost = trouble(map, r, label.arrow) + (label.inside && !within(r, label.inside) ? HIT : 0);
    if (!best || cost < best.cost) best = { r: r, cost: cost };
  });
  return best;
}

// placeLabels puts every label: the ids of the gates first, which have the least room, and in the run mode each
// gate's mark after its id, then the words of the arrows. A gate's id that fits nowhere whole is cut to the room
// between its neighbours. A label that can be shorter (a gate's mark) starts whole (first) and is made shorter
// (shorter) while it fits nowhere. Each label keeps where it went (r), and a label with more than its line (extra: a
// mark's glyph) is told it (placed).
function placeLabels(map) {
  map.taken = [];
  map.labels.forEach(function (label) {
    if (label.first) label.first();
    var spot = bestSpot(map, label);
    while (spot.cost >= HIT && label.shorter && label.shorter()) spot = bestSpot(map, label);
    if (spot.cost >= HIT && label.line.width > label.narrow && label.narrow > 0) {
      cutLine(label.line, label.narrow);
      spot = bestSpot(map, label);
    }
    setBox(label.ground, spot.r);
    label.r = spot.r;
    if (label.placed) label.placed(spot.r);
    else at(label.line, spot.r.x + label.pad, spot.r.y + 11);
    map.taken.push(spot.r);
  });
}

// ---- The words, measured

// before is the room the lines before a line take, when it comes after them in one caption: each line's width and
// the 8 between two.
function before(made) {
  return made.after ? made.after.width + 8 + before(made.after) : 0;
}

// cutLine cuts a line to a room, with an ellipsis, and notes its width; never by its first least letters, which stay
// even past the room. The whole text stays in the box's name.
function cutLine(made, room, least) {
  if (made.width <= room) return;
  var letters = Array.from(made.text), min = Math.min(least || 0, letters.length);
  var keep = Math.max(min + 1, Math.ceil(letters.length * room / made.width));
  do {
    keep--;
    made.el.textContent = keep >= letters.length ? made.text : keep > 0 ? letters.slice(0, keep).join('') + '…' : '';
    made.width = made.el.getComputedTextLength();
  } while (keep > min && made.width > room);
}

// fitMap writes the words of a map that is on the page, each cut to its room, puts the labels, and sets the
// viewBox around the layout, the labels and the marks of the open stages, which reach above the layout's top and
// past its sides. A plan with a stage keeps the room above its top for a caption whether a stage is open or not. It runs again when a font comes, since the words change width then.
function fitMap(map) {
  map.lines.forEach(function (made) { made.el.textContent = made.text; });
  var widths = map.lines.map(function (made) { return made.el.getComputedTextLength(); }); // all read, then written
  map.lines.forEach(function (made, i) {
    made.width = widths[i];
    cutLine(made, made.room - before(made));
  });
  map.states.forEach(function (slot) {
    if (!slot.label) fitMark(slot, map.run.get(slot.id)); // a gate's mark is fitted as placeLabels places it
    if (slot.taken) slot.taken.w = slot.size + GLYPH_GAP + slot.line.width + MARK_SLACK; // an open frame's mark, as wide as its words
  });
  placeLabels(map);
  map.states.forEach(placeMark); // a run's marks, now that the words before them and the labels have their places
  var x0 = 0, y0 = 0, x1 = map.plan.width, y1 = map.plan.height;
  if (map.plan.stages.length > 0) y0 = Math.min(y0, -STAGE_HEAD); // room for a stage's caption, open or not: no stage that opens moves the map
  map.taken.concat(map.marks).forEach(function (r) {
    x0 = Math.min(x0, r.x);
    y0 = Math.min(y0, r.y);
    x1 = Math.max(x1, r.x + r.w);
    y1 = Math.max(y1, r.y + r.h);
  });
  map.bounds = { x: Math.floor(x0) - EDGE, y: Math.floor(y0) - EDGE, w: Math.ceil(x1 - x0) + 2 * EDGE + 1, h: Math.ceil(y1 - y0) + 2 * EDGE + 1 };
  map.svg.setAttribute('viewBox', [map.bounds.x, map.bounds.y, map.bounds.w, map.bounds.h].join(' '));
}

// ---- The scale

// fitScale is the scale at which the whole map fills the part of its area that is seen: smaller for a large map,
// larger for a small one, up to the most the zoom has (YggPick.ZOOM_MOST).
function fitScale(map) {
  var v = mapView();
  var w = Math.max(v.right - v.left - 2 * MAP_PAD, 1), h = Math.max(v.bottom - v.top - 2 * MAP_PAD, 1);
  return Math.min(YggPick.ZOOM_MOST, w / map.bounds.w, h / map.bounds.h);
}

// setScale sets the size of the drawing: from the scale that shows the map whole, or a quarter if that is less,
// up to twice its size.
function setScale(map, scale) {
  byId('map').querySelectorAll('.room').forEach(function (room) { room.remove(); }); // see roomFor
  map.scale = Math.min(YggPick.ZOOM_MOST, Math.max(Math.min(YggPick.ZOOM_LEAST, fitScale(map)), scale));
  map.svg.setAttribute('width', Math.max(Math.floor(map.bounds.w * map.scale), 1));
  map.svg.setAttribute('height', Math.max(Math.floor(map.bounds.h * map.scale), 1));
  byId('zoom-scale').textContent = Math.round(map.scale * 100) + '%';
  showEdges(); // the drawing changed its size: the area may not scroll, and then it says nothing
}

// zoomBy makes the map larger or smaller. Without at it is around the middle of what is seen; with at, a point
// { x, y } of the client, the point of the map under at stays under it. A step that crosses 100% stops on it.
function zoomBy(factor, at) {
  var map = state.map, area = byId('map');
  if (!map) return;
  setFit(false, true); // a person sets the scale now
  var was = map.scale, next = was * factor, v = mapView(), half = (v.right - v.left) / 2; // of what is seen
  if ((was < 1 && next > 1) || (was > 1 && next < 1) || Math.abs(next - 1) < 1e-9) next = 1;
  if (at) {
    var r = map.svg.getBoundingClientRect(), mx = (at.x - r.left) / was, my = (at.y - r.top) / was;
    setScale(map, next);
    var after = map.svg.getBoundingClientRect();
    area.scrollLeft += after.left + mx * map.scale - at.x;
    area.scrollTop += after.top + my * map.scale - at.y;
    return;
  }
  var cx = (area.scrollLeft + half) / was, cy = (area.scrollTop + area.clientHeight / 2) / was;
  setScale(map, next);
  area.scrollLeft = cx * map.scale - half;
  area.scrollTop = cy * map.scale - area.clientHeight / 2;
}

// onWheel takes every turn of the wheel on the map: nothing scrolls up or down by it. A turn that is more up or down
// than sideways, without Shift, zooms the map around the pointer (Ctrl with it too: a pinch). Any other turn scrolls
// sideways, here: by deltaX, or by deltaY with Shift. A turn that zooms turns Fit off, even where the scale does not
// move (at the most or the least). With no map the turn is left to the page.
function onWheel(event) {
  if (!state.map) return; // with no map the wheel is the page's: a long message in the area scrolls
  event.preventDefault();
  var map = state.map, area = byId('map');
  if (!(Math.abs(event.deltaY) > Math.abs(event.deltaX)) || event.shiftKey) {
    var unit = event.deltaMode === 1 ? 100 / 3 : event.deltaMode === 2 ? 100 : 1; // lines and pages, as wheelScale
    area.scrollLeft += (event.shiftKey ? event.deltaY || event.deltaX : event.deltaX) * unit;
    return;
  }
  setFit(false, true); // a turn turns Fit off, as - and + do, even where the scale does not move
  var next = YggPick.wheelScale(map.scale, event.deltaY, event.deltaMode);
  if (Math.abs(next - map.scale) < 1e-9) return;
  zoomBy(next / map.scale, { x: event.clientX, y: event.clientY });
}

// The drag: a press of the main button on the map that moves more than DRAG_FROM px drags it, and the map's scroll
// follows the pointer. The pointer is captured when the drag starts, not at the press, so a press that stays a click
// is a click on its box or button. The click that ends a drag is stopped before it picks (see listen).
var drag = null;  // { id, x, y, left, top, moved } of the press that may become a drag
var dragged = false; // a drag has just ended: the click that follows it is stopped

function dragStart(event) {
  if (event.button !== 0 || event.pointerType === 'touch' || !state.map) return; // a touch scrolls by itself
  var area = byId('map');
  drag = { id: event.pointerId, x: event.clientX, y: event.clientY, left: area.scrollLeft, top: area.scrollTop, moved: false };
}

function dragMove(event) {
  if (!drag || event.pointerId !== drag.id) return;
  if (event.buttons === 0) return dragEnd(event); // the button was let go where the page heard nothing
  var area = byId('map'), dx = event.clientX - drag.x, dy = event.clientY - drag.y;
  if (!drag.moved) {
    if (Math.abs(dx) <= DRAG_FROM && Math.abs(dy) <= DRAG_FROM) return;
    drag.moved = true;
    area.setPointerCapture(event.pointerId);
    area.classList.add('dragging');
  }
  area.scrollLeft = drag.left - dx;
  area.scrollTop = drag.top - dy;
}

function dragEnd(event) {
  if (!drag || event.pointerId !== drag.id) return;
  var area = byId('map'), moved = drag.moved;
  drag = null;
  if (!moved) return;
  area.classList.remove('dragging');
  if (area.hasPointerCapture(event.pointerId)) area.releasePointerCapture(event.pointerId);
  dragged = true; // the click of this release comes next; if none comes, the flag must not outlive it
  setTimeout(function () { dragged = false; }, 0);
}

// savedFit says whether the page kept Fit on. It starts off.
function savedFit() {
  try {
    return localStorage.getItem(FIT_KEY) === 'on';
  } catch (e) {
    return false; // the browser keeps nothing: Fit starts off
  }
}

// setFit turns Fit on or off, and the button says which (aria-pressed). With keep, the page keeps the choice as it
// keeps the legend. It changes no scale: fitAgain does.
function setFit(on, keep) {
  state.fit = on;
  byId('zoom-fit').setAttribute('aria-pressed', on ? 'true' : 'false');
  if (!keep) return;
  try {
    if (on) localStorage.setItem(FIT_KEY, 'on');
    else localStorage.removeItem(FIT_KEY);
  } catch (e) {
    // the browser keeps nothing: the choice lasts until the page is loaded again
  }
}

// fitAgain fits the map to its area when Fit is on, and does nothing when it is off. It is the one function that
// fits: whatever changes the size of the map or of its area calls it after the change (drawMap, setLegend, showPanel,
// refit and the window's resize), and so must whatever else does, such as a stage that opens or closes. A fitted map
// is whole in its area, so it is at the start of it.
function fitAgain() {
  if (!state.fit || !state.map) return;
  var area = byId('map');
  setScale(state.map, fitScale(state.map));
  area.scrollLeft = 0;
  area.scrollTop = 0;
}

// fitToArea is the button of Fit: with Fit off it turns it on and fits the map, with Fit on it turns it off and keeps
// the scale.
function fitToArea() {
  setFit(!state.fit, true);
  fitAgain();
}

// refit measures the words of the map again: a font that comes late changes how wide they are.
function refit() {
  if (!state.map) return;
  fitMap(state.map);
  setScale(state.map, state.map.scale);
  fitAgain();
}

// ---- The drawing

// buildMap makes the drawing of a layout, off the page: { pack, plan, svg, boxes, lines, labels, solid, taken,
// marks, bounds, scale, run, states }. boxes is the Map from the id of a box to its element; solid is what a label may
// not sit on; marks are the rectangles of the marks of the open stages. run is null, and in the run mode, for the map
// of the open run's pack, the marks YggWatch.marks gave this layout; states are then the places the page draws them
// in, one for each box and open stage (see "The marks of a run"). The boxes are drawn in the view's order, which the
// Tab key then follows. An open frame of the top level in no stage has, right after it, the button that closes it;
// an open stage has the button that closes it right before its first node. pack is the pack the view is of, as it was
// asked for: the caller gives it, and it is not read from state.pack, which names another pack from the moment a
// person opens one until its view arrives.
function buildMap(view, plan, pack) {
  var map = { pack: pack, plan: plan, svg: mapStart().cloneNode(true), boxes: new Map(), lines: [], labels: [],
    solid: [], taken: [], marks: [], bounds: null, scale: 1, run: null, states: [] };
  if (state.run && pack === RUN + state.run.id) map.run = runMarks(plan, Date.now()); // the run mode: see "The marks of a run"
  var stages = draw('g', 'stages'), arrows = draw('g', 'arrows'), nodes = draw('g'), labels = draw('g', 'labels');
  var full = new Set(plan.boxes.map(function (box) { return box.parent; })); // the boxes that hold a box
  var closers = new Map(); // the id of the first node of an open stage: the button that closes the stage
  map.svg.setAttribute('aria-label', 'Map of the graph pack ' + (view.pack.name || nameOf(pack)));
  stages.setAttribute('aria-hidden', 'true'); // the button that closes a stage says its name
  arrows.setAttribute('aria-hidden', 'true'); // the fields of a node say what its arrows say
  labels.setAttribute('aria-hidden', 'true');
  plan.stages.forEach(function (stage) {
    if (stage.closed) return; // a closed stage is a box, below
    var what = YggPick.aboutStage(stage, view), mark = markOf(stage, !!map.run), at = Object.assign({ id: stage.id }, mark);
    closers.set(stage.nodes[0], drawCloser(at, what));
    stages.append(drawMark(map, at, what, closers.get(stage.nodes[0])));
    map.marks.push(mark);
    map.solid.push(Object.assign({ frame: true }, mark), Object.assign(closerBox(at), { frame: false }));
  });
  YggPick.order(plan.boxes, state.index, plan.stages).forEach(function (box) {
    if (box.kind === 'reviewers' && full.has(box.id)) return; // its reviewers fill it: there is nothing to draw
    if (closers.has(box.id)) nodes.append(closers.get(box.id)); // before the stage's first node
    closers.delete(box.id);
    var what = YggPick.about(box, state.index.get(box.id), view, realms(), plan.stages), group = drawNode(map, box, what);
    if (!map.boxes.has(box.id)) map.boxes.set(box.id, group);
    map.solid.push({ x: box.x, y: box.y, w: box.w, h: box.h, frame: FRAMES.includes(box.kind) && !box.closed });
    nodes.append(group);
    if (!what.closes) return;
    nodes.append(drawCloser(box, what)); // after its frame and before what the frame holds
    map.solid.push(Object.assign(closerBox(box), { frame: false }));
  });
  plan.arrows.forEach(function (arrow) { drawArrow(map, arrow, arrows, labels); });
  map.svg.append(arrowHead(), stages, arrows, nodes, labels);
  return map;
}

// stopMap forgets the map on screen and hides its controls.
function stopMap() {
  state.map = null;
  byId('legend-group').hidden = true; // with no map the row keeps File, which stays reachable
  byId('zoom-group').hidden = true;
  showEdges();
}

// drawMap draws the map of a view in #map, from YggLayout.layout(view, closed), with the frames of state.closed drawn
// closed. pack is the pack the view is of. A new map starts at its own size, at its top left, and is never fitted by
// itself; the map of the pack that was on screen keeps its scale and its place.
function drawMap(view, pack) {
  var area = byId('map'), old = state.map && state.map.pack === pack ? state.map : null;
  var kept = old ? { scale: old.scale, left: area.scrollLeft, top: area.scrollTop } : null;
  var plan = YggLayout.layout(view, Array.from(state.closed));
  stopMap();
  state.index = YggPick.index(view);
  if (plan.boxes.length === 0) {
    area.replaceChildren(make('p', 'hint', NOTHING_TO_DRAW));
    return;
  }
  var map = buildMap(view, plan, pack);
  byId('legend-group').hidden = false;
  byId('zoom-group').hidden = false;
  area.replaceChildren(map.svg);
  fitMap(map);
  // With Fit off, a new view starts at its own size, at its start, where its words can be read; Fit is one press
  // away. A view of the same pack, after a realm change or a reload, keeps the scale and the place it had. With Fit
  // on, every map is fitted, once it is the map on screen (fitAgain).
  setScale(map, kept ? kept.scale : 1);
  area.scrollLeft = kept ? kept.left : 0;
  area.scrollTop = kept ? kept.top : 0;
  state.map = map;
  showLevelWord(); // the level button's word, for the folds this map has
  fitAgain();
  showEdges();
}

// ---- The edges (DESIGN.md, The map: the edges)
//
// The map's area shows no scroll bar (spec §3.6), and a map larger than its area opens cut off at an edge. So at each
// edge of the part of the area that is seen (mapView), a cue says how many boxes lie past it, in part or all
// (YggPick.beyond), in the words of YggPick.edgeWords, and is hidden while none does. The boxes counted are those a
// person reads: each box that holds no other, a node, a gate, a closed frame or stage, and the boxes inside an open
// frame, but not the open frame around them. A press on a cue moves the map that way by EDGE_STEP of what is seen, at
// once, as nothing on the page glides. The cues are written again whenever what is seen can change: the map scrolls (a
// drag, the wheel, a box brought into view), its scale changes (setScale), a map is drawn or forgotten (drawMap,
// stopMap), or its area changes its size (a ResizeObserver on #map: a panel, the legend, the window, a top line that
// wraps). A fitted map is whole in its area, and has no cue. A cue lies over the map, and what it lies over is not
// seen: a shown cue counts too the boxes under it (YggPick.under), and a box brought into view stops clear of it
// (bring).

// edgeBoxes gives the boxes of the map that are counted, each { x, y, w, h } in the pixels of the screen.
function edgeBoxes(map) {
  var holders = new Set(map.plan.boxes.map(function (box) { return box.parent; })), at = map.svg.getBoundingClientRect();
  return map.plan.boxes.filter(function (box) { return !holders.has(box.id) && map.boxes.has(box.id); }).map(function (box) {
    return { x: at.left + (box.x - map.bounds.x) * map.scale, y: at.top + (box.y - map.bounds.y) * map.scale, w: box.w * map.scale, h: box.h * map.scale };
  });
}

// showEdges writes the cue of each edge: its words and its name, and hidden while no box lies past it. A cue that
// shows counts too the boxes it lies over. With no map every cue is hidden.
function showEdges() {
  var map = state.map, past = map ? YggPick.beyond(edgeBoxes(map), mapView()) : null;
  document.querySelectorAll('.edge').forEach(function (cue) {
    var n = past ? past[cue.dataset.side] : 0;
    if (n > 0) {
      cue.hidden = false; // shown, to measure where it lies
      n += YggPick.under(edgeBoxes(map), rectOf(cue), cue.dataset.side, mapView());
    }
    var words = YggPick.edgeWords(cue.dataset.side, n);
    cue.hidden = words.text === '';
    writeOnce(cue.querySelector('.edge-words'), words.text); // beside the arrow page.html draws, which points past the edge
    if (words.name) cue.setAttribute('aria-label', words.name);
    else cue.removeAttribute('aria-label');
  });
}

// rectOf gives where an element lies on the screen: { left, top, right, bottom }.
function rectOf(el) {
  var r = el.getBoundingClientRect();
  return { left: r.left, top: r.top, right: r.right, bottom: r.bottom };
}

// EDGE_ARROWS are the arrows of the cues, one for each side, in a square of 12, as the map's glyphs are drawn: each
// points past its edge.
var EDGE_ARROWS = {
  left: 'M10,6 H2 M5.5,2.5 L2,6 L5.5,9.5',
  right: 'M2,6 H10 M6.5,2.5 L10,6 L6.5,9.5',
  up: 'M6,10 V2 M2.5,5.5 L6,2 L9.5,5.5',
  down: 'M6,2 V10 M2.5,6.5 L6,10 L9.5,6.5'
};

// drawEdges draws the arrow of each cue, once, as the page starts: before its words for the left and the top, after
// them for the right and the bottom, so that it points the way the map moves.
function drawEdges() {
  document.querySelectorAll('.edge').forEach(function (cue) {
    var side = cue.dataset.side, arrow = draw('svg', 'edge-arrow'), line = draw('path');
    arrow.setAttribute('viewBox', '0 0 12 12');
    arrow.setAttribute('width', '12');
    arrow.setAttribute('height', '12');
    arrow.setAttribute('aria-hidden', 'true');
    line.setAttribute('d', EDGE_ARROWS[side]);
    arrow.append(line);
    if (side === 'left' || side === 'up') cue.prepend(arrow);
    else cue.append(arrow);
  });
}

// OPPOSITE is the side whose cue a press on a cue shows: the map moved away from it.
var OPPOSITE = { left: 'right', right: 'left', up: 'down', down: 'up' };

// moveToEdge is a press on the cue of an edge: the map moves that way by EDGE_STEP of what is seen. A cue that had
// the focus and has nothing past it now gives the focus to the cue of the other side, which the move showed, so the
// keyboard does not lose its place.
function moveToEdge(cue) {
  var side = cue.dataset.side, area = byId('map'), v = mapView(), had = document.activeElement === cue;
  var across = Math.round((v.right - v.left) * EDGE_STEP), down = Math.round((v.bottom - v.top) * EDGE_STEP);
  if (side === 'left') area.scrollLeft -= across;
  if (side === 'right') area.scrollLeft += across;
  if (side === 'up') area.scrollTop -= down;
  if (side === 'down') area.scrollTop += down;
  showEdges();
  var back = Array.from(document.querySelectorAll('.edge')).find(function (c) { return c.dataset.side === OPPOSITE[side]; });
  if (had && cue.hidden && back && !back.hidden) back.focus();
}

// ---- What is picked
//
// pick.js says what the fields hold: YggPick.head gives their first line, and YggPick.rows a row for each key, with
// its sentence, the rows under it and what its button does. This file draws the rows and holds no word of a key.

// drawValue draws what a row shows: its value, which is the file's and is drawn in the mono font, or its note, which
// is the page's own words and is drawn as a remark in the interface font (spec §3.7). Either is text, or a button for
// a row that opens a prompt or picks a node. The row gives the button's name for a screen reader.
function drawValue(row) {
  var words = row.note || row.value;
  if (!row.opens && !row.picks) return make('span', row.note ? 'remark caption' : 'value', words);
  var button = make('button', row.note ? 'remark' : 'value', words);
  button.type = 'button';
  button.setAttribute('aria-label', row.says);
  button.addEventListener('click', function () {
    if (row.opens) openPrompt(row);
    else pickFrom(row.picks);
  });
  return button;
}

// drawRows draws rows as a list: for each its key, its value or its note, under them its sentence, and under that its
// own rows.
function drawRows(rows) {
  var list = make('ul', 'rows');
  rows.forEach(function (row) {
    var item = make('li', 'row'), said = make('div', 'said');
    if (row.value !== '' || row.note !== '') said.append(drawValue(row));
    if (row.about) said.append(make('p', 'caption', row.about));
    if (row.rows.length > 0) said.append(drawRows(row.rows));
    item.append(make('span', 'key caption', row.key), said);
    list.append(item);
  });
  return list;
}

// showFields writes #fields: the id, the kind and the lines of what is picked with the kind's sentence, a row for
// each key the file writes, then the rows of what the contract gives, and for a loop its checks; in the run mode,
// under them, the table of its runs (showPicked). With nothing picked it says so.
function showFields(found) {
  var area = byId('fields');
  if (state.run) state.run.picked = null;
  if (!found) {
    area.replaceChildren(make('p', 'hint', 'Nothing is picked.'));
    area.removeAttribute('tabindex');
    return;
  }
  var first = YggPick.head(found, state.store), rows = YggPick.rows(found, state.view, state.store);
  var written = rows.filter(function (row) { return !row.implied; }), given = rows.filter(function (row) { return row.implied; });
  var head = make('h2'), parts = [head];
  head.append(make('span', 'id', first.id), make('span', 'caption', first.kind), make('span', 'caption', first.lines));
  if (first.about) parts.push(make('p', 'caption', first.about));
  parts.push(written.length > 0 ? drawRows(written) : make('p', 'hint', 'The file gives it no field.'));
  if (given.length > 0) parts.push(make('h3', 'caption', 'Given by the contract, not written in the file'), drawRows(given));
  if (found.node.kind === 'loop') {
    parts.push(make('p', 'caption', 'Checks: ' + YggPick.checksWords(YggPick.checksOf(found.node, state.view, realms()))));
  }
  if (state.run) {
    state.run.picked = { id: found.key, place: make('div', 'run-table-place') };
    parts.push(state.run.picked.place);
    showPicked(Date.now());
  }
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

// seen says whether any of a box of the map is in the part of the map's area that is seen: a box that is all under
// the open legend is not.
function seen(el) {
  var a = el.getBoundingClientRect(), v = mapView();
  return a.left < v.right && v.left < a.right && a.top < v.bottom && v.top < a.bottom;
}

// bring scrolls the map just far enough to show all of a box in the part of its area that is seen, with room around
// the box for its outline: clear of the open legend, and clear of the cues at the edges, which lie over the map (The
// map: the edges). Of a box larger than that part it shows the top left. Nothing glides: the map moves at once.
function bring(el, room) {
  showEdges(); // the cues as they stand now, which the box is to stop clear of
  var a = el.getBoundingClientRect(), v = mapView(), area = byId('map');
  var left = a.left - room - v.left, right = a.right + room - v.right;
  var top = a.top - room - v.top, bottom = a.bottom + room - v.bottom;
  var x = left < 0 ? left : right > 0 ? Math.min(right, left) : 0;
  var y = top < 0 ? top : bottom > 0 ? Math.min(bottom, top) : 0;
  var clear = clearOfCues(a, x, y, room, v);
  area.scrollLeft += clear.x;
  area.scrollTop += clear.y;
}

// clearOfCues gives how far to scroll the map, { x, y }, for a box at a on the screen to stop clear of each cue that
// shows, from a scroll of x and y that shows it in v, the part of the area that is seen: a box that would land under
// a cue moves on past it, away from the cue's edge, by the room of its outline more. A box that would then leave v at
// the other side stays where it is: of a box too large for the room the cue leaves, the top left shows, as bring
// says. A scroll the map has no room for stops at the map's end, where that edge has no cue.
function clearOfCues(a, x, y, room, v) {
  document.querySelectorAll('.edge').forEach(function (cue) {
    if (cue.hidden) return;
    var c = rectOf(cue), l = a.left - x - room, r = a.right - x + room, t = a.top - y - room, b = a.bottom - y + room;
    if (!(l < c.right && c.left < r && t < c.bottom && c.top < b)) return;
    var side = cue.dataset.side;
    if (side === 'right' && r - l <= c.left - v.left) x += r - c.left;
    if (side === 'left' && r - l <= v.right - c.right) x -= c.right - l;
    if (side === 'down' && b - t <= c.top - v.top) y += b - c.top;
    if (side === 'up' && b - t <= v.bottom - c.bottom) y -= c.bottom - t;
  });
  return { x: x, y: y };
}

// centre scrolls the map to put a box in the middle of the part of its area that is seen, as far as the map goes,
// and then clear of the cues (bring). Of a box larger than that part it shows the top left. It is how the map goes to
// the run's place (The map: the run's place): a box in the middle is found at a look, and its neighbours show with it.
function centre(el, room) {
  var a = el.getBoundingClientRect(), v = mapView(), area = byId('map');
  var x = (a.left + a.right - v.left - v.right) / 2, y = (a.top + a.bottom - v.top - v.bottom) / 2;
  if (a.width + 2 * room > v.right - v.left) x = a.left - room - v.left;
  if (a.height + 2 * room > v.bottom - v.top) y = a.top - room - v.top;
  area.scrollLeft += Math.round(x);
  area.scrollTop += Math.round(y);
  bring(el, room);
}

// reveal scrolls the graph file, when the side panel is open on it, to the first line of what is picked, and the map
// to its box when no part of it is in view. A panel that shows a prompt stays on the prompt. Nothing glides: the page
// moves at once, as a person who asked for less motion wants.
function reveal() {
  var first = byId('lines').querySelector('.picked'), box = state.map && state.map.boxes.get(state.picked);
  if (first && !byId('file').hidden && !byId('graph-text').hidden) first.scrollIntoView({ block: 'center' });
  if (box && !seen(box)) bring(box, FOCUS_ROOM);
}

// pick shows the fields of a node or a reviewer in #fields, outlines its box, and marks its lines in the file. An
// open file is scrolled to them; a closed one stays closed, and shows them when a person opens it. The id is a
// node's, a reviewer's session key, or one of the three inner boxes of a loop, which pick the loop. '' picks
// nothing, and #fields then says so. What a closed stage or frame holds has no box to outline: it is opened first.
function pick(id) {
  var found = state.index.get(id), fold = found && state.map ? YggPick.foldOf(found, state.map.plan.stages) : '';
  if (fold) openFold(fold);
  if (mark(id)) reveal();
}

// pickFrom picks a node from its button in the fields, as a click on its box does: the box takes the focus, which
// the button loses when the fields are written again, and the map moves to show the box whole. The button of the
// realm notice picks so too.
function pickFrom(id) {
  pick(id);
  var box = state.map && state.map.boxes.get(state.picked);
  if (!box) return;
  box.focus({ preventScroll: true });
  bring(box, FOCUS_ROOM);
}

// ---- Two levels (spec §3.6): a stage, and a top-level frame in no stage, is open or closed
//
// Stages and top-level frames open and close in one way, and this part calls both folds. A fold is a stage of the
// layout, or a top-level frame that is in no stage. A frame inside a stage is no fold: it is open whenever its stage
// is, and the page never closes it alone, so it has no button that closes it and Overview does not name it.
//
// state.closed holds the ids of the folds that are drawn closed. layout.js works the stages out and gives them with
// the map (plan.stages); the page works none out. pick.js says which folds there are (YggPick.folds), which of them a
// view starts closed with (YggPick.closedIn), and which fold holds what an id picks (YggPick.foldOf); layout.js draws
// a closed fold as one box. To open or to close a fold is to draw the map again. The pack on screen keeps its scale
// and its place (drawMap), and nothing else of the page is written: what is picked, the prompt in the side panel, the
// legend and the realm preview stay as they are, but for a pick inside a fold that closes.

var placing = false; // true while the page gives the focus to a box where it is: the map does not move for it

// focusBox gives the focus to the box of an id, where the map is, and gives the box.
function focusBox(id) {
  var box = state.map && state.map.boxes.get(id);
  if (!box) return null;
  placing = true;
  box.focus({ preventScroll: true });
  placing = false;
  return box;
}

// edgeOf says where the left edge of a box or a stage is on the screen, from the place and the scale of the drawing:
// null for an id with neither. A stage's left edge is the same open and closed: that of its first column.
function edgeOf(id) {
  var map = state.map, same = function (b) { return b.id === id; };
  var box = map && (map.plan.boxes.find(same) || map.plan.stages.find(same));
  return box ? map.svg.getBoundingClientRect().left + (box.x - map.bounds.x) * map.scale : null;
}

// stagesOf gives the stages of a view, from the layout, as a new view is shown: before it is drawn, the page must know
// what it starts closed. A view the layout trips on has none here, and drawMap says why there is no map.
function stagesOf(view) {
  try {
    return YggLayout.layout(view).stages;
  } catch (e) {
    return [];
  }
}

// roomFor gives the map's area the room to scroll as far as left. A map that a closed frame made shorter may end
// before that: then an empty drawing of no height goes under the map, as wide as the area must be. The next drawing
// of the map takes it away, and so does a change of the scale (setScale). The area has the open legend's room at its
// left already, so the drawing is as wide as the part that is seen asks.
function roomFor(left) {
  var area = byId('map'), room = draw('svg', 'room'), v = mapView();
  if (left <= area.scrollWidth - area.clientWidth) return;
  room.setAttribute('width', Math.ceil(left) + (v.right - v.left) - MAP_PAD);
  room.setAttribute('height', '0');
  room.setAttribute('aria-hidden', 'true');
  area.append(room);
}

// redraw draws the view on screen again, with the folds as state.closed has them, and outlines what is picked. With
// the id of a fold it then moves the map so that the fold's left edge is where it was on the screen. The map is of
// the pack the map before it was of: while another pack is loading, the view on screen is still the one of the pack
// that is being left. drawMap fits the map again when Fit is on (fitAgain).
function redraw(frame) {
  if (!state.map) return;
  var area = byId('map'), was = frame ? edgeOf(frame) : null;
  showMap(state.view, state.map.pack);
  var now = frame ? edgeOf(frame) : null, boxes = state.map ? state.map.boxes : new Map();
  if (boxes.has(state.picked)) boxes.get(state.picked).classList.add('picked');
  if (state.fit) return; // the map is fitted again, whole and at its start: there is no edge to keep
  if (was === null || now === null) return;
  var left = Math.max(area.scrollLeft + now - was, 0);
  roomFor(left);
  area.scrollLeft = left;
}

// openFold opens a stage or a frame that is closed: the map shows its inside, at the same scale, with its left edge
// where it was.
function openFold(id) {
  if (state.closed.delete(id)) redraw(id);
  showLevelWord();
}

// closeFold closes an open stage or frame, from the button that closes it. What was picked inside it has no box any
// more: mark(id) moves the pick to the fold, which picks a frame, and picks nothing for a stage, which the index does
// not have, since a stage is not picked; the fields and the file then say that nothing is. The fold's box takes the
// focus, which the button had, and is brought into view when no part of it is.
function closeFold(id) {
  var picked = state.index.get(state.picked);
  if (picked && YggPick.foldOf(picked, state.map.plan.stages) === id) mark(id);
  state.closed.add(id);
  redraw(id);
  showLevelWord();
  var box = focusBox(id);
  if (box && !seen(box)) bring(box, FOCUS_ROOM);
}

// showLevel closes every stage and every top-level frame in no stage, which is the overview, or opens every one,
// which is the details. The list is the layout's stages and the frames in none (YggPick.folds). The scale stays, and
// the map goes to its start. In the overview a pick inside a fold moves to it as closeFold moves it.
function showLevel(overview) {
  if (!state.map) return;
  var picked = state.index.get(state.picked), area = byId('map');
  var fold = picked ? YggPick.foldOf(picked, state.map.plan.stages) : '';
  if (overview && fold) mark(fold);
  state.closed = new Set(overview ? YggPick.folds(state.view, state.map.plan.stages) : []);
  redraw('');
  showLevelWord();
  area.scrollLeft = 0;
  area.scrollTop = 0;
}

// showLevelWord sets the one level button: its word is YggPick.level of the folds and the closed ones, and its name
// is the words for that word. With nothing to open or close, or no map, it is hidden. Every change of state.closed is
// followed by it (and drawMap calls it for the map it has drawn).
function showLevelWord() {
  var button = byId('level-toggle');
  var folds = state.map ? YggPick.folds(state.view, state.map.plan.stages) : [];
  button.hidden = folds.length === 0;
  var word = YggPick.level(folds, state.closed);
  button.dataset.word = word;
  button.textContent = word === 'overview' ? 'Overview' : 'Details';
  button.setAttribute('aria-label', YggPick.levelWords()[word]);
}

// press is a click, Enter or Space on a box: it picks what the box stands for. A closed frame is opened first, and
// its box, drawn again around its inside, keeps the focus. A closed stage is not picked: it opens, and its first node
// takes the focus.
function press(box) {
  if (box.kind === 'stage') {
    var stage = state.map.plan.stages.find(function (s) { return s.id === box.id; });
    openFold(box.id);
    focusBox(stage.nodes[0]);
    return;
  }
  if (box.closed) openFold(box.id);
  pick(box.id);
  if (box.closed) focusBox(box.id);
}

// noMap says in #map why there is no map, and hides the fields. The stylesheet then gives the verdict the room.
function noMap(why) {
  stopMap();
  byId('map').replaceChildren(make('p', 'hint', why));
  byId('fields').hidden = true;
  mainArea().dataset.map = 'none';
}

// ---- What the page shows: a view, a pack that gives none, or no pack

// showMap draws the map of a view of a pack. A fault in the drawing is the page's own, not the document's: #map says
// so, and the verdict and the file stay.
function showMap(view, pack) {
  try {
    drawMap(view, pack);
  } catch (e) {
    stopMap();
    byId('map').replaceChildren(make('p', 'problem', 'The map could not be drawn. ' + (e && e.message ? e.message : e)));
  }
}

function showView(view) {
  // The pack that was on screen, loaded again or with another realm, keeps what was picked, if that is still there,
  // and the stages and frames that were open. Another pack starts with every stage and every top-level frame in no
  // stage closed.
  var before = state.map && state.map.pack === state.pack ? state.view : null;
  var again = before ? state.picked : '';
  state.closed = new Set(YggPick.closedIn(view, before, Array.from(state.closed), stagesOf(view), before ? state.map.plan.stages : []));
  showLevelWord(); // drawMap sets it again for the map of the new view
  state.view = view;
  if (state.pack === NAMED) state.named = view.pack;
  // A pack whose pack.yaml does not load has no name of its own: the bar then shows the name it was opened by.
  byId('pack-name').textContent = view.pack.name || (state.pack === NAMED ? '' : nameOf(state.pack));
  byId('pack-version').textContent = view.pack.version;
  showFile(view.text, view.pack.dir, 'The pack has no graph file to show.');
  showVerdict(view.verdict);
  showNotice(view);
  pick('');
  if (!view.verdict.contract.ok) {
    noMap('There is no map: the contract refuses this graph. The file and the refusal say why.');
    openFile();
    return;
  }
  byId('fields').hidden = false;
  delete mainArea().dataset.map;
  showMap(view, state.pack); // the one place that draws for the pack that was asked for
  if (state.map && again) pick(again);
}

// showError shows the text of an answer that is no view, in the verdict, as text. The list of packs stays in use.
function showError(text) {
  var named = state.pack && state.pack !== NAMED;
  state.view = null;
  byId('realm-notice').replaceChildren();
  byId('pack-name').textContent = named ? nameOf(state.pack) : '';
  byId('pack-version').textContent = '';
  showFile('', '', 'There is no file to show: this pack gives no view.');
  pick('');
  noMap('There is no map: this pack gives no view. The words under this say why.');
  say([said(named ? 'No view of ' + nameOf(state.pack) : 'No view', false, '', text)]);
}

function showNoPack() {
  state.view = null;
  byId('realm-notice').replaceChildren();
  byId('pack-name').textContent = '';
  byId('pack-version').textContent = '';
  showFile('', '', 'No pack is open.');
  noMap(state.runs ? 'No pack or run is open. Pick one from the list.' : 'No pack is open. Pick one from the list of packs.');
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

// ---- The list of runs (watch spec §3.10)
//
// With a project, #runs lists its runs under the packs, in the order of the list the server gives (running first, then
// those that wait): the page sorts nothing. An entry the list cannot read shows its error, in the list's words, and
// opens as the others do. The list is asked again every RUNS_PACE while it is shown (spec §3.9).

var RUNS_PACE = 15000;

// showRuns writes the list of runs from an answer of api/runs. A server with no project answers 404: there is no
// list, and #runs stays hidden. An answer that fails keeps the list there is, and says why under its title. The
// button that has the focus keeps it, so a list asked again does not take the focus from a person in it.
function showRuns(got) {
  var area = byId('runs'), list = byId('run-list');
  if (got.status === 404 && !state.runs) {
    byId('packs-toggle').textContent = 'Packs'; // a server with no project has no runs to list
    return;
  }
  state.runs = true;
  area.hidden = false;
  if (got.status !== 200) {
    note(byId('runs-error'), 'The runs could not be listed. ' + got.error);
    return;
  }
  var focused = list.contains(document.activeElement) ? document.activeElement.dataset.run : '';
  note(byId('runs-error'), '');
  byId('runs-dir').textContent = got.doc.project;
  list.replaceChildren();
  got.doc.runs.forEach(function (entry) { list.append(runItem(entry)); });
  if (got.doc.runs.length === 0) list.append(make('li', 'empty', 'This project has no runs.'));
  markRun();
  list.querySelectorAll('button').forEach(function (button) {
    if (focused && button.dataset.run === focused) button.focus();
  });
}

// runItem is one run of the list: a button that opens it, with its id, its graph, the word of its state and whether a
// process holds it; or with the error of a folder the list cannot read.
function runItem(entry) {
  var item = make('li'), button = make('button', 'pack run');
  button.type = 'button';
  button.dataset.run = entry.id;
  button.append(make('span', 'id', entry.id));
  if (entry.error) button.append(make('span', 'problem', '✗ ' + entry.error));
  else {
    var about = [entry.graph + ' ' + entry.graph_version, YggWatch.stateWord(entry.state)];
    if (entry.live) about.push('live');
    button.append(make('span', 'note', about.join(' · ')));
  }
  button.addEventListener('click', function () { openRun(entry.id); });
  item.append(button);
  return item;
}

// markRun marks the button of the open run, as markOpen marks the open pack's.
function markRun() {
  byId('run-list').querySelectorAll('button').forEach(function (button) {
    if (state.run && button.dataset.run === state.run.id) button.setAttribute('aria-current', 'true');
    else button.removeAttribute('aria-current');
  });
}

// listRuns asks for the list again and shows it, unless a later one was asked for meanwhile.
async function listRuns() {
  var listed = ++state.listed;
  var got = await askRuns();
  if (listed !== state.listed) return;
  showRuns(got);
}

// runsTick asks for the list of runs again while it is shown, and then waits RUNS_PACE from the answer: one request at a
// time, however slow the answers. The list is also asked for when its panel opens (listen).
async function runsTick() {
  try {
    if (state.runs && !byId('packs').hidden) await listRuns();
  } catch (e) {
    note(byId('runs-error'), NOT_EXPECTED + e);
  }
  setTimeout(runsTick, RUNS_PACE);
}

// ---- The run mode (watch spec §3.9 and §3.10)
//
// A pick of a run, or an address that ends with #run=<id>, opens the run mode. state.run is then the open run:
//
//   { id, view, plan, pace, timer, error, mapAsked, packState, gate, picked, from, task }
//
// view is the last view of the run that came, or null before the first; plan is the layout of the map of its pack,
// with nothing closed, which YggWatch.top reads the stages from; pace is the time to the next request, from
// YggWatch.every; timer is the request that waits; error is the error of the last answer, or ''; mapAsked says that
// the map was asked for, or that there is none; packState is the state of the run's pack when it was (pack.state), so
// that the map is asked for again when it changes; gate is what showGate wrote last of the gate that waits; picked is
// the node picked on the map and the place of the table of its runs in the fields, or null (showFields); from is the
// pack that was open before, which #run-leave opens again; task is the slug of the task whose states the body of the
// foreach shows, or '' for the task that is doing (pickTask); place, once showPlace set it, is the key of the node the
// run was at when the page last looked, or '' (see "The run's place").
//
// state.pack is RUN and the run's id, so the map of the run's pack is drawn by showView as a pack's is, from
// api/view?run= (askView), and keeps its scale, its folds and its pick between the run's answers. The realm preview is
// hidden: a run's pack is checked as the run pinned it.
//
// refresh is the one function that asks for the run's view. It asks again after the pace YggWatch.every gives the
// view: 3 s while the run runs, 15 s while it waits, and never when it ended. An answer that fails keeps the last view
// and the pace, says its error, and the page asks again. Between two answers, tick shows the top line again once a
// second, from the page's clock, so a time that still runs goes on.

var FIRST_PACE = 15000; // the pace before a first view came: a first answer that fails is asked again
var TICK = 1000;
// The tab's title (DESIGN.md, The tab) is the text of the page's <title>, written as the page writes all its text, with
// textContent: the one <title> of the head, not one of the map's. PAGE_TITLE is what page.html holds, "Graph editor",
// the title out of the run mode.
var PAGE_TITLE = document.head.querySelector('title').textContent;

// showRunMode shows the run's top line and the button of the run's text in the side panel, and hides the realm
// preview, or the other way round; out of the run mode the side panel goes back to the graph file.
function showRunMode(on) {
  byId('run-top').hidden = !on;
  byId('realm-label').hidden = on;
  byId('realm').hidden = on;
  byId('realm-help').hidden = on;
  byId('realm-notice').hidden = on;
  byId('show-run').hidden = !on;
  byId('go-place').hidden = true; // until the run's map shows its place (showPlace)
  if (on) return;
  byId('run-notice').replaceChildren();
  byId('unplaced').hidden = true;
  if (!byId('run-text').hidden) chooseText('graph-text');
}

// hashRun is the run the address names after #run=, or ''. A name that does not decode is given as it is written.
function hashRun() {
  var named = /^#run=(.+)$/.exec(location.hash);
  if (!named) return '';
  try {
    return decodeURIComponent(named[1]);
  } catch (e) {
    return named[1]; // not a run id: the server says so, and the page shows its words
  }
}

// followHash opens the run the address names, or leaves the run mode when it names none.
function followHash() {
  var id = hashRun();
  if (id && !(state.run && state.run.id === id)) openRun(id);
  else if (!id && state.run) leaveRun();
}

// openRun opens a run: the run mode, an empty map until the run's view and its pack's map come, and the asking. The
// address ends with #run=<id>, so that a reload opens the same run.
function openRun(id) {
  var from = state.run ? state.run.from : state.pack;
  endRun();
  state.run = { id: id, view: null, plan: null, pace: FIRST_PACE, timer: 0, error: '', mapAsked: false, packState: '', gate: null, picked: null,
    asking: false, moved: 0, updated: 0, since: lastSeen(id), from: from, task: '' };
  state.pack = RUN + id;
  state.turn++; // a view of a pack still asked for is dropped
  forgetPrompt();
  markOpen();
  markRun();
  showRunMode(true);
  forgetTables();
  // File opens on the run's text, and the panel starts closed (The Overview First Rule): the band says why the run
  // stopped, and #gate-read opens the gate's file.
  chooseText('run-text');
  showPanel(byId('file'), byId('file-toggle'), false);
  if (hashRun() !== id) history.replaceState(null, '', '#run=' + encodeURIComponent(id));
  byId('run-state').textContent = '';
  byId('run-line').replaceChildren(make('span', 'run-id', 'Run ' + id));
  byId('run-stage').replaceChildren();
  byId('run-waits').hidden = true;
  byId('run-outcome').hidden = true;
  note(byId('run-since'), '');
  byId('run-said').textContent = '';
  writeTitle('Run ' + id + ' · ' + PAGE_TITLE); // no state yet: the first view gives it (showTop)
  note(byId('run-why'), '');
  note(byId('run-problem'), '');
  byId('run-notice').replaceChildren();
  state.view = null;
  byId('pack-name').textContent = '';
  byId('pack-version').textContent = '';
  showFile('', '', 'The run is loading.');
  noMap('The run is loading.');
  say([]);
  refresh();
}

// endRun stops the asking of the open run, and forgets it.
function endRun() {
  if (!state.run) return;
  keepSeen();
  clearTimeout(state.run.timer);
  state.run = null;
}

// quitRun leaves the run mode, as a pack opens: the address names no run any more.
function quitRun() {
  if (!state.run) return;
  endRun();
  showRunMode(false);
  markRun();
  byId('run-said').textContent = '';
  writeTitle(PAGE_TITLE);
  history.replaceState(null, '', location.pathname + location.search);
}

// leaveRun is the button #run-leave: it leaves the run mode and opens the pack that was open before, if any.
function leaveRun() {
  var from = state.run ? state.run.from : '';
  quitRun();
  if (from && from.indexOf(RUN) !== 0) {
    openPack(from);
    return;
  }
  state.pack = '';
  state.turn++;
  markOpen();
  showNoPack();
  showPanel(byId('packs'), byId('packs-toggle'), true); // the list of runs, where the run was, and the packs
  listRuns();
}

// refresh asks for the view of the open run, shows it, and asks again after the pace the view gives. It is the one
// function that asks for a run's view (askRun), and only openRun and askNow call it: the timer calls it again. An answer that
// fails keeps the last view and the pace. The next request is set before the answer is drawn, and a fault in the
// drawing is shown, as showAnswer shows one: the asking goes on. With Fit on, a top line or a notice that changed
// height fits the map again (fitAgain), as a panel that opens does.
async function refresh() {
  var run = state.run;
  if (!run) return;
  run.asking = true;
  var got = await askRun(run.id);
  if (state.run !== run) return; // the run was left, or another opened, meanwhile
  run.asking = false;
  var turns = false;
  if (got.status === 200) {
    turns = YggWatch.turns(run.view, got.doc);
    if (YggWatch.changed(run.view, got.doc)) run.moved = Date.now();
    run.view = got.doc;
    run.pace = YggWatch.every(got.doc, run.moved, Date.now());
    run.updated = Date.now();
  }
  if (!run.since && run.view) run.since = { ms: Date.now(), state: run.view.run.state, away: false }; // the run was opened now
  run.error = got.status === 200 ? '' : got.error;
  if (run.pace > 0) run.timer = setTimeout(refresh, run.pace); // first: a fault in the drawing stops no asking
  var room = roomOfTop();
  try {
    showRun(run);
  } catch (e) {
    note(byId('run-problem'), NOT_EXPECTED + e);
  }
  if (turns) turnSerpents(); // after the answer is drawn, so the loops that turn are those the run works in now
  if (roomOfTop() !== room) fitAgain(); // the top line or the notice changed height, and so did the map's area
}

// ---- The serpent's turn (DESIGN.md, The Serpent Rule)
//
// The serpent is the only thing on the page that moves, and it moves only when the run does: for an answer that
// brought a new line of a running run (YggWatch.turns), refresh calls turnSerpents, and nothing else does. A serpent
// that is still while the state says running tells that nothing has happened for a while, and the time since the last
// line says how long, so the serpent never turns on a timer: a spinner keeps turning when the process has died.
//
// Each turn is one whole turn clockwise, the way the head chases the tail, of SERPENT_TURN, that starts and ends at
// rest: the serpent ends where it began, so a turn that runs out shows no jump. It is made with the Web Animations
// API, which needs no style of the page's own (its CSP allows none in the markup): the path's transform for the turn
// is the one that places it, then a rotate about the centre of its ring. A transform-origin would not do: it moves
// the transform that places a mark's glyph too, and the glyph would swing about the map.
//
// Motion (#motion-toggle) stops it, for a person who wants the page still (WCAG 2.2.2: over a long run the turns come
// again and again); the page keeps that choice as it keeps the mode. A system that asks for less motion stops it too,
// whatever the button says. Without the turn the serpent says all it said: its shape, its colour and the words beside it.

var SERPENT_TURN = 700; // ms: one turn
var SERPENT_EASE = 'cubic-bezier(0.65, 0, 0.35, 1)'; // from rest to rest: a coil, not a spin
var LESS_MOTION = window.matchMedia('(prefers-reduced-motion: reduce)');

// turnSerpents turns the run's serpent, and the serpent of each loop the run works in now (whose mark is running), once.
function turnSerpents() {
  if (!state.motion || LESS_MOTION.matches) return;
  turnOnce(runSerpent().firstElementChild, 0, 0, 1);
  if (!state.map || !state.map.run) return;
  state.map.states.forEach(function (slot) {
    if (slot.serpent && slot.at && slot.group.classList.contains('state-running')) turnOnce(slot.glyph, slot.at.x, slot.at.y, slot.size / SERPENT_BOX);
  });
}

// turnOnce gives a serpent's path one turn about the centre of its ring, unless it is turning already: a second turn
// on top of the first would jump. x, y and scale place the path as its transform does (placeMark): none for the run's.
function turnOnce(path, x, y, scale) {
  if (path.getAnimations().length > 0) return;
  var place = 'translate(' + x + 'px, ' + y + 'px) scale(' + scale + ') translate(' + SERPENT_BOX / 2 + 'px, ' + SERPENT_BOX / 2 + 'px) ';
  var back = ' translate(' + -SERPENT_BOX / 2 + 'px, ' + -SERPENT_BOX / 2 + 'px)';
  path.animate([{ transform: place + 'rotate(0deg)' + back }, { transform: place + 'rotate(360deg)' + back }],
    { duration: SERPENT_TURN, easing: SERPENT_EASE });
}

// savedMotion says whether the page kept Motion on. It starts on.
function savedMotion() {
  try {
    return localStorage.getItem(MOTION_KEY) !== 'off';
  } catch (e) {
    return true; // the browser keeps nothing: Motion starts on
  }
}

// setMotion turns Motion on or off, and the button says which (aria-pressed). With keep, the page keeps the choice.
// Off, a turn under way is cancelled: the serpent is back at rest at once, a jump of what it had turned, since a person
// who asked for a still page gets it now and not 700 ms later.
function setMotion(on, keep) {
  state.motion = on;
  byId('motion-toggle').setAttribute('aria-pressed', on ? 'true' : 'false');
  if (!on) document.querySelectorAll('.run-serpent path, .run-mark.serpent .glyph').forEach(function (path) {
    path.getAnimations().forEach(function (a) { a.cancel(); });
  });
  if (!keep) return;
  try {
    if (on) localStorage.removeItem(MOTION_KEY);
    else localStorage.setItem(MOTION_KEY, 'off');
  } catch (e) {
    // the browser keeps nothing: the choice lasts until the page is loaded again
  }
}

// ---- Coming back (DESIGN.md, The run's top lines)
//
// A person who answers a gate does so in a terminal, and comes back to the page. The page asks for the run at once
// when they do, so it never shows a gate they answered: when the page is shown again (visibilitychange), and when its
// window takes the focus. askNow asks only when no answer is on its way and the run is not done, and it sets no pace
// of its own: it stops the timer and calls refresh, which sets the next one. A press on a command of the band, which
// is how a person copies it, counts as a move of the run (run.moved), so the page asks every 3 s for a minute while
// the answer comes (YggWatch.every).
//
// When they last looked: keepSeen keeps, for the open run, the time the page was hidden or left and the run's state
// then (SEEN_KEY), and lastSeen reads it back when they come back or open the run again. #run-since says what changed
// since (YggWatch.since), or since the run was opened when the page keeps no time for it.

function askNow() {
  var run = state.run;
  if (!run || run.asking || run.pace === 0) return;
  clearTimeout(run.timer);
  refresh();
}

// comeBack is the page shown again: the time it was hidden is when the person last looked.
function comeBack() {
  if (!state.run) return;
  state.run.since = lastSeen(state.run.id) || state.run.since;
  askNow();
}

// keepSeen keeps that the person looks away from the open run now, with its state.
function keepSeen() {
  var run = state.run;
  if (!run || !run.view) return;
  try {
    localStorage.setItem(SEEN_KEY + run.id, JSON.stringify({ ms: Date.now(), state: run.view.run.state }));
  } catch (e) { /* a browser that keeps nothing still shows what changed since the run was opened */ }
}

// lastSeen is when the person last looked at the run id, { ms, state, away: true }, or null.
function lastSeen(id) {
  try {
    var kept = JSON.parse(localStorage.getItem(SEEN_KEY + id) || 'null');
    return kept && kept.ms > 0 ? { ms: kept.ms, state: String(kept.state || ''), away: true } : null;
  } catch (e) {
    return null;
  }
}

// copied is a press on a command of the band: an answer is coming.
function copied() {
  if (!state.run) return;
  state.run.moved = Date.now();
  askNow();
}

// openGateFile is #gate-read: the side panel opens on the run's text, at the gate's file, which takes the focus.
function openGateFile() {
  chooseText('run-text');
  showPanel(byId('file'), byId('file-toggle'), true);
  var lines = byId('waiting').querySelector('.lines');
  byId('waiting').scrollIntoView({ block: 'start' });
  if (lines) lines.focus({ preventScroll: true });
}

// roomOfTop is the height of the run's top line and the notice of its pack. When it changes, the map's area does.
function roomOfTop() { return byId('run-top').offsetHeight + byId('run-notice').offsetHeight; }

// sentence ends a text of the server's with a full stop, so that the page's own words after it are a sentence of their
// own.
function sentence(text) {
  var said = String(text).trim();
  return /[.!?]$/.test(said) ? said : said + '.';
}

// showRun shows what the last answer gave: the top line, the notice of the lines of the ledger that do not parse, the
// marks on the map, the tables, the gate that waits, the notice of the run's pack, the error of an answer that failed;
// and the first time, and again when the state of the run's pack changed (it changed, or came back, or went), the map
// of the run's pack, or why there is none: the notice says what the map shows. Before a first view came, an answer
// that failed says that the run could not be opened, in the server's words, and the map says so too.
function showRun(run) {
  if (!run.view) {
    note(byId('run-problem'), 'The page could not open this run. ' + sentence(run.error) + ' It asks again every ' + run.pace / 1000 + ' s.');
    showFile('', '', 'The page could not open this run.');
    noMap('There is no map: the page could not open this run. The words above say why.');
    return;
  }
  note(byId('run-problem'), run.error ? 'The last answer failed. ' + sentence(run.error) + ' The page shows the view it had, and asks again.' : '');
  showTop(Date.now());
  note(byId('run-ledger'), YggWatch.ledgerWords(run.view));
  showTables(Date.now());
  showGate(run.view.waiting);
  showMarks(Date.now(), true);
  showPackNotice(run.view.pack);
  showPlace(false);
  if (run.mapAsked && run.packState === run.view.pack.state) return;
  run.mapAsked = true;
  run.packState = run.view.pack.state;
  if (run.view.pack.state === 'missing' || run.view.pack.state === 'refused') showNoRunMap(run.view.pack);
  else loadRunMap(run);
}

// loadRunMap asks for the map of the run's pack and draws it as a pack's (load). A map that did not come is asked for
// again with the run's next answer.
async function loadRunMap(run) {
  await load();
  if (state.run !== run) return;
  run.plan = state.view ? layoutOf(state.view) : null;
  run.mapAsked = state.view !== null;
  showTop(Date.now());
  showPlace(true);
}

// ---- The run's place (DESIGN.md, The map: the run's place)
//
// A person who comes back to a run looks for where it is: the gate it waits at, the node it runs. YggWatch.place gives
// the ids of that node, the most exact first; placeOf gives the first the map's index knows, as the key of what it
// picks, and the box that shows it: its own box, or while it is inside a closed stage or frame, the box of that fold
// (YggPick.foldOf). The map is never fitted, zoomed or opened for it: Fit stays as the person set it, and the folds as
// they are (The Overview First Rule). It only moves, at once, in two cases: when the run's map is drawn first, so that
// a run that waits off screen is not missed, it puts the place in the middle of what is seen (centre); and when the
// run moves on to another place while the place it left was in view, as a person who watched it would follow it, it
// moves as little as it must (bring). Either way the box stops clear of the cues at the edges. A person who moved the
// map away from the place keeps it where they put it. #go-place, in the map's row while the run has a place, goes back
// there: it picks the node as a button of the fields does (pickFrom), which opens its fold, outlines its box and gives
// it the focus, and puts the box in the middle of what is seen.

// placeOf gives where the open run is on the map on screen, { id, box }, or null: with no map of the run, or no place.
// box is null when the map has no box for it, which the index knows.
function placeOf() {
  var map = state.map, run = state.run;
  if (!map || !map.run || !run || !run.view) return null;
  var ids = YggWatch.place(run.view).ids;
  for (var i = 0; i < ids.length; i++) {
    var found = state.index.get(ids[i]);
    if (found) return { id: found.key, box: boxOf(found.key) };
  }
  return null;
}

// boxOf gives the box of the map that shows what an id picks: its own, else the box of the closed fold that holds it,
// else null.
function boxOf(id) {
  var map = state.map, found = state.index.get(id);
  if (!map || !found) return null;
  return map.boxes.get(found.key) || map.boxes.get(YggPick.foldOf(found, map.plan.stages)) || null;
}

// showPlace shows #go-place while the run has a place on the map, with the word YggWatch.place gives and a name that
// says which node, and keeps the place in view as the part above says: first is true when the run's map was drawn.
function showPlace(first) {
  var run = state.run, button = byId('go-place'), place = placeOf();
  if (!run) return;
  button.hidden = !place;
  if (!place) {
    run.place = '';
    return;
  }
  var go = YggWatch.place(run.view).go, left = run.place && run.place !== place.id ? boxOf(run.place) : null;
  writeOnce(button, go);
  button.setAttribute('aria-label', go + ' ' + place.id + ' on the map');
  var follow = first || (left !== null && seen(left));
  run.place = place.id;
  if (follow && place.box) bring(place.box, FOCUS_ROOM);
  if (first && place.box) centre(place.box, FOCUS_ROOM); // a run's map opens with its place in the middle
}

// goToPlace is the button #go-place: it picks the node the run is at, as a button of the fields picks one, and puts
// its box in the middle of what is seen.
function goToPlace() {
  var place = placeOf();
  if (place) pickFrom(place.id);
  var box = place && state.map && state.map.boxes.get(state.picked);
  if (box) centre(box, FOCUS_ROOM);
}

// layoutOf gives the layout of a view with nothing closed, or null for a view the layout trips on.
function layoutOf(view) {
  try {
    return YggLayout.layout(view);
  } catch (e) {
    return null;
  }
}

// showNoRunMap says that the pack the run pinned gives no map: the notice gives the reader's words.
function showNoRunMap(pack) {
  state.view = null;
  byId('pack-name').textContent = pack.name;
  byId('pack-version').textContent = pack.version;
  showFile('', '', 'The pack the run pinned gives no file to show.');
  noMap('There is no map: the pack the run pinned is ' + pack.state + '. The notice above says why.');
  say([]);
}

// showPackNotice writes #run-notice: that the pack changed since the run started, with what changed, or that it is
// gone or refused, with the reader's words. A pack that is the same has no notice. The area is a status, which a
// screen reader says when it is written, so it is written only when its words change.
function showPackNotice(pack) {
  var area = byId('run-notice'), parts = [];
  if (pack.state === 'changed') {
    parts = [make('p', '', 'The pack changed since the run started. The map shows it as it is now.'), make('p', 'caption', pack.error || '')];
  } else if (pack.state === 'missing' || pack.state === 'refused') {
    parts = [make('p', 'problem', 'The pack the run pinned is ' + pack.state + ', so there is no map.'), make('p', 'caption', pack.error || '')];
  }
  var words = parts.map(function (p) { return p.textContent; }).join('');
  if (area.textContent === words) return; // a status that is written again is said again: it is written when it changes
  area.replaceChildren.apply(area, parts);
}

// part of a line of the top: words, with a class.
function topPart(className, text) { return { className: className, text: text }; }

// showLine writes the parts that have words in a line, with a dot between two.
function showLine(place, parts) {
  var all = [];
  parts.forEach(function (p) {
    if (!p.text) return;
    if (all.length > 0) all.push(' · ');
    all.push(make('span', p.className, p.text));
  });
  place.replaceChildren.apply(place, all);
}

// showTop writes the top line of the open run at now, from YggWatch.top: the run's state first, then the run, its
// graph, its times, the spend and the time since its last line; under them the stage, the tasks and what the asking
// does; and while the run waits at a gate, the band that says so with the commands that answer it, in place of the
// sentence of the gate (showWaits). The state word, the tab's title and what a screen reader says (#run-said, a
// status) are written only when their words change: they hold no time, so a second that passes writes none of them,
// and the status is said once for each change of the state.
function showTop(now) {
  var run = state.run;
  if (!run || !run.view) return;
  var top = YggWatch.top(run.view, run.plan, now);
  writeOnce(byId('run-state'), top.now);
  showSerpent(run.view.run.state);
  showLine(byId('run-line'), [topPart('run-id', top.run), topPart('', top.graph), topPart('', top.time), topPart('', top.spend),
    topPart(top.stale ? 'stale' : '', top.last)]);
  byId('run-line').prepend(' · ');
  showLine(byId('run-stage'), [topPart('', top.stage), topPart('', top.tasks), topPart('caption', run.updated ? YggWatch.updated(run.updated, now) : '')]);
  byId('run-outcome').hidden = !top.outcome;
  writeOnce(byId('outcome-words'), top.outcome);
  note(byId('run-why'), top.waits ? top.besides : top.why);
  var since = YggWatch.since(run.view, run.since, now);
  if (byId('run-since').textContent !== since) note(byId('run-since'), since);
  showWaits(top);
  writeTitle(top.title);
  writeOnce(byId('run-said'), top.said);
}

// showSerpent shows the run's serpent before its state word (DESIGN.md, The Serpent Rule): open, or closed when the
// run is done (serpentOf), and the run's state in its data-state, which page.css colours it by. The word beside it
// says the state too, so neither the colour nor the shape tells it alone. It writes only when the state changes.
function showSerpent(s) {
  var serpent = runSerpent();
  if (serpent.dataset.state === s) return;
  serpent.dataset.state = s;
  serpent.firstElementChild.setAttribute('d', serpentOf(s));
}

// runSerpent is the <svg> of the run's serpent, of SERPENT_BOX, in .run-now right before #run-state: made the first
// time it is asked for as the waiting badge is, from the map's start, since page.html holds one <svg> only. It is for
// the eye: the state word carries the meaning, so a screen reader skips it.
function runSerpent() {
  var word = byId('run-state'), serpent = word.previousElementSibling;
  if (serpent) return serpent;
  serpent = mapStart().cloneNode(false);
  serpent.setAttribute('class', 'run-serpent');
  serpent.setAttribute('viewBox', '0 0 ' + SERPENT_BOX + ' ' + SERPENT_BOX);
  serpent.setAttribute('width', SERPENT_BOX);
  serpent.setAttribute('height', SERPENT_BOX);
  serpent.setAttribute('aria-hidden', 'true');
  serpent.removeAttribute('role');
  serpent.append(draw('path'));
  word.before(serpent);
  return serpent;
}

// writeOnce writes text into place unless place holds it already: a status written again is said again.
function writeOnce(place, text) {
  if (place.textContent !== text) place.textContent = text;
}

// writeTitle writes the tab's title: the text of the page's <title>.
function writeTitle(text) {
  writeOnce(document.head.querySelector('title'), text);
}

// showWaits shows the band of a run that waits at a gate (#run-waits): where it waits for the person who reads the
// page, and the commands that answer it, ygg approve and ygg reject, as YggWatch.top gives them. The band is hidden
// when the run waits at no gate.
function showWaits(top) {
  var gate = YggWatch.gate(state.run.view);
  byId('run-waits').hidden = !top.waits;
  writeOnce(byId('waits-words'), top.waits);
  writeBand(byId('waits-why'), gate.why ? 'Why: ' + gate.why + '.' : '');
  var decides = YggWatch.decision(state.run.view); // what the person decides on: the file's verdict, else what ran
  writeBand(byId('waits-decides'), decides.items.length > 0 ? decides.lead + ': ' + decides.items.join('; ') + (decides.more > 0 ? '; and ' + decides.more + ' more' : '') + '.' : '');
  writeOnce(byId('answer-approve'), top.answers[0] || '');
  writeOnce(byId('approve-does'), top.answers.length > 0 ? 'lets the run go on.' : '');
  writeOnce(byId('answer-reject'), top.answers[1] || '');
  writeOnce(byId('reject-does'), gate.rejects ? 'runs ' + gate.rejects + ' again, with your reason.' : top.answers.length > 0 ? 'stops it here, with your reason.' : '');
  byId('gate-read').hidden = !gate.file;
}

// writeBand writes a line of the band, and hides it with no words.
function writeBand(place, text) {
  writeOnce(place, text);
  place.hidden = !text;
}

// tick shows the top line, the marks on the map and the tables again, once a second, from the page's clock: a time
// that still runs goes on between two answers.
function tick() {
  var room = roomOfTop();
  showTop(Date.now());
  showMarks(Date.now(), false);
  showTables(Date.now());
  if (roomOfTop() !== room) fitAgain(); // a line of the top that wraps now changes the map's area
}

// ---- The tables of a run (watch spec §3.10)
//
// In the run mode the side panel has a third text, the run's (#run-text, chosen with #show-run, and chosen and opened
// when a run opens): the gate that waits for a person (#waiting), what runs now (#run-sessions), the tasks
// (#run-tasks) and the items of each fanout (#run-items). The fields of a node picked on the map have the table of its
// runs under them (showFields), and the names the map has no place for are a table under the map (#unplaced).
//
// watch.js gives every row (YggWatch.rows): a list of { key, value }, and every value is text. Most of it is the
// run's, from agents and the ledger: a name, a title, a note, a reason. The page writes each value with textContent,
// whatever it holds, and so the gate's text, a line for each of its lines (spec §3.10). A table is a <table> with its
// name as its caption and the keys as its head; it takes the focus (tabindex 0), so the keys reach each one and
// scroll to it. A row of the tasks table holds a button, the task's slug, that picks the task (pickTask) with a click,
// Enter or Space, and says whether it is picked (aria-pressed); a press on the task picked picks none, which shows the
// task that is doing. The tables are written after each answer and once a second, as the marks are, so the times that
// run go on, and when a task or a node is picked. A table keeps its elements while its rows keep their keys and their
// number, and only a text that changed is written: a button keeps the focus, and a table read with a screen reader is
// not written again under it each second.

// runRows gives the rows of a table of the open run at now, from its last view with the task picked: what is tasks,
// sessions, unplaced, items of the fanout id, or runs of the node id.
function runRows(what, now, id) {
  return YggWatch.rows(state.run.view, what, now, id, state.run.task);
}

// fillTable writes rows into the table in place, whose caption is name: with no row, one line that says empty. With
// picks, the first value of a row is a task's slug, and its cell holds the button that picks the task.
function fillTable(place, name, rows, empty, picks) {
  var table = place.querySelector('table');
  if (!table) {
    table = make('table', 'run-table');
    table.tabIndex = 0; // every table is reached with Tab
    table.append(make('caption', ''), make('thead'), make('tbody'));
    place.replaceChildren(table);
  }
  if (table.caption.textContent !== name) table.caption.textContent = name;
  var keys = rows.length > 0 ? rows[0].map(function (c) { return c.key; }) : [], head = table.tHead, body = table.tBodies[0];
  if (head.dataset.keys !== keys.join('\n')) {
    head.dataset.keys = keys.join('\n');
    if (keys.length > 0) head.replaceChildren(headRow(keys));
    else head.replaceChildren();
    body.replaceChildren();
  }
  if (rows.length === 0) {
    if (body.textContent !== empty || body.rows.length !== 1) body.replaceChildren(emptyRow(empty));
    return;
  }
  while (body.rows.length > rows.length) body.lastElementChild.remove();
  while (body.rows.length < rows.length) body.append(tableRow(keys.length, picks));
  rows.forEach(function (row, i) {
    row.forEach(function (c, j) {
      var cell = body.rows[i].cells[j], at = picks && j === 0 ? cell.firstElementChild : cell;
      if (at.textContent !== c.value) at.textContent = c.value; // a value of the run is text, whatever it holds
    });
    if (picks) markTask(body.rows[i].cells[0].firstElementChild, row[0].value);
  });
}

// headRow is the head of a table: a cell for each key, which names its column.
function headRow(keys) {
  var line = make('tr');
  keys.forEach(function (key) {
    var cell = make('th', '', key);
    cell.setAttribute('scope', 'col');
    line.append(cell);
  });
  return line;
}

// emptyRow is the one line of a table with no row: it says so.
function emptyRow(empty) {
  var line = make('tr'), cell = make('td', 'hint', empty);
  line.append(cell);
  return line;
}

// tableRow is a row of n empty cells; with picks, the first holds the button that picks the row's task.
function tableRow(n, picks) {
  var line = make('tr');
  for (var j = 0; j < n; j++) line.append(make('td'));
  if (!picks) return line;
  var button = make('button', 'id');
  button.type = 'button';
  button.addEventListener('click', function () { pickTask(button.dataset.task === state.run.task ? '' : button.dataset.task); });
  line.cells[0].append(button);
  return line;
}

// markTask gives the button of a row of the tasks table its task, and says whether that task is the one picked.
function markTask(button, slug) {
  button.dataset.task = slug;
  button.setAttribute('aria-pressed', state.run.task === slug ? 'true' : 'false');
}

// showTables writes the tables of the open run at now, from its last view: what runs now, the tasks, the items of each
// fanout, the names with no place, and the runs of what is picked. It writes nothing before a first view came. The
// tasks table and the table of the names with no place are shown only when they have a row.
function showTables(now) {
  var run = state.run;
  if (!run || !run.view) return;
  fillTable(byId('run-sessions'), 'Running now', runRows('sessions', now, ''), 'No session runs now.', false);
  var tasks = runRows('tasks', now, '');
  byId('run-tasks').hidden = tasks.length === 0;
  fillTable(byId('run-tasks'), 'Tasks', tasks, '', true);
  markWaiting(byId('run-tasks'), YggWatch.waitingTask(run.view));
  var gates = runRows('gates', now, '');
  byId('run-answers').hidden = gates.length === 0;
  fillTable(byId('run-answers'), 'Gates', gates, '', false);
  showItems(now);
  var unplaced = runRows('unplaced', now, '');
  byId('unplaced').hidden = unplaced.length === 0;
  fillTable(byId('unplaced'), 'Names the map has no place for, with their lines of the ledger', unplaced, '', false);
  showPicked(now);
}

// markWaiting gives the status of the task whose gate the run waits at (slug) the waiting badge of the map, the
// One Lever's orange, and takes it from any other row. Its words, "waiting for you", come with the rows.
function markWaiting(place, slug) {
  var body = place.querySelector('tbody');
  if (!body) return;
  Array.from(body.rows).forEach(function (line) {
    var button = line.cells[0] && line.cells[0].firstElementChild, cell = line.cells[2];
    if (!button || !cell) return;
    var waits = slug !== '' && button.dataset.task === slug, badge = cell.querySelector('svg');
    cell.classList.toggle('waits', waits);
    if (waits && !badge) cell.prepend(waitingBadge());
    if (!waits && badge) badge.remove();
  });
}

// waitingBadge is the glyph of a waiting mark, as the map draws it, for a line of text.
function waitingBadge() {
  var svg = mapStart().cloneNode(false);
  svg.setAttribute('class', 'run-mark state-waiting cell-badge');
  svg.setAttribute('viewBox', '0 0 ' + GLYPH + ' ' + GLYPH);
  svg.setAttribute('width', GLYPH);
  svg.setAttribute('height', GLYPH);
  svg.setAttribute('aria-hidden', 'true');
  var shapes = glyphOf(svg, 0, 0, 1);
  shapes.glyph.setAttribute('d', GLYPHS.waiting);
  return svg;
}

// showItems writes a table of the items of each fanout of the run into #run-items, in the order of the view's nodes.
function showItems(now) {
  var area = byId('run-items'), fanouts = state.run.view.nodes.filter(function (n) { return n.items; });
  while (area.children.length > fanouts.length) area.lastElementChild.remove();
  while (area.children.length < fanouts.length) area.append(make('div', 'run-table-place'));
  fanouts.forEach(function (n, i) {
    fillTable(area.children[i], 'Items of ' + n.id, runRows('items', now, n.id), 'It has no item yet.', false);
  });
}

// showPicked writes the table of the runs of the node picked on the map, under its fields, at now. With no run, it
// says what YggWatch.noRuns says: a body node of a foreach with no task shown asks for a task to be picked.
function showPicked(now) {
  var run = state.run;
  if (!run || !run.view || !run.picked) return;
  fillTable(run.picked.place, 'Runs of ' + run.picked.id, runRows('runs', now, run.picked.id), YggWatch.noRuns(run.view, run.picked.id, run.task), false);
}

// showGate writes the gate the run waits at into the run's text: where it waits, the name of its file, and the file's
// text as text, a line for each of its lines; in the place of the text, why there is none. The lines are written again
// only when the gate or its text changed, so a person who reads them keeps their place. With no gate that waits, the
// run's text says so.
function showGate(waiting) {
  var run = state.run, said = (run.view ? run.view.run.state : '') + '\n' + (waiting ? [waiting.node, waiting.task || '', waiting.file, waiting.text || '', waiting.error || ''].join('\n') : '');
  if (run.gate === said) return;
  run.gate = said;
  byId('waiting').hidden = !waiting;
  note(byId('not-waiting'), waiting ? '' : run.view && run.view.run.state === 'done' ? 'Done. Nothing waits for you.' : 'Nothing waits for you.');
  if (!waiting) return;
  byId('gate-where').textContent = 'It waits for a person at ' + waiting.node + (waiting.task ? ', in the task ' + waiting.task : '') + '.';
  byId('gate-file').textContent = waiting.file;
  byId('gate-lines').replaceChildren(lineList(waiting.text || ''));
  var place = byId('gate-note');
  place.className = waiting.error ? 'problem' : 'hint';
  note(place, waiting.error ? 'There is no text to show. ' + sentence(waiting.error) : waiting.text ? '' : 'The file of the gate is empty.');
}

// forgetTables empties the tables and the gate of the run before, as a run opens.
function forgetTables() {
  byId('run-sessions').replaceChildren();
  byId('run-tasks').replaceChildren();
  byId('run-answers').replaceChildren();
  byId('run-answers').hidden = true;
  byId('run-items').replaceChildren();
  byId('unplaced').replaceChildren();
  byId('unplaced').hidden = true;
  byId('waiting').hidden = true;
  byId('gate-lines').replaceChildren();
  note(byId('not-waiting'), '');
  note(byId('run-ledger'), '');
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

// openPack opens a pack by its name, and leaves the run mode. The prompt opened last was of the pack before: it is
// forgotten.
function openPack(name) {
  quitRun();
  state.pack = name;
  forgetPrompt();
  markOpen();
  return load();
}

function listen() {
  byId('packs-toggle').addEventListener('click', function () {
    togglePanel(byId('packs'), byId('packs-toggle'));
    if (!byId('packs').hidden && state.runs) listRuns(); // a list that opens is of now
  });
  byId('file-toggle').addEventListener('click', function () {
    togglePanel(byId('file'), byId('file-toggle'));
    reveal(); // a file that opens shows the lines of what is picked
  });
  byId('legend-toggle').addEventListener('click', function () { setLegend(byId('legend').hidden, true); });
  // Escape in the legend closes it and gives the focus back to its toggle. The legend is no dialog: nothing traps the
  // focus, and the map stays in use. The key stops here, so it does not also clear the pick.
  byId('legend').addEventListener('keydown', function (event) {
    if (event.key !== 'Escape') return;
    event.stopPropagation();
    setLegend(false, true);
    byId('legend-toggle').focus();
  });
  byId('show-graph').addEventListener('click', function () {
    chooseText('graph-text');
    reveal(); // and so does the graph file, when it comes back in place of a prompt
  });
  byId('show-prompt').addEventListener('click', function () { chooseText('prompt-text'); });
  byId('show-run').addEventListener('click', function () { chooseText('run-text'); });
  byId('realm').addEventListener('change', function (event) {
    state.realm = event.target.value;
    if (state.pack) load();
  });
  byId('mode').addEventListener('change', function (event) { chooseMode(event.target.value); });
  byId('motion-toggle').addEventListener('click', function () { setMotion(!state.motion, true); });
  byId('zoom-out').addEventListener('click', function () { zoomBy(1 / YggPick.ZOOM_STEP); });
  byId('zoom-in').addEventListener('click', function () { zoomBy(YggPick.ZOOM_STEP); });
  byId('zoom-fit').addEventListener('click', fitToArea);
  window.addEventListener('resize', fitAgain);
  byId('level-toggle').addEventListener('click', function () {
    var word = byId('level-toggle').dataset.word;
    showLevel(word === 'overview');
  });
  byId('run-leave').addEventListener('click', leaveRun);
  byId('gate-read').addEventListener('click', openGateFile);
  byId('verdict-chip').addEventListener('click', goToVerdict);
  byId('run-waits').querySelectorAll('.answer').forEach(function (code) {
    code.addEventListener('click', copied);
    code.addEventListener('copy', copied);
  });
  // The person comes back from the terminal: the page asks for the run at once (see "Coming back").
  document.addEventListener('visibilitychange', function () {
    if (document.visibilityState === 'hidden') keepSeen();
    else comeBack();
  });
  window.addEventListener('focus', askNow);
  window.addEventListener('pagehide', keepSeen);
  byId('go-place').addEventListener('click', goToPlace);
  drawEdges();
  document.querySelectorAll('.edge').forEach(function (cue) {
    cue.addEventListener('click', function () { moveToEdge(cue); });
  });
  byId('map').addEventListener('scroll', showEdges, { passive: true });
  new ResizeObserver(showEdges).observe(byId('map')); // a panel, the legend, the window or a top line changed its room
  window.addEventListener('hashchange', followHash); // an address with #run=<id> opens that run
  // A box that the keyboard gives the focus is brought into the map's area whole, with its outline, and so is the
  // button that closes a frame. A box the page itself gave the focus stays where it is.
  byId('map').addEventListener('focusin', function (event) {
    var box = event.target.closest('.node, .closer');
    if (box && !placing && box.matches(':focus-visible')) bring(box, FOCUS_ROOM);
  });
  // A click on the ground of the map, and Escape in the map, the fields or the verdict, pick nothing.
  byId('map').addEventListener('click', function () { pick(''); });
  byId('map').addEventListener('click', function (event) {
    if (!dragged) return;
    dragged = false;
    event.stopPropagation(); // the click that ends a drag picks nothing, not even the ground
    event.preventDefault();
  }, true);
  byId('map').addEventListener('wheel', onWheel, { passive: false });
  byId('map').addEventListener('pointerdown', dragStart);
  byId('map').addEventListener('pointermove', dragMove);
  byId('map').addEventListener('lostpointercapture', dragEnd);
  window.addEventListener('pointerup', dragEnd); // wherever the button is let go
  window.addEventListener('pointercancel', dragEnd);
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
// could not be listed, since the list is where the page says so. It reads the list of the project's runs, and opens
// the run the address names after #run=, as the command prints it for --run.
async function start() {
  listen();
  byId('mode').querySelectorAll('input').forEach(function (input) { input.checked = input.value === savedMode(); });
  showLevelWord();
  byId('zoom-fit').setAttribute('aria-label', YggPick.fitWords());
  setFit(savedFit(), false); // before the first map is drawn, so that it is drawn fitted
  setMotion(savedMotion(), false);
  var asked = [askStore(), askView(NAMED, ''), askRuns()];
  var store = await asked[0];
  var first = await asked[1];
  var viewed = false, named = hashRun();
  if (first.status === 404) {
    showNoPack();
  } else {
    state.hasNamed = first.status !== 0;
    state.pack = state.hasNamed ? NAMED : '';
    viewed = showAnswer(first);
  }
  showStore(store);
  showLegend(state.store);
  setLegend(savedLegend(), false);
  showRuns(await asked[2]);
  if (named) openRun(named);
  showPanel(byId('packs'), byId('packs-toggle'), (!viewed && !named) || !byId('store-error').hidden);
  setInterval(tick, TICK);
  setTimeout(runsTick, RUNS_PACE);
}

document.addEventListener('DOMContentLoaded', start);
