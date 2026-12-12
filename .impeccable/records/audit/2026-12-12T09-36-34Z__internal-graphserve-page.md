---
target: internal/graphserve/page/
p3_count: 4
total_score: 17
max_score: 20
p0_count: 0
p1_count: 1
p2_count: 2
title: "Graph editor"
target_identity: "file:internal/graphserve/page"
timestamp: 2026-12-12T09-36-34Z
slug: internal-graphserve-page
---
### Audit Health Score

| # | Dimension | Score | Key Finding |
|---|-----------|-------|-------------|
| 1 | Accessibility | 3 | The focus ring on the waiting band's button reaches 2.86:1 on --accent in dark mode |
| 2 | Performance | 3 | Each second, the tick rewrites every mark's class, path, aria-label and title, even when nothing changed |
| 3 | Theming | 4 | -- (the token system is enforced by tests; it has one blind spot, see A11y) |
| 4 | Responsive Design | 3 | Map geometry is fixed in px while its text is in rem, so labels collide at a larger default font |
| 5 | Implementation Integrity | 4 | -- |
| **Total** | | **17/20** | **Good** |

### Implementation Integrity Verdict
Pass. page.css names no colour or font family. It pairs every colour with its ground (`--on`), and style_test.go checks each pair's contrast in both modes. The map, the run marks and the legend use one set of classes, so a legend sample is styled by the same rules as the map. Detector: 2 findings, both false positives. "Overused font: Inter" (page.css:34,41) conflicts with the font pinned in DESIGN.md, and the brief wins. "rgb(0,0,0) on h1" appears because the detector could not resolve the `a/` stylesheet prefix and so read the page without its CSS.

### Executive Summary
- Audit Health Score: 17/20 (Good)
- Issues: P0 0, P1 1, P2 2, P3 4
- Not tested: the run is done, so the waiting band did not render. Band findings come from the source and computed ratios. Touch was not synthesized, and no screen reader was run.

### Detailed Findings by Severity

**[P1] The focus ring in the waiting band fails 3:1 in dark mode**
- Location: page.css:91-95 (global `:focus-visible`), page.css:197-209 (`.run-waits`), button `#gate-read`
- Category: Accessibility
- Impact: The ring is drawn 2px outside the button, on --accent. In dark mode, --text #EDEFF3 on #FF4F00 is 2.86:1. Light mode gives 5.9:1. The global rule declares `--on: var(--bg)`, so the contrast test checks the ring against the wrong ground and passes it.
- WCAG: 1.4.11 Non-text Contrast
- Recommendation: Add a band-scoped focus rule that declares `--on: var(--accent)`, so the test sees the real pair. Then use --on-accent for the ring (5.9:1), or draw the ring inside the button.
- Suggested command: /impeccable polish

**[P2] A focused map node's accessible name changes every second while a run runs**
- Location: page.js:996-1005 (`writeMark`), called by `tick` (page.js:2477) through `showMarks(now, false)`
- Category: Accessibility
- Impact: Every second, `aria-label` and `<title>` are rewritten for every node. A running node's time counts up, so its name changes each second, and some screen readers re-announce the name of a focused element when it changes. The run tables already avoid this ("only a text that changed is written").
- WCAG: 4.1.2 Name, Role, Value (unstable names); 2.2.2 Pause, Stop, Hide (by analogy)
- Recommendation: Keep the counting time out of the name, or update the name only when the state word changes. Write `title` and `aria-label` only when they differ.
- Suggested command: /impeccable harden

**[P2] Map labels collide when the browser's default font size is larger**
- Location: layout.js:114-122 (BOX_W 176, BOX_H 48, GATE 28, CAPTION 24), page.js:545-563; text sizes come from rem tokens
- Category: Responsive
- Impact: At a 24px default font, box text runs into box edges, and a gate's id, mark and arrow label overlap ("spec-gate / done · 0 s / deviation from"). Page zoom scales everything evenly, so it does not show the problem. A larger default font does.
- Recommendation: Derive the layout constants from the computed root font size, or measure the text before the layout runs.
- Suggested command: /impeccable adapt

**[P3] The top bar overflows below about 430px**
- Location: page.css:113-124 (`.bar`, nowrap)
- Category: Responsive
- Impact: At 375px, the mode group is cut off and the document scrolls 57px sideways. The product is desktop-only (PRODUCT.md), so the impact is low.
- Recommendation: Let the mode group wrap or collapse at narrow widths.
- Suggested command: /impeccable adapt

**[P3] The per-second tick writes unconditionally, and each answer reflows once per mark**
- Location: page.js:996-1005; page.js:961-975 (`setText` writes, then reads `getComputedTextLength`, inside a loop)
- Category: Performance
- Impact: Every refresh of a running run (every 3s) forces one layout per mark, and each tick rewrites attributes that did not change. Not measured; probably invisible on small maps.
- Recommendation: Compare before writing. Batch the measurements, as page.js:1258 already does ("all read, then written").
- Suggested command: /impeccable optimize

**[P3] The tasks table is cramped in the 40vw panel**
- Location: page.css:453-457 (`#file` 40vw), page.css:537-551 (slug button nowrap)
- Category: Responsive
- Impact: At 1440px, a task title wraps to 6 lines. At a larger default font, titles break mid-word ("fou/nd/atio/n").
- Recommendation: Wrap the slug cell or let the panel widen, and drop `overflow-wrap: anywhere` from the Title column.
- Suggested command: /impeccable layout

**[P3] "Packs and runs" uses aria-pressed for a panel it shows and hides**
- Location: page.html:21, page.js:210
- Category: Accessibility
- Impact: The control discloses a panel, but a screen reader announces it as a toggle. The Legend button uses `aria-expanded` for the same kind of control, so the two are inconsistent.
- Recommendation: Use aria-expanded on #packs-toggle and #file-toggle.
- Suggested command: /impeccable harden

### Patterns & Systemic Issues
- The `--on` contract is only as true as each rule's declaration. A shared rule like the global `:focus-visible` cannot know every ground it lands on, so add a scoped override wherever a ring or border lands on a non-bg ground.
- The map's geometry is in px while its type is in rem. The two scale independently.

### Positive Findings
- A token-only stylesheet with a machine-checked WCAG pair for every colour, in both modes, and no opacity, filter or shadow.
- Status is never carried by colour alone: a sign, a word and a colour together.
- Every map box is a named role="button" with Enter and Space. Focused boxes scroll into view. Escape clears the pick and closes the legend without trapping focus.
- Live regions are deliberate: the verdict, the realm and run notices, and the state change in #run-said. The run tables write only changed cells.
- Scrollable regions are focusable (file lines, legend, tables, fields). Drag handles pointercancel and lostpointercapture, and touch is left to native scroll.
- Self-hosted woff2 fonts with font-display: swap, no images except two SVG marks, and polling paced to the run's state (3s or 15s).

## Recommended Actions
1. **[P1] `/impeccable polish`**: Give the waiting band its own focus rule with `--on: var(--accent)` and a ring that reaches 3:1.
2. **[P2] `/impeccable harden`**: Keep the name of a map node stable while its time counts, and use aria-expanded on the two panel toggles.
3. **[P2] `/impeccable adapt`**: Scale the map's geometry with the root font size, and stop the bar overflowing at narrow widths.
4. **[P3] `/impeccable optimize`**: Diff the tick's writes and batch the mark measurements.
5. **[P3] `/impeccable layout`**: Give the tasks table room in the side panel.
6. **`/impeccable polish`**: Final pass.
