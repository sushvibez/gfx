package p3

import (
	"math/rand"
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// The rows prepared for a step do what an impulse at the contact does when
// it is worked out from the bodies' poses: the same speeds, the same changes
// of velocity and spin, and a unit of mass that closes the speed exactly.
// The pair is moved between rounds, so a term kept from the step before
// shows; and one side in turn is static or asleep, which nothing may move.
func TestRowsMatchDirectImpulses(t *testing.T) {
	rng := rand.New(rand.NewSource(2))
	rv := func(s float32) core.Vec3 {
		return core.V3(rng.Float32()-0.5, rng.Float32()-0.5, rng.Float32()-0.5).Scale(2 * s)
	}
	near := func(a, b core.Vec3) bool { return a.Sub(b).Length() < 1e-4*(1+b.Length()) }
	for round, other := range []string{"awake", "static", "asleep"} {
		w := NewWorld()
		ai := w.AddDynamicBody(Box(core.V3(0.5, 0.2, 0.9)), core.Vec3{}, core.QuatIdentity(), 2, DefaultMaterial, 1)
		bi := w.AddBody(Box(core.V3(0.3, 0.6, 0.4)), core.Vec3{}, core.QuatIdentity(), 1)
		if other != "static" {
			w.RemoveBody(bi)
			bi = w.AddDynamicBody(Box(core.V3(0.3, 0.6, 0.4)), core.Vec3{}, core.QuatIdentity(), 0.7, DefaultMaterial, 1)
		}
		a, b := w.get(ai), w.get(bi)
		if other == "asleep" {
			b.dyn.asleep = true
		}
		w.sortAwake()
		for range 100 {
			w.SetPose(ai, rv(1), core.QuatAxisAngle(rv(1).Normalize(), rng.Float32()*6))
			w.SetPose(bi, rv(1), core.QuatAxisAngle(rv(1).Normalize(), rng.Float32()*6))
			a.dyn.vel, a.dyn.angVel = rv(3), rv(3)
			if other == "awake" {
				b.dyn.vel, b.dyn.angVel = rv(3), rv(3)
			}
			n := rv(1).Normalize()
			m := manifold{a: a, b: b, normal: n}
			m.tangent[0], m.tangent[1] = tangentBasis(n)
			m.add(rv(1), 0.01)
			ms := []manifold{m}
			w.prepare(ms, dt)
			c, va, vb := &ms[0].pts[0], ms[0].va, ms[0].vb

			for k, dir := range [3]core.Vec3{n, m.tangent[0], m.tangent[1]} {
				// Directly: v + w x r, and R * diag * R^T * (r x impulse).
				type motion struct{ v, w core.Vec3 }
				at := func(b *body) (mo motion) {
					if b.dyn != nil {
						mo = motion{b.dyn.vel, b.dyn.angVel}
					}
					return mo
				}
				push := func(b *body, imp core.Vec3) motion {
					mo := at(b)
					if b.dyn == nil || b.dyn.asleep {
						return mo
					}
					l := b.inv.Rotate(c.point.Sub(b.pos).Cross(imp))
					l = core.V3(l.X*b.dyn.invIL.X, l.Y*b.dyn.invIL.Y, l.Z*b.dyn.invIL.Z)
					return motion{mo.v.Add(imp.Scale(b.dyn.invMass)), mo.w.Add(b.rot.Rotate(l))}
				}
				speed := func(ma, mb motion) float32 {
					return mb.v.Add(mb.w.Cross(c.point.Sub(b.pos))).Sub(ma.v.Add(ma.w.Cross(c.point.Sub(a.pos)))).Dot(dir)
				}
				r := &c.rows[k]
				was := speed(at(a), at(b))
				if got := r.speed(va, vb, dir); math32.Abs(got-was) > 1e-4*(1+math32.Abs(was)) {
					t.Fatalf("%s, row %d: speed %v, directly %v", other, k, got, was)
				}
				j := -was * r.mass // the impulse that stops the two along dir
				wantA, wantB := push(a, dir.Scale(-j)), push(b, dir.Scale(j))
				r.push(va, vb, dir, j)
				gotA, gotB := at(a), at(b)
				if !near(gotA.v, wantA.v) || !near(gotA.w, wantA.w) || !near(gotB.v, wantB.v) || !near(gotB.w, wantB.w) {
					t.Fatalf("%s, row %d: after the impulse %v %v, directly %v %v", other, k, gotA, gotB, wantA, wantB)
				}
				if left := speed(gotA, gotB); math32.Abs(left) > 1e-3 {
					t.Fatalf("%s, row %d: the bodies still part at %v", other, k, left)
				}
			}
		}
		if w.still.vel != (core.Vec3{}) || w.still.angVel != (core.Vec3{}) {
			t.Fatalf("round %d: static bodies move at %v", round, w.still)
		}
	}
}
