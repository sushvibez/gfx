package render

import (
	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// Frustum culling (roadmap G3-08): with Renderer3D.Cull set, a static draw
// whose world bounds lie wholly outside the view's frustum is left out of
// the main (camera) pass.
//
// The rules:
//
//   - The frustum is the view's: Begin's viewProj (WebGPU clip space, z 0
//     to 1), so each view (each Begin) culls against its own camera.
//   - A draw's bounds are its mesh's model-space box transformed by its
//     model matrix (the box around the transformed box). An instanced draw
//     is kept if any instance's bounds may be visible.
//   - The test is conservative: a box is dropped only when it lies wholly
//     behind one plane, so an object touching or straddling the frustum's
//     edge is always drawn, and some boxes near a corner are kept although
//     outside.
//   - Only the main pass culls by the view. A depth pass leaves out what
//     lies wholly outside its own light's volume (outsideLight; an
//     instanced draw by the box around all its instances), never what is
//     merely off screen, which can shadow what is on it; picking still
//     sees every draw. Skinned draws (their pose moves past the mesh's bind-pose
//     box) and lines are never culled.
//   - Draws counts what was queued; CullStats what the main pass tested
//     and left out since Begin.

// CullStats counts a frame's culling.
type CullStats struct {
	Tested int // static draws tested against the frustum
	Culled int // of those, left out of the main pass
}

// CullStats reports the culling since the last Begin.
func (r *Renderer3D) CullStats() CullStats { return r.cullStats }

// frustumPlanes are the six planes (a, b, c, d: inside where
// a·x + b·y + c·z + d ≥ 0) of a WebGPU view-projection matrix
// (column-major).
func frustumPlanes(m core.Mat4) [6][4]float32 {
	row := func(i int) [4]float32 { return [4]float32{m[i], m[4+i], m[8+i], m[12+i]} }
	r0, r1, r2, r3 := row(0), row(1), row(2), row(3)
	add := func(a, b [4]float32, s float32) [4]float32 {
		return [4]float32{a[0] + s*b[0], a[1] + s*b[1], a[2] + s*b[2], a[3] + s*b[3]}
	}
	return [6][4]float32{
		add(r3, r0, 1), add(r3, r0, -1), // left, right
		add(r3, r1, 1), add(r3, r1, -1), // bottom, top
		r2, add(r3, r2, -1), // near (z ≥ 0), far
	}
}

// worldBox is the box around a model-space box transformed by model.
func worldBox(lo, hi core.Vec3, model core.Mat4) (c, e core.Vec3) {
	lc := lo.Add(hi).Scale(0.5)
	le := hi.Sub(lo).Scale(0.5)
	c = core.V3(
		model[0]*lc.X+model[4]*lc.Y+model[8]*lc.Z+model[12],
		model[1]*lc.X+model[5]*lc.Y+model[9]*lc.Z+model[13],
		model[2]*lc.X+model[6]*lc.Y+model[10]*lc.Z+model[14],
	)
	a := math32.Abs
	e = core.V3(
		a(model[0])*le.X+a(model[4])*le.Y+a(model[8])*le.Z,
		a(model[1])*le.X+a(model[5])*le.Y+a(model[9])*le.Z,
		a(model[2])*le.X+a(model[6])*le.Y+a(model[10])*le.Z,
	)
	return c, e
}

// boxOutside reports whether the box (centre c, half extents e) lies
// wholly behind one of the planes.
func boxOutside(planes *[6][4]float32, c, e core.Vec3) bool {
	for _, p := range planes {
		d := p[0]*c.X + p[1]*c.Y + p[2]*c.Z + p[3]
		r := math32.Abs(p[0])*e.X + math32.Abs(p[1])*e.Y + math32.Abs(p[2])*e.Z
		if d+r < 0 {
			return true
		}
	}
	return false
}

// culled reports whether a static draw of mesh at the models is left out
// of the main pass, counting it.
func (r *Renderer3D) culled(mesh *Mesh, models []core.Mat4) bool {
	if !r.Cull || mesh == nil || mesh.lines {
		return false
	}
	lo, hi := mesh.bmin, mesh.bmax
	if lo.X > hi.X || lo.Y > hi.Y || lo.Z > hi.Z {
		return false // no bounds: always drawn
	}
	r.cullStats.Tested++
	for _, m := range models {
		if c, e := worldBox(lo, hi, m); !boxOutside(&r.frustum, c, e) {
			return false
		}
	}
	r.cullStats.Culled++
	return true
}

// unionBox gathers the world box around every instance of an instanced
// draw: each instance's box is the one around the mesh's model-space box
// transformed by its matrix (as worldBox), and the union is their span.
type unionBox struct {
	lc, le core.Vec3 // the mesh's box: centre, half extents
	lo, hi core.Vec3
}

// start takes the mesh's bounds; false when it has none (or NaN ones).
func (u *unionBox) start(mesh *Mesh) bool {
	lo, hi := mesh.bmin, mesh.bmax
	if !(lo.X <= hi.X && lo.Y <= hi.Y && lo.Z <= hi.Z) {
		return false
	}
	u.lc = lo.Add(hi).Scale(0.5)
	u.le = hi.Sub(lo).Scale(0.5)
	inf := math32.Inf(1)
	u.lo, u.hi = core.V3(inf, inf, inf), core.V3(-inf, -inf, -inf)
	return true
}

// add widens the box by one instance.
func (u *unionBox) add(m *core.Mat4) {
	a := math32.Abs
	lc, le := u.lc, u.le
	c := m[0]*lc.X + m[4]*lc.Y + m[8]*lc.Z + m[12]
	e := a(m[0])*le.X + a(m[4])*le.Y + a(m[8])*le.Z
	u.lo.X, u.hi.X = min(u.lo.X, c-e), max(u.hi.X, c+e)
	c = m[1]*lc.X + m[5]*lc.Y + m[9]*lc.Z + m[13]
	e = a(m[1])*le.X + a(m[5])*le.Y + a(m[9])*le.Z
	u.lo.Y, u.hi.Y = min(u.lo.Y, c-e), max(u.hi.Y, c+e)
	c = m[2]*lc.X + m[6]*lc.Y + m[10]*lc.Z + m[14]
	e = a(m[2])*le.X + a(m[6])*le.Y + a(m[10])*le.Z
	u.lo.Z, u.hi.Z = min(u.lo.Z, c-e), max(u.hi.Z, c+e)
}

// box is the union, widened past the rounding of the sums that made it
// (a few parts in a million of its size and distance from the origin), so
// that it holds every instance's vertices and the cull stays on the safe
// side. ok is false when a matrix was not finite: such a draw is not
// culled.
func (u *unionBox) box() (lo, hi core.Vec3, ok bool) {
	pad := func(l, h float32) (float32, float32) {
		p := 4e-6 * (math32.Abs(l) + math32.Abs(h))
		return l - p, h + p
	}
	lo, hi = u.lo, u.hi
	lo.X, hi.X = pad(lo.X, hi.X)
	lo.Y, hi.Y = pad(lo.Y, hi.Y)
	lo.Z, hi.Z = pad(lo.Z, hi.Z)
	fin := func(v float32) bool { return v-v == 0 }
	ok = fin(lo.X) && fin(lo.Y) && fin(lo.Z) && fin(hi.X) && fin(hi.Y) && fin(hi.Z)
	return lo, hi, ok
}
