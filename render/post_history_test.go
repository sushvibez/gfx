//go:build !js

package render

import (
	"math"
	"testing"

	"github.com/sushvibez/gfx/core"
)

// ResetHistory under a camera that does not move (which the automatic cut
// checks cannot see): the frame after it takes nothing from the history,
// so it is the picture a first frame gives, bit for bit, and not the
// converged one the same run shows without the reset.
func TestPostResetHistory(t *testing.T) {
	const w, h = 480, 320
	at := func(i int, f func(*Post)) func(*Post, int) {
		return func(p *Post, k int) {
			if k == i {
				f(p)
			}
		}
	}
	views := taaRepeat(logDepthView, 13)
	fresh := taaFrames(t, w, h, false, true, views, at(12, (*Post).ResetMotion))
	reset := taaFrames(t, w, h, false, true, views, at(12, (*Post).ResetHistory))
	conv := taaFrames(t, w, h, false, true, views)
	worst, _ := maxDiff(fresh, reset, w, h)
	_, kept := maxDiff(reset, conv, w, h)
	t.Logf("after ResetHistory: up to %v from a frame without history; %.2f on average from the converged picture", worst, kept)
	if worst > 0 {
		t.Fatalf("ResetHistory: the picture kept up to %v of the history", worst)
	}
	if kept < 0.3 {
		t.Fatalf("the history made no difference (%.2f): the test shows nothing", kept)
	}
}

// The temporal filter (PostSettings.Temporal) starts its average again
// after ResetHistory: the frame after it has averaged one frame, where the
// same run without the reset has averaged them all.
func TestPostResetHistoryTemporal(t *testing.T) {
	const w, h = 240, 160
	age := func(reset bool) int {
		got := -1
		postFrames(t, w, h, false, 2, taaScene(), func(p *Post) { p.Settings.Temporal = 0.9 },
			taaRepeat(logDepthView, 14), func(p *Post, i int) {
				if i == 12 && reset {
					p.ResetHistory()
				}
				if i == 13 {
					got = p.histAge
				}
			})
		return got
	}
	kept, fresh := age(false), age(true)
	t.Logf("frames in the temporal average at frame 13: %d without a reset, %d after ResetHistory at frame 12", kept, fresh)
	if kept != 13 || fresh != 1 {
		t.Fatalf("the temporal average holds %d frames after ResetHistory (want 1) and %d without (want 13)", fresh, kept)
	}
}

// A teleported draw (Renderer3D.Teleported) writes no streak: where a box
// that moved writes its motion across the screen, the same box put there
// says its motion is not known, the floor beside it stays exactly still,
// and the frame after knows the box again.
func TestVelocityTeleported(t *testing.T) {
	g := newVelRig(t)
	floorM := &Material{Color: RGBA{R: 0.5, G: 0.5, B: 0.5, A: 1}, Roughness: 0.9}
	boxM := &Material{Color: RGBA{R: 0.8, G: 0.3, B: 0.2, A: 1}, Roughness: 0.6}
	defer floorM.Release()
	defer boxM.Release()
	floor := core.Mat4Translate(core.V3(0, -0.1, 0)).Mul(core.Mat4Scale(core.V3(30, 0.2, 30)))
	scene := func(x float32, teleport bool) func(r *Renderer3D) {
		return func(r *Renderer3D) {
			r.DrawMaterial(r.CubeMesh(), floor, floorM)
			r.Teleported(teleport)
			r.DrawMaterial(r.CubeMesh(), core.Mat4Translate(core.V3(x, 1, 0)), boxM)
			r.Teleported(false)
		}
	}
	eye, at := core.V3(0, 1, 6), core.V3(0, 1, 0)
	face := func(x float32) core.Vec3 { return core.V3(x, 1, 0.5) }
	ground := core.V3(-1.5, 0, 2.5)
	g.frame(eye, at, false, scene(-1, false))
	g.frame(eye, at, false, scene(-1, false))
	g.want("still, box", face(-1), 0, 0, 0)

	// Moved 2 m in a frame without saying so: a streak of that length.
	g.frame(eye, at, false, scene(1, false))
	if x, _ := g.at(face(1)); !(x > 0.05 && x < 1) {
		t.Fatalf("a box moved 2 m wrote motion %.4f uv: not the streak the test compares with", x)
	}
	g.frame(eye, at, false, scene(-1, false))

	// The same move, teleported.
	g.frame(eye, at, false, scene(1, true))
	g.want("teleported, box", face(1), velUnknown, 0, 0)
	g.want("teleported, floor", ground, 0, 0, 0)
	if s := g.r.VelocityStats(); s.Instances != 2 || s.Unknown != 1 {
		t.Errorf("teleported frame: %+v, want 2 instances, 1 unknown", s)
	}
	x, y := g.at(face(1))
	t.Logf("teleported box: motion (%.0f, %.0f) = not known; the floor exactly still", x, y)

	// The frame after: it stands where it was put, and is known again.
	g.frame(eye, at, false, scene(1, false))
	g.want("after the teleport, box", face(1), 0, 0, 0)
	if s := g.r.VelocityStats(); s.Unknown != 0 {
		t.Errorf("the frame after: %+v, want none unknown", s)
	}
}

