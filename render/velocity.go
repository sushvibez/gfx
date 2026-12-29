package render

// Motion vectors: how far across the screen each pixel's surface moved
// since the frame before.
//
// Post's temporal anti-aliasing finds where a pixel was a frame ago from the
// camera's motion and the depth buffer (post_taa.go), which is right for
// what stands still and wrong for what moves by itself. When a Post asks
// (Post.UseVelocity; View3D does it while TAA is on), the main pass writes a
// second colour target beside the picture: for every material draw, each
// pixel's place on the screen now less its place a frame ago, both without
// the jitter, in uv (x right, y down). The place a frame ago comes from the
// instance's model matrix of the frame before, for a GPU-skinned draw from
// the joint palette of the frame before too, and from the camera of the
// frame before: so a still thing under a moving camera has the camera's
// motion, and a still thing under a still camera exactly none.
//
// Nothing of this exists until a frame asks: not the target (Post makes it),
// not the pipelines (the material variants with matVelBit, built on first
// use from a second module, shaderMaterialVelocity), not the buffers here.
// A frame that does not ask draws with the pipelines, the records and the
// passes it always did.
//
// What the target says, in its red channel, of a pixel no motion was
// written for: velNone (the value it is cleared to) where no material draw
// landed: the sky, the plain Draw* path, particles; and velUnknown where a
// material draw landed whose place a frame ago is not known. The resolve
// follows the camera alone in both, and in the second never lets the pixel
// hold its history unclipped (the mover rectangles' rule, per pixel).
// A blended material draw (Material.Alpha below 1: glass, water) writes
// nothing there: its pixel shows what is behind it too, one history cannot
// follow both, and it is what is behind that has the detail to keep (a
// pane sliding across a wall would drag the wall's history with it, and
// smear it). So the target keeps the motion of what the blended surface
// was drawn over, as it does under the particles and the rain, and what
// the surface itself adds is held to the colours round the pixel (the
// clip). A window that moves with what is seen through it (a car's)
// follows it either way.
//
// A frame with no frame before it (the first, the one after a frame that
// wrote no motion or wrote it for another Post), or on a device that
// refused the pipelines, is not read at all (velocityFor): its resolve is
// the camera's and the rectangles', as without motion vectors.
//
// The frame before. The renderer is immediate: draws are queued again every
// frame, so a draw must be found in the frame before. A model's primitive
// is named by the model and the primitive's number (Model.draw sets
// motionKey; every Instance is a model of its own), any other draw by its
// mesh and material; and since one name may be drawn many times in a frame,
// by its turn among the draws of that name. When the frame queues the same
// names in the same order as the frame before (nearly every frame), draw i
// is draw i and nothing is looked up. Otherwise the names are matched
// through a map, and a name drawn a different number of times than before
// is not matched at all: which of them is which cannot be told, and a wrong
// motion is worse than none. An instanced draw matches instance by
// instance when its count is what it was. An unmatched draw, one whose mesh
// had its vertices rewritten in between, and every draw of the first frame
// (or the first after another Post's frame on a shared renderer) is
// velUnknown.
//
// The plain Draw* path writes no motion: its pixels are drawn in a pass of
// their own before the material draws, so the target keeps velNone there
// (and where a material draw is hidden behind them). CPU-skinned models
// draw through that path, with their mover rectangles (movers.go). To give
// it motion would take a second module and twin pipelines for each of its
// four families (static and skinned, with their shadow twins untouched) and
// a place for the previous matrix its 96-byte record does not have; it is
// the path of the examples and of flat-shaded tools, whose pictures must
// not move, and under a Post a model's draws are material draws already.
//
// Bindings. A pipeline that writes motion binds, beside the material
// pipeline's, the previous rows (storage, vertex stage), the two cameras
// (uniform, vertex stage) and for a skinned one the previous palettes
// (storage, vertex stage). Storage buffers a stage, of WebGPU's eight: the
// static vertex stage 4 (frame, instances, materials, previous rows), the
// skinned 5 (frame, instances, palettes, previous rows, previous
// palettes), the fragment stage 6 as before (frame, lights, materials and
// the three of the trace scene). Bind groups 3 of four (the frame's, the
// material's maps, the palettes), as before. The device is asked for
// WebGPU's default limits, so a count past them fails the tests.

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

