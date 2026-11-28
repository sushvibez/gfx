package p2

import (
	"slices"
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

const (
	layerWall Layer = 1 << iota
	layerPickup
)

// world: a circle of radius 1 at the origin, a 2x2 box at (5,0), and a
// pickup circle at (0,5) on another layer.
func world() (*World, BodyID, BodyID, BodyID) {
	w := NewWorld()
	c := w.Add(Circle(1), core.V2(0, 0), layerWall)
	b := w.Add(Box(1, 1), core.V2(5, 0), layerWall)
	p := w.Add(Circle(0.5), core.V2(0, 5), layerPickup)
	return w, c, b, p
}

func collect(f func(visit func(BodyID))) []BodyID {
	var out []BodyID
	f(func(id BodyID) { out = append(out, id) })
	return out
}

func TestOverlaps(t *testing.T) {
	w, c, b, p := world()
	type tc struct {
		name string
		q    func(visit func(BodyID))
		want []BodyID
	}
	cases := []tc{
		{"point inside circle", func(v func(BodyID)) { w.OverlapPoint(core.V2(0.5, 0.5), LayerAll, v) }, []BodyID{c}},
		{"point on circle edge", func(v func(BodyID)) { w.OverlapPoint(core.V2(1, 0), LayerAll, v) }, []BodyID{c}},
		{"point on box corner", func(v func(BodyID)) { w.OverlapPoint(core.V2(4, 1), LayerAll, v) }, []BodyID{b}},
		{"point just outside box", func(v func(BodyID)) { w.OverlapPoint(core.V2(3.999, 0), LayerAll, v) }, nil},
		{"circle-circle overlap", func(v func(BodyID)) { w.OverlapCircle(core.V2(1.5, 0), 1, LayerAll, v) }, []BodyID{c}},
		{"circle-circle touching", func(v func(BodyID)) { w.OverlapCircle(core.V2(2, 0), 1, LayerAll, v) }, []BodyID{c}},
		{"circle-circle apart", func(v func(BodyID)) { w.OverlapCircle(core.V2(2.01, 0), 1, LayerAll, v) }, nil},
		{"circle touching box face", func(v func(BodyID)) { w.OverlapCircle(core.V2(3, 0), 1, LayerAll, v) }, []BodyID{b}},
		{"circle near box corner, apart", func(v func(BodyID)) { w.OverlapCircle(core.V2(3.2, 1.8), 1, LayerAll, v) }, nil},
		{"circle near box corner, overlapping", func(v func(BodyID)) { w.OverlapCircle(core.V2(3.4, 1.4), 1, LayerAll, v) }, []BodyID{b}},
		{"circle spanning both, body order", func(v func(BodyID)) { w.OverlapCircle(core.V2(2.5, 0), 1.5, LayerAll, v) }, []BodyID{c, b}},
		{"box touching box", func(v func(BodyID)) { w.OverlapBox(core.V2(7, 0), core.V2(1, 1), LayerAll, v) }, []BodyID{b}},
		{"box touching circle", func(v func(BodyID)) { w.OverlapBox(core.V2(0, -2), core.V2(1, 1), LayerAll, v) }, []BodyID{c}},
		{"box missing circle diagonally", func(v func(BodyID)) { w.OverlapBox(core.V2(1.8, 1.8), core.V2(0.5, 0.5), LayerAll, v) }, nil},
		{"query inside a shape", func(v func(BodyID)) { w.OverlapCircle(core.V2(5, 0), 0.1, LayerAll, v) }, []BodyID{b}},
		{"mask excludes walls", func(v func(BodyID)) { w.OverlapCircle(core.V2(0, 2.5), 3, layerPickup, v) }, []BodyID{p}},
		{"mask excludes pickups", func(v func(BodyID)) { w.OverlapCircle(core.V2(0, 2.5), 3, layerWall, v) }, []BodyID{c}},
		{"empty mask", func(v func(BodyID)) { w.OverlapCircle(core.V2(0, 0), 100, 0, v) }, nil},
	}
	for _, k := range cases {
		if got := collect(k.q); !slices.Equal(got, k.want) {
			t.Errorf("%s: got %v, want %v", k.name, got, k.want)
		}
	}
}

func near(a, b float32) bool { return math32.Abs(a-b) < 1e-5 }

func TestRayCast(t *testing.T) {
	w, c, b, p := world()
	type tc struct {
		name   string
		o, d   core.Vec2
		max    float32
		mask   Layer
		hit    bool
		body   BodyID
		tt     float32
		normal core.Vec2
		inside bool
	}
	cases := []tc{
		{"circle from the left", core.V2(-5, 0), core.V2(1, 0), 100, LayerAll, true, c, 4, core.V2(-1, 0), false},
		{"box from the right", core.V2(10, 0), core.V2(-1, 0), 100, LayerAll, true, b, 4, core.V2(1, 0), false},
		{"box from below", core.V2(5, -3), core.V2(0, 1), 100, LayerAll, true, b, 2, core.V2(0, -1), false},
		{"nearest of two", core.V2(-5, 0), core.V2(1, 0), 100, LayerAll, true, c, 4, core.V2(-1, 0), false},
		{"from between them, rightward", core.V2(2, 0), core.V2(1, 0), 100, LayerAll, true, b, 2, core.V2(-1, 0), false},
		{"grazing the circle", core.V2(-5, 1), core.V2(1, 0), 100, LayerAll, true, c, 5, core.V2(0, 1), false},
		{"starting on the circle's edge", core.V2(0, 1), core.V2(1, 0), 100, layerWall, true, c, 0, core.Vec2{}, true},
		{"skimming the box top edge", core.V2(2, 1), core.V2(1, 0), 100, LayerAll, true, b, 2, core.V2(-1, 0), false},
		{"just above the box", core.V2(2, 1.001), core.V2(1, 0), 100, LayerAll, false, NilBody, 0, core.Vec2{}, false},
		{"too short", core.V2(-5, 0), core.V2(1, 0), 3.99, LayerAll, false, NilBody, 0, core.Vec2{}, false},
		{"exactly long enough", core.V2(-5, 0), core.V2(1, 0), 4, LayerAll, true, c, 4, core.V2(-1, 0), false},
		{"pointing away", core.V2(-5, 0), core.V2(-1, 0), 100, LayerAll, false, NilBody, 0, core.Vec2{}, false},
		{"starting inside the circle", core.V2(0.3, 0), core.V2(1, 0), 100, LayerAll, true, c, 0, core.Vec2{}, true},
		{"starting on the box edge", core.V2(4, 0), core.V2(-1, 0), 100, LayerAll, true, b, 0, core.Vec2{}, true},
		{"starting inside, zero direction", core.V2(5, 0), core.Vec2{}, 0, LayerAll, true, b, 0, core.Vec2{}, true},
		{"outside, zero direction", core.V2(9, 9), core.Vec2{}, 10, LayerAll, false, NilBody, 0, core.Vec2{}, false},
		{"mask skips the wall to the pickup", core.V2(0, -5), core.V2(0, 1), 100, layerPickup, true, p, 9.5, core.V2(0, -1), false},
		{"mask skips everything", core.V2(-5, 0), core.V2(1, 0), 100, layerPickup, false, NilBody, 0, core.Vec2{}, false},
	}
	for _, k := range cases {
		h, ok := w.RayCast(k.o, k.d, k.max, k.mask)
		if ok != k.hit {
			t.Errorf("%s: hit=%v, want %v (%+v)", k.name, ok, k.hit, h)
			continue
		}
		if !ok {
			continue
		}
		if h.Body != k.body || !near(h.T, k.tt) || !near(h.Normal.X, k.normal.X) || !near(h.Normal.Y, k.normal.Y) || h.Inside != k.inside {
			t.Errorf("%s: %+v, want body %v t %v normal %v inside %v", k.name, h, k.body, k.tt, k.normal, k.inside)
		}
		if want := k.o.Add(k.d.Scale(h.T)); !near(h.Point.X, want.X) || !near(h.Point.Y, want.Y) {
			t.Errorf("%s: point %v, want %v", k.name, h.Point, want)
		}
	}
	// Equal distances: the body added first wins.
	w2 := NewWorld()
	first := w2.Add(Box(1, 1), core.V2(5, 1), LayerAll)
	w2.Add(Box(1, 1), core.V2(5, -1), LayerAll)
	if h, ok := w2.RayCast(core.V2(0, 0), core.V2(1, 0), 100, LayerAll); !ok || h.Body != first {
		t.Fatalf("tie: %+v", h)
	}
}

func TestStaleHandles(t *testing.T) {
	w, c, b, _ := world()
	w.Remove(c)
	if w.Valid(c) {
		t.Fatal("a removed body is valid")
	}
	if _, ok := w.Pos(c); ok || w.SetPos(c, core.V2(1, 1)) || w.SetLayer(c, 0) {
		t.Fatal("a stale handle still reads or moves its body")
	}
	// Its slot is reused by the next body; the old handle stays dead.
	d := w.Add(Circle(1), core.V2(0, 0), layerWall)
	if w.Valid(c) || !w.Valid(d) || c == d {
		t.Fatalf("slot reuse: old valid=%v new valid=%v same=%v", w.Valid(c), w.Valid(d), c == d)
	}
	w.Remove(c) // a stale remove must not remove d
	if !w.Valid(d) {
		t.Fatal("removing a stale handle removed the body now in its slot")
	}
	if got := collect(func(v func(BodyID)) { w.OverlapPoint(core.V2(0, 0), LayerAll, v) }); !slices.Equal(got, []BodyID{d}) {
		t.Fatalf("overlap after reuse: %v", got)
	}
	if h, ok := w.RayCast(core.V2(-5, 0), core.V2(1, 0), 100, LayerAll); !ok || h.Body != d {
		t.Fatalf("ray after reuse: %+v", h)
	}
	// Moving and re-layering live bodies takes effect at once.
	if !w.SetPos(b, core.V2(0, -10)) || !w.SetLayer(d, layerPickup) {
		t.Fatal("live handles rejected")
	}
	if _, ok := w.RayCast(core.V2(-5, 0), core.V2(1, 0), 100, layerWall); ok {
		t.Fatal("a re-layered or moved body still blocks the ray")
	}
	if w.Valid(NilBody) || w.Valid(BodyID{}) {
		t.Fatal("NilBody or the zero handle is valid")
	}
}
