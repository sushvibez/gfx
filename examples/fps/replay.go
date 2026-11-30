//go:build linux || windows || js

package main

import (
	"fmt"
	"os"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/app/action"
	"github.com/sushvibez/gfx/app/replay"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render/frametrace"
)

// replayFixture is the fixture ID an fps replay must be recorded against.
const replayFixture = "examples/fps/level.gml"

// fpsActions binds the walkthrough's controls as actions: the same keys
// and pad controls as the live loop.
func fpsActions() *action.Map {
	m := action.NewMap()
	m.Bind("fwd", action.Rune('w'), action.PadAxis(1, -1))
	m.Bind("back", action.Rune('s'), action.PadAxis(1, +1))
	m.Bind("left", action.Rune('a'), action.PadAxis(0, -1))
	m.Bind("right", action.Rune('d'), action.PadAxis(0, +1))
	m.Bind("jump", action.Rune(' '), action.PadButton(app.PadA))
	m.Bind("lookL", action.PadAxis(2, -1))
	m.Bind("lookR", action.PadAxis(2, +1))
	m.Bind("lookU", action.PadAxis(3, -1))
	m.Bind("lookD", action.PadAxis(3, +1))
	for _, a := range m.Actions() {
		m.SetDeadZone(a, 0.15)
	}
	return m
}

// fpsSim is the walkthrough's simulation alone: the level and the player,
// stepped one fixed tick at a time from action input, with no window and
// no GPU.
type fpsSim struct {
	l    *level
	p    *player
	m    *action.Map
	tick uint64
}

func newFPSSim() (*fpsSim, error) { return newFPSSimFor(replayFixture) }

// newFPSSimFor is the simulation on the level a replay fixture names.
func newFPSSimFor(fixture string) (*fpsSim, error) {
	l, err := levelFor(fixture)
	if err != nil {
		return nil, err
	}
	return &fpsSim{l: l, p: newPlayer(l.world()), m: fpsActions()}, nil
}

// step runs one tick of dt seconds on in.
func (s *fpsSim) step(in action.Input, dt float32) {
	s.m.Update(in)
	move := core.V3(s.m.Axis("left", "right"), 0, s.m.Axis("back", "fwd"))
	if n := move.Length(); n > 1 {
		move = move.Scale(1 / n)
	}
	var look [2]float32
	for _, e := range in.Mouse { // captured-pointer deltas, as the live loop reads them
		look[0] += e.DX * 0.0022
		look[1] += -e.DY * 0.0022
	}
	look[0] += s.m.Axis("lookL", "lookR") * dt * 1.5
	look[1] -= s.m.Axis("lookU", "lookD") * dt * 1.5
	s.l.step(dt, s.p.inZone)
	s.p.update(dt, move, look, s.m.Pressed("jump"))
	// Re-pose the scene's physics bodies from the bound properties (the
	// door, the platform), as drawing a frame does: without this a run
	// that does not render never moved the door's collider, and a
	// rendered and an unrendered replay disagreed.
	if _, err := s.l.scene.Frame(); err != nil {
		panic(err) // the level loaded; a frame of it cannot fail but on a bug
	}
	s.tick++
}

// fpsCheckpoint is the state a replay is checked against.
type fpsCheckpoint struct {
	Tick       uint64
	Pos        core.Vec3
	Yaw, Pitch float32
	DoorUp     float32
	InZone     bool
}

func (s *fpsSim) checkpoint() fpsCheckpoint {
	return fpsCheckpoint{Tick: s.tick, Pos: s.p.char.Pos, Yaw: s.p.yaw, Pitch: s.p.pitch, DoorUp: s.l.doorUp, InZone: s.p.inZone}
}

func (c fpsCheckpoint) String() string {
	return fmt.Sprintf("tick %4d  pos %7.3f %7.3f %7.3f  yaw %6.3f pitch %6.3f  door %.3f  plate %v",
		c.Tick, c.Pos.X, c.Pos.Y, c.Pos.Z, c.Yaw, c.Pitch, c.DoorUp, c.InZone)
}

