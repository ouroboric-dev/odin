---
target: critique the graph editor page, internal/graphserve/page/page.html, in run mode and out of it (the returning operator)
p3_count: 9
url: "http://127.0.0.1:34538/g/e291320c14b988d0d438767d4d1b1632/"
pr: 
title: "Graph editor"
total_score: 28
max_score: 40
na_heuristics: 
p0_count: 0
p1_count: 4
p2_count: 15
heuristics: [{"n":1,"score":3},{"n":2,"score":3},{"n":3,"score":2},{"n":4,"score":3},{"n":5,"score":3},{"n":6,"score":3},{"n":7,"score":2},{"n":8,"score":3},{"n":9,"score":3},{"n":10,"score":3}]
target_identity: "file:internal/graphserve/page/page.html"
target_fingerprint: "sha256:5cdae38046f776bf56b3f2af0e5f03ac5ce1878711766f565af29dac58501f14"
target_path: internal/graphserve/page/page.html
timestamp: 2026-12-12T14-40-44Z
slug: internal-graphserve-page-page-html
---
Method: dual-agent (A: design-review agent · B: detector-and-browser agent)

Target: `internal/graphserve/page/page.html`, served byte-identical to the worktree at cc3edd7, in run mode (`#run=20261209-014714-8f75c8`, a done run; waiting and running states faked in Assessment A's browser only by intercepting `api/run`/`api/runs`) and out of it, the returning operator first.

## Design Health Score

| # | Heuristic | Score | Key issue · next point |
|---|---|---|---|
| 1 | Visibility of System Status | 3 | Run mode says its state very well; the runs list does not mark the waiting run; "Go to the gate" leaves the gate under an edge cue; a reload erases the since line · F1, F3, F9 → 4 |
| 2 | Match System / Real World | 3 | One state, four names; unlabelled durations; "key-points mode" unexplained · F12, F13, F21 → 4 |
| 3 | User Control and Freedom | 2 | Back leaves the tool; reload loses the pack; Leave drops focus on body · F9, F10, F11, F17 → 3 |
| 4 | Consistency and Standards | 3 | Runs have an address and packs don't; waiting vocabulary; loop ids in the Gate column · F10, F11, F12, F18 → 4 |
| 5 | Error Prevention | 3 | One click selects the reject line with its `"..."` placeholder · F14 → 4 |
| 6 | Recognition Rather Than Recall | 3 | Picking a task shows the node's schema, not its run; the legend is a long scroller · F6, F7, F19 → 4 |
| 7 | Flexibility and Efficiency | 2 | No copy, no map shortcuts, a Tab stop per box, coarse wheel zoom · F15, F16, F20, F22 → 3 |
| 8 | Aesthetic and Minimalist Design | 3 | Verdict and "Nothing is picked." take map height in run mode; paths on the band; empty map ground · F2, F4, F5, F13 → 4 |
| 9 | Error Recovery | 3 | "No new event for 12m" gives no next step · F8 → 4 |
| 10 | Help and Documentation | 3 | Legend hard to scan; realm help with no pack open · F19, F24 → 4 |
| **Total** | | **28/40** | **Good** |

## Design Specificity Verdict

**LLM assessment: authored for this product.** The serpent as the run's pulse, the waiting band that names the gate, the reason, both prefilled commands and what each answer does, the "since you last looked" sentence, a state-first tab title, kinds told by line style, decided gates drawn as outlines. Nothing reads as a dashboard template. The weakness is structural: run mode reuses the pack-reading layout (verdict, "Nothing is picked.", schema-first fields) without giving up its space.

**Deterministic scan:** `page.html` alone: exit 0, 1 advisory. The `page/` folder: exit 2, 3 findings. Run URL at 1440×900 and 1280×800: 0 findings. Pack URL (opens on "No pack is open"): 3. False positives: `overused-font` (Inter is DESIGN.md's choice, enforced by `style_test.go`), `design-system-color` h1 black (the CLI couldn't load CSS from the served `a/` path), `flat-type-hierarchy` (weight separates headings on purpose). Real and agreeing with the review: `body-text-viewport-edge` on `#realm-help` (F24). Detector-only: a deliberate 404 on `api/view?pack=@open` every load (F28).

**Visual overlays:** none. Blocked by the page's CSP (`script-src` limited to the page's `a/` path).

## Overall Impression

The "it waits for me" moment is now very good: the tab title, the serpent, the since line and the band answer what changed and what to do. What follows lets it down: the band says what to type but not what is decided (paths fill it), "Go to the gate" hides the gate under a cue, the map is squeezed by pack-reading panels, and out of run mode the runs list does not single out the run that needs you. Biggest opportunity: run mode should give its space to the run.

