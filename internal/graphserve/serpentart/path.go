package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// pt is a point of a drawing.
type pt struct{ x, y float64 }

// seg is one step of a shape's outline, its end the last of p: a move (M), a line (L), a cubic curve (C, two
// control points first), a quadratic one (Q, one control point first), or the close (Z, no points). Every other
// command of SVG path data is written as one of these.
type seg struct {
	op byte
	p  []pt
}

// sub is one closed or open outline: it starts with an M.
type sub []seg

// end is where a step leaves the pen; a close leaves it where the outline started, which the caller knows.
func (s seg) end() pt { return s.p[len(s.p)-1] }

// ---- Reading path data

// scanner reads the numbers and flags of path data.
type scanner struct {
	s   string
	pos int
}

func (sc *scanner) skip() {
	for sc.pos < len(sc.s) && strings.IndexByte(" \t\r\n,", sc.s[sc.pos]) >= 0 {
		sc.pos++
	}
}

func (sc *scanner) done() bool { sc.skip(); return sc.pos >= len(sc.s) }

func (sc *scanner) atNumber() bool {
	sc.skip()
	return sc.pos < len(sc.s) && strings.IndexByte("+-.0123456789", sc.s[sc.pos]) >= 0
}

func (sc *scanner) number() (float64, error) {
	sc.skip()
	start, i := sc.pos, sc.pos
	if i < len(sc.s) && (sc.s[i] == '+' || sc.s[i] == '-') {
		i++
	}
	digits, dot := 0, false
	for i < len(sc.s) {
		c := sc.s[i]
		if c >= '0' && c <= '9' {
			digits++
		} else if c == '.' && !dot {
			dot = true
		} else {
			break
		}
		i++
	}
	if digits == 0 {
		return 0, fmt.Errorf("a number was expected at %q", clip(sc.s[start:]))
	}
	if i < len(sc.s) && (sc.s[i] == 'e' || sc.s[i] == 'E') {
		j := i + 1
		if j < len(sc.s) && (sc.s[j] == '+' || sc.s[j] == '-') {
			j++
		}
		if j < len(sc.s) && sc.s[j] >= '0' && sc.s[j] <= '9' {
			for j < len(sc.s) && sc.s[j] >= '0' && sc.s[j] <= '9' {
				j++
			}
			i = j
		}
	}
	sc.pos = i
	return strconv.ParseFloat(sc.s[start:i], 64)
}

// flag reads an arc's flag, which may stand against the next number with no space ("a1 1 0 01 5 5").
func (sc *scanner) flag() (bool, error) {
	sc.skip()
	if sc.pos < len(sc.s) && (sc.s[sc.pos] == '0' || sc.s[sc.pos] == '1') {
		sc.pos++
		return sc.s[sc.pos-1] == '1', nil
	}
	return false, fmt.Errorf("an arc's flag (0 or 1) was expected at %q", clip(sc.s[sc.pos:]))
}

