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
	"github.com/sushvibez/gfx/render"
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
	prev pose // the state before the last tick (rendering interpolates from it)
}

// pose is what a frame draws of the simulation: the camera and the
// movers. Rendering between two ticks draws the pose interpolated
// between them (G3-01).
type pose struct {
	pos         core.Vec3
	yaw, pitch  float32
	door, platX float32
}

func (s *fpsSim) pose() pose {
	return pose{pos: s.p.char.Pos, yaw: s.p.yaw, pitch: s.p.pitch, door: s.l.doorUp, platX: s.l.platX.Get()}
}

func lerp(a, b, t float32) float32 { return a + (b-a)*t }

// at is the pose a fraction alpha of the way from the previous tick to
// the current one. A respawn (a jump of more than a tick's travel) is not
// interpolated: it is drawn where it lands.
func (s *fpsSim) at(alpha float32) pose {
	a, b := s.prev, s.pose()
	if b.pos.Sub(a.pos).Length() > 1 {
		return b
	}
	return pose{
		pos:   a.pos.Add(b.pos.Sub(a.pos).Scale(alpha)),
		yaw:   lerp(a.yaw, b.yaw, alpha),
		pitch: lerp(a.pitch, b.pitch, alpha),
		door:  lerp(a.door, b.door, alpha),
		platX: lerp(a.platX, b.platX, alpha),
	}
}

// drawAt poses the scene at alpha for drawing, runs draw with that pose,
// and puts the scene back at the current tick. Posing the scene re-poses
// its physics bodies too, so they are re-posed at the tick's own values
// before the next tick runs: rendering never changes the simulation.
func (s *fpsSim) drawAt(alpha float32, draw func(pose) error) error {
	v := s.at(alpha)
	cur := s.pose()
	s.l.doorOpen.Set(v.door)
	s.l.platX.Set(v.platX)
	err := draw(v)
	s.l.doorOpen.Set(cur.door)
	s.l.platX.Set(cur.platX)
	if _, ferr := s.l.scene.Frame(); ferr != nil && err == nil {
		err = ferr
	}
	return err
}

func newFPSSim() (*fpsSim, error) { return newFPSSimFor(replayFixture) }

// newFPSSimFor is the simulation on the level a replay fixture names.
func newFPSSimFor(fixture string) (*fpsSim, error) {
	l, err := levelFor(fixture)
	if err != nil {
		return nil, err
	}
	s := &fpsSim{l: l, p: newPlayer(l), m: fpsActions()}
	s.prev = s.pose()
	return s, nil
}

// step runs one tick of dt seconds on in.
func (s *fpsSim) step(in action.Input, dt float32) {
	s.prev = s.pose()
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
	Tick        uint64
	Pos         core.Vec3
	Yaw, Pitch  float32
	DoorUp      float32
	InZone      bool
	PlateEnters int `json:",omitempty"` // trigger crossings so far
	Respawns    int `json:",omitempty"`
}

func (s *fpsSim) checkpoint() fpsCheckpoint {
	return fpsCheckpoint{Tick: s.tick, Pos: s.p.char.Pos, Yaw: s.p.yaw, Pitch: s.p.pitch, DoorUp: s.l.doorUp, InZone: s.p.inZone,
		PlateEnters: s.p.plateEnters, Respawns: s.p.respawns}
}

func (c fpsCheckpoint) String() string {
	return fmt.Sprintf("tick %4d  pos %7.3f %7.3f %7.3f  yaw %6.3f pitch %6.3f  door %.3f  plate %v (%d)  respawns %d",
		c.Tick, c.Pos.X, c.Pos.Y, c.Pos.Z, c.Yaw, c.Pitch, c.DoorUp, c.InZone, c.PlateEnters, c.Respawns)
}

// liveTickHz is the live loop's simulation rate (the replays' too).
const liveTickHz = 60

