---
name: Graph editor
description: The view of Yggdrasil's graph contract that `ygg graph` serves, in the Ouroboric identity.
# brand:start ouroboric docs/7-branding/DESIGN.md sha256 fcbbba91b82a9b9d848da0c1d825c2a8e2324491286e4ddd48abe3aad16a2015. Written by brand-copy: do not edit.
colors:
  bg: "#0B0D12"
  surface: "#14171F"
  border: "#2A303C"
  text: "#EDEFF3"
  muted: "#9AA3B2"
  accent: "#FF4F00"
  accent-text: "#F24B00"
  on-accent: "#0B0D12"
  ok: "#1E9540"
  warn: "#B07600"
  crit: "#F5313F"
typography:
  wordmark:
    fontFamily: "Cinzel, Georgia, 'Times New Roman', serif"
    fontWeight: 600
  display-xl:
    fontFamily: "Cinzel, Georgia, 'Times New Roman', serif"
    fontSize: "4.206rem"
    fontWeight: 400
    lineHeight: 1.1
  display:
    fontFamily: "Cinzel, Georgia, 'Times New Roman', serif"
    fontSize: "3.156rem"
    fontWeight: 400
    lineHeight: 1.1
  h1:
    fontFamily: "Literata, Georgia, 'Times New Roman', serif"
    fontSize: "2.369rem"
    fontWeight: 400
    lineHeight: 1.2
  h2:
    fontFamily: "Literata, Georgia, 'Times New Roman', serif"
    fontSize: "1.775rem"
    fontWeight: 400
    lineHeight: 1.2
  h3:
    fontFamily: "Literata, Georgia, 'Times New Roman', serif"
    fontSize: "1.331rem"
    fontWeight: 400
    lineHeight: 1.2
  h4:
    fontFamily: "Literata, Georgia, 'Times New Roman', serif"
    fontSize: "1.125rem"
    fontWeight: 600
    lineHeight: 1.3
  body:
    fontFamily: "Inter, Helvetica, Arial, sans-serif"
    fontSize: "1rem"
    fontWeight: 300
    lineHeight: 1.5
  body-strong:
    fontFamily: "Inter, Helvetica, Arial, sans-serif"
    fontSize: "1rem"
    fontWeight: 600
    lineHeight: 1.5
  small:
    fontFamily: "Inter, Helvetica, Arial, sans-serif"
    fontSize: "0.875rem"
    fontWeight: 300
    lineHeight: 1.5
  ui:
    fontFamily: "JetBrains Mono, ui-monospace, monospace"
    fontSize: "0.875rem"
    fontWeight: 600
    lineHeight: 1.45
  ui-strong:
    fontFamily: "JetBrains Mono, ui-monospace, monospace"
    fontSize: "0.875rem"
    fontWeight: 800
    lineHeight: 1.45
  caption:
    fontFamily: "JetBrains Mono, ui-monospace, monospace"
    fontSize: "0.75rem"
    fontWeight: 400
    lineHeight: 1.4
  mono:
    fontFamily: "JetBrains Mono, ui-monospace, monospace"
    fontSize: "0.875em"
    fontWeight: 600
    lineHeight: 1.5
  mono-strong:
    fontFamily: "JetBrains Mono, ui-monospace, monospace"
    fontSize: "0.875em"
    fontWeight: 800
    lineHeight: 1.5
  initial:
    fontFamily: "Cinzel, Georgia, serif"
    fontWeight: 800
    lineHeight: 0.8
  ornament:
    fontFamily: "Noto Sans Runic, cursive"
    fontWeight: 400
rounded:
  sm: "2px"
  md: "4px"
  lg: "6px"
  button: "4px"
spacing:
  space-1: "8px"
  space-2: "12px"
  space-3: "16px"
  space-4: "24px"
  space-5: "32px"
  space-6: "48px"
  space-7: "64px"
# brand:end
components:
  button:
    backgroundColor: "{colors.bg}"
    textColor: "{colors.text}"
    typography: "{typography.ui}"
    rounded: "{rounded.button}"
    padding: "0 12px"
    height: "32px"
  button-on:
    backgroundColor: "{colors.text}"
    textColor: "{colors.bg}"
  value-button:
    backgroundColor: "{colors.bg}"
    textColor: "{colors.text}"
    typography: "{typography.mono}"
    rounded: "{rounded.button}"
    padding: "0 8px"
    height: "32px"
  value-button-on:
    backgroundColor: "{colors.text}"
    textColor: "{colors.bg}"
  map-box:
    backgroundColor: "{colors.bg}"
    textColor: "{colors.text}"
    typography: "{typography.mono}"
    rounded: "{rounded.md}"
    width: "176px"
    height: "48px"
  map-closed-frame:
    backgroundColor: "{colors.bg}"
    textColor: "{colors.text}"
    rounded: "{rounded.lg}"
    width: "176px"
    height: "64px"
  map-gate:
    backgroundColor: "{colors.accent}"
    textColor: "{colors.text}"
    size: "28px"
  tool-button:
    backgroundColor: "{colors.bg}"
    textColor: "{colors.text}"
    rounded: "{rounded.button}"
    size: "32px"
  tool-button-on:
    backgroundColor: "{colors.text}"
    textColor: "{colors.bg}"
  popover:
    backgroundColor: "{colors.bg}"
    textColor: "{colors.text}"
    typography: "{typography.ui}"
    rounded: "{rounded.md}"
    padding: "8px"
    width: "200px"
  run-list:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.text}"
    width: "320px"
  run-row:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.text}"
    typography: "{typography.ui}"
    padding: "8px 16px"
  run-row-current:
    backgroundColor: "{colors.bg}"
  decide-box:
    backgroundColor: "{colors.bg}"
    textColor: "{colors.text}"
    typography: "{typography.ui}"
    rounded: "{rounded.md}"
    padding: "8px 16px"
  decide-approve:
    backgroundColor: "{colors.accent}"
    textColor: "{colors.on-accent}"
    typography: "{typography.ui}"
    rounded: "{rounded.button}"
    padding: "0 8px"
    height: "32px"
  decide-reject:
    backgroundColor: "{colors.text}"
    textColor: "{colors.bg}"
    typography: "{typography.ui}"
    rounded: "{rounded.button}"
    padding: "0 8px"
    height: "32px"
  stages-table:
    backgroundColor: "{colors.bg}"
    textColor: "{colors.text}"
    typography: "{typography.mono}"
    padding: "16px 24px"
  hide-edge:
    backgroundColor: "{colors.bg}"
    textColor: "{colors.muted}"
    typography: "{typography.ui-strong}"
    width: "48px"
  box-detail:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.text}"
    padding: "16px"
    width: "320px"
  dialog:
    backgroundColor: "{colors.bg}"
    textColor: "{colors.text}"
    rounded: "{rounded.md}"
    padding: "16px"
    width: "480px"
---

# Design System: Graph editor

Scope: the page that `ygg graph` serves: the run view (`internal/graphserve/runpage`), a read-only inbox of runs, with
a bar, a run list, and for the run picked its top, a decide box, a map overview and a table of stages and tasks, with
the full map one press away. The graph editor that this page replaced is gone: `ygg graph` serves only the run view, and `--new-page` is refused. The run
view has no editor, no packs panel, no realm picker and no file panel; its title is "Ouroboric", not "Graph editor". This
file is written from what the run view's code does, not from what was planned. The UI review page of `ygg run review` and the
terminal output of `ygg` are not in scope. PRODUCT.md says who uses the page and why.

**Source of truth.** The brand is the Ouroboric identity: `ouroboric/docs/7-branding/identity/README.md`, with
`tokens.css` and `tokens.json` beside it, and `ouroboric/docs/7-branding/DESIGN.md`. `brand-copy` copies the brand's
colors, typography, rounded and spacing into this file's front matter, and its sections into `## Brand: Ouroboric`,
below; do not edit those blocks, and do not set one of the four groups outside its block. A change to a colour, a face
or a size goes to the brand first, and then the copy is written again. The page's own `tokens.css` is a generated copy
of the brand's, which the ouroboric repo's `scripts/tokens-copy.sh` writes (`--check` says whether it is current). The
values in the front matter are the dark mode, which comes first in the brand. Light mode has equal support.

This file adds only what the page decides on top of the brand: which of the brand's steps it uses, and its own
components. It never restates a value the brand owns.

<!-- brand:start ouroboric docs/7-branding/DESIGN.md sha256 fcbbba91b82a9b9d848da0c1d825c2a8e2324491286e4ddd48abe3aad16a2015. Written by brand-copy: do not edit. -->
## Brand: Ouroboric

The brand's part of this file, copied from ouroboric's `docs/7-branding/DESIGN.md`. A product adds to it and never loosens it: a change goes to the brand, and `brand-copy` then writes it here again.

### Overview

<!-- markdownlint-disable-next-line MD036 -->
**Creative North Star: "The Gated Ring"**

