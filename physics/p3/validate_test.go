package p3

import (
	"testing"

	"github.com/sushvibez/gfx/core"
)

const vdt = float32(1) / 60

// TestFastObjectsDoNotTunnel (roadmap G3-19): the collision contract — a
// dynamic sphere or box moving more than half its (inscribed) radius in a
// step is swept and stops at the first surface — holds against a 4 cm
// wall from 10 to 1000 m/s; at those speeds the plain step would jump
// straight over the wall.
func TestFastObjectsDoNotTunnel(t *testing.T) {
	for _, shape := range []Shape{Sphere(0.1), Box(core.V3(0.1, 0.1, 0.1))} {
		for _, speed := range []float32{10, 100, 300, 1000} {
			w := NewWorld()
			w.SetGravity(core.Vec3{})
			w.AddBody(Box(core.V3(0.02, 2, 2)), core.V3(5, 0, 0), core.QuatIdentity(), 1)
			b := w.AddDynamicBody(shape, core.Vec3{}, core.QuatIdentity(), 1, Material{}, 1)
			w.SetVelocity(b, core.V3(speed, 0, 0))
			for i := 0; i < 120; i++ {
				w.Step(vdt)
				p, _, _ := w.Pose(b)
				if p.X > 5-0.02 {
					t.Fatalf("%v at %v m/s: passed into or through the wall, x %.3f at step %d", shape.Kind, speed, p.X, i)
				}
			}
		}
	}
}

// TestTunnelsWithoutSweep: the same throws without the sweep go through
// the wall at speed — what the contract above prevents.
func TestTunnelsWithoutSweep(t *testing.T) {
	w := NewWorld()
	w.noCCD = true
	w.SetGravity(core.Vec3{})
	w.AddBody(Box(core.V3(0.02, 2, 2)), core.V3(5, 0, 0), core.QuatIdentity(), 1)
	b := w.AddDynamicBody(Sphere(0.1), core.Vec3{}, core.QuatIdentity(), 1, Material{}, 1)
	w.SetVelocity(b, core.V3(300, 0, 0))
	for i := 0; i < 10; i++ {
		w.Step(vdt)
	}
	if p, _, _ := w.Pose(b); p.X < 5 {
		t.Fatalf("without the sweep the sphere stopped at x %.2f: the tunnelling test proves nothing", p.X)
	}
}

// TestBallJointTolerance: a pendulum on a world anchor and a three-link
// chain under gravity keep their joints together within a centimetre
// while they swing for five seconds.
func TestBallJointTolerance(t *testing.T) {
	w := NewWorld()
	bob := w.AddDynamicBody(Sphere(0.2), core.V3(2, 5, 0), core.QuatIdentity(), 1, Material{}, 1)
	pend, ok := w.AddBallJoint(bob, NilBody, core.V3(0, 5, 0))
	if !ok {
		t.Fatal("AddBallJoint")
	}
	var links []BodyID
	var chain []JointID
	prev := NilBody
	for i := 0; i < 3; i++ {
		l := w.AddDynamicBody(Box(core.V3(0.1, 0.25, 0.1)), core.V3(10, 4.75-0.5*float32(i), 0), core.QuatIdentity(), 1, Material{}, 2)
		anchor := core.V3(10, 5-0.5*float32(i), 0)
		j, _ := w.AddBallJoint(l, prev, anchor)
		chain = append(chain, j)
		links, prev = append(links, l), l
	}
	w.SetVelocity(links[2], core.V3(0, 0, 3)) // set the chain swinging
	worst := float32(0)
	for i := 0; i < 300; i++ {
		w.Step(vdt)
		for _, j := range append([]JointID{pend}, chain...) {
			e, _ := w.JointError(j)
			worst = max(worst, e)
		}
	}
	p, _, _ := w.Pose(bob)
	if d := p.Sub(core.V3(0, 5, 0)).Length(); d < 1.95 || d > 2.05 {
		t.Errorf("the pendulum bob is %.3f from its anchor, want 2", d)
	}
	t.Logf("worst joint separation over 5 s: %.4f m", worst)
	if worst > 0.01 {
		t.Errorf("worst joint separation %.4f m, want under 1 cm", worst)
	}
}

// TestRemovalCleansConstraints: removing a body removes its joints and its
// cached contacts; the body reusing its slot starts with neither, and the
// old joint handles stay invalid.
func TestRemovalCleansConstraints(t *testing.T) {
	w := NewWorld()
	w.AddBody(Box(core.V3(10, 0.5, 10)), core.V3(0, -0.5, 0), core.QuatIdentity(), 1)
	a := w.AddDynamicBody(Sphere(0.3), core.V3(0, 0.3, 0), core.QuatIdentity(), 1, Material{}, 1)
	b := w.AddDynamicBody(Sphere(0.3), core.V3(3, 2, 0), core.QuatIdentity(), 1, Material{}, 1)
	ja, _ := w.AddBallJoint(a, b, core.V3(1.5, 1.15, 0))
	jw, _ := w.AddBallJoint(b, NilBody, core.V3(3, 3, 0))
	for i := 0; i < 30; i++ {
		w.Step(vdt) // a rests on the floor: its contact is cached
	}
	if len(w.contactIdx) == 0 {
		t.Fatal("no cached contacts: the test proves nothing")
	}
	w.RemoveBody(a)
	if w.JointValid(ja) || !w.JointValid(jw) || w.JointCount() != 1 {
		t.Fatalf("after removing a: joint a-b valid %v, b-world valid %v, count %d", w.JointValid(ja), w.JointValid(jw), w.JointCount())
	}
	for k := range w.contactIdx {
		if int32(k>>32) == a.index || int32(k&0xffffffff) == a.index {
			t.Fatalf("a cached contact of the removed body survived: %x", k)
		}
	}
	c := w.AddDynamicBody(Sphere(0.3), core.V3(0, 0.3, 0), core.QuatIdentity(), 1, Material{}, 1)
	if c.index != a.index {
		t.Fatalf("slot not reused (%v, %v)", c, a)
	}
	j2, _ := w.AddBallJoint(c, NilBody, core.V3(0, 1, 0))
	if w.JointValid(ja) || j2 == ja {
		t.Error("a reused slot revived the old joint handle")
	}
	w.RemoveBody(b)
	if w.JointValid(jw) || w.JointCount() != 1 {
		t.Errorf("after removing b: joint count %d", w.JointCount())
	}
	for i := 0; i < 60; i++ {
		w.Step(vdt)
	}
}
