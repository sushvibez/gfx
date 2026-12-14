package core

import (
	"testing"

	"github.com/chewxy/math32"
)

func circleCurve(r float32, n int) *Curve {
	pts := make([]Vec3, n)
	for i := range pts {
		s, c := math32.Sincos(float32(i) / float32(n) * 2 * math32.Pi)
		pts[i] = V3(r*c, 0, r*s)
	}
	return CurveThrough(pts, true)
}

var hills = []Vec3{{0, 0, 0}, {10, 2, 0}, {11, 2, 1}, {30, -4, 12}, {30, 6, 40}, {5, 0, 41}}

func TestCurvePassesThroughItsPoints(t *testing.T) {
	for _, closed := range []bool{false, true} {
		c := CurveThrough(hills, closed)
		for _, p := range hills {
			if _, away := c.Nearest(p); away > 0.01 {
				t.Errorf("closed %v: %v is %v from the curve", closed, p, away)
			}
		}
	}
	line := CurveThrough([]Vec3{{1, 2, 3}, {1, 2, 13}}, false)
	if l := line.Length(); math32.Abs(l-10) > 1e-3 {
		t.Errorf("a line of 10 is %v long", l)
	}
	if p := line.At(2.5); p.Sub(V3(1, 2, 5.5)).Length() > 1e-3 {
		t.Errorf("2.5 along the line is %v", p)
	}
}

// TestCurveIsMeasuredByDistance: equal steps along are equal steps in space,
// though the points are very unevenly apart.
func TestCurveIsMeasuredByDistance(t *testing.T) {
	c := CurveThrough(hills, false)
	const n = 4000
	step := c.Length() / n
	sum := float32(0)
	for i := range n {
		d := c.At(float32(i+1) * step).Sub(c.At(float32(i) * step)).Length()
		sum += d
		if d < step*0.99 || d > step*1.01 {
			t.Fatalf("step %d of %v covers %v", i, step, d)
		}
	}
	if math32.Abs(sum-c.Length()) > c.Length()*0.001 {
		t.Errorf("length %v, walked %v", c.Length(), sum)
	}
	if l, want := circleCurve(10, 16).Length(), float32(20*math32.Pi); math32.Abs(l-want) > want*0.002 {
		t.Errorf("a circle round 16 points is %v long, want %v", l, want)
	}
}

func TestCurveEnds(t *testing.T) {
	open := CurveThrough(hills, false)
	if open.At(-5) != open.At(0) || open.At(open.Length()+5) != open.At(open.Length()) {
		t.Error("an open curve goes past its ends")
	}
	ring := circleCurve(10, 8)
	if d := ring.At(-3).Sub(ring.At(ring.Length() - 3)).Length(); d > 1e-3 {
		t.Errorf("a closed curve does not go round: %v apart", d)
	}
	for _, pts := range [][]Vec3{nil, {{1, 2, 3}}, {{1, 2, 3}, {1, 2, 3}}} {
		c := CurveThrough(pts, true)
		if c.Length() != 0 || len(c.Stations(1, 0)) != 1 || c.Tangent(0) != (Vec3{}) {
			t.Errorf("the curve through %v is not a point", pts)
		}
		c.Frames([]float32{0}, Vec3{})
		c.Nearest(V3(1, 1, 1))
	}
	if along, _ := ring.Nearest(ring.At(0.01)); along > 0.02 && along < ring.Length()-0.02 {
		t.Errorf("nearest to the seam of a closed curve: %v", along)
	}
}

func TestCurveBezier(t *testing.T) {
	c := CurveBezier([]Vec3{{0, 0, 0}, {0, 0, 0}, {10, 0, 0}, {10, 0, 0}})
	if math32.Abs(c.Length()-10) > 0.01 || c.Closed() {
		t.Errorf("length %v", c.Length())
	}
	// Its handles lie on its ends: the slope there is nothing.
	for _, d := range []float32{0, 10} {
		if tan := c.Tangent(d); tan.Sub(V3(1, 0, 0)).Length() > 1e-3 {
			t.Errorf("tangent at %v: %v", d, tan)
		}
	}
}

