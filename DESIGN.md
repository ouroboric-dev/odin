---
name: Graph editor
description: The view of Yggdrasil's graph contract that `ygg graph` serves, in the Ouroboric identity.
colors:
  bg: "#0B0D12"
  surface: "#14171F"
  border: "#2A303C"
  text: "#EDEFF3"
  muted: "#9AA3B2"
  accent: "#FF4F00"
  accent-text: "#FF4F00"
  on-accent: "#0B0D12"
  ok: "#3FB950"
  warn: "#D29922"
  crit: "#F85149"
typography:
  ui:
    fontFamily: "Inter, system-ui, sans-serif"
    fontSize: "0.875rem"
    fontWeight: 400
    lineHeight: 1.45
  ui-strong:
    fontFamily: "Inter, system-ui, sans-serif"
    fontSize: "0.875rem"
    fontWeight: 600
    lineHeight: 1.45
  caption:
    fontFamily: "Inter, system-ui, sans-serif"
    fontSize: "0.75rem"
    fontWeight: 400
    lineHeight: 1.4
  mono:
    fontFamily: "JetBrains Mono, ui-monospace, monospace"
    fontSize: "0.875em"
    fontWeight: 400
    lineHeight: 1.5
  mono-strong:
    fontFamily: "JetBrains Mono, ui-monospace, monospace"
    fontSize: "0.875em"
    fontWeight: 600
    lineHeight: 1.5
rounded:
  sign: "2px"
  control: "4px"
  frame: "6px"
spacing:
  xs: "4px"
  sm: "8px"
  md: "12px"
  lg: "16px"
  xl: "24px"
  map-gap: "32px"
components:
  top-bar:
    backgroundColor: "{colors.bg}"
    textColor: "{colors.text}"
    height: "72px"
    padding: "12px"
  button:
    backgroundColor: "{colors.bg}"
    textColor: "{colors.text}"
    typography: "{typography.ui}"
    rounded: "{rounded.control}"
    padding: "4px 12px"
    height: "32px"
  button-on:
    backgroundColor: "{colors.text}"
    textColor: "{colors.bg}"
  value-button:
    backgroundColor: "{colors.bg}"
    textColor: "{colors.text}"
    typography: "{typography.mono}"
    rounded: "{rounded.control}"
    padding: "0 8px"
    height: "24px"
  value-button-on:
    backgroundColor: "{colors.text}"
    textColor: "{colors.bg}"
  packs-panel:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.text}"
    width: "288px"
    padding: "16px 0"
  file-panel:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.text}"
    typography: "{typography.mono}"
    width: "40vw"
  legend:
    backgroundColor: "{colors.bg}"
    textColor: "{colors.text}"
    rounded: "{rounded.control}"
    padding: "12px"
    width: "320px"
  edge-cue:
    backgroundColor: "{colors.bg}"
    textColor: "{colors.text}"
    typography: "{typography.ui}"
    rounded: "{rounded.control}"
    padding: "0 8px"
    height: "24px"
  waiting-band:
    backgroundColor: "{colors.accent}"
    textColor: "{colors.on-accent}"
    typography: "{typography.ui-strong}"
    padding: "8px 16px"
  map-box:
    backgroundColor: "{colors.bg}"
    textColor: "{colors.text}"
    typography: "{typography.mono}"
    rounded: "{rounded.control}"
    width: "176px"
    height: "48px"
  map-closed-frame:
    backgroundColor: "{colors.bg}"
    textColor: "{colors.text}"
    rounded: "{rounded.frame}"
    width: "176px"
    height: "64px"
  map-gate:
    backgroundColor: "{colors.accent}"
    textColor: "{colors.text}"
    size: "28px"
---

# Design System: Graph editor

Scope: the page that `ygg graph` serves (`internal/graphserve/page`). The UI review page of `ygg review` and the
terminal output of `ygg` are not in it. PRODUCT.md says who uses the page and why.

**Source of truth.** The colours and the type come from the Ouroboric identity:
`ouroboric/docs/7-branding/identity/README.md`, with `tokens.css` and `tokens.json` beside it.
`internal/graphserve/page/tokens.css` is a generated copy, which the ouroboric repo's `scripts/tokens-copy.sh` writes
(`--check` says whether the copy is current). Do not edit the copy. A change to a colour or a size goes into the
identity first, and then you write the copy again. The colour values in the frontmatter are the dark mode, which comes
first in the identity. Light mode has equal support. Its values are in the Colors table.

## Overview

<!-- markdownlint-disable-next-line MD036 -->
**Creative North Star: "Hlidskjalf, the High Seat"**

