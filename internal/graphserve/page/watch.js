// What the graph editor's page shows of a run (watch spec §3.10): the top line of a run view (ygg.run-view/v1), its
// times, and how often the page asks for it again. It draws nothing and knows nothing of the browser; the page draws
// from what it gives, and holds no rule of a run. It is loaded after layout.js, whose stages it reads.
//
//   YggWatch.total(time, now)         ->  the milliseconds of a time of the view at now
//   YggWatch.every(view)              ->  the milliseconds to the next request, or 0 to stop asking
//   YggWatch.top(view, layout, now)   ->  the top line, as below
//   YggWatch.marks(view, layout, task, now)  ->  a Map from the id of each box and stage of layout to its mark
//   YggWatch.span(ms)                 ->  a time in the page's words: 12 s, 9m, 1h 52m, 2d 3h
//   YggWatch.stateWord(state)         ->  the word of a run's state, as the top line and the list of runs say it
//   YggWatch.markWord(state)          ->  the word of a node's state, as the map writes it beside its glyph
//   YggWatch.markText(mark)           ->  the words of a mark as the map writes them, such as "done · 6m".
//
// now is the page's clock, in milliseconds (Date.now()). layout is what YggLayout.layout gives for the map of the
// pack the run pinned, or null when the pack gives no map: for top, with nothing closed; for marks, as the map is
// drawn, with the stages and frames it draws closed.
//
// A time
//
// A time of the view is { ms, since }. ms is what the run counted up to its last line. A time that still runs has
// since, and its total at now is ms with the time from since to now added (spec §3.4). The view does not depend on the
// moment it was built; the page counts the part that runs, once a second, from its own clock. A now before since adds
// nothing: a time never goes back.
//
// The pace (spec §3.9)
//
// The page asks again every 3 s while the run's state is running, every 15 s while it is stopped (at a gate, for a
// person), paused, interrupted or unknown, and stops asking when it is done or failed.
//
// The top line
//
//   run     "Run <id>", the run's id
//   graph   the pack's name and its version
//   state   the word of the run's state: running, waiting for a person (stopped at a gate), paused, interrupted,
//           unknown, failed, done
//   why     a sentence for the state, or "": the gate a run waits at, where and why a run is paused and for how
//           long, that a killed run has no process, that the page cannot tell, the error of a run
//   time    the run's time, and in brackets the time waiting for a person and the time stopped, each when it is a
//           second or more
//   spend   the cost so far in USD, from run.json; "about" when it is estimated
//   last    the time since the run's last line, or "no event yet" with none
//   stage   "Stage: <name>, for <time>" for the stage of the layout that holds current.top, with in brackets the
//           part that was a wait at its gates; when no stage holds it, current.top is named as its own stage,
//           "Stage: <id>, for <time>"; "" with no current.
//           A stage's time is from the earliest first of its nodes to the latest last, or to now while a node of it
//           still runs (spec §3.4). While the run waits for a person, the wait under way counts in the stage's
//           wait whatever level its gate is at: a gate in the body of tasks counts for "Stage: tasks" (ruling 10)
//   tasks   "Tasks: 5 done · 1 running · 0 blocked · 5 to do (of 11)", or "" for a run with no task
//   asks    what the asking does: "Asks again every 3 s.", or that the run ended and the page asks no more
//   ms      the figures under the words: time, wait, stopped, last (null with no line), stage (null with no time)
//           and stageWait
//
// The marks (spec §3.4 and §3.10)
//
// marks gives each box of the layout, and each stage of it, open or closed, a mark { state, time, words }: state is
// one of the eight states of a node (todo, running, done, failed, paused, waiting, skipped, interrupted), or "" for
// no state; time is milliseconds at now, or null for a box that has no time to show; words is what the mark says
// besides, or "". The page draws a mark as a glyph and a word in the box, and holds no rule of a run: the rules are
// here, and marks moves no box of the layout.
//
// - A box of a node of the view takes the node's state, and its time at now once the node has started (it has a
//   first); else null. A reviewer's box is found by its session key, which is the id the view gives the reviewer.
// - A frame, open or closed, is a node of the view: the view gives it the state of what it holds, in the order of spec
//   §3.4 (waiting, paused, failed, interrupted, running, when it or a node, a reviewer, an item or a task inside it
//   has that state, else its own).
// - The boxes of the body of a foreach show one task: task, the slug of the task the page picked, else the task that
//   is doing. They take the states of that task's nodes (view.tasks[].nodes, by the body node's id and a reviewer's
//   session key). With no task picked and none doing they have no state: "", no time and no words.
// - A box the view has no node for takes the state of the box that holds it, with no time and no words: the three
//   boxes of a loop (its implementer, its checks, its reviewers), which pick the loop, and a box deeper in a body
//   than the view or a task gives nodes for.
// - A stage, open or closed, takes the first state of the order of §3.4 among its nodes; with none of them, skipped
//   when every node is skipped, done when every node is done or skipped, else todo. Its time is from the earliest
//   first of its nodes to the latest last, or to now while one of them runs (its time has since); null while none has
//   started. The part that was a wait is the time of its gates, and, while the run waits for a person at a gate inside
//   one of its nodes (a gate in the body of tasks), that wait under way (ruling 10). The view gives no kind: a gate of
//   a stage is its stage's gate, or a node whose runs are all waits (approved, rejected, waiting or passed), which
//   only a gate's runs are (§3.4); a gate with no run has no time to add.
// - words, joined with " · ": a loop's attempt and limit once it has an attempt ("attempt 2 of 3") and its open
//   findings ("1 finding open"); a foreach's task counts, done of all ("5 of 11"), with the blocked ("1 blocked"), and
//   on its open frame the task its body shows ("shows <slug>"); a node's rejections ("sent back 1×") and its returns
//   ("returned 1×"), apart, never added (§3.4). A stage's words give its wait when it is a second or more ("1m waiting
//   for a person"), then the rejections and the returns of its nodes.
(function () {
  "use strict";

  const PACE_LIVE = 3000; // a run that runs
  const PACE_WAIT = 15000; // a run that waits, or that the page cannot tell
  const SECOND = 1000;

  const WORDS = {
    running: "running",
    stopped: "waiting for a person",
    paused: "paused",
    interrupted: "interrupted",
    unknown: "unknown",
    failed: "failed",
    done: "done",
  };

  // at gives the milliseconds of a date-time of the view. The view writes nanoseconds; a date of the browser reads
  // milliseconds.
  function at(text) {
    return new Date(String(text).replace(/(\.\d{3})\d+/, "$1")).getTime();
  }

  function total(time, now) {
    if (!time) return 0;
    if (!time.since) return time.ms;
    return time.ms + Math.max(0, Number(now) - at(time.since));
  }

  function every(view) {
    const s = view && view.run ? view.run.state : "";
    if (s === "done" || s === "failed") return 0;
    if (s === "running") return PACE_LIVE;
    return PACE_WAIT;
  }

  function span(ms) {
    const s = Math.floor(Math.max(ms, 0) / SECOND);
    if (s < 60) return s + " s";
    const m = Math.floor(s / 60);
    if (m < 60) return m + "m";
    const h = Math.floor(m / 60);
    if (h < 24) return h + "h " + (m % 60) + "m";
    return Math.floor(h / 24) + "d " + (h % 24) + "h";
  }

  function stateWord(state) {
    return WORDS[state] || String(state);
  }

  // The results of a gate's runs, which are its waits (spec §3.4). No other node's runs end so.
  const WAITS = ["approved", "rejected", "waiting", "passed"];

  // stageOf gives the stage of current, or current.top as its own stage when no stage of the layout holds it: { name,
  // staged, ms, wait }, or null with no current. See stageTime for ms and wait.
  function stageOf(view, layout, now) {
    const current = view.run.current;
    if (!current) return null;
    const stage = layout ? layout.stages.find((s) => s.nodes.includes(current.top)) : undefined;
    const figures = stageTime(view, stage ? stage.nodes : [current.top], stage ? stage.gate : "", now);
    return { name: stage ? stage.name : current.top, staged: !!stage, ms: figures.ms, wait: figures.wait };
  }

  // stageTime gives the time of the top-level nodes ids, a stage of the layout whose gate is gate, or the node of
  // current alone: { ms, wait }. ms is from the earliest first of the nodes to the latest last, or to now while one
  // of them runs (its time has since); null while none has started. wait is the totals of its gates: gate, and every
  // node whose runs are all waits. While the run waits for a person at a gate inside one of the nodes, which is none of
  // them (a gate in the body of tasks), the wait under way from waiting.since is added (ruling 10).
  function stageTime(view, ids, gate, now) {
    const nodes = view.nodes.filter((n) => ids.includes(n.id));
    const current = view.run.current;
    const waiting = view.run.state === "stopped" && current && ids.includes(current.top) ? view.waiting : null;
    let first = null, last = null, runs = false, wait = 0, counted = false;
    for (const n of nodes) {
      if (n.first) first = first === null ? at(n.first) : Math.min(first, at(n.first));
      if (n.last) last = last === null ? at(n.last) : Math.max(last, at(n.last));
      if (n.time.since) runs = true;
      if (n.id === gate || (n.runs.length > 0 && n.runs.every((r) => WAITS.includes(r.result)))) {
        wait += total(n.time, now);
        counted = counted || (waiting && n.id === waiting.node);
      }
    }
    if (waiting && !counted) wait += Math.max(0, Number(now) - at(waiting.since));
    let ms = null;
    if (first !== null) ms = Math.max(0, (runs ? Number(now) : last === null ? first : last) - first);
    return { ms: ms, wait: wait };
  }

  // ---- The marks: see the top of this file.

  const ORDER = ["waiting", "paused", "failed", "interrupted", "running"]; // spec §3.4, for what a frame or a stage holds
  const NONE = { state: "", time: null, words: "" };
  const MARK_WORDS = {
    todo: "to do",
    running: "running",
    done: "done",
    failed: "failed",
    paused: "paused",
    waiting: "waiting",
    skipped: "skipped",
    interrupted: "interrupted",
  };

  function markWord(s) {
    return MARK_WORDS[s] || String(s);
  }

  function counted(n, one) {
    return n + " " + (n === 1 ? one : one + "s");
  }

  // markText is the line the map writes for a mark: the word of its state, its time, its words. A mark with no state
  // says nothing.
  function markText(mark) {
    if (!mark || !mark.state) return "";
    const parts = [markWord(mark.state)];
    if (mark.time !== null) parts.push(span(mark.time));
    if (mark.words) parts.push(mark.words);
    return parts.join(" · ");
  }

  // nodeWords are the words of a node's box: its loop, the tasks of a foreach, its rejections and its returns.
  function nodeWords(n, box, view, shown) {
    const parts = [];
    if (n.loop && n.loop.attempt > 0) parts.push("attempt " + n.loop.attempt + " of " + n.loop.limit);
    if (n.loop && n.loop.open > 0) parts.push(counted(n.loop.open, "finding") + " open");
    const c = view.task_counts;
    if (box.kind === "foreach" && c.total > 0) {
      parts.push(c.done + " of " + c.total);
      if (c.blocked > 0) parts.push(c.blocked + " blocked");
      if (!box.closed && shown) parts.push("shows " + shown.slug);
    }
    if (n.rejections > 0) parts.push("sent back " + n.rejections + "×");
    if (n.returns > 0) parts.push("returned " + n.returns + "×");
    return parts.join(" · ");
  }

  // stageMark is the mark of a stage of the layout, open or closed.
  function stageMark(view, stage, now) {
    const nodes = view.nodes.filter((n) => stage.nodes.includes(n.id));
    if (nodes.length === 0) return NONE;
    const states = nodes.map((n) => n.state);
    let s = ORDER.find((o) => states.includes(o));
    if (!s) {
      if (states.every((x) => x === "skipped")) s = "skipped";
      else if (states.every((x) => x === "done" || x === "skipped")) s = "done";
      else s = "todo";
    }
    const figures = stageTime(view, stage.nodes, stage.gate, now);
    const parts = [];
    if (figures.wait >= SECOND) parts.push(span(figures.wait) + " waiting for a person");
    const rejections = nodes.reduce((sum, n) => sum + n.rejections, 0);
    const returns = nodes.reduce((sum, n) => sum + n.returns, 0);
    if (rejections > 0) parts.push("sent back " + rejections + "×");
    if (returns > 0) parts.push("returned " + returns + "×");
    return { state: s, time: figures.ms, words: parts.join(" · ") };
  }

  function marks(view, layout, task, now) {
    const got = new Map();
    if (!layout) return got;
    const boxes = new Map(layout.boxes.map((b) => [b.id, b]));
    const nodes = new Map(view.nodes.map((n) => [n.id, n]));
    const tasks = view.tasks || [];
    const shown = (task && tasks.find((t) => t.slug === task)) || tasks.find((t) => t.status === "doing") || null;
    const copies = new Map(shown ? shown.nodes.map((n) => [n.id, n]) : []);
    function inBody(box) {
      for (let p = boxes.get(box.parent); p; p = boxes.get(p.parent)) if (p.kind === "foreach") return true;
      return false;
    }
    function mark(box) {
      if (got.has(box.id)) return got.get(box.id);
      const stage = box.kind === "stage" ? layout.stages.find((s) => s.id === box.id) : null;
      const body = inBody(box);
      const n = body ? copies.get(box.id) : nodes.get(box.id);
      let m = NONE;
      if (stage) m = stageMark(view, stage, now);
      else if (body && !shown) m = NONE;
      else if (n) m = { state: n.state, time: n.first ? total(n.time, now) : null, words: nodeWords(n, box, view, shown) };
      else if (boxes.has(box.parent)) m = { state: mark(boxes.get(box.parent)).state, time: null, words: "" };
      got.set(box.id, m);
      return m;
    }
    for (const box of layout.boxes) mark(box);
    for (const stage of layout.stages) got.set(stage.id, stageMark(view, stage, now));
    return got;
  }

  // why is the sentence of the run's state.
  function why(view, now) {
    const r = view.run;
    const said = [];
    if (r.state === "stopped" && view.waiting) said.push("It waits at " + view.waiting.node + ".");
    if (r.state === "paused" && r.paused) {
      said.push("Paused at " + r.paused.node + " for " + span(Number(now) - at(r.paused.since)) + ": " + r.paused.reason);
    }
    if (r.state === "interrupted") said.push("No process holds the run, and it did not end.");
    if (r.state === "unknown") said.push("The page cannot tell whether a process holds the run.");
    if (r.error) said.push("Error: " + r.error);
    return said.join(" ");
  }

  function top(view, layout, now) {
    const r = view.run;
    const time = total(r.time, now), wait = total(r.waiting_for_person, now), stopped = total(r.stopped_time, now);
    const extra = [];
    if (wait >= SECOND) extra.push(span(wait) + " waiting for a person");
    if (stopped >= SECOND) extra.push(span(stopped) + " stopped");
    const last = r.last_event ? Math.max(0, Number(now) - at(r.last_event)) : null;
    const stage = stageOf(view, layout, now);
    let stageWords = "";
    if (stage) {
      stageWords = "Stage: " + stage.name;
      if (stage.ms !== null) stageWords += ", for " + span(stage.ms);
      if (stage.wait >= SECOND) stageWords += " (" + span(stage.wait) + " waiting for a person)";
    }
    const c = view.task_counts;
    const pace = every(view);
    return {
      run: "Run " + r.id,
      graph: r.graph_version ? r.graph + " " + r.graph_version : r.graph,
      state: stateWord(r.state),
      why: why(view, now),
      time: span(time) + (extra.length > 0 ? " (" + extra.join(", ") + ")" : ""),
      spend: (r.usage.cost_estimated ? "about " : "") + r.usage.cost_usd.toFixed(2) + " USD",
      last: last === null ? "no event yet" : "last event " + span(last) + " ago",
      stage: stageWords,
      tasks: c.total > 0 ? "Tasks: " + c.done + " done · " + c.doing + " running · " + c.blocked + " blocked · " + c.todo + " to do (of " + c.total + ")" : "",
      asks: pace === 0 ? "The run has ended: the page asks no more." : "Asks again every " + pace / SECOND + " s.",
      ms: { time: time, wait: wait, stopped: stopped, last: last, stage: stage ? stage.ms : null, stageWait: stage ? stage.wait : 0 },
    };
  }

  globalThis.YggWatch = {
    total: total,
    every: every,
    top: top,
    marks: marks,
    span: span,
    stateWord: stateWord,
    markWord: markWord,
    markText: markText,
  };
})();
