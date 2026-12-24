//go:build !js

package render

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// The probes on the GPU (roadmap G3-16): the material shader against the
// CPU reading (ProbeSet.Light) and against the reference tracer.

// probeRoomBake bakes probeTestRoom once for the tests that draw it.
var probeRoomBake = sync.OnceValues(func() (*ProbeSet, ProbeBakeStats) {
	scene, vols, bake := probeTestRoom()
	set, st, err := BakeProbes(scene, vols, bake)
	if err != nil {
		panic(err)
	}
	return set, st
})

// probeHalf is the 16-bit float at b.
func probeHalf(b []byte) float64 {
	h := binary.LittleEndian.Uint16(b)
	sign, exp, man := 1.0, int(h>>10)&31, float64(h&1023)
	if h&0x8000 != 0 {
		sign = -1
	}
	switch exp {
	case 0:
		return sign * math.Ldexp(man, -24)
	case 31:
		return sign * math.Inf(1)
	}
	return sign * math.Ldexp(1024+man, exp-25)
}

// A bake holds the first bounce of the sun's light, so where the indirect
// light is baked FrameSettings.TracedBounce adds nothing more, and where
// it is not the traced bounce is there as before (the first round's review
// found the two added together inside a volume). TestTracedBounce's scene,
// a red wall in the sun and the shaded floor at its foot, with a probe
// volume over one end of that floor: three places along the wall's foot
// are read with the bounce off, with it on, and with it on and no probes.
func TestProbeBounceOnce(t *testing.T) {
	const w, h = 320, 320
	// One probe, the frame's ambient light in every direction: the volume
	// by itself changes nothing in the picture, so what differs between
	// the two halves is the bounce alone.
	amb := [3]float32{0.03, 0.03, 0.03}
	set := &ProbeSet{Volumes: []ProbeVolume{{Min: core.V3(-3, -1, 3), Max: core.V3(3, 3, 10), Counts: [3]int{1, 1, 1},
		FadeMin: core.V3(0.1, 0.1, 2), FadeMax: core.V3(0.1, 0.1, 0.1), Probes: []Probe{{amb, amb, amb, amb, amb, amb}}}}}
	places := []struct {
		what  string
		z     float32
		share float32 // of the indirect light there, how much is baked
	}{{"inside the volume", 6, 1}, {"halfway across its fade", 2, 0.5}, {"outside it", -6, 0}}
	for _, pl := range places {
		if got := set.Volumes[0].Weight(core.V3(-1.5, 0, pl.z)); got != pl.share {
			t.Fatalf("%s the volume's weight is %v, want %v", pl.what, got, pl.share)
		}
	}
	shot := func(bounce bool, set *ProbeSet) (red [3]float64) {
		dev, q := headlessDevice(t)
		r3, err := New3D(dev, q, gpu.FormatRGBA16Float)
		if err != nil {
			t.Fatal(err)
		}
		defer r3.Release()
		fs := DefaultFrameSettings()
		fs.Tonemap = TonemapHDR
		fs.Sun = RGBA{R: 2, G: 2, B: 2, A: 1}
		fs.Ambient = RGBA{R: amb[0], G: amb[1], B: amb[2], A: 1}
		fs.TracedShadows, fs.TracedBounce, fs.Temporal = true, bounce, true
		r3.SetFrameSettings(fs)
		r3.KeepDepth = true
		if err := r3.SetProbes(set); err != nil {
			t.Fatal(err)
		}
		post, err := NewPost(dev, q, gpu.FormatRGBA8Unorm)
		if err != nil {
			t.Fatal(err)
		}
		defer post.Release()
		s := &post.Settings
		s.AutoExposure, s.Bloom, s.Grain, s.ChromaticAberration, s.Vignette, s.Sharpen, s.AO = 0, 0, 0, 0, 0, 0, 0
		s.FXAA = false
		s.Temporal = 0.9
		post.Resize(w, h)
		r3.SetRenderSize(w, h)
		r3.SetBounceLight(post.BounceView())
		target := dev.CreateRenderTexture(w, h, gpu.FormatRGBA8Unorm)
		tview := target.CreateView()
		defer func() { tview.Release(); target.Release() }()
		floor := core.Mat4Translate(core.V3(0, -0.5, 0)).Mul(core.Mat4Scale(core.V3(60, 1, 60)))
		wall := core.Mat4Translate(core.V3(-3.5, 5, 0)).Mul(core.Mat4Scale(core.V3(1, 10, 20)))
		roof := core.Mat4Translate(core.V3(8, 6, 0)).Mul(core.Mat4Scale(core.V3(10, 0.3, 20)))
		r3.SetTraceScene([]TraceInstance{
			{Model: floor, Color: [3]float32{0.8, 0.8, 0.8}},
			{Model: wall, Color: [3]float32{0.9, 0.05, 0.05}},
			{Model: roof, Color: [3]float32{0.8, 0.8, 0.8}},
		})
		// From over the middle of the wall's length, so that the two halves
		// of the floor at its foot are seen alike.
		eye := core.V3(22, 9, 0)
		proj := core.Mat4Perspective(0.7, 1, 0.5, 200)
		view := core.Mat4LookAt(eye, core.V3(-1.5, 0, 0), core.V3(0, 1, 0))
		vp := proj.Mul(view)
		sun := core.V3(-1, -0.45, 0)
		post.Projection, post.View = proj, view
		post.Atmosphere = Atmosphere{SunDir: sun, Sun: [3]float32{2, 2, 2}, Ambient: amb}
		grey := &Material{Color: RGBA{R: 0.8, G: 0.8, B: 0.8, A: 1}, Roughness: 1}
		redM := &Material{Color: RGBA{R: 0.9, G: 0.05, B: 0.05, A: 1}, Roughness: 1}
		for i := 0; i < 16; i++ {
			r3.Begin(vp, sun, eye)
			r3.DrawMaterial(r3.CubeMesh(), floor, grey)
			r3.DrawMaterial(r3.CubeMesh(), wall, redM)
			r3.DrawMaterial(r3.CubeMesh(), roof, grey)
			post.UseShadow(r3)
			enc := dev.CreateCommandEncoder()
			if err := r3.Render(enc, post.SceneView(), post.DepthView(), gpu.Color{A: 1}); err != nil {
				t.Fatal(err)
			}
			post.Render(enc, tview)
			q.Submit(enc.Finish())
		}
		pix, err := dev.ReadTexture(q, target, w, h)
		if err != nil {
			t.Fatal(err)
		}
		for i, pl := range places {
			c := vp.MulVec4(core.V4(-1.5, 0, pl.z, 1))
			px, py := int((c.X/c.W*0.5+0.5)*w), int((0.5-c.Y/c.W*0.5)*h)
			n := 0.0
			for dy := -4; dy <= 4; dy++ {
				for dx := -4; dx <= 4; dx++ {
					red[i], n = red[i]+float64(pix[((py+dy)*w+px+dx)*4]), n+1
				}
			}
			red[i] /= n
		}
		return red
	}
	plain, bounced, free := shot(false, set), shot(true, set), shot(true, nil)
	t.Logf("the red of the shaded floor at the wall's foot, of 255: without the traced bounce, with it, and with it and no probes")
	for i, pl := range places {
		t.Logf("  %-24s %6.2f %6.2f %6.2f", pl.what, plain[i], bounced[i], free[i])
		// What the bounce adds with no probes, and with them.
		whole, rise := free[i]-plain[i], bounced[i]-plain[i]
		if whole < 5 {
			t.Errorf("%s the traced bounce raises the red by %.2f of 255 with no probes; the place is to show it by 5 or more", pl.what, whole)
		}
		switch pl.share {
		case 1:
			if math.Abs(rise) > 0.25 {
				t.Errorf("%s the traced bounce raises the red by %.2f of 255 (%.2f with no probes): the bake's bounce is counted a second time", pl.what, rise, whole)
			}
		case 0:
			if math.Abs(rise-whole) > 0.25 {
				t.Errorf("%s the traced bounce raises the red by %.2f of 255, and by %.2f with no probes: it is to be as it was", pl.what, rise, whole)
			}
		default:
			// Through the camera's tone curve, which bends: half the
			// light is 0.5 to 0.7 of the rise here.
			if rise < 0.4*whole || rise > 0.75*whole {
				t.Errorf("%s the traced bounce raises the red by %.2f of 255; want about half of the %.2f it adds with no probes", pl.what, rise, whole)
			}
		}
	}
}

