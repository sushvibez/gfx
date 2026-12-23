//go:build !js

package render

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// postRig is a Renderer3D with a trace scene, drawn into a Post the way
// View3D does it, and a display target to read the picture from.
type postRig struct {
	dev    *gpu.Device
	q      *gpu.Queue
	r3     *Renderer3D
	target *gpu.Texture
	tview  *gpu.TextureView
	tw, th int
	fs     FrameSettings
	turn   bool // the camera turns a little each frame (motion blur needs it)
	n      int  // frames drawn
}

func newPostRig(t *testing.T, tw, th int) *postRig {
	t.Helper()
	g := &postRig{tw: tw, th: th}
	g.dev, g.q = headlessDevice(t)
	var err error
	if g.r3, err = New3D(g.dev, g.q, gpu.FormatRGBA16Float); err != nil {
		t.Fatal(err)
	}
	g.r3.KeepDepth = true // Post reads the depth buffer
	g.target = g.dev.CreateRenderTexture(tw, th, gpu.FormatRGBA8Unorm)
	g.tview = g.target.CreateView()
	g.fs = postRigFrame()
	return g
}

func (g *postRig) release() {
	g.tview.Release()
	g.target.Release()
	g.r3.Release()
}

// postRigFrame is the rig's renderer settings with no traced term on.
func postRigFrame() FrameSettings {
	fs := DefaultFrameSettings()
	fs.Tonemap = TonemapHDR
	fs.Sun = RGBA{R: 2, G: 2, B: 2, A: 1}
	fs.Ambient = RGBA{R: 0.1, G: 0.1, B: 0.1, A: 1}
	return fs
}

// postRigAir is the rig's Atmosphere with nothing of the air's on: the sun
// and the sky's colours, which the traced passes read.
func postRigAir() Atmosphere {
	return Atmosphere{SunDir: core.V3(-1, -0.6, -0.2), Sun: [3]float32{2, 2, 2}, Ambient: [3]float32{0.1, 0.1, 0.1},
		Zenith: [3]float32{0.05, 0.10, 0.40}, Horizon: [3]float32{0.6, 0.4, 0.2}}
}

// frame draws one frame of the scene (a mirror floor, a red wall, a roof
// and a lamp) through post into the rig's target.
func (g *postRig) frame(t *testing.T, post *Post) {
	t.Helper()
	w, h := post.Size()
	r3 := g.r3
	r3.SetFrameSettings(g.fs)
	r3.SetRenderSize(w, h)
	// As View3D connects the two.
	var bounce *gpu.TextureView
	if g.fs.TracedBounce {
		bounce = post.BounceView()
	}
	r3.setPostViews(bounce, post.SheenView())
	floor := core.Mat4Translate(core.V3(0, -0.5, 0)).Mul(core.Mat4Scale(core.V3(60, 1, 60)))
	wall := core.Mat4Translate(core.V3(-3.5, 2, 0)).Mul(core.Mat4Scale(core.V3(1, 4, 8)))
	roof := core.Mat4Translate(core.V3(2, 4, 0)).Mul(core.Mat4Scale(core.V3(6, 0.3, 8)))
	lamp := core.Mat4Translate(core.V3(1.5, 1, 1)).Mul(core.Mat4Scale(core.V3(0.5, 0.5, 0.5)))
	r3.SetTraceScene([]TraceInstance{
		{Model: floor, Color: [3]float32{0.5, 0.5, 0.5}},
		{Model: wall, Color: [3]float32{0.9, 0.05, 0.05}},
		{Model: roof, Color: [3]float32{0.8, 0.8, 0.8}},
	})
	eye := core.V3(1, 2.2, 9)
	at := core.V3(0, 1, 0)
	if g.turn {
		at.X += 0.6 * float32(g.n%4) // a few degrees a frame, and back
	}
	proj := core.Mat4Perspective(0.9, float32(w)/float32(h), 0.1, 200)
	view := core.Mat4LookAt(eye, at, core.V3(0, 1, 0))
	post.Projection, post.View = proj, view
	sun := post.Atmosphere.SunDir
	if sun == (core.Vec3{}) {
		sun = core.V3(-1, -0.6, -0.2)
	}
	r3.Begin(proj.Mul(view), sun, eye)
	r3.DrawMaterial(r3.CubeMesh(), floor, &Material{Color: RGBA{R: 0.5, G: 0.5, B: 0.5, A: 1}, Roughness: 0.05, Metallic: 1})
	r3.DrawMaterial(r3.CubeMesh(), wall, &Material{Color: RGBA{R: 0.9, G: 0.05, B: 0.05, A: 1}, Roughness: 1})
	r3.DrawMaterial(r3.CubeMesh(), roof, &Material{Color: RGBA{R: 0.8, G: 0.8, B: 0.8, A: 1}, Roughness: 1})
	r3.DrawMaterial(r3.CubeMesh(), lamp, &Material{Color: RGBA{R: 1, G: 0.8, B: 0.5, A: 1}, Unlit: true, Emission: 20})
	post.UseShadow(r3)
	enc := g.dev.CreateCommandEncoder()
	if err := r3.Render(enc, post.SceneView(), post.DepthView(), gpu.Color{R: 0.01, G: 0.012, B: 0.02, A: 1}); err != nil {
		t.Fatal(err)
	}
	post.Render(enc, g.tview)
	g.q.Submit(enc.Finish())
	g.n++
}

