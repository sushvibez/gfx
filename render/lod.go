package render

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"path"
	"strings"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render/gltf"
)

// Mesh LODs (roadmap G3-09): coarser versions of a mesh cooked ahead of
// time, and a choice between them by how large the object is on screen,
// with hysteresis so it does not flicker at a boundary.
//
// The rules:
//
//   - LODCooker cooks a self-contained .glb into lods.bin: level 0 is the
//     mesh (every primitive of every mesh, untransformed, merged), each
//     further level a vertex-clustering simplification to at most its
//     Ratio of level 0's triangles. The same input always cooks to the
//     same bytes.
//   - A LODSet chooses by projected size: the bounding sphere's diameter in
//     pixels on the viewport. Thresholds[i] (pixels, descending) is the
//     boundary between level i and i+1. From the level it showed last,
//     it moves coarser only once the size falls below Thresholds[i] ×
//     (1 − Hysteresis), and finer only once it rises above
//     Thresholds[i] × (1 + Hysteresis); a size wandering inside a band
//     keeps the level it has.
//   - LODDebugColor gives each level a fixed colour for a debug view.

// LODLevel is one level's geometry.
type LODLevel struct {
	Verts   []Vertex3D
	Indices []uint32
}

// Tris is the level's triangle count.
func (l LODLevel) Tris() int { return len(l.Indices) / 3 }

// SimplifyClusters merges the vertices that share a cell of a grid of the
// given size (vertex clustering): each cell's vertices become their
// average, and triangles that collapse or repeat are dropped.
func SimplifyClusters(verts []Vertex3D, idx []uint32, cell float32) LODLevel {
	l, _ := simplifyClusters(verts, idx, cell)
	return l
}

// simplifyClusters is SimplifyClusters, and for each vertex it made the
// first of the vertices merged into it (nil when nothing was merged: the
// level is the input).
func simplifyClusters(verts []Vertex3D, idx []uint32, cell float32) (LODLevel, []int32) {
	if len(verts) == 0 || cell <= 0 {
		return LODLevel{Verts: verts, Indices: idx}, nil
	}
	lo := verts[0].Pos
	for _, v := range verts {
		lo = core.V3(math32.Min(lo.X, v.Pos.X), math32.Min(lo.Y, v.Pos.Y), math32.Min(lo.Z, v.Pos.Z))
	}
	type key struct{ x, y, z int32 }
	type acc struct {
		pos, nrm core.Vec3
		u, v     float32
		n        float32
	}
	cluster := map[key]int{}
	var accs []acc
	var first []int32
	remap := make([]int, len(verts))
	for i, v := range verts {
		p := v.Pos.Sub(lo)
		k := key{int32(p.X / cell), int32(p.Y / cell), int32(p.Z / cell)}
		c, ok := cluster[k]
		if !ok {
			c = len(accs)
			cluster[k] = c
			accs = append(accs, acc{})
			first = append(first, int32(i))
		}
		a := &accs[c]
		a.pos, a.nrm = a.pos.Add(v.Pos), a.nrm.Add(v.Normal)
		a.u, a.v, a.n = a.u+v.U, a.v+v.V, a.n+1
		remap[i] = c
	}
	out := LODLevel{Verts: make([]Vertex3D, len(accs))}
	for i, a := range accs {
		n := a.nrm
		if l := n.Length(); l > 0 {
			n = n.Scale(1 / l)
		}
		out.Verts[i] = Vertex3D{Pos: a.pos.Scale(1 / a.n), Normal: n, U: a.u / a.n, V: a.v / a.n}
	}
	seen := map[[3]uint32]bool{}
	for t := 0; t+2 < len(idx); t += 3 {
		a, b, c := uint32(remap[idx[t]]), uint32(remap[idx[t+1]]), uint32(remap[idx[t+2]])
		if a == b || b == c || a == c {
			continue
		}
		// The same triangle from any starting corner is one triangle.
		k := [3]uint32{a, b, c}
		for k[0] > k[1] || k[0] > k[2] {
			k = [3]uint32{k[1], k[2], k[0]}
		}
		if seen[k] {
			continue
		}
		seen[k] = true
		out.Indices = append(out.Indices, a, b, c)
	}
	return out, first
}

// BuildLODs makes level 0 and one level per ratio, each with at most that
// share of level 0's triangles: the cell size grows by a fixed factor
// until the simplification fits.
func BuildLODs(verts []Vertex3D, idx []uint32, ratios []float32) []LODLevel {
	levels := []LODLevel{{Verts: verts, Indices: idx}}
	for _, l := range buildLODRemaps(verts, idx, ratios) {
		levels = append(levels, l.LODLevel)
	}
	return levels
}

