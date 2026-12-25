//go:build !js

package render

import (
	"math"
	"testing"
	"time"

	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/particles"
)

// Reviewer's tests for roadmap G3-30, round 2, that need a GPU (the
// helpers they use are in files tagged !js, which review_g330_test.go is
// not, so they stand in a file of their own): the compute pass against
// the CPU rule at the limits the fix round gave the rule, and where an
// emitter's pipelines are built.

// TestReviewG330R2GPUAtTheLimits: the fix round changed the CPU rule so
// that a step writes a slot once and the spawn count stops at the
// largest uint64; the compute pass was left as it was. Slot by slot the
// two must still hold the same spawn (index, birth, life) with the same
// state, and the emitter's counts must be the rule's, where the count
// fills, where a step has more spawns than a u32 holds, at a burst of
// exactly the capacity, and where a burst and the rate overflow the
// slots in one step.
func TestReviewG330R2GPUAtTheLimits(t *testing.T) {
	_, _, r3 := emitterRenderer(t)
	before := gpu.ErrorCount()
	for _, c := range []struct {
		name      string
		rate      float32
		burst     int
		capacity  int
		life      [2]float32
		ticks     uint32
		countsOff bool // over 2^32-1 spawns a step: LiveAt and ReplacedInStep are logged, not held
	}{
		{"a burst of exactly the capacity, no rate", 0, 64, 64, [2]float32{0.4, 1.2}, 96, false},
		{"a burst of the capacity and 100 a tick: overflow and replacement in the first step", 6000, 64, 64, [2]float32{0.4, 1.2}, 48, false},
		{"the capacity a tick", 64 * 60, 0, 64, [2]float32{0.05, 0.2}, 48, false},
		{"three and a half times the capacity a tick, short lives", 64 * 60 * 3.5, 5, 64, [2]float32{1.0 / 60, 4.0 / 60}, 48, false},
		{"1e11 a second: under 2^32 a tick", 1e11, 0, 100, [2]float32{1.0 / 60, 4.0 / 60}, 40, false},
		{"1e12 a second: over 2^32 a tick", 1e12, 0, 100, [2]float32{1.0 / 60, 4.0 / 60}, 40, true},
		{"1e18 a second, through the step that fills the count (1107)", 1e18, 0, 64, [2]float32{0.4, 1.2}, 1120, true},
		{"1e21 a second: the count fills at the second step", 1e21, 3, 64, [2]float32{1.0 / 60, 4.0 / 60}, 24, true},
		{"the largest rate: the count fills at the first step", math.MaxFloat32, 0, 64, [2]float32{1.0 / 60, 4.0 / 60}, 24, true},
		{"the largest burst and 300 a second", 300, math.MaxInt64, 64, [2]float32{0.4, 1.2}, 24, true},
	} {
		p := fountain(17, c.capacity)
		p.Rate, p.Burst, p.Life = c.rate, c.burst, c.life
		if err := ValidateEmitter(p); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		e := gpuEmitter(t, r3, p)
		o := particles.NewEmitter(p)
		batches := []int{1, 8, 3, 8, 5, 2}
		compared, liveOff, replacedOff := 0, 0, 0
		for i := 0; o.Tick < c.ticks; i++ {
			n := batches[i%len(batches)]
			if c.ticks > 200 && o.Tick+64 < c.ticks-16 {
				n = 64 // the long run: read back only near its end
			}
			e.Step(n)
			e.Flush()
			for s := 0; s < n; s++ {
				o.Step()
			}
			got := readState(t, e)
			for slot := range got {
				g, w := got[slot], o.Parts[slot]
				if g.Birth != w.Birth || g.Life != w.Life || g.Index != w.Index {
					t.Fatalf("%s: tick %d, slot %d: the GPU holds spawn %d (born %d, life %d), the CPU rule spawn %d (born %d, life %d)",
						c.name, o.Tick, slot, g.Index, g.Birth, g.Life, w.Index, w.Birth, w.Life)
				}
				if w.Life == 0 {
					continue
				}
				compared++
				for a := 0; a < 3; a++ {
					if d := math.Max(math.Abs(float64(g.Pos[a]-w.Pos[a])), math.Abs(float64(g.Vel[a]-w.Vel[a]))); !(d <= 1e-3) {
						t.Fatalf("%s: tick %d, slot %d: GPU %v %v, the CPU rule %v %v", c.name, o.Tick, slot, g.Pos, g.Vel, w.Pos, w.Vel)
					}
				}
			}
			st := e.Stats()
			if st.Tick != o.Tick || st.Spawned != o.Spawned {
				t.Fatalf("%s: the emitter is at tick %d with %d spawned, the CPU rule at %d with %d", c.name, st.Tick, st.Spawned, o.Tick, o.Spawned)
			}
			if liveSlots(got) != o.Live() {
				t.Fatalf("%s: tick %d: %d live in the buffer, %d in the CPU rule", c.name, o.Tick, liveSlots(got), o.Live())
			}
			if e.Live() != o.Live() {
				liveOff++
			}
			if st.Replaced != o.Replaced {
				replacedOff++
			}
		}
		st := e.Stats()
		switch {
		case liveOff+replacedOff == 0:
		case c.countsOff:
			t.Logf("%s: Live() was not the slots' in %d read-backs, Stats().Replaced not the rule's in %d (at the end %d against %d)", c.name, liveOff, replacedOff, st.Replaced, o.Replaced)
		default:
			t.Errorf("%s: Live() was not the slots' in %d read-backs, Stats().Replaced not the rule's in %d (at the end %d against %d)", c.name, liveOff, replacedOff, st.Replaced, o.Replaced)
		}
		if compared == 0 {
			t.Errorf("%s: no live particle was compared", c.name)
		}
		t.Logf("%s: %d ticks, %d particle states compared; spawned %d, replaced %d, live %d", c.name, o.Tick, compared, st.Spawned, o.Replaced, o.Live())
		e.Release()
	}
	if gpu.ErrorCount() != before {
		t.Fatal("GPU validation errors")
	}
}