In the Ouroboric brand story (`ouroboric/docs/7-branding/story/naming-and-mythology.md`) the graph editor has a name:
Hlidskjalf, the high seat from which Odin sees all nine worlds before he directs the work. The page is a seat to look
from, not a thing to look at. Its chrome is plain and quiet, and what you see is the map: stages, loops, frames and
the arrows between them, drawn in two greys on a plain ground. From the seat the whole order of the work shows at
once, and the operator opens what they need.

The only orange on the map is at a gate, where a person approves or rejects. It is the orange of the logo's tail,
which carries a gate. In a run each box shows its state with a glyph and a word, so the operator can be away and see
at a glance, when they come back, where the run is and what waits for them. Jormungandr, the serpent that bites its
own tail, is the loop: build, check, fix, again. The serpent shows on loops and runs only: where a loop turns back on
itself, and as the pulse of a run, which moves only when the run does (The Serpent Rule, under Shapes).

The myth lives in the names and in that one rare mark. The page draws no mythological ornament: no runes, no
knotwork, no carved textures, no Cinzel. A tool that the operator must trust gets its character from exactness, and
the brand from the colour, the logo and the names.

The mood is **exact, quiet, accountable**. Exact: the page shows the pack in the contract's own terms, and draws
nothing that a run would not do. Quiet: nearly all of the page is `text` and `muted` on `bg` or `surface`, and nothing
moves by itself but the run's serpent, and that only when the run does. Accountable: each verdict and each refusal
says which check made it and why. Colour never gives a state alone.

The rejected look is the **neon IDE dark theme**: syntax-rainbow colours, glow, translucent glass panels. In dark
mode this page has the same token colours as in light mode, at full strength. The file panel shows YAML as plain text
with no syntax colours.

**Key Characteristics:**

- Two greys carry the map. Line style (solid, dashed, dash-dot, dotted) and line weight tell the kinds apart.
- One accent: International Orange marks the places where a person decides.
- The myth is in the names and in one rare mark, the serpent on a loop, never in ornament.
- Flat surfaces. There are no shadows, no translucency and no gradients.
- Two faces: Inter for the page's own words, JetBrains Mono for what the files hold.
- Glyph, word and colour tell each status, so the colour is never alone.
- Dark and light modes are equal. Each colour pair passes WCAG AA in both.

## Colors

Midnight neutrals with a single accent: the identity palette, used with care, at full strength.

| Token | Dark | Light | Role on this page |
| --- | --- | --- | --- |
| `bg` | `#0B0D12` | `#FFFFFF` | The page, the map, the legend, the verdict. The ground of each control, and of the commands on the waiting band. |
| `surface` | `#14171F` | `#F4F5F7` | The two side panels: packs and runs, and the file. |
| `border` | `#2A303C` | `#D8DCE3` | Dividers between regions and table rules. Decoration only. |
| `text` | `#EDEFF3` | `#0B0D12` | Words, an agent's edge, the focus outline, the edge of a picked box, a toggle that is on. |
| `muted` | `#9AA3B2` | `#4F5868` | Captions, versions, paths, line numbers, a control's edge, a step's edge, frames, arrows. |
| `accent` | `#FF4F00` | `#FF4F00` | The gate diamond where a person decides or will, the badge of a run mark that waits at a gate (on the map and in the tasks table), and the waiting band of a run that waits at one. |
| `accent-text` | `#FF4F00` | `#B83A00` | The words of a run mark that waits, and the status of the task that waits in the tasks table. |
| `on-accent` | `#0B0D12` | `#0B0D12` | The glyph on the waiting badge, the words of the waiting band, and the focus outline on it. |
| `ok` | `#3FB950` | `#1A7F37` | "accepted" in the verdict and its chip, and the sign of a run that is done. |
| `warn` | `#D29922` | `#9A6700` | A running run with no new event for 10 minutes or more, in its top line. Allowed on `bg` only. |
| `crit` | `#F85149` | `#CF222E` | "refused" in the verdict and its chip, a pack's error, a failed or interrupted run mark, a problem notice. |

### Primary

- **International Orange** (`#FF4F00`): approval points. The gate is a 28 px diamond filled with orange, and a waiting
  run mark is an orange badge with a Midnight glyph. While a run waits at a gate, the run's top lines end in an orange
  band with Midnight words, which says where the run waits and how to answer it. The logo's tail is the only other
  orange on the page.

### Neutral

- **Midnight** (`#0B0D12`) and **White** (`#FFFFFF`) as `bg`. **Panel Slate** (`#14171F`) and **Panel Mist**
  (`#F4F5F7`) as `surface`. **Frost** (`#EDEFF3`) and Midnight as `text`. **Steel** (`#9AA3B2`, `#4F5868`) as
  `muted`, for everything that must be quieter than the words.

### Named Rules

