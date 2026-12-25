package render

import (
	"fmt"
	"math"
	"time"
	"unsafe"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/particles"
)

// GPU particle emitters in a Renderer3D (roadmap G3-29). An Emitter3D owns
// a storage buffer of a fixed number of slots (particles.EmitterParticle,
// 48 B each): a compute pass at the head of Render takes them through the
// ticks asked for (particles.EmitterSim), and the particle pass draws
// them straight from that buffer (particles.EmitterDraw into
// particles.Shade: the atlas, the soft depth fade, the sun through the
// shadow map and the clouds, the lamps, the fog), blended over the picture
// or added to it. Nothing is read back: the counts an emitter reports
// (Stats, Live) come from its seed and its tick, which fix every particle.
//
// The rules are those of particles.Emitter, the CPU oracle the buffer is
// tested against: fixed ticks, spawn k in slot k mod capacity, a spawn
// onto a live particle replaces it (the oldest) and is counted, Restart
// replays from the seed. On a device without compute pipelines the same
// emitter steps on the CPU and uploads its slots; the draw is the same
// (Stats().GPU says which).
//
// What it does not do: sort. The slots are drawn in slot order, so
// blended particles of one emitter that overlap are composited in spawn
// order, not back to front (added ones do not care); and an emitter is
// drawn after the SetParticles sprites, in the order the emitters were
// made. Like those sprites, emitters are drawn only in a frame that draws
// something else, and move a tick at a time (no interpolation between
// ticks).

// PassParticleSim is the pass label of the emitters' compute passes (GPU
// pass timing, passtimer.go).
const PassParticleSim = "particles.sim"

// EmitterMaxCapacity is the most slots an emitter can have (one dispatch
// of 64-slot workgroups, and 48 MB of state).
const EmitterMaxCapacity = 1 << 20

// EmitterMaxPending is the most steps an emitter carries from one Render
// to the next: Render takes particles.EmitterMaxTicks of those asked for,
// keeps up to this many for the frames that follow and drops the rest
// (EmitterStats.Dropped), so an emitter asked for more ticks than its
// frames can take (a Tick under an eighth of the frame time, or StepTime
// called while its renderer drew nothing) falls behind by about a second
// at 60 Hz and no further.
const EmitterMaxPending = 64

// emitterNoCompute makes a renderer behave as on a device without compute
// pipelines (tests).
var emitterNoCompute bool

// EmitterStats is what an emitter has done, counted on the CPU: reading
// it costs nothing on the GPU and never waits.
type EmitterStats struct {
	Tick     uint32 // steps simulated
	Pending  int    // steps asked for and not yet simulated
	Dropped  uint64 // steps asked for and never simulated: the backlog was over EmitterMaxPending at a Render
	Spawned  uint64 // particles born
	Replaced uint64 // live particles a spawn replaced, the emitter being full (overflow)
	Capacity int    // slots
	GPU      bool   // simulated by the compute pass (false: on the CPU, uploaded each step)
	Culled   bool   // its bounds were outside the last frame's view: not drawn
}

// Emitter3D is a particle emitter simulated on the GPU. It belongs to the
// Renderer3D that made it and is released with it, or before by Release.
type Emitter3D struct {
	// Hidden leaves the emitter out of the picture; it still steps.
	Hidden bool

	r        *Renderer3D
	p        particles.EmitterParams
	origin   particles.Vec3
	tick     uint32
	pending  int
	replaced uint64
	dropped  uint64
	// Which of the renderer's stepping frames (em.recorded) last recorded
	// steps for this emitter, and the Begin (em.frame) it was in: until
	// that frame's encoder is submitted (em.submitted is then its number),
	// or the renderer begins another frame, Flush waits.
	held, heldFrame uint64
	clear           bool          // the slots hold an earlier run: the next step empties them first
	acc             time.Duration // StepTime's time not yet a tick
	cpu             *particles.Emitter

	state, sim, draw *gpu.Buffer
	simBind          *gpu.BindGroup
	binds            [2]*gpu.BindGroup // group 1 of the hard and the soft pipeline
	softDepth        *gpu.TextureView
	drawn, culled    bool
}

