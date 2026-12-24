package render

// Foot placement (roadmap G3-28): the feet of a walking character follow
// the ground under them, on top of the two-bone goals of ik.go.
//
//	feet, _ := render.NewFootIK(actor, "Hips", ground) // ground: a GroundQuery
//	feet.AddLeg("LeftUpLeg", "LeftLeg", "LeftFoot")
//	feet.AddLeg("RightUpLeg", "RightLeg", "RightFoot")
//	// each fixed tick:
//	actor.IK().SetTransform(place) // where the character stands this tick
//	feet.Step(dt)                  // a tick of dt for the feet
//	states.Step(dt)                // or player.Advance(dt): the clip's pose, and the feet placed in it
//	// after a teleport: SetTransform(place), then feet.Reset()
//
// What it does to a pose:
//
//   - Under every foot the ground is asked for (GroundQuery), at the place
//     the clip has the foot. The foot joint is moved straight up or down by
//     the difference between that ground and the clip's own ground plane
//     (model y = GroundY, carried by the transform), so a foot keeps the
//     height above the ground the clip gave it: planted in the stance, its
//     arc in the swing. The correction is applied through the whole
//     stride, not only in contact, so a foot arrives at a step already at
//     the step's height.
//   - The pelvis is moved by the correction of the lowest foot, which is
//     the amount that foot needs to reach its ground with the leg the clip
//     gave it; the other leg bends more. It goes no lower than PelvisDrop
//     below what the highest foot asks for.
//   - The foot is turned from the clip's orientation by the turn that
//     takes the world's up to the ground's normal, by no more than MaxTilt.
//   - Each of these moves towards its target at a bounded rate (FootSpeed,
//     PelvisSpeed, TiltSpeed) and arrives exactly: a target that moves
//     slower than the rate (any continuous ground) is followed without
//     lag, a jump in it (a riser crossed, a ledge) is taken as a ramp of
//     jump/rate seconds.
//
// Where it runs and what a tick is: the placer is a goal on the model's
// rig, at its pelvis, so it works inside the hierarchy pass every re-pose
// ends with (ik.go), after any goal above the pelvis and before the legs'
// own two-bone goals. There is no second pass over the hierarchy. Step(dt)
// closes a tick: it keeps the corrections as the last pose left them and
// gives the poses that follow dt to move them by. Every pose solved until
// the next Step starts from the kept corrections, so posing the model
// twice in a tick (a Play and then the Advance, a Seek, IKRig.Solve) moves
// them once, not twice, and the corrections after a tick depend only on
// the corrections before it, dt, the last pose of the tick, the transform
// and what the ground answered. A replay of the ticks gives the same
// poses, and nothing about the camera or about what was drawn enters.
//
// Contact is read from the clip, as the animated foot's height and speed:
// a foot is in contact (planted) while the sampled pose holds its sole
// within ContactHeight of the clip's ground plane and the foot, carried
// by the transform, moves over the ground slower than ContactSpeed
// (FootLeg.Contact: 1 in contact, falling to 0 at twice either figure).
// Height and speed were chosen over clip events because they need no
// authored marks and hold for a crossfade or a layered pose as they do for
// one clip; the speed is what tells a foot that stands from one that is low
// at the start or the end of its swing, or that a crossfade is sliding.
// The feet are corrected through the whole stride, so contact does not
// switch the correction on; it is where the tolerance below is promised,
// it holds a planted foot's ground still (GroundHold), and it is what a
// caller hangs footsteps on.
//
// Tolerance (FootTolerance): on every tick a foot is in contact, its sole
// is within FootTolerance (0.02 in model units: the contact band of 0.01
// plus 0.01) of the ground under it, with five exceptions:
//   - Ground that jumped under the foot (a riser crossed): for the
//     jump/FootSpeed seconds of the ramp the foot is on its way (a foot
//     that comes down on the edge of a riser it has just crossed). 0.06 s
//     for a riser of 0.15: 4 ticks at 60 a second.
//   - A held ground (GroundHold): a foot in contact keeps the ground of
//     where it came down until it is GroundHold from there, so one that
//     slides over an edge (a stop with a crossfade) is out by the whole
//     rise for up to GroundHold/its speed seconds and a tick before that
//     ramp starts, and one that stops past an edge while it is still
//     within GroundHold of where it came down stands on the height it
//     came from for as long as it stands.
//     Measured at 60 ticks a second over a riser of 0.10
//     (TestFootIKHeldGroundAtAnEdge): slid at 0.25 a second, outside the
//     tolerance for at most 3 ticks; at 0.10, 6 ticks; at 0.02, 29 ticks.
//   - A pelvis that cannot get low enough (PelvisDrop: the second
//     fallback below).
//   - A clip that holds the sole under its own plane: the contact band is
//     one-sided, so that foot is in contact, and it keeps the clip's
//     height over the ground like any other: a sole the clip has 0.03
//     under its plane is 0.03 under the ground.
//   - A leg whose goal has a Soft (FootLeg.Goal). A soft zone misses a
//     target inside it, and such a leg is solved at every pose, so
//     where the leg is within Soft of straight its foot ends short of
//     where the placer put it, towards the hip, by at most Soft × the
//     leg's length / e (0.37 × Soft × length, with the leg straight),
//     on level ground as on a step. Standing on straight legs on level
//     ground (TestReviewG328R2SoftOnAStraightLeg), the fixture's sole
//     is 0.0147 above the ground at a Soft of 0.05 and 0.0294 at 0.1;
//     its own clips keep the knees bent and show nothing at 0.05.
//
// No pop: per tick a foot joint's correction changes by at most
// FootSpeed·dt, and the pelvis' by PelvisSpeed·dt on the way up and
// FootSpeed·dt on the way down, in model units, whatever the ground does
// and in every one of those exceptions. A knee is where the two-bone
// solve puts it between its hip and its foot: while the leg is bent as a
// walk bends it, the knee moves about as far as the two together, and
// faster only where a leg is pulled straight (the unreachable case below).
//
// Fallbacks, all at the same bounded rates:
//   - No ground under a foot (the query says so, or answers above StepUp
//     or below StepDown from the clip's plane, or not a number): that foot
//     goes back to the clip's pose and the pelvis ignores it.
//   - Ground further below one foot than PelvisDrop below the other: the
//     pelvis stops PelvisDrop below the higher foot, and the leg that
//     cannot reach is stretched straight towards its ground and ends short
//     of it (the two-bone solve's clamp).
//   - Weight 0, a nil Ground, a transform that cannot be inverted: the
//     clip's pose. Where every correction is exactly zero (flat ground at
//     the clip's plane) the goals are skipped and the pose is the clip's
//     bit for bit.
//   - A leg whose goal the caller gave a pole or a soft zone (FootLeg.Goal)
//     is the exception to "the clip's pose": it is solved at every pose,
//     to the clip's own foot while nothing is corrected, so its knee is
//     where the pole puts it on flat ground and at Weight 0 as on a step,
//     and does not jump to the pole's side at the tick a correction
//     starts. With a pole alone the foot stays the clip's, and the knee
//     is the clip's only as far as the pole lies in the plane the clip
//     bends the leg in. With a Soft the foot ends short of the clip's
//     wherever the clip holds the leg within Soft of straight, on level
//     ground too (the tolerance's fifth exception). A pole or a Soft
//     given in mid-run is not eased in: the knee is the pole's, whole,
//     in the next pose.
//
// Limits:
//   - The transform is taken as upright (its up is the world's +Y, any
//     yaw, a uniform scale), and the ground as a height under a point.
//   - The corrections are relative to the transform, so the transform has
//     to move smoothly in height (a ramp over a staircase, as character
//     controllers have it); a jump in it shows as the feet catching up at
//     FootSpeed unless Reset is called.
//   - A foot is a point under its joint: nothing keeps a toe off a riser,
//     and a swinging foot is not steered around a step's nose, it crosses
//     it while its correction rises.
//   - A planted foot is not locked in place: where the clip slides it
//     (a stop with a crossfade), it slides, and across a riser it is off
//     the ground for the time its ground is held and the rise/FootSpeed
//     seconds the ramp takes (the tolerance's first two exceptions).
//   - The rate limit is linear (constant speed, then stop), not a spring.
//   - A player that is stopped poses nothing, so its feet take a tick's
//     step at the Step after (one tick late).

