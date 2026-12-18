// Cases of the rules of the run's map (runpage/map.js). Run: node map.test.js <path to map.js>
const assert = require("assert"), fs = require("fs"), vm = require("vm");
const ctx = { console };
vm.createContext(ctx);
vm.runInContext(fs.readFileSync(process.argv[2], "utf8") + "\nthis.YggMap = YggMap;", ctx);
const M = ctx.YggMap;
const plain = (v) => JSON.parse(JSON.stringify(v));
const deep = (a, b) => assert.deepStrictEqual(plain(a), b);
const near = (a, b, msg) => assert.ok(Math.abs(a - b) < 1e-6, (msg || "") + " " + a + " is not " + b);

// ---- The colour of a box: the state of its node in api/run.
const doc = {
  run: { id: "r" },
  nodes: [
    { id: "design", state: "done" }, { id: "design-gate", state: "waiting" }, { id: "tasks", state: "running" },
    { id: "implement", state: "failed" }, { id: "land", state: "todo" },
  ],
  tasks: [
    { id: "T1", nodes: [{ id: "implement", state: "done" }, { id: "implement-simplicity", state: "running" }] },
    { id: "T2", nodes: [{ id: "implement", state: "failed" }] },
  ],
  waiting: { node: "design-gate", gate: "design-gate", box: "design-gate", since: "2026-12-18T11:00:00Z", file: "g.md" },
};
assert.strictEqual(M.stateOf(doc, "design"), "done");
assert.strictEqual(M.stateOf(doc, "design-gate"), "waiting");
assert.strictEqual(M.stateOf(doc, "land"), "todo");
// A box the run has no state for is still to do, never an error.
assert.strictEqual(M.stateOf(doc, "nowhere"), "todo");
assert.strictEqual(M.stateOf(undefined, "design"), "todo");
// The three inner boxes of a loop take the loop's state.
assert.strictEqual(M.stateOf(doc, "implement#implementer"), "failed");
assert.strictEqual(M.stateOf(doc, "implement#checks"), "failed");
// A box that only tasks have (a reviewer's session key) takes what its tasks say, the state needing a look first.
assert.strictEqual(M.stateOf(doc, "implement-simplicity"), "running");

// ---- The gate: the box the run waits at, or none.
assert.strictEqual(M.gateBox(doc), "design-gate");
assert.strictEqual(M.gateBox({ run: {}, nodes: [] }), "");
assert.strictEqual(M.gateBox(undefined), "");

// ---- Fit: the whole map in the pane, never larger than 1 (or than max), centred.
const size = { width: 1000, height: 500 };
let f = M.fit(size, { w: 500, h: 500 }, 0);
near(f.scale, 0.5); near(f.x, 0); near(f.y, 125);
f = M.fit(size, { w: 2000, h: 2000 }, 0);
near(f.scale, 1); near(f.x, 500); near(f.y, 750);
f = M.fit(size, { w: 2000, h: 2000 }, 0, 2);
near(f.scale, 2); near(f.x, 0); near(f.y, 500);
// A pad keeps the map off the edges.
f = M.fit(size, { w: 600, h: 600 }, 50);
near(f.scale, 0.5); near(f.x, 50); near(f.y, 175);
// An empty map, or a pane with no room, gives a scale of 1 at the origin: nothing to divide by.
deep(M.fit({ width: 0, height: 0 }, { w: 500, h: 500 }, 0), { scale: 1, x: 0, y: 0 });
deep(M.fit(size, { w: 0, h: 0 }, 0), { scale: 1, x: 0, y: 0 });

// ---- Zoom: about the middle of the pane, which stays where it is; clamped.
const pane = { w: 800, h: 400 };
let v = { scale: 1, x: 0, y: 0 };
let z = M.zoom(v, 1, pane);
near(z.scale, 1.25);
near((400 - z.x) / z.scale, 400, "the point at the middle stays");
near((200 - z.y) / z.scale, 200);
z = M.zoom(v, -1, pane);
near(z.scale, 0.8);
near(M.zoom({ scale: 4, x: 0, y: 0 }, 1, pane).scale, 4, "no larger than 4");
near(M.zoom({ scale: 0.1, x: 0, y: 0 }, -1, pane).scale, 0.1, "no smaller than 0.1");
assert.strictEqual(M.percent({ scale: 1.25 }), "125%");
assert.strictEqual(M.percent({ scale: 0.333 }), "33%");

