package render

// Inverse kinematics: a small layer between the sampled clip pose and the
// world matrices the palette and JointWorld read.
//
//	rig := model.IK()
//	hand, _ := rig.AddTwoBone("UpperArm", "ForeArm", "Hand")
//	hand.Space, hand.Target = render.IKWorld, doorHandle
//	hand.PoleMode, hand.Pole = render.IKPoleDir, core.V3(0, 0, -1)
//	// per frame:
//	rig.SetTransform(place) // only world-space goals need it
//	player.Advance(dt)      // samples the clip, then solves the goals
//	model.Draw(r3, place)
//
// Where it runs: at the end of Model.updateWorlds, which every re-pose goes
// through (AnimationPlayer.Advance/Seek/Play, IKRig.Solve). The hierarchy
// pass has just produced the model-space world matrix of every node for the
// sampled pose; each goal reads the joints it needs from those, solves, and
// rewrites the world matrices of its chain and of the subtree below it.
// The node locals are never written: they keep the clip's pose, so the next
// frame starts from the clip again, a goal at weight 0 changes nothing at
// all, and Solve can be called again after moving a target. The cost is one
// hierarchy pass plus, per goal, the subtree under its first joint.
//
// Everything is solved in model space. A world-space goal is carried there
// through the inverse of the transform given to SetTransform, which is why
// that transform has to be known before the solve and not only at Draw (a
// model may also be drawn twice in one frame at two places; the goals can
// follow one of them).
//
// Limits:
//   - Lengths are measured in model space from the sampled pose each
//     solve, so animated translation and any scale are handled, but a
//     solved joint turns rigidly in model space. Under a non-uniformly
//     scaled parent a real local rotation would shear its children
//     differently; here they keep the shape the clip gave them.
//   - A mirrored (negative-scale) joint is not supported for
//     IKEndTarget, and a world-space pole, up vector or end rotation is
//     exact only for a transform of rotation, translation and uniform
//     scale.
//   - No joint limits and no hinge axes: the two-bone solve bends in the
//     plane the pole (or the clip's own bend) gives and keeps the elbow's
//     hinge by twisting the upper bone, the chain solve is plain FABRIK
//     with the least rotation between neighbours. Twist bones that are
//     children of a chain joint follow it rigidly; the twist is not
//     spread over them.
//   - FABRIK cannot fold a chain that is exactly straight onto a target on
//     its own line (every step stays on the line).

