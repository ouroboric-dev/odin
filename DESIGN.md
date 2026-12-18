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
  top-bar:
    backgroundColor: "{colors.bg}"
    textColor: "{colors.text}"
    height: "72px"
    padding: "12px"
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
    rounded: "{rounded.md}"
    padding: "12px"
    width: "320px"
  edge-cue:
    backgroundColor: "{colors.bg}"
    textColor: "{colors.text}"
    typography: "{typography.ui}"
    rounded: "{rounded.button}"
    padding: "0 8px"
    height: "32px"
  waiting-band:
    backgroundColor: "{colors.accent}"
    textColor: "{colors.on-accent}"
    typography: "{typography.ui-strong}"
    padding: "8px 16px"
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
---

# Design System: Graph editor

Scope: the page that `ygg graph` serves. A new page is being built from this file and its sidecar
(`.impeccable/design.json`); the current page (`internal/graphserve/page`) stays only for comparison and reference,
and is thrown away when the new one replaces it. Where this file and the current page disagree, this file wins. The UI
review page of `ygg review` and the terminal output of `ygg` are not in scope. PRODUCT.md says who uses the page and
why.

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
- Flat surfaces. Only what floats over the map (the legend and the cues at its edges) takes the brand's overlay
  shadow; there is no translucency and there are no gradients.
- Two faces: Inter for the page's own sentences, JetBrains Mono for the interface and for what the files hold.
- Brand icons only, from Lucide, never a character in place of one.
- Glyph, word and colour tell each status, so the colour is never alone.
- Dark and light modes are equal. Each colour pair passes WCAG AA in both.

## Colors

Midnight neutrals with a single accent: the brand's palette, used with care, at full strength. The values are the
brand's (the front matter, and `## Brand: Ouroboric` below); this table says what each token does on this page.

