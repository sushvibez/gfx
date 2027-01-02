package drawing

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/sushvibez/gfx/ui"
)

func loop(pts ...Point) (out []Curve) {
	for i, p := range pts {
		out = append(out, Line(p, pts[(i+1)%len(pts)]))
	}
	return out
}

func rect(x0, y0, x1, y1 float64) []Curve {
	return loop(Point{x0, y0}, Point{x1, y0}, Point{x1, y1}, Point{x0, y1})
}

func bounds() *filler { return &filler{prims: maxFillPrims, work: maxFillWork, cuts: maxCuts} }

func (t trapezoid) area() float64 { return (t.r0 - t.l0 + t.r1 - t.l1) / 2 * (t.y1 - t.y0) }

// areaOf is the size of the filled part, and how many pieces it has.
func areaOf(t *testing.T, loops ...[]Curve) (sum float64, n int) {
	t.Helper()
	var rings [][]Point
	for _, l := range loops {
		rings = append(rings, ring(l, 1e-5))
	}
	if !bounds().trapezoids(rings, func(x trapezoid) {
		if x.y1 <= x.y0 || x.r0 < x.l0-1e-9 || x.r1 < x.l1-1e-9 {
			t.Errorf("a piece inside out: %+v", x)
		}
		sum += x.area()
		n++
	}) {
		t.Fatal("too much work")
	}
	return sum, n
}

// TestAreas: holes, what is in them, loops of arcs, loops whose pieces run in
// any direction, with a gap, and one that crosses itself.
func TestAreas(t *testing.T) {
	arc := func(x, y, r float64) []Curve { return []Curve{Arc(Point{x, y}, r, 0, 2*math.Pi)} }
	for _, x := range []struct {
		name  string
		want  float64
		loops [][]Curve
	}{
		{"a rectangle", 50, [][]Curve{rect(0, 0, 10, 5)}},
		{"a triangle", 25, [][]Curve{loop(Point{0, 0}, Point{10, 1}, Point{4, 5.4})}},
		{"a hole", 100 - 16, [][]Curve{rect(0, 0, 10, 10), rect(3, 3, 7, 7)}},
		{"an island in a hole", 100 - 16 + 1, [][]Curve{rect(0, 0, 10, 10), rect(3, 3, 7, 7), rect(4, 4, 5, 5)}},
		{"a round hole", 100 - 4*math.Pi, [][]Curve{rect(0, 0, 10, 10), arc(5, 5, 2)}},
		{"pieces turned round", 50, [][]Curve{{Line(Point{10, 0}, Point{0, 0}), Line(Point{10, 0}, Point{10, 5}), Line(Point{0, 5}, Point{10, 5}), Line(Point{0, 5}, Point{0, 0})}}},
		{"a gap", 50, [][]Curve{{Line(Point{0, 0}, Point{10, 0}), Line(Point{10, 0}, Point{10, 5}), Line(Point{9.9, 5}, Point{0, 5})}}},
		{"half a disc", 2 * math.Pi, [][]Curve{{Arc(Point{0, 0}, 2, 0, math.Pi), Line(Point{-2, 0}, Point{2, 0})}}},
		{"a bow tie", 2, [][]Curve{loop(Point{0, 0}, Point{2, 2}, Point{2, 0}, Point{0, 2})}},
		{"twice the same", 0, [][]Curve{rect(0, 0, 10, 5), rect(0, 0, 10, 5)}},
		{"nothing", 0, [][]Curve{{Line(Point{}, Point{1, 1})}, {Dot(Point{})}}},
	} {
		if got, _ := areaOf(t, x.loops...); math.Abs(got-x.want) > 1e-3 {
			t.Errorf("%s: %v, not %v", x.name, got, x.want)
		}
	}
	// A plate with many holes does not come to many pieces for each.
	loops := [][]Curve{rect(0, 0, 200, 200)}
	for i := range 20 {
		for j := range 20 {
			loops = append(loops, arc(5+10*float64(i), 5+9.7*float64(j), 3))
		}
	}
	got, n := areaOf(t, loops...)
	corners := 0
	for _, l := range loops {
		corners += len(ring(l, 1e-5))
	}
	if want := 40000 - 400*9*math.Pi; math.Abs(got-want) > 1 || n > 2*corners {
		t.Errorf("a plate of holes: %v, not %v; %d pieces of %d corners", got, want, n, corners)
	}
}

