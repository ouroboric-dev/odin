package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// node is an element of an SVG file: its local name, its attributes by local name, what it holds, and its text.
type node struct {
	name  string
	attrs map[string]string
	kids  []*node
	text  string
}

// readTree reads an SVG file whole into its elements.
func readTree(b []byte) (*node, error) {
	dec := xml.NewDecoder(bytes.NewReader(b))
	dec.Strict = false
	dec.Entity = xml.HTMLEntity
	var root *node
	var stack []*node
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("it is not an SVG file this tool can read: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			n := &node{name: t.Name.Local, attrs: map[string]string{}}
			for _, a := range t.Attr {
				if a.Name.Space == "" || a.Name.Space == "http://www.w3.org/2000/svg" {
					n.attrs[a.Name.Local] = a.Value
				}
			}
			if len(stack) == 0 {
				root = n
			} else {
				p := stack[len(stack)-1]
				p.kids = append(p.kids, n)
			}
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].text += string(t)
			}
		}
	}
	if root == nil || root.name != "svg" {
		return nil, errors.New("it is not an SVG file: it has no <svg> element")
	}
	return root, nil
}

// art is what one drawing gives: its outlines in the page's box, and what the reader should know about it.
type art struct {
	subs  []sub
	notes []string
}

// look is what the page reads of an element's style: the CSS properties a shape's fill depends on.
type look struct {
	fill, fillRule, stroke string
}

var cssRule = regexp.MustCompile(`([^{}]+)\{([^{}]*)\}`)

// classRules reads the class rules of the file's <style> elements, as a drawing tool such as Illustrator writes
// them (".st0{fill:#0B0D12;}"). Rules of any other selector are left out, and the reader is told.
func classRules(root *node, notes *[]string) map[string]map[string]string {
	rules := map[string]map[string]string{}
	other := false
	var walk func(n *node)
	walk = func(n *node) {
		if n.name == "style" {
			for _, m := range cssRule.FindAllStringSubmatch(n.text, -1) {
				decls := declarations(m[2])
				for sel := range strings.SplitSeq(m[1], ",") {
					sel = strings.TrimSpace(sel)
					if strings.HasPrefix(sel, "@") || sel == "" {
						continue
					}
					if len(sel) > 1 && sel[0] == '.' && !strings.ContainsAny(sel[1:], " .:#>[") {
						if rules[sel[1:]] == nil {
							rules[sel[1:]] = map[string]string{}
						}
						for k, v := range decls {
							rules[sel[1:]][k] = v
						}
						continue
					}
					other = true
				}
			}
		}
		for _, k := range n.kids {
			walk(k)
		}
	}
	walk(root)
	if other {
		*notes = append(*notes, "The file's style sheet has rules for more than classes (such as \"path { … }\"): this tool reads only class rules. If a shape went missing or a hole filled in, set its fill on the shape in your drawing tool.")
	}
	return rules
}

// declarations reads "fill: #000; fill-rule: evenodd" into its properties.
func declarations(s string) map[string]string {
	out := map[string]string{}
	for d := range strings.SplitSeq(s, ";") {
		k, v, ok := strings.Cut(d, ":")
		if ok {
			out[strings.TrimSpace(strings.ToLower(k))] = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "!important"))
		}
	}
	return out
}

// box is the page's box a drawing is drawn into: 20 by 20 for the rings, 10 by 8 for the head.
type box struct{ w, h float64 }

