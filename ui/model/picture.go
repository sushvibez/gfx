package model

import (
	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/workbench"
)

// Picture is a model in a pane that shows more than that: the picture alone,
// without the viewer's buttons and lists. The pane calls Encode3D, Frame and
// HandleKey from its own, and Close at its end.
type Picture struct {
	v *view
	// OnPick is called for a click on the model: a part and one of its faces,
	// or -1 for a bare mesh. Clicks beside it have part -1.
	OnPick func(part, face int)
	// Menu is what a right click adds above the ways to look at the model.
	Menu func() []workbench.MenuItem
	// Mark is the colour of what Marks were given.
	Mark ui.RGBA

	with  []*Picture // that are seen from the same place
	marks []Marked
	later func() // to be done once the picture has a size
}

// Marked is a face of a part, or all of it with Face -1.
type Marked struct{ Part, Face int }

// Ready is a model made ready to be shown.
type Ready struct{ s *scene }

// Prepare makes a model ready. That takes a while for a large one, so it is
// done beside the UI. A Ready is for one Picture.
func Prepare(m *Model) (*Ready, error) {
	s, err := newScene(m)
	if err != nil {
		return nil, err
	}
	return &Ready{s}, nil
}

// NewPicture makes an empty one for a pane.
func NewPicture(c workbench.Context) *Picture {
	p := &Picture{v: &view{ctx: c, s: c.Shell, edges: true, hidden: map[string]bool{}, home: true, stop: func() {}}}
	p.v.of = p
	return p
}

// Together makes pictures that are seen from the same place: turning one turns
// all of them.
func Together(l ...*Picture) {
	for _, p := range l {
		p.with = l
	}
}

// Show shows a model, nil for none. The place that it is seen from stays, but
// for the first.
func (p *Picture) Show(m *Ready) {
	v := p.v
	p.marks = nil
	if m == nil {
		v.LetGo()
		v.scene, v.sel, v.over, v.box = nil, nil, false, nil
		return
	}
	v.show(m.s, nil)
	v.sel = nil
}

// Shows reports whether there is a model.
func (p *Picture) Shows() bool { return p.v.scene != nil }

// Marks sets what is marked, in the colour Mark.
func (p *Picture) Marks(l []Marked) {
	v := p.v
	p.marks, v.sel = l, nil
	if v.scene == nil {
		return
	}
	for _, m := range l {
		if m.Part < 0 || m.Part >= len(v.scene.parts) || m.Face >= len(v.scene.m.Parts[m.Part].Faces) {
			continue
		}
		v.sel = append(v.sel, ref{int32(m.Part), int32(m.Face), -1})
	}
	v.touch()
}

// Fit shows the whole model.
func (p *Picture) Fit() { p.v.fitAll() }

// Box is the box around some faces and parts, from the model's origin; ok is
// false for none.
func (p *Picture) Box(l []Marked) (lo, hi Point, ok bool) {
	if p.v.scene == nil {
		return lo, hi, false
	}
	b := noBox
	for _, m := range l {
		if m.Part < 0 || m.Part >= len(p.v.scene.parts) {
			continue
		}
		s := &p.v.scene.parts[m.Part]
		if m.Face < 0 {
			b = b.union(s.box)
			continue
		}
		for i := range s.chunks {
			if int(s.chunks[i].face) == m.Face {
				b = b.union(s.chunks[i].box)
			}
		}
	}
	return b.lo, b.hi, !b.empty()
}

// LookAt brings a box to the middle, from the side that the viewer is on. With
// near it fills the part of the picture that share says (0.5 is half of it);
// else it only comes closer than it was if the box would be tiny.
func (p *Picture) LookAt(lo, hi Point, share float64, near bool) {
	v := p.v
	if v.scene == nil || v.w < 2 || v.h < 2 || v.home {
		p.later = func() { p.LookAt(lo, hi, share, near) }
		v.touch()
		return
	}
	b := box{lo, hi}
	c := v.cam
	c.center = b.center()
	k := share * float64(min(v.w, v.h)) / max(2*b.radius(), 1e-3*v.room().radius(), 1e-9)
	if near || k > 6*c.scale || k < c.scale {
		c.scale = k
	}
	v.look(c)
}

// From sees the model from where another picture does.
func (p *Picture) From(q *Picture) {
	if q.v.home || p.v.scene == nil {
		return
	}
	p.v.home, p.v.fit = false, false
	p.v.look(q.v.cam)
}

// follow has the others see what this one does.
func (p *Picture) follow(c camera) {
	for _, q := range p.with {
		if q != p && q.v.scene != nil && q.v.cam != c {
			q.v.cam, q.v.home, q.v.fit = c, false, false
			q.v.dirty = true
		}
	}
}

// View is the picture. A name says what is in it.
func (p *Picture) View(name string) ui.Element {
	v := p.v
	if v.noGPU != "" {
		v.box = nil
		return v.s.Empty("The model can't be shown.", v.noGPU, "", nil)
	}
	v.box = ui.Div().Col().Grow().CrossFill().Shrink().Clip().Access(ui.Access{Role: ui.RoleImage, Name: name, Checked: -1, Expanded: -1}).
		Children(ui.NewCanvasFont(0, 0, v.draw).Grow().CrossFill())
	return v.box
}

// Hide says that the picture is not in the pane now.
func (p *Picture) Hide() { p.v.box, p.v.rect, p.v.press, p.v.over = nil, ui.Rect{}, 0, false }

// Rect is where the picture is in the window.
func (p *Picture) Rect() ui.Rect { return p.v.rect }

func (p *Picture) Encode3D(enc *gpu.CommandEncoder) error {
	v := p.v
	if err := v.Encode3D(enc); err != nil {
		return err
	}
	if f := p.later; f != nil && v.scene != nil && v.w >= 2 && !v.home {
		p.later = nil
		f()
	}
	return nil
}

// Frame gets the window's pointer.
func (p *Picture) Frame(dt float32, mouse []app.MouseEvent) { p.v.Frame(dt, mouse) }

// HandleKey takes the viewer's keys but for measuring.
func (p *Picture) HandleKey(e app.KeyEvent) bool {
	if e.Key == app.KeyEscape || e.Rune == 'm' || e.Rune == 'M' {
		return false
	}
	return p.v.HandleKey(e)
}

// Status says what is under the pointer, "" for nothing.
func (p *Picture) Status() string {
	if v := p.v; v.scene != nil && v.over {
		return v.status()
	}
	return ""
}

// LetGo gives back graphics memory until the picture is seen again.
func (p *Picture) LetGo() { p.v.LetGo() }

func (p *Picture) Close() { p.v.Close() }
