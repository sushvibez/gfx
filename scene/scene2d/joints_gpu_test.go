//go:build !js

package scene2d

import (
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/physics/p2"
	"github.com/sushvibez/gfx/render"
)

// TestDrawJointsProbe (roadmap G2-15): the debug view draws a joint as a
// line between its anchors, green within tolerance and red once it is
// stretched past it, and nothing once an endpoint is removed.
func TestDrawJointsProbe(t *testing.T) {
	const W, H = 100, 100
	w := p2.NewWorld()
	ceiling := w.Add(p2.Box(1, 0.5), core.V2(0, 4), 1)
	ball := w.AddDynamic(p2.Circle(0.2), core.V2(0, -2), 1, 1, p2.Material{})
	w.AddDistanceJoint(ceiling, ball, core.Vec2{}, core.Vec2{}, 0) // vertical, x = 0
	cam := Camera{PixelsPerUnit: 10, Width: W, Height: H}
	st := JointStyle{Width: 3, OK: render.RGBA{G: 1, A: 1}, Error: render.RGBA{R: 1, A: 1}, Tolerance: 0.01}
	at := func(pix []byte, x, y int) [3]byte {
		i := (y*W + x) * 4
		return [3]byte{pix[i], pix[i+1], pix[i+2]}
	}
	draw := func() []byte {
		return drawQueue(t, W, H, func(r *render.Renderer2D) { DrawJoints(r, cam, w, st) })
	}
	// World (0, 1) is the middle of the joint: screen (50, 40).
	if c := at(draw(), 50, 40); c[1] < 200 || c[0] > 50 {
		t.Errorf("joint within tolerance drew %v, want green", c)
	}
	if c := at(draw(), 70, 40); c != [3]byte{} {
		t.Errorf("off the joint: %v, want background", c)
	}
	w.SetPos(ball, core.V2(0, -3)) // stretched 1 m
	if c := at(draw(), 50, 40); c[0] < 200 || c[1] > 50 {
		t.Errorf("stretched joint drew %v, want red", c)
	}
	w.Remove(ball)
	if c := at(draw(), 50, 40); c != [3]byte{} {
		t.Errorf("released joint still drawn: %v", c)
	}
}
