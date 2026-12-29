package drawing

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/sushvibez/gfx/ui"
)

// places are n places on a curve.
func places(c *Curve, n int) (out []Point) {
	for i := range n + 1 {
		t := float64(i) / float64(n)
		switch c.kind {
		case arcKind:
			out = append(out, c.at(c.n[3]+c.n[4]*t))
		case chainKind:
			out = append(out, c.pts[i%len(c.pts)])
		default:
			out = append(out, c.a().add(c.b().sub(c.a()).mul(t)))
		}
	}
	return out
}

func anyCurve(r *rand.Rand) Curve {
	p := func() Point { return Point{10 * r.Float64(), 10 * r.Float64()} }
	switch r.IntN(4) {
	case 0:
		return Arc(p(), 0.1+4*r.Float64(), 7*r.Float64(), 7*r.Float64()-3.5)
	case 1:
		return Arc(p(), 0.1+4*r.Float64(), 0, 2*math.Pi)
	case 2:
		return Chain([]Point{p(), p(), p(), p()})
	}
	return Line(p(), p())
}

// TestMeasures: boxes, nearest places and distances against places tried one
// after the other.
func TestMeasures(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for i := range 3000 {
		a, b := anyCurve(r), anyCurve(r)
		if a.kind == chainKind {
			a = Line(a.pts[0], a.pts[1]) // its places can't be tried evenly
		}
		box := a.box()
		on := places(&a, 400)
		tried := NoBox
		for _, p := range on {
			tried = tried.With(p)
			if box.away(p) > 1e-12 {
				t.Fatalf("%d: %v is outside of %v", i, p, box)
			}
		}
		if math.Abs(box.W()-tried.W())+math.Abs(box.H()-tried.H()) > 0.01 {
			t.Fatalf("%d: the box of %+v is %v, not %v", i, a, box, tried)
		}
		p := Point{12*r.Float64() - 1, 12*r.Float64() - 1}
		best := math.Inf(1)
		for _, q := range on {
			best = min(best, p.dist(q))
		}
		if d := a.nearest(p).dist(p); d > best+1e-12 || d < best-0.05 {
			t.Fatalf("%d: %+v is %v from %v, and not %v", i, a, best, p, d)
		}
		x, y := between(&a, &b)
		if a.nearest(x).dist(x) > 1e-9 || b.nearest(y).dist(y) > 1e-9 {
			t.Fatalf("%d: between %+v and %+v: %v and %v are not on them", i, a, b, x, y)
		}
		best = math.Inf(1)
		for _, q := range on {
			best = min(best, b.nearest(q).dist(q))
		}
		if d := x.dist(y); d > best+1e-9 || d < best-0.05 {
			t.Fatalf("%d: %+v and %+v are %v apart, and not %v", i, a, b, best, d)
		}
	}
}

func sample() *Drawing {
	red := ui.RGBA{R: 1, A: 1}
	return &Drawing{Unit: "mm",
		Layers: []Layer{{Name: "OUTLINE"}, {Name: "CUT", Color: red}, {Name: "BEND", Color: ui.RGBA{G: 1, A: 1}}, {Name: "OLD", Hidden: true}},
		Shapes: []Shape{
			{Curves: []Curve{Line(Point{0, 0}, Point{100, 0}), Line(Point{100, 0}, Point{100, 60}), Line(Point{100, 60}, Point{0, 60}), Line(Point{0, 60}, Point{0, 0})}},
			{Layer: 1, Color: red, Curves: []Curve{Arc(Point{20, 30}, 5, 0, 2*math.Pi)}},
			{Layer: 1, Color: red, Curves: []Curve{Arc(Point{80, 30}, 5, 0, 2*math.Pi)}},
			{Layer: 2, Color: ui.RGBA{G: 1, A: 1}, Dash: 1, Curves: []Curve{Line(Point{50, 0}, Point{50, 60})}},
			{Layer: 3, Curves: []Curve{Line(Point{0, 0}, Point{200, 0})}},
		},
		Dashes:  [][]float64{nil, {6, -3}},
		Texts:   []Text{{Layer: 2, S: "B1 UP 90°", At: Point{50, 32}, Height: 2.5}},
		Missing: []string{"2 hatches"}}
}

