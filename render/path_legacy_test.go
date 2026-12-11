package render

import (
	"slices"

	"github.com/chewxy/math32"
	"github.com/sushvibez/gfx/core"
)

// The tessellation as it stood before the scratch buffers, the edge sweep
// and the cache (issue #155), kept word for word as the reference the
// identity tests hold the current one to: same triangles, same order, same
// bits.

func legacyTriangulateRule(subs [][]core.Vec2, rule FillRule, out []core.Vec2) []core.Vec2 {
	edges, ys := legacyFillEdges(subs)
	if len(edges) == 0 {
		return out
	}
	if len(subs) == 1 {
		crossings := legacyCrossingYs(edges)
		if len(crossings) == 0 {
			return legacyEarClip(subs[0], out) // simple outline: exact and cheap
		}
		ys = append(ys, crossings...)
	} else if cy := legacyCrossingYs(edges); len(cy) > 0 {
		ys = append(ys, cy...)
	}
	slices.Sort(ys)
	ys = slices.Compact(ys)

	// x where an edge meets the slab's top, bottom and midline, plus its
	// direction. Slab boundaries are every vertex Y *and every Y where two
	// edges cross*, so within a slab the edges keep their left-to-right
	// order and the quad between two of them is exactly covered.
	type crossing struct {
		xa, xb, xm float32
		dir        int
	}
	var row []crossing
	for k := 0; k+1 < len(ys); k++ {
		y0, y1 := ys[k], ys[k+1]
		if y1-y0 < 1e-6 {
			continue
		}
		ym := (y0 + y1) / 2
		row = row[:0]
		for _, e := range edges {
			if e.y0 > ym || e.y1 < ym {
				continue
			}
			xa := e.x0 + (e.x1-e.x0)*(y0-e.y0)/(e.y1-e.y0)
			xb := e.x0 + (e.x1-e.x0)*(y1-e.y0)/(e.y1-e.y0)
			row = append(row, crossing{xa, xb, (xa + xb) / 2, e.dir})
		}
		slices.SortFunc(row, func(a, b crossing) int {
			switch {
			case a.xm < b.xm:
				return -1
			case a.xm > b.xm:
				return 1
			}
			return 0
		})
		span := func(l, r crossing) {
			out = append(out,
				core.Vec2{X: l.xa, Y: y0}, core.Vec2{X: r.xa, Y: y0}, core.Vec2{X: r.xb, Y: y1},
				core.Vec2{X: l.xa, Y: y0}, core.Vec2{X: r.xb, Y: y1}, core.Vec2{X: l.xb, Y: y1})
		}
		if rule == EvenOdd {
			for i := 0; i+1 < len(row); i += 2 {
				span(row[i], row[i+1])
			}
			continue
		}
		// NonZero: the strip between two crossings is inside while the
		// running winding number is not zero, so overlaps that turn the
		// same way stay filled instead of cancelling.
		w := 0
		var start crossing
		for _, c := range row {
			prev := w
			w += c.dir
			switch {
			case prev == 0 && w != 0:
				start = c
			case prev != 0 && w == 0:
				span(start, c)
			}
		}
	}
	return out
}

func legacyFillEdges(subs [][]core.Vec2) ([]fillEdge, []float32) {
	var edges []fillEdge
	var ys []float32
	for _, s := range subs {
		if len(s) < 3 {
			continue
		}
		for i := range s {
			a, b := s[i], s[(i+1)%len(s)]
			if a.Y == b.Y {
				continue
			}
			dir := 1
			if a.Y > b.Y {
				a, b, dir = b, a, -1
			}
			edges = append(edges, fillEdge{a.X, a.Y, b.X, b.Y, dir})
		}
		for _, v := range s {
			ys = append(ys, v.Y)
		}
	}
	return edges, ys
}

func legacyCrossingYs(edges []fillEdge) []float32 {
	if len(edges) < 3 || len(edges) > selfCrossMax {
		return nil
	}
	var out []float32
	for i := 0; i < len(edges); i++ {
		a := edges[i]
		a1 := core.Vec2{X: a.x0, Y: a.y0}
		a2 := core.Vec2{X: a.x1, Y: a.y1}
		for j := i + 1; j < len(edges); j++ {
			b := edges[j]
			if b.y0 >= a.y1 || b.y1 <= a.y0 {
				continue // disjoint in Y: cannot cross
			}
			b1 := core.Vec2{X: b.x0, Y: b.y0}
			b2 := core.Vec2{X: b.x1, Y: b.y1}
			if y, ok := crossY(a1, a2, b1, b2); ok {
				out = append(out, y)
			}
		}
	}
	return out
}

