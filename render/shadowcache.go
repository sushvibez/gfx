package render

import (
	"math"
	"sync/atomic"

	"github.com/sushvibez/gfx/core"
)

// A depth map that cannot have changed is not drawn again.
//
// The renderer is immediate: every frame queues every draw anew, so
// whether a light's map is still good has to be found out, not declared.
// Before the depth passes Render works out a signature for each of them
// (the sun, each spot slot, the sky): a hash of everything its depth image
// is made from, which is the light's view-projection as the pass reads it
// (after texel snapping), the map's size, and for every draw that passes
// the pass's culling its mesh (which one, and how often its vertices have
// been rewritten; of a model with levels of detail the mesh of the level
// its shadow is cast from, so a change of that level redraws the passes it
// is in, once), how many instances it has and the model matrices its
// vertex stage reads for them, for a caster skinned on the GPU the joint
// matrices the frame holds for it (shadowskin.go), and for a masked caster
// its material's record and its base colour map (a sea is in no pass, and
// so in no signature). When that equals the signature of what the map
// holds, the pass is left out: it is not begun, so nothing clears the map,
// and the main pass reads the image the last drawn pass left.
//
// A signature says what is drawn into the map, not where the frame keeps
// it or in which order: a depth map is the nearest of its fragments, so it
// is the same for any order of the same draws, and a draw reads its
// matrices by content wherever they lie in the instance buffer. So a
// material draw's hash holds nothing of its place (its base in the
// instance buffer, its index among the items), and a pass's signature adds
// its material draws' hashes up (sigMatItems), which no order changes.
// A caster that appears, leaves or changes places in the frame's list
// therefore redraws the passes whose volume holds it and no other: one
// queued far outside every light's volume redraws nothing. (The plain
// Draw* items of the sun's pass are folded in their order, which only a
// plain draw coming or going changes, and each of those is in the pass.)
//
// The signature belongs to the map, not to a view: a renderer serving two
// cameras redraws the sun's map whenever the other camera's volume was the
// last one drawn into it. (Without a budget. Under one the pass can be put
// off, and views are not promised a turn at the map: shadowbudget.go.)
//
// A pass whose signature differs is dirty. Without a budget every dirty
// pass is drawn; with one (SetShadowBudget, shadowbudget.go) only so many
// a Render, and the rest keep the map they have for a bounded number of
// Renders more.
//
// It assumes what Render records is submitted: a caller that throws an
// encoder away after Render calls InvalidateShadows.

// shadowPasses numbers the depth passes as the masked pipeline's group 0
// is numbered: maskSun, maskSpot+slot, maskSky.
const shadowPasses = maskSky + 1

type shadowCache struct {
	sig   [shadowPasses]uint64 // of what each map holds
	valid [shadowPasses]bool   // sig describes the map
	draw  [shadowPasses]bool   // this Render draws the pass
	// item is each opaque material item's content hash this frame, and out
	// the passes whose volume it lies outside of (bit = pass number), both
	// indexed as mitems.
	item []uint64
	out  []uint8
	// How many passes were drawn, left out because their maps were good,
	// and put off by the budget since the renderer was made.
	drawn, skipped, deferred [shadowPasses]int

	// This Render's passes, as shadowSignatures found them (shadowWant):
	// which the frame has, the signature and the light's matrix each would
	// be drawn with, and how many draws it would record.
	used   [shadowPasses]bool
	want   [shadowPasses]uint64
	wantVP [shadowPasses]core.Mat4
	draws  [shadowPasses]int

	shadowBudget // the limit and what it keeps (shadowbudget.go)
	shadowSkin   // skinned casters (shadowskin.go)
}

// sigIDs numbers meshes and images for the signatures: a pointer would
// name a new mesh the same as a freed one whose address it was given.
var sigIDs atomic.Uint64

func (m *Mesh) sigID() uint64 {
	if m.sigid == 0 {
		m.sigid = sigIDs.Add(1)
	}
	return m.sigid
}