import (
	"fmt"
	"strings"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// IKSpace is the space a goal's Target, Pole, Up and Rotation are given in.
type IKSpace uint8

const (
	// IKModel is the model's own space, the space of JointWorld.
	IKModel IKSpace = iota
	// IKWorld is the space of the transform given to IKRig.SetTransform.
	IKWorld
)

// IKPole says what a two-bone goal's Pole is.
type IKPole uint8

const (
	// IKPoleNone keeps the side the clip bends the middle joint to.
	IKPoleNone IKPole = iota
	// IKPoleDir is a direction the middle joint (elbow, knee) points along.
	IKPoleDir
	// IKPolePoint is a position the middle joint points at.
	IKPolePoint
)

// IKEnd says how a two-bone goal turns its end joint (hand, foot).
type IKEnd uint8

const (
	// IKEndFollow turns the end joint with the lower bone.
	IKEndFollow IKEnd = iota
	// IKEndKeep leaves the end joint's orientation as the clip had it in
	// model space (a foot that stays flat while the leg moves).
	IKEndKeep
	// IKEndTarget turns the end joint to the goal's Rotation.
	IKEndTarget
)

type ikKind uint8

const (
	ikTwoBone ikKind = iota
	ikChain
	ikAim
	ikFeet // a FootIK's place in the solve order, on its pelvis (footik.go)
)

// IKGoal is one goal of a rig. The exported fields are the goal's inputs,
// read at every solve; change them freely between frames. Which of them a
// goal reads depends on what made it (AddTwoBone, AddChain, AddAim).
type IKGoal struct {
	// Weight blends from the clip's pose (0, the goal is skipped and the
	// pose is bit for bit the clip's) to the solved pose (1). Add* set 1.
	Weight float32
	// Space is the space of Target, Pole, Up and Rotation.
	Space IKSpace
	// Target is where the end of the chain goes, or what an aim looks at.
	Target core.Vec3

	// Two-bone: the pole, see IKPole.
	Pole     core.Vec3
	PoleMode IKPole
	// Two-bone: Soft is the share of the chain's length over which the
	// reach eases into full extension (0.05 is a usual value). 0 clamps
	// hard: the limb straightens the moment the target is out of reach.
	// With a soft zone a target inside it is missed by a little.
	Soft float32
	// Two-bone: the end joint's orientation, see IKEnd; Rotation is the
	// orientation IKEndTarget turns it to (the rotation of its matrix in
	// the goal's space).
	End      IKEnd
	Rotation core.Quat

	// Chain: the solve stops when the end is within Tolerance of the
	// target (0: 1e-4 of the chain's length) or after Iterations rounds
	// (0: 16).
	Tolerance  float32
	Iterations int

	// Aim: Axis is the joint's own axis that points at the target (zero:
	// +Z). MaxAngle, in radians, limits how far the aim turns the axis
	// from where the clip pointed it (0: no limit). With Up set, the
	// joint's UpAxis (zero: +Y) is rolled about the aim towards Up.
	Axis     core.Vec3
	MaxAngle float32
	Up       core.Vec3
	UpAxis   core.Vec3

	kind    ikKind
	joints  []int32
	depth   int32
	q       []core.Quat // per joint: the model-space turn the solve gives it
	pos     []core.Vec3 // chain: solved positions
	orig    []core.Vec3 // chain: sampled positions
	lens    []float32   // chain: bone lengths
	sampled core.Vec3
	feet    *FootIK // the placer this goal belongs to: its place in the solve order (ikFeet) or one of its legs
}

// Sampled is where the clip had the goal's end joint (the aimed joint for
// an aim) at the last solve, in model space, before this goal moved it:
// the place to cast a ray from when placing a foot.
func (g *IKGoal) Sampled() core.Vec3 { return g.sampled }

// Joints returns the node indices of the goal's chain, first joint first.
func (g *IKGoal) Joints() []int {
	out := make([]int, len(g.joints))
	for i, j := range g.joints {
		out[i] = int(j)
	}
	return out
}

// IKRig is the ordered list of IK goals of one model instance.
type IKRig struct {
	m     *Model
	goals []*IKGoal // in hierarchy order: the first joint nearest the root first

	// The hierarchy in pre-order, so a subtree is a run of order.
	parent []int32
	order  []int32
	at     []int32 // a node's place in order, -1 outside the scene roots
	end    []int32 // one past its subtree in order
	depth  []int32

	pinned []uint32 // nodes whose matrix the goal being applied has set
	stamp  uint32

	place  core.Mat4
	inv    core.Mat4
	invRot core.Quat
	hasInv bool
}

// IK returns the model's rig, making it on the first call. An Instance has
// a rig of its own.
func (m *Model) IK() *IKRig {
	if m.ik != nil {
		return m.ik
	}
	n := len(m.nodes)
	k := &IKRig{
		m:      m,
		parent: make([]int32, n), at: make([]int32, n), end: make([]int32, n), depth: make([]int32, n),
		order:  make([]int32, 0, n),
		pinned: make([]uint32, n),
		place:  core.Mat4Identity(), inv: core.Mat4Identity(), invRot: core.QuatIdentity(), hasInv: true,
	}
	for i := range k.at {
		k.at[i], k.parent[i] = -1, -1
	}
	var walk func(idx, parent, depth int32)
	walk = func(idx, parent, depth int32) {
		if idx < 0 || int(idx) >= n || k.at[idx] >= 0 {
			return
		}
		k.at[idx], k.parent[idx], k.depth[idx] = int32(len(k.order)), parent, depth
		k.order = append(k.order, idx)
		for _, c := range m.nodes[idx].Children {
			walk(int32(c), idx, depth+1)
		}
		k.end[idx] = int32(len(k.order))
	}
	for _, root := range m.roots {
		walk(int32(root), -1, 0)
	}
	m.ik = k
	return k
}

// JointIndex resolves a node name to its index: the exact name, or failing
// that the forgiving match of JointBySuffix.
func (m *Model) JointIndex(name string) (int, bool) {
	for i := range m.nodes {
		if m.nodes[i].Name == name {
			return i, true
		}
	}
	want := normalizeJoint(name)
	if want == "" {
		return -1, false
	}
	best := -1
	for i := range m.nodes {
		if !strings.HasSuffix(normalizeJoint(m.nodes[i].Name), want) {
			continue
		}
		if best < 0 || len(m.nodes[i].Name) < len(m.nodes[best].Name) {
			best = i
		}
	}
	return best, best >= 0
}

// AddTwoBone adds the analytic two-bone goal (shoulder, elbow, hand or hip,
// knee, foot), the joints given by node name as JointIndex resolves them.
// mid must be below root in the hierarchy and end below mid.
func (k *IKRig) AddTwoBone(root, mid, end string) (*IKGoal, error) {
	j, err := k.resolve(root, mid, end)
	if err != nil {
		return nil, err
	}
	return k.add(ikTwoBone, j)
}

// AddTwoBoneAt is AddTwoBone by node index.
func (k *IKRig) AddTwoBoneAt(root, mid, end int) (*IKGoal, error) {
	return k.add(ikTwoBone, []int{root, mid, end})
}

// AddChain adds a FABRIK goal over two or more joints, root first; each
// must be below the one before it. The last joint is the one that reaches.
func (k *IKRig) AddChain(joints ...string) (*IKGoal, error) {
	j, err := k.resolve(joints...)
	if err != nil {
		return nil, err
	}
	return k.add(ikChain, j)
}

// AddChainAt is AddChain by node index.
func (k *IKRig) AddChainAt(joints ...int) (*IKGoal, error) {
	return k.add(ikChain, joints)
}

// AddAim adds a look-at goal on one joint (a head, a weapon).
func (k *IKRig) AddAim(joint string) (*IKGoal, error) {
	j, err := k.resolve(joint)
	if err != nil {
		return nil, err
	}
	return k.add(ikAim, j)
}

// AddAimAt is AddAim by node index.
func (k *IKRig) AddAimAt(joint int) (*IKGoal, error) {
	return k.add(ikAim, []int{joint})
}

func (k *IKRig) resolve(names ...string) ([]int, error) {
	out := make([]int, len(names))
	for i, name := range names {
		j, ok := k.m.JointIndex(name)
		if !ok {
			return nil, fmt.Errorf("render: IK: no joint %q", name)
		}
		out[i] = j
	}
	return out, nil
}

func (k *IKRig) add(kind ikKind, joints []int) (*IKGoal, error) {
	if kind == ikChain && len(joints) < 2 {
		return nil, fmt.Errorf("render: IK: a chain needs two joints or more, got %d", len(joints))
	}
	g := &IKGoal{Weight: 1, Rotation: core.QuatIdentity(), kind: kind}
	for i, j := range joints {
		if j < 0 || j >= len(k.at) || k.at[j] < 0 {
			return nil, fmt.Errorf("render: IK: node %d is not in the model's hierarchy", j)
		}
		if i > 0 {
			up := joints[i-1]
			if !(k.at[j] > k.at[up] && k.at[j] < k.end[up]) {
				return nil, fmt.Errorf("render: IK: joint %q is not below %q", k.m.nodes[j].Name, k.m.nodes[up].Name)
			}
		}
		g.joints = append(g.joints, int32(j))
	}
	g.depth = k.depth[g.joints[0]]
	g.q = make([]core.Quat, len(joints))
	if kind == ikChain {
		g.pos = make([]core.Vec3, len(joints))
		g.orig = make([]core.Vec3, len(joints))
		g.lens = make([]float32, len(joints))
	}
	// Hierarchy order: after every goal that starts at or above this one,
	// so a spine's aim is solved before the reach of an arm that hangs
	// off it, whichever was added first. Goals at one depth keep the
	// order they were added in.
	at := len(k.goals)
	for i, o := range k.goals {
		if o.depth > g.depth {
			at = i
			break
		}
	}
	k.goals = append(k.goals, nil)
	copy(k.goals[at+1:], k.goals[at:])
	k.goals[at] = g
	return g, nil
}

// Remove takes a goal off the rig. A FootIK's goals are the placer's own,
// so they go through it: its pelvis goal takes the whole placer off the
// rig, as FootIK.Remove does (without posing the model again), and a
// leg's goal takes that leg off the placer. Neither can leave the other
// half behind: leg goals held on their last targets with nothing to drive
// them, or a leg the pelvis still waits for. A goal of another rig is not
// this rig's to remove, and nothing happens.
func (k *IKRig) Remove(g *IKGoal) {
	if g == nil {
		return
	}
	if f := g.feet; f != nil && f.rig == k {
		f.drop(g)
		return
	}
	k.remove(g)
}

func (k *IKRig) remove(g *IKGoal) {
	for i, o := range k.goals {
		if o == g {
			k.goals = append(k.goals[:i], k.goals[i+1:]...)
			return
		}
	}
}

// Goals returns the goals in the order they are solved. A FootIK's goals
// are among them: one on its pelvis, which has no inputs of its own, and
// the two-bone goal of each leg. They belong to the placer, which writes
// the leg goals' Weight, Space, Target, End and Rotation at every pose
// (FootLeg.Goal says what is left to the caller); Remove on one of them
// takes the placer, or that leg, with it.
func (k *IKRig) Goals() []*IKGoal { return append([]*IKGoal(nil), k.goals...) }

// SetTransform gives the rig the transform the model is drawn with, which
// takes IKWorld goals into model space. Call it before the Advance (or
// Solve) of the frame. Without it world space is model space. A transform
// that cannot be inverted leaves the world-space goals unsolved.
func (k *IKRig) SetTransform(place core.Mat4) {
	if place == k.place {
		return
	}
	k.place = place
	k.inv, k.hasInv = place.Inverse()
	k.invRot = quatFromBasis(place).Conjugate()
}

// Solve poses the model again from the pose the clip last wrote: the
// hierarchy pass, then the goals. AnimationPlayer.Advance does this
// already; call Solve after moving a target when the frame's Advance has
// run (a foot placed from a ray cast at Sampled), or on a model no player
// drives.
func (k *IKRig) Solve() { k.m.updateWorlds() }

// solve runs the goals over the model's world matrices, which hold the
// sampled pose. It reports whether any goal changed them.
func (k *IKRig) solve() bool {
	if len(k.pinned) != len(k.m.worlds) {
		return false
	}
	any := false
	for _, g := range k.goals {
		g.sampled = matPos(k.m.worlds[g.joints[len(g.joints)-1]])
		if g.kind == ikFeet {
			// A foot placer: it shifts the pelvis and gives the leg
			// goals, which come after it, their targets.
			if g.feet != nil && g.feet.pose() {
				any = true
			}
			continue
		}
		w := g.Weight
		if !(w > 0) {
			continue
		}
		if g.Space == IKWorld && !k.hasInv || !finite3(g.Target) {
			continue
		}
		var ok bool
		switch g.kind {
		case ikTwoBone:
			ok = k.solveTwoBone(g)
		case ikChain:
			ok = k.solveChain(g)
		default:
			ok = k.solveAim(g)
		}
		if ok {
			k.apply(g, min(w, 1))
			any = true
		}
	}
	return any
}

// point and dir take a goal's position or direction into model space.
func (k *IKRig) point(g *IKGoal, p core.Vec3) core.Vec3 {
	if g.Space == IKWorld {
		return k.inv.MulPoint(p)
	}
	return p
}

func (k *IKRig) dir(g *IKGoal, d core.Vec3) core.Vec3 {
	if g.Space == IKWorld {
		return k.inv.MulDir(d)
	}
	return d
}

// apply turns the goal's joints by weight w of their solved turns and
// re-derives the rest of the subtree from the node locals. Each joint
// turns about its own position, which the joint above it has moved.
func (k *IKRig) apply(g *IKGoal, w float32) {
	worlds := k.m.worlds
	if k.stamp++; k.stamp == 0 {
		for i := range k.pinned {
			k.pinned[i] = 0
		}
		k.stamp = 1
	}
	var prevOld, prevNew core.Vec3
	prevQ := core.QuatIdentity()
	for i, j := range g.joints {
		q := g.q[i]
		if w < 1 {
			q = core.QuatIdentity().Slerp(q, w)
		}
		old := worlds[j]
		po := matPos(old)
		pn := po
		if i > 0 {
			pn = prevNew.Add(prevQ.Rotate(po.Sub(prevOld)))
		}
		worlds[j] = turnWorld(old, q, pn)
		k.pinned[j] = k.stamp
		prevOld, prevNew, prevQ = po, pn, q
	}
	root := g.joints[0]
	nodes := k.m.nodes
	for i := k.at[root] + 1; i < k.end[root]; i++ {
		n := k.order[i]
		if k.pinned[n] == k.stamp {
			continue
		}
		worlds[n] = worlds[k.parent[n]].Mul(nodes[n].Local)
	}
}

// solveTwoBone is the analytic solve: the law of cosines places the middle
// joint on the side the pole names, in the plane through the root and the
// target, and the two bones are turned onto the new triangle. The upper
// bone is twisted about itself so that the plane the limb bent in is
// carried onto the new plane, which leaves the lower bone a pure hinge turn.
func (k *IKRig) solveTwoBone(g *IKGoal) bool {
	worlds := k.m.worlds
	a, b, c := matPos(worlds[g.joints[0]]), matPos(worlds[g.joints[1]]), matPos(worlds[g.joints[2]])
	ab, bc := b.Sub(a), c.Sub(b)
	la, lb := ab.Length(), bc.Length()
	reach := la + lb
	if !(la > 1e-9) || !(lb > 1e-9) {
		return false
	}
	at, d := unitLen(k.point(g, g.Target).Sub(a))
	var dir core.Vec3
	switch {
	case d > 1e-6*reach:
		dir = at
	case c.Sub(a).Length() > 1e-6*reach:
		dir = c.Sub(a).Normalize() // a target on the root: fold along the clip's own direction
	default:
		dir = ab.Scale(1 / la)
	}
	// The reach: never past full extension, never inside what the two
	// lengths can fold to.
	d = softReach(d, reach, g.Soft)
	d = max(d, math32.Abs(la-lb), 1e-6*reach)
	x := (la*la + d*d - lb*lb) / (2 * d)
	h := math32.Sqrt(max(la*la-x*x, 0))
	// The side the middle joint goes to.
	var side core.Vec3
	switch g.PoleMode {
	case IKPoleDir:
		side = k.dir(g, g.Pole)
	case IKPolePoint:
		side = k.point(g, g.Pole).Sub(a)
	default:
		side = ab
	}
	n, ok := across(side, dir)
	if !ok && g.PoleMode != IKPoleNone {
		n, ok = across(ab, dir) // the pole lies along the limb: the clip's bend
	}
	if !ok {
		n = anyAcross(dir) // a straight limb and no pole: any side, the same every time
	}
	b2 := a.Add(dir.Scale(x)).Add(n.Scale(h))
	c2 := a.Add(dir.Scale(d))
	ab2, bc2 := b2.Sub(a), c2.Sub(b2)

	q1 := quatArc(ab.Scale(1/la), ab2.Normalize(), core.Vec3{})
	n0, n1 := ab.Cross(bc), ab2.Cross(bc2)
	if flat := 1e-4 * la * lb; n0.Length() > flat && n1.Length() > flat {
		q1 = quatArc(q1.Rotate(n0).Normalize(), n1.Normalize(), ab2.Normalize()).Mul(q1).Normalize()
	}
	q2 := quatArc(q1.Rotate(bc).Normalize(), bc2.Normalize(), core.Vec3{}).Mul(q1).Normalize()
	g.q[0], g.q[1] = q1, q2
	switch g.End {
	case IKEndKeep:
		g.q[2] = core.QuatIdentity()
	case IKEndTarget:
		want := g.Rotation.Normalize()
		if g.Space == IKWorld {
			want = k.invRot.Mul(want)
		}
		g.q[2] = want.Mul(quatFromBasis(worlds[g.joints[2]]).Conjugate()).Normalize()
	default:
		g.q[2] = q2
	}
	return true
}

// softReach limits a reach of d to a chain of length full. With soft > 0
// the last soft share of the length is approached exponentially, so the
// limb slows into full extension instead of snapping straight.
func softReach(d, full, soft float32) float32 {
	if soft <= 0 {
		return min(d, full)
	}
	zone := full * min(soft, 1)
	free := full - zone
	if d <= free {
		return d
	}
	return free + zone*(1-math32.Exp(-(d-free)/zone))
}

// solveChain is FABRIK: backward from the target, forward from the root,
// until the end is within the tolerance. The positions it finds become one
// turn per joint, each the least rotation that brings the bone, as the
// joint above already turned it, onto its solved direction.
func (k *IKRig) solveChain(g *IKGoal) bool {
	worlds := k.m.worlds
	n := len(g.joints)
	var total float32
	for i, j := range g.joints {
		g.orig[i] = matPos(worlds[j])
		g.pos[i] = g.orig[i]
		if i > 0 {
			g.lens[i-1] = g.orig[i].Sub(g.orig[i-1]).Length()
			total += g.lens[i-1]
		}
	}
	if !(total > 1e-9) {
		return false
	}
	pos, lens := g.pos, g.lens
	target := k.point(g, g.Target)
	root := pos[0]
	if dir, d := unitLen(target.Sub(root)); d >= total {
		// Out of reach: straight at it.
		for i := 0; i < n-1; i++ {
			pos[i+1] = pos[i].Add(dir.Scale(lens[i]))
		}
	} else {
		tol := g.Tolerance
		if tol <= 0 {
			tol = 1e-4 * total
		}
		iters := g.Iterations
		if iters <= 0 {
			iters = 16
		}
		for it := 0; it < iters && pos[n-1].Sub(target).Length() > tol; it++ {
			pos[n-1] = target
			for i := n - 2; i >= 0; i-- {
				pos[i] = pos[i+1].Add(unitOr(pos[i].Sub(pos[i+1]), g.orig[i].Sub(g.orig[i+1])).Scale(lens[i]))
			}
			pos[0] = root
			for i := 0; i < n-1; i++ {
				pos[i+1] = pos[i].Add(unitOr(pos[i+1].Sub(pos[i]), g.orig[i+1].Sub(g.orig[i])).Scale(lens[i]))
			}
		}
	}
	q := core.QuatIdentity()
	for i := 0; i < n-1; i++ {
		if lens[i] > 1e-9 {
			from := q.Rotate(g.orig[i+1].Sub(g.orig[i])).Normalize()
			q = quatArc(from, pos[i+1].Sub(pos[i]).Normalize(), core.Vec3{}).Mul(q).Normalize()
		}
		g.q[i] = q
	}
	g.q[n-1] = q
	return true
}

// solveAim turns one joint so its Axis points at the target, by no more
// than MaxAngle from where the clip pointed it, then rolls it about the
// aim so its UpAxis leans towards Up.
func (k *IKRig) solveAim(g *IKGoal) bool {
	w := k.m.worlds[g.joints[0]]
	p := matPos(w)
	axis := g.Axis
	if axis == (core.Vec3{}) {
		axis = core.V3(0, 0, 1)
	}
	fwd, lf := unitLen(w.MulDir(axis))
	to, lt := unitLen(k.point(g, g.Target).Sub(p))
	if !(lf > 1e-9) || !(lt > 1e-9) {
		return false
	}
	q := quatArc(fwd, to, core.Vec3{})
	if g.MaxAngle > 0 {
		if ang := math32.Acos(min(max(fwd.Dot(to), -1), 1)); ang > g.MaxAngle {
			q = core.QuatIdentity().Slerp(q, g.MaxAngle/ang)
			to = q.Rotate(fwd)
		}
	}
	if g.Up != (core.Vec3{}) {
		upAxis := g.UpAxis
		if upAxis == (core.Vec3{}) {
			upAxis = core.V3(0, 1, 0)
		}
		have, ok1 := across(q.Rotate(w.MulDir(upAxis)), to)
		want, ok2 := across(k.dir(g, g.Up), to)
		if ok1 && ok2 {
			q = quatArc(have, want, to).Mul(q).Normalize()
		}
	}
	g.q[0] = q
	return true
}

// ---- small math ----

func matPos(m core.Mat4) core.Vec3 { return core.Vec3{X: m[12], Y: m[13], Z: m[14]} }

// turnWorld turns a world matrix's axes by q and puts its origin at pos.
func turnWorld(m core.Mat4, q core.Quat, pos core.Vec3) core.Mat4 {
	r := q.Mat4()
	out := m
	for c := 0; c < 12; c += 4 {
		x, y, z := m[c], m[c+1], m[c+2]
		out[c] = r[0]*x + r[4]*y + r[8]*z
		out[c+1] = r[1]*x + r[5]*y + r[9]*z
		out[c+2] = r[2]*x + r[6]*y + r[10]*z
	}
	out[12], out[13], out[14] = pos.X, pos.Y, pos.Z
	return out
}

func finite3(v core.Vec3) bool {
	s := v.X + v.Y + v.Z
	return s-s == 0 // false for an infinity or a NaN in any component
}

// unitLen is v's direction and length, for any finite v: the largest
// component is divided out first, so a far target's length does not
// overflow into a zero direction.
func unitLen(v core.Vec3) (core.Vec3, float32) {
	big := max(math32.Abs(v.X), math32.Abs(v.Y), math32.Abs(v.Z))
	if !(big > 0) || math32.IsInf(big, 0) {
		return core.Vec3{}, 0
	}
	u := v.Scale(1 / big)
	l := u.Length()
	return u.Scale(1 / l), l * big
}

// across is the unit part of v at right angles to the unit vector along;
// false when v has (next to) none.
func across(v, along core.Vec3) (core.Vec3, bool) {
	p := v.Sub(along.Scale(v.Dot(along)))
	l := p.Length()
	if !(l > 1e-5*v.Length()) || l == 0 {
		return core.Vec3{}, false
	}
	return p.Scale(1 / l), true
}

// anyAcross is a unit vector at right angles to the unit vector u, chosen
// by u alone.
func anyAcross(u core.Vec3) core.Vec3 {
	e := core.V3(1, 0, 0)
	ax, ay, az := math32.Abs(u.X), math32.Abs(u.Y), math32.Abs(u.Z)
	if ay <= ax && ay <= az {
		e = core.V3(0, 1, 0)
	} else if az <= ax && az <= ay {
		e = core.V3(0, 0, 1)
	}
	return u.Cross(e).Normalize()
}

// unitOr is v's direction, or other's when v has no length.
func unitOr(v, other core.Vec3) core.Vec3 {
	if l := v.Length(); l > 1e-12 {
		return v.Scale(1 / l)
	}
	return other.Normalize()
}

// quatArc is the least rotation taking the unit vector u to the unit
// vector v. When they are opposite every half turn across u does it: the
// one about axis if that is given, else about anyAcross(u).
func quatArc(u, v, axis core.Vec3) core.Quat {
	d := u.Dot(v)
	if d < -0.999999 {
		if axis == (core.Vec3{}) {
			axis = anyAcross(u)
		}
		return core.Quat{X: axis.X, Y: axis.Y, Z: axis.Z}
	}
	c := u.Cross(v)
	return core.Quat{X: c.X, Y: c.Y, Z: c.Z, W: 1 + d}.Normalize()
}

// quatFromBasis is the rotation of a matrix's axes, their scale removed.
func quatFromBasis(m core.Mat4) core.Quat {
	x := core.Vec3{X: m[0], Y: m[1], Z: m[2]}.Normalize()
	y := core.Vec3{X: m[4], Y: m[5], Z: m[6]}.Normalize()
	z := core.Vec3{X: m[8], Y: m[9], Z: m[10]}.Normalize()
	var q core.Quat
	switch tr := x.X + y.Y + z.Z; {
	case tr > 0:
		s := math32.Sqrt(tr+1) * 2
		q = core.Quat{X: (y.Z - z.Y) / s, Y: (z.X - x.Z) / s, Z: (x.Y - y.X) / s, W: s / 4}
	case x.X > y.Y && x.X > z.Z:
		s := math32.Sqrt(1+x.X-y.Y-z.Z) * 2
		q = core.Quat{X: s / 4, Y: (y.X + x.Y) / s, Z: (z.X + x.Z) / s, W: (y.Z - z.Y) / s}
	case y.Y > z.Z:
		s := math32.Sqrt(1+y.Y-x.X-z.Z) * 2
		q = core.Quat{X: (y.X + x.Y) / s, Y: s / 4, Z: (z.Y + y.Z) / s, W: (z.X - x.Z) / s}
	default:
		s := math32.Sqrt(1+z.Z-x.X-y.Y) * 2
		q = core.Quat{X: (z.X + x.Z) / s, Y: (z.Y + y.Z) / s, Z: s / 4, W: (x.Y - y.X) / s}
	}
	return q.Normalize()
}
