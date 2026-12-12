---
target: critique the graph editor page, internal/graphserve/page/page.html, in run mode and out of it (the returning operator), served build cc3edd7
p3_count: 14
url: "http://127.0.0.1:34538/g/eaa0cdfe798c69005936bed5dfc7aad0/"
pr: 
title: "Graph editor"
total_score: 27
max_score: 40
na_heuristics: 
p0_count: 0
p1_count: 3
p2_count: 18
heuristics: [{"n":1,"score":3},{"n":2,"score":3},{"n":3,"score":3},{"n":4,"score":2},{"n":5,"score":3},{"n":6,"score":3},{"n":7,"score":2},{"n":8,"score":3},{"n":9,"score":2},{"n":10,"score":3}]
target_identity: "file:internal/graphserve/page/page.html"
target_fingerprint: "sha256:5cdae38046f776bf56b3f2af0e5f03ac5ce1878711766f565af29dac58501f14"
target_path: internal/graphserve/page/page.html
timestamp: 2026-12-12T18-14-53Z
slug: internal-graphserve-page-page-html
---
Method: dual-agent (A: design-review agent · B: detector-and-browser agent)

Target: the graph editor page as served at `http://127.0.0.1:34538/g/eaa0cdfe798c69005936bed5dfc7aad0/#run=20261211-020655-265c40`. That server is the binary `ygg-cc3edd7`, and every asset it serves is byte-identical to commit **cc3edd7**, not to this branch's HEAD (017592a, the waiting-gate polish). page.html is the same in both commits, but page.css, page.js, watch.js and pick.js are not. Views: run mode (the `software` pack waiting at `version-t001-contract-gate`); in Assessment A's own browser only, two faked `api/run` views: (A) the run moved on to `version-t002-contract-gate`, seen live and on a return, and (B) the run is running with no event for 2 h, seen live and on a return; out of run mode: Leave the run, no pack, the `software` map, Details, Legend, File, Packs. Viewports 1440×900, 1280×800 and 1024×768, dark and light.

## Design Health Score

| # | Heuristic | Score | Key issue · next point |
|---|---|---|---|
| 1 | Visibility of System Status | 3 | A moved gate and a 2 h stall are both quiet: no "new gate" mark, and the tab still says "Running" · F1, F3, F4, F9 → 4 |
| 2 | Match System / Real World | 3 | The band never says what is being approved; "lets the run go on" · F2, F10, F11, F27 → 4 |
| 3 | User Control and Freedom | 3 | Leave the run lands on an empty page; panels push the gate out of view · F7, F18 → 4 |
| 4 | Consistency and Standards | 2 | One gate has four names; one state has three phrasings; Motion reads as a fourth theme · F12, F13, F20, F21 → 3 |
| 5 | Error Prevention | 3 | You can approve t002 believing it is the t001 you read · F1, F2, F11 → 4 |
| 6 | Recognition Rather Than Recall | 3 | The map never draws the gate you came back for; task slugs, not titles · F5, F10, F23 → 4 |
| 7 | Flexibility and Efficiency | 2 | The commands can't be copied from the keyboard; the exit comes before the action in tab order · F8, F14 → 3 |
| 8 | Aesthetic and Minimalist Design | 3 | Map squeezed to 227 px by "Go to the gate"; verdict footer and "Nothing is picked." always shown · F6, F15, F16, F17 → 4 |
| 9 | Error Recovery | 2 | A stalled run gives no next step; Leave the run loses the map · F3, F7 → 3 |
| 10 | Help and Documentation | 3 | The legend is 25 entries in a small scroll box, run marks last · F24, F2 → 4 |
| **Total** | | **27/40** | **Acceptable** (one point under Good) |

## Design Specificity Verdict

**Authored, in its language. Generic, in its run-mode layout.**

- **LLM assessment:** The visual language belongs to this product and nothing else. One orange means "a person decides here", the line says the kind, surfaces are flat at full strength, the page speaks Inter while the file speaks mono, and the serpent moves only when the ledger moves. No stock CI dashboard looks like this. The run-mode composition is the stock one, though: a status header over a canvas over a footer. The map is the product's signature, yet when the operator returns it is a row of closed boxes floating in a void. The gate they came back for is not drawn until they press "Go to the gate". In run mode the words carry everything and the map is decoration.
- **Deterministic scan:**
  - **Static scan** of the cc3edd7 page folder: 3 findings, all false positives. Two `overused-font` hits on the `@font-face` blocks (DESIGN.md requires Inter). One `design-system-color` black h1, which appears only because the scanner couldn't resolve the `a/` stylesheet route.
  - **Map URL** at 1440 and 1280: 3 findings. `overused-font` and `flat-type-hierarchy` are false positives, since DESIGN.md says there is no display size on purpose. `body-text-viewport-edge` on `#realm-help` (12 px from the edge) is a true measurement, but 12 px is the bar's own clear space: a judgment call, not a defect.
  - **Run-mode URL** at both sizes: empty, with no error. Not credible: the same scanner flags the font on the page without the hash. Treat it as unscanned.
