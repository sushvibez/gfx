package p3

import (
	"math/rand"
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// apart is how far got is from want, as a share of want's length.
func apart(got, want core.Vec3) float32 {
	return got.Sub(want).Length() / math32.Max(want.Length(), 1e-6)
}

// floating is a world without gravity and a tilted 2 x 1 x 0.4 m box of 3 kg
// in it that nothing slows.
func floating() (*World, BodyID) {
	w := NewWorld()
	w.SetGravity(core.Vec3{})
	b := w.AddDynamicBody(Box(core.V3(1, 0.5, 0.2)), core.V3(4, 5, 6),
		core.QuatAxisAngle(core.V3(1, 2, 3).Normalize(), 0.8), 3, DefaultMaterial, 1)
	w.SetDamping(b, 0, 0)
	return w, b
}

// inertia is the world-space inertia of floating's box, as a function of
// the spin: the textbook diagonal, turned by the box's rotation.
func inertia(rot core.Quat, spin core.Vec3) core.Vec3 {
	l := rot.Conjugate().Rotate(spin)
	const c = 3.0 / 12
	return rot.Rotate(core.V3(l.X*c*(1+0.16), l.Y*c*(4+0.16), l.Z*c*(4+1)))
}

// Forces add up, act for the one step after them, and give F/m a second.
func TestForceIsMassTimesAcceleration(t *testing.T) {
	w, b := floating()
	for range 100 {
		w.ApplyForce(b, core.V3(6, 0, 0))
		w.ApplyForce(b, core.V3(0, 3, -9))
		w.Step(dt)
	}
	want := core.V3(2, 1, -3).Scale(100 * dt)
	v, _ := w.Velocity(b)
	if apart(v, want) > 1e-4 {
		t.Errorf("velocity %v, want %v", v, want)
	}
	if s, _ := w.AngularVelocity(b); s != (core.Vec3{}) {
		t.Errorf("a push at the centre set it spinning: %v", s)
	}
	w.Step(dt)
	if after, _ := w.Velocity(b); after != v {
		t.Errorf("the force went on acting: %v, then %v", v, after)
	}
}

// Off the centre, an impulse r x J is the change of inertia times spin, and
// a force or a torque that for dt does what the impulse does.
func TestOffCentreImpulse(t *testing.T) {
	imp, at := core.V3(0.3, -0.2, 0.5), core.V3(4.5, 5.2, 5.7)
	for name, push := range map[string]func(*World, BodyID){
		"impulse": func(w *World, b BodyID) { w.ApplyImpulseAt(b, imp, at) },
		"force":   func(w *World, b BodyID) { w.ApplyForceAt(b, imp.Scale(1/dt), at); w.Step(dt) },
		"torque": func(w *World, b BodyID) {
			w.ApplyTorque(b, at.Sub(core.V3(4, 5, 6)).Cross(imp).Scale(1/dt))
			w.ApplyImpulse(b, imp)
			w.Step(dt)
		},
	} {
		w, b := floating()
		_, rot, _ := w.Pose(b)
		push(w, b)
		v, _ := w.Velocity(b)
		s, _ := w.AngularVelocity(b)
		if apart(v, imp.Scale(1.0/3)) > 1e-4 {
			t.Errorf("%s: velocity %v, want %v", name, v, imp.Scale(1.0/3))
		}
		if want := at.Sub(core.V3(4, 5, 6)).Cross(imp); apart(inertia(rot, s), want) > 1e-3 {
			t.Errorf("%s: angular momentum %v, want %v", name, inertia(rot, s), want)
		}
	}
}

// Gravity by scale, and damping to a third or so in a second at 1.
func TestGravityScaleAndDamping(t *testing.T) {
	for _, k := range []float32{1, 0.5, 0, -2} {
		w := NewWorld()
		b := w.AddDynamicBody(Sphere(0.5), core.Vec3{}, core.QuatIdentity(), 2, DefaultMaterial, 1)
		w.SetDamping(b, 0, 0)
		w.SetGravityScale(b, k)
		for range 50 {
			w.Step(dt)
		}
		if v, _ := w.Velocity(b); apart(v, core.V3(0, -9.81*k*50*dt, 0)) > 1e-4 && k != 0 || k == 0 && v != (core.Vec3{}) {
			t.Errorf("gravity x %v: velocity %v", k, v)
		}
	}
	w, b := floating()
	w.SetDamping(b, 1, 2)
	w.SetVelocity(b, core.V3(10, 0, 0))
	w.SetAngularVelocity(b, core.V3(0, 10, 0))
	for range 60 {
		w.Step(1.0 / 60)
	}
	v, _ := w.Velocity(b)
	s, _ := w.AngularVelocity(b)
	if e := math32.Exp(-1); apart(v, core.V3(10*e, 0, 0)) > 0.02 || apart(s, core.V3(0, 10*e*e, 0)) > 0.04 {
		t.Errorf("after a second at damping 1 and 2: velocity %v, spin %v", v, s)
	}
}

// Held from turning about some axes, a tilted box answers a torque about the
// others by its inertia about those: what is left of the torque, after the
// spin is accounted for, is only what the locks hold.
func TestTurnLockKeepsTheInertia(t *testing.T) {
	for lock := range AxisX | AxisY | AxisZ {
		w, b := floating()
		_, rot, _ := w.Pose(b)
		w.LockAxes(b, 0, lock)
		torque := core.V3(5, 3, -4)
		w.ApplyTorque(b, torque)
		w.Step(dt)
		s, _ := w.AngularVelocity(b)
		if lock.cut(s) != s {
			t.Errorf("locks %b: spin %v", lock, s)
		}
		if rest := lock.cut(inertia(rot, s).Scale(1 / dt).Sub(torque)); rest.Length() > 1e-2 {
			t.Errorf("locks %b: the free axes miss %v of the torque", lock, rest)
		}
	}
}

// In a pile, shot at, kicked and pulled by a joint, bodies do not move along
// or turn about a locked axis at all, and the free ones still do.
func TestLockedAxesHoldInAPile(t *testing.T) {
	s := newMixedScene()
	w := s.w
	type held struct {
		id         BodyID
		move, turn Axes
		at         core.Vec3
		moved      core.Vec3 // the farthest along each axis
	}
	var all []held
	locks := []held{{move: AxisX | AxisZ, turn: AxisX | AxisY | AxisZ}, {move: AxisZ, turn: AxisX | AxisY}, {move: AxisY}, {turn: AxisY}, {move: AxisX | AxisY | AxisZ}}
	for i := range 20 {
		h := locks[i%len(locks)]
		h.at = core.V3(float32(i%5)*2-4, 0.6, float32(i/5)*2-3)
		shape := Box(core.V3(0.3, 0.4, 0.3))
		if i%2 == 0 {
			shape = Sphere(0.4)
		}
		h.id = w.AddDynamicBody(shape, h.at, core.QuatIdentity(), 1, DefaultMaterial, 1)
		w.LockAxes(h.id, h.move, h.turn)
		if i%4 == 3 { // tied to one that swings
			bob := w.AddDynamicBody(Sphere(0.2), h.at.Add(core.V3(0.5, 1, 0.4)), core.QuatIdentity(), 2, DefaultMaterial, 1)
			if _, ok := w.AddBallJoint(bob, h.id, h.at.Add(core.V3(0, 0.5, 0))); !ok {
				t.Fatal("no joint")
			}
			w.SetVelocity(bob, core.V3(3, 0, 2))
		}
		all = append(all, h)
	}
	rng := rand.New(rand.NewSource(3))
	for i := range 1500 {
		if i%40 == 0 { // fast enough for the sweep
			h := all[rng.Intn(len(all))]
			w.ApplyImpulseAt(h.id, core.V3(rng.Float32()*60-30, rng.Float32()*20, rng.Float32()*60-30), h.at)
		}
		s.tick(i)
		for k := range all {
			h := &all[k]
			p, _, _ := w.Pose(h.id)
			v, _ := w.Velocity(h.id)
			turn, _ := w.AngularVelocity(h.id)
			d := p.Sub(h.at)
			if h.move.cut(v) != v || h.turn.cut(turn) != turn || h.move.cut(d) != d {
				t.Fatalf("step %d: body %d with locks %b %b moved %v, velocity %v, spin %v", i, k, h.move, h.turn, d, v, turn)
			}
			h.moved = core.V3(math32.Max(h.moved.X, math32.Abs(d.X)), math32.Max(h.moved.Y, math32.Abs(d.Y)), math32.Max(h.moved.Z, math32.Abs(d.Z)))
		}
	}
	for k, h := range all {
		if h.moved.X < 0.1 && h.move&AxisX == 0 || h.moved.Z < 0.1 && h.move&AxisZ == 0 {
			t.Errorf("body %d, locked along %b only, hardly moved: %v", k, h.move, h.moved)
		}
	}
	if w.Swept == 0 {
		t.Error("no body was swept: the test misses that path")
	}
}

// A static body's own material counts; without one it adds nothing.
func TestStaticMaterial(t *testing.T) {
	slope := core.QuatAxisAngle(core.V3(0, 0, 1), 0.26)
	slide := func(m *Material) float32 {
		w := NewWorld()
		g := w.AddBody(Box(core.V3(20, 0.5, 20)), core.Vec3{}, slope, 1)
		if m != nil {
			w.SetMaterial(g, *m)
		}
		from := slope.Rotate(core.V3(0, 1, 0))
		b := w.AddDynamicBody(Box(core.V3(0.5, 0.5, 0.5)), from, slope, 1, Material{Friction: 0.8}, 1)
		for range 60 {
			w.Step(dt)
		}
		p, _, _ := w.Pose(b)
		return p.Sub(from).Length()
	}
	if plain, ice := slide(nil), slide(&Material{}); plain > 0.05 || ice < 0.5 {
		t.Errorf("slid %v on a plain slope and %v on ice", plain, ice)
	}
	bounce := func(m *Material) float32 {
		w := NewWorld()
		g := w.AddBody(Box(core.V3(5, 0.5, 5)), core.V3(0, -0.5, 0), core.QuatIdentity(), 1)
		if m != nil {
			w.SetMaterial(g, *m)
		}
		b := w.AddDynamicBody(Sphere(0.5), core.V3(0, 2, 0), core.QuatIdentity(), 1, Material{}, 1)
		var up float32
		for range 120 {
			w.Step(dt)
			v, _ := w.Velocity(b)
			up = math32.Max(up, v.Y)
		}
		return up
	}
	if dead, live := bounce(nil), bounce(&Material{Restitution: 0.8}); dead > 0.3 || live < 3 {
		t.Errorf("bounced at %v from a plain floor and %v from a rubber one", dead, live)
	}
}

// Sleepers wake when something new can move them, and a body in a reused slot
// starts with none of the old one's settings.
func TestSettingsWakeAndDoNotOutliveTheBody(t *testing.T) {
	for name, do := range map[string]func(*World, BodyID){
		"Wake":               func(w *World, b BodyID) { w.Wake(b) },
		"ApplyForce":         func(w *World, b BodyID) { w.ApplyForce(b, core.V3(1, 0, 0)) },
		"ApplyForceAt":       func(w *World, b BodyID) { w.ApplyForceAt(b, core.V3(1, 0, 0), core.Vec3{}) },
		"ApplyTorque":        func(w *World, b BodyID) { w.ApplyTorque(b, core.V3(1, 0, 0)) },
		"ApplyImpulseAt":     func(w *World, b BodyID) { w.ApplyImpulseAt(b, core.V3(1, 0, 0), core.Vec3{}) },
		"SetAngularVelocity": func(w *World, b BodyID) { w.SetAngularVelocity(b, core.V3(1, 0, 0)) },
		"SetGravityScale":    func(w *World, b BodyID) { w.SetGravityScale(b, -1) },
		"LockAxes":           func(w *World, b BodyID) { w.LockAxes(b, 0, 0) },
		"SetMaterial":        func(w *World, b BodyID) { w.SetMaterial(b, Material{}) },
	} {
		w := NewWorld()
		ground := w.AddBody(Box(core.V3(5, 0.5, 5)), core.V3(0, -0.5, 0), core.QuatIdentity(), 1)
		b := w.AddDynamicBody(Box(core.V3(0.5, 0.5, 0.5)), core.V3(0, 0.5, 0), core.QuatIdentity(), 1, DefaultMaterial, 1)
		for range 120 {
			w.Step(dt)
		}
		if !w.Asleep(b) {
			t.Fatal("the box does not sleep")
		}
		do(w, ground) // a static body takes it without harm
		do(w, NilBody)
		do(w, b)
		if w.Asleep(b) {
			t.Errorf("%s leaves the box asleep", name)
		}
		w.RemoveBody(b)
		w.RemoveBody(ground)
		do(w, b)
		w.SetGravity(core.Vec3{})
		for range 2 {
			n := w.AddDynamicBody(Sphere(1), core.V3(0, 10, 0), core.QuatIdentity(), 1, DefaultMaterial, 1)
			w.ApplyImpulse(n, core.V3(1, 1, 1))
			w.Step(dt)
			if v, _ := w.Velocity(n); v.X != v.Y || v.Y != v.Z || v.X == 0 {
				t.Errorf("%s: the slot's next body moves at %v", name, v)
			}
			w.RemoveBody(n)
		}
		if g := w.AddBody(Sphere(1), core.Vec3{}, core.QuatIdentity(), 1); w.get(g).hasMat {
			t.Error("a static body in a reused slot has a material")
		}
	}
}

// SetShape changes a body where it is: rays meet the new shape, a dynamic
// body keeps its mass and gets the inertia of one made with that shape, and
// refuses a shape it could not collide with.
func TestSetShape(t *testing.T) {
	w := NewWorld()
	w.SetGravity(core.Vec3{})
	still := w.AddBody(Box(core.V3(1, 1, 1)), core.V3(0, 0, 0), core.QuatIdentity(), 1)
	top := func() float32 {
		h, _ := w.RayCast(core.V3(0, 10, 0), core.V3(0, -1, 0), 20, 1)
		return 10 - h.T
	}
	near(t, top(), 1, 1e-4, "top of the box")
	if !w.SetShape(still, Capsule(1, 2)) {
		t.Fatal("refused")
	}
	near(t, top(), 3, 1e-3, "top of the capsule")

	grown := w.AddDynamicBody(Sphere(0.5), core.V3(50, 0, 0), core.QuatIdentity(), 3, DefaultMaterial, 1)
	made := w.AddDynamicBody(Box(core.V3(1, 2, 3)), core.V3(90, 0, 0), core.QuatIdentity(), 3, DefaultMaterial, 1)
	if w.SetShape(grown, Capsule(1, 1)) {
		t.Error("a dynamic body took a capsule")
	}
	if !w.SetShape(grown, Box(core.V3(1, 2, 3))) {
		t.Fatal("refused")
	}
	for _, b := range []BodyID{grown, made} {
		p, _, _ := w.Pose(b)
		w.ApplyImpulseAt(b, core.V3(1, 2, 3), p.Add(core.V3(0.5, -0.3, 0.2)))
	}
	a, _ := w.AngularVelocity(grown)
	b, _ := w.AngularVelocity(made)
	if apart(a, b) > 1e-5 {
		t.Errorf("spin %v, and %v for a body made that way", a, b)
	}
	w.RemoveBody(still)
	if _, ok := w.Shape(still); ok || w.SetShape(still, Sphere(1)) {
		t.Error("a removed body has a shape")
	}
}
