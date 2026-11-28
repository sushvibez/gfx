package p2

import (
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

const tick = float32(1) / 60

func newChar(w *World, x, y float32) *Character {
	return &Character{World: w, Pos: core.V2(x, y), Half: core.V2(0.4, 0.5), Speed: 6, Gravity: -30, JumpVel: 12}
}

// No speed carries the character through a thin wall.
func TestCharacterDoesNotTunnel(t *testing.T) {
	for _, speed := range []float32{1, 10, 100, 1000, 100000} {
		w := NewWorld()
		w.Add(Box(0.01, 5), core.V2(5, 0), LayerAll) // a wall 2 cm thick
		c := newChar(w, 0, 0)
		for i := 0; i < 600; i++ { // 10 s: even speed 1 reaches the wall
			c.MoveAndSlide(core.V2(speed, 0), tick)
		}
		limit := float32(5 - 0.01 - 0.4)
		if c.Pos.X > limit || c.Pos.X < limit-0.01 {
			t.Fatalf("speed %v: x = %v, want just short of %v", speed, c.Pos.X, limit)
		}
		if !c.OnWall || c.WallNormal != -1 {
			t.Fatalf("speed %v: OnWall %v normal %v", speed, c.OnWall, c.WallNormal)
		}
	}
}

// Falling onto a floor lands: grounded, resting on it, vertical speed gone.
func TestCharacterLands(t *testing.T) {
	w := NewWorld()
	w.Add(Box(20, 0.5), core.V2(0, -0.5), LayerAll) // floor top at y = 0
	c := newChar(w, 0, 5)
	for i := 0; i < 120; i++ {
		c.Step(Move{}, tick)
	}
	if !c.OnGround || c.Vel.Y < -1 {
		t.Fatalf("not grounded, or still falling: %+v", c)
	}
	if feet := c.Pos.Y - c.Half.Y; feet < 0 || feet > 2*Skin {
		t.Fatalf("feet at %v, want on the floor", feet)
	}
	// Standing still stays grounded, tick after tick, and does not sink.
	for i := 0; i < 60; i++ {
		c.Step(Move{}, tick)
		if !c.OnGround || c.Pos.Y-c.Half.Y < 0 {
			t.Fatalf("tick %d standing: grounded %v feet %v", i, c.OnGround, c.Pos.Y-c.Half.Y)
		}
	}
}

// Pushing into a wall while falling slides down it, held against it.
func TestCharacterWallSlide(t *testing.T) {
	w := NewWorld()
	w.Add(Box(0.5, 20), core.V2(3, 0), LayerAll) // wall face at x = 2.5
	w.Add(Box(20, 0.5), core.V2(0, -10.5), LayerAll)
	c := newChar(w, 1, 5)
	y0 := c.Pos.Y
	for i := 0; i < 30; i++ {
		c.Step(Move{X: 1}, tick)
	}
	if !c.OnWall || c.WallNormal != -1 {
		t.Fatalf("not on the wall: %+v", c)
	}
	if right := c.Pos.X + c.Half.X; right > 2.5 || right < 2.5-2*Skin {
		t.Fatalf("right side at %v, want against the wall face 2.5", right)
	}
	if c.Pos.Y >= y0-1 || c.OnGround {
		t.Fatalf("did not slide down: y %v → %v", y0, c.Pos.Y)
	}
}

// A scripted run-and-jump, replayed tick by tick, lands on a ledge; the
// same script gives the same states every time.
func TestCharacterJumpReplay(t *testing.T) {
	run := func() []core.Vec2 {
		w := NewWorld()
		w.Add(Box(20, 0.5), core.V2(0, -0.5), LayerAll) // floor, top y = 0
		w.Add(Box(1.5, 0.5), core.V2(5, 1.5), LayerAll) // ledge, top y = 2, x 3.5..6.5
		c := newChar(w, 0, 0.5+Skin)
		var marks []core.Vec2
		for tk := 0; tk < 180; tk++ {
			in := Move{}
			switch {
			case tk < 20: // stand
			case tk == 20:
				in = Move{X: 1, Jump: true}
			case tk < 60:
				in = Move{X: 1}
			}
			c.Step(in, tick)
			if tk%30 == 29 {
				marks = append(marks, c.Pos)
			}
		}
		if !c.OnGround {
			t.Fatalf("not grounded at the end: %+v", c)
		}
		if feet := c.Pos.Y - c.Half.Y; math32.Abs(feet-2) > 2*Skin {
			t.Fatalf("ended with feet at %v, want on the ledge at 2", feet)
		}
		if c.Pos.X < 3.5 || c.Pos.X > 6.5 {
			t.Fatalf("ended at x %v, off the ledge", c.Pos.X)
		}
		return marks
	}
	a, b := run(), run()
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("replay diverged at mark %d: %v vs %v", i, a[i], b[i])
		}
	}
	// A jump in the air does nothing.
	w := NewWorld()
	c := newChar(w, 0, 10)
	c.Step(Move{Jump: true}, tick)
	if c.Vel.Y > 0 {
		t.Fatal("jumped in the air")
	}
}

// Round obstacles block too, and a character started inside a solid is
// pushed out the short way.
func TestCharacterCirclesAndDepenetration(t *testing.T) {
	w := NewWorld()
	w.Add(Circle(1), core.V2(5, 0), LayerAll)
	c := newChar(w, 0, 0)
	for i := 0; i < 120; i++ {
		c.MoveAndSlide(core.V2(10, 0), tick)
	}
	if c.Pos.X+c.Half.X > 4+Skin {
		t.Fatalf("passed into the circle: right side %v", c.Pos.X+c.Half.X)
	}
	// Coming at the circle diagonally from above hits its round part.
	c = newChar(w, 3, 3)
	for i := 0; i < 120; i++ {
		c.MoveAndSlide(core.V2(1, -1), tick)
	}
	q := core.V2(clamp(5, c.Pos.X-c.Half.X, c.Pos.X+c.Half.X), clamp(0, c.Pos.Y-c.Half.Y, c.Pos.Y+c.Half.Y))
	if d := q.Sub(core.V2(5, 0)).Length(); d < 1-1e-3 {
		t.Fatalf("overlaps the circle: distance %v", d)
	}
	w2 := NewWorld()
	w2.Add(Box(2, 0.5), core.V2(0, 0), LayerAll)
	c = newChar(w2, 0.5, 0.6) // half inside the top of the box
	c.MoveAndSlide(core.Vec2{}, tick)
	if feet := c.Pos.Y - c.Half.Y; feet < 0.5 || feet > 0.5+2*Skin {
		t.Fatalf("not pushed out upward: feet %v", feet)
	}
	// Areas and other masks are not solid.
	w3 := NewWorld()
	w3.AddArea(Box(1, 5), core.V2(3, 0), LayerAll, LayerAll)
	w3.Add(Box(1, 5), core.V2(8, 0), 1<<9)
	c = newChar(w3, 0, 0)
	c.Mask = 1 << 3
	for i := 0; i < 120; i++ {
		c.MoveAndSlide(core.V2(10, 0), tick)
	}
	if c.Pos.X < 15 {
		t.Fatalf("an area or a masked-out body blocked: x %v", c.Pos.X)
	}
}
