package render

// GPU skeletal skinning (DESIGN.md §9).
//
// The CPU path (skin.go) deforms every vertex of a skinned mesh on the CPU
// and re-uploads the whole vertex buffer each time the pose moves: ~19k
// Vertex3D, 0.9-2.7 MB per skinned item per FRAME. Eighteen soldiers
// cost 49 MB/frame of Queue.WriteBuffer traffic, which is the single
// largest cost in that scene.
//
// GPU skinning moves the deformation into the vertex stage. What travels
// per frame is then the JOINT PALETTE alone — 51 joints x 64 B = 3 KB per
// actor — and the vertex buffers are uploaded once, at load.
//
// The shape of it:
//
//   - The bind-pose Vertex3D buffer is untouched and still lives in vertex
//     slot 0, so static meshes and every existing pipeline are unaffected.
//   - Per-vertex joint indices (uint16x4) and weights (float32x4) go into a
//     SECOND vertex buffer (slot 1, locations 4 and 5), built once per
//     skinned primitive.
//   - The palettes (array<mat4x4f>, one matrix per joint) of every skinned
//     draw of a frame lie back to back in ONE storage buffer the renderer
//     owns (framePalettes), written once at Render and bound once per
//     pipeline family in its OWN bind group (group 2); each draw carries
//     the index of its first matrix.
//   - Each shader family gains skinned vertex entry points; the pipelines
//     are built lazily on first use and cached, like the material variants.
//
// The shadow pass gets its own small modules (skinShadowWGSL) rather than a
// third entry point in the big ones: a depth-only pipeline has no fragment
// stage, so the texture group would be an empty hole in its auto-derived
// pipeline layout. A standalone module numbers the palette group 1 and
// leaves no gap.
//
// Package switch: GPUSkinning (default on). GFX_CPU_SKIN=1 forces the old
// CPU path for A/B comparison.