// probeHalfUlp is the spacing of 16-bit floats at v: a pixel read back is
// within half of it of what was written.
func probeHalfUlp(v float64) float64 {
	_, e := math.Frexp(math.Abs(v)) // |v| = f·2^e, f in [0.5, 1)
	return math.Ldexp(1, max(e-11, -24))
}

// probeView is a renderer drawing to a 16-bit float target, whose pixels
// read back as linear radiance.
type probeView struct {
	t           *testing.T
	dev         *gpu.Device
	q           *gpu.Queue
	r3          *Renderer3D
	w, h        int
	target      *gpu.Texture
	view, dview *gpu.TextureView
	mats        map[[3]float32]*Material
	timer       *PassTimer
	frame       int
}

func newProbeView(t *testing.T, w, h int) *probeView {
	t.Helper()
	dev, q := headlessDevice(t)
	r3, err := New3D(dev, q, gpu.FormatRGBA16Float)
	if err != nil {
		t.Fatal(err)
	}
	v := &probeView{t: t, dev: dev, q: q, r3: r3, w: w, h: h, mats: map[[3]float32]*Material{}}
	v.target = dev.CreateRenderTexture(w, h, gpu.FormatRGBA16Float)
	v.view = v.target.CreateView()
	depth := dev.CreateDepthTexture(w, h)
	v.dview = depth.CreateView()
	t.Cleanup(func() {
		for _, m := range v.mats {
			m.Release()
		}
		v.dview.Release()
		depth.Release()
		v.view.Release()
		v.target.Release()
		r3.Release()
	})
	return v
}

// draw queues the trace scene's boxes as matt material draws in their
// colours and renders the frame.
func (v *probeView) draw(scene []TraceInstance, vp core.Mat4, sunDir, eye core.Vec3) {
	v.t.Helper()
	v.r3.Begin(vp, sunDir, eye)
	for _, in := range scene {
		m := v.mats[in.Color]
		if m == nil {
			m = &Material{Color: RGBA{R: in.Color[0], G: in.Color[1], B: in.Color[2], A: 1}, Roughness: 1}
			v.mats[in.Color] = m
		}
		v.r3.DrawMaterial(v.r3.CubeMesh(), in.Model, m)
	}
	enc := v.dev.CreateCommandEncoder()
	v.timer.Begin(enc, v.frame)
	if err := v.r3.Render(enc, v.view, v.dview, gpu.Color{A: 1}); err != nil {
		v.t.Fatal(err)
	}
	v.timer.End(enc)
	v.q.Submit(enc.Finish())
	v.frame++
}

// read returns the target's pixels as linear radiance, three numbers a pixel.
func (v *probeView) read() []float64 {
	v.t.Helper()
	pix, err := v.dev.ReadTexture(v.q, v.target, v.w, v.h)
	if err != nil {
		v.t.Fatal(err)
	}
	return probeRadiance(v.t, pix, v.w, v.h)
}

func probeRadiance(t *testing.T, pix []byte, w, h int) []float64 {
	t.Helper()
	if len(pix) != w*h*8 {
		t.Fatalf("a readback of %d bytes, want %d by %d 16-bit float RGBA", len(pix), w, h)
	}
	out := make([]float64, w*h*3)
	for i := 0; i < w*h; i++ {
		for c := 0; c < 3; c++ {
			out[i*3+c] = probeHalf(pix[i*8+c*2:])
		}
	}
	return out
}

// probePatch is the mean radiance of the pixels within rx and ry of where
// a world point shows.
func probePatch(t *testing.T, rad []float64, w, h int, vp core.Mat4, world core.Vec3, rx, ry int) [3]float64 {
	t.Helper()
	c := vp.MulVec4(core.V4(world.X, world.Y, world.Z, 1))
	x, y := int((c.X/c.W*0.5+0.5)*float32(w)), int((0.5-c.Y/c.W*0.5)*float32(h))
	if c.W <= 0 || x-rx < 0 || x+rx >= w || y-ry < 0 || y+ry >= h {
		t.Fatalf("the point %v is not in the picture (%d, %d)", world, x, y)
	}
	var sum [3]float64
	n := 0.0
	for py := y - ry; py <= y+ry; py++ {
		for px := x - rx; px <= x+rx; px++ {
			for k := 0; k < 3; k++ {
				sum[k] += rad[(py*w+px)*3+k]
			}
			n++
		}
	}
	return [3]float64{sum[0] / n, sum[1] / n, sum[2] / n}
}

func probeLum(c [3]float64) float64 { return 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2] }

// The room's camera: from its south-east corner toward the north-west one.
func probeRoomCamera(w, h int) (proj, view core.Mat4, eye core.Vec3) {
	eye = core.V3(3.4, 1.7, 2.5)
	return core.Mat4Perspective(1.15, float32(w)/float32(h), 0.1, 100),
		core.Mat4LookAt(eye, core.V3(-3.4, 0.7, -2.6), core.V3(0, 1, 0)), eye
}

