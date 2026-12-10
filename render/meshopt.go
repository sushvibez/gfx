package render

import "math"

// Mesh ordering. A GPU keeps the last few transformed vertices and reads
// vertices from memory in index order, so the order of a mesh's triangles
// and of its vertices costs or saves vertex shader runs and cache misses
// without changing the picture:
//
//   - OptimizeVertexCache orders the triangles so that each reuses the
//     vertices of the ones just before it (Tom Forsyth's "linear-speed
//     vertex cache optimisation", written from the published description);
//   - OptimizeVertexFetch then numbers the vertices in the order the
//     triangles first use them, so the vertex buffer is read front to back;
//   - VertexCacheMissRatio measures the first.

// The cache the triangle order is scored against. Forsyth's observation is
// that an order made for a modest LRU cache also serves the smaller and the
// FIFO caches of real hardware.
const (
	vcacheSize     = 32
	vcacheLastTri  = 0.75 // the score of the three vertices just used
	vcacheDecay    = 1.5  // how fast the score falls toward the cache's end
	vcacheValScale = 2.0  // the boost of a vertex with few triangles left
	vcacheValPower = 0.5
)

// vcacheScores holds a vertex's score by its place in the cache and by the
// triangles that still need it.
var vcachePosScore, vcacheValScore = func() (pos [vcacheSize]float32, val [64]float32) {
	for i := range pos {
		if i < 3 {
			// The three of the last triangle score alike and low, so the
			// next triangle is not simply the one that shares its edge (a
			// strip that runs away from the rest of the cache).
			pos[i] = vcacheLastTri
			continue
		}
		pos[i] = float32(math.Pow(1-float64(i-3)/float64(vcacheSize-3), vcacheDecay))
	}
	for i := 1; i < len(val); i++ {
		// Few triangles left: finish the vertex off, or it is left behind
		// as a lone triangle to come back for.
		val[i] = float32(vcacheValScale * math.Pow(float64(i), -vcacheValPower))
	}
	return
}()

func vcacheScore(pos int32, live uint32) float32 {
	if live == 0 {
		return 0
	}
	var s float32
	if pos >= 0 && pos < vcacheSize {
		s = vcachePosScore[pos]
	}
	if live < uint32(len(vcacheValScore)) {
		return s + vcacheValScore[live]
	}
	return s + float32(vcacheValScale*math.Pow(float64(live), -vcacheValPower))
}

// OptimizeVertexCache returns the triangles of indices in an order that
// reuses recently transformed vertices: the same triangles, each with its
// corners in the same winding order, so the mesh draws the same (but for
// blended surfaces, whose triangles composite in the order drawn, and
// triangles of one mesh at exactly equal depth, where the first drawn
// wins). vertexCount is the length of the vertex streams. The work is linear in the
// mesh. A list with an index out of range comes back as a copy, unchanged;
// indices past the last whole triangle are kept at the end.
func OptimizeVertexCache(indices []uint32, vertexCount int) []uint32 {
	out := make([]uint32, len(indices))
	ntri := len(indices) / 3
	for _, v := range indices {
		if int(v) >= vertexCount {
			copy(out, indices)
			return out
		}
	}
	copy(out[ntri*3:], indices[ntri*3:])
	if ntri == 0 {
		return out
	}

	// The triangles of each vertex, one run per vertex in tris; the first
	// live[v] of a run are the ones not drawn yet.
	start := make([]uint32, vertexCount+1)
	for _, v := range indices[:ntri*3] {
		start[v+1]++
	}
	for v := 0; v < vertexCount; v++ {
		start[v+1] += start[v]
	}
	live := make([]uint32, vertexCount)
	tris := make([]uint32, ntri*3)
	for i, v := range indices[:ntri*3] {
		tris[start[v]+live[v]] = uint32(i / 3)
		live[v]++
	}
	score := make([]float32, vertexCount)
	pos := make([]int32, vertexCount) // place in the cache, -1: not in it
	for v := range score {
		pos[v] = -1
		score[v] = vcacheScore(-1, live[v])
	}
	done := make([]bool, ntri)
	triScore := func(t uint32) float32 {
		return score[indices[t*3]] + score[indices[t*3+1]] + score[indices[t*3+2]]
	}

	// The first triangle is the best of all: the one whose vertices have
	// the fewest others to serve.
	best, bestScore := -1, float32(-1)
	for t := 0; t < ntri; t++ {
		if s := triScore(uint32(t)); s > bestScore {
			best, bestScore = t, s
		}
	}
	var cache, next [vcacheSize + 3]uint32
	ncache := 0
	cursor := 0 // every triangle before it is drawn
	for n := 0; n < ntri; n++ {
		if best < 0 {
			// Nothing in the cache has a triangle left (the end of an
			// island): go on from the first triangle not drawn, in the
			// order given. A search for the best one here would make
			// the work quadratic in a mesh of many islands.
			for done[cursor] {
				cursor++
			}
			best = cursor
		}
		t := uint32(best)
		done[t] = true
		tri := indices[t*3 : t*3+3]
		copy(out[n*3:], tri)

		// The triangle's vertices go to the head of the cache, and lose it
		// from their runs.
		nn := 0
		for _, v := range tri {
			run := tris[start[v] : start[v]+live[v]]
			for i, u := range run {
				if u == t {
					run[i] = run[len(run)-1]
					live[v]--
					break
				}
			}
			if pos[v] != -2 { // -2: already at the head (a triangle that names a vertex twice)
				pos[v] = -2
				next[nn] = v
				nn++
			}
		}
		for _, v := range cache[:ncache] {
			if pos[v] != -2 {
				next[nn] = v
				nn++
			}
		}
		// New scores for everything whose place moved; what fell off the
		// end is scored as out of the cache.
		for i, v := range next[:nn] {
			p := int32(i)
			if i >= vcacheSize {
				p = -1
			}
			pos[v] = p
			score[v] = vcacheScore(p, live[v])
		}
		// The next triangle is the best of those that use a vertex of the
		// cache; every other triangle's score is what it was.
		best, bestScore = -1, -1
		for _, v := range next[:nn] {
			for _, u := range tris[start[v] : start[v]+live[v]] {
				if s := triScore(u); s > bestScore {
					best, bestScore = int(u), s
				}
			}
		}
		ncache = min(nn, vcacheSize)
		cache = next
	}
	return out
}

