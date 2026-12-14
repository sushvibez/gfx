package p3

// P2 — rigid-body dynamics (physics/PLAN.md): semi-implicit Euler
// integration, sequential-impulse contact solving (solver.go) over
// narrowphase manifolds (contact.go), split-impulse position correction,
// sleeping by contact island. Dynamic shapes v1: sphere and box; they collide
// with each other and with every static shape. Deterministic: bodies
// iterate in slice order, no map iteration anywhere in the step.

import (
	"slices"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// dynBody is the motion state attached to a dynamic body.
type dynBody struct {
	vel     core.Vec3
	angVel  core.Vec3
	invMass float32
	invIL   core.Vec3 // inverse inertia, local diagonal
	invIW   symMat    // and turned to the world, set each step (prepare)

	// The inverse mass the solver sees along each axis: 0 while asleep and
	// where the body is locked (motion).
	solveMass core.Vec3

	// Split-impulse pseudo velocity: position correction accumulates here
	// and is consumed at integration, never entering real velocity (no
	// trampoline energy, warm starting stays clean). Cleared per step.
	pvel core.Vec3

	force, torque core.Vec3 // asked for since the last step

	linDamp, angDamp float32   // 1/s
	gravity          float32   // times the world's
	lockMove         Axes      // directions it cannot move in
	lockTurn         Axes      // and turn about
	free             core.Vec3 // lockMove as factors: 0 where locked, else 1

	sleepTime float32
	asleep    bool
}

// Material is how a body's surface answers a contact. Two in contact rub with
// the geometric mean of their frictions and bounce with the larger of their
// restitutions. A static body without one (SetMaterial) takes the friction
// of what touches it and adds no bounce.
type Material struct {
	Restitution float32 // 0 = no bounce, 1 = perfect
	Friction    float32 // Coulomb coefficient
}

// DefaultMaterial is a dry, barely-bouncy solid.
var DefaultMaterial = Material{Restitution: 0.1, Friction: 0.6}

// AddDynamicBody inserts a simulated rigid body. The dynamic shapes are
// Sphere and Box: the narrowphase has no contacts for any other moving
// shape, which would fall through the world, so for a Capsule, Hull or Mesh
// it adds nothing and returns NilBody (they remain valid for AddBody and
// AddTrigger). Mass in kg; the inertia tensor derives from the shape.
func (w *World) AddDynamicBody(shape Shape, pos core.Vec3, rot core.Quat, mass float32, mat Material, layer Layer) BodyID {
	if shape.Kind != KindSphere && shape.Kind != KindBox {
		return NilBody
	}
	id := w.add(shape, pos, rot, layer, false)
	b := w.get(id)
	d := &dynBody{
		invMass: 1 / mass,
		invIL:   invInertia(shape, mass),
		linDamp: linearDamp,
		angDamp: angularDamp,
		gravity: 1,
		free:    core.V3(1, 1, 1),
	}
	b.dyn = d
	b.mat, b.hasMat = mat, true
	w.awake = append(w.awake, id.index)
	return id
}

// invInertia returns the inverse of the local diagonal inertia tensor of a
// dynamic shape (sphere or box).
func invInertia(s Shape, mass float32) core.Vec3 {
	switch s.Kind {
	case KindSphere:
		i := 0.4 * mass * s.R * s.R
		return core.V3(1/i, 1/i, 1/i)
	case KindBox:
		x, y, z := 2*s.Half.X, 2*s.Half.Y, 2*s.Half.Z
		c := mass / 12
		return core.V3(1/(c*(y*y+z*z)), 1/(c*(x*x+z*z)), 1/(c*(x*x+y*y)))
	}
	return core.V3(1, 1, 1)
}

// Asleep reports whether a dynamic body is sleeping.
func (w *World) Asleep(id BodyID) bool {
	b := w.get(id)
	return b != nil && b.dyn != nil && b.dyn.asleep
}

func (w *World) wake(bi int32) {
	if d := w.bodies[bi].dyn; d != nil {
		if d.asleep {
			w.awake = append(w.awake, bi)
		}
		d.asleep = false
		d.sleepTime = 0
	}
}

// sortAwake leaves in w.awake the bodies that are awake now, each once, in
// index order: the order every loop of a step goes in.
func (w *World) sortAwake() {
	w.awake = slices.DeleteFunc(w.awake, func(i int32) bool {
		b := &w.bodies[i]
		return !b.live || b.dyn == nil || b.dyn.asleep
	})
	slices.Sort(w.awake)
	w.awake = slices.Compact(w.awake)
}

// Step tuning.
const (
	velIterations = 16
	posIterations = 6
	sleepVel      = 0.10 // linear m/s below which a body drifts to sleep (Godot default)
	sleepAngVel   = 0.15
	sleepDelay    = 0.5  // seconds below threshold before sleeping
	maxAngVel     = 20   // clamp spin (explosion guard)
	linearDamp    = 0.05 // 1/s velocity decay (drag), unless SetDamping says
	angularDamp   = 0.8  // 1/s spin decay, likewise — bleeds solver noise from stacks
)

// Gravity is the world's constant acceleration (default Earth-ish down).
// Exposed as a field-like setter to keep World's zero value usable.
func (w *World) SetGravity(g core.Vec3) { w.gravity = g; w.hasGravity = true }

func (w *World) gravityOrDefault() core.Vec3 {
	if w.hasGravity {
		return w.gravity
	}
	return core.V3(0, -9.81, 0)
}

// Step advances the simulation by dt seconds (call at a fixed timestep).
func (w *World) Step(dt float32) {
	if dt <= 0 {
		return
	}
	g := w.gravityOrDefault()

	// Integrate velocities (awake dynamics only).
	w.sortAwake()
	for _, i := range w.awake {
		b := &w.bodies[i]
		d := b.dyn
		d.vel = d.vel.Add(g.Scale(d.gravity * dt))
		if d.force != (core.Vec3{}) || d.torque != (core.Vec3{}) {
			d.vel = d.vel.Add(d.force.Scale(d.invMass * dt))
			turn := b.spinMass()
			d.angVel = d.angVel.Add(turn.mul(d.torque).Scale(dt))
			d.force, d.torque = core.Vec3{}, core.Vec3{}
		}
		// Damping (implicit form keeps any dt stable).
		d.vel = d.vel.Scale(1 / (1 + d.linDamp*dt))
		d.angVel = d.angVel.Scale(1 / (1 + d.angDamp*dt))
		d.holdLocked()
	}

	// Wake sleepers BEFORE narrowphase: waking after collectManifolds
	// leaves the woken body without its own support contacts for a step
	// (they were skipped as asleep), so the stack above hammers it into
	// the ground and the eject cycle pumps energy into the pile.
	w.refresh()
	w.wakeByOverlap()
	w.sortAwake()
	manifolds := w.collectManifolds()

	// Sequential impulses (warm-started from the previous step), then the
	// split-impulse position pass on pseudo velocities.
	w.prepare(manifolds, dt)
	w.prepareJoints(dt)
	for it := 0; it < velIterations; it++ {
		for i := range manifolds {
			solveManifold(&manifolds[i])
		}
		w.solveJoints()
	}
	for it := 0; it < posIterations; it++ {
		for i := range manifolds {
			solvePosition(&manifolds[i])
		}
	}
	w.storeContacts(manifolds)

	// Integrate positions and update poses.
	for _, i := range w.awake {
		b := &w.bodies[i]
		d := b.dyn
		if l := d.angVel.Length(); l > maxAngVel {
			d.angVel = d.angVel.Scale(maxAngVel / l)
		}
		pos := b.pos.Add(w.sweepFast(b, d.vel.Add(d.pvel).Scale(dt)))
		rot := integrateRot(b.rot, d.angVel, dt)
		d.pvel = core.Vec3{}
		w.setPose(i, pos, rot)

		// Sleep readiness: sustained near-rest velocity.
		if d.vel.Length() < sleepVel && d.angVel.Length() < sleepAngVel {
			d.sleepTime += dt
		} else {
			d.sleepTime = 0
		}
	}

	w.correctJoints()
	w.sleepIslands(manifolds)
}

// sleepIslands puts whole contact islands to sleep at once. A body must
// never sleep alone inside an active group: a lone sleeper is an
// infinite-mass anvil mid-pile and the solver pumps energy fighting it.
func (w *World) sleepIslands(manifolds []manifold) {
	if n := len(w.bodies); len(w.islandParent) < n {
		w.islandParent = make([]int32, 2*n)
		w.islandBusy = make([]bool, 2*n)
	}
	// Every body starts as an island of its own; only those used below are
	// set up.
	parent, busy := w.islandParent, w.islandBusy
	for _, i := range w.awake {
		parent[i], busy[i] = i, false
	}
	for i := range manifolds {
		if m := &manifolds[i]; m.b.dyn != nil {
			a, b := int32(m.key>>32), int32(m.key&0xffffffff)
			parent[a], busy[a] = a, false
			parent[b], busy[b] = b, false
		}
	}
	for i := range manifolds {
		m := &manifolds[i]
		if m.b.dyn == nil {
			continue
		}
		ra, rb := w.island(int32(m.key>>32)), w.island(int32(m.key&0xffffffff))
		if ra != rb {
			parent[rb] = ra
		}
	}
	// An island sleeps only when every member has been quiet long enough.
	for _, i := range w.awake {
		if w.bodies[i].dyn.sleepTime <= sleepDelay {
			busy[w.island(i)] = true
		}
	}
	for _, i := range w.awake {
		if d := w.bodies[i].dyn; !busy[w.island(i)] {
			d.asleep = true
			d.vel, d.angVel = core.Vec3{}, core.Vec3{}
		}
	}
}

// island is the body standing for the island i is in.
func (w *World) island(i int32) int32 {
	parent := w.islandParent
	for parent[i] != i {
		parent[i] = parent[parent[i]] // path halving
		i = parent[i]
	}
	return i
}

// integrateRot advances a rotation by an angular velocity over dt.
func integrateRot(q core.Quat, w core.Vec3, dt float32) core.Quat {
	// dq/dt = 0.5 * (w quat) * q
	dq := core.Quat{X: w.X, Y: w.Y, Z: w.Z, W: 0}.Mul(q)
	return core.Quat{
		X: q.X + 0.5*dq.X*dt,
		Y: q.Y + 0.5*dq.Y*dt,
		Z: q.Z + 0.5*dq.Z*dt,
		W: q.W + 0.5*dq.W*dt,
	}.Normalize()
}

func clampf(v, lo, hi float32) float32 {
	return math32.Min(math32.Max(v, lo), hi)
}
