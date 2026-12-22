//go:build !js

package render

// Reviewer tests for G3-15 (temporal reconstruction with explicit internal
// and output sizes, disocclusion rejection) and the history-invalidation
// remainder of G3-14 (camera cut, teleport). Each test is derived from the
// tickets' acceptance sentences and from what docs/3d.md and the doc
// comments promise, not from the implementer's tests; the bounds are
// explained where they are set.

import (
	"fmt"
	"math"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/particles"
)

// reviewNeutral is the grade the picture tests compare under: no split
// tone, no contrast curve.
func reviewNeutral(p *Post, taa bool) {
	s := &p.Settings
	s.Lift, s.ShadowTint, s.HighlightTint = [3]float32{}, [3]float32{1, 1, 1}, [3]float32{1, 1, 1}
	s.Contrast, s.Saturation = 0, 1
	s.TAA = taa
}

// reviewMeanLum is the mean brightness of a picture.
func reviewMeanLum(pix []byte, w, h int) float64 {
	var m float64
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			m += lumAt(pix, w, x, y)
		}
	}
	return m / float64(w*h)
}

// reviewRectDiff is the mean and the largest absolute difference of two
// pictures' brightness inside a rectangle.
func reviewRectDiff(a, b []byte, w, x0, y0, x1, y1 int) (mean, worst float64) {
	n := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			d := math.Abs(lumAt(a, w, x, y) - lumAt(b, w, x, y))
			mean += d
			worst = math.Max(worst, d)
			n++
		}
	}
	if n == 0 {
		return 0, 0
	}
	return mean / float64(n), worst
}