// detach takes a Post's views out of the renderer, before the Post is
// released.
func (g *postRig) detach() { g.r3.setPostViews(nil, nil) }

func (g *postRig) read(t *testing.T) []byte {
	t.Helper()
	pix, err := g.dev.ReadTexture(g.q, g.target, g.tw, g.th)
	if err != nil {
		t.Fatal(err)
	}
	return pix
}

// postEffect is one switch of Post's (or of the renderer's, for the passes
// Post runs for it): on turns it on over a look with everything off.
type postEffect struct {
	name string
	on   func(p *Post, g *postRig)
	// near is how far the picture may be, as a mean difference in 1/255,
	// from that of a Post with the effect on from the start: 0 (to the bit)
	// but for the effects that remember earlier frames or draw new noise
	// each frame they run, whose picture depends on how long they have
	// been on.
	near float64
	// turn: on turns the camera too (the effect shows only in motion).
	turn bool
}

// postOff is the look with every optional effect off, and the rig's
// renderer with no traced term.
func postOff(p *Post, g *postRig) {
	p.Settings = postMinimal()
	p.Atmosphere = postRigAir()
	g.fs = postRigFrame()
	g.turn = false
}

var postEffects = []postEffect{
	{name: "ambient occlusion", on: func(p *Post, _ *postRig) { p.Settings.AO, p.Settings.AORadius = 0.75, 1.4 }},
	{name: "bloom", on: func(p *Post, _ *postRig) { p.Settings.Bloom, p.Settings.BloomSpread = 0.3, 0.6 }},
	{name: "lens", on: func(p *Post, _ *postRig) { p.Settings.LensStreak = 0.8 }},
	{name: "auto exposure", on: func(p *Post, _ *postRig) { p.Settings.AutoExposure = 1 }, near: 0.5},
	{name: "temporal", on: func(p *Post, g *postRig) { p.Settings.Temporal = 0.9; g.turn = true }, near: 0.5, turn: true},
	{name: "taa", on: func(p *Post, _ *postRig) { p.Settings.TAA = true }, near: 0.5},
	{name: "motion blur", on: func(p *Post, g *postRig) { p.Settings.MotionBlur = 1; g.turn = true }, turn: true},
	{name: "sky", on: func(p *Post, _ *postRig) { p.Atmosphere.Sky = true }},
	{name: "shafts", on: func(p *Post, _ *postRig) { p.Atmosphere.Shafts = 0.02 }},
	{name: "traced shafts", on: func(p *Post, g *postRig) { p.Atmosphere.Shafts = 0.02; g.fs.TracedHaze = true }},
	{name: "clouds", on: func(p *Post, _ *postRig) {
		p.Atmosphere.Sky = true
		p.Atmosphere.Clouds = Clouds{Coverage: 0.5, Kind: 1}
	}, near: 1},
	{name: "reflections", on: func(_ *Post, g *postRig) { g.fs.SkyReflection, g.fs.SceneReflection = 1, 1 }},
	{name: "traced reflections", on: func(_ *Post, g *postRig) {
		g.fs.SkyReflection, g.fs.SceneReflection, g.fs.TracedReflections = 1, 1, true
	}},
	{name: "traced bounce", on: func(_ *Post, g *postRig) { g.fs.TracedShadows, g.fs.TracedBounce = true, true }, near: 4},
	{name: "sheen trace", on: func(_ *Post, g *postRig) {
		g.fs.SkyReflection, g.fs.SkySheen, g.fs.SkySheenTrace = 1, 1, 30
	}},
}

