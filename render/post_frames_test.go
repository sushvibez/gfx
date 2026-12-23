//go:build !js

package render

// Temporal anti-aliasing frame by frame: a camera pan, thin wires, a rigid
// and a skinned mover, cut-out cards and translucent things are stepped
// for a fixed number of frames, with the scene at the picture's size and
// at half of it each way reconstructed (Post.SetOutputSize), and every
// frame after the first few is held to stated bounds: no trail (stray
// pixels against the same frame without anti-aliasing), no drift (mean
// difference from it) and, under a still camera, no flicker (change from
// the frame before).

import (
	"math"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render/particles"
)

// frameBound is what every frame of a run is held to, from frame 8 on:
// stray pixels (strayPixels: of 153,600), the mean difference from the
// frame as it is, and the mean change from the frame before (0: not held,
// the camera moves).
type frameBound struct {
	stray       int
	err, change float64
}

// moverFramesHeld runs cfg with anti-aliasing at the picture's size
// (bounds[0]) and at half of it each way, reconstructed (bounds[1]), and
// holds every frame from frame 8 on to the bounds, against the same frames
// without anti-aliasing at the picture's size. quiet, when not empty, is a
// part of the picture nothing moves in (x0, y0, x1, y1): no pixel of it
// may change by more than quietStep from one frame to the next.
func moverFramesHeld(t *testing.T, name string, cfg moverCfg, frames int, bounds [2]frameBound, quiet [4]int, quietStep float64) {
	t.Helper()
	const from = 8
	ref := cfg
	ref.frames = frames
	ref.set = func(s *PostSettings) { s.TAA = false }
	rf := moverFrames(t, ref)
	for k, size := range []string{"at the picture's size", "at half the size, reconstructed"} {
		c := cfg
		c.frames = frames
		if k == 1 {
			c.scale, c.recon = 0.5, true
		}
		got := moverFrames(t, c)
		b := bounds[k]
		var stray, strayAt int
		var werr, wchange, wquiet float64
		for f := from; f < frames; f++ {
			h, cl := strayPixels(got[f], rf[f], moverW, moverH)
			if h+cl > stray {
				stray, strayAt = h+cl, f
			}
			_, e := maxDiff(got[f], rf[f], moverW, moverH)
			werr = math.Max(werr, e)
			_, d := maxDiff(got[f], got[f-1], moverW, moverH)
			wchange = math.Max(wchange, d)
			for y := quiet[1]; y < quiet[3]; y++ {
				for x := quiet[0]; x < quiet[2]; x++ {
					wquiet = math.Max(wquiet, math.Abs(lumAt(got[f], moverW, x, y)-lumAt(got[f-1], moverW, x, y)))
				}
			}
			if h+cl > b.stray {
				t.Errorf("%s, %s, frame %d: %d stray pixels (%d bright, %d dark), more than %d", name, size, f, h+cl, h, cl, b.stray)
			}
			if e > b.err {
				t.Errorf("%s, %s, frame %d: %.2f on average from the frame as it is, more than %.2f", name, size, f, e, b.err)
			}
			if b.change > 0 && d > b.change {
				t.Errorf("%s, %s, frame %d: %.2f on average from the frame before, more than %.2f", name, size, f, d, b.change)
			}
		}
		t.Logf("%s, %s, frames %d to %d: at most %d stray pixels in a frame (frame %d; bound %d), %.2f from the frame as it is (%.2f), %.2f from the frame before (%.2f); where nothing moves no pixel changes by more than %.0f (%.0f)",
			name, size, from, frames-1, stray, strayAt, b.stray, werr, b.err, wchange, b.change, wquiet, quietStep)
		if quiet[2] > quiet[0] && wquiet > quietStep {
			t.Errorf("%s, %s: a pixel where nothing moves changed by %.0f in a frame, more than %.0f", name, size, wquiet, quietStep)
		}
		moverPNG(t, "frames-"+name+"-"+[]string{"full", "half"}[k]+".png", 2, rf[strayAt], got[strayAt])
	}
}

