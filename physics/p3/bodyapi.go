package p3

// What a game does to a dynamic body: velocities, impulses, forces, and the
// settings a body has of its own. Every call ignores a body that is gone or
// not dynamic, and wakes the body where its motion can change by it. Points
// and directions are the world's.
//
// An impulse (N·s) changes the velocity at once. A force (N) or torque (N·m)
// is summed and acts through the next Step, which then forgets it: for one
// that lasts, apply it before every Step.

import (
	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// dynamic returns a dynamic body, nil for any other.
func (w *World) dynamic(id BodyID) *body {
	if b := w.get(id); b != nil && b.dyn != nil {
		return b
	}
	return nil
}

// Velocity returns a dynamic body's linear velocity.
func (w *World) Velocity(id BodyID) (core.Vec3, bool) {
	if b := w.dynamic(id); b != nil {
		return b.dyn.vel, true
	}
	return core.Vec3{}, false
}

// SetVelocity sets a dynamic body's linear velocity (and wakes it).
func (w *World) SetVelocity(id BodyID, v core.Vec3) {
	if b := w.dynamic(id); b != nil {
		b.dyn.vel = v
		b.dyn.holdLocked()
		w.wake(id.index)
	}
}

// AngularVelocity returns a dynamic body's spin: the axis it turns about,
// as long as its speed in radians per second.
func (w *World) AngularVelocity(id BodyID) (core.Vec3, bool) {
	if b := w.dynamic(id); b != nil {
		return b.dyn.angVel, true
	}
	return core.Vec3{}, false
}

// SetAngularVelocity sets a dynamic body's spin. A step lets none past 20
// radians per second.
func (w *World) SetAngularVelocity(id BodyID, v core.Vec3) {
	if b := w.dynamic(id); b != nil {
		b.dyn.angVel = v
		b.dyn.holdLocked()
		w.wake(id.index)
	}
}

// ApplyImpulse applies a world-space impulse at the body center (wakes it).
func (w *World) ApplyImpulse(id BodyID, imp core.Vec3) {
	if b := w.dynamic(id); b != nil {
		b.dyn.vel = b.dyn.vel.Add(imp.Scale(b.dyn.invMass))
		b.dyn.holdLocked()
		w.wake(id.index)
	}
}

// ApplyImpulseAt applies an impulse at a point, which need not be on the
// body: off its centre, it sets the body spinning too.
func (w *World) ApplyImpulseAt(id BodyID, imp, at core.Vec3) {
	if b := w.dynamic(id); b != nil {
		turn := b.spinMass()
		b.dyn.angVel = b.dyn.angVel.Add(turn.mul(at.Sub(b.pos).Cross(imp)))
		w.ApplyImpulse(id, imp)
	}
}

// ApplyForce pushes a body at its centre through the next step.
func (w *World) ApplyForce(id BodyID, f core.Vec3) {
	if b := w.dynamic(id); b != nil {
		b.dyn.force = b.dyn.force.Add(f)
		w.wake(id.index)
	}
}

// ApplyForceAt pushes a body at a point through the next step.
func (w *World) ApplyForceAt(id BodyID, f, at core.Vec3) {
	if b := w.dynamic(id); b != nil {
		w.ApplyForce(id, f)
		w.ApplyTorque(id, at.Sub(b.pos).Cross(f))
	}
}

// ApplyTorque turns a body about its centre through the next step.
func (w *World) ApplyTorque(id BodyID, t core.Vec3) {
	if b := w.dynamic(id); b != nil {
		b.dyn.torque = b.dyn.torque.Add(t)
		w.wake(id.index)
	}
}

// Wake wakes a sleeping body. It does not wake what it rests on or against.
func (w *World) Wake(id BodyID) {
	if w.dynamic(id) != nil {
		w.wake(id.index)
	}
}

// SetDamping sets how fast a body's velocity and spin die away on their own,
// per second: at 1, to about a third in a second. A new body has 0.05 and
// 0.8; stacks of boxes rest less well with less of the second.
func (w *World) SetDamping(id BodyID, linear, angular float32) {
	if b := w.dynamic(id); b != nil {
		b.dyn.linDamp, b.dyn.angDamp = math32.Max(linear, 0), math32.Max(angular, 0)
	}
}

// SetGravityScale sets how much of the world's gravity a body feels: 1 to
// begin with, 0 for none, less than 0 to rise.
func (w *World) SetGravityScale(id BodyID, k float32) {
	if b := w.dynamic(id); b != nil {
		b.dyn.gravity = k
		w.wake(id.index)
	}
}

// SetMaterial sets the surface of any body, a static one included. Bodies
// asleep against it stay asleep.
func (w *World) SetMaterial(id BodyID, m Material) {
	if b := w.get(id); b != nil {
		b.mat, b.hasMat = m, true
		w.wake(id.index)
	}
}

// Axes is a set of the world's axes.
type Axes uint8

const (
	AxisX Axes = 1 << iota
	AxisY
	AxisZ
)

// LockAxes keeps a body from moving along some of the world's axes and from
// turning about some, whatever pushes it; 0 and 0 free it. SetPose still
// puts it anywhere. A body for a side view has AxisZ and AxisX|AxisY.
func (w *World) LockAxes(id BodyID, move, turn Axes) {
	if b := w.dynamic(id); b != nil {
		d := b.dyn
		d.lockMove, d.lockTurn = move, turn
		d.free = move.cut(core.V3(1, 1, 1))
		d.holdLocked()
		w.wake(id.index)
	}
}

// cut returns v without its parts along the axes.
func (a Axes) cut(v core.Vec3) core.Vec3 {
	if a&AxisX != 0 {
		v.X = 0
	}
	if a&AxisY != 0 {
		v.Y = 0
	}
	if a&AxisZ != 0 {
		v.Z = 0
	}
	return v
}

// holdLocked takes out of the velocities what the locks do not allow.
func (d *dynBody) holdLocked() {
	if d.lockMove|d.lockTurn != 0 {
		d.vel, d.angVel = d.lockMove.cut(d.vel), d.lockTurn.cut(d.angVel)
	}
}

// spinMass is a dynamic body's inverse inertia turned to the world, for the
// turns its locks allow.
func (b *body) spinMass() symMat {
	m := worldInertia(b.rot, b.dyn.invIL)
	if b.dyn.lockTurn != 0 {
		m.lock(b.dyn.lockTurn)
	}
	return m
}

// lock makes an inverse inertia that of the body held from turning about the
// axes: each is eliminated, as by a torque that keeps its spin at 0. Leaving
// out its row and column alone would make a body turned against the axes
// lighter about the others than it is.
func (m *symMat) lock(a Axes) {
	if a&AxisX != 0 && m.xx > 0 {
		m.yy -= m.xy * m.xy / m.xx
		m.zz -= m.xz * m.xz / m.xx
		m.yz -= m.xy * m.xz / m.xx
		m.xx, m.xy, m.xz = 0, 0, 0
	}
	if a&AxisY != 0 && m.yy > 0 {
		m.xx -= m.xy * m.xy / m.yy
		m.zz -= m.yz * m.yz / m.yy
		m.xz -= m.xy * m.yz / m.yy
		m.yy, m.xy, m.yz = 0, 0, 0
	}
	if a&AxisZ != 0 && m.zz > 0 {
		m.xx -= m.xz * m.xz / m.zz
		m.yy -= m.yz * m.yz / m.zz
		m.xy -= m.xz * m.yz / m.zz
		m.zz, m.xz, m.yz = 0, 0, 0
	}
}
