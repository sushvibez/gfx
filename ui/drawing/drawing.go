// Package drawing shows flat drawings made of lines, arcs and texts on layers,
// such as those of drawing programs and cutting machines, in a workbench tab:
// layers to switch on and off, sizes, picking, measuring, pan and zoom. It
// changes nothing.
//
// The program reads the file and gives a Drawing:
//
//	workbench.FileTool(drawing.Viewer(drawing.Options{Name: "drawing", Exts: []string{".cut"}, Read: read}))
//
// Coordinates are float64, x to the right and y up.
package drawing

import (
	"math"

	"github.com/sushvibez/gfx/ui"
)

// Point is a place or a direction.
type Point struct{ X, Y float64 }

func (a Point) add(b Point) Point     { return Point{a.X + b.X, a.Y + b.Y} }
func (a Point) sub(b Point) Point     { return Point{a.X - b.X, a.Y - b.Y} }
func (a Point) mul(k float64) Point   { return Point{a.X * k, a.Y * k} }
func (a Point) dot(b Point) float64   { return a.X*b.X + a.Y*b.Y }
func (a Point) cross(b Point) float64 { return a.X*b.Y - a.Y*b.X }
func (a Point) len() float64          { return math.Hypot(a.X, a.Y) }
func (a Point) dist(b Point) float64  { return a.sub(b).len() }

// Box is an area; one with X1 < X0 is empty.
type Box struct{ X0, Y0, X1, Y1 float64 }

// NoBox is the empty box that others are joined to.
var NoBox = Box{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}

func (b Box) Empty() bool   { return b.X1 < b.X0 || b.Y1 < b.Y0 }
func (b Box) W() float64    { return b.X1 - b.X0 }
func (b Box) H() float64    { return b.Y1 - b.Y0 }
func (b Box) center() Point { return Point{(b.X0 + b.X1) / 2, (b.Y0 + b.Y1) / 2} }

func (b Box) With(p Point) Box {
	return Box{min(b.X0, p.X), min(b.Y0, p.Y), max(b.X1, p.X), max(b.Y1, p.Y)}
}

func (b Box) Union(o Box) Box {
	return Box{min(b.X0, o.X0), min(b.Y0, o.Y0), max(b.X1, o.X1), max(b.Y1, o.Y1)}
}

// away is how far a point is from the box, 0 inside.
func (b Box) away(p Point) float64 {
	return math.Hypot(max(b.X0-p.X, 0, p.X-b.X1), max(b.Y0-p.Y, 0, p.Y-b.Y1))
}

// apart is how far two boxes are from each other.
func (b Box) apart(o Box) float64 {
	return math.Hypot(max(b.X0-o.X1, 0, o.X0-b.X1), max(b.Y0-o.Y1, 0, o.Y0-b.Y1))
}

type curveKind uint8

const (
	lineKind curveKind = iota
	arcKind
	chainKind
	dotKind
)

// Curve is a piece of a Shape: see Line, Arc, Chain and Dot.
type Curve struct {
	kind curveKind
	n    [5]float64 // a line's ends; an arc's centre, radius, start and sweep
	pts  []Point    // a chain's
}

func Line(a, b Point) Curve { return Curve{kind: lineKind, n: [5]float64{a.X, a.Y, b.X, b.Y}} }

// Arc turns about c from the angle start through sweep, in radians and
// counter-clockwise when positive. A sweep of 2π is a circle.
func Arc(c Point, radius, start, sweep float64) Curve {
	if sweep < 0 {
		start, sweep = start+sweep, -sweep
	}
	return Curve{kind: arcKind, n: [5]float64{c.X, c.Y, radius, math.Mod(start, 2*math.Pi), min(sweep, 2*math.Pi)}}
}

// Chain is a free curve, given as points close to each other. What is
// measured on it is said to be about right.
func Chain(pts []Point) Curve { return Curve{kind: chainKind, pts: pts} }

// Dot is a place without a size.
func Dot(p Point) Curve { return Curve{kind: dotKind, n: [5]float64{p.X, p.Y, p.X, p.Y}} }

func (c *Curve) a() Point     { return Point{c.n[0], c.n[1]} }
func (c *Curve) b() Point     { return Point{c.n[2], c.n[3]} }
func (c *Curve) r() float64   { return c.n[2] }
func (c *Curve) whole() bool  { return c.kind == arcKind && c.n[4] >= 2*math.Pi*(1-1e-12) }
func (c *Curve) about() bool  { return c.kind == chainKind }
func (c *Curve) round() bool  { return c.kind == arcKind }
func (c *Curve) finite() bool { return c.each(func(p Point) bool { return ok(p.X) && ok(p.Y) }) }

// ok is false for what is too large, and for NaN.
func ok(v float64) bool { return math.Abs(v) < 1e15 }