const (
	// matVelBit marks the material pipeline variants that write motion
	// vectors: a second colour target, and where each instance was.
	matVelBit = 8
	// velFormat is the motion target's format: two half floats.
	velFormat = gpu.FormatRG16Float
	// velNone and velUnknown are the red channel of a pixel without a
	// motion: none drawn, and drawn but not known. A motion itself is at
	// most velMax either way.
	velNone    = 100
	velUnknown = 200
	velMax     = 8
	// velUnknownBit, in an instance record's user word, says the instance's
	// place a frame ago is not known; the bits below it are, plus one, the
	// first matrix of a skinned draw's pose in the previous palettes.
	velUnknownBit = 1 << 31
)

// velPrev is where an instance was a frame ago: the three rows of its
// model matrix then (WGSL PrevInst, 48 bytes).
type velPrev [12]float32

// velFrame is the two cameras of a frame that writes motion (WGSL
// VelFrame): this frame's view-projection without the jitter, and the
// frame before's.
type velFrame struct {
	Now, Prev core.Mat4
}

// velPair names a draw from frame to frame: its mesh and material, or for
// a model's primitive the model's number and the primitive's.
type velPair struct {
	mesh *Mesh
	mat  *Material
	id   uint64
}

// velKey is a name and its turn among the frame's draws of that name.
type velKey struct {
	velPair
	ord int32
}

// velItem is what is kept of a material draw for the frame after.
type velItem struct {
	velPair
	base, count int32  // its instance records
	version     uint32 // its mesh's vertices (Mesh.version)
}

type velocityState struct {
	view   *gpu.TextureView // the target of this frame (nil: none asked); Begin forgets it
	owner  *Post            // who asked
	failed bool             // the device refused a pipeline: no frame writes motion

	// The frame before, when it wrote motion: its instance records and
	// draws, its camera, and who it was for.
	rendered  bool // the frame just drawn wrote motion (read by the next Begin)
	hist      bool // and it knew the frame before
	histOK    bool
	histOwner *Post
	prevVP    core.Mat4
	was       []matInst
	wasItems  []velItem
	nowItems  []velItem

	prev    []velPrev   // this frame's previous rows, an entry an instance
	held    []velPrev   // what prevBuf holds
	prevBuf *gpu.Buffer // array<PrevInst>
	uni     *gpu.Buffer // VelFrame
	uniHeld velFrame
	uniSet  bool

	// Scratch for a frame whose draws are not the frame before's in order.
	match          []int32
	idx            map[velKey]int32
	wasCnt, nowCnt map[velPair]int32
	seen           map[velPair]int32

	stats VelocityStats
}

// VelocityStats is what the last frame that wrote motion vectors found of
// the frame before (Renderer3D.VelocityStats).
type VelocityStats struct {
	// Instances is the material instances drawn; Unknown how many of them
	// had no place a frame ago (velUnknown).
	Instances, Unknown int
	// Searched: the frame's draws were not the frame before's in order,
	// and were matched by name.
	Searched bool
	// Bytes is what the frame wrote for the motion alone: the previous
	// rows, the cameras and the previous palettes.
	Bytes int
}

// VelocityStats reports on the last frame that wrote motion vectors.
func (r *Renderer3D) VelocityStats() VelocityStats { return r.vel.stats }

// modelIDs numbers the models, for their draws' names.
var modelIDs atomic.Uint64

// velBegin starts a frame's instance records (Begin). The records of a
// frame that wrote motion are kept as the frame before; any other frame
// ends the history.
func (r *Renderer3D) velBegin() {
	v := &r.vel
	if v.rendered {
		v.was, r.minst = r.minst, v.was[:0]
		v.wasItems, v.nowItems = v.nowItems, v.wasItems[:0]
		v.histOK = true
	} else {
		r.minst = r.minst[:0]
		if v.histOK || len(v.wasItems) > 0 {
			clear(v.wasItems) // it names meshes and materials: let them go
			v.wasItems, v.histOK = v.wasItems[:0], false
		}
	}
	v.rendered = false
	v.view, v.owner = nil, nil
	r.motionCut = false
}

