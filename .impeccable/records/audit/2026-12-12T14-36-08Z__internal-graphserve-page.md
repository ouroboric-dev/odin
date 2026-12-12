---
target: internal/graphserve/page/
p3_count: 4
total_score: 17
max_score: 20
p0_count: 0
p1_count: 1
p2_count: 3
title: "Graph editor"
target_identity: "file:internal/graphserve/page"
timestamp: 2026-12-12T14-36-08Z
slug: internal-graphserve-page
---
### Audit Health Score

| # | Dimension | Score | Key Finding |
|---|-----------|-------|-------------|
| 1 | Accessibility | 3 | The focus ring on the waiting band's button is 2.86:1 on orange in dark mode (seen rendered) |
| 2 | Performance | 3 | Each second the tick rewrites every mark and measures its text, even on a run that is done |
| 3 | Theming | 4 | -- (token-only, machine-checked pairs; one wrong `--on` pairing, see A11y) |
| 4 | Responsive Design | 3 | The edge cue sits on top of map boxes; labels crowd at a larger default font |
| 5 | Implementation Integrity | 4 | -- (the Serpent Rule is built as written) |
| **Total** | | **17/20** | **Good** |

### Implementation Integrity Verdict
Pass. The served files are byte-identical to this worktree. page.css names no colour or font family, and every colour rule names its ground. The serpent does what DESIGN.md says. It turns once (700 ms) only when a running run writes a new ledger line, never on a timer. It stays still under prefers-reduced-motion and with Motion off, and turning Motion off cancels a turn that is under way. The browser confirmed all of this. The detector found 3 things, all false positives: "Overused font: Inter" (page.css:34, :41) goes against the font DESIGN.md pins, and the brief wins. "rgb(0,0,0) on h1" appears because the detector could not resolve the `a/` stylesheet prefix.

### Executive Summary
- Audit Health Score: 17/20 (Good), the same as the 09:36Z audit. None of its 7 findings has been fixed yet, and this pass found 3 new ones.
- Issues: P0 0, P1 1, P2 3, P3 4
- Top issues: the band's focus ring (P1); each map box's accessible name is rewritten every second (P2); the edge cue covers boxes (P2, new); labels collide at a larger default font (P2)
- Method: source read; Chrome via playwright-core with bypassCSP; axe-core 4 (WCAG 2.0–2.2 A/AA plus best practice) in dark, light, waiting and panels-open states. The waiting and running states were faked by rewriting `api/run` inside the browser only, since the real run is done; the run on disk was not touched. Not tested: real touch, a screen reader, the large tasks map at Details with the file panel open.

### Detailed Findings by Severity