import (
	"math"
	"os"
	"slices"
	"sync/atomic"
	"unsafe"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// GPUSkinning selects the skinning path. True (the default) skins in the
// vertex shader and uploads only joint palettes; false deforms vertices on
// the CPU and re-uploads them, which is what every release up to now did.
// Set GFX_CPU_SKIN=1 in the environment to force the CPU path without
// touching code — the A/B switch for comparing the two.
//
// A Model reads it the first time it is drawn and keeps that answer for
// its lifetime (the two paths own different GPU resources), so flip it
// before building the models it should apply to.
var GPUSkinning = os.Getenv("GFX_CPU_SKIN") == ""

// skinAttr is one vertex's skinning data — the whole of vertex slot 1.
// 24 bytes: four joint indices then four weights.
type skinAttr struct {
	J [4]uint16
	W [4]float32
}

// skinAttrLayout is slot 1's vertex layout. Locations 4 and 5 sit above
// the tangent's (3), so the same numbering works for both shader families;
// Vertex3D's colour is at 6, above these.
func skinAttrLayout() gpu.VertexLayout {
	return gpu.VertexLayout{
		Stride: int(unsafe.Sizeof(skinAttr{})),
		Attrs: []gpu.VertexAttr{
			{Format: gpu.VertexUint16x4, Offset: 0, Location: 4},
			{Format: gpu.VertexFloat32x4, Offset: 8, Location: 5},
		},
	}
}

// skinVertexLayouts is a skinned pipeline's vertex state: the ordinary
// Vertex3D buffer in slot 0 plus the joint/weight buffer in slot 1.
func skinVertexLayouts(attrs int) []gpu.VertexLayout {
	return append(vertexLayout3D(attrs), skinAttrLayout())
}

// newSkinAttrBuffer uploads a primitive's joint/weight streams as the
// slot-1 vertex buffer. Weights are passed through EXACTLY as the CPU path
// reads them (no renormalisation), so the two paths agree pixel for pixel
// on any asset, well-formed or not.
func (r *Renderer3D) newSkinAttrBuffer(joints [][4]uint16, weights [][4]float32) *gpu.Buffer {
	n := len(joints)
	if n == 0 || len(weights) < n {
		return nil
	}
	a := make([]skinAttr, n)
	for i := range a {
		a[i] = skinAttr{J: joints[i], W: weights[i]}
	}
	size := n * int(unsafe.Sizeof(skinAttr{}))
	b := r.device.CreateBuffer(gpu.BufferVertex|gpu.BufferCopyDst, size)
	r.queue.WriteBuffer(b, 0, unsafe.Slice((*byte)(unsafe.Pointer(&a[0])), size))
	return b
}

// ---- joint palettes --------------------------------------------------------

// palette slots: which pipeline family a group-2 (or group-1, in the
// shadow modules) bind group was derived from. Bind groups are not shared
// between pipeline families — an auto-derived layout is only guaranteed
// compatible with the pipeline it came from — so the palette buffer keeps a
// small array of bind groups, built on demand.
const (
	palLegacy       = iota // legacy Draw*/DrawTinted main pass
	palLegacyShadow        // legacy shadow pass
	palMatShadow           // material shadow pass
	palMat                 // material main pass: palMat + variant
	palSlots        = palMat + matVariants
)

// palStamps numbers the frames of every renderer (Begin takes one), so
// that a palette knows whether its place in a frame's buffer is this
// frame's and this renderer's.
var palStamps atomic.Uint64

// framePalettes is the renderer's one joint-palette buffer: every skinned
// draw's matrices of the frame back to back, written once at Render, and
// one bind group per pipeline family. A skinned draw carries the index of
// its first matrix: a material draw in its instance record (matInst.palette), a legacy draw (whose
// record has no spare member) in bases, an array<u32> beside the palette
// that the vertex stage reads by instance index.
//
// What is written is only what changed: a frame whose palettes all lie
// where the buffer already holds them, in the pose it holds, uploads
// nothing (a crowd standing still costs no palette traffic).
type framePalettes struct {
	stamp uint64      // this frame (palStamps)
	live  uint64      // the frame whose layout buf holds
	data  []core.Mat4 // the frame's palettes
	dirty bool        // data differs from what buf holds
	// seen finds a palette already in data by its paletteKey: models in one
	// pose (instances of a model standing as it stands) share one copy.
	seen map[uint64]int32
	buf  *gpu.Buffer // array<mat4x4f>; grows by doubling, never shrinks

	bases   []uint32    // per legacy draw item (up to the last skinned one), its first matrix
	baseBuf *gpu.Buffer // array<u32>

	// The frame before, for the motion vectors (velocity.go): its palettes
	// as they lay (prev, of the frame prevStamp), and the buffer a frame
	// that writes motion binds beside buf. It is written only when a frame
	// asks, and then only when it does not hold these matrices already
	// (prevHeld).
	prev      []core.Mat4
	prevStamp uint64
	prevBuf   *gpu.Buffer
	prevHeld  []core.Mat4
	prevBytes int // what the frame wrote of them

	bind [palSlots]*gpu.BindGroup

	// own (tests only) is the path before the shared buffer: every palette
	// in a storage buffer of its own with its own bind groups, written when
	// its pose moves, and every draw's first matrix 0.
	own bool
}

// skinPalette is one skin's joint palette: the matrices of the model's
// current pose, and where they lie in the frame's buffer.
type skinPalette struct {
	mats []core.Mat4
	rev  uint64 // counts the poses (Model.applyPose)

	stamp uint64 // the frame base belongs to
	base  int    // first matrix in that frame's buffer

	// Where the renderer's buffer last held this palette, and in which
	// pose: the same place in the same pose the frame after needs no write.
	liveStamp, liveRev uint64
	liveBase           int

	// For the motion vectors: the last frame it was staged in and its place
	// there (now), and the same of the time before (was). A draw whose
	// palette's was is the frame before reads its old pose at wasBase of
	// the previous palettes.
	nowStamp, wasStamp uint64
	nowBase, wasBase   int

	// The path before the shared buffer (framePalettes.own).
	buf      *gpu.Buffer
	joints   int
	bufRev   uint64
	bind     [palSlots]*gpu.BindGroup
	bindBase *gpu.Buffer // the bases buffer the legacy groups were built with
}

// beginPalettes starts a frame's palettes (Begin).
func (r *Renderer3D) beginPalettes() {
	f := &r.pal
	f.prev, f.data = f.data, f.prev[:0] // the frame before, as it lay
	f.prevStamp = f.stamp
	f.stamp = palStamps.Add(1)
	f.bases = f.bases[:0]
	clear(f.seen)
}

// stagePalette gives a palette its place in the frame's buffer, once per
// frame and pose: a model drawn again in the pose it was drawn in keeps the
// place it has, and one in a pose the frame already holds takes that copy's.
func (r *Renderer3D) stagePalette(p *skinPalette) {
	f := &r.pal
	n := len(p.mats)
	if n == 0 {
		return
	}
	if f.own {
		if p.buf == nil || p.joints < n {
			p.release()
			p.buf = r.device.CreateBuffer(gpu.BufferStorage|gpu.BufferCopyDst, n*int(unsafe.Sizeof(core.Mat4{})))
			p.joints, p.bufRev = n, 0
		}
		if p.bufRev != p.rev {
			r.queue.WriteBuffer(p.buf, 0, mat4Bytes(p.mats))
			p.bufRev = p.rev
		}
		p.base, p.stamp, p.liveStamp = 0, 0, 0
		return
	}
	if p.stamp == f.stamp {
		return
	}
	p.stamp = f.stamp
	key := paletteKey(p.mats)
	if b, ok := f.seen[key]; ok && samePalette(f.data, int(b), p.mats) {
		p.base = int(b)
		p.staged(f.stamp)
		return
	}
	base := len(f.data)
	f.data = append(f.data, p.mats...)
	if p.liveStamp != f.live || p.liveBase != base || p.liveRev != p.rev {
		f.dirty = true
	}
	p.base, p.liveBase, p.liveStamp, p.liveRev = base, base, f.stamp, p.rev
	p.staged(f.stamp)
	if f.seen == nil {
		f.seen = map[uint64]int32{}
	}
	f.seen[key] = int32(base)
}

// staged notes the palette's place in the frame, and keeps the place it
// had the last time it was staged: its pose a frame ago, when that was the
// frame before.
func (p *skinPalette) staged(stamp uint64) {
	if p.nowStamp != stamp {
		p.wasStamp, p.wasBase = p.nowStamp, p.nowBase
	}
	p.nowStamp, p.nowBase = stamp, p.base
}

// uploadPrevPalettes makes sure the buffer of the frame before's palettes
// exists and holds them (Render, in a frame that writes motion vectors).
func (r *Renderer3D) uploadPrevPalettes() {
	f := &r.pal
	f.prevBytes = 0
	need := max(len(f.prev), 1) * int(unsafe.Sizeof(core.Mat4{}))
	if f.prevBuf == nil || f.prevBuf.Size() < need {
		size := max(need, 16*1024)
		if f.prevBuf != nil {
			size = max(need, 2*f.prevBuf.Size())
		}
		rel(f.prevBuf)
		f.prevBuf = r.device.CreateBuffer(gpu.BufferStorage|gpu.BufferCopyDst, size)
		f.prevHeld = f.prevHeld[:0]
		f.releaseBinds()
	}
	if n := len(f.prev); n > 0 && (len(f.prevHeld) < n || !slices.Equal(f.prevHeld[:n], f.prev)) {
		r.queue.WriteBuffer(f.prevBuf, 0, mat4Bytes(f.prev))
		f.prevHeld = append(f.prevHeld[:0], f.prev...)
		f.prevBytes = n * int(unsafe.Sizeof(core.Mat4{}))
	}
}

// paletteKey hashes a palette's first, middle and last matrices: enough to
// tell poses apart nearly always, and a fraction of the palette to read.
// Equal keys are only a hint (samePalette decides).
func paletteKey(mats []core.Mat4) uint64 {
	h := uint64(len(mats)) * 0x9e3779b97f4a7c15
	for _, i := range [3]int{0, len(mats) / 2, len(mats) - 1} {
		for _, v := range &mats[i] {
			h = (h ^ uint64(math.Float32bits(v))) * 0x100000001b3
		}
	}
	return h
}

// samePalette reports whether data holds mats at base.
func samePalette(data []core.Mat4, base int, mats []core.Mat4) bool {
	if base < 0 || base+len(mats) > len(data) {
		return false
	}
	for i := range mats {
		if data[base+i] != mats[i] {
			return false
		}
	}
	return true
}

// skinBase records a legacy skinned draw's first matrix against its item
// index (the instance index its draw is given).
func (f *framePalettes) skinBase(item int, p *skinPalette) {
	for len(f.bases) < item {
		f.bases = append(f.bases, 0)
	}
	f.bases = append(f.bases, uint32(p.base))
}

func mat4Bytes(m []core.Mat4) []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(&m[0])), len(m)*int(unsafe.Sizeof(core.Mat4{})))
}