// lodRemap is a simplified level and, for each of its vertices, the first
// source vertex merged into it.
type lodRemap struct {
	LODLevel
	first []int32
}

// buildLODRemaps makes BuildLODs' levels after 0.
func buildLODRemaps(verts []Vertex3D, idx []uint32, ratios []float32) []lodRemap {
	if len(verts) == 0 {
		return nil
	}
	lo, hi := verts[0].Pos, verts[0].Pos
	for _, v := range verts {
		lo = core.V3(math32.Min(lo.X, v.Pos.X), math32.Min(lo.Y, v.Pos.Y), math32.Min(lo.Z, v.Pos.Z))
		hi = core.V3(math32.Max(hi.X, v.Pos.X), math32.Max(hi.Y, v.Pos.Y), math32.Max(hi.Z, v.Pos.Z))
	}
	diag := hi.Sub(lo).Length()
	base := len(idx) / 3
	cell := diag / 1024
	var levels []lodRemap
	for _, r := range ratios {
		target := int(float32(base) * r)
		l, first := simplifyClusters(verts, idx, cell)
		for l.Tris() > target && cell < diag {
			cell *= 1.25
			l, first = simplifyClusters(verts, idx, cell)
		}
		levels = append(levels, lodRemap{l, first})
	}
	return levels
}

// lods.bin: "GLOD", version, level count, then per level the vertex and
// index counts, the vertices (position, normal, uv as float32) and the
// indices (uint32), all little-endian.
const lodMagic = "GLOD"

// EncodeLODs writes levels as lods.bin.
func EncodeLODs(levels []LODLevel) []byte {
	var b bytes.Buffer
	b.WriteString(lodMagic)
	w := func(v any) { binary.Write(&b, binary.LittleEndian, v) }
	w(uint32(1))
	w(uint32(len(levels)))
	for _, l := range levels {
		w(uint32(len(l.Verts)))
		w(uint32(len(l.Indices)))
		for _, v := range l.Verts {
			w([8]float32{v.Pos.X, v.Pos.Y, v.Pos.Z, v.Normal.X, v.Normal.Y, v.Normal.Z, v.U, v.V})
		}
		w(l.Indices)
	}
	return b.Bytes()
}

// DecodeLODs reads lods.bin.
func DecodeLODs(data []byte) ([]LODLevel, error) {
	r := bytes.NewReader(data)
	magic := make([]byte, 4)
	if _, err := r.Read(magic); err != nil || string(magic) != lodMagic {
		return nil, errors.New("lods: not a lods.bin")
	}
	var ver, n uint32
	if binary.Read(r, binary.LittleEndian, &ver) != nil || ver != 1 {
		return nil, fmt.Errorf("lods: version %d, this build reads 1", ver)
	}
	if binary.Read(r, binary.LittleEndian, &n) != nil || n == 0 || n > 16 {
		return nil, errors.New("lods: bad level count")
	}
	levels := make([]LODLevel, n)
	for i := range levels {
		var nv, ni uint32
		if binary.Read(r, binary.LittleEndian, &nv) != nil || binary.Read(r, binary.LittleEndian, &ni) != nil ||
			int64(nv)*32+int64(ni)*4 > int64(r.Len()) {
			return nil, fmt.Errorf("lods: level %d truncated", i)
		}
		raw := make([][8]float32, nv)
		idx := make([]uint32, ni)
		if binary.Read(r, binary.LittleEndian, raw) != nil || binary.Read(r, binary.LittleEndian, idx) != nil {
			return nil, fmt.Errorf("lods: level %d truncated", i)
		}
		for _, x := range idx {
			if x >= nv {
				return nil, fmt.Errorf("lods: level %d index %d past %d vertices", i, x, nv)
			}
		}
		vs := make([]Vertex3D, nv)
		for k, f := range raw {
			vs[k] = Vertex3D{Pos: core.V3(f[0], f[1], f[2]), Normal: core.V3(f[3], f[4], f[5]), U: f[6], V: f[7]}
		}
		levels[i] = LODLevel{Verts: vs, Indices: idx}
	}
	return levels, nil
}

// LODCooker cooks .glb files into lods.bin (roadmap G3-09). It is not
// among content.DefaultCookers (content cannot import render); add it to
// Options.Cookers.
type LODCooker struct {
	Ratios []float32 // the levels after 0, as shares of its triangles (nil: 0.5, 0.25, 0.1)
}