// emitterPass is a Renderer3D's emitters and what they share.
type emitterPass struct {
	list   []*Emitter3D
	inited bool
	cpu    bool // no compute pipelines: emitters step on the CPU
	failed bool // the draw pipelines could not be built
	simPL  *gpu.ComputePipeline
	simLay *gpu.BindGroupLayout
	// The draw pipelines, [added][soft], each with its own (auto) layouts
	// and frame group.
	mod        *gpu.ShaderModule
	pl         [2][2]*gpu.RenderPipeline
	lay0, lay1 [2][2]*gpu.BindGroupLayout
	b0         [2][2]*gpu.BindGroup
	// What the groups bind of the renderer's: remade when one changes.
	shadow, cloud, atlas *gpu.TextureView
	cam                  *gpu.Buffer
	draws                int // emitters drawn this frame
	// frame counts the renderer's Begins; recorded numbers the Renders
	// that recorded an emitter's steps into their encoder, and submitted
	// is the number of the last of those encoders to be submitted
	// (gpu.CommandEncoder.NoteSubmit). An encoder may never be submitted,
	// which is why a new Begin also lets an emitter go (Emitter3D.held).
	frame, recorded, submitted uint64
}

// NewEmitter makes an emitter of p.Capacity slots (zero:
// particles.EmitterDefaultCapacity), all empty, at tick 0. The capacity is
// fixed for its life. The first emitter of a renderer builds the compute
// pipeline, and the first of each blend (added or blended over) the
// particle pass and that blend's draw pipelines: some hundreds of
// milliseconds, here, so that no frame waits for them (they are among
// PipelineCounts' warmed ones). Make emitters at load.
func (r *Renderer3D) NewEmitter(p particles.EmitterParams) (*Emitter3D, error) {
	n := p.Slots()
	if n > EmitterMaxCapacity {
		return nil, fmt.Errorf("render: an emitter of %d slots (at most %d)", n, EmitterMaxCapacity)
	}
	p.Capacity = n
	em := &r.em
	if !em.inited {
		em.inited = true
		r.initEmitterSim()
	}
	e := &Emitter3D{r: r, p: p}
	e.state = r.device.CreateBuffer(gpu.BufferStorage|gpu.BufferCopyDst|gpu.BufferCopySrc, n*int(unsafe.Sizeof(particles.EmitterParticle{})))
	e.draw = r.device.CreateBuffer(gpu.BufferStorage|gpu.BufferCopyDst, int(unsafe.Sizeof(particles.EmitterDrawBlock{})))
	if em.cpu {
		e.cpu = particles.NewEmitter(p)
	} else {
		e.sim = r.device.CreateBuffer(gpu.BufferStorage|gpu.BufferCopyDst, int(unsafe.Sizeof(particles.EmitterSimBlock{})))
		e.simBind = r.device.CreateBindGroup(em.simLay, gpu.BindGroupEntry{Binding: 0, Buffer: e.state}, gpu.BindGroupEntry{Binding: 1, Buffer: e.sim})
	}
	em.list = append(em.list, e)
	// What its draw needs, now and not in the first frame that shows it.
	r.warmEmitterDraw(p.Additive)
	return e, nil
}

// initEmitterSim builds the compute pipeline, or finds that the device
// has none.
func (r *Renderer3D) initEmitterSim() {
	em := &r.em
	if emitterNoCompute {
		em.cpu = true
		return
	}
	before := gpu.ErrorCount()
	m, err := r.device.CreateShaderModuleWGSL("renderer3d-emitter-sim", particles.EmitterState+particles.EmitterSim)
	if err == nil {
		defer m.Release()
		em.simPL, err = r.device.CreateComputePipeline(m, "emit_step")
	}
	if err != nil || gpu.ErrorCount() != before {
		rel(em.simPL)
		em.simPL, em.cpu = nil, true
		return
	}
	em.simLay = em.simPL.BindGroupLayout(0)
}

// Params is the emitter's description.
func (e *Emitter3D) Params() particles.EmitterParams { return e.p }

