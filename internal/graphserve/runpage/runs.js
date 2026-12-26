// The rules of the run list of the new run view: which group a run is in, the counts of the bar, the title of the tab,
// the words of a row and the colour of its mark. It draws nothing and knows nothing of the browser; page.js draws from
// what it gives.
//
//   YggRuns.groupOf(entry)        ->  "need", "failed", "running", "paused" or "done"
//   YggRuns.group(entries)        ->  the five groups [{ key, title, open, runs }], in this order, each group's runs
//                                     sorted by id (never by when they changed, so a run that wrote does not jump);
//                                     open is whether the group starts unfolded (Done does not)
//   YggRuns.match(entry, query)   ->  whether the lower-cased query is a substring of the entry's reference, name, title or id,
//                                     in any case; an empty query matches all
//   YggRuns.counts(groups)        ->  the bar's words: "2 need you · 1 failed", or "Nothing needs you", or "No runs"
//   YggRuns.title(groups)         ->  the tab's title: "Failed 1 · Needs you 2 · Ouroboric", or "Ouroboric"
//   YggRuns.words(entry, now, from) -> a row's second line: "waiting for you · 12m ago"; the time counts from `from` (ms)
//                                     when given, else from the entry's `updated`
//   YggRuns.since(prev, entries, now) -> { id: { updated, from } }: the clock of each row. It counts on, and starts
//                                     again at `now` (0) when the run's `updated` is new; a run met first counts from
//                                     its `updated`
//   YggRuns.mark(entry)           ->  the serpent ring of a row: { color, closed }, color a token name (accent, crit,
//                                     text, muted, ok), closed when the run is done
//   YggRuns.watchKey(entry)       ->  what the panel of a run depends on, as text: `updated`, state, live and undelivered. A run
//                                     that dies is freed of its lock with no write, so its state moves while `updated` does not
//   YggRuns.needsRead(kept, entries, id) -> the key to read the panel of run `id` for, when the list says it changed
//                                     since `kept` (the key of the last good read, "" if none); else null. Only the
//                                     run picked counts; a run not in the list, or none picked, gives null
//   YggRuns.turned(seen, entries) ->  { ids, seen }: the runs whose ring turns now, and what to remember for the next list.
//                                     A ring turns when its run, running now, has a new `updated` since the last list
//   YggRuns.dot(entries, looked)  ->  the tab's dot: "failed", "waiting", "done" or "none" (red, then orange, then green
//                                     for a run finished since `looked`, the ms of the last look; null: never looked)
//   YggRuns.icon(dot, lit)        ->  the icon file to show: the dot's own while lit, the plain favicon else
//   YggRuns.flashes(dot, hidden, motion) -> whether the dot flashes: with a dot, in a hidden tab, with motion on
//
// A run of the list (ygg.run-list/v1) has a state: running, stopped (at a gate: waiting for a person), paused,
// interrupted, unknown, failed or done. A folder the list could not read has an error and no state. A run that waits at
// a gate needs the person, and so does one that is done and whose work is not delivered (undelivered, the command that
// does it); one that failed, was interrupted, or cannot be read needs a look, so it is with the failed;
// one that is paused is neither running nor in need of a person, so it has a group of its own.
var YggRuns = (function () {
  'use strict';

  const GROUPS = [
    { key: 'need', title: 'Needs you', open: true },
    { key: 'failed', title: 'Failed', open: true },
    { key: 'running', title: 'Running', open: true },
    { key: 'paused', title: 'Paused', open: true },
    { key: 'done', title: 'Done', open: false },
  ];
  const OF = { stopped: 'need', failed: 'failed', interrupted: 'failed', unknown: 'failed', running: 'running', paused: 'paused', done: 'done' };
  const WORDS = { stopped: 'waiting for you', running: 'running', paused: 'paused', interrupted: 'interrupted', unknown: 'unknown', failed: 'failed', done: 'done' };
  const COLOR = { need: 'accent', failed: 'crit', running: 'text', paused: 'muted', done: 'ok' };

  function groupOf(entry) {
    if (entry.error) return 'failed';
    if (entry.undelivered) return 'need';
    return OF[entry.state] || 'failed';
  }

  function group(entries) {
    const out = GROUPS.map((g) => ({ key: g.key, title: g.title, open: g.open, runs: [] }));
    for (const entry of entries) out.find((g) => g.key === groupOf(entry)).runs.push(entry);
    for (const g of out) g.runs.sort((a, b) => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
    return out;
  }

  function match(entry, query) {
    const q = String(query === undefined || query === null ? '' : query).toLowerCase();
    if (q === '') return true;
    return [entry.reference, entry.name, entry.title, entry.id].some((v) => typeof v === 'string' && v.toLowerCase().includes(q));
  }

  function size(groups, key) {
    return groups.find((g) => g.key === key).runs.length;
  }

  function counts(groups) {
    const need = size(groups, 'need'), failed = size(groups, 'failed');
    const parts = [];
    if (need > 0) parts.push(need + (need === 1 ? ' needs you' : ' need you'));
    if (failed > 0) parts.push(failed + ' failed');
    if (parts.length > 0) return parts.join(' · ');
    return groups.some((g) => g.runs.length > 0) ? 'Nothing needs you' : 'No runs';
  }

  function title(groups) {
    const need = size(groups, 'need'), failed = size(groups, 'failed');
    const parts = [];
    if (failed > 0) parts.push('Failed ' + failed);
    if (need > 0) parts.push('Needs you ' + need);
    parts.push('Ouroboric');
    return parts.join(' · ');
  }

  // at gives the milliseconds of a date-time of the list. The server writes nanoseconds; a date of the browser reads
  // milliseconds.
  function at(text) {
    return new Date(String(text).replace(/(\.\d{3})\d+/, '$1')).getTime();
  }

  function span(ms) {
    const s = Math.floor(Math.max(ms, 0) / 1000);
    if (s < 60) return s + ' s';
    const m = Math.floor(s / 60);
    if (m < 60) return m + 'm';
    const h = Math.floor(m / 60);
    if (h < 24) return h + 'h ' + (m % 60) + 'm';
    return Math.floor(h / 24) + 'd ' + (h % 24) + 'h';
  }

  function words(entry, now, from) {
    if (entry.error) return entry.error;
    const word = entry.undelivered ? 'done, not delivered: ' + entry.undelivered : WORDS[entry.state] || String(entry.state);
    const when = typeof from === 'number' ? from : entry.updated ? at(entry.updated) : NaN;
    if (Number.isNaN(when)) return word;
    return word + ' · ' + span(Number(now) - when) + ' ago';
  }

  function since(prev, entries, now) {
    const next = {};
    for (const entry of entries) {
      if (entry.error || !entry.updated) continue;
      const was = prev[entry.id];
      next[entry.id] = { updated: entry.updated, from: was && was.updated === entry.updated ? was.from : was ? Number(now) : at(entry.updated) };
    }
    return next;
  }

  function watchKey(entry) {
    if (entry.error) return 'error:' + entry.error;
    return [entry.updated, entry.state, entry.live, entry.undelivered].join('|');
  }

  function needsRead(kept, entries, id) {
    if (id === '') return null;
    const entry = entries.find((e) => e.id === id);
    if (!entry) return null;
    const key = watchKey(entry);
    return key === kept ? null : key;
  }

  function mark(entry) {
    const key = groupOf(entry);
    return { color: COLOR[key], closed: entry.state === 'done' };
  }

  // turned compares each running run's `updated` with the one the last list gave. The list has no ledger line of its own,
  // and run.json's `updated` is written with the ledger's head, so a new `updated` is a new line. A run met for the first
  // time does not turn, and a run that is not running never does, though what it remembers is kept up to date.
  function turned(seen, entries) {
    const next = {}, ids = [];
    for (const entry of entries) {
      if (entry.error || !entry.updated) continue;
      next[entry.id] = entry.updated;
      if (entry.state === 'running' && entry.id in seen && seen[entry.id] !== entry.updated) ids.push(entry.id);
    }
    return { ids: ids, seen: next };
  }

  // dot gives the one dot of the tab for all the runs: a failed run first (the failed group: failed, interrupted,
  // unknown, unreadable), then a gate that waits, then a run done since the last look. A paused run has none.
  function dot(entries, looked) {
    let waiting = false, done = false;
    for (const entry of entries) {
      const key = groupOf(entry);
      if (key === 'failed') return 'failed';
      if (key === 'need') waiting = true;
      if (key === 'done' && looked !== null && entry.updated && at(entry.updated) > looked) done = true;
    }
    return waiting ? 'waiting' : done ? 'done' : 'none';
  }

  function icon(state, lit) {
    return 'a/logo/' + (lit && state !== 'none' ? 'favicon-' + state : 'favicon') + '.svg';
  }

  function flashes(state, hidden, motion) {
    return state !== 'none' && hidden === true && motion === true;
  }

  return { groupOf: groupOf, group: group, match: match, counts: counts, title: title, words: words, mark: mark, since: since, watchKey: watchKey, needsRead: needsRead, turned: turned, dot: dot, icon: icon, flashes: flashes };
})();
