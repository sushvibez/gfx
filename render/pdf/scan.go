package pdf

// Shapes as coverage: a scanline filler for both fill rules, strokes as the
// union of their pieces, and layers of pixels with PDF's blend modes. It
// runs on any goroutine and without a GPU.

import (
	"image"
	"math"
	"slices"
)

// point is a place in pixels, y down.
type point struct{ x, y float64 }

// matrix maps (x, y) to (a·x + c·y + e, b·x + d·y + f).
type matrix struct{ a, b, c, d, e, f float64 }

var unit = matrix{a: 1, d: 1}

// mul is the matrix that applies n first and then m.
func (m matrix) mul(n matrix) matrix {
	return matrix{
		m.a*n.a + m.c*n.b, m.b*n.a + m.d*n.b,
		m.a*n.c + m.c*n.d, m.b*n.c + m.d*n.d,
		m.a*n.e + m.c*n.f + m.e, m.b*n.e + m.d*n.f + m.f,
	}.sane()
}

// sane is m, or nothing at all if its numbers have run away.
func (m matrix) sane() matrix {
	for _, v := range [6]float64{m.a, m.b, m.c, m.d, m.e, m.f} {
		if !(math.Abs(v) < 1e12) {
			return matrix{}
		}
	}
	return m
}

func (m matrix) at(x, y float64) point {
	return point{far(m.a*x + m.c*y + m.e), far(m.b*x + m.d*y + m.f)}
}

// far keeps a coordinate where the filler can calculate with it.
func far(v float64) float64 {
	if v != v {
		return 0
	}
	return max(-1e7, min(v, 1e7))
}

func (m matrix) inverse() (matrix, bool) {
	det := m.a*m.d - m.b*m.c
	if math.Abs(det) < 1e-14 {
		return matrix{}, false
	}
	return matrix{
		m.d / det, -m.b / det, -m.c / det, m.a / det,
		(m.c*m.f - m.d*m.e) / det, (m.b*m.e - m.a*m.f) / det,
	}, true
}

// size is how much longer m makes things, on the whole.
func (m matrix) size() float64 { return math.Sqrt(math.Abs(m.a*m.d - m.b*m.c)) }

// box is the pixels that the rectangle x0, y0, x1, y1 touches under m.
func (m matrix) box(x0, y0, x1, y1 float64) image.Rectangle {
	return bounds([]point{m.at(x0, y0), m.at(x1, y0), m.at(x1, y1), m.at(x0, y1)})
}

func bounds(pts []point) image.Rectangle {
	if len(pts) == 0 {
		return image.Rectangle{}
	}
	lo, hi := pts[0], pts[0]
	for _, p := range pts {
		lo.x, lo.y = min(lo.x, p.x), min(lo.y, p.y)
		hi.x, hi.y = max(hi.x, p.x), max(hi.y, p.y)
	}
	const slack = 1e-3 // a frame that is on the pixels stays on them
	return image.Rect(int(math.Floor(lo.x+slack)), int(math.Floor(lo.y+slack)),
		int(math.Ceil(hi.x-slack)), int(math.Ceil(hi.y-slack)))
}

// line is some points, joined, and back to the first if it is closed.
type line struct {
	pts    []point
	closed bool
}

// shape is a path in pixels.
type shape []line

func (s shape) bounds() image.Rectangle {
	var r image.Rectangle
	for _, l := range s {
		b := bounds(l.pts)
		if b.Dx() == 0 { // a line that stands
			b.Max.X++
		}
		if b.Dy() == 0 {
			b.Max.Y++
		}
		r = r.Union(b)
	}
	return r
}

// upright returns the pixels of a shape that is one upright rectangle.
func (s shape) upright() (image.Rectangle, bool) {
	if len(s) != 1 {
		return image.Rectangle{}, false
	}
	p := s[0].pts
	if n := len(p); n == 5 && p[0] == p[4] {
		p = p[:4]
	}
	if len(p) != 4 {
		return image.Rectangle{}, false
	}
	same := func(a, b float64) bool { return math.Abs(a-b) < 0.01 }
	if same(p[0].x, p[1].x) && same(p[1].y, p[2].y) && same(p[2].x, p[3].x) && same(p[3].y, p[0].y) ||
		same(p[0].y, p[1].y) && same(p[1].x, p[2].x) && same(p[2].y, p[3].y) && same(p[3].x, p[0].x) {
		return bounds(p), true
	}
	return image.Rectangle{}, false
}

