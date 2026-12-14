// Package orbit is a drag-to-orbit, wheel-to-zoom camera for the 3D
// examples: the mouse bindings and fixed lens they share, over
// render/camera's Orbit model (which is what an application uses).
package orbit

import (
	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render/camera"
	"github.com/sushvibez/gfx/render/camera/appinput"
)

// Camera orbits a target point.
type Camera struct {
	Target   core.Vec3
	Distance float32
	Yaw      float32 // radians around +Y
	Pitch    float32 // radians above the horizon

	mouse appinput.Mouse
}

// model is the camera as render/camera's orbit, with the examples' lens
// and limits.
func (c *Camera) model() camera.Orbit {
	return camera.Orbit{
		Target: c.Target, Distance: c.Distance, Yaw: c.Yaw, Pitch: c.Pitch,
		FovY: math32.Pi / 3, Near: 0.05, Far: 500,
		MinPitch: -1.5, MaxPitch: 1.5, MinDistance: 0.3, MaxDistance: 200,
	}
}

// Handle consumes a frame's mouse events: primary drag orbits, wheel zooms.
func (c *Camera) Handle(events []app.MouseEvent) {
	c.mouse.Buttons = 1
	o := c.model()
	for _, e := range events {
		if e.Kind == app.MouseCancel && e.Button != 1 {
			continue // another button's cancel leaves the drag alone
		}
		m := c.mouse.Event(e)
		if e.Kind == app.MouseMove && m.Button != 0 {
			o.Rotate(m.DX*0.008, m.DY*0.008)
		}
		if e.Kind == app.MouseScroll {
			o.Dolly(1 + m.ScrollY*0.002)
		}
	}
	c.Target, c.Distance, c.Yaw, c.Pitch = o.Target, o.Distance, o.Yaw, o.Pitch
}

// Eye returns the camera position.
func (c *Camera) Eye() core.Vec3 {
	o := c.model()
	return o.Eye()
}

// ViewProj returns the combined matrix and the eye position for a target
// of the given pixel size.
func (c *Camera) ViewProj(w, h int) (core.Mat4, core.Vec3) {
	o := c.model()
	return o.ViewProj(float32(w) / float32(h)), o.Eye()
}