// What the room's pictures are measured at: places the sun does not reach
// (but one), away from the corners, where a probe a metre off cannot know
// how the wall beside it closes the view.
var probeRoomPlaces = []struct {
	name   string
	at     core.Vec3
	direct bool
}{
	{"the floor in shade by the red wall", core.V3(-3.1, 0, -2.2), false},
	{"the floor in shade across the room", core.V3(-2, 0, 1.2), false},
	{"the west wall", core.V3(-4, 1.4, 0.3), false},
	{"the red wall above the sun's patch", core.V3(-1.5, 2.2, -3), false},
	{"the ceiling", core.V3(-1, 3, -0.5), false},
	{"the sunlit floor", core.V3(1, 0, -1.8), true},
}

// probeRoomSettings lights the room's raster picture as the bake and the
// reference tracer do: the sun through traced shadows, no ambient term of
// the frame's own, linear radiance out.
func probeRoomSettings(bake ProbeBake) FrameSettings {
	fs := DefaultFrameSettings()
	fs.Tonemap, fs.Exposure = TonemapHDR, 1
	fs.Ambient = RGBA{A: 1}
	fs.Sun = RGBA{R: bake.Sun[0], G: bake.Sun[1], B: bake.Sun[2], A: 1}
	fs.TracedShadows = true
	return fs
}

// Indoors (acceptance: "reference scenes include indirect contribution
// indoors"): in the room lit through its doorway, the surfaces the sun
// does not reach are black without the probes and lit with them, and the
// grey floor in shade beside the sunlit red wall takes that wall's colour.
// The shader's light there is the CPU reading's.
func TestProbeIndirectIndoors(t *testing.T) {
	const w, h = 160, 120
	scene, _, bake := probeTestRoom()
	set, st := probeRoomBake()
	v := newProbeView(t, w, h)
	v.r3.SetTraceScene(scene)
	v.r3.SetFrameSettings(probeRoomSettings(bake))
	proj, view, eye := probeRoomCamera(w, h)
	vp := proj.Mul(view)
	v.draw(scene, vp, bake.SunDir, eye)
	without := v.read()
	if err := v.r3.SetProbes(set); err != nil {
		t.Fatal(err)
	}
	if got := v.r3.ProbeStats(); got != (ProbeStats{Volumes: 1, Probes: 144, Bytes: st.Bytes}) {
		t.Errorf("the renderer holds %+v", got)
	}
	v.draw(scene, vp, bake.SunDir, eye)
	with := v.read()
	normals := map[string]core.Vec3{"floor": core.V3(0, 1, 0), "west": core.V3(1, 0, 0), "red": core.V3(0, 0, 1), "ceiling": core.V3(0, -1, 0)}
	for _, pl := range probeRoomPlaces {
		a, b := probePatch(t, without, w, h, vp, pl.at, 3, 2), probePatch(t, with, w, h, vp, pl.at, 3, 2)
		t.Logf("%-36s without probes %.4f %.4f %.4f, with %.4f %.4f %.4f", pl.name, a[0], a[1], a[2], b[0], b[1], b[2])
		if pl.direct {
			if probeLum(a) < 0.1 || probeLum(b) < probeLum(a) {
				t.Errorf("%s: %.4f without probes and %.4f with: want the sun's light, and more with what bounces", pl.name, probeLum(a), probeLum(b))
			}
			continue
		}
		if probeLum(a) > 1e-4 {
			t.Errorf("%s is lit without probes (%.5f): the place is to be in shade, under no ambient light", pl.name, probeLum(a))
		}
		if probeLum(b) < 0.002 {
			t.Errorf("%s takes no indirect light with the probes: %.5f", pl.name, probeLum(b))
		}
		// The shader against the CPU reading at the patch's middle.
		n := normals["floor"]
		albedo := [3]float32{0.6, 0.6, 0.6}
		switch {
		case pl.at.X == -4:
			n = normals["west"]
		case pl.at.Z == -3:
			n, albedo = normals["red"], [3]float32{0.8, 0.08, 0.06}
		case pl.at.Y == 3:
			n = normals["ceiling"]
		}
		want := set.Light(pl.at, n, [3]float32{})
		for c := 0; c < 3; c++ {
			wc := float64(want[c] * albedo[c])
			if math.Abs(b[c]-wc) > 0.04*wc+2e-4 {
				t.Errorf("%s, channel %d: the shader gives %.5f, ProbeSet.Light times the surface's colour %.5f", pl.name, c, b[c], wc)
			}
		}
	}
	floor := probePatch(t, with, w, h, vp, probeRoomPlaces[0].at, 3, 2)
	across := probePatch(t, with, w, h, vp, probeRoomPlaces[1].at, 3, 2)
	if floor[0] < 1.3*floor[1] {
		t.Errorf("the grey floor in shade by the sunlit red wall is %.4f %.4f %.4f: want the wall's red on it", floor[0], floor[1], floor[2])
	}
	if across[0]/across[1] > 0.9*floor[0]/floor[1] {
		t.Errorf("the floor across the room is as red (%.2f) as the floor by the wall (%.2f)", across[0]/across[1], floor[0]/floor[1])
	}
}