// A teleported box leaves no trail in the resolved picture: from the frame
// of the jump on, no pixel is darker or brighter than everything near it
// in the picture of a box that always stood there (the box is dark on a
// bright wall and throws a shadow on the floor, so what it left behind is
// dark where it stood). Before uncovered pixels were dropped and the rim of
// a solid thing stopped counting as a needle, the pixels just outside the
// box's edge held its shadow for four frames, told or not.
func TestPostTAATeleport(t *testing.T) {
	const jump, frames = 12, 18
	base := moverCfg{box: true, stand: true, velocity: true, unnamed: true, frames: frames}
	ref := moverFrames(t, base)
	told, untold := base, base
	told.jump, told.told = jump, true
	untold.jump = jump
	hot, cold, worst := moverStray(moverFrames(t, told), ref, jump)
	uh, uc, uw := moverStray(moverFrames(t, untold), ref, jump)
	taaNoGone = true
	bh, bc, bw := moverStray(moverFrames(t, told), ref, jump)
	taaNoGone = false
	t.Logf("stray pixels a frame from the jump on, teleported: %.1f hot, %.1f cold, worst frame %d; not told: %.1f hot, %.1f cold, worst frame %d; as it was: %.1f hot, %.1f cold, worst frame %d",
		hot, cold, worst, uh, uc, uw, bh, bc, bw)
	if worst > 0 || uw > 0 {
		t.Fatalf("a teleported box left %d stray pixels in a frame (%.1f hot, %.1f cold a frame), %d when the jump is not told", worst, hot, cold, uw)
	}
	if bw == 0 {
		t.Fatalf("the resolve as it was leaves no stray pixel either: the test shows nothing")
	}
}

// stripes draws dark slabs four pixels wide, four pixels apart, on the
// mover scene's bright wall: a background where half the pixels have dark
// and bright beside them, so that the colours round such a pixel allow
// anything between, and the clip takes nothing of a dark thing's ghost
// away there.
func stripes(m *Material) func(int, *Renderer3D) {
	return func(_ int, r *Renderer3D) {
		const px = 11.8 * 0.7246 / 240 // a pixel's width at the wall, in metres
		for k := -50; k < 50; k++ {
			x := float32(k) * 8 * px
			r.DrawMaterial(r.CubeMesh(), core.Mat4Translate(core.V3(x, 1.5, -11.79)).Mul(core.Mat4Scale(core.V3(4*px, 3, 0.02))), m)
		}
	}
}

// moverBoxX is where the mover scene's box stands in frame i, and
// moverColumn the picture's column its left edge lands in when that edge
// is x metres across.
func moverBoxX(i int, speed float32) float32 {
	const span = 5.0
	d := float32(math.Mod(float64(float32(i)*speed), 2*span))
	if d > span {
		return span/2 - (d - span)
	}
	return -span/2 + d
}

func moverColumn(x float32) int {
	z := float32(6.75) // left of the middle its left edge is the near face's
	if x > 0 {
		z = 7.25 // and right of it the far face's
	}
	return int(moverW/2 + x/z/0.7246*moverW/2)
}