// readArt reads a drawing: the filled shapes of the file, carried from its artboard (its viewBox) into the box.
// A shape with no fill, as a stroke the drawing tool has not outlined, cannot be filled by the page, so it is
// refused; what the page cannot draw (text, pictures, clips, see-through) is left out, and the reader is told.
func readArt(b []byte, into box) (art, error) {
	var a art
	root, err := readTree(b)
	if err != nil {
		return a, err
	}
	vb, err := artboard(root)
	if err != nil {
		return a, err
	}
	if want, got := into.w/into.h, vb[2]/vb[3]; math.Abs(got/want-1) > 0.01 {
		return a, fmt.Errorf("its artboard is %s by %s, and it must be %s by %s or the same shape larger (as %s by %s)",
			num(vb[2]), num(vb[3]), num(into.w), num(into.h), num(into.w*10), num(into.h*10))
	}
	toBox := matrix{into.w / vb[2], 0, 0, into.h / vb[3], -vb[0] * into.w / vb[2], -vb[1] * into.h / vb[3]}
	rules := classRules(root, &a.notes)
	told := map[string]bool{}
	tell := func(key, s string) {
		if !told[key] {
			told[key] = true
			a.notes = append(a.notes, s)
		}
	}
	colours := map[string]bool{}
	var strokes int
	var walk func(n *node, m matrix, inherited look) error
	walk = func(n *node, m matrix, inherited look) error {
		props := map[string]string{}
		for _, k := range []string{"fill", "fill-rule", "stroke", "display", "visibility", "opacity", "fill-opacity"} {
			if v, ok := n.attrs[k]; ok {
				props[k] = strings.TrimSpace(v)
			}
		}
		for c := range strings.FieldsSeq(n.attrs["class"]) {
			for k, v := range rules[c] {
				props[k] = v
			}
		}
		for k, v := range declarations(n.attrs["style"]) {
			props[k] = v
		}
		l := inherited
		if v, ok := props["fill"]; ok && v != "inherit" {
			l.fill = v
		}
		if v, ok := props["fill-rule"]; ok && v != "inherit" {
			l.fillRule = v
		}
		if v, ok := props["stroke"]; ok && v != "inherit" {
			l.stroke = v
		}
		if props["display"] == "none" || props["visibility"] == "hidden" {
			return nil
		}
		for _, k := range []string{"opacity", "fill-opacity"} {
			v, ok := props[k]
			if !ok {
				continue
			}
			f, err := strconv.ParseFloat(strings.TrimSuffix(v, "%"), 64)
			if err != nil {
				continue
			}
			if strings.HasSuffix(v, "%") {
				f /= 100
			}
			if f == 0 {
				tell("clear", "A shape that is fully see-through was left out.")
				return nil
			}
			if f < 1 {
				tell("opacity", "The page fills the serpent solid: the drawing's see-through parts are drawn solid.")
			}
		}
		for _, k := range []string{"clip-path", "mask", "filter"} {
			if v := n.attrs[k]; v != "" && v != "none" {
				tell(k, fmt.Sprintf("The drawing's %s was left out: the page draws the shapes whole. If a shape now shows more than it did, cut it in your drawing tool.", k))
			}
		}
		if t := n.attrs["transform"]; t != "" {
			tm, err := parseTransform(t)
			if err != nil {
				return err
			}
			m = m.times(tm)
		}
		switch n.name {
		case "svg":
			if n != root {
				tell("svg", "An <svg> inside the drawing was read as a group: its own artboard was left out.")
			}
		case "g", "a", "switch":
		case "path", "rect", "circle", "ellipse", "polygon", "polyline":
			if l.fill == "none" || l.fill == "transparent" {
				if l.stroke != "" && l.stroke != "none" {
					strokes++
				}
				return nil
			}
			if l.stroke != "" && l.stroke != "none" {
				tell("stroke", "A shape has a stroke as well as a fill. The page fills the shape and draws no stroke: outline the stroke in your drawing tool (\"Outline stroke\", \"Stroke to path\") and join it to the shape, or the serpent comes out thinner than you drew it.")
			}
			subs, err := shape(n)
			if err != nil {
				return err
			}
			if len(subs) == 0 {
				return nil
			}
			colours[strings.ToLower(l.fill)] = true
			a.subs = append(a.subs, clockwise(moved(subs, toBox.times(m)), l.fillRule == "evenodd")...)
			return nil
		case "line":
			tell("line", "A <line> was left out: a line has no area to fill.")
			return nil
		case "text", "image", "use", "foreignObject":
			tell(n.name, fmt.Sprintf("A <%s> was left out: the page draws only shapes. Turn it into a path in your drawing tool (\"Convert to outlines\", \"Object to path\", \"Flatten\").", n.name))
			return nil
		default: // defs, style, metadata, title, clipPath, mask, gradients, an editor's own elements: nothing drawn
			return nil
		}
		for _, k := range n.kids {
			if err := walk(k, m, l); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(root, identity, look{fill: "black"}); err != nil {
		return a, err
	}
	if len(a.subs) == 0 {
		if strokes > 0 {
			return a, errors.New("it holds only strokes, which the page cannot fill. In your drawing tool, outline them (\"Outline stroke\", \"Stroke to path\"), join the parts into one shape, and save again")
		}
		return a, errors.New("it holds no filled shape")
	}
	if strokes > 0 {
		a.notes = append(a.notes, fmt.Sprintf("%d shape(s) with a stroke and no fill were left out: outline them in your drawing tool if they are part of the serpent.", strokes))
	}
	if len(colours) > 1 {
		a.notes = append(a.notes, "The drawing has more than one colour. The page fills the whole serpent in the one colour of the run's state, so the colours were dropped.")
	}
	return a, nil
}

// artboard is the drawing's viewBox (x, y, width, height), or its width and height when it has none.
func artboard(root *node) ([4]float64, error) {
	if vb := root.attrs["viewBox"]; vb != "" {
		sc := &scanner{s: vb}
		v, err := sc.numbers(4)
		if err != nil || !sc.done() || v[2] <= 0 || v[3] <= 0 {
			return [4]float64{}, fmt.Errorf("its viewBox %q cannot be read", vb)
		}
		return [4]float64{v[0], v[1], v[2], v[3]}, nil
	}
	w, errW := length(root.attrs["width"])
	h, errH := length(root.attrs["height"])
	if errW != nil || errH != nil || w <= 0 || h <= 0 {
		return [4]float64{}, errors.New("it has no artboard: give it a viewBox, or a width and a height in pixels (your drawing tool does when you export the artboard or the frame, not a selection)")
	}
	return [4]float64{0, 0, w, h}, nil
}

// length reads a length in user units or pixels.
func length(s string) (float64, error) {
	s = strings.TrimSuffix(strings.TrimSpace(s), "px")
	if s == "" {
		return 0, nil
	}
	return strconv.ParseFloat(s, 64)
}

// shape reads a shape element's outlines, in its own units.
func shape(n *node) ([]sub, error) {
	get := func(k string) (float64, error) {
		v, err := length(n.attrs[k])
		if err != nil {
			return 0, fmt.Errorf("the %s of a <%s> is %q, which this tool cannot read: give it in pixels", k, n.name, n.attrs[k])
		}
		return v, nil
	}
	nums := func(keys ...string) ([]float64, error) {
		out := make([]float64, len(keys))
		for i, k := range keys {
			v, err := get(k)
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	}
	ellipse := func(cx, cy, rx, ry float64) []sub {
		if rx <= 0 || ry <= 0 {
			return nil
		}
		s := sub{{op: 'M', p: []pt{{cx + rx, cy}}}}
		for _, c := range arcToCubics(pt{cx + rx, cy}, rx, ry, 0, false, true, pt{cx - rx, cy}) {
			s = append(s, seg{op: 'C', p: c[:]})
		}
		for _, c := range arcToCubics(pt{cx - rx, cy}, rx, ry, 0, false, true, pt{cx + rx, cy}) {
			s = append(s, seg{op: 'C', p: c[:]})
		}
		return []sub{append(s, seg{op: 'Z'})}
	}
	switch n.name {
	case "path":
		subs, err := parsePath(n.attrs["d"])
		if err != nil {
			return nil, fmt.Errorf("a <path>'s data cannot be read: %w", err)
		}
		return subs, nil
	case "circle":
		v, err := nums("cx", "cy", "r")
		if err != nil {
			return nil, err
		}
		return ellipse(v[0], v[1], v[2], v[2]), nil
	case "ellipse":
		v, err := nums("cx", "cy", "rx", "ry")
		if err != nil {
			return nil, err
		}
		return ellipse(v[0], v[1], v[2], v[3]), nil
	case "rect":
		v, err := nums("x", "y", "width", "height", "rx", "ry")
		if err != nil {
			return nil, err
		}
		x, y, w, h, rx, ry := v[0], v[1], v[2], v[3], v[4], v[5]
		if w <= 0 || h <= 0 {
			return nil, nil
		}
		_, hasRx := n.attrs["rx"]
		_, hasRy := n.attrs["ry"]
		if hasRx && !hasRy {
			ry = rx
		} else if hasRy && !hasRx {
			rx = ry
		}
		rx, ry = math.Min(rx, w/2), math.Min(ry, h/2)
		if rx <= 0 || ry <= 0 {
			return []sub{{{op: 'M', p: []pt{{x, y}}}, {op: 'L', p: []pt{{x + w, y}}}, {op: 'L', p: []pt{{x + w, y + h}}}, {op: 'L', p: []pt{{x, y + h}}}, {op: 'Z'}}}, nil
		}
		d := fmt.Sprintf("M%g,%g H%g A%g,%g 0 0 1 %g,%g V%g A%g,%g 0 0 1 %g,%g H%g A%g,%g 0 0 1 %g,%g V%g A%g,%g 0 0 1 %g,%g Z",
			x+rx, y, x+w-rx, rx, ry, x+w, y+ry, y+h-ry, rx, ry, x+w-rx, y+h, x+rx, rx, ry, x, y+h-ry, y+ry, rx, ry, x+rx, y)
		return parsePath(d)
	case "polygon", "polyline":
		sc := &scanner{s: n.attrs["points"]}
		var s sub
		for !sc.done() {
			v, err := sc.numbers(2)
			if err != nil {
				return nil, fmt.Errorf("a <%s>'s points cannot be read: %w", n.name, err)
			}
			op := byte('L')
			if len(s) == 0 {
				op = 'M'
			}
			s = append(s, seg{op: op, p: []pt{{v[0], v[1]}}})
		}
		if len(s) < 2 {
			return nil, nil
		}
		if n.name == "polygon" {
			s = append(s, seg{op: 'Z'})
		}
		return []sub{s}, nil
	}
	return nil, nil
}

// bounds is the least box that holds the outlines, curves and all.
func bounds(subs []sub) (lo, hi pt) {
	lo, hi = pt{math.Inf(1), math.Inf(1)}, pt{math.Inf(-1), math.Inf(-1)}
	for _, s := range subs {
		for _, p := range flat(s) {
			lo = pt{math.Min(lo.x, p.x), math.Min(lo.y, p.y)}
			hi = pt{math.Max(hi.x, p.x), math.Max(hi.y, p.y)}
		}
	}
	return lo, hi
}

// steps counts the steps of the outlines: how much the page must draw.
func steps(subs []sub) int {
	n := 0
	for _, s := range subs {
		n += len(s)
	}
	return n
}

// spanAt is the lowest and highest y of the outlines' points within 0.05 of x.
func spanAt(subs []sub, x float64) (lo, hi float64) {
	lo, hi = math.Inf(1), math.Inf(-1)
	for _, s := range subs {
		for _, p := range flat(s) {
			if math.Abs(p.x-x) <= 0.05 {
				lo, hi = math.Min(lo, p.y), math.Max(hi, p.y)
			}
		}
	}
	return lo, hi
}