// curve adds a cubic Bézier from the last of pts.
func curve(pts []point, b, c, d point) []point {
	a := pts[len(pts)-1]
	// The distance of the handles from an even walk along the chord bounds
	// the error of n steps.
	dev := max(math.Hypot(a.x-2*b.x+c.x, a.y-2*b.y+c.y), math.Hypot(b.x-2*c.x+d.x, b.y-2*c.y+d.y))
	n := int(math.Ceil(math.Sqrt(dev * 0.75 / 0.1)))
	n = max(1, min(n, 200))
	for i := 1; i < n; i++ {
		t := float64(i) / float64(n)
		s := 1 - t
		w0, w1, w2, w3 := s*s*s, 3*s*s*t, 3*s*t*t, t*t*t
		pts = append(pts, point{w0*a.x + w1*b.x + w2*c.x + w3*d.x, w0*a.y + w1*b.y + w2*c.y + w3*d.y})
	}
	return append(pts, d)
}

// mask is how much of each pixel of r is covered.
type mask struct {
	r image.Rectangle
	a []uint8
}

func (m *mask) row(y int) []uint8 {
	w := m.r.Dx()
	return m.a[(y-m.r.Min.Y)*w : (y-m.r.Min.Y+1)*w]
}

// both is the coverage of a where b covers too, in r, which lies in both.
func both(a, b *mask, r image.Rectangle) *mask {
	out := &mask{r: r, a: make([]uint8, r.Dx()*r.Dy())}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		ra, rb, ro := a.row(y)[r.Min.X-a.r.Min.X:], b.row(y)[r.Min.X-b.r.Min.X:], out.row(y)
		for x := range ro {
			ro[x] = mul8(ra[x], rb[x])
		}
	}
	return out
}

func mul8(a, b uint8) uint8 { return uint8((uint32(a)*uint32(b) + 127) / 255) }

type edge struct {
	y0, y1 float64
	x, k   float64 // where it is at y0, and how that changes
	dir    int
}

// filler turns shapes into coverage and keeps its memory between them.
type filler struct {
	edges  []edge
	active []int32
	xs     []crossing
	part   []float32 // of single pixels
	full   []float32 // changes in how much is covered from here on
	work   int       // crossings looked at
	stop   func() bool
}

type crossing struct {
	x   float64
	dir int
}

// fill is the coverage of s inside clip, nil if there is none.
func (f *filler) fill(s shape, evenOdd bool, clip image.Rectangle) *mask {
	r := s.bounds()
	r.Max.X++ // the box is a little tight, see bounds
	r.Max.Y++
	r = r.Intersect(clip)
	if r.Empty() {
		return nil
	}
	f.edges = f.edges[:0]
	top, bottom := float64(r.Min.Y), float64(r.Max.Y)
	for _, l := range s {
		n := len(l.pts)
		if n < 3 {
			continue
		}
		for i, p := range l.pts {
			q := l.pts[(i+1)%n]
			e := edge{dir: 1}
			if p.y > q.y {
				p, q, e.dir = q, p, -1
			}
			if p.y == q.y || q.y <= top || p.y >= bottom {
				continue
			}
			e.y0, e.y1, e.k = p.y, q.y, (q.x-p.x)/(q.y-p.y)
			e.x = p.x
			f.edges = append(f.edges, e)
		}
	}
	if len(f.edges) == 0 {
		return nil
	}
	slices.SortFunc(f.edges, func(a, b edge) int {
		switch {
		case a.y0 < b.y0:
			return -1
		case a.y0 > b.y0:
			return 1
		}
		return 0
	})
	steps := 8 // samples down a pixel; across it is exact
	if r.Dy() <= 64 {
		steps = 16
	}
	w := r.Dx()
	if len(f.part) < w+2 {
		f.part, f.full = make([]float32, w+2), make([]float32, w+2)
	}
	part, full := f.part[:w+2], f.full[:w+2]
	out := &mask{r: r, a: make([]uint8, w*r.Dy())}
	f.active = f.active[:0]
	next := 0
	share := float32(1) / float32(steps)
	left, right := float64(r.Min.X), float64(r.Max.X)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		if y&63 == 0 && f.stop != nil && f.stop() {
			return nil
		}
		any := false
		for j := range steps {
			at := float64(y) + (float64(j)+0.5)/float64(steps)
			for next < len(f.edges) && f.edges[next].y0 <= at {
				f.active = append(f.active, int32(next))
				next++
			}
			f.xs = f.xs[:0]
			keep := f.active[:0]
			for _, i := range f.active {
				e := &f.edges[i]
				if e.y1 <= at {
					continue
				}
				keep = append(keep, i)
				f.xs = append(f.xs, crossing{e.x + (at-e.y0)*e.k, e.dir})
			}
			f.active = keep
			f.work += len(f.xs)
			if len(f.xs) < 2 {
				continue
			}
			any = true
			sortCrossings(f.xs)
			wind := 0
			for i, c := range f.xs[:len(f.xs)-1] {
				wind += c.dir
				if evenOdd && i&1 == 1 || !evenOdd && wind == 0 {
					continue
				}
				x0, x1 := max(c.x, left)-left, min(f.xs[i+1].x, right)-left
				if x1 <= x0 {
					continue
				}
				a, b := int(x0), int(x1)
				if a == b {
					part[a] += float32(x1-x0) * share
					continue
				}
				part[a] += float32(float64(a+1)-x0) * share
				part[b] += float32(x1-float64(b)) * share
				full[a+1] += share
				full[b] -= share
			}
		}
		if !any {
			continue
		}
		row := out.row(y)
		sum := float32(0)
		for x := range row {
			sum += full[x]
			row[x] = uint8(min((sum+part[x])*255+0.5, 255))
		}
		clear(part)
		clear(full)
	}
	return out
}

