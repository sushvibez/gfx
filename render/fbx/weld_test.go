package fbx

import (
	"math"
	"os"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render/gltf"
)

// The importer welds vertices: corners with the same control point, normal
// and UV share one vertex. These tests hold the welded mesh to the unwelded
// one (three vertices per triangle), which is what the importer produced
// before: expanded through its indices it must be the same stream, bit for
// bit.

func bits3(v core.Vec3) [3]uint32 {
	return [3]uint32{math.Float32bits(v.X), math.Float32bits(v.Y), math.Float32bits(v.Z)}
}

func bits2(v core.Vec2) [2]uint32 {
	return [2]uint32{math.Float32bits(v.X), math.Float32bits(v.Y)}
}

func bits4(w [4]float32) [4]uint32 {
	return [4]uint32{math.Float32bits(w[0]), math.Float32bits(w[1]), math.Float32bits(w[2]), math.Float32bits(w[3])}
}

// sameExpanded fails unless welded, read through its indices, is flat (the
// unwelded primitive) exactly, and welded holds no vertex twice.
func sameExpanded(t *testing.T, label string, welded, flat gltf.Primitive) {
	t.Helper()
	n := len(flat.Positions)
	if len(flat.Indices) != n {
		t.Fatalf("%s: the unwelded primitive has %d indices for %d vertices", label, len(flat.Indices), n)
	}
	for i, ix := range flat.Indices {
		if int(ix) != i {
			t.Fatalf("%s: unwelded index %d is %d", label, i, ix)
		}
	}
	if len(welded.Indices) != n {
		t.Fatalf("%s: %d indices welded, %d unwelded", label, len(welded.Indices), n)
	}
	if welded.Material != flat.Material {
		t.Errorf("%s: material %d welded, %d unwelded", label, welded.Material, flat.Material)
	}
	nv := len(welded.Positions)
	for _, s := range []struct {
		name      string
		got, want int
	}{
		{"normals", len(welded.Normals), len(flat.Normals)},
		{"uvs", len(welded.UVs), len(flat.UVs)},
		{"tangents", len(welded.Tangents), len(flat.Tangents)},
		{"joints", len(welded.Joints), len(flat.Joints)},
		{"weights", len(welded.Weights), len(flat.Weights)},
	} {
		// Each stream is either absent in both or one entry per vertex.
		if (s.want == 0) != (s.got == 0) || (s.want != 0 && (s.want != n || s.got != nv)) {
			t.Fatalf("%s: %s: %d for %d vertices welded, %d for %d unwelded", label, s.name, s.got, nv, s.want, n)
		}
	}
	for i, ix := range welded.Indices {
		if int(ix) >= nv {
			t.Fatalf("%s: index %d is %d of %d vertices", label, i, ix, nv)
		}
		if bits3(welded.Positions[ix]) != bits3(flat.Positions[i]) {
			t.Fatalf("%s: corner %d position %v, want %v", label, i, welded.Positions[ix], flat.Positions[i])
		}
		if len(flat.Normals) > 0 && bits3(welded.Normals[ix]) != bits3(flat.Normals[i]) {
			t.Fatalf("%s: corner %d normal %v, want %v", label, i, welded.Normals[ix], flat.Normals[i])
		}
		if len(flat.UVs) > 0 && bits2(welded.UVs[ix]) != bits2(flat.UVs[i]) {
			t.Fatalf("%s: corner %d uv %v, want %v", label, i, welded.UVs[ix], flat.UVs[i])
		}
		if len(flat.Joints) > 0 && welded.Joints[ix] != flat.Joints[i] {
			t.Fatalf("%s: corner %d joints %v, want %v", label, i, welded.Joints[ix], flat.Joints[i])
		}
		if len(flat.Weights) > 0 && bits4(welded.Weights[ix]) != bits4(flat.Weights[i]) {
			t.Fatalf("%s: corner %d weights %v, want %v", label, i, welded.Weights[ix], flat.Weights[i])
		}
	}
	// Every vertex is used, numbered by first use, and none is held twice.
	type vert struct {
		p, n [3]uint32
		uv   [2]uint32
		j    [4]uint16
		w    [4]uint32
	}
	next := uint32(0)
	for i, ix := range welded.Indices {
		if ix > next {
			t.Fatalf("%s: index %d is %d before vertex %d was used", label, i, ix, next)
		}
		if ix == next {
			next++
		}
	}
	if int(next) != nv {
		t.Errorf("%s: %d of %d vertices are used", label, next, nv)
	}
	seen := map[vert]int{}
	for i := 0; i < nv; i++ {
		v := vert{p: bits3(welded.Positions[i])}
		if len(welded.Normals) > 0 {
			v.n = bits3(welded.Normals[i])
		}
		if len(welded.UVs) > 0 {
			v.uv = bits2(welded.UVs[i])
		}
		if len(welded.Joints) > 0 {
			v.j, v.w = welded.Joints[i], bits4(welded.Weights[i])
		}
		if j, dup := seen[v]; dup {
			// Two control points may coincide in every stream and stay
			// apart; the fixtures here have none.
			t.Errorf("%s: vertices %d and %d are identical", label, j, i)
		}
		seen[v] = i
	}
}