// ---- Go to the gate: the gate's box in the middle of the pane, at the scale the person has.
const boxes = [{ id: "design", x: 0, y: 0, w: 176, h: 48 }, { id: "design-gate", x: 300, y: 100, w: 28, h: 28 }];
let g = M.centreOn(boxes, "design-gate", { scale: 2, x: 0, y: 0 }, pane);
near(g.scale, 2);
near(g.x + (300 + 14) * 2, 400); near(g.y + (100 + 14) * 2, 200);
// A box that is not on the map leaves the view where it is.
deep(M.centreOn(boxes, "none", { scale: 2, x: 5, y: 6 }, pane), { scale: 2, x: 5, y: 6 });

// ---- The detail panel of a box.
const view = { nodes: [{ id: "implement", kind: "loop" }, { id: "design", kind: "agent" }] };
const d = plain(M.detail("design", doc, view, Date.parse("2026-12-18T12:00:00Z")));
assert.strictEqual(d.title, "design");
assert.strictEqual(d.kind, "agent");
assert.strictEqual(d.state, "done");
assert.strictEqual(d.words, "done");
assert.strictEqual(M.detail("design-gate", doc, view, 0).words, "waiting for you");
// A box the view does not know has no kind, and the panel still has its title and state.
assert.strictEqual(M.detail("implement-simplicity", doc, view, 0).kind, "");

// ---- Hide to the edge: one half at a time.
assert.strictEqual(M.hidden, "");
assert.strictEqual(M.hide("", "map"), "map");
assert.strictEqual(M.hide("", "stages"), "stages");
// With one half hidden the other cannot be: it has the whole width, and its arrow is gone.
assert.strictEqual(M.canHide("", "map"), true);
assert.strictEqual(M.canHide("map", "stages"), false);
assert.strictEqual(M.canHide("stages", "map"), false);
assert.strictEqual(M.hide("map", "stages"), "map");
assert.strictEqual(M.hide("stages", "map"), "stages");
// The edge button brings the hidden half back.
assert.strictEqual(M.show("map"), "");
assert.strictEqual(M.show(""), "");
// A word that is no half hides nothing.
assert.strictEqual(M.hide("", "elsewhere"), "");

// ---- Loops: which top-level frames are collapsed. The overview collapses every one but the one at work.
const tree = { nodes: [
  { id: "design", kind: "agent" }, { id: "design-gate", kind: "gate" }, { id: "ui-design", kind: "fanout", body: [{ id: "ui-screen", kind: "agent" }] },
  { id: "tasks", kind: "foreach", body: [{ id: "implement", kind: "loop", reviewers: [{ id: "q", kind: "reviewer" }] }] },
  { id: "retro", kind: "loop" },
] };
deep(M.topFrames(tree), ["ui-design", "tasks", "retro"]); // a loop inside a body is not on the top level
deep(M.topFrames(undefined), []);
const work = (states) => ({ nodes: Object.entries(states).map(([id, state]) => ({ id, state })) });
deep(M.overviewClosed(tree, work({ "ui-design": "done", tasks: "waiting", retro: "todo" })), ["ui-design", "retro"]);
deep(M.overviewClosed(tree, work({ "ui-design": "done", tasks: "running", retro: "todo" })), ["ui-design", "retro"]);
// With nothing at work every frame is collapsed; with no view there is nothing to collapse.
deep(M.overviewClosed(tree, work({ "ui-design": "done", tasks: "done", retro: "done" })), ["ui-design", "tasks", "retro"]);
deep(M.overviewClosed(undefined, doc), []);
// One loop at a time, and all at once.
deep(M.toggle(["a"], "b"), ["a", "b"]);
deep(M.toggle(["a", "b"], "a"), ["b"]);
deep(M.collapseAll(tree), ["ui-design", "tasks", "retro"]);