// turn is the way from an angle to another, counter-clockwise, 0 to 2π.
func turn(from, to float64) float64 {
	t := math.Mod(to-from, 2*math.Pi)
	if t < 0 {
		t += 2 * math.Pi
	}
	return t
}

// each gives the curve's own points, and an arc's numbers as points.
func (c *Curve) each(f func(Point) bool) bool {
	if c.kind == chainKind {
		for _, p := range c.pts {
			if !f(p) {
				return false
			}
		}
		return len(c.pts) > 0
	}
	return f(c.a()) && f(c.b()) && ok(c.n[4])
}

// at is a place on an arc.
func (c *Curve) at(angle float64) Point {
	sin, cos := math.Sincos(angle)
	return Point{c.n[0] + c.n[2]*cos, c.n[1] + c.n[2]*sin}
}

// ends are where the curve begins and ends; the same place twice for a circle.
func (c *Curve) ends() (Point, Point) {
	switch c.kind {
	case arcKind:
		return c.at(c.n[3]), c.at(c.n[3] + c.n[4])
	case chainKind:
		return c.pts[0], c.pts[len(c.pts)-1]
	}
	return c.a(), c.b()
}

// box is the area the curve covers.
func (c *Curve) box() Box {
	a, b := c.ends()
	box := NoBox.With(a).With(b)
	switch c.kind {
	case arcKind:
		for i := range 4 {
			if q := float64(i) * math.Pi / 2; turn(c.n[3], q) <= c.n[4] {
				box = box.With(c.at(q))
			}
		}
	case chainKind:
		for _, p := range c.pts {
			box = box.With(p)
		}
	}
	return box
}

func (c *Curve) length() float64 {
	switch c.kind {
	case arcKind:
		return c.n[2] * c.n[4]
	case chainKind:
		sum := 0.0
		for i := 1; i < len(c.pts); i++ {
			sum += c.pts[i].dist(c.pts[i-1])
		}
		return sum
	}
	return c.a().dist(c.b())
}

// middle is half way along the curve.
func (c *Curve) middle() Point {
	switch c.kind {
	case arcKind:
		return c.at(c.n[3] + c.n[4]/2)
	case chainKind:
		left := c.length() / 2
		for i := 1; i < len(c.pts); i++ {
			d := c.pts[i].dist(c.pts[i-1])
			if d >= left && d > 0 {
				return c.pts[i-1].add(c.pts[i].sub(c.pts[i-1]).mul(left / d))
			}
			left -= d
		}
		return c.pts[len(c.pts)-1]
	}
	return c.a().add(c.b()).mul(0.5)
}

func onLine(a, b, p Point) Point {
	d := b.sub(a)
	n := d.dot(d)
	if n == 0 {
		return a
	}
	return a.add(d.mul(min(max(p.sub(a).dot(d)/n, 0), 1)))
}

// nearest is the place on the curve that is closest to p.
func (c *Curve) nearest(p Point) Point {
	switch c.kind {
	case arcKind:
		d := p.sub(c.a())
		if t := turn(c.n[3], math.Atan2(d.Y, d.X)); d != (Point{}) && t <= c.n[4] {
			return c.at(c.n[3] + t)
		}
		a, b := c.ends()
		if p.dist(b) < p.dist(a) {
			return b
		}
		return a
	case chainKind:
		best := c.pts[0]
		dist := p.dist(best)
		for i := 1; i < len(c.pts); i++ {
			q := onLine(c.pts[i-1], c.pts[i], p)
			if d := p.dist(q); d < dist {
				best, dist = q, d
			}
		}
		return best
	}
	return onLine(c.a(), c.b(), p)
}

// meet gives places where two lines or arcs cross. Lines on top of each
// other give none: their ends are near enough.
func meet(a, b *Curve) (out []Point) {
	if a.kind == arcKind && b.kind != arcKind {
		a, b = b, a
	}
	on := func(c *Curve, p Point) bool {
		d := p.sub(c.a())
		return turn(c.n[3], math.Atan2(d.Y, d.X)) <= c.n[4]
	}
	switch {
	case a.kind != arcKind && b.kind != arcKind:
		u, v, w := a.b().sub(a.a()), b.b().sub(b.a()), b.a().sub(a.a())
		n := u.cross(v)
		if s, t := w.cross(v)/n, w.cross(u)/n; n != 0 && s >= 0 && s <= 1 && t >= 0 && t <= 1 {
			out = append(out, a.a().add(u.mul(s)))
		}
	case a.kind != arcKind: // and b is an arc
		u, w := a.b().sub(a.a()), a.a().sub(b.a())
		uu, uw := u.dot(u), u.dot(w)
		root := uw*uw - uu*(w.dot(w)-b.r()*b.r())
		if uu == 0 || root < 0 {
			return nil
		}
		for _, s := range [2]float64{-1, 1} {
			if t := (-uw + s*math.Sqrt(root)) / uu; t >= 0 && t <= 1 {
				if p := a.a().add(u.mul(t)); on(b, p) {
					out = append(out, p)
				}
			}
		}
	default:
		d := b.a().sub(a.a())
		n := d.len()
		if n == 0 || n > a.r()+b.r() || n < math.Abs(a.r()-b.r()) {
			return nil
		}
		x := (n*n + a.r()*a.r() - b.r()*b.r()) / (2 * n)
		h := math.Sqrt(max(a.r()*a.r()-x*x, 0))
		u := d.mul(1 / n)
		for _, s := range [2]float64{-h, h} {
			if p := a.a().add(u.mul(x)).add(Point{-u.Y, u.X}.mul(s)); on(a, p) && on(b, p) {
				out = append(out, p)
			}
		}
	}
	return out
}

