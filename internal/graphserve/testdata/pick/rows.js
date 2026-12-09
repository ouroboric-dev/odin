// The checker of the rows of a pick: what the graph editor's fields say of a node or a reviewer. It loads layout.js
// and pick.js as a page does, as plain scripts with no browser, and for every node and reviewer of one view it checks
// YggPick.head and YggPick.rows against the rules. It works every rule out again from the view (ygg.graph-view/v1)
// and the store (ygg.graph-store/v1): of the two scripts it calls YggPick.index, YggPick.head and YggPick.rows. It
// prints one line for each broken rule and exits 1 when there is one; with none it prints one line that starts with
// "ok".
//
//   node rows.js LAYOUT.JS PICK.JS VIEW.JSON STORE.JSON
//
// The rules
//
// - The head is the key of what is picked, its kind (for a reviewer of a loop, "reviewer of loop" and the loop), its
//   lines, and the sentence the store has for the kind.
// - There is one row for each key the file writes, in the file's order, then one for each key the contract gives.
//   A row has the key, the value as JSON, and the sentence the store has for the key.
// - value is what the file or factory.yaml holds, and nothing else. What the page says of its own, where there is no
//   such value to show, is the row's note. A row has a value or a note, and never both.
// - Under role there is a row for the agent and one for the model that factory.yaml gives the role, then one each for
//   reasoning, images and inactivity where the store's role has them. A role with an empty model has no value for
//   it: the row's note says "no model". A role the store lacks has one row, whose note says so; with no store, the
//   note says the roles could not be listed.
// - Under input there is a row for each entry, in order. An entry that names a node (the view has a ref of the kind
//   input for it) picks that node, and says the node's output, which for a fanout is what it assembles, with the
//   contract's sentence. An entry that is a built-in source has the source's sentence.
// - output has its contract's sentence, and the key's own sentence when the store has none for the contract.
// - prompt opens the prompt of what is picked: it names the key, and nothing else. A loop with realm: leaf that
//   writes no prompt has a row for it among the keys the contract gives. The file holds no prompt for it, so the row
//   has no value, and a note: with the realm the view was checked with, the note names the realm and the row opens
//   that realm's prompt; with none, the row opens nothing and the note says to pick a realm in the realm preview.
// - A row that opens or picks has a name for a screen reader, and no other row has one.
// - With a store that has no words, and with no store, every sentence is empty, and the rows are the same rows.
// - Neither function changes the view or the store.
"use strict";

const fs = require("fs");
const vm = require("vm");

const SHOWN = 40; // broken rules printed at most

const broken = [];
function fail(rule) {
  broken.push(rule);
}

// ---- What the view and the store ask for.

// picks reads the view: every node and every reviewer of a loop, in the view's order, each { key, node, loop }, as
// YggPick.index finds them. An id that is there twice is the first.
function picks(view) {
  const all = new Map();
  function add(key, node, loop) {
    if (!all.has(key)) all.set(key, { key: key, node: node, loop: loop });
  }
  function walk(nodes) {
    for (const n of nodes || []) {
      add(n.id, n, null);
      if (n.kind === "loop") for (const r of n.reviewers || []) add(n.id + "-" + r.id, r, n);
      if (n.kind === "foreach" || n.kind === "fanout") walk(n.body);
    }
  }
  walk(view.nodes);
  return all;
}

// nodes are the nodes of the view by id, at any depth: what an entry of input may name.
function nodes(view) {
  const byId = new Map();
  function walk(list) {
    for (const n of list || []) {
      if (!byId.has(n.id)) byId.set(n.id, n);
      walk(n.body);
    }
  }
  walk(view.nodes);
  return byId;
}

function fieldOf(node, key) {
  const found = (node.fields || []).concat(node.implied || []).find((f) => f.key === key);
  return found ? found.value : undefined;
}

// sentence is a sentence of the store's words, or "" when the store has none for the name.
function sentence(store, part, name) {
  const words = store && store.about && store.about[part];
  return words && typeof words[name] === "string" ? words[name] : "";
}

// plain is a row with nothing but what every row has. A wanted text is a text, wanted whole, or { json: value },
// the JSON of a value in any spacing, or { holds: words }, a text that holds the words: see same.
function plain(key, value, about, implied) {
  return { key: key, value: value, note: "", about: about, implied: implied, rows: [], opens: null, picks: "", says: "", label: "" };
}

// noted is a row with no value, and the page's own words in its place.
function noted(key, note, about, implied) {
  return Object.assign(plain(key, "", about, implied), { note: note });
}

