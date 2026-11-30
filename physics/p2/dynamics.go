package p2

import (
	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// Dynamic bodies (roadmap G2-14): bodies with mass that gravity and
// impulses move and that collide with each other and with the static
// bodies, with friction and restitution. Shapes do not rotate (circles
// and axis-aligned boxes): a contact pushes along its normal and rubs
// along its tangent, nothing turns.
//
// The rules:
//
//   - Step(dt) applies gravity to dynamic bodies, finds every touching
//     pair (one of them dynamic; areas and one-way platforms excluded;
//     each must collide with the other's layers, CollideMask), solves the
//     contacts' velocities with sequential impulses — Iterations passes,
//     the normal impulse never pulling, friction bounded by μ times it
//     (μ the geometric mean of the two bodies') — moves the bodies, then
//     pushes remaining overlaps apart (positional correction past a small
//     slop), so a stack comes to rest.
//   - Restitution e (the larger of the two) gives a separating speed of
//     e times the approaching one, for impacts faster than
//     RestitutionThreshold; slower ones settle (no endless micro-bounce).
//   - Contacts are found anew every step and nothing is carried between
//     steps, so changing a body's shape, layers, collide mask or removing
//     it takes effect on the next step: there are no stale contacts.
//   - Static bodies (Add) do not move but take part: a dynamic body rests
//     on them, with their Material.

// Material is a body's surface.
type Material struct {
	Friction    float32 // μ, 0 frictionless
	Restitution float32 // e, 0 dead, 1 elastic
}

// Gravity, Iterations and the solver's tolerances.
const (
	Iterations           = 24
	RestitutionThreshold = 1.0   // m/s
	contactSlop          = 0.005 // overlap left uncorrected (m)
	correction           = 0.8   // share of the overlap past the slop removed per pass
)

// AddDynamic inserts a body of mass (> 0) that moves.
func (w *World) AddDynamic(s Shape, pos core.Vec2, layer Layer, mass float32, m Material) BodyID {
	id := w.Add(s, pos, layer)
	b := &w.bodies[id.index]
	b.dynamic, b.invMass, b.mat = true, 1/mass, m
	return id
}

// SetMaterial sets a body's surface (static or dynamic).
func (w *World) SetMaterial(id BodyID, m Material) bool {
	b := w.get(id)
	if b == nil {
		return false
	}
	b.mat = m
	return true
}

// SetShape changes a body's shape.
func (w *World) SetShape(id BodyID, s Shape) bool {
	b := w.get(id)
	if b == nil {
		return false
	}
	b.shape = s
	return true
}

// SetCollideMask sets the layers a body collides with (zero: all).
func (w *World) SetCollideMask(id BodyID, mask Layer) bool {
	b := w.get(id)
	if b == nil {
		return false
	}
	b.collide = mask
	return true
}

// Velocity is a body's velocity (zero for a static one).
func (w *World) Velocity(id BodyID) (core.Vec2, bool) {
	if b := w.get(id); b != nil {
		return b.vel, true
	}
	return core.Vec2{}, false
}

// SetVelocity sets a dynamic body's velocity.
func (w *World) SetVelocity(id BodyID, v core.Vec2) bool {
	b := w.get(id)
	if b == nil || !b.dynamic {
		return false
	}
	b.vel = v
	return true
}

// ApplyImpulse changes a dynamic body's velocity by impulse/mass.
func (w *World) ApplyImpulse(id BodyID, impulse core.Vec2) bool {
	b := w.get(id)
	if b == nil || !b.dynamic {
		return false
	}
	b.vel = b.vel.Add(impulse.Scale(b.invMass))
	return true
}

func (b *body) collideMask() Layer {
	if b.collide == 0 {
		return LayerAll
	}
	return b.collide
}

type contact struct {
	a, b        *body
	n           core.Vec2 // from a to b
	depth       float32
	bias        float32 // the target separating speed (restitution)
	jn, jt      float32 // accumulated impulses
	invMassSum  float32
	friction    float32
	restitution float32
}

// Step advances the dynamic bodies by dt.
func (w *World) Step(dt float32) {
	if dt <= 0 {
		return
	}
	for i := range w.bodies {
		if b := &w.bodies[i]; b.live && b.dynamic {
			b.vel = b.vel.Add(w.Gravity.Scale(dt))
		}
	}
	cs := w.contacts()
	for i := range cs {
		c := &cs[i]
		if vn := c.b.vel.Sub(c.a.vel).Dot(c.n); -vn > RestitutionThreshold {
			c.bias = -c.restitution * vn
		}
	}
	for it := 0; it < Iterations; it++ {
		for i := range cs {
			c := &cs[i]
			rel := c.b.vel.Sub(c.a.vel)
			// Normal: accumulate, never pulling.
			vn := rel.Dot(c.n)
			j := (c.bias - vn) / c.invMassSum
			old := c.jn
			c.jn = math32.Max(old+j, 0)
			j = c.jn - old
			c.a.vel = c.a.vel.Sub(c.n.Scale(j * c.a.invMass))
			c.b.vel = c.b.vel.Add(c.n.Scale(j * c.b.invMass))
			// Friction: along the tangent, within μ·jn.
			rel = c.b.vel.Sub(c.a.vel)
			t := core.V2(-c.n.Y, c.n.X)
			vt := rel.Dot(t)
			jt := -vt / c.invMassSum
			oldT := c.jt
			lim := c.friction * c.jn
			c.jt = clamp(oldT+jt, -lim, lim)
			jt = c.jt - oldT
			c.a.vel = c.a.vel.Sub(t.Scale(jt * c.a.invMass))
			c.b.vel = c.b.vel.Add(t.Scale(jt * c.b.invMass))
		}
		w.solveJointVelocities(dt)
	}
	for i := range w.bodies {
		if b := &w.bodies[i]; b.live && b.dynamic {
			b.pos = b.pos.Add(b.vel.Scale(dt))
		}
	}
	// Positional correction: push what still overlaps apart and pull
	// joints back to length.
	for pass := 0; pass < 8; pass++ {
		for _, c := range w.contacts() {
			if c.depth <= contactSlop {
				continue
			}
			push := c.n.Scale((c.depth - contactSlop) * correction / c.invMassSum)
			c.a.pos = c.a.pos.Sub(push.Scale(c.a.invMass))
			c.b.pos = c.b.pos.Add(push.Scale(c.b.invMass))
		}
		w.correctJointPositions()
	}
}

// contacts lists the touching pairs with at least one dynamic body.
func (w *World) contacts() []contact {
	var out []contact
	for i := range w.bodies {
		a := &w.bodies[i]
		if !a.live || a.area || a.oneWay {
			continue
		}
		for j := i + 1; j < len(w.bodies); j++ {
			b := &w.bodies[j]
			if !b.live || b.area || b.oneWay || (!a.dynamic && !b.dynamic) {
				continue
			}
			if a.collideMask()&b.layer == 0 || b.collideMask()&a.layer == 0 {
				continue
			}
			n, depth, ok := collide(a, b)
			if !ok {
				continue
			}
			out = append(out, contact{a: a, b: b, n: n, depth: depth, invMassSum: a.invMass + b.invMass,
				friction:    math32.Sqrt(a.mat.Friction * b.mat.Friction),
				restitution: math32.Max(a.mat.Restitution, b.mat.Restitution)})
		}
	}
	return out
}

// collide is the contact between two shapes: the normal from a to b and
// the penetration depth.
func collide(a, b *body) (core.Vec2, float32, bool) {
	switch {
	case a.shape.Kind == KindSlope && b.shape.Kind == KindSlope:
		return core.Vec2{}, 0, false
	case a.shape.Kind == KindSlope:
		return slopeContact(a, b)
	case b.shape.Kind == KindSlope:
		n, depth, ok := slopeContact(b, a)
		return n.Scale(-1), depth, ok
	case a.shape.Kind == KindCircle && b.shape.Kind == KindCircle:
		d := b.pos.Sub(a.pos)
		r := a.shape.R + b.shape.R
		l := d.Length()
		if l >= r {
			return core.Vec2{}, 0, false
		}
		if l == 0 {
			return core.V2(0, 1), r, true
		}
		return d.Scale(1 / l), r - l, true
	case a.shape.Kind == KindBox && b.shape.Kind == KindBox:
		d := b.pos.Sub(a.pos)
		ox := a.shape.Half.X + b.shape.Half.X - math32.Abs(d.X)
		oy := a.shape.Half.Y + b.shape.Half.Y - math32.Abs(d.Y)
		if ox <= 0 || oy <= 0 {
			return core.Vec2{}, 0, false
		}
		if oy <= ox { // the shallower axis; ties vertical (stacks)
			return core.V2(0, sign(d.Y)), oy, true
		}
		return core.V2(sign(d.X), 0), ox, true
	case a.shape.Kind == KindBox: // box a, circle b
		n, depth, ok := boxCircle(a, b)
		return n, depth, ok
	default: // circle a, box b
		n, depth, ok := boxCircle(b, a)
		return n.Scale(-1), depth, ok
	}
}

// boxCircle is the contact from box to circle.
func boxCircle(box, circle *body) (core.Vec2, float32, bool) {
	q, inside := box.closest(circle.pos)
	r := circle.shape.R
	if !inside {
		d := circle.pos.Sub(q)
		l := d.Length()
		if l >= r {
			return core.Vec2{}, 0, false
		}
		return d.Scale(1 / l), r - l, true
	}
	// The centre is inside: out through the nearest face.
	off := circle.pos.Sub(box.pos)
	ox := box.shape.Half.X - math32.Abs(off.X)
	oy := box.shape.Half.Y - math32.Abs(off.Y)
	if oy <= ox {
		return core.V2(0, sign(off.Y)), oy + r, true
	}
	return core.V2(sign(off.X), 0), ox + r, true
}

func sign(v float32) float32 {
	if v < 0 {
		return -1
	}
	return 1
}