// ---- The wheel: zoom about the pointer; with shift it moves the map across.
const at = { x: 300, y: 100 };
let w = M.wheel({ scale: 1, x: 0, y: 0 }, { deltaX: 0, deltaY: -100, shiftKey: false }, at);
assert.ok(w.scale > 1, "a wheel turned away zooms in");
near((at.x - w.x) / w.scale, 300, "the point under the pointer stays"); near((at.y - w.y) / w.scale, 100);
w = M.wheel({ scale: 1, x: 0, y: 0 }, { deltaX: 0, deltaY: 100, shiftKey: false }, at);
assert.ok(w.scale < 1, "a wheel turned toward zooms out");
near(M.wheel({ scale: 4, x: 0, y: 0 }, { deltaX: 0, deltaY: -500, shiftKey: false }, at).scale, 4, "no larger than 4");
near(M.wheel({ scale: 0.1, x: 0, y: 0 }, { deltaX: 0, deltaY: 500, shiftKey: false }, at).scale, 0.1, "no smaller than 0.1");
deep(M.wheel({ scale: 2, x: 10, y: 20 }, { deltaX: 0, deltaY: 100, shiftKey: true }, at), { scale: 2, x: -90, y: 20 });
deep(M.wheel({ scale: 2, x: 10, y: 20 }, { deltaX: 40, deltaY: 0, shiftKey: true }, at), { scale: 2, x: -30, y: 20 });

// ---- Text that must fit its box: smaller, then cut with an ellipsis.
deep(M.fitText("design", 152, 13, 9), { text: "design", size: 13 });
let ft = plain(M.fitText("implement-spec-compliance", 152, 13, 9));
assert.strictEqual(ft.text, "implement-spec-compliance");
assert.ok(ft.size < 13 && ft.size >= 9 && 25 * 0.6 * ft.size <= 152 + 1e-6, "smaller, and it fits");
ft = plain(M.fitText("x".repeat(40), 152, 13, 9));
assert.strictEqual(ft.size, 9);
assert.ok(ft.text.endsWith("\u2026") && ft.text.length * 0.6 * 9 <= 152 + 1e-6, "cut, and it fits");

// ---- Gate names: two gates a gate and a gap apart would have their names on one another, so one goes a tier lower.
const gates = [{ id: "feature-gate", cx: 0 }, { id: "merge-gate", cx: 60 }, { id: "far-gate", cx: 400 }];
deep(M.labelTiers(gates, 6.6, 4).map((g) => [g.id, g.tier]), [["feature-gate", 0], ["merge-gate", 1], ["far-gate", 0]]);
// Any two names of one tier stand apart, whatever the order the gates come in.
const crowd = Array.from({ length: 6 }, (_, i) => ({ id: "gate-number-" + i, cx: i * 60 }));
const tiered = plain(M.labelTiers(crowd, 6.6, 4));
for (const a of tiered) for (const b of tiered) {
  if (a.id < b.id && a.tier === b.tier) assert.ok(Math.abs(a.cx - b.cx) >= (a.id.length + b.id.length) * 6.6 / 2 + 4, a.id + " and " + b.id + " touch");
}
deep(M.labelTiers([], 6.6, 4), []);

// ---- Stages are loops too: design, spec, ui and plan fold into one box each, like a loop does.
const stagesOf = [
  { id: "design-gate#stage", name: "design", nodes: ["design", "design-gate"] },
  { id: "ui-gate#stage", name: "ui", nodes: ["ui-design", "ui-gate"] },
];
deep(M.collapsible(tree, stagesOf), ["design-gate#stage", "ui-gate#stage", "ui-design", "tasks", "retro"]);
deep(M.collapsible(tree, undefined), ["ui-design", "tasks", "retro"]);
const states = (o) => ({ nodes: Object.entries(o).map(([id, state]) => ({ id, state })) });
// The overview keeps open the stage and the loop at work; a stage whose nodes all rest is one closed box.
deep(M.overviewClosed(tree, states({ design: "done", "design-gate": "done", "ui-design": "done", "ui-gate": "done", tasks: "waiting", retro: "todo" }), stagesOf),
  ["design-gate#stage", "ui-gate#stage", "ui-design", "retro"]);
