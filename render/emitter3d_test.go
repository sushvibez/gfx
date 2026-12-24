//go:build !js

package render

import (
	"bytes"
	"math"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/particles"
	"github.com/sushvibez/gfx/render/wgsl"
)

// The GPU emitter's acceptance (roadmap G3-29): its buffer against the CPU
// oracle, determinism, overflow and restart with their counts, blending
// and depth by pixel probes, the CPU fallback, and nothing left behind.

// fountain is a small busy emitter: 300 a second for 0.4 to 1.2 s.
func fountain(seed uint32, capacity int) particles.EmitterParams {
	return particles.EmitterParams{
		Seed: seed, Capacity: capacity, Rate: 300, Burst: 7,
		Pos: [3]float32{0, 1, 0}, Extent: [3]float32{0.2, 0, 0.2}, Dir: [3]float32{0.2, 1, 0}, Cone: 0.5,
		Speed: [2]float32{2, 5}, Life: [2]float32{0.4, 1.2},
		Gravity: [3]float32{0, -9.8, 0}, Wind: [3]float32{1, 0, 0.5}, Drag: 0.5,
		Kind: particles.Glow, Size: [2]float32{0.05, 0.1}, Emit: [2]float32{1, 1},
		Color: [2][4]float32{{1, 0.6, 0.2, 1}, {1, 0.1, 0, 0}},
	}
}

func emitterRenderer(t *testing.T) (*gpu.Device, *gpu.Queue, *Renderer3D) {
	t.Helper()
	dev, q := headlessDevice(t)
	r3, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r3.Release)
	return dev, q, r3
}

func newEmitter(t *testing.T, r3 *Renderer3D, p particles.EmitterParams) *Emitter3D {
	t.Helper()
	e, err := r3.NewEmitter(p)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// gpuEmitter is newEmitter for a test of the compute pass itself.
func gpuEmitter(t *testing.T, r3 *Renderer3D, p particles.EmitterParams) *Emitter3D {
	t.Helper()
	e := newEmitter(t, r3, p)
	if !e.Stats().GPU {
		t.Skip("the device has no compute pipelines: the emitter runs on the CPU, which proves nothing about the compute pass")
	}
	return e
}

func readState(t *testing.T, e *Emitter3D) []particles.EmitterParticle {
	t.Helper()
	s, err := e.ReadState()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func stateBytes(s []particles.EmitterParticle) []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(&s[0])), len(s)*int(unsafe.Sizeof(s[0])))
}

func liveSlots(s []particles.EmitterParticle) int {
	n := 0
	for i := range s {
		if s[i].Life != 0 {
			n++
		}
	}
	return n
}

// The compute pass against the CPU oracle, slot by slot, over 320 ticks
// taken in uneven batches: which particle is in which slot, when it was
// born and how long it lives are equal exactly (integers), where it is
// and how fast within a float tolerance. With the ground on, a particle
// can land a tick apart on the two (the last bit of its height decides),
// so there a few may differ and the rest must agree.
func TestEmitter3DOracle(t *testing.T) {
	_, _, r3 := emitterRenderer(t)
	before := gpu.ErrorCount()
	batches := []int{1, 3, 8, 5, 2, 7, 8, 8, 1, 4}
	for _, ground := range []bool{false, true} {
		p := fountain(11, 256)
		p.HasGround, p.Ground, p.Bounce = ground, 0.2, 0.4
		e := gpuEmitter(t, r3, p)
		o := particles.NewEmitter(p)
		var worst float64
		off, compared, landed := 0, 0, 0
		for i := 0; o.Tick < 320; i++ {
			n := batches[i%len(batches)]
			e.Step(n)
			e.Flush()
			for s := 0; s < n; s++ {
				o.Step()
			}
			got := readState(t, e)
			for slot := range got {
				g, w := got[slot], o.Parts[slot]
				if g.Birth != w.Birth || g.Life != w.Life || g.Index != w.Index {
					t.Fatalf("ground %v, tick %d, slot %d: the GPU holds spawn %d (born %d, life %d), the oracle spawn %d (born %d, life %d)",
						ground, o.Tick, slot, g.Index, g.Birth, g.Life, w.Index, w.Birth, w.Life)
				}
				if w.Life == 0 {
					continue
				}
				compared++
				if ground && w.Pos[1] == p.Ground {
					landed++
				}
				var d float64
				for a := 0; a < 3; a++ {
					d = max(d, math.Abs(float64(g.Pos[a]-w.Pos[a])), math.Abs(float64(g.Vel[a]-w.Vel[a])))
				}
				if d > 1e-3 {
					if !ground {
						t.Fatalf("tick %d, slot %d: GPU %v %v, oracle %v %v", o.Tick, slot, g.Pos, g.Vel, w.Pos, w.Vel)
					}
					off++
					continue
				}
				worst = max(worst, d)
				if ground && g.Pos[1] < p.Ground {
					t.Fatalf("tick %d, slot %d: under the ground at %v", o.Tick, slot, g.Pos)
				}
			}
		}
		if ground && landed == 0 {
			t.Fatal("no particle reached the ground: it was not exercised")
		}
		st := e.Stats()
		if st.Tick != o.Tick || st.Spawned != o.Spawned || st.Replaced != o.Replaced || e.Live() != o.Live() {
			t.Fatalf("ground %v: stats %+v live %d; the oracle: tick %d, spawned %d, replaced %d, live %d", ground, st, e.Live(), o.Tick, o.Spawned, o.Replaced, o.Live())
		}
		if off*100 > compared {
			t.Fatalf("ground %v: %d of %d particle states differ from the oracle", ground, off, compared)
		}
		t.Logf("ground %v: %d ticks, %d particle states compared, worst difference %.2g (m, m/s), %d landed a tick apart, %d states on the ground; spawned %d, replaced %d, live %d",
			ground, o.Tick, compared, worst, off, landed, st.Spawned, st.Replaced, e.Live())
		e.Release()
	}
	if gpu.ErrorCount() != before {
		t.Fatal("GPU validation errors")
	}
}

