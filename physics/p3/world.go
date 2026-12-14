package p3

// World: bodies (static ones, triggers, and dynamic ones, see
// dynamics.go) in flat slices addressed by generation handles, with an
// AABB BVH for query acceleration. Adding or removing a body rebuilds the
// tree; moving one refits the boxes above it, until the tree has become
// loose enough to rebuild (refresh).

import (
	"slices"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// Layer is a collision-category bitmask; queries match bodies where
// (query mask & body layer) != 0.
type Layer uint32

// LayerAll matches every body.
const LayerAll Layer = ^Layer(0)

// BodyID is a generation handle: stale ids (removed bodies) never alias.
type BodyID struct {
	index int32
	gen   uint32
}

// NilBody is the zero handle (never valid).
var NilBody = BodyID{index: -1}

type body struct {
	gen     uint32
	live    bool
	trigger bool // area volume: overlap events only, invisible to solid queries
	moved   bool // listed in World.moved
	shape   Shape
	pos     core.Vec3
	rot     core.Quat
	inv     core.Quat // conjugate, cached
	layer   Layer
	bmin    core.Vec3 // world AABB
	bmax    core.Vec3

	mat    Material
	hasMat bool // it was given one; a dynamic body always is

	dyn *dynBody // nil for static/kinematic bodies
}

// World holds bodies and answers queries.
type World struct {
	bodies []body
	free   []int32
	bvh    worldBVH
	dirty  bool    // bodies were added or removed: the tree must be rebuilt
	moved  []int32 // bodies whose boxes changed since the last refresh
	near   []int32 // overlapping's result, reused

	gravity    core.Vec3
	hasGravity bool

	// Warm-start contact cache (solver.go), keyed by body-index pair.
	contactCache []cachedManifold
	contactIdx   map[uint64]int32

	// awake lists the dynamic bodies that are not asleep. It may name a body
	// twice or one that is gone, until sortAwake puts it in order.
	awake     []int32
	pairs     []uint64   // collectManifolds' scratch
	manifolds []manifold // and its result, both reused
	jointRows []jointRow // prepareJoints' result, reused
	still     dynBody    // every static body's motion to the solver: none

	// Scratch for island-based sleeping (dynamics.go), reused per step.
	islandParent []int32
	islandBusy   []bool

	joints    []joint // joints.go
	jointFree []int32
	castSkip  *body // a body CastSphere ignores (its own sweep)
	noCCD     bool  // tests: the plain step, to show what the sweep prevents
	// Swept counts the steps' continuous-collision stops (joints.go).
	Swept int
}

// NewWorld returns an empty world.
func NewWorld() *World { return &World{dirty: true} }

// AddBody inserts a static body and returns its handle.
func (w *World) AddBody(shape Shape, pos core.Vec3, rot core.Quat, layer Layer) BodyID {
	return w.add(shape, pos, rot, layer, false)
}

// AddTrigger inserts an area volume: it never blocks rays, casts or solid
// overlaps — only OverlapTriggers / TriggerEvents see it.
func (w *World) AddTrigger(shape Shape, pos core.Vec3, rot core.Quat, layer Layer) BodyID {
	return w.add(shape, pos, rot, layer, true)
}

func (w *World) add(shape Shape, pos core.Vec3, rot core.Quat, layer Layer, trigger bool) BodyID {
	var idx int32
	if n := len(w.free); n > 0 {
		idx = w.free[n-1]
		w.free = w.free[:n-1]
	} else {
		w.bodies = append(w.bodies, body{})
		idx = int32(len(w.bodies) - 1)
	}
	b := &w.bodies[idx]
	b.gen++
	b.live = true
	b.dyn = nil
	b.mat, b.hasMat = Material{}, false
	b.trigger = trigger
	b.shape = shape
	b.layer = layer
	w.dirty = true
	w.setPose(idx, pos, rot)
	return BodyID{index: idx, gen: b.gen}
}

// RemoveBody deletes a body (stale handles are ignored).
func (w *World) RemoveBody(id BodyID) {
	if b := w.get(id); b != nil {
		w.releaseJoints(id)
		// Its cached contacts go too: a body reusing the slot must not be
		// warm-started with this one's impulses.
		for k := range w.contactIdx {
			if int32(k>>32) == id.index || int32(k&0xffffffff) == id.index {
				delete(w.contactIdx, k)
			}
		}
		b.live = false
		w.free = append(w.free, id.index)
		w.dirty = true
	}
}

// SetPose moves a body.
func (w *World) SetPose(id BodyID, pos core.Vec3, rot core.Quat) {
	if w.get(id) != nil {
		w.setPose(id.index, pos, rot)
	}
}

// Pose returns a body's position and rotation.
func (w *World) Pose(id BodyID) (core.Vec3, core.Quat, bool) {
	if b := w.get(id); b != nil {
		return b.pos, b.rot, true
	}
	return core.Vec3{}, core.QuatIdentity(), false
}

// Shape returns a body's shape.
func (w *World) Shape(id BodyID) (Shape, bool) {
	if b := w.get(id); b != nil {
		return b.shape, true
	}
	return Shape{}, false
}

// SetShape gives a body another shape, in place and keeping its handle. A
// dynamic one keeps its mass, with the inertia of the new shape, and takes
// only those AddDynamicBody does: for any other, nothing changes and it
// returns false. It wakes the body, but not what rests on it.
func (w *World) SetShape(id BodyID, shape Shape) bool {
	b := w.get(id)
	if b == nil || b.dyn != nil && shape.Kind != KindSphere && shape.Kind != KindBox {
		return false
	}
	b.shape = shape
	if b.dyn != nil {
		b.dyn.invIL = invInertia(shape, 1/b.dyn.invMass)
		w.wake(id.index)
	}
	w.setPose(id.index, b.pos, b.rot)
	return true
}

func (w *World) get(id BodyID) *body {
	if id.index < 0 || int(id.index) >= len(w.bodies) {
		return nil
	}
	b := &w.bodies[id.index]
	if !b.live || b.gen != id.gen {
		return nil
	}
	return b
}

func (w *World) setPose(bi int32, pos core.Vec3, rot core.Quat) {
	b := &w.bodies[bi]
	if !b.moved {
		b.moved = true
		w.moved = append(w.moved, bi)
	}
	b.pos = pos
	b.rot = rot.Normalize()
	b.inv = b.rot.Conjugate()
	// World AABB: rotate the local box's 8 corners (conservative and exact
	// enough; meshes get their own tight triangle BVH inside).
	lmin, lmax := b.shape.localAABB()
	bmin := core.V3(math32.MaxFloat32, math32.MaxFloat32, math32.MaxFloat32)
	bmax := bmin.Scale(-1)
	for i := 0; i < 8; i++ {
		c := core.V3(pick(i&1 == 0, lmin.X, lmax.X), pick(i&2 == 0, lmin.Y, lmax.Y), pick(i&4 == 0, lmin.Z, lmax.Z))
		p := b.rot.Rotate(c).Add(pos)
		bmin = vmin(bmin, p)
		bmax = vmax(bmax, p)
	}
	b.bmin, b.bmax = bmin, bmax
}

func pick(cond bool, a, b float32) float32 {
	if cond {
		return a
	}
	return b
}

// toLocal carries a world point into a body's model space.
func (b *body) toLocal(p core.Vec3) core.Vec3 { return b.inv.Rotate(p.Sub(b.pos)) }

// toWorld carries a model-space point back to world space.
func (b *body) toWorld(p core.Vec3) core.Vec3 { return b.rot.Rotate(p).Add(b.pos) }

// ---- world BVH over body AABBs ----

type worldBVH struct {
	nodes  []meshNode // reuse the node layout (start/n index w.order)
	parent []int32    // each node's parent, -1 for the root
	order  []int32    // body indices
	leaf   []int32    // the leaf each body is in, by body index
	keys   []bvhKey   // buildBVH's sort scratch, kept between rebuilds

	// How far refits have loosened the tree: the summed surface of its
	// boxes, the least that has been since the build, and the bodies
	// refitted since then.
	area, tight float64
	refits      int
	builds      int // times the tree was built
}

// The tree is rebuilt when its boxes' summed surface passes looseTree times
// the least it has been, which is when queries begin to visit more of it
// than they need to. The surface misses bodies that mix while they draw
// together, so it is also rebuilt after every body has been refitted
// staleTree times over.
const (
	looseTree = 1.5
	staleTree = 16
)

// bvhKey is one body of a span being split: its centre on the split axis
// and where it stood in the span before sorting.
type bvhKey struct {
	key       float32
	pos, body int32
}

// refresh brings the BVH up to date with the bodies.
func (w *World) refresh() {
	if !w.dirty {
		if len(w.moved) == 0 {
			return
		}
		w.refit()
		t := &w.bvh
		if t.area <= looseTree*t.tight && t.refits <= staleTree*len(t.order) {
			return
		}
	}
	for _, bi := range w.moved {
		w.bodies[bi].moved = false
	}
	w.moved = w.moved[:0]
	w.dirty = false
	w.bvh.builds++
	w.bvh.nodes = w.bvh.nodes[:0]
	w.bvh.parent = w.bvh.parent[:0]
	if n := len(w.bodies); cap(w.bvh.leaf) < n {
		w.bvh.leaf = make([]int32, n, 2*n)
	} else {
		w.bvh.leaf = w.bvh.leaf[:n]
	}
	w.bvh.order = w.bvh.order[:0]
	for i := range w.bodies {
		if w.bodies[i].live {
			w.bvh.order = append(w.bvh.order, int32(i))
		}
	}
	w.bvh.area = 0
	if len(w.bvh.order) > 0 {
		w.buildBVH(0, int32(len(w.bvh.order)), -1)
	}
	w.bvh.tight, w.bvh.refits = w.bvh.area, 0
}

// refit recomputes the boxes above the moved bodies: from each one's leaf up
// to the first box that does not change, or, when many moved, every box once.
// A parent comes before its children in nodes, so the last to first order
// has the children ready.
func (w *World) refit() {
	t := &w.bvh
	all := len(w.moved) > len(t.order)/8
	for _, bi := range w.moved {
		w.bodies[bi].moved = false
		if all {
			continue
		}
		for ni := t.leaf[bi]; ni >= 0 && w.refitNode(ni); {
			ni = t.parent[ni]
		}
	}
	if all {
		for ni := len(t.nodes) - 1; ni >= 0; ni-- {
			w.refitNode(int32(ni))
		}
	}
	t.refits += len(w.moved)
	t.tight = min(t.tight, t.area)
	w.moved = w.moved[:0]
}

// refitNode recomputes one box from what is in it and reports whether it
// changed.
func (w *World) refitNode(ni int32) bool {
	t := &w.bvh
	nd := &t.nodes[ni]
	var bmin, bmax core.Vec3
	if nd.left < 0 {
		b := &w.bodies[t.order[nd.start]]
		bmin, bmax = b.bmin, b.bmax
		for _, bi := range t.order[nd.start+1 : nd.start+nd.n] {
			b = &w.bodies[bi]
			bmin, bmax = vmin(bmin, b.bmin), vmax(bmax, b.bmax)
		}
	} else {
		l, r := &t.nodes[nd.left], &t.nodes[nd.right]
		bmin, bmax = vmin(l.bmin, r.bmin), vmax(l.bmax, r.bmax)
	}
	if bmin == nd.bmin && bmax == nd.bmax {
		return false
	}
	t.area += boxArea(bmin, bmax) - boxArea(nd.bmin, nd.bmax)
	nd.bmin, nd.bmax = bmin, bmax
	return true
}

// boxArea is half the surface of a box.
func boxArea(bmin, bmax core.Vec3) float64 {
	d := bmax.Sub(bmin)
	x, y, z := float64(d.X), float64(d.Y), float64(d.Z)
	return x*y + y*z + z*x
}

func (w *World) buildBVH(start, n, parent int32) int32 {
	self := int32(len(w.bvh.nodes))
	w.bvh.nodes = append(w.bvh.nodes, meshNode{left: -1, right: -1})
	w.bvh.parent = append(w.bvh.parent, parent)
	bmin := core.V3(math32.MaxFloat32, math32.MaxFloat32, math32.MaxFloat32)
	bmax := bmin.Scale(-1)
	for i := start; i < start+n; i++ {
		b := &w.bodies[w.bvh.order[i]]
		bmin = vmin(bmin, b.bmin)
		bmax = vmax(bmax, b.bmax)
	}
	nd := &w.bvh.nodes[self]
	nd.bmin, nd.bmax = bmin, bmax
	w.bvh.area += boxArea(bmin, bmax)
	if n <= 2 {
		nd.start, nd.n = start, n
		for _, bi := range w.bvh.order[start : start+n] {
			w.bvh.leaf[bi] = self
		}
		return self
	}
	ext := bmax.Sub(bmin)
	axis := 0
	if ext.Y > ext.X {
		axis = 1
	}
	if ext.Z > ext.X && ext.Z > ext.Y {
		axis = 2
	}
	span := w.bvh.order[start : start+n]
	// Sort by body AABB center on the chosen axis.
	key := func(bi int32) float32 {
		b := &w.bodies[bi]
		switch axis {
		case 0:
			return b.bmin.X + b.bmax.X
		case 1:
			return b.bmin.Y + b.bmax.Y
		}
		return b.bmin.Z + b.bmax.Z
	}
	// Sorted through keys computed once, with the position in the span as
	// the tie-break: bodies level on the axis keep their order, so the tree
	// (and with it the order queries visit bodies in) is the one the
	// insertion sort this replaced built, without its quadratic cost.
	keys := w.bvh.keys[:0]
	for i, bi := range span {
		keys = append(keys, bvhKey{key(bi), int32(i), bi})
	}
	slices.SortFunc(keys, func(a, b bvhKey) int {
		switch {
		case a.key < b.key:
			return -1
		case a.key > b.key:
			return 1
		}
		return int(a.pos - b.pos)
	})
	for i := range keys {
		span[i] = keys[i].body
	}
	w.bvh.keys = keys
	half := n / 2
	l := w.buildBVH(start, half, self)
	r := w.buildBVH(start+half, n-half, self)
	nd = &w.bvh.nodes[self]
	nd.left, nd.right = l, r
	return self
}

// walkBVH visits every live body whose AABB the visitor accepts. accept
// prunes subtrees by their bounds; visit receives body indices.
func (w *World) walkBVH(accept func(bmin, bmax core.Vec3) bool, visit func(bi int32)) {
	if len(w.bvh.nodes) == 0 {
		return
	}
	var stack [64]int32
	sp := 0
	stack[sp] = 0
	sp++
	for sp > 0 {
		sp--
		nd := &w.bvh.nodes[stack[sp]]
		if !accept(nd.bmin, nd.bmax) {
			continue
		}
		if nd.left < 0 {
			for i := nd.start; i < nd.start+nd.n; i++ {
				visit(w.bvh.order[i])
			}
			continue
		}
		if sp+2 <= len(stack) {
			stack[sp] = nd.left
			stack[sp+1] = nd.right
			sp += 2
		}
	}
}

// overlapping lists, in index order, the solid bodies other than bi that
// share a layer with it and whose boxes come within skin of its box. The
// order is the bodies' own, not the tree's, so the contacts of a step and
// the order they are solved in do not depend on how the tree was built.
// The result is valid until the next call.
func (w *World) overlapping(bi int32, skin float32) []int32 {
	a := &w.bodies[bi]
	amin := a.bmin.Sub(core.V3(skin, skin, skin))
	amax := a.bmax.Add(core.V3(skin, skin, skin))
	meets := func(bmin, bmax core.Vec3) bool {
		return bmin.X <= amax.X && bmax.X >= amin.X &&
			bmin.Y <= amax.Y && bmax.Y >= amin.Y &&
			bmin.Z <= amax.Z && bmax.Z >= amin.Z
	}
	w.near = w.near[:0]
	w.walkBVH(meets, func(oi int32) {
		// A leaf holds two bodies: the box that let us in may be the other's.
		if b := &w.bodies[oi]; oi != bi && !b.trigger && a.layer&b.layer != 0 && meets(b.bmin, b.bmax) {
			w.near = append(w.near, oi)
		}
	})
	slices.Sort(w.near)
	return w.near
}