Ouroboric is named for the ouroboros, the snake that bites its own tail, and being ouroboric is the company's
strongest principle: recursion, and above all recursive self-improvement. The factory runs its own loop and comes out
better, measured run against run. The logo carries that story. A ring of carved, interlocking scales closes on
itself, and its tail is International Orange and carries a gate: the improvement is gated, by deterministic measures,
heuristics, AI review and, last, a human's judgement. Midnight is the ring; orange appears only where the loop is
gated and a human decides.

Around the symbol, the brand tells its story in Norse myth (`docs/7-branding/story/naming-and-mythology.md`). Every
product and component name has a reason in the lore: Yggdrasil the tree, Odin the orchestrator, Jormungandr the loop,
Gleipnir the harness. The myth is a naming system with reasons, not decoration. It shows up visually in rare,
carved moments: the Cinzel wordmark, display and initial, and the runic ornament on the banner.

The brand is disruptive, driven by innovation and science, and it says so with excitement and passion. It wants a
strong colour, not a quiet one. It must not look like a muted "tasteful" palette, like Norse fantasy kitsch (game
runes everywhere, gold, blood red, horned helmets), like the generic AI-SaaS look (purple-blue gradients, glass,
glowing cards, sparkles), like hacker-terminal neon (green on black, scanlines, glow), or like pragmatic enterprise
tools such as JIRA, grey and form-filled.

**Key Characteristics:**

- Dark first (Midnight), light equally supported; every pair passes WCAG AA in both modes.
- One accent, International Orange, meaning "brand" and "a human decides here".
- Carved lettering over a light reading face: Cinzel for the name and the display, Literata for headings, Inter for
  reading text, JetBrains Mono for the interface.
- Carved, not glossy: no gradients, no glow; a card rises by tone and a soft two-part shadow.
- Sharp and exact: corners of 2 to 6 px, short motion with no overshoot, one family of line icons.

### Colors

Midnight neutrals and one loud accent: the restraint of the neutrals is what lets the orange mean something.

#### Primary

- **International Orange** (`#FF4F00`, both modes): the logo's tail, primary actions, approval points in diagrams,
  highlights. As a shape it passes on both backgrounds (5.9:1 dark, 3.3:1 light).
- **International Orange, text** (`#F24B00` dark, `#B83A00` light): the accent used as text, such as links and the
  initial (5.35:1 on `bg` and 4.93:1 on `surface` in dark mode; 5.76:1 and 5.28:1 in light mode).
- **On orange** (`#0B0D12`, both modes): text and icons on an orange fill (5.89:1).

#### Neutral

- **Midnight / White** (`#0B0D12` dark, `#FFFFFF` light): the page background.
- **Panel Slate / Panel Mist** (`#14171F` dark, `#F4F5F7` light): panels, code, sidebars, diagram groups.
- **Border** (`#2A303C` dark, `#D8DCE3` light): dividers and outlines; decorative only, never the sole carrier of
  meaning.
- **Frost / Midnight** (`#EDEFF3` dark, `#0B0D12` light): body text, and the snake in the dark logo files.
- **Steel** (`#9AA3B2` dark, `#4F5868` light): secondary text, diagram lines.

#### Status

- **ok** (`#1E9540` dark, `#197B35` light), **warn** (`#B07600` / `#916100`), **crit** (`#F5313F` / `#CF222E`): passed,
  warning and failed. They stay separate from the accent.

#### Named Rules

**The Midnight-on-Orange Rule.** Text on orange is Midnight, never white. White on International Orange is 3.3:1 and
fails; Midnight is 5.89:1.

**The One Gate Rule.** Orange marks the brand and the places where a human decides. It never marks an error: failed
states use `crit`.

### Typography

**Wordmark and Display:** Cinzel (Georgia, serif): 600 in the wordmark, 400 in the display. Carved Roman capitals.
**Initial:** Cinzel 800. The drop cap, kept rare so it stays memorable.
**Heading:** Literata 400, strong 600 (Georgia, serif). A reading serif for section headings in docs, specs and the
journal.
**Body:** Inter 300, strong 600 (Helvetica, Arial, sans-serif). Running text, tables, numbers, and every diagram.
**Interface and Mono:** JetBrains Mono 600, strong 800 (ui-monospace). Buttons, labels, navigation, code, CLI, logs,
hashes, run IDs.
**Ornament:** Noto Sans Runic 400. `ᛟᚢᚱᛟᛒᛟᚱᛁᚲ` spells OUROBORIC in Elder Futhark.

All faces are OFL 1.1, self-hosted as variable woff2 files (`identity/fonts.css`). The scale has a base of 16 px, a
ratio of 1.333 and a minimum of 16 px.

#### Hierarchy

- **Display XL** (Cinzel 400, 4.206rem (67.3 px), 1.1): slide covers, hero titles.
- **Display** (Cinzel 400, 3.156rem (50.5 px), 1.1): large page titles.
- **H1 / H2 / H3** (Literata 400, 2.369rem / 1.775rem / 1.331rem, 1.2): page and section headings.
- **H4** (Literata 600, 1.125rem, 1.3): minor headings.
- **Body** (Inter 300, 1rem (16 px), 1.5): running text; strong is 600.
- **Small** (Inter 300, 0.875rem (14 px), 1.5): notes and table cells.
- **UI / Caption** (JetBrains Mono 600 / 400, 0.875rem / 0.75rem, 1.45 / 1.4): interface text; strong UI is 800.
- **Mono** (JetBrains Mono 600, 0.875em of its context, 1.5): code and identifiers; strong is 800.
- **Initial** (Cinzel 800 in accent-text, three lines of body tall, 0.8).

#### Named Rules

**The Masthead Rule.** Cinzel appears only in the wordmark, the display sizes and initials, never in headings (h1 to
h4), the interface or running text.

**The No-Fake-Style Rule.** Set `font-synthesis: none` and load only the listed weights: Cinzel 400 as display has no
bold and no italic.

**The Latin-First Rule.** Runes are ornament only: `aria-hidden="true"` or a `title`, never in terminal output.

### Layout

The brand owns every value; a product chooses among them. A **scale** is a menu of steps, and a product picks the
ones it uses: a reading page stays roomy, a tool sits tight. A **floor** is a minimum every product keeps, because
some user cannot work without it; a product may go above it, never below.

- **Spacing** (scale): 8, 12, 16, 24, 32, 48, 64 px (`--space-1` … `--space-7`). There is no 4 px step.
- **Breakpoints** (scale): 640, 960, 1280 px (`--bp-1` … `--bp-3`).
- **Targets** (floor): 32 px at least for a pointer, 44 px for touch and reading pages (`--target`,
  `--target-touch`).
- **Focus** (floor): a 2 px ring in `text`, 2 px off the control; on an orange fill the ring is `on-accent`
  (`--focus-color`, `--focus-color-on-accent`, `--focus-width`, `--focus-offset`).
- **Motion** (scale): 150 ms, `cubic-bezier(.2, 0, 0, 1)`, a 4 px move, no overshoot (`--motion-duration`,
  `--motion-easing`, `--motion-distance`). Reduced motion (floor): when the device asks, nothing moves.

#### Named Rules

**The Scale Rule.** A value that is not on the brand's scale is a request to change the brand, decided once for
every product; a product never adds a step of its own.

**The Floor Rule.** Focus, targets and reduced motion hold in every product, which may go above them and never
below.

**The No-4-Pixel Rule.** A tool that needs a gap under 8 px asks for a change to the spacing scale.

### Elevation & Depth

Depth comes from tone first, and a soft shadow second. On Midnight a black shadow barely shows, so a card rises one
tone, to `surface`, and the raised card also takes `--shadow-card`.

<!-- markdownlint-disable-next-line MD036 -->
**Shadow Vocabulary**

- **Card** (`0 2px 4px rgba(0, 0, 0, .08), 0 10px 28px rgba(0, 0, 0, .12)`, `--shadow-card`): a raised card.
- **Overlay** (`0 16px 48px rgba(0, 0, 0, .24)`, `--shadow-overlay`): what floats above the page (a menu, a dialog,
  a popover), with a `border` as well: the shadow shows in light mode, and the tone and the border carry it in dark
  mode.

#### Named Rules

**The Tone-First Rule.** A card rises by tone and then by `--shadow-card`; only what floats takes `--shadow-overlay`.

### Shapes

Corners are small: 2, 4 and 6 px (`--radius-sm`, `--radius-md`, `--radius-lg`), and buttons 4 px (`--radius-button`).
No pills and no large rounding.

#### Named Rules

**The Sharp Corner Rule.** Corners come from 2, 4 and 6 px only.

### Components

The brand's own rendered pieces are the logo, the initial, the diagram theme and the icon set. A product's
components are in its own sections.

- **Logo**: use the files in `docs/7-branding/identity/logo/` as they are: light files on light grounds, `-dark` files
  on dark ones; clear space of a quarter of the icon's height; the icon from 48 px, the horizontal logo from 36 px
  tall; the favicon below 48 px. The only change allowed is a state dot in a favicon copy (`favicon-<state>.svg`).