// One seed gives the same buffer, byte for byte, however the ticks are
// grouped into frames; another seed gives another.
func TestEmitter3DDeterminism(t *testing.T) {
	_, _, r3 := emitterRenderer(t)
	run := func(seed uint32, batch int) []byte {
		e := gpuEmitter(t, r3, fountain(seed, 512))
		defer e.Release()
		for done := 0; done < 240; done += batch {
			e.Step(batch)
			e.Flush()
		}
		return bytes.Clone(stateBytes(readState(t, e)))
	}
	a, b, c, d := run(21, 8), run(21, 8), run(21, 1), run(22, 8)
	if !bytes.Equal(a, b) {
		t.Fatal("two runs with one seed differ")
	}
	if !bytes.Equal(a, c) {
		t.Fatal("240 ticks one at a time and eight at a time differ")
	}
	if bytes.Equal(a, d) {
		t.Fatal("a different seed gives the same buffer")
	}
}

// Overflow: at a tiny capacity the oldest particle is replaced, never
// more live than there are slots, and the count the emitter reports
// without reading its buffer is the oracle's; so too when one tick asks
// for more spawns than there are slots.
func TestEmitter3DOverflow(t *testing.T) {
	_, _, r3 := emitterRenderer(t)
	for _, c := range []struct {
		capacity int
		rate     float32
	}{{16, 300}, {8, 6000}, {100, 300}} {
		p := fountain(9, c.capacity)
		p.Rate = c.rate
		e := gpuEmitter(t, r3, p)
		o := particles.NewEmitter(p)
		for o.Tick < 120 {
			e.Step(5)
			e.Flush()
			for s := 0; s < 5; s++ {
				o.Step()
			}
			got := readState(t, e)
			st := e.Stats()
			if st.Replaced != o.Replaced || st.Spawned != o.Spawned {
				t.Fatalf("capacity %d, tick %d: %d spawned and %d replaced by the emitter's count, %d and %d in the oracle", c.capacity, o.Tick, st.Spawned, st.Replaced, o.Spawned, o.Replaced)
			}
			if n := liveSlots(got); n != o.Live() || n != e.Live() || n > c.capacity {
				t.Fatalf("capacity %d, tick %d: %d live in the buffer, %d in the oracle, %d by the emitter's count", c.capacity, o.Tick, n, o.Live(), e.Live())
			}
			for slot, g := range got {
				if g.Index != o.Parts[slot].Index || g.Birth != o.Parts[slot].Birth || g.Life != o.Parts[slot].Life {
					t.Fatalf("capacity %d, tick %d, slot %d: spawn %d, the oracle has %d", c.capacity, o.Tick, slot, g.Index, o.Parts[slot].Index)
				}
				// The oldest went: what is left is among the last capacity spawns.
				if g.Life != 0 && uint64(g.Index)+uint64(c.capacity) < st.Spawned {
					t.Fatalf("capacity %d: spawn %d is still in slot %d after %d spawns", c.capacity, g.Index, slot, st.Spawned)
				}
			}
		}
		st := e.Stats()
		if st.Replaced == 0 {
			t.Fatalf("capacity %d at %g a second: nothing was replaced", c.capacity, c.rate)
		}
		t.Logf("capacity %d at %g a second, %d ticks: %d spawned, %d replaced, %d live", c.capacity, c.rate, st.Tick, st.Spawned, st.Replaced, e.Live())
		e.Release()
	}
}

// Restart: the counts return to zero, every slot is empty, nothing of the
// earlier run survives the first step, and the same ticks give the same
// buffer again.
func TestEmitter3DRestart(t *testing.T) {
	_, _, r3 := emitterRenderer(t)
	e := gpuEmitter(t, r3, fountain(5, 64))
	run := func(n int) {
		e.Step(n)
		e.Flush()
	}
	run(90)
	first := bytes.Clone(stateBytes(readState(t, e)))
	stats, live := e.Stats(), e.Live()
	if stats.Replaced == 0 || live == 0 {
		t.Fatalf("the run to restart from: %+v, %d live", stats, live)
	}
	e.Step(3) // asked for and not yet taken: a restart forgets it
	e.Restart()
	if st := e.Stats(); st.Tick != 0 || st.Pending != 0 || st.Spawned != 0 || st.Replaced != 0 || e.Live() != 0 {
		t.Fatalf("after Restart: %+v, %d live", st, e.Live())
	}
	if n := liveSlots(readState(t, e)); n != 0 {
		t.Fatalf("%d live slots after Restart", n)
	}
	run(1)
	for slot, g := range readState(t, e) {
		if g.Life != 0 && g.Birth != 1 {
			t.Fatalf("slot %d still holds spawn %d of the earlier run (born at %d)", slot, g.Index, g.Birth)
		}
	}
	run(89)
	if !bytes.Equal(stateBytes(readState(t, e)), first) {
		t.Fatal("the replay after Restart differs from the first run")
	}
	if st := e.Stats(); st != stats || e.Live() != live {
		t.Fatalf("the replay's counts %+v (%d live), the first run's %+v (%d live)", st, e.Live(), stats, live)
	}
}

