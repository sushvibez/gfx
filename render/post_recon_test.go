//go:build !js

package render

import (
	"math"
	"os"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// reconLook is the neutral look of the reconstruction tests, with TAA on
// or off.
func reconLook(taa bool) func(*Post) {
	return func(p *Post) {
		s := &p.Settings
		s.Lift, s.ShadowTint, s.HighlightTint = [3]float32{}, [3]float32{1, 1, 1}, [3]float32{1, 1, 1}
		s.Contrast, s.Saturation = 0, 1
		s.TAA = taa
	}
}

// reconChecker is the floor and the box in a checker of sixteen squares a
// metre: about two pixels a square on the box's front at 480×320, one at
// 240×160, where a single sample a pixel makes noise of it.
const reconChecker = 16

// reconRun draws the fine checker with the scene at sw×sh and the picture
// at 480×320, reconstructed or stretched.
func reconRun(t *testing.T, sw, sh int, taa, recon bool, frames int, frame ...func(*Post, int)) []byte {
	t.Helper()
	const w, h = 480, 320
	return postFramesSized(t, sw, sh, w, h, false, reconChecker, floorAndBox(), func(p *Post) {
		reconLook(taa)(p)
		if recon {
			p.SetOutputSize(w, h)
		}
	}, taaRepeat(logDepthView, frames), frame...)
}

// rectContrast is the mean absolute difference of horizontally and vertically
// neighbouring pixels' brightness inside a rectangle: what a checker
// resolved has and a grey blur of it has not.
func rectContrast(pix []byte, w int, x0, y0, x1, y1 int) float64 {
	var s float64
	n := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			l := lumAt(pix, w, x, y)
			s += math.Abs(l-lumAt(pix, w, x+1, y)) + math.Abs(l-lumAt(pix, w, x, y+1))
			n += 2
		}
	}
	return s / float64(n)
}

// Temporal reconstruction: with the scene at half the picture's size each
// way and a still camera, the fine checker comes out nearer the picture's
// own size rendered directly (8×8 supersampled) than the stretched half-size
// frame is, with or without anti-aliasing at the half size, and the
// squares on the box's front, lost to a blur in both, are told apart.
func TestPostReconstruction(t *testing.T) {
	const w, h, frames = 480, 320, 64
	ref := taaSupersampled2(t, w, h, 8)
	one := reconRun(t, w/2, h/2, false, false, 1)
	stretched := reconRun(t, w/2, h/2, true, false, frames)
	recon := reconRun(t, w/2, h/2, true, true, frames)
	full := reconRun(t, w, h, true, false, frames)
	if os.Getenv("POST_DUMP") != "" {
		dumpPNG(t, ref, w, h, "recon-ref")
		dumpPNG(t, one, w, h, "recon-one")
		dumpPNG(t, stretched, w, h, "recon-stretched")
		dumpPNG(t, recon, w, h, "recon-recon")
		dumpPNG(t, full, w, h, "recon-full")
		for _, n := range []int{1, 2, 8, 16, 32, 128} {
			p := reconRun(t, w/2, h/2, true, true, n)
			_, e := maxDiff(ref, p, w, h)
			t.Logf("reconstructed after %d frames: error %.2f, contrast %.1f", n, e, rectContrast(p, w, 205, 150, 275, 210))
		}
	}
	_, eOne := maxDiff(ref, one, w, h)
	_, eStr := maxDiff(ref, stretched, w, h)
	_, eRec := maxDiff(ref, recon, w, h)
	_, eFull := maxDiff(ref, full, w, h)
	// The box's front face, well inside it.
	box := func(p []byte) float64 { return rectContrast(p, w, 205, 150, 275, 210) }
	t.Logf("mean error against the picture's size supersampled: one half-size frame stretched %.2f, half-size TAA stretched %.2f, reconstructed %.2f, TAA at the full size %.2f",
		eOne, eStr, eRec, eFull)
	t.Logf("contrast of the box's front: supersampled %.1f, one half-size frame stretched %.1f, half-size TAA stretched %.1f, reconstructed %.1f, TAA at the full size %.1f",
		box(ref), box(one), box(stretched), box(recon), box(full))
	if eRec > eOne*0.8 || eRec > eStr*0.9 {
		t.Fatalf("reconstruction: error %.2f; the stretched half-size frame %.2f, with TAA %.2f", eRec, eOne, eStr)
	}
	if box(recon) < box(stretched)*1.5 {
		t.Fatalf("reconstruction resolves the checker no better (contrast %.1f) than the stretched picture (%.1f)", box(recon), box(stretched))
	}
}

