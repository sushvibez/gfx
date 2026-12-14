// Package p2 is 2D collision for gameplay (roadmap G2-07): circles and
// axis-aligned boxes in a world of static bodies, with overlap and ray
// queries filtered by layer masks. It knows nothing about rendering:
// positions are world units, y up, as in scene/scene2d.
//
// The rules every query follows:
//
//   - Shapes are closed. Two shapes that only touch overlap, a point on
//     an edge is inside, and a ray that grazes a shape hits it at the
//     point of contact.
//   - A ray that starts inside a shape (or on its edge) hits it at T 0,
//     with Inside set and no normal: there is no surface to report. Rays
//     that start outside report the surface normal facing the ray.
//   - A body takes part in a query when its layer shares a bit with the
//     query's mask.
//   - Results are deterministic: overlaps are visited in body order, and
//     a ray hitting two bodies at the same distance reports the one
//     added first (the lower handle index).
//   - Handles carry a generation. A removed body's handle never refers to
//     another body, even after its slot is reused: queries never report
//     it, and Remove, SetPos and Pos ignore it.
//
// Queries test only the bodies near them, found through a grid (grid.go).
package p2

import (
	"math"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// Layer is a collision layer bit set.
type Layer uint32

// LayerAll matches every body.
const LayerAll Layer = ^Layer(0)

// BodyID is a generation handle.
type BodyID struct {
	index int32
	gen   uint32
}

// NilBody is never valid.
var NilBody = BodyID{index: -1}

// ShapeKind says which shape a Shape is.
type ShapeKind uint8

const (
	KindCircle ShapeKind = iota + 1
	KindBox              // axis-aligned
)

// Shape is a circle or an axis-aligned box centred on its body's position.
type Shape struct {
	Kind ShapeKind
	R    float32   // circle radius
	Half core.Vec2 // box (and slope) half extents
	Dir  int8      // a slope's: +1 rising to the right, -1 to the left
}

// Circle is a circle of radius r.
func Circle(r float32) Shape { return Shape{Kind: KindCircle, R: r} }

// Box is an axis-aligned box of half extents hw, hh.
func Box(hw, hh float32) Shape { return Shape{Kind: KindBox, Half: core.V2(hw, hh)} }

type body struct {
	gen     uint32
	live    bool
	shape   Shape
	pos     core.Vec2
	layer   Layer
	area    bool  // an overlap area (areas.go): invisible to queries
	mask    Layer // an area's: the layers of the bodies it detects
	oneWay  bool  // a one-way platform (character.go): solid from above only
	carrier bool  // a moving platform that carries characters (platforms.go)

	// Dynamics (dynamics.go).
	dynamic bool
	invMass float32 // 0: static
	vel     core.Vec2
	mat     Material
	collide Layer // the layers it collides with (0: all)

	// Its place in the grid (grid.go): its cell, its neighbours on the cell's
	// list, and where it is on its size's.
	in               cell
	prev, next, slot int32
}

// World holds bodies and answers queries.
type World struct {
	bodies      []body
	free        []int32
	overlapping map[areaPair]bool // the area-body pairs as of the last Areas call
	wasOverlap  map[areaPair]bool // the map it was before, kept to be filled again
	joints      []joint           // joints.go
	jointFree   []int32
	step        stepScratch // pairs.go

	// The grid (grid.go).
	cells     map[cell]int32 // the first body in each cell that has one
	sizes     []gridSize     // the bodies by cell width
	gridEdits int            // goes up when a body changes cell
	found     []int32        // what the lookups in progress found

	// Gravity accelerates dynamic bodies (Step); zero by default.
	Gravity core.Vec2
	// Work counts what queries cost since it was last zeroed, so a level
	// can measure its collision load (roadmap G2-12).
	Work Work
}

// Work is a count of collision work.
type Work struct {
	Queries   int // lookups (a query, a sweep or a push-out pass)
	Tests     int // bodies near enough to be tested by them (on the mask)
	AreaTests int // area-body pairs near enough to be tested by Areas
}

// NewWorld returns an empty world.
func NewWorld() *World { return &World{} }

// Add inserts a body and returns its handle.
func (w *World) Add(s Shape, pos core.Vec2, layer Layer) BodyID {
	var idx int32
	if n := len(w.free); n > 0 {
		idx = w.free[n-1]
		w.free = w.free[:n-1]
	} else {
		w.bodies = append(w.bodies, body{})
		idx = int32(len(w.bodies) - 1)
	}
	b := &w.bodies[idx]
	b.gen++
	b.live, b.shape, b.pos, b.layer = true, s, pos, layer
	b.area, b.mask, b.oneWay, b.carrier = false, 0, false, false
	b.dynamic, b.invMass, b.vel, b.mat, b.collide = false, 0, core.Vec2{}, Material{}, 0
	w.place(idx)
	return BodyID{index: idx, gen: b.gen}
}

func (w *World) get(id BodyID) *body {
	if id.index < 0 || int(id.index) >= len(w.bodies) {
		return nil
	}
	b := &w.bodies[id.index]
	if !b.live || b.gen != id.gen {
		return nil
	}
	return b
}

// Count is the number of live bodies (areas and platforms included).
func (w *World) Count() int { return len(w.bodies) - len(w.free) }

// Valid reports whether the handle refers to a live body.
func (w *World) Valid(id BodyID) bool { return w.get(id) != nil }

// Remove deletes a body, releasing its joints; a stale handle is ignored.
func (w *World) Remove(id BodyID) {
	if b := w.get(id); b != nil {
		w.releaseJoints(id)
		b.live = false
		w.unplace(id.index)
		w.free = append(w.free, id.index)
	}
}

// SetPos moves a body and reports whether the handle was live.
func (w *World) SetPos(id BodyID, pos core.Vec2) bool {
	b := w.get(id)
	if b == nil {
		return false
	}
	b.pos = pos
	w.place(id.index)
	return true
}

// SetLayer changes a body's layers and reports whether the handle was live.
func (w *World) SetLayer(id BodyID, l Layer) bool {
	b := w.get(id)
	if b == nil {
		return false
	}
	b.layer = l
	return true
}

// Pos is a body's position.
func (w *World) Pos(id BodyID) (core.Vec2, bool) {
	if b := w.get(id); b != nil {
		return b.pos, true
	}
	return core.Vec2{}, false
}

// Shape is a body's shape.
func (w *World) Shape(id BodyID) (Shape, bool) {
	if b := w.get(id); b != nil {
		return b.shape, true
	}
	return Shape{}, false
}

// closest is the point of b's shape nearest p, and whether p is inside.
func (b *body) closest(p core.Vec2) (core.Vec2, bool) {
	switch b.shape.Kind {
	case KindCircle:
		d := p.Sub(b.pos)
		l := d.Length()
		if l <= b.shape.R {
			return p, true
		}
		return b.pos.Add(d.Scale(b.shape.R / l)), false
	case KindBox:
		lo, hi := b.pos.Sub(b.shape.Half), b.pos.Add(b.shape.Half)
		q := core.V2(clamp(p.X, lo.X, hi.X), clamp(p.Y, lo.Y, hi.Y))
		return q, q == p
	case KindSlope:
		return polyClosest(b.poly(), p)
	}
	return p, false
}

func clamp(v, lo, hi float32) float32 { return math32.Max(lo, math32.Min(hi, v)) }

// OverlapPoint visits every body containing p (edges included).
func (w *World) OverlapPoint(p core.Vec2, mask Layer, visit func(BodyID)) {
	w.each(mask, p, p, core.Vec2{}, func(id BodyID, b *body) {
		if _, in := b.closest(p); in {
			visit(id)
		}
	})
}

// OverlapCircle visits every body the circle (c, r) overlaps or touches.
func (w *World) OverlapCircle(c core.Vec2, r float32, mask Layer, visit func(BodyID)) {
	w.each(mask, c, c, core.V2(r, r), func(id BodyID, b *body) {
		switch b.shape.Kind {
		case KindCircle:
			d := c.Sub(b.pos)
			rr := r + b.shape.R
			if d.Dot(d) <= rr*rr {
				visit(id)
			}
		case KindBox, KindSlope:
			q, _ := b.closest(c)
			d := c.Sub(q)
			if d.Dot(d) <= r*r {
				visit(id)
			}
		}
	})
}

// OverlapBox visits every body the axis-aligned box (centre c, half
// extents half) overlaps or touches.
func (w *World) OverlapBox(c, half core.Vec2, mask Layer, visit func(BodyID)) {
	lo, hi := c.Sub(half), c.Add(half)
	w.each(mask, c, c, half, func(id BodyID, b *body) {
		switch b.shape.Kind {
		case KindCircle:
			q := core.V2(clamp(b.pos.X, lo.X, hi.X), clamp(b.pos.Y, lo.Y, hi.Y))
			d := b.pos.Sub(q)
			if d.Dot(d) <= b.shape.R*b.shape.R {
				visit(id)
			}
		case KindBox:
			blo, bhi := b.pos.Sub(b.shape.Half), b.pos.Add(b.shape.Half)
			if lo.X <= bhi.X && blo.X <= hi.X && lo.Y <= bhi.Y && blo.Y <= hi.Y {
				visit(id)
			}
		case KindSlope:
			if d, _ := polyDepth(growBox(b.poly(), half), c); d >= 0 {
				visit(id)
			}
		}
	})
}

// Hit is a ray's first contact.
type Hit struct {
	Body   BodyID
	T      float32   // distance along the ray
	Point  core.Vec2 // where it hit
	Normal core.Vec2 // the surface normal at Point, facing the ray; zero when Inside
	Inside bool      // the ray started inside the body (T is 0)
}

// RayCast finds the first body along origin + t*dir for 0 ≤ t ≤ maxDist.
// dir must be normalized; a zero dir finds only a body containing origin.
func (w *World) RayCast(origin, dir core.Vec2, maxDist float32, mask Layer) (Hit, bool) {
	best := Hit{Body: NilBody}
	found := false
	end := origin.Add(dir.Scale(math32.Max(maxDist, 0)))
	w.each(mask, origin, end, core.Vec2{}, func(id BodyID, b *body) {
		t, pt, n, inside, ok := rayBody(b, origin, dir, maxDist)
		if !ok || (found && t >= best.T) {
			return
		}
		best = Hit{Body: id, T: t, Point: pt, Normal: n, Inside: inside}
		found = true
	})
	return best, found
}

// rayBody is where o + t·d first meets b: the distance, the contact point
// and the normal (each computed where it is most exact), and whether o is
// inside.
func rayBody(b *body, o, d core.Vec2, maxT float32) (t float32, pt, n core.Vec2, inside, ok bool) {
	t, n, inside, ok = rayBodyT(b, o, d, maxT)
	if !ok {
		return 0, core.Vec2{}, core.Vec2{}, false, false
	}
	if b.shape.Kind == KindCircle && !inside {
		pt, n = circleContact(b, o, d)
		return t, pt, n, false, true
	}
	return t, o.Add(d.Scale(t)), n, inside, true
}

// circleContact is the entry point and normal of a ray known to hit a
// circle, in float64 from the inputs: o + s·d̂ with s the unrounded
// distance, so a far ray's contact is not rebuilt from a float32 distance
// that rounded it away (a ray from 2·10⁷ meets a unit circle exactly at
// its edge, with an exact normal).
func circleContact(b *body, o, d core.Vec2) (core.Vec2, core.Vec2) {
	ux, uy, s := circleEntry(b, o, d)
	px := float64(o.X) + ux*s
	py := float64(o.Y) + uy*s
	nx, ny := px-float64(b.pos.X), py-float64(b.pos.Y)
	if l := math.Hypot(nx, ny); l > 0 {
		nx, ny = nx/l, ny/l
	}
	return core.V2(float32(px), float32(py)), core.V2(float32(nx), float32(ny))
}

// circleEntry is the ray's direction normalised in float64 and the
// distance along it to the circle's near side (a ray known to reach it).
func circleEntry(b *body, o, d core.Vec2) (ux, uy, s float64) {
	dl := math.Hypot(float64(d.X), float64(d.Y))
	ux, uy = float64(d.X)/dl, float64(d.Y)/dl
	mx, my := float64(o.X)-float64(b.pos.X), float64(o.Y)-float64(b.pos.Y)
	bq := mx*ux + my*uy
	hx, hy := mx-ux*bq, my-uy*bq
	r := float64(b.shape.R)
	disc := max(r*r-(hx*hx+hy*hy), 0)
	return ux, uy, max(-bq-math.Sqrt(disc), 0)
}

func rayBodyT(b *body, o, d core.Vec2, maxT float32) (t float32, n core.Vec2, inside, ok bool) {
	if _, in := b.closest(o); in {
		return 0, core.Vec2{}, true, true
	}
	if d == (core.Vec2{}) || maxT < 0 {
		return 0, core.Vec2{}, false, false
	}
	switch b.shape.Kind {
	case KindCircle:
		// |o + t d - c|² = r², d unit: t² + 2 t (m·d) + m·m - r² = 0.
		// The discriminant (m·d)² - (m·m - r²) is r² - |h|², h the offset
		// of the centre from the ray's closest approach. Computed as the
		// difference of two squares it cancels away the offset and the
		// radius far from the origin (both terms near 1e8 at 10000), so
		// it is taken from h directly.
		// In float64, from the inputs: the offset and the perpendicular
		// distance are differences of large numbers far from the origin,
		// and float32 loses the part that tells a near miss from a tangent
		// (a radius-1 circle at 10000 seen from a diagonal ray 1.0002 away).
		// The direction is normalised again in float64: a float32 unit
		// vector is not of unit length promoted, and far away the
		// difference reads as perpendicular distance.
		dl := math.Hypot(float64(d.X), float64(d.Y))
		ux, uy := float64(d.X)/dl, float64(d.Y)/dl
		mx, my := float64(o.X)-float64(b.pos.X), float64(o.Y)-float64(b.pos.Y)
		bq := mx*ux + my*uy
		hx, hy := mx-ux*bq, my-uy*bq
		r := float64(b.shape.R)
		disc := r*r - (hx*hx + hy*hy)
		if disc < 0 || bq > 0 { // no root, or the circle is behind
			return 0, core.Vec2{}, false, false
		}
		s := max(-bq-math.Sqrt(disc), 0) / dl // along d, as given
		if s > float64(maxT) {
			return 0, core.Vec2{}, false, false
		}
		return float32(s), core.Vec2{}, false, true // the normal: circleContact
	case KindBox:
		lo, hi := b.pos.Sub(b.shape.Half), b.pos.Add(b.shape.Half)
		tmin, tmax := float32(0), maxT
		var axis int
		var sgn float32
		for i, oi, di, l, h := 0, o.X, d.X, lo.X, hi.X; i < 2; i, oi, di, l, h = i+1, o.Y, d.Y, lo.Y, hi.Y {
			if di == 0 {
				if oi < l || oi > h {
					return 0, core.Vec2{}, false, false
				}
				continue
			}
			t1, t2 := (l-oi)/di, (h-oi)/di
			s := float32(-1) // entering through the low face: the normal points down the axis
			if t1 > t2 {
				t1, t2, s = t2, t1, 1
			}
			if t1 > tmin {
				tmin, axis, sgn = t1, i, s
			}
			tmax = math32.Min(tmax, t2)
			if tmin > tmax {
				return 0, core.Vec2{}, false, false
			}
		}
		if axis == 0 {
			n = core.V2(sgn, 0)
		} else {
			n = core.V2(0, sgn)
		}
		return tmin, n, false, true
	case KindSlope:
		if t, n, ok := rayPoly(o, d, b.poly(), maxT, true); ok {
			return t, n, false, true
		}
	}
	return 0, core.Vec2{}, false, false
}
