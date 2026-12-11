package render

// Ray picking against the 3D frame's draw list: unproject a screen point
// through the camera (ScreenRay), then intersect the retained draws
// (Renderer3D.Pick): every instance of every draw, its world box first,
// then its triangles in model space (Möller–Trumbore) — through the mesh's
// tree (pickbvh.go) when it has one, and for a skinned draw the vertices as
// its joints pose them. Draws are identified by SetPickTag stamps, so a
// click resolves to an application-level part id, not just a submission
// index.
//
// Nothing here runs while a frame is queued or drawn: what a pick needs it
// reads from what the frame keeps anyway (the draw lists, the per-instance
// records, the frame's joint palettes) and builds the rest when asked.

import (
	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// ScreenRay unprojects a window-pixel point into a world-space ray through
// the camera frustum. viewProj is the matrix given to Renderer3D.Begin;
// w, h the viewport pixel size; x, y the point (viewport-relative).
func ScreenRay(viewProj core.Mat4, x, y, w, h float32) (origin, dir core.Vec3, ok bool) {
	inv, ok := viewProj.Inverse()
	if !ok || w <= 0 || h <= 0 {
		return core.Vec3{}, core.Vec3{}, false
	}
	nx := 2*x/w - 1
	ny := 1 - 2*y/h
	unproject := func(z float32) (core.Vec3, bool) {
		p := inv.MulVec4(core.V4(nx, ny, z, 1))
		if p.W == 0 {
			return core.Vec3{}, false
		}
		return core.V3(p.X/p.W, p.Y/p.W, p.Z/p.W), true
	}
	near, ok1 := unproject(0) // WebGPU clip depth is [0,1]
	far, ok2 := unproject(1)
	if !ok1 || !ok2 {
		return core.Vec3{}, core.Vec3{}, false
	}
	d := far.Sub(near)
	if d.Length() == 0 {
		return core.Vec3{}, core.Vec3{}, false
	}
	return near, d.Normalize(), true
}

// RayAABB reports whether the ray hits the axis-aligned box, and the entry
// distance along dir (0 when the origin starts inside). Delegates to core
// (shared with physics queries).
func RayAABB(origin, dir, bmin, bmax core.Vec3) (float32, bool) {
	return core.RayAABB(origin, dir, bmin, bmax)
}

// RayTriangle intersects a ray with triangle abc (Möller–Trumbore,
// both-sided). Delegates to core (shared with physics queries).
func RayTriangle(origin, dir, a, b, c core.Vec3) (float32, bool) {
	return core.RayTriangle(origin, dir, a, b, c)
}

// SetPickTag stamps every subsequently queued draw with tag, so Pick can
// resolve hits to application part ids. Begin resets the stamp to -1.
func (r *Renderer3D) SetPickTag(tag int) { r.pickTag = tag }

// PickHit describes the nearest draw a ray hits.
type PickHit struct {
	Index int       // submission index within the frame's draw list
	Tag   int       // SetPickTag stamp (-1 = untagged)
	T     float32   // world-space distance along the ray
	Point core.Vec3 // world-space hit point

	// Instance is which of an instanced draw's models was hit: the index
	// into the slice DrawInstanced was given (0 for a single draw).
	Instance int
	// Triangle is the triangle hit, counted in the mesh's indices (its
	// corners are indices 3*Triangle … 3*Triangle+2).
	Triangle int
}

// Pick intersects a world-space ray (dir normalized) with the current
// frame's draw list (the draws queued since the last Begin — after Render
// they remain valid until the next Begin, so input handling can pick
// against what was just shown). The nearest world-space hit wins; of an
// instanced draw every instance is tested, and the hit says which.
//
// Skinned geometry is tested in the pose it was drawn in: a GPU-skinned
// draw's vertices are deformed on the CPU for the pick, by the palette the
// frame drew it with, and only when the ray passes the posed bounds; a
// CPU-skinned one is tested against the vertices its buffer holds.
//
// A mesh of 64 triangles or more (pickTreeMin) gets a bounding volume tree the
// first time a ray reaches it, so a pick costs microseconds, not a walk
// over every triangle. The tree is dropped when the mesh's vertices are
// rewritten. Posed skinned geometry has none: its triangles are all tried.
func (r *Renderer3D) Pick(origin, dir core.Vec3) (PickHit, bool) {
	return r.PickWhere(origin, dir, nil)
}

// PickWhere is Pick restricted to draws whose tag passes keep (nil keeps
// every draw): geometry drawn for context — ghosted in an x-ray view, say —
// is then transparent to the ray instead of hiding what is behind it.
func (r *Renderer3D) PickWhere(origin, dir core.Vec3, keep func(tag int) bool) (PickHit, bool) {
	return r.pickWhere(origin, dir, keep, false)
}

// pickWhere is PickWhere; brute tries every triangle of every mesh the ray
// reaches and builds no tree (what the trees are tested against).
func (r *Renderer3D) pickWhere(origin, dir core.Vec3, keep func(tag int) bool, brute bool) (PickHit, bool) {
	q := pickQuery{origin: origin, dir: dir, brute: brute, best: PickHit{T: math32.MaxFloat32}}
	for i := range r.items {
		it := &r.items[i]
		if it.lines || it.mesh == nil || keep != nil && !keep(it.tag) {
			continue
		}
		var pal []core.Mat4
		if it.spal != nil {
			base := it.spal.base
			if i < len(r.pal.bases) {
				base = int(r.pal.bases[i])
			}
			pal = r.pickPalette(it.spal, base)
		}
		if q.draw(it.mesh, &it.model, pal) {
			q.best.Index, q.best.Tag, q.best.Instance = i, it.tag, 0
		}
	}
	// Material draws (DrawMaterial/DrawInstanced) continue the submission
	// indices after the base draw list. Their instances' transforms are the
	// leading matrices of the frame's per-instance records.
	for i := range r.mitems {
		it := &r.mitems[i]
		if it.mesh == nil || it.mesh.lines || keep != nil && !keep(it.tag) {
			continue
		}
		var pal []core.Mat4
		for k := 0; k < it.count; k++ {
			off := (it.base + k) * matDrawFloats
			if off+matDrawFloats > len(r.mdata) {
				break
			}
			if it.spal != nil && k == 0 {
				pal = r.pickPalette(it.spal, int(r.mdata[off+matDrawFloats-1]))
			}
			if q.draw(it.mesh, (*core.Mat4)(r.mdata[off:off+16]), pal) {
				q.best.Index, q.best.Tag, q.best.Instance = len(r.items)+i, it.tag, k
			}
		}
	}
	return q.best, q.found
}

// pickPalette is the joint palette a skinned draw was drawn with: the
// frame's copy at base (the pose of that draw, whatever the model was posed
// into since), or the palette's own matrices where the frame holds none.
func (r *Renderer3D) pickPalette(p *skinPalette, base int) []core.Mat4 {
	n := len(p.mats)
	if f := &r.pal; !f.own && n > 0 && base >= 0 && base+n <= len(f.data) {
		return f.data[base : base+n]
	}
	return p.mats
}

// pickQuery is one ray through the frame, and the nearest hit so far.
type pickQuery struct {
	origin, dir core.Vec3
	brute       bool
	best        PickHit
	found       bool
}

// draw tries one mesh under one transform (pal: the palette that poses it,
// nil when it is not skinned on the GPU) and reports whether it gave a
// nearer hit, whose T, Point and Triangle it has then set.
func (q *pickQuery) draw(mesh *Mesh, model *core.Mat4, pal []core.Mat4) bool {
	if len(mesh.idx) < 3 || len(mesh.verts) == 0 {
		return false
	}
	skinned := len(pal) > 0 && len(mesh.joints) == len(mesh.verts) && len(mesh.weights) == len(mesh.verts)
	g := mesh.pickState()
	// The world box of what is drawn: nothing behind the best hit, or
	// beside the ray, goes further (no matrix inverse, no vertex read).
	var lo, hi core.Vec3
	switch {
	case skinned:
		lo, hi = g.posedBounds(mesh, pal)
	case mesh.shown != nil:
		lo, hi = g.shownBounds(mesh)
	default:
		lo, hi = mesh.bmin, mesh.bmax
	}
	c, e := worldBox(lo, hi, *model)
	if entry, hit := core.RayAABB(q.origin, q.dir, c.Sub(e), c.Add(e)); !hit || entry >= q.best.T {
		return false
	}
	// Model-space ray: transform origin as a point, direction as a vector
	// (no translation). Non-uniform scale is fine: a distance t along the
	// world ray is t*scale along the model-space one, so the nearest hit in
	// model space is the nearest in the world.
	inv, ok := model.Inverse()
	if !ok {
		return false
	}
	mo := inv.MulPoint(q.origin)
	md4 := inv.MulVec4(core.V4(q.dir.X, q.dir.Y, q.dir.Z, 0))
	md := core.V3(md4.X, md4.Y, md4.Z)
	scale := md.Length()
	if scale == 0 {
		return false
	}
	mdn := md.Scale(1 / scale)
	limit := q.best.T * scale // +Inf before the first hit
	if q.best.T == math32.MaxFloat32 {
		limit = math32.Inf(1)
	}

	var mt float32
	tri := -1
	switch {
	case skinned:
		mt, tri = rayTrianglesPos(mo, mdn, g.posed(mesh, pal), mesh.idx, limit)
	default:
		verts := mesh.verts
		if mesh.shown != nil {
			verts = mesh.shown
		}
		if tree := g.tree(mesh, verts, q.brute); tree != nil {
			mt, tri = tree.ray(mo, mdn, verts, mesh.idx, limit)
		} else {
			mt, tri = rayTriangles(mo, mdn, verts, mesh.idx, limit)
		}
	}
	if tri < 0 {
		return false
	}
	// World distance: transform the model-space hit point back.
	wp := model.MulPoint(mo.Add(mdn.Scale(mt)))
	wt := wp.Sub(q.origin).Dot(q.dir)
	if wt <= 0 || wt >= q.best.T {
		return false
	}
	q.best.T, q.best.Point, q.best.Triangle = wt, wp, tri
	q.found = true
	return true
}

// rayTriangles tries every triangle and returns the nearest hit closer than
// limit (the first of equally near ones), or -1.
func rayTriangles(o, d core.Vec3, verts []Vertex3D, idx []uint32, limit float32) (float32, int) {
	best, tri := limit, -1
	for t := 0; t+2 < len(idx); t += 3 {
		if mt, hit := core.RayTriangle(o, d, verts[idx[t]].Pos, verts[idx[t+1]].Pos, verts[idx[t+2]].Pos); hit && mt < best {
			best, tri = mt, t/3
		}
	}
	return best, tri
}

// rayTrianglesPos is rayTriangles over bare positions (posed vertices).
func rayTrianglesPos(o, d core.Vec3, pos []core.Vec3, idx []uint32, limit float32) (float32, int) {
	best, tri := limit, -1
	for t := 0; t+2 < len(idx); t += 3 {
		if mt, hit := core.RayTriangle(o, d, pos[idx[t]], pos[idx[t+1]], pos[idx[t+2]]); hit && mt < best {
			best, tri = mt, t/3
		}
	}
	return best, tri
}

// meshPick is what picking has built for a mesh, the first time a ray
// reached it (Mesh.pick): nothing a frame without a pick pays for.
type meshPick struct {
	// version is the Mesh.version the tree, the count and the shown bounds
	// belong to: a rewrite of the vertices (Mesh.rewritten) leaves them
	// behind.
	version uint32
	bvh     *pickTree
	picks   int // rays that reached these vertices' triangles
	// The bounds of the vertices the buffer holds in place of Mesh.verts.
	smin, smax core.Vec3
	sok        bool

	// Skinned on the GPU: the bind-space box of the vertices each joint
	// moves, whether some vertex follows no joint (the skinning matrix of
	// one is zero: it sits on the origin), and the vertices as the palette
	// pal posed them.
	jbox      []jointBox
	jboxDone  bool
	unbound   bool
	pal       []core.Mat4
	pos       []core.Vec3
	posedDone bool
	packed    []skinMat
}

// pickTreeMin is the triangle count from which a mesh gets a tree: below
// it trying them all costs about what walking a tree does.
const pickTreeMin = 64

func (m *Mesh) pickState() *meshPick {
	g := m.pick
	if g == nil {
		g = &meshPick{version: m.version}
		m.pick = g
	}
	if g.version != m.version {
		g.version, g.bvh, g.picks, g.sok = m.version, nil, 0, false
	}
	return g
}

// rewritten records that the vertex buffer now holds verts (the same count,
// the same indices): what picking tests from here on, without the tree made
// from the vertices before.
func (m *Mesh) rewritten(verts []Vertex3D) {
	m.shown = verts
	m.version++
}

// shownBounds is the box of the vertices the buffer holds.
func (g *meshPick) shownBounds(m *Mesh) (lo, hi core.Vec3) {
	if !g.sok {
		g.smin, g.smax = m.shown[0].Pos, m.shown[0].Pos
		for i := range m.shown[1:] {
			p := m.shown[i+1].Pos
			g.smin = core.V3(min(g.smin.X, p.X), min(g.smin.Y, p.Y), min(g.smin.Z, p.Z))
			g.smax = core.V3(max(g.smax.X, p.X), max(g.smax.Y, p.Y), max(g.smax.Z, p.Z))
		}
		g.sok = true
	}
	return g.smin, g.smax
}

// tree returns the mesh's tree over verts, building it when it is due: on
// the first ray to reach a mesh whose vertices were never rewritten, and on
// the second to reach rewritten ones as they stand — vertices rewritten
// every frame (CPU skinning, a dissolve) would have a tree built per pick
// and used once, which costs more than trying every triangle.
func (g *meshPick) tree(m *Mesh, verts []Vertex3D, brute bool) *pickTree {
	if brute || len(m.idx)/3 < pickTreeMin {
		return nil
	}
	if g.bvh == nil {
		g.picks++
		if m.version != 0 && g.picks < 2 {
			return nil
		}
		g.bvh = buildPickTree(verts, m.idx)
	}
	return g.bvh
}

// posedBounds is the model-space box of a skinned mesh under a palette:
// each joint's vertices' box carried by that joint (a skinned vertex is a
// weighted mean of its joints' images of it, so it lies in their hull).
func (g *meshPick) posedBounds(m *Mesh, pal []core.Mat4) (lo, hi core.Vec3) {
	if !g.jboxDone {
		g.jboxDone = true
		for v := range m.verts {
			p := m.verts[v].Pos
			bound := false
			for k := 0; k < 4; k++ {
				j := int(m.joints[v][k])
				if m.weights[v][k] == 0 {
					continue
				}
				bound = true
				for len(g.jbox) <= j {
					g.jbox = append(g.jbox, jointBox{})
				}
				b := &g.jbox[j]
				if !b.ok {
					b.lo, b.hi, b.ok = p, p, true
					continue
				}
				b.lo = core.V3(min(b.lo.X, p.X), min(b.lo.Y, p.Y), min(b.lo.Z, p.Z))
				b.hi = core.V3(max(b.hi.X, p.X), max(b.hi.Y, p.Y), max(b.hi.Z, p.Z))
			}
			if !bound {
				g.unbound = true
			}
		}
	}
	first := true
	add := func(p core.Vec3) {
		if first {
			lo, hi, first = p, p, false
			return
		}
		lo = core.V3(min(lo.X, p.X), min(lo.Y, p.Y), min(lo.Z, p.Z))
		hi = core.V3(max(hi.X, p.X), max(hi.Y, p.Y), max(hi.Z, p.Z))
	}
	if g.unbound {
		add(core.Vec3{})
	}
	for j := range g.jbox {
		b := &g.jbox[j]
		if !b.ok {
			continue
		}
		if j >= len(pal) {
			add(core.Vec3{}) // no such joint: the skinner leaves it out
			continue
		}
		c, e := worldBox(b.lo, b.hi, pal[j])
		add(c.Sub(e))
		add(c.Add(e))
	}
	// A weighted mean's rounding can leave the hull by a hair.
	pad := (hi.Sub(lo).Length() + lo.Length() + hi.Length()) * 1e-5
	return lo.Sub(core.V3(pad, pad, pad)), hi.Add(core.V3(pad, pad, pad))
}

// posed returns the mesh's vertex positions under a palette: skinned here
// the way skinVertices and the vertex shader do it, and kept until a pick
// comes with another pose (a pointer resting on a figure that stands still
// skins it once).
func (g *meshPick) posed(m *Mesh, pal []core.Mat4) []core.Vec3 {
	if g.posedDone && len(g.pal) == len(pal) && samePalette(g.pal, 0, pal) {
		return g.pos
	}
	g.pal = append(g.pal[:0], pal...)
	g.packed = packPalette(g.packed, pal)
	if len(g.pos) != len(m.verts) {
		g.pos = make([]core.Vec3, len(m.verts))
	}
	pack := g.packed
	for i := range m.verts {
		w, j := &m.weights[i], &m.joints[i]
		var s skinMat
		for c := 0; c < 4; c++ {
			wc, jc := w[c], int(j[c])
			if wc == 0 || jc >= len(pack) {
				continue
			}
			p := &pack[jc]
			for k := range s {
				s[k] += p[k] * wc
			}
		}
		p := m.verts[i].Pos
		g.pos[i] = core.Vec3{
			X: s[0]*p.X + s[3]*p.Y + s[6]*p.Z + s[9],
			Y: s[1]*p.X + s[4]*p.Y + s[7]*p.Z + s[10],
			Z: s[2]*p.X + s[5]*p.Y + s[8]*p.Z + s[11],
		}
	}
	g.posedDone = true
	return g.pos
}
