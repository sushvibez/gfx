package p2

import (
	"math"
	"slices"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// The grid that queries, sweeps and Areas look bodies up in, so that their
// cost follows what is near them and not the size of the level.
//
// Bodies come in all sizes, so there is a grid for each size in use: cells
// are 2^k units wide, and a body is in the grid whose cells are the first at
// least as wide as it is. It is listed in one cell only, the one its centre
// is in, and so reaches at most half a cell beyond it. A lookup visits, in
// each grid, the cells within half a cell of what it looks at. Moving a body
// costs nothing until its centre enters another cell.
//
// The grid only leaves out bodies that cannot touch; the exact tests decide
// the rest, as if every body had been tested, and in the same (body) order.

// cell names one cell: the grid it is in, then its coordinates.
type cell uint64

const (
	nowhere    cell = iota // a removed body's
	everywhere             // a body no grid can hold, which every lookup finds

	minSize    = -20 // the narrowest cells are 2^minSize wide
	sizes      = 60  // and there are this many widths
	coordBits  = 29
	coordLimit = 1 << (coordBits - 1)

	// smallWorld is the body count up to which testing them all is as fast.
	smallWorld = 32
)

// gridSize lists the bodies in the grid of cells 2^(k+minSize) wide, in no
// order; those that are everywhere have k -1.
type gridSize struct {
	k      int
	bodies []int32
}

// size is the list that the bodies in cell c are on.
func (w *World) size(c cell) *gridSize {
	k := int(c>>(2*coordBits)) - 1
	for i := range w.sizes {
		if w.sizes[i].k == k {
			return &w.sizes[i]
		}
	}
	w.sizes = append(w.sizes, gridSize{k: k})
	return &w.sizes[len(w.sizes)-1]
}

// cellSize is 2^(k+minSize).
func cellSize(k int) float32 { return math.Float32frombits(uint32(k+minSize+127) << 23) }

// cellAt is cell (x, y) of the k'th grid.
func cellAt(k int, x, y int32) cell {
	const mask = 1<<coordBits - 1
	return cell(k+1)<<(2*coordBits) | cell(x&mask)<<coordBits | cell(y&mask)
}

// cell is where b belongs.
func (b *body) cell() cell {
	h := b.bounds()
	h = core.V2(math32.Abs(h.X), math32.Abs(h.Y))
	far := math32.Max(math32.Abs(b.pos.X), math32.Abs(b.pos.Y))
	if b.shape.Kind == KindSlope {
		// A slope's sharp corners move by many times the rounding of its
		// edges. One so flat, or so small for where it is, that they might
		// leave its box is kept out of the grid.
		thin, long := math32.Min(h.X, h.Y), math32.Max(h.X, h.Y)
		if !(long <= 8*thin && b.shape.Half.X > 1e-5*far && b.shape.Half.Y > 1e-5*far) {
			return everywhere
		}
	}
	wide := 2 * math32.Max(h.X, h.Y)
	if !(wide < cellSize(sizes-1)) || !(far < math32.MaxFloat32) { // NaN too
		return everywhere
	}
	_, e := math32.Frexp(wide) // wide < 2^e
	k := max(e-minSize, 0)
	size := cellSize(k)
	if far >= size*coordLimit {
		return everywhere
	}
	return cellAt(k, int32(math32.Floor(b.pos.X/size)), int32(math32.Floor(b.pos.Y/size)))
}

// place puts body i in the cell it belongs in. Everything that moves a body
// or changes its shape calls it.
func (w *World) place(i int32) {
	b := &w.bodies[i]
	if c := b.cell(); c != b.in {
		w.unplace(i)
		w.enter(i, c)
	}
}

func (w *World) enter(i int32, c cell) {
	if w.cells == nil {
		w.cells = map[cell]int32{}
	}
	b := &w.bodies[i]
	b.in, b.prev, b.next = c, -1, -1
	if first, ok := w.cells[c]; ok {
		b.next = first
		w.bodies[first].prev = i
	}
	w.cells[c] = i
	s := w.size(c)
	b.slot = int32(len(s.bodies))
	s.bodies = append(s.bodies, i)
}

// unplace takes body i out of the grid.
func (w *World) unplace(i int32) {
	w.gridEdits++
	b := &w.bodies[i]
	if b.in == nowhere {
		return
	}
	if b.next >= 0 {
		w.bodies[b.next].prev = b.prev
	}
	switch {
	case b.prev >= 0:
		w.bodies[b.prev].next = b.next
	case b.next >= 0:
		w.cells[b.in] = b.next
	default:
		delete(w.cells, b.in)
	}
	s := w.size(b.in)
	last := s.bodies[len(s.bodies)-1]
	s.bodies[b.slot] = last
	w.bodies[last].slot = b.slot
	s.bodies = s.bodies[:len(s.bodies)-1]
	b.in = nowhere
}

// near appends to w.found, in body order, every body that a box of half
// extents half may touch on its way from from to to (and some it does not).
// False means that the grid is no help, and all bodies must be tested: few
// bodies, very many to find, or numbers that are not finite.
func (w *World) near(from, to, half core.Vec2) bool {
	if len(w.bodies) <= smallWorld {
		return false
	}
	hx, hy := math32.Abs(half.X), math32.Abs(half.Y)
	sum := math32.Abs(from.X) + math32.Abs(from.Y) + math32.Abs(to.X) + math32.Abs(to.Y) + hx + hy
	slack := 3e-6 * sum // more than the exact tests' rounding
	hx, hy = hx+slack, hy+slack

	// Along the path's longer axis a, then across it on b.
	a0, b0, a1, b1, ha, hb := from.X, from.Y, to.X, to.Y, hx, hy
	steep := math32.Abs(to.Y-from.Y) > math32.Abs(to.X-from.X)
	if steep {
		a0, b0, a1, b1, ha, hb = b0, a0, b1, a1, hy, hx
	}
	if a0 > a1 {
		a0, b0, a1, b1 = a1, b1, a0, b0
	}
	slope := float32(0)
	if a1 > a0 {
		slope = (b1 - b0) / (a1 - a0)
	}

	base := len(w.found)
	work := 0 // in bodies that a plain loop could have tested
	for _, s := range w.sizes {
		// Either the cells, or all the bodies in the grid if that is less
		// work: one tiny body does not make every path a walk over tiny
		// cells. A cell takes as long to look up as about four bodies to
		// test, and a body found as about six.
		size := cellSize(s.k)
		ga, gb := ha+size/2, hb+size/2
		columns := (a1-a0+2*ga)/size + 1
		rows := (2*gb+math32.Abs(slope)*math32.Min(a1-a0, size+2*ga))/size + 1
		all := 6 * len(s.bodies)
		useCells := s.k >= 0 && 4*columns*rows < float32(all) && sum+slack+size < size*coordLimit
		if useCells {
			work += int(4 * columns * rows)
		} else {
			work += all
		}
		if work > len(w.bodies) {
			w.found = w.found[:base]
			return false
		}
		if !useCells {
			w.found = append(w.found, s.bodies...)
			continue
		}
		last := int32(math32.Floor((a1 + ga) / size))
		for a := int32(math32.Floor((a0 - ga) / size)); a <= last; a++ {
			// The path's part that passes within reach of this column.
			p := b0 + (clamp(float32(a)*size-ga, a0, a1)-a0)*slope
			q := b0 + (clamp(float32(a+1)*size+ga, a0, a1)-a0)*slope
			top := int32(math32.Floor((math32.Max(p, q) + gb) / size))
			for b := int32(math32.Floor((math32.Min(p, q) - gb) / size)); b <= top; b++ {
				if steep {
					w.take(cellAt(s.k, b, a))
				} else {
					w.take(cellAt(s.k, a, b))
				}
			}
		}
	}
	slices.Sort(w.found[base:])
	return true
}

// take appends a cell's bodies to w.found.
func (w *World) take(c cell) {
	if i, ok := w.cells[c]; ok {
		for ; i >= 0; i = w.bodies[i].next {
			w.found = append(w.found, i)
		}
	}
}

// each visits, in body order, at least every body on mask that a box of half
// extents half may touch on its way from from to to. fn may query and change
// the world: as with a plain loop over the bodies, a change shows in the
// bodies not yet visited.
func (w *World) each(mask Layer, from, to, half core.Vec2, fn func(id BodyID, b *body)) {
	w.Work.Queries++
	i, n := int32(0), int32(len(w.bodies))
	base, edits := len(w.found), w.gridEdits
	if w.near(from, to, half) {
		ids := w.found[base:]
		i = n
		for _, id := range ids {
			w.visit(id, mask, fn)
			if w.gridEdits != edits {
				i = id + 1 // fn moved bodies between cells: go on through them all
				break
			}
		}
		w.found = w.found[:base]
	}
	for ; i < n; i++ {
		w.visit(i, mask, fn)
	}
}

func (w *World) visit(i int32, mask Layer, fn func(id BodyID, b *body)) {
	if b := &w.bodies[i]; b.live && !b.area && b.layer&mask != 0 {
		w.Work.Tests++
		fn(BodyID{index: i, gen: b.gen}, b)
	}
}