// A rigid box and a skinned, animated figure (the generated chain, with
// swinging limbs) walk across a still camera's view with motion vectors
// on: frame by frame no trail, no drift, and the wall and the floor they
// have not reached do not flicker.
func TestTAAFramesMovers(t *testing.T) {
	long(t)
	// The right of the picture, which neither reaches in 48 frames, above
	// the floor's far edge and below the wall's top.
	quiet := [4]int{300, 120, 470, 300}
	moverFramesHeld(t, "a moving box", moverCfg{box: true, velocity: true}, 48,
		[2]frameBound{{2, 0.4, 0.5}, {3, 0.5, 0.5}}, quiet, 12)
	moverFramesHeld(t, "a skinned figure", moverCfg{velocity: true}, 48,
		[2]frameBound{{8, 0.6, 1.1}, {8, 0.7, 1.1}}, quiet, 12)
}

// A camera turning past a field of thin and thick posts at three depths,
// about a pixel and a half a frame, and the same posts under a still
// camera: frame by frame no trail in the turn, and no flicker at rest.
func TestTAAFramesPan(t *testing.T) {
	long(t)
	moverFramesHeld(t, "a camera pan", moverCfg{still: true, velocity: true, pan: 0.004}, 48,
		[2]frameBound{{2, 1.7, 0}, {3, 2.5, 0}}, [4]int{}, 0)
	moverFramesHeld(t, "still posts", moverCfg{still: true, velocity: true}, 48,
		[2]frameBound{{6, 2.0, 0.5}, {6, 2.2, 0.7}}, [4]int{}, 0)
}

// Foliage, as far as the suite has any: a row of cards with an
// alpha-cutout texture (a checker of holes about three pixels across),
// swaying from their feet in front of the wall. The holes are cut in the
// motion target as in the picture (the same fragment stage discards
// them), so what shows through keeps the wall's motion.
func TestTAAFramesCutout(t *testing.T) {
	long(t)
	moverFramesHeld(t, "swaying cut-out cards", cutoutCards(), 40, [2]frameBound{{40, 3, 3}, {40, 4, 3}}, [4]int{}, 0)
}

// cutoutCards is the mover scene with TestTAAFramesCutout's cards in the
// walker's place, and motion vectors on.
func cutoutCards() moverCfg {
	var leaf *Material
	var holes *Image3D
	cfg := moverCfg{still: true, noPosts: true, velocity: true}
	cfg.draw = func(i int, r *Renderer3D) {
		if leaf == nil {
			const n = 8
			pix := make([]byte, n*n*4)
			for y := range n {
				for x := range n {
					a := byte(255)
					if (x/2+y/2)%2 == 0 {
						a = 0
					}
					copy(pix[(y*n+x)*4:], []byte{40, 90, 30, a})
				}
			}
			holes = r.NewImage3DMipmapped(n, n, pix)
			leaf = &Material{Albedo: holes, UVScale: 6, AlphaCutoff: 0.5, DoubleSided: true, Roughness: 0.9}
		}
		for k := 0; k < 9; k++ {
			fk := float32(k)
			sway := 0.12 * float32(math.Sin(float64(i)*0.25+float64(k)))
			card := core.Mat4Translate(core.V3(-4+fk, 0, -7-float32(k%3))).Mul(core.Mat4RotateZ(sway)).
				Mul(core.Mat4Translate(core.V3(0, 0.9, 0))).Mul(core.Mat4Scale(core.V3(0.8, 1.8, 0.02)))
			r.DrawMaterial(r.CubeMesh(), card, leaf)
		}
	}
	cfg.done = func() {
		if leaf != nil {
			leaf.Release()
			holes.Release()
			leaf, holes = nil, nil
		}
	}
	return cfg
}

// wireFrames draws taaScene (the sub-pixel wires) from each view with TAA,
// the scene at the picture's size or at half of it each way and
// reconstructed, and hands every frame to each.
func wireFrames(t *testing.T, w, h int, half bool, views []core.Mat4, each func(i int, pix []byte)) {
	t.Helper()
	sw, sh := w, h
	if half {
		sw, sh = w/2, h/2
	}
	postFramesEach(t, sw, sh, w, h, false, 2, taaScene(), func(p *Post) {
		reconLook(true)(p)
		if half {
			p.SetOutputSize(w, h)
		}
	}, views, each)
}

