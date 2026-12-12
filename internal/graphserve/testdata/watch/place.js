// The checker of the run's place on the map (DESIGN.md, The map: the run's place): where watch.js says the run is,
// and that the map of the pack the run pinned has a box for it. It loads layout.js, pick.js and watch.js as a page
// does, as plain scripts with no browser, and runs YggWatch.place on the run views of a folder, and on copies of them
// put in other states. It prints one line for each broken rule and exits 1 when there is one; with none it prints one
// line that starts with "ok", then for each run a line "place NAME JSON" with what place gave and the id the page
// takes (found), for the Go test to hold.
//
//   node place.js LAYOUT.JS PICK.JS WATCH.JS DIR
//
// DIR holds, for each run, NAME.run.json, the run view (ygg.run-view/v1), and NAME.view.json, the map of the pack it
// pinned (ygg.graph-view/v1).
//
// The rules
//
// - place(view) gives { ids, go }: ids a list of texts, go a text.
// - A done run has no place: ids is [] and go is "".
// - With current, ids starts with current.body when it has one, then current.top; a run stopped at a gate has
//   waiting.node among them. An id is there once.
// - go is "" exactly when ids is []; "Go to the gate" for a run stopped at a gate, else "Go to the node".
// - On the map of the pack the run pinned, the page finds the place: an id of ids is in YggPick.index of the view,
//   and with every stage and top-level frame closed, its box is drawn, or the box of the fold that holds it
//   (YggPick.foldOf). The page takes the first id the index knows (found), as the key of what it picks.
// - place changes nothing of the view it is given.

const fs = require("fs");
const path = require("path");
const vm = require("vm");

const broken = [];
function fail(rule) {
  broken.push(rule);
}

const [layoutFile, pickFile, watchFile, dir] = process.argv.slice(2);
for (const f of [layoutFile, pickFile, watchFile]) vm.runInThisContext(fs.readFileSync(f, "utf8"));
const L = globalThis.YggLayout, P = globalThis.YggPick, W = globalThis.YggWatch;
if (!W || typeof W.place !== "function") {
  console.log("watch.js sets no YggWatch with place");
  process.exit(1);
}

function copy(view, change) {
  const c = JSON.parse(JSON.stringify(view));
  change(c);
  return c;
}

const said = [];
const names = fs.readdirSync(dir).filter((f) => f.endsWith(".run.json")).map((f) => f.slice(0, -".run.json".length)).sort();
for (const name of names) {
  const view = JSON.parse(fs.readFileSync(path.join(dir, name + ".run.json"), "utf8"));
  const mapFile = path.join(dir, name + ".view.json");
  const map = fs.existsSync(mapFile) ? JSON.parse(fs.readFileSync(mapFile, "utf8")) : null;
  const cases = [[name, view]];
  if (view.run.current) {
    cases.push([name + " done", copy(view, (c) => { c.run.state = "done"; })]);
    cases.push([name + " running", copy(view, (c) => { c.run.state = "running"; c.waiting = null; })]);
  }
  for (const [label, v] of cases) {
    const before = JSON.stringify(v);
    const got = W.place(v);
    if (JSON.stringify(v) !== before) fail(label + ": place changes the view");
    if (!got || !Array.isArray(got.ids) || got.ids.some((id) => typeof id !== "string") || typeof got.go !== "string") {
      fail(label + ": place gives " + JSON.stringify(got) + ", want { ids: [texts], go: text }");
      continue;
    }
    const r = v.run, gate = r.state === "stopped" && v.waiting ? v.waiting.node : "";
    if (new Set(got.ids).size !== got.ids.length) fail(label + ": ids hold an id twice: " + JSON.stringify(got.ids));
    if (r.state === "done") {
      if (got.ids.length !== 0 || got.go !== "") fail(label + ": a done run has a place: " + JSON.stringify(got));
    } else {
      const lead = [r.current && r.current.body, r.current && r.current.top].filter(Boolean);
      if (JSON.stringify(got.ids.slice(0, lead.length)) !== JSON.stringify(lead)) fail(label + ": ids are " + JSON.stringify(got.ids) + ", want them to start with " + JSON.stringify(lead));
      if (gate && !got.ids.includes(gate)) fail(label + ": the run waits at " + gate + ", which ids lack: " + JSON.stringify(got.ids));
      const go = got.ids.length === 0 ? "" : gate ? "Go to the gate" : "Go to the node";
      if (got.go !== go) fail(label + ": go is " + JSON.stringify(got.go) + ", want " + JSON.stringify(go));
    }
    let found = "";
    if (map && got.ids.length > 0) {
      const index = P.index(map);
      const id = got.ids.find((i) => index.has(i));
      if (!id) {
        fail(label + ": no id of " + JSON.stringify(got.ids) + " is on the map of its pack");
      } else {
        found = index.get(id).key;
        const stages = L.layout(map).stages;
        const closed = L.layout(map, P.folds(map, stages));
        const drawn = new Set(closed.boxes.map((b) => b.id));
        const fold = P.foldOf(index.get(id), stages);
        if (!drawn.has(found) && !drawn.has(fold)) fail(label + ": with every fold closed, neither " + found + " nor its fold " + JSON.stringify(fold) + " has a box");
      }
    }
    if (label === name) said.push("place " + name + " " + JSON.stringify({ ids: got.ids, go: got.go, found: found }));
  }
}

if (broken.length > 0) {
  for (const b of broken) console.log(b);
  process.exit(1);
}
console.log("ok: place says where " + names.length + " runs are, and their maps have a box for it");
for (const line of said) console.log(line);