// Teleported says, while on, that the draws queued from now were put where
// they are and did not travel there: a respawn, a thing taken from a pool,
// a door that swaps places. Their place a frame ago is not comparable, so
// their motion vectors say so (velUnknown) in place of a streak across the
// screen: temporal anti-aliasing then follows the camera alone on them,
// clips their history to what is there now and never holds it. Begin
// turns it off; it changes nothing in a frame that writes no motion.
func (r *Renderer3D) Teleported(on bool) { r.motionCut = on }

// setVelocity asks this frame's Render to write motion vectors into view
// (Post.UseVelocity), after Begin.
func (r *Renderer3D) setVelocity(view *gpu.TextureView, owner *Post) {
	r.vel.view, r.vel.owner = view, owner
}

// velocityFor reports whether the frame just rendered wrote its motion
// vectors into p's target, and against a frame before of p's: only then
// does the target say anything of what moved (the first frame, a frame
// after another Post's on a shared renderer, and a device that refused the
// pipelines do not).
func (r *Renderer3D) velocityFor(p *Post) bool {
	v := &r.vel
	return v.rendered && v.hist && v.histOwner == p
}

// velBuffers makes the buffers a pipeline that writes motion binds.
func (r *Renderer3D) velBuffers() {
	v := &r.vel
	if v.uni == nil {
		v.uni = r.device.CreateBuffer(gpu.BufferUniform|gpu.BufferCopyDst, int(unsafe.Sizeof(velFrame{})))
		v.uniSet = false
	}
	if v.prevBuf == nil {
		v.prevBuf = r.device.CreateBuffer(gpu.BufferStorage|gpu.BufferCopyDst, 12*1024)
		v.held = v.held[:0]
	}
}

// velRebind makes group 0 of the pipelines that write motion again, for a
// previous-rows buffer that was replaced.
func (r *Renderer3D) velRebind() {
	for variant := matVelBit; variant < matVariants; variant++ {
		if r.matLayout[variant] == nil {
			continue
		}
		rel(r.matBind[variant])
		r.matBind[variant] = r.device.CreateBindGroup(r.matLayout[variant], r.matFrameEntries(variant)...)
	}
}

func (v *velocityState) release() {
	rel(v.prevBuf)
	rel(v.uni)
	*v = velocityState{}
}