// A box crossing a striped wall, ten pixels a frame: the pixels it
// uncovers show the wall in the very frame it leaves them, not the box.
// The probe is the mean brightness of what each frame uncovered (the wall
// above the floor, three pixels clear of the box's edge, where the pixels
// round one still hold the box), against the same frame of the same wall
// with no box, under the same jitter. Left to the clip, as it was, the
// bright pixels beside a dark stripe keep the box (a quarter of the strip),
// and the strip is darker by 16 of 255 on average, 51 in the worst frame.
func TestPostTAADisocclusion(t *testing.T) {
	const frames, from, speed = 30, 8, 0.2
	dark := &Material{Color: RGBA{R: 0.06, G: 0.07, B: 0.05, A: 1}, Roughness: 0.8}
	defer dark.Release()
	base := moverCfg{box: true, unnamed: true, speed: speed, frames: frames, draw: stripes(dark)}
	empty := base
	empty.box, empty.still, empty.noPosts = false, true, true
	ref := moverFrames(t, empty)
	probe := func(got [][]byte) (worst float64, ghost float64) {
		n := 0
		for i := from; i < frames; i++ {
			x0, x1 := moverBoxX(i-1, speed), moverBoxX(i, speed)
			if x1 < x0 {
				continue // on its way back: the same again, mirrored
			}
			lo, hi := moverColumn(x0-0.25)+3, moverColumn(x1-0.25)-3
			var g, r float64
			m := 0
			for y := 152; y < 184; y++ {
				for x := lo; x < hi; x++ {
					g += lumAt(got[i], moverW, x, y)
					r += lumAt(ref[i], moverW, x, y)
					m++
				}
			}
			if m == 0 {
				t.Fatalf("frame %d uncovers nothing to probe (columns %d to %d)", i, lo, hi)
			}
			d := (r - g) / float64(m)
			worst = math.Max(worst, math.Abs(d))
			ghost += d
			n++
		}
		return worst, ghost / float64(n)
	}
	vel := base
	vel.velocity = true
	fv := moverFrames(t, vel)
	moverPNG(t, "disocclusion.png", 2, ref[20], fv[20])
	wv, gv := probe(fv)
	wd, gd := probe(moverFrames(t, base))
	taaNoGone = true
	wb, gb := probe(moverFrames(t, vel))
	taaNoGone = false
	t.Logf("what the box uncovered is darker than the wall by (mean a frame, worst frame, of 255): %.1f, %.1f with motion vectors; %.1f, %.1f from depth alone; %.1f, %.1f left to the clip",
		gv, wv, gd, wd, gb, wb)
	if wv > 8 || wd > 8 {
		t.Fatalf("the uncovered wall carries the box: off by %.1f of 255 in a frame with motion vectors, %.1f from depth alone", wv, wd)
	}
	if gb < 10 || wb < 30 {
		t.Fatalf("left to the clip the uncovered wall is off by only %.1f (%.1f in the worst frame): the test shows nothing", gb, wb)
	}
}

// A still scene settles to the picture it settled to before uncovered
// pixels were dropped: the wires thinner than a pixel, which come and go
// from a pixel's depth with the jitter and are the case the rule must not
// take for something that left, end as near the supersampled picture and
// as still from frame to frame.
func TestPostTAADisocclusionStill(t *testing.T) {
	const w, h = 480, 320
	defer func() { taaNoGone = false }()
	ref := taaSupersampled(t, w, h, 8, logDepthView)
	var err, change [2]float64
	var pics [2][]byte
	for k := range pics {
		taaNoGone = k == 0
		pics[k] = taaFrames(t, w, h, false, true, taaRepeat(logDepthView, 48))
		next := taaFrames(t, w, h, false, true, taaRepeat(logDepthView, 49))
		_, err[k] = maxDiff(ref, pics[k], w, h)
		_, change[k] = maxDiff(pics[k], next, w, h)
	}
	_, apart := maxDiff(pics[0], pics[1], w, h)
	t.Logf("after 48 still frames: error against 8×8 supersampling %.3f as it was, %.3f now; change in one more frame %.3f, %.3f; the two pictures differ by %.3f on average",
		err[0], err[1], change[0], change[1], apart)
	if err[0] > 1 {
		t.Fatalf("the still scene did not settle at all: error %.3f", err[0])
	}
	if err[1] > err[0]*1.03 || change[1] > change[0]*1.05 || apart > 0.05 {
		t.Fatalf("a still scene settles differently: error %.3f (was %.3f), change a frame %.3f (was %.3f), %.3f apart", err[1], err[0], change[1], change[0], apart)
	}
}