// uploadPalettes writes the frame's palettes and the legacy draws' bases
// (Render, before any pass): one write each at most. Either buffer grows by
// doubling, here and nowhere else, so neither changes under a frame's
// passes; the bind groups that held the old one are rebuilt on demand.
func (r *Renderer3D) uploadPalettes() {
	f := &r.pal
	if n := len(f.bases) * 4; n > 0 {
		if f.baseBuf == nil || f.baseBuf.Size() < n {
			size := max(n, 1024)
			if f.baseBuf != nil {
				size = max(n, 2*f.baseBuf.Size())
			}
			rel(f.baseBuf)
			f.baseBuf = r.device.CreateBuffer(gpu.BufferStorage|gpu.BufferCopyDst, size)
			f.releaseBinds()
		}
		r.queue.WriteBuffer(f.baseBuf, 0, unsafe.Slice((*byte)(unsafe.Pointer(&f.bases[0])), n))
	}
	if len(f.data) == 0 {
		return
	}
	data := mat4Bytes(f.data)
	if f.buf == nil || f.buf.Size() < len(data) {
		size := max(len(data), 16*1024)
		if f.buf != nil {
			size = max(len(data), 2*f.buf.Size())
		}
		rel(f.buf)
		f.buf = r.device.CreateBuffer(gpu.BufferStorage|gpu.BufferCopyDst, size)
		f.releaseBinds()
		f.dirty = true
	}
	if f.dirty {
		r.queue.WriteBuffer(f.buf, 0, data)
		f.dirty = false
	}
	f.live = f.stamp
}

