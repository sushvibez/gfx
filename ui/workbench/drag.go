package workbench

import (
	"slices"

	"github.com/sushvibez/gfx/ui"

	"github.com/sushvibez/gfx/ui/dock"
)

// paneDrag is a pane being carried to another place by its icon, header or
// tab.
type paneDrag struct {
	id           string // pressed; "" none
	on           bool   // it has travelled: a drag, not a click
	x0, y0, x, y float32
	target       dock.Target
	valid        bool
}

// dragSlop is how far a press travels before it is a drag.
const dragSlop = 6

// dragSource lets the pointer carry a pane by el.
func (s *Workbench) dragSource(el *ui.DivEl, id string) {
	el.OnPointer(func(x, y float32, ph ui.DragPhase) {
		switch ph {
		case ui.DragStart:
			if !s.popup() {
				s.drag = paneDrag{id: id, x0: x, y0: y}
			}
		case ui.DragMove:
			s.dragTo(x, y)
		case ui.DragEnd:
			s.dropPane()
		}
	})
}

func (s *Workbench) dragTo(x, y float32) {
	d := &s.drag
	if d.id == "" {
		return
	}
	if !d.on && max(x-d.x0, d.x0-x, y-d.y0, d.y0-y) < dragSlop {
		return
	}
	d.on, d.x, d.y = true, x, y
	d.target, d.valid = s.arr.DropAt(x, y, s.rails, s.tabRects)
	s.Redraw()
}

func (s *Workbench) dropPane() {
	d := s.drag
	s.drag = paneDrag{}
	if !d.on || d.id == "" {
		return
	}
	if d.valid && !s.stays(d.id, d.target) {
		s.layout.Drop(d.id, s.railIndex(d.target))
		s.layoutChanged()
		s.setFocus(d.id)
	}
	s.Redraw()
}

// stays reports a drop on the place the pane is already open at.
func (s *Workbench) stays(id string, t dock.Target) bool {
	return t.Slot != dock.Main && t.Index < 0 && s.layout.PlaceOf(id) == t.Slot
}

// railIndex turns a position among the icons drawn into one among all the
// side's tools: the layout may hold some that cannot be shown.
func (s *Workbench) railIndex(t dock.Target) dock.Target {
	if t.Slot == dock.Main || t.Index < 0 {
		return t
	}
	shown := s.railTools(t.Slot)
	if t.Index >= len(shown) {
		t.Index = -1
	} else {
		t.Index = slices.Index(s.layout.ToolsAt(t.Slot), shown[t.Index])
	}
	return t
}

func (s *Workbench) cancelDrag() {
	if s.win != nil {
		s.win.cancelCarry()
	}
	if f := s.carrying(); f != nil {
		f.putDown()
	}
	if s.drag.id != "" {
		s.drag = paneDrag{}
		s.Redraw()
	}
}

// dragView draws where the pane would land and its label by the pointer.
func (s *Workbench) dragView(root *ui.DivEl) {
	d, c := s.drag, s.colors
	if !d.on {
		return
	}
	if d.valid {
		m := d.target.Mark
		box := ui.Div().Size(m.W, m.H)
		if m.W <= 2 || m.H <= 2 {
			box.Bg(c.Accent).Rounded(1)
		} else {
			box.Bg(c.DropFill).Border(1, c.Accent).Rounded(radius)
		}
		root.Children(ui.Overlay(box, m.X, m.Y))
	}
	label := ui.Div().Row().H(tabH).PadXY(8, 0).Gap(6).Rounded(6).ItemsCenter().Bg(c.Popup).Border(1, c.PopupLine).
		Shadow(12, 0, 4, ui.RGBA{A: 0.35}).Children(Icon(s.iconOf(d.id), 18, c.Text), s.text(s.title(d.id), c.Text))
	root.Children(ui.Overlay(label, d.x+12, d.y+10).SnapToWindow(4))
}
