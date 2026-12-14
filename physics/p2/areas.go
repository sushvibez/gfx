package p2

import (
	"cmp"
	"slices"

	"github.com/sushvibez/gfx/core"
)

// Overlap areas (roadmap G2-10): a pickup, a checkpoint, a kill zone. An
// area is a shape in the world that bodies do not collide with and
// queries do not see; Areas reports which bodies started or stopped
// overlapping it since the last call.
//
// The rules:
//
//   - An area detects bodies (not other areas) whose layer shares a bit
//     with its mask, with the closed-shape overlap of the queries:
//     touching counts.
//   - Areas reports a change once: Enter when a pair begins to overlap,
//     Exit when it stops; an overlap that continues reports nothing.
//   - A body or area that is removed while overlapping ends its pairs
//     with an Exit marked Gone, at the next Areas call; its handle is
//     already dead then. A pair that stops because a layer or mask
//     changed exits normally.
//   - Events come in one order whatever happened between calls: every
//     Exit before every Enter, then by area handle index, then by body
//     handle index.

// AreaEvent is one change of an area-body pair.
type AreaEvent struct {
	Area, Body BodyID
	Enter      bool // false: Exit
	Gone       bool // an Exit because the area or the body was removed
}

type areaPair struct{ area, body BodyID }

// AddArea inserts an area on layer that detects bodies on mask.
func (w *World) AddArea(s Shape, pos core.Vec2, layer, mask Layer) BodyID {
	id := w.Add(s, pos, layer)
	b := &w.bodies[id.index]
	b.area, b.mask = true, mask
	return id
}

// SetAreaMask changes which layers an area detects; false for a stale or
// non-area handle.
func (w *World) SetAreaMask(id BodyID, mask Layer) bool {
	b := w.get(id)
	if b == nil || !b.area {
		return false
	}
	b.mask = mask
	return true
}

// IsArea reports whether a live handle is an area.
func (w *World) IsArea(id BodyID) bool {
	b := w.get(id)
	return b != nil && b.area
}

// Areas appends the events since the last call to events and returns it.
func (w *World) Areas(events []AreaEvent) []AreaEvent {
	base := len(events) // what the caller passed in stays as it is
	now := w.wasOverlap
	if now == nil {
		now = map[areaPair]bool{}
	}
	for ai := range w.bodies {
		a := &w.bodies[ai]
		if !a.live || !a.area || a.mask == 0 {
			continue
		}
		aid := BodyID{index: int32(ai), gen: a.gen}
		test := func(bi int32) {
			b := &w.bodies[bi]
			if !b.live || b.area || b.layer&a.mask == 0 {
				return
			}
			if w.Work.AreaTests++; !shapesOverlap(a, b) {
				return
			}
			p := areaPair{aid, BodyID{index: bi, gen: b.gen}}
			now[p] = true
			if !w.overlapping[p] {
				events = append(events, AreaEvent{Area: p.area, Body: p.body, Enter: true})
			}
		}
		// An area outside the grid has no bounds to look within.
		if base := len(w.found); a.in != everywhere && w.near(a.pos, a.pos, a.bounds()) {
			for _, bi := range w.found[base:] {
				test(bi)
			}
			w.found = w.found[:base]
			continue
		}
		for bi := range w.bodies {
			test(int32(bi))
		}
	}
	for p := range w.overlapping {
		if !now[p] {
			events = append(events, AreaEvent{Area: p.area, Body: p.body, Gone: w.get(p.area) == nil || w.get(p.body) == nil})
		}
	}
	clear(w.overlapping)
	w.overlapping, w.wasOverlap = now, w.overlapping
	slices.SortFunc(events[base:], func(x, y AreaEvent) int {
		if x.Enter != y.Enter {
			if !x.Enter {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(x.Area.index, y.Area.index); c != 0 {
			return c
		}
		return cmp.Compare(x.Body.index, y.Body.index)
	})
	return events
}

// shapesOverlap is the closed overlap of two bodies' shapes.
func shapesOverlap(a, b *body) bool {
	if a.shape.Kind == KindSlope || b.shape.Kind == KindSlope {
		switch {
		case a.shape.Kind == KindCircle:
			q, _ := b.closest(a.pos)
			return a.pos.Sub(q).Dot(a.pos.Sub(q)) <= a.shape.R*a.shape.R
		case b.shape.Kind == KindCircle:
			q, _ := a.closest(b.pos)
			return b.pos.Sub(q).Dot(b.pos.Sub(q)) <= b.shape.R*b.shape.R
		}
		return polysOverlap(a.poly(), b.poly())
	}
	switch {
	case a.shape.Kind == KindCircle && b.shape.Kind == KindCircle:
		d := a.pos.Sub(b.pos)
		r := a.shape.R + b.shape.R
		return d.Dot(d) <= r*r
	case a.shape.Kind == KindBox && b.shape.Kind == KindBox:
		alo, ahi := a.pos.Sub(a.shape.Half), a.pos.Add(a.shape.Half)
		blo, bhi := b.pos.Sub(b.shape.Half), b.pos.Add(b.shape.Half)
		return alo.X <= bhi.X && blo.X <= ahi.X && alo.Y <= bhi.Y && blo.Y <= ahi.Y
	case a.shape.Kind == KindCircle:
		q, _ := b.closest(a.pos)
		d := a.pos.Sub(q)
		return d.Dot(d) <= a.shape.R*a.shape.R
	default:
		q, _ := a.closest(b.pos)
		d := b.pos.Sub(q)
		return d.Dot(d) <= b.shape.R*b.shape.R
	}
}
