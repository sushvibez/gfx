package render

import (
	"errors"
	"fmt"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// Levels of detail of a Model: coarser versions of its primitives, one of
// which is drawn according to how large the model is on screen.
//
// The rules:
//
//   - Levels belong to primitives. Level 0 is the primitive BuildModel
//     made; SetLODs attaches the coarser ones (the caller's geometry),
//     GenerateLODs makes them with the vertex-clustering simplifier of
//     lod.go, SetCookedLODs takes a cooked lods.bin. A primitive with fewer
//     levels than the model draws its coarsest for the levels past it.
//   - One level is chosen for the whole model at each draw, so its
//     primitives never disagree: by the projected diameter, in pixels, of
//     the model's bounding sphere (the sphere around its box when the
//     levels were attached, under the draw's transform). Under a
//     perspective camera that is radius × cot(fovY/2) × viewport height /
//     distance from the camera to the sphere's centre; under an
//     orthographic one the distance plays no part. Both are read from
//     Begin's matrix. The viewport height is SetRenderSize's (900 when it
//     was never told).
//   - The size is multiplied by Renderer3D.LODBias and the model's
//     SetLODBias (above 1: finer levels from further away), then compared
//     with the model's thresholds (pixels, descending; threshold i is the
//     boundary between level i and i+1; DefaultLODThresholds unless set).
//   - From the level drawn last the choice moves coarser only below
//     threshold × (1 − hysteresis) and finer only above threshold ×
//     (1 + hysteresis) (0.15 unless set), so a model at a boundary keeps
//     its level. The level drawn last is kept per draw of the model within
//     a frame (the first Draw after Begin, the second, …): a model drawn
//     at several places keeps a level for each as long as it is drawn in
//     the same order.
//   - ForceLOD fixes the level; Renderer3D.LODDebug tints every model with
//     levels by LODDebugColor.
//   - The depth passes draw the level the main pass draws. With
//     Renderer3D.ShadowLODBias 1 they draw the next coarser one (unskinned
//     primitives only: a skinned one casts from the level it is drawn at).
//   - A model without levels takes none of these paths.

// MaxLODLevels is the most levels a model holds, level 0 included.
const MaxLODLevels = 8

// DefaultLODHysteresis is the band around each threshold, as a share of it.
const DefaultLODHysteresis = 0.15

// DefaultLODThresholds are the projected diameters, in pixels, at the
// boundaries of n levels: 256 between levels 0 and 1, and half of the one
// before for each further boundary (LODSet's rule too). The cook records
// no error for a level, so there is nothing better to derive them from;
// they suit levels of about half the triangles of the one before.
func DefaultLODThresholds(n int) []float32 {
	if n < 2 {
		return nil
	}
	out := make([]float32, n-1)
	t := float32(256)
	for i := range out {
		out[i] = t
		t /= 2
	}
	return out
}

// ModelLOD is one coarser level of a primitive, as SetLODs takes it.
// Joints and Weights are needed (one per vertex) for a skinned primitive:
// the level is deformed by the primitive's own skin, so the joints are
// indices into the same skin's joint list. Tangents are derived when the
// vertices carry none.
type ModelLOD struct {
	Verts   []Vertex3D
	Indices []uint32
	Joints  [][4]uint16
	Weights [][4]float32
}

// LODStats counts what the models with levels queued since Begin.
type LODStats struct {
	Draws    int               // draws of models that have levels
	Levels   [MaxLODLevels]int // of those, how many at each level
	Tris     int               // triangles those draws queued for the main pass
	Tris0    int               // what level 0 would have queued
	Switches int               // draws whose level differs from the one drawn last
}

// LODStats reports the levels drawn since the last Begin.
func (r *Renderer3D) LODStats() LODStats { return r.lodStats }

// modelLODs is a model's selection state (nil: the model has no levels).
type modelLODs struct {
	levels     int // the most any primitive has, level 0 included
	center     core.Vec3
	radius     float32
	thresholds []float32
	custom     bool // thresholds were set by the caller
	hysteresis float32
	bias       float32
	force      int // -1: by size

	stamp uint64 // the Begin whose draws prev counts
	n     int    // draws since that Begin
	prev  []int8 // the level of each draw of the frame before, by its order
	last  int
}

// selectLODLevel is the level for a projected size from the level shown
// last: coarser only below a threshold's band, finer only above it.
func selectLODLevel(prev int, px float32, thresholds []float32, hysteresis float32) int {
	l := min(max(prev, 0), len(thresholds))
	for l < len(thresholds) && px < thresholds[l]*(1-hysteresis) {
		l++
	}
	for l > 0 && px > thresholds[l-1]*(1+hysteresis) {
		l--
	}
	return l
}

// lodProjectedSize is the diameter in pixels of a world-space sphere under
// the camera of the last Begin (see the rules).
func (r *Renderer3D) lodProjectedSize(center core.Vec3, radius float32) float32 {
	m := &r.viewProj
	// The projection's y scale and its w row, through the view's rotation:
	// cot(fovY/2) and 1 for a perspective, 2/height and 0 for an
	// orthographic one.
	fy := core.V3(m[1], m[5], m[9]).Length()
	fw := core.V3(m[3], m[7], m[11]).Length()
	h := float32(r.renderH)
	if h <= 0 {
		h = 900
	}
	if fw < 1e-6 {
		return radius * fy * h
	}
	d := center.Sub(r.camPos).Length()
	if d <= radius {
		return math32.Inf(1)
	}
	return radius * (fy / fw) * h / d
}

// selectLOD chooses the level of this draw and the level its unskinned
// primitives cast shadows from.
func (m *Model) selectLOD(r *Renderer3D, transform *core.Mat4) (level, shadow int) {
	l := m.lod
	if l.stamp != r.matStamp {
		l.stamp, l.n = r.matStamp, 0
	}
	ord := l.n
	l.n++
	if ord >= len(l.prev) {
		l.prev = append(l.prev, -1)
	}
	prev := int(l.prev[ord])
	if l.force >= 0 {
		level = min(l.force, l.levels-1)
	} else {
		scale := math32.Max(core.V3(transform[0], transform[1], transform[2]).Length(),
			math32.Max(core.V3(transform[4], transform[5], transform[6]).Length(),
				core.V3(transform[8], transform[9], transform[10]).Length()))
		px := r.lodProjectedSize(transform.MulPoint(l.center), l.radius*scale)
		if r.LODBias > 0 {
			px *= r.LODBias
		}
		px *= l.bias
		level = selectLODLevel(prev, px, l.thresholds, l.hysteresis)
	}
	if prev >= 0 && prev != level {
		r.lodStats.Switches++
	}
	l.prev[ord], l.last = int8(level), level
	r.lodStats.Draws++
	r.lodStats.Levels[level]++
	shadow = min(level+max(r.ShadowLODBias, 0), l.levels-1)
	return level, shadow
}

// at is the item's geometry at a level: itself at 0, else its nearest
// coarser level.
func (it *modelItem) at(level int) *modelItem {
	if level <= 0 || len(it.lods) == 0 {
		return it
	}
	return it.lods[min(level, len(it.lods))-1]
}

// HasLODs reports whether the model has levels of detail.
func (m *Model) HasLODs() bool { return m.lod != nil }

// LODLevels is how many levels the model has, level 0 included (1 for a
// model without any).
func (m *Model) LODLevels() int {
	if m.lod == nil {
		return 1
	}
	return m.lod.levels
}

// LODLevel is the level the model's last Draw chose.
func (m *Model) LODLevel() int {
	if m.lod == nil {
		return 0
	}
	return m.lod.last
}

// LODTris is the triangle count of a whole level.
func (m *Model) LODTris(level int) int {
	n := 0
	for i := range m.items {
		n += m.items[i].at(level).mesh.indices / 3
	}
	return n
}

// ForceLOD draws the model at one level whatever its size (clamped to the
// levels it has); a negative level returns it to selection by size.
func (m *Model) ForceLOD(level int) {
	if m.lod != nil {
		m.lod.force = max(level, -1)
	}
}

// SetLODBias multiplies the model's projected size before it is compared
// with the thresholds: 2 keeps each level to twice the distance, 0.5 gives
// it up at half. Values that are not positive mean 1.
func (m *Model) SetLODBias(bias float32) {
	if m.lod != nil {
		if !(bias > 0) {
			bias = 1
		}
		m.lod.bias = bias
	}
}

// SetLODHysteresis sets the band around each threshold as a share of it
// (0…0.9; DefaultLODHysteresis unless set). 0 switches at the threshold.
func (m *Model) SetLODHysteresis(h float32) {
	if m.lod != nil {
		m.lod.hysteresis = min(max(h, 0), 0.9)
	}
}

// LODThresholds are the projected diameters, in pixels, at the level
// boundaries: one fewer than the levels, descending.
func (m *Model) LODThresholds() []float32 {
	if m.lod == nil {
		return nil
	}
	return append([]float32(nil), m.lod.thresholds...)
}

// SetLODThresholds sets the boundaries: one per level after 0, in pixels
// of projected diameter, positive and descending.
func (m *Model) SetLODThresholds(px ...float32) error {
	if m.lod == nil {
		return errors.New("render: the model has no levels of detail")
	}
	if len(px) != m.lod.levels-1 {
		return fmt.Errorf("render: %d thresholds for %d levels, want %d", len(px), m.lod.levels, m.lod.levels-1)
	}
	for i, t := range px {
		if !(t > 0) || i > 0 && t > px[i-1] {
			return fmt.Errorf("render: LOD thresholds must be positive and descending, got %v", px)
		}
	}
	m.lod.thresholds = append(m.lod.thresholds[:0], px...)
	m.lod.custom = true
	return nil
}

// SetLODs attaches the coarser levels of one primitive (its index in
// Primitives), finest first, replacing any it had; no levels removes them.
// The model keeps the index, joint and weight slices and copies the
// vertices. Attach levels before making instances: an Instance takes the
// levels its base has at that moment. A primitive that is drawn blended
// composites its triangles in their order, which a level does not keep.
func (m *Model) SetLODs(r *Renderer3D, primitive int, levels []ModelLOD) error {
	if m.shared {
		return errors.New("render: levels of detail belong to the base model, not to an instance")
	}
	if primitive < 0 || primitive >= len(m.items) {
		return fmt.Errorf("render: primitive %d of %d", primitive, len(m.items))
	}
	if len(levels) > MaxLODLevels-1 {
		return fmt.Errorf("render: %d levels, at most %d after level 0", len(levels), MaxLODLevels-1)
	}
	it := &m.items[primitive]
	skinned := it.skin >= 0 && it.skin < len(m.skins)
	for li, l := range levels {
		if len(l.Verts) == 0 || len(l.Indices) == 0 || len(l.Indices)%3 != 0 {
			return fmt.Errorf("render: LOD %d of primitive %d has no triangles", li+1, primitive)
		}
		for _, x := range l.Indices {
			if int(x) >= len(l.Verts) {
				return fmt.Errorf("render: LOD %d of primitive %d: index %d past %d vertices", li+1, primitive, x, len(l.Verts))
			}
		}
		if !skinned {
			continue
		}
		if len(l.Joints) != len(l.Verts) || len(l.Weights) != len(l.Verts) {
			return fmt.Errorf("render: LOD %d of skinned primitive %d needs joints and weights for each of its %d vertices", li+1, primitive, len(l.Verts))
		}
		nj := len(m.skins[it.skin].Joints)
		for v := range l.Joints {
			for k := 0; k < 4; k++ {
				if l.Weights[v][k] > 0 && int(l.Joints[v][k]) >= nj {
					return fmt.Errorf("render: LOD %d of primitive %d: joint %d, the skin has %d", li+1, primitive, l.Joints[v][k], nj)
				}
			}
		}
	}
	lods := make([]*modelItem, len(levels))
	for li, l := range levels {
		verts := append([]Vertex3D(nil), l.Verts...)
		g := &modelItem{skin: -1, node: it.node}
		if skinned {
			g.mesh = r.newMesh(verts, l.Indices, l.Joints, l.Weights)
			g.skin, g.base, g.joints, g.weights = it.skin, verts, l.Joints, l.Weights
			if m.gpuSkin && it.pal != nil {
				// The model already draws GPU-skinned: the level's joints
				// and weights go where useGPUSkin would have put them.
				g.attrs = r.newSkinAttrBuffer(l.Joints, l.Weights)
			}
		} else {
			g.mesh = r.NewMesh(verts, l.Indices)
		}
		lods[li] = g
	}
	m.attachLODs(primitive, lods)
	return nil
}

// attachLODs gives a primitive its levels (owned unless another primitive
// holds the same ones) and brings the model's selection state up to date.
func (m *Model) attachLODs(primitive int, lods []*modelItem) {
	it := &m.items[primitive]
	old := it.lods
	it.lods = lods
	for _, g := range old {
		if !m.holdsLOD(g) {
			g.releaseLOD()
		}
	}
	levels := 1
	for i := range m.items {
		levels = max(levels, 1+len(m.items[i].lods))
	}
	if levels == 1 {
		m.lod = nil
		return
	}
	if m.lod == nil {
		m.lod = &modelLODs{hysteresis: DefaultLODHysteresis, bias: 1, force: -1}
	}
	l := m.lod
	if l.levels != levels && !(l.custom && len(l.thresholds) == levels-1) {
		l.thresholds, l.custom = DefaultLODThresholds(levels), false
	}
	l.levels = levels
	lo, hi := m.Bounds()
	l.center, l.radius = lo.Add(hi).Scale(0.5), hi.Sub(lo).Length()/2
	l.prev = l.prev[:0]
}

// holdsLOD reports whether any primitive holds the level.
func (m *Model) holdsLOD(g *modelItem) bool {
	for i := range m.items {
		for _, x := range m.items[i].lods {
			if x == g {
				return true
			}
		}
	}
	return false
}

// releaseLOD frees a level's GPU buffers.
func (g *modelItem) releaseLOD() {
	if g.mesh != nil {
		g.mesh.Release()
		g.mesh = nil
	}
	if g.attrs != nil {
		g.attrs.Release()
		g.attrs = nil
	}
}

// releaseLODs frees the levels the model owns: a base model's, each once
// (primitives placed from one glTF mesh share theirs); an instance's own
// copies are among its ownMeshes.
func (m *Model) releaseLODs() {
	for i := range m.items {
		it := &m.items[i]
		if !m.shared {
			for _, g := range it.lods {
				g.releaseLOD() // a level shared with another primitive is released once: its mesh is nil after
			}
		}
		it.lods = nil
	}
	m.lod = nil
}

// GenerateLODs makes coarser levels of every primitive with the
// vertex-clustering simplifier (SimplifyClusters, as the cook uses): one
// level per ratio, each with at most that share of the primitive's
// triangles (nil: 0.5, 0.25, 0.1). A skinned primitive's levels take each
// merged vertex's joints and weights from the first vertex merged into
// it, and so do vertex colours. A primitive keeps only the levels that
// have triangles and fewer of them than the level before (a small mesh
// may get none), and blended primitives are left alone. It is the
// start-up path for a model that was not cooked: the simplifier walks the
// mesh several times per level. Clustering averages UVs across a seam and
// moves the silhouette by up to a cell; levels made by a better tool go in
// through SetLODs.
func (m *Model) GenerateLODs(r *Renderer3D, ratios []float32) error {
	if m.shared {
		return errors.New("render: levels of detail belong to the base model, not to an instance")
	}
	if ratios == nil {
		ratios = []float32{0.5, 0.25, 0.1}
	}
	if len(ratios) > MaxLODLevels-1 {
		return fmt.Errorf("render: %d ratios, at most %d levels after level 0", len(ratios), MaxLODLevels-1)
	}
	// Primitives placed from the same glTF mesh share their mesh, and so
	// their levels.
	done := map[*Mesh][]*modelItem{}
	for i := range m.items {
		it := &m.items[i]
		if it.blend {
			continue
		}
		if lods, ok := done[it.mesh]; ok {
			m.attachLODs(i, lods)
			continue
		}
		skinned := it.skin >= 0 && it.skin < len(m.skins)
		src := it.mesh.verts
		if skinned {
			src = it.base
		}
		var levels []ModelLOD
		prev := len(it.mesh.idx) / 3
		for _, lv := range buildLODRemaps(src, it.mesh.idx, ratios) {
			if lv.Tris() == 0 || lv.Tris() >= prev {
				continue
			}
			prev = lv.Tris()
			l := ModelLOD{Verts: lv.Verts, Indices: lv.Indices}
			for c, s := range lv.first {
				l.Verts[c].Color = src[s].Color
			}
			if skinned {
				l.Joints = make([][4]uint16, len(lv.Verts))
				l.Weights = make([][4]float32, len(lv.Verts))
				for c, s := range lv.first {
					l.Joints[c], l.Weights[c] = it.joints[s], it.weights[s]
				}
			}
			levels = append(levels, l)
		}
		if err := m.SetLODs(r, i, levels); err != nil {
			return err
		}
		done[it.mesh] = it.lods
	}
	return nil
}

// SetCookedLODs attaches the levels of a cooked lods.bin (DecodeLODs) to
// the model built from the same .glb. LODCooker merges every primitive of
// the file into one mesh and writes positions, normals and UVs only, so
// this serves a model of one unskinned primitive, whose triangles level 0
// must be: anything else is refused (use GenerateLODs or SetLODs).
func (m *Model) SetCookedLODs(r *Renderer3D, levels []LODLevel) error {
	if len(levels) == 0 {
		return errors.New("render: no cooked levels")
	}
	if len(m.items) != 1 {
		return fmt.Errorf("render: cooked levels are of the whole file as one mesh; the model has %d primitives", len(m.items))
	}
	it := &m.items[0]
	if it.skin >= 0 {
		return errors.New("render: cooked levels carry no joints or weights; the model is skinned")
	}
	if levels[0].Tris() != len(it.mesh.idx)/3 || len(levels[0].Verts) != len(it.mesh.verts) {
		return fmt.Errorf("render: cooked level 0 has %d vertices and %d triangles, the model %d and %d: not cooked from this file",
			len(levels[0].Verts), levels[0].Tris(), len(it.mesh.verts), len(it.mesh.idx)/3)
	}
	out := make([]ModelLOD, 0, len(levels)-1)
	for _, l := range levels[1:] {
		out = append(out, ModelLOD{Verts: l.Verts, Indices: l.Indices})
	}
	return m.SetLODs(r, 0, out)
}
