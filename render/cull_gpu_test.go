//go:build !js

package render

import (
	"bytes"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// cullScene renders a floor, a cube ahead, a cube straddling the right
// edge, a pillar off to the left (outside the view, its shadow falling
// into it), a cube behind the eye drawn through the legacy path, and two
// instanced draws (all instances outside; one inside), with culling on or
// off and the pillar present or not.
func cullScene(t *testing.T, cull, pillar bool) ([]byte, CullStats, int) {
	t.Helper()
	const w, h = 160, 120
	dev, q := headlessDevice(t)
	r3, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer r3.Release()
	r3.Cull = cull
	r3.SetShadowArea(core.V3(0, 0, 0), 16)
	target := dev.CreateRenderTexture(w, h, gpu.FormatRGBA8Unorm)
	view := target.CreateView()
	depth := dev.CreateTexture2D(w, h, gpu.FormatDepth32Float, gpu.TextureRenderAttachment|gpu.TextureBinding)
	dview := depth.CreateView()
	defer func() { dview.Release(); depth.Release(); view.Release(); target.Release() }()
	eye := core.V3(0, 4, 10)
	vp := core.Mat4Perspective(0.9, float32(w)/float32(h), 0.5, 100).Mul(core.Mat4LookAt(eye, core.V3(0, 0, 0), core.V3(0, 1, 0)))
	r3.Begin(vp, core.V3(1, -0.6, 0), eye) // light travelling right and down
	cube := r3.CubeMesh()
	box := func(p, s core.Vec3) core.Mat4 { return core.Mat4TRS(p, core.QuatIdentity(), s) }
	grey := &Material{Color: RGBA{R: 0.7, G: 0.7, B: 0.7, A: 1}}
	red := &Material{Color: RGBA{R: 0.9, G: 0.1, B: 0.1, A: 1}}
	r3.DrawMaterial(cube, box(core.V3(0, -0.05, 0), core.V3(30, 0.1, 30)), grey) // floor
	r3.DrawMaterial(cube, box(core.V3(0, 0.5, 0), core.V3(1, 1, 1)), red)        // ahead
	r3.DrawMaterial(cube, box(core.V3(7.3, 0.5, 0), core.V3(1, 1, 1)), red)      // straddling the right edge
	if pillar {
		r3.DrawMaterial(cube, box(core.V3(-11, 4, 0), core.V3(1, 8, 1)), red) // outside, left
	}
	r3.Draw(cube, box(core.V3(0, 1, 14), core.V3(1, 1, 1)), RGBA{R: 1, A: 1}) // behind the eye
	r3.DrawInstanced(cube, []core.Mat4{box(core.V3(-20, 0.5, 0), core.V3(1, 1, 1)), box(core.V3(20, 0.5, 0), core.V3(1, 1, 1))}, red)
	r3.DrawInstanced(cube, []core.Mat4{box(core.V3(-20, 0.5, 0), core.V3(1, 1, 1)), box(core.V3(-2, 0.5, 2), core.V3(1, 1, 1))}, red)
	stats, draws := r3.CullStats(), r3.Draws()
	enc := dev.CreateCommandEncoder()
	if err := r3.Render(enc, view, dview, gpu.Color{R: 0.2, G: 0.3, B: 0.5, A: 1}); err != nil {
		t.Fatal(err)
	}
	q.Submit(enc.Finish())
	pix, err := dev.ReadTexture(q, target, w, h)
	if err != nil {
		t.Fatal(err)
	}
	return pix, stats, draws
}

// TestCullOffscreen (roadmap G3-08): culling leaves out the pillar, the
// cube behind the eye and the instanced draw wholly outside, keeps the
// straddling cube and the draw with one instance inside, and the picture
// is identical to the unculled one — the off-screen pillar's shadow,
// which falls into the view, included.
func TestCullOffscreen(t *testing.T) {
	off, offStats, offDraws := cullScene(t, false, true)
	on, onStats, onDraws := cullScene(t, true, true)
	if offStats != (CullStats{}) {
		t.Errorf("culling off tested %+v", offStats)
	}
	if onStats != (CullStats{Tested: 7, Culled: 3}) || onDraws != offDraws {
		t.Errorf("culling on: %+v of %d queued draws (off: %d), want 3 of 7 tested culled", onStats, onDraws, offDraws)
	}
	if !bytes.Equal(on, off) {
		n := 0
		for i := range on {
			if on[i] != off[i] {
				n++
			}
		}
		t.Errorf("culled picture differs from the unculled one in %d bytes", n)
	}
	// The straddling cube is drawn: red at the right edge.
	const w = 160
	if px := on[(70*w+157)*4:]; px[0] < 2*px[2] {
		t.Errorf("right edge (157, 70) is %v, want the straddling red cube", px[:3])
	}
	// The pillar's shadow is in the picture: without the pillar it changes.
	noPillar, _, _ := cullScene(t, true, false)
	if bytes.Equal(noPillar, on) {
		t.Error("the off-screen pillar casts no visible shadow: the test proves nothing about shadows")
	}
}