// OptimizeVertexFetch numbers the vertices in the order indices first uses
// them. It returns the renumbered index list and the order: order[i] is the
// old number of new vertex i. Every vertex is kept (those no index uses
// follow the rest, in their old order), so len(order) is vertexCount.
// Carry each per-vertex stream over with ReorderVertices, all with the same
// order, and they stay aligned. An index out of range is left as it is.
func OptimizeVertexFetch(indices []uint32, vertexCount int) (out, order []uint32) {
	const unset = ^uint32(0)
	remap := make([]uint32, vertexCount)
	for i := range remap {
		remap[i] = unset
	}
	out = make([]uint32, len(indices))
	order = make([]uint32, 0, vertexCount)
	for i, v := range indices {
		if int(v) >= vertexCount {
			out[i] = v
			continue
		}
		if remap[v] == unset {
			remap[v] = uint32(len(order))
			order = append(order, v)
		}
		out[i] = remap[v]
	}
	for v, n := range remap {
		if n == unset {
			order = append(order, uint32(v))
		}
	}
	return out, order
}

// ReorderVertices returns a per-vertex stream in the order
// OptimizeVertexFetch gave: out[i] = stream[order[i]].
func ReorderVertices[T any](stream []T, order []uint32) []T {
	out := make([]T, len(order))
	for i, v := range order {
		out[i] = stream[v]
	}
	return out
}

// OptimizeMesh orders a mesh for the GPU: triangles for the vertex cache,
// then vertices in the order the triangles use them. It returns new slices
// and the vertex order (see OptimizeVertexFetch), for the streams a caller
// keeps beside the vertices (joints, weights); verts and indices are not
// modified.
func OptimizeMesh(verts []Vertex3D, indices []uint32) (outVerts []Vertex3D, outIndices, order []uint32) {
	outIndices, order = OptimizeVertexFetch(OptimizeVertexCache(indices, len(verts)), len(verts))
	return ReorderVertices(verts, order), outIndices, order
}

// VertexCacheMissRatio is the average cache miss ratio (ACMR) of a triangle
// list: the vertices a FIFO cache of cacheSize entries has to transform
// anew, per triangle. 3 is the worst (no reuse at all), 0.5 the bound of a
// large regular mesh; a good order of a real mesh lies near 0.6 to 0.8.
func VertexCacheMissRatio(indices []uint32, vertexCount, cacheSize int) float64 {
	if len(indices) < 3 || cacheSize <= 0 {
		return 0
	}
	// A FIFO evicts in the order of entry, so a vertex is in the cache
	// while fewer than cacheSize misses have followed the one that put it there.
	entered := make([]int, vertexCount)
	misses := 0
	for _, v := range indices {
		if int(v) >= vertexCount {
			misses++
			continue
		}
		if entered[v] == 0 || misses-entered[v] >= cacheSize {
			misses++
			entered[v] = misses
		}
	}
	return float64(misses) / float64(len(indices)/3)
}
