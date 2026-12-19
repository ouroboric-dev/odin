---
title: Drawing the serpent again
status: implemented
date: 2026-12-12
related: [../../DESIGN.md]
style: guide
---

# Drawing the serpent again

The graph editor draws the serpent (DESIGN.md, The Serpent Rule) from three drawings in this folder. This guide says
how to replace them with new ones: draw, save, run one command, look, and put the result in the page.

| File | What it is | Artboard | Where the page shows it |
| --- | --- | --- | --- |
| `open.svg` | The open ring: the head chases the tail, with a gap between them | 20 × 20 | Every state but done: the run's top line at 20 px, a loop's mark on the map at 14 px |
| `closed.svg` | The closed ring: the head bites the tail | 20 × 20 | Done, at the same sizes |
| `head.svg` | The serpent's head, pointing right | 10 × 8 | The end of a loop's return arrow, 10 px long at 100% zoom |

The files here now are the serpent the page draws today. Open them as the start of a new drawing.

## The rules of the drawing

The page needs these rules to draw the serpent. The tool checks most of them and says what to fix.

- **One filled shape, in one colour.** The page fills the shape with the colour of the run's state (orange when a
  person must decide, red when it failed, and so on), so any colour you draw is dropped. Make the drawing black.
- **No strokes.** The page cannot draw a stroke. Before you save, change each stroke into a filled outline:
  "Outline stroke" in Figma, "Stroke to path" in Inkscape, "Outline stroke" in Illustrator. Then join all the parts
  into one shape ("Union").
- **Holes are fine.** You can cut an eye or a gap out of the shape.
- **Keep the artboard's size and shape.** The rings are square (20 × 20), and the head is 10 × 8. You can draw
  larger at the same shape, for example 200 × 200 or 250 × 200, and the tool scales it down. Export the artboard or
  frame, not only the selection, so the file keeps its size.
- **The rings turn about the middle of the artboard (10, 10).** Centre the ring on the artboard, or it wobbles when
  it turns. Fill the artboard, with about one unit free at each edge.
- **Draw it to be seen at 14 px.** On the map, a loop's ring is 14 px wide. Keep the body at least about 3 units
  thick and the gap of the open ring wide (today it is about a sixth of the ring), so the open ring and the closed
  ring look different at that size. Fine detail is lost at 14 px.
- **The serpent moves clockwise.** The head chases the tail clockwise, the direction the ring turns.
- **The head's tip is at the middle of the right edge (10, 4).** The arrow ends at the tip. The line, 1.5 px thick,
  runs into the head at the middle of the left edge, so make the left end about that thick.
- **Draw it new.** Do not cut the serpent from the logo files: the logo is a trademark and is used only as it is.
  Draw in the same style as the logo.

## 1. Draw

You can draw with a drawing tool or with an AI.

### With a drawing tool

Open the file you want to replace (for example `open.svg`) in Figma, Inkscape, Illustrator or Affinity Designer,
and draw over it or next to it. When you are done, delete the old shape. Then export the result as SVG:

- **Figma:** select the frame, then Export > SVG. Do not export a single layer.
- **Inkscape:** File > Save As > Plain SVG. Use Document Properties to keep the page at the artboard's size.
- **Illustrator:** File > Export > Export As > SVG, with "Use Artboards" on.
- **Affinity Designer:** File > Export > SVG, with Area set to the whole document.

### With an AI

Attach the current file and paste this prompt. Change the description to say what you want.

```text
Draw a new version of the attached SVG. It is the open serpent ring of a software tool's interface: an ouroboros
whose head chases its tail clockwise, with a clear gap between head and tail of about a sixth of the ring.
<Describe what you want: the head's shape, how the tail thins, the style.>

Rules for the file:
- viewBox="0 0 20 20", width="200" height="200".
- One <path> element only, filled black (fill="#000000"), with no stroke, no transform, no clip-path, no text,
  no gradient, no style sheet.
- The ring is centred on (10, 10) and fills the box, with about 1 unit free at each edge.
- The body is at least about 3 units thick: it is drawn 14 pixels wide on screen.
- Holes, such as an eye, are cut out of the same path.
```

For the closed ring, say that the head bites the tail and the ring has no gap. For the head, say: "a serpent's head
pointing right, used as an arrowhead; viewBox 0 0 10 8; its tip touches the middle of the right edge (10, 4); its
left end, at the middle of the left edge, is about 1.5 units thick, where a line runs into it."

