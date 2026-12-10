package render

import (
	"math/rand"
	"slices"
	"testing"

	"github.com/sushvibez/gfx/core"
)

// gridMesh is an n by n grid of quads, its triangles in random order (a
// fixed seed), with joints and weights that differ per vertex.
func gridMesh(n int, seed int64) (verts []Vertex3D, idx []uint32, joints [][4]uint16, weights [][4]float32) {
	for z := 0; z <= n; z++ {
		for x := 0; x <= n; x++ {
			i := len(verts)
			verts = append(verts, Vertex3D{
				Pos: core.V3(float32(x), float32((x*7+z*3)%5)*0.1, float32(z)), Normal: core.V3(0, 1, 0),
				U: float32(x) / float32(n), V: float32(z) / float32(n),
				Tan: core.V4(1, 0, 0, 1), Color: [4]uint8{uint8(x), uint8(z), uint8(i), 255},
			})
			joints = append(joints, [4]uint16{uint16(i % 7), uint16(i % 5), 0, 0})
			weights = append(weights, [4]float32{float32(i%4+1) / 5, 1 - float32(i%4+1)/5, 0, 0})
		}
	}
	var tris [][3]uint32
	for z := 0; z < n; z++ {
		for x := 0; x < n; x++ {
			a := uint32(z*(n+1) + x)
			b, c, d := a+1, a+uint32(n)+1, a+uint32(n)+2
			tris = append(tris, [3]uint32{a, c, b}, [3]uint32{b, c, d})
		}
	}
	rng := rand.New(rand.NewSource(seed))
	rng.Shuffle(len(tris), func(i, j int) { tris[i], tris[j] = tris[j], tris[i] })
	for _, t := range tris {
		idx = append(idx, t[:]...)
	}
	return
}

// triangleSet is the triangles of idx, each turned so that its lowest
// corner comes first (the winding kept), sorted.
func triangleSet[T any](idx []uint32, corner func(uint32) T, less func(a, b T) int) [][3]T {
	var out [][3]T
	for i := 0; i+2 < len(idx); i += 3 {
		t := [3]T{corner(idx[i]), corner(idx[i+1]), corner(idx[i+2])}
		for k := 0; k < 2; k++ {
			if less(t[1], t[0]) < 0 && less(t[1], t[2]) <= 0 || less(t[2], t[0]) < 0 && less(t[2], t[1]) < 0 {
				t = [3]T{t[1], t[2], t[0]}
			}
		}
		out = append(out, t)
	}
	slices.SortFunc(out, func(a, b [3]T) int {
		for k := 0; k < 3; k++ {
			if c := less(a[k], b[k]); c != 0 {
				return c
			}
		}
		return 0
	})
	return out
}

// corner is everything a vertex carries, for comparing expanded geometry.
type corner struct {
	v Vertex3D
	j [4]uint16
	w [4]float32
}

func compareCorner(a, b corner) int {
	fa := []float32{a.v.Pos.X, a.v.Pos.Y, a.v.Pos.Z, a.v.U, a.v.V}
	fb := []float32{b.v.Pos.X, b.v.Pos.Y, b.v.Pos.Z, b.v.U, b.v.V}
	return slices.Compare(fa, fb)
}

func compareIndex(a, b uint32) int { return int(a) - int(b) }

// The vertex cache order: a shuffled grid's miss ratio falls from near 3 to
// well under 1, and the triangles are the same ones with the same winding.
func TestOptimizeVertexCache(t *testing.T) {
	const n = 100
	verts, idx, _, _ := gridMesh(n, 1)
	out := OptimizeVertexCache(idx, len(verts))
	for _, size := range []int{16, 32} {
		before := VertexCacheMissRatio(idx, len(verts), size)
		after := VertexCacheMissRatio(out, len(verts), size)
		t.Logf("grid %dx%d, %d triangles, FIFO %d: ACMR %.3f shuffled, %.3f ordered", n, n, len(idx)/3, size, before, after)
		if before < 2.5 {
			t.Errorf("FIFO %d: shuffled ACMR %.3f, want over 2.5 (the test mesh is not shuffled)", size, before)
		}
		if after > 0.75 {
			t.Errorf("FIFO %d: ordered ACMR %.3f, want at most 0.75", size, after)
		}
	}
	id := func(v uint32) uint32 { return v }
	if !slices.Equal(triangleSet(idx, id, compareIndex), triangleSet(out, id, compareIndex)) {
		t.Error("the ordered list is not the same triangles")
	}
	if slices.Equal(idx, out) {
		t.Error("nothing was reordered")
	}
	// The grid in its row order, for scale: what a modeller's export gives.
	rows, ridx, _, _ := gridMesh(n, 1)
	sorted := triangleSet(ridx, id, compareIndex)
	ridx = ridx[:0]
	for _, tri := range sorted {
		ridx = append(ridx, tri[:]...)
	}
	t.Logf("the same grid in row order: ACMR %.3f (FIFO 16), ordered from there %.3f",
		VertexCacheMissRatio(ridx, len(rows), 16), VertexCacheMissRatio(OptimizeVertexCache(ridx, len(rows)), len(rows), 16))
}