// StepTime turns frame time into ticks: equal totals give equal ticks
// however they are cut into frames, and a stall is not caught up.
// SetParams keeps the capacity, restarts when births or lives change and
// otherwise applies from the next step.
func TestEmitter3DStepTimeAndParams(t *testing.T) {
	_, _, r3 := emitterRenderer(t)
	var ticks []int
	for _, cut := range []struct {
		dt time.Duration
		n  int
	}{{5 * time.Millisecond, 240}, {12 * time.Millisecond, 100}, {25 * time.Millisecond, 48}} {
		e := newEmitter(t, r3, fountain(2, 64))
		for i := 0; i < cut.n; i++ {
			e.StepTime(cut.dt)
		}
		ticks = append(ticks, e.Stats().Pending)
		e.Release()
	}
	if ticks[0] != 71 || ticks[1] != ticks[0] || ticks[2] != ticks[0] {
		t.Fatalf("1.2 s in three cuts gave %v ticks, want 71 each", ticks)
	}
	e := newEmitter(t, r3, fountain(2, 64))
	e.StepTime(10 * time.Second)
	if n := e.Stats().Pending; n != 14 {
		t.Fatalf("a 10 s stall asked for %d ticks, want a quarter of a second's 14", n)
	}
	e.Flush()
	// A new place: the run goes on, and the next spawns are born there.
	p := e.Params()
	p.Pos, p.Extent, p.Capacity = [3]float32{50, 1, 0}, [3]float32{}, 1<<18
	e.SetParams(p)
	if st := e.Stats(); st.Tick != 14 || st.Capacity != 64 {
		t.Fatalf("after moving the emitter: %+v", st)
	}
	e.Step(1)
	e.Flush()
	moved := 0
	for _, q := range readState(t, e) {
		if q.Life != 0 && q.Birth == 15 {
			if q.Pos != p.Pos {
				t.Fatalf("spawn %d born at %v after the emitter moved to %v", q.Index, q.Pos, p.Pos)
			}
			moved++
		}
	}
	if moved == 0 {
		t.Fatal("no spawn in the step after the move")
	}
	// A new rate: births are a function of it, so the run starts again.
	p.Rate = 500
	e.SetParams(p)
	if st := e.Stats(); st.Tick != 0 || st.Spawned != 0 || e.Live() != 0 {
		t.Fatalf("after a new rate: %+v", st)
	}
	if _, err := r3.NewEmitter(particles.EmitterParams{Capacity: EmitterMaxCapacity + 1}); err == nil {
		t.Fatal("an emitter over the largest capacity was made")
	}
}

// The backlog is bounded: a Render takes eight of the steps asked for,
// keeps up to EmitterMaxPending and drops the rest, counted; a Flush
// after the frame's Submit takes what was kept; and after all of it the
// buffer is still the oracle's at the tick the emitter reports.
func TestEmitter3DBacklog(t *testing.T) {
	s := newEmitScene(t)
	e := gpuEmitter(t, s.r3, fountain(17, 128))
	e.Step(200)
	s.frame(emitHard, false, emitEye, emitAt)
	if st := e.Stats(); st.Tick != 8 || st.Pending != EmitterMaxPending || st.Dropped != 200-8-EmitterMaxPending {
		t.Fatalf("200 steps and a frame: %+v", st)
	}
	e.Flush() // the frame is submitted
	st := e.Stats()
	if st.Tick != 8+EmitterMaxPending || st.Pending != 0 || st.Dropped != 128 {
		t.Fatalf("a Flush after the frame: %+v", st)
	}
	o := particles.NewEmitter(e.Params())
	for o.Tick < st.Tick {
		o.Step()
	}
	for slot, g := range readState(t, e) {
		if w := o.Parts[slot]; g.Index != w.Index || g.Birth != w.Birth || g.Life != w.Life {
			t.Fatalf("slot %d: spawn %d born %d, the oracle's %d born %d", slot, g.Index, g.Birth, w.Index, w.Birth)
		}
	}
	if st.Spawned != o.Spawned || st.Replaced != o.Replaced || e.Live() != o.Live() {
		t.Fatalf("counts %+v (%d live), the oracle spawned %d, replaced %d, %d live", st, e.Live(), o.Spawned, o.Replaced, o.Live())
	}
	e.Restart()
	if st := e.Stats(); st.Dropped != 0 {
		t.Fatalf("after Restart: %+v", st)
	}
}

// The emitter's WGSL (render/particles) compiles for a renderer other
// than Renderer3D: the compute pass on its own, the draw once the
// renderer supplies Shade's hooks.
func TestEmitterWGSLCompiles(t *testing.T) {
	device, _ := headlessDevice(t)
	before := gpu.ErrorCount()
	sim, err := device.CreateShaderModuleWGSL("emitter-sim", particles.EmitterState+particles.EmitterSim)
	if err != nil || gpu.ErrorCount() != before {
		t.Fatalf("the emitter's compute WGSL does not compile: %v", err)
	}
	defer sim.Release()
	if pl, err := device.CreateComputePipeline(sim, "emit_step"); err != nil || gpu.ErrorCount() != before {
		t.Skipf("no compute pipeline on this device (%v): emitters run on the CPU here", err)
	} else {
		pl.Release()
	}
	src := wgsl.Join(wgsl.Hash, wgsl.Depth, particles.Shade, particles.EmitterState, particles.EmitterDraw) + `
fn pt_eye() -> PtEye { return PtEye(vec3f(1.0, 0.0, 0.0), vec3f(0.0, 1.0, 0.0), vec3f(0.0, 1.0, 0.0), 0.001); }
fn pt_clip(rel : vec3f) -> vec4f { return vec4f(rel.xy, 0.5, max(-rel.z, 0.1)); }
fn pt_light(rel : vec3f, radius : f32) -> PtLight {
    return PtLight(vec3f(1.0), vec3f(0.3), vec3f(0.1), vec3f(0.0), vec3f(0.0, 1.0, 0.0), vec3f(1.0), vec3f(0.0));
}
fn pt_view_dist(d : f32) -> f32 { return depth_dist(d, 0.0, 0.1, 0.1); }
fn pt_display(c : vec3f) -> vec3f { return c; }
`
	m, err := device.CreateShaderModuleWGSL("emitter-draw", src)
	if err != nil || gpu.ErrorCount() != before {
		t.Fatalf("the emitter's draw WGSL does not compile: %v", err)
	}
	defer m.Release()
	for _, fs := range []string{"fs_particle", "fs_particle_soft"} {
		pl, err := device.CreateRenderPipeline(&gpu.RenderPipelineDesc{
			Shader: m, VertexEntry: "vs_emitter", FragmentEntry: fs, Format: gpu.FormatRGBA16Float,
		})
		if err != nil || gpu.ErrorCount() != before {
			t.Fatalf("%s: %v", fs, err)
		}
		pl.Release()
	}
}

