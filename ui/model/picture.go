package model

import (
	"math"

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
	// OnPin is called for a click on one of the Pins.
	OnPin func(id int)
	// Take is asked first about a click that is on no pin, at a place in the
	// window (see Under). If it takes the click OnPick is not called.
	Take func(x, y float32) bool
	// Mark is the colour of what Marks were given.
	Mark ui.RGBA
	// Cube shows the view cube, in a picture that has room for it.
	Cube bool

	with  []*Picture // that are seen from the same place
	marks []Marked
	later func() // to be done once the picture has a size
}

// Marked is a face of a part, or all of it with Face -1.
type Marked struct{ Part, Face int }

// Under is what is at a place in the window: an edge that is near, else a
// face. At is the place on it.
func (p *Picture) Under(x, y float32) (Pick, bool) {
	v := p.v
	if v.scene == nil || v.w < 2 || !v.has(x, y) {
		return Pick{}, false
	}
	h, ok := v.scene.pick(v.cam.ray(x-v.rect.X, y-v.rect.Y, v.w, v.h, v.scene.box), reach/v.cam.scale, v.shows)
	if !ok {
		return Pick{}, false
	}
	return Pick{Part: int(h.part), Face: int(h.face), Edge: int(h.edge), Step: -1, At: h.at, Placed: true}, true
}

// Pointer is where the pointer is in the window, for what Menu offers there.
func (p *Picture) Pointer() (x, y float32) { return p.v.x, p.v.y }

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

// Look is how a part of a picture is drawn.
type Look uint8

const (
	Full   Look = iota // in its own colour
	Pale               // with only a little of it
	Absent             // not at all
)

// Look sets how each part is drawn, until the next Show. The view stays.
func (p *Picture) Look(of func(part int) Look) {
	v := p.v
	if v.scene == nil {
		return
	}
	v.pale = make([]bool, len(v.shows))
	for i := range v.shows {
		l := of(i)
		v.shows[i], v.pale[i] = l != Absent, l == Pale
	}
	v.over, v.coated = false, false
	v.seen = v.shownBox()
	v.touch()
}

// Fit shows the whole model.
func (p *Picture) Fit() { p.v.fitAll() }

// Whole reports whether the model is seen as it was fitted, and nobody has
// moved it since. It then stays fitted when the picture's size changes.
func (p *Picture) Whole() bool { return p.v.whole() }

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
// else the zoom stays, unless the box would be tiny or not fit. Without near a
// model that is seen whole is left as it is, unless the box would be tiny.
func (p *Picture) LookAt(lo, hi Point, share float64, near bool) {
	v := p.v
	if v.scene == nil || v.w < 2 || v.h < 2 || v.home || v.fit && !near {
		p.later = func() { p.LookAt(lo, hi, share, near) }
		v.touch()
		return
	}
	b := box{lo, hi}
	c := v.cam
	c.center = b.center()
	k := share * float64(min(v.w, v.h)) / max(2*b.radius(), 1e-3*v.room().radius(), 1e-9)
	if near || k > 6*c.scale || k*0.9/share < c.scale {
		c.scale = k
	} else if v.whole() {
		return
	}
	v.fit = false
	v.look(c)
}

// From sees the model from where another picture does, whole if that one is.
func (p *Picture) From(q *Picture) {
	if q.v.home || p.v.scene == nil {
		return
	}
	p.v.home = false
	p.v.look(q.v.cam)
	p.v.fit = q.v.whole()
}

// At is where a place of the model is in the picture now.
func (p *Picture) At(q Point) (x, y float32) { return p.v.cam.toScreen(q, p.v.w, p.v.h) }

// Side is where a model is seen from.
type Side struct{ yaw, pitch float64 }

// side is one of the viewer's, by its angles in degrees.
func side(yaw, pitch float64, yUp bool) Side {
	if !yUp {
		yaw -= 90
	}
	return Side{yaw * math.Pi / 180, pitch * math.Pi / 180}
}

// Side is where the picture is seen from now.
func (p *Picture) Side() Side {
	if v := p.v; !v.home {
		return Side{v.cam.yaw, v.cam.pitch}
	}
	return side(sides[0].yaw, sides[0].pitch, p.v.cam.yUp)
}

// Turn sees the model from a side, with the same place in the middle.
func (p *Picture) Turn(s Side) {
	v := p.v
	if v.scene == nil {
		return
	}
	if v.home { // the first look, before it has a size
		v.home, v.fit = false, true
	}
	c := v.cam
	c.yaw, c.pitch = s.yaw, s.pitch
	v.look(c)
}

// maxSeen is how many places of the marks are looked at from each side.
const maxSeen = 60

// SeenFrom finds a side from which the most of some faces and parts is seen: now if that
// is about as good as any, else one of the corners. It takes a while in a large
// model, so it is for the time before the picture is shown.
func (m *Ready) SeenFrom(l []Marked, now Side) Side {
	s := m.s
	type spot struct {
		ref
		at, n Point // n is as long as the triangle is large
	}
	var spots []spot
	count := 0
	each := func(do func(part int, face int32, tri [3]uint32)) {
		for _, x := range l {
			if x.Part < 0 || x.Part >= len(s.parts) {
				continue
			}
			for _, c := range s.parts[x.Part].chunks {
				if x.Face < 0 || int(c.face) == x.Face {
					for _, t := range s.m.Parts[x.Part].Triangles[c.from:c.to] {
						do(x.Part, c.face, t)
					}
				}
			}
		}
	}
	each(func(int, int32, [3]uint32) { count++ })
	i := 0
	each(func(part int, face int32, t [3]uint32) {
		if i++; i%(count/maxSeen+1) != 0 && count > 1 {
			return
		}
		p := s.m.Parts[part].Points
		a, b, c := wide(p[t[0]]), wide(p[t[1]]), wide(p[t[2]])
		spots = append(spots, spot{ref{int32(part), face, -1}, a.add(b).add(c).mul(1.0 / 3), b.sub(a).cross(c.sub(a))})
	})
	shows := make([]bool, len(s.parts))
	for i := range shows {
		shows[i] = !s.m.Parts[i].Hidden
	}
	far := 2*s.box.radius() + 1
	seen := func(d Side) (sum float64) {
		c := camera{yaw: d.yaw, pitch: d.pitch, yUp: s.m.YUp}
		_, _, back := c.axes()
		for _, x := range spots {
			area := math.Abs(x.n.dot(back))
			if area == 0 {
				continue
			}
			if h, ok := s.surface(ray{x.at.add(back.mul(far)), back.mul(-1)}, shows); ok && (h.ref == x.ref || math.Abs(h.along-far) < 1e-4*far) {
				sum += area
			}
		}
		return sum
	}
	best, most := now, seen(now)*1.5
	for _, pitch := range []float64{28, -28} {
		for _, yaw := range []float64{35, -35, 145, -145} {
			if d := side(yaw, pitch, s.m.YUp); seen(d) > most*1.001 {
				best, most = d, seen(d)
			}
		}
	}
	return best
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
