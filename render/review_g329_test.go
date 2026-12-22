//go:build !js

package render

import (
	"bytes"
	"math"
	"testing"
	"time"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/particles"
)

// The reviewer's tests of the GPU emitter (roadmap G3-29): the compute
// pass against the CPU oracle at the corners of the parameters and at
// large ticks, steps taken by Render and by Flush, restart and SetParams,
// StepTime, blending and depth between emitters, an emitter's life inside
// a frame, frames that draw no emitter, the CPU fallback, allocations.
// Small capacities and small pictures throughout.

type reviewG329Case struct {
	name string
	p    particles.EmitterParams
}

// reviewG329Params are descriptions at the corners of the rules.
func reviewG329Params() []reviewG329Case {
	var out []reviewG329Case
	set := func(name string, capacity int, f func(p *particles.EmitterParams)) {
		p := particles.EmitterParams{
			Seed: uint32(len(out) + 1), Capacity: capacity, Rate: 300, Burst: 7,
			Pos: [3]float32{0, 1, 0}, Extent: [3]float32{0.2, 0.1, 0.2}, Dir: [3]float32{0.3, 1, -0.2}, Cone: 0.5,
			Speed: [2]float32{2, 5}, Life: [2]float32{0.4, 1.2},
			Gravity: [3]float32{0, -9.8, 0}, Wind: [3]float32{1, 0, 0}, Drag: 0.5,
		}
		f(&p)
		out = append(out, reviewG329Case{name, p})
	}
	set("plain", 256, func(p *particles.EmitterParams) {})
	set("rate 0, burst only", 64, func(p *particles.EmitterParams) { p.Rate, p.Burst = 0, 40 })
	set("rate 0, burst over the capacity", 64, func(p *particles.EmitterParams) { p.Rate, p.Burst = 0, 150 })
	set("no spawns at all", 16, func(p *particles.EmitterParams) { p.Rate, p.Burst = 0, 0 })
	set("rate far over the capacity", 7, func(p *particles.EmitterParams) { p.Rate, p.Burst = 100000, 3 })
	set("capacity 1", 1, func(p *particles.EmitterParams) {})
	set("capacity 1, slow", 1, func(p *particles.EmitterParams) { p.Rate, p.Burst = 2, 0 })
	set("capacity 37", 37, func(p *particles.EmitterParams) {})
	set("capacity 63", 63, func(p *particles.EmitterParams) {})
	set("capacity 65", 65, func(p *particles.EmitterParams) { p.Rate = 90 })
	set("capacity 100, long lives", 100, func(p *particles.EmitterParams) { p.Life = [2]float32{3, 5} })
	set("one lifetime", 128, func(p *particles.EmitterParams) { p.Life = [2]float32{0.5, 0.5} })
	set("a life of one tick", 32, func(p *particles.EmitterParams) { p.Life = [2]float32{1.0 / 60, 1.0 / 60} })
	set("no life given", 32, func(p *particles.EmitterParams) { p.Life = [2]float32{} })
	set("a fraction of a spawn a tick", 16, func(p *particles.EmitterParams) { p.Rate, p.Burst = 7, 0 })
	set("a short tick", 200, func(p *particles.EmitterParams) { p.Tick = 1.0 / 240 })
	set("a long tick", 20, func(p *particles.EmitterParams) { p.Tick, p.Life = 0.1, [2]float32{0.1, 0.7} })
	set("exactly the capacity a tick", 60, func(p *particles.EmitterParams) { p.Rate, p.Burst = 3600, 0 })
	set("zero cone, no drag", 64, func(p *particles.EmitterParams) { p.Cone, p.Drag = 0, 0 })
	set("no dir, a whole sphere", 64, func(p *particles.EmitterParams) { p.Dir, p.Cone = [3]float32{}, math.Pi })
	set("along x", 64, func(p *particles.EmitterParams) { p.Dir = [3]float32{-1, 0, 0} })
	set("drag 45 a second", 64, func(p *particles.EmitterParams) { p.Drag = 45 })
	set("drag 100 a second", 64, func(p *particles.EmitterParams) { p.Drag = 100 })
	set("one speed, no box", 64, func(p *particles.EmitterParams) { p.Speed, p.Extent = [2]float32{3, 3}, [3]float32{} })
	set("far from its frame's origin", 64, func(p *particles.EmitterParams) { p.Pos = [3]float32{20000, -3000, 9000} })
	set("ground, no bounce", 64, func(p *particles.EmitterParams) { p.HasGround, p.Ground, p.Bounce = true, 0.5, 0 })
	set("ground, full bounce", 64, func(p *particles.EmitterParams) { p.HasGround, p.Ground, p.Bounce = true, 0.5, 1 })
	return out
}

// reviewG329Compare holds a buffer read back to the oracle's slots: which
// spawn is in which slot, its birth and its life exactly, where it is and
// how fast within a float tolerance. It returns how many live states
// differ in their floats, and how many were compared.
func reviewG329Compare(t *testing.T, name string, got []particles.EmitterParticle, o *particles.Emitter) (off, compared int) {
	t.Helper()
	if len(got) != len(o.Parts) {
		t.Fatalf("%s: %d slots read back, the oracle has %d", name, len(got), len(o.Parts))
	}
	for slot := range got {
		g, w := got[slot], o.Parts[slot]
		if g.Birth != w.Birth || g.Life != w.Life || g.Index != w.Index {
			t.Fatalf("%s, tick %d, slot %d: the buffer holds spawn %d (born %d, life %d), the oracle spawn %d (born %d, life %d)",
				name, o.Tick, slot, g.Index, g.Birth, g.Life, w.Index, w.Birth, w.Life)
		}
		if w.Life == 0 {
			if g != (particles.EmitterParticle{}) {
				t.Fatalf("%s, tick %d, slot %d: an empty slot is not zero: %+v", name, o.Tick, slot, g)
			}
			continue
		}
		compared++
		bad := false
		for a := 0; a < 3; a++ {
			tol := 1e-3 + 2e-6*math.Abs(float64(w.Pos[a]))
			if math.Abs(float64(g.Pos[a]-w.Pos[a])) > tol || math.Abs(float64(g.Vel[a]-w.Vel[a])) > 1e-3+1e-4*math.Abs(float64(w.Vel[a])) {
				bad = true
			}
			if g.Pos[a] != g.Pos[a] || g.Vel[a] != g.Vel[a] {
				t.Fatalf("%s, tick %d, slot %d: not a number: %v %v", name, o.Tick, slot, g.Pos, g.Vel)
			}
		}
		if bad {
			if !o.P.HasGround {
				t.Fatalf("%s, tick %d, slot %d (spawn %d): the buffer has it at %v moving %v, the oracle at %v moving %v", name, o.Tick, slot, g.Index, g.Pos, g.Vel, w.Pos, w.Vel)
			}
			off++
		}
		if o.P.HasGround && g.Pos[1] < o.P.Ground {
			t.Fatalf("%s, tick %d, slot %d: under the ground at %v", name, o.Tick, slot, g.Pos)
		}
	}
	return off, compared
}

