package p3

import (
	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// Ball joints (roadmap G3-19): a point fixed in one body held to a point
// fixed in another (or in the world), free to turn.
//
// The rules:
//
//   - AddBallJoint pins body a and body b (NilBody: the world) together
//     at a world anchor, recorded in each body's own frame. At least one
//     side must be dynamic.
//   - Step solves joints with the contacts: in every velocity iteration
//     the relative velocity of the two anchor points is removed, with a
//     Baumgarte term feeding back their separation; after the bodies move,
//     JointPasses position passes pull the anchors together.
//   - Joint handles carry a generation. Removing either body removes its
//     joints at once (JointValid goes false, the other body is free), as
//     does RemoveJoint; a reused slot never revives a handle.

// JointID is a joint handle.
type JointID struct {
	index int32
	gen   uint32
}

// JointPasses is the number of position passes per step.
const JointPasses = 4

type joint struct {
	gen    uint32
	live   bool
	a, b   BodyID // b may be NilBody (the world)
	la, lb core.Vec3
}

// AddBallJoint joins a and b (NilBody for the world) at a world anchor.
func (w *World) AddBallJoint(a, b BodyID, anchor core.Vec3) (JointID, bool) {
	ba := w.get(a)
	bb := w.get(b)
	if ba == nil || a == b || (b != NilBody && bb == nil) || (ba.dyn == nil && (bb == nil || bb.dyn == nil)) {
		return JointID{}, false
	}
	j := joint{live: true, a: a, b: b, la: ba.toLocal(anchor), lb: anchor}
	if bb != nil {
		j.lb = bb.toLocal(anchor)
	}
	var idx int32
	if n := len(w.jointFree); n > 0 {
		idx = w.jointFree[n-1]
		w.jointFree = w.jointFree[:n-1]
		j.gen = w.joints[idx].gen + 1
		w.joints[idx] = j
	} else {
		j.gen = 1
		w.joints = append(w.joints, j)
		idx = int32(len(w.joints) - 1)
	}
	w.wake(a.index)
	if bb != nil {
		w.wake(b.index)
	}
	return JointID{index: idx, gen: j.gen}, true
}

func (w *World) jointAt(id JointID) *joint {
	if id.index < 0 || int(id.index) >= len(w.joints) {
		return nil
	}
	j := &w.joints[id.index]
	if !j.live || j.gen != id.gen {
		return nil
	}
	return j
}

// JointValid reports whether the joint is live.
func (w *World) JointValid(id JointID) bool { return w.jointAt(id) != nil }

// RemoveJoint deletes a joint (stale handles are ignored).
func (w *World) RemoveJoint(id JointID) {
	if j := w.jointAt(id); j != nil {
		j.live = false
		w.jointFree = append(w.jointFree, id.index)
	}
}

// JointCount is the number of live joints.
func (w *World) JointCount() int { return len(w.joints) - len(w.jointFree) }

// JointError is the distance between a joint's two anchor points.
func (w *World) JointError(id JointID) (float32, bool) {
	j := w.jointAt(id)
	if j == nil {
		return 0, false
	}
	a, b, rA, rB := w.jointBodies(j)
	return b.pos.Add(rB).Sub(a.pos.Add(rA)).Length(), true
}

// ground stands for the world as a joint's second body: static, at the
// origin, so that an anchor's offset from it is the anchor.
var ground = body{rot: core.QuatIdentity(), inv: core.QuatIdentity()}

// jointBodies are the joint's two bodies and the anchors' offsets from their
// centres.
func (w *World) jointBodies(j *joint) (a, b *body, rA, rB core.Vec3) {
	a = w.get(j.a)
	rA = a.rot.Rotate(j.la)
	if j.b == NilBody {
		return a, &ground, rA, j.lb
	}
	b = w.get(j.b)
	return a, b, rA, b.rot.Rotate(j.lb)
}

// releaseJoints removes the joints of a body being removed.
func (w *World) releaseJoints(id BodyID) {
	for i := range w.joints {
		if j := &w.joints[i]; j.live && (j.a == id || j.b == id) {
			w.RemoveJoint(JointID{index: int32(i), gen: j.gen})
		}
	}
}

var axes = [3]core.Vec3{{X: 1}, {Y: 1}, {Z: 1}}

// jointRow is a live joint made ready for the velocity iterations of a step.
type jointRow struct {
	va, vb *dynBody
	rows   [3]row     // along each of axes
	bias   [3]float32 // the speed that closes the anchors' gap
}

// prepareJoints makes the joints with a side awake ready for solveJoints.
func (w *World) prepareJoints(dt float32) {
	w.jointRows = w.jointRows[:0]
	for i := range w.joints {
		j := &w.joints[i]
		if !j.live {
			continue
		}
		a, b, rA, rB := w.jointBodies(j)
		if invMass(a)+invMass(b) == 0 {
			continue
		}
		c := b.pos.Add(rB).Sub(a.pos.Add(rA))
		jr := jointRow{va: w.motion(a), vb: w.motion(b)}
		for k, e := range axes {
			jr.rows[k] = makeRow(a, b, rA, rB, e)
			jr.bias[k] = -baumgarte / dt * c.Dot(e)
		}
		w.jointRows = append(w.jointRows, jr)
	}
}

// solveJoints is one velocity iteration over the joints.
func (w *World) solveJoints() {
	for i := range w.jointRows {
		j := &w.jointRows[i]
		for k, e := range axes {
			r := &j.rows[k]
			r.push(j.va, j.vb, e, r.mass*(j.bias[k]-r.speed(j.va, j.vb, e)))
		}
	}
}

// correctJoints pulls the anchors together after the bodies moved
// (translation only, shared by inverse mass).
func (w *World) correctJoints() {
	for pass := 0; pass < JointPasses; pass++ {
		for i := range w.joints {
			j := &w.joints[i]
			if !j.live {
				continue
			}
			a, b, rA, rB := w.jointBodies(j)
			ia, ib := invMass(a), invMass(b)
			if ia+ib == 0 {
				continue
			}
			c := b.pos.Add(rB).Sub(a.pos.Add(rA))
			if c.Length() < 1e-5 {
				continue
			}
			da, db := c.Scale(ia/(ia+ib)), c.Scale(ib/(ia+ib))
			if lockedMove(a) || lockedMove(b) {
				da, db = shareLocked(c, a, b)
			}
			if ia > 0 {
				w.setPose(j.a.index, a.pos.Add(da), a.rot)
			}
			if ib > 0 && j.b != NilBody {
				w.setPose(j.b.index, b.pos.Sub(db), b.rot)
			}
		}
	}
}

func lockedMove(b *body) bool { return b.dyn != nil && b.dyn.lockMove != 0 }

// shareLocked splits the gap c between two bodies by their inverse masses
// along each axis, nothing going to one that is locked there.
func shareLocked(c core.Vec3, a, b *body) (da, db core.Vec3) {
	along := func(c float32, axis core.Vec3) (float32, float32) {
		ia, ib := massAlong(a, axis), massAlong(b, axis)
		if ia+ib == 0 {
			return 0, 0
		}
		return c * ia / (ia + ib), c * ib / (ia + ib)
	}
	da.X, db.X = along(c.X, axes[0])
	da.Y, db.Y = along(c.Y, axes[1])
	da.Z, db.Z = along(c.Z, axes[2])
	return da, db
}

// sweepFast stops a fast dynamic body at the first surface its motion
// would cross (continuous collision, roadmap G3-19): a sphere by its
// radius, a box by its inscribed sphere. It returns the motion to apply.
func (w *World) sweepFast(b *body, motion core.Vec3) core.Vec3 {
	var r float32
	switch b.shape.Kind {
	case KindSphere:
		r = b.shape.R
	case KindBox:
		r = math32.Min(b.shape.Half.X, math32.Min(b.shape.Half.Y, b.shape.Half.Z))
	default:
		return motion
	}
	dist := motion.Length()
	if dist <= r*0.5 || w.noCCD {
		return motion
	}
	dir := motion.Scale(1 / dist)
	w.castSkip = b
	hit, ok := w.CastSphere(b.pos, r, dir, dist, ^Layer(0))
	w.castSkip = nil
	if !ok {
		return motion
	}
	// Stop at the contact and take the motion into the surface out of the
	// velocity, as a contact would (with the body's restitution).
	if vn := b.dyn.vel.Dot(hit.Normal); vn < 0 {
		b.dyn.vel = b.dyn.vel.Sub(hit.Normal.Scale(vn * (1 + b.mat.Restitution)))
		b.dyn.holdLocked()
	}
	w.Swept++
	return dir.Scale(hit.T)
}
