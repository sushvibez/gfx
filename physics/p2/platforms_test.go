package p2

import (
	"testing"

	"github.com/sushvibez/gfx/core"
)

// platformWorld: ground top at y 0; a 4×0.5 platform whose top is at y 2,
// centred at x 0; a character standing on it.
func platformWorld() (*World, BodyID, *Character) {
	w := NewWorld()
	w.Add(Box(50, 0.5), core.V2(0, -0.5), 1)
	p := w.AddPlatform(2, 0.25, core.V2(0, 1.75), 1)
	c := newChar(w, 0, 2.5+Skin)
	c.Step(Move{}, tick)
	return w, p, c
}

// TestPlatformCarries (roadmap G2-20): a character standing still rides a
// platform moving sideways, then up, then down: it follows every tick,
// stays grounded on it, and its feet stay on the platform's top.
func TestPlatformCarries(t *testing.T) {
	w, p, c := platformWorld()
	if c.Carrier != p {
		t.Fatalf("standing on the platform, carrier %v", c.Carrier)
	}
	pos := core.V2(0, 1.75)
	moves := []core.Vec2{core.V2(3, 0), core.V2(0, 2), core.V2(0, -1.5), core.V2(-2, 1)} // per second, a second each
	for _, v := range moves {
		for i := 0; i < 60; i++ {
			pos = pos.Add(v.Scale(tick))
			w.SetPos(p, pos)
			c.Step(Move{}, tick)
			feet := c.Pos.Y - c.Half.Y
			top := pos.Y + 0.25
			if !c.OnGround || c.Carrier != p || feet < top-1e-4 || feet > top+3*Skin {
				t.Fatalf("moving %v tick %d: grounded %v carrier %v, feet %.4f on top %.4f", v, i, c.OnGround, c.Carrier, feet, top)
			}
		}
	}
	if dx := c.Pos.X - pos.X; dx < -1e-3 || dx > 1e-3 {
		t.Errorf("the rider drifted %.4f from the platform's centre over the ride", dx)
	}
}

// TestPlatformJumpDetaches: a jump detaches on the tick it leaves (the
// platform's motion no longer moves the character), and landing back on
// it attaches again.
func TestPlatformJumpDetaches(t *testing.T) {
	w, p, c := platformWorld()
	pos := core.V2(0, 1.75)
	step := func(in Move) {
		pos = pos.Add(core.V2(1, 0).Scale(tick)) // 1 m/s to the right
		w.SetPos(p, pos)
		c.Step(in, tick)
	}
	step(Move{})
	step(Move{Jump: true})
	if c.Carrier != NilBody || c.OnGround {
		t.Fatalf("after the jump: carrier %v grounded %v", c.Carrier, c.OnGround)
	}
	x := c.Pos.X
	for i := 0; i < 10; i++ {
		step(Move{})
	}
	if c.Pos.X != x {
		t.Errorf("airborne, the platform still carried the character from %.3f to %.3f", x, c.Pos.X)
	}
	landed := false
	for i := 0; i < 120 && !landed; i++ {
		step(Move{})
		landed = c.Carrier == p
	}
	if !landed {
		t.Errorf("never landed back on the platform: at %v, platform at %v", c.Pos, pos)
	}
}

// TestPlatformDespawn: removing the platform mid-ride detaches the
// character, which falls to the ground; a body reusing the platform's
// slot does not carry it.
func TestPlatformDespawn(t *testing.T) {
	w, p, c := platformWorld()
	w.Remove(p)
	other := w.AddPlatform(1, 0.25, core.V2(20, 5), 1) // reuses the slot
	if other.index != p.index {
		t.Fatalf("slot not reused (%v, %v): the test proves nothing about stale handles", other, p)
	}
	for i := 0; i < 120; i++ {
		w.SetPos(other, core.V2(20+float32(i)*0.05, 5))
		c.Step(Move{}, tick)
	}
	if c.Carrier != NilBody || !c.OnGround || c.Pos.X != 0 || c.Pos.Y > 0.5+3*Skin {
		t.Errorf("after the despawn: carrier %v grounded %v at %v, want on the ground at x 0", c.Carrier, c.OnGround, c.Pos)
	}
}

// TestPlatformWallStopsRider: a platform sliding under a low wall carries
// its rider into the wall, which stops the rider (not the platform); the
// rider stays outside the wall, and is carried no more once off the edge.
func TestPlatformWallStopsRider(t *testing.T) {
	w, p, c := platformWorld()
	w.Add(Box(0.5, 2), core.V2(4, 4.5), 1) // bottom at y 2.5, above the platform's top at 2
	pos := core.V2(0, 1.75)
	for i := 0; i < 180; i++ {
		pos = pos.Add(core.V2(2*tick, 0))
		w.SetPos(p, pos)
		c.Step(Move{}, tick)
		if c.Pos.X+c.Half.X > 3.5+1e-4 {
			t.Fatalf("tick %d: the rider entered the wall at x %.4f", i, c.Pos.X)
		}
	}
	for i := 0; i < 60; i++ { // the fall
		c.Step(Move{}, tick)
	}
	if c.Carrier != NilBody || !c.OnGround || c.Pos.Y > 0.5+3*Skin {
		t.Errorf("after the platform slid away: carrier %v, grounded %v at %v", c.Carrier, c.OnGround, c.Pos)
	}
}