// rvEvents collects the pipeline events of a renderer's particle pass and
// emitters as "pass name warm|path".
func rvEvents(r3 *Renderer3D) func() []string {
	var events []string
	r3.OnPipeline = func(e PipelineEvent) {
		if e.Pass != "particles" && e.Pass != "emitter" {
			return // the scene's own material pipelines are not the subject
		}
		w := "path"
		if e.Warm {
			w = "warm"
		}
		events = append(events, e.Pass+" "+e.Name+" "+w)
	}
	return func() []string {
		out := events
		events = nil
		return out
	}
}

// TestReviewG330R2WhereThePipelinesAreBuilt: "an emitter's draw is built
// when the emitter is made". In every order a program can come to its
// first emitter frame, that frame builds no pipeline: the emitter made
// before the renderer's first frame; made mid-run, after frames with
// nothing in them and frames that drew SetParticles' sprites with no
// warming; drawn first by the soft pass, or first in a frame with motion
// vectors; changed to the other blend mid-run. And what the making costs, which is where the
// first frame's time went: logged.
func TestReviewG330R2WhereThePipelinesAreBuilt(t *testing.T) {
	before := gpu.ErrorCount()
	lit := func(pix []byte) int {
		n := 0
		for i := 0; i < len(pix); i += 4 {
			if pix[i] > 200 {
				n++
			}
		}
		return n
	}
	glow := func(added bool) particles.EmitterParams {
		p := fountain(4, 256)
		p.Additive = added
		return p
	}
	onPath := func(name string, events []string) {
		t.Helper()
		for _, e := range events {
			if len(e) > 4 && e[len(e)-4:] == "path" {
				t.Errorf("%s: built in a frame: %v", name, events)
				return
			}
		}
	}

	// Made before the first frame; first drawn by the soft pass.
	s := newEmitScene(t)
	ev := rvEvents(s.r3)
	start := time.Now()
	e := newEmitter(t, s.r3, glow(true))
	first := time.Since(start)
	made := ev()
	start = time.Now()
	e2 := newEmitter(t, s.r3, glow(true))
	second := time.Since(start)
	start = time.Now()
	e3 := newEmitter(t, s.r3, glow(false))
	other := time.Since(start)
	t.Logf("NewEmitter on a new renderer: %v (%v); a second of the same blend: %v; the first of the other blend: %v (%v)", first, made, second, other, ev())
	e2.Release()
	e3.Release()
	e.Step(30)
	start = time.Now()
	pic := s.frame(emitSoft, false, emitEye, emitAt)
	t.Logf("the first frame that draws it (soft, with the read-back): %v", time.Since(start))
	if lit(pic) == 0 {
		t.Error("made before the first frame: the emitter is not in the soft picture")
	}
	onPath("made before the first frame, drawn soft", ev())
	if lit(s.frame(emitVelocity, false, emitEye, emitAt)) == 0 {
		t.Error("the emitter is not in the picture of a frame with motion vectors")
	}
	s.frame(emitHard, false, emitEye, emitAt)
	onPath("then with motion vectors and hard", ev())
	// The other blend mid-run, and back.
	p := glow(false)
	start = time.Now()
	e.SetParams(p)
	t.Logf("SetParams to the other blend (built already, by the third emitter): %v (%v)", time.Since(start), ev())
	e.Step(30)
	s.frame(emitHard, false, emitEye, emitAt)
	s.frame(emitSoft, false, emitEye, emitAt)
	e.SetParams(glow(true))
	e.Step(30)
	if lit(s.frame(emitHard, false, emitEye, emitAt)) == 0 {
		t.Error("back to the first blend: the emitter is not in the picture")
	}
	onPath("the other blend and back", ev())

	// Made mid-run, on another renderer: after frames with nothing in
	// them (which build nothing) and frames that drew SetParticles'
	// sprites with no warming (the particle pass is then the frame's, and
	// counted so). The emitter's two pipelines are still the making's,
	// and its first frame, with motion vectors, builds nothing.
	s = newEmitScene(t)
	ev = rvEvents(s.r3)
	s.frame(emitHard, false, emitEye, emitAt)
	s.frame(emitSoft, false, emitEye, emitAt)
	s.frame(emitVelocity, false, emitEye, emitAt)
	if got := ev(); len(got) != 0 {
		t.Errorf("frames with no particles built %v", got)
	}
	s.sprites = []particles.Sprite{{Pos: particles.Vec3{Y: 1}, Radius: 0.3, Alpha: 1, Seed: 0.3}}
	s.frame(emitHard, false, emitEye, emitAt)
	if got := ev(); len(got) != 2 || got[0] != "particles hard path" {
		t.Errorf("sprites with no warming built %v", got)
	}
	s.sprites = nil
	e = newEmitter(t, s.r3, glow(true))
	if got := ev(); len(got) != 2 || got[0] != "emitter added hard warm" || got[1] != "emitter added soft warm" {
		t.Errorf("an emitter made mid-run, after sprites, built %v", got)
	}
	e.Step(30)
	if lit(s.frame(emitVelocity, false, emitEye, emitAt)) == 0 {
		t.Error("made mid-run: the emitter is not in the picture")
	}
	s.frame(emitSoft, false, emitEye, emitAt)
	s.frame(emitHard, false, emitEye, emitAt)
	onPath("made mid-run", ev())
	if gpu.ErrorCount() != before {
		t.Fatal("GPU validation errors")
	}
}

