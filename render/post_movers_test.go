//go:build !js

package render

import (
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/gltf"
)

// moverCfg is one run of the mover scene: a skinned, animated figure with
// swinging limbs that walks across a still camera's view, in front of a
// wall and a sky, drawn the way View3D draws through a Post.
type moverCfg struct {
	set     func(*PostSettings) // changes to the look (moverLook) for this run
	scale   float32             // the render scale (View3D.RenderScale); 0 = 1
	bright  bool                // a bright figure on a dark wall, not a dark one on a bright wall
	speed   float32             // the figure's walk, in metres a frame (0 = moverSpeed)
	frames  int
	unnamed bool // the limbs are not named to the renderer as movers (Renderer3D.Mover)

	velocity bool    // the frames ask for motion vectors, as View3D does (Post.UseVelocity)
	box      bool    // a rigid box walks in the figure's place
	still    bool    // nothing walks: a field of posts stands in the figure's place
	pan      float32 // the camera turns by this much a frame, in radians
	stand    bool    // the box stands: 1.5 m left of the middle before frame jump, 1.5 m right of it from then on
	jump     int
	told     bool // the frame of the jump says so (Renderer3D.Teleported)

	w, h    int                                     // the picture's size (0: moverW × moverH)
	timer   *PassTimer                              // times each frame's passes, when set
	take    func(frame int, label string, ns int64) // what the timer found
	unread  bool                                    // the frames are not read back (nil pictures)
	noPosts bool                                    // with still: no posts either, the wall and the floor alone
	recon   bool                                    // the picture's size is reconstructed from the scale's (Post.SetOutputSize)
	before  func(i int, p *Post, r3 *Renderer3D)    // called before each frame is sized
	draw    func(i int, r3 *Renderer3D)             // more draws, after the scene's
	done    func()                                  // called when the run ends, before its renderer is released
}

const (
	moverW, moverH = 480, 320
	moverSpeed     = 0.04 // about 3 px a frame at the figure's distance
)

// moverLook is the look of the application the trail was reported in: a
// fixed exposure, mild bloom, occlusion, FXAA and TAA, a little sharpening.
func moverLook() PostSettings {
	p := DefaultPostSettings()
	p.Exposure, p.AutoExposure, p.AgX = 1.3, 0, 0.5
	p.Bloom, p.BloomSpread = 0.04, 0.5
	p.ShadowTint, p.HighlightTint = [3]float32{1, 1, 1}, [3]float32{1, 1, 1}
	p.Lift = [3]float32{}
	p.Contrast, p.Saturation = 0.1, 1
	p.AO, p.AORadius = 0.75, 1.2
	p.Vignette, p.ChromaticAberration, p.Grain = 0, 0, 0
	p.FXAA, p.TAA, p.Sharpen = true, true, 0.15
	return p
}

