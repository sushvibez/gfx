//go:build !js

package render

import (
	"bytes"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// TestShadowMapsOnDemand: a renderer whose scene casts no shadow holds no
// shadow maps and draws what it draws with them; the first caster, spot light
// and sky map bring each its own.
func TestShadowMapsOnDemand(t *testing.T) {
	dev, q := headlessDevice(t)
	const w, h = 160, 100
	target, depth := dev.CreateRenderTexture(w, h, gpu.FormatRGBA8Unorm), dev.CreateDepthTexture(w, h)
	view, dv := target.CreateView(), depth.CreateView()
	draw := func(r *Renderer3D, at float32, set func()) []byte {
		t.Helper()
		eye := core.V3(4, 4, 6)
		vp := core.Mat4Perspective(0.9, float32(w)/float32(h), 0.1, 100).Mul(core.Mat4LookAt(eye, core.V3(0, 0, 0), core.V3(0, 1, 0)))
		r.SetShadowArea(core.V3(at, 0, at), 8)
		if set != nil {
			set()
		}
		r.Begin(vp, core.V3(-0.4, -1, -0.3), eye)
		r.DrawShaded(r.CubeMesh(), core.Mat4Scale(core.V3(6, 0.2, 6)), RGBA{R: 0.8, G: 0.5, B: 0.3, A: 1}, 0.1, nil)
		r.DrawMaterial(r.CubeMesh(), core.Mat4Translate(core.V3(0.5, 1.5, 0)), &Material{Color: RGBA{R: 0.3, G: 0.6, B: 0.8, A: 1}})
		enc := dev.CreateCommandEncoder()
		if err := r.Render(enc, view, dv, gpu.Color{A: 1}); err != nil {
			t.Fatal(err)
		}
		q.Submit(enc.Finish())
		pix, err := dev.ReadTexture(q, target, w, h)
		if err != nil {
			t.Fatal(err)
		}
		return pix
	}
	make3D := func() *Renderer3D {
		r, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	before := dev.AllocatedBytes()
	lazy, full := make3D(), make3D()
	defer lazy.Release()
	defer full.Release()
	full.sizeSunMap()
	full.sizeMaps(MaxSpotShadows, true)
	used := func() int64 { return dev.AllocatedBytes() - before }
	base := used()

	// The shadow volume is somewhere else: nothing casts.
	if !bytes.Equal(draw(lazy, 500, nil), draw(full, 500, nil)) {
		t.Error("without a caster the picture is not the same")
	}
	if n := used() - base; n > 1<<20 {
		t.Errorf("a scene without shadows took %d bytes", n)
	}
	// It comes to the scene.
	lit := draw(full, 500, nil)
	shadowed := draw(full, 0, nil)
	if bytes.Equal(lit, shadowed) {
		t.Fatal("the scene shows no shadow: the test proves nothing")
	}
	if !bytes.Equal(draw(lazy, 0, nil), shadowed) {
		t.Error("the first shadow is not the same")
	}
	if n := used() - base; n < 16<<20 || n > 17<<20 {
		t.Errorf("the sun's map took %d bytes, want 16 MB", n)
	}
	// A spot light with a shadow, and a sky that lights from above.
	spot := func(r *Renderer3D) func() {
		return func() {
			r.SetSpotLights([]SpotLight{{Pos: core.V3(0, 6, 0), Dir: core.V3(0.1, -1, 0), Color: RGBA{R: 1, G: 1, B: 1, A: 1}, Energy: 40, Range: 20, Angle: 0.6, Shadow: true}})
		}
	}
	if !bytes.Equal(draw(lazy, 0, spot(lazy)), draw(full, 0, spot(full))) {
		t.Error("the spot light's picture is not the same")
	}
	if n := used() - base; n < 20<<20 || n > 21<<20 {
		t.Errorf("with one spot light's map it is %d bytes, want 20 MB", n)
	}
	sky := func(r *Renderer3D) func() {
		return func() {
			s := DefaultFrameSettings()
			s.SkyOcclusion, s.SkyLight = 1, RGBA{R: 0.4, G: 0.5, B: 0.6, A: 1}
			r.SetFrameSettings(s)
		}
	}
	if !bytes.Equal(draw(lazy, 0, sky(lazy)), draw(full, 0, sky(full))) {
		t.Error("the sky's picture is not the same")
	}
	if n := used() - base; n < 24<<20 || n > 25<<20 {
		t.Errorf("with the sky's map it is %d bytes, want 24 MB", n)
	}
}
