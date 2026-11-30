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
//   - Only the main pass culls. Shadow passes still draw every caster (an
//     object off screen can shadow what is on it), and picking still sees
//     every draw. Skinned draws (their pose moves past the mesh's bind-pose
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
