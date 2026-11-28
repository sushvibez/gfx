package p2

import (
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// world: a floor at y 0, a one-way platform 0.2 thick with its top at y 3,
// and a second one above it with its top at y 6.
func onewayWorld() (*World, BodyID, BodyID) {
	w := NewWorld()
	w.Add(Box(20, 0.5), core.V2(0, -0.5), LayerAll)
	low := w.AddOneWay(3, 0.1, core.V2(0, 2.9), LayerAll)
	high := w.AddOneWay(3, 0.1, core.V2(0, 5.9), LayerAll)
	return w, low, high
}

func feet(c *Character) float32 { return c.Pos.Y - c.Half.Y }

// Upward motion passes through; coming down, the platform holds.
func TestOneWayUpThroughDownOnto(t *testing.T) {
	w, low, _ := onewayWorld()
	c := newChar(w, 0, 0.5+Skin)
	c.JumpVel = 15 // apex about 3.75 above the floor: through the low platform, short of the high one
	c.Step(Move{}, tick)
	c.Step(Move{Jump: true}, tick)
	sawInside, maxFeet := false, float32(0)
	for i := 0; i < 120; i++ {
		c.Step(Move{}, tick)
		if feet(c) > 2.8 && feet(c) < 3 {
			sawInside = true // the box passed through the platform's thickness
		}
		maxFeet = math32.Max(maxFeet, feet(c))
	}
	if maxFeet < 3.1 {
		t.Fatalf("the jump peaked at feet %v: it never rose past the platform", maxFeet)
	}
	if !c.OnGround || c.Ground != low || math32.Abs(feet(c)-3) > 2*Skin {
		t.Fatalf("did not land on the platform: grounded %v on %v feet %v (passed inside: %v)", c.OnGround, c.Ground, feet(c), sawInside)
	}
	// Walking off its edge, it falls to the floor.
	for i := 0; i < 120; i++ {
		c.Step(Move{X: 1}, tick)
	}
	if feet(c) > 2*Skin || !c.OnGround {
		t.Fatalf("walked off the platform but did not reach the floor: feet %v", feet(c))
	}
}

// A deliberate drop-through ignores only the platform stood on: dropping
// from the high platform lands on the low one, not the floor.
func TestOneWayDropThroughOnlyThatPlatform(t *testing.T) {
	w, low, high := onewayWorld()
	c := newChar(w, 0, 6+0.5+Skin)
	for i := 0; i < 10; i++ {
		c.Step(Move{}, tick)
	}
	if c.Ground != high {
		t.Fatalf("not standing on the high platform: %v (feet %v)", c.Ground, feet(c))
	}
	if !c.DropThrough() {
		t.Fatal("DropThrough found no one-way platform underfoot")
	}
	for i := 0; i < 120; i++ {
		c.Step(Move{}, tick)
	}
	if c.Ground != low || math32.Abs(feet(c)-3) > 2*Skin {
		t.Fatalf("after dropping: on %v with feet %v, want the low platform at 3", c.Ground, feet(c))
	}
	// Having fallen clear, the high platform is solid again: jump back up
	// onto it.
	c.JumpVel = 15
	c.Step(Move{Jump: true}, tick)
	for i := 0; i < 120; i++ {
		c.Step(Move{}, tick)
	}
	if c.Ground != high {
		t.Fatalf("the high platform was not solid again: on %v, feet %v", c.Ground, feet(c))
	}
	// A solid floor cannot be dropped through.
	w2 := NewWorld()
	w2.Add(Box(20, 0.5), core.V2(0, -0.5), LayerAll)
	c2 := newChar(w2, 0, 0.5+Skin)
	c2.Step(Move{}, tick)
	if c2.DropThrough() {
		t.Fatal("dropped through a solid floor")
	}
}

// Moving sideways into a one-way platform's edge passes through it.
func TestOneWaySidewaysPasses(t *testing.T) {
	w := NewWorld()
	w.AddOneWay(1, 1, core.V2(5, 0), LayerAll)
	c := newChar(w, 0, 0)
	for i := 0; i < 120; i++ {
		c.MoveAndSlide(core.V2(10, 0), tick)
	}
	if c.Pos.X < 10 || c.OnWall {
		t.Fatalf("a one-way platform blocked sideways motion: x %v wall %v", c.Pos.X, c.OnWall)
	}
}