function wantRole(name, store) {
  if (!store) return [noted("", "The roles of factory.yaml could not be listed.", "", false)];
  const role = (store.roles || []).find((r) => r.name === name);
  if (!role) return [noted("", "factory.yaml defines no role named " + name + ".", "", false)];
  const rows = [plain("agent", role.agent, "", false), role.model === "" ? noted("model", "no model", "", false) : plain("model", role.model, "", false)];
  if (role.reasoning !== undefined) rows.push(plain("reasoning", role.reasoning, "", false));
  if (role.images !== undefined) rows.push(plain("images", String(role.images), "", false));
  if (role.inactivity !== undefined) rows.push(plain("inactivity", role.inactivity, "", false));
  return rows;
}

function wantInput(pick, entries, view, store, byId) {
  return entries.map((entry) => {
    const row = plain("", entry, "", false);
    const named = view.refs.some((r) => r.kind === "input" && r.from === pick.key && r.to === entry);
    if (named) {
      const of = byId.get(entry);
      const out = of ? fieldOf(of, "output") || fieldOf(of, "assemble") : undefined;
      row.picks = entry;
      row.says = "Pick the node " + entry;
      if (store && store.about && typeof out === "string") {
        row.about = "The output of " + entry + ": " + out + "." + (sentence(store, "contracts", out) ? " " + sentence(store, "contracts", out) : "");
      }
    } else {
      row.about = sentence(store, "sources", entry);
    }
    return row;
  });
}

// wantRows are the rows the rules ask of a pick.
function wantRows(pick, view, store, byId) {
  const node = pick.node;
  function row(field, implied) {
    const want = plain(field.key, { json: field.value }, sentence(store, "fields", field.key), implied);
    if (field.key === "role" && typeof field.value === "string") want.rows = wantRole(field.value, store);
    if (field.key === "input" && Array.isArray(field.value)) want.rows = wantInput(pick, field.value, view, store, byId);
    if (field.key === "output" && sentence(store, "contracts", field.value)) want.about = sentence(store, "contracts", field.value);
    if (field.key === "prompt") {
      want.opens = { node: pick.key };
      want.says = "Open the prompt " + field.value;
      want.label = field.value;
    }
    return want;
  }
  const rows = (node.fields || []).map((f) => row(f, false));
  if (node.kind === "loop" && fieldOf(node, "realm") === "leaf" && fieldOf(node, "prompt") === undefined) {
    const realm = view.verdict && view.verdict.realm ? view.verdict.realm : "";
    const want = noted("prompt", { holds: realm || "realm preview" }, sentence(store, "fields", "realm"), true);
    if (realm) {
      want.opens = { node: pick.key, realm: realm };
      want.says = { holds: realm };
      want.label = { holds: realm };
    }
    rows.push(want);
  }
  return rows.concat((node.implied || []).map((f) => row(f, true)));
}

function wantHead(pick, store) {
  const node = pick.node;
  return {
    id: pick.key,
    kind: pick.loop ? "reviewer of loop " + pick.loop.id : node.kind,
    lines: node.line === node.end_line ? "line " + node.line : "lines " + node.line + " to " + node.end_line,
    about: sentence(store, "kinds", node.kind),
  };
}

// ---- The compare.

// same says whether a text is what is wanted: a text is wanted whole; { json } wants the JSON of a value, in any
// spacing; { holds } wants a text that holds some words.
function same(got, want) {
  if (typeof got !== "string") return false;
  if (typeof want === "string") return got === want;
  if ("holds" in want) return got.includes(want.holds);
  try {
    return JSON.stringify(JSON.parse(got)) === JSON.stringify(want.json);
  } catch (e) {
    return false;
  }
}

function shown(want) {
  if (typeof want === "string") return JSON.stringify(want);
  return "holds" in want ? "a text that holds " + JSON.stringify(want.holds) : "the JSON of " + JSON.stringify(want.json);
}

const TEXTS = ["key", "value", "note", "about", "picks", "says", "label"];
const ROW_KEYS = ["about", "implied", "key", "label", "note", "opens", "picks", "rows", "says", "value"];