- **Initial**: one per article at most: a Cinzel 800 capital in accent-text, three lines of body tall, no box or
  ring. Journal entries, blog posts, the story and the charter; never reference docs or specs.
- **Diagram gate** (Mermaid class `gate`): an orange fill with Midnight text and outline, for an approval point, a
  hard stop or a trust boundary.
- **Diagram conditional step** (class `cond`): a `bg` fill with a 2 px dashed orange outline (5 3).
- **Diagram inverse** (class `inverse`): a text-coloured fill with `bg` text, for emphasis.
- **Icons**: Lucide 1.89.0, outline: a 2 px stroke on a 24 px canvas, round ends and joins, in the colour of the text
  around it. The files are in `docs/7-branding/identity/icons/`: Asgard's minimum list of 29, and for tools `monitor`,
  `minus`, `maximize`, `file-text`, `pause`, `circle`, `play` and `clock` (37 files). Sizes 16, 20 and 24 px (`--icon-1` … `--icon-3`): 16 px in a control
  and beside UI text.

Diagrams are set in Inter, the body face, and rendered twice, light and dark, from `tokens.json` by
`scripts/diagrams.sh`.

### Do's and Don'ts

#### Do

- **Do** put Midnight (`#0B0D12`) text on International Orange (`#FF4F00`).
- **Do** use `accent-text` (`#B83A00` light, `#F24B00` dark) for orange text.
- **Do** keep orange for the brand and for human approval points.
- **Do** raise a card by tone (`surface` on `bg`), and keep the shadow for what floats.
- **Do** give every diagram a light and a dark render, and alt text.
- **Do** give an icon-only button an accessible name (`aria-label`) and a tooltip with the same words.
- **Do** self-host the fonts; never load them from a font CDN.
- **Do** give every new name a reason in the Norse lore that explains its job in one sentence.

#### Don't

- **Don't** put white text on orange (3.3:1, fails).
- **Don't** use orange for errors; use `crit`.
- **Don't** use a spacing, corner, duration or icon size that is not on the brand's scale.
- **Don't** put a character or an emoji in place of an icon ("−", "+", "×", "✓").
- **Don't** mix in another icon set or draw your own icon; ask the brand for one it lacks.
- **Don't** recolour, rotate, stretch, outline or add effects to the logo, or rebuild the wordmark from the font.
- **Don't** use Cinzel for headings (h1 to h4), the interface or running text.
- **Don't** write colour codes into diagram sources; use the names the render script provides.
- **Don't** reach for muted "tasteful" palettes, Norse fantasy kitsch, AI-SaaS gradients and glass, hacker neon, or
  grey enterprise-tool screens.
<!-- brand:end -->

## Overview

<!-- markdownlint-disable-next-line MD036 -->
**Creative North Star: "Hlidskjalf, the High Seat"**

In the Ouroboric brand story (`ouroboric/docs/7-branding/story/naming-and-mythology.md`) the graph editor has a name:
Hlidskjalf, the high seat from which Odin sees all nine worlds before he directs the work. The page is a seat to look
from, not a thing to look at. Its chrome is plain and quiet, and what you see is the map: stages, loops, frames and
the arrows between them, drawn in two greys on a plain ground. From the seat the whole order of the work shows at
once, and the operator opens what they need.

The only orange on the map is at a gate, where a person approves or rejects. It is the orange of the logo's tail,
which carries a gate. In a run each box shows its state with an icon and a word, so the operator can be away and see
at a glance, when they come back, where the run is and what waits for them. Jormungandr, the serpent that bites its
own tail, is the loop: build, check, fix, again. The serpent shows on loops and runs only: where a loop turns back on
itself, and as the pulse of a run, which moves only when the run does (The Serpent Rule, under Shapes).

The myth lives in the names and in that one rare mark. The page draws no mythological ornament: no runes, no
knotwork, no carved textures, no Cinzel. A tool that the operator must trust gets its character from exactness, and
the brand from the colour, the logo and the names.

The page keeps the seat but changes what is in front of it. It opens on the list of runs, not on a pack: the bar
says how many runs need the person, the list groups the runs by what they need, and for the run picked the page leads
with its state word, the one orange box when a gate waits, and the map and the table side by side. It reads and
shows; it sends only the answer of the decide box (Approve and Reject, to the server's two routes). The same exact, quiet look holds: two greys, one orange,
the serpent ring as the mark of state, and no ornament.

The mood is **exact, quiet, accountable**. Exact: the page shows a run in the contract's own terms, and draws
nothing that a run would not do. Quiet: nearly all of the page is `text` and `muted` on `bg` or `surface`, and nothing
moves by itself but the run's serpent, and that only when the run does. Accountable: each state and each refusal
says why. Colour never gives a state alone.

The rejected look is the **neon IDE dark theme**: syntax-rainbow colours, glow, translucent glass panels. In dark
mode this page has the same token colours as in light mode, at full strength.

**Key Characteristics:**

- Two greys carry the map. Line style (solid, dashed, dash-dot, dotted) and line weight tell the kinds apart.
- One accent: International Orange marks the places where a person decides.
- The myth is in the names and in one rare mark, the serpent on a loop, never in ornament.
- Flat surfaces. Only what floats (the menu and the settings of the
  page) takes the brand's overlay shadow; there is no translucency and there are no gradients.
- The serpent ring is the mark of a run's state, in the list, in the table and on a loop of the map: open while the run
  can go on, closed when it is done, in the colour of its state, and turning only when the run writes.
- The page leaves a half or a map fold out of the way and keeps the way back in the same place (hide to the edge, one
  fold-all, Fit as a toggle).
- Two faces: Inter for the page's own sentences, JetBrains Mono for the interface and for what the files hold.
- Brand icons only, from Lucide, never a character in place of one.
- Glyph, word and colour tell each status, so the colour is never alone.
- Dark and light modes are equal. Each colour pair passes WCAG AA in both.

## Colors

Midnight neutrals with a single accent: the brand's palette, used with care, at full strength. The values are the
brand's (the front matter, and `## Brand: Ouroboric` below); this table says what each token does on this page.

| Token | Role on this page |
| --- | --- |
| `bg` | The page and the map. The ground of each control, and of the commands of the decide box. |
| `surface` | The run list and the box detail. |
| `border` | Dividers between regions and table rules. Decoration only. |
| `text` | Words, an agent's edge, the focus outline, the edge of a picked box, a toggle that is on. |
| `muted` | Captions, versions, paths, line numbers, a control's edge, a step's edge, frames, arrows. |
| `accent` | The gate diamond where a person decides or will, the badge of a run mark that waits at a gate (on the map and in the tasks table), and the decide box of a run that waits at one. |
| `accent-text` | The words of a run mark that waits, and the status of the task that waits in the tasks table. |
| `on-accent` | The icon on the waiting badge and the focus outline on it. |
| `ok` | The sign of a run that is done. |
| `warn` | A running run with no new event for 10 minutes or more, in its top line. |
| `crit` | A failed or interrupted run mark, a problem notice. |

The tokens do this:

| Token | Role |
| --- | --- |
| `bg` | The page, the bar, the popovers, the decide box, the dialogs, the map and its miniature, the open row of the run list. |
| `surface` | The run list, the table's hover, the full map's detail panel, the backdrop of a dialog, the gate's file. |
| `border` | The bar's rule, the list's rule, a row's top rule, the rule between the two halves, table rules. |
| `text` | Words, the focus outline, the edge of the current run, a control that is on (turned over), a running box's edge, the ring of a running run. |
| `muted` | Captions, a control's edge, arrows, frames, boxes still to do or skipped, a paused run's ring, the hidden half's name. |
| `accent` | The decide box's 2 px edge, the Approve button, the ring of a run that waits, and the one gate diamond that waits. |
| `accent-text` | The "Needs you" group head, the words of a run that waits, the state word "Waiting for you", the edge and "waits for you" of the box the run waits at, and the loop's ring while it waits. |
| `on-accent` | The words of Approve. |
| `ok` | The words and the closed ring of a run that is done, the edge of a done box. |
| `crit` | The words and the ring of a failed, interrupted or unreadable run, the edge of a failed box. |
| `warn` | Not used by the page yet. |

### Primary

- **International Orange** (`accent`): approval points. The gate is a 28 px diamond filled with orange, and a waiting
  run mark is an orange badge with a Midnight icon. While a run waits at a gate, the run's top lines end in an orange
  band with Midnight words, which says where the run waits and how to answer it. The logo's tail is the only other
  orange on the page.

### Neutral

- **Midnight** and **White** as `bg`. **Panel Slate** and **Panel Mist** as `surface`. **Frost** and Midnight as
  `text`. **Steel** as `muted`, for everything that must be quieter than the words.

### Named Rules

**The One Lever Rule.** Orange means one thing: a person decides here. On this page that is a gate, and a run that
waits at one: the gate's diamond on the map, the badge of a waiting run mark, and the decide box of the run
(Components, The decide box). In a run, a gate that a person has decided is no longer such a place: it is
an outline diamond in `text`, and one the run skipped an outline in `muted`. Only the gate that waits and the gates
still to come keep the orange fill (agreed with the founder on 2026-12-12). The lever is the decide box
(its edge and the Approve button) and the diamond of the gate the run waits at; every other gate is a diamond with a
state edge and no orange fill, and the ring of a waiting run is orange. It is never an error, a selection, a
hover or a link. A toggle that is on uses `text` and `bg` turned
over, not orange. Text on orange is Midnight, never white.

**The Named Ground Rule.** Each rule in the page's stylesheet that sets a colour also names the ground under it with
`--on: var(--token)`. A fill that paints a shape and not letters also says `--as: shape`. A style test is to compute the WCAG ratio of each pair from `tokens.css` in both modes. It requires 4.5:1 for text and 3:1 for a shape that carries meaning. A pair that does not pass does not ship. The
page's stylesheet does not yet write `--on` or `--as`, and no style test holds the pairs (the old page's went with it): a drift (not canonized here, not
repaired). The delete's part of it (between `delete:start` and `delete:end`) does, and a style test holds its pairs in both modes.