// moverFrames draws the run and returns every frame's picture (moverW ×
// moverH, RGBA8).
func moverFrames(t *testing.T, cfg moverCfg) [][]byte {
	t.Helper()
	dev, q := headlessDevice(t)
	moverW, moverH := moverW, moverH
	if cfg.w > 0 {
		moverW, moverH = cfg.w, cfg.h
	}
	r3, err := New3D(dev, q, gpu.FormatRGBA16Float)
	if err != nil {
		t.Fatal(err)
	}
	defer r3.Release()
	if cfg.done != nil {
		defer cfg.done()
	}
	fs := DefaultFrameSettings()
	fs.Tonemap = TonemapHDR
	fs.Sun = RGBA{R: 2.5, G: 2.4, B: 2.2, A: 1}
	fs.Ambient = RGBA{R: 0.35, G: 0.38, B: 0.42, A: 1}
	r3.SetFrameSettings(fs)
	r3.SetShadowArea(core.V3(0, 0, -7), 14)
	post, err := NewPost(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { r3.setPostViews(nil, nil); post.Release() }()
	post.Settings = moverLook()
	if cfg.set != nil {
		cfg.set(&post.Settings)
	}
	sun := core.V3(-0.4, -1, -0.5)
	post.Atmosphere = Atmosphere{Sky: true, SunDir: sun, Sun: [3]float32{2.5, 2.4, 2.2}, Ambient: [3]float32{0.35, 0.38, 0.42},
		Zenith: [3]float32{0.12, 0.17, 0.26}, Horizon: [3]float32{0.37, 0.39, 0.41}}
	target := dev.CreateRenderTexture(moverW, moverH, gpu.FormatRGBA8Unorm)
	tview := target.CreateView()
	defer func() { tview.Release(); target.Release() }()

	b, err := os.ReadFile("fbx/testdata/chain.glb")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := gltf.Parse(b, nil)
	if err != nil {
		t.Fatal(err)
	}
	m, err := r3.BuildModel(doc)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Release()
	player := NewAnimationPlayer(m, doc.Animations)
	if !player.Play(doc.Animations[0].Name, PlayOpts{Loop: true}) {
		t.Fatal("the fixture's clip did not start")
	}
	lo, hi := m.Bounds()
	size := 1.8 / max(hi.Y-lo.Y, 1e-3)

	wallC, figC := RGBA{R: 0.85, G: 0.84, B: 0.8, A: 1}, RGBA{R: 0.06, G: 0.07, B: 0.05, A: 1}
	if cfg.bright {
		wallC, figC = RGBA{R: 0.07, G: 0.08, B: 0.09, A: 1}, RGBA{R: 0.9, G: 0.88, B: 0.82, A: 1}
	}
	floorM := &Material{Color: RGBA{R: 0.45, G: 0.45, B: 0.45, A: 1}, Roughness: 0.9}
	wallM := &Material{Color: wallC, Roughness: 0.9}
	limbM := &Material{Color: figC, Roughness: 0.8}
	defer floorM.Release()
	defer wallM.Release()
	defer limbM.Release()

	scale := cfg.scale
	if scale <= 0 || scale > 1 {
		scale = 1
	}
	rw, rh := max(int(float32(moverW)*scale+0.5), 1), max(int(float32(moverH)*scale+0.5), 1)
	speed := cfg.speed
	if speed == 0 {
		speed = moverSpeed
	}
	eye := core.V3(0, 1.6, 0)
	proj := core.Mat4Perspective(0.9, float32(moverW)/float32(moverH), 0.1, 200)
	view := core.Mat4LookAt(eye, core.V3(0, 1.3, -7), core.V3(0, 1, 0))
	floor := core.Mat4Translate(core.V3(0, -0.5, -8)).Mul(core.Mat4Scale(core.V3(60, 1, 40)))
	wall := core.Mat4Translate(core.V3(0, 1.5, -12)).Mul(core.Mat4Scale(core.V3(16, 3, 0.4)))
	out := make([][]byte, 0, cfg.frames)
	for i := 0; i < cfg.frames; i++ {
		player.Advance(1.0 / 60)
		if cfg.pan != 0 {
			a := float64(cfg.pan) * float64(i)
			view = core.Mat4LookAt(eye, core.V3(7*float32(math.Sin(a)), 1.3, -7*float32(math.Cos(a))), core.V3(0, 1, 0))
		}
		if cfg.before != nil {
			cfg.before(i, post, r3)
		}
		// As View3D.Render connects a Renderer3D and its Post.
		if cfg.recon {
			post.SetOutputSize(moverW, moverH)
		}
		post.Resize(rw, rh)
		r3.SetRenderSize(rw, rh)
		r3.setPostViews(nil, post.SheenView())
		post.Projection, post.View, post.DeltaTime = proj, view, 1.0/60
		r3.Begin(proj.Mul(view), sun, eye)
		r3.DrawMaterial(r3.CubeMesh(), floor, floorM)
		r3.DrawMaterial(r3.CubeMesh(), wall, wallM)
		// The figure: there and back across the view.
		span := float32(5)
		d := float32(math.Mod(float64(float32(i)*speed), float64(2*span)))
		x := -span/2 + d
		if d > span {
			x = span/2 - (d - span)
		}
		if cfg.stand {
			x = 1.5
			if i < cfg.jump {
				x = -1.5
			}
		}
		body := core.Mat4Translate(core.V3(x, 0, -7))
		switch {
		case cfg.still:
			// Thin and thick posts across the view, at three depths.
			for k := 0; k < 30 && !cfg.noPosts; k++ {
				fk := float32(k)
				post := core.Mat4Translate(core.V3(-5.8+0.4*fk, 0.9, -5-float32(k%3)*2)).Mul(core.Mat4RotateZ(0.05 * (fk - 15))).
					Mul(core.Mat4Scale(core.V3(0.04+0.05*float32(k%4), 1.8, 0.1)))
				r3.DrawMaterial(r3.CubeMesh(), post, limbM)
			}
		case cfg.box:
			r3.Teleported(cfg.stand && cfg.told && i == cfg.jump)
			r3.DrawMaterial(r3.CubeMesh(), body.Mul(core.Mat4Translate(core.V3(0, 0.8, 0))).Mul(core.Mat4Scale(core.V3(0.5, 1.6, 0.5))), limbM)
			r3.Teleported(false)
		default:
			m.DrawTinted(r3, body.Mul(core.Mat4Scale(core.V3(size, size, size))).Mul(core.Mat4Translate(core.V3(0, -lo.Y, 0))), figC)
			// Arms and legs: thin boxes swinging from the shoulder and the hip.
			sw := float32(math.Sin(float64(i) * 0.22))
			for _, l := range []struct{ x, y, len, sign float32 }{{-0.22, 1.45, 0.7, 1}, {0.22, 1.45, 0.7, -1}, {-0.1, 0.9, 0.9, -1}, {0.1, 0.9, 0.9, 1}} {
				limb := body.Mul(core.Mat4Translate(core.V3(l.x, l.y, 0))).Mul(core.Mat4RotateZ(0.6 * sw * l.sign)).
					Mul(core.Mat4Translate(core.V3(0, -l.len/2, 0))).Mul(core.Mat4Scale(core.V3(0.09, l.len, 0.09)))
				r3.DrawMaterial(r3.CubeMesh(), limb, limbM)
			}
		}
		if cfg.draw != nil {
			cfg.draw(i, r3)
		}
		if !cfg.unnamed && !cfg.still {
			// The limbs are plain draws: the renderer cannot know they move.
			r3.Mover(core.V3(x-0.85, 0, -7.6), core.V3(x+0.85, 1.55, -6.4))
		}
		post.UseShadow(r3)
		if cfg.velocity {
			post.UseVelocity(r3)
		}
		if dx, dy := post.Jitter(); dx != 0 || dy != 0 {
			r3.Jitter(dx, dy)
		}
		r3.KeepDepth = true
		enc := dev.CreateCommandEncoder()
		if cfg.timer != nil {
			cfg.timer.Begin(enc, i)
		}
		if err := r3.Render(enc, post.SceneView(), post.DepthView(), gpu.Color{R: 0.2, G: 0.22, B: 0.25, A: 1}); err != nil {
			t.Fatal(err)
		}
		post.Render(enc, tview)
		if cfg.timer != nil {
			cfg.timer.End(enc)
		}
		q.Submit(enc.Finish())
		if cfg.timer != nil {
			cfg.timer.Flush(2*time.Second, cfg.take)
		}
		if cfg.unread {
			out = append(out, nil)
			continue
		}
		pix, err := dev.ReadTexture(q, target, moverW, moverH)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, pix)
	}
	return out
}

