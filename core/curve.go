package core

import (
	"slices"
	"sort"

	"github.com/chewxy/math32"
)

// Curve is a smooth line through space, asked about by DISTANCE along it:
// half way along is half its length from the start, however its points are
// spaced. It is what a road, a pipe or a camera move follows (render.Sweep
// and render.BendMesh make meshes along one).
//
// A Curve does not change once made. Distances past its ends are taken as
// the ends, or go round again on a closed curve.
type Curve struct {
	segs   [][4]Vec3 // cubic Bézier pieces, end to end
	at     []float32 // distance at each of curveSteps+1 points of every piece
	closed bool
}

// curveSteps is how many stretches each piece is measured in.
const curveSteps = 32

// CurveThrough is the curve that passes through the points in order, and
// back to the first when closed. Points repeated in place count once. It
// does not overshoot or loop where points are unevenly spaced (centripetal
// Catmull-Rom). Two points make a straight line.
func CurveThrough(points []Vec3, closed bool) *Curve {
	pts := slices.Compact(slices.Clone(points))
	if closed && len(pts) > 1 && pts[0] == pts[len(pts)-1] {
		pts = pts[:len(pts)-1]
	}
	n := len(pts)
	closed = closed && n > 2
	if n == 0 {
		return newCurve([][4]Vec3{{}}, false)
	}
	if n == 1 {
		return newCurve([][4]Vec3{{pts[0], pts[0], pts[0], pts[0]}}, false)
	}
	// The points before the first and after the last: round the loop, or
	// the neighbour mirrored in the end.
	get := func(i int) Vec3 {
		switch {
		case closed:
			return pts[(i+n)%n]
		case i < 0:
			return pts[0].Scale(2).Sub(pts[1])
		case i >= n:
			return pts[n-1].Scale(2).Sub(pts[n-2])
		}
		return pts[i]
	}
	count := n - 1
	if closed {
		count = n
	}
	segs := make([][4]Vec3, count)
	for i := range segs {
		p0, p1, p2, p3 := get(i-1), get(i), get(i+1), get(i+2)
		d1 := math32.Sqrt(p1.Sub(p0).Length())
		d2 := math32.Sqrt(p2.Sub(p1).Length())
		d3 := math32.Sqrt(p3.Sub(p2).Length())
		// The slope at p1 and p2 over this piece's stretch of the parameter.
		m1 := p1.Sub(p0).Scale(1 / d1).Sub(p2.Sub(p0).Scale(1 / (d1 + d2))).Add(p2.Sub(p1).Scale(1 / d2)).Scale(d2)
		m2 := p2.Sub(p1).Scale(1 / d2).Sub(p3.Sub(p1).Scale(1 / (d2 + d3))).Add(p3.Sub(p2).Scale(1 / d3)).Scale(d2)
		segs[i] = [4]Vec3{p1, p1.Add(m1.Scale(1.0 / 3)), p2.Sub(m2.Scale(1.0 / 3)), p2}
	}
	return newCurve(segs, closed)
}

// CurveBezier is the curve of cubic Bézier pieces given as a point, two
// handles, a point, two handles, a point and so on: 3n+1 of them for n
// pieces. Any left over are ignored. It is closed if it ends where it began.
func CurveBezier(points []Vec3) *Curve {
	n := (len(points) - 1) / 3
	if n < 1 {
		return CurveThrough(points[:min(len(points), 1)], false)
	}
	segs := make([][4]Vec3, n)
	for i := range segs {
		segs[i] = [4]Vec3(points[3*i : 3*i+4])
	}
	return newCurve(segs, points[0] == points[3*n])
}

func newCurve(segs [][4]Vec3, closed bool) *Curve {
	c := &Curve{segs: segs, closed: closed, at: make([]float32, len(segs)*curveSteps+1)}
	sum := 0.0
	for i := range segs {
		for j := 0; j < curveSteps; j++ {
			// Three-point Gauss: the speed integrated over the stretch.
			const h = 1.0 / curveSteps
			mid := (float32(j) + 0.5) * h
			off := float32(0.7745966692 * h / 2)
			s := func(t float32) float64 { return float64(bezierSlope(segs[i], t).Length()) }
			sum += (5*s(mid-off) + 8*s(mid) + 5*s(mid+off)) * h / 18
			c.at[i*curveSteps+j+1] = float32(sum)
		}
	}
	return c
}

func bezierAt(b [4]Vec3, t float32) Vec3 {
	u := 1 - t
	return b[0].Scale(u * u * u).Add(b[1].Scale(3 * u * u * t)).Add(b[2].Scale(3 * u * t * t)).Add(b[3].Scale(t * t * t))
}

