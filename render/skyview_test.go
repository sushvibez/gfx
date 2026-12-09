//go:build !js

package render

import (
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// skyViewScene draws a grey floor lit by SkyLight alone, with a wall 12 m
// high standing along it just left of the eye when wall is set, and
// returns the pixels.
func skyViewScene(t *testing.T, wall bool, tune func(*FrameSettings)) []byte {
	t.Helper()
	const w, h = 256, 160
	dev, q := headlessDevice(t)
	r3, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer r3.Release()
	fs := DefaultFrameSettings()
	fs.Tonemap = 0
	fs.Sun = RGBA{R: 0.001, G: 0.001, B: 0.001, A: 1}
	fs.Ambient = RGBA{R: 0.02, G: 0.02, B: 0.02, A: 1}
	fs.SkyLight = RGBA{R: 0.5, G: 0.5, B: 0.5, A: 1}
	if tune != nil {
		tune(&fs)
	}
	r3.SetFrameSettings(fs)
	target := dev.CreateRenderTexture(w, h, gpu.FormatRGBA8Unorm)
	view := target.CreateView()
	depth := dev.CreateDepthTexture(w, h)
	dview := depth.CreateView()
	defer func() { dview.Release(); depth.Release(); view.Release(); target.Release() }()
	eye := core.V3(0, 1.2, 10)
	vp := core.Mat4Perspective(0.8, float32(w)/float32(h), 0.1, 500).Mul(core.Mat4LookAt(eye, core.V3(0, 0, -20), core.V3(0, 1, 0)))
	r3.Begin(vp, core.V3(0, -1, 0), eye)
	grey := &Material{Color: RGBA{R: 0.5, G: 0.5, B: 0.5, A: 1}, Roughness: 1}
	r3.DrawMaterial(r3.CubeMesh(), core.Mat4Translate(core.V3(0, -0.5, 0)).Mul(core.Mat4Scale(core.V3(400, 1, 400))), grey)
	if wall {
		r3.DrawMaterial(r3.CubeMesh(), core.Mat4Translate(core.V3(-2, 6, -20)).Mul(core.Mat4Scale(core.V3(1, 12, 60))), grey)
	}
	enc := dev.CreateCommandEncoder()
	if err := r3.Render(enc, view, dview, gpu.Color{A: 1}); err != nil {
		t.Fatal(err)
	}
	q.Submit(enc.Finish())
	pix, err := dev.ReadTexture(q, target, w, h)
	if err != nil {
		t.Fatal(err)
	}
	return pix
}

// SkyView dims the skylight on a floor beside a tall wall (it sees half
// the sky) and leaves an open floor alone; off, it changes nothing.
func TestSkyView(t *testing.T) {
	const w = 256
	// The floor at the wall's foot (left of centre, near the eye) and the
	// floor well right of it.
	foot := func(pix []byte) float64 { return meanLum(pix, w, 96, 135, 116, 155) }
	right := func(pix []byte) float64 { return meanLum(pix, w, 200, 135, 250, 155) }
	off := skyViewScene(t, true, nil)
	zero := skyViewScene(t, true, func(fs *FrameSettings) { fs.SkyViewReach = 30 })
	on := skyViewScene(t, true, func(fs *FrameSettings) { fs.SkyView = 1 })
	open0 := skyViewScene(t, false, nil)
	open1 := skyViewScene(t, false, func(fs *FrameSettings) { fs.SkyView = 1 })
	t.Logf("wall foot: off %.1f, on %.1f; right of it: off %.1f, on %.1f; open floor: off %.1f, on %.1f",
		foot(off), foot(on), right(off), right(on), foot(open0), foot(open1))
	if d := foot(zero) - foot(off); d > 0.5 || d < -0.5 {
		t.Errorf("SkyView 0 should change nothing: %.1f vs %.1f", foot(off), foot(zero))
	}
	if foot(on) > foot(off)-8 {
		t.Errorf("SkyView should dim the floor at the wall's foot: %.1f to %.1f", foot(off), foot(on))
	}
	if foot(off)-foot(on) <= right(off)-right(on) {
		t.Errorf("the wall's foot should lose more than the floor further off: %.1f vs %.1f",
			foot(off)-foot(on), right(off)-right(on))
	}
	if d := foot(open1) - foot(open0); d > 2 || d < -2 {
		t.Errorf("SkyView should leave an open floor alone: %.1f to %.1f", foot(open0), foot(open1))
	}
}

// SkyLightSide sets the share of SkyLight a wall takes and leaves the
// floor alone; 0 is the even half (the same as 0.5).
func TestSkyLightSide(t *testing.T) {
	const w = 256
	// The wall's face (it stands left of the eye, its face toward it) and
	// the open floor right of it.
	face := func(pix []byte) float64 { return meanLum(pix, w, 40, 40, 80, 80) }
	floor := func(pix []byte) float64 { return meanLum(pix, w, 200, 135, 250, 155) }
	def := skyViewScene(t, true, nil)
	half := skyViewScene(t, true, func(fs *FrameSettings) { fs.SkyLightSide = 0.5 })
	low := skyViewScene(t, true, func(fs *FrameSettings) { fs.SkyLightSide = 0.15 })
	t.Logf("wall face: default %.1f, 0.5 %.1f, 0.15 %.1f; floor %.1f / %.1f", face(def), face(half), face(low), floor(def), floor(low))
	if d := face(half) - face(def); d > 0.5 || d < -0.5 {
		t.Errorf("SkyLightSide 0 should be 0.5: %.1f vs %.1f", face(def), face(half))
	}
	if face(low) > face(def)-10 {
		t.Errorf("a low SkyLightSide should darken the wall: %.1f to %.1f", face(def), face(low))
	}
	if d := floor(low) - floor(def); d > 1 || d < -1 {
		t.Errorf("SkyLightSide should leave the floor alone: %.1f to %.1f", floor(def), floor(low))
	}
}