// The compute pass is the oracle at every corner: the slots after uneven
// batches (some of more ticks than one dispatch takes), and after each the
// counts the emitter reports without reading anything.
func TestReviewG329GPUCorners(t *testing.T) {
	_, _, r3 := emitterRenderer(t)
	before := gpu.ErrorCount()
	batches := []int{1, 3, 8, 13, 20, 5, 8, 2, 30, 9}
	for _, c := range reviewG329Params() {
		e := gpuEmitter(t, r3, c.p)
		o := particles.NewEmitter(c.p)
		off, compared := 0, 0
		for i := 0; o.Tick < 190; i++ {
			n := batches[i%len(batches)]
			e.Step(n)
			if st := e.Stats(); st.Pending != n || st.Tick != o.Tick {
				t.Fatalf("%s: %d steps asked for: %+v", c.name, n, st)
			}
			e.Flush()
			for s := 0; s < n; s++ {
				o.Step()
			}
			a, b := reviewG329Compare(t, c.name, readState(t, e), o)
			off, compared = off+a, compared+b
			st := e.Stats()
			if st.Tick != o.Tick || st.Pending != 0 || st.Spawned != o.Spawned || st.Replaced != o.Replaced || !st.GPU || st.Capacity != len(o.Parts) || e.Live() != o.Live() {
				t.Fatalf("%s: stats %+v, live %d; the oracle: tick %d, spawned %d, replaced %d, live %d of %d", c.name, st, e.Live(), o.Tick, o.Spawned, o.Replaced, o.Live(), len(o.Parts))
			}
		}
		if off*20 > compared {
			t.Errorf("%s: %d of %d particle states differ from the oracle", c.name, off, compared)
		}
		if testing.Verbose() {
			t.Logf("%s: %d states compared, %d off (ground: a tick apart); spawned %d, replaced %d", c.name, compared, off, o.Spawned, o.Replaced)
		}
		e.Release()
	}
	if gpu.ErrorCount() != before {
		t.Fatal("GPU validation errors")
	}
}

// Where 32 bits matter: the spawn index passing 2^32 inside the run, and
// ticks past 2^24 and 2^31. The emitter is put at such a tick with its
// slots empty (as the oracle is) and the two run on from there; and a dot
// drawn at tick 2^31 is the dot drawn at tick 20.
func TestReviewG329GPULargeTicks(t *testing.T) {
	s := newEmitScene(t)
	before := gpu.ErrorCount()
	base := reviewG329Params()[0].p
	flood := base
	flood.Rate, flood.Burst, flood.Capacity = 6000, 0, 50
	wide := flood
	wide.Capacity = 4096
	long := base
	long.Capacity, long.Life = 100, [2]float32{3, 5}
	for _, c := range []struct {
		name  string
		p     particles.EmitterParams
		tick0 uint32
	}{
		{"spawn 2^32, overflowing", flood, (1<<32)/100 - 20},
		{"spawn 2^32", wide, (1<<32)/100 - 20},
		{"tick 2^24", long, 1<<24 - 9},
		{"tick 2^31", long, 1<<31 - 9},
	} {
		e := gpuEmitter(t, s.r3, c.p)
		e.tick = c.tick0
		o := &particles.Emitter{P: e.Params(), Parts: make([]particles.EmitterParticle, c.p.Capacity), Tick: c.tick0, Spawned: c.p.SpawnTotal(c.tick0)}
		for _, n := range []int{5, 8, 1, 19, 8, 30, 3} {
			e.Step(n)
			e.Flush()
			for i := 0; i < n; i++ {
				o.Step()
			}
			reviewG329Compare(t, c.name, readState(t, e), o)
			if st := e.Stats(); st.Tick != o.Tick || st.Spawned != o.Spawned {
				t.Fatalf("%s: stats %+v; the oracle is at tick %d with %d spawned", c.name, st, o.Tick, o.Spawned)
			}
		}
		e.Release()
	}
	// The draw at a large tick: one opaque dot a tick, each living six.
	p := dot(0, [3]float32{0, 1, 0}, [3]float32{0.2, 0.7, 0.3}, 1, false)
	p.Rate, p.Life = 60, [2]float32{0.1, 0.1}
	var probes [2][3]float64
	for i, tick0 := range []uint32{0, 1 << 31} {
		e := gpuEmitter(t, s.r3, p)
		e.tick = tick0
		e.Step(20)
		e.Flush()
		probes[i] = rgbAt(s.frame(emitHard, false, emitEye, emitAt), emW/2, emH/2)
		e.Release()
	}
	if probes[0] != probes[1] || probes[0][1] < 0.6 {
		t.Errorf("the dot at tick 20 is %v, at tick 2^31+20 %v", probes[0], probes[1])
	}
	if gpu.ErrorCount() != before {
		t.Fatal("GPU validation errors")
	}
}

type reviewG329Opts struct {
	mode        int
	noDraws     bool             // not even the wall: a frame with no draws at all
	afterBegin  func()           // between Begin and Render
	afterRender func()           // between Render and Submit
	dview       *gpu.TextureView // nil: the scene's depth
	eye, at     core.Vec3        // equal: the scene's
	wallOff     core.Vec3        // moves the wall
}

// reviewG329Frame is emitScene.frame with a way in between its steps.
func reviewG329Frame(s *emitScene, o reviewG329Opts) []byte {
	s.t.Helper()
	r3 := s.r3
	eye, at := emitEye, emitAt
	if o.eye != o.at {
		eye, at = o.eye, o.at
	}
	dview := s.dview
	if o.dview != nil {
		dview = o.dview
	}
	vp := core.Mat4Perspective(0.9, float32(emW)/float32(emH), 0.1, 100).Mul(core.Mat4LookAt(eye, at, core.V3(0, 1, 0)))
	r3.SetParticles(s.sprites)
	r3.Begin(vp, core.V3(0.2, -1, -0.5), eye)
	if !o.noDraws {
		r3.DrawMaterial(r3.CubeMesh(), core.Mat4Translate(core.V3(0, 1, -4).Add(o.wallOff)).Mul(core.Mat4Scale(core.V3(40, 40, 1))), s.wallM)
	}
	if o.afterBegin != nil {
		o.afterBegin()
	}
	if o.mode == emitVelocity {
		r3.setVelocity(s.mview, nil)
	} else {
		r3.setVelocity(nil, nil)
	}
	r3.DeferRain, r3.KeepDepth = o.mode == emitSoft, o.mode == emitSoft
	enc := s.dev.CreateCommandEncoder()
	if err := r3.Render(enc, s.view, dview, gpu.Color{A: 1}); err != nil {
		s.t.Fatal(err)
	}
	if o.mode == emitSoft {
		r3.RenderRain(enc, s.view, dview)
	}
	if o.afterRender != nil {
		o.afterRender()
	}
	s.q.Submit(enc.Finish())
	pix, err := s.dev.ReadTexture(s.q, s.target, emW, emH)
	if err != nil {
		s.t.Fatal(err)
	}
	return pix
}

var reviewG329Modes = []string{"hard", "soft", "after motion vectors"}

