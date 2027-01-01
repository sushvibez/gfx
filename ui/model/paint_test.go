//go:build linux || windows

package model

import (
	"math"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/workbench"
)

// TestRim: the border of a face is its outline, the seam of a cylinder is none,
// and Only keeps the faces that it is told.
func TestRim(t *testing.T) {
	m := sample()
	block, rod := &m.Parts[0], &m.Parts[1]
	length := func(p *Part, face int) (sum float64) {
		p.rim(face, func(a, b [3]float32) { sum += wide(a).dist(wide(b)) })
		return sum
	}
	for i, f := range block.Faces {
		if f.Form.Kind != Flat {
			continue
		}
		size := Point{40, 30, 20}
		n := f.Form.Dir
		want := 2 * ((1-math.Abs(n.X))*size.X + (1-math.Abs(n.Y))*size.Y + (1-math.Abs(n.Z))*size.Z)
		if got := length(block, i); math.Abs(got-want) > 1e-3 {
			t.Errorf("the border of face %d is %.3f long, not %.3f", i, got, want)
		}
	}
	for i, f := range rod.Faces {
		if f.Form.Kind != Cylinder {
			continue
		}
		if got, want := length(rod, i), 4*math.Pi*8; math.Abs(got-want) > 0.02*want {
			t.Errorf("a cylinder's border is %.2f long, not its two circles, %.2f", got, want)
		}
	}
	two := block.Only([]int{1, 4, 99})
	if len(two.Faces) != 2 || len(two.Points) != 8 || len(two.Triangles) != 4 || len(two.Edges) != 0 || two.Faces[1].Form != block.Faces[4].Form {
		t.Errorf("two faces: %+v", two)
	}
	if _, err := newScene(&Model{Parts: []Part{two}}); err != nil {
		t.Error(err)
	}
}