// Wires a third of a pixel wide under a still camera, frame by frame once
// the history has settled (frames 32 to 71): every frame stays as near the
// supersampled picture as the settled one, and the picture does not
// flicker: its mean change from one frame to the next is under half a
// level of 255, and the pixels that change by more than 40 levels (a
// wire's pixel that the jitter missed for a few frames and found again)
// are under one in a thousand.
func TestTAAFramesWire(t *testing.T) {
	const w, h, frames, from = 480, 320, 72, 32
	ref := taaSupersampled(t, w, h, 8, logDepthView)
	for k, size := range []string{"at the picture's size", "at half the size, reconstructed"} {
		bound := []float64{0.9, 1.6}[k]
		var prev []byte
		var werr, wmean float64
		wjump := 0
		wireFrames(t, w, h, k == 1, taaRepeat(logDepthView, frames), func(i int, pix []byte) {
			defer func() { prev = pix }()
			if i < from {
				return
			}
			_, e := maxDiff(ref, pix, w, h)
			jump, mean := 0, 0.0
			for y := 0; y < h; y++ {
				for x := 0; x < w; x++ {
					d := math.Abs(lumAt(pix, w, x, y) - lumAt(prev, w, x, y))
					mean += d
					if d > 40 {
						jump++
					}
				}
			}
			mean /= w * h
			werr, wmean, wjump = math.Max(werr, e), math.Max(wmean, mean), max(wjump, jump)
			if e > bound || mean > 0.5 || jump > w*h/1000 {
				t.Errorf("wires, %s, frame %d: %.2f from the supersampled picture (bound %.2f), %.2f from the frame before (0.5), %d pixels changed by more than 40 (%d)",
					size, i, e, bound, mean, jump, w*h/1000)
			}
		})
		t.Logf("wires under a still camera, %s, frames %d to %d: at most %.2f from the supersampled picture (bound %.2f), %.2f on average from the frame before (0.5), %d pixels of %d changing by more than 40 (%d)",
			size, from, frames-1, werr, bound, wmean, wjump, w*h, w*h/1000)
	}
}

// The wires in a camera pan, frame by frame against each frame's own
// supersampled picture. In a slow pan (under a pixel a frame) the history
// still gathers the wires: every frame is nearer the supersampled picture
// than a frame without anti-aliasing is (at half the size: than a
// half-size frame stretched). In a fast one (four pixels a frame) nothing
// can be gathered, and the frame must not be worse than that by more than
// the bound: at the picture's size it is the new frame, nearly; at half
// the size the reconstruction's dashes are sharper than a stretched
// frame's, which this measure counts against them.
func TestTAAFramesWirePan(t *testing.T) {
	long(t)
	const w, h, frames, from = 480, 320, 16, 4
	for _, c := range []struct {
		name  string
		speed float32
		most  [2]float64 // the error allowed, as a share of the error without
	}{{"slow", 0.15, [2]float64{0.95, 0.95}}, {"fast", 1, [2]float64{1.08, 1.2}}} {
		pan := taaPanViews(frames, c.speed)
		refs := make([][]byte, frames)
		for i := from; i < frames; i++ {
			refs[i] = taaSupersampled(t, w, h, 4, pan[i])
		}
		for k, size := range []string{"at the picture's size", "at half the size, reconstructed"} {
			worst, wi := 0.0, 0
			var we, wb float64
			wireFrames(t, w, h, k == 1, pan, func(i int, pix []byte) {
				if i < from {
					return
				}
				// The frame as it is without anti-aliasing, at the scene's size.
				sw, sh := w, h
				if k == 1 {
					sw, sh = w/2, h/2
				}
				base := postFramesSized(t, sw, sh, w, h, false, 2, taaScene(), reconLook(false), []core.Mat4{pan[i]})
				_, e := maxDiff(refs[i], pix, w, h)
				_, b := maxDiff(refs[i], base, w, h)
				if e/b > worst {
					worst, wi, we, wb = e/b, i, e, b
				}
				if e > b*c.most[k] {
					t.Errorf("wires in a %s pan, %s, frame %d: %.2f from the supersampled picture, %.2f without anti-aliasing: more than %.2f of it", c.name, size, i, e, b, c.most[k])
				}
			})
			t.Logf("wires in a %s pan, %s, frames %d to %d: at worst %.2f of the error without anti-aliasing (frame %d: %.2f against %.2f; bound %.2f)",
				c.name, size, from, frames-1, worst, wi, we, wb, c.most[k])
		}
	}
}

