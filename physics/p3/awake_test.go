package p3

import (
	"slices"
	"testing"

	"github.com/sushvibez/gfx/core"
)

// The list of awake bodies is the bodies that are awake, through sleeping,
// waking, adding, removing and slots used again; and the pairs found from it
// are the ones a look at every body finds, in the same order.
func TestAwakeListMatchesBodies(t *testing.T) {
	s := newMixedScene()
	w := s.w
	var slept, sleepingOwners int
	for i := range 1600 {
		s.tick(i)
		w.sortAwake()
		var awake []int32
		for j := range w.bodies {
			if b := &w.bodies[j]; b.live && b.dyn != nil {
				if b.dyn.asleep {
					slept++
				} else {
					awake = append(awake, int32(j))
				}
			}
		}
		if !slices.Equal(w.awake, awake) {
			t.Fatalf("step %d: the list is %v, awake are %v", i, w.awake, awake)
		}
		w.refresh()
		w.collectManifolds()
		var pairs []uint64
		for j := range w.bodies {
			a := &w.bodies[j]
			if !a.live || a.dyn == nil {
				continue
			}
			for _, k := range w.overlapping(int32(j), 0.01) {
				b := &w.bodies[k]
				if b.dyn != nil && int(k) < j || a.dyn.asleep && (b.dyn == nil || b.dyn.asleep) {
					continue
				}
				if a.dyn.asleep {
					sleepingOwners++
				}
				pairs = append(pairs, uint64(j)<<32|uint64(k))
			}
		}
		if !slices.Equal(w.pairs, pairs) {
			t.Fatalf("step %d: %d pairs from the awake list, %d from every body", i, len(w.pairs), len(pairs))
		}
	}
	if slept == 0 || sleepingOwners == 0 {
		t.Fatalf("%d bodies slept, %d pairs had a sleeping owner: the test proves nothing", slept, sleepingOwners)
	}
}

// restingWorld is 200 spheres on a floor, stepped until all sleep.
func restingWorld(tb testing.TB) (*World, []BodyID) {
	w := NewWorld()
	w.AddBody(Box(core.V3(100, 0.5, 100)), core.V3(0, -0.5, 0), core.QuatIdentity(), 1)
	var ids []BodyID
	for i := range 200 {
		ids = append(ids, w.AddDynamicBody(Sphere(0.5), core.V3(float32(i%20)*3, 0.5, float32(i/20)*3), core.QuatIdentity(), 1, DefaultMaterial, 1))
	}
	stepN(w, 300)
	for _, id := range ids {
		if !w.Asleep(id) {
			tb.Fatal("a resting sphere is awake")
		}
	}
	return w, ids
}

// A sleeping body is not looked at: a step of a world at rest asks the tree
// nothing, and one woken body asks for its own neighbours only.
func TestSleepersAreNotLookedAt(t *testing.T) {
	w, ids := restingWorld(t)
	w.near = append(w.near[:0], -7) // overlapping would clear it
	w.Step(dt)
	if len(w.near) != 1 || w.near[0] != -7 || len(w.pairs) != 0 {
		t.Fatalf("a step of a world at rest looked for neighbours (%v, %d pairs)", w.near, len(w.pairs))
	}
	w.ApplyImpulse(ids[40], core.V3(0.5, 0, 0))
	w.Step(dt)
	if len(w.awake) != 1 || len(w.pairs) != 1 {
		t.Fatalf("one body was woken: %d awake, %d pairs", len(w.awake), len(w.pairs))
	}
}

// A step allocates nothing once its buffers have grown: box on box (face
// clipping), box on mesh and capsule (corner contacts), and joints to the
// world and between bodies.
func TestStepAllocatesNothing(t *testing.T) {
	w := NewWorld()
	id := core.QuatIdentity()
	floor := NewTriMesh([]core.Vec3{{X: -9, Z: -9}, {X: 9, Z: -9}, {X: 9, Z: 9}, {X: -9, Z: 9}}, []uint32{0, 2, 1, 0, 3, 2})
	w.AddBody(Mesh(floor), core.Vec3{}, id, 1)
	w.AddBody(Capsule(0.5, 0.5), core.V3(-5, 1, 0), id, 1)
	var ids []BodyID
	add := func(s Shape, p core.Vec3) BodyID {
		ids = append(ids, w.AddDynamicBody(s, p, core.QuatAxisAngle(core.V3(0, 1, 0), p.Y*0.3), 1, DefaultMaterial, 1))
		return ids[len(ids)-1]
	}
	for i := range 6 {
		add(Box(core.V3(0.5, 0.5, 0.5)), core.V3(0, 0.5+float32(i), 0))
	}
	add(Box(core.V3(0.3, 0.3, 0.3)), core.V3(-5, 2.3, 0))
	a := add(Sphere(0.2), core.V3(5, 4, 0))
	b := add(Sphere(0.2), core.V3(5, 3, 0))
	w.AddBallJoint(a, NilBody, core.V3(5, 5, 0))
	w.AddBallJoint(b, a, core.V3(5, 3.5, 0))
	step := func() {
		for _, id := range ids {
			w.SetVelocity(id, core.V3(0.01, 0, 0)) // keep all of it awake
		}
		w.Step(dt)
	}
	for range 120 {
		step()
	}
	if len(w.manifolds) < 6 {
		t.Fatalf("%d contacts: the test proves nothing", len(w.manifolds))
	}
	if got := testing.AllocsPerRun(100, step); got != 0 {
		t.Errorf("a step makes %v allocations, want 0", got)
	}
}

func BenchmarkStepAsleep200(b *testing.B) {
	w, _ := restingWorld(b)
	b.ReportAllocs()
	for b.Loop() {
		w.Step(dt)
	}
}

// BenchmarkStepStack10 keeps a ten-box tower awake.
func BenchmarkStepStack10(b *testing.B) {
	w := NewWorld()
	w.AddBody(Box(core.V3(20, 0.5, 20)), core.V3(0, -0.5, 0), core.QuatIdentity(), 1)
	var ids []BodyID
	for i := range 10 {
		ids = append(ids, w.AddDynamicBody(Box(core.V3(0.5, 0.5, 0.5)), core.V3(0, 0.5+float32(i)*1.001, 0), core.QuatIdentity(), 1, DefaultMaterial, 1))
	}
	b.ReportAllocs()
	for b.Loop() {
		for _, id := range ids {
			w.ApplyImpulse(id, core.Vec3{})
		}
		w.Step(dt)
	}
}