**The Full Strength Rule.** No `opacity` other than 0 or 1, no `filter`, no `backdrop-filter`, no `mix-blend-mode`,
on the element or on a parent of it. To make something quieter, use the quieter token, `muted`. Never dim a token.

**The Status Contrast Rule.** `ok`, `warn` and `crit` reach 4.5:1 on both `bg` and `surface`, in both modes, so a
status word may stand on either ground. Never use one as a fill under text, and never dim one.

## Typography

**Body font:** Inter 300, strong 600, for the page's own sentences.
**Interface font:** JetBrains Mono 600, strong 800 (`ui`, `ui-strong`), for controls, titles, part names and labels.
**Mono font:** JetBrains Mono 600, strong 800 (`mono`, `mono-strong`), for what a file holds.

The faces are the brand's, self-hosted from its `fonts.css` and woff2 files. This is a tool, so it uses only the roles
the brand gives to the interface, to sentences and to code. The brand's wordmark, display, heading and ornament roles
(Cinzel, Literata and the runes) are not used here, and the page sets no size above the 14 px of `ui`. The rule is: no font family other than `var(--font-body)`, `var(--font-ui)` or `var(--font-mono)`. `font-synthesis: none`
is set, so the browser never makes a fake bold or italic.

### Hierarchy

- **UI Strong** (`ui-strong`, JetBrains Mono 800, 0.875rem/14 px, 1.45): the title, section headings (`h1`, `h2` are
  this size, not larger), a run's id and state, the kind words on the map.
- **UI** (`ui`, JetBrains Mono 600, 0.875rem/14 px, 1.45): buttons, controls, table heads and labels.
- **Body** (`small`, Inter 300, 0.875rem/14 px, 1.5): the page's own sentences, refusals, help lines, the sentences
  under a key, the sentence of the state. The strong weight is 600.
- **Caption** (`caption`, JetBrains Mono 400, 0.75rem/12 px, 1.4): the scale, sentences about keys that are labels
  and not sentences, the notes under a map box, the words of a run mark. The colour is `muted`, except the words of a
  run mark, which take the colour of their state.
- **Mono** (`mono`, JetBrains Mono 600, 0.875em of its context, 1.5): what a file holds. Paths, versions, values,
  file lines, line numbers and the ids of a step on the map.
- **Mono Strong** (`mono-strong`, JetBrains Mono 800, 0.875em, 1.5): an id, such as a pack's name, the ids of an
  agent, a frame and a stage on the map, and the id of a picked node.

The page has no display size. The hierarchy uses weight, colour and place, not size.

The roles are, as built: the run's state word is the one larger line, UI Strong
at `--text-h3` (21.3 px) in the interface face; the run list, the table and the map use Caption-sized Mono (12 px, 13 px
in the table, 11 px and 13 px on the map's words) as literal pixel values, because the brand's CSS tokens carry no
caption size. The state word above 14 px, and the literal sizes, are not canonized: they are defects the build carries
(the page's own rule above says no size above 14 px and only the brand's steps). The page loads four font
files (Inter and JetBrains Mono at 400 and 600) while the tokens ask for 300 and 800, and it does not
set `font-synthesis: none`; what the browser draws for 300 and 800 was not checked.

### Named Rules

**The File Speaks Mono Rule.** The interface and the files share one family now, so the voice is told apart by place
and by role. Inter is the page's voice, and it is always a sentence: a refusal, a help line, a note, a `.remark` that
says "factory.yaml defines no role named reviewer". Mono is for labels, ids, values and paths, and for the text of a
file, which lives in the gate's file dialog, on its own ground
(`surface`). A sentence is never set in mono, and a file's text is never set in Inter. A value
must show which of the two said it: the file or the page.

**The Tabular Rule.** Numbers that line up use `font-variant-numeric: tabular-nums`: line numbers and the zoom scale.

## Layout

### The page

One screen with no page scroll. The body is two rows: the bar (its height is the 40 px logo and 12 px above and below,
with a 1 px `border` rule under it) and the work area, which takes the rest. The bar is one row: menu button, logo,
the counts pushed to the right, and the settings button. The work area is two columns: the run list at 320 px, on
`surface` with a 1 px `border` rule at its right, and the panel of the run, which takes the rest of the width
(`minmax(0, 1fr)`). The list scrolls on its own, and so does the panel.

The panel is a column, top to bottom: the top (state word and one line), the decide box when the run waits at a gate, the
parts when the plan has several (Components, The parts of a plan),
a 1 px rule, and the lower part, which takes what is left and never less than 320 px. The lower part is two halves
under a 1 px vertical rule: the map overview at the left, the stages and tasks table at the right, each scrolling on
its own. A half can hide to its edge (Components, Hide to the edge), when the edge column is 48 px (a 32 px button with
8 px each side) and the other half takes the rest. The full map (Components, The new map) takes the place of the decide
box and the two halves: its bar, then the canvas, and over the canvas's right side the box detail at 320 px.

Spacing is the brand's scale. Offscale values in the build, not canonized: 4 px of padding in the table's cells and
rows, and the 3 px edge of the list's current row (a 3 px `text` edge). The target of a
control is the brand's 32 px (`--target`). The page has no breakpoints either: the overview chooses its own
arrangement from the room it has (Components, Map overview).

### Named Rules

**The Overview First Rule.** The list opens with every group unfolded but Done, and a run is picked from it
(the address keeps it as `#run=<id>`). A run's map opens in the overview with only the loop at work open; the other
loops and stages are closed boxes, and the operator opens what they need, with one fold at a time or with the one
fold-all button. In the full map a single fold keeps the zoom, and a fold-all fits the map again. The hidden half stays hidden when
another run is picked, and the overview's arrangement stays through the page's refreshes.

## Elevation & Depth

The page is flat, and a region is told from the next by a ground change (`bg` or `surface`) and a 1 px `border` rule.
It has no card, so it has no `--shadow-card`. It has no translucency, no blur and no gradient.

what floats takes the brand's overlay too: the menu and the settings popover (`bg`, a 1 px `muted`
edge, `--shadow-overlay`, 8 px under the bar). The full map's box detail is a `surface` panel with a 1 px `border`
rule at its left and no shadow. A dialog (the reason for a rejection, the gate's file) is flat: `bg`, a 1 px `text`
edge, 4 px corners, no shadow, over a backdrop of plain `surface` (no dimming, no blur). A closed loop or stage of the
new map is two boxes, the back one 6 px down and to the right, as on the map.

On the map, depth is drawn as lines, not as light, and the map takes no shadow. A closed frame or a closed stage is
two boxes, one 8 px behind the other, to say "there is more inside". A `.ground` patch of `bg` goes behind each box and
each label, so an arrow that passes under it does not cross the words.

**Shadow Vocabulary:** `--shadow-overlay` for the menu and settings
popovers, and nothing else. Do not add another.

## Shapes

Corners come from the brand's three steps and have one meaning each: 2 px for the run badge (`sm`), 4 px for controls
and map boxes (`button`, `md`), and 6 px for frames and closed frames (`lg`). Nothing is a pill and nothing
is a circle.

The corners are the same three: 4 px on the map's boxes, the bar's tool buttons, the popovers, the
decide box and the dialogs; 6 px on a frame, a closed box and a stage's column; the gate is a square turned 45 degrees,
with no corner. The lines do scale with the map's zoom (no `vector-effect` is set). Two shapes break the
rule above and are not canonized: the Motion switch's track (32 x 16 px, 8 px corners, a pill) and its knob (a circle).
The serpent ring is a circle by design (The Serpent Rule).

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

**The new map and this rule.** The page's map draws a run, so its edges carry the box's state (Components, The new
map). As built, a box is a rounded rectangle with a 1.5 px edge, a gate is a
diamond, and a frame (loop, foreach, fanout) is a dashed frame `6 4` for every kind, so the new map does not tell a loop
from a foreach by line, and it has no dash-dot stage frame (a stage is a dotted `2 4` column). It also has no serpent's
head on a loop's return arrow: every arrow ends in the plain triangle. These are differences from the rule, recorded as
built, not decided; the Line Says the Kind Rule is not met by the new map until it is decided whether the kind or the
state owns the line.

**The Serpent Rule.** Agreed with the founder on 2026-12-12, and built the same day. Jormungandr, the serpent that bites
its own tail, is the loop, and the emblem of the brand. The page shows it in three places, all about loops and runs, and
nowhere else:

1. **The loop's return.** The arrow from a loop's reviewers back to its implementer (kind `findings`, whose words give
   the attempts) ends in a serpent's head in place of the triangle. Every other arrow keeps the plain triangle.

2. **The run's serpent.** In the runs list, a serpent ring of 20 px stands in each run's row, in place of a state icon
   (agreed with the founder on 2026-12-18). It is the run's pulse, and the place to look at a glance, for every run at
   once. The focused run's top line has no serpent of its own: its row in the list is beside it, and the state word
   says the same in text. If the list ever collapses, the top line takes the serpent back.

3. **The loop's serpent.** On the map, the mark of a loop in a run is the same ring, 14 px, in place of the icon of its
   state: an open loop's mark stands in the 16 px padding under what it holds, where a ring of 16 px touched the frame's
   edge. It takes the colour of its state, and it turns with the run's serpent while the run works in that loop.

**What the serpent says.** It moves only when its own run does: each run's serpent turns when that run writes, so
several can turn at once, and a waiting, failed, paused or done run's serpent never turns. The settings' Motion switch
(one switch, for all motion) stops them all. Each time the page asks for the run (every 3 s while it
runs) and the run has written a new ledger line since the last answer, the serpent makes one turn of 700 ms and
stops. A serpent that is still while the state says running tells the operator that nothing has happened for a while,
and the words beside it say how long (the time since the last line). The serpent never turns on a timer: a spinner
that turns by itself keeps turning when the process has died, and this one must not.

| The run | The serpent |
| --- | --- |
| running, with new lines | open ring, `text`, one turn for each answer that brings new lines |
| running, no new line | open ring, `text`, still |
| waiting for a person (at a gate) | open ring, `accent`, still: a person decides here, so the serpent takes the gate's orange |
| failed, interrupted | open ring, `crit`, still: `ygg run resume` can still go on with it |
| paused, unknown | open ring, `muted`, still |
| done | closed ring, the head biting the tail, `ok`, still |

**Open and closed.** Until a run is done, the serpent is an open ring: its head chases its tail, with a clear gap
between them (about a sixth of the ring). When the run is done, the head bites the tail and the ring closes: the
ouroboros of the logo, the work come full circle. The shape tells "done" from every other state at a glance, also
without colour and without motion, and it tells a finished run from one that is still but may go on. A failed run
stays open, because `ygg run resume` can restart it; only a run with nothing more to do closes. On the map, a loop that is
done closes its ring too, in `text`, as the map's done marks are.

Orange means that a person decides, so the serpent is orange only when the run waits for one, never for every stop. A
failed run is `crit`, as every failed state is, a paused one is `muted`, and a done one is `ok`. The words of the state stay beside the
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
its ground. With `prefers-reduced-motion: reduce` the serpent never turns, and
the time since the last line still says whether the run works. Over a long run the turns come again and again, beside
words a person reads: WCAG 2.2.2 (Pause, Stop, Hide) counts that as moving content, so Motion in the bar stops it (the settings popover). As built, a turn is one whole turn clockwise about the centre of the ring, the way the
head chases the tail, from rest to rest, so it ends where it began; a new turn never starts over one under way.
The three drawings are kept as SVG files in `docs/serpent`, and `docs/serpent/serpent.md` says how to draw them
again and put them in the page.

**As built.** The ring is the founder's drawing from `docs/serpent`, in `runpage/serpent.js` (`SERPENT.open` and
`SERPENT.closed`, each in a 20 unit box, filled, no stroke): open, a blunt head chases a tail thinning to a point;
closed (done), the head bites the tail. `SERPENT.head` is kept and not drawn: the map has no loop-return arrows. It is
drawn at 20 px in each row of the run list and in the state column of the table, and at 14 px on a loop of the map (in
the 16 px padding under an open loop, at the top right of a closed one). It takes the colour of its state: `accent` for a run that waits (`accent-text` on
the map), `crit` for failed, interrupted and unknown, `text` for running, `muted` for paused, `ok` for done. A loop's
return has no serpent head; the run's top has no serpent (the list's row beside it has). In the table a row that is
open hands its ring to the rows under it, and says its state in the name and the tooltip. The ring's words are its
tooltip and `aria-label`, so the colour and the shape are never the only teller.