// translucentCfg is the mover scene with the striped wall and, in place of
// the walker, something translucent crossing it: a pane of dark glass (a
// blended material) or a puff of dark smoke (a particle: drawn after the
// resolve, as View3D draws it, or, "smoke in the scene", in the main pass
// before it); "none" is the wall alone.
func translucentCfg(kind string, speed float32, frames int, dark, glass *Material) moverCfg {
	wall := stripes(dark)
	cfg := moverCfg{still: true, noPosts: true, velocity: true, frames: frames, draw: wall}
	switch kind {
	case "glass":
		cfg.draw = func(i int, r *Renderer3D) {
			wall(i, r)
			x := moverBoxX(i, speed)
			r.DrawMaterial(r.CubeMesh(), core.Mat4Translate(core.V3(x, 1.2, -7)).Mul(core.Mat4Scale(core.V3(1, 1.6, 0.05))), glass)
		}
	case "smoke", "smoke in the scene":
		cfg.before = func(i int, p *Post, r *Renderer3D) {
			x := moverBoxX(i, speed)
			r.SetParticles([]particles.Sprite{{Pos: particles.Vec3{X: float64(x), Y: 1.3, Z: -7}, Radius: 0.7,
				Color: [3]float32{0.02, 0.02, 0.02}, Alpha: 1, Seed: 0.3}})
			if kind == "smoke" {
				r.DeferRain, p.AfterLight = true, r.RenderRain
			}
		}
	}
	return cfg
}