// TestReviewG330R2MadeAndNeverDrawn: an emitter that is made and
// released without a frame ever drawing it leaves nothing of its own on
// the device (the particle pass it had built is the renderer's, built
// once, and goes with the renderer): the device's bytes after the first
// such emitter are its bytes after twenty more, of both blends, and
// after the renderer's Release what a renderer that never had an emitter
// leaves.
func TestReviewG330R2MadeAndNeverDrawn(t *testing.T) {
	dev, q := headlessDevice(t)
	before := gpu.ErrorCount()
	base := dev.AllocatedBytes()
	run := func(emitters int) (pass, after, gone int64) {
		r3, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
		if err != nil {
			t.Fatal(err)
		}
		fresh := dev.AllocatedBytes()
		for i := 0; i < emitters; i++ {
			p := fountain(uint32(i), 4096)
			p.Additive = i%2 == 1
			e := newEmitter(t, r3, p)
			if i%3 == 0 {
				p.Additive = !p.Additive
				e.SetParams(p)
				e.Step(8)
				e.Flush()
			}
			e.Release()
			if i == 0 {
				pass = dev.AllocatedBytes() - fresh
			}
		}
		after = dev.AllocatedBytes() - fresh
		r3.Release()
		return pass, after, dev.AllocatedBytes() - base
	}
	_, _, gone0 := run(0)
	pass, after, gone := run(21)
	t.Logf("the particle pass an emitter's making builds holds %d bytes of the device; after 21 emitters made and released, %d; after the renderer's Release %d (a renderer with no emitter: %d)", pass, after, gone, gone0)
	if after != pass {
		t.Errorf("21 emitters made and released hold %d bytes, the first alone %d", after, pass)
	}
	if gone != gone0 {
		t.Errorf("after the renderer's Release %d bytes are held, %d by a renderer that had no emitter", gone, gone0)
	}
	if gpu.ErrorCount() != before {
		t.Fatal("GPU validation errors")
	}
}