const emW, emH = 160, 120

// emitScene is a wall 9.5 m in front of the eye and, when asked, a 2 m
// box 5 m in front of it, drawn with no tone curve so a probe reads the
// blend's own arithmetic.
type emitScene struct {
	t           *testing.T
	dev         *gpu.Device
	q           *gpu.Queue
	r3          *Renderer3D
	target      *gpu.Texture
	view        *gpu.TextureView
	depth       *gpu.Texture
	dview       *gpu.TextureView
	motion      *gpu.Texture
	mview       *gpu.TextureView
	wallM, boxM *Material
	sprites     []particles.Sprite // drawn through SetParticles
}

// The three ways a frame draws its particles.
const (
	emitHard     = iota // in the main pass, against its depth
	emitSoft            // after it, each fragment reading the stored depth
	emitVelocity        // in the pass after the motion vectors' (velPasses)
)

var emitEye, emitAt = core.V3(0, 1, 6), core.V3(0, 1, 0)

func newEmitScene(t *testing.T) *emitScene {
	t.Helper()
	s := &emitScene{t: t}
	s.dev, s.q, s.r3 = emitterRenderer(t)
	fs := DefaultFrameSettings()
	fs.Tonemap = 0
	fs.Ambient = RGBA{R: 0.5, G: 0.5, B: 0.5, A: 1}
	s.r3.SetFrameSettings(fs)
	s.r3.SetRenderSize(emW, emH)
	s.target = s.dev.CreateRenderTexture(emW, emH, gpu.FormatRGBA8Unorm)
	s.view = s.target.CreateView()
	s.depth = s.dev.CreateTexture2D(emW, emH, gpu.FormatDepth32Float, gpu.TextureRenderAttachment|gpu.TextureBinding)
	s.dview = s.depth.CreateView()
	s.motion = s.dev.CreateTexture2D(emW, emH, velFormat, gpu.TextureRenderAttachment|gpu.TextureBinding)
	s.mview = s.motion.CreateView()
	s.wallM = &Material{Color: RGBA{R: 0.3, G: 0.35, B: 0.4, A: 1}, Roughness: 1}
	s.boxM = &Material{Color: RGBA{R: 0.5, G: 0.2, B: 0.2, A: 1}, Roughness: 1}
	t.Cleanup(func() {
		s.wallM.Release()
		s.boxM.Release()
		s.mview.Release()
		s.motion.Release()
		s.dview.Release()
		s.depth.Release()
		s.view.Release()
		s.target.Release()
	})
	return s
}

// frame draws the wall (and the box) from eye toward at with whatever
// emitters the renderer has, and returns the picture.
func (s *emitScene) frame(mode int, box bool, eye, at core.Vec3) []byte {
	s.t.Helper()
	r3 := s.r3
	vp := core.Mat4Perspective(0.9, float32(emW)/float32(emH), 0.1, 100).Mul(core.Mat4LookAt(eye, at, core.V3(0, 1, 0)))
	r3.SetParticles(s.sprites)
	r3.Begin(vp, core.V3(0.2, -1, -0.5), eye)
	r3.DrawMaterial(r3.CubeMesh(), core.Mat4Translate(core.V3(0, 1, -4)).Mul(core.Mat4Scale(core.V3(40, 40, 1))), s.wallM)
	if box {
		r3.DrawMaterial(r3.CubeMesh(), core.Mat4Translate(core.V3(0, 1, 0)).Mul(core.Mat4Scale(core.V3(2, 2, 2))), s.boxM)
	}
	if mode == emitVelocity {
		r3.setVelocity(s.mview, nil)
	} else {
		r3.setVelocity(nil, nil)
	}
	r3.DeferRain, r3.KeepDepth = mode == emitSoft, mode == emitSoft
	enc := s.dev.CreateCommandEncoder()
	if err := r3.Render(enc, s.view, s.dview, gpu.Color{A: 1}); err != nil {
		s.t.Fatal(err)
	}
	if mode == emitSoft {
		r3.RenderRain(enc, s.view, s.dview)
	}
	s.q.Submit(enc.Finish())
	pix, err := s.dev.ReadTexture(s.q, s.target, emW, emH)
	if err != nil {
		s.t.Fatal(err)
	}
	return pix
}

// rgbAt is a pixel's colour, 0..1.
func rgbAt(pix []byte, x, y int) [3]float64 {
	i := (y*emW + x) * 4
	return [3]float64{float64(pix[i]) / 255, float64(pix[i+1]) / 255, float64(pix[i+2]) / 255}
}

// picDiff is the largest difference of any channel between two pictures
// (0..255) and how many pixels differ by more than tol.
func picDiff(a, b []byte, tol int) (worst, over int) {
	for i := 0; i+3 < len(a); i += 4 {
		d := 0
		for c := 0; c < 3; c++ {
			d = max(d, int(a[i+c])-int(b[i+c]), int(b[i+c])-int(a[i+c]))
		}
		worst = max(worst, d)
		if d > tol {
			over++
		}
	}
	return worst, over
}