**When it turns, as built.** One turn of 700 ms (`--motion-easing`), clockwise, once. In the list a ring turns when its
run is running and the list brings a new `updated` for it; a run met for the first time does not turn. In the table
and on the map a row's or a loop's ring turns when what it depends on changes while it runs. The list is asked every 3 s
while any run runs and every 15 s otherwise, so the turn follows a write by 3 s at the most. With Motion off (the
settings) or with `prefers-reduced-motion: reduce`, nothing turns (Components, The settings popover). The 700 ms is the
standing exception (Standing exceptions).

## Components

### Buttons

Quiet and outlined. A button looks like a control because of its edge, not because of a fill.

- **Shape:** 4 px corners (`button`), a 1 px `muted` edge, 32 px high, `0 12px` padding, UI type. An icon beside the
  label is 16 px, 8 px from it.
- **Color:** `text` on `bg`, also inside the panels.
- **Hover:** the edge turns to `text`. Nothing else changes.
- **On** (`aria-pressed` or `aria-expanded` is true, the chosen mode): the colours
  turn over, with `bg` on a `text` fill.
- **Focus:** a 2 px solid `text` outline, 2 px out. Inside the side panels it is 2 px in, except on the panel's text
  buttons.
- The page has no disabled state. A control that does not apply is hidden. (As built, the page has four: the Motion
  switch while the system asks for reduced motion, which says why, the menu's placeholder "Packs", and the delete's
  Delete whenever a plan of the level was refused for unpushed work and no plan read with the box ticked, and still
  ticked, has come back ok: after that refusal before any tick, while the plan of a tick is read, and after an untick
  (The delete), and Approve for one second after another stop came into an open box (The decide box), which keeps its
  place and its focus by `aria-disabled`. The last two are drawn `muted` on `bg` with a `border` edge.)
- On the page Approve, Reject, Cancel and the other commands are this button (32 px, higher where its words need two lines, `0 8px`, an icon beside the
  label); Approve is filled with `accent` and Reject turned over (The decide box). A box has one button
  filled with `accent` at most: the one that brings the run forward, and none where only a command in the terminal does.

### Value buttons

A value in the fields or in a run table that does something: open a prompt, pick a node, pick a task. It has the
button's edge and hover, 32 px high (the brand's floor for a pointer), `0 8px` padding, in Mono, so it reads as the
value itself. A `.remark` button uses Body (Inter 300). A picked task turns over, as a toggle that is on does.

### The bar, the menu and the counts

One row, never wrapping, 16 px between its parts: the menu button, the logo, the counts, the settings button. The
tool buttons are the button's edge in a square: 32 x 32 px, a 1 px `muted` edge, 4 px corners, a 20 px icon in `text`;
hover turns the edge to `text`; pressed or open (`aria-expanded`, or a chosen mode) turns the colours over (`bg` on a
`text` fill). Each has an `aria-label` and a tooltip with the same words. The logo is the brand's, 40 px high, the light
file in the light mode and the dark file in the dark mode (two images, one hidden). The counts stand at the right,
in Caption `muted`, and are a status for a screen reader: "2 need you · 1 failed", "Nothing needs you", or "No runs".
Only the runs that wait at a gate and the runs that failed are counted; a paused run is not.

The menu is a popover under the menu button with two items, each 32 px high with the button's edge: "Runs" (the page
you are on, turned over, `aria-current`) and "Packs", which is not built yet (`aria-disabled`, `muted` words and a
`border` edge, no link). The "Packs" item is a placeholder and is not a rule of the system: the page otherwise has no
disabled state (Buttons).

### The settings popover and the Motion switch

A popover under the gear: `bg`, a 1 px `muted` edge, 4 px corners, 8 px padding, `--shadow-overlay`, 200 px at the
least. The menu and the settings are never open together; Escape or a press outside closes them. It holds two things,
each under a Caption `muted` label.

**Mode** is a `radiogroup` of three tool buttons: Light (`sun`), Dark (`moon`), System (`monitor`). The radio is hidden,
and its label is drawn as the button and takes the focus outline. The choice is kept in `localStorage` under the old
page's key, so a mode chosen on either page holds on the other; System keeps nothing, and the mode is applied in the
head so the page is never drawn in the other one first.

