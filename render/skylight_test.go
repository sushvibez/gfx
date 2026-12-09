//go:build !js

package render

import (
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// skyLightSceneSunSpecular is the floor's Material.SunSpecular.
var skyLightSceneSunSpecular float32

// skyLightScene draws a grey floor with a roof slab 3 m up over its left
// half (x < 0), seen from beside the roof's edge, lit by a sun whose light
// travels along sunDir, and returns the pixels.
func skyLightScene(t *testing.T, sunDir core.Vec3, tune func(*FrameSettings)) []byte {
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
	fs.Ambient = RGBA{R: 0.05, G: 0.05, B: 0.05, A: 1}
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
	r3.Begin(vp, sunDir, eye)
	grey := &Material{Color: RGBA{R: 0.5, G: 0.5, B: 0.5, A: 1}, Roughness: 1, SunSpecular: skyLightSceneSunSpecular}
	r3.DrawMaterial(r3.CubeMesh(), core.Mat4Translate(core.V3(0, -0.5, 0)).Mul(core.Mat4Scale(core.V3(400, 1, 400))), grey)
	r3.DrawMaterial(r3.CubeMesh(), core.Mat4Translate(core.V3(-30, 3.2, -10)).Mul(core.Mat4Scale(core.V3(60, 0.4, 60))), grey)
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

// SkyLight lights a floor open to the sky; with SkyOcclusion the floor
// under a roof keeps only 1-SkyOcclusion of it, and without it the
// setting changes nothing.
func TestSkyLight(t *testing.T) {
	const w = 256
	sides := func(pix []byte) (under, open float64) {
		return meanLum(pix, w, 10, 125, 80, 155), meanLum(pix, w, 176, 125, 246, 155)
	}
	down := core.V3(0, -1, 0)
	u0, o0 := sides(skyLightScene(t, down, nil))
	sky := RGBA{R: 0.3, G: 0.3, B: 0.3, A: 1}
	u1, o1 := sides(skyLightScene(t, down, func(fs *FrameSettings) { fs.SkyLight = sky }))
	u2, o2 := sides(skyLightScene(t, down, func(fs *FrameSettings) { fs.SkyLight, fs.SkyOcclusion, fs.SkyOcclusionReach = sky, 1, 0.5 }))
	t.Logf("off %.1f/%.1f, on %.1f/%.1f, occluded %.1f/%.1f (under/open)", u0, o0, u1, o1, u2, o2)
	if o1 < o0+20 {
		t.Errorf("SkyLight should brighten the open floor: %.1f to %.1f", o0, o1)
	}
	if d := u1 - o1; d > 3 || d < -3 {
		t.Errorf("without SkyOcclusion the roof should not matter: under %.1f, open %.1f", u1, o1)
	}
	if d := o2 - o1; d > 3 || d < -3 {
		t.Errorf("SkyOcclusion should leave the open floor alone: %.1f to %.1f", o1, o2)
	}
	if u2 > u0+3 {
		t.Errorf("SkyOcclusion 1 should take the skylight from under the roof: %.1f (none %.1f)", u2, u0)
	}
}

// SunSpecular scales the sun's specular sheen and leaves its diffuse light:
// a floor seen toward a low sun gains its sheen, and zero is the same as one.
func TestSunSpecular(t *testing.T) {
	const w = 256
	ahead := core.V3(0, -0.35, 1).Normalize() // from a low sun beyond the far end
	floor := func(gain float32) float64 {
		pix := skyLightScene(t, ahead, func(fs *FrameSettings) {
			fs.Sun = RGBA{R: 1.5, G: 1.5, B: 1.5, A: 1}
			fs.SunSpecular = gain
		})
		return meanLum(pix, w, 176, 100, 246, 150)
	}
	z, one, three := floor(0), floor(1), floor(3)
	t.Logf("SunSpecular 0: %.1f, 1: %.1f, 3: %.1f", z, one, three)
	if d := z - one; d > 1 || d < -1 {
		t.Errorf("SunSpecular 0 should be 1: %.1f vs %.1f", z, one)
	}
	if three < one+5 {
		t.Errorf("SunSpecular 3 should brighten the sheen: %.1f to %.1f", one, three)
	}
}

// GroundReflection turns a rough downward face's sky reflection to the
// ground: the roof's underside darkens and the floor, facing up, keeps
// its reflection.
func TestGroundReflection(t *testing.T) {
	const w = 256
	down := core.V3(0, -1, 0)
	parts := func(pix []byte) (underside, floor float64) {
		return meanLum(pix, w, 10, 5, 110, 45), meanLum(pix, w, 176, 125, 246, 155)
	}
	u0, f0 := parts(skyLightScene(t, down, func(fs *FrameSettings) { fs.SkyReflection = 1 }))
	u1, f1 := parts(skyLightScene(t, down, func(fs *FrameSettings) { fs.SkyReflection, fs.GroundReflection = 1, 1 }))
	t.Logf("GroundReflection 0: underside %.1f floor %.1f; 1: underside %.1f floor %.1f", u0, f0, u1, f1)
	if u1 > u0-3 {
		t.Errorf("GroundReflection 1 should darken the underside: %.1f to %.1f", u0, u1)
	}
	if d := f1 - f0; d > 2 || d < -2 {
		t.Errorf("GroundReflection should leave an upward face alone: %.1f to %.1f", f0, f1)
	}
	u2, f2 := parts(skyLightScene(t, down, func(fs *FrameSettings) {
		fs.SkyReflection, fs.GroundReflection, fs.GroundRadiance = 1, 1, 0.02
	}))
	t.Logf("GroundRadiance 0.02: underside %.1f floor %.1f", u2, f2)
	if u2 > u1-1 {
		t.Errorf("a darker GroundRadiance should darken the underside: %.1f to %.1f", u1, u2)
	}
	if d := f2 - f0; d > 2 || d < -2 {
		t.Errorf("GroundRadiance should leave an upward face alone: %.1f to %.1f", f0, f2)
	}
}

// SkySheen puts the sky's glow round the sun into a rough reflection: a
// floor seen toward a low sun brightens, the same floor with the sun
// behind the eye hardly does, and a face turned from the sun gets none.
func TestSkySheen(t *testing.T) {
	const w = 256
	floor := func(sunDir core.Vec3, sheen float32) float64 {
		pix := skyLightScene(t, sunDir, func(fs *FrameSettings) {
			fs.Sun = RGBA{R: 1, G: 1, B: 1, A: 1}
			fs.SkyReflection, fs.SkySheen = 1, sheen
		})
		return meanLum(pix, w, 176, 100, 246, 150)
	}
	ahead := core.V3(0, -0.35, 1).Normalize() // the sun low beyond the far end
	behind := core.V3(0, -0.35, -1).Normalize()
	a0, a1 := floor(ahead, 0), floor(ahead, 3)
	b0, b1 := floor(behind, 0), floor(behind, 3)
	t.Logf("toward the sun %.1f to %.1f, away %.1f to %.1f", a0, a1, b0, b1)
	if a1 < a0+8 {
		t.Errorf("SkySheen should brighten a rough floor seen toward the sun: %.1f to %.1f", a0, a1)
	}
	if b1-b0 > (a1-a0)*0.4 {
		t.Errorf("the sheen should lie toward the sun: away %.1f to %.1f, toward %.1f to %.1f", b0, b1, a0, a1)
	}
}

// Material.SunSpecular scales the sun's specular on one material, on top of
// FrameSettings.SunSpecular: 3 brightens a floor seen toward a low sun like
// the frame's own setting does, and 0 is 1.
func TestMaterialSunSpecular(t *testing.T) {
	const w = 256
	ahead := core.V3(0, -0.35, 1).Normalize()
	floor := func(mat, frame float32) float64 {
		skyLightSceneSunSpecular = mat
		defer func() { skyLightSceneSunSpecular = 0 }()
		pix := skyLightScene(t, ahead, func(fs *FrameSettings) {
			fs.Sun = RGBA{R: 1.5, G: 1.5, B: 1.5, A: 1}
			fs.SunSpecular = frame
		})
		return meanLum(pix, w, 176, 100, 246, 150)
	}
	zero, one, mat3, frame3 := floor(0, 1), floor(1, 1), floor(3, 1), floor(1, 3)
	t.Logf("material 0: %.1f, 1: %.1f, 3: %.1f; frame 3: %.1f", zero, one, mat3, frame3)
	if d := zero - one; d > 1 || d < -1 {
		t.Errorf("Material.SunSpecular 0 should be 1: %.1f vs %.1f", zero, one)
	}
	if d := mat3 - frame3; mat3 < one+5 || d > 1 || d < -1 {
		t.Errorf("Material.SunSpecular 3 should brighten the sheen as the frame's does: %.1f, frame's %.1f, none %.1f", mat3, frame3, one)
	}
}

// glowScene draws a grey wall facing the eye (+z) on a floor, lit by a sun
// whose light travels along sunDir, and returns the wall's and the floor's
// luminance.
func glowScene(t *testing.T, sunDir core.Vec3, glow float32) (wall, floor float64) {
	return glowSceneMat(t, sunDir, glow, func(m *Material) { m.GlowSky = 1 })
}

// glowSceneMat is glowScene with the wall and floor material set by mat.
func glowSceneMat(t *testing.T, sunDir core.Vec3, glow float32, mat func(*Material)) (wall, floor float64) {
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
	fs.Sun = RGBA{R: 1, G: 1, B: 1, A: 1}
	fs.Ambient = RGBA{R: 0.05, G: 0.05, B: 0.05, A: 1}
	fs.GlowSkyLight = glow
	r3.SetFrameSettings(fs)
	target := dev.CreateRenderTexture(w, h, gpu.FormatRGBA8Unorm)
	view := target.CreateView()
	depth := dev.CreateDepthTexture(w, h)
	dview := depth.CreateView()
	defer func() { dview.Release(); depth.Release(); view.Release(); target.Release() }()
	eye := core.V3(0, 1.5, 10)
	vp := core.Mat4Perspective(0.8, float32(w)/float32(h), 0.1, 500).Mul(core.Mat4LookAt(eye, core.V3(0, 1, 0), core.V3(0, 1, 0)))
	r3.Begin(vp, sunDir, eye)
	grey := &Material{Color: RGBA{R: 0.3, G: 0.3, B: 0.3, A: 1}, Roughness: 1}
	mat(grey)
	r3.DrawMaterial(r3.CubeMesh(), core.Mat4Translate(core.V3(0, -0.5, 0)).Mul(core.Mat4Scale(core.V3(400, 1, 400))), grey)
	r3.DrawMaterial(r3.CubeMesh(), core.Mat4Translate(core.V3(0, 1.5, -2)).Mul(core.Mat4Scale(core.V3(4, 3, 0.5))), grey)
	enc := dev.CreateCommandEncoder()
	if err := r3.Render(enc, view, dview, gpu.Color{A: 1}); err != nil {
		t.Fatal(err)
	}
	q.Submit(enc.Finish())
	pix, err := dev.ReadTexture(q, target, w, h)
	if err != nil {
		t.Fatal(err)
	}
	x, y := pixelOf(vp, core.V3(0, 1.5, -1.74), w, h)
	fx, fy := pixelOf(vp, core.V3(0, 0, 4), w, h)
	return meanLum(pix, w, x-8, y-6, x+8, y+6), meanLum(pix, w, fx-8, fy-4, fx+8, fy+4)
}

// GlowSkyLight lights a wall turned toward the sun's azimuth (in the sun
// or not), not a wall turned away, and not the floor.
func TestGlowSkyLight(t *testing.T) {
	toward := core.V3(0.3, -0.35, -1).Normalize() // the sun behind the eye: the wall faces it
	away := core.V3(0.3, -0.35, 1).Normalize()
	w0, f0 := glowScene(t, toward, 0)
	w1, f1 := glowScene(t, toward, 0.3)
	a0, _ := glowScene(t, away, 0)
	a1, _ := glowScene(t, away, 0.3)
	t.Logf("facing: wall %.1f to %.1f, floor %.1f to %.1f; turned away: wall %.1f to %.1f", w0, w1, f0, f1, a0, a1)
	if w1 < w0+5 {
		t.Errorf("GlowSkyLight should light a wall facing the sun's azimuth: %.1f to %.1f", w0, w1)
	}
	if d := f1 - f0; d > 1 || d < -1 {
		t.Errorf("GlowSkyLight should leave the floor alone: %.1f to %.1f", f0, f1)
	}
	if d := a1 - a0; d > 1 || d < -1 {
		t.Errorf("GlowSkyLight should leave a wall turned away alone: %.1f to %.1f", a0, a1)
	}
	// A material that does not take it (GlowSky 0, glass, a facade) is
	// left alone, and a metal takes none of it.
	n1, _ := glowSceneMat(t, toward, 0.3, func(*Material) {})
	if d := n1 - w0; d > 1 || d < -1 {
		t.Errorf("GlowSkyLight should leave a material with GlowSky 0 alone: %.1f to %.1f", w0, n1)
	}
	m0, _ := glowSceneMat(t, toward, 0, func(m *Material) { m.GlowSky, m.Metallic = 1, 1 })
	m1, _ := glowSceneMat(t, toward, 0.3, func(m *Material) { m.GlowSky, m.Metallic = 1, 1 })
	if d := m1 - m0; d > 1 || d < -1 {
		t.Errorf("GlowSkyLight should not light a metal: %.1f to %.1f", m0, m1)
	}
}

// Material.CanopyTransmit sets how much a canopy seen toward the sun
// glows with the light its leaves pass on (0 keeps 0.2).
func TestMaterialCanopyTransmit(t *testing.T) {
	away := core.V3(0.3, -0.35, 1).Normalize() // the sun beyond the wall: the eye sees its shaded side
	wall := func(k float32) float64 {
		w, _ := glowSceneMat(t, away, 0, func(m *Material) { m.Canopy, m.CanopyTransmit = 1, k })
		return w
	}
	def, same, more := wall(0), wall(0.2), wall(0.8)
	t.Logf("shaded side seen toward the sun: transmit 0 (default) %.1f, 0.2 %.1f, 0.8 %.1f", def, same, more)
	if d := def - same; d > 0.5 || d < -0.5 {
		t.Errorf("CanopyTransmit 0 should be 0.2: %.1f vs %.1f", def, same)
	}
	if more < same+3 {
		t.Errorf("a larger CanopyTransmit should light the shaded side seen toward the sun: %.1f to %.1f", same, more)
	}
}
