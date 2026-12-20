// The dashboard's landing page: the operator's workspaces, each a row with its running and total runs that leads to
// the workspace's run page. It reads api/workspaces every 15 seconds, as the run page reads its list while nothing
// runs, writes nothing but text, and draws what YggWorkspaces (workspaces.js) says.
//
//   #counts      the bar's words: the runs of every workspace, "3 running · 12 total"
//   #workspaces  one row per workspace: its name, "1 running · 4 total", and the link to <name>/runs/
//   #empty       how to make a workspace, while the list holds none
//   #note        why the list is not there, when it is not
(function () {
  'use strict';
  var PACE = 15000;
  var NO_STORE = { cache: 'no-store' };

  function byId(id) { return document.getElementById(id); }
  function make(tag, cls, text) {
    var el = document.createElement(tag);
    if (cls) el.className = cls;
    if (text !== undefined) el.textContent = text;
    return el;
  }

  function row(r) {
    var item = make('li'), link = make('a', r.unassigned ? 'ws unassigned' : 'ws');
    link.setAttribute('href', r.href);
    var head = make('span', 'head');
    head.append(make('span', 'name', r.name));
    if (r.unassigned) head.append(make('span', 'what', 'the runs of no workspace'));
    link.append(head, make('span', 'words', r.words), byId('chevron').content.firstElementChild.cloneNode(true));
    item.append(link);
    return item;
  }

  function note(words) {
    var el = byId('note');
    el.textContent = words;
    el.hidden = words === '';
  }

  // show draws the rows, and keeps the focus on the row that had it.
  function show(doc) {
    var rows = YggWorkspaces.rows(doc);
    if (rows === null) {
      note('The workspaces could not be listed: the server answered with something that is not a list.');
      return;
    }
    note('');
    var area = byId('workspaces');
    var focused = area.contains(document.activeElement) ? document.activeElement.getAttribute('href') : null;
    area.replaceChildren.apply(area, rows.map(row));
    byId('counts').textContent = YggWorkspaces.bar(doc.workspaces);
    byId('empty').hidden = rows.some(function (r) { return !r.unassigned; });
    if (focused) {
      var back = Array.prototype.find.call(area.querySelectorAll('a.ws'), function (a) { return a.getAttribute('href') === focused; });
      if (back) back.focus();
    }
  }

  async function list() {
    var res;
    try {
      res = await fetch('api/workspaces', NO_STORE);
    } catch (e) {
      note('The workspaces could not be listed. ' + e.message);
      return;
    }
    var doc;
    try { doc = await res.json(); } catch (e) { doc = null; }
    if (res.status !== 200) {
      note('The workspaces could not be listed. ' + (doc && typeof doc.error === 'string' ? doc.error : 'The server answered ' + res.status + '.'));
      return;
    }
    show(doc);
  }

  async function tick() {
    try { await list(); } catch (e) { note('The workspaces could not be listed. ' + e); }
    setTimeout(tick, PACE);
  }
  tick();
})();
