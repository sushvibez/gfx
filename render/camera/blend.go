package camera

import "github.com/sushvibez/gfx/core"

// Lerp is the camera a fraction t of the way from a to b: position
// straight between them, orientation along the shortest arc (slerp),
// field of view, orthographic height, near and far in proportion. At
// t ≤ 0 it is a and at t ≥ 1 it is b, exactly.
//
// Between a perspective and an orthographic camera there is no halfway
// projection: the pose blends and the projection cuts from a's to b's
// at the midpoint. (Orbit's own Ortho switch keeps the target's size
// and needs no blend.)
func Lerp(a, b Camera, t float32) Camera {
	if t <= 0 {
		return a
	}
	if t >= 1 {
		return b
	}
	c := a
	if a.Ortho != b.Ortho {
		if t >= 0.5 {
			c = b
		}
	} else {
		c.FovY = a.FovY + (b.FovY-a.FovY)*t
		c.OrthoHeight = a.OrthoHeight + (b.OrthoHeight-a.OrthoHeight)*t
		c.Near = a.Near + (b.Near-a.Near)*t
		c.Far = a.Far + (b.Far-a.Far)*t
	}
	c.Pos = a.Pos.Lerp(b.Pos, t)
	c.Rot = a.rot().Slerp(b.rot(), t).Normalize()
	return c
}

// Blend times a transition between two cameras, both of which may keep
// moving while it runs:
//
//	bl := camera.Blend{Duration: 0.6}      // on the switch from chase to cockpit
//	bl.Update(dt)                          // every step
//	cam := bl.Mix(chase.Camera(), cockpit) // the camera to draw with
type Blend struct {
	// Duration is the transition's length in seconds; zero or less is a
	// cut.
	Duration float32
	// Ease shapes it (nil: core.EaseInOutCubic).
	Ease core.Easing

	elapsed float32
}

// Restart begins the transition again from the first camera.
func (b *Blend) Restart() { b.elapsed = 0 }

// Update advances the transition by dt seconds.
func (b *Blend) Update(dt float32) {
	if b.elapsed < b.Duration {
		b.elapsed = min(b.elapsed+dt, b.Duration)
	}
}

// Done reports that the transition has arrived.
func (b *Blend) Done() bool { return b.elapsed >= b.Duration }

// Weight is the eased fraction of the way to the second camera: 0 at the
// start, exactly 1 once Done.
func (b *Blend) Weight() float32 {
	if b.Done() {
		return 1
	}
	if b.elapsed <= 0 {
		return 0
	}
	if b.Ease != nil {
		return b.Ease(b.elapsed / b.Duration)
	}
	return core.EaseInOutCubic(b.elapsed / b.Duration)
}

// Mix is the blended camera: from at the start, to once Done.
func (b *Blend) Mix(from, to Camera) Camera { return Lerp(from, to, b.Weight()) }
