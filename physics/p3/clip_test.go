package p3

import (
	"math/rand"
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// Two box faces turned against each other overlap in a polygon of up to
// eight corners. The four contacts kept must reach round all of it: the
// middle of the overlap has to lie inside them, or the upper box has a side
// with nothing under it.
func TestFaceContactsReachAllRound(t *testing.T) {
	for deg := range 90 {
		a := &body{shape: Box(core.V3(0.5, 0.5, 0.5)), dyn: &dynBody{}}
		b := &body{shape: Box(core.V3(0.5, 0.5, 0.5)), pos: core.V3(0.02, 0.999, 0.01)}
		a.rot = core.QuatIdentity()
		b.rot = core.QuatAxisAngle(core.V3(0, 1, 0), float32(deg)*math32.Pi/180)
		m := manifold{a: a, b: b}
		if !boxBox(&m) || len(m.pts) != 4 {
			t.Fatalf("%d degrees: %d contacts, want 4", deg, len(m.pts))
		}
		mid := core.V3(0.01, 0, 0.005)
		for i := range m.pts {
			p, q := m.pts[i].point, m.pts[(i+1)%4].point
			// The middle is on the same side of every edge, and well in.
			if (q.X-p.X)*(mid.Z-p.Z)-(q.Z-p.Z)*(mid.X-p.X) < 0.2 {
				t.Fatalf("%d degrees: the middle is outside the contacts' edge %v to %v", deg, p, q)
			}
		}
	}
}

// Ten boxes put down a tenth of a millimetre out of line stand, and go to
// sleep, whichever way they are out. They used to fall in most runs.
func TestTowersStandFromUnevenStarts(t *testing.T) {
	for seed := range 10 {
		rng := rand.New(rand.NewSource(int64(seed)))
		w := NewWorld()
		w.AddBody(Box(core.V3(20, 0.5, 20)), core.V3(0, -0.5, 0), core.QuatIdentity(), 1)
		var ids []BodyID
		for i := range 10 {
			ids = append(ids, w.AddDynamicBody(Box(core.V3(0.5, 0.5, 0.5)),
				core.V3((rng.Float32()-0.5)*1e-4, 0.5+float32(i)*1.001, (rng.Float32()-0.5)*1e-4),
				core.QuatIdentity(), 1, DefaultMaterial, 1))
		}
		stepN(w, 1000)
		for i, id := range ids {
			p, _, _ := w.Pose(id)
			if math32.Abs(p.X) > 0.1 || math32.Abs(p.Z) > 0.1 || math32.Abs(p.Y-0.5-float32(i)) > 0.1 || !w.Asleep(id) {
				t.Fatalf("start %d: box %d is at %v, asleep %v", seed, i, p, w.Asleep(id))
			}
		}
	}
}