func (i *Image3D) sigID() uint64 {
	if i.sigid == 0 {
		i.sigid = sigIDs.Add(1)
	}
	return i.sigid
}

// sigMix folds one word into a signature (one to one in either argument).
func sigMix(h, v uint64) uint64 {
	h = (h ^ v) * 0xff51afd7ed558ccd
	return h ^ h>>32
}

// sigFloats folds floats into a signature by their bits, two to a word.
func sigFloats(h uint64, f []float32) uint64 {
	i := 0
	for ; i+1 < len(f); i += 2 {
		h = sigMix(h, uint64(math.Float32bits(f[i]))|uint64(math.Float32bits(f[i+1]))<<32)
	}
	if i < len(f) {
		h = sigMix(h, uint64(math.Float32bits(f[i])))
	}
	return h
}

// sigMesh folds in what a mesh gives a depth pass: which it is, how often
// its vertices were rewritten (CPU skinning, a dissolve) and which of its
// index buffers the pass takes.
func sigMesh(h uint64, m *Mesh) uint64 {
	v := uint64(m.version) << 1
	if m.shadowStale {
		v |= 1
	}
	return sigMix(sigMix(h, m.sigID()), v)
}

// InvalidateShadows makes the next Render draw every depth map again. A
// map that cannot have changed is otherwise left as it is; that takes the
// passes Render recorded to have run, so call this when an encoder Render
// wrote into is not submitted.
func (r *Renderer3D) InvalidateShadows() {
	r.sc.valid = [shadowPasses]bool{}
}

// shadowSignatures decides which depth passes this Render draws (sc.draw)
// and which material items each leaves out (sc.out); the passes' loops
// read both. Called once the draw order is known.
func (r *Renderer3D) shadowSignatures() {
	sc := &r.sc
	sc.used = [shadowPasses]bool{}
	sc.palOf = nil
	var order []int
	if len(r.mitems) > 0 {
		order = r.order[:r.opaque]
	}
	if cap(sc.item) < len(r.mitems) {
		sc.item = make([]uint64, len(r.mitems), 2*len(r.mitems))
		sc.out = make([]uint8, len(r.mitems), 2*len(r.mitems))
	}
	sc.item, sc.out = sc.item[:len(r.mitems)], sc.out[:len(r.mitems)]
	for _, i := range order {
		it := &r.mitems[i]
		sc.out[i] = 0
		if it.spal != nil {
			// Skinned on the GPU: its pose is in its hash, and the passes
			// its posed bounds lie outside of are marked here.
			sc.item[i], sc.out[i] = r.sigSkinned(it)
			continue
		}
		if it.noCast {
			// A sea casts nothing: out of every pass and every signature
			// (the depth-only vertex stage reads no material, so it could
			// not clip one away as it once did).
			sc.out[i] = 1<<shadowPasses - 1
			continue
		}
		h := sigMesh(0x9e3779b97f4a7c15, shadowMesh(it.mesh, it.caster))
		h = sigMix(h, uint64(uint32(it.count))) // how many, not where (see above)
		insts := r.minst[it.base : it.base+it.count]
		if it.mask {
			// The mask's fragment stage reads the material's colour, cutoff
			// and projection (its record: one for the whole draw), and the
			// base colour map.
			albedo := it.mat.Albedo
			if albedo == nil {
				albedo = r.white
			}
			h = sigMix(h, albedo.sigID()|1<<63)
			h = sigFloats(h, r.mmats[insts[0].mat][:])
		}
		// Depth: each instance's model matrix.
		for k := range insts {
			h = sigFloats(h, insts[k].rows[:])
		}
		sc.item[i] = h
	}

	// The sun: the legacy draws, unculled, then the material draws.
	h := r.sigPass(maskSun, r.shadowSize, &r.lastLightVP)
	n := 0
	for i := range r.items {
		it := &r.items[i]
		if it.lines {
			continue
		}
		h = sigMesh(h, shadowMesh(it.mesh, it.caster))
		h = sigFloats(h, it.model[:])
		if it.spal != nil {
			h = sigMix(h, r.sigLegacyPalette(i, it.spal))
		}
		n++
	}
	h, n = r.sigMatItems(h, n, order, maskSun, &r.lastLightVP)
	sc.shadowWant(maskSun, h, &r.lastLightVP, n)
	if len(r.mitems) > 0 { // the other maps are drawn from the material draws alone
		for s := 0; s < r.spotShadows; s++ {
			vp := &r.lights.SpotVP[s]
			h, n := r.sigMatItems(r.sigPass(maskSpot+s, spotShadowSize, vp), 0, order, maskSpot+s, vp)
			sc.shadowWant(maskSpot+s, h, vp, n)
		}
		if r.skyOn {
			h, n := r.sigMatItems(r.sigPass(maskSky, skyMapSize, &r.lastRainVP), 0, order, maskSky, &r.lastRainVP)
			sc.shadowWant(maskSky, h, &r.lastRainVP, n)
		}
	}
	sc.palOf = nil
	r.shadowDecide()
}