// paletteGroup returns the bind group that exposes a skinned draw's palette
// to one pipeline family: the frame's, whichever palette the draw reads.
func (r *Renderer3D) paletteGroup(p *skinPalette, slot int, layout *gpu.BindGroupLayout) *gpu.BindGroup {
	f := &r.pal
	if f.own {
		if p.bindBase != f.baseBuf {
			p.releaseBinds()
			p.bindBase = f.baseBuf
		}
		if p.bind[slot] == nil {
			p.bind[slot] = r.newPaletteGroup(slot, layout, p.buf)
		}
		return p.bind[slot]
	}
	if f.bind[slot] == nil {
		f.bind[slot] = r.newPaletteGroup(slot, layout, f.buf)
	}
	return f.bind[slot]
}

// newPaletteGroup builds a palette bind group: the matrices, and for the
// legacy pipelines the draws' bases, for the material pipelines that write
// motion vectors the matrices of the frame before.
func (r *Renderer3D) newPaletteGroup(slot int, layout *gpu.BindGroupLayout, buf *gpu.Buffer) *gpu.BindGroup {
	if slot == palLegacy || slot == palLegacyShadow {
		return r.device.CreateBindGroup(layout,
			gpu.BindGroupEntry{Binding: 0, Buffer: buf},
			gpu.BindGroupEntry{Binding: 1, Buffer: r.pal.baseBuf})
	}
	if slot >= palMat && (slot-palMat)&matVelBit != 0 {
		prev := r.pal.prevBuf
		if r.pal.own || prev == nil {
			prev = buf // no draw is told of an older pose (velPrepare)
		}
		return r.device.CreateBindGroup(layout,
			gpu.BindGroupEntry{Binding: 0, Buffer: buf},
			gpu.BindGroupEntry{Binding: 1, Buffer: prev})
	}
	return r.device.CreateBindGroup(layout, gpu.BindGroupEntry{Binding: 0, Buffer: buf})
}

func (f *framePalettes) releaseBinds() {
	for i := range f.bind {
		rel(f.bind[i])
		f.bind[i] = nil
	}
}

func (f *framePalettes) release() {
	f.releaseBinds()
	rel(f.buf)
	rel(f.baseBuf)
	rel(f.prevBuf)
	f.buf, f.baseBuf, f.prevBuf, f.live = nil, nil, nil, 0
}

func (p *skinPalette) releaseBinds() {
	for i := range p.bind {
		if p.bind[i] != nil {
			p.bind[i].Release()
			p.bind[i] = nil
		}
	}
}

func (p *skinPalette) release() {
	p.releaseBinds()
	if p.buf != nil {
		p.buf.Release()
		p.buf = nil
	}
	p.joints = 0
}

// ---- WGSL ------------------------------------------------------------------

