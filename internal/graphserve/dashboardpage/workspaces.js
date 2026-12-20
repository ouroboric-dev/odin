// The rules of the dashboard's landing page: which workspaces are rows, where each leads and what it says. Nothing
// here reads or writes the page, so node runs its cases (testdata/dashboardpage/workspaces.test.js).
//
//   YggWorkspaces.href(name)   ->  "<name>/runs/", the workspace's run page, relative to the landing page, with the
//                                  slash the dashboard asks for; "" for a name that is no workspace
//   YggWorkspaces.counts(e)    ->  "2 running · 5 total"
//   YggWorkspaces.bar(list)    ->  the bar's words: the sums of every workspace, or "No workspaces"
//   YggWorkspaces.rows(doc)    ->  the rows of a ygg.workspace-list/v1 document, in its order, or null when it is none
var YggWorkspaces = (function () {
  'use strict';
  var NAME = /^[a-z][a-z0-9-]{0,31}$/; // schema.ValidWorkspace, and unassigned
  var UNASSIGNED = 'unassigned';      // the runs of no workspace

  // count is a number of runs as the document gives it, or 0 for anything else.
  function count(n) { return typeof n === 'number' && Number.isInteger(n) && n >= 0 ? n : 0; }

  function href(name) {
    if (typeof name !== 'string' || !NAME.test(name) || name === 'a' || name === 'api') return '';
    return name + '/runs/';
  }

  function words(running, total) { return running + ' running · ' + total + ' total'; }

  function counts(e) {
    e = e || {};
    return words(count(e.running), count(e.total));
  }

  function bar(list) {
    if (!Array.isArray(list) || list.length === 0) return 'No workspaces';
    var running = 0, total = 0;
    list.forEach(function (e) {
      running += count(e && e.running);
      total += count(e && e.total);
    });
    return words(running, total);
  }

  function rows(doc) {
    if (!doc || !Array.isArray(doc.workspaces)) return null;
    var out = [];
    doc.workspaces.forEach(function (e) {
      var link = href(e && e.name);
      if (link === '') return; // a name the dashboard never gives leads nowhere: no row
      out.push({ name: e.name, href: link, words: counts(e), unassigned: e.name === UNASSIGNED });
    });
    return out;
  }

  return { href: href, counts: counts, bar: bar, rows: rows };
})();