| Token | Role on this page |
| --- | --- |
| `bg` | The page, the map, the legend, the verdict. The ground of each control, and of the commands on the waiting band. |
| `surface` | The two side panels: packs and runs, and the file. |
| `border` | Dividers between regions and table rules. Decoration only. |
| `text` | Words, an agent's edge, the focus outline, the edge of a picked box, a toggle that is on. |
| `muted` | Captions, versions, paths, line numbers, a control's edge, a step's edge, frames, arrows. |
| `accent` | The gate diamond where a person decides or will, the badge of a run mark that waits at a gate (on the map and in the tasks table), and the waiting band of a run that waits at one. |
| `accent-text` | The words of a run mark that waits, and the status of the task that waits in the tasks table. |
| `on-accent` | The icon on the waiting badge, the words of the waiting band, and the focus outline on it. |
| `ok` | "accepted" in the verdict and its chip, and the sign of a run that is done. |
| `warn` | A running run with no new event for 10 minutes or more, in its top line. |
| `crit` | "refused" in the verdict and its chip, a pack's error, a failed or interrupted run mark, a problem notice. |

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
waits at one: the gate's diamond on the map, the badge of a waiting run mark, and the waiting band of the run's top
lines (Components, The run's top lines). In a run, a gate that a person has decided is no longer such a place: it is
an outline diamond in `text`, and one the run skipped an outline in `muted`. Only the gate that waits and the gates
still to come keep the orange fill (agreed with the founder on 2026-12-12). It is never an error, a selection, a
hover or a link. A toggle that is on uses `text` and `bg` turned
over, not orange. Text on orange is Midnight, never white.

**The Named Ground Rule.** Each rule in the page's stylesheet that sets a colour also names the ground under it with
`--on: var(--token)`. A fill that paints a shape and not letters also says `--as: shape`. A style test (the current
page's is `style_test.go`) computes the WCAG ratio of each pair from `tokens.css` in both modes. It requires 4.5:1 for text and 3:1 for a shape that carries meaning. A pair that does not pass does not ship.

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
(Cinzel, Literata and the runes) are not used here, and the page sets no size above the 14 px of `ui`. A style test
refuses any font family other than `var(--font-body)`, `var(--font-ui)` or `var(--font-mono)`. `font-synthesis: none`
is set, so the browser never makes a fake bold or italic.

### Hierarchy

- **UI Strong** (`ui-strong`, JetBrains Mono 800, 0.875rem/14 px, 1.45): the title, section headings (`h1`, `h2` are
  this size, not larger), the part names of the verdict, a run's id and state, the kind words on the map, legend
  names.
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

### Named Rules

**The File Speaks Mono Rule.** The interface and the files share one family now, so the voice is told apart by place
and by role. Inter is the page's voice, and it is always a sentence: a refusal, a help line, a note, a `.remark` that
says "factory.yaml defines no role named reviewer". Mono is for labels, ids, values and paths, and for the text of a
file, which lives in the file panel and in the value cells of the fields and the run tables, on its own ground
(`surface`, or a row of the grid). A sentence is never set in mono, and a file's text is never set in Inter. A value
must show which of the two said it: the file or the page.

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

Spacing comes from the brand's scale of 8, 12, 16, 24, 32, 48 and 64 px, and has no 4 px step: 8 between items in
a group, 12 inside regions, 16 at the edges of a region, 24 between sections of a panel. The map has its own grid,
which uses the same steps: 176 × 48 boxes, 32 px between siblings, 16 px inside a frame with a 24 px caption above,
16 px between lanes of arrows. A pointer target is 32 px high at the least, 44 px on a touch screen; this page is made
for a desktop browser, so it uses 32.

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

The page is flat, and a region is told from the next by a ground change (`bg` or `surface`) and a 1 px `border` rule.
It has no card, so it has no `--shadow-card`. It has no translucency, no blur and no gradient.

What floats takes the brand's overlay: the legend and the cues at the map's edges lie over the map, so each keeps
its 1 px `muted` edge (the brand asks a floating thing for a border) and takes `--shadow-overlay`. The legend sits over the top left corner of the map, on `bg`. While it is open, the
map adds padding of the legend's width at its left, so the start of the map is not under it. A cue at an edge is a
small control on `bg`, 8 px in from the edge it names (Components, The map: the edges).

On the map, depth is drawn as lines, not as light, and the map takes no shadow. A closed frame or a closed stage is
two boxes, one 8 px behind the other, to say "there is more inside". A `.ground` patch of `bg` goes behind each box and
each label, so an arrow that passes under it does not cross the words.

**Shadow Vocabulary:** `--shadow-overlay` for the legend and the edge cues, and nothing else. Do not add another.

## Shapes

Corners come from the brand's three steps and have one meaning each: 2 px for the run badge (`sm`), 4 px for controls,
the legend and map boxes (`button`, `md`), and 6 px for frames and closed frames (`lg`). Nothing is a pill and nothing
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

- **Shape:** 4 px corners (`button`), a 1 px `muted` edge, 32 px high, `0 12px` padding, UI type. An icon beside the
  label is 16 px, 8 px from it.
- **Color:** `text` on `bg`, also inside the panels.
- **Hover:** the edge turns to `text`. Nothing else changes.
- **On** (`aria-pressed` or `aria-expanded` is true, the chosen mode, the text the file panel shows): the colours
  turn over, with `bg` on a `text` fill.
- **Focus:** a 2 px solid `text` outline, 2 px out. Inside the side panels it is 2 px in, except on the panel's text
  buttons.
- The page has no disabled state. A control that does not apply is hidden.

### Value buttons

A value in the fields or in a run table that does something: open a prompt, pick a node, pick a task. It has the
button's edge and hover, 32 px high (the brand's floor for a pointer), `0 8px` padding, in Mono, so it reads as the
value itself. A `.remark` button uses Body (Inter 300). A picked task turns over, as a toggle that is on does.

### Mode switch, realm picker and Motion

The mode is a `radiogroup` of three labels: Light, Dark, System. The radio is hidden, and its label is drawn as a button
and takes the focus outline. The realm picker is a native `select` with the button's style. Its help line is its
`aria-describedby`, and it sits under the bar. Motion, after the mode, is a toggle button (`aria-pressed`), pressed by
default: off, the serpent never turns, and a turn under way stops. The page keeps the choice as it keeps the mode, and a
system that asks for less motion stops the turn whatever the button says.

### Side panels

`surface` ground, a 1 px `border` rule toward `main`. The packs panel lists one full-width button for each pack: id
in Mono Strong, version in `muted`, a note or an error in Body under it. The current pack has a 3 px `text` edge
at its left. The file panel has a row of text buttons (Graph file, the prompt, The run) over a path line and the
lines. Each line has a right-aligned `muted` number. Graph file lines do not wrap, so a page line is a file line.
Prompt and gate text wrap under their number. The lines of the picked node get `bg` and a 3 px `text` edge at the
left. Each line keeps room for that edge, so nothing moves when it is marked.

### Fields

What is picked: the id, the kind and the lines in a heading, the sentence of the kind under it, then a two-column
grid of rows. The key is in caption, the value in Mono as JSON, and the sentence that says what the key does is in
Body, `muted`, under the value (max 80ch). Rows under a key are indented behind a 1 px `border` rule.

### Verdict

Two lines, Contract and This machine. Each has an icon (`check` or `close`, 16 px), the part name in UI Strong, and a state word in
`ok` or `crit`. A refusal follows in the words of the check that made it, indented 24 px, and keeps its line breaks. The
page changes only two things in those words: a path inside the pack's folder is written from it (`graph.yaml`, not
its whole path), and `node <id>` of a node of the pack is a value button that picks the node. Under the refusal, "To
fix it:" and a sentence, for the refusals of odin's own checks that the page knows (a role or a check that is not
defined, a node with no repo, a grader with no sandbox, a key the pack's schema does not know or misses); for any other
refusal the page adds nothing. The verdict is `aria-live` and is never `display: none`.

