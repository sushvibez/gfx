// Package scene2d is the 2D gameplay scene (roadmap G2-01): a tree of
// nodes with local transforms that compose into world transforms, and an
// orthographic camera that maps the world onto the screen.
//
// # Conventions
//
//   - World space: x points right, y points UP, angles are radians
//     counter-clockwise. A world unit is whatever the game says (a metre,
//     a tile); the camera says how many pixels it is.
//   - Screen space: logical pixels, the ui package's units: the origin is
//     the top-left of the viewport, x right, y DOWN.
//   - Pixel space: physical framebuffer pixels, screen space times the
//     window's DPI scale (Camera.Scale, which may be non-integer: 1.25,
//     1.5, 2.25).
//   - At zoom 1 one world unit is Camera.PixelsPerUnit logical pixels;
//     zoom 2 shows everything twice as large. The camera's position is
//     the world point at the centre of the viewport, and its rotation
//     turns the view counter-clockwise (the world appears to turn
//     clockwise).
//
// Transforms are render.Affine2 (x' = A*x + C*y + E, y' = B*x + D*y + F),
// so a node's world transform composed with Camera.View is directly what
// the 2D renderer draws through.
package scene2d

import (
	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/ecs"
	"github.com/sushvibez/gfx/render"
)

// Transform is a node's local placement relative to its parent: scale
// first, then rotation, then translation. World is the composed world
// transform as of the last Update.
type Transform struct {
	Pos   core.Vec2
	Rot   float32   // radians, counter-clockwise
	Scale core.Vec2 // per axis; negative mirrors
	world render.Affine2
}

// Local is the transform's own matrix (parent space ← node space).
func (t *Transform) Local() render.Affine2 {
	s, c := math32.Sincos(t.Rot)
	return render.Affine2{
		A: c * t.Scale.X, B: s * t.Scale.X,
		C: -s * t.Scale.Y, D: c * t.Scale.Y,
		E: t.Pos.X, F: t.Pos.Y,
	}
}

// World is the node's world transform (world space ← node space) as of
// the last Update.
func (t *Transform) World() render.Affine2 { return t.world }

type link struct {
	parent ecs.Entity
	depth  int32
}

// Tree holds 2D nodes as ecs entities with transform and link columns,
// the same layout as the 3D scene.Tree.
type Tree struct {
	World *ecs.World

	transforms *ecs.Component[Transform]
	links      *ecs.Component[link]

	rowLinks []link
	order    []int32
	levels   []int32
}

// Node is a handle to a node: an entity, never a pointer.
type Node = ecs.Entity

// NewTree returns an empty tree.
func NewTree() *Tree {
	w := ecs.NewWorld()
	return &Tree{World: w, transforms: ecs.NewComponent[Transform](w), links: ecs.NewComponent[link](w)}
}

// Spawn creates a node under parent (the zero Node, or anything not a
// live node of this tree, makes a root) with the identity transform.
func (t *Tree) Spawn(parent Node) Node {
	e := t.World.Spawn()
	depth := int32(0)
	if l := t.links.Get(parent); l != nil && t.transforms.Has(parent) {
		depth = l.depth + 1
	} else {
		parent = Node{}
	}
	t.transforms.Add(e, Transform{Scale: core.V2(1, 1), world: render.Identity2()})
	t.links.Add(e, link{parent: parent, depth: depth})
	return e
}

// Despawn removes a node. Its children become roots at the next Update,
// keeping their local transforms as world transforms.
func (t *Tree) Despawn(n Node) { t.World.Despawn(n) }

// SetLocal sets a node's local transform.
func (t *Tree) SetLocal(n Node, pos core.Vec2, rot float32, scale core.Vec2) {
	if tr := t.transforms.Get(n); tr != nil {
		tr.Pos, tr.Rot, tr.Scale = pos, rot, scale
	}
}

// Local returns the node's transform for in-place changes (nil for a dead
// handle).
func (t *Tree) Local(n Node) *Transform { return t.transforms.Get(n) }

// WorldOf is the node's world transform as of the last Update (identity
// for a dead handle).
func (t *Tree) WorldOf(n Node) render.Affine2 {
	if tr := t.transforms.Get(n); tr != nil {
		return tr.world
	}
	return render.Identity2()
}

// WorldPos is where the node's origin is in the world.
func (t *Tree) WorldPos(n Node) core.Vec2 {
	m := t.WorldOf(n)
	return core.V2(m.E, m.F)
}

// Update recomputes every world transform: parents before children, in
// one pass over the rows in depth order (a counting sort, linear in the
// node count).
func (t *Tree) Update() {
	col := t.transforms.Column()
	t.rowLinks = t.rowLinks[:0]
	t.levels = t.levels[:0]
	for i := range col {
		l := link{depth: -1}
		if p := t.links.Get(t.transforms.EntityAt(i)); p != nil {
			l = *p
			for int(l.depth)+1 >= len(t.levels) {
				t.levels = append(t.levels, 0)
			}
			t.levels[l.depth+1]++
		}
		t.rowLinks = append(t.rowLinks, l)
	}
	if len(t.levels) == 0 {
		return
	}
	for d := 1; d < len(t.levels); d++ {
		t.levels[d] += t.levels[d-1]
	}
	t.order = append(t.order[:0], make([]int32, t.levels[len(t.levels)-1])...)
	for i, l := range t.rowLinks {
		if l.depth >= 0 {
			t.order[t.levels[l.depth]] = int32(i)
			t.levels[l.depth]++
		}
	}
	for _, i := range t.order {
		local := col[i].Local()
		l := &t.rowLinks[i]
		parent := t.transforms.Get(l.parent)
		if l.depth > 0 && parent != nil {
			col[i].world = parent.world.Mul(local)
		} else {
			col[i].world = local
		}
		if l.depth > 0 { // keep stored depths true after a parent is gone
			want := l.depth
			if parent == nil {
				want = 0
			} else if pl := t.links.Get(l.parent); pl != nil {
				want = pl.depth + 1
			}
			if want != l.depth {
				if own := t.links.Get(t.transforms.EntityAt(int(i))); own != nil {
					own.depth = want
					if want == 0 {
						own.parent = Node{}
					}
				}
			}
		}
	}
}