deep(M.overviewClosed(tree, states({ design: "done", "design-gate": "done", "ui-design": "running", "ui-gate": "todo", tasks: "todo", retro: "todo" }), stagesOf),
  ["design-gate#stage", "tasks", "retro"]);
deep(M.collapseAll(tree, stagesOf), ["design-gate#stage", "ui-gate#stage", "ui-design", "tasks", "retro"]);
// One button for all: it says Collapse while anything is open, and Expand only when everything is closed.
assert.strictEqual(M.allShut(tree, stagesOf, []), false);
assert.strictEqual(M.allShut(tree, stagesOf, ["tasks"]), false);
assert.strictEqual(M.allShut(tree, stagesOf, M.collapseAll(tree, stagesOf)), true);
assert.strictEqual(M.allShut({ nodes: [{ id: "a", kind: "agent" }] }, [], []), false, "nothing to fold: nothing is shut");
// A stage's state is what its nodes say, the one needing a look first.
assert.strictEqual(M.stageState(states({ a: "done", b: "done" }), ["a", "b"]), "done");
assert.strictEqual(M.stageState(states({ a: "done", b: "waiting" }), ["a", "b"]), "waiting");
assert.strictEqual(M.stageState(states({ a: "todo", b: "todo" }), ["a", "b"]), "todo");
assert.strictEqual(M.stageState(states({ a: "done", b: "todo" }), ["a", "b"]), "running");

// ---- The second wheel: a turn across (deltaX, no shift) moves the map across, as shift and the wheel does.
deep(M.wheel({ scale: 2, x: 10, y: 20 }, { deltaX: 40, deltaY: 0, shiftKey: false }, at), { scale: 2, x: -30, y: 20 });
deep(M.wheel({ scale: 2, x: 10, y: 20 }, { deltaX: -40, deltaY: 0, shiftKey: false }, at), { scale: 2, x: 50, y: 20 });

