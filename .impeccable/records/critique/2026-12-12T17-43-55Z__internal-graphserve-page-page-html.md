---
target: critique the graph editor page, internal/graphserve/page/page.html, in run mode and out of it (the returning operator)
p3_count: 13
url: "http://127.0.0.1:8766/g/05048945c86f086114ddede339529205/"
pr: 
title: "Graph editor"
total_score: 24
max_score: 40
na_heuristics: 
p0_count: 0
p1_count: 5
p2_count: 19
heuristics: [{"n":1,"score":3},{"n":2,"score":3},{"n":3,"score":2},{"n":4,"score":2},{"n":5,"score":2},{"n":6,"score":3},{"n":7,"score":2},{"n":8,"score":2},{"n":9,"score":3},{"n":10,"score":2}]
target_identity: "file:internal/graphserve/page/page.html"
target_fingerprint: "sha256:5cdae38046f776bf56b3f2af0e5f03ac5ce1878711766f565af29dac58501f14"
target_path: internal/graphserve/page/page.html
timestamp: 2026-12-12T17-43-55Z
slug: internal-graphserve-page-page-html
---
Method: dual-agent (A: design-review agent · B: detector-and-browser agent)

Target: `internal/graphserve/page/page.html`, served byte-identical to the branch at 017592a, in run mode (`#run=20261211-020655-265c40`, the `software` pack waiting at `version-t001-contract-gate`; Assessment A also served, in its own browser only, two changed `api/run` views: (A) the run moved on to another gate, and (B) the run is running but stalled for 2 h) and in map mode (no pack, `software`, `broken`).

## Design Health Score

| # | Heuristic | Score | Key issue · next point |
|---|---|---|---|
| 1 | Visibility of System Status | 3 | The "since" mark never moves while the tab stays visible, and a waiting run can't be seen from map mode · F1, F2, F13, F21 → 4 |
| 2 | Match System / Real World | 3 | One gate has four names, and "escalate" is the engine's word · F4, F10, F11 → 4 |
| 3 | User Control and Freedom | 2 | A pack has no address; Details and the side panel lose the gate; "Leave the run" lands on nothing · F3, F6, F7, F23 → 3; F30 → 4 |
| 4 | Consistency and Standards | 2 | Waiting has four wordings; two toggle styles in one row; File shows with no pack open · F10, F11, F25, F26 → 3; F14 → 4 |
| 5 | Error Prevention | 2 | The reject line, pasted as it is, runs with the reason `"..."`; nothing shows the change before an approve · F4, F14, F18 → 3; F21 → 4 |
| 6 | Recognition Rather Than Recall | 3 | The operator carries a commit range to the terminal by hand; a reload forgets the pack · F1, F3, F8 → 4 |
| 7 | Flexibility and Efficiency | 2 | No keyboard shortcuts, every box is a Tab stop, no Copy button · F3, F17, F19 → 3 |
| 8 | Aesthetic and Minimalist Design | 2 | The map is squeezed to about 220 px by the fields and a verdict the run already settled; zero counts are listed · F12, F15, F16 → 3; F22, F24 → 4 |
| 9 | Error Recovery | 3 | Refusals say how to fix them, but the packs list shows a raw schema dump · F27 → 4 |
| 10 | Help and Documentation | 2 | The evidence and the keys are missing where they're needed; the realm help line is always on · F4, F19, F33 → 3 |
| **Total** | | **24/40** | **Acceptable** |

## Design Specificity Verdict

**LLM assessment: made for this product.** These choices could belong to no other tool:
- The map tells kinds apart by their lines: dash-dot for a stage, dashed for a foreach, solid for a loop, a viper head on the loop's return, dotted for implied arrows.
- Orange appears only where a person decides.
- The band gives the exact `ygg approve` / `ygg reject` commands with the run id and gate filled in.
- The serpent ring turns only when the ledger writes.

Two parts are generic:
- The chrome is a row of identical outlined buttons (14 of them in run mode).
- The Overview is one row of boxes along the top of a large empty field, which looks like any pipeline tool.

**Deterministic scan.** What was scanned and what it found:
- **CLI, `page.html` alone:** 1 advisory, "h1 is rgb(0,0,0)". This is a false positive: the CLI couldn't resolve `a/tokens.css` or `a/page.css`, so it scanned with no CSS.
- **CLI, the page folder:** 2 × `overused-font` (Inter) at `page.css:34,41`. This is deliberate in DESIGN.md.
- **URL, map mode, 1440×900 and 1280×720:** 3 findings:
  - `overused-font` and `flat-type-hierarchy`: both deliberate. DESIGN.md says "the page has no display size".
  - `body-text-viewport-edge` on `#realm-help` (12 px from the edge): true, but the 12 px is the bar's documented clear space, so whether it matters is a design call.