// TestPostTargetBytes measures what a Post holds at 1920×1080 by the
// device's own count (Device.AllocatedBytes): with everything off, with the
// default look, and with each effect on alone; and what it held when Resize
// made every target (postEager). The renderer is warmed with a first Post
// of the same look, so the count is the second Post's alone.
func TestPostTargetBytes(t *testing.T) {
	const w, h = 1920, 1080
	g := newPostRig(t, 64, 36)
	defer g.release()
	defer func() { postEager = false }()
	errs := gpu.ErrorCount()
	measure := func(eager bool, tune func(p *Post, g *postRig)) (resized, drawn int64) {
		postEager = eager
		var posts [2]*Post
		var base int64
		for i := range posts {
			p, err := NewPost(g.dev, g.q, gpu.FormatRGBA8Unorm)
			if err != nil {
				t.Fatal(err)
			}
			posts[i] = p
			g.n = 0
			tune(p, g)
			if i == 1 {
				base = g.dev.AllocatedBytes()
			}
			p.Resize(w, h)
			if i == 1 {
				resized = g.dev.AllocatedBytes() - base
			}
			for f := 0; f < 3; f++ {
				tune(p, g)
				g.frame(t, p)
			}
		}
		drawn = g.dev.AllocatedBytes() - base
		g.detach()
		for _, p := range posts {
			p.Release()
		}
		return resized, drawn
	}
	type row struct {
		name                  string
		before, resized, held int64
	}
	var rows []row
	add := func(name string, tune func(p *Post, g *postRig)) {
		_, before := measure(true, tune)
		r, d := measure(false, tune)
		rows = append(rows, row{name, before, r, d})
	}
	add("everything off", postOff)
	add("defaults", func(p *Post, g *postRig) { postOff(p, g); p.Settings = DefaultPostSettings() })
	for _, e := range postEffects {
		add(e.name+" alone", func(p *Post, g *postRig) { postOff(p, g); e.on(p, g) })
	}
	add("everything on", func(p *Post, g *postRig) {
		postOff(p, g)
		p.Settings = DefaultPostSettings()
		for _, e := range postEffects {
			e.on(p, g)
		}
	})
	if n := gpu.ErrorCount(); n != errs {
		t.Fatalf("%d GPU errors", n-errs)
	}
	var b strings.Builder
	mb := func(n int64) float64 { return float64(n) / (1 << 20) }
	fmt.Fprintf(&b, "Post at %d×%d, MiB held after three frames with every target made by Resize (as before), and with targets made on first use after Resize and after three frames:\n%-26s %8s %8s %8s\n", w, h, "", "before", "Resize", "frames")
	for _, r := range rows {
		fmt.Fprintf(&b, "%-26s %8.1f %8.1f %8.1f\n", r.name, mb(r.before), mb(r.resized), mb(r.held))
	}
	t.Log(b.String())
	off, def, all := rows[0], rows[1], rows[len(rows)-1]
	// Everything off: the scene (8 bytes a pixel), its depth (4) and the
	// display-space picture (4), and small change.
	if most := int64(w*h*16 + 1<<20); off.held > most {
		t.Errorf("with everything off Post holds %d bytes, want at most %d", off.held, most)
	}
	if off.held >= def.held || def.held >= all.held {
		t.Errorf("a look with less on should hold less: %d off, %d defaults, %d everything", off.held, def.held, all.held)
	}
	for _, r := range rows {
		if r.held > r.before {
			t.Errorf("%s: %d bytes held, more than the %d with every target made by Resize", r.name, r.held, r.before)
		}
		if r.resized != off.resized {
			t.Errorf("%s: Resize alone allocated %d bytes, want the %d of any look", r.name, r.resized, off.resized)
		}
	}
}

// postToggleOn is the frames of TestPostTogglesEffects with the effect on:
// off, on, off, on over a Resize (before frame postToggleResize), off, on.
func postToggleOn(i int) bool { return !(i < 2 || i == 5 || i == 6 || i == 13 || i == 14) }

const (
	postToggleFrames = 24
	postToggleResize = 10
)