// Steps taken by Render, not by Flush: 27 asked for are taken eight a
// frame, the rest pending, and after each frame the buffer is the oracle
// at the tick the emitter says it is at; so too in a frame with no draws
// at all, with the emitter hidden, and with it culled.
func TestReviewG329RenderSteps(t *testing.T) {
	s := newEmitScene(t)
	before := gpu.ErrorCount()
	p := fountain(41, 96)
	p.BoundsLo, p.BoundsHi = [3]float32{-3, 0, -3}, [3]float32{3, 6, 3}
	e := gpuEmitter(t, s.r3, p)
	o := particles.NewEmitter(e.Params())
	check := func(what string, tick uint32, pending int) {
		t.Helper()
		if st := e.Stats(); st.Tick != tick || st.Pending != pending {
			t.Fatalf("%s: %+v, want tick %d with %d pending", what, st, tick, pending)
		}
		for o.Tick < tick {
			o.Step()
		}
		reviewG329Compare(t, what, readState(t, e), o)
		if st := e.Stats(); st.Spawned != o.Spawned || st.Replaced != o.Replaced || e.Live() != o.Live() {
			t.Fatalf("%s: %+v, live %d; the oracle spawned %d, replaced %d, %d live", what, st, e.Live(), o.Spawned, o.Replaced, o.Live())
		}
	}
	e.Step(27)
	for i, want := range []struct {
		tick    uint32
		pending int
	}{{8, 19}, {16, 11}, {24, 3}, {27, 0}, {27, 0}} {
		reviewG329Frame(s, reviewG329Opts{mode: i % 3})
		check("a frame of a 27-tick backlog", want.tick, want.pending)
	}
	e.Step(3)
	reviewG329Frame(s, reviewG329Opts{noDraws: true})
	check("a frame with no draws", 30, 0)
	e.Step(2)
	reviewG329Frame(s, reviewG329Opts{mode: emitVelocity, noDraws: true})
	check("a frame with no draws that writes motion vectors", 32, 0)
	e.Hidden = true
	e.Step(4)
	reviewG329Frame(s, reviewG329Opts{})
	check("a frame with the emitter hidden", 36, 0)
	e.Hidden = false
	e.Step(5)
	reviewG329Frame(s, reviewG329Opts{eye: emitEye, at: core.V3(60, 1, 6)})
	if !e.Stats().Culled {
		t.Fatal("looking away from its bounds, the emitter is not culled")
	}
	check("a frame with the emitter culled", 41, 0)
	if o.Replaced == 0 {
		t.Fatal("the run never overflowed")
	}
	if gpu.ErrorCount() != before {
		t.Fatal("GPU validation errors")
	}
}

// Flush between a Render that stepped the emitter and that frame's Submit
// (the hazard Flush's comment names). Whatever the emitter does about it,
// what it then says must be true: the buffer is the oracle's at the tick
// Stats reports.
func TestReviewG329FlushInsideFrame(t *testing.T) {
	s := newEmitScene(t)
	before := gpu.ErrorCount()
	e := gpuEmitter(t, s.r3, fountain(43, 64))
	e.Step(3)
	reviewG329Frame(s, reviewG329Opts{afterRender: func() {
		e.Step(5)
		e.Flush()
	}})
	// Whatever was left pending is taken by a frame of its own.
	for i := 0; i < 2 && e.Stats().Pending > 0; i++ {
		reviewG329Frame(s, reviewG329Opts{})
	}
	st := e.Stats()
	if st.Pending != 0 || st.Tick != 8 {
		t.Fatalf("three ticks in a frame and five flushed inside it: %+v", st)
	}
	o := particles.NewEmitter(e.Params())
	for o.Tick < st.Tick {
		o.Step()
	}
	got := readState(t, e)
	wrong := 0
	first := ""
	for slot := range got {
		g, w := got[slot], o.Parts[slot]
		same := g.Birth == w.Birth && g.Life == w.Life && g.Index == w.Index
		for a := 0; a < 3 && same; a++ {
			same = math.Abs(float64(g.Pos[a]-w.Pos[a])) < 1e-3 && math.Abs(float64(g.Vel[a]-w.Vel[a])) < 1e-3
		}
		if !same {
			if wrong == 0 {
				t.Logf("slot %d: the buffer has spawn %d born %d at %v, the oracle spawn %d born %d at %v", slot, g.Index, g.Birth, g.Pos, w.Index, w.Birth, w.Pos)
				first = "see the log"
			}
			wrong++
		}
	}
	if wrong != 0 {
		t.Errorf("after a Flush between Render and Submit the emitter reports tick %d, %d spawned, %d live, and %d of its %d slots are not the oracle's at that tick (%d live in the buffer; %s)",
			st.Tick, st.Spawned, e.Live(), wrong, len(got), liveSlots(got), first)
	}
	if gpu.ErrorCount() != before {
		t.Fatal("GPU validation errors")
	}
}

// Restart in the picture: a restarted emitter draws nothing (the frame is
// the frame with no emitter, byte for byte, though its buffer still holds
// the earlier run), and the same ticks then give the same picture again.
func TestReviewG329RestartPicture(t *testing.T) {
	s := newEmitScene(t)
	before := gpu.ErrorCount()
	for mode, name := range reviewG329Modes {
		none := s.frame(mode, false, emitEye, emitAt)
		p := fountain(45, 128)
		p.Size = [2]float32{0.08, 0.2}
		e := newEmitter(t, s.r3, p)
		// At tick 0, before any step: nothing.
		if worst, _ := picDiff(s.frame(mode, false, emitEye, emitAt), none, 0); worst != 0 {
			t.Errorf("%s: an emitter that has not stepped changed the picture by %d/255", name, worst)
		}
		e.Step(40)
		e.Flush()
		first := s.frame(mode, false, emitEye, emitAt)
		if _, lit := picDiff(first, none, 8); lit < 100 {
			t.Fatalf("%s: the fountain changes only %d pixels", name, lit)
		}
		e.Restart()
		if worst, over := picDiff(s.frame(mode, false, emitEye, emitAt), none, 0); worst != 0 {
			t.Errorf("%s: after Restart the emitter still draws: %d pixels differ from the empty frame, worst %d/255", name, over, worst)
		}
		if st := e.Stats(); st.Tick != 0 || st.Spawned != 0 || st.Replaced != 0 || st.Pending != 0 || e.Live() != 0 {
			t.Errorf("%s: after Restart and a frame: %+v, %d live", name, st, e.Live())
		}
		// One step taken by the frame itself: only what that step spawned.
		e.Step(1)
		s.frame(mode, false, emitEye, emitAt)
		for slot, q := range readState(t, e) {
			if q.Life != 0 && q.Birth != 1 {
				t.Fatalf("%s: slot %d still holds spawn %d of the earlier run (born at %d)", name, slot, q.Index, q.Birth)
			}
		}
		e.Step(39)
		e.Flush()
		if again := s.frame(mode, false, emitEye, emitAt); !bytes.Equal(again, first) {
			worst, over := picDiff(again, first, 0)
			t.Errorf("%s: the replay's picture differs from the first run's at %d pixels (worst %d/255)", name, over, worst)
		}
		e.Release()
	}
	if gpu.ErrorCount() != before {
		t.Fatal("GPU validation errors")
	}
}