// dot is an emitter of n glowing dots that stay where they are born, at
// pos: radius 0.5 m, colour c, opacity a, full over their inner half.
func dot(n int, pos [3]float32, c [3]float32, a float32, added bool) particles.EmitterParams {
	col := [4]float32{c[0], c[1], c[2], a}
	return particles.EmitterParams{
		Seed: 1, Capacity: 4, Burst: n, Pos: pos, Life: [2]float32{10, 10},
		Kind: particles.Glow, Size: [2]float32{0.5, 0.5}, Emit: [2]float32{1, 1}, Color: [2][4]float32{col, col},
		Additive: added,
	}
}

// Blending, by a probe at the middle of a glowing dot over the wall: one
// blended dot of opacity a and colour c leaves wall·(1−a) + c·a, one
// added dot wall + c·a; two in one place compose (blended) or sum
// (added). Hard in the main pass, soft after it, and in the pass after
// the motion vectors'.
func TestEmitter3DBlend(t *testing.T) {
	s := newEmitScene(t)
	before := gpu.ErrorCount()
	c := [3]float32{0.2, 0.5, 0.1}
	const a = 0.5
	for mode, name := range []string{"hard", "soft", "after motion vectors"} {
		wall := rgbAt(s.frame(mode, false, emitEye, emitAt), emW/2, emH/2)
		for _, k := range []struct {
			n     int
			added bool
			want  func(w, c float64) float64
		}{
			{1, false, func(w, c float64) float64 { return w*(1-a) + c*a }},
			{1, true, func(w, c float64) float64 { return w + c*a }},
			{2, false, func(w, c float64) float64 { return (w*(1-a)+c*a)*(1-a) + c*a }},
			{2, true, func(w, c float64) float64 { return w + 2*c*a }},
		} {
			e := newEmitter(t, s.r3, dot(k.n, [3]float32{0, 1, 0}, c, a, k.added))
			e.Step(1)
			got := rgbAt(s.frame(mode, false, emitEye, emitAt), emW/2, emH/2)
			corner := rgbAt(s.frame(mode, false, emitEye, emitAt), 4, 4)
			e.Release()
			for ch := 0; ch < 3; ch++ {
				want := min(k.want(wall[ch], float64(c[ch])), 1)
				if math.Abs(got[ch]-want) > 3.0/255 {
					t.Errorf("%s, %d dot(s), added %v: channel %d is %.3f, want %.3f (the wall alone is %.3f)", name, k.n, k.added, ch, got[ch], want, wall[ch])
				}
			}
			if far := rgbAt(s.frame(mode, false, emitEye, emitAt), 4, 4); corner != far {
				t.Errorf("%s: the picture's corner changed with the emitter gone: %v, then %v", name, corner, far)
			}
			if testing.Verbose() {
				t.Logf("%s, %d dot(s), added %v: wall %.3f %.3f %.3f, probe %.3f %.3f %.3f", name, k.n, k.added, wall[0], wall[1], wall[2], got[0], got[1], got[2])
			}
		}
	}
	if gpu.ErrorCount() != before {
		t.Fatal("GPU validation errors")
	}
}

// Depth, by probes: a dot behind the box changes no pixel, one in front
// covers it, hard or soft; and a soft dot fades in over the last 0.4 m in
// front of the box's face (0.8 of its radius), never fainter for being
// farther in front, nothing at the face and full from 0.4 m on.
func TestEmitter3DDepth(t *testing.T) {
	s := newEmitScene(t)
	before := gpu.ErrorCount()
	c := [3]float32{0.1, 0.9, 0.1}
	mid := func(pix []byte) float64 { return rgbAt(pix, emW/2, emH/2)[1] }
	for mode, name := range []string{"hard", "soft", "after motion vectors"} {
		none := s.frame(mode, true, emitEye, emitAt)
		for _, added := range []bool{false, true} {
			behind := newEmitter(t, s.r3, dot(1, [3]float32{0, 1, -2}, c, 1, added))
			behind.Step(1)
			pix := s.frame(mode, true, emitEye, emitAt)
			behind.Release()
			if worst, _ := picDiff(pix, none, 0); worst != 0 {
				t.Errorf("%s, added %v: a dot behind the box changed the picture by %d/255", name, added, worst)
			}
			front := newEmitter(t, s.r3, dot(1, [3]float32{0, 1, 2}, c, 1, added))
			front.Step(1)
			pix = s.frame(mode, true, emitEye, emitAt)
			front.Release()
			if got, was := mid(pix), mid(none); got < 0.85 || was > 0.6 {
				t.Errorf("%s, added %v: a green dot in front of the box leaves green at %.3f (the box alone %.3f)", name, added, got, was)
			}
		}
	}
	// The soft fade: the box's face is at z = 1, the dot's centre d in front.
	none := mid(s.frame(emitSoft, true, emitEye, emitAt))
	var levels []float64
	ds := []float32{-0.3, 0, 0.05, 0.1, 0.15, 0.2, 0.25, 0.3, 0.35, 0.4, 0.6, 1.0}
	for _, d := range ds {
		e := newEmitter(t, s.r3, dot(1, [3]float32{0, 1, 1 + d}, c, 1, false))
		e.Step(1)
		levels = append(levels, mid(s.frame(emitSoft, true, emitEye, emitAt))-none)
		e.Release()
	}
	full := levels[len(levels)-1]
	for i, d := range ds {
		switch {
		case d <= 0 && math.Abs(levels[i]) > 1.0/255:
			t.Errorf("a soft dot %.2f m behind the face shows: %+.3f", -d, levels[i])
		case i > 0 && levels[i] < levels[i-1]-1.0/255:
			t.Errorf("the soft fade is not monotonic: %+.3f at %.2f m, %+.3f at %.2f m", levels[i-1], ds[i-1], levels[i], d)
		case d >= 0.4 && math.Abs(levels[i]-full) > 2.0/255:
			t.Errorf("a soft dot %.2f m in front is at %+.3f, not the full %+.3f", d, levels[i], full)
		}
	}
	if half := levels[5]; full < 0.3 || half < full*0.35 || half > full*0.65 {
		t.Errorf("the soft fade at 0.2 m of 0.4 is %+.3f of a full %+.3f", half, full)
	}
	t.Logf("the soft fade over %v m in front of the face: %.3f", ds, levels)
	if gpu.ErrorCount() != before {
		t.Fatal("GPU validation errors")
	}
}

