package drawing

import (
	"math"
	"slices"

	"github.com/sushvibez/gfx/ui"
)

// Fill is an area in one colour, or hatched with rows of lines. It lies under
// every shape and every text, and can't be picked.
type Fill struct {
	Layer int
	Color ui.RGBA // as a Shape's
	// Loops are the closed lines around it, each as its curves one after the
	// other. An area within another one is a hole, one within that is filled
	// again, and so on. A gap in a loop is closed with a straight line.
	Loops [][]Curve
	// Rows are the lines of a hatch. Without any the area is filled.
	Rows []Rows
	// Faint lets a filled area be seen through, so that lines of the same
	// colour can be told from it.
	Faint bool
	// Note is as a Shape's.
	Note bool
}

// Rows are parallel lines without an end. The first goes through At in the
// direction Dir, each other one is Step from the one before it. Dash is an
// index in Drawing.Dashes; it begins at At, and at the same place of every row.
type Rows struct {
	At, Dir, Step Point
	Dash          int
}

const (
	// maxFillPrims is how many forms all fills of a drawing may come to, and
	// maxRowPrims how many one hatch may: that many lines are as good as a
	// filled area.
	maxFillPrims = 1 << 20
	maxRowPrims  = 100_000
	// maxFillWork is how many steps are taken to fill areas, and maxCuts how
	// often the lines of hatches are cut, in a whole drawing.
	maxFillWork = 1 << 26
	maxCuts     = 4 << 20
	maxSplits   = 24
)

// filler makes the forms of fills, within its bounds.
type filler struct {
	prims, work, cuts int // that are left
}

// ring is a loop as points, without the first one again at the end.
func ring(loop []Curve, flat float64) (out []Point) {
	for i := range loop {
		pts := loop[i].points(flat)
		if len(pts) == 0 {
			continue
		}
		a, b := pts[0], pts[len(pts)-1]
		switch {
		case len(out) > 0:
			if last := out[len(out)-1]; last.dist(b) < last.dist(a) {
				slices.Reverse(pts)
			}
		case i+1 < len(loop):
			// The first one is turned such that the second follows it.
			p, q := loop[i+1].ends()
			if min(a.dist(p), a.dist(q)) < min(b.dist(p), b.dist(q)) {
				slices.Reverse(pts)
			}
		}
		for _, p := range pts {
			if len(out) == 0 || out[len(out)-1] != p {
				out = append(out, p)
			}
		}
	}
	return out
}

// points are places along the curve, such that the lines between them are not
// farther from it than flat.
func (c *Curve) points(flat float64) []Point {
	switch c.kind {
	case chainKind:
		return slices.Clone(c.pts)
	case arcKind:
		n := 8.0
		if flat > 0 {
			n = math.Ceil(c.n[4] * math.Sqrt(math.Abs(c.r())/(8*flat)))
		}
		k := int(min(max(n, 4), 2000))
		out := make([]Point, 0, k+1)
		for i := range k + 1 {
			out = append(out, c.at(c.n[3]+c.n[4]*float64(i)/float64(k)))
		}
		return out
	}
	return []Point{c.a(), c.b()}
}

// side is an edge of an area, from its lower to its upper end, and the part
// of the area to the right of it that is not handed out yet.
type side struct {
	a, b   Point
	lo, hi float64 // x at the ends of the band that is looked at

	right    *side // nil if there is none
	from, to float64
}

func (s *side) x(y float64) float64 {
	switch y {
	case s.a.Y:
		return s.a.X
	case s.b.Y:
		return s.b.X
	}
	return s.a.X + (s.b.X-s.a.X)*((y-s.a.Y)/(s.b.Y-s.a.Y))
}

// trapezoid is a part of an area between two heights.
type trapezoid struct{ y0, y1, l0, r0, l1, r1 float64 }

// trapezoids cuts an area into parts that touch and do not overlap. It is
// false if that is too much work.
func (f *filler) trapezoids(rings [][]Point, put func(trapezoid)) bool {
	var all []*side
	var ys []float64
	box := NoBox
	for _, r := range rings {
		for i, a := range r {
			b := r[(i+1)%len(r)]
			box = box.With(a)
			ys = append(ys, a.Y)
			if a.Y > b.Y {
				a, b = b, a
			}
			if a.Y < b.Y {
				all = append(all, &side{a: a, b: b})
			}
		}
	}
	if f.work -= len(all); f.work < 0 {
		return false
	}
	slices.Sort(ys)
	ys = slices.Compact(ys)
	slices.SortFunc(all, func(a, b *side) int {
		if a.a.Y != b.a.Y {
			if a.a.Y < b.a.Y {
				return -1
			}
			return 1
		}
		return 0
	})
	eps := 1e-12 * (box.W() + math.Abs(box.X0) + math.Abs(box.X1))
	done := func(s *side) {
		if s.right != nil {
			put(trapezoid{s.from, s.to, s.x(s.from), s.right.x(s.from), s.x(s.to), s.right.x(s.to)})
			s.right = nil
		}
	}
	var now []*side // those that reach through the band, from left to right
	var band func(y0, y1 float64, depth int) bool
	band = func(y0, y1 float64, depth int) bool {
		for i, s := range now {
			s.lo, s.hi = s.x(y0), s.x(y1)
			j := i
			for ; j > 0 && now[j-1].lo+now[j-1].hi > s.lo+s.hi; j-- {
				now[j] = now[j-1]
			}
			now[j] = s
			f.work -= 1 + i - j
		}
		if f.work < 0 {
			return false
		}
		// Where two sides cross the band is cut in two.
		if depth < maxSplits {
			for i := 1; i < len(now); i++ {
				d0, d1 := now[i].lo-now[i-1].lo, now[i].hi-now[i-1].hi
				if d0 >= -eps && d1 >= -eps || d0*d1 >= 0 {
					continue
				}
				if y := y0 + (y1-y0)*(d0/(d0-d1)); y > y0 && y < y1 {
					return band(y0, y, depth+1) && band(y, y1, depth+1)
				}
			}
		}
		for i := 0; i+1 < len(now); i += 2 {
			l, r := now[i], now[i+1]
			if l.right == r && l.to == y0 {
				l.to = y1
				continue
			}
			done(l)
			l.right, l.from, l.to = r, y0, y1
		}
		return true
	}
	next := 0
	for i := 1; i < len(ys); i++ {
		y0, y1 := ys[i-1], ys[i]
		now = slices.DeleteFunc(now, func(s *side) bool {
			if s.b.Y > y0 {
				return false
			}
			done(s)
			return true
		})
		for ; next < len(all) && all[next].a.Y <= y0; next++ {
			now = append(now, all[next])
		}
		if !band(y0, y1, 0) {
			return false
		}
	}
	for _, s := range now {
		done(s)
	}
	return true
}