// taaSupersampled2 is the fine checker at f×f the size without TAA,
// averaged down to w×h in linear light.
func taaSupersampled2(t *testing.T, w, h, f int) []byte {
	t.Helper()
	big := postFrames(t, w*f, h*f, false, reconChecker, floorAndBox(), reconLook(false), []core.Mat4{logDepthView})
	out := make([]byte, w*h*4)
	lin := func(b byte) float64 { return math.Pow(float64(b)/255, 2.2) }
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			for c := 0; c < 3; c++ {
				s := 0.0
				for j := 0; j < f; j++ {
					for i := 0; i < f; i++ {
						s += lin(big[((y*f+j)*w*f+x*f+i)*4+c])
					}
				}
				out[(y*w+x)*4+c] = byte(math.Round(math.Pow(s/float64(f*f), 1/2.2) * 255))
			}
			out[(y*w+x)*4+3] = 255
		}
	}
	return out
}

// A change of the scene's size in the middle of a run (a render scale that
// follows the frame time) keeps the output size and the history: the frame
// after it is the picture that was there, with the new samples added, not
// a first frame again and nothing torn. Half the size, then 0.7, then 0.4;
// each frame after a change is held against the frame before it, against
// the same frame with the history thrown away (Post.ResetHistory), and
// against the supersampled picture.
func TestPostReconstructionResize(t *testing.T) {
	const w, h = 480, 320
	ref := taaSupersampled2(t, w, h, 8)
	type step struct {
		at, sw, sh int
	}
	steps := []step{{48, 336, 224}, {72, 192, 128}}
	sized := func(upto int, reset bool) func(*Post, int) {
		return func(p *Post, i int) {
			for _, s := range steps {
				if i != s.at || s.at > upto {
					continue
				}
				p.Resize(s.sw, s.sh)
				if reset && s.at == upto {
					p.ResetHistory()
				}
				if ow, oh := p.OutputSize(); ow != w || oh != h {
					t.Errorf("frame %d: the output size is %d×%d after the scene's became %d×%d, want %d×%d", i, ow, oh, s.sw, s.sh, w, h)
				}
				if sw, sh := p.Size(); sw != s.sw || sh != s.sh {
					t.Errorf("frame %d: the scene's size is %d×%d, want %d×%d", i, sw, sh, s.sw, s.sh)
				}
				if !reset && !p.taa.valid {
					t.Errorf("frame %d: the history was dropped with the scene's size", i)
				}
			}
		}
	}
	for _, s := range steps {
		before := reconRun(t, w/2, h/2, true, true, s.at, sized(s.at-1, false))
		after := reconRun(t, w/2, h/2, true, true, s.at+1, sized(s.at, false))
		fresh := reconRun(t, w/2, h/2, true, true, s.at+1, sized(s.at, true))
		_, kept := maxDiff(before, after, w, h)
		_, lost := maxDiff(before, fresh, w, h)
		_, eBefore := maxDiff(ref, before, w, h)
		_, eAfter := maxDiff(ref, after, w, h)
		_, eFresh := maxDiff(ref, fresh, w, h)
		mean := func(p []byte) float64 {
			var m float64
			for y := 0; y < h; y++ {
				for x := 0; x < w; x++ {
					m += lumAt(p, w, x, y)
				}
			}
			return m / (w * h)
		}
		t.Logf("the scene's size to %d×%d at frame %d: the frame after differs from the frame before by %.2f on average (%.2f with the history thrown away); error against the supersampled picture %.2f before, %.2f after (%.2f thrown away); mean brightness %.1f before, %.1f after",
			s.sw, s.sh, s.at, kept, lost, eBefore, eAfter, eFresh, mean(before), mean(after))
		if kept > lost*0.5 || eAfter > eBefore*1.15 || math.Abs(mean(after)-mean(before)) > 2 {
			t.Errorf("the scene's size to %d×%d: the frame after is %.2f from the frame before (%.2f without history), error %.2f (%.2f before)", s.sw, s.sh, kept, lost, eAfter, eBefore)
		}
	}
}