func (sc *scanner) numbers(n int) ([]float64, error) {
	out := make([]float64, n)
	for i := range out {
		v, err := sc.number()
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

func clip(s string) string {
	if len(s) > 20 {
		return s[:20] + "…"
	}
	return s
}

// parsePath reads SVG path data into outlines of M, L, C, Q and Z, every point absolute.
func parsePath(d string) ([]sub, error) {
	sc := &scanner{s: d}
	var subs []sub
	var cur, start, lastCtrl pt
	var lastOp byte
	cmd := byte(0)
	open := false // a drawing step after a Z starts a new outline where the closed one started
	add := func(s seg) {
		if s.op != 'M' && !open {
			subs = append(subs, sub{{op: 'M', p: []pt{start}}})
			open = true
		}
		subs[len(subs)-1] = append(subs[len(subs)-1], s)
	}
	for !sc.done() {
		c := sc.s[sc.pos]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			cmd = c
			sc.pos++
		} else if cmd == 0 {
			return nil, fmt.Errorf("path data has a number with no command before it at %q", clip(sc.s[sc.pos:]))
		}
		rel := cmd >= 'a'
		at := func(x, y float64) pt {
			if rel {
				return pt{cur.x + x, cur.y + y}
			}
			return pt{x, y}
		}
		up := cmd &^ 0x20
		if len(subs) == 0 && up != 'M' {
			return nil, fmt.Errorf("path data must start with a move (M), not %q", string(cmd))
		}
		switch up {
		case 'Z':
			if open {
				add(seg{op: 'Z'})
			}
			cur, open = start, false
			lastOp, cmd = 'Z', 0 // a number right after a close has no command
			continue
		case 'M':
			v, err := sc.numbers(2)
			if err != nil {
				return nil, err
			}
			cur = at(v[0], v[1])
			start = cur
			subs = append(subs, sub{{op: 'M', p: []pt{cur}}})
			open = true
			if rel { // more pairs after a move are lines
				cmd = 'l'
			} else {
				cmd = 'L'
			}
			lastOp = 'M'
		case 'L', 'H', 'V':
			var p pt
			switch up {
			case 'L':
				v, err := sc.numbers(2)
				if err != nil {
					return nil, err
				}
				p = at(v[0], v[1])
			case 'H':
				v, err := sc.number()
				if err != nil {
					return nil, err
				}
				p = pt{v, cur.y}
				if rel {
					p.x += cur.x
				}
			case 'V':
				v, err := sc.number()
				if err != nil {
					return nil, err
				}
				p = pt{cur.x, v}
				if rel {
					p.y += cur.y
				}
			}
			add(seg{op: 'L', p: []pt{p}})
			cur, lastOp = p, 'L'
		case 'C', 'S':
			var c1 pt
			if up == 'C' {
				v, err := sc.numbers(2)
				if err != nil {
					return nil, err
				}
				c1 = at(v[0], v[1])
			} else if lastOp == 'C' {
				c1 = pt{2*cur.x - lastCtrl.x, 2*cur.y - lastCtrl.y}
			} else {
				c1 = cur
			}
			v, err := sc.numbers(4)
			if err != nil {
				return nil, err
			}
			c2, p := at(v[0], v[1]), at(v[2], v[3])
			add(seg{op: 'C', p: []pt{c1, c2, p}})
			cur, lastCtrl, lastOp = p, c2, 'C'
		case 'Q', 'T':
			var c1 pt
			if up == 'Q' {
				v, err := sc.numbers(2)
				if err != nil {
					return nil, err
				}
				c1 = at(v[0], v[1])
			} else if lastOp == 'Q' {
				c1 = pt{2*cur.x - lastCtrl.x, 2*cur.y - lastCtrl.y}
			} else {
				c1 = cur
			}
			v, err := sc.numbers(2)
			if err != nil {
				return nil, err
			}
			p := at(v[0], v[1])
			add(seg{op: 'Q', p: []pt{c1, p}})
			cur, lastCtrl, lastOp = p, c1, 'Q'
		case 'A':
			v, err := sc.numbers(3)
			if err != nil {
				return nil, err
			}
			large, err := sc.flag()
			if err != nil {
				return nil, err
			}
			sweep, err := sc.flag()
			if err != nil {
				return nil, err
			}
			e, err := sc.numbers(2)
			if err != nil {
				return nil, err
			}
			p := at(e[0], e[1])
			for _, c := range arcToCubics(cur, v[0], v[1], v[2], large, sweep, p) {
				add(seg{op: 'C', p: c[:]})
			}
			cur, lastOp = p, 'A'
		default:
			return nil, fmt.Errorf("path data has a command this tool does not know: %q", string(cmd))
		}
		if !sc.atNumber() && !sc.done() {
			c := sc.s[sc.pos]
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
				return nil, fmt.Errorf("path data has %q where a command or a number belongs", clip(sc.s[sc.pos:]))
			}
		}
	}
	return subs, nil
}

// arcToCubics writes an elliptical arc as cubic curves of a quarter turn or less (SVG 1.1, appendix F.6).
func arcToCubics(p0 pt, rx, ry, phiDeg float64, large, sweep bool, p1 pt) [][3]pt {
	if p0 == p1 {
		return nil
	}
	rx, ry = math.Abs(rx), math.Abs(ry)
	if rx == 0 || ry == 0 {
		return [][3]pt{{p0, p1, p1}}
	}
	phi := phiDeg * math.Pi / 180
	cos, sin := math.Cos(phi), math.Sin(phi)
	dx2, dy2 := (p0.x-p1.x)/2, (p0.y-p1.y)/2
	x1, y1 := cos*dx2+sin*dy2, -sin*dx2+cos*dy2
	if l := x1*x1/(rx*rx) + y1*y1/(ry*ry); l > 1 {
		rx, ry = rx*math.Sqrt(l), ry*math.Sqrt(l)
	}
	num := rx*rx*ry*ry - rx*rx*y1*y1 - ry*ry*x1*x1
	den := rx*rx*y1*y1 + ry*ry*x1*x1
	k := math.Sqrt(math.Max(0, num/den))
	if large == sweep {
		k = -k
	}
	cxp, cyp := k*rx*y1/ry, -k*ry*x1/rx
	cx := cos*cxp - sin*cyp + (p0.x+p1.x)/2
	cy := sin*cxp + cos*cyp + (p0.y+p1.y)/2
	angle := func(ux, uy, vx, vy float64) float64 { return math.Atan2(ux*vy-uy*vx, ux*vx+uy*vy) }
	ux, uy := (x1-cxp)/rx, (y1-cyp)/ry
	vx, vy := (-x1-cxp)/rx, (-y1-cyp)/ry
	theta := angle(1, 0, ux, uy)
	delta := angle(ux, uy, vx, vy)
	if !sweep && delta > 0 {
		delta -= 2 * math.Pi
	} else if sweep && delta < 0 {
		delta += 2 * math.Pi
	}
	n := max(1, int(math.Ceil(math.Abs(delta)/(math.Pi/2)-1e-9)))
	step := delta / float64(n)
	t := 4.0 / 3 * math.Tan(step/4)
	on := func(u, v float64) pt { return pt{cx + rx*u*cos - ry*v*sin, cy + rx*u*sin + ry*v*cos} }
	out := make([][3]pt, n)
	for i := range n {
		a1 := theta + float64(i)*step
		a2 := a1 + step
		c1 := on(math.Cos(a1)-t*math.Sin(a1), math.Sin(a1)+t*math.Cos(a1))
		c2 := on(math.Cos(a2)+t*math.Sin(a2), math.Sin(a2)-t*math.Cos(a2))
		out[i] = [3]pt{c1, c2, on(math.Cos(a2), math.Sin(a2))}
	}
	out[n-1][2] = p1
	return out
}