func legacyDropCollinear(poly []core.Vec2) []core.Vec2 {
	if len(poly) < 4 {
		return poly
	}
	same := func(a, b core.Vec2) bool {
		return math32.Abs(a.X-b.X) < 1e-5 && math32.Abs(a.Y-b.Y) < 1e-5
	}
	// Repeated points first, the wrap-around included: a path that closes by
	// repeating its start point (`PathLine { x: startX; y: startY }`) has one,
	// and judging a vertex against a duplicate of itself makes every corner
	// look flat — which is how a star used to lose its top point.
	ring := make([]core.Vec2, 0, len(poly))
	for _, p := range poly {
		if n := len(ring); n > 0 && same(ring[n-1], p) {
			continue
		}
		ring = append(ring, p)
	}
	for len(ring) > 3 && same(ring[0], ring[len(ring)-1]) {
		ring = ring[:len(ring)-1]
	}
	if len(ring) < 4 {
		return ring
	}
	// Then the genuinely flat vertices. The test is ANCHORED, not
	// per-vertex: a vertex is dropped only while the run it belongs to
	// still tracks the straight line from the last kept point, so an
	// exactly-collinear run collapses to its endpoints while a flattened
	// CURVE keeps its shape. Judging each vertex against its immediate
	// neighbours instead let a finely flattened curve go — every single
	// sample looks flat next to the two beside it — and the error piled up
	// into a visible polygon (the Qt logo's Q came out a dodecagon at 300px
	// and smoothed out at 600px, since the tolerance is in the path's own
	// units and SVG paths arrive already scaled to the screen).
	const flatTol = 0.02 // px of deviation from the run's chord
	const maxRun = 64    // bound the work on a long straight edge
	out := make([]core.Vec2, 0, len(ring))
	anchor := ring[0]
	out = append(out, anchor)
	run := 0
	for i := 1; i < len(ring); i++ {
		p := ring[i]
		// Would dropping everything between the anchor and p keep the run
		// within tolerance? Check the points actually being skipped.
		straight := run < maxRun
		for k := i - run; k < i && straight; k++ {
			if segDist(ring[k], anchor, p) > flatTol {
				straight = false
			}
		}
		if straight {
			run++
			continue
		}
		// ring[i-1] is where the run stopped tracking: keep it.
		out = append(out, ring[i-1])
		anchor = ring[i-1]
		run = 0
		i-- // re-judge p against the new anchor
	}
	if last := ring[len(ring)-1]; !same(out[len(out)-1], last) {
		out = append(out, last)
	}
	if len(out) < 3 {
		return ring
	}
	return out
}

func legacyEarClip(poly []core.Vec2, out []core.Vec2) []core.Vec2 {
	// Collinear runs (a rounded rect's straight edges, a flattened curve's
	// near-straight middle) have no ear at any of their vertices, so an
	// ear-clipper that only accepts strictly convex tips stalls on them and
	// bails with a few corner triangles. Drop them first.
	poly = legacyDropCollinear(poly)
	n := len(poly)
	if n < 3 {
		return out
	}
	// Index ring; ensure CCW (positive signed area in y-down space means
	// clockwise on screen, so flip to keep cross-product tests consistent).
	idx := make([]int, n)
	for i := range idx {
		idx[i] = i
	}
	if signedArea(poly) < 0 {
		for i, j := 0, n-1; i < j; i, j = i+1, j-1 {
			idx[i], idx[j] = idx[j], idx[i]
		}
	}
	// Only a REFLEX vertex can lie inside an ear, so the containment test
	// scans those alone — kept as a live set, updated where the ring
	// changes. Scanning the whole ring instead makes the clipper O(n^3):
	// the shapes page's mandala and rose curves are outlines of a thousand
	// points, rebuilt every frame, and took SECONDS a frame that way.
	reflex := make([]bool, 0, n)
	m := len(idx)
	for i := 0; i < m; i++ {
		reflex = append(reflex, cross(poly[idx[(i+m-1)%m]], poly[idx[i]], poly[idx[(i+1)%m]]) <= 0)
	}
	setConvexity := func(i int) {
		m := len(idx)
		reflex[i] = cross(poly[idx[(i+m-1)%m]], poly[idx[i]], poly[idx[(i+1)%m]]) <= 0
	}
	drop := func(i int) {
		idx = append(idx[:i], idx[i+1:]...)
		reflex = append(reflex[:i], reflex[i+1:]...)
		if m := len(idx); m > 0 {
			setConvexity(i % m)
			setConvexity((i + m - 1) % m)
		}
	}

	guard := 0
	for len(idx) > 3 {
		clipped := false
		m := len(idx)
		for i := 0; i < m; i++ {
			if reflex[i] {
				continue // reflex vertex, not an ear tip
			}
			a := poly[idx[(i+m-1)%m]]
			b := poly[idx[i]]
			cc := poly[idx[(i+1)%m]]
			if anyReflexInside(poly, idx, reflex, i, a, b, cc) {
				continue
			}
			out = append(out, a, b, cc)
			drop(i)
			clipped = true
			break
		}
		guard++
		if !clipped {
			// No strictly convex ear left (numerically flat vertices, or a
			// self-touching outline): drop the flattest vertex and retry
			// rather than abandoning the rest of the polygon.
			flat, best := 0, math32.Inf(1)
			for i := 0; i < m; i++ {
				a := poly[idx[(i+m-1)%m]]
				b := poly[idx[i]]
				cc := poly[idx[(i+1)%m]]
				if v := math32.Abs(cross(a, b, cc)); v < best {
					flat, best = i, v
				}
			}
			drop(flat)
		}

		if guard > n*n {
			break // degenerate polygon; bail with what we have
		}
	}
	if len(idx) == 3 {
		out = append(out, poly[idx[0]], poly[idx[1]], poly[idx[2]])
	}
	return out
}