// SetParams changes the emitter's description from the next step on. The
// capacity stays. A change to what decides which particle is born when
// and how long it lives (Seed, Rate, Burst, Tick, Life) restarts the
// emitter, since its counts are functions of those; anything else (where
// it stands, the cone, the forces, the look) applies to the steps and
// frames that follow, and a run is then a function of the seed and of
// when the changes came. A change of Kind to a blend this renderer has
// not drawn an emitter with builds that blend's pipelines here, as
// NewEmitter does (a few milliseconds once the first emitter's are
// built): change it at load, not in a frame that matters.
func (e *Emitter3D) SetParams(p particles.EmitterParams) {
	if e.r == nil {
		return
	}
	p.Capacity = e.p.Capacity
	old := e.p
	e.p = p
	if p.Additive != old.Additive {
		e.releaseBinds() // they were laid out by the other blend's pipelines
		e.r.warmEmitterDraw(p.Additive)
	}
	if e.cpu != nil {
		e.cpu.P = p
	}
	if p.Seed != old.Seed || p.Rate != old.Rate || p.Burst != old.Burst || p.TickSeconds() != old.TickSeconds() || p.Life != old.Life {
		e.Restart()
	}
}

// SetOrigin places the emitter's frame in the world: its Pos, ground and
// bounds, and every particle, are relative to it (float64, so an emitter
// far from the world's origin keeps its precision).
func (e *Emitter3D) SetOrigin(o particles.Vec3) { e.origin = o }

// Step asks for n more ticks. They are simulated at the head of the
// renderer's next Render, at most particles.EmitterMaxTicks a frame, or
// at once by Flush. What a Render leaves stays pending for the next, up
// to EmitterMaxPending steps; more than that is dropped and counted
// (Stats().Dropped): the run is then that many ticks shorter, and still
// the particles of its seed at the tick it has reached.
func (e *Emitter3D) Step(n int) {
	if e.r != nil && n > 0 {
		e.pending += n
	}
}

// StepTime asks for the whole ticks in dt more of time, keeping the rest
// for the next call (in nanoseconds, so equal totals give equal tick
// counts however they are cut into frames). A dt over a quarter of a
// second counts as a quarter: a stall is not caught up. A game with a
// fixed-step clock of its own (core.FixedStep) calls Step with its ticks
// instead.
func (e *Emitter3D) StepTime(dt time.Duration) {
	if e.r == nil || dt <= 0 {
		return
	}
	// A tick in nanoseconds, at least one and at most what a Duration
	// holds (compared as floats: the conversion is the platform's out of
	// range, and a file may give any finite tick).
	tick := time.Duration(math.MaxInt64)
	if ns := float64(e.p.TickSeconds())*float64(time.Second) + 0.5; ns < math.MaxInt64 {
		tick = max(time.Duration(ns), 1)
	}
	e.acc += min(dt, 250*time.Millisecond)
	n := e.acc / tick
	e.acc -= n * tick
	e.Step(int(n))
}

// Restart returns the emitter to tick 0 with every slot empty and its
// counts at zero: the same steps then give the same particles again.
func (e *Emitter3D) Restart() {
	if e.r == nil {
		return
	}
	e.tick, e.pending, e.replaced, e.dropped, e.acc = 0, 0, 0, 0, 0
	e.clear = true
	if e.cpu != nil {
		e.cpu.Restart()
	}
}

// Stats is the emitter's counts. It reads nothing from the GPU.
func (e *Emitter3D) Stats() EmitterStats {
	return EmitterStats{
		Tick: e.tick, Pending: e.pending, Dropped: e.dropped, Spawned: e.p.SpawnTotal(e.tick), Replaced: e.replaced,
		Capacity: e.p.Capacity, GPU: e.cpu == nil && e.r != nil, Culled: e.culled,
	}
}

// Live is the number of live particles, worked out from the seed (a hash
// for each particle born in the last Life[1] seconds, at most Capacity):
// for an overlay now and then, not for every frame of a large emitter.
func (e *Emitter3D) Live() int { return e.p.LiveAt(e.tick) }