- **URL, run mode, all viewports (390, 1280, 1440):** returned `[]`. This is not evidence of a clean page: the same Inter share that triggers the finding in map mode is there. Why the scan of the hash URL returns nothing is not known.
- **Contrast:** no WCAG failure in either scheme, in any state tested. The lowest is the pack error text (`crit` on `surface`, light mode) at 4.91:1.
- **Focus:** a 2 px outline on every stop. On the orange band it is drawn in `on-accent` (5.9:1).

**Visual overlays.** No reliable overlay was available: the page's CSP blocked `detect.js` in both modes. The CSP allows scripts only from `script-src …/a/`, and no `[impeccable]` line appeared.

## Overall Impression

The run's front door is good now. The tab title starts with "Waiting for you", and the orange band says where the run waits, why, and what each answer does. The calm, honest liveness (no spinner, a stale run is called stale) is right for this product.

But the operator coming back is served on only one path: they hide the tab, come back, and run mode is open. Every other return fails:
- **The browser stays visible beside the terminal**, which is how PRODUCT.md describes the operator working. The "since you last looked" mark then never moves (F1).
- **They come back to map mode.** It has no address, so a reload shows "No pack is open" (F3), and nothing there says a run waits for them (F2).
- **The run has moved on to another gate.** The band is the same orange, and nothing says "now waits at a new gate" (F8, F9).

At the high-stakes moment, the band gives the gate's verdict ("Contract evidence: escalate") but not the evidence, and nothing on the page lets them see the change (F4).

**The biggest opportunity: make "what needs you" follow the operator** across a visible window, map mode and a reload, and put the evidence (the diff command) next to the decision.

## What's Working

1. **The waiting band.** It puts the state first and names the gate, the task and the reason. Its commands are filled in and each one says what it does ("lets the run go on.", "runs version-t001-implement again, with your reason."). The focus outline on the orange is drawn in `on-accent`. The colour stays at full strength, and one orange means one thing.
2. **Honest liveness.** The serpent turns only on a new ledger line. A stalled run says "no new event for 2h 10m" in strong `warn`, and "Updated …" is always shown. A failed request says it shows the view it had and is asking again.
3. **Refusals that explain themselves.** The verdict gives the check's own words and a concrete "To fix it: …". Every key in the fields has a sentence that says what it does. The map boxes are `role=button` with full labels such as "gate contract-gate, waiting · 1d 15h".

## Priority Issues

**[F1 · P1] The "since you last looked" mark only moves when the tab is hidden or closed**
- **What:** `keepSeen` runs only on `visibilitychange`→hidden and on `pagehide` (`page.js:2969–2974`); `focus` only asks for the run again. An operator whose browser stays visible beside the terminal always sees "Since you opened the run at …", and that line grows to "…and N more" over hours.
- **Why it matters:** this is the scene PRODUCT.md names (a run in the background, the terminal beside the browser), and the feature is built for exactly that scene.
- **Fix:** keep the mark on window `blur` after 5 s or more of focus, and on `focus` set `run.since = lastSeen()` as `comeBack` does. Add a small "Mark as seen" control on the line.
- **Suggested command:** /impeccable harden

**[F2 · P1] In map mode, a run waiting for you can't be seen**
- **What:** the runs list sits in the Packs panel, which is closed whenever a pack is open, and it is only polled while that panel is open (`runsTick`, `page.js:2139`). The list entry is a grey caption, "waiting for a person", and the tab title stays "Graph editor".
- **Why it matters:** it breaks the product principle that the page brings the operator back to the run.
- **Fix:**
  - Poll `api/runs` all the time.
  - While a run waits, show a one-line strip under the bar: "Run … waits for you at contract-gate · Open the run". Orange is legitimate here, because a person decides.
  - Start the title with "Waiting for you ·".
- **Suggested command:** /impeccable onboard (the return state), then /impeccable clarify

**[F4 · P1] At the decision, the band gives the verdict, not the evidence**
- **What:** `decision`/`concludes` (`watch.js:729–766`) reduce the "Contract evidence" section to "escalate". They drop `Move: repos/api: 94d2c576a607 → 24443f18fb6f` and `Contract: repos/api/openapi.yaml`, and nothing on the page shows the change.
- **Why it matters:** the operator approves without seeing what they approve, or has to copy a commit range by hand.
- **Fix:**
  - For a section whose verdict is `escalate`, show its evidence lines in place of the verdict.
  - Add a third command under "Answer in a terminal": "See the change: `git -C repos/api diff 94d2c576a607 24443f18fb6f -- openapi.yaml`".
  - Say "needs a person" rather than "escalate".