// TestRandomAreas compares with points that are in or out by counting.
func TestRandomAreas(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 200 {
		var rings [][]Point
		for range 1 + r.IntN(3) {
			var ps []Point
			for range 3 + r.IntN(6) {
				ps = append(ps, Point{float64(r.IntN(12)), float64(r.IntN(12))})
			}
			rings = append(rings, ps)
		}
		var parts []trapezoid
		if !bounds().trapezoids(rings, func(x trapezoid) { parts = append(parts, x) }) {
			t.Fatal("too much work")
		}
		for range 200 {
			p := Point{r.Float64() * 12, r.Float64() * 12}
			in := false
			for _, ring := range rings {
				for i, a := range ring {
					b := ring[(i+1)%len(ring)]
					if (a.Y > p.Y) != (b.Y > p.Y) && p.X < a.X+(b.X-a.X)*(p.Y-a.Y)/(b.Y-a.Y) {
						in = !in
					}
				}
			}
			n := 0
			for _, x := range parts {
				if s := (p.Y - x.y0) / (x.y1 - x.y0); s >= 0 && s < 1 && p.X >= x.l0+(x.l1-x.l0)*s && p.X < x.r0+(x.r1-x.r0)*s {
					n++
				}
			}
			if in && n != 1 || !in && n != 0 {
				t.Fatalf("%v is in: %v, in %d pieces; %v", p, in, n, rings)
			}
		}
	}
}

// TestRows: the lines of a hatch end at its edges, and their dashes line up.
func TestRows(t *testing.T) {
	rings := [][]Point{ring(rect(0, 0, 10, 10), 0), ring(rect(4, 4, 6, 6), 0)}
	for _, x := range []struct {
		rows Rows
		want float64 // the length of all pieces
		n    int
	}{
		{Rows{At: Point{0, 0.5}, Dir: Point{1, 0}, Step: Point{0, 1}}, 10*10 - 2*2, 12},
		{Rows{At: Point{100, 100.5}, Dir: Point{-3, 0}, Step: Point{0.3, 1}}, 10*10 - 2*2, 12},
		{Rows{At: Point{0.5, 0}, Dir: Point{0, 2}, Step: Point{-1, 0}}, 10*10 - 2*2, 12},
	} {
		sum, n := 0.0, 0
		if !bounds().pieces(rings, x.rows, func(a, b Point, along float64) {
			sum += a.dist(b)
			n++
			u := x.rows.Dir.mul(1 / x.rows.Dir.len())
			row := math.Round(a.sub(x.rows.At).dot(Point{-u.Y, u.X}) / x.rows.Step.dot(Point{-u.Y, u.X}))
			if want := x.rows.At.add(x.rows.Step.mul(row)).add(u.mul(along)); want.dist(a) > 1e-9 {
				t.Errorf("%+v: a piece at %v, its dashes say %v", x.rows, a, want)
			}
		}) || math.Abs(sum-x.want) > 1e-9 || n != x.n {
			t.Errorf("%+v: %v in %d pieces", x.rows, sum, n)
		}
	}
	// At 45 degrees, the length is the area over the distance.
	sum := 0.0
	bounds().pieces(rings, Rows{Dir: Point{1, 1}, Step: Point{-0.01, 0.01}}, func(a, b Point, _ float64) { sum += a.dist(b) })
	if want := 96 / math.Hypot(0.01, 0.01); math.Abs(sum-want) > 0.01*want {
		t.Errorf("at 45 degrees: %v, not %v", sum, want)
	}
	// Rows through corners and along edges.
	n := 0
	if !bounds().pieces(rings, Rows{Dir: Point{1, 0}, Step: Point{0, 1}}, func(a, b Point, _ float64) { n++ }) || n != 12 {
		t.Errorf("along the edges: %d pieces", n)
	}
	for _, bad := range []Rows{{}, {Dir: Point{1, 0}}, {Dir: Point{1, 0}, Step: Point{1, 0}}, {Dir: Point{1, 0}, Step: Point{0, 1e-9}},
		{Dir: Point{math.NaN(), 0}, Step: Point{0, 1}}, {Dir: Point{1, 0}, Step: Point{0, math.Inf(1)}}, {At: Point{0, 1e300}, Dir: Point{1, 0}, Step: Point{0, 1}}} {
		if bounds().pieces(rings, bad, func(a, b Point, _ float64) {}) {
			t.Errorf("%+v was taken", bad)
		}
	}
}