// skinCommonWGSL is the palette binding and the blend itself, shared by
// both main-pass shader families (group 2, so groups 0 and 1 keep their
// meaning). Linear blend skinning: sum the four joint MATRICES by weight
// and apply the result once — exactly what skinVertices does on the CPU,
// including its behaviour on a degenerate all-zero weight quad (a zero
// matrix, i.e. the vertex collapses to the origin).
const skinCommonWGSL = `
@group(2) @binding(0) var<storage, read> palette : array<mat4x4f>;

// base: the draw's first matrix in the frame's palette buffer.
fn skin_matrix(base : u32, j : vec4<u32>, w : vec4f) -> mat4x4f {
    return palette[base + j.x] * w.x + palette[base + j.y] * w.y +
           palette[base + j.z] * w.z + palette[base + j.w] * w.w;
}

// Match the CPU path, which normalizes the deformed normal per vertex
// (before interpolation) and leaves a zero vector alone.
fn skin_dir(v : vec3f) -> vec3f {
    let l = length(v);
    if (l > 0.0) {
        return v / l;
    }
    return v;
}
`

// skinShadowWGSL builds the standalone depth-only skinning module for one
// shader family. draws is the WGSL for that family's per-draw struct (the
// array stride must match), decl what else the family binds beside the
// palette, model the expression for the draw's model matrix and base the
// one for its first matrix in the palette.
func skinShadowWGSL(draws, decl, model, base string) string {
	return frameWGSL + draws + `
@group(0) @binding(0) var<storage, read> frame : Frame;
@group(0) @binding(1) var<storage, read> draws : array<Draw>;
@group(1) @binding(0) var<storage, read> palette : array<mat4x4f>;
` + decl + `
fn skin_matrix(base : u32, j : vec4<u32>, w : vec4f) -> mat4x4f {
    return palette[base + j.x] * w.x + palette[base + j.y] * w.y +
           palette[base + j.z] * w.z + palette[base + j.w] * w.w;
}

@vertex
fn vs_shadow_skin(@location(0) pos : vec3f,
                  @location(4) joints : vec4<u32>, @location(5) weights : vec4f,
                  @builtin(instance_index) iid : u32) -> @builtin(position) vec4f {
    let s = skin_matrix(` + base + `, joints, weights);
    let local = (s * vec4f(pos, 1.0)).xyz;
    return frame.light_vp * (` + model + ` * vec4f(local, 1.0));
}
`
}

// Where each family's skinned vertex stage finds its draw's first matrix:
// the legacy one in the bases array beside the palette (skinBasesWGSL, with
// the palette's group number before it), the material one in its instance
// record (MInst.palette); and where each finds its model matrix.
const (
	skinBasesWGSL  = `@binding(1) var<storage, read> skin_base : array<u32>;`
	legacySkinBase = `skin_base[iid]`
	matSkinBase    = `insts[iid].palette`
	legacyModel    = `draws[iid].model`
	matShadowModel = `inst_model(draws[iid])`
	matShadowBase  = `draws[iid].palette`
)

// The two per-draw record shapes, as the shadow modules see them: the
// legacy record, of which only the model matrix is read (the rest is there
// so the array stride is right), and the material family's instance record
// (MInst in matshader.go) with the function that makes its matrix.
const (
	legacyDrawWGSL = `
struct Draw {
    model : mat4x4f,
    color : vec4f,
    params : vec4f,
}
`
	matDrawWGSL = `
struct Draw {
    r0 : vec4f,
    r1 : vec4f,
    r2 : vec4f,
    mat : u32,
    palette : u32,
    tint : u32,
    user : u32,
}
fn inst_model(i : Draw) -> mat4x4f {
    return mat4x4f(vec4f(i.r0.x, i.r1.x, i.r2.x, 0.0), vec4f(i.r0.y, i.r1.y, i.r2.y, 0.0),
                   vec4f(i.r0.z, i.r1.z, i.r2.z, 0.0), vec4f(i.r0.w, i.r1.w, i.r2.w, 1.0));
}
`
)

// skinShadowVertexLayouts: the depth-only skinned pipelines read position
// from slot 0 and the joint data from slot 1. Slot 0 still declares the
// full Vertex3D stride — only the attributes it uses are listed.
func skinShadowVertexLayouts() []gpu.VertexLayout {
	return []gpu.VertexLayout{
		{Stride: int(unsafe.Sizeof(Vertex3D{})), Attrs: []gpu.VertexAttr{
			{Format: gpu.VertexFloat32x3, Offset: 0, Location: 0},
		}},
		skinAttrLayout(),
	}
}

