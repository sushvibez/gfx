package render

import (
	"unsafe"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// Skinned casters in the depth passes' signatures, and in the spot lights'
// passes.
//
// A caster skinned on the GPU is placed by its joint palette, so its
// signature (shadowcache.go) holds the palette: the matrices the frame's
// palette buffer holds for the draw, which are the ones its vertex stage
// reads. A figure that stands as it stood hashes the same and its passes
// are left out; one whose pose or place changed redraws the passes it is
// in. Which those are comes from its posed bounds (meshPick.posedBounds:
// each joint's vertices' box carried by that joint), tested against each
// light's volume as an unskinned draw's bounds are: a figure walking under
// one lamp leaves the other lamps' maps, and the sun's when it is outside
// the sun's volume, as they are.
//
// The spot lights' passes draw the skinned material casters too (before
// this the sun's pass alone did): the material family's skinned depth
// pipeline with the spot's own frame block as group 0. The sky map's pass
// still leaves them out, as do the plain Draw* path's skinned draws in
// every pass but the sun's (no plain draw is in a spot's map).
//
// A model skinned on the CPU has no palette here: its vertices are
// rewritten when its pose moves, which its mesh's version says.

// shadowSkin is what the skinned casters keep in the shadow cache.
type shadowSkin struct {
	// The palette hashed last in this shadowSignatures, and its place in
	// the frame's buffer (the primitives of one model follow each other and
	// share it; a model drawn twice in two poses has two places).
	palOf   *skinPalette
	palBase int
	palSig  uint64

	// Group 0 of the skinned depth pipeline for each spot's pass: the
	// spot's frame block and the instance buffer, made on first use and
	// again when that buffer is another (bindInst: the one they hold).
	binds    [MaxSpotShadows]*gpu.BindGroup
	bindInst *gpu.Buffer
}

// sigPalette is the hash of the joint matrices pal, the frame's copy of
// p's at base.
func (sc *shadowCache) sigPalette(p *skinPalette, base int, pal []core.Mat4) uint64 {
	if sc.palOf == p && sc.palBase == base {
		return sc.palSig
	}
	h := uint64(len(pal))<<1 | 1
	if len(pal) > 0 {
		h = sigFloats(h, unsafe.Slice((*float32)(unsafe.Pointer(&pal[0])), len(pal)*len(pal[0])))
	}
	sc.palOf, sc.palBase, sc.palSig = p, base, h
	return h
}

// sigLegacyPalette is the palette hash of the plain path's skinned draw at
// item index i.
func (r *Renderer3D) sigLegacyPalette(i int, p *skinPalette) uint64 {
	base := p.base
	if i < len(r.pal.bases) {
		base = int(r.pal.bases[i])
	}
	return r.sc.sigPalette(p, base, r.pickPalette(p, base))
}

// sigSkinned is a skinned material item's content hash and the passes it
// is out of: the sky map's always, the sun's and each spot's when its posed
// bounds lie outside the light's volume. A mesh whose joints are not known
// vertex by vertex has no such bounds and is in the sun's and every spot's
// pass.
func (r *Renderer3D) sigSkinned(it *matItem) (h uint64, out uint8) {
	inst := &r.minst[it.base]
	pal := r.pickPalette(it.spal, int(inst.palette))
	mesh := shadowMesh(it.mesh, it.caster)
	h = sigMesh(0xd6e8feb86659fd93, mesh)
	h = sigMix(h, uint64(uint32(it.count))) // how many, not where (shadowcache.go)
	h = sigFloats(h, inst.rows[:])
	h = sigMix(h, r.sc.sigPalette(it.spal, int(inst.palette), pal))
	out = 1 << maskSky
	if len(pal) == 0 || len(mesh.verts) == 0 || len(mesh.joints) != len(mesh.verts) || len(mesh.weights) != len(mesh.verts) {
		return h, out
	}
	lo, hi := mesh.pickState().posedBounds(mesh, pal)
	model := inst.model()
	if outsideLight(&r.lastLightVP, lo, hi, &model) {
		out |= 1 << maskSun
	}
	for s := 0; s < r.spotShadows; s++ {
		if outsideLight(&r.lights.SpotVP[s], lo, hi, &model) {
			out |= 1 << (maskSpot + s)
		}
	}
	return h, out
}

// drawSkinnedShadows records the skinned opaque material draws into a spot
// light's depth pass (pass: its number), after the unskinned ones
// (drawMatShadows). The sky map's pass has none.
func (r *Renderer3D) drawSkinnedShadows(pass *gpu.RenderPass, mask int) {
	if mask < maskSpot || mask >= maskSpot+MaxSpotShadows || r.matSkinShadowPL == nil {
		return
	}
	bufs := boundBuffers{all: r.noStateFilter, plainIndex: r.noShadowIndex}
	var lastGroup *gpu.BindGroup
	begun := false
	for _, i := range r.order[:r.opaque] {
		it := &r.mitems[i]
		if it.spal == nil || r.sc.out[i]&(1<<mask) != 0 {
			continue
		}
		if !begun {
			begun = true
			pass.SetPipeline(r.matSkinShadowPL)
			pass.SetBindGroup(0, r.skinShadowBindOf(mask-maskSpot))
		}
		if g := r.paletteGroup(it.spal, palMatShadow, r.matSkinShPalLayout); g != lastGroup || r.noStateFilter {
			pass.SetBindGroup(1, g)
			lastGroup = g
		}
		bufs.skinAttrs(pass, it.sattrs)
		cm := shadowMesh(it.mesh, it.caster)
		bufs.depthMesh(pass, cm)
		pass.DrawIndexedInstanced(cm.indices, it.count, it.base)
	}
}

// skinShadowBindOf is group 0 of the skinned depth pipeline for a spot
// slot's pass.
func (r *Renderer3D) skinShadowBindOf(slot int) *gpu.BindGroup {
	sk := &r.sc.shadowSkin
	if sk.bindInst != r.minstBuf {
		sk.releaseBinds() // they hold an instance buffer that was replaced
		sk.bindInst = r.minstBuf
	}
	if sk.binds[slot] == nil {
		sk.binds[slot] = r.device.CreateBindGroup(r.matSkinShLayout,
			gpu.BindGroupEntry{Binding: 0, Buffer: r.spotFrames[slot]},
			gpu.BindGroupEntry{Binding: 1, Buffer: r.minstBuf},
		)
	}
	return sk.binds[slot]
}

func (sk *shadowSkin) releaseBinds() {
	for i := range sk.binds {
		rel(sk.binds[i])
		sk.binds[i] = nil
	}
	sk.bindInst = nil
}