// between is the shortest way between two curves.
func between(a, b *Curve) (p, q Point) {
	if b.kind == chainKind && a.kind != chainKind {
		q, p = between(b, a)
		return p, q
	}
	dist := math.Inf(1)
	take := func(x, y Point) {
		if d := x.dist(y); d < dist {
			p, q, dist = x, y, d
		}
	}
	if a.kind == chainKind {
		box := b.box()
		for i := 1; i < len(a.pts); i++ {
			l := Line(a.pts[i-1], a.pts[i])
			if l.box().apart(box) < dist {
				take(between(b, &l))
			}
		}
		if len(a.pts) == 1 {
			take(b.nearest(a.pts[0]), a.pts[0])
		}
		return q, p // they were taken the other way round
	}
	for _, x := range meet(a, b) {
		return x, x
	}
	a0, a1 := a.ends()
	b0, b1 := b.ends()
	take(a0, b.nearest(a0))
	take(a1, b.nearest(a1))
	take(a.nearest(b0), b0)
	take(a.nearest(b1), b1)
	// Else it is square to both, and goes through the centre of an arc.
	through := func(arc, other *Curve) []Point {
		var on []Point
		if other.kind == arcKind {
			d := other.a().sub(arc.a())
			t := math.Atan2(d.Y, d.X)
			for _, t := range [2]float64{t, t + math.Pi} {
				if turn(arc.n[3], t) <= arc.n[4] {
					on = append(on, arc.at(t))
				}
			}
			return on
		}
		return append(on, arc.nearest(other.nearest(arc.a())))
	}
	if a.kind == arcKind {
		for _, x := range through(a, b) {
			take(x, b.nearest(x))
		}
	}
	if b.kind == arcKind {
		for _, x := range through(b, a) {
			take(a.nearest(x), x)
		}
	}
	return p, q
}

// Layer is a layer of a drawing.
type Layer struct {
	Name  string
	Color ui.RGBA // for its row in the list; without one (A is 0) it is the text's
	// Hidden is how it begins.
	Hidden bool
}

// Shape is something on a layer: a line, a circle, or several curves that
// belong together, such as an outline.
type Shape struct {
	Layer int
	// Color is what it is drawn in; without one (A is 0) it is the colour of
	// texts, which can be read on any ground.
	Color ui.RGBA
	// Dash is an index in Drawing.Dashes.
	Dash   int
	Curves []Curve
	// Filled is for a closed line that is filled in its colour. A Fill is for
	// more than that.
	Filled bool
	// Note is for what is written about the drawing, as the lines of a
	// dimension are: it does not count towards the drawing's size.
	Note bool
}

// Text is a text, with lines between "\n".
type Text struct {
	Layer int
	Color ui.RGBA
	S     string
	At    Point
	// Height is that of a capital letter, Angle counter-clockwise in radians.
	Height, Angle float64
	// Width stretches the letters; 0 is 1.
	Width float64
	// H is where At is in the text: 0 at the left, 1 in the middle, 2 at the
	// right; V: 0 on the first line, 1 at the bottom, 2 in the middle, 3 at
	// the top.
	H, V int
	// Wrap breaks lines longer than this; 0 is never. Fit makes the text as
	// wide as this; 0 is as it comes.
	Wrap, Fit float64
}

// Fact is a line of text about the drawing.
type Fact struct{ Name, Value string }

// Drawing is what is shown. It is not to be changed afterwards.
type Drawing struct {
	Layers []Layer
	Fills  []Fill // the first lies under the others
	Shapes []Shape
	Texts  []Text
	// Dashes are patterns of lengths: positive for a dash, negative for a
	// gap, 0 for a dot. The first is a solid line, whatever it holds.
	Dashes [][]float64
	// Unit follows the lengths: "mm". "" if it is not known; the user can
	// then choose one of Units, which changes nothing but what is written.
	Unit  string
	Units []string
	Facts []Fact
	// Missing says what the file has and the drawing does not, "12 hatches".
	Missing []string
}
