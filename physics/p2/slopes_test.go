package p2

import (
	"math"
	"math/rand"
	"testing"

	"github.com/sushvibez/gfx/core"
)

// slopeLevel: ground (top y = 0) from x -10 to 40; a 45° slope rising
// right over x 2..6 to a plateau at y = 4 that runs to x 14, where it
// drops back to the ground.
func slopeLevel() (w *World, ground, slope, plateau BodyID) {
	w = NewWorld()
	ground = w.Add(Box(25, 0.5), core.V2(15, -0.5), 1)
	slope = w.Add(Slope(2, 2, 1), core.V2(4, 2), 1)
	plateau = w.Add(Box(4, 2), core.V2(10, 2), 1)
	return
}

func slopeChar(w *World, x, y float32) *Character {
	return &Character{World: w, Pos: core.V2(x, y), Half: core.V2(0.25, 0.5), Speed: 4, Gravity: -20, JumpVel: 8,
		MaxSlope: 50 * math.Pi / 180, SnapDown: 0.25}
}

func within(a, b, tol float32) bool { return math.Abs(float64(a-b)) <= float64(tol) }

// TestSlopeQueries: points, circles, boxes and rays see the triangle, not
// its box, by the closed-shape rules, for both directions.
func TestSlopeQueries(t *testing.T) {
	w := NewWorld()
	r := w.Add(Slope(2, 2, 1), core.Vec2{}, 1)     // over x, y in [-2, 2], surface y = x
	l := w.Add(Slope(2, 2, -1), core.V2(10, 0), 1) // surface y = -(x-10)
	hits := func(q func(visit func(BodyID))) []BodyID {
		var out []BodyID
		q(func(id BodyID) { out = append(out, id) })
		return out
	}
	pt := func(x, y float32) int {
		return len(hits(func(v func(BodyID)) { w.OverlapPoint(core.V2(x, y), LayerAll, v) }))
	}
	if pt(1, 0.5) != 1 || pt(0.5, 1) != 0 || pt(1, 1) != 1 || pt(9, 0.5) != 1 || pt(11, 0.5) != 0 {
		t.Error("OverlapPoint: below, above, on the surface, mirrored")
	}
	// A circle just clear of the surface (distance 0.51 > r 0.5) and one
	// touching it.
	n := Slope(2, 2, 1).SlopeNormal()
	if c := n.Scale(0.51); len(hits(func(v func(BodyID)) { w.OverlapCircle(c, 0.5, LayerAll, v) })) != 0 {
		t.Error("OverlapCircle: clear circle hit")
	}
	if c := n.Scale(0.5); len(hits(func(v func(BodyID)) { w.OverlapCircle(c, 0.5, LayerAll, v) })) != 1 {
		t.Error("OverlapCircle: touching circle missed")
	}
	// A box whose bottom-right corner sits on the surface, and one a hair
	// above it, both inside the slope's bounding box.
	if len(hits(func(v func(BodyID)) { w.OverlapBox(core.V2(0.5, 1.5), core.V2(0.5, 0.5), LayerAll, v) })) != 1 {
		t.Error("OverlapBox: touching box missed")
	}
	if len(hits(func(v func(BodyID)) { w.OverlapBox(core.V2(0.5, 1.51), core.V2(0.5, 0.5), LayerAll, v) })) != 0 {
		t.Error("OverlapBox: box over the empty half of the bounding box hit")
	}
	// A ray straight down onto the surface at x = 1 hits at y = 1 with the
	// hypotenuse's normal; one at x = -1.9 falls through the empty corner
	// region down to y = -1.9.
	h, ok := w.RayCast(core.V2(1, 5), core.V2(0, -1), 10, LayerAll)
	if !ok || h.Body != r || !within(h.Point.Y, 1, 1e-5) || !within(h.Normal.X, -0.70710677, 1e-5) || !within(h.Normal.Y, 0.70710677, 1e-5) {
		t.Errorf("ray onto the surface: %+v", h)
	}
	if h, ok := w.RayCast(core.V2(-1.9, 5), core.V2(0, -1), 10, LayerAll); !ok || !within(h.Point.Y, -1.9, 1e-5) {
		t.Errorf("ray at the foot: %+v", h)
	}
	// Mirrored: from the right, horizontally into the surface.
	if h, ok := w.RayCast(core.V2(20, 1), core.V2(-1, 0), 20, LayerAll); !ok || h.Body != l || !within(h.Point.X, 9, 1e-5) || h.Normal.X <= 0 {
		t.Errorf("ray into the mirrored slope: %+v", h)
	}
	// A ray starting inside reports Inside, no normal.
	if h, ok := w.RayCast(core.V2(1, -1), core.V2(1, 0), 5, LayerAll); !ok || !h.Inside || h.Normal != (core.Vec2{}) {
		t.Errorf("ray from inside: %+v", h)
	}
}

