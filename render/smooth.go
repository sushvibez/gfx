package render

import (
	"math"

	"github.com/sushvibez/gfx/core"
)

// SetSmoothPaths gives filled and stroked paths soft edges of their own, for
// a target without multisampling. A stroke fades out over one pixel across
// its edge and is as heavy as it is wide. A fill has a strip of half a pixel
// along its outline that fades out. Everything else (boxes, text, small
// icons) is smooth anyway. A translucent fill of several outlines and a fill
// with a gradient keep hard edges.
func (r *Renderer2D) SetSmoothPaths(on bool) { r.smooth = on }

// soft draws triangles whose corners have colours of their own.
type soft struct {
	r *Renderer2D
	b *batch
}

func (r *Renderer2D) soft() soft {
	return soft{r, r.ensureBatch(kindSprite, r.white.bind, len(r.verts)/floatsPerVertex)}
}

func (s soft) tri(p0, p1, p2 core.Vec2, c0, c1, c2 RGBA) {
	for _, v := range [3]struct {
		p core.Vec2
		c RGBA
	}{{p0, c0}, {p1, c1}, {p2, c2}} {
		x, y := s.r.toNDC(v.p.X, v.p.Y)
		s.r.vertex(x, y, 0, 0, v.c)
	}
	s.b.count += 3
}

// strip fills the band between two lines with as many points each.
func (s soft) strip(a, b []core.Vec2, ca, cb RGBA) {
	for i := 0; i+1 < len(a); i++ {
		s.tri(a[i], a[i+1], b[i+1], ca, ca, cb)
		s.tri(a[i], b[i+1], b[i], ca, cb, cb)
	}
}

// strokeSmooth is strokePath with soft edges. Nothing is painted twice, so a
// translucent colour stays even.
func (r *Renderer2D) strokeSmooth(p *Path, width float32, c RGBA, round bool) {
	p.flushSub()
	if width <= 0 {
		return
	}
	fade := 1 / r.sc() // one pixel, half of it on each side of the edge
	if width < fade {
		c.A *= width / fade
		width = fade
	}
	in, out := (width-fade)/2, (width+fade)/2
	clear := c
	clear.A = 0
	s := r.soft()
	for si, poly := range p.subs {
		pts := outline(poly, p.closed[si])
		if len(pts) < 2 {
			continue
		}
		var l, rt, lo, ro []core.Vec2
		if p.closed[si] && len(pts) >= 4 {
			l, rt = closedOffsets(pts, in)
			lo, ro = closedOffsets(pts, out)
		} else {
			l, rt = strokeOffsets(pts, in, false)
			lo, ro = strokeOffsets(pts, out, false)
		}
		if in > 0 {
			s.strip(l, rt, c, c)
		}
		s.strip(l, lo, c, clear)
		s.strip(rt, ro, c, clear)
		if round && !p.closed[si] {
			last := len(pts) - 1
			s.cap(pts[0], pts[1], in, out, c, clear)
			s.cap(pts[last], pts[last-1], in, out, c, clear)
		}
	}
}

// cap is the round end of a stroke at a point, on the side away from next.
func (s soft) cap(at, next core.Vec2, in, out float32, c, clear RGBA) {
	segs := 8
	if out > 4 {
		segs = 16
	}
	from := math.Atan2(float64(next.Y-at.Y), float64(next.X-at.X)) + math.Pi/2
	inner, outer := make([]core.Vec2, segs+1), make([]core.Vec2, segs+1)
	for k := range inner {
		sin, cos := math.Sincos(from + math.Pi*float64(k)/float64(segs))
		inner[k] = core.Vec2{X: at.X + in*float32(cos), Y: at.Y + in*float32(sin)}
		outer[k] = core.Vec2{X: at.X + out*float32(cos), Y: at.Y + out*float32(sin)}
	}
	if in > 0 {
		for k := range segs {
			s.tri(at, inner[k], inner[k+1], c, c, c)
		}
	}
	s.strip(inner, outer, c, clear)
}

// featherFill draws the soft edge of a fill whose triangles are queued: what
// a pixel outside the outline has of the fill, which is at most half.
// Where the colour is opaque the strip goes along both sides of the outline:
// on the inner one it is not seen, so it doesn't matter which side that is.
func (r *Renderer2D) featherFill(subs [][]core.Vec2, c RGBA) {
	opaque := c.A >= 1
	if !opaque && len(subs) != 1 {
		return
	}
	half, clear := c, c
	half.A, clear.A = c.A/2, 0
	s := r.soft()
	for _, sub := range subs {
		pts := outline(sub, true)
		if len(pts) < 4 {
			continue
		}
		left, right := closedOffsets(pts, 0.5/r.sc())
		way := signedArea(pts)
		if opaque || way > 0 {
			s.strip(pts, right, half, clear)
		}
		if opaque || way < 0 {
			s.strip(pts, left, half, clear)
		}
	}
}

// outline is a line without points that lie on the one before. A closed one
// ends at the point it begins with.
func outline(sub []core.Vec2, closed bool) []core.Vec2 {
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
	if !closed {
		return out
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
