//go:build linux || windows

package main

import (
	"math/rand"
	"reflect"
	"testing"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/app/action"
	"github.com/sushvibez/gfx/app/replay"
	"github.com/sushvibez/gfx/core"
)

// Roadmap G3-01: the simulation runs at fixed ticks and frames draw an
// interpolated pose between them. The respawn route walks through the
// checkpoint, over the plate (the door opens), into the hazard (a respawn
// at the checkpoint), over the plate again, then loses focus with W still
// held.

func loadRespawn(t *testing.T) *replay.Replay {
	rp, err := replay.Load("replay/respawn.json")
	if err != nil {
		t.Fatal(err)
	}
	return rp
}

// TestFPSRenderCadencesSameCheckpoints: drawn at 30, 60 and 144 frames a
// second, at a jittery rate, and not drawn at all, the route reaches the
// same checkpoint states — drawing (which poses the scene at the
// interpolated movers and back) never changes the simulation.
func TestFPSRenderCadencesSameCheckpoints(t *testing.T) {
	rp := loadRespawn(t)
	_, want, err := playReplay(rp, 10, oneTickFrames(rp.TickHz))
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewSource(7))
	for name, frames := range map[string]func(int) time.Duration{
		"30 Hz":  func(int) time.Duration { return time.Second / 30 },
		"60 Hz":  func(int) time.Duration { return time.Second / 60 },
		"144 Hz": func(int) time.Duration { return time.Second / 144 },
		"jitter": func(int) time.Duration { return time.Duration(rng.Int63n(int64(80 * time.Millisecond))) },
	} {
		drawn := 0
		_, got, err := playReplayDrawn(rp, 10, frames, func(s *fpsSim, alpha float32, v pose) {
			drawn++
			if alpha < 0 || alpha >= 1 {
				t.Fatalf("%s: alpha %v", name, alpha)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		if drawn == 0 {
			t.Fatalf("%s drew nothing", name)
		}
		if !reflect.DeepEqual(got, want) {
			for i := range want {
				if i >= len(got) || got[i] != want[i] {
					t.Fatalf("%s: checkpoint %d diverged:\n got %v\nwant %v", name, i, got[i], want[i])
				}
			}
			t.Fatalf("%s: %d checkpoints, want %d", name, len(got), len(want))
		}
	}
	end := want[len(want)-1]
	if end.Respawns != 1 || end.PlateEnters != 2 {
		t.Errorf("the route ended with %d respawns and %d plate crossings, want 1 and 2: %v", end.Respawns, end.PlateEnters, end)
	}
}

// TestFPSTriggerOncePerCrossing: each trigger fires once per crossing —
// two walks onto the plate are two enters, standing on it fires nothing
// more, and the hazard respawns once.
func TestFPSTriggerOncePerCrossing(t *testing.T) {
	rp := loadRespawn(t)
	s, cps, err := playReplay(rp, 20, oneTickFrames(rp.TickHz))
	if err != nil {
		t.Fatal(err)
	}
	at := func(tick uint64) fpsCheckpoint {
		for _, c := range cps {
			if c.Tick == tick {
				return c
			}
		}
		t.Fatalf("no checkpoint at tick %d", tick)
		return fpsCheckpoint{}
	}
	if c := at(200); c.PlateEnters != 1 || !c.InZone {
		t.Errorf("first crossing: %v", c)
	}
	if c := at(260); c.PlateEnters != 1 || c.InZone {
		t.Errorf("off the plate: %v", c)
	}
	if c := at(280); c.Respawns != 1 || c.Pos.Z != 9.5 || c.Pos.X != 0 {
		t.Errorf("the hazard did not respawn at the checkpoint: %v", c)
	}
	if c := at(340); c.PlateEnters != 2 {
		t.Errorf("second crossing: %v", c)
	}
	if s.p.plateEnters != 2 || s.p.hazardEnters != 1 || s.p.respawns != 1 {
		t.Errorf("standing on the plate refired: plate %d, hazard %d, respawns %d", s.p.plateEnters, s.p.hazardEnters, s.p.respawns)
	}
}

// TestFPSFocusLossClearsControls: W is held when focus goes (tick 330):
// the walk stops at once, and stays stopped when focus returns (tick 360)
// until a new press.
func TestFPSFocusLossClearsControls(t *testing.T) {
	rp := loadRespawn(t)
	_, cps, err := playReplay(rp, 1, oneTickFrames(rp.TickHz))
	if err != nil {
		t.Fatal(err)
	}
	stopped := cps[331-1].Pos
	for _, c := range cps[331:] {
		if c.Pos != stopped {
			t.Fatalf("tick %d: still moving after focus loss (%v, stopped at %v)", c.Tick, c.Pos, stopped)
		}
	}
	if cps[320-1].Pos == cps[329-1].Pos {
		t.Error("not moving before the focus loss: the test proves nothing")
	}
}

// TestFPSInterpolatedPose: a frame between two ticks draws the pose that
// fraction of the way, and leaves the scene's bodies at the tick's own.
func TestFPSInterpolatedPose(t *testing.T) {
	s, err := newFPSSim()
	if err != nil {
		t.Fatal(err)
	}
	m := action.Input{Keys: []app.KeyEvent{{Down: true, Rune: 'w'}}, Focused: true}
	for i := 0; i < 30; i++ {
		s.step(m, 1.0/60)
		m = action.Input{Focused: true}
	}
	a, b := s.prev, s.pose()
	if a.pos == b.pos || a.platX == b.platX {
		t.Fatal("nothing moved between the last two ticks")
	}
	mover, _ := s.l.scene.Body("mover")
	before, _, _ := s.l.world().Pose(mover)
	var drawn pose
	if err := s.drawAt(0.25, func(v pose) error {
		drawn = v
		if _, err := s.l.scene.Frame(); err != nil { // drawing poses the scene (level.draw)
			return err
		}
		at, _, _ := s.l.world().Pose(mover)
		if near := at.X - lerp(a.platX, b.platX, 0.25); near > 1e-4 || near < -1e-4 {
			t.Errorf("drawn mover at x %v, want %v", at.X, lerp(a.platX, b.platX, 0.25))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	wantPos := a.pos.Add(b.pos.Sub(a.pos).Scale(0.25))
	if d := drawn.pos.Sub(wantPos); d.Dot(d) > 1e-10 {
		t.Errorf("drawn camera at %v, want %v", drawn.pos, wantPos)
	}
	if after, _, _ := s.l.world().Pose(mover); after != before {
		t.Errorf("drawing left the mover's body at %v, want %v", after, before)
	}
	// A respawn is drawn where it lands, not swept from the hazard.
	s.prev.pos = core.V3(-3, 0.9, 16)
	if v := s.at(0.5); v.pos != s.pose().pos {
		t.Errorf("a respawn was interpolated: %v", v.pos)
	}
}

// TestTickerDeliversFrameInputOnce: events from frames that run no tick
// reach the next tick, once.
func TestTickerDeliversFrameInputOnce(t *testing.T) {
	s, err := newFPSSim()
	if err != nil {
		t.Fatal(err)
	}
	tk := newTicker(s, 60)
	for i := 0; i < 10; i++ { // stand on the ground first
		tk.frame(time.Second/60, action.Input{Focused: true})
	}
	// A 240 Hz display: three of every four frames run no tick. Line up
	// just after a tick, so the press lands on a frame that runs none.
	for n := 0; n == 0; {
		n, _ = tk.frame(time.Second/240, action.Input{Focused: true})
	}
	if n, _ := tk.frame(time.Second/240, action.Input{Keys: []app.KeyEvent{{Down: true, Rune: ' '}}, Focused: true}); n != 0 {
		t.Fatalf("the first frame ran %d ticks", n)
	}
	jumps := 0
	for i := 0; i < 40; i++ {
		y := s.p.vel.Y
		tk.frame(time.Second/240, action.Input{Focused: true})
		if s.p.vel.Y > 0 && y <= 0 {
			jumps++
		}
	}
	if jumps != 1 {
		t.Errorf("one Space press made %d jumps", jumps)
	}
}