// TestSlopeAscend: walking right up a supported 45° slope keeps the
// character grounded the whole way at its full horizontal speed, and it
// reaches the plateau; standing still on the slope does not slide.
func TestSlopeAscend(t *testing.T) {
	w, _, slope, _ := slopeLevel()
	c := slopeChar(w, 0, 0.5+Skin)
	c.Step(Move{}, tick) // settle
	airborne, onSlope := 0, 0
	for i := 0; i < 120; i++ { // 2 s: 8 m
		c.Step(Move{X: 1}, tick)
		if !c.OnGround {
			airborne++
		}
		if c.Ground == slope {
			onSlope++
		}
	}
	if airborne != 0 || onSlope < 20 {
		t.Errorf("climb: %d ticks airborne, %d on the slope", airborne, onSlope)
	}
	// Each tick loses the Skin it stops short of the ground by, so 2 mm.
	if !within(c.Pos.X, 8, 0.15) || !within(c.Pos.Y, 4.5, 0.01) {
		t.Errorf("after 2 s at 4 m/s: %v, want about (8, 4.5) on the plateau", c.Pos)
	}

	// Standing on the slope.
	w, _, slope, _ = slopeLevel()
	c = slopeChar(w, 4, 5)
	for i := 0; i < 60; i++ {
		c.Step(Move{}, tick)
	}
	start := c.Pos
	for i := 0; i < 120; i++ {
		c.Step(Move{}, tick)
	}
	if c.Ground != slope || !c.OnGround || c.Pos.Sub(start).Length() > 1e-4 {
		t.Errorf("standing on the slope: grounded %v on %v, drifted %v → %v", c.OnGround, c.Ground, start, c.Pos)
	}
	// A jump leaves the slope: snapping does not pull it back.
	c.Step(Move{Jump: true}, tick)
	for i := 0; i < 5; i++ {
		c.Step(Move{}, tick)
	}
	if c.OnGround || c.Pos.Y < start.Y+0.4 {
		t.Errorf("jump from the slope: grounded %v at %v (from %v)", c.OnGround, c.Pos, start)
	}
}

// TestSlopeDescendSnaps: walking down the slope from the plateau stays
// grounded at every tick (SnapDown), and without SnapDown it does not.
func TestSlopeDescendSnaps(t *testing.T) {
	for _, snap := range []float32{0.25, 0} {
		w, _, _, _ := slopeLevel()
		c := slopeChar(w, 8, 4.5+Skin)
		c.SnapDown = snap
		c.Step(Move{}, tick)
		airborne := 0
		for i := 0; i < 105; i++ { // 7 m left: down the slope onto the ground
			c.Step(Move{X: -1}, tick)
			if !c.OnGround {
				airborne++
			}
		}
		if !within(c.Pos.Y, 0.5, 0.01) || !within(c.Pos.X, 1, 0.15) {
			t.Errorf("snap %v: ended at %v, want about (1, 0.5)", snap, c.Pos)
		}
		if snap > 0 && airborne != 0 {
			t.Errorf("snap %v: %d ticks airborne walking down", snap, airborne)
		}
		if snap == 0 && airborne == 0 {
			t.Error("without snapping every tick stayed grounded: the snap test proves nothing")
		}
	}
}

// TestSlopeTooSteep: a 60° slope past a 50° MaxSlope is a wall: walking
// into it never climbs, and a character put on it slides down to the
// ground.
func TestSlopeTooSteep(t *testing.T) {
	w := NewWorld()
	w.Add(Box(25, 0.5), core.V2(0, -0.5), 1)
	w.Add(Slope(1, 1.7320508, 1), core.V2(4, 1.7320508), 1) // 60°, foot at x 3
	c := slopeChar(w, 0, 0.5+Skin)
	c.Step(Move{}, tick)
	var top float32
	walled := false
	for i := 0; i < 120; i++ {
		c.Step(Move{X: 1}, tick)
		top = max(top, c.Pos.Y)
		walled = walled || c.OnWall
	}
	if top > 0.5+0.01 || !walled || c.Pos.X > 3.3 {
		t.Errorf("walking into a 60° slope: rose to %.3f, at x %.3f, OnWall seen %v", top, c.Pos.X, walled)
	}
	// Put on the steep face, it slides down and off it onto the ground
	// (slowly: Step sets the horizontal speed from the input every tick).
	c = slopeChar(w, 4.2, 3)
	for i := 0; i < 300; i++ {
		c.Step(Move{}, tick)
	}
	if !c.OnGround || !within(c.Pos.Y, 0.5, 0.01) {
		t.Errorf("on the steep face: ended at %v grounded %v, want down on the ground", c.Pos, c.OnGround)
	}
	// The same slope within a 65° limit is climbed.
	c = slopeChar(w, 0, 0.5+Skin)
	c.MaxSlope = 65 * math.Pi / 180
	c.Step(Move{}, tick)
	for i := 0; i < 90; i++ {
		c.Step(Move{X: 1}, tick)
	}
	if c.Pos.Y < 3 {
		t.Errorf("with a 65° limit the 60° slope was not climbed: %v", c.Pos)
	}
}

