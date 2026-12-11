package render

// A mesh's bounding volume tree for ray picking (pick.go): its triangles
// sorted into nested boxes, so a ray tries the few triangles whose boxes it
// passes instead of all of them. Built by Renderer3D.Pick the first time a
// ray reaches the mesh, never by a frame.

import (
	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// pickNode is a box of the tree. A leaf (count > 0) holds the triangles
// tris[first : first+count]; an inner node's children are nodes first and
// first+1.
type pickNode struct {
	lo, hi core.Vec3
	first  uint32
	count  uint32
}

type pickTree struct {
	nodes []pickNode
	tris  []uint32 // triangle numbers, leaf by leaf
}

const (
	pickLeafTris = 4  // a box of this many triangles or fewer is a leaf
	pickStack    = 64 // more than the tree's depth: 30 bits of place, then halves of less than 2^32
)

// buildPickTree makes the tree in time linear in the triangles (a 100,000
// triangle mesh in about ten milliseconds, since the pick that asks for it
// waits): the triangles are sorted along a Morton curve through their
// centres, a box is divided where the next bit of that order changes, and
// the boxes are fitted on the way back up. A tree made with the surface
// area heuristic would be walked a little faster and built twenty times
// slower.
func buildPickTree(verts []Vertex3D, idx []uint32) *pickTree {
	n := len(idx) / 3
	b := pickBuild{
		t:     &pickTree{tris: make([]uint32, n), nodes: make([]pickNode, 1, max(1, n))},
		verts: verts,
		idx:   idx,
	}
	// Each triangle's key: its centre's place on the curve (ten bits an
	// axis) above its number.
	centre := func(t int) core.Vec3 {
		return verts[idx[3*t]].Pos.Add(verts[idx[3*t+1]].Pos).Add(verts[idx[3*t+2]].Pos)
	}
	var lo, hi core.Vec3
	for t := 0; t < n; t++ {
		if c := centre(t); t == 0 {
			lo, hi = c, c
		} else {
			lo, hi = vec3Min(lo, c), vec3Max(hi, c)
		}
	}
	scale := func(ext float32) float32 {
		if ext > 0 && ext <= math32.MaxFloat32 {
			return 1024 / ext
		}
		return 0 // flat along this axis (or not a number): one cell
	}
	sx, sy, sz := scale(hi.X-lo.X), scale(hi.Y-lo.Y), scale(hi.Z-lo.Z)
	keys, other := make([]uint64, n), make([]uint64, n)
	for t := 0; t < n; t++ {
		c := centre(t)
		code := mortonBits((c.X-lo.X)*sx)<<2 | mortonBits((c.Y-lo.Y)*sy)<<1 | mortonBits((c.Z-lo.Z)*sz)
		keys[t] = code<<32 | uint64(t)
	}
	// Radix sort by the 30 bits, ten at a time (the numbers stay in order
	// among equal places).
	for shift := 32; shift < 62; shift += 10 {
		var count [1025]int
		for _, k := range keys {
			count[(k>>shift)&1023+1]++
		}
		for i := 1; i < len(count); i++ {
			count[i] += count[i-1]
		}
		for _, k := range keys {
			d := (k >> shift) & 1023
			other[count[d]] = k
			count[d]++
		}
		keys, other = other, keys
	}
	b.keys = keys
	if n > 0 {
		b.split(0, 0, n, 61)
	}
	for i, k := range keys {
		b.t.tris[i] = uint32(k)
	}
	return b.t
}

// mortonBits spreads the low ten bits of a cell coordinate (clamped to
// 0…1023) two apart.
func mortonBits(v float32) uint64 {
	x := uint64(min(max(int(v), 0), 1023))
	x = (x | x<<16) & 0x030000ff
	x = (x | x<<8) & 0x0300f00f
	x = (x | x<<4) & 0x030c30c3
	x = (x | x<<2) & 0x09249249
	return x
}

// pickBuild is a tree under construction.
type pickBuild struct {
	t     *pickTree
	verts []Vertex3D
	idx   []uint32
	keys  []uint64 // sorted: place on the curve, triangle number
}

// triBox is a triangle's box. RayTriangle takes a ray a hair outside a
// triangle's edges (its slack, so no ray slips between two triangles) and
// the box test rounds: the box is that much larger, so the tree never
// loses a hit that trying every triangle finds.
func (b *pickBuild) triBox(t uint32) (lo, hi core.Vec3) {
	p0, p1, p2 := b.verts[b.idx[3*t]].Pos, b.verts[b.idx[3*t+1]].Pos, b.verts[b.idx[3*t+2]].Pos
	lo, hi = vec3Min(vec3Min(p0, p1), p2), vec3Max(vec3Max(p0, p1), p2)
	ext := hi.Sub(lo)
	far := vec3Max(vec3Max(lo, hi), vec3Max(lo.Scale(-1), hi.Scale(-1)))
	pad := 1e-4*max(ext.X, ext.Y, ext.Z) + 1e-6*max(far.X, far.Y, far.Z)
	return lo.Sub(core.V3(pad, pad, pad)), hi.Add(core.V3(pad, pad, pad))
}

// split makes node the box of keys[first:end], whose places agree above
// bit: a leaf, or two boxes divided where the highest bit that differs
// among them changes (by count, where the places are all one).
func (b *pickBuild) split(node, first, end, bit int) {
	n := end - first
	if n <= pickLeafTris {
		lo, hi := b.triBox(uint32(b.keys[first]))
		for _, k := range b.keys[first+1 : end] {
			tlo, thi := b.triBox(uint32(k))
			lo, hi = vec3Min(lo, tlo), vec3Max(hi, thi)
		}
		b.t.nodes[node] = pickNode{lo: lo, hi: hi, first: uint32(first), count: uint32(n)}
		return
	}
	mid := first + n/2
	for ; bit >= 32; bit-- {
		mask := uint64(1) << bit
		if b.keys[first]&mask == b.keys[end-1]&mask {
			continue
		}
		// Sorted, and equal above this bit: it is clear up to one place
		// and set from there.
		i, j := first, end-1
		for i < j {
			if h := (i + j) / 2; b.keys[h]&mask == 0 {
				i = h + 1
			} else {
				j = h
			}
		}
		mid = i
		bit--
		break
	}
	child := len(b.t.nodes)
	b.t.nodes = append(b.t.nodes, pickNode{}, pickNode{})
	b.split(child, first, mid, bit)
	b.split(child+1, mid, end, bit)
	l, r := &b.t.nodes[child], &b.t.nodes[child+1]
	b.t.nodes[node] = pickNode{lo: vec3Min(l.lo, r.lo), hi: vec3Max(l.hi, r.hi), first: uint32(child)}
}

func vec3Min(a, b core.Vec3) core.Vec3 {
	if b.X < a.X {
		a.X = b.X
	}
	if b.Y < a.Y {
		a.Y = b.Y
	}
	if b.Z < a.Z {
		a.Z = b.Z
	}
	return a
}

func vec3Max(a, b core.Vec3) core.Vec3 {
	if b.X > a.X {
		a.X = b.X
	}
	if b.Y > a.Y {
		a.Y = b.Y
	}
	if b.Z > a.Z {
		a.Z = b.Z
	}
	return a
}

// rayBox is the slab test with the ray's reciprocal direction: the distance
// at which the ray enters the box and whether it does so before limit. A
// NaN (a ray along a box's face) counts as passing: the triangles decide.
func rayBox(o, inv core.Vec3, lo, hi core.Vec3, limit float32) (float32, bool) {
	t0, t1 := (lo.X-o.X)*inv.X, (hi.X-o.X)*inv.X
	if t0 > t1 {
		t0, t1 = t1, t0
	}
	tmin, tmax := float32(0), limit
	if t0 > tmin {
		tmin = t0
	}
	if t1 < tmax {
		tmax = t1
	}
	t0, t1 = (lo.Y-o.Y)*inv.Y, (hi.Y-o.Y)*inv.Y
	if t0 > t1 {
		t0, t1 = t1, t0
	}
	if t0 > tmin {
		tmin = t0
	}
	if t1 < tmax {
		tmax = t1
	}
	t0, t1 = (lo.Z-o.Z)*inv.Z, (hi.Z-o.Z)*inv.Z
	if t0 > t1 {
		t0, t1 = t1, t0
	}
	if t0 > tmin {
		tmin = t0
	}
	if t1 < tmax {
		tmax = t1
	}
	return tmin, !(tmin > tmax)
}

// ray returns the nearest hit closer than limit and its triangle (of
// equally near ones the first in the mesh's order, as rayTriangles has
// it), or -1.
func (t *pickTree) ray(o, d core.Vec3, verts []Vertex3D, idx []uint32, limit float32) (float32, int) {
	inv := core.V3(1/d.X, 1/d.Y, 1/d.Z)
	best, tri := limit, -1
	if _, ok := rayBox(o, inv, t.nodes[0].lo, t.nodes[0].hi, best); !ok {
		return best, tri
	}
	var stack [pickStack]uint32
	sp := 0
	node := uint32(0)
	for {
		nd := &t.nodes[node]
		if nd.count > 0 {
			for _, k := range t.tris[nd.first : nd.first+nd.count] {
				mt, hit := core.RayTriangle(o, d, verts[idx[3*k]].Pos, verts[idx[3*k+1]].Pos, verts[idx[3*k+2]].Pos)
				if hit && (mt < best || mt == best && tri >= 0 && int(k) < tri) {
					best, tri = mt, int(k)
				}
			}
		} else {
			a, b := nd.first, nd.first+1
			ta, oka := rayBox(o, inv, t.nodes[a].lo, t.nodes[a].hi, best)
			tb, okb := rayBox(o, inv, t.nodes[b].lo, t.nodes[b].hi, best)
			if oka && okb {
				if tb < ta {
					a, b = b, a
				}
				if sp < len(stack) {
					stack[sp] = b // the farther box, for later
					sp++
				}
				node = a
				continue
			}
			if oka {
				node = a
				continue
			}
			if okb {
				node = b
				continue
			}
		}
		// Back to the nearest box left that the best hit has not passed.
		for {
			if sp == 0 {
				return best, tri
			}
			sp--
			node = stack[sp]
			if _, ok := rayBox(o, inv, t.nodes[node].lo, t.nodes[node].hi, best); ok {
				break
			}
		}
	}
}