// ---- Transforms

// matrix is an affine transform as SVG writes it: x' = a x + c y + e, y' = b x + d y + f.
type matrix struct{ a, b, c, d, e, f float64 }

var identity = matrix{1, 0, 0, 1, 0, 0}

// times is m applied after n: n first.
func (m matrix) times(n matrix) matrix {
	return matrix{
		m.a*n.a + m.c*n.b, m.b*n.a + m.d*n.b,
		m.a*n.c + m.c*n.d, m.b*n.c + m.d*n.d,
		m.a*n.e + m.c*n.f + m.e, m.b*n.e + m.d*n.f + m.f,
	}
}

func (m matrix) apply(p pt) pt { return pt{m.a*p.x + m.c*p.y + m.e, m.b*p.x + m.d*p.y + m.f} }

// parseTransform reads a transform attribute: matrix, translate, scale, rotate, skewX and skewY, in any number.
func parseTransform(s string) (matrix, error) {
	m := identity
	rest := strings.TrimSpace(s)
	for rest != "" {
		open := strings.IndexByte(rest, '(')
		shut := strings.IndexByte(rest, ')')
		if open < 0 || shut < open {
			return m, fmt.Errorf("a transform this tool cannot read: %q", clip(s))
		}
		name := strings.TrimSpace(strings.Trim(rest[:open], " ,"))
		sc := &scanner{s: rest[open+1 : shut]}
		var v []float64
		for !sc.done() {
			n, err := sc.number()
			if err != nil {
				return m, fmt.Errorf("a transform this tool cannot read: %q", clip(s))
			}
			v = append(v, n)
		}
		arg := func(i int, def float64) float64 {
			if i < len(v) {
				return v[i]
			}
			return def
		}
		var t matrix
		switch name {
		case "matrix":
			if len(v) != 6 {
				return m, fmt.Errorf("matrix() takes six numbers: %q", clip(s))
			}
			t = matrix{v[0], v[1], v[2], v[3], v[4], v[5]}
		case "translate":
			t = matrix{1, 0, 0, 1, arg(0, 0), arg(1, 0)}
		case "scale":
			sx := arg(0, 1)
			t = matrix{sx, 0, 0, arg(1, sx), 0, 0}
		case "rotate":
			r := arg(0, 0) * math.Pi / 180
			cx, cy := arg(1, 0), arg(2, 0)
			t = matrix{1, 0, 0, 1, cx, cy}.times(matrix{math.Cos(r), math.Sin(r), -math.Sin(r), math.Cos(r), 0, 0}).times(matrix{1, 0, 0, 1, -cx, -cy})
		case "skewX":
			t = matrix{1, 0, math.Tan(arg(0, 0) * math.Pi / 180), 1, 0, 0}
		case "skewY":
			t = matrix{1, math.Tan(arg(0, 0) * math.Pi / 180), 0, 1, 0, 0}
		default:
			return m, fmt.Errorf("a transform this tool does not know: %q", name)
		}
		m = m.times(t)
		rest = strings.TrimSpace(strings.TrimLeft(rest[shut+1:], " ,"))
	}
	return m, nil
}

// moved is the outlines with every point carried by m.
func moved(subs []sub, m matrix) []sub {
	out := make([]sub, len(subs))
	for i, s := range subs {
		out[i] = make(sub, len(s))
		for j, g := range s {
			p := make([]pt, len(g.p))
			for k, q := range g.p {
				p[k] = m.apply(q)
			}
			out[i][j] = seg{op: g.op, p: p}
		}
	}
	return out
}

// ---- Which way an outline runs