// Against the reference tracer (PathTracer, whose material model is the
// bake's: matt shapes in their plain colour under the sun and the sky): the
// same room from the same camera, the rasterised picture with the probes
// beside the path-traced mean, as linear radiance at the places of
// probeRoomPlaces. The bake's three lit surfaces a path are the tracer's
// four (its first is the one seen). The error is what the probes cost:
// probes a metre apart, nothing between a probe and the surface it lights,
// and the bake's own noise.
//
// The reference is the mean of 48 frames and no more: PathTracer keeps its
// mean in 16-bit floats, and past about a hundred frames the mean loses
// light to their rounding (this room's shade reads 0.0087 after 32 frames,
// 0.0082 after 256 and 0.0064 after 2048; see TODO.md). So the picture is
// 320 by 240 and each place a patch of 21 by 15 pixels: 15,000 paths a
// place.
func TestProbeAgainstPathTracer(t *testing.T) {
	const w, h = 320, 240
	const frames = 48
	const rx, ry = 10, 7
	// The tolerances asserted: every place in shade within shadeTol of the
	// tracer's luminance, their mean error within meanTol, and the sunlit
	// floor (the sun's direct light, which the probes only add to) within
	// litTol. Where each comes from (2026-12-24; they were 0.30, 0.18 and
	// 0.05, stated without a reason):
	//
	// What is measured here is the probes against the tracer: 19.9% at the
	// worst place (the red wall above the sun's patch), 9.0% on average,
	// 0.1% on the sunlit floor, the same in every run on one machine (the
	// bake and the tracer's 48 frames are both deterministic). Neither side
	// is the truth. The first round's review measured both against probes
	// of 8192 rays baked on the surface under every third pixel of each
	// patch (TestReviewG316ReferenceTruth): the room's probes are off that
	// by 8.0% on average and 16.8% at worst, the tracer's 48-frame mean by
	// 4.1% and 7.8%. So with every error pulling the same way the two
	// would be 12.1% apart on average and 24.6% at one place.
	//
	//	meanTol 0.14: those 12.1%, and two points for a GPU that rounds
	//	  the tracer's 16-bit float mean another way.
	//	shadeTol 0.26: those 24.6%, and the same.
	//	litTol 0.05: the indirect light is a ninth of what this patch
	//	  sends back (11%, logged below), so 5% is under half of it: the
	//	  probes' share lost, or half as much again, fails.
	//
	// What they are for: a bake that drops its last bounce reads 19.7% on
	// average, 30% on the floor by the red wall and 35% on the red wall
	// (the review's mutant, run again): refused by 5.7 points on the mean
	// and at both places, where 0.18 refused it by 1.7.
	const shadeTol, meanTol, litTol = 0.26, 0.14, 0.05
	scene, _, bake := probeTestRoom()
	set, st := probeRoomBake()
	v := newProbeView(t, w, h)
	v.r3.SetTraceScene(scene)
	v.r3.SetFrameSettings(probeRoomSettings(bake))
	if err := v.r3.SetProbes(set); err != nil {
		t.Fatal(err)
	}
	proj, view, eye := probeRoomCamera(w, h)
	vp := proj.Mul(view)
	v.draw(scene, vp, bake.SunDir, eye)
	raster := v.read()
	if err := v.r3.SetProbes(nil); err != nil {
		t.Fatal(err)
	}
	v.draw(scene, vp, bake.SunDir, eye)
	direct := v.read() // the same picture without the probes: the sun's light alone

	pt, err := NewPathTracer(v.dev, v.q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer pt.Release()
	shown := v.dev.CreateRenderTexture(w, h, gpu.FormatRGBA8Unorm)
	sview := shown.CreateView()
	defer func() { sview.Release(); shown.Release() }()
	pt.Projection, pt.View = proj, view
	pt.SunDir, pt.Sun = bake.SunDir, bake.Sun
	pt.SkyTop, pt.SkyHorizon = bake.SkyTop, bake.SkyHorizon
	pt.Bounces = bake.Bounces + 1
	start := time.Now()
	for i := 0; i < frames; i++ {
		enc := v.dev.CreateCommandEncoder()
		pt.Render(enc, v.r3, sview, w, h)
		v.q.Submit(enc.Finish())
	}
	if pt.Frames() != frames {
		t.Fatalf("the reference is the mean of %d frames, want %d", pt.Frames(), frames)
	}
	pix, err := v.dev.ReadTexture(v.q, pt.acc[pt.cur].tex, w, h)
	if err != nil {
		t.Fatal(err)
	}
	ref := probeRadiance(t, pix, w, h)
	t.Logf("%d probes (%d bytes, baked in %v at %d rays a probe); the reference: %d paths a pixel in %v",
		st.Probes, st.Bytes, st.Time.Round(time.Millisecond), bake.Rays, frames, time.Since(start).Round(time.Millisecond))
	var sum float64
	shaded := 0
	for _, pl := range probeRoomPlaces {
		a, b := probePatch(t, raster, w, h, vp, pl.at, rx, ry), probePatch(t, ref, w, h, vp, pl.at, rx, ry)
		e := math.Abs(probeLum(a)-probeLum(b)) / probeLum(b)
		t.Logf("%-36s probes %.4f %.4f %.4f, reference %.4f %.4f %.4f, luminance %+.1f%%", pl.name, a[0], a[1], a[2], b[0], b[1], b[2], 100*(probeLum(a)-probeLum(b))/probeLum(b))
		if d := probeLum(probePatch(t, direct, w, h, vp, pl.at, rx, ry)); pl.direct != (d > 1e-4) {
			t.Fatalf("%s: the sun's own light on the patch is %.5f", pl.name, d)
		}
		if pl.direct {
			d := probeLum(probePatch(t, direct, w, h, vp, pl.at, rx, ry))
			t.Logf("%-36s of its %.4f the sun's direct light is %.4f and the probes' %.4f (%.0f%%)", pl.name, probeLum(a), d, probeLum(a)-d, 100*(probeLum(a)-d)/probeLum(a))
			if e > litTol {
				t.Errorf("%s: off the reference by %.0f%% (tolerance %.0f%%)", pl.name, 100*e, 100*litTol)
			}
			continue
		}
		sum += e
		shaded++
		if e > shadeTol {
			t.Errorf("%s: off the reference by %.0f%% (tolerance %.0f%%)", pl.name, 100*e, 100*shadeTol)
		}
		// The colour too: red over green within a quarter of the reference's.
		if ra, rb := a[0]/a[1], b[0]/b[1]; math.Abs(ra-rb) > 0.25*rb {
			t.Errorf("%s: red over green is %.2f, the reference's %.2f", pl.name, ra, rb)
		}
	}
	mean := sum / float64(shaded)
	t.Logf("mean error of the %d places in shade: %.1f%% (tolerance %.0f%%, each %.0f%%)", shaded, 100*mean, 100*meanTol, 100*shadeTol)
	if mean > meanTol {
		t.Errorf("the places in shade are off the reference by %.0f%% on average (tolerance %.0f%%)", 100*mean, 100*meanTol)
	}
}

// probeWalkScene is the walk's scene: a room 12 by 3.2 by 8 metres with no
// east wall, on ground that runs on outside; the volume is the room's
// inside and fades over fade metres past the open side.
func probeWalkScene(fade float32) ([]TraceInstance, []ProbeVolume, ProbeBake) {
	grey := [3]float32{0.55, 0.52, 0.5}
	box := func(lo, hi core.Vec3, c [3]float32) TraceInstance {
		return TraceInstance{Model: core.Mat4Translate(lo.Add(hi).Scale(0.5)).Mul(core.Mat4Scale(hi.Sub(lo))), Color: c}
	}
	scene := []TraceInstance{
		box(core.V3(-12, -0.5, -14), core.V3(30, 0, 14), [3]float32{0.42, 0.45, 0.36}),
		box(core.V3(-6.2, 0, -4.2), core.V3(-6, 3.2, 4.2), grey),
		box(core.V3(-6, 0, -4.2), core.V3(6, 3.2, -4), grey),
		box(core.V3(-6, 0, 4), core.V3(6, 3.2, 4.2), grey),
		box(core.V3(-6.2, 3.2, -4.2), core.V3(6.2, 3.4, 4.2), grey),
	}
	vols := []ProbeVolume{{
		Min: core.V3(-6, 0, -4), Max: core.V3(6, 3.2, 4), Counts: [3]int{6, 2, 4},
		FadeMin: core.V3(0.1, 0.1, 0.1), FadeMax: core.V3(fade, 0.1, 0.1),
	}}
	bake := ProbeBake{
		SunDir: core.V3(-0.4, -1, -0.3), Sun: [3]float32{2.6, 2.6, 2.6},
		SkyTop: [3]float32{0.2, 0.34, 0.6}, SkyHorizon: [3]float32{0.5, 0.56, 0.66},
		Rays: 1024, Seed: 7,
	}
	return scene, vols, bake
}

// The walk from indoors to outdoors (acceptance: "a smooth transition
// outdoors"), drawn: the ground along the route from the back of the room
// out through its open side and 8 m on, seen from above with the sun off,
// so a pixel is the ground's colour times its indirect light. Along it
// the shader's light is the CPU reading's; indoors it moves no faster
// than neighbouring probes along the route differ over their spacing;
// across the fade no faster than 1.5/fade of the difference between the
// room's light at its face and the sky's, a metre; and nowhere is there a
// step. The pixels are 16-bit floats: each bound is held with the rounding
// of the two pixels compared added and nothing else (see the loop).
func TestProbeWalkGPU(t *testing.T) {
	const fade = 3
	const w, h = 400, 16 // 20 m of route at 5 cm a pixel
	scene, vols, bake := probeWalkScene(fade)
	set, st, err := BakeProbes(scene, vols, bake)
	if err != nil {
		t.Fatal(err)
	}
	v := newProbeView(t, w, h)
	fs := DefaultFrameSettings()
	fs.Tonemap, fs.Exposure = TonemapHDR, 1
	fs.Ambient = RGBA{A: 1}
	fs.Sun = RGBA{R: 1e-6, G: 1e-6, B: 1e-6, A: 1}
	fs.SkyLight = bake.SkyLight() // the open ground's light under the bake's sky
	v.r3.SetFrameSettings(fs)
	if err := v.r3.SetProbes(set); err != nil {
		t.Fatal(err)
	}
	// Above the route, looking down: x from -6 to 14 across the picture.
	eye := core.V3(4, 20, 0)
	vp := core.Mat4Ortho(-10, 10, -0.4, 0.4, 1, 40).Mul(core.Mat4LookAt(eye, core.V3(4, 0, 0), core.V3(0, 0, -1)))
	ground := scene[:1]
	v.draw(ground, vp, bake.SunDir, eye)
	rad := v.read()
	albedo := ground[0].Color
	sky := bake.SkyLight()
	outdoor := [3]float32{sky.R, sky.G, sky.B}
	up := core.V3(0, 1, 0)
	row := h / 2
	// Where the pixel centres of the middle row are on the ground.
	inv, _ := vp.Inverse()
	at := func(px int) core.Vec3 {
		ndc := core.V4((float32(px)+0.5)/w*2-1, 1-(float32(row)+0.5)/h*2, 0.5, 1)
		p := inv.MulVec4(ndc)
		return core.V3(p.X/p.W, 0, p.Z/p.W)
	}
	if a, b := at(0), at(w-1); math.Abs(float64(a.X)+5.975) > 1e-3 || math.Abs(float64(b.X)-13.975) > 1e-3 {
		t.Fatalf("the picture's row runs from x %.3f to %.3f, want -5.975 to 13.975", a.X, b.X)
	}
	// The bounds: indoors, the largest difference between neighbouring
	// probes along the route over their spacing; across the fade, 1.5/fade
	// of the room's light at its face against the frame's.
	vol := &set.Volumes[0]
	var lattice [3]float64
	cell := float64((vol.Max.X - vol.Min.X) / float32(vol.Counts[0]))
	for k := 0; k < vol.Counts[2]; k++ {
		for j := 0; j < vol.Counts[1]; j++ {
			for i := 0; i+1 < vol.Counts[0]; i++ {
				a, b := vol.Probes[vol.Index(i, j, k)].Ambient(up), vol.Probes[vol.Index(i+1, j, k)].Ambient(up)
				for c := range lattice {
					lattice[c] = max(lattice[c], math.Abs(float64(a[c]-b[c]))/cell)
				}
			}
		}
	}
	edge := set.Light(core.V3(6, 0, 0), up, outdoor)
	// A row of readings, and what each could be off by: a pixel is a 16-bit
	// float, the nearest one to what the shader worked out, so half the
	// spacing of such floats at its value (probeHalfUlp), over the ground's
	// colour.
	got := make([][3]float64, w)
	half := make([][3]float64, w)
	var worstErr float64
	for px := 0; px < w; px++ {
		p := at(px)
		want := set.Light(p, up, outdoor)
		for c := 0; c < 3; c++ {
			raw := rad[(row*w+px)*3+c]
			got[px][c], half[px][c] = raw/float64(albedo[c]), probeHalfUlp(raw)/2/float64(albedo[c])
			wc := float64(want[c])
			worstErr = max(worstErr, math.Abs(got[px][c]-wc)/wc)
			if math.Abs(got[px][c]-wc) > 0.01*wc+1e-4 {
				t.Fatalf("at x %.2f channel %d: the shader's indirect light is %.5f, ProbeSet.Light %.5f", p.X, c, got[px][c], wc)
			}
		}
	}
	// The steps, in the bounds' units, between neighbouring pixels (5 cm)
	// and between pixels eight apart (40 cm). What is allowed over a bound
	// is a five-hundredth of it for the shader's arithmetic against Go's,
	// and what the two pixels compared may have been rounded by, no more:
	// at 5 cm that rounding can be 2% of the light itself a metre (1/1024
	// of it over 0.05 m), which is a large part of a bound where the light
	// is bright beside its slope, so the 40 cm reading, an eighth as
	// coarse, is held too. (A slope from one pixel to another is no more
	// than the steepest metre between them, so either is held to the same
	// bound.)
	var worstIn, worstFade, worstOver [2]float64 // by the distance compared: 1 pixel, 8
	var allowed [2]float64                       // the rounding allowed at most, over its bound
	for di, dpx := range []int{1, 8} {
		for px := dpx; px < w; px++ {
			x0, x1 := at(px-dpx).X, at(px).X
			dist := float64(x1 - x0)
			for c := 0; c < 3; c++ {
				fadeBound := 1.5 / fade * math.Abs(float64(edge[c]-outdoor[c]))
				bound, where := lattice[c], "indoors"
				switch {
				case x0 >= 6:
					bound, where = fadeBound, "across the fade"
				case x1 >= 6:
					bound, where = max(lattice[c], fadeBound), "at the open side"
				}
				step := math.Abs(got[px][c]-got[px-dpx][c]) / dist
				round := (half[px][c] + half[px-dpx][c]) / dist
				allowed[di] = max(allowed[di], round/bound)
				if x1 < 6 {
					worstIn[di] = max(worstIn[di], step/bound)
				} else {
					worstFade[di] = max(worstFade[di], step/bound)
				}
				worstOver[di] = max(worstOver[di], (step-round)/bound)
				if step > bound*1.002+round {
					t.Errorf("%s at x %.2f channel %d the light moves %.5f a metre over %.0f cm; the bound is %.5f and the pixels' rounding %.5f", where, x1, c, step, 100*dist, bound, round)
				}
			}
		}
	}
	in, door, out := set.Light(core.V3(-4, 0, 0), up, outdoor), edge, set.Light(core.V3(12, 0, 0), up, outdoor)
	t.Logf("%d probes (%d bytes) baked in %v; the ground's indirect light: back of the room %.3f %.3f %.3f, at the open side %.3f %.3f %.3f, outdoors %.3f %.3f %.3f",
		st.Probes, st.Bytes, st.Time.Round(time.Millisecond), in[0], in[1], in[2], door[0], door[1], door[2], out[0], out[1], out[2])
	t.Logf("shader against ProbeSet.Light: off by at most %.2f%%", 100*worstErr)
	for di, cm := range []int{5, 40} {
		t.Logf("over %2d cm: the steepest step indoors reads %.3f of the probes' bound, across the %d m fade %.3f of 1.5/fade; less the rounding of the two pixels compared, at most %.3f of a bound (that rounding is allowed for, and is up to %.3f of a bound here)",
			cm, worstIn[di], fade, worstFade[di], worstOver[di], allowed[di])
	}
	if out != outdoor {
		t.Errorf("8 m past the room the light is %v, want the frame's own %v", out, outdoor)
	}
	if !(probeLumF(in) < probeLumF(out)) {
		t.Errorf("the back of the room (%v) is not darker than outdoors (%v)", in, out)
	}
}

// The volume's record at its limits (probegpu.go packs a volume's three
// counts and its first probe into 16 bits each): a lattice of 4096 probes
// in a row along x, then one of 2000 along y beside one of 2096 along z
// whose first probe is the 2000th. A floor through each, from above: every
// pixel is ProbeSet.Light at its own point.
func TestProbeRecordLimits(t *testing.T) {
	const w, h = 320, 80
	v := newProbeView(t, w, h)
	fs := DefaultFrameSettings()
	fs.Tonemap, fs.Exposure = TonemapHDR, 1
	fs.Ambient = RGBA{R: 0.30, G: 0.36, B: 0.45, A: 1}
	fs.Sun = RGBA{R: 1e-6, G: 1e-6, B: 1e-6, A: 1}
	v.r3.SetFrameSettings(fs)
	outdoor := [3]float32{0.30, 0.36, 0.45}
	albedo := [3]float32{0.5, 0.6, 0.7}
	floor := []TraceInstance{{Model: core.Mat4Translate(core.V3(0, 0.74, 0)).Mul(core.Mat4Scale(core.V3(40, 0.02, 40))), Color: albedo}}
	eye := core.V3(0, 20, 0)
	vp := core.Mat4Ortho(-10, 10, -2.5, 2.5, 1, 40).Mul(core.Mat4LookAt(eye, core.V3(0, 0, 0), core.V3(0, 0, -1)))
	inv, ok := vp.Inverse()
	if !ok {
		t.Fatal("no inverse")
	}
	up := core.V3(0, 1, 0)
	for _, c := range []struct {
		name string
		set  *ProbeSet
	}{
		{"4096 probes along x", probeRampSet(
			ProbeVolume{Min: core.V3(-8, 0, -2), Max: core.V3(8, 2, 2), Counts: [3]int{4096, 1, 1}, FadeMin: core.V3(1, 1, 0.3), FadeMax: core.V3(1, 1, 0.3)})},
		{"2000 along y, then 2096 along z", probeRampSet(
			ProbeVolume{Min: core.V3(-8, 0, -2), Max: core.V3(-1, 2, 2), Counts: [3]int{1, 2000, 1}, FadeMin: core.V3(1, 1, 0.3), FadeMax: core.V3(0.5, 1, 0.3)},
			ProbeVolume{Min: core.V3(1, 0, -2), Max: core.V3(8, 2, 2), Counts: [3]int{1, 1, 2096}, FadeMin: core.V3(0.5, 1, 0.3), FadeMax: core.V3(1, 1, 0.3)})},
		{"a volume of one probe whose first is the 4095th", probeRampSet(
			ProbeVolume{Min: core.V3(-8, 0, -2), Max: core.V3(-1, 2, 2), Counts: [3]int{15, 13, 21}, FadeMin: core.V3(1, 1, 0.3), FadeMax: core.V3(0.5, 1, 0.3)},
			ProbeVolume{Min: core.V3(1, 0, -2), Max: core.V3(8, 2, 2), Counts: [3]int{1, 1, 1}, FadeMin: core.V3(0.5, 1, 0.3), FadeMax: core.V3(1, 1, 0.3)})},
	} {
		if err := v.r3.SetProbes(c.set); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		v.draw(floor, vp, core.V3(-0.3, -1, -0.4), eye)
		rad := v.read()
		var worst float64
		inside, bad := 0, 0
		for py := 0; py < h; py++ {
			for px := 0; px < w; px++ {
				p4 := inv.MulVec4(core.V4((float32(px)+0.5)/w*2-1, 1-(float32(py)+0.5)/h*2, 0.5, 1))
				p := core.V3(p4.X/p4.W, 0.75, p4.Z/p4.W)
				want := c.set.Light(p, up, outdoor)
				if c.set.Weight(p) >= 1 {
					inside++
				}
				for ch := 0; ch < 3; ch++ {
					got, wc := rad[(py*w+px)*3+ch]/float64(albedo[ch]), float64(want[ch])
					worst = max(worst, math.Abs(got-wc)/wc)
					if math.Abs(got-wc) > 0.003*wc+1e-4 {
						if bad < 6 {
							t.Errorf("%s: at %v channel %d the shader gives %.5f, ProbeSet.Light %.5f", c.name, p, ch, got, wc)
						}
						bad++
					}
				}
			}
		}
		t.Logf("%-48s %d of %d pixels inside a volume; the shader is off ProbeSet.Light by at most %.3f%%", c.name, inside, w*h, 100*worst)
		if inside < w*h/3 || bad > 0 {
			t.Errorf("%s: %d pixel channels are off (%d pixels inside a volume)", c.name, bad, inside)
		}
	}
}

func probeLumF(c [3]float32) float32 { return 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2] }