// SetParams restarts for exactly the fields it names (Seed, Rate, Burst,
// Tick, Life), keeps the capacity, keeps pending steps otherwise, and a
// change that does not restart applies from the next step as it does to
// the oracle; a restart by SetParams then runs as a new emitter would.
func TestReviewG329SetParams(t *testing.T) {
	_, _, r3 := emitterRenderer(t)
	before := gpu.ErrorCount()
	base := fountain(47, 80)
	for _, c := range []struct {
		name    string
		restart bool
		f       func(p *particles.EmitterParams)
	}{
		{"Seed", true, func(p *particles.EmitterParams) { p.Seed++ }},
		{"Rate", true, func(p *particles.EmitterParams) { p.Rate = 301 }},
		{"Burst", true, func(p *particles.EmitterParams) { p.Burst = 8 }},
		{"Tick", true, func(p *particles.EmitterParams) { p.Tick = 1.0 / 30 }},
		{"Life[0]", true, func(p *particles.EmitterParams) { p.Life[0] = 0.5 }},
		{"Life[1]", true, func(p *particles.EmitterParams) { p.Life[1] = 1.5 }},
		{"Tick, the default spelled out", false, func(p *particles.EmitterParams) { p.Tick = 1.0 / 60 }},
		{"Capacity", false, func(p *particles.EmitterParams) { p.Capacity = 4096 }},
		{"nothing", false, func(p *particles.EmitterParams) {}},
		{"Pos", false, func(p *particles.EmitterParams) { p.Pos[0] = 9 }},
		{"Extent", false, func(p *particles.EmitterParams) { p.Extent[1] = 2 }},
		{"Dir", false, func(p *particles.EmitterParams) { p.Dir = [3]float32{1, 0, 0} }},
		{"Cone", false, func(p *particles.EmitterParams) { p.Cone = 1 }},
		{"Speed", false, func(p *particles.EmitterParams) { p.Speed = [2]float32{1, 9} }},
		{"Gravity", false, func(p *particles.EmitterParams) { p.Gravity[1] = -1 }},
		{"Wind", false, func(p *particles.EmitterParams) { p.Wind[2] = 4 }},
		{"Drag", false, func(p *particles.EmitterParams) { p.Drag = 2 }},
		{"the ground", false, func(p *particles.EmitterParams) { p.HasGround, p.Ground, p.Bounce = true, 0.9, 0.5 }},
		{"Kind", false, func(p *particles.EmitterParams) { p.Kind = particles.Chip }},
		{"Size", false, func(p *particles.EmitterParams) { p.Size[1] = 1 }},
		{"Color", false, func(p *particles.EmitterParams) { p.Color[1][2] = 1 }},
		{"Emit", false, func(p *particles.EmitterParams) { p.Emit[0] = 5 }},
		{"Additive", false, func(p *particles.EmitterParams) { p.Additive = true }},
		{"Bounds", false, func(p *particles.EmitterParams) { p.BoundsHi = [3]float32{1, 1, 1} }},
	} {
		e := gpuEmitter(t, r3, base)
		o := particles.NewEmitter(e.Params())
		e.Step(16)
		e.Flush()
		for o.Tick < 16 {
			o.Step()
		}
		e.Step(5) // asked for and not yet taken
		p := e.Params()
		c.f(&p)
		e.SetParams(p)
		st := e.Stats()
		if st.Capacity != 80 || e.Params().Capacity != 80 {
			t.Fatalf("%s: the capacity is now %d", c.name, st.Capacity)
		}
		if c.restart {
			if st.Tick != 0 || st.Pending != 0 || st.Spawned != 0 || st.Replaced != 0 || e.Live() != 0 {
				t.Fatalf("a new %s did not restart the emitter: %+v, %d live", c.name, st, e.Live())
			}
			if n := liveSlots(readState(t, e)); n != 0 {
				t.Fatalf("a new %s restarted the emitter with %d live slots", c.name, n)
			}
			o = particles.NewEmitter(e.Params())
			e.Step(5)
		} else {
			if st.Tick != 16 || st.Pending != 5 || st.Spawned != o.Spawned || st.Replaced != o.Replaced {
				t.Fatalf("a new %s: %+v, want tick 16 with 5 pending as before", c.name, st)
			}
			o.P = e.Params()
		}
		// The pending five and twenty more, under the new description.
		e.Step(20)
		e.Flush()
		for i := 0; i < 25; i++ {
			o.Step()
		}
		if off, n := reviewG329Compare(t, "after a new "+c.name, readState(t, e), o); off*10 > n {
			t.Fatalf("after a new %s: %d of %d states differ from the oracle given the same change at the same tick", c.name, off, n)
		}
		if st := e.Stats(); st.Tick != o.Tick || st.Spawned != o.Spawned || st.Replaced != o.Replaced || e.Live() != o.Live() {
			t.Fatalf("after a new %s: %+v, live %d; the oracle: tick %d, spawned %d, replaced %d, live %d", c.name, st, e.Live(), o.Tick, o.Spawned, o.Replaced, o.Live())
		}
		e.Release()
	}
	if gpu.ErrorCount() != before {
		t.Fatal("GPU validation errors")
	}
}

// SetParams in the picture: the blend and the kind change from the next
// frame (the emitter's bind groups are those of the other pipelines), hard
// and soft, with no validation error.
func TestReviewG329SetParamsPicture(t *testing.T) {
	s := newEmitScene(t)
	before := gpu.ErrorCount()
	c := [3]float32{0.2, 0.5, 0.1}
	const a = 0.5
	for mode, name := range reviewG329Modes {
		wall := rgbAt(s.frame(mode, false, emitEye, emitAt), emW/2, emH/2)
		e := newEmitter(t, s.r3, dot(1, [3]float32{0, 1, 0}, c, a, false))
		e.Step(1)
		for i, added := range []bool{false, true, false, true, true, false} {
			p := e.Params()
			p.Additive = added
			e.SetParams(p)
			if e.Stats().Tick != min(uint32(i), 1) && i > 0 {
				t.Fatalf("%s: a new blend restarted the emitter: %+v", name, e.Stats())
			}
			got := rgbAt(s.frame(mode, false, emitEye, emitAt), emW/2, emH/2)
			for ch := 0; ch < 3; ch++ {
				want := wall[ch]*(1-a) + float64(c[ch])*a
				if added {
					want = wall[ch] + float64(c[ch])*a
				}
				if math.Abs(got[ch]-min(want, 1)) > 3.0/255 {
					t.Errorf("%s, change %d to added %v: channel %d is %.3f, want %.3f", name, i, added, ch, got[ch], want)
				}
			}
		}
		// Another kind: still drawn, from the next frame.
		p := e.Params()
		p.Kind, p.Additive = particles.Chip, false
		e.SetParams(p)
		chip := s.frame(mode, false, emitEye, emitAt)
		p.Kind = particles.Puff
		e.SetParams(p)
		puff := s.frame(mode, false, emitEye, emitAt)
		if bytes.Equal(chip, puff) {
			t.Errorf("%s: a chip and a puff are the same picture", name)
		}
		e.Release()
	}
	if gpu.ErrorCount() != before {
		t.Fatal("GPU validation errors")
	}
}

// StepTime: the ticks asked for are the whole ticks in the time given, to
// the nanosecond, however it is cut (no drift, none lost); a negative or
// zero time is nothing, a huge one a quarter of a second; Restart forgets
// the part of a tick kept.
func TestReviewG329StepTime(t *testing.T) {
	_, _, r3 := emitterRenderer(t)
	for _, tickS := range []float32{0, 1.0 / 240, 0.1, 1.0 / 1000} {
		p := fountain(2, 8)
		p.Tick = tickS
		tick := time.Duration(float64(p.TickSeconds())*1e9 + 0.5)
		// Odd cuts from a fixed sequence, each under the stall limit.
		e := newEmitter(t, r3, p)
		var total time.Duration
		x := uint32(12345)
		for i := 0; i < 5000; i++ {
			x = x*1664525 + 1013904223
			dt := time.Duration(x>>8)%(40*time.Millisecond) + 1
			if i%7 == 0 {
				dt = time.Duration(x>>20) + 1 // a few nanoseconds to a few microseconds
			}
			e.StepTime(dt)
			total += dt
			if got, want := e.Stats().Pending, int(total/tick); got != want {
				t.Fatalf("tick %v: after %d calls and %v, %d ticks asked for, want %d", tick, i+1, total, got, want)
			}
		}
		e.Release()
		// A nanosecond at a time: exactly one tick at the last of them.
		e = newEmitter(t, r3, p)
		for i := time.Duration(0); i < tick-1; i++ {
			e.StepTime(1)
		}
		if n := e.Stats().Pending; n != 0 {
			t.Fatalf("tick %v: %d ticks a nanosecond short of one", tick, n)
		}
		e.StepTime(1)
		if n := e.Stats().Pending; n != 1 {
			t.Fatalf("tick %v: %d ticks after exactly one tick of nanoseconds", tick, n)
		}
		// Nothing, and less than nothing.
		e.StepTime(tick - 1)
		e.StepTime(0)
		e.StepTime(-time.Hour)
		e.StepTime(math.MinInt64)
		if n := e.Stats().Pending; n != 1 {
			t.Fatalf("tick %v: zero and negative times changed the count to %d", tick, n)
		}
		e.StepTime(1)
		if n := e.Stats().Pending; n != 2 {
			t.Fatalf("tick %v: a negative time took from the kept part of a tick: %d ticks", tick, n)
		}
		// A stall.
		e.StepTime(math.MaxInt64)
		if got, want := e.Stats().Pending, 2+int(250*time.Millisecond/tick); got != want {
			t.Fatalf("tick %v: a stall asked for %d ticks in all, want %d", tick, got, want)
		}
		// Restart forgets the kept part.
		e.Restart()
		e.StepTime(tick - 1)
		e.Restart()
		e.StepTime(tick - 1)
		if st := e.Stats(); st.Pending != 0 || st.Tick != 0 {
			t.Fatalf("tick %v: Restart kept part of a tick: %+v", tick, st)
		}
		e.Release()
	}
}