func bezierSlope(b [4]Vec3, t float32) Vec3 {
	u := 1 - t
	return b[1].Sub(b[0]).Scale(3 * u * u).Add(b[2].Sub(b[1]).Scale(6 * u * t)).Add(b[3].Sub(b[2]).Scale(3 * t * t))
}

// Length is the distance along the whole curve.
func (c *Curve) Length() float32 { return c.at[len(c.at)-1] }

// Closed reports whether the curve ends where it starts.
func (c *Curve) Closed() bool { return c.closed }

// find is the piece and the parameter in it at distance d.
func (c *Curve) find(d float32) (seg int, t float32) {
	total := c.Length()
	if c.closed && total > 0 && (d < 0 || d > total) {
		if d = math32.Mod(d, total); d < 0 {
			d += total
		}
	}
	d = min(max(d, 0), total)
	i := sort.Search(len(c.at), func(i int) bool { return c.at[i] >= d })
	if i == 0 {
		return 0, 0
	}
	f := float32(1)
	if w := c.at[i] - c.at[i-1]; w > 0 {
		f = (d - c.at[i-1]) / w
	}
	i--
	seg, j := i/curveSteps, float32(i%curveSteps)
	// f is how much of the stretch's distance; the speed changes over it,
	// evenly enough, so that is not how much of the parameter.
	v0 := bezierSlope(c.segs[seg], j/curveSteps).Length()
	v1 := bezierSlope(c.segs[seg], (j+1)/curveSteps).Length()
	if k := f * (v0 + v1); k > 0 {
		f = min(k/(v0+math32.Sqrt(max(v0*v0+(v1-v0)*k, 0))), 1)
	}
	return seg, (j + f) / curveSteps
}

// At is the point at distance d along the curve.
func (c *Curve) At(d float32) Vec3 {
	i, t := c.find(d)
	return bezierAt(c.segs[i], t)
}

// Tangent is the direction of travel at distance d, of length 1 (zero for
// a curve of no length).
func (c *Curve) Tangent(d float32) Vec3 {
	i, t := c.find(d)
	if s := bezierSlope(c.segs[i], t); s.Length() > 1e-6*c.Length() {
		return s.Normalize()
	}
	// A handle lying on its point: the direction is what it is just beside.
	const e = 1.0 / 256
	return bezierAt(c.segs[i], min(t+e, 1)).Sub(bezierAt(c.segs[i], max(t-e, 0))).Normalize()
}

// Nearest is the distance along the curve of its point closest to p, and
// how far p is from it.
func (c *Curve) Nearest(p Vec3) (along, away float32) {
	best := 0
	gap := func(d float32) float32 { return c.At(d).Sub(p).Length() }
	away = math32.Inf(1)
	for i, d := range c.at {
		if g := gap(d); g < away {
			best, away = i, g
		}
	}
	lo, hi := c.at[max(best-1, 0)], c.at[min(best+1, len(c.at)-1)]
	if c.closed && best == 0 {
		lo = c.at[len(c.at)-2] - c.Length()
	} else if c.closed && best == len(c.at)-1 {
		hi = c.Length() + c.at[1]
	}
	for range 24 {
		a, b := lo+(hi-lo)/3, hi-(hi-lo)/3
		if gap(a) < gap(b) {
			hi = b
		} else {
			lo = a
		}
	}
	along = (lo + hi) / 2
	if c.closed && along < 0 {
		along += c.Length()
	} else if c.closed && along > c.Length() {
		along -= c.Length()
	}
	if g := gap(along); g < away {
		return along, g
	}
	return c.at[best], away
}

