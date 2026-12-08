//go:build !js

package render

import (
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// maskedShadow renders a slab held over a floor, its shadow thrown beside
// it by a slanting sun, seen from straight above, and returns the floor's
// brightness in the shadow of the slab's two halves (x < 0 and x > 0).
// The slab's base colour is two texels, its alpha a and b, laid along x
// by triplanar projection.
func maskedShadow(t *testing.T, a, b byte) (left, right float64) {
	t.Helper()
	const w, h = 240, 240
	dev, q := headlessDevice(t)
	r3, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer r3.Release()
	fs := DefaultFrameSettings()
	fs.Tonemap = 0
	fs.Ambient = RGBA{R: 0.04, G: 0.04, B: 0.04, A: 1}
	r3.SetFrameSettings(fs)
	r3.SetShadowArea(core.V3(0, 0, 0), 16)
	target := dev.CreateRenderTexture(w, h, gpu.FormatRGBA8Unorm)
	view := target.CreateView()
	depth := dev.CreateDepthTexture(w, h)
	dview := depth.CreateView()
	defer func() { dview.Release(); depth.Release(); view.Release(); target.Release() }()

	// Two texels across: with UVScale 1/8 the top face's u is x/8, so x in
	// (0, 4) reads the first texel and x in (-4, 0) the second (wrapped).
	img := r3.NewImage3D(2, 1, []byte{200, 200, 200, a, 200, 200, 200, b})
	defer img.Release()
	slab := &Material{Albedo: img, Triplanar: true, UVScale: 1.0 / 8, Roughness: 1}
	defer slab.Release()
	floor := &Material{Color: RGBA{R: 0.8, G: 0.8, B: 0.8, A: 1}, Roughness: 1}

	eye := core.V3(0, 60, 0)
	vp := core.Mat4Perspective(0.4, 1, 1, 200).Mul(core.Mat4LookAt(eye, core.V3(0, 0, 0), core.V3(0, 0, -1)))
	// The slab spans z -10…-6 at height 5; the sun from -Z at 45° lays
	// its shadow on the floor at z -5…-1, clear of the slab from above.
	r3.Begin(vp, core.V3(0, -1, 1), eye)
	r3.DrawMaterial(r3.CubeMesh(), core.Mat4Translate(core.V3(0, -0.5, 0)).Mul(core.Mat4Scale(core.V3(60, 1, 60))), floor)
	r3.DrawInstanced(r3.CubeMesh(), []core.Mat4{core.Mat4Translate(core.V3(0, 5, -8)).Mul(core.Mat4Scale(core.V3(8, 0.2, 4)))}, slab)
	enc := dev.CreateCommandEncoder()
	if err := r3.Render(enc, view, dview, gpu.Color{A: 1}); err != nil {
		t.Fatal(err)
	}
	q.Submit(enc.Finish())
	pix, err := dev.ReadTexture(q, target, w, h)
	if err != nil {
		t.Fatal(err)
	}
	span := 2 * 60 * 0.2027
	at := func(x, z float64) float64 {
		return lumAt(pix, w, int((x/span+0.5)*w), int((z/span+0.5)*h))
	}
	return at(-2, -3), at(2, -3)
}

// A masked material casts its shadow through its holes: where the base
// colour's alpha is below the cutoff the floor under the sun is lit, where
// it is opaque the floor is shaded; a map without holes shades both.
func TestShadowThroughAlphaMask(t *testing.T) {
	opaqueL, holeR := maskedShadow(t, 0, 255)
	solidL, solidR := maskedShadow(t, 255, 255)
	t.Logf("masked: opaque half %.0f, hole half %.0f; solid: %.0f, %.0f", opaqueL, holeR, solidL, solidR)
	if holeR < opaqueL+60 {
		t.Errorf("the hole half's shadow is not lit: %.0f vs the opaque half's %.0f", holeR, opaqueL)
	}
	if solidR > solidL+10 || solidL > opaqueL+10 {
		t.Errorf("a map without holes casts a whole shadow: %.0f, %.0f (opaque half %.0f)", solidL, solidR, opaqueL)
	}
}