**The chip.** Out of run mode, the verdict also stands in the bar, after the pack's name: a button with the button's
edge, an icon and two or three words, "Accepted" with `check`, "Refused by the contract" or "Refused on this machine"
with `close`, in `ok` or `crit` on `bg`. A press gives the verdict the focus and brings it into view. A run's pack has no chip: the run
checked it when it started.

### Run tables

A caption in UI Strong, heads in caption `muted`, a 1 px `border` rule under each row. Values keep their line breaks
and wrap at any letter, so a long path never makes the panel scroll sideways.

The run's text has, in this order: the gate that waits, Running now, Tasks, Gates and the items of each fanout. In
Tasks, the task whose gate the run waits at says "waiting for you", not "running", in `accent-text` and UI Strong,
after the waiting badge of the map (16 px), and does not wrap. Picking a task shows it on the map: the page picks the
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
words: the outcome of a run that is done, "Finished at 12:04:31. 6 gates approved, 1 sent back. 2 of 2 tasks done."
with a `check` icon in `ok` and the words in UI Strong; the sentence of the state; what changed since the operator last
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

1. `Waiting for you at <gate>.` in UI Strong, and "Read the gate's file", a 32 px button (`text` on `bg`) that opens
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
outline is 2.86:1 on `accent` in dark mode. Each command is in Mono, `text` on a patch of `bg` with 4 px corners, 32 px high, and one click selects all of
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
The ring and the snake never move. The dot may flash while the page is in a background tab: the page swaps the
icon's `href` between the dotted file and the plain `favicon.svg` about once a second, and each file is a still
drawing. The dot is steady in view, with Motion off in the settings, and when the system asks for reduced motion, which
wins (the logo README's rule 7 records the exception, decided 2026-12-18). A browser that shows only `favicon.ico` shows no dot, and the title still says the state.

**The trademark.** The favicon is the founder's trademark. The founder agreed on 2026-12-12 that this page may show
it with a state dot. The dot is added in new files beside the favicon, and `favicon.svg` and the other logo files stay
as they are. The logo's own rules record this exception (`ouroboric/docs/7-branding/identity/logo/README.md`,
rule 7).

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
| Edge cue | `chevron-left`, `chevron-right`, `chevron-down` (turned for up) |
| The file panel's tabs | `file-text` |
| Run marks | `circle`, `minus`, `play`, `check`, `pause`, `close`, `alert`, `clock` (Run marks) |
| Mode: light, dark | `sun`, `moon` |

