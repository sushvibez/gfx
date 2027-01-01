//go:build linux || windows

package model

import (
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
)

// pipe is a closed tube that stands on z = 0.
func pipe(name string, c Point, in, out, h float64) Part {
	p := Part{Name: name}
	const n = 60
	ring := func(r, z float64) uint32 {
		from := uint32(len(p.Points))
		for i := range n {
			s, co := math.Sincos(2 * math.Pi * float64(i) / n)
			p.Points = append(p.Points, [3]float32{float32(c.X + r*co), float32(c.Y + r*s), float32(z)})
		}
		return from
	}
	band := func(a, b uint32) {
		from := len(p.Triangles)
		for i := range uint32(n) {
			j := (i + 1) % n
			p.Triangles = append(p.Triangles, [3]uint32{a + i, a + j, b + j}, [3]uint32{a + i, b + j, b + i})
		}
		p.Faces = append(p.Faces, Face{From: from, To: len(p.Triangles)})
	}
	band(ring(out, 0), ring(out, h))
	band(ring(out, h), ring(in, h))
	band(ring(in, h), ring(in, 0))
	band(ring(in, 0), ring(out, 0))
	return p
}

func (c *cap2D) area() (sum float64) {
	for _, s := range c.slabs() {
		sum += (s.high - s.low) * (s.lowRight - s.lowLeft + s.highRight - s.highLeft) / 2
	}
	return sum
}

func allOf(m *Model) []bool {
	out := make([]bool, len(m.Parts))
	for i := range out {
		out[i] = true
	}
	return out
}

func TestSection(t *testing.T) {
	m := sample()
	m.Parts = append(m.Parts, pipe("pipe", Point{100, 20, 0}, 5, 10, 30), rod("lid", Point{100, 60, 0}, 8, 20))
	s, err := newScene(m)
	if err != nil {
		t.Fatal(err)
	}
	circle := func(r float64, n int) float64 { return float64(n) / 2 * r * r * math.Sin(2*math.Pi/float64(n)) }
	pyramid := func(z float64) float64 { k := 20 * (1 - z/15); return k * k }
	for _, x := range []struct {
		axis     int
		at       float64
		part     int
		area     float64
		in, out  Point
		has, not [2]float64
	}{
		{2, 7, 0, 1200, Point{20, 15, 7}, Point{20, 45, 7}, [2]float64{20, 15}, [2]float64{20, 45}},
		{0, 7, 0, 600, Point{7, 15, 9}, Point{7, 15, 25}, [2]float64{15, 9}, [2]float64{15, 25}},
		{1, 7, 0, 800, Point{20, 7, 9}, Point{20, 7, 25}, [2]float64{9, 20}, [2]float64{25, 20}},
		{2, 7, 2, pyramid(7), Point{70, 10, 7}, Point{61, 1, 7}, [2]float64{70, 10}, [2]float64{61, 1}},
		{2, 7, 3, circle(10, 60) - circle(5, 60), Point{107, 20, 7}, Point{100, 20, 7}, [2]float64{107, 20}, [2]float64{100, 20}},
		{0, 100, 3, 2 * 5 * 30, Point{100, 27, 7}, Point{100, 21, 7}, [2]float64{27, 7}, [2]float64{21, 7}},
	} {
		for _, side := range []float64{1, -1} {
			c := s.section(x.axis, side, x.at, allOf(m))
			i := slices.IndexFunc(c.caps, func(c cap2D) bool { return c.part == x.part })
			if i < 0 {
				t.Errorf("axis %d at %g: part %d is not closed; open %v", x.axis, x.at, x.part, c.open)
				continue
			}
			if a := c.caps[i].area(); math.Abs(a-x.area) > 5e-3*x.area { // its pieces overlap by a hair
				t.Errorf("axis %d at %g, part %d: the cut is %g, not %g", x.axis, x.at, x.part, a, x.area)
			}
			if c.flat(x.in) != x.has || !c.caps[i].has(x.has) || c.caps[i].has(x.not) {
				t.Errorf("axis %d at %g, part %d: inside is %v, outside %v", x.axis, x.at, x.part, c.caps[i].has(x.has), c.caps[i].has(x.not))
			}
			// From the side that was taken away the cut is what is hit first.
			s.cut = c
			n := axisPoint(x.axis, side, 0, 0)
			if h, ok := s.surface(ray{x.in.add(n.mul(200)), n.mul(-1)}, allOf(m)); !ok || int(h.part) != x.part || h.face != -1 || h.at.dist(x.in) > 1e-2 {
				t.Errorf("axis %d at %g: looking at part %d meets %+v", x.axis, x.at, x.part, h)
			}
			s.cut = nil
		}
	}

	// The rods have no bottom, so they are open when they are cut along, and
	// closed when they are cut across.
	if c := s.section(0, 1, 100, allOf(m)); !slices.Equal(c.open, []int{4}) {
		t.Errorf("open along are %v", c.open)
	}
	if c := s.section(2, 1, 7, allOf(m)); len(c.open) != 0 || len(c.caps) != 5 {
		t.Errorf("open across are %v of %d", c.open, len(c.caps))
	}
	// What is hidden is not cut, and a cut in a face's own plane takes the face.
	shows := allOf(m)
	shows[0] = false
	if c := s.section(2, 1, 20, shows); len(c.caps) != 3 {
		t.Errorf("%d parts are cut at 20", len(c.caps))
	}
	if c := s.section(2, 1, 20, allOf(m)); !c.gone(Point{20, 15, 20}) || len(c.caps) != 4 {
		t.Errorf("at the block's top: gone %v, %d cut", c.gone(Point{20, 15, 20}), len(c.caps))
	}
}