// velPrepare readies a frame that writes motion vectors (Render, before the
// instance records are uploaded): the pipelines its draws need, each
// instance's place a frame ago, the two cameras. False: this frame writes
// none (none was asked for, or the device refused a pipeline).
func (r *Renderer3D) velPrepare() bool {
	v := &r.vel
	if v.view == nil {
		return false
	}
	if !v.failed {
		for i := range r.mitems {
			if variant := r.mitems[i].variant | matVelBit; r.matPL[variant] == nil && !r.ensureMatVariant(variant) {
				v.failed = true
				break
			}
		}
	}
	if v.failed {
		return false // the target is left as it is: velocityFor says so
	}
	r.velBuffers()
	r.pal.prevBytes = 0
	v.stats = VelocityStats{Instances: len(r.minst)}
	hist := v.histOK && v.histOwner == v.owner
	v.hist = hist
	u := velFrame{Now: r.viewProj, Prev: r.viewProj}
	if hist {
		u.Prev = v.prevVP
	}
	if !v.uniSet || u != v.uniHeld {
		r.queue.WriteBlock(v.uni, 0, unsafe.Slice((*byte)(unsafe.Pointer(&u)), unsafe.Sizeof(u)))
		v.uniHeld, v.uniSet = u, true
		v.stats.Bytes += int(unsafe.Sizeof(u))
	}

	// The frame's draws by name, and whether they are the frame before's.
	v.nowItems = v.nowItems[:0]
	same := hist && len(r.mitems) == len(v.wasItems)
	for i := range r.mitems {
		it := &r.mitems[i]
		n := velItem{base: int32(it.base), count: int32(it.count), version: it.mesh.version}
		if it.motion != 0 {
			n.id = it.motion
		} else {
			n.mesh, n.mat = it.mesh, it.mat
		}
		v.nowItems = append(v.nowItems, n)
		same = same && v.wasItems[i].velPair == n.velPair
	}
	if hist && !same {
		v.matchByName()
	}

	// Each instance's rows a frame ago; its own where that is not known.
	v.prev = slices.Grow(v.prev[:0], len(r.minst))[:len(r.minst)]
	for i := range r.mitems {
		it := &r.mitems[i]
		n := &v.nowItems[i]
		j := -1
		switch {
		case same:
			j = i
		case hist:
			j = int(v.match[i])
		}
		known := j >= 0 && !it.cut && v.wasItems[j].count == n.count && v.wasItems[j].version == n.version
		var pose uint32 // a skinned draw's pose a frame ago
		if known && it.spal != nil {
			if p := it.spal; p.wasStamp == r.pal.prevStamp && p.wasStamp != 0 && !r.pal.own && p.wasBase+len(p.mats) <= len(r.pal.prev) {
				pose = uint32(p.wasBase) + 1
			} else {
				known = false
			}
		}
		cur := r.minst[it.base : it.base+it.count]
		out := v.prev[it.base : it.base+it.count]
		if !known {
			for k := range cur {
				out[k] = cur[k].rows
				cur[k].user = velUnknownBit
			}
			v.stats.Unknown += len(cur)
			continue
		}
		was := v.was[v.wasItems[j].base:]
		for k := range cur {
			out[k] = was[k].rows
			cur[k].user = pose
		}
	}
	v.stats.Searched = hist && !same

	// The previous rows, written when they are not what the buffer holds
	// (a frame in which nothing moved since the one before writes none).
	if n := len(v.prev); n > 0 {
		bytes := n * int(unsafe.Sizeof(velPrev{}))
		if v.prevBuf.Size() < bytes {
			rel(v.prevBuf)
			v.prevBuf = r.device.CreateBuffer(gpu.BufferStorage|gpu.BufferCopyDst, max(bytes, 2*v.prevBuf.Size()))
			v.held = v.held[:0]
			r.velRebind()
		}
		if len(v.held) < n || !slices.Equal(v.held[:n], v.prev) {
			r.queue.WriteBuffer(v.prevBuf, 0, unsafe.Slice((*byte)(unsafe.Pointer(&v.prev[0])), bytes))
			v.held = append(v.held[:0], v.prev...)
			v.stats.Bytes += bytes
		}
	}
	return true
}

// matchByName finds each of the frame's draws in the frame before by its
// name and its turn among the draws of that name (v.match: its index there,
// or -1). A name drawn a different number of times in the two frames
// matches nothing.
func (v *velocityState) matchByName() {
	if v.idx == nil {
		v.idx = map[velKey]int32{}
		v.wasCnt, v.nowCnt, v.seen = map[velPair]int32{}, map[velPair]int32{}, map[velPair]int32{}
	}
	clear(v.idx)
	clear(v.wasCnt)
	clear(v.nowCnt)
	clear(v.seen)
	for j := range v.wasItems {
		p := v.wasItems[j].velPair
		o := v.wasCnt[p]
		v.wasCnt[p] = o + 1
		v.idx[velKey{p, o}] = int32(j)
	}
	for i := range v.nowItems {
		v.nowCnt[v.nowItems[i].velPair]++
	}
	v.match = slices.Grow(v.match[:0], len(v.nowItems))[:len(v.nowItems)]
	for i := range v.nowItems {
		p := v.nowItems[i].velPair
		o := v.seen[p]
		v.seen[p] = o + 1
		v.match[i] = -1
		if v.nowCnt[p] == v.wasCnt[p] {
			v.match[i] = v.idx[velKey{p, o}]
		}
	}
}