// TestSlopeLedgeNoSpuriousGround: walking off the plateau's edge (a 4 m
// drop, more than SnapDown) or over the top of a lone slope is a fall:
// not grounded at any tick until it lands below, and Ground is nothing.
func TestSlopeLedgeNoSpuriousGround(t *testing.T) {
	w, ground, _, _ := slopeLevel()
	c := slopeChar(w, 12, 4.5+Skin)
	c.Step(Move{}, tick)
	fell, landed := false, false
	for i := 0; i < 120 && !landed; i++ {
		c.Step(Move{X: 1}, tick)
		if c.Pos.X-c.Half.X > 14+0.01 { // clear of the edge
			if c.Pos.Y > 0.5+0.01 {
				fell = true
				if c.OnGround || c.Ground != NilBody {
					t.Fatalf("tick %d at %v: grounded on %v in mid-air", i, c.Pos, c.Ground)
				}
			} else {
				landed = c.OnGround && c.Ground == ground
			}
		}
	}
	if !fell || !landed {
		t.Errorf("off the plateau: fell %v, landed %v at %v", fell, landed, c.Pos)
	}

	// Over the apex of a lone slope (rising right to y 2, then a drop).
	w = NewWorld()
	g := w.Add(Box(25, 0.5), core.V2(0, -0.5), 1)
	w.Add(Slope(1, 1, 1), core.V2(3, 1), 1) // apex (4, 2)
	c = slopeChar(w, 0, 0.5+Skin)
	c.Step(Move{}, tick)
	apex, air := false, 0
	for i := 0; i < 120; i++ {
		c.Step(Move{X: 1}, tick)
		if c.Pos.X-c.Half.X > 4+0.01 && c.Pos.Y > 0.5+0.01 {
			apex = true
			if c.OnGround {
				t.Fatalf("tick %d past the apex at %v: grounded on %v", i, c.Pos, c.Ground)
			}
			air++
		}
	}
	if !apex || air < 3 || !c.OnGround || c.Ground != g {
		t.Errorf("over the apex: airborne %d ticks, finally grounded %v on %v", air, c.OnGround, c.Ground)
	}
}

// TestSlopeDynamicsAndAreas: a frictionless ball slides down a slope
// without sinking into it, and an area over the slope's empty half does
// not detect it while one over its solid half does.
func TestSlopeDynamicsAndAreas(t *testing.T) {
	w := NewWorld()
	w.Gravity = core.V2(0, -10)
	w.Add(Slope(5, 5, 1), core.Vec2{}, 1) // surface y = x
	n := Slope(5, 5, 1).SlopeNormal()
	ball := w.AddDynamic(Circle(0.5), n.Scale(0.5+0.01), 1, 1, Material{})
	var sink float32
	run(w, 0.5, func() {
		p, _ := w.Pos(ball)
		sink = max(sink, 0.5-p.Dot(n)) // depth below the surface line
	})
	p, _ := w.Pos(ball)
	if p.X > -0.5 || sink > 0.02 {
		t.Errorf("ball on the slope: at %v (want down and to the left), sank %.4f", p, sink)
	}
	// Areas.
	empty := w.AddArea(Box(0.5, 0.5), core.V2(-3, 3), 1, 1) // above the surface
	solid := w.AddArea(Box(0.5, 0.5), core.V2(3, -3), 1, 1)
	w.Remove(ball)
	seen := map[BodyID]bool{}
	for _, e := range w.Areas(nil) {
		seen[e.Area] = true
	}
	if seen[empty] || !seen[solid] {
		t.Errorf("areas: empty half %v, solid half %v", seen[empty], seen[solid])
	}
}

// TestCircleCentredOnASlope: a ball whose middle lies on the slope's surface,
// where the way out cannot be read from the line between the two, is pushed
// out along the surface's normal and nothing becomes NaN.
func TestCircleCentredOnASlope(t *testing.T) {
	w := NewWorld()
	rnd := rand.New(rand.NewSource(1))
	for i := range 20000 {
		hw, hh := 0.1+rnd.Float32()*5, 0.1+rnd.Float32()*5
		slope := w.Add(Slope(hw, hh, 1), core.V2(rnd.Float32()*20-10, rnd.Float32()*20-10), 1)
		at, _ := w.Pos(slope)
		k := rnd.Float32()*2 - 1
		ball := w.AddDynamic(Circle(0.5), core.V2(at.X+k*hw, at.Y+k*hh), 1, 1, Material{})
		w.Step(1.0 / 60)
		for _, id := range []BodyID{slope, ball} {
			if p, ok := w.Pos(id); !ok || p.X != p.X || p.Y != p.Y {
				t.Fatalf("try %d: a body is at %v", i, p)
			}
		}
		if p, _ := w.Pos(slope); p != at {
			t.Fatalf("try %d: the slope moved from %v to %v", i, at, p)
		}
		w.Remove(ball)
		w.Remove(slope)
	}
}
