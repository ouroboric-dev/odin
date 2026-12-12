---
target: critique the graph editor page, internal/graphserve/page/page.html
p3_count: 9
url: 
pr: 
title: "Graph editor"
total_score: 24
max_score: 40
na_heuristics: 
p0_count: 0
p1_count: 6
p2_count: 17
heuristics: [{"n":1,"score":2},{"n":2,"score":3},{"n":3,"score":3},{"n":4,"score":2},{"n":5,"score":3},{"n":6,"score":2},{"n":7,"score":1},{"n":8,"score":2},{"n":9,"score":3},{"n":10,"score":3}]
target_identity: "file:internal/graphserve/page/page.html"
target_fingerprint: "sha256:6e6a64afba075258700f1b4523762777084ede25b4410a0da1a0fac42fcf4f9a"
target_path: internal/graphserve/page/page.html
timestamp: 2026-12-11T22-09-03Z
slug: internal-graphserve-page-page-html
---
Method: dual-agent (A: design-review agent · B: detector-and-browser agent)

# Critique: the graph editor (`internal/graphserve/page/page.html`)

Mode: **Operate**. Views: the run view at the given URL, the packs list, an open pack, a waiting gate (mocked) and a refused pack (fixture), in light and dark, at 1440, 1280, 1024 and 390 px wide.

## Design Health Score

| # | Heuristic | Score | Key issue |
|---|---|---|---|
| 1 | Visibility of System Status | 2 | A waiting gate is 12 px muted text. The tab title never changes, the run state has no live region, and the map is cut off. F1, F3, F4, F5, F6 → 3 |
| 2 | Match System / Real World | 3 | The contract terms are right, but some phrases are engine-speak. F17, F22 → 4 |
| 3 | User Control and Freedom | 3 | Back leaves the page. A pack or a picked node is not kept in the URL. F19 → 4 |
| 4 | Consistency and Standards | 2 | Fit is a toggle but the level button is labelled with its action. Agent and reviewer have the same legend sample. Times are written "7 s" in one place and "3m" in another. F8, F10, F21, F24 → 3 |
| 5 | Error Prevention | 3 | "Accepted" doesn't say what was checked. F29 → 4 |
| 6 | Recognition Rather Than Recall | 2 | Nothing shows that the map overflows. Picking a task shows nothing on the map. A refusal is not located in the file. F5, F13, F14 → 3 |
| 7 | Flexibility and Efficiency | 1 | No keyboard shortcuts, 40 Tab stops in the map, no deep links. F18, F19 → 2 |
| 8 | Aesthetic and Minimalist Design | 2 | Mostly empty canvas, filler rows that never go away, the wrong things look most important. F7, F9, F15, F16 → 3 |
| 9 | Error Recovery | 3 | A refusal doesn't point to a line or suggest a fix. F14 → 4 |
| 10 | Help and Documentation | 3 | The legend is 21 flat entries, and nothing hints at drag, wheel or Enter. F11, F18 → 4 |
| **Total** | | **24/40** | **Acceptable** |

## Design Specificity Verdict

- **Design review:** the content is made for this product (stages drawn from gates, the dash-dot outline of an open stage, closed frames that say what they hold, the gate diamond as the only orange, a two-part verdict that states its scope). The frame around it is generic: outlined top-bar buttons, a full-width help row, plain tables, a side panel 40% of the window wide. Restraint is there; precision is not.
- **Detector scan:**
  - Source folder: 2 `overused-font` (page.css:34 and :41, the `@font-face` rules for Inter).
  - `page.html` alone: 0 findings (a copy scanned with the `a/` paths in place was also clean).
  - URL scans at 1280: `line-length` on `p.aside` (run view); `body-text-viewport-edge` on `#realm-help`, `overused-font` and `flat-type-hierarchy` (packs view).
  - URL scans at 390: the two font findings only. The run view had no findings, but the browser showed real overflow there.
- **Visual overlays:** none. The page's CSP (server.go:184) blocked `detect.js`. The browser check measured contrast and layout instead.

## Overall Impression

The page tells the truth carefully, but it doesn't show what matters most first. The parts that come from the contract (the verdict, the fields panel, the orange gate) are excellent. It doesn't serve the operator who comes back to a run that has waited 12 hours for them: a 12 px caption, an unchanged tab title, and no command to answer the gate. Biggest opportunity: make run mode open on "what waits for you and how to answer it", with the map second.

## What's Working