import (
	"fmt"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// FootTolerance is how far the sole of a foot in contact may be from the
// ground under it, in model units, under the conditions footik.go gives:
// the contact band (the default ContactHeight, 0.01) plus 0.01.
const FootTolerance = 0.02

// GroundQuery reports the ground under a point: the height y of the
// highest surface at (p.X, p.Z) that is not above p.Y and not more than
// down below it, and that surface's normal (any length; zero means
// straight up). ok false means there is none. A height field can ignore
// p.Y and down, since the caller checks the range itself; a physics world
// casts a ray from p down by down. It is called once per leg for every
// pose the model is given, from inside that pose, so it must not pose the
// model itself, and it should answer from the world alone: the replay of
// a run is as exact as its answers are.
type GroundQuery func(p core.Vec3, down float32) (y float32, normal core.Vec3, ok bool)

// FootIK places the feet of one model instance on the ground. The
// exported fields are read at every pose and may be changed between
// ticks; lengths and speeds are in model units and are scaled by the
// transform given to IKRig.SetTransform.
//
// No value of a field reaches the pose, or what the placer reports, as
// something that is not a number. A field that is NaN counts as the 0 of
// its kind: no weight, no drop, no tilt, no hold, a contact band of no
// width, no bound for a rate; a NaN GroundY, StepUp, StepDown or leg's
// Height leaves no ground under the foot (the clip's pose), and a NaN
// GroundY or Height no contact either. An infinite value is taken as it
// reads where that means something (a rate without bound, a drop without
// limit, a contact band or a hold without end; Weight is held to 0..1)
// and as no ground for those four. A negative one is what each field
// says of "0 or less"; a StepUp and StepDown that sum to less than 0
// leave nothing to look in, and the ground is not asked.
type FootIK struct {
	// Ground answers for the world. nil leaves the clip's pose.
	Ground GroundQuery
	// Weight scales every correction: 1 places the feet, 0 leaves the
	// clip's pose (set it to 0 while the character is in the air). A
	// change is taken at the bounded rates like any other.
	Weight float32
	// GroundY is the height, in model space, of the plane the clips were
	// authored on.
	GroundY float32
	// ContactHeight and ContactSpeed say when a foot is in contact: while
	// the clip holds its sole within ContactHeight of the clip's plane and
	// the foot moves over the ground (the clip's foot carried by the
	// transform, horizontally, per second) slower than ContactSpeed. A
	// ContactSpeed of 0 or less leaves the height alone to decide, which
	// is what a character that walks on the spot needs.
	ContactHeight, ContactSpeed float32
	// StepUp and StepDown bound how far above and below the clip's plane
	// the ground under a foot is looked for and followed.
	StepUp, StepDown float32
	// PelvisDrop is how far the pelvis may go below what the highest foot
	// asks for, to let the lowest reach. 0 or less, or not a number: it
	// stays with the highest foot. Infinite: no limit.
	PelvisDrop float32
	// FootSpeed bounds how fast a foot's vertical correction changes, per
	// second, and PelvisSpeed how fast the pelvis' rises. The pelvis comes
	// down as fast as a foot (FootSpeed): the foot that reaches down needs
	// it there, and a pelvis that came down slower would leave that leg
	// pulled straight for a few ticks, where a knee moves much faster than
	// either rate. TiltSpeed, in radians per second, bounds how fast a
	// foot's ground normal turns. 0 or less: no bound.
	FootSpeed, PelvisSpeed, TiltSpeed float32
	// MaxTilt is the most a foot is turned from the clip's orientation
	// towards the ground's normal, in radians. 0 or less: not turned.
	MaxTilt float32
	// GroundHold is how far a foot in contact may creep from the place it
	// came down on and still be given the ground of that place: a foot
	// that stands on an edge keeps one of the two heights instead of
	// flickering between them as its position rounds to either side.
	GroundHold float32

	rig    *IKRig
	goal   *IKGoal // on the pelvis: the feet's place in the solve order
	pelvis int32
	legs   []*FootLeg

	// The pelvis' correction, world units along +Y: as the last Step kept
	// it, and as the last pose made it.
	kept, offset float32
	dt           float32 // the tick the poses until the next Step move by
	live         bool    // kept holds a solution; false: the next pose takes its targets at once
	posed        bool    // a pose was solved since the last Step
}

// footState is what a leg carries from tick to tick.
type footState struct {
	d     float32   // the foot joint's correction, world units along +Y
	n     core.Vec3 // the ground's normal as the foot follows it, world
	last  core.Vec3 // where the clip had the foot, in the world
	hold  core.Vec3 // where a foot in contact has its ground asked for
	held  bool
	speed float32 // the clip's foot over the ground, model units per second
}

// FootLeg is one leg of a FootIK.
type FootLeg struct {
	// Height is the foot joint's height above the sole, in model units.
	// AddLeg measures it from the pose the model is in (the joint's
	// height above GroundY), which is right in a pose that stands on the
	// ground, the bind pose of most characters; set it otherwise.
	Height float32

	goal *IKGoal
	foot int32

	kept, now footState // as the last Step kept it; as the last pose made it

	// Of the last pose.
	contact  float32
	tilt     core.Quat // the turn from up to the foot's up, world
	tilted   bool
	grounded bool
}

// NewFootIK makes the foot placement of a model instance: pelvis is the
// joint the legs hang from (by name, as Model.JointIndex resolves it),
// ground the world's answer. The defaults fit a character of human size in
// metres at 60 ticks a second: ContactHeight 0.01, ContactSpeed 0.3, StepUp
// and StepDown 0.4, PelvisDrop 0.35, FootSpeed 2.5, PelvisSpeed 1.5,
// TiltSpeed 4, MaxTilt 0.6, GroundHold 0.01.
//
// A pelvis has one placer: a second on a joint that has one is an error,
// since both would shift the pelvis by the whole correction and the feet
// would end that far under the ground. To set a character up again,
// Remove the old placer first.
func NewFootIK(m *Model, pelvis string, ground GroundQuery) (*FootIK, error) {
	j, ok := m.JointIndex(pelvis)
	if !ok {
		return nil, fmt.Errorf("render: foot IK: no joint %q", pelvis)
	}
	return NewFootIKAt(m, j, ground)
}

// NewFootIKAt is NewFootIK with the pelvis by node index.
func NewFootIKAt(m *Model, pelvis int, ground GroundQuery) (*FootIK, error) {
	k := m.IK()
	for _, o := range k.goals {
		if o.kind == ikFeet && int(o.joints[0]) == pelvis {
			return nil, fmt.Errorf("render: foot IK: the pelvis %q already has a placer (Remove it first)", m.nodes[pelvis].Name)
		}
	}
	g, err := k.add(ikFeet, []int{pelvis})
	if err != nil {
		return nil, err
	}
	f := &FootIK{
		Ground: ground, Weight: 1,
		ContactHeight: 0.01, ContactSpeed: 0.3, StepUp: 0.4, StepDown: 0.4, PelvisDrop: 0.35,
		FootSpeed: 2.5, PelvisSpeed: 1.5, TiltSpeed: 4, MaxTilt: 0.6, GroundHold: 0.01,
		rig: k, goal: g, pelvis: int32(pelvis),
	}
	g.feet = f
	return f, nil
}

// AddLeg adds a leg: its upper joint (below the pelvis), its lower joint
// and its foot, by name. The leg is a two-bone goal on the rig that this
// placer drives. On a placer that was removed it is an error.
func (f *FootIK) AddLeg(upper, lower, foot string) (*FootLeg, error) {
	j, err := f.rig.resolve(upper, lower, foot)
	if err != nil {
		return nil, err
	}
	return f.AddLegAt(j[0], j[1], j[2])
}

// AddLegAt is AddLeg by node index.
func (f *FootIK) AddLegAt(upper, lower, foot int) (*FootLeg, error) {
	k := f.rig
	if f.goal == nil {
		return nil, fmt.Errorf("render: foot IK: the placer was removed (make a new one with NewFootIK)")
	}
	if upper < 0 || upper >= len(k.at) || !(k.at[upper] > k.at[f.pelvis] && k.at[upper] < k.end[f.pelvis]) {
		return nil, fmt.Errorf("render: foot IK: the leg's upper joint (node %d) is not below the pelvis %q", upper, k.m.nodes[f.pelvis].Name)
	}
	g, err := k.add(ikTwoBone, []int{upper, lower, foot})
	if err != nil {
		return nil, err
	}
	g.Weight, g.feet = 0, f
	if len(k.m.worlds) != len(k.m.nodes) {
		k.m.updateWorlds()
	}
	up := core.V3(0, 1, 0)
	l := &FootLeg{goal: g, foot: int32(foot), tilt: core.QuatIdentity()}
	l.kept.n, l.now.n = up, up
	// The joint's height as the clip has it: the pose without this
	// placer's own corrections.
	y := k.m.worlds[foot][13]
	if f.live {
		y -= k.inv.MulDir(up).Y * f.offset
	}
	l.Height = max(y-f.GroundY, 0)
	f.legs = append(f.legs, l)
	return l, nil
}

// Legs returns the legs in the order they were added.
func (f *FootIK) Legs() []*FootLeg { return append([]*FootLeg(nil), f.legs...) }

// PelvisOffset is the pelvis' correction in the last pose, along the
// world's +Y in the units of the transform (negative: lowered).
func (f *FootIK) PelvisOffset() float32 { return f.offset }

// Remove takes the placer and its legs' goals off the rig and poses the
// model again without them. That is the end of the placer: AddLeg is an
// error from then on, Step, Reset and a second Remove do nothing, and the
// pelvis is free for a new one (NewFootIK).
func (f *FootIK) Remove() {
	if f.goal == nil {
		return
	}
	f.detach()
	f.rig.Solve()
}

// detach takes the placer's goals off the rig, without posing the model.
func (f *FootIK) detach() {
	if f.goal == nil {
		return
	}
	for _, l := range f.legs {
		f.rig.remove(l.goal)
		l.goal.feet = nil
	}
	f.rig.remove(f.goal)
	f.goal.feet, f.goal = nil, nil
	f.legs, f.live, f.offset, f.kept = nil, false, 0, 0
}

// drop is IKRig.Remove for a goal of this placer. The goals are the
// placer's (the pelvis goal is its place in the solve order, a leg's goal
// its hand on that leg), so neither goes without the placer knowing: the
// pelvis goal takes the whole placer off, as Remove does, and a leg's goal
// takes that leg off the placer, which goes on with the legs it has left
// (the leg is the clip's again, under the pelvis the others place).
func (f *FootIK) drop(g *IKGoal) {
	if g == f.goal {
		f.detach()
		return
	}
	for i, l := range f.legs {
		if l.goal == g {
			f.rig.remove(g)
			g.feet = nil
			f.legs = append(f.legs[:i], f.legs[i+1:]...)
			return
		}
	}
}

// Goal is the leg's two-bone goal. The placer writes its Weight, Space,
// Target, End and Rotation at every pose; PoleMode, Pole and Soft are the
// caller's (a pole keeps the knee forward where a clip holds the leg
// straight). The pole is read in model space (the Space the placer
// writes). With a pole or a Soft set the leg is solved at every pose, to
// the clip's own foot while there is nothing to correct, so the knee
// stays on the pole's side and does not jump when a correction starts;
// with neither, a leg with nothing to correct is the clip's bit for bit.
// With a Soft that solve ends short of the foot it is given where the
// leg is within Soft of straight, on level ground too (the tolerance's
// fifth exception). A pole or a Soft set in mid-run is not eased in: the
// knee is where the pole puts it in the next pose.
func (l *FootLeg) Goal() *IKGoal { return l.goal }

// Contact is 1 while the foot is in contact, as the last pose found it:
// the clip holds its sole within ContactHeight of the clip's ground plane
// and it moves over the ground slower than ContactSpeed. It falls to 0 at
// twice either figure. Both are read from the animated foot before any
// correction. It is always a number from 0 to 1: 0 where GroundY, Height
// or the foot's place is not a finite number.
func (l *FootLeg) Contact() float32 { return l.contact }

// Grounded reports whether the last pose found ground under the foot.
func (l *FootLeg) Grounded() bool { return l.grounded }

// Offset is the foot joint's correction in the last pose, along the
// world's +Y in the units of the transform.
func (l *FootLeg) Offset() float32 { return l.now.d }

// Step is the feet's tick: call it once per fixed tick, after
// IKRig.SetTransform and before the tick's AnimationPlayer.Advance (or
// AnimStates.Step). It keeps the corrections as the last pose left them
// and gives the poses that follow dt to move them by, each from the kept
// corrections. If no pose was solved since the last Step (a stopped
// player poses nothing), it poses the model first, so that tick is not
// lost. The first pose after NewFootIK takes its targets at once, as
// Reset does.
func (f *FootIK) Step(dt float32) {
	if f.goal == nil {
		return // removed
	}
	if !f.posed {
		f.rig.Solve()
	}
	f.keep()
	if !(dt > 0) || !finite32(dt) {
		dt = 0
	}
	f.dt, f.posed = dt, false
}

// keep makes the last pose's corrections the ones the next poses start from.
func (f *FootIK) keep() {
	f.kept = f.offset
	for _, l := range f.legs {
		l.kept = l.now
	}
}

// Reset snaps every correction to its target for the pose and the
// transform as they stand, and poses the model: after a teleport (call
// IKRig.SetTransform first), or a cut in the animation, the pose is the
// solved one at once, with nothing left to settle. Nothing of the place
// before is kept: the corrections, the ground normal the feet followed, a
// planted foot's held ground and the foot's speed all start again, so the
// ticks that follow are those of a placer made here and now. Where the
// feet had settled it changes nothing.
func (f *FootIK) Reset() {
	if f.goal == nil {
		return // removed
	}
	f.live = false
	f.rig.Solve()
}

// pose is the placer's turn in IKRig.solve, on the world matrices of the
// pose being solved: after every goal above the pelvis and before the
// legs'. It moves the corrections from where the last Step kept them
// towards the ground under this pose's feet, shifts the pelvis and what
// hangs from it, and gives the legs' goals their targets. It reports
// whether it moved anything.
func (f *FootIK) pose() bool {
	k := f.rig
	worlds := k.m.worlds
	f.advance(f.dt, !f.live)
	f.posed = true
	if !f.live {
		f.live = true
		f.keep()
	}
	// The world's up as a displacement in model space. Without it (a
	// transform that cannot be inverted) nothing is corrected.
	var up core.Vec3
	moved := false
	if k.hasInv {
		up = k.inv.MulDir(core.V3(0, 1, 0))
	}
	if k.hasInv && f.offset != 0 {
		shift := up.Scale(f.offset)
		for i := k.at[f.pelvis]; i < k.end[f.pelvis]; i++ {
			n := k.order[i]
			worlds[n][12] += shift.X
			worlds[n][13] += shift.Y
			worlds[n][14] += shift.Z
		}
		moved = true
	}
	for _, l := range f.legs {
		g := l.goal
		// A leg the caller gave a pole or a soft zone is solved at every
		// pose, to the clip's own foot while nothing is corrected: its
		// knee is where the pole puts it before a correction starts as
		// after, so it does not jump when one does.
		shaped := g.PoleMode != IKPoleNone || g.Soft > 0
		if !k.hasInv {
			g.Weight = 0
			if shaped {
				g.Weight, g.Space, g.Target, g.End = 1, IKModel, matPos(worlds[l.foot]), IKEndKeep
			}
			continue
		}
		if f.offset == 0 && l.now.d == 0 && !l.tilted && !shaped {
			g.Weight = 0 // nothing to correct: the clip's leg, bit for bit
			continue
		}
		// The foot joint where the clip had it (the pelvis' shift taken
		// off again), moved by its own correction.
		at := matPos(worlds[l.foot]).Add(up.Scale(l.now.d - f.offset))
		g.Weight, g.Space, g.Target = 1, IKModel, at
		if l.tilted {
			turn := k.invRot.Mul(l.tilt).Mul(k.invRot.Conjugate())
			g.End, g.Rotation = IKEndTarget, turn.Mul(quatFromBasis(worlds[l.foot])).Normalize()
		} else {
			g.End = IKEndKeep
		}
	}
	return moved
}

// advance moves the corrections from the kept ones one tick of dt towards
// the ground under the feet of the pose in the model's world matrices,
// which no goal of this placer has touched yet. With snap they take their
// targets at once.
func (f *FootIK) advance(dt float32, snap bool) {
	k := f.rig
	place := k.place
	up := core.V3(0, 1, 0)
	s := core.Vec3{X: place[4], Y: place[5], Z: place[6]}.Length()
	w := min(max(f.Weight, 0), 1)
	if f.Ground == nil || !k.hasInv || !(s > 0) || !finite32(s) || !(w > 0) {
		w = 0
	}
	lo, hi := float32(0), float32(0)
	any := false
	for _, l := range f.legs {
		clip := matPos(k.m.worlds[l.foot])
		at := place.MulPoint(clip)
		st := l.kept
		// Contact: the clip's sole near its plane, and the foot still over
		// the ground. A snap has no tick behind it to take a speed from.
		switch {
		case snap || !finite3(at) || !finite3(st.last):
			st.speed, st.held = 0, false
		case dt > 0 && s > 0:
			st.speed = core.V2(at.X-st.last.X, at.Z-st.last.Z).Length() / (dt * s)
		}
		st.last = at
		l.contact = band(clip.Y-f.GroundY-l.Height, f.ContactHeight)
		if f.ContactSpeed > 0 {
			l.contact *= band(st.speed, f.ContactSpeed)
		}
		// A foot in contact is given the ground of where it came down
		// while it stays within GroundHold of there.
		ask := at
		if st.held && l.contact == 1 && core.V2(at.X-st.hold.X, at.Z-st.hold.Z).Length() <= f.GroundHold*s {
			ask = st.hold
		} else {
			st.hold, st.held = at, l.contact == 1
		}

		var td, h float32
		var n core.Vec3
		tn := up
		grounded := false
		if w > 0 {
			base := place.MulPoint(core.V3(clip.X, f.GroundY, clip.Z))
			from := core.V3(ask.X, base.Y+f.StepUp*s, ask.Z)
			down := (f.StepUp + f.StepDown) * s
			if finite3(from) && finite32(down) && down >= 0 {
				y, gn, ok := f.Ground(from, down)
				if ok && finite32(y) && y <= from.Y && y >= from.Y-down {
					grounded = true
					h = y - base.Y
					n = groundNormal(gn)
					tn = n
					if w < 1 {
						tn = turnTowards(up, n, w*angleBetween(up, n))
					}
				}
			}
		}
		// The normal the foot follows, then the foot's own up: that
		// normal, held within MaxTilt of straight up.
		if snap || f.TiltSpeed <= 0 {
			st.n = tn
		} else {
			st.n = turnTowards(st.n, tn, f.TiltSpeed*dt)
		}
		if st.n.Y > 0.9999999 {
			st.n = up
		}
		u := up
		if f.MaxTilt > 0 {
			u = turnTowards(up, st.n, f.MaxTilt)
		}
		l.tilted = u != up
		l.tilt = core.QuatIdentity()
		if l.tilted {
			l.tilt = quatArc(up, u, core.Vec3{})
		}
		if grounded {
			// The sole is Height below the joint along the foot's up. For
			// it to lie on the ground's plane (normal n through the point
			// under the joint), the joint stands Height·(n·u)/n.y above
			// that point, where the clip had it Height above its plane.
			td = w * (h + l.Height*s*(n.Dot(u)/n.Y-1))
			if !finite32(td) {
				td, grounded = 0, false
			}
		}
		if grounded {
			if !any {
				lo, hi, any = td, td, true
			}
			lo, hi = min(lo, td), max(hi, td)
		}
		l.grounded = grounded
		st.d = approach(st.d, td, f.FootSpeed*s*dt, snap || f.FootSpeed <= 0)
		l.now = st
	}
	var tp float32
	if any {
		// Not a positive number (0, negative, NaN): no drop at all.
		drop := f.PelvisDrop
		if !(drop > 0) {
			drop = 0
		}
		tp = max(lo, hi-drop*s)
	}
	// Down with the foot that needs it, at the foot's rate; up at its own.
	rate := f.PelvisSpeed
	if tp < f.kept {
		rate = f.FootSpeed
	}
	f.offset = approach(f.kept, tp, rate*s*dt, snap || rate <= 0)
}

// band is 1 while v is within limit, falling to 0 at twice the limit. It
// is 0 for a v that is not a number or is infinite either way (a plane or
// a foot height that is no height: no contact), and a limit that is not a
// positive number is a band of no width.
func band(v, limit float32) float32 {
	if !finite32(v) {
		return 0
	}
	if !(limit > 0) {
		if v <= 0 {
			return 1
		}
		return 0
	}
	return min(max(2-v/limit, 0), 1)
}

// groundNormal is a query's normal made usable: unit, pointing up, and
// straight up when it is not a direction, lies flatter than a foot can
// stand on, or is within rounding of up already.
func groundNormal(n core.Vec3) core.Vec3 {
	up := core.V3(0, 1, 0)
	if !finite3(n) {
		return up
	}
	u, l := unitLen(n)
	if !(l > 0) || !(u.Y >= 0.2) || u.Y > 0.9999999 {
		return up
	}
	return u
}

// turnTowards turns the unit vector a towards the unit vector b by at
// most angle radians, and is b itself when that is enough.
func turnTowards(a, b core.Vec3, angle float32) core.Vec3 {
	if a == b {
		return b
	}
	between := angleBetween(a, b)
	if !(between > angle) {
		return b
	}
	if !(angle > 0) {
		return a
	}
	q := core.QuatIdentity().Slerp(quatArc(a, b, core.Vec3{}), angle/between)
	return q.Rotate(a).Normalize()
}

// angleBetween is the angle between two unit vectors, exact for small
// angles too (where the arc cosine of the dot product is not).
func angleBetween(a, b core.Vec3) float32 {
	return math32.Atan2(a.Cross(b).Length(), a.Dot(b))
}

// approach moves cur towards target by at most step, or takes the target
// at once when snap is set.
func approach(cur, target, step float32, snap bool) float32 {
	if snap {
		return target
	}
	d := target - cur
	if d > step {
		return cur + step
	}
	if d < -step {
		return cur - step
	}
	return target
}

func finite32(v float32) bool { return v-v == 0 }
