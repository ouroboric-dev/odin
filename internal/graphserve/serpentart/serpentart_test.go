package main

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The page draws the serpent of docs/serpent: a drawing changed there and not pasted into page.js, or the other way,
// fails here, with what to do (docs/serpent/serpent.md).
func TestThePageDrawsTheSerpentOfDocsSerpent(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	js, err := os.ReadFile(filepath.Join(root, pageJS))
	if err != nil {
		t.Fatal(err)
	}
	now := pageSerpent(string(js))
	for _, dr := range drawings {
		d, _, err := convertFile(filepath.Join(root, artDir, dr.name+".svg"), dr)
		if err != nil {
			t.Fatalf("%s.svg: %v", dr.name, err)
		}
		if now[dr.name] == "" {
			t.Fatalf("page.js has no %s: line in var SERPENT, which this tool reads", dr.name)
		}
		if d != now[dr.name] {
			t.Errorf("page.js does not draw docs/serpent/%s.svg: run go run ./internal/graphserve/serpentart and paste the lines it prints into page.js (docs/serpent/serpent.md)", dr.name)
		}
	}
}

// Path data reads to the same outline however a tool writes it: relative or absolute, with or without the short
// forms, with numbers run together.
func TestPathDataReadsAsAToolWritesIt(t *testing.T) {
	cases := map[string]struct{ d, want string }{
		"absolute":                 {"M1,1 L5,1 L5,5 Z", "M1,1 L5,1 L5,5 Z"},
		"relative":                 {"m1 1 l4 0 0 4z", "M1,1 L5,1 L5,5 Z"},
		"lines after a move":       {"M1 1 5 1 5 5Z", "M1,1 L5,1 L5,5 Z"},
		"across and down":          {"M1 1H5V5h-4z", "M1,1 L5,1 L5,5 L1,5 Z"},
		"numbers run together":     {"M.5.5L-1-1e1", "M0.5,0.5 L-1,-10"},
		"a smooth curve":           {"M0 0C1 0 2 1 2 2S3 4 4 4", "M0,0 C1,0 2,1 2,2 C2,3 3,4 4,4"},
		"a smooth quadratic curve": {"M0 0Q1 0 2 2T4 4", "M0,0 Q1,0 2,2 Q3,4 4,4"},
		"drawing on after a close": {"M1 1L5 1L5 5ZL1 5Z", "M1,1 L5,1 L5,5 Z M1,1 L1,5 Z"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			subs, err := parsePath(c.d)
			if err != nil {
				t.Fatal(err)
			}
			if got := write(subs); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
	for _, bad := range []string{"L1 1", "M1", "M1 1 Z 3 3", "M1 1 X 2 2", "M0 0 A1 1 0 2 1 2 2"} {
		if _, err := parsePath(bad); err == nil {
			t.Errorf("%q was read, and it is not path data", bad)
		}
	}
}

// An arc is written as curves that keep to the ellipse, with its flags run together as Inkscape writes them.
func TestArcsKeepToTheirCircle(t *testing.T) {
	subs, err := parsePath("M0,10 a10,10 0 01 20,0")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range flat(subs[0]) {
		if r := math.Hypot(p.x-10, p.y-10); math.Abs(r-10) > 0.01 {
			t.Fatalf("a point of the arc is %v from its centre, and the radius is 10", r)
		}
		if p.y > 10.001 {
			t.Fatalf("the arc with sweep 1 from left to right goes over the top, and %v is under", p)
		}
	}
	if end := subs[0][len(subs[0])-1].end(); end != (pt{20, 10}) {
		t.Errorf("the arc ends at %v, want 20,10", end)
	}
}

func TestTransformsCarryThePoints(t *testing.T) {
	cases := map[string]pt{
		"translate(10 20)":                  {11, 22},
		"scale(2)":                          {2, 4},
		"scale(2, 3)":                       {2, 6},
		"rotate(90)":                        {-2, 1},
		"rotate(180 1 2)":                   {1, 2},
		"matrix(1 0 0 1 5 5)":               {6, 7},
		"translate(10,0) scale(-1,1)":       {9, 2},
		"skewX(45)":                         {3, 2},
		"translate(1) , rotate(0) scale(1)": {2, 2},
	}
	for s, want := range cases {
		m, err := parseTransform(s)
		if err != nil {
			t.Fatalf("%s: %v", s, err)
		}
		if got := m.apply(pt{1, 2}); math.Abs(got.x-want.x) > 1e-9 || math.Abs(got.y-want.y) > 1e-9 {
			t.Errorf("%s carries 1,2 to %v, want %v", s, got, want)
		}
	}
	if _, err := parseTransform("perspective(3)"); err == nil {
		t.Error("a transform SVG does not have was read")
	}
}

// Files as Figma, Inkscape and Illustrator write them read into one filled shape in the page's box, and the reader is
// told what was left out. testdata holds a file in the manner of each.
func TestDrawingsReadAsTheirToolsWriteThem(t *testing.T) {
	ring := drawing{"open", box{20, 20}, ""}
	cases := map[string]struct {
		into  drawing
		notes []string // words each note holds, in order
	}{
		"figma.svg":       {ring, []string{"clip-path was left out", "more than one colour"}},
		"inkscape.svg":    {ring, nil},
		"illustrator.svg": {drawing{"head", box{10, 8}, ""}, []string{"<line> was left out"}},
		"evenodd.svg":     {ring, nil},
	}
	for file, c := range cases {
		t.Run(file, func(t *testing.T) {
			b, err := os.ReadFile(filepath.Join("testdata", file))
			if err != nil {
				t.Fatal(err)
			}
			d, notes, err := convert(b, c.into)
			if err != nil {
				t.Fatal(err)
			}
			if len(notes) != len(c.notes) {
				t.Fatalf("notes %q, want %d", notes, len(c.notes))
			}
			for i, n := range c.notes {
				if !strings.Contains(notes[i], n) {
					t.Errorf("note %q does not say %q", notes[i], n)
				}
			}
			subs, err := parsePath(d)
			if err != nil {
				t.Fatalf("the path data written does not read back: %v", err)
			}
			lo, hi := bounds(subs)
			if lo.x < -0.05 || lo.y < -0.05 || hi.x > c.into.into.w+0.05 || hi.y > c.into.into.h+0.05 {
				t.Errorf("the drawing is %v to %v, outside its box %v", lo, hi, c.into.into)
			}
		})
	}
}

// A hole the even-odd rule leaves runs the other way from what holds it, so the page, which fills by the nonzero
// rule, leaves it too: evenodd.svg is a disc in a ring, each outline drawn the same way round.
func TestHolesStayHoles(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "evenodd.svg"))
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := convert(b, drawing{"open", box{20, 20}, ""})
	if err != nil {
		t.Fatal(err)
	}
	subs, err := parsePath(d)
	if err != nil {
		t.Fatal(err)
	}
	var signs []bool
	for _, s := range subs {
		signs = append(signs, area(flat(s)) > 0)
	}
	if want := []bool{true, false, true}; len(signs) != 3 || signs[0] != want[0] || signs[1] != want[1] || signs[2] != want[2] {
		t.Errorf("the ring, its hole and the disc in it run clockwise %v, want %v", signs, want)
	}
	// Shapes laid over each other all run clockwise, so they add up and leave no hole where they meet, also one a
	// transform mirrors.
	b = []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20"><path d="M2 2 L2 12 L12 12 L12 2 Z"/><path d="M8 8 L18 8 L18 18 L8 18 Z"/><path transform="scale(-1 1) translate(-20 0)" d="M1 15 L5 15 L5 19 L1 19 Z"/></svg>`)
	d, _, err = convert(b, drawing{"open", box{20, 20}, ""})
	if err != nil {
		t.Fatal(err)
	}
	subs, _ = parsePath(d)
	for i, s := range subs {
		if area(flat(s)) <= 0 {
			t.Errorf("shape %d runs the other way: where it meets another, the page leaves a hole", i)
		}
	}
}