## What's Working

1. The waiting band: the One Lever Rule made literal, with state, reason, exact commands and their effects.
2. "Since you last looked" plus re-asking on focus: the right model for a background run.
3. Status never by colour alone; visible 2px focus rings on all 19 stops in run mode; main text 16.9:1 dark, 19.4:1 light.

## Priority Issues

- **[F1 · P1]** The runs list hides the waiting run (grey "waiting for a person · live", no badge, no order). Fix: waiting badge and `accent-text` word, "waiting for you at <gate>", waiting first, last event. `/impeccable clarify`.
- **[F2 · P1]** The band's "It decides on" shows provenance paths, not the gate file's verdict. Fix: prefer a verdict line from the later sections; provenance as `node (kind): N files`. `/impeccable clarify`.
- **[F3 · P1]** "Go to the gate" lands the gate under the "3 more →" cue; cut off in light mode with File open. Fix: centre the place or keep a cue-sized margin; cues avoid the picked box. `/impeccable layout`.
- **[F4 · P1]** In run mode the map gets ~370px at 1440×900 (200–260px after a pick; 250px at 1280×800) while the verdict and "Nothing is picked." keep ~130px. Fix: one-line verdict, drop the empty row, fields in the side panel or ≤25vh. `/impeccable layout`.
- **[F6 · P2]** A picked task or gate shows schema docs, not its run facts. Fix: run facts first, key docs in a disclosure. `/impeccable distill`.

## Persona Red Flags

- **Background operator (PRODUCT.md):** list doesn't show which run needs her (F1); band gives paths, not the verdict (F2); F5 erases the since line (F9); stale run without lock state or next command (F8).
- **Later open-source operator (PRODUCT.md):** unexplained "key-points mode", "foreach over tasks", "realm preview" (F21, F24); three names for waiting (F12); unlabelled durations (F13); long legend (F19).
- **Alex (power user):** no copy action (F15); no shortcuts, a Tab stop per box (F16); zoom halves per notch (F20); Back exits (F10); repeated task-id prefix (F7).
- **Sam (assistive tech):** commands not in the Tab order (F15); Leave drops focus on body (F17); ~50 Tab stops in Details (F16). Works: `role=status` text and box `aria-label`s.
- **Riley (stress tester):** reload erases the since line and the pack (F9, F11); Back to `about:blank` (F10); reject with "..." (F14); 900px bar loses the pack name (F25); "16 sent back" mixes escalations (F18).

## Minor Observations

Cues float at the area's middle over empty ground (F5); Gates table breaks words (F7); at Fit the waiting gate looks like gates still to come (F23, trades against the founder's 2026-12-12 decision); pressed Motion is heavy (F26); an opened stage's gate stays off-screen (F27).

## Questions to Consider

