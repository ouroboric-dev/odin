# Product

<!-- impeccable:product-schema 1 -->

Scope: the graph editor that `ygg graph` serves (`internal/graphserve/runpage`). The UI review page of
`ygg run review` (`internal/gate/uireview`) and the terminal output of `ygg` are out of scope for now.

## Platform

web

## Users

**The operator** is the only user today. They run their own Yggdrasil instance on their own machine
to build products with agents. At first this is the project's author; later it is anyone who runs
the open-source factory. The operator opens the graph editor from a terminal (`ygg graph`) and works
in a desktop browser next to it. They use it to:

- read a graph pack as a map before they start a run;
- find out whether this machine and the graph contract would accept the pack, and if not, why;
- follow a run that is in progress, often while it runs in the background: where it is on the map,
  what waits at a gate, and the sessions and tasks so far;
- (planned) write and change graph packs.

Founders, readers and other factory builders (see Yggdrasil's `docs/1-product/users.md`) do not use
the graph editor.

## Product Purpose

The graph editor shows how a graph pack works and how a run of it is going, so that the operator
stays in control of agents that build software. A graph pack holds the graph (`graph.yaml`) and its
prompts. The factory walks that graph: exec, agent, loop, gate and grade nodes, grouped into stages,
foreach and fanout frames.

Success for the operator:

1. **Understand a pack fast.** See the stages, loops and gates of a graph at a glance, without
   reading the YAML.
2. **Trust before running.** Know before a run starts whether the pack follows the contract and
   whether this machine has what the graph names, and why not.
3. **Follow a live run.** See where a run is on the map, what waits at a gate, and the sessions and
   tasks so far.
4. **Build new packs.** Write and change graph packs without editing YAML by hand (when editing
   exists).
5. **Know when to come back.** Runs take a long time. The operator follows them in the background
   and needs to be told when something needs attention (planned; see below).

## Positioning

The graph editor is the view of Yggdrasil's own graph contract (Gungnir). It shows a pack in the
same terms the engine uses to run it: stages that end at a gate, loops with their reviewers and
checks, and realms per leaf. It gives a verdict from the same checks a run makes. The editor reads
the files and git state the factory itself uses, so it has no model of its own that can drift from
the engine.

## Operating Context

- Started with `ygg graph` from a terminal. With no argument, it opens on the list of the packs in
  `graphs.dir` of `factory.yaml` and the runs of the project. With a name or a folder, it opens that
  pack. With `--run <run-id>`, it opens that run on the map of the pack it pinned.
- Used next to the terminal, where the operator also runs `ygg run`, `ygg view status --watch`,
  `ygg run approve` and `ygg run reject`.
- Reads graph packs, prompt files, realms (`realms.dir`), `factory.yaml` and the run folders in
  `.factory/runs`.
- Runs go on for a long time and can stop at approval points (gates) where a person must decide.

## Capabilities and Constraints

Current capabilities (details in `README.md`, under `ygg graph`):

- A map of the pack, which opens as an overview of stages and frames. It has open and close
  controls, zoom, Fit, a legend, drag to move, and the wheel to zoom.
- The graph file, a node's prompt, or the run in a side panel.
- A node's keys, each with a sentence that says what the key does.
- A realm preview, which shows the checks that a realm gives to the loops of a leaf.
- A verdict in two parts: the contract part and the machine part.
- A run view: the stage, the gate that waits, the sessions, the tasks and the ledger.
- Light, dark and system modes. The page keeps the mode, Fit and the state of the legend.

Current constraints:

- The page only reads. It never writes a file, and it asks git only for a pack's commit state.
- It serves on `127.0.0.1` only. The address holds a key.
- Fonts and logo are files of the page (`page/fonts`, `page/logo`).

Planned (form agreed, design open):

- **Editing, on the text and on the map.** The map and the text of `graph.yaml` stay in sync, and
  the operator can edit either of them. This replaces the read-only constraint once it ships.
- **Notifications.** The operator can choose which events notify them, for example errors,
  escalations and a task completed. This is for runs they follow in the background.

Undecided: how notifications reach the operator (browser, OS or other), and how edits are saved and
committed.

## Brand Commitments

- **Ouroboric identity tokens.** `page/tokens.css` is a generated copy of the Ouroboric
  `docs/7-branding/identity/tokens.css` (written by `scripts/tokens-copy.sh`; do not edit it). The
  identity rules apply. International Orange (`#FF4F00`) means "brand" and "a human decides here":
  the logo, primary actions and approval points. It is never used for errors. The status colours
  `ok`, `warn` and `crit` stay separate from the accent. Text on orange is Midnight, never white.
  Dark and light modes are equally supported.
- **Logo files are trademarks.** They are never changed (`REUSE.toml`, `LicenseRef-Ouroboric-Trademark`). One
  exception, agreed by the founder on 2026-12-12: in run mode the tab's icon may be the favicon with a dot of the
  run's state in the centre of its ring, from new files beside the favicon (DESIGN.md, The tab).
- **The Norse story.** The brand is built on Norse myth, with the ouroboros as its emblem (Ouroboric
  `docs/7-branding/story/naming-and-mythology.md`). In that story the graph editor is Hlidskjalf, Odin's high seat,
  and Jormungandr, the serpent that bites its tail, is the loop. The page carries the myth in its names and in the
  serpent on loops and runs, not in ornament. The run's serpent is also its pulse: it turns when the run writes, it
  is still when the run stops, it turns orange when the run waits for a person, and it closes, biting its tail, when
  the run is done (DESIGN.md, The Serpent Rule).

The incumbent copy uses short, literal sentences. The user has not confirmed that this voice is
binding.

## Evidence on Hand

- Graph views that the tests use: `internal/graphserve/testdata/views/` (`software.json`,
  `software-helheim-go.json`, `all-kinds.json`, `large.json`, `refused.json` and others).
- Fixture packs and runs: `internal/graphserve/testdata/{store,watch,pick,layout}`.
- The real `software` graph pack, with the stages `design`, `spec`, `ui` and `plan`.

There are no user studies, testimonials or usage metrics. Do not invent them.

## Product Principles

1. **The engine's truth, shown.** The map, the keys and the verdict use the contract's own terms and
   checks. The editor never shows a picture of the graph that a run would not follow.
2. **The operator stays in control.** The page makes it clear where a person must decide, and
   reports a refusal with its reason.
3. **Overview first, detail on demand.** A pack opens as stages and frames, and the operator opens
   what they need.
4. **Long runs, short attention.** A run in the background must not need watching. The page brings
   the operator back when something needs them.

## Accessibility & Inclusion

- WCAG AA in both modes is binding. Text pairs are 4.5:1 or more, and the accent as a shape is 3:1
  or more (see the identity's contrast table).
- Every control works from the keyboard. Live regions report changes to the verdict, the run and the
  scale.
