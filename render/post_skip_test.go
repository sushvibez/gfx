//go:build !js

package render

import (
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// postMinimal is a look with every optional effect off: the tone curve and
// nothing else.
func postMinimal() PostSettings {
	return PostSettings{
		Exposure: 1, Key: 0.16, MinExposure: 0.35, MaxExposure: 4, AdaptRate: 0.04,
		ShadowTint: [3]float32{1, 1, 1}, HighlightTint: [3]float32{1, 1, 1}, Saturation: 1,
	}
}

// postSkipScene renders frames of a lamp over a floor through Post (set up
// by tune, called before each frame by each) and returns the last frame's
// pixels with the passes its Post.Render began. Every pass of Post is one
// fullscreen draw, so the draws counted are the passes.
func postSkipScene(t *testing.T, all bool, tune func(*Post, *Renderer3D), each func(i int, p *Post), frames int) ([]byte, int) {
	t.Helper()
	const w, h = 192, 120
	postNoSkip = all
	defer func() { postNoSkip = false }()
	dev, q := headlessDevice(t)
	r3, err := New3D(dev, q, gpu.FormatRGBA16Float)
	if err != nil {
		t.Fatal(err)
	}
	defer r3.Release()
	fs := DefaultFrameSettings()
	fs.Tonemap = TonemapHDR
	r3.SetFrameSettings(fs)
	r3.KeepDepth = true // Post reads the depth buffer
	post, err := NewPost(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer post.Release()
	eye := core.V3(0, 1.2, 6)
	proj := core.Mat4Perspective(1.0, float32(w)/float32(h), 0.1, 100)
	view := core.Mat4LookAt(eye, core.V3(0, 1, 0), core.V3(0, 1, 0))
	post.Projection, post.View = proj, view
	tune(post, r3)
	post.Resize(w, h)
	target := dev.CreateRenderTexture(w, h, gpu.FormatRGBA8Unorm)
	tview := target.CreateView()
	defer func() { tview.Release(); target.Release() }()
	lamp := &Material{Color: RGBA{R: 1, G: 0.8, B: 0.5, A: 1}, Unlit: true, Emission: 20}
	floor := &Material{Color: RGBA{R: 0.3, G: 0.3, B: 0.3, A: 1}, Roughness: 0.9}
	passes := 0
	for i := 0; i < frames; i++ {
		if each != nil {
			each(i, post)
		}
		r3.Begin(proj.Mul(view), core.V3(-0.4, -1, -0.3), eye)
		r3.DrawMaterial(r3.CubeMesh(), core.Mat4Translate(core.V3(0.6, 1, 0)).Mul(core.Mat4Scale(core.V3(0.5, 0.5, 0.5))), lamp)
		r3.DrawMaterial(r3.CubeMesh(), core.Mat4Translate(core.V3(0, -0.5, 0)).Mul(core.Mat4Scale(core.V3(30, 1, 30))), floor)
		enc := dev.CreateCommandEncoder()
		if err := r3.Render(enc, post.SceneView(), post.DepthView(), gpu.Color{R: 0.01, G: 0.012, B: 0.02, A: 1}); err != nil {
			t.Fatal(err)
		}
		before := gpu.ReadCounters().Draws
		post.Render(enc, tview)
		passes = int(gpu.ReadCounters().Draws - before)
		q.Submit(enc.Finish())
	}
	pix, err := dev.ReadTexture(q, target, w, h)
	if err != nil {
		t.Fatal(err)
	}
	return pix, passes
}

// postSkipCases are looks with some effect off, each a pass or more that
// Post leaves out.
var postSkipCases = []struct {
	name       string
	tune       func(*Post, *Renderer3D)
	all, fewer int // passes with nothing skipped, and with
}{
	{"minimal", func(p *Post, _ *Renderer3D) { p.Settings = postMinimal() }, 13, 2},
	{"defaults", func(p *Post, _ *Renderer3D) {}, 16, 15},
	{"no bloom", func(p *Post, _ *Renderer3D) { p.Settings.Bloom = 0 }, 16, 11},
	{"no auto exposure", func(p *Post, _ *Renderer3D) { p.Settings.AutoExposure = 0 }, 16, 14},
	{"neither", func(p *Post, _ *Renderer3D) { p.Settings.Bloom, p.Settings.AutoExposure = 0, 0 }, 16, 5},
	{"lens only", func(p *Post, _ *Renderer3D) {
		p.Settings.Bloom, p.Settings.AutoExposure, p.Settings.LensStreak = 0, 0, 0.8
	}, 16, 14},
	{"sky", func(p *Post, _ *Renderer3D) {
		p.Settings = postMinimal()
		p.Atmosphere = Atmosphere{Sky: true, Zenith: [3]float32{0.05, 0.10, 0.40}, Horizon: [3]float32{0.6, 0.4, 0.2}}
	}, 13, 3},
	{"temporal", func(p *Post, _ *Renderer3D) { p.Settings = postMinimal(); p.Settings.Temporal = 0.9 }, 15, 5},
	{"taa", func(p *Post, _ *Renderer3D) { p.Settings = postMinimal(); p.Settings.TAA = true }, 15, 5},
	// What is drawn after the light (a View3D's rain) lands on the scene
	// target when the air's combine is skipped: one more draw.
	{"rain", func(p *Post, r3 *Renderer3D) {
		p.Settings = postMinimal()
		fs := r3.FrameSettingsOf()
		fs.Rain = 1
		r3.SetFrameSettings(fs)
		r3.DeferRain, p.AfterLight = true, r3.RenderRain
	}, 14, 3},
	{"graph", func(p *Post, _ *Renderer3D) { p.Settings = postMinimal(); p.UseGraph = true }, 13, 2},
}

// A pass whose effect is off is not run, and the picture is the one that
// running every pass gives, to the bit.
func TestPostSkipsIdlePasses(t *testing.T) {
	for _, c := range postSkipCases {
		want, all := postSkipScene(t, true, c.tune, nil, 3)
		got, fewer := postSkipScene(t, false, c.tune, nil, 3)
		t.Logf("%s: %d passes with every pass run, %d with the idle ones skipped", c.name, all, fewer)
		if all != c.all || fewer != c.fewer {
			t.Errorf("%s: %d and %d passes, want %d and %d", c.name, all, fewer, c.all, c.fewer)
		}
		worst, lit := 0, 0
		for i := range want {
			d := int(want[i]) - int(got[i])
			worst = max(worst, d, -d)
			if i%4 == 0 && want[i] > 128 {
				lit++
			}
		}
		if worst != 0 {
			t.Errorf("%s: the picture differs by up to %d/255 with the idle passes skipped", c.name, worst)
		}
		if lit < 100 {
			t.Errorf("%s: only %d bright pixels: the scene is not in the picture", c.name, lit)
		}
	}
}

// The eye is not metered while auto exposure is off; turned on, it adapts
// at once, as on a first frame, and does not ease from where it was left.
func TestPostAdaptsAfterGap(t *testing.T) {
	auto := func(p *Post, _ *Renderer3D) {
		p.Settings = postMinimal()
		p.Settings.AutoExposure, p.Settings.Key, p.Settings.MaxExposure = 1, 0.6, 100
	}
	want, _ := postSkipScene(t, false, auto, nil, 1)
	fixed, _ := postSkipScene(t, false, func(p *Post, _ *Renderer3D) { p.Settings = postMinimal() }, nil, 1)
	got, _ := postSkipScene(t, false, auto, func(i int, p *Post) {
		p.Settings.AutoExposure = 0
		if i == 5 {
			p.Settings.AutoExposure = 1
		}
	}, 6)
	worst, moved := 0, 0
	for i := range want {
		d := int(want[i]) - int(got[i])
		worst = max(worst, d, -d)
		d = int(want[i]) - int(fixed[i])
		moved = max(moved, d, -d)
	}
	if moved < 8 {
		t.Fatalf("auto exposure changes the picture by %d/255 at most: nothing to tell apart", moved)
	}
	if worst != 0 {
		t.Fatalf("the first metered frame after a gap differs from a first frame by up to %d/255", worst)
	}
}