// moverStray counts, over the frames from the given one on, the pixels of
// got that are much brighter (hot) or much darker (cold) than every pixel
// within two of the same place in ref: light or dark that is nowhere near
// in the frame as it is. It returns the mean count a frame and the largest.
func moverStray(got, ref [][]byte, from int) (hot, cold float64, worst int) {
	n := 0
	for f := from; f < len(got) && f < len(ref); f++ {
		h, c := strayPixels(got[f], ref[f], moverW, moverH)
		hot += float64(h)
		cold += float64(c)
		worst = max(worst, h+c)
		n++
	}
	if n > 0 {
		hot /= float64(n)
		cold /= float64(n)
	}
	return hot, cold, worst
}

// strayPixels is moverStray's count for one frame of any size: the pixels
// of got much brighter (hot) or much darker (cold) than every pixel within
// two of the same place in ref.
func strayPixels(got, ref []byte, w, h int) (hot, cold int) {
	const r, margin = 2, 30.0
	for y := r; y < h-r; y++ {
		for x := r; x < w-r; x++ {
			l := lumAt(got, w, x, y)
			lo, hi := 1e9, -1e9
			for j := -r; j <= r; j++ {
				for i := -r; i <= r; i++ {
					v := lumAt(ref, w, x+i, y+j)
					lo, hi = math.Min(lo, v), math.Max(hi, v)
				}
			}
			if l > hi+margin {
				hot++
			} else if l < lo-margin {
				cold++
			}
		}
	}
	return hot, cold
}