// flat is an outline as a polygon: each curve stood for by points along it.
func flat(s sub) []pt {
	var out []pt
	var cur pt
	for _, g := range s {
		switch g.op {
		case 'M', 'L':
			cur = g.p[0]
			out = append(out, cur)
		case 'C':
			for i := 1; i <= 8; i++ {
				t := float64(i) / 8
				u := 1 - t
				out = append(out, pt{
					u*u*u*cur.x + 3*u*u*t*g.p[0].x + 3*u*t*t*g.p[1].x + t*t*t*g.p[2].x,
					u*u*u*cur.y + 3*u*u*t*g.p[0].y + 3*u*t*t*g.p[1].y + t*t*t*g.p[2].y,
				})
			}
			cur = g.p[2]
		case 'Q':
			for i := 1; i <= 6; i++ {
				t := float64(i) / 6
				u := 1 - t
				out = append(out, pt{u*u*cur.x + 2*u*t*g.p[0].x + t*t*g.p[1].x, u*u*cur.y + 2*u*t*g.p[0].y + t*t*g.p[1].y})
			}
			cur = g.p[1]
		}
	}
	return out
}

// area is a polygon's area with its sign: more than 0 when it runs clockwise on the screen, where y grows down.
func area(p []pt) float64 {
	sum := 0.0
	for i, a := range p {
		b := p[(i+1)%len(p)]
		sum += a.x*b.y - b.x*a.y
	}
	return sum / 2
}

// inside says whether q is inside the polygon p (even-odd).
func inside(q pt, p []pt) bool {
	in := false
	for i, a := range p {
		b := p[(i+1)%len(p)]
		if (a.y > q.y) != (b.y > q.y) && q.x < (b.x-a.x)*(q.y-a.y)/(b.y-a.y)+a.x {
			in = !in
		}
	}
	return in
}

// reversed is the outline run the other way: the same shape, from where it started.
func reversed(s sub) sub {
	closed := s[len(s)-1].op == 'Z'
	steps := s[1:]
	if closed {
		steps = steps[:len(steps)-1]
	}
	from := s[0].p[0]
	if len(steps) == 0 {
		return s
	}
	last := steps[len(steps)-1].end()
	out := sub{}
	if closed {
		out = append(out, seg{op: 'M', p: []pt{from}})
		if last != from {
			out = append(out, seg{op: 'L', p: []pt{last}})
		}
	} else {
		out = append(out, seg{op: 'M', p: []pt{last}})
	}
	for i := len(steps) - 1; i >= 0; i-- {
		start := from
		if i > 0 {
			start = steps[i-1].end()
		}
		switch g := steps[i]; g.op {
		case 'L':
			out = append(out, seg{op: 'L', p: []pt{start}})
		case 'C':
			out = append(out, seg{op: 'C', p: []pt{g.p[1], g.p[0], start}})
		case 'Q':
			out = append(out, seg{op: 'Q', p: []pt{g.p[0], start}})
		}
	}
	if closed {
		out = append(out, seg{op: 'Z'})
	}
	return out
}

// clockwise turns a shape's outlines so that the page, which fills by the nonzero rule, fills the shape as the
// drawing tool did, and so that shapes laid over each other add up when they are written as one path. Each outer
// outline is made to run clockwise, and each hole the other way. A drawing filled by the even-odd rule has its
// holes found by how many of its outlines hold them; one filled by the nonzero rule is turned whole when it runs
// the other way.
func clockwise(subs []sub, evenOdd bool) []sub {
	polys := make([][]pt, len(subs))
	total := 0.0
	for i, s := range subs {
		polys[i] = flat(s)
		total += area(polys[i])
	}
	out := make([]sub, len(subs))
	for i, s := range subs {
		out[i] = s
		if len(polys[i]) < 3 {
			continue
		}
		if !evenOdd {
			if total < 0 {
				out[i] = reversed(s)
			}
			continue
		}
		depth := 0
		for j, other := range polys {
			if j != i && len(other) >= 3 && inside(polys[i][0], other) {
				depth++
			}
		}
		if (area(polys[i]) > 0) != (depth%2 == 0) {
			out[i] = reversed(s)
		}
	}
	return out
}

// ---- Writing path data

// num writes a number to two places, with no trailing zeros: a hundredth of the serpent's square of 20 is less
// than a tenth of a pixel at any size the page draws it.
func num(v float64) string {
	v = math.Round(v*100) / 100
	if v == 0 {
		v = 0 // no "-0"
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func pair(p pt) string { return num(p.x) + "," + num(p.y) }

// write writes outlines as path data in the manner of page.js: "M x,y L x,y C x,y x,y x,y Q x,y x,y Z".
func write(subs []sub) string {
	var b strings.Builder
	for _, s := range subs {
		for _, g := range s {
			if b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteByte(g.op)
			for i, p := range g.p {
				if i > 0 {
					b.WriteByte(' ')
				}
				b.WriteString(pair(p))
			}
		}
	}
	return b.String()
}
