//go:build !js

package render

import (
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/particles"
)

// cloudSky is a daytime sky for the cloud tests: the sun 37° up, ahead and
// to the right of a camera looking down −z.
func cloudSky(c Clouds) Atmosphere {
	return Atmosphere{
		Sky: true, Zenith: [3]float32{0.10, 0.22, 0.50}, Horizon: [3]float32{0.45, 0.55, 0.70},
		SunDir: core.V3(-0.4, -0.6, 0.69), Sun: [3]float32{2.5, 2.4, 2.2}, Ambient: [3]float32{0.3, 0.35, 0.45},
		Clouds: c,
	}
}

// cloudScene renders frames frames of the sky from 2 m up, the camera
// pitched up by pitch (radians), with a grey slab 20 m ahead across the
// lower left of the view, and returns the last frame and the one before it.
// name, with CLOUD_DUMP set to a directory, writes the last frame there.
func cloudScene(t *testing.T, w, h int, atm Atmosphere, pitch float32, frames int, name string) (last, prev []byte) {
	t.Helper()
	dev, q := headlessDevice(t)
	before := gpu.ErrorCount()
	r3, err := New3D(dev, q, gpu.FormatRGBA16Float)
	if err != nil {
		t.Fatal(err)
	}
	defer r3.Release()
	fs := DefaultFrameSettings()
	fs.Tonemap = TonemapHDR
	r3.SetFrameSettings(fs)
	r3.KeepDepth = true
	post, err := NewPost(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer post.Release()
	s := &post.Settings
	s.AutoExposure, s.Bloom, s.Grain, s.ChromaticAberration, s.Vignette, s.Sharpen, s.AO = 0, 0, 0, 0, 0, 0, 0
	s.Exposure = 0.6
	s.Lift = [3]float32{}
	s.FXAA = false
	s.TAA = false
	post.Resize(w, h)
	target := dev.CreateRenderTexture(w, h, gpu.FormatRGBA8Unorm)
	tview := target.CreateView()
	defer func() { tview.Release(); target.Release() }()

	eye := core.V3(0, 2, 0)
	at := eye.Add(core.V3(0, float32(math.Sin(float64(pitch))), -float32(math.Cos(float64(pitch)))))
	proj := core.Mat4Perspective(1.0, float32(w)/float32(h), 0.1, 300)
	view := core.Mat4LookAt(eye, at, core.V3(0, 1, 0))
	grey := &Material{Color: RGBA{R: 0.5, G: 0.5, B: 0.5, A: 1}, Roughness: 1}
	// The slab: left of the view's middle, low in it.
	slab := core.Mat4Translate(eye.Add(core.V3(-14, 20*float32(math.Tan(float64(pitch)))-5, -20))).Mul(core.Mat4Scale(core.V3(16, 6, 0.5)))
	for i := 0; i < frames; i++ {
		post.Projection, post.View, post.Atmosphere = proj, view, atm
		r3.Begin(proj.Mul(view), atm.SunDir, eye)
		r3.DrawMaterial(r3.CubeMesh(), slab, grey)
		post.UseShadow(r3)
		enc := dev.CreateCommandEncoder()
		if err := r3.Render(enc, post.SceneView(), post.DepthView(), gpu.Color{A: 1}); err != nil {
			t.Fatal(err)
		}
		post.Render(enc, tview)
		q.Submit(enc.Finish())
		if i >= frames-2 {
			pix, err := dev.ReadTexture(q, target, w, h)
			if err != nil {
				t.Fatal(err)
			}
			prev, last = last, pix
		}
	}
	if err := post.CloudsError(); err != nil {
		t.Fatal(err)
	}
	if n := gpu.ErrorCount(); n != before {
		t.Fatalf("%d GPU errors", n-before)
	}
	if dir := os.Getenv("CLOUD_DUMP"); dir != "" && name != "" {
		img := &image.RGBA{Pix: last, Stride: w * 4, Rect: image.Rect(0, 0, w, h)}
		if f, err := os.Create(filepath.Join(dir, name+".png")); err == nil {
			png.Encode(f, img)
			f.Close()
		}
	}
	return last, prev
}

// changed is the share of the pixels in rows y0…y1 and columns x0…x1 where
// a and b differ by more than tol in luminance.
func changed(a, b []byte, w, x0, y0, x1, y1 int, tol float64) float64 {
	n, k := 0, 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if math.Abs(lumAt(a, w, x, y)-lumAt(b, w, x, y)) > tol {
				k++
			}
			n++
		}
	}
	return float64(k) / float64(n)
}

