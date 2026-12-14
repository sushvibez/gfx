package p2

import (
	"cmp"
	"slices"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// Slopes (roadmap G2-21): a right triangle filling the lower part of its
// box, its hypotenuse the walking surface. Slope(hw, hh, +1) rises to the
// right (solid below the line from the bottom-left to the top-right
// corner), Slope(hw, hh, -1) to the left.
//
// Slopes take part everywhere a box does, by the same closed-shape rules:
// OverlapPoint, OverlapCircle, OverlapBox, RayCast (the hypotenuse's
// normal faces the ray), areas, a character's sweep and depenetration,
// and contacts with dynamic circles and boxes. Two slopes never collide
// with each other.
//
// For a character (character.go) a surface is floor when its normal is
// within MaxSlope of straight up. Moving along a floor keeps the motion's
// horizontal part and follows the surface (so standing on a slope does
// not slide, and walking up or down it keeps its horizontal speed); a
// steeper surface is a wall that may be slid down but never climbed.

// KindSlope is a right-triangle slope (see Slope).
const KindSlope ShapeKind = KindBox + 1

// Slope is a right triangle of half extents hw, hh rising to the right
// (dir > 0) or to the left (dir < 0).
func Slope(hw, hh float32, dir int) Shape {
	d := int8(1)
	if dir < 0 {
		d = -1
	}
	return Shape{Kind: KindSlope, Half: core.V2(hw, hh), Dir: d}
}

// SlopeNormal is the hypotenuse's outward unit normal.
func (s Shape) SlopeNormal() core.Vec2 {
	n := core.V2(-float32(s.Dir)*s.Half.Y, s.Half.X)
	return n.Scale(1 / n.Length())
}

// outline is a convex polygon, counter-clockwise. It has room for what hull
// makes of a slope grown by a box: 12 points, gone over twice if a position
// that is not a number keeps it from dropping any.
type outline struct {
	pts [24]core.Vec2
	n   int
}

func (o *outline) add(p core.Vec2) { o.pts[o.n], o.n = p, o.n+1 }

func outlineOf(pts ...core.Vec2) (o outline) {
	o.n = copy(o.pts[:], pts)
	return o
}

// edge is corner i and the one after it.
func (o *outline) edge(i int) (a, b core.Vec2) {
	if i+1 == o.n {
		return o.pts[i], o.pts[0]
	}
	return o.pts[i], o.pts[i+1]
}

// poly is a body's outline in world space (boxes and slopes).
func (b *body) poly() outline {
	h, p := b.shape.Half, b.pos
	bl, br := p.Add(core.V2(-h.X, -h.Y)), p.Add(core.V2(h.X, -h.Y))
	tl, tr := p.Add(core.V2(-h.X, h.Y)), p.Add(core.V2(h.X, h.Y))
	if b.shape.Kind == KindSlope {
		if b.shape.Dir < 0 {
			return outlineOf(bl, br, tl)
		}
		return outlineOf(bl, br, tr)
	}
	return outlineOf(bl, br, tr, tl)
}

// edgeNormal is the outward unit normal of the edge from a to b of a
// counter-clockwise polygon.
func edgeNormal(a, b core.Vec2) core.Vec2 {
	e := b.Sub(a)
	n := core.V2(e.Y, -e.X)
	return n.Scale(1 / n.Length())
}

// polyDepth is how deep p lies inside the polygon (the distance to the
// nearest edge, negative outside) and that edge's outward normal.
func polyDepth(poly outline, p core.Vec2) (float32, core.Vec2) {
	depth, nn := float32(math32.MaxFloat32), core.Vec2{}
	for i := range poly.n {
		a, b := poly.edge(i)
		n := edgeNormal(a, b)
		if d := a.Sub(p).Dot(n); d < depth {
			depth, nn = d, n
		}
	}
	return depth, nn
}

// polyClosest is the point of the polygon nearest p, and whether p is
// inside (edges included).
func polyClosest(poly outline, p core.Vec2) (core.Vec2, bool) {
	if d, _ := polyDepth(poly, p); d >= 0 {
		return p, true
	}
	best, bd := p, float32(math32.MaxFloat32)
	for i := range poly.n {
		a, b := poly.edge(i)
		e := b.Sub(a)
		t := clamp(p.Sub(a).Dot(e)/e.Dot(e), 0, 1)
		q := a.Add(e.Scale(t))
		if d := p.Sub(q).Dot(p.Sub(q)); d < bd {
			best, bd = q, d
		}
	}
	return best, false
}

// growBox is the polygon grown by a box of half extents h (their
// Minkowski sum): where a box's centre can be while it touches the
// polygon.
func growBox(poly outline, h core.Vec2) outline {
	var pts outline
	for _, v := range poly.pts[:poly.n] {
		for _, k := range [4]core.Vec2{{X: -h.X, Y: -h.Y}, {X: h.X, Y: -h.Y}, {X: h.X, Y: h.Y}, {X: -h.X, Y: h.Y}} {
			pts.add(v.Add(k))
		}
	}
	return hull(pts.pts[:pts.n])
}

// hull is the convex hull, counter-clockwise, collinear points dropped
// (Andrew's monotone chain).
func hull(pts []core.Vec2) outline {
	slices.SortFunc(pts, func(a, b core.Vec2) int {
		return cmp.Or(cmp.Compare(a.X, b.X), cmp.Compare(a.Y, b.Y))
	})
	cross := func(o, a, b core.Vec2) float32 { return a.Sub(o).X*b.Sub(o).Y - a.Sub(o).Y*b.Sub(o).X }
	var o outline
	out := o.pts[:0]
	for _, p := range pts { // lower
		for len(out) >= 2 && cross(out[len(out)-2], out[len(out)-1], p) <= 0 {
			out = out[:len(out)-1]
		}
		out = append(out, p)
	}
	lower := len(out) + 1
	for i := len(pts) - 2; i >= 0; i-- { // upper
		p := pts[i]
		for len(out) >= lower && cross(out[len(out)-2], out[len(out)-1], p) <= 0 {
			out = out[:len(out)-1]
		}
		out = append(out, p)
	}
	o.n = len(out) - 1
	return o
}

// rayPoly intersects o + t*d, t in [0, maxT], with a convex polygon from
// outside: the entry t and the entry edge's normal. closed: a ray along
// an edge or grazing a vertex hits (queries); otherwise touching is not
// entering, as rayBox does for sweeps.
func rayPoly(o, d core.Vec2, poly outline, maxT float32, closed bool) (float32, core.Vec2, bool) {
	tmin, tmax := float32(0), maxT
	var n core.Vec2
	entered := false
	for i := range poly.n {
		a, b := poly.edge(i)
		en := edgeNormal(a, b)
		num := a.Sub(o).Dot(en) // >= 0: o on the inner side
		den := d.Dot(en)
		if den == 0 {
			if num < 0 || (!closed && num <= 0) {
				return 0, n, false
			}
			continue
		}
		t := num / den
		if den < 0 { // entering across this edge
			if t >= tmin {
				tmin, n, entered = t, en, true
			}
		} else {
			tmax = math32.Min(tmax, t)
		}
		if tmin > tmax || (!closed && tmin >= tmax) {
			return 0, n, false
		}
	}
	return tmin, n, entered
}

// polysOverlap is the closed overlap of two convex polygons (separating
// axes).
func polysOverlap(a, b outline) bool {
	sep := func(p, q outline) bool {
		for i := range p.n {
			v, next := p.edge(i)
			n := edgeNormal(v, next)
			lo := float32(math32.MaxFloat32)
			for _, w := range q.pts[:q.n] {
				lo = math32.Min(lo, w.Sub(v).Dot(n))
			}
			if lo > 0 {
				return true
			}
		}
		return false
	}
	return !sep(a, b) && !sep(b, a)
}

// slopeContact is the contact of a dynamic circle or box with a slope:
// the normal out of the slope towards the other body, and the depth.
func slopeContact(slope, other *body) (core.Vec2, float32, bool) {
	poly := slope.poly()
	if other.shape.Kind == KindCircle {
		q, inside := polyClosest(poly, other.pos)
		r := other.shape.R
		d := other.pos.Sub(q)
		l := d.Length()
		if inside || l == 0 { // on the surface, a hair outside by rounding, l is 0
			d, n := polyDepth(poly, other.pos)
			return n, d + r, true
		}
		if l >= r {
			return core.Vec2{}, 0, false
		}
		return d.Scale(1 / l), r - l, true
	}
	d, n := polyDepth(growBox(poly, other.shape.Half), other.pos)
	if d <= 0 {
		return core.Vec2{}, 0, false
	}
	return n, d, true
}