// ---- lazy pipelines --------------------------------------------------------

// ensureLegacySkin builds (once) the skinned twins of the legacy PBR
// pipeline and its shadow pipeline. Returns false when the device refuses
// them, which makes the caller fall back to CPU skinning.
func (r *Renderer3D) ensureLegacySkin() bool {
	if r.skinFailed {
		return false
	}
	if r.skinPL != nil {
		return true
	}
	mod, err := shaderModule(r.device, "renderer3d", shader3D) // the base pass's own (post_cache.go)
	if err != nil {
		r.skinFailed = true
		return false
	}
	pl, err := r.device.CreateRenderPipeline(&gpu.RenderPipelineDesc{
		Shader: mod, VertexEntry: "vs_skin", FragmentEntry: "fs",
		Format: r.format, DepthTest: true, CullBack: true,
		VertexLayouts: skinVertexLayouts(3),
	})
	if err != nil {
		r.skinFailed = true
		return false
	}
	smod, err := shaderModule(r.device, "renderer3d-skin-shadow", skinShadowWGSL(legacyDrawWGSL, "@group(1) "+skinBasesWGSL, legacyModel, legacySkinBase))
	if err != nil {
		pl.Release()
		r.skinFailed = true
		return false
	}
	spl, err := r.device.CreateRenderPipeline(&gpu.RenderPipelineDesc{
		Shader: smod, VertexEntry: "vs_shadow_skin",
		DepthTest: true, CullBack: true,
		VertexLayouts: skinShadowVertexLayouts(),
	})
	if err != nil {
		pl.Release()
		r.skinFailed = true
		return false
	}
	pipeBuilds.pipelines.Add(2)
	r.skinPL, r.skinShadowPL = pl, spl
	r.notePipeline("base", matVariant(false, false, true)) // warm.go
	r.skinLayout = pl.BindGroupLayout(0)
	r.skinTexLayout = pl.BindGroupLayout(1)
	r.skinPalLayout = pl.BindGroupLayout(2)
	r.skinShLayout = spl.BindGroupLayout(0)
	r.skinShPalLayout = spl.BindGroupLayout(1)
	r.rebuildSkinBinds()
	return true
}

// rebuildSkinBinds (re)creates the skinned pipelines' group-0 bind groups.
// Called when they are built and whenever the draw buffer they point at is
// reallocated.
func (r *Renderer3D) rebuildSkinBinds() {
	if r.skinPL == nil {
		return
	}
	rel(r.skinBind)
	rel(r.skinShadowBind)
	r.skinBind = r.device.CreateBindGroup(r.skinLayout,
		gpu.BindGroupEntry{Binding: 0, Buffer: r.frame},
		gpu.BindGroupEntry{Binding: 1, Buffer: r.draws},
		gpu.BindGroupEntry{Binding: 2, Sampler: r.shadowSampler},
		gpu.BindGroupEntry{Binding: 3, TextureView: r.shadowView},
		gpu.BindGroupEntry{Binding: 4, TextureView: r.cloudShadowView()},
	)
	r.skinShadowBind = r.device.CreateBindGroup(r.skinShLayout,
		gpu.BindGroupEntry{Binding: 0, Buffer: r.frame},
		gpu.BindGroupEntry{Binding: 1, Buffer: r.draws},
	)
}

// skinImageBind is an Image3D's group-1 bind group for the skinned legacy
// pipeline (whose auto-derived layout is its own object). Built on demand
// and cached on the image.
func (r *Renderer3D) skinImageBind(img *Image3D) *gpu.BindGroup {
	if img.sbind == nil {
		samp := r.sampler
		if img.levels > 1 {
			samp = r.mipSampler
		}
		img.sbind = r.device.CreateBindGroup(r.skinTexLayout,
			gpu.BindGroupEntry{Binding: 0, Sampler: samp},
			gpu.BindGroupEntry{Binding: 1, TextureView: img.view},
		)
	}
	return img.sbind
}