- **Suggested command:** /impeccable clarify

**[F3 · P1] A pack opened in map mode has no address**
- **What:** `openPack` (`page.js:2915`) never writes to the address, so a reload or a reopened tab shows "No pack is open". The level, the folds and the pick are lost too. Only `#run=` gets an address.
- **Why it matters:** it is the colder of the two returns: the operator has to find the pack again from nothing.
- **Fix:** write `#pack=<name>&pick=<id>` with `replaceState` and read it in `start()`, as `#run=` is read.
- **Suggested command:** /impeccable harden

**[F5 · P1] At 200% zoom (720×450 CSS px), the map can hardly be reached**
- **What:** `#run-top` is 302 px tall with no cap (`page.css:174`). That leaves `main` 75 px, and the 224 px map scrolls inside those 75 px. This fails WCAG 1.4.4 and 1.4.10.
- **Fix:** cap `#run-top` at 45vh with `overflow:auto`, keeping the band's first line and commands first. Below about 600 px of height, let the body scroll instead of nesting the scroll inside `main`.
- **Suggested command:** /impeccable adapt

## Persona Red Flags

**Alex (power user)**
- There is no key for "Go to the gate", Fit or Details.
- In Details there are 56 Tab stops between the map tools and the fields (F19).
- The commands can't be copied without the mouse (F17).
- There is no deep link to a pack or a picked node (F3).
- `#level-toggle` throws away the map's position (F6).
- Fit gives an unreadable 30% (F24).

**Sam (accessibility)**
- `code.answer` can't take focus (F17).
- At 200% zoom, `main` is 75 px tall (F5).
- With nothing picked, the only heading is the H1 (F20).
- `#run-since` is silent to a screen reader (F32).

What works for Sam: full labels on the map boxes, labelled edge cues, and `#run-said` announcing "waiting for you at …".

**The background operator** (PRODUCT.md: follows a run in the background, terminal beside the browser)
- The "since" mark never moves (F1).
- A waiting run can't be seen from map mode (F2).
- A move to a new gate looks the same as before (F8, F9).
- A running run doesn't say what runs (F13).
- There is no evidence at the gate (F4).

**The pack author coming back to the map**
- A reload loses the pack (F3).
- A map and verdict that are stale after an edit to `graph.yaml` show no "read at" time (F21).
- The packs list shows a raw schema dump (F27).
- The realm help and the File button show with nothing open (F33, F26).

## Minor Observations

- **Only the detector and browser checks found these:**
  - **F34:** at 1280×720 the open legend covers the "design" box (15 text overlaps). DESIGN.md promises "the start of the map is not under it".
  - **F35:** with the `broken` pack and both panels open at 1280, `#map` (577 px) is wider than `main` (480 px), and the "There is no map…" sentence is cut off.
  - **F36:** at 390 px the bar overflows sideways. That is not a target size.
  - **F37:** the deliberate 404 on `api/view?pack=@open` logs a red console error on every load.
- **F7 goes against what 017592a just promised.** "Go to the gate" now lands the gate clear of the cues. But "Read the gate's file" narrows the map afterwards, which puts the contract-gate label under "3 more →".
- **F22 is scoped to fit the founder's decision.** The founder rejected a gutter for the cues and chose that cues keep their place and count what they cover, so the finding is only that the cues sit at the area's vertical middle (y ≈ 548), far from the one row of boxes (y ≈ 400–450).
- **F14 challenges the founder's 2026-12-12 decision** that gates still to come keep the orange fill. See Questions to Consider, 2.

## Questions to Consider

1. **Is the page where the decision is made, or only where it is announced?** The operator answers in the terminal anyway, so why doesn't the band carry the one command that shows the evidence?
2. **Should orange mean "a person decides here", or "this run's mode will stop here for a person"?** In this unattended run, the map promises seven decisions the run never asked for: design, spec, ui, plan, feature, merge and pointer gates all passed by themselves in 0 s.
3. **What counts as "looking" for an operator whose browser is visible all day?** Should "seen" be something the operator marks?
4. **Should map mode open on "what needs you"** (waiting runs) before any pack map?

## All Findings

37 findings: 5 P1, 19 P2, 13 P3, no P0.