// simulate records up to particles.EmitterMaxTicks of the pending steps
// into enc (or takes them on the CPU and uploads the slots) and returns
// how many.
func (e *Emitter3D) simulate(enc *gpu.CommandEncoder) int {
	n := min(e.pending, particles.EmitterMaxTicks)
	if n <= 0 {
		return 0
	}
	r := e.r
	for s := 0; s < n; s++ {
		e.replaced += e.p.ReplacedInStep(e.tick + uint32(s))
	}
	if e.cpu != nil {
		for s := 0; s < n; s++ {
			e.cpu.Step()
		}
		r.queue.WriteBuffer(e.state, 0, unsafe.Slice((*byte)(unsafe.Pointer(&e.cpu.Parts[0])), e.state.Size()))
	} else {
		blk := e.p.SimBlock(e.tick, n, e.clear)
		r.queue.WriteBlock(e.sim, 0, unsafe.Slice((*byte)(unsafe.Pointer(&blk)), unsafe.Sizeof(blk)))
		enc.PassLabel(PassParticleSim)
		cp := enc.BeginComputePass()
		cp.SetPipeline(r.em.simPL)
		cp.SetBindGroup(0, e.simBind)
		cp.Dispatch((e.p.Capacity+63)/64, 1, 1)
		cp.End()
	}
	e.clear = false
	e.tick += uint32(n)
	e.pending -= n
	return n
}

// Flush simulates every pending step now, in submissions of its own
// (particles.EmitterMaxTicks steps each, however many are pending): to
// warm an emitter up before its first frame, or to step one that is not
// being drawn. It does not wait for the GPU.
//
// Between a Render that recorded steps for this emitter and the Submit of
// the encoder it recorded them into, Flush does nothing and the steps
// stay pending for the next Render or Flush: that frame's dispatch reads
// the emitter's one block of parameters when it is submitted, and a Flush
// before then would run first and overwrite the block. (An encoder that
// is never submitted stops holding the emitter at the renderer's next
// Begin.)
func (e *Emitter3D) Flush() {
	if e.r == nil {
		return
	}
	if em := &e.r.em; e.held != 0 && e.held != em.submitted && e.heldFrame == em.frame {
		return
	}
	for e.pending > 0 {
		if e.cpu != nil {
			e.simulate(nil)
			continue
		}
		enc := e.r.device.CreateCommandEncoder()
		e.simulate(enc)
		e.r.queue.Submit(enc.Finish())
	}
}

// ReadState copies the slots back from the GPU as they are after every
// step submitted so far. It waits for the GPU (and in a browser must not
// run inside a js.FuncOf callback): for tests and tools, never for a
// frame.
func (e *Emitter3D) ReadState() ([]particles.EmitterParticle, error) {
	if e.r == nil {
		return nil, fmt.Errorf("render: the emitter is released")
	}
	out := make([]particles.EmitterParticle, e.p.Capacity)
	if e.clear {
		return out, nil // restarted and not stepped since: empty, whatever the buffer still holds
	}
	b, err := e.r.device.ReadBuffer(e.r.queue, e.state, e.state.Size())
	if err != nil {
		return nil, err
	}
	copy(unsafe.Slice((*byte)(unsafe.Pointer(&out[0])), len(b)), b)
	return out, nil
}

// Release frees the emitter's buffers. The renderer's Release does it for
// every emitter still alive; a released emitter ignores every call.
func (e *Emitter3D) Release() {
	r := e.r
	if r == nil {
		return
	}
	for i, o := range r.em.list {
		if o == e {
			r.em.list = append(r.em.list[:i], r.em.list[i+1:]...)
			break
		}
	}
	e.releaseBinds()
	rel(e.simBind)
	rel(e.state)
	rel(e.sim)
	rel(e.draw)
	*e = Emitter3D{}
}

func (e *Emitter3D) releaseBinds() {
	rel(e.binds[0])
	rel(e.binds[1])
	e.binds, e.softDepth = [2]*gpu.BindGroup{}, nil
}

// simulateEmitters records the pending steps of every emitter (Render,
// before any pass that draws).
func (r *Renderer3D) simulateEmitters(enc *gpu.CommandEncoder) {
	em := &r.em
	em.draws = 0 // until prepareEmitters says otherwise (a frame with no draws never asks)
	counted := false
	for _, e := range em.list {
		e.drawn, e.culled = false, false
		if e.simulate(enc) > 0 {
			if !counted {
				counted = true
				em.recorded++
				enc.NoteSubmit(&em.submitted, em.recorded)
			}
			e.held, e.heldFrame = em.recorded, em.frame
		}
		if e.pending > EmitterMaxPending {
			e.dropped += uint64(e.pending - EmitterMaxPending)
			e.pending = EmitterMaxPending
		}
	}
}