**Motion** is one switch for all motion, a checkbox with `role="switch"`, drawn as a 32 x 16 px track with a knob and
its word, "On" or "Off", beside it: on, the track is `text` and the knob `bg`; off, the track is empty with a `muted`
edge. It is on by default, and the choice is kept in `localStorage` (`ygg-graph-motion`, only "off" is written). Off sets
`data-motion="off"` on the root, which stops every animation and every transition of the page (the ring's turn, the
knob, the chevron of a group head) and the favicon's flash. When the system asks for reduced motion, which wins, the
switch is off and disabled and a note says "Your system asks for reduced motion, so nothing moves." The knob's slide and
the group chevron's turn use the brand's 150 ms and easing.

### The run list

The list is a `nav` of five groups on `surface`, 320 px wide, in this order: Needs you, Failed, Running, Paused, Done.
A run that waits at a gate is in Needs you; failed, interrupted, unknown and unreadable runs are in Failed (an unreadable
folder shows its error as its words); a paused run has its own group. Each group's head is a full-width button in UI
Strong: a chevron (turned a quarter when folded), the title and the count at the right. The head of Needs you takes
`accent-text`. Every group starts unfolded but Done; a person's fold is kept while the page is open. Runs are sorted by
id, never by when they changed, so a run that writes does not jump.

A run is a full-width row button, a 1 px `border` rule above it and a 3 px edge at its left. Left to right: the serpent
ring (20 px, Serpent Rule) and two lines: the run's id in UI, the graph's name beside it in Caption `muted`, and under
them its words ("waiting for you · 12m ago", "running · 3 s ago") in Caption, in `accent-text` for Needs you, `crit` for
Failed, `ok` for Done and `muted` otherwise. The time counts every second, in place, and starts again when the run's
`updated` is new. Hover paints the row `bg`; the current run (`aria-current`) is `bg` with a 3 px `text` edge. A press
picks the run and puts `#run=<id>` in the address. The focus stays on the row or head that had it when the list is
drawn again.

### The delete

The picked row of the list, and only it, ends with a tool button "Delete run `<id>`" (`trash`), once the page knows its
server has the delete: at load it asks `GET api/clean-log` with no id, which walks nothing; the dashboard answers its own
404 with a JSON error, the graph editor's server a plain 404, and the trash shows only after the first answer (a request
that failed is asked again with the next list). It opens a modal dialog
(Dialogs) titled "Delete run `<id>`" that asks "What to delete" with three radio rows, none chosen for the person:
**Forget it** ("Remove from the list only; files stay."), **The run** ("Delete the run's folder and stop its
containers.") and **The whole clone** ("Delete the whole clone made for this run."), each a 1 px `muted` edge that
turns `text` when chosen. Only a chosen level reads `GET api/clean-plan?id=<id>&level=<level>`; the list never reads a
plan, since the plan walks folders and may run git. Under the levels a status line says the plan: an ok plan in UI with
the size as `ygg run rm` prints it ("Deletes the run's folder, 1.5 KiB, and stops its containers."; for a run in a copy,
at either level, "Deletes the run's whole copy, with all work in it, 1.5 KiB, and stops the run's containers.", and under
it the folder, and that nobody checked whether its work is anywhere else), then the
buttons Cancel and **Delete** (`trash`, turned over); a plan that could not be read, or a Delete the server did not
start (not a refusal), says so with a **Read again** button (no icon) that reads the plan of the same level again; a
refusal in `crit`, in the page's words (the run is running,
work no pull request holds, a run in a copy, a mount in the folder, the config of the run, a clone not marked disposable, another run needs the clone), with
the server's reason under it in Caption `muted`, and no Delete. A refusal for unpushed work also shows the checkbox
"Discard work no pull request holds", never ticked for the person; a tick reads the plan again with
`discard_unpushed=true`, and Delete shows disabled until that plan came back ok with the box still ticked. Delete sends
`POST api/clean` as `application/json` with exactly `{id, level, discard_unpushed}`, `discard_unpushed` true only then.
After its 202 the dialog says "Deleting", keeps only the chosen level on view, and Cancel becomes Close, which takes
the focus; the page reads the list and `GET api/clean-log?id=<id>` every 2 s: the row goes when the list no longer
holds the run, and a delete that ended (`exit N`, `ended: ...`, `start failed: ...`) with the run still listed shows
the log as text in a Mono block on `surface`, kept under the levels when the dialog is opened again. A delete that ends that way while its dialog is closed, and not
with `exit 0`, puts one line in the list's note ("The delete of run `<id>` ended with exit N: open its delete to read
why."), until its delete is opened or the run leaves the list. A late answer to a Delete whose dialog was closed or asked
again draws nothing, and the page still follows the delete it started. Closed, the
dialog gives the focus back to the row, or to the list when the run is gone. A plan route that answers a 404 that is
not the dashboard's JSON (the graph editor's server has none) hides the delete for the rest of the page's life. Every
word of a reason or a log is written as text, never as markup. The delete's rules name their ground (`--on`) and pass
in both modes.

### The run's top

The state word as a heading: "Waiting for you" (`accent-text`), "Running", "Paused" (`text`), "Failed", "Interrupted",
"Unknown" (`crit`) and "Done" (`ok`), then one Caption line in `muted`: the run's id, the graph and its version, the
mode, the time the run has counted, and the run's error when it has one. It has no serpent: the row in the list is the
serpent's place. There is no "no new event" line, outcome line, "Since you last looked" or waiting band.

### The decide box

Shown only while the run waits at a gate, under the top, and nowhere else. It is the one orange box of the panel: a 2 px
`accent` edge on `bg`, 4 px corners, 8 px by 16 px of padding. It says "`<node>` waits for you: a change to guarded files · 12m ago" in
UI, with what the stop is for in the words of `run.js` (`STOPS`), then three controls, each 32 px high: **Approve** (`check`, `accent` fill with `on-accent` words), **Reject** (`close`, the
colours turned over: `bg` on a `text` fill, never orange) and a tool button "Read the gate's file" (`file-text`). Reject is
there only at a stop that takes a rejection: a gate, or a loop that gave up (`engine.Rejectable`); when the graph cannot be
read it is there, and the engine refuses what it must.

A focused control of the box keeps the focus when the page reads the run again. When another stop comes into the open box,
the box says "The run stopped again: this is a new stop." as a status, that line takes the focus if a control of the box had
it, and Approve takes no press for one second.

**Reject** opens a modal dialog (Components, Dialogs): the title "Reject `<node>`", a help line "A reason is required, in
one line.", a one-line field (placeholder "What should change?", Mono, `bg`, a 1 px `muted` edge, 4 px corners; Enter
confirms), and the buttons Cancel and "Reject with this reason", which stays hidden until the reason has a letter in it.
The reason is one line because the server, like `ygg run reject --reason`, refuses a line break.
When the run leaves the stop for which the dialog was opened, the dialog stays open and keeps the reason, and a second help
line above the field says that an answer to that stop does not count. A refusal then shows in that line. When another run is
picked, the line says for which run the answer is, and what the server said of it stands in the top of the panel with that
run's id. A sent reason leaves the field only when it is still what the field holds, and it is there again when the dialog is
opened at the same stop: the command can refuse what the server took.
**Read the gate's file** opens a wide dialog (880 px at most) with the file's text, as it is, in Mono on `surface`, or the
words that say why there is none.

Approve and the confirmed Reject send the answer: `POST api/approve?run=<id>` or `POST api/reject?run=<id>`, as
`application/json`, with `{gate, stop, since}` or `{gate, stop, since, reason}`: the node, the
approval point and the time of the stop for which the box or the dialog was made. A reason with no letter in it
is not sent. The server answers 202 when it started the answer; the page then reads the run again as it does while it
waits. A refusal (a gate that is no longer the one waiting, a run another process holds) shows the server's own words in the
status line of the box, or for an earlier stop "Your answer did not count: it was for an earlier stop.", and nothing else changes. Under that line the box shows, as plain text in the same style and never as
markup, what the answer printed (`answers` of the run): while it runs, and after it ended while its gate still waits. When the run
stopped again after the answer, one line says so ("Your rejection of `<node>` ended. The run stopped again since then."). The
orange of the box and of Approve promises an action, and the action is carried out; that is not a rule for other surfaces.

### The decide box between two parts

A plan can have several repositories, its parts, which are built in order. A run stops between two of them until a person has
merged an earlier one. The decide box then says other things, in the order in which a person needs them, and names no node:

1. "`<part>` waits for `<parts>` · 12m ago", in UI. "`<part>` cannot start yet" when what is missing is in the part itself.
2. "What to do, as last looked at" in Caption `muted`, then one entry for each line of the stop: the repository in Mono Strong at
   12 px, what the line says in Body, and under it its command, alone and whole, in Mono at 12 px on `surface` with 4 px corners. A
   long command wraps, but not inside an option. Beside it is **Copy** (the quiet button, words alone: the brand has no
   icon for it), which says "Copied" until another command is copied or the run leaves the stop. Where the browser gives no
   clipboard, it selects the command. A click on a command selects it whole, and it stays selected when the panel is drawn anew.
   Copy is only for a command of `ygg` or `git`, in a line that names its repository first: a phrase that stands for a command that
   nobody can type has none. A character of a repository's name that does not show stands as its escape, such as `\u200b`. Under a command with `<commit>` in it stands, in Body, "Put
   the commit in the place of `<commit>`.", unless the line says it.
