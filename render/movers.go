package render

// Movers: where on the screen things move by themselves this frame.
//
// Post's temporal anti-aliasing follows the camera, not the things in front
// of it (there are no motion vectors), and it lets a pixel whose nearest
// surface keeps changing hold its history unclipped: that is what keeps a
// needle thinner than a pixel steady (post_taa.go). The outline of a
// walking figure changes pixels again and again too, and held there the
// history is the figure where it has left (a trail of dots behind it) and
// the background where it has arrived (dots of the wall on its body). So
// the renderer keeps, each frame, the screen rectangles of what it knows to
// move — every skinned model it draws, and whatever the application names
// with Mover — and Post never holds inside them.
//
// A frame that writes motion vectors (velocity.go) knows this per pixel for
// its material draws, and Post then leaves out the rectangles of the models
// drawn wholly through them (moverSet.vel): the rectangles remain for what
// has no motion vectors, the plain Draw* path (CPU-skinned models among it)
// and what Mover names.

import "github.com/sushvibez/gfx/core"

// maxMovers is how many rectangles a frame keeps apart; more are merged
// into the ones they enlarge least.
const maxMovers = 8

// moverSet is a frame's rectangles, each (u0, v0, u1, v1) in the picture's
// uv (v down), unjittered.
type moverSet struct {
	n int
	r [maxMovers]core.Vec4
	// vel: the rectangle is of things whose motion vectors a frame that
	// writes them holds, pixel by pixel.
	vel [maxMovers]bool
}

func (s *moverSet) add(b core.Vec4, vel bool) {
	if s.n < maxMovers {
		s.r[s.n], s.vel[s.n] = b, vel
		s.n++
		return
	}
	area := func(b core.Vec4) float32 { return (b.Z - b.X) * (b.W - b.Y) }
	union := func(a, b core.Vec4) core.Vec4 {
		return core.V4(min(a.X, b.X), min(a.Y, b.Y), max(a.Z, b.Z), max(a.W, b.W))
	}
	best, grow := 0, float32(0)
	for i := range s.r {
		if g := area(union(s.r[i], b)) - area(s.r[i]); i == 0 || g < grow {
			best, grow = i, g
		}
	}
	s.r[best] = union(s.r[best], b)
	s.vel[best] = s.vel[best] && vel
}

// moverAcc gathers one mover's points into its rectangle.
type moverAcc struct {
	lo, hi        [2]float32 // NDC
	front, behind bool       // a point lay in front of the eye, behind it
}

func (r *Renderer3D) moverBegin() { r.mover = moverAcc{} }

// moverPoint adds a world point of the mover being gathered.
func (r *Renderer3D) moverPoint(p core.Vec3) {
	c := r.viewProj.MulVec4(core.V4(p.X, p.Y, p.Z, 1))
	a := &r.mover
	if c.W <= 1e-4 {
		a.behind = true
		return
	}
	x, y := c.X/c.W, c.Y/c.W
	if !a.front {
		a.lo, a.hi, a.front = [2]float32{x, y}, [2]float32{x, y}, true
		return
	}
	a.lo = [2]float32{min(a.lo[0], x), min(a.lo[1], y)}
	a.hi = [2]float32{max(a.hi[0], x), max(a.hi[1], y)}
}

// moverBox adds the corners of a box under a transform.
func (r *Renderer3D) moverBox(m core.Mat4, lo, hi core.Vec3) {
	for i := 0; i < 8; i++ {
		r.moverPoint(m.MulPoint(core.V3(pick(i&1, lo.X, hi.X), pick(i>>1&1, lo.Y, hi.Y), pick(i>>2, lo.Z, hi.Z))))
	}
}

// moverEnd keeps the gathered mover's rectangle, if any of it is on screen.
// vel: every pixel of it has motion vectors in a frame that writes them.
func (r *Renderer3D) moverEnd(vel bool) {
	a := r.mover
	if !a.front {
		return
	}
	b := core.V4(a.lo[0]*0.5+0.5, 0.5-a.hi[1]*0.5, a.hi[0]*0.5+0.5, 0.5-a.lo[1]*0.5)
	if a.behind {
		b = core.V4(0, 0, 1, 1) // it passes the eye: anywhere
	}
	if b.X > 1 || b.Y > 1 || b.Z < 0 || b.W < 0 {
		return
	}
	r.movers.add(core.V4(max(b.X, 0), max(b.Y, 0), min(b.Z, 1), min(b.W, 1)), vel)
}

// Mover says that what lies in the world box lo…hi moves by itself this
// frame (a door swinging, a thrown thing, a vehicle: anything the camera's
// own motion does not explain), after Begin. Post's temporal anti-aliasing
// then holds its history there to what the frame shows, so the thing leaves
// no trail (see PostSettings.TAAMovers, which does the same for the whole
// picture). Skinned models are movers without being named. A frame keeps
// eight such places apart and merges the rest.
func (r *Renderer3D) Mover(lo, hi core.Vec3) {
	r.moverBegin()
	r.moverBox(core.Mat4Identity(), lo, hi)
	r.moverEnd(false)
}

// jointBox is the box, in the mesh's bind space, of the vertices a joint
// moves.
type jointBox struct {
	lo, hi core.Vec3
	ok     bool
}

// jointBoxes is, for every skin, its joints' boxes: made on first use.
func (m *Model) jointBoxes() [][]jointBox {
	if m.jbox != nil {
		return m.jbox
	}
	m.jbox = make([][]jointBox, len(m.skins))
	for si := range m.skins {
		m.jbox[si] = make([]jointBox, len(m.skins[si].Joints))
	}
	for i := range m.items {
		it := &m.items[i]
		if it.skin < 0 || it.skin >= len(m.skins) || len(it.joints) != len(it.base) || len(it.weights) != len(it.base) {
			continue
		}
		boxes := m.jbox[it.skin]
		for v := range it.base {
			p := it.base[v].Pos
			for k := 0; k < 4; k++ {
				j := int(it.joints[v][k])
				if it.weights[v][k] <= 0 || j >= len(boxes) {
					continue
				}
				b := &boxes[j]
				if !b.ok {
					b.lo, b.hi, b.ok = p, p, true
					continue
				}
				b.lo = core.V3(min(b.lo.X, p.X), min(b.lo.Y, p.Y), min(b.lo.Z, p.Z))
				b.hi = core.V3(max(b.hi.X, p.X), max(b.hi.Y, p.Y), max(b.hi.Z, p.Z))
			}
		}
	}
	return m.jbox
}

// markMover tells the renderer where a skinned model drawn under transform
// lies in its pose: each joint's vertices' box carried by that joint (a
// skinned vertex is a weighted mean of those, so it lies within their
// hull), and the model's other meshes as they are. vel: all of it was drawn
// through the material pipelines, which write motion vectors when asked.
func (m *Model) markMover(r *Renderer3D, transform core.Mat4, vel bool) {
	boxes := m.jointBoxes()
	r.moverBegin()
	for si := range m.skins {
		m.palette = jointPalette(&m.skins[si], m.worlds, m.palette)
		for j, b := range boxes[si] {
			if b.ok {
				r.moverBox(transform.Mul(m.palette[j]), b.lo, b.hi)
			}
		}
	}
	for i := range m.items {
		it := &m.items[i]
		if it.skin < 0 || len(it.joints) != len(it.base) {
			r.moverBox(transform.Mul(it.world), it.mesh.bmin, it.mesh.bmax)
		}
	}
	r.moverEnd(vel)
}