func (LODCooker) Kind() string                         { return "mesh-lods" }
func (LODCooker) Name() string                         { return "lods" }
func (LODCooker) Version() int                         { return 1 }
func (LODCooker) Match(rel string) bool                { return strings.EqualFold(path.Ext(rel), ".glb") }
func (LODCooker) Deps(content.Asset) ([]string, error) { return nil, nil }

// Cook merges the .glb's primitives and builds the levels.
func (c LODCooker) Cook(a content.Asset) (map[string][]byte, error) {
	doc, err := gltf.Parse(a.Data, nil)
	if err != nil {
		return nil, err
	}
	var verts []Vertex3D
	var idx []uint32
	for _, m := range doc.Meshes {
		for _, p := range m.Primitives {
			base := uint32(len(verts))
			for i, pos := range p.Positions {
				v := Vertex3D{Pos: pos}
				if i < len(p.Normals) {
					v.Normal = p.Normals[i]
				}
				if i < len(p.UVs) {
					v.U, v.V = p.UVs[i].X, p.UVs[i].Y
				}
				verts = append(verts, v)
			}
			for _, x := range p.Indices {
				idx = append(idx, base+x)
			}
		}
	}
	if len(idx) == 0 {
		return nil, errors.New("lods: the .glb has no triangles")
	}
	ratios := c.Ratios
	if ratios == nil {
		ratios = []float32{0.5, 0.25, 0.1}
	}
	return map[string][]byte{"lods.bin": EncodeLODs(BuildLODs(verts, idx, ratios))}, nil
}

// LODSet is a mesh's levels on the GPU and the rule choosing between them.
type LODSet struct {
	Levels     []*Mesh
	Tris       []int
	Center     core.Vec3 // the bounding sphere, model space
	Radius     float32
	Thresholds []float32 // projected diameter, pixels, at the boundary after each level (descending)
	Hysteresis float32   // the band around each threshold, as a share of it
}

// NewLODSet uploads levels. Thresholds default to halving from 256 px.
func (r *Renderer3D) NewLODSet(levels []LODLevel) *LODSet {
	s := &LODSet{Hysteresis: 0.15}
	lo, hi := levels[0].Verts[0].Pos, levels[0].Verts[0].Pos
	for _, v := range levels[0].Verts {
		lo = core.V3(math32.Min(lo.X, v.Pos.X), math32.Min(lo.Y, v.Pos.Y), math32.Min(lo.Z, v.Pos.Z))
		hi = core.V3(math32.Max(hi.X, v.Pos.X), math32.Max(hi.Y, v.Pos.Y), math32.Max(hi.Z, v.Pos.Z))
	}
	s.Center, s.Radius = lo.Add(hi).Scale(0.5), hi.Sub(lo).Length()/2
	t := float32(256)
	for i, l := range levels {
		s.Levels = append(s.Levels, r.NewMesh(l.Verts, l.Indices))
		s.Tris = append(s.Tris, l.Tris())
		if i < len(levels)-1 {
			s.Thresholds = append(s.Thresholds, t)
			t /= 2
		}
	}
	return s
}

// ProjectedSize is a sphere's diameter in pixels on a viewport viewH pixels
// high under a vertical field of view fovY, at distance dist.
func ProjectedSize(radius, dist, fovY float32, viewH int) float32 {
	if dist <= radius {
		return float32(math.Inf(1))
	}
	return 2 * radius / (2 * dist * math32.Tan(fovY/2)) * float32(viewH)
}

// SelectBySize is the level for a projected size, from the level shown
// last (see the rules).
func (s *LODSet) SelectBySize(prev int, px float32) int {
	return selectLODLevel(prev, px, s.Thresholds, s.Hysteresis)
}

// Select is the level for the set drawn with model, seen from eye.
func (s *LODSet) Select(prev int, model core.Mat4, eye core.Vec3, fovY float32, viewH int) int {
	c := model.MulPoint(s.Center)
	scale := math32.Max(core.V3(model[0], model[1], model[2]).Length(),
		math32.Max(core.V3(model[4], model[5], model[6]).Length(), core.V3(model[8], model[9], model[10]).Length()))
	return s.SelectBySize(prev, ProjectedSize(s.Radius*scale, c.Sub(eye).Length(), fovY, viewH))
}

// LODDebugColor is a level's colour in a debug view: green, yellow,
// orange, red, then magenta.
func LODDebugColor(level int) RGBA {
	p := [...]RGBA{{0.1, 0.8, 0.2, 1}, {0.9, 0.85, 0.1, 1}, {0.95, 0.5, 0.1, 1}, {0.9, 0.1, 0.1, 1}, {0.8, 0.1, 0.8, 1}}
	return p[min(max(level, 0), len(p)-1)]
}