| ID | P | H | Where | What | Fix |
|---|---|---|---|---|---|
| F1 | P1 | 1, 6 | run, `keepSeen` (page.js:2417, 2969–2974) | The "since" mark moves only on hide or pagehide; with the browser visible it always counts from the opening | Keep it on `blur` after ≥5 s of focus; set `since` on `focus`; a "Mark as seen" control |
| F2 | P1 | 1 | map, `runsTick` (page.js:2139), `runItem` | A waiting run can't be seen: the list is in a closed panel and only polled while it is open; the title doesn't change | Always poll; a waiting strip under the bar; "Waiting for you ·" title |
| F3 | P1 | 3, 6, 7 | map, `openPack` (page.js:2915) | A pack has no address; a reload or a reopened tab shows "No pack is open" | `#pack=<name>&pick=<id>`, read in `start()` |
| F4 | P1 | 2, 5, 6 | run, `.waits-decides` (watch.js:729–766) | "Contract evidence: escalate": the move and the contract path are dropped; no way to see the change | Show the evidence lines for `escalate`; a "See the change: git diff …" command; "needs a person" |
| F5 | P1 | 8 (WCAG 1.4.4/1.4.10) | run, `#run-top` (page.css:174) | At 200% zoom, `main` is 75 px and the map scrolls inside it | Cap `#run-top` at 45vh; let the body scroll below 600 px of height |
| F6 | P2 | 3 | both, `showLevel` (page.js:1945) | Details resets the scroll to 0,0, so the waiting gate is thrown off screen | Centre the run's place, or bring the picked box into view |
| F7 | P2 | 3 | run, `showPanel`/`openGateFile` (page.js:211, 2443) | A panel opening narrows the map; the gate goes under "3 more →" and its mark is cut | After a panel opens or closes, `bring()` the pick or the place into view |
| F8 | P2 | 6 | run, watch.js:784–810 | The "since" line misses a move to a new gate, failed task nodes and blocked tasks | Keep `waiting.node` in the SEEN record; "Now waits at X"; name blocked and failed tasks |
| F9 | P2 | 1 | run, `#run-since` (page.css:199) | The "since" line has no weight, so a new gate looks the same as the old | Sign plus UI Strong lead, right above the band |
| F10 | P2 | 2, 4 | run, band, fields, since line, file | One gate has four names (`version-t001-contract-gate`, `contract-gate`, `version-t001 contract-gate`, `pointer-contract`); `version-T001` vs `-t001` | Prose: "contract-gate in task version-t001"; full id only in commands; label the kind |
| F11 | P2 | 4 | both, `WORDS.stopped` (watch.js:230) | "Waiting for you" / "waiting for a person" / "waiting" / "waiting for you" | "waiting for you" everywhere |
| F12 | P2 | 8 | run, `top` (watch.js:634–672) | "1d 15h (1d 15h waiting…)" twice; "0 done · 0 running · 0 blocked"; "0.00 USD" | Drop zero counts and repeated times; run id, graph and spend in a caption |
| F13 | P2 | 1 | run, top lines | A running run doesn't say what runs (that is only in the closed panel) | "Now: implement (attempt 2 of 3) in version-t002, 3h" |
| F14 | P2 | 4, 5 | run, gates still to come | Gates still to come keep the orange fill in an unattended run where they all passed by themselves; "done" doesn't tell passed from approved | Fill only the waiting gate, plus gates the mode will stop at; "passed" vs "approved" (challenges the 2026-12-12 decision) |
| F15 | P2 | 8 | both, `#fields` 40vh (page.css:339) | A pick (including the one "Go to the gate" makes) shrinks the map from about 430 px to 220 px, or to its 224 px floor at 1280 | Fields at most 25vh in run mode, or put them in the side panel |
| F16 | P2 | 8 | run, `#verdict`, `#fields` | About 90 px of contract verdict the run already settled; "Nothing is picked." stays | Empty `#verdict` in run mode; hide `#fields` when nothing is picked |
| F17 | P2 | 7 | run, `code.answer` (page.html:55–56) | The commands can't take focus and there is no Copy button | Copy buttons; "Copied" in `#run-said` |
| F18 | P2 | 5 | run, reject line (watch.js:631) | `--reason "..."` runs as pasted, with the reason "..." | `--reason ""` plus a hint; `ygg reject` refuses an empty or "..." reason |
| F19 | P2 | 7, 10 | both, `control()` (page.js:619) | Every box is a Tab stop (56 in Details), with no arrow keys and no shortcuts | Roving tabindex with arrows; `g`/`f`/`d` keys, listed in the legend |
| F20 | P2 | Sam | run | The only heading is H1 "Graph editor" | An `h2` for the waiting line; hidden `h2`s for Map and Verdict |
| F21 | P2 | 1, 5 | map, listeners (page.js:2969) | No re-read on return; the map and verdict can be stale with no "read at" time | `load()` on visible or focus in map mode, keeping folds and pick; "Read at …" |
| F23 | P2 | 3 | run → map, `leaveRun` (page.js:2273) | A run opened by its address leaves to "No pack is open" | Open the run's pack as a map |
| F34 | P2 | 8 | both, `#legend` at 1280×720 | The open legend covers the "design" box (15 overlaps), against DESIGN.md | Reserve the legend's width in the map, or offset the drawing while it is open |
| F22 | P3 | 8 | both, `.edge` (page.css:327) | The cues sit at the area's vertical middle (y ≈ 548), far from the row of boxes (y ≈ 400–450) | Align them to the drawing's vertical middle, clamped (no gutter, per the founder's decision) |
| F24 | P3 | 8 | both, Overview / Fit | One row of boxes uses about 15% of the height; Fit goes down to an unreadable 30% | Centre the drawing vertically; give Fit a floor of about 50% |
| F25 | P3 | 4 | both, `#level-toggle` (page.js:1952) | "Details" names the level it moves to, while Fit shows its own state by being pressed | A segmented Overview \| Details control |
| F26 | P3 | 4 | map, no pack | File shows, and opens a panel saying "No pack is open" | Hide `#file-toggle` in `showNoPack` |
| F27 | P3 | 9 | map, `packItem` (page.js:308) | A broken pack's list entry is a raw schema dump with an absolute path | A plain sentence with a fix; the path written from the graphs folder |
| F28 | P3 | 8 | run, `.run-table` | `overflow-wrap:anywhere` breaks "contra / ct- / gate" | `break-word` for mono ids; Step `min-width: 14ch` |
| F29 | P3 | 4 | run, Gates table vs gate file | Local "03:11:08" next to "02:11:08Z" | Show the zone, or "local time" in the table heads |
| F30 | P3 | 3 | both, Escape (page.js:3003) | Esc doesn't close the file or packs panel, and focus doesn't return | Esc closes the panel and gives focus back to its toggle or to `#gate-read` |
| F31 | P3 | 1 | map, packs panel runs | A waiting run has no waiting badge | The 12 px waiting badge plus `accent-text` |
| F32 | P3 | Sam | run, `#run-since` | Not a live region | Write it once into `role=status` on `comeBack` |
| F33 | P3 | 8, 10 | map, `#realm-help` | Shown all the time, even with no pack open and the realm set to None | Show it while the picker has focus or a realm is chosen; keep it as `aria-describedby` |
| F35 | P3 | 8 | map, `broken` at 1280 with both panels open | `#map` is 577 px in a 480 px `main`, so the sentence is cut | `min-width:0` and wrap the no-map sentence |
| F36 | P3 | 8 | both, 390 px | The bar overflows (`scrollWidth` 517 in run mode, 759 in map mode) | Wrap the bar below 600 px (not a target size) |
| F37 | P3 | 9 | both, `askView(NAMED)` (page.js:3033) | The deliberate 404 logs a console error on every load | Answer 204 or an empty 200 |

## Since Last Run

Checked against the 2026-12-12T14-40-44Z snapshot (28/40). Where this run had no evidence either way, the item is marked unchecked.

- **Partly fixed (2):**
  - **F2:** "It decides on" now gives the verdict, not provenance, but drops the evidence (→ F4).
  - **F3:** "Go to the gate" lands clear of the cues, but opening a panel puts the gate back under one (→ F7).
- **Still open (15):**
  - The runs list doesn't mark the waiting run: F1 → F2, F31.
  - The map is squeezed by the fields and the verdict: F4 → F15, F16.
  - One row of boxes over empty ground, cues mid-height: F5 → F22, F24.
  - A picked gate shows schema docs before its run facts: F6.
  - Ids broken mid-word in the run tables: F7 → F28.
  - A reload counts as "looked": F9 (`pagehide` still calls `keepSeen`).
  - Back leaves the tool: F10 (still `replaceState`, page.js:2232, 2269).
  - A pack has no address: F11 → F3.
  - Four wordings of waiting: F12 → F11.
  - Unlabelled durations on the top line: F13 → F12.
  - The reject line is ready to run with "...": F14 → F18.
  - No Copy button: F15 → F17.
  - Every box is a Tab stop: F16 → F19.
  - The realm help and File show with nothing open: F24 → F33, F26.
  - The deliberate 404 console error: F28 → F37.
- **Unchecked (11):** F8, F17, F18, F19, F20, F21, F22, F23, F25, F26, F27.