// A scattered sky: clouds cover part of it and leave part clear, the slab
// in front of them is untouched, and a still camera's picture settles.
func TestPostClouds(t *testing.T) {
	const w, h = 480, 300
	const pitch = 0.6
	clear, _ := cloudScene(t, w, h, cloudSky(Clouds{}), pitch, 2, "clear")
	sky := cloudSky(Clouds{Coverage: 0.5, Kind: 1})
	pix, prev := cloudScene(t, w, h, sky, pitch, 14, "scattered")
	// The open sky: the right half of the picture.
	part := changed(pix, clear, w, w/2+10, 0, w, h, 6)
	if part < 0.08 || part > 0.92 {
		t.Fatalf("clouds changed %.0f%% of the open sky, want some of it and not all", part*100)
	}
	// The slab, 20 m away, stands in front of every cloud.
	if c := changed(pix, clear, w, 10, 180, 140, 230, 3); c > 0.01 {
		t.Fatalf("%.1f%% of the slab's pixels changed under the clouds", c*100)
	}
	// Still camera, still air: one frame is the next.
	if c := changed(pix, prev, w, 0, 0, w, h, 8); c > 0.02 {
		t.Fatalf("%.1f%% of the picture differs from the frame before: the history does not settle", c*100)
	}
	// Some of the cloud is sunlit: well brighter than the sky it covers.
	lit := 0
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if lumAt(pix, w, x, y) > lumAt(clear, w, x, y)+30 {
				lit++
			}
		}
	}
	if lit < w*h/50 {
		t.Fatalf("%d of %d pixels are brighter than the clear sky: no sunlit cloud", lit, w*h)
	}
}

// An overcast sky covers everything and hides the sun's disc.
func TestPostCloudsOvercast(t *testing.T) {
	const w, h = 480, 300
	// Look at the sun: 37° up, turned toward it by the camera's pitch alone
	// would miss it, so take a sky whose sun is dead ahead.
	sun := func(c Clouds) Atmosphere {
		a := cloudSky(c)
		a.SunDir = core.V3(0, -0.6, 0.8)
		return a
	}
	const pitch = 0.6435 // the sun's elevation
	clear, _ := cloudScene(t, w, h, sun(Clouds{}), pitch, 2, "sun-clear")
	pix, _ := cloudScene(t, w, h, sun(Clouds{Coverage: 1, Kind: 0.5, Density: 0.06}), pitch, 14, "overcast")
	disc, under := lumAt(clear, w, w/2, h/2), lumAt(pix, w, w/2, h/2)
	if disc < 250 {
		t.Fatalf("the clear sky's sun reads %.0f, want the disc", disc)
	}
	if under > 235 {
		t.Fatalf("the sun still reads %.0f through an overcast", under)
	}
	if part := changed(pix, clear, w, w/2+10, 0, w, h, 4); part < 0.9 {
		t.Fatalf("an overcast changed %.0f%% of the open sky", part*100)
	}
}