1. **Orange is used with discipline.** The gate diamond is the only orange on the map, and no state relies on colour alone. Every piece of rendered text is 4.5:1 or better in both modes.
2. **The fields panel is made for this product.** Each key has a sentence on what it does, a role shows the agent and model it resolves to, the prompt opens beside the map, and the picked node's lines are marked in the graph file.
3. **The verdict is honest about its scope.** The realm preview changes the scope of the machine part. Closed boxes say what they hold, and stage boxes in a run show their state and time.

## Priority Issues

- **[F1 · P1] A gate that waits for a person is the quietest thing on the page.**
  - Why it matters: `#run-why` is a 12 px muted caption, the state is third in the run line, and orange shows only on a small badge on the map.
  - Fix: an orange waiting banner with Midnight text at the top of `#run-top`, and the state first in the run line.
  - Suggested command: /impeccable layout
- **[F2 · P1] The page never says how to answer a gate.**
  - Fix: a block of copyable `ygg approve` and `ygg reject` commands with the run id filled in.
  - Suggested command: /impeccable clarify
- **[F3 · P1] The tab title never shows how the run is going.**
  - Fix: put the state first in `document.title`.
  - Suggested command: /impeccable harden
- **[F4 · P1] A change of run state is silent for screen readers (binding requirement).**
  - Fix: a visually hidden `role="status"` that announces changes of state only.
  - Suggested command: /impeccable audit
- **[F5 · P1] The map opens cut off, with no sign of what lies beyond the edge.**
  - Fix: fit on first open with a minimum scale, add an overflow cue, and scroll to the current node.
  - Suggested command: /impeccable layout

## Persona Red Flags

- **Alex:** the pack opens cut off, Fit drops to 24%, there is no find-by-name, the run state is buried, the tasks table repeats the slug prefix, and Back leaves the page (F5, F7, F12, F18, F19, F20).
- **Sam:** 40 Tab stops through the map with no skip link, no announcement of a change of run state, and agent and reviewer look the same (F18, F4, F10).
- **The background operator:** the title doesn't change, the runs list has no waiting badge, the waiting line is the quietest text, the gate may be off the map, there is no answer command, and there is no end-of-run summary (F3, F25, F1, F6, F2, F29).
- **The operator checking a pack before a run:** "accepted" lists no checks, a refusal isn't located in the file, and the realm help puts YAML into prose (F29, F14, F17).

## Minor Observations

- Pressed toggles are solid fills (F9).
- Task titles break mid-word, and some columns are always empty (F12).
- Picking a node squeezes the map (F15).
- Rows that never go away (F16).
- A 404 for `@open` on every load (F26).
- Overflow at 390 px (F30).
- The aside runs to about 129 characters a line (F31).
- Light-mode warn on surface is 4.46:1 and must stay off surface.
- False positives: `overused-font` (the identity requires Inter) and `flat-type-hierarchy` (the small type scale is deliberate).

## Questions to Consider

1. Should run mode open on "what waits for you, and the command to answer it", with the map second?
2. Would a vertical spine, one stage per row, beat the horizontal pipeline?
3. Could copyable commands bridge the gap until editing ships?
4. How much of Principle 4 can the tab title and the runs list carry before notifications ship?
5. Should the verdict area in a run show "what changed since you last looked"?

## All Findings

