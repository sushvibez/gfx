package ui

import "github.com/sushvibez/gfx/app"

// What input can change.
//
// A window with nothing happening in it does no work, and the mouse crossing
// it is nothing happening unless something there looks at the pointer. The
// elements that do (a hover colour, a hover handler, a scroll view's bar)
// register where they are during layout, and a move that enters or leaves
// none of them needs no frame. One that does needs a frame that repaints
// those elements: their hover state is part of the damage diff (damage.go).
//
// Presses, releases, drags and the wheel always render, in full, and so does
// a key that something took or was offered.

// pointerZone is where an element looks at the pointer.
type pointerZone struct {
	rect  Rect
	tells bool // it tells a handler when the pointer enters or leaves
	every bool // it follows every move inside it
}

func (c *Context) addZone(z pointerZone) { c.zones = append(c.zones, z) }

// inputChanged records input that can have changed anything: the next frame
// renders, and repaints everything.
func (u *UI) inputChanged() {
	u.input = true
	u.Touched()
	u.ForceFullRedraw()
}

// TakeInput reports whether input since the last call can have changed what
// is on screen, so that a loop driven by events needs a frame for it. A
// mouse crossing a page that does not look at it, and a key nothing is there
// to take, do not. An app that reads raw input itself has to render for it
// whatever this says.
func (u *UI) TakeInput() bool {
	in := u.input
	// A hover handler runs during layout, after the view was built: one that
	// writes plain Go state, which nothing watches, needs a second build to
	// show it.
	if u.again {
		u.Touched()
	}
	u.input, u.again = u.again, false
	return in
}

// Touched records that plain state a view is built from may have changed, so
// that the next frame builds it again (see KeepView). Input given to the UI
// does it; a host does it for input an app took for itself.
func (u *UI) Touched() { inputs++ }

// pointerMoved is told of the pointer going from x0, y0 to where it is now
// with no button held.
func (u *UI) pointerMoved(x0, y0 float32) {
	x, y := u.ctx.MouseX, u.ctx.MouseY
	if x == x0 && y == y0 {
		return
	}
	if u.root == nil || u.ctx.follows {
		u.inputChanged()
		return
	}
	for _, z := range u.ctx.zones {
		was, is := z.rect.contains(x0, y0), z.rect.contains(x, y)
		switch {
		case z.every && (was || is):
			u.inputChanged() // the handler may draw anything from it
			u.again = true
			return
		case was != is:
			u.input = true
			u.Touched()
			u.again = u.again || z.tells
		}
	}
}

// onlyMoves reports whether events are pointer moves with nothing held or
// being dragged.
func (u *UI) onlyMoves(events []app.MouseEvent) bool {
	if u.ctx.MousePressed || u.dragging || u.dragBar != nil || u.dragRegion != nil || u.selInput != nil ||
		u.dragSlider != nil || u.dragDial != nil || u.pendDrag != nil {
		return false
	}
	for _, m := range events {
		if m.Kind != app.MouseMove {
			return false
		}
	}
	return true
}