// The layer's geometry, in Go as the shader has it: from the ground a ray
// straight up enters at the base and leaves at the top; a level ray meets
// the base where the planet's curve brings it down; a ray below the
// horizon meets the ground first.
func TestCloudSegment(t *testing.T) {
	const R, base, top = 6371000.0, 1500.0, 4000.0
	roots := func(h0, dy, H float64) (near, far float64, ok bool) {
		c := (h0 - H) * (2*R + h0 + H)
		b := (R + h0) * dy
		disc := b*b - c
		if disc < 0 {
			return 0, 0, false
		}
		s := math.Sqrt(disc)
		q := -(b + math.Copysign(s, b))
		r := q
		if math.Abs(q) > 1e-6 {
			r = c / q
		}
		return math.Min(q, r), math.Max(q, r), true
	}
	if _, far, ok := roots(2, 1, base); !ok || math.Abs(far-(base-2)) > 0.5 {
		t.Fatalf("straight up the base is %v away, want %v", far, base-2)
	}
	if _, far, ok := roots(2, 1, top); !ok || math.Abs(far-(top-2)) > 0.5 {
		t.Fatalf("straight up the top is %v away, want %v", far, top-2)
	}
	// Level: the base is at √(2·R·h) to within a percent.
	_, far, ok := roots(2, 0, base)
	if want := math.Sqrt(2 * R * (base - 2)); !ok || math.Abs(far-want) > want*0.01 {
		t.Fatalf("level, the base is %v away, want about %v", far, want)
	}
	// Two degrees down from 2 m up: the ground, 57 m off.
	near, _, ok := roots(2, -math.Sin(2*math.Pi/180), 0)
	if !ok || math.Abs(near-2/math.Sin(2*math.Pi/180)) > 1 {
		t.Fatalf("looking down, the ground is %v away (%v)", near, ok)
	}
}

// TestPostCloudsDump writes a few skies to CLOUD_DUMP at 1280×720, to be
// looked at; it checks nothing.
func TestPostCloudsDump(t *testing.T) {
	if os.Getenv("CLOUD_DUMP") == "" {
		t.Skip("CLOUD_DUMP not set")
	}
	const w, h = 1280, 720
	low := cloudSky(Clouds{Coverage: 0.55, Kind: 1})
	low.SunDir = core.V3(-0.3, -0.12, 0.95)
	low.Sun = [3]float32{2.6, 1.7, 1.0}
	low.Zenith, low.Horizon = [3]float32{0.08, 0.14, 0.34}, [3]float32{0.70, 0.45, 0.30}
	for _, c := range []struct {
		name  string
		atm   Atmosphere
		pitch float32
	}{
		{"big-cumulus", cloudSky(Clouds{Coverage: 0.5, Kind: 1}), 0.35},
		{"big-horizon", cloudSky(Clouds{Coverage: 0.4, Kind: 1}), 0.12},
		{"big-stratocumulus", cloudSky(Clouds{Coverage: 0.75, Kind: 0.5}), 0.35},
		{"big-stratus", cloudSky(Clouds{Coverage: 0.9, Kind: 0}), 0.3},
		{"big-low-sun", low, 0.2},
	} {
		cloudScene(t, w, h, c.atm, c.pitch, 14, c.name)
	}
}

// cloudGround renders a 12 km grey floor from 1400 m up, looking down
// under a scattered sky, and returns the picture's luminances sorted.
func cloudGround(t *testing.T, c Clouds, name string) []float64 {
	t.Helper()
	return cloudFloor(t, cloudSky(c), &Material{Color: RGBA{R: 0.5, G: 0.5, B: 0.5, A: 1}, Roughness: 1}, name)
}

// cloudFloor is cloudGround under any atmosphere, with any floor.
func cloudFloor(t *testing.T, atm Atmosphere, grey *Material, name string) []float64 {
	t.Helper()
	return cloudFloorDraw(t, atm, func(r3 *Renderer3D, floor core.Mat4) { r3.DrawMaterial(r3.CubeMesh(), floor, grey) }, name)
}

