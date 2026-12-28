package render

import "github.com/sushvibez/gfx/core"

// SetSmoothPaths gives filled and stroked paths soft edges of their own, for
// a target without multisampling: strokes are drawn as StrokePathAA draws
// them, and fills and vector pictures get a strip along their outline that
// fades out. Everything else (boxes, text, small icons) is smooth anyway. A
// translucent fill of several outlines and a fill with a gradient keep hard
// edges.
func (r *Renderer2D) SetSmoothPaths(on bool) { r.smooth = on }

// pathFeather is how far the edge of a path fades out, in logical pixels.
const pathFeather = 0.8

// featherFill draws the soft edge of a fill whose triangles are queued.
// Where the colour is opaque the strip goes along both sides of the outline:
// on the inner one it is not seen, so it doesn't matter which side that is.
func (r *Renderer2D) featherFill(subs [][]core.Vec2, c RGBA) {
	opaque := c.A >= 1
	if !opaque && len(subs) != 1 {
		return
	}
	fade := c
	fade.A = 0
	b := r.ensureBatch(kindSprite, r.white.bind, len(r.verts)/floatsPerVertex)
	emit := func(a core.Vec2, col RGBA) {
		x, y := r.toNDC(a.X, a.Y)
		r.vertex(x, y, 0, 0, col)
	}
	strip := func(in, out []core.Vec2) {
		for i := 0; i+1 < len(in); i++ {
			emit(in[i], c)
			emit(in[i+1], c)
			emit(out[i+1], fade)
			emit(in[i], c)
			emit(out[i+1], fade)
			emit(out[i], fade)
			b.count += 6
		}
	}
	for _, sub := range subs {
		pts := outline(sub)
		if len(pts) < 4 {
			continue
		}
		left, right := closedOffsets(pts, pathFeather)
		way := signedArea(pts)
		if opaque || way > 0 {
			strip(pts, right)
		}
		if opaque || way < 0 {
			strip(pts, left)
		}
	}
}

// outline is a closed polygon that ends at the point it begins with, without
// points that lie on the one before.
func outline(sub []core.Vec2) []core.Vec2 {
	const same = 1e-3
	near := func(a, b core.Vec2) bool {
		dx, dy := a.X-b.X, a.Y-b.Y
		return dx*dx+dy*dy < same*same
	}
	out := make([]core.Vec2, 0, len(sub)+1)
	for _, p := range sub {
		if len(out) == 0 || !near(p, out[len(out)-1]) {
			out = append(out, p)
		}
	}
	for len(out) > 1 && near(out[0], out[len(out)-1]) {
		out = out[:len(out)-1]
	}
	if len(out) == 0 {
		return nil
	}
	return append(out, out[0])
}

// closedOffsets is strokeOffsets for a polygon that ends where it begins: the
// corner there is mitred as the others are.
func closedOffsets(pts []core.Vec2, d float32) (left, right []core.Vec2) {
	n := len(pts)
	round := make([]core.Vec2, 0, n+2)
	round = append(round, pts[n-2])
	round = append(round, pts...)
	round = append(round, pts[1])
	left, right = strokeOffsets(round, d, true)
	return left[1 : n+1], right[1 : n+1]
}
