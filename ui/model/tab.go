package model

import (
	"slices"

	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/dock"
	"github.com/sushvibez/gfx/ui/workbench"
)

// Tab is a model in a tab, for a program that does more with it than show it:
// it learns what the user selects and adds buttons of its own. All of it is for
// the UI goroutine. A function that is nil is not called.
type Tab struct {
	v *view
	// OnSelect is called when the user has selected something else.
	OnSelect func()
	// OnRead is called when the file was read, also again. Nothing is selected
	// then, and no step.
	OnRead func()
	// Buttons stand beside the viewer's own.
	Buttons func() []Button
	// Menu is what a right click adds above the ways to look at the model.
	Menu func() []workbench.MenuItem
	// Above is a strip between the buttons and the picture, nil for none.
	Above func() ui.Element
	// OnClose is called when the tab is closed.
	OnClose func()
}

// Button is one with words in it. One that is Off is grey; its Tip may say why.
type Button struct {
	Label, Tip string
	Run        func()
	Off        bool
}

// Pick is a thing that is selected: a part, one of its faces or edges, or a
// step. What it is not is -1.
type Pick struct {
	Part, Face, Edge, Step int
	// At is the place on it that was clicked, from Model.Origin, if Placed.
	At     Point
	Placed bool
}

// Path is the file's, which changes when it is moved.
func (t *Tab) Path() string { return t.v.path }

// Pane is the tab's ID.
func (t *Tab) Pane() string { return t.v.ctx.ID }

// Model is what is shown, nil while there is none.
func (t *Tab) Model() *Model {
	if t.v.scene == nil {
		return nil
	}
	return t.v.scene.m
}

// Reading reports whether the file is being read.
func (t *Tab) Reading() bool { return t.v.loading }

// Unit is what the lengths are in, "" if nobody has said it.
func (t *Tab) Unit() string {
	if t.v.scene == nil {
		return ""
	}
	return t.v.unitName()
}

// Selected is what is selected, in the order of the clicks.
func (t *Tab) Selected() (out []Pick) {
	v := t.v
	if v.scene == nil {
		return nil
	}
	for _, r := range v.sel {
		at, ok := v.places[r]
		out = append(out, Pick{int(r.part), int(r.face), int(r.edge), -1, at, ok})
	}
	if v.step >= 0 {
		out = append(out, Pick{-1, -1, -1, v.step, Point{}, false})
	}
	return out
}

// Select selects things as the user would. What is not there, or hidden, is
// left out. OnSelect is not called.
func (t *Tab) Select(l []Pick) {
	v := t.v
	if v.scene == nil {
		return
	}
	v.sel, v.places, v.step = nil, map[ref]Point{}, -1
	for _, p := range l {
		switch m := v.scene.m; {
		case p.Step >= 0 && p.Part < 0:
			if p.Step < len(m.Steps) {
				v.step = p.Step
			}
		case p.Part < 0 || p.Part >= len(m.Parts) || !v.shows[p.Part] || p.Face >= len(m.Parts[p.Part].Faces) || p.Edge >= len(m.Parts[p.Part].Edges):
		default:
			r := ref{int32(p.Part), int32(max(p.Face, -1)), int32(max(p.Edge, -1))}
			if slices.Contains(v.sel, r) {
				continue
			}
			v.sel = append(v.sel, r)
			if p.Placed {
				v.places[r] = p.At
			}
		}
	}
	v.touch()
}

// Show shows another model in place of the file's until the file is read again,
// such as it was after a step. The view and the step stay.
func (t *Tab) Show(m *Ready) {
	v := t.v
	step := v.step
	v.show(m.s, nil)
	if step < len(m.s.m.Steps) {
		v.step = step
	}
}

// Place is where a model's place is in the window.
func (t *Tab) Place(p Point) (x, y float32) {
	x, y = t.v.cam.toScreen(p, t.v.w, t.v.h)
	return x + t.v.rect.X, y + t.v.rect.Y
}

// Anchor is where the selected things are in the window, for a box beside them,
// and the picture's place, which the box is to stay in. ok is false while they
// are out of sight. See workbench.Callout.
func (t *Tab) Anchor() (thing, room dock.Rect, ok bool) {
	v := t.v
	room = dock.Rect{X: v.rect.X, Y: v.rect.Y, W: v.rect.W, H: v.rect.H}
	if v.scene == nil || v.box == nil || v.w < 2 {
		return thing, room, false
	}
	x0, y0, x1, y1 := v.w, v.h, float32(0), float32(0)
	add := func(p Point, by float32) {
		x, y := v.cam.toScreen(p, v.w, v.h)
		x0, y0, x1, y1 = min(x0, x-by), min(y0, y-by), max(x1, x+by), max(y1, y+by)
	}
	first := true
	for _, r := range v.sel {
		if first {
			x0, y0, x1, y1, first = 1e9, 1e9, -1e9, -1e9, false
		}
		b := v.scene.around(r)
		if b.empty() {
			continue
		}
		size := b.size()
		at, placed := v.places[r]
		if placed && (size.len()*v.cam.scale > 0.4*float64(min(v.w, v.h))) {
			add(at, 10) // it is large: beside the place that was clicked
			continue
		}
		for i := range 8 {
			add(b.lo.add(Point{size.X * float64(i&1), size.Y * float64(i>>1&1), size.Z * float64(i>>2)}), 2)
		}
	}
	x0, y0, x1, y1 = max(x0, 0), max(y0, 0), min(x1, v.w), min(y1, v.h)
	if first || x0 >= x1 || y0 >= y1 {
		return thing, room, false
	}
	return dock.Rect{X: room.X + x0, Y: room.Y + y0, W: x1 - x0, H: y1 - y0}, room, true
}

// around is the box around a part, a face or an edge.
func (s *scene) around(r ref) box {
	p := &s.parts[r.part]
	switch {
	case r.edge >= 0:
		return p.edges[r.edge]
	case r.face < 0:
		return p.box
	}
	b := noBox
	for i := range p.chunks {
		if p.chunks[i].face == r.face {
			b = b.union(p.chunks[i].box)
		}
	}
	return b
}

// picked tells the program that the user has selected something else.
func (v *view) picked() {
	if t := v.tab; t != nil && t.OnSelect != nil {
		t.OnSelect()
	}
}

// FileMoved is called when the file has another name.
func (v *view) FileMoved(path string) { v.path, v.ctx.ID = path, v.s.FileTab(path) }