// TestFitTexts: a text beside the lines is brought into view as a whole.
func TestFitTexts(t *testing.T) {
	for _, x := range []struct {
		t    Text
		want Box
	}{
		{Text{S: "0123456789", Height: 2}, Box{0, 0, 17, 2}},
		{Text{S: "0123456789\n1", Height: 3, H: 2, V: 3, Width: 2}, Box{-51, -8, 0, 0}},
		{Text{S: "0123456789", Height: 2, Angle: math.Pi / 2, H: 1, V: 2}, Box{-1, -8.5, 1, 8.5}},
		{Text{S: "01", Height: 2, V: 1, Fit: 5}, Box{0, 0, 5, 2}},
	} {
		if b := x.t.box(); max(math.Abs(b.X0-x.want.X0), math.Abs(b.Y0-x.want.Y0), math.Abs(b.X1-x.want.X1), math.Abs(b.Y1-x.want.Y1)) > 1e-9 {
			t.Errorf("%+v: %v, not %v", x.t, b, x.want)
		}
	}
}

// fills is a drawing of every kind of fill.
func fills() *Drawing {
	blue := ui.RGBA{R: 0.2, G: 0.5, B: 1, A: 1}
	return &Drawing{Layers: []Layer{{Name: "0"}, {Name: "HATCH", Color: blue}}, Dashes: [][]float64{nil, {3, -1.5}},
		Fills: []Fill{
			{Layer: 1, Color: blue, Loops: [][]Curve{rect(0, 0, 40, 30), {Arc(Point{20, 15}, 8, 0, 2*math.Pi)}}, Faint: true},
			{Layer: 1, Color: blue, Loops: [][]Curve{rect(50, 0, 90, 30), rect(60, 10, 80, 20)}, Rows: []Rows{{Dir: Point{1, 1}, Step: Point{-2, 2}}}},
			{Layer: 1, Color: blue, Loops: [][]Curve{rect(100, 0, 140, 30)}, Rows: []Rows{{Dir: Point{1, 0}, Step: Point{1, 3}, Dash: 1}}},
			{Layer: 1, Color: blue, Loops: [][]Curve{rect(150, 0, 190, 30)}, Rows: []Rows{{Dir: Point{1, 0}, Step: Point{0, 1e-6}}}},
		},
		Shapes: []Shape{{Curves: rect(0, 0, 40, 30)}, {Curves: []Curve{Line(Point{0, 40}, Point{190, 40})}},
			{Filled: true, Curves: loop(Point{190, 40}, Point{180, 42}, Point{180, 38})}}}
}

func TestFills(t *testing.T) {
	s, err := newScene(fills())
	if err != nil || s.dense != 1 || s.undone != 0 || len(s.fills) != 5 || s.layers[1].count != 4 || s.box != (Box{0, 0, 190, 42}) {
		t.Fatalf("%v: %d dense, %d left out, %d fills, box %v", err, s.dense, s.undone, len(s.fills), s.box)
	}
	// Nothing of them is found or measured.
	if _, ok := s.hit(Point{70, 5}, 3, []bool{true, true}); ok {
		t.Error("a hatch was picked")
	}
	// Many large ones end at the limit, and the lines of the drawing stay.
	d := &Drawing{Layers: []Layer{{}}, Shapes: []Shape{{Curves: rect(0, 0, 1, 1)}}}
	for range 40 {
		d.Fills = append(d.Fills, Fill{Loops: [][]Curve{rect(0, 0, 100, 100)}, Rows: []Rows{{Dir: Point{1, 0}, Step: Point{0, 0.002}}}})
	}
	if s, err = newScene(d); err != nil || s.dense != 20 || len(s.prims) > maxFillPrims+4 {
		t.Errorf("%v: %d dense, %d forms", err, s.dense, len(s.prims))
	}
	for _, bad := range []Fill{{Layer: 1}, {Loops: [][]Curve{{Line(Point{math.NaN(), 0}, Point{})}}}, {Loops: [][]Curve{{Chain(nil)}}}} {
		if _, err := newScene(&Drawing{Layers: []Layer{{}}, Fills: []Fill{bad}}); err == nil {
			t.Errorf("%+v was taken", bad)
		}
	}
	// Nothing to fill.
	if _, err := newScene(&Drawing{Layers: []Layer{{}}, Fills: []Fill{{}, {Rows: []Rows{{}}}}}); err != nil {
		t.Error(err)
	}
}