// TestWeldChain: the fixture's column welds from 72 vertices to fewer, and
// the welded mesh expands to the unwelded one, skin included.
func TestWeldChain(t *testing.T) {
	b, err := os.ReadFile("testdata/chain.fbx")
	if err != nil {
		t.Fatal(err)
	}
	d, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	flat, err := toGLTF(d, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	welded, err := ToGLTF(d, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(welded.Meshes) != 1 || len(flat.Meshes) != 1 || len(welded.Meshes[0].Primitives) != 1 || len(flat.Meshes[0].Primitives) != 1 {
		t.Fatalf("meshes: %d welded, %d unwelded", len(welded.Meshes), len(flat.Meshes))
	}
	w, f := welded.Meshes[0].Primitives[0], flat.Meshes[0].Primitives[0]
	t.Logf("chain.fbx: %d vertices unwelded, %d welded, %d indices", len(f.Positions), len(w.Positions), len(w.Indices))
	if len(f.Positions) != 72 {
		t.Errorf("unwelded: %d vertices, want 72 (12 quads, 3 per triangle)", len(f.Positions))
	}
	// The column has 16 control points (4 rings of 4), no normals, and UVs
	// that agree wherever quads meet, so every control point is one vertex.
	if len(w.Positions) != 16 {
		t.Errorf("welded: %d vertices, want 16", len(w.Positions))
	}
	if len(w.Joints) == 0 || len(w.UVs) == 0 {
		t.Errorf("welded: %d joints, %d uvs", len(w.Joints), len(w.UVs))
	}
	sameExpanded(t, "chain.fbx", w, f)
}

func arrNode(name string, v ...float64) *Node {
	return &Node{Name: name, Props: []Prop{{Kind: 'd', Arr: v}}}
}

func strNode(name, s string) *Node {
	return &Node{Name: name, Props: []Prop{{Kind: 'S', S: s}}}
}

// TestWeldExact: only identical corners merge. A quad and a triangle over
// five control points, normals and UVs by polygon vertex:
//
//   - the quad's two triangles share its diagonal (two vertices saved);
//   - the triangle reuses control points 1 and 2 with the quad's normal, but
//     at corner 1 its UV differs in the last bit and at corner 2 its normal
//     is -0 where the quad's is +0, so neither merges;
//   - with a material per polygon the two polygons are separate primitives,
//     which share nothing.
func TestWeldExact(t *testing.T) {
	negZero := math.Copysign(0, -1)
	nextUp := float64(math.Nextafter32(1, 2))
	geo := func(materials bool) *Node {
		g := &Node{Name: "Geometry", Children: []*Node{
			arrNode("Vertices", 0, 0, 0, 1, 0, 0, 1, 1, 0, 0, 1, 0, 2, 0, 0),
			arrNode("PolygonVertexIndex", 0, 1, 2, ^3, 1, 4, ^2),
			{Name: "LayerElementNormal", Children: []*Node{
				strNode("MappingInformationType", "ByPolygonVertex"),
				strNode("ReferenceInformationType", "Direct"),
				arrNode("Normals",
					0, 0, 1, 0, 0, 1, 0, 0, 1, 0, 0, 1,
					0, 0, 1, 0, 0, 1, negZero, 0, 1),
			}},
			{Name: "LayerElementUV", Children: []*Node{
				strNode("MappingInformationType", "ByPolygonVertex"),
				strNode("ReferenceInformationType", "IndexToDirect"),
				arrNode("UV", 0, 0, 1, 0, 1, 1, 0, 1, 2, 0, nextUp, 0),
				arrNode("UVIndex", 0, 1, 2, 3, 5, 4, 2),
			}},
		}}
		if materials {
			g.Children = append(g.Children, &Node{Name: "LayerElementMaterial", Children: []*Node{
				strNode("MappingInformationType", "ByPolygon"),
				arrNode("Materials", 0, 1),
			}})
		}
		return g
	}
	for _, c := range []struct {
		name      string
		materials bool
		verts     []int // welded vertex count per primitive
		indices   [][]uint32
	}{
		{"one material", false, []int{7}, [][]uint32{{0, 1, 2, 0, 2, 3, 4, 5, 6}}},
		{"two materials", true, []int{4, 3}, [][]uint32{{0, 1, 2, 0, 2, 3}, {0, 1, 2}}},
	} {
		welded, cps := extractPrimitives(geo(c.materials), true)
		flat, _ := extractPrimitives(geo(c.materials), false)
		if cps != 5 || len(welded) != len(c.verts) || len(flat) != len(c.verts) {
			t.Fatalf("%s: %d control points, %d primitives welded, %d unwelded", c.name, cps, len(welded), len(flat))
		}
		for i, w := range welded {
			if len(w.Positions) != c.verts[i] || len(w.expandCP) != c.verts[i] {
				t.Errorf("%s: primitive %d has %d vertices (%d control-point entries), want %d",
					c.name, i, len(w.Positions), len(w.expandCP), c.verts[i])
			}
			if len(w.Indices) != len(c.indices[i]) {
				t.Fatalf("%s: primitive %d indices %v, want %v", c.name, i, w.Indices, c.indices[i])
			}
			for k, ix := range w.Indices {
				if ix != c.indices[i][k] {
					t.Fatalf("%s: primitive %d indices %v, want %v", c.name, i, w.Indices, c.indices[i])
				}
			}
			if w.slot != flat[i].slot {
				t.Errorf("%s: primitive %d slot %d, want %d", c.name, i, w.slot, flat[i].slot)
			}
			// The control point of each corner is what the skin expands by.
			for k, ix := range w.Indices {
				if w.expandCP[ix] != flat[i].expandCP[k] {
					t.Errorf("%s: primitive %d corner %d control point %d, want %d", c.name, i, k, w.expandCP[ix], flat[i].expandCP[k])
				}
			}
			sameExpanded(t, c.name, w.Primitive, flat[i].Primitive)
		}
	}
}