// The bounds cull: an emitter whose box is outside the view is not drawn
// and says so; one with no box is always drawn. It steps either way.
func TestEmitter3DCull(t *testing.T) {
	s := newEmitScene(t)
	p := dot(1, [3]float32{0, 1, 0}, [3]float32{0.1, 0.9, 0.1}, 1, false)
	p.BoundsLo, p.BoundsHi = [3]float32{-1, 0, -1}, [3]float32{1, 2, 1}
	e := newEmitter(t, s.r3, p)
	e.Step(1)
	seen := s.frame(emitHard, false, emitEye, emitAt)
	if e.Stats().Culled || rgbAt(seen, emW/2, emH/2)[1] < 0.8 {
		t.Fatalf("in view: culled %v, the probe %v", e.Stats().Culled, rgbAt(seen, emW/2, emH/2))
	}
	// Looking along the wall, the emitter's box behind the left edge.
	e.Step(1)
	s.frame(emitHard, false, emitEye, core.V3(60, 1, -3))
	if st := e.Stats(); !st.Culled || st.Tick != 2 {
		t.Fatalf("looking away: %+v", st)
	}
	// Its frame moved into that view: drawn again.
	e.SetOrigin(particles.Vec3{X: 30, Z: 1.5})
	away := s.frame(emitHard, false, emitEye, core.V3(60, 1, -3))
	if e.Stats().Culled || rgbAt(away, emW/2, emH/2)[1] < 0.8 {
		t.Fatalf("moved into view: culled %v, the probe %v", e.Stats().Culled, rgbAt(away, emW/2, emH/2))
	}
	e.Hidden = true
	if hidden := s.frame(emitHard, false, emitEye, core.V3(60, 1, -3)); rgbAt(hidden, emW/2, emH/2)[1] > 0.8 {
		t.Fatal("a hidden emitter is drawn")
	}
}

// The CPU fallback (a device without compute pipelines): the emitter says
// so, its buffer is the oracle's byte for byte, and the picture is the
// compute pass's.
func TestEmitter3DFallback(t *testing.T) {
	for _, added := range []bool{false, true} {
		p := fountain(31, 512)
		p.Additive = added
		p.Size = [2]float32{0.08, 0.2}
		var pics [2][]byte
		for i, noCompute := range []bool{false, true} {
			emitterNoCompute = noCompute
			s := newEmitScene(t)
			e := newEmitter(t, s.r3, p)
			emitterNoCompute = false
			if e.Stats().GPU == noCompute {
				if !noCompute {
					t.Skip("the device has no compute pipelines: nothing to compare the fallback with")
				}
				t.Fatalf("without compute the emitter reports GPU %v", e.Stats().GPU)
			}
			// Sixty ticks at once and eight taken by the frame.
			e.Step(60)
			e.Flush()
			e.Step(8)
			pics[i] = s.frame(emitSoft, false, emitEye, emitAt)
			if noCompute {
				o := particles.NewEmitter(p)
				for o.Tick < 68 {
					o.Step()
				}
				if !bytes.Equal(stateBytes(readState(t, e)), stateBytes(o.Parts)) {
					t.Fatal("the fallback's buffer is not the oracle's")
				}
				if st := e.Stats(); st.Tick != 68 || st.Spawned != o.Spawned || st.Replaced != o.Replaced {
					t.Fatalf("the fallback's counts %+v; the oracle spawned %d, replaced %d", st, o.Spawned, o.Replaced)
				}
				e.Restart()
				if n := liveSlots(readState(t, e)); n != 0 || e.Live() != 0 {
					t.Fatalf("the fallback after Restart: %d live", n)
				}
			}
		}
		none := newEmitScene(t).frame(emitSoft, false, emitEye, emitAt)
		if _, lit := picDiff(pics[0], none, 8); lit < 200 {
			t.Fatalf("added %v: the fountain changes only %d pixels", added, lit)
		}
		if worst, over := picDiff(pics[0], pics[1], 2); over != 0 {
			t.Errorf("added %v: the fallback's picture differs from the compute pass's at %d pixels (worst %d/255)", added, over, worst)
		}
	}
}