- **Visual overlays:** none. The overlay was blocked by CSP: the page's `script-src` allows only its own `a/` path, and the console refused `localhost:8400/detect.js`. The live server was stopped. B's own browser checks covered contrast, target size, names, focus, overflow and reduced motion.

## Overall Impression

For the moment it was built for, the page works. You come back, the tab says "Waiting for you", and a full-width orange band tells you where, why, and the exact command for each answer. The page fails at the two other moments a returning operator meets. When the run has **moved on**, the band swaps t001 for t002 with nothing to mark it. When the run has **gone quiet**, the page still leads with "Running" and gives one amber phrase and no next step. Across all three, the map shows the least, while it should be the place you look. The biggest opportunity is to make "what changed while you were away" a first-class element of the page, not a sentence tucked into a status line.

## What's Working

1. **The waiting band.** It gives state, gate, reason, and the pre-filled `ygg approve` / `ygg reject` with the run id. It says what each answer does ("runs version-t001-implement again, with your reason"). It reads from across the room in both modes, at 5.9:1 on the orange.
2. **An honest pulse.** The serpent never spins on a timer, and a stall reads as stillness plus "no new event for 2h 0m" in warn (7.7:1 dark, 4.87:1 light). The tab title leads with the state. The page asks for the run again when the tab gets focus, so it never shows a gate that was already answered.
3. **"Since you last looked".** On a return to fake A it said "version-t001 contract-gate approved; 1 task done." Fake B added "It was waiting for a person, and is now running." The concept is exactly right for this user, and what fails is its execution (F1, F9). The access floor holds too: no contrast failure, no target under 24 px, no unnamed control, and a visible focus ring on every stop.

## Priority Issues

- **[F1 · P1] A new gate looks like the old one.**
  - **What:** when the run moves from t001's contract gate to t002's, the band swaps one digit in a 26-character id. There is no mark and no sentence. The since line lists what was approved but never says "it now waits at a different gate".
  - **Why it matters:** an operator who read t001's band before can approve t002 without reading it. This is the one error at a gate that can't be undone.
  - **Fix:** when `waiting.node` differs from the gate at the mark (or from the last view), add "It now waits at a different gate: contract-gate of 'The API says its version' (version-t002)." to the since line. Lead the band with a "New gate" word until it is seen. Use no colour for it.
  - **Suggested command:** `/impeccable clarify`
- **[F3 · P1] A stall is a footnote.**
  - **What:** a running run with no event for 2 h gets only a warn phrase at the end of the first status line. The tab says "Running" (F4). Nothing says what may be wrong or what to do.
  - **Why it matters:** PRODUCT says the page brings you back when something needs you, and a hung session needs you.
  - **Fix:** when stale, show a band built like the waiting band, in `warn` on `bg` (not on `surface`). It reads "No event for 2h 0m while running: the implementer session of version-t002 may be stuck", then the read-only commands to look (`ygg status <id>`, the session log path) and what each tells you. Lead the tab title with "No event 2h".
  - **Suggested command:** `/impeccable harden`
- **[F2 · P1] The band asks you to approve something it doesn't show.**
  - **What:** on this build the band shows only "Why:". What the contract gate decides on (repos/api 94d2c57→24443f1, openapi.yaml, verdict escalate, evidence inferred) sits behind "Read the gate's file". There it is inside a second scroller that cuts off before "## Decide" (F17).
  - **Why it matters:** this is the decision with the highest stakes on the page, and the evidence is the furthest away.
  - **Fix:** 017592a, on this branch but not in this build, already adds "It decides on:" with each section's verdict ("Contract evidence: escalate"). Check it against this gate. Have the contract line also name the move (repo, from→to commits, the contract file), since "escalate" alone doesn't say what moves.
  - **Suggested command:** `/impeccable clarify`
- **[F5 + F6 · P2] The map hides the place, then gets squeezed when you ask for it.**
  - **What:** on return the `tasks` frame is closed, and its mark says "waiting · 0 of 2". The orange diamond is drawn nowhere. "Go to the gate" opens a 276 px fields block, and the map shrinks from 457 to 227 px at 1440×900 (224 px at 1280×800), with the gate at the edge.
  - **Why it matters:** the map is the product's reason to be a page and not a terminal line, and here it shows the least exactly when the operator needs it.
  - **Fix:**
    - In run mode, open the one frame that holds the run's place and leave the rest closed.
    - Cap `#fields` at about 25vh in run mode, or show a pick's fields in the side panel. A pick should never shrink the map below the room it had.
    - Fold the run-mode verdict footer into one line (F15). Hide "Nothing is picked." (F16).
  - **Suggested command:** `/impeccable layout`