// ---- The overview's arrangement: the closed boxes before the open part (the loops that are done) in a column above it, at
// the left, those after it (the loops to come) in a column under it, at the right, and the open part between. The
// layout's one long row is too wide for the overview's half of the page, and the order arrows to and from the open
// part go down a lane of its own at its left and at its right, so they cross none of its arrows.
const B = (id, kind, x, y, w, h, parent, closed) => Object.assign({ id, kind, x, y, w, h, parent: parent || "" }, closed ? { closed: true } : {});
const rowPlan = () => ({
  width: 1300, height: 340,
  boxes: [
    B("design-gate#stage", "stage", 0, 128, 176, 64, "", true), B("spec-gate#stage", "stage", 208, 128, 176, 64, "", true),
    B("tasks", "foreach", 416, 0, 600, 300), B("implement", "agent", 440, 100, 176, 48, "tasks"),
    B("grade", "grade", 1048, 144, 176, 48), B("retro", "agent", 1256, 144, 176, 48),
  ],
  arrows: [
    { from: "implement", to: "tasks", kind: "reruns", implied: false, points: [{ x: 500, y: 100 }, { x: 500, y: 40 }] },
    { from: "spec-gate#stage", to: "grade", kind: "back_to", implied: false, points: [{ x: 296, y: 128 }, { x: 296, y: 100 }, { x: 1136, y: 100 }, { x: 1136, y: 144 }] },
  ],
  stages: [],
});
let st = plain(M.stack(rowPlan(), 32, 24));
const at2 = (id) => st.boxes.find((b) => b.id === id);
const P = (x, y) => ({ x, y });
// The column above: its left side on the open part's, 24 apart, from the top.
assert.strictEqual(at2("design-gate#stage").x, 24); assert.strictEqual(at2("design-gate#stage").y, 0);
assert.strictEqual(at2("spec-gate#stage").x, 24); assert.strictEqual(at2("spec-gate#stage").y, 64 + 24);
// The open part is under it, 24 to the right so that a lane runs down its left; what it holds keeps its place in it.
assert.strictEqual(at2("tasks").x, at2("design-gate#stage").x); // the left sides are one line
assert.strictEqual(at2("tasks").x, 24); assert.strictEqual(at2("tasks").y, 88 + 64 + 24);
assert.strictEqual(at2("implement").x - at2("tasks").x, 440 - 416);
assert.strictEqual(at2("implement").y - at2("tasks").y, 100);
// The column under: right-aligned to the open part's right edge, 24 under it, from the top down.
const right = at2("tasks").x + 600;
assert.strictEqual(at2("grade").x, right - 176); assert.strictEqual(at2("grade").y, at2("tasks").y + 300 + 24);
assert.strictEqual(at2("retro").x, right - 176); assert.strictEqual(at2("retro").y, at2("grade").y + 48 + 24);
assert.strictEqual(st.width, right + 24); // and a lane of 24 runs down the right of it
assert.strictEqual(st.height, at2("retro").y + 48);
// Every arrow runs level or upright, and an arrow of the open part only moved.
for (const a of st.arrows) for (let i = 1; i < a.points.length; i++) assert.ok(a.points[i].x === a.points[i - 1].x || a.points[i].y === a.points[i - 1].y, a.from + " to " + a.to + " is slanted");
deep(st.arrows.find((a) => a.from === "implement").points, [P(500 - 416 + 24, 100 + 176), P(500 - 416 + 24, 40 + 176)]);
// The order, box to box. In a column it goes straight down; into the open part it goes down the lane at its left and in at its left side;
// out of it, it leaves its right side, goes down the lane at its right, and in at the top of the box.
const order = st.arrows.filter((a) => a.kind === "order");
deep(order.map((a) => [a.from, a.to]), [["design-gate#stage", "spec-gate#stage"], ["spec-gate#stage", "tasks"], ["tasks", "grade"], ["grade", "retro"]]);
deep(order[0].points, [P(112, 64), P(112, 88)]);
deep(order[1].points, [P(112, 152), P(112, 164), P(12, 164), P(12, 326), P(24, 326)]);
deep(order[2].points, [P(right, 326), P(right + 12, 326), P(right + 12, 488), P(right - 88, 488), P(right - 88, at2("grade").y)]);
deep(order[3].points, [P(right - 88, at2("grade").y + 48), P(right - 88, at2("retro").y)]);
// An arrow that joined a moved box is made again to meet its edges, and none of them runs through a box of the lead column.
const meets = (a) => {
  const f = at2(a.from), t = at2(a.to), p0 = a.points[0], p1 = a.points[a.points.length - 1];
  const edge = (b, p) => ((p.x === b.x || p.x === b.x + b.w) && p.y >= b.y && p.y <= b.y + b.h) || ((p.y === b.y || p.y === b.y + b.h) && p.x >= b.x && p.x <= b.x + b.w);
  return edge(f, p0) && edge(t, p1);
};
const inRow = ["design-gate#stage", "spec-gate#stage", "grade", "retro"];
for (const a of st.arrows.filter((a) => inRow.includes(a.from) || inRow.includes(a.to))) assert.ok(meets(a), a.from + " to " + a.to + " does not meet its boxes");
const crossesDesign = (a) => a.points.slice(1).some((p, i) => { const q = a.points[i], d = at2("design-gate#stage"); const x0 = Math.min(p.x, q.x), x1 = Math.max(p.x, q.x), y0 = Math.min(p.y, q.y), y1 = Math.max(p.y, q.y); return x1 > d.x && x0 < d.x + d.w && y1 > d.y && y0 < d.y + d.h; });
for (const a of st.arrows.filter((a) => a.kind !== "order" && inRow.includes(a.from))) assert.ok(!crossesDesign(a), a.from + " to " + a.to + " runs through a box");
// Nothing open, or nothing to stand in a column: the plan is as it came.
const allShut = rowPlan(); allShut.boxes = allShut.boxes.filter((b) => b.closed); allShut.arrows = [];
deep(M.stack(allShut, 32, 24), plain(allShut));
const onlyOpen = rowPlan(); onlyOpen.boxes = onlyOpen.boxes.filter((b) => b.id === "tasks" || b.parent === "tasks"); onlyOpen.arrows = [];
deep(M.stack(onlyOpen, 32, 24), plain(onlyOpen));

