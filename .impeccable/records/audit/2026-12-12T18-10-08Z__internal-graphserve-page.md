---
target: internal/graphserve/page/
p3_count: 4
total_score: 15
max_score: 20
p0_count: 0
p1_count: 2
p2_count: 5
title: "Graph editor"
target_identity: "file:internal/graphserve/page"
timestamp: 2026-12-12T18-10-08Z
slug: internal-graphserve-page
---
### Audit Health Score

| # | Dimension | Score | Key Finding |
|---|-----------|-------|-------------|
| 1 | Accessibility | 3 | The focus ring on the band's button is 2.86:1 on orange in dark mode |
| 2 | Performance | 3 | Each second the tick rewrites every mark: 273 changes to the map a second at Details, and none of them changes a value |
| 3 | Theming | 3 | The band's button pairs the dark-mode ring with the wrong ground, so the token contrast test passes a 2.86:1 pair |
| 4 | Responsive Design | 2 | Reading the gate's file takes the waiting box off the map at 1024 and 768 px |
| 5 | Implementation Integrity | 4 | -- (the One Lever Rule holds in the real waiting run; the detector found only the pinned font) |
| **Total** | | **15/20** | **Good** |

### Implementation Integrity Verdict
Pass. page.css names no colour and no font family outside `@font-face`, and there is no inline style, `innerHTML`, `eval` or `new Function` in the four scripts. The page sends only GET requests. In the real waiting run, orange appears only in these places: the band, the waiting badge and its words, and the run's serpent. Decided gates are outline diamonds at Details, in both modes. The detector, run on the served source, found 2 things, and both are false positives. Both are "Overused font: Inter" (page.css:34 and :41, the `@font-face` rules), and DESIGN.md pins that font.

What was served: the process on :34538 is `ygg-cc3edd7`. Its tokens.css, page.css, page.html and all four scripts are byte-identical to cc3edd7. That is one commit behind this branch's HEAD (017592a), which changes page.css, page.js, pick.js and watch.js. So this report measures cc3edd7, not the code checked out here. It also measures different code from the 17:44Z audit record, which measured 017592a.

### Executive Summary
- Audit Health Score: **15/20** (Good)
- Issues: P0 0, P1 2, P2 5, P3 4
- Top issues:
  1. The band's focus ring fails 3:1 in dark mode (P1).
  2. The stage and foreach boxes have names that do not start with their visible label: axe rates this serious on 6 or 7 boxes in every state (P1).
  3. "Read the gate's file" takes the waiting box out of view (P2).
  4. The map is 260 px high in a 1280×720 window (P2).
  5. The edge cues cover map boxes (P2).
- Already fixed in HEAD but not served (017592a): the band's focus ring, cues that cover boxes, and the band's empty "It decides on" line.
- Method: I read the source as served (fetched from :34538 and diffed against cc3edd7). I scanned it with the detector, because the CSP blocks detect.js. I drove the page at the given address, with the given run, using Chrome through playwright-core. Each check used a fresh browser profile, so the page started with its defaults: legend closed, Fit off, Motion on. For axe I used `bypassCSP`; it changes nothing the page draws. I switched no runs, approved nothing, and served nothing else. axe-core 4.14 (WCAG 2.0–2.2 A/AA plus best practice) ran in dark and light mode in 3 states: as opened, with the gate's file open, and with the legend open. Other checks: a text-contrast scan in each mode, viewports of 375, 768, 1024, 1280, 1440 and 1920 px, a 24 px default font (CDP `Page.setFontSizes`), and reduced motion.
- Not tested: real touch, a screen reader, the map mode without a run, the Packs and runs panel.

### Detailed Findings by Severity

**[P1] The focus ring on the band's button fails 3:1 in dark mode**
- Location: page.css:91-95 (global `:focus-visible`, `--on: var(--bg)`), page.css:205-216 (`.run-waits`, `#run-top .waits-head button`), `#gate-read`
- Category: Accessibility (also Theming)
- Impact: I reached `#gate-read` with Tab, in the browser. It drew a 2 px ring of #EDEFF3, 2 px outside the button, so the ring touches only the orange band: 2.86:1. Light mode is 5.9:1. People who use the keyboard can barely see where focus is, on the one control in the band. The global rule names `--bg` as the ring's ground, so style_test.go checks the wrong pair and passes it.
- WCAG: 1.4.11 Non-text Contrast (AA)
- Recommendation: Give the band its own focus rule in `--on-accent`, naming `--accent` as its ground. 017592a does this (page.css:216 there). Serving a build of HEAD would close this finding.
- Suggested command: /impeccable harden

