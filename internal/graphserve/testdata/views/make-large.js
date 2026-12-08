// Writes large.json: a view of 200 nodes for the tests of the graph editor's layout. It is a long row of stages,
// each with its approval point and what publishes it, every third with a reviewer under it, then a fanout and a
// foreach whose body holds a loop. To make the file again, from internal/graphserve:
//
//   node testdata/views/make-large.js > testdata/views/large.json
//
// It uses no random number and no clock, so it writes the same bytes every time. TestLargeViewMadeAgain holds the
// file to what this writes.
"use strict";

const STAGES = 55;
const LOOP = "implement"; // the one loop; a reviewer's session key is this, a hyphen and the reviewer's id

const lines = []; // the text of graph.yaml, line by line
const refs = [];

function say(value) {
  return Array.isArray(value) ? "[" + value.join(", ") + "]" : String(value);
}

// node writes one node to the text and returns it for the view. into is the text's indent; inside, when given,
// writes the node's reviewers or its body, and returns them under the key the view uses.
function node(into, id, kind, pairs, implied, inside) {
  const pad = " ".repeat(into);
  const out = { id: id, kind: kind, line: lines.length + 1, end_line: 0, fields: [] };
  // A reviewer has no kind in the file, and its id there is its own: the view names it by its session key.
  lines.push(pad + "- id: " + (kind === "reviewer" ? id.slice(LOOP.length + 1) : id));
  if (kind !== "reviewer") lines.push(pad + "  kind: " + kind);
  for (const [key, value] of pairs) {
    lines.push(pad + "  " + key + ": " + say(value));
    out.fields.push({ key: key, value: value });
  }
  if (implied) out.implied = implied.map(([key, value]) => ({ key: key, value: value }));
  if (inside) Object.assign(out, inside(into + 4));
  out.end_line = lines.length;
  return out;
}

function ref(from, to, kind, implied) {
  refs.push(implied ? { from: from, to: to, kind: kind, implied: true } : { from: from, to: to, kind: kind });
}

function agent(into, id, role, input, output, more) {
  const pairs = [["role", role], ["prompt", "prompts/" + role + ".md"], ["scratch", true]];
  return node(into, id, "agent", pairs.concat(more || [], [["input", input], ["output", output]]));
}

// One stage: the agent, every third time a reviewer under it, its approval point and its publication. A gate
// after a reviewer names the stage it runs again, as the reviewer is the agent nearest before it; every tenth
// stage's gate names the stage five before, which gives the map long ways back that cross.
function stage(i) {
  const id = "stage-" + String(i).padStart(2, "0");
  const out = [agent(2, id, "planner", ["brief", "decisions", "rejection", "date"], "ygg.design/v1")];
  let reruns = "";
  if (i % 3 === 0) {
    out.push(agent(2, id + "-review", "reviewer", [id], "ygg.conformance/v1", [["reviews", id]]));
    ref(id + "-review", id, "reviews");
    ref(id + "-review", id, "input");
    reruns = id;
  }
  if (i % 10 === 0) reruns = "stage-" + String(i - 5).padStart(2, "0");
  if (reruns) {
    out.push(node(2, id + "-gate", "gate", [["gate", "design"], ["reruns", reruns]]));
    ref(id + "-gate", reruns, "reruns");
  } else {
    out.push(node(2, id + "-gate", "gate", [["gate", "design"]], [["reruns", id]]));
    ref(id + "-gate", id, "reruns", true);
  }
  out.push(node(2, id + "-docs", "publish", [["from", id], ["to", "docs/" + id]]));
  ref(id + "-docs", id, "from");
  return out;
}

function screens() {
  const pairs = [["over", "ui-outline"], ["assemble", "ygg.ui/v1"]];
  ref("ui-design", "ui-outline", "over");
  return node(2, "ui-design", "fanout", pairs, [["reviews", 2]], (into) => {
    lines.push("    nodes:");
    const body = [
      agent(into, "ui-screen", "designer", ["ui-outline", "rejection", "date"], "ygg.ui-screen/v1"),
      agent(into, "ui-review", "reviewer", ["ui-outline", "ui-screen"], "ygg.ui-review/v1"),
    ];
    ref("ui-screen", "ui-outline", "input");
    ref("ui-review", "ui-outline", "input");
    ref("ui-review", "ui-screen", "input");
    return { body: body };
  });
}

function reviewer(into, name) {
  const input = ["task", "change", "open_findings", "check_results", "rejection"];
  const pairs = [["role", "reviewer"], ["prompt", "prompts/" + name + ".md"], ["input", input], ["output", "ygg.review/v1"]];
  return node(into, LOOP + "-" + name, "reviewer", pairs);
}

function implement(into) {
  const input = ["task", "open_findings", "check_results", "rejection", "refusal"];
  const pairs = [["realm", "leaf"], ["role", "implementer"], ["input", input], ["output", "ygg.implement/v1"]];
  return node(into, LOOP, "loop", pairs, [["attempts", 3]], (deeper) => {
    lines.push(" ".repeat(into) + "  reviewers:");
    return { reviewers: ["spec-compliance", "simplicity", "quality"].map((name) => reviewer(deeper, name)) };
  });
}

function tasks() {
  return node(2, "tasks", "foreach", [["over", "tasks"]], null, (into) => {
    lines.push("    nodes:");
    const gate = (name) => {
      ref(name + "-gate", LOOP, "reruns", true);
      return node(into, name + "-gate", "gate", [["gate", name]], [["reruns", LOOP]]);
    };
    const back = (id, kind) => {
      ref(id, LOOP, "back_to");
      return node(into, id, kind, [["realm", "leaf"], ["back_to", LOOP]], [["returns", 2]]);
    };
    return { body: [implement(into), gate("feature"), gate("merge"), back("land", "merge"), gate("pointer"), back("move", "pointer")] };
  });
}

lines.push("# A long graph, written by make-large.js for the tests of the graph editor's layout.");
lines.push("name: large", "version: 0.1.0", "schema: 2", "nodes:");
let nodes = [node(2, "setup", "exec", [["run", ["make", "setup"]], ["repo", "."]])];
for (let i = 1; i <= STAGES; i++) nodes = nodes.concat(stage(i));
nodes.push(agent(2, "ui-outline", "planner", ["brief", "rejection", "date"], "ygg.ui-outline/v1"));
nodes.push(screens());
nodes.push(agent(2, "plan", "planner", ["brief", "decisions", "ui-design", "rejection", "refusal", "date"], "ygg.plan/v1"));
ref("plan", "ui-design", "input");
nodes.push(node(2, "ready", "tasks", [["from", "plan"], ["leaves", "docs/leaves.yaml"], ["back_to", "plan"]], [["returns", 2]]));
ref("ready", "plan", "from");
ref("ready", "plan", "back_to");
nodes.push(node(2, "leaves", "init", [["from", "docs/leaves.yaml"]]));
nodes.push(node(2, "plan-gate", "gate", [["gate", "plan"]], [["reruns", "plan"]]));
ref("plan-gate", "plan", "reruns", true);
nodes.push(tasks());
nodes.push(node(2, "grade", "grade", []));

const view = {
  pack: { name: "large", version: "0.1.0", dir: "/packs/large", design_input: false },
  text: lines.join("\n") + "\n",
  nodes: nodes,
  refs: refs,
  verdict: { contract: { ok: true }, machine: { ok: true } },
};
process.stdout.write(JSON.stringify(view, null, 1) + "\n");