// Two emitters in one frame, one blended and one added, in one place: the
// second made is composited over the first, either way round, in each of
// the three passes that draw particles; and since emitters write no
// depth, an emitter made later is drawn over one made earlier even from
// behind it, and over a SetParticles sprite in front of it.
func TestReviewG329TwoEmitters(t *testing.T) {
	s := newEmitScene(t)
	before := gpu.ErrorCount()
	ca, cb := [3]float32{0.7, 0.1, 0.1}, [3]float32{0.1, 0.3, 0.5}
	const a = 0.5
	at := [3]float32{0, 1, 0}
	for mode, name := range reviewG329Modes {
		wall := rgbAt(s.frame(mode, false, emitEye, emitAt), emW/2, emH/2)
		for _, addedFirst := range []bool{false, true} {
			var es [2]*Emitter3D
			if addedFirst {
				es[0] = newEmitter(t, s.r3, dot(1, at, cb, a, true))
				es[1] = newEmitter(t, s.r3, dot(1, at, ca, a, false))
			} else {
				es[0] = newEmitter(t, s.r3, dot(1, at, ca, a, false))
				es[1] = newEmitter(t, s.r3, dot(1, at, cb, a, true))
			}
			es[0].Step(1)
			es[1].Step(1)
			got := rgbAt(s.frame(mode, false, emitEye, emitAt), emW/2, emH/2)
			for ch := 0; ch < 3; ch++ {
				w, blend, add := wall[ch], float64(ca[ch])*a, float64(cb[ch])*a
				want := w*(1-a) + blend + add
				if addedFirst {
					want = (w+add)*(1-a) + blend
				}
				if math.Abs(got[ch]-min(want, 1)) > 3.0/255 {
					t.Errorf("%s, the added one first %v: channel %d is %.3f, want %.3f (the wall alone %.3f)", name, addedFirst, ch, got[ch], want, wall[ch])
				}
			}
			es[0].Release()
			es[1].Release()
		}
		// No depth is written: a red dot made second, half a metre behind
		// an opaque green one, is what shows.
		front := newEmitter(t, s.r3, dot(1, [3]float32{0, 1, 2}, [3]float32{0.1, 0.9, 0.1}, 1, false))
		back := newEmitter(t, s.r3, dot(1, [3]float32{0, 1, 1.5}, [3]float32{0.9, 0.1, 0.1}, 1, false))
		front.Step(1)
		back.Step(1)
		if got := rgbAt(s.frame(mode, false, emitEye, emitAt), emW/2, emH/2); got[0] < 0.8 || got[1] > 0.2 {
			t.Errorf("%s: of two opaque dots the one made later, behind, should cover the other: %v", name, got)
		}
		back.Release()
		// And a sprite in front of an emitter's dot is under it.
		s.sprites = []particles.Sprite{{Pos: particles.Vec3{Y: 1, Z: 2.5}, Radius: 0.5, Color: [3]float32{0.1, 0.1, 0.9}, Alpha: 1, Emit: 1, Kind: particles.Glow}}
		if got := rgbAt(s.frame(mode, false, emitEye, emitAt), emW/2, emH/2); got[1] < 0.8 || got[2] > 0.2 {
			t.Errorf("%s: an emitter's dot behind a sprite should cover it (emitters are drawn after the sprites): %v", name, got)
		}
		front.Hidden = true
		if got := rgbAt(s.frame(mode, false, emitEye, emitAt), emW/2, emH/2); got[2] < 0.8 {
			t.Errorf("%s: with the emitter hidden the sprite should show: %v", name, got)
		}
		s.sprites = nil
		front.Release()
	}
	if gpu.ErrorCount() != before {
		t.Fatal("GPU validation errors")
	}
}

// A frame that draws no emitter is the frame of a renderer that has none,
// byte for byte, in each pass that draws particles and with a sprite in
// it: an emitter not yet stepped, hidden, culled, restarted or released
// changes nothing.
func TestReviewG329FramesWithoutEmitters(t *testing.T) {
	s := newEmitScene(t)
	before := gpu.ErrorCount()
	for _, sprite := range []bool{false, true} {
		s.sprites = nil
		if sprite {
			s.sprites = []particles.Sprite{{Pos: particles.Vec3{X: 0.4, Y: 1.2, Z: 1}, Radius: 0.6, Color: [3]float32{0.6, 0.6, 0.6}, Alpha: 0.7, Seed: 0.3}}
		}
		for mode, name := range reviewG329Modes {
			none := s.frame(mode, false, emitEye, emitAt)
			same := func(what string) {
				t.Helper()
				if worst, over := picDiff(s.frame(mode, false, emitEye, emitAt), none, 0); worst != 0 {
					t.Errorf("%s, sprite %v: %s changed %d pixels (worst %d/255)", name, sprite, what, over, worst)
				}
			}
			p := dot(3, [3]float32{0, 1, 0}, [3]float32{0.1, 0.9, 0.1}, 1, true)
			e := newEmitter(t, s.r3, p)
			same("an emitter that has not stepped")
			e.Hidden = true
			e.Step(1)
			same("a hidden emitter")
			if e.Stats().Tick != 1 {
				t.Fatalf("the hidden emitter did not step: %+v", e.Stats())
			}
			e.Hidden = false
			if worst, _ := picDiff(s.frame(mode, false, emitEye, emitAt), none, 0); worst == 0 {
				t.Fatalf("%s: the emitter, shown, changes nothing: the test proves nothing", name)
			}
			p.BoundsLo, p.BoundsHi = [3]float32{200, 200, 200}, [3]float32{201, 201, 201}
			e.SetParams(p)
			same("an emitter whose bounds are out of view")
			if !e.Stats().Culled {
				t.Fatalf("%s: the emitter is not culled: %+v", name, e.Stats())
			}
			e.Restart()
			same("a restarted emitter")
			e.Step(1)
			e.Release()
			same("a released emitter")
		}
	}
	s.sprites = nil
	if gpu.ErrorCount() != before {
		t.Fatal("GPU validation errors")
	}
}