1. Should a waiting run open on the decision (band plus the gate file's verdict sections), with the map as a strip?
2. Should "since you last looked" survive a reload and keep a short history?
3. On a run's map, do gates still to come need full orange?
4. Does the contract verdict earn ~90px on every run screen?

## All Findings

28 findings: 4 P1, 15 P2, 9 P3, no P0.

| ID | P | H | Where | What | Fix |
|---|---|---|---|---|---|
| F1 | P1 | 1 | out of run, `#run-list` (`runItem`, page.js:2058) | A waiting run is listed in plain grey, with no badge or order | Waiting badge and `accent-text` word, "waiting for you at <gate>", waiting first, last event |
| F2 | P1 | 8, 2 | run, `.waits-decides` (watch.js:681–711) | "It decides on" shows provenance paths, not the gate's verdict | Prefer a verdict line from the later sections; shorten provenance to node: N files |
| F3 | P1 | 1 | run, `#go-place` / `.edge` cues | The gate lands under "3 more →"; cut off in light mode with File open; the loop mark is cut at the bottom | Centre the place or keep a margin the size of a cue; cues avoid the picked box |
| F4 | P1 | 8, 1 | run, `#fields`/`#verdict` 40vh | The map shrinks to ~200–370px; verdict and "Nothing is picked." keep ~130px | Fold the verdict to a line; drop the empty row; fields in the side panel or ≤25vh |
| F5 | P2 | 8 | both, `.map-area` overview | One row of boxes over 400–500px of empty ground; cues float mid-height; Fit off cuts boxes | Open at Fit when ≥75%, or centre the row; anchor cues to the content |
| F6 | P2 | 6 | run, `#fields` | A picked task or gate shows schema docs, not its run facts | Run facts first, then runs table; key docs in a disclosure |
| F7 | P2 | 6, 2 | run, `.run-table` (page.css:543) | `overflow-wrap:anywhere` breaks ids, answers and dates mid-word; empty columns; repeated prefix | nowrap on id/answer/date; strip the shared prefix; hide empty columns |
| F8 | P2 | 9 | run, stale `.run-line` | "No new event for 12m" with no next step or lock state | Say whether a process holds the lock; else show `ygg resume <id>` |
| F9 | P2 | 3, 1 | run, `keepSeen` on pagehide (page.js:2370) | A reload counts as "looked" and erases the since line | Skip reload navigations, or keep the last since sentence until the run changes |
| F10 | P2 | 3, 4 | both, `replaceState` (page.js:2185, 2222) | Back from a run or home goes to `about:blank` | Push history when opening a run or pack; handle `popstate` |
| F11 | P2 | 3, 4 | out of run | Opening a pack doesn't change the URL; reload loses it | `#pack=<name>`, like `#run=` |
| F12 | P2 | 2, 4 | top line, band, panel, list | "Waiting for you" / "waiting for a person" / "It waits for a person" / `stopped` | "waiting for you" wherever a person is addressed |
| F13 | P2 | 8 | run, `#run-line` | Unlabelled durations, plus spend and last event chained on one line | "Ran 1d 11h (12h 39m your wait…)"; move spend and last event to line 2 |
| F14 | P2 | 5 | run, `#answer-reject` | One click selects the reject line with `"..."`, ready to run | Select up to `--reason `, or `"<your reason>"`, which a shell refuses |
| F15 | P2 | 7, 1 | run, `.answer` (page.js:2911) | No copy and no feedback; the commands aren't keyboard-reachable | Copy buttons with "Copied" in `role=status`; keep the text selectable |
| F16 | P2 | 7 | both, `control()` (page.js:618) | Every box is a Tab stop; no arrow keys | Roving tabindex; arrows; Home/End; a key to go to the run's place |
| F17 | P2 | 3 | run → out, `leaveRun` | Focus falls to `<body>`, nothing announced | Focus the run's entry in the panel; announce "Left the run" |
| F18 | P3 | 4, 2 | run, done, Gates table and outcome | Loop escalations listed as gates; "16 sent back" alarms | A Kind column; split the outcome sentence |
| F19 | P2 | 10, 6 | both, `#legend` | 2,810px of prose in a 280px window; run glyphs far down | Run section first in run mode; split Kinds and Run states; one line each |
| F20 | P3 | 7 | both, wheel zoom | One notch: 100% → 51% | Scale zoom per `deltaY`, clamped |
| F21 | P3 | 2 | run, band "Why" | "key-points mode" not explained | Add which gates it stops at |
| F22 | P3 | 7 | both, `#zoom-fit` | Turning Fit off keeps the fitted scale | Restore the earlier scale and position |
| F23 | P3 | 1 | run, at Fit | The waiting gate isn't told apart from gates still to come at small scale | Ring in `text`, or a "waiting" label, below 60% |
| F24 | P3 | 8 | out of run, nothing open, `#realm-help` | Realm picker, help line and File show with nothing open; 12px from the edge (detector agrees) | Hide them until a pack is open |
| F25 | P2 | 4 | out of run, 900px `.bar` | The pack name disappears; Motion is clipped (`scrollWidth` 919) | Shrink the title and realm before the pack name |
| F26 | P3 | 8 | both, `#motion-toggle` | Pressed Motion is as heavy as the chosen mode | Outline it with a sign, or group the settings quieter |
| F27 | P3 | 1 | out of run, opening a stage | The opened frame's gate stays off-screen behind "6 more →" | Scroll the opened frame, or its gate, into view |
| F28 | P3 | 9 | both, page.js:2980 `askView(NAMED)` | A deliberate 404 on `api/view?pack=@open` shows as a red console error on every load | Answer 200 with an empty view, or 204 |

## Since Last Run

Against the 2026-12-12T09-46-42Z snapshot (27/40). "Fixed" would mean this run saw it fixed; "unchecked" means this run had no evidence either way.

- Still open (19): F2 (runs list → F1), F3 (nothing out of run mode says a run waits), F4 (→ F4), F5 (→ F3), F7 (→ F5, F3), F11 (→ F17), F12 (→ F11), F13 (→ F24), F14 (→ F4), F16 (→ F15), F18 (→ F16), F19 (→ F5), F22 (band gives no time waited), F24 (→ F7), F26 (theme buttons take prime space), F27 and F33 (→ F24), F28 (→ F28), F31 ("software 0.1.0" twice).
- Partly fixed (2): F8 (mark kept on hide, but a reload erases it → F9), F9 (the serpent glyph now leads; the run id is still as bold as the state word).
- Unchecked (12): F1, F6, F10, F15, F17, F20, F21, F23, F25, F29, F30, F32.