| ID | P | H | Where | What | Fix |
|---|---|---|---|---|---|
| F1 | P1 | 1 | `#run-why`, `#run-line`, `#gate-where` | A waiting gate is a 12 px muted caption, the state is third, and the side-panel heading has no accent | An orange waiting banner at the top of `#run-top`, and the state first |
| F2 | P1 | 1,6 | `#waiting`, `showGate` page.js:2283 | No `ygg approve` or `ygg reject` command | A block of copyable commands with the run id filled in |
| F3 | P1 | 1 | `<title>` page.html:6 | `document.title` is never set | Put the state first in the title |
| F4 | P1 | 1, a11y | `#run-top` page.html:33 | Run state changes have no live region | A visually hidden `role="status"` that announces changes of state |
| F5 | P1 | 1,6 | Fit off by default, page.js:1315; `scrollbar-width: none` page.css:232 | The map opens cut off with no overflow cue | Fit on first open with a minimum scale, and an edge fade or "N more" chip |
| F6 | P1 | 1 | `showRun` / `showMarks` | The waiting or current node can be off screen | Scroll to the current node, and a "Go to current" control |
| F7 | P2 | 8 | layout.js overview | A thin strip in an empty canvas, and Fit in Details gives 17–24% | Rows of stages, or wrapping; a minimum fit scale of about 50% |
| F8 | P2 | 4 | `#zoom-fit`, `#level-toggle` | Fit shows its state but the level button is labelled with its action | A segmented Overview / Details control |
| F9 | P2 | 8 | page.css pressed rule | Pressed toggles are solid fills that outrank the content | A surface fill with an inset edge |
| F10 | P2 | 4,6 | legend samples | Agent and reviewer samples are identical, and loop looks like step | Merge them, or give the reviewer a distinct tag; draw the loop's caption tab |
| F11 | P2 | 8,10 | `#legend` | 21 flat entries, and run states show outside a run | Group the entries; show run states only in run mode |
| F12 | P2 | 8 | `.run-table td` page.css:427 | Titles break mid-word, slug prefixes repeat, and some columns are always empty | Short ids, word breaks, nowrap for numbers, and hide empty columns |
| F13 | P2 | 6 | `pickTask` page.js:988 | Picking a task shows nothing on the map | Open or scroll to the foreach, and show the picked task |
| F14 | P2 | 9,6 | `.refusal` | A refusal doesn't point to its line in the file | Make the node id a button that marks and scrolls to its lines |
| F15 | P2 | 8 | `#fields` max-height 40vh, page.css:242 | Picking a node halves the map | Show the fields in the side panel or in a drawer |
| F16 | P2 | 8 | "Nothing is picked." page.js:1490; `PROJECT_MAY_REFUSE` page.js:426 | Rows that never go away | Hide them until needed; put the caveat behind a toggle |
| F17 | P2 | 2 | `.realm-help` pick.js:574 | YAML in prose on a full-width row that shows even when it doesn't apply | Show the picker only when it applies, set the key as code, and use a tooltip |
| F18 | P2 | 7, a11y | page.js:580, 2393 | No shortcuts, 40 Tab stops, no skip link | Keyboard shortcuts, one Tab stop for the map with arrow keys, a skip link, and find-by-name |
| F19 | P2 | 3,7 | `openPack`, `quitRun` `replaceState` | The pack and node aren't in the URL, and Back leaves the page | `#pack=&node=` in the URL with `pushState` |
| F20 | P2 | 1,8 | `showTop` page.js:2131 | The run line is a 7-part sentence | A structured strip with a state chip first |
| F21 | P3 | 4 | watch.js:173–178 | "7 s" and "3m" | One duration format |
| F22 | P3 | 2 | watch.js, page.js strings | Engine-speak phrases | Plain status phrases (the voice isn't binding) |
| F23 | P3 | 2 | `h1.title` | "Graph editor" names a page that only reads | The pack name, or a read-only tag |
| F24 | P3 | 4 | `.texts` page.html:86–89 | "Graph file" vs "The run", and the path is shown twice | "Graph file / Prompt / Run", with the path once |
| F25 | P3 | 4,6 | `#pack-list`, `#run-list` | Hover and the selection look alike; runs have no age and no waiting badge | A selection bar, the run's age, a waiting badge |
| F26 | P3 | 5 | page load, page.js:1785 | A 404 for `api/view?pack=@open`, and an empty-state sentence written before the runs arrive | Skip `@open` when no pack is named, and write the sentence again |
| F27 | P3 | 8 | `.mode` | Three buttons for a setting chosen once | One mode menu button |
| F28 | P2 | 8 | `#packs` 288px, `#file` 40vw | At 1024 the map is about 300 px wide, and its controls wrap | Close or overlay the packs panel on a narrow window |
| F29 | P2 | 1,5 | `#verdict` in a run; the done state | A settled verdict takes space, there is no end-of-run summary, and "accepted" lists no checks | A one-line verdict in a run, an outcome summary with `ygg report`, and a list of passed checks |
| F30 | P2 | 8 | 390 px: `#mode`, `select#realm`, `.texts` tabs, `.run-table` | The document is 432 or 714 px wide, controls are cut off, and tabs read "Gra…" | Let the bar and the tabs wrap, and scroll the tables inside their panel |
| F31 | P3 | 8 | `p.aside` at 1280 | About 129 characters a line | Cap it at about 75ch |
| F32 | P3 | 8 | `#realm-help` at 1280 | Text 12 px from the window edge | Use the page's 16 px padding (or F17) |
