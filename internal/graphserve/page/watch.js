// What the graph editor's page shows of a run (watch spec §3.10): the top line of a run view (ygg.run-view/v1), its
// times, and how often the page asks for it again. It draws nothing and knows nothing of the browser; the page draws
// from what it gives, and holds no rule of a run. It is loaded after layout.js, whose stages it reads.
//
//   YggWatch.total(time, now)         ->  the milliseconds of a time of the view at now
//   YggWatch.every(view)              ->  the milliseconds to the next request, or 0 to stop asking
//   YggWatch.top(view, layout, now)   ->  the top line, as below
//   YggWatch.span(ms)                 ->  a time in the page's words: 12 s, 9m, 1h 52m, 2d 3h
//   YggWatch.stateWord(state)         ->  the word of a run's state, as the top line and the list of runs say it
//
// now is the page's clock, in milliseconds (Date.now()). layout is what YggLayout.layout gives for the map of the
// pack the run pinned, with nothing closed, or null when the pack gives no map.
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

  // stageOf gives the stage of current, or current.top as its own stage when no stage of the layout holds it: { name,
  // staged, ms, wait }, or null with no current. ms is null while no node of it has started. wait is the totals of its
  // top-level gates, and the wait under way of a run that waits at a gate that is none of them, from waiting.since.
  function stageOf(view, layout, now) {
    const current = view.run.current;
    if (!current) return null;
    const stage = layout ? layout.stages.find((s) => s.nodes.includes(current.top)) : undefined;
    const ids = stage ? stage.nodes : [current.top];
    const kinds = new Map(layout ? layout.boxes.map((b) => [b.id, b.kind]) : []);
    const nodes = view.nodes.filter((n) => ids.includes(n.id));
    const waiting = view.run.state === "stopped" ? view.waiting : null;
    let first = null, last = null, runs = false, wait = 0, counted = false;
    for (const n of nodes) {
      if (n.first) first = first === null ? at(n.first) : Math.min(first, at(n.first));
      if (n.last) last = last === null ? at(n.last) : Math.max(last, at(n.last));
      if (n.time.since) runs = true;
      if (kinds.get(n.id) === "gate" || (stage && n.id === stage.gate)) {
        wait += total(n.time, now);
        counted = counted || (waiting !== null && n.id === waiting.node);
      }
    }
    if (waiting && !counted) wait += Math.max(0, Number(now) - at(waiting.since));
    let ms = null;
    if (first !== null) ms = Math.max(0, (runs ? Number(now) : last === null ? first : last) - first);
    return { name: stage ? stage.name : current.top, staged: !!stage, ms: ms, wait: wait };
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

  globalThis.YggWatch = { total: total, every: every, top: top, span: span, stateWord: stateWord };
})();