// pieces cuts a hatch's lines at the edges of its area. along is how far a
// piece's beginning is from that of the row's dashes. It is false if they are
// too many, or are no rows at all.
func (f *filler) pieces(rings [][]Point, rows Rows, put func(a, b Point, along float64)) bool {
	size := rows.Dir.len()
	if !(size > 0) || !ok(size) {
		return false
	}
	u := rows.Dir.mul(1 / size)
	n := Point{-u.Y, u.X}
	step := rows.Step.dot(n)
	if step < 0 { // the same rows from the other side
		step, rows.Step = -step, rows.Step.mul(-1)
	}
	if !(step > 0) || !ok(step) {
		return false
	}
	type cut struct {
		row int
		t   float64 // along u, from the drawing's origin
	}
	var cuts []cut
	// The row that is the first at or above a place. Each corner has one, so
	// that the line around an area crosses every row an even number of times.
	row := func(p Point) float64 { return math.Ceil(p.sub(rows.At).dot(n) / step) }
	for _, r := range rings {
		if len(r) == 0 {
			continue
		}
		first := row(r[0])
		i0 := first
		for i, a := range r {
			b, i1 := r[0], first
			if i+1 < len(r) {
				b = r[i+1]
				i1 = row(b)
			}
			lo, hi := min(i0, i1), max(i0, i1)
			if !(hi-lo <= float64(maxRowPrims)) || math.Abs(lo) > 1e15 || len(cuts)+int(hi-lo) > 2*maxRowPrims {
				return false
			}
			ha, hb := a.sub(rows.At).dot(n), b.sub(rows.At).dot(n)
			for k := lo; k < hi; k++ {
				s := min(max((k*step-ha)/(hb-ha), 0), 1)
				cuts = append(cuts, cut{int(k), a.add(b.sub(a).mul(s)).dot(u)})
			}
			i0 = i1
		}
	}
	if f.cuts -= len(cuts); f.cuts < 0 {
		return false
	}
	slices.SortFunc(cuts, func(a, b cut) int {
		if a.row != b.row {
			return a.row - b.row
		}
		switch {
		case a.t < b.t:
			return -1
		case a.t > b.t:
			return 1
		}
		return 0
	})
	for i := 0; i+1 < len(cuts); i += 2 {
		a, b := cuts[i], cuts[i+1]
		if a.t == b.t {
			continue
		}
		at := rows.At.add(rows.Step.mul(float64(a.row)))
		t := at.dot(u)
		put(at.add(u.mul(a.t-t)), at.add(u.mul(b.t-t)), a.t-t)
	}
	return true
}

// fill makes the forms of a fill. dense says that its lines are too many, and
// that it is filled instead; out that even this is too much.
func (s *scene) fill(f *filler, x *Fill, style int) (dense, out bool) {
	box := x.box()
	flat := 2e-5 * max(box.W(), box.H())
	var rings [][]Point
	for _, l := range x.Loops {
		if r := ring(l, flat); len(r) > 2 {
			rings = append(rings, r)
		}
	}
	start := len(s.prims)
	full := func() bool { return len(s.prims)-start > f.prims }
	for _, rows := range x.Rows {
		fine := f.pieces(rings, rows, func(a, b Point, along float64) {
			dash := rows.Dash
			if dash < 0 || dash >= len(s.dashes) || s.dashes[dash] == nil {
				dash = 0
			} else {
				total := 0.0
				for _, v := range s.dashes[dash] {
					total += math.Abs(v)
				}
				along -= math.Floor(along/total) * total
			}
			s.line(a, b, style, dash, along)
		})
		if !fine || len(s.prims)-start > maxRowPrims || full() {
			dense, s.prims = true, s.prims[:start]
			break
		}
	}
	if len(x.Rows) > 0 && !dense {
		f.prims -= len(s.prims) - start
		return false, false
	}
	kind := float32(3)
	if x.Faint || dense {
		kind += 4
	}
	fine := f.trapezoids(rings, func(t trapezoid) {
		if full() {
			return
		}
		px, py := s.origin.X, s.origin.Y
		s.prims = append(s.prims, prim{ax: float32(t.y0 - py), ay: float32(t.y1 - py), bx: float32(t.l0 - px), by: float32(t.r0 - px),
			sweep: float32(t.l1 - px), along: float32(t.r1 - px), style: float32(style), kind: kind})
	})
	if !fine || full() {
		s.prims = s.prims[:start]
		return false, true
	}
	f.prims -= len(s.prims) - start
	return dense, false
}

func (x *Fill) box() Box {
	b := NoBox
	for _, l := range x.Loops {
		for i := range l {
			b = b.Union(l[i].box())
		}
	}
	return b
}