// TestPaint: faces take the colour they are given, also where something is in
// front of them; signs stand beside them and are clicked; the cube turns the view.
func TestPaint(t *testing.T) {
	var p *Picture
	s := workbench.New(workbench.Options{Name: "tests", Project: t.TempDir(), Theme: "dark", Sync: true, Tools: []workbench.Tool{{
		ID: "pair", Title: "pair", Icon: "file", Scene3D: true, Open: true, New: func(c workbench.Context) (workbench.Pane, error) {
			p = NewPicture(c)
			p.Cube = true
			return &pair{a: p, b: NewPicture(c)}, nil
		}}}})
	c, err := workbench.NewCapture(s, 1300, 700, 1)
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
		if err := c.Send(mouse, nil); err != nil {
			t.Fatal(err)
		}
	}
	send()
	m := sample()
	m.Parts[0].Color = ui.RGBA{R: 0.7, G: 0.7, B: 0.7, A: 1}
	inner := block("inside", Point{10, 10, 5}, Point{30, 20, 15}) // in the block
	m.Parts = append(m.Parts, inner)
	ready, err := Prepare(m)
	if err != nil {
		t.Fatal(err)
	}
	p.Show(ready)
	send()
	v := p.v
	pixel := func(q Point) (r, g, b int) {
		t.Helper()
		send(app.MouseEvent{Kind: app.MouseMove, X: 2, Y: 2})
		img, err := c.Image()
		if err != nil {
			t.Fatal(err)
		}
		x, y := v.cam.toScreen(q, v.w, v.h)
		at := img.RGBAAt(int(x+v.rect.X), int(y+v.rect.Y))
		return int(at.R), int(at.G), int(at.B)
	}
	top := -1
	for i, f := range m.Parts[0].Faces {
		if f.Form.Dir.Z > 0.9 {
			top = i
		}
	}
	green, red := ui.RGB(0x20c060), ui.RGB(0xd03020)
	at, corner := Point{20, 15, 20}, Point{2, 2, 20}
	if r, g, b := pixel(corner); r != g && g != b {
		t.Fatalf("the block is not grey: %d %d %d", r, g, b)
	}
	r0, g0, b0 := pixel(at)
	p.Paint([]Paint{{On: []Marked{{3, -1}}, Color: red, Fill: true, Rim: 2, Through: true}})
	if r, g, b := pixel(Point{20, 15, 10}); r-g < 20 || r-b < 20 {
		t.Errorf("what is inside is not seen through the block: %d %d %d", r, g, b)
	}
	if r, g, _ := pixel(corner); r-g > 6 {
		t.Errorf("red where nothing is inside: %d %d", r, g)
	}
	p.Paint([]Paint{{On: []Marked{{0, top}}, Color: green, Fill: true, Rim: 2}})
	if r, g, b := pixel(at); g < r+50 || g < b+50 {
		t.Errorf("the painted face is %d %d %d", r, g, b)
	}
	// A border alone leaves the face as it is.
	p.Paint([]Paint{{On: []Marked{{0, top}, {0, 99}, {9, 0}}, Color: green, Rim: 4}})
	if r, g, b := pixel(at); r != r0 || g != g0 || b != b0 {
		t.Errorf("only the border, and the face is %d %d %d", r, g, b)
	}
	if r, g, b := pixel(Point{20, 0, 20}); g < r+50 || g < b+50 {
		t.Errorf("the border is %d %d %d", r, g, b)
	}
	p.Look(func(i int) Look { return []Look{Absent, Full, Full, Full}[i] })
	send()
	if n := len(v.paint.coats); n != 0 {
		t.Errorf("%d colours on what is hidden", n)
	}
	p.Look(func(int) Look { return Full })
	p.Paint(nil)

	// Signs: one on the block's top, one on the box inside it.
	behind := map[int]bool{}
	sign := func(id int) func(*render.Renderer2D, *render.Font, float32, float32, bool) {
		return func(_ *render.Renderer2D, _ *render.Font, _, _ float32, b bool) { behind[id] = b }
	}
	l := []Pin{{ID: 5, On: []Marked{{0, top}}, W: 18, H: 18, Color: green, Draw: sign(5)}, {ID: 7, On: []Marked{{3, -1}}, W: 18, H: 18, Color: red, Draw: sign(7)},
		{ID: 9, On: []Marked{{12, 0}}, W: 18, H: 18, Draw: sign(9)}}
	p.Pins(l)
	send()
	send()
	if len(behind) != 2 || behind[5] || !behind[7] {
		t.Errorf("which signs are behind something: %v", behind)
	}
	hit, picked := -1, 0
	p.OnPin = func(id int) { hit = id }
	p.OnPick = func(int, int) { picked++ }
	tap := func(x, y float32) {
		t.Helper()
		send(app.MouseEvent{Kind: app.MouseMove, X: x, Y: y})
		send(app.MouseEvent{Kind: app.MouseDown, Button: 1, X: x, Y: y})
		send(app.MouseEvent{Kind: app.MouseUp, Button: 1, X: x, Y: y})
	}
	for i := range v.pins {
		q := v.pins[i].rect
		tap(v.rect.X+q.X+q.W/2, v.rect.Y+q.Y+q.H/2)
		if hit != v.pins[i].ID || picked != 0 {
			t.Errorf("a click on sign %d gives %d, and %d on the model", v.pins[i].ID, hit, picked)
		}
	}
	// One whose place is outside goes, unless it is chosen.
	p.LookAt(Point{60, 0, 0}, Point{62, 2, 2}, 0.9, true)
	send()
	send()
	if v.pins[0].rect.W != 0 {
		t.Fatalf("still at %v", v.pins[0].rect)
	}
	l[1].Chosen = true
	p.Pins(l)
	send()
	if q := v.pins[0]; q.ID != 7 || q.rect.W == 0 || q.rect.X < 0 || q.rect.Y < 0 || q.rect.X+q.rect.W > v.w || q.rect.Y+q.rect.H > v.h {
		t.Errorf("the chosen one is not at the edge: %+v", q.rect)
	}
	p.Turn(Side{1, 0.5})
	p.Fit()
	send()

	// A sign at a place: where a click was. Take has the click first, but not one on a sign.
	px, py := v.cam.toScreen(Point{20, 0, 20}, v.w, v.h)
	px, py = px+v.rect.X, py+v.rect.Y
	p.Pins(nil)
	u, ok := p.Under(px, py)
	if !ok || u.Part != 0 || !u.Placed {
		t.Fatalf("under the click: %+v, %v", u, ok)
	}
	if _, ok := p.Under(v.rect.X-5, py); ok {
		t.Error("something beside the picture")
	}
	took := 0
	p.Take = func(x, y float32) bool { took++; return true }
	picked, hit = 0, 99
	tap(px, py)
	if took != 1 || picked != 0 {
		t.Errorf("taken %d times, picked %d", took, picked)
	}
	p.Pins([]Pin{{ID: -1, At: &u.At, W: 18, H: 18, Color: green, Draw: sign(-1)}})
	send()
	send()
	q1, ok := p.PinAt(-1)
	if !ok {
		t.Fatal("no sign at the place")
	}
	tap(q1.X+q1.W/2, q1.Y+q1.H/2)
	if took != 1 || hit != -1 {
		t.Errorf("a click on the sign: taken %d times, %d", took, hit)
	}
	p.Take = nil
	p.Pins(nil)
	picked = 0
	p.Turn(Side{1, 0.5})
	p.Fit()
	send()

	// The cube: a click on its middle turns the view to the side that is in
	// front, and fits again; a drag on it turns the view with the pointer.
	q, ok := v.cubeRect()
	if !ok || v.cube.c == nil {
		t.Fatalf("no cube in %v", v.rect)
	}
	was := v.cam
	tap(q.X+q.W/2, q.Y+q.H/2)
	for range 60 {
		send()
	}
	quarter := math.Remainder(v.cam.yaw, math.Pi/4)
	if v.cam == was || v.cube.turns || math.Abs(quarter) > 1e-3 || !p.Whole() || picked != 0 {
		t.Errorf("after a click on the cube: %+v, whole %v, picked %d", v.cam, p.Whole(), picked)
	}
	p.Turn(Side{1, 0.5})
	send()
	was = v.cam
	x, y := q.X+q.W/2, q.Y+q.H/2
	send(app.MouseEvent{Kind: app.MouseMove, X: x, Y: y})
	send(app.MouseEvent{Kind: app.MouseDown, Button: 1, X: x, Y: y})
	for range 5 {
		x -= 6
		send(app.MouseEvent{Kind: app.MouseMove, Button: 1, X: x, Y: y})
	}
	send(app.MouseEvent{Kind: app.MouseUp, Button: 1, X: x, Y: y})
	if d := v.cam.yaw - was.yaw; math.Abs(d-30*0.008) > 1e-6 || v.cam.center.dist(was.center) > 1e-6 {
		t.Errorf("a drag on the cube turned it by %.3f, from %v to %v", d, was.center, v.cam.center)
	}
	p.LetGo()
	if v.cube.c != nil {
		t.Error("the cube is kept while nobody sees it")
	}
	send()
}