// TestReviewG330R2StepTimeAtTheTicksEnds: StepTime turns a tick into
// whole nanoseconds, and a file may give any finite tick. A tick longer
// than a time.Duration holds (the largest float32 of seconds, or 1e10 s)
// has not passed after ten seconds of frames: nothing is pending and
// nothing dropped. (With the conversion left to the platform such a tick
// became one nanosecond here, and a frame asked for sixteen million
// steps.) The shortest tick is a nanosecond: a frame's 16 ms is then 16
// million steps asked for, of which a Render keeps EmitterMaxPending and
// counts the rest as dropped.
func TestReviewG330R2StepTimeAtTheTicksEnds(t *testing.T) {
	s := newEmitScene(t)
	before := gpu.ErrorCount()
	for _, tick := range []float32{math.MaxFloat32, 1e10, 9.3e9} {
		p := fountain(3, 64)
		p.Tick = tick
		if err := ValidateEmitter(p); err != nil {
			t.Fatal(err)
		}
		e := newEmitter(t, s.r3, p)
		for i := 0; i < 600; i++ {
			e.StepTime(time.Second / 60)
		}
		if st := e.Stats(); st.Pending != 0 || st.Tick != 0 || st.Dropped != 0 {
			t.Errorf("a tick of %g s, after ten seconds of frames: %d steps pending, tick %d, %d dropped", tick, st.Pending, st.Tick, st.Dropped)
		}
		e.Release()
	}
	p := fountain(3, 64)
	p.Tick = math.SmallestNonzeroFloat32
	e := newEmitter(t, s.r3, p)
	e.StepTime(16 * time.Millisecond)
	asked := e.Stats().Pending
	s.frame(emitHard, false, emitEye, emitAt)
	st := e.Stats()
	t.Logf("the shortest tick: a frame of 16 ms asks for %d steps; after a Render: tick %d, %d pending, %d dropped", asked, st.Tick, st.Pending, st.Dropped)
	if asked != 16e6 || st.Tick != particles.EmitterMaxTicks || st.Pending != EmitterMaxPending || uint64(st.Tick)+uint64(st.Pending)+st.Dropped != 16e6 {
		t.Errorf("the shortest tick: asked %d, then %+v", asked, st)
	}
	e.Release()
	if gpu.ErrorCount() != before {
		t.Fatal("GPU validation errors")
	}
}