// TestScene: what is found near a place, and only on layers that show.
func TestScene(t *testing.T) {
	s, err := newScene(sample())
	if err != nil {
		t.Fatal(err)
	}
	if s.box != (Box{0, 0, 200, 60}) || s.shownBox([]bool{true, true, true, false}) != (Box{0, 0, 100, 60}) {
		t.Errorf("the box is %v", s.box)
	}
	all := []bool{true, true, true, true}
	if r, ok := s.hit(Point{24.5, 30}, 1, all); !ok || r != (ref{1, 0}) {
		t.Errorf("the circle: %v %v", r, ok)
	}
	if _, ok := s.hit(Point{24.5, 30}, 1, []bool{true, false, true, true}); ok {
		t.Error("a circle that is hidden was found")
	}
	for _, x := range []struct {
		at, want Point
		what     string
	}{{Point{0.4, 0.3}, Point{0, 0}, "End"}, {Point{50.2, 30.4}, Point{50, 30}, "Middle"}, {Point{20.5, 30.1}, Point{20, 30}, "Centre"},
		{Point{70, 60.5}, Point{70, 60}, "On the line"}, {Point{70, 50}, Point{70, 50}, ""}, {Point{25.2, 30.1}, Point{25, 30}, "Edge"}} {
		if p, what := s.snap(x.at, 1, all); p.dist(x.want) > 1e-12 || what != x.what {
			t.Errorf("%v snaps to %v, %q", x.at, p, what)
		}
	}
}

// TestBroken: numbers from a broken file are refused, not drawn.
func TestBroken(t *testing.T) {
	nan := math.NaN()
	for _, d := range []*Drawing{
		{Layers: []Layer{{}}, Shapes: []Shape{{Layer: 1, Curves: []Curve{Dot(Point{})}}}},
		{Layers: []Layer{{}}, Shapes: []Shape{{Curves: []Curve{Line(Point{nan, 0}, Point{})}}}},
		{Layers: []Layer{{}}, Shapes: []Shape{{Curves: []Curve{Arc(Point{}, math.Inf(1), 0, 1)}}}},
		{Layers: []Layer{{}}, Shapes: []Shape{{Curves: []Curve{Chain(nil)}}}},
		{Layers: []Layer{{}}, Texts: []Text{{Height: nan}}},
	} {
		if _, err := newScene(d); err == nil {
			t.Errorf("%+v was taken", d)
		}
	}
	// An arc about a centre far away stays where it is.
	d := &Drawing{Layers: []Layer{{}}, Shapes: []Shape{{Curves: []Curve{Arc(Point{0, -1e7}, 1e7, math.Pi/2-5e-6, 1e-5)}}}}
	s, err := newScene(d)
	if err != nil || len(s.prims) < 2 {
		t.Fatalf("%v, %d forms", err, len(s.prims))
	}
	for _, p := range s.prims {
		if math.Abs(float64(p.ay)) > 1e-3 {
			t.Fatalf("a piece is at %v", p.ay)
		}
	}
	// More colours than there is room for.
	d = &Drawing{Layers: []Layer{{}}}
	for i := range 5000 {
		d.Shapes = append(d.Shapes, Shape{Color: ui.RGBA{R: float32(i%64) / 63, G: float32(i/64) / 80, A: 1}, Curves: []Curve{Dot(Point{float64(i), 0})}})
	}
	if s, err := newScene(d); err != nil || len(s.styles) > maxStyles {
		t.Errorf("%d colours, %v", len(s.styles), err)
	}
}

func TestReadable(t *testing.T) {
	white, black := ui.RGBA{R: 1, G: 1, B: 1, A: 1}, ui.RGBA{A: 1}
	yellow := ui.RGBA{R: 1, G: 1, A: 1}
	if readable(yellow, black, white) != yellow {
		t.Error("yellow on black was changed")
	}
	if c := readable(yellow, white, black); c.R > 0.85 || c.B != 0 {
		t.Errorf("yellow on white is %v", c)
	}
}