// Without probes the picture is what it was: a renderer given a set and
// then none draws the bytes it drew before it had one, and a set whose
// volume is nowhere near the scene changes nothing either.
func TestProbesOffUnchanged(t *testing.T) {
	const w, h = 160, 120
	dev, q := headlessDevice(t)
	r3, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer r3.Release()
	target, view, dview, release := drawTargets(dev, w, h)
	defer release()
	scene, _, bake := probeTestRoom()
	set, _ := probeRoomBake()
	fs := DefaultFrameSettings()
	fs.SkyLight, fs.SkyAmbient = RGBA{R: 0.2, G: 0.25, B: 0.3, A: 1}, 0.5
	r3.SetFrameSettings(fs)
	r3.SetShadowArea(core.V3(0, 0, 0), 20)
	r3.SetPointLights([]PointLight{{Pos: core.V3(0, 2, 0), Color: RGBA{R: 1, G: 0.8, B: 0.6, A: 1}, Energy: 2, Range: 6}})
	mats := map[[3]float32]*Material{}
	defer func() {
		for _, m := range mats {
			m.Release()
		}
	}()
	proj, cam, eye := probeRoomCamera(w, h)
	shot := func() []byte {
		r3.Begin(proj.Mul(cam), bake.SunDir, eye)
		for _, in := range scene {
			m := mats[in.Color]
			if m == nil {
				m = &Material{Color: RGBA{R: in.Color[0], G: in.Color[1], B: in.Color[2], A: 1}, Roughness: 0.7}
				mats[in.Color] = m
			}
			r3.DrawMaterial(r3.CubeMesh(), in.Model, m)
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
		return append([]byte(nil), pix...)
	}
	before := shot()
	held := dev.AllocatedBytes() // the device's bytes with a renderer that has no probes
	if err := r3.SetProbes(set); err != nil {
		t.Fatal(err)
	}
	with := shot()
	if bytes.Equal(before, with) {
		t.Fatal("the probes change nothing in the room's picture")
	}
	far := &ProbeSet{Volumes: append([]ProbeVolume(nil), set.Volumes...)}
	far.Volumes[0].Min.X += 1000
	far.Volumes[0].Max.X += 1000
	if err := r3.SetProbes(far); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, shot()) {
		t.Error("a probe volume a kilometre away changes the picture")
	}
	if err := r3.SetProbes(nil); err != nil {
		t.Fatal(err)
	}
	if r3.ProbeStats() != (ProbeStats{}) {
		t.Errorf("after SetProbes(nil) the renderer holds %+v", r3.ProbeStats())
	}
	if !bytes.Equal(before, shot()) {
		t.Error("with the probes taken away the picture is not what it was before them")
	}
	// And the bytes: ProbeStats says none are held, so the buffer the set
	// had grown is given back.
	if got := dev.AllocatedBytes(); got != held {
		t.Errorf("after SetProbes(nil) the device holds %d bytes more than before the renderer had probes", got-held)
	}
	// A set past the budgets is refused, and what the renderer had stays.
	if err := r3.SetProbes(set); err != nil {
		t.Fatal(err)
	}
	bad := &ProbeSet{}
	for i := 0; i < MaxProbeVolumes+1; i++ {
		bad.Volumes = append(bad.Volumes, set.Volumes[0])
	}
	if err := r3.SetProbes(bad); err == nil {
		t.Error("the renderer took nine volumes")
	}
	if !bytes.Equal(with, shot()) {
		t.Error("a refused set changed the picture")
	}
	// So is a set with a probe that is not a light (ProbeSet.Check reads
	// the values): NaN, an infinity, a negative number.
	for what, val := range map[string]float32{"NaN": float32(math.NaN()), "+Inf": float32(math.Inf(1)), "a negative light": -0.5} {
		worse := &ProbeSet{Volumes: []ProbeVolume{set.Volumes[0]}}
		worse.Volumes[0].Probes = append([]Probe(nil), set.Volumes[0].Probes...)
		worse.Volumes[0].Probes[worse.Volumes[0].Index(3, 1, 2)][2][1] = val
		if err := r3.SetProbes(worse); err == nil {
			t.Errorf("the renderer took a set with a probe of %s", what)
		}
		if !bytes.Equal(with, shot()) {
			t.Errorf("a set refused for a probe of %s changed the picture", what)
		}
	}
}