- **[F8 + F14 · P2] The commands are the action, and the keyboard can't reach them.**
  - **What:** the `code.answer` commands aren't focusable and have no copy control: you click to select all, then press Ctrl+C. Tab reaches "Leave the run" before "Read the gate's file".
  - **Why it matters:** PRODUCT promises every control works from the keyboard, and here the primary action is mouse-only.
  - **Fix:** add a 24 px "Copy" value-button after each command, which uses the existing `copied()` toast. Put the band before `.run-head` in DOM order.
  - **Suggested command:** `/impeccable harden`

## Persona Red Flags

- **The operator coming back (PRODUCT, Users).** Finds the right gate fast: the tab, then the band. Then has to open the file and scroll a nested box to learn what they approve (F2, F17). In fake A, can approve t002 thinking it is the t001 decision they read before (F1). In fake B, reads "Running" in the tab and on the page and walks away again (F3, F4).
- **The open-source operator (PRODUCT, later users).** Meets "pointer-contract", "Verdict: escalate", "Evidence: inferred", "reruns (implied)" and "realm: leaf" with no gloss. Is told approving "lets the run go on", not what it accepts (F11). Has no idea "no new event for 2h 0m" means "go check the session" (F3).
- **Alex, power user.** Has no shortcuts but Escape and no copy button. "Leave the run" drops them on "No pack or run is open" instead of the run's pack (F7). Reaching the evidence takes a click and an inner scroll.
- **Sam, keyboard and screen reader.** Can't focus the commands (F8). Tabs to the exit before the action (F14). The since line isn't a live region, so a gate change is announced only as a new id. Contrast and names pass everywhere.

## Minor Observations

- **Repeated figures:** "1d 15h (1d 15h waiting for a person)" appears on both status lines, and the task count lists every zero (F22).
- **Labels:** "waiting · 0 of 2" is an unlabeled fraction (F23).
- **Edge cues:** "1 more →" floats about 120 px below the row it counts (F25).
- **Empty map:** in overview, about 80% of the map area is empty (F26).
- **Out of run mode:** `#realm-help` shows on the empty "No pack or run is open" page (F27). Details/Overview names where it goes, not where you are (F28). Overview keeps a 30% scale left over from Details (F29).
- **At 1024 wide:**
  - "last / event" breaks mid-phrase (F30).
  - The Tasks table breaks "contra ct- gate" (F31).
  - The pack name in the bar shows as "sof…" (F34, found only by the detector agent).
- **Console:** `api/view?pack=@open` returns 404 on every load, and both agents caught it (F32).
- **Packs panel:** the raw schema error of `broken` fills the list (F33).
- **Motion toggle:** under reduced motion, `#motion-toggle` still says pressed while the serpent won't turn (F35). DESIGN.md says the system setting wins. The button should show that.

## Questions to Consider

1. Is a gate the operator hasn't seen yet an *unread* thing, like a message, not just a string that changed?
2. What is the least evidence an operator needs to approve a contract move responsibly? Why is any of it a click and a scroll away?
3. When a run has been silent for 2 h, is "Running" still a true word to lead the page and the tab?
4. During a wait, should the map open on the gate, or step aside? Right now it does neither.
5. Does the contract and machine verdict earn its ~100 px in a run view? Out of run mode the same pack says "Refused on this machine" (F20), so the run view also hides something true.

## All Findings

35 findings: 3 P1, 18 P2, 14 P3.