// moverPNG writes a frame (and, when ref is given, the two side by side
// with the stray pixels marked in a third panel) enlarged z times.
func moverPNG(t *testing.T, name string, z int, frames ...[]byte) {
	t.Helper()
	dir := os.Getenv("GFX_MOVER_PNG")
	if dir == "" {
		return
	}
	img := image.NewRGBA(image.Rect(0, 0, moverW*z*len(frames), moverH*z))
	for k, pix := range frames {
		for y := 0; y < moverH*z; y++ {
			for x := 0; x < moverW*z; x++ {
				copy(img.Pix[(y*img.Rect.Dx()+k*moverW*z+x)*4:], pix[((y/z)*moverW+x/z)*4:][:4])
			}
		}
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	png.Encode(f, img)
}

// A figure walking across a still camera's view leaves no trail and takes
// none of the background with it: with the renderer's movers left out (as
// it was) the outline's pixels, taken for needles, hold their history, and
// hundreds of pixels a frame show light or dark that is nowhere near in
// the frame as it is; with them the count is what TAAMovers leaves.
func TestPostTAAMovers(t *testing.T) {
	long(t)
	const frames, from = 48, 16
	off := func(s *PostSettings) { s.TAA = false }
	for _, c := range []struct {
		name   string
		bright bool
		scale  float32
	}{{"dark figure", false, 1}, {"bright figure", true, 1}, {"dark figure at 0.7", false, 0.7}} {
		ref := moverFrames(t, moverCfg{set: off, scale: c.scale, bright: c.bright, frames: frames})
		// As it was: no movers, and what a thing uncovers left to the clip
		// (taaNoGone); then with the uncovered pixels dropped, which takes
		// most of the trail by itself.
		taaNoMovers, taaNoGone = true, true
		before := moverFrames(t, moverCfg{scale: c.scale, bright: c.bright, frames: frames})
		taaNoGone = false
		dh, dc, _ := moverStray(moverFrames(t, moverCfg{scale: c.scale, bright: c.bright, frames: frames}), ref, from)
		taaNoMovers = false
		after := moverFrames(t, moverCfg{scale: c.scale, bright: c.bright, frames: frames})
		all := moverFrames(t, moverCfg{set: func(s *PostSettings) { s.TAAMovers = true }, scale: c.scale, bright: c.bright, frames: frames})
		bh, bc, _ := moverStray(before, ref, from)
		ah, ac, _ := moverStray(after, ref, from)
		mh, mc, _ := moverStray(all, ref, from)
		t.Logf("%s: stray pixels a frame %.1f without the movers (%.1f with uncovered pixels dropped), %.1f with, %.1f with TAAMovers", c.name, bh+bc, dh+dc, ah+ac, mh+mc)
		moverPNG(t, "movers-"+c.name+".png", 2, ref[frames-8], before[frames-8], after[frames-8])
		if bh+bc < 60 {
			t.Errorf("%s: %.1f stray pixels a frame without the movers: the scene no longer shows the trail", c.name, bh+bc)
		}
		if ah+ac > mh+mc+3 || ah+ac > (bh+bc)/8 {
			t.Errorf("%s: %.1f stray pixels a frame with the movers (%.1f without, %.1f with TAAMovers)", c.name, ah+ac, bh+bc, mh+mc)
		}
	}
}

// The rectangle the renderer keeps for a skinned model covers it in its
// pose: every pixel the bent, moved model draws lies inside.
func TestMoverCoversSkinnedModel(t *testing.T) {
	const w, h = 200, 160
	dev, q := headlessDevice(t)
	r3, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer r3.Release()
	target, view, dview, release := drawTargets(dev, w, h)
	defer release()
	b, err := os.ReadFile("fbx/testdata/chain.glb")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := gltf.Parse(b, nil)
	if err != nil {
		t.Fatal(err)
	}
	m, err := r3.BuildModel(doc)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Release()
	player := NewAnimationPlayer(m, doc.Animations)
	player.Play(doc.Animations[0].Name, PlayOpts{Loop: true})
	eye := core.V3(0, 1.5, 7)
	vp := core.Mat4Perspective(0.9, float32(w)/float32(h), 0.1, 100).Mul(core.Mat4LookAt(eye, core.V3(0, 1.5, 0), core.V3(0, 1, 0)))
	r3.SetRenderSize(w, h)
	for i := 0; i < 12; i++ {
		player.Advance(1.0 / 12) // through the whole bend
		at := core.Mat4Translate(core.V3(-2+0.35*float32(i), 0, 0)).Mul(core.Mat4RotateY(0.3 * float32(i)))
		r3.Begin(vp, core.V3(-0.3, -1, -0.4), eye)
		if r3.movers.n != 0 {
			t.Fatalf("frame %d: Begin left %d movers", i, r3.movers.n)
		}
		m.Draw(r3, at)
		if r3.movers.n != 1 {
			t.Fatalf("frame %d: %d movers after a skinned model's draw, want 1", i, r3.movers.n)
		}
		box := r3.movers.r[0]
		enc := dev.CreateCommandEncoder()
		if err := r3.Render(enc, view, dview, gpu.Color{A: 1}); err != nil {
			t.Fatal(err)
		}
		q.Submit(enc.Finish())
		pix, err := dev.ReadTexture(q, target, w, h)
		if err != nil {
			t.Fatal(err)
		}
		drawn, outside := 0, 0
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				if lumAt(pix, w, x, y) < 2 {
					continue
				}
				drawn++
				u, v := (float32(x)+0.5)/w, (float32(y)+0.5)/h
				if u < box.X || u > box.Z || v < box.Y || v > box.W {
					outside++
				}
			}
		}
		if drawn < 200 {
			t.Fatalf("frame %d: the model drew %d pixels", i, drawn)
		}
		if outside > 0 {
			t.Errorf("frame %d: %d of the model's %d pixels lie outside its rectangle %v", i, outside, drawn, box)
		}
		// Not the whole picture either: at most twice the model's own box.
		if area := (box.Z - box.X) * (box.W - box.Y); area > 0.25 {
			t.Errorf("frame %d: the rectangle %v covers %.0f%% of the picture", i, box, area*100)
		}
	}
	// Mover: a box in front of the eye is kept, one behind it or off the
	// screen is not, and more than a frame keeps apart are merged.
	r3.Begin(vp, core.V3(-0.3, -1, -0.4), eye)
	r3.Mover(core.V3(-1, 0, 20), core.V3(1, 2, 22)) // behind
	r3.Mover(core.V3(50, 0, -1), core.V3(52, 2, 1)) // off to the right
	if r3.movers.n != 0 {
		t.Fatalf("%d movers kept of two that are not on screen", r3.movers.n)
	}
	for i := 0; i < maxMovers+4; i++ {
		x := -3 + 0.5*float32(i)
		r3.Mover(core.V3(x, 0, -0.1), core.V3(x+0.2, 1, 0.1))
	}
	if r3.movers.n != maxMovers {
		t.Fatalf("%d movers kept of %d, want %d", r3.movers.n, maxMovers+4, maxMovers)
	}
}

