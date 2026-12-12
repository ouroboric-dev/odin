---
target: critique the graph editor page, internal/graphserve/page/page.html, in run mode and out of it (the returning operator)
p3_count: 12
url: "http://127.0.0.1:34538/g/fcc96d6af7712842f2ed512fd4e9ba46/"
pr: 
title: "Graph editor"
total_score: 27
max_score: 40
na_heuristics: 
p0_count: 0
p1_count: 6
p2_count: 15
heuristics: [{"n":1,"score":3},{"n":2,"score":3},{"n":3,"score":2},{"n":4,"score":3},{"n":5,"score":3},{"n":6,"score":2},{"n":7,"score":2},{"n":8,"score":3},{"n":9,"score":3},{"n":10,"score":3}]
target_identity: "file:internal/graphserve/page/page.html"
target_fingerprint: "sha256:54ef819d5a3ecf9bf619d230615983c985eb7a3c30588d055b13c2a958fe1318"
target_path: internal/graphserve/page/page.html
timestamp: 2026-12-12T09-46-42Z
slug: internal-graphserve-page-page-html
---
Method: dual-agent (A: design-review agent · B: detector-and-browser agent)

Target: `internal/graphserve/page/page.html`, served from 35d6cd3 (byte-identical to the worktree when the critique started), in run mode (`#run=20261209-014714-8f75c8`, a done run; waiting and running states faked in the browser only by intercepting `api/run`/`api/runs`) and out of it, the returning operator first.

## Design Health Score

| # | Heuristic | Score | Key issue · next point |
|---|---|---|---|
| 1 | Visibility of System Status | 3 | Run mode says its state very well; out of run mode a waiting run is invisible · F2, F3, F5, F8 → 4 |
| 2 | Match System / Real World | 3 | Plain sentences; long engine ids repeated · F20, F27, F22 → 4 |
| 3 | User Control and Freedom | 2 | Picking squeezes the map to a strip; Leave the run lands on an empty page; reload loses the pack · F4, F11, F12 → 3 |
| 4 | Consistency and Standards | 3 | Orange-filled gates in a done run's foreach; run list breaks glyph+word+colour · F1, F2, F15 → 4 |
| 5 | Error Prevention | 3 | Commands quoted right; orange where nobody decides, stale since-line · F1, F8, F30 → 4 |
| 6 | Recognition Rather Than Recall | 2 | Foreach body shows state only for a task picked in a hidden table; pack map has no route to runs · F10, F2, F15, F16 → 3 |
| 7 | Flexibility and Efficiency | 2 | No shortcuts, no arrow keys between boxes, no pack deep link · F18, F12 → 3 |
| 8 | Aesthetic and Minimalist Design | 3 | Flat and restrained; permanent boilerplate, Fit at 18–30% · F14, F19, F13 → 4 |
| 9 | Error Recovery | 3 | Refusals in the check's words; refused node not linked, no fix sentence · F32 → 4 |
| 10 | Help and Documentation | 3 | Per-key sentences excellent; legend lacks decided/skipped gate looks · F15, F18 → 4 |
| **Total** | | **27/40** | **Acceptable** |

## Design Specificity Verdict