// Stations are distances from the start to the end at which straight
// pieces follow the curve closely: no more than maxStep apart (0: any), and
// turning no more than maxTurn radians from one to the next (0: 5 degrees).
// A straight run of a curve without maxStep takes few of them.
func (c *Curve) Stations(maxStep, maxTurn float32) []float32 {
	if maxTurn <= 0 {
		maxTurn = math32.Pi / 36
	}
	total := c.Length()
	out := []float32{0}
	if total == 0 {
		return out
	}
	// Cut each measured stretch that turns too much; then drop the points
	// that are not needed.
	type point struct{ d, turned float32 }
	fine := []point{{}}
	prev, turned := c.Tangent(0), float32(0)
	for i := 1; i < len(c.at); i++ {
		a, b := c.at[i-1], c.at[i]
		if b <= a {
			continue
		}
		n := max(1, int(math32.Ceil(2*angle(prev, c.Tangent(b))/maxTurn)))
		for j := 1; j <= n; j++ {
			d := a + (b-a)*float32(j)/float32(n)
			t := c.Tangent(d)
			turned += angle(prev, t)
			prev = t
			fine = append(fine, point{d, turned})
		}
	}
	last := fine[0]
	for i := 1; i < len(fine); i++ {
		if i+1 < len(fine) && fine[i+1].turned-last.turned <= maxTurn {
			continue
		}
		n := 1
		if maxStep > 0 {
			n = max(1, int(math32.Ceil((fine[i].d-last.d)/maxStep-1e-4)))
		}
		for j := 1; j <= n; j++ {
			out = append(out, last.d+(fine[i].d-last.d)*float32(j)/float32(n))
		}
		last = fine[i]
	}
	return out
}

// angle between two directions of length 1.
func angle(a, b Vec3) float32 { return math32.Atan2(a.Cross(b).Length(), a.Dot(b)) }

// CurveFrame is a place on a curve and which way is forward, right and up
// there, each of length 1 and square to the others.
type CurveFrame struct {
	Pos                Vec3
	Forward, Right, Up Vec3
}

// Frames are the frames at the given distances, which must not go down.
//
// With an up direction, every frame stands as upright as the curve allows,
// as a road does; where the curve runs straight up or down the side it had
// before is kept. With a zero one, the frames turn with the curve and never
// about it, as a pipe's or a cable's do; round a closed curve the turn left
// over at the end is spread along it, so that the ends meet.
func (c *Curve) Frames(dists []float32, up Vec3) []CurveFrame {
	out := make([]CurveFrame, len(dists))
	if len(dists) == 0 {
		return out
	}
	upright := up != Vec3{}
	up = up.Normalize()
	side := func(t Vec3) (Vec3, bool) {
		r := t.Cross(up)
		return r.Normalize(), r.Length() > 1e-3
	}
	t0 := c.Tangent(dists[0])
	r, ok := side(t0)
	if !upright || !ok {
		r = anySide(t0)
	}
	if upright && !ok {
		// Starts straight up: the side it will have once it leans.
		for _, d := range dists {
			if s, ok := side(c.Tangent(d)); ok {
				r = s
				break
			}
		}
	}
	prev, at := t0, dists[0]
	for i, d := range dists {
		// Carry the side along, in steps short enough to turn by little.
		for n := c.stepsBetween(at, d); n > 0; n-- {
			at += (d - at) / float32(n)
			t := c.Tangent(at)
			r = carry(r, prev, t)
			prev = t
		}
		if upright {
			if s, ok := side(prev); ok {
				r = s
			}
		}
		out[i] = CurveFrame{Pos: c.At(d), Forward: prev, Right: r, Up: r.Cross(prev)}
	}
	if upright || !c.closed {
		return out
	}
	// Once round from the start: how far from where it began the side is.
	total := c.Length()
	r, prev, at = out[0].Right, t0, dists[0]
	end := dists[0] + total
	for n := c.stepsBetween(at, end); n > 0; n-- {
		at += (end - at) / float32(n)
		t := c.Tangent(at)
		r = carry(r, prev, t)
		prev = t
	}
	off := math32.Atan2(out[0].Right.Cross(r).Dot(t0), out[0].Right.Dot(r))
	for i := range out {
		q := QuatAxisAngle(out[i].Forward, -off*(dists[i]-dists[0])/total)
		out[i].Right = q.Rotate(out[i].Right)
		out[i].Up = out[i].Right.Cross(out[i].Forward)
	}
	return out
}

func (c *Curve) stepsBetween(a, b float32) int {
	if b <= a || c.Length() == 0 {
		return 0
	}
	return 1 + int((b-a)/c.Length()*float32(len(c.segs)*curveSteps))
}

// carry turns side r, square to a, the least that makes it square to b.
func carry(r, a, b Vec3) Vec3 {
	axis := a.Cross(b)
	if l := axis.Length(); l > 1e-7 {
		r = QuatAxisAngle(axis.Scale(1/l), math32.Atan2(l, a.Dot(b))).Rotate(r)
	}
	return r.Sub(b.Scale(r.Dot(b))).Normalize()
}

// anySide is a direction square to t: level, unless t is upright.
func anySide(t Vec3) Vec3 {
	if r := t.Cross(Vec3{Y: 1}); r.Length() > 1e-3 {
		return r.Normalize()
	}
	return Vec3{X: 1}
}