// An emitter's life inside a frame: made and stepped between Begin and
// Render it is drawn in that frame; released there it is not; released
// between Render and Submit the frame still submits cleanly; and with the
// renderer released first every call on it is ignored.
func TestReviewG329Lifecycle(t *testing.T) {
	s := newEmitScene(t)
	before := gpu.ErrorCount()
	green := dot(1, [3]float32{0, 1, 0}, [3]float32{0.1, 0.9, 0.1}, 1, false)
	for mode, name := range reviewG329Modes {
		none := reviewG329Frame(s, reviewG329Opts{mode: mode})
		var e *Emitter3D
		pix := reviewG329Frame(s, reviewG329Opts{mode: mode, afterBegin: func() {
			e = newEmitter(t, s.r3, green)
			e.Step(1)
		}})
		if g := rgbAt(pix, emW/2, emH/2)[1]; g < 0.8 {
			t.Errorf("%s: an emitter made and stepped between Begin and Render is not in that frame: green %.3f", name, g)
		}
		pix = reviewG329Frame(s, reviewG329Opts{mode: mode, afterBegin: e.Release})
		if worst, _ := picDiff(pix, none, 0); worst != 0 {
			t.Errorf("%s: an emitter released between Begin and Render changed the frame by %d/255", name, worst)
		}
		e = newEmitter(t, s.r3, green)
		e.Step(1)
		reviewG329Frame(s, reviewG329Opts{mode: mode, afterRender: func() {
			e.Release()
			e.Release()
		}})
		if gpu.ErrorCount() != before {
			t.Fatalf("%s: releasing an emitter between Render and Submit: GPU validation errors", name)
		}
		if worst, _ := picDiff(reviewG329Frame(s, reviewG329Opts{mode: mode}), none, 0); worst != 0 {
			t.Errorf("%s: the frame after a released emitter differs from the empty frame by %d/255", name, worst)
		}
	}
	// Capacities.
	for _, c := range []int{0, -5} {
		e, err := s.r3.NewEmitter(particles.EmitterParams{Capacity: c})
		if err != nil || e.Stats().Capacity != particles.EmitterDefaultCapacity || e.Params().Capacity != particles.EmitterDefaultCapacity {
			t.Fatalf("a capacity of %d: %v, %+v", c, err, e.Stats())
		}
		e.Release()
	}
	// The renderer goes first.
	dev, q := headlessDevice(t)
	r3, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	a, b := newEmitter(t, r3, fountain(1, 32)), newEmitter(t, r3, fountain(2, 32))
	a.Step(9)
	a.Flush()
	b.Step(2)
	r3.Release()
	for _, e := range []*Emitter3D{a, b} {
		e.Step(3)
		e.StepTime(time.Second)
		e.Flush()
		e.Restart()
		e.SetParams(fountain(3, 64))
		e.SetOrigin(particles.Vec3{X: 1})
		e.Hidden = true
		if st := e.Stats(); st.Tick != 0 || st.Pending != 0 || st.Spawned != 0 || st.GPU || e.Live() != 0 {
			t.Fatalf("an emitter whose renderer is released reports %+v, %d live", st, e.Live())
		}
		if _, err := e.ReadState(); err == nil {
			t.Fatal("an emitter whose renderer is released read its state back")
		}
		e.Release()
		e.Release()
	}
	if gpu.ErrorCount() != before {
		t.Fatal("GPU validation errors")
	}
}

// What the renderer rebuilds under an emitter: a new depth target for the
// soft pass and a new shadow map (which remakes the whole particle pass,
// its atlas and camera block with it) leave the emitter drawing the same
// picture, with no validation error.
func TestReviewG329RebuiltTargets(t *testing.T) {
	s := newEmitScene(t)
	before := gpu.ErrorCount()
	e := newEmitter(t, s.r3, dot(1, [3]float32{0, 1, 0}, [3]float32{0.1, 0.9, 0.1}, 1, false))
	add := newEmitter(t, s.r3, dot(1, [3]float32{1.5, 1, 0}, [3]float32{0.5, 0.1, 0.1}, 1, true))
	e.Step(1)
	add.Step(1)
	for mode, name := range reviewG329Modes {
		first := reviewG329Frame(s, reviewG329Opts{mode: mode})
		if g := rgbAt(first, emW/2, emH/2)[1]; g < 0.8 {
			t.Fatalf("%s: the dot is not drawn: green %.3f", name, g)
		}
		depth := s.dev.CreateTexture2D(emW, emH, gpu.FormatDepth32Float, gpu.TextureRenderAttachment|gpu.TextureBinding)
		dview := depth.CreateView()
		other := reviewG329Frame(s, reviewG329Opts{mode: mode, dview: dview})
		back := reviewG329Frame(s, reviewG329Opts{mode: mode})
		if worst, _ := picDiff(other, first, 0); worst != 0 {
			t.Errorf("%s: with another depth target the picture differs by %d/255", name, worst)
		}
		if worst, _ := picDiff(back, first, 0); worst != 0 {
			t.Errorf("%s: back on the first depth target the picture differs by %d/255", name, worst)
		}
		dview.Release()
		depth.Release()
		s.r3.SetShadowMapSize(1024)
		small := reviewG329Frame(s, reviewG329Opts{mode: mode})
		s.r3.SetShadowMapSize(2048)
		again := reviewG329Frame(s, reviewG329Opts{mode: mode})
		for _, pix := range [][]byte{small, again} {
			if g := rgbAt(pix, emW/2, emH/2); math.Abs(g[1]-rgbAt(first, emW/2, emH/2)[1]) > 2.0/255 {
				t.Errorf("%s: after a new shadow map the dot is %v, before %v", name, g, rgbAt(first, emW/2, emH/2))
			}
		}
		if gpu.ErrorCount() != before {
			t.Fatalf("%s: GPU validation errors", name)
		}
	}
}

// SetOrigin: an emitter whose frame stands far from the world's origin,
// at a place no float32 holds exactly, seen from the same place relative
// to it, is the picture of the same emitter at the world's origin (the
// wall out of sight both times, so the particles are over the clear
// colour).
func TestReviewG329Origin(t *testing.T) {
	s := newEmitScene(t)
	before := gpu.ErrorCount()
	origin := particles.Vec3{X: 1000.3, Y: -200.7, Z: -2000.1}
	shift := core.V3(float32(origin.X), float32(origin.Y), float32(origin.Z))
	p := fountain(51, 64)
	p.Rate, p.Size, p.Color = 40, [2]float32{0.15, 0.3}, [2][4]float32{{1, 0.6, 0.2, 1}, {0.2, 0.6, 1, 1}}
	p.BoundsLo, p.BoundsHi = [3]float32{-4, -2, -4}, [3]float32{4, 8, 4}
	e := newEmitter(t, s.r3, p)
	e.Step(30)
	e.Flush()
	wallOff := core.V3(0, 0, 500) // behind the eye, wherever it stands
	near := reviewG329Frame(s, reviewG329Opts{wallOff: wallOff})
	e.SetOrigin(origin)
	far := reviewG329Frame(s, reviewG329Opts{eye: emitEye.Add(shift), at: emitAt.Add(shift), wallOff: wallOff.Add(shift)})
	if e.Stats().Culled {
		t.Fatal("the emitter at its far origin, in view, is culled")
	}
	e.Hidden = true
	none := reviewG329Frame(s, reviewG329Opts{eye: emitEye.Add(shift), at: emitAt.Add(shift), wallOff: wallOff.Add(shift)})
	_, covered := picDiff(far, none, 8)
	if covered < 150 {
		t.Fatalf("the fountain at its far origin covers only %d pixels", covered)
	}
	worst, over := picDiff(far, near, 6)
	if over*50 > covered {
		t.Errorf("the emitter at %v covers %d pixels, and %d pixels differ from the same emitter at the origin by more than 6/255 (worst %d/255)", origin, covered, over, worst)
	}
	t.Logf("far origin: %d pixels covered, %d differ from the picture at the origin by more than 6/255 (worst %d/255)", covered, over, worst)
	// Looking the other way there, its bounds are out of view.
	e.Hidden = false
	reviewG329Frame(s, reviewG329Opts{eye: emitEye.Add(shift), at: emitAt.Add(shift).Add(core.V3(0, 0, 40)), wallOff: wallOff.Add(shift)})
	if !e.Stats().Culled {
		t.Error("the emitter at its far origin, behind the eye, is not culled")
	}
	if gpu.ErrorCount() != before {
		t.Fatal("GPU validation errors")
	}
}