**[P1] Stage and foreach boxes have names that don't start with their visible label**
- Location: page.js:619-628 (`control`), page.js:644-645 (`drawNode`, `what.says` from pick.js)
- Category: Accessibility
- Impact: axe rates this "serious" on 6 boxes as the run opens and on 7 with the legend open, in both modes. A box shows "design / stage / done / 7 s", and its name is "stage design, closed, holds 3 nodes: 1 gate, done · 7 s". The tasks foreach shows "tasks / foreach over tasks" and is named "foreach tasks over tasks, …". If someone using speech input says "click design stage", nothing matches. Plain boxes are fine: "grade grade, to do". I rate this P1 because 2.5.3 is Level A; the earlier records had P2. The real reach is narrow: one operator, using speech input.
- WCAG: 2.5.3 Label in Name (A)
- Recommendation: Start each name with what the box shows, in the same order: "design, stage, closed, holds 3 nodes…".
- Suggested command: /impeccable harden

**[P2] Reading the gate's file takes the waiting box off the map**
- Location: page.js:211-215 (`showPanel` calls `fitAgain` but does not bring the run's place back into view); `#gate-read`, `#file-toggle`
- Category: Responsive
- Impact: The band's own button opens the panel, so this is the main route to a decision. The 40vw panel narrows the map, but the map's scroll stays where it was. Measured, waiting box x 844–1016 or 588–760:
  - 1024×768: the map is 614 px wide, and the box is entirely out of view.
  - 768×1024: the map is 461 px wide, and the box is entirely out of view.
  - 1280×720: the box runs from 684 to 856 in a 768 px map, and the "3 more →" cue (681–760) sits over most of the part that shows.
  - 1440×900: the box is cut at the right edge.

  The person reads the gate's file while the box it belongs to is gone from the map.
- Recommendation: When a panel opens or closes in the run mode, bring the run's place back into view, unless the person has moved the map since.
- Suggested command: /impeccable layout

**[P2] The map is short in the run mode**
- Location: page.css:72 (body rows), page.css:205-213 (`.run-waits`), page.css:303-304 (map minimum `16 * --size-ui`)
- Category: Responsive
- Impact: Measured map heights:

  | Window | Map height | Run's top lines |
  |---|---|---|
  | 1280×720 | 260 px | 194 px (the band is 125 px of it) |
  | 1024×768 | 269 px | 233 px |
  | 375×812 | 224 px (the minimum) | 536 px |

  At Details, the tasks foreach is 320 px high, taller than the map at 1280×720, so the map can show only part of it.
- Recommendation: In short windows, give the run's top lines a compact form, or let the fields and the verdict give their room to the map in the run mode.
- Suggested command: /impeccable layout

**[P2] The edge cues cover map boxes and don't count them**
- Location: page.css:315-327 (`.edge`), page.js:1606-1626 (`showEdges`), page.js:1753 (`bring`)
- Category: Responsive
- Impact: Seen in screenshots:
  - At Details in light mode, "32 more ↓" sits over the `spec` agent box.
  - At 1024 px with the file open, "4 more →" sits over the `ui` stage box.
  - At 375 px, the right cue covers the waiting box itself.

  The person sees neither the covered part of the box nor any count of it. 017592a counts what a cue covers and makes `bring` stop clear of the cues; cc3edd7 does neither.
- Recommendation: Serve a build of HEAD, then measure again.
- Suggested command: /impeccable layout

**[P2] Map labels collide at a larger default font**
- Location: layout.js:114-122 (BOX_W 176, BOX_H 48, GATE 28, CAPTION 24, all in px), with the map's text in rem (page.css:677-696)
- Category: Responsive
- Impact: Measured with a 24 px default font at 1440×900:
  - Overview: 19 overlapping pairs of text ("design / stage", "stage / done").
  - Details: 43 pairs ("design-gate / done · 0 s"), and 3 labels are cut ("spec-complia…", "merge-g…", "ui-designfanou…").
  - At 16 px, there are no overlaps.

  Page zoom does not show this; only a larger default font does.
- WCAG: 1.4.4 Resize Text
- Recommendation: Derive the layout's sizes from the root font size, or measure the text before the layout runs.
- Suggested command: /impeccable adapt

**[P2] Changing the level loses the run's place**
- Location: page.js:1890-1916 (`showLevel`, `showLevelWord`) and the `#level-toggle` handler
- Category: Responsive
- Impact: At Overview the waiting foreach is in view. After a press on Details, the map shows the pack's start: the waiting gate is at x 4072 in a 1280 px map, among the "24 more →". "Go to the gate" works around it: in my measurement it brought the gate into view, wholly and clear of the cues.
- Recommendation: In the run mode, keep the run's place in view when the level changes.
- Suggested command: /impeccable layout

**[P3] Each tick writes unchanged names and attributes, and measures text after each write**
- Location: page.js:1052-1066 (`writeMark` sets `aria-label` and `<title>` without comparing), page.js:1086-1097 (`showMarks`), page.js:1016-1020 (`setText` writes, then reads `getComputedTextLength`), page.js:2646 (`tick`)
- Category: Performance (also Accessibility)
- Impact: Measured over 5 s, with nothing touched:
  - Overview: 305 changes to the map, 35 of them `aria-label` writes, and none of those 35 changed a name.
  - Details: 1,365 changes, 195 of them `aria-label` writes.
  - No long tasks.

  You don't see it now, but the cost grows with the map. A box's name carries its counting time ("waiting · 1d 16h"). On a running run, that time changes every second, so the name of a focused box would change every second. I did not test how a screen reader handles that.
- Recommendation: Write a mark only when its state or its words change. Do all the text measurements before the writes, not after each one. Leave the counting time out of the name, as the run tables already do.
- Suggested command: /impeccable optimize

**[P3] The band doesn't say what this gate decides on**
- Location: page.js `showWaits` (`gate.decides` from watch.js `gate()`)
- Category: Implementation Integrity
- Impact: This gate's file has an empty "## What happened", so the band's third line is not shown. The file does state a verdict ("## Contract evidence … Verdict: escalate"), but you see it only after "Read the gate's file", and that action hides the box (see the P2 above). The "Why:" line still gives the reason. 017592a reads the file's own sections (`YggWatch.decision`).
- Recommendation: Serve a build of HEAD, then check the band on this run again.
- Suggested command: /impeccable clarify

**[P3] ARIA state details**
- Location: page.html:21, :31, :49, :89; page.js:211-215 (`showPanel`), page.js:2327-2331 (`setMotion`)
- Category: Accessibility
- Impact: These buttons don't announce their state correctly:
  - "Packs and runs" and "File" show and hide a panel, but they use `aria-pressed`, while Legend uses `aria-expanded`.
  - `#gate-read` opens the panel but has no expanded state at all.
  - Under reduced motion, Motion still says pressed (`aria-pressed="true"`, no description) while nothing moves. I counted 0 animations.
- Recommendation:
  - Use `aria-expanded` on the panel toggles and on `#gate-read`.
  - Under reduced motion, give Motion a description that says so.
- Suggested command: /impeccable harden

**[P3] The top bar overflows below about 520 px**
- Location: page.css:113-121 (`.bar`, `white-space: nowrap`)
- Category: Responsive
- Impact: At 375 px the page scrolls 142 px sideways. The product is desktop only, so this is low.
- Recommendation: Let the mode group and Motion wrap or fold at narrow widths.
- Suggested command: /impeccable adapt

### Patterns & Systemic Issues
- **The run's place is brought into view only when the run opens.** A panel that opens, a change of level and a band that grows all leave the map's scroll where it was. Two P2s come from this one cause.
- **The map's geometry is in px and its type is in rem,** so they scale apart when the default font grows.
- **The per-second tick treats every mark as changed.** Both the performance P3 and the risk to the accessible names come from it.
- **The `--on` check can't see an inherited outline on a different ground.** A child of a coloured band inherits the global focus rule, which names `--bg`. The P1 got past the token contrast test this way, and any future coloured band would too.

### Positive Findings
- Contrast: my scan of the page's text, in both modes and all three states, found no pair under 4.5:1. axe finds nothing but label-in-name.
- Targets: no visible control is smaller than 24 px, on the map or off it.
- Keyboard: the Tab order is logical. It goes from Packs and runs, to the mode (one stop for the radio group), Motion, Leave the run and the band's button. Then come Legend, the zoom controls, Fit, Details, Go to the gate and File, then the map's boxes.
- The One Lever Rule and the Serpent Rule hold. Under reduced motion there are 0 animations.
- Security and network: the CSP is strict (`default-src 'none'`), and the page sends only GET requests. The run poll is 12.8 KB.
- Layout: no horizontal scroll at 768 px or wider.
- The console's only error is the 404 for `api/view?pack=@open`. The earlier audits call it by design; I did not check again.

## Recommended Actions
1. **[P1] `/impeccable harden`**: Fix the band's focus ring, or serve the 017592a build that already has the fix. Start each box's name with its visible label. Use `aria-expanded` for the panel toggles and the band's button. Make Motion say when reduced motion is on.
2. **[P2] `/impeccable layout`**: Bring the run's place back into view when a panel opens or the level changes. Give the map room in short windows. Keep cues off boxes (017592a does).
3. **[P2] `/impeccable adapt`**: Scale the map's geometry with the root font, and let the bar wrap at narrow widths.
4. **[P3] `/impeccable optimize`**: Compare before the tick writes, and do the text measurements before the writes.
5. **[P3] `/impeccable clarify`**: Check the band's "It decides on" line on this run once HEAD is served.
6. **`/impeccable polish`**: Final pass.
