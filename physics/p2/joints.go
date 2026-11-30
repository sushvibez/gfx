package p2

import (
	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// Joints (roadmap G2-15): a distance joint holds two bodies' anchor
// points a fixed length apart. Bodies do not rotate, so an anchor is an
// offset from its body's centre fixed in world axes.
//
// The rules:
//
//   - A joint has a stable handle (JointID, index and generation like a
//     BodyID): a handle to a removed joint is stale forever, even after its
//     slot is reused.
//   - At least one endpoint must be dynamic; the other may be static (a
//     ceiling to hang from) or dynamic.
//   - Step solves joints with the contacts: in each velocity pass the
//     relative speed along the joint is driven to remove the length error
//     (Baumgarte), and after the bodies move the positional correction
//     removes what error is left past JointSlop.
//   - Removing either endpoint body releases the joint at once: the handle
//     goes stale and the other body moves freely from the next step.
//   - JointLines lists every live joint's segment and length error for a
//     debug view (scene2d.DrawJoints draws them).

// JointID is a stable handle to a joint.
type JointID struct {
	index int32
	gen   uint32
}

// JointSlop is the length error the positional correction leaves (m).
const JointSlop = 0.001

const jointBaumgarte = 0.2 // share of the length error fed back per step

type joint struct {
	gen              uint32
	live             bool
	a, b             BodyID
	anchorA, anchorB core.Vec2 // offsets from the bodies' centres
	length           float32
}

// AddDistanceJoint holds a's anchor (its centre plus anchorA) and b's
// (centre plus anchorB) length apart; length <= 0 takes their present
// distance. It fails if either body is not live, both are static, or a is
// b.
func (w *World) AddDistanceJoint(a, b BodyID, anchorA, anchorB core.Vec2, length float32) (JointID, bool) {
	ba, bb := w.get(a), w.get(b)
	if ba == nil || bb == nil || a == b || (!ba.dynamic && !bb.dynamic) {
		return JointID{}, false
	}
	if length <= 0 {
		length = bb.pos.Add(anchorB).Sub(ba.pos.Add(anchorA)).Length()
	}
	var idx int32
	if n := len(w.jointFree); n > 0 {
		idx = w.jointFree[n-1]
		w.jointFree = w.jointFree[:n-1]
	} else {
		w.joints = append(w.joints, joint{})
		idx = int32(len(w.joints) - 1)
	}
	j := &w.joints[idx]
	j.gen++
	j.live, j.a, j.b, j.anchorA, j.anchorB, j.length = true, a, b, anchorA, anchorB, length
	return JointID{index: idx, gen: j.gen}, true
}

func (w *World) joint(id JointID) *joint {
	if id.index < 0 || int(id.index) >= len(w.joints) {
		return nil
	}
	j := &w.joints[id.index]
	if !j.live || j.gen != id.gen {
		return nil
	}
	return j
}

// JointValid reports whether the handle refers to a live joint.
func (w *World) JointValid(id JointID) bool { return w.joint(id) != nil }

// RemoveJoint deletes a joint; a stale handle is ignored.
func (w *World) RemoveJoint(id JointID) {
	if j := w.joint(id); j != nil {
		j.live = false
		w.jointFree = append(w.jointFree, id.index)
	}
}

// JointCount is the number of live joints.
func (w *World) JointCount() int { return len(w.joints) - len(w.jointFree) }

// releaseJoints removes the joints with the body as an endpoint.
func (w *World) releaseJoints(id BodyID) {
	for i := range w.joints {
		if j := &w.joints[i]; j.live && (j.a == id || j.b == id) {
			w.RemoveJoint(JointID{index: int32(i), gen: j.gen})
		}
	}
}

// JointError is a joint's present length minus its length.
func (w *World) JointError(id JointID) (float32, bool) {
	j := w.joint(id)
	if j == nil {
		return 0, false
	}
	pa, pb := w.anchors(j)
	return pb.Sub(pa).Length() - j.length, true
}

func (w *World) anchors(j *joint) (core.Vec2, core.Vec2) {
	return w.get(j.a).pos.Add(j.anchorA), w.get(j.b).pos.Add(j.anchorB)
}

// JointLine is one joint as a debug view draws it.
type JointLine struct {
	ID    JointID
	A, B  core.Vec2 // the anchors in world space
	Error float32   // present length minus the joint's length
}

// JointLines appends every live joint's segment, in handle order.
func (w *World) JointLines(dst []JointLine) []JointLine {
	for i := range w.joints {
		j := &w.joints[i]
		if !j.live {
			continue
		}
		pa, pb := w.anchors(j)
		dst = append(dst, JointLine{ID: JointID{int32(i), j.gen}, A: pa, B: pb, Error: pb.Sub(pa).Length() - j.length})
	}
	return dst
}

// jointAxis is the unit vector from a's anchor to b's, the length error,
// and the two bodies.
func (w *World) jointAxis(j *joint) (n core.Vec2, err float32, a, b *body) {
	a, b = w.get(j.a), w.get(j.b)
	d := b.pos.Add(j.anchorB).Sub(a.pos.Add(j.anchorA))
	l := d.Length()
	if l < 1e-9 {
		return core.V2(0, 1), -j.length, a, b
	}
	return d.Scale(1 / l), l - j.length, a, b
}

// solveJointVelocities is one velocity pass over the joints.
func (w *World) solveJointVelocities(dt float32) {
	for i := range w.joints {
		j := &w.joints[i]
		if !j.live {
			continue
		}
		n, err, a, b := w.jointAxis(j)
		sum := a.invMass + b.invMass
		vn := b.vel.Sub(a.vel).Dot(n)
		imp := -(vn + jointBaumgarte*err/dt) / sum
		a.vel = a.vel.Sub(n.Scale(imp * a.invMass))
		b.vel = b.vel.Add(n.Scale(imp * b.invMass))
	}
}

// correctJointPositions removes the length error past the slop.
func (w *World) correctJointPositions() {
	for i := range w.joints {
		j := &w.joints[i]
		if !j.live {
			continue
		}
		n, err, a, b := w.jointAxis(j)
		if math32.Abs(err) <= JointSlop {
			continue
		}
		sum := a.invMass + b.invMass
		push := n.Scale((err - math32.Copysign(JointSlop, err)) * correction / sum)
		a.pos = a.pos.Add(push.Scale(a.invMass))
		b.pos = b.pos.Sub(push.Scale(b.invMass))
	}
}
