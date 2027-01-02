package workbench

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
)

// carry is a file or folder of the tree on its way to another folder, and all
// that are chosen with it. Let go there, it is moved; with Ctrl held it is
// copied.
type carry struct {
	n            *fileNode // pressed; nil for none
	all          []*fileNode
	on           bool // it has travelled: a drag, not a click
	copy         bool
	x0, y0, x, y float32
	to           string  // the folder it would go to, "" for nowhere
	why          string  // why not, in words
	rest         float32 // seconds over the closed folder at
	at           string
}

const (
	carrySlop  = 10  // how far a press travels before it carries a file
	carryOpens = 0.7 // seconds until a closed folder opens under it
	carryEdge  = 28  // the part of the list at its top and bottom where it scrolls
	carrySpeed = 520 // pixels a second there, at most
)

// drag is the pointer on a row, from its press on.
func (f *files) drag(r *Row, x, y float32, ph ui.DragPhase) {
	s, d := f.Shell, &f.carry
	switch ph {
	case ui.DragStart:
		*d = carry{}
		if n, z := f.nodeOf(r), f.place(); n != nil && n != f.root && !s.popup() && y >= z.Y && y < z.Y+z.H { // a row reaches out of the list's view
			*d = carry{n: n, all: f.allWith(n), x0: x, y0: y}
		}
	case ui.DragMove:
		if d.n == nil || !d.on && max(x-d.x0, d.x0-x, y-d.y0, d.y0-y) < carrySlop {
			return
		}
		d.on, d.x, d.y = true, x, y
		f.aim()
	case ui.DragEnd:
		was := *d
		f.putDown()
		if !was.on || was.n == nil || was.to == "" {
			return
		}
		if was.copy {
			s.copyInto(was.to, pathsOf(was.all), false)
		} else {
			s.moveInto(was.to, pathsOf(was.all))
		}
	}
}

// putDown ends the drag with nothing done.
func (f *files) putDown() {
	if f.carry.n != nil {
		f.carry, f.over = carry{}, ""
		f.Shell.Redraw()
	}
}

// nodeOf is the file or folder of a row, nil for a line that says something.
func (f *files) nodeOf(r *Row) *fileNode {
	key, _ := r.Key.(string)
	if key == "" || strings.Contains(key, "\x00") {
		return nil
	}
	return f.node(key)
}

// aim says where the file would go from here.
func (f *files) aim() {
	d, z := &f.carry, f.place()
	d.to, d.why = "", ""
	if f.Shell.copying != nil {
		d.why = f.Shell.copying.already()
	} else if d.x >= z.X && d.x < z.X+z.W && d.y >= z.Y && d.y < z.Y+z.H {
		to := f.folderAt(d.y - z.Y)
		itself := func(n *fileNode) bool { return n.dir && within(n.path, to) }
		there := func(n *fileNode) bool { return SamePath(filepath.Dir(n.path), to) }
		switch {
		case slices.ContainsFunc(d.all, itself):
			if to != d.n.path { // over itself it says nothing: that is where a drag begins
				d.why = "A folder can't go into itself"
			}
		case !d.copy && !slices.ContainsFunc(d.all, func(n *fileNode) bool { return !there(n) }): // all are there
		default:
			d.to = to
		}
	}
	f.over = d.to
	f.Shell.Redraw()
}

// place is where the list is in the window.
func (f *files) place() ui.Rect {
	if f.zone == nil {
		return ui.Rect{}
	}
	return f.zone.Rect()
}

// Frame has the pointer's Ctrl, scrolls the tree at its edges and opens a
// folder that the pointer rests on.
func (f *files) Frame(dt float32, mouse []app.MouseEvent) {
	d := &f.carry
	for _, m := range mouse {
		if m.Kind == app.MouseCancel {
			if m.Button <= 1 {
				f.putDown()
			}
		} else if d.copy != m.Ctrl && d.n != nil {
			if d.copy = m.Ctrl; d.on {
				f.aim()
			}
		}
	}
	if !d.on {
		return
	}
	// The key alone is no event on every system.
	if s := f.Shell; len(mouse) == 0 && s.app != nil && s.app.Win != nil {
		if held, known := app.CtrlHeld(); known && held != d.copy {
			d.copy = held
			f.aim()
		}
	}
	z, sc := f.place(), f.Rows.list.Scroll()
	if d.x < z.X || d.x >= z.X+z.W {
		d.at = ""
		return
	}
	by := float32(0)
	if in := d.y - z.Y; in < carryEdge {
		by = -min((carryEdge-in)/carryEdge, 1)
	} else if in > z.H-carryEdge {
		by = min((in-z.H+carryEdge)/carryEdge, 1)
	}
	if y := max(0, min(sc.Y+by*carrySpeed*min(dt, 0.1), sc.MaxY())); by != 0 && y != sc.Y {
		sc.Y = y
		f.aim()
	}
	at := ""
	if i := f.rowAt(d.y - z.Y); i >= 0 {
		if n := f.nodeOf(&f.Rows.rows[i]); n != nil && n.dir && !n.open && !slices.Contains(d.all, n) {
			at = n.path
		}
	}
	if at != d.at {
		d.at, d.rest = at, 0
		return
	}
	if d.rest += dt; at != "" && d.rest >= carryOpens {
		d.at = ""
		f.expand(f.node(at))
	}
}

// Animating: the tree moves under a file that is carried.
func (f *files) Animating() bool { return f.carry.on }

// carrying is the tree from which a file is being dragged, nil for none.
func (s *Workbench) carrying() *files {
	if h := s.panes[FilesID]; h != nil {
		if f, ok := h.pane.(*files); ok && f.carry.on {
			return f
		}
	}
	return nil
}

// carryView is the label at the pointer: what would happen, and where.
func (s *Workbench) carryView(root *ui.DivEl) {
	f := s.carrying()
	if f == nil {
		return
	}
	d, c := f.carry, s.colors
	what := "Move "
	if d.copy {
		what = "Copy "
	}
	icon, text, color := f.icon(d.n), what+things(d.all), c.Muted
	switch {
	case d.why != "":
		icon, text = "warning", d.why
	case d.to != "":
		text, color = text+" to "+filepath.Base(d.to), c.Text
	}
	label := ui.Div().Row().H(tabH).PadXY(8, 0).Gap(6).Rounded(6).ItemsCenter().Bg(c.Popup).Border(1, c.PopupLine).
		Shadow(12, 0, 4, ui.RGBA{A: 0.35}).Children(Icon(icon, 16, c.Icon), s.text(s.elide(text, 420), color))
	root.Children(ui.Overlay(label, d.x+14, d.y+12).SnapToWindow(4))
}