// What not sorting costs: the emitter draws its slots in slot order, the
// CPU path (SetParticles) back to front. One dot alone is the same
// picture either way, and so are added particles in any order; blended
// particles that overlap differ, and by how much is logged.
func TestEmitter3DUnsorted(t *testing.T) {
	s := newEmitScene(t)
	sprites := func(p particles.EmitterParams, ticks int) []particles.Sprite {
		o := particles.NewEmitter(p)
		for o.Tick < uint32(ticks) {
			o.Step()
		}
		return o.Sprites(nil, particles.Vec3{})
	}
	// One blended dot: the emitter's picture is the sprite path's.
	p := dot(1, [3]float32{0, 1, 0}, [3]float32{0.2, 0.5, 0.1}, 0.5, false)
	e := newEmitter(t, s.r3, p)
	e.Step(1)
	gpuPic := s.frame(emitSoft, false, emitEye, emitAt)
	e.Release()
	s.sprites = sprites(p, 1)
	cpuPic := s.frame(emitSoft, false, emitEye, emitAt)
	s.sprites = nil
	if worst, over := picDiff(gpuPic, cpuPic, 2); over != 0 {
		t.Errorf("one dot: the emitter's picture differs from the sprite path's at %d pixels (worst %d/255)", over, worst)
	}
	// A fountain of overlapping blended particles, red at birth and blue
	// at the end, so their order shows.
	p = fountain(31, 512)
	p.Size = [2]float32{0.1, 0.25}
	p.Color = [2][4]float32{{1, 0.1, 0, 0.8}, {0, 0.2, 1, 0.3}}
	e = newEmitter(t, s.r3, p)
	e.Step(60)
	e.Flush()
	gpuPic = s.frame(emitSoft, false, emitEye, emitAt)
	e.Release()
	none := s.frame(emitSoft, false, emitEye, emitAt)
	s.sprites = sprites(p, 60)
	cpuPic = s.frame(emitSoft, false, emitEye, emitAt)
	s.sprites = nil
	_, covered := picDiff(cpuPic, none, 2)
	worst, over := picDiff(gpuPic, cpuPic, 8)
	var sum int
	for i := range gpuPic {
		sum += max(int(gpuPic[i])-int(cpuPic[i]), int(cpuPic[i])-int(gpuPic[i]))
	}
	if covered < 500 {
		t.Fatalf("the fountain covers only %d pixels", covered)
	}
	// The same particles are there: the pictures differ in order only, so
	// most of what the fountain covers still agrees.
	if over > covered/2 {
		t.Errorf("unsorted and sorted differ at %d of the %d pixels the fountain covers", over, covered)
	}
	t.Logf("a blended fountain of %d particles, unsorted (emitter) against sorted (SetParticles): %d of %d covered pixels differ by more than 8/255, worst %d/255, mean %.2f/255 over the covered pixels",
		len(sprites(p, 60)), over, covered, worst, float64(sum)/float64(3*max(covered, 1)))
	if testing.Verbose() {
		dumpPNG(t, gpuPic, emW, emH, "emitter-unsorted")
		dumpPNG(t, cpuPic, emW, emH, "emitter-sorted")
	}
}

// Nothing is left behind: an emitter's Release gives back every byte it
// took of the device, the renderer's Release frees the emitters still
// alive, and a released emitter ignores what it is asked.
func TestEmitter3DRelease(t *testing.T) {
	dev, q := headlessDevice(t)
	before := gpu.ErrorCount()
	target := dev.CreateRenderTexture(emW, emH, gpu.FormatRGBA8Unorm)
	view := target.CreateView()
	depth := dev.CreateTexture2D(emW, emH, gpu.FormatDepth32Float, gpu.TextureRenderAttachment|gpu.TextureBinding)
	dview := depth.CreateView()
	defer func() { dview.Release(); depth.Release(); view.Release(); target.Release() }()
	base := dev.AllocatedBytes()
	// run makes a renderer, draws frames with or without emitters and
	// returns the bytes held while the emitters live, after they are
	// released, and after the renderer is.
	run := func(emitters bool) (held, released, gone int64) {
		r3, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
		if err != nil {
			t.Fatal(err)
		}
		wall := &Material{Color: RGBA{R: 0.3, G: 0.3, B: 0.3, A: 1}, Roughness: 1}
		frame := func(soft bool) {
			vp := core.Mat4Perspective(0.9, float32(emW)/float32(emH), 0.1, 100).Mul(core.Mat4LookAt(emitEye, emitAt, core.V3(0, 1, 0)))
			r3.SetParticles([]particles.Sprite{{Pos: particles.Vec3{Y: 1}, Radius: 0.3, Alpha: 1, Seed: 0.3}})
			r3.Begin(vp, core.V3(0.2, -1, -0.5), emitEye)
			r3.DrawMaterial(r3.CubeMesh(), core.Mat4Translate(core.V3(0, 1, -4)).Mul(core.Mat4Scale(core.V3(40, 40, 1))), wall)
			r3.DeferRain, r3.KeepDepth = soft, soft
			enc := dev.CreateCommandEncoder()
			if err := r3.Render(enc, view, dview, gpu.Color{A: 1}); err != nil {
				t.Fatal(err)
			}
			if soft {
				r3.RenderRain(enc, view, dview)
			}
			q.Submit(enc.Finish())
		}
		frame(false)
		frame(true)
		var es []*Emitter3D
		if emitters {
			for _, added := range []bool{false, true} {
				p := fountain(3, 4096)
				p.Additive = added
				e := newEmitter(t, r3, p)
				e.Step(20)
				es = append(es, e)
			}
			es[0].Flush()
			frame(false)
			frame(true)
		}
		held = dev.AllocatedBytes() - base
		for _, e := range es {
			e.Release()
			e.Release() // twice is once
			e.Step(4)
			e.Flush()
			e.Restart()
			if st := e.Stats(); st != (EmitterStats{}) {
				t.Fatalf("a released emitter reports %+v", st)
			}
			if _, err := e.ReadState(); err == nil {
				t.Fatal("a released emitter read its state back")
			}
		}
		frame(false)
		frame(true)
		released = dev.AllocatedBytes() - base
		if emitters {
			// Two more, left for the renderer to release.
			for _, added := range []bool{false, true} {
				p := fountain(4, 2048)
				p.Additive = added
				newEmitter(t, r3, p).Step(8)
			}
			frame(true)
		}
		wall.Release()
		r3.Release()
		return held, released, dev.AllocatedBytes() - base
	}
	held0, released0, gone0 := run(false)
	held1, released1, gone1 := run(true)
	// Two emitters of 4096 slots: their slots, a sim block and a draw block each.
	want := int64(2 * (4096*int(unsafe.Sizeof(particles.EmitterParticle{})) + int(unsafe.Sizeof(particles.EmitterDrawBlock{}))))
	if s, err := newProbeEmitter(t); err == nil && s {
		want += 2 * int64(unsafe.Sizeof(particles.EmitterSimBlock{}))
	}
	if held1-held0 != want {
		t.Errorf("two emitters hold %d bytes of the device, want %d", held1-held0, want)
	}
	if released1 != released0 {
		t.Errorf("after the emitters' Release the renderer holds %d bytes, %d without ever having had emitters", released1, released0)
	}
	if gone1 != gone0 {
		t.Errorf("after the renderer's Release %d bytes are held, %d without emitters", gone1, gone0)
	}
	t.Logf("held with two emitters: +%d bytes; after their Release: +%d; after the renderer's Release with two more alive: %d (without emitters %d)", held1-held0, released1-released0, gone1, gone0)
	if gpu.ErrorCount() != before {
		t.Fatal("GPU validation errors")
	}
}