// The jitter under reconstruction. "Each output pixel gathers the scene
// samples taken nearest its centre over a jitter cycle that grows with the
// pixels to fill": over one cycle the offsets must stay inside the scene
// pixel (Jitter's contract: within half a pixel of the scene target either
// way) and must land in every output pixel a scene pixel covers, or that
// output pixel never gets a sample of its own. Checked at 2, 1.5 (not a
// whole number of output pixels a scene pixel), 3 and 4 output pixels a
// scene pixel each way; and with TAA off, or the camera unknown, an output
// size must hand out no jitter at all.
func TestReviewG315JitterFillsOutputCells(t *testing.T) {
	dev, q := headlessDevice(t)
	p, err := NewPost(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Release()
	const sw, sh = 120, 80
	p.Settings.TAA = true
	p.Resize(sw, sh)
	p.View = logDepthView
	for _, c := range []struct {
		ow, oh, cells int
	}{{240, 160, 2}, {180, 120, 0}, {360, 240, 3}, {480, 320, 4}} {
		p.Projection = core.Mat4Perspective(0.9, 1.5, 0.1, 100)
		p.SetOutputSize(c.ow, c.oh)
		if a, b := p.OutputSize(); a != c.ow || b != c.oh {
			t.Fatalf("output %d×%d over a %d×%d scene: OutputSize is %d×%d", c.ow, c.oh, sw, sh, a, b)
		}
		n := p.taaCycle()
		hit := map[[2]int]int{}
		for f := 0; f < n; f++ {
			p.frame = f
			dx, dy := p.Jitter()
			// In scene pixels, from the pixel's centre.
			px, py := float64(dx)*sw/2, float64(dy)*sh/2
			if math.Abs(px) > 0.5+1e-4 || math.Abs(py) > 0.5+1e-4 {
				t.Errorf("output %d×%d, frame %d: the jitter is (%.3f, %.3f) scene pixels, past half a pixel", c.ow, c.oh, f, px, py)
			}
			if c.cells > 0 {
				cx := min(int((px+0.5)*float64(c.cells)), c.cells-1)
				cy := min(int((py+0.5)*float64(c.cells)), c.cells-1)
				hit[[2]int{cx, cy}]++
			}
		}
		if c.cells == 0 {
			continue
		}
		least := n
		for cy := 0; cy < c.cells; cy++ {
			for cx := 0; cx < c.cells; cx++ {
				least = min(least, hit[[2]int{cx, cy}])
			}
		}
		t.Logf("%d output pixels a scene pixel each way: a cycle of %d samples, the least-sampled output pixel gets %d", c.cells, n, least)
		if least == 0 {
			t.Errorf("%d output pixels a scene pixel each way: in a cycle of %d samples one of the %d output pixels a scene pixel covers gets none", c.cells, n, c.cells*c.cells)
		}
	}
	p.frame = 3
	p.Settings.TAA = false
	if dx, dy := p.Jitter(); dx != 0 || dy != 0 {
		t.Errorf("TAA off, an output size set: Jitter is (%g, %g), want none", dx, dy)
	}
	p.Settings.TAA = true
	p.Projection = core.Mat4{}
	if a, b := p.OutputSize(); a != sw || b != sh {
		t.Errorf("the camera not known: OutputSize is %d×%d, want the scene's %d×%d", a, b, sw, sh)
	}
}

// reviewSizeStep is one change of size or setting in a run, applied before
// the frame at.
type reviewSizeStep struct {
	at   int
	name string
	do   func(p *Post)
}

// Changes of either size, and of what decides whether an output size is
// reconstructed, in any order at run time, with every pass after the
// resolve on (motion blur under a moving camera, the temporal filter, the
// bloom, ambient occlusion, FXAA, the eye, an AfterLight hook), with and
// without the render graph path. What must hold after every frame:
//
//   - no GPU validation error (a stale view, a pass whose targets differ in
//     size, a bind group naming a released texture);
//   - OutputSize is the size set while TAA can reconstruct it, else the
//     scene's, and Size the scene's;
//   - every target after the resolve is at OutputSize, every target before
//     it at Size (read from Post's own records);
//   - the AfterLight hook is called every frame with a colour and a depth of
//     one size (BeginRenderPassOver is refused otherwise);
//   - the picture is the scene: within a loose bound of the same frame
//     rendered at the picture's size without anti-aliasing (a black, torn or
//     garbage frame is 50 and more away). The frames at a scene of one pixel
//     are left out of this one.
//
// And, from the docs: a change of the scene's size alone keeps "every target
// after anti-aliasing, and the history" (the same textures, the history
// still valid), while a change of the output size starts the history again.
func TestReviewG315SizeChangesAnyOrder(t *testing.T) {
	const w, h = 480, 320
	steps := []reviewSizeStep{
		{3, "scene 336×224", func(p *Post) { p.Resize(336, 224) }},
		{5, "no output size", func(p *Post) { p.SetOutputSize(0, 0) }},
		{7, "output 480×320 again", func(p *Post) { p.SetOutputSize(w, h) }},
		{9, "scene 480×320 (the output's)", func(p *Post) { p.Resize(w, h) }},
		{11, "scene 120×80", func(p *Post) { p.Resize(120, 80) }},
		{13, "output 241×161", func(p *Post) { p.SetOutputSize(241, 161) }},
		{15, "scene 239×159", func(p *Post) { p.Resize(239, 159) }},
		{17, "output 100×60 (smaller than the scene)", func(p *Post) { p.SetOutputSize(100, 60) }},
		{19, "TAA off", func(p *Post) { p.Settings.TAA = false }},
		{21, "TAA on", func(p *Post) { p.Settings.TAA = true }},
		{23, "output 480×320, scene 1×1", func(p *Post) { p.SetOutputSize(w, h); p.Resize(1, 1) }},
		{25, "scene 240×160 then output 960×640", func(p *Post) { p.Resize(240, 160); p.SetOutputSize(960, 640) }},
		{27, "output (-1, 5): none", func(p *Post) { p.SetOutputSize(-1, 5) }},
		{29, "output 480×320 then scene 0×0", func(p *Post) { p.SetOutputSize(w, h); p.Resize(0, 0) }},
		{31, "scene 240×160", func(p *Post) { p.Resize(240, 160) }},
		{33, "scene 300×200 and back in one frame", func(p *Post) { p.Resize(300, 200); p.Resize(240, 160) }},
		{35, "output 481×319 (odd)", func(p *Post) { p.SetOutputSize(481, 319) }},
		{37, "scene 483×321 (larger than the output, odd)", func(p *Post) { p.Resize(483, 321) }},
	}
	const frames = 40
	views := taaPanViews(frames, 0.3)
	look := func(p *Post) {
		reviewNeutral(p, true)
		s := &p.Settings
		s.MotionBlur, s.Temporal, s.Bloom, s.AO, s.FXAA, s.AutoExposure = 1, 0.5, 0.1, 0.7, true, 1
	}
	// The frames as they are: the picture's size, no anti-aliasing.
	ref := make([][]byte, frames)
	postFramesEach(t, w, h, w, h, false, 1, floorAndBox(), func(p *Post) { look(p); p.Settings.TAA = false }, views,
		func(i int, pix []byte) { ref[i] = pix })

	for _, graph := range []bool{false, true} {
		errs := gpu.ErrorCount()
		var post *Post
		hooked := 0
		type kept struct {
			taa, temporal, lit, ldr, down *gpu.Texture
		}
		var before kept
		keep := func(p *Post) kept {
			k := kept{taa: p.taa.hist[0].tex, temporal: p.hist[0].tex, lit: p.lit.tex, ldr: p.ldr.tex}
			if len(p.down) > 0 {
				k.down = p.down[0].tex
			}
			return k
		}
		sceneOnly := map[int]bool{3: true, 31: true} // changes of the scene's size alone, while an output size is reconstructed before and after
		outputChange := map[int]bool{13: true, 35: true}
		worst, worstAt := 0.0, 0
		var dists []string
		postFramesEach(t, 240, 160, w, h, false, 1, floorAndBox(), func(p *Post) {
			look(p)
			p.UseGraph = graph
			p.SetOutputSize(w, h)
			p.AfterLight = func(enc *gpu.CommandEncoder, color, depth *gpu.TextureView) {
				enc.BeginRenderPassOver(color, depth).End()
				hooked++
			}
			post = p
		}, views, func(i int, pix []byte) {
			p := post
			sw, sh := p.Size()
			ow, oh := p.OutputSize()
			wantW, wantH := sw, sh
			if p.Settings.TAA && p.outW > 0 && (p.outW != sw || p.outH != sh) {
				wantW, wantH = p.outW, p.outH
			}
			if ow != wantW || oh != wantH {
				t.Errorf("graph %v, frame %d: OutputSize %d×%d, want %d×%d (scene %d×%d, asked %d×%d, TAA %v)", graph, i, ow, oh, wantW, wantH, sw, sh, p.outW, p.outH, p.Settings.TAA)
			}
			size := func(name string, x postTex, ww, hh int) {
				if x.tex == nil {
					t.Errorf("graph %v, frame %d: %s was not made", graph, i, name)
				} else if x.w != ww || x.h != hh {
					t.Errorf("graph %v, frame %d: %s is %d×%d, want %d×%d (scene %d×%d, output %d×%d)", graph, i, name, x.w, x.h, ww, hh, sw, sh, ow, oh)
				}
			}
			size("the display-space picture", p.ldr, ow, oh)
			size("the lit picture", p.lit, ow, oh)
			size("the temporal filter's history", p.hist[0], ow, oh)
			size("the temporal filter's history", p.hist[1], ow, oh)
			size("the scene before the resolve", p.pre, sw, sh)
			if p.Settings.TAA {
				size("the resolve's history", p.taa.hist[0], ow, oh)
				size("the resolve's history", p.taa.hist[1], ow, oh)
			}
			if len(p.down) == 0 {
				t.Errorf("graph %v, frame %d: no bloom chain", graph, i)
			} else {
				size("the bloom chain's first target", p.down[0], max(ow/2, 1), max(oh/2, 1))
			}
			size("the occlusion", p.ao[0], max(sw/2, 1), max(sh/2, 1))
			if ow != sw || oh != sh {
				size("the depth for AfterLight", p.outDepth.tex, ow, oh)
			}
			if hooked != i+1 {
				t.Errorf("graph %v, frame %d: the AfterLight hook has run %d times, want %d", graph, i, hooked, i+1)
				hooked = i + 1
			}
			if err := p.Err(); err != nil {
				t.Errorf("graph %v, frame %d: Post.Err: %v", graph, i, err)
			}
			if n := gpu.ErrorCount() - errs; n != 0 {
				t.Errorf("graph %v, frame %d: %d GPU errors so far", graph, i, n)
				errs = gpu.ErrorCount()
			}
			now := keep(p)
			if sceneOnly[i] && now != before {
				t.Errorf("graph %v, frame %d: a change of the scene's size alone made targets after the resolve again (the docs: it keeps every one, and the history): %+v, was %+v", graph, i, now, before)
			}
			if outputChange[i] && (now.taa == before.taa || now.ldr == before.ldr) {
				t.Errorf("graph %v, frame %d: a change of the output size kept the targets of the old size", graph, i)
			}
			before = now
			if sw > 1 {
				_, d := maxDiff(ref[i], pix, w, h)
				dists = append(dists, fmt.Sprintf("%d:%.1f", i, d))
				if d > worst {
					worst, worstAt = d, i
				}
				// Measured: 5 to 12 while the picture has 240 lines or more,
				// 11.6 for a 239×159 frame stretched without anti-aliasing,
				// up to 15.8 in the frames after a history starts again at
				// half the size. An output of 100×60 stretched over 480×320
				// (frames 17 to 22) is a blur of the checker and 16.9 away,
				// so it is held to 24; the first figure was 16 for all, set
				// before the run, and those frames alone were past it.
				most := 16.0
				if ow*oh < w*h/16 {
					most = 24
				}
				if d > most {
					t.Errorf("graph %v, frame %d (scene %d×%d, output %d×%d): %.1f on average from the frame as it is: not the scene", graph, i, sw, sh, ow, oh, d)
				}
			}
		}, func(p *Post, i int) {
			for _, s := range steps {
				if s.at != i {
					continue
				}
				valid := p.taa.valid
				s.do(p)
				if sceneOnly[i] && (!valid || !p.taa.valid) {
					t.Errorf("graph %v, frame %d (%s): the history was dropped with the scene's size (valid %v before, %v after)", graph, i, s.name, valid, p.taa.valid)
				}
			}
		})
		t.Logf("graph %v: %d frames through %d changes; the frame furthest from the frame as it is: %.1f of 255 (frame %d); every frame: %v", graph, frames, len(steps), worst, worstAt, dists)
	}
}

// What the docs say of the history across a change of size, held to the
// picture: "A change of the output size, and a change of size with no
// output size, start the history again." The frame after such a change must
// be the frame a run gives whose history was thrown away at that frame and
// which had the new sizes all along: the same scene size, the same jitter,
// no history in either, so the two are the same picture; and it must not be
// the picture of the run that kept its history (or the test shows nothing).
func TestReviewG315SizeChangeStartsHistoryAgain(t *testing.T) {
	const w, h, at = 480, 320, 20
	run := func(sw, sh, ow, oh int, frame func(p *Post, i int)) []byte {
		var got []byte
		if frame == nil {
			frame = func(*Post, int) {}
		}
		postFramesEach(t, sw, sh, w, h, false, reconChecker, floorAndBox(), func(p *Post) {
			reviewNeutral(p, true)
			p.SetOutputSize(ow, oh)
		}, taaRepeat(logDepthView, at+1), func(i int, pix []byte) {
			if i == at {
				got = pix
			}
		}, frame)
		return got
	}
	drop := func(p *Post, i int) {
		if i == at {
			p.taa.valid = false
		}
	}
	for _, c := range []struct {
		name           string
		sw, sh, ow, oh int // before the change
		tw, th, uw, uh int // after it
		change         func(p *Post)
	}{
		{"the output size, 480×320 to 360×240 over a 240×160 scene", 240, 160, 480, 320, 240, 160, 360, 240, func(p *Post) { p.SetOutputSize(360, 240) }},
		{"the scene's size with no output size, 480×320 to 360×240", 480, 320, 0, 0, 360, 240, 0, 0, func(p *Post) { p.Resize(360, 240) }},
		{"the output size taken away over a 240×160 scene", 240, 160, 480, 320, 240, 160, 0, 0, func(p *Post) { p.SetOutputSize(0, 0) }},
	} {
		changed := run(c.sw, c.sh, c.ow, c.oh, func(p *Post, i int) {
			if i == at {
				c.change(p)
			}
		})
		fresh := run(c.tw, c.th, c.uw, c.uh, drop)
		kept := run(c.tw, c.th, c.uw, c.uh, nil)
		worst, mean := maxDiff(changed, fresh, w, h)
		_, apart := maxDiff(fresh, kept, w, h)
		t.Logf("%s: the frame after is up to %.0f (%.3f on average) from a frame without history; a frame that kept its history is %.2f on average from that", c.name, worst, mean, apart)
		if apart < 2 {
			t.Errorf("%s: the history makes %.2f of difference: the test shows nothing", c.name, apart)
		}
		// One level: the two runs' arithmetic is the same, their targets are not.
		if worst > 1 {
			t.Errorf("%s: the frame after the change is up to %.0f of 255 from a frame without history (%.3f on average): the history was not started again", c.name, worst, mean)
		}
	}
}

// reviewStripes draws dark slabs four pixels wide, four apart, on the mover
// scene's wall, shifted to the right by shift pixels.
func reviewStripes(m *Material, shift float32) func(*Renderer3D) {
	return func(r *Renderer3D) {
		const px = 11.8 * 0.7246 / 240 // a pixel's width at the wall, in metres
		for k := -50; k < 50; k++ {
			x := (float32(k)*8 + shift) * px
			r.DrawMaterial(r.CubeMesh(), core.Mat4Translate(core.V3(x, 1.5, -11.79)).Mul(core.Mat4Scale(core.V3(4*px, 3, 0.02))), m)
		}
	}
}

// A cut under a camera that does not move: the level changes (a striped
// wall becomes the same wall with its stripes where the gaps were) and the
// application says so with ResetHistory. "Nothing Post remembers of the
// frames before holds for the next one": so the frame of the cut, and the
// frames after it, must be the pictures of a run that showed the new wall
// all along and reset its history in the same frame — to the bit, since
// whatever differs between the two runs is something remembered. The
// temporal filter is on at 0.9 too. Without the reset the old stripes stay
// in the picture (the control: every pixel has dark and bright beside it,
// so no clip takes them out). At one size and reconstructed from half of
// it, with motion vectors as View3D asks for.
func TestReviewG315CutForgetsTheSceneBefore(t *testing.T) {
	const cut, frames = 14, 18
	dark := &Material{Color: RGBA{R: 0.06, G: 0.07, B: 0.05, A: 1}, Roughness: 0.8}
	defer dark.Release()
	was, now := reviewStripes(dark, 0), reviewStripes(dark, 4)
	for _, c := range []struct {
		name  string
		scale float32
		recon bool
	}{{"at one size", 1, false}, {"reconstructed from half the size", 0.5, true}} {
		cfg := func(swap, reset bool) moverCfg {
			return moverCfg{still: true, noPosts: true, unnamed: true, velocity: true, frames: frames, scale: c.scale, recon: c.recon,
				set: func(s *PostSettings) { s.Temporal = 0.9 },
				draw: func(i int, r *Renderer3D) {
					if swap && i < cut {
						was(r)
					} else {
						now(r)
					}
				},
				before: func(i int, p *Post, _ *Renderer3D) {
					if reset && i == cut {
						p.ResetHistory()
					}
				}}
		}
		plain := moverFrames(t, cfg(false, true))
		swapped := moverFrames(t, cfg(true, true))
		untold := moverFrames(t, cfg(true, false))
		_, shows := maxDiff(plain[cut-1], swapped[cut-1], moverW, moverH)
		_, lingers := maxDiff(plain[cut], untold[cut], moverW, moverH)
		_, later := maxDiff(plain[cut+3], untold[cut+3], moverW, moverH)
		t.Logf("%s: the two walls differ by %.2f on average in the frame before the cut; without ResetHistory the frame of the cut is still %.2f from the new wall's, and %.2f three frames on", c.name, shows, lingers, later)
		if shows < 5 || lingers < 2 {
			t.Errorf("%s: the walls differ by %.2f and the old one lingers by %.2f without the reset: the test shows nothing", c.name, shows, lingers)
		}
		for f := cut; f < frames; f++ {
			worst, mean := maxDiff(plain[f], swapped[f], moverW, moverH)
			if f == cut || worst > 0 {
				t.Logf("%s, frame %d (cut at %d): up to %.0f, %.4f on average from the run that showed the new wall all along", c.name, f, cut, worst, mean)
			}
			if worst > 0 {
				t.Errorf("%s, frame %d: after ResetHistory the picture still differs by up to %.0f of 255 (%.4f on average) with what was shown before the cut", c.name, f, worst, mean)
			}
		}
	}
}

// reviewMoverVP is the mover scene's camera, and reviewMoverPx where a world
// point lands in its picture, in pixels.
func reviewMoverPx(p core.Vec3) (x, y float64) {
	eye := core.V3(0, 1.6, 0)
	vp := core.Mat4Perspective(0.9, float32(moverW)/float32(moverH), 0.1, 200).Mul(core.Mat4LookAt(eye, core.V3(0, 1.3, -7), core.V3(0, 1, 0)))
	u, v := velUV(vp, p)
	return float64(u) * moverW, float64(v) * moverH
}

// reviewBoxColumns is the first and the last column the mover scene's box
// covers when its middle stands x metres across (0.5 m wide and deep, at
// 7 m).
func reviewBoxColumns(x float32) (lo, hi float64) {
	lo, hi = 1e9, -1e9
	for _, dx := range []float32{-0.25, 0.25} {
		for _, dz := range []float32{-0.25, 0.25} {
			for _, y := range []float32{0, 1.6} {
				px, _ := reviewMoverPx(core.V3(x+dx, y, -7+dz))
				lo, hi = math.Min(lo, px), math.Max(hi, px)
			}
		}
	}
	return lo, hi
}

// A teleport is told for one thing, and the history is invalidated there
// only. The box jumps 3 m; the run that tells the renderer (Teleported) and
// the run that does not draw the same things in the same places, so where
// the box neither stood nor stands (nor throws its shadow) the two must be
// the same picture to the bit in the frame of the jump and after it: a flag
// on one draw may not reach the wall and the floor elsewhere. (The bloom is
// off: it spreads every pixel over the picture.) And Begin turns the flag
// off: a frame that forgets Teleported(false) does not leave the next
// frame's draws without motion.
func TestReviewG315TeleportOnlyThere(t *testing.T) {
	const jump, frames = 12, 17
	base := moverCfg{box: true, stand: true, velocity: true, unnamed: true, frames: frames, jump: jump,
		set: func(s *PostSettings) { s.Bloom = 0 }}
	told := base
	told.told = true
	a, b := moverFrames(t, told), moverFrames(t, base)
	// The box at -1.5 and at 1.5, with its shadow (it falls to the left and
	// away) and the reach of the occlusion and FXAA round both: 1.4 m left
	// and 0.9 m right of each.
	away := func(x int) bool {
		for _, bx := range []float32{-1.5, 1.5} {
			lo, _ := reviewBoxColumns(bx - 1.4)
			_, hi := reviewBoxColumns(bx + 0.9)
			if float64(x) >= lo && float64(x) <= hi {
				return false
			}
		}
		return true
	}
	cols := 0
	for x := 0; x < moverW; x++ {
		if away(x) {
			cols++
		}
	}
	if cols < moverW/4 {
		t.Fatalf("only %d columns are away from the box: the test has nothing to compare", cols)
	}
	for f := jump - 1; f < frames; f++ {
		differ, worst := 0, 0.0
		for y := 0; y < moverH; y++ {
			for x := 0; x < moverW; x++ {
				if !away(x) {
					continue
				}
				i := (y*moverW + x) * 4
				if a[f][i] != b[f][i] || a[f][i+1] != b[f][i+1] || a[f][i+2] != b[f][i+2] {
					differ++
					worst = math.Max(worst, math.Abs(lumAt(a[f], moverW, x, y)-lumAt(b[f], moverW, x, y)))
				}
			}
		}
		if f == jump || differ > 0 {
			t.Logf("frame %d (jump at %d): %d pixels away from the box differ between the told and the untold jump (up to %.0f of 255), of %d columns", f, jump, differ, worst, cols)
		}
		if differ > 0 {
			t.Errorf("frame %d: Teleported on the box changed %d pixels away from it (up to %.0f of 255)", f, differ, worst)
		}
	}
	// Where the box stands after the jump, well inside it, the told frame
	// shows the box and not the wall the history kept there: within a few
	// levels of the picture of a box that always stood there.
	stood := base
	stood.jump = 0
	s := moverFrames(t, stood)
	// (Its front face, three pixels clear of the face's own edges: the
	// narrow side face and the edge between the two are outline, which the
	// docs leave to the clip.)
	lo, top := reviewMoverPx(core.V3(1.25, 1.6, -6.75))
	hi, bottom := reviewMoverPx(core.V3(1.75, 0, -6.75))
	x0, x1, y0, y1 := int(math.Ceil(lo))+3, int(hi)-3, int(math.Ceil(top))+3, int(bottom)-3
	mean, worst := reviewRectDiff(a[jump], s[jump], moverW, x0, y0, x1, y1)
	_, wall := reviewRectDiff(a[jump-1], s[jump-1], moverW, x0, y0, x1, y1)
	t.Logf("inside the box in the frame of the told jump: %.2f on average, up to %.0f from a box that always stood there (the wall that was there a frame before is up to %.0f from it)", mean, worst, wall)
	if wall < 40 {
		t.Errorf("the wall and the box differ by %.0f only: the test shows nothing", wall)
	}
	// A dark box, flat-shaded: 6 levels is a tenth of what the wall would leave.
	if worst > 6 {
		t.Errorf("the teleported box carries the wall's history: up to %.0f of 255 inside it in the frame of the jump", worst)
	}

	g := newVelRig(t)
	floorM := &Material{Color: RGBA{R: 0.5, G: 0.5, B: 0.5, A: 1}, Roughness: 0.9}
	boxM := &Material{Color: RGBA{R: 0.8, G: 0.3, B: 0.2, A: 1}, Roughness: 0.6}
	defer floorM.Release()
	defer boxM.Release()
	floor := core.Mat4Translate(core.V3(0, -0.1, 0)).Mul(core.Mat4Scale(core.V3(30, 0.2, 30)))
	scene := func(left bool) func(r *Renderer3D) {
		return func(r *Renderer3D) {
			r.DrawMaterial(r.CubeMesh(), floor, floorM)
			if left {
				r.Teleported(true) // and never off again
			}
			r.DrawMaterial(r.CubeMesh(), core.Mat4Translate(core.V3(1, 1, 0)), boxM)
		}
	}
	eye, at := core.V3(0, 1, 6), core.V3(0, 1, 0)
	g.frame(eye, at, false, scene(false))
	g.frame(eye, at, false, scene(true))
	if s := g.r.VelocityStats(); s.Unknown != 1 {
		t.Errorf("the frame that teleports the box: %+v, want 1 unknown (the floor, drawn before the flag, is known)", s)
	}
	g.frame(eye, at, false, scene(false))
	if s := g.r.VelocityStats(); s.Unknown != 0 {
		t.Errorf("the frame after a frame that left Teleported on: %+v, want none unknown (Begin turns it off)", s)
	}
	g.want("the frame after, box", core.V3(1, 1, 0.5), 0, 0, 0)
}

// What a thing uncovers and what it covers, frame by frame, under
// reconstruction as at one size. A dark box crosses the striped wall 23
// pixels a frame. The docs: where the history kept a surface nearer than
// any round the pixel now "the history is dropped, not clipped", and "the
// same where a solid thing with no motion of its own written ... has come
// to stand over a farther surface"; "what moves ... is the scene's size
// enlarged". So in the strip the box left in a frame, and in the strip it
// came to cover, the pixels must show what a frame without any history
// shows there: the reference is the same run with its history thrown away
// before every frame (the same scene size, the same jitter). The later
// passes that mix neighbours are off (FXAA, bloom, occlusion), so the two
// differ only by what the resolve took from the history.
//
// The strips are three scene pixels clear of the box's edges in both
// frames: the resolve reads the pixels round each one and two beyond, and
// the docs leave "the rims of things that stand" and "the thing's
// outermost pixel" to the clip. The rim itself (from the edge's own pixel
// to three scene pixels off) is measured apart, behind the box: behind a
// thing that the resolve knows to move (by its motion vectors, or by a
// rectangle named with Renderer3D.Mover) it is no "rim of a thing that
// stands" and is held to the same bound; behind one it cannot know to move
// (no motion vectors, not named) it is reported, not held: see the review.
//
// The bound, 6 of 255 on average over a strip in every frame: the box is
// about 150 levels darker than the wall's bright stripes, so a strip that
// kept a twentieth of the box (or of the wall, on the box) is past it.
func TestReviewG315UncoverAndCover(t *testing.T) {
	const frames, speed = 51, 0.5
	dark := &Material{Color: RGBA{R: 0.06, G: 0.07, B: 0.05, A: 1}, Roughness: 0.8}
	defer dark.Release()
	neutral := func(s *PostSettings) { s.FXAA, s.Bloom, s.AO, s.Sharpen = false, 0, 0, 0 }
	for _, c := range []struct {
		name     string
		scale    float32
		recon    bool
		velocity bool
		named    bool
	}{
		{"one size, motion vectors", 1, false, true, false},
		{"one size, depth alone", 1, false, false, false},
		{"one size, depth alone, the mover named", 1, false, false, true},
		{"half size reconstructed, motion vectors", 0.5, true, true, false},
		{"half size reconstructed, depth alone", 0.5, true, false, false},
		{"half size reconstructed, depth alone, the mover named", 0.5, true, false, true},
		{"0.7 reconstructed, motion vectors", 0.7, true, true, false},
		{"0.4 reconstructed, motion vectors", 0.4, true, true, false},
		{"0.4 reconstructed, depth alone", 0.4, true, false, false},
		{"half size stretched, depth alone", 0.5, false, false, false},
	} {
		cfg := moverCfg{box: true, unnamed: !c.named, speed: speed, frames: frames, velocity: c.velocity, scale: c.scale, recon: c.recon,
			set: neutral, draw: stripes(dark)}
		got := moverFrames(t, cfg)
		none := cfg
		none.before = func(_ int, p *Post, _ *Renderer3D) { p.taa.valid = false }
		ref := moverFrames(t, none)
		clear := int(math.Ceil(3 / float64(c.scale)))  // three scene pixels, in the picture's
		edge := int(math.Ceil(1/float64(c.scale))) + 1 // the edge's own scene pixel
		var worstU, worstC, worstRU, sumU, sumC, sumRU float64
		var atU, atC, n int
		for i := 20; i < frames; i++ {
			x0, x1 := moverBoxX(i-1, speed), moverBoxX(i, speed)
			if x1 <= x0 || moverBoxX(i-2, speed) >= x0 {
				continue // turning, or on its way back
			}
			l0, r0 := reviewBoxColumns(x0)
			l1, r1 := reviewBoxColumns(x1)
			ulo, uhi := int(math.Ceil(l0))+clear, int(l1)-clear // uncovered: left of the box now, inside it a frame ago
			clo, chi := int(math.Ceil(r0))+clear, int(r1)-clear // covered: inside the box now, right of it a frame ago
			if uhi-ulo < 4 || chi-clo < 4 {
				t.Fatalf("frame %d: the strips are %d and %d columns: nothing to probe", i, uhi-ulo, chi-clo)
			}
			u, _ := reviewRectDiff(got[i], ref[i], moverW, ulo, 156, uhi, 184)
			cv, _ := reviewRectDiff(got[i], ref[i], moverW, clo, 156, chi, 184)
			ru, _ := reviewRectDiff(got[i], ref[i], moverW, int(l1)-clear, 156, int(l1)-edge+1, 184)
			sumU, sumC, sumRU = sumU+u, sumC+cv, sumRU+ru
			worstRU = math.Max(worstRU, ru)
			n++
			if u > worstU {
				worstU, atU = u, i
			}
			if cv > worstC {
				worstC, atC = cv, i
			}
		}
		if n < 6 {
			t.Fatalf("%s: %d frames probed", c.name, n)
		}
		f := float64(n)
		t.Logf("%s: from a frame without history, of 255, mean and worst frame: uncovered %.2f, %.2f (frame %d); covered %.2f, %.2f (%d); the rim behind the box (%d to %d pixels off its edge) %.2f, %.2f; %d frames",
			c.name, sumU/f, worstU, atU, sumC/f, worstC, atC, edge, clear, sumRU/f, worstRU, n)
		if worstU > 6 {
			t.Errorf("%s: the wall the box uncovered is %.1f of 255 from a frame without history in frame %d: it carries the box", c.name, worstU, atU)
		}
		if worstC > 6 {
			t.Errorf("%s: the box, where it has just come, is %.1f of 255 from a frame without history in frame %d: it carries the wall", c.name, worstC, atC)
		}
		if (c.velocity || c.named) && worstRU > 6 {
			t.Errorf("%s: behind a box the resolve knows to move, the wall within three scene pixels of it is %.1f of 255 from a frame without history: it carries the box", c.name, worstRU)
		}
	}
}

// A still picture under reconstruction settles and stays settled: no
// drift, no pattern, no growing error over several of the jitter's cycles.
//
// A flat field first: every surface one grey. Whatever the sizes (a whole
// number of output pixels a scene pixel, or not; odd; a cycle past its
// cap), each output pixel is a weighted mean of samples of one colour, so
// the floor must come out as flat as it does at one size, and at the same
// level: any weight that does not sum to one shows as a grid here.
//
// Then the fine checker (squares of two output pixels: one scene pixel at
// half the size) for 192 frames, six cycles. The error against the
// supersampled picture after 192 frames is no more than after 64. The
// yardsticks for the rest are the two pictures the docs compare with, on
// the same checker: anti-aliasing at the picture's own size, and at half
// the size stretched. A settled reconstructed picture must not flicker
// more than half as much again as the one at the picture's size does (the
// mean change from one frame to the next, over a cycle), and its mean
// brightness must be no further from the supersampled picture's than the
// stretched picture's is, by a level. (The first bounds here were one
// level of flicker and two of brightness, set before any run: anti-aliasing
// at the picture's own size changes this checker by 3.9 of 255 a frame,
// with or without this ticket's rules, and a half-size picture is 2.5
// brighter than the supersampled one however it is enlarged.)
//
// And a render scale that follows the frame time: the scene's size
// changing from 0.5 to 0.7 to 0.4 and back while the picture is settled.
// "The history ... is neither reset nor resampled, and the next frame's
// samples land in it at their new spacing": so the frame of a change is no
// more of a step than twice an ordinary frame's, and no further from the
// supersampled picture than the frame before by more than 15%.
func TestReviewG315StillStaysSettled(t *testing.T) {
	const w, h = 480, 320
	flat := func(sw, sh int, recon bool) (lo, hi, mean float64) {
		pix := postFramesSized(t, sw, sh, w, h, false, 0, floorAndBox(), func(p *Post) {
			reviewNeutral(p, true)
			if recon {
				p.SetOutputSize(w, h)
			}
		}, taaRepeat(logDepthView, 40))
		lo, hi = 1e9, -1e9
		n := 0
		for y := 262; y < 314; y++ { // the floor in front of the box
			for x := 20; x < 460; x++ {
				l := lumAt(pix, w, x, y)
				lo, hi, mean = math.Min(lo, l), math.Max(hi, l), mean+l
				n++
			}
		}
		return lo, hi, mean / float64(n)
	}
	_, _, level := flat(w, h, false)
	for _, c := range [][2]int{{240, 160}, {336, 224}, {192, 128}, {161, 107}, {96, 64}, {479, 319}, {31, 21}} {
		lo, hi, mean := flat(c[0], c[1], true)
		t.Logf("a flat floor reconstructed from %d×%d: %.2f to %.2f, mean %.2f (at one size: %.2f)", c[0], c[1], lo, hi, mean, level)
		if hi-lo > 1 || math.Abs(mean-level) > 1 {
			t.Errorf("a flat floor reconstructed from %d×%d is not flat, or not at its level: %.2f to %.2f, mean %.2f, want %.2f", c[0], c[1], lo, hi, mean, level)
		}
	}

	ref := taaSupersampled2(t, w, h, 8)
	// settled runs the fine checker for frames frames and returns chosen
	// frames, and the mean change a frame over the last 32.
	settled := func(sw, sh int, recon bool, frames int, keep ...int) (pics map[int][]byte, step float64) {
		pics = map[int][]byte{}
		var prev []byte
		postFramesEach(t, sw, sh, w, h, false, reconChecker, floorAndBox(), func(p *Post) {
			reviewNeutral(p, true)
			if recon {
				p.SetOutputSize(w, h)
			}
		}, taaRepeat(logDepthView, frames), func(i int, pix []byte) {
			for _, k := range keep {
				if k == i {
					pics[i] = pix
				}
			}
			if i >= frames-32 {
				_, d := maxDiff(prev, pix, w, h)
				step += d / 32
			}
			prev = pix
		})
		return pics, step
	}
	rec, stepRec := settled(w/2, h/2, true, 192, 63, 191)
	one, stepOne := settled(w, h, false, 96, 95)
	str, stepStr := settled(w/2, h/2, false, 96, 95)
	_, e64 := maxDiff(ref, rec[63], w, h)
	_, e192 := maxDiff(ref, rec[191], w, h)
	mRef, mRec, mOne, mStr := reviewMeanLum(ref, w, h), reviewMeanLum(rec[191], w, h), reviewMeanLum(one[95], w, h), reviewMeanLum(str[95], w, h)
	t.Logf("the fine checker reconstructed from half the size: error against the supersampled picture %.2f after 64 frames, %.2f after 192", e64, e192)
	t.Logf("mean change from one settled frame to the next: %.3f reconstructed, %.3f at the picture's size, %.3f at half the size stretched", stepRec, stepOne, stepStr)
	t.Logf("mean brightness: %.2f reconstructed, %.2f at the picture's size, %.2f stretched, %.2f supersampled", mRec, mOne, mStr, mRef)
	if e192 > e64*1.05+0.1 {
		t.Errorf("the settled picture drifts: error %.2f after 192 frames, %.2f after 64", e192, e64)
	}
	if stepRec > stepOne*1.5 {
		t.Errorf("the settled reconstructed picture flickers: %.3f of 255 a frame on average, %.3f at the picture's own size", stepRec, stepOne)
	}
	if math.Abs(mRec-mRef) > math.Abs(mStr-mRef)+1 {
		t.Errorf("the reconstructed picture's brightness is %.2f, the supersampled picture's %.2f (stretched: %.2f)", mRec, mRef, mStr)
	}

	changes := map[int][2]int{64: {336, 224}, 96: {192, 128}, 128: {240, 160}, 160: {337, 223}}
	var prev []byte
	var ordinary float64
	stepAt, errAt, errBefore := map[int]float64{}, map[int]float64{}, map[int]float64{}
	postFramesEach(t, w/2, h/2, w, h, false, reconChecker, floorAndBox(), func(p *Post) {
		reviewNeutral(p, true)
		p.SetOutputSize(w, h)
	}, taaRepeat(logDepthView, 176), func(i int, pix []byte) {
		if i >= 48 && i < 64 {
			_, d := maxDiff(prev, pix, w, h)
			ordinary += d / 16
		}
		if _, ok := changes[i]; ok {
			_, stepAt[i] = maxDiff(prev, pix, w, h)
			_, errAt[i] = maxDiff(ref, pix, w, h)
			_, errBefore[i] = maxDiff(ref, prev, w, h)
		}
		prev = pix
	}, func(p *Post, i int) {
		if c, ok := changes[i]; ok {
			p.Resize(c[0], c[1])
		}
	})
	for _, i := range []int{64, 96, 128, 160} {
		c := changes[i]
		t.Logf("the scene's size to %d×%d at frame %d: the frame differs from the one before by %.2f (an ordinary frame: %.2f); error against the supersampled picture %.2f, %.2f before", c[0], c[1], i, stepAt[i], ordinary, errAt[i], errBefore[i])
		if stepAt[i] > ordinary*2 {
			t.Errorf("the scene's size to %d×%d: the frame of the change is %.2f of 255 from the one before, an ordinary frame %.2f", c[0], c[1], stepAt[i], ordinary)
		}
		if errAt[i] > errBefore[i]*1.15 {
			t.Errorf("the scene's size to %d×%d: the frame of the change is %.2f from the supersampled picture, the one before %.2f", c[0], c[1], errAt[i], errBefore[i])
		}
	}
}

// The sizes at the edges of what SetOutputSize takes. The docs: "a still
// picture gains detail a stretched one never has; what moves ... is the
// scene's size enlarged, as it was". So against the picture's size
// supersampled, a still reconstructed picture must be nearer than the same
// scene stretched with anti-aliasing where there is detail to gain (0.7:
// not a whole number of output pixels a scene pixel), and must at least
// not be further where the cycle's cap leaves output pixels without a
// sample of their own for many frames (a quarter and an eighth of the size
// each way: 16 and 64 output pixels a scene pixel, 64 samples a cycle).
// An output smaller than the scene is taken too (nothing says it is not):
// it must be a picture of the scene, no further from the supersampled
// picture of its size than twice what the scene's size stretched down by
// the last pass is.
func TestReviewG315ExtremeRatios(t *testing.T) {
	const w, h = 480, 320
	ref := taaSupersampled2(t, w, h, 8)
	errs := gpu.ErrorCount()
	for _, c := range []struct {
		sw, sh, frames int
		most           float64 // of the stretched picture's error
	}{{336, 224, 64, 0.95}, {120, 80, 128, 1.02}, {60, 40, 128, 1.02}} {
		_, eStr := maxDiff(ref, reconRun(t, c.sw, c.sh, true, false, c.frames), w, h)
		_, eRec := maxDiff(ref, reconRun(t, c.sw, c.sh, true, true, c.frames), w, h)
		t.Logf("the scene at %d×%d, %d still frames: error against the supersampled picture %.2f reconstructed, %.2f stretched", c.sw, c.sh, c.frames, eRec, eStr)
		if eRec > eStr*c.most {
			t.Errorf("the scene at %d×%d: reconstructed %.2f from the supersampled picture, stretched %.2f (bound: %.2f of it)", c.sw, c.sh, eRec, eStr, c.most)
		}
	}
	const dw, dh = 240, 160
	small := taaSupersampled2(t, dw, dh, 8)
	down := func(recon bool) []byte {
		return postFramesSized(t, w, h, dw, dh, false, reconChecker, floorAndBox(), func(p *Post) {
			reviewNeutral(p, true)
			if recon {
				p.SetOutputSize(dw, dh)
			}
		}, taaRepeat(logDepthView, 48))
	}
	_, eLast := maxDiff(small, down(false), dw, dh)
	_, eOut := maxDiff(small, down(true), dw, dh)
	t.Logf("a %d×%d scene shown at %d×%d: error against that size supersampled %.2f with the output size set, %.2f reduced by the last pass", w, h, dw, dh, eOut, eLast)
	if eOut > eLast*2 {
		t.Errorf("an output smaller than the scene: %.2f from the supersampled picture, %.2f when the last pass reduces it", eOut, eLast)
	}
	if n := gpu.ErrorCount() - errs; n != 0 {
		t.Errorf("%d GPU errors", n)
	}
}

// reviewPlaneWGSL draws a plane at one depth over the whole target, tested
// against the depth and not written to it: bright green where the scene is
// further than the plane.
const reviewPlaneWGSL = `
struct U { z : vec4f };
@group(0) @binding(0) var<uniform> u : U;
@vertex fn vs(@builtin(vertex_index) i : u32) -> @builtin(position) vec4f {
    var p = array<vec2f, 3>(vec2f(-1.0, -1.0), vec2f(3.0, -1.0), vec2f(-1.0, 3.0));
    return vec4f(p[i], u.z.x, 1.0);
}
@fragment fn fs() -> @location(0) vec4f { return vec4f(0.0, 0.5, 0.0, 1.0); }
`

// The depth AfterLight gets while an output size is reconstructed is "at
// that size, from a pass of its own", and what the hook draws is tested
// against it. It must be the depth of the picture the hook draws over:
// the reconstructed picture shows the scene where it is without the
// jitter, so the depth must put an edge where the picture has it, to
// within the scene pixel it was sampled at, and must not follow the
// jitter round (a sign wrong in the pass moves it by twice the jitter:
// up to a scene pixel either way).
//
// A plane 10.6 m from the eye is drawn by the hook: it covers the floor
// behind the box and leaves the box's front (7.6 to 8.9 m). The box's left
// and right edges in each frame's mask, averaged over 48 rows (the edges
// lean by four pixels over them, so a scene pixel's rounding averages
// out), are held against the same mask at the picture's size without
// anti-aliasing, which has no jitter: within 0.75 of an output pixel in
// every frame of two cycles. That is half an output pixel, by which a
// frame's depth (constant over a scene pixel, its lattice displaced by the
// frame's jitter) lands off the picture's own pixels, and a quarter for the
// rows; a depth that followed the jitter the wrong way would be up to two
// output pixels off at half the size. (The first bound was 0.6, set before
// the run without the half pixel of rounding onto the output's grid; the
// frames' deviations follow that rounding exactly, and not the jitter.)
// At one size the hook gets the scene's own jittered depth, as before the
// ticket, and its edges move with the jitter, half a pixel either way:
// measured for comparison.
func TestReviewG315AfterLightDepthIsThePictures(t *testing.T) {
	const w, h = 480, 320
	dev, q := headlessDevice(t)
	mod, err := dev.CreateShaderModuleWGSL("review-plane", reviewPlaneWGSL)
	if err != nil {
		t.Fatal(err)
	}
	defer mod.Release()
	pl, err := dev.CreateRenderPipeline(&gpu.RenderPipelineDesc{Shader: mod, VertexEntry: "vs", FragmentEntry: "fs",
		Format: gpu.FormatRGBA16Float, DepthTest: true, DepthNoWrite: true})
	if err != nil {
		t.Fatal(err)
	}
	defer pl.Release()
	ub := dev.CreateBuffer(gpu.BufferUniform|gpu.BufferCopyDst, 16)
	defer ub.Release()
	proj := core.Mat4Perspective(0.9, float32(w)/float32(h), 0.1, 100)
	c := proj.MulVec4(core.V4(0, 0, -10.6, 1))
	q.WriteBuffer(ub, 0, floatBytes([]float32{c.Z / c.W, 0, 0, 0}))
	lay := pl.BindGroupLayout(0)
	bg := dev.CreateBindGroup(lay, gpu.BindGroupEntry{Binding: 0, Buffer: ub})
	lay.Release()
	defer bg.Release()
	hook := func(enc *gpu.CommandEncoder, color, depth *gpu.TextureView) {
		rp := enc.BeginRenderPassOver(color, depth)
		rp.SetPipeline(pl)
		rp.SetBindGroup(0, bg)
		rp.Draw(3, 1, 0, 0)
		rp.End()
	}
	// The rows of the box's front between 1.2 m and 2.5 m up.
	vp := proj.Mul(logDepthView)
	_, v0 := velUV(vp, core.V3(0, 2.5, 1.5))
	_, v1 := velUV(vp, core.V3(0, 1.2, 1.5))
	y0, y1 := int(v0*h)+1, int(v1*h)
	green := func(pix []byte, x, y int) bool {
		i := (y*w + x) * 4
		return int(pix[i+1]) > int(pix[i])+40
	}
	// edges is the mean column of the box's left and right edge in the mask.
	edges := func(pix []byte) (left, right float64) {
		for y := y0; y < y1; y++ {
			l, r := w/2, w/2
			for l > 0 && !green(pix, l-1, y) {
				l--
			}
			for r < w-1 && !green(pix, r+1, y) {
				r++
			}
			left += float64(l)
			right += float64(r + 1)
		}
		n := float64(y1 - y0)
		return left / n, right / n
	}
	run := func(sw, sh int, taa, recon bool, frames int, each func(i int, pix []byte)) {
		postFramesEach(t, sw, sh, w, h, false, 0, floorAndBox(), func(p *Post) {
			reviewNeutral(p, taa)
			if recon {
				p.SetOutputSize(w, h)
			}
			p.AfterLight = hook
		}, taaRepeat(logDepthView, frames), each)
	}
	var tl, tr float64
	run(w, h, false, false, 1, func(_ int, pix []byte) { tl, tr = edges(pix) })
	t.Logf("without anti-aliasing the mask leaves the box from column %.2f to %.2f, rows %d to %d", tl, tr, y0, y1)
	if tr-tl < 60 || tr-tl > 200 || y1-y0 < 30 {
		t.Fatalf("the mask shows the box from column %.1f to %.1f over %d rows: not the scene the test expects", tl, tr, y1-y0)
	}
	errs := gpu.ErrorCount()
	for _, c := range []struct {
		name   string
		sw, sh int
		recon  bool
		frames int
		held   bool
	}{
		{"at one size (the scene's jittered depth)", w, h, false, 16, false},
		{"reconstructed from half the size", w / 2, h / 2, true, 64, true},
		{"reconstructed from 0.4 of the size", 192, 128, true, 100, true},
		{"reconstructed from 0.7 of the size", 336, 224, true, 34, true},
	} {
		worst, at := 0.0, 0
		var sumL, sumR float64
		run(c.sw, c.sh, true, c.recon, c.frames, func(i int, pix []byte) {
			l, r := edges(pix)
			sumL, sumR = sumL+l-tl, sumR+r-tr
			if d := math.Max(math.Abs(l-tl), math.Abs(r-tr)); d > worst {
				worst, at = d, i
			}
		})
		f := float64(c.frames)
		t.Logf("%s: the box's edges in what AfterLight drew are up to %.2f output pixels from where they are without jitter (frame %d); over %d frames the left edge is %.2f off on average, the right %.2f", c.name, worst, at, c.frames, sumL/f, sumR/f)
		if c.held && worst > 0.75 {
			t.Errorf("%s: the depth AfterLight is given puts the box's edge %.2f output pixels from where the picture has it (frame %d)", c.name, worst, at)
		}
	}
	if n := gpu.ErrorCount() - errs; n != 0 {
		t.Errorf("%d GPU errors", n)
	}
}

// reviewView is a Renderer3D, a Post and a View3D of one device, for the
// View3D tests.
type reviewView struct {
	t    *testing.T
	dev  *gpu.Device
	q    *gpu.Queue
	r2   *Renderer2D
	r3   *Renderer3D
	post *Post
	v    *View3D
	mats []*Material
}

func newReviewView(t *testing.T, w, h int) *reviewView {
	t.Helper()
	g := &reviewView{t: t}
	g.dev, g.q = headlessDevice(t)
	var err error
	if g.r2, err = New2D(g.dev, g.q, gpu.FormatRGBA8Unorm); err != nil {
		t.Fatal(err)
	}
	if g.r3, err = New3D(g.dev, g.q, gpu.FormatRGBA16Float); err != nil {
		t.Fatal(err)
	}
	fs := DefaultFrameSettings()
	fs.Tonemap = TonemapHDR
	fs.Sun = RGBA{R: 2, G: 2, B: 2, A: 1}
	g.r3.SetFrameSettings(fs)
	g.r3.SetShadowArea(core.V3(0, 0, 0), 12)
	if g.post, err = NewPost(g.dev, g.q, gpu.FormatRGBA8Unorm); err != nil {
		t.Fatal(err)
	}
	s := &g.post.Settings
	s.AutoExposure, s.Bloom, s.Grain, s.Vignette, s.ChromaticAberration, s.AO, s.FXAA = 0, 0, 0, 0, 0, 0, false
	s.TAA = true
	g.v = NewView3D(g.dev, g.r2, gpu.FormatRGBA8Unorm)
	g.v.Post = g.post
	g.v.Clear = gpu.Color{A: 1}
	g.v.Resize(w, h)
	g.mats = []*Material{
		{Color: RGBA{R: 0.25, G: 0.25, B: 0.25, A: 1}, Roughness: 0.9},
		{Color: RGBA{R: 0.1, G: 0.1, B: 0.12, A: 1}, Roughness: 0.9},
	}
	t.Cleanup(func() {
		for _, m := range g.mats {
			m.Release()
		}
		g.r3.setPostViews(nil, nil)
		g.v.Release()
		g.post.Release()
		g.r3.Release()
		g.r2.Release()
	})
	return g
}

var reviewEye = core.V3(0, 1, 6)

// vp is the view's camera for its size now.
func (g *reviewView) camera() (proj, view core.Mat4) {
	w, h := g.v.PixelSize()
	return core.Mat4Perspective(0.8, float32(w)/float32(h), 0.1, 100), core.Mat4LookAt(reviewEye, core.V3(0, 1, 0), core.V3(0, 1, 0))
}

// frame draws a floor, a box to the right and, when asked, two puffs of
// glowing smoke: one in the open to the left, one a metre behind the box.
func (g *reviewView) frame(smoke bool) {
	g.t.Helper()
	proj, view := g.camera()
	g.post.Projection, g.post.View = proj, view
	g.r3.Begin(proj.Mul(view), core.V3(0.3, -1, -0.5), reviewEye)
	g.r3.DrawMaterial(g.r3.CubeMesh(), core.Mat4Translate(core.V3(0, -0.1, 0)).Mul(core.Mat4Scale(core.V3(30, 0.2, 30))), g.mats[0])
	g.r3.DrawMaterial(g.r3.CubeMesh(), core.Mat4Translate(core.V3(1.2, 1, 0)).Mul(core.Mat4Scale(core.V3(1.2, 1.2, 0.2))), g.mats[1])
	if smoke {
		g.r3.SetParticles([]particles.Sprite{
			{Pos: particles.Vec3{X: -1.2, Y: 1, Z: 0}, Radius: 0.35, Color: [3]float32{1, 1, 1}, Alpha: 0.95, Emit: 3, Seed: 0.3},
			{Pos: particles.Vec3{X: 1.2, Y: 1, Z: -1}, Radius: 0.3, Color: [3]float32{1, 1, 1}, Alpha: 0.95, Emit: 3, Seed: 0.6},
		})
	} else {
		g.r3.SetParticles(nil)
	}
	enc := g.dev.CreateCommandEncoder()
	if err := g.v.Render(enc, g.r3); err != nil {
		g.t.Fatal(err)
	}
	g.q.Submit(enc.Finish())
}

func (g *reviewView) read() []byte {
	g.t.Helper()
	img, err := g.v.ReadImage(g.q)
	if err != nil {
		g.t.Fatal(err)
	}
	return img.Pix
}

// View3D through its sizes at run time, with particles (which View3D has
// Post draw after the resolve, against the depth) and with rain: the
// render scale stepping down and up (a dynamic resolution), Reconstruct
// switched off and on, the view resized, TAA switched off and on. After
// every frame: no GPU error; the scene's size is the view's times the
// scale; the output size is the view's own exactly while Reconstruct, TAA
// and a scale below 1 hold together, else the scene's; the puff in the open
// is in the picture, where it stands; the puff behind the box is not (the
// depth the particles are tested against is the picture's, at whatever
// size it is).
func TestReviewG315View3DSizesAtRunTime(t *testing.T) {
	type step struct {
		at   int
		name string
		do   func(g *reviewView)
	}
	steps := []step{
		{0, "scale 0.5, reconstructed", func(g *reviewView) { g.v.RenderScale, g.v.Reconstruct = 0.5, true }},
		{8, "scale 0.75", func(g *reviewView) { g.v.RenderScale = 0.75 }},
		{16, "scale 1", func(g *reviewView) { g.v.RenderScale = 1 }},
		{22, "scale 0.3", func(g *reviewView) { g.v.RenderScale = 0.3 }},
		{30, "Reconstruct off", func(g *reviewView) { g.v.Reconstruct = false }},
		{36, "Reconstruct on, the view 401×299", func(g *reviewView) { g.v.Reconstruct = true; g.v.Resize(401, 299) }},
		{44, "TAA off", func(g *reviewView) { g.post.Settings.TAA = false }},
		{50, "TAA on, rain", func(g *reviewView) {
			g.post.Settings.TAA = true
			fs := DefaultFrameSettings()
			fs.Tonemap, fs.Sun, fs.Rain = TonemapHDR, RGBA{R: 2, G: 2, B: 2, A: 1}, 0.6
			g.r3.SetFrameSettings(fs)
		}},
		{56, "scale 0.6", func(g *reviewView) { g.v.RenderScale = 0.6 }},
	}
	const frames = 62
	run := func(smoke bool) (pics [][]byte, sizes [][2]int) {
		g := newReviewView(t, 320, 240)
		errs := gpu.ErrorCount()
		for i := 0; i < frames; i++ {
			for _, s := range steps {
				if s.at == i {
					s.do(g)
				}
			}
			g.frame(smoke)
			pw, ph := g.v.PixelSize()
			sc := g.v.RenderScale
			rw, rh := max(int(float32(pw)*sc+0.5), 1), max(int(float32(ph)*sc+0.5), 1)
			ww, wh := rw, rh
			if g.v.Reconstruct && g.post.Settings.TAA && (rw != pw || rh != ph) {
				ww, wh = pw, ph
			}
			if a, b := g.post.Size(); a != rw || b != rh {
				t.Errorf("frame %d: the scene's size is %d×%d, want %d×%d", i, a, b, rw, rh)
			}
			if a, b := g.post.OutputSize(); a != ww || b != wh {
				t.Errorf("frame %d (scale %.2f, Reconstruct %v, TAA %v): the output size is %d×%d, want %d×%d", i, sc, g.v.Reconstruct, g.post.Settings.TAA, a, b, ww, wh)
			}
			if err := g.post.Err(); err != nil {
				t.Errorf("frame %d: Post.Err: %v", i, err)
			}
			if n := gpu.ErrorCount() - errs; n != 0 {
				t.Errorf("frame %d: %d GPU errors", i, n)
				errs = gpu.ErrorCount()
			}
			pics = append(pics, g.read())
			sizes = append(sizes, [2]int{pw, ph})
		}
		return pics, sizes
	}
	with, sizes := run(true)
	without, _ := run(false)
	for i := range with {
		w, h := sizes[i][0], sizes[i][1]
		vp := core.Mat4Perspective(0.8, float32(w)/float32(h), 0.1, 100).Mul(core.Mat4LookAt(reviewEye, core.V3(0, 1, 0), core.V3(0, 1, 0)))
		at := func(p core.Vec3) (int, int) {
			u, v := velUV(vp, p)
			return int(u * float32(w)), int(v * float32(h))
		}
		// The puff in the open: brighter than the frame without it over its
		// middle (a third of its radius, about 5 pixels each way).
		x, y := at(core.V3(-1.2, 1, 0))
		var gain float64
		n := 0
		for j := y - 5; j <= y+5; j++ {
			for k := x - 5; k <= x+5; k++ {
				gain += lumAt(with[i], w, k, j) - lumAt(without[i], w, k, j)
				n++
			}
		}
		gain /= float64(n)
		// The puff behind the box: the box's middle is as without it.
		bx, by := at(core.V3(1.2, 1, 0.1))
		hidden, _ := reviewRectDiff(with[i], without[i], w, bx-8, by-8, bx+9, by+9)
		if i%6 == 1 || (gain < 25 && i > 0) || hidden > 2 {
			t.Logf("frame %d: the puff in the open adds %.1f of 255 where it stands; the box in front of the other changes by %.2f", i, gain, hidden)
		}
		// (The first frame with particles is TestReviewG315View3DParticlesFirstFrame's.)
		if gain < 25 && i > 0 {
			t.Errorf("frame %d: the puff in the open adds %.1f of 255 where it stands: it is not in the picture", i, gain)
		}
		if hidden > 2 {
			t.Errorf("frame %d: the box changes by %.2f of 255 with a puff behind it: the puff shows through", i, hidden)
		}
	}

	// What is drawn after the resolve is drawn with the scene's jittered
	// projection and is in no history: how far the puff's place in the
	// picture moves from frame to frame under a still camera (the centre of
	// the light it adds, over the frames of one setting).
	wander := func(from, to int) (dx, dy float64) {
		xlo, xhi, ylo, yhi := 1e9, -1e9, 1e9, -1e9
		for i := from; i < to; i++ {
			w, h := sizes[i][0], sizes[i][1]
			var sx, sy, sw float64
			for y := 0; y < h; y++ {
				for x := 0; x < w/2; x++ {
					if d := lumAt(with[i], w, x, y) - lumAt(without[i], w, x, y); d > 4 {
						sx, sy, sw = sx+d*float64(x), sy+d*float64(y), sw+d
					}
				}
			}
			if sw == 0 {
				continue
			}
			xlo, xhi = math.Min(xlo, sx/sw), math.Max(xhi, sx/sw)
			ylo, yhi = math.Min(ylo, sy/sw), math.Max(yhi, sy/sw)
		}
		return xhi - xlo, yhi - ylo
	}
	for _, c := range []struct {
		name     string
		from, to int
	}{{"scale 0.5 reconstructed", 2, 8}, {"scale 0.75 reconstructed", 10, 16}, {"scale 1", 17, 22}, {"scale 0.3 reconstructed", 24, 30}, {"scale 0.3 stretched", 31, 36}, {"TAA off", 45, 50}} {
		dx, dy := wander(c.from, c.to)
		t.Logf("%s: over frames %d to %d the puff's centre moves %.2f pixels across and %.2f down the view", c.name, c.from, c.to-1, dx, dy)
	}
}

// Particles in the frame they first appear. View3D has Post draw them after
// the resolve (AfterLight); with Reconstruct that costs a depth pass, so the
// view leaves the hook out "when there is nothing for RenderRain to draw".
// A puff that lives for one frame (a muzzle flash, the first frame of any
// effect when no other particle is alive) must be in that frame's picture
// with Reconstruct as it is without, at a scale below 1 and at 1; and it
// must be gone from the next frame (what is drawn after the resolve is in
// no history).
func TestReviewG315View3DParticlesFirstFrame(t *testing.T) {
	const w, h, flash = 320, 240, 6
	for _, c := range []struct {
		name  string
		scale float32
		recon bool
	}{{"scale 0.5 stretched", 0.5, false}, {"scale 0.5 reconstructed", 0.5, true}, {"scale 1, Reconstruct set", 1, true}} {
		run := func(smoke bool) (at, after []byte) {
			g := newReviewView(t, w, h)
			g.v.RenderScale, g.v.Reconstruct = c.scale, c.recon
			for i := 0; i <= flash+1; i++ {
				g.frame(smoke && i == flash)
				switch i {
				case flash:
					at = g.read()
				case flash + 1:
					after = g.read()
				}
			}
			return at, after
		}
		with, next := run(true)
		without, plain := run(false)
		vp := core.Mat4Perspective(0.8, float32(w)/float32(h), 0.1, 100).Mul(core.Mat4LookAt(reviewEye, core.V3(0, 1, 0), core.V3(0, 1, 0)))
		u, v := velUV(vp, core.V3(-1.2, 1, 0))
		x, y := int(u*w), int(v*h)
		gain := func(a, b []byte) float64 {
			var s float64
			for j := y - 5; j <= y+5; j++ {
				for k := x - 5; k <= x+5; k++ {
					s += lumAt(a, w, k, j) - lumAt(b, w, k, j)
				}
			}
			return s / 121
		}
		shown, left := gain(with, without), gain(next, plain)
		t.Logf("%s: a puff that lives one frame adds %.1f of 255 where it stands in that frame, %.1f in the next", c.name, shown, left)
		if shown < 25 {
			t.Errorf("%s: a puff that lives one frame adds %.1f of 255 to that frame: it is not drawn", c.name, shown)
		}
		if math.Abs(left) > 2 {
			t.Errorf("%s: the frame after the puff still differs by %.1f of 255 where it stood", c.name, left)
		}
	}
}

// A frame through View3D and Post with TAA allocates what it did (the
// command encoder and Post's uniforms: allocs_test.go) when the output size
// is reconstructed, with particles (so that AfterLight and its depth pass
// run) and without: the framework's hot paths allocate nothing of their
// own, and reconstruction adds passes to every frame.
func TestReviewG315AllocsReconstructing(t *testing.T) {
	measure := func(recon, smoke bool) float64 {
		g := newReviewView(t, 256, 192)
		g.v.RenderScale, g.v.Reconstruct = 0.5, recon
		return frameAllocs(func() { g.frame(smoke) })
	}
	for _, smoke := range []bool{false, true} {
		plain, rec := measure(false, smoke), measure(true, smoke)
		t.Logf("View3D frame through Post with TAA at scale 0.5 (particles %v): %.0f allocs stretched, %.0f reconstructed", smoke, plain, rec)
		if rec > plain {
			t.Errorf("particles %v: a reconstructed frame allocates %.0f, a stretched one %.0f", smoke, rec, plain)
		}
	}
}
