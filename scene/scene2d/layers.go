package scene2d

import (
	"cmp"
	"slices"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render"
)

// Layers and y-sorting (roadmap G2-04). A frame's sprites are submitted
// to a SpriteQueue in any order and drawn in a fixed one:
//
//  1. by Layer, lowest first (painted first, so it is behind);
//  2. within a layer that sorts by y, by world y, HIGHEST first: in a
//     y-up world a sprite lower on the screen is nearer and covers what
//     stands behind it (the y used is the sprite's position, so put its
//     pivot at its feet);
//  3. then by Order, lowest first (an explicit tie-break or, in a layer
//     that does not sort by y, the whole order);
//  4. then by ID, lowest first.
//
// ID is the item's stable identity (a node handle's bits, an entity
// number). It makes the order total: two items equal on every other key
// draw the same way whatever order they were submitted in, so a frame is
// a function of the scene, not of how it was traversed.
//
// A layer's Parallax is how much of the camera's movement it follows: 1
// (the zero value counts as 1) is the world, 0 is fixed to the screen,
// 0.5 a far background that slides half as fast.

// Layer configures one layer.
type Layer struct {
	YSort    bool
	Parallax float32 // the zero value means 1
	// Fixed: Parallax is exactly 0 (the screen layer: a HUD drawn
	// through the camera's zoom but not its movement).
	Fixed bool
}

// SpriteItem is one sprite submitted for the frame.
type SpriteItem struct {
	Layer  int
	Order  int
	ID     uint64
	Pos    core.Vec2 // world position of the pivot
	Sprite render.Sprite
	// Scale is world units per sprite pixel (zero: 1/PixelsPerUnit of the
	// camera, so a sprite shows at its pixel size at zoom 1).
	Scale float32
}

// SpriteQueue collects a frame's sprites.
type SpriteQueue struct {
	Layers map[int]Layer
	// PixelSnap rounds each sprite's screen position to a whole pixel
	// (pixel art, pixelart.go).
	PixelSnap bool
	items     []SpriteItem
}

// Add submits a sprite.
func (q *SpriteQueue) Add(it SpriteItem) { q.items = append(q.items, it) }

// Reset empties the queue, keeping its layer settings and memory.
func (q *SpriteQueue) Reset() { q.items = q.items[:0] }

// Sorted returns the items in draw order (the queue's own slice, sorted).
func (q *SpriteQueue) Sorted() []SpriteItem {
	slices.SortStableFunc(q.items, func(a, b SpriteItem) int {
		if c := cmp.Compare(a.Layer, b.Layer); c != 0 {
			return c
		}
		if q.Layers[a.Layer].YSort {
			if c := cmp.Compare(b.Pos.Y, a.Pos.Y); c != 0 { // higher y first
				return c
			}
		}
		if c := cmp.Compare(a.Order, b.Order); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return q.items
}

// camera is the layer's camera: the same view, its position scaled.
func (l Layer) camera(c Camera) Camera {
	f := l.Parallax
	switch {
	case l.Fixed:
		f = 0
	case f == 0:
		f = 1
	}
	c.Pos = c.Pos.Scale(f)
	return c
}

// ScreenPos is where an item's pivot lands on screen (logical pixels)
// through its layer's parallax camera.
func (q *SpriteQueue) ScreenPos(it SpriteItem, cam Camera) core.Vec2 {
	return q.Layers[it.Layer].camera(cam).WorldToScreen(it.Pos)
}

// Draw draws the queue in order through the camera, each layer with its
// parallax. Sprites keep their pixel orientation: world y up is screen y
// down, so a sprite is placed at its world position and drawn upright.
func (q *SpriteQueue) Draw(r *render.Renderer2D, cam Camera) {
	k := one(cam.PixelsPerUnit) * one(cam.Zoom)
	for _, it := range q.Sorted() {
		p := q.ScreenPos(it, cam)
		if q.PixelSnap {
			p = core.V2(math32.Round(p.X), math32.Round(p.Y))
		}
		s := it.Sprite
		scale := it.Scale
		if scale == 0 {
			scale = 1 / one(cam.PixelsPerUnit)
		}
		w, h := s.W, s.H
		if w == 0 && h == 0 {
			w, h = float32(s.Region.W), float32(s.Region.H)
		}
		s.W, s.H = w*scale*k, h*scale*k
		// The view turns the world by Rot one way on screen (y down: world
		// +X goes to (cos Rot, sin Rot)); the sprite's own axes turn with
		// it, which for Sprite.Rot (clockwise on screen) is +Rot.
		s.Rot += cam.Rot
		r.DrawSprite(s, p.X, p.Y)
	}
}
