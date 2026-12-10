package render

import (
	"testing"

	"github.com/sushvibez/gfx/core"
)

func TestOutsideLight(t *testing.T) {
	// A light looking straight down on a 20 m square round the origin,
	// from 40 m up, reaching 90 m.
	vp := core.Mat4Ortho(-10, 10, -10, 10, 0.1, 90).Mul(core.Mat4LookAt(core.V3(0, 40, 0), core.V3(0, 0, 0), core.V3(0, 0, -1)))
	lo, hi := core.V3(-1, 0, -1), core.V3(1, 2, 1)
	at := func(x, y, z float32) bool {
		m := core.Mat4Translate(core.V3(x, y, z))
		return outsideLight(&vp, lo, hi, &m)
	}
	for _, c := range []struct {
		name    string
		x, y, z float32
		out     bool
	}{
		{"in the middle", 0, 0, 0, false},
		{"astride the edge", 10, 0, 0, false},
		{"just past the edge", 11.5, 0, 0, true},
		{"far to the side", 0, 0, -300, true},
		{"under the far plane", 0, -60, 0, true},
		{"above the light (it may yet cast)", 0, 60, 0, false},
	} {
		if got := at(c.x, c.y, c.z); got != c.out {
			t.Errorf("%s: outside = %v, want %v", c.name, got, c.out)
		}
	}
	// A big mesh that holds the whole volume is not outside it.
	m := core.Mat4Identity()
	if outsideLight(&vp, core.V3(-500, -1, -500), core.V3(500, 0, 500), &m) {
		t.Error("a ground plane under the whole volume was culled")
	}
}

// A spot's map is a perspective frustum: what stands beside or behind the
// cone, or past its range, casts nothing into it.
func TestOutsideLightSpot(t *testing.T) {
	// A lamp 5 m up looking straight down, a 60 degree frustum, 20 m range.
	vp := core.Mat4Perspective(1.05, 1, 0.2, 20).Mul(core.Mat4LookAt(core.V3(0, 5, 0), core.V3(0, 0, 0), core.V3(1, 0, 0)))
	lo, hi := core.V3(-0.5, 0, -0.5), core.V3(0.5, 1, 0.5)
	for _, c := range []struct {
		name    string
		x, y, z float32
		out     bool
	}{
		{"under the lamp", 0, 0, 0, false},
		{"astride the cone's edge", 2.8, 0, 0, false},
		{"beside the cone", 8, 0, 0, true},
		{"beside it on the other axis", 0, 0, -8, true},
		{"behind the lamp", 0, 9, 0, true},
		{"past its range", 0, -30, 0, true},
		{"between the lamp and its near plane", 0, 4.3, 0, false},
	} {
		m := core.Mat4Translate(core.V3(c.x, c.y, c.z))
		if got := outsideLight(&vp, lo, hi, &m); got != c.out {
			t.Errorf("%s: outside = %v, want %v", c.name, got, c.out)
		}
	}
	// The floor the cone lands on spans every side and is kept.
	m := core.Mat4Identity()
	if outsideLight(&vp, core.V3(-50, -0.1, -50), core.V3(50, 0, 50), &m) {
		t.Error("the floor under the lamp was culled")
	}
}

func TestTint(t *testing.T) {
	if c := Tint(1, 0, 0.25); c != [4]uint8{255, 0, 128, 255} {
		t.Errorf("Tint(1, 0, 0.25) = %v, want the square roots and a set alpha", c)
	}
	if c := Tint(2, -1, 0); c != [4]uint8{255, 0, 0, 255} {
		t.Errorf("Tint clamps: %v", c)
	}
	// The zero vertex is untinted: the shader reads alpha 0 as white.
	if (Vertex3D{}).Color != [4]uint8{} {
		t.Error("zero vertex has a colour")
	}
}