// outsidePass reports whether a material item casts nothing into the depth
// pass of the light whose view-projection is vp: a single draw by its
// mesh's bounds at its model, an instanced draw by the world box around
// all its instances (matItem.blo). The one test, outsideLight, serves both,
// so both keep what stands on the light's near side of its volume.
func (r *Renderer3D) outsidePass(it *matItem, vp *core.Mat4) bool {
	if it.count == 1 {
		return outsideLight(vp, it.mesh.bmin, it.mesh.bmax, &it.model)
	}
	if !it.boxed || r.noInstCull {
		return false
	}
	return outsideLight(vp, it.blo, it.bhi, &identity4)
}

var identity4 = core.Mat4Identity()

// sigPass starts a pass's signature: which pass, its map's size, its
// light's view-projection. The tests' switches over how a pass is drawn
// are in it too: they draw the same image by other calls, and a test that
// turns one wants the pass drawn that way.
func (r *Renderer3D) sigPass(pass, size int, vp *core.Mat4) uint64 {
	how := uint64(0)
	for i, on := range [...]bool{r.noStateFilter, r.noDrawSort, r.noShadowIndex, r.noInstCull} {
		if on {
			how |= 1 << i
		}
	}
	h := sigMix(0xc2b2ae3d27d4eb4f, uint64(pass)<<32|uint64(uint32(size)))
	return sigFloats(sigMix(h, how), vp[:])
}

// sigSpread scatters a hash over all 64 bits (murmur3's last step, one to
// one), for hashes that are added up: sigMix's product is linear in its
// last word, and two draws that each changed a little must not cancel.
func sigSpread(h uint64) uint64 {
	h ^= h >> 33
	h *= 0xff51afd7ed558ccd
	h ^= h >> 33
	h *= 0xc4ceb9fe1a85ec53
	return h ^ h>>33
}

// sigMatItems folds into a pass's signature h the opaque material items
// inside the volume of the light whose view-projection is vp, marks the
// ones outside it, and adds to n how many draws the pass records for them.
// A skinned item's marks are made already (sigSkinned). The items' hashes
// are added up, so the result is the same for any order of them and
// whatever else the frame's list holds: what the map shows does not
// depend on either.
func (r *Renderer3D) sigMatItems(h uint64, n int, order []int, pass int, vp *core.Mat4) (uint64, int) {
	sc := &r.sc
	var sum uint64
	in := 0
	for _, i := range order {
		it := &r.mitems[i]
		switch {
		case it.noCast:
			continue
		case it.spal != nil:
			if sc.out[i]&(1<<pass) != 0 {
				continue
			}
		case r.outsidePass(it, vp):
			sc.out[i] |= 1 << pass
			continue
		}
		sum += sigSpread(sc.item[i])
		in++
	}
	return sigMix(sigMix(h, uint64(in)), sum), n + in
}