// ensureMatSkin builds (once) the skinned material pipeline for one
// blend/double-sided variant, plus the shared material shadow-skin
// pipeline. Returns false on failure (caller falls back to CPU skinning).
func (r *Renderer3D) ensureMatSkin(variant int) bool {
	if r.skinFailed {
		return false
	}
	if r.matPL[variant] != nil && r.matSkinShadowPL != nil {
		return true
	}
	if !r.ensureMatVariant(variant) {
		r.skinFailed = true
		return false
	}
	if r.matSkinShadowPL == nil {
		mod, err := shaderModule(r.device, "renderer3d-material-skin-shadow", skinShadowWGSL(matDrawWGSL, "", matShadowModel, matShadowBase))
		if err != nil {
			r.skinFailed = true
			return false
		}
		pl, err := r.device.CreateRenderPipeline(&gpu.RenderPipelineDesc{
			Shader: mod, VertexEntry: "vs_shadow_skin",
			DepthTest: true, CullBack: true,
			VertexLayouts: skinShadowVertexLayouts(),
		})
		if err != nil {
			r.skinFailed = true
			return false
		}
		pipeBuilds.pipelines.Add(1)
		r.matSkinShadowPL = pl
		r.matSkinShLayout = pl.BindGroupLayout(0)
		r.matSkinShPalLayout = pl.BindGroupLayout(1)
		r.rebuildMatSkinShadowBind()
	}
	return true
}

// ensureMatVariant builds (once) the material pipeline of a variant that
// is not built with the renderer: a skinned one, or one that writes motion
// vectors beside the colour (matVelBit, velocity.go). False: the device
// refused it.
func (r *Renderer3D) ensureMatVariant(variant int) bool {
	if r.matPL[variant] != nil {
		return true
	}
	// The material shader's one module on this device (post_cache.go): the
	// static variants compiled it, and every skinned variant is another
	// pipeline of it. The variants that write motion share a second one.
	label, src := "renderer3d-material", shaderMaterial
	desc := gpu.RenderPipelineDesc{
		VertexEntry: "vs", FragmentEntry: "fs",
		Format: r.format, DepthTest: true,
		CullBack:      variant&1 == 0,
		AlphaBlend:    variant&2 != 0,
		VertexLayouts: vertexLayout3D(5),
	}
	if variant&matSkinBit != 0 {
		desc.VertexEntry, desc.VertexLayouts = "vs_skin", skinVertexLayouts(5)
	}
	if variant&matVelBit != 0 {
		label, src = "renderer3d-material-velocity", shaderMaterialVelocity()
		desc.ExtraFormats = []gpu.TextureFormat{velFormat}
		// A blended surface (glass, water) shows what is behind it too:
		// it leaves that surface's motion in the target (velocity.go).
		desc.ExtraKeep = variant&2 != 0
		r.velBuffers() // its group 0 binds them
	}
	mod, err := shaderModule(r.device, label, src)
	if err != nil {
		return false
	}
	desc.Shader = mod
	pl, err := r.device.CreateRenderPipeline(&desc)
	if err != nil {
		return false
	}
	pipeBuilds.pipelines.Add(1)
	r.matPL[variant] = pl
	r.matLayout[variant] = pl.BindGroupLayout(0)
	r.matTexLayout[variant] = pl.BindGroupLayout(1)
	if variant&matSkinBit != 0 {
		r.matPalLayout[variant] = pl.BindGroupLayout(2)
	}
	r.matBind[variant] = r.device.CreateBindGroup(r.matLayout[variant], r.matFrameEntries(variant)...)
	r.notePipeline("material", variant) // warm.go
	return true
}

func (r *Renderer3D) rebuildMatSkinShadowBind() {
	if r.matSkinShadowPL == nil {
		return
	}
	rel(r.matSkinShadowBind)
	r.matSkinShadowBind = r.device.CreateBindGroup(r.matSkinShLayout,
		gpu.BindGroupEntry{Binding: 0, Buffer: r.frame},
		gpu.BindGroupEntry{Binding: 1, Buffer: r.minstBuf},
	)
}

// releaseSkin frees everything the skinned pipelines own.
func (r *Renderer3D) releaseSkin() {
	rel(r.skinBind)
	rel(r.skinShadowBind)
	rel(r.skinLayout)
	rel(r.skinTexLayout)
	rel(r.skinPalLayout)
	rel(r.skinShLayout)
	rel(r.skinShPalLayout)
	rel(r.skinPL)
	rel(r.skinShadowPL)
	rel(r.matSkinShadowBind)
	r.sc.releaseBinds() // the spots' passes' (shadowskin.go)
	rel(r.matSkinShLayout)
	rel(r.matSkinShPalLayout)
	rel(r.matSkinShadowPL)
	for v := range matVariants {
		rel(r.matPalLayout[v])
	}
	r.pal.release()
}