// Awkward lists come through whole: islands, a triangle naming a vertex
// twice, loose trailing indices, an index out of range, nothing at all.
func TestOptimizeVertexCacheEdges(t *testing.T) {
	id := func(v uint32) uint32 { return v }
	idx := []uint32{0, 1, 2, 9, 9, 10, 3, 4, 5, 2, 1, 6, 7, 7, 7, 11, 12, 13, 5, 4}
	out := OptimizeVertexCache(idx, 14)
	if len(out) != len(idx) || !slices.Equal(out[18:], idx[18:]) {
		t.Errorf("trailing indices: %v", out)
	}
	if !slices.Equal(triangleSet(idx[:18], id, compareIndex), triangleSet(out[:18], id, compareIndex)) {
		t.Errorf("triangles changed: %v", out)
	}
	if out := OptimizeVertexCache(idx, 5); !slices.Equal(out, idx) {
		t.Errorf("a list with an index out of range changed: %v", out)
	}
	if out := OptimizeVertexCache(nil, 0); len(out) != 0 {
		t.Errorf("empty list: %v", out)
	}
	fi, order := OptimizeVertexFetch([]uint32{5, 2, 5, 99}, 6)
	if !slices.Equal(fi, []uint32{0, 1, 0, 99}) || !slices.Equal(order, []uint32{5, 2, 0, 1, 3, 4}) {
		t.Errorf("fetch order: indices %v, order %v", fi, order)
	}
	if r := VertexCacheMissRatio([]uint32{0, 1, 2, 2, 1, 3}, 4, 16); r != 2 {
		t.Errorf("ACMR of two triangles sharing an edge: %v, want 2", r)
	}
}

// The fetch order: vertices come in the order the triangles use them, every
// stream follows, and the expanded geometry is what it was.
func TestOptimizeVertexFetch(t *testing.T) {
	verts, idx, joints, weights := gridMesh(40, 2)
	idx = OptimizeVertexCache(idx, len(verts))
	nv, ni, order := OptimizeMesh(verts, idx)
	nj, nw := ReorderVertices(joints, order), ReorderVertices(weights, order)
	if len(nv) != len(verts) || len(ni) != len(idx) || len(nj) != len(verts) || len(nw) != len(verts) {
		t.Fatalf("sizes: %d vertices, %d indices, %d joints, %d weights", len(nv), len(ni), len(nj), len(nw))
	}
	// First uses count up from zero.
	next := uint32(0)
	for _, v := range ni {
		if v > next {
			t.Fatalf("index %d used before %d", v, next)
		}
		if v == next {
			next++
		}
	}
	if int(next) != len(verts) {
		t.Errorf("%d vertices used, want %d", next, len(verts))
	}
	was := triangleSet(idx, func(v uint32) corner { return corner{verts[v], joints[v], weights[v]} }, compareCorner)
	is := triangleSet(ni, func(v uint32) corner { return corner{nv[v], nj[v], nw[v]} }, compareCorner)
	if !slices.Equal(was, is) {
		t.Error("the expanded geometry changed")
	}
	// OptimizeMesh orders the triangles too; the triangle order of ni must
	// be that of the cache order alone.
	want := OptimizeVertexCache(idx, len(verts))
	for i, v := range ni {
		if order[v] != want[i] {
			t.Fatalf("index %d: vertex %d, want %d", i, order[v], want[i])
		}
	}
}

func BenchmarkOptimizeVertexCache(b *testing.B) {
	verts, idx, _, _ := gridMesh(200, 1)
	b.SetBytes(int64(len(idx) / 3))
	for i := 0; i < b.N; i++ {
		OptimizeVertexCache(idx, len(verts))
	}
}