// ticker drives the simulation at fixed ticks from frame times — the live
// loop, and the tests that play it at other render cadences. A frame's
// input events are delivered to the next tick that runs, exactly once,
// however many frames go by without one; focus and gamepads are the
// latest snapshot.
type ticker struct {
	s       *fpsSim
	clock   *core.FixedStep
	dt      float32
	pending action.Input
}

func newTicker(s *fpsSim, hz int) *ticker {
	c := core.NewFixedStepHz(hz, 5) // at most five ticks a frame: a hitch drops time rather than spiralling
	return &ticker{s: s, clock: c, dt: float32(c.StepSeconds())}
}

// frame advances by elapsed with this frame's input and returns how many
// ticks ran and the interpolation fraction for drawing.
func (t *ticker) frame(elapsed time.Duration, in action.Input) (int, float32) {
	t.pending.Keys = append(t.pending.Keys, in.Keys...)
	t.pending.Mouse = append(t.pending.Mouse, in.Mouse...)
	t.pending.Pads, t.pending.Focused = in.Pads, in.Focused
	n := t.clock.Advance(elapsed)
	for i := 0; i < n; i++ {
		t.s.step(t.pending, t.dt)
		t.pending.Keys, t.pending.Mouse = nil, nil
	}
	return n, float32(t.clock.Alpha())
}

// playReplay runs a whole replay on a core.FixedStep fed with frame
// times from frames (frame i lasts frames(i)), recording a checkpoint
// every `every` ticks and at the end. It is bounded: it stops after the
// replay's last tick.
func playReplay(rp *replay.Replay, every uint64, frames func(i int) time.Duration) (*fpsSim, []fpsCheckpoint, error) {
	return playReplayDrawn(rp, every, frames, nil)
}

// playReplayDrawn is playReplay drawing a frame after each frame's ticks
// as the live loop does: draw gets the interpolation fraction (and runs
// inside fpsSim.drawAt, which poses the scene there and back).
func playReplayDrawn(rp *replay.Replay, every uint64, frames func(i int) time.Duration, draw func(s *fpsSim, alpha float32, v pose)) (*fpsSim, []fpsCheckpoint, error) {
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
		if draw != nil {
			alpha := float32(clock.Alpha())
			if err := s.drawAt(alpha, func(v pose) error { draw(s, alpha, v); return nil }); err != nil {
				return nil, nil, err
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
	rec := frametrace.New(frametrace.Options{Build: build, Profile: "offscreen-1024x640", Fixture: rp.Fixture + " " + path, GPUTiming: o.gpuTiming()})
	// Every pipeline built during the replay is a trace event; one built
	// on the render path names the material variant to warm (G3-06).
	o.r3.OnPipeline = func(e render.PipelineEvent) { rec.Event(e.String()) }
	dt := float32(core.NewFixedStepHz(rp.TickHz, 0).StepSeconds())
	pl := rp.Player()
	for s.tick < rp.Length {
		rec.BeginFrame()
		end := rec.Phase("sim")
		s.step(pl.Input(s.tick), dt)
		end()
		end = rec.Phase("render")
		err := o.renderTimed(s, rec) // GPU pass times arrive some frames later
		end()
		if err != nil {
			return err
		}
		rec.Submitted()
		rec.EndFrame()
	}
	o.timer.Flush(gpuFlushTimeout, rec.GPUPass) // the last frames' GPU times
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
	for _, label := range frametrace.GPUPassLabels(rec.Frames()) {
		g := frametrace.Summarize(frametrace.GPUPassTimes(rec.Frames(), label))
		fmt.Printf("  gpu %-12s p50 %.3f p95 %.3f max %.3f ms (%d frames)\n", label, ms(g.P50), ms(g.P95), ms(g.Max), g.N)
	}
	if shot != "" {
		return o.png(shot)
	}
	return nil
}

func ms(ns int64) float64 { return float64(ns) / 1e6 }