func sortCrossings(xs []crossing) {
	if len(xs) > 40 {
		slices.SortFunc(xs, func(a, b crossing) int {
			switch {
			case a.x < b.x:
				return -1
			case a.x > b.x:
				return 1
			}
			return 0
		})
		return
	}
	for i := 1; i < len(xs); i++ {
		for j := i; j > 0 && xs[j-1].x > xs[j].x; j-- {
			xs[j-1], xs[j] = xs[j], xs[j-1]
		}
	}
}

// pen is how a line is drawn.
type pen struct {
	width float64 // before m
	cap   int     // 0 cut, 1 round, 2 square
	join  int     // 0 pointed, 1 round, 2 cut off
	limit float64 // of the points
	dash  []float64
	phase float64
	m     matrix // what makes a round pen an ellipse; only its turning part counts
}

// outline is the shape to fill, by the non-zero rule, for a line along s. No
// line is thinner than a pixel.
func (p pen) outline(s shape, budget int) shape {
	m := p.m
	m.e, m.f = 0, 0
	hw := p.width / 2
	inv, ok := m.inverse()
	if size := m.size(); !ok || hw*size < 0.5 {
		m, inv, hw = unit, unit, 0.5
	}
	var out shape
	// Everything is worked out before m and added turning the same way
	// round, so that the pieces only ever add up.
	flip := m.a*m.d-m.b*m.c < 0
	add := func(pts ...point) {
		area := 0.0
		for i, a := range pts {
			b := pts[(i+1)%len(pts)]
			area += a.x*b.y - b.x*a.y
		}
		if area < 0 != flip {
			slices.Reverse(pts)
		}
		for i, a := range pts {
			pts[i] = m.at(a.x, a.y)
		}
		out = append(out, line{pts: pts, closed: true})
	}
	steps := max(8, min(int(4*math.Sqrt(hw*m.size())+8), 64))
	disc := func(c point) {
		pts := make([]point, steps)
		for i := range pts {
			s, co := math.Sincos(2 * math.Pi * float64(i) / float64(steps))
			pts[i] = point{c.x + hw*co, c.y + hw*s}
		}
		add(pts...)
	}
	for _, l := range s {
		pts := make([]point, 0, len(l.pts)+1)
		for _, q := range l.pts {
			q = point{inv.a*q.x + inv.c*q.y, inv.b*q.x + inv.d*q.y}
			if n := len(pts); n == 0 || pts[n-1] != q {
				pts = append(pts, q)
			}
		}
		closed := l.closed
		if closed && len(pts) > 1 && pts[0] == pts[len(pts)-1] {
			pts = pts[:len(pts)-1]
		}
		if len(pts) == 1 { // a dot
			c := pts[0]
			switch p.cap {
			case 1:
				disc(c)
			case 2:
				add(point{c.x - hw, c.y - hw}, point{c.x + hw, c.y - hw}, point{c.x + hw, c.y + hw}, point{c.x - hw, c.y + hw})
			}
			continue
		}
		pieces := []line{{pts: pts, closed: closed && len(pts) > 2}}
		if len(p.dash) > 0 {
			pieces = dashes(pieces[0], p.dash, p.phase, 20_000)
		}
		for _, l := range pieces {
			if len(out) > budget {
				return out
			}
			p.along(l, hw, add, disc)
		}
	}
	return out
}