// cloudFloorDraw is cloudFloor with the floor (a unit cube's transform)
// drawn by draw, however it likes.
func cloudFloorDraw(t *testing.T, atm Atmosphere, draw func(r3 *Renderer3D, floor core.Mat4), name string) []float64 {
	t.Helper()
	const w, h = 320, 200
	dev, q := headlessDevice(t)
	before := gpu.ErrorCount()
	r3, err := New3D(dev, q, gpu.FormatRGBA16Float)
	if err != nil {
		t.Fatal(err)
	}
	defer r3.Release()
	fs := DefaultFrameSettings()
	fs.Tonemap = TonemapHDR
	r3.SetFrameSettings(fs)
	r3.KeepDepth = true
	post, err := NewPost(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer post.Release()
	s := &post.Settings
	s.AutoExposure, s.Bloom, s.Grain, s.ChromaticAberration, s.Vignette, s.Sharpen, s.AO = 0, 0, 0, 0, 0, 0, 0
	s.Exposure = 0.6
	s.Lift = [3]float32{}
	s.FXAA, s.TAA = false, false
	post.Resize(w, h)
	target := dev.CreateRenderTexture(w, h, gpu.FormatRGBA8Unorm)
	tview := target.CreateView()
	defer func() { tview.Release(); target.Release() }()

	eye := core.V3(0, 1400, 0)
	proj := core.Mat4Perspective(1.6, float32(w)/float32(h), 10, 20000)
	view := core.Mat4LookAt(eye, core.V3(0, 0, -200), core.V3(0, 1, 0))
	floor := core.Mat4Translate(core.V3(0, -1, 0)).Mul(core.Mat4Scale(core.V3(12000, 1, 12000)))
	var pix []byte
	for i := 0; i < 4; i++ {
		post.Projection, post.View, post.Atmosphere = proj, view, atm
		r3.SetCloudShadow(post.CloudShadow())
		r3.Begin(proj.Mul(view), atm.SunDir, eye)
		draw(r3, floor)
		post.UseShadow(r3)
		enc := dev.CreateCommandEncoder()
		if err := r3.Render(enc, post.SceneView(), post.DepthView(), gpu.Color{A: 1}); err != nil {
			t.Fatal(err)
		}
		post.Render(enc, tview)
		q.Submit(enc.Finish())
	}
	if pix, err = dev.ReadTexture(q, target, w, h); err != nil {
		t.Fatal(err)
	}
	if err := post.CloudsError(); err != nil {
		t.Fatal(err)
	}
	if n := gpu.ErrorCount(); n != before {
		t.Fatalf("%d GPU errors", n-before)
	}
	if dir := os.Getenv("CLOUD_DUMP"); dir != "" {
		img := &image.RGBA{Pix: pix, Stride: w * 4, Rect: image.Rect(0, 0, w, h)}
		if f, err := os.Create(filepath.Join(dir, name+".png")); err == nil {
			png.Encode(f, img)
			f.Close()
		}
	}
	lum := make([]float64, 0, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			lum = append(lum, lumAt(pix, w, x, y))
		}
	}
	sort.Float64s(lum)
	return lum
}

// Clouds shade the ground: under a scattered sky part of a floor is in
// their shadow and part in the sun; with the shadows off it is lit evenly.
func TestPostCloudShadow(t *testing.T) {
	c := Clouds{Coverage: 0.5, Kind: 1, Scale: 0.4}
	lum := cloudGround(t, c, "ground-shadow")
	n := len(lum)
	bright := lum[n*98/100]
	dark := sort.SearchFloat64s(lum, 0.6*bright)
	if share := float64(dark) / float64(n); share < 0.05 || share > 0.9 {
		t.Fatalf("%.0f%% of the floor is in cloud shadow (sunlit %.0f); want part of it", share*100, bright)
	}
	c.Shadow = -1
	lum = cloudGround(t, c, "ground-open")
	if lo, hi := lum[n*2/100], lum[n*98/100]; lo < 0.8*hi {
		t.Fatalf("with the shadows off the floor runs from %.0f to %.0f; want it even", lo, hi)
	}
}

func mean(v []float64) float64 {
	sum := 0.0
	for _, x := range v {
		sum += x
	}
	return sum / float64(len(v))
}