// What the page cannot draw is refused, with what to do in the drawing tool.
func TestDrawingsThePageCannotDrawAreRefused(t *testing.T) {
	stroke, err := os.ReadFile(filepath.Join("testdata", "stroke.svg"))
	if err != nil {
		t.Fatal(err)
	}
	ring := drawing{"open", box{20, 20}, ""}
	cases := map[string]struct {
		svg  string
		into drawing
		says string
	}{
		"only strokes":             {string(stroke), ring, "Outline stroke"},
		"a wide artboard":          {`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 30 20"><circle cx="10" cy="10" r="7"/></svg>`, ring, "must be 20 by 20"},
		"a square head":            {`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20"><circle cx="10" cy="10" r="7"/></svg>`, drawing{"head", box{10, 8}, ""}, "must be 10 by 8"},
		"no artboard":              {`<svg xmlns="http://www.w3.org/2000/svg"><circle cx="10" cy="10" r="7"/></svg>`, ring, "no artboard"},
		"nothing filled":           {`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20"><text>S</text></svg>`, ring, "no filled shape"},
		"not an SVG":               {`<html><body></body></html>`, ring, "not an SVG"},
		"path data it cannot read": {`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20"><path d="M1 1 X"/></svg>`, ring, "cannot be read"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, err := convert([]byte(c.svg), c.into)
			if err == nil || !strings.Contains(err.Error(), c.says) {
				t.Errorf("got %v, want an error that says %q", err, c.says)
			}
		})
	}
	if _, _, err := convertFile(filepath.Join("testdata", "none.svg"), ring); err == nil || !strings.Contains(err.Error(), "save your drawing there") {
		t.Errorf("a drawing that is not there: got %v", err)
	}
}

