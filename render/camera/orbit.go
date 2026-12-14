package camera

import (
	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// Orbit circles a target: the eye sits at
// Target + Distance·(cos p·sin y, sin p, cos p·cos y) and looks at the
// target with +Y up, so yaw 0, pitch 0 looks along −Z from +Z, positive
// yaw carries the eye toward +X and positive pitch raises it. (The
// convention of ui/navcube and of the orbit cameras this replaces.)
//
// The pose fields are plain state: set them directly, or through Rotate,
// Pan and Dolly (immediate), or feed Update an OrbitInput each step,
// which also runs the inertia and any transition in flight.
type Orbit struct {
	Target   core.Vec3
	Distance float32
	Yaw      float32
	Pitch    float32

	// FovY, Near and Far shape the projection. In orthographic the view
	// is as tall as the perspective view is at the target, so switching
	// Ortho keeps the target's apparent size; its depth range runs from
	// −Far to Far so nothing near the eye is clipped.
	FovY, Near, Far float32
	Ortho           bool

	// MinPitch and MaxPitch bound Pitch, MinDistance and MaxDistance
	// bound Distance. Pitch may reach ±π/2 (a true top view).
	MinPitch, MaxPitch       float32
	MinDistance, MaxDistance float32

	// Damping, when positive, gives rotation inertia: after the input
	// stops the camera keeps turning and its speed drains at this rate
	// (per second; 6 is a gentle glide, 20 a short one). Zero stops dead.
	Damping float32
	// Ease shapes transitions (nil: core.EaseInOutCubic).
	Ease core.Easing

	yawVel, pitchVel float32

	moving   bool
	from, to OrbitPose
	t, dur   float32
}

// OrbitPose is the part of an Orbit that a transition moves.
type OrbitPose struct {
	Target   core.Vec3
	Distance float32
	Yaw      float32
	Pitch    float32
}

// OrbitInput is one step's input to Orbit.Update. The zero value is no
// input.
type OrbitInput struct {
	// Rotate is added to yaw (X) and pitch (Y), in radians: pixels
	// dragged times a speed, or a stick axis times a rate times dt.
	Rotate core.Vec2
	// Pan slides the target across the screen so that what was under
	// the pointer stays under it: the pointer's travel as a fraction of
	// the view's height, x to the right and y down.
	Pan core.Vec2
	// Dolly is the natural logarithm of the factor the distance is
	// multiplied by: 0 keeps it, negative moves in. (A wheel notch that
	// zooms by 10 % is ±log 1.1.)
	Dolly float32
	// Held says the pointer is down on the view: inertia waits.
	Held bool
}

// NewOrbit is an orbit at distance from target, 45° round and 35° up,
// with a 60° field of view, pitch within ±89° and no inertia.
func NewOrbit(target core.Vec3, distance float32) Orbit {
	return Orbit{
		Target: target, Distance: distance, Yaw: math32.Pi / 4, Pitch: 35 * math32.Pi / 180,
		FovY: math32.Pi / 3, Near: 0.05, Far: 1000,
		MinPitch: -89 * math32.Pi / 180, MaxPitch: 89 * math32.Pi / 180,
		MinDistance: 0.05, MaxDistance: 1e5,
	}
}

// Rotate adds to yaw and pitch (radians), pitch within its limits.
func (o *Orbit) Rotate(dyaw, dpitch float32) {
	o.Yaw += dyaw
	o.Pitch += dpitch
	o.Pitch = min(max(o.Pitch, o.MinPitch), o.MaxPitch)
}

// Dolly multiplies the distance by factor, within its limits.
func (o *Orbit) Dolly(factor float32) {
	o.Distance *= factor
	o.Distance = min(max(o.Distance, o.MinDistance), o.MaxDistance)
}

// DollyAbout is Dolly that keeps world point p where it is on screen
// (the point under the pointer, say): the target moves toward p as the
// distance shrinks.
func (o *Orbit) DollyAbout(p core.Vec3, factor float32) {
	d := o.Distance
	o.Dolly(factor)
	if d > 0 {
		o.Target = p.Add(o.Target.Sub(p).Scale(o.Distance / d))
	}
}

// Pan slides the target by (dx, dy) of the view's height across the
// screen (x right, y down), so the scene follows the pointer.
func (o *Orbit) Pan(dx, dy float32) {
	right, up, _ := o.basis()
	s := 2 * o.Distance * math32.Tan(o.FovY/2)
	o.Target = o.Target.Sub(right.Scale(dx * s)).Add(up.Scale(dy * s))
}

// Pose is the orbit's current pose.
func (o *Orbit) Pose() OrbitPose {
	return OrbitPose{Target: o.Target, Distance: o.Distance, Yaw: o.Yaw, Pitch: o.Pitch}
}

// SetPose jumps to a pose, ending any transition and inertia.
func (o *Orbit) SetPose(p OrbitPose) {
	o.Target, o.Distance, o.Yaw, o.Pitch = p.Target, p.Distance, p.Yaw, p.Pitch
	o.Stop()
}

// Stop ends any transition where it is, and the inertia.
func (o *Orbit) Stop() {
	o.moving, o.yawVel, o.pitchVel = false, 0, 0
}

// TransitionTo eases to a pose over seconds, yaw the short way round;
// Update advances it and lands on the pose exactly. Rotate, pan or dolly
// input to Update takes the camera back and ends it. Zero seconds or
// less is SetPose.
func (o *Orbit) TransitionTo(p OrbitPose, seconds float32) {
	if seconds <= 0 {
		o.SetPose(p)
		return
	}
	o.Stop()
	o.from, o.to = o.Pose(), p
	o.t, o.dur, o.moving = 0, seconds, true
}

// Transitioning reports a transition in flight.
func (o *Orbit) Transitioning() bool { return o.moving }

// View is a standard view direction.
type View int

const (
	ViewFront  View = iota // from +Z, looking along −Z
	ViewBack               // from −Z
	ViewRight              // from +X
	ViewLeft               // from −X
	ViewTop                // from +Y, −Z up the screen
	ViewBottom             // from −Y
	ViewIso                // from the (+X, +Y, +Z) corner
)

// Angles is the yaw and pitch of a standard view.
func (v View) Angles() (yaw, pitch float32) {
	switch v {
	case ViewBack:
		return math32.Pi, 0
	case ViewRight:
		return math32.Pi / 2, 0
	case ViewLeft:
		return -math32.Pi / 2, 0
	case ViewTop:
		return 0, math32.Pi / 2
	case ViewBottom:
		return 0, -math32.Pi / 2
	case ViewIso:
		return math32.Pi / 4, 0.61547971 // atan(1/√2)
	}
	return 0, 0
}

// SetView turns to a standard view over seconds, keeping target and
// distance. The pitch is kept within the orbit's limits.
func (o *Orbit) SetView(v View, seconds float32) {
	p := o.Pose()
	p.Yaw, p.Pitch = v.Angles()
	p.Pitch = clamp(p.Pitch, o.MinPitch, o.MaxPitch)
	o.TransitionTo(p, seconds)
}

// Update advances the orbit by dt seconds with one step's input.
func (o *Orbit) Update(dt float32, in OrbitInput) {
	active := in.Rotate != (core.Vec2{}) || in.Pan != (core.Vec2{}) || in.Dolly != 0
	if o.moving && active {
		o.moving = false
	}
	if o.moving {
		o.t += dt / o.dur
		if o.t >= 1 {
			o.moving = false
			o.Target, o.Distance, o.Yaw, o.Pitch = o.to.Target, o.to.Distance, o.to.Yaw, o.to.Pitch
		} else {
			ease := o.Ease
			if ease == nil {
				ease = core.EaseInOutCubic
			}
			e := ease(o.t)
			o.Target = o.from.Target.Lerp(o.to.Target, e)
			o.Distance = o.from.Distance + (o.to.Distance-o.from.Distance)*e
			o.Yaw = o.from.Yaw + wrapPi(o.to.Yaw-o.from.Yaw)*e
			o.Pitch = o.from.Pitch + (o.to.Pitch-o.from.Pitch)*e
		}
		return
	}
	switch {
	case in.Rotate != (core.Vec2{}):
		o.Rotate(in.Rotate.X, in.Rotate.Y)
		if o.Damping > 0 && dt > 0 {
			o.yawVel, o.pitchVel = in.Rotate.X/dt, in.Rotate.Y/dt
		}
	case in.Held || o.Damping <= 0:
		o.yawVel, o.pitchVel = 0, 0
	case o.yawVel != 0 || o.pitchVel != 0:
		// Coast: the exact integral of a speed draining at Damping, so
		// the glide is the same at any step.
		k := decay(o.Damping, dt)
		travel := (1 - k) / o.Damping
		o.Rotate(o.yawVel*travel, o.pitchVel*travel)
		o.yawVel *= k
		o.pitchVel *= k
		if math32.Abs(o.yawVel)+math32.Abs(o.pitchVel) < 1e-4 {
			o.yawVel, o.pitchVel = 0, 0
		}
	}
	if in.Pan != (core.Vec2{}) {
		o.Pan(in.Pan.X, in.Pan.Y)
	}
	if in.Dolly != 0 {
		o.Dolly(math32.Exp(in.Dolly))
	}
}

// fitTans is the tangent of the half angle left for the subject across
// the view's width and height when margin of each is kept free.
func (o *Orbit) fitTans(aspect, margin float32) (tx, ty float32) {
	ty = math32.Tan(o.FovY/2) * (1 - margin)
	return ty * aspect, ty
}

// FitSphere is the pose, at the current yaw and pitch, that frames a
// sphere: centred, and inside the view with margin of the view's half
// width and half height left free on every side (0.1 leaves a tenth).
// It holds for the perspective and the orthographic projection alike;
// apply it with SetPose or TransitionTo. The distance is not bounded by
// MinDistance and MaxDistance.
func (o *Orbit) FitSphere(center core.Vec3, radius, aspect, margin float32) OrbitPose {
	tx, ty := o.fitTans(aspect, margin)
	t := min(tx, ty)
	p := OrbitPose{Target: center, Distance: o.Distance, Yaw: o.Yaw, Pitch: o.Pitch}
	if radius <= 0 || t <= 0 {
		return p
	}
	if o.Ortho {
		p.Distance = radius / t
	} else {
		// The sphere touches the cone of half angle atan(t).
		p.Distance = radius * math32.Sqrt(1+t*t) / t
	}
	return p
}

// FitBox is FitSphere for an axis-aligned box, tight to its corners as
// seen from the current yaw and pitch: the box's centre becomes the
// target and every corner lies inside the view less the margin.
func (o *Orbit) FitBox(lo, hi core.Vec3, aspect, margin float32) OrbitPose {
	tx, ty := o.fitTans(aspect, margin)
	center := lo.Add(hi).Scale(0.5)
	p := OrbitPose{Target: center, Distance: o.Distance, Yaw: o.Yaw, Pitch: o.Pitch}
	if tx <= 0 || ty <= 0 {
		return p
	}
	right, up, fwd := o.basis()
	half := hi.Sub(lo).Scale(0.5)
	var dist float32
	for i := range 8 {
		c := half
		if i&1 != 0 {
			c.X = -c.X
		}
		if i&2 != 0 {
			c.Y = -c.Y
		}
		if i&4 != 0 {
			c.Z = -c.Z
		}
		x, y := math32.Abs(c.Dot(right)), math32.Abs(c.Dot(up))
		need := max(x/tx, y/ty)
		if !o.Ortho {
			// A corner nearer the eye than the target needs more room,
			// and must stay beyond the near plane.
			need = max(need, o.Near) - c.Dot(fwd)
		}
		dist = max(dist, need)
	}
	if dist > 0 {
		p.Distance = dist
	}
	return p
}

// basis is the view's right, up and forward, from the angles alone (so it
// holds at the poles, where a look-at has no up).
func (o *Orbit) basis() (right, up, fwd core.Vec3) {
	sy, cy := math32.Sincos(o.Yaw)
	sp, cp := math32.Sincos(o.Pitch)
	return core.V3(cy, 0, -sy), core.V3(-sp*sy, cp, -sp*cy), core.V3(-cp*sy, -sp, -cp*cy)
}

// Eye is the camera's position.
func (o *Orbit) Eye() core.Vec3 {
	cp := math32.Cos(o.Pitch)
	return o.Target.Add(core.V3(
		o.Distance*cp*math32.Sin(o.Yaw),
		o.Distance*math32.Sin(o.Pitch),
		o.Distance*cp*math32.Cos(o.Yaw),
	))
}

// View is the view matrix: core.Mat4LookAt(Eye, Target, +Y), bit for
// bit, away from the poles; within a hair of them, where that has no
// up, the matrix comes from the angles.
func (o *Orbit) View() core.Mat4 {
	eye := o.Eye()
	if math32.Abs(math32.Cos(o.Pitch)) > 1e-4 {
		return core.Mat4LookAt(eye, o.Target, core.V3(0, 1, 0))
	}
	s, u, f := o.basis()
	return core.Mat4{
		s.X, u.X, -f.X, 0,
		s.Y, u.Y, -f.Y, 0,
		s.Z, u.Z, -f.Z, 0,
		-s.Dot(eye), -u.Dot(eye), f.Dot(eye), 1,
	}
}

// Proj is the projection for an aspect ratio.
func (o *Orbit) Proj(aspect float32) core.Mat4 {
	if o.Ortho {
		hh := o.Distance * math32.Tan(o.FovY/2)
		return core.Mat4Ortho(-hh*aspect, hh*aspect, -hh, hh, -o.Far, o.Far)
	}
	return core.Mat4Perspective(o.FovY, aspect, o.Near, o.Far)
}

// ViewProj is Proj(aspect)·View().
func (o *Orbit) ViewProj(aspect float32) core.Mat4 { return o.Proj(aspect).Mul(o.View()) }

// Camera is the orbit as a Camera value (for Ray, Project, Shake, Blend).
// Its matrices equal View and Proj to rounding; a caller that needs the
// look-at's exact bits uses those.
func (o *Orbit) Camera() Camera {
	sy, cy := math32.Sincos(o.Yaw / 2)
	sp, cp := math32.Sincos(-o.Pitch / 2)
	c := Camera{
		Pos:  o.Eye(),
		Rot:  core.Quat{X: cy * sp, Y: sy * cp, Z: -sy * sp, W: cy * cp},
		FovY: o.FovY, Near: o.Near, Far: o.Far,
	}
	if o.Ortho {
		c.Ortho, c.OrthoHeight, c.Near = true, 2*o.Distance*math32.Tan(o.FovY/2), -o.Far
	}
	return c
}