**The One Lever Rule.** Orange means one thing: a person decides here. On this page that is a gate, and a run that
waits at one: the gate's diamond on the map, the badge of a waiting run mark, and the waiting band of the run's top
lines (Components, The run's top lines). In a run, a gate that a person has decided is no longer such a place: it is
an outline diamond in `text`, and one the run skipped an outline in `muted`. Only the gate that waits and the gates
still to come keep the orange fill (agreed with the founder on 2026-12-12). It is never an error, a selection, a
hover or a link. A toggle that is on uses `text` and `bg` turned
over, not orange. Text on orange is Midnight, never white.

**The Named Ground Rule.** Each rule in `page.css` that sets a colour also names the ground under it with
`--on: var(--token)`. A fill that paints a shape and not letters also says `--as: shape`. `style_test.go` computes
the WCAG ratio of each pair from `tokens.css` in both modes. It requires 4.5:1 for text and 3:1 for a shape that
carries meaning. A pair that does not pass does not ship.

**The Full Strength Rule.** No `opacity` other than 0 or 1, no `filter`, no `backdrop-filter`, no `mix-blend-mode`,
on the element or on a parent of it. To make something quieter, use the quieter token, `muted`. Never dim a token.

**The Status-on-bg Rule.** `ok`, `warn` and `crit` reach 4.5:1 on `bg` in both modes. On `surface`, `crit` passes
but `warn` does not (4.46:1 in light mode). Put status words on `bg`. Never put `warn` on `surface`. The one `warn` on
the page is in the run's top line, which is on `bg`.

## Typography

**Interface font:** Inter (`system-ui, sans-serif`), weights 400 and 600, self-hosted from `page/fonts`.
**Mono font:** JetBrains Mono (`ui-monospace, monospace`), weights 400 and 600, self-hosted from `page/fonts`.

This is a tool, so it uses only the two faces the identity gives to interfaces and code. The identity's Cinzel,
Fjalla One, Literata and Noto Sans Runic are not used here. `style_test.go` refuses any font family other than
`var(--font-ui)` or `var(--font-mono)`. `font-synthesis: none` is set, so the browser never makes a fake bold.

### Hierarchy

- **UI Strong** (Inter 600, 0.875rem/14 px, 1.45): the title, section headings (`h1`, `h2` are this size, not
  larger), the part names of the verdict, a run's id and state, the kind words on the map, legend names.
- **UI** (Inter 400, 0.875rem/14 px, 1.45): the page's own sentences, buttons, refusals.
- **Caption** (Inter 400, 0.75rem/12 px, 1.4): help lines, the scale, sentences about keys, table heads, the notes
  under a map box, the words of a run mark. The color is `muted`, except the words of a run mark, which take the
  colour of their state.
- **Mono** (JetBrains Mono 400, 0.875em of its context, 1.5): what a file holds. Paths, versions, values, file
  lines, line numbers and the ids of a step on the map.
- **Mono Strong** (JetBrains Mono 600, 0.875em, 1.5): an id, such as a pack's name, the ids of an agent, a frame and
  a stage on the map, and the id of a picked node.

The page has no display size. The hierarchy uses weight, colour and place, not size.

### Named Rules

**The File Speaks Mono Rule.** Mono is for what the file holds: ids, keys' values, paths, versions, the text of a
file. The page's own words are in Inter, also inside the mono areas. An example is a `.remark` that says "factory.yaml
defines no role named reviewer". Every value must show which of the two said it: the file or the page.

**The Tabular Rule.** Numbers that line up use `font-variant-numeric: tabular-nums`: line numbers and the zoom scale.

## Layout

One screen with no page scroll. The body is a grid of rows: the 72 px top bar, the realm help line, the realm
notice, the run's top lines, the run's notice, then the work area, which fills what is left (`minmax(0, 1fr)`). A
notice with no words takes no height and has no rule. It stays in the DOM, so its live region still speaks.

The work area is one row of three: the packs panel (288 px), `main` (the map's controls, the map, then the fields, the
run's unplaced names and the verdict under it), and the file panel (40vw, closed at the start, also in a run). The packs panel is
open at the start only when no pack is open, or when the packs could not be listed. A closed panel takes no room. The
map takes the height that is left, and never less than 16 lines of the UI size (224 px). If the window is too short,
`main` scrolls. The fields and the verdict each stop at 40vh. The notices stop at 25vh.

The top bar is one row that never wraps. The name of the open pack has room first, and the verdict's chip follows it
(Components, Verdict). When the window is narrow, the
title gives way before the name (flex-shrink 1 000 000 against 1). A sentence never goes in the bar. It goes on a
line under the bar instead, as the realm help line does.

Spacing uses multiples of 4 px: 4 between items in a group, 8 and 12 inside regions, 16 at the edges of a region,
24 between sections of a panel. The map has its own grid: 176 × 48 boxes, 32 px between siblings, 16 px inside a
frame with a 24 px caption above, 16 px between lanes of arrows.

There are no breakpoints. The page is made for a desktop browser next to a terminal.

### Named Rules

**The Overview First Rule.** A pack opens as its stages and top-level frames, closed. The operator opens what they
need. When a pack is open, the legend, the packs panel and the file panel start closed. A run opens with the file
panel closed too, on the run's text: the waiting band says why the run stopped and what each answer does, and its
"Read the gate's file" opens the panel at the gate's file (agreed with the founder on 2026-12-12). The page remembers
the mode, Fit and the legend in `localStorage`, and when the operator last looked at each run (The run's top lines). A
run's map keeps this rule: it moves to show where the run is, and opens nothing for it (Components, The map: the
run's place).

## Elevation & Depth

The page is flat. It has no `box-shadow`, no translucency and no blur. Regions are separate because of a ground
change (`bg` or `surface`) and a 1 px `border` rule, not because of height.

The legend and the cues at the map's edges are the only things that lie over something else. The legend sits over
the top left corner of the map, on `bg`, with a 1 px `muted` edge. While it is open, the map adds padding of the
legend's width at its left, so the start of the map is not under it. A cue at an edge is a small control on `bg`, 8 px
in from the edge it names (Components, The map: the edges).

On the map, depth is drawn as lines, not as light. A closed frame or a closed stage is two boxes, one 4 px behind
the other, to say "there is more inside". A `.ground` patch of `bg` goes behind each box and each label, so an
arrow that passes under it does not cross the words.

**Shadow Vocabulary:** none. Do not add a shadow.

## Shapes

Corners are small and have one meaning each: 2 px for the fold sign and the run badge (`sign`), 4 px for controls,
the legend and map boxes (`control`), and 6 px for frames and closed frames (`frame`). Nothing is a pill and nothing
is a circle.

Lines on the map do not scale with zoom (`vector-effect: non-scaling-stroke`), so a pack zoomed out to Fit still
shows its boxes.

### Named Rules

**The Line Says the Kind Rule.** The kind of a thing is told by its line, not by colour:

| Thing | Line |
| --- | --- |
| Agent (implementer, reviewer) | solid, 1.5 px, `text` |
| Step that Odin runs (exec, checks, publish, grade) | solid, 1 px, `muted`; id in the regular weight |
| Loop | solid frame, 1 px, `muted` |
| Foreach, fanout | dashed frame, `6 4` |
| Stage | dash-dot frame, `12 3 2 3` |
| Arrow | 1.5 px `muted` with a filled head |
| Loop's return (`findings`, reviewers to implementer) | solid, 1.5 px `muted`, ending in a serpent's head in place of the triangle; its words give the attempts (The Serpent Rule) |
| Way back (`back_to`, reruns) | dashed, `6 4` |
| Implied by the contract | dotted, `2 4`; its words say "(implied)" |
| Gate | a diamond filled with `accent`, its id under it; in a run, decided: an outline in `text`, skipped: in `muted` |
| Picked | the box's edge at 4 px solid `text` |

**The Serpent Rule.** Agreed with the founder on 2026-12-12, and built the same day. Jormungandr, the serpent that bites
its own tail, is the loop, and the emblem of the brand. The page shows it in three places, all about loops and runs, and
nowhere else:

1. **The loop's return.** The arrow from a loop's reviewers back to its implementer (kind `findings`, whose words give
   the attempts) ends in a serpent's head in place of the triangle. Every other arrow keeps the plain triangle.

2. **The run's serpent.** In run mode, a serpent ring of about 20 px stands before the run's state word in the run's
   top line. It is the run's pulse, and the place to look at a glance: the top line keeps its size, where a mark on a
   map zoomed out to Fit is a few pixels.

3. **The loop's serpent.** On the map, the mark of a loop in a run is the same ring, 14 px, in place of the glyph of its
   state: an open loop's mark stands in the 16 px padding under what it holds, where a ring of 16 px touched the frame's
   edge. It takes the colour of its state, and it turns with the run's serpent while the run works in that loop.

**What the serpent says.** It moves only when the run does. Each time the page asks for the run (every 3 s while it
runs) and the run has written a new ledger line since the last answer, the serpent makes one turn of 700 ms and
stops. A serpent that is still while the state says running tells the operator that nothing has happened for a while,
and the words beside it say how long (the time since the last line). The serpent never turns on a timer: a spinner
that turns by itself keeps turning when the process has died, and this one must not.

| The run | The serpent |
| --- | --- |
| running, with new lines | open ring, `text`, one turn for each answer that brings new lines |
| running, no new line | open ring, `text`, still |
| waiting for a person (at a gate) | open ring, `accent`, still: a person decides here, so the serpent takes the gate's orange |
| failed, interrupted | open ring, `crit`, still: `ygg resume` can still go on with it |
| paused, unknown | open ring, `muted`, still |
| done | closed ring, the head biting the tail, `ok`, still |

**Open and closed.** Until a run is done, the serpent is an open ring: its head chases its tail, with a clear gap
between them (about a sixth of the ring). When the run is done, the head bites the tail and the ring closes: the
ouroboros of the logo, the work come full circle. The shape tells "done" from every other state at a glance, also
without colour and without motion, and it tells a finished run from one that is still but may go on. A failed run
stays open, because `ygg resume` can restart it; only a run with nothing more to do closes. On the map, a loop that is
done closes its ring too, in `text`, as the map's done marks are.

Orange means that a person decides, so the serpent is orange only when the run waits for one, never for every stop. A
failed run is `crit`, as every failed state is, a paused one is `muted`, and a done one is `ok`, as "accepted" is in
the verdict. The words of the state stay beside the
serpent in every case, so neither the colour nor the motion is ever the only teller.

The identity says of type that the rarer the job, the more character a face can carry; the same holds here. A serpent
on the run and on each loop is a mark, and a serpent on every arrow or box would be noise that hides the direction of
the work. The serpent is the only thing on the page that moves.

**How it is drawn.** All three are glyphs drawn new for the page, in the manner of the logo's serpent. They are never
cut from the logo files, which are trademarks used only as they are, and the logo is not legible at these sizes (its
least size is 48 px). The serpent has no orange tail of its own: it is orange all over when a person must decide, and in
one colour otherwise. The gap of the open ring is wide enough to see at 14 px. As built, the ring is thick and filled,
with a blunt head at the top that chases, clockwise, a tail thinning to a point; the head of a loop's return is a
viper's, wide at the jaw and narrowing to the snout, 10 px long against the triangle's 8. The eye of the logo's serpent
is left out: it cannot be seen at these sizes. The head points along its arrow and reads as an arrowhead at 100% zoom,
about the size of the triangle it replaces. Each is filled or stroked in a token with `--as: shape` and 3:1 or more on
its ground, and the legend gets an entry for each. With `prefers-reduced-motion: reduce` the serpent never turns, and
the time since the last line still says whether the run works. Over a long run the turns come again and again, beside
words a person reads: WCAG 2.2.2 (Pause, Stop, Hide) counts that as moving content, so Motion in the bar stops it (Mode
switch, realm picker and Motion). As built, a turn is one whole turn clockwise about the centre of the ring, the way the
head chases the tail, from rest to rest, so it ends where it began; a new turn never starts over one under way.
The three drawings are kept as SVG files in `docs/serpent`, and `docs/serpent/serpent.md` says how to draw them
again and put them in the page.

## Components

### Buttons

Quiet and outlined. A button looks like a control because of its edge, not because of a fill.

- **Shape:** 4 px corners, a 1 px `muted` edge, 32 px high, `4px 12px` padding, UI type.
- **Color:** `text` on `bg`, also inside the panels.
- **Hover:** the edge turns to `text`. Nothing else changes.
- **On** (`aria-pressed` or `aria-expanded` is true, the chosen mode, the text the file panel shows): the colours
  turn over, with `bg` on a `text` fill.
- **Focus:** a 2 px solid `text` outline, 2 px out. Inside the side panels it is 2 px in, except on the panel's text
  buttons.
- The page has no disabled state. A control that does not apply is hidden.

### Value buttons

A value in the fields or in a run table that does something: open a prompt, pick a node, pick a task. It has the
button's edge and hover, 24 px high, `0 8px` padding, in Mono, so it reads as the value itself. A `.remark` button
uses caption Inter. A picked task turns over, as a toggle that is on does.

### Mode switch, realm picker and Motion

The mode is a `radiogroup` of three labels: Light, Dark, System. The radio is hidden, and its label is drawn as a button
and takes the focus outline. The realm picker is a native `select` with the button's style. Its help line is its
`aria-describedby`, and it sits under the bar. Motion, after the mode, is a toggle button (`aria-pressed`), pressed by
default: off, the serpent never turns, and a turn under way stops. The page keeps the choice as it keeps the mode, and a
system that asks for less motion stops the turn whatever the button says.

### Side panels

`surface` ground, a 1 px `border` rule toward `main`. The packs panel lists one full-width button for each pack: id
in Mono Strong, version in `muted`, a note or an error in caption under it. The current pack has a 3 px `text` edge
at its left. The file panel has a row of text buttons (Graph file, the prompt, The run) over a path line and the
lines. Each line has a right-aligned `muted` number. Graph file lines do not wrap, so a page line is a file line.
Prompt and gate text wrap under their number. The lines of the picked node get `bg` and a 3 px `text` edge at the
left. Each line keeps room for that edge, so nothing moves when it is marked.

### Fields

What is picked: the id, the kind and the lines in a heading, the sentence of the kind under it, then a two-column
grid of rows. The key is in caption, the value in Mono as JSON, and the sentence that says what the key does is in
caption under the value (max 80ch). Rows under a key are indented behind a 1 px `border` rule.

### Verdict

Two lines, Contract and This machine. Each has a sign (✓ or ×), the part name in UI Strong, and a state word in `ok`
or `crit`. A refusal follows in the words of the check that made it, indented 24 px, and keeps its line breaks. The
page changes only two things in those words: a path inside the pack's folder is written from it (`graph.yaml`, not
its whole path), and `node <id>` of a node of the pack is a value button that picks the node. Under the refusal, "To
fix it:" and a sentence, for the refusals of odin's own checks that the page knows (a role or a check that is not
defined, a node with no repo, a grader with no sandbox, a key the pack's schema does not know or misses); for any other
refusal the page adds nothing. The verdict is `aria-live` and is never `display: none`.

**The chip.** Out of run mode, the verdict also stands in the bar, after the pack's name: a button with the button's
edge, a sign and two or three words, "✓ Accepted", "× Refused by the contract" or "× Refused on this machine", in `ok`
or `crit` on `bg`. A press gives the verdict the focus and brings it into view. A run's pack has no chip: the run
checked it when it started.

### Run tables

A caption in UI Strong, heads in caption `muted`, a 1 px `border` rule under each row. Values keep their line breaks
and wrap at any letter, so a long path never makes the panel scroll sideways.

The run's text has, in this order: the gate that waits, Running now, Tasks, Gates and the items of each fanout. In
Tasks, the task whose gate the run waits at says "waiting for you", not "running", in `accent-text` and UI Strong,
after the waiting badge of the map (12 px), and does not wrap. Picking a task shows it on the map: the page picks the
node of its body that its step is at, which opens the stage or the frame that holds it, and the focus stays on the
table. Gates lists each answer a person gave or owes at a gate, the gates of the tasks too, in the order they came:
the gate, its task, the answer (approved, sent back, waiting for you), when, and the note.

### The run's top lines

In run mode the run's top lines are under the bar, in place of the realm help line. The first line leads with the run's
state: its word in UI Strong ("Waiting for you", "Running", "Done": the words of the tab's title), then the run's id,
the graph, the times, the spend and the time since the last line, with Leave the run at the right. While the run runs
and its last line is 10 minutes old or more, that time reads "no new event for 2h 10m" in `warn` and UI Strong: the
process may be stuck. It says in words what the serpent's stillness shows. The word has a place of its own (`.run-now`),
apart from the rest of the line, which the page writes again each second. The run's serpent stands in that place before
the word, 8 px from it (The Serpent Rule): the line is 20 px high, so a serpent of 20 px keeps its height, and a turn of
it is not cut short by the next second's line. The second line gives the stage, the tasks ("1 waiting for you" apart
from those running) and, in caption, "Updated 12:04:31": when the view on screen came. Under it come, each when it has
words: the outcome of a run that is done, "✓ Finished at 12:04:31. 6 gates approved, 1 sent back. 2 of 2 tasks done."
with the sign in `ok` and the words in UI Strong; the sentence of the state; what changed since the operator last
looked; and the error of an answer that failed.

**Since you last looked.** The page keeps, for each run, when the operator last looked at it and its state then: the
moment the page was hidden or left (`localStorage`). When they come back, a line says what changed since: "Since you
last looked at 12:04:31: spec-gate and plan-gate approved; plan, dor, build and 1 more done. It was waiting for a
person, and is now done." With no such time, it counts from when the run was opened, "Since you opened the run at
…", so an answer given in the terminal shows as taken. The line is absent while nothing changed.

**Asking again.** The page asks for the run every 3 s while it runs and every 15 s while it stops, as before, and at
once when the page is shown again or its window takes the focus, so it never shows a gate already answered. After the
run moves (a new line or a new state), and after a press on a command of the band, it asks every 3 s for a minute.

**The waiting band.** While the run waits at a gate, and never else, the top lines end in a band of `accent` from
edge to edge, with `on-accent` words. Its lines, each when the gate's file says it:

1. `Waiting for you at <gate>.` in UI Strong, and "Read the gate's file", a 24 px button (`text` on `bg`) that opens
   the file panel at the gate's file and gives it the focus.
2. "Why:" and the file's own reasons (its "Why:" and "Reason:" lines); with none, from its mode and the gate's kind:
   "the run is in step-by-step mode, which stops at the design gate for a person".
3. What the person decides on (agreed with the founder on 2026-12-12): "It decides on:" and each section the file
   has of its own after "What happened", by its name and what it concludes, its verdict line or else its first line:
   "Reuse review: Nothing to remove", "Design conformance: The spec does not deviate from the design", "Open questions
   of the design: None", "Contract evidence: escalate". The sections of the cost, the answer, a blocked task and the
   command that serves the screens say nothing of it, and are left out. A file with no such section, as at a feature
   gate, says "What happened:" and its first three items made short, the node and what it did, with no paths:
   "ui-docs: 15 file(s) under docs". Past three, either ends in "and N more".
4. "Answer in a terminal:", and beside it, one under the other, the commands of README.md with the run's id and the
   gate filled in, each followed by what it does: `ygg approve <run-id> <gate>` "lets the run go on.", and
   `ygg reject <run-id> <gate> --reason "..."` "runs `<node>` again, with your reason." (the node the file names).

The page reads these from the gate's file, which odin's engine writes (`internal/engine/gates.go`), and cuts each line
at 200 letters. What has the focus on the band is outlined in `on-accent`, as its words are: the page's `text`
outline is 2.86:1 on `accent` in dark mode. Each command is in Mono, `text` on a patch of `bg` with 4 px corners, and one click selects all of
it. The band is the last of the top lines, so the state word above it does not move when the
band comes or goes. While the band shows, the sentence of the state leaves out the gate, which the band says.

**What a screen reader hears.** A status (`role="status"`), in the page but out of sight, says the state when it
changes, and only then: `Run <id>: waiting for you at <gate>.`, `Run <id>: done.`. It holds no time, so a second that
passes says nothing.

### Legend

A panel of 320 px over the map, with one entry per kind. Each entry has a sample drawn with the map's own classes, a
name in UI Strong, and a sentence. The legend draws no shape of its own.

### The tab

Agreed with the founder on 2026-12-12. The title is built; the icon is planned, not built yet. A run goes on for
hours, and the operator follows it from another tab. The tab is where they see it without looking at the page, so in run mode the tab says the run's
state twice: in its title and in its icon.

**The title** starts with the state, because a browser cuts a tab's title from the end: `Running · Run <id> ·
Graph editor`, `Waiting for you · Run <id> · Graph editor`, "Failed", "Interrupted", "Paused", "Unknown", "Done". The
page sets it each time the state changes. Before the run's first view comes, the title is `Run <id> · Graph editor`.
Out of run mode the title stays "Graph editor". The words always tell the state, also where the icon cannot.

**The icon** is the favicon with a dot in the centre of the ring, the gap in the middle of the serpent. The ring keeps
its whole shape, so the logo still reads, and the dot has the colour of the state:

| The run | The dot |
| --- | --- |
| running | no dot: the plain favicon |
| waiting for a person | `accent` |
| failed, interrupted | `crit` |
| paused, unknown | `muted` |
| done | `ok` |

The dot is about 10 of the favicon's 32 units across (5 px at 16 px), centred in the ring's hole (about 18 units
across), with a clear gap to the serpent. Each state is a file of its own beside the favicon (`logo/favicon-waiting.svg`
and the like), and the page sets the icon's `href` to it: the page's policy loads images from its own folder only, so
there is no drawing on a canvas and no `data:` address. Each file keeps the favicon's own `prefers-color-scheme` rule,
with the light and dark values of its token, because a browser draws the tab in the system's mode, not the page's.
The icon never moves. A browser that shows only `favicon.ico` shows no dot, and the title still says the state.

**The trademark.** The favicon is the founder's trademark. The founder agreed on 2026-12-12 that this page may show
it with a state dot. The dot is added in new files beside the favicon, and `favicon.svg` and the other logo files stay
as they are. The logo's own rules record this exception (`ouroboric/docs/7-branding/identity/logo/README.md`,
rule 7).

### The map (signature component)

One SVG, drawn by `page.js` from the layout in `layout.js`. A box is 176 × 48 with an `INSET` of 12 px. It holds two
lines: the id (Mono) and the kind or role (caption `muted`). A frame of the top level has a fold sign, a 2 px-corner
square with a plus or a minus. A closed frame is 176 × 64 and says what it holds ("7 nodes: 1 loop, 4 gates").
Controls above the map: Legend at the left, zoom −, +, Fit, the level toggle, "Go to the gate" in a run, and the
scale in the middle, File at the right. You drag to move the map, and the wheel zooms. The map hides its scrollbars,
so cues at its edges say what lies past them.

**The edges.** A map is larger than its area more often than not, and it opens at its start, at 100%. At each edge
past which a box of the map lies, all or in part, a cue says how many: `3 more` beside an arrow that points past the
edge, and to a screen reader "3 more boxes to the right". The boxes counted are those the operator reads: nodes,
gates, closed frames and stages, and the boxes inside an open frame, not the open frame around them. A press moves the
map that way by three quarters of what is seen, at once. The cue is a control: the button's edge and hover, 24 px high
as a value button is, since it lies over the map, `0 8px` padding, UI type, `text` on `bg`. Its arrow is drawn as the
run marks' glyphs are, 12 px square with a 1.5 px `text` line. It stands in the middle of its edge, 8 px in; with the
legend open, the left cue stands at the legend's right. It lies over the map, and what it lies over is not seen: its
number counts too the boxes under it, and a box the page brings into view (a pick, the keyboard's focus, the run's
place) stops clear of it, unless the box is too large for the room the cue leaves. A cue with nothing past its edge
is hidden, so a map that is fitted, or that fits, has none. A cue that had the focus and is hidden by its own press
gives the focus to the cue of the other side.

**The run's place.** In a run, the operator who comes back looks for where the run is: the gate it waits at, or the
node it runs. When the run's map is drawn, it moves to put that box, or the closed stage or frame that holds it, in the
middle of what is seen, as far as the map goes (agreed with the founder on 2026-12-12): found at a look, with its
neighbours around it and clear of the cues. It keeps its scale, Fit stays as the operator set it, and nothing opens (The
Overview First Rule). When the run moves on to another place, the map follows it only if the place it left was in
view: a map the operator moved elsewhere stays where they put it. In the map's row, "Go to the gate" (while the run
waits at one) or "Go to the node" (while it has any other place) goes back: it opens the fold that holds the place,
picks the node, gives its box the focus and puts it in the middle of what is seen. A run that is done has no place, and no button.

**Run marks.** In run mode, each box gets a 12 px glyph drawn with a 1.5 px line and the words of its state, time and
note in caption. Glyph, word and colour each tell the state: `muted` for to do and skipped. `text` for running (a solid
triangle), done and paused. `crit` for failed and interrupted. For waiting, a `on-accent` glyph on an `accent` badge,
with the words in `accent-text`. A loop's mark is the serpent ring in place of the glyph, filled in the colour of its
state (`accent` itself while it waits, with no badge), and closed when the loop is done (The Serpent Rule). On a loop
the ring does not tell to do, running, paused and skipped apart: its colour and its words do, and the words are never
cut.

**Focus and picked.** Focus is the page's 2 px `text` outline, 4 px off the box's shape. Picked is a 4 px `text`
edge. Both can show on one box.

## Do's and Don'ts

<!-- markdownlint-disable-next-line MD026 -->
### Do:

- **Do** take every colour and size from `tokens.css` custom properties. Change the identity, then write the copy
  again with `tokens-copy.sh`.
- **Do** name the ground of each colour with `--on`, and mark a shape fill with `--as: shape`, so `style_test.go`
  can check the pair in both modes.
- **Do** tell each state with a sign or glyph and a word as well as a colour.
- **Do** use `muted` (`#9AA3B2` dark, `#4F5868` light) to make something quieter.
- **Do** keep orange (`#FF4F00`) for gates and runs that wait at a gate, with Midnight (`#0B0D12`) on it.
- **Do** start the tab's title with the run's state in run mode, so a cut title still says it.
- **Do** keep the brand's myth in the names and in the serpent: a loop's return arrow, the run's pulse, a loop's mark.
- **Do** use Mono for what a file holds and Inter for what the page says.
- **Do** keep spacing on the 4 px grid, and controls 32 px high (24 px for value buttons).
- **Do** keep a live region in the DOM when it is empty: no height, no rule, never `display: none`.
- **Do** say at each edge of the map what lies past it, since the map shows no scrollbar.
- **Do** make every control work from the keyboard, and show its focus with the 2 px `text` outline (`on-accent` on
  the waiting band).

<!-- markdownlint-disable-next-line MD026 -->
### Don't:

- **Don't** edit `internal/graphserve/page/tokens.css`. It is generated.
- **Don't** write a hex value, a colour function, a named colour or a font family in `page.css`.
- **Don't** use orange for errors, selection, hover, links or a toggle that is on. Errors use `crit`.
- **Don't** put white text on orange.
- **Don't** use `opacity` between 0 and 1, `filter`, `backdrop-filter` or `mix-blend-mode`.
- **Don't** draw Norse ornament on the page (runes, knotwork, carved textures), and don't cut shapes from the logo
  files.
- **Don't** add shadows, gradients, glow or translucent panels. The neon IDE dark theme is the look this page
  rejects.
- **Don't** colour YAML or prompt text by syntax.
- **Don't** fill map boxes with a status colour or colour them by kind. Line style and weight tell the kind.
- **Don't** put `warn` on `surface` (4.46:1 in light mode).
- **Don't** use Cinzel, Fjalla One, Literata or the runes on this page.
- **Don't** draw over the favicon's serpent or animate the favicon: a run's state is a still dot in the ring's
  centre (The tab).
- **Don't** animate anything but the serpent (The Serpent Rule), and never turn it on a timer: it turns only when the
  run writes a new line. `prefers-reduced-motion` turns all motion off, and so does Motion in the bar.