// TestSectionRound cuts a fine ball in many places: it is always closed.
func TestSectionRound(t *testing.T) {
	p := Part{Name: "ball"}
	const n, k = 90, 45
	for i := range k + 1 {
		for j := range n + 1 { // the seam has its points twice
			a, b := math.Pi*float64(i)/k, 2*math.Pi*float64(j%n)/n
			p.Points = append(p.Points, thin(Point{30 + 20*math.Sin(a)*math.Cos(b), 20 * math.Sin(a) * math.Sin(b), 20 * math.Cos(a)}))
		}
	}
	for i := range uint32(k) {
		for j := range uint32(n) {
			q := i*(n+1) + j
			p.Triangles = append(p.Triangles, [3]uint32{q, q + 1, q + n + 2}, [3]uint32{q, q + n + 2, q + n + 1})
		}
	}
	m := &Model{Parts: []Part{p}}
	s, err := newScene(m)
	if err != nil {
		t.Fatal(err)
	}
	for axis := range 3 {
		mid := s.box.center().along(axis)
		for d := -19.5; d < 19.6; d += 1.5 {
			c := s.section(axis, 1, mid+d, []bool{true})
			if len(c.caps) != 1 {
				t.Errorf("axis %d at %g: %d caps, open %v", axis, d, len(c.caps), c.open)
				continue
			}
			want := math.Pi * (400 - d*d)
			if a := c.caps[0].area(); math.Abs(a-want) > 0.03*want+2 {
				t.Errorf("axis %d at %g: the cut is %g, not %g", axis, d, a, want)
			}
		}
	}
}

func TestSectionView(t *testing.T) {
	m := sample()
	m.Parts = append(m.Parts, pipe("pipe", Point{100, 20, 0}, 5, 10, 30))
	w := open(t, "dark", give(m))
	w.press("Grid")
	w.key('0', 0)
	ground := w.pixel(Point{100, 60, 0})
	w.key('s', 0)
	w.shows("Section at 55 mm", "Section across Y", "Show the other side")
	w.press("Section across Y")
	if w.v.sect.side != -1 {
		t.Error("the side that the viewer is on stays")
	}
	w.shows("Section at 29 mm")
	// Across Y at 15: through the block, the scan and the pipe.
	w.v.sect.at.Set(15)
	w.v.section()
	w.send(nil)
	w.shows("Section at 15 mm")
	if c := w.pixel(Point{39, 2, 19}); c == ground {
		t.Log("seen behind it is something else")
	}
	in := Point{20, 15, 10}
	a := w.pixel(in)
	if a == ground {
		t.Errorf("the cut of the block is not drawn: %v", a)
	}
	w.save("model-section-dark")
	w.click(in, 1, false)
	w.shows("Name block", "Size 40 x 30 x 20 mm")
	if l := w.v.tab.Selected(); len(l) != 1 || l[0].Part != 0 || l[0].Face != -1 || !l[0].Placed || l[0].At.dist(in) > 0.2 {
		t.Errorf("a click on the cut selects %+v", l)
	}
	w.save("model-section-chosen-dark")
	w.key(0, app.KeyEscape)
	// A hidden part has no cut.
	w.press("Hide block")
	if c := w.pixel(in); c == a {
		t.Error("the cut stays when the part is hidden")
	}
	w.press("Show block")
	w.press("Show the other side")
	w.save("model-section-other-dark")
	// The rod has no bottom.
	w.v.sect.at.Set(50)
	w.v.section()
	w.send(nil)
	w.shows("rod is no closed body: it stays open at the cut")
	w.save("model-section-open-dark")
	w.key('s', 0)
	if w.v.scene.cut != nil || w.node("Show the other side") != nil {
		t.Error("the section stays")
	}

	// X-ray: what is behind a face can be picked.
	w.key('x', 0)
	behind := Point{0, 15, 0} // the edge at the back of the block's foot
	w.click(behind, 1, false)
	if l := w.v.sel; len(l) != 1 || l[0].edge < 0 {
		t.Errorf("behind a face a click selects %v", l)
	}
	w.save("model-xray-dark")
	w.press("rod")
	w.key('s', 0)
	w.s.SetTheme("light")
	w.send(nil)
	w.save("model-xray-light")
	w.key('x', 0)
	w.save("model-section-light")
}

