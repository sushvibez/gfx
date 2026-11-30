package render

import (
	"testing"

	"github.com/sushvibez/gfx/core"
)

// TestFrustumBoxes (roadmap G3-08): the plane test keeps boxes inside or
// straddling the view and drops boxes wholly beside, behind or beyond it.
func TestFrustumBoxes(t *testing.T) {
	vp := core.Mat4Perspective(0.9, 4.0/3, 0.5, 100).Mul(core.Mat4LookAt(core.V3(0, 0, 10), core.V3(0, 0, 0), core.V3(0, 1, 0)))
	planes := frustumPlanes(vp)
	half := core.V3(0.5, 0.5, 0.5)
	// At distance 10 the view is ±4.83 high and ±6.44 wide.
	for _, c := range []struct {
		name    string
		centre  core.Vec3
		outside bool
	}{
		{"ahead", core.V3(0, 0, 0), false},
		{"straddling the right edge", core.V3(6.6, 0, 0), false},
		{"straddling the top edge", core.V3(0, 5.1, 0), false},
		{"beside, right", core.V3(8, 0, 0), true},
		{"above", core.V3(0, 6, 0), true},
		{"behind the eye", core.V3(0, 0, 12), true},
		{"across the near plane", core.V3(0, 0, 9.6), false},
		{"beyond the far plane", core.V3(0, 0, -95), true},
		{"straddling the far plane", core.V3(0, 0, -89.7), false},
	} {
		if got := boxOutside(&planes, c.centre, half); got != c.outside {
			t.Errorf("%s at %v: outside %v, want %v", c.name, c.centre, got, c.outside)
		}
	}
	// A rotated, scaled model: the box around the transformed box.
	m := core.Mat4TRS(core.V3(1, 2, 3), core.QuatAxisAngle(core.V3(0, 1, 0), 0.7853982), core.V3(2, 1, 1))
	c, e := worldBox(core.V3(-0.5, -0.5, -0.5), core.V3(0.5, 0.5, 0.5), m)
	if c != core.V3(1, 2, 3) || e.Y != 0.5 || e.X < 1.06 || e.X > 1.07 || e.Z < 1.06 || e.Z > 1.07 {
		t.Errorf("world box %v ± %v", c, e)
	}
}