- **LLM assessment:** Run mode is clearly authored for this product: line style tells kind, orange kept for "a person decides here", decided gates as outlines, the edge-to-edge band with the gate's own why and both `ygg` commands each with its effect, state-first tab title, "since you last looked". Out of run mode the page falls back to a category-standard shell (file list, canvas, theme switch); the returning operator gets nothing there.
- **Deterministic scan:** file scan 1 advisory; directory scan 2 warnings + 1 advisory; plain URL 2 warnings + 1 advisory at 1440x900 and 1280x800; run-mode URL 0 at both (unexplained, not a clean pass). False positives: `overused-font` (Inter is DESIGN.md's choice), `flat-type-hierarchy` (h1/h2 at 14px by weight on purpose), `design-system-color` black h1 (the scan could not resolve the `a/…` stylesheets from disk). Detector-only: `#realm-help` 12px from the right edge (F33). Browser check: no opacity between 0 and 1, filter, shadow, gradient or alpha colour; all text ≥ 5.08:1 (lowest: light-mode "accepted" green); every Tab stop has a visible 2px focus ring.
- **Visual overlays:** blocked by CSP ("Refused to load the script 'http://localhost:8400/detect.js' because it violates … script-src …/a/"). No overlay available.

## Overall Impression

The run view at a waiting gate is now the page's best moment: the band explains the decision and each answer before you type it. Everything around that moment undercuts it: the map loses the gate as soon as you go to it or read its file, at 200% zoom the band takes the whole window, and out of run mode a waiting run is a grey caption in a closed panel. Biggest opportunity: make every view, not only `#run=`, know and say that a run waits for you.

## What's Working

1. The waiting band: edge-to-edge accent with Midnight words (≈5.9:1), the gate file's why, what it decides on, two shell-quoted commands each followed by its consequence; last of the top lines so the state word never jumps.
2. State in several channels: tab title leads with the state, `#run-said` announces only changes, run marks use glyph + word + colour; colour is never alone on the map.
3. The map's grammar: line style for kind, dotted "reruns (implied)", focusable "N more →" edge cues, a sentence for every key in the fields.

## Priority Issues

- **[F3 · P1] Out of run mode, nothing says a run waits.** Tab says "Graph editor"; "Packs and runs" has no count; pack map is silent; `runsTick` only polls while the panel is open. **Why:** fails Principle 4 for the returning operator. **Fix:** poll `api/runs` always; "Packs and runs · 1 waits"; "1 waiting ·" in the tab title; a one-line notice on the pack map with "Open the run". **Command:** /impeccable shape
- **[F2 · P1] The run list says every state in the same muted caption.** **Why:** breaks DESIGN.md's glyph-and-word rule; the waiting run must be read for. **Fix:** reuse the map's run marks; waiting runs first under "Waiting for you (1)". **Command:** /impeccable polish
- **[F1 · P1] Orange-filled gates in a done run.** Opening `tasks` on the done run shows feature-, merge-, pointer-, contract-gate accent-filled; body boxes stateless. **Why:** against the One Lever Rule and the 2026-12-12 decision. **Fix:** aggregate state across tasks when none is picked; decided outline when no task owes a decision; never fill orange in a done run. **Command:** /impeccable polish
- **[F6 · P1] At 200% zoom a waiting run is unusable.** Bar + top lines + band take all 450 CSS px, `main` gets 12px, no scroll. **Why:** WCAG 1.4.4/1.4.10; PRODUCT.md makes AA binding. **Fix:** let the body scroll below the work row's minimum, or cap `#run-top` at ~45vh with its own scroll, commands kept visible. **Command:** /impeccable adapt
- **[F4 · P1, F5 · P1] The map loses the run's place right after the band.** Any pick grows `#fields` to 40vh (map becomes a 220px strip, gate at the edge); "Read the gate's file" pushes the gate out of view and only a new run answer brings it back. **Fix:** fields ~25vh in run mode with a collapse, or "Picked" in the side panel; `bring(place.box)` on panel open/close and resize when the place was in view. **Command:** /impeccable layout

## Persona Red Flags

- **Alex (power user):** no keys for Fit/Details/Go to the gate/File, Tab walks 40+ boxes (F18); no copy button (F16); reload loses the pack (F12); Leave the run goes to an empty page (F11); three bar buttons for a theme (F26).
- **Sam (accessibility):** 200% zoom dead end (F6); `code.answer` not focusable (F16); since-line never announced (F17); picked box has no `aria-pressed` (F29). Works: logical Tab order, clear ring even on the band, Esc closes the legend and returns focus.
- **The background follower** (tab visible beside the terminal, back hours later): no since-line because the tab never hid (F8); a plain map says nothing (F3); waiting run is grey (F2); "Read the gate's file" hides the gate (F5); a done run shows four orange gates (F1); "Done · Run …" no louder than the id (F9).
- **The pre-run checker:** realm select, jargon help line and a File button with nothing open (F13, F27); Fit unreadable at 18% (F19); refusal names a gate without link or fix (F32). Works: the "✓ Accepted / × Refused by the contract" chip.

## Minor Observations

Edge cues sit at the map area's middle and cover marks and labels (F7). The since-line is set only on hide/pagehide and never retires (F8, F17). The state word has the id's weight and no glyph (F9). The foreach body doesn't say which task it shows (F10). ~136px of verdict caption and "Nothing is picked." on every view (F14). Legend lacks decided/skipped gates and lists states last (F15). Fit ignores legibility (F19). The band repeats long engine ids (F20). Opening a pack leaves both panels open (F21). P3: gate's own wait time (F22), waiting task 5,000px down (F23), wrapping tasks table (F24), toggle grammar (F25), `--reason` split at narrow widths (F30), pack name twice (F31), 404 on `api/view?pack=%40open` every load (F28).

## Questions to Consider

1. When a run waits, the band holds the whole decision. Why is the map still the largest thing on screen, and should the gate file sit beside the band?
2. Is "the tab was visible" the same as "the operator looked"? What attention signal should "since you last looked" trust?
3. Should any view ever be silent about a run that waits for you?
4. In key-points mode most future gates pass on their own (16 in this run). Does orange on a future gate mean "a person decides here" or "a person might"?

## Since Last Run

Against `2026-12-12T02-04-13Z` (26/40):

- **Fixed (8):** F1 band staleness, F2 since-you-last-looked, F3 waiting task said as waiting, F5 why and effects in the band, F10 file panel closed in run mode, F15 verdict chip in the bar, F18 done outcome, F20 "Updated hh:mm:ss".
- **Partly fixed (5):** F4 (state-first tab title; favicon unchecked), F11 (decided outline at top level, still orange in a done run's foreach body: now F1), F14 (refusal in the check's words; no node link or fix: now F32), F19 (repetition reduced; long ids still repeat: now F20), F31 (stale-run note; serpent unbuilt).
- **Still open (16):** F6 → F16, F7, F8 → F11, F9 → F4/F14, F16 → F19, F17 → F6 (now P1: the band grew), F21 → F20, F22 → F25, F23 → F13, F24 → F14, F26 → F18, F27 → F7, F29 → F2 (now P1), F32 → F26, F33, F34 → F28.
- **Unchecked (7):** F12, F13, F25, F28, F30, F35, F36.

## All Findings

| ID | P | H | Where | What | Fix |
|---|---|---|---|---|---|
| F1 | P1 | 4/1/5 | run · foreach body (`writeMark` page.js) | Done run: body gates accent-filled, body boxes stateless until a task is picked | Aggregate state across tasks; decided outline when no task owes a decision; never orange in a done run |
| F2 | P1 | 1/4/6 | out · runs list (`runItem`; `.pack .note` muted) | All run states one muted caption, no glyph, no order | Run-mark glyph + word + colour; waiting runs first under "Waiting for you (n)" |
| F3 | P1 | 1 | out · bar, tab title, pack map; `runsTick` | Nothing says a run waits; runs polled only with the panel open | Poll always; count on the toggle; "1 waiting ·" title; notice on the pack map |
| F4 | P1 | 3/8 | both · `#fields` max-height 40vh (page.css:335) | Any pick drops the map to a 220px strip; fields can't collapse | ~25vh in run mode with collapse, or Picked in the side panel; centre the gate after settle |
| F5 | P1 | 1 | run · `openGateFile`, `showPlace` | Opening a panel pushes the gate out of view until the next run answer | `bring(place.box)` on panel open/close and resize if it was in view |
| F6 | P1 | a11y | both, worst waiting · body grid | At 200% zoom bar+top lines+band take 450px; `main` 12px; no scroll | Body scroll below the work row's minimum, or cap `#run-top` ~45vh with its own scroll |
| F7 | P2 | 8/1 | both · `.edge` top: calc(50% - 12px) | Cues at the area's middle cover marks and labels, overlap each other | Reserved gutter, or centre on the boxes they count and avoid labels |
| F8 | P2 | 1/5 | run · `comeBack`, `keepSeen` | Mark set only on hide/pagehide; never retires; plain styling | Also on blur/idle; retire after ~30s focused or a "Seen" button; UI Strong lead |
| F9 | P2 | 1 | run · first top line (`.run-id`, `.run-state` strong) | State word same weight as the id; no glyph; no crit for failed | Id regular or mono-muted; run-mark glyph before the word |
| F10 | P2 | 6 | run · foreach frame | Nothing says which task the body shows or that one can be picked | "showing task …t013 (waiting)" value button or a task switcher on the frame |
| F11 | P2 | 3 | run→out · `leaveRun` | Leave lands on an empty page; file panel stays on "No pack is open." | Leave to the run's pack as a plain map; file panel back on the graph file |
| F12 | P2 | 3/7 | out · address | Opening a pack doesn't change the URL; reload loses pack, level, folds, pick | `#pack=<name>[&node=<id>]`, restored on load |
| F13 | P2 | 8 | out, no pack · bar, toolbar | File and Realm preview shown with nothing to act on | Hide until a pack is open |
| F14 | P2 | 8 | both, worst run · `#verdict`, `#fields` empty | ~90px verdict + caption and 46px "Nothing is picked." on every view | One-line verdict in run mode; caption out of run mode only; drop the empty row |
| F15 | P2 | 10/4 | both · legend | No decided/skipped gate samples; states last of 22 entries | Add both samples; states first in run mode |
| F16 | P2 | a11y | run · `code.answer` | Commands not focusable; select-all is mouse-only and unsignposted | Copy button, "Copied" status, call `copied()` |
| F17 | P2 | a11y | run · `#run-since` | Since-line not in a live region | Write it once into the status on return |
| F18 | P2 | 7 | both · keyboard | No shortcuts; no arrow keys between boxes | Arrows along edges; g/f/d/./l; list them in the legend |
| F19 | P2 | 8 | both · map area | Fit at 18–30% unreadable; drawing in the top quarter; Overview 98% cut | Legibility floor; centre vertically; fit when nearly fitting |
| F20 | P2 | 2 | run · band, run panel heading | "…t013-feature-gate, in the task …t013": task named twice, gate not by its map name | "feature-gate, in task t013 (title)"; full id only in the commands |
| F21 | P2 | 8 | out · opening a pack from the list | Packs and file panels stay open; first map squeezed | Close both on open, as at start |
| F22 | P3 | 2 | run · band | No time this gate has waited | "Waiting for you at feature-gate for 25m." |
| F23 | P3 | 1 | run · The run panel | Waiting task is row 13 of 27, ~5,000px down | Sort or scroll to it on open |
| F24 | P3 | 8 | run · tasks table | Titles wrap 5–6 lines; empty Step/Note columns | Drop empty columns; clamp titles |
| F25 | P3 | 4 | both · Details/Overview | Button names the level it goes to; Fit is a pressed toggle | Segmented pair with `aria-pressed` |
| F26 | P3 | 8 | both · bar | Light/Dark/System take prime space | One small control |
| F27 | P3 | 2 | out · realm help line | Permanent jargon caption | Show on focus/hover, or one short sentence |
| F28 | P3 | 9 | both · load | `api/view?pack=%40open` 404 on every load | 204, or tell the page at start |
| F29 | P3 | a11y | both · map boxes | Picked box has no `aria-pressed` | Set it on the picked box |
| F30 | P3 | 5 | run · reject command | `--reason` splits at narrow widths | Break at spaces only, or scroll |
| F31 | P3 | 8 | run · bar and top line | "software 0.1.0" twice | Drop one in run mode |
| F32 | P3 | 9 | out · refused verdict | "gate design-gate" not a value button; no fix sentence | Link "gate <id>"; add "To fix it:" |
| F33 | P3 | 8 | out · `#realm-help` (detector) | Text ends 12px from the viewport edge (rule wants 16px); aligned with the bar on purpose | Judgment call; resolves with F27 if the line goes |
