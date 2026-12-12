---
target: critique the graph editor page, internal/graphserve/page/page.html, in run mode and out of it (the returning operator)
p3_count: 17
url: 
pr: 
title: "Graph editor"
total_score: 26
max_score: 40
na_heuristics: 
p0_count: 0
p1_count: 4
p2_count: 15
heuristics: [{"n":1,"score":3},{"n":2,"score":3},{"n":3,"score":2},{"n":4,"score":3},{"n":5,"score":2},{"n":6,"score":3},{"n":7,"score":2},{"n":8,"score":3},{"n":9,"score":2},{"n":10,"score":3}]
target_identity: "file:internal/graphserve/page/page.html"
target_fingerprint: "sha256:a170d293d74e14e5a9184d5fd7d692488dcdd33e65ec1ccd2694ef1da2033317"
target_path: internal/graphserve/page/page.html
timestamp: 2026-12-12T02-04-13Z
slug: internal-graphserve-page-page-html
---
Method: dual-agent (A: design-review agent · B: detector-and-browser agent)

# Critique: the graph editor (`internal/graphserve/page/page.html`), in run mode and out of it. Theme: the returning operator

Mode: **Operate**. Views: a large software run waiting at a gate inside the `tasks` foreach (copied run, 23h old); a toy run approved live through six gates to Done; the `software` pack out of run mode; main's finished ui-rebuild run for comparison. Light and dark, at 1440x900 and 1280x720 (and 1024, 390 and 200% zoom for spot checks).

## Design Health Score

| # | Heuristic | Score | Key issue (and next point) |
|---|---|---|---|
| 1 | Visibility of System Status | 3 | The state word comes first now. But the page is stale for up to 15 s after an answer, says nothing about what changed while the operator was away, and a task waiting at its gate shows as "running". F1, F2, F3, F4 → 4 |
| 2 | Match System / Real World | 3 | "Asks again every 15 s", "The run waits at no gate", and two names for one gate. F20, F21, F28 → 4 |
| 3 | User Control and Freedom | 2 | "Leave the run" leads to an empty page, Back leaves the app, and picking a task can change nothing you can see. F8 → 3; F13, F22 → 4 |
| 4 | Consistency and Standards | 3 | The task says running while the run says waiting; two toggle grammars. F3, F21, F22 → 4 |
| 5 | Error Prevention | 2 | A stale band offers a command the CLI refuses. F1, F5 → 3; F21 → 4 |
| 6 | Recognition Rather Than Recall | 3 | Why the gate stopped is at line 16 of a nested scroll. F5, F21 → 4 |
| 7 | Flexibility and Efficiency | 2 | No shortcuts, commands can't be copied by keyboard, "Go to the gate" buried among the zoom buttons. F6, F7 → 3; F26, F16 → 4 |
| 8 | Aesthetic and Minimalist Design | 3 | The waiting state is said 3–5 times, the verdict is noise in run mode, the map is squeezed. F9, F19, F24, F11, F12 → 4 |
| 9 | Error Recovery | 2 | A machine refusal is a path dump with no fix; a pack error is a raw jsonschema dump. F14 → 3; F25 → 4 |
| 10 | Help and Documentation | 3 | Good help sentences in context; no help at the gate, no list of keys. F5, F26 → 4 |
| **Total** | | **26/40** | **Acceptable (65%)** |

## Design Specificity Verdict

