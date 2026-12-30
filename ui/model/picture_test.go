//go:build linux || windows

package model

import (
	"slices"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/workbench"
)

// pair is a pane with two pictures that are seen from the same place.
type pair struct {
	a, b *Picture
	low  bool // with something else below
}

func (p *pair) ID() string      { return "pair" }
func (p *pair) Title() string   { return "pair" }
func (p *pair) SetFocused(bool) {}
func (p *pair) View() ui.Element {
	all := ui.Div().Col().Grow().CrossFill().Children(ui.Div().Row().Grow().CrossFill().Shrink().Children(p.a.View("before"), p.b.View("now")))
	if p.low {
		all.Children(ui.Div().CrossFill().H(400))
	}
	return all
}
func (p *pair) Encode3D(enc *gpu.CommandEncoder) error {
	if err := p.a.Encode3D(enc); err != nil {
		return err
	}
	return p.b.Encode3D(enc)
}
func (p *pair) Frame(dt float32, mouse []app.MouseEvent) { p.a.Frame(dt, mouse); p.b.Frame(dt, mouse) }
func (p *pair) HandleKey(e app.KeyEvent) bool            { return p.a.HandleKey(e) }
func (p *pair) Close() error                             { p.a.Close(); p.b.Close(); return nil }

// TestPicture: two pictures in a pane go together, tell what is clicked, and
// have marks that a click leaves alone.
func TestPicture(t *testing.T) {
	var p *pair
	s := workbench.New(workbench.Options{Name: "tests", Project: t.TempDir(), Theme: "dark", Sync: true, Tools: []workbench.Tool{{
		ID: "pair", Title: "pair", Icon: "file", Scene3D: true, Open: true, New: func(c workbench.Context) (workbench.Pane, error) {
			p = &pair{a: NewPicture(c), b: NewPicture(c)}
			Together(p.a, p.b)
			return p, nil
		}}}})
	c, err := workbench.NewCapture(s, 1200, 700, 1)
	if err != nil {
		t.Skip("no GPU to draw with: ", err)
	}
	defer func() {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	}()
	s.Open("pair")
	send := func(mouse ...app.MouseEvent) {
		t.Helper()
		for range 3 {
			if err := c.Send(mouse, nil); err != nil {
				t.Fatal(err)
			}
			mouse = nil
		}
	}
	send() // without a model
	for _, x := range []*Picture{p.a, p.b} {
		green := sample()
		green.Parts[0].Color = ui.RGBA{R: 0.1, G: 0.8, B: 0.2, A: 1}
		m, err := Prepare(green)
		if err != nil {
			t.Fatal(err)
		}
		x.Show(m)
	}
	send()
	if !p.a.Shows() || p.a.Rect().W < 300 || p.b.Rect().X <= p.a.Rect().X {
		t.Fatalf("%v, %v", p.a.Rect(), p.b.Rect())
	}

	part, face := -2, -2
	p.a.OnPick = func(i, f int) { part, face = i, f }
	p.a.Marks([]Marked{{0, 1}, {1, -1}, {9, 0}, {0, 99}})
	if len(p.a.v.sel) != 2 {
		t.Errorf("marks of what is not there: %v", p.a.v.sel)
	}
	click := func(q Point) {
		x, y := p.a.v.cam.toScreen(q, p.a.v.w, p.a.v.h)
		x, y = x+p.a.Rect().X, y+p.a.Rect().Y
		send(app.MouseEvent{Kind: app.MouseMove, X: x, Y: y})
		send(app.MouseEvent{Kind: app.MouseDown, Button: 1, X: x, Y: y})
		send(app.MouseEvent{Kind: app.MouseUp, Button: 1, X: x, Y: y})
	}
	click(Point{20, 15, 20})
	if part != 0 || face != 1 || len(p.a.v.sel) != 2 {
		t.Errorf("clicked part %d, face %d, marks %v", part, face, p.a.v.sel)
	}

	// A part that is absent is neither drawn nor clicked, a pale one is.
	p.a.Marks(nil)
	pixel := func(q Point) (r, g, b int) {
		x, y := p.a.v.cam.toScreen(q, p.a.v.w, p.a.v.h)
		x, y = x+p.a.Rect().X, y+p.a.Rect().Y
		send(app.MouseEvent{Kind: app.MouseMove, X: 2, Y: 2})
		img, err := c.Image()
		if err != nil {
			t.Fatal(err)
		}
		at := img.RGBAAt(int(x), int(y))
		return int(at.R), int(at.G), int(at.B)
	}
	top := Point{20, 15, 20}
	r0, g0, b0 := pixel(top)
	cam := p.a.v.cam
	look := func(l Look) {
		p.a.Look(func(i int) Look {
			if i == 0 {
				return l
			}
			return Full
		})
	}
	look(Pale)
	r1, g1, b1 := pixel(top)
	spread := func(r, g, b int) int { return max(r, g, b) - min(r, g, b) }
	if spread(r1, g1, b1) >= spread(r0, g0, b0) {
		t.Errorf("not paler: %d %d %d, then %d %d %d", r0, g0, b0, r1, g1, b1)
	}
	look(Absent)
	part = -2
	click(top)
	if r2, g2, b2 := pixel(top); part == 0 || r2 == r1 && g2 == g1 && b2 == b1 || p.a.v.cam != cam {
		t.Errorf("part %d is clicked, colour %d %d %d", part, r2, g2, b2)
	}
	look(Full)
	if r2, g2, b2 := pixel(top); r2 != r0 || g2 != g0 || b2 != b0 {
		t.Errorf("not as before: %d %d %d", r2, g2, b2)
	}

	// A model that is seen whole stays so in a smaller window, and a part that
	// is seen anyway moves nothing. One that was moved is left alone.
	size := func(low bool) {
		p.low = low
		s.Redraw()
		send()
	}
	inside := func() bool {
		b := p.a.v.shownBox()
		for i := range 8 {
			q := Point{b.lo.X, b.lo.Y, b.lo.Z}
			if i&1 != 0 {
				q.X = b.hi.X
			}
			if i&2 != 0 {
				q.Y = b.hi.Y
			}
			if i&4 != 0 {
				q.Z = b.hi.Z
			}
			x, y := p.a.v.cam.toScreen(q, p.a.v.w, p.a.v.h)
			if x < 0 || y < 0 || x > p.a.v.w || y > p.a.v.h {
				return false
			}
		}
		return true
	}
	if b, _, ok := p.a.Box([]Marked{{1, -1}}); !p.a.Whole() || !inside() || !ok {
		t.Error("not whole at first")
	} else if p.a.LookAt(b, b.add(Point{8, 8, 20}), 0.4, false); !p.a.Whole() {
		t.Error("moved to a part that is seen")
	}
	size(true)
	if !p.a.Whole() || !inside() || p.a.v.cam.scale >= cam.scale {
		t.Errorf("lower: whole %v, inside %v, %v", p.a.Whole(), inside(), p.a.v.cam)
	}
	p.a.v.zoom(1.4, 50, 50)
	moved := p.a.v.cam
	size(false)
	if p.a.Whole() || p.a.v.cam != moved {
		t.Errorf("a moved model is moved again: %v, %v", p.a.v.cam, moved)
	}
	p.a.Fit()
	send()

	lo, hi, ok := p.a.Box([]Marked{{1, -1}})
	if !ok || hi.Z != 25 || lo.Z != 0 {
		t.Fatalf("the rod's box: %v, %v, %v", lo, hi, ok)
	}
	if _, _, ok := p.a.Box([]Marked{{7, 0}}); ok {
		t.Error("a box around nothing")
	}
	was := p.a.v.cam
	p.a.LookAt(lo, hi, 0.6, true)
	send()
	if p.a.v.cam.scale <= was.scale || p.a.v.cam != p.b.v.cam {
		t.Errorf("not enlarged, or not together: %v, %v", p.a.v.cam, p.b.v.cam)
	}

	// Each side of the block, seen from where it can be seen; one that is seen
	// already needs no turn.
	m, err := Prepare(sample())
	if err != nil {
		t.Fatal(err)
	}
	from := p.a.Side()
	if d := m.SeenFrom(nil, from); d != from {
		t.Errorf("nothing to see turns it to %v", d)
	}
	turned := 0
	for i := range m.s.m.Parts[0].Faces {
		d := m.SeenFrom([]Marked{{0, i}}, from)
		cam := camera{yaw: d.yaw, pitch: d.pitch}
		_, _, back := cam.axes()
		c := m.s.parts[0].chunks[slices.IndexFunc(m.s.parts[0].chunks, func(c chunk) bool { return int(c.face) == i })]
		out := c.box.center().sub(m.s.parts[0].box.center())
		if out.dot(back) <= 0 {
			t.Errorf("face %d is not seen from %v", i, d)
		}
		if d != from {
			turned++
		}
	}
	if turned == 0 || turned > 5 {
		t.Errorf("turned for %d of 6 faces", turned)
	}
	p.a.Turn(Side{1, 0.5})
	send()
	if p.b.Side() != (Side{1, 0.5}) {
		t.Errorf("turned to %v", p.b.Side())
	}

	p.a.Show(nil)
	send()
	if p.a.Shows() || !p.b.Shows() {
		t.Error("one is empty now, the other not")
	}
}