// ---- The wide arrangement, for a frame that is wide and low: the loops done in a column at the left, the open part in the
// middle, the loops to come in a column at the right, each column centred on the open part (the current loop). The arrows to
// and from the open part go through the gap between it and the column, so they cross none of its arrows.
const wide = plain(M.stackWide(rowPlan(), 32, 24));
const w2 = (id) => wide.boxes.find((b) => b.id === id);
// The open part is 300 high with its middle at 150: the column of 152 has its middle there too, the one of 120 as well.
assert.strictEqual(w2("design-gate#stage").x, 0); assert.strictEqual(w2("design-gate#stage").y, 150 - 76);
assert.strictEqual(w2("spec-gate#stage").x, 0); assert.strictEqual(w2("spec-gate#stage").y, 150 - 76 + 64 + 24);
assert.strictEqual(w2("tasks").x, 176 + 32); assert.strictEqual(w2("tasks").y, 0); // 32 from the column, the top as it was
assert.strictEqual(w2("implement").x - w2("tasks").x, 440 - 416);
assert.strictEqual(w2("grade").x, w2("tasks").x + 600 + 32); assert.strictEqual(w2("grade").y, 150 - 60);
assert.strictEqual(w2("retro").x, w2("grade").x); assert.strictEqual(w2("retro").y, 150 - 60 + 48 + 24);
assert.strictEqual(wide.height, 300); // the open part is the highest
assert.strictEqual(wide.width, w2("grade").x + 176 + 8); // and a margin of 8 for the one arrow that goes round
for (const a of wide.arrows) for (let i = 1; i < a.points.length; i++) assert.ok(a.points[i].x === a.points[i - 1].x || a.points[i].y === a.points[i - 1].y, a.from + " to " + a.to + " is slanted");
const wOrder = wide.arrows.filter((a) => a.kind === "order");
deep(wOrder.map((a) => [a.from, a.to]), [["design-gate#stage", "spec-gate#stage"], ["spec-gate#stage", "tasks"], ["tasks", "grade"], ["grade", "retro"]]);
deep(wOrder[0].points, [P(88, 74 + 64), P(88, 74 + 88)]);
deep(wOrder[1].points, [P(176, 194), P(192, 194), P(192, 150), P(208, 150)]); // out of the side, along the gap, in at the left side
deep(wOrder[2].points, [P(808, 150), P(824, 150), P(824, 114), P(840, 114)]);
deep(wOrder[3].points, [P(928, 90 + 48), P(928, 90 + 72)]);
const wMeets = (a) => {
  const f = w2(a.from), t = w2(a.to), p0 = a.points[0], p1 = a.points[a.points.length - 1];
  const edge = (b, p) => ((p.x === b.x || p.x === b.x + b.w) && p.y >= b.y && p.y <= b.y + b.h) || ((p.y === b.y || p.y === b.y + b.h) && p.x >= b.x && p.x <= b.x + b.w);
  return edge(f, p0) && edge(t, p1);
};
for (const a of wide.arrows.filter((a) => inRow.includes(a.from) || inRow.includes(a.to))) assert.ok(wMeets(a), a.from + " to " + a.to + " does not meet its boxes");
// The arrow from a column to the other goes round the margins and over the top, so it crosses no box.
deep(wide.arrows.find((a) => a.kind === "back_to").points, [P(0, 194), P(-8, 194), P(-8, -8), P(840 + 176 + 8, -8), P(840 + 176 + 8, 114), P(840 + 176, 114)]);
// An arrow of the open part only moved.
deep(wide.arrows.find((a) => a.from === "implement").points, [P(500 - 416 + 208, 100), P(500 - 416 + 208, 40)]);
// Nothing open, or nothing to stand in a column: as it came.
deep(M.stackWide(allShut, 32, 24), plain(allShut));
deep(M.stackWide(onlyOpen, 32, 24), plain(onlyOpen));