- **LLM assessment:** made for this product. It uses the engine's own terms (stage, foreach, gate, "reruns (implied)"). Kind is told by line, not colour; orange is kept for decisions; Mono for file text; the band holds the exact `ygg approve/reject` command with the run id and gate. The generic parts are the chrome: the Light/Dark/System trio, the − + Fit row, and a large empty canvas under a single row of boxes. The myth (serpent, tab dot) is still only on paper.
- **Deterministic scan:**
  - Folder scan: 3 findings, all false positives: 2 `overused-font` (Inter, chosen in DESIGN.md) and 1 `design-system-color` rgb(0,0,0) on the h1 (the scan didn't load the `a/` stylesheets).
  - URL scans at 1440x900 and 1280x720: 2 real findings: `line-length` on the verdict's `p.aside`, about 143 characters a line (F36), and `unbalanced-heading` on `#gate-where`, where "t001." wraps alone (F35).
  - False positives in the URL scans: `flat-type-hierarchy` (no display size, by DESIGN.md), `em-dash-overuse` (all 8 are CLI `--flags`) and `body-text-viewport-edge` on `#realm-help` (a 12px inset on purpose).
  - Measured by hand: 0 text elements under threshold in any state, mode or viewport. Lowest text: the pack error at 4.91:1 in light. The white chips on orange are 3.30:1 as a UI part in light, which passes narrowly. Focus is a 2px outline everywhere. No target under 24×24. A 404 on `@open` on every run-mode load.
- **Visual overlays:** none; the page's CSP blocked `detect.js` ("Refused to load the script … violates … script-src …/a/").

## Overall Impression

The last round worked. The state word comes first, the tab title starts with it, and the band gives the exact command, so a returning operator knows in a second that a gate waits for them. The page breaks down after that second. Why the run stopped is at line 16 of a gate file in a nested scroll. The task that waits says "running". After `ygg approve`, the page keeps the old gate and its old command for 11–14 s, and copying that command gives an error. Nothing says what happened while the operator was away, and a finished run ends on "The run waits at no gate." The biggest opportunity: make the band answer why the run stopped, what each answer does, whether the answer took, and what changed since the operator last looked, not only what waits.

## What's Working

1. **The state comes first everywhere:** the top line, the tab title and the band, which holds the real commands. A clear win over main.
2. **An exact visual language:** line style tells the kind, run marks pair glyph, word and colour, and Mono is kept for file text. It reads as the engine's own picture.
3. **Accessibility groundwork that holds up when measured:** every box is a labelled button whose name holds its state; `#run-said` speaks only on a change of state; contrast is enforced by a test.

## Priority Issues

- **[F1 · P1] The page is stale after an answer or a return.**
  - **What:** It polls every 15 s while a run waits (`watch.js:33`), and nothing listens for `visibilitychange` or `focus`. After each approve, the band kept the old gate for 11–14 s, and copying that command gave exit 2.
  - **Fix:** Fetch at once on visible or focus; poll every 3 s for a minute after a change; replace the pace line with "Updated hh:mm:ss".
  - **Command:** /impeccable harden
- **[F2 · P1] Nothing says what changed while the operator was away, and nothing confirms an answer.**
  - **Fix:** Keep the last ledger position seen in `localStorage`. Lead with "Since you last looked …". Add a Gates table (gate, answer, when, note).
  - **Command:** /impeccable onboard, then /impeccable clarify
- **[F3 · P1] A task waiting at its gate shows as "running"** in the Tasks table and in the counts on line 2.
  - **Fix:** Status "waiting for you" with the badge, and its own count.
  - **Command:** /impeccable clarify
- **[F5 · P2] The band does not say why the run stopped or what each answer does.**
  - **Fix:** A "Why:" line and an effects line in the band.
  - **Command:** /impeccable clarify
- **[F9 · P2] The map is squeezed in run mode:** 4 of 7 boxes at 1440, and the 224px minimum at 1280 after "Go to the gate".
  - **Fix:** One-line verdict, no "Nothing is picked." row, fields capped at about 28vh, panel at about 32vw.
  - **Command:** /impeccable layout

## Persona Red Flags

- **The returning operator:** the band may be stale (F1); nothing says what happened while they were away (F2); the table says the task runs (F3); the why is in another panel (F5); no confirmation of the answer; an empty end (F18, F28).
- **The pre-run pack reader:** the verdict sits under the map with no echo near the pack name (F15); a refusal is a path dump with no fix (F14); the overview opens at 100% when Fit is 98% (F16).
- **Alex (power user):** no shortcuts (F26); about 25 Tab stops to the tasks table; no Copy button (F6).
- **Sam (keyboard and screen reader):** the commands are not in the Tab order (F6); the band has no heading; the map is about 180px at 200% zoom (F17). Good: labelled boxes and a visible focus.

## Minor Observations

- Done gates stay full orange (F11).
- Mid-letter breaks in the tasks table (F12).
- The waiting state is said up to five times (F19).
- An orphan word in the `#gate-where` h2 (F35).
- A red 404 for `@open` (F34).

## Questions to Consider

1. Should the terminal print the page's link next to the commands, so the page and the terminal stop competing at the gate?
2. In a run, does orange mean "a person decides here" or "a person decided here"?
3. Should "since you last looked" lead the page, ahead of the run id?
4. If "waiting" could be said in one place only, which, and what would the freed room carry?

## Since Last Run (2026-12-11T22-09-03Z, 24/40, closed)

F1–F4 were shipped in 7d1a9b5 and F5–F6 in acf7a57. This run confirms them: band, state first, tab title, `#run-said`, edge cues, and "Go to the gate".

| Prev ID | Status | Evidence now |
|---|---|---|
| F7 | still open | The overview is still a thin row in an empty canvas; Fit in Details goes to 18% (new F16) |
| F8 | still open | Fit uses `aria-pressed`; the level button still names its action (new F22) |
| F9 | still open | Pressed Legend, File and "The run" are still solid inverted fills |
| F10 | still open | The legend's agent and reviewer samples are still the same outline |
| F11 | still open | The legend is still one flat list (run states outside a run not rechecked) |
| F12 | partly fixed | Titles wrap at words; `overflow-wrap: anywhere` still breaks "runnin\|g" and "23h\|44m"; the empty Note column still shows (new F12) |
| F13 | still open | Picking a task in a closed foreach changes nothing on the map (new F13) |
| F14 | still open | A refusal is a path dump with no link to the node or line (new F14) |
| F15 | still open | `#fields` still takes 40vh (new F9) |
| F16 | still open | "Nothing is picked." and the "A project may still refuse…" caveat still always show (new F9, F24) |
| F17 | still open | The realm help still takes a full row and shows with no pack open (new F23) |
| F18 | still open | No shortcuts, no skip link, about 25 Tab stops to the tasks table (new F26) |
| F19 | still open | `replaceState` only; no `#pack=`/node in the URL; Back leaves the app (new F8) |
| F20 | partly fixed | The run line now leads with the state, but is still a 7-part sentence, and line 2 repeats its times (new F19) |
| F21 | still open | "13 s" next to "2m" and "23h 43m" |
| F22 | still open | "Asks again every 15 s.", "The run waits at no gate." (new F20, F28) |
| F23 | still open | The h1 is still "Graph editor" |
| F24 | still open | Tabs still "Graph file" / "The run" (path duplication not rechecked) |
| F25 | partly fixed | The selected run now has a side bar; no age and no waiting badge in the runs list (new F29) |
| F26 | still open | The `@open` 404 still logs on every run-mode load (new F34); the empty-state sentence was not rechecked |
| F27 | still open | Light/Dark/System are still three buttons (new F32) |
| F28 | still open | At 1024 the map is 614px with the file panel alone; panel widths unchanged, so the packs panel still squeezes it |
| F29 | still open | No one-line verdict in a run, no done summary, and "accepted" lists no checks (new F18, F24) |
| F30 | still open | At 390 the document is still 432px (run) and 674px (pack) wide |
| F31 | still open | `p.aside` about 143 characters a line at 1440, 129 at 1280 (new F36) |
| F32 | still open | `#realm-help` still 12px from the edge |

Summary: of F7–F32, 0 fixed, 3 partly fixed (F12, F20, F25), and 23 still open; 2 of those were partly unchecked (F11, F24).

## All Findings

| ID | P | H | Where | What | Fix |
|---|---|---|---|---|---|
| F1 | P1 | 1/5 | `watch.js:33`; no `visibilitychange` | Band stale 11–14 s after approve; the stale command errors | Fetch on visible/focus; 3 s burst after a change; "Updated hh:mm:ss" |
| F2 | P1 | 1 | `#run-top` | No "since you last looked"; no acknowledgement of an answer | Last-seen line from `localStorage`; Gates table |
| F3 | P1 | 4/1 | Tasks table, `watch.js:549` | A task waiting at its gate shows "running" | Status "waiting for you" + badge, its own count |
| F4 | P1 | 1 | `page.html:7-8` favicon | Nothing pulls the operator back; only the title changes | State favicons; opt-in Notification |
| F5 | P2 | 5/6/10 | `#run-waits` | The band lacks the why and what each answer does | "Why:" line and effects line |
| F6 | P2 | 7/a11y | `code.answer` | Commands not focusable; no copy | Copy button with "Copied" status |
| F7 | P2 | 7 | `#go-place` | "Go to the gate" buried in the zoom row | Gate name in the band as a button |
| F8 | P2 | 3 | `leaveRun` page.js:2092; `replaceState` | Leave leads to an empty page; Back goes to about:blank | Leave to the pinned pack; `pushState` |
| F9 | P2 | 8 | page.js:2053, page.css:311 | Map squeezed (4 of 7 boxes at 1440; 224px at 1280) | One-line verdict, no empty-pick row, 28vh fields, 32vw panel |
| F10 | P2 | DESIGN | page.js:2052 | File panel opens in run mode, against the Overview First Rule as written | Write the exception into DESIGN.md, or start it closed after F5 |
| F11 | P2 | One Lever | `.gate .shape` page.css:648 | Done gates stay accent-filled | Outline diamond for done/skipped gates in run mode |
| F12 | P2 | 8 | `.run-table td` page.css:496 | Mid-letter breaks | No wrap in status/step/attempt/time |
| F13 | P2 | 1/3 | `pickTask` page.js:994 | Picking a task in a closed foreach does nothing visible | Open the fold and pick the current node |
| F14 | P2 | 9 | `#verdict` (out of run) | Refusal is a path dump, with no fix and no node link | Plain fix sentence; node as a value button; short paths |
| F15 | P2 | 1 | `#verdict` | No verdict echo near the pack name | Verdict chip in the bar |
| F16 | P2 | 7 | opening scale | Opens at 100% when Fit is 98%; Details Fit at 18% | Open fitted at ≥75%; a readable floor |
| F17 | P2 | a11y | 200% zoom | Top lines take 265 of 450px | Collapse the top lines; panel closed below ~1000px |
| F18 | P2 | 8 | Done state | No outcome, no success mark | Done summary; ✓ in `ok` |
| F19 | P3 | 8 | state word, band, `#gate-where`, map | Waiting said 3–5 times; line 2 repeats times | Drop the panel h2; line 2 only stage and tasks |
| F20 | P3 | 2 | watch.js:551 | "Asks again every 15 s." | "Updated hh:mm:ss" |
| F21 | P3 | 4/6 | band vs map | `version-t001-contract-gate` vs `contract-gate` | One name in both places |
| F22 | P3 | 4/3 | `#zoom-fit`, `#level-toggle` | Two toggle grammars; turning Fit off shows no change | Segmented Overview/Details; Fit off restores the earlier scale |
| F23 | P3 | 8 | no pack open | Realm picker, help and File show with nothing open | Hide when no pack is open; shorten the help |
| F24 | P3 | 8 | page.js:431, 465 | Verdict and caveat are noise in run mode | One line, or hidden |
| F25 | P3 | 9 | packs list | Raw jsonschema dump | Plain sentence, details on demand |
| F26 | P3 | 7/10 | page.js keys | No shortcuts | g/f/+/−/o/p; list them in the legend |
| F27 | P3 | 8 | `.edge` page.css:299 | Cues far from the boxes; in Details they cover labels | Centre on content; avoid boxes and labels |
| F28 | P3 | 2 | page.js:2473 | "The run waits at no gate." | "Nothing waits for you." / "Done. Nothing waits for you." |
| F29 | P3 | One Lever | runs list | A waiting run is muted text | Waiting badge + `accent-text` |
| F30 | P3 | 8 | run panel | Done fanout table clutters the panel | Fold under "Done earlier" |
| F31 | P2 | 1 | `.run-now` | A running run has no pulse | Serpent; meanwhile a "no new line for Nh" note |
| F32 | P3 | 8 | `.mode` | Light/Dark/System take prime space | One small control |
| F33 | P3 | 2 | `tasks` box mark | "0 of 2" of what | "0 of 2 done" |
| F34 | P3 | 9 | `start()` page.js:2613 | The `@open` probe logs a red 404 on every run-mode load | Ask only when the command named a pack, or answer with 204 |
| F35 | P3 | 8 | `#gate-where` | The h2 wraps "t001." alone | `text-wrap: balance` (or drop it, F19) |
| F36 | P3 | 8 | `#verdict p.aside` | About 143 characters a line at 12px | `max-width: 75ch` |