// velPasses records the main pass of a frame that writes motion vectors, in
// up to three passes over the same picture and depth: the plain draws,
// which write no motion; the material draws, into the picture and the
// motion target (cleared to velNone); then the particles and the rain,
// which leave the motion of what is behind them. The draws and their order
// are those of the one pass a frame without motion records.
func (r *Renderer3D) velPasses(enc *gpu.CommandEncoder, color, depth *gpu.TextureView, clear gpu.Color) {
	v := &r.vel
	plain := len(r.items) > 0
	// (A frame with no draws at all draws no particles either, as without
	// motion: Render has not prepared them.)
	after := !r.DeferRain && (len(r.grid.list) > 0 || (r.pt.n > 0 || r.em.draws > 0 || r.precipOn()) && (plain || len(r.mitems) > 0))
	enc.PassLabel(PassMain) // GPU pass timing: the passes add up to the main pass
	defer enc.PassLabel("")
	if plain {
		p := enc.BeginRenderPassDepthStore(color, depth, clear)
		r.drawItems(p, true)
		p.End()
	}
	targets := [2]gpu.PassColor{{View: color, Clear: clear, Load: plain}, {View: v.view, Clear: gpu.Color{R: velNone}}}
	p := enc.BeginRenderPassTargets(targets[:], &gpu.PassDepth{View: depth, Load: plain, Store: r.KeepDepth || after})
	if len(r.mitems) > 0 {
		r.drawMatItems(p, true, matVelBit)
	}
	p.End()
	if after {
		p := enc.BeginRenderPassOver(color, depth)
		r.drawGrids(p)
		r.drawParticles(p)
		r.drawRain(p)
		p.End()
	}
	v.rendered, v.histOwner, v.prevVP = true, v.owner, r.viewProj
	v.stats.Bytes += r.pal.prevBytes
}

// shaderMaterialVelocity is the material shader of the variants that write
// motion vectors: shaderMaterial with the previous rows and palettes bound,
// each vertex's clip position now and a frame ago carried to the fragment
// stage, and a second output. It is put together on first use.
var shaderMaterialVelocity = sync.OnceValue(func() string {
	s, err := velocityWGSL(shaderMaterial)
	if err != nil {
		panic("render: " + err.Error())
	}
	return s
})

// velocityWGSL rewrites the material shader's source into the one that
// writes motion vectors. Each change is made at a line the source must hold
// exactly once (or the count given), so a shader edited out from under it
// fails here and in TestVelocityShaderSource, not as a wrong picture.
func velocityWGSL(src string) (string, error) {
	var err error
	sub := func(count int, old, new string) {
		if n := strings.Count(src, old); n != count && err == nil {
			err = fmt.Errorf("the material shader holds %q %d times, not %d: velocityWGSL must follow the change", old, n, count)
		}
		src = strings.ReplaceAll(src, old, new)
	}
	// The bindings.
	sub(1, "@group(0) @binding(16) var<storage, read> mats : array<MMat>;\n",
		"@group(0) @binding(16) var<storage, read> mats : array<MMat>;\n"+velDeclWGSL)
	sub(1, "@group(2) @binding(0) var<storage, read> palette : array<mat4x4f>;\n",
		"@group(2) @binding(0) var<storage, read> palette : array<mat4x4f>;\n"+velSkinDeclWGSL)
	// The two stages' interface.
	sub(2, "    @location(5) tint : vec3f,\n}", "    @location(5) tint : vec3f,\n"+
		"    @location(6) clip_now : vec4f,\n    @location(7) clip_prev : vec4f,\n}")
	// The vertex stages.
	sub(1, "    out.mat_id = mid;\n    out.tint = vertex_tint(color);\n    return out;\n",
		"    out.mat_id = mid;\n    out.tint = vertex_tint(color);\n"+velVertexWGSL+"    return out;\n")
	sub(1, "    out.mat_id = insts[iid].mat;\n    out.tint = vertex_tint(color);\n    return out;\n",
		"    out.mat_id = insts[iid].mat;\n    out.tint = vertex_tint(color);\n"+velSkinVertexWGSL+"    return out;\n")
	// The fragment stage: the picture's colour as it was, and the motion.
	sub(1, "@fragment\nfn fs(in : FSIn) -> @location(0) vec4f {", "fn fs_color(in : FSIn) -> vec4f {")
	return src + velFragmentWGSL, err
}