// A column higher than the open part: the loop stays in the middle of the drawing, with as much above it as below it. The columns
// are centred on it too. The drawing is as high as the column, with nothing moved by a rule of its own.
const tallPlan = (lane) => {
  const q = rowPlan(); q.boxes = q.boxes.filter((b) => b.id !== "retro" && b.id !== "grade");
  for (let i = 0; i < 5; i++) q.boxes.push(B("done-" + i, "stage", 100 + i * 4, 128, 176, 64, "", true));
  q.arrows = lane ? [{ from: "implement", to: "tasks", kind: "reruns", implied: false, points: [{ x: 500, y: lane }, { x: 500, y: 100 }] }] : [];
  return q;
};
const checkTall = (lane, why) => {
  const t = plain(M.stackWide(tallPlan(lane), 32, 24));
  const loop = t.boxes.find((b) => b.id === "tasks");
  const col = t.boxes.filter((b) => b.x === 0);
  assert.strictEqual(col.length, 7, why + ": the column");
  const above = loop.y, below = t.height - (loop.y + loop.h);
  assert.strictEqual(above, below, why + ": as much above the loop as below it");
  const colMid = (Math.min(...col.map((b) => b.y)) + Math.max(...col.map((b) => b.y + b.h))) / 2;
  assert.strictEqual(colMid, loop.y + loop.h / 2, why + ": the column is centred on the loop");
  assert.ok(t.boxes.every((b) => b.y >= 0) && t.height >= 592, why + ": nothing above the top, and the column fits");
  return t;
};
let tw = checkTall(0, "no arrow above");                   // the column, 592, is the highest: 146 above the loop and 146 below it
assert.strictEqual(tw.height, 592);
tw = checkTall(-60, "an arrow 60 above the loop");          // it goes above the loop, less than the column does
assert.strictEqual(tw.height, 592);
tw = checkTall(-250, "an arrow higher than the column does"); // 400 above the middle: the same below it
assert.strictEqual(tw.height, 800);
// A column that is no higher than the open part does not make the drawing the same above and below: what is above it (here, an arrow) stays.
const low = plain(M.stackWide(rowPlan(), 32, 24));
assert.strictEqual(low.height, 300);

// ---- Which arrangement: the one that draws the current loop larger. The loop is the same in both, only moved, so that is the
// one whose map is drawn at the larger scale in the frame. Exactly equal, the arrangement stays as it is.
const sizes = { tall: { width: 600, height: 900 }, wide: { width: 1100, height: 350 } };
assert.strictEqual(M.choose(sizes, { w: 1500, h: 420 }, "tall"), "wide"); // an ultra-wide, low frame
assert.strictEqual(M.choose(sizes, { w: 590, h: 620 }, "tall"), "tall"); // the half of a page
assert.strictEqual(M.choose(sizes, { w: 590, h: 620 }, "wide"), "tall");
// No margin that holds it to what it was: wide a little larger, and it is wide, whatever it was before; and the other way round.
const close = { tall: { width: 1000, height: 1000 }, wide: { width: 1000, height: 1000 / 1.02 } };
assert.strictEqual(M.choose(close, { w: 2000, h: 500 }, "tall"), "wide");
assert.strictEqual(M.choose(close, { w: 2000, h: 500 }, "wide"), "wide");
const closeTall = { tall: { width: 1000, height: 1000 / 1.02 }, wide: { width: 1000, height: 1000 } };
assert.strictEqual(M.choose(closeTall, { w: 2000, h: 500 }, "wide"), "tall");
const same = { tall: { width: 1000, height: 1000 }, wide: { width: 1000, height: 1000 } };
assert.strictEqual(M.choose(same, { w: 2000, h: 500 }, "wide"), "wide");
assert.strictEqual(M.choose(same, { w: 2000, h: 500 }, "tall"), "tall");
// A frame with no room, or an empty size, changes nothing.
assert.strictEqual(M.choose(sizes, { w: 0, h: 0 }, "wide"), "wide");
assert.strictEqual(M.choose({ tall: { width: 0, height: 0 }, wide: { width: 0, height: 0 } }, { w: 500, h: 500 }, "tall"), "tall");