// A cloud overhead cuts the light shafts: over a black floor, where the
// picture is the lit air alone, the air under a scattered sky is dimmer
// with the clouds' shadows than without them.
func TestPostCloudShadowShafts(t *testing.T) {
	black := &Material{Color: RGBA{A: 1}, Roughness: 1}
	shot := func(shadow float32, name string) float64 {
		atm := cloudSky(Clouds{Coverage: 0.5, Kind: 1, Scale: 0.4, Shadow: shadow})
		atm.Shafts, atm.Falloff, atm.MaxDistance = 0.0006, 4000, 6000
		return mean(cloudFloor(t, atm, black, name))
	}
	with, without := shot(0, "shafts-shadow"), shot(-1, "shafts-open")
	if without < 20 {
		t.Fatalf("the air is hardly lit (%.1f): the test shows nothing", without)
	}
	if with > 0.9*without {
		t.Fatalf("the lit air is %.1f under cloud shadows and %.1f without; want it dimmer", with, without)
	}
}

// The sea takes the clouds' shadows as the land does.
func TestPostCloudShadowSea(t *testing.T) {
	shot := func(shadow float32, name string) float64 {
		atm := cloudSky(Clouds{Coverage: 0.5, Kind: 1, Scale: 0.4, Shadow: shadow})
		sea := &Material{Color: RGBA{R: 0.05, G: 0.2, B: 0.3, A: 1}, Roughness: 0.6, Emission: 1, Sea: &Sea{Height: 0.5, Length: 40}}
		return mean(cloudFloor(t, atm, sea, name))
	}
	with, without := shot(0, "sea-shadow"), shot(-1, "sea-open")
	if with > 0.93*without {
		t.Fatalf("the sea is %.1f under cloud shadows and %.1f without; want it dimmer", with, without)
	}
}

// The plain pipeline (Draw, DrawPBR, DrawLambert) takes the clouds'
// shadows as the materials do.
func TestPostCloudShadowPlain(t *testing.T) {
	grey := RGBA{R: 0.5, G: 0.5, B: 0.5, A: 1}
	shot := func(shadow float32, name string) float64 {
		atm := cloudSky(Clouds{Coverage: 0.5, Kind: 1, Scale: 0.4, Shadow: shadow})
		return mean(cloudFloorDraw(t, atm, func(r3 *Renderer3D, floor core.Mat4) { r3.Draw(r3.CubeMesh(), floor, grey) }, name))
	}
	with, without := shot(0, "plain-shadow"), shot(-1, "plain-open")
	// This pipeline tone-maps and adds its ambient light itself, so the
	// shadows take less from the picture than from a material's: 4% here.
	if with > 0.98*without {
		t.Fatalf("the floor is %.1f under cloud shadows and %.1f without; want it dimmer", with, without)
	}
}

// Smoke under a cloud is in its shadow: a field of big white puffs over a
// black floor is dimmer with the clouds' shadows than without.
func TestPostCloudShadowParticles(t *testing.T) {
	black := &Material{Color: RGBA{A: 1}, Roughness: 1}
	var puffs []particles.Sprite
	for z := -9; z <= 3; z++ {
		for x := -8; x <= 8; x++ {
			puffs = append(puffs, particles.Sprite{Pos: particles.Vec3{X: float64(x) * 500, Y: 200, Z: float64(z) * 500}, Radius: 330,
				Color: [3]float32{1, 1, 1}, Alpha: 1, Seed: 0.3})
		}
	}
	shot := func(shadow float32, name string) float64 {
		atm := cloudSky(Clouds{Coverage: 0.5, Kind: 1, Scale: 0.4, Shadow: shadow})
		return mean(cloudFloorDraw(t, atm, func(r3 *Renderer3D, floor core.Mat4) {
			r3.DrawMaterial(r3.CubeMesh(), floor, black)
			r3.SetParticles(puffs)
		}, name))
	}
	with, without := shot(0, "puffs-shadow"), shot(-1, "puffs-open")
	if without < 20 {
		t.Fatalf("the puffs are hardly lit (%.1f): the test shows nothing", without)
	}
	// A puff is lit by the sky as well, and most stand in the sun: 3% here.
	if with > 0.985*without {
		t.Fatalf("the puffs are %.1f under cloud shadows and %.1f without; want them dimmer", with, without)
	}
}
