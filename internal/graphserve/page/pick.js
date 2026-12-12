// The pick of the graph editor's map: what each box of the layout stands for in a view document
// (ygg.graph-view/v1), and the words the page says of it. It draws nothing and knows nothing of the browser; the
// page draws from what it gives. It is loaded after layout.js, whose key of a reviewer it uses.
//
//   YggPick.index(view)                   ->  a Map from an id that can be picked to { key, node, loop, frame }
//   YggPick.order(boxes, index, stages)   ->  the boxes of a layout in the view's order
//   YggPick.about(box, found, view, realms, stages)  ->  { look, name or word, note, says }, and holds or closes, as below
//   YggPick.aboutStage(stage, view)       ->  the same, for a stage of the layout, open or closed
//   YggPick.checksOf(loop, view, realms)  ->  { names, realm }
//   YggPick.checksWords(checks), YggPick.attemptsWords(loop), YggPick.given(node, key)
//   YggPick.arrowLook(arrow)              ->  "line", "line back", "line implied" or "line return": the look of an arrow of the layout
//   YggPick.arrowWords(arrow, index)      ->  the words on an arrow of the layout
//   YggPick.head(found, store)            ->  { id, kind, lines, about }
//   YggPick.rows(found, view, store)      ->  the rows of the fields, each a row as below
//   YggPick.realmNotice(view, store)      ->  null, or { realm, loops, words }, as below
//   YggPick.realmWords(store)             ->  { line, empty }, as below
//   YggPick.legend(store)                 ->  the entries of the legend, each { look, name, about }, as below
//   YggPick.frames(view)                  ->  the ids of the top-level frames
//   YggPick.folds(view, stages)           ->  the ids of what opens and closes: the stages, and the frames in none
//   YggPick.foldOf(found, stages)         ->  what must be open for the box of a pick to be drawn
//   YggPick.holds(node, view)             ->  the words of what a frame or a stage holds, for its closed box
//   YggPick.closedIn(view, before, closed, stages, stagesBefore)  ->  the ids of what a view is drawn closed with
//   YggPick.levelWords()                  ->  { overview, details }: the names of the level button, one for each word it shows
//   YggPick.level(folds, closed)          ->  the level word: overview when folds is not empty and none is in closed (a Set), else details
//   YggPick.wheelScale(scale, deltaY, deltaMode)  ->  the scale after a turn of the wheel, as below
//   YggPick.ZOOM_STEP, ZOOM_MOST, ZOOM_LEAST      ->  the step of the buttons + and -, and the most and least scale of a turn
//   YggPick.fitWords()                    ->  the name of the Fit button, which aria-pressed says is on or off
//   YggPick.beyond(boxes, seen)           ->  { left, right, up, down }: how many boxes lie, all or in part, past each edge
//   YggPick.under(boxes, cue, side, seen) ->  how many boxes a cue lies over that beyond does not count past its edge
//   YggPick.edgeWords(side, n)            ->  { text, name }: the words of the cue at an edge of the map, as below
//   YggPick.refusal(text, dir, ids)       ->  { parts, fix }: a refusal of the verdict as the page shows it, as below
//
// A refusal (DESIGN.md, Verdict)
//
// refusal reads the words of a check that refused a pack, as the server gives them, for a person who must fix it.
// dir is the pack's folder and ids the ids of its nodes. parts are the words in order, each { text } or { node }: a
// path in dir is written from dir (graph.yaml, not its whole path), and "node <id>" of a node of the pack is a part
// of its own, which the page draws as a button that picks the node. fix is a sentence that says how to fix it, for the
// refusals of the checks odin makes that it knows (internal/run/graphchecks.go and run.go, and the pack's schema),
// and "" for any other: the page then says only what the check said. The words are kept: only paths are made
// shorter, and nothing is added inside them.
//
// The index
//
// - A node is found by its id, and its key is its id. node is the node of the view; loop is null.
// - A reviewer of a loop is found by its session key, YggLayout.sessionKey(loop id, reviewer id), and by nothing
//   else: the view gives a reviewer the id the file gives it, which another reviewer of another loop, or a node,
//   may have too. The layout names the reviewer's box by the same key. node is the reviewer; loop is its loop.
// - The three inner boxes of a loop, <loop>#implementer, <loop>#checks and <loop>#reviewers, are found by their
//   ids and give the loop: key is the loop's id.
// - key is what the page keeps as the pick. The ids are in the view's order: a node, then for a loop its three
//   inner boxes and its reviewers, then what a foreach or a fanout holds. It follows what the layout draws:
//   reviewers of a node that is no loop, and a body of a node that is no foreach or fanout, are not in it.
// - An id that is there twice finds the first.
// - frame is the id of the top-level frame that holds what the id picks, or "" when none does: the page opens that
//   frame before it picks. See "Two levels" below.
//
// realms are the realms of the store document (ygg.graph-store/v1), each { name, version, checks }.
//
// The fields
//
// found is what the index gives for a pick, and store is the store, or null when the page has none. head is the
// first line of the fields: the key of what is picked, its kind, its lines in the file, and in about the sentence of
// the kind. rows are the keys under it: one row for each key the file writes, in the file's order, then one for each
// key the contract gives and the file does not write. Every word and every choice of the fields is made here; the
// page draws the rows as they are. A row:
//
//   key      the key as the file writes it; "" for a row that is an entry or a note, not a key
//   value    what the file or factory.yaml holds: for a key, the value as JSON; "" for a row that has a note
//   note     the page's own words in the place of a value, where the file holds none to show; else "". A row has
//            a value or a note, never both. The page draws a value in the mono font and a note in the interface's
//   about    the sentence that explains the row, from the words of the store (store.about); "" when it has none
//   implied  true for a key the contract gives and the file does not write
//   rows     the rows under this one
//   opens    for a row that opens a prompt, what to ask the server for: { node } or { node, realm }; else null
//   picks    for a row that picks a node, the id to pick; else empty
//   says     the name of the row's button for a screen reader, when it opens or picks; else empty
//   label    what the page calls the prompt that the row opens, over its text; else empty
//
// - role has under it what factory.yaml gives the role (the store's roles): agent, model, then reasoning, images and
//   inactivity where they are set. A role with an empty model, as a scripted role has, has the note "no model" for
//   it. A role the store lacks has one row whose note says so.
// - input has under it a row for each entry. An entry that names a node picks it, and about says the node's output,
//   which for a fanout is what it assembles, with the sentence of that contract. An entry that is a built-in source
//   has the source's sentence.
// - output has the sentence of its contract, and the key's own when the store has none for the contract.
// - prompt opens the prompt of what is picked, by its key. A loop with realm: leaf and no prompt of its own has a row
//   for it among the keys the contract gives. The file holds no prompt for it, so the row has a note and no value:
//   it opens the implementer prompt of the realm the view was checked with, the one picked in the realm preview,
//   and with no such realm it opens nothing and its note says why.
// - A store with no words, and no store, give the same rows with every about empty.
//
// The realm preview
//
// realmNotice is what the page says under the top bar when a realm is picked: null with none (the view's verdict
// names no realm), else { realm, loops, words }. realm is the realm's name. words is the notice's sentence: what the
// realm changes in this graph. loops is each loop of the view with realm: leaf, at any depth and in the view's order,
// as { id, checks, says, words }: checks are the names the store's realm of that name gives, in order (none for a realm
// the store lacks), says is the name of the loop's button for a screen reader, and words is the number of the checks
// and their names, or "no checks". realmWords is what the page says of the picker, under it: line says what the preview is
// for, and empty says why the picker holds no realm, or is "" when it holds one (and with no store).
//
// The legend
//
// legend is the list of the legend's entries, in order, each { look, name, about }: look is what the page draws the
// sample with, name is the word a person reads, about is one sentence. look is a look about gives a box ("box agent",
// "box step", "gate", "frame", "frame dashed"), "closed" for the box of a closed frame, "line", "line back", "line
// implied" or "line return" for an arrow, and "picked" for the mark of what is picked. A kind that has a sentence in the store has an entry named by it, with the store's
// sentence whole; a look that several kinds share (the two dashed frames, the agent's box of an agent and a
// reviewer) has an entry for each. The kinds of the step's look share one entry, "step", whose kinds lists them, worked
// out with about, and whose sentence is the page's, about the map only. The sentence of a node kind is the store's,
// "" with no words; the sentences of the lines and of the mark are the page's. A test asks that every look and every
// kind of arrow has an entry, and that every kind of the store is reachable. The look "closed" is the box of a
// closed frame, "stage" the box of a closed stage and "stage open" the mark of an open one: their sentences are the
// page's, since a stage is the page's drawing and no kind of the contract. Last come the marks of a run (watch spec
// §3.10): an entry for each of the eight states of a node, whose look is "run-mark state-" and the state, named with
// the word the map writes beside the glyph (YggWatch.markWord, which a test holds equal), with a sentence of the
// page's that says the glyph and what the state means. Then the serpent (DESIGN.md, The Serpent Rule), open and
// closed: the looks "serpent open" and "serpent closed", which stand for the run's serpent on its top line and a
// loop's in place of the glyph of its state, with sentences of the page's.
//
// The arrows
//
// arrowLook is the look the page draws an arrow of the layout with: "line implied" for one the contract implies and
// no line of the file writes, "line back" for a way back (back_to, reruns), "line return" for a loop's return, the
// arrow of the findings from its reviewers back to its implementer, which ends in a serpent's head (DESIGN.md, The
// Serpent Rule), and "line" for every other. arrowWords is
// what the arrow says: its kind in words, with " (implied)" after it for an implied one, and on the arrow from a
// loop's reviewers back to its implementer the attempts of the loop, which the index gives (index is what
// YggPick.index gave for the view). The page decides neither: it draws what these give, and the legend has an entry
// for every look arrowLook gives. One more look of a line is one more case here and one more entry of the legend,
// and the test of the legend fails until both are there.
//
// Two levels
//
// A top-level frame is a loop, a foreach or a fanout of the view's first list: frames gives their ids, in the view's
// order. The page draws each open or closed (YggLayout.layout(view, closed)), and what it decides of them is decided
// here.
//
// - What a frame holds, for the index: everything in the body of a top-level foreach or fanout, at every depth,
//   with the inner boxes and the reviewers of a loop in it, and the reviewers of a top-level loop. The three inner
//   boxes of a top-level loop pick the loop itself, whose box is there when it is closed: no frame holds them.
// - about of the box of a closed frame (box.closed) gives the look of the frame with "closed" in place of "frame", so
//   a closed foreach is dashed as an open one is; its id as name; the note of the open frame, which is its kind;
//   holds, the words of holds(node); and says, the open frame's name, then ", closed, holds " and those words.
// - about of an open frame of the top level also gives closes: the name of the button that closes it. No other box
//   has it.
// - closedIn says which frames a view is drawn closed with. A pack opens with every top-level frame closed (before
//   is null). A view of the pack that was on screen, with another realm or read again, keeps what was open: before
//   is the view that was on screen and closed the ids that were closed in it, and the frames that were closed, or
//   were not there, are closed.
//
// Stages
//
// The layout works the stages out (YggLayout.layout(view, closed).stages); this file takes them as they are and
// works none out again. A stage opens and closes as a frame does, so the page treats both alike, as folds: a fold is
// a stage, or a top-level frame that is in no stage. A frame inside a stage is not a fold: it is open whenever its
// stage is, and nothing closes it alone.
//
// - folds(view, stages) are the ids of the folds, in the view's order, a stage at the place of its first node. It is
//   what Overview closes, and closedIn takes folds in the place of frames when it is given the stages of the view and
//   of the view before (stages and stagesBefore). With no stages both are as above.
// - foldOf(found, stages) is the fold that must be open for the box of a pick to be drawn: the stage that holds its
//   top-level node, else the top-level frame that holds it (frame in the index), else "".
// - holds(stage, view) counts a stage's top-level nodes as holds counts a frame's: "3 nodes: 1 gate".
// - about(box, found, view, realms, stages): a top-level frame in a stage has no closes. The box of a closed stage
//   (kind "stage", which the index does not have: a stage is not picked) is what aboutStage gives for it.
// - aboutStage(stage, view) is what a stage shows. Closed: the look "stage", its name, the note "stage", holds, and
//   says, "stage " and its name, then ", closed, holds " and those words. Open, for its mark: the look "stage open",
//   its name, the note "stage", says, "stage " and its name, and closes, the name of the button that closes it.
// - order(boxes, index, stages) puts the box of a closed stage at the place of its first node.
//
// The edges
//
// The map is larger than its area more often than not, and its area shows no scroll bar (spec §3.6), so the page
// says at each edge of what is seen how much of the map lies past it (DESIGN.md, The map: the edges).
//
// - beyond(boxes, seen) counts, for each side, the boxes that are not all on this side of that edge of seen: left,
//   right, up and down. A box is { x, y, w, h } and seen is { left, top, right, bottom }, in the same units (the
//   page gives both in the pixels of the screen). A box cut by an edge counts, for it shows only in part; a box past
//   two edges counts for both. An edge it misses by less than EDGE_SLACK (a pixel the scale rounds) does not count.
// - under(boxes, cue, side, seen) counts the boxes a shown cue lies over, all or in part, that are not past its side
//   of seen: what beyond does not count. The cue is { left, top, right, bottom }, in the units of the boxes. The cue
//   is opaque, so a box under it is not seen, and the page adds these to the cue's count.
// - edgeWords(side, n) gives the words of the cue at that edge: text, what it shows beside the arrow page.html draws
//   past the edge ("3 more"); and name, what a screen reader says, which starts with the same words and says which
//   way: "3 more boxes to the right", "1 more box above", "2 more boxes below", "4 more boxes to the left". With n 0,
//   or a side that is none of the four, both are "", and the page hides the cue.
(function () {
  "use strict";

  const INNER = ["#implementer", "#checks", "#reviewers"];
  const FRAMES = ["loop", "foreach", "fanout"];

  // index walks the view: frame is the top-level frame the nodes of a list are in, "" for the view's first list.
  function index(view) {
    const found = new Map();
    function add(id, key, node, loop, frame) {
      if (!found.has(id)) found.set(id, { key: key, node: node, loop: loop, frame: frame });
    }
    function walk(nodes, frame) {
      for (const node of nodes || []) {
        add(node.id, node.id, node, null, frame);
        if (node.kind === "loop") {
          for (const part of INNER) add(node.id + part, node.id, node, null, frame);
          for (const reviewer of node.reviewers || []) {
            const key = globalThis.YggLayout.sessionKey(node.id, reviewer.id);
            add(key, key, reviewer, node, frame || node.id);
          }
        }
        if (node.kind === "foreach" || node.kind === "fanout") walk(node.body, frame || node.id);
      }
    }
    walk(view.nodes, "");
    return found;
  }

  // frames gives the ids of the top-level frames, in the view's order: the nodes that open and close.
  function frames(view) {
    return (view.nodes || []).filter((node) => FRAMES.includes(node.kind)).map((node) => node.id);
  }

  // folds gives the ids of what opens and closes, in the view's order: each stage of the layout, at the place of its
  // first node, and each top-level frame that is in no stage. With no stages it is frames(view).
  function folds(view, stages) {
    const all = [];
    for (const node of view.nodes || []) {
      const stage = (stages || []).find((s) => s.nodes.includes(node.id));
      if (stage && !all.includes(stage.id)) all.push(stage.id);
      if (!stage && FRAMES.includes(node.kind)) all.push(node.id);
    }
    return all;
  }

  // foldOf gives the fold that must be open for the box of a pick to be drawn: the stage of its top-level node, else
  // its top-level frame, else "". found is what the index gives for the pick.
  function foldOf(found, stages) {
    const top = found.frame || found.key;
    const stage = (stages || []).find((s) => s.nodes.includes(top));
    return stage ? stage.id : found.frame;
  }

  // closedIn gives the ids of what a view is drawn closed with: every fold, but one that was open in the view that
  // was on screen. before is that view, or null for a pack that opens; closed are the ids that were closed in it;
  // stages and stagesBefore are the stages of the two views.
  function closedIn(view, before, closed, stages, stagesBefore) {
    const open = before ? folds(before, stagesBefore).filter((id) => !closed.includes(id)) : [];
    return folds(view, stages).filter((id) => !open.includes(id));
  }

  // order gives the boxes of a layout in the index's order, which the Tab key then follows: the layout puts a
  // node that reviews another in that one's column, wherever the view has it. The box of a closed stage has the place
  // of its first node.
  function order(boxes, found, stages) {
    const place = new Map();
    Array.from(found.keys()).forEach((id, i) => place.set(id, i));
    for (const stage of stages || []) place.set(stage.id, place.get(stage.nodes[0]));
    return boxes.slice().sort((a, b) => place.get(a.id) - place.get(b.id));
  }

  // given is the value of a field of a node: what the file gives it, else what the contract implies, else
  // undefined.
  function given(node, key) {
    const field = (node.fields || []).concat(node.implied || []).find((f) => f.key === key);
    return field ? field.value : undefined;
  }

  function counted(n, one, many) {
    return n + " " + (n === 1 ? one : many || one + "s");
  }

  // The kinds a closed frame names among the nodes it holds, in this order, each as one and as many: the kinds the
  // map draws with a shape of their own. They tell where the work is repeated and where a person decides.
  const HELD = [["foreach", "foreaches"], ["fanout", "fanouts"], ["loop", "loops"], ["gate", "gates"]];

  // holds says what a frame holds, for its box when it is closed.
  //
  // - A foreach or a fanout holds the nodes of its body at every depth: those in the body of a foreach or a fanout
  //   inside it count too. A reviewer of a loop is no node; its loop says it. The words are the number of the nodes,
  //   "no nodes", "1 node" or "7 nodes". Then, after a colon, the number of each kind of HELD that is among them, in
  //   that order: "7 nodes: 1 loop, 4 gates". The other kinds are not named, and with none of HELD among the nodes
  //   there is no colon: "2 nodes".
  // - A loop holds its implementer, its checks and its reviewers. Every loop has the first two, so the words are the
  //   number of its reviewers: "no reviewers", "1 reviewer" or "3 reviewers".
  // - Any other node holds nothing: "".
  // - A stage of the layout (it has nodes, the ids of its top-level nodes) holds those nodes, with view the view they
  //   are of. They are counted as the nodes of a body are, but not what they hold in turn: "3 nodes: 1 gate".
  function holds(node, view) {
    if (Array.isArray(node.nodes)) {
      const top = (view.nodes || []).filter((n) => node.nodes.includes(n.id));
      return heldWords(node.nodes.map((id) => top.find((n) => n.id === id).kind));
    }
    if (node.kind === "loop") {
      const reviewers = (node.reviewers || []).length;
      return reviewers === 0 ? "no reviewers" : counted(reviewers, "reviewer");
    }
    if (node.kind !== "foreach" && node.kind !== "fanout") return "";
    const kinds = [];
    (function count(body) {
      for (const inner of body || []) {
        kinds.push(inner.kind);
        if (inner.kind === "foreach" || inner.kind === "fanout") count(inner.body);
      }
    })(node.body);
    return heldWords(kinds);
  }

  // heldWords says how many nodes of these kinds there are, and of them the kinds of HELD.
  function heldWords(kinds) {
    const named = HELD.map((kind) => [kind, kinds.filter((k) => k === kind[0]).length])
      .filter((pair) => pair[1] > 0)
      .map((pair) => counted(pair[1], pair[0][0], pair[0][1]));
    return (kinds.length === 0 ? "no nodes" : counted(kinds.length, "node")) + (named.length > 0 ? ": " + named.join(", ") : "");
  }

  // levelWords gives the names of the level button, one for each word it shows (it closes or opens every stage and frame), for a screen reader.
  // Each starts with the word the button shows.
  function levelWords() {
    return { overview: "Overview: close every stage and every frame", details: "Details: open every stage and every frame" };
  }

  // level is the word of the one level button: "overview" when there are folds and every one is open, which is the
  // level the map is at, else "details". An id of closed that is no fold counts for nothing. The button shows the
  // word and its press moves the map to that word's level (page.js, showLevelWord).
  function level(folds, closed) {
    if (folds.length === 0) return "details";
    return folds.some(function (id) { return closed.has(id); }) ? "details" : "overview";
  }

  var ZOOM_STEP = 1.25, ZOOM_MOST = 2, ZOOM_LEAST = 0.25;

  // wheelScale is the scale after a turn of the wheel. A turn is px pixels: deltaY, times 100 / 3 when deltaMode is 1
  // (lines) and times 100 when it is 2 (pages). The factor is ZOOM_STEP ** (-px / 100), so a notch of 100 px up is one
  // step of +. A turn that crosses 1 stops on 1, and the result stays between ZOOM_LEAST and ZOOM_MOST, but a turn never moves the scale against its direction.
  function wheelScale(scale, deltaY, deltaMode) {
    var px = deltaMode === 1 ? deltaY * 100 / 3 : deltaMode === 2 ? deltaY * 100 : deltaY;
    var next = scale * Math.pow(ZOOM_STEP, -px / 100);
    if ((scale < 1 && next > 1) || (scale > 1 && next < 1)) next = 1;
    // the limits clamp only in the direction of the turn: a turn never moves the scale against it (a map fitted
    // below ZOOM_LEAST stays there for a turn down)
    return next < scale ? Math.min(scale, Math.max(ZOOM_LEAST, next)) : Math.max(scale, Math.min(ZOOM_MOST, next));
  }

  // fitWords gives the name of the Fit button for a screen reader. It starts with the word the button shows and says
  // nothing of on or off: the button says its state with aria-pressed.
  function fitWords() {
    return "Fit: keep the map fitted to its area";
  }

  // ---- The edges: see the top of this file.

  const EDGE_SLACK = 1;
  const SIDES = { left: "to the left", right: "to the right", up: "above", down: "below" };

  function beyond(boxes, seen) {
    const n = { left: 0, right: 0, up: 0, down: 0 };
    for (const b of boxes) {
      if (b.x < seen.left - EDGE_SLACK) n.left++;
      if (b.x + b.w > seen.right + EDGE_SLACK) n.right++;
      if (b.y < seen.top - EDGE_SLACK) n.up++;
      if (b.y + b.h > seen.bottom + EDGE_SLACK) n.down++;
    }
    return n;
  }

  function under(boxes, cue, side, seen) {
    const past = { left: (b) => b.x < seen.left - EDGE_SLACK, right: (b) => b.x + b.w > seen.right + EDGE_SLACK, up: (b) => b.y < seen.top - EDGE_SLACK, down: (b) => b.y + b.h > seen.bottom + EDGE_SLACK };
    if (!Object.hasOwn(past, side)) return 0;
    return boxes.filter((b) => !past[side](b) && b.x < cue.right && cue.left < b.x + b.w && b.y < cue.bottom && cue.top < b.y + b.h).length;
  }

  function edgeWords(side, n) {
    const way = Object.hasOwn(SIDES, side) ? SIDES[side] : "";
    if (!way || !(n > 0)) return { text: "", name: "" };
    return { text: n + " more", name: n + " more " + (n === 1 ? "box " : "boxes ") + way };
  }

  // attemptsWords says how often a loop tries, for the arrow from its reviewers back to its implementer.
  function attemptsWords(loop) {
    const attempts = given(loop, "attempts");
    return typeof attempts === "number" ? "up to " + counted(attempts, "attempt") : "findings";
  }

  // ---- The arrows: see the top of this file.

  const WAYS_BACK = ["back_to", "reruns"];
  const ARROW_WORDS = { back_to: "back to", reruns: "reruns", reviews: "reviews", over: "over", deviation_from: "deviation from" };

  // arrowLook is the look of an arrow of the layout: a way back is dashed, an implied arrow dotted, and a loop's
  // return ends in a serpent's head.
  function arrowLook(arrow) {
    if (arrow.implied) return "line implied";
    if (arrow.kind === "findings") return "line return";
    return WAYS_BACK.includes(arrow.kind) ? "line back" : "line";
  }

  // arrowWords says an arrow in words a person reads: its kind, the attempts of a loop on the arrow from its
  // reviewers back to its implementer, and that the contract implies it when no line of the file gives it. found is
  // the index of the view: the arrow of the findings ends at the loop's implementer, which picks the loop.
  function arrowWords(arrow, found) {
    if (arrow.kind === "findings") return attemptsWords(found.get(arrow.to).node);
    return (ARROW_WORDS[arrow.kind] || arrow.kind) + (arrow.implied ? " (implied)" : "");
  }

  // checksOf says what a loop's checks are: { names, realm }. A loop that names its checks has those. A loop with
  // realm: leaf has the checks of the realm the view was checked with, the one picked in the realm preview, and
  // realm then names it; with no such realm, names is null: the checks come from the leaf's realm, and no one
  // knows them here.
  function checksOf(loop, view, realms) {
    const own = given(loop, "checks");
    if (Array.isArray(own)) return { names: own.map(String), realm: "" };
    if (given(loop, "realm") !== "leaf") return { names: [], realm: "" };
    const picked = view.verdict ? view.verdict.realm : "";
    const realm = (realms || []).find((r) => r.name === picked);
    return realm ? { names: realm.checks || [], realm: realm.name } : { names: null, realm: "" };
  }

  // checksWords says the checks of a loop in full, for a screen reader and for the fields.
  function checksWords(checks) {
    if (!checks.names) return "from the leaf's realm. Pick a realm in the realm preview to see its checks.";
    const from = checks.realm ? "from the realm " + checks.realm + ", picked in the realm preview: " : "";
    return from + (checks.names.length > 0 ? checks.names.join(", ") : "none");
  }

  // about says what a box shows: its look (the classes of page.css), its first line (name, an id of the pack, or
  // word, one of the page's own), the note under or after it, and says, its name for a screen reader and for the
  // pointer, which holds the whole key. found is what the box picks. A reviewer's box shows the id the file gives
  // the reviewer; says gives its session key and its loop. The box of a closed frame says that it is closed and what
  // it holds, and an open frame of the top level has the name of the button that closes it: see "Two levels" at the
  // top of this file. stages are the stages of the layout, for the box of a closed stage and for a frame in a stage,
  // whose box has no button that closes it: see "Stages" at the top of this file.
  function about(box, found, view, realms, stages) {
    if (box.kind === "stage") return aboutStage((stages || []).find((s) => s.id === box.id), view);
    const what = aboutOpen(box, found, view, realms);
    if (!FRAMES.includes(box.kind)) return what;
    if (box.closed === true) {
      const held = holds(found.node);
      return { look: what.look.replace("frame", "closed"), name: what.name, note: what.note, holds: held, says: what.says + ", closed, holds " + held };
    }
    const staged = (stages || []).some((s) => s.nodes.includes(box.id));
    if (box.parent === "" && !staged) what.closes = "Close the " + box.kind + " " + found.node.id;
    return what;
  }

  // aboutStage says what a stage shows: closed, its box; open, the mark around its nodes.
  function aboutStage(stage, view) {
    if (stage.closed) {
      const held = holds(stage, view);
      return { look: "stage", name: stage.name, note: "stage", holds: held, says: "stage " + stage.name + ", closed, holds " + held };
    }
    return { look: "stage open", name: stage.name, note: "stage", says: "stage " + stage.name, closes: "Close the stage " + stage.name };
  }

  // aboutOpen is what a box shows when it is no closed frame.
  function aboutOpen(box, found, view, realms) {
    const node = found.node;
    const role = given(node, "role");
    const roleWords = typeof role === "string" ? "role " + role : "";
    const also = roleWords ? ", " + roleWords : "";
    switch (box.kind) {
      case "agent":
        return { look: "box agent", name: node.id, note: roleWords, says: "agent " + node.id + also };
      case "reviewer":
        return { look: "box agent", name: node.id, note: roleWords, says: "reviewer " + found.key + (found.loop ? " of loop " + found.loop.id : "") + also };
      case "implementer":
        return { look: "box agent", word: "implementer", note: roleWords, says: "implementer of loop " + node.id + also };
      case "checks":
        return aboutChecks(node, checksOf(node, view, realms));
      case "reviewers":
        return { look: "box step", word: "reviewers", note: "none", says: "reviewers of loop " + node.id + ": none" };
      case "gate":
        return { look: "gate", name: node.id, says: "gate " + node.id };
      case "loop":
        return { look: "frame", name: node.id, note: "loop", says: "loop " + node.id + ", " + attemptsWords(node) };
      case "foreach":
      case "fanout":
        return aboutFrame(node);
      default:
        return { look: "box step", name: node.id, note: box.kind, says: box.kind + " " + node.id };
    }
  }

  // aboutChecks is the checks box of a loop: how many checks and the first of their names, as many as fit.
  function aboutChecks(loop, checks) {
    const names = checks.names;
    return {
      look: "box step",
      word: names && names.length > 0 ? counted(names.length, "check") : "checks",
      note: !names ? "from the leaf's realm" : names.length > 0 ? names.join(", ") : "none",
      says: "checks of loop " + loop.id + ": " + checksWords(checks),
    };
  }

  // aboutFrame is a foreach or a fanout: a dashed frame, with what it repeats over.
  function aboutFrame(node) {
    const over = given(node, "over");
    const words = node.kind + (typeof over === "string" ? " over " + over : "");
    return { look: "frame dashed", name: node.id, note: words, says: node.kind + " " + node.id + words.slice(node.kind.length) };
  }

  // ---- The fields of a pick: see the top of this file.

  // jsonText writes a value of the file as JSON, with a space after each comma and colon.
  function jsonText(value) {
    if (Array.isArray(value)) return "[" + value.map(jsonText).join(", ") + "]";
    if (value && typeof value === "object") {
      return "{" + Object.keys(value).map((key) => JSON.stringify(key) + ": " + jsonText(value[key])).join(", ") + "}";
    }
    return JSON.stringify(value);
  }

  // sentence is a sentence of the store's words: part is kinds, fields, sources or contracts. It is "" for a name
  // the store has no sentence for, for a store with no words, and for no store.
  function sentence(store, part, name) {
    const words = store && store.about && store.about[part];
    return words && typeof words[name] === "string" ? words[name] : "";
  }

  // row is a row that shows a value and does nothing: the rows that do more start from it.
  function row(key, value, about, implied) {
    return { key: key, value: value, note: "", about: about, implied: implied, rows: [], opens: null, picks: "", says: "", label: "" };
  }

  // noted is a row that has no value of the file to show, and the page's own words in its place.
  function noted(key, note, about, implied) {
    const made = row(key, "", about, implied);
    made.note = note;
    return made;
  }

  // head is the first line of the fields: what is picked, its kind and its lines, with the kind's sentence.
  function head(found, store) {
    const node = found.node;
    return {
      id: found.key,
      kind: found.loop ? "reviewer of loop " + found.loop.id : node.kind,
      lines: node.line === node.end_line ? "line " + node.line : "lines " + node.line + " to " + node.end_line,
      about: sentence(store, "kinds", node.kind),
    };
  }

  // roleRows are the rows under role: what factory.yaml gives the role, or one row whose note says it gives none.
  // A role with an empty model, as a scripted role has, says so in a note: a key with nothing after it says nothing.
  function roleRows(name, store) {
    if (!store) return [noted("", "The roles of factory.yaml could not be listed.", "", false)];
    const role = (store.roles || []).find((r) => r.name === name);
    if (!role) return [noted("", "factory.yaml defines no role named " + name + ".", "", false)];
    const settings = ["reasoning", "images", "inactivity"].filter((key) => role[key] !== undefined);
    return ["agent", "model"].concat(settings).map((key) => {
      return key === "model" && role.model === "" ? noted(key, "no model", "", false) : row(key, String(role[key]), "", false);
    });
  }

  // inputRows are the rows under input, one for each entry: a node, which the row picks, a built-in source, or a
  // name the store has no sentence for. A node stands for its output, and a fanout's output is what it assembles.
  function inputRows(entries, nodes, store) {
    return entries.map((entry) => {
      const name = String(entry), made = row("", name, sentence(store, "sources", name), false);
      const found = nodes.get(name);
      if (!found || found.key !== name || found.loop) return made;
      made.picks = name;
      made.says = "Pick the node " + name;
      made.about = "";
      const output = given(found.node, "output") || given(found.node, "assemble");
      if (store && store.about && typeof output === "string") {
        const said = sentence(store, "contracts", output);
        made.about = "The output of " + name + ": " + output + "." + (said ? " " + said : "");
      }
      return made;
    });
  }

  // fieldRow is the row of one key of what is picked.
  function fieldRow(field, implied, found, nodes, store) {
    const key = field.key, value = field.value;
    const made = row(key, jsonText(value), sentence(store, "fields", key), implied);
    if (key === "role" && typeof value === "string") made.rows = roleRows(value, store);
    if (key === "input" && Array.isArray(value)) made.rows = inputRows(value, nodes, store);
    if (key === "output" && typeof value === "string") made.about = sentence(store, "contracts", value) || made.about;
    if (key === "prompt" && typeof value === "string") {
      made.opens = { node: found.key };
      made.says = "Open the prompt " + value;
      made.label = value;
    }
    return made;
  }

  // leafPrompt is the row for the prompt of a loop with realm: leaf, which the file does not write: the realm of
  // each task's leaf gives it. realm is the realm the view was checked with, or "". The file holds no value for it:
  // what the row says is the page's, a note.
  function leafPrompt(found, realm, store) {
    const made = noted("prompt", "from the leaf's realm. Pick a realm in the realm preview to open its prompt.", sentence(store, "fields", "realm"), true);
    if (!realm) return made;
    made.label = "implementer prompt of the realm " + realm;
    made.note = "the " + made.label + ", picked in the realm preview";
    made.says = "Open the " + made.label;
    made.opens = { node: found.key, realm: realm };
    return made;
  }

  // rows are the rows of the fields of a pick: the keys the file writes, then the keys the contract gives, with the
  // prompt of a loop with realm: leaf first among them.
  function rows(found, view, store) {
    const node = found.node, nodes = index(view);
    const written = (node.fields || []).map((field) => fieldRow(field, false, found, nodes, store));
    const implied = (node.implied || []).map((field) => fieldRow(field, true, found, nodes, store));
    if (node.kind === "loop" && given(node, "realm") === "leaf" && given(node, "prompt") === undefined) {
      implied.unshift(leafPrompt(found, view.verdict && view.verdict.realm ? view.verdict.realm : "", store));
    }
    return written.concat(implied);
  }

  // ---- The realm preview: see the top of this file.

  function realmNotice(view, store) {
    const realm = view.verdict && view.verdict.realm ? view.verdict.realm : "";
    if (!realm) return null;
    const own = ((store && store.realms) || []).find((r) => r.name === realm);
    const checks = own ? own.checks || [] : [];
    const loops = [];
    for (const [id, found] of index(view)) {
      if (found.key !== id || found.node.kind !== "loop" || given(found.node, "realm") !== "leaf") continue;
      loops.push({
        id: id,
        checks: checks.slice(),
        says: "Pick the loop " + id + ", which takes its checks from the realm " + realm,
        words: checks.length > 0 ? counted(checks.length, "check") + ": " + checks.join(", ") : "no checks",
      });
    }
    const words = loops.length > 0
      ? "The realm " + realm + " is previewed. A loop with realm: leaf takes its checks from it, and the machine part of the verdict is checked against it."
      : "The realm " + realm + " is previewed. No loop of this graph has realm: leaf, so the preview changes only the machine part of the verdict.";
    return { realm: realm, loops: loops, words: words };
  }

  function realmWords(store) {
    const none = !!store && (store.realms || []).length === 0;
    return {
      line: "A loop with realm: leaf takes its checks and its implementer prompt from the realm of each task's leaf. The preview shows the graph with one realm.",
      empty: none ? "No realm to pick: factory.yaml has no realms section, or the realms folder holds no realm." : "",
    };
  }

  // ---- The legend: see the top of this file.

  // The page's own words in the legend: the sentences of the step's box, of a closed frame, of the three lines and
  // of the mark. They are the page's, since they say how the page draws; the sentence of a node kind is the store's.
  const STEP = "Boxes of this look are of one of the kinds named here. Pick a box to see what its kind does. The checks of a loop are drawn the same way.";
  const LINE = "An arrow from one node to another. Its words say what it is: reviews, over or deviation from.";
  const RETURN = "An arrow that ends in a serpent's head: a loop's return, the findings of its reviewers going back to its implementer. Its words say how often the loop tries.";
  const BACK = "A dashed arrow: a way back. The work goes back to an earlier node (back to, reruns).";
  const IMPLIED = "A dotted arrow: the contract gives it, and no line of the file writes it. Its words say \"(implied)\".";
  const PICKED = "The edge of what is picked: a thick edge in the page's text colour. Its fields are under the map, and its lines are marked in the file.";
  const CLOSED = "A loop, a foreach or a fanout drawn as one box, with what it holds under its kind. In a run, that line gives instead the mark of the run there: its state, how often it was sent back, its counts, and its time after the kind. A click opens it and shows its inside. The button with the minus sign on an open frame's caption closes it again.";
  const STAGE = "The work of one gate drawn as one box, with a dash-dot edge, its name, the word stage and what it holds. It runs from the node the gate sends the work back to up to the next stage. The map draws stages from the gates: the file does not write them. A click opens it.";
  const STAGE_OPEN = "An open stage: a dash-dot edge around its nodes, from above the arrows to under its boxes, with its name and the word stage at the top. The button with the minus sign there closes it again.";
  // The marks of a run: the glyph, the word, and what the state means. The colour is named after the glyph, never alone.
  const TODO = "In a run, an open circle: the run has not come to this yet.";
  const RUNNING = "In a run, a solid triangle: this runs now, and its time goes on.";
  const DONE = "In a run, a tick: this ended. The words after the time say a loop's attempts, how often a person sent the work back at a gate, and how often a node returned it.";
  const FAILED = "In a run, a cross, in the colour of a notice: this failed, and the run stopped.";
  const PAUSED = "In a run, two bars: the run is paused here, and goes on when it is resumed.";
  const WAITING = "In a run, an hourglass on the colour of an approval point: the run waits here for a person to decide.";
  const SKIPPED = "In a run, two arrows: the run passed over this, for its when or for a task that was given up.";
  const INTERRUPTED = "In a run, a broken line, in the colour of a notice: the process that ran this stopped before it ended.";
  // The serpent: the run's on its top line, and a loop's in place of the glyph of its state. The words beside it say the state.
  const OPEN = "In a run, a serpent whose head chases its tail: before the run's state on its top line, and on a loop in place of the glyph of its state, in that state's colour. The words beside it say which state it is.";
  const SHUT = "In a run, a serpent that bites its tail: the run, or the loop, is done. A run that failed stays open, since ygg resume can go on with it.";

  // lookOf is the look about gives a box of a kind: the same decision, run over a stand-in for the node.
  function lookOf(kind) {
    return about({ kind: kind }, { key: "", node: { id: "", kind: kind }, loop: null }, { nodes: [] }, []).look;
  }

  // kindsWith are the kinds of the store's words that are drawn with a look and have no entry of their own, in the
  // store's order: the kinds an entry of that look names. A kind that has an entry of its own is not among them.
  function kindsWith(store, look, owned) {
    const words = (store && store.about && store.about.kinds) || {};
    return Object.keys(words).filter((kind) => !owned.includes(kind) && lookOf(kind) === look);
  }

  // legend gives the entries of the legend in order, each { look, name, about, kinds }. look is what the page draws
  // the sample with: a look about gives a box, closed for a closed frame, or line, line back, line implied, picked, or
  // the mark of a state of a run.
  // name is what a person reads.
  // A kind that has a sentence in the store has an entry named by it, with that sentence and no kinds ([]): the
  // legend says of a kind only what the store says. The kinds of the step's look have one entry between them: kinds
  // names them, worked out from about, and about is the page's words about the map alone. With no store or no
  // words the sentences are "" and kinds is []. One more look of the map is one more entry in this list.
  function legend(store) {
    const entry = (look, name, about) => ({ look: look, name: name, about: about, kinds: [] });
    const kind = (look, name) => entry(look, name, sentence(store, "kinds", name));
    const owned = ["agent", "reviewer", "gate", "loop", "foreach", "fanout"];
    const step = entry("box step", "step", STEP);
    step.kinds = kindsWith(store, "box step", owned);
    return [
      kind("box agent", "agent"),
      kind("box agent", "reviewer"),
      step,
      kind("gate", "gate"),
      kind("frame", "loop"),
      kind("frame dashed", "foreach"),
      kind("frame dashed", "fanout"),
      entry("closed", "closed frame", CLOSED),
      entry("stage", "closed stage", STAGE),
      entry("stage open", "open stage", STAGE_OPEN),
      entry("line", "arrow", LINE),
      entry("line back", "way back", BACK),
      entry("line implied", "implied arrow", IMPLIED),
      entry("line return", "loop's return", RETURN),
      entry("picked", "picked", PICKED),
      entry("run-mark state-todo", "to do", TODO),
      entry("run-mark state-running", "running", RUNNING),
      entry("run-mark state-done", "done", DONE),
      entry("run-mark state-failed", "failed", FAILED),
      entry("run-mark state-paused", "paused", PAUSED),
      entry("run-mark state-waiting", "waiting", WAITING),
      entry("run-mark state-skipped", "skipped", SKIPPED),
      entry("run-mark state-interrupted", "interrupted", INTERRUPTED),
      entry("serpent open", "serpent", OPEN),
      entry("serpent closed", "serpent, closed", SHUT),
    ];
  }

  // ---- A refusal: see the top of this file.

  const FIXES = [
    [/uses role (\S+), which (.+?) doesn't define/, (m) => "Add the role " + m[1] + " under roles: in " + m[2] + ", with its agent and its model, or give the node a role the file defines."],
    [/runs check (\S+), which the realm (\S+) doesn't define/, (m) => "Add the check " + m[1] + " to the realm " + m[2] + ", or take it out of the node's checks."],
    [/names no repo; every node that does work runs in a repo/, () => "Give the node a repo: a path from the project, or a dot for the umbrella."],
    [/needs the sandbox section/, () => "Add a sandbox: section to factory.yaml that names the engine the grader runs on."],
    [/additional properties? (.+?) not allowed/, (m, file) => "Take the key " + m[1].split("'").join("") + " out of " + file + ", or correct its spelling: the contract has no such key."],
    [/missing propert(?:y|ies) (.+)$/m, (m, file) => "Add the key " + m[1].split("'").join("") + " to " + file + ": the contract needs it."],
  ];

  function refusal(text, dir, ids) {
    let words = String(text);
    if (dir) words = words.split(String(dir).replace(/\/+$/, "") + "/").join("");
    const known = new Set(ids || []);
    const parts = [];
    const node = /\bnode (\S+?)(?=[:,; ]|$)/g;
    let from = 0, m;
    while ((m = node.exec(words)) !== null) {
      if (!known.has(m[1])) continue;
      const start = m.index + "node ".length;
      if (start > from) parts.push({ text: words.slice(from, start) });
      parts.push({ node: m[1] });
      from = start + m[1].length;
    }
    if (from < words.length) parts.push({ text: words.slice(from) });
    let fix = "";
    const file = /^(\S+?\.ya?ml):/.exec(words);
    for (const [re, say] of FIXES) {
      const found = re.exec(words);
      if (found) {
        fix = say(found, file ? file[1] : "the file");
        break;
      }
    }
    return { parts: parts, fix: fix };
  }

  globalThis.YggPick = {
    legend: legend,
    index: index,
    order: order,
    about: about,
    checksOf: checksOf,
    checksWords: checksWords,
    attemptsWords: attemptsWords,
    arrowLook: arrowLook,
    arrowWords: arrowWords,
    given: given,
    head: head,
    rows: rows,
    realmNotice: realmNotice,
    realmWords: realmWords,
    aboutStage: aboutStage,
    frames: frames,
    folds: folds,
    foldOf: foldOf,
    holds: holds,
    closedIn: closedIn,
    levelWords: levelWords,
    level: level,
    wheelScale: wheelScale,
    ZOOM_STEP: ZOOM_STEP,
    ZOOM_MOST: ZOOM_MOST,
    ZOOM_LEAST: ZOOM_LEAST,
    fitWords: fitWords,
    beyond: beyond,
    under: under,
    edgeWords: edgeWords,
    refusal: refusal,
  };
})();