// TestMoverExplore is the measurement behind the movers: the stray pixels
// per configuration. It runs only when asked (GFX_MOVER_EXPLORE=1).
func TestMoverExplore(t *testing.T) {
	if os.Getenv("GFX_MOVER_EXPLORE") == "" {
		t.Skip("set GFX_MOVER_EXPLORE=1")
	}
	const frames = 70
	type row struct {
		name    string
		before  bool // without the renderer's movers, as it was
		unnamed bool
		set     func(*PostSettings)
	}
	rows := []row{
		{"before: app look", true, false, nil},
		{"before: TAAMovers", true, false, func(s *PostSettings) { s.TAAMovers = true }},
		{"before: TAA off", true, false, func(s *PostSettings) { s.TAA = false }},
		{"before: FXAA off", true, false, func(s *PostSettings) { s.FXAA = false }},
		{"before: Sharpen 0", true, false, func(s *PostSettings) { s.Sharpen = 0 }},
		{"before: AO 0", true, false, func(s *PostSettings) { s.AO = 0 }},
		{"before: Bloom 0", true, false, func(s *PostSettings) { s.Bloom = 0 }},
		{"after: app look", false, false, nil},
		{"after: limbs unnamed", false, true, nil},
	}
	for _, bright := range []bool{false, true} {
		for _, scale := range []float32{1, 0.85, 0.7} {
			ref := moverFrames(t, moverCfg{set: func(s *PostSettings) { s.TAA = false }, scale: scale, bright: bright, frames: frames})
			for _, r := range rows {
				taaNoMovers = r.before
				got := moverFrames(t, moverCfg{set: r.set, scale: scale, bright: bright, frames: frames, unnamed: r.unnamed})
				taaNoMovers = false
				hot, cold, worst := moverStray(got, ref, 20)
				t.Logf("bright %-5v scale %.2f %-22s hot %7.1f cold %7.1f worst %5d", bright, scale, r.name, hot, cold, worst)
			}
		}
	}
}