3. One sentence for each thing that the button does not do here. The page gives no word that something is live, or which commit was
   merged: such an answer is given in the terminal, with the command that is there. The box says so for what is live. It says too when
   the button does not fetch, and when it only looks again.
4. The button in the place of Approve, that says what it does here. "Look again and go on" has the look of Approve, and
   is there only when the button can do that for each repository that is waited for. "Look again", when the run cannot go on without
   a command in the terminal, is the quiet button, words alone as Copy: the command is the way on.
   The box then has no filled button, and only its `accent` edge says that the run waits. When
   what to do changes within the stop and the button with it, the new one takes no press for one second, as at a new stop, and keeps
   the focus. A key that is held then is no press of it. Each sends the same answer to `api/approve`. There is no Reject.

What the answer printed shows without the lines that the box has already.

### The parts of a plan

One row under the decide box, or under the top when the run does not wait, for each run whose plan has several parts: the heading
"Parts" in UI Strong, then each part in the order in which they are built, with a serpent ring, its repository in Mono Strong at 12 px and
its state in Caption `muted`. The row wraps. The rings: to do `muted`, waiting `accent`, building `text`, delivered `ok`, all open,
and merged `ok` and closed, since only then nothing is left to do. A part that was built on another one that is not merged says so:
"building on `<part>`", then "delivered, merge `<part>` first". A run without parts has no such row, and its page is as it was.

### Stages and tasks

A table under the heading "Stages and tasks", in the right half of the lower part. The head has the heading, one fold
button and, at the right, the hide arrow (Hide to the edge). The fold button is one for all rows: it says "Expand all"
(`chevrons-up-down`) when every row is folded, and "Collapse all" (`chevrons-down-up`) otherwise. Columns: Stage / task,
State, Time, Cost, Rounds; the head in Caption `muted`; one row per stage, task, loop, and the parts of a loop
(implementer, checks, and each reviewer on its own row, side by side in the run; each reads its own node of the run, `<loop>-implementer`, `<loop>-checks` and `<loop>-<reviewer>`, for its state and time); a Total row at the foot in the heavier
weight with the run's time and cost (the run's own usage, not the sum of the rows). Rows are 1 px `border` rules apart. A row that holds others starts with a fold
toggle (a 32 px tool, `chevron-down` open, `chevron-right` closed, named "Breakdown of `<row>`"), and indents by 24 px, then by 32 px for each deeper level. A row opens
by itself when its state is running, waiting, failed, paused or interrupted; a person's folds win.

The **State** column is the serpent ring and nothing else: its colour and shape say the state (Serpent Rule), and the
words are its tooltip and its `aria-label`. An open row gives its ring to the rows under it. Numbers are tabular and
right-aligned; a dash is a figure the engine has not given (the cost of a row is the usage of its node, item or task, `~$` when the
engine estimated it; a loop and a stage have none of their own, so their cost is the sum of the rows they hold; a row with no usage has a dash). The name column takes the rest of the width and is cut with an ellipsis. The table uses 13 px
Mono as a literal and 4 px of cell padding, which are off the brand's scale (Typography, Layout; not canonized).

### Map overview

The left half of the lower part. Its head has the hide arrow (left), the heading "Map overview" and a button "Open the
full map" (`maximize-2`). Under it, the **miniature**: a frame with a 1 px `border`, 4 px corners, `bg`, at least 160 px
high, that holds the run's whole map drawn as one SVG, as large as fits in both directions and never larger than the
map. A run with no map says "This run has no map to show."

The overview shows the run, not the whole pack: only the loop at work is open, and every other loop and stage is a
closed box. The closed boxes are drawn in one of **two arrangements** of the same boxes, chosen by which one draws the
current loop larger in the frame, and chosen again whenever the frame changes size, when the window grows as well as
when it shrinks: **tall** (the loops before the current one stacked above it, the loops after it below; left edges
aligned, arrows leaving and arriving in the same way) and **wide** (the closed boxes in columns at the left and the
right of the current loop, the loop centred, for a wide and low frame, such as an ultra-wide screen). The arrangement
stays through the page's refreshes.

### Hide to the edge

The lower part is two halves, and one of them can be put away at a time, so the other takes the width. Each half has a
hide arrow in its head: a 32 px tool button, `chevron-left` for the overview's half ("Hide the map"), `chevron-right`
for the table's ("Hide stages and tasks"), each at its outer edge (8 px in) and 16 px from the top of its half. A hidden
half becomes an edge column 48 px wide, holding only its name written downward (UI Strong, `muted`) and one button
that brings it back, in the same place as the hide arrow was and with the arrow turned toward the other half
(`chevron-right` for the map, `chevron-left` for the table). The hide and the show buttons are in one place on purpose:
a person who hides a half finds the button to bring it back under the pointer. While a half is hidden, the other has no
hide arrow. The hidden half stays hidden when another run is picked, and is not kept when the page is closed.

### The new map

The full map takes the place of the decide box and the two halves; "Back" (`arrow-left`) returns. It has a bar, a
canvas and, when a box is picked, a detail panel.

**The bar,** left to right: Back, zoom out (`minus`), zoom in (`plus`), **Fit** (`maximize`), "Go to the gate" (`clock`,
only while the run waits at one), one fold-all button, and the scale in Caption `muted` at the right ("125%", tabular).
Fit is a toggle (`aria-pressed`): it is on when the whole map is fitted to the canvas, and a zoom, a drag or a wheel
turn, or "Go to the gate", turns it off. The fold-all is one button, as in the table: "Expand all" when every stage and
loop is closed, "Collapse all" otherwise, and it fits the map again; a single fold keeps the zoom. **Go to the gate**
opens the stage or loop that hides the gate, centres the gate and zooms to 100%. Zoom steps by 1.25 between 10% and
400%; the wheel zooms about the pointer, with shift it pans across, and a second wheel pans; a drag pans and never selects
text; a click on the ground closes the detail.

**The canvas** draws one SVG. A box is a 4 px rounded rectangle on `bg` with its words (name in Mono Strong, the kind and
the state in Caption `muted` below), and its **edge tells the state**: `muted` for to do and skipped (and its name),
`ok` for done, `crit` for failed and interrupted, `accent-text` for the one the run waits at, a dash `4 3` for paused,
a 4 px `text` edge for running, `text` 1.5 px otherwise. A fill is never a state colour. A gate is a diamond; only the
gate the run waits at is filled with `accent`, with "waits for you" over it in `accent-text` in UI Strong. A frame is a dashed
(`6 4`) 6 px rounded frame with no fill, holding its boxes, with the loop's serpent ring at the bottom left. A closed
frame is two boxes, one behind the other, and says its kind and state. A stage is a dotted (`2 4`) column around its
boxes with its name above it. A fold sign is a 20 px square with a `chevron` at the top right of a stage, a loop, a
foreach or a fanout of the top level, with an accessible name ("Collapse `<name>`", "Expand `<name>`"). Arrows are 1.5 px
`muted` with a filled triangle; an implied arrow is dotted `2 4`, and an order arrow 1 px.

**The detail** of a picked box is a 320 px panel of `surface` at the right of the canvas, with a 1 px `border` rule at
its left, a heading, a Close tool button, the box's kind, and its state as a 16 px icon (the run marks' icons below) with
its words. A box takes the page's 2 px `text` focus outline
and presses with Enter or Space.

### Dialogs

A native modal dialog, made once so a refresh does not close an open one: 480 px at most (880 px for the gate's file),
`bg`, a 1 px `text` edge, 4 px corners, 16 px of padding, a title in UI Strong, and its buttons right-aligned. The
backdrop is plain `surface`. The buttons are the page's command buttons (32 px, the button's edge; the confirm turned
over).

### The dashboard's landing page

`ygg dashboard serve` opens on a page of its own (`internal/graphserve/dashboardpage`): the bar with the logo and the runs of
every workspace ("3 running · 12 total", Caption `muted`), then the workspaces, one full-width row each, 720 px wide at
most: the name in UI, the counts in Mono `muted`, and a 16 px chevron, the whole row a link to the workspace's run page
(hover paints it `surface`). `unassigned`, the runs of no workspace, comes last, with the words "the runs of no
workspace". With no workspace the page says how to make one, `ygg dashboard workspace add NAME DIR`. It reads the list every
15 seconds and nothing moves. Its stylesheet keeps the Named Ground Rule: each colour names its ground with `--on`, and
a style test checks each pair in both modes.

### The tab

A run goes on for hours, and the operator follows it from another tab. The tab is where they see it without looking at
the page, so the page says the state of all the runs twice: in the tab's title and in its icon.

