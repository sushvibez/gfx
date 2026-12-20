package render

import (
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
// bright wall, so what it left behind would be dark where it stood).
func TestPostTAATeleport(t *testing.T) {
	const jump, frames = 12, 18
	base := moverCfg{box: true, stand: true, velocity: true, unnamed: true, frames: frames}
	ref := moverFrames(t, base)
	told, untold := base, base
	told.jump, told.told = jump, true
	untold.jump = jump
	hot, cold, worst := moverStray(moverFrames(t, told), ref, jump)
	uh, uc, uw := moverStray(moverFrames(t, untold), ref, jump)
	t.Logf("stray pixels a frame after the jump, teleported: %.1f hot, %.1f cold, worst frame %d; not told: %.1f hot, %.1f cold, worst frame %d",
		hot, cold, worst, uh, uc, uw)
	if worst > 0 {
		t.Fatalf("a teleported box left %d stray pixels in a frame (%.1f hot, %.1f cold a frame)", worst, hot, cold)
	}
}