An icon-only control has an accessible name (`aria-label`) and a tooltip with the same words, and an icon beside a
visible label is `aria-hidden`. A character never stands in for an icon: no "✓", "×", "+", "−" or "→" in the page's
words. The arrows of the map, the gate's diamond and the serpent are drawings of the map, not icons: they are marks
of the contract's graph (The Line Says the Kind Rule, The Serpent Rule). An icon the brand lacks is requested from the
brand (Asgard's `icons-add`), never drawn here.

### Standing exceptions

Two things of this page are outside what the brand's tokens give, each recorded and agreed:

- **The serpent's turn** lasts 700 ms and the brand's motion scale has one duration, 150 ms. The serpent is the one
  thing on the page that moves, and it moves to tell that a run wrote a line, which a 150 ms move cannot say. It stays
  while the brand decides whether the scale gains a longer step (a request to the brand, not a product's own value).
  With reduced motion, and with Motion off in the bar, it never turns.
- **The serpent, the gate and the favicon's state dot** are marks the founder agreed on 2026-12-12; they are drawn for
  the page and never cut from the logo files (The Serpent Rule, The tab).

### The map (signature component)

One SVG, drawn from the layout of the contract's graph. A box is 176 × 48 with an `INSET` of 12 px. It holds two
lines: the id (Mono) and the kind or role (caption `muted`). A frame of the top level has a fold sign, a 16 px
`plus` or `minus` icon (Components, Icons). A closed frame is 176 × 64 and says what it holds ("7 nodes: 1 loop, 4 gates").
Controls above the map: Legend at the left, zoom −, +, Fit, the level toggle, "Go to the gate" in a run, and the
scale in the middle, File at the right. You drag to move the map, and the wheel zooms. The map hides its scrollbars,
so cues at its edges say what lies past them.

**The edges.** A map is larger than its area more often than not, and it opens at its start, at 100%. At each edge
past which a box of the map lies, all or in part, a cue says how many: `3 more` beside an arrow that points past the
edge, and to a screen reader "3 more boxes to the right". The boxes counted are those the operator reads: nodes,
gates, closed frames and stages, and the boxes inside an open frame, not the open frame around them. A press moves the
map that way by three quarters of what is seen, at once. The cue is a control: the button's edge and hover, 32 px high
as a value button is, since it lies over the map, `0 8px` padding, UI type, `text` on `bg`, with its `muted` edge and
`--shadow-overlay`. Its arrow is a 16 px `chevron-left`, `chevron-right` or `chevron-down` icon, turned for up. It stands in the middle of its edge, 8 px in; with the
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

**Run marks.** In run mode, each box gets a 16 px brand icon and the words of its state, time and note in caption.
Icon, word and colour each tell the state:

| State | Icon | Colour |
| --- | --- | --- |
| to do | `circle` | `muted` |
| skipped | `minus` | `muted` |
| running | `play` | `text` |
| done | `check` | `text` |
| paused | `pause` | `text` |
| failed | `close` | `crit` |
| interrupted | `alert` | `crit` |
| waiting at a gate | `clock`, in `on-accent` on an `accent` badge (2 px corners) | words in `accent-text` |

A loop's mark is the serpent ring in place of the icon, filled in the colour of its state (`accent` itself while it
waits, with no badge), and closed when the loop is done (The Serpent Rule). On a loop the ring does not tell to do,
running, paused and skipped apart: its colour and its words do, and the words are never cut.

**Focus and picked.** Focus is the page's 2 px `text` outline, 2 px off the box's shape. Picked is a 4 px `text`
edge. Both can show on one box.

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
- **Do** say at each edge of the map what lies past it, since the map shows no scrollbar.
- **Do** make every control work from the keyboard, and show its focus with the 2 px `text` outline (`on-accent` on
  the waiting band).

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
  centre (The tab).
- **Don't** animate anything but the serpent (The Serpent Rule), and never turn it on a timer: it turns only when the
  run writes a new line. `prefers-reduced-motion` turns all motion off, and so does Motion in the bar.