// A drawing the page can draw, but not as it means to, is drawn, and the reader is told where to look.
func TestDrawingsThatDoNotSitAsThePageNeedsAreTold(t *testing.T) {
	cases := map[string]struct {
		svg  string
		into drawing
		says string
	}{
		"a small ring":             {`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20"><circle cx="10" cy="10" r="5"/></svg>`, drawing{"open", box{20, 20}, ""}, "fills only 10 of the 20"},
		"a ring off the middle":    {`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20"><circle cx="8" cy="12" r="8"/></svg>`, drawing{"open", box{20, 20}, ""}, "wobble"},
		"a ring past its edge":     {`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20"><circle cx="10" cy="10" r="11"/></svg>`, drawing{"open", box{20, 20}, ""}, "outside its artboard"},
		"a head short of the edge": {`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 8"><path d="M0 3 L8 3 L8 5 L0 5 Z"/></svg>`, drawing{"head", box{10, 8}, ""}, "does not reach the right edge"},
		"a head off the line":      {`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 8"><path d="M0 3 L10 0 L0 5 Z"/></svg>`, drawing{"head", box{10, 8}, ""}, "not at the middle of the right edge"},
		"a head off the left edge": {`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 8"><path d="M2 3 L10 4 L2 5 Z"/></svg>`, drawing{"head", box{10, 8}, ""}, "does not start at the left edge"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, notes, err := convert([]byte(c.svg), c.into)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(strings.Join(notes, "\n"), c.says) {
				t.Errorf("notes %q do not say %q", notes, c.says)
			}
		})
	}
}

// The preview shows both themes, the page's serpent beside the drawings, and the lines for page.js.
func TestThePreviewShowsBothThemesAndTheLines(t *testing.T) {
	tokens, err := os.ReadFile(filepath.Join("..", "..", "..", tokensCSS))
	if err != nil {
		t.Fatal(err)
	}
	now := map[string]string{"open": "M1,1 L2,2 Z", "closed": "M3,3 L4,4 Z", "head": "M0,3 L10,4 L0,5 Z"}
	yours := map[string]string{"open": "M5,5 L6,6 Z", "closed": "M3,3 L4,4 Z", "head": "M0,3 L10,4 L0,5 Z"}
	page := string(previewPage(now, yours, []string{"open.svg: a note"}, string(tokens)))
	for _, want := range []string{">Light<", ">Dark<", "--bg:#FFFFFF", "--bg:#0B0D12", `d="M1,1 L2,2 Z"`, `d="M5,5 L6,6 Z"`, "open: &#39;M5,5 L6,6 Z&#39;", "open.svg: a note"} {
		if !strings.Contains(page, want) {
			t.Errorf("the preview does not hold %q", want)
		}
	}
	if same := string(previewPage(now, now, nil, string(tokens))); !strings.Contains(same, "nothing to paste") || strings.Contains(same, "<textarea") {
		t.Error("the preview of the page's own serpent offers lines to paste")
	}
}