// postToggleRun draws the frames with effect e toggled (or on throughout,
// with always) and returns every frame's picture.
func postToggleRun(t *testing.T, e postEffect, eager, always bool) [][]byte {
	t.Helper()
	postEager = eager
	defer func() { postEager = false }()
	g := newPostRig(t, 192, 120)
	defer g.release()
	post, err := NewPost(g.dev, g.q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer post.Release()
	defer g.detach()
	errs := gpu.ErrorCount()
	post.Resize(192, 120)
	var out [][]byte
	for i := 0; i < postToggleFrames; i++ {
		if i == postToggleResize {
			post.Resize(160, 100)
		}
		postOff(post, g)
		if always || postToggleOn(i) {
			e.on(post, g)
		}
		g.frame(t, post)
		out = append(out, g.read(t))
	}
	if err := post.CloudsError(); err != nil {
		t.Fatal(err)
	}
	if n := gpu.ErrorCount(); n != errs {
		t.Fatalf("%s: %d GPU errors", e.name, n-errs)
	}
	return out
}

// An effect whose targets are made on first use can be turned on and off
// at any frame, and over a Resize: every frame is, to the bit, the frame of
// a Post that made every target in Resize, and the last is the picture of a
// Post that had the effect on from the start (to the bit, but for the
// effects that remember earlier frames, which are held near it).
func TestPostTogglesEffects(t *testing.T) {
	long(t)
	none, noneTurned := postToggleNone(t)
	for _, e := range append(postEffects[:len(postEffects):len(postEffects)], postEverything()) {
		postToggleHeld(t, e, none, noneTurned)
	}
}

// The short of TestPostTogglesEffects, which is long (every effect by
// itself, three runs each): all of them toggled at once, for what they
// share, held as each is there.
func TestPostTogglesEverything(t *testing.T) {
	none, noneTurned := postToggleNone(t)
	postToggleHeld(t, postEverything(), none, noneTurned)
}

// postToggleNone is the last frame of postToggleRun with no effect on,
// the camera still and turning.
func postToggleNone(t *testing.T) (none, noneTurned []byte) {
	t.Helper()
	last := postToggleFrames - 1
	none = postToggleRun(t, postEffect{name: "none", on: func(*Post, *postRig) {}}, false, false)[last]
	noneTurned = postToggleRun(t, postEffect{name: "none", on: func(_ *Post, g *postRig) { g.turn = true }}, false, false)[last]
	return none, noneTurned
}

// postEverything is every effect of postEffects at once.
func postEverything() postEffect {
	return postEffect{name: "everything", near: 8, turn: true, on: func(p *Post, g *postRig) {
		for _, e := range postEffects {
			e.on(p, g)
		}
	}}
}

// postToggleHeld toggles effect e (postToggleRun) and holds the frames to
// what TestPostTogglesEffects says of them; none and noneTurned are
// postToggleNone's.
func postToggleHeld(t *testing.T, e postEffect, none, noneTurned []byte) {
	t.Helper()
	diff := func(a, b []byte) (worst int, mean float64) {
		sum := 0
		for i := range a {
			d := int(a[i]) - int(b[i])
			d = max(d, -d)
			worst = max(worst, d)
			sum += d
		}
		return worst, float64(sum) / float64(len(a))
	}
	last := postToggleFrames - 1
	lazy := postToggleRun(t, e, false, false)
	eager := postToggleRun(t, e, true, false)
	always := postToggleRun(t, e, false, true)
	for i := range lazy {
		if worst, _ := diff(lazy[i], eager[i]); worst != 0 {
			t.Errorf("%s: frame %d differs by up to %d/255 from a Post with every target made by Resize", e.name, i, worst)
			break
		}
	}
	worst, mean := diff(lazy[last], always[last])
	off := none
	if e.turn {
		off = noneTurned
	}
	moved, _ := diff(lazy[last], off)
	t.Logf("%s: the last frame differs from one with the effect always on by up to %d/255 (mean %.3f); the effect changes the picture by up to %d/255", e.name, worst, mean, moved)
	if mean > e.near || (e.near == 0 && worst != 0) {
		t.Errorf("%s: the last frame is not the picture of a Post with the effect on from the start: it differs by up to %d/255, mean %.3f (allowed: %.1f)", e.name, worst, mean, e.near)
	}
	if moved == 0 {
		t.Errorf("%s: the effect does not change the picture: nothing was tested", e.name)
	}
}
