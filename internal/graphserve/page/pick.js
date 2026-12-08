// The pick of the graph editor's map: what each box of the layout stands for in a view document
// (ygg.graph-view/v1), and the words the page says of it. It draws nothing and knows nothing of the browser; the
// page draws from what it gives. It is loaded after layout.js, whose key of a reviewer it uses.
//
//   YggPick.index(view)                   ->  a Map from an id that can be picked to { key, node, loop }
//   YggPick.order(boxes, index)           ->  the boxes of a layout in the view's order
//   YggPick.about(box, found, view, realms)  ->  { look, name or word, note, says }
//   YggPick.checksOf(loop, view, realms)  ->  { names, realm }
//   YggPick.checksWords(checks), YggPick.attemptsWords(loop), YggPick.given(node, key)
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
//
// realms are the realms of the store document (ygg.graph-store/v1), each { name, version, checks }.
(function () {
  "use strict";

  const INNER = ["#implementer", "#checks", "#reviewers"];

  function index(view) {
    const found = new Map();
    function add(id, key, node, loop) {
      if (!found.has(id)) found.set(id, { key: key, node: node, loop: loop });
    }
    function walk(nodes) {
      for (const node of nodes || []) {
        add(node.id, node.id, node, null);
        if (node.kind === "loop") {
          for (const part of INNER) add(node.id + part, node.id, node, null);
          for (const reviewer of node.reviewers || []) {
            const key = globalThis.YggLayout.sessionKey(node.id, reviewer.id);
            add(key, key, reviewer, node);
          }
        }
        if (node.kind === "foreach" || node.kind === "fanout") walk(node.body);
      }
    }
    walk(view.nodes);
    return found;
  }

  // order gives the boxes of a layout in the index's order, which the Tab key then follows: the layout puts a
  // node that reviews another in that one's column, wherever the view has it.
  function order(boxes, found) {
    const place = new Map();
    Array.from(found.keys()).forEach((id, i) => place.set(id, i));
    return boxes.slice().sort((a, b) => place.get(a.id) - place.get(b.id));
  }

  // given is the value of a field of a node: what the file gives it, else what the contract implies, else
  // undefined.
  function given(node, key) {
    const field = (node.fields || []).concat(node.implied || []).find((f) => f.key === key);
    return field ? field.value : undefined;
  }

  function counted(n, one) {
    return n + " " + one + (n === 1 ? "" : "s");
  }

  // attemptsWords says how often a loop tries, for the arrow from its reviewers back to its implementer.
  function attemptsWords(loop) {
    const attempts = given(loop, "attempts");
    return typeof attempts === "number" ? "up to " + counted(attempts, "attempt") : "findings";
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
  // the reviewer; says gives its session key and its loop.
  function about(box, found, view, realms) {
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

  globalThis.YggPick = {
    index: index,
    order: order,
    about: about,
    checksOf: checksOf,
    checksWords: checksWords,
    attemptsWords: attemptsWords,
    given: given,
  };
})();