// beginEmitters starts a frame (Begin): whatever the frame before
// recorded, its emitters may be flushed again.
func (r *Renderer3D) beginEmitters() { r.em.frame++ }

// emittersLive reports whether any emitter could have something to draw.
func (r *Renderer3D) emittersLive() bool {
	for _, e := range r.em.list {
		if e.tick > 0 && !e.Hidden {
			return true
		}
	}
	return false
}

// emitterPipelines builds the draw pipelines of one blend mode, once:
// the particle pass's module with the emitter's vertex stage. NewEmitter
// and SetParams ask for their emitter's blend (warmEmitterDraw), so a
// frame finds them built.
func (r *Renderer3D) emitterPipelines(added int) bool {
	em := &r.em
	if em.pl[added][0] != nil {
		return true
	}
	if em.failed {
		return false
	}
	before := gpu.ErrorCount()
	if em.mod == nil {
		m, err := r.device.CreateShaderModuleWGSL("renderer3d-emitter", particles3DWGSL+particles.EmitterState+particles.EmitterDraw)
		if err != nil || gpu.ErrorCount() != before {
			em.failed = true
			return false
		}
		em.mod = m
	}
	blend := &gpu.BlendDesc{
		Color: gpu.BlendComponent{Op: gpu.BlendAdd, Src: gpu.BlendOne, Dst: gpu.BlendOneMinusSrcAlpha},
		Alpha: gpu.BlendComponent{Op: gpu.BlendAdd, Src: gpu.BlendZero, Dst: gpu.BlendOne},
	}
	if added == 1 {
		// The fragment's colour is already times its opacity: added as it is.
		blend.Color.Dst = gpu.BlendOne
	}
	hard, err := r.device.CreateRenderPipeline(&gpu.RenderPipelineDesc{
		Shader: em.mod, VertexEntry: "vs_emitter", FragmentEntry: "fs_particle", Format: r.format,
		Blend: blend, DepthTest: true, DepthNoWrite: true,
	})
	var soft *gpu.RenderPipeline
	if err == nil {
		soft, err = r.device.CreateRenderPipeline(&gpu.RenderPipelineDesc{
			Shader: em.mod, VertexEntry: "vs_emitter", FragmentEntry: "fs_particle_soft", Format: r.format, Blend: blend,
		})
	}
	if err != nil || gpu.ErrorCount() != before {
		rel(hard)
		rel(soft)
		em.failed = true
		return false
	}
	em.pl[added] = [2]*gpu.RenderPipeline{hard, soft}
	blendName := [2]string{"blended", "added"}[added]
	r.notePassPipeline("emitter", blendName+" hard") // warm.go
	r.notePassPipeline("emitter", blendName+" soft")
	for s, pl := range em.pl[added] {
		em.lay0[added][s] = pl.BindGroupLayout(0)
		em.lay1[added][s] = pl.BindGroupLayout(1)
	}
	return true
}

// emittersMayDraw reports whether an emitter could be in this frame's
// picture, asked before Render has stepped them (drawsAfterLight, for a
// View3D deciding whether anything is drawn after the lit picture): one
// that is shown and has been stepped or has steps pending. It may say yes
// for an emitter the frame then culls, never no for one it draws.
func (r *Renderer3D) emittersMayDraw() bool {
	for _, e := range r.em.list {
		if !e.Hidden && (e.tick > 0 || e.pending > 0) {
			return true
		}
	}
	return false
}