func TestTree(t *testing.T) {
	m := &Model{Unit: "mm", Groups: []Group{{Name: "frame"}, {Name: "side", Within: 1}, {Name: "nothing"}, {Name: "drive"}},
		Steps: []Step{{Name: "Base", What: "Extrude"}, {Name: "", What: "Hole"}, {Name: "Rib", What: "Extrude", Off: true}}}
	for i, in := range []int{1, 2, 2, 4, 0, 1} {
		p := block(string(rune('a'+i)), Point{float64(30 * i), 0, 0}, Point{float64(30*i + 20), 20, 20})
		p.Within, p.Color = in, ui.RGB(0x4f9d69)
		m.Parts = append(m.Parts, p)
	}
	var out []string
	for _, n := range m.tree() {
		name := ""
		if n.group {
			name = m.Groups[n.i].Name
		} else {
			name = m.Parts[n.i].Name
		}
		out = append(out, strings.Repeat(" ", n.depth)+name)
	}
	if s := strings.Join(out, "|"); s != "frame| a| side|  b|  c| f|drive| d|e" {
		t.Errorf("the tree is %q", s)
	}

	w := &window{}
	var tab *Tab
	told, read := 0, 0
	w = openOptions(t, "dark", true, Options{Read: give(m), Opened: func(x *Tab) {
		tab = x
		x.OnSelect = func() { told++ }
		x.OnRead = func() { read++ }
		x.Buttons = func() []Button { return []Button{{Label: "Do it", Run: func() { told += 100 }}} }
	}})
	if read != 1 || tab.Path() != w.v.path || !strings.HasSuffix(tab.Pane(), "part.body") || tab.Model() != m {
		t.Errorf("read %d times, %q in %q", read, tab.Path(), tab.Pane())
	}
	w.shows("frame", "side", "Close frame", "Hide side", "Step 1, Base", "Step 2, Hole", "Step 3, Rib")
	w.save("model-tree-dark")
	w.press("side")
	if l := tab.Selected(); told != 1 || len(l) != 2 || l[0].Part != 1 || l[1].Part != 2 || l[0].Placed {
		t.Errorf("the group selects %+v, told %d times", l, told)
	}
	w.press("frame")
	w.shows("4 parts", "Size 170 x 20 x 20 mm")
	w.press("Hide side")
	if !slices.Equal(w.v.shows, []bool{true, false, false, true, true, true}) || len(tab.Selected()) != 2 {
		t.Errorf("shows %v, selected %v", w.v.shows, tab.Selected())
	}
	w.press("Show side")
	w.press("Close frame")
	if w.node("side") != nil || w.node("Hide a") != nil || w.node("Hide d") == nil {
		t.Error("a closed group shows its parts")
	}
	w.press("Open frame")

	// A step, and the model as it was after it.
	w.press("Step 2, Hole")
	if l := tab.Selected(); len(l) != 1 || l[0].Step != 1 || l[0].Part != -1 {
		t.Errorf("the step selects %+v", l)
	}
	was := *m
	was.Parts = m.Parts[:2]
	r, err := Prepare(&was)
	if err != nil {
		t.Fatal(err)
	}
	before := w.v.cam
	tab.Show(r)
	w.send(nil)
	if l := tab.Selected(); len(l) != 1 || l[0].Step != 1 || tab.Model() != &was || w.v.cam != before || w.node("Hide d") != nil {
		t.Errorf("after showing another model: %+v", l)
	}

	// Where a box beside the selection goes.
	tab.Select([]Pick{{Part: 0, Face: 1, Edge: -1, Step: -1, At: Point{10, 10, 20}, Placed: true}, {Part: 9, Face: -1, Edge: -1, Step: -1}})
	l := tab.Selected()
	thing, room, ok := tab.Anchor()
	x, y := tab.Place(Point{10, 10, 20})
	if len(l) != 1 || !ok || !thing.Contains(x, y) || thing.W >= room.W || !room.Contains(x, y) {
		t.Errorf("selected %+v; beside %v in %v, %v", l, thing, room, ok)
	}
	n := told
	w.press("Do it")
	if told != n+100 {
		t.Error("the button does nothing")
	}
	for range 40 {
		w.v.zoom(1.4, 0, 0)
	}
	w.send(nil)
	if _, _, ok := tab.Anchor(); ok {
		t.Error("it is out of sight and has a place")
	}
}

func TestGroupsDamaged(t *testing.T) {
	for _, m := range []*Model{{Groups: []Group{{Within: 1}}}, {Groups: []Group{{}, {Within: 3}}}, {Parts: []Part{{Within: 1}}}, {Parts: []Part{{Within: -1}}}} {
		if _, err := newScene(m); err == nil {
			t.Errorf("%+v is taken", m)
		}
	}
}
