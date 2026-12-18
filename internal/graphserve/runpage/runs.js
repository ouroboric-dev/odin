// The rules of the run list of the new run view: which group a run is in, the counts of the bar, the title of the tab,
// the words of a row and the colour of its mark. It draws nothing and knows nothing of the browser; page.js draws from
// what it gives.
//
//   YggRuns.groupOf(entry)        ->  "need", "failed", "running", "paused" or "done"
//   YggRuns.group(entries)        ->  the five groups [{ key, title, open, runs }], in this order, each run in the order
//                                     the server gave; open is whether the group starts unfolded (Done does not)
//   YggRuns.counts(groups)        ->  the bar's words: "2 need you · 1 failed", or "Nothing needs you", or "No runs"
//   YggRuns.title(groups)         ->  the tab's title: "Failed 1 · Needs you 2 · Ouroboric", or "Ouroboric"
//   YggRuns.words(entry, now)     ->  a row's second line: "waiting for you · 12m ago"
//   YggRuns.mark(entry)           ->  the serpent ring of a row: { color, closed }, color a token name (accent, crit,
//                                     text, muted, ok), closed when the run is done
//
// A run of the list (ygg.run-list/v1) has a state: running, stopped (at a gate: waiting for a person), paused,
// interrupted, unknown, failed or done. A folder the list could not read has an error and no state. A run that waits at
// a gate needs the person; one that failed, was interrupted, or cannot be read needs a look, so it is with the failed;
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
    return OF[entry.state] || 'failed';
  }

  function group(entries) {
    const out = GROUPS.map((g) => ({ key: g.key, title: g.title, open: g.open, runs: [] }));
    for (const entry of entries) out.find((g) => g.key === groupOf(entry)).runs.push(entry);
    return out;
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

  function words(entry, now) {
    if (entry.error) return entry.error;
    const word = WORDS[entry.state] || String(entry.state);
    const when = entry.updated ? at(entry.updated) : NaN;
    if (Number.isNaN(when)) return word;
    return word + ' · ' + span(Number(now) - when) + ' ago';
  }

  function mark(entry) {
    const key = groupOf(entry);
    return { color: COLOR[key], closed: key === 'done' };
  }

  return { groupOf: groupOf, group: group, counts: counts, title: title, words: words, mark: mark };
})();