const (
	velDeclWGSL = `
// Motion vectors (velocity.go): where each instance was a frame ago, and
// the two cameras without the jitter.
struct PrevInst { r0 : vec4f, r1 : vec4f, r2 : vec4f }
struct VelFrame { now_vp : mat4x4f, prev_vp : mat4x4f }
@group(0) @binding(17) var<storage, read> prev_insts : array<PrevInst>;
@group(0) @binding(18) var<uniform> vel_frame : VelFrame;
fn prev_model(i : PrevInst) -> mat4x4f {
    return mat4x4f(vec4f(i.r0.x, i.r1.x, i.r2.x, 0.0), vec4f(i.r0.y, i.r1.y, i.r2.y, 0.0),
                   vec4f(i.r0.z, i.r1.z, i.r2.z, 0.0), vec4f(i.r0.w, i.r1.w, i.r2.w, 1.0));
}
// A vertex's clip position a frame ago, from its place in the world then;
// w is 0 for an instance whose place then is not known.
fn prev_clip(pworld : vec4f, user : u32) -> vec4f {
    let c = vel_frame.prev_vp * pworld;
    if ((user & 0x80000000u) != 0u) { return vec4f(c.xyz, 0.0); }
    return c;
}
`
	velSkinDeclWGSL = `@group(2) @binding(1) var<storage, read> prev_palette : array<mat4x4f>;
fn skin_matrix_prev(base : u32, j : vec4<u32>, w : vec4f) -> mat4x4f {
    return prev_palette[base + j.x] * w.x + prev_palette[base + j.y] * w.y +
           prev_palette[base + j.z] * w.z + prev_palette[base + j.w] * w.w;
}
`
	// The same expressions as the position itself, so that a thing that
	// has not moved under a camera that has not moved comes out at exactly
	// the same place, and its motion exactly zero. A sea's waves are left
	// out of its motion: the displacement of now is given to then too.
	velVertexWGSL = `    var pworld = prev_model(prev_insts[iid]) * vec4f(pos, 1.0);
    if (sea) {
        pworld = vec4f(pworld.xyz + sea_sum(flat + mats[mid].p3.xy, uv.x, mats[mid]).d, 1.0);
    }
    out.clip_now = vel_frame.now_vp * world;
    out.clip_prev = prev_clip(pworld, insts[iid].user);
`
	velSkinVertexWGSL = `    var sp = s;
    let pose = insts[iid].user & 0x7fffffffu;
    if (pose != 0u) { sp = skin_matrix_prev(pose - 1u, joints, weights); }
    let pworld = prev_model(prev_insts[iid]) * vec4f((sp * vec4f(pos, 1.0)).xyz, 1.0);
    out.clip_now = vel_frame.now_vp * world;
    out.clip_prev = prev_clip(pworld, insts[iid].user);
`
	velFragmentWGSL = `
struct FSOut {
    @location(0) color : vec4f,
    @location(1) motion : vec4f,
}
// The picture's colour, and how far the pixel's point moved across the
// screen since the frame before: in uv (x right, y down), or 200 in x where
// that is not known (velUnknown).
@fragment
fn fs(in : FSIn) -> FSOut {
    var o : FSOut;
    o.color = fs_color(in);
    o.motion = vec4f(200.0, 0.0, 0.0, 0.0);
    if (in.clip_prev.w > 1e-6 && in.clip_now.w > 1e-6) {
        let d = in.clip_now.xy / in.clip_now.w - in.clip_prev.xy / in.clip_prev.w;
        o.motion = vec4f(clamp(vec2f(d.x * 0.5, -d.y * 0.5), vec2f(-8.0), vec2f(8.0)), 0.0, 0.0);
    }
    return o;
}
`
)