// along adds the pieces of one line: a box for each part, what fills the
// corners, and the ends.
func (p pen) along(l line, hw float64, add func(...point), disc func(point)) {
	n := len(l.pts)
	if n < 2 {
		return
	}
	parts := n - 1
	if l.closed {
		parts = n
	}
	dir := func(i int) (point, float64) {
		a, b := l.pts[i%n], l.pts[(i+1)%n]
		d := math.Hypot(b.x-a.x, b.y-a.y)
		if d == 0 {
			return point{}, 0
		}
		return point{(b.x - a.x) / d, (b.y - a.y) / d}, d
	}
	for i := range parts {
		a, b := l.pts[i], l.pts[(i+1)%n]
		u, d := dir(i)
		if d == 0 {
			continue
		}
		if !l.closed && p.cap == 2 {
			if i == 0 {
				a = point{a.x - u.x*hw, a.y - u.y*hw}
			}
			if i == parts-1 {
				b = point{b.x + u.x*hw, b.y + u.y*hw}
			}
		}
		nx, ny := -u.y*hw, u.x*hw
		add(point{a.x + nx, a.y + ny}, point{b.x + nx, b.y + ny}, point{b.x - nx, b.y - ny}, point{a.x - nx, a.y - ny})
		if !l.closed && i == parts-1 {
			break
		}
		// The corner at b.
		v, d := dir(i + 1)
		if d == 0 {
			continue
		}
		b = l.pts[(i+1)%n]
		cross, dot := u.x*v.y-u.y*v.x, u.x*v.x+u.y*v.y
		if math.Abs(cross) < 1e-6 && dot > 0 {
			continue
		}
		if p.join == 1 {
			disc(b)
			continue
		}
		side := 1.0 // the outer one
		if cross > 0 {
			side = -1
		}
		o1 := point{b.x - u.y*hw*side, b.y + u.x*hw*side}
		o2 := point{b.x - v.y*hw*side, b.y + v.x*hw*side}
		// The length of the point over the width is 1 / sin(half the angle).
		if half := math.Sqrt(max((1+dot)/2, 0)); p.join == 0 && half > 1e-6 && 1/half <= p.limit {
			k := hw / half
			mx, my := -(u.y+v.y)*side, (u.x+v.x)*side
			if h := math.Hypot(mx, my); h > 0 {
				add(b, o1, point{b.x + mx/h*k, b.y + my/h*k}, o2)
				continue
			}
		}
		add(b, o1, o2)
	}
	if !l.closed && p.cap == 1 {
		disc(l.pts[0])
		disc(l.pts[n-1])
	}
}

// dashes cuts a line into its dashes, or leaves it if there would be more
// than most.
func dashes(l line, dash []float64, phase float64, most int) []line {
	total := 0.0
	for _, d := range dash {
		if d < 0 {
			return []line{l}
		}
		total += d
	}
	pts := l.pts
	if l.closed {
		pts = append(slices.Clone(pts), pts[0])
	}
	length := 0.0
	for i := 1; i < len(pts); i++ {
		length += math.Hypot(pts[i].x-pts[i-1].x, pts[i].y-pts[i-1].y)
	}
	if total <= 0 || !(length/total*float64(len(dash)) < float64(most)) {
		return []line{l}
	}
	if len(dash)%2 == 1 {
		dash = append(slices.Clone(dash), dash...)
		total *= 2
	}
	phase = math.Mod(phase, total)
	if phase < 0 {
		phase += total
	}
	i := 0
	for phase >= dash[i] && phase > 0 {
		phase -= dash[i]
		i = (i + 1) % len(dash)
	}
	left := dash[i] - phase
	var out []line
	var cur []point
	if i%2 == 0 {
		cur = []point{pts[0]}
	}
	for k := 1; k < len(pts); k++ {
		a, b := pts[k-1], pts[k]
		d := math.Hypot(b.x-a.x, b.y-a.y)
		at := 0.0
		for d-at > left && len(out) <= most {
			at += left
			c := point{a.x + (b.x-a.x)*at/d, a.y + (b.y-a.y)*at/d}
			if i%2 == 0 {
				out = append(out, line{pts: append(cur, c)})
				cur = nil
			} else {
				cur = []point{c}
			}
			i = (i + 1) % len(dash)
			left = dash[i]
		}
		left -= d - at
		if i%2 == 0 {
			cur = append(cur, b)
		}
	}
	if len(cur) > 1 {
		out = append(out, line{pts: cur})
	}
	return out
}
