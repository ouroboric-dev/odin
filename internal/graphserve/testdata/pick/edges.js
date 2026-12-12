// The checker of the edges of the map (DESIGN.md, The map: the edges): what pick.js counts past each edge of the part
// of the map that is seen, and the words of the cue at that edge. It loads layout.js and pick.js as a page does, as
// plain scripts with no browser. It prints one line for each broken rule and exits 1 when there is one; with none it
// prints one line that starts with "ok".
//
//   node edges.js LAYOUT.JS PICK.JS VIEW.JSON...
//
// The rules
//
// - beyond(boxes, seen) counts, for each side, the boxes that are not all on this side of that edge of seen: a box
//   all in seen counts for no side, a box cut by an edge counts for that side, and a box past two edges counts for
//   both. A box that misses an edge by less than a pixel counts for no side. It gives { left, right, up, down }, each
//   a count, and changes no box it is given.
// - For each view and each scale, the boxes of its layout (each box that holds no other, as the page counts them) are
//   seen whole in a part as large as the layout, so none lies past an edge; in a part of half its width that starts at
//   the layout's start, the right side counts each box that ends past the half, and the left side none.
// - edgeWords(side, n) gives { text, name }: text "N more"; name "N more boxes" and the way, with "box" for one:
//   "to the left", "to the right", "above", "below". With n 0, or a side that is none of the four, both are "".

const fs = require("fs");
const vm = require("vm");

const broken = [];
function fail(rule) {
  broken.push(rule);
}
function want(what, got, expected) {
  if (JSON.stringify(got) !== JSON.stringify(expected)) fail(what + " is " + JSON.stringify(got) + ", want " + JSON.stringify(expected));
}

const [layoutFile, pickFile, ...viewFiles] = process.argv.slice(2);
vm.runInThisContext(fs.readFileSync(layoutFile, "utf8"));
vm.runInThisContext(fs.readFileSync(pickFile, "utf8"));
const P = globalThis.YggPick;
if (!P || typeof P.beyond !== "function" || typeof P.edgeWords !== "function") {
  console.log("pick.js sets no YggPick with beyond and edgeWords");
  process.exit(1);
}

// beyond, on boxes made for each case
const seen = { left: 100, top: 50, right: 500, bottom: 350 };
const box = (x, y, w, h) => ({ x: x, y: y, w: w, h: h });
for (const [name, boxes, expected] of [
  ["no box", [], { left: 0, right: 0, up: 0, down: 0 }],
  ["a box all in seen", [box(200, 100, 176, 48)], { left: 0, right: 0, up: 0, down: 0 }],
  ["a box on the edges of seen", [box(100, 50, 400, 300)], { left: 0, right: 0, up: 0, down: 0 }],
  ["a box that misses the edges by less than a pixel", [box(99.5, 49.5, 401, 301)], { left: 0, right: 0, up: 0, down: 0 }],
  ["a box cut by the right edge", [box(420, 100, 176, 48)], { left: 0, right: 1, up: 0, down: 0 }],
  ["a box all past the right edge", [box(640, 100, 176, 48)], { left: 0, right: 1, up: 0, down: 0 }],
  ["a box cut by the left edge", [box(40, 100, 176, 48)], { left: 1, right: 0, up: 0, down: 0 }],
  ["a box above", [box(200, -100, 176, 48)], { left: 0, right: 0, up: 1, down: 0 }],
  ["a box below", [box(200, 340, 176, 48)], { left: 0, right: 0, up: 0, down: 1 }],
  ["a box past two edges", [box(600, 400, 176, 48)], { left: 0, right: 1, up: 0, down: 1 }],
  ["a box larger than seen", [box(0, 0, 900, 900)], { left: 1, right: 1, up: 1, down: 1 }],
  ["three boxes", [box(200, 100, 176, 48), box(600, 100, 176, 48), box(800, 100, 176, 48)], { left: 0, right: 2, up: 0, down: 0 }],
]) {
  const before = JSON.stringify(boxes);
  want("beyond with " + name, P.beyond(boxes, seen), expected);
  if (JSON.stringify(boxes) !== before) fail("beyond with " + name + " changes the boxes it is given");
}

// beyond, on the layout of each view, as the page counts its boxes
function counted(plan, scale) {
  const holders = new Set(plan.boxes.map((b) => b.parent));
  return plan.boxes.filter((b) => !holders.has(b.id)).map((b) => box(b.x * scale, b.y * scale, b.w * scale, b.h * scale));
}
for (const file of viewFiles) {
  const view = JSON.parse(fs.readFileSync(file, "utf8"));
  let plan;
  try {
    plan = globalThis.YggLayout.layout(view);
  } catch (e) {
    continue; // a view the layout refuses has no map, and no edge
  }
  if (plan.boxes.length === 0) continue;
  for (const scale of [0.5, 1, 2]) {
    const boxes = counted(plan, scale), name = file.split("/").pop() + " at " + scale;
    const whole = { left: 0, top: 0, right: plan.width * scale, bottom: plan.height * scale };
    want("beyond with the whole layout of " + name, P.beyond(boxes, whole), { left: 0, right: 0, up: 0, down: 0 });
    const half = Object.assign({}, whole, { right: whole.right / 2 });
    const past = boxes.filter((b) => b.x + b.w > half.right + 1).length;
    const got = P.beyond(boxes, half);
    if (got.right !== past || got.left !== 0) fail("beyond with the first half of " + name + " is " + JSON.stringify(got) + ", want " + past + " to the right and none to the left");
  }
}

// edgeWords
for (const [side, n, expected] of [
  ["right", 3, { text: "3 more", name: "3 more boxes to the right" }],
  ["left", 1, { text: "1 more", name: "1 more box to the left" }],
  ["up", 2, { text: "2 more", name: "2 more boxes above" }],
  ["down", 1, { text: "1 more", name: "1 more box below" }],
  ["right", 0, { text: "", name: "" }],
  ["middle", 3, { text: "", name: "" }],
  ["toString", 3, { text: "", name: "" }],
]) {
  want("edgeWords(" + JSON.stringify(side) + ", " + n + ")", P.edgeWords(side, n), expected);
}

if (broken.length > 0) {
  for (const b of broken) console.log(b);
  process.exit(1);
}
console.log("ok: beyond counts the boxes past each edge, and edgeWords says how many, for " + viewFiles.length + " views");