| ID | P | H | Where | What | Fix |
|---|---|---|---|---|---|
| F1 | P1 | 1,5,6 | `watch.js:719` since(); `#waits-words`; fake A | Gate change t001→t002 unmarked, live and on return | "It now waits at a different gate: …" in the since line; "New gate" lead on the band until seen |
| F2 | P1 | 2,5,10 | `watch.js:680` gate(); band; run, fake A | Band never shows what the contract gate decides on | Section verdicts as in 017592a, plus the move (repo, commits, contract file) |
| F3 | P1 | 1,9 | `watch.js:627/646` `#run-line`; fake B | 2 h stall is a warn phrase with no next step | Stall band in warn on bg with read-only diagnostic commands |
| F4 | P2 | 1 | `watch.js:652` document.title; fake B | Tab says "Running" for a stalled run | Lead with "No event 2h · Run …" |
| F5 | P2 | 6,1 | overview map, closed `tasks` frame | Waiting gate is not drawn on return | Open the frame that holds the run's place |
| F6 | P2 | 8,3 | `page.css:329-338` `#fields`/`#verdict` | "Go to the gate" squeezes the map 457→227 px | Cap fields ~25vh in run mode, or show them in the side panel |
| F7 | P2 | 3,9 | `page.js:2226` leaveRun | Leave the run lands on "No pack or run is open" | Open the run's pack when there is no `from` |
| F8 | P2 | 7 | `page.html:55-56` `code.answer` | Commands not focusable, no copy | Copy value-button per command |
| F9 | P2 | 1,8 | `.run-since` | Since line reads as one more status line | "While you were away:" lead in UI Strong; split items; place it above the band |
| F10 | P2 | 6,2 | `watch.js` gateWords | Band repeats the slug, never the task title | "contract-gate of the task 'The API says its version' (version-t001)" |
| F11 | P2 | 2,5 | `page.js:2632` approve-does | "lets the run go on" says nothing of what is accepted | "accepts the change of …openapi.yaml; the run goes on to move" |
| F12 | P2 | 4 | band, map, since, fields | One gate, four names | One human form in prose; node id only in commands |
| F13 | P2 | 4 | top line, band, `#gate-where` | "Waiting for you" / "waiting for a person" / "waits for a person" | "waiting for you" wherever the page speaks to the operator |
| F14 | P2 | 7 | `page.html:38` vs `:46` | Tab reaches Leave the run before the gate action | Band before `.run-head` in the DOM |
| F15 | P2 | 8 | `#verdict` in run mode | 90-107 px of verdict irrelevant to a return | One caption line, or move into the run panel |
| F16 | P2 | 8 | `#fields` | "Nothing is picked." takes 45 px always | Hide when nothing is picked |
| F17 | P2 | 8,6 | `#waiting .lines` in `#file` | Nested scrollers; "## Decide" below the inner fold | Natural height, one scroller |
| F18 | P2 | 3 | run at 1024 after panel opens | Picked gate goes out of view | `bring()` again when the map's area changes |
| F19 | P2 | 1 | loop's checks box; fake B | "checks ▶ running" beside the running implementer | Only the box whose session runs is marked running |
| F20 | P2 | 4 | `#verdict` run vs map | Run mode says accepted; map says refused on this machine | Re-check the machine read-only and say a resume would fail |
| F21 | P2 | 4 | `#motion-toggle` | Reads as a fourth theme option | Separate it; name it "Serpent motion" or give an on/off word |
| F22 | P3 | 8 | status lines | Times repeated; zero counts listed | Drop repeats and zeros |
| F23 | P3 | 6 | closed frame mark | "0 of 2" unlabeled | "0 of 2 tasks done" |
| F24 | P3 | 10 | Legend | 25 entries, run marks last, tiny scroll box | Run marks first in run mode |
| F25 | P3 | 8 | edge cues | Cue far from the row it counts; covers a box in Details | Align with the boxes past the edge |
| F26 | P3 | 8 | overview map | ~80% empty | Size or centre to content |
| F27 | P3 | 2 | `#realm-help`, no pack | Realm help shows with nothing open | Hide with no pack |
| F28 | P3 | 4 | `#level-toggle` | Label names the destination | Segmented "Overview \| Details" |
| F29 | P3 | 8 | levels and Fit | Overview keeps 30% scale | Reset to 100% on Overview when Fit is off |
| F30 | P3 | 8 | 1024 wide status line | "last / event" break; reject note drops under | nowrap per middot part |
| F31 | P3 | 8 | Tasks table in panel | Ids break at any letter | nowrap ids; anywhere-wrap only paths |
| F32 | P3 | 9 | every load | `api/view?pack=@open` 404 in console | Don't ask for @open when none was named |
| F33 | P3 | 8 | Packs panel | Raw schema error dominates the list | One-line reason, full text on expand |
| F34 | P3 | 8 | `header.bar > p.open` at 1024 | Pack name clipped to "sof…" | Let the bar give the name its width before the buttons |
| F35 | P3 | 1 | `#motion-toggle` under reduced motion | Says pressed while the serpent can't turn | Show it off and say why when the system asks for less motion |

## Since Last Run

Checked against the 2026-12-12T17-43-55Z snapshot (24/40). That run judged 017592a; this one judged the older build cc3edd7 at the address the founder gave, so nothing can show as fixed here, and the scores are not a trend of the same code.

- **Still open (22):** F4 → F2 (and worse in cc3edd7: no "It decides on" line at all); F7 → F18; F8 → F1; F9 → F9; F10 → F12; F11 → F13; F12 → F22; F15 → F6; F16 → F15, F16; F17 → F8; F23 → F7; F22 → F25; F24 → F26, F29; F25 → F28; F27 → F33; F28 → F31; F32 (the since line is not a live region); F33 → F27; F37 → F32.
- **Unchecked (15):** F1, F2, F3, F5, F6, F13, F14, F18, F19, F20, F21, F26, F29, F30, F31, F34, F35, F36.
