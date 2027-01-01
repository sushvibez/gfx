package workbench

import (
	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/dock"
)

// Callout is a small box beside something in a pane: a question about what is
// selected there. It moves along with it and leaves the rest of the window usable.
// Escape closes it, and so does another tab in front of the pane.
type Callout struct {
	Pane string // the pane it is in
	// At is asked in every frame: where the thing is, and the room that the
	// box stays in, both in the window. ok is false while the thing has no
	// place; the box then goes to a corner of the room.
	At     func() (thing, room dock.Rect, ok bool)
	Width  float32
	Name   string                         // for screen readers
	View   func(width float32) ui.Element // what is in it, width wide
	Field  *ui.InputState                 // gets the keyboard, may be nil
	Keys   func(app.KeyEvent) (used bool) // keys before anybody else has them, may be nil
	Closed func()                         // however it was closed, may be nil

	from string // the pane that had the keyboard
	box  *ui.DivEl
	h    float32 // as it was laid out last
	side int
	floating
}

// floating is a box above the panes that takes the pointer from them.
type floating struct {
	rect  dock.Rect
	held  map[int]bool // buttons pressed in the box
	other map[int]bool // and beside it
}

const (
	calloutPad = 12
	calloutGap = 12 // to the thing
)

// OpenCallout opens it in place of another one.
func (s *Workbench) OpenCallout(c *Callout) {
	s.CloseCallout()
	c.from, c.side, c.floating = s.focus, -1, floating{}
	s.callout = c
	if c.Field != nil {
		c.Field.RequestFocus()
	}
	s.Redraw()
}

// Callout is the open one, or nil.
func (s *Workbench) Callout() *Callout { return s.callout }

// CloseCallout closes it. The pane that had the keyboard has it again.
func (s *Workbench) CloseCallout() {
	c := s.callout
	if c == nil {
		return
	}
	s.callout = nil
	if s.app != nil && s.app.UI != nil && (c.Field == nil || c.Field.HasFocus() || s.app.UI.FocusedField() == nil) {
		s.app.UI.Focus(nil)
		if c.from != "" && s.focus == c.Pane && s.Showing(c.from) {
			s.setFocus(c.from)
		}
	}
	if c.Closed != nil {
		c.Closed()
	}
	s.Redraw()
}

// calloutKey is Escape and the box's own keys.
func (s *Workbench) calloutKey(ev app.KeyEvent) bool {
	c := s.callout
	if c == nil || !ev.Down || s.popup() {
		return false
	}
	if c.Keys != nil && c.Keys(ev) {
		return true
	}
	if ev.Key != app.KeyEscape {
		return false
	}
	s.CloseCallout()
	return true
}

// calloutMouse takes out what the pane under the box must not see.
func (s *Workbench) calloutMouse(mouse []app.MouseEvent) []app.MouseEvent {
	c := s.callout
	if c == nil {
		return mouse
	}
	if !s.Showing(c.Pane) {
		s.CloseCallout()
		return mouse
	}
	return c.without(mouse)
}

// without takes out what the panes must not see: the pointer over the box, unless
// a drag from beside it goes on there.
func (c *floating) without(mouse []app.MouseEvent) []app.MouseEvent {
	if c.held == nil {
		c.held, c.other = map[int]bool{}, map[int]bool{}
	}
	var out []app.MouseEvent
	for _, m := range mouse {
		in := c.rect.Contains(m.X, m.Y)
		switch m.Kind {
		case app.MouseDown:
			if in && len(c.other) == 0 {
				c.held[m.Button] = true
				continue
			}
			c.other[m.Button] = true
		case app.MouseUp, app.MouseCancel:
			if c.held[m.Button] {
				delete(c.held, m.Button)
				continue
			}
			delete(c.other, m.Button)
		default:
			if len(c.held) > 0 || in && len(c.other) == 0 {
				continue
			}
		}
		out = append(out, m)
	}
	return out
}

// overCallout says whether a place is in the box.
func (s *Workbench) overCallout(x, y float32) bool {
	return s.callout != nil && s.callout.rect.Contains(x, y)
}

func (s *Workbench) calloutView() ui.Element {
	c, col := s.callout, s.colors
	thing, room, ok := c.At()
	if c.box != nil && c.box.Rect().H > 0 {
		c.h = c.box.Rect().H
	}
	h := c.h
	if h == 0 {
		h = 130 // about; the next frame knows
		s.Redraw()
	}
	w := min(c.Width, max(room.W-2*calloutGap, 120))
	c.rect, c.side = placeBeside(thing, room, w, h, c.side, ok)
	c.box = ui.Div().Col().W(w).P(calloutPad).Rounded(10).Bg(col.Popup).Border(1, col.PopupLine).Shadow(24, 0, 8, ui.RGBA{A: 0.4}).
		OnClick(func() {}). // else a click goes to what is under it
		Role(ui.RoleGroup, c.Name).Children(c.View(w - 2*calloutPad))
	return at(c.box, c.rect.X, c.rect.Y)
}

// placeBeside finds the place of a box w wide and h high beside a thing: at the
// right, the left, below or above it, else in the corner of the room where it
// covers least. It stays at the side where it was as long as that will do.
func placeBeside(thing, room dock.Rect, w, h float32, was int, ok bool) (dock.Rect, int) {
	const g = calloutGap
	clamp := func(v, lo, hi float32) float32 { return max(min(v, hi), lo) }
	x0, y0, x1, y1 := room.X+g, room.Y+g, room.X+room.W-g-w, room.Y+room.H-g-h
	inX, inY := func(v float32) float32 { return clamp(v, x0, x1) }, func(v float32) float32 { return clamp(v, y0, y1) }
	corners := [4]dock.Rect{{X: inX(x1), Y: inY(y1), W: w, H: h}, {X: inX(x1), Y: inY(y0), W: w, H: h}, {X: inX(x0), Y: inY(y1), W: w, H: h}, {X: inX(x0), Y: inY(y0), W: w, H: h}}
	if !ok {
		return corners[1], -1
	}
	// Only what is in sight of it counts.
	left, top := clamp(thing.X, room.X, room.X+room.W), clamp(thing.Y, room.Y, room.Y+room.H)
	right, below := clamp(thing.X+thing.W, room.X, room.X+room.W), clamp(thing.Y+thing.H, room.Y, room.Y+room.H)
	midX, midY := inX((left+right-w)/2), inY((top+below-h)/2)
	sides := [4]dock.Rect{{X: right + g, Y: midY, W: w, H: h}, {X: left - g - w, Y: midY, W: w, H: h}, {X: midX, Y: below + g, W: w, H: h}, {X: midX, Y: top - g - h, W: w, H: h}}
	fits := func(r dock.Rect) bool { return r.X >= x0 && r.X <= x1 && r.Y >= y0 && r.Y <= y1 }
	if was >= 0 && was < 4 && fits(sides[was]) {
		return sides[was], was
	}
	for i, r := range sides {
		if fits(r) {
			return r, i
		}
	}
	covers := func(r dock.Rect) float32 {
		return max(min(r.X+w, right)-max(r.X, left), 0) * max(min(r.Y+h, below)-max(r.Y, top), 0)
	}
	best := 0
	if was >= 4 {
		best = was - 4
	}
	for i := range corners {
		if covers(corners[i]) < covers(corners[best]) {
			best = i
		}
	}
	return corners[best], best + 4
}