// The CPU fallback (no compute pipelines) at the corners: its buffer is
// the oracle's byte for byte whether Flush or Render takes the steps, its
// counts are the oracle's (so the compute pass's), Restart empties it and
// draws nothing, and the replay is the same bytes.
func TestReviewG329Fallback(t *testing.T) {
	emitterNoCompute = true
	s := newEmitScene(t)
	probe := newEmitter(t, s.r3, fountain(1, 4))
	emitterNoCompute = false
	if probe.Stats().GPU {
		t.Fatal("without compute the emitter reports GPU")
	}
	probe.Release()
	before := gpu.ErrorCount()
	for i, c := range reviewG329Params() {
		e := newEmitter(t, s.r3, c.p)
		if e.Stats().GPU {
			t.Fatalf("%s: a later emitter of the same renderer runs on the GPU", c.name)
		}
		o := particles.NewEmitter(e.Params())
		run := func() {
			for j, n := range []int{1, 13, 8, 27, 4} {
				e.Step(n)
				if (i+j)%2 == 0 {
					e.Flush()
				} else {
					for k := 0; e.Stats().Pending > 0; k++ {
						if k > 8 {
							t.Fatalf("%s: %d steps still pending after %d frames", c.name, e.Stats().Pending, k)
						}
						reviewG329Frame(s, reviewG329Opts{mode: (i + j) % 3, noDraws: j == 3})
					}
				}
				for k := 0; k < n; k++ {
					o.Step()
				}
				if !bytes.Equal(stateBytes(readState(t, e)), stateBytes(o.Parts)) {
					t.Fatalf("%s, tick %d: the fallback's buffer is not the oracle's", c.name, o.Tick)
				}
				if st := e.Stats(); st.Tick != o.Tick || st.Pending != 0 || st.Spawned != o.Spawned || st.Replaced != o.Replaced || e.Live() != o.Live() {
					t.Fatalf("%s: the fallback's counts %+v, %d live; the oracle: tick %d, spawned %d, replaced %d, live %d", c.name, st, e.Live(), o.Tick, o.Spawned, o.Replaced, o.Live())
				}
			}
		}
		run()
		first := bytes.Clone(stateBytes(o.Parts))
		e.Restart()
		o.Restart()
		if st := e.Stats(); st.Tick != 0 || st.Spawned != 0 || st.Replaced != 0 || e.Live() != 0 || liveSlots(readState(t, e)) != 0 {
			t.Fatalf("%s: the fallback after Restart: %+v", c.name, st)
		}
		run()
		if !bytes.Equal(stateBytes(readState(t, e)), first) {
			t.Fatalf("%s: the fallback's replay differs from its first run", c.name)
		}
		e.Release()
	}
	// In the picture: restarted, it draws nothing; stepped again, the same.
	none := s.frame(emitSoft, false, emitEye, emitAt)
	p := fountain(45, 128)
	p.Size = [2]float32{0.08, 0.2}
	e := newEmitter(t, s.r3, p)
	e.Step(40)
	e.Flush()
	first := s.frame(emitSoft, false, emitEye, emitAt)
	if _, lit := picDiff(first, none, 8); lit < 100 {
		t.Fatalf("the fallback's fountain changes only %d pixels", lit)
	}
	e.Restart()
	if worst, _ := picDiff(s.frame(emitSoft, false, emitEye, emitAt), none, 0); worst != 0 {
		t.Errorf("the fallback after Restart still draws: worst %d/255", worst)
	}
	e.Step(40)
	e.Flush()
	if again := s.frame(emitSoft, false, emitEye, emitAt); !bytes.Equal(again, first) {
		t.Error("the fallback's replay is another picture")
	}
	if gpu.ErrorCount() != before {
		t.Fatal("GPU validation errors")
	}
}

// The warm frame's allocations: a renderer that has an emitter which
// draws nothing (not stepped, hidden, released) allocates what a renderer
// without one does, which is the 3D frame's budget; and what a frame that
// steps and draws an emitter allocates is within that budget too (the
// framework's rule for a hot path).
func TestReviewG329Allocs(t *testing.T) {
	s := newAllocScene(t)
	frame := func() {
		s.begin()
		s.draws()
		s.render(t)
	}
	bare := frameAllocs(frame)
	p := fountain(61, 1024)
	p.BoundsLo, p.BoundsHi = [3]float32{-4, 0, -4}, [3]float32{4, 8, 4}
	e, err := s.r.NewEmitter(p)
	if err != nil {
		t.Fatal(err)
	}
	idle := frameAllocs(frame)
	e.Step(30)
	e.Flush()
	drawn := frameAllocs(frame)
	stepped := frameAllocs(func() {
		e.Step(1)
		s.begin()
		s.draws()
		s.render(t)
	})
	timed := frameAllocs(func() {
		e.StepTime(16667 * time.Microsecond)
		_ = e.Stats()
		s.begin()
		s.draws()
		s.render(t)
	})
	e.Hidden = true
	hidden := frameAllocs(func() {
		e.Step(1)
		s.begin()
		s.draws()
		s.render(t)
	})
	// Three more that step: does the figure go with their number?
	var more []*Emitter3D
	for i := 0; i < 3; i++ {
		m, err := s.r.NewEmitter(fountain(uint32(70+i), 256))
		if err != nil {
			t.Fatal(err)
		}
		more = append(more, m)
	}
	four := frameAllocs(func() {
		e.Step(1)
		for _, m := range more {
			m.Step(1)
		}
		s.begin()
		s.draws()
		s.render(t)
	})
	for _, m := range more {
		m.Release()
	}
	t.Logf("four emitters stepped a tick each (one hidden): %.0f allocations a frame", four)
	e.Release()
	released := frameAllocs(frame)
	t.Logf("allocations a warm frame: no emitter %.0f; an emitter not stepped %.0f; drawn %.0f; stepped a tick and drawn %.0f; StepTime, Stats and drawn %.0f; hidden and stepped %.0f; released %.0f",
		bare, idle, drawn, stepped, timed, hidden, released)
	if bare > budget3D || idle != bare || released != bare {
		t.Errorf("a frame that draws no emitter allocates %.0f (not stepped) and %.0f (released); without an emitter %.0f, budget %d", idle, released, bare, budget3D)
	}
	for name, got := range map[string]float64{"drawn": drawn, "stepped and drawn": stepped, "StepTime and drawn": timed, "hidden and stepped": hidden} {
		if got > budget3D {
			t.Errorf("a warm frame with an emitter %s allocates %.0f, the 3D frame's budget is %d", name, got, budget3D)
		}
	}
}

