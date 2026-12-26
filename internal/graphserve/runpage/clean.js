// The rules and the requests of the delete of a run (run-cleaning spec §3.5): the three levels and their words, the
// words of a refusal, the size, when the confirm may be pressed, and the dashboard's three routes. It draws nothing;
// page.js draws the dialog from what it gives. Every request takes the fetch to use, so a test can give its own.
//
//   YggClean.levels                        [{ key, name, words }]: forget, run and clone, in this order
//   YggClean.size(bytes)                   "1.5 KiB", as ygg run rm prints a size
//   YggClean.why(reason)                   the refusal in words of the page: the run runs, unpushed work, the config, the
//                                          clone not marked disposable, another run of the clone, a run folder of the
//                                          same id, a lock that cannot be read, the documents of the umbrella's pull
//                                          request, a run in a copy, a mount in the folder; else a plain refusal
//   YggClean.unpushed(reason)              whether a refusal is for work no pull request holds: the one the person may
//                                          let go, with a tick of their own
//   YggClean.inCopy(plan)                  whether a plan is of a run in a copy
//   YggClean.boxWords(copy)                what the box of a discard says: for a run in a copy, or for one in place
//   YggClean.plan(fetch, id, level, discard) -> { kind, level, bytes, reason, discard, unpushed }: GET api/clean-plan.
//                                          With copy too, the folder that goes whole, for a run in a copy, and notes, the
//                                          lines on commits that go although their changes are held.
//                                          kind is ok, refused, error, or absent when the server has no such route (the
//                                          graph editor's: a 404 that is not the dashboard's JSON)
//   YggClean.words(phase, plan, id)        -> { lead, detail, tone }: what the dialog says
//   YggClean.offer(plan, ticked, seen)     -> { confirm: hidden | disabled | ready, box }: the confirm and the box of
//                                          unpushed work. ticked: the box is ticked now; seen: a plan of this level was
//                                          refused for unpushed work
//   YggClean.start(fetch, id, level, discard) -> { started, plan }: POST api/clean {id, level, discard_unpushed}; plan
//                                          is the refusal or the error when it did not start
//   YggClean.log(fetch, id)                -> { ok, log, ended } or { ok: false, words }: GET api/clean-log
//   YggClean.ended(log)                    whether the log's last line says how the clean ended
//   YggClean.endNote(id, log)              the list's line for a delete that ended, but not with exit 0: "" for exit 0
//   YggClean.goneNote(id, log)             the list's line for a delete whose run left the list, but that did not end with
//                                          exit 0 (a clone half removed), with the error it printed: "" for exit 0
//   YggClean.routes(fetch)                 -> true, false or null: whether the server has the delete's routes. One GET of
//                                          api/clean-log with no id, which walks nothing: the dashboard answers its JSON
//                                          404, the graph editor's server a plain one; null when the request failed
var YggClean = (function () {
  'use strict';
  var NO_STORE = { cache: 'no-store' };

  var LEVELS = [
    { key: 'forget', name: 'Forget it', words: 'Remove from the list only; files stay.' },
    { key: 'run', name: 'The run', words: "Delete the run's folder and stop its containers." },
    { key: 'clone', name: 'The whole clone', words: 'Delete the whole clone made for this run.' },
  ];

  function size(n) {
    var unit = 1024, v = Number(n) || 0;
    if (v < unit) return Math.max(v, 0) + ' B';
    var units = ['KiB', 'MiB', 'GiB', 'TiB'], i = 0;
    v /= unit;
    while (v >= unit && i < units.length - 1) { v /= unit; i++; }
    return v.toFixed(1) + ' ' + units[i];
  }

  // unpushed: every refusal of the engine for work no pull request holds names the flag that lets it go.
  function unpushed(reason) { return /--discard-unpushed/.test(String(reason)); }

  // The engine's reasons (internal/runclean), and the dashboard's own, by what they say; the reason itself is shown
  // under these words, with the command that does it in a shell when it has one.
  var WHY = [
    [/umbrella's pull request/, "The clone holds the run's documents for the umbrella's pull request, which is not open yet."],
    [/works in a copy/, 'The run works in a copy of the project, and the copy may hold work that is nowhere else.'],
    [/is a mount in/, 'Something is mounted in the folder, and a delete would take the files behind it.'],
    [/--discard-unpushed/, 'The run may have landed work that no pull request holds.'],
    [/cleaning or answering/, 'The dashboard is already cleaning or answering this run.'],
    [/is running|which is running|says running|advancing a run/, 'The run is running, or a run of its clone is: it can go once it has stopped.'],
    [/config the run ran with/, 'The dashboard cannot tell the config the run ran with, so it cannot stop its containers.'],
    [/not a disposable clone|is not <work>\/project/, 'The clone is not marked disposable: it was not made for this run alone.'],
    [/holds the run .* not in the request|of the same clone .* is refused/, 'Another run needs the clone.'],
    [/holds the same run id/, 'Another run folder has the same id, and the stop of the containers cannot tell them apart.'],
    [/container sweep cannot tell a live run/, "The run's lock cannot be read, so the stop of the containers cannot tell a live run from a stopped one."],
    [/holds folders that ygg may not empty/, 'The folder holds files that a user of a container may own, and a delete may not take them.'],
    [/symlink/, 'A link is in the way, and a delete never follows one.'],
    [/not in the index|is not a run id|more than one project|have the id/, 'The dashboard cannot tell which run this is.'],
  ];
  function why(reason) {
    var text = String(reason);
    for (var i = 0; i < WHY.length; i++) if (WHY[i][0].test(text)) return WHY[i][1];
    return 'The delete is refused.';
  }

  async function plan(fetchFn, id, level, discard) {
    var ask = discard === true;
    var url = 'api/clean-plan?id=' + encodeURIComponent(id) + '&level=' + encodeURIComponent(level) + (ask ? '&discard_unpushed=true' : '');
    var res, json = null;
    try {
      res = await fetchFn(url, NO_STORE);
    } catch (e) {
      return { kind: 'error', level: level, bytes: 0, reason: 'The plan could not be read. ' + e.message, discard: ask, unpushed: false };
    }
    try { json = await res.json(); } catch (e) { json = null; }
    var said = json && typeof json.error === 'string';
    if (absent(res.status, json)) return { kind: 'absent', level: level, bytes: 0, reason: '', discard: ask, unpushed: false };
    if (res.status !== 200 || !json || (json.decision !== 'ok' && json.decision !== 'refused') || json.level !== level) {
      return { kind: 'error', level: level, bytes: 0, reason: said ? json.error : 'The server answered ' + res.status + '.', discard: ask, unpushed: false };
    }
    var reason = typeof json.reason === 'string' ? json.reason : '';
    var refused = json.decision === 'refused';
    var p = { kind: json.decision, level: level, bytes: refused ? 0 : Number(json.bytes) || 0, reason: reason, discard: ask, unpushed: refused && unpushed(reason) };
    if (typeof json.copy === 'string' && json.copy !== '') p.copy = json.copy;
    if (Array.isArray(json.notes)) p.notes = json.notes;
    return p;
  }

  function okWords(p) {
    if (p.copy) return "Deletes the run's whole copy, with all work in it, " + size(p.bytes) + ", and stops the run's containers.";
    if (p.level === 'forget') return 'Forgets the run: it leaves the list, and its files stay.';
    if (p.level === 'clone') return 'Deletes the whole clone made for this run, ' + size(p.bytes) + ", and stops the run's containers.";
    return "Deletes the run's folder, " + size(p.bytes) + ', and stops its containers.';
  }

  function words(phase, p, id) {
    switch (phase) {
      case 'reading': return { lead: 'Reading what the delete would do.', detail: '', tone: '' };
      case 'sending': return { lead: 'Starting the delete.', detail: '', tone: '' };
      case 'cleaning': return { lead: 'Deleting. The run leaves the list once it is done.', detail: '', tone: '' };
      case 'deleted': return { lead: 'Run ' + id + ' is deleted.', detail: '', tone: 'ok' };
      case 'ended': return { lead: 'The delete ended, and the run is still listed.', detail: 'What it printed:', tone: 'refused' };
      case 'gone-badly': return { lead: 'Run ' + id + ' left the list, but its delete did not end well.', detail: 'What it printed:', tone: 'refused' };
      case 'absent': return { lead: 'This server cannot delete runs.', detail: 'ygg dashboard serve can, and so can ygg run rm in a shell.', tone: 'refused' };
    }
    if (!p) return { lead: 'Choose what to delete.', detail: '', tone: '' };
    if (p.kind === 'ok' && p.copy) {
      return { lead: okWords(p), detail: p.copy + (p.discard ? ' goes for good, also what is nowhere else.' : ' goes for good. What the run added is somewhere else too.') +
        (p.notes || []).map(function (n) { return '\n' + n + '.'; }).join(''), tone: '' };
    }
    if (p.kind === 'ok') {
      return { lead: okWords(p), detail: p.discard ? 'The work no pull request holds goes with it, for good.' : '', tone: '' };
    }
    if (p.kind === 'refused') {
      var then = p.unpushed && !p.discard ? '\nTick the box below to let that work go.' : '';
      return { lead: why(p.reason), detail: p.reason + then, tone: 'refused' };
    }
    return { lead: p.lead || 'The plan could not be read.', detail: p.reason, tone: 'refused' };
  }

  function inCopy(p) { return !!p && (!!p.copy || p.kind === 'refused' && /works in a copy/.test(p.reason)); }

  function boxWords(copy) { return copy ? 'Discard work that is nowhere else' : 'Discard work no pull request holds'; }

  function offer(p, ticked, seen) {
    var box = seen === true || ticked === true;
    if (p && p.kind === 'ok') return { confirm: p.discard === (ticked === true) ? 'ready' : 'disabled', box: box };
    if (box && (!p || p.unpushed)) return { confirm: 'disabled', box: box };
    return { confirm: 'hidden', box: box };
  }

  async function start(fetchFn, id, level, discard) {
    var body = { id: id, level: level, discard_unpushed: discard === true };
    var res, json = null;
    try {
      res = await fetchFn('api/clean', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
    } catch (e) {
      return { started: false, plan: { kind: 'error', level: level, bytes: 0, reason: e.message, discard: false, unpushed: false, lead: 'The delete was not started.' } };
    }
    if (res.status === 202) return { started: true, plan: null };
    try { json = await res.json(); } catch (e) { json = null; }
    var reason = json && typeof json.error === 'string' ? json.error : 'The server answered ' + res.status + '.';
    if (res.status === 409) {
      return { started: false, plan: { kind: 'refused', level: level, bytes: 0, reason: reason, discard: false, unpushed: unpushed(reason) } };
    }
    return { started: false, plan: { kind: 'error', level: level, bytes: 0, reason: reason, discard: false, unpushed: false, lead: 'The delete was not started.' } };
  }

  function lastLine(text) {
    var lines = String(text).split('\n').filter(function (l) { return l.trim() !== ''; });
    return lines.length > 0 ? lines[lines.length - 1] : '';
  }

  function ended(text) { return /^(exit -?\d+|ended: |start failed: )/.test(lastLine(text)); }

  function endNote(id, text) {
    var line = lastLine(text);
    if (line === 'exit 0') return '';
    return 'The delete of run ' + id + ' ended with ' + line + ': open its delete to read why.';
  }

  function goneNote(id, text) {
    var line = lastLine(text);
    if (line === 'exit 0') return '';
    var said = String(text).split('\n').filter(function (l) { return /^ygg: /.test(l); }).pop();
    return 'Run ' + id + ' left the list, but its delete ended with ' + line + (said ? ': ' + said.slice('ygg: '.length) : '.');
  }

  // absent is a 404 that is not the dashboard's own: no JSON with an error.
  function absent(status, json) { return status === 404 && !(json && typeof json.error === 'string'); }

  async function routes(fetchFn) {
    var res, json = null;
    try { res = await fetchFn('api/clean-log', NO_STORE); } catch (e) { return null; }
    try { json = await res.json(); } catch (e) { json = null; }
    return !absent(res.status, json);
  }

  async function log(fetchFn, id) {
    var res, json = null;
    try {
      res = await fetchFn('api/clean-log?id=' + encodeURIComponent(id), NO_STORE);
      json = await res.json();
    } catch (e) {
      return { ok: false, words: 'The log could not be read. ' + e.message };
    }
    if (res.status !== 200 || !json || typeof json.log !== 'string') {
      return { ok: false, words: json && typeof json.error === 'string' ? json.error : 'The server answered ' + res.status + '.' };
    }
    return { ok: true, log: json.log, ended: ended(json.log) };
  }

  return { levels: LEVELS, size: size, why: why, unpushed: unpushed, plan: plan, inCopy: inCopy, boxWords: boxWords, words: words, offer: offer, start: start, log: log, ended: ended, endNote: endNote, goneNote: goneNote, routes: routes };
})();