// playReplay runs a whole replay on a core.FixedStep fed with frame
// times from frames (frame i lasts frames(i)), recording a checkpoint
// every `every` ticks and at the end. It is bounded: it stops after the
// replay's last tick.
func playReplay(rp *replay.Replay, every uint64, frames func(i int) time.Duration) (*fpsSim, []fpsCheckpoint, error) {
	s, err := newFPSSimFor(rp.Fixture)
	if err != nil {
		return nil, nil, err
	}
	clock := core.NewFixedStepHz(rp.TickHz, 0)
	dt := float32(clock.StepSeconds())
	pl := rp.Player()
	var cps []fpsCheckpoint
	for i := 0; s.tick < rp.Length; i++ {
		if i > 100_000_000 {
			return nil, nil, fmt.Errorf("replay stalled at tick %d", s.tick)
		}
		for n := clock.Advance(frames(i)); n > 0 && s.tick < rp.Length; n-- {
			s.step(pl.Input(s.tick), dt)
			if every > 0 && s.tick%every == 0 && s.tick < rp.Length {
				cps = append(cps, s.checkpoint())
			}
		}
	}
	cps = append(cps, s.checkpoint())
	return s, cps, nil
}

// oneTickFrames is a frame source of exactly one tick per frame.
func oneTickFrames(hz int) func(int) time.Duration {
	step := core.NewFixedStepHz(hz, 0).Step()
	return func(int) time.Duration { return step }
}

// runReplay is -replay: play the file at one tick per frame, print its
// checkpoints, and with a screenshot path render the last frame.
func runReplay(path string, every uint64, shot string) error {
	rp, err := replay.Load(path)
	if err != nil {
		return err
	}
	s, cps, err := playReplay(rp, every, oneTickFrames(rp.TickHz))
	if err != nil {
		return err
	}
	fmt.Printf("replay %s: fixture %s, seed %d, %d ticks at %d Hz\n", path, rp.Fixture, rp.Seed, rp.Length, rp.TickHz)
	for _, c := range cps {
		fmt.Println(c)
	}
	if shot != "" {
		return headless(shot, s)
	}
	return nil
}

// traceReplay is -replay with -trace: the replay at one tick per frame,
// each tick simulated and rendered offscreen, every frame recorded (CPU
// phases "sim" and "render", GC, draws, uploads, submits; with no
// swapchain there is no present, so the cadence is the submit interval),
// then the trace written and its frame-time percentiles printed.
func traceReplay(path, tracePath, build, shot string) error {
	rp, err := replay.Load(path)
	if err != nil {
		return err
	}
	s, err := newFPSSimFor(rp.Fixture)
	if err != nil {
		return err
	}
	o, err := newOffscreen(s)
	if err != nil {
		return err
	}
	rec := frametrace.New(frametrace.Options{Build: build, Profile: "offscreen-1024x640", Fixture: rp.Fixture + " " + path})
	dt := float32(core.NewFixedStepHz(rp.TickHz, 0).StepSeconds())
	pl := rp.Player()
	for s.tick < rp.Length {
		rec.BeginFrame()
		end := rec.Phase("sim")
		s.step(pl.Input(s.tick), dt)
		end()
		end = rec.Phase("render")
		err := o.render(s)
		end()
		if err != nil {
			return err
		}
		rec.Submitted()
		rec.EndFrame()
	}
	f, err := os.Create(tracePath)
	if err != nil {
		return err
	}
	if err := rec.WriteJSONL(f); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	var cpu []int64
	for _, fr := range rec.Frames() {
		cpu = append(cpu, fr.CPUNs)
	}
	c, p := frametrace.Summarize(cpu), frametrace.Summarize(frametrace.SubmitIntervals(rec.Frames()))
	fmt.Printf("trace %s: %d frames; cpu p50 %.2f p95 %.2f p99 %.2f max %.2f ms; submit p50 %.2f p99 %.2f ms (offscreen: no present); gpu timing %s\n",
		tracePath, len(rec.Frames()), ms(c.P50), ms(c.P95), ms(c.P99), ms(c.Max), ms(p.P50), ms(p.P99), rec.Header().GPUTiming)
	if shot != "" {
		return o.png(shot)
	}
	return nil
}

func ms(ns int64) float64 { return float64(ns) / 1e6 }