func TestCurveStations(t *testing.T) {
	straight := CurveThrough([]Vec3{{}, {100, 0, 0}}, false)
	if s := straight.Stations(0, 0); len(s) != 2 {
		t.Errorf("a straight run takes %d stations, want its ends", len(s))
	}
	if s := straight.Stations(10, 0); len(s) != 11 {
		t.Errorf("100 at 10 apart takes %d stations, want 11", len(s))
	}
	for _, c := range []*Curve{CurveThrough(hills, false), CurveThrough(hills, true), circleCurve(5, 4)} {
		s := c.Stations(3, 0.1)
		if s[0] != 0 || s[len(s)-1] != c.Length() {
			t.Fatalf("stations run %v to %v of %v", s[0], s[len(s)-1], c.Length())
		}
		for i := 1; i < len(s); i++ {
			if s[i] <= s[i-1] || s[i]-s[i-1] > 3.001 {
				t.Fatalf("stations %v then %v", s[i-1], s[i])
			}
			if a := angle(c.Tangent(s[i-1]), c.Tangent(s[i])); a > 0.105 {
				t.Errorf("turns %v between stations", a)
			}
		}
	}
}

func TestCurveFrames(t *testing.T) {
	square := func(name string, fs []CurveFrame) {
		t.Helper()
		for i, f := range fs {
			if math32.Abs(f.Right.Length()-1) > 1e-3 || math32.Abs(f.Up.Length()-1) > 1e-3 ||
				math32.Abs(f.Right.Dot(f.Forward)) > 1e-3 || f.Right.Cross(f.Forward).Sub(f.Up).Length() > 1e-3 {
				t.Fatalf("%s: frame %d is not square: %+v", name, i, f)
			}
		}
	}
	up := V3(0, 1, 0)
	road := CurveThrough(hills, false)
	fs := road.Frames(road.Stations(1, 0), up)
	square("road", fs)
	for i, f := range fs {
		if math32.Abs(f.Right.Y) > 1e-3 || f.Up.Y <= 0 {
			t.Fatalf("frame %d of a road leans: %+v", i, f)
		}
	}
	// Straight up and over a loop: no frame may flip.
	loop := CurveThrough([]Vec3{{0, 0, 0}, {0, 10, 0}, {0, 20, 0}, {5, 25, 0}, {10, 20, 3}}, false)
	for name, u := range map[string]Vec3{"upright": up, "free": {}} {
		fs := loop.Frames(loop.Stations(0.2, 0.05), u)
		square(name, fs)
		for i := 1; i < len(fs); i++ {
			if name == "free" && fs[i].Right.Dot(fs[i-1].Right) < 0.99 {
				t.Errorf("free frame %d jumps", i)
			}
		}
	}
	// A knotted ring: the last frame meets the first, and no frame is turned
	// much from the one before.
	var pts []Vec3
	for i := range 40 {
		a := float32(i) / 40 * 2 * math32.Pi
		r := 10 + 3*math32.Cos(3*a)
		pts = append(pts, V3(r*math32.Cos(2*a), 3*math32.Sin(3*a), r*math32.Sin(2*a)))
	}
	knot := CurveThrough(pts, true)
	fs = knot.Frames(knot.Stations(0.3, 0), Vec3{})
	square("knot", fs)
	if a := angle(fs[0].Right, fs[len(fs)-1].Right); a > 0.02 {
		t.Errorf("a closed curve's frames meet %v radians out", a)
	}
	for i := 1; i < len(fs); i++ {
		if fs[i].Right.Dot(fs[i-1].Right) < 0.97 {
			t.Errorf("knot frame %d jumps", i)
		}
	}
}