// Camera is an orthographic 2D camera. The zero values of PixelsPerUnit,
// Zoom and Scale mean 1.
type Camera struct {
	Pos           core.Vec2 // the world point at the centre of the viewport
	Rot           float32   // radians, counter-clockwise
	Zoom          float32
	PixelsPerUnit float32 // logical pixels per world unit at zoom 1
	Width, Height float32 // the viewport, in logical pixels
	Scale         float32 // DPI: physical pixels per logical pixel
}

func one(v float32) float32 {
	if v == 0 {
		return 1
	}
	return v
}

// View maps world space to screen space (logical pixels, y down).
func (c Camera) View() render.Affine2 {
	k := one(c.PixelsPerUnit) * one(c.Zoom)
	s, co := math32.Sincos(-c.Rot)
	// Translate the camera to the origin, turn the world by -Rot, scale
	// to pixels with y flipped, and put the origin at the viewport centre.
	m := render.Affine2{A: co * k, B: -s * k, C: -s * k, D: -co * k}
	m.E = c.Width/2 - (m.A*c.Pos.X + m.C*c.Pos.Y)
	m.F = c.Height/2 - (m.B*c.Pos.X + m.D*c.Pos.Y)
	return m
}

// PixelView maps world space to physical pixels.
func (c Camera) PixelView() render.Affine2 {
	d := one(c.Scale)
	return render.Affine2{A: d, D: d}.Mul(c.View())
}

// WorldToScreen and ScreenToWorld convert between world space and logical
// screen pixels.
//
// Both work relative to the camera — the offset from Pos first, then the
// turn and scale, then the viewport centre — so a point near a camera far
// from the origin keeps its precision: View's matrix folds Pos and the
// centre into one float32 translation, which at a large Pos·zoom rounds
// the half-pixel centre away. Draw through these (SpriteQueue and
// TilemapView do), not through View, when the world is large.
func (c Camera) WorldToScreen(p core.Vec2) core.Vec2 { return c.projection().screen(p) }

// projection is what WorldToScreen needs of a camera, worked out once for
// many points.
type projection struct {
	pos, centre core.Vec2
	cos, sin    float32 // times the scale
}

func (c Camera) projection() projection {
	k := one(c.PixelsPerUnit) * one(c.Zoom)
	s, co := math32.Sincos(-c.Rot)
	return projection{pos: c.Pos, centre: core.V2(c.Width/2, c.Height/2), cos: co * k, sin: s * k}
}

func (p projection) screen(at core.Vec2) core.Vec2 {
	dx, dy := at.X-p.pos.X, at.Y-p.pos.Y
	return core.V2(p.cos*dx-p.sin*dy+p.centre.X, -p.sin*dx-p.cos*dy+p.centre.Y)
}

// ScreenToWorld inverts View analytically — un-centre, divide by the
// scale, turn back, add the position — rather than through the matrix
// determinant, which is the scale squared and underflows (or overflows)
// for zooms whose mapping is perfectly representable (1e-24).
func (c Camera) ScreenToWorld(p core.Vec2) core.Vec2 {
	k := one(c.PixelsPerUnit) * one(c.Zoom)
	s, co := math32.Sincos(-c.Rot)
	ux := (p.X - c.Width/2) / k
	uy := -(p.Y - c.Height/2) / k
	return core.V2(c.Pos.X+co*ux+s*uy, c.Pos.Y-s*ux+co*uy)
}

// WorldToPixel and PixelToWorld convert between world space and physical
// framebuffer pixels.
func (c Camera) WorldToPixel(p core.Vec2) core.Vec2 {
	return c.WorldToScreen(p).Scale(one(c.Scale))
}

func (c Camera) PixelToWorld(p core.Vec2) core.Vec2 {
	d := one(c.Scale)
	return c.ScreenToWorld(core.V2(p.X/d, p.Y/d))
}

// VisibleBounds is the world-space axis-aligned box that covers the
// viewport (with rotation, the box around the turned viewport).
func (c Camera) VisibleBounds() (min, max core.Vec2) {
	corners := [4]core.Vec2{
		c.ScreenToWorld(core.V2(0, 0)), c.ScreenToWorld(core.V2(c.Width, 0)),
		c.ScreenToWorld(core.V2(0, c.Height)), c.ScreenToWorld(core.V2(c.Width, c.Height)),
	}
	min, max = corners[0], corners[0]
	for _, p := range corners[1:] {
		min = core.V2(math32.Min(min.X, p.X), math32.Min(min.Y, p.Y))
		max = core.V2(math32.Max(max.X, p.X), math32.Max(max.Y, p.Y))
	}
	return min, max
}