// Without an output size a change of size is what it was: every target is
// made again, the output size is the scene's, and the history starts
// afresh. With one, the output size takes effect only while TAA is on.
func TestPostOutputSize(t *testing.T) {
	dev, q := headlessDevice(t)
	p, err := NewPost(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Release()
	want := func(when string, sw, sh, ow, oh int) {
		t.Helper()
		if a, b := p.Size(); a != sw || b != sh {
			t.Errorf("%s: the scene's size is %d×%d, want %d×%d", when, a, b, sw, sh)
		}
		if a, b := p.OutputSize(); a != ow || b != oh {
			t.Errorf("%s: the output size is %d×%d, want %d×%d", when, a, b, ow, oh)
		}
	}
	p.Projection = core.Mat4Perspective(0.9, 1.5, 0.1, 100)
	p.Resize(240, 160)
	want("no output size", 240, 160, 240, 160)
	p.SetOutputSize(480, 320)
	want("an output size, TAA off", 240, 160, 240, 160)
	p.Settings.TAA = true
	want("an output size, TAA on", 240, 160, 480, 320)
	p.Resize(300, 200)
	want("the scene's size changed", 300, 200, 480, 320)
	p.SetOutputSize(0, 0)
	want("the output size taken away", 300, 200, 300, 200)
	p.SetOutputSize(-3, 7)
	want("a size that is none", 300, 200, 300, 200)
	if n := p.taaCycle(); n != taaSamples {
		t.Errorf("the jitter's cycle without reconstruction is %d, want %d", n, taaSamples)
	}
	p.SetOutputSize(600, 400)
	if n := p.taaCycle(); n != 4*taaSamples {
		t.Errorf("the jitter's cycle at half the size each way is %d, want %d", n, 4*taaSamples)
	}
	p.SetOutputSize(3000, 2000)
	if n := p.taaCycle(); n != taaSamplesMost {
		t.Errorf("the jitter's cycle at a tenth of the size each way is %d, want the most, %d", n, taaSamplesMost)
	}
}

// Every pass after anti-aliasing at a reconstructed output size, with a
// moving camera: motion blur, the temporal filter, the bloom (and through
// the render graph), ambient occlusion, FXAA, and an AfterLight hook that
// draws over the lit picture against the depth, which must then be the
// output's size. No pass is refused, and the picture is the scene's.
func TestPostReconstructionPasses(t *testing.T) {
	const w, h = 480, 320
	views := taaPanViews(12, 0.5)
	run := func(recon, graph bool) []byte {
		hooked := 0
		pix := postFramesSized(t, w/2, h/2, w, h, false, 1, floorAndBox(), func(p *Post) {
			reconLook(true)(p)
			s := &p.Settings
			s.MotionBlur, s.Temporal, s.Bloom, s.AO, s.FXAA, s.AutoExposure = 1, 0.5, 0.1, 0.7, true, 1
			p.UseGraph = graph
			if recon {
				p.SetOutputSize(w, h)
			}
			p.AfterLight = func(enc *gpu.CommandEncoder, color, depth *gpu.TextureView) {
				enc.BeginRenderPassOver(color, depth).End() // refused unless the two are one size
				hooked++
			}
		}, views)
		if hooked != len(views) {
			t.Errorf("the AfterLight hook ran in %d of %d frames", hooked, len(views))
		}
		return pix
	}
	errs := gpu.ErrorCount()
	plain := run(false, false)
	for _, graph := range []bool{false, true} {
		pix := run(true, graph)
		_, d := maxDiff(plain, pix, w, h)
		t.Logf("every pass at a reconstructed size (graph %v): %.2f on average from the same passes at the scene's size, stretched", graph, d)
		if d > 12 {
			t.Errorf("graph %v: the reconstructed picture is %.2f on average from the stretched one: not the same scene", graph, d)
		}
	}
	if n := gpu.ErrorCount() - errs; n != 0 {
		t.Fatalf("%d GPU errors", n)
	}
}

// View3D.Reconstruct: the scene at half the view's size each way
// (RenderScale), the picture at the view's own, through a real Renderer3D
// with its motion vectors, and with rain, which is drawn over the lit
// picture after anti-aliasing and needs the depth at that size. A pole a
// third of an output pixel wide, which the half-size scene catches in a few
// rows only, shows along nearly its whole length; stretched, it shows in
// fewer rows and wider.
func TestView3DReconstruct(t *testing.T) {
	const w, h = 320, 240
	dev, q := headlessDevice(t)
	r2, err := New2D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Release()
	render := func(recon bool, rain float32) (pix []byte, sw, sh, ow, oh int) {
		r3, err := New3D(dev, q, gpu.FormatRGBA16Float)
		if err != nil {
			t.Fatal(err)
		}
		defer r3.Release()
		fs := DefaultFrameSettings()
		fs.Tonemap = TonemapHDR
		fs.Sun = RGBA{R: 2, G: 2, B: 2, A: 1}
		fs.Rain = rain
		r3.SetFrameSettings(fs)
		post, err := NewPost(dev, q, gpu.FormatRGBA8Unorm)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { r3.setPostViews(nil, nil); post.Release() }()
		s := &post.Settings
		s.AutoExposure, s.Bloom, s.Grain, s.Vignette, s.ChromaticAberration, s.AO, s.FXAA = 0, 0, 0, 0, 0, 0, false
		s.TAA = true
		v := NewView3D(dev, r2, gpu.FormatRGBA8Unorm)
		defer v.release()
		v.Post, v.RenderScale, v.Reconstruct = post, 0.5, recon
		v.Clear = gpu.Color{A: 1}
		v.Resize(w, h)
		eye := core.V3(0, 1, 6)
		proj := core.Mat4Perspective(0.8, float32(w)/float32(h), 0.1, 100)
		view := core.Mat4LookAt(eye, core.V3(0, 1, 0), core.V3(0, 1, 0))
		pole := &Material{Color: RGBA{R: 1, G: 1, B: 1, A: 1}, Roughness: 1}
		defer pole.Release()
		for i := 0; i < 48; i++ {
			post.Projection, post.View = proj, view
			r3.Begin(proj.Mul(view), core.V3(0.3, -1, -0.5), eye)
			// About 0.007 wide at 6 m, where an output pixel is about 0.02.
			r3.DrawMaterial(r3.CubeMesh(), core.Mat4Translate(core.V3(0, 1, 0)).
				Mul(core.Mat4RotateZ(0.2)).Mul(core.Mat4Scale(core.V3(0.007, 2.4, 0.007))), pole)
			enc := dev.CreateCommandEncoder()
			if err := v.Render(enc, r3); err != nil {
				t.Fatal(err)
			}
			q.Submit(enc.Finish())
		}
		sw, sh = post.Size()
		ow, oh = post.OutputSize()
		// The view's own picture: the rain is drawn by the hook View3D sets
		// for its own frames only.
		img, err := v.ReadImage(q)
		if err != nil {
			t.Fatal(err)
		}
		return img.Pix, sw, sh, ow, oh
	}
	// The rows the pole crosses in which it leaves light, and how many
	// pixels of each it lights.
	rows := func(pix []byte) (lit int, width float64) {
		bg := lumAt(pix, w, 4, h/2)
		n := 0
		for y := 3 * h / 8; y < 5*h/8; y++ {
			k := 0
			for x := w/2 - 30; x < w/2+30; x++ {
				if lumAt(pix, w, x, y) > bg+6 {
					k++
				}
			}
			if k > 0 {
				lit++
				n += k
			}
		}
		if lit == 0 {
			return 0, 0
		}
		return lit, float64(n) / float64(lit)
	}
	errs := gpu.ErrorCount()
	str, sw, sh, ow, oh := render(false, 0)
	if sw != w/2 || sh != h/2 || ow != w/2 || oh != h/2 {
		t.Errorf("without Reconstruct: the scene at %d×%d, the output at %d×%d, want %d×%d both", sw, sh, ow, oh, w/2, h/2)
	}
	rec, sw, sh, ow, oh := render(true, 0)
	if sw != w/2 || sh != h/2 || ow != w || oh != h {
		t.Errorf("with Reconstruct: the scene at %d×%d, the output at %d×%d, want %d×%d and %d×%d", sw, sh, ow, oh, w/2, h/2, w, h)
	}
	wet, _, _, _, _ := render(true, 0.6)
	if n := gpu.ErrorCount() - errs; n != 0 {
		t.Fatalf("%d GPU errors", n)
	}
	sl, swd := rows(str)
	rl, rwd := rows(rec)
	_, rained := maxDiff(rec, wet, w, h)
	t.Logf("rows the pole shows in, of %d: %d stretched (%.1f pixels wide), %d reconstructed (%.1f wide); the rain changes the reconstructed picture by %.2f on average",
		h/4, sl, swd, rl, rwd, rained)
	if rl < h/4*9/10 || rwd > swd*0.8 {
		t.Fatalf("the pole reconstructed shows in %d of %d rows, %.1f pixels wide (stretched: %d rows, %.1f wide)", rl, h/4, rwd, sl, swd)
	}
	if rained < 0.05 {
		t.Fatalf("the rain is not in the reconstructed picture (%.3f)", rained)
	}
}