// newProbeEmitter reports whether emitters run on the GPU on this device.
func newProbeEmitter(t *testing.T) (bool, error) {
	_, _, r3 := emitterRenderer(t)
	e, err := r3.NewEmitter(fountain(1, 4))
	if err != nil {
		return false, err
	}
	defer e.Release()
	return e.Stats().GPU, nil
}

// An emitter's draw is built when the emitter is made, not in the first
// frame that shows it (roadmap G3-30: that frame waited about 400 ms):
// NewEmitter reports the particle pass's two pipelines and the two of the
// emitter's blend as warmed, SetParams the other blend's two when the
// emitter changes to it, and the frames that then draw the emitter, hard
// and soft, build nothing. A second emitter builds nothing. On a
// renderer of its own, sprites drawn with no WarmParticles build the
// particle pass in their first frame, which is reported as built on the
// render path with the call that would have warmed it; after
// WarmParticles they build nothing.
func TestEmitterDrawIsBuiltAtLoad(t *testing.T) {
	s := newEmitScene(t)
	var events []PipelineEvent
	s.r3.OnPipeline = func(e PipelineEvent) { events = append(events, e) }
	names := func() string {
		var out []string
		for _, e := range events {
			w := "path"
			if e.Warm {
				w = "warm"
			}
			out = append(out, e.Pass+" "+e.Name+" "+w)
		}
		events = nil
		return strings.Join(out, ", ")
	}
	p := fountain(4, 256)
	p.Additive = true
	e := newEmitter(t, s.r3, p)
	if got, want := names(), "particles hard warm, particles soft warm, emitter added hard warm, emitter added soft warm"; got != want {
		t.Fatalf("NewEmitter built: %s\nwant: %s", got, want)
	}
	if warm, onPath := s.r3.PipelineCounts(); warm != 4 || onPath != 0 {
		t.Errorf("PipelineCounts after NewEmitter: %d warmed, %d on the render path", warm, onPath)
	}
	lit := func(pix []byte) int {
		n := 0
		for i := 0; i < len(pix); i += 4 {
			if pix[i] > 200 {
				n++
			}
		}
		return n
	}
	e.Step(30)
	if n := lit(s.frame(emitHard, false, emitEye, emitAt)); n == 0 {
		t.Fatal("the emitter is not in the picture")
	}
	s.frame(emitSoft, false, emitEye, emitAt)
	if got := names(); got != "" {
		t.Errorf("the frames that first drew the emitter built: %s", got)
	}
	// The other blend: built by the SetParams that changes to it.
	p.Additive = false
	e.SetParams(p)
	if got, want := names(), "emitter blended hard warm, emitter blended soft warm"; got != want {
		t.Errorf("SetParams to the other blend built: %s\nwant: %s", got, want)
	}
	e.Step(30)
	s.frame(emitHard, false, emitEye, emitAt)
	s.frame(emitSoft, false, emitEye, emitAt)
	newEmitter(t, s.r3, p).Step(5)
	s.frame(emitHard, false, emitEye, emitAt)
	if got := names(); got != "" {
		t.Errorf("frames after the change of blend, and a second emitter, built: %s", got)
	}
	if warm, onPath := s.r3.PipelineCounts(); warm != 6 || onPath != 0 {
		t.Errorf("PipelineCounts: %d warmed, %d on the render path, want 6 and 0", warm, onPath)
	}

	// Sprites, on renderers of their own.
	sprites := []particles.Sprite{{Pos: particles.Vec3{Y: 1}, Radius: 0.3, Alpha: 1, Seed: 0.3}}
	cold := newEmitScene(t)
	cold.r3.OnPipeline = func(e PipelineEvent) { events = append(events, e) }
	cold.sprites = sprites
	cold.frame(emitHard, false, emitEye, emitAt)
	if len(events) != 2 || events[0].Warm || events[0].String() != "pipeline created on the render path: particles hard was not built before play (WarmParticles)" {
		t.Errorf("sprites with no warming: %v", events)
	}
	if got, want := names(), "particles hard path, particles soft path"; got != want {
		t.Errorf("sprites with no warming built: %s\nwant: %s", got, want)
	}
	if warm, onPath := cold.r3.PipelineCounts(); warm != 0 || onPath != 2 {
		t.Errorf("PipelineCounts, sprites with no warming: %d warmed, %d on the render path", warm, onPath)
	}
	warmed := newEmitScene(t)
	warmed.r3.OnPipeline = func(e PipelineEvent) { events = append(events, e) }
	if err := warmed.r3.WarmParticles(); err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[1].String() != "pipeline warmed: particles soft" {
		t.Errorf("WarmParticles: %v", events)
	}
	if got, want := names(), "particles hard warm, particles soft warm"; got != want {
		t.Errorf("WarmParticles built: %s\nwant: %s", got, want)
	}
	if err := warmed.r3.WarmParticles(); err != nil || names() != "" {
		t.Errorf("WarmParticles again: %v, %v", err, events)
	}
	warmed.sprites = sprites
	warmed.frame(emitHard, false, emitEye, emitAt)
	warmed.frame(emitSoft, false, emitEye, emitAt)
	if got := names(); got != "" {
		t.Errorf("sprites after WarmParticles built: %s", got)
	}
}