// ---- Go to the gate: at 100%, the gate in the middle of the pane.
const gz = M.atGate(boxes, "design-gate", pane);
near(gz.scale, 1); near(gz.x + 314, 400); near(gz.y + 114, 200);
deep(M.atGate(boxes, "none", pane), { scale: 1, x: 0, y: 0 }); // no gate on the map: the map at 100%, where it was drawn

// ---- Go to the gate when a loop or stage that holds it is folded: what hides the gate is opened, and nothing else.
const shutAll = ["design-gate#stage", "ui-gate#stage", "ui-design", "tasks", "retro"];
deep(M.reveal(tree, stagesOf, shutAll, "q"), ["design-gate#stage", "ui-gate#stage", "ui-design", "retro"]); // a reviewer in a loop in tasks
deep(M.reveal(tree, stagesOf, shutAll, "implement#checks"), ["design-gate#stage", "ui-gate#stage", "ui-design", "retro"]);
deep(M.reveal(tree, stagesOf, shutAll, "ui-screen"), ["design-gate#stage", "tasks", "retro"]); // in a fanout in a stage: both open
deep(M.reveal(tree, stagesOf, shutAll, "design"), ["ui-gate#stage", "ui-design", "tasks", "retro"]); // top level, in a stage
deep(M.reveal(tree, stagesOf, shutAll, "design-gate"), ["ui-gate#stage", "ui-design", "tasks", "retro"]);
deep(M.reveal(tree, stagesOf, ["tasks"], "design"), ["tasks"]); // nothing hides it
deep(M.reveal(tree, stagesOf, shutAll, "nowhere"), shutAll); // not on the map: nothing to open
deep(M.reveal(tree, stagesOf, shutAll, ""), shutAll);

// ---- The serpent of a loop on the map: its stamp holds the loop's node and its reviewers' (in the run's graph level and in
// every task), so it turns when any of them changes, while the loop is running.
{
  const v = { nodes: [{ id: "tasks", kind: "foreach", body: [{ id: "implement", kind: "loop", reviewers: [{ id: "a", kind: "reviewer" }, { id: "b", kind: "reviewer" }] }, { id: "gate", kind: "gate" }] }, { id: "retro", kind: "loop" }] };
  const mk = (la, lb) => ({ run: { id: "r" }, nodes: [{ id: "retro", state: "done", last: "t0" }], tasks: [
    { id: "T1", nodes: [{ id: "implement", state: "running", last: "t1" }, { id: "implement-a", state: "running", last: la }, { id: "implement-b", state: "running", last: lb }, { id: "gate", state: "todo" }] },
    { id: "T2", nodes: [{ id: "implement", state: "todo" }] }] });
  const one = plain(M.loopStamps(v, mk("t1", "t1")));
  deep(Object.keys(one).sort(), ["map:implement", "map:retro"]);   // loops only, at any depth
  assert.strictEqual(one["map:implement"].state, "running");
  assert.strictEqual(one["map:retro"].state, "done");
  const two = plain(M.loopStamps(v, mk("t2", "t1")));
  assert.notStrictEqual(one["map:implement"].stamp, two["map:implement"].stamp, "a reviewer wrote");
  assert.strictEqual(one["map:retro"].stamp, two["map:retro"].stamp, "another loop did not");
  assert.notStrictEqual(two["map:implement"].stamp, plain(M.loopStamps(v, mk("t2", "t3")))["map:implement"].stamp, "the other reviewer wrote");
  deep(M.loopStamps(undefined, mk("t1", "t1")), {});
  deep(M.loopStamps(v, undefined), {});
}
console.log("ok");