// A warm frame with probes set allocates what one without does: nothing.
// (The probes are uploaded by SetProbes; a frame does no work for them on
// the CPU.)
func TestAllocsFrame3DProbes(t *testing.T) {
	s := newAllocScene(t)
	frame := func() {
		s.begin()
		s.draws()
		s.render(t)
	}
	without := frameAllocs(frame)
	set := probeWalkSet(3, [3]float32{0.1, 0.12, 0.15})
	set.Volumes[0].Min, set.Volumes[0].Max = core.V3(-10, -1, -5), core.V3(10, 3, 5) // half the field of draws
	if err := s.r.SetProbes(set); err != nil {
		t.Fatal(err)
	}
	with := frameAllocs(frame)
	t.Logf("3D frame, 200 draws: %.0f allocs without probes, %.0f with", without, with)
	if with > without || with > budget3D {
		t.Errorf("a frame with probes allocates %.0f times (%.0f without; budget %d)", with, without, budget3D)
	}
}

// What the probes cost on the GPU, by the pass timer: the reference room
// from inside at 1280 by 720, the main pass timed ten ways, one frame of
// each in turn, cycle after cycle:
//
//	off     no probes
//	same    no probes again: the control, which says how far two frames
//	        of the same work differ
//	far     probes set, the volume a kilometre away: what a pixel outside
//	        the box that holds every volume pays (that box, and no more)
//	in      probes set, every pixel inside the volume, every surface
//	        square to the axes: one face of each of eight probes read
//	between two, between eight
//	        two and eight small volumes at the corners of a cube 80 m
//	        across round the room, none within 20 m of anything drawn:
//	        every pixel is inside the box that holds them all and outside
//	        each (the yard between rooms that each have a volume), so it
//	        pays the loop over the volumes and reads no probe
//	in, one of two; in, one of eight
//	        the room's volume and one or seven of those: every pixel inside
//	        one volume and turned away by the others
//	turned  the room, the camera and the sun turned together so that no
//	        surface is square to an axis, inside a volume that holds it:
//	        the same picture's worth of pixels reading three faces of
//	        each probe, the worst case
//	turned, off  the turned room without probes, which is what "turned"
//	        is held against
//
// A cycle's ten frames follow each other within a few tens of
// milliseconds, so they share the GPU's clock: an integrated GPU changes
// it with its load, and the same pass has read 1 ms in one run and 7 ms in
// another on the development machine, which blocks of a hundred frames a
// way did not survive (a block's median ratio moved from 0.9 to 2.7
// between rounds). What is reported is each way over the same room
// without probes within its own cycle: the median over the cycles and the
// range of their middle 80%.
// The milliseconds are printed too and mean little by themselves.
//
//	GFX_PROBE_MEASURE=1 go test ./render -run TestProbeMeasure -v
func TestProbeMeasure(t *testing.T) {
	if os.Getenv("GFX_PROBE_MEASURE") == "" {
		t.Skip("set GFX_PROBE_MEASURE=1")
	}
	dev, _ := headlessDevice(t)
	if !dev.HasTimestamps() {
		t.Skip("the device has no timestamp queries: nothing to time the passes with")
	}
	const w, h = 1280, 720
	const warm, cycles = 10, 300
	scene, vols, bake := probeTestRoom()
	set, st, err := BakeProbes(scene, vols, bake)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("bake: %d probes in %d volume, %d rays a probe, %d rays in all, %v; %d bytes on the GPU, %d in the file",
		st.Probes, st.Volumes, bake.Rays, st.Rays, st.Time.Round(time.Millisecond), st.Bytes, len(set.Encode()))
	v := newProbeView(t, w, h)
	v.timer = NewPassTimerSized(dev, 0, 16)
	if v.timer == nil {
		t.Skip("no pass timer")
	}
	defer v.timer.Release()
	fs := DefaultFrameSettings()
	fs.Tonemap = TonemapHDR
	v.r3.SetFrameSettings(fs)
	v.r3.SetShadowArea(core.V3(0, 0, 0), 20)
	proj, view, eye := probeRoomCamera(w, h)
	vp := proj.Mul(view)
	far := &ProbeSet{Volumes: append([]ProbeVolume(nil), set.Volumes...)}
	far.Volumes[0].Min.X += 1000
	far.Volumes[0].Max.X += 1000
	// Small volumes round the room and clear of it: what a pixel pays for
	// volumes it is outside of.
	var corners []ProbeVolume
	for c := 0; c < 8; c++ {
		at := core.V3(float32(c&1)*80-40, float32(c>>1&1)*80-40, float32(c>>2&1)*80-40)
		corners = append(corners, ProbeVolume{Min: at.Sub(core.V3(1, 1, 1)), Max: at.Add(core.V3(1, 1, 1)), Counts: [3]int{1, 1, 1},
			FadeMin: core.V3(1, 1, 1), FadeMax: core.V3(1, 1, 1), Probes: make([]Probe, 1)})
	}
	betweenTwo := &ProbeSet{Volumes: []ProbeVolume{corners[0], corners[7]}}
	betweenEight := &ProbeSet{Volumes: corners}
	inTwo := &ProbeSet{Volumes: []ProbeVolume{corners[0], set.Volumes[0]}}
	inEight := &ProbeSet{Volumes: append(append([]ProbeVolume(nil), corners[:7]...), set.Volumes[0])}
	// Give the renderer the largest set first, so that changing sets from
	// frame to frame writes into one buffer and rebuilds nothing.
	if err := v.r3.SetProbes(inEight); err != nil {
		t.Fatal(err)
	}
	// The room turned, in a volume that holds it wherever it turned to
	// (what the probes say does not matter to the time).
	turn := core.Mat4RotateY(0.6).Mul(core.Mat4RotateX(0.5)).Mul(core.Mat4RotateZ(0.4))
	back := core.Mat4RotateZ(-0.4).Mul(core.Mat4RotateX(-0.5)).Mul(core.Mat4RotateY(-0.6))
	var turnedScene []TraceInstance
	for _, in := range scene {
		in.Model = turn.Mul(in.Model)
		turnedScene = append(turnedScene, in)
	}
	turned := &ProbeSet{Volumes: append([]ProbeVolume(nil), set.Volumes...)}
	turned.Volumes[0].Min, turned.Volumes[0].Max = core.V3(-30, -30, -30), core.V3(30, 30, 30)
	type shot struct {
		scene    []TraceInstance
		vp       core.Mat4
		sun, eye core.Vec3
	}
	straight := shot{scene, vp, bake.SunDir, eye}
	askew := shot{turnedScene, vp.Mul(back), turn.MulDir(bake.SunDir), turn.MulPoint(eye)}
	ways := []struct {
		name string
		set  *ProbeSet
		shot shot
		over int // the way it is held against
	}{{"off", nil, straight, 0}, {"same", nil, straight, 0}, {"far", far, straight, 0}, {"in", set, straight, 0},
		{"turned", turned, askew, 5}, {"turned, off", nil, askew, 5},
		{"between two", betweenTwo, straight, 0}, {"in, one of two", inTwo, straight, 0},
		{"between eight", betweenEight, straight, 0}, {"in, one of eight", inEight, straight, 0}}
	const k = 10 // len(ways)
	start := v.frame
	ms := make([][k]float64, warm+cycles)
	got := make([][k]bool, warm+cycles)
	// The order turns by one each cycle, so no way is always the first or
	// the last frame of its cycle: frame f of the run is way (f + f/k) mod k
	// of cycle f/k.
	take := func(frame int, label string, ns int64) {
		if f := frame - start; label == PassMain && f >= 0 && f/k < len(ms) {
			c, way := f/k, (f+f/k)%k
			ms[c][way], got[c][way] = float64(ns)/1e6, true
		}
	}
	for c := 0; c < warm+cycles; c++ {
		for slot := 0; slot < k; slot++ {
			way := ways[(slot+c)%k]
			if err := v.r3.SetProbes(way.set); err != nil {
				t.Fatal(err)
			}
			v.draw(way.shot.scene, way.shot.vp, way.shot.sun, way.shot.eye)
			v.timer.Flush(2*time.Second, take)
		}
	}
	var abs, ratio [k][]float64
	for c := warm; c < warm+cycles; c++ {
		if slices.Contains(got[c][:], false) {
			continue // a cycle with a frame the timer missed is left out whole
		}
		for i := 0; i < k; i++ {
			abs[i] = append(abs[i], ms[c][i])
			ratio[i] = append(ratio[i], ms[c][i]/ms[c][ways[i].over])
		}
	}
	n := len(abs[0])
	if n < cycles/2 {
		t.Fatalf("%d of %d cycles were timed whole (%+v)", n, cycles, v.timer.Stats())
	}
	t.Logf("main pass at %d×%d, %d cycles of one frame each way", w, h, n)
	for i, way := range ways {
		slices.Sort(abs[i])
		slices.Sort(ratio[i])
		t.Logf("%-16s %.3f ms at the median (%.3f…%.3f, the middle 80%%); over %q in its own cycle ×%.3f (%.3f…%.3f)",
			way.name, abs[i][n/2], abs[i][n/10], abs[i][n*9/10], ways[way.over].name, ratio[i][n/2], ratio[i][n/10], ratio[i][n*9/10])
	}
}