**The title** counts, and starts with what needs a person, since a browser cuts a title from the end:
`Failed 1 · Needs you 2 · Ouroboric`. Each part is left out when its count is 0, so with nothing to do the title is
`Ouroboric`. The page sets it each time the list comes. It is one title for all the runs, not one for the run picked.

**The icon** is the favicon with one dot in the centre of the ring, the gap in the middle of the serpent. The
ring keeps its whole shape. There is one dot for all the runs, chosen in this order:

| The runs | The dot |
| --- | --- |
| any run failed, interrupted, unknown or unreadable | `crit` (`logo/favicon-failed.svg`) |
| else any run waits at a gate | `accent` (`logo/favicon-waiting.svg`) |
| else a run finished since the page was last looked at | `ok` (`logo/favicon-done.svg`) |
| else (running, paused, nothing) | no dot: the plain favicon |

"Last looked at" is the moment the page was last hidden or left, kept in `localStorage` (`ygg-graph-looked`); the first
visit has none, so nothing is "since" yet. Each state is a file of its own beside the favicon, and the page sets the
icon's `href` to it (the page's policy loads images from its own folder only, so there is no drawing on a canvas and no
`data:` address). A browser that shows only `favicon.ico` shows no dot, and the title still says it. The plan of a muted dot for paused and unknown runs, and of a dot for each single run, is not what was built.

**The flash.** Recorded in the brand repo as part of logo rule 7 (decided 2026-12-18, `ouroboric/docs/7-branding/identity/logo/README.md`, brand #211): "the dot may flash, and nothing else may move". While the page is in a background tab, it swaps the icon's `href` between the dotted file and the plain `favicon.svg` about once a second (two still drawings; the ring and the snake never move, no file is animated; the rate stays under three a second). The dot is steady while the page is in view, with Motion off in the settings, and when the system asks for reduced motion, which wins. A page that flashes the dot must give the person the Motion switch.

**The trademark.** The favicon is the founder's trademark. The founder agreed on 2026-12-12 that this page may show it
with a state dot. The dot is added in new files beside the favicon, and `favicon.svg` and the other logo files stay as
they are. The light and dark values of each dotted file follow the favicon's own `prefers-color-scheme` rule, because a
browser draws the tab in the system's mode, not the page's. The logo README's rule 7 is said to record the dot; the brand repo is not
in this checkout, so that was not checked here, and the flash is not recorded there.

### Icons

The page uses the brand's icons and no others: Lucide 1.89.0, outline, 2 px stroke on a 24 px canvas, from
`ouroboric/docs/7-branding/identity/icons/`. Sizes come from the brand's 16, 20 and 24 px; the page uses 16 px in a
control and beside UI text, and 20 px for the icon of an empty state. An icon takes the colour of its text, and one
that carries a meaning alone reaches 3:1 against its ground.

| Where | Icon |
| --- | --- |
| Verdict and chip: accepted, refused | `check`, `close` |
| Zoom out, zoom in, Fit | `minus`, `plus`, `maximize` |
| Fold sign of a frame or a stage: open, closed | `minus`, `plus`, 16 px in a 32 px target |
| bar: menu, settings, mode light / dark / system | `menu`, `settings`, `sun`, `moon`, `monitor` (20 px in the 32 px tool button) |
| run list group head | `chevron-down` (turned a quarter when folded) |
| table fold toggle; hide arrows | `chevron-down`, `chevron-right`; `chevron-left`, `chevron-right` |
| fold-all (map and table) | `chevrons-up-down` (expand), `chevrons-down-up` (collapse) |
| full map: back, open the full map, go to the gate | `arrow-left`, `maximize-2`, `clock` |
| decide box and dialogs | `check` (Approve), `x` (Reject, Cancel, Close), `file-text` |
| delete of the picked row, its confirm | `trash` (the brand's `trash.svg`) |
| state in the box detail | `circle`, `play`, `check`, `clock`, `pause`, `triangle-alert`, `x`, `minus` |

An icon-only control has an accessible name (`aria-label`) and a tooltip with the same words, and an icon beside a
visible label is `aria-hidden`. A character never stands in for an icon: no "✓", "×", "+", "−" or "→" in the page's
words. The arrows of the map, the gate's diamond and the serpent are drawings of the map, not icons: they are marks
of the contract's graph (The Line Says the Kind Rule, The Serpent Rule). An icon the brand lacks is requested from the
brand (Asgard's `icons-add`), never drawn here.

### Standing exceptions

Things of this page are outside what the brand's tokens give. The first and the last are recorded and agreed; the two in between are not:

- **The serpent's turn** lasts 700 ms and the brand's motion scale has one duration, 150 ms. The serpent is the one
  thing on the page that moves, and it moves to tell that a run wrote a line, which a 150 ms move cannot say. It stays
  while the brand decides whether the scale gains a longer step (a request to the brand, not a product's own value).
  With reduced motion, and with Motion off in the bar, it never turns.
- **The tab icon's flash.** In a background tab the dot swaps between two still files once a second. The brand records it in logo rule 7 (decided 2026-12-18, brand #211), on the conditions that Motion off and reduced motion hold it steady and the rate stays under three a second (The tab).
- **The Motion switch** is a new-page control; its pill track and round knob are off the brand's shapes (Shapes) and are
  not agreed.
- **The serpent, the gate and the favicon's state dot** are marks the founder agreed on 2026-12-12; they are drawn for
  the page and never cut from the logo files (The Serpent Rule, The tab).

## Do's and Don'ts

<!-- markdownlint-disable-next-line MD026 -->
### Do:

- **Do** take every colour and size from `tokens.css` custom properties. Change the identity, then write the copy
  again with `tokens-copy.sh`.
- **Do** name the ground of each colour with `--on`, and mark a shape fill with `--as: shape`, so the style test
  can check the pair in both modes.
- **Do** tell each state with an icon and a word as well as a colour.
- **Do** use `muted` to make something quieter.
- **Do** keep orange (`accent`) for gates and runs that wait at a gate, with Midnight (`on-accent`) on it.
- **Do** start the tab's title with the run's state in run mode, so a cut title still says it.
- **Do** keep the brand's myth in the names and in the serpent: a loop's return arrow, the run's pulse, a loop's mark.
- **Do** use Inter for the sentences the page says, and Mono for labels, ids, values and what a file holds.
- **Do** use the brand's icons, 16 px beside UI text, with an accessible name on an icon-only control.
- **Do** keep spacing on the brand's scale (8, 12, 16, 24, 32, 48, 64 px), and every control 32 px high at the least,
  value buttons and cues too.
- **Do** keep a live region in the DOM when it is empty: no height, no rule, never `display: none`.
- **Do** tell a run's state with the serpent ring and its words, group the list by what needs the person,
  and sort runs by id so a run that writes does not jump.
- **Do** keep the way back to a hidden half or a folded map where the hide arrow was, so a person finds it
  under the pointer.
- **Do** keep one fold-all button, and Fit as a toggle that turns off when the person zooms or moves.
- **Do** make every control work from the keyboard, and show its focus with the 2 px `text` outline. The ring
  stands outside its control, on the page's ground, so it is `text` on an orange control too (`on-accent` only where the
  ground around the control is orange).

<!-- markdownlint-disable-next-line MD026 -->
### Don't:

- **Don't** edit the page's `tokens.css`. It is generated.
- **Don't** write a hex value, a colour function, a named colour or a font family in the page's stylesheet.
- **Don't** use orange for errors, selection, hover, links or a toggle that is on. Errors use `crit`.
- **Don't** put white text on orange.
- **Don't** use `opacity` between 0 and 1, `filter`, `backdrop-filter` or `mix-blend-mode`.
- **Don't** draw Norse ornament on the page (runes, knotwork, carved textures), and don't cut shapes from the logo
  files.
- **Don't** add a shadow other than `--shadow-overlay` on what floats over the map, and no gradient, glow or
  translucent panel. The neon IDE dark theme is the look this page rejects.
- **Don't** colour YAML or prompt text by syntax.
- **Don't** fill map boxes with a status colour or colour them by kind. Line style and weight tell the kind.
- **Don't** put a character or an emoji in place of an icon ("✓", "×", "+", "−", "→"), mix in another icon set or
  draw an icon of your own.
- **Don't** use a spacing, corner, duration or icon size that is not on the brand's scale.
- **Don't** use Cinzel, Literata or the runes on this page.
- **Don't** draw over the favicon's serpent or animate the favicon: a run's state is a still dot in the ring's
  centre (The tab). The one exception is the page's background-tab flash of the dot, recorded in logo rule 7 (brand #211); nothing else
  about the icon moves.
- **Don't** animate anything but the serpent (The Serpent Rule; the page's switch knob and group chevrons move at
  the brand's 150 ms and stop with Motion off), and never turn it on a timer: it turns only when the
  run writes a new line. `prefers-reduced-motion` turns all motion off, and so does Motion in the bar.