// Translucent things, which a temporal resolve can ghost: a pane of dark
// glass and a puff of smoke cross a striped wall, slowly and fast. What is
// seen through them is the wall, which stands: its stripes must come out
// as they do with nothing in front (the mean difference from the frame
// without anti-aliasing, over the wall behind the thing's middle, against
// the same measure of the same pixels in the same frames of the wall
// alone), and the thing leaves no more stray pixels than the wall alone
// has, but for a moving edge's one column.
//
// The glass did ghost: a blended material wrote its own motion over the
// wall's, the wall's history slid along with the pane, and the stripes
// behind it washed out (the measure was 1.9 times the wall's at the
// picture's size and 2.1 times at half the size, against the wall beside
// the pane). Blended draws now leave the motion of what is behind them
// (velocity.go), and the resolve drops the history of a pixel the pane
// has just come to (post_taa.go); with those no reactive mask is needed
// for it. Smoke that View3D draws comes after the resolve and is in no
// history. Smoke
// drawn in the main pass by a caller that does not defer it is the one
// thing here a reactive mask would help: it is in the history, which
// follows the wall, and on a wall whose colours allow anything between
// dark and bright the clip does not hurry it along. It is held to a
// looser bound, as a record of what it does.
func TestTAAFramesTranslucent(t *testing.T) {
	long(t)
	const frames, from = 32, 8
	dark := &Material{Color: RGBA{R: 0.06, G: 0.07, B: 0.05, A: 1}, Roughness: 0.8}
	glass := &Material{Color: RGBA{R: 0.05, G: 0.1, B: 0.3, A: 1}, Alpha: 0.5, Roughness: 0.3}
	defer dark.Release()
	defer glass.Release()
	off := func(s *PostSettings) { s.TAA = false }
	sized := func(cfg moverCfg, half bool) [][]byte {
		if half {
			cfg.scale, cfg.recon = 0.5, true
		}
		return moverFrames(t, cfg)
	}
	strays := func(got, ref [][]byte) (mean float64, worst int) {
		for f := from; f < frames; f++ {
			h, c := strayPixels(got[f], ref[f], moverW, moverH)
			mean += float64(h+c) / float64(frames-from)
			worst = max(worst, h+c)
		}
		return mean, worst
	}
	// The mean difference of got from ref over the wall behind the thing's
	// middle (40 by 35 pixels), frame by frame as it crosses.
	behind := func(got, ref [][]byte, speed float32) float64 {
		d := 0.0
		for f := from; f < frames; f++ {
			cx := int(moverW/2 + moverBoxX(f, speed)/7/0.7246*moverW/2)
			for y := 115; y < 150; y++ {
				for x := cx - 20; x < cx+20; x++ {
					d += math.Abs(lumAt(got[f], moverW, x, y) - lumAt(ref[f], moverW, x, y))
				}
			}
		}
		return d / float64((frames-from)*35*40)
	}
	// The wall alone: what its stripes cost by themselves.
	none := translucentCfg("none", 0, frames, dark, glass)
	noneRef := none
	noneRef.set = off
	nr := moverFrames(t, noneRef)
	var wall [2][][]byte
	var wallStray [2]float64
	for k := range wall {
		wall[k] = sized(none, k == 1)
		wallStray[k], _ = strays(wall[k], nr)
	}
	for _, c := range []struct {
		kind  string
		speed float32
		most  float64 // the measure allowed, as a share of the wall alone's
	}{{"glass", 0.04, 1.4}, {"glass", 0.2, 1.5}, {"smoke", 0.04, 1.4}, {"smoke in the scene", 0.04, 1.7}} {
		ref := translucentCfg(c.kind, c.speed, frames, dark, glass)
		ref.set = off
		rf := moverFrames(t, ref)
		for k, size := range []string{"at the picture's size", "at half the size, reconstructed"} {
			got := sized(translucentCfg(c.kind, c.speed, frames, dark, glass), k == 1)
			mean, worst := strays(got, rf)
			in, alone := behind(got, rf, c.speed), behind(wall[k], nr, c.speed)
			t.Logf("%s crossing at %.2f m a frame, %s: the wall seen through it is %.1f from the frame as it is, the same wall alone %.1f (%.2f times); %.1f stray pixels a frame (the wall alone %.1f), %d in the worst",
				c.kind, c.speed, size, in, alone, in/alone, mean, wallStray[k], worst)
			moverPNG(t, "translucent-"+c.kind+"-"+[]string{"full", "half"}[k]+".png", 2, rf[frames-12], got[frames-12])
			if in > alone*c.most {
				t.Errorf("%s at %.2f, %s: the wall seen through it is %.1f from the frame as it is, %.2f times the wall alone (%.1f; bound %.2f): it ghosts", c.kind, c.speed, size, in, in/alone, alone, c.most)
			}
			if mean > wallStray[k]+2.5 || worst > 45 {
				t.Errorf("%s at %.2f, %s: %.1f stray pixels a frame (the wall alone %.1f), %d in the worst frame", c.kind, c.speed, size, mean, wallStray[k], worst)
			}
		}
	}
}

// The first sixteen frames of two of the runs above, which are long and so
// are left out of a -short run: the skinned figure with motion vectors and
// the cut-out cards, held from frame 8 on to the bounds their own tests
// hold 48 and 40 frames to, at both sizes. What each was written for shows
// by then: with the resolve as it was before it knew of movers the figure
// leaves 95 to 290 stray pixels in each of these frames, and without
// motion vectors the cards leave 44 to 129 at half the size (2026-12-23).
// What builds up later, and the other cases (the box, the pan, the wires
// in a pan, the translucent things), are the long tests'.
func TestTAAFramesFirstFrames(t *testing.T) {
	const frames = 16
	moverFramesHeld(t, "a skinned figure", moverCfg{velocity: true}, frames,
		[2]frameBound{{8, 0.6, 1.1}, {8, 0.7, 1.1}}, [4]int{300, 120, 470, 300}, 12)
	moverFramesHeld(t, "swaying cut-out cards", cutoutCards(), frames, [2]frameBound{{40, 3, 3}, {40, 4, 3}}, [4]int{}, 0)
}
