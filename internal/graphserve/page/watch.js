// What the graph editor's page shows of a run (watch spec §3.10): the top line of a run view (ygg.run-view/v1), its
// times, and how often the page asks for it again. It draws nothing and knows nothing of the browser; the page draws
// from what it gives, and holds no rule of a run. It is loaded after layout.js, whose stages it reads.
//
//   YggWatch.total(time, now)         ->  the milliseconds of a time of the view at now
//   YggWatch.every(view, moved, now)  ->  the milliseconds to the next request, or 0 to stop asking
//   YggWatch.changed(before, after)   ->  whether the run moved between two views: a new line, or a new state
//   YggWatch.turns(before, after)     ->  whether the serpent turns for an answer: the run runs, and wrote a new line
//   YggWatch.updated(ms, now)         ->  "Updated 12:04:31": when the view on screen came
//   YggWatch.top(view, layout, now)   ->  the top line, as below
//   YggWatch.marks(view, layout, task, now, open)  ->  a Map from the id of each box and stage of layout to its mark
//   YggWatch.span(ms)                 ->  a time in the page's words: 12 s, 9m, 1h 52m, 2d 3h
//   YggWatch.stateWord(state)         ->  the word of a run's state, as the top line and the list of runs say it
//   YggWatch.markWord(state)          ->  the word of a node's state, as the map writes it beside its glyph
//   YggWatch.markParts(mark)          ->  the parts of a mark's words: { head, time, wait, words }
//   YggWatch.markText(mark, drop)     ->  the words of a mark as the map writes them, such as "done · 6m".
//   YggWatch.rows(view, what, now, id, task)  ->  the rows of a table of the run, as below
//   YggWatch.noRuns(view, id, task)   ->  what the table of the runs of the node id says when it has no row
//   YggWatch.ledgerWords(view)        ->  the notice of the lines of the ledger that do not parse, or nothing
//   YggWatch.place(view)              ->  where the run is on the map: { ids, go }, as below
//   YggWatch.waitingTask(view)        ->  the slug of the task whose gate the run waits at, or "" for none
//   YggWatch.gate(view)               ->  what the band says of the gate the run waits at, read from its file, as below
//   YggWatch.since(view, mark, now)   ->  what changed since the person last looked, as below
//
// now is the page's clock, in milliseconds (Date.now()). layout is what YggLayout.layout gives for the map of the
// pack the run pinned, or null when the pack gives no map: for top, with nothing closed; for marks, as the map is
// drawn, with the stages and frames it draws closed, and open the same map with nothing closed, which gives the boxes
// inside a closed stage or frame: what a frame holds, and the body of a foreach.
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
// person), paused, interrupted, unknown or failed, and stops asking when it is done. ygg resume restarts a failed run,
// so the page asks on, as for a run that waits (ruling 14). For a minute after the run moved (moved, the page's clock
// when an answer brought a new line or a new state, or when the person copied a command of the band), it asks every
// 3 s in any state but done: an answer at a gate shows within seconds, not at the next 15. changed says whether the
// run moved between the view before and the one after: never for a first view.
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
//   last    the time since the run's last line, "last event 2m ago", or "no event yet" with none; see stale
//   stage   "Stage: <name>, for <time>" for the stage of the layout that holds current.top, with in brackets the
//           part that was a wait for a person; when no stage holds it, current.top is named as its own stage,
//           "Stage: <id>, for <time>"; "" with no current.
//           A stage's time is from the earliest first of its nodes to the latest last, or to now while a node of it
//           still runs (spec §3.4). Its wait is the time of the runs of its nodes that are waits for a person (the
//           results approved, rejected and waiting), and for a foreach among them, of the runs of every task's copies
//           of its body: a wait at a gate in the body of tasks counts for "Stage: tasks", the one under way (ruling
//           10) as the ones decided, so the wait never goes back when a person decides
//   tasks   "Tasks: 5 done · 1 running · 0 blocked · 5 to do (of 11)", or "" for a run with no task. The task whose
//           gate the run waits at is counted as waiting for you, not as running, such as
//           "Tasks: 1 done · 1 waiting for you · 0 running · 0 blocked · 2 to do (of 4)".
//   stale   true while the run's state is running and its last line is 10 minutes old or more, when last says
//           "no new event for 2h 10m" and the page says it louder: a running run whose process may be stuck
//   outcome for a run that is done, as in "Finished at 12:04:31. 6 gates approved, 1 sent back. 2 of 2 tasks done." (else
//           an empty text)
//   now     the state as the tab and the top line lead with it (DESIGN.md, The tab): Running, Waiting for you
//           (stopped at a gate), Paused, Interrupted, Unknown, Failed, Done
//   title   the tab's title, which starts with now, as a browser cuts a title from its end, such as "Waiting for
//           you · Run <id> · Graph editor" for a run that waits at a gate
//   said    what a screen reader says when the state changes, and only then: "Run <id>: waiting for you at
//           design-gate.", "Run <id>: done."; it holds no time, so it is the same text until the state changes
//   waits   "" unless the run waits at a gate: "Waiting for you at <node>.", with ", in the task <task>" for a gate
//           inside a task
//   answers the commands that answer the gate (README.md: ygg approve and ygg reject), with the run's id and the
//           gate's node filled in, or [] unless the run waits at a gate. Each takes its required words only: approve
//           takes none, reject a reason, which the person writes in place of the three dots
//   besides why without the sentence of the gate it waits at, which waits says: "" in most runs
//   ms     the figures under the words: time, wait, stopped, last (null with no line), stage (null with no time)
//           and stageWait
//
// The place
//
// place says where the run is, for the page to keep it in view on the map and to go back to it (DESIGN.md, The map:
// the run's place). ids are the ids of the node it is at, the most exact first: with current, the body node of a
// task, then current.top, the top-level node that holds it; for a run stopped at a gate, the gate's node
// (waiting.node) after them when the view gives it and it is not one of them. The page takes the first id its map
// knows. A done run has no place: ids is []. go is the word of the button that goes there: "Go to the gate" while the
// run waits at a gate, "Go to the node" while it has any other place, "" with none.
//
// The marks (spec §3.4 and §3.10)
//
// marks gives each box of the layout, and each stage of it, open or closed, a mark { state, time, wait, sent, words }:
// state is one of the eight states of a node (todo, running, done, failed, paused, waiting, skipped, interrupted), or
// "" for no state; time is milliseconds at now, or null for a box that has no time to show; wait is the milliseconds
// of a stage that were a wait for a person, else null; sent is how often a person sent the work back at it (its
// rejections, a stage's summed), else 0; words is what the mark says besides, or "". The page draws a mark as a glyph
// and its words in the box, and holds no rule of a run: the rules are here, and marks moves no box of the layout.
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
//   started. The part that was a wait (wait) is the time of the runs that are waits for a person (approved, rejected,
//   waiting) of its nodes, and of every task's copies of the body of a foreach among them (open says which boxes are
//   in that body): a gate's waits, a loop's that gave up and waited, the waits at the gates of the tasks, decided or
//   under way (ruling 10). A loop's attempt that passed is no wait.
// - sent is a node's rejections, and a stage's the sum of the rejections of its nodes and of those tasks' copies.
//   words, joined with " · ": a loop's attempt and limit once it has an attempt ("attempt 2 of 3") and its open
//   findings ("1 finding open"); a foreach's task counts,
//   done of all ("5 of 11"), with the blocked ("1 blocked"), and on its open frame the task its body shows ("shows
//   <slug>"); a node's returns ("returned 1×"), apart from its rejections, never added (§3.4). A stage's words give the
//   returns of its nodes. A stage, or a loop or a fanout, that is to do with some of its nodes done says how many
//   ("2 of 5 done", ruling 12), so that it is told from one not started: a stage counts its nodes, a frame the boxes it
//   holds in open, at any depth, that are nodes of the view (a loop's reviewers, a fanout's body).
//
// The words of a mark (ruling 11)
//
// markParts gives the parts of a mark's words: head, the word of its state and, when it was sent back, "sent back
// N×"; time, its time ("6m"), or ""; wait, a stage's wait when it is a second or more ("2m waiting for a person"), or
// ""; and its words. markText joins them with " · " in that order: state, sent back, time, wait, words. drop says
// what is left out where the room is short, in that order: 0 nothing, 1 the wait, 2 the time too, 3 the words too.
// The state and the rejections are never left out.
//
// The tables (spec §3.10)
//
// rows gives the rows of a table of the run at now: a list of rows, each a list of { key, value } with the same keys
// in the same order, each value a text. A value from the run (a name, a title, a note, a reason, a role) is the text of
// the view as it is: rows never escapes, cuts or changes it, and the page writes it as text (spec §3.10). what is:
//
//   tasks     each task of the view, in its order: Task, its slug (the first value, which the page's button of the row
//             picks); Title; Status (to do, running, done, blocked, and "waiting for you" for the task whose gate the
//             run waits at: waitingTask); Step, the body node of the step at position when
//             it is the task's, or ""; Attempt, of the task's loop, "1 of 2": the loop at its step, else its last loop
//             with an attempt, else ""; Time, once it started; Note, why it is blocked
//   items     the items of the fanout id: Item; State, the word of its state; Attempt; Time, once it ran; Note, the
//             note of its last run
//   runs      the runs of the node id, a node of the view, else a body node of a foreach in the task shown: task, the
//             slug the page picked, else the task that is doing. Attempt ("" for none); Start, the clock time in the
//             page's time zone, "12:04:31", with the date before it when that is not now's; Time; Result (gave up and
//             sent back in two words); Note
//   sessions  what runs now: Task or item; Node, its box; Role; Attempt, "a of l" of its loop's attempt under a loop,
//             else its own; Attempt's time, from the start of the loop's attempt, else of the session, to now; Task's
//             time, the time of its task, or "" with no task
//   gates     each answer a person gave or owes at a gate, the gates of the tasks too, in the order they came: Gate,
//             the node; Task, its slug or ""; Answer (approved, sent back, waiting for you); When, the clock time it
//             was given, or for a gate that waits the time it began to; Note, the reason or the note given with it.
//             A loop that gave up and waits for a person is such a gate. A gate that passed by itself is none
//   unplaced  the names with no place: Name; Lines, how many; The lines, one line of text for each of the first ones,
//             "#12 node_started at 12:04:31", and "…and N more" for the rest
//
// Another what, an id of no node and a node with no items give no row.
//
// noRuns says what the table of the runs of id says with no row: a body node of a foreach runs only in a task, so with
// no task shown (none picked, none doing) it says "Pick a task in the tasks table to see its runs."; with a task shown,
// "It has not run in the task <slug>."; any other node "It has not run.".
//
// ledgerWords says, while lines of the ledger do not parse (ledger.unreadable), how many and where the first is, and
// that the view leaves them out and that ygg metrics verifies the ledger (spec §3.7); "" while every line parses.
// The gate (DESIGN.md, The waiting band)
//
// gate reads the file of the gate the run waits at (waiting.text, which odin's engine writes: internal/engine/gates.go
// and escalation.go) for the band, so the person reads why the run stopped and what each answer does without opening
// it. It gives { why, decides, more, rejects, file }, with "" and [] where the file does not say, or for a run that
// waits at no gate:
//
//   why      the file's own reasons, joined with "; ": its "- Why:" lines (a contract's evidence) and its "- Reason:" line
//            (an escalation's); with none, from its "- Mode:" and the gate's kind in its title, "the run is in
//            step-by-step mode, which stops at the design gate for a person".
//   decides  what ran before the gate: the first 3 items of "## What happened" (design (agent, attempt 1): wrote
//            design.md), or of an escalation its first line
//   more     how many items of it are left out
//   rejects  the node a rejection runs again ("A rejection re-runs <node> with the reason."), or "" for none
//   file     the path of the gate's file, from the run's folder
//
// The words are the file's, cut at 200 letters each; the page writes them as text.
//
// decision says, for the band's third line, what the person decides at the gate: { lead, items, more }, with "", []
// and 0 for a run that waits at no gate or a file that says nothing of it.
//
//   lead     "It decides on" when the file has sections of its own after "## What happened" (a review's verdict, the
//            design's open questions, the contract's evidence, the screens), "What happened" when it has none, as at
//            a feature gate, where what ran is what the person decides on
//   items    with "It decides on", one for each such section, its name and what it concludes: its "Verdict:" or "The
//            verdict:" line, else its first line, with "(and N more)" when that is the first item of a list
//            (Reuse review: Nothing to remove). The sections that say nothing of the work are left out: what happened,
//            the cost, how to answer, a blocked task, the command that serves the screens. With "What happened", the
//            items of gate, each made short: the node and, past attempt 1, its attempt, and of a summary that lists
//            paths only what comes before the list (ui-docs: 15 file(s) under docs)
//   more     how many items are left out past the first 3
//
// Since you last looked
//
// since says, for a person who comes back to a run, what changed after mark: { ms, state, away }, the page's clock
// when they last looked (away: they left the page and came back) or when they opened the run (away false), and the
// run's state then. It gives "" when nothing changed. Else one sentence, such as this one, with no quotes: Since you
// last looked at 12:04:31: design-gate approved; spec and plan done; 1 task done. It was running, and now waits for
// you. Its parts, each when it has
// something to say: the answers given at gates after mark (gates, approved or sent back), the nodes of the top level
// that ended done or failed after mark (by their last line, three by name then a count), the tasks whose last line
// after mark left them done, and the state, when it is not the one of mark.
(function () {
  "use strict";

  const PACE_LIVE = 3000; // a run that runs
  const PACE_WAIT = 15000; // a run that waits, that failed (ygg resume restarts it), or that the page cannot tell
  const QUICK_FOR = 60000; // after the run moved, the page asks at PACE_LIVE for this long
  const STALE = 600000; // a running run whose last line is this old says so: its process may be stuck
  const CUT = 200; // the letters of a line of the gate's file that the band shows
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

  // NOW is the state as the tab and the top line lead with it (DESIGN.md, The tab). A run that waits at a gate waits
  // for the one who reads the page.
  const NOW = {
    running: "Running",
    stopped: "Waiting for you",
    paused: "Paused",
    interrupted: "Interrupted",
    unknown: "Unknown",
    failed: "Failed",
    done: "Done",
  };
  const PAGE = "Graph editor"; // the page's own title, which ends the tab's title of a run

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

  function every(view, moved, now) {
    const s = view && view.run ? view.run.state : "";
    if (s === "done") return 0;
    if (s === "running") return PACE_LIVE;
    if (moved && Number(now) - moved < QUICK_FOR) return PACE_LIVE;
    return PACE_WAIT;
  }

  function changed(before, after) {
    if (!before || !after) return false;
    return before.run.state !== after.run.state || before.run.last_event !== after.run.last_event;
  }

  // turns says whether the serpent makes its one turn for an answer (DESIGN.md, The Serpent Rule): the run runs, and
  // it wrote a new line of its ledger since the view before. A run in any other state is still, even when the line
  // that put it there is new: its colour and its shape say the state. A first view has nothing before it, and does
  // not turn. The serpent never turns on a timer, so a run whose process died is a still serpent.
  function turns(before, after) {
    if (!before || !after) return false;
    return after.run.state === "running" && before.run.last_event !== after.run.last_event;
  }

  function updated(ms, now) {
    return "Updated " + clock(ms, now);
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

  // stageOf gives the stage of current, or current.top as its own stage when no stage of the layout holds it: { name,
  // staged, ms, wait }, or null with no current. See stageTime for ms and wait.
  function stageOf(view, layout, now) {
    const current = view.run.current;
    if (!current) return null;
    const stage = layout ? layout.stages.find((s) => s.nodes.includes(current.top)) : undefined;
    const figures = stageTime(view, stage ? stage.nodes : [current.top], layout, now);
    return { name: stage ? stage.name : current.top, staged: !!stage, ms: figures.ms, wait: figures.wait };
  }

  const WAITS = ["approved", "rejected", "waiting"]; // the results of a run that was a wait for a person

  // copiesOf gives the nodes of every task of the view that copy a box of the body of a foreach among ids: open is
  // the layout with nothing closed, whose boxes say which are in that body, at any depth; none without a layout.
  function copiesOf(view, ids, open) {
    if (!open) return [];
    const boxes = new Map(open.boxes.map((b) => [b.id, b]));
    const body = new Set();
    for (const b of open.boxes) {
      for (let p = boxes.get(b.parent); p; p = boxes.get(p.parent)) {
        if (p.kind === "foreach" && ids.includes(p.id)) body.add(b.id);
      }
    }
    const out = [];
    for (const t of view.tasks || []) for (const n of t.nodes) if (body.has(n.id)) out.push(n);
    return out;
  }

  // stageTime gives the figures of the top-level nodes ids, a stage of the layout or the node of current alone:
  // { ms, wait, sent }. ms is from the earliest first of the nodes to the latest last, or to now while one of them
  // runs (its time has since); null while none has started. wait is the time at now of the runs that were waits for
  // a person (WAITS) of the nodes and of the tasks' copies of the body of a foreach among them (copiesOf, from open,
  // the layout with nothing closed); sent is the rejections of the same nodes. A wait under way is a run of the node
  // it is at, so it counts once, at whatever level its gate is (ruling 10).
  function stageTime(view, ids, open, now) {
    const nodes = view.nodes.filter((n) => ids.includes(n.id));
    let first = null, last = null, runs = false, wait = 0, sent = 0;
    for (const n of nodes) {
      if (n.first) first = first === null ? at(n.first) : Math.min(first, at(n.first));
      if (n.last) last = last === null ? at(n.last) : Math.max(last, at(n.last));
      if (n.time.since) runs = true;
    }
    for (const n of nodes.concat(copiesOf(view, ids, open))) {
      sent += n.rejections;
      for (const r of n.runs) if (WAITS.includes(r.result)) wait += total(r.time, now);
    }
    let ms = null;
    if (first !== null) ms = Math.max(0, (runs ? Number(now) : last === null ? first : last) - first);
    return { ms: ms, wait: wait, sent: sent };
  }

  // ---- The marks: see the top of this file.

  const ORDER = ["waiting", "paused", "failed", "interrupted", "running"]; // spec §3.4, for what a frame or a stage holds
  const NONE = { state: "", time: null, wait: null, sent: 0, words: "" };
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

  // markParts are the parts of the words of a mark: see the top of this file. A mark with no state says nothing.
  function markParts(mark) {
    if (!mark || !mark.state) return { head: "", time: "", wait: "", words: "" };
    const head = [markWord(mark.state)];
    if (mark.sent > 0) head.push("sent back " + mark.sent + "×");
    return {
      head: head.join(" · "),
      time: mark.time !== null && mark.time !== undefined ? span(mark.time) : "",
      wait: mark.wait !== null && mark.wait !== undefined && mark.wait >= SECOND ? span(mark.wait) + " waiting for a person" : "",
      words: mark.words || "",
    };
  }

  // markText is the line the map writes for a mark, with what drop leaves out: see the top of this file.
  function markText(mark, drop) {
    const p = markParts(mark), d = drop || 0;
    return [p.head, d < 2 ? p.time : "", d < 1 ? p.wait : "", d < 3 ? p.words : ""].filter((x) => x).join(" · ");
  }

  // doneOf says how many of nodes are done, for a stage or a frame that is to do with some of them done: "2 of 5
  // done", else "" (ruling 12).
  function doneOf(state, nodes) {
    const done = nodes.filter((n) => n.state === "done").length;
    return state === "todo" && done > 0 ? done + " of " + nodes.length + " done" : "";
  }

  // nodeWords are the words of a node's box: its loop, the tasks of a foreach, its returns, and for a frame to do the
  // nodes it holds (held) that are done.
  function nodeWords(n, box, view, shown, held) {
    const parts = [];
    if (n.loop && n.loop.attempt > 0) parts.push("attempt " + n.loop.attempt + " of " + n.loop.limit);
    if (n.loop && n.loop.open > 0) parts.push(counted(n.loop.open, "finding") + " open");
    const c = view.task_counts;
    if (box.kind === "foreach" && c.total > 0) {
      parts.push(c.done + " of " + c.total);
      if (c.blocked > 0) parts.push(c.blocked + " blocked");
      if (!box.closed && shown) parts.push("shows " + shown.slug);
    }
    if (n.returns > 0) parts.push("returned " + n.returns + "×");
    const done = doneOf(n.state, held);
    if (done) parts.push(done);
    return parts.join(" · ");
  }

  // stageMark is the mark of a stage of the layout, open or closed; open is the layout with nothing closed.
  function stageMark(view, stage, open, now) {
    const nodes = view.nodes.filter((n) => stage.nodes.includes(n.id));
    if (nodes.length === 0) return NONE;
    const states = nodes.map((n) => n.state);
    let s = ORDER.find((o) => states.includes(o));
    if (!s) {
      if (states.every((x) => x === "skipped")) s = "skipped";
      else if (states.every((x) => x === "done" || x === "skipped")) s = "done";
      else s = "todo";
    }
    const figures = stageTime(view, stage.nodes, open, now);
    const parts = [];
    const returns = nodes.reduce((sum, n) => sum + n.returns, 0);
    if (returns > 0) parts.push("returned " + returns + "×");
    const done = doneOf(s, nodes);
    if (done) parts.push(done);
    return { state: s, time: figures.ms, wait: figures.wait, sent: figures.sent, words: parts.join(" · ") };
  }

  function marks(view, layout, task, now, open) {
    const got = new Map();
    if (!layout) return got;
    const plan = open || layout;
    const boxes = new Map(layout.boxes.map((b) => [b.id, b]));
    const nodes = new Map(view.nodes.map((n) => [n.id, n]));
    const tasks = view.tasks || [];
    const shown = (task && tasks.find((t) => t.slug === task)) || tasks.find((t) => t.status === "doing") || null;
    const copies = new Map(shown ? shown.nodes.map((n) => [n.id, n]) : []);
    function inBody(box) {
      for (let p = boxes.get(box.parent); p; p = boxes.get(p.parent)) if (p.kind === "foreach") return true;
      return false;
    }
    // held are the nodes of the view a loop or a fanout holds in open, at any depth, outside the body of a foreach.
    const all = new Map(plan.boxes.map((b) => [b.id, b]));
    function held(box) {
      if ((box.kind !== "loop" && box.kind !== "fanout") || inBody(box)) return [];
      const under = (b) => {
        for (let p = all.get(b.parent); p; p = all.get(p.parent)) if (p.id === box.id) return true;
        return false;
      };
      return plan.boxes.filter(under).map((b) => nodes.get(b.id)).filter((n) => n);
    }
    function mark(box) {
      if (got.has(box.id)) return got.get(box.id);
      const stage = box.kind === "stage" ? layout.stages.find((s) => s.id === box.id) : null;
      const body = inBody(box);
      const n = body ? copies.get(box.id) : nodes.get(box.id);
      let m = NONE;
      if (stage) m = stageMark(view, stage, plan, now);
      else if (body && !shown) m = NONE;
      else if (n) {
        m = { state: n.state, time: n.first ? total(n.time, now) : null, wait: null, sent: n.rejections, words: nodeWords(n, box, view, shown, held(box)) };
      } else if (boxes.has(box.parent)) m = Object.assign({}, NONE, { state: mark(boxes.get(box.parent)).state });
      got.set(box.id, m);
      return m;
    }
    for (const box of layout.boxes) mark(box);
    for (const stage of layout.stages) got.set(stage.id, stageMark(view, stage, plan, now));
    return got;
  }

  // ---- The tables: see the top of this file.

  const TASK_WORDS = { todo: "to do", doing: "running", done: "done", blocked: "blocked" };
  const RESULT_WORDS = { "gave-up": "gave up", "sent-back": "sent back" }; // the other results are their own words

  function two(n) {
    return String(n).padStart(2, "0");
  }

  // clock is the time of a date of the view (ms) in the page's time zone, HH:MM:SS, with its date before it when that
  // is not the date of now.
  function clock(ms, now) {
    const d = new Date(ms), n = new Date(Number(now));
    const time = two(d.getHours()) + ":" + two(d.getMinutes()) + ":" + two(d.getSeconds());
    if (d.getFullYear() === n.getFullYear() && d.getMonth() === n.getMonth() && d.getDate() === n.getDate()) return time;
    return d.getFullYear() + "-" + two(d.getMonth() + 1) + "-" + two(d.getDate()) + " " + time;
  }

  // row makes a row of pairs [key, value]: a list of { key, value }, each value a text, as the view holds it.
  function row(pairs) {
    return pairs.map((p) => ({ key: p[0], value: String(p[1]) }));
  }

  function waitingTask(view) {
    return view.run.state === "stopped" && view.waiting && view.waiting.task ? view.waiting.task : "";
  }

  function taskRow(t, now, waits) {
    const loops = t.nodes.filter((n) => n.loop && n.loop.attempt > 0);
    const loop = loops.find((n) => n.id === t.step) || loops[loops.length - 1];
    const ran = t.time.ms > 0 || !!t.time.since;
    const status = t.slug === waits ? "waiting for you" : TASK_WORDS[t.status] || t.status;
    return row([["Task", t.slug], ["Title", t.title], ["Status", status], ["Step", t.step || ""],
      ["Attempt", loop ? loop.loop.attempt + " of " + loop.loop.limit : ""], ["Time", ran ? span(total(t.time, now)) : ""], ["Note", t.why || ""]]);
  }

  function itemRow(it, now) {
    return row([["Item", it.id], ["State", markWord(it.state)], ["Attempt", it.attempt], ["Time", it.runs.length > 0 ? span(total(it.time, now)) : ""],
      ["Note", it.note || ""]]);
  }

  function runRow(r, now) {
    return row([["Attempt", r.attempt > 0 ? r.attempt : ""], ["Start", clock(at(r.start), now)], ["Time", span(total(r.time, now))],
      ["Result", RESULT_WORDS[r.result] || r.result], ["Note", r.note || ""]]);
  }

  function sessionRow(s, view, now) {
    const t = s.task ? view.tasks.find((x) => x.slug === s.task) : null;
    return row([["Task or item", s.task || s.item || ""], ["Node", s.box], ["Role", s.role], ["Attempt", s.loop ? s.loop.attempt + " of " + s.loop.limit : s.attempt],
      ["Attempt's time", span(Number(now) - at(s.loop ? s.loop.since : s.since))], ["Task's time", t ? span(total(t.time, now)) : ""]]);
  }

  const ANSWERS = { approved: "approved", rejected: "sent back", waiting: "waiting for you" };

  // answers gives each answer a person gave or owes at a gate, the gates of the tasks too, in the order they came:
  // { node, task, result, start, end, note }. end is the page's milliseconds of the answer, or null for one owed.
  function answers(view) {
    const out = [];
    const add = (n, task) => {
      for (const r of n.runs) {
        if (!ANSWERS[r.result]) continue;
        const start = at(r.start);
        out.push({ node: n.id, task: task, result: r.result, start: start, end: r.result === "waiting" ? null : start + r.time.ms, note: r.note || "" });
      }
    };
    for (const n of view.nodes) add(n, "");
    for (const t of view.tasks || []) for (const n of t.nodes) add(n, t.slug);
    return out.sort((a, b) => a.start - b.start);
  }

  function gateRow(a, now) {
    return row([["Gate", a.node], ["Task", a.task], ["Answer", ANSWERS[a.result]], ["When", clock(a.end === null ? a.start : a.end, now)], ["Note", a.note]]);
  }

  function unplacedRow(u, now) {
    const lines = u.lines.map((l) => "#" + l.seq + " " + l.event + " at " + clock(at(l.time), now));
    if (u.count > u.lines.length) lines.push("…and " + (u.count - u.lines.length) + " more");
    return row([["Name", u.name], ["Lines", u.count], ["The lines", lines.join("\n")]]);
  }

  function rows(view, what, now, id, task) {
    const tasks = view.tasks || [];
    if (what === "tasks") return tasks.map((t) => taskRow(t, now, waitingTask(view)));
    if (what === "gates") return answers(view).map((a) => gateRow(a, now));
    if (what === "sessions") return (view.sessions || []).map((s) => sessionRow(s, view, now));
    if (what === "unplaced") return (view.unplaced || []).map((u) => unplacedRow(u, now));
    const node = view.nodes.find((n) => n.id === id);
    if (what === "items") return node && node.items ? node.items.map((it) => itemRow(it, now)) : [];
    if (what !== "runs") return [];
    const shown = (task && tasks.find((t) => t.slug === task)) || tasks.find((t) => t.status === "doing") || null;
    const n = node || (shown && shown.nodes.find((x) => x.id === id));
    return n ? n.runs.map((r) => runRow(r, now)) : [];
  }

  function noRuns(view, id, task) {
    const tasks = view.tasks || [];
    if (view.nodes.some((n) => n.id === id) || !tasks.some((t) => t.nodes.some((n) => n.id === id))) return "It has not run.";
    const shown = (task && tasks.find((t) => t.slug === task)) || tasks.find((t) => t.status === "doing") || null;
    return shown ? "It has not run in the task " + shown.slug + "." : "Pick a task in the tasks table to see its runs.";
  }

  function ledgerWords(view) {
    const l = view.ledger;
    if (!l || !(l.unreadable > 0)) return "";
    return "Lines of the ledger that do not parse: " + l.unreadable + (l.first_unreadable ? ", the first at line " + l.first_unreadable : "") +
      ". The view leaves them out, and does not verify the ledger: ygg metrics verifies it.";
  }

  // why is the sentence of the run's state.
  function why(view, now) {
    const r = view.run;
    const said = [];
    if (r.state === "stopped" && view.waiting) said.push("It waits at " + view.waiting.node + ".");
    const more = besides(view, now);
    if (more) said.push(more);
    return said.join(" ");
  }

  // besides is why without the gate the run waits at: the sentences of a pause, a run no process holds, a run the
  // page cannot tell of, and the error of a run.
  function besides(view, now) {
    const r = view.run;
    const said = [];
    if (r.state === "paused" && r.paused) {
      said.push("Paused at " + r.paused.node + " for " + span(Number(now) - at(r.paused.since)) + ": " + r.paused.reason);
    }
    if (r.state === "interrupted") said.push("No process holds the run, and it did not end.");
    if (r.state === "unknown") said.push("The page cannot tell whether a process holds the run.");
    if (r.error) said.push("Error: " + r.error);
    return said.join(" ");
  }

  // shellWord is a word as a shell reads it: as it is when it holds only letters, digits and . _ / -, else in single
  // quotes, so that a command the person pastes runs with the run's id and the gate's node, and nothing else.
  function shellWord(text) {
    const word = String(text);
    return /^[A-Za-z0-9._/-]+$/.test(word) ? word : "'" + word.split("'").join("'\\''") + "'";
  }

  // gateWords are the words of a run that waits at a gate: the banner's sentence and the commands that answer it, or
  // "" and [] when it waits at none.
  function gateWords(view) {
    const w = view.run.state === "stopped" ? view.waiting : null;
    if (!w) return { waits: "", answers: [] };
    const at = shellWord(view.run.id) + " " + shellWord(w.node);
    return {
      waits: "Waiting for you at " + w.node + (w.task ? ", in the task " + w.task : "") + ".",
      answers: ["ygg approve " + at, "ygg reject " + at + ' --reason "..."'],
    };
  }

  function top(view, layout, now) {
    const r = view.run;
    const time = total(r.time, now), wait = total(r.waiting_for_person, now), stopped = total(r.stopped_time, now);
    const extra = [];
    if (wait >= SECOND) extra.push(span(wait) + " waiting for a person");
    if (stopped >= SECOND) extra.push(span(stopped) + " stopped");
    const last = r.last_event ? Math.max(0, Number(now) - at(r.last_event)) : null;
    const stale = r.state === "running" && last !== null && last >= STALE;
    const stage = stageOf(view, layout, now);
    let stageWords = "";
    if (stage) {
      stageWords = "Stage: " + stage.name;
      if (stage.ms !== null) stageWords += ", for " + span(stage.ms);
      if (stage.wait >= SECOND) stageWords += " (" + span(stage.wait) + " waiting for a person)";
    }
    const c = view.task_counts;
    const waits = waitingTask(view) && (view.tasks || []).some((t) => t.slug === waitingTask(view) && t.status === "doing") ? 1 : 0;
    const lead = NOW[r.state] || String(r.state);
    const gate = gateWords(view);
    return {
      run: "Run " + r.id,
      graph: r.graph_version ? r.graph + " " + r.graph_version : r.graph,
      state: stateWord(r.state),
      why: why(view, now),
      time: span(time) + (extra.length > 0 ? " (" + extra.join(", ") + ")" : ""),
      spend: (r.usage.cost_estimated ? "about " : "") + r.usage.cost_usd.toFixed(2) + " USD",
      last: last === null ? "no event yet" : stale ? "no new event for " + span(last) : "last event " + span(last) + " ago",
      stale: stale,
      stage: stageWords,
      tasks: c.total > 0 ? "Tasks: " + c.done + " done · " + (waits ? waits + " waiting for you · " : "") + (c.doing - waits) + " running · " + c.blocked + " blocked · " + c.todo + " to do (of " + c.total + ")" : "",
      outcome: r.state === "done" ? outcome(view, now) : "",
      now: lead,
      title: lead + " · Run " + r.id + " · " + PAGE,
      said: "Run " + r.id + ": " + lead.toLowerCase() + (r.state === "stopped" && view.waiting ? " at " + view.waiting.node : "") + ".",
      waits: gate.waits,
      answers: gate.answers,
      besides: besides(view, now),
      ms: { time: time, wait: wait, stopped: stopped, last: last, stage: stage ? stage.ms : null, stageWait: stage ? stage.wait : 0 },
    };
  }

  // outcome is the sentence of a run that is done: when it finished, the answers at its gates and its tasks.
  function outcome(view, now) {
    const said = [];
    const got = answers(view);
    const yes = got.filter((a) => a.result === "approved").length, no = got.filter((a) => a.result === "rejected").length;
    if (yes + no > 0) said.push(counted(yes, "gate") + " approved" + (no > 0 ? ", " + no + " sent back" : "") + ".");
    const c = view.task_counts;
    if (c.total > 0) said.push(c.done + " of " + counted(c.total, "task") + " done" + (c.blocked > 0 ? ", " + c.blocked + " blocked" : "") + ".");
    const end = view.run.last_event ? "Finished at " + clock(at(view.run.last_event), now) + "." : "Finished.";
    return [end].concat(said).join(" ");
  }

  // ---- The gate: see the top of this file.

  function cut(text) {
    const t = String(text).trim();
    return Array.from(t).length > CUT ? Array.from(t).slice(0, CUT - 1).join("") + "…" : t;
  }

  function gate(view) {
    const w = view.run.state === "stopped" ? view.waiting : null;
    const none = { why: "", decides: [], more: 0, rejects: "", file: "" };
    if (!w) return none;
    const lines = String(w.text || "").split("\n");
    const why = [], happened = [];
    let section = "", mode = "", kind = "", rejects = "", text = "";
    const title = /^# Approval point \S+ \(([^)]+)\)/.exec(lines[0] || "");
    if (title) kind = title[1];
    for (const l of lines) {
      if (/^## /.test(l)) {
        section = l.slice(3).trim();
        continue;
      }
      let m = /^- (?:Why|Reason): (.+)$/.exec(l);
      if (m) why.push(cut(m[1]));
      m = /^- Mode: (\S+)/.exec(l);
      if (m && !section) mode = m[1];
      m = /^A rejection re-runs (\S+) with the reason\./.exec(l);
      if (m) rejects = m[1];
      if (section === "What happened") {
        if (/^- /.test(l)) happened.push(cut(l.slice(2)));
        else if (/^\S/.test(l) && !text) text = cut(l);
      }
    }
    if (happened.length === 0 && text) happened.push(text);
    if (why.length === 0 && mode && kind) why.push("the run is in " + mode + " mode, which stops at the " + kind + " gate for a person");
    return { why: why.join("; "), decides: happened.slice(0, 3), more: Math.max(0, happened.length - 3), rejects: rejects, file: w.file || "" };
  }

  // ASIDE are the sections of a gate's file that say nothing of what the gate decides on (internal/engine/gates.go and
  // escalation.go): what ran, which decision reads in its own way; the cost; how to answer; a task that is blocked;
  // and the command that serves the screens.
  const ASIDE = new Set(["What happened", "Cost so far", "Decide", "Blocked", "Review the screens"]);

  function decision(view) {
    const w = view.run.state === "stopped" ? view.waiting : null;
    if (!w) return { lead: "", items: [], more: 0 };
    const said = [];
    let name = "", body = [];
    const close = () => {
      const words = name && !ASIDE.has(name) ? concludes(name, body) : "";
      if (words) said.push(words);
    };
    for (const l of String(w.text || "").split("\n")) {
      if (/^## /.test(l)) {
        close();
        name = l.slice(3).trim();
        body = [];
      } else body.push(l);
    }
    close();
    if (said.length > 0) return { lead: "It decides on", items: said.slice(0, 3), more: Math.max(0, said.length - 3) };
    const g = gate(view);
    if (g.decides.length === 0) return { lead: "", items: [], more: 0 };
    return { lead: "What happened", items: g.decides.map(briefly), more: g.more };
  }

  // concludes says what a section of a gate's file concludes, after its name: its verdict line, else its first line.
  function concludes(name, body) {
    const verdict = body.map((l) => /^(?:- )?(?:The verdict|Verdict): (.+)$/.exec(l)).find(Boolean);
    let words = verdict ? verdict[1] : "";
    if (!words) {
      const first = body.find((l) => l.trim() !== "");
      if (!first) return "";
      words = first.replace(/^- /, "");
      const items = body.filter((l) => /^- /.test(l)).length;
      if (/^- /.test(first) && items > 1) words = words.trim().replace(/[.:]$/, "") + " (and " + (items - 1) + " more)";
    }
    return cut(name + ": " + words.trim().replace(/[.:]$/, ""));
  }

  // briefly makes an item of "What happened" short: "ui-docs (publish, attempt 1): 15 file(s) under docs: docs/a.json,
  // docs/b.md" is "ui-docs: 15 file(s) under docs". An item the engine did not write so stays as it is.
  function briefly(item) {
    const m = /^(\S+) \([^,()]+, attempt (\d+)\): (.*)$/.exec(item);
    if (!m) return item;
    const at = m[3].indexOf(": "), summary = at >= 0 && m[3].slice(at + 2).includes("/") ? m[3].slice(0, at) : m[3];
    return m[1] + (m[2] === "1" ? "" : " (attempt " + m[2] + ")") + ": " + summary;
  }

  // ---- Since you last looked: see the top of this file.

  // names says a list of names in a sentence: "a", "a and b", "a, b and c", and past three "a, b, c and 2 more".
  function names(list) {
    if (list.length > 3) return list.slice(0, 3).join(", ") + " and " + (list.length - 3) + " more";
    if (list.length < 2) return list.join("");
    return list.slice(0, -1).join(", ") + " and " + list[list.length - 1];
  }

  function since(view, mark, now) {
    if (!mark || !(mark.ms > 0)) return "";
    const after = (t) => t && at(t) > mark.ms;
    const said = [];
    const got = answers(view).filter((a) => a.end !== null && a.end > mark.ms);
    for (const result of ["approved", "rejected"]) {
      const gates = got.filter((a) => a.result === result).map((a) => (a.task ? a.task + " " : "") + a.node);
      if (gates.length > 0) said.push(names(gates) + " " + ANSWERS[result]);
    }
    const answered = new Set(answers(view).map((a) => a.node));
    for (const s of ["done", "failed"]) {
      const ended = view.nodes.filter((n) => n.state === s && after(n.last) && !answered.has(n.id)).map((n) => n.id);
      if (ended.length > 0) said.push(names(ended) + " " + s);
    }
    const tasks = (view.tasks || []).filter((t) => t.status === "done" && t.nodes.some((n) => after(n.last)));
    if (tasks.length > 0) said.push(counted(tasks.length, "task") + " done");
    const r = view.run;
    let state = "";
    if (mark.state && mark.state !== r.state) {
      const then = r.state === "stopped" ? "now waits for you" : "is now " + stateWord(r.state);
      state = " It was " + stateWord(mark.state) + ", and " + then + ".";
    }
    if (said.length === 0 && !state) return "";
    const head = (mark.away ? "Since you last looked at " : "Since you opened the run at ") + clock(mark.ms, now);
    return head + (said.length > 0 ? ": " + said.join("; ") + "." : ".") + state;
  }

  // ---- The place: see the top of this file.

  function place(view) {
    const r = view.run, ids = [];
    if (r.state === "done") return { ids: ids, go: "" };
    if (r.current && r.current.body) ids.push(r.current.body);
    if (r.current && r.current.top && !ids.includes(r.current.top)) ids.push(r.current.top);
    const gate = r.state === "stopped" && view.waiting ? view.waiting.node : "";
    if (gate && !ids.includes(gate)) ids.push(gate);
    if (ids.length === 0) return { ids: ids, go: "" };
    return { ids: ids, go: gate ? "Go to the gate" : "Go to the node" };
  }

  globalThis.YggWatch = {
    total: total,
    every: every,
    top: top,
    marks: marks,
    span: span,
    stateWord: stateWord,
    markWord: markWord,
    markParts: markParts,
    markText: markText,
    rows: rows,
    noRuns: noRuns,
    ledgerWords: ledgerWords,
    place: place,
    changed: changed,
    turns: turns,
    updated: updated,
    waitingTask: waitingTask,
    gate: gate,
    decision: decision,
    since: since,
  };
})();
