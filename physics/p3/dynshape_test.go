package p3

import (
	"testing"

	"github.com/sushvibez/gfx/core"
)

// TestDynamicShapes: a body added as dynamic is held up by a floor, or is
// refused. A capsule, hull or mesh has no narrowphase as a moving shape
// and used to fall through the world; now it gets NilBody and the world is
// left as it was, while the same shapes still work as static bodies.
func TestDynamicShapes(t *testing.T) {
	hull := NewConvexHull(boxCorners(core.V3(0.5, 0.5, 0.5)))
	if hull == nil {
		t.Fatal("no hull")
	}
	mesh := NewTriMesh([]core.Vec3{{X: -1}, {X: 1}, {Z: 1}}, []uint32{0, 1, 2})
	for _, c := range []struct {
		name    string
		shape   Shape
		dynamic bool
	}{
		{"sphere", Sphere(0.5), true},
		{"box", Box(core.V3(0.5, 0.5, 0.5)), true},
		{"capsule", Capsule(0.5, 0.5), false},
		{"hull", Hull(hull), false},
		{"mesh", Mesh(mesh), false},
	} {
		w := NewWorld()
		w.AddBody(Box(core.V3(10, 0.5, 10)), core.V3(0, -0.5, 0), core.QuatIdentity(), 1)
		id := w.AddDynamicBody(c.shape, core.V3(0, 1.5, 0), core.QuatIdentity(), 1, DefaultMaterial, 1)
		if !c.dynamic {
			if id != NilBody || len(w.bodies) != 1 {
				t.Errorf("%s: accepted as dynamic (%v, %d bodies)", c.name, id, len(w.bodies))
			}
			if w.get(w.AddBody(c.shape, core.V3(5, 1, 0), core.QuatIdentity(), 1)) == nil {
				t.Errorf("%s: refused as a static body", c.name)
			}
		}
		for i := 0; i < 120; i++ {
			w.Step(vdt)
		}
		// NilBody is an ordinary stale handle to everything else.
		w.ApplyImpulse(id, core.V3(0, 1, 0))
		p, _, live := w.Pose(id)
		if live != c.dynamic || (live && p.Y < 0.4) {
			t.Errorf("%s: live %v at y %.2f after two seconds over a floor", c.name, live, p.Y)
		}
	}
}
