package p3

// Sequential-impulse contact solver (PGS): per contact point, a normal
// impulse (accumulated, clamped ≥ 0, with Baumgarte position bias and
// restitution) and two friction impulses clamped by the Coulomb cone.
// Static/kinematic bodies participate with infinite mass (zero inverse).

import (
	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

const (
	baumgarte = 0.2   // position-error feedback fraction per step
	slop      = 0.005 // penetration allowed before correction (m)
	restVel   = 0.5   // relative speed below which restitution is ignored
)

// row is one direction the velocities of two bodies are held along, at one
// point of each: what a unit impulse does, worked out once per step so that
// the iterations only multiply and add.
type row struct {
	armA, armB   core.Vec3 // lever arm x direction
	spinA, spinB core.Vec3 // the change of spin by a unit impulse
	mass         float32   // effective mass; 0 when neither body can move
}

// invMass is the body's inverse mass to the solver: none when it is static
// or asleep.
func invMass(b *body) float32 {
	if b.dyn == nil || b.dyn.asleep {
		return 0
	}
	return b.dyn.invMass
}

// massAlong is invMass for a push along dir, which a body locked along an
// axis gives way to only in part.
func massAlong(b *body, dir core.Vec3) float32 {
	m := invMass(b)
	if m > 0 && b.dyn.lockMove != 0 {
		d := dir.Mul(b.dyn.free)
		return m * d.Dot(d)
	}
	return m
}

// makeRow prepares the direction dir between a and b, at rA and rB from
// their centres.
func makeRow(a, b *body, rA, rB, dir core.Vec3) row {
	r := row{armA: rA.Cross(dir), armB: rB.Cross(dir)}
	k := massAlong(a, dir) + massAlong(b, dir)
	if invMass(a) > 0 {
		r.spinA = a.dyn.invIW.mul(r.armA)
		k += r.armA.Dot(r.spinA)
	}
	if invMass(b) > 0 {
		r.spinB = b.dyn.invIW.mul(r.armB)
		k += r.armB.Dot(r.spinB)
	}
	if k > 0 {
		r.mass = 1 / k
	}
	return r
}

// speed is how fast b moves away from a along the row's direction.
func (r *row) speed(a, b *dynBody, dir core.Vec3) float32 {
	return b.vel.Sub(a.vel).Dot(dir) + b.angVel.Dot(r.armB) - a.angVel.Dot(r.armA)
}

// push applies an impulse of size j along the row, to b and against a.
func (r *row) push(a, b *dynBody, dir core.Vec3, j float32) {
	a.vel = a.vel.Sub(dir.Mul(a.solveMass.Scale(j)))
	a.angVel = a.angVel.Sub(r.spinA.Scale(j))
	b.vel = b.vel.Add(dir.Mul(b.solveMass.Scale(j)))
	b.angVel = b.angVel.Add(r.spinB.Scale(j))
}

// symMat is a symmetric 3x3 matrix.
type symMat struct{ xx, yy, zz, xy, xz, yz float32 }

func (m *symMat) mul(v core.Vec3) core.Vec3 {
	return core.V3(
		m.xx*v.X+m.xy*v.Y+m.xz*v.Z,
		m.xy*v.X+m.yy*v.Y+m.yz*v.Z,
		m.xz*v.X+m.yz*v.Y+m.zz*v.Z)
}

// worldInertia turns a local diagonal by a rotation: R * diag(d) * R^T.
func worldInertia(rot core.Quat, d core.Vec3) symMat {
	x, y, z := rot.Rotate(core.V3(1, 0, 0)), rot.Rotate(core.V3(0, 1, 0)), rot.Rotate(core.V3(0, 0, 1))
	dx, dy, dz := x.Scale(d.X), y.Scale(d.Y), z.Scale(d.Z)
	return symMat{
		xx: dx.X*x.X + dy.X*y.X + dz.X*z.X,
		yy: dx.Y*x.Y + dy.Y*y.Y + dz.Y*z.Y,
		zz: dx.Z*x.Z + dy.Z*y.Z + dz.Z*z.Z,
		xy: dx.X*x.Y + dy.X*y.Y + dz.X*z.Y,
		xz: dx.X*x.Z + dy.X*y.Z + dz.X*z.Z,
		yz: dx.Y*x.Z + dy.Y*y.Z + dz.Y*z.Z,
	}
}

// motion is what the solver moves of a body. A static one has a motion that
// stays zero, so the solver needs no case for it.
func (w *World) motion(b *body) *dynBody {
	if b.dyn == nil {
		return &w.still
	}
	b.dyn.solveMass = b.dyn.free.Scale(invMass(b)) // a sleeping body was not prepared
	return b.dyn
}

// cachedContact persists a contact's accumulated impulses across steps
// (warm starting) — deep stacks never converge from zero in velIterations
// (16) iterations.
type cachedContact struct {
	pos          core.Vec3
	jn, jt0, jt1 float32
}

type cachedManifold struct {
	key uint64
	n   int32
	pts [4]cachedContact
}

// warmTol² — a cached point this close to a new one is the same contact.
const warmTol2 = 0.02 * 0.02

// prepare computes per-contact effective masses and bias terms from the
// pre-solve velocities, THEN warm starts every point in a second pass —
// restitution measured after another contact's warm impulse would see a
// fake approach velocity and inject energy every step.
func (w *World) prepare(ms []manifold, dt float32) {
	for _, i := range w.awake {
		b := &w.bodies[i]
		b.dyn.invIW = b.spinMass()
	}
	for i := range ms {
		m := &ms[i]
		m.va, m.vb = w.motion(m.a), w.motion(m.b)
		m.give = massAlong(m.a, m.normal) + massAlong(m.b, m.normal)
		for j := range m.n {
			c := &m.pts[j]
			rA, rB := c.point.Sub(m.a.pos), c.point.Sub(m.b.pos)
			c.rows[0] = makeRow(m.a, m.b, rA, rB, m.normal)
			c.rows[1] = makeRow(m.a, m.b, rA, rB, m.tangent[0])
			c.rows[2] = makeRow(m.a, m.b, rA, rB, m.tangent[1])

			// Position bias (solved on pseudo velocities) + restitution
			// (solved on real velocities, fast approaches only).
			c.bias = baumgarte / dt * math32.Max(c.pen-slop, 0)
			vn := c.rows[0].speed(m.va, m.vb, m.normal)
			c.restBias = 0
			if vn < -restVel {
				c.restBias = -m.rest * vn
			}
		}
	}
	for i := range ms {
		m := &ms[i]
		var prev *cachedManifold
		if pi, ok := w.contactIdx[m.key]; ok {
			prev = &w.contactCache[pi]
		}
		if prev == nil {
			continue
		}
		for j := range m.n {
			c := &m.pts[j]
			for k := int32(0); k < prev.n; k++ {
				p := &prev.pts[k]
				d := p.pos.Sub(c.point)
				if d.Dot(d) > warmTol2 {
					continue
				}
				c.jn, c.jt[0], c.jt[1] = p.jn, p.jt0, p.jt1
				c.rows[0].push(m.va, m.vb, m.normal, c.jn)
				c.rows[1].push(m.va, m.vb, m.tangent[0], c.jt[0])
				c.rows[2].push(m.va, m.vb, m.tangent[1], c.jt[1])
				break
			}
		}
	}
}

// storeContacts snapshots this step's impulses for the next warm start.
func (w *World) storeContacts(ms []manifold) {
	w.contactCache = w.contactCache[:0]
	if w.contactIdx == nil {
		w.contactIdx = make(map[uint64]int32)
	}
	clear(w.contactIdx)
	for i := range ms {
		m := &ms[i]
		cm := cachedManifold{key: m.key, n: int32(m.n)}
		for j := range m.n {
			c := &m.pts[j]
			cm.pts[j] = cachedContact{pos: c.point, jn: c.jn, jt0: c.jt[0], jt1: c.jt[1]}
		}
		w.contactIdx[m.key] = int32(len(w.contactCache))
		w.contactCache = append(w.contactCache, cm)
	}
}

// solveManifold runs one impulse iteration over a manifold.
func solveManifold(m *manifold) {
	for j := range m.n {
		c := &m.pts[j]

		// Normal impulse (accumulate, clamp ≥ 0).
		r := &c.rows[0]
		dJ := r.mass * (c.restBias - r.speed(m.va, m.vb, m.normal))
		old := c.jn
		c.jn = math32.Max(old+dJ, 0)
		r.push(m.va, m.vb, m.normal, c.jn-old)

		// Friction along both tangents, clamped by the Coulomb cone.
		maxF := m.friction * c.jn
		for t := 0; t < 2; t++ {
			r = &c.rows[1+t]
			dF := -r.mass * r.speed(m.va, m.vb, m.tangent[t])
			oldF := c.jt[t]
			c.jt[t] = clampf(oldF+dF, -maxF, maxF)
			r.push(m.va, m.vb, m.tangent[t], c.jt[t]-oldF)
		}
	}
}

// solvePosition runs one split-impulse iteration: penetration is resolved
// with pseudo velocities that move bodies at integration but carry no
// kinetic energy into the next step. It is linear-only: angular position
// correction makes stacked boxes tilt a little every step and "walk"
// sideways — rolling that friction (a velocity constraint) can never resist.
func solvePosition(m *manifold) {
	if m.give <= 0 {
		return
	}
	for j := range m.n {
		c := &m.pts[j]
		if c.bias == 0 {
			continue
		}
		dJ := (c.bias - m.vb.pvel.Sub(m.va.pvel).Dot(m.normal)) / m.give
		old := c.jbn
		c.jbn = math32.Max(old+dJ, 0)
		imp := m.normal.Scale(c.jbn - old)
		m.va.pvel = m.va.pvel.Sub(imp.Mul(m.va.solveMass))
		m.vb.pvel = m.vb.pvel.Add(imp.Mul(m.vb.solveMass))
	}
}
