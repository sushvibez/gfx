package scene2d

import (
	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/physics/p2"
	"github.com/sushvibez/gfx/render"
)

// JointStyle is how DrawJoints draws (roadmap G2-15).
type JointStyle struct {
	Width     float32     // line width in pixels (zero: 2)
	OK, Error render.RGBA // a joint within Tolerance, and one past it
	Tolerance float32     // length error drawn as OK (world units)
}

// DrawJoints draws a world's joints as a debug view: a line between each
// joint's anchors, in Error's colour when its length error is past the
// tolerance.
func DrawJoints(r *render.Renderer2D, cam Camera, w *p2.World, st JointStyle) {
	width := st.Width
	if width == 0 {
		width = 2
	}
	for _, l := range w.JointLines(nil) {
		a, b := cam.WorldToScreen(l.A), cam.WorldToScreen(l.B)
		c := st.OK
		if math32.Abs(l.Error) > st.Tolerance {
			c = st.Error
		}
		r.StrokePath(render.NewPath().MoveTo(a.X, a.Y).LineTo(b.X, b.Y), width, c)
	}
}
