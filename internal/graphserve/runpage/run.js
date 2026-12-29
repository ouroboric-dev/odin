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
//   YggRun.canReject(reason), send(fetch, id, verb, waiting, text), answerLines(doc, now), fileText(waiting)   ->  the decision
//   YggRun.waitOf(doc)                ->  { ask, steps, notes, button, go } of a stop between two parts of a plan; null at any other
//   YggRun.partsOf(doc)               ->  the parts of the plan in build order: { repository, words, mark }
//   YggRun.stages(view)               ->  the stages of the view, by the rule below
//
// doc is api/run (ygg.run-view/v1) and view is api/view?run= (ygg.graph-view/v1), which gives the order of the top
// level and what the run view lacks: the kind of a node and what a frame holds. Without the view the rows are the
// run's nodes, in its order, and the tasks come last.
//
// Stages are not in the contract. The rule is in layout.js ("Stages"), worked out here on the top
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
// Cost is the usage of a row's own node, item or task (money). A loop and a stage carry none: their row is the sum of the
// rows it holds, and nothing else; a row with no usage has a dash. The Total row has the run's usage, not the sum.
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

  // waitsUntil is the line of a stop that a ygg waits at for its answer, "" when none does.
  function waitsUntil(until) {
    return until ? 'A ygg process waits for your answer until ' + new Date(at(until)).toLocaleString() + '.' : '';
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

  // sumUsage adds usages: the cost of those that have one, estimated when any is; null when none has a cost.
  function sumUsage(list) {
    let cost = 0, any = false, est = false;
    for (const u of list) {
      if (!u || typeof u.cost_usd !== 'number') continue;
      any = true;
      cost += u.cost_usd;
      est = est || !!u.cost_estimated;
    }
    return any ? { cost_usd: cost, cost_estimated: est } : null;
  }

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

  // rows gives the table. A row is { key, parent, depth, label, state, stateWords, time, cost, rounds, fold, open, stamp }.
  function rows(doc, view, now) {
    const byId = new Map((doc.nodes || []).map((n) => [n.id, n]));
    const out = [];
    function add(r) {
      out.push(Object.assign({ cost: '-', fold: false, stamp: '' }, r, { cost: money(r.usage), stateWords: stateWords(r.state), open: false }));
      const row = out[out.length - 1];
      row.open = row.fold && LOOK.includes(row.state);
      return row;
    }
    // reviewersOf gives the nodes of a loop's reviewers that a list holds: they are named loop-reviewer.
    function reviewersOf(loopId, list) {
      return (loopReviewers.get(loopId) || []).map((rid) => ({ rid: rid, node: list.find((x) => x.id === loopId + '-' + rid) })).filter((x) => x.node);
    }
    // usageOf gives a node's usage: its own, else (a loop) the sum of its implementer, checks and reviewers in the list.
    function usageOf(n, list) {
      if (!n) return null;
      if (n.usage) return n.usage;
      if (!loops.has(n.id)) return null;
      const parts = ['implementer', 'checks'].concat(loopReviewers.get(n.id) || []).map((x) => (list.find((y) => y.id === n.id + '-' + x) || {}).usage);
      return sumUsage(parts);
    }
    // loopRows adds the reviewers of a loop under its row, which then folds: they run side by side, one row each.
    function loopRows(key, depth, loop, revs, list) {
      // The implementer and the checks are nodes of the run, named loop-implementer and loop-checks, as the reviewers are. A view that
      // has none (an older Odin) leaves the row with its dash.
      for (const name of ['implementer', 'checks']) {
        const part = list.find((x) => x.id === key.split('/').pop() + '-' + name);
        add({ key: key + '/' + name, parent: key, depth: depth, label: name, state: part ? part.state : 'todo', time: part ? span(clock(part.time, now)) : '-', usage: part && part.usage, rounds: figure(rounds(loop)), stamp: stampOf([part || loop]) });
      }
      for (const x of revs) {
        add({ key: key + '/' + x.rid, parent: key, depth: depth, label: x.rid, state: x.node.state, time: span(clock(x.node.time, now)), usage: x.node.usage, rounds: figure(rounds(x.node)), stamp: stampOf([x.node]) });
      }
    }
    function nodeRow(id, parent, depth, label) {
      const n = byId.get(id);
      const revs = reviewersOf(id, doc.nodes || []), isLoop = loops.has(id);
      add({ key: id, parent: parent, depth: depth, label: label || id, state: n ? n.state : 'todo', time: span(clock(n && n.time, now)), usage: usageOf(n, doc.nodes || []), rounds: figure(rounds(n)), fold: isLoop, stamp: stampOf([n].concat(revs.map((x) => x.node))) });
      if (isLoop) loopRows(id, depth + 1, n, revs, doc.nodes || []);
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
        if (n.kind === 'loop') { reviewerKeys.add(n.id + '-implementer'); reviewerKeys.add(n.id + '-checks'); }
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
      add({ key: key, parent: parent, depth: depth, label: t.id + (t.title ? ' · ' + t.title : ''), state: state, time: span(clock(t.time, now)), usage: t.usage, rounds: figure(most), fold: steps.length > 0, stamp: stampOf(t.nodes || []) });
      for (const n of steps) {
        const revs = reviewersOf(n.id, t.nodes || []);
        const isLoop = loops.has(n.id);
        add({ key: key + '/' + n.id, parent: key, depth: depth + 1, label: n.id + (isLoop ? ' · loop' : ''), state: n.state, time: span(clock(n.time, now)), usage: usageOf(n, t.nodes || []), rounds: figure(rounds(n)), fold: isLoop, stamp: stampOf([n].concat(revs.map((x) => x.node))) });
        if (isLoop) loopRows(key + '/' + n.id, depth + 2, n, revs, t.nodes || []);
      }
    }

    function topNode(id) {
      const mine = under.get(id) || [];
      if (mine.length === 0) { nodeRow(id, '', 0); return; }
      const n = byId.get(id);
      add({ key: id, parent: '', depth: 0, label: id, state: n ? n.state : 'todo', time: span(clock(n && n.time, now)), usage: (n && n.usage) || sumUsage(mine.map((t) => t.usage)), rounds: '-', fold: true, stamp: stampOf([n].concat(...mine.map((t) => t.nodes || []))) });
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
        add({ key: s.id, parent: '', depth: 0, label: s.name, state: state, time: span(ms), usage: sumUsage(held.map((x) => usageOf(x, doc.nodes || []))), rounds: figure(Math.max(0, ...held.map(rounds))), fold: true, stamp: stampOf(held) });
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

  // What a stop is for, by its approval point.
  const STOPS = {
    'design': 'the design',
    'spec': 'the spec',
    'ui': 'the screens',
    'scenarios': 'the scenarios',
    'plan': 'the plan',
    'feature': 'a finished feature',
    'merge': 'a merge',
    'pointer': 'a pointer to a new commit',
    'pointer-contract': 'a pointer to a changed contract',
    'escalation': 'a loop that gave up',
    'deploy-prod': 'a deploy to production',
    'store-submit': 'a submission to a store',
    'real-secrets-or-user-data': 'real secrets or user data',
    'budget-cap': 'a budget cap that was reached',
    'external-input': 'something only a person can give',
    'policy-violation': 'a rule that was not kept',
    'shrink-guard': 'a change that removes tests or documents',
    'guardrail-change': 'a change to guarded files',
    'part-done': 'the next part of the plan',
    'repo-admin': 'an action that needs admin rights on a repository',
  };
  // stopWords gives the words of an approval point, or its name when it has none.
  function stopWords(gate) { return Object.hasOwn(STOPS, gate) ? STOPS[gate] : gate; }

  // sameStop is whether a and b, two times what api/run says of the wait, are one stop: the node, the approval point, the time and
  // the code, which an answer that leaves the run at its stop renews.
  function sameStop(a, b) { return !!a && !!b && a.node === b.node && a.gate === b.gate && a.since === b.since && a.seen === b.seen; }

  // rejectable is whether the stop of doc takes a rejection, as the engine says (engine.Rejectable): the step is a gate, or a loop
  // that gave up. A stop between two parts takes none. Without the graph the rest is not known here, and the engine refuses what it must.
  function rejectable(doc, view) {
    if (doc.waiting && doc.waiting.gate === 'part-done') return false;
    const at = doc.run.current;
    if (!view) return true;
    if (!doc.waiting || !at) return false;
    let node = (view.nodes || []).find((n) => n.id === (at.top || at.id));
    if (at.body) node = ((node && node.body) || []).find((n) => n.id === at.body);
    return !!node && (node.kind === 'gate' || (node.kind === 'loop' && doc.waiting.gate === 'escalation'));
  }

  // ---- The parts of a plan

  const PART = {
    todo: { words: 'to do', color: 'muted', closed: false }, waiting: { words: 'waiting', color: 'accent', closed: false }, building: { words: 'building', color: 'text', closed: false },
    delivered: { words: 'delivered', color: 'ok', closed: false }, merged: { words: 'merged', color: 'ok', closed: true },
  };

  // and joins names as a sentence does.
  function and(names) { return names.length < 2 ? names.join('') : names.slice(0, -1).join(', ') + ' and ' + names[names.length - 1]; }

  function partsOf(doc) {
    return (doc.parts || []).map((p) => {
      const of = PART[p.state] || { words: String(p.state), color: 'muted', closed: false };
      const first = (p.merge_first || []).map(shown);
      return { repository: shown(p.repository), words: of.words + (first.length === 0 ? '' : p.state === 'building' ? ' on ' + and(first) : ', merge ' + and(first) + ' first'), mark: { color: of.color, closed: of.closed } };
    });
  }

  const QUOTED = '"(?:[^"\\\\]|\\\\.)*"'; // a text between quote marks, as Go writes it

  // unquoted is what Go wrote between quote marks as the name that it is. A byte that is no text stays as Go wrote it.
  function unquoted(text) {
    const one = { a: '\x07', b: '\b', f: '\f', n: '\n', r: '\r', t: '\t', v: '\v' };
    return text.replace(/\\(?:x([0-7][0-9a-f])|u([0-9a-f]{4})|U([0-9a-f]{8})|([abfnrtv"\\]))/g, (all, x, u, U, c) => (c ? one[c] || c : String.fromCodePoint(parseInt(x || u || U, 16))));
  }

  // shown is a name with the escaped form of each character in it that does not show, or that is a space of another kind.
  const HIDDEN = /[\p{C}\p{Default_Ignorable_Code_Point}\u2800]|[^\P{Z} ]/gu;
  function shown(name) {
    return String(name).replace(HIDDEN, (c) => { const hex = c.codePointAt(0).toString(16); return hex.length > 4 ? '\\u{' + hex + '}' : '\\u' + hex.padStart(4, '0'); });
  }

  // step takes a line of a wait apart: the repository that it is about, what it says, and the command at its end ('' for none). The
  // engine puts what a plan or a program said between quote marks, so the first "run:" outside them comes before the command. shell is
  // whether that is one to copy: a command of ygg or git, in a line that names its repository first. A phrase that says what to do by
  // hand where there is no command (shell.Line) is none: it has a bracket outside its quoted words.
  function step(line) {
    const head = new RegExp('^(' + QUOTED + '): ').exec(line);
    const repository = shown(nameOf(line)), rest = head ? line.slice(head[0].length) : line;
    const at = new RegExp('^(?:' + QUOTED + '|[^"])*?\\b[Rr]un: ').exec(rest);
    const text = at ? at[0].trimEnd() : rest, command = at ? rest.slice(at[0].length) : '';
    return { repository: repository, text: text.charAt(0).toUpperCase() + text.slice(1), command: command, shell: repository !== '' && /^(?:ygg|git) /.test(command) && !bare(command).includes('(') };
  }

  // nameOf is the repository that a line names first, '' for none.
  function nameOf(line) {
    const head = new RegExp('^(' + QUOTED + '): ').exec(line);
    return head ? unquoted(head[1].slice(1, -1)) : '';
  }

  // flat is a name as the view has it: a space for each character that does not show (metrics.Clean).
  function flat(name) { return name.replace(/[\p{Cc}\p{Cf}\u2028\u2029]/gu, ' ').replace(/\s+/gu, ' ').trim(); }

  // bare is a command without its quoted words, in which a name can hold anything.
  function bare(command) { return command.replace(/\\.|'[^']*'/g, "''"); }

  // toPut is what a person puts in a command before it runs, '' where there is nothing or the line says it in words of its own.
  function toPut(s) {
    const says = s.text.replace(new RegExp(QUOTED, 'g'), '""');
    return s.command.includes('=<commit>') && !says.includes('<commit>') ? 'Put the commit in the place of <commit>.' : '';
  }

  // waitOf is what a person needs at a stop between two parts of a plan: which part waits and for which, what to do, and what the
  // button does here; go is whether the run can go on with it. Approve gives no word that something is live or was merged: such a
  // command is run in the terminal.
  function waitOf(doc) {
    if (!doc.waiting || doc.waiting.gate !== 'part-done') return null;
    const part = (doc.parts || []).find((p) => p.state === 'waiting');
    if (!part) return { ask: 'The next part of the plan waits for you', steps: [], button: 'Look again', go: false, notes: ["What to do is in the gate's file."] };
    const lines = part.lines || [], steps = lines.map((l) => { const s = step(l); return Object.assign(s, { note: toPut(s) }); });
    const names = lines.map(nameOf);
    const on = names.filter((name, i) => name !== '' && flat(name) !== part.repository && names.indexOf(name) === i).map(shown);
    const ask = shown(part.repository) + (on.length > 0 ? ' waits for ' + and(on) : steps.some((s) => s.command !== '') ? ' cannot start yet' : ' waits for you');
    const has = (c, option) => c.includes(' ' + option + ' ');
    const answers = steps.map((s, i) => ({ of: names[i], does: bare(s.command) })).filter((a) => a.of !== '' && has(a.does, 'approve'));
    const live = answers.some((a) => has(a.does, '--live'));
    const enough = answers.filter((a) => !has(a.does, '--live') && !has(a.does, '--merged')); // what the button does, too
    const go = names.length > 0 && names.every((name) => enough.some((a) => a.of === name)); // for each repository that is waited for
    const fetch = (go ? enough : answers).some((a) => has(a.does, 'fetch'));
    const notes = [];
    if (live) notes.push('Only you can say that something is live. You say it in the terminal, with the command that has --live.');
    if (go) {
      if (fetch) notes.push('The button below does not fetch. Run git fetch first, or run the whole command in the terminal instead.');
    } else if (answers.length > 0) {
      notes.push('The button below only looks again' + (fetch ? ', and it does not fetch.' : '.'));
    } else if (steps.some((s) => s.command !== '')) {
      notes.push('The run goes on with the command, in the terminal. The button below only looks again.');
    }
    return { ask: ask, steps: steps, button: go ? 'Look again and go on' : 'Look again', go: go, notes: notes };
  }

  // unsaid is what an answer printed without the lines of the wait, which the box shows.
  function unsaid(text, doc) {
    const shown = new Set([].concat(...(doc.parts || []).map((p) => p.lines || [])).map((l) => '- ' + l));
    const left = String(text || '').split('\n').filter((l) => !shown.has(l));
    return left.filter((l, i) => !(l.endsWith(' What to do:') && !(left[i + 1] || '').startsWith('- '))).join('\n').trim();
  }

  function canReject(reason) { return typeof reason === 'string' && reason.trim() !== ''; }

  // send gives the server the person's answer: POST api/approve?run=<id> or api/reject?run=<id>, as JSON,
  // {gate, stop, since, seen} or {gate, stop, since, seen, reason}, where gate is the node that waits, stop the approval point there,
  // since the time of that stop and seen its code, as api/run gave them. It gives { sent, words }: sent when the server took it (202), else the words to show.
  async function send(fetchFn, id, verb, waiting, text) {
    const body = { gate: waiting.node, stop: waiting.gate, since: waiting.since, seen: waiting.seen };
    if (verb === 'reject') {
      if (!canReject(text)) return { sent: false, words: 'A reason is required.' };
      body.reason = text.trim();
    }
    let res;
    try {
      res = await fetchFn('api/' + verb + '?run=' + encodeURIComponent(id), { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
    } catch (e) {
      return { sent: false, words: 'The answer could not be sent. ' + e.message };
    }
    let json = null;
    try { json = await res.json(); } catch (e) { json = null; }
    if (res.status === 202) return { sent: true, words: waiting.gate === 'part-done' ? 'Sent. The run looks again.' : (verb === 'approve' ? 'Approve' : 'Reject') + ' sent to ' + waiting.node + '.' };
    if (json && json.earlier_stop) return { sent: false, words: 'Your answer did not count: it was for an earlier stop.', earlier: true };
    return { sent: false, words: json && json.error ? String(json.error) : 'The server answered ' + res.status + '.' };
  }

  // answerLines gives the plain text of what the answers printed, for under the decide box: the head line and the text, of an
  // answer that is running, or that ended while its gate still waits. When the run stopped again after an answer, what the answer
  // printed is about the stop before, so only that it was given is said. The text is shown as text and never as markup.
  function answerLines(doc, now) {
    const out = [];
    const gate = doc.waiting && doc.waiting.node;
    const between = !!doc.waiting && doc.waiting.gate === 'part-done'; // two parts of a plan: the node is not named
    for (const a of doc.answers || []) {
      const running = a.state === 'running';
      if (!running && !(a.state === 'ended' && gate && a.gate === gate)) continue;
      const verb = a.verb === 'reject' ? 'Reject' : 'Approve';
      const from = a.since ? at(a.since) : NaN;
      // The answer's time is in whole seconds, so the stop's is cut to them.
      if (!running && Math.floor(at(doc.waiting.since) / 1000) * 1000 > from) {
        out.push(between ? 'Your last answer ended. The run stopped again since then.' : 'Your ' + (verb.toLowerCase() === 'reject' ? 'rejection' : 'approval') + ' of ' + a.gate + ' ended. The run stopped again since then.');
        continue;
      }
      let head = between ? (running ? 'The run is looking again' : 'The last look ended, and the run still waits') : verb + ' of ' + a.gate + (running ? ' is running' : ' ended, and the gate still waits');
      if (!Number.isNaN(from)) head += ' · ' + span(Math.max(Number(now) - from, 0)) + ' ago';
      out.push(head);
      const text = between ? unsaid(a.text, doc) : a.text;
      if (text) out.push(text);
    }
    return out;
  }

  // fileText is what the gate's file dialog shows: the file's text, or why there is none.
  function fileText(waiting) {
    if (waiting.text) return waiting.text;
    if (waiting.error) return 'The file ' + waiting.file + ' could not be read: ' + waiting.error;
    return 'The file ' + waiting.file + ' has no text.';
  }

  return { partsOf: partsOf, step: step, waitOf: waitOf, stopWords: stopWords, sameStop: sameStop, rejectable: rejectable, stateWord: stateWord, line: line, rows: rows, visible: visible, isOpen: isOpen, setAll: setAll, allShut: allShut, mark: mark, stamps: stamps, changed: changed, ringShown: ringShown, canReject: canReject, send: send, answerLines: answerLines, fileText: fileText, stages: stages, span: span, waitsUntil: waitsUntil, clock: clock, money: money, stateWords: stateWords, aggregate: aggregate };
})();