// The path an application draws through: a View3D with Post on an HDR
// renderer (the particles soft, after the lit picture), with and without
// temporal anti-aliasing (which makes the renderer write motion vectors).
// A dot in front of the box shows, one behind it changes nothing, a
// hidden one changes nothing, and nothing is refused by the device.
func TestReviewG329View3DPost(t *testing.T) {
	dev, q := headlessDevice(t)
	before := gpu.ErrorCount()
	r2, err := New2D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Release()
	r3, err := New3D(dev, q, gpu.FormatRGBA16Float)
	if err != nil {
		t.Fatal(err)
	}
	defer r3.Release()
	fs := DefaultFrameSettings()
	fs.Tonemap = TonemapHDR
	r3.SetFrameSettings(fs)
	wallM := &Material{Color: RGBA{R: 0.3, G: 0.35, B: 0.4, A: 1}, Roughness: 1}
	boxM := &Material{Color: RGBA{R: 0.5, G: 0.2, B: 0.2, A: 1}, Roughness: 1}
	defer wallM.Release()
	defer boxM.Release()
	front, err := r3.NewEmitter(dot(1, [3]float32{0, 1, 2}, [3]float32{0.1, 0.9, 0.1}, 1, true))
	if err != nil {
		t.Fatal(err)
	}
	behind, err := r3.NewEmitter(dot(1, [3]float32{0, 1, -2}, [3]float32{0.1, 0.9, 0.1}, 1, false))
	if err != nil {
		t.Fatal(err)
	}
	const w, h = 160, 120
	render := func(taa, showFront, showBehind bool) []byte {
		post, err := NewPost(dev, q, gpu.FormatRGBA8Unorm)
		if err != nil {
			t.Fatal(err)
		}
		defer post.Release()
		s := &post.Settings
		s.AutoExposure, s.Bloom, s.Grain, s.Vignette, s.ChromaticAberration, s.AO, s.FXAA = 0, 0, 0, 0, 0, 0, false
		s.TAA = taa
		v := NewView3D(dev, r2, gpu.FormatRGBA8Unorm)
		defer v.release()
		v.Post = post
		v.Clear = gpu.Color{A: 1}
		v.Resize(w, h)
		proj := core.Mat4Perspective(0.9, float32(w)/float32(h), 0.1, 100)
		view := core.Mat4LookAt(emitEye, emitAt, core.V3(0, 1, 0))
		front.Hidden, behind.Hidden = !showFront, !showBehind
		for i := 0; i < 8; i++ {
			front.Step(1)
			behind.Step(1)
			post.Projection, post.View = proj, view
			r3.Begin(proj.Mul(view), core.V3(0.2, -1, -0.5), emitEye)
			r3.DrawMaterial(r3.CubeMesh(), core.Mat4Translate(core.V3(0, 1, -4)).Mul(core.Mat4Scale(core.V3(40, 40, 1))), wallM)
			r3.DrawMaterial(r3.CubeMesh(), core.Mat4Translate(core.V3(0, 1, 0)).Mul(core.Mat4Scale(core.V3(2, 2, 2))), boxM)
			enc := dev.CreateCommandEncoder()
			if err := v.Render(enc, r3); err != nil {
				t.Fatal(err)
			}
			q.Submit(enc.Finish())
		}
		// The view's own picture: a second Post.Render here would run
		// without the view's after-light hook, so without any particle.
		img, err := v.ReadImage(q)
		if err != nil {
			t.Fatal(err)
		}
		if pw, ph := v.PixelSize(); pw != w || ph != h {
			t.Fatalf("the view is %d by %d pixels", pw, ph)
		}
		return img.Pix
	}
	for _, taa := range []bool{false, true} {
		none := render(taa, false, false)
		back := render(taa, false, true)
		shown := render(taa, true, true)
		if worst, over := picDiff(back, none, 1); over != 0 {
			t.Errorf("TAA %v: a dot behind the box changed %d pixels (worst %d/255)", taa, over, worst)
		}
		g0, g1 := rgbAt(none, w/2, h/2), rgbAt(shown, w/2, h/2)
		if g1[1] < g0[1]+0.2 {
			t.Errorf("TAA %v: a green dot added in front of the box leaves green at %.3f, the box alone %.3f", taa, g1[1], g0[1])
		}
		if far0, far1 := rgbAt(none, 6, 6), rgbAt(shown, 6, 6); math.Abs(far0[1]-far1[1]) > 2.0/255 {
			t.Errorf("TAA %v: the picture's corner changed with the emitters: %v, then %v", taa, far0, far1)
		}
		if gpu.ErrorCount() != before {
			t.Fatalf("TAA %v: GPU validation errors", taa)
		}
	}
	if st := front.Stats(); st.Tick != 48 || st.Pending != 0 {
		t.Fatalf("48 frames of a tick each: %+v", st)
	}
}

// The cost's instrument: a frame in which emitters step has their compute
// passes timed under PassParticleSim, once a frame however many emitters
// stepped, beside the renderer's own labels and with nothing left as
// "other"; a frame in which none steps has no such pass.
func TestReviewG329PassLabel(t *testing.T) {
	s := newEmitScene(t)
	timer := NewPassTimer(s.dev)
	if timer == nil {
		t.Skip("the device has no timestamp queries")
	}
	defer timer.Release()
	a := gpuEmitter(t, s.r3, fountain(81, 64))
	b := gpuEmitter(t, s.r3, fountain(82, 64))
	got := map[int][]string{}
	take := func(f int, label string, ns int64) {
		got[f] = append(got[f], label)
		if ns < 0 || ns > int64(5*time.Second) {
			t.Errorf("frame %d: pass %q took %d ns", f, label, ns)
		}
	}
	for f := 0; f < 6; f++ {
		if f < 4 {
			a.Step(1)
			b.Step(3)
		}
		vp := core.Mat4Perspective(0.9, float32(emW)/float32(emH), 0.1, 100).Mul(core.Mat4LookAt(emitEye, emitAt, core.V3(0, 1, 0)))
		s.r3.Begin(vp, core.V3(0.2, -1, -0.5), emitEye)
		s.r3.DrawMaterial(s.r3.CubeMesh(), core.Mat4Translate(core.V3(0, 1, -4)).Mul(core.Mat4Scale(core.V3(40, 40, 1))), s.wallM)
		s.r3.setVelocity(nil, nil)
		s.r3.DeferRain, s.r3.KeepDepth = false, false
		enc := s.dev.CreateCommandEncoder()
		timer.Begin(enc, f)
		if err := s.r3.Render(enc, s.view, s.dview, gpu.Color{A: 1}); err != nil {
			t.Fatal(err)
		}
		timer.End(enc)
		s.q.Submit(enc.Finish())
		if !timer.Flush(10*time.Second, take) {
			t.Fatal("GPU times still on their way after the flush")
		}
	}
	for f := 0; f < 6; f++ {
		sims, mains, others := 0, 0, 0
		for _, l := range got[f] {
			switch l {
			case PassParticleSim:
				sims++
			case PassMain:
				mains++
			case PassOther:
				others++
			}
		}
		wantSim := 0
		if f < 4 {
			wantSim = 1
		}
		if sims != wantSim || mains != 1 || others != 0 {
			t.Errorf("frame %d (emitters stepping: %v): passes %v", f, f < 4, got[f])
		}
	}
	if st := a.Stats(); st.Tick != 4 || b.Stats().Tick != 12 {
		t.Fatalf("after four stepped frames: %+v and %+v", st, b.Stats())
	}
}
