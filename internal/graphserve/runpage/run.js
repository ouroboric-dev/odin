// The rules of the panel of a run in the new run view: the state word and the line of the top, the stages and tasks of
// the table, its time, its rounds, its folds, and the words of the decision. It draws nothing and knows nothing of the
// browser; detail.js draws from what it gives. The cases are in testdata/runpage/run.test.js.
//
//   YggRun.stateWord(head, waiting)   ->  the state word of the top: "Waiting for you", "Running", "Failed"...
//   YggRun.line(head, now)            ->  "id · graph version · mode · elapsed", and the run's error when it has one
//   YggRun.rows(doc, view, now)       ->  { rows, total }: the rows of the table, parents first, and the Total row
//   YggRun.visible(rows, folds)       ->  the rows to show: those with every parent above open
//   YggRun.isOpen(row, folds)         ->  whether a row is open: a person's choice, else the row's own start
//   YggRun.setAll(rows, open)         ->  the folds that Expand all and Collapse all set
//   YggRun.mark(state)                ->  the serpent ring of a state: { color, closed }, as the run list has it
//   YggRun.allShut(rows, folds)       ->  whether every fold is closed: the one button then expands, else it collapses
//   YggRun.canReject(reason), notice(), fileText(waiting)   ->  the words of the decision
//   YggRun.stages(view)               ->  the stages of the view, by the rule below
//
// doc is api/run (ygg.run-view/v1) and view is api/view?run= (ygg.graph-view/v1), which gives the order of the top
// level and what the run view lacks: the kind of a node and what a frame holds. Without the view the rows are the
// run's nodes, in its order, and the tasks come last.
//
// Stages are not in the contract. The rule is the old page's, in page/layout.js ("Stages"), worked out here on the top
// level of the view alone:
//   - A cell that reviews a cell before it in the row joins that cell's column; every other cell starts one.
//   - Each top-level gate, in the view's order, looks back to the node its first reruns ref names. When that node is
//     no top-level node before the gate, or its column comes after the gate's, the gate makes no stage.
//   - Else, with no stage yet or with that column after the last column of the latest stage, a new stage starts at that
//     column and the gate is its gate; otherwise the gate joins the latest stage, which ends at the gate's column if
//     that is further on.
//   - A stage holds its columns up to the first column of the next stage, so a step after a gate (the publish of what
//     was approved) is in the gate's stage. The last stage ends at its last column: what follows is in no stage.
//   - Its id is the gate's id and "#stage", its name the gate's id without a "-gate" at its end.
//
// Cost is not in the contract per node or task, only for the run (run.usage), so every row has a dash for it and the
// Total row has the run's.
var YggRun = (function () {
  'use strict';

  const STATE_WORD = { stopped: 'Stopped', running: 'Running', failed: 'Failed', paused: 'Paused', interrupted: 'Interrupted', unknown: 'Unknown', done: 'Done' };
  const WORDS = { todo: 'to do', running: 'running', done: 'done', failed: 'failed', paused: 'paused', waiting: 'waiting for you', skipped: 'skipped', interrupted: 'interrupted' };
  const LOOK = ['running', 'waiting', 'failed', 'paused', 'interrupted']; // the states a row opens with
  const BOXED = ['exec', 'agent', 'merge', 'pointer', 'publish', 'tasks', 'init', 'grade', 'reviewer', 'gate', 'foreach', 'fanout', 'loop'];
  const FRAMES = ['foreach', 'fanout', 'loop'];

  // ---- Time and cost

  // at gives the milliseconds of a date-time of the server, which writes nanoseconds; a date reads milliseconds.
  function at(text) {
    return new Date(String(text).replace(/(\.\d{3})\d+/, '$1')).getTime();
  }

  // clock is the milliseconds of a time the run counted: its ms, and the time from since to now when it still runs.
  function clock(t, now) {
    if (!t) return 0;
    let ms = Number(t.ms) || 0;
    if (t.since) {
      const from = at(t.since);
      if (!Number.isNaN(from)) ms += Math.max(Number(now) - from, 0);
    }
    return ms;
  }

  function span(ms) {
    if (!(ms > 0)) return '-';
    const s = Math.floor(ms / 1000);
    if (s < 60) return s + ' s';
    const m = Math.floor(s / 60);
    if (m < 60) return m + 'm';
    const h = Math.floor(m / 60);
    if (h < 24) return h + 'h ' + String(m % 60).padStart(2, '0') + 'm';
    return Math.floor(h / 24) + 'd ' + (h % 24) + 'h';
  }

  function money(usage) {
    if (!usage || typeof usage.cost_usd !== 'number') return '-';
    return (usage.cost_estimated ? '~$' : '$') + usage.cost_usd.toFixed(2);
  }

  // ---- The top

  function stateWord(head, waiting) {
    if (head.state === 'stopped' && waiting) return 'Waiting for you';
    return STATE_WORD[head.state] || String(head.state);
  }

  function line(head, now) {
    const parts = [head.id, head.graph + ' ' + head.graph_version, head.mode];
    const elapsed = span(clock(head.time, now));
    if (elapsed !== '-') parts.push(elapsed);
    if (head.error) parts.push(head.error);
    return parts.join(' · ');
  }

  // ---- The words of a state

  function stateWords(state) { return WORDS[state] || String(state); }

  // aggregate gives the state of a group from the states of what it holds: what needs a look first, then what runs;
  // all done is done, all to do is to do, and a mix is under way, which is running.
  function aggregate(states) {
    for (const s of ['failed', 'waiting', 'interrupted', 'paused', 'running']) if (states.includes(s)) return s;
    if (states.length === 0 || states.every((s) => s === 'todo' || s === 'skipped') && states.includes('todo')) return 'todo';
    if (states.every((s) => s === 'done' || s === 'skipped')) return 'done';
    return 'running';
  }

  // ---- The stages

  function stages(view) {
    const nodes = ((view && view.nodes) || []).filter((n) => BOXED.includes(n.kind));
    const refs = (view && view.refs) || [];
    const reviews = new Map();
    for (const r of refs) {
      if (r.kind !== 'reviews') continue;
      if (!reviews.has(r.from)) reviews.set(r.from, []);
      reviews.get(r.from).push(r.to);
    }
    const columnOf = new Map(); // the id of a node: the index of its column
    let count = 0;
    for (const n of nodes) {
      const reviewed = (reviews.get(n.id) || []).find((id) => columnOf.has(id));
      columnOf.set(n.id, reviewed !== undefined ? columnOf.get(reviewed) : count++);
    }
    const at = new Map(); // the id of a node: its place in the row
    nodes.forEach((n, i) => { if (!at.has(n.id)) at.set(n.id, i); });
    const made = []; // { gate, first, last }
    nodes.forEach((gate, i) => {
      if (gate.kind !== 'gate' || at.get(gate.id) !== i) return;
      const ref = refs.find((r) => r.kind === 'reruns' && r.from === gate.id);
      const back = ref ? at.get(ref.to) : undefined;
      if (back === undefined || back >= i) return;
      const from = columnOf.get(nodes[back].id), to = columnOf.get(gate.id);
      if (from > to) return;
      const latest = made[made.length - 1];
      if (latest && from <= latest.last) latest.last = Math.max(latest.last, to);
      else made.push({ gate: gate.id, first: from, last: to });
    });
    return made.map((s, k) => {
      const end = k + 1 < made.length ? made[k + 1].first - 1 : s.last;
      const held = nodes.filter((n) => columnOf.get(n.id) >= s.first && columnOf.get(n.id) <= end).map((n) => n.id);
      const name = s.gate.endsWith('-gate') && s.gate.length > 5 ? s.gate.slice(0, -5) : s.gate;
      return { id: s.gate + '#stage', name: name, gate: s.gate, nodes: held };
    });
  }

  // ---- The rows

  function rounds(node) {
    if (!node) return 0;
    if (node.loop && node.loop.attempt > 0) return node.loop.attempt;
    return (node.runs || []).length;
  }

  function figure(n) { return n > 0 ? String(n) : '-'; }

  // stampOf says what a row depends on, as text: the id, state and last line of each node it holds. A shut row holds what is
  // under it, so its stamp changes when anything under it does.
  function stampOf(nodes) {
    return nodes.filter(Boolean).map((n) => n.id + ':' + n.state + ':' + (n.last || '') + (n.loop ? ':' + n.loop.phase + n.loop.attempt : '')).join('|');
  }

  // loopParts works out the state of the two parts of a loop that the run has no node for: the implementer and the checks. The
  // loop's phase says where an attempt stands: "implement" while the implementer's session has not finished, "ladder" once it has and the
  // checks and the reviewers judge its work. The reviewers have nodes, so a reviewer that has begun says the checks are past. A loop
  // that stopped (failed, waiting, paused, interrupted) stopped in the part that was at work. Without the loop's figures the phase is
  // unknown and the implementer is taken to be at work.
  function loopParts(loop, reviewers) {
    const s = loop ? loop.state : 'todo', phase = loop && loop.loop ? loop.loop.phase : 'implement', passed = !!(loop && loop.loop && loop.loop.passed);
    if (s === 'done' || passed) return { implementer: 'done', checks: 'done' };
    if (s === 'todo' || s === 'skipped') return { implementer: s, checks: s };
    if (phase !== 'ladder') return { implementer: s, checks: 'todo' };
    const begun = (reviewers || []).some((x) => x.state !== 'todo');
    return { implementer: 'done', checks: begun ? 'done' : s };
  }

  // rows gives the table. A row is { key, parent, depth, label, state, stateWords, time, cost, rounds, fold, open, stamp }.
  function rows(doc, view, now) {
    const byId = new Map((doc.nodes || []).map((n) => [n.id, n]));
    const out = [];
    function add(r) {
      out.push(Object.assign({ cost: '-', fold: false, stamp: '' }, r, { stateWords: stateWords(r.state), open: false }));
      const row = out[out.length - 1];
      row.open = row.fold && LOOK.includes(row.state);
      return row;
    }
    // reviewersOf gives the nodes of a loop's reviewers that a list holds: they are named loop-reviewer.
    function reviewersOf(loopId, list) {
      return (loopReviewers.get(loopId) || []).map((rid) => ({ rid: rid, node: list.find((x) => x.id === loopId + '-' + rid) })).filter((x) => x.node);
    }
    // loopRows adds the reviewers of a loop under its row, which then folds: they run side by side, one row each.
    function loopRows(key, depth, loop, revs) {
      const parts = loopParts(loop, revs.map((x) => x.node));
      for (const name of ['implementer', 'checks']) {
        add({ key: key + '/' + name, parent: key, depth: depth, label: name, state: parts[name], time: '-', rounds: figure(rounds(loop)), stamp: stampOf([loop]) });
      }
      for (const x of revs) {
        add({ key: key + '/' + x.rid, parent: key, depth: depth, label: x.rid, state: x.node.state, time: span(clock(x.node.time, now)), rounds: figure(rounds(x.node)), stamp: stampOf([x.node]) });
      }
    }
    function nodeRow(id, parent, depth, label) {
      const n = byId.get(id);
      const revs = reviewersOf(id, doc.nodes || []), isLoop = loops.has(id);
      add({ key: id, parent: parent, depth: depth, label: label || id, state: n ? n.state : 'todo', time: span(clock(n && n.time, now)), rounds: figure(rounds(n)), fold: isLoop, stamp: stampOf([n].concat(revs.map((x) => x.node))) });
      if (isLoop) loopRows(id, depth + 1, n, revs);
    }

    const viewNodes = (view && view.nodes) || [];
    const reviewerKeys = new Set(); // what a loop's reviewers are called in a task: not steps of their own
    const loops = new Set();
    const loopReviewers = new Map(); // the id of a loop: the ids of its reviewers
    function walk(list) {
      for (const n of list || []) {
        if (n.kind === 'loop') loops.add(n.id);
        if ((n.reviewers || []).length > 0) loopReviewers.set(n.id, n.reviewers.map((r) => r.id));
        for (const r of n.reviewers || []) reviewerKeys.add(n.id + '-' + r.id);
        walk(n.body);
      }
    }
    walk(viewNodes);

    // The tasks go under the frame that holds their steps; one that no frame holds goes under the first frame.
    const tasks = doc.tasks || [];
    const frames = viewNodes.filter((n) => FRAMES.includes(n.kind));
    const under = new Map(); // the id of a frame: its tasks
    const loose = [];
    for (const t of tasks) {
      const first = ((t.nodes || [])[0] || {}).id;
      const frame = frames.find((f) => (f.body || []).some((b) => b.id === first)) || frames.find((f) => f.kind === 'foreach');
      if (!frame) { loose.push(t); continue; }
      if (!under.has(frame.id)) under.set(frame.id, []);
      under.get(frame.id).push(t);
    }

    function taskRows(t, parent, depth) {
      const key = 'task:' + t.id;
      const steps = (t.nodes || []).filter((n) => !reviewerKeys.has(n.id));
      const state = t.status === 'blocked' ? 'blocked' : t.status === 'done' ? 'done' : aggregate(steps.map((n) => n.state));
      const most = Math.max(0, ...steps.map(rounds));
      add({ key: key, parent: parent, depth: depth, label: t.id + (t.title ? ' · ' + t.title : ''), state: state, time: span(clock(t.time, now)), rounds: figure(most), fold: steps.length > 0, stamp: stampOf(t.nodes || []) });
      for (const n of steps) {
        const revs = reviewersOf(n.id, t.nodes || []);
        const isLoop = loops.has(n.id);
        add({ key: key + '/' + n.id, parent: key, depth: depth + 1, label: n.id + (isLoop ? ' · loop' : ''), state: n.state, time: span(clock(n.time, now)), rounds: figure(rounds(n)), fold: isLoop, stamp: stampOf([n].concat(revs.map((x) => x.node))) });
        if (isLoop) loopRows(key + '/' + n.id, depth + 2, n, revs);
      }
    }

    function topNode(id) {
      const mine = under.get(id) || [];
      if (mine.length === 0) { nodeRow(id, '', 0); return; }
      const n = byId.get(id);
      add({ key: id, parent: '', depth: 0, label: id, state: n ? n.state : 'todo', time: span(clock(n && n.time, now)), rounds: '-', fold: true, stamp: stampOf([n].concat(...mine.map((t) => t.nodes || []))) });
      for (const t of mine) taskRows(t, id, 1);
    }

    if (!view) {
      for (const n of doc.nodes || []) nodeRow(n.id, '', 0);
    } else {
      const staged = stages(view);
      const of = new Map(); // the id of a node: its stage
      for (const s of staged) for (const id of s.nodes) of.set(id, s);
      const done = new Set();
      for (const n of viewNodes) {
        const s = of.get(n.id);
        if (!s) {
          if (BOXED.includes(n.kind)) topNode(n.id);
          continue;
        }
        if (done.has(s.id)) continue;
        done.add(s.id);
        const held = s.nodes.map((id) => byId.get(id));
        const state = aggregate(held.map((x) => (x ? x.state : 'todo')));
        const ms = held.reduce((sum, x) => sum + clock(x && x.time, now), 0);
        add({ key: s.id, parent: '', depth: 0, label: s.name, state: state, time: span(ms), rounds: figure(Math.max(0, ...held.map(rounds))), fold: true, stamp: stampOf(held) });
        for (const id of s.nodes) nodeRow(id, s.id, 1);
      }
    }
    for (const t of loose) taskRows(t, '', 0);

    return { rows: out, total: { time: span(clock(doc.run && doc.run.time, now)), cost: money(doc.run && doc.run.usage) } };
  }

  // ---- The serpent of a row
  // stamps gives each row's stamp and state by key; changed gives the keys whose stamp is new since prev and whose row is running
  // now: those rings turn once. The first read (no prev) and a row not seen before turn nothing.
  function stamps(all) {
    const out = {};
    for (const r of all) out[r.key] = { stamp: r.stamp, state: r.state };
    return out;
  }

  function changed(prev, next) {
    if (!prev) return [];
    return Object.keys(next).filter((k) => k in prev && prev[k].stamp !== next[k].stamp && next[k].state === 'running');
  }

  // ringShown: a row that is open gives its ring to the rows under it, so its own is gone; a shut row, or one with nothing to
  // fold, keeps it.
  function ringShown(row, folds) {
    return !(row.fold && isOpen(row, folds));
  }

  // ---- Folds

  function isOpen(row, folds) {
    return Object.prototype.hasOwnProperty.call(folds, row.key) ? folds[row.key] : row.open;
  }

  function visible(all, folds) {
    const byKey = new Map(all.map((r) => [r.key, r]));
    function shown(r) {
      for (let p = byKey.get(r.parent); p; p = byKey.get(p.parent)) if (!isOpen(p, folds)) return false;
      return true;
    }
    return all.filter(shown);
  }

  function setAll(all, open) {
    const folds = {};
    for (const r of all) if (r.fold) folds[r.key] = open;
    return folds;
  }

  // allShut: every fold of the table is closed, so its one button offers to expand; else it offers to collapse. A table
  // with no fold has nothing shut.
  function allShut(all, folds) {
    const foldable = all.filter((r) => r.fold);
    return foldable.length > 0 && foldable.every((r) => !isOpen(r, folds));
  }

  // mark is the serpent ring of a row's state, as the run list draws it: a colour token, and closed when there is no more to
  // do. The words of the state are its tooltip.
  const RING = {
    done: { color: 'ok', closed: true }, waiting: { color: 'accent', closed: false }, running: { color: 'text', closed: false },
    failed: { color: 'crit', closed: false }, blocked: { color: 'crit', closed: false }, interrupted: { color: 'crit', closed: false },
    paused: { color: 'muted', closed: false }, todo: { color: 'muted', closed: false }, skipped: { color: 'muted', closed: true },
  };

  function mark(state) { return Object.assign({}, RING[state] || RING.todo); }


  // ---- The decision

  function canReject(reason) { return typeof reason === 'string' && reason.trim() !== ''; }

  function notice() {
    return 'This server cannot take your answer yet. Nothing was sent. Answer from the terminal, with ygg approve or ygg reject.';
  }

  // fileText is what the gate's file dialog shows: the file's text, or why there is none.
  function fileText(waiting) {
    if (waiting.text) return waiting.text;
    if (waiting.error) return 'The file ' + waiting.file + ' could not be read: ' + waiting.error;
    return 'The file ' + waiting.file + ' has no text.';
  }

  return { stateWord: stateWord, line: line, rows: rows, visible: visible, isOpen: isOpen, setAll: setAll, allShut: allShut, mark: mark, loopParts: loopParts, stamps: stamps, changed: changed, ringShown: ringShown, canReject: canReject, notice: notice, fileText: fileText, stages: stages, span: span, clock: clock, money: money, stateWords: stateWords, aggregate: aggregate };
})();
