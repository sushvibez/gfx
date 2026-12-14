package camera

import (
	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// Follow is a chase camera: it wants to sit at Offset in its target's
// space, gets there on a critically damped spring, and looks at a point
// on the target. Feed Update the target's pose each step; the first
// Update (and the one after Reset) places it without easing.
//
// The spring is integrated exactly for a target that moves in a straight
// line within the step, so the path is the same at 30, 60 or 240 steps a
// second up to the target's own curvature. It has no overshoot. At a
// steady speed the camera trails its place by speed × SmoothTime, which
// is the feel of a chase camera: it falls back as the target pulls away.
type Follow struct {
	// Offset is where the camera sits, in the target's space (−Z is the
	// target's forward, so behind and above is (0, 2, 6)). LookOffset is
	// the point it looks at, in the same space.
	Offset, LookOffset core.Vec3
	// YawOnly takes only the target's heading for that space, not its
	// pitch and roll: the camera stays level behind an aircraft that
	// banks, a car on a slope.
	YawOnly bool

	// SmoothTime is the spring's time constant in seconds: after a
	// change the camera has closed about 60 % of the gap in SmoothTime
	// and 90 % in twice that. Zero or less is rigid.
	SmoothTime float32
	// LookSmoothTime is the same for the point looked at (zero: locked
	// on). LookAhead moves that point along the target's velocity by
	// this many seconds, so the camera leads into where the target is
	// going.
	LookSmoothTime, LookAhead float32

	// Obstacle, when set, is the game's ray test along the segment from
	// the looked-at point on the target to the camera: hit, and the
	// fraction of the segment at which the first thing is struck. The
	// camera is pulled in to Padding short of the hit (never nearer
	// than MinDistance), at once, and let back out over ReleaseTime
	// seconds (zero: at once). The spring's own state is not touched,
	// so nothing drifts.
	Obstacle    func(from, to core.Vec3) (frac float32, hit bool)
	Padding     float32
	MinDistance float32
	ReleaseTime float32

	FovY, Near, Far float32

	started            bool
	heading            float32
	pos, vel, goal     core.Vec3
	look, lookVel, lgo core.Vec3
	reach              float32
	eye                core.Vec3
}

// NewFollow is a chase camera at offset in the target's space, looking
// at the target, with a 0.25 s spring and a 60° field of view.
func NewFollow(offset core.Vec3) Follow {
	return Follow{Offset: offset, SmoothTime: 0.25, FovY: math32.Pi / 3, Near: 0.1, Far: 1000}
}

// Reset makes the next Update place the camera without easing (a
// teleport, a respawn, a cut to this camera).
func (f *Follow) Reset() { f.started = false }

// frame is the rotation Offset and LookOffset are measured in.
func (f *Follow) frame(t Target) core.Quat {
	q := t.rot()
	if !f.YawOnly {
		return q
	}
	fwd := q.Rotate(core.V3(0, 0, -1))
	if fwd.X*fwd.X+fwd.Z*fwd.Z > 1e-8 { // pointing straight up or down keeps the last heading
		f.heading = math32.Atan2(fwd.X, -fwd.Z)
	}
	return YawPitch(f.heading, 0)
}

// Update advances the camera by dt seconds toward its place by target t.
func (f *Follow) Update(dt float32, t Target) {
	q := f.frame(t)
	goal := t.Pos.Add(q.Rotate(f.Offset))
	pivot := t.Pos.Add(q.Rotate(f.LookOffset))
	lgo := pivot.Add(t.Vel.Scale(f.LookAhead))
	if !f.started {
		f.started = true
		f.pos, f.vel, f.goal = goal, core.Vec3{}, goal
		f.look, f.lookVel, f.lgo = lgo, core.Vec3{}, lgo
		f.reach = 1
	} else if dt > 0 {
		f.pos, f.vel = spring(f.pos, f.vel, f.goal, goal, f.SmoothTime, dt)
		f.look, f.lookVel = spring(f.look, f.lookVel, f.lgo, lgo, f.LookSmoothTime, dt)
		f.goal, f.lgo = goal, lgo
	}

	f.eye = f.pos
	if f.Obstacle == nil {
		f.reach = 1
		return
	}
	arm := f.pos.Sub(pivot)
	length := arm.Length()
	if length <= 0 {
		return
	}
	allowed := float32(1)
	if frac, hit := f.Obstacle(pivot, f.pos); hit {
		allowed = clamp(max(frac*length-f.Padding, f.MinDistance)/length, 0, 1)
	}
	if allowed <= f.reach || f.ReleaseTime <= 0 {
		f.reach = allowed
	} else {
		f.reach = allowed + (f.reach-allowed)*decay(1/f.ReleaseTime, dt)
	}
	f.eye = pivot.Add(arm.Scale(f.reach))
}

// Eye is the camera's position after the last Update.
func (f *Follow) Eye() core.Vec3 { return f.eye }

// Camera is the chase camera's view after the last Update.
func (f *Follow) Camera() Camera {
	return Camera{Pos: f.eye, Rot: LookAt(f.eye, f.look, core.V3(0, 1, 0)), FovY: f.FovY, Near: f.Near, Far: f.Far}
}

// spring advances a critically damped spring of time constant smooth by
// dt, toward a goal that went from g0 to g1 in a straight line over the
// step: the exact solution of x” + 2ωx' + ω²x = ω²g(t), ω = 2/smooth,
// arranged so that a goal that jumps within a short step costs no
// precision.
func spring(pos, vel, g0, g1 core.Vec3, smooth, dt float32) (core.Vec3, core.Vec3) {
	delta := g1.Sub(g0)
	if smooth <= 0 {
		return g1, delta.Scale(1 / dt)
	}
	w := 2 / smooth
	a := w * dt
	e := math32.Exp(-a)
	em := math32.Expm1(-a) // e − 1, exact for a small step
	d := pos.Sub(g0)
	p := g1.Add(d.Scale(e * (1 + a))).Add(vel.Scale(dt * e)).Add(delta.Scale(2*em/a + e))
	v := vel.Scale(e * (1 - a)).Sub(d.Scale(w * a * e)).Add(delta.Scale((-em - a*e) / dt))
	return p, v
}