// compare checks the rows of one place against the wanted ones, and the rows under them.
function compare(where, got, want) {
  if (!Array.isArray(got)) {
    fail(where + ": the rows are " + JSON.stringify(got) + ", want a list");
    return;
  }
  const keys = (rows) => rows.map((r) => (r && typeof r.key === "string" ? r.key || JSON.stringify(r.value || r.note) : "?")).join(" ");
  if (got.length !== want.length) {
    fail(where + ": the rows are " + keys(got) + ", want " + want.map((w) => w.key || shown(w.value || w.note)).join(" "));
    return;
  }
  want.forEach((w, i) => {
    const g = got[i], at = where + " > " + (w.key || i);
    if (!g || typeof g !== "object") {
      fail(at + ": the row is " + JSON.stringify(g));
      return;
    }
    if (Object.keys(g).sort().join() !== ROW_KEYS.join()) fail(at + ": the row has " + Object.keys(g).sort().join(", ") + ", want " + ROW_KEYS.join(", "));
    for (const name of TEXTS) {
      if (!same(g[name], w[name])) fail(at + ": " + name + " is " + JSON.stringify(g[name]) + ", want " + shown(w[name]));
    }
    if ((g.value === "") === (g.note === "")) fail(at + ": the row has the value " + JSON.stringify(g.value) + " and the note " + JSON.stringify(g.note) + ", want one of the two");
    if (g.implied !== w.implied) fail(at + ": implied is " + JSON.stringify(g.implied) + ", want " + w.implied);
    if (JSON.stringify(g.opens) !== JSON.stringify(w.opens)) fail(at + ": opens is " + JSON.stringify(g.opens) + ", want " + JSON.stringify(w.opens));
    compare(at, g.rows, w.rows);
  });
}

// quiet says where a row has a sentence, in a result made with a store that has no words.
function quiet(where, rows) {
  for (const r of rows || []) {
    if (r.about !== "") fail(where + " > " + r.key + ": with no words in the store, about is " + JSON.stringify(r.about));
    quiet(where + " > " + r.key, r.rows);
  }
}

function count(rows) {
  return rows.reduce((n, r) => n + 1 + count(r.rows), 0);
}

// ---- The run.

// checkWith checks every pick of a view with one store, and gives how many rows it saw.
function checkWith(pick, view, store, said) {
  const index = pick.index(view), byId = nodes(view);
  let seen = 0;
  for (const want of picks(view).values()) {
    const found = index.get(want.key);
    if (!found || found.node !== want.node) {
      fail(said + ": the index does not find " + want.key);
      continue;
    }
    const where = said + ": " + want.key;
    let head, rows;
    try {
      head = pick.head(found, store);
      rows = pick.rows(found, view, store);
    } catch (e) {
      fail(where + ": YggPick.head or YggPick.rows throws: " + (e && e.stack ? e.stack : e));
      continue;
    }
    const wantedHead = wantHead(want, store);
    if (JSON.stringify(head) !== JSON.stringify(wantedHead)) fail(where + ": the head is " + JSON.stringify(head) + ", want " + JSON.stringify(wantedHead));
    compare(where, rows, wantRows(want, view, store, byId));
    if (!store || !store.about) quiet(where, Array.isArray(rows) ? rows : []);
    seen += Array.isArray(rows) ? count(rows) : 0;
  }
  return seen;
}

function check(pick, view, store) {
  const before = JSON.stringify([view, store]);
  const realm = (store.realms || []).length > 0 ? store.realms[0].name : "a-realm";
  const withRealm = Object.assign({}, view, { verdict: Object.assign({}, view.verdict, { realm: realm }) });
  const withNone = Object.assign({}, view, { verdict: Object.assign({}, view.verdict, { realm: "" }) });
  const noWords = Object.assign({}, store);
  delete noWords.about;
  let seen = 0;
  seen += checkWith(pick, withNone, store, "no realm");
  seen += checkWith(pick, withRealm, store, "the realm " + realm);
  seen += checkWith(pick, withRealm, noWords, "a store with no words");
  seen += checkWith(pick, withNone, null, "no store");
  if (JSON.stringify([view, store]) !== before) fail("the rows change the view or the store they are given");
  return "ok: " + picks(view).size + " picks, " + seen + " rows with four stores";
}

function main(args) {
  if (args.length !== 4) {
    console.log("usage: node rows.js LAYOUT.JS PICK.JS VIEW.JSON STORE.JSON");
    return 2;
  }
  vm.runInThisContext(fs.readFileSync(args[0], "utf8"), { filename: args[0] });
  vm.runInThisContext(fs.readFileSync(args[1], "utf8"), { filename: args[1] });
  const pick = globalThis.YggPick;
  const missing = ["index", "head", "rows"].filter((fn) => !pick || typeof pick[fn] !== "function");
  if (missing.length > 0) {
    console.log("pick.js sets no globalThis.YggPick with " + missing.join(", "));
    return 1;
  }
  const ok = check(pick, JSON.parse(fs.readFileSync(args[2], "utf8")), JSON.parse(fs.readFileSync(args[3], "utf8")));
  if (broken.length === 0) {
    console.log(ok);
    return 0;
  }
  for (const rule of broken.slice(0, SHOWN)) console.log(rule);
  if (broken.length > SHOWN) console.log("and " + (broken.length - SHOWN) + " more");
  return 1;
}

process.exitCode = main(process.argv.slice(2));