// prepareEmitters decides which emitters this frame draws and writes
// their draw blocks (prepareParticles, after the camera block).
func (r *Renderer3D) prepareEmitters() {
	em := &r.em
	em.draws = 0
	if len(em.list) == 0 {
		return
	}
	// The renderer's own resources the groups bind: a new shadow map, a new
	// cloud map or a rebuilt particle pass means new groups.
	pt := &r.pt
	if cloud := r.cloudShadowView(); em.shadow != r.shadowView || em.cloud != cloud || em.cam != pt.camBuf || em.atlas != pt.atlasView {
		for a := range em.b0 {
			for s := range em.b0[a] {
				rel(em.b0[a][s])
				em.b0[a][s] = nil
			}
		}
		if em.atlas != pt.atlasView {
			for _, e := range em.list {
				e.releaseBinds()
			}
		}
		em.shadow, em.cloud, em.cam, em.atlas = r.shadowView, cloud, pt.camBuf, pt.atlasView
	}
	planes := frustumPlanes(r.viewProj)
	for _, e := range em.list {
		e.drawn, e.culled = false, false
		if e.tick == 0 || e.Hidden {
			continue // nothing has been born
		}
		o := core.V3(float32(e.origin.X-float64(r.camPos.X)), float32(e.origin.Y-float64(r.camPos.Y)), float32(e.origin.Z-float64(r.camPos.Z)))
		if lo, hi := e.p.BoundsLo, e.p.BoundsHi; lo != hi {
			// Halved before they are added: the same numbers, and finite
			// for any finite bounds.
			c := core.V3(lo[0]/2+hi[0]/2, lo[1]/2+hi[1]/2, lo[2]/2+hi[2]/2).Add(o).Add(r.camPos)
			ext := core.V3(hi[0]/2-lo[0]/2, hi[1]/2-lo[1]/2, hi[2]/2-lo[2]/2)
			if boxOutside(&planes, c, ext) {
				e.culled = true
				continue
			}
		}
		added := 0
		if e.p.Additive {
			added = 1
		}
		if !r.emitterPipelines(added) {
			continue
		}
		for s := range em.b0[added] {
			if em.b0[added][s] == nil {
				em.b0[added][s] = r.device.CreateBindGroup(em.lay0[added][s],
					gpu.BindGroupEntry{Binding: 0, Buffer: r.frame},
					gpu.BindGroupEntry{Binding: 1, Buffer: r.lightBuf},
					gpu.BindGroupEntry{Binding: 2, Sampler: r.shadowSampler},
					gpu.BindGroupEntry{Binding: 3, TextureView: r.shadowView},
					gpu.BindGroupEntry{Binding: 4, Buffer: pt.camBuf},
					gpu.BindGroupEntry{Binding: 5, TextureView: em.cloud})
			}
		}
		blk := e.p.DrawBlock(e.tick, [3]float32{o.X, o.Y, o.Z})
		r.queue.WriteBlock(e.draw, 0, unsafe.Slice((*byte)(unsafe.Pointer(&blk)), unsafe.Sizeof(blk)))
		e.drawn = true
		em.draws++
	}
}

// drawEmitters records this frame's emitters into pass: hard, against the
// pass's own depth (depth nil), or soft, each fragment reading depth.
func (r *Renderer3D) drawEmitters(pass *gpu.RenderPass, depth *gpu.TextureView) {
	em := &r.em
	if em.draws == 0 {
		return
	}
	soft := 0
	if depth != nil {
		soft = 1
	}
	for _, e := range em.list {
		if !e.drawn {
			continue
		}
		added := 0
		if e.p.Additive {
			added = 1
		}
		if soft == 1 && e.softDepth != depth {
			rel(e.binds[1])
			e.binds[1], e.softDepth = nil, depth
		}
		if e.binds[soft] == nil {
			entries := []gpu.BindGroupEntry{
				{Binding: 1, Buffer: e.state},
				{Binding: 2, Buffer: e.draw},
				{Binding: 8, TextureView: r.pt.atlasView},
				{Binding: 9, Sampler: r.pt.atlasSamp},
			}
			if soft == 1 {
				entries = append(entries, gpu.BindGroupEntry{Binding: 10, TextureView: depth})
			}
			e.binds[soft] = r.device.CreateBindGroup(em.lay1[added][soft], entries...)
		}
		pass.SetPipeline(em.pl[added][soft])
		pass.SetBindGroup(0, em.b0[added][soft])
		pass.SetBindGroup(1, e.binds[soft])
		pass.Draw(6, e.p.Capacity, 0, 0)
	}
}

// releaseEmitters frees every emitter and what they share (Release).
func (r *Renderer3D) releaseEmitters() {
	em := &r.em
	for len(em.list) > 0 {
		em.list[len(em.list)-1].Release()
	}
	for a := range em.pl {
		for s := range em.pl[a] {
			rel(em.b0[a][s])
			rel(em.lay0[a][s])
			rel(em.lay1[a][s])
			rel(em.pl[a][s])
		}
	}
	rel(em.mod)
	rel(em.simLay)
	rel(em.simPL)
	*em = emitterPass{}
}