**[P1] The focus ring in the waiting band fails 3:1 in dark mode** (still open)
- Location: page.css:91-95 (global `:focus-visible`), page.css:205-217 (`.run-waits`), `#gate-read`
- Category: Accessibility
- Impact: Seen rendered this time: the ring is --text (#EDEFF3) 2px outside the button, on --accent, which is 2.86:1. Light mode is 5.9:1. The global rule declares `--on: var(--bg)`, so style_test.go checks the wrong pair and passes it.
- WCAG: 1.4.11 Non-text Contrast; 2.4.7 Focus Visible
- Recommendation: Add a band rule, `.run-waits :focus-visible { outline-color: var(--on-accent); --on: var(--accent); }` (5.9:1 in both modes), or put the ring inside the button.
- Suggested command: /impeccable polish

**[P2] A map box's accessible name is rewritten every second** (still open)
- Location: page.js:1052-1066 (`writeMark`), from `tick` (page.js:2646) through `showMarks`
- Category: Accessibility
- Impact: Measured: 7 `aria-label` writes a second on a run that is done, where nothing changes, and 10 a second on the faked running run. A running box's name holds its counting time, so a screen reader may say a focused box again and again.
- WCAG: 4.1.2 Name, Role, Value
- Recommendation: Write `aria-label` and `<title>` only when they differ, and keep the counting time out of the name, as the run tables already do.
- Suggested command: /impeccable harden

**[P2] The edge cue covers boxes of the map** (new)
- Location: page.css:315-327 (`.edge`, centred on its edge), page.js `showEdges`
- Category: Responsive
- Impact: At Details, 1440×900, "23 more →" sits on the ui-recipes box and the frame next to it. The cue is opaque (--bg), so it hides part of a box. Because it is fixed to the middle of the edge, it lands wherever the map's row happens to be. A box focused near that edge could be hidden under it too (WCAG 2.2 2.4.11 Focus Not Obscured). Not verified.
- Recommendation: Put the cues in a gutter the map does not draw in (for example, pad #map on the sides where a cue shows). Or, when focus lands on a box under a cue, scroll that box clear of the cue.
- Suggested command: /impeccable layout

**[P2] Map labels collide at a larger default font** (still open)
- Location: layout.js:114-122 (BOX_W, BOX_H, GATE, CAPTION in px), with text sizes in rem
- Category: Responsive
- Impact: At a 24px default font, box text fills the box edge to edge, and "foreach over tasks" is cut to "foreach over ta…". Page zoom does not show this; a larger default font does.
- WCAG: 1.4.4 Resize Text (at its edge)
- Recommendation: Derive the layout's constants from the root font size, or measure the text before the layout runs.
- Suggested command: /impeccable adapt

**[P3] The top bar overflows below about 520px** (still open, and worse)
- Location: page.css:113-124 (`.bar`, nowrap)
- Category: Responsive
- Impact: At 375px the page scrolls 142px sideways (57px at the last audit; the Motion button added room). The product is desktop-only, so the impact is small.
- Recommendation: Let the mode group and Motion wrap or collapse at narrow widths.
- Suggested command: /impeccable adapt

**[P3] Each tick writes unchanged attributes and forces a layout per mark** (still open)
- Location: page.js:1086-1094 (`showMarks(now, false)` still calls `writeMark(..., true)`), page.js:1007-1011 (`setText` writes, then reads `getComputedTextLength`)
- Category: Performance
- Impact: Measured at Details (39 marks): 2.5 ms a tick, and 11.5 ms at 4× CPU throttle, with no long tasks. That is about 59 attribute writes a second on a run that is done. Invisible today; it grows with the size of the map.
- Recommendation: Skip a mark whose state and text did not change. Batch the reads before the writes.
- Suggested command: /impeccable optimize

**[P3] The tasks table is cramped in the 40vw panel** (still open)
- Location: page.css:461-471 (`#file` 40vw), page.css:545-559 (slug button nowrap)
- Category: Responsive
- Impact: At 1440px, a task title wraps to 6 lines next to a 190px slug.
- Recommendation: Let the slug wrap, or widen the panel while the run's text shows.
- Suggested command: /impeccable layout

**[P3] ARIA state details**
- Location: page.html:21, :89; page.js:2297, :2329; stage `aria-label`s (`markSlot`)
- Category: Accessibility
- Impact: (a) "Packs and runs" and "File" show and hide a panel, but use `aria-pressed`; Legend uses `aria-expanded` (still open). (b) New: under prefers-reduced-motion, Motion still says pressed ("on") while nothing moves, so the button contradicts what the page does. (c) New, from axe (2.5.3 Label in Name, 7 nodes): a stage's name starts "stage design, …", while its visible label is "design". The visible label should come first in the name.
- Recommendation: (a) aria-expanded. (b) Under reduced motion, say so: disable Motion and give it a description such as "Your system asks for less motion". (c) Start each box's name with its id, then its kind.
- Suggested command: /impeccable harden

### Patterns & Systemic Issues
- The `--on` contract is only as true as each declaration. A shared rule (the global `:focus-visible`) cannot know every ground it lands on. Wherever a ring or border lands on a ground other than --bg, it needs a scoped rule.
- The map's geometry is in px and its type in rem, so the two scale apart (labels at a larger font, and the edge cue placed without regard to the map's content).
- The per-second tick treats every mark as changed. Both the a11y P2 and the perf P3 come from this one cause.

### Positive Findings
- The serpent is motion done right: it is tied to a real event, turns once, reaches no motion at all under reduced motion or Motion off, cancels at once, and its shape, colour and state word each say the state without it.
- Orange means one thing: in the faked waiting state, only the band, the waiting badge and its words are orange. Decided gates are outline diamonds (F11).
- The band's text is --on-accent (#0B0D12) on orange, 5.9:1 in both modes. The commands sit on --bg chips and are selected whole with one click.
- axe-core finds nothing beyond label-in-name in four states, dark and light.
- The tab order is logical and has no trap. A map box gets its ring on the box's shape, and the radio group is one stop.
- No horizontal scroll at 768px and up. The run tables write only cells that changed.
- The console's one 404 (`api/view?pack=@open`) is by design: it is how the page learns that the command named no pack folder.

## Recommended Actions
1. **[P1] `/impeccable polish`**: Give the band a focus rule of its own (`--on: var(--accent)`, ring in --on-accent).
2. **[P2] `/impeccable harden`**: Write box names only when they change and keep the counting time out of them; also the ARIA details (aria-expanded, Motion under reduced motion, id first in names).
3. **[P2] `/impeccable layout`**: Keep the edge cues off the map's boxes, and give the tasks table room.
4. **[P2] `/impeccable adapt`**: Scale the map's geometry with the root font size, and let the bar wrap at narrow widths.
5. **[P3] `/impeccable optimize`**: Diff the tick's writes and batch the text measurements.
6. **`/impeccable polish`**: Final pass.
