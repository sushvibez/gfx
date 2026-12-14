package p3

import (
	"math/rand"

	"github.com/sushvibez/gfx/core"
)

// mixedScene is a world with a bit of everything a long run meets: box
// stacks that go to sleep, a rain of spheres and boxes on a mesh floor, a
// chain and a pendulum, a platform moved by SetPose, fast shots, kicks that
// wake sleepers, and bodies added and removed all the way through. tick
// applies step i's changes and steps the world; two scenes ticked alike are
// the same scene.
type mixedScene struct {
	w        *World
	rng      *rand.Rand
	platform BodyID
	stacks   []BodyID
	loose    []BodyID
	joints   []JointID
}

func newMixedScene() *mixedScene {
	s := &mixedScene{w: NewWorld(), rng: rand.New(rand.NewSource(11))}
	w, id := s.w, core.QuatIdentity()

	// A floor of 16x16 quads, level with the stacks' box floor beside it.
	const n, ext = 16, float32(16)
	var verts []core.Vec3
	var idx []uint32
	for z := range n + 1 {
		for x := range n + 1 {
			verts = append(verts, core.V3(-ext+2*ext*float32(x)/n, 0, -ext+2*ext*float32(z)/n))
		}
	}
	for z := range n {
		for x := range n {
			a := uint32(z*(n+1) + x)
			idx = append(idx, a, a+n+2, a+1, a, a+n+1, a+n+2)
		}
	}
	w.AddBody(Mesh(NewTriMesh(verts, idx)), core.Vec3{}, id, 1)
	// Two boxes whose seam the first stack stands on.
	w.AddBody(Box(core.V3(10, 0.5, 20)), core.V3(30, -0.5, 0), id, 1)
	w.AddBody(Box(core.V3(10, 0.5, 20)), core.V3(50, -0.5, 0), id, 1)
	w.AddBody(Capsule(0.5, 1), core.V3(3, 1, 3), id, 1)
	s.platform = w.AddBody(Box(core.V3(2, 0.2, 2)), core.V3(30, 0.4, 12), id, 1)
	for i := range 5 {
		for j := range 4 {
			s.stacks = append(s.stacks, w.AddDynamicBody(Box(core.V3(0.5, 0.5, 0.5)),
				core.V3(40-float32(i)*4, 0.5+float32(j)*1.001, 0), id, 1, DefaultMaterial, 1))
		}
	}
	prev := NilBody
	for i := range 4 {
		l := w.AddDynamicBody(Box(core.V3(0.1, 0.25, 0.1)), core.V3(-3, 5.75-0.5*float32(i), 0), id, 1, DefaultMaterial, 1)
		j, _ := w.AddBallJoint(l, prev, core.V3(-3, 6-0.5*float32(i), 0))
		s.joints = append(s.joints, j)
		prev = l
	}
	bob := w.AddDynamicBody(Sphere(0.3), core.V3(8, 6, 8), id, 2, DefaultMaterial, 1)
	j, _ := w.AddBallJoint(bob, NilBody, core.V3(6, 6, 8))
	s.joints = append(s.joints, j)
	return s
}

func (s *mixedScene) tick(i int) {
	w, rng := s.w, s.rng
	rv := func(r float32) float32 { return (rng.Float32()*2 - 1) * r }
	if i%7 == 0 && i%900 < 500 {
		shape := Sphere(0.2 + 0.2*rng.Float32())
		if rng.Intn(2) == 0 {
			shape = Box(core.V3(0.2+0.3*rng.Float32(), 0.2+0.2*rng.Float32(), 0.3))
		}
		rot := core.QuatAxisAngle(core.V3(1, rng.Float32(), 0).Normalize(), rng.Float32()*3)
		s.loose = append(s.loose, w.AddDynamicBody(shape, core.V3(rv(8), 4+rng.Float32()*3, rv(8)), rot,
			0.5+rng.Float32(), Material{Restitution: 0.3, Friction: 0.5}, 1))
	}
	if len(s.loose) > 60 {
		k := rng.Intn(len(s.loose))
		w.RemoveBody(s.loose[k])
		s.loose = append(s.loose[:k], s.loose[k+1:]...)
	}
	if i%110 == 50 { // a shot across the floor
		b := w.AddDynamicBody(Sphere(0.15), core.V3(-15, 0.6+rng.Float32(), rv(6)), core.QuatIdentity(), 0.3, DefaultMaterial, 1)
		w.SetVelocity(b, core.V3(90, 2, rv(10)))
		s.loose = append(s.loose, b)
	}
	if i%400 == 399 { // knock a stack and whatever lies on the floor
		w.ApplyImpulse(s.stacks[rng.Intn(len(s.stacks))], core.V3(rv(3), 1, rv(3)))
		w.ApplyImpulse(s.loose[rng.Intn(len(s.loose))], core.V3(0, 5, 0))
	}
	if i == 1500 {
		w.RemoveJoint(s.joints[2])
	}
	if i%600 < 200 { // the platform slides, then stands
		w.SetPose(s.platform, core.V3(30+float32(i%600)*0.02, 0.4, 12), core.QuatIdentity())
	}
	w.Step(dt)
}