## 2. Save

Save the file in this folder, with the name of the file it replaces: `open.svg`, `closed.svg` or `head.svg`.
You can replace one, two or all three. From Windows, the folder is at
`\\wsl.localhost\<your distro>\<the repository>\docs\serpent`. The tool prints this path when it runs.

## 3. Run the tool

In a terminal in the repository, run:

```sh
go run ./internal/graphserve/serpentart
```

The tool reads the three drawings and checks each one. It then writes `preview.html` in this folder and prints the
lines for the page. It changes no file of the page.

For each drawing, it prints one of these:

- **✓ read, and nothing to tell:** the drawing is good.
- **✓ read. To look at:** the tool can use the drawing, but something may not look the way you want. Each line says
  what and why. Fix the drawing if you agree, or continue.
- **✗:** the tool cannot use the drawing. The line says what to change. Fix it, save, and run the tool again.

## 4. Look at the preview

Ctrl+click the `file://` link the tool prints, or open `preview.html` in this folder. In both light and dark, the
preview shows:

- **Now** (the serpent the page draws today) and **Yours** (the drawings in this folder), one above the other.
- The run's top line at 20 px and the map's loop marks at 14 px, in each state's colour.
- The head on an arrow at 100%, next to the triangle that every other arrow ends in.
- Each drawing large, with its artboard and its middle shown.

Click **Turn** to turn every ring once, as the page does when a run writes. If a ring wobbles as it turns, its middle
is not at the middle of the artboard.

Look at the small sizes first, because that is where people see the serpent. When you change a drawing, run the
tool again and reload the preview.

## 5. Put it in the page

When you like what you see, put the three lines the tool printed into `internal/graphserve/serpentart/serpent.js`, in place
of the three lines in `var SERPENT = {` that start the same way (`open:`, `closed:` and `head:`). The preview has the
same lines, with a **Copy** button. If you prefer, ask Claude: "put the serpent in docs/serpent into the page".

Then run the tests:

```sh
go test ./internal/graphserve/...
```

A test checks that the page draws the drawings in this folder. If you change a drawing and do not paste its lines
into page.js (or the opposite), that test fails, and its message says what to do.

To see the serpent in the real editor, run `ygg graph` on a project that has a run.

## 6. Save the change in git

Commit the new SVG files and page.js together. If the serpent's look changed in a way that DESIGN.md describes
(see "How it is drawn" in The Serpent Rule, for example a new eye or a different head), change that text in the same
commit.

## Changes the tool does not make

The tool only replaces the drawings. These changes need code. Ask a developer or Claude, and give them this list:

- **A head of a different length.** The head's box is 10 × 8. A longer or shorter head needs `SERPENT_HEAD` in
  page.js and the head's box in `drawings` in `internal/graphserve/serpentart/main.go` (and `head.svg`'s artboard)
  changed together. The height (8) is the height of every arrowhead.
- **A ring of a different size on the page.** The rings are 20 px in the top line (`SERPENT_BOX`) and 14 px on the
  map (`SERPENT_MARK`, which fits the 16 px padding under an open loop). DESIGN.md records why.
- **More than one colour, or a serpent that is not filled.** The Serpent Rule says the serpent has one colour, the
  colour of the state, and the page's contrast checks expect a filled shape. This is a design decision. Change
  DESIGN.md first.
- **A different turn.** The turn's length, easing and direction are in page.js (`SERPENT_TURN`, `SERPENT_EASE`,
  `turnOnce`) and in DESIGN.md.

## If something goes wrong

| What you see | What to do |
| --- | --- |
| "it holds only strokes" | Change the strokes into outlines in your drawing tool ("Outline stroke", "Stroke to path"), join them, and save again. |
| "its artboard is … and it must be …" | Make the artboard square (rings) or 10 × 8 in shape (head), and export the artboard, not the selection. |
| "it has no artboard" | Export the artboard or frame. A file exported from a selection does not keep a size. |
| "A \<text\> was left out" | Change the text into outlines ("Convert to outlines", "Object to path"). |
| A hole is filled in the preview | Join the shape and its hole into one path in your drawing tool ("Combine" or "Exclude"). |
| "run this from inside the odin repository" | Open the terminal in the repository folder, then run the command again. |
| `go: command not found` | Go is not installed. Ask Claude to run the tool for you. |
