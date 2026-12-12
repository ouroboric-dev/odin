---
target: internal/graphserve/page/
p3_count: 5
total_score: 17
max_score: 20
p0_count: 0
p1_count: 0
p2_count: 5
title: "Graph editor"
target_identity: "file:internal/graphserve/page"
timestamp: 2026-12-12T17-44-58Z
slug: internal-graphserve-page
---
### Audit Health Score

| # | Dimension | Score | Key Finding |
|---|-----------|-------|-------------|
| 1 | Accessibility | 3 | Each second, a map box's accessible name is rewritten, 7 times a second on a run that waits |
| 2 | Performance | 3 | The tick makes about 270 changes a second to the map at Details, even when no state changes |
| 3 | Theming | 4 | -- (only tokens are used; the band's focus pair is now the true one) |
| 4 | Responsive Design | 3 | Opening the side panel cuts the waiting box at the map's right edge |
| 5 | Implementation Integrity | 4 | -- (the One Lever and Serpent Rules hold in the real waiting run) |
| **Total** | | **17/20** | **Good** |

### Implementation Integrity Verdict
Pass. page.css names no colour and no font family outside `@font-face`, and each rule that sets a colour names its ground. In the real waiting run, orange is only on these: the band, the waiting gate's diamond, the waiting badge with its words, and the run's serpent. Decided gates are outline diamonds. The detector found 3 things, and all 3 are false positives. The "Overused font: Inter" finding (page.css:34 and :41, both `@font-face`) goes against the font that DESIGN.md pins, and the brief wins. The "rgb(0,0,0) on h1" finding is there because the detector could not resolve the `a/` prefix of the stylesheets.

### Executive Summary
- Audit Health Score: 17/20 (Good). The total is the same as the 14:36Z audit, but its P1 is fixed and so is its edge-cue P2.
- Issues: P0 0, P1 0, P2 5, P3 5
- Fixed since the last audit, and seen in the browser: the focus ring on the band's button is on-accent (#0B0D12) on orange, 5.9:1 in dark and light mode. After "Go to the gate", the gate is clear of the cues. With Tab through 40 boxes at Details, each box came into view, and no cue covered one.
- Top issues: the waiting box is cut when the side panel opens (new). The map is 236 px high in a 1280×720 window. Box names are rewritten every second. Stage names put the kind before the visible label. Labels collide at a 24 px default font.
- Method: source read; my own `ygg graph` build of 017592a on port 8767. The server at :8765 did not answer from this machine. It served a copy of run 20261211-020655-265c40, which really waits at version-t001-contract-gate, so nothing was faked this time. Chrome ran through playwright-core with bypassCSP. axe-core 4 (WCAG 2.0–2.2 A/AA plus best practice) ran in dark and light mode, in 3 states: the run, the gate's file open and the legend open. Viewports: 375, 768, 1024, 1280×720 and 1440×900; a 24 px root font; reduced motion. Not tested: real touch, a screen reader, the map mode without a run.

### Detailed Findings by Severity

**[P2] Opening the side panel cuts the waiting box at the map's edge** (new)
- Location: page.js:211-215 (`showPanel`, which calls `fitAgain` but not `bring`); `#gate-read` and `#file-toggle`
- Category: Responsive
- Impact: The run opens with the waiting box centred. When "Read the gate's file" or File opens the panel, the map gets narrower, but its scroll stays where it was. So the box the person must decide on is cut at the right edge. It ran from x 663 to 839 in a 768 px map at 1280 px, from 822 to 865 in an 864 px map at 1440 px, and from 296 to 472 in a 460 px map at 768 px. The two answers sit in the band, and the gate's file opens next to the map, so this happens on the most common route.
- Recommendation: After a panel opens or closes in the run mode, bring the run's place back into view (the same centring as "Go to the gate"), unless the person has moved the map since.
- Suggested command: /impeccable layout

**[P2] The map is at its minimum height in a common desktop window** (still open: critique F1 and F4)
- Location: page.css:72 (body grid rows), page.css:205-213 (`.run-waits`), page.css:306-307 (map minimum `16 * --size-ui`)
- Category: Responsive
- Impact: Measured map heights: 236 px at 1280×720, where the run's top lines and band take 219 px, and 245 px at 1024×768. At Details, an open loop is taller than that, so the map shows part of a frame.
- Recommendation: Give the run's top lines a compact form when the window is short (for example, the band's "Why" and "It decides on" fold into the gate's file), or let the fields and verdict give their room to the map in the run mode.
- Suggested command: /impeccable layout

**[P2] A map box's accessible name is rewritten every second** (still open)
- Location: page.js:1052-1066 (`writeMark`, which writes `aria-label` and `<title>` with no check that they changed), called from `tick` (page.js:2699) through `showMarks`
- Category: Accessibility
- Impact: Measured: 21 `aria-label` writes in 3 s on a run that waits and changes nothing. The waiting box's name holds its counting time ("waiting · 1d 15h"), so a screen reader may say a focused box again and again.
- WCAG: 4.1.2 Name, Role, Value
- Recommendation: Write the name and title only when they differ, and keep the counting time out of the name, as the run tables already do.
- Suggested command: /impeccable harden

**[P2] A stage's name does not start with its visible label** (still open; was in the P3 group)
- Location: page.js:645 (`control(..., what.says)`), where pick.js gives the words
- Category: Accessibility
- Impact: axe reports this as "serious" on 7 nodes in every state. The name is "stage design, closed, holds 3 nodes…", while the box shows "design / stage / done / 7 s". A person who uses speech input and says "click design stage" gets no match. I raise it from P3 because 2.5.3 is Level A.
- WCAG: 2.5.3 Label in Name (A)
- Recommendation: Start each name with what the box shows, in the same order: "design, stage, closed, …".
- Suggested command: /impeccable harden

**[P2] Map labels collide at a larger default font** (still open, and now measured)
- Location: layout.js:114-122 (BOX_W, BOX_H, GATE and CAPTION in px), with the text in rem
- Category: Responsive
- Impact: With a 24 px root font, there are 19 overlapping text pairs at Overview ("design" over "stage") and 43 at Details ("design-gate" over "done · 0 s"). Labels are cut ("spec-complia…", "merge-g…"). The down cue covers the spec-gate label's words. Page zoom does not show this; a larger default font does.
- WCAG: 1.4.4 Resize Text
- Recommendation: Derive the layout's constants from the root font size, or measure the text before the layout runs.
- Suggested command: /impeccable adapt

**[P3] Changing the level in the run mode loses the run's place** (new)
- Location: page.js, the `#level-toggle` handler and `showLevelWord`
- Category: Responsive
- Impact: The run opens at Overview with the waiting foreach in view. After a press on Details, the map shows the pack's start (the design stage), and the gate is among the "23 more" to the right. "Go to the gate" gets it back, so a workaround exists.
- Recommendation: In the run mode, keep the run's place in view when the level changes, as when the run opens.
- Suggested command: /impeccable layout

**[P3] The top bar overflows below about 520 px** (still open)
- Location: page.css:113-121 (`.bar`, nowrap)
- Category: Responsive
- Impact: At 375 px the page scrolls 142 px sideways. The product is desktop only.
- Recommendation: Let the mode group and Motion wrap or fold at narrow widths.
- Suggested command: /impeccable adapt

**[P3] Each tick writes unchanged attributes and forces a layout per mark** (still open)
- Location: page.js:1086-1095 (`showMarks(now, false)` calls `writeMark(..., true)`), page.js:1016-1020 (`setText` writes, then reads `getComputedTextLength`)
- Category: Performance
- Impact: Measured at Details (50 marks): 1,365 changes to the map in 5 s, with no long tasks. You do not see it today, but the cost grows with the size of the map.
- Recommendation: Skip a mark whose state and words did not change. Batch the reads before the writes.
- Suggested command: /impeccable optimize

**[P3] The tasks table is cramped in the 40vw panel** (still open; the source is unchanged, and I did not measure it again)
- Location: page.css:469 (`#file` 40vw), page.css:549-563 (`.run-table button`, nowrap)
- Category: Responsive
- Recommendation: Let the slug wrap, or widen the panel while the run's text shows.
- Suggested command: /impeccable layout

**[P3] ARIA state details** (still open)
- Location: page.html:21 and :89, page.js:213 (`showPanel`), page.js:2374-2376 (`setMotion`)
- Category: Accessibility
- Impact: (a) "Packs and runs" and "File" show and hide a panel, but they use `aria-pressed`, while Legend uses `aria-expanded`. (b) Under prefers-reduced-motion, Motion still says pressed ("on") while nothing moves.
- Recommendation: (a) Use `aria-expanded`. (b) Under reduced motion, say so: give Motion a description such as "Your system asks for less motion".
- Suggested command: /impeccable harden

### Patterns & Systemic Issues
- The run's place is brought into view at only 2 moments: when the run opens and on "Go to the gate". Every other change of the map's room or contents leaves the scroll as it was: a panel that opens, a change of level, a band that grows. Two findings here come from that.
- The map's geometry is in px and its type in rem, so they scale apart.
- The per-second tick treats every mark as changed. The name P2 and the performance P3 come from this one cause.

### Positive Findings
- The last audit's P1 is fixed the right way: the band has its own focus rule, so the contrast test checks the true pair (5.9:1 in both modes).
- Keyboard: a Tab through 40 map boxes brought each one into view with a visible ring, and no cue covered one (2.4.11). The radio group is one stop.
- Touch: a drag with the mouse pans the map, and a touch is left to the browser's own scroll (page.js:1419). Pointer capture, `pointercancel` and a lost capture all end a drag.
- axe-core finds nothing but label-in-name, in dark and light mode, in the 3 states. My own text-contrast scan found no pair under 4.5:1. No target is smaller than 24 px.
- No horizontal scroll from 768 px up. A click on a gate inside a frame picks that gate, not the frame.
- The only 404 in the console (`api/view?pack=@open`) is by design.
- No `innerHTML`, `eval` or `new Function` in any of the 4 scripts: the run's text is written with `textContent`.

## Recommended Actions
1. **[P2] `/impeccable layout`**: Bring the run's place back into view when a panel opens or the level changes. Give the map room in short windows in the run mode. Give the tasks table room.
2. **[P2] `/impeccable harden`**: Write box names only when they change and keep the counting time out of them. Start each name with its visible label. Fix the ARIA details (aria-expanded, Motion under reduced motion).
3. **[P2] `/impeccable adapt`**: Scale the map's geometry with the root font size, and let the bar wrap at narrow widths.
4. **[P3] `/impeccable optimize`**: Compare before the tick writes, and batch the text measurements.
5. **`/impeccable polish`**: Final pass.
